package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/term"
	"github.com/muesli/termenv"
	"github.com/spf13/cobra"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/tui"
)

const (
	searchDefaultHeight       = 15
	searchExitCodeCanceled    = 1
	searchPendingDrainTimeout = 250 * time.Millisecond
)

var errUnexpectedModelType = errors.New("unexpected model type")

type searchSession struct {
	cfg             config.Config
	model           *tui.Model
	ttyIn           *os.File
	ttyOut          *os.File
	cleanup         func()
	restoreTerminal func()
}

func registerSearchCommand(root *cobra.Command) {
	searchCmd := &cobra.Command{
		Use:   "search",
		Short: "Search shell history",
		RunE:  runSearch,
		Long: "Search interactively when stdin and stdout are terminals.\n" +
			"When either stream is redirected, print matching commands as plain text.\n" +
			"Use --json for structured records or --shell for interactive shell integration.",
		Example: "  zgod search\n  zgod search --cwd=false --query git\n  zgod search --query git | head\n" +
			"  zgod search --json --mode regex --query '^git ' --limit 20",
	}
	searchCmd.Flags().Bool("cwd", false, "Filter by current directory")
	searchCmd.Flags().
		IntP("height", "h", 0, "Visible result lines in `1-1000` (default 15)")
	searchCmd.Flags().StringP("query", "q", "", "Initial search `text`")
	searchCmd.Flags().
		Bool("json", false, "Print matching history records as JSON without opening the UI")
	searchCmd.Flags().
		StringP(
			"mode",
			"m",
			"",
			"Match mode `fuzzy|regex|glob`: fuzzy (approximate), regex (regular expression), glob (wildcards)",
		)
	searchCmd.Flags().
		IntP("limit", "l", 0, "Maximum matching records to print in `1-100000` (default 1000)")
	searchCmd.Flags().
		Bool("shell", false, "Return select/execute on the first line and the selected command below; success exits 0")
	_ = searchCmd.RegisterFlagCompletionFunc(
		"mode",
		func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return []string{"fuzzy", "regex", "glob"}, cobra.ShellCompDirectiveNoFileComp
		},
	)
	root.AddCommand(searchCmd)
}

func runSearch(cmd *cobra.Command, _ []string) error {
	cfg, err := searchConfig(cmd)
	if err != nil {
		return err
	}

	if !searchIsInteractive(cmd) {
		return runSearchOutput(cmd, cfg)
	}

	exitCode, err := doSearch(cmd, cfg)
	if err != nil {
		if errors.Is(err, tea.ErrInterrupted) || errors.Is(err, tea.ErrProgramKilled) {
			return exitError{code: exitInterrupted}
		}

		return err
	}

	if exitCode != 0 {
		return exitError{code: exitCode}
	}

	return nil
}

func searchIsInteractive(cmd *cobra.Command) bool {
	if flagBool(cmd, "json") {
		return false
	}

	// Shell integration captures stdout but still needs the selection UI.
	if flagBool(cmd, "shell") {
		return true
	}

	return inputIsTerminal(cmd) && outputIsTerminal(cmd)
}

func searchConfig(cmd *cobra.Command) (config.Config, error) {
	cfg, err := config.LoadWithOptions(configOptions(cmd))
	if err != nil {
		return cfg, fmt.Errorf("loading configuration: %w", err)
	}

	if !searchIsInteractive(cmd) {
		if err := validateQuery(cfg.Display.DefaultMode, flagString(cmd, "query")); err != nil {
			return cfg, err
		}
	}

	return cfg, nil
}

