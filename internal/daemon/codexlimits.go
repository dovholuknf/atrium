package daemon

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"
)

// codexTail is how much of the end of a rollout is searched for the last rate limit reading.
const codexTail int64 = 256 << 10

// codexRateLimits reads the account's 5 hour and weekly limits from the end of a codex card's rollout and posts them
// as telemetry, so a codex card shows usage without the experimental statusline. Codex writes a `token_count` event
// with `rate_limits` (primary is the 5 hour window, secondary the weekly) after each model call. Best effort: a
// missing rollout or an unreadable tail posts nothing.
func (d *Daemon) codexRateLimits(taskID string) {
	t, err := d.st.Get(taskID)
	if err != nil || strings.TrimSpace(t.ResumeID) == "" || !codexSessionID.MatchString(strings.TrimSpace(t.ResumeID)) {
		return
	}
	h, err := d.st.Harness(t.Runner)
	if err != nil || !isCodex(h) {
		return
	}
	path := codexRollout(overEnv(h.Env, t.LaunchEnv)["CODEX_HOME"], strings.TrimSpace(t.ResumeID))
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	in, ok := codexLimitsFrom(f)
	if !ok {
		return
	}
	in.TaskID = taskID
	d.onTelemetry(in)
}

// codexLimitsFrom is the last rate limit reading in the end of a rollout, as a telemetry post.
func codexLimitsFrom(f io.ReadSeeker) (TelemetryEvent, bool) {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return TelemetryEvent{}, false
	}
	start := max(size-codexTail, 0)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return TelemetryEvent{}, false
	}
	buf, err := io.ReadAll(f)
	if err != nil {
		return TelemetryEvent{}, false
	}
	lines := bytes.Split(buf, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if start > 0 && i == 0 {
			break // a line cut by the tail
		}
		if !bytes.Contains(lines[i], []byte(`"rate_limits"`)) {
			continue
		}
		var ev struct {
			Payload struct {
				Type       string `json:"type"`
				RateLimits *struct {
					Primary   *codexLimitWindow `json:"primary"`
					Secondary *codexLimitWindow `json:"secondary"`
				} `json:"rate_limits"`
			} `json:"payload"`
		}
		if json.Unmarshal(lines[i], &ev) != nil || ev.Payload.Type != "token_count" || ev.Payload.RateLimits == nil {
			continue
		}
		five, week := codexClassify(ev.Payload.RateLimits.Primary, ev.Payload.RateLimits.Secondary)
		out := TelemetryEvent{FiveHour: five.event(), Weekly: week.event()}
		if out.FiveHour != nil || out.Weekly != nil {
			return out, true
		}
	}
	return TelemetryEvent{}, false
}

// codexClassify names the 5 hour and weekly windows. A window says how long it is (about 300 minutes, about 10080),
// which beats the slot it sits in. A window that does not say falls back to its slot: primary is the 5 hour one and
// secondary the weekly one, unless the other window already took that name.
func codexClassify(primary, secondary *codexLimitWindow) (five, week *codexLimitWindow) {
	var rest []*codexLimitWindow
	for _, w := range []*codexLimitWindow{primary, secondary} {
		switch m := 0.0; {
		case w == nil:
		default:
			m = w.WindowMinutes
			switch {
			case m >= 240 && m <= 360 && five == nil:
				five = w
			case m >= 9000 && m <= 11000 && week == nil:
				week = w
			case m == 0:
				rest = append(rest, w)
			}
		}
	}
	for _, w := range rest {
		switch {
		case w == primary && five == nil:
			five = w
		case w == secondary && week == nil:
			week = w
		}
	}
	return five, week
}

type codexLimitWindow struct {
	UsedPercent   float64  `json:"used_percent"`
	WindowMinutes float64  `json:"window_minutes"`
	ResetsAt      *float64 `json:"resets_at"`
}

func (w *codexLimitWindow) event() *LimitEvent {
	if w == nil {
		return nil
	}
	e := &LimitEvent{Pct: int(w.UsedPercent)}
	if w.ResetsAt != nil {
		e.ResetsAt = time.Unix(int64(*w.ResetsAt), 0).UTC().Format(time.RFC3339)
	}
	return e
}
