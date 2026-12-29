//go:build integration

package daemon

import (
	"bytes"
	"encoding/json"
	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"github.com/dovholuknf/atrium/internal/daemon/roomconf"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/rules"
	"github.com/dovholuknf/atrium/internal/store"
)

// cycleCard is a card atrium supervises, a person's own (no launcher), with a
// transcript at the given size.
func cycleCard(t *testing.T, d *Daemon, tokens int64) (*store.Task, *fakePTY, func(int64)) {
	t.Helper()
	task, f, _ := ncCard(t, d)
	reply := withTranscript(t, d, task)
	reply(tokens)
	task, err := d.st.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return task, f, reply
}

// midTurn puts the card inside a turn, with a screen that shows one.
func midTurn(d *Daemon, id string) {
	_ = d.st.SetStatus(id, store.StatusRunning)
	d.act.set(id, ActivityThinking, "")
	if run := d.sup.get(id); run != nil {
		_, _ = run.buf.Write([]byte(workingFrame))
		run.lastOut.Store(time.Now().UnixNano())
	}
}

func prompts(f *fakePTY) int { return strings.Count(f.written(), limitPrompt) }

// statuslines is a burst of statusline updates, each one re-checking the card.
func statuslines(d *Daemon, id string, n int) {
	for i := 0; i < n; i++ {
		d.cycleOnStatusline(id)
		time.Sleep(5 * time.Millisecond) // wait: spaces the burst like real statusline updates, which have no event
	}
}

func step(d *Daemon, id string) string {
	v, _ := d.NewContextFor(id).(map[string]any)
	if v == nil {
		return ""
	}
	s, _ := v["step"].(string)
	return s
}

// Plan 5 and 7, f-new-context-nudge-repeats: past the limit mid-turn, the prompt is
// typed at once and not again, across statusline bursts, the turn it ends and the
// turn it starts when read. Never cleared without the ack.
func TestTheLimitMidTurnTypesThePromptOncePerCycle(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d := testDaemon(t)
	fastNewContext(t, d)
	d.hk.NcTiming.PromptLost = time.Hour
	task, f, _ := cycleCard(t, d, 250_000)
	id := task.ID
	midTurn(d, id)

	statuslines(d, id, 1)
	until(t, "the limit prompt mid-turn", func() bool { return prompts(f) == 1 && strings.HasSuffix(f.written(), "\r") })
	if v, _ := d.NewContextFor(id).(map[string]any); v == nil || v["auto"] != true || v["step"] != cycle.NewContextLimit {
		t.Fatalf("no automatic cycle on the limit step: %v", d.NewContextFor(id))
	}

	for turn := 1; turn <= cycle.MaxLimitAsks; turn++ {
		statuslines(d, id, 20)
		if got := prompts(f); got != 1 {
			t.Fatalf("turn %d: %d prompts mid-turn, want 1", turn, got)
		}
		ncTurnEnds(d, id)
		statuslines(d, id, 20)
		if got := prompts(f); got != 1 {
			t.Fatalf("turn %d: %d prompts between turns, want 1", turn, got)
		}
		midTurn(d, id)
	}
	if strings.Contains(f.written(), "/clear") {
		t.Fatalf("cleared with no ack: %q", f.written())
	}
	if step(d, id) != cycle.NewContextLimit {
		t.Fatalf("the cycle left the limit step with no ack: %v", d.NewContextFor(id))
	}
	if v, _ := d.NewContextFor(id).(map[string]any); v["prompted"] != 1 {
		t.Fatalf("the chip counts %v prompts, want 1", v["prompted"])
	}
}

