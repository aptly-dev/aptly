package deb

import (
	"errors"
	"regexp"
	"sort"
	"strings"

	. "gopkg.in/check.v1"
)

type containsChecker struct {
	*CheckerInfo
}

func (c *containsChecker) Check(params []interface{}, names []string) (result bool, error string) {
	var (
		pkgSlice1 []*Package
		pkgSlice2 []*Package
		ok        bool
	)

	pkgMap := make(map[*Package]bool)

	pkgSlice1, ok = params[0].([]*Package)
	if !ok {
		return false, "The first parameter is not a Package slice"
	}
	pkgSlice2, ok = params[1].([]*Package)
	if !ok {
		return false, "The second parameter is not a Package slice"
	}

	for _, pkg := range pkgSlice2 {
		pkgMap[pkg] = true
	}

	for _, pkg := range pkgSlice1 {
		if _, ok := pkgMap[pkg]; !ok {
			return false, ""
		}
	}
	return true, ""
}

var Contains = &containsChecker{&CheckerInfo{Name: "Contains", Params: []string{"Container", "Expected to contain"}}}

type PackageListSuite struct {
	// Simple list with "real" packages from stanzas
	list                   *PackageList
	p1, p2, p3, p4, p5, p6 *Package

	// Mocked packages in list
	packages       []*Package
	packages2      []*Package
	sourcePackages []*Package
	il             *PackageList
	il2            *PackageList
}

var _ = Suite(&PackageListSuite{})

func (s *PackageListSuite) SetUpTest(c *C) {
	s.list = NewPackageList()

	s.p1 = NewPackageFromControlFile(packageStanza.Copy())
	s.p2 = NewPackageFromControlFile(packageStanza.Copy())
	stanza := packageStanza.Copy()
	stanza["Package"] = "mars-invaders"
	s.p3 = NewPackageFromControlFile(stanza)
	stanza = packageStanza.Copy()
	stanza["Source"] = "unknown-planet"
	s.p4 = NewPackageFromControlFile(stanza)
	stanza = packageStanza.Copy()
	stanza["Package"] = "lonely-strangers"
	s.p5 = NewPackageFromControlFile(stanza)
	stanza = packageStanza.Copy()
	stanza["Version"] = "99.1"
	s.p6 = NewPackageFromControlFile(stanza)

	s.il = NewPackageList()
	s.packages = []*Package{
		{Name: "lib", Version: "1.0", Architecture: "i386", Source: "lib (0.9)", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}, Depends: []string{"mail-agent"}}},
		{Name: "dpkg", Version: "1.7", Architecture: "i386", Provides: []string{"package-installer"}, deps: &PackageDependencies{}},
		{Name: "data", Version: "1.1~bp1", Architecture: "all", Source: "app", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}}},
		{Name: "app", Version: "1.1~bp1", Architecture: "i386", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}, Depends: []string{"lib (>> 0.9)", "data (>= 1.0)"}}},
		{Name: "mailer", Version: "3.5.8", Architecture: "i386", Source: "postfix (1.3)", Provides: []string{"mail-agent"}, deps: &PackageDependencies{}},
		{Name: "app", Version: "1.1~bp1", Architecture: "amd64", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}, Depends: []string{"lib (>> 0.9)", "data (>= 1.0)"}}},
		{Name: "app", Version: "1.1~bp1", Architecture: "arm", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}, Depends: []string{"lib (>> 0.9) | libx (>= 1.5)", "data (>= 1.0) | mail-agent"}}},
		{Name: "app", Version: "1.0", Architecture: "s390", deps: &PackageDependencies{PreDepends: []string{"dpkg >= 1.6)"}, Depends: []string{"lib (>> 0.9)", "data (>= 1.0)"}}},
		{Name: "aa", Version: "2.0-1", Architecture: "i386", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}}},
		{Name: "dpkg", Version: "1.6.1-3", Architecture: "amd64", Provides: []string{"package-installer"}, deps: &PackageDependencies{}},
		{Name: "libx", Version: "1.5", Architecture: "arm", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}}},
		{Name: "dpkg", Version: "1.6.1-3", Architecture: "arm", Provides: []string{"package-installer"}, deps: &PackageDependencies{}},
		{Name: "dpkg", Version: "1.6.1-3", Architecture: "source", SourceArchitecture: "any", IsSource: true, deps: &PackageDependencies{}},
		{Name: "dpkg", Version: "1.7", Architecture: "source", SourceArchitecture: "any", IsSource: true, deps: &PackageDependencies{}},
	}
	for _, p := range s.packages {
		_ = s.il.Add(p)
	}
	s.il.PrepareIndex()

	s.il2 = NewPackageList()
	s.packages2 = []*Package{
		{Name: "mailer", Version: "3.5.8", Architecture: "amd64", Source: "postfix (1.3)", Provides: []string{"mail-agent"}, deps: &PackageDependencies{}},
		{Name: "sendmail", Version: "1.0", Architecture: "amd64", Source: "postfix (1.3)", Provides: []string{"mail-agent"}, deps: &PackageDependencies{}},
		{Name: "app", Version: "1.1-bp1", Architecture: "amd64", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}, Depends: []string{"lib (>> 0.9)", "data (>= 1.0)"}}},
		{Name: "app", Version: "1.1-bp2", Architecture: "amd64", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}, Depends: []string{"lib (>> 0.9)", "data (>= 1.0)"}}},
		{Name: "app", Version: "1.2", Architecture: "amd64", deps: &PackageDependencies{PreDepends: []string{"dpkg (>= 1.6)"}, Depends: []string{"lib (>> 0.9) | libx (>= 1.5)", "data (>= 1.0) | mail-agent"}}},
		{Name: "app", Version: "3.0", Architecture: "amd64", deps: &PackageDependencies{PreDepends: []string{"dpkg >= 1.6)"}, Depends: []string{"lib (>> 0.9)", "data (>= 1.0)"}}},
	}
	for _, p := range s.packages2 {
		_ = s.il2.Add(p)
	}
	s.il2.PrepareIndex()

	s.sourcePackages = []*Package{
		{Name: "postfix", Version: "1.3", Architecture: "source", SourceArchitecture: "any", IsSource: true, deps: &PackageDependencies{}},
		{Name: "app", Version: "1.1~bp1", Architecture: "source", SourceArchitecture: "any", IsSource: true, deps: &PackageDependencies{}},
		{Name: "aa", Version: "2.0-1", Architecture: "source", SourceArchitecture: "any", IsSource: true, deps: &PackageDependencies{}},
		{Name: "lib", Version: "0.9", Architecture: "source", SourceArchitecture: "any", IsSource: true, deps: &PackageDependencies{}},
	}

}

