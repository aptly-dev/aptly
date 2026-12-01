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
