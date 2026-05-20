package cmd

import (
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "gdfb",
	Short: "Fast Google Drive backup to a local destination",
	Long: `gdfb downloads your Google Drive files and folders to a local destination
with parallel workers, resume capability, and graceful quota management.`,
}

// Execute runs the root command.
func Execute() {
	err := rootCmd.Execute()
	if err != nil {
		os.Exit(1)
	}
}

// tokenPath returns the default path for the OAuth token + profile file.
func tokenPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".gdfb-token.json"
	}
	return filepath.Join(home, ".config", "gdfb", "token.json")
}

// credentialsFilePath returns the path where a user-provided credentials.json is expected.
// func credentialsFilePath() string {
// 	home, err := os.UserHomeDir()
// 	if err != nil {
// 		return ".gdfb-credentials.json"
// 	}
// 	return filepath.Join(home, ".config", "gdfb", "credentials.json")
// }
