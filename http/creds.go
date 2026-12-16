package http

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	yaml "gopkg.in/yaml.v3"
)

// AuthType represents the type of authentication to use
type AuthType string

const (
	AuthBasic  AuthType = "basic"
	AuthBearer AuthType = "bearer"
	AuthHeader AuthType = "header"
)

// CredentialEntry defines authentication credentials for a mirror prefix
type CredentialEntry struct {
	Prefix       string            `yaml:"prefix"`
	Type         AuthType          `yaml:"type"`
	Username     string            `yaml:"username,omitempty"`
	UsernameFile string            `yaml:"username_file,omitempty"`
	Password     string            `yaml:"password,omitempty"`
	PasswordFile string            `yaml:"password_file,omitempty"`
	Token        string            `yaml:"token,omitempty"`
	TokenFile    string            `yaml:"token_file,omitempty"`
	Headers      map[string]string `yaml:"headers,omitempty"`
	HeadersFile  string            `yaml:"headers_file,omitempty"`

	prefix *url.URL
}

// CredentialStore holds mirror credentials loaded from a YAML file.
// It matches request URLs against configured prefixes and injects
// the appropriate Authorization header at request time.
type CredentialStore struct {
	mu      sync.RWMutex
	entries []CredentialEntry
}

// NewCredentialStore creates a credential store by loading the given YAML file.
func NewCredentialStore(filename string) (*CredentialStore, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("failed to read credential file %s: %w", filename, err)
	}

	var config struct {
		Credentials []CredentialEntry `yaml:"credentials"`
	}

	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse credential file %s: %w", filename, err)
	}

	if len(config.Credentials) == 0 {
		return &CredentialStore{}, nil
	}

	// Validate entries
	for i := range config.Credentials {
		entry := &config.Credentials[i]
		if entry.Prefix == "" {
			return nil, fmt.Errorf("credential entry %d: prefix is required", i)
		}
		prefix, err := url.Parse(entry.Prefix)
		if err != nil || prefix.Scheme == "" || prefix.Host == "" || prefix.User != nil {
			return nil, fmt.Errorf("credential entry %d (%s): prefix must be a URL like https://host[:port][/path]", i, entry.Prefix)
		}
		entry.prefix = prefix
		if entry.Type != AuthBasic && entry.Type != AuthBearer && entry.Type != AuthHeader {
			return nil, fmt.Errorf("credential entry %d (%s): invalid auth type %q", i, entry.Prefix, entry.Type)
		}
		switch entry.Type {
		case AuthBasic:
			if entry.Username == "" && entry.UsernameFile == "" {
				return nil, fmt.Errorf("credential entry %d (%s): username or username_file is required for basic auth", i, entry.Prefix)
			}
			if entry.Password == "" && entry.PasswordFile == "" {
				return nil, fmt.Errorf("credential entry %d (%s): password or password_file is required for basic auth", i, entry.Prefix)
			}
		case AuthBearer:
			if entry.Token == "" && entry.TokenFile == "" {
				return nil, fmt.Errorf("credential entry %d (%s): token or token_file is required for bearer auth", i, entry.Prefix)
			}
		case AuthHeader:
			if len(entry.Headers) == 0 && entry.HeadersFile == "" {
				return nil, fmt.Errorf("credential entry %d (%s): headers or headers_file is required for header auth", i, entry.Prefix)
			}
		}
	}

	return &CredentialStore{entries: config.Credentials}, nil
}

// Reload re-reads the credential file from disk.
// Returns an error if the file cannot be read or parsed.
func (s *CredentialStore) Reload(filename string) error {
	store, err := NewCredentialStore(filename)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.entries = store.entries
	s.mu.Unlock()

	return nil
}

