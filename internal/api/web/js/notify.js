// Who owns an alert when a terminal is popped out: the popped-out window owns its card, and the board says nothing
// about it. Claims are keyed by bare id, so a room-set change keeps them.
class BareIdMap extends Map {
  get(k) { return super.get(bareId(k)); }
  set(k, v) { return super.set(bareId(k), v); }
  has(k) { return super.has(bareId(k)); }
  delete(k) { return super.delete(bareId(k)); }
}
// Whether two spellings name the same card. See `BareIdMap`.
function sameCard(a, b) { return !!a && !!b && bareId(a) === bareId(b); }
const soloHeld = new BareIdMap();
const soloClaimFor = 15000;
const soloBus = ("BroadcastChannel" in window) ? new BroadcastChannel("atrium-solo") : null;
// Declared up here because the bus handler below closes over it, and a claim can arrive before a later `let` runs.
let soloID = "", soloTask = null;

// This window has handed its terminal over to another window (`solo-yield`). `soloRefresh` stops re-claiming the card
// and stops reattaching to it.
let soloYielded = false;

// Which atrium window says it, and in what form. One alert per event across every window: the focused window toasts,
// and with none focused there is one desktop notification and no toast.
const thisWindowSays = Math.random().toString(36).slice(2, 10) + Date.now().toString(36);

// A focus claim is a heartbeat, or a window that dies while focused would suppress every desktop notification.
const focusClaimFor = 12000;
const focusBeat = 4000;
let focusedElsewhere = { win: "", at: 0 };
let hadFocus = false;

// A page that is not visible is not looked at, whatever `hasFocus` says: a phone with the screen off can keep answering
// true.
function focusIsHere() { return document.hasFocus() && document.visibilityState !== "hidden"; }
function focusIsElsewhere() {
  if (focusIsHere() || !focusedElsewhere.win) return "";
  if (Date.now() - focusedElsewhere.at > focusClaimFor) return "";
  return focusedElsewhere.win;
}

// The bare id of the card this window shows the terminal of, or "". Function
// declarations only: `termWatching` is defined further down and hoists.
function watchedCard() {
  // `termTask` is a `let` in a later script, and this runs once at load before
  // it exists: a `typeof` on it would throw, so the read is guarded instead.
  try { return termTask && termWatching(termTask.id) ? bareId(termTask.id) : ""; } catch (e) { return ""; }
}

// Whether a ready alert for this card is to be said nowhere. A focused window showing the card claims it for every
// window.
function readySilenced(id) {
  if (!id) return false;
  if (focusIsHere()) {
    if (termWatching(id)) { noteEngaged(id); return true; }
    return engagedWith(id);
  }
  return !!focusIsElsewhere() && !!focusedElsewhere.watch && focusedElsewhere.watch === bareId(id);
}

// Said on every transition, to be prompt, and on a beat while focused, because a window may never get to say goodbye.
function sayWhetherFocused() {
  if (!soloBus) return;
  const now = focusIsHere();
  // `watch` is the card this window is reading, so another window's ready alert
  // for it can stay quiet too. See `readySilenced`.
  if (now) soloBus.postMessage({ type: "win-focus", win: thisWindowSays, watch: watchedCard() });
  else if (hadFocus) soloBus.postMessage({ type: "win-blur", win: thisWindowSays });
  hadFocus = now;
}
window.addEventListener("focus", sayWhetherFocused);
window.addEventListener("blur", sayWhetherFocused);
document.addEventListener("visibilitychange", sayWhetherFocused);
// `pagehide` rather than `unload`, which a browser is free to skip for a tab
// it discards. Either way the beat above is the backstop.
window.addEventListener("pagehide", () => {
  if (soloBus && hadFocus) soloBus.postMessage({ type: "win-blur", win: thisWindowSays });
});
setInterval(() => { if (focusIsHere()) sayWhetherFocused(); }, focusBeat);
sayWhetherFocused();

// Whether a desktop notification can actually appear. `showNotification` answers `null` on the service worker path
// either way, so its return value cannot say.
function desktopAllowed() {
  return "Notification" in window && Notification.permission === "granted";
}

