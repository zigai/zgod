package db

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func openSuggestTestStore(t *testing.T) *HistoryStore {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "history.db")

	database, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	t.Cleanup(func() { _ = database.Close() })

	return NewHistoryStore(database)
}

func insertSuggestFixture(t *testing.T, repo *HistoryStore, entries []HistoryEntry) {
	t.Helper()

	for _, entry := range entries {
		if _, err := repo.Insert(entry); err != nil {
			t.Fatalf("Insert(%q) error: %v", entry.Command, err)
		}
	}
}

func TestHistoryStoreSuggestTierOrderingAndDeduplication(t *testing.T) {
	repo := openSuggestTestStore(t)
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

func TestHistoryStoreSuggestIncludeLastFailAndPrefixRules(t *testing.T) {
	repo := openSuggestTestStore(t)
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

func TestHistoryStoreSuggestFiltersSkipExactMultilineMaxLengthAndExcludeGlobal(t *testing.T) {
	repo := openSuggestTestStore(t)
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

func TestHistoryStoreSuggestPrefixMatchingNoCommand(t *testing.T) {
	repo := openSuggestTestStore(t)
	insertSuggestFixture(t, repo, []HistoryEntry{
		{TimestampMS: 100, ExitCode: 0, Command: "make build", Directory: "/repo/pkg"},
		{TimestampMS: 200, ExitCode: 1, Command: "make build", Directory: "/repo/pkg"},
		{TimestampMS: 300, ExitCode: 0, Command: "make test", Directory: "/repo"},
		{TimestampMS: 400, ExitCode: 0, Command: "make lint", Directory: "/elsewhere"},
		{TimestampMS: 500, ExitCode: 0, Command: "makefile-gen", Directory: "/elsewhere"},
	})

	tests := []struct {
		name   string
		prefix string
		want   []string
	}{
		{name: "unmatched", prefix: "zzz", want: nil},
		{name: "unmatched sibling range", prefix: "make c", want: nil},
		{name: "longer than every command", prefix: "make build --all", want: nil},
		{
			name:   "matched across tiers",
			prefix: "make ",
			want:   []string{"make build", "make test", "make lint"},
		},
		{name: "latest run failed", prefix: "make b", want: []string{"make build"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := repo.Suggest(t.Context(), SuggestOptions{
				CWD:             "/repo/pkg",
				RepoRoot:        "/repo",
				Prefix:          tc.prefix,
				SessionID:       "",
				Limit:           10,
				IncludeLastFail: false,
				SkipExact:       false,
				SingleLine:      false,
				MaxLength:       0,
				ExcludeGlobal:   nil,
			})
			if err != nil {
				t.Fatalf("Suggest(%q) error: %v", tc.prefix, err)
			}

			if !slices.Equal(got, tc.want) {
				t.Fatalf("Suggest(%q) = %v, want %v", tc.prefix, got, tc.want)
			}
		})
	}
}

func TestHistoryStoreSuggestWithoutLatestCommandUsesHistoryTiers(t *testing.T) {
	repo := openSuggestTestStore(t)
	insertSuggestFixture(t, repo, []HistoryEntry{
		{TimestampMS: 100, ExitCode: 0, Command: "make build", Directory: "/repo"},
	})

	if _, err := repo.db.ExecContext(t.Context(), `DROP TABLE latest_command`); err != nil {
		t.Fatalf("dropping latest_command: %v", err)
	}

	got, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:             "/repo",
		RepoRoot:        "",
		Prefix:          "make",
		SessionID:       "",
		Limit:           1,
		IncludeLastFail: false,
		SkipExact:       false,
		SingleLine:      false,
		MaxLength:       0,
		ExcludeGlobal:   nil,
	})
	if err != nil {
		t.Fatalf("Suggest() error: %v", err)
	}

	if !reflect.DeepEqual(got, []string{"make build"}) {
		t.Fatalf("Suggest() = %v, want [make build]", got)
	}
}

func TestHistoryStoreSuggestGlobalFallbackWithoutLatestCommand(t *testing.T) {
	repo := openSuggestTestStore(t)
	insertSuggestFixture(t, repo, []HistoryEntry{
		{TimestampMS: 100, ExitCode: 0, Command: "echo legacy", Directory: "/other"},
		{TimestampMS: 200, ExitCode: 0, Command: "echo newer", Directory: "/elsewhere"},
		{TimestampMS: 300, ExitCode: 0, Command: "echo legacy", Directory: "/third"},
		{TimestampMS: 400, ExitCode: 1, Command: "echo failed", Directory: "/third"},
	})

	if _, err := repo.db.ExecContext(t.Context(), `DROP TABLE latest_command`); err != nil {
		t.Fatalf("dropping latest_command: %v", err)
	}

	got, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:             "/empty",
		RepoRoot:        "",
		Prefix:          "echo ",
		SessionID:       "",
		Limit:           5,
		IncludeLastFail: false,
		SkipExact:       false,
		SingleLine:      false,
		MaxLength:       0,
		ExcludeGlobal:   nil,
	})
	if err != nil {
		t.Fatalf("Suggest() error: %v", err)
	}

	want := []string{"echo legacy", "echo newer"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Suggest() = %v, want %v", got, want)
	}
}

