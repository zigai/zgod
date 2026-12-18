package cli

import (
	"bufio"
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/paths"
)

func TestSuggestCommandRanksDirectoryRepoAndGlobalWithNullOutput(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "history.db")
	repoRoot := filepath.Join(tempDir, "project")
	subDir := filepath.Join(repoRoot, "sub")
	otherDir := filepath.Join(tempDir, "other")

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

	store := db.NewHistoryStore(database)
	for _, entry := range []db.HistoryEntry{
		{TimestampMS: 100, ExitCode: 0, Command: "just test\n--verbose", Directory: subDir, SessionID: "s1"},
		{TimestampMS: 200, ExitCode: 0, Command: "just check", Directory: repoRoot, SessionID: "s1"},
		{TimestampMS: 300, ExitCode: 0, Command: "just build", Directory: otherDir, SessionID: "s2"},
		{TimestampMS: 400, ExitCode: 1, Command: "just typo", Directory: subDir, SessionID: "s1"},
	} {
		if _, err := store.Insert(entry); err != nil {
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

func TestSuggestCommandIgnoresWorkingDirectoryConfigAndWritesNothing(t *testing.T) {
	base := setCLITestHomes(t)
	workDir := t.TempDir()
	t.Chdir(workDir)

	userConfig, err := paths.ConfigFile()
	if err != nil {
		t.Fatal(err)
	}

	userDB := filepath.Join(base, "user.db")
	localDB := filepath.Join(workDir, "local.db")

	if err = paths.EnsureParentDir(userConfig, 0o700); err != nil {
		t.Fatal(err)
	}

	for path, dbPath := range map[string]string{
		userConfig:                           userDB,
		filepath.Join(workDir, ".zgod.toml"): localDB,
	} {
		if err = os.WriteFile(
			path,
			fmt.Appendf(nil, "[db]\npath = %q\n", dbPath),
			0o600,
		); err != nil {
			t.Fatal(err)
		}
	}

	for dbPath, command := range map[string]string{userDB: "git status", localDB: "git push --force"} {
		database, err := db.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}

		if _, err = db.NewHistoryStore(database).Insert(
			db.HistoryEntry{TimestampMS: 100, Command: command, Directory: workDir},
		); err != nil {
			t.Fatal(err)
		}

		_ = database.Close()
	}

	if err = queuePendingRecord(
		userDB,
		db.HistoryEntry{TimestampMS: 200, Command: "git stash", Directory: workDir},
	); err != nil {
		t.Fatal(err)
	}

	before := snapshotSuggestTestTree(t, base)

	var out, diagnostics bytes.Buffer
	executeSuccessfully(
		t,
		[]string{"suggest", "--prefix", "git ", "--limit", "10"},
		"",
		&out,
		&diagnostics,
	)

	if got, want := out.String(), "git status\n"; got != want {
		t.Fatalf("suggest output = %q, want %q from the user database only", got, want)
	}

	if after := snapshotSuggestTestTree(t, base); !maps.Equal(before, after) {
		t.Fatalf("suggest changed files under %s:\nbefore: %v\nafter:  %v", base, before, after)
	}

	assertPendingRecordCount(t, userDB, 1)
}

// snapshotSuggestTestTree maps every file under root to its size and modification time. It
// skips the WAL index files SQLite creates for any reader of a WAL database.
func snapshotSuggestTestTree(t *testing.T, root string) map[string]string {
	t.Helper()

	files := map[string]string{}

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() ||
			strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stating %s: %w", path, err)
		}

		files[path] = fmt.Sprintf("%d %d", info.Size(), info.ModTime().UnixNano())

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return files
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

type suggestServeSession struct {
	t        *testing.T
	requests *io.PipeWriter
	replies  *bufio.Reader
	stderr   bytes.Buffer
	done     chan struct{}
	code     int
	seq      uint64
}

func startSuggestServe(t *testing.T, args ...string) *suggestServeSession {
	t.Helper()

	requestReader, requestWriter := io.Pipe()
	replyReader, replyWriter := io.Pipe()
	session := &suggestServeSession{
		t:        t,
		requests: requestWriter,
		replies:  bufio.NewReader(replyReader),
		done:     make(chan struct{}),
	}

	go func() {
		defer close(session.done)

		session.code = execute(
			append([]string{"suggest", "--serve", "--skip-exact"}, args...),
			requestReader,
			replyWriter,
			&session.stderr,
		)
		_ = requestReader.CloseWithError(io.ErrClosedPipe)
		_ = replyWriter.Close()
	}()

	t.Cleanup(func() {
		_ = requestWriter.Close()

		<-session.done
	})

	return session
}

func suggestServeDBArgs(dbPath string) []string {
	return []string{"--no-config", "--set", "db.path=" + `"` + filepath.ToSlash(dbPath) + `"`}
}

func (s *suggestServeSession) send(raw string) {
	s.t.Helper()

	if _, err := io.WriteString(s.requests, raw); err != nil {
		<-s.done
		s.t.Fatalf("writing request: %v (exit=%d, stderr=%s)", err, s.code, s.stderr.String())
	}
}

func (s *suggestServeSession) query(cwd string, prefix string) string {
	s.t.Helper()

	return s.queryFull(cwd, prefix, "", "", 0)
}

func (s *suggestServeSession) queryFull(
	cwd string,
	prefix string,
	sessionID string,
	prevCommand string,
	index int,
) string {
	s.t.Helper()

	s.seq++
	s.send(fmt.Sprintf(
		"S %d %d %d %d %d %d\n%s%s%s%s",
		s.seq,
		len(cwd),
		len(prefix),
		len(sessionID),
		len(prevCommand),
		index,
		cwd,
		prefix,
		sessionID,
		prevCommand,
	))

	return s.reply(s.seq)
}

func (s *suggestServeSession) reply(seq uint64) string {
	s.t.Helper()

	line, err := s.replies.ReadString('\n')
	if err != nil {
		<-s.done
		s.t.Fatalf("reading reply %d: %v (exit=%d, stderr=%s)", seq, err, s.code, s.stderr.String())
	}

	header := fmt.Sprintf("R %d", seq)

	body, found := strings.CutPrefix(strings.TrimSuffix(line, "\n"), header)
	if !found || (body != "" && body[0] != ' ') || body == " " {
		s.t.Fatalf("reply = %q, want %q followed by an optional suggestion", line, header)
	}

	return strings.TrimPrefix(body, " ")
}

func (s *suggestServeSession) finish(input string) (int, string) {
	s.t.Helper()

	// The write fails when the server stops reading partway through, as for a bad header.
	_, _ = io.WriteString(s.requests, input)

	_ = s.requests.Close()
	<-s.done

	return s.code, s.stderr.String()
}

func insertSuggestTestHistory(t *testing.T, dbPath string, entries ...db.HistoryEntry) {
	t.Helper()

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open(%s) error: %v", dbPath, err)
	}

	defer func() { _ = database.Close() }()

	store := db.NewHistoryStore(database)
	for _, entry := range entries {
		if _, err = store.Insert(entry); err != nil {
			t.Fatalf("Insert(%q) error: %v", entry.Command, err)
		}
	}
}

