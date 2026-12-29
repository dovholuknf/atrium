// The switcher's invariants, checked against the real file. Two kinds of failure are invisible:
//
//   - The keystroke. A browser that refuses `preventDefault` says nothing.
//   - The claim. A popped-out window that moves to another card has to hand the old one back. Claims are fifteen second
//     heartbeats, so getting this wrong heals itself and shows only as a flicker.
const fs = require("fs");

const html = fs.readFileSync(process.argv[2], "utf8");
let bad = 0;

function fail(msg) {
  console.error("FAIL: " + msg);
  bad++;
}

// The whole feature is optional in the sense that a file without it should not
// fail this check. Everything below is guarded on the switcher existing.
if (!/function openSwitcher\(/.test(html)) {
  console.log("no switcher in this board, so there is nothing to check.");
  process.exit(0);
}

// Rule 1: the hotkey listens in the capture phase and stops there. `preventDefault` is for the browser.
// `stopPropagation` is for xterm, which would send a control character to the runner, and capture puts this ahead of
// it.
const hookAt = html.indexOf("if (comboOf(e) !== switchKey() || !flagOn(\"switcher\")) return;");
if (hookAt < 0) {
  fail("nothing compares a keystroke against `switchKey()`. Either the hotkey is gone, or " +
    "it is matching a hardcoded key, which is the one thing this feature may not do: the " +
    "default has to be rebindable because which key a browser keeps differs per browser.");
} else {
  const handler = html.slice(hookAt - 400, hookAt + 400);
  if (!/e\.preventDefault\(\)/.test(handler) || !/e\.stopPropagation\(\)/.test(handler)) {
    fail("the switcher hotkey does not both preventDefault and stopPropagation. Without the " +
      "second one xterm sees the keystroke too, so opening the switcher also types a control " +
      "character into a running session.");
  }
  if (!/\}, true\);/.test(html.slice(hookAt, hookAt + 600))) {
    fail("the switcher hotkey is not registered in the capture phase. xterm's own listener is " +
      "on the terminal's textarea, which is the event target, so a bubble-phase listener " +
      "arrives after the runner already got the keystroke.");
  }
}

// Rule 2: ctrl-k is not the default, because it is readline's kill-line. It can still be bound by hand.
// The default may be one string or a platform ternary, and every string it can yield is checked.
const def = /const SWITCH_KEY_DEFAULT = ([^;\n]+);/.exec(html);
const defKeys = def ? [...def[1].matchAll(/"([^"]+)"/g)].map((m) => m[1]) : [];
if (!def || !defKeys.length) {
  fail("there is no SWITCH_KEY_DEFAULT. The binding is a setting with a default, not a constant.");
} else if (defKeys.includes("ctrl+KeyK")) {
  fail("ctrl-k is the default binding. It is readline's kill-line, so this takes a keystroke " +
    "away from every session on the board. Leave it as something to opt into.");
}

// Rule 3: moving a popped-out window hands the old card back. The board believes a card is popped out until its claim
// goes quiet, and would refuse to attach to a card nothing is showing.
const swAt = html.indexOf("async function soloSwitch(");
if (swAt < 0) {
  fail("there is no soloSwitch. A popped-out window IS one card, so switching inside one is " +
    "the half of this feature that is not just a list.");
} else {
  const body = html.slice(swAt, swAt + 2400);
  // The claim goes through soloClaim, the one place that adds the window's mute state.
  if (!/type: "solo-release"/.test(body) || !/soloClaim\(id\)/.test(body)) {
    fail("soloSwitch does not both release the old claim and claim the new card. Skipping the " +
      "release leaves the board believing a card is popped out in a window that has moved on.");
  }
  // `reopenByName` looks for `atrium-term-<id>`, so a window showing a card under another card's name is opened a
  // second time.
  if (!/window\.name = "atrium-term-"/.test(body)) {
    fail("soloSwitch does not rename the window. The board finds windows it did not open by " +
      "`atrium-term-<id>`, so a stale name means it opens a second window on a card this one " +
      "is already showing.");
  }
  if (!/poppedOut\(id\)/.test(body)) {
    fail("soloSwitch does not refuse a card that already has a window. Two views onto one " +
      "terminal both taking input is the situation docs/terminal/supervision-design.md says nothing " +
      "arbitrates, and the board refuses it in attachTask for the same reason.");
  }
}

// Rule 4: a solo window writes down the other windows' claims, because rule 3's refusal needs that ledger. It must
// never count its own claim, or it refuses to leave the card it is on.
const soloBranch = html.slice(html.indexOf("if (termOnly()) {"),
  html.indexOf("if (termOnly()) {") + 900);
// By bare id, so a claim under the other room-tag spelling is still its own.
if (!/!sameCard\(m\.task, soloID\)/.test(soloBranch)) {
  fail("a popped-out window does not record other windows' claims, or does not exclude its " +
    "own. Without the ledger soloSwitch cannot tell that a card already has a window; without " +
    "the exclusion it decides it cannot leave the card it is on.");
}

