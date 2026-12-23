package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/paths"
)

const (
	createImportStageSQL = `
CREATE TEMP TABLE import_stage (
    stage_id   INTEGER PRIMARY KEY,
    ts_ms      INTEGER NOT NULL,
    duration   INTEGER NOT NULL,
    exit_code  INTEGER NOT NULL,
    command    TEXT    NOT NULL,
    directory  TEXT    NOT NULL,
    session_id TEXT    NOT NULL,
    hostname   TEXT    NOT NULL,
    UNIQUE (ts_ms, duration, exit_code, command, directory, session_id, hostname)
)`

	dropImportStageSQL = `DROP TABLE IF EXISTS temp.import_stage`
)

const (
	importPathUnspecified importPathStatus = iota
	importPathExists
	importPathMissing
	importPathError
)

var (
	errImportSourceEqualsTarget = errors.New(
		"source database must be different from target database",
	)
	errImportSourceRequired = errors.New("source database path is required")
	errImportSourceNotFound = errors.New("source database does not exist")
)

type importOptions struct {
	includeFailed       bool
	includeMissingPaths bool
}

type importSummary struct {
	total               int
	imported            int
	skippedFailed       int
	skippedMissingPaths int
	skippedPathErrors   int
	skippedDuplicates   int
}

type historyEntryStreamer func(context.Context, func(db.HistoryEntry) error) error

type importStageResult struct {
	summary     importSummary
	stagedCount int
}

type importStageBuilder struct {
	tx          *sql.Tx
	opts        importOptions
	pathChecker *importPathCheckCache
	result      importStageResult
}

type importPathStatus int

type importPathCheckCache struct {
	commands map[importCommandPathKey]importPathStatus
	paths    map[importResolvedPathKey]importPathCheckResult
}

type importCommandPathKey struct {
	command          string
	workingDirectory string
}

type importResolvedPathKey struct {
	path        string
	requirement pathRequirement
}

type importPathCheckResult struct {
	exists bool
	err    error
}

func registerImportCommand(root *cobra.Command) {
	importCmd := &cobra.Command{
		Use:   "import <source-db-path|->",
		Short: "Import history from a SQLite database or stdin",
		Args:  exactArgs("<source-db-path|->"),
		RunE:  runImport,
	}
	importCmd.Flags().Bool("include-failed", false, "Include commands with non-zero exit code")
	importCmd.Flags().Bool(
		"include-missing-paths",
		false,
		"Include commands that reference paths missing on this machine",
	)
	importCmd.Flags().Bool("json", false, "Print the import summary as JSON")
	root.AddCommand(importCmd)
}

func importSourceArgument(cmd *cobra.Command, argument string) (string, func(), error) {
	if argument != "-" {
		return argument, func() {}, nil
	}

	file, err := os.CreateTemp("", "zgod-import-*.db")
	if err != nil {
		return "", nil, fmt.Errorf("creating stdin database: %w", err)
	}

	cleanup := func() { _ = os.Remove(file.Name()) }

	if _, err = io.Copy(file, cmd.InOrStdin()); err != nil {
		_ = file.Close()

		cleanup()

		return "", nil, fmt.Errorf("reading SQLite database from stdin: %w", err)
	}

	if err = file.Close(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("closing stdin database: %w", err)
	}

	return file.Name(), cleanup, nil
}

func runImport(cmd *cobra.Command, args []string) error {
	opts, err := readImportOptions(cmd)
	if err != nil {
		return err
	}

	sourceArg, cleanup, err := importSourceArgument(cmd, args[0])
	if err != nil {
		return err
	}
	defer cleanup()

	sourcePath, targetPath, err := resolveImportPaths(cmd, []string{sourceArg})
	if err != nil {
		return err
	}

	sourceDB, err := openImportSourceDatabase(sourcePath)
	if err != nil {
		return err
	}

	defer func() { _ = sourceDB.Close() }()

	var summary importSummary

	err = db.WithWriteLock(context.Background(), targetPath, func() error {
		// Queued records must land first so the import's duplicate check sees them;
		// draining them afterwards would insert rows the import already copied.
		pendingPaths, err := pendingRecordPaths(targetPath)
		if err != nil {
			return fmt.Errorf("draining pending history records: %w", err)
		}

		targetDB, err := openImportTargetDatabase(targetPath)
		if err != nil {
			return err
		}

		defer func() { _ = targetDB.Close() }()

		if err = drainPendingRecordsLocked(targetDB, pendingPaths); err != nil {
			return fmt.Errorf("draining pending history records: %w", err)
		}

		summary, err = importSourceHistoryEntries(targetDB, sourceDB, opts)

		return err
	})
	if err != nil {
		return fmt.Errorf("locking target database for import: %w", err)
	}

	return printImportSummary(cmd, summary)
}

