// Renders the phone card list headless at 412x915 for each sort and each group choice, with the view menu open, and writes
// the PNGs to build.claude/phone-list/. Prints the card order and headings each one drew, so it can be read as well as seen.
//   NODE_PATH=<dir with playwright> node scripts/shoot-phone-list.js
const http = require("http"), fs = require("fs"), path = require("path");
let chromium;
try { ({ chromium } = require("@playwright/test")); } catch (e) {
  try { ({ chromium } = require("playwright")); } catch (e2) { console.log("playwright is not installed"); process.exit(0); }
}
const WEB = path.join(__dirname, "..", "internal", "api", "web");
const OUT = process.env.SHOTS || path.join(__dirname, "..", "build.claude", "phone-list");
fs.mkdirSync(OUT, { recursive: true });
const iso = m => new Date(Date.now() - m * 60000).toISOString();
const card = (id, o) => Object.assign({ id, display_title: id, status: "needs-input", runner: "claude", created_at: iso(500), last_activity_at: iso(100),
  tags: [], supervised: true, activity: {}, seen: {}, wait_seconds: 60, waiting_since: iso(10), why: "", worktree: "/home/u/git/github/openziti/" + id }, o || {});
const CARDS = [
  card("bravo", { created_at: iso(300), last_activity_at: iso(5), status: "running", activity: { what: "tool", tool: "Bash", seconds: 5 }, tags: ["today"], worktree: "/home/u/git/github/netfoundry/bravo" }),
  card("alpha", { created_at: iso(100), last_activity_at: iso(30), tags: ["today", "prs"] }),
  card("charlie", { created_at: iso(400), last_activity_at: iso(60 * 24 * 40), status: "done", supervised: false, tags: [] }),
  card("delta", { created_at: iso(200), last_activity_at: iso(60 * 30), tags: ["prs"], pinned: true, rank: 1 }),
  // Cards alpha launched, one of them with its own: the list nests them under alpha (`cardNest`), folded with a count.
  card("alpha-w1", { last_activity_at: iso(8), status: "running", spawned_by_id: "alpha", tags: ["origin:agent"] }),
  card("alpha-w2", { last_activity_at: iso(12), spawned_by_id: "alpha", tags: ["atrium:subagent"],
    seen: { answered: false, open_questions: ["which one?"], questions_at: iso(12) } }),
  // Coloured cards on two rooms, one with a cold cache, to check the row wears its terminal's theme and the room chip shows.
  card("sg4~zed", { theme: "dracula", last_activity_at: iso(3), worktree: "/home/u/git/github/openziti/zed", keepalive: { state: "on", warm_until: iso(30) } }),
  card("sg5~fern", { theme: "emerald-night", last_activity_at: iso(4), pinned: true, rank: 2, worktree: "/home/u/git/github/openziti/fern" }),
  card("sg4~gold", { theme: "aqua", last_activity_at: iso(6), worktree: "/home/u/git/github/openziti/gold", seen: { answered: false, open_questions: ["a?", "b?"], questions_at: iso(6) } }),
  card("alpha-w1-sub", { last_activity_at: iso(9), status: "running", spawned_by_id: "alpha-w1", tags: ["atrium:subagent"] })
];
const TYPES = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".png": "image/png", ".svg": "image/svg+xml", ".webmanifest": "application/manifest+json" };
const server = http.createServer((req, res) => {
  const p = new URL(req.url, "http://x").pathname;
  const json = o => { res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify(o)); };
  if (p === "/m" || p === "/m/") { res.writeHead(200, { "Content-Type": "text/html" }); return res.end(fs.readFileSync(path.join(WEB, "m", "index.html"))); }
  const f = path.join(WEB, p);
  if (!p.includes("..") && /^\/(m|js|css|vendor)\//.test(p) && fs.existsSync(f) && fs.statSync(f).isFile()) {
    res.writeHead(200, { "Content-Type": TYPES[path.extname(f)] || "application/octet-stream" }); return res.end(fs.readFileSync(f));
  }
  if (p.startsWith("/v1/events")) { res.writeHead(200, { "Content-Type": "text/event-stream" }); return res.write(": open\n\n"); }
  if (p === "/v1/tasks") return json({ tasks: CARDS });
  if (p === "/_hub/rooms") return json({ rooms: [{ name: "sg4" }, { name: "sg5" }] });
  if (p === "/v1/permissions") return json({ permissions: [] });
  if (p === "/v1/health") return json({ build: "shoot", settling: false, halted: false });
  json({});
});
const SORTS = ["name", "activity", "started"];
const GROUPS = ["project", "tag", "custom", "recency", "off"];
(async () => {
  await new Promise(r => server.listen(0, r));
  const base = "http://127.0.0.1:" + server.address().port;
  const browser = await chromium.launch();
  let bad = 0;
  const shoot = async (name, store) => {
    const ctx = await browser.newContext({ viewport: { width: 412, height: 915 }, deviceScaleFactor: 1, hasTouch: true });
    await ctx.addInitScript(s => { for (const k in s) localStorage.setItem(k, s[k]); }, Object.assign({ "atrium.m.mode": "all" }, store));
    const page = await ctx.newPage();
    const errs = [];
    page.on("pageerror", e => errs.push(String(e)));
    await page.goto(base + "/m", { waitUntil: "load" });
    await page.waitForSelector(".row", { timeout: 8000 }).catch(() => {});
    if (await page.locator("#m-seg-all").count()) await page.click("#m-seg-all").catch(() => {});
    if (!name.startsWith("nest-")) await page.click("#m-opts-btn");
    await page.waitForTimeout(500);
    const seen = await page.evaluate(() => [...document.querySelectorAll("#m-list .grp, #m-list .row")].map(e => e.classList.contains("grp") ? "[" + e.textContent.trim() + "]" :
      ">".repeat(Number(e.closest(".rw").style.getPropertyValue("--depth") || 0)) + e.querySelector(".tname").textContent +
      (e.nextElementSibling && e.nextElementSibling.classList.contains("kfold") ? "(" + e.nextElementSibling.textContent.trim() + ")" : "")).join(" "));
    const on = await page.evaluate(() => [...document.querySelectorAll("#m-opts [aria-pressed=true]")].map(b => b.textContent).join(", "));
    await page.screenshot({ path: path.join(OUT, name + ".png") });
    console.log(name.padEnd(22), "pressed: " + on.padEnd(34), seen, errs.length ? "ERRORS " + errs.join(";") : "");
    if (errs.length) bad++;
    await ctx.close();
  };
  const grouping = (mode, extra) => ({ "atrium.grouping": JSON.stringify(Object.assign({ groups: ["today", "prs", "empty"] }, extra || {})),
    "atrium.grouping.terms": JSON.stringify(mode === "off" ? { on: false } : { on: true, mode, picked: true }) });
  for (const s of SORTS) await shoot("sort-" + s, Object.assign({ "atrium.termSort": s === "activity" ? "1" : s === "name" ? "0" : "started" }, grouping("off")));
  for (const g of GROUPS) await shoot("group-" + g, Object.assign({ "atrium.termSort": "1" }, grouping(g)));
  // The launched cards folded under alpha, then alpha and alpha-w1 open, as the desktop's fold keeps it (`atrium.folded`).
  await shoot("nest-folded", Object.assign({ "atrium.termSort": "1" }, grouping("off")));
  await shoot("nest-themes", Object.assign({ "atrium.termSort": "1" }, grouping("recency")));
  await shoot("nest-open", Object.assign({ "atrium.termSort": "1", "atrium.folded": JSON.stringify(["kids:alpha", "kids:alpha-w1"]) }, grouping("off")));
  await browser.close(); server.close();
  process.exit(bad ? 1 : 0);
})();