// Rule 5: the board lets go of a card another window claims. A window that switches can arrive at a card the board is
// showing.
const claimAt = html.indexOf('if (m.type === "solo-claim" && m.task)');
if (claimAt < 0) {
  fail("the board no longer records claims at all.");
// By bare id: a raw compare misses the claim once a room-set change retags the pane.
} else if (!/sameCard\(termTask\.id, m\.task\)/.test(html.slice(claimAt, claimAt + 1400))) {
  fail("the board does not release the pane when another window claims the card it is " +
    "showing. That is two views onto one terminal, which is what every other path here " +
    "refuses.");
}

// Rule 6: it forgets the window handle on a release. A handle from `window.open` outlives the claim, so the board would
// go on refusing to attach to a card that window no longer shows.
const relAt = html.indexOf('if (m.type === "solo-release" && m.task)');
if (relAt < 0 || !/popOuts\.delete\(m\.task\)/.test(html.slice(relAt, relAt + 700))) {
  fail("a release does not drop the window handle. `poppedOut` answers from the handle as well " +
    "as the claim, so the board keeps refusing to attach to a card whose window has moved on.");
}

// Rule 7: clicking outside closes unguarded dialogs. Coordinates are checked against the rectangle, because backdrop
// and padding can both report the dialog as the event target. Guarded dialogs stay open to preserve unsaved edits.
const lightAt = html.indexOf("if (inside) return;");
if (lightAt < 0) {
  fail("no dialog light-dismisses on a click outside it. The switcher is opened by reflex and " +
    "has to be leavable by reflex, and the rule is set for every dialog at once or it is set " +
    "for none.");
} else {
  const body = html.slice(lightAt - 800, lightAt + 80);
  if (!/getBoundingClientRect\(\)/.test(body)) {
    fail("light-dismiss decides inside from outside without the dialog's rectangle. The " +
      "backdrop of a modal belongs to the dialog element, so a click on the dialog's own " +
      "padded edge reports the dialog as its target and closes a dialog the pointer was in.");
  }
  if (!/hasAttribute\("data-guard"\)/.test(body)) {
    fail("light-dismiss does not exempt `data-guard` dialogs. Those hold edits that are only " +
      "kept when you press save, so closing one on a click outside is a way to throw work " +
      "away by twitching.");
  }
}

// ── and then the pure functions, run ───────────────────────────────
//
// Lifted by matching a top-level `function` up to the first `}` in the first column.
function lift(name) {
  const re = new RegExp("^function " + name + "\\([\\s\\S]*?^}", "m");
  const m = re.exec(html);
  return m ? m[0] : "";
}
const COMBO_TABLE = /^const COMBO_NAMES = \{[\s\S]*?^\};/m.exec(html);
const FORGE_TABLE = /^const FORGE_HOST_LABELS = \{.*\};/m.exec(html);
const src = [COMBO_TABLE ? COMBO_TABLE[0] : "", FORGE_TABLE ? FORGE_TABLE[0] : "", lift("forgeHostLabel"), lift("comboOf"), lift("comboName"),
  lift("swSubseq"), lift("swFuzzy"), lift("isCardHomePath"), lift("repoNameOf"), lift("terminalLabel"), lift("swScore"), lift("swReal"), lift("switcherRows")];
