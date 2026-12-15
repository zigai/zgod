package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	maxCandidatePrealloc  = 10000
	nanosecondThresholdMS = 100_000_000_000_000_000
	microsecondThreshold  = 100_000_000_000_000
	nanosPerMillisecond   = 1_000_000
	microsPerMillisecond  = 1_000
	commandNotFoundExit   = 127
)

func NormalizeTimestampMS(tsMS int64) int64 {
	if tsMS >= nanosecondThresholdMS {
		return tsMS / nanosPerMillisecond
	}

	if tsMS >= microsecondThreshold {
		return tsMS / microsPerMillisecond
	}

	return tsMS
}

type HistoryEntry struct {
	ID          int64
	TimestampMS int64
	DurationMS  int64
	ExitCode    int
	Command     string
	Directory   string
	SessionID   string
	Hostname    string
}

type HistoryRepo struct {
	db *sql.DB
}

func NewHistoryRepo(db *sql.DB) *HistoryRepo {
	return &HistoryRepo{db: db}
}

func InsertIfNotExistsTx(tx *sql.Tx, entry HistoryEntry) (bool, error) {
	ctx := context.Background()
	entry.TimestampMS = NormalizeTimestampMS(entry.TimestampMS)

	prevCommand, err := latestSessionCommandTx(ctx, tx, entry.SessionID)
	if err != nil {
		return false, err
	}

	res, err := tx.ExecContext(
		ctx,
		`INSERT INTO history (ts_ms, duration, exit_code, command, directory, session_id, hostname)
		 SELECT ?, ?, ?, ?, ?, ?, ?
		 WHERE NOT EXISTS (
		   SELECT 1 FROM history
		   WHERE ts_ms = ?
		     AND duration = ?
		     AND exit_code = ?
		     AND command = ?
		     AND directory = ?
		     AND session_id = ?
		     AND hostname = ?
		 )`,
		entry.TimestampMS,
		entry.DurationMS,
		entry.ExitCode,
		entry.Command,
		entry.Directory,
		entry.SessionID,
		entry.Hostname,
		entry.TimestampMS,
		entry.DurationMS,
		entry.ExitCode,
		entry.Command,
		entry.Directory,
		entry.SessionID,
		entry.Hostname,
	)
	if err != nil {
		return false, fmt.Errorf("inserting history entry if not exists: %w", err)
	}

	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("reading affected rows for conditional insert: %w", err)
	}

	if rowsAffected > 0 {
		id, err := res.LastInsertId()
		if err != nil {
			return false, fmt.Errorf("reading inserted history ID: %w", err)
		}

		entry.ID = id
		if err := upsertLatestCommandTx(ctx, tx, entry); err != nil {
			return false, err
		}

		if err := upsertCommandStatsTx(ctx, tx, entry); err != nil {
			return false, err
		}

		if err := upsertCommandTransitionTx(ctx, tx, prevCommand, entry); err != nil {
			return false, err
		}
	}

	return rowsAffected > 0, nil
}

func (r *HistoryRepo) Insert(entry HistoryEntry) (int64, error) {
	return r.insert(entry, "")
}

func (r *HistoryRepo) InsertPending(name string, entry HistoryEntry) error {
	_, err := r.insert(entry, name)
	return err
}

func (r *HistoryRepo) DeletePendingReceipt(name string) error {
	_, err := r.db.ExecContext(
		context.Background(),
		`DELETE FROM pending_record WHERE name = ?`,
		name,
	)
	if err != nil {
		return fmt.Errorf("deleting pending history receipt: %w", err)
	}

	return nil
}

