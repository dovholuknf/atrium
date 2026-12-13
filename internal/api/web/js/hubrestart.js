// ── the hub restart gate, the board's half ───────────────
//
// A hub-only deploy asks the hub before it restarts it, and the hub answers once
// nobody is using a board. See docs/fabric/hub-restart-gate.md. This file does the
// three things only a board can:
//
//   - says when somebody is using it, so the hub knows what idle means
//   - shows the countdown, and turns a click on it into a pause
//   - blocks the board while the hub is away, and lets go when it is back
//
// EVERY WINDOW DOES ALL THREE, the popped-out ones included. Each holds its own
// event stream and the hub says the same thing down all of them, so a click in
// any window pauses every window.
//
// Only on a hub. A plain daemon has no gate, and reporting input to it would be
// a 404 on every keystroke.

// How often input is reported while somebody keeps going. Well under the hub's
// idle window, so a steady typist never looks idle between reports.
const HUB_INPUT_EVERY = 3000;
// How long the restarting cover waits for the stream to drop before deciding the
// gate was abandoned: the hub said `restarting` and then kept answering, so no
// restart is behind it.
const HUB_RESTART_GIVEUP = 180000;

let hubInputAt = 0;
let hubCountdown = null;
let hubCountdownTick = 0;
let hubPausedToast = null;
let hubRestarting = 0;
// Which hub process this page last heard from, as `GET /_hub/restart` names it,
// and which one said `restarting`. The cover waits for a different name.
let hubBoot = "";
let hubRestartFrom = "";
// Whether the stream has dropped since `restarting`. What stands in for the
// name when the hub that said it was too old to give one.
let hubDropped = false;
// The first refresh pass that has to finish before the cover comes down. Zero
// until the new hub has answered.
let hubSettleFrom = 0;
// When the hub last answered while the cover was up. "Something is wrong" is
// the hub saying nothing for a while, not the cover merely being old.
let hubHeardAt = 0;

// The gate's own toasts and cover are not input. A click on the countdown is a
// pause, and reporting it as input as well would take the countdown down under
// the pointer before the pause arrived.
function hubInputCounts(e) {
  const t = e.target;
  if (!t || !t.closest) return true;
  return !t.closest(".toast.hubgate, #hubrestart");
}

function hubReportInput(e) {
  if (!hubIsHub || !hubInputCounts(e)) return;
  // Once the countdown shows, input is not news: only its pause button stops it.
  if (hubCountdown && hubCountdown.isConnected) return;
  const now = Date.now();
  if (now - hubInputAt < HUB_INPUT_EVERY) return;
  hubInputAt = now;
  plainFetch("/_hub/restart/input", { method: "POST" }).catch(() => {});
}
// CAPTURE, so a terminal that stops a keystroke on its way to the document still
// counts. Pointer movement is left out: reading is not using.
["keydown", "pointerdown", "wheel", "paste"].forEach(k =>
  document.addEventListener(k, hubReportInput, { capture: true, passive: true }));

// A sticky toast: no timer and no dismiss button, because it is taken down by
// the hub saying so, not by the clock. `sticky` keeps it out of the toast cap.
// `held` is the paused one, which wears a pause mark rather than the ring.
function hubToast(title, body, button, onButton, held) {
  const host = document.getElementById("toasts");
  if (!host) return null;
  if (typeof recordToLog === "function") recordToLog(title, body, "", null, null);
  const el = document.createElement("div");
  el.className = "toast hubgate sticky" + (held ? " held" : "");
  el.innerHTML = `<div class="hg-icon"><i></i></div>
    <div class="body"><b></b><div class="what"></div></div>
    <button class="hubgate-act"></button>`;
  el.querySelector("b").textContent = title;
  el.querySelector(".what").textContent = body;
  el.querySelector(".hubgate-act").textContent = button;
  if (held) el.querySelector(".hg-icon > i").textContent = "❚❚";
  // Only the button acts: a click on the text does nothing.
  el.querySelector(".hubgate-act").addEventListener("click", onButton);
  host.appendChild(el);
  if (typeof raiseToasts === "function") raiseToasts();
  return el;
}

