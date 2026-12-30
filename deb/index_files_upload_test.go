package deb

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aptly-dev/aptly/utils"

	. "gopkg.in/check.v1"
)

type UploadFilesSuite struct {
	savedPublishConcurrency int
}

var _ = Suite(&UploadFilesSuite{})

func (s *UploadFilesSuite) SetUpTest(c *C) {
	s.savedPublishConcurrency = utils.Config.PublishConcurrency
	utils.Config.PublishConcurrency = 4
}

func (s *UploadFilesSuite) TearDownTest(c *C) {
	utils.Config.PublishConcurrency = s.savedPublishConcurrency
}

type uploadRecordingStorage struct {
	byHashPublishedStorage

	mu       sync.Mutex
	uploaded []string
	failOn   string
	inFlight int
	maxSeen  int

	// With waitFor set, every upload blocks until that many run at once.
	waitFor int
	release chan struct{}
}

func (s *uploadRecordingStorage) PutFile(path, _ string) error {
	s.mu.Lock()
	s.inFlight++
	s.maxSeen = max(s.maxSeen, s.inFlight)
	if s.waitFor > 0 && s.inFlight == s.waitFor {
		close(s.release)
	}
	s.uploaded = append(s.uploaded, path)
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.inFlight--
		s.mu.Unlock()
	}()

	if s.waitFor == 0 {
		time.Sleep(5 * time.Millisecond) // long enough for uploads over the limit to overlap
	} else {
		select {
		case <-s.release:
		case <-time.After(5 * time.Second):
			return errors.New("uploads did not run in parallel")
		}
	}

	if s.failOn != "" && strings.HasSuffix(path, s.failOn) {
		return errors.New("upload refused")
	}
	return nil
}

func newUploadFiles(c *C, storage *uploadRecordingStorage) *indexFiles {
	storage.release = make(chan struct{})
	return newIndexFiles(storage, "dists/squeeze", c.MkDir(), ".tmp", false, nil, true)
}

func (s *UploadFilesSuite) TestCompressedVariantsUploadInParallel(c *C) {
	storage := &uploadRecordingStorage{waitFor: 2}
	files := newUploadFiles(c, storage)
	files.PackageIndex("main", "amd64", false, false, "squeeze")

	c.Assert(files.FinalizeAll(nil, nil), IsNil)
	c.Check(storage.uploaded, HasLen, 2)
	c.Check(files.renameMap, HasLen, 2)
}

func (s *UploadFilesSuite) TestReleaseAndSignaturesUploadInParallel(c *C) {
	storage := &uploadRecordingStorage{waitFor: 3}
	files := newUploadFiles(c, storage)

	c.Assert(files.ReleaseFile().Finalize(&indexFilesSigner{}), IsNil)
	c.Check(storage.uploaded, HasLen, 3)
	c.Check(files.renameMap, DeepEquals, map[string]string{
		filepath.Join("dists/squeeze", "Release.tmp"):     filepath.Join("dists/squeeze", "Release"),
		filepath.Join("dists/squeeze", "Release.tmp.gpg"): filepath.Join("dists/squeeze", "Release.gpg"),
		filepath.Join("dists/squeeze", "InRelease.tmp"):   filepath.Join("dists/squeeze", "InRelease"),
	})
}

func (s *UploadFilesSuite) TestUploadsHonourTheLimit(c *C) {
	utils.Config.PublishConcurrency = 2
	storage := &uploadRecordingStorage{}
	files := newUploadFiles(c, storage)
	for _, arch := range []string{"amd64", "arm64", "i386"} {
		files.PackageIndex("main", arch, false, false, "squeeze")
	}

	c.Assert(files.FinalizeAll(nil, nil), IsNil)
	c.Check(storage.uploaded, HasLen, 6)
	c.Check(storage.maxSeen, Equals, 2)
}

func (s *UploadFilesSuite) TestFailedUploadIsReported(c *C) {
	storage := &uploadRecordingStorage{failOn: "Packages.tmp"}
	files := newUploadFiles(c, storage)
	files.PackageIndex("main", "amd64", false, false, "squeeze")

	c.Assert(files.FinalizeAll(nil, nil), ErrorMatches, "unable to publish file: upload refused")
	c.Check(storage.uploaded, HasLen, 2)
}

type failingSigner struct {
	indexFilesSigner

	detachedSignErr error
}

func (s *failingSigner) DetachedSign(_, _ string) error { return s.detachedSignErr }
func (s *failingSigner) ClearSign(_, _ string) error    { return errors.New("no key") }

func (s *UploadFilesSuite) TestNothingIsUploadedWhenSigningFails(c *C) {
	storage := &uploadRecordingStorage{}
	files := newUploadFiles(c, storage)

	c.Assert(files.ReleaseFile().Finalize(&failingSigner{}), ErrorMatches, "unable to clearsign file: no key")
	c.Assert(files.ReleaseFile().Finalize(&failingSigner{detachedSignErr: errors.New("no agent")}),
		ErrorMatches, "unable to detached sign file: no agent")
	c.Check(storage.uploaded, HasLen, 0)
}