func (r *HistoryRepo) Delete(id int64) error {
	ctx := context.Background()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting delete transaction: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	var command string

	row := tx.QueryRowContext(ctx, `SELECT command FROM history WHERE id = ?`, id)
	if err = row.Scan(&command); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("reading history entry %d before delete: %w", id, err)
	}

	_, err = tx.ExecContext(ctx, `DELETE FROM history WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("deleting history entry %d: %w", id, err)
	}

	if command != "" {
		if err := rebuildLatestCommandTx(ctx, tx, command); err != nil {
			return err
		}

		if err := rebuildCommandStatsTx(ctx, tx, command); err != nil {
			return err
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("committing deleted history entry %d: %w", id, err)
	}

	return nil
}

func (r *HistoryRepo) Recent(limit int) ([]HistoryEntry, error) {
	rows, err := r.db.QueryContext(
		context.Background(),
		`SELECT id, ts_ms, duration, exit_code, command, directory, session_id, hostname
		 FROM history
		 ORDER BY ts_ms DESC, id DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("querying recent history entries: %w", err)
	}

	defer func() { _ = rows.Close() }()

	return scanEntries(rows)
}

func (r *HistoryRepo) RecentInDir(dir string, limit int) ([]HistoryEntry, error) {
	rows, err := r.db.QueryContext(
		context.Background(),
		`SELECT id, ts_ms, duration, exit_code, command, directory, session_id, hostname
		 FROM history WHERE directory = ?
		 ORDER BY ts_ms DESC, id DESC LIMIT ?`,
		dir, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("querying recent history entries for %q: %w", dir, err)
	}

	defer func() { _ = rows.Close() }()

	return scanEntries(rows)
}

func (r *HistoryRepo) ListAll() ([]HistoryEntry, error) {
	rows, err := r.db.QueryContext(
		context.Background(),
		`SELECT id, ts_ms, duration, exit_code, command, directory, session_id, hostname
		 FROM history
		 ORDER BY ts_ms ASC, id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("querying full history: %w", err)
	}

	defer func() { _ = rows.Close() }()

	return scanEntries(rows)
}

func (r *HistoryRepo) ForEach(ctx context.Context, visit func(HistoryEntry) error) error {
	rows, err := r.db.QueryContext(
		ctx,
		`SELECT id, ts_ms, duration, exit_code, command, directory, session_id, hostname
		 FROM history
		 ORDER BY ts_ms ASC, id ASC`,
	)
	if err != nil {
		return fmt.Errorf("querying full history: %w", err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var e HistoryEntry

		err = rows.Scan(&e.ID, &e.TimestampMS, &e.DurationMS, &e.ExitCode,
			&e.Command, &e.Directory, &e.SessionID, &e.Hostname)
		if err != nil {
			return fmt.Errorf("scanning history row: %w", err)
		}

		if err = visit(e); err != nil {
			return fmt.Errorf("visiting history row: %w", err)
		}
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("iterating history rows: %w", err)
	}

	return nil
}

func (r *HistoryRepo) FetchCandidates(
	limit int,
	dedupe bool,
	failFilter FailFilterMode,
) ([]HistoryEntry, error) {
	return r.FetchCandidatesInDir(limit, dedupe, failFilter, "")
}

func (r *HistoryRepo) FetchCandidatesInDir(
	limit int,
	dedupe bool,
	failFilter FailFilterMode,
	dir string,
) ([]HistoryEntry, error) {
	ctx := context.Background()

	if dedupe && failFilter == FailFilterInclude && dir == "" {
		entries, err := r.fetchLatestCommandCandidates(ctx, limit)
		if !isMissingTableError(err, "latest_command") {
			return entries, err
		}
	}

	query, args := candidateQuery(failFilter, dir)

	query += " ORDER BY ts_ms DESC, id DESC"
	// Deduplication skips rows in Go, so SQL cannot know how many rows reach the limit.
	if !dedupe && limit > 0 {
		query += " LIMIT ?"

		args = append(args, limit)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("querying history candidates: %w", err)
	}

	defer func() { _ = rows.Close() }()

	entries, err := scanCandidateEntries(rows, limit, dedupe)
	if err != nil {
		return nil, fmt.Errorf("scanning history candidates: %w", err)
	}

	return entries, nil
}

func (r *HistoryRepo) fetchLatestCommandCandidates(
	ctx context.Context,
	limit int,
) ([]HistoryEntry, error) {
	query := `SELECT history_id, ts_ms, duration, exit_code, command, directory
		 FROM latest_command
		 ORDER BY ts_ms DESC, history_id DESC`

	var args []any

	if limit > 0 {
		query += " LIMIT ?"

		args = append(args, limit)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("querying latest command candidates: %w", err)
	}

	defer func() { _ = rows.Close() }()

	entries, err := scanCandidateEntries(rows, limit, false)
	if err != nil {
		return nil, fmt.Errorf("scanning latest command candidates: %w", err)
	}

	return entries, nil
}

func (r *HistoryRepo) insert(entry HistoryEntry, pendingName string) (int64, error) {
	ctx := context.Background()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("starting insert transaction: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	if pendingName != "" {
		res, err := tx.ExecContext(
			ctx,
			`INSERT OR IGNORE INTO pending_record (name) VALUES (?)`,
			pendingName,
		)
		if err != nil {
			return 0, fmt.Errorf("inserting pending history receipt: %w", err)
		}

		count, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("reading pending history receipt count: %w", err)
		}

		if count == 0 {
			return 0, nil
		}
	}

	entry.TimestampMS = NormalizeTimestampMS(entry.TimestampMS)

	prevCommand, err := latestSessionCommandTx(ctx, tx, entry.SessionID)
	if err != nil {
		return 0, err
	}

	res, err := tx.ExecContext(
		ctx,
		`INSERT INTO history (ts_ms, duration, exit_code, command, directory, session_id, hostname)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		entry.TimestampMS, entry.DurationMS, entry.ExitCode, entry.Command,
		entry.Directory, entry.SessionID, entry.Hostname,
	)
	if err != nil {
		return 0, fmt.Errorf("inserting history entry: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("reading inserted history ID: %w", err)
	}

	entry.ID = id
	if err := upsertLatestCommandTx(ctx, tx, entry); err != nil {
		return 0, err
	}

	if err := upsertCommandStatsTx(ctx, tx, entry); err != nil {
		return 0, err
	}

	if err := upsertCommandTransitionTx(ctx, tx, prevCommand, entry); err != nil {
		return 0, err
	}

	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing inserted history entry: %w", err)
	}

	return id, nil
}

