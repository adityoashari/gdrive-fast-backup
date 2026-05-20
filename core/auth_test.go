package core_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"gdrive-fast-backup/core"
)

// ---- Interfaces (moved here — only needed to support mock injection in tests) ----

// OAuthConfig is the interface satisfied by *oauth2.Config in production
// and mockOAuthConfig in tests.
type OAuthConfig interface {
	AuthCodeURL(state string, opts ...oauth2.AuthCodeOption) string
	Exchange(ctx context.Context, code string, opts ...oauth2.AuthCodeOption) (*oauth2.Token, error)
	TokenSource(ctx context.Context, t *oauth2.Token) oauth2.TokenSource
}

// BrowserOpener is the interface satisfied by osBrowserOpener in production
// and the mock browser openers in tests.
type BrowserOpener interface {
	Open(url string) error
}

// TokenStorage is the interface satisfied by *core.FileTokenStorage in production
// and mockTokenStorage in tests.
type TokenStorage interface {
	Save(token *oauth2.Token) error
	Load() (*oauth2.Token, error)
}

// ---- Test helpers / fakes ----

type mockOAuthConfig struct {
	token          *oauth2.Token
	exchangeErr    error
	refreshedToken *oauth2.Token // returned by TokenSource; overrides token
	refreshErr     error         // error returned by TokenSource
}

func (m *mockOAuthConfig) AuthCodeURL(state string, _ ...oauth2.AuthCodeOption) string {
	return "https://example.com/auth?state=" + url.QueryEscape(state)
}

func (m *mockOAuthConfig) Exchange(_ context.Context, _ string, _ ...oauth2.AuthCodeOption) (*oauth2.Token, error) {
	if m.exchangeErr != nil {
		return nil, m.exchangeErr
	}
	if m.token != nil {
		return m.token, nil
	}
	return validToken(), nil
}

func (m *mockOAuthConfig) TokenSource(_ context.Context, _ *oauth2.Token) oauth2.TokenSource {
	if m.refreshErr != nil {
		return &mockTokenSource{err: m.refreshErr}
	}
	if m.refreshedToken != nil {
		return &mockTokenSource{token: m.refreshedToken}
	}
	return &mockTokenSource{token: validToken()}
}

// mockTokenSource is a minimal oauth2.TokenSource for tests.
type mockTokenSource struct {
	token *oauth2.Token
	err   error
}

func (s *mockTokenSource) Token() (*oauth2.Token, error) {
	return s.token, s.err
}

// mockBrowserOpener simulates the browser redirecting to the callback URL.
type mockBrowserOpener struct {
	port       int
	code       string
	openErr    error
	wrongState bool // sends a mismatched state to trigger CSRF rejection
	noState    bool // omits state entirely
}

func (m *mockBrowserOpener) Open(authURL string) error {
	if m.openErr != nil {
		// Even on open error, simulate a browser if code is set (fallback test).
		return m.openErr
	}
	m.fireCallback(authURL)
	return nil
}

func (m *mockBrowserOpener) fireCallback(authURL string) {
	u, err := url.Parse(authURL)
	if err != nil {
		return
	}
	realState := u.Query().Get("state")

	state := realState
	if m.wrongState {
		state = "wrong-state-tampered"
	}

	go func() {
		time.Sleep(5 * time.Millisecond)
		var callbackURL string
		if m.noState {
			callbackURL = fmt.Sprintf("http://localhost:%d/callback?code=%s", m.port, url.QueryEscape(m.code))
		} else {
			callbackURL = fmt.Sprintf("http://localhost:%d/callback?code=%s&state=%s",
				m.port, url.QueryEscape(m.code), url.QueryEscape(state))
		}
		resp, err := http.Get(callbackURL) //nolint:gosec,noctx
		if err == nil {
			resp.Body.Close()
		}
	}()
}

// fallbackBrowserOpener returns an open error but still fires the callback.
type fallbackBrowserOpener struct {
	port int
	code string
}

