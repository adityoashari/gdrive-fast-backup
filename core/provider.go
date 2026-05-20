package core

import "context"

// FileNode represents a single file or folder in the remote storage tree.
type FileNode struct {
	ID       string
	Name     string
	MimeType string
	Size     int64
	ParentID string
	IsFolder bool
}

// Lister lists the immediate children of a folder in remote storage.
type Lister interface {
	ListFolder(ctx context.Context, folderID string) ([]FileNode, error)
}
