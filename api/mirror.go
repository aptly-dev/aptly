package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aptly-dev/aptly/aptly"
	"github.com/aptly-dev/aptly/deb"
	"github.com/aptly-dev/aptly/pgp"
	"github.com/aptly-dev/aptly/query"
	"github.com/aptly-dev/aptly/task"
	"github.com/aptly-dev/aptly/utils"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

func getVerifier(keyRings []string) (pgp.Verifier, error) {
	verifier := context.GetVerifier()
	for _, keyRing := range keyRings {
		if err := utils.ValidateCommandArg("Keyring", keyRing); err != nil {
			return nil, err
		}
		verifier.AddKeyring(keyRing)
	}

	err := verifier.InitKeyring(false)
	if err != nil {
		return nil, err
	}

	return verifier, nil
}

// stringSlicesEqual compares two string slices for equality (order matters)
func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// uniqueStrings returns a new slice with only unique strings from the input, sorted
func uniqueStrings(input []string) []string {
	if len(input) == 0 {
		return input
	}
	seen := make(map[string]struct{}, len(input))
	result := make([]string, 0, len(input))
	for _, s := range input {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			result = append(result, s)
		}
	}
	sort.Strings(result)
	return result
}

// @Summary List Mirrors
// @Description **Show list of currently available mirrors**
// @Description Each mirror is returned as in “show” API.
// @Tags Mirrors
// @Produce json
// @Success 200 {array} remoteRepoResponse
// @Router /api/mirrors [get]
func apiMirrorsList(c *gin.Context) {
	collectionFactory := context.NewCollectionFactory()
	collection := collectionFactory.RemoteRepoCollection()

	result := []remoteRepoResponse{}
	err := collection.ForEach(func(repo *deb.RemoteRepo) error {
		err := collection.LoadComplete(repo, collectionFactory.RefListCollection())
		if err != nil {
			return err
		}

		result = append(result, newRemoteRepoResponse(repo))
		return nil
	})
	if err != nil {
		AbortWithJSONError(c, 500, fmt.Errorf("unable to show: %s", err))
		return
	}

	c.JSON(200, result)
}

type mirrorCreateParams struct {
	// Name of mirror to be created
	Name string `binding:"required"          json:"Name"              example:"mirror2"`
	// Url of the archive to mirror
	ArchiveURL string `binding:"required"    json:"ArchiveURL"        example:"http://deb.debian.org/debian"`
	// Distribution name to mirror
	Distribution string `                    json:"Distribution"      example:"'buster', for flat repositories use './'"`
	// Package query that is applied to mirror packages
	Filter string `                          json:"Filter"            example:"xserver-xorg"`
	// Components to mirror, if not specified aptly would fetch all components
	Components []string `                    json:"Components"        example:"main"`
	// Limit mirror to those architectures, if not specified aptly would fetch all architectures
	Architectures []string `                 json:"Architectures"     example:"amd64"`
	// Gpg keyring(s) for verifying Release file
	Keyrings []string `                      json:"Keyrings"          example:"trustedkeys.gpg"`
	// Set "true" to mirror source packages
	DownloadSources bool `                   json:"DownloadSources"`
	// Set "true" to mirror udeb files
	DownloadUdebs bool `                     json:"DownloadUdebs"`
	// Set "true" to mirror installer files
	DownloadInstaller bool `                 json:"DownloadInstaller"`
	// Set "true" to mirror AppStream (DEP-11) metadata
	DownloadAppStream bool `                 json:"DownloadAppStream"`
	// Set "true" to include dependencies of matching packages when filtering
	FilterWithDeps bool `                    json:"FilterWithDeps"`
	// Set "true" to skip if the given components are in the Release file
	SkipComponentCheck bool `                json:"SkipComponentCheck"`
	// Set "true" to skip the verification of architectures
	SkipArchitectureCheck bool `             json:"SkipArchitectureCheck"`
	// Set "true" to skip the verification of Release file signatures
	IgnoreSignatures bool `                  json:"IgnoreSignatures"`
}

