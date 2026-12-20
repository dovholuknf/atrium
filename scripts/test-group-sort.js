// By activity a launcher and its launched cards sort as one unit. By started each card keeps its own place.
const { boardScript } = require("./board-source.js");

const page = boardScript();
// The rule is cardrules.js `cardNestOrder`, which the terminal list's termGroupOrder and the phone list both call.
const at = page.indexOf("function cardNestOrder(");
if (at < 0) { console.error("FAIL: the board has no cardNestOrder"); process.exit(1); }
const src = page.slice(at, page.indexOf("\n}\n", at) + 2);

const mk = id => ({ id });
const [kid, orch, qa, docprev, pin] = ["kid", "orch", "qa", "docprev", "pin"].map(mk);
pin.pinned = true;
const sorted = [docprev, qa, kid, orch, pin];
const kids = new Map([["orch", [kid]]]);
const top = [docprev, qa, orch];

let bad = 0;
function is(got, want, what) {
  const g = got.map(t => t.id).join(","), w = want.join(",");
  if (g !== w) { console.error(`FAIL: ${what}: expected ${w}, got ${g}`); bad++; }
}
const run = (started, activity, list) => new Function(src + "return cardNestOrder;")()(sorted, list, kids,
  started ? "started" : activity ? "activity" : "name", false);

is(run(true, false, top), ["docprev", "qa", "orch"], "docprev and qa are fresher than the kid, so they stay on top");
sorted.splice(0, sorted.length, kid, docprev, qa, orch, pin);
is(run(true, false, top), ["docprev", "qa", "orch"], "by started a fresh launched card does not lift its parent");
is(run(false, true, top), ["orch", "docprev", "qa"], "the same by activity");
is(run(false, false, top), ["docprev", "qa", "orch"], "by name the order is left alone");
sorted.splice(0, sorted.length, pin, kid, docprev, qa, orch);
is(run(true, false, [pin, docprev, orch]), ["pin", "docprev", "orch"], "a pinned row keeps its own place");
if (bad) process.exit(1);
console.log("test-group-sort: ok");
