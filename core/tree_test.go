package core_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gdrive-fast-backup/core"
)

// ---- Test helpers ----

// mockLister is an in-memory Lister for tree tests.
type mockLister struct {
	data    map[string][]core.FileNode
	listErr error
}

func (m *mockLister) ListFolder(_ context.Context, folderID string) ([]core.FileNode, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	return m.data[folderID], nil
}

// buildTestTree returns a fixed tree for rendering tests:
//
//	my-drive/
//	├── Documents/
//	│   ├── report.pdf
//	│   └── notes.txt
//	└── video.mp4
func buildTestTree() *core.TreeNode {
	return &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", MimeType: "application/vnd.google-apps.folder", IsFolder: true},
		Children: []*core.TreeNode{
			{
				FileNode: core.FileNode{ID: "d1", Name: "Documents", MimeType: "application/vnd.google-apps.folder", IsFolder: true},
				Children: []*core.TreeNode{
					{FileNode: core.FileNode{ID: "f1", Name: "report.pdf", MimeType: "application/pdf"}},
					{FileNode: core.FileNode{ID: "f2", Name: "notes.txt", MimeType: "text/plain"}},
				},
			},
			{FileNode: core.FileNode{ID: "f3", Name: "video.mp4", MimeType: "video/mp4"}},
		},
	}
}

// ---- BuildTreeFromLister ----

func TestBuildTreeFromLister_FlatStructure(t *testing.T) {
	lister := &mockLister{
		data: map[string][]core.FileNode{
			"root": {
				{ID: "f1", Name: "photo.jpg", MimeType: "image/jpeg"},
				{ID: "f2", Name: "notes.txt", MimeType: "text/plain"},
			},
		},
	}

	tree, err := core.BuildTreeFromLister(context.Background(), lister, "root", "my-drive")
	require.NoError(t, err)
	assert.Equal(t, "my-drive", tree.Name)
	assert.True(t, tree.IsFolder)
	require.Len(t, tree.Children, 2)
	assert.Equal(t, "photo.jpg", tree.Children[0].Name)
	assert.Equal(t, "notes.txt", tree.Children[1].Name)
}

func TestBuildTreeFromLister_NestedFolders(t *testing.T) {
	lister := &mockLister{
		data: map[string][]core.FileNode{
			"root": {
				{ID: "d1", Name: "Documents", MimeType: "application/vnd.google-apps.folder", IsFolder: true},
				{ID: "f1", Name: "video.mp4", MimeType: "video/mp4"},
			},
			"d1": {
				{ID: "f2", Name: "report.pdf", MimeType: "application/pdf"},
				{ID: "f3", Name: "notes.txt", MimeType: "text/plain"},
			},
		},
	}

	tree, err := core.BuildTreeFromLister(context.Background(), lister, "root", "my-drive")
	require.NoError(t, err)
	assert.Equal(t, "my-drive", tree.Name)
	require.Len(t, tree.Children, 2)

	docs := tree.Children[0]
	assert.Equal(t, "Documents", docs.Name)
	assert.True(t, docs.IsFolder)
	require.Len(t, docs.Children, 2)
	assert.Equal(t, "report.pdf", docs.Children[0].Name)
	assert.Equal(t, "notes.txt", docs.Children[1].Name)

	vid := tree.Children[1]
	assert.Equal(t, "video.mp4", vid.Name)
	assert.False(t, vid.IsFolder)
}

func TestBuildTreeFromLister_EmptyDrive(t *testing.T) {
	lister := &mockLister{data: map[string][]core.FileNode{"root": {}}}

	tree, err := core.BuildTreeFromLister(context.Background(), lister, "root", "my-drive")
	require.NoError(t, err)
	assert.Empty(t, tree.Children)
}

func TestBuildTreeFromLister_ListerError(t *testing.T) {
	lister := &mockLister{listErr: errors.New("API unavailable")}

	_, err := core.BuildTreeFromLister(context.Background(), lister, "root", "my-drive")
	assert.ErrorContains(t, err, "API unavailable")
}

