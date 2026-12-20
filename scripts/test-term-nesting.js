// What the terminal strip's grouping DRAWS, run rather than read.
//
// The tree was already checked, and checking the tree is what let a mis-nested
// strip through. `termTree` can be perfectly right while the markup that comes
// out of `termNodeHTML` puts a row under a heading it does not belong to, and
// nothing about the tree says so: the failure is entirely in how the tree is
// flattened into headings and containers.
//
// So this asserts the RENDERED nesting. It runs the real functions over a list
// of sessions, parses the html they produce, and for every row it works out
// which headings the row is actually inside by walking the `.tnest` containers
// around it. The invariant is one sentence:
//
//   A ROW IS INSIDE THE HEADINGS THAT SPELL ITS OWN PATH, AND NO OTHERS.
//
// The case that fails whenever the flattening is wrong is a group with several
// members followed by a single member sibling at a shallower level, which on
// the real board is `dovholuknf/atrium` with six sessions in it followed by
// `openziti-test-kitchen` with one. A renderer that stops drawing a heading
// because the group holds one row, without also CLOSING the containers that
// row is not in, leaves the single member inside the previous group.
//
// There is no browser here and this repo has no npm dependencies, so the html
// is parsed by the small parser below. It understands tags, double quoted
// attributes and text, which is all this markup is.
const { boardScript } = require("./board-source.js");

let bad = 0;
function fail(msg) {
  console.error("FAIL: " + msg);
  bad++;
}
function is(got, want, what) {
  if (got !== want) fail(`${what}: expected ${JSON.stringify(want)}, got ${JSON.stringify(got)}`);
}

// ── the real functions, lifted out of the board ─────────
//
// SEARCHED FOR BY NAME, never sliced at a fixed offset. A checker that reads a
// window of characters from the top of a file fails the day somebody adds a
// paragraph of comment, which has nothing to do with what it protects. Each
// function is taken whole, from its own `function` keyword to the next one at
// the left margin.
const page = boardScript();

function lift(name) {
  const at = page.indexOf(`function ${name}(`);
  if (at < 0) {
    console.error(`FAIL: the board has no ${name}. The strip's grouping was renamed or ` +
      `removed, and this test cannot say anything about what it draws. Point it at ` +
      `whatever replaced it.`);
    process.exit(1);
  }
  const end = page.indexOf("\nfunction ", at + 1);
  return page.slice(at, end < 0 ? page.length : end);
}

// `roomOf` lives in notify.js beside `bareId`, and what follows it there is a
// `const`, not another top-level function, so `lift`'s "slice to the next
// function" would drag that whole block in with it. This cuts the function at
// its own closing brace instead, so only `roomOf` comes across.
function liftFn(name) {
  const at = page.indexOf(`function ${name}(`);
  if (at < 0) {
    console.error(`FAIL: the board has no ${name}. It was renamed or removed, and the room ` +
      `badge on the strip and the pane header both read it. Point this test at what replaced it.`);
    process.exit(1);
  }
  let depth = 0, seen = false;
  for (let i = at; i < page.length; i++) {
    if (page[i] === "{") { depth++; seen = true; }
    else if (page[i] === "}") { depth--; if (seen && depth === 0) return page.slice(at, i + 1); }
  }
  console.error(`FAIL: ${name}'s braces do not close. This test cannot lift it.`);
  process.exit(1);
}

// The localStorage key the folds are kept under, lifted for the same reason as
// the functions: `termFolded` reads it, and a copy here would go stale.
const foldKeyAt = page.indexOf("const TERM_FOLDED =");
if (foldKeyAt < 0) {
  console.error("FAIL: TERM_FOLDED is gone, so which groups are folded is kept somewhere " +
    "else now. This test folds a group through localStorage and needs to know where.");
  process.exit(1);
}
const foldKey = page.slice(foldKeyAt, page.indexOf("\n", foldKeyAt));

