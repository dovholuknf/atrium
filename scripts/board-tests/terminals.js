// terminals: the terminal view. Most of its units are still in scripts/test-board-headless.js.
//
// Units: joinedHereToo, termKeepsBridge, termWordKeys.
// `units` is what the harness runs, in suite order. `sections` is for HEADLESS_ONLY, which names a section and not a unit.
// Alone: `node scripts/board-tests/terminals.js` runs just these units, the way the full run would.
const { slow } = require("../lib/browser.js");
const { fail } = require("../lib/results.js");
const { attachRetry, landContext } = require("../lib/helpers.js");
const { mock, landCard } = require("../lib/mock.js");

// Ctrl-Backspace and Ctrl-Delete delete a word in the terminal, as they do in Windows Terminal: the bytes the board
// writes to the pty are Ctrl-W (word back) and ESC d (word forward). A plain Backspace stays DEL, a Mac's Cmd-Backspace
// is left to the runner. Ctrl-Z on a claude card writes Ctrl-_ (undo) and never the suspend byte.
async function termWordKeysSection(browser, base) {
  const was = mock.tasksMode;
  mock.tasksMode = "land";
  landCard("wk-a", { supervised: true, created_at: "2026-09-19T12:00:00Z" });
  mock.landList = [mock.LAND["wk-a"]];
  mock.landPerms = [];
  const errors = [];
  const ctx = await landContext(browser);
  await ctx.addInitScript(() => {
    const Real = window.WebSocket;
    window.__socks = [];
    window.WebSocket = function (url, protocols) {
      if (!/\/attach(\?|$)/.test(url)) return new Real(url, protocols);
      const s = { url, readyState: 0, binaryType: "arraybuffer", bufferedAmount: 0, sent: [],
        onopen: null, onclose: null, onmessage: null, onerror: null,
        send(d) { this.sent.push(String(d)); }, close() { this.readyState = 3; } };
      window.__socks.push(s);
      setTimeout(() => { s.readyState = 1; if (s.onopen) s.onopen({}); }, 0);
      return s;
    };
    Object.assign(window.WebSocket, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 });
  });
  try {
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(String(e)));
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForSelector("#stack-list .stackrow", { timeout: slow(15000) });
    await attachRetry(p, { unit: "termWordKeys", id: "wk-a", check: () => termSock && termSock.readyState === 1 && termTask && termTask.id === "wk-a" });
    const press = async key => {
      await p.evaluate(() => { termSock.sent.length = 0; term.focus(); });
      await p.keyboard.press(key);
      await p.waitForTimeout(slow(150)); // wait: a key that sends nothing has no event
      return p.evaluate(() => termSock.sent.map(f => { try { return JSON.parse(f); } catch (e) { return {}; } })
        .filter(m => m.t === "in").map(m => m.d).join(""));
    };
    const want = { "Control+Backspace": "\x17", "Control+Delete": "\x1bd", "Backspace": "\x7f", "Delete": "\x1b[3~", "Control+z": "\x1f" };
    for (const k of Object.keys(want)) {
      const got = await press(k);
      if (got !== want[k]) fail("termWordKeys: " + k + " wrote " + JSON.stringify(got) + " to the pty, wanted " + JSON.stringify(want[k]));
    }
    // Another runner keeps Ctrl-Z as it was: never the undo byte.
    await p.evaluate(() => { termTask = Object.assign({}, termTask, { runner: "codex" }); });
    const other = await press("Control+z");
    if (other === "\x1f") fail("termWordKeys: Control+z on a codex card wrote the claude undo byte");
  } finally { await ctx.close(); }
  if (errors.length) fail("termWordKeys: page errors: " + errors.join(" | "));
  mock.landList = []; mock.landPerms = [];
  mock.tasksMode = was;
}

