package deb

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"

	"github.com/aptly-dev/aptly/files"
	"github.com/aptly-dev/aptly/http"

	. "gopkg.in/check.v1"
)

type PackageSuite struct {
	stanza       Stanza
	sourceStanza Stanza
}

var _ = Suite(&PackageSuite{})

func (s *PackageSuite) SetUpTest(c *C) {
	s.stanza = packageStanza.Copy()

	buf := bytes.NewBufferString(sourcePackageMeta)
	s.sourceStanza, _ = NewControlFileReader(buf, false, false).ReadStanza()
}

func (s *PackageSuite) TestNewFromPara(c *C) {
	p := NewPackageFromControlFile(s.stanza)

	c.Check(p.IsSource, Equals, false)
	c.Check(p.IsUdeb, Equals, false)
	c.Check(p.Name, Equals, "alien-arena-common")
	c.Check(p.Version, Equals, "7.40-2")
	c.Check(p.Architecture, Equals, "i386")
	c.Check(p.Provides, DeepEquals, []string(nil))
	c.Check(p.Files(), HasLen, 1)
	c.Check(p.Files()[0].Filename, Equals, "alien-arena-common_7.40-2_i386.deb")
	c.Check(p.Files()[0].downloadPath, Equals, "pool/contrib/a/alien-arena")
	c.Check(p.Files()[0].Checksums.Size, Equals, int64(187518))
	c.Check(p.Files()[0].Checksums.MD5, Equals, "1e8cba92c41420aa7baa8a5718d67122")
	c.Check(p.deps.Depends, DeepEquals, []string{"libc6 (>= 2.7)", "alien-arena-data (>= 7.40)"})
}

func (s *PackageSuite) TestArchitectureVariantParsedSeparately(c *C) {
	input, err := NewControlFileReader(bytes.NewBufferString("Package: example\nVersion: 1.0\nArchitecture: amd64\nArchitecture-Variant: amd64v3\nFilename: pool/example_1.0_amd64v3.deb\n"), false, false).ReadStanza()
	c.Assert(err, IsNil)
	p := NewPackageFromControlFile(input)

	c.Check(p.Architecture, Equals, "amd64")
	c.Check(p.ArchitectureVariant, Equals, "amd64v3")
	_, inExtra := p.Extra()["Architecture-Variant"]
	c.Check(inExtra, Equals, false)
	c.Check(p.GetField("Architecture"), Equals, "amd64")
	c.Check(p.GetField("Architecture-Variant"), Equals, "amd64v3")
}

func (s *PackageSuite) TestArchitectureVariantShortKey(c *C) {
	input := Stanza{"Package": "example", "Version": "1.0", "Architecture": "amd64"}
	normal := NewPackageFromControlFile(input.Copy())
	input["Architecture-Variant"] = "amd64v3"
	variant := NewPackageFromControlFile(input)

	c.Check(normal.Architecture, Equals, "amd64")
	c.Check(variant.Architecture, Equals, "amd64")
	c.Check(string(normal.ShortKey("")), Equals, "Pamd64 example 1.0")
	c.Check(string(variant.ShortKey("")), Equals, "Pamd64v3 example 1.0")
	c.Check(string(variant.ShortKey("")), Not(Equals), string(normal.ShortKey("")))
	c.Check(string(variant.ShortKey("xD")), Equals, "xDPamd64v3 example 1.0")
}

func (s *PackageSuite) TestArchitectureVariantKeyAndEquals(c *C) {
	normal := &Package{Name: "example", Version: "1.0", Architecture: "amd64", V06Plus: true, FilesHash: 0x12345678}
	variant := *normal
	variant.ArchitectureVariant = "amd64v3"

	c.Check(normal.IndexArchitecture(), Equals, "amd64")
	c.Check(variant.IndexArchitecture(), Equals, "amd64v3")
	c.Check(string(normal.Key("")), Equals, "Pamd64 example 1.0 12345678")
	c.Check(string(variant.Key("")), Equals, "Pamd64v3 example 1.0 12345678")
	c.Check(string(variant.Key("xD")), Equals, "xDPamd64v3 example 1.0 12345678")
	c.Check(normal.Equals(&variant), Equals, false)
	c.Check(variant.Equals(normal), Equals, false)
	otherVariant := variant
	c.Check(variant.Equals(&otherVariant), Equals, true)
	otherVariant.ArchitectureVariant = "amd64v4"
	c.Check(variant.Equals(&otherVariant), Equals, false)

	variant.V06Plus = false
	c.Check(string(variant.Key("")), Equals, "Pamd64v3 example 1.0")
	c.Check(string(variant.Key("xD")), Equals, "xDPamd64v3 example 1.0")
}