if (soloBus) {
  soloBus.onmessage = e => {
    const m = e.data || {};
    // Ahead of the solo branch, because a skin is board-wide and every window follows it.
    if (m.type === "skin") {
      applySkin(m.name);
      rememberSkin(m.name === defaultSkin ? "" : m.name);
      return;
    }
    // A skin being tried. Painted and not stored, because it may be cancelled.
    if (m.type === "skin-preview") {
      applySkin(m.name);
      return;
    }
    // A restart, learned from whichever window heard it first. A window's own stream may drop before the message lands.
    if (m.type === "going-down") {
      if (!restartComing()) restartAt = Date.now();
      return;
    }
    // Who is in front. Above the solo branch because every window needs it.
    if (m.type === "win-focus" && m.win) {
      focusedElsewhere = { win: m.win, at: Date.now(), watch: m.watch || "" };
      return;
    }
    if (m.type === "win-blur" && m.win) {
      // Only the window that made the claim can withdraw it, or a late goodbye erases the new window's claim.
      if (focusedElsewhere.win === m.win) focusedElsewhere = { win: "", at: 0 };
      return;
    }
    // Something for the window in front to say, handed over by the window that noticed it.
    if (m.type === "win-toast" && m.win === thisWindowSays) {
      // A ready alert for the card this window is reading is not said here,
      // whoever raised it. Not logged either.
      if (m.ready && termWatching(m.taskFor)) return;
      logKind = m.kind || "";
      // Switched off: it is listed in the tray, and the raiser says nothing more.
      const show = notifyHeld(m.goTo || "") ? recordToLog : toast;
      try { show(m.title || "", m.body || "", m.goTo || "", m.key || null, m.taskFor || null); } finally { logKind = ""; }
      return;
    }
    // A popped-out window was asked to go somewhere only the board can. See `landFromSolo`.
    if (m.type === "land") {
      if (!termOnly()) {
        closeOpenDialogs().then(ok => { if (ok) landOnAlert(m.taskFor || "", m.goTo || "", m.key || ""); });
        // A popped-out window that sent a link waits to hear someone took it, or opens a board of its own.
        if (m.ack) soloBus.postMessage({ type: "landed", taskFor: m.taskFor || "" });
      }
      return;
    }
    // A solo window alerts for its own card only, so it ignores other windows' claims as alerts. It still records them,
    // because its switcher must not move onto a card that has a window.
    if (termOnly()) {
      // `soloYielded` silences the answer too, or the window that took the card is told the old holder is still there.
      if (m.type === "solo-who" && soloID && !soloYielded) {
        soloClaim(soloID);
      }
      if (m.task && !sameCard(m.task, soloID)) {
        if (m.type === "solo-claim") soloHeld.set(m.task, Date.now());
        if (m.type === "solo-release") soloHeld.delete(m.task);
      }
      // Another window is taking this card, and this one lets go. `bootTerminalOnly` offers that when the card is
      // already held, because the holder may be hard to find.
      if (m.type === "solo-yield" && sameCard(m.task, soloID)) {
        soloYielded = true;
        soloBus.postMessage({ type: "solo-release", task: soloID });
        clearTermPane(true);
        termWait("another window took this terminal. this one can be closed.");
        // The board popping this card out again cannot reach this window by name, so it asks it to go.
        // A tab the script did not open refuses, and is left saying it can be closed.
        if (m.close) { try { window.close(); } catch (e) {} }
        return;
      }
      // A window cannot raise itself without a click, so the board raises it by name. See `reopenByName`.
      return;
    }
    if (m.type === "solo-claim" && m.task) {
      soloHeld.set(m.task, Date.now());
      if (typeof growlDraw === "function") growlDraw();
      // And the board lets go of it. A window that switches cards can arrive at one the board is showing, and two views
      // must not both take input.
      if (termTask && sameCard(termTask.id, m.task)) {
        rlog("another window claimed", m.task, "- letting go of the pane");
        toast("it moved into its own window", "the board let go of that terminal");
        closeTerm();
      }
    }
    if (m.type === "solo-release" && m.task) {
      soloHeld.delete(m.task);
      // The handle goes too, because that window is still open but shows another card, and `poppedOut` would keep
      // saying yes.
      popOuts.delete(m.task);
      // The board rings that card's growler again.
      if (typeof growlDraw === "function") growlDraw();
    }
    // A popped-out window asking to be closed. `window.close()` is refused silently when the browser does not agree a
    // script opened the window, so its opener does it.
    if (m.type === "solo-close" && m.task) {
      soloHeld.delete(m.task);
      // By handle, or by name when there is none: a reload of the board empties `popOuts` and leaves the windows open.
      let held = popOuts.get(m.task);
      if (!held || held.closed) held = reopenByName(m.task);
      if (held && !held.closed) {
        try { held.close(); } catch (e) {}
      }
      popOuts.delete(m.task);
    }
  };
}

// `roomHue` moved to js/cardrules.js, which the phone list reads too.

// The master switch. Off silences permission requests too, and they are still listed in the drawer.
const NOTIFY_OFF_SILENCES_PERMISSIONS = true;
const NOTIFY_OFF_KEY = "atrium.notify.off";

// Read from storage on every ask, so every window of this browser follows a change.
function notifyIsOff() {
  try { return localStorage.getItem(NOTIFY_OFF_KEY) === "1"; } catch (e) { return false; }
}

