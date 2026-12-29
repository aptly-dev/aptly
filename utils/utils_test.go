package utils

import (
	"fmt"
	"log"
	"os"
	"testing"

	. "gopkg.in/check.v1"
)

// Launch gocheck tests
func Test(t *testing.T) {
	TestingT(t)
}

type UtilsSuite struct {
	tempfile *os.File
}

var _ = Suite(&UtilsSuite{})

func (s *UtilsSuite) SetUpSuite(c *C) {
	s.tempfile, _ = os.CreateTemp(c.MkDir(), "aptly-test-inaccessible")
	if err := os.Chmod(s.tempfile.Name(), 0000); err != nil {
		log.Fatalln(err)
	}
}

func (s *UtilsSuite) TestDirIsAccessibleNotExist(c *C) {
	c.Check(DirIsAccessible("does/not/exist.invalid"), Equals, nil)
}

func (s *UtilsSuite) TestDirIsAccessibleNotAccessible(c *C) {
	accessible := DirIsAccessible(s.tempfile.Name())
	if accessible == nil {
		c.Fatalf("Test dir should not be accessible: %s", s.tempfile.Name())
	}
	c.Check(accessible.Error(), Equals, fmt.Errorf("'%s' is inaccessible, check access rights", s.tempfile.Name()).Error())
}

func (s *UtilsSuite) TestValidateCommandArg(c *C) {
	for _, value := range []string{
		"EF0F382A1A7B6500",
		"trustedkeys.gpg",
		"/etc/aptly/keyring.gpg",
		"hkp://keyserver.ubuntu.com:80",
		"a-b_c.d",
		"key;(id)$`x`",
	} {
		c.Check(ValidateCommandArg("arg", value), IsNil, Commentf("value %q", value))
	}

	c.Check(ValidateCommandArg("arg", ""), ErrorMatches, "arg must not be empty")
	c.Check(ValidateCommandArg("GpgKeyID", "--import"), ErrorMatches, `GpgKeyID must not start with '-': "--import"`)
	c.Check(ValidateCommandArg("arg", "-u"), ErrorMatches, `arg must not start with '-': "-u"`)
	for _, value := range []string{"key\nid", "key\x00id", "key\tid", "key\x7fid"} {
		c.Check(ValidateCommandArg("arg", value), ErrorMatches, "arg must not contain control characters: .*", Commentf("value %q", value))
	}
}
