package cli

import (
	"context"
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
		Use:   "suggest",
		Short: "Suggest history commands for the current directory and prefix",
		RunE:  runSuggest,
		Long: "Return deduplicated command suggestions ranked by current directory,\n" +
			"git repository root, and global history.",
		Example: "  zgod suggest --prefix 'git '\n" +
			"  zgod suggest --cwd /path/to/repo --limit 50 --null\n" +
			"  zgod suggest --prefix 'cargo ' --limit 1 --skip-exact\n" +
			"  zgod suggest --prefix 'cargo ' --single-line --exclude-global\n" +
			"  zgod suggest --serve --skip-exact --exclude-global",
	}
	suggestCmd.Flags().
		String("cwd", "", "Prioritize commands from `dir` (defaults to current working directory)")
	suggestCmd.Flags().
		String("repo-root", "", "Repository root `dir` (defaults to nearest .git parent)")
	suggestCmd.Flags().
		StringP("prefix", "p", "", "Match commands starting with `text` (case-sensitive)")
	suggestCmd.Flags().
		String("session", "", "Session `id` for session-aware ranking and --include-last-fail")
	suggestCmd.Flags().
		String("prev-command", "", "Previous `command` in the current session for transition ranking")
	suggestCmd.Flags().
		IntP("limit", "l", defaultSuggestLimit, "Maximum suggestions to print (`1-1000`)")
	suggestCmd.Flags().
		Bool("include-last-fail", false, "Prepend the latest command in --session when it failed")
	suggestCmd.Flags().Bool("skip-exact", false, "Omit commands identical to --prefix")
	suggestCmd.Flags().
		Bool("single-line", false, "Omit multiline commands and enforce suggest.max_length (in characters)")
	suggestCmd.Flags().
		Bool("exclude-global", false, "Apply suggest.exclude_global globs to global fallback results")
	suggestCmd.Flags().
		Bool("null", false, "Separate suggestions with NUL bytes instead of newlines")
	suggestCmd.Flags().
		Bool("serve", false, "Answer single-line suggestion requests from stdin until Q or EOF "+
			"(for shell integrations)")
	_ = suggestCmd.MarkFlagDirname("cwd")
	_ = suggestCmd.MarkFlagDirname("repo-root")
	root.AddCommand(suggestCmd)
}

func validateSuggest(cmd *cobra.Command) error {
	limit, _ := cmd.Flags().GetInt("limit")
	if cmd.Flags().Changed("limit") && (limit < 1 || limit > maxSuggestLimit) {
		return fmt.Errorf("%w: --limit must be between 1 and %d", errUsage, maxSuggestLimit)
	}

	if !flagBool(cmd, "serve") {
		return nil
	}

	if cmd.Flags().Changed("limit") && limit != 1 {
		return fmt.Errorf(
			"%w: --serve answers one suggestion per request; omit --limit or use 1",
			errUsage,
		)
	}

	disallowedWithServe := []string{
		"cwd",
		"repo-root",
		"prefix",
		"session",
		"prev-command",
		"include-last-fail",
		"null",
	}
	for _, name := range disallowedWithServe {
		if cmd.Flags().Changed(name) {
			return fmt.Errorf("%w: --%s cannot be combined with --serve", errUsage, name)
		}
	}

	if cmd.Flags().Changed("single-line") && !flagBool(cmd, "single-line") {
		return fmt.Errorf("%w: --serve always omits multiline commands", errUsage)
	}

	return nil
}

func runSuggest(cmd *cobra.Command, _ []string) error {
	if flagBool(cmd, "serve") {
		return runSuggestServer(cmd)
	}

	dbPath, suggestOpts, err := buildSuggestRequest(cmd)
	if err != nil {
		return err
	}

	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil
	}

	database, err := openSuggestDatabase(cmd.Context(), dbPath)
	if err != nil {
		return err
	}

	defer func() { _ = database.Close() }()

	results, err := db.NewHistoryStore(database).Suggest(cmd.Context(), suggestOpts)
	if err != nil {
		return fmt.Errorf("suggesting history: %w", err)
	}

	return writeSuggestions(cmd, results, flagBool(cmd, "null"))
}

// openSuggestDatabase skips the history column check that search does: suggest runs on
// every keystroke, and a missing or malformed history table fails its query loudly.
func openSuggestDatabase(ctx context.Context, dbPath string) (*sql.DB, error) {
	database, err := db.OpenReadOnly(ctx, dbPath)
	if err != nil {
		return nil, fmt.Errorf("opening suggest database read-only %q: %w", dbPath, err)
	}

	if err = db.ValidateSupportedSchemaVersion(ctx, database); err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("validating history schema version: %w", err)
	}

	return database, nil
}

func buildSuggestRequest(cmd *cobra.Command) (string, db.SuggestOptions, error) {
	cfg, dbPath, err := loadSuggestConfig(cmd)
	if err != nil {
		return "", db.SuggestOptions{}, err
	}

	cwd := flagString(cmd, "cwd")
	if cwd == "" {
		cwd = currentWorkingDir(cmd.ErrOrStderr())
	}

	repoRoot := flagString(cmd, "repo-root")
	if repoRoot == "" && cfg.Suggest.UseRepoRoot {
		repoRoot = gitRoot(cwd)
	}

	limit, _ := cmd.Flags().GetInt("limit")
	suggestOpts := suggestFilterOptions(cmd, cfg, limit, flagBool(cmd, "single-line"))
	suggestOpts.CWD = cwd
	suggestOpts.RepoRoot = repoRoot
	suggestOpts.Prefix = flagString(cmd, "prefix")
	suggestOpts.SessionID = flagString(cmd, "session")
	suggestOpts.PrevCommand = flagString(cmd, "prev-command")
	suggestOpts.IncludeLastFail = flagBool(cmd, "include-last-fail")

	return dbPath, suggestOpts, nil
}

func loadSuggestConfig(cmd *cobra.Command) (config.Config, string, error) {
	// Shells run suggest while the user types in any directory, so an untrusted
	// ./.zgod.toml must not redirect it to another database.
	opts := configOptions(cmd)
	opts.NoLocalConfig = true

	cfg, err := config.LoadWithOptions(opts)
	if err != nil {
		return config.Config{}, "", fmt.Errorf("loading configuration: %w", err)
	}

	dbPath, err := cfg.DatabasePath()
	if err != nil {
		return config.Config{}, "", fmt.Errorf("resolving database: %w", err)
	}

	return cfg, dbPath, nil
}

func suggestFilterOptions(
	cmd *cobra.Command,
	cfg config.Config,
	limit int,
	singleLine bool,
) db.SuggestOptions {
	maxLength := 0
	if singleLine {
		maxLength = cfg.Suggest.MaxLength
	}

	var excludeGlobal []string
	if flagBool(cmd, "exclude-global") {
		excludeGlobal = cfg.Suggest.ExcludeGlobal
	}

	return db.SuggestOptions{
		Limit:         limit,
		SkipExact:     flagBool(cmd, "skip-exact"),
		SingleLine:    singleLine,
		MaxLength:     maxLength,
		ExcludeGlobal: excludeGlobal,
	}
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

func gitRoot(startDir string) string {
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
