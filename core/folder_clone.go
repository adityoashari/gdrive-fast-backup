package core

import (
	"fmt"
	"os"
	"path/filepath"
)

// CloneReport holds a summary of the folder clone operation.
type CloneReport struct {
	Created int
	Skipped int
}

// CloneFolders walks the Drive tree and creates matching directories under dest.
// The root node corresponds to dest itself; its descendant folders are created beneath it.
// Existing directories are skipped without error. Files are ignored.
func CloneFolders(tree *TreeNode, dest string) (CloneReport, error) {
	var report CloneReport
	if err := cloneChildren(tree, dest, &report); err != nil {
		return report, err
	}
	return report, nil
}

func cloneChildren(node *TreeNode, currentPath string, report *CloneReport) error {
	for _, child := range node.Children {
		if !child.IsFolder {
			continue
		}
		childPath := filepath.Join(currentPath, SanitizeName(child.Name))
		if _, err := os.Stat(childPath); err == nil {
			report.Skipped++
		} else {
			if mkErr := os.Mkdir(childPath, 0755); mkErr != nil {
				return fmt.Errorf("create directory %q: %w", childPath, mkErr)
			}
			report.Created++
		}
		if err := cloneChildren(child, childPath, report); err != nil {
			return err
		}
	}
	return nil
}
