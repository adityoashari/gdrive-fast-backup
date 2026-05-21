package gdrive

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"gdrive-fast-backup/core"
)

const driveFilesEndpoint = "https://www.googleapis.com/drive/v3/files"

// Provider implements core.StorageProvider against the Google Drive API v3.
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
	Size     string `json:"size"`
	MD5      string `json:"md5Checksum"`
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
	params.Set("fields", "nextPageToken,files(id,name,mimeType,size,md5Checksum)")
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
		isWorkspace := IsWorkspaceMIME(f.MimeType)
		exportMIME, _ := ExportMIMEForWorkspace(f.MimeType)

		var size int64
		if f.Size != "" {
			size, _ = strconv.ParseInt(f.Size, 10, 64)
		}

		nodes = append(nodes, core.FileNode{
			ID:          f.ID,
			Name:        f.Name,
			MimeType:    f.MimeType,
			Size:        size,
			MD5:         f.MD5,
			ParentID:    folderID,
			IsFolder:    f.MimeType == folderMIME,
			IsWorkspace: isWorkspace,
			ExportMIME:  exportMIME,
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

// DownloadFile downloads file to dest, resuming from resumeFrom bytes if non-zero.
// In-progress data is written to dest+".gdfb-partial" and renamed on completion.
// On a 403 caused by an abuse-scan warning, one automatic retry is made with
// acknowledgeAbuse=true. On a 403 caused by download restrictions set by the file
// owner, core.ErrDownloadRestricted is returned.
func (p *Provider) DownloadFile(ctx context.Context, file core.FileNode, dest string, resumeFrom int64) error {
	baseURL := fmt.Sprintf("%s/%s?alt=media&supportsAllDrives=true", driveFilesEndpoint, file.ID)
	return p.doDownload(ctx, baseURL, dest, resumeFrom, false)
}

func (p *Provider) doDownload(ctx context.Context, baseURL, dest string, resumeFrom int64, abuseAcknowledged bool) error {
	downloadURL := baseURL
	if abuseAcknowledged {
		downloadURL += "&acknowledgeAbuse=true"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return fmt.Errorf("build download request: %w", err)
	}
	if resumeFrom > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", resumeFrom))
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("download request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusForbidden {
		return p.handle403(ctx, baseURL, dest, resumeFrom, resp, abuseAcknowledged)
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("download returned status %d", resp.StatusCode)
	}

	return p.writeToPartial(resp, dest, resumeFrom)
}

// driveAPIError is the subset of the Drive API error envelope we need.
type driveAPIError struct {
	Error struct {
		Errors []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	} `json:"error"`
}

func (p *Provider) handle403(ctx context.Context, baseURL, dest string, resumeFrom int64, resp *http.Response, alreadyAcknowledged bool) error {
	var apiErr driveAPIError
	if decodeErr := json.NewDecoder(resp.Body).Decode(&apiErr); decodeErr != nil {
		return fmt.Errorf("download forbidden (could not parse error body: %w)", decodeErr)
	}

	reason := ""
	if len(apiErr.Error.Errors) > 0 {
		reason = apiErr.Error.Errors[0].Reason
	}

	switch reason {
	case "cannotDownloadAbusiveFile":
		if alreadyAcknowledged {
			// Already retried — give up rather than loop.
			return fmt.Errorf("%w: flagged for abuse scan", core.ErrDownloadRestricted)
		}
		return p.doDownload(ctx, baseURL, dest, resumeFrom, true)

	case "downloadRestricted", "forbidden":
		return fmt.Errorf("%w: %s", core.ErrDownloadRestricted, reason)

	default:
		if reason != "" {
			return fmt.Errorf("%w: %s", core.ErrDownloadRestricted, reason)
		}
		return fmt.Errorf("download forbidden (no reason provided)")
	}
}

func (p *Provider) writeToPartial(resp *http.Response, dest string, resumeFrom int64) error {
	partialPath := dest + ".gdfb-partial"

	// Ensure the parent directory exists. CloneFolders creates it, but this guard
	// protects against any edge case (special characters, missing tree nodes, etc.).
	if err := os.MkdirAll(filepath.Dir(partialPath), 0o755); err != nil {
		return fmt.Errorf("create parent directory: %w", err)
	}

	flag := os.O_CREATE | os.O_WRONLY
	if resumeFrom > 0 {
		flag |= os.O_APPEND
	} else {
		flag |= os.O_TRUNC
	}

	f, err := os.OpenFile(partialPath, flag, 0o644)
	if err != nil {
		return fmt.Errorf("open partial file: %w", err)
	}

	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return fmt.Errorf("write file: %w", err)
	}
	f.Close()

	if err := os.Rename(partialPath, dest); err != nil {
		return fmt.Errorf("rename partial to dest: %w", err)
	}
	return nil
}

// ExportFile exports a Google Workspace file using the given export MIME type, writing to dest.
func (p *Provider) ExportFile(ctx context.Context, file core.FileNode, mimeType string, dest string) error {
	params := url.Values{}
	params.Set("mimeType", mimeType)

	exportURL := fmt.Sprintf("%s/%s/export?%s", driveFilesEndpoint, file.ID, params.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, exportURL, nil)
	if err != nil {
		return fmt.Errorf("build export request: %w", err)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("export request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("export returned status %d", resp.StatusCode)
	}

	f, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("create export file: %w", err)
	}

	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return fmt.Errorf("write export: %w", err)
	}
	return f.Close()
}

// GetQuotaInfo returns the authenticated user's Drive storage usage.
func (p *Provider) GetQuotaInfo(ctx context.Context) (*core.QuotaInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://www.googleapis.com/drive/v3/about?fields=storageQuota", nil)
	if err != nil {
		return nil, fmt.Errorf("build quota request: %w", err)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("quota request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("quota API returned status %d", resp.StatusCode)
	}

	var about struct {
		StorageQuota struct {
			Usage string `json:"usage"`
			Limit string `json:"limit"`
		} `json:"storageQuota"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&about); err != nil {
		return nil, fmt.Errorf("decode quota: %w", err)
	}

	used, _ := strconv.ParseInt(about.StorageQuota.Usage, 10, 64)
	limit, _ := strconv.ParseInt(about.StorageQuota.Limit, 10, 64)
	return &core.QuotaInfo{Used: used, Limit: limit}, nil
}
