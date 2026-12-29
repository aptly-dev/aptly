package jfrog

import (
	"fmt"
	"io"
	"os"
	pathutil "path"
	"strings"

	"github.com/aptly-dev/aptly/aptly"
	aptly_utils "github.com/aptly-dev/aptly/utils"
	"github.com/jfrog/jfrog-client-go/artifactory"
	"github.com/jfrog/jfrog-client-go/artifactory/auth"
	"github.com/jfrog/jfrog-client-go/artifactory/services"
	"github.com/jfrog/jfrog-client-go/artifactory/services/utils"
	"github.com/jfrog/jfrog-client-go/config"
	jfroglog "github.com/jfrog/jfrog-client-go/utils/log"
	"github.com/pkg/errors"
)

// PublishedStorage represents published repository on JFrog Artifactory
type PublishedStorage struct {
	manager        artifactory.ArtifactoryServicesManager
	repository     string
	prefix         string
	url            string
	plusWorkaround bool
	serverSideCopy bool
}

// Check interface
var (
	_                     aptly.PublishedStorage = (*PublishedStorage)(nil)
	newArtifactoryManager                        = artifactory.New
)

func normalizeArtifactoryURL(rawURL string) string {
	return strings.TrimRight(strings.TrimSpace(rawURL), "/")
}

// SetupJFrogLogger configures JFrog client logging using the requested level.
func SetupJFrogLogger(level string) error {
	var loggerLevel jfroglog.LevelType

	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "info":
		loggerLevel = jfroglog.INFO
	case "error":
		loggerLevel = jfroglog.ERROR
	case "warn":
		loggerLevel = jfroglog.WARN
	case "debug":
		loggerLevel = jfroglog.DEBUG
	case "verbose":
		loggerLevel = jfroglog.VERBOSE
	default:
		return fmt.Errorf("invalid JFrog log level %q: expected error, warn, info, debug, or verbose", level)
	}

	jfroglog.SetLogger(jfroglog.NewLogger(loggerLevel, nil))
	return nil
}

func createJFrogConfig(url, user, password, apiKey, accessToken string, retries int) (config.Config, error) {
	artDetails := auth.NewArtifactoryDetails()
	artDetails.SetUrl(url)

	if user == "" {
		user = os.Getenv("JFROG_USERNAME")
	}
	if password == "" {
		password = os.Getenv("JFROG_PASSWORD")
	}
	if apiKey == "" {
		apiKey = os.Getenv("JFROG_APIKEY")
	}
	if accessToken == "" {
		accessToken = os.Getenv("JFROG_ACCESSTOKEN")
	}

	hasUserPassword := user != "" && password != ""
	if !hasUserPassword && apiKey == "" && accessToken == "" {
		return nil, fmt.Errorf("jfrog credentials are required: configure JFROG_ACCESSTOKEN, JFROG_APIKEY, or both JFROG_USERNAME and JFROG_PASSWORD")
	}

	if hasUserPassword {
		artDetails.SetUser(user)
		artDetails.SetPassword(password)
	} else if apiKey != "" {
		artDetails.SetApiKey(apiKey)
	} else if accessToken != "" {
		artDetails.SetAccessToken(accessToken)
	}

	return config.NewConfigBuilder().
		SetServiceDetails(artDetails).
		SetDryRun(false).
		SetHttpRetries(retries).
		Build()
}

// NewPublishedStorageRaw creates jfrog PublishedStorage from raw connection specs
func NewPublishedStorageRaw(
	repository, url, user, password, apiKey, accessToken, prefix string,
	plusWorkaround, debug bool, uploadRetries int,
) (*PublishedStorage, error) {

	serviceConfig, err := createJFrogConfig(url, user, password, apiKey, accessToken, uploadRetries)
	if err != nil {
		return nil, errors.Wrap(err, "error building jfrog client config")
	}

	manager, err := newArtifactoryManager(serviceConfig)
	if err != nil {
		return nil, errors.Wrap(err, "error creating jfrog manager")
	}

	return &PublishedStorage{
		manager:        manager,
		repository:     repository,
		prefix:         prefix,
		url:            normalizeArtifactoryURL(url),
		plusWorkaround: plusWorkaround,
	}, nil
}