func TestBuildTreeFromLister_ListerErrorOnNestedFolder(t *testing.T) {
	calls := 0
	customLister := &errOnSecondCallLister{
		data: map[string][]core.FileNode{
			"root": {
				{ID: "d1", Name: "Sub", IsFolder: true},
			},
			"d1": nil,
		},
		failOn: "d1",
	}

	_, err := core.BuildTreeFromLister(context.Background(), customLister, "root", "my-drive")
	assert.ErrorContains(t, err, "d1-error")
	_ = calls
}

// errOnSecondCallLister returns an error when listing the specified folder ID.
type errOnSecondCallLister struct {
	data   map[string][]core.FileNode
	failOn string
}

func (e *errOnSecondCallLister) ListFolder(_ context.Context, folderID string) ([]core.FileNode, error) {
	if folderID == e.failOn {
		return nil, errors.New("d1-error")
	}
	return e.data[folderID], nil
}

// ---- PrintTree ----

func TestPrintTree_RootLine(t *testing.T) {
	tree := buildTestTree()
	var buf bytes.Buffer
	core.PrintTree(&buf, tree)
	assert.Contains(t, buf.String(), "my-drive/")
}

func TestPrintTree_DirectChildConnectors(t *testing.T) {
	tree := buildTestTree()
	var buf bytes.Buffer
	core.PrintTree(&buf, tree)
	out := buf.String()

	assert.Contains(t, out, "├── Documents/")
	assert.Contains(t, out, "└── video.mp4")
}

func TestPrintTree_NestedChildConnectors(t *testing.T) {
	tree := buildTestTree()
	var buf bytes.Buffer
	core.PrintTree(&buf, tree)
	out := buf.String()

	assert.Contains(t, out, "│   ├── report.pdf")
	assert.Contains(t, out, "│   └── notes.txt")
}

func TestPrintTree_FileHasNoTrailingSlash(t *testing.T) {
	tree := buildTestTree()
	var buf bytes.Buffer
	core.PrintTree(&buf, tree)
	for line := range strings.SplitSeq(buf.String(), "\n") {
		if strings.Contains(line, "video.mp4") {
			assert.False(t, strings.HasSuffix(strings.TrimSpace(line), "/"),
				"file entry must not have a trailing slash")
		}
	}
}

func TestPrintTree_FolderHasTrailingSlash(t *testing.T) {
	tree := buildTestTree()
	var buf bytes.Buffer
	core.PrintTree(&buf, tree)
	for line := range strings.SplitSeq(buf.String(), "\n") {
		if strings.Contains(line, "Documents") {
			assert.True(t, strings.Contains(line, "Documents/"),
				"folder entry must have a trailing slash")
		}
	}
}

func TestPrintTree_SingleFile(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
		Children: []*core.TreeNode{
			{FileNode: core.FileNode{ID: "f1", Name: "only.txt", MimeType: "text/plain"}},
		},
	}
	var buf bytes.Buffer
	core.PrintTree(&buf, tree)
	out := buf.String()
	assert.Contains(t, out, "my-drive/")
	// Single child uses the last-child connector.
	assert.Contains(t, out, "└── only.txt")
}

// ---- WriteNDJSON ----

func TestWriteNDJSON_RootRecord(t *testing.T) {
	tree := buildTestTree()
	var buf bytes.Buffer
	require.NoError(t, core.WriteNDJSON(&buf, tree, 0, "", false))

	lines := nonEmptyLines(buf.String())
	require.NotEmpty(t, lines)

	first := lines[0]
	assert.Contains(t, first, `"type":"directory"`)
	assert.Contains(t, first, `"mime":"application/vnd.google-apps.folder"`)
	assert.Contains(t, first, `"name":"my-drive"`)
	assert.Contains(t, first, `"id":"root"`)
	assert.Contains(t, first, `"depth":0`)
	assert.NotContains(t, first, `"parent"`, "root has no parent")
}