func candidateQuery(failFilter FailFilterMode, dir string) (string, []any) {
	baseQuery := `SELECT id, ts_ms, duration, exit_code, command, directory
		 FROM history`

	where, args := candidateWhere(failFilter, dir)

	return baseQuery + where, args
}

func candidateWhere(failFilter FailFilterMode, dir string) (string, []any) {
	switch {
	case dir == "" && failFilter == FailFilterInclude:
		return "", nil
	case dir == "" && failFilter == FailFilterExclude:
		return " WHERE exit_code = 0", nil
	case dir == "" && failFilter == FailFilterOnly:
		return " WHERE exit_code != 0", nil
	case failFilter == FailFilterInclude:
		return " WHERE directory = ?", []any{dir}
	case failFilter == FailFilterExclude:
		return " WHERE exit_code = 0 AND directory = ?", []any{dir}
	case failFilter == FailFilterOnly:
		return " WHERE exit_code != 0 AND directory = ?", []any{dir}
	default:
		return "", nil
	}
}

func upsertLatestCommandTx(ctx context.Context, tx *sql.Tx, entry HistoryEntry) error {
	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO latest_command (command, history_id, ts_ms, duration, exit_code, directory)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(command) DO UPDATE SET
		   history_id = excluded.history_id,
		   ts_ms = excluded.ts_ms,
		   duration = excluded.duration,
		   exit_code = excluded.exit_code,
		   directory = excluded.directory
		 WHERE excluded.ts_ms > latest_command.ts_ms
		    OR (excluded.ts_ms = latest_command.ts_ms AND excluded.history_id > latest_command.history_id)`,
		entry.Command,
		entry.ID,
		entry.TimestampMS,
		entry.DurationMS,
		entry.ExitCode,
		entry.Directory,
	)
	if err != nil {
		return fmt.Errorf("updating latest command cache: %w", err)
	}

	return nil
}

func rebuildLatestCommandTx(ctx context.Context, tx *sql.Tx, command string) error {
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM latest_command WHERE command = ?`,
		command,
	); err != nil {
		return fmt.Errorf("clearing latest command cache for %q: %w", command, err)
	}

	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO latest_command (command, history_id, ts_ms, duration, exit_code, directory)
		 SELECT command, id, ts_ms, duration, exit_code, directory
		 FROM history
		 WHERE command = ?
		 ORDER BY ts_ms DESC, id DESC
		 LIMIT 1`,
		command,
	)
	if err != nil {
		return fmt.Errorf("rebuilding latest command cache for %q: %w", command, err)
	}

	return nil
}

func latestSessionCommandTx(ctx context.Context, tx *sql.Tx, sessionID string) (string, error) {
	if sessionID == "" {
		return "", nil
	}

	var command string

	err := tx.QueryRowContext(
		ctx,
		`SELECT command
		 FROM history
		 WHERE session_id = ?
		 ORDER BY ts_ms DESC, id DESC
		 LIMIT 1`,
		sessionID,
	).Scan(&command)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("reading latest session command: %w", err)
	}

	return command, nil
}

func upsertCommandStatsTx(ctx context.Context, tx *sql.Tx, entry HistoryEntry) error {
	successCount := 0
	lastSuccessTS := int64(0)
	lastSuccessID := int64(0)

	if entry.ExitCode == 0 {
		successCount = 1
		lastSuccessTS = entry.TimestampMS
		lastSuccessID = entry.ID
	}

	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO command_stats (
		   command, run_count, success_count,
		   last_ts_ms, last_id, last_exit_code,
		   last_success_ts_ms, last_success_id
		 )
		 VALUES (?, 1, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(command) DO UPDATE SET
		   run_count = command_stats.run_count + 1,
		   success_count = command_stats.success_count + excluded.success_count,
		   last_ts_ms = CASE
		     WHEN excluded.last_ts_ms > command_stats.last_ts_ms
		       OR (excluded.last_ts_ms = command_stats.last_ts_ms AND excluded.last_id > command_stats.last_id)
		     THEN excluded.last_ts_ms ELSE command_stats.last_ts_ms END,
		   last_id = CASE
		     WHEN excluded.last_ts_ms > command_stats.last_ts_ms
		       OR (excluded.last_ts_ms = command_stats.last_ts_ms AND excluded.last_id > command_stats.last_id)
		     THEN excluded.last_id ELSE command_stats.last_id END,
		   last_exit_code = CASE
		     WHEN excluded.last_ts_ms > command_stats.last_ts_ms
		       OR (excluded.last_ts_ms = command_stats.last_ts_ms AND excluded.last_id > command_stats.last_id)
		     THEN excluded.last_exit_code ELSE command_stats.last_exit_code END,
		   last_success_ts_ms = CASE
		     WHEN excluded.success_count > 0 AND (
		       excluded.last_success_ts_ms > command_stats.last_success_ts_ms
		       OR (
		         excluded.last_success_ts_ms = command_stats.last_success_ts_ms
		         AND excluded.last_success_id > command_stats.last_success_id
		       )
		     )
		     THEN excluded.last_success_ts_ms ELSE command_stats.last_success_ts_ms END,
		   last_success_id = CASE
		     WHEN excluded.success_count > 0 AND (
		       excluded.last_success_ts_ms > command_stats.last_success_ts_ms
		       OR (
		         excluded.last_success_ts_ms = command_stats.last_success_ts_ms
		         AND excluded.last_success_id > command_stats.last_success_id
		       )
		     )
		     THEN excluded.last_success_id ELSE command_stats.last_success_id END`,
		entry.Command,
		successCount,
		entry.TimestampMS,
		entry.ID,
		entry.ExitCode,
		lastSuccessTS,
		lastSuccessID,
	)
	if err != nil && !isMissingTableError(err, "command_stats") {
		return fmt.Errorf("updating command stats cache: %w", err)
	}

	return nil
}

