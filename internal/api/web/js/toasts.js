// Where a click on an alert lands. A card with a live terminal: that terminal, in the window that has it. A card
// without one: its pending request, else its details. No card: the view the alert names. A new card can be listed
// before its runner is, so it is asked again for a few seconds.
const landWaitMs = 8000;
const landStepMs = 400;
let landSeq = 0;
async function landOnAlert(taskFor, goTo, key) {
  // The latest click wins. A second click while the first is still waiting on
  // a terminal must not have the first land on top of it later.
  const seq = ++landSeq;
  if (termOnly()) { landFromSolo(taskFor, goTo, key); return; }
  const card = taskFor ? await landableCard(taskFor, () => seq !== landSeq) : null;
  if (seq !== landSeq) return;
  if (card && card.supervised && !card.offline) {
    await attachTask(card.id);
    if (term && !poppedOut(card.id)) term.focus();
    return;
  }
  if (key && (goTo === "perms" || !card)) {
    switchView("perms");
    // The list may still be rendering, so wait a frame before hunting for the
    // request.
    setTimeout(() => focusPerm(key), 60);
    return;
  }
  if (card) {
    if (goTo) switchView(goTo);
    if (typeof newCardClear === "function") newCardClear(card.id);
    try { await openTask(card.id); } catch (e) { toast("could not open that card", e.message); }
    return;
  }
  if (goTo) switchView(goTo);
}

// The card an alert is about, once it is worth landing on, or null when it is gone. Waits while the card is new and its
// terminal may still be coming.
async function landableCard(id, superseded) {
  const until = Date.now() + landWaitMs;
  for (;;) {
    let t = null;
    try { t = await api(`/v1/tasks/${encodeURIComponent(id)}`); } catch (e) {}
    if (t && (t.supervised || !terminalComing(t))) return t;
    if (Date.now() >= until || superseded()) return t;
    await new Promise(r => setTimeout(r, landStepMs));
  }
}

// Whether a card without a terminal is about to have one: seen in the last minute, not over, not in the inbox, and not
// on a machine that is offline.
function terminalComing(t) {
  if (t.offline || ["done", "dead", "paused", "backlog"].includes(t.status)) return false;
  const born = Date.parse(t.created_at || "");
  return !isNaN(born) && Date.now() - born < 60000;
}

// A popped-out window is one card. An alert for anything else is handed to the board, which is brought forward if this
// window opened it.
function landFromSolo(taskFor, goTo, key) {
  if (!taskFor || sameCard(taskFor, soloID)) {
    window.focus();
    if (term) term.focus();
    return;
  }
  if (soloBus) soloBus.postMessage({ type: "land", taskFor, goTo: goTo || "", key: key || "" });
  try { if (window.opener && !window.opener.closed) window.opener.focus(); } catch (e) {}
}

// A desktop notification clicked with no board open. The service worker opens
// `/?land=<card>&view=<view>&key=<request>`. The query then comes off the address, so a reload does not land again.
function landFromURL(wl) {
  if (wl) {
    history.replaceState(history.state, "", "/" + location.search);
    walkLinkOpen(wl.id, wl.dir);
    return;
  }
  const q = new URLSearchParams(location.search);
  if (!q.has("land") && !q.has("view")) return;
  const taskFor = q.get("land") || "", goTo = q.get("view") || "", key = q.get("key") || "";
  history.replaceState(history.state, "", "/" + location.hash);
  landOnAlert(taskFor, goTo, key);
}

// Which modal is on top. The order showModal was called in cannot be read back from the DOM.
const modalStack = [];
(function trackModals() {
  const proto = window.HTMLDialogElement && HTMLDialogElement.prototype;
  if (!proto || !proto.showModal) return;
  const show = proto.showModal;
  proto.showModal = function () {
    const i = modalStack.indexOf(this);
    if (i >= 0) modalStack.splice(i, 1);
    modalStack.push(this);
    const r = show.apply(this, arguments);
    raiseToasts();
    return r;
  };
  // Capture, because `close` does not bubble. A dialog underneath can be
  // closed out of order, so it is removed wherever it sits.
  document.addEventListener("close", e => {
    const i = modalStack.indexOf(e.target);
    if (i >= 0) modalStack.splice(i, 1);
    raiseToasts();
  }, true);
})();

