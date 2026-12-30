package utils

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	. "gopkg.in/check.v1"
	yaml "gopkg.in/yaml.v3"
)

type ConfigSuite struct {
	config ConfigStructure
}

var _ = Suite(&ConfigSuite{})

func (s *ConfigSuite) TestLoadConfig(c *C) {
	configname := filepath.Join(c.MkDir(), "aptly.json1")
	f, _ := os.Create(configname)
	_, _ = f.WriteString(configFile)
	_ = f.Close()

	// start with empty config
	s.config = ConfigStructure{}
	var defaults ConfigStructure

	err := LoadConfig(configname, &s.config)
	c.Assert(err, IsNil)
	c.Check(s.config.GetRootDir(), Equals, "/opt/aptly/")
	c.Check(s.config.DownloadConcurrency, Equals, 33)
	c.Check(s.config.DatabaseOpenAttempts, Equals, 33)
	c.Check(s.config.PublishConcurrency, Equals, 3)
	c.Check(s.config.DownloadRetries, Equals, 2)
	c.Check(s.config.UploadRetries, Equals, 5)
	c.Check(s.config.JFrogLogLevel, Equals, "error")
	c.Check(defaults.UploadRetries, Equals, 0)
}

func (s *ConfigSuite) TestLoadDefaultConfigFile(c *C) {
	// the shipped default config has to load as is
	s.config = ConfigStructure{}

	err := LoadConfig(filepath.Join("..", "debian", "aptly.conf"), &s.config)
	c.Assert(err, IsNil)
	c.Check(s.config.JFrogPublishRoots, HasLen, 0)
}

func (s *ConfigSuite) TestDefaultJFrogLogLevel(c *C) {
	c.Check(Config.JFrogLogLevel, Equals, "info")
}

func (s *ConfigSuite) TestLoadConfigJFrogPoolStorage(c *C) {
	configname := filepath.Join(c.MkDir(), "aptly-jfrog.json")
	f, _ := os.Create(configname)
	_, _ = f.WriteString(configFileJFrogJSON)
	_ = f.Close()

	// start with empty config
	s.config = ConfigStructure{}

	err := LoadConfig(configname, &s.config)
	c.Assert(err, IsNil)
	c.Check(s.config.JFrogPublishRoots["copy-enabled"].ServerSideCopy, Equals, true)
	c.Check(s.config.JFrogPublishRoots["copy-default"].ServerSideCopy, Equals, false)

	roundTrip := filepath.Join(c.MkDir(), "roundtrip-jfrog.json")
	err = SaveConfig(roundTrip, &s.config)
	c.Assert(err, IsNil)

	encoded, err := os.ReadFile(roundTrip)
	c.Assert(err, IsNil)

	out := string(encoded)
	c.Assert(strings.Contains(out, `"type": "jfrog"`), Equals, true)
	c.Assert(strings.Contains(out, `"repository": "team-debian-aptly-backend"`), Equals, true)
	c.Assert(strings.Contains(out, `"url": "https://artifactory.example/artifactory"`), Equals, true)
	c.Assert(strings.Contains(out, `"user": "testuser"`), Equals, true)
	c.Assert(strings.Contains(out, `"password": "testpass"`), Equals, true)
	c.Assert(strings.Contains(out, `"apiKey": "test-api-key"`), Equals, true)
	c.Assert(strings.Contains(out, `"accessToken": "test-token"`), Equals, true)
	c.Assert(strings.Contains(out, `"prefix": "aptly-pool"`), Equals, true)
	c.Assert(strings.Contains(out, `"serverSideCopy": true`), Equals, true)
}

