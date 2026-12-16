package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/zigai/zgod/internal/paths"
)

const databaseWriteLockPollInterval = 25 * time.Millisecond

var ErrWriteLockTimeout = errors.New("timed out waiting for database write lock")

type databaseWriteLock struct {
	file *os.File
}

func WithWriteLock(ctx context.Context, dbPath string, fn func() error) error {
	lock, err := acquireDatabaseWriteLock(ctx, dbPath)
	if err != nil {
		return err
	}

	var (
		fnErr    error
		closeErr error
	)

	func() {
		defer func() {
			closeErr = lock.Close()
		}()

		fnErr = fn()
	}()

	if closeErr != nil {
		return errors.Join(fnErr, fmt.Errorf("releasing database write lock: %w", closeErr))
	}

	return fnErr
}

func WriteLockPath(dbPath string) string {
	return dbPath + ".lock"
}

func acquireDatabaseWriteLock(ctx context.Context, dbPath string) (*databaseWriteLock, error) {
	lockPath := WriteLockPath(dbPath)
	if err := paths.EnsureParentDir(lockPath, 0o700); err != nil {
		return nil, fmt.Errorf("ensuring database lock parent directory for %q: %w", lockPath, err)
	}

	// #nosec G703 -- the lock file intentionally follows the configured database path.
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening database lock file %q: %w", lockPath, err)
	}

	if err = lockDatabaseFile(ctx, file); err != nil {
		_ = file.Close()
		return nil, err
	}

	return &databaseWriteLock{file: file}, nil
}

func lockDatabaseFile(ctx context.Context, file *os.File) error {
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w: %w", ErrWriteLockTimeout, err)
		}

		acquired, err := tryLockDatabaseFile(file)
		if err != nil {
			return fmt.Errorf("locking database lock file %q: %w", file.Name(), err)
		}

		if acquired {
			return nil
		}

		timer := time.NewTimer(databaseWriteLockPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("%w: %w", ErrWriteLockTimeout, ctx.Err())
		case <-timer.C:
		}
	}
}

func (l *databaseWriteLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}

	file := l.file
	l.file = nil

	return errors.Join(unlockDatabaseFile(file), file.Close())
}