function hubDropCountdown() {
  clearInterval(hubCountdownTick);
  hubCountdownTick = 0;
  if (hubCountdown) hubCountdown.remove();
  hubCountdown = null;
}

function hubDropPaused() {
  if (hubPausedToast) hubPausedToast.remove();
  hubPausedToast = null;
}

function hubPause() {
  // Taken down here as well as on the hub's answer, so a slow answer does not
  // leave a countdown ticking under the click that stopped it.
  hubDropCountdown();
  plainFetch("/_hub/restart/pause", { method: "POST" }).catch(() => {});
}

function hubResume() {
  hubDropPaused();
  plainFetch("/_hub/restart/resume", { method: "POST" }).catch(() => {});
}

function hubShowCountdown(seconds) {
  hubDropCountdown();
  const end = Date.now() + seconds * 1000;
  const left = () => Math.max(0, Math.ceil((end - Date.now()) / 1000));
  const say = () => "atrium restarts in " + left() + "s";
  // Only the pause button stops it. Typing, clicking elsewhere and switching
  // terminals leave it running.
  hubCountdown = hubToast(say(),
    "an update is ready. press pause to hold it until you are done.",
    "pause", hubPause);
  if (!hubCountdown) return;
  const title = hubCountdown.querySelector("b");
  const num = hubCountdown.querySelector(".hg-icon > i");
  const bar = document.createElement("div");
  bar.className = "hg-bar";
  bar.style.animationDuration = seconds + "s";
  hubCountdown.appendChild(bar);
  const paint = () => { title.textContent = say(); num.textContent = left(); };
  paint();
  hubCountdownTick = setInterval(paint, 250);
}

function hubShowPaused() {
  if (hubPausedToast && hubPausedToast.isConnected) return;
  hubDropPaused();
  hubPausedToast = hubToast("restart on hold",
    "atrium keeps running as it is until you press resume.", "resume",
    hubResume, true);
}

// BOTH TOASTS STAY UNTIL THE HUB SAYS WHAT COMES NEXT. The countdown is the
// only place to pause, and the paused toast is the only way back out. The cap
// skips them, and anything else that takes one off the stack sees it put back.
// Dropping one clears its variable first, so a drop is never undone here.
// The body rather than the host, because `raiseToasts` moves the host into
// whichever dialog is on top.
if (window.MutationObserver) {
  new MutationObserver(() => {
    const host = document.getElementById("toasts");
    if (!host) return;
    [hubCountdown, hubPausedToast].forEach(el => {
      if (el && !el.isConnected) host.insertBefore(el, host.firstChild);
    });
  }).observe(document.body, { subtree: true, childList: true });
}

// The cover. A modal, so everything under it is inert: nothing typed into a
// terminal while the hub is away can land half way.
// A restart takes a few seconds. Past `WRONG` the line under the headline stops
// promising that and says something is wrong, and the animations stop. Past
// `RELOAD` the cover offers a reload.
const HUB_RESTART_WRONG = 10000;
const HUB_RESTART_RELOAD = 30000;
let hubRestartClock = 0;

// THE COVER OUTLIVES A RELOAD. A new board build reloads the page the moment the
// new hub is seen (see `checkBuild`), and a reload blanks it. Holding the reload
// back would not help: the page goes bare whenever it reloads. So the cover is
// written down here while it is up, and a page that loads with it written down
// puts it straight back, before the board under it has drawn anything.
const HUB_RESTART_KEY = "atrium.hubrestart";
// Past this a written-down cover is left alone: a tab restored long after has
// nothing to wait for.
const HUB_RESTART_STALE = 600000;