func (s *PackageSuite) TestArchitectureVariantStanza(c *C) {
	s.stanza["Architecture"] = "amd64"
	s.stanza["Architecture-Variant"] = "amd64v3"
	p := NewPackageFromControlFile(s.stanza)
	stanza := p.Stanza()

	c.Check(p.Architecture, Equals, "amd64")
	c.Check(stanza["Architecture"], Equals, "amd64")
	c.Check(stanza["Architecture-Variant"], Equals, "amd64v3")
}

func (s *PackageSuite) TestNewUdebFromPara(c *C) {
	stanza, _ := NewControlFileReader(bytes.NewBufferString(udebPackageMeta), false, false).ReadStanza()
	p := NewUdebPackageFromControlFile(stanza)

	c.Check(p.IsSource, Equals, false)
	c.Check(p.IsUdeb, Equals, true)
	c.Check(p.Name, Equals, "dmidecode-udeb")
	c.Check(p.Version, Equals, "2.11-9")
	c.Check(p.Architecture, Equals, "amd64")
	c.Check(p.Provides, DeepEquals, []string(nil))
	c.Check(p.Files(), HasLen, 1)
	c.Check(p.Files()[0].Filename, Equals, "dmidecode-udeb_2.11-9_amd64.udeb")
	c.Check(p.deps.Depends, DeepEquals, []string{"libc6-udeb (>= 2.13)"})
}

func (s *PackageSuite) TestNewInstallerFromPara(c *C) {
	repo, _ := NewRemoteRepo("yandex", "http://example.com/debian", "squeeze", []string{"main"}, []string{}, false, false, false, false)
	downloader := http.NewFakeDownloader()
	downloader.ExpectResponse("http://example.com/debian/dists/squeeze/main/installer-i386/current/images/MANIFEST.udebs", "MANIFEST.udebs")
	downloader.ExpectResponse("http://example.com/debian/dists/squeeze/main/installer-i386/current/images/udeb.list", "udeb.list")
	downloader.ExpectResponse("", "udeb.list")
	stanza, _ := NewControlFileReader(bytes.NewBufferString(installerPackageMeta), false, true).ReadStanza()
	p, err := NewInstallerPackageFromControlFile(stanza, repo, "main", "i386", downloader)
	c.Check(err, IsNil)

	c.Check(p.IsSource, Equals, false)
	c.Check(p.IsUdeb, Equals, false)
	c.Check(p.IsInstaller, Equals, true)
	c.Check(p.Name, Equals, "installer")
	c.Check(p.Version, Equals, "")
	c.Check(p.Architecture, Equals, "i386")
	c.Check(p.Files(), HasLen, 2)
	c.Check(p.Files()[0].Filename, Equals, "./MANIFEST.udebs")
	c.Check(p.Files()[0].Checksums.Size, Equals, int64(14))
	c.Check(p.Files()[1].Filename, Equals, "./udeb.list")
	c.Check(p.Files()[1].Checksums.Size, Equals, int64(9))
}

