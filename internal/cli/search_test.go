package cli

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/muesli/termenv"
	"github.com/spf13/cobra"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
)

func TestOpenSearchDatabaseCreatesMissingDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "missing.db")

	database, err := openSearchDatabase(dbPath)
	if err != nil {
		t.Fatalf("openSearchDatabase() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	if err = db.ValidateHistorySchema(database); err != nil {
		t.Fatalf("ValidateHistorySchema() error: %v", err)
	}
}

func TestOpenSearchDatabaseReadsExistingDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	store := db.NewHistoryStore(database)
	if _, err = store.Insert(db.HistoryEntry{TimestampMS: 1000, Command: "echo ok"}); err != nil {
		t.Fatalf("store.Insert() error: %v", err)
	}

	if err = database.Close(); err != nil {
		t.Fatalf("database.Close() error: %v", err)
	}

	searchDB, err := openSearchDatabase(dbPath)
	if err != nil {
		t.Fatalf("openSearchDatabase() error: %v", err)
	}

	defer func() { _ = searchDB.Close() }()

	entries, err := db.NewHistoryStore(searchDB).FetchCandidates(
		db.CandidateOptions{Limit: 10, Dedupe: false, FailFilter: db.FailFilterInclude},
	)
	if err != nil {
		t.Fatalf("FetchCandidates() error: %v", err)
	}

	if len(entries) != 1 || entries[0].Command != "echo ok" {
		t.Fatalf("FetchCandidates() = %+v, want echo ok", entries)
	}
}

func TestOpenSearchDatabaseRejectsExistingEmptyDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "empty.db")

	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatalf("creating empty database file: %v", err)
	}

	database, err := openSearchDatabase(dbPath)
	if err == nil {
		_ = database.Close()

		t.Fatal("openSearchDatabase() should reject an existing empty database")
	}

	if !strings.Contains(err.Error(), "validating history schema") {
		t.Fatalf("openSearchDatabase() error = %v, want history schema validation error", err)
	}
}

func TestOpenSearchDatabaseRejectsExistingWrongSchema(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "wrong-schema.db")

	database, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open() error: %v", err)
	}

	if _, err = database.ExecContext(
		context.Background(),
		`CREATE TABLE history (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			command TEXT NOT NULL
		)`,
	); err != nil {
		t.Fatalf("creating wrong history schema: %v", err)
	}

	if err = database.Close(); err != nil {
		t.Fatalf("database.Close() error: %v", err)
	}

	searchDB, err := openSearchDatabase(dbPath)
	if err == nil {
		_ = searchDB.Close()

		t.Fatal("openSearchDatabase() should reject an existing database with the wrong schema")
	}

	if !strings.Contains(err.Error(), "validating history schema") {
		t.Fatalf("openSearchDatabase() error = %v, want history schema validation error", err)
	}
}

func TestDrainPendingRecordsForSearchFlushesQueuedRecords(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")

	queued := db.HistoryEntry{
		TimestampMS: 1234,
		DurationMS:  56,
		ExitCode:    7,
		Command:     "queued for search",
		Directory:   "/tmp",
		SessionID:   "session-1",
		Hostname:    "host-1",
	}
	if err := queuePendingRecord(dbPath, queued); err != nil {
		t.Fatalf("queuePendingRecord() error: %v", err)
	}

	assertPendingRecordCount(t, dbPath, 1)

	if err := drainPendingRecordsForSearch(dbPath); err != nil {
		t.Fatalf("drainPendingRecordsForSearch() error: %v", err)
	}

	assertPendingRecordCount(t, dbPath, 0)

	database, err := openSearchDatabase(dbPath)
	if err != nil {
		t.Fatalf("openSearchDatabase() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	entries, err := db.NewHistoryStore(database).List()
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}

	if len(entries) != 1 {
		t.Fatalf("List() returned %d entries, want 1", len(entries))
	}

	got := entries[0]
	got.ID = 0

	if got != queued {
		t.Fatalf("flushed entry = %+v, want %+v", got, queued)
	}
}

func TestOpenSearchDatabaseCreatesMissingDatabaseUnderWriteLock(t *testing.T) {
	originalTimeout := recordWriteLockTimeout
	recordWriteLockTimeout = 50 * time.Millisecond

	t.Cleanup(func() { recordWriteLockTimeout = originalTimeout })

	dbPath := filepath.Join(t.TempDir(), "history.db")

	err := db.WithWriteLock(context.Background(), dbPath, func() error {
		database, err := openSearchDatabase(dbPath)
		if err == nil {
			_ = database.Close()
		}

		return err
	})
	if !errors.Is(err, db.ErrWriteLockTimeout) {
		t.Fatalf("openSearchDatabase() under a held write lock error = %v, want lock timeout", err)
	}

	if _, err = os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("database created without the write lock: %v", err)
	}
}

