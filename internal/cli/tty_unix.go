//go:build !windows

package cli

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

const (
	cursorQueryTimeout  = 50 * time.Millisecond
	cursorReplyMaxBytes = 64
)

func openTTY() (*os.File, *os.File, func(), error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("opening /dev/tty: %w", err)
	}

	cleanup := func() {
		_ = f.Close()
	}

	return f, f, cleanup, nil
}

func queryCursorRow(ctx context.Context, ttyIn *os.File, ttyOut *os.File) (int, bool) {
	if ttyIn == nil || ttyOut == nil || os.Getenv("TERM") == "dumb" || ctx.Err() != nil {
		return 0, false
	}

	rawFD := ttyIn.Fd()
	if rawFD > math.MaxInt32 {
		return 0, false
	}

	prevState, err := term.MakeRaw(rawFD)
	if err != nil {
		return 0, false
	}

	defer func() { _ = term.Restore(rawFD, prevState) }()

	fd := int32(rawFD)

	// Skip probing if keystrokes are already queued so typeahead is not consumed.
	ready, pollErr := unix.Poll([]unix.PollFd{{Fd: fd, Events: unix.POLLIN, Revents: 0}}, 0)
	if pollErr != nil || ready > 0 {
		return 0, false
	}

	if _, err = ttyOut.WriteString("\x1b[6n"); err != nil {
		return 0, false
	}

	return readCursorPositionReply(ctx, fd)
}

func readCursorPositionReply(ctx context.Context, fd int32) (int, bool) {
	deadline := time.Now().Add(cursorQueryTimeout)
	reply := make([]byte, 0, cursorReplyMaxBytes)

	var chunk [32]byte

	for len(reply) < cursorReplyMaxBytes {
		remaining := time.Until(deadline)
		if ctx.Err() != nil || remaining <= 0 {
			return 0, false
		}

		ready, ok := pollReadableFD(fd, max(int(remaining.Milliseconds()), 1))
		if !ok {
			return 0, false
		}

		if !ready {
			continue
		}

		readN, readErr := unix.Read(int(fd), chunk[:])
		if errors.Is(readErr, unix.EINTR) {
			continue
		}

		if readErr != nil || readN <= 0 {
			return 0, false
		}

		space := cursorReplyMaxBytes - len(reply)
		reply = append(reply, chunk[:min(readN, space)]...)

		if row, found := parseCursorPositionReport(reply); found {
			return row, true
		}
	}

	return 0, false
}

func pollReadableFD(fd int32, timeoutMS int) (bool, bool) {
	pfd := []unix.PollFd{{Fd: fd, Events: unix.POLLIN, Revents: 0}}

	ready, err := unix.Poll(pfd, timeoutMS)
	if errors.Is(err, unix.EINTR) {
		return false, true
	}

	if err != nil || ready <= 0 || pfd[0].Revents&unix.POLLIN == 0 {
		return false, false
	}

	return true, true
}
