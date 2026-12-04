package db

import (
	"path/filepath"
	"reflect"
	"testing"
)

func openSuggestTestRepo(t *testing.T) *HistoryRepo {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "history.db")

	database, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	t.Cleanup(func() { _ = database.Close() })

	return NewHistoryRepo(database)
}

func insertSuggestFixture(t *testing.T, repo *HistoryRepo, entries []HistoryEntry) {
	t.Helper()

	for _, entry := range entries {
		if _, err := repo.Insert(entry); err != nil {
			t.Fatalf("Insert(%q) error: %v", entry.Command, err)
		}
	}
}

func TestHistoryRepoSuggestTierOrderingAndDeduplication(t *testing.T) {
	repo := openSuggestTestRepo(t)
	insertSuggestFixture(t, repo, []HistoryEntry{
		{
			TimestampMS: 100,
			ExitCode:    0,
			Command:     "cargo test",
			Directory:   "/work/app/pkg",
			SessionID:   "s1",
		},
		{
			TimestampMS: 200,
			ExitCode:    0,
			Command:     "cargo build",
			Directory:   "/work/app",
			SessionID:   "s1",
		},
		{
			TimestampMS: 300,
			ExitCode:    0,
			Command:     "cargo check",
			Directory:   "/work/app/other",
			SessionID:   "s1",
		},
		{
			TimestampMS: 400,
			ExitCode:    0,
			Command:     "cargo clippy",
			Directory:   "/work/app-sibling",
			SessionID:   "s2",
		},
		{
			TimestampMS: 500,
			ExitCode:    0,
			Command:     "cargo test",
			Directory:   "/other",
			SessionID:   "s2",
		},
		{
			TimestampMS: 600,
			ExitCode:    1,
			Command:     "cargo broken",
			Directory:   "/work/app/pkg",
			SessionID:   "s1",
		},
	})

	got, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:             "/work/app/pkg",
		RepoRoot:        "/work/app",
		Prefix:          "cargo ",
		SessionID:       "s1",
		Limit:           10,
		IncludeLastFail: false,
		SkipExact:       false,
		SingleLine:      false,
		MaxLength:       0,
		ExcludeGlobal:   nil,
	})
	if err != nil {
		t.Fatalf("Suggest() error: %v", err)
	}

	want := []string{"cargo test", "cargo check", "cargo build", "cargo clippy"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Suggest() = %v, want %v", got, want)
	}
}

func TestHistoryRepoSuggestIncludeLastFailAndPrefixRules(t *testing.T) {
	repo := openSuggestTestRepo(t)
	insertSuggestFixture(t, repo, []HistoryEntry{
		{
			TimestampMS: 100,
			ExitCode:    0,
			Command:     "echo café ok",
			Directory:   "/dir",
			SessionID:   "s1",
		},
		{
			TimestampMS: 200,
			ExitCode:    0,
			Command:     "ECHO café upper",
			Directory:   "/dir",
			SessionID:   "s1",
		},
		{TimestampMS: 300, ExitCode: 1, Command: "git stauts", Directory: "/dir", SessionID: "s1"},
	})

	got, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:             "/dir",
		RepoRoot:        "",
		Prefix:          "",
		SessionID:       "s1",
		Limit:           5,
		IncludeLastFail: true,
		SkipExact:       false,
		SingleLine:      false,
		MaxLength:       0,
		ExcludeGlobal:   nil,
	})
	if err != nil {
		t.Fatalf("Suggest() error: %v", err)
	}

	want := []string{"git stauts", "ECHO café upper", "echo café ok"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Suggest(empty, IncludeLastFail) = %v, want %v", got, want)
	}

	gotPrefix, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:             "/dir",
		RepoRoot:        "",
		Prefix:          "echo café",
		SessionID:       "s1",
		Limit:           5,
		IncludeLastFail: true,
		SkipExact:       true,
		SingleLine:      true,
		MaxLength:       0,
		ExcludeGlobal:   nil,
	})
	if err != nil {
		t.Fatalf("Suggest(utf8 prefix) error: %v", err)
	}

	wantPrefix := []string{"echo café ok"}
	if !reflect.DeepEqual(gotPrefix, wantPrefix) {
		t.Fatalf("Suggest(utf8 prefix) = %v, want %v", gotPrefix, wantPrefix)
	}
}

func TestHistoryRepoSuggestFiltersSkipExactMultilineMaxLengthAndExcludeGlobal(t *testing.T) {
	repo := openSuggestTestRepo(t)
	insertSuggestFixture(t, repo, []HistoryEntry{
		{TimestampMS: 100, ExitCode: 0, Command: "cd /local", Directory: "/here", SessionID: "s1"},
		{
			TimestampMS: 200,
			ExitCode:    0,
			Command:     "cd /remote",
			Directory:   "/elsewhere",
			SessionID:   "s2",
		},
		{TimestampMS: 300, ExitCode: 0, Command: "git status", Directory: "/here", SessionID: "s1"},
		{
			TimestampMS: 400,
			ExitCode:    0,
			Command:     "git status\n--short",
			Directory:   "/here",
			SessionID:   "s1",
		},
		{
			TimestampMS: 500,
			ExitCode:    0,
			Command:     "git status --long-command-over-limit",
			Directory:   "/here",
			SessionID:   "s1",
		},
	})

	gotCD, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:             "/here",
		RepoRoot:        "",
		Prefix:          "cd ",
		SessionID:       "",
		Limit:           5,
		IncludeLastFail: false,
		SkipExact:       false,
		SingleLine:      false,
		MaxLength:       0,
		ExcludeGlobal:   []string{"cd *"},
	})
	if err != nil {
		t.Fatalf("Suggest(cd) error: %v", err)
	}

	if !reflect.DeepEqual(gotCD, []string{"cd /local"}) {
		t.Fatalf("Suggest(cd) = %v, want [cd /local]", gotCD)
	}

	gotGit, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:             "/here",
		RepoRoot:        "",
		Prefix:          "git status",
		SessionID:       "",
		Limit:           5,
		IncludeLastFail: false,
		SkipExact:       true,
		SingleLine:      true,
		MaxLength:       20,
		ExcludeGlobal:   nil,
	})
	if err != nil {
		t.Fatalf("Suggest(git) error: %v", err)
	}

	if len(gotGit) != 0 {
		t.Fatalf("Suggest(git) = %v, want empty", gotGit)
	}
}
