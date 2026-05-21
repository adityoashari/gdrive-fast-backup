package core_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"gdrive-fast-backup/core"
)

func makeTree() *core.TreeNode {
	return &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "My Drive", IsFolder: true},
		Children: []*core.TreeNode{
			{
				FileNode: core.FileNode{ID: "d1", Name: "Documents", IsFolder: true},
				Children: []*core.TreeNode{
					{FileNode: core.FileNode{ID: "f1", Name: "report.pdf", MimeType: "application/pdf", Size: 1024}},
				},
			},
			{FileNode: core.FileNode{ID: "f2", Name: "photo.jpg", MimeType: "image/jpeg", Size: 512}},
			{FileNode: core.FileNode{
				ID:          "f3",
				Name:        "Notes",
				MimeType:    "application/vnd.google-apps.document",
				IsWorkspace: true,
				ExportMIME:  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			}},
		},
	}
}

func TestBuildManifest_FlatStructure(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "My Drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "f1", Name: "a.txt", MimeType: "text/plain"}},
			{FileNode: core.FileNode{ID: "f2", Name: "b.txt", MimeType: "text/plain"}},
		},
	}
	entries := core.BuildManifest(tree, "/dest")
	assert.Len(t, entries, 2)
	assert.Equal(t, filepath.Join("/dest", "a.txt"), entries[0].LocalPath)
	assert.Equal(t, filepath.Join("/dest", "b.txt"), entries[1].LocalPath)
}

func TestBuildManifest_NestedFolders(t *testing.T) {
	entries := core.BuildManifest(makeTree(), "/dest")
	assert.Len(t, entries, 3)

	paths := make(map[string]bool)
	for _, e := range entries {
		paths[e.LocalPath] = true
	}
	assert.True(t, paths[filepath.Join("/dest", "Documents", "report.pdf")])
	assert.True(t, paths[filepath.Join("/dest", "photo.jpg")])
}

func TestBuildManifest_WorkspaceFileGetsExtension(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "My Drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{
				ID:          "ws1",
				Name:        "Budget",
				MimeType:    "application/vnd.google-apps.spreadsheet",
				IsWorkspace: true,
				ExportMIME:  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			}},
		},
	}
	entries := core.BuildManifest(tree, "/dest")
	assert.Len(t, entries, 1)
	assert.Equal(t, filepath.Join("/dest", "Budget.xlsx"), entries[0].LocalPath)
}

func TestBuildManifest_WorkspaceFileAlreadyHasExtension(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "My Drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{
				ID:          "ws2",
				Name:        "Budget.xlsx",
				MimeType:    "application/vnd.google-apps.spreadsheet",
				IsWorkspace: true,
				ExportMIME:  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			}},
		},
	}
	entries := core.BuildManifest(tree, "/dest")
	assert.Len(t, entries, 1)
	assert.Equal(t, filepath.Join("/dest", "Budget.xlsx"), entries[0].LocalPath)
}

func TestBuildManifest_NameCollisionWithFolder(t *testing.T) {
	// A file named "Reports" alongside a folder also named "Reports" → file renamed with fileID.
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "My Drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "folder1", Name: "Reports", IsFolder: true}},
			{FileNode: core.FileNode{ID: "file1", Name: "Reports", MimeType: "text/plain"}},
		},
	}
	entries := core.BuildManifest(tree, "/dest")
	assert.Len(t, entries, 1)
	assert.Equal(t, filepath.Join("/dest", "Reports_file1"), entries[0].LocalPath)
}

func TestBuildManifest_FoldersNotInManifest(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "My Drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "d1", Name: "Folder", IsFolder: true}},
		},
	}
	entries := core.BuildManifest(tree, "/dest")
	assert.Len(t, entries, 0)
}