if (src.some(s => !s)) {
  fail("comboOf, comboName, swSubseq, terminalLabel or swScore could not be lifted out of the " +
    "page, so what they actually do went unchecked. They are top-level functions on purpose.");
} else {
  const run = new Function(src.join("\n") +
    "\nreturn { comboOf, comboName, swSubseq, swScore, swReal, switcherRows };")();
  const key = (code, mods) => Object.assign({ code }, mods || {});
  const says = (got, want, why) => { if (got !== want) fail(why + " got `" + got + "`, wanted `" + want + "`"); };

  // The default has to be what the default string says, or the binding shipped
  // is not the binding documented.
  says(run.comboOf(key("KeyK", { ctrlKey: true, shiftKey: true })), "ctrl+shift+KeyK",
    "ctrl-shift-k does not produce the stored form of the default binding.");
  // Shift is part of the identity, or ctrl-k and ctrl-shift-k are one binding.
  says(run.comboOf(key("KeyK", { ctrlKey: true })), "ctrl+KeyK",
    "ctrl-k and ctrl-shift-k are not told apart.");
  // A modifier going down on its own is not a binding. Without this the
  // capture field binds `ctrl` the instant it is held.
  says(run.comboOf(key("ControlLeft", { ctrlKey: true })), "",
    "a bare modifier counts as a keystroke.");
  says(run.comboName("ctrl+shift+KeyK"), "ctrl-shift-k",
    "the default binding is not spelled out the way the settings dialog says it.");
  says(run.comboName("alt+Slash"), "alt-/",
    "a punctuation key is named by its code rather than by its character.");
  // The last resort of the filter, and the reason `atsw` finds a session
  // called `atrium:switcher`.
  says(run.swSubseq("atrium:switcher", "atsw"), true, "a subsequence does not match.");
  says(run.swSubseq("atrium:switcher", "zq"), false, "a subsequence matches something absent.");
  says(run.swSubseq("atrium", "muirta"), false, "a subsequence matches out of order.");

  // And the ranking. A session is named out of its own path, so the part of the path it is called by must rank above
  // the part it sits under: `atrium` is this card, and also three segments of every worktree on the machine.
  const named = {
    worktree: "D:/worktrees/github/dovholuknf/atrium/switcher",
    repo: "atrium", branch: "switcher", tags: ["board", "ui"]
  };
  const buried = { worktree: "D:/atrium/one/two/three", display_title: "three", tags: [] };
  const tagged = { worktree: "D:/elsewhere/a/b/c", display_title: "c", tags: ["atrium"] };
  if (!(run.swScore(named, "atrium") > run.swScore(buried, "atrium"))) {
    fail("a card CALLED atrium does not outrank one that merely lives under a directory of " +
      "that name. Every worktree here shares its leading segments, so a filter that scores " +
      "those the same sorts by nothing.");
  }
  if (!(run.swScore(tagged, "atrium") > run.swScore(buried, "atrium"))) {
    fail("a tag counts for no more than an incidental path match. A tag is what the operator " +
      "typed on purpose, and it is the only field on a card nothing else derives.");
  }
  // Every term has to match something, which is what makes typing more letters
  // narrow rather than widen.
  if (run.swScore(named, "atrium zzzz") >= 0) {
    fail("a card survives a term that matches nothing about it, so adding a word widens the " +
      "list instead of narrowing it.");
  }
  if (run.swScore(named, "atrium board") < 0) {
    fail("a card is excluded when one term matches its name and another matches its tags. " +
      "Terms are meant to be able to come from different fields.");
  }
  const spread = { worktree: "D:/worktrees/github/dovholuknf/atrium/f-git-modes-form", display_repo: "atrium",
    host: "github", org: "dovholuknf", branch: "claude/f-git-modes-form", display_title: "f-git-modes-form", tags: [] };
  if (run.swScore(spread, "mint") >= 0) {
    fail("a subsequence matches across the title and the owner/repo label, so `mint` lists unrelated cards.");
  }
  if (run.swScore(named, "atsw") < 0) {
    fail("an abbreviation like `atsw` no longer finds `atrium:switcher`.");
  }
  // A done card named for the query is listed and first, among many live cards that only sit under a path of that name.
  const rowsOf = (query, tasks, gone) => new Function("swQuery", "swTasks", "swGone", "swRecent", "swHere", "bareId",
    "cardActivityCmp", "isWaiting", "SWITCH_DEAD_KEEP", "swScore", "swReal", "terminalLabel", "cardIdleSeconds",
    "return (" + lift("switcherRows").replace(/^function switcherRows/, "function") + ")();")(
    query, tasks, gone, () => [], () => "", (id) => id, () => 0, () => false, 20, run.swScore, run.swReal, (t) => t.alias || "",
    (t) => t.idle || 0);
  const crowd = Array.from({ length: 60 }, (_, i) => ({ id: "l" + i, supervised: true, display_title: "w" + i,
    worktree: "D:/worktrees/github/x/w" + i, tags: [] }));
  const audit = { id: "done1", supervised: false, display_title: "github-audit", worktree: "D:/x/audit", tags: [] };
  const found = rowsOf("github", crowd, [audit]);
  if (found[0] !== audit) {
    fail("a done card whose name matches the query is cut or ranked under live cards that match only on the path.");
  }
  const olds = Array.from({ length: 12 }, (_, i) => ({ id: "o" + i, supervised: false, status: "done", idle: 9e6,
    display_title: "audit-" + i, worktree: "D:/x/o" + i, tags: [] }));
  const live = { id: "gh", supervised: true, status: "needs-input", idle: 5, display_title: "GitHub audit: issues",
    alias: "github-audit", worktree: "D:/x/gh", tags: [] };
  if (rowsOf("audit", [live], olds)[0] !== live) {
    fail("an archived card with a prefix match outranks a live card with a whole-word name match.");
  }
  // Nothing typed scores everything the same, which is what leaves the recents
  // order in charge of the list you see first.
  says(run.swScore(named, ""), 0, "an empty query scores a card as though something was typed.");
}

if (bad) {
  console.error(`\n${bad} switcher invariant(s) broken. Each one is silent in the browser it ` +
    `was written in, which is why it is checked here.`);
  process.exit(1);
}
console.log("the switcher invariants hold.");
