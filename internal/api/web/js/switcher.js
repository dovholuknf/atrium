// ── the switcher ────────────────────────────────────────────────────────────
//
// The session list answers "what is there". This answers "go there now": one
// key, type a few letters, Enter. It works on the board and inside a
// popped-out window, which is the half that is not obvious and is most of the
// code below.
//
// THE KEY IS THE WHOLE DESIGN RISK, so it is a setting before it is anything
// else.
//
// A browser keeps a handful of accelerators for itself and every browser keeps
// a different handful. Asking to keep one is sometimes granted and sometimes
// refused SILENTLY, which is the worst possible shape: the feature works on
// the machine it was built on and does nothing anywhere else, with no error
// anywhere to say so.
//
// `ctrl-shift-k` is the default because it is free in Chrome, Edge and Brave,
// and because a TERMINAL does not use it either, which is the other half of
// the question and the half `ctrl-k` fails: ctrl-k is readline's kill-line,
// and taking it would quietly break a keystroke every session has. Firefox
// takes ctrl-shift-k for its Web Console and will not give it back, so Firefox
// rebinds, and the settings field says so rather than leaving somebody to
// discover it.
//
// And when the browser takes it anyway, atrium says so. See `swWatchForTheft`.
// On a mac cmd never reaches a terminal, so cmd-k is free there and ctrl-shift-k is not needed.
const SWITCH_KEY_DEFAULT = /Mac|iPhone|iPad/.test(navigator.platform || "") ? "meta+KeyK" : "ctrl+shift+KeyK";
const SWITCH_KEY_STORE = "atrium.switchkey";
const SWITCH_RECENT_STORE = "atrium.switch.recent";
// How many of the last few to offer before anything is typed. Enough that the
// two or three sessions being worked between are all there, short enough that
// the list is still read at a glance rather than searched.
const SWITCH_RECENT_KEEP = 8;
// Dead cards drawn under the live ones, so one typed letter on a board of hundreds stays a short list.
const SWITCH_DEAD_KEEP = 20;

// Keys no browser hands over, whatever the page asks. Refused at the point of
// binding rather than accepted and then found not to work, which is the exact
// failure this whole setting exists to avoid.
const SWITCH_KEY_TAKEN = [
  "ctrl+KeyT", "ctrl+KeyN", "ctrl+KeyW", "ctrl+KeyQ",
  "ctrl+shift+KeyT", "ctrl+shift+KeyN", "ctrl+shift+KeyW",
  "meta+KeyT", "meta+KeyN", "meta+KeyW", "meta+KeyQ"
];

// In THIS browser, and that is the point. Which key is free is a fact about
// the browser, so a value synced from the desktop would arrive wrong on the
// laptop running something else. Same reasoning as the terminal list's width.
function switchKey() {
  try { return localStorage.getItem(SWITCH_KEY_STORE) || SWITCH_KEY_DEFAULT; }
  catch (e) { return SWITCH_KEY_DEFAULT; }
}

// A keystroke as a comparable string, built from `e.code` and NOT `e.key`.
//
// `code` is the physical key, so a binding stays where it was put on a layout
// that moves the letters, and it does not change under shift: `e.key` for
// ctrl-shift-k is `K`, which would have to be special-cased against the same
// combination without shift.
//
// Empty for a bare modifier, which is what makes the capture field wait rather
// than binding `ctrl` the instant it is held down.
function comboOf(e) {
  const code = e.code || "";
  if (!code || /^(Control|Shift|Alt|Meta|OS)/.test(code)) return "";
  const mods = [];
  if (e.ctrlKey) mods.push("ctrl");
  if (e.altKey) mods.push("alt");
  if (e.metaKey) mods.push("meta");
  if (e.shiftKey) mods.push("shift");
  mods.push(code);
  return mods.join("+");
}

// What that string is called out loud. `KeyK` is a fine thing to store and a
// terrible thing to show somebody.
const COMBO_NAMES = {
  Slash: "/", Backquote: "`", Semicolon: ";", Comma: ",", Period: ".",
  BracketLeft: "[", BracketRight: "]", Quote: "'", Backslash: "\\",
  Space: "space", Enter: "enter", Escape: "esc", meta: "cmd"
};
function comboName(c) {
  return String(c || "").split("+").map(p =>
    COMBO_NAMES[p] || p.replace(/^Key/, "").replace(/^Digit/, "")
      .replace(/^Numpad/, "num ").replace(/^Arrow/, "").toLowerCase()
  ).join("-");
}

