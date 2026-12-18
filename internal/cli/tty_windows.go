//go:build windows

package cli

import (
	"context"
	"os"

	"golang.org/x/sys/windows"
)

func openTTY() (*os.File, *os.File, func(), error) {
	input, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, nil, err
	}

	output, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		_ = input.Close()
		return nil, nil, nil, err
	}

	cleanup := func() {
		_ = output.Close()
		_ = input.Close()
	}

	return input, output, cleanup, nil
}

func queryCursorRow(_ context.Context, _ *os.File, ttyOut *os.File) (int, bool) {
	if ttyOut == nil {
		return 0, false
	}

	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(ttyOut.Fd()), &info); err != nil {
		return 0, false
	}

	row := int(info.CursorPosition.Y) - int(info.Window.Top)
	if row < 0 {
		return 0, false
	}

	return row, true
}
