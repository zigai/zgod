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
SELECT h.command, h.id, h.ts_ms, h.duration, h.exit_code, h.directory
FROM history h
WHERE NOT EXISTS (
    SELECT 1
    FROM history newer
    WHERE newer.command = h.command
      AND (newer.ts_ms > h.ts_ms OR (newer.ts_ms = h.ts_ms AND newer.id > h.id))
);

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

const (
	currentSchemaVersion = len(schemaMigrations)
	requiredObjectCount  = 10
)

var schemaMigrations = [...]struct {
	ddl  string
	name string
}{
	{ddl: schema, name: "schema"},
	{ddl: pendingRecordSchema, name: "pending record schema"},
	{ddl: dropUnusedObjectsSchema, name: "unused object cleanup"},
}

var (
	errHistoryTableMissing    = errors.New("history table is missing")
	errHistoryColumnsMissing  = errors.New("history table is missing required columns")
	errUnsupportedSchema      = errors.New("unsupported schema version")
	requiredHistoryColumnsSet = map[string]bool{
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

	missing := make([]string, 0, len(requiredHistoryColumnsSet))
	for col := range requiredHistoryColumnsSet {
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
		 WHERE (type = 'table' AND name IN ('latest_command', 'pending_record'))
		    OR (type = 'index' AND name IN (
		        'idx_history_session_id',
		        'idx_history_command',
		        'idx_history_ts_id',
		        'idx_history_dir_ts_id',
		        'idx_history_dir_exit_ts_id',
		        'idx_history_success_ts_id',
		        'idx_history_failure_ts_id',
		        'idx_latest_command_ts_id'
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
