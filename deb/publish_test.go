package deb

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aptly-dev/aptly/aptly"
	"github.com/aptly-dev/aptly/database"
	"github.com/aptly-dev/aptly/database/goleveldb"
	"github.com/aptly-dev/aptly/files"
	"github.com/aptly-dev/aptly/utils"
	"github.com/ugorji/go/codec"

	. "gopkg.in/check.v1"
)

type pathExistsChecker struct {
	*CheckerInfo
}

var PathExists = &pathExistsChecker{
	&CheckerInfo{Name: "PathExists", Params: []string{"path"}},
}

func (checker *pathExistsChecker) Check(params []interface{}, names []string) (result bool, error string) {
	_, err := os.Stat(params[0].(string))
	return err == nil, ""
}

type NullSigner struct{}

func (n *NullSigner) Init() error {
	return nil
}

func (n *NullSigner) SetKey(keyRef string) {
}

func (n *NullSigner) SetBatch(batch bool) {
}

func (n *NullSigner) SetKeyRing(keyring, secretKeyring string) {
}

func (n *NullSigner) SetPassphrase(passphrase, passphraseFile string) {
}

func (n *NullSigner) DetachedSign(source string, destination string) error {
	return os.WriteFile(destination, []byte{}, 0644)
}

func (n *NullSigner) ClearSign(source string, destination string) error {
	return os.WriteFile(destination, []byte{}, 0644)
}

type FakeStorageProvider struct {
	storages map[string]aptly.PublishedStorage
}

type concurrentTestStorage struct {
	aptly.PublishedStorage
	concurrency      int
	mu               sync.Mutex
	active           int
	maxActive        int
	release          chan struct{}
	releaseTriggered bool
	linkError        error
}

func (s *concurrentTestStorage) PublishConcurrency() int {
	return s.concurrency
}

func (s *concurrentTestStorage) LinkFromPool(publishedPrefix, publishedRelPath, fileName string,
	sourcePool aptly.PackagePool, sourcePath string, sourceChecksums utils.ChecksumInfo, force bool) error {
	if s.linkError != nil {
		return s.linkError
	}
	if s.release == nil {
		return s.PublishedStorage.LinkFromPool(publishedPrefix, publishedRelPath, fileName, sourcePool, sourcePath, sourceChecksums, force)
	}

	s.mu.Lock()
	s.active++
	s.maxActive = max(s.maxActive, s.active)
	if s.active == s.concurrency && !s.releaseTriggered {
		close(s.release)
		s.releaseTriggered = true
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active--
		s.mu.Unlock()
	}()

	select {
	case <-s.release:
	case <-time.After(time.Second):
		return errors.New("package uploads did not overlap")
	}

	return s.PublishedStorage.LinkFromPool(publishedPrefix, publishedRelPath, fileName, sourcePool, sourcePath, sourceChecksums, force)
}

func (p *FakeStorageProvider) GetPublishedStorage(name string) (aptly.PublishedStorage, error) {
	storage, ok := p.storages[name]
	if !ok {
		return nil, fmt.Errorf("unknown storage: %#v", name)
	}
	return storage, nil
}

type fakeAsyncPublishedStorage struct {
	beginCalls      int
	removeDirsCalls int
	commitCalls     int
	rollbackCalls   int
	removeErr       error
	commitErr       error
}

var _ aptly.PublishedStorage = (*fakeAsyncPublishedStorage)(nil)

func (s *fakeAsyncPublishedStorage) BeginAsyncRemoveBatch() aptly.PublishedStorage {
	s.beginCalls++
	return s
}

func (s *fakeAsyncPublishedStorage) CommitAsyncRemoves() error {
	s.commitCalls++
	return s.commitErr
}

func (s *fakeAsyncPublishedStorage) RollbackAsyncRemoves() error {
	s.rollbackCalls++
	return nil
}

func (s *fakeAsyncPublishedStorage) MkDir(string) error           { return nil }
func (s *fakeAsyncPublishedStorage) PutFile(string, string) error { return nil }
func (s *fakeAsyncPublishedStorage) RemoveDirs(string, aptly.Progress) error {
	s.removeDirsCalls++
	return s.removeErr
}
func (s *fakeAsyncPublishedStorage) Remove(string) error { return nil }
func (s *fakeAsyncPublishedStorage) LinkFromPool(string, string, string, aptly.PackagePool, string, utils.ChecksumInfo, bool) error {
	return nil
}
func (s *fakeAsyncPublishedStorage) Filelist(string) ([]string, error) { return nil, nil }
func (s *fakeAsyncPublishedStorage) RenameFile(string, string) error   { return nil }
func (s *fakeAsyncPublishedStorage) SymLink(string, string) error      { return nil }
func (s *fakeAsyncPublishedStorage) HardLink(string, string) error     { return nil }
func (s *fakeAsyncPublishedStorage) FileExists(string) (bool, error)   { return false, nil }
func (s *fakeAsyncPublishedStorage) ReadLink(string) (string, error)   { return "", nil }

type recordingBulkPublishedStorage struct {
	aptly.PublishedStorage
	removed []string
	err     error
}

func (s *recordingBulkPublishedStorage) RemoveFiles(paths []string) error {
	s.removed = append(s.removed, paths...)
	return s.err
}

type failingRemovePublishedStorage struct {
	aptly.PublishedStorage
	err error
}

func (s *failingRemovePublishedStorage) Remove(string) error {
	return s.err
}

type PublishedRepoSuite struct {
	PackageListMixinSuite
	repo, repo2, repo3, repo4, repo5    *PublishedRepo
	root, root2                         string
	provider                            *FakeStorageProvider
	publishedStorage, publishedStorage2 *files.PublishedStorage
	packagePool                         aptly.PackagePool
	cs                                  aptly.ChecksumStorage
	localRepo                           *LocalRepo
	snapshot, snapshot2                 *Snapshot
	db                                  database.Storage
	factory                             *CollectionFactory
	packageCollection                   *PackageCollection
	reflistCollection                   *RefListCollection
}

var _ = Suite(&PublishedRepoSuite{})

func (s *PublishedRepoSuite) SetUpTest(c *C) {
	s.SetUpPackages()

	s.db, _ = goleveldb.NewOpenDB(c.MkDir())
	s.factory = NewCollectionFactory(s.db)

	s.root = c.MkDir()
	s.publishedStorage = files.NewPublishedStorage(s.root, "", "")
	s.root2 = c.MkDir()
	s.publishedStorage2 = files.NewPublishedStorage(s.root2, "", "")
	s.provider = &FakeStorageProvider{map[string]aptly.PublishedStorage{
		"":            s.publishedStorage,
		"files:other": s.publishedStorage2}}
	s.packagePool = files.NewPackagePool(s.root, false)
	s.cs = files.NewMockChecksumStorage()

	tmpFilepath := filepath.Join(c.MkDir(), "file")
	c.Assert(os.WriteFile(tmpFilepath, nil, 0777), IsNil)

	var err error
	s.p1.Files()[0].PoolPath, err = s.packagePool.Import(tmpFilepath, s.p1.Files()[0].Filename, &s.p1.Files()[0].Checksums, false, s.cs)
	c.Assert(err, IsNil)

	s.p1.UpdateFiles(s.p1.Files())
	s.p2.UpdateFiles(s.p1.Files())
	s.p3.UpdateFiles(s.p1.Files())

	s.reflist = NewSplitRefListFromPackageList(s.list)
	s.reflistCollection = s.factory.RefListCollection()

	repo, _ := NewRemoteRepo("yandex", "http://mirror.yandex.ru/debian/", "squeeze", []string{"main"}, []string{}, false, false, false, false)
	repo.packageRefs = s.reflist
	_ = s.factory.RemoteRepoCollection().Add(repo, s.reflistCollection)

	s.localRepo = NewLocalRepo("local1", "comment1")
	s.localRepo.packageRefs = s.reflist
	_ = s.factory.LocalRepoCollection().Add(s.localRepo, s.reflistCollection)

	s.snapshot, _ = NewSnapshotFromRepository("snap", repo)
	_ = s.factory.SnapshotCollection().Add(s.snapshot, s.reflistCollection)

	s.snapshot2, _ = NewSnapshotFromRepository("snap", repo)
	_ = s.factory.SnapshotCollection().Add(s.snapshot2, s.reflistCollection)

	s.packageCollection = s.factory.PackageCollection()
	_ = s.packageCollection.Update(s.p1)
	_ = s.packageCollection.Update(s.p2)
	_ = s.packageCollection.Update(s.p3)

	s.repo, _ = NewPublishedRepo("", "ppa", "squeeze", nil, []string{"main"}, []interface{}{s.snapshot}, s.factory, false)
	s.repo.SkipContents = true

	s.repo2, _ = NewPublishedRepo("", "ppa", "maverick", nil, []string{"main"}, []interface{}{s.localRepo}, s.factory, false)
	s.repo2.SkipContents = true

	s.repo3, _ = NewPublishedRepo("", "linux", "natty", nil, []string{"main", "contrib"}, []interface{}{s.snapshot, s.snapshot2}, s.factory, false)
	s.repo3.SkipContents = true

	s.repo4, _ = NewPublishedRepo("", "ppa", "maverick", []string{"source"}, []string{"main"}, []interface{}{s.localRepo}, s.factory, false)
	s.repo4.SkipContents = true

	s.repo5, _ = NewPublishedRepo("files:other", "ppa", "maverick", []string{"source"}, []string{"main"}, []interface{}{s.localRepo}, s.factory, false)
	s.repo5.SkipContents = true
}

func (s *PublishedRepoSuite) TearDownTest(c *C) {
	_ = s.db.Close()
}