// @Summary Create Mirror
// @Description **Create a mirror of a remote repository**
// @Tags Mirrors
// @Consume json
// @Param request body mirrorCreateParams true "Parameters"
// @Produce json
// @Success 200 {object} deb.RemoteRepo
// @Failure 400 {object} Error "Bad Request"
// @Router /api/mirrors [post]
func apiMirrorsCreate(c *gin.Context) {
	var err error
	var b mirrorCreateParams

	b.DownloadSources = context.Config().DownloadSourcePackages
	b.IgnoreSignatures = context.Config().GpgDisableVerify
	b.Architectures = context.ArchitecturesList()

	if c.Bind(&b) != nil {
		return
	}

	collectionFactory := context.NewCollectionFactory()
	collection := collectionFactory.RemoteRepoCollection()

	if strings.HasPrefix(b.ArchiveURL, "ppa:") {
		b.ArchiveURL, b.Distribution, b.Components, err = deb.ParsePPA(b.ArchiveURL, context.Config())
		if err != nil {
			AbortWithJSONError(c, 400, err)
			return
		}
	}

	if b.Filter != "" {
		_, err = query.Parse(b.Filter)
		if err != nil {
			AbortWithJSONError(c, 400, fmt.Errorf("unable to create mirror: %s", err))
			return
		}
	}

	repo, err := deb.NewRemoteRepo(b.Name, b.ArchiveURL, b.Distribution, b.Components, b.Architectures,
		b.DownloadSources, b.DownloadUdebs, b.DownloadInstaller, b.DownloadAppStream)

	if err != nil {
		AbortWithJSONError(c, 400, fmt.Errorf("unable to create mirror: %s", err))
		return
	}

	repo.Filter = b.Filter
	repo.FilterWithDeps = b.FilterWithDeps
	repo.SkipComponentCheck = b.SkipComponentCheck
	repo.SkipArchitectureCheck = b.SkipArchitectureCheck
	repo.DownloadSources = b.DownloadSources
	repo.DownloadUdebs = b.DownloadUdebs

	verifier, err := getVerifier(b.Keyrings)
	if err != nil {
		AbortWithJSONError(c, 400, fmt.Errorf("unable to initialize GPG verifier: %s", err))
		return
	}

	downloader := context.NewDownloader(nil)
	err = repo.Fetch(downloader, verifier, b.IgnoreSignatures)
	if err != nil {
		AbortWithJSONError(c, 400, fmt.Errorf("unable to fetch mirror: %s", err))
		return
	}

	err = collection.Add(repo, collectionFactory.RefListCollection())
	if err != nil {
		AbortWithJSONError(c, 500, fmt.Errorf("unable to add mirror: %s", err))
		return
	}

	c.JSON(201, repo)
}

// @Summary Delete Mirror
// @Description **Delete a mirror**
// @Tags Mirrors
// @Param name path string true "mirror name"
// @Param force query int true "force: 1 to enable"
// @Param _async query bool false "Run in background and return task object"
// @Produce json
// @Success 200 {object} task.ProcessReturnValue
// @Failure 404 {object} Error "Mirror not found"
// @Failure 403 {object} Error "Unable to delete mirror with snapshots"
// @Failure 500 {object} Error "Unable to delete"
// @Router /api/mirrors/{name} [delete]
func apiMirrorsDrop(c *gin.Context) {
	name := c.Params.ByName("name")
	force := c.Request.URL.Query().Get("force") == "1"

	// Phase 1: Pre-task validation (shallow load for 404 check only)
	collectionFactory := context.NewCollectionFactory()
	mirrorCollection := collectionFactory.RemoteRepoCollection()

	repo, err := mirrorCollection.ByName(name)
	if err != nil {
		AbortWithJSONError(c, 404, fmt.Errorf("unable to drop: %s", err))
		return
	}

	resources := []string{string(repo.Key())}
	taskName := fmt.Sprintf("Delete mirror %s", name)

	maybeRunTaskInBackground(c, taskName, resources, func(_ aptly.Progress, _ *task.Detail) (*task.ProcessReturnValue, error) {
		// Phase 2: Inside task lock - create fresh collections
		taskCollectionFactory := context.NewCollectionFactory()
		taskMirrorCollection := taskCollectionFactory.RemoteRepoCollection()
		taskSnapshotCollection := taskCollectionFactory.SnapshotCollection()

		// Fresh load after lock acquired
		repo, err := taskMirrorCollection.ByName(name)
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to drop: %v", err)
		}

		err = repo.CheckLock()
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to drop: %v", err)
		}

		if !force {
			// Fresh checks with current collections
			snapshots := taskSnapshotCollection.ByRemoteRepoSource(repo)

			if len(snapshots) > 0 {
				return &task.ProcessReturnValue{Code: http.StatusForbidden, Value: nil}, fmt.Errorf("won't delete mirror with snapshots, use 'force=1' to override")
			}
		}

		err = taskMirrorCollection.Drop(repo)
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to drop: %v", err)
		}
		return &task.ProcessReturnValue{Code: http.StatusNoContent, Value: nil}, nil
	})
}