// Plan 7: no ack, no clear, for longer than any other step would wait.
func TestNoAckNeverClears(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d := testDaemon(t)
	fastNewContext(t, d)
	task, f, _ := cycleCard(t, d, 300_000)
	id := task.ID
	statuslines(d, id, 1)
	until(t, "the limit prompt", func() bool { return prompts(f) == 1 })
	if err := os.WriteFile(cycleFile(d, id), handoffBody, 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(d.hk.NcTiming.CaptureEnd + d.hk.NcTiming.ClearWait)
	for time.Now().Before(deadline) {
		midTurn(d, id)
		statuslines(d, id, 3)
		ncTurnEnds(d, id)
		statuslines(d, id, 3)
	}
	if strings.Contains(f.written(), "/clear") {
		t.Fatalf("cleared with a handoff on disk and no ack: %q", f.written())
	}
	if step(d, id) != cycle.NewContextLimit {
		t.Fatalf("the cycle gave up or moved on with no ack: %v", d.NewContextFor(id))
	}
}

// The ack, then /clear, then the wake, and the handoff kept on the card.
func TestAckThenClearThenWake(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d := testDaemon(t)
	fastNewContext(t, d)
	task, f, _ := cycleCard(t, d, 220_000)
	id := task.ID
	midTurn(d, id)
	statuslines(d, id, 1)
	until(t, "the limit prompt", func() bool { return prompts(f) == 1 })
	path := cycleFile(d, id)

	// The agent writes its handoff and runs `atrium ready`, inside its turn.
	text := "## doing\nthe context cycle\n## left\nthe board\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.Ready(task)
	if err != nil {
		t.Fatal(err)
	}
	if out["message"] != roomconf.ReadyLine || out["path"] != path || out["stored"] != true {
		t.Fatalf("ready answered %v", out)
	}
	time.Sleep(80 * time.Millisecond) // wait: a negative check, /clear must not be typed inside the turn
	if strings.Contains(f.written(), "/clear") {
		t.Fatalf("/clear was typed into the turn that ran atrium ready: %q", f.written())
	}
	ncTurnEnds(d, id)
	until(t, "/clear", func() bool { return strings.Contains(f.written(), "/clear") })
	d.Wake.SawSession(id, time.Now())
	until(t, "the wake", func() bool { return strings.Contains(f.written(), "read "+path+" and continue.") })
	until(t, "the chip to go", func() bool { return d.NewContextFor(id) == nil })
	got := f.written()
	if !(strings.Index(got, limitPrompt) < strings.Index(got, "/clear") &&
		strings.Index(got, "/clear") < strings.Index(got, "read "+path)) {
		t.Fatalf("out of order: %q", got)
	}

	// The copy on the card.
	evs, err := d.st.Events(id, 50)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	for _, e := range evs {
		var p map[string]any
		if e.Kind == store.EventNotified && json.Unmarshal(e.Payload, &p) == nil && p["handoff"] != nil {
			stored = p
		}
	}
	if stored == nil || stored["handoff"] != text || stored["path"] != path || stored["by"] != cycleBy {
		t.Fatalf("the handoff is not on the card: %v", stored)
	}
}

// Plan 9 and 10: the details switch keeps a card out, and its own limit moves the line.
func TestTheCardSwitchAndOverride(t *testing.T) {
	d := testDaemon(t)
	fastNewContext(t, d)
	task, f, _ := cycleCard(t, d, 250_000)
	id := task.ID

	if err := d.st.SetOverrides(id, map[string]string{api.OverrideContextCycle: "off"}); err != nil {
		t.Fatal(err)
	}
	statuslines(d, id, 3)
	watch(t, d)
	time.Sleep(50 * time.Millisecond) // wait: a negative check, the card must not be cycled
	if d.NewContextFor(id) != nil || prompts(f) != 0 {
		t.Fatalf("a card switched off was cycled: %v %q", d.NewContextFor(id), f.written())
	}
	if cs, _ := d.contextSizeFor(id).(*ContextSize); cs == nil || cs.Cycle || !cs.Warn {
		t.Fatalf("a switched-off card reads %+v, want warned and not cycling", cs)
	}

	// Its own limit, above the size: on, and still under.
	if err := d.st.SetOverrides(id, map[string]string{api.OverrideContextCycle: "", api.OverrideContextLimitK: "300"}); err != nil {
		t.Fatal(err)
	}
	statuslines(d, id, 3)
	time.Sleep(50 * time.Millisecond) // wait: a negative check, the card must not be cycled
	if d.NewContextFor(id) != nil {
		t.Fatalf("a card under its own limit was cycled: %v", d.NewContextFor(id))
	}
	if cs, _ := d.contextSizeFor(id).(*ContextSize); cs == nil || !cs.Cycle || cs.Warn || cs.Source != "card" {
		t.Fatalf("the card reads %+v, want cycling, under its own 300k", cs)
	}

	// Below the size: cycled.
	if err := d.st.SetOverrides(id, map[string]string{api.OverrideContextLimitK: "240"}); err != nil {
		t.Fatal(err)
	}
	statuslines(d, id, 1)
	until(t, "the limit prompt", func() bool { return prompts(f) == 1 })
	if v, _ := d.NewContextFor(id).(map[string]any); v["limit"] != int64(240_000) {
		t.Fatalf("the cycle started on %v, want the card's 240k", v["limit"])
	}
}

// The hub's per-harness limit is the one held to, when the card has none.
func TestTheHubLimitStartsTheCycle(t *testing.T) {
	d := testDaemon(t)
	fastNewContext(t, d)
	task, f, _ := cycleCard(t, d, 150_000)
	statuslines(d, task.ID, 2)
	if d.NewContextFor(task.ID) != nil {
		t.Fatal("cycled under the default 200k")
	}
	if err := d.st.SetSetting(rules.SettingContextLimits, `{"claude":120}`); err != nil {
		t.Fatal(err)
	}
	watch(t, d)
	until(t, "the limit prompt", func() bool { return prompts(f) == 1 })
}

// r-052: a card told to run `atrium ready` that then falls under its limit still gets its ready taken, and clears.
func TestReadyAfterTheLimitPromptLandsWhenTheCardFellUnder(t *testing.T) {
	d := testDaemon(t)
	fastNewContext(t, d)
	task, f, reply := cycleCard(t, d, 250_000)
	id := task.ID
	statuslines(d, id, 1)
	until(t, "the limit prompt noted", func() bool { c := d.Nctx.Get(id); return c != nil && c.Prompted > 0 })
	reply(90_000)
	statuslines(d, id, 2)
	time.Sleep(100 * time.Millisecond) // wait: a negative check, the cycle must stay through the poll that saw the card under
	if err := os.WriteFile(cycleFile(d, id), handoffBody, 0o644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/ready", strings.NewReader(`{"agent":"x","task_id":"`+id+`"}`))
	rec := httptest.NewRecorder()
	d.HandleReady(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ready answered %d %s", rec.Code, rec.Body)
	}
	until(t, "the clear", func() bool { return strings.Contains(f.written(), "/clear") })
}

// `atrium ready` is refused with no cycle waiting, and with no handoff written, and
// the cycle keeps waiting.
func TestReadyIsRefusedWithNoCycleOrNoHandoff(t *testing.T) {
	d := testDaemon(t)
	fastNewContext(t, d)
	task, f, _ := cycleCard(t, d, 100_000)
	id := task.ID

	post := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/ready", strings.NewReader(`{"agent":"x","task_id":"`+id+`"}`))
		rec := httptest.NewRecorder()
		d.HandleReady(rec, req)
		return rec
	}
	if rec := post(); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "no context cycle") {
		t.Fatalf("ready with no cycle answered %d %s", rec.Code, rec.Body)
	}
	if err := d.StartNewContext(id); err != nil {
		t.Fatal(err)
	}
	until(t, "the limit prompt", func() bool { return prompts(f) == 1 })
	rec := post()
	// Decoded, since a Windows path's backslashes are escaped in the JSON.
	var refusal struct{ Error string }
	_ = json.Unmarshal(rec.Body.Bytes(), &refusal)
	if rec.Code != http.StatusConflict || !strings.Contains(refusal.Error, cycleFile(d, id)) {
		t.Fatalf("ready with no file answered %d %s", rec.Code, rec.Body)
	}
	if err := os.WriteFile(cycleFile(d, id), []byte("  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := post(); rec.Code != http.StatusConflict {
		t.Fatalf("ready with an empty file answered %d %s", rec.Code, rec.Body)
	}
	time.Sleep(50 * time.Millisecond) // wait: a negative check, a refused ack must not move the cycle
	if step(d, id) != cycle.NewContextLimit || strings.Contains(f.written(), "/clear") {
		t.Fatalf("a refused ack moved the cycle: %v", d.NewContextFor(id))
	}
	if err := os.WriteFile(cycleFile(d, id), handoffBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := post(); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), roomconf.ReadyLine) {
		t.Fatalf("ready answered %d %s", rec.Code, rec.Body)
	}
	if rec := post(); rec.Code != http.StatusConflict {
		t.Fatalf("a second ready answered %d", rec.Code)
	}
}

