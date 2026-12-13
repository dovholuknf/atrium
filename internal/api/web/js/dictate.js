// ── push-to-talk on the desk ────────────────────────────────────────────────
//
// Hold the key (Right Ctrl by default, settings "dictation") or the mic in the header, talk, release.
// The card's room transcribes the clip (m/js/voice.js) and the words go where the focus is. The attached terminal takes
// them only when it has the focus, pasted and then Enter sent, and the chat view's box only when its frame has it. A
// board text box with the focus, such as a card filter, takes them and nothing is sent. Anywhere else the words go on
// the clipboard to paste, transcribed on the first card. The focus is read on press, before the mic button can take it.
// Holding Shift with the key (or the mic) adds the text FOLLOWED BY A NEWLINE inside the same bracketed paste
// instead, which Claude Code keeps in its input, so the person reads it and presses Enter. A runner with no
// bracketed paste gets a space instead, because a bare newline there is Enter. A clip ENDING with the send word
// ("send it", localStorage atrium.dictate.sendword) has it cut off and is sent even with Shift. The room is asked
// first whether it can transcribe, so "not set up" shows on press and not after talking.
//
// RIGHT CTRL waits DICT_ARM_MS before it opens the mic, and any other key in that time or while held cancels, so a
// Ctrl+C typed with the right hand never records. SPACE holds-to-talk only when nothing that takes typing has the
// focus: a held Space in a terminal, a box or on a button is still a space.
const DICT_KEY = "atrium.dictate.key";
const DICT_SHIFT = "atrium.dictate.shift";
const DICT_ARM_MS = 200;
const dictShiftsDown = new Set();
let dictShift = false, dictState = "", dictCard = "", dictWhere = "", dictBox = null, dictArm = 0, dictTick = 0, dictAt = 0, dictDock = null, dictPillTimer = 0;
let dictGen = 0, dictWaitMs = 200000, dictClip = null, dictLock = null, dictLast = null, dictMark = null, dictMarkTimer = 0, dictLockMaxMs = 20000, dictNote = "", dictNoteUntil = 0;

function dictKey() {
  try { return localStorage.getItem(DICT_KEY) || "right-ctrl"; } catch (e) { return "right-ctrl"; }
}

function setDictKey(v) {
  try { localStorage.setItem(DICT_KEY, v); } catch (e) {}
  if (dictDock) dictMicTip(dictDock.querySelector(".dict-mic"));
  paintDictation();
}

// Which Shift adds the words without sending: either one, or only the left or the right.
function dictShiftKey() {
  try { const v = localStorage.getItem(DICT_SHIFT); return v === "ShiftLeft" || v === "ShiftRight" ? v : "any"; }
  catch (e) { return "any"; }
}

function setDictShift(v) {
  try { localStorage.setItem(DICT_SHIFT, v); } catch (e) {}
  if (dictDock) dictMicTip(dictDock.querySelector(".dict-mic"));
  paintDictation();
}

function dictShiftName() {
  const k = dictShiftKey();
  return k === "ShiftLeft" ? "Left Shift" : k === "ShiftRight" ? "Right Shift" : "Shift";
}

// A specific Shift is read from the keys held, because an event only says that some Shift is down.
function dictShiftOn(e) {
  const k = dictShiftKey();
  return k === "any" ? e.shiftKey : dictShiftsDown.has(k);
}

function setDictSendWord(v) {
  try { localStorage.setItem("atrium.dictate.sendword", String(v).trim()); } catch (e) {}
  paintDictation();
}

function dictBoop() {
  try { const v = localStorage.getItem("atrium.dictate.boop"); return v === "off" || v === "blip" ? v : "voice"; } catch (e) { return "voice"; }
}

function setDictBoop(v) {
  try { localStorage.setItem("atrium.dictate.boop", v); } catch (e) {}
  if (window.atriumVoice) window.atriumVoice.boop();
  paintDictation();
}

function dictBoopVol() {
  try { const v = parseInt(localStorage.getItem("atrium.dictate.boopvol"), 10); return v >= 0 && v <= 200 ? v : 100; } catch (e) { return 100; }
}

