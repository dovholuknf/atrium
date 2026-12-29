// The phone card list sorts and groups like the desktop terminal list, by the same code and the same stored setting.
// Runs js/cardrules.js (which the board and the phone page both load) against a stubbed localStorage, and checks the phone
// page asks it rather than keeping a second sort or a second grouping.
const fs = require("fs");
const path = require("path");
const vm = require("vm");

const WEB = path.join(__dirname, "..", "internal", "api", "web");
let bad = 0;
const fail = m => { console.error("FAIL: " + m); bad++; };
const same = (what, got, want) => { if (JSON.stringify(got) !== JSON.stringify(want)) fail(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); };

// The clock stands at noon today: before 06:00 a card 30 hours old was last active two days ago, not yesterday.
const noon = new Date().setHours(12, 0, 0, 0);
class NoonDate extends Date {
  constructor(...a) { if (a.length) super(...a); else super(noon); }
  static now() { return noon; }
}

const store = {};
const ctx = vm.createContext({ localStorage: { getItem: k => (k in store ? store[k] : null), setItem: (k, v) => { store[k] = String(v); } }, Date: NoonDate, Map, Set, Array, Object, JSON, Math, isNaN, String, Number, RegExp, parseFloat });
vm.runInContext(fs.readFileSync(path.join(WEB, "js", "cardrules.js"), "utf8") + "\nthis.R = { cardListOrder, cardListSections, cardSortMode, cardSortStore, cardGroupingPrefs, cardWriteGrouping, cardGroupModeOf };", ctx);
const R = ctx.R;

const iso = minsAgo => new Date(noon - minsAgo * 60000).toISOString();
const card = (id, over) => Object.assign({ id, display_title: id, status: "needs-input", created_at: iso(500), last_activity_at: iso(100), tags: [],
  worktree: "/home/u/git/github/openziti/" + id, runner: "claude", supervised: true }, over || {});
const cards = () => [
  card("bravo", { created_at: iso(300), last_activity_at: iso(5), tags: ["today"], worktree: "/home/u/git/github/netfoundry/bravo" }),
  card("alpha", { created_at: iso(100), last_activity_at: iso(30), tags: ["today", "prs"] }),
  card("charlie", { created_at: iso(400), last_activity_at: iso(60 * 24 * 40), tags: [] }),
  card("delta", { created_at: iso(200), last_activity_at: iso(60 * 30), tags: ["prs"], pinned: true, rank: 1 })
];
const ids = l => l.map(t => t.id[0]).join("");

// SORT: name, activity (the default), started. A pinned card leads in each, except by age.
same("default sort", R.cardSortMode(), "activity");
same("sort by activity (pinned first, then newest)", ids(R.cardListOrder(cards(), "activity", false)), "dbac");
same("sort by name", ids(R.cardListOrder(cards(), "name", false)), "dabc");
same("sort by started (newest card first)", ids(R.cardListOrder(cards(), "started", false)), "dabc");
same("sort by name, by age (no pinned bucket)", ids(R.cardListOrder(cards(), "name", true)), "abcd");
R.cardSortStore("started"); same("stored sort", R.cardSortMode(), "started"); same("stored key", store["atrium.termSort"], "started");
R.cardSortStore("name"); same("stored name", R.cardSortMode(), "name"); same("stored name key", store["atrium.termSort"], "0");
R.cardSortStore("activity"); same("stored activity key", store["atrium.termSort"], "1");

// GROUP: the desktop's modes, from the desktop's keys.
const names = s => s && s.map(g => g.name + ":" + ids(g.cards));
same("default grouping is by project", R.cardGroupModeOf(R.cardGroupingPrefs("terms")), "project");
same("by project", names(R.cardListSections(cards(), R.cardGroupingPrefs("terms"))), ["netfoundry/bravo:b", "openziti/alpha:a", "openziti/charlie:c", "openziti/delta:d"]);
R.cardWriteGrouping({ on: true, mode: "tag", picked: true }, "terms");
same("by tag (a card is under each of its tags, none last)", names(R.cardListSections(cards(), R.cardGroupingPrefs("terms"))),
  ["prs:ad", "today:ba", "untagged:c"]);
R.cardWriteGrouping({ groups: ["today", "empty", "prs"] }, "terms");
R.cardWriteGrouping({ on: true, mode: "custom", picked: true }, "terms");
same("by group (your own list, in your order, empty ones drawn, the rest untagged)", names(R.cardListSections(cards(), R.cardGroupingPrefs("terms"))),
  ["today:ba", "empty:", "prs:ad", "untagged:c"]);
same("the groups are the desktop's key", JSON.parse(store["atrium.grouping"]).groups, ["today", "empty", "prs"]);
same("the mode is the terminals view's key", JSON.parse(store["atrium.grouping.terms"]).mode, "custom");
R.cardWriteGrouping({ on: true, mode: "recency", picked: true }, "terms");
same("by age", names(R.cardListSections(cards(), R.cardGroupingPrefs("terms"))), ["1h:ba", "yesterday:d", "dormant:c"]);
R.cardWriteGrouping({ on: false }, "terms");
same("off is one flat list", R.cardListSections(cards(), R.cardGroupingPrefs("terms")), null);
same("off reads as off", R.cardGroupModeOf(R.cardGroupingPrefs("terms")), "off");

// One implementation: the desktop strip and the phone both go through the shared functions, and the phone keeps no sort
// or grouping of its own.
const term = fs.readFileSync(path.join(WEB, "js", "terminal-list.js"), "utf8");
const home = fs.readFileSync(path.join(WEB, "m", "js", "home.js"), "utf8");
const board = fs.readFileSync(path.join(WEB, "js", "board.js"), "utf8");
if (!/function termOrder\(tasks\) \{[^}]*cardListOrder\(/.test(term)) fail("termOrder no longer sorts through cardListOrder");
if (!/cardGrouperFor\(p\)/.test(board)) fail("the board's grouper no longer uses cardGrouperFor");
if (!/cardListOrder\(/.test(home) || !/cardListSections\(/.test(home)) fail("the phone list no longer sorts and groups through cardrules.js");
if (/cardActivityCmp/.test(home)) fail("the phone list keeps a sort of its own");
// Nesting too: a launched card under its launcher, the launcher's place and the fold are the desktop's functions.
if (!/function termNest\(list\) \{ return cardNest\(list\); \}/.test(term)) fail("termNest no longer nests through cardNest");
if (!/cardNestOrder\(/.test(term)) fail("termGroupOrder no longer orders through cardNestOrder");
for (const f of ["cardNest(", "cardNestOrder(", "cardKidsCount(", "cardKidsShut(", "cardKidsToggle("]) {
  if (home.indexOf(f) < 0) fail("the phone list does not nest through " + f);
}
const page = fs.readFileSync(path.join(WEB, "m", "index.html"), "utf8");
const row = k => [...page.matchAll(new RegExp('data-opt="' + k + '" data-val="([^"]+)">([^<]+)<', "g"))].map(m => m[1] + "=" + m[2]);
same("phone sort pills, as the desktop's", row("sort"), ["name=name", "activity=activity", "started=started"]);
same("phone group pills, as the desktop's", row("group"), ["project=by project", "tag=by tag", "custom=by group", "recency=by age", "off=off"]);

if (bad) { console.error(bad + " failed"); process.exit(1); }
console.log("phone list sort and group: ok");