const topHosts = ["toasts", "tip"].map(id => document.getElementById(id));
// A dialog that redraws itself with innerHTML throws out the hosts put inside it, so they are put back at once.
const topHostWatch = new MutationObserver(() => { if (topHosts.some(h => h && !h.isConnected)) raiseToasts(); });

// Puts the toast host inside the top dialog, because a modal is in the browser's top layer: nothing outside it draws
// over it, and everything outside it is inert.
function raiseToasts() {
  let top = null;
  for (let i = modalStack.length - 1; i >= 0; i--) {
    if (modalStack[i].open) { top = modalStack[i]; break; }
  }
  const parent = top || document.body;
  // The tooltip goes with them, or a `?` inside a dialog draws its panel underneath.
  topHosts.forEach(host => {
    if (host && host.parentElement !== parent) parent.appendChild(host);
  });
  topHostWatch.disconnect();
  if (top) topHostWatch.observe(top, { childList: true });
  placeToasts();
}

// Over a terminal the stack hangs from the top, because the input line and the status bar are at the bottom right.
// Below anything floating over the top of the pane. A class and two variables, so a view switch moves the toasts
// without replaying their entrance.
function placeToasts() {
  const host = document.getElementById("toasts");
  const pane = document.getElementById("term-pane");
  if (!host) return;
  // A question's buttons are at the bottom, where the stack sits, so it hangs from just under the question while one is open.
  const asking = modalStack.find(d => d.id === "ask" && d.open);
  if (asking) {
    const under = Math.round(asking.getBoundingClientRect().bottom + 12);
    host.classList.add("top");
    host.style.setProperty("--toast-top", (under < innerHeight - 160 ? under : 14) + "px");
    host.style.setProperty("--toast-right", "14px");
    return;
  }
  // The Queue's ask has its buttons at the bottom right, so the stack hangs from under the ask's bar there too.
  const yqBar = document.querySelector("#yq-ask .yq-askbar");
  if (yqBar && typeof isViewing === "function" && isViewing("queue")) {
    let below = 0;
    document.querySelectorAll("#yq-ask .yq-askbar, #yq-ask .yq-pagebar").forEach(el => { below = Math.max(below, el.getBoundingClientRect().bottom); });
    host.classList.add("top");
    host.style.setProperty("--toast-top", Math.round(below + 12) + "px");
    host.style.setProperty("--toast-right", Math.max(8, Math.round(innerWidth - yqBar.getBoundingClientRect().right + 12)) + "px");
    return;
  }
  // A resize can land between two script loads, before solo.js and board.js have defined these. Boot places them again.
  if (typeof termOnly !== "function" || typeof isViewing !== "function") return;
  const onTerm = !!pane && (termOnly() || isViewing("terms"));
  host.classList.toggle("top", onTerm);
  if (!onTerm) return;
  const r = pane.getBoundingClientRect();
  let below = r.top;
  pane.querySelectorAll(".term-bar, #t-find, #walk-drawer .walk-head, #yq-ask").forEach(el => {
    if (el.hidden) return;
    const b = el.getBoundingClientRect();
    if (b.height) below = Math.max(below, b.bottom);
  });
  host.style.setProperty("--toast-top", Math.round(below + 12) + "px");
  // Never so far in that the floor width (240px, see #toasts) has nowhere to sit: the box would collapse to a sliver.
  const room = Math.max(8, innerWidth - 248);
  host.style.setProperty("--toast-right", Math.min(room, Math.max(8, Math.round(innerWidth - r.right + 12))) + "px");
}
addEventListener("resize", placeToasts);
// The bar settles after the stack is placed (fonts, chips), and nothing else says so.
if (window.ResizeObserver) {
  const barWatch = new ResizeObserver(placeToasts);
  const paneEl = document.getElementById("term-pane");
  if (paneEl) {
    barWatch.observe(paneEl);
    paneEl.querySelectorAll(".term-bar, #t-find").forEach(el => barWatch.observe(el));
    const ask = document.getElementById("yq-ask");
    if (ask) barWatch.observe(ask);
  }
}

