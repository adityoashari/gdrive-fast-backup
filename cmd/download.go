package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
	"golang.org/x/oauth2"

	"gdrive-fast-backup/core"
	"gdrive-fast-backup/providers/gdrive"
)

var downloadCmd = &cobra.Command{
	Use:   "download",
	Short: "Download Google Drive files to a local destination",
	Long: `Downloads Google Drive files and folders to a local destination with
parallel workers and resume capability.

Examples:
  gdfb download
  gdfb download --dest-folder ~/backup --workers 8 --force-ext
  gdfb download --dest-folder ~/backup --folder_ids id1,id2 --file_ids id1,id2 --force-download`,
	RunE: runDownload,
}

var (
	dlDestFolder    string
	dlFolderIDs     string
	dlFileIDs       string
	dlWorkers       int
	dlForceExt      bool
	dlQuiet         bool
	dlForceDownload bool
)

func init() {
	rootCmd.AddCommand(downloadCmd)
	downloadCmd.Flags().StringVar(&dlDestFolder, "dest-folder", "", "Destination folder path (created if missing)")
	downloadCmd.Flags().StringVar(&dlFolderIDs, "folder_ids", "", "Comma-separated folder IDs to download")
	downloadCmd.Flags().StringVar(&dlFileIDs, "file_ids", "", "Comma-separated file IDs to download")
	downloadCmd.Flags().IntVar(&dlWorkers, "workers", 4, "Number of parallel download workers (1–8)")
	downloadCmd.Flags().BoolVar(&dlForceExt, "force-ext", false, "Append extension from MIME type when missing")
	downloadCmd.Flags().BoolVar(&dlQuiet, "quite", false, "Suppress progress bars; show only summary")
	downloadCmd.Flags().BoolVar(&dlForceDownload, "force-download", false, "Re-download files that already exist locally")
}

