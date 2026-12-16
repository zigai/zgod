package history

import (
	"fmt"

	"github.com/zigai/zgod/internal/db"
)

func FetchCandidates(store *db.HistoryStore, opts db.CandidateOptions) ([]db.HistoryEntry, error) {
	entries, err := store.FetchCandidates(opts)
	if err != nil {
		return nil, fmt.Errorf("fetching history candidates: %w", err)
	}

	return entries, nil
}