// Typing in a guarded dialog marks it as holding something not saved.
document.addEventListener("input", e => {
  const dlg = e.target.closest && e.target.closest("dialog[data-guard]");
  if (dlg) dlg.dataset.dirty = "1";
}, true);

// Opening one starts it clean, so edits abandoned last time are not still
// being guarded against this time.
if (window.MutationObserver) {
  new MutationObserver(records => {
    records.forEach(r => {
      const d = r.target;
      if (d.matches && d.matches("dialog[data-guard]") && d.open) delete d.dataset.dirty;
    });
  }).observe(document.body, { subtree: true, attributes: true, attributeFilter: ["open"] });
}

// Saving needs no counterpart, because saving closes the dialog and the flag is only read while one is open.

// A click outside a dialog closes it, except a `data-guard` one, which holds unsaved edits. The click is compared with
// `getBoundingClientRect`, because the backdrop and the dialog's own padding both report the dialog as the target. The
// press and the release both have to be outside, so a text selection that ends past the edge does not close it.
let dlgDownOn = null;
document.addEventListener("pointerdown", e => { dlgDownOn = e.target; }, true);
document.addEventListener("click", e => {
  const dlg = e.target;
  if (dlgDownOn !== dlg) return;
  if (!dlg || dlg.tagName !== "DIALOG" || !dlg.open) return;
  if (dlg.hasAttribute("data-guard")) return;
  // A keyboard activation dispatches a click carrying no coordinates, which
  // reads as the top left of the window and so as outside nearly everything.
  if (!e.detail) return;
  const r = dlg.getBoundingClientRect();
  const inside = e.clientX >= r.left && e.clientX <= r.right &&
    e.clientY >= r.top && e.clientY <= r.bottom;
  if (inside) return;
  dlg.close();
});

// Closes every open dialog, for a click that is leaving what is on screen. Asks first when one holds unsaved edits. The
// open dialogs are captured before asking, because the question is a dialog too.
async function closeOpenDialogs() {
  const open = [...document.querySelectorAll("dialog[open]")]
    .filter(d => d.id !== "ask");
  if (!open.length) return true;
  // Names the caller on the console, because a dialog that closes on its own leaves nothing to inspect.
  rlog("closing dialogs:", open.map(d => d.id).join(", "), "\n" + new Error().stack);

  const dirty = open.filter(d => d.dataset.dirty === "1");
  if (dirty.length) {
    const what = dirty.map(d => d.id).join(" and ");
    if (!await confirmUser("leave without saving?",
      `The <b>${esc(what)}</b> form has changes that have not been saved. ` +
      "Going where you clicked closes it and those changes go with it.",
      "discard them")) {
      return false;
    }
  }

  open.forEach(d => {
    try { d.close(); } catch (e) {}
  });
  return true;
}