func resolveImportPaths(cmd *cobra.Command, args []string) (string, string, error) {
	sourcePath, err := resolveExistingPath(args)
	if err != nil {
		return "", "", err
	}

	targetPath, err := resolveTargetImportPath(cmd)
	if err != nil {
		return "", "", err
	}

	sameFile, err := pathsReferToSameFile(sourcePath, targetPath)
	if err != nil {
		return "", "", err
	}

	if sameFile {
		return "", "", errImportSourceEqualsTarget
	}

	return sourcePath, targetPath, nil
}

func resolveTargetImportPath(cmd *cobra.Command) (string, error) {
	cfg, err := config.LoadWithOptions(configOptions(cmd))
	if err != nil {
		return "", fmt.Errorf("loading config: %w", err)
	}

	targetPath, err := cfg.DatabasePath()
	if err != nil {
		return "", fmt.Errorf("resolving database path: %w", err)
	}

	targetPath, err = normalizePath(targetPath)
	if err != nil {
		return "", fmt.Errorf("normalizing target database path: %w", err)
	}

	return targetPath, nil
}

func openImportSourceDatabase(sourcePath string) (*sql.DB, error) {
	sourceDB, err := db.OpenReadOnly(context.Background(), sourcePath)
	if err != nil {
		return nil, wrapImportSourceAccessError("opening", sourcePath, err)
	}

	if err = db.ValidateHistorySchema(sourceDB); err != nil {
		_ = sourceDB.Close()

		return nil, fmt.Errorf("validating source database schema: %w", err)
	}

	return sourceDB, nil
}

func openImportTargetDatabase(targetPath string) (*sql.DB, error) {
	targetDB, err := db.Open(targetPath)
	if err != nil {
		return nil, fmt.Errorf("opening target database: %w", err)
	}

	return targetDB, nil
}

func printImportSummary(cmd *cobra.Command, summary importSummary) error {
	if flagBool(cmd, "json") {
		return writeJSON(cmd.OutOrStdout(), map[string]int{
			"total":               summary.total,
			"imported":            summary.imported,
			"skippedFailed":       summary.skippedFailed,
			"skippedMissingPaths": summary.skippedMissingPaths,
			"skippedPathErrors":   summary.skippedPathErrors,
			"skippedDuplicates":   summary.skippedDuplicates,
		})
	}

	_, err := fmt.Fprintf(
		cmd.ErrOrStderr(),
		"Import complete: total=%d imported=%d skipped_failed=%d skipped_missing_paths=%d "+
			"skipped_path_errors=%d skipped_duplicates=%d\n",
		summary.total,
		summary.imported,
		summary.skippedFailed,
		summary.skippedMissingPaths,
		summary.skippedPathErrors,
		summary.skippedDuplicates,
	)
	if err != nil {
		return fmt.Errorf("writing import summary: %w", err)
	}

	return nil
}

func readImportOptions(cmd *cobra.Command) (importOptions, error) {
	includeFailed, err := cmd.Flags().GetBool("include-failed")
	if err != nil {
		return importOptions{}, fmt.Errorf("reading --include-failed flag: %w", err)
	}

	includeMissingPaths, err := cmd.Flags().GetBool("include-missing-paths")
	if err != nil {
		return importOptions{}, fmt.Errorf("reading --include-missing-paths flag: %w", err)
	}

	return importOptions{
		includeFailed:       includeFailed,
		includeMissingPaths: includeMissingPaths,
	}, nil
}