function setDictBoopVol(v) {
  try { localStorage.setItem("atrium.dictate.boopvol", String(v)); } catch (e) {}
  paintDictation();
}

function dictKeycap(t, cls) {
  return '<span class="key' + (cls ? " " + cls : "") + '">' + t.replace(/[&<>]/g, c => "&#" + c.charCodeAt(0) + ";") + "</span>";
}

// The settings pane: the key map drawn from what is stored, and the pickers marked.
function paintDictation() {
  const map = document.getElementById("dk-map");
  if (!map) return;
  const k = dictKey(), sh = dictShiftName(), word = dictSendWord();
  const ptt = k === "space" ? dictKeycap("Space", "hot") : k === "right-ctrl" ? dictKeycap("Right Ctrl", "hot") : dictKeycap("mic button");
  const row = (what, keys) => '<div class="dk-row"><b>' + what + '</b><div class="dk-keys">' + keys + "</div></div>";
  const then = t => '<span class="dk-then">' + t + "</span>";
  map.innerHTML =
    row("Talk", ptt + then("hold, speak, then") + dictKeycap("release") + then("&rarr; sent with Enter")) +
    row("Type, don't send", ptt + '<span class="dk-plus">+</span>' + dictKeycap(sh) + then("&rarr; text waits on the input line")) +
    (word ? row("Send phrase", dictKeycap("\u201c" + word + "\u201d") + then("said last &rarr; sends even with " + sh)) : "") +
    row("Cancel", dictKeycap("Esc") + then("while talking"));
  for (const [id, v] of [["dk-ptt", k], ["dk-shift", dictShiftKey()]])
    document.querySelectorAll("#" + id + " button").forEach(b => b.classList.toggle("on", b.dataset.v === v));
  const pick = document.getElementById("dk-boop");
  if (pick) pick.value = dictBoop();
  const vol = document.getElementById("dk-boopvol");
  if (vol && document.activeElement !== vol) vol.value = dictBoopVol();
  const volN = document.getElementById("dk-boopvol-n");
  if (volN) volN.textContent = dictBoopVol() + "%";
  const box = document.getElementById("s-dictsend");
  if (box && document.activeElement !== box) box.value = word;
}

// The phrase that ends a dictation and presses Enter. Default "send it", "" turns it off.
function dictSendWord() {
  try { const v = localStorage.getItem("atrium.dictate.sendword"); return v === null ? "send it" : v.trim(); }
  catch (e) { return "send it"; }
}

function dictCode() {
  const k = dictKey();
  return k === "space" ? "Space" : k === "right-ctrl" ? "ControlRight" : "";
}

// Whether the focus is somewhere a Space types or presses something.
function dictTakesSpace(el) {
  if (!el || el === document.body || el === document.documentElement) return false;
  return !!el.closest("input, textarea, select, button, a[href], summary, [contenteditable], [role=button], " +
    "[role=textbox], .xterm, [tabindex]:not([tabindex='-1'])");
}

function dictUI() {
  if (dictDock) return dictDock;
  // A popped-out window hides the header, so there the mic stands beside the bell that took its place in the bar.
  const anchor = document.getElementById(typeof termOnly === "function" && termOnly() ? "t-bell" : "hdrfold");
  if (!anchor) return null;
  dictDock = document.createElement("div");
  dictDock.className = "dict-dock";
  dictDock.innerHTML = '<button type="button" class="dict-mic" aria-label="hold to dictate"><span class="dict-ic">' +
    '<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true"><path d="M12 3a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3zM5 11a7 7 0 0 0 14 0M12 18v3" ' +
    'fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/><path class="dict-slash" d="M4 4l16 16" ' +
    'fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg></span></button>' +
    '<div class="dict-pill" role="status" aria-live="polite" hidden></div>';
  anchor.before(dictDock);
  const mic = dictDock.querySelector(".dict-mic");
  dictMicTip(mic);
  mic.addEventListener("click", e => e.stopPropagation());
  mic.addEventListener("mousedown", e => e.preventDefault());
  mic.addEventListener("pointerdown", e => {
    e.preventDefault();
    if (dictState === "listening") { dictFinish(dictShiftOn(e)); return; }
    mic.setPointerCapture(e.pointerId);
    dictBegin();
  });
  mic.addEventListener("pointerup", e => dictFinish(dictShiftOn(e)));
  mic.addEventListener("pointercancel", () => dictCancel());
  mic.addEventListener("pointermove", e => {
    if (dictState !== "listening") return;
    const r = mic.getBoundingClientRect();
    if (Math.hypot(e.clientX - (r.left + r.width / 2), e.clientY - (r.top + r.height / 2)) > 120) dictCancel();
  });
  return dictDock;
}