// THE HOTKEY, IN THE CAPTURE PHASE, AND IT STOPS THERE.
//
// Both calls are load-bearing and they answer different things.
// `preventDefault` is aimed at the browser. `stopPropagation` is aimed at
// xterm, which listens on its own textarea, so a listener that let the event
// through would open the switcher AND send a control character to whatever the
// runner was doing. Capture on `window` runs before either of them.
addEventListener("keydown", e => {
  // The settings field is listening for a keystroke to BIND. Opening the
  // switcher on the way past would be the feature fighting its own
  // configuration.
  if (swCapturing) return;
  if (comboOf(e) !== switchKey() || !flagOn("switcher")) return;
  e.preventDefault();
  e.stopPropagation();
  toggleSwitcher();
}, true);

// What the list is drawn from, and what is drawn right now. Held rather than
// re-derived so the arrow keys and Enter agree with what is on the screen even
// if a poll lands between the two.
let swTasks = [], swRows = [], swQuery = "", swSel = 0;
// Archived cards matching what is typed, read from `/v1/history`: the card map holds no archived card.
let swGone = [], swGoneSeq = 0, swGoneTimer = 0;
let swCapturing = false, swSaidTaken = "";
// Whether the list has ever been answered. Only the empty state reads it, and
// only so the first open in a window says "looking" rather than announcing
// there is nothing to go to a few milliseconds before there is.
let swLoaded = false;

function switcherDlg() { return document.getElementById("switcher"); }

// The field on show: the query, or the worktree name on the name step.
function swField() { return document.getElementById(repoNaming ? "sw-nm" : "sw-q"); }

// Whether closing would lose something typed. A name step still on its default has lost nothing.
function swDirty() {
  const v = swField().value.trim();
  return repoNaming ? v !== repoWorkBranch().slice("claude/".length) : v !== "";
}

function toggleSwitcher() {
  const dlg = switcherDlg();
  if (!dlg) return;
  if (dlg.open) { dlg.close(); return; }
  openSwitcher();
}

// THE SAME BAR OPENS A LINK. A URL typed or pasted here puts "open <kind> <name>" at the top (js/quickpaste.js), so
// there is one key and one box for going somewhere. `opts.link` is a bar opened to open one (ctrl-alt-r, the link
// button): the field says so, and `opts.url` is a link it opens on.
async function openSwitcher(opts) {
  const dlg = switcherDlg();
  if (!dlg) return;
  const link = !!(opts && opts.link);
  const url = (opts && opts.url) || "";
  swQuery = url;
  swSel = 0;
  const q = document.getElementById("sw-q");
  q.value = url;
  q.placeholder = link ? "paste a link to open, or type to find a session"
    : "go to a session, or paste a link: name, directory, tag or url";
  document.getElementById("sw-key").textContent = comboName(switchKey());
  // Painted from the card map (js/cards.js), which the event stream keeps
  // current, so the list is there in the frame the dialog opens. Only a board
  // that has never read its cards waits on the one read below.
  if (cardsLoaded) { swTasks = cardList(); swLoaded = true; }
  // Painted from what was last fetched, THEN again when the fresh answer
  // lands. The whole promise here is key, letters, Enter, and a list that
  // appears after a round trip is a list you have already typed into.
  paintSwitcher();
  dlg.showModal();
  q.focus();
  if (url) q.select();
  swWatchForTheft();
  let all = null;
  try { all = await boardCards(); } catch (e) {}
  if (all) { swTasks = all; swLoaded = true; }
  swFindGone();
  if (dlg.open) paintSwitcher();
}

function closeSwitcher() {
  const dlg = switcherDlg();
  if (dlg && dlg.open) dlg.close();
}

