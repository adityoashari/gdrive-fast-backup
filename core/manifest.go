package core

import (
	"path/filepath"
	"strings"
)

// ManifestEntry is a single file to be downloaded, with its resolved local path.
type ManifestEntry struct {
	FileNode
	// LocalPath is the absolute destination path for this file.
	LocalPath string
}

// BuildManifest walks the tree and returns a flat list of all files (not folders)
// with their resolved local paths under dest. Workspace files get their export extension appended.
// Collisions are resolved with a _{fileID} suffix before the extension:
//   - file vs sibling folder with the same base name
//   - multiple files at the same level with the same resolved name
func BuildManifest(tree *TreeNode, dest string) []ManifestEntry {
	var entries []ManifestEntry
	collectEntries(tree, dest, &entries)
	return entries
}

func collectEntries(node *TreeNode, currentDest string, entries *[]ManifestEntry) {
	// Collect folder names and resolved file names at this level in one pass.
	folderNames := make(map[string]struct{})
	// nameCount tracks how many files resolve to the same name (after extension).
	nameCount := make(map[string]int)

	files := make([]*TreeNode, 0, len(node.Children))
	for _, child := range node.Children {
		if child.IsFolder {
			folderNames[child.Name] = struct{}{}
			continue
		}
		files = append(files, child)
		nameCount[resolvedFileName(child.FileNode)]++
	}

	// Recurse into folders first.
	for _, child := range node.Children {
		if child.IsFolder {
			collectEntries(child, filepath.Join(currentDest, SanitizeName(child.Name)), entries)
		}
	}

	// Track how many times we have already seen each resolved name so we can
	// disambiguate on the second (and subsequent) occurrence too.
	nameSeen := make(map[string]int)

	for _, child := range files {
		name := SanitizeName(resolvedFileName(child.FileNode))
		ext := filepath.Ext(name)
		base := strings.TrimSuffix(name, ext)

		_, folderClash := folderNames[base]
		duplicate := nameCount[resolvedFileName(child.FileNode)] > 1

		if folderClash || duplicate {
			name = base + "_" + child.ID + ext
		}

		nameSeen[name]++

		*entries = append(*entries, ManifestEntry{
			FileNode:  child.FileNode,
			LocalPath: filepath.Join(currentDest, name),
		})
	}

	_ = nameSeen // reserved for future triple-collision guard
}

// resolvedFileName returns the local filename for a file, appending the export extension for
// Workspace files that lack one.
func resolvedFileName(f FileNode) string {
	if !f.IsWorkspace || f.ExportMIME == "" {
		return f.Name
	}
	_, ext := exportExtForMIME(f.ExportMIME)
	if ext == "" {
		return f.Name
	}
	// Only append if the file doesn't already have the correct extension.
	if strings.HasSuffix(f.Name, ext) {
		return f.Name
	}
	return f.Name + ext
}

// exportExtForMIME returns the file extension for a known export MIME type.
// This mirrors the workspace map without importing providers/.
var exportExtMap = map[string]string{
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   ".docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
	"application/pdf":  ".pdf",
	"application/json": ".json",
}

func exportExtForMIME(mime string) (string, string) {
	ext, ok := exportExtMap[mime]
	if !ok {
		return mime, ""
	}
	return mime, ext
}
