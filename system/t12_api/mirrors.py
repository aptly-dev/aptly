from api_lib import APITest


class MirrorsAPITestCreateShow(APITest):
    """
    POST /api/mirrors, GET /api/mirrors/:name/packages, GET /api/mirrors/:name/size
    """

    def check(self):
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/security.debian.org/debian-security/',
                       'Architectures': ['amd64'],
                       'Components': ['main'],
                       'Distribution': 'buster/updates'}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 400)
        self.check_equal({
            'error': 'unable to fetch mirror: verification of detached signature failed: exit status 2',
        }, resp.json())

        mirror_desc['IgnoreSignatures'] = True
        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        resp = self.get("/api/mirrors/" + mirror_name)
        self.check_equal(resp.status_code, 200)
        self.check_subset({'Name': mirror_name,
                           'ArchiveRoot': 'http://repo.aptly.info/system-tests/security.debian.org/debian-security/',
                           'Architectures': ['amd64'],
                           'Components': ['main'],
                           'Distribution': 'buster/updates'}, resp.json())

        resp = self.get("/api/mirrors/" + mirror_desc["Name"] + "/packages")
        self.check_equal(resp.status_code, 404)

        # not downloaded yet: no packages
        resp = self.get("/api/mirrors/" + mirror_name + "/size")
        self.check_equal(resp.status_code, 200)
        self.check_equal(resp.json(), {"Packages": 0, "Files": 0, "Size": 0})

        self.check_equal(self.get("/api/mirrors/" + self.random_name() + "/size").status_code, 404)


class MirrorsAPITestCreateUpdate(APITest):
    """
    POST /api/mirrors, PUT /api/mirrors/:name, GET /api/mirrors/:name/packages
    """
    def check(self):
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                       'Distribution': 'wheezy',
                       'Keyrings': ["aptlytest.gpg"],
                       'Architectures': ["amd64"],
                       'Components': ['main']}

        mirror_desc['IgnoreSignatures'] = True
        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        resp = self.get("/api/mirrors/" + mirror_name + "/packages")
        self.check_equal(resp.status_code, 404)

        resp = self.put_task("/api/mirrors/" + mirror_name, json=mirror_desc)
        self.check_task(resp)
        _id = resp.json()['ID']

        resp = self.get("/api/tasks/" + str(_id) + "/detail")
        self.check_equal(resp.status_code, 200)
        self.check_equal(resp.json()['RemainingDownloadSize'], 0)
        self.check_equal(resp.json()['RemainingNumberOfPackages'], 0)

        resp = self.get("/api/mirrors/" + mirror_desc["Name"])
        self.check_equal(resp.status_code, 200)
        self.check_subset({'Name': mirror_desc["Name"],
                           'ArchiveRoot': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                           'Distribution': 'wheezy'}, resp.json())

        resp = self.get("/api/mirrors/" + mirror_desc["Name"] + "/packages")
        self.check_equal(resp.status_code, 200)


class MirrorsAPITestCreateDelete(APITest):
    """
    POST /api/mirrors, DELETE /api/mirrors/:name
    """
    def check(self):
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                       'IgnoreSignatures': True,
                       'Distribution': 'wheezy',
                       'Components': ['main']}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        resp = self.delete_task("/api/mirrors/" + mirror_name)
        self.check_task(resp)


class MirrorsAPITestCreateList(APITest):
    """
    GET /api/mirrors, POST /api/mirrors, GET /api/mirrors
    """
    def check(self):
        resp = self.get("/api/mirrors")
        self.check_equal(resp.status_code, 200)
        count = len(resp.json())

        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                       'IgnoreSignatures': True,
                       'Distribution': 'wheezy',
                       'Components': ['main']}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        resp = self.get("/api/mirrors")
        self.check_equal(resp.status_code, 200)
        self.check_equal(len(resp.json()), count + 1)


