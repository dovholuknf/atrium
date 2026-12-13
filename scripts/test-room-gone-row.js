// A room that is not attached gets one plain line: restarting when it said so before it went, else not attached.
const fs = require("fs");
const src = fs.readFileSync(__dirname + "/../internal/api/web/js/rooms.js", "utf8");
let bad = 0;
function is(got, want, what) {
  if (got !== want) { console.error(`FAIL: ${what}: expected ${want}, got ${got}`); bad++; }
}
const m = src.match(/const relGoneItem = r => [\s\S]*?;\n(?=const relGone )/);
if (!m) { console.error("FAIL: relGoneItem not found"); process.exit(1); }
const item = new Function("esc", "shortTime", m[0] + "; return relGoneItem;")(s => String(s), s => "35s");

const restarting = item({ name: "sg3", restarting_at: "2026-12-10T11:00:00Z", last_seen: "2026-12-10T11:00:00Z" });
is(restarting.includes(">restarting<"), true, "a restarting room says restarting");
is(restarting.includes("into the new build, 35s"), true, "and for how long");
is(/attached/.test(restarting), false, "a restarting room never says attached");
const gone = item({ name: "sg3", last_seen: "2026-12-10T11:00:00Z" });
is(gone.includes(">not attached<"), true, "a gone room says not attached");
is(gone.includes("last seen 35s"), true, "and when it was last seen");
is((gone.match(/attached/g) || []).length, 1, "the word attached is said once");
process.exit(bad ? 1 : 0);