func (s *PackageSuite) TestNewSourceFromPara(c *C) {
	p, err := NewSourcePackageFromControlFile(s.sourceStanza)

	c.Check(err, IsNil)
	c.Check(p.IsSource, Equals, true)
	c.Check(p.IsUdeb, Equals, false)
	c.Check(p.Name, Equals, "access-modifier-checker")
	c.Check(p.Version, Equals, "1.0-4")
	c.Check(p.Architecture, Equals, "source")
	c.Check(p.SourceArchitecture, Equals, "all")
	c.Check(p.Provides, IsNil)
	c.Check(p.deps.BuildDepends, DeepEquals, []string{"cdbs", "debhelper (>= 7)", "default-jdk", "maven-debian-helper"})
	c.Check(p.deps.BuildDependsInDep, DeepEquals, []string{"default-jdk-doc", "junit (>= 3.8.1)", "libannotation-indexer-java (>= 1.3)", "libannotation-indexer-java-doc", "libasm3-java", "libmaven-install-plugin-java", "libmaven-javadoc-plugin-java", "libmaven-scm-java", "libmaven2-core-java", "libmaven2-core-java-doc", "libmetainf-services-java", "libmetainf-services-java-doc", "libmaven-plugin-tools-java (>= 2.8)"})
	c.Check(p.Files(), HasLen, 3)

	c.Check(p.Files()[0].Filename, Equals, "access-modifier-checker_1.0-4.debian.tar.gz")
	c.Check(p.Files()[0].downloadPath, Equals, "pool/main/a/access-modifier-checker")

	c.Check(p.Files()[1].Filename, Equals, "access-modifier-checker_1.0-4.dsc")
	c.Check(p.Files()[1].downloadPath, Equals, "pool/main/a/access-modifier-checker")
	c.Check(p.Files()[1].Checksums.Size, Equals, int64(3))
	c.Check(p.Files()[1].Checksums.MD5, Equals, "900150983cd24fb0d6963f7d28e17f72")
	c.Check(p.Files()[1].Checksums.SHA1, Equals, "a9993e364706816aba3e25717850c26c9cd0d89d")
	c.Check(p.Files()[1].Checksums.SHA256, Equals, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")

	c.Check(p.Files()[2].Filename, Equals, "access-modifier-checker_1.0.orig.tar.gz")
	c.Check(p.Files()[2].downloadPath, Equals, "pool/main/a/access-modifier-checker")
	c.Check(p.Files()[2].Checksums.Size, Equals, int64(4))
	c.Check(p.Files()[2].Checksums.MD5, Equals, "e2fc714c4727ee9395f324cd2e7f331f")
	c.Check(p.Files()[2].Checksums.SHA1, Equals, "81fe8bfe87576c3ecb22426f8e57847382917acf")
	c.Check(p.Files()[2].Checksums.SHA256, Equals, "88d4266fd4e6338d13b845fcf289579d209c897823b9217da3e161936f031589")

	c.Check(p.deps.Depends, IsNil)
}

func (s *PackageSuite) TestWithProvides(c *C) {
	s.stanza["Provides"] = "arena"
	p := NewPackageFromControlFile(s.stanza)

	c.Check(p.Name, Equals, "alien-arena-common")
	c.Check(p.Provides, DeepEquals, []string{"arena"})

	st := p.Stanza()
	c.Check(st["Provides"], Equals, "arena")
}

func (s *PackageSuite) TestKey(c *C) {
	p := NewPackageFromControlFile(s.stanza)

	c.Check(p.Key(""), DeepEquals, []byte("Pi386 alien-arena-common 7.40-2 c8901eedd79ac51b"))
	c.Check(p.Key("xD"), DeepEquals, []byte("xDPi386 alien-arena-common 7.40-2 c8901eedd79ac51b"))

	p.V06Plus = false
	c.Check(p.Key(""), DeepEquals, []byte("Pi386 alien-arena-common 7.40-2"))
	c.Check(p.Key("xD"), DeepEquals, []byte("xDPi386 alien-arena-common 7.40-2"))
}

func (s *PackageSuite) TestShortKey(c *C) {
	p := NewPackageFromControlFile(s.stanza)

	c.Check(p.ShortKey(""), DeepEquals, []byte("Pi386 alien-arena-common 7.40-2"))
	c.Check(p.ShortKey("xD"), DeepEquals, []byte("xDPi386 alien-arena-common 7.40-2"))
}

func (s *PackageSuite) TestStanza(c *C) {
	p := NewPackageFromControlFile(s.stanza.Copy())
	stanza := p.Stanza()

	for k := range s.stanza {
		c.Check(stanza[k], Equals, s.stanza[k])
	}

	c.Assert(stanza, DeepEquals, s.stanza)

	p, _ = NewSourcePackageFromControlFile(s.sourceStanza.Copy())
	stanza = p.Stanza()

	c.Assert(stanza, DeepEquals, s.sourceStanza)
}

func (s *PackageSuite) TestString(c *C) {
	p := NewPackageFromControlFile(s.stanza)
	c.Assert(p.String(), Equals, "alien-arena-common_7.40-2_i386")
}

func (s *PackageSuite) TestGetField(c *C) {
	p := NewPackageFromControlFile(s.stanza.Copy())

	stanza2 := s.stanza.Copy()
	delete(stanza2, "Source")
	stanza2["Provides"] = "app, game"
	p2 := NewPackageFromControlFile(stanza2)

	stanza3 := s.stanza.Copy()
	stanza3["Source"] = "alien-arena (3.5)"
	p3 := NewPackageFromControlFile(stanza3)

	p4, _ := NewSourcePackageFromControlFile(s.sourceStanza.Copy())

	stanza5, _ := NewControlFileReader(bytes.NewBufferString(udebPackageMeta), false, false).ReadStanza()
	p5 := NewUdebPackageFromControlFile(stanza5)

	c.Check(p.GetField("$Source"), Equals, "alien-arena")
	c.Check(p2.GetField("$Source"), Equals, "alien-arena-common")
	c.Check(p3.GetField("$Source"), Equals, "alien-arena")
	c.Check(p4.GetField("$Source"), Equals, "")
	c.Check(p5.GetField("$Source"), Equals, "dmidecode")

	c.Check(p.GetField("$SourceVersion"), Equals, "7.40-2")
	c.Check(p2.GetField("$SourceVersion"), Equals, "7.40-2")
	c.Check(p3.GetField("$SourceVersion"), Equals, "3.5")
	c.Check(p4.GetField("$SourceVersion"), Equals, "")
	c.Check(p5.GetField("$SourceVersion"), Equals, "2.11-9")

	c.Check(p.GetField("$Architecture"), Equals, "i386")
	c.Check(p4.GetField("$Architecture"), Equals, "source")
	c.Check(p5.GetField("$Architecture"), Equals, "amd64")

	c.Check(p.GetField("$PackageType"), Equals, "deb")
	c.Check(p4.GetField("$PackageType"), Equals, "source")
	c.Check(p5.GetField("$PackageType"), Equals, "udeb")

	c.Check(p.GetField("Name"), Equals, "alien-arena-common")
	c.Check(p4.GetField("Name"), Equals, "access-modifier-checker")

	c.Check(p.GetField("Architecture"), Equals, "i386")
	c.Check(p4.GetField("Architecture"), Equals, "all")

	c.Check(p.GetField("Version"), Equals, "7.40-2")

	c.Check(p.GetField("Source"), Equals, "alien-arena")
	c.Check(p2.GetField("Source"), Equals, "")
	c.Check(p3.GetField("Source"), Equals, "alien-arena (3.5)")
	c.Check(p4.GetField("Source"), Equals, "")

	c.Check(p.GetField("Depends"), Equals, "libc6 (>= 2.7), alien-arena-data (>= 7.40)")

	c.Check(p.GetField("Provides"), Equals, "")
	c.Check(p2.GetField("Provides"), Equals, "app, game")

	c.Check(p.GetField("Section"), Equals, "contrib/games")
	c.Check(p.GetField("Priority"), Equals, "extra")
}

func (s *PackageSuite) TestEquals(c *C) {
	p := NewPackageFromControlFile(s.stanza)

	p2 := NewPackageFromControlFile(packageStanza.Copy())
	c.Check(p.Equals(p2), Equals, true)

	p2.deps.Depends = []string{"package1"}
	c.Check(p.Equals(p2), Equals, true) // strange, but Equals doesn't check deep

	p2 = NewPackageFromControlFile(packageStanza.Copy())
	files := p2.Files()
	files[0].Checksums.MD5 = "abcdefabcdef"
	p2.UpdateFiles(files)
	c.Check(p.Equals(p2), Equals, false)

	so, _ := NewSourcePackageFromControlFile(s.sourceStanza.Copy())
	so2, _ := NewSourcePackageFromControlFile(s.sourceStanza.Copy())

	c.Check(so.Equals(so2), Equals, true)

	files = so2.Files()
	files[2].Checksums.MD5 = "abcde"
	so2.UpdateFiles(files)
	c.Check(so.Equals(so2), Equals, false)

	so2, _ = NewSourcePackageFromControlFile(s.sourceStanza.Copy())
	files = so2.Files()
	files[1].Filename = "other.deb"
	so2.UpdateFiles(files)
	c.Check(so.Equals(so2), Equals, false)
}

func (s *PackageSuite) TestMatchesArchitecture(c *C) {
	p := NewPackageFromControlFile(s.stanza)
	c.Check(p.MatchesArchitecture("i386"), Equals, true)
	c.Check(p.MatchesArchitecture("amd64"), Equals, false)

	s.stanza = packageStanza.Copy()
	s.stanza["Architecture"] = "all"
	p = NewPackageFromControlFile(s.stanza)
	c.Check(p.MatchesArchitecture("i386"), Equals, true)
	c.Check(p.MatchesArchitecture("amd64"), Equals, true)
	c.Check(p.MatchesArchitecture("source"), Equals, false)

	p, _ = NewSourcePackageFromControlFile(s.sourceStanza)
	c.Check(p.MatchesArchitecture("source"), Equals, true)
	c.Check(p.MatchesArchitecture("amd64"), Equals, false)
}

func (s *PackageSuite) TestMatchesDependency(c *C) {
	p := NewPackageFromControlFile(s.stanza)

	// exact match
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionEqual, Version: "7.40-2"}), Equals, true)

	// exact match, same version, no revision specified
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionEqual, Version: "7.40"}), Equals, false)

	// different name
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena", Architecture: "i386", Relation: VersionEqual, Version: "7.40-2"}), Equals, false)

	// different version
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionEqual, Version: "7.40-3"}), Equals, false)

	// different arch
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "amd64", Relation: VersionEqual, Version: "7.40-2"}), Equals, false)

	// empty arch
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "", Relation: VersionEqual, Version: "7.40-2"}), Equals, true)

	// version don't care
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionDontCare, Version: ""}), Equals, true)

	// >
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionGreater, Version: "7.40-2"}), Equals, false)
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionGreater, Version: "7.40-1"}), Equals, true)

	// <
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionLess, Version: "7.40-2"}), Equals, false)
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionLess, Version: "7.40-3"}), Equals, true)

	// >=
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionGreaterOrEqual, Version: "7.40-2"}), Equals, true)
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionGreaterOrEqual, Version: "7.40-3"}), Equals, false)

	// <=
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionLessOrEqual, Version: "7.40-2"}), Equals, true)
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionLessOrEqual, Version: "7.40-1"}), Equals, false)

	// %
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionPatternMatch, Version: "7.40-*"}), Equals, true)
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionPatternMatch, Version: "7.40-[2]"}), Equals, true)
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionPatternMatch, Version: "7.40-[2"}), Equals, false)
	c.Check(p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionPatternMatch, Version: "7.40-[34]"}), Equals, false)

	// ~
	c.Check(
		p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionRegexp, Version: "7\\.40-.*",
			Regexp: regexp.MustCompile(`7\.40-.*`)}), Equals, true)
	c.Check(
		p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionRegexp, Version: "7\\.40-.*",
			Regexp: regexp.MustCompile("40")}), Equals, true)
	c.Check(
		p.MatchesDependency(Dependency{Pkg: "alien-arena-common", Architecture: "i386", Relation: VersionRegexp, Version: "7\\.40-.*",
			Regexp: regexp.MustCompile("39-.*")}), Equals, false)

	// Provides
	c.Check(p.MatchesDependency(Dependency{Pkg: "game", Relation: VersionDontCare}), Equals, false)
	p.Provides = []string{"fun (= 42)", "game"}
	c.Check(p.MatchesDependency(Dependency{Pkg: "game", Relation: VersionDontCare}), Equals, true)
	c.Check(p.MatchesDependency(Dependency{Pkg: "game", Architecture: "amd64", Relation: VersionDontCare}), Equals, false)
	c.Check(p.MatchesDependency(Dependency{Pkg: "fun", Relation: VersionDontCare}), Equals, true)
	c.Check(p.MatchesDependency(Dependency{Pkg: "fun", Relation: VersionGreaterOrEqual, Version: "42"}), Equals, true)
	c.Check(p.MatchesDependency(Dependency{Pkg: "fun", Relation: VersionLess, Version: "42"}), Equals, false)
}

