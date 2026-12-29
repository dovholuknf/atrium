// The phone usage line picks the reading observed last (telemetry.since), not the smallest `seconds`, which is an age
// stamped when the room last sent the card and does not age in the phone's store.
const fs = require("fs");
const path = require("path");
const vm = require("vm");

let bad = 0;
function fail(msg) { console.error("FAIL: " + msg); bad++; }

const src = fs.readFileSync(path.join(__dirname, "..", "internal", "api", "web", "m", "js", "util.js"), "utf8");
const ctx = { window: {}, console, esc: s => String(s) };
vm.createContext(ctx);
vm.runInContext(src, ctx);
const U = ctx.window.mUtil;

const now = Date.parse("2026-12-19T20:55:00Z");
const reset = "2026-12-20T22:00:00Z";
const iso = minAgo => new Date(now - minAgo * 60000).toISOString();
const card = (pct, since, seconds) => ({ telemetry: { weekly: { pct, resets_at: reset }, since, seconds } });

// Stale card was re-sent just now with seconds 0, the fresh one was sent earlier with seconds 30.
let w = U.newestLimits([card(94, iso(120), 0), card(96, iso(1), 30)], now).weekly;
if (!w || w.pct !== 96) fail("the older reading won: " + JSON.stringify(w));
w = U.newestLimits([card(96, iso(1), 30), card(94, iso(120), 0)], now).weekly;
if (!w || w.pct !== 96) fail("order mattered: " + JSON.stringify(w));
w = U.newestLimits([card(89, iso(5), 0), card(96, iso(5), 0)], now).weekly;
if (!w || w.pct !== 96) fail("a tie did not take the higher: " + JSON.stringify(w));
// An idle card carries an old 52 under a newer time than the running card's 95 in the same window.
w = U.newestLimits([card(95, iso(30), 0), card(52, iso(2), 0), card(74, iso(5), 0)], now).weekly;
if (!w || w.pct !== 95) fail("a stale idle reading won: " + JSON.stringify(w));
if (U.newestLimits([card(96, iso(1), 0)], Date.parse("2026-12-21T00:00:00Z")).weekly) fail("a past reset was shown");

if (!bad) console.log("test-usage-newest ok");
process.exit(bad ? 1 : 0);
