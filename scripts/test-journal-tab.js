// The Journal tab of the tray, in a real browser against a mock daemon: hidden with the flag off, drawn with it on, the
// 07:30 prompt, and the one-click park. Skips when Playwright or its browser is not installed.
//   JOURNAL_SHOTS=dir   writes the PNG there
const http = require("http");
const fs = require("fs");
const path = require("path");
const { wholeBoard } = require("./board-source.js");

require("./lib/no-logon-probe.js");
let chromium;
try { ({ chromium } = require("@playwright/test")); } catch (e) {
  try { ({ chromium } = require("playwright")); } catch (e2) {
    console.log("playwright is not installed, so the journal tab check is skipped.");
    process.exit(0);
  }
}
let exe = "";
try { exe = chromium.executablePath(); } catch (e) {}
if (!exe || !fs.existsSync(exe)) { console.log("chromium is not installed, so the journal tab check is skipped."); process.exit(0); }

let bad = 0;
const fail = m => { console.error("FAIL: " + m); bad++; };
const HTML = wholeBoard();
const REPORT = {
  mode: "today",
  reports: {
    dovholuknf: "# dovholuknf, today (2026-12-27 to 2026-12-27)\n\n## Shipped\n\n- openziti-mc: mc plugin: shipped it\n\n## Waiting on you\n\n- ziti-dispatch: 22 open\n- Total: 22 open\n",
    openziti: "# openziti, today\n\n## Shipped\n\n- nothing\n",
  },
  park: [{ card: "t~old", name: "dotfiles: old", days: 5, group: "dovholuknf" }],
};
let flags = { journal: true };
const parked = [];
const sendJSON = (res, v) => { res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify(v)); };
const server = http.createServer((req, res) => {
  const url = req.url.split("?")[0];
  if (url === "/" || url === "/index.html") { res.writeHead(200, { "Content-Type": "text/html" }); res.end(HTML); return; }
  if (url.startsWith("/vendor/") || url.startsWith("/m/")) {
    const web = path.join(__dirname, "..", "internal", "api", "web"), file = path.join(web, url);
    if (!file.startsWith(web + path.sep)) { res.writeHead(404); res.end(""); return; }
    return fs.readFile(file, (e, b) => {
      if (e) { res.writeHead(404); res.end(""); return; }
      res.writeHead(200, { "Content-Type": url.endsWith(".css") ? "text/css" : "application/javascript" }); res.end(b);
    });
  }
  req.on("data", () => {});
  req.on("end", () => {
    if (url === "/v1/flags") return sendJSON(res, { flags, set: true });
    if (url === "/v1/tasks") return sendJSON(res, { tasks: [] });
    if (url === "/_hub/journal") return sendJSON(res, REPORT);
    const m = /^\/v1\/tasks\/([^/]+)\/park$/.exec(url);
    if (m && req.method === "POST") { parked.push(decodeURIComponent(m[1])); return sendJSON(res, {}); }
    if (url.startsWith("/v1/events")) return;
    sendJSON(res, {});
  });
});

(async () => {
  await new Promise(r => server.listen(0, "127.0.0.1", r));
  const base = "http://127.0.0.1:" + server.address().port + "/";
  const shortTmp = fs.mkdtempSync(path.join(fs.existsSync("/tmp") ? "/tmp" : require("os").tmpdir(), "jr-"));
  process.on("exit", () => { try { fs.rmSync(shortTmp, { recursive: true, force: true }); } catch (e) {} });
  const browser = await chromium.launch({ executablePath: exe, env: { ...process.env, TMPDIR: shortTmp } });
  const p = await (await browser.newContext({ viewport: { width: 1300, height: 800 } })).newPage();
  p.on("pageerror", e => fail("page error: " + e));
  try {
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openToastLog === "function" && typeof flagOn === "function" && flagOn("journal"));
    await p.evaluate(() => { journalFlag(); openToastLog(); });
    if (await p.locator("#toastlog-journal:visible").count() !== 1) fail("the journal button is not in the tray with the flag on");
    await p.evaluate(() => { localStorage.removeItem("atrium.journal.asked"); });
    await p.click("#toastlog-journal");
    await p.waitForSelector("#journal-panel .jr-h");
    const text = await p.innerText("#journal-panel");
    for (const want of ["Shipped", "ziti-dispatch: 22 open", "Park now", "dotfiles: old, quiet 5 days"]) {
      if (!text.includes(want)) fail("the journal panel lacks " + want + ": " + text);
    }
    if (await p.locator("#toastlog-list:visible").count()) fail("the notifications list should hide behind the journal tab");
    if (process.env.JOURNAL_SHOTS) { await p.waitForTimeout(300); await p.screenshot({ path: process.env.JOURNAL_SHOTS + "/journal-tab.png" }); }
    await p.click('#journal-panel [data-group="openziti"]');
    if (!(await p.innerText("#journal-panel")).includes("openziti, today")) fail("the openziti tab did not show its report");
    await p.click('#journal-panel [data-group="dovholuknf"]');
    await p.click("#journal-panel [data-park]");
    await p.waitForFunction(() => true);
    await p.waitForTimeout(300);
    if (parked.join() !== "t~old") fail("park did not post for the card: " + parked.join());
    await p.click("#toastlog-journal");
    if (await p.locator("#toastlog-list:visible").count() !== 1) fail("the second click did not bring the list back");
    flags = { journal: false };
    await p.evaluate(() => { flagsHub = {}; flagsApply(); });
    if (await p.locator("#toastlog-journal:visible").count()) fail("the journal button stays with the flag off");
  } catch (e) { fail(String(e)); }
  await browser.close();
  server.close();
  console.log(bad ? "journal tab: FAILED" : "journal tab: ok");
  process.exit(bad ? 1 : 0);
})();
