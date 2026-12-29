// The permissions queue at phone width. The markup stays valid with every one of these broken, and what breaks is which
// button a thumb lands on, so the shape of the code is checked here.
const fs = require("fs");

const html = fs.readFileSync(process.argv[2], "utf8");
let bad = 0;

function fail(msg) {
  console.error("FAIL: " + msg);
  bad++;
}

// The phone block, as text, so the rules below can ask what is in it.
let phone = "";
for (let at = html.indexOf("@media (max-width: 480px)"); at >= 0; at = html.indexOf("@media (max-width: 480px)", at + 1)) {
  phone += html.slice(at, html.indexOf("\n  }", at)) + "\n";
}
if (!phone) {
  fail("there is no `@media (max-width: 480px)` block. The phone layout is the " +
    "whole of backlog item 11 and it lives in one block.");
}

// Rule 1: the question above the answer. The 900px block puts the buttons first, for a popped-out window. On a phone
// that would put `approve once` above the command it approves.
if (!/\.row\.perm \.who \{[^}]*order:\s*1/.test(phone) ||
    !/\.row\.perm \.actions \{[^}]*order:\s*2/.test(phone)) {
  fail("the phone block does not put `.row.perm .who` at order 1 and `.actions` at " +
    "order 2. Without both, the 900px block's order wins and the four decision " +
    "buttons sit ABOVE the command they decide on.");
}

// Rule 2: a thumb needs 44 pixels, and padding alone does not get there.
for (const sel of [".row.perm .actions button", ".row.perm .hints button"]) {
  const re = new RegExp(sel.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "\\s*\\{[^}]*min-height:\\s*44px");
  if (!re.test(phone)) {
    fail(`\`${sel}\` has no \`min-height: 44px\` in the phone block. It came out at ` +
      `42 and 37 pixels on padding alone.`);
  }
}