// `termOnly` lives in solo.js, which loads after this file, so the hash and the path are read here directly.
function inPopout() { return /^#term=/.test(location.hash) || cardUrlIsCard(); }
// The bare id of this pop-out's card, read off the hash each time because the
// switcher rewrites it when the window moves to another card.
function popoutCard() {
  if (!inPopout()) return "";
  if (!/^#term=/.test(location.hash)) return soloID ? bareId(soloID) : "";
  try { return bareId(decodeURIComponent(location.hash.slice("#term=".length))); } catch (e) { return ""; }
}

// A pop-out's claim on its card.
function soloClaim(task) {
  if (soloBus) soloBus.postMessage({ type: "solo-claim", task });
}

// The board-wide switch, the same from every window.
function setNotifyOff(off) {
  try {
    if (off) localStorage.setItem(NOTIFY_OFF_KEY, "1");
    else localStorage.removeItem(NOTIFY_OFF_KEY);
  } catch (e) {}
  paintNotifyOff();
}
function notifyToggle() { setNotifyOff(!notifyIsOff()); }

// Whether this alert is held back. A permission request is held too while the
// constant above says so. `goTo` is how `notify` tells one apart.
function notifyHeld(goTo) {
  if (!notifyIsOff()) return false;
  if (goTo === "perms" && !NOTIFY_OFF_SILENCES_PERMISSIONS) return false;
  return true;
}

// The tray's sound button, from the header's own #sound. Called from here and from the sound paint, so either order works.
function paintTraySound() {
  const el = document.getElementById("toastlog-sound"), src = document.getElementById("sound");
  if (!el || !src) return;
  const off = src.classList.contains("muted");
  const tip = off ? "turn on: sound is off" : "turn off: sound is on";
  el.textContent = off ? "\u{1F507}" : "\u266B";
  el.dataset.tip = tip;
  el.setAttribute("aria-label", tip);
  el.setAttribute("aria-pressed", String(off));
}

// The bells, the drawer's two switches and the gear's checkbox, all repainted from the stored answers. The tip and
// the aria-label are the same text.
function paintNotifyOff() {
  const off = notifyIsOff();
  const tip = (off ? "notifications are off. click to see what arrived"
    : "what the board has told you") + (typeof phoneBellAutoNote === "function" ? phoneBellAutoNote() : "");
  ["toastlog-open", "t-bell"].forEach(id => {
    const bell = document.getElementById(id);
    if (!bell) return;
    const g = bell.querySelector(".glyph");
    if (g) g.textContent = off ? "\u{1F515}" : "\u{1F514}";
    bell.dataset.tip = tip;
    bell.setAttribute("aria-label", tip);
    bell.classList.toggle("off", off);
  });
  if (typeof phoneBellPaint === "function") phoneBellPaint();
  // The tray's rail: one glyph each, and the tip says the action, then where it stands now. The same text is the
  // aria-label. `aria-pressed` is true while it is holding something back.
  const rail = (id, glyph, tip, held) => {
    const el = document.getElementById(id);
    if (!el) return;
    el.textContent = glyph;
    el.dataset.tip = tip;
    el.setAttribute("aria-label", tip);
    el.setAttribute("aria-pressed", String(held));
  };
  rail("toastlog-toggle", off ? "\u{1F515}" : "\u{1F514}",
    off ? "turn on: alerts are off in every window"
      : "turn off: alerts are on" + (NOTIFY_OFF_SILENCES_PERMISSIONS ? "" : ", permission requests always come through"),
    off);
  paintTraySound();
  const scope = document.getElementById("toastlog-scope");
  if (scope) {
    scope.hidden = !off;
    scope.textContent = "off in every window";
  }
  const c = document.getElementById("s-notifyoff");
  if (c) c.checked = off;
}
// Another window of this browser flipped the board-wide switch.
window.addEventListener("storage", e => {
  if (e.key === NOTIFY_OFF_KEY || e.key === null) paintNotifyOff();
});
addEventListener("DOMContentLoaded", paintNotifyOff);

// Whether this window is showing this card's terminal right now: a pop-out for it, or the board with it attached.
function termWatching(id) {
  try {
    if (!id || !term || !termTask || !sameCard(termTask.id, id)) return false;
    return termOnly() || isViewing("terms");
  } catch (e) { return false; }
}

// Pty output is activity, for the card this window has attached, and a ready alert waits for quiet. At most once a
// second.
let readyQuietFedAt = 0;
function feedReadyQuiet() {
  const now = Date.now();
  if (now - readyQuietFedAt < 1000 || !termTask) return;
  readyQuietFedAt = now;
  alerting.activity(termTask.id);
}

const alerting = (() => {
  let ctx = null;
  let prefs = loadPrefs();
  // Ids already alerted for, by kind, so a refresh does not ring again. `null` until the first pass, which only seeds.
  const known = {};

  // Set from `/v1/health` while the daemon is bringing sessions back. See
  // internal/daemon/settling.go.
  let settlingNow = false;

  // A one-shot marker in `known[kind]`: take the next check as the baseline and announce nothing. See `reseed`.
  const RESEED = "\0reseed";

  // When this page loaded, and whether a timestamp is older. An unreadable one is taken as new, the answer `check`
  // gave before it read the time at all.
  const loadedAt = Date.now();
  function beganBeforeLoad(ts) {
    if (!ts) return false;
    let t = Date.parse(ts);
    if (isNaN(t)) t = Date.parse(ts + "Z");
    return !isNaN(t) && t < loadedAt;
  }

  // Which kind of alert this is, for the per-kind switches in the gear. Decided only in `play` and `notifyOne`. An
  // alert that names no kind is read off where it goes.
  const ALERT_OF = { waiting: "ready", perm: "permission" };
  function alertCat(kind) {
    kind = ALERT_OF[kind] || kind;
    return ALERT_KINDS.some(k => k.id === kind) ? kind : "system";
  }
  function catOf(goTo, opts) {
    if (opts && opts.alert) return alertCat(opts.alert);
    if (opts && opts.kind === "blocker") return "blocker";
    return goTo === "perms" ? "permission" : goTo === "pulls" ? "pulls" : "system";
  }

  // Every window's. A window silences itself, sound included, with its own switch in the tray.
  const muted = () => !!prefs.muted;

  const btn = document.getElementById("sound");
  const paint = () => {
    btn.classList.toggle("muted", muted());
    btn.innerHTML = muted() ? "&#128263;" : "&#9835;";
    btn.dataset.tip = muted() ? "muted. click for sound" : "sound on. click to mute";
    btn.setAttribute("aria-label", btn.dataset.tip);
    // The same switch from the bell's drawer, which is where a phone reaches it with the header folded away.
    paintTraySound();
  };
  paint();
  // The board's own sound prefs: mute, volume, the two sounds, expiry, debounce, stuck, quiet doers. `prefs` is read
  // once at load and by reference, so it is refilled in place rather than replaced.
  prefLive("atrium.sound", () => {
    for (const k of Object.keys(prefs)) delete prefs[k];
    Object.assign(prefs, loadPrefs());
    paint();
    if (typeof paintSettingsPrefs === "function") paintSettingsPrefs();
  });

  const save = () => {
    localStorage.setItem("atrium.sound", JSON.stringify(prefs));
    paint();
  };

  // Browsers allow sound only after a gesture, and which events count differs: a touch's touchend, pointerup and click
  // do, its pointerdown does not. So each one tries, and the first accepted wins.
  const makeCtx = () => {
    if (ctx) return;
    const AC = window.AudioContext || window.webkitAudioContext;
    if (!AC) return;
    ctx = new AC();
    if (ctx.addEventListener) ctx.addEventListener("statechange", () => { paintAudioState(); dropUnlock(); });
  };
  const unlockEvents = ["pointerdown", "pointerup", "touchend", "click", "keydown"];
  // Off while running, back on if the browser suspends it again (a phone does when the app is backgrounded).
  function dropUnlock() {
    if (!ctx) return;
    const on = ctx.state !== "running";
    unlockEvents.forEach(t => on
      ? document.addEventListener(t, unlock, { capture: true, passive: true })
      : document.removeEventListener(t, unlock, { capture: true }));
  }
  const unlock = () => {
    makeCtx();
    if (ctx && ctx.state === "suspended") {
      const r = ctx.resume();
      if (r && r.then) r.then(() => { paintAudioState(); dropUnlock(); }, () => {});
    }
    paintAudioState();
    dropUnlock();
  };
  unlockEvents.forEach(t => document.addEventListener(t, unlock, { capture: true, passive: true }));
  (window.requestIdleCallback || (f => setTimeout(f, 1500)))(() => { try { makeCtx(); } catch (e) {} paintAudioState(); }, { timeout: 5000 });
  // A reload resets the audio context, so show that sound is waiting for a gesture.
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible" && ctx && ctx.state === "suspended") ctx.resume();
  });

  function audioBlocked() {
    return !muted() && (!ctx || ctx.state !== "running");
  }
  function paintAudioState() {
    const el = document.getElementById("sound");
    el.classList.toggle("blocked", audioBlocked());
    if (audioBlocked()) el.dataset.tip = "click anywhere on the page once to let the browser play sound";
    paintSoundHint(audioBlocked());
  }
  // A touch device has no hover and may not show the sound button, so it is told in words while the context is locked.
  function paintSoundHint(blocked) {
    let h = document.getElementById("sound-hint");
    const want = blocked && typeof phoneToasts === "function" && phoneToasts();
    if (!want) { if (h && !h.dataset.press) h.hidden = true; return; }
    if (!h) {
      h = document.createElement("button");
      h.type = "button";
      h.id = "sound-hint";
      h.textContent = "tap to enable sound";
      // A tap on the pill enables sound and nothing else. The press is marked in the window's capture phase, because
      // unlocking removes the pill on pointerup and the click would land on the row under it.
      const release = () => { delete h.dataset.press; };
      const press = e => { if (e.target === h) h.dataset.press = "1"; else if (h.dataset.press) { release(); paintSoundHint(audioBlocked()); } };
      ["pointerdown", "touchstart", "mousedown"].forEach(t => window.addEventListener(t, press, true));
      // A press that slides off the pill gets a pointerup but no click, so the mark would stay and keep the pill up.
      // Let go of it when the release is outside the pill, and only then: a release on the pill is followed by its click.
      const lift = e => {
        if (!h.dataset.press) return;
        const pt = e.changedTouches && e.changedTouches[0] || e, b = h.getBoundingClientRect();
        if (pt.clientX < b.left || pt.clientX > b.right || pt.clientY < b.top || pt.clientY > b.bottom) { release(); paintSoundHint(audioBlocked()); }
      };
      ["pointerup", "touchend", "mouseup"].forEach(t => window.addEventListener(t, lift, true));
      h.addEventListener("pointercancel", release);
      h.addEventListener("touchcancel", release);
      h.addEventListener("click", e => { e.preventDefault(); e.stopPropagation(); release(); unlock(); h.hidden = true; });
      document.body.appendChild(h);
    }
    h.hidden = false;
  }
  // First paint, and again shortly after load in case the context settles.
  setTimeout(paintAudioState, 300);

  function note(freq, start, dur, gain, type) {
    const osc = ctx.createOscillator(), amp = ctx.createGain();
    osc.type = type || "sine";
    osc.frequency.setValueAtTime(freq, ctx.currentTime + start);
    const peak = Math.max(0.0001, gain * prefs.volume);
    // Shaped rather than square-edged, because a click on every alert grates.
    amp.gain.setValueAtTime(0, ctx.currentTime + start);
    amp.gain.linearRampToValueAtTime(peak, ctx.currentTime + start + 0.015);
    amp.gain.exponentialRampToValueAtTime(0.0001, ctx.currentTime + start + dur);
    osc.connect(amp).connect(ctx.destination);
    osc.start(ctx.currentTime + start);
    osc.stop(ctx.currentTime + start + dur + 0.02);
  }

  // preview plays a named sound regardless of mute, so the test buttons in
  // settings always do something.
  function preview(name) {
    unlock();
    const s = SOUNDS[name];
    if (!s || !ctx || ctx.state !== "running") return;
    s.notes.forEach(n => note(n[0], n[1], n[2], n[3], n[4]));
  }

  // `sound` is the card's own tone, which wins over the board default, so you can tell which agent it was by ear.
  function play(kind, sound, cat) {
    if (muted()) return;
    if (!alertWants(prefs, alertCat(cat || kind), "sound")) return;
    // A blocker holds an agent at the door like a permission, so it rings the
    // permission tone.
    const perm = kind === "permission" || kind === "blocker";
    if (notifyHeld(perm ? "perms" : "")) return;
    preview(sound || (perm ? prefs.perm : prefs.input));
  }

  // One alert, put where you are. `taskFor` is the card to suppress for, because a popped-out window speaks for its own
  // card. `artFor` is the card the picture belongs to, and they differ only in that window.
  function notify(title, body, goTo, permId, subject, taskFor, mark, artFor, opts) {
    const was = logKind;
    logKind = (opts && opts.kind) || "";
    try { notifyOne(title, body, goTo, permId, subject, taskFor, mark, artFor, opts); } finally { logKind = was; }
  }
  function notifyOne(title, body, goTo, permId, subject, taskFor, mark, artFor, opts) {
    opts = opts || {};
    const cat = catOf(goTo, opts);
    // A card whose terminal is popped out is spoken for by that window.
    if (taskFor && poppedOut(taskFor)) return;

    // A growler already sits on the board, so it never toasts and only asks for a desktop notification. js/growl.js
    // writes its log line.
    if (opts.growl) {
      if (notifyHeld(goTo) || focusIsHere() || focusIsElsewhere()) return;
      if (!prefs.muted && prefs.desktop !== false && alertWants(prefs, cat, "os") && desktopAllowed()) {
        showNotification(title, body, goTo, permId, subject, mark, taskFor || artFor || null, opts.growl.key || "", {
          tag: "atrium-growl:" + opts.growl.id, sticky: true, retire: "growl:" + opts.growl.id,
          onShown: opts.growl.onShown
        });
      }
      return;
    }

    // The master switch, over every other setting. Held back means recorded: the drawer and the bell's badge still get
    // the entry.
    if (notifyHeld(goTo)) {
      logNotification(title, body, goTo, permId || (opts.pending ? subject : "") || null,
        taskFor || artFor || null);
      return;
    }

    // A kind whose notification switch is off draws no box on the board either, and the tray still records it.
    if (!alertWants(prefs, cat, "os")) {
      logNotification(title, body, goTo, permId || (opts.pending ? subject : "") || null,
        taskFor || artFor || null);
      return;
    }

    // Only a pending item gets a key. `reapToasts` takes down every keyed toast whose key is not waiting or pending, so
    // any other alert with one would vanish at once.
    const key = permId || (opts.pending ? subject : "") || null;
    // The card a click lands on. A popped-out window leaves `taskFor` empty so as not to silence itself. See
    // `landOnAlert`.
    const landOn = taskFor || artFor || null;

    // 1. You are looking at this window. The toast is the whole message.
    if (focusIsHere()) {
      if (!opts.quiet) toast(title, body, goTo, key, landOn);
      return;
    }

    // 2. You are looking at another atrium window. It toasts, addressed by name so that only one does.
    const elsewhere = focusIsElsewhere();
    if (elsewhere && soloBus) {
      soloBus.postMessage({
        type: "win-toast", win: elsewhere, title, body: body || "",
        goTo: goTo || "", key: key || "", taskFor: landOn || "", ready: !!opts.ready, kind: opts.kind || ""
      });
      return;
    }

    // 3. Nobody is looking. A desktop notification, and no toast. Recorded first, because this path never reaches
    // `toast`, which writes the log.
    if (!muted() && prefs.desktop !== false && alertWants(prefs, cat, "os") && desktopAllowed()) {
      logNotification(title, body, goTo, key, landOn);
      showNotification(title, body, goTo, permId, subject, mark, landOn, key);
      return;
    }

    // Nothing can reach you: notifications are off, denied or muted. The toast leaves a record in the log.
    toast(title, body, goTo, key, landOn);
  }

  btn.onclick = () => {
    prefs.muted = !prefs.muted;
    save();
    if (!muted()) {
      unlock();
      play("waiting");
    }
  };

  // A request nobody answers freezes an agent, so keep asking at a widening interval. Declared before the return,
  // because a `const` below it never runs.
  const nagged = {};

  // State for the once-per-wait rule below, declared up here for the same
  // reason as `nagged`: a `const` under the return never runs.
  const rung = new Map();
  const RUNG_KEEP_MS = 3600000;
  const RUNG_CAP = 1000;
  const ARRIVED_KEEP_MS = 86400000;
  const held = new Map();
  const lastActive = new Map();
  let liveWaits = new Set();
  // Held alerts, one bucket per kind, because permissions and ready cards say different things.
  const pending = {};

  return {
    check, nag, play, preview, save, unlock, notify, settling, reseed, activity, sinceActive, quietMs,
    get: () => prefs,
    set: (patch) => { Object.assign(prefs, patch); save(); }
  };

  // Take the next check of every kind as the baseline, silently. A room attaching or detaching changes the card set,
  // and can flip every id between `room~id` and bare.
  function reseed() {
    Object.keys(known).forEach(kind => { known[kind] = RESEED; });
  }

  // Whether the daemon is still putting back what it had before it restarted. Held here, because the health poll learns
  // it and `check` needs it.
  function settling(on) {
    if (on === undefined) return settlingNow;
    settlingNow = !!on;
  }
  // How many steps of the backoff `mins` minutes of waiting have passed.
  function nagSlot(mins) {
    const steps = [1, 2, 5, 10, 30, 60, 120, 240, 480, 1440];
    let n = steps.filter(s => mins >= s).length;
    if (mins > 1440) n += Math.floor((mins - 1440) / 1440);
    return n;
  }
  function nag(perms) {
    const now = Date.now();
    perms.forEach(p => {
      const since = Date.parse((p.requested_at || "").endsWith("Z")
        ? p.requested_at : p.requested_at + "Z");
      if (isNaN(since)) return;
      const waitedMs = now - since;
      if (waitedMs < 60000) return;
      // A growler is on screen for this request and its reminders are the growler's.
      if (typeof growlHas === "function" && growlHas(p.id)) return;

      // The backoff: 1m, 2m, 5m, 10m, 30m, 1h, 2h, 4h, 8h, 24h, then daily, as EscalationBackoff in
      // internal/daemon/a2a.go. Keyed on the request, so a new one starts over.
      const mins = Math.floor(waitedMs / 60000);
      const slot = nagSlot(mins);
      if (nagged[p.id] === slot) return;

      // Asked before the slot is claimed, or an undecidable answer spends the alert on a tick that raised nothing.
      const showing = permShowing(p.id);
      if (showing === "unknown") return;
      nagged[p.id] = slot;

      play("permission", soundForAlert(p));
      const body = permLine(p);
      const who = p.agent || "an agent";
      // `quiet` when the request's own row is on screen, where a toast would cover the answer. On screen and not merely
      // on the perms tab, because the row may be below the fold.
      notify(`${who} is STUCK on a permission, ${mins} minutes`, body, "perms", p.id, p.id,
        p.task_id || p.id, iconForAlert(p), "", { quiet: showing === "on-screen", pending: true });
    });
    // Forget anything answered, so a later request with a fresh id starts over.
    const live = new Set(perms.map(p => p.id));
    Object.keys(nagged).forEach(id => { if (!live.has(id)) delete nagged[id]; });
  }

  // check diffs an incoming set of ids against what we alerted on last time. The first pass only seeds.
  function check(kind, items, describe) {
    // Diffed on the BARE id, so a card keeps its identity whether the aggregate
    // view tags it `room~id` (two rooms) or leaves it bare (one). See `bareId`.
    const ids = new Set(items.map(i => bareId(i.id)));
    trackWaits(kind, items);
    // `reseed` marked this kind when a room attached or detached: take this set as the baseline and say nothing.
    if (known[kind] === RESEED) {
      known[kind] = ids;
      rememberRung(kind, items);
      return;
    }
    // While the daemon is still coming up, a card arriving or going quiet is a session being put back, so re-seed.
    // Permissions still ring, because they block an agent.
    if (settlingNow && (kind === "arrived" || kind === "waiting" || kind === "looksidle")) {
      known[kind] = ids;
      rememberRung(kind, items);
      return;
    }
    const prev = known[kind] === undefined ? null : known[kind];
    if (prev === null) {
      known[kind] = ids;
      rememberRung(kind, items);
      // A permission already pending when the page loads still needs answering, so the first pass rings for it. A card
      // with its own window is announced there.
      const first = items.filter(i => !poppedOut(i.task_id || i.id));
      if (kind === "permission" && first.length) {
        play(kind);
        const d = describe(first[0]);
        notify(first.length > 1 ? `${first.length} agents need permission` : d.title,
          d.body, "perms", first.length === 1 ? first[0].id : "",
          first.length === 1 ? first[0].id : "",
          first.length === 1 ? (first[0].task_id || first[0].id) : "",
          first.length === 1 ? iconForAlert(first[0]) : "", "", { pending: true });
      }
      // The same for a blocker: a card still held at a prompt after a reload is
      // still held.
      if (kind === "blocker" && first.length) {
        play(kind);
        const d = describe(first[0]);
        notify(first.length > 1 ? `${first.length} launched agents are BLOCKED` : d.title,
          d.body, "stack", "", first.length === 1 ? first[0].id : "",
          first.length === 1 ? (first[0].task_id || first[0].id) : "",
          first.length === 1 ? iconForAlert(first[0]) : "", "", { pending: true, kind: "blocker" });
      }
      return;
    }
    let fresh = items.filter(i => !prev.has(bareId(i.id)));
    known[kind] = ids;
    // A wait that has rung never rings again, even when its card drops out of the set for one pass.
    fresh = fresh.filter(i => !rungHas(kind, i));
    // A wait that began before this page loaded is not an event, even when its card joins the list later, as when a
    // room attaches.
    const began = kind === "waiting" ? i => i.waiting_since : kind === "arrived" ? i => i.created_at : null;
    if (began) {
      const old = fresh.filter(i => beganBeforeLoad(began(i)));
      if (old.length) {
        rememberRung(kind, old);
        fresh = fresh.filter(i => !old.includes(i));
      }
    }
    if (!fresh.length) return;
    // A ready alert is held until the card has been quiet. See `holdWaits`.
    if (kind === "waiting") {
      holdWaits(fresh, describe);
      return;
    }
    if (kind === "arrived") rememberRung(kind, fresh);
    deliver(kind, fresh, describe);
  }

  // A wait rings once, and only after the card went quiet. Keyed on the card and when the wait began, because a row can
  // drop out of the set for one pass and come back.
  function rungKey(kind, i) {
    if (kind === "waiting") return bareId(i.id) + "|" + (i.waiting_since || "");
    if (kind === "looksidle") return bareId(i.id);
    // An arrival is keyed on the card alone.
    if (kind === "arrived") return "a:" + bareId(i.id);
    return "";
  }
  function rungHas(kind, i) {
    const k = rungKey(kind, i);
    return !!k && rung.has(k);
  }
  function rememberRung(kind, items) {
    items.forEach(i => { const k = rungKey(kind, i); if (k) rung.set(k, Date.now()); });
  }
  // Every pass: what is waiting now, and which remembered waits are over.
  function trackWaits(kind, items) {
    if (kind !== "waiting" && kind !== "looksidle" && kind !== "arrived") return;
    const now = Date.now();
    const live = new Set(items.map(i => rungKey(kind, i)));
    const liveIds = new Set(items.map(i => bareId(i.task_id || i.id)));
    if (kind === "waiting") {
      liveWaits = live;
      held.forEach((h, k) => { if (!live.has(k)) { clearTimeout(h.timer); held.delete(k); } });
    }
    live.forEach(k => { if (rung.has(k)) rung.set(k, now); });
    const mine = k => kind === "arrived" ? k.startsWith("a:")
      : kind === "waiting" ? k.includes("|") : !k.includes("|") && !k.startsWith("a:");
    rung.forEach((at, k) => {
      if (!mine(k) || live.has(k)) return;
      // An arrival key is kept while the card is merely absent from a poll, and dropped only after it has been
      // gone ARRIVED_KEEP_MS. A card that was there is never "the same card in another wait".
      if (kind === "arrived") { if (now - at > ARRIVED_KEEP_MS) rung.delete(k); return; }
      const id = k.split("|")[0];
      // The card is here under a different wait, or has been gone a while.
      if (liveIds.has(id) || now - at > RUNG_KEEP_MS) rung.delete(k);
    });
    while (rung.size > RUNG_CAP) rung.delete(rung.keys().next().value);
  }

  // How long a card must be quiet before a ready alert. A headless test overrides it. A function declaration, because a
  // `const` under the return never runs.
  function quietMs() { return (typeof window !== "undefined" && window.__atriumReadyQuietMs) || 5000; }

  // How long a card has been quiet, in ms, from the `activity` changes heard on the event stream.
  function quietFor(i) {
    const at = Math.max(lastActive.get(bareId(i.task_id || i.id)) || 0, (held.get(rungKey("waiting", i)) || {}).at || 0);
    return Date.now() - at;
  }

  // The board heard something from this card. Any of it restarts the quiet.
  function activity(id) {
    if (id) lastActive.set(bareId(id), Date.now());
  }

  // Ms since this card was last heard doing anything, for a window that holds
  // its own card and so has no held entry to measure from. Infinity if never.
  function sinceActive(id) {
    const at = lastActive.get(bareId(id));
    return at ? Date.now() - at : Infinity;
  }

  function holdWaits(fresh, describe) {
    const now = Date.now();
    fresh.forEach(i => {
      const k = rungKey("waiting", i);
      if (held.has(k)) { held.get(k).item = i; return; }
      held.set(k, { item: i, at: now, timer: 0 });
    });
    settleWaits(describe);
  }

  // One timer per held wait. When it fires it announces every held wait that is quiet by then, as one alert, and puts
  // back the rest.
  function settleWaits(describe) {
    held.forEach((h, k) => {
      if (h.timer) return;
      h.describe = describe || h.describe;
      const left = Math.max(0, quietMs() - quietFor(h.item));
      h.timer = setTimeout(() => { h.timer = 0; fireWaits(); }, left);
    });
  }
  function fireWaits() {
    const due = [];
    let again = false;
    held.forEach((h, k) => {
      clearTimeout(h.timer);
      h.timer = 0;
      if (!liveWaits.has(k)) { held.delete(k); return; }
      if (quietFor(h.item) >= quietMs()) due.push([k, h]);
      else again = true;
    });
    due.forEach(([k]) => { held.delete(k); rung.set(k, Date.now()); });
    if (again) settleWaits();
    if (due.length) deliver("waiting", due.map(([, h]) => h.item), due[0][1].describe);
  }

  function deliver(kind, fresh, describe) {
    // Held briefly, so several agents finishing together are one alert. Zero, the default, means announce now.
    const holdMs = Math.round((Number(prefs.debounce) || 0) * 1000);
    if (holdMs <= 0) {
      announce(kind, fresh, describe);
      return;
    }
    // A later arrival extends the window, capped at three windows, or a steady trickle would postpone the alert
    // forever.
    const p = pending[kind] || (pending[kind] = { items: [], describe, since: Date.now(), timer: 0 });
    p.items = p.items.concat(fresh);
    p.describe = describe;
    clearTimeout(p.timer);
    const waited = Date.now() - p.since;
    p.timer = setTimeout(() => {
      pending[kind] = null;
      announce(kind, p.items, p.describe);
    }, Math.max(0, Math.min(holdMs, holdMs * 3 - waited)));
  }

  // Says one thing about a set of items that all arrived together.
  function announce(kind, fresh, describe) {
    // A card with its own window is that window's to announce: the sound and the toast as well as the notification.
    fresh = fresh.filter(i => !poppedOut(i.task_id || i.id));
    // A focused window showing the card says nothing about it, in every window. See `readySilenced`. Not logged,
    // because the bell counts what you did not see.
    if (kind === "waiting" || kind === "looksidle") {
      fresh = fresh.filter(i => {
        if (!readySilenced(i.task_id || i.id)) return true;
        return false;
      });
    }
    // A card an agent launched is logged and not said, because its launcher already hears. Dropped before `play` and
    // before the count in the title.
    fresh = fresh.filter(i => {
      if (!quietDoer(kind, i)) return true;
      const q = describe(i);
      recordToLog(q.title, q.body, kind === "permission" ? "perms" : kind === "pulls" ? "pulls" : "stack", "", i.task_id || i.id);
      return false;
    });
    if (!fresh.length) return;
    const d = describe(fresh[0]);
    // One card's own tone when there is exactly one. A pile has no single
    // agent to sound like, so it falls back to the board default.
    play(kind, fresh.length === 1 ? soundForAlert(fresh[0]) : "");
    // Several at once still says what they are, because a blocked agent and a finished one want different hurry.
    const title = fresh.length > 1
      ? `${fresh.length} ${{
        permission: "agents need permission",
        arrived: "new agents on the board",
        stuck: "launched agents are stuck",
        blocker: "launched agents are BLOCKED",
        looksidle: "agents look idle (no turn-end received)",
        pulls: "reviews are waiting on you",
      }[kind] || "agents are ready"}`
      : d.title;
    // A pile names who, since the count alone does not, and the names are the
    // reason to look now rather than in a minute.
    const body = fresh.length > 1 ? whoseNames(fresh) : d.body;
    // Buttons only make sense for a single named permission, not a pile.
    const actionable = kind === "permission" && fresh.length === 1 ? fresh[0].id : "";
    // One at a time gets its own notification. A summary of several replaces
    // whatever summary was there, which is what you want from a count.
    const subject = fresh.length === 1 ? fresh[0].id : "";
    // One call, which decides the form. Pending only for the two kinds that wait on somebody.
    notify(title, body, kind === "permission" ? "perms" : kind === "pulls" ? "pulls" : "stack", actionable, subject,
      fresh.length === 1 ? (fresh[0].task_id || fresh[0].id) : "",
      fresh.length === 1 ? iconForAlert(fresh[0]) : "", "",
      { pending: kind === "permission" || kind === "waiting" || kind === "blocker",
        kind: kind === "blocker" ? "blocker" : "", alert: kind,
        ready: kind === "waiting" || kind === "looksidle" });
  }
})();

