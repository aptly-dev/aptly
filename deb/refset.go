package deb

import (
	"bytes"
	"slices"
	"unsafe"
)

const maxRefSetBatch = 64

// RefSetIdentity specifies which parts of a ref are used to consider them equal
//
// Note that this only takes effect *across reflists*, i.e. if a single reflist
// has duplicates according to this identity, and those duplicates are not the
// exact same bytes, then they will be preserved.
type RefSetIdentity int

const (
	// RefSetIdentityFullKey uses the full reference key (arch, name, version, hash)
	RefSetIdentityFullKey RefSetIdentity = iota
	// RefSetIdentityWithoutHash uses the reference key without the hash, so that
	// only one instance of (arch, name, version) will be present
	RefSetIdentityWithoutHash
	// RefSetIdentityWithoutVersion uses the reference key without the version
	// *or* hash, so that only one instance of (arch, name) will be present
	RefSetIdentityWithoutVersion
)

type RefSetOptions struct {
	Identity RefSetIdentity
}

type PackageRefSet struct {
	options RefSetOptions

	// Set of reference keys (as per options.Identity) present 'refs'.
	// If we stored refs directly in the map keys, it would simplify things a bit,
	// but then the final created reflist would need to be sorted from random
	// order (since Go randomizes hash ordering). But if instead, we build up the
	// final unsorted reflist in 'refs', subsets of the refs will generally be
	// ordered (since it's essentially a deduplicated concatenation of
	// previously-ordered reflists), which speeds up the final sort.
	seen map[string]struct{}

	refs [][]byte

	// We batch together multiple lists to be merged, because merging them
	// one-by-one causes substantial performance loss (likely due to poor cache
	// efficiency?).
	pendingBatch [][][]byte
}

// NewPackageRefSet creates a new PackageRefSet with the given options
func NewPackageRefSet(options RefSetOptions) *PackageRefSet {
	rs := &PackageRefSet{
		options: options,
		seen:    make(map[string]struct{}, 1024),
		refs:    make([][]byte, 0, 1024),

		pendingBatch: make([][][]byte, 0, maxRefSetBatch),
	}

	return rs
}

// AddList adds the refs in the given reflist to the set
//
// If any refs are already present, according to the configured RefSetIdentity,
// they will be ignored.
func (rs *PackageRefSet) AddList(refs *PackageRefList) {
	rs.pendingBatch = append(rs.pendingBatch, refs.Refs)
	if len(rs.pendingBatch) >= maxRefSetBatch {
		rs.flush()
	}
}

func (rs *PackageRefSet) shortenRefToKey(ref []byte) []byte {
	if rs.options.Identity == RefSetIdentityFullKey {
		return ref
	}

	// Identity == RefSetIdentityWithoutHash or RefSetIdentityWithoutVersion,
	// so start by jumping past 'P<arch> <name>' to find the space right before
	// the version.
	i := bytes.IndexByte(ref, ' ') + 1
	i += bytes.IndexByte(ref[i:], ' ')
	if rs.options.Identity == RefSetIdentityWithoutVersion {
		return ref[:i]
	}

	// Identity = RefSetIdentityWithoutHash, so jump to the space right before
	// the hash.
	i += 1
	j := bytes.IndexByte(ref[i:], ' ')
	if j == -1 {
		// No hash at all, so just return the whole ref.
		return ref
	}

	i += j
	return ref[:i]
}