// A KEY THE BROWSER TOOK ANYWAY, DETECTED RATHER THAN GUESSED.
//
// `preventDefault` returning normally proves nothing: a browser that ignores
// it does so without a word. What it cannot hide is where the focus went. Every
// accelerator that costs us this keystroke moves focus out of the document, to
// an address bar, a search field or a devtools panel, so a document that has
// stopped being focused a moment after opening a modal it just focused an
// input inside means the keystroke was delivered twice.
//
// Said once per binding per session, because the answer does not change until
// the binding does, and the fix is one field away.
function swWatchForTheft() {
  const combo = switchKey();
  setTimeout(() => {
    if (document.hasFocus() || swSaidTaken === combo) return;
    swSaidTaken = combo;
    toast("your browser also took " + comboName(combo),
      "the switcher is open and your typing is going somewhere else. " +
      "pick another key in settings, under the board.");
  }, 250);
}

// Ranked, not just filtered.
//
// Every term has to match something or the card is out, which is what makes
// typing more letters narrow rather than widen. Where it matched decides the
// order: the name is what people mean, the tag is what they filed it under,
// and the directory is the long one that matches too easily. A subsequence is
// the last resort and only within the title or within the label, never across both, so `atsw` still finds `atrium:switcher` without letting a
// scattering of letters outrank a real word.
function swScore(t, q) {
  const terms = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return 0;
  const title = String(t.display_title || t.title || "").toLowerCase();
  const label = String(terminalLabel(t) || "").toLowerCase();
  const name = (title + " " + label).trim();
  const dir = String(t.worktree || "").toLowerCase().replace(/\\/g, "/");
  const tags = (t.tags || []).join(" ").toLowerCase();
  const other = [t.runner, t.branch, t.room].join(" ").toLowerCase();
  let total = 0;
  for (const term of terms) {
    let s = -1;
    const at = name.indexOf(term);
    if (at === 0) s = 100;
    else if (at > 0) s = 70;
    else if (tags.includes(term)) s = 50;
    else if (dir.includes(term)) s = 40;
    else if (other.includes(term)) s = 30;
    else if (swFuzzy(title, term) || swFuzzy(label, term)) s = 10;
    if (s < 0) return -1;
    total += s;
  }
  return total;
}

// Whether every term is a real substring of the card's title, label, tags or directory, with no scattering of letters
// involved. Once one card matches like that, the cards that only match as a subsequence are noise, so they are dropped.
function swReal(t, q) {
  const terms = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return false;
  const hay = [t.display_title, t.title, terminalLabel(t), (t.tags || []).join(" "), String(t.worktree || "").replace(/\\/g, "/"), t.runner, t.branch, t.room]
    .join(" ").toLowerCase();
  return terms.every(term => hay.includes(term));
}

// The title with what was typed marked, so a row says why it matched.
function swHighlight(text, q) {
  const terms = q.toLowerCase().split(/\s+/).filter(Boolean);
  const low = text.toLowerCase();
  const on = new Array(text.length).fill(false);
  terms.forEach(term => {
    const at = low.indexOf(term);
    if (at >= 0) for (let i = at; i < at + term.length; i++) on[i] = true;
  });
  let out = "";
  for (let i = 0; i < text.length;) {
    let j = i;
    while (j < text.length && on[j] === on[i]) j++;
    const part = esc(text.slice(i, j));
    out += on[i] ? `<mark class="swhit">${part}</mark>` : part;
    i = j;
  }
  return out;
}

// The enabled runners whose name holds every term. Only when something is typed: with nothing typed the list is places to go.
function swRunnerRows(q) {
  const terms = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length || typeof allHarnesses === "undefined") return [];
  return allHarnesses.filter(h => {
    const hay = (String(h.label || "") + " " + h.id).toLowerCase();
    return h.enabled && terms.every(term => hay.includes(term));
  }).map(h => ({ harness: h.id, label: h.label || h.id }));
}

// A scattered match is for abbreviations like `atsw`. A long term or one with a separator is a name typed in full, and
// letters scattered across an unrelated title are not what it asked for.
function swFuzzy(hay, needle) {
  return needle.length <= 6 && !/[-_./:]/.test(needle) && swSubseq(hay, needle);
}

