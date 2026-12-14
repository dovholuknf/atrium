//go:build !windows

package cli

func localZoneNames() (std, dst string, ok bool) { return "", "", false }