func (s *ConfigSuite) TestPackagePoolStorageUnmarshalJSONTypes(c *C) {
	pool := PackagePoolStorage{JFrog: &JFrogPoolStorage{Repository: "stale"}}
	c.Assert(json.Unmarshal([]byte(`{"type": "azure", "container": "pool", "accountName": "account"}`), &pool), IsNil)
	c.Check(pool.Azure, DeepEquals, &AzureEndpoint{Container: "pool", AccountName: "account"})
	c.Check(pool.Local, IsNil)
	c.Check(pool.JFrog, IsNil)

	c.Assert(json.Unmarshal([]byte(`{"type": "local", "path": "/srv/pool"}`), &pool), IsNil)
	c.Check(pool.Local, DeepEquals, &LocalPoolStorage{Path: "/srv/pool"})
	c.Check(pool.Azure, IsNil)

	c.Check(json.Unmarshal([]byte(`{"type": "gcs"}`), &pool), ErrorMatches, "unknown pool storage type: gcs")
	c.Check(json.Unmarshal([]byte(`{"type": 1}`), &pool), NotNil)
}

func (s *ConfigSuite) TestPackagePoolStorageUnmarshalYAMLTypes(c *C) {
	pool := PackagePoolStorage{Local: &LocalPoolStorage{Path: "/stale"}}
	c.Assert(yaml.Unmarshal([]byte("type: azure\ncontainer: pool\naccount_name: account\n"), &pool), IsNil)
	c.Check(pool.Azure, DeepEquals, &AzureEndpoint{Container: "pool", AccountName: "account"})
	c.Check(pool.Local, IsNil)
	c.Check(pool.JFrog, IsNil)

	c.Assert(yaml.Unmarshal([]byte("type: local\npath: /srv/pool\n"), &pool), IsNil)
	c.Check(pool.Local, DeepEquals, &LocalPoolStorage{Path: "/srv/pool"})
	c.Check(pool.Azure, IsNil)

	c.Check(yaml.Unmarshal([]byte("type: gcs\n"), &pool), ErrorMatches, "unknown pool storage type: gcs")
	c.Check(yaml.Unmarshal([]byte("type: [azure]\n"), &pool), NotNil)
}

func (s *ConfigSuite) TestPackagePoolStorageMarshal(c *C) {
	encoded, err := json.Marshal(&PackagePoolStorage{Azure: &AzureEndpoint{Container: "pool"}})
	c.Assert(err, IsNil)
	c.Check(strings.Contains(string(encoded), `"type":"azure"`), Equals, true)
	c.Check(strings.Contains(string(encoded), `"container":"pool"`), Equals, true)

	encoded, err = json.Marshal(&PackagePoolStorage{})
	c.Assert(err, IsNil)
	c.Check(string(encoded), Equals, "{}")

	encodedYAML, err := yaml.Marshal(PackagePoolStorage{})
	c.Assert(err, IsNil)
	c.Check(string(encodedYAML), Equals, "{}\n")
}