func (f *fallbackBrowserOpener) Open(authURL string) error {
	u, _ := url.Parse(authURL)
	state := u.Query().Get("state")
	go func() {
		time.Sleep(10 * time.Millisecond)
		callbackURL := fmt.Sprintf("http://localhost:%d/callback?code=%s&state=%s",
			f.port, url.QueryEscape(f.code), url.QueryEscape(state))
		resp, err := http.Get(callbackURL) //nolint:gosec,noctx
		if err == nil {
			resp.Body.Close()
		}
	}()
	return errors.New("no browser available")
}

// bodyCapturingBrowserOpener fires the callback and stores the response body.
// done is closed once the body has been fully written to *body.
type bodyCapturingBrowserOpener struct {
	port int
	code string
	body *string
	done chan struct{}
}

func (b *bodyCapturingBrowserOpener) Open(authURL string) error {
	u, _ := url.Parse(authURL)
	state := u.Query().Get("state")
	go func() {
		defer close(b.done)
		time.Sleep(10 * time.Millisecond)
		callbackURL := fmt.Sprintf("http://localhost:%d/callback?code=%s&state=%s",
			b.port, url.QueryEscape(b.code), url.QueryEscape(state))
		resp, err := http.Get(callbackURL) //nolint:gosec,noctx
		if err != nil {
			return
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		*b.body = string(raw)
	}()
	return nil
}

// capturingBrowserOpener records the URL it received.
type capturingBrowserOpener struct {
	lastURL string
}

func (c *capturingBrowserOpener) Open(u string) error {
	c.lastURL = u
	return nil
}

// trackingBrowserOpener records whether Open was called.
type trackingBrowserOpener struct {
	called *bool
}

func (t *trackingBrowserOpener) Open(_ string) error {
	*t.called = true
	return nil
}

// noopBrowserOpener never fires the callback — used to test timeout/cancellation.
type noopBrowserOpener struct{}

func (n *noopBrowserOpener) Open(_ string) error { return nil }

// mockTokenStorage is an in-memory TokenStorage for unit tests.
type mockTokenStorage struct {
	token   *oauth2.Token
	loadErr error
	saveErr error
	saved   *oauth2.Token
}

func (m *mockTokenStorage) Save(token *oauth2.Token) error {
	if m.saveErr != nil {
		return m.saveErr
	}
	m.saved = token
	return nil
}

func (m *mockTokenStorage) Load() (*oauth2.Token, error) {
	if m.loadErr != nil {
		return nil, m.loadErr
	}
	return m.token, nil
}

func validToken() *oauth2.Token {
	return &oauth2.Token{
		AccessToken:  "access-token",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(1 * time.Hour),
	}
}

func expiredToken() *oauth2.Token {
	return &oauth2.Token{
		AccessToken: "old-token",
		TokenType:   "Bearer",
		Expiry:      time.Now().Add(-1 * time.Hour),
	}
}

// freePort returns an available TCP port on localhost.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}

// ---- Unit Tests: OAuthConfig interface ----

func TestOAuthConfig_AuthCodeURL_ContainsState(t *testing.T) {
	cfg := &mockOAuthConfig{}
	u := cfg.AuthCodeURL("my-state-123")
	assert.Contains(t, u, "state=my-state-123")
}

func TestOAuthConfig_Exchange_ReturnsToken(t *testing.T) {
	want := validToken()
	cfg := &mockOAuthConfig{token: want}
	got, err := cfg.Exchange(context.Background(), "test-code")
	require.NoError(t, err)
	assert.Equal(t, want.AccessToken, got.AccessToken)
}

func TestOAuthConfig_Exchange_ReturnsError(t *testing.T) {
	cfg := &mockOAuthConfig{exchangeErr: errors.New("expired code")}
	_, err := cfg.Exchange(context.Background(), "bad-code")
	assert.ErrorContains(t, err, "expired code")
}

// ---- Unit Tests: BrowserOpener interface ----

func TestBrowserOpener_URLPassedCorrectly(t *testing.T) {
	opener := &capturingBrowserOpener{}
	authURL := "https://example.com/auth?state=abc123"
	require.NoError(t, opener.Open(authURL))
	assert.Equal(t, authURL, opener.lastURL)
}

func TestBrowserOpener_OpenErrorFallsBackToURL(t *testing.T) {
	// When the browser opener returns an error, Authenticate must still succeed
	// by printing the URL (the fallbackBrowserOpener simulates the user visiting it).
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: &fallbackBrowserOpener{port: port, code: "fallback-code"},
		Storage: storage,
		Port:    port,
	}

	token, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, token)
}

