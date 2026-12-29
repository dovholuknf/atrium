function holdScrollAt(fromBottom) {
  holdFrom = fromBottom;
  holdUntil = Date.now() + holdScrollFor;
  if (holdTimer) return;
  const tick = () => {
    if (!term || Date.now() > holdUntil) {
      clearInterval(holdTimer);
      holdTimer = 0;
      return;
    }
    const b = term.buffer.active;
    const want = Math.max(0, b.baseY - holdFrom);
    // Only when something else moved us. Writing the position we are already
    // at every frame would fight a scroll the operator is in the middle of.
    if (b.viewportY !== want) term.scrollToLine(want);
  };
  holdTimer = setInterval(tick, 30);
  tick();
}

// A deliberate scroll ends the hold.
function releaseScrollHold() { holdUntil = 0; }

function sendSignal(s) { send({ t: "signal", s }); }

// Asks the attached runner to quit, with the keystrokes set on its harness, because runners do not agree on them.
async function exitTermNow(t) {
  if (!await confirmUser(`ask ${t.display_title} to exit?`,
    "Sends whatever this runner is configured to quit on, then waits. " +
    "If it ignores that, its terminal is closed and the process is stopped." +
    "<br><br>Its card and history stay, in <b>finished</b>.",
    "ask it to exit", "exit-terminal")) return;
  try { await api(`/v1/tasks/${t.id}/exit`, { method: "POST" }); }
  catch (e) { toast("could not exit", e.message); return; }
  toast("asked to exit", t.display_title);
}

// Restarts this session in place, by the daemon. See RestartRunner in internal/daemon/restart_session.go. The
// expectation is armed before the POST, because the socket closes partway through and would read as a plain exit. See
// `sessionRestartComing`. The POST answers after the relaunch, so a refusal is cleared here. `full` takes a lean card's
// lean tags off first. See isLeanCard in js/card-menu.js.
function restartTerm(full) {
  if (!termTask) return;
  return oneAtATime("launch:" + bareId(termTask.id), () => restartTermNow(termTask, full));
}

// The same restart from a card: its menu and its details. The card is read as the board last drew it, and a
// card atrium does not supervise has nothing to restart, so it says why rather than asking.
function restartCard(id, full) {
  const t = typeof peekCard === "function" ? peekCard(id) : null;
  if (!t) return;
  // A parked card has no process to stop, so restarting it is waking it on its conversation.
  if (!t.supervised && t.parked_at && t.resume_id) return resumeParked(t.id);
  if (!t.supervised) {
    toast("cannot restart", "atrium does not own this session's terminal, so it cannot type its exit keys");
    return;
  }
  return oneAtATime("launch:" + bareId(t.id), () => restartTermNow(t, full));
}

// Mid-turn is anything but idle, the test the header's working count uses.
const cardIsWorking = (t) => !!(t && t.activity && t.activity.what && t.activity.what !== "idle");

async function restartTermNow(t, full) {
  // An idle card restarts at once. One mid-turn would lose the turn, so it asks first.
  if (cardIsWorking(t) && !await confirmUser(`${t.display_title} is working right now. restart anyway?`,
    "Types its exit keys, waits for it to leave, then resumes the same " +
    "conversation on the same card with the same model, effort and settings. " +
    "The turn in flight is interrupted. If it will not leave it is left running and you are told. " +
    "The terminal drops for a few seconds while it comes back.",
    "restart it")) return;
  if (full) {
    try {
      await api(`/v1/tasks/${t.id}`, {
        method: "PATCH", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ tags: unleanTags(await api(`/v1/tasks/${t.id}`).catch(() => t)) })
      });
    } catch (e) { toast("could not take lean off", e.message); return; }
  }
  armSessionRestart(t.id);
  try { await api(`/v1/tasks/${t.id}/restart`, { method: "POST" }); }
  catch (e) { clearSessionRestart(t.id); toast("could not restart", e.message); return; }
  toast("restarting", t.display_title);
  if (typeof refresh === "function") refresh();
}

