// Package utils collects various services: simple operations, compression, etc.
package utils

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// DirIsAccessible verifies that directory exists and is accessible
func DirIsAccessible(filename string) error {
	fileStat, err := os.Stat(filename)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("error checking directory '%s': %s", filename, err)
		}
	} else {
		if fileStat.Mode().Perm() == 0000 || unix.Access(filename, unix.W_OK) != nil {
			return fmt.Errorf("'%s' is inaccessible, check access rights", filename)
		}
	}
	return nil
}

// CreateTempPath creates a temporary file for a logical package filename.
func CreateTempPath(filename string) (string, error) {
	file, err := os.CreateTemp("", filepath.Base(filename))
	if err != nil {
		return "", err
	}

	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}

	return file.Name(), nil
}

// ValidateCommandArg checks a user supplied value which is passed as argument to an external command
// (no shell is involved): it must not be empty, must not start with '-' (would be taken as option)
// and must not contain control characters
func ValidateCommandArg(name, value string) error {
	if value == "" {
		return fmt.Errorf("%s must not be empty", name)
	}
	if strings.HasPrefix(value, "-") {
		return fmt.Errorf("%s must not start with '-': %q", name, value)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s must not contain control characters: %q", name, value)
		}
	}
	return nil
}

// SanitizePath removes leading '/', remove '..', '$' and '`'
func SanitizePath(path string) (result string) {
	result = strings.Replace(path, "..", "", -1)
	result = strings.Replace(result, "$", "", -1)
	result = strings.Replace(result, "`", "", -1)
	result = strings.TrimLeft(result, "/")
	return
}