func resolveExistingPath(args []string) (string, error) {
	if len(args) == 0 || args[0] == "" {
		return "", errImportSourceRequired
	}

	path, err := paths.ExpandTilde(args[0])
	if err != nil {
		return "", fmt.Errorf("expanding source database path %q: %w", args[0], err)
	}

	path, err = normalizePath(path)
	if err != nil {
		return "", fmt.Errorf("normalizing source database path: %w", err)
	}

	if _, err = os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %q", errImportSourceNotFound, path)
		}

		return "", wrapImportSourceAccessError("stating", path, err)
	}

	return path, nil
}

func wrapImportSourceAccessError(action string, sourcePath string, err error) error {
	if !isPermissionDeniedError(err) {
		return fmt.Errorf("%s source database %q: %w", action, sourcePath, err)
	}

	return fmt.Errorf(
		"%s source database %q: permission denied; %s: %w",
		action,
		sourcePath,
		importSourcePermissionHint(),
		err,
	)
}

func isPermissionDeniedError(err error) bool {
	if errors.Is(err, os.ErrPermission) {
		return true
	}

	message := strings.ToLower(err.Error())

	return strings.Contains(message, "permission denied") ||
		strings.Contains(message, "access is denied")
}

func importSourcePermissionHint() string {
	if runtime.GOOS == "windows" {
		return "rerun from an elevated terminal or adjust file permissions"
	}

	return "rerun the command with sudo or adjust file permissions"
}

func normalizePath(path string) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("building absolute path for %q: %w", path, err)
	}

	absPath = filepath.Clean(absPath)

	resolvedPath, err := filepath.EvalSymlinks(absPath)
	if err == nil {
		return filepath.Clean(resolvedPath), nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("resolving symlinks for %q: %w", absPath, err)
	}

	return absPath, nil
}

func pathsReferToSameFile(sourcePath string, targetPath string) (bool, error) {
	sourceInfo, err := os.Stat(sourcePath)
	if err != nil {
		return false, fmt.Errorf("stating source database %q: %w", sourcePath, err)
	}

	targetInfo, err := os.Stat(targetPath)
	if err == nil {
		return os.SameFile(sourceInfo, targetInfo), nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("stating target database %q: %w", targetPath, err)
	}

	return sourcePath == targetPath, nil
}

func importSourceHistoryEntries(
	targetDB *sql.DB,
	sourceDB *sql.DB,
	opts importOptions,
) (importSummary, error) {
	sourceStore := db.NewHistoryStore(sourceDB)

	return importHistoryEntriesFromStreamer(targetDB, opts, sourceStore.ForEach)
}

func importHistoryEntries(
	targetDB *sql.DB,
	entries []db.HistoryEntry,
) (importSummary, error) {
	return importHistoryEntriesFromStreamer(
		targetDB,
		importOptions{
			includeFailed:       false,
			includeMissingPaths: false,
		},
		func(ctx context.Context, visit func(db.HistoryEntry) error) error {
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return fmt.Errorf("checking import context: %w", err)
				}

				if err := visit(entry); err != nil {
					return err
				}
			}

			return nil
		},
	)
}

func importHistoryEntriesFromStreamer(
	targetDB *sql.DB,
	opts importOptions,
	stream historyEntryStreamer,
) (importSummary, error) {
	ctx := context.Background()

	tx, err := targetDB.BeginTx(ctx, nil)
	if err != nil {
		return importSummary{}, fmt.Errorf("starting import transaction: %w", err)
	}

	committed := false

	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if err := resetImportStageTx(ctx, tx); err != nil {
		return importSummary{}, err
	}

	stageResult, err := stageStreamedImportEntriesTx(ctx, tx, opts, stream)
	if err != nil {
		return importSummary{}, err
	}

	imported, err := insertStagedHistoryTx(ctx, tx)
	if err != nil {
		return importSummary{}, err
	}

	summary := stageResult.summary
	summary.imported = imported
	summary.skippedDuplicates += stageResult.stagedCount - imported

	if stageResult.stagedCount > 0 {
		if err := upsertLatestCommandsForImportStageTx(ctx, tx); err != nil {
			return importSummary{}, err
		}

		if err := rebuildSuggestCachesForImportStageTx(ctx, tx); err != nil {
			return importSummary{}, err
		}
	}

	if err := dropImportStageTx(ctx, tx); err != nil {
		return importSummary{}, err
	}

	if err = tx.Commit(); err != nil {
		return importSummary{}, fmt.Errorf("committing import transaction: %w", err)
	}

	committed = true

	return summary, nil
}

