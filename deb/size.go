package deb

import (
	"fmt"
	"strconv"
)

// PackagesSize is the total size of the package files of a mirror, local repo or snapshot
type PackagesSize struct {
	// Number of packages
	Packages int
	// Number of distinct pool files
	Files int
	// Sum of the sizes of the distinct pool files from the package metadata [bytes]
	Size int64
}

// CalculatePackagesSize sums the sizes of the package files referenced by reflist.
//
// Sizes come from the package metadata in the database, the pool is not accessed. A pool file used
// by several packages counts once. This is not the disk usage: files shared with other mirrors, repos or
// snapshots count in each of them, and filesystem overhead is not included. Mirrors updated with -skip-download reference files which might
// not be in the pool.
func CalculatePackagesSize(reflist AnyRefList, packageCollection *PackageCollection) (PackagesSize, error) {
	size := PackagesSize{Packages: reflist.Len()}
	seen := make(map[string]struct{}, reflist.Len())

	err := reflist.ForEach(func(key []byte) error {
		p, err := packageCollection.ByKey(key)
		if err != nil {
			return fmt.Errorf("unable to load package %s: %s", key, err)
		}

		for _, f := range p.Files() {
			id := f.PoolPath
			if id == "" {
				// legacy packages without pool path: the pool path follows from name and checksums
				id = f.Filename + " " + f.Checksums.MD5 + " " + strconv.FormatInt(f.Checksums.Size, 10)
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			size.Files++
			size.Size += f.Checksums.Size
		}
		return nil
	})

	return size, err
}
