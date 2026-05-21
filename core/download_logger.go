package core

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DownloadLogger writes per-run log files to a timestamped directory inside logsDir.
// Three files are created: completed, error, and skipped.
type DownloadLogger struct {
	mu        sync.Mutex
	completed *os.File
	errLog    *os.File
	skipped   *os.File
	Dir       string // the timestamped directory created for this run
}

// NewDownloadLogger creates the log directory and opens the three log files.
// logsBase is the parent logs folder (e.g. ~/.config/gdfb/logs).
func NewDownloadLogger(logsBase string) (*DownloadLogger, error) {
	ts := time.Now().Format("20060102_150405")
	dir := filepath.Join(logsBase, ts)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}

	open := func(name string) (*os.File, error) {
		path := filepath.Join(dir, name+"_"+ts+".log")
		f, err := os.Create(path)
		if err != nil {
			return nil, fmt.Errorf("create %s log: %w", name, err)
		}
		return f, nil
	}

	completed, err := open("completed")
	if err != nil {
		return nil, err
	}
	errLog, err := open("error")
	if err != nil {
		completed.Close()
		return nil, err
	}
	skippedLog, err := open("skipped")
	if err != nil {
		completed.Close()
		errLog.Close()
		return nil, err
	}

	return &DownloadLogger{
		completed: completed,
		errLog:    errLog,
		skipped:   skippedLog,
		Dir:       dir,
	}, nil
}

// LogCompleted records a successfully downloaded file.
func (l *DownloadLogger) LogCompleted(entry ManifestEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.completed, "fileId:%s, mimeType:%s, filename:%s, filepath:%s\n",
		entry.ID, entry.MimeType, entry.Name, entry.LocalPath)
}

// LogError records a file that failed to download.
func (l *DownloadLogger) LogError(entry ManifestEntry, downloadErr error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	errMsg := ""
	if downloadErr != nil {
		errMsg = downloadErr.Error()
	}
	fmt.Fprintf(l.errLog, "fileId:%s, mimeType:%s, filename:%s, filepath:%s, error:%s\n",
		entry.ID, entry.MimeType, entry.Name, entry.LocalPath, errMsg)
}

// LogSkipped records a file that was skipped, with the reason it was skipped.
func (l *DownloadLogger) LogSkipped(entry ManifestEntry, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.skipped, "fileId:%s, mimeType:%s, filename:%s, filepath:%s, reason:%s\n",
		entry.ID, entry.MimeType, entry.Name, entry.LocalPath, reason)
}

// Close flushes and closes all log files.
func (l *DownloadLogger) Close() {
	l.completed.Close()
	l.errLog.Close()
	l.skipped.Close()
}
