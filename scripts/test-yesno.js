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
  // The question first and its context after it.
  ["Point your agent instructions at agent-ubuntu instead of agentwsl (recommended)? agent-ubuntu is the WSL room. A yes changes `$DOTFILES\\claude\\agentwsl.md` or nothing. Report: `D:\\git\\atrium\\survey-1230.md`", true],
  ["**Ship it?** It is ready. One or two notes follow.", true],
  ["Ship it? (recommended) It is ready.", true],
  ["The build is green. Ship v1.2.3 now?", true],
  ["Which room? The two are sg3 and m1mini.", false],
  ["The build broke. Which commit do I revert?", false],
  ["Ship it? Or wait for the review?", false],
  ["(a) squash or (b) rebase? A squash loses the history.", false],
  ["See https://x/y?a=b for the plan.", false],
];
let bad = 0;
for (const [q, want] of cases) if (yesNo(q) !== want) { console.error("FAIL: " + q + " want " + want); bad++; }
const opts = [
  ['Which mock: (a) A, "two lines", live at http://x/m (recommended) or (b) B, the second?', ["A, \"two lines\", live at http://x/m", "B, the second"]],
  ["(a) squash (recommended), or (b) rebase?", ["squash", "rebase"]],
  ["(a) color or (b) size?", ["color", "size"]],
  ["(a) squash or (b) rebase? A squash loses the history.", ["squash", "rebase"]],
];
for (const [q, want] of opts) {
  const got = window.mAnswers.options(q).map(o => o.v);
  if (got.join("|") !== want.join("|")) { console.error("FAIL options: " + q + " got " + got.join("|")); bad++; }
}
process.exit(bad ? 1 : 0);
