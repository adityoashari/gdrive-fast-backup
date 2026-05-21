package core

import (
	"context"
	"errors"
)

// ErrDownloadRestricted is returned when the file owner has disabled downloads
// or the file cannot be retrieved due to Drive sharing restrictions.
var ErrDownloadRestricted = errors.New("download restricted by file owner")

// FileNode represents a single file or folder in the remote storage tree.
type FileNode struct {
	ID          string
	Name        string
	MimeType    string
	Size        int64
	ParentID    string
	IsFolder    bool
	IsWorkspace bool   // true when the file requires export rather than direct download
	ExportMIME  string // target MIME for workspace files
	MD5         string
}

// QuotaInfo holds the current storage usage and limit.
type QuotaInfo struct {
	Used  int64
	Limit int64
}

// Lister lists the immediate children of a folder in remote storage.
type Lister interface {
	ListFolder(ctx context.Context, folderID string) ([]FileNode, error)
}

// StorageProvider is the central abstraction for remote storage operations.
type StorageProvider interface {
	Lister
	DownloadFile(ctx context.Context, file FileNode, dest string, resumeFrom int64) error
	ExportFile(ctx context.Context, file FileNode, mimeType string, dest string) error
	GetQuotaInfo(ctx context.Context) (*QuotaInfo, error)
}
