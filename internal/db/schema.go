package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const schema = `
CREATE TABLE IF NOT EXISTS history (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    ts_ms         INTEGER NOT NULL,
    duration      INTEGER NOT NULL DEFAULT 0,
    exit_code     INTEGER NOT NULL DEFAULT 0,
    command       TEXT    NOT NULL,
    directory     TEXT    NOT NULL DEFAULT '',
    session_id    TEXT    NOT NULL DEFAULT '',
    hostname      TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_history_session_id     ON history(session_id);
CREATE INDEX IF NOT EXISTS idx_history_command        ON history(command);
CREATE INDEX IF NOT EXISTS idx_history_ts_id          ON history(ts_ms DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_history_dir_ts_id      ON history(directory, ts_ms DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_history_dir_exit_ts_id ON history(directory, exit_code, ts_ms DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_history_success_ts_id  ON history(ts_ms DESC, id DESC) WHERE exit_code = 0;
CREATE INDEX IF NOT EXISTS idx_history_failure_ts_id  ON history(ts_ms DESC, id DESC) WHERE exit_code != 0;

CREATE TABLE IF NOT EXISTS latest_command (
    command    TEXT    PRIMARY KEY,
    history_id INTEGER NOT NULL,
    ts_ms      INTEGER NOT NULL,
    duration   INTEGER NOT NULL,
    exit_code  INTEGER NOT NULL,
    directory  TEXT    NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_latest_command_ts_id ON latest_command(ts_ms DESC, history_id DESC);

INSERT OR IGNORE INTO latest_command (command, history_id, ts_ms, duration, exit_code, directory)
SELECT command, id, ts_ms, duration, exit_code, directory
FROM (
    SELECT
        command,
        id,
        ts_ms,
        duration,
        exit_code,
        directory,
        ROW_NUMBER() OVER (PARTITION BY command ORDER BY ts_ms DESC, id DESC) AS rn
    FROM history
    WHERE command NOT IN (SELECT command FROM latest_command)
)
WHERE rn = 1;

PRAGMA user_version = 1;
`

const pendingRecordSchema = `
CREATE TABLE IF NOT EXISTS pending_record (
    name TEXT PRIMARY KEY
);

PRAGMA user_version = 2;
`

const dropUnusedObjectsSchema = `
DROP TRIGGER IF EXISTS history_ai;
DROP TRIGGER IF EXISTS history_ad;
DROP TRIGGER IF EXISTS history_au;
DROP TABLE IF EXISTS history_fts;
DROP INDEX IF EXISTS idx_history_deleted_at_ms;
DROP INDEX IF EXISTS idx_history_ts_ms;
DROP INDEX IF EXISTS idx_history_directory;
DROP INDEX IF EXISTS idx_history_exit_ts_id;
DROP INDEX IF EXISTS idx_latest_command_dir_ts_id;

PRAGMA user_version = 3;
`

