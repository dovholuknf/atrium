// ── opt-in: how long a keystroke takes to come back ─────
//
// OFF UNLESS ASKED FOR, and when off every hook below is one boolean test.
// Switched on PER CARD from the terminal's details, under "debug" (see js/peek-debug.js), or in the console:
//
//     localStorage.setItem("atrium.debug.inputlag." + termTask.id, "1")
//
// The browser times only while the terminal shows a card that is switched on. The hub and the room log for the whole
// machine, so they are on while any card in this browser is.
//
// What it prints, all under `[atrium inputlag]`, is enough to tell the three causes
// apart without anybody describing the lag:
//
//   the WIRE      the echo came back late but the page was idle
//   the BOARD     a long task or a frame gap overlapped the keystroke
//   a STORM       the fetch cap was full or queued when the key was slow
//
// A keystroke is timed from xterm's `onData` to the frame after its echo is
// parsed. Only the FIRST unanswered keystroke is timed, the same rule the hub
// and room use, so the three logs describe the same wait. Keys typed while one
// is pending are counted, not timed. See docs/terminal/input-lag-logging.md.

// One key per card id, so switching one terminal on leaves the others alone.
const LAG_KEY = "atrium.debug.inputlag.";
// A keystroke slower than this is logged as a warning with the fetch counts,
// rather than as a debug line.
const LAG_SLOW_MS = 100;
// A main-thread block at least this long is logged. 50ms is the long-task
// definition, and it is the point typing starts to feel sticky.
const LAG_STALL_MS = 50;
// How often the rolling summary prints, and how many samples it keeps.
const LAG_SUMMARY_EVERY = 10000;
const LAG_WINDOW = 300;
// Past this with no output at all, a keystroke is dropped from timing.
const LAG_NO_ECHO_MS = 5000;

// True while the terminal on screen shows a card that is switched on. See `lagFollow`.
let lagOn = false;

function lagCardOn(id) {
  if (!id) return false;
  try { return localStorage.getItem(LAG_KEY + id) === "1"; } catch (e) { return false; }
}

// Any card in this browser switched on. What the hub and the room are told.
function lagAnyOn() {
  try {
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i);
      if (k && k.startsWith(LAG_KEY) && localStorage.getItem(k) === "1") return true;
    }
  } catch (e) {}
  return false;
}

let lagPending = null;
let lagSamples = [];
let lagFresh = 0;
// The route of the latest sample, for the summary line.
let lagRoutes = "";
let lagStalls = [];
let lagTimer = 0;
let lagObserver = null;
let lagRaf = 0;
// What the socket already held when the timed key arrived, read BEFORE the key
// is sent. Read after, it always counts the key's own frame.
let lagBacklog = 0;

// Wall time with milliseconds, so a line here lines up with the hub and room
// logs, which print the same shape.
function lagClock() {
  return new Date().toISOString().slice(11, 23);
}

// Which room the card is in and how that room reaches the hub, "claude-sg4 via ziti". The wire number is meaningless
// without it: the same keystroke is 1ms on a room dialled over loopback and 85ms over an overlay. Empty on a board
// that is one room, where there is no hop to name. `via` is what the room is on now, `transport` what it joined with.
function lagRoute(rooms, task) {
  const name = task && task.room;
  if (!name) return "";
  const r = (rooms || []).find(x => x && x.name === name);
  const how = r && (r.attached && r.via ? r.via : r.transport);
  return how ? `${name} via ${how}` : name;
}

// The wire part of a key line: `wire 87.0ms (claude-sg4 via ziti)`.
function lagWireText(s) {
  return `wire ${(s.echo - s.sent).toFixed(1)}ms${s.route ? ` (${s.route})` : ""}`;
}

function lagFetches() {
  return `fetches ${apiInflight}/${API_MAX_INFLIGHT} in flight, ${apiQueue.length} queued${lagQueuedPaths()}`;
}

// What the queue holds by path, card ids folded, so a stampede names its source: ` (/v1/tasks/*/diff x30)`.
function lagQueuedPaths() {
  const n = new Map();
  for (const t of apiQueue) {
    const k = String(t.path || "?").split("?")[0].replace(/^\/v1\/tasks\/[^/]+/, "/v1/tasks/*");
    n.set(k, (n.get(k) || 0) + 1);
  }
  const top = [...n].sort((a, b) => b[1] - a[1]).slice(0, 3).map(([k, c]) => `${k} x${c}`);
  return top.length ? ` (${top.join(", ")})` : "";
}

