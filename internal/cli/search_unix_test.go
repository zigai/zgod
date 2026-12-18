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
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"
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

func TestSearchInteractivePTYSubprocessHelper(t *testing.T) {
	if os.Getenv("ZGOD_TEST_SEARCH_PTY_HELPER") != "1" {
		return
	}

	dbPath := os.Getenv("ZGOD_TEST_DB_PATH")
	code := execute(
		[]string{"search", "--no-config", "--set", fmt.Sprintf("db.path=%q", dbPath)},
		os.Stdin,
		os.Stdout,
		os.Stderr,
	)

	// macOS revokes the terminal when its session leader exits, so record the final state here.
	lflag := strconv.FormatUint(terminalLflag(t, os.NewFile(3, "tty")), 10)
	if err := os.WriteFile(os.Getenv("ZGOD_TEST_LFLAG_PATH"), []byte(lflag), 0o600); err != nil {
		t.Fatal(err)
	}

	os.Exit(code)
}

func terminalLflag(t *testing.T, file *os.File) uint64 {
	t.Helper()

	state, err := term.GetState(file.Fd())
	if err != nil {
		t.Fatalf("reading terminal state: %v", err)
	}

	lflag := reflect.ValueOf(state).Elem().Field(0).Field(0).FieldByName("Lflag")
	if !lflag.IsValid() {
		t.Fatal("terminal state has no Lflag field")
	}

	return lflag.Uint()
}

func waitForSearchPTYCondition(t *testing.T, condition func() bool, message string) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		if condition() {
			return
		}

		if time.Now().After(deadline) {
			t.Fatal(message)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func TestSearchInteractivePTYNoOSC11AndRestoresTerminal(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "history.db")
	executeSuccessfully(
		t,
		[]string{
			"record", "--no-config", "--set", fmt.Sprintf("db.path=%q", dbPath),
			"--command", "echo hello",
		},
		"",
		&bytes.Buffer{},
		&bytes.Buffer{},
	)

	for _, testCase := range []struct {
		name      string
		noColor   string
		interrupt func(*exec.Cmd, *os.File) error
	}{
		{
			name:    "default",
			noColor: "",
			interrupt: func(_ *exec.Cmd, master *os.File) error {
				_, err := master.Write([]byte{3})
				return err
			},
		},
		{
			name:    "no-color",
			noColor: "1",
			interrupt: func(cmd *exec.Cmd, _ *os.File) error {
				return cmd.Process.Signal(syscall.SIGINT)
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv("TERM", "xterm-256color")
			t.Setenv("COLORTERM", "truecolor")
			t.Setenv("CLICOLOR", "")
			t.Setenv("CLICOLOR_FORCE", "")
			t.Setenv("NO_COLOR", testCase.noColor)

			masterA, slaveA, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}

			masterB, slaveB, err := pty.Open()
			if err != nil {
				_ = masterA.Close()
				_ = slaveA.Close()

				t.Fatal(err)
			}

			t.Cleanup(func() {
				_ = masterA.Close()
				_ = slaveA.Close()
				_ = masterB.Close()
				_ = slaveB.Close()
			})

			winsize := &pty.Winsize{Rows: 24, Cols: 80}
			if err = pty.Setsize(masterA, winsize); err != nil {
				t.Fatal(err)
			}

			if err = pty.Setsize(masterB, winsize); err != nil {
				t.Fatal(err)
			}

			if initialLflag := terminalLflag(
				t,
				slaveB,
			); initialLflag&(unix.ICANON|unix.ECHO) != unix.ICANON|unix.ECHO {
				t.Fatalf("initial Lflag = %#x, want ICANON and ECHO set", initialLflag)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			var stderr bytes.Buffer

			lflagPath := filepath.Join(t.TempDir(), "lflag")

			cmd := exec.CommandContext(
				ctx,
				os.Args[0],
				"-test.run=^TestSearchInteractivePTYSubprocessHelper$",
			)

			cmd.Env = append(
				os.Environ(),
				"ZGOD_TEST_SEARCH_PTY_HELPER=1",
				"ZGOD_TEST_DB_PATH="+dbPath,
				"ZGOD_TEST_LFLAG_PATH="+lflagPath,
			)
			cmd.Stdin = slaveA
			cmd.Stdout = slaveA
			cmd.Stderr = &stderr
			cmd.ExtraFiles = []*os.File{slaveB}
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 3}

			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}

			_ = slaveA.Close()

			var outputMu sync.Mutex

			var output strings.Builder

			readDone := make(chan struct{})
			go func() {
				defer close(readDone)

				buffer := make([]byte, 4096)
				for {
					n, readErr := masterB.Read(buffer)
					if n > 0 {
						outputMu.Lock()
						output.Write(buffer[:n])
						outputMu.Unlock()
					}

					if readErr != nil {
						return
					}
				}
			}()

			snapshot := func() string {
				outputMu.Lock()
				defer outputMu.Unlock()

				return output.String()
			}

			waitForSearchPTYCondition(t, func() bool {
				return terminalLflag(t, slaveB)&(unix.ICANON|unix.ECHO) == 0 &&
					strings.Contains(snapshot(), "\x1b[?25l")
			}, "search did not enter raw mode and hide the cursor")

			if strings.Contains(snapshot(), "\x1b]11;?") {
				t.Fatalf("search emitted OSC 11 on /dev/tty: %q", snapshot())
			}

			if err = testCase.interrupt(cmd, masterB); err != nil {
				t.Fatal(err)
			}

			waitErr := cmd.Wait()

			var exitErr *exec.ExitError
			if !errors.As(waitErr, &exitErr) || exitErr.ExitCode() != exitInterrupted {
				t.Fatalf(
					"interrupt exit = %v, want %d (stderr=%q)",
					waitErr,
					exitInterrupted,
					stderr.String(),
				)
			}

			waitForSearchPTYCondition(
				t,
				func() bool { return strings.Contains(snapshot(), "\x1b[?25h") },
				"search did not restore the cursor",
			)

			recorded, err := os.ReadFile(lflagPath)
			if err != nil {
				t.Fatal(err)
			}

			lflag, err := strconv.ParseUint(string(recorded), 10, 64)
			if err != nil {
				t.Fatal(err)
			}

			if lflag&(unix.ICANON|unix.ECHO) != unix.ICANON|unix.ECHO {
				t.Fatalf("restored Lflag = %#x, want ICANON and ECHO set", lflag)
			}

			if strings.Contains(snapshot(), "\x1b]11;?") {
				t.Fatalf("search emitted OSC 11 on /dev/tty: %q", snapshot())
			}

			_ = slaveB.Close()

			select {
			case <-readDone:
			case <-time.After(time.Second):
				_ = masterB.Close()

				<-readDone
			}

			_ = masterB.Close()
			_ = masterA.Close()
		})
	}
}
