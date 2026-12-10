//go:build windows

package cli

import (
	"path/filepath"
	"strings"
)

// No file name on Windows can contain these characters, so a path with one cannot exist.
func hasForbiddenNameCharacter(path string) bool {
	return strings.ContainsFunc(path[len(filepath.VolumeName(path)):], func(r rune) bool {
		return r < ' ' || strings.ContainsRune(`<>"|`, r)
	})
}