function dictMicTip(mic) {
  const k = dictKey();
  const key = k === "space" ? "Space (when no box or terminal has the focus)" : k === "right-ctrl" ? "Right Ctrl" : "";
  mic.dataset.tip = "hold to talk, release to send the words" + (key ? ", or hold " + key : "") +
    ". Hold " + dictShiftName() + " as well to add them to the input line without sending. Transcribed on the card's room, nothing leaves your machines.";
}

// The settings page can test dictation: the same recorder and transcriber, with the words shown in a box.
function dictTesting() {
  const t = document.getElementById("dk-test");
  return !!t && t.offsetParent !== null;
}

function dictTestCard() {
  if (typeof termTask !== "undefined" && termTask) return termTask.id;
  return typeof lastTasks !== "undefined" && lastTasks[0] ? lastTasks[0].id : "";
}

const DICT_COPY_IC = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="5.5" y="5.5" width="8" height="8" rx="1.5"/><path d="M10.5 5.5v-2a1.5 1.5 0 0 0-1.5-1.5H4A1.5 1.5 0 0 0 2.5 3.5V9A1.5 1.5 0 0 0 4 10.5h1.5"/></svg>';

function dictShow(state, html, ms) {
  if (dictTesting()) {
    const tmp = document.createElement("div");
    tmp.innerHTML = html || "";
    document.getElementById("dk-status").textContent = tmp.textContent.trim() || "ready";
    document.getElementById("dk-testmic").classList.toggle("on", state === "listening");
    return;
  }
  const dock = dictUI();
  if (!dock) return;
  dock.dataset.st = state;
  delete dock.dataset.rec;
  if (!state) setTimeout(dictShowRecovered);
  const pill = dock.querySelector(".dict-pill");
  clearTimeout(dictPillTimer);
  pill.innerHTML = html || "";
  pill.hidden = !html;
  if (state === "error" || state === "refused") ms = 3000;
  if (html && ms) dictPillTimer = setTimeout(() => { if (dock.dataset.st === state) dictShow("", ""); }, ms);
}

function dictText(state, text, ms) {
  if (dictTesting()) { dictShow(state, "", 0); document.getElementById("dk-status").textContent = text; return; }
  dictShow(state, "<span></span>", ms);
  dictDock.querySelector(".dict-pill span").textContent = text;
}

// A board text box with the focus, which takes the words before any terminal does.
function dictField() {
  const el = document.activeElement;
  if (!el || el.closest(".xterm") || el.disabled || el.readOnly) return null;
  if (el.isContentEditable || el.tagName === "TEXTAREA") return el;
  return el.tagName === "INPUT" && /^(text|search|url|email|tel|password|number)$/.test(el.type) ? el : null;
}

// Where the words go: whatever has the focus, a board text box, the attached terminal or the open conversation's frame.
function dictTarget() {
  if (dictField()) return "field";
  const el = document.activeElement;
  if (!document.getElementById("terms").hidden && termTask && term && term.element && term.element.contains(el)) return "terminal";
  if (!document.getElementById("chat").hidden && el && el === document.getElementById("chat-frame") && typeof chatId !== "undefined" && chatId) return "chat";
  return "";
}

