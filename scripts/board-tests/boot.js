// boot: what every page needs: the board loads with no page error, the service worker, contrast.
//
// Units: bootClean, pinHold, killOptimistic, linkRoomPick, dialogTitlePhone.
// `units` is what the harness runs, in suite order. `sections` is for HEADLESS_ONLY, which names a section and not a unit.
// Alone: `node scripts/board-tests/boot.js` runs just these units, the way the full run would.
const fs = require("fs");
const path = require("path");
const { slow, frames, settleStyle } = require("../lib/browser.js");
const { WEB_ROOT, mock, landCard } = require("../lib/mock.js");
const { landContext } = require("../lib/helpers.js");
const { fail } = require("../lib/results.js");

async function bootCleanSection(browser, base) {
  const raw = fs.readFileSync(path.join(WEB_ROOT, "index.html"));
  const views = [{ w: 1400, h: 900 }, { w: 390, h: 844, phone: true }, { w: 412, h: 915, phone: true }];
  for (const v of views) {
    for (const at of ["/raw", "/raw#term=s1", "/alias/rnd"]) {
      const ctx = await browser.newContext(v.phone
        ? { viewport: { width: v.w, height: v.h }, hasTouch: true, isMobile: true }
        : { viewport: { width: v.w, height: v.h } });
      const p = await ctx.newPage();
      await p.route(/\/alias\/rnd$/, r => r.fulfill({ status: 200, contentType: "text/html", body: raw }));
      const errors = [];
      p.on("pageerror", e => errors.push(String(e && e.message || e) + (process.env.BOOT_STACK ? " " + e.stack : "")));
      const noise = [];
      p.on("console", m => { if (m.type() === "error" && !/Failed to load resource|bad HTTP response/.test(m.text())) noise.push("console: " + m.text()); });
      // The mock is not a hub, so its API routes legitimately 404. A page asset or stylesheet failing is never legitimate.
      p.on("response", r => {
        const at = new URL(r.url()).pathname;
        if (r.status() >= 400 && !at.startsWith("/v1/") && !at.startsWith("/_hub/")) noise.push(r.status() + " " + at);
      });
      const tag = "bootClean " + v.w + " " + at + ": ";
      try {
        // Boot's last step either way: the board reads its cards after the stream, a pop-out opens the stream after.
        const streamed = p.waitForRequest(r => new URL(r.url()).pathname.startsWith("/v1/events"), { timeout: slow(15000) });
        const read = p.waitForResponse(r => new URL(r.url()).pathname.startsWith("/v1/tasks"), { timeout: slow(15000) });
        await p.goto(base + at, { waitUntil: "load" });
        await Promise.all([streamed, read]).catch(() => fail(tag + "never opened its stream and read its cards"));
        await frames(p, 2);
        const missing = await p.evaluate(() => ["alerting", "swReg", "cardUrlIsCard", "growlDraw", "termOnly", "peekChatter", "loadChatter"]
          .filter(n => { try { return typeof eval(n) === "undefined"; } catch (e) { return true; } }));
        if (missing.length) fail(tag + "booted without " + missing.join(", "));
        if (!v.phone && at === "/raw") {
          await p.click("#gear");
          await p.waitForFunction(() => document.getElementById("settings").open, null, { timeout: slow(5000) });
          await p.evaluate(() => document.getElementById("settings").close());
          await frames(p, 2);
          if (noise.length) fail(tag + "left red in the console through boot and settings: " + noise.join(" | "));
        }
      } finally {
        await ctx.close();
      }
      if (errors.length) fail(tag + "threw while booting: " + errors.join(" | "));
    }
  }
  // Hub flags that differ from the cache land while the later scripts are still loading, and must not run their code early.
  {
    const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(String(e && e.message || e)));
    await p.route(/\/v1\/flags$/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ set: true, flags: { walk: false, panechat: true } }) }));
    await p.route(/\/js\/terminal-list\.js$/, async r => { await new Promise(x => setTimeout(x, 400)); await r.continue(); });
    try {
      await p.goto(base + "/raw", { waitUntil: "load" });
      await frames(p, 2);
    } finally {
      await ctx.close();
    }
    if (errors.length) fail("bootClean early flags: threw while booting: " + errors.join(" | "));
  }
  // The read page too: its width and skin code runs at load, and a throw there leaves a header with dead buttons.
  for (const v of views) {
    const ctx = await browser.newContext(v.phone
      ? { viewport: { width: v.w, height: v.h }, hasTouch: true, isMobile: true }
      : { viewport: { width: v.w, height: v.h } });
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(String(e && e.message || e)));
    const tag = "bootClean read.html " + v.w + ": ";
    try {
      const doc = p.waitForResponse(r => new URL(r.url()).pathname.startsWith("/v1/tasks/land-live/"), { timeout: slow(15000) });
      await p.goto(base + "/read.html#land-live/docs%2Fplan.md", { waitUntil: "load" });
      await doc.catch(() => fail(tag + "never read the document"));
      await frames(p, 2);
      const have = await p.evaluate(() => ["width", "skin", "zoom-up"].filter(id => !document.getElementById(id)));
      if (have.length) fail(tag + "has no " + have.join(", "));
    } finally {
      await ctx.close();
    }
    if (errors.length) fail(tag + "threw while booting: " + errors.join(" | "));
  }
  if (!bad) console.log("bootClean ok");
}

