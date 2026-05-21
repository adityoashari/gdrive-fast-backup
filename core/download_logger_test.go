package core_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gdrive-fast-backup/core"
)

func TestNewDownloadLogger_CreatesDirectory(t *testing.T) {
	base := t.TempDir()
	logger, err := core.NewDownloadLogger(base)
	require.NoError(t, err)
	defer logger.Close()

	assert.DirExists(t, logger.Dir)
}

func TestNewDownloadLogger_CreatesThreeLogFiles(t *testing.T) {
	base := t.TempDir()
	logger, err := core.NewDownloadLogger(base)
	require.NoError(t, err)
	defer logger.Close()

	entries, err := os.ReadDir(logger.Dir)
	require.NoError(t, err)

	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}

	hasPrefix := func(prefix string) bool {
		for _, n := range names {
			if strings.HasPrefix(n, prefix) {
				return true
			}
		}
		return false
	}
	assert.True(t, hasPrefix("completed_"), "missing completed log")
	assert.True(t, hasPrefix("error_"), "missing error log")
	assert.True(t, hasPrefix("skipped_"), "missing skipped log")
}

func TestDownloadLogger_LogCompleted_WritesEntry(t *testing.T) {
	base := t.TempDir()
	logger, err := core.NewDownloadLogger(base)
	require.NoError(t, err)
	defer logger.Close()

	entry := core.ManifestEntry{
		FileNode:  core.FileNode{ID: "abc", MimeType: "text/plain", Name: "file.txt"},
		LocalPath: "/dest/file.txt",
	}
	logger.LogCompleted(entry)
	logger.Close()

	content := readFirstLog(t, logger.Dir, "completed_")
	assert.Contains(t, content, "fileId:abc")
	assert.Contains(t, content, "mimeType:text/plain")
	assert.Contains(t, content, "filename:file.txt")
	assert.Contains(t, content, "filepath:/dest/file.txt")
	assert.NotContains(t, content, "error:")
}

func TestDownloadLogger_LogError_WritesEntry(t *testing.T) {
	base := t.TempDir()
	logger, err := core.NewDownloadLogger(base)
	require.NoError(t, err)
	defer logger.Close()

	entry := core.ManifestEntry{
		FileNode:  core.FileNode{ID: "e1", MimeType: "application/pdf", Name: "report.pdf"},
		LocalPath: "/dest/report.pdf",
	}
	logger.LogError(entry, os.ErrPermission)
	logger.Close()

	content := readFirstLog(t, logger.Dir, "error_")
	assert.Contains(t, content, "fileId:e1")
	assert.Contains(t, content, "error:permission denied")
}

func TestDownloadLogger_LogSkipped_WritesEntry(t *testing.T) {
	base := t.TempDir()
	logger, err := core.NewDownloadLogger(base)
	require.NoError(t, err)
	defer logger.Close()

	entry := core.ManifestEntry{
		FileNode:  core.FileNode{ID: "s1", Name: "skip.jpg"},
		LocalPath: "/dest/skip.jpg",
	}
	logger.LogSkipped(entry, "already exists")
	logger.Close()

	content := readFirstLog(t, logger.Dir, "skipped_")
	assert.Contains(t, content, "fileId:s1")
	assert.Contains(t, content, "reason:already exists")
	assert.NotContains(t, content, "error:")
}

// readFirstLog finds the first file in dir whose name starts with prefix and returns its content.
func readFirstLog(t *testing.T, dir, prefix string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			data, readErr := os.ReadFile(filepath.Join(dir, e.Name()))
			require.NoError(t, readErr)
			return string(data)
		}
	}
	t.Fatalf("no log file with prefix %q in %s", prefix, dir)
	return ""
}