// Rule 3: the command box is sized where it is drawn. `autosize` sets height from `scrollHeight`, and a detached
// element reports zero. `permCard` builds a detached card, so autosizing there clips every command.
const cardAt = html.indexOf("function permCard(");
const cardEnd = html.indexOf("\nasync function renderPerms", cardAt);
const card = cardAt < 0 ? "" : html.slice(cardAt, cardEnd);
if (/^\s*autosize\(cmd\);\s*$/m.test(card)) {
  fail("permCard autosizes the command box itself. The card is still detached " +
    "there, so scrollHeight is 0 and it writes `height: 2px` inline, which " +
    "nothing later overrides. Size it from `sizeCommands` once it is in the " +
    "document.");
}
if (!/function sizeCommands\(\)/.test(html)) {
  fail("there is no `sizeCommands`. Something has to grow the command boxes once " +
    "they are in the document, or every command is clipped to two lines.");
}
// Three callers: a card that was just added, a card added while the view was hidden, and a window that changed width.
// Anchored on the declaration, because `switchView` and `renderPerms` are called from a dozen places. The call is
// looked for in the body, up to the closing brace at column 0.
for (const [caller, why] of [
  ["async function renderPerms(", "a newly added card is never measured"],
  ["function switchView(", "a card built while the perms view was hidden stays " +
    "clipped, because hidden measures as zero exactly like detached"]
]) {
  const from = html.indexOf(caller);
  const end = from < 0 ? -1 : html.indexOf("\n}", from);
  if (from < 0 || end < 0 || !html.slice(from, end).includes("sizeCommands()")) {
    fail(`\`sizeCommands\` is not called from \`${caller}\`, so ${why}.`);
  }
}
// The resize listener by its own line. Eight files listen for resize, and the
// first in load order is never this one.
if (!/addEventListener\("resize",[^\n]*sizeCommands/.test(html)) {
  fail("`sizeCommands` is not called from `addEventListener(\"resize\"`, so " +
    "rotating a phone rewraps every command and nothing resizes the box.");
}

// Rule 4: the announcements do not bury the queue. At 390 pixels a toast carrying a command stands about 194px tall, so
// three cover most of the screen.
if (!/function toastCap\(\) \{ return innerWidth <= PHONE \? 1 : 3; \}/.test(html)) {
  fail("the toast stack is not capped to one at phone width. Three toasts at 390 " +
    "pixels cover 69% of the screen, and what they cover is the queue they are " +
    "telling you about.");
}
if (!/-webkit-line-clamp/.test(phone)) {
  fail("the phone block does not clamp the toast body. A command wraps to five " +
    "lines at this width, which is what made one toast 194px tall.");
}

// Rule 5: one phone width, declared twice, and the two agree. A media query cannot read a constant.
const constAt = /const PHONE = (\d+);/.exec(html);
if (!constAt) {
  fail("there is no `const PHONE = <n>;` in the board's script.");
} else if (constAt[1] !== "480") {
  fail(`\`PHONE\` is ${constAt[1]} and the media query is 480. They have to be the ` +
    `same number, or the script's phone rules apply at a width where the CSS ` +
    `phone rules do not.`);
}

// Rule 6: a toast does not talk over the row it is about.
//
// Three-valued, because a missing row is not an absent row: on the first poll after a reload there is no list yet, and
// reading that as "not on screen" toasts the card you are looking at.
if (!/function permShowing\(id\)/.test(html)) {
  fail("there is no `permShowing`. Without it the nag toasts a request whose own " +
    "row is already on screen.");
}
if (!/return "unknown"/.test(html) || !/if \(showing === "unknown"\) return;/.test(html)) {
  fail("`permShowing` is not three-valued, or nag does not skip the undecidable " +
    "tick. On the first poll after a reload the list has not rendered, and " +
    "answering `off-screen` there puts a toast over the card you are reading.");
}
// The slot has to be claimed AFTER the question is asked. Claiming it first and
// then bailing spends the minute's one alert on a tick that raised nothing.
const nagAt = html.indexOf("function nag(perms)");
const nagBody = nagAt < 0 ? "" : html.slice(nagAt, nagAt + 3000);
if (nagBody.indexOf("permShowing(p.id)") > nagBody.indexOf("nagged[p.id] = slot")) {
  fail("nag claims the slot before asking `permShowing`. An undecidable tick then " +
    "spends the minute's one alert on nothing at all.");
}

// Rule 7: the service worker's last resort exists. Pressing approve on a notification whose request is already answered
// raises a "too late" notification and then retires it by tag.
const sw = fs.readFileSync(process.argv[3], "utf8");
for (const name of (sw.match(/\bawait (\w+)\(/g) || []).map(m => m.slice(6, -1))) {
  if (["sleep", "fetch"].includes(name)) continue;
  if (!new RegExp(`function ${name}\\b`).test(sw)) {
    fail(`sw.js awaits \`${name}()\` and never defines it. In a service worker ` +
      `that is a ReferenceError nobody sees, on a path that only runs when ` +
      `something has already gone wrong.`);
  }
}

// Rule 8: the auto switch is never a blank pill. At narrow width the header's global-auto toggle cannot fit its full
// phrase, so both `::after` labels must give a word that says whether it is on.
if (/\.gauto\s*\{[^}]*font-size:\s*0/.test(html)) {
  if (!/\.gauto::after\s*\{[^}]*content:/.test(html) ||
      !/\.gauto\.on::after\s*\{[^}]*content:/.test(html)) {
    fail("the narrow `.gauto` sets `font-size: 0` but leaves no `::after` label for " +
      "each state. That is the empty pill: a dot with no word for what the control " +
      "is or whether it is on. Give `.gauto::after` and `.gauto.on::after` a content.");
  }
}

if (bad) {
  console.error(`\n${bad} phone invariant${bad === 1 ? "" : "s"} broken.`);
  process.exit(1);
}
console.log("the phone invariants hold.");