func (s *PublishedRepoSuite) TestNewPublishedRepo(c *C) {
	c.Check(s.repo.sourceItems["main"].snapshot, Equals, s.snapshot)
	c.Check(s.repo.SourceKind, Equals, "snapshot")
	c.Check(s.repo.Sources["main"], Equals, s.snapshot.UUID)
	c.Check(s.repo.Components(), DeepEquals, []string{"main"})

	c.Check(s.repo2.sourceItems["main"].localRepo, Equals, s.localRepo)
	c.Check(s.repo2.SourceKind, Equals, "local")
	c.Check(s.repo2.Sources["main"], Equals, s.localRepo.UUID)
	c.Check(s.repo2.sourceItems["main"].packageRefs.Len(), Equals, 3)
	c.Check(s.repo2.Components(), DeepEquals, []string{"main"})

	c.Check(s.repo.RefList("main").Len(), Equals, 3)
	c.Check(s.repo2.RefList("main").Len(), Equals, 3)

	c.Check(s.repo3.Sources, DeepEquals, map[string]string{"main": s.snapshot.UUID, "contrib": s.snapshot2.UUID})
	c.Check(s.repo3.SourceKind, Equals, "snapshot")
	c.Check(s.repo3.sourceItems["main"].snapshot, Equals, s.snapshot)
	c.Check(s.repo3.sourceItems["contrib"].snapshot, Equals, s.snapshot2)
	c.Check(s.repo3.Components(), DeepEquals, []string{"contrib", "main"})

	c.Check(s.repo3.RefList("main").Len(), Equals, 3)
	c.Check(s.repo3.RefList("contrib").Len(), Equals, 3)

	c.Check(func() { _, _ = NewPublishedRepo("", ".", "a", nil, nil, nil, s.factory, false) }, PanicMatches, "publish with empty sources")
	c.Check(func() {
		_, _ = NewPublishedRepo("", ".", "a", nil, []string{"main"}, []interface{}{s.snapshot, s.snapshot2}, s.factory, false)
	}, PanicMatches, "sources and components should be equal in size")
	c.Check(func() {
		_, _ = NewPublishedRepo("", ".", "a", nil, []string{"main", "contrib"}, []interface{}{s.localRepo, s.snapshot2}, s.factory, false)
	}, PanicMatches, "interface conversion:.*")

	_, err := NewPublishedRepo("", ".", "a", nil, []string{"main", "main"}, []interface{}{s.snapshot, s.snapshot2}, s.factory, false)
	c.Check(err, ErrorMatches, "duplicate component name: main")

	_, err = NewPublishedRepo("", ".", "wheezy/updates", nil, []string{"main"}, []interface{}{s.snapshot}, s.factory, false)
	c.Check(err, IsNil)
}

func (s *PublishedRepoSuite) TestMultiDistPool(c *C) {
	s.provider.storages[""] = &concurrentTestStorage{PublishedStorage: s.publishedStorage, concurrency: 3}

	repo, err := NewPublishedRepo("", "ppa", "squeeze", nil, []string{"main"}, []interface{}{s.snapshot}, s.factory, true)
	c.Assert(err, IsNil)
	err = repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, IsNil)

	publishedStorage := files.NewPublishedStorage(s.root, "", "")

	c.Check(repo.Architectures, DeepEquals, []string{"i386"})

	rf, err := os.Open(filepath.Join(publishedStorage.PublicPath(), "ppa/dists/squeeze/Release"))
	c.Assert(err, IsNil)

	cfr := NewControlFileReader(rf, true, false)
	st, err := cfr.ReadStanza()
	c.Assert(err, IsNil)

	c.Check(st["Origin"], Equals, "ppa squeeze")
	c.Check(st["Components"], Equals, "main")
	c.Check(st["Architectures"], Equals, "i386")

	pf, err := os.Open(filepath.Join(publishedStorage.PublicPath(), "ppa/dists/squeeze/main/binary-i386/Packages"))
	c.Assert(err, IsNil)

	cfr = NewControlFileReader(pf, false, false)

	for i := 0; i < 3; i++ {
		st, err = cfr.ReadStanza()
		c.Assert(err, IsNil)

		c.Check(st["Filename"], Equals, "pool/squeeze/main/a/alien-arena/alien-arena-common_7.40-2_i386.deb")
	}

	st, err = cfr.ReadStanza()
	c.Assert(err, IsNil)
	c.Assert(st, IsNil)

	drf, err := os.Open(filepath.Join(publishedStorage.PublicPath(), "ppa/dists/squeeze/main/binary-i386/Release"))
	c.Assert(err, IsNil)

	cfr = NewControlFileReader(drf, true, false)
	st, err = cfr.ReadStanza()
	c.Assert(err, IsNil)

	c.Check(st["Archive"], Equals, "squeeze")
	c.Check(st["Architecture"], Equals, "i386")

	_, err = os.Stat(filepath.Join(publishedStorage.PublicPath(), "ppa/pool/squeeze/main/a/alien-arena/alien-arena-common_7.40-2_i386.deb"))
	c.Assert(err, IsNil)

}

func (s *PublishedRepoSuite) TestPackageUploadsConcurrent(c *C) {
	// The endpoint setting overrides the global one.
	savedPublishConcurrency := utils.Config.PublishConcurrency
	defer func() { utils.Config.PublishConcurrency = savedPublishConcurrency }()
	utils.Config.PublishConcurrency = 1

	for _, pkg := range []*Package{s.p1, s.p2, s.p3} {
		pkg.Source = ""
		c.Assert(s.packageCollection.Update(pkg), IsNil)
	}

	storage := &concurrentTestStorage{
		PublishedStorage: s.publishedStorage,
		concurrency:      2,
		release:          make(chan struct{}),
	}
	s.provider.storages[""] = storage

	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, IsNil)
	c.Check(storage.maxActive, Equals, 2)
}

func (s *PublishedRepoSuite) TestPackageUploadError(c *C) {
	storage := &concurrentTestStorage{
		PublishedStorage: s.publishedStorage,
		concurrency:      2,
		linkError:        errors.New("upload failed"),
	}
	s.provider.storages[""] = storage

	err := s.repo.Publish(s.packagePool, s.provider, s.factory,
		&NullSigner{}, nil, false, "")
	c.Check(err, ErrorMatches,
		"unable to process packages: upload failed")
}

func (s *PublishedRepoSuite) TestPrefixNormalization(c *C) {

	for _, t := range []struct {
		prefix        string
		expected      string
		errorExpected string
	}{
		{
			prefix:   "ppa",
			expected: "ppa",
		},
		{
			prefix:   "",
			expected: ".",
		},
		{
			prefix:   "/",
			expected: ".",
		},
		{
			prefix:   "//",
			expected: ".",
		},
		{
			prefix:   "//ppa/",
			expected: "ppa",
		},
		{
			prefix:   "ppa/..",
			expected: ".",
		},
		{
			prefix:   "ppa/ubuntu/",
			expected: "ppa/ubuntu",
		},
		{
			prefix:   "ppa/../ubuntu/",
			expected: "ubuntu",
		},
		{
			prefix:        "../ppa/",
			errorExpected: "invalid prefix .*",
		},
		{
			prefix:        "../ppa/../ppa/",
			errorExpected: "invalid prefix .*",
		},
		{
			prefix:        "ppa/dists",
			errorExpected: "invalid prefix .*",
		},
		{
			prefix:        "ppa/pool",
			errorExpected: "invalid prefix .*",
		},
	} {
		repo, err := NewPublishedRepo("", t.prefix, "squeeze", nil, []string{"main"}, []interface{}{s.snapshot}, s.factory, false)
		if t.errorExpected != "" {
			c.Check(err, ErrorMatches, t.errorExpected)
		} else {
			c.Check(repo.Prefix, Equals, t.expected)
		}
	}
}

func (s *PublishedRepoSuite) TestDistributionComponentGuessing(c *C) {
	repo, err := NewPublishedRepo("", "ppa", "", nil, []string{""}, []interface{}{s.snapshot}, s.factory, false)
	c.Check(err, IsNil)
	c.Check(repo.Distribution, Equals, "squeeze")
	c.Check(repo.Components(), DeepEquals, []string{"main"})

	repo, err = NewPublishedRepo("", "ppa", "wheezy", nil, []string{""}, []interface{}{s.snapshot}, s.factory, false)
	c.Check(err, IsNil)
	c.Check(repo.Distribution, Equals, "wheezy")
	c.Check(repo.Components(), DeepEquals, []string{"main"})

	repo, err = NewPublishedRepo("", "ppa", "", nil, []string{"non-free"}, []interface{}{s.snapshot}, s.factory, false)
	c.Check(err, IsNil)
	c.Check(repo.Distribution, Equals, "squeeze")
	c.Check(repo.Components(), DeepEquals, []string{"non-free"})

	repo, err = NewPublishedRepo("", "ppa", "squeeze", nil, []string{""}, []interface{}{s.localRepo}, s.factory, false)
	c.Check(err, IsNil)
	c.Check(repo.Distribution, Equals, "squeeze")
	c.Check(repo.Components(), DeepEquals, []string{"main"})

	_, err = NewPublishedRepo("", "ppa", "", nil, []string{"main"}, []interface{}{s.localRepo}, s.factory, false)
	c.Check(err, ErrorMatches, "unable to guess distribution name, please specify explicitly")

	s.localRepo.DefaultDistribution = "precise"
	s.localRepo.DefaultComponent = "contrib"
	_ = s.factory.LocalRepoCollection().Update(s.localRepo, s.reflistCollection)

	repo, err = NewPublishedRepo("", "ppa", "", nil, []string{""}, []interface{}{s.localRepo}, s.factory, false)
	c.Check(err, IsNil)
	c.Check(repo.Distribution, Equals, "precise")
	c.Check(repo.Components(), DeepEquals, []string{"contrib"})

	s.localRepo.DefaultDistribution = "precise/updates"

	repo, err = NewPublishedRepo("", "ppa", "", nil, []string{""}, []interface{}{s.localRepo}, s.factory, false)
	c.Check(err, IsNil)
	c.Check(repo.Distribution, Equals, "precise/updates")
	c.Check(repo.Components(), DeepEquals, []string{"contrib"})

	repo, err = NewPublishedRepo("", "ppa", "", nil, []string{"", "contrib"}, []interface{}{s.snapshot, s.snapshot2}, s.factory, false)
	c.Check(err, IsNil)
	c.Check(repo.Distribution, Equals, "squeeze")
	c.Check(repo.Components(), DeepEquals, []string{"contrib", "main"})

	_, err = NewPublishedRepo("", "ppa", "", nil, []string{"", ""}, []interface{}{s.snapshot, s.snapshot2}, s.factory, false)
	c.Check(err, ErrorMatches, "duplicate component name: main")
}