// With the "mic lock" switch on: the focused text target, else the last one that had the focus, else none. The target
// is locked from the press until the words land.
function dictRemember() {
  const el = document.activeElement;
  if (dictField()) dictLast = { kind: "field", el };
  else if (typeof term !== "undefined" && term && term.element && el && term.element.contains(el)) dictLast = { kind: "terminal", el: term.element };
  else if (el && el === document.getElementById("chat-frame")) dictLast = { kind: "chat", el };
}

function dictLockTarget() {
  const now = dictTarget();
  if (now) return now === "field" ? { kind: "field", el: dictField() } : now === "terminal" ? { kind: "terminal", el: term.element } :
    { kind: "chat", el: document.getElementById("chat-frame") };
  const l = dictLast;
  if (!l || !l.el.isConnected || !l.el.getClientRects().length) return { kind: "none", el: null };
  if (l.kind === "terminal" && (document.getElementById("terms").hidden || !termTask)) return { kind: "none", el: null };
  if (l.kind === "chat" && (document.getElementById("chat").hidden || !chatId)) return { kind: "none", el: null };
  return l;
}

function dictMarkPaint() {
  const lk = dictLock;
  if (!lk || !lk.el) { if (dictMark) dictMark.hidden = true; return; }
  if (!dictMark) {
    dictMark = document.createElement("div");
    dictMark.className = "dict-mark";
    dictMark.setAttribute("role", "status");
    document.body.appendChild(dictMark);
  }
  const listening = dictState === "listening";
  const noting = Date.now() < dictNoteUntil;
  dictMark.classList.toggle("note", noting);
  const s = Math.floor((Date.now() - dictAt) / 1000);
  dictMark.dataset.st = listening ? "listening" : "transcribing";
  dictMark.innerHTML = listening ? '<span class="dot"></span>' : '<span class="spin"></span>';
  dictMark.appendChild(document.createTextNode(noting ? dictNote : listening ? "listening 0:" + String(s).padStart(2, "0") : "transcribing"));
  dictMark.hidden = false;
  const r = lk.el.getBoundingClientRect(), w = dictMark.offsetWidth, h = dictMark.offsetHeight;
  let x = lk.kind === "field" ? r.right - w : r.right - w - 8;
  let y = lk.kind === "field" ? r.bottom + 4 : r.bottom - h - 8;
  if (lk.kind === "field" && y + h > innerHeight) y = r.top - h - 4;
  dictMark.style.left = Math.max(4, Math.min(x, innerWidth - w - 4)) + "px";
  dictMark.style.top = Math.max(4, Math.min(y, innerHeight - h - 4)) + "px";
}

function dictLockOn(t) {
  dictLockOff();
  if (t.kind === "none") return;
  dictLock = t;
  t.el.classList.add("dict-locked");
  dictMarkPaint();
  dictMarkTimer = setInterval(dictMarkPaint, 250);
}

function dictLockOff() {
  clearInterval(dictMarkTimer);
  if (dictLock && dictLock.el) dictLock.el.classList.remove("dict-locked");
  dictLock = null;
  if (dictMark) dictMark.hidden = true;
}

// Typing, pasting, dropping and cutting into the locked target do nothing until the words land. The keys that run the
// dictation itself, and Esc, still work.
function dictLockBlock(e) {
  if (!dictLock || !dictLock.el || !dictLock.el.contains(e.target)) return;
  if (e.type === "keydown" && (e.code === dictCode() || e.code === "ShiftLeft" || e.code === "ShiftRight" || e.key === "Escape")) return;
  if (e.type === "keydown" && dictCode() === "ControlRight" && dictState === "transcribing") return;
  e.preventDefault();
  e.stopImmediatePropagation();
  dictNote = "locked until the words land, Esc cancels";
  dictNoteUntil = Date.now() + 2500;
  dictMarkPaint();
}
for (const ev of ["keydown", "keypress", "beforeinput", "paste", "drop", "cut"]) document.addEventListener(ev, dictLockBlock, true);
document.addEventListener("focusin", dictRemember, true);

// Ctrl+Esc opens the Windows Start menu, so with right Ctrl as the key every other key cancels instead.
function dictCancelHint() {
  return dictCode() === "ControlRight" ? "any other key cancels" : "Esc cancels";
}