// Returns the toast, so a caller that is about to say something better can
// take back what it just said.
function toast(title, body, goTo, key, taskFor) {
  const host = topHosts[0];
  if (!host.isConnected) raiseToasts();

  // The same message twice is one toast with a count. Only the newest is checked, so two alternating messages both
  // show.
  const last = toastQueue.length ? toastQueue[toastQueue.length - 1] : host.lastElementChild;
  if (last && !last.classList.contains("leaving") &&
      last.dataset.sig === title + "\0" + (body || "")) {
    last.dataset.n = String(Number(last.dataset.n || 1) + 1);
    const n = last.querySelector(".ntimes");
    if (n) n.textContent = "×" + last.dataset.n;
    // Back to the top of its life, since it is being said again NOW.
    if (last.again) last.again();
    return last;
  }

  const el = document.createElement("div");
  el.dataset.sig = title + "\0" + (body || "");
  el.className = "toast";
  // A toast tied to a pending item is cleared when that item is answered,
  // whether it was answered here or anywhere else.
  if (key) el.dataset.key = key;
  el.innerHTML = `<div class="body"><b></b><span class="ntimes"></span><span class="what"></span></div>
    <button class="copy" aria-label="copy this message" data-tip="copy this message">&#128203;</button>
    <button class="x" aria-label="dismiss" data-tip="dismiss">&times;</button>`;
  el.querySelector("b").textContent = title;
  el.querySelector(".what").textContent = body || "";
  const dismiss = () => {
    clearTimeout(timer);
    const q = toastQueue.indexOf(el);
    if (q >= 0) { toastQueue.splice(q, 1); return; }
    if (el.classList.contains("leaving")) return;
    el.classList.add("leaving");
    setTimeout(() => { el.remove(); showQueuedToasts(); }, 200);
  };
  el.addEventListener("click", async e => {
    if (e.target.classList.contains("x")) { dismiss(); return; }
    if (e.target.classList.contains("copy")) {
      // Copies the text of a toast.
      const text = body ? title + ": " + body : title;
      try {
        await navigator.clipboard.writeText(text);
        e.target.textContent = "✓";
        setTimeout(() => { e.target.innerHTML = "&#128203;"; }, 1200);
      } catch (err) {
        e.target.textContent = "✗";
      }
      return;
    }
    window.focus();
    // A toast about nothing in particular goes nowhere, and must not take an
    // open dialog down on its way out. See `landOnAlert`.
    if (!taskFor && !goTo && !key) { dismiss(); return; }
    // A toast on top of a dialog lives inside it, so a click that navigates has to close the dialog too.
    if (!await closeOpenDialogs()) return;
    dismiss();
    landOnAlert(taskFor, goTo, key);
  });
  el.dismiss = dismiss;
  // Everything clears itself. A permission stays longer, because it blocks an agent. Held, so a repeat can restart the
  // timer.
  const life = goTo === "perms" ? 30000 : 9000;
  // The clock starts when it is on screen, not when it was raised, so a toast
  // that waited its turn still gets its whole life.
  let timer = 0, end = 0, left = life;
  let hovered = false;
  const arm = ms => {
    clearTimeout(timer);
    end = Date.now() + ms;
    if (!hovered) timer = setTimeout(dismiss, ms);
  };
  el.again = () => { if (el.born) arm(life); };
  el.show = () => { el.born = Date.now(); host.appendChild(el); arm(life); };
  // An answered request says so on its toast, which then goes when an ordinary toast would.
  el.answered = () => {
    el.classList.add("answered");
    if (!el.born) return;
    const by = el.born + 9000 - Date.now();
    if (Date.now() + by < end) arm(Math.max(0, by));
  };
  // HOVERING HOLDS IT. Reading the toast is the one time it must not leave.
  el.addEventListener("mouseenter", () => {
    hovered = true;
    clearTimeout(timer);
    left = Math.max(0, end - Date.now());
  });
  el.addEventListener("mouseleave", () => {
    hovered = false;
    if (el.born) arm(Math.max(left, 2000));
  });

  // Never more toasts than fit on screen: three, or one on a phone, where three would cover the permission queue. A
  // sticky toast is not counted. A full stack queues the newcomer and evicts nothing. An excess left by a window that
  // got narrower goes at once, oldest first.
  for (let s = shownToasts(); s.length > toastCap(); s = shownToasts()) s[0].remove();
  // Room left by a toast taken down some other way goes to the ones waiting.
  showQueuedToasts();
  if (shownToasts().length >= toastCap()) {
    toastQueue.push(el);
  } else {
    el.show();
  }
  // After the content is in, so the host is put back on top of whatever is
  // open at the moment there is something to show.
  raiseToasts();
  return el;
}

