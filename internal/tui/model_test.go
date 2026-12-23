package tui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/history"
	"github.com/zigai/zgod/internal/keymap"
	"github.com/zigai/zgod/internal/match"
)

func TestHandleKeyAcceptUsesSelectedEntryWhenAvailable(t *testing.T) {
	t.Parallel()

	ti := textinput.New()
	ti.SetValue("typed command")

	cfg := config.Default()
	m := &Model{
		input: ti,
		cfg:   cfg,
		displayEntries: []history.ScoredEntry{
			{Entry: db.HistoryEntry{Command: "selected from history"}},
		},
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})

	if got, want := m.Selected(), "selected from history"; got != want {
		t.Fatalf("Selected() = %q, want %q", got, want)
	}

	if !m.quitting {
		t.Fatal("quitting = false, want true")
	}
}

func TestHandleKeyAcceptFallsBackToTypedCommandWhenNoMatches(t *testing.T) {
	t.Parallel()

	ti := textinput.New()
	ti.SetValue("typed command")

	cfg := config.Default()
	m := &Model{
		input:           ti,
		cfg:             cfg,
		historyComplete: true,
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})

	if got, want := m.Selected(), "typed command"; got != want {
		t.Fatalf("Selected() = %q, want %q", got, want)
	}

	if !m.quitting {
		t.Fatal("quitting = false, want true")
	}
}

func TestHandleNavigationPageDownMovesByVisiblePage(t *testing.T) {
	t.Parallel()

	m := testNavModel(30, 8)

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyPgDown})

	if got, want := m.cursor, 7; got != want {
		t.Fatalf("cursor after pgdown = %d, want %d", got, want)
	}
}

func TestHandleNavigationPageUpMovesByVisiblePage(t *testing.T) {
	t.Parallel()

	m := testNavModel(30, 8)
	m.cursor = 14

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyPgUp})

	if got, want := m.cursor, 7; got != want {
		t.Fatalf("cursor after pgup = %d, want %d", got, want)
	}
}

func TestHandleNavigationPageDownClampsAtBottom(t *testing.T) {
	t.Parallel()

	m := testNavModel(30, 8)
	m.cursor = 27

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyPgDown})

	if got, want := m.cursor, 29; got != want {
		t.Fatalf("cursor after pgdown clamp = %d, want %d", got, want)
	}
}

func TestHandleNavigationPageUpClampsAtTop(t *testing.T) {
	t.Parallel()

	m := testNavModel(30, 8)
	m.cursor = 3

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyPgUp})

	if got, want := m.cursor, 0; got != want {
		t.Fatalf("cursor after pgup clamp = %d, want %d", got, want)
	}
}

func TestHandleNavigationPageDownUsesSingleStepAtMinimumHeight(t *testing.T) {
	t.Parallel()

	m := testNavModel(10, 1)
	m.cursor = 2

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyPgDown})

	if got, want := m.cursor, 3; got != want {
		t.Fatalf("cursor after pgdown at height=1 = %d, want %d", got, want)
	}
}

func TestHandleNavigationCtrlRMovesToNextEntry(t *testing.T) {
	t.Parallel()

	m := testNavModel(10, 8)

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlR})

	if got, want := m.cursor, 1; got != want {
		t.Fatalf("cursor after ctrl+r = %d, want %d", got, want)
	}
}

func TestHandleVisibleResultShortcutAcceptsVisibleSlot(t *testing.T) {
	t.Parallel()

	m := testNavModel(20, 6)
	m.cfg.Keys.Search["select_2"] = []string{"x"}
	m.cursor = 7

	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})

	if cmd == nil {
		t.Fatal("visible result shortcut returned nil command, want tea.Quit")
	}

	if got, want := m.cursor, 4; got != want {
		t.Fatalf("cursor after visible result shortcut = %d, want %d", got, want)
	}

	if got, want := m.Selected(), "command 4"; got != want {
		t.Fatalf("Selected() after visible result shortcut = %q, want %q", got, want)
	}

	if !m.quitting {
		t.Fatal("quitting after visible result shortcut = false, want true")
	}

	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Fatalf("visible result shortcut command = %T, want tea.QuitMsg", msg)
	}
}

func TestHandleVisibleResultShortcutZeroAcceptsTenthVisibleSlot(t *testing.T) {
	t.Parallel()

	m := testNavModel(20, 12)
	m.cfg.Keys.Search["select_0"] = []string{"x"}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})

	if got, want := m.cursor, 9; got != want {
		t.Fatalf("cursor after select_0 shortcut = %d, want %d", got, want)
	}

	if got, want := m.Selected(), "command 9"; got != want {
		t.Fatalf("Selected() after select_0 shortcut = %q, want %q", got, want)
	}
}

func TestHandleVisibleResultShortcutNoopsWhenSlotMissing(t *testing.T) {
	t.Parallel()

	m := testNavModel(3, 4)
	m.cfg.Keys.Search["select_9"] = []string{"x"}

	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})

	if cmd != nil {
		t.Fatalf("missing visible slot command = %T, want nil", cmd)
	}

	if got := m.Selected(); got != "" {
		t.Fatalf("Selected() after missing visible slot = %q, want empty", got)
	}

	if m.quitting {
		t.Fatal("quitting after missing visible slot = true, want false")
	}
}