func rebuildCommandStatsTx(ctx context.Context, tx *sql.Tx, command string) error {
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM command_stats WHERE command = ?`,
		command,
	); err != nil {
		if isMissingTableError(err, "command_stats") {
			return nil
		}

		return fmt.Errorf("clearing command stats cache for %q: %w", command, err)
	}

	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO command_stats (
		   command, run_count, success_count,
		   last_ts_ms, last_id, last_exit_code,
		   last_success_ts_ms, last_success_id
		 )
		 SELECT
		   h.command,
		   COUNT(*),
		   SUM(CASE WHEN h.exit_code = 0 THEN 1 ELSE 0 END),
		   COALESCE(lc.ts_ms, MAX(h.ts_ms)),
		   COALESCE(lc.history_id, MAX(h.id)),
		   COALESCE(lc.exit_code, 0),
		   COALESCE(MAX(CASE WHEN h.exit_code = 0 THEN h.ts_ms END), 0),
		   COALESCE(MAX(CASE WHEN h.exit_code = 0 THEN h.id END), 0)
		 FROM history h
		 LEFT JOIN latest_command lc ON lc.command = h.command
		 WHERE h.command = ?
		 GROUP BY h.command`,
		command,
	)
	if err != nil {
		return fmt.Errorf("rebuilding command stats cache for %q: %w", command, err)
	}

	return nil
}

