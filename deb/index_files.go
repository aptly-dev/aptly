package deb

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/aptly-dev/aptly/aptly"
	"github.com/aptly-dev/aptly/pgp"
	"github.com/aptly-dev/aptly/utils"
)

type indexFiles struct {
	publishedStorage aptly.PublishedStorage
	basePath         string
	renameMap        map[string]string
	generatedFiles   map[string]utils.ChecksumInfo
	tempDir          string
	suffix           string
	indexes          map[string]*indexFile
	acquireByHash    bool
	byHashAlgorithms []string
	skipBz2          bool
	mu               sync.Mutex
}

type indexFile struct {
	parent        *indexFiles
	discardable   bool
	compressable  bool
	onlyGzip      bool
	clearSign     bool
	detachedSign  bool
	acquireByHash bool
	relativePath  string
	tempFilename  string
	tempFile      *os.File
	w             *bufio.Writer
}

func (file *indexFile) BufWriter() (*bufio.Writer, error) {
	if file.w == nil {
		var err error
		file.tempFilename = filepath.Join(file.parent.tempDir, strings.Replace(file.relativePath, "/", "_", -1))
		file.tempFile, err = os.Create(file.tempFilename)
		if err != nil {
			return nil, fmt.Errorf("unable to create temporary index file: %s", err)
		}

		file.w = bufio.NewWriter(file.tempFile)
	}

	return file.w, nil
}

// Finalize compresses, checksums and signs the index file, then uploads the results in parallel.
func (file *indexFile) Finalize(signer pgp.Signer) error {
	pool := newWorkerPool(publishConcurrency(file.parent.publishedStorage))
	pool.Go(func() error { return file.finalize(signer, pool) })
	return pool.Wait()
}

// finalize prepares the file, then queues its uploads on the pool it runs in.
func (file *indexFile) finalize(signer pgp.Signer, pool *workerPool) error {
	uploads, err := file.prepare(signer)
	if err != nil {
		return err
	}
	for _, upload := range uploads {
		pool.Go(upload)
	}
	return nil
}

// prepare does everything in Finalize but the uploads, which it returns. They are independent of each other.
func (file *indexFile) prepare(signer pgp.Signer) (uploads []func() error, err error) {
	if file.w == nil {
		if file.discardable {
			return nil, nil
		}
		_, _ = file.BufWriter()
	}

	err = file.w.Flush()
	if err != nil {
		_ = file.tempFile.Close()
		return nil, fmt.Errorf("unable to write to index file: %s", err)
	}

	if file.compressable {
		err = utils.CompressFile(file.tempFile, file.onlyGzip || file.parent.skipBz2)
		if err != nil {
			_ = file.tempFile.Close()
			return nil, fmt.Errorf("unable to compress index file: %s", err)
		}
	}

	_ = file.tempFile.Close()

	exts := []string{""}
	cksumExts := exts
	if file.compressable {
		if file.onlyGzip {
			exts = []string{".gz"}
			cksumExts = []string{"", ".gz"}
		} else {
			exts = append(exts, ".gz")
			if !file.parent.skipBz2 {
				exts = append(exts, ".bz2")
			}
			cksumExts = exts
		}
	}

	for _, ext := range cksumExts {
		var checksumInfo utils.ChecksumInfo

		checksumInfo, err = utils.ChecksumsForFile(file.tempFilename+ext, nil)
		if err != nil {
			return nil, fmt.Errorf("unable to collect checksums: %s", err)
		}
		file.parent.recordGeneratedFile(file.relativePath+ext, checksumInfo)
	}

	filedir := filepath.Dir(filepath.Join(file.parent.basePath, file.relativePath))

	err = file.parent.publishedStorage.MkDir(filedir)
	if err != nil {
		return nil, fmt.Errorf("unable to create dir: %s", err)
	}

	if file.acquireByHash {
		algorithms, algErr := file.parent.hashAlgorithms()
		if algErr != nil {
			return nil, algErr
		}
		for _, hash := range algorithms {
			err = file.parent.publishedStorage.MkDir(filepath.Join(filedir, "by-hash", hash))
			if err != nil {
				return nil, fmt.Errorf("unable to create dir: %s", err)
			}
		}
	}

	for _, ext := range exts {
		if file.parent.suffix != "" {
			file.parent.recordRename(
				filepath.Join(file.parent.basePath, file.relativePath+file.parent.suffix+ext),
				filepath.Join(file.parent.basePath, file.relativePath+ext),
			)
		}

		uploads = append(uploads, func() error { return file.upload(ext) })
	}

	if signer != nil {
		gpgExt := ".gpg"
		if file.detachedSign {
			err = signer.DetachedSign(file.tempFilename, file.tempFilename+gpgExt)
			if err != nil {
				return nil, fmt.Errorf("unable to detached sign file: %s", err)
			}

			if file.parent.suffix != "" {
				file.parent.recordRename(
					filepath.Join(file.parent.basePath, file.relativePath+file.parent.suffix+gpgExt),
					filepath.Join(file.parent.basePath, file.relativePath+gpgExt),
				)
			}

			uploads = append(uploads, func() error {
				return file.putFile(file.relativePath+file.parent.suffix+gpgExt, file.tempFilename+gpgExt)
			})
		}

		if file.clearSign {
			signedFilename := filepath.Join(filepath.Dir(file.tempFilename), "In"+filepath.Base(file.tempFilename))
			err = signer.ClearSign(file.tempFilename, signedFilename)
			if err != nil {
				return nil, fmt.Errorf("unable to clearsign file: %s", err)
			}

			if file.parent.suffix != "" {
				file.parent.recordRename(
					filepath.Join(file.parent.basePath, "In"+file.relativePath+file.parent.suffix),
					filepath.Join(file.parent.basePath, "In"+file.relativePath),
				)
			}

			uploads = append(uploads, func() error {
				return file.putFile("In"+file.relativePath+file.parent.suffix, signedFilename)
			})
		}
	}

	return uploads, nil
}

