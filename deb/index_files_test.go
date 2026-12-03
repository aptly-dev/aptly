package deb

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/aptly-dev/aptly/aptly"
	"github.com/aptly-dev/aptly/utils"

	. "gopkg.in/check.v1"
)

type IndexFilesSuite struct{}

var _ = Suite(&IndexFilesSuite{})

type indexFilesProgress struct {
	initCount     int64
	addCount      int
	shutdownCount int
}

func (p *indexFilesProgress) Write(b []byte) (int, error) { return len(b), nil }
func (p *indexFilesProgress) Start()                      {}
func (p *indexFilesProgress) Shutdown()                   {}
func (p *indexFilesProgress) Flush()                      {}
func (p *indexFilesProgress) InitBar(count int64, _ bool, _ aptly.BarType) {
	p.initCount = count
}
func (p *indexFilesProgress) ShutdownBar() { p.shutdownCount++ }
func (p *indexFilesProgress) AddBar(count int) {
	p.addCount += count
}
func (p *indexFilesProgress) SetBar(int)                           {}
func (p *indexFilesProgress) Printf(string, ...interface{})        {}
func (p *indexFilesProgress) ColoredPrintf(string, ...interface{}) {}
func (p *indexFilesProgress) PrintfStdErr(string, ...interface{})  {}

type indexFilesSigner struct{}

func (s *indexFilesSigner) Init() error                  { return nil }
func (s *indexFilesSigner) SetKey(string)                {}
func (s *indexFilesSigner) SetKeyRing(string, string)    {}
func (s *indexFilesSigner) SetPassphrase(string, string) {}
func (s *indexFilesSigner) SetBatch(bool)                {}
func (s *indexFilesSigner) DetachedSign(_, destination string) error {
	return os.WriteFile(destination, []byte("signature"), 0644)
}
func (s *indexFilesSigner) ClearSign(_, destination string) error {
	return os.WriteFile(destination, []byte("clearsign"), 0644)
}

type byHashPublishedStorage struct {
	fileExists func(string) (bool, error)
	hardLink   func(string, string) error
	symLink    func(string, string) error
	readLink   func(string) (string, error)
}

var _ aptly.PublishedStorage = (*byHashPublishedStorage)(nil)

func (s *byHashPublishedStorage) MkDir(string) error                      { return nil }
func (s *byHashPublishedStorage) PutFile(string, string) error            { return nil }
func (s *byHashPublishedStorage) RemoveDirs(string, aptly.Progress) error { return nil }
func (s *byHashPublishedStorage) Remove(string) error                     { return nil }
func (s *byHashPublishedStorage) Filelist(string) ([]string, error)       { return nil, nil }
func (s *byHashPublishedStorage) RenameFile(string, string) error         { return nil }
func (s *byHashPublishedStorage) LinkFromPool(string, string, string, aptly.PackagePool, string, utils.ChecksumInfo, bool) error {
	return nil
}

func (s *byHashPublishedStorage) FileExists(path string) (bool, error) {
	return s.fileExists(path)
}

func (s *byHashPublishedStorage) HardLink(src, dst string) error {
	return s.hardLink(src, dst)
}

func (s *byHashPublishedStorage) SymLink(src, dst string) error {
	return s.symLink(src, dst)
}

func (s *byHashPublishedStorage) ReadLink(path string) (string, error) {
	return s.readLink(path)
}

func byHashIndexFile(storage aptly.PublishedStorage) *indexFile {
	return &indexFile{
		parent: &indexFiles{
			publishedStorage: storage,
			basePath:         "",
			suffix:           "",
		},
		relativePath: filepath.Join("main", "Contents-amd64"),
	}
}

func (s *IndexFilesSuite) TestHashAlgorithmsDefaultsToAll(c *C) {
	// Unset must behave exactly as aptly did before the set was configurable,
	// so an existing config keeps writing all four.
	for _, files := range []*indexFiles{{}, {byHashAlgorithms: []string{}}} {
		got, err := files.hashAlgorithms()
		c.Check(err, IsNil)
		c.Check(got, DeepEquals, []string{"MD5Sum", "SHA1", "SHA256", "SHA512"})
	}
}

