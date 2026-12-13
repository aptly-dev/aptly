package http

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/aptly-dev/aptly/aptly"

	. "gopkg.in/check.v1"
)

type ProxySuite struct {
	DownloaderSuiteBase
	proxy    net.Listener
	requests chan *http.Request
	env      map[string]*string
}

var _ = Suite(&ProxySuite{})

// connectProxy accepts only CONNECT, answers with status and tunnels the connection to target
func (s *ProxySuite) connectProxy(c *C, status int, target string) {
	var err error
	s.proxy, err = net.Listen("tcp4", "127.0.0.1:0")
	c.Assert(err, IsNil)

	go func() {
		for {
			conn, err := s.proxy.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				req, err := http.ReadRequest(bufio.NewReader(conn))
				if err != nil {
					return
				}
				s.requests <- req
				answer := status
				if req.Method != http.MethodConnect {
					answer = http.StatusMethodNotAllowed
				}
				if answer != http.StatusOK {
					_, _ = fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\n\r\n", answer, http.StatusText(answer))
					return
				}
				upstream, err := net.Dial("tcp", target)
				if err != nil {
					return
				}
				defer func() { _ = upstream.Close() }()
				_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
				go func() { _, _ = io.Copy(upstream, conn) }()
				_, _ = io.Copy(conn, upstream)
			}()
		}
	}()
}

func (s *ProxySuite) setenv(name, value string) {
	if _, saved := s.env[name]; !saved {
		if old, ok := os.LookupEnv(name); ok {
			s.env[name] = &old
		} else {
			s.env[name] = nil
		}
	}
	_ = os.Setenv(name, value)
}

func (s *ProxySuite) SetUpTest(c *C) {
	s.DownloaderSuiteBase.SetUpTest(c)
	s.requests = make(chan *http.Request, 10)
	s.env = map[string]*string{}
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy", "REQUEST_METHOD"} {
		s.setenv(name, "")
	}
}

func (s *ProxySuite) TearDownTest(c *C) {
	if s.proxy != nil {
		_ = s.proxy.Close()
	}
	for name, value := range s.env {
		if value == nil {
			_ = os.Unsetenv(name)
		} else {
			_ = os.Setenv(name, *value)
		}
	}
	s.DownloaderSuiteBase.TearDownTest(c)
}

func (s *ProxySuite) downloaders() []aptly.Downloader {
	return []aptly.Downloader{NewDownloader(0, 1, nil, nil), NewGrabDownloader(0, 1, nil, nil)}
}

func (s *ProxySuite) TestForceConnect(c *C) {
	// the host does not resolve, so the download only works through the proxy
	s.connectProxy(c, http.StatusOK, s.l.Addr().String())
	s.setenv("HTTP_PROXY", "http://user:secret@"+s.proxy.Addr().String())
	s.setenv("HTTP_PROXY_FORCE_CONNECT", "true")
	_, port, _ := net.SplitHostPort(s.l.Addr().String())

	for _, d := range s.downloaders() {
		dest := filepath.Join(c.MkDir(), "file")
		c.Assert(d.Download(s.ctx, "http://mirror.invalid:"+port+"/test", dest), IsNil, Commentf("%T", d))

		data, err := os.ReadFile(dest)
		c.Assert(err, IsNil)
		c.Check(string(data), Equals, "Hello, /test")

		req := <-s.requests
		c.Check(req.Method, Equals, http.MethodConnect)
		c.Check(req.Host, Equals, "mirror.invalid:"+port)
		c.Check(req.Header.Get("Proxy-Authorization"), Equals, "Basic dXNlcjpzZWNyZXQ=")
	}
}

func (s *ProxySuite) TestForceConnectNoProxy(c *C) {
	s.connectProxy(c, http.StatusOK, s.l.Addr().String())
	s.setenv("HTTP_PROXY", "http://"+s.proxy.Addr().String())
	s.setenv("NO_PROXY", "localhost")
	s.setenv("HTTP_PROXY_FORCE_CONNECT", "true")

	for _, d := range s.downloaders() {
		c.Assert(d.Download(s.ctx, s.url+"/test", filepath.Join(c.MkDir(), "file")), IsNil, Commentf("%T", d))
	}
	c.Check(len(s.requests), Equals, 0)
}

func (s *ProxySuite) TestForceConnectRejected(c *C) {
	s.connectProxy(c, http.StatusForbidden, s.l.Addr().String())
	s.setenv("HTTP_PROXY", "http://user:secret@"+s.proxy.Addr().String())
	s.setenv("HTTP_PROXY_FORCE_CONNECT", "true")

	for _, d := range s.downloaders() {
		err := d.Download(context.Background(), "http://mirror.invalid/test", filepath.Join(c.MkDir(), "file"))
		c.Assert(err, NotNil, Commentf("%T", d))
		c.Check(err, ErrorMatches, ".*proxy answered 403.*", Commentf("%T", d))
		c.Check(strings.Contains(err.Error(), "secret"), Equals, false, Commentf("%s", err))
	}
}