func TestSuggestServeAnswersSequentialRequests(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")
	spaced := "/work/a dir/é ü"

	insertSuggestTestHistory(t, dbPath,
		db.HistoryEntry{TimestampMS: 100, Command: "git status", Directory: spaced},
		db.HistoryEntry{TimestampMS: 200, Command: "git push", Directory: "/other"},
		db.HistoryEntry{TimestampMS: 300, Command: "echo héllo wörld", Directory: "/other"},
		db.HistoryEntry{TimestampMS: 400, Command: "echo  two  spaces ", Directory: "/other"},
		db.HistoryEntry{TimestampMS: 500, Command: "git log\n--oneline", Directory: spaced},
		db.HistoryEntry{TimestampMS: 600, Command: "S 9 0 1\nQ", Directory: "/other"},
	)

	server := startSuggestServe(t, suggestServeDBArgs(dbPath)...)

	for _, step := range []struct {
		cwd    string
		prefix string
		want   string
	}{
		{spaced, "git ", "git status"},
		{"/other", "git ", "git push"},
		{"/nowhere", "echo hé", "echo héllo wörld"},
		{"", "echo  t", "echo  two  spaces "},
		{"/nowhere", "zzz", ""},
		{"/nowhere", "git push", ""},
		{spaced, "git l", ""},
		{"/other", "S 9", ""},
		{"/other\nQ\n", "x\nQ\n", ""},
		{spaced, "git s", "git status"},
	} {
		if got := server.query(step.cwd, step.prefix); got != step.want {
			t.Fatalf("query(%q, %q) = %q, want %q", step.cwd, step.prefix, got, step.want)
		}
	}

	// Requests may end with a newline, and blank lines between them are skipped.
	server.send("\n\nS 77 0 3 0 0 0\ngit\n\n")

	if got := server.reply(77); got != "git push" {
		t.Fatalf("newline-terminated request = %q, want %q", got, "git push")
	}

	// Index cycling returns alternate suggestions and empty past the end.
	if got := server.queryFull(spaced, "git ", "", "", 1); got != "git push" {
		t.Fatalf("queryFull(index=1) = %q, want %q", got, "git push")
	}

	if got := server.queryFull(spaced, "git ", "", "", 2); got != "" {
		t.Fatalf("queryFull(index=2) = %q, want empty", got)
	}

	if code, stderr := server.finish("Q\n"); code != 0 || stderr != "" {
		t.Fatalf("Q exit = %d, stderr = %q; want 0 and no diagnostics", code, stderr)
	}
}

