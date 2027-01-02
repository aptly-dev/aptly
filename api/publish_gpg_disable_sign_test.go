package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"

	"github.com/aptly-dev/aptly/aptly"
	ctx "github.com/aptly-dev/aptly/context"
	"github.com/aptly-dev/aptly/deb"
	"github.com/gin-gonic/gin"
	"github.com/smira/flag"

	. "gopkg.in/check.v1"
)

type GpgDisableSignAPISuite struct {
	context    *ctx.AptlyContext
	router     http.Handler
	configFile *os.File
	tempDir    string
}

var _ = Suite(&GpgDisableSignAPISuite{})

func (s *GpgDisableSignAPISuite) SetUpSuite(c *C) {
	aptly.Version = "gpgDisableSignAPITest"

	tempDir, err := os.MkdirTemp("", "aptly-gpg-disable-sign-api")
	c.Assert(err, IsNil)
	s.tempDir = tempDir

	file, err := os.CreateTemp("", "aptly-gpg-disable-sign-api-config")
	c.Assert(err, IsNil)
	s.configFile = file

	config := gin.H{
		"rootDir":          tempDir,
		"architectures":    []string{"amd64"},
		"gpgDisableSign":   true,
		"gpgDisableVerify": true,
		"gpgProvider":      "internal",
		"skipLegacyPool":   true,
	}
	jsonString, err := json.Marshal(config)
	c.Assert(err, IsNil)
	_, err = file.Write(jsonString)
	c.Assert(err, IsNil)
	c.Assert(file.Close(), IsNil)

	flags := flag.NewFlagSet("gpgDisableSignAPITestFlags", flag.ContinueOnError)
	flags.Bool("no-lock", true, "disable database locking for test")
	flags.Int("db-open-attempts", 3, "dummy")
	flags.String("config", s.configFile.Name(), "config file")
	flags.String("architectures", "", "dummy")

	context, err := ctx.NewContext(flags)
	c.Assert(err, IsNil)

	s.context = context
	s.router = Router(context)
}

func (s *GpgDisableSignAPISuite) TearDownSuite(c *C) {
	if s.context != nil {
		s.context.Shutdown()
	}
	if s.configFile != nil {
		_ = os.Remove(s.configFile.Name())
	}
	if s.tempDir != "" {
		_ = os.RemoveAll(s.tempDir)
	}
}

func (s *GpgDisableSignAPISuite) SetUpTest(c *C) {
	s.dropTestRepos(c)
	context.Config().GpgDisableSign = true
	context.Config().GpgProvider = "internal"
}

func (s *GpgDisableSignAPISuite) TearDownTest(c *C) {
	s.dropTestRepos(c)
	context.Config().GpgDisableSign = true
	context.Config().GpgProvider = "internal"
}

func (s *GpgDisableSignAPISuite) dropTestRepos(c *C) {
	collectionFactory := s.context.NewCollectionFactory()

	localRepoCollection := collectionFactory.LocalRepoCollection()
	_ = localRepoCollection.ForEach(func(repo *deb.LocalRepo) error {
		_ = localRepoCollection.Drop(repo)
		return nil
	})

	publishedCollection := collectionFactory.PublishedRepoCollection()
	_ = publishedCollection.ForEach(func(published *deb.PublishedRepo) error {
		_ = publishedCollection.Remove(s.context, published.Storage, published.Prefix,
			published.Distribution, collectionFactory, nil, true, true)
		return nil
	})
}

func (s *GpgDisableSignAPISuite) httpRequest(c *C, method string, url string, body []byte) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	var req *http.Request
	var err error

	if body != nil {
		req, err = http.NewRequest(method, url, bytes.NewReader(body))
	} else {
		req, err = http.NewRequest(method, url, nil)
	}
	c.Assert(err, IsNil)
	req.Header.Add("Content-Type", "application/json")
	s.router.ServeHTTP(w, req)
	return w
}

func (s *GpgDisableSignAPISuite) publicDistPath(c *C, prefix, distribution string) string {
	publishedStorage, err := s.context.GetPublishedStorage("")
	c.Assert(err, IsNil)
	publicPath := publishedStorage.(aptly.FileSystemPublishedStorage).PublicPath()
	return filepath.Join(publicPath, prefix, "dists", distribution)
}

