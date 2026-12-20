// Check that stack and terminal strip order is independent of input order,
// including ties on every sort field. Also exercise cards with missing fields
// so a comparator cannot break the whole repaint.
const { boardScript } = require("./board-source.js");

let bad = 0;
function fail(msg) {
  console.error("FAIL: " + msg);
  bad++;
}

// The real code, searched for by name rather than sliced at an offset, for the
// same reason as the other checkers here: a paragraph of comment added above it
// must not break the test that protects it.
const page = boardScript();

function lift(start, end) {
  const at = page.indexOf(start);
  if (at < 0) {
    console.error(`FAIL: the board no longer has \`${start}\`. The sorting this test ` +
      `protects was renamed or moved, and the test cannot say anything about it. ` +
      `Point it at whatever replaced it.`);
    process.exit(1);
  }
  const stop = page.indexOf(end, at + start.length);
  return page.slice(at, stop < 0 ? page.length : stop + end.length);
}

const tieBreak = lift("function cardTieBreak(", "\n}");
// The activity rule is shared with the phone page, so it lives in js/cardrules.js.
const activity = lift("function cardIdleSeconds(", "\n}") + "\n" + lift("function cardWaitSeconds(", "\n}") + "\n" + lift("function cardActivityCmp(", "\n}");

// Tie every sort field and vary creation time against input order, so the
// expected result requires the tiebreak.
const tied = (over) => over.map(id => ({
  id,
  created_at: { a: "2026-09-11T10:00:01Z", b: "2026-09-11T10:00:02Z",
    d: "2026-09-11T10:00:02Z", c: "2026-09-11T10:00:03Z" }[id],
  display_title: "same", label: "same", worktree: "/w", repo: "w", runner: "claude",
  status: "running", idle_seconds: 30, wait_seconds: 5, tags: ["x"], supervised: true
}));

// Oldest first, and the id decides between the two raised in the same second.
// Spelled out rather than left to "the two runs match", since two runs that are
// both wrong the same way would match.
const TIED_ORDER = "abdc";
const arrived = ["c", "a", "d", "b"];

// Stub askRank: permission state is tested elsewhere; this tests sorting ties.
const askRank = (t) => (t.asking ? 0 : 2);
const { STACK_SORTS, cardTieBreak } = new Function("askRank",
  tieBreak + "\n" + activity + "\n" + lift("const STACK_SORTS = {", "\n};") +
  "\nreturn { STACK_SORTS, cardTieBreak };")(askRank);

// The board sorts through one call, and this is it. Kept in one place so the
// test says what the board does rather than what each axis does on its own.
const stackOrder = (mode, list) =>
  [...list].sort((a, b) => STACK_SORTS[mode].cmp(a, b) || cardTieBreak(a, b))
    .map(t => t.id).join("");

for (const mode of Object.keys(STACK_SORTS)) {
  const forwards = stackOrder(mode, tied(arrived));
  const backwards = stackOrder(mode, tied([...arrived].reverse()));
  if (forwards !== backwards) {
    fail(`the stack sorted by ${mode} depends on the order the cards arrived in: ` +
      `${forwards} one way, ${backwards} the other. Cards that tie on ${mode} move ` +
      `around on a repaint that changed nothing.`);
  }
  if (forwards !== TIED_ORDER) {
    fail(`the stack sorted by ${mode} broke the tie as ${forwards}, expected ` +
      `${TIED_ORDER}: oldest first, then by id.`);
  }
  try {
    stackOrder(mode, [...tied(arrived), { id: "", created_at: "" }]);
  } catch (e) {
    fail(`the stack sorted by ${mode} throws on a card with no fields: ${e.message}. ` +
      `One such card takes the whole repaint with it.`);
  }
}

