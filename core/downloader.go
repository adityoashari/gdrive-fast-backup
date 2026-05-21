package core

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

// DownloadStatus indicates the state of a single file download.
type DownloadStatus int

const (
	StatusCompleted  DownloadStatus = iota
	StatusSkipped
	StatusError
	StatusDownloading
	StatusExporting
)

// FileProgress carries real-time progress for a single file download.
// It is emitted by workers so callers (CLI progress bars, GUI events) can update.
type FileProgress struct {
	WorkerID  int
	FileID    string
	FilePath  string
	Bytes     int64
	Total     int64
	Speed     float64 // bytes per second
	Status    DownloadStatus
	Err       error
}

// DownloadSummary is returned after all workers finish.
type DownloadSummary struct {
	Completed int
	Skipped   int
	Errors    int
}

// DownloadOptions configures a Download run.
type DownloadOptions struct {
	Workers       int
	ForceDownload bool
	ForceExt      bool
	// OnProgress is called from worker goroutines; implementations must be goroutine-safe.
	OnProgress func(FileProgress)
}

// Downloader orchestrates parallel file downloads.
type Downloader struct {
	provider StorageProvider
	logger   *DownloadLogger
	opts     DownloadOptions
}

// NewDownloader creates a Downloader backed by provider, writing logs via logger.
func NewDownloader(provider StorageProvider, logger *DownloadLogger, opts DownloadOptions) *Downloader {
	if opts.Workers < 1 {
		opts.Workers = 1
	}
	if opts.Workers > 8 {
		opts.Workers = 8
	}
	return &Downloader{provider: provider, logger: logger, opts: opts}
}

// Run downloads all entries concurrently using the configured worker count.
func (d *Downloader) Run(ctx context.Context, entries []ManifestEntry) (DownloadSummary, error) {
	queue := make(chan ManifestEntry, len(entries))
	for _, e := range entries {
		queue <- e
	}
	close(queue)

	type result struct {
		status DownloadStatus
	}

	results := make(chan result, len(entries))
	var wg sync.WaitGroup

	for i := 0; i < d.opts.Workers; i++ {
		wg.Add(1)
		workerID := i + 1
		go func() {
			defer wg.Done()
			for entry := range queue {
				status := d.downloadOne(ctx, entry, workerID)
				results <- result{status: status}
			}
		}()
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	var summary DownloadSummary
	for r := range results {
		switch r.status {
		case StatusCompleted:
			summary.Completed++
		case StatusSkipped:
			summary.Skipped++
		case StatusError:
			summary.Errors++
		}
	}
	return summary, nil
}

func (d *Downloader) downloadOne(ctx context.Context, entry ManifestEntry, workerID int) DownloadStatus {
	if !d.opts.ForceDownload {
		if _, err := os.Stat(entry.LocalPath); err == nil {
			if d.logger != nil {
				d.logger.LogSkipped(entry, "already exists")
			}
			d.emit(FileProgress{WorkerID: workerID, FileID: entry.ID, FilePath: entry.LocalPath, Status: StatusSkipped})
			return StatusSkipped
		}
	}

	var resumeFrom int64
	partialPath := entry.LocalPath + ".gdfb-partial"
	if info, err := os.Stat(partialPath); err == nil {
		resumeFrom = info.Size()
	}

	var downloadErr error
	if entry.IsWorkspace && entry.ExportMIME != "" {
		localPath := entry.LocalPath
		if d.opts.ForceExt {
			_, ext := exportExtForMIME(entry.ExportMIME)
			if ext != "" && !hasExt(localPath, ext) {
				localPath += ext
			}
		}
		d.emit(FileProgress{WorkerID: workerID, FileID: entry.ID, FilePath: localPath, Total: entry.Size, Status: StatusExporting})
		downloadErr = d.provider.ExportFile(ctx, entry.FileNode, entry.ExportMIME, localPath)
	} else {
		downloadErr = d.downloadWithProgress(ctx, entry, resumeFrom, workerID)
	}

	if downloadErr != nil {
		if d.logger != nil {
			d.logger.LogError(entry, downloadErr)
		}
		d.emit(FileProgress{WorkerID: workerID, FileID: entry.ID, FilePath: entry.LocalPath, Status: StatusError, Err: downloadErr})
		return StatusError
	}

	if d.logger != nil {
		d.logger.LogCompleted(entry)
	}
	d.emit(FileProgress{
		WorkerID: workerID,
		FileID:   entry.ID,
		FilePath: entry.LocalPath,
		Bytes:    entry.Size,
		Total:    entry.Size,
		Status:   StatusCompleted,
	})
	return StatusCompleted
}

// downloadWithProgress calls DownloadFile while polling the .gdfb-partial file to emit
// incremental progress events during the download.
func (d *Downloader) downloadWithProgress(ctx context.Context, entry ManifestEntry, resumeFrom int64, workerID int) error {
	partialPath := entry.LocalPath + ".gdfb-partial"

	d.emit(FileProgress{
		WorkerID: workerID,
		FileID:   entry.ID,
		FilePath: entry.LocalPath,
		Bytes:    resumeFrom,
		Total:    entry.Size,
		Status:   StatusDownloading,
	})

	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		lastBytes := resumeFrom
		lastTime := time.Now()
		for {
			select {
			case <-done:
				return
			case now := <-ticker.C:
				info, err := os.Stat(partialPath)
				if err != nil {
					continue
				}
				current := info.Size()
				elapsed := now.Sub(lastTime).Seconds()
				var speed float64
				if elapsed > 0 && current > lastBytes {
					speed = float64(current-lastBytes) / elapsed
				}
				d.emit(FileProgress{
					WorkerID: workerID,
					FileID:   entry.ID,
					FilePath: entry.LocalPath,
					Bytes:    current,
					Total:    entry.Size,
					Speed:    speed,
					Status:   StatusDownloading,
				})
				lastBytes = current
				lastTime = now
			}
		}
	}()

	err := d.provider.DownloadFile(ctx, entry.FileNode, entry.LocalPath, resumeFrom)
	close(done)
	return err
}

func (d *Downloader) emit(p FileProgress) {
	if d.opts.OnProgress != nil {
		d.opts.OnProgress(p)
	}
}

func hasExt(path, ext string) bool {
	if len(path) < len(ext) {
		return false
	}
	return path[len(path)-len(ext):] == ext
}

// FilterByIDs returns only the manifest entries whose file ID or parent folder ID
// matches one of the given fileIDs or folderIDs.
func FilterByIDs(entries []ManifestEntry, fileIDs, folderIDs []string) []ManifestEntry {
	if len(fileIDs) == 0 && len(folderIDs) == 0 {
		return entries
	}

	fileSet := make(map[string]struct{}, len(fileIDs))
	for _, id := range fileIDs {
		fileSet[id] = struct{}{}
	}
	folderSet := make(map[string]struct{}, len(folderIDs))
	for _, id := range folderIDs {
		folderSet[id] = struct{}{}
	}

	var out []ManifestEntry
	for _, e := range entries {
		if _, ok := fileSet[e.ID]; ok {
			out = append(out, e)
			continue
		}
		if _, ok := folderSet[e.ParentID]; ok {
			out = append(out, e)
		}
	}
	return out
}

// FormatSummary returns a human-readable one-liner for a DownloadSummary.
func FormatSummary(s DownloadSummary) string {
	return fmt.Sprintf("Completed: %d, Skipped: %d, Error: %d", s.Completed, s.Skipped, s.Errors)
}
