package utils

import (
	"os"
	"path/filepath"
	"strings"

	. "gopkg.in/check.v1"
)

func (s *UtilsSuite) TestCreateTempPathAcceptsNestedFilename(c *C) {
	tempPath, err := CreateTempPath("./netboot/debian-installer/amd64/grub/grub.cfg")
	c.Assert(err, IsNil)
	defer func() { _ = os.Remove(tempPath) }()

	_, err = os.Stat(tempPath)
	c.Assert(err, IsNil)
	c.Assert(filepath.Dir(tempPath), Equals, os.TempDir())
	c.Assert(strings.HasPrefix(filepath.Base(tempPath), "grub.cfg"), Equals, true)
}

func (s *UtilsSuite) TestCreateTempPathFailsWithoutTempDir(c *C) {
	missing := filepath.Join(c.MkDir(), "missing")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		if value, ok := os.LookupEnv(name); ok {
			defer func(name, value string) { _ = os.Setenv(name, value) }(name, value)
		} else {
			defer func(name string) { _ = os.Unsetenv(name) }(name)
		}
		_ = os.Setenv(name, missing)
	}

	tempPath, err := CreateTempPath("package.deb")
	c.Check(tempPath, Equals, "")
	c.Check(err, NotNil)
}