func TestHandleToggleFailsCyclesFailFilterModesAndReloadsEntries(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "test.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	store := db.NewHistoryStore(database)
	entries := []db.HistoryEntry{
		{TimestampMS: 1000, ExitCode: 0, Command: "echo ok one"},
		{TimestampMS: 2000, ExitCode: 1, Command: "echo fail"},
		{TimestampMS: 3000, ExitCode: 0, Command: "echo ok two"},
	}

	for _, entry := range entries {
		if _, err = store.Insert(entry); err != nil {
			t.Fatalf("store.Insert(%q) error: %v", entry.Command, err)
		}
	}

	cfg := config.Default()
	m := NewModel(cfg, store, ModelOptions{Height: 10})
	m.loadEntries()

	if got, want := m.failFilter, db.FailFilterInclude; got != want {
		t.Fatalf("initial failFilter = %v, want %v", got, want)
	}

	if got, want := len(m.allEntries), 3; got != want {
		t.Fatalf("initial len(allEntries) = %d, want %d", got, want)
	}

	tests := []struct {
		name       string
		wantMode   db.FailFilterMode
		wantLength int
	}{
		{name: "exclude", wantMode: db.FailFilterExclude, wantLength: 2},
		{name: "only", wantMode: db.FailFilterOnly, wantLength: 1},
		{name: "include", wantMode: db.FailFilterInclude, wantLength: 3},
	}

	for _, tc := range tests {
		_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlF})

		runHistoryLoadCmd(t, m, cmd)

		if got := m.failFilter; got != tc.wantMode {
			t.Fatalf("failFilter after %s = %v, want %v", tc.name, got, tc.wantMode)
		}

		if got := len(m.allEntries); got != tc.wantLength {
			t.Fatalf("len(allEntries) after %s = %d, want %d", tc.name, got, tc.wantLength)
		}
	}
}

func TestHandleToggleSortHistoryCyclesCurrentMatchesByDate(t *testing.T) {
	t.Parallel()

	ti := textinput.New()
	ti.SetValue("cmd")

	cfg := config.Default()
	cfg.Keys.Search["sort_next"] = []string{"x"}

	m := &Model{
		input: ti,
		cfg:   cfg,
		mode:  match.ModeFuzzy,
		allEntries: []db.HistoryEntry{
			{ID: 2, TimestampMS: 2000, Command: "cmd b"},
			{ID: 3, TimestampMS: 3000, Command: "cmd c"},
			{ID: 1, TimestampMS: 1000, Command: "cmd a"},
			{ID: 4, TimestampMS: 4000, Command: "npm x"},
		},
	}

	m.candidates = make([]string, len(m.allEntries))
	for i, entry := range m.allEntries {
		m.candidates[i] = entry.Command
	}

	m.updateMatches()
	assertDisplayCommands(t, m, []string{"cmd b", "cmd c", "cmd a"})

	for _, tc := range []struct {
		name     string
		wantMode historySortMode
		want     []string
	}{
		{name: "newest", wantMode: historySortNewest, want: []string{"cmd c", "cmd b", "cmd a"}},
		{name: "oldest", wantMode: historySortOldest, want: []string{"cmd a", "cmd b", "cmd c"}},
		{name: "off", wantMode: historySortOff, want: []string{"cmd b", "cmd c", "cmd a"}},
	} {
		_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})

		if got := m.historySort; got != tc.wantMode {
			t.Fatalf("historySort after %s = %v, want %v", tc.name, got, tc.wantMode)
		}

		assertDisplayCommands(t, m, tc.want)
	}
}

func TestNewModelUsesConfiguredDefaultFailFilter(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "test.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	store := db.NewHistoryStore(database)
	entries := []db.HistoryEntry{
		{TimestampMS: 1000, ExitCode: 0, Command: "echo ok"},
		{TimestampMS: 2000, ExitCode: 1, Command: "echo fail"},
	}

	for _, entry := range entries {
		if _, err = store.Insert(entry); err != nil {
			t.Fatalf("store.Insert(%q) error: %v", entry.Command, err)
		}
	}

	cfg := config.Default()
	cfg.Display.DefaultFailFilter = "exclude"

	m := NewModel(cfg, store, ModelOptions{Height: 10})
	m.loadEntries()

	if got, want := m.failFilter, db.FailFilterExclude; got != want {
		t.Fatalf("failFilter = %v, want %v", got, want)
	}

	if got, want := len(m.allEntries), 1; got != want {
		t.Fatalf("len(allEntries) = %d, want %d", got, want)
	}

	if got, want := m.allEntries[0].Command, "echo ok"; got != want {
		t.Fatalf("allEntries[0].Command = %q, want %q", got, want)
	}
}

func TestNewModelAppliesCWDFilterBeforeDedupe(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "test.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	store := db.NewHistoryStore(database)
	entries := []db.HistoryEntry{
		{TimestampMS: 1000, Command: "repeat", Directory: "/repo"},
		{TimestampMS: 2000, Command: "repeat", Directory: "/elsewhere"},
	}

	for _, entry := range entries {
		if _, err = store.Insert(entry); err != nil {
			t.Fatalf("store.Insert(%q) error: %v", entry.Command, err)
		}
	}

	cfg := config.Default()
	m := NewModel(cfg, store, ModelOptions{CWD: "/repo", Height: 10, CWDMode: true})
	m.loadEntries()

	if got, want := len(m.allEntries), 1; got != want {
		t.Fatalf("len(allEntries) = %d, want %d", got, want)
	}

	if got, want := m.allEntries[0].Directory, "/repo"; got != want {
		t.Fatalf("allEntries[0].Directory = %q, want %q", got, want)
	}
}

