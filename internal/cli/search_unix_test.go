//go:build !windows

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestSearchSIGTERMSubprocessHelper(t *testing.T) {
	if os.Getenv("ZGOD_TEST_SIGTERM_HELPER") != "1" {
		return
	}

	dbPath := os.Getenv("ZGOD_TEST_DB_PATH")
	code := execute(
		[]string{"search", "--shell", "--no-config", "--set", fmt.Sprintf("db.path=%q", dbPath)},
		os.Stdin,
		os.Stdout,
		os.Stderr,
	)
	os.Exit(code)
}

func TestSearchSIGTERMExitsInterruptedWithoutOutput(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")
	executeSuccessfully(
		t,
		[]string{
			"record",
			"--no-config",
			"--set", fmt.Sprintf("db.path=%q", dbPath),
			"--command", "echo hello",
		},
		"",
		&bytes.Buffer{},
		&bytes.Buffer{},
	)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// #nosec G204 -- re-executes current go test binary for isolated SIGTERM signal test
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSearchSIGTERMSubprocessHelper$")

	cmd.Env = append(os.Environ(),
		"ZGOD_TEST_SIGTERM_HELPER=1",
		"ZGOD_TEST_DB_PATH="+dbPath,
		"TERM=xterm-256color",
	)

	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()

	if err = pty.Setsize(master, &pty.Winsize{Rows: 24, Cols: 80}); err != nil {
		_ = slave.Close()

		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer

	cmd.Stdin = slave
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}

	if err = cmd.Start(); err != nil {
		_ = slave.Close()

		t.Fatal(err)
	}

	_ = slave.Close()

	readyCh := make(chan string, 1)

	go func() {
		var (
			buf  [4096]byte
			read strings.Builder
		)

		for {
			n, readErr := master.Read(buf[:])
			if n > 0 {
				read.Write(buf[:n])

				if strings.Contains(read.String(), "echo hello") {
					select {
					case readyCh <- read.String():
					default:
					}
				}
			}

			if readErr != nil {
				select {
				case readyCh <- read.String():
				default:
				}

				return
			}
		}
	}()

	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for search UI output; stderr=%q", stderr.String())
	}

	if err = cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	waitErr := cmd.Wait()

	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) || exitErr.ExitCode() != exitInterrupted {
		t.Fatalf(
			"SIGTERM exit = %v, want %d (stderr=%q)",
			waitErr,
			exitInterrupted,
			stderr.String(),
		)
	}

	if stdout.Len() != 0 {
		t.Fatalf("SIGTERM wrote selection to stdout: %q", stdout.String())
	}
}
