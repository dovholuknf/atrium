// One terminal in its own window, to reach by alt-tab. The same page, addressed as `#term=<id>`.

// What a popped-out window is called in alt-tab. It has no board around it, so it needs the whole address.
function windowTitle(task) {
  const label = terminalLabel(task);
  // The name leads, with the address after it unless the address already carries the name.
  const name = String((task && task.display_title) || "").trim();
  const named = name && (!label || !label.toLowerCase().includes(name.toLowerCase()));
  let lead = named ? (label ? name + " · " + label : name) : label;
  // An alias leads alt-tab as it leads the bar. See js/alias.js.
  if (task && task.alias) lead = "@" + task.alias + (lead ? " · " + lead : "");
  return lead ? lead + " - atrium" : "atrium terminal";
}

// `terminalParts` moved to js/cardrules.js, which the phone list reads too.

// `isCardHomePath` moved to js/cardrules.js, which the phone list reads too.

// `terminalLabel` moved to js/cardrules.js, which the phone list reads too.

// popOutTerm opens whatever is attached here in its own window.
function popOutTerm() {
  if (termTask) popOutTask(termTask.id);
}

// A terminal in its own window, from wherever a card is drawn.
const popOuts = new BareIdMap();

// Returns what it did: `raised` for a window already there, `opened` for a new one, `unreachable` for one that cannot
// be reached, `blocked` when the browser refused.
const TERM_PLACE = "atrium.placement";

function placements() {
  try { return JSON.parse(localStorage.getItem(TERM_PLACE) || "{}"); }
  catch (e) { return {}; }
}

// `window` or `here`. Written wherever a terminal is actually opened, so it
// records what happened rather than what was asked for.
function rememberPlace(id, where) {
  if (!id) return;
  const all = placements();
  if (all[id] === where) return;
  all[id] = where;
  localStorage.setItem(TERM_PLACE, JSON.stringify(all));
}

// Where this card was last seen. `here` when nothing was ever recorded, which
// is the destination that needs no permission and cannot be blocked.
function lastPlace(id) {
  return placements()[id] === "window" ? "window" : "here";
}

// Dropped when a card is forgotten, so the file does not grow a row per card
// that ever existed.
function forgetPlace(id) {
  const all = placements();
  if (!(id in all)) return;
  delete all[id];
  localStorage.setItem(TERM_PLACE, JSON.stringify(all));
}

async function popOutTask(id) {
  rememberPlace(id, "window");
  // A window of its own owns the terminal: a copy kept hidden here would be a second viewer taking input.
  keepDropId(id);
  const held = popOuts.get(id);
  if (held && !held.closed) { held.focus(); return "raised"; }

  // Opened before this page was reloaded, so there is no handle. `window.open("", name)` returns an existing window
  // under that name without navigating it.
  if (poppedOut(id)) {
    const found = reopenByName(id);
    if (found) { popOuts.set(id, found); found.focus(); return "raised"; }
    // Nothing under that name: the window has gone, or it was opened from a pasted url and cannot be reached. Ask it,
    // because only a live one answers.
    if (await stillOutThere(id)) {
      if (soloBus) soloBus.postMessage({ type: "solo-yield", task: id, close: true });
      // Asked again, because a broadcast has no delivery report. Going on either way: a window
      // that ignored it is an older build, and it says plainly that it can be closed.
      await stillOutThere(id);
      soloHeld.delete(id);
      handOver(id);
    }
  }

  // The card id, so the new window resolves the session itself rather than
  // being handed a name that may be stale by the time it loads.
  const known = cardList().find(t => sameCard(t.id, id)) || (termTask && sameCard(termTask.id, id) ? termTask : null);
  const url = known ? cardUrlFor(known) : "/#term=" + encodeURIComponent(id);
  const size = popOutSize(id);
  // Named per card, which is the first line of defence against a second one.
  const win = window.open(url, "atrium-term-" + bareId(id),
    `width=${size.w},height=${size.h},menubar=no,toolbar=no,location=no,status=no`);
  if (win) popOuts.set(id, win);
  if (!win) {
    tellUser("the browser blocked it", "allow pop-ups for this board and try again.");
    return "blocked";
  }
  win.focus();
  // Detached only when the board is holding this card, because two views must not both write input to one terminal.
  if (termTask && sameCard(termTask.id, id)) closeTerm();
  return "opened";
}

