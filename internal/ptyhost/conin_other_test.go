//go:build !windows

package ptyhost

import "os"

// conKeys is Windows only. See conin_windows_test.go.
func conKeys(func(string)) { os.Exit(3) }

// conPaste is Windows only. See conin_windows_test.go.
func conPaste(func(string)) { os.Exit(3) }