func (file *indexFile) putFile(relativePath, sourceFilename string) error {
	err := file.parent.publishedStorage.PutFile(filepath.Join(file.parent.basePath, relativePath), sourceFilename)
	if err != nil {
		return fmt.Errorf("unable to publish file: %s", err)
	}
	return nil
}

// upload publishes one variant of the index file, followed by its Acquire-By-Hash entries.
func (file *indexFile) upload(ext string) error {
	err := file.putFile(file.relativePath+file.parent.suffix+ext, file.tempFilename+ext)
	if err != nil || !file.acquireByHash {
		return err
	}

	sums := file.parent.generatedFile(file.relativePath + ext)
	all := map[string]string{"SHA512": sums.SHA512, "SHA256": sums.SHA256, "SHA1": sums.SHA1, "MD5Sum": sums.MD5}
	algorithms, err := file.parent.hashAlgorithms()
	if err != nil {
		return err
	}
	for _, hash := range algorithms {
		err = packageIndexByHash(file, ext, hash, all[hash])
		if err != nil {
			return fmt.Errorf("unable to build hash file: %s", err)
		}
	}
	return nil
}

// workerPool runs jobs, at most limit at a time. All of them run even if one fails; Wait returns the first error.
// A running job may queue more jobs. The newest job runs first, so uploads go ahead of files still to be compressed.
type workerPool struct {
	limit    int
	wg       sync.WaitGroup
	mu       sync.Mutex
	workers  int
	jobs     []func() error
	firstErr error
}

func newWorkerPool(limit int) *workerPool {
	return &workerPool{limit: limit}
}

func (pool *workerPool) Go(job func() error) {
	pool.mu.Lock()
	defer pool.mu.Unlock()

	pool.jobs = append(pool.jobs, job)
	if pool.workers < pool.limit {
		pool.workers++
		pool.wg.Add(1)
		go pool.work()
	}
}

func (pool *workerPool) work() {
	defer pool.wg.Done()

	pool.mu.Lock()
	defer pool.mu.Unlock()

	for len(pool.jobs) > 0 {
		last := len(pool.jobs) - 1
		job := pool.jobs[last]
		pool.jobs = pool.jobs[:last]

		pool.mu.Unlock()
		err := job()
		pool.mu.Lock()

		if err != nil && pool.firstErr == nil {
			pool.firstErr = err
		}
	}
	pool.workers--
}

