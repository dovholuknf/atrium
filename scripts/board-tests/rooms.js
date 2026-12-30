// rooms: rooms, the hub gate, the restart menu, transports, the down page.
//
// Units: reconnectPill, restartGate, restartStays, atriumDown, roomsDash, transportChips, pathBadges, transportToggle, hubTransports, zitiLogo, zrokLogo, pollsGone, findingsProbe, roomsMachine, roomsLogin, loginNeeded, restartMenu, roomsSetup, roomsRelease, hubGate, apiSlots, apiSlotsReads, apiSlotsOrder, walkOfferBurst, apiSlotsPaste, walkYield, recogniserRepo, roomsMenuScroll, roomsThemes, roomsBoardRepro.
// `units` is what the harness runs, in suite order. `sections` is for HEADLESS_ONLY, which names a section and not a unit.
// Alone: `node scripts/board-tests/rooms.js` runs just these units, the way the full run would.
const path = require("path");
const fs = require("fs");
const os = require("os");
const { slow, fakeWait, fakeTick, fakePause, fakeRun, until: untilTrue, settleStyle } = require("../lib/browser.js");
const { mock, openStreams, landCard, mockSay, hubStreams, T1, hungResponses } = require("../lib/mock.js");
const { fail } = require("../lib/results.js");
const { attachRetry, countRequests, landContext, topCounts } = require("../lib/helpers.js");

// The hub restart gate, the board's half. The hub's events are written onto the open streams, and the mock counts the
// board's three calls. See docs/fabric/hub-restart-gate.md.
async function restartGateSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const gp = await ctx.newPage();
  const errors = [];
  gp.on("pageerror", e => errors.push(String(e)));
  const wasHub = mock.hubMode;
  mock.hubMode = true;
  mock.gatePaused = false;
  Object.assign(mock.gateCalls, { input: 0, pause: 0, resume: 0 });
  mock.sseRetry = 200;
  const say = state => {
    const line = "event: hub-restart\ndata: " + JSON.stringify(state) + "\n\n";
    openStreams.forEach(r => { try { if (!r.destroyed) r.write(line); } catch (e) {} });
  };
  const countdownText = () => gp.evaluate(() => {
    const el = document.querySelector(".toast.hubgate b");
    return el ? el.textContent : "";
  });
  // The countdowns, the toast lifetimes and the cover clock run on a fake clock: moved through, not waited out. The
  // real pause after each move lets a report the page makes reach the mock before it is counted.
  const run = async ms => { await gp.clock.runFor(ms); await new Promise(r => setTimeout(r, 100)); };
  try {
    await gp.clock.install();
    await gp.goto(base, { waitUntil: "domcontentloaded" });
    await fakeWait(gp, () => typeof hubIsHub !== "undefined" && hubIsHub &&
      document.getElementById("conn").classList.contains("live"), null, 15000);
    await gp.evaluate(() => flagSet("headsup", true));
    await fakePause(gp);

    // Input is reported, and throttled.
    await gp.mouse.click(700, 450);
    await gp.keyboard.press("Shift");
    await run(300);
    if (mock.gateCalls.input !== 1) fail("a click and a key inside the throttle reported input " +
      mock.gateCalls.input + " times, not once.");

    // The countdown shows and counts.
    say({ state: "countdown", seconds: 5 });
    await fakeWait(gp, () => !!document.querySelector(".toast.hubgate"), null, 5000)
      .catch(() => fail("a countdown from the hub drew no toast."));
    const first = await countdownText();
    if (!/atrium restarts in [45]s/.test(first)) {
      fail("the countdown toast said: " + first);
    }
    await run(1300);
    const later = await countdownText();
    if (!/in [34]s/.test(later)) fail("the countdown did not count down: " + first + " then " + later);

    // Only the pause button stops it. Typing, clicking elsewhere, the banner's own text and scrolling leave it running,
    // and none is reported as input.
    await run(3100);
    const inputBefore = mock.gateCalls.input;
    await gp.mouse.click(700, 450);
    await gp.keyboard.press("a");
    await gp.mouse.wheel(0, 100);
    await gp.click(".toast.hubgate .what");
    await gp.click(".toast.hubgate b");
    await run(300);
    if (mock.gateCalls.pause !== 0) fail("a click on the banner's text paused the countdown.");
    if (mock.gateCalls.input !== inputBefore) fail("input with the countdown up was reported to the hub.");
    if (!(await gp.$(".toast.hubgate"))) fail("typing or clicking elsewhere took the countdown down.");
    await gp.click(".toast.hubgate .hubgate-act");
    await run(300);
    if (mock.gateCalls.pause !== 1) fail("clicking the countdown called pause " + mock.gateCalls.pause + " times.");
    if (await gp.$(".toast.hubgate")) fail("the countdown toast stayed up after it was clicked.");

    // The hub says paused: a sticky toast with a resume button, which survives
    // the stack filling up.
    say({ state: "paused" });
    await fakeWait(gp, () => {
      const el = document.querySelector(".toast.hubgate");
      return el && /restart on hold/.test(el.textContent);
    }, null, 5000).catch(() => fail("a pause from the hub drew no paused toast."));
    await gp.evaluate(() => { for (let i = 0; i < 5; i++) toast("filler " + i, "pushing the stack"); });
    await run(100);
    if (!(await gp.$(".toast.hubgate .hubgate-act"))) fail("the paused toast was pushed off the stack.");
    await run(9500);
    if (!(await gp.$(".toast.hubgate"))) fail("the paused toast timed out like an ordinary one.");
    await gp.click(".toast.hubgate .hubgate-act");
    await run(300);
    if (mock.gateCalls.resume !== 1) fail("the resume button called resume " + mock.gateCalls.resume + " times.");
    if (await gp.$(".toast.hubgate")) fail("the paused toast stayed up after resume.");

    // A window that opens while a pause is held shows it without an event.
    mock.gatePaused = true;
    const late = await ctx.newPage();
    await late.goto(base, { waitUntil: "domcontentloaded" });
    await fakeWait(late, () => {
      const el = document.querySelector(".toast.hubgate");
      return el && /restart on hold/.test(el.textContent);
    }, null, 15000).catch(() => fail("a board opened during a pause did not show it."));
    await late.close();
    mock.gatePaused = false;

    // The heads-up sits below the "board updated" notice, both whole, neither over the other.
    await gp.setViewportSize({ width: 1700, height: 900 });
    await gp.evaluate(() => hubBoardUpdated());
    say({ state: "countdown", seconds: 30 });
    await fakeWait(gp, () => !!document.querySelector(".toast.hubgate:not(.fresh)"), null, 5000)
      .catch(() => fail("a countdown beside the board updated notice drew no toast."));
    await run(400);
    const pile = await gp.evaluate(() => {
      const box = el => { const r = el.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right }; };
      return { fresh: box(document.querySelector(".toast.fresh")), count: box(document.querySelector(".toast.hubgate:not(.fresh)")), h: innerHeight };
    });
    if (pile.count.top < pile.fresh.bottom - 1) fail("the heads-up is not below the board updated notice: " + JSON.stringify(pile));
    if (pile.count.bottom > pile.h || pile.fresh.top < 0) fail("the heads-up and the notice do not both fit: " + JSON.stringify(pile));
    if (process.env.STACK_SHOT) await gp.screenshot({ path: process.env.STACK_SHOT });
    say({ state: "cancelled" });
    await fakeWait(gp, () => !document.querySelector(".toast.hubgate:not(.fresh)"), null, 5000)
      .catch(() => fail("a cancelled countdown stayed up beside the notice."));
    await gp.evaluate(() => document.querySelector(".toast.fresh").remove());
    await gp.setViewportSize({ width: 1400, height: 900 });

    // The countdown stays until the hub says what comes next, whatever the toast cap, its own clock or a stream reopen
    // does.
    const hasCountdown = () => gp.evaluate(() =>
      [...document.querySelectorAll(".toast.hubgate")].some(el => /atrium restarts in/.test(el.textContent)));
    say({ state: "countdown", seconds: 3 });
    await fakeWait(gp, () => !!document.querySelector(".toast.hubgate"), null, 5000)
      .catch(() => fail("the second countdown drew no toast."));
    await gp.evaluate(() => { for (let i = 0; i < 5; i++) toast("filler " + i, "pushing the stack"); });
    await run(100);
    if (!(await hasCountdown())) fail("the countdown toast was pushed off the stack.");
    const plainCount = await gp.evaluate(() => document.querySelectorAll("#toasts .toast:not(.sticky)").length);
    if (plainCount !== 3) fail("with a countdown up the stack held " + plainCount + " ordinary toasts, not 3.");
    await gp.evaluate(() => document.querySelector(".toast.hubgate").remove());
    await run(100);
    if (!(await hasCountdown())) fail("the countdown toast stayed gone after something removed it.");
    await run(9500);
    if (!(await hasCountdown())) fail("the countdown toast went away on a timer.");
    // Wait for every stream and not only the one `#conn` watches. The hub's own stream reopens on its own clock, and an
    // event said before that reaches nobody.
    const streamsWere = openStreams.filter(r => !r.destroyed).length;
    openStreams.forEach(r => { try { r.destroy(); } catch (e) {} });
    await fakeWait(gp, () => document.getElementById("conn").classList.contains("live"), null, 15000).catch(() => fail("the stream did not come back."));
    for (const end = Date.now() + 15000;
      openStreams.filter(r => !r.destroyed).length < streamsWere && Date.now() < end;) {
      await run(50);
    }
    await run(500);
    if (!(await hasCountdown())) fail("the countdown toast went away when the stream reopened.");
    say({ state: "cancelled" });
    await fakeWait(gp, () => !document.querySelector(".toast.hubgate"), null, 5000)
      .catch(() => fail("a cancelled countdown stayed on screen."));

    // On a phone the cap is one, and a paused toast is on top of it, not in it.
    await gp.setViewportSize({ width: 400, height: 800 });
    say({ state: "paused" });
    await fakeWait(gp, () => !!document.querySelector(".toast.hubgate"), null, 5000)
      .catch(() => fail("a pause on a phone drew no toast."));
    await gp.evaluate(() => { for (let i = 0; i < 3; i++) toast("phone filler " + i, "pushing the stack"); });
    await run(100);
    const phone = await gp.evaluate(() => ({
      paused: !!document.querySelector(".toast.hubgate .hubgate-act"),
      plain: document.querySelectorAll("#toasts .toast:not(.sticky)").length
    }));
    if (!phone.paused || phone.plain !== 1) {
      fail("on a phone the stack was " + JSON.stringify(phone) + ", not the paused toast and one other.");
    }
    say({ state: "resumed" });
    await fakeWait(gp, () => !document.querySelector(".toast.hubgate"), null, 5000)
      .catch(() => fail("a resume did not take the paused toast down."));
    await gp.setViewportSize({ width: 1400, height: 900 });

    // A window opened during a countdown shows what is left of it.
    mock.gateCountdownLeft = 30;
    const mid = await ctx.newPage();
    await mid.goto(base, { waitUntil: "domcontentloaded" });
    await fakeWait(mid, () => {
      const el = document.querySelector(".toast.hubgate");
      return el && /atrium restarts in (29|30)s/.test(el.textContent);
    }, null, 15000).catch(() => fail("a board opened during a countdown did not show it."));
    await mid.close();
    mock.gateCountdownLeft = 0;

    // The cover is a wait card, and a wait card sets its own display, which
    // must not draw it while it is shut.
    if (await gp.evaluate(() => getComputedStyle(document.getElementById("hubrestart")).display !== "none")) {
      fail("the restarting cover is drawn while it is closed.");
    }

    // Restarting: a modal that Escape and closing every dialog both leave up.
    say({ state: "restarting" });
    await fakeWait(gp, () => document.getElementById("hubrestart").open, null, 5000)
      .catch(() => fail("the hub restarting drew no modal."));
    // It says how long it has been, and it wears the skin: its card is the
    // palette's own card colour, whatever skin is on.
    await run(1200);
    const cover = await gp.evaluate(() => {
      const probe = document.createElement("div");
      probe.style.background = "var(--card-0)";
      document.body.appendChild(probe);
      const card = getComputedStyle(probe).backgroundColor;
      probe.remove();
      return {
        card,
        clock: document.getElementById("hubrestart-el").textContent,
        say: document.getElementById("hubrestart-t").textContent,
        bg: getComputedStyle(document.getElementById("hubrestart")).backgroundImage
      };
    });
    if (!/^[1-9]\d*s$/.test(cover.clock)) fail("the restarting cover's clock said " + JSON.stringify(cover.clock));
    if (!/few seconds/.test(cover.say)) fail("the restarting cover said: " + cover.say);
    if (!cover.bg.includes(cover.card)) {
      fail("the restarting cover does not wear the skin: " + cover.bg + " has no " + cover.card);
    }
    await gp.keyboard.press("Escape");
    await gp.evaluate(() => closeOpenDialogs());
    await run(200);
    if (!(await gp.evaluate(() => document.getElementById("hubrestart").open))) {
      fail("the restarting modal came down while the hub was still away.");
    }
    // The hub goes and a new one answers: the stream reopens onto a hub with a
    // new name and the modal clears. See restartStaysSection for the old hub.
    mock.gateBoot = "boot-a2";
    openStreams.forEach(r => { try { r.destroy(); } catch (e) {} });
    await fakeWait(gp, () => !document.getElementById("hubrestart").open, null, 15000)
      .catch(() => fail("the restarting modal did not clear when the stream came back."));
    if (errors.length) fail("the restart gate page threw uncaught errors: " + errors.join(" | "));
  } finally {
    mock.hubMode = wasHub;
    mock.gatePaused = false;
    mock.gateCountdownLeft = 0;
    mock.sseRetry = 0;
    mock.gateBoot = "boot-a";
    await ctx.close();
  }
}

// The restart notice stays until the new hub is up and the board has settled: from the countdown to the cover to the
// new hub answering, something from the gate is on screen every frame.
async function restartStaysSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const gp = await ctx.newPage();
  const errors = [];
  gp.on("pageerror", e => errors.push(String(e)));
  if (process.env.DEBUG_HEADLESS) gp.on("console", m => console.error("[stays] " + m.text()));
  const wasHub = mock.hubMode;
  mock.hubMode = true;
  mock.gatePaused = false;
  mock.gateBoot = "boot-a";
  mock.healthBuild = "test";
  mock.sseRetry = 200;
  const say = state => {
    const line = "event: hub-restart\ndata: " + JSON.stringify(state) + "\n\n";
    openStreams.forEach(r => { try { if (!r.destroyed) r.write(line); } catch (e) {} });
  };
  const drop = () => openStreams.splice(0).forEach(r => { try { r.destroy(); } catch (e) {} });
  const coverUp = () => gp.evaluate(() => document.getElementById("hubrestart").open);
  const live = () => fakeWait(gp, () => document.getElementById("conn").classList.contains("live"), null, 15000, 0);
  const wait = (fn, ms) => fakeWait(gp, fn, null, ms);
  // What is on screen each frame, as runs: `t` a gate toast, `c` the cover, `-`
  // neither. A `-` anywhere but at the very end is a gap.
  const watch = () => gp.evaluate(() => {
    window.__seen = "";
    const now = () => {
      const cover = document.getElementById("hubrestart");
      if (cover && cover.open) return "c";
      return [...document.querySelectorAll(".toast.hubgate:not(.back)")].some(el => el.getClientRects().length > 0)
        ? "t" : "-";
    };
    const tick = () => {
      const s = now();
      if (!window.__seen.endsWith(s)) window.__seen += s;
      window.__watch = requestAnimationFrame(tick);
    };
    tick();
  });
  const seen = () => gp.evaluate(() => window.__seen);
  const gaps = async () => ((await seen()).replace(/-$/, "").match(/-/g) || []).length;
  try {
    await gp.addInitScript(() => {
      document.addEventListener("DOMContentLoaded", () => {
        const cover = document.getElementById("hubrestart"); // a frame inside the page, such as the file viewer, has none
        if (cover) window.__coverAtLoad = cover.open;
      });
    });
    await gp.clock.install();
    await gp.goto(base, { waitUntil: "domcontentloaded" });
    await wait(() => typeof hubIsHub !== "undefined" && hubIsHub &&
      document.getElementById("conn").classList.contains("live"), 15000);
    await gp.evaluate(() => flagSet("headsup", true));
    await fakePause(gp);
    await fakeTick(gp, 500);

    // Countdown to cover, with no frame between them.
    say({ state: "countdown", seconds: 1 });
    await wait(() => !!document.querySelector(".toast.hubgate"), 5000)
      .catch(() => fail("a countdown drew no toast."));
    await watch();
    await fakeTick(gp, 1500);
    if (!(await gp.$(".toast.hubgate"))) fail("the countdown toast went at 0 before the hub said restarting.");
    say({ state: "restarting" });
    await wait(() => document.getElementById("hubrestart").open, 5000)
      .catch(() => fail("restarting drew no cover."));
    if (await gaps()) fail("between the countdown and the cover a frame showed neither: " + (await seen()));

    // Nothing else on the board takes it down: a view switch, the terminals
    // pane redrawing, a refresh, every dialog being closed.
    await gp.evaluate(async () => {
      switchView("terms");
      if (typeof renderTerms === "function") await loadCards().catch(() => {}).then(renderTerms);
      switchView("stack");
      refreshSoon();
      await closeOpenDialogs();
      document.getElementById("hubrestart").close();
    });
    await fakeTick(gp, 1500);
    if (!(await coverUp())) fail("the cover came down on a view switch, a terminals redraw or a dialog close.");

    // The old hub goes. The cover holds while nothing answers.
    mock.hubAway = true;
    drop();
    await fakeTick(gp, 2500);
    if (!(await coverUp())) fail("the cover came down while the hub was away.");

    // The new hub answers on the same build: the cover clears, and not before.
    mock.gateBoot = "boot-b";
    mock.hubAway = false;
    await live().catch(() => fail("the stream did not come back from the new hub."));
    await wait(() => !document.getElementById("hubrestart").open, 10000)
      .catch(() => fail("the cover did not clear once the new hub answered."));
    await wait(() => window.__seen.endsWith("c-"), 5000)
      .catch(() => {});
    if ((await seen()) !== "tc-") fail("from the countdown to the new hub the screen went " + (await seen()) +
      ", not countdown, cover, clear.");
    await gp.evaluate(() => cancelAnimationFrame(window.__watch));

    // The reload path. The hub restarts onto a new board build, so the board reloads. The cover is up when the reloaded
    // page first paints and comes down once that page has the new hub.
    say({ state: "countdown", seconds: 1 });
    await fakeTick(gp, 1300);
    say({ state: "restarting" });
    await wait(() => document.getElementById("hubrestart").open, 5000)
      .catch(() => fail("the second restarting drew no cover."));
    mock.hubAway = true;
    drop();
    await fakeTick(gp, 1500);
    let reloaded = false;
    gp.once("domcontentloaded", () => { reloaded = true; });
    mock.gateBoot = "boot-c";
    mock.healthBuild = "test2";
    mock.hubAway = false;
    for (const end = Date.now() + slow(20000); !reloaded;) {
      if (Date.now() > end) fail("a new build after the restart did not reload the board.");
      await fakeTick(gp, 250).catch(() => {});
    }
    const sawCoverWithReload = await wait(() => window.__coverAtLoad !== undefined, 5000)
      .then(() => gp.evaluate(() => window.__coverAtLoad));
    if (!sawCoverWithReload) fail("the board reloaded onto the new build with the cover down.");
    await wait(() => !document.getElementById("hubrestart").open, 15000)
      .catch(() => fail("the cover did not clear after the reload settled."));

    // A window that missed `restarting` (its stream was reconnecting when the
    // hub said it) keeps the countdown at 0 while the hub is away, and the
    // cover takes over from it when a different hub answers.
    await live().catch(() => fail("the reloaded board never went live."));
    await fakeTick(gp, 500);
    say({ state: "countdown", seconds: 1 });
    await wait(() => !!document.querySelector(".toast.hubgate"), 5000)
      .catch(() => fail("the reloaded board drew no countdown."));
    await watch();
    await fakeTick(gp, 1300);
    mock.hubAway = true;
    drop();
    await fakeTick(gp, 2500);
    if (!(await gp.$(".toast.hubgate"))) fail("a countdown that ran out went while the hub was away.");
    mock.gateBoot = "boot-d";
    mock.hubAway = false;
    await wait(() => window.__seen.endsWith("c-"), 15000)
      .catch(() => {});
    if ((await seen()) !== "tc-") fail("over a missed restarting the screen went " + (await seen()) +
      ", not countdown, cover, clear.");
    if (errors.length) fail("the restart-stays page threw: " + errors.join(" | "));
  } finally {
    mock.hubMode = wasHub;
    mock.hubAway = false;
    mock.gateBoot = "boot-a";
    mock.healthBuild = "test";
    mock.sseRetry = 0;
    await ctx.close();
  }
}