func (s *ConfigSuite) TestSaveConfig(c *C) {
	configname := filepath.Join(c.MkDir(), "aptly.json2")

	// start with empty config
	s.config = ConfigStructure{}

	s.config.RootDir = "/tmp/aptly"
	s.config.DownloadConcurrency = 5
	s.config.DownloadRetries = 2
	s.config.UploadRetries = 5
	s.config.DatabaseOpenAttempts = 5
	s.config.GpgProvider = "gpg"

	s.config.PackagePoolStorage.Local = &LocalPoolStorage{"/tmp/aptly-pool"}

	s.config.FileSystemPublishRoots = map[string]FileSystemPublishRoot{"test": {
		RootDir: "/opt/aptly-publish"}}

	s.config.JFrogPublishRoots = map[string]JFrogPublishRoot{"test": {
		Repository: "repo",
		URL:        "jfrog.example.com"}}

	s.config.S3PublishRoots = map[string]S3PublishRoot{"test": {
		Region: "us-east-1",
		Bucket: "repo"}}

	s.config.GCSPublishRoots = map[string]GCSPublishRoot{"test": {
		Bucket: "repo"}}

	s.config.SwiftPublishRoots = map[string]SwiftPublishRoot{"test": {
		Container: "repo"}}

	s.config.AzurePublishRoots = map[string]AzureEndpoint{"test": {
		Container: "repo"}}

	s.config.LogLevel = "info"
	s.config.LogFormat = "json"

	err := SaveConfig(configname, &s.config)
	c.Assert(err, IsNil)

	f, _ := os.Open(configname)
	defer func() {
		_ = f.Close()
	}()

	st, _ := f.Stat()
	buf := make([]byte, st.Size())
	_, _ = f.Read(buf)

	c.Check(string(buf), Equals, `{
  "rootDir": "/tmp/aptly",
  "logLevel": "info",
  "logFormat": "json",
  "databaseOpenAttempts": 5,
  "architectures": null,
  "acquireByHashAlgorithms": null,
  "skipLegacyPool": false,
  "dependencyFollowSuggests": false,
  "dependencyFollowRecommends": false,
  "dependencyFollowAllVariants": false,
  "dependencyFollowSource": false,
  "dependencyVerboseResolve": false,
  "ppaDistributorID": "",
  "ppaCodename": "",
  "ppaBaseURL": "",
  "serveInAPIMode": false,
  "enableMetricsEndpoint": false,
  "enableSwaggerEndpoint": false,
  "enablePprofEndpoint": false,
  "AsyncAPI": false,
  "databaseBackend": {
    "type": "",
    "dbPath": "",
    "url": ""
  },
  "downloader": "",
  "downloadConcurrency": 5,
  "downloadSpeedLimit": 0,
  "downloadRetries": 2,
  "uploadRetries": 5,
  "downloadSourcePackages": false,
  "mirrorCredentialsFile": "",
  "gpgProvider": "gpg",
  "gpgDisableSign": false,
  "gpgDisableVerify": false,
  "gpgKeys": null,
  "skipContentsPublishing": false,
  "skipBz2Publishing": false,
  "publishConcurrency": 0,
  "FileSystemPublishEndpoints": {
    "test": {
      "rootDir": "/opt/aptly-publish",
      "linkMethod": "",
      "verifyMethod": ""
    }
  },
  "JFrogPublishEndpoints": {
    "test": {
      "repository": "repo",
      "url": "jfrog.example.com",
      "user": "",
      "password": "",
      "apiKey": "",
      "accessToken": "",
      "prefix": "",
      "plusWorkaround": false,
      "serverSideCopy": false,
      "debug": false
    }
  },
  "S3PublishEndpoints": {
    "test": {
      "region": "us-east-1",
      "bucket": "repo",
      "prefix": "",
      "acl": "",
      "awsAccessKeyID": "",
      "awsSecretAccessKey": "",
      "awsSessionToken": "",
      "endpoint": "",
      "storageClass": "",
      "encryptionMethod": "",
      "plusWorkaround": false,
      "disableMultiDel": false,
      "forceSigV2": false,
      "forceVirtualHostedStyle": false,
      "debug": false
    }
  },
  "GcsPublishEndpoints": {
    "test": {
      "bucket": "repo",
      "prefix": "",
      "credentialsFile": "",
      "serviceAccountJSON": "",
      "project": "",
      "endpoint": "",
      "acl": "",
      "storageClass": "",
      "encryptionKey": "",
      "disableMultiDel": false,
      "debug": false
    }
  },
  "SwiftPublishEndpoints": {
    "test": {
      "container": "repo",
      "prefix": "",
      "osname": "",
      "password": "",
      "tenant": "",
      "tenantid": "",
      "domain": "",
      "domainid": "",
      "tenantdomain": "",
      "tenantdomainid": "",
      "authurl": ""
    }
  },
  "AzurePublishEndpoints": {
    "test": {
      "container": "repo",
      "prefix": "",
      "accountName": "",
      "accountKey": "",
      "endpoint": ""
    }
  },
  "packagePoolStorage": {
    "type": "local",
    "path": "/tmp/aptly-pool"
  }
}`)
}