func TestBrowserOpener_NotCalledWhenValidTokenExists(t *testing.T) {
	dir := t.TempDir()
	storage := core.NewFileTokenStorage(filepath.Join(dir, "token.json"))
	require.NoError(t, storage.Save(validToken()))

	browserCalled := false
	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: &trackingBrowserOpener{called: &browserCalled},
		Storage: storage,
	}

	_, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.False(t, browserCalled, "browser must not be opened when a valid token already exists")
}

// ---- Unit Tests: TokenStorage interface ----

func TestTokenStorage_SaveAfterSuccessfulExchange(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	opener := &mockBrowserOpener{port: port, code: "auth-code"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	_, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, storage.saved, "token must be saved after successful exchange")
}

func TestTokenStorage_SkipsFlowWhenValidToken(t *testing.T) {
	storage := &mockTokenStorage{token: validToken()}
	browserCalled := false

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: &trackingBrowserOpener{called: &browserCalled},
		Storage: storage,
	}

	tok, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "access-token", tok.AccessToken)
	assert.False(t, browserCalled)
}

func TestTokenStorage_TriggersFlowWhenExpired(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{token: expiredToken()}
	opener := &mockBrowserOpener{port: port, code: "new-code"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	tok, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "access-token", tok.AccessToken)
}

func TestTokenStorage_TriggersFlowWhenNoFile(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	opener := &mockBrowserOpener{port: port, code: "initial-code"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	tok, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, tok)
}

func TestTokenStorage_ReturnsErrorOnSaveFail(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken, saveErr: errors.New("disk full")}
	opener := &mockBrowserOpener{port: port, code: "some-code"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	_, err := auth.Authenticate(context.Background())
	assert.ErrorContains(t, err, "save token")
}

// ---- Unit Tests: Silent token refresh ----

func TestAuthenticate_SilentRefresh_SucceedsWithoutBrowser(t *testing.T) {
	dir := t.TempDir()
	storage := core.NewFileTokenStorage(filepath.Join(dir, "token.json"))

	expired := expiredToken()
	expired.RefreshToken = "valid-refresh-token"
	require.NoError(t, storage.Save(expired))

	refreshed := &oauth2.Token{
		AccessToken:  "refreshed-access-token",
		RefreshToken: "valid-refresh-token",
		Expiry:       time.Now().Add(1 * time.Hour),
	}

	browserCalled := false
	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{refreshedToken: refreshed},
		Browser: &trackingBrowserOpener{called: &browserCalled},
		Storage: storage,
	}

	tok, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "refreshed-access-token", tok.AccessToken)
	assert.False(t, browserCalled, "browser must not open when silent refresh succeeds")

	// Refreshed token must be persisted.
	loaded, err := storage.Load()
	require.NoError(t, err)
	assert.Equal(t, "refreshed-access-token", loaded.AccessToken)
}

func TestAuthenticate_SilentRefresh_FallsBackToBrowserOnFailure(t *testing.T) {
	port := freePort(t)
	dir := t.TempDir()
	storage := core.NewFileTokenStorage(filepath.Join(dir, "token.json"))

	expired := expiredToken()
	expired.RefreshToken = "stale-refresh-token"
	require.NoError(t, storage.Save(expired))

	opener := &mockBrowserOpener{port: port, code: "browser-code"}
	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{refreshErr: errors.New("token has been expired or revoked"), token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	tok, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "access-token", tok.AccessToken)
}

func TestAuthenticate_SilentRefresh_SkippedWhenNoRefreshToken(t *testing.T) {
	port := freePort(t)
	// expiredToken() has no RefreshToken set.
	storage := &mockTokenStorage{token: expiredToken()}
	opener := &mockBrowserOpener{port: port, code: "code"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	tok, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "access-token", tok.AccessToken)
}