func (rs *PackageRefSet) flush() {
	for _, refs := range rs.pendingBatch {
		var prevRefAdded []byte
		var prevKeyAdded []byte

		for _, ref := range refs {
			k := rs.shortenRefToKey(ref)
			// When indexing a map for retrieval only, we can use string(byteSlice),
			// which the compiler will optimize to avoid an excess copy:
			// https://github.com/golang/go/commit/f5f5a8b6209f84961687d993b93ea0d397f5d5bf
			// However, for *assignment*, that doesn't work, because the compiler
			// can't guarantee that the byte slice won't be modified while it's stored
			// in the map.
			//
			// But for our reflist use case, we *can* guarantee that, so constructing
			// a string from the byte slice for key use helps avoid excessive copies.
			ks := unsafe.String(unsafe.SliceData(k), len(k))

			if rs.options.Identity != RefSetIdentityFullKey && bytes.Equal(k, prevKeyAdded) {
				if !bytes.Equal(ref, prevRefAdded) {
					// Two "duplicate" references in the same reflist, according to a
					// non-full-ref identity, so stick them side-by-side.
					rs.refs = append(rs.refs, ref)
					prevRefAdded = ref
				}
			} else if _, ok := rs.seen[ks]; !ok {
				rs.seen[ks] = struct{}{}
				rs.refs = append(rs.refs, ref)
				prevKeyAdded = k
				prevRefAdded = ref
			} else {
				// If we didn't actually add this key, then we don't want to add any
				// others with the same identity in this reflist, so clear out the
				// previous key/ref here and force the duplication check above to fail.
				prevKeyAdded = nil
				prevRefAdded = nil
			}
		}
	}

	rs.pendingBatch = rs.pendingBatch[:0]
}

// HasMatch returns true if the set contains a ref that matches the given one,
// according to the configured RefSetIdentity
func (rs *PackageRefSet) HasMatch(ref []byte) bool {
	rs.flush()
	k := rs.shortenRefToKey(ref)
	_, ok := rs.seen[string(k)]
	return ok
}

func sortRefSetGeneratedRefs(l *PackageRefList) {
	slices.SortFunc(l.Refs, bytes.Compare)
}

// ToRefList returns a sorted PackageRefList containing all the refs in the set
//
// This will not clear the state of the set and thus may be safely called multiple times.
func (rs *PackageRefSet) ToRefList() *PackageRefList {
	rs.flush()
	result := &PackageRefList{Refs: slices.Clone(rs.refs)}
	sortRefSetGeneratedRefs(result)
	return result
}

// SplitRefSet is a PackageRefSet split into buckets, akin to SplitRefList
type SplitRefSet struct {
	buckets []*PackageRefSet

	knownDigests *RefListDigestSet
}

// NewSplitRefSet creates a new SplitRefSet with the given options
func NewSplitRefSet(options RefSetOptions) *SplitRefSet {
	buckets := make([]*PackageRefSet, reflistBucketCount)
	for i := range buckets {
		buckets[i] = NewPackageRefSet(options)
	}
	return &SplitRefSet{buckets: buckets, knownDigests: NewRefListDigestSet()}
}

// AddList adds the refs from the given SplitRefList to the set
func (srs *SplitRefSet) AddList(sl *SplitRefList) {
	for i, bucket := range sl.bucketRefs {
		digest := sl.Buckets[i]
		if len(digest) == 0 || bucket == nil || srs.knownDigests.Has(digest) {
			continue
		}
		srs.knownDigests.Add(digest)
		srs.buckets[i].AddList(bucket)
	}
}

// HasMatch returns true if the set contains a ref that matches the given one,
// according to the configured RefSetIdentity
func (srs *SplitRefSet) HasMatch(ref []byte) bool {
	i := bucketIdxForRef(ref)
	return srs.buckets[i].HasMatch(ref)
}

// ToRefList returns a SplitRefList containing all the refs in the set
//
// This will not clear the state of the set and thus may be safely called multiple times.
func (srs *SplitRefSet) ToRefList() *SplitRefList {
	result := NewSplitRefList()
	for i, rs := range srs.buckets {
		rs.flush()
		if len(rs.refs) == 0 {
			continue
		}

		result.bucketRefs[i] = rs.ToRefList()
		result.Buckets[i] = reflistDigest(result.bucketRefs[i])
	}
	return result
}

// ToFlattenedRefList returns a flattened PackageRefList containing all the refs in the set
//
// This is equivalent to ToRefList().Flatten().
func (srs *SplitRefSet) ToFlattenedRefList() *PackageRefList {
	result := &PackageRefList{Refs: make([][]byte, 0, 128)}
	for _, rs := range srs.buckets {
		rs.flush()
		result.Refs = append(result.Refs, rs.refs...)
	}
	sortRefSetGeneratedRefs(result)
	return result
}