func (s *ConfigSuite) TestLoadYAMLConfig(c *C) {
	configname := filepath.Join(c.MkDir(), "aptly.yaml1")
	f, _ := os.Create(configname)
	_, _ = f.WriteString(configFileYAML)
	_ = f.Close()

	// start with empty config
	s.config = ConfigStructure{}

  err := LoadConfig(configname, &s.config)
  c.Assert(err, IsNil)
  c.Check(s.config.GetRootDir(), Equals, "/opt/aptly/")
  c.Check(s.config.DownloadConcurrency, Equals, 40)
  c.Check(s.config.DatabaseOpenAttempts, Equals, 10)
  c.Check(s.config.PublishConcurrency, Equals, 2)
  c.Check(s.config.S3PublishRoots["test"].PublishConcurrency, Equals, 8)
  c.Check(s.config.DownloadRetries, Equals, 2)
  c.Check(s.config.UploadRetries, Equals, 5)
  c.Check(s.config.JFrogLogLevel, Equals, "debug")
}

func (s *ConfigSuite) TestLoadYAMLConfigJFrogPoolStorage(c *C) {
	configname := filepath.Join(c.MkDir(), "aptly-jfrog.yaml")
	f, _ := os.Create(configname)
	_, _ = f.WriteString(configFileYAMLJFrog)
	_ = f.Close()

	// start with empty config
	s.config = ConfigStructure{}

	err := LoadConfig(configname, &s.config)
	c.Assert(err, IsNil)
	c.Check(s.config.JFrogPublishRoots["copy-enabled"].ServerSideCopy, Equals, true)
	c.Check(s.config.JFrogPublishRoots["copy-default"].ServerSideCopy, Equals, false)

	roundTrip := filepath.Join(c.MkDir(), "roundtrip-jfrog.yaml")
	err = SaveConfigYAML(roundTrip, &s.config)
	c.Assert(err, IsNil)

	encoded, err := os.ReadFile(roundTrip)
	c.Assert(err, IsNil)

	out := string(encoded)
	c.Assert(strings.Contains(out, "type: jfrog\n"), Equals, true)
	c.Assert(strings.Contains(out, "repository: team-debian-aptly-backend\n"), Equals, true)
	c.Assert(strings.Contains(out, "url: https://artifactory.example/artifactory\n"), Equals, true)
	c.Assert(strings.Contains(out, "user: testuser\n"), Equals, true)
	c.Assert(strings.Contains(out, "password: testpass\n"), Equals, true)
	c.Assert(strings.Contains(out, "api_key: test-api-key\n"), Equals, true)
	c.Assert(strings.Contains(out, "access_token: test-token\n"), Equals, true)
	c.Assert(strings.Contains(out, "prefix: aptly-pool\n"), Equals, true)
	c.Assert(strings.Contains(out, "server_side_copy: true\n"), Equals, true)
}

func (s *ConfigSuite) TestLoadYAMLErrorConfig(c *C) {
	configname := filepath.Join(c.MkDir(), "aptly.yaml2")
	f, _ := os.Create(configname)
	_, _ = f.WriteString(configFileYAMLError)
	_ = f.Close()

	// start with empty config
	s.config = ConfigStructure{}

	err := LoadConfig(configname, &s.config)
	c.Assert(err.Error(), Equals, "invalid yaml (unknown pool storage type: invalid) or json (invalid character 'p' looking for beginning of value)")
}

func (s *ConfigSuite) TestSaveYAMLConfig(c *C) {
	configname := filepath.Join(c.MkDir(), "aptly.yaml3")
	f, _ := os.Create(configname)
	_, _ = f.WriteString(configFileYAML)
	_ = f.Close()

	// start with empty config
	s.config = ConfigStructure{}

	err := LoadConfig(configname, &s.config)
	c.Assert(err, IsNil)

	err = SaveConfigYAML(configname, &s.config)
	c.Assert(err, IsNil)

	f, _ = os.Open(configname)
	defer func() {
		_ = f.Close()
	}()

	st, _ := f.Stat()
	buf := make([]byte, st.Size())
	_, _ = f.Read(buf)

	c.Check(string(buf), Equals, configFileYAML)
}