// The joined dialog's "open it here too" resumes the card without ending the outside one. The banner over the terminal
// shows, its x dismisses it, it stays dismissed over a reload, and opening it that way again brings it back.
// ALSO_SHOTS=<dir> writes the banner's picture.
async function joinedHereTooSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  const errors = [];
  const calls = [];
  try {
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(e.message));
    await p.route("**/v1/tasks/jh/resume", r => { calls.push("resume"); r.fulfill({ json: { ok: true, started: true } }); });
    await p.route("**/v1/tasks/jh/move-in*", r => { calls.push("move-in"); r.fulfill({ json: { ok: true } }); });
    await p.route("**/v1/tasks/jh", r => r.fulfill({ json: { id: "jh", status: "needs-input", supervised: false, title: "jh",
      display_title: "jh", tags: [] } }));
    const ready = () => p.waitForFunction(() => typeof joinedClick === "function" && typeof paintAlsoOpen === "function",
      null, { timeout: slow(15000) });
    const buttons = async () => {
      await p.evaluate(() => { window.__attached = []; attachTask = id => window.__attached.push(id); joinedClick("jh"); });
      await p.waitForSelector("#ask[open]", { timeout: slow(5000) });
      return p.$$eval("#ask-actions button", bs => bs.map(b => b.textContent + (b.disabled ? ":off" : "")));
    };
    const banner = () => p.evaluate(() => { switchView("terms"); termTask = { id: "jh", display_title: "jh" }; paintAlsoOpen();
      const el = document.getElementById("t-also"); return !!el && !el.hidden && el.getBoundingClientRect().height > 0; });
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await ready();
    await p.evaluate(() => { try { localStorage.removeItem("atrium.alsoOpen"); } catch (e) {} });

    const on = await buttons();
    if (on.join() !== "cancel,resume here,open it here too,details,message it") fail("joinedHereToo: buttons are " + on.join());
    await p.click("#ask-actions button:has-text('open it here too')");
    await p.waitForFunction(() => window.__attached.length === 1, null, { timeout: slow(5000) });
    if (calls.join() !== "resume") fail("joinedHereToo: the click called " + calls.join() + ", want resume alone");
    if (!(await banner())) fail("joinedHereToo: no banner over the terminal after open it here too");
    const text = await p.textContent("#t-also span");
    if (text !== "This conversation is also open in another terminal. What one side sends, the other does not see.") fail("joinedHereToo: banner says " + text);

    await p.evaluate(() => { termTask = { id: "jh", display_title: "jh" }; document.querySelector("#t-also button").click(); });
    if (await banner()) fail("joinedHereToo: the x did not dismiss the banner");
    await p.reload({ waitUntil: "domcontentloaded" });
    await ready();
    if (await banner()) fail("joinedHereToo: the dismissed banner came back after a reload");

    await buttons();
    await p.click("#ask-actions button:has-text('open it here too')");
    await p.waitForFunction(() => window.__attached.length === 1, null, { timeout: slow(5000) });
    if (!(await banner())) fail("joinedHereToo: opening it here too again did not bring the banner back");
    if (process.env.ALSO_SHOTS) {
      await p.evaluate(() => { termTask = { id: "jh", display_title: "jh" }; paintAlsoOpen(); paintAlsoOpen = () => {}; });
      await p.locator("#term-pane").screenshot({ path: process.env.ALSO_SHOTS + "/also-open.png" });
    }
    if (errors.length) fail("joinedHereToo: page errors: " + errors.join(" | "));
  } finally { await ctx.close(); }
}