const suggestStatsSchema = `
UPDATE history
SET ts_ms = CASE
    WHEN ts_ms >= 100000000000000000 THEN ts_ms / 1000000
    WHEN ts_ms >= 100000000000000 THEN ts_ms / 1000
    ELSE ts_ms
END
WHERE ts_ms >= 100000000000000;

DELETE FROM latest_command
WHERE ts_ms >= 100000000000000;

INSERT OR IGNORE INTO latest_command (command, history_id, ts_ms, duration, exit_code, directory)
SELECT command, id, ts_ms, duration, exit_code, directory
FROM (
    SELECT
        command,
        id,
        ts_ms,
        duration,
        exit_code,
        directory,
        ROW_NUMBER() OVER (PARTITION BY command ORDER BY ts_ms DESC, id DESC) AS rn
    FROM history
    WHERE command NOT IN (SELECT command FROM latest_command)
)
WHERE rn = 1;

CREATE INDEX IF NOT EXISTS idx_history_session_ts_id
    ON history(session_id, ts_ms DESC, id DESC);

CREATE TABLE IF NOT EXISTS command_stats (
    command            TEXT    PRIMARY KEY,
    run_count          INTEGER NOT NULL DEFAULT 0,
    success_count      INTEGER NOT NULL DEFAULT 0,
    last_ts_ms         INTEGER NOT NULL DEFAULT 0,
    last_id            INTEGER NOT NULL DEFAULT 0,
    last_exit_code     INTEGER NOT NULL DEFAULT 0,
    last_success_ts_ms INTEGER NOT NULL DEFAULT 0,
    last_success_id    INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_command_stats_success_ts
    ON command_stats(last_success_ts_ms DESC, last_success_id DESC);

DELETE FROM command_stats;

INSERT INTO command_stats (
    command,
    run_count,
    success_count,
    last_ts_ms,
    last_id,
    last_exit_code,
    last_success_ts_ms,
    last_success_id
)
SELECT
    h.command,
    COUNT(*) AS run_count,
    SUM(CASE WHEN h.exit_code = 0 THEN 1 ELSE 0 END) AS success_count,
    COALESCE(lc.ts_ms, MAX(h.ts_ms)) AS last_ts_ms,
    COALESCE(lc.history_id, MAX(h.id)) AS last_id,
    COALESCE(lc.exit_code, 0) AS last_exit_code,
    COALESCE((
        SELECT s.ts_ms FROM history s
        WHERE s.command = h.command AND s.exit_code = 0
        ORDER BY s.ts_ms DESC, s.id DESC LIMIT 1
    ), 0) AS last_success_ts_ms,
    COALESCE((
        SELECT s.id FROM history s
        WHERE s.command = h.command AND s.exit_code = 0
        ORDER BY s.ts_ms DESC, s.id DESC LIMIT 1
    ), 0) AS last_success_id
FROM history h
LEFT JOIN latest_command lc ON lc.command = h.command
GROUP BY h.command;

CREATE TABLE IF NOT EXISTS command_transition (
    prev_command TEXT    NOT NULL,
    next_command TEXT    NOT NULL,
    directory    TEXT    NOT NULL DEFAULT '',
    count        INTEGER NOT NULL DEFAULT 1,
    last_ts_ms   INTEGER NOT NULL,
    PRIMARY KEY (prev_command, directory, next_command)
);

CREATE INDEX IF NOT EXISTS idx_command_transition_prev
    ON command_transition(prev_command, last_ts_ms DESC);

DELETE FROM command_transition;

WITH ordered AS (
    SELECT
        command,
        directory,
        exit_code,
        ts_ms,
        LAG(command) OVER (PARTITION BY session_id ORDER BY ts_ms ASC, id ASC) AS prev_command
    FROM history
    WHERE session_id != ''
)
INSERT INTO command_transition (prev_command, next_command, directory, count, last_ts_ms)
SELECT
    prev_command,
    command,
    directory,
    COUNT(*),
    MAX(ts_ms)
FROM ordered
WHERE prev_command IS NOT NULL
  AND prev_command != ''
  AND prev_command != command
  AND exit_code != 127
GROUP BY prev_command, directory, command;

PRAGMA user_version = 4;
`

const (
	currentSchemaVersion = len(schemaMigrations)
	requiredObjectCount  = 15
)

var schemaMigrations = [...]struct {
	ddl  string
	name string
}{
	{ddl: schema, name: "schema"},
	{ddl: pendingRecordSchema, name: "pending record schema"},
	{ddl: dropUnusedObjectsSchema, name: "unused object cleanup"},
	{ddl: suggestStatsSchema, name: "suggest stats and transitions"},
}

var (
	errHistoryTableMissing   = errors.New("history table is missing")
	errHistoryColumnsMissing = errors.New("history table is missing required columns")
	errUnsupportedSchema     = errors.New("unsupported schema version")
	requiredHistoryColumns   = map[string]bool{
		"id":         true,
		"ts_ms":      true,
		"duration":   true,
		"exit_code":  true,
		"command":    true,
		"directory":  true,
		"session_id": true,
		"hostname":   true,
	}
)

type rowQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func ValidateHistorySchema(db *sql.DB) error {
	return validateHistorySchema(context.Background(), db)
}

func ValidateSupportedSchemaVersion(ctx context.Context, db *sql.DB) error {
	_, err := validateSupportedSchemaVersion(ctx, db)
	return err
}