// Nothing attached: the header's card controls (copy name, agent / shell, review, files, full screen and the rest) have no
// card to act on, so css/terminal.css hides them under `.nothing`. `paintTermTitle` clears it when a card attaches.
function termNothing(on) {
  const pane = document.getElementById("term-pane");
  if (pane) pane.classList.toggle("nothing", !!on);
}

// The runner is gone. Keeps the scrollback, drops every claim that it is live.
function markTermDead() {
  const pane = document.getElementById("term-pane");
  if (pane) pane.classList.add("dead");
  const title = document.getElementById("t-title");
  if (title && termTask) title.textContent = termTask.display_title + " (exited)";
  if (title) title.classList.remove("as-alias");
  // The pid is gone and the runner chip reads as running, so neither belongs.
  const chips = document.getElementById("t-chips");
  if (chips) chips.innerHTML = `<span class="chip warn">exited</span>` + (termTask
    ? `<span class="chip path t-deadid" data-path="${esc(bareId(termTask.id))}"
       ><button class="copybit" data-tip="copy the card's id"
         onclick="event.stopPropagation();copyPath(this.parentNode)"
         >${copyIcon()}</button>${esc(bareId(termTask.id))}</span>` : "");
  document.getElementById("term-perm").hidden = true;

  // A dead terminal can only be cleared away. Not cleared by itself, because the scrollback holds the exit and the
  // resume id.
  const bar = document.querySelector(".term-bar");
  if (bar) {
    bar.querySelectorAll("button").forEach(b => {
      const keep = b.id === "t-copymode" || !!b.closest(".t-deadid");
      b.hidden = !keep;
    });
    if (!bar.querySelector(".t-close")) {
      const close = document.createElement("button");
      close.className = "go t-close";
      close.textContent = "close";
      close.dataset.tip = termOnly()
        ? "close this window. its card and history stay on the board"
        : "clear this away. its card and history stay on the board";
      // Through the same two routes as the countdown, because a click does not let a script close a window it did not
      // open.
      close.onclick = () => termOnly() ? closeThisWindow(close) : forgetTerm();
      bar.appendChild(close);
    }
  }
  // A popped-out window closes itself after its runner exits. Not at once, because the scrollback holds the exit and
  // the resume id. The countdown is a button, because the browser may refuse to close a tab the operator opened.
  if (termOnly()) offerSoloClose();
  // Its card is dead now, so the board and the session list have to agree.
  refresh();
}

// The seconds before a popped-out window closes itself after its runner exits.
const soloCloseAfter = 2;
function offerSoloClose() {
  const bar = document.querySelector(".term-bar");
  if (!bar || bar.querySelector(".t-autoclose")) return;
  let left = soloCloseAfter;
  const btn = document.createElement("button");
  btn.className = "no t-autoclose";
  btn.dataset.tip = "stop this window closing itself";
  bar.appendChild(btn);
  const paint = () => { btn.textContent = `closing in ${left}s. stay open`; };
  paint();
  const tick = setInterval(() => {
    left--;
    if (left > 0) { paint(); return; }
    clearInterval(tick);
    closeThisWindow(btn);
  }, 1000);
  btn.onclick = () => {
    clearInterval(tick);
    btn.remove();
  };
}

// Closes a popped-out window. `window.close()` is refused unless a script opened the window, and the board's own handle
// needs a board open, so both are tried, the board first. If both miss, a button says so.
function closeThisWindow(btn) {
  if (soloBus && soloID) soloBus.postMessage({ type: "solo-close", task: soloID });
  try { window.close(); } catch (e) {}
  // Still here a moment later means neither route landed. There is no event
  // for "close was refused", so this is measured rather than caught.
  setTimeout(() => {
    if (!btn || !btn.isConnected) return;
    btn.textContent = "close this window";
    btn.dataset.tip = "this browser will not let the page close itself, and no board " +
      "window is open to close it. the runner has already exited.";
    btn.onclick = () => window.close();
  }, 700);
}

function closeTerm(switching) {
  themeTrace("detach", termTask);
  clearTermPane(switching);
  if (!switching) refresh();
}