func (pool *workerPool) Wait() error {
	pool.wg.Wait()
	return pool.firstErr
}

// knownHashAlgorithms are the algorithms aptly can write Acquire-By-Hash
// entries for, in the order the entries are written.
var knownHashAlgorithms = []string{"MD5Sum", "SHA1", "SHA256", "SHA512"}

// hashAlgorithms is the set of Acquire-By-Hash algorithms to write entries for.
// Empty means all of them, which is what aptly did before the set was
// configurable, so an existing config behaves exactly as before.
//
// The order is knownHashAlgorithms' rather than the config's, so that the
// directories created in one loop and the entries written in another always
// agree whatever order the user listed.
//
// An unrecognised name is an error rather than something to skip. Skipping it
// would turn a typo into "no by-hash entries for that algorithm", which looks
// identical to having configured it away.
func (files *indexFiles) hashAlgorithms() ([]string, error) {
	if len(files.byHashAlgorithms) == 0 {
		return knownHashAlgorithms, nil
	}

	wanted := make(map[string]bool, len(files.byHashAlgorithms))
	for _, want := range files.byHashAlgorithms {
		known := false
		for _, k := range knownHashAlgorithms {
			if k == want {
				known = true
				break
			}
		}
		if !known {
			return nil, fmt.Errorf("unknown Acquire-By-Hash algorithm %q, expected one of %v",
				want, knownHashAlgorithms)
		}
		wanted[want] = true
	}

	ordered := make([]string, 0, len(wanted))
	for _, known := range knownHashAlgorithms {
		if wanted[known] {
			ordered = append(ordered, known)
		}
	}
	return ordered, nil
}

func packageIndexByHash(file *indexFile, ext string, hash string, sum string) error {
	src := filepath.Join(file.parent.basePath, file.relativePath)
	indexfile := path.Base(src + ext)
	src = src + file.parent.suffix + ext
	filedir := filepath.Dir(filepath.Join(file.parent.basePath, file.relativePath))
	dst := filepath.Join(filedir, "by-hash", hash)
	sumfilePath := filepath.Join(dst, sum)

	// link already exists? do nothing
	exists, err := file.parent.publishedStorage.FileExists(sumfilePath)
	if err != nil {
		return fmt.Errorf("Acquire-By-Hash: error checking exists of file %s: %s", sumfilePath, err)
	}
	if exists {
		return nil
	}

	// create the link
	err = file.parent.publishedStorage.HardLink(src, sumfilePath)
	if err != nil {
		if os.IsExist(err) {
			if exists, existsErr := file.parent.publishedStorage.FileExists(sumfilePath); existsErr != nil {
				return fmt.Errorf("Acquire-By-Hash: error checking exists of file %s: %s", sumfilePath, existsErr)
			} else if exists {
				err = nil
			}
		}
	}
	if err != nil {
		return fmt.Errorf("Acquire-By-Hash: error creating hardlink %s: %s", sumfilePath, err)
	}

	// if a previous index file already exists exists, backup symlink
	indexPath := filepath.Join(dst, indexfile)
	oldIndexPath := filepath.Join(dst, indexfile+".old")
	if exists, _ = file.parent.publishedStorage.FileExists(indexPath); exists {
		// if exists, remove old symlink
		if exists, _ = file.parent.publishedStorage.FileExists(oldIndexPath); exists {
			var linkTarget string
			linkTarget, err = file.parent.publishedStorage.ReadLink(oldIndexPath)
			if err == nil {
				// If we managed to resolve the link target: delete it. This is the
				// oldest physical index file we no longer need. Once we drop our
				// old symlink we'll essentially forget about it existing at all.
				_ = file.parent.publishedStorage.Remove(linkTarget)
			}
			_ = file.parent.publishedStorage.Remove(oldIndexPath)
		}
		_ = file.parent.publishedStorage.RenameFile(indexPath, oldIndexPath)
	}

	// create symlink
	indexPath = filepath.Join(dst, indexfile)
	err = file.parent.publishedStorage.SymLink(filepath.Join(dst, sum), indexPath)
	if err != nil {
		if os.IsExist(err) {
			if target, readErr := file.parent.publishedStorage.ReadLink(indexPath); readErr != nil {
				return fmt.Errorf("Acquire-By-Hash: error reading symlink %s: %s", indexPath, readErr)
			} else if target == filepath.Join(dst, sum) {
				return nil
			}
		}
		return fmt.Errorf("Acquire-By-Hash: error creating symlink %s: %s", indexPath, err)
	}
	return nil
}

