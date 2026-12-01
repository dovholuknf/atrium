// THE STALL RECORDER, behind the `stalls` switch in experimental features. Off, nothing below is installed.
//
// On, it keeps the last STALL_RING items that arrived (event stream messages, websocket frames, fetch answers), a
// Long Animation Frames observer, and a 1 Hz heartbeat. A heartbeat that comes STALL_LATE_MS late is a frozen main
// thread that came back: it is sent to POST /v1/board/stall with the longest script of the frame that covered it, and
// the room logs one `[stall]` line. The ring and the beat are written to localStorage each second, so a tab that never
// came back is reported by the next board to open with the switch on, as kind=lost.
// New connections are watched, so switching it on takes a reload to see the event stream.
const STALL_KEY = "atrium.stalls.";
const STALL_RING = 200;
const STALL_LATE_MS = 2000;
const STALL_FRAME_MS = 1000;
const STALL_LOST_MS = 10000;
const STALL_KEEP_MS = 86400000;

let stallsOn = false, stallsWired = false, stallsTimer = 0, stallsObs = null;
let stallsLast = 0, stallsDirty = true, stallsPending = null, stallsSaved = "[]";
const stallsId = Math.random().toString(36).slice(2, 10);
const stallsRing = [];
let stallsAt = 0;
const stallsFrames = [];
const stallsFetch = window.fetch.bind(window);

function stallsNote(kind, text) {
  if (!stallsOn) return;
  const item = [Date.now(), kind, String(text).slice(0, 100)];
  if (stallsRing.length < STALL_RING) stallsRing.push(item); else stallsRing[stallsAt] = item;
  stallsAt = (stallsAt + 1) % STALL_RING;
  stallsDirty = true;
}

function stallsOrdered() {
  return stallsRing.length < STALL_RING ? stallsRing.slice() : stallsRing.slice(stallsAt).concat(stallsRing.slice(0, stallsAt));
}

function stallsRecent(endWall, ring) {
  return (ring || stallsOrdered()).map(i => [endWall - i[0], i[1], i[2]]);
}

function stallsSize(d) {
  if (d == null) return 0;
  return typeof d === "string" ? d.length : (d.byteLength || d.size || 0);
}

function stallsWatch(target, type, label) {
  const seen = target.__stallsTypes || (target.__stallsTypes = new Set());
  if (seen.has(type)) return;
  seen.add(type);
  EventTarget.prototype.addEventListener.call(target, type, e => {
    if (!stallsOn) return;
    const d = e.data;
    stallsNote(label, type + " " + stallsSize(d) + (label === "sse" && typeof d === "string" ? " " + d.slice(0, 60) : ""));
  });
}

function stallsPath(u) {
  try { const x = new URL(u, location.href); return x.pathname + x.search; } catch (e) { return String(u); }
}

// Patched once, the first time the switch is on in this page, and left in place: each hook is one boolean test after.
function stallsWire() {
  if (stallsWired) return;
  stallsWired = true;
  const ES = window.EventSource, WS = window.WebSocket;
  if (ES) {
    const add = ES.prototype.addEventListener;
    window.EventSource = class extends ES {
      constructor(u, o) { super(u, o); stallsWatch(this, "message", "sse"); }
    };
    ES.prototype.addEventListener = function (type, fn, o) {
      if (stallsOn && type !== "open" && type !== "error") stallsWatch(this, type, "sse");
      return add.call(this, type, fn, o);
    };
  }
  if (WS) {
    window.WebSocket = class extends WS {
      constructor(u, p) {
        super(u, p);
        const path = stallsPath(u).split("?")[0];
        EventTarget.prototype.addEventListener.call(this, "message", e => { if (stallsOn) stallsNote("ws", path + " " + stallsSize(e.data)); });
      }
    };
  }
  const inner = window.fetch;
  window.fetch = function (input, init) {
    if (!stallsOn) return inner.call(this, input, init);
    const t0 = performance.now();
    const how = String((init && init.method) || (input && input.method) || "GET").toUpperCase();
    const where = stallsPath(typeof input === "string" || input instanceof URL ? input : input && input.url);
    return inner.call(this, input, init).then(r => {
      const len = r.headers && r.headers.get("content-length");
      stallsNote("fetch", how + " " + where + " " + r.status + " " + Math.round(performance.now() - t0) + "ms" + (len ? " " + len + "B" : ""));
      return r;
    });
  };
}

function stallsSave(vis) {
  try {
    const beat = Date.now();
    if (stallsDirty) { stallsSaved = JSON.stringify(stallsOrdered()); stallsDirty = false; }
    localStorage.setItem(STALL_KEY + stallsId, '{"beat":' + beat + ',"vis":' + !!vis + ',"frames":' + JSON.stringify(stallsFrames.slice(-3)) + ',"recent":' + stallsSaved + "}");
  } catch (e) {}
}