function swSubseq(hay, needle) {
  let i = 0;
  for (const ch of hay) {
    if (ch === needle[i]) i++;
    if (i >= needle.length) return true;
  }
  return i >= needle.length;
}

// Which card this window is already showing, so it can say so rather than
// offering you a trip to where you are.
function swHere() {
  return termOnly() ? soloID : (termTask ? termTask.id : "");
}

function swRecent() {
  try {
    const v = JSON.parse(localStorage.getItem(SWITCH_RECENT_STORE) || "[]");
    return Array.isArray(v) ? v : [];
  } catch (e) { return []; }
}

function swRemember(id) {
  const list = swRecent().filter(x => x !== id);
  list.unshift(id);
  try {
    localStorage.setItem(SWITCH_RECENT_STORE, JSON.stringify(list.slice(0, SWITCH_RECENT_KEEP)));
  } catch (e) {}
}

// With something typed a name match first, then live or recent before archived, newest first, the score only breaking
// ties, and no cap on the dead. Otherwise live before dead, then
// most recently active first, the same order the session list uses. Most recently switched to, then waiting on a human, only break exact ties.
function switcherRows() {
  const recent = swRecent();
  const here = swHere();
  const scored = [];
  const terms = swQuery.toLowerCase().split(/\s+/).filter(Boolean);
  // A card with nothing running is listed only once something is typed, unless a failure killed it: that one is
  // somewhere to go back to.
  const known = new Set(swTasks.map(t => bareId(t.id)));
  const pool = swQuery ? swTasks.concat(swGone.filter(t => !known.has(bareId(t.id))))
    : swTasks.filter(t => t.supervised || t.revive);
  pool.forEach(t => {
    const s = swScore(t, swQuery);
    if (s < 0) return;
    const r = recent.indexOf(t.id);
    const name = (String(t.display_title || t.title || "") + " " + String(terminalLabel(t) || "")).toLowerCase();
    const old = !t.supervised && t.status !== "paused" && cardIdleSeconds(t, Date.now()) > 86400;
    scored.push({ t, s, r: r < 0 ? recent.length + 1 : r, real: !swQuery || swReal(t, swQuery), dead: !t.supervised,
      named: terms.every(term => name.includes(term)), old });
  });
  // A real match anywhere means the subsequence-only ones are not wanted. With no real match they are all there is.
  if (scored.some(x => x.real)) for (let i = scored.length - 1; i >= 0; i--) if (!scored[i].real) scored.splice(i, 1);
  scored.sort((a, b) => {
    if (swQuery && a.named !== b.named) return a.named ? -1 : 1;
    if (swQuery && a.old !== b.old) return a.old ? 1 : -1;
    if (!swQuery && a.dead !== b.dead) return a.dead ? 1 : -1;
    const act = cardActivityCmp(a.t, b.t);
    if (act) return act;
    if (swQuery && b.s !== a.s) return b.s - a.s;
    if (a.r !== b.r) return a.r - b.r;
    return (isWaiting(b.t) ? 1 : 0) - (isWaiting(a.t) ? 1 : 0);
  });
  // Where you already are, last. It is still listed, because a switcher that
  // hides a session makes you wonder whether it is gone.
  scored.sort((a, b) => (a.t.id === here ? 1 : 0) - (b.t.id === here ? 1 : 0));
  if (swQuery) return scored.map(x => x.t);
  const live = scored.filter(x => !x.dead).length;
  return scored.slice(0, live + SWITCH_DEAD_KEEP).map(x => x.t);
}

// The archived cards matching the longest typed term, read once typing pauses. `switcherRows` filters on every term.
function swFindGone() {
  clearTimeout(swGoneTimer);
  const seq = ++swGoneSeq;
  const term = swQuery.split(/\s+/).sort((a, b) => b.length - a.length)[0] || "";
  if (!term || swLinkOf(swQuery)) { swGone = []; return; }
  swGoneTimer = setTimeout(async () => {
    let res = null;
    try { res = await api("/v1/history?limit=100&q=" + encodeURIComponent(term)); } catch (e) {}
    if (seq !== swGoneSeq || !res) return;
    swGone = (res.tasks || []).filter(t => t.archived_at);
    const dlg = switcherDlg();
    if (dlg && dlg.open) paintSwitcher();
  }, 150);
}