func TestFetchSearchOutputDrainsRecordsQueuedBeforeDatabaseExists(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")
	queued := db.HistoryEntry{TimestampMS: 1, Command: "queued first"}

	if err := queuePendingRecord(dbPath, queued); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.DB.Path = dbPath

	entries, err := fetchSearchOutput(cfg, t.TempDir())
	if err != nil {
		t.Fatalf("fetchSearchOutput() error: %v", err)
	}

	if len(entries) != 1 || entries[0].Command != queued.Command {
		t.Fatalf("fetchSearchOutput() = %+v, want queued record", entries)
	}
}

func TestFetchSearchOutputWithoutHistoryDoesNotCreateDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")

	cfg := config.Default()
	cfg.DB.Path = dbPath

	entries, err := fetchSearchOutput(cfg, t.TempDir())
	if err != nil || len(entries) != 0 {
		t.Fatalf("fetchSearchOutput() = %+v, error: %v", entries, err)
	}

	if _, err = os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("empty search created a database: %v", err)
	}
}

func TestSearchConfigValidatesIncompleteQueriesOnlyForOutput(t *testing.T) {
	for _, test := range []struct{ mode, query string }{
		{"regex", "echo (foo"},
		{"glob", "ls [a"},
	} {
		t.Run(test.mode, func(t *testing.T) {
			for _, output := range []string{"--shell", "--json"} {
				root := newRootCommand()

				cmd, _, err := root.Find([]string{"search"})
				if err != nil {
					t.Fatal(err)
				}

				if err = cmd.ParseFlags([]string{
					"--no-config",
					"--set", fmt.Sprintf("display.default_mode=%q", test.mode),
					"--query", test.query,
					output,
				}); err != nil {
					t.Fatal(err)
				}

				_, err = searchConfig(cmd)
				if output == "--shell" && err != nil {
					t.Fatalf("interactive search rejected seed query %q: %v", test.query, err)
				}

				if output == "--json" && !errors.Is(err, errUsage) {
					t.Fatalf("JSON search error = %v, want usage error", err)
				}
			}
		})
	}
}

func TestSearchIsInteractiveRequiresOutputTTYOrShellFlag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pty tests need a Unix terminal")
	}

	ttyIn, slaveIn, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = ttyIn.Close()
		_ = slaveIn.Close()
	}()

	ttyOut, slaveOut, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = ttyOut.Close()
		_ = slaveOut.Close()
	}()

	for _, args := range [][]string{
		{"search", "--height", "5"},
		{"search", "--query", "git"},
		{"search", "--height", "5", "--query", "git"},
	} {
		root := newRootCommand()

		var out bytes.Buffer

		root.SetIn(slaveIn)
		root.SetOut(&out)

		cmd, _, findErr := root.Find([]string{"search"})
		if findErr != nil {
			t.Fatal(findErr)
		}

		if parseErr := cmd.ParseFlags(args[1:]); parseErr != nil {
			t.Fatal(parseErr)
		}

		if searchIsInteractive(cmd) {
			t.Fatalf("%v treated redirected stdout as interactive", args)
		}
	}

	root := newRootCommand()
	root.SetIn(slaveIn)
	root.SetOut(slaveOut)

	cmd, _, err := root.Find([]string{"search"})
	if err != nil {
		t.Fatal(err)
	}

	if !searchIsInteractive(cmd) {
		t.Fatal("TTY stdin + TTY stdout should be interactive")
	}
}

func TestSearchAndSuggestWorkFromDeletedWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permits deleting the current working directory")
	}

	dbPath := filepath.Join(t.TempDir(), "history.db")
	executeSuccessfully(
		t,
		[]string{
			"record",
			"--no-config",
			"--set",
			fmt.Sprintf("db.path=%q", dbPath),
			"--command",
			"echo alive",
		},
		"",
		&bytes.Buffer{},
		&bytes.Buffer{},
	)

	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.Mkdir(victim, 0o750); err != nil {
		t.Fatal(err)
	}

	t.Chdir(victim)

	if err := os.RemoveAll(victim); err != nil {
		t.Fatal(err)
	}

	var out, diagnostics bytes.Buffer
	executeSuccessfully(
		t,
		[]string{"search", "--no-config", "--set", fmt.Sprintf("db.path=%q", dbPath)},
		"",
		&out,
		&diagnostics,
	)

	if strings.TrimSpace(out.String()) != "echo alive" {
		t.Fatalf("search output from deleted cwd = %q, want echo alive", out.String())
	}

	out.Reset()
	diagnostics.Reset()
	executeSuccessfully(
		t,
		[]string{
			"suggest",
			"--no-config",
			"--set",
			fmt.Sprintf("db.path=%q", dbPath),
			"--prefix",
			"echo",
		},
		"",
		&out,
		&diagnostics,
	)

	if strings.TrimSpace(out.String()) != "echo alive" {
		t.Fatalf("suggest output from deleted cwd = %q, want echo alive", out.String())
	}
}

