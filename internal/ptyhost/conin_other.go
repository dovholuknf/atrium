//go:build !windows

package ptyhost

import "os"

// waitConInRead is Windows only. See conin_windows.go.
func waitConInRead(*os.File) {}
