package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"gdrive-fast-backup/core"
)

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Authenticate with Google Drive",
	Long: `Opens a browser window to authenticate with your Google account
and stores a token at ~/.config/gdfb/token.json.

Use --logout to remove the stored token.`,
	RunE: runAuth,
}

var logoutFlag bool

func init() {
	rootCmd.AddCommand(authCmd)
	authCmd.Flags().BoolVar(&logoutFlag, "logout", false, "Remove the stored authentication token")
}

func runAuth(cmd *cobra.Command, _ []string) error {
	path := tokenPath()
	storage := core.NewFileTokenStorage(path)

	if logoutFlag {
		return runLogout(storage)
	}

	oauthCfg := buildOAuthConfig()

	// If already authenticated, report it without re-running the flow.
	if tok, err := storage.Load(); err == nil && tok.Valid() {
		email, _ := storage.LoadEmail()
		if email != "" {
			fmt.Printf("Already authenticated as %s\n", email)
		} else {
			fmt.Println("Already authenticated. Run 'gdfb status' for details.")
		}
		return nil
	}

	fmt.Println("Opening browser for authentication...")

	auth := &core.Authenticator{
		Config:  oauthCfg,
		Browser: &osBrowserOpener{},
		Storage: storage,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	token, err := auth.Authenticate(ctx)
	if err != nil {
		return fmt.Errorf("authentication failed: %w", err)
	}

	email, err := fetchUserEmail(ctx, oauthCfg, token)
	if err == nil && email != "" {
		_ = storage.SaveEmail(email)
		fmt.Printf("Authentication successful! Signed in as %s\n", email)
	} else {
		fmt.Println("Authentication successful!")
	}

	return nil
}

func runLogout(storage *core.FileTokenStorage) error {
	if err := storage.Delete(); err != nil {
		return fmt.Errorf("logout failed: %w", err)
	}
	fmt.Println("Logged out successfully.")
	return nil
}

// buildOAuthConfig constructs the OAuth2 config using build-time credentials.
func buildOAuthConfig() *oauth2.Config {
	return &oauth2.Config{
		ClientID:     core.BundledClientID,
		ClientSecret: core.BundledClientSecret,
		Scopes:       []string{"https://www.googleapis.com/auth/drive.readonly"},
		RedirectURL:  "http://localhost:8080/callback",
		Endpoint:     google.Endpoint,
	}
}

// fetchUserEmail retrieves the authenticated user's email via the Drive about endpoint.
// drive.readonly scope covers this — no extra scope needed.
func fetchUserEmail(ctx context.Context, cfg *oauth2.Config, token *oauth2.Token) (string, error) {
	client := cfg.Client(ctx, token)
	var resp *http.Response
	var err error
	resp, err = client.Get("https://www.googleapis.com/drive/v3/about?fields=user")
	if err != nil {
		return "", fmt.Errorf("fetch user info: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("drive API returned status %d", resp.StatusCode)
	}

	var about struct {
		User struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&about); err != nil {
		return "", fmt.Errorf("decode user info: %w", err)
	}
	if about.User.EmailAddress == "" {
		return "", fmt.Errorf("empty email address in response")
	}
	return about.User.EmailAddress, nil
}

// osBrowserOpener opens a URL using the OS default browser.
type osBrowserOpener struct{}

func (o *osBrowserOpener) Open(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
