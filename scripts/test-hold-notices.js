// A held restart is one notice updated in place, and a restart that happens leaves no "did not restart" notice.
const fs = require("fs");
const web = __dirname + "/../internal/api/web/js/";
const toasts = fs.readFileSync(web + "toasts.js", "utf8");
const hub = fs.readFileSync(web + "hubrestart.js", "utf8");
let bad = 0;
function is(got, want, what) {
  if (got !== want) { console.error(`FAIL: ${what}: expected ${want}, got ${got}`); bad++; }
}

const m = toasts.match(/let stopHoldEl = null;[\s\S]*?\n\}\nfunction stopHoldClear\(\) \{[\s\S]*?\n\}\n/);
if (!m) { console.error("FAIL: stopHoldNotice not found"); process.exit(1); }
const els = [];
const toast = (title, body) => {
  const what = { textContent: body };
  const el = { dataset: {}, isConnected: true, what, querySelector: () => what, remove() { el.isConnected = false; } };
  els.push(el);
  return el;
};
const run = new Function("toast", "toastQueue", m[0] + "; return { stopHoldNotice, stopHoldClear };");
const h = run(toast, []);
for (const why of ["a launch in progress (task:a)", "a launch in progress (task:a)", "a launch in progress (task:b)"]) {
  h.stopHoldNotice(why);
}
is(els.length, 1, "one notice for a held restart");
is(els[0].what.textContent, "waiting for a launch in progress (task:b)", "the notice is updated in place");
h.stopHoldClear();
is(els[0].isConnected, false, "the notice is gone when the restart goes ahead");
h.stopHoldNotice("a launch in progress (task:a)", 90);
is(els[els.length - 1].what.textContent.endsWith(", up to 90s"), true, "a longer wait is named in the notice");
h.stopHoldClear();
h.stopHoldNotice("a launch in progress (task:a)");
is(els.length, 3, "the next held restart gets its own notice");

const giveup = Number((hub.match(/const HUB_RESTART_GIVEUP = (\d+);/) || [])[1]);
is(giveup >= 120000, true, "the give-up outlasts a real hub restart, which took over 80s from restarting to down");
is(/function hubAbandonedClear\(\)/.test(hub) && /hubAbandonedClear\(\);\s*hubRestarting = /.test(hub), true,
  "a restart that happens clears the abandoned notice");
const clr = hub.match(/function hubAbandonedClear\(\) \{[\s\S]*?\n\}\n/);
const queue = [];
const queued = { removed: false, remove() { this.removed = true; } };
queue.push(queued);
new Function("toastQueue", "queued", "var hubAbandonedEl = queued;" + clr[0] + "hubAbandonedClear();")(queue, queued);
is(queue.length + (queued.removed ? 0 : 1), 0, "a queued abandoned notice is taken out of the queue too");
process.exit(bad ? 1 : 0);