function dictListening() {
  const s = Math.floor((Date.now() - dictAt) / 1000);
  dictShow("listening", '<span class="dot"></span><span class="lvl"><i></i><i></i><i></i><i></i></span> listening 0:' +
    String(s).padStart(2, "0") + ': <span class="hint">' +
    (dictWhere === "clipboard" || dictWhere === "none" ? "release to copy, " + dictCancelHint() : "release to send, hold " + dictShiftName() + " to add lines, " + dictCancelHint()) + '</span>');
}

function dictBegin() {
  if (dictState) return;
  const why = window.atriumVoice ? window.atriumVoice.blocked() : "The recorder did not load.";
  if (why) {
    if (dictTesting()) { dictText("error", why); return; }
    dictShow("refused", '<span class="dict-why"></span><button type="button" class="x" aria-label="dismiss">&#10005;</button>');
    const pill = dictDock.querySelector(".dict-pill");
    pill.querySelector(".dict-why").textContent = why;
    pill.querySelector(".x").onclick = () => dictShow("", "");
    return;
  }
  const testing = dictTesting();
  const lockOn = !testing && flagOn("miclock");
  const lockT = lockOn ? dictLockTarget() : null;
  dictWhere = lockT ? lockT.kind : dictTarget() || "clipboard";
  if ((testing || dictWhere === "field" || dictWhere === "clipboard" || dictWhere === "none") && !dictTestCard()) { dictText("error", "no card to transcribe on", 3000); return; }
  dictState = "listening";
  const gen = ++dictGen;
  delete dictDock.dataset.denied;
  dictBox = dictWhere === "field" ? (lockT ? lockT.el : dictField()) : null;
  dictCard = testing || dictBox || dictWhere === "clipboard" || dictWhere === "none" ? dictTestCard() : dictWhere === "chat" ? chatId : termTask.id;
  dictAt = Date.now();
  if (lockT && lockT.kind !== "none") dictLockOn(lockT);
  dictListening();
  dictTick = setInterval(dictListening, 500);
  window.atriumVoice.ready(dictCard).then(off => {
    if (!off || dictState !== "listening" || gen !== dictGen) return;
    dictReset();
    dictLockOff();
    window.atriumVoice.cancel();
    if (dictTesting()) { dictText("error", off); return; }
    dictShow("refused", '<span class="why"></span><button type="button" class="x" aria-label="dismiss">&#10005;</button>');
    const pill = dictDock.querySelector(".dict-pill");
    pill.querySelector(".why").textContent = off;
    pill.querySelector(".x").onclick = () => dictShow("", "");
  });
  window.atriumVoice.start().catch(err => {
    if (dictState !== "listening" || gen !== dictGen) return;
    dictReset();
    dictLockOff();
    if (err && err.name === "NotAllowedError") dictDock.dataset.denied = "1";
    dictText("error", err.message, 6000);
  });
}

function dictReset() {
  dictState = "";
  clearInterval(dictTick);
}

function dictCancel() {
  if (!dictState) return;
  if (dictState === "transcribing" && dictClip) {
    dictClip.cancelled = true;
    dictReset();
    dictLockOff();
    dictShow("", "");
    return;
  }
  dictGen++;
  dictReset();
  dictLockOff();
  window.atriumVoice.cancel();
  dictShow("", "");
}

// Words that were not put anywhere stay in a pill until the person copies or dismisses them. Nothing is copied unasked,
// and no key dismisses it.
function dictKeep(text, why, copied) {
  dictShow("kept", '<div class="dict-kh"><span class="dict-title"></span><button type="button" class="x" aria-label="dismiss">&#10005;</button></div>' +
    '<div class="dict-words"></div><div class="dict-ka"><button type="button" class="copy">'+DICT_COPY_IC+'Copy to clipboard</button></div>');
  const pill = dictDock.querySelector(".dict-pill");
  pill.querySelector(".dict-title").textContent = copied ? why : why + ":";
  pill.querySelector(".dict-words").textContent = text;
  if (copied) pill.querySelector(".dict-ka").hidden = true;
  pill.querySelector(".x").onclick = () => dictShow("", "");
  pill.querySelector(".copy").onclick = async () => {
    try { await navigator.clipboard.writeText(text); } catch (e) {
      pill.querySelector(".dict-title").textContent = "the clipboard refused the words, so select them here:";
      return;
    }
    dictKeep(text, "copied to clipboard", true);
  };
}