// NewPublishedStorage creates published storage from aptly configuration struct
func NewPublishedStorage(
	account string, root aptly_utils.JFrogPublishRoot, uploadRetries int,
) (*PublishedStorage, error) {
	storage, err := NewPublishedStorageRaw(
		root.Repository, root.URL, root.User, root.Password, root.APIKey, root.AccessToken,
		root.Prefix, root.PlusWorkaround, root.Debug, uploadRetries)
	if err != nil {
		return nil, err
	}

	storage.serverSideCopy = root.ServerSideCopy
	return storage, nil
}

func (storage *PublishedStorage) String() string {
	return fmt.Sprintf("jfrog:%s:%s", storage.repository, storage.prefix)
}

func (storage *PublishedStorage) MkDir(path string) error {
	return nil
}

func (storage *PublishedStorage) PutFile(path string, sourceFilename string) error {
	targetPath := pathutil.Join(storage.repository, storage.prefix, path)
	if storage.plusWorkaround {
		targetPath = strings.Replace(targetPath, "+", "%2B", -1)
	}

	params := services.NewUploadParams()
	params.Pattern = sourceFilename
	params.Target = targetPath
	params.Flat = true

	_, _, err := storage.manager.UploadFiles(artifactory.UploadServiceOptions{}, params)
	return err
}

func (storage *PublishedStorage) Remove(path string) error {
	targetPath := pathutil.Join(storage.repository, storage.prefix, path)
	if storage.plusWorkaround {
		targetPath = strings.Replace(targetPath, "+", "%2B", -1)
	}

	deleteParams := services.NewDeleteParams()
	deleteParams.SetPattern(targetPath)

	res, err := storage.manager.GetPathsToDelete(deleteParams)
	if err != nil {
		return err
	}
	defer func() { _ = res.Close() }()
	_, err = storage.manager.DeleteFiles(res)
	return err
}

func (storage *PublishedStorage) RemoveDirs(path string, progress aptly.Progress) error {
	return storage.Remove(path)
}

func (storage *PublishedStorage) LinkFromPool(publishedPrefix, publishedRelPath, fileName string, sourcePool aptly.PackagePool, sourcePath string, sourceMD5 aptly_utils.ChecksumInfo, force bool) error {
	if pool, ok := sourcePool.(*PackagePool); ok && storage.serverSideCopy && storage.url == pool.url {
		sourceKey := pool.qualifiedObjectKey(sourcePath)
		targetKey := pathutil.Join(storage.repository, storage.prefix, publishedPrefix, publishedRelPath, fileName)
		if storage.plusWorkaround {
			sourceKey = strings.Replace(sourceKey, "+", "%2B", -1)
			targetKey = strings.Replace(targetKey, "+", "%2B", -1)
		}

		params := services.NewMoveCopyParams()
		params.Pattern = sourceKey
		params.Target = targetKey
		params.Flat = true

		copied, failed, err := storage.manager.Copy(params)
		if err != nil {
			return fmt.Errorf("error copying %q to %q: %w", sourceKey, targetKey, err)
		}
		if copied != 1 || failed != 0 {
			return fmt.Errorf("error copying %q to %q: expected copied=1 and failed=0, got copied=%d failed=%d", sourceKey, targetKey, copied, failed)
		}

		return nil
	}

	sourceFilename := sourcePath
	cleanup := func() {}

	if sourcePool != nil {
		if localPool, ok := sourcePool.(aptly.LocalPackagePool); ok {
			sourceFilename = localPool.FullPath(sourcePath)
		} else {
			src, err := sourcePool.Open(sourcePath)
			if err != nil {
				return err
			}
			defer func() { _ = src.Close() }()

			tmpFile, err := os.CreateTemp("", "aptly-jfrog-pool-*")
			if err != nil {
				return err
			}

			if _, err := io.Copy(tmpFile, src); err != nil {
				_ = tmpFile.Close()
				_ = os.Remove(tmpFile.Name())
				return err
			}

			if err := tmpFile.Close(); err != nil {
				_ = os.Remove(tmpFile.Name())
				return err
			}

			sourceFilename = tmpFile.Name()
			cleanup = func() {
				_ = os.Remove(sourceFilename)
			}
		}
	}

	defer cleanup()

	return storage.PutFile(pathutil.Join(publishedPrefix, publishedRelPath, fileName), sourceFilename)
}