func TestHistoryStoreSuggestMaxLengthCountsRunes(t *testing.T) {
	repo := openSuggestTestStore(t)
	cmd := "echo αβγδεζηθικλμ" // 17 runes, 29 bytes
	insertSuggestFixture(t, repo, []HistoryEntry{
		{TimestampMS: 100, ExitCode: 0, Command: cmd, Directory: "/dir"},
	})

	got, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:             "/dir",
		RepoRoot:        "",
		Prefix:          "echo ",
		SessionID:       "",
		Limit:           5,
		IncludeLastFail: false,
		SkipExact:       false,
		SingleLine:      true,
		MaxLength:       20,
		ExcludeGlobal:   nil,
	})
	if err != nil {
		t.Fatalf("Suggest() error: %v", err)
	}

	if !reflect.DeepEqual(got, []string{cmd}) {
		t.Fatalf("Suggest(MaxLength=20) = %v, want [%q]", got, cmd)
	}
}

func TestHistoryStoreSuggestKeepsPreviouslySuccessfulCommandAfterFailure(t *testing.T) {
	repo := openSuggestTestStore(t)
	now := int64(1_797_000_000_000)

	insertSuggestFixture(t, repo, []HistoryEntry{
		{
			TimestampMS: now - 5000,
			ExitCode:    0,
			Command:     "just check",
			Directory:   "/repo-a",
			SessionID:   "s1",
		},
		{
			TimestampMS: now - 4000,
			ExitCode:    0,
			Command:     "just check",
			Directory:   "/repo-a",
			SessionID:   "s1",
		},
		{
			TimestampMS: now - 1000,
			ExitCode:    1,
			Command:     "just check",
			Directory:   "/repo-b",
			SessionID:   "s2",
		},
		{
			TimestampMS: now - 2000,
			ExitCode:    143,
			Command:     "npm run dev",
			Directory:   "/repo-a",
			SessionID:   "s1",
		},
		{
			TimestampMS: now - 500,
			ExitCode:    1,
			Command:     "just typo",
			Directory:   "/repo-b",
			SessionID:   "s2",
		},
	})

	got, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:    "/repo-c",
		Prefix: "just ",
		NowMS:  now,
		Limit:  5,
	})
	if err != nil {
		t.Fatalf("Suggest(just ) error: %v", err)
	}

	if !slices.Equal(got, []string{"just check"}) {
		t.Fatalf("Suggest(just ) = %v, want [just check]", got)
	}

	gotSignal, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:    "/repo-c",
		Prefix: "npm ",
		NowMS:  now,
		Limit:  5,
	})
	if err != nil {
		t.Fatalf("Suggest(npm ) error: %v", err)
	}

	if !slices.Equal(gotSignal, []string{"npm run dev"}) {
		t.Fatalf("Suggest(npm ) = %v, want [npm run dev]", gotSignal)
	}
}