// `termExtraName`, `termRowName` and `termNoteDuplicates` decide what a row
// is CALLED, not which heading it lands under, so nothing here exercises them.
// They are lifted because `termRow` calls them, and a name it cannot resolve is
// a ReferenceError in the middle of the markup this parses. `termSuffix` is a
// `let` between two of them and comes along with the one above it.
const names = ["shortLabel", "termPathOf", "termPlaceOf", "termExtraName", "termRowName",
  "termNoteDuplicates", "termTree", "workingNow", "termStateSlot", "termRunningIn", "termHeldAge", "termHeldTip", "termHeldChip",
  "termRoomChip", "waitsOf", "waitRowCls", "waitChip", "askMark", "termRowChips", "termCold", "termHeldLine", "termLeftoverChip", "termJoined", "dormantOn", "termRowWear", "termKidTotal", "termKidsShut", "termRow", "termKidsKey", "termKidsCount", "termKidsToggle",
  "termHeading", "termHoldsOn", "termNodeRows", "termFolded", "termNodeHTML", "termCount", "termRowsCount", "termGroupsHTML",
  "termFlatGroupsHTML", "termAgeOrder"];
// Whatever sits between two functions comes along with the one above it, so
// the key may already be in there. Declaring it twice is a syntax error, which
// is a confusing way to be told the file was reordered.
const lifted = [liftFn("bareId"), liftFn("roomOf"), liftFn("cardKidsCount"), liftFn("cardKidsKey"),liftFn("roomHue"), liftFn("forgeHostLabel"), liftFn("originParts"), ...names.map(lift)].join("\n");
const forgeAt = page.indexOf("const FORGE_HOST_LABELS =");
const forgeLabels = page.slice(forgeAt, page.indexOf("\n", forgeAt));
const src = (lifted.includes("const TERM_FOLDED =") ? "" : foldKey + "\n") + forgeLabels + "\n" + lifted;

// The globals the strip reaches for. Everything here is either a browser thing
// or a function from another part of the board, and none of it is what is
// being tested: what a row's colours are does not change which heading it is
// under.
const store = new Map();
const localStorage = {
  getItem: (k) => (store.has(k) ? store.get(k) : null),
  setItem: (k, v) => store.set(k, v),
};
const esc = (s) => String(s)
  .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
// The label is `terminalLabel`'s job and it has its own tests. Here it is the
// INPUT: a fixture says what a session's label is and this hands it over.
const terminalLabel = (t) => t.label || "";
// `terminalParts` lives in `solo.js` beside `terminalLabel`, so it is stubbed
// here the same way and for the same reason: what is under test is which
// heading a row lands under, not how a label is composed. The rule it stubs is
// the real one, which is that the branch is taken from the TASK and the rest of
// the label is the path.
const terminalParts = (t) => {
  const label = terminalLabel(t);
  const branch = String(t.branch || "").trim();
  if (!branch || !label.endsWith(":" + branch)) return { where: "", branch: "", leaf: label };
  return { where: label.slice(0, label.length - branch.length - 1), branch, leaf: branch };
};
// `isWaiting` and `over` decide whether a row's mark is drawn as working, and
// a mark is not nesting: both answer false so every fixture takes the same
// path through `termStateSlot` and the markup this parses stays the markup
// the nesting is about. `seenChips` (js/seen.js) draws nothing here for the
// same reason: an unread mark is not a heading.
const built = new Function("localStorage", "esc", "terminalLabel", "terminalParts",
  "themeFor", "themeSource", "NO_WEAR", "termWear", "runnerMark", "poppedOut", "termTask", "isWaiting", "over", "seenChips",
  "newCardClass", "newCardChip", "isFolded", "attachIsInFlight", "ctxLine", "ctxWarnMark", "isMinion", "cardLead", "flagOn",
  src + "\nreturn { termGroupsHTML, termPathOf, termRoomChip, roomOf };")(
  localStorage, esc, terminalLabel, terminalParts,
  () => ({ cursor: "#fff", background: "#000" }), () => ({ cursor: "#fff", background: "#000" }), { cls: "", style: "" },
  () => ({ cls: "", style: "" }), () => "", () => false, null,
  () => false, () => false, () => "", () => "", () => "", () => false, () => false, () => "", () => "", () => false, t => ({ main: String(t.display_title || "").trim(), other: "" }), () => true);
const { termGroupsHTML, termPathOf, termRoomChip, roomOf } = built;

// ── enough html parsing to see the nesting ──────────────

