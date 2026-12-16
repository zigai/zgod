package shell

import (
	"errors"
	"fmt"
)

const (
	ShellUnspecified Shell = iota
	ShellZsh
	ShellBash
	ShellFish
	ShellPowerShell
	ShellPwsh
)

const shellNamePowerShell = "powershell"

var errUnsupportedShell = errors.New("unsupported shell")

type Shell int

func Parse(name string) (Shell, error) {
	switch name {
	case "zsh":
		return ShellZsh, nil
	case "bash":
		return ShellBash, nil
	case "fish":
		return ShellFish, nil
	case shellNamePowerShell:
		return ShellPowerShell, nil
	case "pwsh":
		return ShellPwsh, nil
	default:
		return ShellUnspecified, fmt.Errorf(
			"%w: %s (supported: zsh, bash, fish, powershell, pwsh)",
			errUnsupportedShell,
			name,
		)
	}
}

func (s Shell) String() string {
	switch s {
	case ShellZsh:
		return "zsh"
	case ShellBash:
		return "bash"
	case ShellFish:
		return "fish"
	case ShellPowerShell:
		return shellNamePowerShell
	case ShellPwsh:
		return "pwsh"
	case ShellUnspecified:
	}

	return "unknown"
}