// Atrium is down with no restart announced. An open board covers itself after five seconds and comes back by itself. A
// planned restart and a blip never show it. A reload while atrium is down gets the service worker's `down.html`, which
// reloads onto the board once atrium is back.
async function atriumDownSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const dp = await ctx.newPage();
  const errors = [];
  dp.on("pageerror", e => errors.push(String(e)));
  if (process.env.DEBUG_HEADLESS) dp.on("console", m => console.error("[down] " + m.text()));
  const wasHub = mock.hubMode;
  mock.hubMode = true;
  mock.gateBoot = "boot-a";
  mock.sseRetry = 200;
  const drop = () => openStreams.splice(0).forEach(r => { try { r.destroy(); } catch (e) {} });
  const downUp = () => dp.evaluate(() => { const d = document.getElementById("atriumdown"); return !!(d && d.open); });
  // The page runs on a fake clock: the five seconds, the backoff and the countdown are moved through, not waited out.
  const run = ms => fakeTick(dp, ms);
  const until = (fn, ms) => fakeWait(dp, fn, null, ms);
  const live = () => fakeWait(dp, () => document.getElementById("conn").classList.contains("live"), null, 15000, 0);
  // Whether the down cover opened at any frame since this was called.
  const watchDown = () => dp.evaluate(() => {
    window.__downSeen = false;
    const tick = () => {
      if (document.getElementById("atriumdown").open) window.__downSeen = true;
      window.__downWatch = requestAnimationFrame(tick);
    };
    tick();
  });
  try {
    await dp.clock.install();
    await dp.goto(base, { waitUntil: "domcontentloaded" });
    await until(() => typeof hubIsHub !== "undefined" && hubIsHub &&
      document.getElementById("conn").classList.contains("live"), 15000);
    await dp.evaluate(() => flagSet("headsup", true));
    await fakePause(dp);
    await run(500);

    // A blip is not atrium being down.
    await watchDown();
    drop();
    await live().catch(() => fail("the stream did not come back after a blip."));
    await run(6000);
    if (await dp.evaluate(() => window.__downSeen)) fail("a stream blip put the down cover up.");

    // Atrium stops with nothing said: nothing for five seconds, then the cover.
    mock.hubAway = true;
    drop();
    await run(3000);
    if (await downUp()) fail("the down cover went up before five seconds.");
    await until(() => document.getElementById("atriumdown").open, 8000)
      .catch(() => fail("atrium stopping with nothing said put no down cover up."));
    await run(1200);
    const card = await dp.evaluate(() => ({
      clock: document.getElementById("atriumdown-el").textContent,
      text: document.getElementById("atriumdown").textContent,
      restart: document.getElementById("hubrestart").open,
      edge: getComputedStyle(document.getElementById("atriumdown"), "::before").backgroundImage
    }));
    if (!/^down for [1-9]\d*s$/.test(card.clock)) fail("the down cover's clock said " + JSON.stringify(card.clock));
    if (!/atrium is not running/.test(card.text) || !/atrium run/.test(card.text)) {
      fail("the down cover said: " + card.text.replace(/\s+/g, " "));
    }
    if (card.restart) fail("an unplanned stop put the restart cover up.");
    if (/0, 227, 176/.test(card.edge)) fail("the down cover wears the teal edge, not the warning one: " + card.edge);
    await dp.keyboard.press("Escape");
    await dp.evaluate(async () => { await closeOpenDialogs(); document.getElementById("atriumdown").close(); });
    await run(300);
    if (!(await downUp())) fail("the down cover came down while atrium was still away.");

    // Atrium answers: the cover comes down on its own.
    mock.hubAway = false;
    await until(() => !document.getElementById("atriumdown").open, 15000)
      .catch(() => fail("the down cover did not come down once atrium answered."));
    await live().catch(() => fail("the stream did not come back after atrium did."));

    // A planned restart is the restart cover's, however long the hub is away.
    const say = state => {
      const line = "event: hub-restart\ndata: " + JSON.stringify(state) + "\n\n";
      openStreams.forEach(r => { try { if (!r.destroyed) r.write(line); } catch (e) {} });
    };
    await run(500);
    await watchDown();
    say({ state: "countdown", seconds: 1 });
    await run(1300);
    say({ state: "restarting" });
    await until(() => document.getElementById("hubrestart").open, 5000)
      .catch(() => fail("restarting drew no restart cover."));
    mock.hubAway = true;
    drop();
    await run(8000);
    if (await dp.evaluate(() => window.__downSeen)) fail("a planned restart put the down cover up.");
    mock.gateBoot = "boot-b";
    mock.hubAway = false;
    await until(() => !document.getElementById("hubrestart").open, 15000)
      .catch(() => fail("the restart cover did not clear on the new hub."));
    if (await dp.evaluate(() => window.__downSeen)) fail("the down cover showed as the planned restart ended.");
    await dp.evaluate(() => cancelAnimationFrame(window.__downWatch));
  } finally {
    await ctx.close();
  }

  // The reload. A worker has to be installed and holding the offline page first, which needs a page with atrium up.
  mock.serveSW = true;
  const sctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const sp = await sctx.newPage();
  sp.on("pageerror", e => errors.push(String(e)));
  try {
    await sp.goto(base, { waitUntil: "domcontentloaded" });
    const ready = await sp.waitForFunction(async () => {
      if (!navigator.serviceWorker || !navigator.serviceWorker.controller) return false;
      const reg = await navigator.serviceWorker.getRegistration();
      if (!reg || !reg.active || reg.active.state !== "activated" || reg.installing || reg.waiting) return false;
      return !!(await (await caches.open("atrium-down")).match("/down.html"));
    }, null, { timeout: slow(15000), polling: 250 }).then(() => true, () => false);
    if (!ready) {
      fail("the service worker did not take the page and keep down.html.");
    } else {
      await sp.waitForFunction(() => document.getElementById("conn").classList.contains("live"), null,
        { timeout: slow(15000) }).catch(() => {});
      const card0 = await sp.evaluate(() =>
        getComputedStyle(document.documentElement).getPropertyValue("--card-0").trim());
      mock.hubAway = true;
      drop();
      await sp.reload({ waitUntil: "load", timeout: slow(15000) })
        .catch(e => fail("a reload with atrium down did not load a page: " + e.message));
      const down = await sp.evaluate(() => ({
        title: document.title,
        text: document.body ? document.body.textContent : "",
        card0: getComputedStyle(document.documentElement).getPropertyValue("--card-0").trim(),
        board: !!document.getElementById("hubrestart")
      })).catch(e => ({ title: "", text: String(e) }));
      if (down.title !== "atrium is not running" || down.board) {
        fail("a reload with atrium down showed " + JSON.stringify(down.title) + ", not down.html.");
      }
      if (down.card0 && card0 && down.card0 !== card0) {
        fail("down.html wore " + down.card0 + ", not the board's " + card0 + ".");
      }
      const clockNow = () => sp.evaluate(() => document.getElementById("atriumdown-el").textContent).catch(() => "");
      await untilTrue(async () => /^down for \d+s$/.test(await clockNow()), 5000, "down.html's clock never drew").catch(() => {});
      const clock = await clockNow();
      if (!/^down for \d+s$/.test(clock)) fail("down.html's clock said " + JSON.stringify(clock));
      // Atrium comes back: the page reloads onto the board by itself.
      mock.hubAway = false;
      await sp.waitForFunction(() => !!document.getElementById("hubrestart"), null, { timeout: slow(15000) })
        .catch(() => fail("down.html did not reload onto the board once atrium answered."));
      await sp.waitForFunction(() => !document.getElementById("atriumdown").open, null, { timeout: slow(15000) })
        .catch(() => fail("the board came back from down.html with the down cover stuck up."));

      // A share in front of a stopped atrium answers 502: the same page.
      mock.page502 = true;
      await sp.reload({ waitUntil: "load", timeout: slow(15000) }).catch(() => {});
      const title = await sp.evaluate(() => document.title).catch(() => "");
      if (title !== "atrium is not running") fail("a 502 on reload showed " + JSON.stringify(title) + ", not down.html.");
      mock.page502 = false;
      await sp.waitForFunction(() => !!document.getElementById("hubrestart"), null, { timeout: slow(15000) })
        .catch(() => fail("down.html over a 502 did not reload onto the board once the page answered."));

      // A reload during a PLANNED restart says restarting, not down, and the
      // board it reloads onto puts the restart cover back until the new hub.
      await sp.waitForFunction(() => document.getElementById("conn").classList.contains("live"), null,
        { timeout: slow(15000) }).catch(() => fail("the board after down.html never went live."));
      await sp.waitForFunction(() => typeof hubIsHub !== "undefined" && hubIsHub, null, { timeout: slow(15000) });
      await sp.evaluate(() => flagSet("headsup", true));
      const say = state => {
        const line = "event: hub-restart\ndata: " + JSON.stringify(state) + "\n\n";
        openStreams.forEach(r => { try { if (!r.destroyed) r.write(line); } catch (e) {} });
      };
      say({ state: "countdown", seconds: 1 });
      await sp.waitForFunction(() => /restarts in 0s/.test((document.querySelector(".toast.hubgate b") || {}).textContent || ""),
        null, { timeout: slow(5000) }).catch(() => fail("the countdown never ran out."));
      say({ state: "restarting" });
      await sp.waitForFunction(() => document.getElementById("hubrestart").open, null, { timeout: slow(5000) })
        .catch(() => fail("restarting drew no restart cover before the reload."));
      mock.hubAway = true;
      drop();
      await sp.reload({ waitUntil: "load", timeout: slow(15000) }).catch(() => {});
      const planned = await sp.evaluate(() => ({
        title: document.title, text: document.body.textContent.replace(/\s+/g, " ")
      })).catch(() => ({ title: "", text: "" }));
      if (planned.title !== "atrium is restarting" || /not running/.test(planned.text)) {
        fail("a reload during a planned restart showed " + JSON.stringify(planned.title) + ": " + planned.text);
      }
      await sp.addInitScript(() => {
        new MutationObserver(list => {
          for (const m of list) if (m.target.id === "hubrestart" && m.target.open) window.coverWasUp = true;
        }).observe(document, { attributes: true, attributeFilter: ["open"], subtree: true });
      });
      mock.gateBoot = "boot-z";
      mock.hubAway = false;
      const back = await sp.waitForFunction(() => window.coverWasUp === true, null, { timeout: slow(15000) })
        .then(() => true, () => false);
      if (!back) fail("the board after a restart-time reload did not put the restart cover back.");
      await sp.waitForFunction(() => !document.getElementById("hubrestart").open &&
        !document.getElementById("atriumdown").open, null, { timeout: slow(15000) })
        .catch(() => fail("the restart cover did not clear after the restart-time reload."));
    }
    if (errors.length) fail("the atrium-down pages threw: " + errors.join(" | "));
  } finally {
    mock.serveSW = false;
    mock.page502 = false;
    mock.sseRetry = 0;
    mock.hubAway = false;
    mock.hubMode = wasHub;
    mock.gateBoot = "boot-a";
    await sctx.close();
  }
}

// A room whose claude login is revoked: a red `login needed` chip on its row in the rooms list and on its tile in the
// rooms dashboard, none on a room that is fine. Pressing it asks first and then sends DELETE /v1/login-needed naming
// the room. LOGIN_SHOTS is a directory for a picture, named by LOGIN_NAME. See js/rooms.js and
// internal/daemon/loginneeded.go.
async function loginNeededSection(browser, base) {
  const wasHub = mock.hubMode, was = mock.ALPHA.login_needed;
  mock.hubMode = true;
  mock.ALPHA.login_needed = "claude needs a login on this machine. run /login in any session here";
  const shots = process.env.LOGIN_SHOTS || "", name = process.env.LOGIN_NAME || "login-needed-after";
  const errors = [];
  const lifts = [];
  try {
    const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(String(e)));
    await p.route("**/v1/login-needed", route => {
      lifts.push({ method: route.request().method(), room: route.request().headers()["x-atrium-room"] || "" });
      route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ login_needed: null }) });
    });
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof loginBadge === "function" && typeof loadHubRooms === "function",
      null, { timeout: slow(15000) });
    await p.evaluate(() => switchView("runners")); // the tab may sit in the `...` menu at this width
    await p.waitForFunction(() => hubIsHub && !!document.querySelector("#room-list .roomrow .loginlift"),
      null, { timeout: slow(10000) });
    const chips = await p.evaluate(() => Array.from(document.querySelectorAll("#room-list .roomrow")).map(r => ({
      room: r.querySelector(".roomname").textContent.trim(),
      chip: Array.from(r.querySelectorAll(".loginlift")).map(c => c.textContent.trim()).join("|") })));
    const alpha = chips.find(c => c.room === "alpha");
    if (!alpha || alpha.chip !== "login needed") fail("loginNeeded: alpha's row says " + JSON.stringify(alpha));
    if (chips.some(c => c.room !== "alpha" && c.chip)) fail("loginNeeded: a room that is fine wears the chip: " + JSON.stringify(chips));
    if (shots) await p.locator("#room-list").screenshot({ path: path.join(shots, name + ".png") }).catch(() => {});
    const tip = await p.evaluate(() => document.querySelector("#room-list .loginlift").dataset.tip);
    if (!/run \/login/.test(tip)) fail("loginNeeded: the tip does not say what to do: " + tip);
    await p.click("#room-list .loginlift");
    await p.waitForSelector("#ask[open]", { timeout: slow(5000) });
    if (lifts.length) fail("loginNeeded: lifted before it asked.");
    await p.click('#ask-actions button:has-text("lift it")');
    await untilTrue(() => lifts.length > 0, 5000, "loginNeeded: the lift was never sent");
    if (lifts.length !== 1 || lifts[0].method !== "DELETE" || lifts[0].room !== "alpha") {
      fail("loginNeeded: the lift sent " + JSON.stringify(lifts));
    }
    await ctx.close();
    if (errors.length) fail("page errors: " + errors.join("; "));
  } finally {
    mock.hubMode = wasHub;
    if (was === undefined) delete mock.ALPHA.login_needed; else mock.ALPHA.login_needed = was;
  }
}

// ── nothing here polls ───────────────────────────────────────────────────────
//
// The walk drawer's findings, the `rooms` event's follow-up and the settling re-check of /v1/health are told by an
// event, and none asks on a clock.
async function pollsGoneSection(browser, base) {
  const was = mock.tasksMode, wasB = mock.mockBroadcast, wasHub = mock.hubMode, wasRoomG = mock.roomGAttached;
  const id = "land-pgone";
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "atrium-pgone-"));
  fs.mkdirSync(path.join(dir, "findings"));
  fs.writeFileSync(path.join(dir, "findings", "01-high-a.go-L10.txt"),
    "HIGH a.go line 10: something\n\na comment\n\nEvidence\nx\n");
  mock.walkDirs[id] = dir;
  mock.tasksMode = "land";
  mock.mockBroadcast = false;
  mock.landList = [landCard(id, { supervised: true, worktree: "/walk/" + id })];
  mock.landPerms = [];
  const errors = [];
  // Every page here runs on a fake clock: the quiet spells that prove nothing polls are moved through, not waited out.
  // The real pause after each move lets a request the page made be counted.
  const run = async (p, ms) => { await p.clock.runFor(ms); await new Promise(r => setTimeout(r, 100)); };
  try {
    // (a) The walk drawer open for longer than the old 3s: no repeated request. An event for the card reads it.
    const ctx = await landContext(browser);
    const counts = countRequests(ctx);
    await ctx.addInitScript(() => {
      const Real = window.WebSocket;
      window.WebSocket = function (url, protocols) {
        if (!/\/attach(\?|$)/.test(url)) return new Real(url, protocols);
        const s = { url, readyState: 0, binaryType: "arraybuffer", onopen: null, onclose: null, onmessage: null,
          onerror: null, send() {}, close() { this.readyState = 3; } };
        setTimeout(() => { s.readyState = 1; if (s.onopen) s.onopen({}); }, 0);
        return s;
      };
      Object.assign(window.WebSocket, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 });
    });
    try {
      await ctx.clock.install();
      const p = await ctx.newPage();
      p.on("pageerror", e => errors.push(String(e)));
      await p.goto(base, { waitUntil: "domcontentloaded" });
      await p.waitForSelector('#stack-list .stackrow[data-id="' + id + '"]', { state: "attached", timeout: slow(15000) });
      await attachRetry(p, { unit: "pollsGone", id, fake: true, check: id => !!document.querySelector("#t-walk:not([hidden])") && !!dock.tenant && dock.taskId === id });
      await p.click("#t-walk");
      await p.waitForSelector("#walk-drawer .wk-row", { timeout: slow(10000) });
      await run(p, 500);
      const listed = () => (counts.get("/v1/tasks/" + id + "/files/list") || 0);
      const n0 = listed();
      await run(p, 7000);
      if (listed() !== n0) fail("pollsGone: the open walk drawer read the folder " + (listed() - n0) + " times in 7s with no event");
      fs.writeFileSync(path.join(dir, "findings", "02-low-b.go-L2.txt"), "LOW b.go line 2: other\n\nanother\n\nEvidence\ny\n");
      mockSay("task", JSON.stringify({ id }));
      await p.waitForFunction(() => dock.items.length === 2, null, { timeout: slow(5000) })
        .catch(() => fail("pollsGone: an event for the card did not make the drawer read the folder again"));
    } finally {
      await ctx.close();
    }

    // (b) `rooms` with a payload paints with no fetch, and without `attached` still fetches.
    mock.hubMode = true;
    mock.roomGAttached = false;
    const ctx2 = await browser.newContext({ viewport: { width: 1400, height: 900 } });
    const c2 = countRequests(ctx2);
    try {
      await ctx2.clock.install();
      const p = await ctx2.newPage();
      p.on("pageerror", e => errors.push(String(e)));
      const streams0 = hubStreams.length;
      await p.goto(base, { waitUntil: "domcontentloaded" });
      await p.waitForFunction(() => typeof hubRooms !== "undefined" && hubRooms.length === 1, null, { timeout: slow(15000) });
      // The event below goes to the streams open now, so the page's hub stream has to be one of them.
      await untilTrue(() => hubStreams.length > streams0, 5000, "the hub event stream", 50).catch(() => {});
      if (hubStreams.length <= streams0) fail("pollsGone: the page never opened its hub event stream");
      await run(p, 2500);
      c2.clear();
      const inv = [Object.assign({ transport: "direct", attached: true, first_seen: "2026-09-19T06:00:00Z" }, mock.ALPHA),
        Object.assign({ transport: "direct", attached: true, first_seen: "2026-09-19T06:00:00Z" }, mock["ROOM-G"])];
      hubStreams.forEach(r => { try { r.write("event: rooms\ndata: " + JSON.stringify({
        rooms: ["alpha", "room-g"], attached: [mock.ALPHA, mock["ROOM-G"]], inventory: inv, durable: true }) + "\n\n"); } catch (e) {} });
      await p.waitForFunction(() => hubRooms.length === 2, null, { timeout: slow(5000) })
        .catch(() => fail("pollsGone: a rooms event with a payload did not paint the second room"));
      await run(p, 700);
      if (c2.get("/_hub/rooms") || c2.get("/_hub/inventory")) {
        fail("pollsGone: a rooms event with a payload still fetched: " + topCounts(c2));
      }
      await run(p, 2500);
      c2.clear();
      hubStreams.forEach(r => { try { r.write("event: rooms\ndata: {}\n\n"); } catch (e) {} });
      await run(p, 1200);
      if (!c2.get("/_hub/rooms")) fail("pollsGone: a rooms event without `attached` did not fall back to fetching");
    } finally {
      await ctx2.close();
      mock.hubMode = wasHub;
      mock.roomGAttached = wasRoomG;
    }

    // (c) `health`: halted shows the halt, settling then clear ends it, and nothing re-reads /v1/health.
    mock.mockBroadcast = false;
    const ctx3 = await browser.newContext({ viewport: { width: 1400, height: 900 } });
    const c3 = countRequests(ctx3);
    try {
      await ctx3.clock.install();
      const p = await ctx3.newPage();
      p.on("pageerror", e => errors.push(String(e)));
      await p.goto(base, { waitUntil: "domcontentloaded" });
      await p.waitForSelector("#stack-list .stackrow", { state: "attached", timeout: slow(15000) });
      await p.waitForSelector("#conn.live", { timeout: slow(10000) });
      await run(p, 2500);
      await p.waitForFunction(() => !refreshTimer && !refreshInFlight && !refreshDirty, null, { timeout: slow(10000) });
      c3.clear();
      const say = h => mockSay("health", JSON.stringify(h));
      const halt = () => p.evaluate(() => { const e = document.getElementById("halted");
        return e.style.display === "flex" ? e.textContent : ""; });
      say({ halted: true, settling: false, cause: "disk full" });
      await p.waitForFunction(() => document.getElementById("halted").style.display === "flex", null, { timeout: slow(5000) })
        .catch(() => fail("pollsGone: a health event with halted showed no halt"));
      if (!/disk full/.test(await halt())) fail("pollsGone: the halt did not say why");
      say({ halted: false, settling: true });
      await p.waitForFunction(() => document.getElementById("halted").style.display === "none", null, { timeout: slow(5000) })
        .catch(() => fail("pollsGone: a health event without halted left the halt up"));
      await run(p, 6500);
      say({ halted: false, settling: false });
      await run(p, 500);
      if (c3.get("/v1/health")) fail("pollsGone: /v1/health was read " + c3.get("/v1/health") + " times while events said it all");
    } finally {
      await ctx3.close();
    }
  } finally {
    mock.tasksMode = was;
    mock.mockBroadcast = wasB;
    mock.hubMode = wasHub;
    mock.landList = [];
    delete mock.walkDirs[id];
    try { fs.rmSync(dir, { recursive: true, force: true }); } catch (e) {}
  }
  if (errors.length) fail("pollsGone: the page threw: " + errors.join(" | "));
  console.log("pollsGone: ok");
}

// findingsProbe: a card holding no findings folder is asked once per session, not on every attach. A card with one is
// still probed and still gets its walk button. The card record carries no marker for a bare review folder, so the miss
// is cached by card id.
async function findingsProbeSection(browser, base) {
  const was = mock.tasksMode, wasB = mock.mockBroadcast;
  const plain = "land-fp-plain", review = "land-fp-review";
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "atrium-fp-"));
  fs.mkdirSync(path.join(dir, "findings"));
  fs.writeFileSync(path.join(dir, "findings", "01-high-a.go-L10.txt"),
    "HIGH a.go line 10: something\n\na comment\n\nEvidence\nx\n");
  mock.walkDirs[review] = dir;
  mock.tasksMode = "land";
  mock.mockBroadcast = false;
  mock.landList = [landCard(plain, { supervised: true, worktree: "/walk/" + plain }),
    landCard(review, { supervised: true, worktree: "/walk/" + review })];
  mock.landPerms = [];
  const errors = [];
  const ctx = await landContext(browser);
  const counts = countRequests(ctx);
  try {
    // The daemon's answer for a missing folder inside the card.
    await ctx.route(u => u.pathname === "/v1/tasks/" + plain + "/files/list", r =>
      r.fulfill({ status: 404, contentType: "application/json", body: '{"error":"not found"}' }));
    await ctx.addInitScript(() => {
      const Real = window.WebSocket;
      window.WebSocket = function (url, protocols) {
        if (!/\/attach(\?|$)/.test(url)) return new Real(url, protocols);
        const s = { url, readyState: 0, binaryType: "arraybuffer", onopen: null, onclose: null, onmessage: null,
          onerror: null, send() {}, close() { this.readyState = 3; } };
        setTimeout(() => { s.readyState = 1; if (s.onopen) s.onopen({}); }, 0);
        return s;
      };
      Object.assign(window.WebSocket, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 });
    });
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(String(e)));
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForSelector('#stack-list .stackrow[data-id="' + plain + '"]', { state: "attached", timeout: slow(15000) });
    const listed = id => (counts.get("/v1/tasks/" + id + "/files/list") || 0);
    const settle = () => new Promise(r => setTimeout(r, 300));
    for (const id of [plain, review, plain, review, plain]) { await p.evaluate(x => attachTask(x), id); await settle(); }
    if (listed(plain) !== 1) fail("findingsProbe: a card with no findings was probed " + listed(plain) + " times over 3 attaches, want 1");
    if (listed(review) < 1) fail("findingsProbe: a card holding findings was never probed");
    await p.evaluate(x => attachTask(x), review);
    await p.waitForSelector("#t-walk:not([hidden])", { timeout: slow(10000) })
      .catch(() => fail("findingsProbe: the card holding findings lost its walk button"));
  } finally {
    await ctx.close();
    mock.tasksMode = was;
    mock.mockBroadcast = wasB;
    mock.landList = [];
    delete mock.walkDirs[review];
    try { fs.rmSync(dir, { recursive: true, force: true }); } catch (e) {}
  }
  if (errors.length) fail("findingsProbe: the page threw: " + errors.join(" | "));
  console.log("findingsProbe: ok");
}

