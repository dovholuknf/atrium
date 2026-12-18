// terminals: the terminal view. Most of its units are still in scripts/test-board-headless.js.
//
// Units: joinedHereToo.
// `units` is what the harness runs, in suite order. `sections` is for HEADLESS_ONLY, which names a section and not a unit.
// Alone: `node scripts/board-tests/terminals.js` runs just these units, the way the full run would.
const { slow } = require("../lib/browser.js");
const { fail } = require("../lib/results.js");

// The joined dialog's open it here too resumes the card without ending the outside one. The
// banner over the terminal shows, its x dismisses it, it stays dismissed over a reload, and opening it that way again
// brings it back. ALSO_SHOTS=<dir> writes the banner's picture.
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
    if (on.join() !== "cancel,end it:off,take it over:off,open it here too,details,message it") fail("joinedHereToo: buttons are " + on.join());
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

const units = [
  { name: "joinedHereToo", run: ({ browser, base }) => joinedHereTooSection(browser, base) },
];
const sections = { joinedHereToo: joinedHereTooSection };

module.exports = { units, sections };
if (require.main === module) require("../lib/alone.js")(units);