func (s *IndexFilesSuite) TestHashAlgorithmsHonoursTheConfiguredSet(c *C) {
	got, err := (&indexFiles{byHashAlgorithms: []string{"SHA256"}}).hashAlgorithms()
	c.Check(err, IsNil)
	c.Check(got, DeepEquals, []string{"SHA256"})

	got, err = (&indexFiles{byHashAlgorithms: []string{"SHA256", "SHA512"}}).hashAlgorithms()
	c.Check(err, IsNil)
	c.Check(got, DeepEquals, []string{"SHA256", "SHA512"})
}

func (s *IndexFilesSuite) TestHashAlgorithmsIsOrderedIndependentlyOfConfig(c *C) {
	// The directories are created in one loop and the entries written in
	// another. If the order came from the config those two could disagree,
	// so it is fixed here whatever order the user listed.
	got, err := (&indexFiles{byHashAlgorithms: []string{"SHA512", "MD5Sum", "SHA256"}}).hashAlgorithms()
	c.Check(err, IsNil)
	c.Check(got, DeepEquals, []string{"MD5Sum", "SHA256", "SHA512"})
}

func (s *IndexFilesSuite) TestHashAlgorithmsRejectsUnknownNames(c *C) {
	// Loudly, not by skipping. Filtering a typo would produce "no by-hash
	// entries for that algorithm", which is indistinguishable from having
	// deliberately configured it away.
	_, err := (&indexFiles{byHashAlgorithms: []string{"SHA256", "SHA3"}}).hashAlgorithms()
	c.Check(err, ErrorMatches, `unknown Acquire-By-Hash algorithm "SHA3".*`)

	_, err = (&indexFiles{byHashAlgorithms: []string{"sha256"}}).hashAlgorithms()
	c.Check(err, NotNil)
}

func (s *IndexFilesSuite) TestFinalizeAllPublishesIndexesInParallel(c *C) {
	files := newIndexFiles(&byHashPublishedStorage{}, "dists/squeeze", c.MkDir(), ".tmp", false, nil, true)

	skelWriter, err := files.SkelIndex("main", "i18n/Index").BufWriter()
	c.Assert(err, IsNil)
	_, err = skelWriter.WriteString("Index: main\n")
	c.Assert(err, IsNil)

	releaseWriter, err := files.ReleaseIndex("main", "amd64", false).BufWriter()
	c.Assert(err, IsNil)
	_, err = releaseWriter.WriteString("Archive: squeeze\n")
	c.Assert(err, IsNil)

	progress := &indexFilesProgress{}
	c.Assert(files.FinalizeAll(progress, nil), IsNil)

	c.Check(progress.initCount, Equals, int64(2))
	c.Check(progress.addCount, Equals, 2)
	c.Check(progress.shutdownCount, Equals, 1)
	c.Check(files.generatedFile(filepath.Join("main", "i18n", "Index")).MD5, Not(Equals), "")
	c.Check(files.generatedFile(filepath.Join("main", "binary-amd64", "Release")).MD5, Not(Equals), "")
	c.Check(files.renameMap[filepath.Join("dists/squeeze", "main", "i18n", "Index.tmp")],
		Equals, filepath.Join("dists/squeeze", "main", "i18n", "Index"))
	c.Check(files.indexes, HasLen, 0)
}

func (s *IndexFilesSuite) TestFinalizeAllSignsSerialIndexesAfterParallelIndexes(c *C) {
	files := newIndexFiles(&byHashPublishedStorage{}, "dists/squeeze", c.MkDir(), ".tmp", false, nil, true)

	parallelWriter, err := files.SkelIndex("main", "i18n/Index").BufWriter()
	c.Assert(err, IsNil)
	_, err = parallelWriter.WriteString("Index: main\n")
	c.Assert(err, IsNil)

	signedWriter, err := files.PackageIndex("main", "amd64", false, true, aptly.DistributionFocal).BufWriter()
	c.Assert(err, IsNil)
	_, err = signedWriter.WriteString("installer checksum\n")
	c.Assert(err, IsNil)

	progress := &indexFilesProgress{}
	c.Assert(files.FinalizeAll(progress, &indexFilesSigner{}), IsNil)

	c.Check(progress.initCount, Equals, int64(2))
	c.Check(progress.addCount, Equals, 2)
	c.Check(progress.shutdownCount, Equals, 1)
	c.Check(files.renameMap[filepath.Join("dists/squeeze", "main", "installer-amd64", "current", "legacy-images", "SHA256SUMS.tmp.gpg")],
		Equals, filepath.Join("dists/squeeze", "main", "installer-amd64", "current", "legacy-images", "SHA256SUMS.gpg"))
	c.Check(files.indexes, HasLen, 0)
}