// transportChips: the Rooms tab's transport chip wears a colour and an icon per transport, and the warning colour with
// the word "fallback" when the room is on a later rung. TRANSPORT_SHOTS=dir writes the light and dark PNGs.
async function transportChipsSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", e => errors.push(String(e)));
  await p.addInitScript(() => localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true })));
  try {
    await p.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof transportBadge === "function" && !document.getElementById("rooms").hidden,
      null, { timeout: slow(15000) });
    const got = await p.evaluate(() => {
      const host = document.createElement("div");
      host.id = "tp-probe";
      host.style.cssText = "position:fixed;left:20px;top:20px;z-index:99999;padding:12px;display:flex;gap:10px;" +
        "background:var(--bg-1);";
      host.innerHTML = [["ziti"], ["direct"], ["zrok"], ["ziti", true], ["direct", true], ["local"]]
        .map(a => transportBadge(a[0], a[1])).join("");
      document.body.appendChild(host);
      return [...host.children].map(c => {
        const cs = getComputedStyle(c);
        return { cls: c.className, text: c.textContent.trim(), svg: c.querySelectorAll("svg").length,
          color: cs.color, bg: cs.backgroundColor };
      });
    });
    const [ziti, mtls, zrok, zitiFb, mtlsFb, local] = got;
    if (!ziti.cls.includes("tp-ziti") || ziti.svg !== 1 || ziti.text !== "ziti") fail("ziti chip: " + JSON.stringify(ziti));
    if (!mtls.cls.includes("tp-mtls") || mtls.svg !== 1 || mtls.text !== "mTLS") fail("mTLS chip: " + JSON.stringify(mtls));
    if (!zrok.cls.includes("tp-zrok") || zrok.svg !== 1 || zrok.text !== "zrok") fail("zrok chip: " + JSON.stringify(zrok));
    if (new Set([ziti.color, mtls.color, zrok.color]).size !== 3) fail("the three transports share a colour: " + JSON.stringify(got));
    for (const f of [zitiFb, mtlsFb]) {
      if (!f.cls.includes("warn") || !/fallback$/.test(f.text)) fail("a fallback chip lacks warn or the word: " + JSON.stringify(f));
    }
    if (zitiFb.color !== mtlsFb.color) fail("fallback chips do not share the warning colour: " + JSON.stringify([zitiFb, mtlsFb]));
    if (zitiFb.color === ziti.color) fail("a fallback ziti chip still wears the ziti colour");
    if (local.svg !== 0 || local.cls.includes("tp-")) fail("the local chip should stay plain: " + JSON.stringify(local));

    const shots = process.env.TRANSPORT_SHOTS || "";
    const css = fs.readFileSync(path.join(__dirname, "../../internal/api/web/css/themes.css"), "utf8");
    const skins = [""].concat([...css.matchAll(/^ {2}:root\[data-skin="([a-z]+)"\] \{\s*$/gm)].map(m => m[1]));
    const lights = [];
    for (const skin of skins) {
      await p.evaluate(sk => applySkin(sk), skin);
      const probe = await p.evaluate(() => {
        const chan = s => {
          const v = s.match(/[\d.]+(?:e-?\d+)?/g).map(Number);
          return s.startsWith("color(") ? v.map((x, i) => i < 3 ? x * 255 : x) : v;
        };
        const lin = v => (v /= 255) <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
        const lum = c => 0.2126 * lin(c[0]) + 0.7152 * lin(c[1]) + 0.0722 * lin(c[2]);
        const host = document.getElementById("tp-probe");
        const under = chan(getComputedStyle(host).backgroundColor);
        const flatOver = (c, bgc) => { const b = chan(bgc), a = b.length > 3 ? b[3] : 1; return [0, 1, 2].map(i => b[i] * a + under[i] * (1 - a)); };
        const ratio = (a, b) => (Math.max(lum(a), lum(b)) + 0.05) / (Math.min(lum(a), lum(b)) + 0.05);
        const marks = [...host.querySelectorAll(".chip.tp-zrok:not(.warn), .chip.tp-ziti:not(.warn)")].map(c => {
          const bg = flatOver(c, getComputedStyle(c).backgroundColor);
          if (c.classList.contains("tp-zrok")) {
            const fill = getComputedStyle(c.querySelector("svg path")).fill;
            return { mark: "zrok", fill, ratio: ratio(chan(fill), bg) };
          }
          const ring = getComputedStyle(c.querySelector("svg circle")).stroke;
          return { mark: "ziti", fill: "ring " + ring, ratio: ratio(chan(ring), bg) };
        });
        return {
          marks,
          light: lum(under) > 0.4,
          chips: [...host.querySelectorAll(".chip.tp-ziti:not(.warn), .chip.tp-mtls:not(.warn), .chip.tp-zrok:not(.warn)")].map(c => {
            const cs = getComputedStyle(c);
            const bg = chan(cs.backgroundColor), a = bg.length > 3 ? bg[3] : 1;
            const flat = [0, 1, 2].map(i => bg[i] * a + under[i] * (1 - a));
            const fg = chan(cs.color);
            const hi = Math.max(lum(flat), lum(fg)), lo = Math.min(lum(flat), lum(fg));
            return { color: cs.color, ratio: (hi + 0.05) / (lo + 0.05), cls: c.className };
          }),
        };
      });
      const name = skin || "default";
      if (new Set(probe.chips.map(c => c.color)).size !== 3) fail("skin " + name + " collapsed the transport colours: " + JSON.stringify(probe.chips));
      for (const c of probe.chips) {
        if (c.ratio < 4.5) fail("skin " + name + " " + c.cls + " reads " + c.ratio.toFixed(2) + ":1, under 4.5:1");
      }
      if (probe.marks.length !== 2) fail("skin " + name + " drew " + probe.marks.length + " marks to check, expected zrok and ziti");
      for (const m of probe.marks) {
        if (m.ratio < 3) fail("skin " + name + " " + m.mark + " mark (" + m.fill + ") reads " + m.ratio.toFixed(2) + ":1, under 3:1");
      }
      if (probe.light) lights.push(name);
      if (shots) {
        fs.mkdirSync(shots, { recursive: true });
        await p.locator("#tp-probe").screenshot({ path: path.join(shots, `transport-chips-${name}.png`) });
      }
    }
    if (lights.length < 4) fail("fewer than four light skins found, so the contrast check proved little: " + lights);
    if (errors.length) fail("page errors: " + errors.join("; "));
  } finally {
    await ctx.close();
  }
}

// pathBadges: the Rooms tab draws one badge per transport kind, in the fixed order direct, ziti, zrok, wearing the state
// the room reported: on solid, up outlined, down the warning colour, none and unlistened grey, with the reason in the tip.
// A room that reports nothing draws nothing. PATHS_SHOTS=dir writes the room rows without (before) and with (after) them.
async function pathBadgesSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1100, height: 700 } });
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", e => errors.push(String(e)));
  await p.addInitScript(() => localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true })));
  try {
    await p.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof pathBadges === "function" && !document.getElementById("rooms").hidden,
      null, { timeout: slow(15000) });
    const got = await p.evaluate(() => {
      const draw = ps => {
        const h = document.createElement("div");
        h.innerHTML = pathBadges(ps);
        document.body.appendChild(h);
        return [...h.querySelectorAll(".chip.pth")].map(c => ({ cls: c.className, text: c.textContent, tip: c.dataset.tip,
          bg: getComputedStyle(c).backgroundColor, color: getComputedStyle(c).color }));
      };
      return {
        none: pathBadges(undefined) + pathBadges([]),
        mixed: draw([{ kind: "zrok", state: "none" }, { kind: "ziti", state: "down", addr: "atrium-hub", last_error: "no answer" },
          { kind: "direct", state: "on", addr: "h:7779" }, { kind: "direct", state: "up", rtt_ms: 4 }]),
        every: draw([{ kind: "direct", state: "on" }, { kind: "ziti", state: "up", rtt_ms: 7 }, { kind: "zrok", state: "unlistened",
          last_error: "the hub is not listening on zrok" }]),
        hostile: draw([{ kind: "direct", state: "down", last_error: '"><img src=x onerror=alert(1)>' }]),
      };
    });
    if (got.none !== "") fail("a room that reports no paths drew badges: " + got.none);
    if (got.mixed.map(c => c.text).join() !== "direct,ziti,zrok") fail("badges are not one per kind in the fixed order: " + JSON.stringify(got.mixed));
    if (!got.mixed[0].cls.includes("pth-on")) fail("the live rung should win its kind: " + got.mixed[0].cls);
    if (!got.mixed[1].cls.includes("pth-down") || !/no answer/.test(got.mixed[1].tip)) fail("a down path lacks its class or reason: " + JSON.stringify(got.mixed[1]));
    if (!got.mixed[2].cls.includes("pth-none") || !/no way to dial/.test(got.mixed[2].tip)) fail("none: " + JSON.stringify(got.mixed[2]));
    if (!got.every[1].cls.includes("pth-up") || !/7 ms/.test(got.every[1].tip)) fail("up: " + JSON.stringify(got.every[1]));
    if (!got.every[2].cls.includes("pth-unlistened") || !/not listening/.test(got.every[2].tip)) fail("unlistened: " + JSON.stringify(got.every[2]));
    if (new Set(got.every.map(c => c.bg + "|" + c.color)).size !== 3) fail("on, up and unlistened look alike: " + JSON.stringify(got.every));
    if (got.hostile.length !== 1 || !/onerror/.test(got.hostile[0].tip)) fail("a path error was not kept as inert text: " + JSON.stringify(got.hostile));
    const mt = await p.evaluate(() => {
      const draw = ps => { const h = document.createElement("div"); h.innerHTML = pathBadges(ps); return [...h.querySelectorAll(".chip.pth")].map(c => ({ text: c.textContent, tip: c.dataset.tip })); };
      return { yes: draw([{ kind: "direct", state: "on", mtls: true, rtt_ms: 3 }, { kind: "ziti", state: "up", rtt_ms: 30, stale: true }]),
        no: draw([{ kind: "direct", state: "up" }]), drift: latencyRow("k", { drift_p99_ms: 2.1, drift_series_ms: [] }) };
    });
    if (mt.yes[0].text !== "mTLS" || !/connect time 3 ms/.test(mt.yes[0].tip)) fail("a rung with a client cert should read mTLS with its connect time: " + JSON.stringify(mt.yes[0]));
    if (mt.no[0].text !== "direct") fail("a direct rung without a client cert must not claim mTLS: " + JSON.stringify(mt.no));
    if (!/last measured connect time 30 ms/.test(mt.yes[1].tip)) fail("a stale rtt should say so: " + JSON.stringify(mt.yes[1]));
    if (!/timer drift/.test(mt.drift) || /<span>lag /.test(mt.drift) || !/Not network latency/.test(mt.drift)) fail("the lag tile should be timer drift and say it is not latency: " + mt.drift);
    const injected = await p.evaluate(() => !!document.querySelector("img[src=x]"));
    if (injected) fail("a path error from a room became markup");

    const shots = process.env.PATHS_SHOTS || "";
    const rows = await p.evaluate(() => {
      const h = document.createElement("div");
      h.id = "pth-rows";
      h.style.cssText = "position:fixed;left:10px;top:10px;width:900px;z-index:99999;background:var(--bg-1);padding:8px";
      document.body.appendChild(h);
      return ROOMS_DEMO_SET.length;
    });
    const paint = () => p.evaluate(() => { document.getElementById("pth-rows").innerHTML = ROOMS_DEMO_SET.map(r => roomRow(Object.assign({ attached: true }, r))).join(""); return document.querySelectorAll("#pth-rows .roomrow .pth").length; });
    if ((await paint()) < rows * 2) fail("the demo room rows carry no path badges");
    if (shots) {
      fs.mkdirSync(shots, { recursive: true });
      await p.evaluate(() => { window.__pb = pathBadges; window.pathBadges = () => ""; });
      await paint();
      await p.locator("#pth-rows").screenshot({ path: path.join(shots, "path-badges-before.png") });
      await p.evaluate(() => { window.pathBadges = window.__pb; });
      await paint();
      await p.locator("#pth-rows").screenshot({ path: path.join(shots, "path-badges-after.png") });
    }
    if (errors.length) fail("page errors: " + errors.join("; "));
  } finally {
    await ctx.close();
  }
}

// transportToggle: ziti and zrok badges on a room row are switches. An off transport reads off, a transport whose dials
// keep failing is flagged hot, and pressing a badge asks the room, through the hub, to turn that transport off or on
// (POST /v1/link/transports with the room header). The room's refusal is shown as it was said. direct has no switch.
// TOGGLE_SHOTS=dir writes the room rows before (no states, no switch) and after.
async function transportToggleSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1100, height: 400 } });
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", e => errors.push(String(e)));
  await p.addInitScript(() => localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "transport-off": true })));
  const calls = [];
  await p.route("**/v1/link/transports", route => {
    const req = route.request();
    calls.push({ room: req.headers()["x-atrium-room"], body: req.postData() });
    if (/"zrok"/.test(req.postData())) {
      return route.fulfill({ status: 409, contentType: "application/json",
        body: JSON.stringify({ error: "refused: zrok is this room's last working path to the hub, so it stays on" }) });
    }
    return route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
  });
  try {
    await p.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof pathBadges === "function" && !document.getElementById("rooms").hidden,
      null, { timeout: slow(15000) });
    const rooms = [
      { name: "room-d", transport: "direct", via: "direct", attached: true, paths: [{ kind: "direct", state: "on", mtls: true, addr: "h:7779" },
        { kind: "ziti", state: "off" }, { kind: "zrok", state: "none" }] },
      { name: "room-a", transport: "ziti", via: "ziti", attached: true, paths: [{ kind: "direct", state: "up", mtls: true },
        { kind: "ziti", state: "on", hammering: true, last_error: "connection refused" }, { kind: "zrok", state: "up" }] },
    ];
    await p.evaluate(rs => {
      window.__rooms = rs;
      const h = document.createElement("div");
      h.id = "tt-rows";
      h.style.cssText = "position:fixed;left:10px;top:10px;width:900px;z-index:99999;background:var(--bg-1);padding:8px";
      document.body.appendChild(h);
      window.__paint = () => { h.innerHTML = window.__rooms.map(r => roomRow(r)).join(""); };
      window.__paint();
    }, rooms);
    const chips = await p.evaluate(() => [...document.querySelectorAll("#tt-rows .roomrow")].map(r => [...r.querySelectorAll(".chip.pth")].map(c => ({
      tag: c.tagName, cls: c.className, text: c.textContent.replace(/\s+/g, " ").trim(), kind: c.dataset.kind || "", on: c.dataset.on || "" }))));
    const [roomD, mini] = chips;
    if (roomD[0].tag !== "SPAN" || roomD[0].cls.includes("pthtoggle")) fail("direct must have no switch: " + JSON.stringify(roomD[0]));
    if (!roomD[1].cls.includes("pth-off") || roomD[1].tag !== "BUTTON" || roomD[1].on !== "1" || !/ziti off/.test(roomD[1].text)) {
      fail("an off ziti should read off and offer to turn on: " + JSON.stringify(roomD[1]));
    }
    if (roomD[2].tag !== "SPAN") fail("a kind the room cannot dial has a switch: " + JSON.stringify(roomD[2]));
    if (!mini[1].cls.includes("hot") || !/!/.test(mini[1].text)) fail("a hammering transport is not flagged: " + JSON.stringify(mini[1]));
    if (mini[1].on !== "0") fail("a live ziti should offer to turn off: " + JSON.stringify(mini[1]));

    const shots = process.env.TOGGLE_SHOTS || "";
    if (shots) {
      fs.mkdirSync(shots, { recursive: true });
      await p.evaluate(() => {
        // BEFORE: the badges as they were drawn, a state each and no switch.
        window.__after = pathBadges;
        window.pathBadges = ps => window.__after((ps || []).map(x => ({ kind: x.kind, state: x.state === "off" ? "none" : x.state, addr: x.addr, mtls: x.mtls })));
        window.__paint();
      });
      await p.locator("#tt-rows").screenshot({ path: path.join(shots, "transport-toggle-before.png") });
      await p.evaluate(() => { window.pathBadges = window.__after; window.__paint(); });
      await p.locator("#tt-rows").screenshot({ path: path.join(shots, "transport-toggle-after.png") });
    }

    await p.locator("#tt-rows .roomrow:nth-child(1) .pthtoggle").click();
    await untilTrue(() => calls.length >= 1, 5000, "the ziti toggle").catch(() => {});
    if (!calls[0] || calls[0].room !== "room-d" || calls[0].body !== JSON.stringify({ transport: "ziti", on: true })) {
      fail("turning ziti on asked the wrong thing: " + JSON.stringify(calls[0]));
    }
    // The refusal is shown as the room said it.
    await p.locator("#tt-rows .roomrow:nth-child(2) .pthtoggle").nth(1).click();
    await untilTrue(() => calls.length >= 2, 5000, "the zrok toggle").catch(() => {});
    if (!calls[1] || calls[1].room !== "room-a" || calls[1].body !== JSON.stringify({ transport: "zrok", on: false })) {
      fail("turning zrok off asked the wrong thing: " + JSON.stringify(calls[1]));
    }
    await p.waitForFunction(() => /last working path to the hub/.test(document.body.innerText), null, { timeout: slow(5000) })
      .catch(() => fail("the room's refusal was not shown"));
    if (errors.length) fail("page errors: " + errors.join("; "));
  } finally {
    await ctx.close();
  }
}

