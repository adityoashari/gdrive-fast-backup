package core_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gdrive-fast-backup/core"
)

// ---- CloneFolders ----

func TestCloneFolders_CreatesNewFolders(t *testing.T) {
	dest := t.TempDir()
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "d1", Name: "Documents", IsFolder: true}},
		},
	}

	report, err := core.CloneFolders(tree, dest)
	require.NoError(t, err)

	assert.DirExists(t, filepath.Join(dest, "Documents"))
	assert.Equal(t, 1, report.Created)
	assert.Equal(t, 0, report.Skipped)
}

func TestCloneFolders_SkipsExistingFolders(t *testing.T) {
	dest := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dest, "Documents"), 0755))

	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "d1", Name: "Documents", IsFolder: true}},
		},
	}

	report, err := core.CloneFolders(tree, dest)
	require.NoError(t, err)

	assert.Equal(t, 0, report.Created)
	assert.Equal(t, 1, report.Skipped)
}

func TestCloneFolders_NestedFolders(t *testing.T) {
	dest := t.TempDir()
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
		Children: []*core.TreeNode{
			{
				FileNode: core.FileNode{ID: "d1", Name: "Photos", IsFolder: true},
				Children: []*core.TreeNode{
					{FileNode: core.FileNode{ID: "d2", Name: "2024", IsFolder: true}},
				},
			},
		},
	}

	report, err := core.CloneFolders(tree, dest)
	require.NoError(t, err)

	assert.DirExists(t, filepath.Join(dest, "Photos"))
	assert.DirExists(t, filepath.Join(dest, "Photos", "2024"))
	assert.Equal(t, 2, report.Created)
	assert.Equal(t, 0, report.Skipped)
}

func TestCloneFolders_FilesAreIgnored(t *testing.T) {
	dest := t.TempDir()
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "f1", Name: "photo.jpg", MimeType: "image/jpeg"}},
			{FileNode: core.FileNode{ID: "f2", Name: "notes.txt", MimeType: "text/plain"}},
		},
	}

	report, err := core.CloneFolders(tree, dest)
	require.NoError(t, err)

	assert.Equal(t, 0, report.Created)
	assert.Equal(t, 0, report.Skipped)
}

func TestCloneFolders_MixedCreatedAndSkipped(t *testing.T) {
	dest := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dest, "Documents"), 0755))

	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "d1", Name: "Documents", IsFolder: true}},
			{FileNode: core.FileNode{ID: "d2", Name: "Photos", IsFolder: true}},
			{FileNode: core.FileNode{ID: "d3", Name: "Videos", IsFolder: true}},
		},
	}

	report, err := core.CloneFolders(tree, dest)
	require.NoError(t, err)

	assert.Equal(t, 2, report.Created)
	assert.Equal(t, 1, report.Skipped)
	assert.DirExists(t, filepath.Join(dest, "Photos"))
	assert.DirExists(t, filepath.Join(dest, "Videos"))
}

func TestCloneFolders_EmptyTree(t *testing.T) {
	dest := t.TempDir()
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
	}

	report, err := core.CloneFolders(tree, dest)
	require.NoError(t, err)

	assert.Equal(t, 0, report.Created)
	assert.Equal(t, 0, report.Skipped)
}

func TestCloneFolders_NestedSkipCounts(t *testing.T) {
	dest := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dest, "Photos", "2024"), 0755))

	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
		Children: []*core.TreeNode{
			{
				FileNode: core.FileNode{ID: "d1", Name: "Photos", IsFolder: true},
				Children: []*core.TreeNode{
					{FileNode: core.FileNode{ID: "d2", Name: "2024", IsFolder: true}},
				},
			},
		},
	}

	report, err := core.CloneFolders(tree, dest)
	require.NoError(t, err)

	assert.Equal(t, 0, report.Created)
	assert.Equal(t, 2, report.Skipped)
}