// @Summary Get Mirror Info
// @Description **Get mirror information by name**
// @Tags Mirrors
// @Param name path string true "mirror name"
// @Produce json
// @Success 200 {object} deb.RemoteRepo
// @Failure 404 {object} Error "Mirror not found"
// @Failure 500 {object} Error "Internal Error"
// @Router /api/mirrors/{name} [get]
func apiMirrorsShow(c *gin.Context) {
	collectionFactory := context.NewCollectionFactory()
	collection := collectionFactory.RemoteRepoCollection()

	name := c.Params.ByName("name")
	repo, err := collection.ByName(name)
	if err != nil {
		AbortWithJSONError(c, 404, fmt.Errorf("unable to show: %s", err))
		return
	}

	err = collection.LoadComplete(repo, collectionFactory.RefListCollection())
	if err != nil {
		AbortWithJSONError(c, 500, fmt.Errorf("unable to show: %s", err))
		return
	}

	c.JSON(200, repo)
}

// @Summary List Mirror Packages
// @Description **Get a list of packages from a mirror**
// @Tags Mirrors
// @Param name path string true "mirror name"
// @Param q query string false "search query"
// @Param format query string false "format: `details` for more detailed information"
// @Produce json
// @Success 200 {array} deb.Package "List of Packages"
// @Failure 400 {object} Error "Unable to determine list of architectures"
// @Failure 404 {object} Error "Mirror not found"
// @Failure 500 {object} Error "Internal Error"
// @Router /api/mirrors/{name}/packages [get]
func apiMirrorsPackages(c *gin.Context) {
	collectionFactory := context.NewCollectionFactory()
	collection := collectionFactory.RemoteRepoCollection()

	name := c.Params.ByName("name")
	repo, err := collection.ByName(name)
	if err != nil {
		AbortWithJSONError(c, 404, fmt.Errorf("unable to show: %s", err))
		return
	}

	err = collection.LoadComplete(repo, collectionFactory.RefListCollection())
	if err != nil {
		AbortWithJSONError(c, 500, fmt.Errorf("unable to show: %s", err))
	}

	if repo.LastDownloadDate.IsZero() {
		AbortWithJSONError(c, 404, fmt.Errorf("unable to show package list, mirror hasn't been downloaded yet"))
		return
	}

	reflist := repo.RefList()
	result := []*deb.Package{}

	list, err := deb.NewPackageListFromRefList(reflist, collectionFactory.PackageCollection(), nil)
	if err != nil {
		AbortWithJSONError(c, 404, err)
		return
	}

	queryS := c.Request.URL.Query().Get("q")
	if queryS != "" {
		q, err := query.Parse(c.Request.URL.Query().Get("q"))
		if err != nil {
			AbortWithJSONError(c, 400, err)
			return
		}

		withDeps := c.Request.URL.Query().Get("withDeps") == "1"
		architecturesList := []string{}

		if withDeps {
			if len(context.ArchitecturesList()) > 0 {
				architecturesList = context.ArchitecturesList()
			} else {
				architecturesList = list.Architectures(false)
			}

			sort.Strings(architecturesList)

			if len(architecturesList) == 0 {
				AbortWithJSONError(c, 400, fmt.Errorf("unable to determine list of architectures, please specify explicitly"))
				return
			}
		}

		list.PrepareIndex()

		list, err = list.Filter(deb.FilterOptions{
			Queries:           []deb.PackageQuery{q},
			WithDependencies:  withDeps,
			DependencyOptions: context.DependencyOptions(),
			Architectures:     architecturesList,
		})
		if err != nil {
			AbortWithJSONError(c, 500, fmt.Errorf("unable to search: %s", err))
		}
	}

	if c.Request.URL.Query().Get("format") == "details" {
		_ = list.ForEach(func(p *deb.Package) error {
			result = append(result, p)
			return nil
		})

		c.JSON(200, result)
	} else {
		c.JSON(200, list.Strings())
	}
}

