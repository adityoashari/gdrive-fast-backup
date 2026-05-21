package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/oauth2"

	"gdrive-fast-backup/core"
	"gdrive-fast-backup/providers/gdrive"
)

var destFolderCmd = &cobra.Command{
	Use:   "dest-folder [dest]",
	Short: "Clone Google Drive folder structure to a local destination",
	Long: `Clones the Google Drive folder structure (folders only, no files) to the
destination directory.

If no destination is given, the current directory is used. Existing folders are
skipped without error. A summary of created and skipped folders is always shown.

Examples:
  gdfb dest-folder
  gdfb dest-folder ~/backup
  gdfb dest-folder ~/backup --ls`,
	Args: cobra.MaximumNArgs(1),
	RunE: runDestFolder,
}

var destLsFlag bool

func init() {
	rootCmd.AddCommand(destFolderCmd)
	destFolderCmd.Flags().BoolVar(&destLsFlag, "ls", false, "Show the Drive folder tree after cloning")
}

func runDestFolder(cmd *cobra.Command, args []string) error {
	dest := "."
	if len(args) == 1 {
		dest = args[0]
	}

	absDest, err := filepath.Abs(dest)
	if err != nil {
		return fmt.Errorf("resolve destination: %w", err)
	}

	if info, statErr := os.Stat(absDest); statErr != nil {
		fmt.Fprintf(cmd.OutOrStdout(), "Destination folder %q does not exist. Create it? [y/N] ", absDest)
		answer, scanErr := bufio.NewReader(os.Stdin).ReadString('\n')
		if scanErr != nil {
			return fmt.Errorf("read input: %w", scanErr)
		}
		if strings.ToLower(strings.TrimSpace(answer)) != "y" {
			return fmt.Errorf("aborted")
		}
		if mkErr := os.MkdirAll(absDest, 0755); mkErr != nil {
			return fmt.Errorf("create destination %q: %w", absDest, mkErr)
		}
	} else if !info.IsDir() {
		return fmt.Errorf("destination %q exists but is not a directory", absDest)
	}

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
	tokenSource := oauthCfg.TokenSource(ctx, token)
	client := oauth2.NewClient(ctx, tokenSource)
	if refreshed, terr := tokenSource.Token(); terr == nil {
		_ = storage.Save(refreshed)
	}

	provider := gdrive.New(client)
	rootName, _ := provider.GetRootFolderName(ctx)
	if rootName == "" {
		rootName = "My Drive"
	}

	fmt.Fprintln(cmd.ErrOrStderr(), "Note: this command clones folder structure only — no files are downloaded.")
	fmt.Fprintln(cmd.ErrOrStderr(), "Fetching folder structure...")

	tree, err := core.BuildTreeFromLister(ctx, provider, "root", rootName)
	if err != nil {
		return fmt.Errorf("list drive: %w", err)
	}

	fmt.Fprintf(cmd.ErrOrStderr(), "Cloning to: %s\n\n", absDest)

	report, err := core.CloneFolders(tree, absDest)
	if err != nil {
		return fmt.Errorf("clone folders: %w", err)
	}

	fmt.Printf("Done.\n")
	fmt.Printf("  Folders created: %d\n", report.Created)
	fmt.Printf("  Folders skipped: %d\n", report.Skipped)

	if destLsFlag {
		fmt.Println()
		core.PrintFolderComparison(os.Stdout, tree, absDest)
	}

	return nil
}