func (s *PackageListSuite) TestAddLen(c *C) {
	c.Check(s.list.Len(), Equals, 0)
	c.Check(s.list.Add(s.p1), IsNil)
	c.Check(s.list.Len(), Equals, 1)
	c.Check(s.list.Add(s.p2), IsNil)
	c.Check(s.list.Len(), Equals, 1)
	c.Check(s.list.Add(s.p3), IsNil)
	c.Check(s.list.Len(), Equals, 2)
	c.Check(s.list.Add(s.p4), ErrorMatches, "package already exists and is different: .*")
}

func (s *PackageListSuite) TestArchitectureVariantAdd(c *C) {
	normal := &Package{Name: "example", Version: "1.0", Architecture: "amd64"}
	variant := &Package{Name: "example", Version: "1.0", Architecture: "amd64", ArchitectureVariant: "amd64v3"}

	c.Assert(s.list.Add(normal), IsNil)
	c.Assert(s.list.Add(variant), IsNil)
	c.Check(s.list.Len(), Equals, 2)
	var packages []*Package
	c.Assert(s.list.ForEach(func(p *Package) error {
		packages = append(packages, p)
		return nil
	}), IsNil)
	c.Check(packages, HasLen, 2)
	found := map[*Package]bool{}
	for _, p := range packages {
		found[p] = true
	}
	c.Check(found[normal], Equals, true)
	c.Check(found[variant], Equals, true)
}

func (s *PackageListSuite) TestArchitectureVariantHas(c *C) {
	normal := &Package{Name: "example", Version: "1.0", Architecture: "amd64"}
	variant := &Package{Name: "example", Version: "1.0", Architecture: "amd64", ArchitectureVariant: "amd64v3"}

	c.Check(s.list.Has(normal), Equals, false)
	c.Check(s.list.Has(variant), Equals, false)
	c.Assert(s.list.Add(normal), IsNil)
	c.Check(s.list.Has(normal), Equals, true)
	c.Check(s.list.Has(variant), Equals, false)
	c.Assert(s.list.Add(variant), IsNil)
	c.Check(s.list.Has(normal), Equals, true)
	c.Check(s.list.Has(variant), Equals, true)
}

func (s *PackageListSuite) TestArchitectureVariantRemove(c *C) {
	normal := &Package{Name: "example", Version: "1.0", Architecture: "amd64"}
	variant := &Package{Name: "example", Version: "1.0", Architecture: "amd64", ArchitectureVariant: "amd64v3"}

	c.Assert(s.list.Add(normal), IsNil)
	c.Assert(s.list.Add(variant), IsNil)
	s.list.Remove(variant)
	c.Check(s.list.Len(), Equals, 1)
	c.Check(s.list.Has(normal), Equals, true)
	c.Check(s.list.Has(variant), Equals, false)
}

func (s *PackageListSuite) TestArchitectureVariantFilterLatest(c *C) {
	normal := &Package{Name: "example", Version: "1.0", Architecture: "amd64"}
	variant := &Package{Name: "example", Version: "1.0", Architecture: "amd64", ArchitectureVariant: "amd64v3"}

	c.Assert(s.list.Add(normal), IsNil)
	c.Assert(s.list.Add(variant), IsNil)
	filtered, err := s.list.FilterLatest(1)
	c.Assert(err, IsNil)
	c.Check(filtered.Len(), Equals, 2)
	c.Check(filtered.Has(normal), Equals, true)
	c.Check(filtered.Has(variant), Equals, true)
}

func (s *PackageListSuite) TestRemove(c *C) {
	c.Check(s.list.Add(s.p1), IsNil)
	c.Check(s.list.Add(s.p3), IsNil)
	c.Check(s.list.Len(), Equals, 2)

	s.list.Remove(s.p1)
	c.Check(s.list.Len(), Equals, 1)
}

func (s *PackageListSuite) TestAddWhenIndexed(c *C) {
	c.Check(s.list.Len(), Equals, 0)
	s.list.PrepareIndex()

	c.Check(s.list.Add(&Package{Name: "a1st", Version: "1.0", Architecture: "i386", Provides: []string{"fa", "fb"}}), IsNil)
	c.Check(s.list.packagesIndex[0].Name, Equals, "a1st")
	c.Check(s.list.providesIndex["fa"][0].Name, Equals, "a1st")
	c.Check(s.list.providesIndex["fb"][0].Name, Equals, "a1st")

	c.Check(s.list.Add(&Package{Name: "c3rd", Version: "1.0", Architecture: "i386", Provides: []string{"fa"}}), IsNil)
	c.Check(s.list.packagesIndex[0].Name, Equals, "a1st")
	c.Check(s.list.packagesIndex[1].Name, Equals, "c3rd")
	c.Check(s.list.providesIndex["fa"][0].Name, Equals, "a1st")
	c.Check(s.list.providesIndex["fa"][1].Name, Equals, "c3rd")
	c.Check(s.list.providesIndex["fb"][0].Name, Equals, "a1st")

	c.Check(s.list.Add(&Package{Name: "b2nd", Version: "1.0", Architecture: "i386"}), IsNil)
	c.Check(s.list.packagesIndex[0].Name, Equals, "a1st")
	c.Check(s.list.packagesIndex[1].Name, Equals, "b2nd")
	c.Check(s.list.packagesIndex[2].Name, Equals, "c3rd")
	c.Check(s.list.providesIndex["fa"][0].Name, Equals, "a1st")
	c.Check(s.list.providesIndex["fa"][1].Name, Equals, "c3rd")
	c.Check(s.list.providesIndex["fb"][0].Name, Equals, "a1st")
}