// Called by `onData` before the keystroke is sent. Returns the start time, or
// zero when nothing is being timed.
function lagKeyDown(report) {
  if (!lagOn || report) return 0;
  const now = performance.now();
  // A key that draws nothing, a modifier chord a TUI ignores, never gets an
  // echo. Without this the one pending sample would block timing for good.
  if (lagPending && !lagPending.echo && now - lagPending.t0 > LAG_NO_ECHO_MS) {
    console.debug(`[atrium inputlag] ${lagClock()} no output within ${LAG_NO_ECHO_MS}ms of a key, not timed`);
    lagPending = null;
  }
  if (lagPending) { lagPending.coalesced++; return 0; }
  lagBacklog = termSock ? termSock.bufferedAmount : 0;
  return now;
}

// Called after the frame has been handed to the socket.
function lagKeySent(t0, bytes) {
  if (!t0) return;
  lagPending = {
    t0, sent: performance.now(), bytes, coalesced: 0,
    task: termTask ? termTask.id : "",
    route: lagRoute(typeof hubRooms === "undefined" ? [] : hubRooms, termTask),
    buffered: lagBacklog,
    fetches: lagFetches(),
  };
}

// Called with the write callback `onmessage` was going to use. When a
// keystroke is waiting, the echo is stamped now and the callback is wrapped to
// stamp the parse and the paint. Otherwise it is returned untouched.
function lagOnOutput(done) {
  if (!lagOn || !lagPending || lagPending.echo) return done;
  // A kept terminal's output, handled in the background with its card in `termTask`, is not this key's echo.
  if (!termTask || termTask.id !== lagPending.task) return done;
  const s = lagPending;
  s.echo = performance.now();
  return function () {
    s.parsed = performance.now();
    if (done) done.apply(this, arguments);
    requestAnimationFrame(() => { s.paint = performance.now(); lagFinish(s); });
  };
}

function lagFinish(s) {
  if (lagPending === s) lagPending = null;
  const total = s.paint - s.t0;
  const stalled = lagStalls
    .filter(x => x.end > s.t0 && x.start < s.paint)
    .reduce((n, x) => n + Math.min(x.end, s.paint) - Math.max(x.start, s.t0), 0);
  lagSamples.push(total);
  if (lagSamples.length > LAG_WINDOW) lagSamples.shift();
  lagFresh++;
  lagRoutes = s.route;
  const f = n => n.toFixed(1);
  const line = `[atrium inputlag] ${lagClock()} key ${f(total)}ms` +
    ` (send ${f(s.sent - s.t0)}, ${lagWireText(s)}, parse ${f(s.parsed - s.echo)},` +
    ` paint ${f(s.paint - s.parsed)})` +
    (stalled ? ` | main thread blocked ${f(stalled)}ms of it` : "") +
    (s.coalesced ? ` | ${s.coalesced} more keys while waiting` : "") +
    (s.buffered ? ` | socket had ${s.buffered} bytes unsent before this key` : "");
  if (total >= LAG_SLOW_MS) {
    console.warn(line + ` | at send: ${s.fetches} | now: ${lagFetches()}`);
  } else {
    console.debug(line);
  }
}

// ── a paste, step by step ───────────────────────────────
//
// One line per paste when the log is on, so a report of "the paste was slow"
// says WHICH step was: the clipboard read, the upload, the send, the socket
// draining, the runner's first output, or the box itself. Each step is a
// `performance.now()` stamp and nothing more, and every hook is one boolean
// test when the log is off.
//
//   [atrium inputlag] 12:00:00.123 paste (paste event) 812ms, cleared by output:
//     event 0, clipboard 3.1, sent 4.0, shown 4.2, drained 9.5, output 11.0, cleared 812.4
let lagPaste = null;

function lagPasteStart(how) {
  if (!lagOn || lagPaste) return;
  lagPaste = { how, t0: performance.now(), marks: [] };
}

// A step's name stamps once, the first time only: the first output after the
// drain is the interesting one, not the fortieth.
function lagPasteMark(name) {
  if (!lagPaste || lagPaste.marks.some(m => m[0] === name)) return;
  lagPaste.marks.push([name, performance.now() - lagPaste.t0]);
}

function lagPasteDone(why) {
  const s = lagPaste;
  if (!s) return;
  lagPaste = null;
  const total = performance.now() - s.t0;
  const steps = s.marks.map(m => `${m[0]} ${m[1].toFixed(1)}`).join(", ");
  console.info(`[atrium inputlag] ${lagClock()} paste (${s.how}) ${total.toFixed(0)}ms, cleared by ${why}: ${steps}`);
}

function lagPercentile(sorted, p) {
  return sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * p))];
}

function lagSummary() {
  if (!lagFresh || !lagSamples.length) return;
  lagFresh = 0;
  const s = lagSamples.slice().sort((a, b) => a - b);
  console.info(`[atrium inputlag] ${lagClock()} last ${s.length} keys${lagRoutes ? ` (${lagRoutes})` : ""}:` +
    ` p50 ${lagPercentile(s, 0.5).toFixed(1)}ms,` +
    ` p95 ${lagPercentile(s, 0.95).toFixed(1)}ms,` +
    ` max ${s[s.length - 1].toFixed(1)}ms`);
}

