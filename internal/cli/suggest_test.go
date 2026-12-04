package cli

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zigai/zgod/internal/db"
)

func TestSuggestCommandRanksDirectoryRepoAndGlobalWithNullOutput(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "history.db")
	repoRoot := filepath.Join(tmp, "project")
	subDir := filepath.Join(repoRoot, "sub")
	otherDir := filepath.Join(tmp, "other")

	if err := os.MkdirAll(filepath.Join(repoRoot, ".git"), 0o750); err != nil {
		t.Fatalf("MkdirAll(.git) error: %v", err)
	}

	if err := os.MkdirAll(subDir, 0o750); err != nil {
		t.Fatalf("MkdirAll(sub) error: %v", err)
	}

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	repo := db.NewHistoryRepo(database)
	for _, entry := range []db.HistoryEntry{
		{TimestampMS: 100, ExitCode: 0, Command: "just test\n--verbose", Directory: subDir, SessionID: "s1"},
		{TimestampMS: 200, ExitCode: 0, Command: "just check", Directory: repoRoot, SessionID: "s1"},
		{TimestampMS: 300, ExitCode: 0, Command: "just build", Directory: otherDir, SessionID: "s2"},
		{TimestampMS: 400, ExitCode: 1, Command: "just typo", Directory: subDir, SessionID: "s1"},
	} {
		if _, err := repo.Insert(entry); err != nil {
			t.Fatalf("Insert(%q) error: %v", entry.Command, err)
		}
	}

	_ = database.Close()

	var stdout, stderr bytes.Buffer

	code := execute(
		[]string{
			"suggest",
			"--no-config",
			"--set", "db.path=" + `"` + filepath.ToSlash(dbPath) + `"`,
			"--cwd", subDir,
			"--session", "s1",
			"--include-last-fail",
			"--limit", "10",
			"--null",
		},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if code != 0 {
		t.Fatalf("execute(suggest) code = %d, stderr = %s", code, stderr.String())
	}

	want := "just typo\x00just test\n--verbose\x00just check\x00just build\x00"
	if stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}
}

func TestSuggestCommandRejectsInvalidLimit(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := execute(
		[]string{"suggest", "--no-config", "--limit", "0"},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if code != 2 {
		t.Fatalf("execute(suggest --limit 0) code = %d, want 2 (stderr=%s)", code, stderr.String())
	}
}

func TestSuggestCommandHandlesMissingAndInvalidDatabases(t *testing.T) {
	cases := []struct {
		name     string
		prepare  func(t *testing.T, dbPath string)
		wantCode int
	}{
		{name: "missing", prepare: func(*testing.T, string) {}, wantCode: 0},
		{
			name: "empty",
			prepare: func(t *testing.T, dbPath string) {
				t.Helper()

				if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantCode: 1,
		},
		{
			name: "corrupt",
			prepare: func(t *testing.T, dbPath string) {
				t.Helper()

				if err := os.WriteFile(dbPath, []byte("not a sqlite database"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantCode: 1,
		},
		{
			name: "wrong schema",
			prepare: func(t *testing.T, dbPath string) {
				t.Helper()
				execSuggestTestSQL(
					t,
					dbPath,
					`CREATE TABLE history (id INTEGER PRIMARY KEY, command TEXT)`,
				)
			},
			wantCode: 1,
		},
		{
			name: "newer schema version",
			prepare: func(t *testing.T, dbPath string) {
				t.Helper()

				database, err := db.Open(dbPath)
				if err != nil {
					t.Fatal(err)
				}

				_ = database.Close()

				execSuggestTestSQL(t, dbPath, `PRAGMA user_version = 99`)
			},
			wantCode: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "history.db")
			tc.prepare(t, dbPath)

			var stdout, stderr bytes.Buffer

			code := execute(
				[]string{
					"suggest",
					"--no-config",
					"--set", "db.path=" + `"` + filepath.ToSlash(dbPath) + `"`,
					"--prefix", "git ",
				},
				strings.NewReader(""),
				&stdout,
				&stderr,
			)
			if code != tc.wantCode {
				t.Fatalf(
					"execute(suggest) code = %d, want %d (stderr=%s)",
					code,
					tc.wantCode,
					stderr.String(),
				)
			}

			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}

			if tc.wantCode == 0 {
				if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("suggest created the missing database: %v", err)
				}
			}
		})
	}
}

func execSuggestTestSQL(t *testing.T, dbPath string, statement string) {
	t.Helper()

	database, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = database.Close() }()

	if _, err = database.ExecContext(t.Context(), statement); err != nil {
		t.Fatal(err)
	}
}