func TestSuggestServeEndsCleanlyAtEndOfInput(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")
	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "ls -la", Directory: "/"},
	)

	for _, tail := range []string{"", "S 2 1 3 0 0 0\n/l", "S 2 1 0 0 0"} {
		server := startSuggestServe(t, suggestServeDBArgs(dbPath)...)

		if got := server.query("/", "ls"); got != "ls -la" {
			t.Fatalf("query = %q, want %q", got, "ls -la")
		}

		if code, stderr := server.finish(tail); code != 0 || stderr != "" {
			t.Fatalf("EOF after %q: exit = %d, stderr = %q; want 0", tail, code, stderr)
		}
	}
}

func TestSuggestServeRejectsMalformedRequests(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")
	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "ls -la", Directory: "/"},
	)

	for _, header := range []string{
		"X 1 0 0 0 0 0",
		"S 1 0 0",
		"S 1 0 0 0 0 0 0",
		"S one 0 0 0 0 0",
		"S -1 0 0 0 0 0",
		"S 1 -1 0 0 0 0",
		"S 1 0 x 0 0 0",
		"S 1 0 2097152 0 0 0",
		"S 1 0 0 0 0 -1",
		"S 1 0 0 0 0 99",
		"S  1 0 0 0 0 0",
		"S " + strings.Repeat("1", 5000) + " 0 0 0 0 0",
	} {
		server := startSuggestServe(t, suggestServeDBArgs(dbPath)...)

		if got := server.query("/", "ls"); got != "ls -la" {
			t.Fatalf("query before %q = %q, want %q", header, got, "ls -la")
		}

		code, stderr := server.finish(header + "\nls")
		if code != 1 || !strings.Contains(stderr, "malformed suggest request") {
			t.Fatalf(
				"header %.40q: exit = %d, stderr = %q; want 1 and a malformed request error",
				header,
				code,
				stderr,
			)
		}
	}
}

func TestSuggestServeRejectsPerRequestFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--limit", "2"},
		{"--cwd", "/"},
		{"--repo-root", "/"},
		{"--prefix", "git"},
		{"--session", "s1"},
		{"--prev-command", "git add ."},
		{"--include-last-fail"},
		{"--null"},
		{"--single-line=false"},
	} {
		var stdout, stderr bytes.Buffer

		code := execute(
			append([]string{"suggest", "--no-config", "--serve"}, args...),
			strings.NewReader(""),
			&stdout,
			&stderr,
		)
		if code != 2 || stdout.Len() != 0 {
			t.Fatalf(
				"suggest --serve %v: exit = %d, stdout = %q; want usage error 2",
				args,
				code,
				stdout.String(),
			)
		}
	}
}