// hubTransports: the atrium connections pane lists the hub's transports that are on (ziti board, room link, CI hook, zrok
// share) in its configured list, and offers the ones that are off in the Access Atrium menu. Turning one on or off PUTs
// {name, on, service, identity} to /_hub/transports, a flag seed is named, a 409 refusal is shown as the hub said it, and
// a 403 makes the rows read-only.
async function hubTransportsSection(browser, base) {
  const tag = "hubTransports: ";
  const open = async (mode) => {
    const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
    const st = { puts: [], gets: 0, on: false, zrok: false };
    const view = () => ({ transports: [
      { name: "board-ziti", label: "Board over ziti", kind: "board-ziti", on: st.on, state: st.on ? "bound" : "off", service: "atrium-board",
        default_service: "atrium-board", identity: "", identity_used: "/ids/hub.json", seeded: ["on"], switchable: true },
      { name: "room-ziti", label: "Room link over ziti", kind: "ziti", on: true, state: "failing", last_error: "controller unreachable",
        service: "atrium-hub", default_service: "atrium-hub", identity: "", identity_used: "/ids/hub.json", switchable: true },
      { name: "ci-hook", label: "CI hook", kind: "ci-hook", on: false, state: "off", service: "ziti-hook", default_service: "ziti-hook",
        identity: "", identity_used: "/ids/hub.json", switchable: true },
      { name: "room-zrok", label: "Room link over zrok", kind: "zrok", on: st.zrok, state: st.zrok ? "bound" : "off", service: "",
        default_service: "", identity: "", identity_used: "", seeded: ["on"], switchable: true, no_service: true,
        detail: "share abcd..., env zEnv1 at https://api.zrok.io" },
    ] });
    await ctx.route("**/_hub/rooms", route => route.fulfill(mode === "none" ? { status: 404, body: "" }
      : { contentType: "application/json", body: JSON.stringify({ rooms: [{ name: "m1" }] }) }));
    await ctx.route("**/_hub/transports", route => {
      const req = route.request();
      if (mode === "none") return route.fulfill({ status: 404, body: "" });
      if (req.method() === "PUT") {
        if (mode === "remote") return route.fulfill({ status: 403, contentType: "application/json", body: JSON.stringify({ error: "only from the hub's machine" }) });
        const b = JSON.parse(req.postData());
        st.puts.push(b);
        if (b.name === "room-ziti") {
          return route.fulfill({ status: 409, contentType: "application/json", body: JSON.stringify({ error: "refused: room-a reaches this hub only over ziti" }) });
        }
        if (b.name === "board-ziti") st.on = !!b.on;
        if (b.name === "room-zrok") st.zrok = !!b.on;
      } else st.gets++;
      return route.fulfill({ contentType: "application/json", body: JSON.stringify(view()) });
    });
    const errors = [];
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(String(e)));
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForSelector("#stack-list .stackrow, #term-list .card.tab", { state: "attached", timeout: slow(15000) });
    await p.waitForFunction(() => new Promise(r => requestAnimationFrame(() => r(!!document.getElementById("gear").onclick))),
      null, { timeout: slow(20000), polling: 10 });
    return { ctx, p, st, errors };
  };
  const showPane = async p => {
    await p.click("#gear");
    await p.evaluate(() => showSettingsPane("atrium connections"));
  };
  const row = n => '#access [data-transport="' + n + '"]';
  let h = await open("hub");
  try {
    const { p, st } = h;
    await showPane(p);
    await p.waitForSelector(row("room-ziti"), { timeout: slow(10000) });
    const a = await p.evaluate(() => [...document.querySelectorAll("#access [data-transport]")].map(r => ({
      name: r.dataset.transport, text: r.textContent.replace(/\s+/g, " ") })));
    if (a.map(x => x.name).join("|") !== "room-ziti") fail(tag + "only a transport that is on is configured, the rows were " + JSON.stringify(a));
    if (!/Failing/.test(a[0].text) || !/controller unreachable/.test(a[0].text)) fail(tag + "a failing transport shows no reason: " + a[0].text);
    const menu = async group => {
      await p.evaluate(g => { accessUI.menu = ""; accessToggleMenu(g); }, group);
      return p.evaluate(() => [...document.querySelectorAll(".ac-drop .ac-opt")].map(o => o.textContent.replace(/\s+/g, " ")));
    };
    const m = [...await menu("rooms"), ...await menu("board")];
    for (const want of ["Board over ziti", "Room link over zrok"]) {
      if (!m.some(x => x.includes(want))) fail(tag + "the menu does not offer " + want + ": " + JSON.stringify(m));
    }
    if (m.some(x => x.includes("Room link over ziti"))) fail(tag + "the menu offers a transport that is already on: " + JSON.stringify(m));
    if (await p.evaluate(() => accessWays(AC_GROUPS.find(g => g.k === "ci")).length) !== 1) fail(tag + "the webhook group has more than one way in.");
    const metas = await p.evaluate(() => [
      { kind: "zrok", mode: "public", serves: "board" },
      { kind: "address", mode: "mtls", serves: "board", url: "127.0.0.1:7791" },
      { kind: "ziti", serves: "both", identity: "id.json", url: "https://c:1280" }
    ].map(e => { const d = document.createElement("div"); d.innerHTML = accessEntry(e); return d.querySelector(".ac-sb").textContent; }));
    const wantMetas = ["zrok public, serves board", "my own address mtls, serves board", "OpenZiti, serves both"];
    if (JSON.stringify(metas) !== JSON.stringify(wantMetas)) fail(tag + "access meta lines had stray separators: " + JSON.stringify(metas));

    await menu("rooms");
    await p.click('.ac-drop button:has-text("Room link over zrok")');
    await p.waitForSelector(row("room-zrok"), { timeout: slow(5000) }).catch(() => fail(tag + "turning zrok on did not show."));
    const zrok = await p.evaluate(sel => ({ text: document.querySelector(sel + " .ac-det").dataset.tip.replace(/\s+/g, " "),
      inputs: document.querySelectorAll(sel + " input").length, edit: document.querySelectorAll(sel + ' button[aria-label="edit"]').length }), row("room-zrok"));
    if (!zrok.text.includes("share abcd..., env zEnv1 at https://api.zrok.io")) fail(tag + "the zrok row shows no share or env: " + zrok.text);
    if (zrok.inputs || zrok.edit) fail(tag + "the zrok row has a service or identity box: " + JSON.stringify(zrok));
    const zp = st.puts.find(x => x.name === "room-zrok");
    if (!zp || zp.on !== true || "service" in zp || "identity" in zp) fail(tag + "the zrok PUT was " + JSON.stringify(zp));
    st.puts.length = 0;

    await menu("board");
    await p.click('.ac-drop button:has-text("Board over ziti")');
    await p.waitForSelector(row("board-ziti"), { timeout: slow(5000) }).catch(() => fail(tag + "turning the board on did not show."));
    if (!st.puts[0] || st.puts[0].name !== "board-ziti" || st.puts[0].on !== true) fail(tag + "turn on PUT " + JSON.stringify(st.puts));
    const seeded = await p.evaluate(sel => document.querySelector(sel + " .ac-flag").dataset.tip, row("board-ziti"));
    if (!/Set by flag: on/.test(seeded)) fail(tag + "a seeded value is not named: " + seeded);
    await p.click(row("room-ziti") + " [role=switch]");
    await p.waitForFunction(() => /reaches this hub only over ziti/.test(document.getElementById("ac-msg").textContent),
      null, { timeout: slow(5000) }).catch(() => fail(tag + "the hub's refusal was not shown."));
    const gets = st.gets;
    await p.evaluate(() => document.getElementById("settings").close());
    await showPane(p);
    await p.waitForTimeout(400); // wait: settle for a render with no event to wait on
    if (st.gets <= gets) fail(tag + "opening the gear did not read the transports again.");
    if (h.errors.length) fail(tag + "page errors: " + h.errors.join(" | "));
  } finally { await h.ctx.close(); }

  h = await open("remote");
  try {
    const { p } = h;
    await showPane(p);
    await p.waitForSelector(row("room-ziti"), { timeout: slow(10000) });
    await p.click(row("room-ziti") + " [role=switch]");
    await p.waitForFunction(() => accessUI.readOnly && !document.querySelector("#access [data-transport] [role=switch], #access [data-transport] .ac-actions button"), null,
      { timeout: slow(5000) }).catch(() => fail(tag + "a 403 did not make the row read-only."));
    const said = await p.evaluate(() => document.getElementById("access").textContent);
    if (!/hub's machine/.test(said)) fail(tag + "the read-only pane does not say where to set it: " + said);
  } finally { await h.ctx.close(); }

  h = await open("none");
  try {
    const { p } = h;
    await showPane(p);
    await p.waitForTimeout(600); // wait: settle for a render with no event to wait on
    if (await p.evaluate(() => document.querySelectorAll("#access [data-transport]").length)) fail(tag + "a transport shows with no hub.");
  } finally { await h.ctx.close(); }
}

// zitiLogo: a ziti transport badge wears the vendored OpenZiti mark (an inline gradient disc, no fetch) in place of
// the ring glyph, at the badge's text height, with its own gradient id per badge; mTLS and zrok keep their icons.
// On the demo rooms page the ziti rooms' cards carry it. ZITI_LOGO_SHOTS=dir writes the rooms page.
async function zitiLogoSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const errors = [];
  const fetched = [];
  p.on("pageerror", e => errors.push(String(e)));
  p.on("request", r => { if (/ziti|logo/i.test(r.url()) && /\.(svg|png)/i.test(r.url())) fetched.push(r.url()); });
  await p.addInitScript(() => localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true })));
  try {
    await p.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof transportBadge === "function" && !document.getElementById("rooms").hidden,
      null, { timeout: slow(15000) });
    const got = await p.evaluate(() => {
      const host = document.createElement("div");
      host.id = "zl-probe";
      host.style.cssText = "position:fixed;left:20px;top:20px;z-index:99999;display:flex;gap:10px;";
      host.innerHTML = [["ziti"], ["ziti"], ["direct"], ["zrok"], ["ziti", true]].map(a => transportBadge(a[0], a[1])).join("");
      document.body.appendChild(host);
      return [...host.children].map(c => {
        const s = c.querySelector("svg");
        const r = s && s.getBoundingClientRect();
        const g = s && s.querySelector("linearGradient");
        return { logo: !!(s && s.classList.contains("zlogo")), w: r && r.width, h: r && r.height,
          fs: parseFloat(getComputedStyle(c).fontSize), gid: g && g.id,
          fill: s && s.querySelector("circle") && getComputedStyle(s.querySelector("circle")).fill };
      });
    });
    const [z1, z2, mtls, zrok, zfb] = got;
    for (const z of [z1, z2, zfb]) {
      if (!z.logo || !(z.h >= z.fs - 1 && z.h <= z.fs + 4) || !/^url\(/.test(z.fill || "")) fail("ziti badge lacks the logo: " + JSON.stringify(z));
    }
    if (z1.gid === z2.gid) fail("two ziti badges share a gradient id: " + z1.gid);
    if (mtls.logo || (zrok.logo && zrok.gid)) fail("mTLS or zrok wears the ziti logo: " + JSON.stringify([mtls, zrok]));
    if (fetched.length) fail("the logo was fetched: " + fetched.join(", "));
    const shots = process.env.ZITI_LOGO_SHOTS || "";
    if (shots) {
      fs.mkdirSync(shots, { recursive: true });
      await p.evaluate(() => { document.getElementById("zl-probe").remove(); openRooms(); });
      await settleStyle(p);
      await p.screenshot({ path: path.join(shots, "rooms-page.png") });
    }
    if (errors.length) fail("page errors: " + errors.join("; "));
  } finally {
    await ctx.close();
  }
}

// zrokLogo: a zrok transport badge wears the vendored rocket at the ziti logo's size, in its own green, with the state
// chips beside it, and overlays.js draws its mark from the same path. ZROK_LOGO_SHOTS=dir writes the screenshots.
async function zrokLogoSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const errors = [];
  const fetched = [];
  p.on("pageerror", e => errors.push(String(e)));
  p.on("request", r => { if (/zrok|logo/i.test(r.url()) && /\.(svg|png)/i.test(r.url())) fetched.push(r.url()); });
  await p.addInitScript(() => localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true })));
  try {
    await p.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof transportBadge === "function" && !document.getElementById("rooms").hidden,
      null, { timeout: slow(15000) });
    const got = await p.evaluate(() => {
      const host = document.createElement("div");
      host.id = "zr-probe";
      host.style.cssText = "position:fixed;left:20px;top:20px;z-index:99999;display:flex;gap:10px;";
      host.innerHTML = [["zrok"], ["ziti"], ["zrok", true]].map(a => transportBadge(a[0], a[1])).join("");
      document.body.appendChild(host);
      const sizes = [...host.children].map(c => {
        const s = c.querySelector("svg");
        const r = s.getBoundingClientRect();
        return { cls: s.getAttribute("class"), w: r.width, h: r.height, fs: parseFloat(getComputedStyle(c).fontSize),
          fill: s.querySelector("path") && getComputedStyle(s.querySelector("path")).fill,
          tip: c.getAttribute("data-tip"), text: c.textContent.trim() };
      });
      const chips = document.createElement("div");
      chips.id = "zr-chips";
      chips.style.cssText = "position:fixed;left:20px;top:60px;z-index:99999;display:flex;gap:10px;";
      chips.innerHTML = pathBadges([{ kind: "zrok", state: "on", addr: "private share" }], "r1") +
        pathBadges([{ kind: "zrok", state: "up", rtt_ms: 40 }], "r1") +
        pathBadges([{ kind: "zrok", state: "off" }], "r1") +
        pathBadges([{ kind: "zrok", state: "down", last_error: "share not found", hammering: true }], "r1");
      document.body.appendChild(chips);
      const states = [...chips.querySelectorAll(".pth")].map(c => ({ cls: c.className, tip: c.getAttribute("data-tip") }));
      return { sizes, states };
    });
    const [zr, zi, zfb] = got.sizes;
    for (const z of [zr, zfb]) {
      if (!/zrlogo/.test(z.cls || "") || !(z.h >= z.fs - 1 && z.h <= z.fs + 4) || !z.fill || z.fill === "none") {
        fail("zrok badge lacks the rocket: " + JSON.stringify(z));
      }
    }
    if (zr.h !== zi.h || zr.w !== zi.w) fail("zrok mark is not the ziti mark's size: " + JSON.stringify([zr, zi]));
    if (zr.text !== "zrok" || !/private zrok share/.test(zr.tip)) fail("zrok badge text or tip: " + JSON.stringify(zr));
    if (!/first choice/.test(zfb.tip) || !/fallback/.test(zfb.text)) fail("zrok fallback tip: " + JSON.stringify(zfb));
    const want = ["pth-on", "pth-up", "pth-off", "pth-down"];
    got.states.forEach((s, i) => {
      if (!s.cls.includes(want[i])) fail("zrok state chip " + i + " is not " + want[i] + ": " + JSON.stringify(s));
    });
    if (!/hot/.test(got.states[3].cls) || !/share not found/.test(got.states[3].tip)) fail("failing chip: " + JSON.stringify(got.states[3]));
    if (fetched.length) fail("the logo was fetched: " + fetched.join(", "));
    const shots = process.env.ZROK_LOGO_SHOTS || "";
    if (shots) {
      fs.mkdirSync(shots, { recursive: true });
      await p.screenshot({ path: path.join(shots, "probe.png"), clip: { x: 0, y: 0, width: 700, height: 100 } });
      await p.evaluate(() => { document.getElementById("zr-probe").remove(); document.getElementById("zr-chips").remove(); openRooms(); });
      await p.waitForTimeout(600); // wait: settle for a render with no event to wait on
      await p.screenshot({ path: path.join(shots, "rooms-page.png") });
    }
    if (errors.length) fail("page errors: " + errors.join("; "));
  } finally {
    await ctx.close();
  }
}

async function roomsDashSection(browser, base) {
  const skip = () => localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true }));
  const shots = process.env.ROOMS_DASH_SHOTS || "";

  // ── the preview, then fixture snapshots through onRoomStats ─────────────
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", e => errors.push(String(e)));
  await p.addInitScript(skip);
  try {
    await p.clock.install();
    await p.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof roomsDemoLive !== "undefined" && roomsDemoLive &&
      roomsDemoTicks > 0 && !document.getElementById("rooms").hidden, null, { timeout: slow(15000) });
    await fakePause(p);
    const chip = await p.evaluate(() => document.getElementById("rooms-t").textContent);
    if (chip !== "3/4 rooms") fail("the demo's chip did not read 3/4 rooms: " + chip);

    await p.evaluate(() => openRooms());
    const drawn = await p.evaluate(() => {
      const m = document.getElementById("rooms-menu");
      return {
        open: !m.hidden,
        rooms: [...m.querySelectorAll(".rtile[data-room]")].map(t => t.dataset.room),
        all: m.querySelectorAll(".rtile.all").length,
        allFirst: !!m.querySelector(":scope > :not(.rp-switch)")?.classList.contains("all"),
        off: [...m.querySelectorAll(".rtile-off")].map(b => b.dataset.room + (b.querySelector(".roomx") ? "+x" : "")),
        sparks: m.querySelectorAll("svg.rd-spark polyline").length,
        mini: /does not report them/.test((m.querySelector('.rtile[data-room="room-a"] .rd-band.machine') || {}).textContent || ""),
        width: m.getBoundingClientRect().width,
      };
    });
    if (!drawn.open || drawn.rooms.join(",") !== "room-a,room-d,room-e" || drawn.all !== 1 || !drawn.allFirst) {
      fail("the demo menu did not draw the all-rooms tile then one tile per live room: " + JSON.stringify(drawn));
    }
    if (drawn.off.join(",") !== "lab-pc+x") fail("the disconnected demo room is not below with its x: " + JSON.stringify(drawn.off));
    if (drawn.sparks < 5) fail("the demo tiles drew " + drawn.sparks + " sparklines, expected at least 5");
    if (!drawn.mini) fail("room-a ships no machine in the demo and its band did not say the room does not report it");
    if (drawn.width < 500 || drawn.width > 600) fail("the rooms panel is not about 560px wide: " + drawn.width);

    if (shots) {
      fs.mkdirSync(shots, { recursive: true });
      await p.clock.runFor(2300);
      for (const skin of ["", "paper"]) {
        await p.evaluate(sk => { applySkin(sk); }, skin);
        await p.clock.runFor(250);
        await p.screenshot({ path: path.join(shots, `rooms-${skin || "default"}-1400.png`) });
      }
      await p.setViewportSize({ width: 390, height: 844 });
      await p.evaluate(() => { const m = document.getElementById("rooms-menu"); m.hidden = true; openRooms(); });
      for (const skin of ["", "paper"]) {
        await p.evaluate(sk => { applySkin(sk); }, skin);
        await p.clock.runFor(250);
        await p.screenshot({ path: path.join(shots, `rooms-${skin || "default"}-390.png`) });
      }
      const phone = await p.evaluate(() => {
        const b = document.querySelector('.rtile[data-room="room-d"] .rt-bands');
        const m = document.getElementById("rooms-menu").getBoundingClientRect();
        return { cols: getComputedStyle(b).gridTemplateColumns.split(" ").length, right: m.right,
          sparks: document.querySelectorAll('.rtile[data-room="room-d"] svg.rd-spark').length };
      });
      if (phone.cols !== 1 || phone.right > 390 || phone.sparks < 2) {
        fail("at phone width the tile bands did not stack inside the window with their sparklines: " + JSON.stringify(phone));
      }
      await p.setViewportSize({ width: 1400, height: 900 });
      await p.evaluate(() => { applySkin(""); const m = document.getElementById("rooms-menu"); m.hidden = true; openRooms(); });
    }

    // The fixture's own ticking stops here, so what is drawn is only what this
    // test sends. The cards are set the same way the preview sets its own.
    const reqs = [];
    p.on("request", r => reqs.push(r.method() + " " + r.url().replace(base, "")));
    const got = await p.evaluate(() => {
      clearInterval(roomsDemoTimer);
      const now = Date.now();
      const iso = ms => new Date(ms).toISOString();
      const card = (id, room, status, over) => Object.assign({ id, room, status, display_title: id,
        last_activity_at: iso(now - 60000) }, over || {});
      roomsDemoCards = [
        card("a1", "room-d", "running", { telemetry: { seconds: 30, five_hour: { pct: 64, resets_at: iso(now + 3600e3) },
          weekly: { pct: 31 } } }),
        card("a2", "room-d", "running"),
        card("a3", "room-d", "needs-input"),
        card("a4", "room-d", "needs-input", { seen: { answered: false, open_questions: ["ok?"] } }),
        card("a5", "room-d", "done"),
        card("a6", "room-d", "done", { last_activity_at: iso(now - 30 * 3600e3) }),
        card("b1", "room-e", "running", { telemetry: { seconds: 60, five_hour: { pct: 82 } } }),
        card("b2", "room-e", "needs-permission"),
        // Stale: a report two hours old does not count.
        card("c1", "room-a", "running", { telemetry: { seconds: 7200, five_hour: { pct: 99 }, weekly: { pct: 90 } } }),
      ];
      const tok = (rate, a, b, c, d) => ({ per_min_5m: rate, series_per_min: Array.from({ length: 60 }, (_, i) => rate + i),
        series_end: iso(now), last_24h: { in: a, out: b, cache_read: c, cache_write: d } });
      onRoomStats({ v: 1, room: "room-d", at: iso(now), tokens: tok(41200, 9100000, 1200000, 61000000, 2900000),
        disk: { path: "D:\\git", free_bytes: 392e9, total_bytes: 512e9, worktrees: 38 },
        runners: [{ kind: "claude", resolves: true }, { kind: "ollama", resolves: false }],
        machine: { cpu_pct: 82, mem_used_bytes: 21e9, mem_total_bytes: 32e9, cpu_series_pct: [71, 80, 82] } });
      // room-e has shipped nothing but its CPU: tokens and disk are absent.
      onRoomStats({ v: 1, room: "room-e", at: iso(now), machine: { cpu_pct: 95, cpu_series_pct: [90, 95] } });
      onRoomStats({ v: 1, room: "room-a", at: iso(now), tokens: tok(9000, 1000000, 100000, 5000000, 200000) });
      // A version this board does not know is dropped.
      onRoomStats({ v: 2, room: "room-d", at: iso(now), tokens: tok(1, 1, 1, 1, 1) });
      const m = document.getElementById("rooms-menu");
      const n = sel => { const e = m.querySelector(sel); return e ? Number(e.dataset.n) : null; };
      const t = name => m.querySelector(`.rtile[data-room="${name}"]`);
      const lim = (tile, k) => {
        const row = [...tile.querySelectorAll(".rd-lim")].find(r => r.querySelector(".k").textContent === k);
        return row ? (row.querySelector(".v") ? row.querySelector(".v").textContent : "dash") : "none";
      };
      return {
        "room-d": { run: n('[data-v="r.room-d.run"]'), idle: n('[data-v="r.room-d.idle"]'), need: n('[data-v="r.room-d.need"]'),
          done: n('[data-v="r.room-d.done"]'), rate: n('[data-v="r.room-d.rate"]'), day: n('[data-v="r.room-d.24h"]'),
          cache: n('[data-v="r.room-d.cache"]'), five: lim(t("room-d"), "5h"), week: lim(t("room-d"), "week"),
          seen: /highest seen/.test(t("room-d").textContent), hot: t("room-d").classList.contains("hot"),
          build: (t("room-d").querySelector(".rd-build") || {}).dataset,
          via: [...t("room-d").querySelectorAll(".rt-head .chip")].map(c => c.textContent +
            (c.classList.contains("warn") ? "+warn" : "") + (/first choice did not answer/.test(c.dataset.tip || "") ? "+tip" : "")),
          off: t("room-d").querySelectorAll(".rd-kinds .off").length },
        "room-e": { tokDash: !!t("room-e").querySelector(".rd-band.tokens > .rd-row .rd-dash"),
          diskDash: /disk\s*\u2014/.test(t("room-e").querySelector(".rd-band.machine").textContent),
          hot: t("room-e").classList.contains("hot"), five: lim(t("room-e"), "5h"),
          build: !!t("room-e").querySelector(".rd-build"),
          via: [...t("room-e").querySelectorAll(".rt-head .chip")].map(c => c.textContent + (c.classList.contains("warn") ? "+warn" : "")) },
        mini: { five: lim(t("room-a"), "5h"), week: lim(t("room-a"), "week") },
        all: { run: n('[data-v="all.run"]'), idle: n('[data-v="all.idle"]'), need: n('[data-v="all.need"]'),
          done: n('[data-v="all.done"]'), rate: n('[data-v="all.rate"]'), day: n('[data-v="all.24h"]'),
          cache: n('[data-v="all.cache"]'), five: lim(m.querySelector(".rtile.all"), "5h"),
          week: lim(m.querySelector(".rtile.all"), "week"), offbuild: n('[data-v="all.offbuild"]'),
          seen: /highest seen/.test(m.querySelector(".rtile.all").textContent) },
      };
    });
    const want = (label, a, b) => { if (JSON.stringify(a) !== JSON.stringify(b)) fail(`rooms dash: ${label} was ${JSON.stringify(a)}, expected ${JSON.stringify(b)}`); };
    want("room-d agents", [got["room-d"].run, got["room-d"].idle, got["room-d"].need, got["room-d"].done], [2, 1, 1, 1]);
    want("room-d rate", got["room-d"].rate, 41200);
    want("room-d 24h (in + out + cache writes)", got["room-d"].day, 9100000 + 1200000 + 2900000);
    want("room-d cache reads", got["room-d"].cache, 61000000);
    want("room-d limits", [got["room-d"].five, got["room-d"].week], ["64%", "31%"]);
    if (!got["room-d"].seen || !got.all.seen) fail("a limit bar is not labelled highest seen: " + JSON.stringify([got["room-d"].seen, got.all.seen]));
    if (!got["room-d"].hot) fail("room-d has a card asking and its tile does not pulse");
    if (!got["room-d"].build || !/3b578f0/.test(got["room-d"].build.tip || "") || !/a91c2de/.test(got["room-d"].build.tip || "")) {
      fail("room-d's not the hub's build chip does not name both builds: " + JSON.stringify(got["room-d"].build));
    }
    want("room-d runners not resolving", got["room-d"].off, 1);
    // room-d asks for direct first, and is on ziti because direct did not answer.
    if (!got["room-d"].via.includes("ziti fallback+warn+tip")) fail("room-d fell back to ziti and its tile does not say so: " + JSON.stringify(got["room-d"].via));
    if (!got["room-e"].via.includes("ziti")) fail("room-e is on its first choice, ziti, and its chip is not plain: " + JSON.stringify(got["room-e"].via));
    if (!got["room-e"].tokDash || !got["room-e"].diskDash) fail("room-e's absent tokens and disk did not draw dashes: " + JSON.stringify(got.room-e));
    if (!got["room-e"].hot) fail("room-e is at 95% cpu and waiting and does not pulse");
    if (got["room-e"].build) fail("room-e runs the hub's build and wears the not the hub's build chip");
    want("room-e 5h limit", got["room-e"].five, "82%");
    want("room-a's stale limits", [got.mini.five, got.mini.week], ["dash", "dash"]);
    want("all-rooms agents", [got.all.run, got.all.idle, got.all.need, got.all.done], [4, 1, 2, 1]);
    want("all-rooms rate", got.all.rate, 41200 + 9000);
    want("all-rooms 24h", got.all.day, 13200000 + 1300000);
    want("all-rooms cache", got.all.cache, 66000000);
    want("all-rooms limits (the highest, not a sum)", [got.all.five, got.all.week], ["82%", "31%"]);
    want("all-rooms rooms not on the hub's build", got.all.offbuild, 1);

    // A number that moved fades from its old value.
    const fade = await p.evaluate(() => {
      const s = roomStats["room-d"];
      onRoomStats(Object.assign({}, s, { tokens: Object.assign({}, s.tokens, { per_min_5m: 50000 }) }));
      const e = document.querySelector('[data-v="r.room-d.rate"]');
      return { was: e.dataset.was, fading: e.classList.contains("rd-fade"),
        still: document.querySelector('[data-v="r.room-d.cache"]').classList.contains("rd-fade") };
    });
    if (fade.was !== "41k" || !fade.fading || fade.still) fail("the changed rate did not fade from its old value alone: " + JSON.stringify(fade));

    // The open menu asks for nothing while it repaints. The board's own refresh keeps polling beside it, so a fetch
    // counts only when the dashboard is on its stack, and anything to the hub's endpoints counts whoever asked.
    const reqsBefore = reqs.length;
    await p.evaluate(() => {
      window.__rdFetches = [];
      const was = window.fetch;
      window.fetch = function (input, init) {
        const stack = String(new Error().stack || "");
        if (/rooms-dash|onRoomStats|roomsDemo|roomTileHTML|paintRoomTile/.test(stack)) {
          window.__rdFetches.push(String((input && input.url) || input));
        }
        return was.apply(this, arguments);
      };
      roomsDemoTimer = setInterval(roomsDemoTick, 2000);
    });
    await fakeTick(p, 4300);
    const dashFetches = await p.evaluate(() => window.__rdFetches);
    // The items, work and merge reads are the board's own refresh, not the menu's: the stack check above is what names the menu.
    const hubReqs = reqs.slice(reqsBefore).filter(r => / \/_hub\//.test(r) && !/ \/_hub\/(items|work|merge)\b/.test(r));
    if (dashFetches.length || hubReqs.length) {
      fail("the open rooms menu made requests while it repainted: " + dashFetches.concat(hubReqs).join(" | "));
    }
    if (await p.evaluate(() => document.getElementById("rooms-menu").hidden)) fail("the rooms menu closed during the repaint");
    // The demo keeps its choice in this tab and nothing real.
    const trace = await p.evaluate(() => ({ room: localStorage.getItem("atrium.room") }));
    if (trace.room) fail("the demo wrote a room into localStorage: " + trace.room);
    if (errors.length) fail("the rooms demo page threw: " + errors.join(" | "));
  } finally {
    await ctx.close();
  }

  // ── without the query string, none of it runs ───────────────────────────
  const plain = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const q = await plain.newPage();
  await q.addInitScript(skip);
  try {
    await q.clock.install();
    await q.goto(base + "/", { waitUntil: "domcontentloaded" });
    await q.waitForSelector("#stack-list .stackrow", { timeout: slow(15000) });
    await fakePause(q);
    await fakeTick(q, 2300);
    const st = await q.evaluate(() => ({ demo: ROOMS_DEMO, live: roomsDemoLive, ticks: roomsDemoTicks,
      timer: roomsDemoTimer, cards: roomsDemoCards.length, chip: document.getElementById("rooms").hidden,
      stats: Object.keys(roomStats).length }));
    if (st.demo || st.live || st.ticks || st.timer || st.cards || !st.chip || st.stats) {
      fail("without ?demo=rooms some demo code ran: " + JSON.stringify(st));
    }
  } finally {
    await plain.close();
  }

  // ── nor on a guest page, even with it ───────────────────────────────────
  const guest = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const g = await guest.newPage();
  await g.addInitScript(skip);
  await g.clock.install();
  await g.route(u => new URL(u).pathname === "/v1/tasks",
    r => r.fulfill({ status: 403, contentType: "text/plain", body: "this link is one terminal." }));
  try {
    await g.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
    await g.waitForFunction(() => document.body.classList.contains("guestonly"), null, { timeout: slow(15000) });
    await fakePause(g);
    await fakeTick(g, 2300);
    const st = await g.evaluate(() => ({ live: roomsDemoLive, ticks: roomsDemoTicks, timer: roomsDemoTimer,
      chip: document.getElementById("rooms").hidden }));
    if (st.live || st.ticks || st.timer || !st.chip) fail("a guest page opened with ?demo=rooms ran the demo: " + JSON.stringify(st));
  } finally {
    await guest.close();
  }
}

