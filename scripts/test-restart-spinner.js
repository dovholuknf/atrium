// An open terminal must never be left showing "atrium is restarting" once its socket is back.
const fs = require("fs");
const web = __dirname + "/../internal/api/web/js/";
const term = fs.readFileSync(web + "terminal.js", "utf8");
const links = fs.readFileSync(web + "terminal-links.js", "utf8");
let bad = 0;
function is(got, want, what) {
  if (got !== want) { console.error(`FAIL: ${what}: expected ${want}, got ${got}`); bad++; }
}

const fn = term.match(/function armRestart\(why\) \{[\s\S]*?\n\}\n/);
if (!fn) { console.error("FAIL: armRestart not found"); process.exit(1); }
function arm(readyState) {
  const waits = [];
  const run = new Function("waits", "readyState",
    `let restartAt = 0; const soloBus = null;
     let term = { write() {} }; let termTask = { id: "c1" };
     let termSock = readyState === null ? null : { readyState };
     const termWait = s => waits.push(s); const waitName = () => "x";
     ${fn[0]}
     return armRestart;`);
  run(waits, readyState)("deploy");
  return waits.length;
}
is(arm(1), 0, "a late going-down leaves an open socket's pane without the spinner");
is(arm(0), 1, "a connecting socket still shows the wait");
is(arm(3), 1, "a closed socket still shows the wait");
is(arm(null), 1, "no socket still shows the wait");

const at = links.indexOf("if (within && !(await daemonAnswers()))");
const after = links.slice(at, links.indexOf("termWait(\"atrium is restarting", at));
is(/termSock !== sock/.test(after), true, "the close handler rechecks its socket after waiting on the daemon");
if (bad) process.exit(1);
console.log("ok");
