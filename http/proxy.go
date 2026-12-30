package http

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// forceConnectEnabled reports whether HTTP_PROXY_FORCE_CONNECT asks to tunnel all connections through
// the proxy with CONNECT, for proxies that only accept CONNECT, also for http:// targets.
func forceConnectEnabled() bool {
	return strings.EqualFold(os.Getenv("HTTP_PROXY_FORCE_CONNECT"), "true")
}

// connectDialer opens every connection through a CONNECT tunnel of the proxy given by proxyFunc.
// Targets without a proxy (NO_PROXY, no proxy configured) are dialed directly.
type connectDialer struct {
	proxyFunc func(*url.URL) (*url.URL, error)
	dialer    net.Dialer
}

func newConnectDialer(proxyFunc func(*url.URL) (*url.URL, error)) *connectDialer {
	return &connectDialer{
		proxyFunc: proxyFunc,
		dialer:    net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second},
	}
}

// useForceConnect sets up transport to tunnel all connections through the proxy from the environment
// (HTTP_PROXY, NO_PROXY) with CONNECT. Go's own proxy handling is disabled, as the tunnel already
// goes through the proxy.
func useForceConnect(transport *http.Transport) {
	transport.DialContext = newConnectDialer(httpproxy.FromEnvironment().ProxyFunc()).DialContext
	transport.Proxy = nil
}

// DialContext dials addr through a CONNECT tunnel, or directly if there is no proxy for addr.
func (d *connectDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	// the proxy is selected by host (NO_PROXY), HTTP_PROXY is used for all connections
	proxyURL, err := d.proxyFunc(&url.URL{Scheme: "http", Host: addr})
	if err != nil {
		return nil, err
	}
	if proxyURL == nil {
		return d.dialer.DialContext(ctx, network, addr)
	}
	if proxyURL.Scheme != "http" {
		return nil, fmt.Errorf("proxy %s: only http:// proxies support CONNECT", proxyURL.Redacted())
	}

	proxyAddr := proxyURL.Host
	if proxyURL.Port() == "" {
		proxyAddr = net.JoinHostPort(proxyURL.Hostname(), "80")
	}

	conn, err := d.dialer.DialContext(ctx, network, proxyAddr)
	if err != nil {
		return nil, err
	}

	// stop the handshake when ctx is done, the connection is closed to end a blocked read or write
	done := make(chan error, 1)
	var tunnel net.Conn
	go func() {
		var err error
		tunnel, err = connect(conn, proxyURL, addr)
		done <- err
	}()

	select {
	case err = <-done:
	case <-ctx.Done():
		_ = conn.Close()
		<-done
		return nil, ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s: CONNECT %s: %w", proxyURL.Redacted(), addr, err)
	}
	return tunnel, nil
}

// connect sends the CONNECT request for addr on conn and checks the response of the proxy.
func connect(conn net.Conn, proxyURL *url.URL, addr string) (net.Conn, error) {
	req := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: addr},
		Host:   addr,
		Header: make(http.Header),
	}
	if proxyURL.User != nil {
		password, _ := proxyURL.User.Password()
		auth := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + password))
		req.Header.Set("Proxy-Authorization", "Basic "+auth)
	}
	if err := req.Write(conn); err != nil {
		return nil, err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("proxy answered %s", resp.Status)
	}

	// the reader may hold data the server sent right after the response
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, reader: br}, nil
	}
	return conn, nil
}

// bufferedConn reads first the data left in reader, then from the connection.
type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}