// What the page's test box says about a clip: the words, whether the type-don't-send key was held, whether the send
// phrase ended it, what would have happened, and the timing line the phone shows.
function dictTestShow(text, shiftHeld, any) {
  const sendWord = dictSendWord();
  const cut = sendWord ? text.replace(new RegExp("[\\s,.;:!?-]*\\b" + sendWord.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") +
    "[\\s.,!?]*$", "i"), "") : text;
  const phrase = any && cut !== text;
  const t = window.atriumVoice.timing(), s = x => ((x || 0) / 1000).toFixed(1) + "s";
  document.getElementById("dk-box").textContent = any ? cut || "(only the send phrase)" : "(too short to be speech)";
  document.getElementById("dk-result").textContent = !any ? "" :
    dictShiftName() + ": " + (shiftHeld ? "held" : "not held") + ". Send phrase: " + (phrase ? "heard" : "not heard") +
    ". Would have: " + (!shiftHeld || phrase ? "typed and sent" : "typed, not sent") + "." +
    (t ? " convert " + s(t.convert) + ", trip " + s(t.trip) + ", whisper " + s(t.whisper) + ", " + t.kb + " KB." : "");
}

// The Enter waits for the runner to show the paste, because an Ink input reads an Enter that beats its own redraw as part of the text.
function dictEnter(card, until) {
  setTimeout(() => {
    if (!termTask || termTask.id !== card) return;
    if (pasteFlights.size && Date.now() < until) { dictEnter(card, until); return; }
    sendInput("\r");
  }, 250);
}