class MirrorsAPITestSkipArchitectureCheck(APITest):
    """
    GET /api/mirrors, POST /api/mirrors, GET /api/mirrors

    This tests SkipArchitectureCheck and IgnoreSignatures via API.
    The repo to be mirrored requires the SkipArchitectureCheck and SkipComponentCheck in order to be mirrored.
    """
    def check(self):
        resp = self.get("/api/mirrors")
        self.check_equal(resp.status_code, 200)
        count = len(resp.json())

        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/pkg.duosecurity.com/Debian',
                       'Architectures': ['amd64', 'i386'],
                       'SkipArchitectureCheck': True,
                       'SkipComponentCheck': True,
                       'IgnoreSignatures': True,
                       'Distribution': 'bookworm',
                       'Components': ['main']}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        resp = self.get("/api/mirrors")
        self.check_equal(resp.status_code, 200)
        self.check_equal(len(resp.json()), count + 1)

        mirror_desc = {'Name': mirror_name,
                       'IgnoreSignatures': True}
        resp = self.put_task("/api/mirrors/" + mirror_name, json=mirror_desc)
        self.check_task(resp)


class MirrorsAPITestEdit(APITest):
    """
    POST /api/mirrors/{name} - Edit mirror configuration
    """
    def check(self):
        # Create a mirror first
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                       'IgnoreSignatures': True,
                       'Distribution': 'wheezy',
                       'Components': ['main'],
                       'Architectures': ['amd64']}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        # Test editing basic properties (Filter, FilterWithDeps, Download options)
        edit_params = {
            'Filter': 'varnish',
            'FilterWithDeps': True,
            'DownloadSources': True,
            'DownloadInstaller': False,
            'DownloadUdebs': False
        }

        resp = self.post("/api/mirrors/" + mirror_name, json=edit_params)
        self.check_equal(resp.status_code, 200)
        self.check_subset({
            'Name': mirror_name,
            'Filter': 'varnish',
            'FilterWithDeps': True,
            'DownloadSources': True
        }, resp.json())

        # Verify the changes persisted
        resp = self.get("/api/mirrors/" + mirror_name)
        self.check_equal(resp.status_code, 200)
        self.check_subset({
            'Filter': 'varnish',
            'FilterWithDeps': True,
            'DownloadSources': True
        }, resp.json())

        # Test editing with empty filter to clear it
        edit_params = {'Filter': ''}
        resp = self.post("/api/mirrors/" + mirror_name, json=edit_params)
        self.check_equal(resp.status_code, 200)
        self.check_equal(resp.json()['Filter'], '')


class MirrorsAPITestEditNotFound(APITest):
    """
    POST /api/mirrors/{name} - Edit non-existent mirror
    """
    def check(self):
        resp = self.post("/api/mirrors/non-existent-mirror", json={'Filter': 'test'})
        self.check_equal(resp.status_code, 404)
        self.check_in('unable to edit', resp.json()['error'])


class MirrorsAPITestEditArchitectures(APITest):
    """
    POST /api/mirrors/{name} - Edit mirror architectures (triggers fetch)
    """
    def check(self):
        # Create a mirror
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/security.debian.org/debian-security/',
                       'IgnoreSignatures': True,
                       'Distribution': 'buster/updates',
                       'Components': ['main'],
                       'Architectures': ['amd64']}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        # Edit architectures (should trigger a fetch)
        edit_params = {
            'Architectures': ['amd64', 'i386'],
            'IgnoreSignatures': True
        }

        resp = self.post("/api/mirrors/" + mirror_name, json=edit_params)
        self.check_equal(resp.status_code, 200)

        # Verify architectures were updated
        resp = self.get("/api/mirrors/" + mirror_name)
        self.check_equal(resp.status_code, 200)
        architectures = resp.json()['Architectures']
        self.check_equal(sorted(architectures), ['amd64', 'i386'])


class MirrorsAPITestEditArchiveURL(APITest):
    """
    POST /api/mirrors/{name} - Edit mirror archive URL (triggers fetch)
    """
    def check(self):
        # Create a mirror
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/ftp.ru.debian.org/debian',
                       'IgnoreSignatures': True,
                       'Distribution': 'bookworm',
                       'Components': ['main'],
                       'Architectures': ['amd64']}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        # Edit archive URL (should trigger a fetch)
        edit_params = {
            'ArchiveURL': 'http://repo.aptly.info/system-tests/ftp.ch.debian.org/debian',
            'IgnoreSignatures': True
        }

        resp = self.post("/api/mirrors/" + mirror_name, json=edit_params)
        self.check_equal(resp.status_code, 200)

        # Verify URL was updated
        resp = self.get("/api/mirrors/" + mirror_name)
        self.check_equal(resp.status_code, 200)
        self.check_equal(resp.json()['ArchiveRoot'], 'http://repo.aptly.info/system-tests/ftp.ch.debian.org/debian/')