func TestSuggestServeIgnoresWorkingDirectoryConfigAndWritesNothing(t *testing.T) {
	base := setCLITestHomes(t)
	workDir := t.TempDir()
	t.Chdir(workDir)

	userConfig, err := paths.ConfigFile()
	if err != nil {
		t.Fatal(err)
	}

	userDB := filepath.Join(base, "user.db")
	localDB := filepath.Join(workDir, "local.db")

	if err = paths.EnsureParentDir(userConfig, 0o700); err != nil {
		t.Fatal(err)
	}

	for path, dbPath := range map[string]string{
		userConfig:                           userDB,
		filepath.Join(workDir, ".zgod.toml"): localDB,
	} {
		if err = os.WriteFile(
			path,
			fmt.Appendf(nil, "[db]\npath = %q\n", dbPath),
			0o600,
		); err != nil {
			t.Fatal(err)
		}
	}

	insertSuggestTestHistory(
		t,
		userDB,
		db.HistoryEntry{TimestampMS: 100, Command: "git status", Directory: workDir},
	)
	insertSuggestTestHistory(
		t,
		localDB,
		db.HistoryEntry{TimestampMS: 100, Command: "git push --force", Directory: workDir},
	)

	if err = queuePendingRecord(
		userDB,
		db.HistoryEntry{TimestampMS: 200, Command: "git stash", Directory: workDir},
	); err != nil {
		t.Fatal(err)
	}

	before := snapshotSuggestTestTree(t, base)
	server := startSuggestServe(t)

	for range 3 {
		if got := server.query(workDir, "git "); got != "git status" {
			t.Fatalf("query = %q, want %q from the user database only", got, "git status")
		}
	}

	if code, stderr := server.finish("Q\n"); code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, stderr)
	}

	if after := snapshotSuggestTestTree(t, base); !maps.Equal(before, after) {
		t.Fatalf(
			"suggest --serve changed files under %s:\nbefore: %v\nafter:  %v",
			base,
			before,
			after,
		)
	}

	assertPendingRecordCount(t, userDB, 1)
}

func TestSuggestServeSeesNewRecordsWithoutRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")
	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "ls", Directory: "/"},
	)

	server := startSuggestServe(t, suggestServeDBArgs(dbPath)...)
	if got := server.query("/src", "make "); got != "" {
		t.Fatalf("query before recording = %q, want no suggestion", got)
	}

	// An open writer keeps its commit in the WAL instead of checkpointing it on close.
	writer, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = writer.Close() }()

	if _, err = db.NewHistoryStore(writer).Insert(
		db.HistoryEntry{TimestampMS: 2, Command: "make build", Directory: "/src"},
	); err != nil {
		t.Fatal(err)
	}

	if info, statErr := os.Stat(dbPath + "-wal"); statErr != nil || info.Size() == 0 {
		t.Fatalf("expected the insert to stay in the WAL: %v", statErr)
	}

	if got := server.query("/src", "make "); got != "make build" {
		t.Fatalf("query after a WAL commit = %q, want %q", got, "make build")
	}

	var out, diagnostics bytes.Buffer
	executeSuccessfully(t, append(suggestServeDBArgs(dbPath),
		"record", "--command", "make test", "--directory", "/src", "--ts", "3s", "--exit-code", "0",
	), "", &out, &diagnostics)

	if got := server.query("/src", "make "); got != "make test" {
		t.Fatalf("query after zgod record = %q, want %q", got, "make test")
	}
}

func TestSuggestServeFollowsDatabaseFileChanges(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "history.db")
	server := startSuggestServe(t, suggestServeDBArgs(dbPath)...)

	if got := server.query("/", "make "); got != "" {
		t.Fatalf("query without a database = %q, want no suggestion", got)
	}

	if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("suggest --serve created the missing database: %v", err)
	}

	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "make created", Directory: "/"},
	)

	if got := server.query("/", "make "); got != "make created" {
		t.Fatalf("query after the database appeared = %q, want %q", got, "make created")
	}

	replacement := filepath.Join(dir, "replacement.db")
	insertSuggestTestHistory(
		t,
		replacement,
		db.HistoryEntry{TimestampMS: 1, Command: "make replaced", Directory: "/"},
	)

	if err := os.Rename(replacement, dbPath); err != nil {
		t.Fatal(err)
	}

	if got := server.query("/", "make "); got != "make replaced" {
		t.Fatalf("query after an atomic replace = %q, want %q", got, "make replaced")
	}

	execSuggestTestSQL(t, dbPath, `DELETE FROM history`)
	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 2, Command: "make vacuumed", Directory: "/"},
	)
	execSuggestTestSQL(t, dbPath, `VACUUM`)

	if got := server.query("/", "make "); got != "make vacuumed" {
		t.Fatalf("query after VACUUM = %q, want %q", got, "make vacuumed")
	}

	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}

	if got := server.query("/", "make "); got != "" {
		t.Fatalf("query after the database was deleted = %q, want no suggestion", got)
	}

	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "make recreated", Directory: "/"},
	)

	if got := server.query("/", "make "); got != "make recreated" {
		t.Fatalf("query after the database was recreated = %q, want %q", got, "make recreated")
	}

	if code, stderr := server.finish("Q\n"); code != 0 || stderr != "" {
		t.Fatalf("exit = %d, stderr = %q; want 0 and no diagnostics", code, stderr)
	}
}