// The names behind a count, trimmed so a notification stays one line.
function whoseNames(items) {
  const names = items.map(i => i.agent || i.display_title || "an agent");
  if (names.length <= 3) return names.join(", ");
  return `${names.slice(0, 3).join(", ")} and ${names.length - 3} more`;
}

// Whether an alert about this card is to be logged and not said: the gear's "don't notify me about subagents", on by
// default. A subagent is a card tagged `atrium:subagent`. A permission is never muted, because it blocks until a human
// answers.
function quietDoer(kind, item) {
  if (kind === "permission" || kind === "perm" || kind === "blocker") return false;
  if (alerting.get().quietDoers === false) return false;
  return isSubagent(item) && !(item.sound && item.sound !== "none");
}

// The permissions the board may say something about while board-wide auto is on. The hub (internal/link/autoapprove.go)
// answers a request after it is pending, so it is held back until it has been pending for a while.
const permSeen = new Map();
function autoGraceMs() { return (typeof window !== "undefined" && window.__atriumAutoGraceMs) || 3000; }
function permsToAnnounce(perms) {
  const now = Date.now();
  const live = new Set(perms.map(p => p.id));
  permSeen.forEach((_, id) => { if (!live.has(id)) permSeen.delete(id); });
  perms.forEach(p => { if (!permSeen.has(p.id)) permSeen.set(p.id, now); });
  if (typeof globalAuto === "undefined" || !globalAuto) return perms;
  const grace = autoGraceMs();
  const held = perms.filter(p => now - permSeen.get(p.id) < grace);
  if (held.length) {
    // Look again when the oldest held one comes due, so one that is still here rings then and not a poll later.
    const left = Math.min(...held.map(p => grace - (now - permSeen.get(p.id))));
    setTimeout(() => { if (typeof permsSoon === "function") permsSoon(); }, left + 50);
  }
  return perms.filter(p => !held.includes(p));
}