// `at` and `from` are only passed by a page that reloaded under the cover, so
// its clock carries on and it waits for the same hub to go.
function hubShowRestarting(at, from) {
  const dlg = document.getElementById("hubrestart");
  if (!dlg) return;
  hubAbandonedClear();
  hubRestarting = at || Date.now();
  hubRestartFrom = at ? (from || "") : hubBoot;
  hubDropped = !!at;
  hubSettleFrom = 0;
  hubHeardAt = Date.now();
  try {
    sessionStorage.setItem(HUB_RESTART_KEY, JSON.stringify({ at: hubRestarting, from: hubRestartFrom }));
  } catch (e) {}
  const line = document.getElementById("hubrestart-t");
  const clock = document.getElementById("hubrestart-el");
  const reload = document.getElementById("hubrestart-reload");
  const paint = () => {
    const ms = Date.now() - hubRestarting;
    const stalled = Date.now() - hubHeardAt >= HUB_RESTART_WRONG;
    line.textContent = !stalled
      ? "back in a few seconds. your agents keep running, and this page picks up where you left off."
      : "something is wrong. atrium has not come back. your agents keep running, and this page keeps trying.";
    // The look stays and the motion stops: a blur under two infinite animations
    // repaints every frame, and a cover this late may be up a long time.
    dlg.classList.toggle("stalled", stalled);
    if (reload) reload.hidden = ms < HUB_RESTART_RELOAD;
    if (clock) clock.textContent = Math.floor(ms / 1000) + "s";
  };
  paint();
  clearInterval(hubRestartClock);
  hubRestartClock = setInterval(paint, 1000);
  clearInterval(hubCoverPoll);
  hubCoverPoll = setInterval(hubCheckBack, HUB_COVER_POLL);
  if (!dlg.open) dlg.showModal();
}

function hubClearRestarting() {
  hubRestarting = 0;
  hubSettleFrom = 0;
  clearInterval(hubRestartClock);
  hubRestartClock = 0;
  clearInterval(hubCoverPoll);
  hubCoverPoll = 0;
  try { sessionStorage.removeItem(HUB_RESTART_KEY); } catch (e) {}
  const dlg = document.getElementById("hubrestart");
  if (dlg) dlg.classList.remove("stalled");
  const reload = document.getElementById("hubrestart-reload");
  if (reload) reload.hidden = true;
  if (dlg && dlg.open) dlg.close();
}

// IS THIS THE NEW HUB. Asked on every stream open while the cover is up, and
// again each second until the answer comes. A stream reopening is not
// the answer on its own: the old hub's stream can blip and come back before the
// old hub goes, and that reopen took the cover down with the hub still to go.
// Only a hub that names itself differently from the one that said
// `restarting` is the new one. A plain daemon has no gate and nothing to wait
// for.
//
// THE ONE POLL THE BOARD ALLOWS ITSELF. The stream is a hint, not the only chance:
// a check can meet the old hub, or be swallowed by one already in flight, and a
// cover that waits for the next reopen stays up until `HUB_RESTART_STALE`. So
// while the cover is up, `hubCoverPoll` asks once a second whatever the stream
// or `#conn` do, and `hubClearRestarting` stops it. It exists only while the
// cover does.
const HUB_COVER_POLL = 1000;
// A check that has not answered by now is given up on, so one hung request
// cannot hold `hubChecking` and with it the whole poll.
const HUB_CHECK_TIMEOUT = 3000;
let hubCoverPoll = 0;
let hubChecking = false;
function hubCheckBack() {
  if (!hubRestarting || hubSettleFrom || hubChecking) return;
  hubChecking = true;
  // Built inside the chain so a throw here still reaches the `catch` and clears
  // `hubChecking`. Without `AbortSignal.timeout` the check runs with no abort.
  Promise.resolve().then(() => plainFetch("/_hub/restart",
    typeof AbortSignal.timeout === "function" ? { signal: AbortSignal.timeout(HUB_CHECK_TIMEOUT) } : {})).then(r => {
    if (r.status === 404) return { plain: true };
    return r.ok ? r.json() : null;
  }).catch(() => null).then(st => {
    hubChecking = false;
    if (!hubRestarting || hubSettleFrom || !st) return;
    if (st.boot) hubBoot = st.boot;
    hubHeardAt = Date.now();
    // LIVE DATA FROM A HUB IS THE END OF THE WAIT, whichever process it is: the
    // stream dropped and a hub answers, or the answer names a different one.
    const back = st.plain || hubDropped || (!!st.boot && !!hubRestartFrom && st.boot !== hubRestartFrom);
    if (back) { hubSettle(); return; }
    // Answering, never dropped, and the window is up: nothing is restarting.
    if (Date.now() - hubRestarting >= HUB_RESTART_GIVEUP) hubAbandoned();
  });
}