// A card atrium does not supervise is never cycled.
func TestOnlySupervisedCardsCycle(t *testing.T) {
	d := testDaemon(t)
	fastNewContext(t, d)
	bare := cardFor(t, d, "not-ours")
	if d.cycleSubject(bare) {
		t.Fatal("a card with no terminal here is a subject")
	}
	task, _, _ := cycleCard(t, d, 250_000)
	if !d.cycleSubject(task) {
		t.Fatal("a person's own supervised card is not a subject")
	}
	// Old tags are ignored: neither keeps a card out nor puts one in.
	tagged := *task
	tagged.Tags = []string{"atrium:no-auto-new-context", "atrium:subagent"}
	if !d.cycleSubject(&tagged) {
		t.Fatal("an old context tag kept a card out")
	}
}

// b-done-card-never-cycles: a done card keeps its status while the human works on in its live session.
func TestADoneCardWithALiveSessionCycles(t *testing.T) {
	d := testDaemon(t)
	fastNewContext(t, d)
	d.hk.NcTiming.PromptLost = time.Hour
	task, f, _ := cycleCard(t, d, 250_000)
	if err := d.st.SetStatus(task.ID, store.StatusDone); err != nil {
		t.Fatal(err)
	}
	task, _ = d.st.Get(task.ID)
	if !d.cycleSubject(task) {
		t.Fatal("a done card with a live runner is not a subject")
	}
	watch(t, d)
	until(t, "the limit prompt on a done card", func() bool { return prompts(f) == 1 })
}