func TestWriteNDJSON_ChildRecord(t *testing.T) {
	tree := buildTestTree()
	var buf bytes.Buffer
	require.NoError(t, core.WriteNDJSON(&buf, tree, 0, "", false))

	lines := nonEmptyLines(buf.String())
	// lines[1] is Documents, lines[2] is report.pdf, lines[3] notes.txt, lines[4] video.mp4
	require.True(t, len(lines) >= 5)

	docLine := lines[1]
	assert.Contains(t, docLine, `"type":"directory"`)
	assert.Contains(t, docLine, `"depth":1`)
	assert.Contains(t, docLine, `"parent":"root"`)
}

func TestWriteNDJSON_FileRecord(t *testing.T) {
	tree := buildTestTree()
	var buf bytes.Buffer
	require.NoError(t, core.WriteNDJSON(&buf, tree, 0, "", false))

	lines := nonEmptyLines(buf.String())
	// video.mp4 is at depth 1 and is the last line
	last := lines[len(lines)-1]
	assert.Contains(t, last, `"type":"file"`)
	assert.Contains(t, last, `"name":"video.mp4"`)
	assert.Contains(t, last, `"depth":1`)
}

func TestWriteNDJSON_TotalLineCount(t *testing.T) {
	tree := buildTestTree()
	var buf bytes.Buffer
	require.NoError(t, core.WriteNDJSON(&buf, tree, 0, "", false))

	// root + Documents + report.pdf + notes.txt + video.mp4 = 5
	assert.Equal(t, 5, len(nonEmptyLines(buf.String())))
}

func TestWriteNDJSON_Pretty_HasIndentation(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
	}
	var buf bytes.Buffer
	require.NoError(t, core.WriteNDJSON(&buf, tree, 0, "", true))
	assert.Contains(t, buf.String(), "  ", "pretty output must contain indentation")
}

func TestWriteNDJSON_Compact_NoIndentation(t *testing.T) {
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
	}
	var buf bytes.Buffer
	require.NoError(t, core.WriteNDJSON(&buf, tree, 0, "", false))
	line := strings.TrimSpace(buf.String())
	assert.True(t, strings.HasPrefix(line, "{"), "compact line must start with {")
	assert.True(t, strings.HasSuffix(line, "}"), "compact line must end with }")
}

// ---- MIME passthrough (via WriteNDJSON) ----
//
// Every MIME type must survive the round-trip unchanged. No simplification.

func TestMIMEPassthrough(t *testing.T) {
	cases := []string{
		// Google Workspace
		"application/vnd.google-apps.folder",
		"application/vnd.google-apps.document",
		"application/vnd.google-apps.spreadsheet",
		"application/vnd.google-apps.presentation",
		"application/vnd.google-apps.drawing",
		"application/vnd.google-apps.form",
		"application/vnd.google-apps.script",
		"application/vnd.google-apps.site",
		"application/vnd.google-apps.map",
		"application/vnd.google-apps.shortcut",
		"application/vnd.google-apps.drive-sdk",

		// Microsoft Office (legacy binary)
		"application/msword",
		"application/vnd.ms-excel",
		"application/vnd.ms-powerpoint",
		"application/vnd.ms-access",
		"application/vnd.ms-outlook",

		// Microsoft Office Open XML
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.template",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.template",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"application/vnd.openxmlformats-officedocument.presentationml.slideshow",
		"application/vnd.openxmlformats-officedocument.presentationml.template",

		// Apple iWork
		"application/vnd.apple.pages",
		"application/vnd.apple.numbers",
		"application/vnd.apple.keynote",

		// Images — raster
		"image/jpeg",
		"image/png",
		"image/gif",
		"image/webp",
		"image/bmp",
		"image/tiff",
		"image/avif",
		"image/heic",
		"image/heif",
		"image/x-icon",

		// Images — vector / design
		"image/svg+xml",
		"image/vnd.adobe.photoshop",
		"application/postscript",
		"application/illustrator",
		"application/vnd.sketch",
		"image/x-xcf",

		// Audio
		"audio/mpeg",
		"audio/mp4",
		"audio/ogg",
		"audio/wav",
		"audio/flac",
		"audio/aac",
		"audio/webm",
		"audio/x-aiff",
		"audio/x-ms-wma",
		"audio/midi",

		// Video
		"video/mp4",
		"video/quicktime",
		"video/x-msvideo",
		"video/x-matroska",
		"video/webm",
		"video/ogg",
		"video/mpeg",
		"video/3gpp",
		"video/x-ms-wmv",
		"video/x-flv",

		// Documents / eBooks
		"application/pdf",
		"application/epub+zip",
		"application/x-mobipocket-ebook",
		"application/vnd.oasis.opendocument.text",
		"application/vnd.oasis.opendocument.spreadsheet",
		"application/vnd.oasis.opendocument.presentation",
		"application/rtf",

		// Archives / binary
		"application/zip",
		"application/x-tar",
		"application/gzip",
		"application/x-bzip2",
		"application/x-7z-compressed",
		"application/x-rar-compressed",
		"application/x-xz",
		"application/octet-stream",
		"application/x-iso9660-image",

		// Text
		"text/plain",
		"text/html",
		"text/css",
		"text/javascript",
		"text/csv",
		"text/xml",
		"text/markdown",
		"text/x-python",
		"text/x-go",
		"text/x-rust",

		// Data / code
		"application/json",
		"application/xml",
		"application/x-yaml",
		"application/x-sh",
		"application/wasm",
		"application/x-sqlite3",

		// Fonts
		"font/ttf",
		"font/otf",
		"font/woff",
		"font/woff2",

		// Misc
		"application/x-executable",
		"application/x-mach-binary",
		"application/x-deb",
		"application/x-rpm",
		"model/gltf+json",
		"model/gltf-binary",
	}

	for _, mime := range cases {
		t.Run(mime, func(t *testing.T) {
			node := &core.TreeNode{
				FileNode: core.FileNode{ID: "id", Name: "test", MimeType: mime},
			}
			var buf bytes.Buffer
			require.NoError(t, core.WriteNDJSON(&buf, node, 0, "", false))
			assert.Contains(t, buf.String(), `"mime":"`+mime+`"`,
				"MIME type must pass through unchanged")
		})
	}
}