func (s *PublishedRepoSuite) TestUpdate(c *C) {
	revision := s.repo2.ObtainRevision()
	sources := revision.Sources
	sources["test"] = "local1"

	result, err := s.repo2.Update(s.factory, nil)
	c.Assert(err, IsNil)
	c.Assert(result, NotNil)
	c.Assert(s.repo2.Revision, IsNil)

	c.Assert(result.AddedSources, DeepEquals, map[string]string{"test": "local1"})
	c.Assert(result.UpdatedSources, DeepEquals, map[string]string{"main": "local1"})
	c.Assert(result.RemovedSources, DeepEquals, map[string]string{})

	c.Assert(result.AddedComponents(), DeepEquals, []string{"test"})
	c.Assert(result.UpdatedComponents(), DeepEquals, []string{"main"})
	c.Assert(result.RemovedComponents(), DeepEquals, []string{})
}

func (s *PublishedRepoSuite) checkArchitectureVariantPublication(c *C, architectures []string) {
	list := NewPackageList()
	for _, arch := range []string{"amd64", "amd64v3"} {
		filename := "example_1.0_" + arch + ".deb"
		stanza := Stanza{"Package": "example", "Version": "1.0", "Architecture": "amd64", "Filename": filename}
		if arch == "amd64v3" {
			stanza["Architecture-Variant"] = "amd64v3"
		}
		p := NewPackageFromControlFile(stanza)
		inputPath := filepath.Join(c.MkDir(), filename)
		c.Assert(os.WriteFile(inputPath, nil, 0644), IsNil)
		var err error
		p.Files()[0].PoolPath, err = s.packagePool.Import(inputPath, filename, &p.Files()[0].Checksums, false, s.cs)
		c.Assert(err, IsNil)
		p.UpdateFiles(p.Files())
		c.Assert(s.packageCollection.Update(p), IsNil)
		c.Assert(list.Add(p), IsNil)
	}
	local := NewLocalRepo("architecture-variant", "")
	local.packageRefs = NewSplitRefListFromPackageList(list)
	c.Assert(s.factory.LocalRepoCollection().Add(local, s.reflistCollection), IsNil)
	repo, err := NewPublishedRepo("", "variant-test", "test", architectures, []string{"main"}, []interface{}{local}, s.factory, false)
	c.Assert(err, IsNil)
	repo.SkipContents = true
	c.Assert(repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, ""), IsNil)

	root := filepath.Join(s.publishedStorage.PublicPath(), "variant-test")
	releaseData, err := os.ReadFile(filepath.Join(root, "dists/test/Release"))
	c.Assert(err, IsNil)
	release, err := NewControlFileReader(bytes.NewReader(releaseData), true, false).ReadStanza()
	c.Assert(err, IsNil)
	c.Check(release["Architectures"], Equals, "amd64 amd64v3")

	for _, arch := range []string{"amd64", "amd64v3"} {
		filename := "example_1.0_" + arch + ".deb"
		c.Check(filepath.Join(root, "pool/main/e/example", filename), PathExists)
		indexPath := filepath.Join(root, "dists/test/main", "binary-"+arch, "Packages")
		data, err := os.ReadFile(indexPath)
		if !c.Check(err, IsNil, Commentf("index %s must exist", arch)) {
			continue
		}
		reader := NewControlFileReader(bytes.NewReader(data), false, false)
		var entries []Stanza
		for {
			entry, err := reader.ReadStanza()
			c.Assert(err, IsNil)
			if entry == nil {
				break
			}
			entries = append(entries, entry)
		}
		c.Check(entries, HasLen, 1, Commentf("index %s must contain exactly one package", arch))
		var filenames []string
		for _, entry := range entries {
			filenames = append(filenames, entry["Filename"])
			c.Check(entry["Package"], Equals, "example")
			c.Check(entry["Version"], Equals, "1.0")
			c.Check(entry["Architecture"], Equals, "amd64")
			if entry["Filename"] == "pool/main/e/example/example_1.0_amd64v3.deb" {
				c.Check(entry["Architecture-Variant"], Equals, "amd64v3")
			} else {
				_, hasVariant := entry["Architecture-Variant"]
				c.Check(hasVariant, Equals, false)
			}
		}
		c.Check(filenames, DeepEquals, []string{"pool/main/e/example/" + filename}, Commentf("index %s package membership", arch))
	}
}

func (s *PublishedRepoSuite) TestArchitectureVariantPublishAutoArchitectures(c *C) {
	s.checkArchitectureVariantPublication(c, nil)
}

func (s *PublishedRepoSuite) TestArchitectureVariantPublishExplicitArchitectures(c *C) {
	s.checkArchitectureVariantPublication(c, []string{"amd64", "amd64v3"})
}

func (s *PublishedRepoSuite) TestPublish(c *C) {
	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, IsNil)

	c.Check(s.repo.Architectures, DeepEquals, []string{"i386"})

	rf, err := os.Open(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/Release"))
	c.Assert(err, IsNil)

	cfr := NewControlFileReader(rf, true, false)
	st, err := cfr.ReadStanza()
	c.Assert(err, IsNil)

	c.Check(st["Origin"], Equals, "ppa squeeze")
	c.Check(st["Components"], Equals, "main")
	c.Check(st["Architectures"], Equals, "i386")

	pf, err := os.Open(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/main/binary-i386/Packages"))
	c.Assert(err, IsNil)

	cfr = NewControlFileReader(pf, false, false)

	for i := 0; i < 3; i++ {
		st, err = cfr.ReadStanza()
		c.Assert(err, IsNil)

		c.Check(st["Filename"], Equals, "pool/main/a/alien-arena/alien-arena-common_7.40-2_i386.deb")
	}

	st, err = cfr.ReadStanza()
	c.Assert(err, IsNil)
	c.Assert(st, IsNil)

	drf, err := os.Open(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/main/binary-i386/Release"))
	c.Assert(err, IsNil)

	cfr = NewControlFileReader(drf, true, false)
	st, err = cfr.ReadStanza()
	c.Assert(err, IsNil)

	c.Check(st["Archive"], Equals, "squeeze")
	c.Check(st["Architecture"], Equals, "i386")

	_, err = os.Stat(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main/a/alien-arena/alien-arena-common_7.40-2_i386.deb"))
	c.Assert(err, IsNil)
}

func (s *PublishedRepoSuite) TestPublishInvalidPaths(c *C) {
	s.repo.Architectures = []string{"i386", "../x"}
	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Check(err, ErrorMatches, "architecture .* is not a valid directory name")

	s.repo.Architectures = []string{"i386"}
	s.repo.Sources["../x"] = s.repo.Sources["main"]
	err = s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Check(err, ErrorMatches, "component .* is not a valid directory name")
}

func (s *PublishedRepoSuite) TestPublishAppStream(c *C) {
	// Components + icons
	content1 := []byte("DEP-11 test content for Components-amd64.yml.gz")
	tmpFile1 := filepath.Join(c.MkDir(), "Components-amd64.yml.gz")
	c.Assert(os.WriteFile(tmpFile1, content1, 0644), IsNil)

	checksums1 := utils.ChecksumInfo{Size: int64(len(content1))}
	poolPath1, err := s.packagePool.Import(tmpFile1, "Components-amd64.yml.gz", &checksums1, false, s.cs)
	c.Assert(err, IsNil)

	content2 := []byte("DEP-11 icons tar data")
	tmpFile2 := filepath.Join(c.MkDir(), "icons-48x48.tar.gz")
	c.Assert(os.WriteFile(tmpFile2, content2, 0644), IsNil)

	checksums2 := utils.ChecksumInfo{Size: int64(len(content2))}
	poolPath2, err := s.packagePool.Import(tmpFile2, "icons-48x48.tar.gz", &checksums2, false, s.cs)
	c.Assert(err, IsNil)

	// Include contrib file that should be skipped
	contribContent := []byte("DEP-11 contrib content")
	tmpFile3 := filepath.Join(c.MkDir(), "Components-contrib.yml.gz")
	c.Assert(os.WriteFile(tmpFile3, contribContent, 0644), IsNil)

	checksums3 := utils.ChecksumInfo{Size: int64(len(contribContent))}
	poolPath3, err := s.packagePool.Import(tmpFile3, "Components-contrib.yml.gz", &checksums3, false, s.cs)
	c.Assert(err, IsNil)

	s.snapshot.AppStreamFiles = map[string]string{
		"main/dep11/Components-amd64.yml.gz":    poolPath1,
		"main/dep11/icons-48x48.tar.gz":         poolPath2,
		"contrib/dep11/Components-amd64.yml.gz": poolPath3,
	}

	err = s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, IsNil)

	// Both main files should exist
	appstreamPath1 := filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/main/dep11/Components-amd64.yml.gz")
	c.Check(appstreamPath1, PathExists)
	actual1, err := os.ReadFile(appstreamPath1)
	c.Assert(err, IsNil)
	c.Check(actual1, DeepEquals, content1)

	appstreamPath2 := filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/main/dep11/icons-48x48.tar.gz")
	c.Check(appstreamPath2, PathExists)
	actual2, err := os.ReadFile(appstreamPath2)
	c.Assert(err, IsNil)
	c.Check(actual2, DeepEquals, content2)

	// Contrib file should not appear
	contribPath := filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/contrib/dep11/Components-amd64.yml.gz")
	_, statErr := os.Stat(contribPath)
	c.Check(os.IsNotExist(statErr), Equals, true)

	// Release file should reference AppStream files
	rf, err := os.Open(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/Release"))
	c.Assert(err, IsNil)
	defer func() { _ = rf.Close() }()

	cfr := NewControlFileReader(rf, true, false)
	st, err := cfr.ReadStanza()
	c.Assert(err, IsNil)

	c.Check(st["MD5Sum"], Matches, "(?s).*main/dep11/Components-amd64\\.yml\\.gz.*")
	c.Check(st["SHA256"], Matches, "(?s).*main/dep11/Components-amd64\\.yml\\.gz.*")

	// Pool open error
	s.snapshot.AppStreamFiles = map[string]string{
		"main/dep11/Components-amd64.yml.gz": "nonexistent/pool/path",
	}

	err = s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, ErrorMatches, "unable to open AppStream file from pool.*")

	// file name stored in a snapshot outside of dep11
	s.snapshot.AppStreamFiles = map[string]string{
		"main/dep11/../binary-i386/Packages": poolPath1,
	}

	err = s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, ErrorMatches, "AppStream file name .* is not a valid relative path")
}

func (s *PublishedRepoSuite) importAppStreamFile(c *C, name string, content []byte) string {
	tmpFile := filepath.Join(c.MkDir(), name)
	c.Assert(os.WriteFile(tmpFile, content, 0644), IsNil)

	checksums := utils.ChecksumInfo{Size: int64(len(content))}
	poolPath, err := s.packagePool.Import(tmpFile, name, &checksums, false, s.cs)
	c.Assert(err, IsNil)

	return poolPath
}

func (s *PublishedRepoSuite) TestPublishAppStreamMultipleComponents(c *C) {
	mainContent := []byte("DEP-11 content for main\n")
	contribContent := []byte("DEP-11 content for contrib\n")

	s.snapshot.AppStreamFiles = map[string]string{
		"main/dep11/Components-amd64.yml.gz": s.importAppStreamFile(c, "Components-main.yml.gz", mainContent),
	}
	s.snapshot2.AppStreamFiles = map[string]string{
		"contrib/dep11/Components-amd64.yml.gz": s.importAppStreamFile(c, "Components-contrib.yml.gz", contribContent),
	}

	err := s.repo3.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, IsNil)

	base := filepath.Join(s.publishedStorage.PublicPath(), "linux/dists/natty")

	published, err := os.ReadFile(filepath.Join(base, "main/dep11/Components-amd64.yml.gz"))
	c.Assert(err, IsNil)
	c.Check(published, DeepEquals, mainContent)

	published, err = os.ReadFile(filepath.Join(base, "contrib/dep11/Components-amd64.yml.gz"))
	c.Assert(err, IsNil)
	c.Check(published, DeepEquals, contribContent)
}

