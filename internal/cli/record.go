package cli

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/history"
)

const (
	recordMillisecondsPerSecond int64 = 1000
	recordBusyRetryAttempts           = 5
	recordBusyRetryBackoff            = 250 * time.Millisecond
	recordPendingNameAttempts         = 100
	recordPendingFileExtension        = ".json"
	recordPendingTempPrefix           = ".tmp-"
)

var (
	errPendingRecordNameExhausted = errors.New("exhausted pending history record file names")
	errPendingRecordUnreadable    = errors.New("pending history record is unreadable")
	recordWriteLockTimeout        = 30 * time.Second
)

type pendingHistoryRecord struct {
	TimestampMS int64  `json:"tsMs"`
	DurationMS  int64  `json:"duration"`
	ExitCode    int    `json:"exitCode"`
	Command     string `json:"command"`
	Directory   string `json:"directory"`
	SessionID   string `json:"sessionId"`
	Hostname    string `json:"hostname"`
}

func registerRecordCommand(root *cobra.Command) {
	recordCmd := &cobra.Command{
		Use:    "record",
		Short:  "Record a command to history",
		Hidden: true,
		RunE:   runRecord,
	}
	recordCmd.Flags().
		String("ts", "", "Start `timestamp`: milliseconds, seconds (with 's' suffix), or 'now'")
	recordCmd.Flags().
		Int64("duration", 0, "Duration in `ms` (-1 or omitted: compute from ts; otherwise >=0)")
	recordCmd.Flags().
		Int("exit-code", 0, "Exit `code` (0–4294967295; Windows also accepts signed 32-bit statuses)")
	recordCmd.Flags().String("command", "", "Record `command` string")
	recordCmd.Flags().String("directory", "", "Working directory `dir`")
	recordCmd.Flags().String("session", "", "Session `id`")
	recordCmd.Flags().
		Bool("command-stdin", false, "Read the command from stdin instead of process arguments (maximum 1 MiB)")
	root.AddCommand(recordCmd)
}

func runRecord(cmd *cobra.Command, args []string) error {
	command, _ := cmd.Flags().GetString("command")
	if flagBool(cmd, "command-stdin") {
		data, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), maxCommandBytes+1))
		if err != nil {
			return fmt.Errorf("reading command from stdin: %w", err)
		}

		if len(data) > maxCommandBytes {
			return fmt.Errorf("%w: command exceeds 1 MiB", errUsage)
		}

		command = string(data)
	}

	if command == "" {
		return nil
	}

	// Recording runs after the command, possibly in a cd destination or an
	// untrusted directory, so ./.zgod.toml must not drop or redirect history.
	opts := configOptions(cmd)
	opts.NoLocalConfig = true

	cfg, err := config.LoadWithOptions(opts)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	exitCode, _ := cmd.Flags().GetInt("exit-code")
	directory, _ := cmd.Flags().GetString("directory")

	shouldRecord, err := shouldRecordCommand(cfg, command, exitCode, directory)
	if err != nil {
		return err
	}

	if !shouldRecord {
		return nil
	}

	dbPath, err := cfg.DatabasePath()
	if err != nil {
		return fmt.Errorf("resolving database path: %w", err)
	}

	nowMS := time.Now().UnixMilli()

	timestampMS, durationMS, err := parseRecordTimingMS(cmd, nowMS)
	if err != nil {
		return err
	}

	sessionID, _ := cmd.Flags().GetString("session")
	hostname := currentHostname()

	entry := db.HistoryEntry{
		ID:          0,
		TimestampMS: timestampMS,
		DurationMS:  durationMS,
		ExitCode:    exitCode,
		Command:     command,
		Directory:   directory,
		SessionID:   sessionID,
		Hostname:    hostname,
	}

	if err = insertRecordWithRetry(dbPath, entry); err != nil {
		return fmt.Errorf("recording command history: %w", err)
	}

	return nil
}

func insertRecordWithRetry(dbPath string, entry db.HistoryEntry) error {
	ctx, cancel := context.WithTimeout(context.Background(), recordWriteLockTimeout)
	defer cancel()

	err := db.WithWriteLock(ctx, dbPath, func() error {
		return insertRecordWithQuarantine(dbPath, entry)
	})
	if shouldQueuePendingRecord(err) {
		if queueErr := queuePendingRecord(dbPath, entry); queueErr != nil {
			return fmt.Errorf("queueing history record after database failure: %w", queueErr)
		}

		return nil
	}

	if err != nil {
		return fmt.Errorf("locking database and writing history record: %w", err)
	}

	return nil
}

func insertRecordWithQuarantine(dbPath string, entry db.HistoryEntry) error {
	err := insertRecordTransaction(dbPath, entry)
	if !db.IsCorruptError(err) {
		return err
	}

	if quarantineErr := quarantineCorruptDatabase(dbPath); quarantineErr != nil {
		return errors.Join(err, quarantineErr)
	}

	return insertRecordTransaction(dbPath, entry)
}

