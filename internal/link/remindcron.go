package link

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A 5-field cron expression (minute hour day-of-month month day-of-week), read the way Claude Code's cron tool reads
// one: `*`, a number, `a-b`, `a,b`, and a `/step` on any of them. Day-of-week is 0-7 with 0 and 7 both Sunday. When both
// day fields are restricted a day matching either counts, as in classic cron.
type remindCron struct {
	min, hour, dom, mon, dow uint64
	domAny, dowAny           bool
}

func parseCronField(s string, lo, hi int) (uint64, bool, error) {
	var bits uint64
	for _, part := range strings.Split(s, ",") {
		rng, step := part, 1
		if a, b, ok := strings.Cut(part, "/"); ok {
			n, err := strconv.Atoi(b)
			if err != nil || n < 1 {
				return 0, false, fmt.Errorf("bad step in %q", s)
			}
			rng, step = a, n
		}
		from, to := lo, hi
		switch {
		case rng == "*":
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			f, err1 := strconv.Atoi(a)
			t, err2 := strconv.Atoi(b)
			if err1 != nil || err2 != nil {
				return 0, false, fmt.Errorf("bad range in %q", s)
			}
			from, to = f, t
		default:
			n, err := strconv.Atoi(rng)
			if err != nil {
				return 0, false, fmt.Errorf("bad value in %q", s)
			}
			from, to = n, n
			if step > 1 {
				to = hi
			}
		}
		if from < lo || to > hi || from > to {
			return 0, false, fmt.Errorf("%q is outside %d-%d", s, lo, hi)
		}
		for v := from; v <= to; v += step {
			bits |= 1 << uint(v)
		}
	}
	return bits, s == "*" || strings.HasPrefix(s, "*/"), nil
}

func parseRemindCron(s string) (remindCron, error) {
	f := strings.Fields(s)
	if len(f) != 5 {
		return remindCron{}, fmt.Errorf("cron is 5 fields (minute hour day-of-month month day-of-week), not %q", s)
	}
	var c remindCron
	var err error
	if c.min, _, err = parseCronField(f[0], 0, 59); err != nil {
		return c, fmt.Errorf("cron minute: %w", err)
	}
	if c.hour, _, err = parseCronField(f[1], 0, 23); err != nil {
		return c, fmt.Errorf("cron hour: %w", err)
	}
	if c.dom, c.domAny, err = parseCronField(f[2], 1, 31); err != nil {
		return c, fmt.Errorf("cron day-of-month: %w", err)
	}
	if c.mon, _, err = parseCronField(f[3], 1, 12); err != nil {
		return c, fmt.Errorf("cron month: %w", err)
	}
	if c.dow, c.dowAny, err = parseCronField(f[4], 0, 7); err != nil {
		return c, fmt.Errorf("cron day-of-week: %w", err)
	}
	if c.dow&(1<<7) != 0 {
		c.dow |= 1
	}
	return c, nil
}

func (c remindCron) day(t time.Time) bool {
	if c.mon&(1<<uint(t.Month())) == 0 {
		return false
	}
	d, w := c.dom&(1<<uint(t.Day())) != 0, c.dow&(1<<uint(t.Weekday())) != 0
	switch {
	case c.domAny:
		return w || c.dowAny
	case c.dowAny:
		return d
	}
	return d || w
}

// next is the first matching minute strictly after t, in loc, or the zero time when none falls within five years.
func (c remindCron) next(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc).Truncate(time.Minute).Add(time.Minute)
	for end := t.AddDate(5, 0, 0); t.Before(end); {
		switch {
		case !c.day(t):
			y, m, d := t.Date()
			t = time.Date(y, m, d+1, 0, 0, 0, 0, loc)
		case c.hour&(1<<uint(t.Hour())) == 0:
			t = t.Truncate(time.Hour).Add(time.Hour)
		case c.min&(1<<uint(t.Minute())) == 0:
			t = t.Add(time.Minute)
		default:
			return t.UTC()
		}
	}
	return time.Time{}
}