// The hub said `restarting` and never went: the gate's script was killed, or the
// restart never came. The cover comes down rather than counting up.
let hubAbandonedEl = null;
function hubAbandoned() {
  hubClearRestarting();
  if (typeof toast === "function") {
    hubAbandonedEl = toast("atrium did not restart",
      "the update was called for, but atrium never went down. nothing changed.");
  }
}
// A restart that does happen takes the false "did not restart" notice with it.
function hubAbandonedClear() {
  if (hubAbandonedEl) hubAbandonedEl.remove();
  hubAbandonedEl = null;
}

// THE NEW HUB IS UP. The cover stays until the board under it has caught up:
// the build is read first, so a new one reloads the page under the cover rather
// than after it, and then one whole refresh pass that began after this point
// has to finish. `onRefreshSettled` takes it from there.
function hubSettle() {
  hubSettleFrom = -1;
  plainFetch("/v1/health").then(r => r.ok ? r.json() : Promise.reject(r.status)).then(h => {
    if (!hubRestarting) return;
    if (typeof checkBuild === "function") checkBuild(h.build);
    if (typeof boardReloading !== "undefined" && boardReloading) return;
    hubSettleFrom = (typeof refreshSeq === "number" ? refreshSeq : 0) + 1;
    if (typeof refreshSoon === "function") refreshSoon();
    else hubClearRestarting();
  }).catch(() => {
    setTimeout(() => { if (hubRestarting && hubSettleFrom === -1) hubSettle(); }, 1000);
  });
}

// A refresh pass finished. See `runRefresh`.
function onRefreshSettled(seq) {
  if (!hubRestarting || hubSettleFrom <= 0 || seq < hubSettleFrom) return;
  if (typeof boardReloading !== "undefined" && boardReloading) return;
  hubClearRestarting();
  hubNotice("back", "✓", "atrium is back", "your agents kept running.", "", 6000);
}

// A note in the gate toasts' family: same card, its own accent. `acts` is markup for the buttons, and `ms` takes it
// down by itself. The board updated notice and the all-clear after a restart are the two.
function hubNotice(cls, icon, title, body, acts, ms) {
  const host = document.getElementById("toasts");
  if (!host) return null;
  if (typeof recordToLog === "function") recordToLog(title, body, "", null, null);
  const el = document.createElement("div");
  el.className = "toast hubgate sticky " + cls;
  el.innerHTML = `<div class="hg-icon"><i></i></div><div class="body"><b></b><div class="what"></div></div>` + acts;
  el.querySelector("i").textContent = icon;
  el.querySelector("b").textContent = title;
  el.querySelector(".what").textContent = body;
  host.appendChild(el);
  if (typeof raiseToasts === "function") raiseToasts();
  if (ms) setTimeout(() => el.remove(), ms);
  return el;
}

function hubBoardUpdated() {
  if (document.querySelector("#toasts .toast.fresh")) return;
  const el = hubNotice("fresh", "↻", "board updated",
    "a new version of this page is ready. reload to use it. your terminals and drafts are kept.",
    `<div class="hg-acts"><button class="hg-go">Reload</button><button class="hg-later">later</button></div>`);
  if (!el) return;
  el.querySelector(".hg-go").addEventListener("click", () => location.reload());
  el.querySelector(".hg-later").addEventListener("click", () => el.remove());
}

