package core

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"golang.org/x/oauth2"
)

// Sentinel errors for the auth package.
var (
	ErrNoToken       = errors.New("no token found")
	ErrStateMismatch = errors.New("OAuth state mismatch: possible CSRF")
	ErrPortInUse     = errors.New("callback port already in use")
)

const defaultCallbackPort = 8080

// storedRecord is the on-disk format for auth credentials.
type storedRecord struct {
	Token *oauth2.Token `json:"token"`
	Email string        `json:"email,omitempty"`
}

// FileTokenStorage stores auth records as JSON on disk.
type FileTokenStorage struct {
	Path string
}

// NewFileTokenStorage creates a FileTokenStorage at the given path.
func NewFileTokenStorage(path string) *FileTokenStorage {
	return &FileTokenStorage{Path: path}
}

// Save writes the token to disk, preserving any previously stored email.
func (s *FileTokenStorage) Save(token *oauth2.Token) error {
	existing := &storedRecord{}
	if data, err := os.ReadFile(s.Path); err == nil {
		_ = json.Unmarshal(data, existing)
	}
	existing.Token = token

	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal token: %w", err)
	}
	return os.WriteFile(s.Path, data, 0o600)
}

// Load reads the token from disk.
// Returns ErrNoToken if no token file exists or the file has no token.
func (s *FileTokenStorage) Load() (*oauth2.Token, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoToken
	}
	if err != nil {
		return nil, fmt.Errorf("read token file: %w", err)
	}
	var rec storedRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, fmt.Errorf("parse token file: %w", err)
	}
	if rec.Token == nil {
		return nil, ErrNoToken
	}
	return rec.Token, nil
}

// SaveEmail stores the user's email in the auth record without changing the token.
func (s *FileTokenStorage) SaveEmail(email string) error {
	existing := &storedRecord{}
	if data, err := os.ReadFile(s.Path); err == nil {
		_ = json.Unmarshal(data, existing)
	}
	existing.Email = email

	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal record: %w", err)
	}
	return os.WriteFile(s.Path, data, 0o600)
}

// Delete removes the stored auth record from disk.
func (s *FileTokenStorage) Delete() error {
	err := os.Remove(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// LoadEmail returns the stored email address, or empty string if none is saved.
func (s *FileTokenStorage) LoadEmail() (string, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNoToken
	}
	if err != nil {
		return "", fmt.Errorf("read token file: %w", err)
	}
	var rec storedRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return "", fmt.Errorf("parse token file: %w", err)
	}
	return rec.Email, nil
}

// Authenticator orchestrates the OAuth2 browser flow.
type Authenticator struct {
	Config interface {
		AuthCodeURL(state string, opts ...oauth2.AuthCodeOption) string
		Exchange(ctx context.Context, code string, opts ...oauth2.AuthCodeOption) (*oauth2.Token, error)
		TokenSource(ctx context.Context, t *oauth2.Token) oauth2.TokenSource
	}
	Browser interface {
		Open(url string) error
	}
	Storage interface {
		Save(token *oauth2.Token) error
		Load() (*oauth2.Token, error)
	}
	// Port is the local callback port. Defaults to 8080 when zero.
	Port int
}

// Authenticate ensures a valid token is available and returns it.
//
// Order of precedence:
//  1. Stored token is still valid → return immediately, no network call.
//  2. Stored token is expired but has a refresh token → silent refresh, no browser.
//  3. No token, no refresh token, or refresh failed → full browser OAuth2 flow.
func (a *Authenticator) Authenticate(ctx context.Context) (*oauth2.Token, error) {
	token, loadErr := a.Storage.Load()
	if loadErr == nil {
		if token.Valid() {
			return token, nil
		}
		// Token exists but is expired — try a silent refresh before opening the browser.
		if token.RefreshToken != "" {
			if refreshed, err := a.silentRefresh(ctx, token); err == nil {
				if saveErr := a.Storage.Save(refreshed); saveErr != nil {
					return nil, fmt.Errorf("save refreshed token: %w", saveErr)
				}
				return refreshed, nil
			}
			// Refresh failed — fall through to browser flow.
		}
	}

	newToken, err := a.runBrowserFlow(ctx)
	if err != nil {
		return nil, err
	}

	if err := a.Storage.Save(newToken); err != nil {
		return nil, fmt.Errorf("save token: %w", err)
	}
	return newToken, nil
}

// silentRefresh uses the stored refresh token to obtain a new access token without
// opening the browser.
func (a *Authenticator) silentRefresh(ctx context.Context, token *oauth2.Token) (*oauth2.Token, error) {
	refreshed, err := a.Config.TokenSource(ctx, token).Token()
	if err != nil {
		return nil, fmt.Errorf("silent refresh: %w", err)
	}
	return refreshed, nil
}

func (a *Authenticator) runBrowserFlow(ctx context.Context) (*oauth2.Token, error) {
	state, err := generateState()
	if err != nil {
		return nil, fmt.Errorf("generate state: %w", err)
	}

	port := a.Port
	if port == 0 {
		port = defaultCallbackPort
	}

	listener, err := net.Listen("tcp", fmt.Sprintf("localhost:%d", port))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPortInUse, err)
	}

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)

	mux := http.NewServeMux()
	srv := &http.Server{Handler: mux}

	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		gotState := q.Get("state")
		if gotState == "" || gotState != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			select {
			case errCh <- ErrStateMismatch:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			http.Error(w, "missing authorization code", http.StatusBadRequest)
			select {
			case errCh <- fmt.Errorf("missing authorization code in callback"):
			default:
			}
			return
		}
		_, _ = fmt.Fprint(w, successHTML)
		select {
		case codeCh <- code:
		default:
		}
	})

	go func() {
		if serveErr := srv.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			select {
			case errCh <- serveErr:
			default:
			}
		}
	}()

	authURL := a.Config.AuthCodeURL(state, oauth2.AccessTypeOffline)
	if openErr := a.Browser.Open(authURL); openErr != nil {
		fmt.Printf("Open this URL in your browser to authenticate:\n\n  %s\n\n", authURL)
	}

	var code string
	select {
	case code = <-codeCh:
	case err = <-errCh:
	case <-ctx.Done():
		err = ctx.Err()
	}

	_ = srv.Shutdown(context.Background())

	if err != nil {
		return nil, err
	}

	token, err := a.Config.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("exchange code: %w", err)
	}
	return token, nil
}

func generateState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

const successHTML = `<!DOCTYPE html>
<html>
<head><title>Authentication Successful</title></head>
<body>
<h2>Authentication successful!</h2>
<p>You can close this tab and continue using Gdrive Fast Backup.</p>
</body>
</html>`