func TestSuggestServeKeepsServingAfterQueryErrors(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")
	server := startSuggestServe(t, suggestServeDBArgs(dbPath)...)

	if err := os.WriteFile(dbPath, []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := server.query("/", "make "); got != "" {
		t.Fatalf("query on a corrupt database = %q, want no suggestion", got)
	}

	if err := os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}

	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "make fixed", Directory: "/"},
	)

	if got := server.query("/", "make "); got != "make fixed" {
		t.Fatalf("query after the database was fixed = %q, want %q", got, "make fixed")
	}

	if code, stderr := server.finish(
		"",
	); code != 0 ||
		!strings.Contains(stderr, "zgod suggest --serve:") {
		t.Fatalf(
			"exit = %d, stderr = %q; want 0 and the earlier query error reported",
			code,
			stderr,
		)
	}
}

func TestSuggestServeRefreshesRepoRootWhenDirectoryChanges(t *testing.T) {
	base := t.TempDir()
	dbPath := filepath.Join(base, "history.db")
	repoA := filepath.Join(base, "a")
	repoB := filepath.Join(base, "b")
	plain := filepath.Join(base, "plain")

	for _, dir := range []string{
		filepath.Join(repoA, ".git"), filepath.Join(repoA, "sub"),
		filepath.Join(repoB, ".git"), filepath.Join(repoB, "sub"),
		filepath.Join(plain, "child"),
	} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "make a", Directory: repoA},
		db.HistoryEntry{TimestampMS: 2, Command: "make b", Directory: repoB},
		db.HistoryEntry{
			TimestampMS: 3,
			Command:     "make child",
			Directory:   filepath.Join(plain, "child"),
		},
		db.HistoryEntry{
			TimestampMS: 4,
			Command:     "make newest",
			Directory:   filepath.Join(base, "elsewhere"),
		},
	)

	server := startSuggestServe(t, suggestServeDBArgs(dbPath)...)

	for _, step := range []struct {
		cwd  string
		want string
	}{
		{filepath.Join(repoA, "sub"), "make a"},
		{filepath.Join(repoA, "sub"), "make a"},
		{filepath.Join(repoB, "sub"), "make b"},
		{plain, "make newest"},
	} {
		if got := server.query(step.cwd, "make "); got != step.want {
			t.Fatalf("query from %s = %q, want %q", step.cwd, got, step.want)
		}
	}

	if err := os.Mkdir(filepath.Join(plain, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}

	if got := server.query(plain, "make "); got != "make child" {
		t.Fatalf("query after git init = %q, want the repository suggestion %q", got, "make child")
	}

	if err := os.Remove(filepath.Join(repoB, ".git")); err != nil {
		t.Fatal(err)
	}

	if got := server.query(filepath.Join(repoB, "sub"), "make "); got != "make newest" {
		t.Fatalf(
			"query after removing .git = %q, want the global suggestion %q",
			got,
			"make newest",
		)
	}

	ancestorRoot := filepath.Join(base, "ancestor")

	deepChild := filepath.Join(ancestorRoot, "sub", "deep")
	if err := os.MkdirAll(deepChild, 0o750); err != nil {
		t.Fatal(err)
	}

	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "make ancestor", Directory: ancestorRoot},
		db.HistoryEntry{
			TimestampMS: 6,
			Command:     "make global-newest",
			Directory:   filepath.Join(base, "global"),
		},
	)

	if got := server.query(deepChild, "make "); got != "make global-newest" {
		t.Fatalf("query before ancestor git init = %q, want %q", got, "make global-newest")
	}

	if err := os.Mkdir(filepath.Join(ancestorRoot, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}

	if got := server.query(deepChild, "make "); got != "make ancestor" {
		t.Fatalf("query after ancestor git init = %q, want %q", got, "make ancestor")
	}
}

