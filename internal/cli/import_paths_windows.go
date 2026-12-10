//go:build windows

package cli

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Names with characters Windows forbids, such as '|', cannot exist as files.
func isInvalidPathNameError(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_NAME)
}