func TestHistoryStoreSuggestFrecencyBeatsStaleOneOff(t *testing.T) {
	repo := openSuggestTestStore(t)
	now := int64(1_797_000_000_000)
	dayMS := int64(24 * time.Hour / time.Millisecond)

	entries := make([]HistoryEntry, 0, 32)
	entries = append(entries,
		HistoryEntry{
			TimestampMS: now - 2*dayMS,
			ExitCode:    0,
			Command:     "sudo bash /home/user/.cache/oneoff.sh",
			Directory:   "/work/app",
			SessionID:   "s1",
		},
		HistoryEntry{
			TimestampMS: now - 10*dayMS,
			ExitCode:    0,
			Command:     "ddcutil --help",
			Directory:   "/work/app",
			SessionID:   "s1",
		},
	)

	for i := range 15 {
		entries = append(entries, HistoryEntry{
			TimestampMS: now - 12*dayMS + int64(i)*1000,
			ExitCode:    0,
			Command:     "dots apply",
			Directory:   "/work/app",
			SessionID:   "s1",
		})
		entries = append(entries, HistoryEntry{
			TimestampMS: now - 5*dayMS + int64(i)*1000,
			ExitCode:    0,
			Command:     "sudo pacman -Syu",
			Directory:   "/other",
			SessionID:   "s2",
		})
	}

	insertSuggestFixture(t, repo, entries)

	gotD, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:    "/work/app",
		Prefix: "d",
		NowMS:  now,
		Limit:  2,
	})
	if err != nil {
		t.Fatalf("Suggest(d) error: %v", err)
	}

	if len(gotD) == 0 || gotD[0] != "dots apply" {
		t.Fatalf("Suggest(d) = %v, want dots apply first", gotD)
	}

	gotS, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:    "/work/other",
		Prefix: "s",
		NowMS:  now,
		Limit:  2,
	})
	if err != nil {
		t.Fatalf("Suggest(s) error: %v", err)
	}

	if len(gotS) == 0 || gotS[0] != "sudo pacman -Syu" {
		t.Fatalf("Suggest(s) = %v, want sudo pacman -Syu first", gotS)
	}
}

func TestHistoryStoreSuggestTransitionBoostsFollowUpCommand(t *testing.T) {
	repo := openSuggestTestStore(t)
	now := int64(1_797_000_000_000)

	entries := make([]HistoryEntry, 0, 18)
	ts := now - 60_000

	for range 6 {
		entries = append(entries,
			HistoryEntry{
				TimestampMS: ts,
				ExitCode:    0,
				Command:     "git add .",
				Directory:   "/repo",
				SessionID:   "s1",
			},
			HistoryEntry{
				TimestampMS: ts + 1000,
				ExitCode:    0,
				Command:     "git commit -m ok",
				Directory:   "/repo",
				SessionID:   "s1",
			},
		)
		ts += 5000
	}

	for range 6 {
		entries = append(
			entries,
			HistoryEntry{
				TimestampMS: ts,
				ExitCode:    0,
				Command:     "git status",
				Directory:   "/repo",
				SessionID:   "s2",
			},
		)
		ts += 2000
	}

	insertSuggestFixture(t, repo, entries)

	got, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:         "/repo",
		Prefix:      "git ",
		PrevCommand: "git add .",
		NowMS:       now,
		Limit:       2,
	})
	if err != nil {
		t.Fatalf("Suggest(transition) error: %v", err)
	}

	if len(got) == 0 || got[0] != "git commit -m ok" {
		t.Fatalf("Suggest(transition) = %v, want git commit -m ok first", got)
	}
}

func TestHistoryStoreSuggestExcludesRepoCDAndMissingCDTargets(t *testing.T) {
	repo := openSuggestTestStore(t)
	root := t.TempDir()
	existing := filepath.Join(root, "existing")
	sub := filepath.Join(root, "sub")

	if err := os.MkdirAll(existing, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}

	insertSuggestFixture(t, repo, []HistoryEntry{
		{TimestampMS: 100, ExitCode: 0, Command: "cd existing", Directory: root},
		{TimestampMS: 200, ExitCode: 0, Command: "cd deleted-dir", Directory: root},
	})

	gotRoot, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:           root,
		RepoRoot:      root,
		Prefix:        "cd ",
		Limit:         5,
		ExcludeGlobal: []string{"cd *"},
	})
	if err != nil {
		t.Fatalf("Suggest(root cd) error: %v", err)
	}

	if !slices.Equal(gotRoot, []string{"cd existing"}) {
		t.Fatalf("Suggest(root cd) = %v, want [cd existing]", gotRoot)
	}

	gotSub, err := repo.Suggest(t.Context(), SuggestOptions{
		CWD:           sub,
		RepoRoot:      root,
		Prefix:        "cd ",
		Limit:         5,
		ExcludeGlobal: []string{"cd *"},
	})
	if err != nil {
		t.Fatalf("Suggest(sub cd) error: %v", err)
	}

	if len(gotSub) != 0 {
		t.Fatalf("Suggest(sub cd) = %v, want empty", gotSub)
	}
}

func TestHistoryStoreSuggestFilesystemRootRepoExcludesEmptyDirectory(t *testing.T) {
	repo := openSuggestTestStore(t)
	insertSuggestFixture(t, repo, []HistoryEntry{
		{TimestampMS: 100, Command: "in root", Directory: "/"},
		{TimestampMS: 200, Command: "in child", Directory: "/a"},
		{TimestampMS: 300, Command: "no directory", Directory: ""},
	})

	got, err := repo.Suggest(t.Context(), SuggestOptions{RepoRoot: "/", Limit: 3})
	if err != nil {
		t.Fatalf("Suggest() error: %v", err)
	}

	want := []string{"in child", "in root", "no directory"}
	if !slices.Equal(got, want) {
		t.Fatalf("Suggest() = %v, want %v", got, want)
	}
}