function lagStall(start, dur, how) {
  lagStalls.push({ start, end: start + dur });
  const cutoff = performance.now() - 30000;
  while (lagStalls.length && lagStalls[0].end < cutoff) lagStalls.shift();
  console.warn(`[atrium inputlag] ${lagClock()} main thread blocked ${dur.toFixed(0)}ms (${how})` +
    ` | ${lagFetches()}`);
}

// A LONG TASK where the browser reports them, a frame gap where it does not.
// Both at once would log every block twice.
function lagWatchStalls() {
  try {
    if (PerformanceObserver.supportedEntryTypes.includes("longtask")) {
      lagObserver = new PerformanceObserver(list => {
        for (const e of list.getEntries()) {
          if (e.duration >= LAG_STALL_MS) lagStall(e.startTime, e.duration, "long task");
        }
      });
      lagObserver.observe({ type: "longtask", buffered: false });
      return;
    }
  } catch (e) {}
  let last = performance.now();
  const tick = now => {
    // A hidden tab gets no frames at all, which is not a stall.
    if (!document.hidden && now - last >= LAG_STALL_MS + 17) {
      lagStall(last, now - last, "frame gap");
    }
    last = now;
    lagRaf = requestAnimationFrame(tick);
  };
  lagRaf = requestAnimationFrame(tick);
}

function lagStart() {
  lagWatchStalls();
  lagTimer = setInterval(lagSummary, LAG_SUMMARY_EVERY);
  console.info(`[atrium inputlag] ${lagClock()} on for this terminal. keystrokes, stalls and a summary every ` +
    `${LAG_SUMMARY_EVERY / 1000}s print here. switch off in the terminal's details, under debug.`);
}

function lagStop() {
  if (lagObserver) { lagObserver.disconnect(); lagObserver = null; }
  if (lagRaf) { cancelAnimationFrame(lagRaf); lagRaf = 0; }
  clearInterval(lagTimer);
  lagTimer = 0;
  lagPending = null;
  lagPaste = null;
  lagSamples = [];
  lagRoutes = "";
  lagStalls = [];
}

// Starts or stops this browser's timing to match the card on screen. Called when the terminal moves to another card
// or closes, and when a switch changes here or in another window.
function lagFollow() {
  const on = lagCardOn(termTask && termTask.id);
  const box = document.getElementById("s-inputlag");
  if (box) box.checked = on;
  if (on === lagOn) return;
  lagOn = on;
  if (lagOn) lagStart(); else { lagStop(); console.info("[atrium inputlag] off for this terminal"); }
}

// Switches the card on screen only. `saveInputLag` is the checkbox, which also tells the hub and the room.
function toggleInputLag(on, id) {
  id = id || (termTask && termTask.id);
  if (!id) return;
  try {
    if (on) localStorage.setItem(LAG_KEY + id, "1");
    else localStorage.removeItem(LAG_KEY + id);
  } catch (e) {}
  lagFollow();
}

// Another window of this browser switched a card. The storage event reaches every other open window at once, so a
// popped-out terminal stops timing when its card's box is unticked anywhere.
addEventListener("storage", e => {
  if (e.key !== null && !e.key.startsWith(LAG_KEY)) return;
  lagFollow();
});

// ONE CHECKBOX, EVERY HOP. The browser switches here for the card on screen, and the hub and the room switch from
// the setting with no restart. Theirs is one switch for the whole machine, so it is on while any card in this browser
// is. In the ALL view the hub passes the write to every room. Scoped to a room, `writeRoom` sends it to that room and
// the hub reads it on the way past.
async function saveInputLag(on) {
  toggleInputLag(on);
  const any = lagAnyOn();
  try {
    const s = await api("/v1/settings", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ input_lag_log: any })
    });
    paintInputLagPinned(s);
  } catch (e) {
    toast("the hub and room did not take it", e.message + ". this terminal is still " +
      (lagOn ? "timing" : "not timing"));
  }
}

// When the drawer or the gear opens, the box shows this card's switch, and the machine's answer only paints the
// notes: a box on one card says nothing about another card, so the machine being on does not switch this one.
// An old room that has never heard of the setting sends nothing, and that is not an "off".
function syncInputLag(s) {
  lagFollow();
  if (!s || typeof s.input_lag_log !== "boolean") return;
  paintInputLagPinned(s);
}

// Says so under the checkbox when ATRIUM_DEBUG_INPUTLAG decides for the whole machine, because then the checkbox only
// reaches this browser.
function paintInputLagPinned(s) {
  const el = document.getElementById("s-inputlag-pinned");
  if (el) el.hidden = !(s && s.input_lag_pinned);
}

// The switch was once one for the whole browser. It is per card now, and the old key means nothing.
try { localStorage.removeItem("atrium.debug.inputlag"); } catch (e) {}