func stageStreamedImportEntriesTx(
	ctx context.Context,
	tx *sql.Tx,
	opts importOptions,
	stream historyEntryStreamer,
) (importStageResult, error) {
	builder := importStageBuilder{
		tx:          tx,
		opts:        opts,
		pathChecker: newImportPathCheckCache(),
		result: importStageResult{
			summary:     newImportSummary(),
			stagedCount: 0,
		},
	}

	err := stream(ctx, func(entry db.HistoryEntry) error {
		return builder.stage(ctx, entry)
	})
	if err != nil {
		return importStageResult{}, fmt.Errorf("streaming source history entries: %w", err)
	}

	return builder.result, nil
}

func (b *importStageBuilder) stage(ctx context.Context, entry db.HistoryEntry) error {
	b.result.summary.total++

	if b.skip(entry) {
		return nil
	}

	inserted, err := stageImportEntryTx(ctx, b.tx, entry)
	if err != nil {
		return fmt.Errorf("staging history entry: %w", err)
	}

	if inserted {
		b.result.stagedCount++
		return nil
	}

	b.result.summary.skippedDuplicates++

	return nil
}

func (b *importStageBuilder) skip(entry db.HistoryEntry) bool {
	if !b.opts.includeFailed && entry.ExitCode != 0 {
		b.result.summary.skippedFailed++
		return true
	}

	if b.opts.includeMissingPaths {
		return false
	}

	switch b.pathChecker.commandPathStatus(entry.Command, entry.Directory) {
	case importPathUnspecified, importPathExists:
		return false
	case importPathMissing:
		b.result.summary.skippedMissingPaths++
	case importPathError:
		b.result.summary.skippedPathErrors++
	}

	return true
}

func resetImportStageTx(ctx context.Context, tx *sql.Tx) error {
	if err := dropImportStageTx(ctx, tx); err != nil {
		return err
	}

	_, err := tx.ExecContext(ctx, createImportStageSQL)
	if err != nil {
		return fmt.Errorf("creating temporary import stage: %w", err)
	}

	return nil
}

func dropImportStageTx(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, dropImportStageSQL)
	if err != nil {
		return fmt.Errorf("dropping temporary import stage: %w", err)
	}

	return nil
}

func stageImportEntryTx(ctx context.Context, tx *sql.Tx, entry db.HistoryEntry) (bool, error) {
	entry.TimestampMS = db.NormalizeTimestampMS(entry.TimestampMS)

	res, err := tx.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO import_stage (
		   ts_ms, duration, exit_code, command, directory, session_id, hostname
		 )
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		entry.TimestampMS,
		entry.DurationMS,
		entry.ExitCode,
		entry.Command,
		entry.Directory,
		entry.SessionID,
		entry.Hostname,
	)
	if err != nil {
		return false, fmt.Errorf("inserting temporary import stage row: %w", err)
	}

	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("reading affected rows for temporary import stage row: %w", err)
	}

	return rowsAffected > 0, nil
}

func insertStagedHistoryTx(ctx context.Context, tx *sql.Tx) (int, error) {
	res, err := tx.ExecContext(
		ctx,
		`INSERT INTO history (ts_ms, duration, exit_code, command, directory, session_id, hostname)
		 SELECT s.ts_ms, s.duration, s.exit_code, s.command, s.directory, s.session_id, s.hostname
		 FROM import_stage s
		 WHERE NOT EXISTS (
		   SELECT 1 FROM history h
		   WHERE h.ts_ms = s.ts_ms
		     AND h.duration = s.duration
		     AND h.exit_code = s.exit_code
		     AND h.command = s.command
		     AND h.directory = s.directory
		     AND h.session_id = s.session_id
		     AND h.hostname = s.hostname
		 )
		 ORDER BY s.stage_id`,
	)
	if err != nil {
		return 0, fmt.Errorf("inserting staged history rows: %w", err)
	}

	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("reading affected rows for staged history insert: %w", err)
	}

	return int(rowsAffected), nil
}

