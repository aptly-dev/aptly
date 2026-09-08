package http

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/aptly-dev/aptly/aptly"
	"github.com/aptly-dev/aptly/utils"
	"github.com/cavaliergopher/grab/v3"
	"github.com/mxk/go-flowrate/flowrate"
	"github.com/pkg/errors"
	"github.com/smira/go-ftp-protocol/protocol"
)

// Check interface
var (
	_ aptly.Downloader = (*downloaderImpl)(nil)
)

// downloaderImpl is implementation of Downloader interface
type downloaderImpl struct {
	progress             aptly.Progress
	aggWriter            io.Writer
	maxTries             int
	client               *http.Client
	jfrogRemoteAuthHosts []string
	jfrogUsername        string
	jfrogPassword        string
	jfrogAccessToken     string
}

func ForceProxyConnectDialContext(ctx context.Context, network, addr string) (net.Conn, error) {

	// Get the proxy URL
	dialURL, err := url.Parse(os.Getenv("HTTP_PROXY"))
	if err != nil {
		return nil, err
	}

	// Connect to the proxy
	proxyTunnel, err := net.Dial("tcp", dialURL.Hostname()+":"+dialURL.Port())
	if err != nil {
		return nil, err
	}

	// Send a CONNECT request
	connectReq := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr)
	if _, err := proxyTunnel.Write([]byte(connectReq)); err != nil {
		err = proxyTunnel.Close()
		if err != nil {
			return nil, err
		}
		return nil, err
	}

	// Read the response to the CONNECT request
	br := bufio.NewReader(proxyTunnel)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		err = proxyTunnel.Close()
		if err != nil {
			return nil, err
		}
		return nil, err
	}

	// Verify the successful (HTTP 200) response
	if !strings.Contains(statusLine, "200") {
		err = proxyTunnel.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("proxy CONNECT failed: %s", statusLine)
	}

	// Consume the headers until blank line
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			err = proxyTunnel.Close()
			if err != nil {
				return nil, err
			}
			return nil, err
		}
		if line == "\r\n" {
			break
		}
	}

	return proxyTunnel, nil
}

// NewDownloader creates new instance of Downloader which specified number
// of threads and download limit in bytes/sec
func NewDownloader(downLimit int64, maxTries int, progress aptly.Progress) aptly.Downloader {
	return NewDownloaderWithJfrogAuth(downLimit, maxTries, progress, nil, "", "", "")
}

// NewDownloaderWithJfrogAuth creates a downloader that authenticates requests to configured JFrog hosts.
func NewDownloaderWithJfrogAuth(downLimit int64, maxTries int, progress aptly.Progress,
	jfrogRemoteAuthHosts []string, jfrogUsername, jfrogPassword, jfrogAccessToken string) aptly.Downloader {
	transport := http.Transport{}
	transport.Proxy = http.DefaultTransport.(*http.Transport).Proxy
	if os.Getenv("HTTP_PROXY") != "" && strings.EqualFold(os.Getenv("HTTP_PROXY_FORCE_CONNECT"), "true") {
		// NOTE When defining both HTTP_PROXY and HTTP_PROXY_FORCE_CONNECT,
		// the Proxy function always returns a nil URL, thus disabling
		// Golang's internal Proxy facilities, even with HTTPS.
		//
		// However, the ForceProxyConnectDialContext works
		// independently of the destination's URL's scheme.
		//
		// In any case, it is probably better to only define
		// HTTP_PROXY_FORCE_CONNECT when using an http:// URL and not
		// with https:// ones.
		transport.DialContext = ForceProxyConnectDialContext
		transport.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	}
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.TLSHandshakeTimeout = http.DefaultTransport.(*http.Transport).TLSHandshakeTimeout
	transport.ExpectContinueTimeout = http.DefaultTransport.(*http.Transport).ExpectContinueTimeout
	transport.DisableCompression = true
	initTransport(&transport)
	transport.RegisterProtocol("ftp", &protocol.FTPRoundTripper{})
	transport.RegisterProtocol("ar+https", NewGCPRoundTripper(&transport))

	downloader := &downloaderImpl{
		progress:             progress,
		maxTries:             maxTries,
		aggWriter:            io.Writer(progress),
		jfrogRemoteAuthHosts: jfrogRemoteAuthHosts,
		jfrogUsername:        jfrogUsername,
		jfrogPassword:        jfrogPassword,
		jfrogAccessToken:     jfrogAccessToken,
		client: &http.Client{
			Transport: &transport,
		},
	}

	if progress == nil {
		downloader.aggWriter = io.Discard
	}
	if downLimit > 0 {
		downloader.aggWriter = flowrate.NewWriter(downloader.aggWriter, downLimit)
	}

	downloader.client.CheckRedirect = downloader.checkRedirect

	return downloader
}