func newIndexFiles(publishedStorage aptly.PublishedStorage, basePath, tempDir, suffix string, acquireByHash bool, byHashAlgorithms []string, skipBz2 bool) *indexFiles {
	return &indexFiles{
		publishedStorage: publishedStorage,
		basePath:         basePath,
		renameMap:        make(map[string]string),
		generatedFiles:   make(map[string]utils.ChecksumInfo),
		tempDir:          tempDir,
		suffix:           suffix,
		indexes:          make(map[string]*indexFile),
		acquireByHash:    acquireByHash,
		byHashAlgorithms: byHashAlgorithms,
		skipBz2:          skipBz2,
	}
}

func (files *indexFiles) recordGeneratedFile(relativePath string, checksumInfo utils.ChecksumInfo) {
	files.mu.Lock()
	defer files.mu.Unlock()

	files.generatedFiles[relativePath] = checksumInfo
}

func (files *indexFiles) generatedFile(relativePath string) utils.ChecksumInfo {
	files.mu.Lock()
	defer files.mu.Unlock()

	return files.generatedFiles[relativePath]
}

func (files *indexFiles) recordRename(oldName, newName string) {
	files.mu.Lock()
	defer files.mu.Unlock()

	files.renameMap[oldName] = newName
}

func (files *indexFiles) PackageIndex(component, arch string, udeb bool, installer bool, distribution string) *indexFile {
	files.mu.Lock()
	defer files.mu.Unlock()

	if arch == ArchitectureSource {
		udeb = false
	}
	key := fmt.Sprintf("pi-%s-%s-%v-%v", component, arch, udeb, installer)
	file, ok := files.indexes[key]
	if !ok {
		var relativePath string

		if arch == ArchitectureSource {
			relativePath = filepath.Join(component, "source", "Sources")
		} else {
			if udeb {
				relativePath = filepath.Join(component, "debian-installer", fmt.Sprintf("binary-%s", arch), "Packages")
			} else if installer {
				if distribution == aptly.DistributionFocal {
					relativePath = filepath.Join(component, fmt.Sprintf("installer-%s", arch), "current", "legacy-images", "SHA256SUMS")
				} else {
					relativePath = filepath.Join(component, fmt.Sprintf("installer-%s", arch), "current", "images", "SHA256SUMS")
				}
			} else {
				relativePath = filepath.Join(component, fmt.Sprintf("binary-%s", arch), "Packages")
			}
		}

		file = &indexFile{
			parent:        files,
			discardable:   false,
			compressable:  !installer,
			detachedSign:  installer,
			clearSign:     false,
			acquireByHash: files.acquireByHash,
			relativePath:  relativePath,
		}

		files.indexes[key] = file
	}

	return file
}

func (files *indexFiles) ReleaseIndex(component, arch string, udeb bool) *indexFile {
	files.mu.Lock()
	defer files.mu.Unlock()

	if arch == ArchitectureSource {
		udeb = false
	}
	key := fmt.Sprintf("ri-%s-%s-%v", component, arch, udeb)
	file, ok := files.indexes[key]
	if !ok {
		var relativePath string

		if arch == ArchitectureSource {
			relativePath = filepath.Join(component, "source", "Release")
		} else {
			if udeb {
				relativePath = filepath.Join(component, "debian-installer", fmt.Sprintf("binary-%s", arch), "Release")
			} else {
				relativePath = filepath.Join(component, fmt.Sprintf("binary-%s", arch), "Release")
			}
		}

		file = &indexFile{
			parent:        files,
			discardable:   udeb,
			compressable:  false,
			detachedSign:  false,
			clearSign:     false,
			acquireByHash: files.acquireByHash,
			relativePath:  relativePath,
		}

		files.indexes[key] = file
	}

	return file
}

