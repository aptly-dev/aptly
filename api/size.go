package api

import (
	"fmt"

	"github.com/aptly-dev/aptly/deb"
	"github.com/gin-gonic/gin"
)

func showPackagesSize(c *gin.Context, reflist deb.AnyRefList, collectionFactory *deb.CollectionFactory) {
	size, err := deb.CalculatePackagesSize(reflist, collectionFactory.PackageCollection())
	if err != nil {
		AbortWithJSONError(c, 500, fmt.Errorf("unable to calculate package size: %s", err))
		return
	}

	c.JSON(200, size)
}

// @Summary Get Mirror Packages Size
// @Description **Get the total size of the package files of a mirror**
// @Description
// @Description Sum of the sizes of the distinct package files, from the package metadata (the pool is not accessed),
// @Description in bytes. This is not the disk usage: files shared with other mirrors, repos or snapshots count in each.
// @Description For mirrors updated with `-skip-download` the files might not be in the pool.
// @Tags Mirrors
// @Param name path string true "mirror name"
// @Produce json
// @Success 200 {object} deb.PackagesSize
// @Failure 404 {object} Error "Mirror not found"
// @Failure 500 {object} Error "Internal Error"
// @Router /api/mirrors/{name}/size [get]
func apiMirrorsSize(c *gin.Context) {
	collectionFactory := context.NewCollectionFactory()
	collection := collectionFactory.RemoteRepoCollection()

	repo, err := collection.ByName(c.Params.ByName("name"))
	if err != nil {
		AbortWithJSONError(c, 404, err)
		return
	}

	err = collection.LoadComplete(repo, collectionFactory.RefListCollection())
	if err != nil {
		AbortWithJSONError(c, 500, err)
		return
	}

	showPackagesSize(c, repo.RefList(), collectionFactory)
}

// @Summary Get Repository Packages Size
// @Description **Get the total size of the package files of a local repository**
// @Description
// @Description Sum of the sizes of the distinct package files, from the package metadata (the pool is not accessed),
// @Description in bytes. This is not the disk usage: files shared with other mirrors, repos or snapshots count in each.
// @Tags Repos
// @Param name path string true "Repository name"
// @Produce json
// @Success 200 {object} deb.PackagesSize
// @Failure 404 {object} Error "Repository not found"
// @Failure 500 {object} Error "Internal Error"
// @Router /api/repos/{name}/size [get]
func apiReposSize(c *gin.Context) {
	collectionFactory := context.NewCollectionFactory()
	collection := collectionFactory.LocalRepoCollection()

	repo, err := collection.ByName(c.Params.ByName("name"))
	if err != nil {
		AbortWithJSONError(c, 404, err)
		return
	}

	err = collection.LoadComplete(repo, collectionFactory.RefListCollection())
	if err != nil {
		AbortWithJSONError(c, 500, err)
		return
	}

	showPackagesSize(c, repo.RefList(), collectionFactory)
}

// @Summary Get Snapshot Packages Size
// @Description **Get the total size of the package files of a snapshot**
// @Description
// @Description Sum of the sizes of the distinct package files, from the package metadata (the pool is not accessed),
// @Description in bytes. This is not the disk usage: files shared with other mirrors, repos or snapshots count in each.
// @Tags Snapshots
// @Param name path string true "Name of the snapshot"
// @Produce json
// @Success 200 {object} deb.PackagesSize
// @Failure 404 {object} Error "Snapshot Not Found"
// @Failure 500 {object} Error "Internal Server Error"
// @Router /api/snapshots/{name}/size [get]
func apiSnapshotsSize(c *gin.Context) {
	collectionFactory := context.NewCollectionFactory()
	collection := collectionFactory.SnapshotCollection()

	snapshot, err := collection.ByName(c.Params.ByName("name"))
	if err != nil {
		AbortWithJSONError(c, 404, err)
		return
	}

	err = collection.LoadComplete(snapshot, collectionFactory.RefListCollection())
	if err != nil {
		AbortWithJSONError(c, 500, err)
		return
	}

	showPackagesSize(c, snapshot.RefList(), collectionFactory)
}