// ---- Unit Tests: Local callback server ----

func TestCallbackServer_CapturesAuthorizationCode(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	opener := &mockBrowserOpener{port: port, code: "captured-code-xyz"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	_, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
}

func TestCallbackServer_ValidatesStatePreventsCSRF(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	opener := &mockBrowserOpener{port: port, code: "code", wrongState: true}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := auth.Authenticate(ctx)
	assert.ErrorIs(t, err, core.ErrStateMismatch)
}

func TestCallbackServer_RejectsMissingStateParameter(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	opener := &mockBrowserOpener{port: port, code: "code", noState: true}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := auth.Authenticate(ctx)
	assert.ErrorIs(t, err, core.ErrStateMismatch)
}

func TestCallbackServer_ReturnsSuccessPage(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}

	var responseBody string
	opener := &bodyCapturingBrowserOpener{
		port: port,
		code: "code",
		body: &responseBody,
		done: make(chan struct{}),
	}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	_, err := auth.Authenticate(context.Background())
	require.NoError(t, err)

	// Wait for the goroutine to finish writing the response body.
	<-opener.done
	assert.Contains(t, responseBody, "Authentication successful")
}

func TestCallbackServer_ClosesAfterReceivingCode(t *testing.T) {
	// After auth completes, the server must be shut down.
	// Verify by checking that a second request to the same port is refused.
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	opener := &mockBrowserOpener{port: port, code: "code"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	_, err := auth.Authenticate(context.Background())
	require.NoError(t, err)

	// Give the server a moment to fully shut down.
	time.Sleep(50 * time.Millisecond)

	// Attempting to connect to the port should now fail.
	conn, dialErr := net.DialTimeout("tcp", fmt.Sprintf("localhost:%d", port), 200*time.Millisecond)
	if dialErr == nil {
		conn.Close()
		t.Error("expected server to be shut down, but connection succeeded")
	}
}

// ---- Unit Tests: Authenticator orchestration ----

func TestAuthenticator_HappyPath(t *testing.T) {
	port := freePort(t)
	dir := t.TempDir()
	storage := core.NewFileTokenStorage(filepath.Join(dir, "token.json"))
	opener := &mockBrowserOpener{port: port, code: "happy-code"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	tok, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "access-token", tok.AccessToken)

	// Token must be persisted.
	loaded, err := storage.Load()
	require.NoError(t, err)
	assert.Equal(t, "access-token", loaded.AccessToken)
}

func TestAuthenticator_AlreadyAuthenticated_NoBrowserOpened(t *testing.T) {
	dir := t.TempDir()
	storage := core.NewFileTokenStorage(filepath.Join(dir, "token.json"))
	require.NoError(t, storage.Save(validToken()))

	browserCalled := false
	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: &trackingBrowserOpener{called: &browserCalled},
		Storage: storage,
	}

	tok, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, tok)
	assert.False(t, browserCalled)
}

func TestAuthenticator_BrowserOpenFails_URLPrintedFlowContinues(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: &fallbackBrowserOpener{port: port, code: "browser-fail-code"},
		Storage: storage,
		Port:    port,
	}

	tok, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, tok)
}

func TestAuthenticator_ExchangeFailReturnsError(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	opener := &mockBrowserOpener{port: port, code: "bad-code"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{exchangeErr: errors.New("invalid_grant")},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	_, err := auth.Authenticate(context.Background())
	assert.ErrorContains(t, err, "exchange code")
}

func TestAuthenticator_TokenSaveFailReturnsError(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken, saveErr: errors.New("no space left")}
	opener := &mockBrowserOpener{port: port, code: "code"}

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: validToken()},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	_, err := auth.Authenticate(context.Background())
	assert.ErrorContains(t, err, "save token")
}

func TestAuthenticator_ContextCancellationBeforeCode(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: &noopBrowserOpener{},
		Storage: storage,
		Port:    port,
	}

	_, err := auth.Authenticate(ctx)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

// ---- Integration Tests: FileTokenStorage ----

