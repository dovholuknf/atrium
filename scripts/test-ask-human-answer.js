// An open ask stays in the queue through a prompt from atrium or a peer, and leaves when the operator answers.
const { boardScript } = require("./board-source.js");
const page = boardScript();

function liftFn(name) {
  const at = page.search(new RegExp(`function ${name}\\(`));
  if (at < 0) { console.error(`FAIL: the board has no ${name}`); process.exit(1); }
  let depth = 0, seen = false;
  for (let i = at; i < page.length; i++) {
    if (page[i] === "{") { depth++; seen = true; }
    else if (page[i] === "}") { depth--; if (seen && depth === 0) return page.slice(at, i + 1); }
  }
  console.error(`FAIL: ${name}'s braces do not close`);
  process.exit(1);
}

const yqCardAsk = new Function(`
  ${liftFn("yqMs")}
  ${liftFn("yqAskHandled")}
  ${liftFn("yqPages")}
  ${liftFn("yqCardAsk")}
  return yqCardAsk;
`)();

const base = { id: "c1", title: "card", ask: "sign this", ask_verb: "sign", ask_at: "2026-12-09T17:38:22.994Z" };
const cases = [
  ["open ask, nothing since", base, true],
  ["atrium nudge after the ask", { ...base, prompted_at: "2026-12-09T17:38:26.161Z" }, true],
  ["operator answered after the ask", { ...base, prompted_at: "2026-12-09T17:38:26.161Z", human_at: "2026-12-09T17:40:00Z" }, false],
  ["operator touched before the ask", { ...base, human_at: "2026-12-09T17:00:00Z" }, true],
];
let bad = 0;
for (const [name, t, want] of cases) {
  const got = !!yqCardAsk(t, [t]);
  if (got !== want) { console.error(`FAIL: ${name}: queued ${got}, want ${want}`); bad++; }
}
if (bad) process.exit(1);
console.log("ask human answer ok");
