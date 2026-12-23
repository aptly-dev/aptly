package azure

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"

	"github.com/aptly-dev/aptly/aptly"
	. "gopkg.in/check.v1"
)

// FilelistSuite runs against a fake list endpoint, so it needs no Azure account
type FilelistSuite struct{}

var _ = Suite(&FilelistSuite{})

type countingProgress struct {
	aptly.Progress
	count int
}

func (p *countingProgress) AddBar(count int) {
	p.count += count
}

func (s *FilelistSuite) TestFilelistPages(c *C) {
	// the fake caps pages at 3 blobs, the real service at 5000
	const pageSize = 3
	names := []string{"a", "b", "c", "d", "e/f", "g", "h"}
	sum := md5.Sum([]byte("test"))

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		query := r.URL.Query()
		c.Check(query.Get("prefix"), Equals, "lala/pool/")

		size := pageSize
		if maxResults, err := strconv.Atoi(query.Get("maxresults")); err == nil {
			size = min(size, maxResults)
		}
		start, _ := strconv.Atoi(query.Get("marker"))
		end := min(start+size, len(names))

		var body strings.Builder
		body.WriteString(xml.Header + "<EnumerationResults><Blobs>")
		for _, name := range names[start:end] {
			fmt.Fprintf(&body, "<Blob><Name>lala/pool/%s</Name><Properties><Content-MD5>%s</Content-MD5></Properties></Blob>",
				name, base64.StdEncoding.EncodeToString(sum[:]))
		}
		body.WriteString("</Blobs><NextMarker>")
		if end < len(names) {
			body.WriteString(strconv.Itoa(end))
		}
		body.WriteString("</NextMarker></EnumerationResults>")

		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(body.String()))
	}))
	defer server.Close()

	az, err := newAzContext("account", base64.StdEncoding.EncodeToString([]byte("key")), "container", "lala", server.URL)
	c.Assert(err, IsNil)

	progress := &countingProgress{}
	paths, md5s, err := az.internalFilelist("pool", progress)
	c.Assert(err, IsNil)

	c.Check(requests, Equals, 3)
	c.Check(paths, DeepEquals, names)
	c.Assert(md5s, HasLen, len(names))
	for _, got := range md5s {
		c.Check(got, Equals, fmt.Sprintf("%x", sum))
	}
	c.Check(progress.count, Equals, len(names))
}