type mirrorEditParams struct {
	// Package query that is applied to mirror packages
	Filter *string `         json:"Filter" example:"xserver-xorg"`
	// Set "true" to include dependencies of matching packages when filtering
	FilterWithDeps *bool `   json:"FilterWithDeps"`
	// Set "true" to mirror installer files
	DownloadInstaller *bool `json:"DownloadInstaller"`
	// Set "true" to mirror source packages
	DownloadSources *bool `  json:"DownloadSources"`
	// Set "true" to mirror udeb files
	DownloadUdebs *bool `    json:"DownloadUdebs"`
	// URL of the archive to mirror
	ArchiveURL *string `     json:"ArchiveURL"     example:"http://deb.debian.org/debian"`
	// Comma separated list of architectures
	Architectures *[]string `json:"Architectures"  example:"amd64"`
	// Gpg keyring(s) for verifying Release file if a mirror update is required.
	Keyrings []string `      json:"Keyrings"       example:"trustedkeys.gpg"`
	// Set "true" to skip the verification of Release file signatures
	IgnoreSignatures *bool ` json:"IgnoreSignatures"`
}

// @Summary Edit Mirror
// @Description **Edit mirror config**
// @Tags Mirrors
// @Param name path string true "mirror name to edit"
// @Consume json
// @Param request body mirrorEditParams true "Parameters"
// @Produce json
// @Success 200 {object} deb.RemoteRepo "Mirror was edited successfully"
// @Failure 400 {object} Error "Bad Request"
// @Failure 404 {object} Error "Mirror not found"
// @Failure 409 {object} Error "Aptly db locked"
// @Failure 500 {object} Error "Internal Error"
// @Router /api/mirrors/{name} [post]
func apiMirrorsEdit(c *gin.Context) {
	var (
		err  error
		b    mirrorEditParams
		repo *deb.RemoteRepo
	)

	collectionFactory := context.NewCollectionFactory()
	collection := collectionFactory.RemoteRepoCollection()

	name := c.Params.ByName("name")
	repo, err = collection.ByName(name)
	if err != nil {
		AbortWithJSONError(c, 404, fmt.Errorf("unable to edit: %s", err))
		return
	}

	err = repo.CheckLock()
	if err != nil {
		AbortWithJSONError(c, 409, fmt.Errorf("unable to edit: %s", err))
		return
	}

	if c.Bind(&b) != nil {
		return
	}

	fetchMirror := false
	ignoreSignatures := context.Config().GpgDisableVerify

	if b.Filter != nil {
		repo.Filter = *b.Filter
	}
	if b.FilterWithDeps != nil {
		repo.FilterWithDeps = *b.FilterWithDeps
	}
	if b.DownloadInstaller != nil {
		repo.DownloadInstaller = *b.DownloadInstaller
	}
	if b.DownloadSources != nil {
		repo.DownloadSources = *b.DownloadSources
	}
	if b.DownloadUdebs != nil {
		repo.DownloadUdebs = *b.DownloadUdebs
	}
	if b.ArchiveURL != nil && *b.ArchiveURL != repo.ArchiveRoot {
		repo.SetArchiveRoot(*b.ArchiveURL)
		fetchMirror = true
	}
	if b.Architectures != nil {
		uniqueArchitectures := uniqueStrings(*b.Architectures)
		if !stringSlicesEqual(uniqueArchitectures, uniqueStrings(repo.Architectures)) {
			repo.Architectures = uniqueArchitectures
			fetchMirror = true
		}
	}
	if b.IgnoreSignatures != nil {
		ignoreSignatures = *b.IgnoreSignatures
	}

	if repo.IsFlat() && repo.DownloadUdebs {
		AbortWithJSONError(c, 400, fmt.Errorf("unable to edit: flat mirrors don't support udebs"))
		return
	}

	if fetchMirror {
		verifier, err := getVerifier(b.Keyrings)
		if err != nil {
			AbortWithJSONError(c, 500, fmt.Errorf("unable to initialize GPG verifier: %s", err))
			return
		}

		err = repo.Fetch(context.Downloader(), verifier, ignoreSignatures)
		if err != nil {
			AbortWithJSONError(c, 500, fmt.Errorf("unable to edit: %s", err))
			return
		}
	}

	err = collection.Update(repo, collectionFactory.RefListCollection())
	if err != nil {
		AbortWithJSONError(c, 500, fmt.Errorf("unable to edit: %s", err))
		return
	}

	c.JSON(200, repo)
}