// The card menu's restart. Offered on a supervised card and on a parked card with a resume id, left out of one atrium
// cannot restart. An idle card posts to /v1/tasks/<id>/restart at once, a working one asks first, and a refusal is a
// toast. `RESTART_SHOT=/path.png` also saves a picture of the menu.
async function restartMenuSection(browser, base) {
  const was = mock.tasksMode;
  mock.tasksMode = "land";
  landCard("land-rs-idle", { supervised: true, created_at: "2026-10-09T12:00:00Z" });
  landCard("land-rs-work", { supervised: true, activity: { what: "Bash" }, created_at: "2026-10-09T12:01:00Z" });
  landCard("land-rs-park", { supervised: false, parked_at: "2026-10-09T11:00:00Z", resume_id: "abc-123",
    created_at: "2026-10-09T12:02:00Z" });
  landCard("land-rs-bare", { supervised: false, pinned: true, created_at: "2026-10-09T12:03:00Z" });
  landCard("land-rs-paused", { supervised: false, status: "paused", resume_id: "def-456", worktree: "/tmp/paused", created_at: "2026-10-09T12:04:00Z" });
  mock.landList = [mock.LAND["land-rs-idle"], mock.LAND["land-rs-work"], mock.LAND["land-rs-park"], mock.LAND["land-rs-bare"], mock.LAND["land-rs-paused"]];
  mock.landPerms = [];
  const errors = [];
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const posts = [];
  let refuse = false;
  await ctx.route("**/v1/tasks/*/restart", route => {
    posts.push(new URL(route.request().url()).pathname + " " + route.request().method());
    if (refuse) return route.fulfill({ status: 400, contentType: "application/json", body: JSON.stringify({ error: "it did not exit when asked" }) });
    return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(mock.LAND["land-rs-idle"]) });
  });
  await ctx.route("**/v1/tasks/*/resume", route => {
    posts.push(new URL(route.request().url()).pathname + " " + route.request().method());
    return route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
  });
  try {
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(String(e)));
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForSelector("#stack-list .stackrow", { timeout: slow(15000) });
    const open = async (id) => {
      await p.click(`#stack-list .stackrow[data-id="${id}"]`, { button: "right" });
      await p.waitForSelector("#cardmenu button", { state: "visible", timeout: slow(5000) });
      // No two rows of one menu may share a label: the row's own text, without its help mark, arrow or flyout.
      const own = await p.evaluate(() => [...document.querySelectorAll("#cardmenu > button")]
        .map(b => b.firstChild.textContent.trim()));
      const twice = own.filter((l, i) => own.indexOf(l) !== i);
      if (twice.length) fail("restartMenu: the menu of " + id + " has two rows called " + JSON.stringify(twice) + ": " + JSON.stringify(own));
      if (process.env.RESTART_SHOT_DIR) await p.screenshot({ path: process.env.RESTART_SHOT_DIR + "/" + id + ".png" });
      return p.evaluate(() => [...document.querySelectorAll("#cardmenu button")].map(b => b.textContent));
    };
    const item = () => p.locator("#cardmenu button", { hasText: /^restart/ }).first();
    const dialogUp = () => p.locator("dialog[open] button", { hasText: "restart it" });

    // idle: offered, with no grey line under it, and one click posts with no question.
    let labels = await open("land-rs-idle");
    if (!labels.some(l => /^restart/.test(l))) {
      fail("restartMenu: no restart entry on a supervised card: " + JSON.stringify(labels));
    }
    if (await p.locator("#cardmenu .note").count()) fail("restartMenu: an entry still has a grey line under it.");
    if (!labels.some(l => /^handoff \/ clear context/.test(l)) || labels.some(l => /^new context/.test(l))) {
      fail("restartMenu: new context is not called handoff / clear context: " + JSON.stringify(labels));
    }
    if (labels[0] !== "attach" || !/pop out$/.test(labels[1]) ||
        !(await p.locator("#cardmenu > button", { hasText: /pop out$/ }).locator("svg").count())) {
      fail("restartMenu: attach and pop out (with its icon) do not open the menu: " + JSON.stringify(labels));
    }
    if (labels.some(l => /^(more\.\.\.|open a shell here)/.test(l))) {
      fail("restartMenu: the menu still has more... or open a shell here: " + JSON.stringify(labels));
    }
    if (process.env.RESTART_SHOT) await p.screenshot({ path: process.env.RESTART_SHOT });
    await item().click();
    await untilTrue(() => posts.length, 5000, "a restart POST").catch(() => {});
    if (await dialogUp().count()) fail("restartMenu: an idle card asked before restarting.");
    if (posts.join() !== "/v1/tasks/land-rs-idle/restart POST") fail("restartMenu: idle restart did not POST once: " + JSON.stringify(posts));
    posts.length = 0;

    // working: asks, cancel posts nothing, confirming posts.
    await open("land-rs-work");
    await item().click();
    await dialogUp().waitFor({ state: "visible", timeout: slow(5000) })
      .catch(() => fail("restartMenu: a working card did not ask before restarting."));
    if (!/working right now/.test(await p.locator("dialog[open]").first().textContent())) fail("restartMenu: the question does not say it is working.");
    await p.locator("dialog[open] button", { hasText: "cancel" }).click();
    await dialogUp().waitFor({ state: "hidden", timeout: slow(5000) }).catch(() => {});
    if (posts.length) fail("restartMenu: cancelling still posted: " + JSON.stringify(posts));
    await open("land-rs-work");
    await item().click();
    await dialogUp().click();
    await untilTrue(() => posts.length, 5000, "a restart POST").catch(() => {});
    if (posts.join() !== "/v1/tasks/land-rs-work/restart POST") fail("restartMenu: confirmed restart did not POST once: " + JSON.stringify(posts));
    posts.length = 0;

    // a refusal is a toast.
    refuse = true;
    await open("land-rs-idle");
    await item().click();
    await p.waitForFunction(() => /could not restart/.test(document.body.textContent), null, { timeout: slow(5000) })
      .catch(() => fail("restartMenu: a refused restart did not toast."));
    refuse = false;
    posts.length = 0;

    // parked: no process, so a card with no runner is not restarted: its menu offers resume, and that wakes the card.
    labels = await open("land-rs-park");
    if (labels.some(l => /^restart/.test(l)) || !labels.some(l => /^resume/.test(l))) fail("restartMenu: a parked card should offer resume and not restart: " + JSON.stringify(labels));
    // Two entries are called resume: the conversation picker (a submenu, marked with an arrow) and the parked
    // card's own, which has none. The sub-text that told them apart is gone.
    await p.locator("#cardmenu button", { hasText: /^resume/, hasNotText: /▸/ }).first().click();
    await untilTrue(() => posts.length, 5000, "a restart POST").catch(() => {});
    if (posts.join() !== "/v1/tasks/land-rs-park/resume POST") fail("restartMenu: restarting a parked card did not resume it: " + JSON.stringify(posts));

    // paused: open() already refused a repeated label.
    // A paused card has no row on the stack (it sits behind the dead filter), so its board menu is asked for directly.
    await p.keyboard.press("Escape");
    await p.evaluate(() => cardMenu({ target: document.querySelector("#stack-list .stackrow"), clientX: 640, clientY: 120,
      preventDefault() {}, stopPropagation() {} }, "land-rs-paused"));
    await p.waitForSelector("#cardmenu button", { state: "visible", timeout: slow(5000) });
    const pausedOwn = await p.evaluate(() => [...document.querySelectorAll("#cardmenu > button")].map(b => b.firstChild.textContent.trim()));
    if (!pausedOwn.includes("resume")) fail("restartMenu: a paused card lost resume: " + JSON.stringify(pausedOwn));
    if (pausedOwn.some((l, i) => pausedOwn.indexOf(l) !== i)) fail("restartMenu: the paused card's menu has a repeated label: " + JSON.stringify(pausedOwn));
    if (process.env.RESTART_SHOT_DIR) await p.screenshot({ path: process.env.RESTART_SHOT_DIR + "/land-rs-paused.png" });
    await p.keyboard.press("Escape");
    // a card atrium cannot restart: left out.
    labels = await open("land-rs-bare");
    if (labels.some(l => /^restart/.test(l))) fail("restartMenu: restart is offered on a card atrium cannot restart.");
  } finally {
    await ctx.close();
    mock.tasksMode = was;
  }
  if (errors.length) fail("the restart menu page threw: " + errors.join(" | "));
}

// The rooms pill warns when an attached room is set up wrongly, its tooltip names each room in one line, the rooms row
// says the same with a fix button for hooks and none for a build, and a room that did not answer is "not answering" and
// no warning. ROOMS_SETUP_SHOTS=<dir> saves the pill and the row.
async function roomsSetupSection(browser, base) {
  const shots = process.env.ROOMS_SETUP_SHOTS || "";
  const wasHub = mock.hubMode, wasRoomG = mock.roomGAttached;
  mock.hubMode = true;
  mock.roomGAttached = true;
  const hooksIssue = { answering: true, hooks_missing: 3, hooks_stale: 1, issues: [{ kind: "hooks", text: "atrium claude hooks: 3 missing, 1 stale" },
    { kind: "pack", text: "agent pack 66366ed, hub has 1a2b3c4" }] };
  mock.ALPHA.setup = { answering: true, hooks_missing: 0, issues: [{ kind: "build", text: "runs a different atrium build than the hub (bbbbbbbb, hub aaaaaaaa)" }] };
  mock["ROOM-G"].setup = hooksIssue;
  mock.ALPHA.local = true;
  mock.ALPHA.commit = "aaaaaaa1111111";
  mock["ROOM-G"].commit = "bbbbbbb2222222";
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", e => errors.push(String(e)));
  const has = (label, ok, extra) => { if (!ok) fail("roomsSetup: " + label + (extra ? ": " + JSON.stringify(extra) : "")); };
  try {
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof hubRooms !== "undefined" && hubRooms.length === 2 &&
      !document.getElementById("rooms").hidden, null, { timeout: slow(15000) });
    const pill = () => p.evaluate(() => { const e = document.getElementById("rooms");
      const pop = document.getElementById("setuppop");
      return { warn: e.classList.contains("warn"), tip: [...pop.children].map(c => c.querySelector("h5") ? [c.querySelector("h5").textContent,
        ...[...c.querySelectorAll(".it")].map(i => "  " + i.querySelector(".k").textContent + ": " + i.querySelector(".tx").textContent)].join("\n")
        : "  " + c.textContent).join("\n") }; });
    let s = await pill();
    has("the pill is not warning", s.warn, s);
    has("the tip does not name room-g's hooks", /room-g[^\n]*\n(  [^\n]*\n)*  hooks: 3 missing, 1 stale/.test(s.tip), s);
    has("the tip does not name room-g's old agent pack", /room-g[^\n]*\n(  [^\n]*\n)*  pack: agent pack 66366ed, hub has 1a2b3c4/.test(s.tip), s);
    has("an old agent pack is not plain", await p.evaluate(() => [...document.querySelectorAll("#setuppop .it")].some(i => /agent pack 66366ed/.test(i.textContent) && !i.classList.contains("warn") && !i.classList.contains("red"))), s);
    has("the tip does not name alpha's build", /alpha[^\n]*\n  build: runs a different atrium build/.test(s.tip), s);
    has("the tip does not name room-g's commit as stale", /room-g[^\n]*\n(  [^\n]*\n)*  build: runs commit bbbbbbb2, hub aaaaaaa1/.test(s.tip), s);
    has("the hub's own room is called stale", /alpha[^\n]*\n  build: runs a different atrium build/.test(s.tip) && !/runs commit aaaaaaa1/.test(s.tip), s);
    if (shots) {
      fs.mkdirSync(shots, { recursive: true });
      await p.screenshot({ path: path.join(shots, "pill-after.png"), clip: { x: 900, y: 0, width: 500, height: 60 } });
    }
    has("room-g's hooks have no why? in the menu", await p.evaluate(() => document.querySelectorAll('#setuppop .hookswhy[data-room="room-g"]').length === 1));
    const fold = "since 12-04 atrium folds permission, pre-tool-use and tool-start into one pre-tool-all hook";
    const askedRoom = [];
    await p.route("**/v1/hooks", r => { askedRoom.push(r.request().headers()["x-atrium-room"]); r.fulfill({ contentType: "application/json", body: JSON.stringify({
      path: "C:/Users/u/.claude/settings.json", exists: true, hooks: [], fold_why: fold,
      rows: ["permission", "pre-tool-use", "tool-start"].map(e => ({ hook: "PreToolUse", command: "atrium hook --event " + e, out: true, reason: fold })),
      wants: [{ hook: "PreToolUse", command: "atrium hook --event pre-tool-all", new: true }] }) }); });
    await p.evaluate(() => openHooksWhy("room-g"));
    await p.waitForFunction(() => document.querySelectorAll("#hookswhy .hw-row").length === 4, null, { timeout: slow(5000) })
      .catch(() => fail("roomsSetup: the why view did not draw the rows"));
    const why = await p.evaluate(() => ({ open: document.getElementById("hookswhy").open, text: document.getElementById("hookswhy-body").textContent,
      reasons: [...document.querySelectorAll("#hookswhy .hw-reason")].map(e => e.textContent) }));
    has("the why view did not ask room-g", askedRoom[0] === "room-g", askedRoom);
    has("the why view does not say the reason once under the three rows", why.open && why.reasons.length === 1 && why.reasons[0] === fold &&
      /settings\.json/.test(why.text) && /fix writes/.test(why.text), why);
    await p.unroute("**/v1/hooks");
    await p.evaluate(() => document.getElementById("hookswhy").close());
    await p.evaluate(() => switchView("runners")); // the tab may sit in the `...` menu at this width
    await p.waitForSelector("#room-list .roomrow", { timeout: slow(10000) });
    const rows = () => p.evaluate(() => [...document.querySelectorAll("#room-list .roomrow")].map(r => ({
      name: r.querySelector(".roomname").textContent,
      lines: [...r.querySelectorAll(".setupline")].map(l => ({ kind: l.dataset.kind, text: l.textContent.replace(/\s+/g, " ").trim(),
        fix: !!l.querySelector("button.setupfix") })),
      text: r.textContent })));
    let r = await rows();
    const roomG = r.find(x => x.name === "room-g"), alpha = r.find(x => x.name === "alpha");
    has("room-g's row does not show the hooks problem with a fix", roomG && roomG.lines.length === 2 && roomG.lines[0].kind === "hooks" && roomG.lines[0].fix, roomG);
    has("room-g's row does not say its old agent pack in plain text", roomG.lines[1].kind === "pack" && !roomG.lines[1].fix && /66366ed, hub has 1a2b3c4/.test(roomG.lines[1].text), roomG);
    has("alpha's row does not say the build differs, or it has a button", alpha && alpha.lines.length === 1 &&
      alpha.lines[0].kind === "build" && !alpha.lines[0].fix, alpha);
    if (shots) await (await p.$("#room-list")).screenshot({ path: path.join(shots, "row-after.png") });

    // The fix names the room and the pill clears with the row.
    mock.setupFixed.length = 0;
    await p.click('#room-list .setupfix[data-room="room-g"]');
    await p.waitForFunction(() => !document.querySelector('#room-list .setupfix'), null, { timeout: slow(10000) })
      .catch(() => fail("roomsSetup: the fix button stayed after the fix"));
    has("the fix did not post for room-g", mock.setupFixed.length === 1 && mock.setupFixed[0] === "room-g", mock.setupFixed);
    const fixToast = await p.evaluate(() => [...document.querySelectorAll("#toasts .toast")].map(t => t.textContent).join("\n"));
    has("the fix toast does not say what changed with the backup last", /room-g's hooks are up to date/.test(fixToast) &&
      /3 old rows \(permission, pre-tool-use, tool-start\) became 1 row \(pre-tool-all\)\. The old file is saved as \S+\.bak\.$/m.test(fixToast), fixToast);
    s = await pill();
    has("the tip still names room-g's hooks after the fix", !/room-g\n(  [^\n]*\n)*  hooks:/.test(s.tip), s);
    has("the pill stopped warning while alpha still has a build issue", s.warn, s);

    // A matching build with only a settings warning is not a differing room.
    await p.evaluate(() => applyHubRooms([{ name: "alpha", setup: { answering: true, issues: [{ id: "claudesettings", kind: "settings", text: "autoCompactWindow is 300000" }] } },
      { name: "room-g" }], null));
    await p.waitForFunction(() => !/differ/.test(document.getElementById("rooms").textContent), null, { timeout: slow(5000) }).catch(() => {});
    s = await pill();
    has("a settings warning alone made the pill say differ", !s.warn && !(await p.evaluate(() => /differ/.test(document.getElementById("rooms").textContent))), s);
    has("the settings warning left the room's row", /autoCompactWindow is 300000/.test(await p.evaluate(() => document.getElementById("setuppop").textContent)), s);

    // A fresh room on the same build, with missing hooks, no login and no pack, is not a differing room.
    await p.evaluate(() => applyHubRooms([{ name: "alpha", setup: { answering: true, issues: [
      { id: "hooks", kind: "hooks", text: "11 missing" },
      { id: "login", kind: "login", text: "claude is not logged in", red: true },
      { id: "pack", kind: "pack", text: "no agent pack installed" }] } },
      { name: "room-g" }], null));
    await p.waitForFunction(() => !/differ/.test(document.getElementById("rooms").textContent), null, { timeout: slow(5000) }).catch(() => {});
    s = await pill();
    has("hooks, login and pack alone made the pill say differ", !s.warn && !(await p.evaluate(() => /differ/.test(document.getElementById("rooms").textContent))), s);
    has("the pill went red for a room on the same build", !(await p.evaluate(() => document.getElementById("rooms").classList.contains("red"))), s);
    has("the login problem left the room's row", /not logged in/.test(await p.evaluate(() => document.getElementById("setuppop").textContent)), s);

    // A room that does not answer is not a setup problem.
    await p.evaluate(() => applyHubRooms([{ name: "alpha", setup: { answering: false, issues: [] } },
      { name: "room-g" }], null));
    await p.waitForTimeout(300);
    s = await pill();
    has("a room that did not answer made the pill warn", !s.warn && !/alpha/.test(s.tip), s);
    await p.evaluate(() => renderRooms());
    await p.waitForFunction(() => /not answering/.test(document.getElementById("room-list").textContent), null, { timeout: slow(5000) })
      .catch(() => fail("roomsSetup: the row did not say not answering"));

    const said = await p.evaluate(async () => {
      const out = {};
      const wasRooms = hubRooms;
      hubRooms = [{ name: "here", transport: "local" }, { name: "far", transport: "direct" }];
      out.local = loginLineDefault("here");
      out.far = loginLineDefault("far");
      hubRooms = wasRooms;
      Object.defineProperty(Notification, "permission", { get: () => "denied", configurable: true });
      paintSettings();
      out.hint = document.getElementById("s-notify-hint").textContent;
      out.host = location.host;
      await openRoomJoin();
      const dlg = [...document.querySelectorAll("dialog[open]")].pop();
      out.join = dlg ? dlg.textContent : "";
      out.tip = document.querySelector("#loginrooms .help").dataset.tip;
      out.tlist = await (await fetch("/js/terminal-list.js")).text();
      out.chat = document.getElementById("chat-empty").textContent + document.getElementById("chat-title").textContent;
      return out;
    });
    has("the local room's login line is not the plain command", said.local === "claude auth login", said.local);
    has("another room's login line uses its name as an ssh host", !/ssh -t far /.test(said.far) && /^ssh -t /.test(said.far), said.far);
    has("the login tip names the room as a host", !/ssh -t &lt;room&gt;|ssh -t <room>/.test(said.tip), said.tip);
    has("the notification help does not name this board's real address", said.hint.includes(said.host) && !said.hint.includes("localhost:7778"), said.hint);
    has("the add a room dialog names commands that do not exist", !/atrium2/.test(said.join) &&
      /atrium rooms add <name>/.test(said.join) && /atrium room join atr1_/.test(said.join) &&
      /atrium rooms token <name>/.test(said.join), said.join);
    await p.evaluate(() => renderSources());
    const src = await p.evaluate(() => document.getElementById("source-list").textContent);
    has("the sources empty state points into the atrium repo", !/scripts\/sources/.test(src) && /add a source/.test(src), src);
    const shown = [];
    p.on("framenavigated", f => shown.push(f.url()));
    for (const rules of [[], [{ tool: "Bash", pattern: "ls", decision: "allow" }]]) {
      await p.route("**/v1/rules/export", r => r.fulfill({ contentType: "application/json", body: JSON.stringify({ rules }) }));
      const dl = p.waitForEvent("download", { timeout: 1500 }).then(() => true, () => false);
      await p.evaluate(() => exportRules());
      const got = await dl;
      const toastText = await p.evaluate(() => [...document.querySelectorAll(".toast")].map(t => t.textContent).join("|"));
      if (rules.length) has("an export with rules downloaded nothing", got);
      else has("an export with no rules downloaded, or said nothing", !got && /no rules to export/.test(toastText), toastText);
      await p.unroute("**/v1/rules/export");
    }
    has("the export navigated the page away", shown.length === 0, shown);
    has("the terminals empty state points at a board tab", !/start one from the board/.test(said.tlist));
    has("the chat empty state says session", !/session/.test(said.chat), said.chat);
  } finally {
    await ctx.close();
    delete mock.ALPHA.setup;
    delete mock["ROOM-G"].setup;
    delete mock.ALPHA.local;
    delete mock.ALPHA.commit;
    delete mock["ROOM-G"].commit;
    mock.hubMode = wasHub;
    mock.roomGAttached = wasRoomG;
  }
  if (errors.length) fail("roomsSetup: the page threw: " + errors.join(" | "));
}