func TestNewModelSearchesBeyondTenThousandEntries(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	store := db.NewHistoryStore(database)

	tx, err := database.Begin()
	if err != nil {
		t.Fatalf("database.Begin() error: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmtHist, err := tx.Prepare(
		`INSERT INTO history (ts_ms, duration, exit_code, command, directory, session_id, hostname) ` +
			`VALUES (?, 0, 0, ?, '', '', '')`,
	)
	if err != nil {
		t.Fatalf("Prepare history error: %v", err)
	}
	defer stmtHist.Close()

	stmtLatest, err := tx.Prepare(
		`INSERT INTO latest_command (command, history_id, ts_ms, duration, exit_code, directory) ` +
			`VALUES (?, ?, ?, 0, 0, '')`,
	)
	if err != nil {
		t.Fatalf("Prepare latest_command error: %v", err)
	}
	defer stmtLatest.Close()

	res, err := stmtHist.Exec(1, "old unique target")
	if err != nil {
		t.Fatalf("insert old target error: %v", err)
	}

	id, _ := res.LastInsertId()
	if _, err = stmtLatest.Exec("old unique target", id, 1); err != nil {
		t.Fatalf("insert old target latest error: %v", err)
	}

	for i := range 10000 {
		command := fmt.Sprintf("filler command %d", i)
		ts := int64(i + 2)

		res, err = stmtHist.Exec(ts, command)
		if err != nil {
			t.Fatalf("insert filler error: %v", err)
		}

		id, _ = res.LastInsertId()
		if _, err = stmtLatest.Exec(command, id, ts); err != nil {
			t.Fatalf("insert filler latest error: %v", err)
		}
	}

	if err = tx.Commit(); err != nil {
		t.Fatalf("tx.Commit() error: %v", err)
	}

	cfg := config.Default()
	m := NewModel(cfg, store, ModelOptions{Height: 10, InitialQuery: "target"})

	cmd := m.loadEntriesCmd(m.startupLimit(), false, m.historyLoadGen)
	next := runHistoryLoadCmd(t, m, cmd)

	if got, want := len(m.allEntries), 10000; got != want {
		t.Fatalf("len(allEntries) after first batch = %d, want %d", got, want)
	}

	if len(m.displayEntries) != 0 {
		t.Fatalf("displayEntries after first batch = %d, want 0", len(m.displayEntries))
	}

	if m.historyComplete {
		t.Fatal("historyComplete after first batch = true, want false")
	}

	if next == nil {
		t.Fatal("continuation command after first batch is nil, want scheduled load")
	}

	runHistoryLoadCmd(t, m, next)

	if got, want := len(m.allEntries), 10001; got != want {
		t.Fatalf("len(allEntries) after full load = %d, want %d", got, want)
	}

	if !m.historyComplete {
		t.Fatal("historyComplete after full load = false, want true")
	}

	if len(m.displayEntries) == 0 {
		t.Fatal("displayEntries after full load is empty, want old target to be searchable")
	}

	if got, want := m.displayEntries[0].Entry.Command, "old unique target"; got != want {
		t.Fatalf("displayEntries[0].Command = %q, want %q", got, want)
	}
}

func TestHistoryLoadsInLimitedBatchThenFullSet(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "test.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	store := db.NewHistoryStore(database)
	for i, command := range []string{"old target", "middle command", "new command"} {
		if _, err = store.Insert(
			db.HistoryEntry{TimestampMS: int64(i + 1), Command: command},
		); err != nil {
			t.Fatalf("store.Insert(%q) error: %v", command, err)
		}
	}

	cfg := config.Default()
	cfg.Display.StartupLimit = 2

	m := NewModel(cfg, store, ModelOptions{Height: 10})
	if len(m.allEntries) != 0 {
		t.Fatalf("len(allEntries) before loading = %d, want 0", len(m.allEntries))
	}

	if !m.loadingHistory {
		t.Fatal("loadingHistory before first batch = false, want true")
	}

	cmd := m.loadEntriesCmd(m.startupLimit(), false, m.historyLoadGen)
	next := runHistoryLoadCmd(t, m, cmd)

	if got, want := len(m.allEntries), 2; got != want {
		t.Fatalf("len(allEntries) after first batch = %d, want %d", got, want)
	}

	if m.historyComplete {
		t.Fatal("historyComplete after first batch = true, want false")
	}

	if !m.loadingHistory {
		t.Fatal("loadingHistory after first batch = false, want true while full load is pending")
	}

	runHistoryLoadCmd(t, m, next)

	if got, want := len(m.allEntries), 3; got != want {
		t.Fatalf("len(allEntries) after full load = %d, want %d", got, want)
	}

	if !m.historyComplete {
		t.Fatal("historyComplete after full load = false, want true")
	}
}

func TestInitialQueryDefersFallbackUntilFullHistoryLoads(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "test.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	store := db.NewHistoryStore(database)
	for i, command := range []string{"old unique target", "new filler", "newer filler"} {
		if _, err = store.Insert(
			db.HistoryEntry{TimestampMS: int64(i + 1), Command: command},
		); err != nil {
			t.Fatalf("store.Insert(%q) error: %v", command, err)
		}
	}

	cfg := config.Default()
	cfg.Display.StartupLimit = 2

	m := NewModel(cfg, store, ModelOptions{Height: 10, InitialQuery: "target"})
	if got, want := m.startupLimit(), 2; got != want {
		t.Fatalf("startupLimit() = %d, want %d", got, want)
	}

	cmd := m.loadEntriesCmd(m.startupLimit(), false, m.historyLoadGen)
	next := runHistoryLoadCmd(t, m, cmd)

	if len(m.displayEntries) != 0 {
		t.Fatalf("len(displayEntries) after limited batch = %d, want 0", len(m.displayEntries))
	}

	if !m.loadingHistory || m.historyComplete {
		t.Fatalf(
			"load state after limited batch = loadingHistory:%v historyComplete:%v, want true/false",
			m.loadingHistory,
			m.historyComplete,
		)
	}

	_, acceptCmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})

	if acceptCmd != nil || m.quitting || m.Selected() != "" {
		t.Fatalf(
			"accept while full load pending returned cmd:%v quitting:%v selected:%q, want no selection",
			acceptCmd,
			m.quitting,
			m.Selected(),
		)
	}

	runHistoryLoadCmd(t, m, next)

	if len(m.displayEntries) != 1 {
		t.Fatalf("len(displayEntries) after full load = %d, want 1", len(m.displayEntries))
	}

	if got, want := m.displayEntries[0].Entry.Command, "old unique target"; got != want {
		t.Fatalf("displayEntries[0].Command = %q, want %q", got, want)
	}
}