func (s *ConfigSuite) TestSaveYAML2Config(c *C) {
	// start with empty config
	s.config = ConfigStructure{}

	s.config.PackagePoolStorage.Local = &LocalPoolStorage{"/tmp/aptly-pool"}
	s.config.PackagePoolStorage.Azure = nil

	configname := filepath.Join(c.MkDir(), "aptly.yaml4")
	err := SaveConfigYAML(configname, &s.config)
	c.Assert(err, IsNil)

	f, _ := os.Open(configname)
	defer func() {
		_ = f.Close()
	}()

	st, _ := f.Stat()
	buf := make([]byte, st.Size())
	_, _ = f.Read(buf)

	c.Check(string(buf), Equals, ""+
		"root_dir: \"\"\n"+
		"log_level: \"\"\n"+
		"log_format: \"\"\n"+
		"database_open_attempts: 0\n"+
		"architectures: []\n"+
		"acquire_by_hash_algorithms: []\n"+
		"skip_legacy_pool: false\n"+
		"dep_follow_suggests: false\n"+
		"dep_follow_recommends: false\n"+
		"dep_follow_all_variants: false\n"+
		"dep_follow_source: false\n"+
		"dep_verboseresolve: false\n"+
		"ppa_distributor_id: \"\"\n"+
		"ppa_codename: \"\"\n"+
		"ppa_baseurl: \"\"\n"+
		"serve_in_api_mode: false\n"+
		"enable_metrics_endpoint: false\n"+
		"enable_swagger_endpoint: false\n"+
		"enable_pprof_endpoint: false\n"+
		"async_api: false\n"+
		"database_backend:\n"+
		"    type: \"\"\n"+
		"    db_path: \"\"\n"+
		"    url: \"\"\n"+
		"downloader: \"\"\n"+
		"download_concurrency: 0\n"+
		"download_limit: 0\n"+
		"download_retries: 0\n"+
		"upload_retries: 0\n"+
		"download_sourcepackages: false\n"+
		"mirror_credentials_file: \"\"\n"+
		"gpg_provider: \"\"\n"+
		"gpg_disable_sign: false\n"+
		"gpg_disable_verify: false\n"+
		"gpg_keys: []\n"+
		"skip_contents_publishing: false\n"+
		"skip_bz2_publishing: false\n"+
		"publish_concurrency: 0\n"+
		"filesystem_publish_endpoints: {}\n"+
		"jfrog_publish_endpoints: {}\n"+
		"s3_publish_endpoints: {}\n"+
		"gcs_publish_endpoints: {}\n"+
		"swift_publish_endpoints: {}\n"+
		"azure_publish_endpoints: {}\n"+
		"packagepool_storage:\n"+
		"    type: local\n"+
		"    path: /tmp/aptly-pool\n")
}

func (s *ConfigSuite) TestLoadEmptyConfig(c *C) {
	configname := filepath.Join(c.MkDir(), "aptly.yaml5")
	f, _ := os.Create(configname)
	_ = f.Close()

	// start with empty config
	s.config = ConfigStructure{}

	err := LoadConfig(configname, &s.config)
	c.Assert(err.Error(), Equals, "invalid yaml (EOF) or json (EOF)")
}