func TestBuildManifest_DuplicateFileNames(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "My Drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "id1", Name: "report.pdf", MimeType: "application/pdf"}},
			{FileNode: core.FileNode{ID: "id2", Name: "report.pdf", MimeType: "application/pdf"}},
			{FileNode: core.FileNode{ID: "id3", Name: "report.pdf", MimeType: "application/pdf"}},
		},
	}
	entries := core.BuildManifest(tree, "/dest")
	assert.Len(t, entries, 3)

	paths := make(map[string]bool)
	for _, e := range entries {
		paths[e.LocalPath] = true
	}
	assert.True(t, paths[filepath.Join("/dest", "report_id1.pdf")])
	assert.True(t, paths[filepath.Join("/dest", "report_id2.pdf")])
	assert.True(t, paths[filepath.Join("/dest", "report_id3.pdf")])
}

func TestBuildManifest_DuplicateWorkspaceFiles(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "My Drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{
				ID: "s1", Name: "Untitled spreadsheet",
				MimeType: "application/vnd.google-apps.spreadsheet", IsWorkspace: true,
				ExportMIME: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			}},
			{FileNode: core.FileNode{
				ID: "s2", Name: "Untitled spreadsheet",
				MimeType: "application/vnd.google-apps.spreadsheet", IsWorkspace: true,
				ExportMIME: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			}},
			{FileNode: core.FileNode{
				ID: "s3", Name: "Untitled spreadsheet",
				MimeType: "application/vnd.google-apps.spreadsheet", IsWorkspace: true,
				ExportMIME: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			}},
		},
	}
	entries := core.BuildManifest(tree, "/dest")
	assert.Len(t, entries, 3)

	paths := make(map[string]bool)
	for _, e := range entries {
		paths[e.LocalPath] = true
	}
	assert.True(t, paths[filepath.Join("/dest", "Untitled spreadsheet_s1.xlsx")])
	assert.True(t, paths[filepath.Join("/dest", "Untitled spreadsheet_s2.xlsx")])
	assert.True(t, paths[filepath.Join("/dest", "Untitled spreadsheet_s3.xlsx")])
}

func TestBuildManifest_UniqueFilesUnchanged(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "My Drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "f1", Name: "a.pdf", MimeType: "application/pdf"}},
			{FileNode: core.FileNode{ID: "f2", Name: "b.pdf", MimeType: "application/pdf"}},
		},
	}
	entries := core.BuildManifest(tree, "/dest")
	assert.Len(t, entries, 2)
	assert.Equal(t, filepath.Join("/dest", "a.pdf"), entries[0].LocalPath)
	assert.Equal(t, filepath.Join("/dest", "b.pdf"), entries[1].LocalPath)
}

func TestFilterByIDs_FileIDs(t *testing.T) {
	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1", Name: "a.txt"}, LocalPath: "/dest/a.txt"},
		{FileNode: core.FileNode{ID: "f2", Name: "b.txt"}, LocalPath: "/dest/b.txt"},
		{FileNode: core.FileNode{ID: "f3", Name: "c.txt"}, LocalPath: "/dest/c.txt"},
	}
	filtered := core.FilterByIDs(entries, []string{"f1", "f3"}, nil)
	assert.Len(t, filtered, 2)
	assert.Equal(t, "f1", filtered[0].ID)
	assert.Equal(t, "f3", filtered[1].ID)
}

func TestFilterByIDs_FolderIDs(t *testing.T) {
	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1", Name: "a.txt", ParentID: "folder1"}, LocalPath: "/dest/a.txt"},
		{FileNode: core.FileNode{ID: "f2", Name: "b.txt", ParentID: "folder2"}, LocalPath: "/dest/b.txt"},
	}
	filtered := core.FilterByIDs(entries, nil, []string{"folder1"})
	assert.Len(t, filtered, 1)
	assert.Equal(t, "f1", filtered[0].ID)
}

func TestFilterByIDs_EmptyReturnsAll(t *testing.T) {
	entries := []core.ManifestEntry{
		{FileNode: core.FileNode{ID: "f1"}, LocalPath: "/a"},
		{FileNode: core.FileNode{ID: "f2"}, LocalPath: "/b"},
	}
	filtered := core.FilterByIDs(entries, nil, nil)
	assert.Len(t, filtered, 2)
}
