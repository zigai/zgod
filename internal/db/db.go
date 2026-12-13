package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/zigai/zgod/internal/paths"
)

const (
	sqliteBusyTimeoutMS           = 2000
	sqliteJournalModeRetryCount   = 3
	sqliteJournalModeRetryBackoff = 100 * time.Millisecond
)

var (
	errDatabaseFileDoesNotExist = errors.New("database file does not exist")
	errDatabasePathIsDirectory  = errors.New("database path is a directory")
	errSQLitePragmaNoDetails    = errors.New("sqlite pragma failed without error details")
)

type sqliteDSNOptions struct {
	mode        string
	immutable   bool
	queryOnly   bool
	synchronous string
}

func Open(dbPath string) (*sql.DB, error) {
	if err := ensureFilePermissions(dbPath, 0o600); err != nil {
		return nil, fmt.Errorf("ensuring database file permissions for %q: %w", dbPath, err)
	}

	writableDSN, err := sqliteWritableDSN(dbPath)
	if err != nil {
		return nil, fmt.Errorf("building sqlite DSN for %q: %w", dbPath, err)
	}

	db, err := sql.Open("sqlite", writableDSN)
	if err != nil {
		return nil, fmt.Errorf("opening sqlite database %q: %w", dbPath, err)
	}

	version, err := validateSupportedSchemaVersion(context.Background(), db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("validating database schema version: %w", err)
	}

	if err = ensureSQLiteJournalModeWAL(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	if err = ensureSchema(db, version); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ensuring database schema: %w", err)
	}

	return db, nil
}

func OpenReadOnly(dbPath string) (*sql.DB, error) {
	return OpenReadOnlyContext(context.Background(), dbPath)
}

func OpenReadOnlyContext(ctx context.Context, dbPath string) (*sql.DB, error) {
	info, err := os.Stat(dbPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %q", errDatabaseFileDoesNotExist, dbPath)
		}

		return nil, fmt.Errorf("stating database file %q: %w", dbPath, err)
	}

	if info.IsDir() {
		return nil, fmt.Errorf("%w: %q", errDatabasePathIsDirectory, dbPath)
	}

	readOnlyDSN, err := sqliteReadOnlyDSN(dbPath)
	if err != nil {
		return nil, fmt.Errorf("building read-only sqlite DSN for %q: %w", dbPath, err)
	}

	db, err := sql.Open("sqlite", readOnlyDSN)
	if err != nil {
		return nil, fmt.Errorf("opening sqlite database %q: %w", dbPath, err)
	}

	if _, probeErr := db.ExecContext(ctx, `PRAGMA user_version`); isReadOnlyWALError(probeErr) {
		_ = db.Close()

		immutableDSN, dsnErr := sqliteImmutableReadOnlyDSN(dbPath)
		if dsnErr != nil {
			return nil, fmt.Errorf(
				"building immutable read-only sqlite DSN for %q: %w",
				dbPath,
				dsnErr,
			)
		}

		db, err = sql.Open("sqlite", immutableDSN)
		if err != nil {
			return nil, fmt.Errorf("opening immutable sqlite database %q: %w", dbPath, err)
		}
	}

	return db, nil
}

func IsBusyError(err error) bool {
	if err == nil {
		return false
	}

	if sqliteErr, ok := errors.AsType[*sqlite.Error](err); ok {
		code := sqliteErr.Code()

		return code == sqlite3.SQLITE_BUSY ||
			code == sqlite3.SQLITE_BUSY_RECOVERY ||
			code == sqlite3.SQLITE_BUSY_SNAPSHOT ||
			code == sqlite3.SQLITE_BUSY_TIMEOUT
	}

	msg := strings.ToLower(err.Error())

	return strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked")
}

func IsCorruptError(err error) bool {
	const sqlitePrimaryErrorMask = 0xff

	if err == nil {
		return false
	}

	if sqliteErr, ok := errors.AsType[*sqlite.Error](err); ok {
		primary := sqliteErr.Code() & sqlitePrimaryErrorMask

		return primary == sqlite3.SQLITE_CORRUPT || primary == sqlite3.SQLITE_NOTADB
	}

	msg := strings.ToLower(err.Error())

	return strings.Contains(msg, "file is not a database") ||
		strings.Contains(msg, "database disk image is malformed") ||
		strings.Contains(msg, "sqlite_corrupt") ||
		strings.Contains(msg, "sqlite_notadb")
}

func sqliteReadOnlyDSN(dbPath string) (string, error) {
	return sqliteDSN(dbPath, sqliteDSNOptions{
		mode:        "ro",
		immutable:   false,
		queryOnly:   true,
		synchronous: "",
	})
}

func sqliteImmutableReadOnlyDSN(dbPath string) (string, error) {
	return sqliteDSN(dbPath, sqliteDSNOptions{
		mode:        "ro",
		immutable:   true,
		queryOnly:   true,
		synchronous: "",
	})
}