// The script as file:line, counted from the script's own text, which is in the cache because the page ran it.
async function stallsWhere(s) {
  const at = { src: s.sourceURL || "", fn: s.sourceFunctionName || "", invoker: s.invoker || "", script_ms: Math.round(s.duration || 0) };
  const pos = s.sourceCharPosition;
  if (!at.src || !(pos >= 0)) return at;
  try {
    if (new URL(at.src, location.href).origin !== location.origin) return at;
    const text = await (await stallsFetch(at.src, { cache: "force-cache" })).text();
    const before = text.slice(0, pos);
    at.line = before.split("\n").length;
    at.col = pos - before.lastIndexOf("\n");
  } catch (e) {}
  return at;
}

function stallsFrameScript(f) {
  return (f.scripts || []).reduce((a, s) => (!a || s.duration > a.duration ? s : a), null);
}

async function stallsSend(body) {
  try {
    await stallsFetch("/v1/board/stall", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  } catch (e) {}
}

async function stallsReport(p) {
  const frame = stallsFrames.filter(f => f.start < p.end && f.start + f.duration > p.start).sort((a, b) => b.duration - a.duration)[0];
  const body = { kind: "frozen", gap_ms: Math.round(p.end - p.start), frame_ms: frame ? Math.round(frame.duration) : 0, recent: p.recent };
  if (frame && frame.script) Object.assign(body, await stallsWhere(frame.script));
  stallsSend(body);
}

// A tab that stopped beating while it was on screen, and did not say it was leaving.
async function stallsLost() {
  const now = Date.now();
  let keys = [];
  try { for (let i = 0; i < localStorage.length; i++) { const k = localStorage.key(i); if (k && k.startsWith(STALL_KEY)) keys.push(k); } } catch (e) { return; }
  for (const k of keys) {
    if (k === STALL_KEY + stallsId) continue;
    let rec = null;
    try { rec = JSON.parse(localStorage.getItem(k)); } catch (e) {}
    const age = rec && rec.beat ? now - rec.beat : Infinity;
    if (rec && rec.vis && age > STALL_LOST_MS) {
      try { localStorage.removeItem(k); } catch (e) {}
      const frame = (rec.frames || []).slice(-1)[0];
      const body = { kind: "lost", gap_ms: age, frame_ms: frame ? Math.round(frame.duration) : 0, recent: stallsRecent(rec.beat, rec.recent || []) };
      if (frame && frame.script) Object.assign(body, await stallsWhere(frame.script));
      stallsSend(body);
    } else if (age > STALL_KEEP_MS) {
      try { localStorage.removeItem(k); } catch (e) {}
    }
  }
}

function stallsTick() {
  const now = performance.now();
  const vis = document.visibilityState === "visible";
  if (stallsPending && now - stallsPending.end >= 900) { stallsReport(stallsPending); stallsPending = null; }
  if (vis && stallsLast && now - stallsLast > 1000 + STALL_LATE_MS && !stallsPending) {
    stallsPending = { start: stallsLast, end: now, recent: stallsRecent(Date.now() - (now - stallsLast)) };
  }
  stallsLast = vis ? now : 0;
  stallsSave(vis);
}

function stallsStart() {
  stallsWire();
  stallsOn = true;
  stallsLast = 0;
  stallsTick();
  stallsTimer = setInterval(stallsTick, 1000);
  try {
    if (PerformanceObserver.supportedEntryTypes.includes("long-animation-frame")) {
      stallsObs = new PerformanceObserver(list => {
        for (const f of list.getEntries()) {
          if (f.duration < STALL_FRAME_MS) continue;
          const s = stallsFrameScript(f);
          stallsFrames.push({ start: f.startTime, duration: f.duration, script: s && { sourceURL: s.sourceURL, sourceFunctionName: s.sourceFunctionName,
            sourceCharPosition: s.sourceCharPosition, invoker: s.invoker, duration: s.duration } });
          if (stallsFrames.length > 10) stallsFrames.shift();
        }
      });
      stallsObs.observe({ type: "long-animation-frame", buffered: true });
    }
  } catch (e) {}
  stallsLost();
}

function stallsStop() {
  stallsOn = false;
  clearInterval(stallsTimer);
  if (stallsObs) stallsObs.disconnect();
  stallsObs = null;
  stallsPending = null;
  try { localStorage.removeItem(STALL_KEY + stallsId); } catch (e) {}
}

function stallsFollow() {
  const want = typeof flagOn === "function" && flagOn("stalls");
  if (want && !stallsOn) stallsStart(); else if (!want && stallsOn) stallsStop();
}

window.addEventListener("emerging", stallsFollow);
window.addEventListener("pagehide", () => { if (stallsOn) try { localStorage.removeItem(STALL_KEY + stallsId); } catch (e) {} });
window.addEventListener("pageshow", e => { if (e.persisted && stallsOn) stallsSave(document.visibilityState === "visible"); });
document.addEventListener("visibilitychange", () => { if (stallsOn) { stallsLast = 0; stallsSave(document.visibilityState === "visible"); } });
stallsFollow();
