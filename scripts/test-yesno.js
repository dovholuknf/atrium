// Which open questions get Yes and No buttons on the phone (m/js/answers.js `yesNo`).
const fs = require("fs");
const path = require("path");
global.window = { mUtil: {}, mMd: {} };
global.document = {};
eval(fs.readFileSync(path.join(__dirname, "../internal/api/web/m/js/answers.js"), "utf8"));
const yesNo = window.mAnswers.yesNo;
const cases = [
  ["Ship this fix without the Experimental switch (recommended)?", true],
  ["Delete the 25 branches marked delete (recommended)?", true],
  ["Rename to x.yml (recommended)?", true],
  ["Should we ship it?", true],
  ["Is it `a or b` (recommended)?", true],
  ["(a) squash (recommended) or (b) rebase?", false],
  ["Which room, sg3 or m1mini?", false],
  ["Should we squash or rebase?", false],
  ["Which room", false],
  ["Which name goes in the title?", false],
];
let bad = 0;
for (const [q, want] of cases) if (yesNo(q) !== want) { console.error("FAIL: " + q + " want " + want); bad++; }
const opts = [
  ['Which mock: (a) A, "two lines", live at http://x/m (recommended) or (b) B, the second?', ["A, \"two lines\", live at http://x/m", "B, the second"]],
  ["(a) squash (recommended), or (b) rebase?", ["squash", "rebase"]],
  ["(a) color or (b) size?", ["color", "size"]],
];
for (const [q, want] of opts) {
  const got = window.mAnswers.options(q).map(o => o.v);
  if (got.join("|") !== want.join("|")) { console.error("FAIL options: " + q + " got " + got.join("|")); bad++; }
}
process.exit(bad ? 1 : 0);
