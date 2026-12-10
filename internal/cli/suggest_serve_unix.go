//go:build !windows

package cli

import "syscall"

const keepDatabaseOpenBetweenRequests = true

func leaveTerminalProcessGroup() {
	// Keys meant for the shell, such as Ctrl+C or Ctrl+Z during a shell loop, signal the
	// terminal's process group and would otherwise kill or stop a coproc server. A session
	// leader cannot move and keeps its group.
	_ = syscall.Setpgid(0, 0)
}