// reopenByName finds a popped-out window this page did not open. `window.open("", name)` opens a blank window when the
// name is free, so check and close that one.
function reopenByName(id) {
  let w = null;
  try { w = window.open("", "atrium-term-" + bareId(id)); } catch (e) { return null; }
  if (!w) return null;
  try {
    if (w.location.href !== "about:blank") return w;
  } catch (e) {
    // Cross-origin, which cannot be one of ours. Left alone rather than
    // closed: it belongs to something else.
    return null;
  }
  w.close();
  return null;
}

// The board's own handover of a card, written just before it opens the window, so that window does not ask again.
const soloHandoverFor = 15000;
function handOver(id) {
  try { localStorage.setItem("atrium.handover." + bareId(id), String(Date.now())); } catch (e) {}
}
function handedOver(id) {
  const k = "atrium.handover." + bareId(id);
  try {
    const at = Number(localStorage.getItem(k) || 0);
    localStorage.removeItem(k);
    return at > 0 && Date.now() - at < soloHandoverFor;
  } catch (e) { return false; }
}

// How long the board waits for one window to answer for one card. Shorter than `soloRollCall`, because somebody is
// waiting on a click.
const soloAnswerFor = 350;

// Whether a window claiming this card is still there, asked, because `soloHeld` can be up to `soloClaimFor` stale.
function stillOutThere(id) {
  if (!soloBus) return Promise.resolve(false);
  const asked = Date.now();
  try { soloBus.postMessage({ type: "solo-who" }); } catch (e) { return Promise.resolve(false); }
  return new Promise(done => {
    setTimeout(() => done((soloHeld.get(id) || 0) >= asked), soloAnswerFor);
  });
}

// How big a popped-out window opens: this card's saved size, else the default, else a built-in one.
const POPOUT_DEFAULT = { w: 900, h: 620 };
function popOutSize(id) {
  return readSize("atrium.popout." + id) || readSize("atrium.popout") || POPOUT_DEFAULT;
}
function readSize(key) {
  try {
    const v = JSON.parse(localStorage.getItem(key) || "null");
    // Guarded because a stored zero or a NaN from an older shape would open a
    // window with no area, which on Windows is a window you cannot grab.
    if (v && v.w > 200 && v.h > 150) return { w: Math.round(v.w), h: Math.round(v.h) };
  } catch (e) {}
  return null;
}
// Records a size, on this card and optionally as the default. Asked for, because a resize is often temporary.
function rememberPopOutSize(id, w, h, alsoDefault) {
  if (!(w > 200 && h > 150)) return;
  const size = JSON.stringify({ w: Math.round(w), h: Math.round(h) });
  try {
    if (id) localStorage.setItem("atrium.popout." + id, size);
    if (alsoDefault) localStorage.setItem("atrium.popout", size);
  } catch (e) {}
}

// `termOnly`, whether this window is a popped-out terminal, lives in js/cardurl.js, which loads first.

