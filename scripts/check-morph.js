// The reconciler's preconditions. `setHTML` matches rows by key, and a row with no key is destroyed and rebuilt, which
// loses the scroll, the selection and the focus. Nothing complains when a `data-id` goes missing, so it is checked
// here.
//
// There is no browser here, so what is checked is the shape of the code.
const fs = require("fs");

const html = fs.readFileSync(process.argv[2], "utf8");
let bad = 0;

function fail(msg) {
  console.error("FAIL: " + msg);
  bad++;
}

// The one script block, so a `data-id` written into a CSS rule or a comment
// elsewhere in the file cannot satisfy a rule below.
const script = html.slice(html.indexOf("\n<script>\n"), html.lastIndexOf("\n</script>\n"));

// Rule 1: `setHTML` reconciles, it does not swap. Every list on the board paints through it.
const setHTML = script.slice(script.indexOf("function setHTML(el, html) {"),
  script.indexOf("function morphChildren("));
if (!setHTML) {
  fail("setHTML or morphChildren is gone. The board paints through setHTML and " +
    "setHTML reconciles through morphChildren.");
} else {
  if (!/morphChildren\(el, shadow\)/.test(setHTML)) {
    fail("setHTML does not reconcile against a parsed copy. If it assigns innerHTML " +
      "on the target, every scroll position, selection and focus under it dies on " +
      "every event.");
  }
  if (/\bel\.innerHTML\s*=/.test(setHTML)) {
    fail("setHTML assigns el.innerHTML. That destroys every node under the element, " +
      "which is the bug this function exists to not have.");
  }
}

// Rule 2: the reconciler compares before it writes. The age on a card changes every second, so writing every matched
// row would destroy the selection.
const morphNode = script.slice(script.indexOf("function morphNode(mine, want) {"),
  script.indexOf("function morphAttrs("));
if (!/mine\.nodeValue === want\.nodeValue\) return false/.test(morphNode)) {
  fail("morphNode writes text without comparing it first. Ages tick every second, " +
    "so an unconditional write kills the selection on the card being read.");
}
if (!/mine\.getAttribute\(a\.name\) === a\.value\) continue/.test(script)) {
  fail("morphAttrs writes attributes without comparing them first. Setting `class` " +
    "to the value it already has restarts the element's CSS transitions, which is " +
    "the flicker.");
}

// Rule 3: every row that gets reconciled carries a key. Checked in the function that draws the row.
const keyed = [
  ["cardHTML", "a board card"],
  ["stackRow", "a stack row"],
  // `termRow` draws the row, not `renderTermList`.
  ["termRow", "a terminal switcher row"],
];
// The whole function, so where the key sits in it does not matter. It ends at the next top-level declaration.
// Overshooting can only make a present key more likely to be found.
function bodyOf(name) {
  const at = script.indexOf("function " + name + "(");
  const start = at >= 0 ? at : script.indexOf(name + "(");
  if (start < 0) return null;
  const next = script.indexOf("\nfunction ", start + 1);
  return script.slice(start, next < 0 ? script.length : next);
}

for (const [fn, what] of keyed) {
  const body = bodyOf(fn);
  if (body === null) { fail(`${fn} is gone, so ${what} cannot be checked.`); continue; }
  if (!/data-id="\$\{t\.id\}"/.test(body)) {
    fail(`${what} does not carry data-id, so it cannot be matched across a repaint ` +
      `and is destroyed and rebuilt on every event. See morphKey.`);
  }
}

// Rule 4: nothing wires listeners onto board nodes after a paint. A card already on the board is the same element after
// a repaint, so a second wiring pass would make every handler run twice. A per-node flag or a `dataset` marker makes
// one safe, and satisfies this.
const wiring = /querySelectorAll\(\s*["'`]#board[^)]*\)\s*\.forEach\([^)]*=>\s*\{[^]*?addEventListener/;
if (wiring.test(script) && !/__\w*Wired|dataset\.\w*wired/i.test(script)) {
  fail("something walks #board after a render and calls addEventListener with no " +
    "per-node guard. The board is reconciled, so a card that was already there comes " +
    "back with its listeners still attached and gets a second copy of every one. Mark " +
    "the node, or put the handler in the markup where it belongs.");
}

if (bad) {
  console.error(`${bad} reconciler invariant(s) broken.`);
  process.exit(1);
}
console.log("the reconciler's preconditions hold.");