func TestHistoryStoreSuggestGlobalTiesUseTheRankedRun(t *testing.T) {
	tests := []struct {
		name     string
		exitCode int
		tsMS     int64
		want     []string
	}{
		{name: "later failure is ignored", exitCode: 1, tsMS: 500, want: []string{"cmdB", "cmdA"}},
		{
			name:     "SIGINT at the same time counts",
			exitCode: 130,
			tsMS:     100,
			want:     []string{"cmdA", "cmdB"},
		},
		{name: "later SIGTERM counts", exitCode: 143, tsMS: 500, want: []string{"cmdA", "cmdB"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := openSuggestTestStore(t)
			insertSuggestFixture(t, repo, []HistoryEntry{
				{TimestampMS: 100, Command: "cmdA"},
				{TimestampMS: 100, Command: "cmdB"},
				{TimestampMS: tc.tsMS, ExitCode: tc.exitCode, Command: "cmdA"},
			})

			got, err := repo.Suggest(t.Context(), SuggestOptions{Limit: 2})
			if err != nil {
				t.Fatalf("Suggest() error: %v", err)
			}

			if !slices.Equal(got, tc.want) {
				t.Fatalf("Suggest() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHistoryStoreSuggestKeepsNamedUserHomeCDTarget(t *testing.T) {
	repo := openSuggestTestStore(t)
	cwd := t.TempDir()
	insertSuggestFixture(t, repo, []HistoryEntry{
		{TimestampMS: 100, Command: "cd ~root", Directory: cwd},
	})

	got, err := repo.Suggest(t.Context(), SuggestOptions{CWD: cwd, Prefix: "cd ", Limit: 5})
	if err != nil {
		t.Fatalf("Suggest() error: %v", err)
	}

	if !slices.Equal(got, []string{"cd ~root"}) {
		t.Fatalf("Suggest() = %v, want [cd ~root]", got)
	}
}

func TestScoreSuggestCandidateSaturatesExtremeAges(t *testing.T) {
	tests := []struct {
		name   string
		counts suggestCandidate
	}{
		{name: "cwd", counts: suggestCandidate{cwdRuns: 2}},
		{name: "repo", counts: suggestCandidate{repoRuns: 2}},
		{name: "session", counts: suggestCandidate{sessionRuns: 2}},
		{name: "global", counts: suggestCandidate{globalRuns: 2}},
		{name: "directory transition", counts: suggestCandidate{transitionDirCount: 2}},
		{name: "global transition", counts: suggestCandidate{transitionGlobalCount: 2}},
		{name: "one-off", counts: suggestCandidate{globalRuns: 1, transitionDirCount: 1}},
	}

	scoreAt := func(c suggestCandidate, tsMS int64) float64 {
		c.globalLastTSMS, c.globalLastOKTSMS = tsMS, tsMS
		c.cwdLastTSMS, c.cwdLastOKTSMS = tsMS, tsMS
		c.repoLastTSMS, c.repoLastOKTSMS = tsMS, tsMS
		c.sessionLastTSMS = tsMS
		c.transitionDirLastTSMS, c.transitionGlobalLastTSMS = tsMS, tsMS

		return scoreSuggestCandidate(&c, math.MaxInt64)
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// The age from 0 is already the largest representable one.
			got, want := scoreAt(tc.counts, math.MinInt64), scoreAt(tc.counts, 0)
			if got != want {
				t.Fatalf("score = %v, want %v", got, want)
			}
		})
	}
}

func TestHistoryStoreNormalizesMicrosecondTimestamps(t *testing.T) {
	repo := openSuggestTestStore(t)
	micros := int64(1_769_549_619_311_147)

	if _, err := repo.Insert(HistoryEntry{
		TimestampMS: micros,
		ExitCode:    0,
		Command:     "zgod search",
		Directory:   "/old",
	}); err != nil {
		t.Fatalf("Insert(micros) error: %v", err)
	}

	entries, err := repo.Recent(1)
	if err != nil {
		t.Fatalf("Recent() error: %v", err)
	}

	if len(entries) != 1 || entries[0].TimestampMS != micros/1000 {
		t.Fatalf("Recent() = %+v, want normalized ms %d", entries, micros/1000)
	}
}