func validateHistorySchema(ctx context.Context, db rowQueryer) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(history)`)
	if err != nil {
		return fmt.Errorf("reading history table info: %w", err)
	}

	defer func() { _ = rows.Close() }()

	present := map[string]bool{}

	for rows.Next() {
		var (
			cid        int
			name       string
			columnType string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)

		if err = rows.Scan(&cid, &name, &columnType, &notNull, &defaultVal, &pk); err != nil {
			return fmt.Errorf("scanning history table info row: %w", err)
		}

		present[name] = true
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("iterating history table info rows: %w", err)
	}

	if len(present) == 0 {
		return errHistoryTableMissing
	}

	missing := make([]string, 0, len(requiredHistoryColumns))
	for col := range requiredHistoryColumns {
		if !present[col] {
			missing = append(missing, col)
		}
	}

	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("%w: %s", errHistoryColumnsMissing, strings.Join(missing, ", "))
	}

	return nil
}

func hasRequiredSchemaObjects(ctx context.Context, db rowQueryer) (bool, error) {
	if err := validateHistorySchema(ctx, db); err != nil {
		if errors.Is(err, errHistoryTableMissing) {
			return false, nil
		}

		return false, err
	}

	var count int

	err := db.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM sqlite_master
		 WHERE (type = 'table' AND name IN (
		        'latest_command',
		        'pending_record',
		        'command_stats',
		        'command_transition'
		    ))
		    OR (type = 'index' AND name IN (
		        'idx_history_session_id',
		        'idx_history_session_ts_id',
		        'idx_history_command',
		        'idx_history_ts_id',
		        'idx_history_dir_ts_id',
		        'idx_history_dir_exit_ts_id',
		        'idx_history_success_ts_id',
		        'idx_history_failure_ts_id',
		        'idx_latest_command_ts_id',
		        'idx_command_stats_success_ts',
		        'idx_command_transition_prev'
		    ))`,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("checking schema objects: %w", err)
	}

	return count == requiredObjectCount, nil
}

func ensureSchema(db *sql.DB, version int) error {
	ctx := context.Background()

	if version == currentSchemaVersion {
		ok, err := hasRequiredSchemaObjects(ctx, db)
		if err != nil {
			return err
		}

		if ok {
			return nil
		}
	}

	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("reserving schema connection: %w", err)
	}

	defer func() { _ = conn.Close() }()

	// One immediate transaction keeps concurrent openers and crashes from seeing tables
	// without their indexes, cache rows or user_version.
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("starting schema transaction: %w", err)
	}

	if err = applySchema(ctx, conn); err != nil {
		_, rollbackErr := conn.ExecContext(ctx, "ROLLBACK")
		if rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("rolling back schema transaction: %w", rollbackErr))
		}

		return err
	}

	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		_, _ = conn.ExecContext(ctx, "ROLLBACK")

		return fmt.Errorf("committing schema transaction: %w", err)
	}

	return nil
}

func applySchema(ctx context.Context, conn *sql.Conn) error {
	version, err := validateSupportedSchemaVersion(ctx, conn)
	if err != nil {
		return err
	}

	startIndex := version
	if version > 0 {
		ok, checkErr := hasRequiredSchemaObjects(ctx, conn)
		if checkErr != nil {
			return checkErr
		}

		if ok && version == currentSchemaVersion {
			return nil
		}

		if !ok {
			startIndex = 0
		}
	}

	for _, migration := range schemaMigrations[startIndex:] {
		if _, err = conn.ExecContext(ctx, migration.ddl); err != nil {
			return fmt.Errorf("applying %s: %w", migration.name, err)
		}
	}

	return validateHistorySchema(ctx, conn)
}

func validateSupportedSchemaVersion(ctx context.Context, db rowQueryer) (int, error) {
	version, err := readSQLiteUserVersion(ctx, db)
	if err != nil {
		return 0, fmt.Errorf("reading schema version: %w", err)
	}

	if version < 0 || version > currentSchemaVersion {
		return 0, fmt.Errorf(
			"%w %d: supported range is 0..%d",
			errUnsupportedSchema,
			version,
			currentSchemaVersion,
		)
	}

	return version, nil
}

func readSQLiteUserVersion(ctx context.Context, db rowQueryer) (int, error) {
	row := db.QueryRowContext(ctx, `PRAGMA user_version`)

	var version int
	if err := row.Scan(&version); err != nil {
		return 0, fmt.Errorf("scanning sqlite user_version: %w", err)
	}

	return version, nil
}