// Lookup finds the best matching credential entry for the given URL.
// An entry matches when scheme, host and port are equal and the URL path
// starts with the prefix path at a path segment boundary. The longest
// matching prefix wins, nil is returned if no entry matches.
func (s *CredentialStore) Lookup(u *url.URL) *CredentialEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var best *CredentialEntry
	bestLen := -1

	for i := range s.entries {
		entry := &s.entries[i]
		prefixPath := strings.TrimSuffix(entry.prefix.Path, "/")
		if !strings.EqualFold(entry.prefix.Scheme, u.Scheme) || hostPort(entry.prefix) != hostPort(u) {
			continue
		}
		if u.Path != prefixPath && !strings.HasPrefix(u.Path, prefixPath+"/") {
			continue
		}
		if len(prefixPath) > bestLen {
			best = entry
			bestLen = len(prefixPath)
		}
	}

	return best
}

// hasEntries reports whether any credentials are configured.
func (s *CredentialStore) hasEntries() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.entries) > 0
}

// wrap returns base wrapped with authentication, or base itself if no credentials are configured.
func (s *CredentialStore) wrap(base http.RoundTripper) http.RoundTripper {
	if !s.hasEntries() {
		return base
	}
	return &authTransport{base: base, store: s}
}

// hostPort returns lower case host with explicit port, default ports are filled in from the scheme.
func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return strings.ToLower(u.Hostname()) + ":" + port
}

// readFile reads a file and returns its trimmed contents.
func readFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to read %s: %w", path, err)
	}
	return strings.TrimSpace(string(data)), nil
}

// authTransport wraps an http.RoundTripper to inject authentication headers
// based on the request URL matching configured credential prefixes. It is
// called for every request including redirects, so a redirect to another
// host or scheme does not get the credentials.
type authTransport struct {
	base  http.RoundTripper
	store *CredentialStore
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	entry := t.store.Lookup(req.URL)
	if entry == nil {
		return t.base.RoundTrip(req)
	}

	reqCopy := req.Clone(req.Context())

	switch entry.Type {
	case AuthBasic:
		username := entry.Username
		if entry.UsernameFile != "" {
			var err error
			username, err = readFile(entry.UsernameFile)
			if err != nil {
				return nil, fmt.Errorf("credential lookup for %s: %w", req.URL.Host, err)
			}
		}

		password := entry.Password
		if entry.PasswordFile != "" {
			var err error
			password, err = readFile(entry.PasswordFile)
			if err != nil {
				return nil, fmt.Errorf("credential lookup for %s: %w", req.URL.Host, err)
			}
		}

		creds := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
		reqCopy.Header.Set("Authorization", "Basic "+creds)

	case AuthBearer:
		token := entry.Token
		if entry.TokenFile != "" {
			var err error
			token, err = readFile(entry.TokenFile)
			if err != nil {
				return nil, fmt.Errorf("credential lookup for %s: %w", req.URL.Host, err)
			}
		}

		reqCopy.Header.Set("Authorization", "Bearer "+token)

	case AuthHeader:
		headers := entry.Headers
		if entry.HeadersFile != "" {
			data, err := os.ReadFile(entry.HeadersFile)
			if err != nil {
				return nil, fmt.Errorf("credential lookup for %s: %w", req.URL.Host, err)
			}
			var headerMap map[string]string
			if err := yaml.Unmarshal(data, &headerMap); err != nil {
				return nil, fmt.Errorf("credential lookup for %s: failed to parse headers file: %w", req.URL.Host, err)
			}
			headers = headerMap
		}

		for k, v := range headers {
			reqCopy.Header.Set(k, v)
		}
	}

	return t.base.RoundTrip(reqCopy)
}

// RedactURL returns a copy of the URL with userinfo redacted.
// This is used to prevent credentials from leaking into log output.
func RedactURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	if u.User != nil {
		u.User = url.UserPassword("xxx", "xxx")
	}
	return u.String()
}

// RedactURLPtr returns a copy of the URL with userinfo redacted.
func RedactURLPtr(u *url.URL) string {
	if u == nil {
		return ""
	}
	uCopy := *u
	if uCopy.User != nil {
		uCopy.User = url.UserPassword("xxx", "xxx")
	}
	return uCopy.String()
}

// Ensure authTransport implements http.RoundTripper
var _ http.RoundTripper = (*authTransport)(nil)