// Tags, double quoted attributes and text. The strip's markup writes tags
// across several lines and closes them with the `>` on a line of its own, so
// whitespace inside a tag is allowed anywhere a space is.
function parse(html) {
  const root = { tag: "#root", attrs: {}, kids: [], text: "" };
  const stack = [root];
  const token = /<\/([a-zA-Z0-9]+)\s*>|<([a-zA-Z0-9]+)((?:\s+[a-zA-Z0-9-]+="[^"]*")*)\s*>/g;
  let at = 0, m;
  const text = (s) => { if (s.trim()) stack[stack.length - 1].text += s; };
  while ((m = token.exec(html))) {
    text(html.slice(at, m.index));
    at = token.lastIndex;
    if (m[1]) {
      if (stack.length < 2) throw new Error("unbalanced close </" + m[1] + ">");
      stack.pop();
      continue;
    }
    const el = { tag: m[2], attrs: {}, kids: [], text: "" };
    const attr = /([a-zA-Z0-9-]+)="([^"]*)"/g;
    let a;
    while ((a = attr.exec(m[3]))) el.attrs[a[1]] = a[2];
    stack[stack.length - 1].kids.push(el);
    stack.push(el);
  }
  text(html.slice(at));
  if (stack.length !== 1) throw new Error("unclosed tag in the strip's markup");
  return root;
}

const cls = (el) => (el.attrs.class || "").split(/\s+/);
const has = (el, name) => cls(el).includes(name);
const deepText = (el, wanted) => {
  if (has(el, wanted)) return el.text;
  for (const k of el.kids) {
    const found = deepText(k, wanted);
    if (found !== null) return found;
  }
  return null;
};

// Every row that got drawn, with the headings it is actually INSIDE.
//
// A `.tnest` is the container a heading opens, so the heading it belongs to is
// the button immediately before it. Walking the containers is the only honest
// way to ask this question: it is what the eye does when it reads the strip,
// and it is what an indent and a guide line down the left say on screen.
function drawn(html) {
  const rows = [], heads = [];
  const walk = (el, under) => {
    for (let i = 0; i < el.kids.length; i++) {
      const kid = el.kids[i];
      if (kid.tag === "button" && has(kid, "tgroup")) {
        heads.push({
          name: deepText(kid, "tgname"),
          count: Number(deepText(kid, "tgcount")),
          path: (kid.attrs.onclick || "").replace(/^toggleTermGroup\('|'\)$/g, ""),
          under: under.slice(),
        });
        continue;
      }
      if (kid.tag === "div" && has(kid, "tnest")) {
        // The heading this container belongs to, which is the button before it.
        const prev = el.kids[i - 1];
        const owner = prev && prev.tag === "button" ? deepText(prev, "tgname") : "(no heading)";
        walk(kid, under.concat([owner]));
        continue;
      }
      if (kid.tag === "div" && has(kid, "tab")) {
        rows.push({
          id: kid.attrs["data-id"],
          under: under.slice(),
          shown: deepText(kid, "tname"),
          full: String(kid.attrs["data-tip"] || "").split("\n")[0],
        });
        continue;
      }
      walk(kid, under);
    }
  };
  walk(parse(html), []);
  return { rows, heads };
}

// The `data-tip` on the name, which is the whole label. A row drawn under the
// headings that spell its path shows its LEAF, and the tooltip is where the rest
// of it still is.
function findTitle(el) {
  if (has(el, "tname")) return el.attrs["data-tip"] || "";
  for (const k of el.kids) {
    const found = findTitle(k);
    if (found !== null) return found;
  }
  return null;
}

// ── the fixtures ────────────────────────────────────────

// Labels as `terminalLabel` writes them: where a session lives, then a colon,
// then the branch. These are the real board's, which is where the bug was
// seen.
const LIVE = [
  "github/dovholuknf/atrium:b2-01-favicon",
  "github/dovholuknf/atrium:b2-14-short-write",
  "github/dovholuknf/atrium:atrium-backlog",
  "github/dovholuknf/dotfiles:main",
  "github/openziti/desktop-edge-win:sec-report-sep",
  "github/openziti/desktop-edge-win:advisory-GHSA-7gg5",
  "github/openziti/ziti-sdk-csharp:no-preview-build",
  "github/openziti-test-kitchen/docpreview:aug-revisions",
  "github/netfoundry/docusaurus-shared:add-cni-draft",
];
// A fixture is a label and, with it, the branch that label ends in. The strip
// takes the two halves from the TASK now rather than splitting the label back
// apart, because a field carrying a colon of its own made that split wrong:
// a card whose branch was recorded as `main:desktop-edge-win` produced a label
// with two colons and got a heading of its own beside the repo it belongs to.
//
// So a fixture may say its branch outright. `"label|branch"` is that, and a
// plain label means the branch is whatever follows its last colon, which is
// true of every real one here.
const sessions = (labels) => labels.map((spec, i) => {
  const bar = spec.indexOf("|");
  const label = bar < 0 ? spec : spec.slice(0, bar);
  const branch = bar < 0
    ? (label.lastIndexOf(":") > 0 ? label.slice(label.lastIndexOf(":") + 1) : "")
    : spec.slice(bar + 1);
  // The heading is read from the git remote, so a label with a place gets the remote that spells it.
  const where = branch && label.endsWith(":" + branch) ? label.slice(0, label.length - branch.length - 1) : "";
  return { id: "t" + i, label, branch, origin: where ? "https://" + where + ".git" : "", supervised: true };
});