func doSearch(cmd *cobra.Command, cfg config.Config) (int, error) {
	sigCtx, stopSignals := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	session, err := prepareSearchSession(cmd, cfg)
	if err != nil {
		return 0, err
	}

	defer session.cleanup()
	defer session.restoreTerminal()
	defer func() {
		if recovered := recover(); recovered != nil {
			session.restoreTerminal()

			panic(recovered)
		}
	}()

	if sigCtx.Err() != nil {
		return exitInterrupted, nil
	}

	shellMode := flagBool(cmd, "shell")
	if shellMode {
		_, _ = session.ttyOut.WriteString("\r\n")
	}

	if startRow, ok := queryCursorRow(sigCtx, session.ttyIn, session.ttyOut); ok {
		session.model.SetStartRow(startRow)
	}

	if sigCtx.Err() != nil {
		if shellMode {
			_, _ = session.ttyOut.WriteString("\x1b[A")
		}

		return exitInterrupted, nil
	}

	p := tea.NewProgram(
		session.model,
		tea.WithContext(sigCtx),
		tea.WithoutSignalHandler(),
		tea.WithInput(session.ttyIn),
		tea.WithOutput(session.ttyOut),
		tea.WithMouseCellMotion(),
	)

	finalModel, err := p.Run()
	if shellMode && err == nil {
		_, _ = session.ttyOut.WriteString("\x1b[A")
	}

	if err != nil {
		return 0, fmt.Errorf("running TUI: %w", err)
	}

	return resolveSearchResult(cmd, finalModel)
}

func prepareSearchSession(cmd *cobra.Command, cfg config.Config) (searchSession, error) {
	dbPath, err := cfg.DatabasePath()
	if err != nil {
		return searchSession{}, fmt.Errorf("resolving database path: %w", err)
	}

	if err = drainPendingRecordsForSearch(dbPath); err != nil {
		return searchSession{}, fmt.Errorf("draining pending history records: %w", err)
	}

	database, err := openSearchDatabase(dbPath)
	if err != nil {
		return searchSession{}, fmt.Errorf("opening database: %w", err)
	}

	cwdFlag, _ := cmd.Flags().GetBool("cwd")

	height, _ := cmd.Flags().GetInt("height")
	if !cmd.Flags().Changed("height") {
		height = searchDefaultHeight
	}

	query, _ := cmd.Flags().GetString("query")

	ttyIn, ttyOut, ttyCleanup, err := openTTY()
	if err != nil {
		_ = database.Close()
		return searchSession{}, fmt.Errorf("opening TTY: %w", err)
	}

	savedState, err := term.GetState(ttyIn.Fd())
	if err != nil {
		ttyCleanup()

		_ = database.Close()

		return searchSession{}, fmt.Errorf("reading terminal state: %w", err)
	}

	restoreTerminal := func() {
		_ = term.Restore(ttyIn.Fd(), savedState)
		_, _ = ttyOut.WriteString("\x1b[?25h\x1b[?1002l\x1b[?1003l\x1b[?1006l")
	}

	prepared := false
	defer func() {
		if !prepared {
			restoreTerminal()
			ttyCleanup()

			_ = database.Close()
		}
	}()

	// A preset profile stops NewOutput from probing the terminal before detectColorProfile does.
	output := termenv.NewOutput(ttyOut, termenv.WithProfile(termenv.Ascii))
	output.Profile = detectColorProfile(output)
	profile := output.Profile

	termenv.SetDefaultOutput(output)

	lipgloss.SetColorProfile(profile)

	renderer := lipgloss.NewRenderer(ttyOut, termenv.WithProfile(profile))
	renderer.SetColorProfile(profile)
	lipgloss.SetDefaultRenderer(renderer)

	cwd := currentWorkingDir(cmd.ErrOrStderr())

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return searchSession{}, fmt.Errorf("getting home directory: %w", err)
	}

	reservedTopRows := 0
	if flagBool(cmd, "shell") {
		reservedTopRows = 1
	}

	store := db.NewHistoryStore(database)
	model := tui.NewModel(cfg, store, tui.ModelOptions{
		CWD:             cwd,
		HomeDir:         homeDir,
		Height:          height,
		CWDMode:         cwdFlag,
		InitialQuery:    query,
		ReservedTopRows: reservedTopRows,
	})
	cleanup := func() {
		ttyCleanup()

		_ = database.Close()
	}

	prepared = true

	return searchSession{
		cfg:             cfg,
		model:           model,
		ttyIn:           ttyIn,
		ttyOut:          ttyOut,
		cleanup:         cleanup,
		restoreTerminal: restoreTerminal,
	}, nil
}

