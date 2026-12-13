//go:build windows

package config

func isReadOnlyFSError(error) bool {
	return false
}