// THE ACTIVITY RULE, shared with the phone page (js/cardrules.js). `last_activity_at` is a fact about the card and wins over
// `idle_seconds`, a count taken when the row was read, so a stale row cannot outrank a newer one.
{
  const cmp = STACK_SORTS.activity.cmp;
  const ago = s => new Date(Date.now() - s * 1000).toISOString();
  const fresh = { id: "fresh", last_activity_at: ago(10), idle_seconds: 5000 };   // read long ago, active 10s ago
  const stale = { id: "stale", last_activity_at: ago(900), idle_seconds: 1 };      // read a moment ago, active 15m ago
  if (!(cmp(fresh, stale) < 0)) fail("the activity sort followed a stale idle_seconds over last_activity_at");
  const stamp = ago(60);
  for (let i = 0; i < 200; i++) {
    if (cmp({ id: "x", last_activity_at: stamp }, { id: "y", last_activity_at: stamp }) !== 0) { fail("two cards with one stamp did not tie exactly"); break; }
  }
  const none = { id: "none" };
  if (!(cmp(none, fresh) > 0) || !(cmp(fresh, none) < 0) || cmp(none, { id: "none2" }) !== 0) fail("a card with neither field is not the quietest, steadily");
  if (!(cmp({ id: "a", idle_seconds: 3 }, { id: "b", idle_seconds: 9 }) < 0)) fail("idle_seconds is not the fallback for a card with no stamp");
  const sorted = [none, fresh, stale, { id: "idle", idle_seconds: 30 }].sort((a, b) => cmp(a, b) || cardTieBreak(a, b)).map(t => t.id).join();
  if (sorted !== "fresh,idle,stale,none") fail("the activity sort came out " + sorted + ", wanted fresh,idle,stale,none");
}

// Pass sort mode in a mutable object so tests can toggle it. Stub waiting
// state, live-activity and labels, whose own behavior is tested elsewhere (the
// activity ordering itself is covered by the headless strip test). `workingNow`
// reads the same live badge the sort now leads with; here it answers off a
// fixture field so the tie fixtures, which carry none, all read as not working.
const strip = new Function("cardWaiting", "workingNow", "terminalLabel", "mode",
  "var termSortStarted = false;\n" + tieBreak + "\n" + activity + "\n" + lift("function cardListOrder(", "\n}") + "\n" + lift("function termOrder(", "\n}") +
  "\nreturn (tasks) => { termSortStarted = mode.on === \"started\"; sortByActivity = mode.on === true; return termOrder(tasks); };")(
  (t) => t.status === "needs-input", (t) => !!t.working,
  (t) => t.label || "", (globalThis.__mode = { on: true }));

// `sortByActivity` is declared in terminal-list.js and lifted out of its
// declaration, so the function above needs it to exist. Declared here as the
// same kind of binding the board gives it.
const mode = globalThis.__mode;

const stripOrder = (list) => strip(tied(list).slice()).map(t => t.id).join("");

for (const on of [true, false, "started"]) {
  mode.on = on;
  const what = on === "started" ? "by started" : on ? "by activity" : "by name";
  const forwards = stripOrder(arrived);
  const backwards = stripOrder([...arrived].reverse());
  if (forwards !== backwards) {
    fail(`the strip sorted ${what} depends on the order the sessions arrived in: ` +
      `${forwards} one way, ${backwards} the other. The strip reshuffles between two ` +
      `polls that said the same thing, under a cursor already on its way to a tab.`);
  }
  // `started` and `activity` are newest first, so the oldest-first expectation is for name only.
  const want = on === false ? TIED_ORDER : "cbda";
  if (on !== "started" && forwards !== want) {
    fail(`the strip sorted ${what} came out ${forwards}, expected ${want}.`);
  }
  try {
    strip([...tied(arrived), { id: "", created_at: "" }]);
  } catch (e) {
    fail(`the strip sorted ${what} throws on a session with no fields: ${e.message}. ` +
      `One such row takes the whole strip with it.`);
  }
}

// The name sort has to actually sort, which the tie fixtures above cannot show:
// they all carry the same label on purpose. A session named `zed` handed over
// first belongs last.
mode.on = false;
const named = [
  { id: "1", created_at: "2026-09-11T10:00:01Z", label: "zed" },
  { id: "2", created_at: "2026-09-11T10:00:02Z", label: "alpha" },
  { id: "3", created_at: "2026-09-11T10:00:03Z", label: "mid" }
];
const byName = strip(named.slice()).map(t => t.label).join(",");
if (byName !== "alpha,mid,zed") {
  fail(`the strip sorted by name came out ${byName}, expected alpha,mid,zed. The ` +
    `button says the list is sorted by name and it is in whatever order the poll ` +
    `delivered.`);
}

