package link

import (
	"testing"
)

// a by=day report that starts over 60 days back still ends on the current day.
func TestReproEfficacyLongRangeEndsOnThisDay(t *testing.T) {
	rep := BuildEfficacy(EffReportIn{By: "day", From: effNow.AddDate(0, 0, -100), Now: effNow})
	want := periodKey(periodStart(effNow, "day"), "day")
	if got := rep.Periods[len(rep.Periods)-1].Key; got != want {
		t.Fatalf("the last period is %s, this day is %s", got, want)
	}
}