func (s *PublishedRepoSuite) TestPublishAppStreamAcquireByHash(c *C) {
	s.snapshot.AppStreamFiles = map[string]string{
		"main/dep11/Components-amd64.yml.gz": s.importAppStreamFile(c, "Components-amd64.yml.gz", []byte("DEP-11 content\n")),
	}

	s.repo.AcquireByHash = true
	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, IsNil)

	base := filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze")
	c.Check(filepath.Join(base, "main/dep11/by-hash/SHA256"), PathExists)
}

// setupSmallTempFS points TMPDIR at a ~1MB filesystem so that Publish's
// temporary index files run out of space mid-write. Follows the DiskFullSuite
// convention: /smallfs is pre-mounted in CI (see docker-unit-test), a loopback
// mount is created when running as root, otherwise the test is skipped.
func (s *PublishedRepoSuite) setupSmallTempFS(c *C) func() {
	if runtime.GOOS != "linux" {
		c.Skip("disk full tests only run on Linux")
	}

	mountPoint := "/smallfs"
	mounted := false
	if os.Geteuid() == 0 {
		mountPoint = filepath.Join(c.MkDir(), "smallfs")
		c.Assert(os.MkdirAll(mountPoint, 0777), IsNil)
		fsImage := filepath.Join(c.MkDir(), "small.img")
		c.Assert(exec.Command("dd", "if=/dev/zero", "of="+fsImage, "bs=1M", "count=1").Run(), IsNil)
		c.Assert(exec.Command("mkfs.ext4", "-F", fsImage).Run(), IsNil)
		c.Assert(exec.Command("mount", "-o", "loop", fsImage, mountPoint).Run(), IsNil)
		mounted = true
	} else if _, err := os.Stat(mountPoint); err != nil {
		c.Skip("/smallfs is not mounted")
	}

	// remove leftovers from other tests sharing the mount
	entries, err := os.ReadDir(mountPoint)
	c.Assert(err, IsNil)
	for _, entry := range entries {
		if entry.Name() == "lost+found" {
			continue
		}
		c.Assert(os.RemoveAll(filepath.Join(mountPoint, entry.Name())), IsNil)
	}

	oldTMPDIR, hadTMPDIR := os.LookupEnv("TMPDIR")
	c.Assert(os.Setenv("TMPDIR", mountPoint), IsNil)

	return func() {
		if hadTMPDIR {
			_ = os.Setenv("TMPDIR", oldTMPDIR)
		} else {
			_ = os.Unsetenv("TMPDIR")
		}
		if mounted {
			_ = exec.Command("umount", mountPoint).Run()
		}
	}
}

func (s *PublishedRepoSuite) TestPublishSkelFiles(c *C) {
	skelDir := c.MkDir()
	dir := filepath.Join(skelDir, "ppa", "dists", "squeeze", "main")
	c.Assert(os.MkdirAll(filepath.Join(dir, "extra"), 0755), IsNil)
	c.Assert(os.WriteFile(filepath.Join(dir, "top.txt"), []byte("top-level skel file\n"), 0644), IsNil)
	c.Assert(os.WriteFile(filepath.Join(dir, "extra", "metadata.json"), []byte("{\"nested\": true}\n"), 0644), IsNil)

	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, skelDir)
	c.Assert(err, IsNil)

	base := filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/main")

	published, err := os.ReadFile(filepath.Join(base, "top.txt"))
	c.Assert(err, IsNil)
	c.Check(string(published), Equals, "top-level skel file\n")

	published, err = os.ReadFile(filepath.Join(base, "extra", "metadata.json"))
	c.Assert(err, IsNil)
	c.Check(string(published), Equals, "{\"nested\": true}\n")

	// Release file should reference skel files
	rf, err := os.Open(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/Release"))
	c.Assert(err, IsNil)
	defer func() { _ = rf.Close() }()

	cfr := NewControlFileReader(rf, true, false)
	st, err := cfr.ReadStanza()
	c.Assert(err, IsNil)

	c.Check(st["SHA256"], Matches, "(?s).*main/top\\.txt.*")
	c.Check(st["SHA256"], Matches, "(?s).*main/extra/metadata\\.json.*")
}

func (s *PublishedRepoSuite) TestPublishSkelFilesMultipleComponents(c *C) {
	// regression test: skel files used to be emitted once per component,
	// appending each payload to the index again (issue fixed in this change)
	skelDir := c.MkDir()
	mainDir := filepath.Join(skelDir, "linux", "dists", "natty", "main")
	contribDir := filepath.Join(skelDir, "linux", "dists", "natty", "contrib")
	c.Assert(os.MkdirAll(mainDir, 0755), IsNil)
	c.Assert(os.MkdirAll(contribDir, 0755), IsNil)
	c.Assert(os.WriteFile(filepath.Join(mainDir, "main.txt"), []byte("skel for main\n"), 0644), IsNil)
	c.Assert(os.WriteFile(filepath.Join(contribDir, "contrib.txt"), []byte("skel for contrib\n"), 0644), IsNil)

	err := s.repo3.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, skelDir)
	c.Assert(err, IsNil)

	base := filepath.Join(s.publishedStorage.PublicPath(), "linux/dists/natty")

	// each payload must be published exactly once, not duplicated per component
	published, err := os.ReadFile(filepath.Join(base, "main/main.txt"))
	c.Assert(err, IsNil)
	c.Check(string(published), Equals, "skel for main\n")

	published, err = os.ReadFile(filepath.Join(base, "contrib/contrib.txt"))
	c.Assert(err, IsNil)
	c.Check(string(published), Equals, "skel for contrib\n")
}

func (s *PublishedRepoSuite) TestPublishSkelFilesWalkError(c *C) {
	if runtime.GOOS == "windows" {
		c.Skip("a file in the middle of a path is reported as not-exist on Windows")
	}

	// "dists" is a regular file, so walking skelDir/ppa/dists/squeeze/main
	// fails with ENOTDIR, which is not swallowed as a not-exist error
	skelDir := c.MkDir()
	c.Assert(os.MkdirAll(filepath.Join(skelDir, "ppa"), 0755), IsNil)
	c.Assert(os.WriteFile(filepath.Join(skelDir, "ppa", "dists"), []byte("not a directory"), 0644), IsNil)

	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, skelDir)
	c.Assert(err, ErrorMatches, "unable to get skeleton files: .*")
}

func (s *PublishedRepoSuite) TestPublishSkelFilesIndexError(c *C) {
	// each name stays within NAME_MAX, but BufWriter flattens the relative
	// path into a single temporary file name that exceeds it
	skelDir := c.MkDir()
	dir := filepath.Join(skelDir, "ppa", "dists", "squeeze", "main", strings.Repeat("a", 200))
	c.Assert(os.MkdirAll(dir, 0755), IsNil)
	c.Assert(os.WriteFile(filepath.Join(dir, strings.Repeat("b", 200)), []byte("skel content"), 0644), IsNil)

	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, skelDir)
	c.Assert(err, ErrorMatches, "unable to generate skeleton index: .*")
}