// Tears the pane down without refreshing, so it can be called from inside one.
function clearTermPane(switching) {
  const was = termTask ? termTask.id : "";
  const wasPid = termTask ? termTask.pid : 0;
  hideCleanCopy();
  clearAttachInFlight(was);
  if (termSock) { termSock.close(); termSock = null; }
  // Before the terminal goes, so the disposable never holds a disposed one.
  if (termData) { try { termData.dispose(); } catch (e) {} termData = null; }
  if (term) { term.dispose(); term = null; }
  termFit = null;
  termTask = null;
  deadPaneHide();
  if (typeof paintAlsoOpen === "function") paintAlsoOpen();
  sayWhetherFocused();
  if (typeof dbgFollow === "function") dbgFollow();
  if (typeof tcomposeSync === "function") tcomposeSync();
  if (typeof composeHide === "function") composeHide();
  if (typeof phoneManualReset === "function") phoneManualReset();
  if (typeof walkReset === "function") walkReset();
  dropThemePreview();
  placeTabBridge();
  // Not forgotten here: most teardowns are outages, and only `closeTerm` is a decision.
  if (switching) return;
  if (was) fileViews.delete(bareId(was));
  closeEditor();
  const pane = document.getElementById("term-pane");
  if (pane) pane.classList.remove("dead");
  const bar = document.querySelector(".term-bar");
  if (bar) {
    bar.querySelectorAll("button").forEach(b => { b.hidden = false; });
    const stale = bar.querySelector(".t-close");
    if (stale) stale.remove();
  }
  paintPaneBg(null);
  document.getElementById("t-title").textContent = "nothing attached";
  termNothing(true);
  document.getElementById("t-title").classList.remove("as-alias", "can-alias");
  document.getElementById("t-chips").innerHTML = "";  clearTermScreen(document.getElementById("t-screen"));
  document.getElementById("term-perm").hidden = true;

  if (was) {
    const kept = localStorage.getItem("atrium.term");
    rlog("pane torn down. was", was, "remembered", kept || "(nothing)");
    if (kept !== was) return;
    // An exit is not an outage, unless its runner is started again on the same card.
    if (endedOnPurpose(was)) { attachLastUnlessRelaunched(was, wasPid); return; }
    // Scheduled with backoff, never inline: an inline attach repaints back into this teardown.
    scheduleReattach(was);
  }
}

// Closing it yourself, which is the one teardown that means "stop showing me
// this". Everything else is something that happened TO the session.
function forgetTerm() {
  try { localStorage.removeItem("atrium.term"); } catch (e) {}
  closeTerm();
}

// A permission request while attached: the runner is blocked and its terminal
// shows nothing, so the question has to appear where you are already looking.
async function renderTermPerm() {
  renderHeldStrip();
  const host = document.getElementById("term-perm");
  host.classList.remove("tiles");
  // The terminal's palette, held to 4.5:1 on its background, or the skin's own on a terminal nobody coloured.
  const wear = termTask && wearFor(termTask);
  host.style.cssText = wear ? wear.style : "";
  host.classList.toggle("worn", !!wear);
  if (!termTask) { renderHeldTiles(host); return; }
  // The queue the refresh pass holds (js/cards.js), read again on every `permission` event.
  const mine = permsLocal.filter(p => p.task_id === termTask.id);
  if (!mine.length) { host.hidden = true; host.innerHTML = ""; return; }
  const p = mine[0];
  host.hidden = false;
  host.innerHTML = `
    <div class="who">
      <b>this session is blocked, waiting on you</b>
      <code>${esc(p.tool)}: ${esc(p.command)}</code>
    </div>
    <div class="actions">
      <button class="go" onclick="decideFromTerm('${p.id}','approve', this)">approve once</button>
      <button class="no" onclick="decideFromTerm('${p.id}','block', this)">block once</button>
      <button class="to-perms" onclick="switchView('perms')"
        data-tip="to set a standing rule for this">open in perms</button>
    </div>`;
}

