package ptyhost

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"runtime"
	"strings"
)

// Address is where the host for a state dir listens, and where a daemon dials it. It is a pure function of the state
// dir's full path and the user, so two atriums on one machine never meet, and the name reveals no path.
//
// Windows: a named pipe, `\\.\pipe\atrium-ptyhost-<hash>`. The pipe namespace is flat and global.
//
// Elsewhere: a unix socket `ptyhost-<hash>.sock` inside the state dir, at mode 0600. When that path is over the
// sun_path limit (about 104 bytes on macOS, 108 on Linux), the socket goes to the private directory
// `/tmp/atrium-<uid>/`.
func Address(stateDir string) string {
	h := channelHash(stateDir)
	return channelAddress(stateDir, h)
}

func channelHash(stateDir string) string {
	abs, err := filepath.Abs(stateDir)
	if err != nil {
		abs = stateDir
	}
	abs = filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	sum := sha256.Sum256([]byte(abs + "\x00" + userIdentity()))
	return hex.EncodeToString(sum[:8])
}