func runDownload(cmd *cobra.Command, _ []string) error {
	stdin := bufio.NewReader(os.Stdin)
	out := cmd.OutOrStdout()

	// ── 1. Authentication check ──────────────────────────────────────────────
	storage := core.NewFileTokenStorage(tokenPath())
	token, err := storage.Load()
	if err != nil {
		if errors.Is(err, core.ErrNoToken) {
			fmt.Fprintln(out, "Not authenticated. Starting authentication flow...")
			if authErr := triggerAuth(cmd); authErr != nil {
				return fmt.Errorf("authentication failed: %w", authErr)
			}
			token, err = storage.Load()
			if err != nil {
				return fmt.Errorf("load token after auth: %w", err)
			}
		} else {
			return fmt.Errorf("load token: %w", err)
		}
	}

	// ── 2. Destination folder ────────────────────────────────────────────────
	dest := dlDestFolder
	if dest == "" {
		fmt.Fprint(out, "Enter destination folder path (default: .): ")
		line, scanErr := stdin.ReadString('\n')
		if scanErr != nil {
			return fmt.Errorf("read input: %w", scanErr)
		}
		dest = strings.TrimSpace(line)
		if dest == "" {
			dest = "."
		}
	}

	absDest, err := filepath.Abs(dest)
	if err != nil {
		return fmt.Errorf("resolve destination: %w", err)
	}

	if info, statErr := os.Stat(absDest); statErr != nil {
		fmt.Fprintf(out, "Destination %q does not exist. Create it? [y/N] ", absDest)
		answer, scanErr := stdin.ReadString('\n')
		if scanErr != nil {
			return fmt.Errorf("read input: %w", scanErr)
		}
		if strings.ToLower(strings.TrimSpace(answer)) != "y" {
			return fmt.Errorf("aborted")
		}
		if mkErr := os.MkdirAll(absDest, 0o755); mkErr != nil {
			return fmt.Errorf("create destination: %w", mkErr)
		}
	} else if !info.IsDir() {
		return fmt.Errorf("destination %q exists but is not a directory", absDest)
	}

	// ── 3. Build provider ────────────────────────────────────────────────────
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

	// ── 4. Clone folder structure ─────────────────────────────────────────────
	fmt.Fprintln(out, "Fetching Drive structure...")
	tree, err := core.BuildTreeFromLister(ctx, provider, "root", rootName)
	if err != nil {
		return fmt.Errorf("fetch drive structure: %w", err)
	}

	fmt.Fprintf(out, "Cloning folder structure to: %s\n", absDest)
	if _, err := core.CloneFolders(tree, absDest); err != nil {
		return fmt.Errorf("clone folders: %w", err)
	}

	// ── 5. Build manifest ────────────────────────────────────────────────────
	manifest := core.BuildManifest(tree, absDest)

	// Apply ID filters from flags.
	folderIDs := splitCSV(dlFolderIDs)
	fileIDs := splitCSV(dlFileIDs)
	if len(folderIDs) > 0 || len(fileIDs) > 0 {
		manifest = core.FilterByIDs(manifest, fileIDs, folderIDs)
	}

	fmt.Fprintf(out, "Found %d file(s) to download.\n\n", len(manifest))

	// ── 6. Confirm download ──────────────────────────────────────────────────
	// Only prompt when no specific IDs were provided via flags.
	if len(folderIDs) == 0 && len(fileIDs) == 0 {
		fmt.Fprint(out, "Download all files? [y/n] ")
		answer, scanErr := stdin.ReadString('\n')
		if scanErr != nil {
			return fmt.Errorf("read input: %w", scanErr)
		}
		answer = strings.ToLower(strings.TrimSpace(answer))

		if answer != "y" {
			fmt.Fprint(out, "Cancel download or select specific files? [cancel/select] ")
			choice, scanErr := stdin.ReadString('\n')
			if scanErr != nil {
				return fmt.Errorf("read input: %w", scanErr)
			}
			choice = strings.ToLower(strings.TrimSpace(choice))
			if choice == "cancel" || choice == "" {
				fmt.Fprintln(out, "Download cancelled.")
				return nil
			}
			// Prompt for IDs.
			fmt.Fprint(out, "Enter folder IDs (comma-separated, or leave blank): ")
			fLine, _ := stdin.ReadString('\n')
			fmt.Fprint(out, "Enter file IDs (comma-separated, or leave blank): ")
			fiLine, _ := stdin.ReadString('\n')
			folderIDs = splitCSV(strings.TrimSpace(fLine))
			fileIDs = splitCSV(strings.TrimSpace(fiLine))

			if len(folderIDs) == 0 && len(fileIDs) == 0 {
				fmt.Fprint(out, "No IDs entered. Cancel download or download all files? [cancel/all] ")
				confirm, scanErr := stdin.ReadString('\n')
				if scanErr != nil {
					return fmt.Errorf("read input: %w", scanErr)
				}
				confirm = strings.ToLower(strings.TrimSpace(confirm))
				if confirm != "all" {
					fmt.Fprintln(out, "Download cancelled.")
					return nil
				}
			}

			manifest = core.FilterByIDs(manifest, fileIDs, folderIDs)
			fmt.Fprintf(out, "Downloading %d file(s).\n\n", len(manifest))
		}
	}

	if len(manifest) == 0 {
		fmt.Fprintln(out, "Nothing to download.")
		return nil
	}

	// ── 7. Set up logging ────────────────────────────────────────────────────
	logsBase := filepath.Join(filepath.Dir(tokenPath()), "logs")
	logger, err := core.NewDownloadLogger(logsBase)
	if err != nil {
		return fmt.Errorf("init logger: %w", err)
	}
	defer logger.Close()

	// ── 8. Download ──────────────────────────────────────────────────────────
	fmt.Fprintln(out, "Starting download...")

	var totalSize int64
	for _, e := range manifest {
		totalSize += e.Size
	}

	var summary core.DownloadSummary

	if dlQuiet {
		dl := core.NewDownloader(provider, logger, core.DownloadOptions{
			Workers:       dlWorkers,
			ForceDownload: dlForceDownload,
			ForceExt:      dlForceExt,
		})
		summary, err = dl.Run(ctx, manifest)
		if err != nil {
			return fmt.Errorf("download: %w", err)
		}
	} else {
		progCh := make(chan core.FileProgress, 64)

		dl := core.NewDownloader(provider, logger, core.DownloadOptions{
			Workers:       dlWorkers,
			ForceDownload: dlForceDownload,
			ForceExt:      dlForceExt,
			OnProgress: func(p core.FileProgress) {
				progCh <- p
			},
		})

		// Run downloads in a goroutine; close progCh when done so the TUI exits.
		go func() {
			summary, err = dl.Run(ctx, manifest)
			close(progCh)
		}()

		model := newProgressModel(progCh, totalSize)
		if _, teaErr := tea.NewProgram(model).Run(); teaErr != nil {
			return fmt.Errorf("progress UI: %w", teaErr)
		}
		// dl.Run result is available here due to happens-before: close(progCh) → channel
		// drain → tea.Quit → tea.NewProgram.Run() returns.
		if err != nil {
			return fmt.Errorf("download: %w", err)
		}
	}

	// ── 9. Summary ───────────────────────────────────────────────────────────
	fmt.Fprintf(out, "\n%s\n", core.FormatSummary(summary))
	fmt.Fprintf(out, "Logs written to: %s\n", logger.Dir)
	return nil
}

// triggerAuth runs the auth flow programmatically (reuses auth command logic).
func triggerAuth(cmd *cobra.Command) error {
	return runAuth(cmd, nil)
}

// splitCSV splits a comma-separated string into trimmed non-empty tokens.
func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
