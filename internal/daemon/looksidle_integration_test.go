//go:build integration

package daemon

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/base/testwait"
	"github.com/dovholuknf/atrium/internal/daemon/screen"
	"github.com/dovholuknf/atrium/internal/store"
)

// Frames laid out as Claude Code draws them (rules, prompt, footer), cut down to
// what the classifier reads. The idle one is written by hand from the real
// strings, since no captured tail was taken at a settled prompt. The two real
// captures are in testdata and are tested below.
const (
	frameRule    = "────────────────────────────────────────────────────────────────"
	workingFrame = "\x1b[H\x1b[2J· Ionizing… (12s · ↓ 1.2k tokens)\r\n\r\n" + frameRule + "\r\n❯ \r\n" + frameRule +
		"\r\n  ⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt · ← for agents\r\n"
	idleFrame = "\x1b[H\x1b[2J✻ Crunched for 1m 0s\r\n\r\n" + frameRule + "\r\n❯ \r\n" + frameRule +
		"\r\n  ⏵⏵ auto mode on (shift+tab to cycle) · ← for agents\r\n"
)

func TestClassifyFrame(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		frame string
		idle  bool
		why   string
	}{
		{"idle prompt", idleFrame, true, screen.FrameIdle},
		{"idle after an earlier working frame", workingFrame + idleFrame, true, screen.FrameIdle},
		{"working footer", workingFrame, false, screen.FrameHint},
		{"working after an idle one", idleFrame + workingFrame, false, screen.FrameHint},
		{"status line rows under the box", idleFrame + "  ~/repo (main) [22:54] | 5h 1% | wk 26% | ctx 64k\r\n  Checking for updates\r\n", true, screen.FrameIdle},
		{"five rows under the box", idleFrame + "a\r\nb\r\nc\r\nd\r\n", false, screen.FrameNoBox},
		{"hint in a status row", workingFrame + "  status\r\n", false, screen.FrameHint},
		{"no box", "building...\r\nstill going\r\nmore\r\nlines\r\n", false, screen.FrameNoBox},
		{"box half drawn", "x\r\n" + frameRule + "\r\n❯", false, screen.FrameNoBox},
		{"spinner with no footer hint", "· Ionizing… (5s)\r\n\r\n" + frameRule + "\r\n❯ \r\n" + frameRule + "\r\n  footer\r\n", false, screen.FrameSpinner},
	}
	for _, c := range cases {
		idle, why := screen.ClassifyFrame([]byte(c.frame), 80, 40)
		if idle != c.idle || why != c.why {
			t.Errorf("%s: got %v/%s, wanted %v/%s", c.name, idle, why, c.idle, c.why)
		}
	}
}

// Real captures from Claude Code, 64KB raw tails. Both are mid-turn: one is the
// turn ending under its Stop hooks, one is inside a tool. Neither may read idle.
func TestClassifyFrameOnRealCaptures(t *testing.T) {
	t.Parallel()
	for _, f := range []string{"frame-turn-ending.bin", "frame-mid-tool.bin"} {
		b, err := os.ReadFile("testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if idle, why := screen.ClassifyFrame(b, 120, 40); idle || why != screen.FrameHint {
			t.Errorf("%s: got %v/%s, wanted working via %s", f, idle, why, screen.FrameHint)
		}
	}
}

// A settled prompt, taken from a session idle for over an hour. Its custom status
// line puts several rows under the bottom rule, and it must still read idle.
func TestClassifyFrameOnARealSettledPromptWithAStatusLine(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("testdata/frame-settled-statusline.bin")
	if err != nil {
		t.Fatal(err)
	}
	// The session was 206 columns wide, unlike the other captures. Read at the
	// wrong width its rules wrap and it reads as no box, which fails safe.
	if idle, why := screen.ClassifyFrame(b, 206, 60); !idle {
		t.Errorf("wanted idle, got %s", why)
	}
}

// The same real capture with its working markers scrubbed is what an idle screen
// looks like, and must read idle. Guards the layout half of the signature against
// the real bytes, where the hand-written frame guards it only against itself.
func TestClassifyFrameOnARealCaptureMadeIdle(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("testdata/frame-mid-tool.bin")
	if err != nil {
		t.Fatal(err)
	}
	// What a settled turn would draw over it, cursor addressed like the real thing:
	// the tool line and spinner become a summary, and the footer loses its hint.
	b = append(bytes.Clone(b), "\x1b[16;1H\x1b[2K\x1b[19;1H\x1b[2K✻ Crunched for 10m 1s"+
		"\x1b[24;1H\x1b[2K  ⏵⏵ auto mode on (shift+tab to cycle) · ← for agents"...)
	if idle, why := screen.ClassifyFrame(b, 120, 40); !idle {
		t.Errorf("wanted idle, got %s", why)
	}
}

