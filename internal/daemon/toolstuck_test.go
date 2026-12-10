package daemon

import (
	"testing"
	"time"
)

func TestCardCPUQuiet(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		at   []time.Duration
		ns   []int64
		want bool
	}{
		{"idle for the whole window", []time.Duration{0, 5 * time.Minute}, []int64{4e9, 4e9 + 1e8}, true},
		{"busy", []time.Duration{0, 5 * time.Minute}, []int64{4e9, 40e9}, false},
		{"samples too short", []time.Duration{0, 2 * time.Minute}, []int64{4e9, 4e9}, false},
		{"one sample", []time.Duration{5 * time.Minute}, []int64{4e9}, false},
		{"cpu unknown", []time.Duration{0, 5 * time.Minute}, []int64{0, 0}, false},
	}
	for _, c := range cases {
		var cc cardCPU
		var now time.Time
		for i := range c.at {
			now = t0.Add(c.at[i])
			cc.record(now, map[string]int64{"a": c.ns[i]})
		}
		if got := cc.quiet("a", now); got != c.want {
			t.Errorf("%s: quiet = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCardCPUForgetsAGoneCard(t *testing.T) {
	var cc cardCPU
	now := time.Now()
	cc.record(now, map[string]int64{"a": 1})
	cc.record(now.Add(time.Minute), map[string]int64{})
	if _, ok := cc.by["a"]; ok {
		t.Fatal("a card the host no longer lists keeps its samples")
	}
}