func TestSuggestSupportsLegacy010DatabaseWithoutLatestCommand(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = rawDB.ExecContext(t.Context(), `
		CREATE TABLE history (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts_ms INTEGER NOT NULL,
			duration INTEGER NOT NULL DEFAULT 0,
			exit_code INTEGER NOT NULL DEFAULT 0,
			command TEXT NOT NULL,
			directory TEXT NOT NULL DEFAULT '',
			session_id TEXT NOT NULL DEFAULT '',
			hostname TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO history (ts_ms, command, directory)
		VALUES (1700000000000, 'echo legacy', '/other');
	`); err != nil {
		_ = rawDB.Close()

		t.Fatal(err)
	}

	if err = rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	var out, diagnostics bytes.Buffer
	executeSuccessfully(
		t,
		append(suggestServeDBArgs(dbPath), "suggest", "--cwd", t.TempDir(), "--prefix", "echo"),
		"",
		&out,
		&diagnostics,
	)

	if got := strings.TrimSpace(out.String()); got != "echo legacy" {
		t.Fatalf("suggest on 0.1.0 DB = %q, want %q", got, "echo legacy")
	}
}

func newSuggestBenchmarkDB(b *testing.B) (string, string) {
	b.Helper()

	dir := b.TempDir()
	dbPath := filepath.Join(dir, "history.db")

	database, err := db.Open(dbPath)
	if err != nil {
		b.Fatal(err)
	}

	defer func() { _ = database.Close() }()

	tx, err := database.BeginTx(b.Context(), nil)
	if err != nil {
		b.Fatal(err)
	}

	for i := range 20000 {
		if _, err = tx.ExecContext(
			b.Context(),
			`INSERT INTO history (ts_ms, duration, exit_code, command, directory, session_id, hostname)
			 VALUES (?, 0, 0, ?, ?, 's', 'h')`,
			i,
			fmt.Sprintf("cmd%d --flag %d", i%500, i),
			fmt.Sprintf("/home/user/project%d", i%40),
		); err != nil {
			b.Fatal(err)
		}
	}

	if err = tx.Commit(); err != nil {
		b.Fatal(err)
	}

	return dbPath, "/home/user/project7"
}

// BenchmarkSuggestServeRequest measures one keystroke's round trip through the server loop.
func BenchmarkSuggestServeRequest(b *testing.B) {
	dbPath, cwd := newSuggestBenchmarkDB(b)
	requestReader, requestWriter := io.Pipe()
	replyReader, replyWriter := io.Pipe()
	done := make(chan int)

	go func() {
		code := execute(
			append(
				suggestServeDBArgs(dbPath),
				"suggest",
				"--serve",
				"--skip-exact",
				"--exclude-global",
			),
			requestReader,
			replyWriter,
			io.Discard,
		)
		_ = replyWriter.Close()

		done <- code
	}()

	replies := bufio.NewReader(replyReader)
	prefixes := []string{"c", "cm", "cmd", "cmd4", "cmd42", "cmd42 ", "zz"}

	var seq int
	for b.Loop() {
		seq++
		prefix := prefixes[seq%len(prefixes)]

		if _, err := fmt.Fprintf(
			requestWriter,
			"S %d %d %d 0 0 0\n%s%s",
			seq,
			len(cwd),
			len(prefix),
			cwd,
			prefix,
		); err != nil {
			b.Fatal(err)
		}

		if _, err := replies.ReadString('\n'); err != nil {
			b.Fatal(err)
		}
	}

	_ = requestWriter.Close()

	if code := <-done; code != 0 {
		b.Fatalf("exit = %d", code)
	}
}

// BenchmarkSuggestOneShot measures the per-keystroke work of one-shot suggest without the
// process start: configuration loading, the read-only open, and the query.
func BenchmarkSuggestOneShot(b *testing.B) {
	dbPath, cwd := newSuggestBenchmarkDB(b)
	args := append(
		suggestServeDBArgs(dbPath),
		"suggest", "--cwd", cwd, "--prefix", "cmd42", "--limit", "1",
		"--skip-exact", "--single-line", "--exclude-global",
	)

	for b.Loop() {
		if code := execute(args, strings.NewReader(""), io.Discard, io.Discard); code != 0 {
			b.Fatalf("exit = %d", code)
		}
	}
}