func TestLimitedBatchCompletesWhenFewerThanLimitLoaded(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "test.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	store := db.NewHistoryStore(database)
	for i, command := range []string{"one", "two", "three"} {
		if _, err = store.Insert(
			db.HistoryEntry{TimestampMS: int64(i + 1), Command: command},
		); err != nil {
			t.Fatalf("store.Insert(%q) error: %v", command, err)
		}
	}

	cfg := config.Default()
	cfg.Display.StartupLimit = 10

	m := NewModel(cfg, store, ModelOptions{Height: 10})
	cmd := m.loadEntriesCmd(m.startupLimit(), false, m.historyLoadGen)
	next := runHistoryLoadCmd(t, m, cmd)

	if next != nil {
		t.Fatal(
			"next history load command is non-nil, want no full reload when limited batch is complete",
		)
	}

	if m.loadingHistory {
		t.Fatal("loadingHistory after complete limited batch = true, want false")
	}

	if !m.historyComplete {
		t.Fatal("historyComplete after complete limited batch = false, want true")
	}
}

func TestApplyLoadedEntriesSearchesCollapsedMultilineCommands(t *testing.T) {
	t.Parallel()

	ti := textinput.New()
	ti.SetValue("foo bar")

	m := &Model{
		input: ti,
		cfg:   config.Default(),
		mode:  match.ModeFuzzy,
	}

	m.applyLoadedEntries([]db.HistoryEntry{
		{ID: 1, TimestampMS: 1000, Command: "echo foo\nbar"},
	}, nil, true)

	if len(m.displayEntries) != 1 {
		t.Fatalf("len(displayEntries) = %d, want 1", len(m.displayEntries))
	}

	if got, want := m.displayEntries[0].Entry.Command, "echo foo\nbar"; got != want {
		t.Fatalf("displayEntries[0].Command = %q, want %q", got, want)
	}
}

func TestApplyLoadedEntriesHidesMultilineCommands(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Display.HideMultiline = true

	m := &Model{
		input: textinput.New(),
		cfg:   cfg,
		mode:  match.ModeFuzzy,
	}

	m.applyLoadedEntries([]db.HistoryEntry{
		{ID: 1, TimestampMS: 4000, Command: "echo a\necho b"},
		{ID: 2, TimestampMS: 3000, Command: "echo a\recho b"},
		{ID: 3, TimestampMS: 2000, Command: "echo a\r\necho b"},
		{ID: 4, TimestampMS: 1000, Command: "echo single"},
	}, nil, true)

	if len(m.displayEntries) != 1 {
		t.Fatalf("len(displayEntries) = %d, want 1", len(m.displayEntries))
	}

	if got, want := m.displayEntries[0].Entry.Command, "echo single"; got != want {
		t.Fatalf("displayEntries[0].Command = %q, want %q", got, want)
	}
}

func TestAcceptDefersWhenQueryHasNoMatchesAndFullHistoryStillLoading(t *testing.T) {
	t.Parallel()

	ti := textinput.New()
	ti.SetValue("old-target")

	m := &Model{
		input:           ti,
		cfg:             config.Default(),
		loadingHistory:  true,
		historyComplete: false,
	}

	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})

	if cmd != nil {
		t.Fatalf("handleKey(enter) returned command while load pending: %v", cmd)
	}

	if m.quitting {
		t.Fatal("quitting = true while full history still loading and no match is selected")
	}

	if got := m.Selected(); got != "" {
		t.Fatalf("Selected() = %q, want empty", got)
	}
}

func TestIncrementalFuzzyMatchMatchesFullSearch(t *testing.T) {
	t.Parallel()

	m := testFuzzySearchModel(1_000, "gc")
	m.input.SetValue("gct")
	incremental := m.matchCandidates("gct")

	fresh := testFuzzySearchModel(1_000, "")
	fresh.input.SetValue("gct")
	full := fresh.matchCandidates("gct")

	if len(incremental) != len(full) {
		t.Fatalf("incremental matches = %d, full matches = %d", len(incremental), len(full))
	}

	for i := range full {
		if incremental[i].Index != full[i].Index || incremental[i].Score != full[i].Score {
			t.Fatalf("match %d = %+v, want %+v", i, incremental[i], full[i])
		}
	}
}

func testFuzzySearchModel(entryCount int, query string) *Model {
	ti := textinput.New()
	ti.SetValue(query)

	cfg := config.Default()
	m := &Model{
		input: ti,
		cfg:   cfg,
		mode:  match.ModeFuzzy,
	}

	m.allEntries = make([]db.HistoryEntry, entryCount)

	m.candidates = make([]string, entryCount)
	for i := range entryCount {
		command := "echo filler"
		if i%2 == 0 {
			command = "git checkout target"
		}

		m.allEntries[i] = db.HistoryEntry{TimestampMS: int64(i), Command: command}
		m.candidates[i] = command
	}

	m.updateMatches()

	return m
}

func assertDisplayCommands(t *testing.T, m *Model, want []string) {
	t.Helper()

	got := make([]string, len(m.displayEntries))
	for i, entry := range m.displayEntries {
		got[i] = entry.Entry.Command
	}

	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("display commands = %v, want %v", got, want)
	}
}

func runHistoryLoadCmd(t *testing.T, m *Model, cmd tea.Cmd) tea.Cmd {
	t.Helper()

	if cmd == nil {
		t.Fatal("history load command is nil")
	}

	msg := cmd()
	_, next := m.Update(msg)

	return next
}

