package gdrive_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gdrive-fast-backup/core"
	"gdrive-fast-backup/providers/gdrive"
)

// redirectTransport rewrites every outgoing request's host to the test server,
// so the Provider uses its real driveFilesEndpoint URL while requests land on the fake server.
type redirectTransport struct {
	target string // e.g. "127.0.0.1:PORT"
}

func (t *redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r2 := req.Clone(req.Context())
	r2.URL.Scheme = "http"
	r2.URL.Host = t.target
	return http.DefaultTransport.RoundTrip(r2)
}

// newTestProvider creates a Provider whose HTTP requests are redirected to server.
func newTestProvider(server *httptest.Server) *gdrive.Provider {
	client := &http.Client{Transport: &redirectTransport{target: server.Listener.Addr().String()}}
	return gdrive.New(client)
}

// serve403 returns a handler that responds with 403 and the given Drive API error reason.
func serve403(reason string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, `{"error":{"errors":[{"reason":%q}]}}`, reason)
	}
}

// ── DownloadFile — 403 handling ───────────────────────────────────────────────

func TestDownloadFile_403_DownloadRestricted(t *testing.T) {
	srv := httptest.NewServer(serve403("downloadRestricted"))
	defer srv.Close()

	provider := newTestProvider(srv)
	err := provider.DownloadFile(context.Background(),
		core.FileNode{ID: "f1", Name: "secret.pdf"}, t.TempDir()+"/out.pdf", 0)

	require.Error(t, err)
	assert.True(t, errors.Is(err, core.ErrDownloadRestricted),
		"expected ErrDownloadRestricted, got: %v", err)
}

func TestDownloadFile_403_Forbidden(t *testing.T) {
	srv := httptest.NewServer(serve403("forbidden"))
	defer srv.Close()

	provider := newTestProvider(srv)
	err := provider.DownloadFile(context.Background(),
		core.FileNode{ID: "f1", Name: "file.pdf"}, t.TempDir()+"/out.pdf", 0)

	require.Error(t, err)
	assert.True(t, errors.Is(err, core.ErrDownloadRestricted))
}

func TestDownloadFile_403_AbuseFile_RetriesAndSucceeds(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "file.bin")
	callCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if r.URL.Query().Get("acknowledgeAbuse") == "true" {
			// Second call with acknowledgeAbuse — serve the file content.
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("filecontent"))
			return
		}
		// First call — return cannotDownloadAbusiveFile.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":{"errors":[{"reason":"cannotDownloadAbusiveFile"}]}}`)
	}))
	defer srv.Close()

	provider := newTestProvider(srv)
	err := provider.DownloadFile(context.Background(),
		core.FileNode{ID: "f1", Name: "file.bin"}, dest, 0)

	require.NoError(t, err)
	assert.Equal(t, 2, callCount, "expected two requests: initial + acknowledgeAbuse retry")
	data, readErr := os.ReadFile(dest)
	require.NoError(t, readErr)
	assert.Equal(t, "filecontent", string(data))
}

func TestDownloadFile_403_AbuseFile_NoDoubleRetry(t *testing.T) {
	// Server always returns cannotDownloadAbusiveFile — the retry should not loop.
	srv := httptest.NewServer(serve403("cannotDownloadAbusiveFile"))
	defer srv.Close()

	provider := newTestProvider(srv)
	err := provider.DownloadFile(context.Background(),
		core.FileNode{ID: "f1", Name: "file.bin"}, t.TempDir()+"/out.bin", 0)

	require.Error(t, err)
	assert.True(t, errors.Is(err, core.ErrDownloadRestricted))
}

func TestDownloadFile_403_UnknownReason_ReturnsRestricted(t *testing.T) {
	srv := httptest.NewServer(serve403("someFutureReason"))
	defer srv.Close()

	provider := newTestProvider(srv)
	err := provider.DownloadFile(context.Background(),
		core.FileNode{ID: "f1", Name: "file.pdf"}, t.TempDir()+"/out.pdf", 0)

	require.Error(t, err)
	assert.True(t, errors.Is(err, core.ErrDownloadRestricted))
}

// ── ExportMIMEForWorkspace ────────────────────────────────────────────────────

func TestExportMIMEForWorkspace_KnownTypes(t *testing.T) {
	cases := []struct {
		mime    string
		wantExt string
	}{
		{"application/vnd.google-apps.document", ".docx"},
		{"application/vnd.google-apps.spreadsheet", ".xlsx"},
		{"application/vnd.google-apps.presentation", ".pptx"},
		{"application/vnd.google-apps.drawing", ".pdf"},
		{"application/vnd.google-apps.form", ".pdf"},
		{"application/vnd.google-apps.script", ".json"},
	}
	for _, tc := range cases {
		_, ext := gdrive.ExportMIMEForWorkspace(tc.mime)
		assert.Equal(t, tc.wantExt, ext, "mime: %s", tc.mime)
	}
}

func TestExportMIMEForWorkspace_UnknownType(t *testing.T) {
	exportMIME, ext := gdrive.ExportMIMEForWorkspace("application/vnd.google-apps.unknown")
	assert.Empty(t, exportMIME)
	assert.Empty(t, ext)
}

func TestIsWorkspaceMIME(t *testing.T) {
	assert.True(t, gdrive.IsWorkspaceMIME("application/vnd.google-apps.document"))
	assert.False(t, gdrive.IsWorkspaceMIME("image/jpeg"))
	assert.False(t, gdrive.IsWorkspaceMIME(""))
}