// The attached row stays in the list's view, so its bridge shows: on an attach, and when a re-sort moves it out. A list
// the human scrolled is left alone, and a shut group's heading stands in for the row.
async function termKeepsBridgeSection(browser, base) {
  const ctx = await landContext(browser);
  const errors = [];
  try {
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(e.message));
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof termKeepScroll === "function" && typeof renderTermList === "function",
      null, { timeout: slow(15000) });

    const got = await p.evaluate(() => {
      const box = { top: 100, bottom: 500 }, d = { box, attached: false, was: true, owed: false, folded: false, idle: 1e9 };
      const at = (top, bottom, over) => { const r = termKeepScroll({ ...d, row: { top, bottom }, ...over }); return r.by + (r.owed ? " owed" : ""); };
      return {
        inView: at(200, 240, { attached: true }), below: at(700, 740), above: at(20, 60), tall: at(600, 1200),
        attached: at(700, 740, { was: false, attached: true }), scrolledAway: at(700, 740, { was: false }),
        folded: at(700, 740, { folded: true }), hand: at(700, 740, { idle: 500 }), later: at(700, 740, { was: false, owed: true })
      };
    });
    const want = { inView: "0", below: "240", above: "-80", tall: "500", attached: "240", scrolledAway: "0", folded: "0",
      hand: "0 owed", later: "240" };
    for (const k of Object.keys(want)) if (got[k] !== want[k]) fail("termKeepsBridge: " + k + " scrolls " + got[k] + ", want " + want[k]);

    await p.evaluate(() => {
      window.__cards = Array.from({ length: 60 }, (_, i) => ({ id: "k" + i, status: "running", supervised: true, title: "k" + i,
        display_title: "k" + i, tags: [], worktree: "/r/p", created_at: new Date(Date.UTC(2026, 8, 1, 0, 60 - i)).toISOString() }));
      boardCards = async () => window.__cards.slice();
      term = term || { options: {}, dispose() {} };
      switchView("terms");
      setTermSortMode("started");
    });
    const paint = () => p.evaluate(async () => {
      await renderTermList();
      placeTabBridge();
      const b = document.getElementById("tab-bridge"), el = document.querySelector("#term-list .card.on, #term-list .tgroup.carries");
      const s = document.querySelector("#term-list .termscroll"), r = el && el.getBoundingClientRect(), v = s.getBoundingClientRect();
      return { bridge: !b.hidden, whole: !!r && r.top >= v.top - 2 && r.bottom <= v.bottom + 2, at: s.scrollTop,
        long: s.scrollHeight > s.clientHeight * 2, head: !!el && el.classList.contains("tgroup") };
    });
    const shown = (g, what) => { if (!g.bridge || !g.whole) fail("termKeepsBridge: " + what + ": " + JSON.stringify(g)); };
    await p.evaluate(() => { termTask = window.__cards[50]; });
    const first = await paint();
    if (!first.long || !first.at) fail("termKeepsBridge: the list does not scroll, so nothing is tested: " + JSON.stringify(first));
    shown(first, "an attach below the fold shows no bridge");
    // The re-sort: the attached card becomes the newest, then the oldest.
    await p.evaluate(() => { window.__cards[50].created_at = "2026-10-01T00:00:00Z"; });
    shown(await paint(), "a re-sort to the top lost the bridge");
    await p.evaluate(() => { window.__cards[50].created_at = "2026-08-01T00:00:00Z"; });
    shown(await paint(), "a re-sort to the bottom lost the bridge");

    // A wheel over the list takes the row away, and no later render brings it back, even once the hand is off.
    await p.hover("#term-list .termscroll");
    await p.mouse.wheel(0, -20000);
    await p.waitForFunction(() => document.querySelector("#term-list .termscroll").scrollTop === 0, null, { timeout: slow(5000) });
    let g = await paint();
    if (g.at !== 0) fail("termKeepsBridge: a render fought the human's scroll: " + JSON.stringify(g));
    await p.evaluate(() => { termKeep.hand = -Infinity; });
    g = await paint();
    if (g.at !== 0) fail("termKeepsBridge: a later render undid the human's scroll: " + JSON.stringify(g));

    // A shut group far down: its heading is brought into view.
    await p.evaluate(() => {
      groupingPrefs = () => ({ on: true, mode: "recency" });
      termTask = window.__cards[50];
      const now = Date.now();
      window.__cards.forEach((c, i) => { c.created_at = c.last_activity_at = new Date(now - (i === 50 ? 90 * 864e5 : 1000 * i)).toISOString(); });
    });
    await paint();
    const path = await p.evaluate(() => {
      const heads = [...document.querySelectorAll("#term-list .tgroup")], h = heads[heads.length - 1];
      if (heads.length < 2) return "";
      h.click();
      termKeep.id = "";
      return h.textContent;
    });
    if (!path) fail("termKeepsBridge: the cards made one age group, so the shut heading is not tested");
    g = await paint();
    if (!g.head) fail("termKeepsBridge: the shut group does not carry the bridge: " + JSON.stringify(g));
    shown(g, "a shut group's heading is out of view");
    if (errors.length) fail("termKeepsBridge: page errors: " + errors.join(" | "));
  } finally { await ctx.close(); }
}

const units = [
  { name: "joinedHereToo", run: ({ browser, base }) => joinedHereTooSection(browser, base) },
  { name: "termKeepsBridge", run: ({ browser, base }) => termKeepsBridgeSection(browser, base) },
  { name: "termWordKeys", run: ({ browser, base }) => termWordKeysSection(browser, base) },
];
const sections = { joinedHereToo: joinedHereTooSection, termKeepsBridge: termKeepsBridgeSection, termWordKeys: termWordKeysSection };

module.exports = { units, sections };
if (require.main === module) require("../lib/alone.js")(units);
