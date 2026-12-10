//go:build !windows

package cli

func hasForbiddenNameCharacter(string) bool {
	return false
}