func (files *indexFiles) ContentsIndex(component, arch string, udeb bool) *indexFile {
	files.mu.Lock()
	defer files.mu.Unlock()

	if arch == ArchitectureSource {
		udeb = false
	}
	key := fmt.Sprintf("ci-%s-%s-%v", component, arch, udeb)
	file, ok := files.indexes[key]
	if !ok {
		var relativePath string

		if udeb {
			relativePath = filepath.Join(component, fmt.Sprintf("Contents-udeb-%s", arch))
		} else {
			relativePath = filepath.Join(component, fmt.Sprintf("Contents-%s", arch))
		}

		file = &indexFile{
			parent:        files,
			discardable:   true,
			compressable:  true,
			onlyGzip:      true,
			detachedSign:  false,
			clearSign:     false,
			acquireByHash: files.acquireByHash,
			relativePath:  relativePath,
		}

		files.indexes[key] = file
	}

	return file
}

func (files *indexFiles) LegacyContentsIndex(arch string, udeb bool) *indexFile {
	files.mu.Lock()
	defer files.mu.Unlock()

	if arch == ArchitectureSource {
		udeb = false
	}
	key := fmt.Sprintf("lci-%s-%v", arch, udeb)
	file, ok := files.indexes[key]
	if !ok {
		var relativePath string

		if udeb {
			relativePath = fmt.Sprintf("Contents-udeb-%s", arch)
		} else {
			relativePath = fmt.Sprintf("Contents-%s", arch)
		}

		file = &indexFile{
			parent:        files,
			discardable:   true,
			compressable:  true,
			onlyGzip:      true,
			detachedSign:  false,
			clearSign:     false,
			acquireByHash: files.acquireByHash,
			relativePath:  relativePath,
		}

		files.indexes[key] = file
	}

	return file
}

func (files *indexFiles) SkelIndex(component, path string) *indexFile {
	files.mu.Lock()
	defer files.mu.Unlock()

	key := fmt.Sprintf("si-%s-%s", component, path)
	file, ok := files.indexes[key]

	if !ok {
		relativePath := filepath.Join(component, path)

		file = &indexFile{
			parent:        files,
			discardable:   false,
			compressable:  false,
			onlyGzip:      false,
			acquireByHash: files.acquireByHash,
			relativePath:  relativePath,
		}

		files.indexes[key] = file
	}

	return file
}

func (files *indexFiles) ReleaseFile() *indexFile {
	return &indexFile{
		parent:       files,
		discardable:  false,
		compressable: false,
		detachedSign: true,
		clearSign:    true,
		relativePath: "Release",
	}
}

func (files *indexFiles) FinalizeAll(progress aptly.Progress, signer pgp.Signer) (err error) {
	if progress != nil {
		progress.InitBar(int64(len(files.indexes)), false, aptly.BarPublishFinalizeIndexes)
		defer progress.ShutdownBar()
	}

	parallelFiles := make([]*indexFile, 0, len(files.indexes))
	serialFiles := make([]*indexFile, 0)

	for _, file := range files.indexes {
		if signer != nil && (file.detachedSign || file.clearSign) {
			serialFiles = append(serialFiles, file)
			continue
		}
		parallelFiles = append(parallelFiles, file)
	}

	pool := newWorkerPool(publishConcurrency(files.publishedStorage))
	for _, file := range parallelFiles {
		pool.Go(func() error { return file.finalize(nil, pool) })
	}
	if err = pool.Wait(); err != nil {
		return err
	}
	if progress != nil {
		progress.AddBar(len(parallelFiles))
	}

	for _, file := range serialFiles {
		err = file.Finalize(signer)
		if err != nil {
			return err
		}
		if progress != nil {
			progress.AddBar(1)
		}
	}

	files.indexes = make(map[string]*indexFile)

	return
}

func (files *indexFiles) RenameFiles() error {
	pool := newWorkerPool(publishConcurrency(files.publishedStorage))
	for oldName, newName := range files.renameMap {
		pool.Go(func() error {
			if err := files.publishedStorage.RenameFile(oldName, newName); err != nil {
				return fmt.Errorf("unable to rename: %s", err)
			}
			return nil
		})
	}

	return pool.Wait()
}
