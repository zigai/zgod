package tui

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"testing"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/history"
)

func BenchmarkNewModelConstructor(b *testing.B) {
	cfg := config.Default()

	b.ResetTimer()

	for b.Loop() {
		_ = NewModel(cfg, nil, ModelOptions{CWD: "/repo/01", Height: 10})
	}
}

func BenchmarkInitialHistoryLoadAndRender(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "bench.db")

	database, err := db.Open(dbPath)
	if err != nil {
		b.Fatalf("db.Open() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	tx, err := database.Begin()
	if err != nil {
		b.Fatalf("database.Begin() error: %v", err)
	}

	stmt, err := tx.Prepare(
		`INSERT INTO history (ts_ms, duration, exit_code, command, directory, session_id, hostname) ` +
			`VALUES (?, ?, ?, ?, ?, '', '')`,
	)
	if err != nil {
		b.Fatalf("tx.Prepare() error: %v", err)
	}
	defer stmt.Close()

	stmtLatest, err := tx.Prepare(
		`INSERT OR REPLACE INTO latest_command (command, history_id, ts_ms, duration, exit_code, directory) ` +
			`VALUES (?, ?, ?, ?, ?, ?)`,
	)
	if err != nil {
		b.Fatalf("tx.Prepare() latest error: %v", err)
	}
	defer stmtLatest.Close()

	for i := range 10_000 {
		command := fmt.Sprintf("echo repeated command %05d", i%2_000)
		dir := fmt.Sprintf("/repo/%02d", i%25)
		ts := int64(i + 1)
		dur := int64(i % 10_000)
		exitCode := i % 3

		res, err := stmt.Exec(ts, dur, exitCode, command, dir)
		if err != nil {
			b.Fatalf("stmt.Exec(%d) error: %v", i, err)
		}

		id, _ := res.LastInsertId()
		if _, err = stmtLatest.Exec(command, id, ts, dur, exitCode, dir); err != nil {
			b.Fatalf("stmtLatest.Exec(%d) error: %v", i, err)
		}
	}

	if err = tx.Commit(); err != nil {
		b.Fatalf("tx.Commit() error: %v", err)
	}

	store := db.NewHistoryStore(database)
	cfg := config.Default()

	b.ResetTimer()

	for b.Loop() {
		m := NewModel(cfg, store, ModelOptions{CWD: "/repo/01", Height: 10})
		m.terminalHeight = 24
		m.height = 10
		m.width = 80

		cmd := m.loadEntriesCmd(m.startupLimit(), false, m.historyLoadGen)
		if cmd == nil {
			b.Fatal("loadEntriesCmd returned nil")
		}

		msg := cmd()
		_, _ = m.Update(msg)

		view := m.View().Content
		if len(view) == 0 {
			b.Fatal("m.View() returned empty")
		}

		if len(m.allEntries) == 0 {
			b.Fatal("no entries loaded")
		}
	}
}

func BenchmarkModelView(b *testing.B) {
	for _, showDir := range []bool{false, true} {
		b.Run(fmt.Sprintf("uncached/showDir=%t", showDir), func(b *testing.B) {
			m := benchmarkViewModel(showDir, "git")

			b.ReportAllocs()

			for b.Loop() {
				m.lineCache = nil
				m.resultsCache = cachedResultsBlock{}
				m.headerCache = cachedResultsHeader{}
				m.indicatorCache = indicatorCache{}
				m.footerCache = footerCache{}

				if len(m.View().Content) == 0 {
					b.Fatal("View() returned empty")
				}
			}
		})
	}

	b.Run("navigate", func(b *testing.B) {
		m := benchmarkViewModel(true, "git")
		delta := 1

		b.ReportAllocs()

		for b.Loop() {
			if m.cursor >= m.height-2 {
				delta = -1
			} else if m.cursor == 0 {
				delta = 1
			}

			m.moveCursor(delta)

			if len(m.View().Content) == 0 {
				b.Fatal("View() returned empty")
			}
		}
	})
}

func BenchmarkSortScoredEntriesByHistoryDate(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 2))

	source := make([]history.ScoredEntry, 5_000)
	for i := range source {
		source[i] = history.ScoredEntry{
			Entry: db.HistoryEntry{
				ID:          int64(i + 1),
				TimestampMS: rng.Int64N(1_000),
				Command:     fmt.Sprintf("command %d", i),
			},
		}
	}

	entries := make([]history.ScoredEntry, len(source))

	b.ReportAllocs()

	for b.Loop() {
		copy(entries, source)
		sortScoredEntriesByHistoryDate(entries, historySortNewest)
	}
}

func BenchmarkUpdateMatchesEmptyQuery(b *testing.B) {
	m := benchmarkViewModel(false, "")

	b.ReportAllocs()

	for b.Loop() {
		m.updateMatches()
	}
}

func benchmarkViewModel(showDir bool, query string) *Model {
	cfg := config.Default()
	cfg.Display.ShowDirectory = showDir

	m := NewModel(
		cfg,
		nil,
		ModelOptions{CWD: "/repo/03", HomeDir: "/home/user", Height: 30, InitialQuery: query},
	)
	m.width = 140
	m.terminalHeight = 40

	entries := make([]db.HistoryEntry, 5_000)
	for i := range entries {
		entries[i] = db.HistoryEntry{
			ID:          int64(i + 1),
			TimestampMS: int64(1_700_000_000_000 - i*60_000),
			DurationMS:  int64(i % 5_000),
			ExitCode:    i % 3,
			Command:     fmt.Sprintf("git commit -m 'update module %d' && go test ./...", i),
			Directory:   fmt.Sprintf("/home/user/repo/%02d", i%25),
		}
	}

	m.applyLoadedEntries(entries, nil, true)

	return m
}