const configFile = `{"rootDir": "/opt/aptly/", "downloadConcurrency": 33, "databaseOpenAttempts": 33, "publishConcurrency": 3, "downloadRetries": 2, "uploadRetries": 5, "jfrogLogLevel": "error"}`
const configFileJFrogJSON = `{
  "rootDir": "/opt/aptly/",
  "JFrogPublishEndpoints": {
    "copy-enabled": {
      "repository": "published",
      "url": "https://artifactory.example/artifactory",
      "serverSideCopy": true
    },
    "copy-default": {
      "repository": "published-default",
      "url": "https://artifactory.example/artifactory"
    }
  },
  "packagePoolStorage": {
    "type": "jfrog",
    "repository": "team-debian-aptly-backend",
    "url": "https://artifactory.example/artifactory",
    "user": "testuser",
    "password": "testpass",
    "apiKey": "test-api-key",
    "accessToken": "test-token",
    "prefix": "aptly-pool"
  }
}`
const configFileYAML = `root_dir: /opt/aptly/
log_level: error
log_format: json
jfrog_log_level: debug
database_open_attempts: 10
architectures:
    - amd64
    - arm64
acquire_by_hash_algorithms: []
skip_legacy_pool: true
dep_follow_suggests: true
dep_follow_recommends: true
dep_follow_all_variants: true
dep_follow_source: true
dep_verboseresolve: true
ppa_distributor_id: Ubuntu
ppa_codename: code
ppa_baseurl: http://ppa.launchpad.net
serve_in_api_mode: true
enable_metrics_endpoint: true
enable_swagger_endpoint: true
enable_pprof_endpoint: false
async_api: true
database_backend:
    type: etcd
    db_path: ""
    url: 127.0.0.1:2379
downloader: grab
download_concurrency: 40
download_limit: 100
download_retries: 2
upload_retries: 5
download_sourcepackages: true
mirror_credentials_file: ""
gpg_provider: gpg
gpg_disable_sign: true
gpg_disable_verify: true
gpg_keys: []
skip_contents_publishing: true
skip_bz2_publishing: true
publish_concurrency: 2
filesystem_publish_endpoints:
    test1:
        root_dir: /opt/srv/aptly_public
        link_method: hardlink
        verify_method: md5
jfrog_publish_endpoints: {}
s3_publish_endpoints:
    test:
        region: us-east-1
        bucket: test-bucket
        prefix: prfx
        acl: public-read
        access_key_id: "2"
        secret_access_key: secret
        session_token: none
        endpoint: endpoint
        storage_class: STANDARD
        encryption_method: AES256
        plus_workaround: true
        disable_multidel: true
        force_sigv2: true
        force_virtualhosted_style: true
        publish_concurrency: 8
        debug: true
gcs_publish_endpoints:
    test:
        bucket: gcs-bucket
        prefix: pre-gcs
        credentials_file: /tmp/creds.json
        service_account_json: '{"type":"service_account"}'
        project: test-project
        endpoint: ""
        acl: public-read
        storage_class: STANDARD
        encryption_key: "12345678901234567890123456789012"
        disable_multidel: true
        debug: true
swift_publish_endpoints:
    test:
        container: c1
        prefix: pre
        username: user
        password: pass
        tenant: t
        tenant_id: "2"
        domain: pop
        domain_id: "1"
        tenant_domain: td
        tenant_domain_id: "3"
        auth_url: http://auth.url
azure_publish_endpoints:
    test:
        container: container1
        prefix: pre2
        account_name: aname
        account_key: akey
        endpoint: https://end.point
packagepool_storage:
    type: azure
    container: test-pool1
    prefix: pre3
    account_name: a name
    account_key: a key
    endpoint: ep
`
const configFileYAMLError = `packagepool_storage:
    type: invalid
`

func (s *ConfigSuite) TestPackagePoolStorageS3JSON(c *C) {
	data := []byte(`{"type": "s3", "region": "us-east-1", "bucket": "aptly-pool", "prefix": "pool", "endpoint": "http://minio:9000"}`)

	var pool PackagePoolStorage
	err := json.Unmarshal(data, &pool)
	c.Assert(err, IsNil)
	c.Assert(pool.S3, NotNil)
	// the s3 discriminator must not leak into the other backends
	c.Check(pool.Local, IsNil)
	c.Check(pool.Azure, IsNil)
	c.Check(pool.S3.Region, Equals, "us-east-1")
	c.Check(pool.S3.Bucket, Equals, "aptly-pool")
	c.Check(pool.S3.Prefix, Equals, "pool")
	c.Check(pool.S3.Endpoint, Equals, "http://minio:9000")

	out, err := json.Marshal(&pool)
	c.Assert(err, IsNil)
	c.Check(string(out), Matches, `.*"type":"s3".*`)
	// prefix and endpoint collide with AzureEndpoint's tags. Embedding both in
	// one wrapper makes encoding/json drop them silently (no error), so assert
	// they survive the round trip.
	c.Check(string(out), Matches, `.*"prefix":"pool".*`)
	c.Check(string(out), Matches, `.*"endpoint":"http://minio:9000".*`)

	var pool2 PackagePoolStorage
	err = json.Unmarshal(out, &pool2)
	c.Assert(err, IsNil)
	c.Assert(pool2.S3, NotNil)
	c.Check(*pool2.S3, DeepEquals, *pool.S3)
}