func (s *PackageSuite) TestGetDependencies(c *C) {
	p := NewPackageFromControlFile(s.stanza)
	c.Check(p.GetDependencies(0), DeepEquals, []string{"libc6 (>= 2.7)", "alien-arena-data (>= 7.40)", "dpkg (>= 1.6)"})
	c.Check(p.GetDependencies(DepFollowSuggests), DeepEquals, []string{"libc6 (>= 2.7)", "alien-arena-data (>= 7.40)", "dpkg (>= 1.6)", "alien-arena-mars"})
	c.Check(p.GetDependencies(DepFollowSuggests|DepFollowRecommends), DeepEquals, []string{"libc6 (>= 2.7)", "alien-arena-data (>= 7.40)", "dpkg (>= 1.6)", "aliean-arena-luna", "alien-arena-mars"})

	c.Check(p.GetDependencies(DepFollowSource), DeepEquals, []string{"libc6 (>= 2.7)", "alien-arena-data (>= 7.40)", "dpkg (>= 1.6)", "alien-arena (= 7.40-2) {source}"})
	p.Source = "alien-arena (7.40-3)"
	c.Check(p.GetDependencies(DepFollowSource), DeepEquals, []string{"libc6 (>= 2.7)", "alien-arena-data (>= 7.40)", "dpkg (>= 1.6)", "alien-arena (7.40-3) {source}"})
	p.Source = ""
	c.Check(p.GetDependencies(DepFollowSource), DeepEquals, []string{"libc6 (>= 2.7)", "alien-arena-data (>= 7.40)", "dpkg (>= 1.6)", "alien-arena-common (= 7.40-2) {source}"})

	p, _ = NewSourcePackageFromControlFile(s.sourceStanza)
	c.Check(p.GetDependencies(0), DeepEquals, []string{})
	c.Check(p.GetDependencies(DepFollowBuild), DeepEquals, []string{"cdbs", "debhelper (>= 7)", "default-jdk", "maven-debian-helper", "default-jdk-doc", "junit (>= 3.8.1)", "libannotation-indexer-java (>= 1.3)", "libannotation-indexer-java-doc", "libasm3-java", "libmaven-install-plugin-java", "libmaven-javadoc-plugin-java", "libmaven-scm-java", "libmaven2-core-java", "libmaven2-core-java-doc", "libmetainf-services-java", "libmetainf-services-java-doc", "libmaven-plugin-tools-java (>= 2.8)"})
}

