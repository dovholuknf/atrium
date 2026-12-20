package daemon

import (
	"strings"
	"testing"
)

func TestCodexLimitsFromReadsTheLastReadingAsFiveHourAndWeekly(t *testing.T) {
	old := `{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":1.0,"resets_at":1},"secondary":null}}}`
	last := `{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":5.9,"resets_at":1797370681},` +
		`"secondary":{"used_percent":58.0,"window_minutes":10080,"resets_at":1797782334}}}}`
	in, ok := codexLimitsFrom(strings.NewReader(old + "\n" + last + "\n" + `{"type":"event_msg","payload":{"type":"other"}}` + "\n"))
	if !ok {
		t.Fatal("no reading found")
	}
	if in.FiveHour == nil || in.FiveHour.Pct != 5 || in.FiveHour.ResetsAt != "2026-12-15T21:38:01Z" {
		t.Fatalf("five hour = %+v", in.FiveHour)
	}
	if in.Weekly == nil || in.Weekly.Pct != 58 {
		t.Fatalf("weekly = %+v", in.Weekly)
	}
	if _, ok := codexLimitsFrom(strings.NewReader(`{"type":"session_meta"}` + "\n")); ok {
		t.Fatal("a rollout with no reading gave one")
	}
}

func TestCodexLimitsFromClassifiesByWindowMinutesWhenPresent(t *testing.T) {
	swapped := `{"payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":40,"window_minutes":10080,"resets_at":2},` +
		`"secondary":{"used_percent":7,"window_minutes":300,"resets_at":1}}}}` + "\n"
	in, ok := codexLimitsFrom(strings.NewReader(swapped))
	if !ok || in.FiveHour == nil || in.FiveHour.Pct != 7 || in.Weekly == nil || in.Weekly.Pct != 40 {
		t.Fatalf("swapped windows = %+v %+v", in.FiveHour, in.Weekly)
	}
	// Only a weekly window, in the primary slot: no five hour figure is invented from it.
	only := `{"payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":40,"window_minutes":10080}}}}` + "\n"
	in, ok = codexLimitsFrom(strings.NewReader(only))
	if !ok || in.FiveHour != nil || in.Weekly == nil || in.Weekly.Pct != 40 {
		t.Fatalf("weekly only = %+v %+v", in.FiveHour, in.Weekly)
	}
	// No minutes: the slots decide.
	bare := `{"payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":3},"secondary":{"used_percent":9}}}}` + "\n"
	in, _ = codexLimitsFrom(strings.NewReader(bare))
	if in.FiveHour == nil || in.FiveHour.Pct != 3 || in.Weekly == nil || in.Weekly.Pct != 9 {
		t.Fatalf("bare windows = %+v %+v", in.FiveHour, in.Weekly)
	}
}