func (s *ConfigSuite) TestPackagePoolStorageS3YAML(c *C) {
	data := []byte("type: s3\nregion: us-east-1\nbucket: aptly-pool\nprefix: pool\nendpoint: http://minio:9000\n")

	var pool PackagePoolStorage
	err := yaml.Unmarshal(data, &pool)
	c.Assert(err, IsNil)
	c.Assert(pool.S3, NotNil)
	c.Check(pool.Local, IsNil)
	c.Check(pool.Azure, IsNil)
	c.Check(pool.S3.Region, Equals, "us-east-1")
	c.Check(pool.S3.Bucket, Equals, "aptly-pool")
	c.Check(pool.S3.Prefix, Equals, "pool")
	c.Check(pool.S3.Endpoint, Equals, "http://minio:9000")

	// a duplicate `prefix` inline tag makes yaml.v3 panic rather than drop it,
	// so this also guards the shared-wrapper regression
	out, err := yaml.Marshal(pool)
	c.Assert(err, IsNil)
	c.Check(string(out), Matches, "(?s).*type: s3.*")
	c.Check(string(out), Matches, "(?s).*prefix: pool.*")
	c.Check(string(out), Matches, "(?s).*endpoint: http://minio:9000.*")

	var pool2 PackagePoolStorage
	err = yaml.Unmarshal(out, &pool2)
	c.Assert(err, IsNil)
	c.Assert(pool2.S3, NotNil)
	c.Check(*pool2.S3, DeepEquals, *pool.S3)
}

func (s *ConfigSuite) TestWithSecrets(c *C) {
	dir := c.MkDir()
	secretFile := filepath.Join(dir, "secret")
	c.Assert(os.WriteFile(secretFile, []byte("s3cret\n"), 0600), IsNil)

	var config ConfigStructure
	configFile := filepath.Join(dir, "aptly.conf")
	c.Assert(os.WriteFile(configFile, []byte(`
s3_publish_endpoints:
  test:
    bucket: repo
    access_key_id: key
    secret_access_key_file: `+secretFile+`
`), 0600), IsNil)
	c.Assert(LoadConfig(configFile, &config), IsNil)

	params, err := config.S3PublishRoots["test"].WithSecrets()
	c.Assert(err, IsNil)
	c.Check(params.AccessKeyID, Equals, "key")
	c.Check(params.SecretAccessKey, Equals, "s3cret")
	c.Check(config.S3PublishRoots["test"].SecretAccessKey, Equals, "")

	jfrogParams, err := JFrogPublishRoot{AccessTokenFile: secretFile}.WithSecrets()
	c.Assert(err, IsNil)
	c.Check(jfrogParams.AccessToken, Equals, "s3cret")

	_, err = AzureEndpoint{AccountKey: "key", AccountKeyFile: secretFile}.WithSecrets()
	c.Check(err, ErrorMatches, "account_key and account_key_file are both set, use only one")

	_, err = SwiftPublishRoot{PasswordFile: filepath.Join(dir, "missing")}.WithSecrets()
	c.Check(err, ErrorMatches, "unable to read password_file: .*")
}

func (s *ConfigSuite) TestPackagePoolStorageMarshalNil(c *C) {
	// an all-nil pool storage must not panic on the Local dereference
	var pool PackagePoolStorage

	out, err := json.Marshal(&pool)
	c.Assert(err, IsNil)
	c.Check(string(out), Equals, "{}")

	_, err = yaml.Marshal(pool)
	c.Assert(err, IsNil)
}

const configFileYAMLJFrog = `root_dir: /opt/aptly/
jfrog_publish_endpoints:
  copy-enabled:
    repository: published
    url: https://artifactory.example/artifactory
    server_side_copy: true
  copy-default:
    repository: published-default
    url: https://artifactory.example/artifactory
packagepool_storage:
  type: jfrog
  repository: team-debian-aptly-backend
  url: https://artifactory.example/artifactory
  user: testuser
  password: testpass
  api_key: test-api-key
  access_token: test-token
  prefix: aptly-pool
`