// ---- PrintFolderComparison ----

func TestPrintFolderComparison_Header(t *testing.T) {
	dest := t.TempDir()
	tree := buildTestTree()
	var buf bytes.Buffer
	core.PrintFolderComparison(&buf, tree, dest)
	assert.Contains(t, buf.String(), "Folder comparison: my-drive  →  "+dest)
}

func TestPrintFolderComparison_ExistingFolderMarkedPresent(t *testing.T) {
	dest := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dest, "Documents"), 0755))
	tree := buildTestTree()
	var buf bytes.Buffer
	core.PrintFolderComparison(&buf, tree, dest)
	assert.Contains(t, buf.String(), "✓")
}

func TestPrintFolderComparison_MissingFolderMarkedAbsent(t *testing.T) {
	dest := t.TempDir()
	// Documents is not created — should show as missing
	tree := buildTestTree()
	var buf bytes.Buffer
	core.PrintFolderComparison(&buf, tree, dest)
	assert.Contains(t, buf.String(), "✗  missing")
}

func TestPrintFolderComparison_FilesExcluded(t *testing.T) {
	dest := t.TempDir()
	tree := buildTestTree()
	var buf bytes.Buffer
	core.PrintFolderComparison(&buf, tree, dest)
	// Files like video.mp4 or report.pdf must not appear
	assert.NotContains(t, buf.String(), "video.mp4")
	assert.NotContains(t, buf.String(), "report.pdf")
	assert.NotContains(t, buf.String(), "notes.txt")
}

func TestPrintFolderComparison_EmptyTree(t *testing.T) {
	dest := t.TempDir()
	tree := &core.TreeNode{
		FileNode: core.FileNode{ID: "root", Name: "my-drive", IsFolder: true},
	}
	var buf bytes.Buffer
	core.PrintFolderComparison(&buf, tree, dest)
	// Only header and root name should appear; no status markers
	assert.NotContains(t, buf.String(), "✓")
	assert.NotContains(t, buf.String(), "✗")
}

// nonEmptyLines splits s into lines and discards empty ones.
func nonEmptyLines(s string) []string {
	var out []string
	for l := range strings.SplitSeq(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}