// Strips the page down to one terminal. The rest is hidden and not removed, so the same code paths keep working.
async function takeSoloCard(id) {
  if (!id) return true;
  if (!(await stillOutThere(id))) return true;
  // The board opened this window to take the card from a holder it had already asked to let go, and the user
  // clicked pop out to get here. So the holder is told again and this window attaches without a question.
  if (handedOver(id)) {
    if (soloBus) soloBus.postMessage({ type: "solo-yield", task: id });
    soloHeld.delete(id);
    return true;
  }

  // Said in the title bar too, because this window may already be behind something.
  document.title = "atrium: already open elsewhere";
  const take = await askUser({
    title: "that card is open in another window",
    body: "atrium puts one view on a terminal. two of them and the daemon sizes the " +
      "session to the smaller window, so the bigger one redraws every wrapped line on " +
      "top of itself and eats a character at each wrap.<br><br>" +
      "this page cannot bring the other window forward: a page may only raise a window " +
      "it opened itself. so go to that window, or take the terminal from it here.",
    buttons: [
      { label: "leave it there", value: null },
      { label: "take it anyway", value: true, style: "go" }
    ]
  });
  if (take !== true) {
    termWait("this card is already open in another window. close this one, or reload to ask again.");
    return false;
  }

  if (soloBus) soloBus.postMessage({ type: "solo-yield", task: id });
  // Asked again, because an older build of this page does not know `solo-yield`. Goes ahead either way, because the
  // click said to.
  const letGo = !(await stillOutThere(id));
  // The ledger entry goes whatever the answer was. Left there, `poppedOut` in
  // this document would go on saying this window's own card is somewhere else.
  soloHeld.delete(id);
  if (!letGo) {
    toast("the other window did not let go",
      "it may be an older build of this page. close it if this terminal draws wrong.");
  }
  return true;
}

// Backoff for the popped-out window's first card poll, doubling from soloReconnectMin to soloReconnectMax.
const soloReconnectMin = 500;
const soloReconnectMax = 5000;

// The popped-out window's first card poll. A hub with no room yet is a reconnect, and only a real 404 is a missing
// card.
async function soloFetchCard(id, path) {
  let wait = soloReconnectMin, said = false;
  while (true) {
    try {
      return await api(path || "/v1/tasks/" + encodeURIComponent(id));
    } catch (e) {
      // A real missing card, not a hub that is a moment from answering. Final.
      if (e.status === 404 || e.status === 409) throw e;
      // 503, 5xx or a transport error: say so once, wait and try again, with no bound.
      if (!said) {
        said = true;
        rlog("solo: card poll not answered, reconnecting:", e.message);
        termWait((restartComing() ? "atrium is restarting. reconnecting to "
                                  : "reconnecting to ") + waitName(soloTask) + "…");
      }
      await new Promise(r => setTimeout(r, wait));
      wait = Math.min(wait * 2, soloReconnectMax);
    }
  }
}

async function bootTerminalOnly() {
  document.body.classList.add("solo");
  // A card named by its address is looked up first, and its id is what everything below runs on. See js/cardurl.js.
  let want, found = null;
  if (/^#term=/.test(location.hash)) {
    want = decodeURIComponent(location.hash.slice("#term=".length));
    // Named like the others, so the board can raise it by name once it has a card to find it by.
    window.name = "atrium-term-" + bareId(want);
    // The bar then holds the link worth copying. The id link in it already worked and keeps working.
    api("/v1/tasks/" + encodeURIComponent(want)).then(t => {
      const p = cardUrlPath(t);
      if (p) history.replaceState(null, "", p);
    }).catch(() => {});
  } else {
    found = await cardUrlOpen(cardUrlShape());
    if (!found) return;
    want = found.id;
    // The window may have reloaded onto another card, so its name follows the card the board looks for.
    window.name = "atrium-term-" + bareId(want);
  }

  // One view per terminal. A pasted or reloaded `#term=<id>` url is the one way in that did not check, so it asks here.
  if (!(await takeSoloCard(want))) return;
  soloID = want;

  // The claim is the first thing this window does once it has the card, because after a restart the board reloads too
  // and would take the terminal back.
  if (soloBus) {
    soloClaim(soloID);
    // `pagehide` and not `unload`, which a browser may skip.
    addEventListener("pagehide", () => soloBus.postMessage({ type: "solo-release", task: soloID }));
  }

  let task;
  try {
    task = found ? found.task : await soloFetchCard(soloID);
  } catch (e) {
    // Only a genuine missing card reaches here. A restarting hub answers 503 and is retried.
    document.title = "atrium: no such card";
    termWait("");
    tellText("nothing to attach to", e.message);
    return;
  }
  // Reconnected, or answered first time. Any reconnecting line comes down.
  termWait("");
  soloTask = task;
  // The title bar is the whole reason this window is worth having: it is what
  // alt-tab shows.
  paintSoloTitle();
  openTerm(task);
  cardUrlWayOut();
  if (found) cardUrlNotice(found.notes);

  // Coming back to the window is reading the alert, so the mark clears now.
  addEventListener("focus", () => { soloMark = ""; paintSoloTitle(); });

}