func insertRecordTransaction(dbPath string, entry db.HistoryEntry) error {
	pendingPaths, listErr := pendingRecordPaths(dbPath)

	return withRecordDatabase(dbPath, func(database *sql.DB) error {
		drainErr := errors.Join(listErr, drainPendingRecordsLocked(database, pendingPaths))
		if isRecordWriterContention(drainErr) {
			return drainErr
		}

		// A stuck pending file must not cost the current command; search reports drain failures.
		if err := insertRecordLocked(database, entry, ""); err != nil {
			return errors.Join(err, drainErr)
		}

		return nil
	})
}

func quarantineCorruptDatabase(dbPath string) error {
	suffix := fmt.Sprintf(".corrupt-%d", time.Now().UnixNano())
	for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Rename(path, path+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("quarantining corrupt database file %q: %w", path, err)
		}
	}

	return nil
}

func shouldQueuePendingRecord(err error) bool {
	return isRecordWriterContention(err) || db.IsCorruptError(err)
}

func isRecordWriterContention(err error) bool {
	return db.IsBusyError(err) || errors.Is(err, db.ErrWriteLockTimeout)
}

func insertRecordLocked(database *sql.DB, entry db.HistoryEntry, pendingName string) error {
	store := db.NewHistoryStore(database)

	return retryRecordOnBusy(func() error {
		var err error
		if pendingName == "" {
			_, err = store.Insert(entry)
		} else {
			err = store.InsertPending(pendingName, entry)
		}

		if err != nil {
			return fmt.Errorf("writing history record: %w", err)
		}

		return nil
	})
}

func withRecordDatabase(dbPath string, write func(database *sql.DB) error) error {
	var database *sql.DB

	err := retryRecordOnBusy(func() error {
		var openErr error

		database, openErr = db.Open(dbPath)
		if openErr != nil {
			return fmt.Errorf("opening database: %w", openErr)
		}

		return nil
	})
	if err != nil {
		return err
	}

	err = write(database)

	closeErr := database.Close()
	if err == nil && closeErr != nil {
		return fmt.Errorf("closing database: %w", closeErr)
	}

	return err
}

func retryRecordOnBusy(operation func() error) error {
	var err error

	for attempt := 0; attempt <= recordBusyRetryAttempts; attempt++ {
		if err = operation(); !db.IsBusyError(err) {
			return err
		}

		sleepBeforeRecordRetry(attempt)
	}

	return err
}

func pendingRecordsDir(dbPath string) string {
	return dbPath + ".pending"
}

func queuePendingRecord(dbPath string, entry db.HistoryEntry) error {
	dir := pendingRecordsDir(dbPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating pending history directory %q: %w", dir, err)
	}

	data, err := json.Marshal(newPendingHistoryRecord(entry))
	if err != nil {
		return fmt.Errorf("encoding pending history record: %w", err)
	}

	data = append(data, '\n')

	for attempt := range recordPendingNameAttempts {
		name := pendingRecordFileName(entry, attempt)
		tempPath := filepath.Join(dir, recordPendingTempPrefix+name)
		finalPath := filepath.Join(dir, name)

		if err = publishPendingRecordFile(tempPath, finalPath, data); errors.Is(err, os.ErrExist) {
			continue
		}

		if err != nil {
			return err
		}

		return nil
	}

	return errPendingRecordNameExhausted
}

func pendingRecordFileName(entry db.HistoryEntry, attempt int) string {
	return fmt.Sprintf(
		"%020d-%d-%d-%02d%s",
		entry.TimestampMS,
		os.Getpid(),
		time.Now().UnixNano(),
		attempt,
		recordPendingFileExtension,
	)
}

func publishPendingRecordFile(tempPath string, finalPath string, data []byte) error {
	if err := writePendingRecordFile(tempPath, data); err != nil {
		return err
	}

	// The exclusive temporary name prevents another publisher from racing this destination check.
	_, err := os.Lstat(finalPath)
	if err == nil {
		if removeErr := os.Remove(tempPath); removeErr != nil {
			return fmt.Errorf(
				"removing temporary pending history record %q: %w",
				tempPath,
				removeErr,
			)
		}

		return fmt.Errorf("pending history record %q already exists: %w", finalPath, os.ErrExist)
	}

	if !errors.Is(err, os.ErrNotExist) {
		removeErr := os.Remove(tempPath)

		return fmt.Errorf(
			"checking pending history record %q: %w",
			finalPath,
			errors.Join(err, removeErr),
		)
	}

	if err = os.Rename(tempPath, finalPath); err != nil {
		removeErr := os.Remove(tempPath)

		return fmt.Errorf(
			"publishing pending history record %q: %w",
			finalPath,
			errors.Join(err, removeErr),
		)
	}

	return nil
}

func writePendingRecordFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("creating pending history record %q: %w", path, err)
	}

	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		_ = os.Remove(path)

		return fmt.Errorf("writing pending history record %q: %w", path, err)
	}

	if err = file.Close(); err != nil {
		_ = os.Remove(path)

		return fmt.Errorf("closing pending history record %q: %w", path, err)
	}

	return nil
}