// The rooms dashboard's machine band and the all-rooms tile. Snapshots go through onRoomStats in the wire shape. Checks
// the two sparklines and the figures, a gap for a null sample, words and never a dash for a room with no machine or an
// empty one, cpu unavailable against not yet sampled, stale_since, the all-rooms rows, and no overflow at 390x844.
// ROOMS_MACHINE_SHOTS=<dir> saves the open menu at 1400x900.
async function roomsMachineSection(browser, base) {
  const skip = () => localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true }));
  const shots = process.env.ROOMS_MACHINE_SHOTS || "";
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", e => errors.push(String(e)));
  await p.addInitScript(skip);
  try {
    await p.clock.install();
    await p.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof roomsDemoLive !== "undefined" && roomsDemoLive &&
      roomsDemoTicks > 0 && !document.getElementById("rooms").hidden, null, { timeout: slow(15000) });
    await fakePause(p);
    await p.evaluate(() => openRooms());
    await p.clock.runFor(2300);
    await p.evaluate(() => clearInterval(roomsDemoTimer));
    await p.clock.runFor(900);
    if (shots) {
      fs.mkdirSync(shots, { recursive: true });
      await p.screenshot({ path: path.join(shots, "u-034-after-1400.png") });
    }
    const feed = mode => p.evaluate(mode => {
      const now = Date.now();
      const iso = ms => new Date(ms).toISOString();
      const ramp = (a, b) => Array.from({ length: 60 }, (_, i) => Math.round(a + (b - a) * i / 59));
      const gappy = ramp(20, 60).map((v, i) => (i < 20 || (i > 30 && i < 34) ? null : v));
      const up = s => ({ started_at: iso(now - s * 1000) });
      const send = (room, machine, process) => onRoomStats({ v: 1, room, at: iso(now), process, machine });
      if (mode === "full") {
        send("room-d", { cpu_pct: 62, cpu_series_pct: gappy, mem_used_bytes: 21e9, mem_total_bytes: 32e9, mem_series_pct: ramp(50, 66) }, up(9999));
        send("room-e", { cpu_pct: 30, cpu_series_pct: ramp(10, 30), mem_used_bytes: 55e9, mem_total_bytes: 64e9, mem_series_pct: ramp(70, 86) }, up(9999));
        send("room-a", { mem_used_bytes: 8e9, mem_total_bytes: 16e9, mem_series_pct: ramp(45, 50) }, up(9999));
      } else if (mode === "none") {
        for (const r of ["room-d", "room-e", "room-a"]) send(r, undefined, up(9999));
      } else if (mode === "empty") {
        for (const r of ["room-d", "room-e"]) send(r, {}, up(9999));
        send("room-a", undefined, up(9999));
      } else if (mode === "young") {
        send("room-d", { mem_used_bytes: 8e9, mem_total_bytes: 16e9 }, up(5));
        send("room-e", { cpu_pct: 30, cpu_series_pct: ramp(10, 30), mem_used_bytes: 55e9, mem_total_bytes: 64e9, mem_series_pct: ramp(70, 86), stale_since: iso(now - 600e3) }, up(9999));
        send("room-a", { mem_used_bytes: 8e9, mem_total_bytes: 16e9 }, up(9999));
      }
      const m = document.getElementById("rooms-menu");
      const tile = n => m.querySelector(`.rtile[data-room="${n}"] .rd-band.machine`);
      const all = m.querySelector(".rtile.all");
      const rowsOf = t => [...t.querySelectorAll(".rd-rooms .rd-row")].map(r => r.textContent.replace(/\s+/g, " ").trim());
      return {
        hub: roomsHubBuild(),
        machine: Object.fromEntries(["room-d", "room-e", "room-a"].map(n => [n, {
          text: tile(n).textContent.replace(/\s+/g, " ").trim(),
          sparks: [...tile(n).querySelectorAll("svg.rd-spark")].map(s => s.getAttribute("class").replace("rd-spark ", "")),
          polylines: [...tile(n).querySelectorAll("svg.rd-spark.cpu polyline")].length,
          dash: !!tile(n).querySelector(".rd-note .rd-dash"),
        }])),
        allRows: rowsOf(all),
        allDash: all.querySelector(".rd-rooms").textContent.includes("\u2014"),
        allH: all.getBoundingClientRect().height,
      };
    }, mode);
    const has = (label, ok, extra) => { if (!ok) fail("roomsMachine: " + label + (extra ? ": " + JSON.stringify(extra) : "")); };

    // All five fields: two sparklines, the figures, a gap where the samples are null.
    const full = await feed("full");
    if (process.env.SPARK_SHOTS) {
      fs.mkdirSync(process.env.SPARK_SHOTS, { recursive: true });
      for (const w of [140, 260]) {
        await p.evaluate(w => document.querySelectorAll("#rooms-menu .rtile .rd-band.machine").forEach(b => { b.style.width = w + "px"; }), w);
        const band = p.locator('#rooms-menu .rtile[data-room="room-d"] .rd-band.machine');
        await band.screenshot({ path: path.join(process.env.SPARK_SHOTS, "machine-band-" + w + ".png") });
        await p.evaluate(() => document.querySelectorAll("#rooms-menu .rtile .rd-band.machine").forEach(b => { b.style.width = ""; }));
      }
    }
    for (const w of [110, 140, 180, 260, 420]) {
      const bad = await p.evaluate(w => {
        const out = [];
        for (const band of document.querySelectorAll("#rooms-menu .rtile .rd-band.machine")) {
          band.style.width = w + "px";
          const edge = band.getBoundingClientRect().right;
          for (const sp of band.querySelectorAll(".rd-spark")) {
            const r = sp.getBoundingClientRect().right;
            if (r > edge + 0.5) out.push(sp.getAttribute("class") + " " + r.toFixed(1) + ">" + edge.toFixed(1));
          }
          for (const fig of band.querySelectorAll(".rd-rate > span")) {
            if (fig.scrollWidth > fig.clientWidth + 1 || fig.getBoundingClientRect().right > edge + 0.5) out.push("figure clipped: " + fig.textContent.trim());
          }
          for (const row of band.querySelectorAll(".rd-rate")) {
            if (row.scrollWidth > row.clientWidth + 1) out.push("row " + row.textContent.trim().slice(0, 12) + " " + row.scrollWidth + ">" + row.clientWidth);
          }
          band.style.width = "";
        }
        return out;
      }, w);
      if (bad.length) fail("roomsMachine: a sparkline runs past its box at " + w + "px: " + bad.join("; "));
    }
    const g3 = full.machine["room-d"];
    has("room-d did not draw a cpu and a mem sparkline", g3.sparks.join(",") === "cpu,mem", g3);
    has("room-d cpu and mem figures", /cpu 62%/.test(g3.text) && /mem 66%/.test(g3.text) && /21\/32 GB used/.test(g3.text), g3.text);
    has("a null sample in the cpu series was not a gap (expected two runs)", g3.polylines === 2, g3);
    const gapPoints = await p.evaluate(() => [...document.querySelectorAll('.rtile[data-room="room-d"] svg.rd-spark.cpu polyline')]
      .map(l => l.getAttribute("points").split(" ").length));
    has("the gap runs do not hold the samples they should", gapPoints[0] === 11 && gapPoints[1] === 26, gapPoints);
    has("a plain null-free series is one polyline", await p.evaluate(() =>
      document.querySelectorAll('.rtile[data-room="room-e"] svg.rd-spark.cpu polyline').length) === 1);
    // macOS shape: memory, no CPU, up for a while: unavailable, in words, no dash.
    const mini = full.machine["room-a"];
    has("room-a cpu was not said to be unavailable", /cpu: not available on this room/.test(mini.text) && /mem 50%/.test(mini.text) && /8\/16 GB used/.test(mini.text), mini.text);
    has("room-a drew a cpu sparkline", mini.sparks.join(",") === "mem", mini);
    // All-rooms rows: busiest and tightest, from rooms that report. The hub build is unknown in
    // this fixture only if roomsHubBuild is empty, so the rows are checked by content.
    has("all-rooms busiest row", full.allRows.some(r => /busiest room-d 62%/.test(r)), full.allRows);
    // The demo's rooms are not all on the hub's build, so the warning row is drawn and the memory
    // line gives way to it: three rows and never four.
    has("all-rooms build warning row", full.allRows.some(r => /1 not the hub's build/.test(r)), full.allRows);
    has("all-rooms band grew past three rows", full.allRows.length === 3 && !full.allRows.some(r => /tightest/.test(r)), full.allRows);
    has("all-rooms rows hold a dash", !full.allDash, full.allRows);
    const onHub = await p.evaluate(() => {
      const h = hubRooms.map(r => Object.assign({}, r, { version: roomsHubBuild() }));
      const t = document.createElement("template");
      t.innerHTML = allRoomsTileHTML(h, false).trim();
      return [...t.content.querySelectorAll(".rd-rooms .rd-row")].map(r => r.textContent.replace(/\s+/g, " ").trim());
    });
    has("with every room on the hub's build the rows are live, busiest and tightest", onHub.length === 3 &&
      /busiest room-d 62%/.test(onHub[1]) && /tightest room-e 86% mem/.test(onHub[2]), onHub);

    // No machine at all: words, no dash, and the all-rooms tile drops its busiest and tightest rows.
    const none = await feed("none");
    for (const n of ["room-d", "room-e", "room-a"]) {
      has(n + " with no machine did not say the build does not report it", /cpu and memory: this room's build does not report them/.test(none.machine[n].text), none.machine[n].text);
      has(n + " with no machine drew a dash or a sparkline", !none.machine[n].dash && !none.machine[n].sparks.length, none.machine[n]);
    }
    has("all-rooms drew busiest or tightest with no cpu or memory from any room", !none.allRows.some(r => /busiest|tightest/.test(r)), none.allRows);
    has("all-rooms tile holds a dash with no machine numbers", !none.allDash, none.allRows);

    // An empty machine object: waiting for the first reading.
    const empty = await feed("empty");
    has("an empty machine did not say it waits for the first reading", /waiting for the first reading/.test(empty.machine["room-d"].text) && !empty.machine["room-d"].dash, empty.machine["room-d"]);
    has("a room with no machine beside an empty one lost its words", /does not report/.test(empty.machine["room-a"].text));

    // Young room: cpu is still due. Stale sample: the time, and dimmed figures.
    const young = await feed("young");
    has("a room started seconds ago said cpu is unavailable", /cpu: waiting for the second reading/.test(young.machine["room-d"].text), young.machine["room-d"].text);
    has("stale_since was not drawn as a time", /stale since \d\d:\d\d/.test(young.machine["room-e"].text), young.machine["room-e"].text);
    has("stale figures are not dimmed", await p.evaluate(() =>
      Number(getComputedStyle(document.querySelector('.rtile[data-room="room-e"] .rd-stale')).opacity) < 0.9));
    has("a stale room was named busiest", !young.allRows.some(r => /busiest room-e/.test(r)), young.allRows);

    // The hub build unknown: the build row is dropped and nothing draws a dash. Known: it is a number.
    const hub = await p.evaluate(() => {
      const all = document.querySelector("#rooms-menu .rtile.all .rd-rooms").textContent;
      return { hub: roomsHubBuild(), row: /not the hub's build/.test(all), dash: all.includes("\u2014") };
    });
    has("the build row and the dash", hub.hub ? hub.row && !hub.dash : !hub.row && !hub.dash, hub);
    has("hub build and the none-fixture rows", none.allRows.length === 2 && /live/.test(none.allRows[0]) && /not the hub's build/.test(none.allRows[1]), none.allRows);
    const unknown = await p.evaluate(() => {
      const was = window.roomsDemoLive;
      roomsDemoLive = false;
      try {
        const h = allRoomsTileHTML(hubRooms, false);
        return { hub: roomsHubBuild(), row: /not the hub's build/.test(h), dash: /rd-rooms[\s\S]*\u2014/.test(h) };
      } finally { roomsDemoLive = was; }
    });
    has("with the hub build unknown the row was drawn or a dash showed", unknown.hub === "" && !unknown.row && !unknown.dash, unknown);

    // The all-rooms tile is no taller with the rows than without them.
    const tall = { full: full.allH, none: none.allH };
    has("the all-rooms tile grew with the new rows", tall.full <= tall.none + 8, tall);

    await feed("full");

    // Phone: the tiles stack and nothing is wider than the window.
    await p.setViewportSize({ width: 390, height: 844 });
    await p.evaluate(() => { const m = document.getElementById("rooms-menu"); m.hidden = true; openRooms(); });
    await feed("full");
    const phone = await p.evaluate(() => {
      const m = document.getElementById("rooms-menu");
      const wide = [...m.querySelectorAll(".rtile *")].filter(e => e.getBoundingClientRect().right > 390.5)
        .map(e => e.className && e.className.baseVal === undefined ? e.className : e.tagName).slice(0, 5);
      return { right: m.getBoundingClientRect().right, sw: m.scrollWidth, cw: m.clientWidth, wide,
        doc: document.documentElement.scrollWidth,
        sparks: m.querySelectorAll('.rtile[data-room="room-d"] svg.rd-spark').length };
    });
    has("at 390x844 the rooms menu overflows", phone.right <= 390 && phone.sw <= phone.cw + 1 && !phone.wide.length && phone.doc <= 390 && phone.sparks >= 2, phone);
    await feed("none");
    const phone2 = await p.evaluate(() => {
      const m = document.getElementById("rooms-menu");
      return { sw: m.scrollWidth, cw: m.clientWidth, doc: document.documentElement.scrollWidth };
    });
    has("at 390x844 the words overflow the menu", phone2.sw <= phone2.cw + 1 && phone2.doc <= 390, phone2);
    if (errors.length) fail("roomsMachine: the page threw: " + errors.join(" | "));
  } finally {
    await ctx.close();
  }
}

// ── a hub that is down is noticed once, and the board holds its other pollers ──
async function hubGateSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  let down = false, bad503 = 0, healthAsks = 0, readsWhileDown = 0;
  const logged = [];
  await p.route(/\/(v1|_hub)\//, async r => {
    const u = new URL(r.request().url());
    if (u.pathname === "/v1/health") {
      healthAsks++;
      if (down) return r.fulfill({ status: 503, body: "down" });
      return r.continue();
    }
    if (down && r.request().method() === "GET" && !/\/v1\/(events|stream)|\/attach/.test(u.pathname)) return r.fulfill({ status: 503, body: "hub is restarting" });
    return r.continue();
  });
  p.on("response", res => { if (res.status() === 503 && !/\/v1\/health/.test(res.url())) { bad503++; if (process.env.GATE_DEBUG) console.log("503", res.url()); } });
  p.on("console", m => { if (m.type() === "error" && /503/.test(m.text())) logged.push(m.text()); });
  try {
    await p.clock.install();
    await p.goto(base + "/raw", { waitUntil: "load" });
    await fakePause(p);
    await fakeTick(p, 1500);
    // The hub goes down, then a burst of every kind of poller reads at once.
    down = true; bad503 = 0; logged.length = 0;
    // Pollers fire on their own timers, so the first one finds out and the rest are behind it.
    await p.evaluate(() => { api("/v1/tasks").catch(() => {}); });
    await fakeWait(p, () => !!hubGateP, null, 5000);
    await p.evaluate(() => { for (const u of ["/v1/settings", "/v1/harnesses", "/v1/providers", "/v1/permissions", "/v1/themes", "/v1/shares"]) api(u).catch(() => {}); });
    await fakeTick(p, 300);
    const first = bad503;
    await p.evaluate(() => { for (const u of ["/v1/tasks", "/v1/settings", "/v1/harnesses", "/v1/providers", "/v1/prs"]) api(u).catch(() => {}); });
    await fakeTick(p, 2500);
    if (bad503 !== first) fail("hubGate: pollers kept asking a hub known to be down (" + first + " then " + bad503 + ")");
    if (first > 1) fail("hubGate: the first burst logged " + first + " failures, wanted 1");
    // One probe answers, and the held reads go out and finish.
    down = false;
    const done = await fakeRun(p, (_, done) => { api("/v1/settings").then(() => done(true), e => done(String(e && e.message))); });
    if (done !== true) fail("hubGate: reads did not resume once the hub answered: " + done);
  } finally {
    await ctx.close();
  }
  if (!bad) console.log("hubGate ok");
}

// ── a read answers at once while six writes hang (b-board-api-slots-freeze) ──
async function apiSlotsSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  let held = 0;
  await p.route("**/v1/held-write", () => { held++; });
  try {
    await p.clock.install();
    await p.goto(base + "/raw", { waitUntil: "load" });
    await fakePause(p);
    await fakeTick(p, 1500);
    await p.evaluate(() => {
      window.__writes = [];
      for (let i = 0; i < API_MAX_INFLIGHT; i++) {
        api("/v1/held-write", { method: "POST", body: "{}" }).then(() => window.__writes.push("ok"), e => window.__writes.push(e.message));
      }
    });
    await untilTrue(async () => held >= 3 && await p.evaluate(() => apiQueue.length + apiInflight >= API_MAX_INFLIGHT), 5000, "the six writes were out or queued");
    const read = () => p.evaluate(() => { window.__read = null; api("/v1/tasks").then(() => { window.__read = true; }, e => { window.__read = String(e.message); }); });
    await read();
    const answered = await fakeWait(p, () => window.__read !== null, null, 2000, 100).then(() => true, () => false);
    const got = await p.evaluate(() => window.__read);
    if (!answered || got !== true) fail("apiSlots: a read did not answer within 2s while six writes hung: " + got);
    const freed = await fakeWait(p, () => window.__writes.length === API_MAX_INFLIGHT, null, 121000, 1000).then(() => true, () => false);
    if (!freed) fail("apiSlots: six held writes were not all timed out after 121s: " + await p.evaluate(() => JSON.stringify(window.__writes)));
  } finally {
    await ctx.close();
  }
}

// ── a write goes out at once while six reads hang (b-paste-image-stall-20s) ──
async function apiSlotsReadsSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  let held = 0, wrote = 0;
  await p.route("**/v1/held-read", () => { held++; });
  await p.route("**/v1/one-write", route => { wrote++; route.fulfill({ status: 200, contentType: "application/json", body: "{}" }); });
  try {
    await p.clock.install();
    await p.goto(base + "/raw", { waitUntil: "load" });
    await fakePause(p);
    await fakeTick(p, 1500);
    await p.evaluate(() => {
      for (let i = 0; i < API_MAX_INFLIGHT; i++) api("/v1/held-read").catch(() => {});
    });
    await untilTrue(async () => held >= 3, 5000, "the held reads were out");
    await p.evaluate(() => { window.__w = null; api("/v1/one-write", { method: "POST", body: "{}" }).then(() => { window.__w = true; }, e => { window.__w = String(e.message); }); });
    const answered = await fakeWait(p, () => window.__w !== null, null, 2000, 100).then(() => true, () => false);
    if (!answered || wrote !== 1) fail("apiSlotsReads: a write waited on six hung reads, sent " + wrote);
  } finally {
    await ctx.close();
  }
}