// What the title bar says, and the mark in front of it, which alt-tab and the taskbar show.
let soloMark = "";
function paintSoloTitle() {
  document.title = (soloMark ? soloMark + " " : "") + windowTitle(soloTask);
}

// The claim heartbeat, on its own timer, because the card poll can stall past `soloClaimFor` and the board would then
// open the terminal a second time.
const soloBeatMs = 5000;
function soloClaimBeat() {
  if (soloBus && soloID && !soloYielded) {
    soloClaim(soloID);
  }
}

// One card's worth of the board's polling pass. Not `alerting.check`, which tracks the whole board.
let soloKnown = { perm: null, ready: null };
async function soloRefresh() {
  if (!soloID) return;

  // Only what an event marked, as in the board's pass (see `want`).
  const take = { tasks: want.tasks, perms: want.perms, health: want.health };
  want.tasks = want.perms = want.health = false;
  const [task, perms] = await Promise.all([
    take.tasks
      ? api("/v1/tasks/" + encodeURIComponent(soloID)).catch(() => { want.tasks = true; return null; })
      : Promise.resolve(soloRow),
    take.perms
      ? loadPerms().catch(() => { want.perms = true; return null; })
      : Promise.resolve(permsLoaded ? permsLocal : null)
  ]);
  if (task) soloRow = task;
  const waiting = task ? [task].filter(waitingRow) : null;

  // A branch can change under a running session, and the title is the whole
  // product here, so it is re-read rather than fixed at open.
  if (task) { soloTask = task; }
  if (task && typeof composeFollow === "function") composeFollow(task);
  // And so can its alias, which is this window's bar name. See js/alias.js.
  if (task && typeof followTermAlias === "function") followTermAlias([task]);

  // The watchdog: if this window has no terminal and its card has one, attach. The socket's own retry loop ends when
  // the terminal is disposed.
  if (!term && task && task.supervised && !soloYielded) {
    rlog("solo window has no terminal and the card does. attaching");
    openTerm(task);
  }

  // By bare id: this window's hash keeps the spelling it opened with. Not while board-wide auto is about to answer it.
  // See `permsToAnnounce`.
  const mine = perms ? permsToAnnounce(perms).filter(p => sameCard(p.task_id || p.id, soloID)) : null;
  const ready = waiting
    ? waiting.some(t => sameCard(t.id, soloID) && t.status !== "needs-permission")
    : null;

  if (mine !== null) soloAlert("perm", mine.length > 0, mine[0]);
  if (ready !== null) soloAlert("ready", ready, task);
  paintSoloTitle();
  renderTermPerm();

  // A halted daemon is a fact about this terminal too: the session behind it
  // is parked and nothing said so.
  if (take.health) api("/v1/health").then(h => {
    checkBuild(h.build);
    const el = document.getElementById("halted");
    el.style.display = h.halted ? "flex" : "none";
    if (h.halted) {
      document.getElementById("halt-t").innerHTML =
        `agents are parked and will not reconnect until you restart. <code>${esc(h.cause)}</code>`;
    }
  }).catch(() => { want.health = true; });
}