// What the invariant says the strip must look like, worked out from the labels
// alone rather than written down twice: a row is under the headings that spell
// its own path, and it shows its leaf.
function expected(list) {
  const want = new Map();
  for (const t of list) {
    const { segs, leaf } = termPathOf(t);
    want.set(t.id, { under: segs.length ? segs : ["uncategorized"], leaf });
  }
  return want;
}

function checkNesting(list, what, opts = {}) {
  const { rows, heads } = drawn(termGroupsHTML(list));
  const want = expected(list);
  const hidden = new Set(opts.hidden || []);
  const shownIds = new Set(rows.map(r => r.id));

  for (const t of list) {
    const w = want.get(t.id);
    const row = rows.find(r => r.id === t.id);
    if (hidden.has(t.id)) {
      if (row) fail(`${what}: ${t.label} is inside a folded group and was drawn anyway.`);
      continue;
    }
    if (!row) {
      fail(`${what}: ${t.label} was not drawn at all.`);
      continue;
    }
    is(row.under.join("/"), w.under.join("/"),
      `${what}: which headings ${t.label} is inside`);
    is(row.shown, w.leaf, `${what}: what ${t.label} shows on the row`);
  }
  is(rows.length, list.length - hidden.size, `${what}: how many rows were drawn`);

  // A heading says where it is twice, once by where it sits and once in the
  // path it folds. Those two disagreeing is the same bug seen from the other
  // side: the container is open somewhere its name does not belong.
  for (const h of heads) {
    if (h.path === "uncategorized") continue;
    is(h.path, h.under.concat([h.name]).join("/"),
      `${what}: the fold path on the ${h.name} heading`);
    const inside = list.filter(t => {
      const segs = termPathOf(t).segs;
      const at = segs.join("/");
      return at === h.path || at.startsWith(h.path + "/");
    }).length;
    is(h.count, inside, `${what}: the count on the ${h.name} heading`);
  }
  return { rows, heads, shownIds };
}

// 1. THE CASE THE WHOLE THING IS FOR. A group with several members, then a
//    single member sibling one level shallower. `dovholuknf/atrium` holds
//    three sessions and `openziti-test-kitchen` holds one, and the one landed
//    inside `atrium` for as long as the bug existed, wearing the rest of its
//    own path on the row because the renderer knew it had segments it had not
//    turned into headings.
{
  const list = sessions(LIVE);
  const { rows, heads } = checkNesting(list, "the real board's shape");
  const kitchen = rows.find(r => r.full.startsWith("github/openziti-test-kitchen"));
  is(kitchen ? kitchen.under.join("/") : "",
    "github/openziti-test-kitchen/docpreview",
    "the single member org after a multi member one");
  is(kitchen ? kitchen.shown : "", "aug-revisions",
    "a row under its own headings shows the leaf and nothing else");
  // And the headings themselves are the tree, not a run: one `github`, one
  // `openziti`, and an org for every org.
  is(heads.filter(h => h.name === "github").length, 1, "how many github headings");
  is(heads.filter(h => h.under.join("/") === "github").map(h => h.name).sort().join(","),
    "dovholuknf,netfoundry/docusaurus-shared,openziti,openziti-test-kitchen/docpreview",
    "the orgs under github, an org holding one repo merged with it");
}

