//go:build !windows

package cli

func isInvalidPathNameError(error) bool {
	return false
}
