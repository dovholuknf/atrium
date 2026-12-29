package cli

import (
	"path/filepath"

	"github.com/dovholuknf/atrium/internal/daemon"
)

// atriumCmd is how a hint names a command. `sub` is the subcommand.
func atriumCmd(sub string) string {
	return "atrium " + sub
}

// This machine's default ports: board 7778, link 7779, the room's board 7781, its agent listener 7777.

func defaultBoardAddr() string { return "127.0.0.1:7778" }
func defaultLinkAddr() string  { return "127.0.0.1:7779" }
func defaultRoomHTTP() string  { return "127.0.0.1:7781" }
func defaultRoomAgent() string { return "127.0.0.1:7777" }

// hubDir is where the hub keeps its certificates and store. Never the room's directory, so neither overwrites the
// other's keys.
func hubDir() string {
	return filepath.Join(daemon.StateDir(), "hub")
}

// logsDir is the rolling log every atrium process on this machine appends to.
func logsDir() string {
	return filepath.Join(daemon.StateDir(), "logs")
}

// roomDir is where a room keeps its key, its certificate and room.json.
func roomDir() string {
	return filepath.Join(daemon.StateDir(), "room")
}

// defaultRoomDB is the room's database: the one `atrium daemon` has always
// opened, because a room is the daemon now and there is one of them per machine.
func defaultRoomDB() string {
	return daemon.DefaultDBPath()
}

// roomLocation is the room's own address file, in the machine's one place so every hook finds it.
func roomLocation() string {
	if p, err := daemon.DefaultLocationPath(); err == nil {
		return p
	}
	return filepath.Join(daemon.StateDir(), "daemon.json")
}