// ── a click goes ahead of queued reads, an upload past a full cap, and a card's 503 leaves the hub gate open ──
async function apiSlotsOrderSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const heldReads = [], arrived = [];
  await p.route("**/v1/held-read*", r => { heldReads.push(r); });
  await p.route("**/v1/held-write", () => {});
  await p.route("**/v1/quick-*", r => { arrived.push(new URL(r.request().url()).pathname.slice(4)); r.fulfill({ status: 200, contentType: "application/json", body: "{}" }); });
  await p.route("**/v1/tasks/gone-room/diff*", r => r.fulfill({ status: 503, body: "the room is not answering" }));
  try {
    await p.goto(base + "/raw", { waitUntil: "load" });
    await p.waitForFunction(() => typeof apiQueue !== "undefined" && typeof walkOfferRead === "function");
    const gate = await p.evaluate(async () => {
      try { await api("/v1/tasks/gone-room/diff"); } catch (e) {}
      return !!hubGateP;
    });
    if (gate) fail("apiSlotsOrder: a card's 503 from an away room closed the hub gate on every read");
    await p.evaluate(() => {
      for (let i = 0; i < API_MAX_INFLIGHT - 1; i++) api("/v1/held-read?" + i).catch(() => {});
      api("/v1/held-write", { method: "POST", body: "{}" }).catch(() => {});
    });
    await untilTrue(() => heldReads.length >= 4, 5000, "four reads and a write held every slot");
    await p.evaluate(() => {
      for (let i = 0; i < 3; i++) api("/v1/quick-read?" + i).catch(() => {});
      api("/v1/quick-write", { method: "POST", body: "{}" }).catch(() => {});
    });
    const queued = await p.evaluate(() => [apiInflight === API_MAX_INFLIGHT, apiQueue.length, lagFetches()]);
    if (!queued[0] || queued[1] < 4) fail("apiSlotsOrder: the cap was not full with four queued: " + JSON.stringify(queued));
    if (!/quick-read x3/.test(queued[2])) fail("apiSlotsOrder: the fetch line does not name what is queued: " + queued[2]);
    await heldReads[0].fulfill({ status: 200, contentType: "application/json", body: "{}" });
    await untilTrue(() => arrived.length >= 1, 5000, "a queued call went out when a read answered");
    if (arrived[0] !== "quick-write") fail("apiSlotsOrder: a queued read went ahead of a queued write: " + arrived.join());
    await p.evaluate(() => {
      for (let i = 0; i < API_MAX_INFLIGHT; i++) api("/v1/held-read?again" + i).catch(() => {});
      api("/v1/held-write", { method: "POST", body: "{}" }).catch(() => {});
    });
    await p.waitForFunction(() => apiInflight >= API_MAX_INFLIGHT && apiQueue.length > 0, null, { timeout: slow(5000) });
    await p.evaluate(() => {
      const form = new FormData();
      form.append("file", new File([new Uint8Array(1024)], "pasted.png", { type: "image/png" }));
      api("/v1/quick-upload", { method: "POST", body: form }).catch(() => {});
    });
    await untilTrue(() => arrived.includes("quick-upload"), 3000, "the upload").catch(() =>
      fail("apiSlotsOrder: an upload waited for a slot behind a full cap: " + arrived.join()));
  } finally {
    await ctx.close();
  }
}

// ── a board full of done cards asks their diffs two at a time, and a failed diff is not asked on every paint ──
async function walkOfferBurstSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const held = [];
  let asked = 0;
  await p.route(/\/v1\/tasks\/wo-\d+\/diff/, r => { asked++; held.push(r); });
  try {
    await p.goto(base + "/raw", { waitUntil: "load" });
    await p.waitForFunction(() => typeof walkOfferRead === "function" && typeof dockLoad === "function");
    await p.evaluate(() => { for (let i = 0; i < 10; i++) walkOfferRead({ id: "wo-" + i, status: "done", recap_at: "r1", worktree: "/w" }); });
    await untilTrue(() => held.length >= 2, 5000, "the first diffs were asked");
    await new Promise(r => setTimeout(r, 300)); // wait: no third read may start while two are out
    if (asked !== 2) fail("walkOfferBurst: " + asked + " diffs asked at once, want 2");
    while (asked < 10) {
      const r = held.shift();
      if (r) await r.fulfill({ status: 503, body: "the room is not answering" });
      else await new Promise(res => setTimeout(res, 20)); // wait: the next read is a pump away
    }
    for (const r of held.splice(0)) await r.fulfill({ status: 503, body: "the room is not answering" });
    await p.waitForFunction(() => [...walkOffers.values()].every(o => !o.pending));
    const again = await p.evaluate(() => {
      for (let i = 0; i < 10; i++) walkOfferRead({ id: "wo-" + i, status: "done", recap_at: "r1", worktree: "/w" });
      const o = walkOffers.get("wo-0");
      return { n: o.n, wait: o.retryAt - Date.now() };
    });
    if (asked !== 10) fail("walkOfferBurst: a failed diff was asked again on the next paint: " + asked + " asks");
    if (again.n !== -1 || !(again.wait > 1000)) fail("walkOfferBurst: a failed diff is not waiting to be asked again: " + JSON.stringify(again));
    const dockLoads = await p.evaluate(async () => {
      let n = 0;
      const paint = window.dockPaint;
      window.dockPaint = () => {};
      dock.tenant = { load: async () => { n++; throw Object.assign(new Error("not answering"), { status: 503 }); } };
      dock.taskId = "wo-dock";
      await dockLoad();
      for (let i = 0; i < 5; i++) dockResync();
      const backed = n;
      dockReset();
      dock.tenant = { load: async () => { n++; throw Object.assign(new Error("no walk"), { status: 409 }); } };
      await dockLoad();
      dockResync();
      const out = { backed, refused: n - backed };
      window.dockPaint = paint;
      dockReset();
      return out;
    });
    if (dockLoads.backed !== 1) fail("walkOfferBurst: the dock asked a 503 again on every card event: " + JSON.stringify(dockLoads));
    if (dockLoads.refused !== 2) fail("walkOfferBurst: a refusal that is an answer was held back: " + JSON.stringify(dockLoads));
  } finally {
    await ctx.close();
  }
}

// ── a pasted image reaches the server while the board's reads hang (b-paste-image-stall-20s) ──
// Real sockets, not page.route: the browser's per-host socket pool, where the stall was, is only on the wire.
async function apiSlotsPasteSection(browser, base) {
  const was = mock.tasksMode;
  mock.tasksMode = "land";
  landCard("land-live", { supervised: true, created_at: "2026-09-19T12:00:00Z" });
  mock.landList = [mock.LAND["land-live"]];
  mock.landPerms = [];
  mock.uploadsAt = [];
  const hung0 = hungResponses.length;
  const ctx = await landContext(browser);
  const paste = async (pg, name) => {
    mock.uploadsAt = [];
    const t0 = Date.now();
    await pg.evaluate(() => {
      const dt = new DataTransfer();
      dt.items.add(new File([new Uint8Array(200 * 1024)], "pasted.png", { type: "image/png" }));
      document.getElementById("t-screen").dispatchEvent(
        new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
    });
    const up = await untilTrue(() => mock.uploadsAt.length > 0, 3000, "the upload").then(() => true, () => false);
    console.log("TIMING apiSlotsPaste " + name + ": upload reached the server " + (up ? mock.uploadsAt[0] - t0 + "ms" : "not within 3000ms") +
      " after the paste, " + (hungResponses.length - hung0) + " reads held");
    if (!up) fail("apiSlotsPaste: " + name + ": a pasted image did not reach the server within 3s while the board's reads hung");
    return up;
  };
  try {
    const p = await ctx.newPage();
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForSelector("#stack-list .stackrow", { timeout: slow(15000) });
    await untilTrue(() => openStreams.length > 0, slow(5000), "the board's event stream opened");
    await attachRetry(p, { unit: "apiSlotsPaste", id: "land-live", check: () => termTask && termTask.id === "land-live" });
    await p.evaluate(() => { for (let i = 0; i < API_MAX_INFLIGHT; i++) api("/v1/held-read?" + i).catch(() => {}); });
    await untilTrue(async () => hungResponses.length - hung0 >= 3 && await p.evaluate(() => apiQueue.length > 0), slow(5000), "the held reads were out");
    await paste(p, "one window");
    hungResponses.splice(hung0).forEach(r => { try { r.destroy(); } catch (e) {} });

    // A popped-out terminal beside the board: two event streams, and the board's reads through api and bare fetch.
    const streams = openStreams.length;
    const solo = await ctx.newPage();
    await solo.goto(base + "/#term=land-live", { waitUntil: "domcontentloaded" });
    await untilTrue(() => openStreams.length > streams, slow(5000), "the popped-out window's event stream opened");
    await attachRetry(solo, { unit: "apiSlotsPaste", id: "land-live", attach: false, check: () => termTask && termTask.id === "land-live" });
    await p.evaluate(() => {
      window.__lost = [];
      for (let i = 0; i < 2; i++) api("/v1/held-read?a" + i).catch(e => window.__lost.push(String(e.message)));
      for (let i = 0; i < 2; i++) fetch("/v1/held-read?f" + i).catch(e => window.__lost.push(String(e.message)));
    });
    await untilTrue(() => hungResponses.length - hung0 >= 4, slow(5000), "the board's four held reads were out");
    if (await paste(solo, "popped-out window")) {
      await untilTrue(() => hungResponses.length - hung0 >= 8, slow(7000), "the board asked its held reads again").catch(e => fail("apiSlotsPaste: " + e.message));
      const lost = await p.evaluate(() => window.__lost);
      if (lost.length) fail("apiSlotsPaste: a read that gave way to the upload failed its caller: " + JSON.stringify(lost));
    }
  } finally {
    await ctx.close();
    hungResponses.splice(hung0).forEach(r => { try { r.destroy(); } catch (e) {} });
    mock.uploadsAt = null;
    mock.landList = []; mock.landPerms = [];
    mock.tasksMode = was;
  }
}

// ── a pasted image reaches the server while a walk window's reads hang (b-walk-upload-yield) ──
async function walkYieldSection(browser, base) {
  const was = mock.tasksMode;
  mock.tasksMode = "land";
  landCard("land-live", { supervised: true, created_at: "2026-09-19T12:00:00Z" });
  mock.landList = [mock.LAND["land-live"]];
  mock.landPerms = [];
  mock.uploadsAt = [];
  const hung0 = hungResponses.length;
  const ctx = await landContext(browser);
  try {
    const p = await ctx.newPage();
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForSelector("#stack-list .stackrow", { timeout: slow(15000) });
    await untilTrue(() => openStreams.length > 0, slow(5000), "the board's event stream opened");
    await attachRetry(p, { unit: "walkYield", id: "land-live", check: () => termTask && termTask.id === "land-live" });
    const streams = openStreams.length;
    const w = await ctx.newPage();
    await w.goto(base + "/walk.html#task=land-live", { waitUntil: "domcontentloaded" });
    await untilTrue(() => openStreams.length > streams, slow(5000), "the walk window's event stream opened");
    await w.evaluate(() => {
      window.__lost = [];
      for (let i = 0; i < 4; i++) fetch("/v1/held-read?w" + i).catch(e => window.__lost.push(String(e.message)));
    });
    await untilTrue(() => hungResponses.length - hung0 >= 4, slow(5000), "the walk's four held reads were out");
    const t0 = Date.now();
    await p.evaluate(() => {
      const dt = new DataTransfer();
      dt.items.add(new File([new Uint8Array(200 * 1024)], "pasted.png", { type: "image/png" }));
      document.getElementById("t-screen").dispatchEvent(
        new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
    });
    const up = await untilTrue(() => mock.uploadsAt.length > 0, 3000, "the upload").then(() => true, () => false);
    console.log("TIMING walkYield: upload reached the server " + (up ? mock.uploadsAt[0] - t0 + "ms" : "not within 3000ms") + " after the paste");
    if (!up) fail("walkYield: a pasted image did not reach the server within 3s while the walk window's reads hung");
    else {
      await untilTrue(() => hungResponses.length - hung0 >= 8, slow(7000), "the walk asked its held reads again").catch(e => fail("walkYield: " + e.message));
      const lost = await w.evaluate(() => window.__lost);
      if (lost.length) fail("walkYield: a walk read that gave way to the upload failed its caller: " + JSON.stringify(lost));
    }
  } finally {
    await ctx.close();
    hungResponses.splice(hung0).forEach(r => { try { r.destroy(); } catch (e) {} });
    mock.uploadsAt = null;
    mock.landList = []; mock.landPerms = [];
    mock.tasksMode = was;
  }
}

// The recogniser editor's default repo: read into the box from the row, and saved back with what was typed.
async function recogniserRepoSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  const errors = [];
  const json = (route, status, body) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
  const zd = { id: "zd", label: "zendesk ticket", pattern: "^https://z/(?P<num>\\d+)$", rank: 50, enabled: true, room: "room-g",
    kind: "zendesk", title: "zendesk-{num}", tags: "zendesk", cwd: "", prompt: "read it", branch: "zendesk-{num}",
    window: "", theme: "", fetch: "", fetch_args: [], fetch_cwd: "", default_repo: "github.com/openziti/ziti" };
  const puts = [];
  await ctx.route(/\/v1\/recognisers(\/|\?|$)/, async route => {
    const req = route.request();
    if (req.method() === "PUT") { puts.push(JSON.parse(req.postData() || "{}")); return json(route, 200, puts[puts.length - 1]); }
    return json(route, 200, { recognisers: [zd] });
  });
  try {
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(e.message));
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof editRecogniser === "function" && typeof renderRecognisers === "function", null, { timeout: slow(15000) });
    await p.evaluate(async () => { await renderRecognisers(); editRecogniser("zd", "room-g"); });
    await p.waitForFunction(() => document.getElementById("recogniser").open, null, { timeout: slow(5000) })
      .catch(() => fail("recogniserRepo: the editor did not open"));
    if (await p.inputValue("#r-default-repo") !== "github.com/openziti/ziti") fail("recogniserRepo: the default repo was not read in");
    await p.fill("#r-default-repo", "github.com/openziti/zrok");
    await p.evaluate(() => saveRecogniser());
    await p.waitForFunction(() => !document.getElementById("recogniser").open, null, { timeout: slow(5000) })
      .catch(() => fail("recogniserRepo: the save did not close the editor"));
    if (!puts.length || puts[0].default_repo !== "github.com/openziti/zrok") fail("recogniserRepo: saved " + JSON.stringify(puts[0]));
    if (errors.length) fail("recogniserRepo: page errors: " + errors.join(" | "));
  } finally { await ctx.close(); }
  if (!bad) console.log("recogniserRepo ok");
}

// roomsRelease: the rooms menu says which machines run an older release than GitHub's, the hub first, with the update
// release state on each row, which never warns, and says nothing it cannot know: unchecked, offline, checking and ahead.
async function roomsReleaseSection(browser, base) {
  const wasHub = mock.hubMode, wasRoomG = mock.roomGAttached;
  mock.hubMode = true;
  mock.roomGAttached = true;
  mock.ALPHA.setup = { answering: true, issues: [] };
  mock["ROOM-G"].setup = { answering: true, issues: [] };
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", e => errors.push(String(e)));
  const has = (label, ok, extra) => { if (!ok) fail("roomsRelease: " + label + (extra ? ": " + JSON.stringify(extra) : "")); };
  try {
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof hubRooms !== "undefined" && hubRooms.length === 2 &&
      !document.getElementById("rooms").hidden, null, { timeout: slow(15000) });
    await p.evaluate(async () => { await loadRelease(); loadRelease = async () => {}; });
    const show = (info, versions, dismissed) => p.evaluate(([info, versions, dismissed]) => {
      localStorage.removeItem("atrium.update.dismissed");
      if (dismissed) localStorage.setItem("atrium.update.dismissed", dismissed);
      hubRooms.forEach((r, i) => { r.version = versions[i]; });
      releaseInfo = info;
      paintRooms();
      const pop = document.getElementById("setuppop"), pill = document.getElementById("rooms");
      return { warn: pill.classList.contains("warn"), count: document.getElementById("rooms-u").hidden ? "" : document.getElementById("rooms-u").textContent,
        rows: [...pop.querySelectorAll(".rm")].map(r => r.querySelector("h5") ? r.querySelector("h5").textContent + " " +
          (r.querySelector(".ver") || { textContent: "" }).textContent + " " + (r.querySelector(".ok") ? "ok" : (r.querySelector(".mk") || { textContent: "" }).textContent) : ""),
        its: [...pop.querySelectorAll(".it")].map(r => r.textContent.replace(/\s+/g, " ").trim()),
        line: (pop.querySelector(".relline") || { textContent: "" }).textContent,
        chip: document.getElementById("rooms-t").textContent, hubHead: !!pop.querySelector(".pophead .rm h5"), sum: /rooms? differ/.test(pop.textContent) ? pop.textContent : "", buttons: [...pop.querySelectorAll("button")].map(b => b.textContent) };
    }, [info, versions, dismissed || ""]);
    const ok = { latest: "v1.8.0", url: "https://github.com/dovholuknf/atrium/releases/tag/v1.8.0", state: "ok", hub: "1.7.4", checked_at: new Date().toISOString() };

    let s = await show(null, ["1.8.0", "1.8.0"]);
    has("with no release answer the menu changed", s.count === "" && s.line === "" && s.rows.every(r => !/ver|v?1\.8/.test(r)), s);

    s = await show(ok, ["1.8.0", "1.7.2"]);
    has("the hub is not in the header", s.hubHead && /^hub 1\.7\.4 /.test(s.rows[0]), s.rows);
    has("behind the release warned or was counted", !s.warn && s.count === "" && !s.sum && /^\d+\/2 rooms$/.test(s.chip), s);
    has("the room's release state is wrong", s.rows.includes("hub 1.7.4 behind v1.8.0") && s.rows.some(r => / 1\.7\.2 behind v1\.8\.0$/.test(r)) && !s.its.length, s);
    has("a dismiss or copy button is offered", !s.buttons.includes("dismiss") && !s.buttons.includes("copy"), s.buttons);

    s = await show(ok, ["1.8.0", "1.8.0"]);
    has("the hub behind alone counted as a room", !s.warn && s.count === "" && s.rows.includes("hub 1.7.4 behind v1.8.0") && !s.sum && /^\d+\/2 rooms$/.test(s.chip), s);

    s = await show(Object.assign({}, ok, { hub: "v1.8.0" }), ["1.8.0", "v1.8.0"]);
    has("all current still warns or counts", !s.warn && s.count === "" && s.rows.every(r => /ok$/.test(r)) && !s.its.length && !s.sum, s);

    s = await show(Object.assign({}, ok, { state: "unknown", checked_at: new Date(Date.now() - 3 * 3600e3).toISOString() }), ["1.7.0", "1.8.0"]);
    has("offline drew a warning or a check", !s.warn && s.count === "" && !s.its.length && s.rows.every(r => !/ok$/.test(r)) && /last checked 3h/.test(s.line), s);

    s = await show(Object.assign({}, ok, { state: "unknown", checked_at: "" }), ["1.7.0", "1.8.0"]);
    has("never checked did not say so", /never checked/.test(s.line) && !s.warn, s);

    s = await show(Object.assign({}, ok, { state: "checking", checked_at: "" }), ["1.7.0", "1.8.0"]);
    has("checking drew a warning or missed its line", /checking github/.test(s.line) && !s.warn && s.rows.some(r => /…$/.test(r)), s);

    s = await show(Object.assign({}, ok, { hub: "1.9.0-dev" }), ["1.8.0", "1.9.0-dev"]);
    has("ahead of the release warned or said so", !s.warn && s.rows.some(r => / 1\.9\.0-dev ok$/.test(r)) && !s.rows.some(r => /ahead/.test(r)), s);

    const red = await p.evaluate(() => {
      releaseInfo = null;
      hubRooms.forEach(r => { r.version = ""; });
      const n = hubRooms[0].name;
      roomStats[n] = { alert: { runners_missing: ["codex"], logins_due: [{ runner: "claude" }] } };
      paintRooms();
      const pill = document.getElementById("rooms"), pop = document.getElementById("setuppop");
      return { red: pill.classList.contains("red"), sum: /rooms? differ/.test(pop.textContent) ? pop.textContent : "",
        ks: [...pop.querySelectorAll(".it.red .k")].map(e => e.textContent), color: getComputedStyle(pill).color };
    });
    has("a room with a login or runner problem turned the chip red on a matching build", !red.red, red);
    has("the popup does not list login and runner in red", red.ks.join() === "login,runner" || red.ks.join() === "runner,login", red);
    has("the menu repeats the count the pill already shows", !red.sum, red);
    await p.evaluate(() => { roomStats[hubRooms[0].name] = {}; paintRooms(); });
    has("the chip stayed red with no problem", !(await p.evaluate(() => document.getElementById("rooms").classList.contains("red"))));
    await p.evaluate(() => localStorage.removeItem("atrium.update.dismissed"));
  } finally {
    mock.hubMode = wasHub;
    mock.roomGAttached = wasRoomG;
    delete mock.ALPHA.setup;
    delete mock["ROOM-G"].setup;
    await ctx.close();
  }
  if (errors.length) fail("roomsRelease: the page threw: " + errors.join(" | "));
}