async function dictFinish(linesOnly) {
  if (dictState !== "listening") return;
  dictReset();
  dictState = "transcribing";
  dictMarkPaint();
  const card = dictCard, gen = dictGen, lk = dictLock, clip = dictClip = { cancelled: false, copy: false };
  dictShow("transcribing", 'transcribing <span class="hint">' + dictCancelHint() + '</span><button type="button" class="copy">'+DICT_COPY_IC+'Copy instead</button>');
  const copyBtn = dictDock && dictDock.querySelector(".dict-pill .copy");
  if (copyBtn) copyBtn.onclick = () => {
    clip.cancelled = clip.copy = true;
    dictReset();
    dictLockOff();
    dictShow("transcribing", 'transcribing <span class="hint">the words will be copied</span>');
  };
  let text = "";
  const cap = setTimeout(() => { if (lk && dictLock === lk) dictLockOff(); }, dictLockMaxMs);
  try {
    text = await Promise.race([window.atriumVoice.stop(card), new Promise((_, no) =>
      setTimeout(() => no(new Error("the transcription took too long, so nothing was typed")), dictWaitMs))]);
    if (dictClip === clip) { dictClip = null; if (dictState === "transcribing") dictState = ""; }
    if (dictLock === lk) dictLockOff();
    if (clip.cancelled) {
      if (text && !dictTesting()) {
        if (clip.copy) {
          let ok = true;
          try { await navigator.clipboard.writeText(text); } catch (e) { ok = false; }
          if (ok) { dictKeep(text, "copied to clipboard", true); return; }
        }
        dictKeep(text, "pasting was cancelled, so the words were not sent");
      } else if (clip.copy) dictShow("", "");
      return;
    }
    if (!text) { dictShow("", ""); if (dictTesting()) dictTestShow("", linesOnly, false); return; }
    if (dictTesting()) { dictTestShow(text, linesOnly, true); dictShow("", ""); return; }
    if (dictWhere === "field") {
      const box = dictBox;
      dictBox = null;
      if (!box.isConnected) {
        dictKeep(text, "the text box closed");
        return;
      }
      box.focus();
      if (!document.execCommand("insertText", false, text)) {
        box.setRangeText(text, box.selectionStart, box.selectionEnd, "end");
        box.dispatchEvent(new Event("input", { bubbles: true }));
      }
      dictShow("", "");
      return;
    }
    if (dictWhere === "none") {
      const sendWord = dictSendWord();
      const cut = sendWord ? text.replace(new RegExp("[\\s,.;:!?-]*\\b" + sendWord.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") +
        "[\\s.,!?]*$", "i"), "") : text;
      if (cut) dictKeep(cut, "no text field focused");
      else dictShow("", "");
      return;
    }
    if (dictWhere === "clipboard") {
      const sendWord = dictSendWord();
      const cut = sendWord ? text.replace(new RegExp("[\\s,.;:!?-]*\\b" + sendWord.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") +
        "[\\s.,!?]*$", "i"), "") : text;
      if (!cut) { dictShow("", ""); return; }
      try { await navigator.clipboard.writeText(cut); } catch (e) {
        dictShow("kept", '<span class="why"></span><button type="button" class="x" aria-label="dismiss">&#10005;</button>');
        const pill = dictDock.querySelector(".dict-pill");
        pill.querySelector(".why").textContent = "the clipboard refused the words, so copy them from here: " + cut;
        pill.querySelector(".x").onclick = () => dictShow("", "");
        return;
      }
      dictText("copied", "the words are on the clipboard, so paste them", 5000);
      return;
    }
    if (dictWhere === "chat") {
      const f = document.getElementById("chat-frame");
      if (!f || chatId !== card) {
        dictKeep(text, "the conversation changed");
        return;
      }
      f.contentWindow.postMessage({ atriumDictate: text }, location.origin);
      dictShow("", "");
      return;
    }
    if (!termTask || termTask.id !== card) {
      dictKeep(text, "the terminal changed");
      return;
    }
    const sendWord = dictSendWord();
    const cut = sendWord ? text.replace(new RegExp("[\\s,.;:!?-]*\\b" + sendWord.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") +
      "[\\s.,!?]*$", "i"), "") : text;
    const send = !linesOnly || cut !== text;
    const bracketed = (term && term.modes && term.modes.bracketedPasteMode) || !!termCaps.bracketed_paste;
    try {
      if (cut) sendPasteText(cut + (send ? "" : bracketed ? "\n" : " "));
      if (send) dictEnter(card, Date.now() + 3000);
    } catch (e) {
      dictKeep(text, "sending failed");
      return;
    }
    dictShow("", "");
  } catch (err) {
    if (dictClip === clip) { dictClip = null; if (dictState === "transcribing") dictState = ""; }
    if (dictLock === lk) dictLockOff();
    if (clip.cancelled || gen !== dictGen) return;
    dictText("error", "dictation: " + err.message, 6000);
  } finally {
    clearTimeout(cap);
    if (lk && dictLock === lk) dictLockOff();
  }
}

document.addEventListener("keydown", e => {
  if (!flagOn("mic")) return;
  const code = dictCode();
  if (dictState && (e.key === "Escape" || dictState === "transcribing" && code === "ControlRight" && e.code !== code)) { e.preventDefault(); e.stopPropagation(); dictCancel(); return; }
  if (e.code === "ShiftLeft" || e.code === "ShiftRight") {
    dictShiftsDown.add(e.code);
    if ((dictArm || dictState === "listening") && dictShiftOn(e)) dictShift = true;
    return;
  }
  if (e.code !== code) {
    if (dictArm) { clearTimeout(dictArm); dictArm = 0; }
    if (dictState === "listening" && code === "ControlRight") dictCancel();
    return;
  }
  if (code === "Space") {
    if (e.ctrlKey || e.altKey || e.metaKey || e.shiftKey || dictTakesSpace(document.activeElement)) return;
    e.preventDefault();
  }
  if (e.repeat || dictArm || dictState) return;
  dictShift = dictShiftOn(e);
  dictArm = setTimeout(() => { dictArm = 0; dictBegin(); }, DICT_ARM_MS);
}, true);

