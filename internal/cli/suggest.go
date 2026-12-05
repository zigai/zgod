package cli

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
)

const (
	defaultSuggestLimit = 1
	maxSuggestLimit     = 1000
)

func registerSuggestCommand(root *cobra.Command) {
	suggestCmd := &cobra.Command{
		Use:     "suggest",
		Short:   "Suggest history commands for the current directory and prefix",
		GroupID: "core",
		RunE:    runSuggest,
		Long: "Return deduplicated command suggestions ranked by current directory, " +
			"git repository root, and global history.",
		Example: "  zgod suggest --prefix 'git '\n" +
			"  zgod suggest --cwd /path/to/repo --limit 50 --null\n" +
			"  zgod suggest --prefix 'cargo ' --limit 1 --skip-exact --single-line --exclude-global",
	}
	suggestCmd.Flags().
		String("cwd", "", "Directory to prioritize (defaults to current working directory)")
	suggestCmd.Flags().
		String("repo-root", "", "Repository root directory (defaults to nearest .git parent)")
	suggestCmd.Flags().String("prefix", "", "Case-sensitive command prefix to match")
	suggestCmd.Flags().String("session", "", "Session ID used with --include-last-fail")
	suggestCmd.Flags().Int("limit", defaultSuggestLimit, "Maximum suggestions to print (1–1000)")
	suggestCmd.Flags().
		Bool("include-last-fail", false, "Prepend the latest command in --session when it failed")
	suggestCmd.Flags().Bool("skip-exact", false, "Omit commands identical to --prefix")
	suggestCmd.Flags().
		Bool("single-line", false, "Omit multiline commands and enforce suggest.max_length")
	suggestCmd.Flags().
		Bool("exclude-global", false, "Apply suggest.exclude_global globs to global fallback results")
	suggestCmd.Flags().
		Bool("null", false, "Separate suggestions with NUL bytes instead of newlines")
	root.AddCommand(suggestCmd)
}

func validateSuggest(cmd *cobra.Command) error {
	limit, _ := cmd.Flags().GetInt("limit")
	if cmd.Flags().Changed("limit") && (limit < 1 || limit > maxSuggestLimit) {
		return fmt.Errorf("%w: --limit must be between 1 and %d", errUsage, maxSuggestLimit)
	}

	return nil
}

func runSuggest(cmd *cobra.Command, _ []string) error {
	dbPath, suggestOpts, err := buildSuggestRequest(cmd)
	if err != nil {
		return err
	}

	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil
	}

	database, err := openSuggestDatabase(dbPath)
	if err != nil {
		return err
	}

	defer func() { _ = database.Close() }()

	results, err := db.NewHistoryRepo(database).Suggest(cmd.Context(), suggestOpts)
	if err != nil {
		return fmt.Errorf("suggesting history: %w", err)
	}

	return writeSuggestions(cmd, results, flagBool(cmd, "null"))
}

// openSuggestDatabase skips the history column check that search does: suggest runs on
// every keystroke, and a missing or malformed history table fails its query loudly.
func openSuggestDatabase(dbPath string) (*sql.DB, error) {
	database, err := db.OpenReadOnly(dbPath)
	if err != nil {
		return nil, fmt.Errorf("opening suggest database read-only %q: %w", dbPath, err)
	}

	if err = db.ValidateSupportedSchemaVersion(database); err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("validating history schema version: %w", err)
	}

	return database, nil
}

func buildSuggestRequest(cmd *cobra.Command) (string, db.SuggestOptions, error) {
	// Shells run suggest while the user types in any directory, so an untrusted
	// ./.zgod.toml must not redirect it to another database.
	opts := configOptions(cmd)
	opts.NoCreate = true
	opts.NoLocalConfig = true

	cfg, err := config.LoadWithOptions(opts)
	if err != nil {
		return "", db.SuggestOptions{}, fmt.Errorf("loading configuration: %w", err)
	}

	cwd := flagString(cmd, "cwd")
	if cwd == "" {
		cwd, err = os.Getwd()
		if err != nil {
			return "", db.SuggestOptions{}, fmt.Errorf("getting current directory: %w", err)
		}
	}

	repoRoot := flagString(cmd, "repo-root")
	if repoRoot == "" && cfg.Suggest.UseRepoRoot {
		repoRoot = findGitRoot(cwd)
	}

	dbPath, err := cfg.DatabasePath()
	if err != nil {
		return "", db.SuggestOptions{}, fmt.Errorf("resolving database: %w", err)
	}

	limit, _ := cmd.Flags().GetInt("limit")
	singleLine := flagBool(cmd, "single-line")

	maxLength := 0
	if singleLine {
		maxLength = cfg.Suggest.MaxLength
	}

	var excludeGlobal []string
	if flagBool(cmd, "exclude-global") {
		excludeGlobal = cfg.Suggest.ExcludeGlobal
	}

	return dbPath, db.SuggestOptions{
		CWD:             cwd,
		RepoRoot:        repoRoot,
		Prefix:          flagString(cmd, "prefix"),
		SessionID:       flagString(cmd, "session"),
		Limit:           limit,
		IncludeLastFail: flagBool(cmd, "include-last-fail"),
		SkipExact:       flagBool(cmd, "skip-exact"),
		SingleLine:      singleLine,
		MaxLength:       maxLength,
		ExcludeGlobal:   excludeGlobal,
	}, nil
}

func writeSuggestions(cmd *cobra.Command, results []string, nullDelimited bool) error {
	out := cmd.OutOrStdout()

	for _, suggestion := range results {
		if nullDelimited {
			if _, err := fmt.Fprintf(out, "%s\x00", suggestion); err != nil {
				return fmt.Errorf("writing suggestion: %w", err)
			}

			continue
		}

		if _, err := fmt.Fprintln(out, suggestion); err != nil {
			return fmt.Errorf("writing suggestion: %w", err)
		}
	}

	return nil
}

func findGitRoot(startDir string) string {
	if startDir == "" {
		return ""
	}

	dir := filepath.Clean(startDir)
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}

		dir = parent
	}
}
