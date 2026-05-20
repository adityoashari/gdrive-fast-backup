package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"gdrive-fast-backup/core"
)

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show authentication status",
	Long:  "Shows whether you are authenticated with Google Drive and which account is active.",
	RunE:  runStatus,
}

func init() {
	rootCmd.AddCommand(statusCmd)
}

func runStatus(_ *cobra.Command, _ []string) error {
	storage := core.NewFileTokenStorage(tokenPath())

	token, err := storage.Load()
	if err != nil {
		if errors.Is(err, core.ErrNoToken) {
			fmt.Println("Status: not authenticated")
			fmt.Println("Run 'gdfb auth' to authenticate.")
			return nil
		}
		return fmt.Errorf("load token: %w", err)
	}

	if !token.Valid() {
		fmt.Println("Status: token expired")
		fmt.Println("Run 'gdfb auth' to re-authenticate.")
		return nil
	}

	email, _ := storage.LoadEmail()
	if email == "" {
		// Email not cached (e.g. token was stored before email fetch was fixed).
		// Fetch it live from Drive and cache it for future calls.
		if cfg := buildOAuthConfig(); cfg != nil {
			if fetched, err := fetchUserEmail(context.Background(), cfg, token); err == nil {
				email = fetched
				_ = storage.SaveEmail(email)
			}
		}
	}

	if email != "" {
		fmt.Printf("Status: authenticated as %s\n", email)
	} else {
		fmt.Println("Status: authenticated")
	}

	return nil
}