func (s *PublishedRepoSuite) TestPublishSkelFilesOpenError(c *C) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		c.Skip("requires POSIX permissions and a non-root user")
	}

	skelDir := c.MkDir()
	dir := filepath.Join(skelDir, "ppa", "dists", "squeeze", "main")
	c.Assert(os.MkdirAll(dir, 0755), IsNil)
	skelFile := filepath.Join(dir, "InRelease")
	c.Assert(os.WriteFile(skelFile, []byte("skel content"), 0644), IsNil)
	c.Assert(os.Chmod(skelFile, 0), IsNil)

	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, skelDir)
	c.Assert(err, ErrorMatches, "unable to read skeleton file: .*")
}

func (s *PublishedRepoSuite) TestPublishSkelFilesWriteError(c *C) {
	cleanup := s.setupSmallTempFS(c)
	defer cleanup()

	skelDir := c.MkDir()
	dir := filepath.Join(skelDir, "ppa", "dists", "squeeze", "main")
	c.Assert(os.MkdirAll(dir, 0755), IsNil)
	c.Assert(os.WriteFile(filepath.Join(dir, "Contents-huge"), bytes.Repeat([]byte{'x'}, 2*1024*1024), 0644), IsNil)

	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, skelDir)
	c.Assert(err, ErrorMatches, "unable to write skeleton file: .*")
}

func (s *PublishedRepoSuite) TestPublishAppStreamIndexError(c *C) {
	// flattened temporary file name for the index exceeds NAME_MAX
	s.snapshot.AppStreamFiles = map[string]string{
		"main/dep11/" + strings.Repeat("a", 200) + "/" + strings.Repeat("b", 200): s.importAppStreamFile(c, "Components-amd64.yml.gz", []byte("DEP-11 content\n")),
	}

	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, ErrorMatches, "unable to generate AppStream index: .*")
}

func (s *PublishedRepoSuite) TestPublishAppStreamWriteError(c *C) {
	cleanup := s.setupSmallTempFS(c)
	defer cleanup()

	s.snapshot.AppStreamFiles = map[string]string{
		"main/dep11/Components-amd64.yml.gz": s.importAppStreamFile(c, "Components-amd64.yml.gz", bytes.Repeat([]byte{'x'}, 2*1024*1024)),
	}

	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, ErrorMatches, "unable to write AppStream file: .*")
}

func (s *PublishedRepoSuite) TestPublishNoSigner(c *C) {
	err := s.repo.Publish(s.packagePool, s.provider, s.factory, nil, nil, false, "")
	c.Assert(err, IsNil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/Release"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/main/binary-i386/Release"), PathExists)
}

func (s *PublishedRepoSuite) TestPublishSourceDateEpoch(c *C) {
	// Test with SOURCE_DATE_EPOCH set
	_ = os.Setenv("SOURCE_DATE_EPOCH", "1234567890")
	defer func() { _ = os.Unsetenv("SOURCE_DATE_EPOCH") }()

	err := s.repo.Publish(s.packagePool, s.provider, s.factory, &NullSigner{}, nil, false, "")
	c.Assert(err, IsNil)

	rf, err := os.Open(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/squeeze/Release"))
	c.Assert(err, IsNil)
	defer func() { _ = rf.Close() }()

	cfr := NewControlFileReader(rf, true, false)
	st, err := cfr.ReadStanza()
	c.Assert(err, IsNil)

	// Expected date for Unix timestamp 1234567890: Fri, 13 Feb 2009 23:31:30 UTC
	c.Check(st["Date"], Equals, "Fri, 13 Feb 2009 23:31:30 UTC")
}

func (s *PublishedRepoSuite) TestPublishSourceDateEpochInvalid(c *C) {
	// Test with invalid SOURCE_DATE_EPOCH (should fallback to current time)
	_ = os.Setenv("SOURCE_DATE_EPOCH", "invalid")
	defer func() { _ = os.Unsetenv("SOURCE_DATE_EPOCH") }()

	err := s.repo2.Publish(s.packagePool, s.provider, s.factory, nil, nil, false, "")
	c.Assert(err, IsNil)

	rf, err := os.Open(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/maverick/Release"))
	c.Assert(err, IsNil)
	defer func() { _ = rf.Close() }()

	cfr := NewControlFileReader(rf, true, false)
	st, err := cfr.ReadStanza()
	c.Assert(err, IsNil)

	// Should have a valid Date field (not empty, not the fixed date from SOURCE_DATE_EPOCH)
	c.Check(st["Date"], Not(Equals), "")
	c.Check(st["Date"], Not(Equals), "Fri, 13 Feb 2009 23:31:30 UTC")
}

func (s *PublishedRepoSuite) TestPublishLocalRepo(c *C) {
	err := s.repo2.Publish(s.packagePool, s.provider, s.factory, nil, nil, false, "")
	c.Assert(err, IsNil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/maverick/Release"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/maverick/main/binary-i386/Release"), PathExists)
}

func (s *PublishedRepoSuite) TestPublishLocalSourceRepo(c *C) {
	err := s.repo4.Publish(s.packagePool, s.provider, s.factory, nil, nil, false, "")
	c.Assert(err, IsNil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/maverick/Release"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/maverick/main/source/Release"), PathExists)
}

func (s *PublishedRepoSuite) TestPublishOtherStorage(c *C) {
	err := s.repo5.Publish(s.packagePool, s.provider, s.factory, nil, nil, false, "")
	c.Assert(err, IsNil)

	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/maverick/Release"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/maverick/Release"), Not(PathExists))
}

func (s *PublishedRepoSuite) TestString(c *C) {
	c.Check(s.repo.String(), Equals,
		"ppa/squeeze [] publishes {main: [snap]: Snapshot from mirror [yandex]: http://mirror.yandex.ru/debian/ squeeze}")
	c.Check(s.repo2.String(), Equals,
		"ppa/maverick [] publishes {main: [local1]: comment1}")
	repo, _ := NewPublishedRepo("", "", "squeeze", []string{"s390"}, []string{"main"}, []interface{}{s.snapshot}, s.factory, false)
	c.Check(repo.String(), Equals,
		"./squeeze [s390] publishes {main: [snap]: Snapshot from mirror [yandex]: http://mirror.yandex.ru/debian/ squeeze}")
	repo, _ = NewPublishedRepo("", "", "squeeze", []string{"i386", "amd64"}, []string{"main"}, []interface{}{s.snapshot}, s.factory, false)
	c.Check(repo.String(), Equals,
		"./squeeze [i386, amd64] publishes {main: [snap]: Snapshot from mirror [yandex]: http://mirror.yandex.ru/debian/ squeeze}")
	repo.Origin = "myorigin"
	c.Check(repo.String(), Equals,
		"./squeeze (origin: myorigin) [i386, amd64] publishes {main: [snap]: Snapshot from mirror [yandex]: http://mirror.yandex.ru/debian/ squeeze}")
	repo.Label = "mylabel"
	c.Check(repo.String(), Equals,
		"./squeeze (origin: myorigin, label: mylabel) [i386, amd64] publishes {main: [snap]: Snapshot from mirror [yandex]: http://mirror.yandex.ru/debian/ squeeze}")
	c.Check(s.repo3.String(), Equals,
		"linux/natty [] publishes {contrib: [snap]: Snapshot from mirror [yandex]: http://mirror.yandex.ru/debian/ squeeze}, {main: [snap]: Snapshot from mirror [yandex]: http://mirror.yandex.ru/debian/ squeeze}")
	c.Check(s.repo5.String(), Equals,
		"files:other:ppa/maverick [source] publishes {main: [local1]: comment1}")
}

func (s *PublishedRepoSuite) TestKey(c *C) {
	c.Check(s.repo.Key(), DeepEquals, []byte("Uppa>>squeeze"))
	c.Check(s.repo5.Key(), DeepEquals, []byte("Ufiles:other:ppa>>maverick"))
}

func (s *PublishedRepoSuite) TestRefKey(c *C) {
	c.Check(s.repo.RefKey(""), DeepEquals, []byte("E"+s.repo.UUID))
	c.Check(s.repo.RefKey("main"), DeepEquals, []byte("E"+s.repo.UUID+"main"))
}

func (s *PublishedRepoSuite) TestEncodeDecode(c *C) {
	encoded := s.repo.Encode()
	repo := &PublishedRepo{}
	err := repo.Decode(encoded)

	s.repo.sourceItems = nil
	c.Assert(err, IsNil)
	c.Assert(repo, DeepEquals, s.repo)

	encoded2 := s.repo2.Encode()
	repo2 := &PublishedRepo{}
	err = repo2.Decode(encoded2)

	s.repo2.sourceItems = nil
	c.Assert(err, IsNil)
	c.Assert(repo2, DeepEquals, s.repo2)
}

func (s *PublishedRepoSuite) TestPublishedRepoRevision(c *C) {
	revision := s.repo2.ObtainRevision()
	c.Assert(revision, NotNil)

	sources := revision.Sources
	c.Assert(sources, NotNil)
	c.Assert(sources, DeepEquals, map[string]string{"main": "local1"})

	sources["test1"] = "snap1"
	sources["test2"] = "snap2"

	c.Assert(revision.Components(), DeepEquals, []string{"main", "test1", "test2"})
	c.Assert(revision.SourceNames(), DeepEquals, []string{"local1", "snap1", "snap2"})

	bytes, err := json.Marshal(revision)
	c.Assert(err, IsNil)

	jsonExpected := `{"Sources":[{"Component":"main","Name":"local1"},{"Component":"test1","Name":"snap1"},{"Component":"test2","Name":"snap2"}]}`
	c.Assert(string(bytes), Equals, jsonExpected)

	c.Assert(s.repo2.DropRevision(), DeepEquals, revision)
	c.Assert(s.repo2.Revision, IsNil)
}