func TestSearchShortFlagsAndModeCompletion(t *testing.T) {
	root := newRootCommand()

	cmd, _, err := root.Find([]string{"search"})
	if err != nil {
		t.Fatal(err)
	}

	if err = cmd.ParseFlags(
		[]string{"-q", "git status", "-m", "regex", "-l", "20", "-h", "7"},
	); err != nil {
		t.Fatal(err)
	}

	if got := flagString(cmd, "query"); got != "git status" {
		t.Fatalf("--query = %q, want %q", got, "git status")
	}

	if got := flagString(cmd, "mode"); got != "regex" {
		t.Fatalf("--mode = %q, want %q", got, "regex")
	}

	limit, err := cmd.Flags().GetInt("limit")
	if err != nil || limit != 20 {
		t.Fatalf("--limit = %d, err=%v, want 20", limit, err)
	}

	height, err := cmd.Flags().GetInt("height")
	if err != nil || height != 7 {
		t.Fatalf("--height = %d, err=%v, want 7", height, err)
	}

	completion, ok := cmd.GetFlagCompletionFunc("mode")
	if !ok {
		t.Fatal("search --mode completion is not registered")
	}

	values, directive := completion(cmd, nil, "")

	want := []string{"fuzzy", "regex", "glob"}
	if len(values) != len(want) {
		t.Fatalf("mode completions = %v, want %v", values, want)
	}

	for i := range want {
		if values[i] != want[i] {
			t.Fatalf("mode completions = %v, want %v", values, want)
		}
	}

	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("mode completion directive = %v, want NoFileComp", directive)
	}
}

func TestDetectColorProfileHonorsNoColorEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pty tests need a Unix terminal")
	}

	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = master.Close()
		_ = slave.Close()
	}()

	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("NO_COLOR", "")
	t.Setenv("CLICOLOR", "")

	out := termenv.NewOutput(slave)
	if got := detectColorProfile(out); got != termenv.ANSI {
		t.Fatalf("default profile = %v, want ANSI", got)
	}

	t.Setenv("NO_COLOR", "1")

	if got := detectColorProfile(termenv.NewOutput(slave)); got != termenv.Ascii {
		t.Fatalf("NO_COLOR=1 profile = %v, want Ascii", got)
	}

	t.Setenv("NO_COLOR", "")
	t.Setenv("CLICOLOR", "0")

	if got := detectColorProfile(termenv.NewOutput(slave)); got != termenv.Ascii {
		t.Fatalf("CLICOLOR=0 profile = %v, want Ascii", got)
	}

	t.Setenv("CLICOLOR", "")
	t.Setenv("TERM", "dumb")

	if got := detectColorProfile(termenv.NewOutput(slave)); got != termenv.Ascii {
		t.Fatalf("TERM=dumb profile = %v, want Ascii", got)
	}
}

func TestParseCursorPositionReport(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		wantRow int
		wantOK  bool
	}{
		{name: "top left", input: "\x1b[1;1R", wantRow: 0, wantOK: true},
		{name: "mid screen", input: "\x1b[12;34R", wantRow: 11, wantOK: true},
		{name: "prefixed noise", input: "abc\x1b[5;2R", wantRow: 4, wantOK: true},
		{name: "zero row invalid", input: "\x1b[0;1R", wantRow: 0, wantOK: false},
		{name: "zero col invalid", input: "\x1b[2;0R", wantRow: 0, wantOK: false},
		{name: "truncated", input: "\x1b[5;2", wantRow: 0, wantOK: false},
		{name: "non-cpr csi", input: "\x1b[5;2H", wantRow: 0, wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gotRow, gotOK := parseCursorPositionReport([]byte(tc.input))
			if gotRow != tc.wantRow || gotOK != tc.wantOK {
				t.Fatalf(
					"parseCursorPositionReport(%q) = (%d, %t), want (%d, %t)",
					tc.input,
					gotRow,
					gotOK,
					tc.wantRow,
					tc.wantOK,
				)
			}
		})
	}
}
