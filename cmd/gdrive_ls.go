package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/oauth2"

	"gdrive-fast-backup/core"
	"gdrive-fast-backup/providers/gdrive"
)

var gdriveLsCmd = &cobra.Command{
	Use:   "gdrive-ls",
	Short: "List Google Drive folder and file structure",
	Long: `Displays your Google Drive folder and file structure as a tree.

By default, prints a visual tree to the terminal. Use --export to output
NDJSON format suitable for piping or redirecting to a file.

Examples:
  gdfb gdrive-ls
  gdfb gdrive-ls --export
  gdfb gdrive-ls --export --pretty
  gdfb gdrive-ls --export > structure.ndjson
  gdfb gdrive-ls --folder-id <id>`,
	RunE: runGdriveLs,
}

var (
	exportFlag   bool
	prettyFlag   bool
	folderIDFlag string
)

func init() {
	rootCmd.AddCommand(gdriveLsCmd)
	gdriveLsCmd.Flags().BoolVar(&exportFlag, "export", false, "Output structure as NDJSON instead of tree")
	gdriveLsCmd.Flags().BoolVar(&prettyFlag, "pretty", false, "Pretty-print NDJSON output (requires --export)")
	gdriveLsCmd.Flags().StringVar(&folderIDFlag, "folder-id", "root", "Google Drive folder ID to list (default: root)")
}

func runGdriveLs(cmd *cobra.Command, _ []string) error {
	storage := core.NewFileTokenStorage(tokenPath())

	token, err := storage.Load()
	if err != nil {
		if errors.Is(err, core.ErrNoToken) {
			return fmt.Errorf("not authenticated — run 'gdfb auth' first")
		}
		return fmt.Errorf("load token: %w", err)
	}

	ctx := context.Background()
	oauthCfg := buildOAuthConfig()

	// Use a token source so expired tokens are refreshed transparently.
	tokenSource := oauthCfg.TokenSource(ctx, token)
	client := oauth2.NewClient(ctx, tokenSource)

	// Persist a refreshed token if it changed.
	if refreshed, terr := tokenSource.Token(); terr == nil {
		_ = storage.Save(refreshed)
	}

	provider := gdrive.New(client)

	folderID := folderIDFlag
	var rootName string
	if folderID == "root" {
		rootName, _ = provider.GetRootFolderName(ctx)
		if rootName == "" {
			rootName = "My Drive"
		}
	} else {
		rootName = folderID
	}

	fmt.Fprintln(cmd.ErrOrStderr(), "Fetching folder structure...")

	tree, err := core.BuildTreeFromLister(ctx, provider, folderID, rootName)
	if err != nil {
		return fmt.Errorf("list drive: %w", err)
	}

	if exportFlag {
		return core.WriteNDJSON(os.Stdout, tree, 0, "", prettyFlag)
	}

	if prettyFlag {
		fmt.Fprintln(cmd.ErrOrStderr(), "warning: --pretty has no effect without --export")
	}
	core.PrintTree(os.Stdout, tree)
	return nil
}