document.addEventListener("keyup", e => {
  if (e.code === "ShiftLeft" || e.code === "ShiftRight") dictShiftsDown.delete(e.code);
  if (e.code !== dictCode()) return;
  if (dictArm) { clearTimeout(dictArm); dictArm = 0; return; }
  if (dictState === "listening") { if (e.code === "Space") e.preventDefault(); dictFinish(dictShift || dictShiftOn(e)); }
}, true);

window.addEventListener("blur", () => {
  dictShiftsDown.clear();
  if (dictArm) { clearTimeout(dictArm); dictArm = 0; }
  if (dictState === "listening") dictCancel();
});

// Words from a clip sent again after a reload stay in localStorage until copied or dismissed, and are never typed.
const DICT_RECOVERED = "atrium.dictate.recovered";

function dictRecovered() {
  try { const v = JSON.parse(localStorage.getItem(DICT_RECOVERED) || "[]"); return Array.isArray(v) ? v : []; } catch (e) { return []; }
}

function dictRecoveredClear() {
  try { localStorage.removeItem(DICT_RECOVERED); } catch (e) {}
}

function dictShowRecovered() {
  const got = dictRecovered();
  if (!got.length || !dictUI()) return;
  if (dictState || dictTesting() || (dictDock.dataset.st && !dictDock.dataset.rec)) {
    clearTimeout(dictShowRecovered.t);
    dictShowRecovered.t = setTimeout(dictShowRecovered, 2000);
    return;
  }
  const text = got.join("\n\n");
  dictKeep(text, got.length === 1 ? "words from a clip sent again after the page reloaded" : "words from " + got.length + " clips sent again after the page reloaded");
  dictDock.dataset.rec = "1";
  const pill = dictDock.querySelector(".dict-pill");
  pill.querySelector(".x").onclick = () => { dictRecoveredClear(); dictShow("", ""); };
  pill.querySelector(".copy").onclick = async () => {
    try { await navigator.clipboard.writeText(text); } catch (e) {
      pill.querySelector(".dict-title").textContent = "the clipboard refused the words, so select them here:";
      return;
    }
    dictRecoveredClear();
    dictKeep(text, "copied to clipboard", true);
  };
}

function dictOnRecovered(text) {
  if (!text) return;
  try { localStorage.setItem(DICT_RECOVERED, JSON.stringify(dictRecovered().concat(text))); } catch (e) {}
  dictShowRecovered();
}

window.addEventListener("atrium-voice-pending", e => {
  const d = e.detail || {};
  const ic = dictUI() && dictDock.querySelector(".dict-ic");
  if (ic) {
    if (d.pending) ic.dataset.pending = d.pending; else delete ic.dataset.pending;
    const mic = dictDock.querySelector(".dict-mic");
    dictMicTip(mic);
    if (d.pending) mic.dataset.tip = d.pending + (d.pending === 1 ? " clip is" : " clips are") + " kept here until the hub answers, and sent again. " + mic.dataset.tip;
  }
  if (d.retry && dictState === "transcribing" && !dictTesting()) {
    const hint = dictDock.querySelector(".dict-pill .hint");
    if (hint) hint.textContent = "the hub is not answering, sending again (" + d.retry + "), the clip is kept";
  }
});

document.addEventListener("DOMContentLoaded", () => {
  dictUI();
  // Set here and not at load: the board bundles this file ahead of m/js/voice.js and m/js/compose.js.
  if (window.atriumVoice) window.atriumVoice.onRecovered = dictOnRecovered;
  dictShowRecovered();
  const mic = document.getElementById("dk-testmic");
  if (!mic) return;
  mic.addEventListener("pointerdown", e => { e.preventDefault(); mic.setPointerCapture(e.pointerId); dictBegin(); });
  mic.addEventListener("pointerup", e => dictFinish(dictShiftOn(e)));
  mic.addEventListener("pointercancel", () => dictCancel());
});
if (document.readyState !== "loading") dictUI();