(function holdTheCover() {
  const dlg = document.getElementById("hubrestart");
  if (!dlg) return;
  // Escape does not take it down, and neither does anything that closes every
  // open dialog on its way somewhere: the hub is still away.
  dlg.addEventListener("cancel", e => e.preventDefault());
  // A close while it is up is refused outright rather than undone after. The
  // close event comes a task later, and the frame between is a flash of the
  // board with the hub still away.
  const close = dlg.close.bind(dlg);
  dlg.close = v => { if (!hubRestarting) close(v); };
  dlg.addEventListener("close", () => {
    if (hubRestarting) setTimeout(() => { if (hubRestarting && !dlg.open) dlg.showModal(); }, 0);
  });
  try {
    const was = JSON.parse(sessionStorage.getItem(HUB_RESTART_KEY) || "null");
    if (was && was.at && Date.now() - was.at < HUB_RESTART_STALE) hubShowRestarting(was.at, was.from);
    else sessionStorage.removeItem(HUB_RESTART_KEY);
  } catch (e) {}
})();

// Tells the hub this board wears the heads-up, so a deploy warns only while one does.
function hubWatch() {
  if (hubIsHub && flagOn("headsup")) plainFetch("/_hub/restart/watch", { method: "POST" }).catch(() => {});
}
setInterval(hubWatch, 30000);
window.addEventListener("emerging", hubWatch);

// What the hub said, off the event stream.
function onHubRestart(d) {
  if (!flagOn("headsup")) return;
  switch (d && d.state) {
    case "countdown":
      hubDropPaused();
      hubShowCountdown(Number(d.seconds) || 5);
      break;
    case "cancelled":
      hubDropCountdown();
      break;
    case "paused":
      hubDropCountdown();
      hubShowPaused();
      break;
    case "resumed":
      hubDropPaused();
      break;
    case "restarting":
      hubDropCountdown();
      hubDropPaused();
      hubShowRestarting();
      // The attached terminal's socket is about to close, and this is what
      // makes the pane wait for it to come back rather than tear down.
      if (typeof armRestart === "function") armRestart("installing an update");
      break;
  }
}

// The stream opened. With the cover up, this may be the new hub, and
// `hubCheckBack` finds out. Otherwise the pause and a running countdown are
// re-read, since a window that opened after either began never heard the event.
// A countdown already on screen is left counting: the reopen is not news about
// it. The hub's name is kept from here, for the cover to wait on.
function onHubStreamOpen() {
  if (hubRestarting) { hubCheckBack(); return; }
  if (!hubIsHub || !flagOn("headsup")) return;
  hubWatch();
  plainFetch("/_hub/restart").then(r => r.ok ? r.json() : null).then(st => {
    if (!st || hubRestarting) return;
    // A DIFFERENT HUB UNDER A COUNTDOWN is the restart it promised, heard by a
    // window whose stream missed `restarting`. The countdown stayed up while the
    // hub was away, and the cover takes over from it now until the board has
    // settled, rather than leaving it at 0s for good.
    if (hubCountdown && hubBoot && st.boot && st.boot !== hubBoot) {
      hubDropCountdown();
      hubShowRestarting();
      hubCheckBack();
      return;
    }
    if (hubAbandonedEl && st.boot && hubBoot && st.boot !== hubBoot) hubAbandonedClear();
    if (st.boot) hubBoot = st.boot;
    if (st.paused) hubShowPaused();
    else hubDropPaused();
    const left = Number(st.countdown_left) || 0;
    if (!st.paused && left > 0 && !hubCountdown) hubShowCountdown(left);
  }).catch(() => {});
}

// The stream dropped. Under the cover that is the old hub going.
function onHubStreamDrop() {
  if (hubRestarting) hubDropped = true;
}