type mirrorUpdateParams struct {
	// Change mirror name to `Name`
	Name string `                 json:"Name"                   example:"mirror1"`
	// Gpg keyring(s) for verifying Release file
	Keyrings []string `           json:"Keyrings"               example:"trustedkeys.gpg"`
	// Set "true" to ignore checksum errors
	IgnoreChecksums bool `        json:"IgnoreChecksums"`
	// Set "true" to skip the verification of Release file signatures
	IgnoreSignatures bool `       json:"IgnoreSignatures"`
	// Set "true" to force a mirror update even if another process is already updating the mirror (use with caution!)
	ForceUpdate bool `            json:"ForceUpdate"`
	// Set "true" to skip downloading already downloaded packages
	SkipExistingPackages bool `   json:"SkipExistingPackages"`
	// Set "true" to download only the latest version per package/architecture (same as `MaxVersions`: 1)
	LatestOnly bool `             json:"LatestOnly"`
	// Download only the N most recent versions per package/architecture, 0 means all versions
	MaxVersions int `             json:"MaxVersions"            example:"5"`
	// Set "true" to only calculate the download queue (number of packages and size) without downloading or updating the mirror.
	// The stats are returned in the response, or with `_async` in `/api/tasks/{id}/detail`
	DryRun bool `                 json:"DryRun"`
}

