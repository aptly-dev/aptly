package deb

import (
	"github.com/aptly-dev/aptly/aptly"
	"github.com/aptly-dev/aptly/database"
	"github.com/aptly-dev/aptly/database/goleveldb"
	"github.com/aptly-dev/aptly/files"

	. "gopkg.in/check.v1"
)

type ImportSuite struct {
	db                database.Storage
	packageCollection *PackageCollection
	reporter          *aptly.RecordingResultReporter
}

var _ = Suite(&ImportSuite{})

func (s *ImportSuite) SetUpTest(c *C) {
	s.db, _ = goleveldb.NewOpenDB(c.MkDir())
	s.packageCollection = NewPackageCollection(s.db)
	s.reporter = &aptly.RecordingResultReporter{
		Warnings:     []string{},
		AddedLines:   []string{},
		RemovedLines: []string{},
	}
}

func (s *ImportSuite) TearDownTest(c *C) {
	_ = s.db.Close()
}

func (s *ImportSuite) TestImportPackageFilesRejectsInvalidVersion(c *C) {
	list := NewPackageList()

	files := []FileWithSize{{Path: "testdata/import/invalid-version.dsc"}}
	processedFiles, failedFiles, err := ImportPackageFiles(
		list, files, false, &NullVerifier{},
		nil, s.packageCollection, s.reporter, nil, nil,
		func(database.ReaderWriter) aptly.ChecksumStorage { return nil })

	c.Assert(err, IsNil)
	c.Check(processedFiles, HasLen, 0)
	c.Check(failedFiles, DeepEquals, []string{"testdata/import/invalid-version.dsc"})
	c.Check(s.reporter.Warnings, DeepEquals, []string{
		"Version number ('1.2.3-') for the 'aptly-test-invalid-version' package is invalid",
	})
}

func (s *ImportSuite) TestImportPackageFilesRejectsInvalidMetadata(c *C) {
	list := NewPackageList()

	packageFiles := []FileWithSize{{Path: "testdata/import/invalid-source.dsc"}}
	processedFiles, failedFiles, err := ImportPackageFiles(
		list, packageFiles, false, &NullVerifier{},
		files.NewPackagePool(c.MkDir(), false), s.packageCollection, s.reporter, nil, nil,
		func(database.ReaderWriter) aptly.ChecksumStorage { return files.NewMockChecksumStorage() })

	c.Assert(err, IsNil)
	c.Check(processedFiles, HasLen, 0)
	c.Check(failedFiles, DeepEquals, []string{"testdata/import/invalid-source.dsc"})
	c.Check(s.reporter.Warnings, HasLen, 1)
	c.Check(s.reporter.Warnings[0], Matches, "Invalid package metadata on testdata/import/invalid-source.dsc: .* is not a valid directory name")
}