func upsertCommandTransitionTx(
	ctx context.Context,
	tx *sql.Tx,
	prevCommand string,
	entry HistoryEntry,
) error {
	if prevCommand == "" || prevCommand == entry.Command || entry.ExitCode == commandNotFoundExit {
		return nil
	}

	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO command_transition (prev_command, next_command, directory, count, last_ts_ms)
		 VALUES (?, ?, ?, 1, ?)
		 ON CONFLICT(prev_command, directory, next_command) DO UPDATE SET
		   count = command_transition.count + 1,
		   last_ts_ms = MAX(command_transition.last_ts_ms, excluded.last_ts_ms)`,
		prevCommand,
		entry.Command,
		entry.Directory,
		entry.TimestampMS,
	)
	if err != nil && !isMissingTableError(err, "command_transition") {
		return fmt.Errorf("updating command transition cache: %w", err)
	}

	return nil
}

func scanCandidateEntries(rows *sql.Rows, limit int, dedupe bool) ([]HistoryEntry, error) {
	var (
		entries []HistoryEntry
		seen    map[string]struct{}
	)

	if limit > 0 {
		entries = make([]HistoryEntry, 0, min(limit, maxCandidatePrealloc))
	}

	if dedupe {
		seen = make(map[string]struct{}, cap(entries))
	}

	for rows.Next() {
		var e HistoryEntry

		err := rows.Scan(
			&e.ID,
			&e.TimestampMS,
			&e.DurationMS,
			&e.ExitCode,
			&e.Command,
			&e.Directory,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning history candidate row: %w", err)
		}

		if dedupe {
			if _, ok := seen[e.Command]; ok {
				continue
			}

			seen[e.Command] = struct{}{}
		}

		entries = append(entries, e)
		if limit > 0 && len(entries) >= limit {
			break
		}
	}

	err := rows.Err()
	if err != nil {
		return nil, fmt.Errorf("iterating history candidate rows: %w", err)
	}

	return entries, nil
}

func scanEntries(rows *sql.Rows) ([]HistoryEntry, error) {
	var entries []HistoryEntry

	for rows.Next() {
		var e HistoryEntry

		err := rows.Scan(&e.ID, &e.TimestampMS, &e.DurationMS, &e.ExitCode,
			&e.Command, &e.Directory, &e.SessionID, &e.Hostname)
		if err != nil {
			return nil, fmt.Errorf("scanning history row: %w", err)
		}

		entries = append(entries, e)
	}

	err := rows.Err()
	if err != nil {
		return nil, fmt.Errorf("iterating history rows: %w", err)
	}

	return entries, nil
}

func isMissingTableError(err error, table string) bool {
	return err != nil && strings.Contains(err.Error(), "no such table: "+table)
}