func (s *PackageSuite) TestPoolDirectory(c *C) {
	p := NewPackageFromControlFile(s.stanza)
	dir, err := p.PoolDirectory()
	c.Check(err, IsNil)
	c.Check(dir, Equals, "a/alien-arena")

	p = NewPackageFromControlFile(packageStanza.Copy())
	p.Source = ""
	dir, err = p.PoolDirectory()
	c.Check(err, IsNil)
	c.Check(dir, Equals, "a/alien-arena-common")

	p = NewPackageFromControlFile(packageStanza.Copy())
	p.Source = "libarena"
	dir, err = p.PoolDirectory()
	c.Check(err, IsNil)
	c.Check(dir, Equals, "liba/libarena")

	p = NewPackageFromControlFile(packageStanza.Copy())
	p.Source = "gcc-defaults (1.77)"
	dir, err = p.PoolDirectory()
	c.Check(err, IsNil)
	c.Check(dir, Equals, "g/gcc-defaults")

	p = NewPackageFromControlFile(packageStanza.Copy())
	p.Source = "l"
	_, err = p.PoolDirectory()
	c.Check(err, ErrorMatches, ".* too short")

	p = NewPackageFromControlFile(packageStanza.Copy())
	p.Source = "lib"
	dir, err = p.PoolDirectory()
	c.Check(err, IsNil)
	c.Check(dir, Equals, "lib/lib")

	for _, source := range []string{"../../../../home/user/.ssh", "a/b", "a\\b", "..", ".hidden"} {
		p = NewPackageFromControlFile(packageStanza.Copy())
		p.Source = source
		_, err = p.PoolDirectory()
		c.Check(err, ErrorMatches, ".* is not a valid directory name", Commentf("source %q", source))
	}

	p, err = NewSourcePackageFromControlFile(s.sourceStanza.Copy())
	c.Assert(err, IsNil)
	p.Name = "../../tmp/x"
	_, err = p.PoolDirectory()
	c.Check(err, ErrorMatches, ".* is not a valid directory name")
}