func (s *IndexFilesSuite) TestPackageIndexByHashTreatsConcurrentHardlinkAsSuccess(c *C) {
	fileExistsCalls := 0
	sumPath := filepath.Join("main", "by-hash", "MD5Sum", "abc123")
	storage := &byHashPublishedStorage{
		fileExists: func(path string) (bool, error) {
			if path != sumPath {
				return false, nil
			}
			fileExistsCalls++
			return fileExistsCalls > 1, nil
		},
		hardLink: func(src, dst string) error {
			c.Check(src, Equals, filepath.Join("main", "Contents-amd64.gz"))
			c.Check(dst, Equals, sumPath)
			return os.ErrExist
		},
		symLink: func(src, dst string) error {
			c.Check(src, Equals, sumPath)
			c.Check(dst, Equals, filepath.Join("main", "by-hash", "MD5Sum", "Contents-amd64.gz"))
			return nil
		},
		readLink: func(string) (string, error) {
			c.Fatalf("ReadLink should not be called")
			return "", nil
		},
	}

	err := packageIndexByHash(byHashIndexFile(storage), ".gz", "MD5Sum", "abc123")
	c.Check(err, IsNil)
	c.Check(fileExistsCalls, Equals, 2)
}

func (s *IndexFilesSuite) TestPackageIndexByHashReportsConcurrentHardlinkCheckError(c *C) {
	fileExistsCalls := 0
	storage := &byHashPublishedStorage{
		fileExists: func(path string) (bool, error) {
			fileExistsCalls++
			if fileExistsCalls == 2 {
				return false, fmt.Errorf("stat failed")
			}
			return false, nil
		},
		hardLink: func(src, dst string) error { return os.ErrExist },
		symLink:  func(src, dst string) error { return nil },
		readLink: func(string) (string, error) {
			return "", nil
		},
	}

	err := packageIndexByHash(byHashIndexFile(storage), ".gz", "MD5Sum", "abc123")
	c.Check(err, ErrorMatches, "Acquire-By-Hash: error checking exists of file .*: stat failed")
}

func (s *IndexFilesSuite) TestPackageIndexByHashTreatsExistingSymlinkAsSuccess(c *C) {
	storage := &byHashPublishedStorage{
		fileExists: func(path string) (bool, error) { return false, nil },
		hardLink:   func(src, dst string) error { return nil },
		symLink: func(src, dst string) error {
			c.Check(src, Equals, filepath.Join("main", "by-hash", "MD5Sum", "abc123"))
			c.Check(dst, Equals, filepath.Join("main", "by-hash", "MD5Sum", "Contents-amd64.gz"))
			return os.ErrExist
		},
		readLink: func(path string) (string, error) {
			c.Check(path, Equals, filepath.Join("main", "by-hash", "MD5Sum", "Contents-amd64.gz"))
			return filepath.Join("main", "by-hash", "MD5Sum", "abc123"), nil
		},
	}

	err := packageIndexByHash(byHashIndexFile(storage), ".gz", "MD5Sum", "abc123")
	c.Check(err, IsNil)
}

func (s *IndexFilesSuite) TestPackageIndexByHashReportsExistingSymlinkReadError(c *C) {
	storage := &byHashPublishedStorage{
		fileExists: func(path string) (bool, error) { return false, nil },
		hardLink:   func(src, dst string) error { return nil },
		symLink:    func(src, dst string) error { return os.ErrExist },
		readLink:   func(path string) (string, error) { return "", fmt.Errorf("readlink failed") },
	}

	err := packageIndexByHash(byHashIndexFile(storage), ".gz", "MD5Sum", "abc123")
	c.Check(err, ErrorMatches, "Acquire-By-Hash: error reading symlink .*: readlink failed")
}

func (s *IndexFilesSuite) TestPackageIndexByHashReportsExistingSymlinkWrongTarget(c *C) {
	storage := &byHashPublishedStorage{
		fileExists: func(path string) (bool, error) { return false, nil },
		hardLink:   func(src, dst string) error { return nil },
		symLink:    func(src, dst string) error { return os.ErrExist },
		readLink:   func(path string) (string, error) { return filepath.Join("main", "by-hash", "MD5Sum", "other"), nil },
	}

	err := packageIndexByHash(byHashIndexFile(storage), ".gz", "MD5Sum", "abc123")
	c.Check(err, ErrorMatches, "Acquire-By-Hash: error creating symlink .*: file already exists")
}