// roomsMenuScroll: the rooms dropdown, scrolled to its end, shows the last tile whole above the window's bottom edge.
async function roomsMenuScrollSection(browser, base) {
  const shots = process.env.ROOMS_MENU_SHOTS || "";
  const skip = () => localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true }));
  for (const [name, vw, vh] of [["desktop", 1280, 700], ["phone", 400, 700]]) {
    const ctx = await browser.newContext({ viewport: { width: vw, height: vh } });
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(String(e)));
    await p.addInitScript(skip);
    try {
      await p.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
      await p.waitForFunction(() => typeof roomsDemoLive !== "undefined" && roomsDemoLive &&
        roomsDemoTicks > 0 && !document.getElementById("rooms").hidden, null, { timeout: slow(15000) });
      await p.evaluate(() => clearInterval(roomsDemoTimer));
      await p.evaluate(() => { window.fullRooms = hubRooms; hubRooms = hubRooms.slice(0, 1); openRooms(); });
      await p.waitForFunction(() => { const mn = document.getElementById("rooms-menu"); return !mn.hidden && !!mn.style.maxHeight && !!mn.style.top; }, null, { timeout: slow(5000) });
      const m = await p.evaluate(() => {
        const menu = document.getElementById("rooms-menu");
        const more = [];
        for (let i = 0; i < 6; i++) more.push(...window.fullRooms.map(r => ({ ...r, name: r.name + "-" + i })));
        hubRooms = window.fullRooms.concat(more);
        refreshRoomsMenu();
        menu.scrollTop = menu.scrollHeight;
        const mr = menu.getBoundingClientRect();
        const last = [...menu.children].pop().getBoundingClientRect();
        return { scrolls: menu.scrollHeight > menu.clientHeight + 1, atEnd: menu.scrollTop + menu.clientHeight >= menu.scrollHeight - 1,
          menuBottom: mr.bottom, lastBottom: last.bottom, vh: innerHeight };
      });
      if (shots) {
        fs.mkdirSync(shots, { recursive: true });
        await p.screenshot({ path: path.join(shots, "rooms-menu-" + name + ".png") });
      }
      const tag = "roomsMenuScroll " + name + ": ";
      if (!m.scrolls) fail(tag + "the menu did not need to scroll, so it proves nothing: " + JSON.stringify(m));
      if (!m.atEnd) fail(tag + "the menu did not scroll to its end: " + JSON.stringify(m));
      if (m.lastBottom > m.menuBottom + 0.5 || m.menuBottom > m.vh - 4) fail(tag + "the last tile is cut off at the end of the scroll: " + JSON.stringify(m));
      if (errors.length) fail(tag + "page errors: " + errors.join(" | "));
    } finally { await ctx.close(); }
  }
}

// A room's runner logins: the room tile says in words which login to renew, and a healthy room says nothing.
// ROOMS_LOGIN_SHOTS names a folder for the desktop and 390px pictures.
async function roomsLoginSection(browser, base) {
  const skip = () => localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true }));
  const shots = process.env.ROOMS_LOGIN_SHOTS || "";
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", e => errors.push(String(e)));
  await p.addInitScript(skip);
  try {
    await p.clock.install();
    await p.goto(base + "/?demo=rooms", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof roomsDemoLive !== "undefined" && roomsDemoLive &&
      roomsDemoTicks > 0 && !document.getElementById("rooms").hidden, null, { timeout: slow(15000) });
    await fakePause(p);
    await p.evaluate(() => openRooms());
    await p.clock.runFor(2300);
    await p.evaluate(() => clearInterval(roomsDemoTimer));
    await p.clock.runFor(900);
    await p.evaluate(() => {
      const now = Date.now();
      const iso = ms => new Date(ms).toISOString();
      const runners = (claude, codex) => [
        Object.assign({ kind: "claude", resolves: true }, claude), Object.assign({ kind: "codex", resolves: true }, codex)];
      const send = (room, rs, al) => onRoomStats({ v: 1, room, at: iso(now), runners: rs, alert: al });
      send("room-d", runners({ login: "in", login_expires_at: iso(now + 20 * 86400000), login_renews: true }, { login: "in" }));
      send("room-e", runners({ login: "in", login_expires_at: iso(now + 2 * 86400000) }, { login: "in" }),
        { logins_due: [{ kind: "claude", state: "expiring", expires_at: iso(now + 2 * 86400000), fix: "claude auth login" }] });
      send("room-a", runners({ login: "out" }, { login: "in" }), { logins_due: [{ kind: "claude", state: "out", fix: "claude auth login" }] });
    });
    await p.clock.runFor(300);
    const read = () => p.evaluate(() => {
      const m = document.getElementById("rooms-menu");
      const badge = room => {
        const b = m.querySelector(`.rtile[data-room="${room}"] .rd-alert`);
        const c = m.querySelector(`.rtile[data-room="${room}"] .rd-login-copy`);
        return b ? { text: b.textContent, tip: b.dataset.tip, copy: c ? c.dataset.copy : "" } : null;
      };
      const gr = document.createElement("div");
      gr.innerHTML = growlFull({ id: "room-e|runner-login|x", room: "room-e", reason: "runner-login", title: "room-e: a runner needs a login",
        body: "claude login expires soon. On room-e run: claude auth login", subject: "claude auth login", state: "open" });
      const grCopy = gr.querySelector(".gr-fix button.copybit");
      const kind = room => [...m.querySelectorAll(`.rtile[data-room="${room}"] .rd-kinds span`)].map(e => e.dataset.tip);
      return { "room-d": badge("room-d"), "room-e": badge("room-e"), m1: badge("room-a"), kinds: kind("room-e").concat(kind("room-a")),
        grCopy: grCopy ? grCopy.dataset.copy : "", grCode: (gr.querySelector(".gr-fix code") || {}).textContent || "",
        tiles: Object.fromEntries([...m.querySelectorAll(".rtile[data-room]")].map(t => [t.dataset.room, t.scrollWidth - t.clientWidth])),
        sw: m.scrollWidth, cw: m.clientWidth, doc: document.documentElement.scrollWidth };
    });
    const d = await read();
    const has = (label, ok, extra) => { if (!ok) fail("roomsLogin: " + label + ": " + JSON.stringify(extra || d)); };
    has("a healthy room drew an alert", d["room-d"] === null);
    has("the expiring login was not named", d["room-e"] && d["room-e"].text === "login needed" &&
      /claude login expires in 2 days\. On room-e run: claude auth login/.test(d["room-e"].tip) && d["room-e"].copy === "claude auth login");
    has("the logged out runner was not named", d.m1 && /claude is not logged in\. On room-a run: claude auth login/.test(d.m1.tip) &&
      d.m1.copy === "claude auth login");
    has("the growler has no copy beside its command", d.grCopy === "claude auth login" && d.grCode === "claude auth login");
    has("the runner chip lost its login line", d.kinds.some(k => /claude\. logged in, token expires/.test(k)) &&
      d.kinds.some(k => /claude\. not logged in/.test(k)));
    if (shots) {
      fs.mkdirSync(shots, { recursive: true });
      await p.screenshot({ path: path.join(shots, "runner-login-desktop.png") });
    }
    await p.setViewportSize({ width: 390, height: 844 });
    await p.evaluate(() => { const m = document.getElementById("rooms-menu"); m.hidden = true; openRooms(); });
    await p.clock.runFor(300);
    const phone = await read();
    has("at 390px a room with an alert overflows", phone.tiles["room-e"] <= 1 && phone.tiles["room-a"] <= 1 && phone.doc <= 390, phone);
    if (shots) await p.screenshot({ path: path.join(shots, "runner-login-390.png") });
    if (errors.length) fail("roomsLogin: the page threw: " + errors.join(" | "));
  } finally {
    await ctx.close();
  }
}

// roomsThemes: a room attaching re-reads the themes the hub lends, so a row coloured with a brought theme wears it.
async function roomsThemesSection(browser, base) {
  const tag = "roomsThemes: ";
  const was = { hub: mock.hubMode, mode: mock.tasksMode, worn: mock.wornTasks, colors: mock.cardColorsMock };
  const pal = { background: "#102030", foreground: "#e0e0e0", cursor: "#ffcc00", red: "#ff5555", green: "#50fa7b",
    yellow: "#f1fa8c", blue: "#6272a4", cyan: "#8be9fd" };
  let lent = false;
  mock.hubMode = true;
  mock.tasksMode = "worn";
  mock.wornTasks = [Object.assign({}, T1, { id: "rt-docprev", status: "needs-input", supervised: true, pinned: true,
    theme: "", repo: "", display_title: "docpreview/dashboard-fixes", worktree: "D:/worktrees/github/openziti-test-kitchen/docpreview/aug-revisions" })];
  mock.cardColorsMock = { default: "", repos: Object.assign({}, was.colors.repos, { "github/openziti-test-kitchen/docpreview": "operator-test" }) };
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const errors = [];
  try {
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(String(e)));
    await p.route(/\/v1\/themes$/, r => r.fulfill({ status: 200, contentType: "application/json",
      body: JSON.stringify({ themes: lent ? [{ name: "operator-test", palette: pal }] : [] }) }));
    const streams0 = hubStreams.length;
    await p.goto(base, { waitUntil: "domcontentloaded" });
    await p.click('.tab[data-view="terms"]');
    const row = '#term-list .card.tab[data-id="rt-docprev"]';
    await p.waitForSelector(row, { timeout: slow(15000) });
    await untilTrue(() => hubStreams.length > streams0, 5000, "the hub event stream", 50).catch(() => {});
    if (hubStreams.length <= streams0) fail(tag + "the page never opened its hub event stream");
    if (await p.evaluate(sel => document.querySelector(sel).classList.contains("worn"), row)) {
      fail(tag + "the row wore operator-test before any room lent it");
    }
    lent = true;
    hubStreams.forEach(r => { try { r.write("event: rooms\ndata: {}\n\n"); } catch (e) {} });
    await p.waitForFunction(sel => {
      const el = document.querySelector(sel);
      return el && el.classList.contains("worn") && /--card-0:#102030/.test(el.getAttribute("style") || "");
    }, row, { timeout: slow(5000) }).catch(async () => {
      fail(tag + "a room attaching did not re-read the themes, the row is " +
        await p.evaluate(sel => { const el = document.querySelector(sel); return el ? el.className + " " + el.getAttribute("style") : "gone"; }, row));
    });
    if (errors.length) fail(tag + "page errors: " + errors.join(" | "));
  } finally {
    await ctx.close();
    mock.hubMode = was.hub; mock.tasksMode = was.mode; mock.wornTasks = was.worn; mock.cardColorsMock = was.colors;
  }
}

// The reconnecting pill clears. The browser closes a stream the hub refuses with a 4xx for good, so the board has to
// open it again itself.
async function reconnectPillSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const pp = await ctx.newPage();
  const errors = [];
  pp.on("pageerror", e => errors.push(String(e)));
  const wasHub = mock.hubMode;
  mock.hubMode = true;
  mock.sseRetry = 200;
  const pill = () => pp.evaluate(() => { const c = document.getElementById("conn"); return !c.hidden && c.classList.contains("down"); });
  try {
    await pp.clock.install();
    await pp.goto(base, { waitUntil: "domcontentloaded" });
    await fakeWait(pp, () => typeof hubIsHub !== "undefined" && hubIsHub &&
      document.getElementById("conn").classList.contains("live"), null, 15000);
    await fakePause(pp);
    if (await pill()) fail("the reconnecting pill showed while the stream was up.");

    mock.sseRefuse = true;
    mock.sseRefused = 0;
    openStreams.splice(0).forEach(r => { try { r.destroy(); } catch (e) {} });
    await fakeWait(pp, () => !document.getElementById("conn").hidden &&
      document.getElementById("conn").classList.contains("down"), null, 15000)
      .catch(() => fail("a dropped stream did not show the reconnecting pill."));

    let navs = 0;
    pp.on("load", () => navs++);
    await untilTrue(() => mock.sseRefused > 0, 15000, "the browser never retried the refused stream");
    mock.sseRefuse = false;
    await fakeWait(pp, () => document.getElementById("conn").classList.contains("live") &&
      document.getElementById("conn").hidden, null, 30000)
      .catch(() => fail("the reconnecting pill stayed after the stream was restored."));
    if (navs) fail("the board reloaded to get its stream back, " + navs + " times.");
    if (errors.length) fail("page errors: " + errors.join("; "));
  } finally {
    mock.sseRefuse = false;
    await ctx.close();
    mock.hubMode = wasHub;
  }
}

// roomsBoardRepro: five small board bugs, each with the smallest page that shows it.
async function roomsBoardReproSection(browser, base) {
  const tag = "roomsBoardRepro: ";
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  try {
    const p = await ctx.newPage();
    await p.route(/\/v1\/shares$/, r => r.fulfill({ status: 200, contentType: "application/json",
      body: JSON.stringify({ shares: [{ task_id: "c1", address: "https://share.example/it's", mode: "public", token: "abc" }] }) }));
    await p.goto(base, { waitUntil: "load" });
    await p.waitForFunction(() => typeof paintShareList === "function" && typeof openTerm === "function");
    const bad = await p.evaluate(async () => {
      const out = [];
      roomCfgFor = "sparta";
      pastePrefs = { terminal_min_cols_now: 80, shell_command_ok: true };
      fillMachineFields({ terminal_min_cols_now: 200, shell_command_ok: false });
      if (pastePrefs.terminal_min_cols_now !== 80) out.push("another room's settings replaced pastePrefs");

      paintShareList();
      await new Promise(r => { const t = setInterval(() => { if (document.querySelector(".sharerow .copyrow button")) { clearInterval(t); r(); } }, 20); });
      const btn = document.querySelector(".sharerow .copyrow button");
      if (!btn) out.push("the share list drew no copy button");
      else if (btn.onclick === null) out.push("the share copy button's onclick does not parse");

      const screen = document.getElementById("t-screen");
      let live = 0;
      const add = screen.addEventListener;
      screen.addEventListener = function (type, f, o) { if (type === "pointerup" && o === true) live++; return add.call(this, type, f, o); };
      const card = id => ({ id, title: id, status: "running", wire_name: id, supervised: true });
      for (const id of ["a1", "a2", "a3"]) { try { openTerm(card(id)); } catch (e) {} }
      screen.addEventListener = add;
      if (live > 1) out.push(`three opens left ${live} pointerup listeners on #t-screen`);

      hubRooms = [{ name: "r1", setup: { answering: true } }];
      paintSetupPop([], "");
      const pop = document.getElementById("setuppop");
      const first = pop.firstElementChild;
      paintSetupPop([], "");
      if (pop.firstElementChild !== first) out.push("the same content rebuilt the rooms popup");
      return out;
    });
    for (const m of bad) fail(tag + m);

    await p.evaluate(() => {
      window.__socks = [];
      window.WebSocket = class {
        constructor(url) { this.url = url; this.readyState = 0; window.__socks.push(this); }
        send() {}
        close() { this.readyState = 3; }
      };
      window.WebSocket.OPEN = 1; window.WebSocket.CONNECTING = 0; window.WebSocket.CLOSED = 3;
      openTerm({ id: "a1", title: "a1", status: "running", wire_name: "a1", supervised: true });
    });
    await p.waitForFunction(() => window.__socks.length > 0 && window.__socks[window.__socks.length - 1].onopen);
    await p.evaluate(async () => {
      // Says when a1's delayed closeTerm (900 ms) has run.
      const real = window.setTimeout;
      window.setTimeout = (fn, ms, ...rest) => real(ms === 900 ? () => { fn(); window.__lateClose = true; } : fn, ms, ...rest);
      const a = window.__socks[window.__socks.length - 1];
      a.readyState = 1;
      a.onopen && a.onopen({});
      a.readyState = 3;
      await a.onclose({ code: 1000, reason: "runner exited" });
      window.setTimeout = real;
      openTerm({ id: "b2", title: "b2", status: "running", wire_name: "b2", supervised: true });
      const b = window.__socks[window.__socks.length - 1];
      b.readyState = 1;
      b.onopen && b.onopen({});
    });
    await p.waitForFunction(() => window.__lateClose, null, { timeout: slow(5000) })
      .catch(() => fail(tag + "a1's late closeTerm timer never ran, so nothing is tested"));
    if (!await p.evaluate(() => !!termTask && termTask.id === "b2")) fail(tag + "a1's late closeTerm tore down b2");
  } finally {
    await ctx.close();
  }
}

const units = [
  { name: "reconnectPill", run: ({ browser, base }) => reconnectPillSection(browser, base) },
  { name: "restartGate", run: ({ browser, base }) => restartGateSection(browser, base) },
  { name: "restartStays", run: ({ browser, base }) => restartStaysSection(browser, base) },
  { name: "atriumDown", run: ({ browser, base }) => atriumDownSection(browser, base) },
  { name: "roomsDash", run: ({ browser, base }) => roomsDashSection(browser, base) },
  { name: "transportChips", run: ({ browser, base }) => transportChipsSection(browser, base) },
  { name: "pathBadges", run: ({ browser, base }) => pathBadgesSection(browser, base) },
  { name: "transportToggle", run: ({ browser, base }) => transportToggleSection(browser, base) },
  { name: "hubTransports", run: ({ browser, base }) => hubTransportsSection(browser, base) },
  { name: "zitiLogo", run: ({ browser, base }) => zitiLogoSection(browser, base) },
  { name: "zrokLogo", run: ({ browser, base }) => zrokLogoSection(browser, base) },
  { name: "pollsGone", run: ({ browser, base }) => pollsGoneSection(browser, base) },
  { name: "findingsProbe", run: ({ browser, base }) => findingsProbeSection(browser, base) },
  { name: "roomsMachine", run: ({ browser, base }) => roomsMachineSection(browser, base) },
  { name: "roomsLogin", run: ({ browser, base }) => roomsLoginSection(browser, base) },
  { name: "loginNeeded", run: ({ browser, base }) => loginNeededSection(browser, base) },
  { name: "restartMenu", run: ({ browser, base }) => restartMenuSection(browser, base) },
  { name: "roomsSetup", run: ({ browser, base }) => roomsSetupSection(browser, base) },
  { name: "roomsRelease", run: ({ browser, base }) => roomsReleaseSection(browser, base) },
  { name: "hubGate", run: ({ browser, base }) => hubGateSection(browser, base) },
  { name: "apiSlots", run: ({ browser, base }) => apiSlotsSection(browser, base) },
  { name: "apiSlotsReads", run: ({ browser, base }) => apiSlotsReadsSection(browser, base) },
  { name: "apiSlotsOrder", run: ({ browser, base }) => apiSlotsOrderSection(browser, base) },
  { name: "walkOfferBurst", run: ({ browser, base }) => walkOfferBurstSection(browser, base) },
  { name: "apiSlotsPaste", run: ({ browser, base }) => apiSlotsPasteSection(browser, base) },
  { name: "walkYield", run: ({ browser, base }) => walkYieldSection(browser, base) },
  { name: "recogniserRepo", run: ({ browser, base }) => recogniserRepoSection(browser, base) },
  { name: "roomsMenuScroll", run: ({ browser, base }) => roomsMenuScrollSection(browser, base) },
  { name: "roomsThemes", run: ({ browser, base }) => roomsThemesSection(browser, base) },
  { name: "roomsBoardRepro", run: ({ browser, base }) => roomsBoardReproSection(browser, base) },
];
const sections = { reconnectPill: reconnectPillSection, restartGate: restartGateSection, restartStays: restartStaysSection, atriumDown: atriumDownSection, roomsDash: roomsDashSection, transportChips: transportChipsSection, pathBadges: pathBadgesSection, transportToggle: transportToggleSection, hubTransports: hubTransportsSection, zitiLogo: zitiLogoSection, zrokLogo: zrokLogoSection, pollsGone: pollsGoneSection, findingsProbe: findingsProbeSection, roomsMachine: roomsMachineSection, roomsLogin: roomsLoginSection, loginNeeded: loginNeededSection, restartMenu: restartMenuSection, roomsSetup: roomsSetupSection, roomsRelease: roomsReleaseSection, hubGate: hubGateSection, apiSlots: apiSlotsSection, apiSlotsReads: apiSlotsReadsSection, apiSlotsOrder: apiSlotsOrderSection, walkOfferBurst: walkOfferBurstSection, apiSlotsPaste: apiSlotsPasteSection, walkYield: walkYieldSection, recogniserRepo: recogniserRepoSection, roomsMenuScroll: roomsMenuScrollSection, roomsThemes: roomsThemesSection, roomsBoardRepro: roomsBoardReproSection };

module.exports = { units, sections };
if (require.main === module) require("../lib/alone.js")(units);