// A link in the field. It is the first row, so Enter on a pasted link opens it, and it is not a session.
function swLinkOf(q) { return typeof QUICKPASTE_URL !== "undefined" && QUICKPASTE_URL.test(q) ? q : ""; }

// Drawn open or shut: a read that lands as the bar closes is there when it opens again.
function swRepaint() {
  if (switcherDlg()) paintSwitcher();
}

// Set the field and the query together, so what is drawn and what Enter does cannot disagree.
function swSetQuery(text) {
  document.getElementById("sw-q").value = text;
  swQuery = text.trim();
  swSel = 0;
  swFindGone();
  paintSwitcher();
}

function paintSwitcher() {
  const host = document.getElementById("sw-list");
  if (!host) return;
  if (repoNaming) { repoNamePaint(host); return; }
  const link = swLinkOf(swQuery);
  const rows = switcherRows();
  // Every killed card, not only the ones drawn: SWITCH_DEAD_KEEP cuts the list and revive all must not.
  const killed = swTasks.filter(t => !t.supervised && t.revive);
  const at = rows.findIndex(t => !t.supervised && t.revive);
  if (at >= 0) rows.splice(at, 0, { reviveAll: killed.map(t => t.id) });
  swRows = (link ? [{ link }] : []).concat(rows, swRunnerRows(swQuery));
  if (swSel >= swRows.length) swSel = Math.max(0, swRows.length - 1);
  setHTML(host, swRows.length
    ? swRows.map((t, i) => {
      if (t.link) {
        const r = quickPasteRow(t.link);
        return `
      <div class="swrow swopen ${r.card !== undefined ? "swcard " : ""}${i === swSel ? "on" : ""} ${r.warn ? "warn" : ""} ${r.seen ? "seen" : ""}"
        id="sw-open" data-link="${esc(t.link)}" data-kind="${esc(r.kind)}"${r.card !== undefined ? ` data-card="${esc(r.card)}"` : ""}>${r.html}</div>`;
      }
      if (t.reviveAll) {
        return `
      <div class="swrow swrevive ${i === swSel ? "on" : ""}" data-revive="1">
        <span class="swname">revive all ${t.reviveAll.length}</span>
        <span class="swdir">killed by a reboot, a crash or a lost link, not closed by anybody</span>
      </div>`;
      }
      if (t.harness) {
        return `
      <div class="swrow ${i === swSel ? "on" : ""}" data-harness="${esc(t.harness)}">
        ${runnerMark(t.harness)}
        <span class="swname">${swHighlight(t.label, swQuery)}</span>
        <span class="swdir">new agent</span>
      </div>`;
      }
      return `<div class="swrow swcard ${i === swSel ? "on" : ""}" data-id="${esc(t.id)}">${termRow(t, false, false, null, true)}</div>`;
    }).join("")
    : `<div class="empty">${swQuery ? "nothing matches that"
        : (swLoaded ? "no sessions to go to" : "looking&hellip;")}</div>`);
  host.querySelectorAll(".swcard[data-id] .tname").forEach(el => { el.innerHTML = swHighlight(el.textContent, swQuery); });
  // The id travels in a data attribute and comes back through the DOM, never
  // through an inline handler. The house rule, and it costs nothing here.
  const cardRow = host.querySelector(".swopen.swcard .tstack");
  if (cardRow) {
    let path = cardRow.querySelector(".tpath");
    if (!path) cardRow.insertAdjacentHTML("beforeend", `<span class="tpath"></span>`), path = cardRow.querySelector(".tpath");
    path.textContent = host.querySelector(".swopen.swcard").dataset.card;
  }
  host.querySelectorAll(".swrow").forEach(el => {
    el.onclick = e => el.dataset.revive ? swReviveAll()
      : el.dataset.link ? quickPasteGo(el.dataset.link, e.shiftKey)
      : el.dataset.harness ? swLaunch(el.dataset.harness) : switchTo(el.dataset.id);
  });
  const on = host.querySelector(".swrow.on");
  if (on) on.scrollIntoView({ block: "nearest" });
}