// Nothing attached: a request from a session atrium holds no terminal for is drawn in the terminal's place, or nobody
// sees it.
function renderHeldTiles(host) {
  const cards = termOnly() ? [] : cardList();
  const held = permsLocal.map(p => ({ p, t: cards.find(c => c.id === p.task_id) })).filter(h => h.t && termJoined(h.t));
  const title = document.getElementById("t-title");
  if (!held.length) { host.hidden = true; host.innerHTML = ""; if (title) title.textContent = "nothing attached"; termNothing(true); return; }
  termNothing(false);
  if (title) title.textContent = held[0].t.display_title || held[0].t.id;
  host.classList.add("tiles");
  host.hidden = false;
  host.innerHTML = held.map(({ p, t }) => `<div class="held-tile">
    <div class="who">
      <b>${esc(t.display_title || t.id)} wants to run a command</b>
      <code>${esc(p.tool)}: ${esc(p.command)}</code>
      <span class="held-why">This session was resumed outside atrium, so atrium has no terminal for it and its requests
        wait here.</span>
      <span class="held-why">Adopt it into atrium to end it there and resume it here, in a terminal atrium holds.</span>
    </div>
    <div class="actions">
      <button class="go" onclick="decideFromTerm('${p.id}','approve', this)">allow</button>
      <button class="no" onclick="decideFromTerm('${p.id}','block', this)">deny</button>
      <button class="to-perms" onclick="switchView('perms')"
        data-tip="to set a standing rule for this">open permissions</button>
      <button class="move-in" data-card="${esc(t.id)}" onclick="moveIntoAtrium(this)"
        data-tip="ends the session where it runs now, denies this request and resumes it under atrium"
        >adopt into atrium</button>
    </div></div>`).join("");
}

// Every card held on a permission, over the Terminals tab, on any room. A request already drawn in the pane is left
// out. The panel is in flow, so it never covers the terminal bar, and a new request opens it again.
const HELD_SHUT_KEY = "atrium.heldShut";
const heldSeen = new Set();
const heldOpen = new Set();
function heldShut() { try { return localStorage.getItem(HELD_SHUT_KEY) === "1"; } catch (e) { return false; } }
function setHeldShut(on) {
  try { if (on) localStorage.setItem(HELD_SHUT_KEY, "1"); else localStorage.removeItem(HELD_SHUT_KEY); } catch (e) {}
  renderHeldStrip();
}

function heldInPane(p, t) {
  if (termTask) return p.task_id === termTask.id;
  return !!t && termJoined(t);
}

function heldList() {
  const cards = cardList();
  return permsLocal.map(p => ({ p, t: cards.find(c => c.id === p.task_id) }))
    .filter(h => !heldInPane(h.p, h.t))
    .concat(remoteLocal.map(p => ({ p, t: null })))
    .sort((a, b) => (Date.parse(a.p.requested_at) || 0) - (Date.parse(b.p.requested_at) || 0));
}