type PublishedRepoCollectionSuite struct {
	PackageListMixinSuite
	db                                database.Storage
	factory                           *CollectionFactory
	snapshotCollection                *SnapshotCollection
	reflistCollection                 *RefListCollection
	collection                        *PublishedRepoCollection
	snap1, snap2                      *Snapshot
	localRepo                         *LocalRepo
	repo1, repo2, repo3, repo4, repo5 *PublishedRepo
}

var _ = Suite(&PublishedRepoCollectionSuite{})

func (s *PublishedRepoCollectionSuite) SetUpTest(c *C) {
	s.SetUpPackages()

	s.db, _ = goleveldb.NewOpenDB(c.MkDir())
	s.factory = NewCollectionFactory(s.db)

	s.snapshotCollection = s.factory.SnapshotCollection()
	s.reflistCollection = s.factory.RefListCollection()

	snap1Refs := NewPackageRefList()
	snap1Refs.Refs = [][]byte{s.p1.Key(""), s.p2.Key("")}
	sort.Sort(snap1Refs)
	s.snap1 = NewSnapshotFromRefList("snap1", []*Snapshot{}, NewSplitRefListFromRefList(snap1Refs), "desc1")

	snap2Refs := NewPackageRefList()
	snap2Refs.Refs = [][]byte{s.p3.Key("")}
	sort.Sort(snap2Refs)
	s.snap2 = NewSnapshotFromRefList("snap2", []*Snapshot{}, NewSplitRefListFromRefList(snap2Refs), "desc2")

	_ = s.snapshotCollection.Add(s.snap1, s.reflistCollection)
	_ = s.snapshotCollection.Add(s.snap2, s.reflistCollection)

	s.localRepo = NewLocalRepo("local1", "comment1")
	_ = s.factory.LocalRepoCollection().Add(s.localRepo, s.reflistCollection)

	s.repo1, _ = NewPublishedRepo("", "ppa", "anaconda", []string{}, []string{"main"}, []interface{}{s.snap1}, s.factory, false)
	s.repo2, _ = NewPublishedRepo("", "", "anaconda", []string{}, []string{"main", "contrib"}, []interface{}{s.snap2, s.snap1}, s.factory, false)
	s.repo3, _ = NewPublishedRepo("", "ppa", "anaconda", []string{}, []string{"main"}, []interface{}{s.snap2}, s.factory, false)
	s.repo4, _ = NewPublishedRepo("", "ppa", "precise", []string{}, []string{"main"}, []interface{}{s.localRepo}, s.factory, false)
	s.repo5, _ = NewPublishedRepo("files:other", "ppa", "precise", []string{}, []string{"main"}, []interface{}{s.localRepo}, s.factory, false)

	s.collection = s.factory.PublishedRepoCollection()
}

func (s *PublishedRepoCollectionSuite) TearDownTest(c *C) {
	_ = s.db.Close()
}

func (s *PublishedRepoCollectionSuite) TestAddByStoragePrefixDistribution(c *C) {
	_, err := s.collection.ByStoragePrefixDistribution("", "ppa", "anaconda")
	c.Assert(err, ErrorMatches, "*.not found")

	c.Assert(s.collection.Add(s.repo1, s.reflistCollection), IsNil)
	c.Assert(s.collection.Add(s.repo1, s.reflistCollection), ErrorMatches, ".*already exists")
	c.Assert(s.collection.CheckDuplicate(s.repo2), IsNil)
	c.Assert(s.collection.Add(s.repo2, s.reflistCollection), IsNil)
	c.Assert(s.collection.Add(s.repo3, s.reflistCollection), ErrorMatches, ".*already exists")
	c.Assert(s.collection.CheckDuplicate(s.repo3), Equals, s.repo1)
	c.Assert(s.collection.Add(s.repo4, s.reflistCollection), IsNil)
	c.Assert(s.collection.Add(s.repo5, s.reflistCollection), IsNil)

	r, err := s.collection.ByStoragePrefixDistribution("", "ppa", "anaconda")
	c.Assert(err, IsNil)

	err = s.collection.LoadComplete(r, s.factory)
	c.Assert(err, IsNil)
	c.Assert(r.String(), Equals, s.repo1.String())

	collection := NewPublishedRepoCollection(s.db)
	r, err = collection.ByStoragePrefixDistribution("", "ppa", "anaconda")
	c.Assert(err, IsNil)

	err = s.collection.LoadComplete(r, s.factory)
	c.Assert(err, IsNil)
	c.Assert(r.String(), Equals, s.repo1.String())

	r, err = s.collection.ByStoragePrefixDistribution("files:other", "ppa", "precise")
	c.Assert(err, IsNil)
	c.Check(r.String(), Equals, s.repo5.String())
}

func (s *PublishedRepoCollectionSuite) TestByUUID(c *C) {
	_, err := s.collection.ByUUID(s.repo1.UUID)
	c.Assert(err, ErrorMatches, "*.not found")

	c.Assert(s.collection.Add(s.repo1, s.reflistCollection), IsNil)

	r, err := s.collection.ByUUID(s.repo1.UUID)
	c.Assert(err, IsNil)

	err = s.collection.LoadComplete(r, s.factory)
	c.Assert(err, IsNil)
	c.Assert(r.String(), Equals, s.repo1.String())
}

func (s *PublishedRepoCollectionSuite) TestUpdateLoadComplete(c *C) {
	c.Assert(s.collection.Update(s.repo1, s.reflistCollection), IsNil)
	c.Assert(s.collection.Update(s.repo4, s.reflistCollection), IsNil)

	collection := NewPublishedRepoCollection(s.db)
	r, err := collection.ByStoragePrefixDistribution("", "ppa", "anaconda")
	c.Assert(err, IsNil)
	c.Assert(r.sourceItems["main"].snapshot, IsNil)
	c.Assert(s.collection.LoadComplete(r, s.factory), IsNil)
	c.Assert(r.Sources["main"], Equals, s.repo1.sourceItems["main"].snapshot.UUID)
	c.Assert(r.RefList("main").Len(), Equals, 2)

	r, err = collection.ByStoragePrefixDistribution("", "ppa", "precise")
	c.Assert(err, IsNil)
	c.Assert(r.sourceItems["main"].localRepo, IsNil)
	c.Assert(s.collection.LoadComplete(r, s.factory), IsNil)
	c.Assert(r.sourceItems["main"].localRepo.UUID, Equals, s.repo4.sourceItems["main"].localRepo.UUID)
	c.Assert(r.sourceItems["main"].packageRefs.Len(), Equals, 0)
	c.Assert(r.RefList("main").Len(), Equals, 0)
}

func (s *PublishedRepoCollectionSuite) TestLoadPre0_6(c *C) {
	type oldPublishedRepo struct {
		UUID          string
		Prefix        string
		Distribution  string
		Origin        string
		Label         string
		Architectures []string
		SourceKind    string
		Component     string
		SourceUUID    string `codec:"SnapshotUUID"`
	}

	old := oldPublishedRepo{
		UUID:          s.repo1.UUID,
		Prefix:        "ppa",
		Distribution:  "anaconda",
		Architectures: []string{"i386"},
		SourceKind:    SourceLocalRepo,
		Component:     "contrib",
		SourceUUID:    s.localRepo.UUID,
	}

	var buf bytes.Buffer

	encoder := codec.NewEncoder(&buf, &codec.MsgpackHandle{})
	_ = encoder.Encode(&old)

	c.Assert(s.db.Put(s.repo1.Key(), buf.Bytes()), IsNil)
	c.Assert(s.db.Put(s.repo1.RefKey(""), NewPackageRefList().Encode()), IsNil)

	collection := NewPublishedRepoCollection(s.db)
	repo, err := collection.ByStoragePrefixDistribution("", "ppa", "anaconda")
	c.Check(err, IsNil)
	c.Check(repo.Component, Equals, "")
	c.Check(repo.SourceUUID, Equals, "")
	c.Check(repo.Sources, DeepEquals, map[string]string{"contrib": s.localRepo.UUID})

	c.Check(collection.LoadComplete(repo, s.factory), IsNil)
	c.Check(repo.sourceItems["contrib"].localRepo.UUID, Equals, s.localRepo.UUID)
	c.Check(repo.RefList("contrib").Len(), Equals, 0)
}

func (s *PublishedRepoCollectionSuite) TestForEachAndLen(c *C) {
	_ = s.collection.Add(s.repo1, s.reflistCollection)

	count := 0
	err := s.collection.ForEach(func(*PublishedRepo) error {
		count++
		return nil
	})
	c.Assert(count, Equals, 1)
	c.Assert(err, IsNil)

	c.Check(s.collection.Len(), Equals, 1)

	e := errors.New("c")

	err = s.collection.ForEach(func(*PublishedRepo) error {
		return e
	})
	c.Assert(err, Equals, e)
}

func (s *PublishedRepoCollectionSuite) TestBySnapshot(c *C) {
	c.Check(s.collection.Add(s.repo1, s.reflistCollection), IsNil)
	c.Check(s.collection.Add(s.repo2, s.reflistCollection), IsNil)

	c.Check(s.collection.BySnapshot(s.snap1), DeepEquals, []*PublishedRepo{s.repo1, s.repo2})
	c.Check(s.collection.BySnapshot(s.snap2), DeepEquals, []*PublishedRepo{s.repo2})
}

func (s *PublishedRepoCollectionSuite) TestByLocalRepo(c *C) {
	c.Check(s.collection.Add(s.repo1, s.reflistCollection), IsNil)
	c.Check(s.collection.Add(s.repo4, s.reflistCollection), IsNil)
	c.Check(s.collection.Add(s.repo5, s.reflistCollection), IsNil)

	c.Check(s.collection.ByLocalRepo(s.localRepo), DeepEquals, []*PublishedRepo{s.repo4, s.repo5})
}