// Rings once on the way in, and only on the way in.
function soloAlert(kind, now, item) {
  const was = kind === "perm" ? soloKnown.perm : soloKnown.ready;
  if (kind === "perm") soloKnown.perm = now; else soloKnown.ready = now;
  // Falling edge: answered, so the mark goes. A permission outranks a ready
  // card, since one is blocked and the other is only idle.
  if (!now) {
    if (soloMark === (kind === "perm" ? "(!)" : "*")) soloMark = "";
    return;
  }
  // The first poll only learns. The title shows the state, and nothing is played.
  if (was === null) {
    if (kind === "perm") soloMark = "(!)";
    else if (!soloMark) soloMark = "*";
    if (kind === "ready" && item) soloRung.add(item.waiting_since || "");
    return;
  }
  if (was) return;

  soloMark = kind === "perm" ? "(!)" : "*";
  // A ready alert waits for quiet, like the board's. Permissions ring at once.
  if (kind === "ready") { soloHoldReady(item); return; }
  soloSpeak(kind, item);
}

// The waits this window has rung for, by `waiting_since`: the same wait never
// rings twice. Holds one card, so a set of one key per wait is the whole memory.
const soloRung = new Set();
let soloReadyTimer = 0;

// Announce ready only once the card has been quiet and is still ready. Activity is the task events and the pty output
// (`feedReadyQuiet`).
function soloHoldReady(item) {
  const since = (item && item.waiting_since) || "";
  if (soloRung.has(since)) return;
  clearTimeout(soloReadyTimer);
  const heldAt = Date.now();
  const settle = () => {
    if (!soloKnown.ready) return;
    const quiet = Math.min(Date.now() - heldAt, alerting.sinceActive(soloID));
    const left = alerting.quietMs() - quiet;
    if (left > 0) { soloReadyTimer = setTimeout(settle, left); return; }
    soloRung.add(since);
    soloSpeak("ready", soloRow || item);
  };
  soloReadyTimer = setTimeout(settle, alerting.quietMs());
}

function soloSpeak(kind, item) {
  const who = soloTask ? (soloTask.display_title || "this session") : "this session";
  const title = kind === "perm"
    ? `${who} needs permission`
    : `${who} is ${soloTask && justStarted(soloTask) ? "up" : "ready"}`;
  const body = kind === "perm" && item
    ? permLine(item)
    : readyBecause(soloTask || {});

  // A card an agent launched is logged and not said. The mark above stays.
  if (soloTask && quietDoer(kind, soloTask)) {
    recordToLog(title, body, "stack", "", soloID);
    return;
  }
  // A focused window on this card has nothing to say about it. With none focused this window rings, because it owns the
  // card.
  if (kind === "ready" && readySilenced(soloID)) return;
  alerting.play(kind === "perm" ? "permission" : "waiting", soloTask && soloTask.sound, kind === "perm" ? "permission" : "ready");
  // `notify` decides the form, across every window. This window only says what happened.
  alerting.notify(title, body, kind === "perm" ? "perms" : "stack", "",
    item && item.id ? item.id : soloID, "", iconForAlert(soloTask), soloID,
    { pending: true, ready: kind === "ready", alert: kind === "perm" ? "permission" : "ready" });
}

// Back to the view you were on, and to the terminal you were reading, because a new build reloads every board.
async function restoreWhereYouWere(openedOn) {
  let view = "", card = "";
  try {
    view = localStorage.getItem("atrium.view") || "";
    card = localStorage.getItem("atrium.term") || "";
  } catch (e) { return; }
  rlog("boot. remembered view", view || "(none)", "card", card || "(none)");
  // A card that belongs to another machine is dropped and not waited for. `pickRoom` clears this too.
  const scope = typeof roomNow === "function" ? roomNow() : "";
  const carried = card.indexOf("~") > 0 ? card.slice(0, card.indexOf("~")) : "";
  if (scope && carried && carried !== scope) {
    rlog("dropping", card, "which is on", carried, "and you are looking at", scope);
    try { localStorage.removeItem("atrium.term"); } catch (e) {}
    card = "";
  }
  if (routeLanded) {
    if (routeLanded !== "terms") return;
    view = "terms";
  } else {
    if (!VIEWS.includes(view) || view === "board") return;
    // The restore runs half a second after load, so a tab clicked in that gap is where the reader chose to be.
    if (openedOn && document.querySelector(".tab.on").dataset.view !== openedOn) return;
    switchView(view);
  }
  if (view !== "terms" || !card) return;

  // Popped out since, so the board must not take it back.
  if (poppedOut(card)) return;
  waitAndAttach(card);
}