// runningCard is a claude card with a runner whose pty last spoke `quiet` ago and
// whose last frame is `frame`, mid-turn and thinking.
func runningCard(t *testing.T, d *Daemon, frame string, quiet time.Duration) (*store.Task, *runner) {
	t.Helper()
	task, _, err := d.st.Register(store.Observed{WireName: "idle-test", Worktree: "/tmp/atrium-test", Runner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	r := &runner{
		taskID:   task.ID,
		pty:      newFakePTY(),
		started:  time.Now().Add(-time.Hour),
		buf:      newRing(1<<16, 80),
		watchers: map[chan []byte]struct{}{},
		done:     make(chan struct{}),
	}
	_, _ = r.buf.Write([]byte(frame))
	r.lastOut.Store(time.Now().Add(-quiet).UnixNano())
	d.sup.add(r)
	d.act.set(task.ID, ActivityThinking, "")
	return task, r
}

func TestARunningCardWithASilentIdleScreenLooksIdle(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task, _ := runningCard(t, d, workingFrame+idleFrame, time.Minute)

	if err := d.watchLooksIdle(time.Now()); err != nil {
		t.Fatal(err)
	}
	a := d.act.get(task.ID)
	if a == nil || !a.LooksIdle || a.IdleSeconds < 59 {
		t.Fatalf("activity %+v, wanted looks idle after a minute of silence", a)
	}
	// A guess is never a status.
	if got, _ := d.st.Get(task.ID); got.Status != store.StatusRunning {
		t.Fatalf("status moved to %s", got.Status)
	}
	if d.looksIdleFired.Load() != 1 {
		t.Fatalf("fired %d times, wanted 1", d.looksIdleFired.Load())
	}
}

func TestLooksIdleNeedsSilenceAndAnIdleFrame(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task, r := runningCard(t, d, idleFrame, time.Second)
	_ = d.watchLooksIdle(time.Now())
	if a := d.act.get(task.ID); a.LooksIdle {
		t.Fatal("flagged after one second of silence")
	}

	// Silent but under a live spinner: a long Bash, not an idle prompt.
	r.lastOut.Store(time.Now().Add(-time.Minute).UnixNano())
	_, _ = r.buf.Write([]byte(workingFrame))
	_ = d.watchLooksIdle(time.Now())
	if a := d.act.get(task.ID); a.LooksIdle {
		t.Fatal("flagged a silent turn whose spinner is still up")
	}
}

func TestLooksIdleIsClaudeOnly(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	other, _, err := d.st.Register(store.Observed{WireName: "codex-test", Worktree: "/tmp/atrium-test2", Runner: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	r := &runner{taskID: other.ID, pty: newFakePTY(), started: time.Now().Add(-time.Hour),
		buf: newRing(1<<16, 80), watchers: map[chan []byte]struct{}{}, done: make(chan struct{})}
	_, _ = r.buf.Write([]byte(idleFrame))
	d.sup.add(r)
	d.act.set(other.ID, ActivityThinking, "")
	_ = d.watchLooksIdle(time.Now())
	if a := d.act.get(other.ID); a.LooksIdle {
		t.Fatal("flagged a codex card")
	}
}

func TestLooksIdleClearsOnOutputKeystrokeAndHook(t *testing.T) {
	t.Parallel()
	for _, cause := range []string{"output", "keystroke", "hook"} {
		d := testDaemon(t)
		task, r := runningCard(t, d, idleFrame, time.Minute)
		_ = d.watchLooksIdle(time.Now())
		if a := d.act.get(task.ID); !a.LooksIdle {
			t.Fatalf("%s: not flagged", cause)
		}
		switch cause {
		case "output":
			r.deliverOutput([]byte("x"))
		case "keystroke":
			r.noteOperatorTyped([]byte("a"))
		case "hook":
			d.onActivity(ActivityEvent{TaskID: task.ID, Event: "idle"})
		}
		testwait.Poll(2*time.Second, func() bool {
			a := d.act.get(task.ID)
			return a == nil || !a.LooksIdle
		})
		if a := d.act.get(task.ID); a != nil && a.LooksIdle {
			t.Fatalf("%s left the badge up", cause)
		}
	}
}

func TestAnInterruptedTurnEndsWithNoStopHook(t *testing.T) {
	t.Parallel()
	interrupted := "\x1b[H\x1b[2J  ⎿  Interrupted · What should Claude do instead?\r\n\r\n" + frameRule + "\r\n❯ \r\n" +
		frameRule + "\r\n  ⏵⏵ auto mode on (shift+tab to cycle) · ← for agents\r\n"
	// What Esc mid-Bash left on a real screen: a tool header and a status line both cut with "…" beside a "(".
	realEsc := "\x1b[H\x1b[2J● Bash(cd . && echo starting-a-long-wait && powershell\r\n" +
		"      -NoProfile -Command Start-Wait 90 && echo done-wi…)\r\n" +
		"  ⎿  Interrupted · What should Claude do instead?\r\n" + frameRule + "\r\n❯ \r\n" + frameRule +
		"\r\n  G:\\repo\\u-055 (claude/u-055-spinner-after-cancel) [Mon Nov 30, 11:34…\r\n" +
		"  ⏵⏵ auto mode on (shift+tab to cycle)\r\n"
	for _, frame := range []string{interrupted, realEsc} {
		d := testDaemon(t)
		task, _ := runningCard(t, d, frame, 5*time.Second)
		if err := d.st.SetStatus(task.ID, store.StatusRunning); err != nil {
			t.Fatal(err)
		}
		d.act.setBackground(task.ID, 2)

		if err := d.watchLooksIdle(time.Now()); err != nil {
			t.Fatal(err)
		}
		if got, _ := d.st.Get(task.ID); got.Status != store.StatusNeedsInput {
			t.Fatalf("status %s, wanted needs-input, frame %q", got.Status, frame)
		}
		if a := d.act.get(task.ID); a == nil || a.What != ActivityIdle {
			t.Fatalf("activity %+v, wanted idle", a)
		}
	}
}

// g-010: Esc on a permission dialog leaves the card needs-input with its activity still thinking, and a say waits on it.
func TestAnInterruptedTurnOnANeedsInputCardEnds(t *testing.T) {
	t.Parallel()
	frame := "\x1b[H\x1b[2J● Fetch(https://example.com)\r\n  ⎿  Interrupted · What should Claude do instead?\r\n\r\n" +
		frameRule + "\r\n❯ \r\n" + frameRule + "\r\n  ? for shortcuts\r\n"
	d := testDaemon(t)
	task, _ := runningCard(t, d, frame, 5*time.Second)
	if err := d.st.SetStatus(task.ID, store.StatusNeedsInput); err != nil {
		t.Fatal(err)
	}
	if err := d.watchLooksIdle(time.Now()); err != nil {
		t.Fatal(err)
	}
	if a := d.act.get(task.ID); a == nil || a.What != ActivityIdle {
		t.Fatalf("activity %+v, wanted idle", a)
	}
	if d.act.midTurn(task.ID) {
		t.Fatal("still mid-turn, so a say waits")
	}
}

// A turn that starts on a card whose status is already running moves no status, so only the activity says it began.
func TestATurnStartOnARunningCardReachesTheBoard(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task, _ := runningCard(t, d, idleFrame, 0)
	d.act.set(task.ID, ActivityIdle, "")

	ts := httptest.NewServer(d.ap.Handler())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rows := make(chan map[string]any, 16)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(nil, 1<<20)
		kind := ""
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event: ") {
				kind = strings.TrimPrefix(line, "event: ")
			}
			if strings.HasPrefix(line, "data: ") && kind == "task" {
				var row map[string]any
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &row) == nil {
					rows <- row
				}
			}
		}
	}()
	testwait.EventuallyHTTP(t, 5*time.Second, "the event stream to subscribe", func() bool {
		d.Publish(task.ID)
		select {
		case <-rows:
			return true
		default:
			return false
		}
	})
	time.Sleep(400 * time.Millisecond) // wait: a settle, the probe publishes still in flight
	for len(rows) > 0 {
		<-rows
	}

	d.onActivity(ActivityEvent{TaskID: task.ID, Event: "tool-start", Tool: "Bash"})

	deadline := time.After(10 * time.Second)
	for {
		select {
		case row := <-rows:
			if row["id"] == task.ID {
				return
			}
		case <-deadline:
			t.Fatal("no task event said the turn began")
		}
	}
}

// A busy card's hooks move no status, so its last activity read hours old while it worked.
func TestAToolEventMovesALiveCardsLastActivity(t *testing.T) {
	t.Parallel()
	d := testDaemon(t)
	task, _ := runningCard(t, d, idleFrame, 0)
	if err := d.st.BackdateActivity(task.ID, 3*time.Hour); err != nil {
		t.Fatal(err)
	}

	d.onActivity(ActivityEvent{TaskID: task.ID, Event: "tool-start", Tool: "Bash"})

	got, err := d.st.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if age := time.Since(got.LastActivityAt); age > time.Minute {
		t.Fatalf("last activity is %s old after a tool event", age)
	}
}