// @Summary Update Mirror
// @Description **Update Mirror and download packages**
// @Description
// @Description With `DryRun` the download queue is calculated and returned (`TotalDownloadSize`, `TotalNumberOfPackages`), nothing is downloaded and the mirror is not modified. With `_async` the stats are available in `/api/tasks/{id}/detail`.
// @Tags Mirrors
// @Param name path string true "mirror name to update"
// @Consume json
// @Param request body mirrorUpdateParams true "Parameters"
// @Param _async query bool false "Run in background and return task object"
// @Produce json
// @Success 200 {object} task.ProcessReturnValue "Mirror was updated successfully, or download queue stats with `DryRun`"
// @Success 202 {object} task.Task "Mirror is being updated"
// @Failure 400 {object} Error "Unable to determine list of architectures"
// @Failure 404 {object} Error "Mirror not found"
// @Failure 500 {object} Error "Internal Error"
// @Router /api/mirrors/{name} [put]
func apiMirrorsUpdate(c *gin.Context) {
	var (
		err    error
		remote *deb.RemoteRepo
		b      mirrorUpdateParams
	)

	collectionFactory := context.NewCollectionFactory()
	collection := collectionFactory.RemoteRepoCollection()

	name := c.Params.ByName("name")
	remote, err = collection.ByName(name)
	if err != nil {
		AbortWithJSONError(c, 404, err)
		return
	}

	b.Name = remote.Name
	b.IgnoreSignatures = context.Config().GpgDisableVerify

	log.Info().Msgf("%s: Starting mirror update", b.Name)

	if c.Bind(&b) != nil {
		return
	}

	// Pre-task validation of new name if provided
	if b.Name != remote.Name {
		_, err = collection.ByName(b.Name)
		if err == nil {
			AbortWithJSONError(c, 409, fmt.Errorf("unable to rename: mirror %s already exists", b.Name))
			return
		}
	}

	if b.MaxVersions < 0 {
		AbortWithJSONError(c, 400, fmt.Errorf("MaxVersions should be a positive number"))
		return
	}
	if b.LatestOnly && b.MaxVersions == 0 {
		b.MaxVersions = 1
	}

	verifier, err := getVerifier(b.Keyrings)
	if err != nil {
		AbortWithJSONError(c, 400, fmt.Errorf("unable to initialize GPG verifier: %s", err))
		return
	}

	resources := []string{string(remote.Key())}
	maybeRunTaskInBackground(c, "Update mirror "+b.Name, resources, func(out aptly.Progress, detail *task.Detail) (*task.ProcessReturnValue, error) {
		pgp.SetOutput(verifier, out)
		// Phase 2: Inside task lock - create fresh factory
		taskCollectionFactory := context.NewCollectionFactory()
		taskCollection := taskCollectionFactory.RemoteRepoCollection()
		taskRefListCollection := taskCollectionFactory.RefListCollection()

		// Fresh load after lock acquired (use captured `name` variable, not gin context)
		remote, err := taskCollection.ByName(name)
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
		}

		// load the current package refs, needed by SkipExistingPackages and for SHA512-only files
		err = taskCollection.LoadComplete(remote, taskRefListCollection)
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
		}

		// Fresh rename check inside lock (if renaming)
		if b.Name != remote.Name {
			_, err := taskCollection.ByName(b.Name)
			if err == nil {
				return &task.ProcessReturnValue{Code: http.StatusConflict, Value: nil}, fmt.Errorf("unable to rename: mirror %s already exists", b.Name)
			}
			remote.Name = b.Name
		}

		downloader := context.NewDownloader(out)
		if b.MaxVersions > 0 {
			lastDownloadDate := remote.LastDownloadDate
			remote.LastDownloadDate = time.Time{}
			err = remote.Fetch(downloader, verifier, b.IgnoreSignatures)
			remote.LastDownloadDate = lastDownloadDate
		} else {
			err = remote.Fetch(downloader, verifier, b.IgnoreSignatures)
		}
		if errors.Is(err, deb.ErrMirrorNotModified) {
			out.Printf("Mirror hasn't changed since %s, skipping update.\n",
				remote.LastDownloadDate.Format(time.RFC1123))
			if b.DryRun {
				taskDetail := struct {
					TotalDownloadSize         int64
					RemainingDownloadSize     int64
					TotalNumberOfPackages     int
					RemainingNumberOfPackages int
				}{}
				detail.Store(taskDetail)
				return &task.ProcessReturnValue{Code: http.StatusOK, Value: taskDetail}, nil
			}
			return &task.ProcessReturnValue{Code: http.StatusOK, Value: remote}, nil
		}
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
		}

		if !b.ForceUpdate {
			err = remote.CheckLock()
			if err != nil {
				return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
			}
		}

		err = remote.DownloadPackageIndexes(out, downloader, verifier, taskCollectionFactory, b.IgnoreSignatures, remote.SkipComponentCheck)
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
		}

		if remote.DownloadAppStream && !remote.IsFlat() && !b.DryRun {
			err = remote.DownloadAppStreamFiles(out, downloader,
				context.PackagePool(), taskCollectionFactory.ChecksumCollection(nil), b.IgnoreChecksums)
			if err != nil {
				return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
			}
		}

		if remote.Filter != "" {
			var filterQuery deb.PackageQuery

			filterQuery, err = query.Parse(remote.Filter)
			if err != nil {
				return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
			}

			_, _, err = remote.ApplyFilter(context.DependencyOptions(), filterQuery, out)
			if err != nil {
				return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
			}
		}

		if b.MaxVersions > 0 {
			_, _, err := remote.FilterLatest(b.MaxVersions)
			if err != nil {
				return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
			}
		}

		queue, downloadSize, err := remote.BuildDownloadQueue(context.PackagePool(), taskCollectionFactory.PackageCollection(),
			taskCollectionFactory.ChecksumCollection(nil), b.SkipExistingPackages)
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
		}

		count := len(queue)
		taskDetail := struct {
			TotalDownloadSize         int64
			RemainingDownloadSize     int64
			TotalNumberOfPackages     int
			RemainingNumberOfPackages int
		}{
			downloadSize, downloadSize, count, count,
		}
		detail.Store(taskDetail)

		if b.DryRun {
			out.Printf("Download queue: %d items (%s)\n", count, utils.HumanBytes(downloadSize))
			log.Info().Msgf("%s: Dry run, mirror has not been updated", b.Name)
			return &task.ProcessReturnValue{Code: http.StatusOK, Value: taskDetail}, nil
		}

		defer func() {
			// on any interruption, unlock the mirror
			e := context.ReOpenDatabase()
			if e == nil {
				remote.MarkAsIdle()
				_ = taskCollection.Update(remote, taskRefListCollection)
			}
		}()

		remote.MarkAsUpdating()
		err = taskCollection.Update(remote, taskRefListCollection)
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
		}

		context.GoContextHandleSignals()

		downloadQueue := make(chan int)
		taskFinished := make(chan *deb.PackageDownloadTask)

		var (
			errors  []string
			errLock sync.Mutex
		)

		pushError := func(err error) {
			errLock.Lock()
			errors = append(errors, err.Error())
			errLock.Unlock()
		}

		go func() {
			for idx := range queue {
				select {
				case downloadQueue <- idx:
				case <-context.Done():
					return
				}
			}

			close(downloadQueue)
		}()

		// update of task details need to be done in order; a panic must not stop this
		// goroutine, the download goroutines would block on taskFinished forever
		updateDetail := func(entry *deb.PackageDownloadTask) {
			defer func() {
				if r := recover(); r != nil {
					pushError(task.PanicToError(r, out))
				}
			}()

			taskDetail.RemainingDownloadSize -= entry.File.Checksums.Size
			taskDetail.RemainingNumberOfPackages--
			detail.Store(taskDetail)
		}

		go func() {
			for entry := range taskFinished {
				updateDetail(entry)
			}
		}()

		// downloadEntry downloads one queue entry and imports it into the pool. It runs in
		// the download goroutines, which are not covered by recover() in the task runner,
		// so a panic is turned into a download error here and the goroutine keeps going.
		downloadEntry := func(idx int) {
			defer func() {
				if r := recover(); r != nil {
					pushError(task.PanicToError(r, out))
				}
			}()

			entry := &queue[idx]

			var e error

			// provision download location
			if pp, ok := context.PackagePool().(aptly.LocalPackagePool); ok {
				entry.TempDownPath, e = pp.GenerateTempPath(entry.File.Filename)
			} else {
				entry.TempDownPath, e = utils.CreateTempPath(entry.File.Filename)
			}
			if e != nil {
				pushError(e)
				return
			}

			// download file...
			e = context.Downloader().DownloadWithChecksum(
				context,
				remote.PackageURL(entry.File.DownloadURL()).String(),
				entry.TempDownPath,
				&entry.File.Checksums,
				b.IgnoreChecksums)
			if e != nil {
				pushError(e)
				return
			}

			// and import it back to the pool
			entry.File.PoolPath, e = context.PackagePool().Import(entry.TempDownPath, entry.File.Filename, &entry.File.Checksums, true, taskCollectionFactory.ChecksumCollection(nil))
			if e != nil {
				pushError(e)
				return
			}

			// update "attached" files if any
			for _, additionalAtask := range entry.Additional {
				additionalAtask.File.PoolPath = entry.File.PoolPath
				additionalAtask.File.Checksums = entry.File.Checksums
			}

			entry.Done = true
			taskFinished <- entry
		}

		log.Info().Msgf("%s: Spawning background processes...", b.Name)
		var wg sync.WaitGroup
		for i := 0; i < context.Config().DownloadConcurrency; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case idx, ok := <-downloadQueue:
						if !ok {
							return
						}
						downloadEntry(idx)
					case <-context.Done():
						return
					}
				}
			}()
		}

		// Wait for all download goroutines to finish
		log.Info().Msgf("%s: Waiting for background processes to finish...", b.Name)
		wg.Wait()
		log.Info().Msgf("%s: Background processes finished", b.Name)
		close(taskFinished)

		defer func() {
			for _, task := range queue {
				if task.TempDownPath == "" {
					continue
				}

				if err := os.Remove(task.TempDownPath); err != nil && !os.IsNotExist(err) {
					fmt.Fprintf(os.Stderr, "Failed to delete %s: %v\n", task.TempDownPath, err)
				}
			}
		}()

		select {
		case <-context.Done():
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: interrupted")
		default:
		}

		if len(errors) > 0 {
			log.Info().Msgf("%s: Unable to update because of previous errors", b.Name)
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: download errors:\n  %s", strings.Join(errors, "\n  "))
		}

		log.Info().Msgf("%s: Finalizing download...", b.Name)
		err = remote.FinalizeDownload(taskCollectionFactory, out)
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
		}

		err = taskCollection.Update(remote, taskRefListCollection)
		if err != nil {
			return &task.ProcessReturnValue{Code: http.StatusInternalServerError, Value: nil}, fmt.Errorf("unable to update: %s", err)
		}

		log.Info().Msgf("%s: Mirror updated successfully", b.Name)
		return &task.ProcessReturnValue{Code: http.StatusNoContent, Value: nil}, nil
	})
}