class MirrorsAPITestRename(APITest):
    """
    PUT /api/mirrors/:name - Rename mirror via update endpoint
    """
    def check(self):
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                       'IgnoreSignatures': True,
                       'Distribution': 'wheezy',
                       'Components': ['main'],
                       'Architectures': ['amd64']}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        # Rename the mirror via PUT
        new_name = self.random_name()
        resp = self.put_task("/api/mirrors/" + mirror_name, json={'Name': new_name, 'IgnoreSignatures': True})
        self.check_task(resp)

        # Old name should no longer exist
        resp = self.get("/api/mirrors/" + mirror_name)
        self.check_equal(resp.status_code, 404)

        # New name should exist with correct data
        resp = self.get("/api/mirrors/" + new_name)
        self.check_equal(resp.status_code, 200)
        self.check_subset({'Name': new_name,
                           'ArchiveRoot': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                           'Distribution': 'wheezy'}, resp.json())


class MirrorsAPITestRenameConflict(APITest):
    """
    PUT /api/mirrors/:name - Rename mirror to an already existing name should fail with 409
    """
    def check(self):
        mirror_name_a = self.random_name()
        mirror_name_b = self.random_name()

        mirror_desc_a = {'Name': mirror_name_a,
                         'ArchiveURL': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                         'IgnoreSignatures': True,
                         'Distribution': 'wheezy',
                         'Components': ['main'],
                         'Architectures': ['amd64']}

        mirror_desc_b = {'Name': mirror_name_b,
                         'ArchiveURL': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                         'IgnoreSignatures': True,
                         'Distribution': 'wheezy',
                         'Components': ['main'],
                         'Architectures': ['amd64']}

        resp = self.post("/api/mirrors", json=mirror_desc_a)
        self.check_equal(resp.status_code, 201)

        resp = self.post("/api/mirrors", json=mirror_desc_b)
        self.check_equal(resp.status_code, 201)

        # Try to rename mirror A to mirror B's name — should fail with 409
        resp = self.put("/api/mirrors/" + mirror_name_a, json={'Name': mirror_name_b, 'IgnoreSignatures': True})
        self.check_equal(resp.status_code, 409)
        self.check_in('unable to rename', resp.json()['error'])

        # Mirror A should still exist under its original name
        resp = self.get("/api/mirrors/" + mirror_name_a)
        self.check_equal(resp.status_code, 200)
        self.check_subset({'Name': mirror_name_a}, resp.json())


class MirrorsAPITestEditFlatMirrorUdebs(APITest):
    """
    POST /api/mirrors/{name} - Edit flat mirror with udebs (should fail)
    """
    def check(self):
        # Create a flat mirror
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/cloud.r-project.org/bin/linux/debian/bullseye-cran40/',
                       'IgnoreSignatures': True,
                       'Architectures': ['amd64']}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        # Try to enable udebs on a flat mirror (should fail)
        edit_params = {'DownloadUdebs': True}

        resp = self.post("/api/mirrors/" + mirror_name, json=edit_params)
        self.check_equal(resp.status_code, 400)
        self.check_in("flat mirrors don't support udebs", resp.json()['error'])


class MirrorsAPITestUpdateMaxVersions(APITest):
    """
    PUT /api/mirrors/:name with MaxVersions and LatestOnly
    """
    def check(self):
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                       'Distribution': 'wheezy',
                       'Architectures': ["amd64"],
                       'Components': ['main'],
                       'IgnoreSignatures': True}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        def versions_per_package():
            resp = self.get("/api/mirrors/" + mirror_name + "/packages")
            self.check_equal(resp.status_code, 200)
            versions = {}
            for key in resp.json():
                arch, name, version = key.split(" ")[:3]
                versions.setdefault((arch, name), []).append(version)
            return versions

        resp = self.put("/api/mirrors/" + mirror_name, json={'IgnoreSignatures': True, 'MaxVersions': -1})
        self.check_equal(resp.status_code, 400)
        self.check_in("MaxVersions should be a positive number", resp.json()['error'])

        resp = self.put_task("/api/mirrors/" + mirror_name, json={'IgnoreSignatures': True, 'MaxVersions': 2})
        self.check_task(resp)

        versions = versions_per_package()
        self.check_equal(sorted(versions[("Pamd64", "varnish")]), ["3.0.6-1~wheezy", "3.0.7-1~wheezy"])
        self.check_equal(max(len(v) for v in versions.values()), 2)

        resp = self.put_task("/api/mirrors/" + mirror_name, json={'IgnoreSignatures': True, 'LatestOnly': True})
        self.check_task(resp)

        versions = versions_per_package()
        self.check_equal(versions[("Pamd64", "varnish")], ["3.0.7-1~wheezy"])
        self.check_equal(max(len(v) for v in versions.values()), 1)