func testNavModel(entryCount int, height int) *Model {
	entries := make([]history.ScoredEntry, entryCount)
	for i := range entryCount {
		entries[i] = history.ScoredEntry{
			Entry: db.HistoryEntry{Command: fmt.Sprintf("command %d", i)},
		}
	}

	return &Model{
		cfg:            config.Default(),
		height:         height,
		displayEntries: entries,
	}
}

func TestProgressiveHistoryPagingIsBoundedAndPreservesSelection(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "test.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open() error: %v", err)
	}

	defer func() { _ = database.Close() }()

	store := db.NewHistoryStore(database)
	for i, command := range []string{"cmd one", "cmd two", "cmd three", "cmd four", "cmd five"} {
		if _, err = store.Insert(
			db.HistoryEntry{TimestampMS: int64(i + 1), Command: command},
		); err != nil {
			t.Fatalf("store.Insert(%q) error: %v", command, err)
		}
	}

	cfg := config.Default()
	cfg.Display.StartupLimit = 2

	m := NewModel(cfg, store, ModelOptions{Height: 10})
	next := runHistoryLoadCmd(t, m, m.loadEntriesCmd(m.startupLimit(), false, m.historyLoadGen))

	if got, want := len(m.allEntries), 2; got != want || m.historyComplete {
		t.Fatalf("batch 1 len=%d complete=%v, want 2 false", got, m.historyComplete)
	}

	m.cursor = 1
	selectedBefore := m.displayEntries[m.cursor].Entry.Command

	next = runHistoryLoadCmd(t, m, next)
	if got, want := len(m.allEntries), 4; got != want || m.historyComplete {
		t.Fatalf("batch 2 len=%d complete=%v, want 4 false", got, m.historyComplete)
	}

	if got := m.displayEntries[m.cursor].Entry.Command; got != selectedBefore {
		t.Fatalf("selection after batch 2 = %q, want %q", got, selectedBefore)
	}

	if next == nil {
		t.Fatal("expected third batch command after 4-entry page")
	}

	next = runHistoryLoadCmd(t, m, next)
	if got, want := len(m.allEntries), 5; got != want || !m.historyComplete {
		t.Fatalf("batch 3 len=%d complete=%v, want 5 true", got, m.historyComplete)
	}

	if next != nil {
		t.Fatal("expected nil command after final batch")
	}

	if got := m.displayEntries[m.cursor].Entry.Command; got != selectedBefore {
		t.Fatalf("selection after batch 3 = %q, want %q", got, selectedBefore)
	}
}

func TestApplyLoadedEntriesPreservesSelectionWhenEarlierMatchArrives(t *testing.T) {
	t.Parallel()

	m := NewModel(config.Default(), nil, ModelOptions{Height: 10, InitialQuery: "deploy"})
	firstBatch := []db.HistoryEntry{
		{ID: 10, TimestampMS: 100, Command: "deploy staging"},
		{ID: 11, TimestampMS: 90, Command: "deploy prod"},
	}

	m.applyLoadedEntries(firstBatch, nil, false)

	if len(m.displayEntries) != 2 {
		t.Fatalf("len(displayEntries) = %d, want 2", len(m.displayEntries))
	}

	m.cursor = 1
	wantID := m.displayEntries[1].Entry.ID

	secondBatch := []db.HistoryEntry{
		{ID: 12, TimestampMS: 200, Command: "deploy canary"},
		{ID: 10, TimestampMS: 100, Command: "deploy staging"},
		{ID: 11, TimestampMS: 90, Command: "deploy prod"},
	}

	m.applyLoadedEntries(secondBatch, nil, true)

	if got := m.displayEntries[m.cursor].Entry.ID; got != wantID {
		t.Fatalf("cursor moved to ID %d (idx %d), want ID %d", got, m.cursor, wantID)
	}
}

func TestUnboundActionIsIgnoredAndOmittedFromFooter(t *testing.T) {
	t.Parallel()

	m := testNavModel(3, 6)
	m.cfg.Keys.Search["accept"] = []string{}
	m.cfg.Keys.Search["help_open"] = []string{}
	m.width = 200
	m.styles = NewStyles(m.cfg.Theme)

	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil || m.quitting {
		t.Fatal("unbound accept action must not quit")
	}

	if got := m.Selected(); got != "" {
		t.Fatalf("Selected() = %q, want empty", got)
	}

	rendered := m.renderFooter()
	for _, needle := range []string{"enter select", "f1 help"} {
		if strings.Contains(rendered, needle) {
			t.Fatalf("footer = %q, should omit unbound hint %q", rendered, needle)
		}
	}
}

func TestMultiKeyChordResolvesAndFlushesOnMismatch(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Keys.Search["help_open"] = []string{"f1", "g h"}

	m := NewModel(cfg, nil, ModelOptions{Height: 10})

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	if m.showHelp || m.input.Value() != "" {
		t.Fatalf("pending chord changed state: showHelp=%v value=%q", m.showHelp, m.input.Value())
	}

	if got := m.pendingKeyLabel(); got != "g" {
		t.Fatalf("pendingKeyLabel() = %q, want g", got)
	}

	if rendered := m.renderFooter(); !strings.Contains(rendered, "keys: g") {
		t.Fatalf("footer = %q, want pending keys display", rendered)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	if !m.showHelp {
		t.Fatal("completed chord g h did not open help")
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.showHelp {
		t.Fatal("esc did not close help")
	}

	m.input.SetValue("")
	m.input.SetCursor(0)
	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})

	if got, want := m.input.Value(), "gz"; got != want {
		t.Fatalf("flushed chord query = %q, want %q", got, want)
	}
}