func TestFileTokenStorage_WritesAndReadsBack(t *testing.T) {
	dir := t.TempDir()
	s := core.NewFileTokenStorage(filepath.Join(dir, "token.json"))

	want := &oauth2.Token{
		AccessToken:  "int-access",
		RefreshToken: "int-refresh",
		Expiry:       time.Now().Add(1 * time.Hour).Truncate(time.Second),
	}
	require.NoError(t, s.Save(want))

	got, err := s.Load()
	require.NoError(t, err)
	assert.Equal(t, want.AccessToken, got.AccessToken)
	assert.Equal(t, want.RefreshToken, got.RefreshToken)
}

func TestFileTokenStorage_ErrorWhenFileDoesNotExist(t *testing.T) {
	s := core.NewFileTokenStorage(filepath.Join(t.TempDir(), "nonexistent.json"))
	_, err := s.Load()
	assert.ErrorIs(t, err, core.ErrNoToken)
}

func TestFileTokenStorage_ErrorOnMalformedJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token.json")
	require.NoError(t, os.WriteFile(path, []byte("not-json-at-all{{{"), 0o600))

	_, err := core.NewFileTokenStorage(path).Load()
	assert.ErrorContains(t, err, "parse token file")
}

func TestFileTokenStorage_EmptyObjectIsNoToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token.json")
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))

	_, err := core.NewFileTokenStorage(path).Load()
	assert.ErrorIs(t, err, core.ErrNoToken)
}

func TestFileTokenStorage_ExpiryEvaluatedAtLoadTime(t *testing.T) {
	dir := t.TempDir()
	s := core.NewFileTokenStorage(filepath.Join(dir, "token.json"))
	require.NoError(t, s.Save(expiredToken()))

	tok, err := s.Load()
	require.NoError(t, err)
	assert.False(t, tok.Valid(), "loaded expired token must report invalid")
}

func TestFileTokenStorage_SaveEmailPreservesToken(t *testing.T) {
	dir := t.TempDir()
	s := core.NewFileTokenStorage(filepath.Join(dir, "token.json"))

	require.NoError(t, s.Save(validToken()))
	require.NoError(t, s.SaveEmail("user@example.com"))

	email, err := s.LoadEmail()
	require.NoError(t, err)
	assert.Equal(t, "user@example.com", email)

	tok, err := s.Load()
	require.NoError(t, err)
	assert.Equal(t, "access-token", tok.AccessToken)
}

// ---- Integration Tests: CallbackServer + Authenticator end-to-end ----

func TestAuthenticator_EndToEnd_FullCallbackFlow(t *testing.T) {
	port := freePort(t)
	dir := t.TempDir()
	storage := core.NewFileTokenStorage(filepath.Join(dir, "token.json"))

	want := &oauth2.Token{
		AccessToken:  "e2e-access",
		RefreshToken: "e2e-refresh",
		Expiry:       time.Now().Add(1 * time.Hour),
	}

	opener := &mockBrowserOpener{port: port, code: "e2e-code"}
	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{token: want},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}

	got, err := auth.Authenticate(context.Background())
	require.NoError(t, err)
	assert.Equal(t, want.AccessToken, got.AccessToken)

	loaded, err := storage.Load()
	require.NoError(t, err)
	assert.Equal(t, want.AccessToken, loaded.AccessToken)
}

// ---- Contract Tests: OAuth URL parameters ----

func TestContract_AuthURL_HasRequiredParams(t *testing.T) {
	cfg := &oauth2.Config{
		ClientID:     "test-client-id",
		ClientSecret: "test-client-secret",
		Scopes:       []string{"https://www.googleapis.com/auth/drive.readonly"},
		RedirectURL:  "http://localhost:8080/callback",
		Endpoint: oauth2.Endpoint{
			AuthURL:  "https://accounts.google.com/o/oauth2/auth",
			TokenURL: "https://oauth2.googleapis.com/token",
		},
	}

	authURL := cfg.AuthCodeURL("test-state", oauth2.AccessTypeOffline)
	u, err := url.Parse(authURL)
	require.NoError(t, err)

	q := u.Query()
	assert.Equal(t, "test-client-id", q.Get("client_id"))
	assert.Equal(t, "http://localhost:8080/callback", q.Get("redirect_uri"))
	assert.Equal(t, "test-state", q.Get("state"))
	assert.Equal(t, "code", q.Get("response_type"))
}