// The limit prompt names atrium's limit with both numbers, the binary and the path, in the operator's words.
func TestTheLimitPromptWording(t *testing.T) {
	t.Parallel()
	got := cycle.NewContextLimitPrompt("/data/handoffs/c1.md", "/usr/local/bin/atrium", false, 157_400, 150_000)
	want := "This card is over its configured atrium context limit (157k of 150k). Pause your work now. Write a " +
		"handoff to /data/handoffs/c1.md that says what is complete, what is in flight, and what's still to be done. " +
		"It also copies in full every question the human has not answered yet, and every table, list or answer " +
		"each question points at, never a pointer back to this context. Then run /usr/local/bin/atrium ready. " +
		"Atrium clears your context when this turn ends and starts a new one from your handoff."
	if got != want {
		t.Fatalf("got %q", got)
	}
	if strings.Contains(got, "atrium_ready") {
		t.Fatalf("a runner with a shell was offered the tool: %q", got)
	}
	got = cycle.NewContextLimitPrompt("/tmp/c1.md", "/usr/local/bin/atrium", true, 157_400, 150_000)
	if strings.Contains(got, "/tmp/c1.md") || strings.Contains(got, " ready.") || !strings.Contains(got, "atrium_ready") ||
		!strings.Contains(got, "(157k of 150k)") {
		t.Fatalf("a runner with no shell was told %q", got)
	}
	// A cycle started by hand has no limit to name.
	if got := cycle.NewContextLimitPrompt("/tmp/c1.md", "atrium", false, 0, 0); !strings.HasPrefix(got,
		"Atrium is starting a new context on this card. Pause your work now.") {
		t.Fatalf("a manual cycle was told %q", got)
	}
}

// r-context-always-cycles: a resumed card has no resume id on the card or none on disk yet, so its reading
// falls to the newest transcript in its directory, and it cycles at the limit.
func TestAResumedCardGetsAReadingAndCycles(t *testing.T) {
	d := testDaemon(t)
	fastNewContext(t, d)
	d.hk.NcTiming.PromptLost = time.Hour
	task, f, _ := ncCard(t, d)
	reply := withTranscript(t, d, task)
	reply(250_000)
	// The transcript is the newest in the directory, and the card's own ids point at nothing.
	path := d.ctx.transcript(task.Worktree, "sess-"+task.WireName)
	d.ctx.transcript = func(cwd, id string) string {
		if id == "newest" {
			return path
		}
		return ""
	}
	d.ctx.latest = func(string) string { return "newest" }
	task, _ = d.st.Get(task.ID)
	if tokens, _ := d.ctx.read(task); tokens != 250_000 {
		t.Fatalf("a resumed card reads %d, want 250000", tokens)
	}
	watch(t, d)
	until(t, "the limit prompt on a resumed card", func() bool { return prompts(f) == 1 })
}

// A fixture's card is cycled like any other.
func TestAFixtureCardCycles(t *testing.T) {
	d := testDaemon(t)
	fastNewContext(t, d)
	d.hk.NcTiming.PromptLost = time.Hour
	task, f, _ := cycleCard(t, d, 250_000)
	fx, err := d.st.SaveFixture(&store.Fixture{Harness: "claude", Cwd: task.Worktree, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.st.NoteFixtureTask(fx.ID, task.ID); err != nil {
		t.Fatal(err)
	}
	if !d.fixtureCards()[task.ID] || !d.cycleSubject(task) {
		t.Fatal("a fixture's card is not a cycle subject")
	}
	watch(t, d)
	until(t, "the limit prompt on a fixture card", func() bool { return prompts(f) == 1 })
}

func TestTheCycleWaitsForTheHumansLineAndQuiet(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d := testDaemon(t)
	fastNewContext(t, d)
	task, f, _ := cycleCard(t, d, 250_000)
	id := task.ID
	run := d.sup.get(id)
	run.noteOperatorTyped([]byte("i thought rooms w"))

	statuslines(d, id, 10)
	if d.NewContextFor(id) != nil || prompts(f) != 0 {
		t.Fatalf("the cycle started over a part-written line: %v", d.NewContextFor(id))
	}

	run.noteOperatorTyped(bytes.Repeat([]byte{0x7f}, 17))
	statuslines(d, id, 3)
	if d.NewContextFor(id) != nil {
		t.Fatalf("the cycle started a moment after the last key: %v", d.NewContextFor(id))
	}

	until(t, "the cycle once the line is empty and quiet", func() bool {
		d.cycleOnStatusline(id)
		return d.NewContextFor(id) != nil
	})
}