func (s *PackageListSuite) TestRemoveWhenIndexed(c *C) {
	s.il.Remove(s.packages[0])
	names := make([]string, s.il.Len())
	for i, p := range s.il.packagesIndex {
		names[i] = p.Name
	}
	c.Check(names, DeepEquals, []string{"aa", "app", "app", "app", "app", "data", "dpkg", "dpkg", "dpkg", "dpkg", "dpkg", "libx", "mailer"})

	s.il.Remove(s.packages[4])
	names = make([]string, s.il.Len())
	for i, p := range s.il.packagesIndex {
		names[i] = p.Name
	}
	c.Check(names, DeepEquals, []string{"aa", "app", "app", "app", "app", "data", "dpkg", "dpkg", "dpkg", "dpkg", "dpkg", "libx"})
	c.Check(s.il.providesIndex["mail-agent"], DeepEquals, []*Package{})

	s.il.Remove(s.packages[9])
	names = make([]string, s.il.Len())
	for i, p := range s.il.packagesIndex {
		names[i] = p.Name
	}
	c.Check(names, DeepEquals, []string{"aa", "app", "app", "app", "app", "data", "dpkg", "dpkg", "dpkg", "dpkg", "libx"})
	c.Check(s.il.providesIndex["package-installer"], HasLen, 2)

	s.il.Remove(s.packages[1])
	names = make([]string, s.il.Len())
	for i, p := range s.il.packagesIndex {
		names[i] = p.Name
	}
	c.Check(names, DeepEquals, []string{"aa", "app", "app", "app", "app", "data", "dpkg", "dpkg", "dpkg", "libx"})
	c.Check(s.il.providesIndex["package-installer"], DeepEquals, []*Package{s.packages[11]})
}

func (s *PackageListSuite) TestForeach(c *C) {
	_ = s.list.Add(s.p1)
	_ = s.list.Add(s.p3)

	Len := 0
	err := s.list.ForEach(func(*Package) error {
		Len++
		return nil
	})

	c.Check(Len, Equals, 2)
	c.Check(err, IsNil)

	e := errors.New("a")

	err = s.list.ForEach(func(*Package) error {
		return e
	})

	c.Check(err, Equals, e)

}

func (s *PackageListSuite) TestIndex(c *C) {
	c.Check(len(s.il.providesIndex), Equals, 2)
	c.Check(len(s.il.providesIndex["mail-agent"]), Equals, 1)
	c.Check(len(s.il.providesIndex["package-installer"]), Equals, 3)
	c.Check(s.il.packagesIndex[0], Equals, s.packages[8])
}

func (s *PackageListSuite) TestAppend(c *C) {
	_ = s.list.Add(s.p1)
	_ = s.list.Add(s.p3)

	err := s.list.Append(s.il)
	c.Check(err, IsNil)
	c.Check(s.list.Len(), Equals, 16)

	list := NewPackageList()
	_ = list.Add(s.p4)

	err = s.list.Append(list)
	c.Check(err, ErrorMatches, "package already exists and is different: .*")

	s.list.PrepareIndex()
	c.Check(func() { _ = s.list.Append(s.il) }, Panics, "Append not supported when indexed")
}

func (s *PackageListSuite) TestSearch(c *C) {
	//allMatches = False
	c.Check(func() { s.list.Search(Dependency{Architecture: "i386", Pkg: "app"}, false, true) }, Panics, "list not indexed, can't search")

	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app"}, false, true), DeepEquals, []*Package{s.packages[3]})
	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "mail-agent"}, false, true), DeepEquals, []*Package{s.packages[4]})
	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "puppy"}, false, true), IsNil)

	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionEqual, Version: "1.1~bp1"}, false, true), DeepEquals, []*Package{s.packages[3]})
	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionEqual, Version: "1.1~bp2"}, false, true), IsNil)

	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionLess, Version: "1.1"}, false, true), DeepEquals, []*Package{s.packages[3]})
	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionLess, Version: "1.1~~"}, false, true), IsNil)

	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionLessOrEqual, Version: "1.1"}, false, true), DeepEquals, []*Package{s.packages[3]})
	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionLessOrEqual, Version: "1.1~bp1"}, false, true), DeepEquals, []*Package{s.packages[3]})
	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionLessOrEqual, Version: "1.1~~"}, false, true), IsNil)

	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionGreater, Version: "1.0"}, false, true), DeepEquals, []*Package{s.packages[3]})
	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionGreater, Version: "1.2"}, false, true), IsNil)

	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionGreaterOrEqual, Version: "1.0"}, false, true), DeepEquals, []*Package{s.packages[3]})
	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionGreaterOrEqual, Version: "1.1~bp1"}, false, true), DeepEquals, []*Package{s.packages[3]})
	c.Check(s.il.Search(Dependency{Architecture: "i386", Pkg: "app", Relation: VersionGreaterOrEqual, Version: "1.2"}, false, true), IsNil)

	// search w/o version should return package with latest version
	c.Check(s.il.Search(Dependency{Architecture: "source", Pkg: "dpkg"}, false, true), DeepEquals, []*Package{s.packages[13]})

	// allMatches = True
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app"}, true, true), Contains, []*Package{s.packages2[2], s.packages2[3], s.packages2[4], s.packages2[5]})
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "mail-agent"}, true, true), Contains, []*Package{s.packages2[0], s.packages2[1]})
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "puppy"}, true, true), IsNil)

	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionEqual, Version: "1.1"}, true, true), Contains, []*Package{s.packages2[2], s.packages2[3]})

	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionEqual, Version: "1.1"}, true, true), Contains, []*Package{s.packages2[2], s.packages2[3]})
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionEqual, Version: "3"}, true, true), Contains, []*Package{s.packages2[5]})

	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionLess, Version: "1.2"}, true, true), Contains, []*Package{s.packages2[2], s.packages2[3]})
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionLess, Version: "1.1~"}, true, true), IsNil)

	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionLessOrEqual, Version: "1.2"}, true, true), Contains, []*Package{s.packages2[2], s.packages2[3], s.packages2[4]})
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionLessOrEqual, Version: "1.1-bp1"}, true, true), Contains, []*Package{s.packages2[2]})
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionLessOrEqual, Version: "1.0"}, true, true), IsNil)

	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionGreater, Version: "1.1"}, true, true), Contains, []*Package{s.packages2[2], s.packages2[3], s.packages2[4], s.packages2[5]})
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionGreater, Version: "5.0"}, true, true), IsNil)

	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionGreaterOrEqual, Version: "1.2"}, true, true), Contains, []*Package{s.packages2[4], s.packages2[5]})
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionGreaterOrEqual, Version: "1.1~bp1"}, true, true), Contains, []*Package{s.packages2[2], s.packages2[3], s.packages2[4], s.packages2[5]})
	c.Check(s.il2.Search(Dependency{Architecture: "amd64", Pkg: "app", Relation: VersionGreaterOrEqual, Version: "5.0"}, true, true), IsNil)

	// Provides with version number
	python3CFFIBackend := &Package{Name: "python3-cffi-backend", Version: "1.15.1-5+b1", Architecture: "amd64", Provides: []string{"python3-cffi-backend-api-9729", "python3-cffi-backend-api-max (= 10495)", "python3-cffi-backend-api-min (= 9729)"}}
	err := s.il2.Add(python3CFFIBackend)
	c.Check(err, IsNil)
	c.Check(s.il2.Search(Dependency{Pkg: "python3-cffi-backend-api-max", Relation: VersionGreaterOrEqual, Version: "9729"}, false, true), DeepEquals, []*Package{python3CFFIBackend})
	c.Check(s.il2.Search(Dependency{Pkg: "python3-cffi-backend-api-max", Relation: VersionLess, Version: "9729"}, false, true), IsNil)
	c.Check(s.il2.Search(Dependency{Pkg: "python3-cffi-backend-api-max", Relation: VersionDontCare}, false, true), DeepEquals, []*Package{python3CFFIBackend})

	// Search provides index past the first result
	python3CFFIBackendNewer := &Package{Name: "python3-cffi-backend", Version: "1.17.1-1", Architecture: "amd64", Provides: []string{"python3-cffi-backend-api-max (= 10498)"}}
	c.Check(s.il2.Add(python3CFFIBackendNewer), IsNil)
	c.Check(s.il2.Search(Dependency{Pkg: "python3-cffi-backend-api-max", Relation: VersionEqual, Version: "10498"}, false, true), DeepEquals, []*Package{python3CFFIBackendNewer})
}