func TestContract_ScopeMatchesDriveReadonly(t *testing.T) {
	cfg := &oauth2.Config{
		ClientID:    "test-client-id",
		Scopes:      []string{"https://www.googleapis.com/auth/drive.readonly"},
		RedirectURL: "http://localhost:8080/callback",
		Endpoint: oauth2.Endpoint{
			AuthURL: "https://accounts.google.com/o/oauth2/auth",
		},
	}

	authURL := cfg.AuthCodeURL("state")
	u, _ := url.Parse(authURL)
	assert.Contains(t, u.Query().Get("scope"), "https://www.googleapis.com/auth/drive.readonly")
}

func TestContract_RedirectURIMatchesCallbackPort(t *testing.T) {
	cfg := &oauth2.Config{
		ClientID:    "test-client-id",
		RedirectURL: "http://localhost:8080/callback",
		Endpoint: oauth2.Endpoint{
			AuthURL: "https://accounts.google.com/o/oauth2/auth",
		},
	}

	authURL := cfg.AuthCodeURL("state")
	u, _ := url.Parse(authURL)
	assert.Equal(t, "http://localhost:8080/callback", u.Query().Get("redirect_uri"))
}

func TestContract_TokenResponseFields(t *testing.T) {
	tok := &oauth2.Token{
		AccessToken:  "access",
		RefreshToken: "refresh",
		Expiry:       time.Now().Add(1 * time.Hour),
		TokenType:    "Bearer",
	}
	assert.NotEmpty(t, tok.AccessToken)
	assert.NotEmpty(t, tok.RefreshToken)
	assert.True(t, tok.Valid())
	assert.Equal(t, "Bearer", tok.TokenType)
}

// ---- Negative / Edge Case Tests ----

func TestEdge_UserClosesWithoutAuth_ContextTimesOut(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: &noopBrowserOpener{},
		Storage: storage,
		Port:    port,
	}

	_, err := auth.Authenticate(ctx)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestEdge_PortAlreadyInUse_SecondFails(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port

	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	auth := &core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: &noopBrowserOpener{},
		Storage: storage,
		Port:    port,
	}

	_, err = auth.Authenticate(context.Background())
	assert.ErrorIs(t, err, core.ErrPortInUse)
}

func TestEdge_TokenFileEmptyJSON_TreatedAsNoToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token.json")
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))

	_, err := core.NewFileTokenStorage(path).Load()
	assert.ErrorIs(t, err, core.ErrNoToken)
}

func TestEdge_TokenFileCorrupted_ParseError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token.json")
	require.NoError(t, os.WriteFile(path, []byte("corrupted!!!"), 0o600))

	_, err := core.NewFileTokenStorage(path).Load()
	assert.ErrorContains(t, err, "parse token file")
}

func TestEdge_StateMissingFromCallback(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	opener := &mockBrowserOpener{port: port, code: "code", noState: true}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := (&core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}).Authenticate(ctx)

	assert.ErrorIs(t, err, core.ErrStateMismatch)
}

func TestEdge_StateMismatchInCallback(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}
	opener := &mockBrowserOpener{port: port, code: "code", wrongState: true}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := (&core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: opener,
		Storage: storage,
		Port:    port,
	}).Authenticate(ctx)

	assert.ErrorIs(t, err, core.ErrStateMismatch)
}

func TestEdge_AlreadyCancelledContext(t *testing.T) {
	port := freePort(t)
	storage := &mockTokenStorage{loadErr: core.ErrNoToken}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := (&core.Authenticator{
		Config:  &mockOAuthConfig{},
		Browser: &noopBrowserOpener{},
		Storage: storage,
		Port:    port,
	}).Authenticate(ctx)

	assert.ErrorIs(t, err, context.Canceled)
}