func sqliteWritableDSN(dbPath string) (string, error) {
	return sqliteDSN(dbPath, sqliteDSNOptions{
		mode:        "",
		immutable:   false,
		queryOnly:   false,
		synchronous: "NORMAL",
	})
}

func isReadOnlyWALError(err error) bool {
	if err == nil {
		return false
	}

	if sqliteErr, ok := errors.AsType[*sqlite.Error](err); ok {
		switch sqliteErr.Code() {
		case sqlite3.SQLITE_READONLY_DIRECTORY,
			sqlite3.SQLITE_READONLY_CANTINIT,
			sqlite3.SQLITE_READONLY_CANTLOCK,
			sqlite3.SQLITE_IOERR_SHMOPEN,
			sqlite3.SQLITE_IOERR_SHMSIZE,
			sqlite3.SQLITE_IOERR_SHMLOCK,
			sqlite3.SQLITE_IOERR_SHMMAP:
			return true
		}
	}

	msg := strings.ToLower(err.Error())

	return strings.Contains(msg, "readonly database") || strings.Contains(msg, "readonly directory")
}

func sqliteDSN(dbPath string, opts sqliteDSNOptions) (string, error) {
	absolutePath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", fmt.Errorf("building absolute path: %w", err)
	}

	uriPath := filepath.ToSlash(absolutePath)
	if volume := filepath.VolumeName(
		absolutePath,
	); volume != "" &&
		!strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}

	query := url.Values{}
	if opts.mode != "" {
		query.Set("mode", opts.mode)
	}

	if opts.immutable {
		query.Set("immutable", "1")
	}

	if opts.queryOnly {
		query.Add("_pragma", "query_only(ON)")
	}

	query.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", sqliteBusyTimeoutMS))

	if opts.synchronous != "" {
		query.Add("_pragma", fmt.Sprintf("synchronous(%s)", opts.synchronous))
	}

	return (&url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: query.Encode(),
	}).String(), nil
}

func ensureFilePermissions(path string, mode os.FileMode) error {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		if err = paths.EnsureParentDir(path, 0o700); err != nil {
			return fmt.Errorf("ensuring database parent directory for %q: %w", path, err)
		}

		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, mode)
		if err != nil {
			return fmt.Errorf("creating database file %q: %w", path, err)
		}

		err = f.Close()
		if err != nil {
			return fmt.Errorf("closing newly created database file %q: %w", path, err)
		}

		return nil
	}

	if err != nil {
		return fmt.Errorf("stating database file %q: %w", path, err)
	}

	if info.IsDir() {
		return fmt.Errorf("%w: %q", errDatabasePathIsDirectory, path)
	}

	if info.Mode().Perm() != mode {
		err = os.Chmod(path, mode)
		if err != nil {
			return fmt.Errorf("setting database file permissions on %q: %w", path, err)
		}

		return nil
	}

	return nil
}

func ensureSQLiteJournalModeWAL(db *sql.DB) error {
	const (
		readPragma  = "PRAGMA journal_mode"
		writePragma = "PRAGMA journal_mode=WAL"
	)

	mode, err := readSQLitePragmaString(db, readPragma)
	if err != nil {
		return fmt.Errorf("reading sqlite pragma %q: %w", readPragma, err)
	}

	if strings.EqualFold(mode, "wal") {
		return nil
	}

	if err = applySQLitePragmaWithRetry(
		db,
		writePragma,
		sqliteJournalModeRetryCount,
		sqliteJournalModeRetryBackoff,
	); err != nil {
		return fmt.Errorf("applying sqlite pragma %q: %w", writePragma, err)
	}

	return nil
}

func readSQLitePragmaString(db *sql.DB, pragma string) (string, error) {
	ctx := context.Background()
	row := db.QueryRowContext(ctx, pragma)

	var value string
	if err := row.Scan(&value); err != nil {
		return "", fmt.Errorf("scanning sqlite pragma %q result: %w", pragma, err)
	}

	return value, nil
}

func applySQLitePragmaWithRetry(
	db *sql.DB,
	pragma string,
	retries int,
	backoff time.Duration,
) error {
	ctx := context.Background()

	var lastErr error

	for attempt := range retries {
		_, err := db.ExecContext(ctx, pragma)
		if err == nil {
			return nil
		}

		if !IsBusyError(err) {
			return fmt.Errorf("applying sqlite pragma %q: %w", pragma, err)
		}

		lastErr = err

		if attempt < retries-1 && backoff > 0 {
			time.Sleep(backoff)
		}
	}

	if lastErr == nil {
		return fmt.Errorf("%w: %q", errSQLitePragmaNoDetails, pragma)
	}

	return lastErr
}