// One notice per held restart, updated in place, gone when the restart goes ahead.
let stopHoldEl = null;
function stopHoldNotice(why, wait) {
  const body = "waiting for " + (why || "the sessions to go quiet") + (wait > 20 ? ", up to " + wait + "s" : "");
  if (stopHoldEl && (stopHoldEl.isConnected || toastQueue.includes(stopHoldEl))) {
    stopHoldEl.querySelector(".what").textContent = body;
    stopHoldEl.dataset.sig = "restart held\0" + body;
    return;
  }
  stopHoldEl = toast("restart held", body);
}
function stopHoldClear() {
  const el = stopHoldEl;
  stopHoldEl = null;
  if (!el) return;
  const q = toastQueue.indexOf(el);
  if (q >= 0) toastQueue.splice(q, 1);
  el.remove();
}

// Toasts raised while the stack was full, oldest first.
const toastQueue = [];

function toastCap() { return innerWidth <= PHONE ? 1 : 3; }

// The ordinary toasts on screen and staying: not sticky, not on the way out.
function shownToasts() {
  const host = document.getElementById("toasts");
  return host ? [...host.children].filter(c =>
    !c.classList.contains("sticky") && !c.classList.contains("leaving")) : [];
}

// Into whatever room there is, oldest waiting first.
function showQueuedToasts() {
  if (!toastQueue.length) return;
  while (toastQueue.length && shownToasts().length < toastCap()) toastQueue.shift().show();
  raiseToasts();
}

// Whether a pending request's own row is in front of you now: this document is the one being looked at, the perms view
// is showing, and the row is inside the viewport. Answers `unknown` for a missing row, because after a reload the
// alerting pass runs before `renderPerms` has drawn anything.
function permShowing(id) {
  if (!inForeground() || !isViewing("perms")) return "off-screen";
  const el = document.querySelector(`#perms-list .perm[data-id="${id}"]`);
  if (!el) return "unknown";
  const r = el.getBoundingClientRect();
  // Some of it is enough, because a card taller than the screen can never be fully inside it.
  return r.bottom > 0 && r.top < innerHeight ? "on-screen" : "off-screen";
}

// Scrolls a pending request into view and flashes it, so clicking a toast puts
// you on the thing that needs answering rather than near it.
function focusPerm(id) {
  const el = document.querySelector(`#perms-list .perm[data-id="${id}"]`);
  if (!el) return;
  el.scrollIntoView({ behavior: "smooth", block: "center" });
  el.classList.remove("flash");
  void el.offsetWidth;
  el.classList.add("flash");
  const cmd = el.querySelector(".cmd.edit");
  if (cmd) cmd.focus();
}

// Clears toasts whose subject is no longer pending. Called on every poll.
function reapToasts(liveKeys) {
  document.querySelectorAll("#toasts .toast[data-key]").forEach(el => {
    if (!liveKeys.has(el.dataset.key) && el.answered) el.answered();
  });
  toastQueue.slice().forEach(el => {
    if (el.dataset.key && !liveKeys.has(el.dataset.key)) el.dismiss();
  });
  reapNotifications(liveKeys);
}

// Takes down notifications that have expired or been answered. A permission notification is sticky, so nothing else
// removes it.
function reapNotifications(liveKeys) {
  if (!swReg || !swReg.getNotifications) return;
  const now = Date.now();
  swReg.getNotifications().then(list => {
    list.forEach(n => {
      const d = n.data || {};
      // The worker sweeps too, but a browser can kill it at any time.
      if (d.expireAt && now >= d.expireAt) { n.close(); return; }
      // Anything still pending is left alone, and so is a summary of several,
      // which names no one subject and so cannot be said to be answered.
      const subject = d.subject || d.permId;
      if (subject && !liveKeys.has(subject)) n.close();
    });
  }).catch(() => {});
}