// How long to keep waiting for a remembered session to come back. The daemon answers HTTP before its fixtures have
// started.
const restoreWaitFor = 90 * 1000;

// How long the board waits at load for popped-out windows to say they exist. Generous, because a miss costs a second
// view of a terminal.
const soloRollCall = 900;

// Reconnecting happens while nobody is watching, so it says what it is doing on the console.
function rlog() {
  const t = new Date().toISOString().slice(11, 23);
  console.log("[atrium " + t + "]", ...arguments);
}

// One waiter at a time, because one outage causes several teardowns.
let waitingFor = "";

async function waitAndAttach(card) {
  if (waitingFor === card) { rlog("already waiting for", card); return; }
  // An attach for this card is already in flight. See `attachInFlight`.
  if (attachIsInFlight(card)) { rlog("attach already in flight for", card); return; }
  waitingFor = card;
  rlog("waiting for", card, "to come back");
  try { await waitLoop(card); } finally { if (waitingFor === card) waitingFor = ""; }
}

// Ending a session should leave you somewhere: the terminal before it, if that is still running. Not after a restart,
// which waits for the same card.
async function attachLastInstead(gone) {
  // A window that is one terminal never falls back, and never writes the board's slots.
  if (termOnly()) return;

  // The card that just ended stops being where you were, or the next reload waits for it.
  try {
    if (localStorage.getItem("atrium.term") === gone) {
      localStorage.removeItem("atrium.term");
    }
  } catch (e) { return; }

  // The refusals come before the slot is read, so a fallback this window is
  // not entitled to make leaves the history intact for the window that is.
  if (term || termTask) { rlog("no fallback: something else is attached"); return; }
  if (!isViewing("terms")) { rlog("no fallback: not on the terminals view"); return; }

  let prev = "";
  try { prev = localStorage.getItem("atrium.termPrev") || ""; } catch (e) { return; }
  rlog("ended on purpose. the terminal before it was", prev || "(none)");
  if (!prev || prev === gone) { termWait(""); return; }
  if (poppedOut(prev)) { rlog("no fallback: it is in its own window"); return; }

  // Spent on being used, or the next exit goes to a session two exits ago.
  try { localStorage.removeItem("atrium.termPrev"); } catch (e) {}

  let task = null;
  try { task = await api("/v1/tasks/" + encodeURIComponent(prev)); }
  catch (e) { rlog("no fallback: no answer about it:", e.message); return; }
  if (!task || !task.supervised || task.archived_at) {
    rlog("no fallback: it has no terminal either");
    termWait("");
    return;
  }
  // Asked again after the round trip, because you may have clicked somewhere else.
  if (term || termTask || !isViewing("terms") || poppedOut(prev)) return;
  rlog("attaching the terminal you were on before,", prev);
  termWait("");
  openTerm(task);
}

// A runner that exited and was started again on the same card, which a restart the board did not ask for does.
const relaunchWaitFor = 6000;
// One ask of a card while waiting. A hub whose read of one remote card hangs must not cost a full read timeout a try.
const cardAskFor = 4000;

// The card's row on the board's own list when it has a terminal, not the runner `pid` that just ended. The list is
// read from every room through the hub, and still answers when the read of the one card does not.
function listedLive(card, pid) {
  const rows = typeof lastTasks !== "undefined" ? lastTasks : [];
  return rows.find(t => t.supervised && !t.offline && bareId(t.id) === bareId(card) && !(pid && t.pid === pid)) || null;
}

async function askCard(card) {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), cardAskFor);
  try { return await api("/v1/tasks/" + encodeURIComponent(card), { signal: ctrl.signal }); }
  catch (e) {
    if (ctrl.signal.aborted) throw new Error("/v1/tasks/" + card + " did not answer in " + cardAskFor / 1000 + "s");
    throw e;
  } finally { clearTimeout(timer); }
}

