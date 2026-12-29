// Attaching to a runner atrium owns. Bytes arrive as binary frames and go straight to xterm. What is sent back is JSON.
let term = null, termFit = null, termSock = null, termTask = null;
// The keystroke listener, held so a reconnect can replace it rather than stack
// another one on top. See `connectTerm`.
let termData = null;
// Whether this `term` has already had a replay. The daemon replays the whole scrollback on every attach, and a
// reconnect reuses the terminal, so it is reset first or the history is there twice.
let termReplayed = false;

// The page that was cleared is kept. xterm answers erase-display by blanking the rows in place, so they never reach the
// scrollback. They are pushed there first.
function keepPage(t, restore) {
  const buf = t.buffer.active;
  if (buf.type !== "normal") return;
  const core = t._core, ih = core && core._inputHandler, b = ih && ih._activeBuffer;
  if (!b || !ih.lineFeed || b.scrollTop !== 0 || b.scrollBottom !== t.rows - 1) return;
  let last = -1;
  const rows = [];
  for (let i = 0; i < t.rows; i++) {
    const line = buf.getLine(buf.baseY + i);
    rows.push(line ? line.translateToString(true) : "");
    if (rows[i].trim()) last = i;
  }
  if (last < 0) return;
  const sig = rows.slice(0, last + 1).join("\n");
  if (sig === t._atriumPushed) return true;
  // The rows kept belong to the page they were taken from: a reset that clears `_atriumPushed` drops them.
  const lastRows = t._atriumRowsOf === t._atriumPushed ? t._atriumRows : null;
  t._atriumPushed = sig;
  // Rows still showing what the last push filed are blanked in the copy that is pushed, or they would be in history
  // twice.
  if (!t._atriumScrollHook) {
    t._atriumScrollHook = true;
    t.onScroll(() => { if (!t._atriumPushing) t._atriumRows = null; });
  }
  const stale = lastRows;
  t._atriumRows = rows;
  t._atriumRowsOf = sig;
  let upto = last;
  if (stale) while (upto >= 0 && (!rows[upto].trim() || rows[upto] === stale[upto])) upto--;
  if (upto < 0) return true;
  const saved = restore ? [] : null;
  if (saved) for (let i = 0; i < t.rows; i++) saved.push(b.lines.get(b.ybase + i).clone());
  const y = b.y;
  b.y = t.rows - 1;
  t._atriumPushing = true;
  for (let i = 0; i <= upto; i++) ih.lineFeed();
  t._atriumPushing = false;
  b.y = y;
  if (saved) for (let i = 0; i < t.rows; i++) b.lines.get(b.ybase + i).copyFrom(saved[i]);
  return true;
}

// Runner capabilities arrive in the first attach message. Reset per socket
// so reconnects cannot reuse another session's capabilities. See attachCaps.
let termCaps = {};

// Consume only text messages that parse as JSON with t=caps. Return false
// for other messages. Runner output arrives as binary and bypasses this path.
function takeTermCaps(data) {
  if (!data || data[0] !== "{") return false;
  let msg;
  try { msg = JSON.parse(data); } catch (e) { return false; }
  if (!msg || msg.t !== "caps") return false;
  termCaps = msg;
  return true;
}

// The pty's width, which is not always this window's. The pty follows the widest attached viewer (`runner.setViewport`
// in internal/daemon/supervisor.go), and a narrower window scrolls sideways.
let termPtyCols = 0;
let termFitCols = 0;
let termPtyRows = 0;
let termFitRows = 0;

function takeTermSize(data) {
  if (!data || data[0] !== "{") return false;
  let msg;
  try { msg = JSON.parse(data); } catch (e) { return false; }
  if (!msg || msg.t !== "size") return false;
  termPtyCols = Number(msg.cols) || 0;
  termPtyRows = Number(msg.rows) || 0;
  applyPtySize();
  // A pty shorter than this pane leaves blank rows under the last line, and a focused window's size is the one it takes.
  if (termPtyRows > 0 && termFitRows > 0 && termPtyRows < termFitRows) sendFocus();
  return true;
}

// When the daemon said it was going down. A timestamp, because the announcement has to expire.
let restartAt = 0;
const restartWindow = 5 * 60 * 1000;

function armRestart(why) {
  restartAt = Date.now();
  // Broadcast, so a popped-out window learns it from the board even if its own
  // stream is the one that drops first.
  try { soloBus && soloBus.postMessage({ type: "going-down" }); } catch (e) {}
  if (term) {
    term.write("\r\n\x1b[38;5;244m[atrium] atrium is restarting" +
      (why ? ": " + why : "") + "\x1b[0m\r\n");
  }
  // An announcement landing after the socket is back must not raise a spinner nothing will clear.
  if (!termSock || termSock.readyState !== 1) termWait("atrium is restarting. reconnecting to " + waitName(termTask) + "…");
}

// Whether a restart was announced recently enough to explain what just
// happened.
function restartComing() {
  return restartAt > 0 && Date.now() - restartAt < restartWindow;
}

// One session asked to restart from the cog. The close that follows is expected, so the pane waits for the card.
let sessionRestartCard = "", sessionRestartAt = 0;
const sessionRestartWindow = 90 * 1000;

function armSessionRestart(card) {
  sessionRestartCard = card || "";
  sessionRestartAt = Date.now();
}

function clearSessionRestart(card) {
  if (card && sessionRestartCard !== card) return;
  sessionRestartCard = "";
  sessionRestartAt = 0;
}

function sessionRestartComing(card) {
  return !!card && sessionRestartCard === card && sessionRestartAt > 0 &&
    Date.now() - sessionRestartAt < sessionRestartWindow;
}

// Why the last attach ended, read off the close frame: `restarting`, `shell closed` or `runner exited` (`whyClosed` in
// the daemon). It decides whether the pane waits.
let endedCard = "", endedWhy = "", endedAt = 0;
const endedWindow = 30 * 1000;

function noteAttachEnded(card, why) {
  endedCard = card || "";
  endedWhy = why || "";
  endedAt = Date.now();
}

// Did this card's attach end because somebody ended it, rather than because
// atrium went away underneath it.
function endedOnPurpose(card) {
  if (!card || endedCard !== card) return false;
  if (endedWhy !== "runner exited" && endedWhy !== "shell closed") return false;
  return Date.now() - endedAt < endedWindow;
}

// The terminal before this one, so an exit has somewhere to land. `atrium.term` already holds the card that just ended.
function rememberPreviousTerm(now) {
  try {
    const was = localStorage.getItem("atrium.term") || "";
    if (was && was !== now) localStorage.setItem("atrium.termPrev", was);
  } catch (e) {}
}

// Copy on selection, off by default because it surprises people who drag to
// scroll. Remembered, like the other preferences.
let copyOnSelect = localStorage.getItem("atrium.copyOnSelect") === "1";

function paintCopyMode() {
  const b = document.getElementById("t-copymode");
  if (!b) return;
  b.textContent = copyOnSelect ? "copy on select: on" : "copy on select: off";
  b.className = copyOnSelect ? "go" : "";
}

function toggleCopyOnSelect() {
  copyOnSelect = !copyOnSelect;
  localStorage.setItem("atrium.copyOnSelect", copyOnSelect ? "1" : "0");
  paintCopyMode();
}
prefLive("atrium.copyOnSelect", () => {
  copyOnSelect = localStorage.getItem("atrium.copyOnSelect") === "1";
  paintCopyMode();
});

// Clean copy by default is on unless switched off, and per browser like copy on select.
const CLEAN_LIMIT_DEFAULT = 16000;
let cleanCopyOn = localStorage.getItem("atrium.cleanCopy") !== "0";

function cleanCopyLimit() {
  const n = Math.round(Number(localStorage.getItem("atrium.cleanCopyLimit")));
  return n > 0 ? n : CLEAN_LIMIT_DEFAULT;
}

function cleanByDefault(text) { return cleanCopyOn && text.length < cleanCopyLimit(); }

function setCleanCopy(on) {
  cleanCopyOn = !!on;
  localStorage.setItem("atrium.cleanCopy", cleanCopyOn ? "1" : "0");
  paintCleanCopy();
}

function setCleanCopyLimit(v) {
  const n = Math.round(Number(v));
  if (n > 0) localStorage.setItem("atrium.cleanCopyLimit", String(n));
  else localStorage.removeItem("atrium.cleanCopyLimit");
  paintCleanCopy();
}

function paintCleanCopy() {
  const box = document.getElementById("s-cleancopy"), limit = document.getElementById("s-cleanlimit");
  if (box) box.checked = cleanCopyOn;
  if (limit) { limit.value = String(cleanCopyLimit()); limit.disabled = !cleanCopyOn; }
}
prefLive("atrium.cleanCopy*", () => {
  cleanCopyOn = localStorage.getItem("atrium.cleanCopy") !== "0";
  paintCleanCopy();
});

// Focus on hover is an opt-in browser preference, like copy on select and
// text scale, so each screen can use its own setting.
let hoverFocus = localStorage.getItem("atrium.hoverFocus") === "1";
let hoverFocusTimer = 0;

function toggleHoverFocus(on) {
  hoverFocus = !!on;
  localStorage.setItem("atrium.hoverFocus", hoverFocus ? "1" : "0");
  if (!hoverFocus) clearTimeout(hoverFocusTimer);
}
prefLive("atrium.hoverFocus", () => {
  toggleHoverFocus(localStorage.getItem("atrium.hoverFocus") === "1");
  const box = document.getElementById("s-hoverfocus");
  if (box) box.checked = hoverFocus;
});

