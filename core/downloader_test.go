package core_test

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gdrive-fast-backup/core"
)

// mockProvider is a minimal StorageProvider for downloader tests.
type mockProvider struct {
	downloadFn func(ctx context.Context, file core.FileNode, dest string, resumeFrom int64) error
	exportFn   func(ctx context.Context, file core.FileNode, mimeType string, dest string) error
}

func (m *mockProvider) ListFolder(_ context.Context, _ string) ([]core.FileNode, error) {
	return nil, nil
}
func (m *mockProvider) DownloadFile(ctx context.Context, file core.FileNode, dest string, resumeFrom int64) error {
	if m.downloadFn != nil {
		return m.downloadFn(ctx, file, dest, resumeFrom)
	}
	return os.WriteFile(dest, []byte("data"), 0o644)
}
func (m *mockProvider) ExportFile(ctx context.Context, file core.FileNode, mimeType string, dest string) error {
	if m.exportFn != nil {
		return m.exportFn(ctx, file, mimeType, dest)
	}
	return os.WriteFile(dest, []byte("exported"), 0o644)
}
func (m *mockProvider) GetQuotaInfo(_ context.Context) (*core.QuotaInfo, error) {
	return &core.QuotaInfo{}, nil
}

func TestDownloader_CompletesFiles(t *testing.T) {
	dest := t.TempDir()
	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1", Name: "a.txt"}, LocalPath: filepath.Join(dest, "a.txt")},
		{FileNode: core.FileNode{ID: "f2", Name: "b.txt"}, LocalPath: filepath.Join(dest, "b.txt")},
	}

	dl := core.NewDownloader(&mockProvider{}, nil, core.DownloadOptions{Workers: 2})
	summary, err := dl.Run(context.Background(), entries)
	require.NoError(t, err)

	assert.Equal(t, 2, summary.Completed)
	assert.Equal(t, 0, summary.Skipped)
	assert.Equal(t, 0, summary.Errors)
	assert.FileExists(t, filepath.Join(dest, "a.txt"))
	assert.FileExists(t, filepath.Join(dest, "b.txt"))
}

func TestDownloader_SkipsExistingFiles(t *testing.T) {
	dest := t.TempDir()
	existing := filepath.Join(dest, "existing.txt")
	require.NoError(t, os.WriteFile(existing, []byte("old"), 0o644))

	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1", Name: "existing.txt"}, LocalPath: existing},
	}

	dl := core.NewDownloader(&mockProvider{}, nil, core.DownloadOptions{Workers: 1})
	summary, err := dl.Run(context.Background(), entries)
	require.NoError(t, err)

	assert.Equal(t, 0, summary.Completed)
	assert.Equal(t, 1, summary.Skipped)
}

func TestDownloader_ForceDownloadOverwrites(t *testing.T) {
	dest := t.TempDir()
	existing := filepath.Join(dest, "file.txt")
	require.NoError(t, os.WriteFile(existing, []byte("old"), 0o644))

	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1", Name: "file.txt"}, LocalPath: existing},
	}

	dl := core.NewDownloader(&mockProvider{}, nil, core.DownloadOptions{Workers: 1, ForceDownload: true})
	summary, err := dl.Run(context.Background(), entries)
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Completed)
	assert.Equal(t, 0, summary.Skipped)
}

func TestDownloader_ReportsErrors(t *testing.T) {
	dest := t.TempDir()
	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1", Name: "bad.txt"}, LocalPath: filepath.Join(dest, "bad.txt")},
	}

	provider := &mockProvider{
		downloadFn: func(_ context.Context, _ core.FileNode, _ string, _ int64) error {
			return os.ErrPermission
		},
	}

	dl := core.NewDownloader(provider, nil, core.DownloadOptions{Workers: 1})
	summary, err := dl.Run(context.Background(), entries)
	require.NoError(t, err)

	assert.Equal(t, 0, summary.Completed)
	assert.Equal(t, 1, summary.Errors)
}

func TestDownloader_WorkspaceFileUsesExport(t *testing.T) {
	dest := t.TempDir()
	var exportCalled int32
	entries := []core.ManifestEntry{
		{
			FileNode: core.FileNode{
				ID:          "ws1",
				Name:        "Doc.docx",
				IsWorkspace: true,
				ExportMIME:  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			},
			LocalPath: filepath.Join(dest, "Doc.docx"),
		},
	}

	provider := &mockProvider{
		exportFn: func(_ context.Context, _ core.FileNode, _ string, destPath string) error {
			atomic.AddInt32(&exportCalled, 1)
			return os.WriteFile(destPath, []byte("exported"), 0o644)
		},
	}

	dl := core.NewDownloader(provider, nil, core.DownloadOptions{Workers: 1})
	summary, err := dl.Run(context.Background(), entries)
	require.NoError(t, err)

	assert.Equal(t, 1, summary.Completed)
	assert.Equal(t, int32(1), atomic.LoadInt32(&exportCalled))
}

func TestDownloader_ResumesPartialFile(t *testing.T) {
	dest := t.TempDir()
	filePath := filepath.Join(dest, "big.bin")
	partialPath := filePath + ".gdfb-partial"
	require.NoError(t, os.WriteFile(partialPath, []byte("partial"), 0o644))

	var gotResumeFrom int64
	provider := &mockProvider{
		downloadFn: func(_ context.Context, _ core.FileNode, _ string, resumeFrom int64) error {
			gotResumeFrom = resumeFrom
			return os.WriteFile(filePath, []byte("full"), 0o644)
		},
	}

	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1", Name: "big.bin"}, LocalPath: filePath},
	}

	dl := core.NewDownloader(provider, nil, core.DownloadOptions{Workers: 1})
	_, err := dl.Run(context.Background(), entries)
	require.NoError(t, err)

	assert.Equal(t, int64(7), gotResumeFrom) // len("partial") == 7
}

func TestDownloader_ProgressCallbackFired(t *testing.T) {
	dest := t.TempDir()
	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1", Name: "x.txt"}, LocalPath: filepath.Join(dest, "x.txt")},
	}

	var calls int32
	dl := core.NewDownloader(&mockProvider{}, nil, core.DownloadOptions{
		Workers: 1,
		OnProgress: func(p core.FileProgress) {
			atomic.AddInt32(&calls, 1)
		},
	})
	_, err := dl.Run(context.Background(), entries)
	require.NoError(t, err)
	assert.Greater(t, atomic.LoadInt32(&calls), int32(0))
}

func TestFormatSummary(t *testing.T) {
	s := core.DownloadSummary{Completed: 10, Skipped: 2, Errors: 1}
	assert.Equal(t, "Completed: 10, Skipped: 2, Error: 1", core.FormatSummary(s))
}

func TestDownloader_WorkersClampedToRange(t *testing.T) {
	dest := t.TempDir()
	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1", Name: "a.txt"}, LocalPath: filepath.Join(dest, "a.txt")},
	}

	// workers=0 should be clamped to 1
	dl := core.NewDownloader(&mockProvider{}, nil, core.DownloadOptions{Workers: 0})
	summary, err := dl.Run(context.Background(), entries)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.Completed)
}