async function attachLastUnlessRelaunched(gone, pid) {
  const until = Date.now() + relaunchWaitFor;
  while (Date.now() < until) {
    if (term || termTask || termOnly() || !isViewing("terms")) return;
    let task = listedLive(gone, pid);
    if (!task) {
      try {
        const t = await askCard(gone);
        if (t && t.supervised && !(pid && t.pid === pid)) task = t;
      } catch (e) {}
    }
    if (term || termTask) return;
    if (task) { rlog("its runner was started again. attaching", gone); termWait(""); openTerm(task); return; }
    await new Promise(r => setTimeout(r, 500));
  }
  attachLastInstead(gone);
}

async function waitLoop(card) {
  const until = Date.now() + restoreWaitFor;
  let said = false, tries = 0;
  // Only a line this loop wrote is its to take down: an attached pane's line is the pane's.
  const quiet = () => { if (said && !term && !termTask) termWait(""); };
  while (Date.now() < until) {
    // Somebody got there first, and a restore that overrode it would be the board arguing with you.
    if (term || termTask) { rlog("stopped: something else attached"); quiet(); return; }
    if (!isViewing("terms")) { rlog("stopped: not on the terminals view"); quiet(); return; }
    if (poppedOut(card)) { rlog("stopped: it is in its own window"); quiet(); return; }

    let task = null, err = "", gone = false;
    try { task = await askCard(card); }
    catch (e) {
      err = e.message;
      // 404 and 409 are final, not a card coming back. 503 is a hub with no room, which this loop sits through.
      gone = e.status === 404 || e.status === 409;
    }
    if (gone) {
      rlog("stopped: the card is gone");
      quiet();
      // Forgotten, or the next reload waits for it all over again.
      try {
        if (localStorage.getItem("atrium.term") === card) localStorage.removeItem("atrium.term");
      } catch (e) {}
      return;
    }
    tries++;
    rlog("try", tries, err ? "no answer: " + err
      : "supervised=" + !!(task && task.supervised) +
        " archived=" + !!(task && task.archived_at));
    // Archived is gone for good, never supervised again.
    if (task && task.archived_at) { rlog("stopped: the card is archived"); quiet(); return; }
    // A close leaves the card unarchived and only tags it. The pane says so, and the next reload does not return to it.
    if (task && termClosedGone(task)) {
      rlog("stopped: the card is closed");
      quiet();
      openTerm(task);
      try { localStorage.removeItem("atrium.term"); } catch (e) {}
      return;
    }
    if (task && task.supervised) { rlog("it is back. attaching"); termWait(""); openTerm(task); return; }
    const listed = err ? listedLive(card) : null;
    if (listed) { rlog("no answer about it, and the list has it running. attaching"); termWait(""); openTerm(listed); return; }
    if (!said || task) {
      said = true;
      // Only a restart is called a restart: most of these are an ordinary reload.
      termWait((restartComing() ? "atrium is restarting. waiting for "
                                : "waiting for ") + waitName(task) + " to come back…");
    }
    await new Promise(r => setTimeout(r, 1000));
  }
  rlog("gave up after", restoreWaitFor / 1000, "seconds");
  quiet();
  toast("could not get back to your session", "it has not come back. pick one from the list.");
}

// Which view is on screen, read off the page. The same question
// `rememberWhereYouAre` asks, and asked the same way for the same reason.
function isViewing(name) {
  const el = document.getElementById(name);
  return !!el && !el.hidden;
}

// Every dialog says when it closed and what closed it, on the console, because `close` fires for every route.
document.querySelectorAll("dialog").forEach(d => {
  d.addEventListener("close", () => {
    rlog("dialog closed:", d.id);
  });
});


// A `task` or `task-removed` event in a popped-out window. Only its own card matters. See `onTaskEvent`.
let soloRow = null;
function soloTaskEvent(d) {
  if (d && d.id && soloID && !sameCard(d.id, soloID)) return;
  if (cardRowComplete(d)) { soloRow = d; paintSoon(); return; }
  tasksSoon();
}
