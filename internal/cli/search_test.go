package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

	repo := db.NewHistoryRepo(database)
	if _, err = repo.Insert(db.HistoryEntry{TimestampMS: 1000, Command: "echo ok"}); err != nil {
		t.Fatalf("repo.Insert() error: %v", err)
	}

	if err = database.Close(); err != nil {
		t.Fatalf("database.Close() error: %v", err)
	}

	searchDB, err := openSearchDatabase(dbPath)
	if err != nil {
		t.Fatalf("openSearchDatabase() error: %v", err)
	}

	defer func() { _ = searchDB.Close() }()

	entries, err := db.NewHistoryRepo(searchDB).FetchCandidates(10, false, db.FailFilterInclude)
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

	entries, err := db.NewHistoryRepo(database).ListAll()
	if err != nil {
		t.Fatalf("ListAll() error: %v", err)
	}

	if len(entries) != 1 {
		t.Fatalf("ListAll() returned %d entries, want 1", len(entries))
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

	err := db.WithDatabaseWriteLock(context.Background(), dbPath, func() error {
		database, err := openSearchDatabase(dbPath)
		if err == nil {
			_ = database.Close()
		}

		return err
	})
	if !errors.Is(err, db.ErrDatabaseWriteLockTimeout) {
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