func (s *GpgDisableSignAPISuite) assertUnsignedRelease(c *C, prefix, distribution string) {
	distPath := s.publicDistPath(c, prefix, distribution)

	_, err := os.Stat(filepath.Join(distPath, "Release"))
	c.Check(err, IsNil)

	_, err = os.Stat(filepath.Join(distPath, "InRelease"))
	c.Check(os.IsNotExist(err), Equals, true)

	_, err = os.Stat(filepath.Join(distPath, "Release.gpg"))
	c.Check(os.IsNotExist(err), Equals, true)
}

func (s *GpgDisableSignAPISuite) TestGetSignerHonorsGpgDisableSignWhenSkipFalse(c *C) {
	c.Assert(context.Config(), NotNil)
	c.Assert(context.Config().GpgDisableSign, Equals, true)

	signer, err := getSigner(&signingParams{Skip: false})
	c.Assert(err, IsNil)
	c.Check(signer, IsNil)
}

func (s *GpgDisableSignAPISuite) TestGetSignerHonorsGpgDisableSignWhenSigningOmitted(c *C) {
	c.Assert(context.Config(), NotNil)
	c.Assert(context.Config().GpgDisableSign, Equals, true)

	var omitted signingParams
	signer, err := getSigner(&omitted)
	c.Assert(err, IsNil)
	c.Check(signer, IsNil)
}

func (s *GpgDisableSignAPISuite) TestGetSignerSkipTrueStillReturnsNil(c *C) {
	context.Config().GpgDisableSign = false

	signer, err := getSigner(&signingParams{Skip: true})
	c.Assert(err, IsNil)
	c.Check(signer, IsNil)
}

func (s *GpgDisableSignAPISuite) TestGetSignerDoesNotShortCircuitWhenSigningEnabled(c *C) {
	context.Config().GpgDisableSign = false
	context.Config().GpgProvider = "internal"

	signer, err := getSigner(&signingParams{Skip: false})
	c.Check(signer == nil && err == nil, Equals, false)
}

func (s *GpgDisableSignAPISuite) TestPublishAndUpdateOmitSigningWhenGpgDisableSign(c *C) {
	c.Assert(context.Config().GpgDisableSign, Equals, true)

	repoName := "unsigned-repo"
	distribution := "bookworm"
	prefix := "unsigned"

	createBody, err := json.Marshal(gin.H{
		"Name":                repoName,
		"DefaultDistribution": distribution,
		"DefaultComponent":    "main",
	})
	c.Assert(err, IsNil)
	resp := s.httpRequest(c, "POST", "/api/repos", createBody)
	c.Assert(resp.Code, Equals, 201, Commentf("create repo: %s", resp.Body.String()))

	publishBody, err := json.Marshal(gin.H{
		"SourceKind":    "local",
		"Distribution":  distribution,
		"Architectures": []string{"amd64"},
		"Sources": []gin.H{
			{"Component": "main", "Name": repoName},
		},
	})
	c.Assert(err, IsNil)
	resp = s.httpRequest(c, "POST", "/api/publish/"+prefix, publishBody)
	c.Assert(resp.Code, Equals, 201, Commentf("publish: %s", resp.Body.String()))
	s.assertUnsignedRelease(c, prefix, distribution)

	updateBody, err := json.Marshal(gin.H{
		"ForceOverwrite": true,
	})
	c.Assert(err, IsNil)
	resp = s.httpRequest(c, "PUT", "/api/publish/"+prefix+"/"+distribution, updateBody)
	c.Assert(resp.Code, Equals, 200, Commentf("update put: %s", resp.Body.String()))
	s.assertUnsignedRelease(c, prefix, distribution)

	resp = s.httpRequest(c, "POST", "/api/publish/"+prefix+"/"+distribution+"/update", updateBody)
	c.Assert(resp.Code, Equals, 200, Commentf("update post: %s", resp.Body.String()))
	s.assertUnsignedRelease(c, prefix, distribution)
}
