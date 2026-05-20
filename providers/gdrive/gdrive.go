package gdrive

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"gdrive-fast-backup/core"
)

const driveFilesEndpoint = "https://www.googleapis.com/drive/v3/files"

// Provider implements core.Lister against the Google Drive API v3.
type Provider struct {
	client *http.Client
}

// New creates a Provider using the given authenticated HTTP client.
func New(client *http.Client) *Provider {
	return &Provider{client: client}
}

// driveFile is the Drive API v3 file resource subset we need.
type driveFile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType"`
}

type driveFileList struct {
	NextPageToken string      `json:"nextPageToken"`
	Files         []driveFile `json:"files"`
}

const folderMIME = "application/vnd.google-apps.folder"

// ListFolder returns all immediate non-trashed children of folderID,
// paginating through all results automatically.
func (p *Provider) ListFolder(ctx context.Context, folderID string) ([]core.FileNode, error) {
	var nodes []core.FileNode
	pageToken := ""

	for {
		batch, next, err := p.listPage(ctx, folderID, pageToken)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, batch...)
		if next == "" {
			break
		}
		pageToken = next
	}
	return nodes, nil
}

func (p *Provider) listPage(ctx context.Context, folderID, pageToken string) ([]core.FileNode, string, error) {
	params := url.Values{}
	params.Set("q", fmt.Sprintf("'%s' in parents and trashed=false", folderID))
	params.Set("fields", "nextPageToken,files(id,name,mimeType)")
	params.Set("pageSize", "1000")
	params.Set("orderBy", "name")
	params.Set("supportsAllDrives", "true")
	params.Set("includeItemsFromAllDrives", "true")
	if pageToken != "" {
		params.Set("pageToken", pageToken)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, driveFilesEndpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("build request: %w", err)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("list folder: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("drive API returned status %d", resp.StatusCode)
	}

	var list driveFileList
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, "", fmt.Errorf("decode response: %w", err)
	}

	nodes := make([]core.FileNode, 0, len(list.Files))
	for _, f := range list.Files {
		nodes = append(nodes, core.FileNode{
			ID:       f.ID,
			Name:     f.Name,
			MimeType: f.MimeType,
			ParentID: folderID,
			IsFolder: f.MimeType == folderMIME,
		})
	}
	return nodes, list.NextPageToken, nil
}

// GetRootFolderName returns the display name of the root folder (typically "My Drive").
// Falls back to "My Drive" on any error.
func (p *Provider) GetRootFolderName(ctx context.Context) (string, error) {
	params := url.Values{}
	params.Set("fields", "id,name")
	params.Set("supportsAllDrives", "true")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		driveFilesEndpoint+"/root?"+params.Encode(), nil)
	if err != nil {
		return "My Drive", nil //nolint:nilerr
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return "My Drive", nil //nolint:nilerr
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "My Drive", nil
	}

	var file driveFile
	if err := json.NewDecoder(resp.Body).Decode(&file); err != nil || file.Name == "" {
		return "My Drive", nil //nolint:nilerr
	}
	return file.Name, nil
}
