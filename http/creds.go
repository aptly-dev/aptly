package http

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	yaml "gopkg.in/yaml.v3"
)

// authType is the kind of authentication, given by the fields set in an entry
type authType int

const (
	authBasic authType = iota + 1
	authBearer
	authHeader
)

// CredentialEntry defines authentication credentials for a mirror prefix.
// The fields set select the authentication: username and password for basic
// auth, token for a bearer token, or headers for custom headers.
type CredentialEntry struct {
	Prefix       string            `yaml:"prefix"`
	Username     string            `yaml:"username,omitempty"`
	UsernameFile string            `yaml:"username_file,omitempty"`
	Password     string            `yaml:"password,omitempty"`
	PasswordFile string            `yaml:"password_file,omitempty"`
	Token        string            `yaml:"token,omitempty"`
	TokenFile    string            `yaml:"token_file,omitempty"`
	Headers      map[string]string `yaml:"headers,omitempty"`
	HeadersFile  string            `yaml:"headers_file,omitempty"`

	prefix   *url.URL
	authType authType
}

// CredentialStore holds mirror credentials loaded from a YAML file.
// It matches request URLs against configured prefixes and injects
// the appropriate Authorization header at request time.
// The file is loaded again when its modification time or size changes,
// so changes apply without a restart.
type CredentialStore struct {
	filename string

	mu      sync.Mutex
	modTime time.Time
	size    int64
	entries []CredentialEntry
}

// NewCredentialStore creates a credential store by loading the given YAML file.
func NewCredentialStore(filename string) (*CredentialStore, error) {
	s := &CredentialStore{filename: filename}
	if err := s.reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// reload loads the file again if it changed since the last load.
func (s *CredentialStore) reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	info, err := os.Stat(s.filename)
	if err != nil {
		return fmt.Errorf("failed to read credential file %s: %w", s.filename, err)
	}
	if s.entries != nil && info.ModTime().Equal(s.modTime) && info.Size() == s.size {
		return nil
	}

	entries, err := loadCredentials(s.filename)
	if err != nil {
		return err
	}

	s.entries = entries
	s.modTime = info.ModTime()
	s.size = info.Size()
	return nil
}

// loadCredentials reads and validates the credential entries of the given YAML file.
func loadCredentials(filename string) ([]CredentialEntry, error) {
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

	if config.Credentials == nil {
		config.Credentials = []CredentialEntry{}
	}

	// Validate entries
	for i := range config.Credentials {
		entry := &config.Credentials[i]
		if entry.Prefix == "" {
			return nil, fmt.Errorf("credential file %s: entry %d: prefix is required", filename, i)
		}
		prefix, err := url.Parse(entry.Prefix)
		if err != nil || prefix.Scheme == "" || prefix.Host == "" || prefix.User != nil {
			return nil, fmt.Errorf("credential file %s: entry %d (%s): prefix must be a URL like https://host[:port][/path]", filename, i, entry.Prefix)
		}
		entry.prefix = prefix

		hasUsername := entry.Username != "" || entry.UsernameFile != ""
		hasPassword := entry.Password != "" || entry.PasswordFile != ""
		hasToken := entry.Token != "" || entry.TokenFile != ""
		hasHeaders := len(entry.Headers) > 0 || entry.HeadersFile != ""

		kinds := 0
		for _, has := range []bool{hasUsername || hasPassword, hasToken, hasHeaders} {
			if has {
				kinds++
			}
		}
		if kinds != 1 {
			return nil, fmt.Errorf("credential file %s: entry %d (%s): set exactly one of username/password, token or headers", filename, i, entry.Prefix)
		}

		switch {
		case hasToken:
			entry.authType = authBearer
		case hasHeaders:
			entry.authType = authHeader
		default:
			if !hasUsername {
				return nil, fmt.Errorf("credential file %s: entry %d (%s): username or username_file is required with a password", filename, i, entry.Prefix)
			}
			if !hasPassword {
				return nil, fmt.Errorf("credential file %s: entry %d (%s): password or password_file is required with a username", filename, i, entry.Prefix)
			}
			entry.authType = authBasic
		}
	}

	return config.Credentials, nil
}

// Lookup finds the best matching credential entry for the given URL.
// An entry matches when scheme, host and port are equal and the URL path
// starts with the prefix path at a path segment boundary. The longest
// matching prefix wins, nil is returned if no entry matches.
func (s *CredentialStore) Lookup(u *url.URL) *CredentialEntry {
	s.mu.Lock()
	defer s.mu.Unlock()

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

// wrap returns base wrapped with authentication, or base itself if no credential file is configured.
func (s *CredentialStore) wrap(base http.RoundTripper) http.RoundTripper {
	if s == nil {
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
	if err := t.store.reload(); err != nil {
		return nil, err
	}

	entry := t.store.Lookup(req.URL)
	if entry == nil {
		return t.base.RoundTrip(req)
	}

	reqCopy := req.Clone(req.Context())

	switch entry.authType {
	case authBasic:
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

	case authBearer:
		token := entry.Token
		if entry.TokenFile != "" {
			var err error
			token, err = readFile(entry.TokenFile)
			if err != nil {
				return nil, fmt.Errorf("credential lookup for %s: %w", req.URL.Host, err)
			}
		}

		reqCopy.Header.Set("Authorization", "Bearer "+token)

	case authHeader:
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
