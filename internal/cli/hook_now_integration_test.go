//go:build integration

package cli

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestNowLineIsOneLineWithDateWeekdayTimeAndZone(t *testing.T) {
	got := nowLine(time.Date(2026, 10, 22, 8, 38, 0, 0, time.FixedZone("EDT", -4*3600)))
	if got != "now: 2026-10-22 Thu 08:38 EDT" {
		t.Fatalf("got %q", got)
	}
	if strings.Contains(got, "\n") || !regexp.MustCompile(`^now: \d{4}-\d\d-\d\d \w{3} \d\d:\d\d \S+$`).MatchString(got) {
		t.Fatalf("not one now line: %q", got)
	}
}

func TestZoneInitialsAreTheInitialsOfTheWindowsZoneName(t *testing.T) {
	std, dst := "Eastern Standard Time", "Eastern Daylight Time"
	if got := pickZoneInitials(false, std, dst); got != "EST" {
		t.Fatalf("standard: %q", got)
	}
	if got := pickZoneInitials(true, std, dst); got != "EDT" {
		t.Fatalf("daylight: %q", got)
	}
	if got := zoneInitials("  W. Europe   Standard Time"); got != "WEST" {
		t.Fatalf("got %q", got)
	}
	if got := zoneInitials(""); got != "" {
		t.Fatalf("got %q", got)
	}
}