// Every card a failure killed, resumed on its own room. One that fails is reported and the rest still go.
async function swReviveAll() {
  const row = swRows.find(t => t.reviveAll);
  if (!row) return;
  closeSwitcher();
  const failed = [];
  for (const id of row.reviveAll) {
    try { await api(`/v1/tasks/${encodeURIComponent(id)}/resume`, { method: "POST" }); }
    catch (e) { failed.push(id); }
  }
  if (failed.length) toast("could not revive " + failed.length + " of " + row.reviveAll.length, failed.join(", "));
  else toast("revived " + row.reviveAll.length, "each card resumes its conversation on its own room.");
}

function swLaunch(harness) {
  closeSwitcher();
  openLaunch(harness);
}

function swMove(d) {
  if (!swRows.length) return;
  swSel = (swSel + d + swRows.length) % swRows.length;
  paintSwitcher();
}

// Going there, from either kind of window.
//
// The board attaches in its pane, and `attachTask` already knows the one case
// that is not that: a card in a window of its own is raised instead, because
// two views on one terminal is the thing nothing arbitrates. A popped-out
// window has no pane to attach in, so it MOVES. See `soloSwitch`.
async function switchTo(id) {
  if (!id) return;
  const row = swRows.find(t => t.id === id);
  // A dead card lands the way an alert does: on its card, to resume or to read, never a fresh launch.
  if (row && !row.supervised) { closeSwitcher(); landOnAlert(id, "", ""); return; }
  swRemember(id);
  closeSwitcher();
  if (termOnly()) await soloSwitch(id);
  else await attachTask(id);
  // Back to the terminal, or the next thing typed goes into a box that is no
  // longer there. Same reason as `closeFind`.
  if (term) term.focus();
}

// A POPPED-OUT WINDOW CHANGING WHICH CARD IT IS.
//
// Four things move together and leaving any one of them behind is a bug that
// looks like something else entirely:
//
// - **The claim.** The old one is RELEASED and the new one made. Skip the
//   release and the board goes on believing a card is popped out in a window
//   that has moved on, refusing to attach to it and "raising" a window showing
//   something else. Claims are fifteen second heartbeats, so it heals itself,
//   which is worse rather than better: the symptom is a flicker somebody
//   diagnoses as anything but this.
// - **The window's NAME.** It is `atrium-term-<id>`, and the board finds a
//   window it did not open by that name. Leave it and `reopenByName` finds
//   nothing, so the board opens a SECOND window on a card this one is holding.
// - **The address.** The card's readable path, or `#term=<id>` for a card with
//   no name, is how this window resolves its card on load, and it reloads itself whenever the daemon serves a new build.
//   `replaceState` rather than assigning to the hash, so the back button does
//   not walk a window through cards it used to be showing.
// - **What is being alerted about.** The mark in the title bar and the two
//   booleans behind it belong to the old card. `null` again rather than
//   `false`, so arriving at a session that has been waiting for an hour is
//   silent, exactly as opening a window on it is.
async function soloSwitch(id) {
  if (!id || sameCard(id, soloID)) return;
  // The same refusal the board makes, for the same reason, and it can be made
  // here now because a solo window keeps the other windows' claims.
  if (poppedOut(id)) {
    toast("that one has a window already",
      "atrium will not put two views on one terminal. go to that window instead.");
    return;
  }
  let task;
  try { task = await api("/v1/tasks/" + encodeURIComponent(id)); }
  catch (e) { toast("could not go there", e.message); return; }

  const was = soloID;
  soloID = id;
  soloTask = task;
  // A window that gave its card away is a viewer again the moment it is given
  // another one. Leaving this set would keep the heartbeat and the watchdog off
  // for the new card, so the board would never learn this window holds it.
  soloYielded = false;
  soloMark = "";
  soloKnown = { perm: null, ready: null };
  // The readable path when the card has one, and the fragment when it has neither an alias nor a handle.
  const path = cardUrlPath(task, swTasks);
  history.replaceState(null, "", path || "/#term=" + encodeURIComponent(id));
  cardUrlNote(path, task);
  window.name = "atrium-term-" + bareId(id);
  if (soloBus) {
    soloBus.postMessage({ type: "solo-release", task: was });
    soloClaim(id);
  }
  paintSoloTitle();
  openTerm(task);
}