func (s *PackageListSuite) TestFilter(c *C) {
	c.Check(func() {
		_, _ = s.list.Filter(FilterOptions{
			Queries: []PackageQuery{&PkgQuery{"abcd", "0.3", "i386"}},
		})
	}, Panics, "list not indexed, can't filter")

	plString := func(l *PackageList) string {
		list := make([]string, 0, l.Len())
		for _, p := range l.packages {
			list = append(list, p.String())
		}

		sort.Strings(list)

		return strings.Join(list, " ")
	}

	result, err := s.il.Filter(FilterOptions{Queries: []PackageQuery{&PkgQuery{"app", "1.1~bp1", "i386"}}})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.1~bp1_i386")

	result, err = s.il.Filter(FilterOptions{Queries: []PackageQuery{&PkgQuery{"app", "1.1~bp1", "i386"}, &PkgQuery{"dpkg", "1.7", "source"},
		&PkgQuery{"dpkg", "1.8", "amd64"}}})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.1~bp1_i386 dpkg_1.7_source")

	result, err = s.il.Filter(FilterOptions{Queries: []PackageQuery{
		&DependencyQuery{Dep: Dependency{Pkg: "app"}},
		&DependencyQuery{Dep: Dependency{Pkg: "dpkg", Relation: VersionGreater, Version: "1.6.1-3"}},
		&DependencyQuery{Dep: Dependency{Pkg: "app", Relation: VersionGreaterOrEqual, Version: "1.0"}},
		&DependencyQuery{Dep: Dependency{Pkg: "xyz"}},
		&DependencyQuery{Dep: Dependency{Pkg: "aa", Relation: VersionGreater, Version: "3.0"}}}})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.0_s390 app_1.1~bp1_amd64 app_1.1~bp1_arm app_1.1~bp1_i386 dpkg_1.7_i386 dpkg_1.7_source")

	result, err = s.il.Filter(FilterOptions{
		Queries:          []PackageQuery{&DependencyQuery{Dep: Dependency{Pkg: "app", Architecture: "i386"}}},
		WithDependencies: true,
		Source:           NewPackageList(),
		Architectures:    []string{"i386"},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.1~bp1_i386 data_1.1~bp1_all dpkg_1.7_i386 lib_1.0_i386 mailer_3.5.8_i386")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{
			&DependencyQuery{Dep: Dependency{Pkg: "app", Relation: VersionGreaterOrEqual, Version: "0.9"}},
			&DependencyQuery{Dep: Dependency{Pkg: "lib"}},
			&DependencyQuery{Dep: Dependency{Pkg: "data"}}},
		WithDependencies: true,
		Source:           NewPackageList(),
		Architectures:    []string{"i386", "amd64"},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.0_s390 app_1.1~bp1_amd64 app_1.1~bp1_arm app_1.1~bp1_i386 data_1.1~bp1_all dpkg_1.6.1-3_amd64 dpkg_1.7_i386 lib_1.0_i386 mailer_3.5.8_i386")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{&OrQuery{&PkgQuery{"app", "1.1~bp1", "i386"},
			&DependencyQuery{Dep: Dependency{Pkg: "dpkg", Relation: VersionGreater, Version: "1.6.1-3"}}}},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.1~bp1_i386 dpkg_1.7_i386 dpkg_1.7_source")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{&AndQuery{&PkgQuery{"app", "1.1~bp1", "i386"},
			&DependencyQuery{Dep: Dependency{Pkg: "dpkg", Relation: VersionGreater, Version: "1.6.1-3"}}}},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{&OrQuery{&PkgQuery{"app", "1.1~bp1", "i386"},
			&FieldQuery{Field: "$Architecture", Relation: VersionEqual, Value: "s390"}}},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.0_s390 app_1.1~bp1_i386 data_1.1~bp1_all")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{&AndQuery{&FieldQuery{Field: "Version", Relation: VersionGreaterOrEqual, Value: "1.0"},
			&FieldQuery{Field: "$Architecture", Relation: VersionEqual, Value: "s390"}}},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.0_s390 data_1.1~bp1_all")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{&AndQuery{
			&FieldQuery{Field: "$Architecture", Relation: VersionPatternMatch, Value: "i*6"}, &PkgQuery{"app", "1.1~bp1", "i386"}}},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.1~bp1_i386")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{&NotQuery{
			&FieldQuery{Field: "$Architecture", Relation: VersionPatternMatch, Value: "i*6"}}},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.0_s390 app_1.1~bp1_amd64 app_1.1~bp1_arm data_1.1~bp1_all dpkg_1.6.1-3_amd64 dpkg_1.6.1-3_arm dpkg_1.6.1-3_source dpkg_1.7_source libx_1.5_arm")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{&AndQuery{
			&FieldQuery{Field: "$Architecture", Relation: VersionRegexp, Value: "i.*6", Regexp: regexp.MustCompile("i.*6")}, &PkgQuery{"app", "1.1~bp1", "i386"}}},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "app_1.1~bp1_i386")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{&AndQuery{
			&FieldQuery{Field: "Name", Relation: VersionRegexp, Value: "a", Regexp: regexp.MustCompile("a")},
			&NotQuery{Q: &FieldQuery{Field: "Name", Relation: VersionEqual, Value: "data"}},
		}},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "aa_2.0-1_i386 app_1.0_s390 app_1.1~bp1_amd64 app_1.1~bp1_arm app_1.1~bp1_i386 mailer_3.5.8_i386")

	result, err = s.il.Filter(FilterOptions{
		Queries: []PackageQuery{&AndQuery{
			&NotQuery{Q: &FieldQuery{Field: "Name", Relation: VersionEqual, Value: "data"}},
			&FieldQuery{Field: "Name", Relation: VersionRegexp, Value: "a", Regexp: regexp.MustCompile("a")},
		}},
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "aa_2.0-1_i386 app_1.0_s390 app_1.1~bp1_amd64 app_1.1~bp1_arm app_1.1~bp1_i386 mailer_3.5.8_i386")

	// Different version for the source package
	for _, p := range s.sourcePackages {
		c.Check(s.il.Add(p), IsNil)
	}
	result, err = s.il.Filter(FilterOptions{
		Queries:       []PackageQuery{&DependencyQuery{Dep: Dependency{Pkg: "lib"}}},
		Architectures: []string{"i386", "amd64"},
		WithSources:   true,
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "lib_0.9_source lib_1.0_i386")

	// Different name for the source package
	err = s.il.Add(&Package{Name: "glibc", Version: "1.0", Architecture: "source", SourceArchitecture: "any", IsSource: true, deps: &PackageDependencies{}})
	c.Check(err, IsNil)
	err = s.il.Add(&Package{Name: "libc1", Version: "1.0", Architecture: "i386", Source: "glibc", deps: &PackageDependencies{}})
	c.Check(err, IsNil)
	result, err = s.il.Filter(FilterOptions{
		Queries:       []PackageQuery{&DependencyQuery{Dep: Dependency{Pkg: "libc1"}}},
		Architectures: []string{"i386"},
		WithSources:   true,
	})
	c.Check(err, IsNil)
	c.Check(plString(result), Equals, "glibc_1.0_source libc1_1.0_i386")
}

func (s *PackageListSuite) TestVerifyDependencies(c *C) {
	missing, err := s.il.VerifyDependencies(0, []string{"i386"}, s.il, nil)
	c.Check(err, IsNil)
	c.Check(missing, DeepEquals, []Dependency{})

	missing, err = s.il.VerifyDependencies(0, []string{"i386", "amd64"}, s.il, nil)
	c.Check(err, IsNil)
	c.Check(missing, DeepEquals, []Dependency{{Pkg: "lib", Relation: VersionGreater, Version: "0.9", Architecture: "amd64"}})

	missing, err = s.il.VerifyDependencies(0, []string{"arm"}, s.il, nil)
	c.Check(err, IsNil)
	c.Check(missing, DeepEquals, []Dependency{})

	missing, err = s.il.VerifyDependencies(DepFollowAllVariants, []string{"arm"}, s.il, nil)
	c.Check(err, IsNil)
	c.Check(missing, DeepEquals, []Dependency{{Pkg: "lib", Relation: VersionGreater, Version: "0.9", Architecture: "arm"},
		{Pkg: "mail-agent", Relation: VersionDontCare, Version: "", Architecture: "arm"}})

	for _, p := range s.sourcePackages {
		_ = s.il.Add(p)
	}

	missing, err = s.il.VerifyDependencies(DepFollowSource, []string{"i386", "amd64"}, s.il, nil)
	c.Check(err, IsNil)
	c.Check(missing, DeepEquals, []Dependency{{Pkg: "lib", Relation: VersionGreater, Version: "0.9", Architecture: "amd64"}})

	missing, err = s.il.VerifyDependencies(DepFollowSource, []string{"arm"}, s.il, nil)
	c.Check(err, IsNil)
	c.Check(missing, DeepEquals, []Dependency{{Pkg: "libx", Relation: VersionEqual, Version: "1.5", Architecture: "source"}})

	_, err = s.il.VerifyDependencies(0, []string{"i386", "amd64", "s390"}, s.il, nil)
	c.Check(err, ErrorMatches, "unable to process package app_1.0_s390:.*")
}

func (s *PackageListSuite) TestArchitectures(c *C) {
	archs := s.il.Architectures(true)
	sort.Strings(archs)
	c.Check(archs, DeepEquals, []string{"amd64", "arm", "i386", "s390", "source"})

	archs = s.il.Architectures(false)
	sort.Strings(archs)
	c.Check(archs, DeepEquals, []string{"amd64", "arm", "i386", "s390"})
}

func (s *PackageListSuite) TestFilterLatest(c *C) {
	list := NewPackageList()

	older := packageStanza.Copy()
	older["Version"] = "1.0"
	olderPkg := NewPackageFromControlFile(older)
	_ = list.Add(olderPkg)

	newer := packageStanza.Copy()
	newer["Version"] = "2.0"
	newerPkg := NewPackageFromControlFile(newer)
	_ = list.Add(newerPkg)

	shared := packageStanza.Copy()
	shared["Architecture"] = ArchitectureAll
	shared["Version"] = "3.0"
	shared["Package"] = "shared"
	sharedPkg := NewPackageFromControlFile(shared)
	_ = list.Add(sharedPkg)

	filtered, err := list.FilterLatest(1)
	c.Assert(err, IsNil)
	c.Assert(filtered.Len(), Equals, 2)
	c.Check(filtered.Has(newerPkg), Equals, true)
	c.Check(filtered.Has(sharedPkg), Equals, true)
}

func (s *PackageListSuite) TestFilterLatestMultiple(c *C) {
	list := NewPackageList()

	pkgs := make([]*Package, 0, 4)
	for _, version := range []string{"2.0", "1.0", "10.0", "1:0.1"} {
		stanza := packageStanza.Copy()
		stanza["Version"] = version
		pkg := NewPackageFromControlFile(stanza)
		_ = list.Add(pkg)
		pkgs = append(pkgs, pkg)
	}

	shared := packageStanza.Copy()
	shared["Architecture"] = ArchitectureAll
	shared["Version"] = "3.0"
	shared["Package"] = "shared"
	sharedPkg := NewPackageFromControlFile(shared)
	_ = list.Add(sharedPkg)

	filtered, err := list.FilterLatest(3)
	c.Assert(err, IsNil)
	c.Assert(filtered.Len(), Equals, 4)
	c.Check(filtered.Has(pkgs[0]), Equals, true)
	c.Check(filtered.Has(pkgs[1]), Equals, false)
	c.Check(filtered.Has(pkgs[2]), Equals, true)
	c.Check(filtered.Has(pkgs[3]), Equals, true)
	c.Check(filtered.Has(sharedPkg), Equals, true)

	// fewer versions available than requested: everything is kept
	filtered, err = list.FilterLatest(5)
	c.Assert(err, IsNil)
	c.Check(filtered.Len(), Equals, 5)
}

func (s *PackageListSuite) TestFilterLatestInvalidCount(c *C) {
	list := NewPackageList()

	filtered, err := list.FilterLatest(0)
	c.Assert(err, ErrorMatches, "number of latest versions should be at least 1, got 0")
	c.Assert(filtered, IsNil)
}

func (s *PackageListSuite) TestFilterLatestInvalidVersions(c *C) {
	list := NewPackageList()
	valid := &Package{Name: "pkg", Version: "1.0", Architecture: "amd64"}
	invalid := &Package{Name: "pkg", Version: "2.0-", Architecture: "amd64"}
	_ = list.Add(valid)
	_ = list.Add(invalid)

	filtered, err := list.FilterLatest(1)
	c.Assert(err, IsNil)
	c.Check(filtered.Len(), Equals, 1)
	c.Check(filtered.Has(valid), Equals, true)

	invalidOnly := NewPackageList()
	_ = invalidOnly.Add(&Package{Name: "pkg", Version: "1.0-", Architecture: "amd64"})
	_ = invalidOnly.Add(&Package{Name: "pkg", Version: "2.0-", Architecture: "amd64"})
	filtered, err = invalidOnly.FilterLatest(1)
	c.Assert(err, IsNil)
	c.Check(filtered.Len(), Equals, 1)
}

func (s *PackageListSuite) TestLessPackagesInvalidVersions(c *C) {
	list := NewPackageList()
	valid := &Package{Name: "pkg", Version: "1.0", Architecture: "amd64"}
	invalid := &Package{Name: "pkg", Version: "2.0-", Architecture: "amd64"}

	c.Check(list.lessPackages(valid, invalid), Equals, true)
	c.Check(list.lessPackages(invalid, valid), Equals, false)
	c.Check(list.lessPackages(invalid, invalid), Equals, false)
}

func (s *PackageListSuite) TestFilterLatestPreservesDuplicatesFlag(c *C) {
	list := NewPackageListWithDuplicates(true, 2)

	_ = list.Add(NewPackageFromControlFile(packageStanza.Copy()))

	another := packageStanza.Copy()
	another["Version"] = "7.41-1"
	_ = list.Add(NewPackageFromControlFile(another))

	filtered, err := list.FilterLatest(1)
	c.Assert(err, IsNil)
	c.Assert(filtered.duplicatesAllowed, Equals, true)
}

func (s *PackageListSuite) TestFilterLatestNil(c *C) {
	var list *PackageList

	filtered, err := list.FilterLatest(1)
	c.Assert(err, ErrorMatches, "package list is nil")
	c.Assert(filtered, IsNil)
}

func (s *PackageListSuite) TestArchitectureVariantIndexArchitectures(c *C) {
	for _, p := range []*Package{
		{Name: "example", Version: "1.0", Architecture: "amd64"},
		{Name: "example", Version: "1.0", Architecture: "amd64", ArchitectureVariant: "amd64v3"},
		{Name: "example", Version: "2.0", Architecture: "amd64", ArchitectureVariant: "amd64v3"},
		{Name: "example", Version: "1.0", Architecture: "i386"},
		{Name: "data", Version: "1.0", Architecture: "all"},
		{Name: "example", Version: "1.0", Architecture: "source", IsSource: true},
	} {
		c.Assert(s.list.Add(p), IsNil)
	}
	indexes := s.list.IndexArchitectures(false)
	sort.Strings(indexes)
	c.Check(indexes, DeepEquals, []string{"amd64", "amd64v3", "i386"})
	indexes = s.list.IndexArchitectures(true)
	sort.Strings(indexes)
	c.Check(indexes, DeepEquals, []string{"amd64", "amd64v3", "i386", "source"})
	base := s.list.Architectures(false)
	sort.Strings(base)
	c.Check(base, DeepEquals, []string{"amd64", "i386"})
}

func (s *PackageListSuite) TestArchitectureVariantFullNames(c *C) {
	for _, variant := range []string{"", "amd64v3"} {
		c.Assert(s.list.Add(&Package{Name: "test-package", Version: "1.0", Architecture: "amd64", ArchitectureVariant: variant}), IsNil)
	}
	names := s.list.FullNames()
	sort.Strings(names)
	c.Check(names, DeepEquals, []string{"test-package_1.0_amd64", "test-package_1.0_amd64v3"})
}

func virtualProvider(name, version, arch, variant, provides string) *Package {
	return &Package{
		Name:                name,
		Version:             version,
		Architecture:        arch,
		ArchitectureVariant: variant,
		Provides:            []string{provides},
		deps:                &PackageDependencies{},
	}
}

func searchProviderNames(list *PackageList, virt string, allMatches bool) []string {
	found := list.Search(Dependency{Architecture: "amd64", Pkg: virt}, allMatches, true)
	names := make([]string, len(found))
	for i, p := range found {
		names[i] = p.Name
	}
	return names
}

func providesIndexNames(list *PackageList, virt string) []string {
	providers := list.providesIndex[virt]
	names := make([]string, len(providers))
	for i, p := range providers {
		names[i] = p.Name
	}
	return names
}

func filterPackageNames(c *C, source *PackageList, query string, depOptions int) []string {
	result, err := source.Filter(FilterOptions{
		Queries:           []PackageQuery{&DependencyQuery{Dep: Dependency{Pkg: query, Architecture: "amd64"}}},
		WithDependencies:  true,
		Source:            NewPackageList(),
		DependencyOptions: depOptions,
		Architectures:     []string{"amd64"},
	})
	c.Assert(err, IsNil)

	names := make([]string, 0, result.Len())
	_ = result.ForEach(func(p *Package) error {
		names = append(names, p.Name)
		return nil
	})
	sort.Strings(names)
	return names
}

func (s *PackageListSuite) TestProvidesIndexDeterministicSearch(c *C) {
	virt := "packagekit-system-interface"
	orders := [][]string{
		{"packagekit", "python3-aptdaemon.pkcompat"},
		{"python3-aptdaemon.pkcompat", "packagekit"},
	}

	for _, order := range orders {
		for i := 0; i < 32; i++ {
			list := NewPackageList()
			for _, name := range order {
				c.Assert(list.Add(virtualProvider(name, "1.0", "amd64", "", virt)), IsNil)
			}
			list.PrepareIndex()

			c.Check(searchProviderNames(list, virt, false), DeepEquals, []string{"packagekit"})
			c.Check(searchProviderNames(list, virt, true), DeepEquals, []string{"packagekit", "python3-aptdaemon.pkcompat"})
			c.Check(providesIndexNames(list, virt), DeepEquals, []string{"packagekit", "python3-aptdaemon.pkcompat"})
		}
	}
}

func (s *PackageListSuite) TestProvidesIndexNewestVersionFirst(c *C) {
	virt := "virtual-mailer"
	for i := 0; i < 16; i++ {
		list := NewPackageList()
		c.Assert(list.Add(virtualProvider("mail-provider", "1.0", "amd64", "", virt)), IsNil)
		c.Assert(list.Add(virtualProvider("mail-provider", "2.0", "amd64", "", virt)), IsNil)
		list.PrepareIndex()

		found := list.Search(Dependency{Architecture: "amd64", Pkg: virt}, true, true)
		c.Assert(found, HasLen, 2)
		c.Check(found[0].Version, Equals, "2.0")
		c.Check(found[1].Version, Equals, "1.0")
		c.Check(list.Search(Dependency{Architecture: "amd64", Pkg: virt}, false, true)[0].Version, Equals, "2.0")
	}
}

func (s *PackageListSuite) TestProvidesIndexAddKeepsCanonicalOrder(c *C) {
	virt := "packagekit-system-interface"
	list := NewPackageList()
	c.Assert(list.Add(virtualProvider("python3-aptdaemon.pkcompat", "1.0", "amd64", "", virt)), IsNil)
	list.PrepareIndex()

	c.Assert(list.Add(virtualProvider("packagekit", "1.0", "amd64", "", virt)), IsNil)
	c.Check(providesIndexNames(list, virt), DeepEquals, []string{"packagekit", "python3-aptdaemon.pkcompat"})
	c.Check(searchProviderNames(list, virt, false), DeepEquals, []string{"packagekit"})
	c.Check(searchProviderNames(list, virt, true), DeepEquals, []string{"packagekit", "python3-aptdaemon.pkcompat"})
}

func (s *PackageListSuite) TestProvidesIndexRemovePreservesOrder(c *C) {
	virt := "virtual-provider"
	makeList := func() (*PackageList, []*Package) {
		pkgs := []*Package{
			virtualProvider("a-provider", "1.0", "amd64", "", virt),
			virtualProvider("b-provider", "1.0", "amd64", "", virt),
			virtualProvider("c-provider", "1.0", "amd64", "", virt),
			virtualProvider("d-provider", "1.0", "amd64", "", virt),
		}
		list := NewPackageList()
		// Insert out of canonical order so PrepareIndex/Add must sort.
		for _, p := range []*Package{pkgs[2], pkgs[0], pkgs[3], pkgs[1]} {
			c.Assert(list.Add(p), IsNil)
		}
		list.PrepareIndex()
		c.Assert(providesIndexNames(list, virt), DeepEquals, []string{"a-provider", "b-provider", "c-provider", "d-provider"})
		return list, pkgs
	}

	list, pkgs := makeList()
	list.Remove(pkgs[1])
	c.Check(providesIndexNames(list, virt), DeepEquals, []string{"a-provider", "c-provider", "d-provider"})
	c.Check(searchProviderNames(list, virt, true), DeepEquals, []string{"a-provider", "c-provider", "d-provider"})

	list, pkgs = makeList()
	list.Remove(pkgs[0])
	c.Check(providesIndexNames(list, virt), DeepEquals, []string{"b-provider", "c-provider", "d-provider"})

	list, pkgs = makeList()
	list.Remove(pkgs[3])
	c.Check(providesIndexNames(list, virt), DeepEquals, []string{"a-provider", "b-provider", "c-provider"})
}

func (s *PackageListSuite) TestProvidesIndexRealPackagePreferred(c *C) {
	virt := "virtual-iface"
	realPkg := &Package{Name: virt, Version: "1.0", Architecture: "amd64", deps: &PackageDependencies{}}
	providerA := virtualProvider("aaa-provider", "2.0", "amd64", "", virt)
	providerZ := virtualProvider("zzz-provider", "2.0", "amd64", "", virt)

	list := NewPackageList()
	c.Assert(list.Add(providerZ), IsNil)
	c.Assert(list.Add(realPkg), IsNil)
	c.Assert(list.Add(providerA), IsNil)
	list.PrepareIndex()

	c.Check(list.Search(Dependency{Architecture: "amd64", Pkg: virt}, false, true), DeepEquals, []*Package{realPkg})
	c.Check(list.Search(Dependency{Architecture: "amd64", Pkg: virt}, true, true), DeepEquals, []*Package{realPkg, providerA, providerZ})

	fallback := list.Search(Dependency{Architecture: "amd64", Pkg: virt, Relation: VersionEqual, Version: "2.0"}, false, true)
	c.Check(fallback, DeepEquals, []*Package{providerA})
	c.Check(list.Search(Dependency{Architecture: "amd64", Pkg: virt, Relation: VersionEqual, Version: "2.0"}, true, true), DeepEquals, []*Package{providerA, providerZ})
}

func (s *PackageListSuite) TestProvidesIndexArchitectureVariantOrder(c *C) {
	virt := "virtual-variant"
	base := virtualProvider("variant-provider", "1.0", "amd64", "", virt)
	v3 := virtualProvider("variant-provider", "1.0", "amd64", "amd64v3", virt)

	for i := 0; i < 16; i++ {
		list := NewPackageList()
		c.Assert(list.Add(v3), IsNil)
		c.Assert(list.Add(base), IsNil)
		list.PrepareIndex()

		found := list.Search(Dependency{Architecture: "amd64", Pkg: virt}, true, true)
		c.Assert(found, HasLen, 2)
		c.Check(found[0].ArchitectureVariant, Equals, "")
		c.Check(found[1].ArchitectureVariant, Equals, "amd64v3")
	}

	list := NewPackageList()
	c.Assert(list.Add(v3), IsNil)
	list.PrepareIndex()
	c.Assert(list.Add(base), IsNil)

	found := list.Search(Dependency{Architecture: "amd64", Pkg: virt}, true, true)
	c.Assert(found, HasLen, 2)
	c.Check(found[0].ArchitectureVariant, Equals, "")
	c.Check(found[1].ArchitectureVariant, Equals, "amd64v3")
}

func (s *PackageListSuite) TestProvidesIndexDuplicateFilesHashOrder(c *C) {
	virt := "virtual-dup"
	high := virtualProvider("dup-provider", "1.0", "amd64", "", virt)
	high.FilesHash = 0x20
	high.V06Plus = true
	low := virtualProvider("dup-provider", "1.0", "amd64", "", virt)
	low.FilesHash = 0x10
	low.V06Plus = true

	for i := 0; i < 16; i++ {
		list := NewPackageListWithDuplicates(true, 2)
		c.Assert(list.Add(high), IsNil)
		c.Assert(list.Add(low), IsNil)
		list.PrepareIndex()

		found := list.Search(Dependency{Architecture: "amd64", Pkg: virt}, true, true)
		c.Assert(found, HasLen, 2)
		c.Check(found[0].FilesHash, Equals, uint64(0x10))
		c.Check(found[1].FilesHash, Equals, uint64(0x20))
		c.Check(list.keyFunc(found[0]) < list.keyFunc(found[1]), Equals, true)
	}

	list := NewPackageListWithDuplicates(true, 2)
	c.Assert(list.Add(high), IsNil)
	list.PrepareIndex()
	c.Assert(list.Add(low), IsNil)

	found := list.Search(Dependency{Architecture: "amd64", Pkg: virt}, true, true)
	c.Assert(found, HasLen, 2)
	c.Check(found[0].FilesHash, Equals, uint64(0x10))
	c.Check(found[1].FilesHash, Equals, uint64(0x20))
}

func (s *PackageListSuite) TestProvidesIndexFilterDeterministic(c *C) {
	virt := "packagekit-system-interface"
	consumer := &Package{
		Name:         "system-config-printer-gnome",
		Version:      "1.0",
		Architecture: "amd64",
		deps:         &PackageDependencies{Depends: []string{virt}},
	}
	packagekit := virtualProvider("packagekit", "1.0", "amd64", "", virt)
	pkcompat := virtualProvider("python3-aptdaemon.pkcompat", "1.0", "amd64", "", virt)

	for i := 0; i < 16; i++ {
		list := NewPackageList()
		c.Assert(list.Add(pkcompat), IsNil)
		c.Assert(list.Add(consumer), IsNil)
		c.Assert(list.Add(packagekit), IsNil)
		list.PrepareIndex()

		c.Check(filterPackageNames(c, list, consumer.Name, 0), DeepEquals, []string{"packagekit", "system-config-printer-gnome"})
		c.Check(filterPackageNames(c, list, consumer.Name, DepFollowAllVariants), DeepEquals, []string{"packagekit", "python3-aptdaemon.pkcompat", "system-config-printer-gnome"})
	}

	single := NewPackageList()
	c.Assert(single.Add(consumer), IsNil)
	c.Assert(single.Add(pkcompat), IsNil)
	single.PrepareIndex()
	c.Check(searchProviderNames(single, virt, false), DeepEquals, []string{"python3-aptdaemon.pkcompat"})
	c.Check(filterPackageNames(c, single, consumer.Name, 0), DeepEquals, []string{"python3-aptdaemon.pkcompat", "system-config-printer-gnome"})
}