// orderRecordingStorage records when each file is prepared (MkDir) and uploaded.
type orderRecordingStorage struct {
	byHashPublishedStorage

	events []string
}

func (s *orderRecordingStorage) MkDir(string) error {
	s.events = append(s.events, "prepare")
	return nil
}

func (s *orderRecordingStorage) PutFile(string, string) error {
	s.events = append(s.events, "upload")
	return nil
}

func (s *UploadFilesSuite) TestUploadsGoAheadOfFilesStillToPrepare(c *C) {
	utils.Config.PublishConcurrency = 1
	storage := &orderRecordingStorage{}
	files := newIndexFiles(storage, "dists/squeeze", c.MkDir(), ".tmp", false, nil, true)
	for _, arch := range []string{"amd64", "arm64", "i386"} {
		files.PackageIndex("main", arch, false, false, "squeeze")
	}

	c.Assert(files.FinalizeAll(nil, nil), IsNil)
	c.Check(storage.events, DeepEquals, []string{
		"prepare", "upload", "upload",
		"prepare", "upload", "upload",
		"prepare", "upload", "upload",
	})
}

func (s *UploadFilesSuite) TestEmptyDiscardableFileIsNotUploaded(c *C) {
	storage := &uploadRecordingStorage{}
	files := newUploadFiles(c, storage)
	files.ContentsIndex("main", "amd64", false)

	c.Assert(files.FinalizeAll(nil, nil), IsNil)
	c.Check(storage.uploaded, HasLen, 0)
}

func (s *UploadFilesSuite) TestNothingIsUploadedWhenTheTempFileIsUnusable(c *C) {
	storage := &uploadRecordingStorage{}
	files := newUploadFiles(c, storage)

	unwritable := files.PackageIndex("main", "amd64", false, false, "squeeze")
	w, err := unwritable.BufWriter()
	c.Assert(err, IsNil)
	_, err = w.WriteString("Package: a\n")
	c.Assert(err, IsNil)
	c.Assert(unwritable.tempFile.Close(), IsNil)
	c.Check(unwritable.Finalize(nil), ErrorMatches, "unable to write to index file: .*")

	uncompressable := files.PackageIndex("main", "arm64", false, false, "squeeze")
	_, err = uncompressable.BufWriter()
	c.Assert(err, IsNil)
	c.Assert(os.Mkdir(uncompressable.tempFilename+".gz", 0755), IsNil)
	c.Check(uncompressable.Finalize(nil), ErrorMatches, "unable to compress index file: .*")

	missing := files.ReleaseIndex("main", "amd64", false)
	_, err = missing.BufWriter()
	c.Assert(err, IsNil)
	c.Assert(os.Remove(missing.tempFilename), IsNil)
	c.Check(missing.Finalize(nil), ErrorMatches, "unable to collect checksums: .*")

	c.Check(storage.uploaded, HasLen, 0)
}

type failingMkDirStorage struct {
	uploadRecordingStorage

	failMkDir string
}

func (s *failingMkDirStorage) MkDir(path string) error {
	if strings.HasSuffix(path, s.failMkDir) {
		return errors.New("mkdir refused")
	}
	return nil
}

func (s *UploadFilesSuite) TestNothingIsUploadedWhenADirectoryCannotBeCreated(c *C) {
	for _, dir := range []string{"binary-amd64", "SHA256"} {
		storage := &failingMkDirStorage{failMkDir: dir}
		files := newIndexFiles(storage, "dists/squeeze", c.MkDir(), ".tmp", true, []string{"SHA256"}, true)
		files.PackageIndex("main", "amd64", false, false, "squeeze")

		c.Check(files.FinalizeAll(nil, nil), ErrorMatches, "unable to create dir: mkdir refused")
		c.Check(storage.uploaded, HasLen, 0)
	}
}

func (s *UploadFilesSuite) TestByHashFailuresAreReported(c *C) {
	storage := &uploadRecordingStorage{}
	storage.fileExists = func(string) (bool, error) { return false, errors.New("no access") }

	files := newIndexFiles(storage, "dists/squeeze", c.MkDir(), ".tmp", true, []string{"SHA3"}, true)
	files.PackageIndex("main", "amd64", false, false, "squeeze")
	c.Check(files.FinalizeAll(nil, nil), ErrorMatches, `unknown Acquire-By-Hash algorithm "SHA3".*`)
	c.Check(storage.uploaded, HasLen, 0)

	files = newIndexFiles(storage, "dists/squeeze", c.MkDir(), ".tmp", true, []string{"SHA256"}, true)
	files.PackageIndex("main", "amd64", false, false, "squeeze")
	c.Check(files.FinalizeAll(nil, nil), ErrorMatches, "unable to build hash file: .*no access")
	c.Check(storage.uploaded, HasLen, 2)
}