func TestCtrlDRebindToHalfPageDownDoesNotCancel(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Keys.Search["delete_char_or_cancel"] = []string{}
	cfg.Keys.Search["half_page_down"] = []string{"ctrl+d"}

	m := NewModel(cfg, nil, ModelOptions{Height: 10})
	m.loadingHistory = false
	m.historyComplete = true

	m.displayEntries = make([]history.ScoredEntry, 20)
	for i := range m.displayEntries {
		m.displayEntries[i] = history.ScoredEntry{
			Entry: db.HistoryEntry{Command: fmt.Sprintf("command %d", i)},
		}
	}

	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlD})
	if cmd != nil || m.quitting || m.Canceled() {
		t.Fatalf(
			"ctrl+d canceled after rebinding: quitting=%v canceled=%v",
			m.quitting,
			m.Canceled(),
		)
	}

	if got, want := m.cursor, 4; got != want {
		t.Fatalf("cursor after ctrl+d = %d, want %d", got, want)
	}
}

func TestAcceptInsertAndExecuteOverride(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		instant      bool
		action       keymap.Action
		wantExecute  bool
		wantOverride bool
	}{
		{
			name:         "insert overrides instant",
			instant:      true,
			action:       keymap.ActionSearchAcceptInsert,
			wantExecute:  false,
			wantOverride: true,
		},
		{
			name:         "execute overrides instant",
			instant:      false,
			action:       keymap.ActionSearchAcceptExecute,
			wantExecute:  true,
			wantOverride: true,
		},
		{
			name:         "accept follows config",
			instant:      true,
			action:       keymap.ActionSearchAccept,
			wantExecute:  true,
			wantOverride: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := config.Default()
			cfg.Display.InstantExecute = tc.instant

			m := NewModel(cfg, nil, ModelOptions{Height: 10})
			m.loadingHistory = false
			m.historyComplete = true
			m.displayEntries = []history.ScoredEntry{
				{Entry: db.HistoryEntry{Command: "echo selected"}},
			}

			cmd := m.dispatch(tc.action)
			if cmd == nil {
				t.Fatal("accept action returned nil command")
			}

			if msg, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatalf("accept command = %T, want tea.QuitMsg", msg)
			}

			if got, want := m.Selected(), "echo selected"; got != want {
				t.Fatalf("Selected() = %q, want %q", got, want)
			}

			if got := m.Execute(); got != tc.wantExecute {
				t.Fatalf("Execute() = %v, want %v", got, tc.wantExecute)
			}

			if got := m.executeOverride != nil; got != tc.wantOverride {
				t.Fatalf("executeOverride set = %v, want %v", got, tc.wantOverride)
			}
		})
	}
}

func TestLoadSelectedIntoQuery(t *testing.T) {
	t.Parallel()

	m := NewModel(config.Default(), nil, ModelOptions{Height: 10, InitialQuery: "old"})
	m.loadingHistory = false
	m.historyComplete = true
	m.displayEntries = []history.ScoredEntry{
		{Entry: db.HistoryEntry{Command: "git status"}},
	}

	m.dispatch(keymap.ActionSearchLoadSelectedIntoQuery)

	if got, want := m.input.Value(), "git status"; got != want {
		t.Fatalf("input.Value() = %q, want %q", got, want)
	}

	if got, want := m.input.Position(), len([]rune("git status")); got != want {
		t.Fatalf("input.Position() = %d, want %d", got, want)
	}
}

func TestClipboardCopyActionsAndStatus(t *testing.T) {
	original := writeClipboard

	t.Cleanup(func() { writeClipboard = original })

	var (
		copied   string
		writeErr error
	)

	writeClipboard = func(text string) error {
		copied = text
		return writeErr
	}

	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
	m.loadingHistory = false
	m.historyComplete = true
	m.displayEntries = []history.ScoredEntry{
		{Entry: db.HistoryEntry{Command: "echo hello", Directory: "/repo/project"}},
	}

	m.dispatch(keymap.ActionSearchCopySelected)

	if copied != "echo hello" || m.statusMsg != "Copied command" {
		t.Fatalf("copy selected copied=%q status=%q", copied, m.statusMsg)
	}

	m.input.SetValue("query text")
	m.dispatch(keymap.ActionSearchCopyQuery)

	if copied != "query text" || m.statusMsg != "Copied query" {
		t.Fatalf("copy query copied=%q status=%q", copied, m.statusMsg)
	}

	m.dispatch(keymap.ActionSearchCopySelectedDirectory)

	if copied != "/repo/project" || m.statusMsg != "Copied directory" {
		t.Fatalf("copy directory copied=%q status=%q", copied, m.statusMsg)
	}

	m.showPreview = true
	m.previewCommand = "echo a\necho b"
	m.dispatch(keymap.ActionPreviewCopy)

	if copied != m.previewCommand || m.statusMsg != "Copied command" {
		t.Fatalf("preview copy copied=%q status=%q", copied, m.statusMsg)
	}

	m.dispatch(keymap.ActionPreviewCopyAndClose)

	if m.showPreview || m.previewCommand != "" || m.statusMsg != "Copied command" {
		t.Fatalf(
			"preview copy close showPreview=%v command=%q status=%q",
			m.showPreview,
			m.previewCommand,
			m.statusMsg,
		)
	}

	writeErr = errors.New("no clipboard")

	m.dispatch(keymap.ActionSearchCopySelected)

	if !strings.Contains(m.statusMsg, "Clipboard unavailable") ||
		!strings.Contains(m.statusMsg, "no clipboard") {
		t.Fatalf("clipboard error status = %q", m.statusMsg)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if m.statusMsg != "" {
		t.Fatalf("statusMsg after key = %q, want empty", m.statusMsg)
	}
}

func TestExplicitFilterEnableDisableAndCycle(t *testing.T) {
	t.Parallel()

	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})

	if cmd := m.dispatch(keymap.ActionSearchCWDDisable); cmd != nil || m.cwdMode {
		t.Fatalf("cwd_disable when already off returned cmd=%v cwd=%v", cmd != nil, m.cwdMode)
	}

	if cmd := m.dispatch(keymap.ActionSearchCWDEnable); cmd == nil || !m.cwdMode {
		t.Fatalf("cwd_enable returned cmd=%v cwd=%v", cmd != nil, m.cwdMode)
	}

	if cmd := m.dispatch(keymap.ActionSearchCWDEnable); cmd != nil {
		t.Fatal("cwd_enable when already on returned a reload command")
	}

	m.dispatch(keymap.ActionSearchDedupeDisable)

	if m.dedupe {
		t.Fatal("dedupe_disable left dedupe enabled")
	}

	if cmd := m.dispatch(keymap.ActionSearchDedupeDisable); cmd != nil {
		t.Fatal("dedupe_disable when already off returned a reload command")
	}

	m.dispatch(keymap.ActionSearchFailsInclude)

	if m.failFilter != db.FailFilterInclude {
		t.Fatalf("failFilter = %v, want include", m.failFilter)
	}

	if cmd := m.dispatch(keymap.ActionSearchFailsInclude); cmd != nil {
		t.Fatal("fails_include when already include returned a reload command")
	}

	m.dispatch(keymap.ActionSearchFailsPrev)

	if m.failFilter != db.FailFilterOnly {
		t.Fatalf("failFilter after fails_prev = %v, want only", m.failFilter)
	}

	m.dispatch(keymap.ActionSearchFailsPrev)

	if m.failFilter != db.FailFilterExclude {
		t.Fatalf("failFilter after second fails_prev = %v, want exclude", m.failFilter)
	}
}