async function pinHoldSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  try {
    let land;
    const landed = new Promise(r => { land = r; });
    const json = (r, body) => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) });
    await p.route(/\/v1\/tasks(\?|$)/, r => json(r, { tasks: [{ id: "c1", name: "c1", pinned: false }] }));
    await p.route(/\/v1\/tasks\/c1(\?|$)/, async r => {
      if (r.request().method() !== "PATCH") return r.fallback();
      await landed;
      await json(r, {});
    });
    await p.goto(base + "/raw", { waitUntil: "load" });
    await p.waitForFunction(() => typeof togglePin === "function" && typeof loadCards === "function");
    const during = await p.evaluate(async () => {
      cardRows = new Map([["c1", { id: "c1", name: "c1", pinned: false }]]);
      window.pinDone = togglePin("c1", true);
      await loadCards();
      return cardRows.get("c1").pinned;
    });
    land();
    await p.evaluate(() => window.pinDone);
    // wait: a board refresh still in flight when the PATCH landed holds the star until it ends
    await p.waitForFunction(() => pinHeld.size === 0, null, { timeout: slow(5000) }).catch(() => {});
    const got = await p.evaluate(async during => {
      await loadCards();
      return { during, after: cardRows.get("c1").pinned, held: pinHeld.size };
    }, during);
    if (got.during !== true) fail("pinHold: a list read before the PATCH landed turned the star off");
    if (got.after !== false || got.held !== 0) fail("pinHold: the hold outlived the PATCH " + JSON.stringify(got));
  } finally {
    await ctx.close();
  }
  console.log("pinHold ok");
}

// Two rooms both hold the repo: the room the last launch went to wins over the first one asked.
async function linkRoomPickSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  try {
    await p.route(/\/v1\/scm\/has(\?|$)/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ has: true }) }));
    await p.goto(base + "/raw", { waitUntil: "load" });
    await p.waitForFunction(() => typeof linkRoomFor === "function" && typeof roomsHolding === "function");
    const got = await p.evaluate(async () => {
      localStorage.removeItem(ROOM_KEY);
      localStorage.setItem(LAUNCH_ROOM_STORE, "b");
      hubIsHub = true;
      hubRooms = [{ name: "a" }, { name: "b" }];
      return await linkRoomFor({ host: "github.com", vars: { org: "o", repo: "r" } });
    });
    if (got !== "b") fail("linkRoomPick: both rooms hold the repo, the last launch room b lost to " + JSON.stringify(got));
  } finally {
    await ctx.close();
  }
  console.log("linkRoomPick ok");
}

// A dialog's title sits in its head's .grow, and the phone rule that hides the header's spacers must not take it.
async function dialogTitlePhoneSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 400, height: 800 }, hasTouch: true, isMobile: true });
  const p = await ctx.newPage();
  try {
    await p.goto(base + "/raw", { waitUntil: "load" });
    await p.waitForFunction(() => !!document.getElementById("hooks"), null, { timeout: slow(15000) });
    await p.evaluate(() => document.getElementById("hooks").showModal());
    await frames(p, 2);
    const h = await p.evaluate(() => {
      const r = document.querySelector("#hooks .dlg-head h2").getBoundingClientRect();
      return { w: Math.round(r.width), h: Math.round(r.height), right: Math.round(r.right), vw: innerWidth };
    });
    if (!(h.w > 0 && h.h > 0 && h.right <= h.vw)) fail("dialogTitlePhone: at 400px a dialog's title is not drawn on screen " + JSON.stringify(h));
  } finally {
    await ctx.close();
  }
  console.log("dialogTitlePhone ok");
}