func (storage *PublishedStorage) Filelist(prefix string) ([]string, error) {
	root := pathutil.Join(storage.repository, storage.prefix, prefix)
	if storage.plusWorkaround {
		root = strings.ReplaceAll(root, "+", "%2B")
	}
	params := services.NewSearchParams()
	params.Pattern = root + "/*"

	reader, err := storage.manager.SearchFiles(params)
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()

	var paths []string

	if !reader.IsEmpty() {
		for {
			element := new(utils.ResultItem)
			if err := reader.NextRecord(element); err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return nil, fmt.Errorf("error reading jfrog publication listing: %w", err)
			}

			fullPath := pathutil.Join(element.Path, element.Name)
			if element.Repo != "" {
				fullPath = pathutil.Join(element.Repo, element.Path, element.Name)
			}
			if storage.plusWorkaround {
				fullPath = strings.ReplaceAll(fullPath, "+", "%2B")
			}
			if !strings.HasPrefix(fullPath, root+"/") {
				return nil, fmt.Errorf("search result path %q is outside publication prefix %q", fullPath, root)
			}
			relPath := strings.TrimPrefix(fullPath, root+"/")
			if storage.plusWorkaround {
				relPath = strings.ReplaceAll(relPath, "%2B", "+")
			}
			paths = append(paths, relPath)
		}
	}
	if err := reader.GetError(); err != nil {
		return nil, fmt.Errorf("error reading jfrog publication listing: %w", err)
	}

	return paths, nil
}

func (storage *PublishedStorage) RenameFile(oldName, newName string) error {
	oldTarget := pathutil.Join(storage.repository, storage.prefix, oldName)
	newTarget := pathutil.Join(storage.repository, storage.prefix, newName)

	if storage.plusWorkaround {
		oldTarget = strings.Replace(oldTarget, "+", "%2B", -1)
		newTarget = strings.Replace(newTarget, "+", "%2B", -1)
	}

	params := services.NewMoveCopyParams()
	params.Pattern = oldTarget
	params.Target = newTarget
	params.Flat = true

	_, _, err := storage.manager.Move(params)
	return err
}

func (storage *PublishedStorage) SymLink(src string, dst string) error {
	oldTarget := pathutil.Join(storage.repository, storage.prefix, src)
	newTarget := pathutil.Join(storage.repository, storage.prefix, dst)

	if storage.plusWorkaround {
		oldTarget = strings.Replace(oldTarget, "+", "%2B", -1)
		newTarget = strings.Replace(newTarget, "+", "%2B", -1)
	}

	params := services.NewMoveCopyParams()
	params.Pattern = oldTarget
	params.Target = newTarget
	params.Flat = true

	props := utils.NewProperties()
	props.AddProperty("SymLink", src)
	params.SetTargetProps(props)

	copied, failed, err := storage.manager.Copy(params)
	if err != nil {
		return err
	}
	if copied != 1 || failed != 0 {
		return fmt.Errorf("error copying %q to %q: expected copied=1 and failed=0, got copied=%d failed=%d", oldTarget, newTarget, copied, failed)
	}

	return nil
}

func (storage *PublishedStorage) HardLink(src string, dst string) error {
	return storage.SymLink(src, dst)
}

func (storage *PublishedStorage) FileExists(path string) (bool, error) {
	targetPath := pathutil.Join(storage.repository, storage.prefix, path)
	if storage.plusWorkaround {
		targetPath = strings.Replace(targetPath, "+", "%2B", -1)
	}

	params := services.NewSearchParams()
	params.Pattern = targetPath

	reader, err := storage.manager.SearchFiles(params)
	if err != nil {
		return false, err
	}
	defer func() { _ = reader.Close() }()

	length, err := reader.Length()
	isEmpty := length == 0
	return !isEmpty, err
}

func (storage *PublishedStorage) ReadLink(path string) (string, error) {
	targetPath := pathutil.Join(storage.repository, storage.prefix, path)
	if storage.plusWorkaround {
		targetPath = strings.Replace(targetPath, "+", "%2B", -1)
	}

	props, err := storage.manager.GetItemProps(targetPath)
	if err != nil {
		return "", nil
	}

	for k, v := range props.Properties {
		if k == "SymLink" && len(v) > 0 {
			return v[0], nil
		}
	}

	return "", nil
}