func TestFiltersResetAndResetAllUseConfiguredDefaults(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Display.DefaultScope = "cwd"
	cfg.Display.DefaultMode = "glob"
	cfg.Display.DefaultFailFilter = "only"

	m := NewModel(cfg, nil, ModelOptions{Height: 10})

	m.dispatch(keymap.ActionSearchCWDDisable)
	m.dispatch(keymap.ActionSearchDedupeDisable)
	m.dispatch(keymap.ActionSearchModeFuzzy)
	m.dispatch(keymap.ActionSearchFailsInclude)
	m.dispatch(keymap.ActionSearchSortNewest)

	if m.mode == match.ModeGlob || m.cwdMode || m.dedupe ||
		m.failFilter != db.FailFilterInclude || m.historySort != historySortNewest {
		t.Fatalf("failed to mutate filters: %+v", m)
	}

	m.dispatch(keymap.ActionSearchFiltersReset)

	if m.mode != match.ModeGlob || !m.cwdMode || !m.dedupe ||
		m.failFilter != db.FailFilterOnly || m.historySort != historySortOff {
		t.Fatalf(
			"filters_reset state mode=%v cwd=%v dedupe=%v fails=%v sort=%v",
			m.mode,
			m.cwdMode,
			m.dedupe,
			m.failFilter,
			m.historySort,
		)
	}

	if m.statusMsg != "Filters reset" {
		t.Fatalf("status after filters_reset = %q", m.statusMsg)
	}

	m.input.SetValue("stale query")
	m.cursor = 4
	m.dispatch(keymap.ActionSearchCWDDisable)
	m.dispatch(keymap.ActionSearchModeFuzzy)
	m.dispatch(keymap.ActionSearchResetAll)

	if m.input.Value() != "" {
		t.Fatalf("query after reset_all = %q, want empty", m.input.Value())
	}

	if m.cursor != 0 {
		t.Fatalf("cursor after reset_all = %d, want 0", m.cursor)
	}

	if m.mode != match.ModeGlob || !m.cwdMode ||
		m.failFilter != db.FailFilterOnly || m.historySort != historySortOff {
		t.Fatalf("reset_all did not restore defaults: mode=%v cwd=%v fails=%v sort=%v",
			m.mode, m.cwdMode, m.failFilter, m.historySort)
	}
}

func TestSearchInputEditingActions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		query     string
		pos       int
		action    keymap.Action
		wantQuery string
		wantPos   int
	}{
		{
			name:      "cursor left",
			query:     "abc",
			pos:       2,
			action:    keymap.ActionSearchInputCursorLeft,
			wantQuery: "abc",
			wantPos:   1,
		},
		{
			name:      "cursor right",
			query:     "abc",
			pos:       1,
			action:    keymap.ActionSearchInputCursorRight,
			wantQuery: "abc",
			wantPos:   2,
		},
		{
			name:      "word left",
			query:     "alpha beta",
			pos:       10,
			action:    keymap.ActionSearchInputWordLeft,
			wantQuery: "alpha beta",
			wantPos:   6,
		},
		{
			name:      "word right",
			query:     "alpha beta",
			pos:       0,
			action:    keymap.ActionSearchInputWordRight,
			wantQuery: "alpha beta",
			wantPos:   5,
		},
		{
			name:      "line start",
			query:     "abc",
			pos:       2,
			action:    keymap.ActionSearchInputLineStart,
			wantQuery: "abc",
			wantPos:   0,
		},
		{
			name:      "line end",
			query:     "abc",
			pos:       1,
			action:    keymap.ActionSearchInputLineEnd,
			wantQuery: "abc",
			wantPos:   3,
		},
		{
			name:      "delete backward",
			query:     "abc",
			pos:       2,
			action:    keymap.ActionSearchInputDeleteCharBackward,
			wantQuery: "ac",
			wantPos:   1,
		},
		{
			name:      "delete forward",
			query:     "abc",
			pos:       1,
			action:    keymap.ActionSearchInputDeleteCharForward,
			wantQuery: "ac",
			wantPos:   1,
		},
		{
			name:      "delete word backward",
			query:     "alpha beta",
			pos:       10,
			action:    keymap.ActionSearchInputDeleteWordBackward,
			wantQuery: "alpha ",
			wantPos:   6,
		},
		{
			name:      "delete word forward",
			query:     "alpha beta",
			pos:       0,
			action:    keymap.ActionSearchInputDeleteWordForward,
			wantQuery: " beta",
			wantPos:   0,
		},
		{
			name:      "delete to start",
			query:     "abcdef",
			pos:       3,
			action:    keymap.ActionSearchInputDeleteToStart,
			wantQuery: "def",
			wantPos:   0,
		},
		{
			name:      "delete to end",
			query:     "abcdef",
			pos:       2,
			action:    keymap.ActionSearchInputDeleteToEnd,
			wantQuery: "ab",
			wantPos:   2,
		},
		{
			name:      "clear",
			query:     "abcdef",
			pos:       3,
			action:    keymap.ActionSearchInputClear,
			wantQuery: "",
			wantPos:   0,
		},
		{
			name:      "utf8 delete backward",
			query:     "héllo",
			pos:       5,
			action:    keymap.ActionSearchInputDeleteCharBackward,
			wantQuery: "héll",
			wantPos:   4,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
			m.input.SetValue(tc.query)
			m.input.SetCursor(tc.pos)

			m.dispatch(tc.action)

			if got := m.input.Value(); got != tc.wantQuery {
				t.Fatalf("query = %q, want %q", got, tc.wantQuery)
			}

			if got := m.input.Position(); got != tc.wantPos {
				t.Fatalf("cursor = %d, want %d", got, tc.wantPos)
			}
		})
	}
}