func (s *PackageSuite) TestValidate(c *C) {
	c.Check(NewPackageFromControlFile(s.stanza).Validate(), IsNil)

	src, err := NewSourcePackageFromControlFile(s.sourceStanza.Copy())
	c.Assert(err, IsNil)
	c.Check(src.Validate(), IsNil)

	p := NewPackageFromControlFile(packageStanza.Copy())
	p.Source = "../x"
	c.Check(p.Validate(), ErrorMatches, ".* is not a valid directory name")

	p = NewPackageFromControlFile(packageStanza.Copy())
	p.Architecture = "../../x"
	c.Check(p.Validate(), ErrorMatches, "architecture .* is not a valid directory name")

	stanza := packageStanza.Copy()
	stanza["Filename"] = "pool/main/a/alien-arena/.."
	c.Check(NewPackageFromControlFile(stanza).Validate(), ErrorMatches, "file name .* is not a valid file name")

	stanza = packageStanza.Copy()
	stanza["SHA256"] = "../../../../../../../../../../../x"
	c.Check(NewPackageFromControlFile(stanza).Validate(), ErrorMatches, "file .* has an invalid checksum")

	stanza = packageStanza.Copy()
	stanza["MD5sum"] = "zz" + stanza["MD5sum"][2:]
	c.Check(NewPackageFromControlFile(stanza).Validate(), ErrorMatches, "file .* has an invalid checksum")

	installer := &Package{Name: "installer", Architecture: "i386", IsInstaller: true, extra: &Stanza{}, deps: &PackageDependencies{}}
	installer.UpdateFiles(PackageFiles{{Filename: "./netboot/netboot.tar.gz"}})
	c.Check(installer.Validate(), IsNil)

	installer.UpdateFiles(PackageFiles{{Filename: "../../netboot.tar.gz"}})
	c.Check(installer.Validate(), ErrorMatches, "file name .* is not a valid relative path")

	installer.UpdateFiles(PackageFiles{{Filename: "./netboot/../../binary-i386/Packages"}})
	c.Check(installer.Validate(), ErrorMatches, "file name .* is not a valid relative path")
}

func (s *PackageSuite) TestLinkFromPool(c *C) {
	packagePool := files.NewPackagePool(c.MkDir(), false)
	cs := files.NewMockChecksumStorage()
	publishedStorage := files.NewPublishedStorage(c.MkDir(), "", "")
	p := NewPackageFromControlFile(s.stanza)

	tmpFilepath := filepath.Join(c.MkDir(), "file")
	c.Assert(os.WriteFile(tmpFilepath, nil, 0777), IsNil)

	p.Files()[0].PoolPath, _ = packagePool.Import(tmpFilepath, p.Files()[0].Filename, &p.Files()[0].Checksums, false, cs)

	err := p.LinkFromPool(publishedStorage, packagePool, "", "pool/non-free/a/alien-arena", false)
	c.Check(err, IsNil)
	c.Check(p.Files()[0].Filename, Equals, "alien-arena-common_7.40-2_i386.deb")
	c.Check(p.Files()[0].downloadPath, Equals, "pool/non-free/a/alien-arena")

	p.IsSource = true
	err = p.LinkFromPool(publishedStorage, packagePool, "", "pool/non-free/a/alien-arena", false)
	c.Check(err, IsNil)
	c.Check(p.Extra()["Directory"], Equals, "pool/non-free/a/alien-arena")
}

