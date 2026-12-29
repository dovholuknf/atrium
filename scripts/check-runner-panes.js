// Check the runners page partitions against the real markup, without a browser.
//
// `splitIntoPanes` cuts at every `.r-section` that is a direct child of `#runners`. A heading nested one level deeper
// is not a pane boundary, and nothing about that is a syntax error.
//
// The `data-pane` label matters too: these headings carry a help bubble, so without the label the nav button would hold
// the whole tooltip.
const fs = require("fs");

const html = fs.readFileSync(process.argv[2], "utf8");

const start = html.indexOf('<div id="runners"');
if (start < 0) { console.error("no runners page"); process.exit(1); }

// Walk from the opening tag, tracking depth, to find its close.
let depth = 0;
let end = -1;
const tag = /<(\/?)div\b[^]*?>/g;
tag.lastIndex = start;
let m;
while ((m = tag.exec(html))) {
  depth += m[1] ? -1 : 1;
  if (depth === 0) { end = m.index; break; }
}
if (end < 0) { console.error("could not find the end of the runners page"); process.exit(1); }

const inner = html.slice(start, end).replace(/^<div id="runners"[^]*?>/, "");

// Direct children only, counted the same way the browser would resolve
// `:scope > .r-section`.
let d = 0;
const topLevel = [];
const tokens = inner.split(/(<div\b[^]*?>|<\/div>)/);
for (const t of tokens) {
  if (!t) continue;
  if (/^<div\b/.test(t)) {
    if (d === 0 && /class="[^"]*\br-section\b/.test(t)) {
      const label = /data-pane="([^"]*)"/.exec(t);
      topLevel.push(label ? label[1] : null);
    }
    // Self-closing div is not a thing in HTML, so every open has a close.
    d++;
  } else if (/^<\/div>/.test(t)) {
    d--;
  }
}

console.log("panes the runners page would build:");
topLevel.forEach(n => console.log("  - " + (n === null ? "(NO data-pane)" : n)));

let fail = false;
if (topLevel.length < 2) {
  console.error("\nFAIL: fewer than two top-level sections, so the nav would not build.");
  fail = true;
}
const unlabelled = topLevel.filter(n => !n).length;
if (unlabelled) {
  console.error("\nFAIL: " + unlabelled + " section(s) have no data-pane, so the nav button " +
    "would carry the help tooltip as its label.");
  fail = true;
}
const seen = new Set();
for (const n of topLevel) {
  if (n && seen.has(n)) {
    console.error("\nFAIL: two sections both call themselves '" + n + "'. The nav would " +
      "show two buttons that switch to the same pane.");
    fail = true;
  }
  seen.add(n);
}

// Every list the render code fills has to end up inside a pane, or it is drawn where nobody sees it.
const filled = ["harness-list", "fixture-list", "source-list",
  "recogniser-list", "action-list", "room-list", "dispatch-list"];
const missing = filled.filter(id => !inner.includes(`id="${id}"`));
if (missing.length) {
  console.error("\nFAIL: these are filled by renderRunners but are not on the page: " +
    missing.join(", "));
  fail = true;
}

if (fail) process.exit(1);
console.log("\nall " + filled.length + " runner lists are inside the page.");
console.log("the runners partition is sound.");