// 2. ORDER INDEPENDENT. The strip is drawn from a list sorted by pinned first
//    and then by name or by activity, and none of those is the grouping key. A
//    grouper that walks the list comparing each row with the one before it
//    nests correctly only while the list happens to arrive grouped, and starts
//    mis-nesting the moment somebody clicks `sorted by activity`.
{
  const forwards = sessions(LIVE);
  const back = sessions(LIVE.slice().reverse());
  const shuffled = sessions([LIVE[4], LIVE[0], LIVE[8], LIVE[2], LIVE[6],
    LIVE[1], LIVE[7], LIVE[3], LIVE[5]]);
  const key = (list) => drawn(termGroupsHTML(list)).rows
    .map(r => r.under.join("/") + "|" + r.full).sort().join("\n");
  checkNesting(back, "the list arriving backwards");
  checkNesting(shuffled, "the list arriving in activity order");
  is(key(back), key(forwards), "the same sessions in another order nest the same way");
  is(key(shuffled), key(forwards), "and in any other order");
}

// 2b. AND THE HEADINGS COME OUT IN THE SAME ORDER, not merely holding the same
//    rows. Check 2 sorts its key before comparing, so it proves nesting and
//    says nothing about the order the tree is drawn in. That order came from a
//    Map built by walking the rows, which means it WAS the row order: under
//    `sorted by activity` two repos traded places every poll while nothing
//    about either had changed. A heading names a place. Rows under it move
//    when the sort says so, and the place does not.
{
  const heading = (list) => drawn(termGroupsHTML(list)).heads
    .map(h => h.under.concat([h.name]).join("/")).join("\n");
  const forwards = heading(sessions(LIVE));
  is(heading(sessions(LIVE.slice().reverse())), forwards,
    "the headings are drawn in the same order when the rows arrive backwards");
  is(heading(sessions([LIVE[4], LIVE[0], LIVE[8], LIVE[2], LIVE[6],
    LIVE[1], LIVE[7], LIVE[3], LIVE[5]])), forwards,
    "and when they arrive in activity order");
  // Siblings, not the whole list: the tree is drawn depth first, so a parent is
  // followed by everything under it and the full paths are not in order
  // globally. What has to hold is that headings sharing a parent are in name
  // order, which is the comparison somebody actually makes when they look for
  // a repo in the strip.
  const kids = new Map();
  for (const path of forwards.split("\n")) {
    const cut = path.lastIndexOf("/");
    const parent = cut < 0 ? "" : path.slice(0, cut);
    if (!kids.has(parent)) kids.set(parent, []);
    kids.get(parent).push(path.slice(cut + 1));
  }
  for (const [parent, names] of kids) {
    is(names.join(","), names.slice().sort((a, b) => a.localeCompare(b)).join(","),
      `the headings under "${parent || "the root"}" are in name order`);
  }
}

// 3. FOLDING HIDES ROWS. IT DOES NOT MOVE THEM. What is left has to be nested
//    exactly as it was, which is the half of folding that fails quietly: a
//    container closed one level too early spills everything after it into the
//    heading above.
{
  store.set("atrium.termfolded", JSON.stringify(["github/dovholuknf"]));
  const list = sessions(LIVE);
  const hidden = list.filter(t => t.label.startsWith("github/dovholuknf")).map(t => t.id);
  const { heads } = checkNesting(list, "with an org folded", { hidden });
  const folded = heads.find(h => h.name === "dovholuknf");
  is(folded ? folded.count : -1, 4, "a folded heading still says what is inside it");
  store.delete("atrium.termfolded");
}

// 3b. A COLON IN THE BRANCH DOES NOT INVENT A DIRECTORY.
//
//     A card launched from a shell had `main:desktop-edge-win` recorded as its
//     branch. The label then carried two colons, the strip split on the last
//     one, and `desktop-edge-win:main` became a path segment: the card got a
//     heading of its own beside the repo it actually belongs under, with the
//     repo name as the row.
//
//     Nothing validates the branch and nothing should. What is pinned here is
//     that the two halves are taken from the task rather than parsed back out
//     of a string they were just joined into.
{
  const list = sessions(LIVE.concat([
    "github/openziti/desktop-edge-win:main:desktop-edge-win|main:desktop-edge-win",
  ]));
  const { heads, rows } = checkNesting(list, "with a colon in the branch");
  if (heads.some(h => h.name.includes(":"))) {
    console.error("FAIL: a branch's colon became a heading: " +
      heads.filter(h => h.name.includes(":")).map(h => h.name).join(", "));
    process.exit(1);
  }
  const odd = rows.find(r => r.shown === "main:desktop-edge-win");
  if (!odd) {
    console.error("FAIL: the row lost its branch entirely, showing " +
      rows.map(r => JSON.stringify(r.shown)).join(", "));
    process.exit(1);
  }
  is(odd.under.join("/"), "github/openziti/desktop-edge-win",
    "a branch with a colon still nests under its own repo");
}