func signalSuggestTestProcess(t *testing.T, sig os.Signal) {
	t.Helper()

	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}

	if err = process.Signal(sig); err != nil {
		t.Fatal(err)
	}
}

type blockingSuggestWriter struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	mu      sync.Mutex
	buffer  bytes.Buffer
}

func newBlockingSuggestWriter() *blockingSuggestWriter {
	return &blockingSuggestWriter{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
}

func (w *blockingSuggestWriter) Write(data []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release

	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buffer.Write(data)
}

func (w *blockingSuggestWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buffer.String()
}

func TestSuggestServeSIGTERMFlushesInFlightReply(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signals need a Unix terminal process")
	}

	dbPath := filepath.Join(t.TempDir(), "history.db")
	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "ls -la", Directory: "/"},
	)

	requests, requestWriter := io.Pipe()
	output := newBlockingSuggestWriter()

	var diagnostics bytes.Buffer

	done := make(chan int, 1)
	go func() {
		done <- execute(
			append([]string{"suggest", "--serve", "--skip-exact"}, suggestServeDBArgs(dbPath)...),
			requests,
			output,
			&diagnostics,
		)
	}()

	t.Cleanup(func() {
		_ = requestWriter.Close()
		_ = requests.CloseWithError(io.ErrClosedPipe)
	})

	if _, err := io.WriteString(requestWriter, "S 1 1 2 0 0 0\n/ls"); err != nil {
		t.Fatal(err)
	}

	select {
	case <-output.started:
	case code := <-done:
		t.Fatalf(
			"serve exited before flushing reply: code=%d stderr=%q",
			code,
			diagnostics.String(),
		)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for in-flight reply")
	}

	signalSuggestTestProcess(t, syscall.SIGTERM)
	close(output.release)

	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("SIGTERM exit = %d, want 0 (stderr=%q)", code, diagnostics.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SIGTERM shutdown")
	}

	if got := output.String(); got != "R 1 ls -la\n" {
		t.Fatalf("reply = %q, want %q", got, "R 1 ls -la\n")
	}

	if diagnostics.Len() != 0 {
		t.Fatalf("diagnostics = %q, want empty", diagnostics.String())
	}
}

func TestSuggestServeSIGINTExitsInterrupted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signals need a Unix terminal process")
	}

	dbPath := filepath.Join(t.TempDir(), "history.db")
	insertSuggestTestHistory(
		t,
		dbPath,
		db.HistoryEntry{TimestampMS: 1, Command: "ls -la", Directory: "/"},
	)

	requests, requestWriter := io.Pipe()
	replyReader, replyWriter := io.Pipe()

	var diagnostics bytes.Buffer

	done := make(chan int, 1)

	go func() {
		code := execute(
			append([]string{"suggest", "--serve", "--skip-exact"}, suggestServeDBArgs(dbPath)...),
			requests,
			replyWriter,
			&diagnostics,
		)
		_ = replyWriter.Close()

		done <- code
	}()

	t.Cleanup(func() {
		_ = requestWriter.Close()
		_ = requests.CloseWithError(io.ErrClosedPipe)
		_ = replyReader.Close()
	})

	if _, err := io.WriteString(requestWriter, "S 1 1 2 0 0 0\n/ls"); err != nil {
		t.Fatal(err)
	}

	reply, err := bufio.NewReader(replyReader).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}

	if reply != "R 1 ls -la\n" {
		t.Fatalf("reply = %q, want %q", reply, "R 1 ls -la\n")
	}

	signalSuggestTestProcess(t, syscall.SIGINT)

	select {
	case code := <-done:
		if code != exitInterrupted {
			t.Fatalf(
				"SIGINT exit = %d, want %d (stderr=%q)",
				code,
				exitInterrupted,
				diagnostics.String(),
			)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SIGINT exit")
	}

	if diagnostics.Len() != 0 {
		t.Fatalf("diagnostics = %q, want empty", diagnostics.String())
	}
}