func (s *PackageSuite) TestFilepathList(c *C) {
	packagePool := files.NewPackagePool(c.MkDir(), true)
	p := NewPackageFromControlFile(s.stanza)

	list, err := p.FilepathList(packagePool)
	c.Check(err, IsNil)
	c.Check(list, DeepEquals, []string{"1e/8c/alien-arena-common_7.40-2_i386.deb"})
}

func (s *PackageSuite) TestDownloadList(c *C) {
	packagePool := files.NewPackagePool(c.MkDir(), false)
	cs := files.NewMockChecksumStorage()
	p := NewPackageFromControlFile(s.stanza)
	p.Files()[0].Checksums.Size = 5

	list, err := p.DownloadList(packagePool, cs)
	c.Check(err, IsNil)
	c.Check(list, DeepEquals, []PackageDownloadTask{
		{
			File: &p.Files()[0],
		},
	})

	tmpFilepath := filepath.Join(c.MkDir(), "file")
	c.Assert(os.WriteFile(tmpFilepath, []byte("abcde"), 0777), IsNil)
	p.Files()[0].PoolPath, _ = packagePool.Import(tmpFilepath, p.Files()[0].Filename, &p.Files()[0].Checksums, false, cs)

	list, err = p.DownloadList(packagePool, cs)
	c.Check(err, IsNil)
	c.Check(list, DeepEquals, []PackageDownloadTask{})
}

func (s *PackageSuite) TestVerifyFiles(c *C) {
	p := NewPackageFromControlFile(s.stanza)

	packagePool := files.NewPackagePool(c.MkDir(), false)
	cs := files.NewMockChecksumStorage()

	tmpFilepath := filepath.Join(c.MkDir(), "file")
	c.Assert(os.WriteFile(tmpFilepath, []byte("abcde"), 0777), IsNil)

	p.Files()[0].PoolPath, _ = packagePool.Import(tmpFilepath, p.Files()[0].Filename, &p.Files()[0].Checksums, false, cs)

	p.Files()[0].Checksums.Size = 100
	result, err := p.VerifyFiles(packagePool, cs)
	c.Check(err, IsNil)
	c.Check(result, Equals, false)

	p.Files()[0].Checksums.Size = 5

	result, err = p.VerifyFiles(packagePool, cs)
	c.Check(err, IsNil)
	c.Check(result, Equals, true)
}

var packageStanza = Stanza{"Source": "alien-arena", "Pre-Depends": "dpkg (>= 1.6)", "Suggests": "alien-arena-mars", "Recommends": "aliean-arena-luna", "Depends": "libc6 (>= 2.7), alien-arena-data (>= 7.40)", "Filename": "pool/contrib/a/alien-arena/alien-arena-common_7.40-2_i386.deb", "SHA1": "46955e48cad27410a83740a21d766ce362364024", "SHA256": "eb4afb9885cba6dc70cccd05b910b2dbccc02c5900578be5e99f0d3dbf9d76a5", "Priority": "extra", "Maintainer": "Debian Games Team <pkg-games-devel@lists.alioth.debian.org>", "Description": "Common files for Alien Arena client and server ALIEN ARENA is a standalone 3D first person online deathmatch shooter\n crafted from the original source code of Quake II and Quake III, released\n by id Software under the GPL license. With features including 32 bit\n graphics, new particle engine and effects, light blooms, reflective water,\n hi resolution textures and skins, hi poly models, stain maps, ALIEN ARENA\n pushes the envelope of graphical beauty rivaling today's top games.\n .\n This package installs the common files for Alien Arena.\n", "Homepage": "http://red.planetarena.org", "Tag": "role::app-data, role::shared-lib, special::auto-inst-parts", "Installed-Size": "456", "Version": "7.40-2", "Replaces": "alien-arena (<< 7.33-1)", "Size": "187518", "MD5sum": "1e8cba92c41420aa7baa8a5718d67122", "Package": "alien-arena-common", "Section": "contrib/games", "Architecture": "i386"}