// 4. A SESSION WITH NO PATH IS NOT SOMEBODY ELSE'S. A directory atrium cannot
//    read a forge and an org out of has no headings to sit under, and the
//    place it must not end up is inside whichever group happens to be open
//    when it is drawn.
{
  const list = sessions(LIVE.concat(["worktrees/random-help"]));
  const { rows } = checkNesting(list, "a session with no path");
  const loose = rows.find(r => r.full === "worktrees/random-help");
  is(loose ? loose.under.join("/") : "", "uncategorized",
    "a pathless session is under the catch-all and not under the last group");
}

// 5. NOTHING BUT PATHLESS SESSIONS. No headings at all then, and the rows show
//    their whole label, since there is nothing above them saying where they
//    are.
{
  const list = sessions(["scratch", "somewhere-else"]);
  const { rows, heads } = drawn(termGroupsHTML(list));
  is(heads.length, 0, "no headings when there is nothing to group");
  is(rows.every(r => r.under.length === 0), true, "the rows are at the top level");
  is(rows.map(r => r.shown).join(","), "scratch,somewhere-else",
    "and each says its whole label");
}

// 6. ONE MEMBER ALL THE WAY DOWN. A chain of levels each holding only the next is one heading, named by the whole
//    chain, with the row inside it. Never zero headings, and never one per level.
{
  const list = sessions(["claude/atrium/rnd/rnd-card:main"]);
  const { rows, heads } = checkNesting(list, "a single chain of three levels");
  is(heads.map(h => h.name).join(","), "claude/atrium/rnd/rnd-card", "a chain of one is one heading");
  is(heads[0].path, "claude/atrium/rnd/rnd-card", "keyed on the full merged path");
  is(heads[0].count, 1, "and counts the card under it");
  is(rows[0].under.join("/"), "claude/atrium/rnd/rnd-card", "and the row is inside it");
}

// 6b. A SPLIT KEEPS THE HEADING, and a fold on the merged path does not carry over to the split.
{
  const one = sessions(["claude/atrium/rnd:a"]);
  store.set("atrium.termfolded", JSON.stringify(["claude/atrium/rnd"]));
  is(drawn(termGroupsHTML(one)).rows.length, 0, "a fold on the merged path hides the whole chain");
  const two = sessions(["claude/atrium/rnd:a", "claude/atrium/x:b"]);
  const { heads, rows } = checkNesting(two, "a chain that split", { hidden: ["t0"] });
  is(heads.map(h => h.path).join(","), "claude/atrium,claude/atrium/rnd,claude/atrium/x",
    "the shared prefix keeps a heading and each branch its own");
  is(rows.map(r => r.id).join(","), "t1", "the new split starts expanded and the folded branch stays folded");
  store.delete("atrium.termfolded");
}

// 7. A CARD NAMES ITS ROOM ONLY WHEN THERE IS MORE THAN ONE. The hub tags a
//    card id `room~id` exactly while a second room is attached (see the hub's
//    tagFor / splitTag and `roomOf`), so the room chip must appear on a tagged
//    id and vanish on a bare one. This is the whole feature: the operator could not tell
//    an room-e card from an room-g one, and the tag is the only per-card room signal.
{
  is(roomOf("claude-room-g~01a0-beef"), "claude-room-g", "roomOf reads the tag off a tagged id");
  is(roomOf("01a0-beef"), "", "roomOf answers empty for a bare id");

  const tagged = termRoomChip({ id: "claude-room-g~01a0-beef" });
  if (!/class="chip room"/.test(tagged) || !tagged.includes("claude-room-g")) {
    fail(`a tagged card's row does not badge its room: ${JSON.stringify(tagged)}`);
  }
  is(termRoomChip({ id: "01a0-beef" }), "", "a bare card's row shows no room badge");
}

if (bad) {
  console.error(`${bad} assertion(s) failed. The strip draws rows under headings they are ` +
    `not in, which is what the indent and the guide line down the left say they are.`);
  process.exit(1);
}
console.log("the terminal strip nests what it draws.");
