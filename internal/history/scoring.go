package history

import (
	"cmp"
	"slices"
	"sync"

	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/match"
)

const (
	defaultScoringCWDBonus    = 50
	defaultScoringRecencyBase = 10
	scoringRecencyIndexStep   = 100
	minMatchesForOrderCheck   = 2
)

var scoreKeysPool = sync.Pool{New: func() any { return new([]scoreKey) }}

type ScoredEntry struct {
	Entry      db.HistoryEntry
	Match      match.Match
	FinalScore int
}

type scoreKey struct {
	score int
	index int
	pos   int
}

type ScoringOptions struct {
	CWD         string
	CWDBonus    int
	RecencyBase int
}

func DefaultScoringOptions(cwd string) ScoringOptions {
	return ScoringOptions{
		CWD:         cwd,
		CWDBonus:    defaultScoringCWDBonus,
		RecencyBase: defaultScoringRecencyBase,
	}
}

func ScoreAndSort(
	entries []db.HistoryEntry,
	matches []match.Match,
	opts ScoringOptions,
) []ScoredEntry {
	return ScoreAndSortInto(nil, entries, matches, opts)
}

func ScoreAndSortInto(
	dst []ScoredEntry,
	entries []db.HistoryEntry,
	matches []match.Match,
	opts ScoringOptions,
) []ScoredEntry {
	scored := dst[:0]
	if cap(scored) < len(matches) {
		scored = make([]ScoredEntry, 0, len(matches))
	}

	scored = scored[:len(matches)]
	if canUseMatchIndexOrder(matches) {
		if scoreInMatchOrder(scored, entries, matches, opts) {
			return scored
		}
	}

	sortByScoreKeys(scored, entries, matches, &opts)

	return scored
}

func sortByScoreKeys(
	scored []ScoredEntry,
	entries []db.HistoryEntry,
	matches []match.Match,
	opts *ScoringOptions,
) {
	keys, ok := scoreKeysPool.Get().(*[]scoreKey)
	if !ok {
		panic("history: scoreKeysPool holds a value that is not *[]scoreKey")
	}

	sorted := (*keys)[:0]

	for pos := range matches {
		m := &matches[pos]
		sorted = append(sorted, scoreKey{
			score: finalScore(entries[m.Index].Directory, m, opts),
			index: m.Index,
			pos:   pos,
		})
	}

	// Sorting small keys and copying each entry once is cheaper than moving
	// the large ScoredEntry values around during the sort.
	slices.SortFunc(sorted, compareScoreKeys)

	for i, key := range sorted {
		m := &matches[key.pos]
		setScoredEntry(&scored[i], &entries[m.Index], m, key.score)
	}

	*keys = sorted
	scoreKeysPool.Put(keys)
}

func scoreInMatchOrder(
	scored []ScoredEntry,
	entries []db.HistoryEntry,
	matches []match.Match,
	opts ScoringOptions,
) bool {
	partitionCWD := opts.CWD != "" && opts.CWDBonus > opts.RecencyBase
	if !partitionCWD && opts.CWD != "" && opts.CWDBonus != 0 {
		return false
	}

	cwdWrite := 0
	otherWrite := cwdPartitionStart(entries, matches, opts, partitionCWD)

	for i := range matches {
		m := &matches[i]
		entry := &entries[m.Index]

		write := i

		switch {
		case partitionCWD && entry.Directory == opts.CWD:
			write = cwdWrite
			cwdWrite++
		case partitionCWD:
			write = otherWrite
			otherWrite++
		}

		setScoredEntry(&scored[write], entry, m, finalScore(entry.Directory, m, &opts))
	}

	return true
}

func cwdPartitionStart(
	entries []db.HistoryEntry,
	matches []match.Match,
	opts ScoringOptions,
	partitionCWD bool,
) int {
	if !partitionCWD {
		return 0
	}

	count := 0

	for _, m := range matches {
		if entries[m.Index].Directory == opts.CWD {
			count++
		}
	}

	return count
}

func canUseMatchIndexOrder(matches []match.Match) bool {
	if len(matches) < minMatchesForOrderCheck {
		return true
	}

	score := matches[0].Score

	previousIndex := matches[0].Index
	for _, m := range matches[1:] {
		if m.Score != score || m.Index < previousIndex {
			return false
		}

		previousIndex = m.Index
	}

	return true
}

func setScoredEntry(dst *ScoredEntry, entry *db.HistoryEntry, m *match.Match, score int) {
	dst.Entry = *entry
	dst.Match = *m
	dst.FinalScore = score
}

func finalScore(directory string, m *match.Match, opts *ScoringOptions) int {
	score := m.Score

	if opts.CWD != "" && directory == opts.CWD {
		score += opts.CWDBonus
	}

	recency := max(opts.RecencyBase-(m.Index/scoringRecencyIndexStep), 0)

	return score + recency
}

func compareScoreKeys(a scoreKey, b scoreKey) int {
	if a.score != b.score {
		return cmp.Compare(b.score, a.score)
	}

	return cmp.Compare(a.index, b.index)
}