func (s *PublishedRepoCollectionSuite) TestListReferencedFiles(c *C) {
	c.Check(s.factory.PackageCollection().Update(s.p1), IsNil)
	c.Check(s.factory.PackageCollection().Update(s.p2), IsNil)
	c.Check(s.factory.PackageCollection().Update(s.p3), IsNil)

	c.Check(s.collection.Add(s.repo1, s.reflistCollection), IsNil)
	c.Check(s.collection.Add(s.repo2, s.reflistCollection), IsNil)
	c.Check(s.collection.Add(s.repo4, s.reflistCollection), IsNil)
	c.Check(s.collection.Add(s.repo5, s.reflistCollection), IsNil)

	files, err := s.collection.listReferencedFilesByComponent(".", []string{"main", "contrib"}, s.factory, nil)
	c.Assert(err, IsNil)
	for _, v := range files {
		sort.Strings(v)
	}
	c.Check(files, DeepEquals, map[string][]string{
		"contrib": {
			"a/alien-arena/alien-arena-common_7.40-2_i386.deb",
			"a/alien-arena/mars-invaders_7.40-2_i386.deb",
		},
		"main": {"a/alien-arena/lonely-strangers_7.40-2_i386.deb"},
	})

	snap3 := NewSnapshotFromRefList("snap3", []*Snapshot{}, s.snap2.RefList(), "desc3")
	_ = s.snapshotCollection.Add(snap3, s.reflistCollection)

	// When a second publish point references the same package (snap3 is a clone of snap2,
	// both containing p3/lonely-strangers), listReferencedFilesByComponent deduplicates by
	// package ref so the file appears only once.  StrSlicesSubstract handles a single entry
	// correctly, so no duplicate is needed for cleanup safety.
	repo3, err := NewPublishedRepo("", "", "anaconda-2", []string{}, []string{"main"}, []interface{}{snap3}, s.factory, false)
	c.Check(err, IsNil)
	c.Check(s.collection.Add(repo3, s.reflistCollection), IsNil)

	files, err = s.collection.listReferencedFilesByComponent(".", []string{"main", "contrib"}, s.factory, nil)
	c.Assert(err, IsNil)
	for _, v := range files {
		sort.Strings(v)
	}
	c.Check(files, DeepEquals, map[string][]string{
		"contrib": {
			"a/alien-arena/alien-arena-common_7.40-2_i386.deb",
			"a/alien-arena/mars-invaders_7.40-2_i386.deb",
		},
		"main": {
			"a/alien-arena/lonely-strangers_7.40-2_i386.deb",
		},
	})
}

type PublishedRepoRemoveSuite struct {
	PackageListMixinSuite
	db                                  database.Storage
	factory                             *CollectionFactory
	snapshotCollection                  *SnapshotCollection
	reflistCollection                   *RefListCollection
	collection                          *PublishedRepoCollection
	root, root2                         string
	provider                            *FakeStorageProvider
	publishedStorage, publishedStorage2 *files.PublishedStorage
	snap1                               *Snapshot
	repo1, repo2, repo3, repo4, repo5   *PublishedRepo
}

var _ = Suite(&PublishedRepoRemoveSuite{})

func (s *PublishedRepoRemoveSuite) SetUpTest(c *C) {
	s.db, _ = goleveldb.NewOpenDB(c.MkDir())
	s.factory = NewCollectionFactory(s.db)

	s.snapshotCollection = s.factory.SnapshotCollection()
	s.reflistCollection = s.factory.RefListCollection()

	s.snap1 = NewSnapshotFromPackageList("snap1", []*Snapshot{}, NewPackageList(), "desc1")

	_ = s.snapshotCollection.Add(s.snap1, s.reflistCollection)

	s.repo1, _ = NewPublishedRepo("", "ppa", "anaconda", []string{}, []string{"main"}, []interface{}{s.snap1}, s.factory, false)
	s.repo2, _ = NewPublishedRepo("", "", "anaconda", []string{}, []string{"main"}, []interface{}{s.snap1}, s.factory, false)
	s.repo3, _ = NewPublishedRepo("", "ppa", "meduza", []string{}, []string{"main"}, []interface{}{s.snap1}, s.factory, false)
	s.repo4, _ = NewPublishedRepo("", "ppa", "osminog", []string{}, []string{"contrib"}, []interface{}{s.snap1}, s.factory, false)
	s.repo5, _ = NewPublishedRepo("files:other", "ppa", "osminog", []string{}, []string{"contrib"}, []interface{}{s.snap1}, s.factory, false)

	s.collection = s.factory.PublishedRepoCollection()
	_ = s.collection.Add(s.repo1, s.reflistCollection)
	_ = s.collection.Add(s.repo2, s.reflistCollection)
	_ = s.collection.Add(s.repo3, s.reflistCollection)
	_ = s.collection.Add(s.repo4, s.reflistCollection)
	_ = s.collection.Add(s.repo5, s.reflistCollection)

	s.root = c.MkDir()
	s.publishedStorage = files.NewPublishedStorage(s.root, "", "")
	_ = s.publishedStorage.MkDir("ppa/dists/anaconda")
	_ = s.publishedStorage.MkDir("ppa/dists/meduza")
	_ = s.publishedStorage.MkDir("ppa/dists/osminog")
	_ = s.publishedStorage.MkDir("ppa/pool/main")
	_ = s.publishedStorage.MkDir("ppa/pool/contrib")
	_ = s.publishedStorage.MkDir("dists/anaconda")
	_ = s.publishedStorage.MkDir("pool/main")

	s.root2 = c.MkDir()
	s.publishedStorage2 = files.NewPublishedStorage(s.root2, "", "")
	_ = s.publishedStorage2.MkDir("ppa/dists/osminog")
	_ = s.publishedStorage2.MkDir("ppa/pool/contrib")

	s.provider = &FakeStorageProvider{map[string]aptly.PublishedStorage{
		"":            s.publishedStorage,
		"files:other": s.publishedStorage2}}
}

func (s *PublishedRepoRemoveSuite) TearDownTest(c *C) {
	_ = s.db.Close()
}

func (s *PublishedRepoRemoveSuite) TestRemoveFilesOnlyDist(c *C) {
	_ = s.repo1.RemoveFiles(s.provider, false, []string{}, nil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)
}

func (s *PublishedRepoRemoveSuite) TestRemoveFilesWithPool(c *C) {
	_ = s.repo1.RemoveFiles(s.provider, false, []string{"main"}, nil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)
}

func (s *PublishedRepoRemoveSuite) TestRemoveFilesWithTwoPools(c *C) {
	_ = s.repo1.RemoveFiles(s.provider, false, []string{"main", "contrib"}, nil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)
}

func (s *PublishedRepoRemoveSuite) TestRemoveFilesWithPrefix(c *C) {
	_ = s.repo1.RemoveFiles(s.provider, true, []string{"main"}, nil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)
}

func (s *PublishedRepoRemoveSuite) TestRemoveFilesWithPrefixRoot(c *C) {
	_ = s.repo2.RemoveFiles(s.provider, true, []string{"main"}, nil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/anaconda"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/main"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)
}

func (s *PublishedRepoRemoveSuite) TestCleanupPrefixComponentFilesRemovalRouting(c *C) {
	orphan := filepath.Join("ppa", "pool", "main", "orphan.deb")
	orphanPath := filepath.Join(s.publishedStorage.PublicPath(), orphan)
	c.Assert(os.WriteFile(orphanPath, []byte("orphan"), 0644), IsNil)

	err := s.collection.CleanupPrefixComponentFiles(s.provider, s.repo1, []string{"main"}, s.factory, nil)
	c.Check(err, IsNil)
	c.Check(orphanPath, Not(PathExists))

	c.Assert(os.WriteFile(orphanPath, []byte("orphan"), 0644), IsNil)
	bulkStorage := &recordingBulkPublishedStorage{PublishedStorage: s.publishedStorage}
	s.provider.storages[""] = bulkStorage

	err = s.collection.CleanupPrefixComponentFiles(s.provider, s.repo1, []string{"main"}, s.factory, nil)
	c.Check(err, IsNil)
	c.Check(bulkStorage.removed, DeepEquals, []string{orphan})

	bulkStorage.err = errors.New("bulk removal failed")
	err = s.collection.CleanupPrefixComponentFiles(s.provider, s.repo1, []string{"main"}, s.factory, nil)
	c.Check(err, ErrorMatches, "bulk removal failed")

	s.provider.storages[""] = &failingRemovePublishedStorage{
		PublishedStorage: s.publishedStorage,
		err:              errors.New("single removal failed"),
	}
	err = s.collection.CleanupPrefixComponentFiles(s.provider, s.repo1, []string{"main"}, s.factory, nil)
	c.Check(err, ErrorMatches, "single removal failed")
}

// publishNested publishes given components, puts a package file in each of the component pools and index
// file in each of the component dists directories
func (s *PublishedRepoRemoveSuite) publishNested(c *C, distribution string, multiDist bool, components ...string) *PublishedRepo {
	sources := make([]interface{}, len(components))
	for i := range sources {
		sources[i] = s.snap1
	}

	repo, err := NewPublishedRepo("", "nested", distribution, []string{}, components, sources, s.factory, multiDist)
	c.Assert(err, IsNil)
	c.Assert(s.collection.Add(repo, s.reflistCollection), IsNil)

	pool := "nested/pool"
	if multiDist {
		pool = filepath.Join(pool, distribution)
	}

	for _, component := range components {
		s.putFile(c, filepath.Join("nested/dists", distribution, component, "Packages"))
		s.putFile(c, filepath.Join(pool, component, "a/app/app.deb"))
	}

	return repo
}