function heldRow({ p, t }) {
  const name = (t && (t.display_title || t.title)) || p.agent || p.task_id || "an agent";
  const joined = !!t && termJoined(t);
  const chips = (p.room ? `<span class="chip warn">on ${esc(p.room)}</span>` : "") +
    (t && !t.supervised ? `<span class="chip" data-tip="started or resumed outside atrium, so there is no terminal here to attach"
      >no terminal here</span>` : "");
  return `<div class="held-row${heldOpen.has(p.id) ? " open" : ""}" data-id="${esc(p.id)}">
    ${t ? `<button type="button" class="held-name" data-go="${esc(t.id)}" data-tip="${
      t.supervised ? "attach its terminal" : "what you can do with it"}">${esc(name)}</button>`
      : `<span class="held-name">${esc(name)}</span>`}
    <span class="held-chips">${chips}</span>
    <span class="held-req" data-x="1"><b>${esc(p.tool || "")}</b> <code>${esc(p.command || "")}</code></span>
    <span class="held-wait">${esc(waitedFor(p.requested_at))}</span>
    <span class="actions">
      <button type="button" class="go" data-do="approve">approve once</button>
      <button type="button" class="no" data-do="block">block once</button>
      <button type="button" class="to-perms" data-do="perms" data-tip="to set a standing rule for this">open in perms</button>${
      joined ? `<button type="button" class="move-in" data-card="${esc(t.id)}"
        data-tip="ends the session where it runs now, denies this request and resumes it under atrium">adopt into atrium</button>` : ""}
    </span>
  </div>`;
}

function renderHeldStrip() {
  const host = document.getElementById("held-strip");
  if (!host) return;
  const held = termOnly() ? [] : heldList();
  if (!held.length) { host.hidden = true; host.innerHTML = ""; return; }
  const fresh = held.filter(h => !heldSeen.has(h.p.id));
  fresh.forEach(h => heldSeen.add(h.p.id));
  if (fresh.length && heldShut()) { try { localStorage.removeItem(HELD_SHUT_KEY); } catch (e) {} }
  const shut = heldShut();
  host.hidden = false;
  host.classList.toggle("shut", shut);
  host.innerHTML = `<div class="held-head"><button type="button" class="held-fold" aria-expanded="${!shut}"
      aria-label="${shut ? "show" : "hide"} the requests">${shut ? "&#9656;" : "&#9662;"}</button>
    <span class="held-label">waiting on a permission</span><span class="chip warn">${held.length}</span><span class="help"
      tabindex="0" data-tip="every card held on a permission request, on any room, including ones started or resumed outside atrium. one already shown in the terminal pane is not repeated here">?</span>
    </div>${shut ? "" : `<div class="held-rows">${held.map(heldRow).join("")}</div>`}`;
}

async function heldStripClick(e) {
  const host = e.currentTarget;
  if (e.target.closest(".held-fold")) { setHeldShut(!heldShut()); return; }
  const row = e.target.closest(".held-row");
  if (!row || !host.contains(row)) return;
  const id = row.dataset.id;
  if (e.target.closest("[data-x]")) {
    if (heldOpen.has(id)) heldOpen.delete(id); else heldOpen.add(id);
    row.classList.toggle("open", heldOpen.has(id));
    return;
  }
  const go = e.target.closest("[data-go]");
  if (go) {
    const t = cardList().find(c => c.id === go.dataset.go);
    if (t && termJoined(t)) joinedClick(t.id); else attachTask(go.dataset.go);
    return;
  }
  const move = e.target.closest(".move-in");
  if (move) { moveIntoAtrium(move); return; }
  const b = e.target.closest("[data-do]");
  if (!b) return;
  if (b.dataset.do === "perms") { switchView("perms"); return; }
  await oneAtATime("decide:" + id, () => busyWhile(b, () => decide(id, b.dataset.do, false), "sending…"));
  heldOpen.delete(id);
  renderTermPerm();
}
document.getElementById("held-strip")?.addEventListener("click", heldStripClick);

// Ends the joined session's process, so it asks first. The room refuses anything that is not still that runner.
async function moveIntoAtrium(btn) {
  const id = btn.dataset.card;
  const ok = await askUser({ title: "adopt into atrium",
    body: "This ends the session in the terminal it runs in now, denies the waiting request, and resumes the same " +
      "conversation here in a terminal atrium holds. Anything typed in that other terminal is lost.",
    buttons: [{ label: "cancel", value: null }, { label: "adopt it", value: true, style: "go" }] });
  if (!ok) return;
  await busyWhile(btn, async () => {
    try { await api(`/v1/tasks/${id}/move-in`, { method: "POST" }); }
    catch (e) { toast("not adopted", e.message); return; }
    await loadPerms();
    attachTask(id);
  }, "adopting…");
}

// One answer per request, shared with the perms card's key. See js/core.js.
function decideFromTerm(id, decision, btn) {
  return oneAtATime("decide:" + id, () =>
    busyWhile(btn, () => decideFromTermNow(id, decision), "sending…"));
}

async function decideFromTermNow(id, decision) {
  let reason = "";
  if (decision === "block") {
    reason = await askText("why not?", "Handed back to the agent as the reason.", "",
      "use a temp directory instead");
    if (reason === null) return;
  }
  try {
    await api(`/v1/permissions/${id}/decide`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ decision, reason })
    });
  } catch (e) { toast("too late", e.message); }
  permsLocal = permsLocal.filter(p => p.id !== id);
  permsSoon();
  renderTermPerm();
}

// The terminals view refreshes its own two pieces.
async function renderTerms() {
  await renderTermList();
  await renderTermPerm();
  if (typeof renderDiskWatch === "function") await renderDiskWatch();
  if (typeof renderHostWatch === "function") await renderHostWatch();
}