// Do not move focus while a dialog is open or the user is editing a field.
function hoverFocusBlocked() {
  if (document.querySelector("dialog[open]")) return true;
  const el = document.activeElement;
  if (!el) return false;
  if (el.isContentEditable) return true;
  const tag = el.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

// Registered once, because #t-screen survives attaches. Delayed and re-checked, so crossing the pane does not steal
// focus.
const hoverFocusDelay = 120;

// Register once: #t-screen is emptied on attach, not replaced. Adding these
// in openTerm would accumulate handlers on every session switch.
function wireScrollActs(screen) {
  if (screen.dataset.scrollActsWired) return;
  screen.dataset.scrollActsWired = "1";
  // A wheel or a drag on the scrollbar ends any position atrium is holding (`holdScrollAt`), so it never fights the
  // operator.
  screen.addEventListener("wheel", e => {
    releaseScrollHold();
    if (e.deltaY < 0) stopFollow();
  }, { passive: true, capture: true });
  // BEFORE the focus, which is the only moment the position is still true.
  // Capture phase so it runs ahead of anything that might focus the textarea.
  screen.addEventListener("pointerdown", () => {
    releaseScrollHold();
    stopFollow();
  }, true);
}

// Copy on select answers the pointer and not the selection, because the search addon shows a match by selecting it.
let copyPress = null;

function selectionKey() {
  const p = term && term.hasSelection() && term.getSelectionPosition();
  return p ? `${p.start.x},${p.start.y},${p.end.x},${p.end.y}` : "";
}

function wireCopyOnSelect(screen) {
  if (screen.dataset.copyOnSelectWired) return;
  screen.dataset.copyOnSelectWired = "1";
  // Capture phase, so the selection is read before xterm's own mousedown
  // clears or replaces it.
  screen.addEventListener("mousedown", e => {
    copyPress = e.button === 0 ? { was: selectionKey(), clicks: e.detail } : null;
  }, true);
  window.addEventListener("mouseup", () => {
    const press = copyPress;
    copyPress = null;
    // Not gated on copyOnSelect: the clean copy offer is for any settled selection, the clipboard write is the setting.
    if (!press) return;
    // After xterm's own mouseup, which is where a drag's selection settles.
    setTimeout(() => {
      if (!term || !term.hasSelection()) return;
      const fresh = press.clicks >= 2 || selectionKey() !== press.was;
      if (fresh && copyOnSelect) copySelection(true);
      if (fresh) offerCleanCopy();
    }, 0);
  }, true);
}

// The mouse side buttons (3 back, 4 forward) are the browser's. xterm cancels every mousedown, which would stop them.
for (const type of ["mousedown", "mouseup"]) {
  window.addEventListener(type, e => {
    if (e.button === 3 || e.button === 4) e.stopImmediatePropagation();
  }, true);
}

function wireHoverFocus(screen) {
  if (screen.dataset.hoverWired) return;
  screen.dataset.hoverWired = "1";
  screen.addEventListener("mouseenter", () => {
    if (!hoverFocus) return;
    clearTimeout(hoverFocusTimer);
    hoverFocusTimer = setTimeout(() => {
      if (!hoverFocus || hoverFocusBlocked()) return;
      if (!screen.matches(":hover")) return;
      if (term) term.focus();
    }, hoverFocusDelay);
  });
  screen.addEventListener("mouseleave", () => clearTimeout(hoverFocusTimer));
}

// Everything about how this terminal looks and behaves, behind one cog, for what is set rarely.
async function openOlderScrollback(id) {
  let body;
  try {
    const res = await fetch(`/v1/tasks/${id}/scrollback/older`);
    if (!res.ok) {
      toast("no history saved", (await res.text()).trim());
      return;
    }
    body = await res.blob();
  } catch (err) {
    toast("could not read the history", err.message);
    return;
  }
  const url = URL.createObjectURL(body);
  const w = open(url, "_blank");
  if (!w) {
    toast("the tab was blocked", "allow pop-ups for atrium to read the history");
  }
  // Released once the tab has had a chance to load it. Revoking immediately
  // races the open and gives a blank tab.
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}

async function setTermContextLimit(t, k) {
  const v = String(k);
  if (!await patchTask(t.id, { overrides: { context_limit_k: v } })) return false;
  t.overrides = Object.assign({}, t.overrides, { context_limit_k: v });
  return true;
}

function termMenuIcon(name) {
  const d = {
    chat: "M2.5 3h11a1 1 0 0 1 1 1v6.5a1 1 0 0 1-1 1H7.5L4.5 14v-2.5h-2a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1z",
    clip: "M13.5 7.5l-5.6 5.6a3.2 3.2 0 0 1-4.5-4.5l6-6a2.1 2.1 0 0 1 3 3l-6 6a1 1 0 0 1-1.5-1.5l5.4-5.4",
  }[name];
  return `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true" fill="none" stroke="currentColor"
    stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" style="vertical-align:-2px"><path d="${d}"/></svg>`;
}

async function termSettings(e) {
  // The click would bubble to the document listener that dismisses any open menu.
  e.preventDefault();
  e.stopPropagation();
  const t = termTask;
  if (!t) return;
  const own = readSize("atrium.popout." + t.id);
  const ctxMax = (t.context_size && t.context_size.ceiling_k) || 2000;
  // The card's own limit first: `threshold_k` is the limit in force as of the last poll, so a reopen right after a
  // save showed the old number.
  let ctxK = Number(t.overrides && t.overrides.context_limit_k) || peekThresholdK(t);
  // The left nav's own rows from `stop` down, so the two menus cannot drift: stop, dismiss, terminate and clean up.
  const nav = termMenuItems(t.id, t);
  const items = [
    { label: "switch to chat view", icon: termMenuIcon("chat"),
      help: "Read this card as a conversation, in the chat tab.",
      act: () => chatFromTerm() },
    isGuest() ? null : { label: "attach a file or photo…", icon: termMenuIcon("clip"), act: () => pickTermFiles() },
    { sep: true },
    { step: true, label: "text size",
      min: TERM_FONT_MIN, max: TERM_FONT_MAX,
      help: "Scales the text in this terminal only, unlike browser zoom, " +
        "which takes the tabs and the strip with it. Type a size or press the " +
        "buttons. It lasts as long as the pane does and is deliberately not " +
        "remembered: it answers `I cannot read this right now`.",
      get: () => termFontSize,
      set: (n) => setTermFont(n) },
    termFontSize !== TERM_FONT_DEFAULT ? {
      label: "reset text size", note: `back to ${TERM_FONT_DEFAULT}px`,
      act: () => setTermFont(TERM_FONT_DEFAULT)
    } : null,
    { step: true, label: "context limit (k)",
      min: 10, max: ctxMax,
      help: "In thousands of tokens. Past it atrium cycles this card's context. Saved on the card and wins " +
        "over the hub's limit for its harness.",
      get: () => ctxK,
      // No cap at the ceiling here, which snapped 210 to 200 unsaid: the room refuses above it and says why.
      set: async (n) => {
        const was = ctxK;
        ctxK = Math.max(10, Math.round(n) || 10);
        if (await setTermContextLimit(t, ctxK)) return true;
        ctxK = was;
        return false;
      } },
    t.overrides && t.overrides.context_limit_k ? {
      label: "use the default context limit", note: "the hub's, for its harness",
      act: () => setTermContextLimit(t, "") } : null,
    { label: "try a theme", tag: t.theme || repoColorName(t),
      help: "Opens the same floating panel the board's colours use. Arrow " +
        "through them and the terminal you are looking at changes as you go, " +
        "against the output already on screen. Escape puts back what was " +
        "there. Keep it for this card or for every card in its repo.",
      act: () => pickTheme() },
    { label: "copy on select", on: copyOnSelect,
      tip: "Selecting text copies it, the way a terminal does.",
      act: () => toggleCopyOnSelect() },
    { label: "notification icon…", note: t.icon || "the atrium mark",
      tip: "The mark this card wears on a desktop notification.",
      act: () => pickIcon(t.id, t.icon) },
    { sep: true },
    // A window-mode or hand-joined session has no atrium terminal to exit and relaunch.
    t.supervised ? {
      label: "restart this session",
      note: isLeanCard(t) ? "comes back lean" : "resumes the same conversation",
      help: "Exits this session and immediately resumes the same conversation " +
        "on the same card, for applying changed defaults or clearing a " +
        "`restart to update` nag. The terminal drops for a few seconds while " +
        "it comes back. Nothing is lost: it picks up where it left off.",
      act: () => restartTerm() } : null,
    t.supervised && isLeanCard(t) ? {
      label: "restart with my full setup", note: "stops being lean",
      help: "This card was launched lean: no user CLAUDE.md, memory, skills or " +
        "your own MCP servers. This restarts the same conversation with all of " +
        "them, and the card stops being lean.",
      act: () => restartTerm(true) } : null,
    ...nav.slice(nav.findIndex(it => it.label === "settings") + 1),
    { sep: true },
    termOnly() ? {
      label: "remember this size", note: "for this card",
      tip: "This card's window opens at whatever size it is right now.",
      act: () => {
        rememberPopOutSize(t.id, outerWidth, outerHeight, false);
        toastUnlogged("size remembered", `${Math.round(outerWidth)} by ${Math.round(outerHeight)}`);
      }
    } : null,
    termOnly() ? {
      label: "make this the default", note: "for every card",
      tip: "Every card without a size of its own opens at this one.",
      act: () => {
        rememberPopOutSize(t.id, outerWidth, outerHeight, true);
        toastUnlogged("default size set", `${Math.round(outerWidth)} by ${Math.round(outerHeight)}`);
      }
    } : null,
    own ? {
      label: "forget this card's size", note: `${own.w} by ${own.h}`,
      tip: "Falls back to the default size.",
      act: () => {
        try { localStorage.removeItem("atrium.popout." + t.id); } catch (err) {}
        toastUnlogged("forgotten", "this card opens at the default size now");
      }
    } : null
  ];
  showMenu(e, items);
}

// The bar's name. A card with an alias wears that, and `followTermAlias` repaints it. See js/alias.js.
function paintTermTitle(task) {
  const solo = document.body.classList.contains("solo");
  const label = terminalLabel(task) || task.display_title;
  const named = String(task.display_title || "").trim();
  const titleEl = document.getElementById("t-title");
  if (typeof termNothing === "function") termNothing(false);
  titleEl.textContent = solo && named ? named : label;
  titleEl.dataset.tip = solo && named && named !== label
    ? label + " · " + (task.worktree || "")
    : (task.worktree || "");
  if (typeof paintTermAlias === "function") paintTermAlias(task, titleEl, label);
  if (typeof paintAlsoOpen === "function") paintAlsoOpen();
}

// The runner's mark and the chips under the name. Its own function so a card that arrives a moment after the pane
// opened (see `refreshAttachedCard`) can repaint them without rebuilding the terminal.
function paintTermChips(task) {
  document.getElementById("t-mark").innerHTML = runnerMark(task.runner);  // What is left is what changes: the process, and where it is. The theme
  // The path copies itself.
  const tc = document.getElementById("t-copy");
  if (tc && !tc.firstChild) tc.innerHTML = copyIcon();
  const homeChips = typeof homePathChips === "function" ? homePathChips(task) : "";
  if (!homeChips && typeof loadHomes === "function") {
    loadHomes().then(() => { if (homeOf(task)) paintTermChips(task); });
  }
  // No room chip: the list beside the pane already wears it. The cache dot turns into the snowflake when cold
  // (`#t-chips .chip.cache.cold`), so the bar has one cache mark.
  document.getElementById("t-chips").innerHTML =
    (typeof keepaliveChip === "function" ? keepaliveChip(task) : "") +
    (task.pid ? `<span class="chip pid">pid ${task.pid}</span>` : "") +
    // The glyph copies and the path does not, because a path is also selected with the mouse.
    (homeChips || `<span class="chip path" data-path="${esc(task.worktree || "")}"
       ><button class="copybit" data-tip="copy this path"
         onclick="event.stopPropagation();copyPath(this.parentNode)"
         >${copyIcon()}</button><span class="ptext">${esc(task.worktree || "")}</span></span>`);
  if (typeof composeBar === "function") composeBar(task);
  if (typeof gbPaint === "function") gbPaint();
}


// Where a switch spends its time. `swMark` stamps a named point in `window.__switchMarks` and in the performance trace.
// Reset when `attachTask` starts.
let swT0 = 0;
function swMark(name, detail) {
  const now = performance.now();
  if (name === "click") { swT0 = now; window.__switchMarks = []; }
  if (!window.__switchMarks) window.__switchMarks = [];
  window.__switchMarks.push([detail ? name + ":" + detail : name, now - swT0]);
  try { performance.mark("atrium:" + name); } catch (e) {}
}

// Terminals kept alive. Switching to another terminal hides this one with its socket open, so coming back needs no
// replay. At most KEEP_CEIL.
const KEEP_CEIL = 12;
// Narrowing to a phone layout stops keeping, so what is kept is let go at once.
try { if (window.matchMedia) window.matchMedia("(max-width: 900px)").addEventListener("change", () => keepEnforce()); } catch (e) {}
const KEEP_GL = 4;
const KEEP_N_KEY = "atrium.termKeep";
const KEEP_LINES_KEY = "atrium.termKeepLines";
const KEEP_N_DEFAULT = 8;
const KEEP_LINES_DEFAULT = 5000;

function keepSetting(key, dflt, max) {
  try {
    const v = localStorage.getItem(key);
    if (v !== null && v !== "") {
      const n = Number(v);
      if (Number.isFinite(n) && n >= 0) return Math.min(Math.round(n), max);
    }
  } catch (e) {}
  return dflt;
}
// How many unpinned terminals are kept hidden. 0 turns keeping off.
function termKeepN() { return keepSetting(KEEP_N_KEY, KEEP_N_DEFAULT, KEEP_CEIL); }
// How much history a hidden terminal holds.
function termKeepLines() { return Math.max(100, keepSetting(KEEP_LINES_KEY, KEEP_LINES_DEFAULT, 50000)); }
function setTermKeep(key, n) {
  try { localStorage.setItem(key, String(n)); } catch (e) {}
  keepEnforce();
}
prefLive("atrium.termKeep*", () => keepEnforce());
// Not in a window of its own (that one owns its terminal) and not on the phone layout.
function keepOn() {
  return !termOnly() && !termNarrow() && !termPhone() && termKeepN() > 0;
}

// What a terminal is, as the globals hold it: name, how to read, how to write, the value of a fresh one.
const TERM_SLOT_FIELDS = [
  ["term", () => term, v => { term = v; }, () => null],
  ["fit", () => termFit, v => { termFit = v; }, () => null],
  ["sock", () => termSock, v => { termSock = v; }, () => null],
  ["task", () => termTask, v => { termTask = v; }, () => null],
  ["data", () => termData, v => { termData = v; }, () => null],
  ["replayed", () => termReplayed, v => { termReplayed = v; }, () => false],
  ["caps", () => termCaps, v => { termCaps = v; }, () => ({})],
  ["ptyCols", () => termPtyCols, v => { termPtyCols = v; }, () => 0],
  ["ptyRows", () => termPtyRows, v => { termPtyRows = v; }, () => 0],
  ["fitCols", () => termFitCols, v => { termFitCols = v; }, () => 0],
  ["fitRows", () => termFitRows, v => { termFitRows = v; }, () => 0],
  ["search", () => termSearch, v => { termSearch = v; }, () => null],
  ["kind", () => termKind, v => { termKind = v; }, () => "runner"],
  ["carryNonce", () => carryNonce, v => { carryNonce = v; }, () => ""],
  ["typed", () => typed, v => { typed = v; }, () => ""],
  ["typedSure", () => typedSure, v => { typedSure = v; }, () => true],
  ["followUntil", () => followScrollUntil, v => { followScrollUntil = v; }, () => 0],
  ["fontSize", () => termFontSize, v => { termFontSize = v; }, () => TERM_FONT_DEFAULT],
  ["cursorWanted", () => cursorWanted, v => { cursorWanted = v; }, () => true],
  ["cursorTimer", () => cursorTimer, v => { cursorTimer = v; }, () => 0]
];
function termSlotTake() {
  const s = {};
  for (const f of TERM_SLOT_FIELDS) s[f[0]] = f[1]();
  return s;
}
// Puts `s` in the globals, or a fresh terminal's values when `s` is null.
function termSlotPut(s) {
  for (const f of TERM_SLOT_FIELDS) f[2](s ? s[f[0]] : f[3]());
}

// True while a background terminal's frame is being handled, so the few shared helpers it reaches (the pty size)
// know to touch the terminal and nothing on the page.
let termBgRun = false;
// Runs `fn` with `slot` standing in for the showing terminal, then puts everything back. Synchronous on purpose: an
// await inside would leave the globals half swapped for whatever ran in between.
function termSlotRun(slot, fn) {
  const showing = termSlotTake();
  termSlotPut(slot);
  termBgRun = true;
  try {
    return fn();
  } finally {
    termBgRun = false;
    Object.assign(slot, termSlotTake());
    termSlotPut(showing);
  }
}

// Hidden, by bare id.
const keptTerms = new Map();
function keptSlotOf(sock) {
  for (const s of keptTerms.values()) if (s.sock === sock) return s;
  return null;
}
function keptCount() { return keptTerms.size; }

// Takes the terminal that is showing out of the globals and keeps it hidden. False when it cannot be kept, and the
// caller then tears it down.
function keepPark() {
  if (!keepOn() || !term || !termTask || !termSock || !term.element) return false;
  if (termSock.readyState > WebSocket.OPEN) return false;
  const id = bareId(termTask.id);
  // The paste spinner, a pending size and the carry load belong to the pane the operator is looking at.
  carryLoadEnd();
  if (pasteFlight && pasteFlight.sock === termSock) pasteEnd("switching terminals");
  clearTimeout(resizeSettleTimer);
  resizeSettleTimer = 0;
  const old = keptTerms.get(id);
  if (old) keepDrop(old);
  // The find belongs to this terminal, and the attach's own clearFind runs after the globals are swapped.
  clearFind();
  const slot = termSlotTake();
  slot.id = id;
  slot.at = Date.now();
  slot.pinned = !!termTask.pinned;
  slot.el = term.element;
  slot.el.dataset.kept = "1";
  slot.el.style.display = "none";
  try { term.options.scrollback = termKeepLines(); } catch (e) {}
  // A runner that asked for focus reports is told it lost the focus, as it would be on a blur.
  try { if (term.modes.sendFocusMode && slot.sock.readyState === WebSocket.OPEN) slot.sock.send(JSON.stringify({ t: "in", d: "\x1b[O" })); } catch (e) {}
  termSlotPut(null);
  keptTerms.set(id, slot);
  keepEnforce();
  return true;
}

// The kept terminal for `task`, out of the table, or null. A dead socket, or one kept for the other kind (a shell
// against the runner), is dropped here and the attach goes ahead as it always did.
function keepTake(task) {
  const id = bareId(task.id);
  const slot = keptTerms.get(id);
  if (!slot) return null;
  keptTerms.delete(id);
  if (!slot.sock || slot.sock.readyState !== WebSocket.OPEN || slot.kind !== termKind) {
    keepDispose(slot);
    return null;
  }
  return slot;
}

// Puts a kept terminal back on screen: the globals take its values, its element is shown, and the pane is fitted only
// if its box is not the one it was last fitted at. Nothing is replayed.
function keepShow(slot, task) {
  swMark("keep-show");
  termSlotPut(slot);
  termTask = task;
  artLoad();
  const el = term.element;
  delete el.dataset.kept;
  el.style.display = "";
  // Settings that moved while it was away.
  try {
    const th = themeFor(termTask);
    term.options.theme = th;
    paintPaneBg(th);
    term.options.scrollback = scrollbackLines();
    const size = readTermFont(task.id);
    if (term.options.fontSize !== size) { termFontSize = size; term.options.fontSize = size; term._atriumBox = ""; }
    const stack = termFontStack(termFontFor(termTask));
    if (term.options.fontFamily !== stack) { term.options.fontFamily = stack; term._atriumBox = ""; }
  } catch (e) {}
  swMark("keep-theme");
  if (!term._atriumGl) useWebgl(term);
  swMark("keep-webgl", term._atriumGl ? "on" : "off");
  clearAttachInFlight(task.id);
  attachTries = 0;
  attachSince = 0;
  resetReattach();
  termWait("");
  // Only a pane whose pixels changed fits (`paneBoxUnchanged`), and only a fit that moved the size tells the room.
  onTermResize();
  // A socket that opened while it was hidden never said how big it is.
  if (slot.sizeUnsent) { slot.sizeUnsent = false; sendResize(); }
  markWide();
  sizeTermHost();
  // A hidden element loses its scroll position, so put it back where it was left, or at the bottom.
  lrReturn("show");
  swMark("keep-fit");
  // A runner that holds the cursor hidden between frames was left with it hidden.
  if (cursorSettleMs() && cursorWanted) term.write("\x1b[?25h");
  focusTerm();
  syncPhoneView();
  swMark("keep-focus");
  renderTermList();
  if (typeof composeBar === "function") composeBar(termTask);
  swMark("keep-listed");
  keepEnforce();
  swMark("keep-end");
}

// Ends a kept terminal: the socket, the keystroke listener, the xterm and its element.
function keepDispose(slot) {
  keptTerms.delete(slot.id);
  const sock = slot.sock;
  if (sock) { try { sock.close(); } catch (e) {} }
  if (slot.data) { try { slot.data.dispose(); } catch (e) {} }
  if (slot.term) { try { slot.term.dispose(); } catch (e) {} }
  if (slot.el && slot.el.remove) slot.el.remove();
}
function keepDrop(slot) { keepDispose(slot); }
function keepDropId(id) {
  const slot = keptTerms.get(bareId(id));
  if (slot) keepDispose(slot);
}
function keepDropAll() { for (const s of Array.from(keptTerms.values())) keepDispose(s); }

// Applies the bounds. Pinned cards stay, the most recent `termKeepN()` of the rest stay, and the whole set is held to
// `KEEP_CEIL`, least recently shown going first.
function keepEnforce() {
  if (!keptTerms.size) return;
  if (!keepOn()) { keepDropAll(); return; }
  const live = typeof lastTasks !== "undefined" ? lastTasks : [];
  const slots = Array.from(keptTerms.values()).sort((a, b) => b.at - a.at);
  const n = termKeepN();
  let recent = 0;
  const stay = [];
  for (const s of slots) {
    const t = live.find(x => bareId(x.id) === s.id);
    if (t) s.pinned = !!t.pinned;
    if (s.pinned) stay.push(s);
    else if (recent < n) { recent++; stay.push(s); }
    else keepDispose(s);
  }
  while (stay.length > KEEP_CEIL) keepDispose(stay.pop());
  const lines = termKeepLines();
  stay.forEach((s, i) => {
    if (i >= KEEP_GL) dropWebgl(s.term);
    try { if (s.term.options.scrollback !== lines) s.term.options.scrollback = lines; } catch (e) {}
  });
}

// Kept terminals whose card is gone, or is no longer one atrium holds, are let go.
function keepReconcile(tasks) {
  for (const s of Array.from(keptTerms.values())) {
    if (!tasks.some(t => t.supervised && bareId(t.id) === s.id)) keepDispose(s);
  }
}

// A frame from a kept terminal's socket. Written into its own terminal and nothing else.
function keepFrame(slot, data) {
  termSlotRun(slot, () => {
    if (typeof data === "string") {
      if (takeTermCaps(data) || takeTermSize(data)) return;
      // Anything else the room says as a control frame is about the pane being looked at.
      if (data[0] === "{") return;
      term.write(data);
      return;
    }
    writeRunnerOutput(term, new Uint8Array(data));
  });
}

// Empties the pane of everything but a terminal that is being kept. Nothing is kept yet, so this is `innerHTML = ""`.
function clearTermScreen(screen) {
  for (const c of Array.from(screen.children)) if (!c.dataset || !c.dataset.kept) c.remove();
  if (!screen.children.length) screen.textContent = "";
}

// Which card the pane is saying is not running, or empty. The pane offers the ways forward at once, since there is no
// socket to dial.
let termDeadFor = "";

function deadPaneHide() {
  termDeadFor = "";
  const box = document.getElementById("t-dead");
  if (box) box.hidden = true;
}

function deadPaneShow(task) {
  const box = document.getElementById("t-dead");
  if (!box) return;
  termDeadFor = task.id;
  termWait("");
  const why = typeof cannotResumeCard === "function" ? cannotResumeCard(task) : "";
  const closed = termClosedGone(task);
  document.getElementById("t-dead-title").textContent = "this session is " + (closed ? "closed" : "not running");
  document.getElementById("t-dead-say").textContent = waitName(task) +
    (closed ? " is closed." : " has no running process.") + " Resume picks a " +
    "conversation up on this card, Launch new starts a fresh session in " + (task.worktree || "the same directory") + ".";
  const sel = document.getElementById("t-dead-pick");
  sel.hidden = true;
  sel.textContent = "";
  const listed = why ? Promise.resolve([]) : deadPaneSessions(task, sel);
  const again = document.getElementById("t-dead-resume");
  again.disabled = !!why;
  again.dataset.tip = why || "resume the picked conversation on this card";
  // Never empty, so resumeCard does not open its own "which conversation?" dialog over this pane.
  again.onclick = async () => {
    const list = await listed;
    const pick = (!sel.hidden && sel.value) || (list[0] && list[0].id) || task.resume_id || "";
    resumeCard(task.id, task, lastPlace(task.id), pick || undefined);
  };
  const fresh = document.getElementById("t-dead-new");
  fresh.onclick = () => launchRunnerHere(task.runner || "claude", task.worktree, null, task.room);
  document.getElementById("t-dead-cancel").onclick = () => forgetTerm();
  box.hidden = false;
  deadPaneText(task, box);
}

// The card's last scrollback under the controls, read-only. A card with none keeps the centred box.
async function deadPaneText(task, box) {
  const pre = document.getElementById("t-dead-text");
  if (!pre) return;
  pre.hidden = true;
  box.classList.remove("has-text");
  let text = "";
  try {
    const res = await fetch("/v1/tasks/" + encodeURIComponent(task.id) + "/scrollback/text");
    if (res.ok) text = await res.text();
  } catch (e) {}
  if (termDeadFor !== task.id || !text.trim()) return;
  pre.textContent = text;
  pre.hidden = false;
  box.classList.add("has-text");
  pre.scrollTop = pre.scrollHeight;
}

const deadPickTitleMax = 48;

// The conversations pickSession offers, as a select on the pane. One or none is no choice, so no select.
async function deadPaneSessions(task, sel) {
  let list = [];
  try { list = (await api(`/v1/tasks/${task.id}/sessions`)).sessions || []; } catch (e) { return []; }
  if (termDeadFor !== task.id || list.length <= 1) return list;
  const cur = list.find(s => s.current) || list[0];
  sel.textContent = "";
  for (const s of list) {
    const o = document.createElement("option");
    const t = String(s.title || s.id);
    o.value = s.id;
    o.title = t;
    o.textContent = (t.length > deadPickTitleMax ? t.slice(0, deadPickTitleMax - 1) + "…" : t) +
      `  ·  ${firstSeen(s.at)}  ·  ${bytes(s.bytes)}` + (s.current ? "  ·  current" : "");
    sel.appendChild(o);
  }
  sel.value = cur.id;
  sel.hidden = false;
  return list;
}

function openTerm(task) {
  swMark("openTerm");
  if (typeof Terminal === "undefined") {
    tellUser("atrium", "the terminal library did not load");
    return;
  }
  // Already attaching this exact card. A render that fires again must not build a second terminal onto it.
  if (attachIsInFlight(task.id) && termTask && termTask.id === task.id) {
    rlog("attach already in flight for", task.id, "- not re-entering openTerm");
    return;
  }
  // Already attached to this card and live, so picking it again is a focus. A re-attach would replay the scrollback and
  // lose the scroll position.
  if (term && termTask && bareId(termTask.id) === bareId(task.id) &&
      termSock && termSock.readyState === WebSocket.OPEN) {
    rlog("already attached to", task.id, "- focusing, not re-attaching");
    if (document.getElementById("terms").hidden) switchView("terms");
    if (typeof termNarrow === "function" && termNarrow()) setTermListOpen(false);
    term.focus();
    return;
  }
  // The old session goes first, or two sockets write into one screen. Kept hidden when it can be (`keepPark`).
  fileViewLeave();
  // Where it was left is written down first. See js/lastread.js.
  if (typeof lrLeave === "function") lrLeave("switch");
  if (termSock || term) { keepPark(); closeTerm(true); }

  // One history entry for this arrival. This runs before the card is set, and would record a place with nothing
  // attached.
  const wasApplying = navApplying;
  navApplying = true;
  switchView("terms");
  navApplying = wasApplying;
  // A find left open belonged to the session that just went away.
  const findbar = document.getElementById("t-find");
  if (findbar) findbar.hidden = true;
  clearFind();
  deadPaneHide();
  termWait(typeof openingSay === "function" ? openingSay(task.id) : "");
  // A different card means the runner again, because a shell belongs to the card it was opened in. Compared against a
  // remembered id, because `termTask` is already cleared here.
  if (termKindFor !== task.id) termKind = "runner";
  termKindFor = task.id;
  termTask = task;
  artLoad();
  themeTrace("attach", task);
  fileViewEnter();
  // The card this window reads changed, and other windows silence its alerts by it.
  sayWhetherFocused();
  // An open details drawer follows the terminal to this card. See js/peek.js.
  if (typeof termDrawerFollow === "function") termDrawerFollow(task);
  // The debug switches are per card. See js/peek-debug.js.
  if (typeof dbgFollow === "function") dbgFollow();
  // Picking a session closes the phone switcher. A no-op on a desktop.
  if (typeof termNarrow === "function" && termNarrow()) setTermListOpen(false);
  // Held until the socket opens, so nothing starts a second attach for it. See `attachInFlight`.
  markAttachInFlight(task.id);
  // Written down so a reload comes back here. Not in a solo window, which is addressed by its hash.
  if (!termOnly()) {
    // The card being replaced goes into the slot underneath, so an exit has a
    // terminal to fall back to. See `rememberPreviousTerm`.
    rememberPreviousTerm(task.id);
    try { localStorage.setItem("atrium.term", task.id); } catch (e) {}
  }
  // And a place to come back to. Here and not in `attachTask`, because this is where the card is set.
  if (!navApplying) navPush();
  // The same address the popped-out window carries, so a session has one name. In a window of its own the name leads.
  paintTermTitle(task);
  // The runner as its mark, in front of the name, as on a card.
  paintTermChips(task);
  paintCopyMode();
  paintTermKind();
  // Whether this card holds findings to walk. See js/walk.js.
  if (typeof walkProbe === "function") walkProbe(task);

  // No runner, nothing to attach to. A resume in progress is the exception: its card turns supervised when the runner
  // is up.
  if (!task.supervised && !termOnly() && !(typeof openingState === "function" && openingState(task.id))) {
    clearAttachInFlight(task.id);
    clearTermScreen(document.getElementById("t-screen"));
    deadPaneShow(task);
    return;
  }

  // KEPT ALREADY: show it. Nothing is built, dialled or replayed.
  const keptSlot = keepTake(task);
  if (keptSlot) { keepShow(keptSlot, task); return; }

  const screen = document.getElementById("t-screen");
  clearTermScreen(screen);
  // Whatever this card was last read at. `openTerm` runs on every switch.
  termFontSize = readTermFont(task.id);
  // Set before the socket opens, so only a later reconnect resets. See `termReplayed`.
  termReplayed = false;
  // Another session's pty size must not size this one's first fit.
  termPtyCols = 0;
  termPtyRows = 0;
  term = new Terminal({
    // Cascadia Mono has the box drawing and powerline glyphs an agent's output uses. Consolas draws them as boxes.
    fontFamily: termFontStack(termFontFor(task)),
    fontSize: termFontSize,
    lineHeight: 1.2,
    letterSpacing: 0.2,
    cursorBlink: true,
    // Atrium decides when input scrolls. xterm's default also snaps to the bottom on focus and on a click.
    scrollOnUserInput: false,
    // Required by search: `registerDecoration` is a proposed API in xterm 5.5 and throws without this.
    allowProposedApi: true,
    // The second of two limits. The daemon keeps N megabytes of output, and this decides how much of it survives here,
    // so one setting drives both.
    scrollback: scrollbackLines(),
    // OSC 8 links: the carryover notice's own, and xterm's default for the
    // rest. See `termLinkHandler`.
    linkHandler: termLinkHandler,
    // The session's own theme, so a terminal looks the same here as it does
    // in a terminal window, and two sessions are tellable apart by color.
    theme: themeFor(termTask)
  });
  paintPaneBg(themeFor(termTask));
  swMark("xterm");
  termFit = new FitAddon.FitAddon();
  term.loadAddon(termFit);
  // Claude Code counts a wide emoji as two cells, and xterm's default Unicode 6 table counts one.
  if (typeof Unicode11Addon !== "undefined") {
    term.loadAddon(new Unicode11Addon.Unicode11Addon());
    term.unicode.activeVersion = "11";
  }
  // The phone view (t-003b): the key bar, the pinch, and the cursor kept in
  // view. All of it is a no-op on a desktop. See `termPhone`.
  syncPhoneView();
  term.onWriteParsed(() => { phoneSyncTextarea(); phoneKeepSoon(); tallFollow(); });
  term.onScroll(() => { tallFollow(); });
  // Erase-display 2 keeps the page first. 3 clears the scrollback, which is the history to keep, so it is swallowed.
  const mine = term;
  term.parser.registerCsiHandler({ final: "J" }, params => {
    const n = params[0];
    if (n === 3) return true;
    if (n !== 2) return false;
    // Claude Code repaints a clear with several erase-displays in a row, and only the first holds the old page.
    const now = performance.now();
    if (!(mine._atriumPushed && now - mine._atriumClearAt < 150)) keepPage(mine, false);
    mine._atriumClearAt = now;
    mine._atriumRows = null;
    return false;
  });
  // The clear mark. A clear on Windows arrives as ConPTY's repaint and never as erase-display, so the room writes this
  // OSC into the stream when it sees a `/clear`.
  term.parser.registerOscHandler(7777, data => {
    // The divider is drawn where the page was kept. See js/clearline.js.
    if (data === "atrium-clear" && keepPage(mine, true)) clMark(mine);
    return true;
  });
  // A runner's own copy (opencode's drag-select) arrives as OSC 52. Taken only just after the viewer's own mouse or key
  // here, so a replayed screen or an unasked one never writes the viewer's clipboard.
  let touchedAt = 0;
  const touched = () => { touchedAt = Date.now(); };
  if (!screen.dataset.touched) {
    screen.dataset.touched = "1";
    screen.addEventListener("pointerup", touched, true);
    screen.addEventListener("keydown", touched, true);
  }
  term.parser.registerOscHandler(52, data => {
    const text = osc52Text(data);
    if (text && Date.now() - touchedAt < 3000) {
      navigator.clipboard.writeText(text).catch(() => toast("could not copy", "the browser refused clipboard access"));
    }
    return true;
  });
  lrInit(term);
  clInit(term);
  term.open(screen);
  term.textarea.addEventListener("focus", () => { tallFollow(); requestAnimationFrame(tallFollow); });
  phoneInputMode();
  holdHiddenRedraw(term);
  useWebgl(term);
  swMark("webgl", term._atriumGl ? "on" : "off");
  useSearch(term);
  // In this order on purpose: xterm gives a disputed run of text to the first provider, so a URL wins over a path
  // inside it.
  useHardWrapLinks(term);
  useWebLinks(term);
  // A path in the output is a path you can click, if it is a file in that card's directory.
  useFileLinks(term, task);
  // The not-replayed notice's `open` and `load`, and nothing a program forges.
  useCarryLinks(term);
  // Drop a file onto the pane. The same pipeline as paste, because whatever
  // gesture produced the bytes, the bytes go to the same place.
  wireTerminalDrops(screen);
  wireTerminalPaste(screen);
  wireHoverFocus(screen);
  wireScrollActs(screen);
  wireCopyOnSelect(screen);

  // Copy and paste have to win over the terminal, or ctrl-c on a selection interrupts the runner. Returning false stops
  // xterm taking the key.
  term.attachCustomKeyEventHandler(e => {
    if (e.type !== "keydown") return true;
    const ctrl = e.ctrlKey || e.metaKey;
    if (e.shiftKey && (e.key === "PageUp" || e.key === "ArrowUp" || e.key === "Home")) stopFollow();

    // Anything typed puts the candidate list away. Escape is swallowed while the list is up, because in the runner it
    // would interrupt.
    if (e.key === "Escape") {
      const list = document.getElementById("t-complete");
      if (list && !list.hidden) {
        hideCompletions();
        e.preventDefault();
        return false;
      }
    }
    if (e.key !== "Tab") hideCompletions();

    // Tab is the runner's unless atrium is confident: the buffer is believable, the token looks like a path, and the
    // daemon found a match.
    if (e.key === "Tab" && !ctrl && !e.altKey) {
      const token = pathToken();
      // Said in the console, because a Tab atrium declines looks the same as one it never saw.
      console.debug("[atrium] tab:", JSON.stringify({
        typed, typedSure, token, kind: termKind
      }));
      if (token) {
        e.preventDefault();
        completePath().then(done => { if (!done) sendInput("\t"); });
        return false;
      }
    }

    // Ctrl-Backspace and Ctrl-Delete delete a word. xterm's own bytes for them mean nothing to a runner's input, so
    // ctrl-w and alt-d are sent.
    if (e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && (e.key === "Backspace" || e.key === "Delete")) {
      e.preventDefault();
      sendInput(e.key === "Backspace" ? "\x17" : "\x1bd");
      return false;
    }

    // Ctrl-Z would reach the pty as SIGTSTP and stop a claude with no shell to fg it. Claude's input undoes on 0x1F.
    if (e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && e.code === "KeyZ" && termTask && (termTask.runner || "claude") === "claude") {
      e.preventDefault();
      sendInput("\x1f");
      return false;
    }

    // Not ctrl-shift-c, which is Chrome's inspect shortcut and opens dev tools too.
    if (ctrl && e.key === "Insert") { e.preventDefault(); copySelection(); return false; }

    // xterm's own select-all, because the WebGL canvas has no DOM text. Taken before readline or tmux sees it.
    if (ctrl && !e.shiftKey && e.code === "KeyA") {
      e.preventDefault();
      term.selectAll();
      // Not a pointer selection, but one somebody asked for, so copy on select
      // still copies it. See `wireCopyOnSelect`.
      if (copyOnSelect) copySelection(true);
      offerCleanCopy();
      return false;
    }

    // Find, on ctrl-shift-f only. ctrl-f belongs to the runner.
    if (ctrl && e.shiftKey && e.code === "KeyF") {
      e.preventDefault();
      openFind();
      return false;
    }

    // New context, on ctrl-alt-n. Taken here so the runner never sees the keystroke. An AltGr+n is a letter someone
    // meant to type, so it passes.
    if (e.ctrlKey && e.altKey && !e.shiftKey && !e.metaKey && e.code === "KeyN" &&
        !(e.getModifierState && e.getModifierState("AltGraph"))) {
      e.preventDefault();
      keepPage(term, true);
      newContext(task.id);
      return false;
    }

    // Paste is not prevented here: `preventDefault` on ctrl-v suppresses the browser's `paste` event, the only place
    // `clipboardData` exists.
    if (e.shiftKey && e.key === "Insert") return false;
    if (ctrl && !e.shiftKey && e.code === "KeyV") return false;

    // Ctrl-shift-v asks the clipboard. The permission is per origin, and every share is a new one.
    if (ctrl && e.shiftKey && e.code === "KeyV") {
      e.preventDefault();
      pasteIntoTerm();
      return false;
    }

    // A newline in the prompt. xterm sends a plain carriage return for Enter with any modifier, so the runner could not
    // tell them apart.
    if (!ctrl && e.shiftKey && e.key === "Enter") {
      e.preventDefault();
      send({ t: "in", d: "\x1b\r" });
      return false;
    }
    if (ctrl && e.key === "Enter") {
      e.preventDefault();
      send({ t: "in", d: "\n" });
      return false;
    }

    // Plain ctrl-c interrupts, unless something is selected, in which case
    // copying is what was meant. This is what every terminal does.
    if (ctrl && !e.shiftKey && e.code === "KeyC" && term.hasSelection()) {
      e.preventDefault();
      copySelection();
      return false;
    }
    return true;
  });

  // Fit after the pane has a size, or the runner is told a nonsense width. Only for the terminal this opened, because
  // it may have been replaced before the frame.
  const opened = term;
  requestAnimationFrame(() => {
    if (!term || term !== opened) return;
    swMark("raf");
    fitTerm();
    // Size the host to the fitted grid so the terminal sits on the footer with
    // no remainder band above it. See `sizeTermHost`.
    sizeTermHost();
    swMark("fit");
    connectTerm(task.id);
    renderTermList();
    swMark("listed");
  });
  swMark("openTerm-end");
}

// xterm's reset zeroes the viewport's row height until its next animation frame, and a scroll event landing first reads
// 0 / 0 as the new top row, leaves `ydisp` NaN and makes the WebGL renderer throw on every row. Syncing now closes that gap.
function resetTerm(t) {
  t.reset();
  try { t._core.viewport.syncScrollArea(true); } catch (e) {}
}

// osc52Text is the text of an OSC 52 set, `<selection>;<base64>`, or "" for a query or anything unreadable.
function osc52Text(data) {
  const b64 = String(data).slice(String(data).indexOf(";") + 1);
  if (!b64 || b64 === "?") return "";
  try { return new TextDecoder().decode(Uint8Array.from(atob(b64), c => c.charCodeAt(0))); } catch (e) { return ""; }
}

// Every copy of a terminal selection comes through here: ctrl-c, ctrl-insert and copy on select.
// The copy as shown is `termSelectionText`, the clean one `ccDerender` of it. `cleanByDefault` picks which this gives.
function copySelection(quiet) {
  if (!term || !term.hasSelection()) return;
  const text = termSelectionText(term);
  const refused = () => { if (!quiet) toast("could not copy", "the browser refused clipboard access"); };
  navigator.clipboard.writeText(text.trim() && cleanByDefault(text) ? ccDerender(text, termSelectionLead(term)) : text).catch(refused);
}

// A runner that pads each row with spaces makes xterm join them into one line on copy. A wrap after two or more
// trailing spaces is padding, so it copies as a line break.
function termSelectionText(t) {
  let p;
  try { p = t.getSelectionPosition(); } catch (e) {}
  const svc = t._core && t._core._selectionService;
  if (!p || (svc && (svc._activeSelectionMode === 3 || svc._model.isSelectAllActive))) return t.getSelection();
  let a = p.start, b = p.end;
  if (a.y > b.y || (a.y === b.y && a.x > b.x)) [a, b] = [b, a];
  const buf = t.buffer.active;
  const wraps = y => { const n = y < b.y ? buf.getLine(y + 1) : null; return !!n && n.isWrapped; };
  const out = [];
  let joins = false;
  for (let y = a.y; y <= b.y; y++) {
    const l = buf.getLine(y);
    const s = l ? l.translateToString(!wraps(y), y === a.y ? a.x : 0, y === b.y ? b.x : undefined) : "";
    if (joins) out[out.length - 1] += s; else out.push(s);
    joins = wraps(y) && !/[  ]{2}$/.test(s);
  }
  return out.map(s => s.replace(/ /g, " ").trimEnd()).join(/^Win/.test(navigator.platform) ? "\r\n" : "\n");
}

// The text left of a selection's start on its line, over any rows that line wrapped from. `ccDerender` needs it to know
// the first line's gutter and indent when the selection starts past them.
function termSelectionLead(t) {
  let p;
  try { p = t.getSelectionPosition(); } catch (e) {}
  const svc = t._core && t._core._selectionService;
  if (!p || (svc && (svc._activeSelectionMode === 3 || svc._model.isSelectAllActive))) return "";
  const a = p.start.y > p.end.y || (p.start.y === p.end.y && p.start.x > p.end.x) ? p.end : p.start;
  const buf = t.buffer.active;
  const first = buf.getLine(a.y);
  let lead = first && a.x ? first.translateToString(false, 0, a.x) : "";
  for (let y = a.y; y > 0 && buf.getLine(y) && buf.getLine(y).isWrapped; y--) {
    const above = buf.getLine(y - 1).translateToString(false);
    if (/[ \u00a0]{2}$/.test(above)) break;
    lead = above + lead;
  }
  return lead.replace(/\u00a0/g, " ");
}

// The copy button beside a settled selection copies the other form: "copy as shown" when the default copy is clean,
// else "copy clean" (`ccDerender`).
let ccBtn = null;

function hideCleanCopy() {
  if (ccBtn) { ccBtn.remove(); ccBtn = null; }
}

// A clean copy drops only the `claude ❯` prompt, Claude Code's gutters, trailing spaces and the leading spaces every
// line shares. Every other character stays, line breaks included: Claude Code ends each row it wraps with a real line
// break, so a wrapped reply cannot be told from a full-width line of code. Its bullet is `●` (U+25CF) or `⏺` (U+23FA),
// and either can carry a variation selector, which takes no cell. `lead` is the unselected text left of the first line
// (`termSelectionLead`): it counts toward that line's indent and is never copied.
function ccDerender(sel, lead) {
  const blank = m => " ".repeat(m.length);
  const plain = t => t.replace(/^(\s*[⏺●])[\ufe0e\ufe0f]/gm, "$1");
  const before = plain(lead || "");
  const bare = plain(before + String(sel)).replace(/[^\r\n]+/g, line =>
    line.replace(/^\s*(claude\s*)?❯\s*/, blank).replace(/^\s*(?:(?:▎\s*)+|[⎿⏺●]\s*)/, blank).trimEnd());
  const shared = Math.min(...(bare.match(/^[ \t]*(?=\S)/gm) || [""]).map(s => s.length));
  const dedent = t => shared ? t.replace(new RegExp("^[ \\t]{" + shared + "}", "gm"), "") : t;
  if (!before) return dedent(bare);
  const eol = bare.search(/[\r\n]|$/);
  const head = bare.slice(0, eol), cut = head.slice(0, before.length), rest = head.slice(before.length);
  // Started inside the text, the first line has no indent of its own. Started inside the indent, it keeps what is past
  // the shared part.
  return (cut.trim() ? rest.trimStart() : rest.slice(Math.max(0, shared - before.length))) + dedent(bare.slice(eol));
}

// Called once a selection has settled (the mouseup that ends a press, ctrl-a). The button shows at once.
function offerCleanCopy() {
  hideCleanCopy();
  if (!term || !term.hasSelection() || !termTask) return;
  const mine = term;
  const text = termSelectionText(mine);
  if (!text.trim()) return;
  if (cleanByDefault(text)) showCleanCopyButton(mine, () => text, true);
  else {
    const lead = termSelectionLead(mine);
    showCleanCopyButton(mine, () => ccDerender(text, lead));
  }
}

function showCleanCopyButton(mine, textNow, asShown) {
  const pos = mine.getSelectionPosition();
  const screen = mine.element && mine.element.querySelector(".xterm-screen");
  const dims = mine._core && mine._core._renderService && mine._core._renderService.dimensions;
  if (!pos || !screen || !dims || !dims.css || !dims.css.cell) return;
  const cell = dims.css.cell, box = screen.getBoundingClientRect();
  const btn = document.createElement("button");
  btn.type = "button";
  btn.id = "cc-btn";
  btn.className = "cc-btn";
  btn.textContent = asShown ? "copy as shown" : "copy clean";
  btn.dataset.tip = asShown ? "copy exactly what the terminal shows: its gutters, indent and line breaks"
    : "copy without the claude prompt, the indent every line shares and the spaces at the end of each line";
  btn.setAttribute("aria-label", btn.textContent);
  // The press must not clear the selection or take the terminal's focus before the click lands.
  btn.addEventListener("mousedown", e => e.preventDefault());
  btn.addEventListener("click", () => {
    navigator.clipboard.writeText(textNow()).catch(() => toast("could not copy", "the browser refused clipboard access"));
    btn.disabled = true;
    btn.textContent = asShown ? "copied as shown" : "copied clean";
    setTimeout(() => { btn.remove(); if (ccBtn === btn) ccBtn = null; }, 500);
    if (term) term.focus();
  });
  document.body.appendChild(btn);
  const w = btn.offsetWidth, h = btn.offsetHeight;
  const vp = mine.buffer.active.viewportY;
  // Beside the end of the selection, a row below it, kept inside the pane.
  let x = box.left + (pos.end.y === pos.start.y ? pos.end.x : pos.end.x) * cell.width + 8;
  let y = box.top + (pos.end.y - vp + 1) * cell.height + 2;
  x = Math.max(box.left, Math.min(x, box.right - w - 4));
  y = Math.max(box.top, Math.min(y, box.bottom - h - 4));
  btn.style.left = Math.round(x) + "px";
  btn.style.top = Math.round(y) + "px";
  ccBtn = btn;
}

window.addEventListener("keydown", () => hideCleanCopy(), true);
window.addEventListener("blur", e => { if (e.target === window) hideCleanCopy(); }, true);
// Not on output that scrolls or a redraw that drops the selection: a runner mid-turn did both under the pointer.
window.addEventListener("pointerdown", e => { if (ccBtn && !ccBtn.contains(e.target)) hideCleanCopy(); }, true);
window.addEventListener("wheel", () => { if (ccBtn) hideCleanCopy(); }, { capture: true, passive: true });

// The browser's own paste event, where the clipboard's files and text arrive synchronously.
// `navigator.clipboard.read()` needs a permission and offers less.
function wireTerminalPaste(screen) {
  if (!screen || screen.dataset.pastes) return;
  screen.dataset.pastes = "1";
  screen.addEventListener("paste", e => {
    const dt = e.clipboardData;
    if (!dt || !termTask) return;

    // `items` and not `files`, because browsers have not always put a screenshot in `files`.
    const files = [];
    let sawEmpty = false;
    for (const item of dt.items || []) {
      if (item.kind !== "file") continue;
      const f = item.getAsFile();
      if (f && f.size > 0) files.push(f);
      else if (f) sawEmpty = true;
    }

    e.preventDefault();
    e.stopPropagation();
    // Supersedes a clipboard read that still waits on the browser's prompt.
    pasteAttempt++;
    lagPasteStart("paste event");
    upT0 = performance.now();
    pasteVia("ctrl+v");
    // A delay-rendered clipboard image can arrive here with no bytes, while
    // the async clipboard API still has them.
    if (!files.length && sawEmpty && !isGuest()) { pasteFilesIntoTerm(true); return; }
    // A guest has no file endpoint, so a picture falls through to the text below.
    if (files.length && !isGuest()) { uploadIntoTerm(files); return; }

    // Files first, because a clipboard with a screenshot usually holds a text form of it too.
    const text = dt.getData("text/plain");
    if (text) sendPasteText(text);
  }, true);

  // Right click pastes, as terminal emulators on Windows do. Nothing on the browser's menu applies to a terminal.
  screen.addEventListener("contextmenu", e => {
    if (!termTask || e.ctrlKey) return;
    // Shift alone opens the terminal's menu for this card. Plain stays paste.
    if (e.shiftKey) {
      if (e.altKey || e.metaKey || typeof termMenu !== "function") return;
      termMenu(e, termTask.id);
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    // The link is drawn on a canvas, so the browser's menu has no "open link" for it: ours offers the two it would.
    if (termHoverURL && typeof showMenu === "function") {
      const url = termHoverURL;
      showMenu(e, [
        { label: "Open in new tab", act: () => openTermURL({ preventDefault() {} }, url) },
        { label: "Copy link", act: () => { if (navigator.clipboard) navigator.clipboard.writeText(url).catch(() => {}); } },
      ]);
      return;
    }
    // A file or doc link sets no termHoverURL, but xterm marks its .xterm-screen over any link: never paste on one.
    if (term && term.element && term.element.querySelector(".xterm-cursor-pointer")) return;
    const branch = typeof walkBranchAt === "function" ? walkBranchAt(e) : "";
    if (branch && typeof showMenu === "function") {
      const repo = termTask.repo;
      showMenu(e, [
        { label: "Review " + branch, act: () => walkHubOpen(repo, branch) },
        { label: "Paste", act: () => pasteIntoTerm() },
      ]);
      return;
    }
    // A long press on a phone is not a right click, though Android fires `contextmenu` on one. Nothing is pasted.
    if (window.matchMedia && window.matchMedia("(pointer: coarse)").matches) return;
    pasteIntoTerm();
  });
}

// Clipboard handling bypasses xterm so images can be received too. For text, turn line breaks into carriage returns and
// bracket the paste when the terminal or the harness says it can.
function sendPasteText(text) {
  let body = String(text).replace(/\r\n/g, "\r").replace(/\n/g, "\r");
  const bracketed = (term && term.modes && term.modes.bracketedPasteMode) ||
    !!termCaps.bracketed_paste;
  if (bracketed) body = "\x1b[200~" + body + "\x1b[201~";
  // ONE FRAME. Splitting it is what makes a paste look like typing, which is
  // the thing the brackets exist to deny.
  sendInput(body, false, true);
}

// The fallback, for a paste that did not arrive as an event. On an origin with no permission the browser asks, and its
// prompt is the only ask: the read waits for that answer, however long it takes.
async function pasteIntoTerm() {
  const mine = ++pasteAttempt;
  const task = termTask;
  // At once, before the clipboard read, which is the slow step on a share.
  pasteWaiting("reading the clipboard", "right click");
  let answered = false;
  const barWait = setTimeout(async () => {
    if (await clipboardGranted() || answered || mine !== pasteAttempt || pasteFlight) return;
    pasteEnd("the browser asking");
  }, pasteWaitMs);
  const got = await clipboardIntoTerm(mine, () => { answered = true; }, task);
  clearTimeout(barWait);
  // A later paste took over: it owns the bar and says its own outcome, and this one says nothing.
  if (mine !== pasteAttempt) return;
  if (got.ok) {
    // Nothing on the clipboard to send: the wait box has nothing to wait for.
    if (!pasteFlight) pasteEnd("nothing to paste");
    return;
  }
  pasteEnd(answered ? "the clipboard failing" : "the browser refusing");
  if (answered) { toast("could not paste", got.why || "the clipboard gave nothing to paste"); return; }
  toast("press " + (/Mac/.test(navigator.platform) ? "cmd-v" : "ctrl-v") + " to paste", got.why + ". the key needs no permission");
  // The key pastes into whatever has the focus.
  if (pasteSameTerm(task) && term) term.focus();
}

// How long the bar shows for a clipboard read with no answer. A granted origin answers in milliseconds.
const pasteWaitMs = 1200;

async function clipboardGranted() {
  try { return (await navigator.permissions.query({ name: "clipboard-read" })).state === "granted"; } catch (e) { return false; }
}

// A screenshot tool can still hold the clipboard when the read comes, and the read then gives nothing.
const pasteRetryMs = 300;

// Whether the terminal showing is still `task`'s. A paste goes to the terminal its gesture was on, never to one
// switched to while it read or uploaded.
function pasteSameTerm(task) {
  return !!(termTask && task && bareId(termTask.id) === bareId(task.id));
}

// Which paste attempt is current. A read still waiting on the browser's prompt must not paste on top of a later paste.
let pasteAttempt = 0;

// The clipboard API attempt, files first and then text. Reports whether it got anywhere.
const clipboardRefused = "the browser does not let this page read the clipboard";

async function clipboardIntoTerm(mine, onRead, task) {
  if (!navigator.clipboard) {
    return { why: "this browser will not let a page read the clipboard here" };
  }
  task = task || termTask;
  const live = () => { if (onRead) onRead(); return mine === pasteAttempt; };
  let text;
  for (let tries = 0; ; tries++) {
    try {
      if (await pasteFilesIntoTerm(undefined, live, task)) return { ok: mine === pasteAttempt };
    } catch (e) {
      // Reading the text after a refusal would raise the browser's prompt a second time.
      if (e && e.name === "NotAllowedError") return { why: clipboardRefused };
    }
    try {
      text = await navigator.clipboard.readText();
    } catch (e) {
      return { why: e && e.name === "NotAllowedError" ? clipboardRefused
        : "the browser refused clipboard access (" + (e && e.name || "error") + ")" };
    }
    if (onRead) onRead();
    if (text || tries || mine !== pasteAttempt) break;
    await new Promise(r => setTimeout(r, pasteRetryMs));
  }
  lagPasteMark("clipboard");
  if (mine !== pasteAttempt) return { ok: true };
  if (!pasteSameTerm(task)) { pasteEnd("the terminal changed"); return { ok: true }; }
  // A throw past the read is the board's, not the browser's refusal.
  try { if (text) sendPasteText(text); } catch (e) { pasteEnd("an error"); toast("could not paste", String(e && e.message || e || "an unknown error")); }
  return { ok: true };
}

// Pasting a file. The clipboard is on the browser's machine, so the bytes go up and a path the runner can open comes
// back.
async function pasteFilesIntoTerm(fromEmpty, onRead, task) {
  task = task || termTask;
  if (!fromEmpty) upT0 = performance.now();
  const emptyToast = () => { if (fromEmpty) { pasteEnd("the pasted image being empty"); toast("the pasted image was empty", "paste it again"); } return fromEmpty === true; };
  if (!task || !navigator.clipboard || !navigator.clipboard.read) return emptyToast();
  // A guest has no file endpoint, so the text branch behind this takes over.
  if (isGuest()) return false;
  let items;
  try { items = await navigator.clipboard.read(); } catch (e) {
    if (!fromEmpty && e && e.name === "NotAllowedError") throw e;
    return emptyToast();
  }
  if (onRead && !onRead()) return true;

  const files = [];
  for (const item of items) {
    // Anything that is not plain text. A screenshot is image/png; a copied
    // file is whatever it is.
    const type = item.types.find(t => t !== "text/plain" && t !== "text/html");
    if (!type) continue;
    try {
      const blob = await item.getType(type);
      if (blob.size > 0) files.push(new File([blob], "pasted." + (type.split("/")[1] || "bin"), { type }));
    } catch (e) { /* an item that will not read is one to skip */ }
  }
  if (!files.length) return emptyToast();
  if (onRead && !onRead()) return true;

  // Whatever goes wrong once the bytes are on their way is said here and never rethrown: the caller reads a throw as a
  // clipboard that would not read, and tries again, which saves the image twice.
  try { await uploadIntoTerm(files, task); } catch (e) { pasteEnd("an error"); toast("could not paste", String(e && e.message || e || "an unknown error")); }
  return true;
}

let upT0 = 0;

function uploadTimerStart(files) {
  const now = performance.now();
  const fresh = upT0 && now - upT0 < 60000;
  const t0 = fresh ? upT0 : now;
  upT0 = 0;
  const id = Date.now().toString(36) + Math.random().toString(36).slice(2, 6);
  const n = Array.from(files).reduce((a, f) => a + f.size, 0);
  return { id, t0, readAt: now, n, name: files.length === 1 ? files[0].name : files.length + " files", settingsAt: 0, doneAt: 0 };
}

// One console line per upload, always on. Server-Timing carries the hub's and the room's steps for the same id.
function uploadTimerEnd(up, task) {
  const end = performance.now();
  const ms = {};
  ms.clipboard = up.readAt - up.t0;
  if (up.settingsAt > up.doneAt) ms.settings = up.settingsAt - up.doneAt;
  const path = `/v1/tasks/${task.id}/files`;
  const ent = performance.getEntriesByType("resource").filter(e => e.name.endsWith(path)).pop();
  const st = {};
  if (ent) {
    ms.queue = ent.requestStart - ent.startTime;
    ms.reply = ent.responseEnd - ent.responseStart;
    for (const s of ent.serverTiming || []) st[s.name] = s.duration;
  }
  const hub = "hub-body" in st;
  if (ent && !hub) ms.upload = ent.responseStart - ent.requestStart;
  const names = { "hub-route": "hub route", "hub-conn": "hub->room connect", "hub-body": "browser->hub", "hub-sent": "hub->room send", "hub-room": "room" };
  for (const k in names) if (k in st) ms[names[k]] = st[k];
  let slow = "", big = 0;
  for (const k in ms) if (ms[k] > big) { big = ms[k]; slow = k; }
  const total = end - up.t0;
  const f = v => (v / 1000).toFixed(1) + "s";
  const room = ["room-read", "room-write", "room-event"].filter(k => k in st).map(k => `${k} ${Math.round(st[k])}`).join(", ");
  console.info(`[atrium upload] ${up.id} ${up.name} ${up.n}B ${Math.round(total)}ms: ` +
    Object.keys(ms).map(k => `${k} ${Math.round(ms[k])}`).join(", ") + (room ? ` | ${room}` : ""));
  if (total >= 500) toast(`${up.name} ${pasteSize(up.n)} in ${f(total)}`, big ? `slowest: ${slow} ${f(big)}` : "");
}

// The one pipeline for paste, drop and picker: the bytes go to one endpoint, and a path comes back.
async function uploadIntoTerm(files, task) {
  task = task || termTask;
  if (!task || !files) return;
  // Last guard: a path to an empty file is worse than no path.
  const sent = Array.from(files).filter(f => f.size > 0);
  if (sent.length < files.length) toast("the pasted image was empty", "paste it again");
  files = sent;
  if (!files.length) return;
  // On a phone with the composer up, it owns the upload: chips, progress and the paths at its caret.
  if (typeof tcomposeAttach === "function" && tcomposeAttach(files)) return;
  const form = new FormData();
  for (const f of files) form.append("file", f, f.name);

  // The paste box, so a slow upload looks like any other paste. The path is sent as a paste and takes the box over.
  pasteWaiting("uploading " + (files.length === 1 ? files[0].name : files.length + " files"), "upload");
  lagPasteMark("upload start");
  const up = uploadTimerStart(files);
  // Asked while the bytes go up, so nothing is left to wait for once they are there.
  const prefs = pasteSettings();
  prefs.then(() => { up.settingsAt = performance.now(); });
  let res;
  const ctl = pasteUploadStart();
  try {
    res = await api(`/v1/tasks/${task.id}/files`, { method: "POST", body: form, headers: { "X-Atrium-Upload": up.id },
      signal: ctl ? ctl.signal : undefined });
  } catch (e) {
    if (ctl && ctl.signal.aborted) return;
    pasteEnd("the upload failing");
    toast("that did not go up", e.message);
    return;
  }
  up.doneAt = performance.now();
  lagPasteMark("upload end");
  // The file is up. What waits from here is the typing of its path, and the bar says so.
  if (pasteFlights.size === 0 && document.getElementById("t-pasting")) showPasting("uploaded, typing the path");

  // Not submitted, because a pasted path is part of an instruction still being written.
  const paths = ((res && res.paths) || []).join(" ");
  // The preamble says what the path is for. A bare path is what a person types
  // when they mean "look at this", and it is not what they say.
  const pre = preambleForFiles(await prefs, files);
  uploadTimerEnd(up, task);
  if (ctl && ctl.signal.aborted) return;
  if (paths && !pasteSameTerm(task)) {
    pasteEnd("the terminal changed");
    toast("not pasted: the terminal changed", "it went up to " + (task.title || task.id) + " as " + paths);
    return;
  }
  // On a phone with the composer up the paths go into it, at its caret (js/tcompose.js).
  if (paths && typeof tcomposeInsert === "function" && tcomposeInsert(paths)) pasteEnd("the paths going into the message box");
  else if (paths) sendInput(pre + paths + " ", false, true);
  else pasteEnd("no path back");
}

// Dropping a file onto the terminal. A guest gets no drop target, because `guestHandler` refuses the upload.
function boardOwnDrag(dt) {
  return !!dt && Array.from(dt.types || []).includes("application/x-atrium-card");
}

function wireTerminalDrops(screen) {
  if (!screen || screen.dataset.drops) return;
  screen.dataset.drops = "1";
  screen.addEventListener("dragover", e => {
    if (!termTask || boardOwnDrag(e.dataTransfer)) return;
    e.preventDefault();
    if (!isGuest()) screen.classList.add("dropping");
  });
  screen.addEventListener("dragleave", () => screen.classList.remove("dropping"));
  screen.addEventListener("drop", e => {
    screen.classList.remove("dropping");
    if (!termTask || boardOwnDrag(e.dataTransfer)) return;
    const files = Array.from((e.dataTransfer && e.dataTransfer.files) || []);
    if (!files.length) {
      // A dropped block of text is a paste, because xterm has no drop handler.
      const text = e.dataTransfer ? e.dataTransfer.getData("text/plain") : "";
      if (!text) return;
      e.preventDefault();
      pasteVia("drop");
      sendPasteText(text);
      return;
    }
    e.preventDefault();
    if (isGuest()) { toast("files are not part of this link", guestWord); return; }
    uploadIntoTerm(files);
  });
}

// The bar's name, onto the clipboard: what the bar shows, so `@alias` when the card has one.
async function copyTermName() {
  const name = document.getElementById("t-title").textContent.trim();
  if (!name) return;
  const handle = typeof termTask !== "undefined" && termTask && termTask.alias ? fullHandle(termTask) : name;
  // The icon flashes a check, no toast.
  await copyAliasHandle(document.getElementById("t-copy"), name.replace(/^@/, ""), handle);
}

// A path, onto the clipboard. The full value is on the element, because the text is cut.
async function copyPath(el) {
  const path = el && el.dataset ? el.dataset.path : "";
  if (!path) return;
  try {
    await navigator.clipboard.writeText(path);
  } catch (e) {
    toast("could not copy it", e.message);
    return;
  }
  toastUnlogged("copied", path);
}

// Sorting by most recent activity, on by default. A third order, `started`, is newest card first, stored beside it.
let termSortStarted = localStorage.getItem("atrium.termSort") === "started";
let sortByActivity = !termSortStarted && localStorage.getItem("atrium.termSort") !== "0";

function setTermSortMode(mode) {
  termSortStarted = mode === "started";
  sortByActivity = mode === "activity";
  localStorage.setItem("atrium.termSort", termSortStarted ? "started" : sortByActivity ? "1" : "0");
  // The gear's pills in this frame, since the list repaints after its cards load.
  if (typeof paintTermGear === "function") paintTermGear();
  renderTermList();
}

prefLive("atrium.termSort", () => {
  const v = localStorage.getItem("atrium.termSort");
  setTermSortMode(v === "started" ? "started" : v === "0" ? "name" : "activity");
});

function toggleTermSort() {
  setTermSortMode(sortByActivity ? "name" : "activity");
}

