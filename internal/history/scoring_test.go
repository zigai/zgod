package history

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/match"
)

func TestScoreAndSortUsesRecencyOrderForTies(t *testing.T) {
	t.Parallel()

	entries := []db.HistoryEntry{
		{Command: "newer"},
		{Command: "older"},
	}
	matches := []match.Match{
		{Index: 1, Score: 100},
		{Index: 0, Score: 100},
	}

	got := ScoreAndSort(entries, matches, ScoringOpts{})

	if got[0].Entry.Command != "newer" || got[1].Entry.Command != "older" {
		t.Fatalf(
			"ScoreAndSort() order = %q, %q; want newer, older",
			got[0].Entry.Command,
			got[1].Entry.Command,
		)
	}
}

func TestScoreAndSortKeepsIndexOrderForEqualScores(t *testing.T) {
	t.Parallel()

	entries := []db.HistoryEntry{
		{Command: "newer"},
		{Command: "middle"},
		{Command: "older"},
	}
	matches := []match.Match{
		{Index: 0, Score: 100},
		{Index: 1, Score: 100},
		{Index: 2, Score: 100},
	}

	got := ScoreAndSort(entries, matches, ScoringOpts{})

	for i, want := range []string{"newer", "middle", "older"} {
		if got[i].Entry.Command != want {
			t.Fatalf("ScoreAndSort()[%d] = %q, want %q", i, got[i].Entry.Command, want)
		}
	}
}

func TestScoreAndSortPartitionsCWDFirstWhenBoostDominatesRecency(t *testing.T) {
	t.Parallel()

	entries := []db.HistoryEntry{
		{Command: "other-new", Directory: "/other"},
		{Command: "cwd-new", Directory: "/cwd"},
		{Command: "other-old", Directory: "/other"},
		{Command: "cwd-old", Directory: "/cwd"},
	}
	matches := []match.Match{
		{Index: 0, Score: 100},
		{Index: 1, Score: 100},
		{Index: 2, Score: 100},
		{Index: 3, Score: 100},
	}

	got := ScoreAndSort(entries, matches, ScoringOpts{CWD: "/cwd", CWDBonus: 50, RecencyBase: 10})

	for i, want := range []string{"cwd-new", "cwd-old", "other-new", "other-old"} {
		if got[i].Entry.Command != want {
			t.Fatalf("ScoreAndSort()[%d] = %q, want %q", i, got[i].Entry.Command, want)
		}
	}
}

func TestScoreAndSortIntoOrdersByScoreThenIndexProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(check *rapid.T) {
		dirs := []string{"/a", "/b", "/c"}
		entryCount := rapid.IntRange(1, 1_200).Draw(check, "entries")

		entries := make([]db.HistoryEntry, entryCount)
		for i := range entries {
			entries[i] = db.HistoryEntry{
				ID:        int64(i),
				Command:   fmt.Sprintf("cmd %d", i),
				Directory: rapid.SampledFrom(dirs).Draw(check, "dir"),
			}
		}

		indexes := rapid.SliceOfNDistinct(
			rapid.IntRange(0, entryCount-1),
			0,
			min(entryCount, 300),
			rapid.ID[int],
		).Draw(check, "indexes")
		if rapid.Bool().Draw(check, "sorted-indexes") {
			slices.Sort(indexes)
		}

		scoreGen := rapid.IntRange(-20, 20)
		if rapid.Bool().Draw(check, "uniform-score") {
			scoreGen = rapid.Just(rapid.IntRange(-20, 20).Draw(check, "score"))
		}

		matches := make([]match.Match, len(indexes))
		for i, index := range indexes {
			matches[i] = match.Match{Index: index, Score: scoreGen.Draw(check, "match-score")}
		}

		opts := ScoringOpts{
			CWD:         rapid.SampledFrom(append([]string{""}, dirs...)).Draw(check, "cwd"),
			CWDBonus:    rapid.IntRange(-5, 60).Draw(check, "cwd-bonus"),
			RecencyBase: rapid.IntRange(0, 15).Draw(check, "recency-base"),
		}
		dst := make([]ScoredEntry, rapid.IntRange(0, 400).Draw(check, "dst-len"))

		got := ScoreAndSortInto(dst, entries, matches, opts)

		assertScoredPermutation(check, got, entries, matches, opts)
	})
}

func assertScoredPermutation(
	check *rapid.T,
	got []ScoredEntry,
	entries []db.HistoryEntry,
	matches []match.Match,
	opts ScoringOpts,
) {
	if len(got) != len(matches) {
		check.Fatalf("len(got) = %d, want %d", len(got), len(matches))
	}

	byIndex := make(map[int]match.Match, len(matches))
	for _, m := range matches {
		byIndex[m.Index] = m
	}

	for i, scored := range got {
		m, ok := byIndex[scored.MatchInfo.Index]
		if !ok || m.Score != scored.MatchInfo.Score {
			check.Fatalf("got[%d].MatchInfo = %+v, not an unused input match", i, scored.MatchInfo)
		}

		delete(byIndex, m.Index)

		if scored.Entry != entries[m.Index] {
			check.Fatalf("got[%d].Entry = %+v, want entries[%d]", i, scored.Entry, m.Index)
		}

		want := m.Score + max(opts.RecencyBase-m.Index/100, 0)
		if opts.CWD != "" && entries[m.Index].Directory == opts.CWD {
			want += opts.CWDBonus
		}

		if scored.FinalScore != want {
			check.Fatalf("got[%d].FinalScore = %d, want %d", i, scored.FinalScore, want)
		}

		if i == 0 {
			continue
		}

		prev := got[i-1]
		if prev.FinalScore < scored.FinalScore ||
			prev.FinalScore == scored.FinalScore && prev.MatchInfo.Index > scored.MatchInfo.Index {
			check.Fatalf(
				"got[%d] (score %d, index %d) sorts before got[%d] (score %d, index %d)",
				i-1, prev.FinalScore, prev.MatchInfo.Index,
				i, scored.FinalScore, scored.MatchInfo.Index,
			)
		}
	}
}

func BenchmarkScoreAndSortInto(b *testing.B) {
	entries := benchmarkScoringEntries(20_000)
	opts := ScoringOpts{CWD: "/repo/03", CWDBonus: 5, RecencyBase: 10}

	for _, size := range []int{500, 5_000, 20_000} {
		matches := benchmarkScoringMatches(len(entries), size)

		b.Run(fmt.Sprintf("matches=%d", size), func(b *testing.B) {
			var dst []ScoredEntry

			b.ReportAllocs()

			for b.Loop() {
				dst = ScoreAndSortInto(dst, entries, matches, opts)
			}
		})
	}
}

func benchmarkScoringEntries(n int) []db.HistoryEntry {
	entries := make([]db.HistoryEntry, n)
	for i := range n {
		entries[i] = db.HistoryEntry{
			ID:          int64(n - i),
			TimestampMS: int64(n - i),
			Command:     fmt.Sprintf("git commit -m 'change %d'", i),
			Directory:   fmt.Sprintf("/repo/%02d", i%25),
		}
	}

	return entries
}

func benchmarkScoringMatches(entryCount int, matchCount int) []match.Match {
	rng := rand.New(rand.NewPCG(1, uint64(matchCount)))
	step := max(entryCount/matchCount, 1)

	matches := make([]match.Match, 0, matchCount)
	for i := 0; i < entryCount && len(matches) < matchCount; i += step {
		matches = append(matches, match.Match{Index: i, Score: rng.IntN(200)})
	}

	return matches
}
