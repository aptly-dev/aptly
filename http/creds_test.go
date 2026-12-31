package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aptly-dev/aptly/aptly"
	checker "gopkg.in/check.v1"
)

type CredStoreSuite struct{}

var _ = checker.Suite(&CredStoreSuite{})

func writeCredFile(c *checker.C, content string) string {
	credFile := filepath.Join(c.MkDir(), "creds.yaml")
	c.Assert(os.WriteFile(credFile, []byte(content), 0600), checker.IsNil)
	return credFile
}

func lookup(store *CredentialStore, rawURL string) *CredentialEntry {
	u, _ := url.Parse(rawURL)
	return store.Lookup(u)
}

func (s *CredStoreSuite) TestNewCredentialStore(c *checker.C) {
	tmpdir := c.MkDir()
	c.Assert(os.WriteFile(filepath.Join(tmpdir, "pass"), []byte("secret123"), 0600), checker.IsNil)
	c.Assert(os.WriteFile(filepath.Join(tmpdir, "token"), []byte("tok-abc"), 0600), checker.IsNil)

	store, err := NewCredentialStore(writeCredFile(c, `
credentials:
  - prefix: "https://mirror.example.com"
    username: "user"
    password_file: "`+filepath.Join(tmpdir, "pass")+`"
  - prefix: "https://secure.internal"
    token_file: "`+filepath.Join(tmpdir, "token")+`"
`))
	c.Assert(err, checker.IsNil)
	c.Assert(len(store.entries), checker.Equals, 2)

	store, err = NewCredentialStore(writeCredFile(c, "credentials: []"))
	c.Assert(err, checker.IsNil)
	c.Assert(len(store.entries), checker.Equals, 0)
}

func (s *CredStoreSuite) TestNewCredentialStoreInvalid(c *checker.C) {
	for _, tc := range []struct{ entry, err string }{
		{"prefix: \"https://example.com\"", "set exactly one of"},
		{"prefix: \"https://example.com\"\n    username: u\n    password: p\n    token: t", "set exactly one of"},
		{"prefix: \"example.com\"\n    token: t", "prefix must be a URL"},
		{"prefix: \"https://u:p@example.com\"\n    token: t", "prefix must be a URL"},
		{"prefix: \"https://example.com\"\n    username: u", "password or password_file is required"},
		{"prefix: \"https://example.com\"\n    password_file: /p", "username or username_file is required"},
	} {
		_, err := NewCredentialStore(writeCredFile(c, "credentials:\n  - "+tc.entry+"\n"))
		c.Assert(err, checker.NotNil, checker.Commentf("%s", tc.entry))
		c.Check(strings.Contains(err.Error(), tc.err), checker.Equals, true, checker.Commentf("%s", err))
	}
}

func (s *CredStoreSuite) TestLookup(c *checker.C) {
	store, err := NewCredentialStore(writeCredFile(c, `
credentials:
  - prefix: "https://example.com"
    username: "general"
    password: "general-pass"
  - prefix: "https://example.com/private/"
    token: "private-token"
  - prefix: "http://plain.example.com:8080/debian"
    token: "plain-token"
`))
	c.Assert(err, checker.IsNil)

	for _, tc := range []struct {
		url   string
		token string // "" means basic entry, "-" means no match
	}{
		{"https://example.com/dists/stable/Release", ""},
		{"https://EXAMPLE.com:443/dists/stable/Release", ""},
		{"https://example.com/private", "private-token"},
		{"https://example.com/private/dists/stable/Release", "private-token"},
		{"https://example.com/privateer/Release", ""},
		{"http://example.com/dists/stable/Release", "-"},
		{"https://example.com:8443/dists/stable/Release", "-"},
		{"https://example.com.attacker.net/dists/stable/Release", "-"},
		{"https://example.community/dists/stable/Release", "-"},
		{"https://sub.example.com/dists/stable/Release", "-"},
		{"http://plain.example.com:8080/debian/Release", "plain-token"},
		{"http://plain.example.com:8080/debian-security/Release", "-"},
		{"http://plain.example.com/debian/Release", "-"},
	} {
		entry := lookup(store, tc.url)
		comment := checker.Commentf("%s", tc.url)
		switch tc.token {
		case "-":
			c.Check(entry, checker.IsNil, comment)
		case "":
			c.Assert(entry, checker.NotNil, comment)
			c.Check(entry.authType, checker.Equals, authBasic, comment)
		default:
			c.Assert(entry, checker.NotNil, comment)
			c.Check(entry.Token, checker.Equals, tc.token, comment)
		}
	}
}

func (s *CredStoreSuite) TestDownloadersSendCredentials(c *checker.C) {
	var authHeaders []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte("hello"))
	})
	other := httptest.NewServer(handler)
	defer other.Close()

	mux := http.NewServeMux()
	mux.Handle("/", handler)
	mux.HandleFunc("/private/redirect", func(w http.ResponseWriter, r *http.Request) {
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		http.Redirect(w, r, other.URL+"/private/file", http.StatusFound)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	credFile := writeCredFile(c, `
credentials:
  - prefix: "`+server.URL+`/private"
    token: "secret-token"
`)
	store, err := NewCredentialStore(credFile)
	c.Assert(err, checker.IsNil)

	for _, d := range []aptly.Downloader{NewDownloader(0, 1, nil, store), NewGrabDownloader(0, 1, nil, store)} {
		authHeaders = nil
		dest := filepath.Join(c.MkDir(), "file")
		c.Assert(d.Download(context.Background(), server.URL+"/private/file", dest), checker.IsNil)
		c.Assert(d.Download(context.Background(), server.URL+"/public/file", dest), checker.IsNil)
		c.Assert(d.Download(context.Background(), server.URL+"/private/redirect", dest), checker.IsNil)
		// a redirect to another host must not get the credentials
		c.Check(authHeaders, checker.DeepEquals, []string{"Bearer secret-token", "", "Bearer secret-token", ""}, checker.Commentf("%T", d))
	}

	// a changed credential file is used without creating the store again
	c.Assert(os.WriteFile(credFile, []byte(`
credentials:
  - prefix: "`+server.URL+`/public"
    username: "user"
    password: "new-password"
`), 0600), checker.IsNil)
	for _, d := range []aptly.Downloader{NewDownloader(0, 1, nil, store), NewGrabDownloader(0, 1, nil, store)} {
		authHeaders = nil
		dest := filepath.Join(c.MkDir(), "file")
		c.Assert(d.Download(context.Background(), server.URL+"/private/file", dest), checker.IsNil)
		c.Assert(d.Download(context.Background(), server.URL+"/public/file", dest), checker.IsNil)
		c.Check(authHeaders, checker.DeepEquals, []string{"", "Basic dXNlcjpuZXctcGFzc3dvcmQ="}, checker.Commentf("%T", d))
	}
}
