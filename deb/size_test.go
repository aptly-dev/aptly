package deb

import (
	"bytes"

	"github.com/aptly-dev/aptly/database"
	"github.com/aptly-dev/aptly/database/goleveldb"

	. "gopkg.in/check.v1"
)

type PackagesSizeSuite struct {
	db         database.Storage
	collection *PackageCollection
}

var _ = Suite(&PackagesSizeSuite{})

func (s *PackagesSizeSuite) SetUpTest(c *C) {
	s.db, _ = goleveldb.NewOpenDB(c.MkDir())
	s.collection = NewPackageCollection(s.db)
}

func (s *PackagesSizeSuite) TearDownTest(c *C) {
	_ = s.db.Close()
}

func (s *PackagesSizeSuite) TestCalculatePackagesSize(c *C) {
	binary := NewPackageFromControlFile(packageStanza.Copy())

	// another version of the same package with the same file: counted once
	stanza := packageStanza.Copy()
	stanza["Version"] = "7.40-3"
	sameFile := NewPackageFromControlFile(stanza)

	stanza, _ = NewControlFileReader(bytes.NewBufferString(sourcePackageMeta), false, false).ReadStanza()
	source, err := NewSourcePackageFromControlFile(stanza)
	c.Assert(err, IsNil)

	list := NewPackageList()
	for _, p := range []*Package{binary, sameFile, source} {
		c.Assert(s.collection.Update(p), IsNil)
		c.Assert(list.Add(p), IsNil)
	}

	size, err := CalculatePackagesSize(NewSplitRefListFromPackageList(list), s.collection)
	c.Assert(err, IsNil)
	// binary 187518 bytes, source files 5 + 3 + 4 bytes
	c.Check(size, DeepEquals, PackagesSize{Packages: 3, Files: 4, Size: 187518 + 12})

	size, err = CalculatePackagesSize(NewSplitRefList(), s.collection)
	c.Assert(err, IsNil)
	c.Check(size, DeepEquals, PackagesSize{})
}

func (s *PackagesSizeSuite) TestCalculatePackagesSizeMissingPackage(c *C) {
	list := NewPackageList()
	c.Assert(list.Add(NewPackageFromControlFile(packageStanza.Copy())), IsNil)

	_, err := CalculatePackagesSize(NewSplitRefListFromPackageList(list), s.collection)
	c.Check(err, ErrorMatches, "unable to load package .*")
}