class MirrorsAPITestADryRunUpdate(APITest):
    """
    PUT /api/mirrors/:name with DryRun

    The API tests share one pool and run in name order. The name makes this test
    run before the other mirror tests download the same packages, so the dry run
    finds files to download.
    """
    def check(self):
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/packagecloud.io/varnishcache/varnish30/debian/',
                       'Distribution': 'wheezy',
                       'Architectures': ["amd64"],
                       'Components': ['main'],
                       'IgnoreSignatures': True}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        resp = self.put("/api/mirrors/" + mirror_name, json={'IgnoreSignatures': True, 'DryRun': True})
        self.check_equal(resp.status_code, 200)
        stats = resp.json()
        # the test mirror has 30 amd64 and all packages, each with its own file
        self.check_equal(stats, {'TotalNumberOfPackages': 30,
                                 'TotalDownloadSize': 11734532,
                                 'RemainingNumberOfPackages': 30,
                                 'RemainingDownloadSize': 11734532})

        resp = self.put_task("/api/mirrors/" + mirror_name, json={'IgnoreSignatures': True, 'DryRun': True})
        self.check_task(resp)
        _id = resp.json()['ID']
        self.check_equal(self.get("/api/tasks/" + str(_id) + "/detail").json(), stats)
        self.check_equal(self.get("/api/tasks/" + str(_id) + "/return_value").json()['Value'], stats)

        resp = self.get("/api/mirrors/" + mirror_name + "/packages")
        self.check_equal(resp.status_code, 404)
        self.check_in("hasn't been downloaded yet", resp.json()['error'])

        resp = self.put_task("/api/mirrors/" + mirror_name, json={'IgnoreSignatures': True})
        self.check_task(resp)
        detail = self.get("/api/tasks/" + str(resp.json()['ID']) + "/detail").json()
        self.check_equal(detail, {'TotalNumberOfPackages': 30,
                                  'TotalDownloadSize': 11734532,
                                  'RemainingNumberOfPackages': 0,
                                  'RemainingDownloadSize': 0})

        # all files are in the pool now, nothing left to download
        resp = self.put("/api/mirrors/" + mirror_name, json={'IgnoreSignatures': True, 'DryRun': True})
        self.check_equal(resp.status_code, 200)
        self.check_equal(resp.json(), {'TotalNumberOfPackages': 0,
                                       'TotalDownloadSize': 0,
                                       'RemainingNumberOfPackages': 0,
                                       'RemainingDownloadSize': 0})


class MirrorsAPITestUpdateSHA512Only(APITest):
    """
    PUT /api/mirrors/:name twice: packages indexed by SHA512 only are not downloaded again
    """
    def check(self):
        mirror_name = self.random_name()
        mirror_desc = {'Name': mirror_name,
                       'ArchiveURL': 'http://repo.aptly.info/system-tests/test_release_sha512',
                       'Distribution': 'hardy',
                       'Components': ['main'],
                       'IgnoreSignatures': True}

        resp = self.post("/api/mirrors", json=mirror_desc)
        self.check_equal(resp.status_code, 201)

        resp = self.put_task("/api/mirrors/" + mirror_name, json={'IgnoreSignatures': True})
        self.check_task(resp)
        detail = self.get("/api/tasks/" + str(resp.json()['ID']) + "/detail").json()
        self.check_equal(detail, {'TotalNumberOfPackages': 1,
                                  'TotalDownloadSize': 30,
                                  'RemainingNumberOfPackages': 0,
                                  'RemainingDownloadSize': 0})

        # the file is in the pool, it is found again and not downloaded
        resp = self.put_task("/api/mirrors/" + mirror_name, json={'IgnoreSignatures': True})
        self.check_task(resp)
        detail = self.get("/api/tasks/" + str(resp.json()['ID']) + "/detail").json()
        self.check_equal(detail, {'TotalNumberOfPackages': 0,
                                  'TotalDownloadSize': 0,
                                  'RemainingNumberOfPackages': 0,
                                  'RemainingDownloadSize': 0})