func (s *PublishedRepoRemoveSuite) putFile(c *C, path string) {
	c.Assert(s.publishedStorage.MkDir(filepath.Dir(path)), IsNil)
	c.Assert(os.WriteFile(filepath.Join(s.root, path), []byte("contents"), 0644), IsNil)
}

func (s *PublishedRepoRemoveSuite) checkFiles(c *C, prefix string, expected ...string) {
	existing, err := s.publishedStorage.Filelist(prefix)
	c.Assert(err, IsNil)
	c.Check(existing, DeepEquals, append([]string{}, expected...))
}

func (s *PublishedRepoRemoveSuite) TestCleanupKeepsNestedComponent(c *C) {
	for _, multiDist := range []bool{false, true} {
		distribution, pool := "flat", "nested/pool"
		if multiDist {
			distribution, pool = "multi", "nested/pool/multi"
		}

		repo := s.publishNested(c, distribution, multiDist, "main", "main/debug", "main-extra")

		// packages are not referenced, so cleanup of the component removes them, but only its own ones
		err := s.collection.CleanupPrefixComponentFiles(s.provider, repo, []string{"main"}, s.factory, nil)
		c.Assert(err, IsNil)
		s.checkFiles(c, pool, "main-extra/a/app/app.deb", "main/debug/a/app/app.deb")

		s.putFile(c, filepath.Join(pool, "main/a/app/app.deb"))
		err = s.collection.CleanupPrefixComponentFiles(s.provider, repo, []string{"main/debug"}, s.factory, nil)
		c.Assert(err, IsNil)
		s.checkFiles(c, pool, "main-extra/a/app/app.deb", "main/a/app/app.deb")

		c.Assert(s.publishedStorage.RemoveDirs("nested", nil), IsNil)
	}
}

func (s *PublishedRepoRemoveSuite) TestCleanupKeepsNestedComponentOfOtherRepo(c *C) {
	repo := s.publishNested(c, "one", false, "main")
	s.publishNested(c, "two", false, "main/debug")

	err := s.collection.CleanupPrefixComponentFiles(s.provider, repo, []string{"main"}, s.factory, nil)
	c.Assert(err, IsNil)
	s.checkFiles(c, "nested/pool", "main/debug/a/app/app.deb")
}

func (s *PublishedRepoRemoveSuite) TestCleanupRemovedComponentKeepsNested(c *C) {
	for _, multiDist := range []bool{false, true} {
		distribution, pool := "flat", "nested/pool"
		if multiDist {
			distribution, pool = "multi", "nested/pool/multi"
		}

		repo := s.publishNested(c, distribution, multiDist, "main/debug")
		s.putFile(c, filepath.Join("nested/dists", distribution, "main/Packages"))
		s.putFile(c, filepath.Join(pool, "main/a/app/app.deb"))

		err := s.collection.CleanupPrefixComponentFiles(s.provider, repo, []string{"main"}, s.factory, nil)
		c.Assert(err, IsNil)
		s.checkFiles(c, filepath.Join("nested/dists", distribution), "main/debug/Packages")
		s.checkFiles(c, pool, "main/debug/a/app/app.deb")

		c.Assert(s.publishedStorage.RemoveDirs("nested", nil), IsNil)
	}
}

func (s *PublishedRepoRemoveSuite) TestCleanupRemovedNestedComponent(c *C) {
	repo := s.publishNested(c, "one", false, "main")
	s.putFile(c, "nested/dists/one/main/debug/Packages")
	s.putFile(c, "nested/pool/main/debug/a/app/app.deb")

	err := s.collection.CleanupPrefixComponentFiles(s.provider, repo, []string{"main/debug"}, s.factory, nil)
	c.Assert(err, IsNil)
	s.checkFiles(c, "nested/dists/one", "main/Packages")
	s.checkFiles(c, "nested/pool", "main/a/app/app.deb")
}

func (s *PublishedRepoRemoveSuite) TestRemoveRepoKeepsNestedComponentOfOtherRepo(c *C) {
	s.publishNested(c, "one", false, "main", "main/debug", "main/other")
	s.publishNested(c, "two", false, "main/debug/extra")
	s.publishNested(c, "three", false, "main/debug/more")

	err := s.collection.Remove(s.provider, "", "nested", "one", s.factory, nil, false, false)
	c.Assert(err, IsNil)
	s.checkFiles(c, "nested/dists", "three/main/debug/more/Packages", "two/main/debug/extra/Packages")
	s.checkFiles(c, "nested/pool", "main/debug/extra/a/app/app.deb", "main/debug/more/a/app/app.deb")
}

func (s *PublishedRepoRemoveSuite) TestRemoveRepo1and2(c *C) {
	err := s.collection.Remove(s.provider, "", "ppa", "anaconda", s.factory, nil, false, false)
	c.Check(err, IsNil)

	_, err = s.collection.ByStoragePrefixDistribution("", "ppa", "anaconda")
	c.Check(err, ErrorMatches, ".*not found")

	collection := NewPublishedRepoCollection(s.db)
	_, err = collection.ByStoragePrefixDistribution("", "ppa", "anaconda")
	c.Check(err, ErrorMatches, ".*not found")

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)

	err = s.collection.Remove(s.provider, "", "ppa", "anaconda", s.factory, nil, false, false)
	c.Check(err, ErrorMatches, ".*not found")

	err = s.collection.Remove(s.provider, "", "ppa", "meduza", s.factory, nil, false, false)
	c.Check(err, IsNil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)
}

func (s *PublishedRepoRemoveSuite) TestRemoveCommitsAsyncRemoveBatch(c *C) {
	storage := &fakeAsyncPublishedStorage{}
	s.provider.storages[""] = storage

	err := s.collection.Remove(s.provider, "", "ppa", "anaconda", s.factory, nil, false, true)
	c.Check(err, IsNil)
	c.Check(storage.beginCalls, Equals, 1)
	c.Check(storage.removeDirsCalls, Equals, 1)
	c.Check(storage.commitCalls, Equals, 1)
	c.Check(storage.rollbackCalls, Equals, 0)
}

func (s *PublishedRepoRemoveSuite) TestRemoveRollsBackAsyncRemoveBatchOnRemoveError(c *C) {
	storage := &fakeAsyncPublishedStorage{removeErr: errors.New("remove failed")}
	s.provider.storages[""] = storage

	err := s.collection.Remove(s.provider, "", "ppa", "anaconda", s.factory, nil, false, true)
	c.Check(err, ErrorMatches, "published files removal failed, use -force-drop to override: remove failed")
	c.Check(storage.beginCalls, Equals, 1)
	c.Check(storage.removeDirsCalls, Equals, 1)
	c.Check(storage.commitCalls, Equals, 0)
	c.Check(storage.rollbackCalls, Equals, 1)
}

func (s *PublishedRepoRemoveSuite) TestRemoveReturnsAsyncCommitError(c *C) {
	storage := &fakeAsyncPublishedStorage{commitErr: errors.New("commit failed")}
	s.provider.storages[""] = storage

	err := s.collection.Remove(s.provider, "", "ppa", "anaconda", s.factory, nil, false, true)
	c.Check(err, ErrorMatches, "commit failed")
	c.Check(storage.beginCalls, Equals, 1)
	c.Check(storage.removeDirsCalls, Equals, 1)
	c.Check(storage.commitCalls, Equals, 1)
	c.Check(storage.rollbackCalls, Equals, 0)
}

func (s *PublishedRepoRemoveSuite) TestRemoveRepo1and2SkipCleanup(c *C) {
	err := s.collection.Remove(s.provider, "", "ppa", "anaconda", s.factory, nil, false, true)
	c.Check(err, IsNil)

	_, err = s.collection.ByStoragePrefixDistribution("", "ppa", "anaconda")
	c.Check(err, ErrorMatches, ".*not found")

	collection := NewPublishedRepoCollection(s.db)
	_, err = collection.ByStoragePrefixDistribution("", "ppa", "anaconda")
	c.Check(err, ErrorMatches, ".*not found")

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)

	err = s.collection.Remove(s.provider, "", "ppa", "anaconda", s.factory, nil, false, true)
	c.Check(err, ErrorMatches, ".*not found")

	err = s.collection.Remove(s.provider, "", "ppa", "meduza", s.factory, nil, false, true)
	c.Check(err, IsNil)

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)
}

func (s *PublishedRepoRemoveSuite) TestRemoveRepo3(c *C) {
	err := s.collection.Remove(s.provider, "", ".", "anaconda", s.factory, nil, false, false)
	c.Check(err, IsNil)

	_, err = s.collection.ByStoragePrefixDistribution("", ".", "anaconda")
	c.Check(err, ErrorMatches, ".*not found")

	collection := NewPublishedRepoCollection(s.db)
	_, err = collection.ByStoragePrefixDistribution("", ".", "anaconda")
	c.Check(err, ErrorMatches, ".*not found")

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), PathExists)
}

func (s *PublishedRepoRemoveSuite) TestRemoveRepo5(c *C) {
	err := s.collection.Remove(s.provider, "files:other", "ppa", "osminog", s.factory, nil, false, false)
	c.Check(err, IsNil)

	_, err = s.collection.ByStoragePrefixDistribution("files:other", "ppa", "osminog")
	c.Check(err, ErrorMatches, ".*not found")

	collection := NewPublishedRepoCollection(s.db)
	_, err = collection.ByStoragePrefixDistribution("files:other", "ppa", "osminog")
	c.Check(err, ErrorMatches, ".*not found")

	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/anaconda"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/meduza"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/dists/osminog"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/main"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "ppa/pool/contrib"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "dists/"), PathExists)
	c.Check(filepath.Join(s.publishedStorage.PublicPath(), "pool/"), PathExists)
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/dists/osminog"), Not(PathExists))
	c.Check(filepath.Join(s.publishedStorage2.PublicPath(), "ppa/pool/contrib"), Not(PathExists))
}
