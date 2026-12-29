// The phone usage line waits for a fresh list read when the page comes back to the front, so an old figure from the
// held cards (last night's 89%) is never drawn before the right one (97%). Runs store.js and views.js together.
const fs = require("fs");
const path = require("path");
const vm = require("vm");

let bad = 0;
function fail(msg) { console.error("FAIL: " + msg); bad++; }
const dir = path.join(__dirname, "..", "internal", "api", "web", "m", "js");
const load = f => fs.readFileSync(path.join(dir, f), "utf8");

const now = Date.now();
const iso = m => new Date(now - m * 60000).toISOString();
const reset = new Date(now + 86400000).toISOString();
const row = pct => ({ id: "c1@r", room: "r", runner: "", telemetry: { weekly: { pct, resets_at: reset }, since: iso(pct === 89 ? 600 : 1), seconds: 0 } });
let server = [row(89)];

const line = { textContent: "", hidden: true };
const listeners = {};
let visibility = "visible";
const document = {
  get visibilityState() { return visibility; },
  readyState: "complete",
  addEventListener(k, fn) { (listeners[k] = listeners[k] || []).push(fn); },
  getElementById: id => (id === "m-usageline" ? line : null),
  createElement: () => ({ append() {}, appendChild() {}, setAttribute() {}, style: { setProperty() {} }, addEventListener() {} }),
};
let pending = [];
const timers = [];
const ctx = {
  console, document, Date, Headers, queueMicrotask, JSON, Map, Set, Promise, Math, Number, String, Array, Object, parseFloat, encodeURIComponent,
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  location: { pathname: "/m/", hash: "", search: "" },
  history: { replaceState() {} },
  EventSource: function () { this.close = () => {}; this.addEventListener = () => {}; },
  esc: s => String(s),
  setTimeout: (fn, ms) => { timers.push(fn); return timers.length; }, clearTimeout() {}, setInterval() { return 0; },
  fetch: () => new Promise(res => pending.push(() => res({
    ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ tasks: server }), text: async () => "",
  }))),
};
ctx.window = ctx;
ctx.addEventListener = () => {};
vm.createContext(ctx);
const run = (f) => vm.runInContext(load(f), ctx, { filename: f });
try {
  run("util.js"); run("store.js");
  ctx.window.mCard = { current: () => "c1@r" };
  run("views.js");
} catch (e) { fail("load: " + e.message); process.exit(1); }

(async () => {
  const flush = () => new Promise(r => setImmediate(r));
  const settle = async () => { for (let i = 0; i < 5; i++) { while (pending.length) pending.shift()(); await flush(); } };
  const fire = k => (listeners[k] || []).forEach(fn => fn());
  const fns = () => { while (timers.length) timers.shift()(); };

  ctx.window.mNet.refresh(); fns(); await settle();
  if (!ctx.window.mNet.loaded()) { fail("store never loaded the first list"); return; }
  ctx.window.mUsageLine();
  if (line.textContent !== "wk 89%") fail("first paint was " + JSON.stringify(line.textContent));

  // Away overnight: the held rows are old, the room has moved on.
  visibility = "hidden"; fire("visibilitychange");
  const realNow = Date.now; Date.now = () => realNow() + 3600000;
  ctx.Date = Object.assign(Object.create(Date), { now: Date.now });
  server = [row(97)];
  visibility = "visible"; fire("visibilitychange");
  ctx.window.mUsageLine();
  if (line.textContent === "wk 89%" && !line.hidden) fail("the stale 89% was drawn on return");
  ctx.window.mNet.refresh(); fns(); await settle();
  ctx.window.mUsageLine();
  if (line.textContent !== "wk 97%" || line.hidden) fail("the fresh reading did not show: " + JSON.stringify(line.textContent));
  Date.now = realNow;
  ctx.Date = Date;
  // An account at its limit says the agents are paused, and stops saying it once the window has reset.
  const held = at => [Object.assign(row(97), { usage_hold: { runner: "claude", text: "t", resets_at: new Date(at).toISOString() } })];
  for (const [at, want] of [[Date.now() + 7200000, true], [Date.now() - 60000, false]]) {
    server = held(at);
    ctx.window.mNet.refresh(); fns(); await settle();
    ctx.window.mUsageLine();
    if (/agents paused to /.test(line.textContent) !== want) fail("a reset at " + new Date(at).toISOString() + " drew " + JSON.stringify(line.textContent));
  }
})().then(() => { if (!bad) console.log("test-usage-line-fresh ok"); process.exit(bad ? 1 : 0); },
  e => { console.error("FAIL: " + (e && e.stack || e)); process.exit(1); });