const sourcePackageMeta = `Package: access-modifier-checker
Binary: libaccess-modifier-checker-java, libaccess-modifier-checker-java-doc
Version: 1.0-4
Maintainer: Debian Java Maintainers <pkg-java-maintainers@lists.alioth.debian.org>
Uploaders: James Page <james.page@ubuntu.com>
Build-Depends: cdbs, debhelper (>= 7), default-jdk, maven-debian-helper
Build-Depends-Indep: default-jdk-doc, junit (>= 3.8.1), libannotation-indexer-java (>= 1.3), libannotation-indexer-java-doc, libasm3-java, libmaven-install-plugin-java, libmaven-javadoc-plugin-java, libmaven-scm-java, libmaven2-core-java, libmaven2-core-java-doc, libmetainf-services-java, libmetainf-services-java-doc, libmaven-plugin-tools-java (>= 2.8)
Architecture: all
Standards-Version: 3.9.3
Format: 3.0 (quilt)
Files:
 ab56b4d92b40713acc5af89985d4b786 5 access-modifier-checker_1.0-4.debian.tar.gz
 900150983cd24fb0d6963f7d28e17f72 3 access-modifier-checker_1.0-4.dsc
 e2fc714c4727ee9395f324cd2e7f331f 4 access-modifier-checker_1.0.orig.tar.gz
Dm-Upload-Allowed: yes
Vcs-Browser: http://git.debian.org/?p=pkg-java/access-modifier-checker.git
Vcs-Git: git://git.debian.org/git/pkg-java/access-modifier-checker.git
Checksums-Sha1:
 03de6c570bfe24bfc328ccd7ca46b76eadaf4334 5 access-modifier-checker_1.0-4.debian.tar.gz
 a9993e364706816aba3e25717850c26c9cd0d89d 3 access-modifier-checker_1.0-4.dsc
 81fe8bfe87576c3ecb22426f8e57847382917acf 4 access-modifier-checker_1.0.orig.tar.gz
Checksums-Sha256:
 36bbe50ed96841d10443bcb670d6554f0a34b761be67ec9c4a8ad2c0c44ca42c 5 access-modifier-checker_1.0-4.debian.tar.gz
 ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad 3 access-modifier-checker_1.0-4.dsc
 88d4266fd4e6338d13b845fcf289579d209c897823b9217da3e161936f031589 4 access-modifier-checker_1.0.orig.tar.gz
Homepage: https://github.com/kohsuke/access-modifier
Package-List:
 libaccess-modifier-checker-java deb java optional
 libaccess-modifier-checker-java-doc deb doc optional
Directory: pool/main/a/access-modifier-checker
Priority: source
Section: java
`

const udebPackageMeta = `Package: dmidecode-udeb
Source: dmidecode
Version: 2.11-9
Installed-Size: 115
Maintainer: Daniel Baumann <daniel.baumann@progress-technologies.net>
Architecture: amd64
Depends: libc6-udeb (>= 2.13)
Description: SMBIOS/DMI table decoder (udeb)
Description-md5: bdfb786c6a57097be8c8600b800e749f
Section: debian-installer
Priority: optional
Filename: pool/main/d/dmidecode/dmidecode-udeb_2.11-9_amd64.udeb
Size: 29188
MD5sum: ae70341c4d96dcded89fa670bcfea31e
SHA1: 9532ae4226a85805189a671ee0283f719d48a5ba
SHA256: bbb3a2cb07f741c3995b6d4bb08d772d83582b93a0236d4ea7736bc0370fc320`

const installerPackageMeta = `9d8bb14044dee520f4706ab197dfff10e9e39ecb3c1a402331712154e8284b2e  ./MANIFEST.udebs
dab96042d8e25e0f6bbb8d7c5bd78543afb5eb31a4a8b122ece68ab197228028  ./udeb.list`

func (s *PackageSuite) TestArchitectureVariantMatchesIndexArchitecture(c *C) {
	for _, tc := range []struct {
		base, variant, target string
		matches               bool
	}{
		{"amd64", "", "amd64", true},
		{"amd64", "", "amd64v3", false},
		{"amd64", "amd64v3", "amd64", false},
		{"amd64", "amd64v3", "amd64v3", true},
		{"all", "", "amd64", true},
		{"all", "", "amd64v3", true},
		{"all", "", "source", false},
		{"source", "", "source", true},
		{"source", "", "amd64v3", false},
	} {
		p := &Package{Architecture: tc.base, ArchitectureVariant: tc.variant, IsSource: tc.base == "source"}
		c.Check(p.MatchesIndexArchitecture(tc.target), Equals, tc.matches, Commentf("base=%s variant=%s target=%s", tc.base, tc.variant, tc.target))
	}
	p := &Package{Architecture: "amd64", ArchitectureVariant: "amd64v3"}
	c.Check(p.MatchesArchitecture("amd64"), Equals, true)
	c.Check(p.MatchesArchitecture("amd64v3"), Equals, false)
}

func (s *PackageSuite) TestArchitectureVariantDisplayNames(c *C) {
	for _, variant := range []string{"", "amd64v3"} {
		p := &Package{Name: "test-package", Version: "1.0", Architecture: "amd64", ArchitectureVariant: variant}
		expected := "test-package_1.0_amd64"
		if variant != "" {
			expected = "test-package_1.0_amd64v3"
		}
		c.Check(p.String(), Equals, expected)
		c.Check(p.GetFullName(), Equals, expected)
		c.Check(p.GetArchitecture(), Equals, "amd64")
	}
}