// The field, and the three keys that drive it. Nothing here needs a mouse.
(function wireSwitcher() {
  const q = document.getElementById("sw-q");
  if (!q) return;
  q.addEventListener("input", e => {
    swQuery = e.target.value.trim();
    // Back to the top on every edit. Keeping the selection where it was means
    // the highlighted row jumps to whatever is now in that position, which is
    // a different session and one keystroke from being opened.
    swSel = 0;
    swFindGone();
    // A link is read as it is typed or pasted, so Enter has the answer already.
    const link = swLinkOf(swQuery);
    if (link) quickPasteWatch(link, e.inputType === "insertFromPaste");
    paintSwitcher();
  });
  const keys = e => {
    if (e.key === "ArrowDown") { e.preventDefault(); swMove(1); }
    else if (e.key === "ArrowUp") { e.preventDefault(); swMove(-1); }
    else if (e.key === "Enter") {
      e.preventDefault();
      const t = swRows[swSel];
      // Shift-Enter on a link stops at the launch dialog. On a session it is Enter.
      if (t && t.reviveAll) swReviveAll();
      else if (t && t.link) quickPasteGo(t.link, e.shiftKey);
      else if (t && t.harness) swLaunch(t.harness);
      else if (t) switchTo(t.id);
    }
    // Escape is the dialog's own and needs nothing here.
  };
  q.addEventListener("keydown", keys);
  // A click on the dialog's own text takes focus out of the box, and the keys still pick.
  document.addEventListener("keydown", e => {
    const dlg = switcherDlg();
    if (!dlg || !dlg.open || repoNaming || e.target === q || !/^(ArrowDown|ArrowUp|Enter)$/.test(e.key)) return;
    if (e.target.closest && e.target.closest("input, textarea, select, button, a, [contenteditable]")) return;
    q.focus();
    keys(e);
  });
})();

// ── binding it to something else ────────────────────────────────────────────

function paintSwitchKey() {
  const b = document.getElementById("s-switchkey");
  if (!b) return;
  b.textContent = comboName(switchKey());
  b.dataset.tip = "click, then press the keys you want";
}

// The key is read on every keydown, so another window's choice already works here. Only the row's label is stale.
prefLive(SWITCH_KEY_STORE, () => { swSaidTaken = ""; paintSwitchKey(); });

// Bound by PRESSING it, not by picking it off a list. The question is whether
// this browser lets that combination through, and the only thing that answers
// it is the combination, in this browser, now.
function captureSwitchKey(btn) {
  if (swCapturing) return;
  swCapturing = true;
  btn.textContent = "press the keys…";
  const stop = () => {
    swCapturing = false;
    removeEventListener("keydown", onKey, true);
    paintSwitchKey();
  };
  const onKey = e => {
    if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); stop(); return; }
    const combo = comboOf(e);
    // A modifier on its own. Still waiting, rather than binding `ctrl` the
    // moment it goes down.
    if (!combo) return;
    e.preventDefault();
    e.stopPropagation();
    if (!(e.ctrlKey || e.altKey || e.metaKey)) {
      toast("that needs a modifier",
        "a bare key would open the switcher while you were typing into a session.");
      stop();
      return;
    }
    if (SWITCH_KEY_TAKEN.includes(combo)) {
      toast("no browser gives that one up",
        comboName(combo) + " opens a tab or closes a window whatever this page asks. " +
        "the switcher would never see it.");
      stop();
      return;
    }
    try { localStorage.setItem(SWITCH_KEY_STORE, combo); } catch (err) {}
    swSaidTaken = "";
    stop();
    toast("the switcher opens on " + comboName(combo), "in this browser");
  };
  addEventListener("keydown", onKey, true);
}

function resetSwitchKey() {
  try { localStorage.removeItem(SWITCH_KEY_STORE); } catch (e) {}
  swSaidTaken = "";
  paintSwitchKey();
  toast("back to " + comboName(SWITCH_KEY_DEFAULT), "chrome, edge and brave leave it alone");
}

