package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// TreeNode represents a FileNode within the folder tree with resolved children.
type TreeNode struct {
	FileNode
	Children []*TreeNode
}

// NDJSONRecord is one line in the NDJSON export.
type NDJSONRecord struct {
	Type   string `json:"type"`
	Mime   string `json:"mime"`
	Name   string `json:"name"`
	ID     string `json:"id"`
	Depth  int    `json:"depth"`
	Parent string `json:"parent,omitempty"`
}

// BuildTreeFromLister recursively lists all folders via lister and returns a
// tree rooted at folderID.
func BuildTreeFromLister(ctx context.Context, lister Lister, folderID, folderName string) (*TreeNode, error) {
	root := &TreeNode{
		FileNode: FileNode{
			ID:       folderID,
			Name:     folderName,
			IsFolder: true,
		},
	}
	if err := populateChildren(ctx, lister, root); err != nil {
		return nil, err
	}
	return root, nil
}

func populateChildren(ctx context.Context, lister Lister, parent *TreeNode) error {
	children, err := lister.ListFolder(ctx, parent.ID)
	if err != nil {
		return fmt.Errorf("list %q: %w", parent.Name, err)
	}
	for _, f := range children {
		node := &TreeNode{FileNode: f}
		parent.Children = append(parent.Children, node)
		if f.IsFolder {
			if err := populateChildren(ctx, lister, node); err != nil {
				return err
			}
		}
	}
	return nil
}

// PrintTree writes the folder tree in terminal tree format to w.
func PrintTree(w io.Writer, node *TreeNode) {
	name := node.Name
	if node.IsFolder {
		name += "/"
	}
	fmt.Fprintln(w, name)
	for i, child := range node.Children {
		isLast := i == len(node.Children)-1
		printNode(w, child, "", isLast)
	}
}

func printNode(w io.Writer, node *TreeNode, prefix string, isLast bool) {
	connector := "├── "
	childPrefix := prefix + "│   "
	if isLast {
		connector = "└── "
		childPrefix = prefix + "    "
	}
	name := node.Name
	if node.IsFolder {
		name += "/"
	}
	fmt.Fprintf(w, "%s%s%s\n", prefix, connector, name)
	for i, child := range node.Children {
		printNode(w, child, childPrefix, i == len(node.Children)-1)
	}
}

// WriteNDJSON writes the tree as newline-delimited JSON to w.
// Set pretty to emit each record indented for human readability.
func WriteNDJSON(w io.Writer, node *TreeNode, depth int, parentID string, pretty bool) error {
	rec := NDJSONRecord{
		Type:   nodeType(node),
		Mime:   node.MimeType,
		Name:   node.Name,
		ID:     node.ID,
		Depth:  depth,
		Parent: parentID,
	}

	var (
		data []byte
		err  error
	)
	if pretty {
		data, err = json.MarshalIndent(rec, "", "  ")
	} else {
		data, err = json.Marshal(rec)
	}
	if err != nil {
		return fmt.Errorf("marshal node %q: %w", node.Name, err)
	}
	if _, err := fmt.Fprintf(w, "%s\n", data); err != nil {
		return err
	}

	for _, child := range node.Children {
		if err := WriteNDJSON(w, child, depth+1, node.ID, pretty); err != nil {
			return err
		}
	}
	return nil
}

// PrintFolderComparison writes a unified folder-only tree to w, annotating each
// folder with ✓ if it exists under dest or ✗  missing if it does not.
func PrintFolderComparison(w io.Writer, node *TreeNode, dest string) {
	fmt.Fprintf(w, "Folder comparison: %s  →  %s\n\n", node.Name, dest)
	fmt.Fprintf(w, "%s/\n", node.Name)
	folders := onlyFolders(node.Children)
	for i, child := range folders {
		printComparisonNode(w, child, dest, "", i == len(folders)-1)
	}
}

func printComparisonNode(w io.Writer, node *TreeNode, destParent, prefix string, isLast bool) {
	connector := "├── "
	childPrefix := prefix + "│   "
	if isLast {
		connector = "└── "
		childPrefix = prefix + "    "
	}

	localPath := filepath.Join(destParent, node.Name)
	status := "✓"
	if _, err := os.Stat(localPath); err != nil {
		status = "✗  missing"
	}

	treeLine := fmt.Sprintf("%s%s%s/", prefix, connector, node.Name)
	fmt.Fprintf(w, "%-50s %s\n", treeLine, status)

	children := onlyFolders(node.Children)
	for i, child := range children {
		printComparisonNode(w, child, localPath, childPrefix, i == len(children)-1)
	}
}

func onlyFolders(nodes []*TreeNode) []*TreeNode {
	var out []*TreeNode
	for _, n := range nodes {
		if n.IsFolder {
			out = append(out, n)
		}
	}
	return out
}

func nodeType(n *TreeNode) string {
	if n.IsFolder {
		return "directory"
	}
	return "file"
}