func (downloader *downloaderImpl) checkRedirect(req *http.Request, _ []*http.Request) error {
	if downloader.progress != nil {
		downloader.progress.Printf("Following redirect to %s...\n", req.URL.Redacted())
	}

	return nil
}

// GetProgress returns Progress object
func (downloader *downloaderImpl) GetProgress() aptly.Progress {
	return downloader.progress
}

// GetLength of given url
func (downloader *downloaderImpl) GetLength(ctx context.Context, url string) (int64, error) {
	req, err := downloader.newRequest(ctx, "HEAD", url)
	if err != nil {
		return -1, err
	}

	var resp *http.Response

	maxTries := downloader.maxTries
	for maxTries > 0 {
		resp, err = downloader.client.Do(req)
		if err != nil && retryableError(err) {
			maxTries--
		} else {
			// stop retrying
			break
		}
	}

	if err != nil {
		return -1, errors.Wrap(err, redactURL(url))
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return -1, &Error{Code: resp.StatusCode, URL: url}
	}

	if resp.ContentLength < 0 {
		// an existing, but zero-length file can be reported with ContentLength -1
		if resp.StatusCode == 200 && resp.ContentLength == -1 {
			return 0, nil
		}
		return -1, fmt.Errorf("could not determine length of %s", redactURL(url))
	}

	return resp.ContentLength, nil
}

// Download starts new download task
func (downloader *downloaderImpl) Download(ctx context.Context, url string, destination string) error {
	return downloader.DownloadWithChecksum(ctx, url, destination, nil, false)
}

func retryableError(err error) bool {
	// unwrap errors.Wrap
	err = errors.Cause(err)

	// unwrap *url.Error
	if wrapped, ok := err.(*url.Error); ok {
		err = wrapped.Err
	}

	switch err {
	case context.Canceled:
		return false
	case io.EOF:
		return true
	case io.ErrUnexpectedEOF:
		return true
	}

	switch e := err.(type) {
	case *Error:
		return retryableStatusCode(e.Code)
	case grab.StatusCodeError:
		return retryableStatusCode(int(e))
	case *net.OpError:
		return true
	case syscall.Errno:
		return true
	case net.Error:
		return true
	}
	// Note: make all errors retryable
	return true
}

// retryableStatusCode reports whether a request that failed with this HTTP
// status code can succeed when sent again: server errors (5xx), 408 Request
// Timeout and 429 Too Many Requests. Other client errors (e.g. 404 for a
// missing InRelease) are permanent, so the caller can fall back right away.
func retryableStatusCode(code int) bool {
	return code >= 500 || code == http.StatusRequestTimeout || code == http.StatusTooManyRequests
}

func (downloader *downloaderImpl) newRequest(ctx context.Context, method, url string) (*http.Request, error) {
	req, err := http.NewRequest(method, url, nil)

	if err != nil {
		return nil, errors.Wrap(err, redactURL(url))
	}
	req.Close = true
	req = req.WithContext(ctx)
	downloader.addJfrogAuthentication(req)

	// Some servers (Amazon S3) read a literal "+" in a path as a space, so keep
	// it percent-encoded. RawPath does this without hiding the host the way
	// URL.Opaque does, so error messages still show the full URL.
	req.URL.RawPath = strings.ReplaceAll(req.URL.EscapedPath(), "+", "%2b")

	return req, nil
}

func (downloader *downloaderImpl) addJfrogAuthentication(req *http.Request) {
	for _, host := range downloader.jfrogRemoteAuthHosts {
		if !strings.EqualFold(req.URL.Hostname(), host) {
			continue
		}

		if downloader.jfrogAccessToken != "" {
			req.Header.Set("Authorization", "Bearer "+downloader.jfrogAccessToken)
		} else if downloader.jfrogUsername != "" && downloader.jfrogPassword != "" {
			req.SetBasicAuth(downloader.jfrogUsername, downloader.jfrogPassword)
		}
		return
	}
}