// ── terminate leaves the column at once (u-056) ──────────────────────────
// The kill is held open by the route, so a card that leaves the working column while it is still held left without
// the round trip. A refused kill puts the card back and toasts the reason. The dialog is plain, its answer is the
// danger button with nothing moving on hover, and the detail sits behind a (?). SHOTS_DIR keeps the dialog in linen
// and harbour.
async function killOptimisticSection(browser, base) {
  const was = mock.tasksMode;
  mock.tasksMode = "land";
  const ok = landCard("land-kill", { supervised: true, status: "running", pid: 4242 });
  const bad = landCard("land-kill-bad", { supervised: true, status: "running", pid: 4243 });
  mock.landList = [ok, bad];
  mock.landPerms = [];
  const errors = [];
  const ctx = await landContext(browser);
  const held = [];
  await ctx.route("**/v1/tasks/*/kill", route => {
    const id = new URL(route.request().url()).pathname.split("/")[3];
    held.push({ id, route });
  });
  const release = async (id, reply) => {
    const i = held.findIndex(h => h.id === id);
    if (i < 0) { fail("killOptimistic: no kill was sent for " + id); return; }
    const [h] = held.splice(i, 1);
    await h.route.fulfill(reply);
  };
  const inCol = (id, col) => `section.col[data-column="${col}"] .card[data-id="${id}"]`;
  try {
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(String(e)));
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.evaluate(() => switchView("board"));
    await p.waitForSelector(inCol("land-kill", "working"), { timeout: slow(15000) });

    const ask = async id => {
      await p.evaluate(i => { killById(i); }, id);
      await p.waitForSelector("dialog#ask[open] #ask-actions button.danger", { timeout: slow(5000) });
    };
    await ask("land-kill");
    const dlg = await p.evaluate(() => {
      const d = document.getElementById("ask");
      const q = d.querySelector("#ask-title .help");
      const btns = [...d.querySelectorAll("#ask-actions button")];
      return {
        title: d.querySelector("#ask-title").firstChild.textContent, body: d.querySelector("#ask-body").textContent,
        eyebrow: !d.querySelector(".dlg-eyebrow").hidden, tip: q && q.dataset.tip,
        buttons: btns.map(b => b.textContent + "." + b.className), focusOnHelp: !!(q && document.activeElement === q)
      };
    });
    if (dlg.title !== "terminate land kill?") fail("killOptimistic: the title is " + JSON.stringify(dlg.title));
    if (dlg.body !== "Stops the runner. The card, its history, worktree and branch stay.") fail("killOptimistic: the body is " + JSON.stringify(dlg.body));
    if (dlg.eyebrow) fail("killOptimistic: the dialog wears the atrium asks kicker.");
    if (!/process 4242 and every process it started/.test(dlg.tip || "")) fail("killOptimistic: the (?) says " + JSON.stringify(dlg.tip));
    if (JSON.stringify(dlg.buttons) !== JSON.stringify(["cancel.", "terminate.danger"])) fail("killOptimistic: the buttons are " + JSON.stringify(dlg.buttons));
    if (dlg.focusOnHelp) fail("killOptimistic: the (?) took the focus on open, so its tip shows unasked.");
    const danger = p.locator("#ask-actions button.danger");
    const still = await danger.evaluate(b => ({ bg: getComputedStyle(b).backgroundColor, t: getComputedStyle(b).transform }));
    await danger.hover();
    await p.waitForFunction(() => getComputedStyle(document.querySelector("#ask-actions button.danger")).filter !== "none",
      null, { timeout: slow(2000) }).catch(() => {});
    const hovered = await danger.evaluate(b => ({ t: getComputedStyle(b).transform, top: b.getBoundingClientRect().top }));
    const restTop = await p.evaluate(() => document.querySelector("#ask-actions button.danger").getBoundingClientRect().top);
    if (hovered.t !== "none" || still.t !== "none" || Math.abs(hovered.top - restTop) > 0.5) fail("killOptimistic: the terminate button moves on hover: " + JSON.stringify(hovered));
    const dangerRgb = await p.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--danger-rgb").trim());
    if (still.bg.replace(/\s/g, "") !== "rgb(" + dangerRgb.replace(/\s/g, "") + ")") fail("killOptimistic: the terminate button is not filled with danger: " + still.bg);
    if (process.env.SHOTS_DIR) {
      fs.mkdirSync(process.env.SHOTS_DIR, { recursive: true });
      await p.mouse.move(0, 0);
      for (const skin of ["linen", "harbour"]) {
        await p.evaluate(s => applySkin(s), skin);
        await settleStyle(p);
        await p.locator("dialog#ask").screenshot({ path: path.join(process.env.SHOTS_DIR, "terminate-dialog-" + skin + ".png") });
      }
    }

    // Confirmed: gone from working while the kill is still held.
    await p.evaluate(sel => {
      window.__killGone = 0;
      const tick = () => { if (!document.querySelector(sel)) window.__killGone = performance.now(); else requestAnimationFrame(tick); };
      document.getElementById("ask-actions").addEventListener("click", () => { window.__killClick = performance.now(); requestAnimationFrame(tick); }, { capture: true, once: true });
    }, inCol("land-kill", "working"));
    await danger.click();
    await p.waitForFunction(() => window.__killGone > 0, null, { timeout: slow(2000) })
      .catch(() => fail("killOptimistic: the card stayed in working until the kill answered."));
    const ms = await p.evaluate(() => window.__killGone - window.__killClick);
    console.log("TIMING killOptimistic: confirm to card gone " + ms.toFixed(1) + "ms, kill still held: " + held.some(h => h.id === "land-kill"));
    if (ms > slow(200)) fail("killOptimistic: the card took " + ms.toFixed(0) + "ms to leave working, so it waited on something other than the click.");
    if (!held.some(h => h.id === "land-kill")) fail("killOptimistic: the kill was not in flight when the card left, so this proves nothing.");
    ok.status = "dead";
    await release("land-kill", { status: 200, contentType: "application/json", body: '{"ok":true}' });
    await p.waitForSelector(inCol("land-kill", "done"), { timeout: slow(5000) })
      .catch(() => fail("killOptimistic: a terminated card did not land in done."));
    if (await p.locator(inCol("land-kill", "working")).count()) fail("killOptimistic: the terminated card came back to working.");

    // Refused: back in working, and the reason said.
    await ask("land-kill-bad");
    await danger.click();
    await p.waitForFunction(sel => !document.querySelector(sel), inCol("land-kill-bad", "working"), { timeout: slow(2000) })
      .catch(() => fail("killOptimistic: the second card stayed in working until the kill answered."));
    await release("land-kill-bad", { status: 400, contentType: "application/json", body: JSON.stringify({ error: "could not stop process 4243: access is denied" }) });
    await p.waitForSelector(inCol("land-kill-bad", "working"), { timeout: slow(5000) })
      .catch(() => fail("killOptimistic: a refused terminate did not put the card back."));
    await p.waitForFunction(() => [...document.querySelectorAll("#toasts .toast")].some(t =>
      /^could not terminate land kill-bad\0.*access is denied/.test(t.dataset.sig || "")), null, { timeout: slow(5000) })
      .catch(() => fail("killOptimistic: a refused terminate did not toast the reason."));
  } finally {
    for (const h of held.splice(0)) await h.route.abort().catch(() => {});
    await ctx.close();
    mock.landList = []; mock.landPerms = [];
    mock.tasksMode = was;
  }
  if (errors.length) fail("killOptimistic: the page threw: " + errors.join(" | "));
}

const units = [
  { name: "bootClean", run: ({ browser, base }) => bootCleanSection(browser, base) },
  { name: "pinHold", run: ({ browser, base }) => pinHoldSection(browser, base) },
  { name: "killOptimistic", run: ({ browser, base }) => killOptimisticSection(browser, base) },
  { name: "linkRoomPick", run: ({ browser, base }) => linkRoomPickSection(browser, base) },
  { name: "dialogTitlePhone", run: ({ browser, base }) => dialogTitlePhoneSection(browser, base) },
];
const sections = { bootClean: bootCleanSection, pinHold: pinHoldSection, killOptimistic: killOptimisticSection, linkRoomPick: linkRoomPickSection, dialogTitlePhone: dialogTitlePhoneSection };

module.exports = { units, sections };
if (require.main === module) require("../lib/alone.js")(units);