func upsertLatestCommandsForImportStageTx(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO latest_command (command, history_id, ts_ms, duration, exit_code, directory)
		 SELECT h.command, h.id, h.ts_ms, h.duration, h.exit_code, h.directory
		 FROM history h
		 JOIN import_stage s
		   ON h.ts_ms = s.ts_ms
		  AND h.duration = s.duration
		  AND h.exit_code = s.exit_code
		  AND h.command = s.command
		  AND h.directory = s.directory
		  AND h.session_id = s.session_id
		  AND h.hostname = s.hostname
		 WHERE 1 = 1
		 ON CONFLICT(command) DO UPDATE SET
		   history_id = excluded.history_id,
		   ts_ms = excluded.ts_ms,
		   duration = excluded.duration,
		   exit_code = excluded.exit_code,
		   directory = excluded.directory
		 WHERE excluded.ts_ms > latest_command.ts_ms
		    OR (excluded.ts_ms = latest_command.ts_ms AND excluded.history_id > latest_command.history_id)`,
	)
	if err != nil {
		return fmt.Errorf("updating latest command cache for import: %w", err)
	}

	return nil
}

func rebuildSuggestCachesForImportStageTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM command_stats
		 WHERE command IN (SELECT DISTINCT command FROM import_stage)`,
	); err != nil {
		return fmt.Errorf("clearing command stats cache for import: %w", err)
	}

	if _, err := tx.ExecContext(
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
		   COALESCE((
		     SELECT s.ts_ms FROM history s
		     WHERE s.command = h.command AND s.exit_code = 0
		     ORDER BY s.ts_ms DESC, s.id DESC LIMIT 1
		   ), 0),
		   COALESCE((
		     SELECT s.id FROM history s
		     WHERE s.command = h.command AND s.exit_code = 0
		     ORDER BY s.ts_ms DESC, s.id DESC LIMIT 1
		   ), 0)
		 FROM history h
		 LEFT JOIN latest_command lc ON lc.command = h.command
		 WHERE h.command IN (SELECT DISTINCT command FROM import_stage)
		 GROUP BY h.command`,
	); err != nil {
		return fmt.Errorf("rebuilding command stats cache for import: %w", err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM command_transition`,
	); err != nil {
		return fmt.Errorf("clearing command transitions for import: %w", err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`WITH ordered AS (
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
		 GROUP BY prev_command, directory, command`,
	); err != nil {
		return fmt.Errorf("rebuilding command transitions for import: %w", err)
	}

	return nil
}

func newImportPathCheckCache() *importPathCheckCache {
	return &importPathCheckCache{
		commands: map[importCommandPathKey]importPathStatus{},
		paths:    map[importResolvedPathKey]importPathCheckResult{},
	}
}

func (c *importPathCheckCache) commandPathStatus(
	command string,
	workingDirectory string,
) importPathStatus {
	key := importCommandPathKey{
		command:          command,
		workingDirectory: workingDirectory,
	}
	if status, ok := c.commands[key]; ok {
		return status
	}

	exists, err := commandReferencesExistingPathsWithMatcher(
		command,
		workingDirectory,
		c.pathMatchesRequirement,
	)
	status := importPathExists

	switch {
	case err != nil:
		status = importPathError
	case !exists:
		status = importPathMissing
	}

	c.commands[key] = status

	return status
}

func (c *importPathCheckCache) pathMatchesRequirement(
	path string,
	requirement pathRequirement,
) (bool, error) {
	key := importResolvedPathKey{
		path:        path,
		requirement: requirement,
	}
	if result, ok := c.paths[key]; ok {
		return result.exists, result.err
	}

	exists, err := commandPathMatchesRequirement(path, requirement)
	c.paths[key] = importPathCheckResult{
		exists: exists,
		err:    err,
	}

	return exists, err
}

func newImportSummary() importSummary {
	return importSummary{
		total:               0,
		imported:            0,
		skippedFailed:       0,
		skippedMissingPaths: 0,
		skippedPathErrors:   0,
		skippedDuplicates:   0,
	}
}