// What a request says it wants, for a line a person reads. A JSON payload shows its message, or its first field as
// `name: value`.
function permSays(command) {
  let s = String(command || "").trim();
  for (let depth = 0; depth < 3 && /^[{[]/.test(s); depth++) {
    let v;
    try { v = JSON.parse(s); } catch (e) { break; }
    if (v && typeof v === "object" && !Array.isArray(v)) {
      if (typeof v.message === "string") { s = v.message.trim(); continue; }
      const k = Object.keys(v).find(x => v[x] !== null && typeof v[x] !== "object");
      if (k === undefined) break;
      s = `${k}: ${v[k]}`;
    }
    break;
  }
  return s;
}
function permLine(p) { return `${p.tool}: ${permSays(p.command).slice(0, 120)}`; }

// A card's own tone, for an alert about exactly one card. The server gives a permission its card's tone. Empty means
// the board default.
function soundForAlert(item) { return item.sound || ""; }

// Desktop notifications. The icon has to be a raster image, so the mark is drawn to a canvas once and reused.
const notifIcons = {};
function iconDataURL(kind, mark) {
  kind = kind === "perm" ? "perm" : "atrium";
  // A card's own mark, drawn instead of the A, so the picture says which session. The field behind it carries the kind:
  // amber for blocked, dark for ready.
  mark = String(mark || "").trim();
  const key = kind + ":" + mark;
  if (notifIcons[key]) return notifIcons[key];
  const c = document.createElement("canvas");
  c.width = c.height = 128;
  const g = c.getContext("2d");
  g.fillStyle = "#0B1B2E";
  g.fillRect(0, 0, 128, 128);
  g.lineCap = "round";
  g.lineJoin = "round";

  if (mark) {
    if (kind === "perm") {
      g.fillStyle = "#FFC64D";
      g.fillRect(0, 0, 128, 128);
    }
    // Drawn, never inserted, so an icon can never be markup. Sized down when it is wider than one glyph, and measured,
    // because an emoji is several code units.
    g.fillStyle = kind === "perm" ? "#3A2600" : "#E6EDF6";
    g.textAlign = "center";
    g.textBaseline = "middle";
    let size = 92;
    g.font = `${size}px "Segoe UI Emoji", "Apple Color Emoji", "Noto Color Emoji", ` +
      `"Segoe UI", system-ui, sans-serif`;
    const wide = g.measureText(mark).width;
    if (wide > 104) {
      size = Math.max(28, Math.floor(size * 104 / wide));
      g.font = `${size}px "Segoe UI Emoji", "Apple Color Emoji", "Noto Color Emoji", ` +
        `"Segoe UI", system-ui, sans-serif`;
    }
    // Nudged down: text baselines sit optically high in a square this small.
    g.fillText(mark, 64, 70);
    notifIcons[key] = c.toDataURL("image/png");
    return notifIcons[key];
  }

  if (kind === "perm") {
    // An amber exclamation in a rounded square: something is blocked.
    g.fillStyle = "#FFC64D";
    g.beginPath();
    g.moveTo(64, 20);
    g.lineTo(108, 96);
    g.lineTo(20, 96);
    g.closePath();
    g.fill();
    g.strokeStyle = "#0B1B2E";
    g.lineWidth = 11;
    g.beginPath();
    g.moveTo(64, 50); g.lineTo(64, 74);
    g.stroke();
    g.beginPath();
    g.arc(64, 87, 5.5, 0, Math.PI * 2);
    g.fill();
  } else {
    // The A, from `drawAtriumA` in core.js, which is the same drawing the tab
    // wears. Shared rather than copied so the two can never disagree.
    drawAtriumA(g, 128);
  }
  notifIcons[key] = c.toDataURL("image/png");
  return notifIcons[key];
}

// A card's own mark, for an alert about exactly one card. The server gives a permission its card's mark.
function iconForAlert(item) { return (item && item.icon) || ""; }

// An uploaded picture, marked `img:`. Anything else in that field is a character to draw.
function iconIsImage(mark) { return String(mark || "").startsWith("img:"); }

// The URL of a card's uploaded icon. Served by the daemon, so the service worker can fetch it with no tab open.
function iconURLFor(taskID) { return `/v1/tasks/${taskID}/icon`; }

// The service worker is what makes buttons on a notification possible, and it works with no tab open. Without it
// notifications still appear, with no buttons.
let swReg = null;
if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js")
    .then(r => { swReg = r; return navigator.serviceWorker.ready; })
    .then(r => { swReg = r; })
    .catch(e => console.warn("no service worker, notifications lose their buttons:", e));
  // The worker asks the page to switch tabs when a notification is clicked.
  navigator.serviceWorker.addEventListener("message", e => {
    if (e.data && e.data.type === "goTo") {
      closeOpenDialogs().then(ok => {
        if (!ok) return;
        landOnAlert(e.data.taskFor || "", e.data.view || "", e.data.key || "");
        refresh();
      });
    }
  });
}

// `retireBy` is the pending item it goes with, empty for one nothing answers. `opts` is a growler's: its own tag,
// sticky, the subject to retire it by, and a callback handed the notification when this page made it.
function showNotification(title, body, goTo, permId, subject, mark, taskFor, retireBy, opts) {
  if (!("Notification" in window) || Notification.permission !== "granted") return null;
  opts = opts || {};
  const expiry = Number(alerting.get().expiry) || 0;
  // Sticky means Windows never takes it down by itself. That is right for a
  // blocked agent and wrong forever, so an expiry overrides it.
  const sticky = opts.sticky || (goTo === "perms" && expiry === 0);

  // One tag per subject, because a shared tag replaces the notification already on screen. A summary of several has
  // none, so those do replace each other.
  const tag = opts.tag || (goTo === "perms" ? "atrium-perm" : "atrium") + (subject ? ":" + subject : "");

  // An uploaded picture is used as it is, and a glyph is drawn. A picture cannot carry the kind of alert, so the words
  // do.
  const art = iconIsImage(mark) && taskFor
    ? iconURLFor(taskFor)
    : iconDataURL(goTo === "perms" ? "perm" : "atrium", mark);

  // With a worker, the notification gets approve and block buttons and can
  // outlive the page. Without one, fall back to a plain notification.
  if (swReg && swReg.active) {
    swReg.active.postMessage({
      type: "notify", title, body: body || "",
      icon: art,
      tag,
      sticky, expireMs: opts.sticky ? 0 : expiry * 1000, goTo, permId: permId || "",
      // What this is about, so it can be taken down once that is answered.
      subject: opts.retire || retireBy || permId || "",
      // Where a click on the body lands. See `landOnAlert`.
      taskFor: taskFor || "", key: retireBy || permId || "",
      // The card's readable path, empty when it has neither alias nor handle. The worker matches a window on it.
      path: taskFor ? cardUrlPath(cardList().find(t => sameCard(t.id, taskFor)) || (typeof soloTask !== "undefined" && soloTask && sameCard(soloTask.id, taskFor) ? soloTask : null)) : "",
      origin: location.origin
    });
    return null;
  }

  const n = new Notification(title, {
    body: body || "",
    icon: art,
    badge: art,
    tag,
    renotify: true,
    // A blocked agent is not something to miss, so that one stays on screen.
    requireInteraction: sticky,
    // We play our own tone, and Windows adding a second one is jarring.
    silent: true
  });
  n.onclick = async () => {
    window.focus();
    // Same reason as the toast: arriving at a tab that is hidden behind a
    // dialog you opened before the notification fired is not arriving.
    if (!await closeOpenDialogs()) return;
    n.close();
    landOnAlert(taskFor || "", goTo || "", retireBy || permId || "");
  };
  if (expiry > 0 && !opts.sticky) setTimeout(() => n.close(), expiry * 1000);
  if (opts.onShown) opts.onShown(n);
  return n;
}