// THE NAME THE ROW LEADS WITH, not its address. A named card draws its name
// first and the address dim under it, and the sort read the address, so the
// untagged group came out in path order under a tray saying `sorted by name`.
const titled = [
  { id: "1", created_at: "2026-09-11T10:00:01Z", display_title: "sa67", label: "claude/atrium/x:y" },
  { id: "2", created_at: "2026-09-11T10:00:02Z", display_title: "discourse", label: "github/openziti/ziti:d" },
  { id: "3", created_at: "2026-09-11T10:00:03Z", display_title: "nightly", label: "github/openziti/csharp:n" },
  { id: "4", created_at: "2026-09-11T10:00:04Z", display_title: "", label: "github/a:b" }
];
const byTitle = strip(titled.slice()).map(t => t.id).join(",");
if (byTitle !== "2,4,3,1") {
  fail(`the strip sorted by name came out ${byTitle}, expected 2,4,3,1: by the name ` +
    `each row shows first, which is display_title and then the address when it has none.`);
}

// Pinned still wins, in either mode, and everything decided before it survives.
mode.on = true;
const pinned = tied(arrived);
pinned.find(t => t.id === "c").pinned = true;
const withPin = strip(pinned.slice()).map(t => t.id).join("");
if (withPin !== "cbda") {
  fail(`pinning moved more than the pinned row: ${withPin}, expected cbda. The pin ` +
    `pass is meant to lift one row and leave the order underneath it alone.`);
}

// BY STARTED follows the instant, so a child stamped with another room's offset still sorts by when it began.
mode.on = "started";
const kids = [
  { id: "doc", created_at: "2026-11-20T19:00:00-05:00" },
  { id: "new", created_at: "2026-11-23T21:37:00-05:00" },
  { id: "toast", created_at: "2026-11-24T02:35:00Z" },
  { id: "beep", created_at: "2026-11-24T02:34:00Z" }
];
const kidOrder = strip(kids.slice()).map(t => t.id).join(",");
if (kidOrder !== "new,toast,beep,doc") {
  fail(`by started ranked ${kidOrder}, expected new,toast,beep,doc: newest instant first whatever the offset.`);
}

// WORKING NOW SORTS ABOVE EVERYTHING under `by activity`, which is the whole
// point of the mode and used to be inverted: a session logging nothing during a
// long build read as idle and sank. A card doing work outranks a waiting one,
// and a waiting one outranks a plain idle one, whatever order they arrived in.
mode.on = true;
const act = [
  { id: "idle", created_at: "2026-09-11T10:00:01Z", idle_seconds: 5 },
  { id: "work", created_at: "2026-09-11T10:00:02Z", idle_seconds: 99, working: true },
  { id: "wait", created_at: "2026-09-11T10:00:03Z", idle_seconds: 40, status: "needs-input" }
];
const actOrder = strip(act.slice()).map(t => t.id).join(",");
if (actOrder !== "work,wait,idle") {
  fail(`by activity ranked ${actOrder}, expected work,wait,idle: a session working ` +
    `now sits on top, then one waiting on you, then the idle rest. A high idle_seconds ` +
    `on the working card must not sink it.`);
}

// THE SCREENSHOT: dormant cards from yesterday with open asks sat above cards active minutes ago. Recency decides, as
// instants across offsets, and waiting only breaks a tie. A just-launched card with no activity ranks by created_at.
{
  const ago = s => new Date(Date.now() - s * 1000).toISOString();
  const day = [
    { id: "dormant1", created_at: ago(90000), last_activity_at: ago(86400), status: "needs-input" },
    { id: "dormant2", created_at: ago(95000), last_activity_at: ago(87000), status: "needs-input" },
    { id: "idle", created_at: ago(90000), last_activity_at: ago(3600) },
    { id: "fresh", created_at: ago(120) },
    { id: "busy", created_at: ago(200000), last_activity_at: ago(500000), working: true }
  ];
  for (const list of [day, day.slice().reverse()]) {
    const got = strip(list.slice()).map(t => t.id).join(",");
    if (got !== "busy,fresh,idle,dormant1,dormant2") {
      fail(`by activity ranked ${got}, expected busy,fresh,idle,dormant1,dormant2: working, then newest, not waiting.`);
    }
  }
  const same = ago(600);
  const tie = [{ id: "a", last_activity_at: same }, { id: "b", last_activity_at: same, status: "needs-input" }];
  if (strip(tie.slice()).map(t => t.id).join("") !== "ba") fail("waiting did not break a tie on equal activity");
  const zones = [
    { id: "east", last_activity_at: "2026-11-23T21:37:00-05:00" },
    { id: "utc", last_activity_at: "2026-11-24T02:35:00Z" }
  ];
  if (strip(zones.slice()).map(t => t.id).join("") !== "eastutc") fail("activity compared offsets as text, not instants");
}

if (bad) {
  process.exit(1);
}
console.log("the stack and the strip sort the same way twice.");
