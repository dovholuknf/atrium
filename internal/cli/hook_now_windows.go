package cli

import (
	"golang.org/x/sys/windows"
)

// localZoneNames are the current standard and daylight names Windows gives the local zone.
func localZoneNames() (std, dst string, ok bool) {
	var z windows.Timezoneinformation
	if _, err := windows.GetTimeZoneInformation(&z); err != nil {
		return "", "", false
	}
	std, dst = windows.UTF16ToString(z.StandardName[:]), windows.UTF16ToString(z.DaylightName[:])
	return std, dst, std != "" && dst != ""
}