// DownloadWithChecksum starts new download task with checksum verification
func (downloader *downloaderImpl) DownloadWithChecksum(ctx context.Context, url string, destination string,
	expected *utils.ChecksumInfo, ignoreMismatch bool) error {

	if downloader.progress != nil {
		downloader.progress.Printf("Downloading: %s\n", redactURL(url))
		defer downloader.progress.Flush()
	}
	req, err := downloader.newRequest(ctx, "GET", url)
	if err != nil {
		return err
	}

	var temppath string
	maxTries := downloader.maxTries
	const delayMax = time.Duration(5 * time.Minute)
	delay := time.Duration(1 * time.Second)
	const delayMultiplier = 2
	for maxTries > 0 {
		temppath, err = downloader.download(req, url, destination, expected, ignoreMismatch)
		if err == nil || !retryableError(err) {
			break
		}
		maxTries--
		if maxTries == 0 {
			// no tries left, do not wait for nothing
			break
		}
		if downloader.progress != nil {
			downloader.progress.Printf("Error (retrying, %d tries left): %s\n", maxTries, err)
		}
		time.Sleep(delay)
		// Sleep exponentially at the next retry, but no longer than delayMax
		delay *= delayMultiplier
		if delay > delayMax {
			delay = delayMax
		}
	}

	// errors from download() already contain the url
	if err != nil {
		if downloader.progress != nil {
			downloader.progress.Printf("Download Error: %s\n", err)
		}
		return err
	}

	err = os.Rename(temppath, destination)
	if err != nil {
		_ = os.Remove(temppath)
		return errors.Wrap(err, redactURL(url))
	}

	return nil
}

func (downloader *downloaderImpl) download(req *http.Request, url, destination string, expected *utils.ChecksumInfo, ignoreMismatch bool) (string, error) {
	resp, err := downloader.client.Do(req)
	if err != nil {
		return "", errors.Wrap(err, redactURL(url))
	}
	if resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", &Error{Code: resp.StatusCode, URL: url}
	}

	err = os.MkdirAll(filepath.Dir(destination), 0777)
	if err != nil {
		return "", errors.Wrap(err, redactURL(url))
	}

	temppath := destination + ".down"

	outfile, err := os.Create(temppath)
	if err != nil {
		return "", errors.Wrap(err, redactURL(url))
	}
	defer func() {
		_ = outfile.Close()
	}()

	checksummer := utils.NewChecksumWriter()
	writers := []io.Writer{outfile, downloader.aggWriter}

	if expected != nil {
		writers = append(writers, checksummer)
	}

	w := io.MultiWriter(writers...)

	_, err = io.Copy(w, resp.Body)
	if err != nil {
		_ = os.Remove(temppath)
		return "", errors.Wrap(err, redactURL(url))
	}

	if expected != nil {
		actual := checksummer.Sum()

		if actual.Size != expected.Size {
			err = fmt.Errorf("%s: size check mismatch %d != %d", redactURL(url), actual.Size, expected.Size)
		} else if expected.MD5 != "" && actual.MD5 != expected.MD5 {
			err = fmt.Errorf("%s: md5 hash mismatch %#v != %#v", redactURL(url), actual.MD5, expected.MD5)
		} else if expected.SHA1 != "" && actual.SHA1 != expected.SHA1 {
			err = fmt.Errorf("%s: sha1 hash mismatch %#v != %#v", redactURL(url), actual.SHA1, expected.SHA1)
		} else if expected.SHA256 != "" && actual.SHA256 != expected.SHA256 {
			err = fmt.Errorf("%s: sha256 hash mismatch %#v != %#v", redactURL(url), actual.SHA256, expected.SHA256)
		} else if expected.SHA512 != "" && actual.SHA512 != expected.SHA512 {
			err = fmt.Errorf("%s: sha512 hash mismatch %#v != %#v", redactURL(url), actual.SHA512, expected.SHA512)
		}

		if err != nil {
			if ignoreMismatch {
				if downloader.progress != nil {
					downloader.progress.Printf("WARNING: %s\n", err.Error())
				}
			} else {
				_ = os.Remove(temppath)
				return "", err
			}
		} else {
			// update checksums if they match, so that they contain exactly expected set
			*expected = actual
		}
	}

	return temppath, nil
}