func TestBracketedPasteBypassesKeymapAndOverlays(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Keys.Search["help_open"] = []string{"x"}

	m := NewModel(cfg, nil, ModelOptions{Height: 10})

	_, cmd := m.handleKey(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune{'x'},
		Paste: true,
	})
	if cmd != nil || m.showHelp || m.input.Value() != "x" {
		t.Fatalf("bracketed paste bypass failed: showHelp=%v value=%q", m.showHelp, m.input.Value())
	}

	m.input.SetValue("")
	m.input.SetCursor(0)

	_, _ = m.handleKey(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune("a\nb\tc"),
		Paste: true,
	})
	if got, want := m.input.Value(), "a b c"; got != want {
		t.Fatalf("sanitized paste = %q, want %q", got, want)
	}

	m.showHelp = true

	_, _ = m.handleKey(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune{'q'},
		Paste: true,
	})
	if !m.showHelp || m.input.Value() != "a b c" {
		t.Fatal("paste while help is open must be ignored")
	}
}

func TestGlobalRedrawClearsCaches(t *testing.T) {
	t.Parallel()

	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
	m.headerCache.valid = true
	m.indicatorCache.valid = true
	m.resultsCache.valid = true
	m.footerCache.valid = true

	cmd := m.dispatch(keymap.ActionGlobalRedraw)
	if cmd == nil {
		t.Fatal("redraw returned nil command")
	}

	if m.headerCache.valid || m.indicatorCache.valid || m.resultsCache.valid ||
		m.footerCache.valid {
		t.Fatal("redraw did not invalidate caches")
	}
}

func TestPreviewAcceptInsertAndExecuteOverride(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		instant      bool
		action       keymap.Action
		wantExecute  bool
		wantOverride bool
	}{
		{
			name:         "insert overrides instant",
			instant:      true,
			action:       keymap.ActionPreviewAcceptInsert,
			wantExecute:  false,
			wantOverride: true,
		},
		{
			name:         "execute overrides instant",
			instant:      false,
			action:       keymap.ActionPreviewAcceptExecute,
			wantExecute:  true,
			wantOverride: true,
		},
		{
			name:         "accept follows config",
			instant:      true,
			action:       keymap.ActionPreviewAccept,
			wantExecute:  true,
			wantOverride: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := config.Default()
			cfg.Display.InstantExecute = tc.instant

			m := NewModel(cfg, nil, ModelOptions{Height: 10})
			m.showPreview = true
			m.previewCommand = "echo a\necho b"

			cmd := m.dispatch(tc.action)
			if cmd == nil {
				t.Fatal("preview accept returned nil command")
			}

			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatal("preview accept did not return tea.QuitMsg")
			}

			if got, want := m.Selected(), "echo a\necho b"; got != want {
				t.Fatalf("Selected() = %q, want %q", got, want)
			}

			if got := m.Execute(); got != tc.wantExecute {
				t.Fatalf("Execute() = %v, want %v", got, tc.wantExecute)
			}

			if got := m.executeOverride != nil; got != tc.wantOverride {
				t.Fatalf("executeOverride set = %v, want %v", got, tc.wantOverride)
			}
		})
	}
}

func TestPreviewCopyAndQuit(t *testing.T) {
	original := writeClipboard

	t.Cleanup(func() { writeClipboard = original })

	var copied string

	writeClipboard = func(text string) error {
		copied = text
		return nil
	}

	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
	m.showPreview = true
	m.previewCommand = "echo a\necho b"

	cmd := m.dispatch(keymap.ActionPreviewCopyAndQuit)
	if cmd == nil || !m.quitting || !m.Canceled() {
		t.Fatal("preview copy_and_quit did not cancel and quit")
	}

	if copied != "echo a\necho b" || m.statusMsg != "Copied command" {
		t.Fatalf("copied=%q status=%q", copied, m.statusMsg)
	}
}

func TestInputPasteReturnsCommand(t *testing.T) {
	t.Parallel()

	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
	if cmd := m.dispatch(keymap.ActionSearchInputPaste); cmd == nil {
		t.Fatal("input_paste returned nil command")
	}
}
