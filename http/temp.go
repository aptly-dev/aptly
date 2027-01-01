package http

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/aptly-dev/aptly/aptly"
	"github.com/aptly-dev/aptly/utils"
)

// DownloadTemp starts new download to temporary file and returns File
//
// Temporary file would be already removed, so no need to cleanup
func DownloadTemp(ctx context.Context, downloader aptly.Downloader, url string) (*os.File, error) {
	return DownloadTempWithChecksum(ctx, downloader, url, nil, false)
}

// DownloadTempSince is DownloadTemp with If-Modified-Since. A 304 returns
// ErrNotModified and no file.
func DownloadTempSince(ctx context.Context, downloader aptly.Downloader, url string, modifiedSince time.Time) (*os.File, error) {
	return downloadTemp(ctx, downloader, url, nil, false, modifiedSince)
}

// DownloadTempWithChecksum is a DownloadTemp with checksum verification
//
// Temporary file would be already removed, so no need to cleanup
func DownloadTempWithChecksum(ctx context.Context, downloader aptly.Downloader, url string, expected *utils.ChecksumInfo, ignoreMismatch bool) (*os.File, error) {
	return downloadTemp(ctx, downloader, url, expected, ignoreMismatch, time.Time{})
}

func downloadTemp(ctx context.Context, downloader aptly.Downloader, url string, expected *utils.ChecksumInfo, ignoreMismatch bool, modifiedSince time.Time) (*os.File, error) {
	tempdir, err := os.MkdirTemp(os.TempDir(), "aptly")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tempdir) }()

	tempfile := filepath.Join(tempdir, "buffer")

	if expected != nil && downloader.GetProgress() != nil {
		downloader.GetProgress().InitBar(expected.Size, true, aptly.BarMirrorUpdateDownloadIndexes)
		defer downloader.GetProgress().ShutdownBar()
	}

	err = downloader.DownloadWithChecksumSince(ctx, url, tempfile, expected, ignoreMismatch, modifiedSince)
	if err != nil {
		if errors.Is(err, aptly.ErrNotModified) {
			return nil, aptly.ErrNotModified
		}
		return nil, err
	}

	file, err := os.Open(tempfile)
	if err != nil {
		return nil, err
	}

	return file, nil
}
