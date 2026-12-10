//go:build windows

package cli

// An open SQLite handle on Windows blocks renaming over or deleting the database file,
// so an idle server must not hold one while history is restored or replaced.
const keepDatabaseOpenBetweenRequests = false

func leaveTerminalProcessGroup() {}