func pendingRecordPaths(dbPath string) ([]string, error) {
	dir := pendingRecordsDir(dbPath)

	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("reading pending history directory %q: %w", dir, err)
	}

	pendingPaths := make([]string, 0, len(entries))

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() ||
			strings.HasPrefix(name, recordPendingTempPrefix) ||
			!strings.HasSuffix(name, recordPendingFileExtension) {
			continue
		}

		pendingPaths = append(pendingPaths, filepath.Join(dir, name))
	}

	return pendingPaths, nil
}

func drainPendingRecordsLocked(database *sql.DB, pendingPaths []string) error {
	var failures []error

	for _, path := range pendingPaths {
		err := flushPendingRecordLocked(database, path)
		if err == nil || errors.Is(err, errPendingRecordUnreadable) {
			continue
		}

		if isRecordWriterContention(err) {
			return errors.Join(append(failures, err)...)
		}

		failures = append(failures, err)
	}

	return errors.Join(failures...)
}

func flushPendingRecordLocked(database *sql.DB, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w: reading %q: %w", errPendingRecordUnreadable, path, err)
	}

	var pending pendingHistoryRecord
	if err = json.Unmarshal(data, &pending); err != nil {
		return fmt.Errorf("%w: decoding %q: %w", errPendingRecordUnreadable, path, err)
	}

	if err = insertRecordLocked(
		database,
		pending.historyEntry(),
		filepath.Base(path),
	); err != nil {
		return fmt.Errorf("writing pending history record %q: %w", path, err)
	}

	// The receipt outlives the file so a failed removal never replays the record.
	removed := false

	return retryRecordOnBusy(func() error {
		if !removed {
			if err := os.Remove(path); err != nil {
				return fmt.Errorf("removing pending history record %q: %w", path, err)
			}

			removed = true
		}

		if err := db.NewHistoryStore(database).
			DeletePendingReceipt(filepath.Base(path)); err != nil {
			return fmt.Errorf("cleaning up pending history receipt: %w", err)
		}

		return nil
	})
}

func newPendingHistoryRecord(entry db.HistoryEntry) pendingHistoryRecord {
	return pendingHistoryRecord{
		TimestampMS: entry.TimestampMS,
		DurationMS:  entry.DurationMS,
		ExitCode:    entry.ExitCode,
		Command:     entry.Command,
		Directory:   entry.Directory,
		SessionID:   entry.SessionID,
		Hostname:    entry.Hostname,
	}
}

func (r pendingHistoryRecord) historyEntry() db.HistoryEntry {
	return db.HistoryEntry{
		ID:          0,
		TimestampMS: r.TimestampMS,
		DurationMS:  r.DurationMS,
		ExitCode:    r.ExitCode,
		Command:     r.Command,
		Directory:   r.Directory,
		SessionID:   r.SessionID,
		Hostname:    r.Hostname,
	}
}

func sleepBeforeRecordRetry(attempt int) {
	if attempt < recordBusyRetryAttempts {
		time.Sleep(recordBusyRetryBackoff)
	}
}

func shouldRecordCommand(
	cfg config.Config,
	command string,
	exitCode int,
	directory string,
) (bool, error) {
	filter, err := history.NewFilter(cfg.Filters)
	if err != nil {
		return false, fmt.Errorf("building filter: %w", err)
	}

	return filter.ShouldRecord(command, exitCode, directory), nil
}

func parseRecordTimingMS(cmd *cobra.Command, nowMS int64) (int64, int64, error) {
	timestampMS, err := parseTimestampMS(flagString(cmd, "ts"), nowMS)
	if err != nil {
		return 0, 0, err
	}

	durationMS, _ := cmd.Flags().GetInt64("duration")
	if !cmd.Flags().Changed("duration") {
		durationMS = -1
	}

	if durationMS < -1 {
		return 0, 0, fmt.Errorf("%w: --duration must be -1 or nonnegative", errUsage)
	}

	if durationMS == -1 {
		durationMS = max(nowMS-timestampMS, 0)
	}

	return timestampMS, durationMS, nil
}

func currentHostname() string {
	h, _ := os.Hostname()
	return h
}

// parseTimestampMS accepts now, Unix seconds (optional s suffix), or milliseconds.
func parseTimestampMS(value string, nowMS int64) (int64, error) {
	if value == "" || value == "now" {
		return nowMS, nil
	}

	seconds := strings.HasSuffix(value, "s")
	number := strings.TrimSuffix(value, "s")

	parsed, err := strconv.ParseInt(number, 10, 64)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("%w: --ts requires now or a nonnegative Unix timestamp", errUsage)
	}

	if seconds {
		if parsed > math.MaxInt64/recordMillisecondsPerSecond {
			return 0, fmt.Errorf("%w: --ts seconds overflow milliseconds", errUsage)
		}

		// The unit is explicit, so magnitude must not be re-guessed.
		return parsed * recordMillisecondsPerSecond, nil
	}

	return db.NormalizeTimestampMS(parsed), nil
}