func detectColorProfile(out *termenv.Output) termenv.Profile {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" || out.EnvNoColor() {
		return termenv.Ascii
	}

	if out.EnvColorProfile() != termenv.Ascii {
		return termenv.ANSI
	}

	// termenv doesn't recognize every modern terminal in its static tables.
	colorterm := os.Getenv("COLORTERM")

	termEnv := os.Getenv("TERM")
	if colorterm == "truecolor" || colorterm == "24bit" || strings.Contains(termEnv, "ghostty") ||
		strings.Contains(termEnv, "256color") || strings.Contains(termEnv, "xterm") {
		return termenv.ANSI
	}

	return termenv.Ascii
}

func drainPendingRecordsForSearch(dbPath string) error {
	if _, err := os.Stat(pendingRecordsDir(dbPath)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		return fmt.Errorf("stating pending history directory: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), searchPendingDrainTimeout)
	defer cancel()

	err := db.WithWriteLock(ctx, dbPath, func() error {
		pendingPaths, err := pendingRecordPaths(dbPath)
		if err != nil || len(pendingPaths) == 0 {
			return err
		}

		return withRecordDatabase(dbPath, func(database *sql.DB) error {
			return drainPendingRecordsLocked(database, pendingPaths)
		})
	})
	if errors.Is(err, db.ErrWriteLockTimeout) || db.IsBusyError(err) {
		return nil
	}

	if err == nil {
		return nil
	}

	return fmt.Errorf("draining pending history records under database write lock: %w", err)
}

func openSearchDatabase(dbPath string) (*sql.DB, error) {
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		if err := createSearchDatabase(dbPath); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, fmt.Errorf("stating database file %q: %w", dbPath, err)
	}

	database, err := db.OpenReadOnly(context.Background(), dbPath)
	if err != nil {
		return nil, fmt.Errorf("opening search database read-only %q: %w", dbPath, err)
	}

	if err = db.ValidateSupportedSchemaVersion(context.Background(), database); err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("validating history schema version: %w", err)
	}

	if err = db.ValidateHistorySchema(database); err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("validating history schema: %w", err)
	}

	return database, nil
}

func createSearchDatabase(dbPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), recordWriteLockTimeout)
	defer cancel()

	// Recorders create the database under this lock; racing them can expose a partial file.
	err := db.WithWriteLock(ctx, dbPath, func() error {
		database, err := db.Open(dbPath)
		if err != nil {
			return fmt.Errorf("opening database: %w", err)
		}

		if err = database.Close(); err != nil {
			return fmt.Errorf("closing database: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("creating search database %q: %w", dbPath, err)
	}

	return nil
}

func resolveSearchResult(cmd *cobra.Command, finalModel tea.Model) (int, error) {
	m, ok := finalModel.(*tui.Model)
	if !ok {
		return 0, fmt.Errorf("%w: %T", errUnexpectedModelType, finalModel)
	}

	if m.Interrupted() {
		return exitInterrupted, nil
	}

	if m.Canceled() {
		return searchExitCodeCanceled, nil
	}

	selected := m.Selected()

	if flagBool(cmd, "shell") {
		action := "select"
		if m.Execute() {
			action = "execute"
		}

		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n%s", action, selected); err != nil {
			return 0, fmt.Errorf("writing shell result: %w", err)
		}

		return 0, nil
	}

	if _, err := fmt.Fprint(cmd.OutOrStdout(), selected); err != nil {
		return 0, fmt.Errorf("writing selection: %w", err)
	}

	return 0, nil
}

func parseCursorPositionReport(data []byte) (int, bool) {
	for i := 0; i+6 <= len(data); i++ {
		if data[i] != '\x1b' || data[i+1] != '[' {
			continue
		}

		row, next, ok := parsePositiveDecimal(data, i+2, ';')
		if !ok {
			continue
		}

		_, _, ok = parsePositiveDecimal(data, next, 'R')
		if !ok {
			continue
		}

		return row - 1, true
	}

	return 0, false
}

func parsePositiveDecimal(data []byte, start int, delim byte) (int, int, bool) {
	pos := start
	for pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
		pos++
	}

	if pos == start || pos >= len(data) || data[pos] != delim {
		return 0, 0, false
	}

	value, err := strconv.Atoi(string(data[start:pos]))
	if err != nil || value < 1 {
		return 0, 0, false
	}

	return value, pos + 1, true
}
