// What the board has told you, kept, because a toast is gone in a few seconds. This wraps `toast`, so it has to be
// loaded after `toasts.js`.

// How many to keep. Enough to cover a session's worth of missed alerts and
// small enough that the list is readable and localStorage stays trivial.
const TOASTLOG_MAX = 200;
const TOASTLOG_KEY = "atrium.toastlog";

// In this browser and not on the daemon, because what you were told is a fact about this screen.
function toastLog() {
  try { return JSON.parse(localStorage.getItem(TOASTLOG_KEY) || "[]"); }
  catch (e) { return []; }
}

function saveToastLog(list) {
  try { localStorage.setItem(TOASTLOG_KEY, JSON.stringify(list.slice(-TOASTLOG_MAX))); }
  catch (e) {}
}

// Records one line into the durable log and repaints the badge. A repeat bumps the last entry. Apart from showing
// anything, so a desktop notification can record through `logNotification`. The kind of alert is set by `notify` for
// the length of its call, and never read from the title, which an agent can set.
let logKind = "";
function recordToLog(title, body, goTo, key, taskFor, growl) {
  const list = toastLog();
  const last = list[list.length - 1];
  const kind = logKind;
  const sig = kind + " " + title + " " + (body || "");
  // One card's alert of one kind is one row whatever its minute count says, so digits are not part of the key.
  const mk = taskFor ? taskFor + " " + sig.replace(/\d+/g, "#") : "";
  const at = mk ? list.findIndex(e => e.taskFor && e.taskFor + " " + e.sig.replace(/\d+/g, "#") === mk) : -1;
  if (at >= 0 && at < list.length - 1) list.push(list.splice(at, 1)[0]);
  const same = at >= 0 ? list[list.length - 1] : last && last.sig === sig ? last : null;
  if (same) {
    if (growl) same.growl = growl;
    if (taskFor) same.taskFor = taskFor;
    same.sig = sig;
    same.title = title;
    same.body = body || "";
    same.n = (same.n || 1) + 1;
    same.at = Date.now();
  } else {
    // `key` is the pending request a permission toast points at.
    list.push({ sig, title, body: body || "", goTo: goTo || "", taskFor: taskFor || "",
      key: key || "", growl: growl || "", kind, at: Date.now(), n: 1 });
  }
  saveToastLog(list);
  paintToastLogBadge();
}

// A desktop notification goes into the log too. The operating system draws it, so the wrapper below never sees it.
function logNotification(title, body, goTo, key, taskFor) {
  recordToLog(title, body, goTo, key, taskFor);
}

function trayIsOpen() {
  const dlg = document.getElementById("toastlog");
  return !!dlg && dlg.open;
}

// The tray's clear takes down the toasts on screen and the ones waiting. A hub gate toast is sticky and stays.
function dismissToasts() {
  toastQueue.length = 0;
  document.querySelectorAll("#toasts .toast:not(.sticky)").forEach(el => el.dismiss && el.dismiss());
}

// The real one, held before it is replaced.
const rawToast = toast;

// eslint-disable-next-line no-func-assign
toast = function (title, body, goTo, key, taskFor) {
  // Recorded before it is shown, so a toast that throws is still in the list.
  recordToLog(title, body, goTo, key, taskFor);
  if (trayIsOpen()) { openToastLog(); return phoneToastStub; }
  // A phone nudges the bell instead of drawing a box over the terminal. See js/phone-bell.js.
  if (phoneToasts()) { nudgeBell("bell"); return phoneToastStub; }
  return rawToast(title, body, goTo, key, taskFor);
};

// A toast that confirms what you just did, on a screen you are looking at, is not a thing you missed, so it is
// shown and not logged.
function toastUnlogged(title, body) {
  if (phoneToasts()) { nudgeBell("bell"); return phoneToastStub; }
  return rawToast(title, body);
}

// How many have arrived since you last looked. Stored and not counted, because the list is trimmed.
function toastLogSeen() {
  return Number(localStorage.getItem(TOASTLOG_KEY + ".seen") || 0);
}

function paintToastLogBadge() {
  const list = toastLog();
  const seen = toastLogSeen();
  const unseen = list.filter(t => t.at > seen).length;
  const blocked = (typeof lastTasks === "undefined" ? [] : lastTasks).some(isBlocker);
  // The header's bell, and the one a popped-out window carries on its terminal bar.
  ["toastlog-open", "t-bell"].forEach(id => {
    const btn = document.getElementById(id);
    if (!btn) return;
    btn.classList.toggle("has", unseen > 0);
    // Red for as long as a card is blocked, whether or not the log was opened.
    btn.classList.toggle("blocked-now", blocked);
    const n = btn.querySelector(".count");
    if (n) n.textContent = unseen > 99 ? "99+" : (unseen || "");
  });
  if (typeof phoneBellPaint === "function") phoneBellPaint();
}

// The copy icon says it worked by changing colour, because a toast would add a row to this log. Not through `copyText`,
// which writes a word over the button.
async function copyLogRow(btn, text) {
  let ok = true;
  try {
    await navigator.clipboard.writeText(text);
  } catch (e) {
    ok = false;
  }
  btn.classList.add(ok ? "copied" : "failed");
  btn.dataset.tip = ok ? "copied" : "could not copy";
  setTimeout(() => {
    btn.classList.remove("copied", "failed");
    btn.dataset.tip = "copy this entry";
  }, 1400);
}

// The growler whose remind-me options are open in the bell.
let tlRemindOpen = "";

prefLive(TOASTLOG_KEY + "*", () => paintToastLogBadge());

function openToastLog() {
  const list = toastLog().slice().reverse();
  const host = document.getElementById("toastlog-list");
  if (!host) return;
  const seen = toastLogSeen();
  // A growler that is still open or reminded gets its control on its newest row only; an ended one gets none.
  const lined = new Set();
  const remind = t => {
    if (!t.growl || lined.has(t.growl) || typeof growlSet === "undefined") return "";
    const g = growlSet.find(x => x.id === t.growl);
    if (!g) return "";
    lined.add(t.growl);
    if (g.state === "snoozed") return `<span class="tlremind">${esc(growlRemindIn(g))}</span>`;
    if (g.state !== "open") return "";
    if (g.must_ack) return `<button class="tlremind" data-remind="ack">acknowledge</button>`;
    return tlRemindOpen === g.id
      ? GROWL_SNOOZES.map(s => `<button class="tlremind" data-remind="${s[1]}">${s[0]}</button>`).join("")
      : `<button class="tlremind" data-remind="menu">remind me</button>`;
  };
  // A card's newest question row carries the peek's needs-you control (`peekQuestionsHtml`, js/peek-answers.js), drawn
  // from the live card.
  const asked = new Set();
  const questions = t => {
    if (!t.taskFor || !/ asked (a question|\d+ questions)$/.test(t.title) || asked.has(t.taskFor)) return "";
    asked.add(t.taskFor);
    const card = typeof peekCard === "function" ? peekCard(t.taskFor) : null;
    if (!card || typeof peekQuestionsHtml !== "function") return "";
    const open = card.seen && card.seen.answered === false && (card.seen.open_questions || []).length;
    return open ? `<div class="tlq">${peekQuestionsHtml(card)}</div>` : `<span class="tlans">answered</span>`;
  };
  // Blockers are pinned above the log, one row per card still blocked. Built from the live cards, so a handled one
  // leaves nothing pinned.
  const pinned = (typeof lastTasks === "undefined" ? [] : lastTasks).filter(isBlocker).map(t =>
    `<div class="tlrow blocker pinned clickable" data-task="${esc(t.id)}">
      <div class="tlwhen">BLOCKED</div>
      <div class="tlwhat">
        <b>${esc(t.display_title || t.id)}</b>
        <span class="tlbody" data-tip="${esc(blockerReason(t))}">${esc(blockerReason(t))}</span>
        ${t.supervised && !t.offline ? `<span class="tlremits"><button class="tlremind tlattach" data-attach="${esc(t.id)}">attach</button></span>` : ""}
      </div>
    </div>`).join("");
  setHTML(host, pinned + (list.length
    ? list.map(t => {
        // What the copy button hands to the clipboard: the title, then the body on a second line.
        const clip = t.title + (t.body ? "\n" + t.body : "");
        const qs = questions(t);
        const arg = JSON.stringify(clip).replace(/'/g, "&#39;");
        const gone = t.kind === "blocker" && t.taskFor ? blockerGone(t.taskFor, t.body) : "";
        return `<div class="tlrow${t.at > seen ? " fresh" : ""}${t.kind === "blocker" ? " blocker" : ""}${gone ? " resolved" : ""}"${
          gone ? ` data-gone="${esc(gone)}"` : ""}${
          t.taskFor ? ` data-task="${esc(t.taskFor)}"` : ""}${
          t.goTo ? ` data-goto="${esc(t.goTo)}"` : ""}${
          t.key ? ` data-key="${esc(t.key)}"` : ""}>
          <div class="tlwhen">${esc(shortWhen(t.at))}</div>
          <div class="tlwhat">
            <b class="tlbody" data-tip="${esc(t.title)}">${esc(t.title)}${t.n > 1 ? ` <span class="tltimes">×${t.n}</span>` : ""}</b>
            ${t.body && !/class="peek-qa"/.test(qs) ? `<span class="tlbody" data-tip="${esc(t.body)}">${esc(t.body)}</span>` : ""}
            ${gone ? `<span class="tlresolved">resolved: ${esc(gone)}</span>` : ""}
            ${qs}
            ${(r => r ? `<span class="tlremits" data-growl="${esc(t.growl)}">${r}</span>` : "")(remind(t))}
          </div>
          <button class="tlcopy copybit" data-tip="copy this entry" aria-label="copy this entry"
            onclick='event.stopPropagation();copyLogRow(this, ${arg})'>${copyIcon()}</button>
        </div>`;
      }).join("")
    : ""));

  // A row goes where its toast would have gone, through the same `landOnAlert`. Through `data-` attributes and not
  // inline handlers, because a permission key is not safe in a JavaScript string.
  host.querySelectorAll(".tlremind[data-remind]").forEach(b => {
    b.onclick = async e => {
      e.stopPropagation();
      const id = b.closest(".tlremits").dataset.growl;
      if (b.dataset.remind === "menu") { tlRemindOpen = tlRemindOpen === id ? "" : id; openToastLog(); return; }
      const g = growlSet.find(x => x.id === id);
      tlRemindOpen = "";
      if (g && b.dataset.remind === "ack") await growlPost(g, { do: "ack" }, false);
      else if (g) await growlRemind(g, Number(b.dataset.remind));
      openToastLog();
    };
  });
  host.querySelectorAll(".tlattach").forEach(b => {
    b.onclick = async e => {
      e.stopPropagation();
      if (!await closeOpenDialogs()) return;
      attachTask(b.dataset.attach);
    };
  });
  host.querySelectorAll(".tlrow").forEach(r => {
    const task = r.dataset.task, go = r.dataset.goto, key = r.dataset.key;
    // setHTML keeps the row node, so a row that opens nothing would keep the handler of the row painted there before.
    r.onclick = null;
    if (!task && !go && !key) return;
    r.classList.add("clickable");
    r.onclick = async e => {
      if (e.target.closest(".peek-qa, .qa-fly")) return;
      if (r.dataset.gone === "the card has exited") {
        const note = r.querySelector(".tlresolved");
        if (note) note.textContent = "this card has exited, there is nothing to open";
        return;
      }
      // Closes the tray and anything else open, and refuses when a form has unsaved edits, so the row stays clickable.
      if (!await closeOpenDialogs()) return;
      landOnAlert(task || "", go || "", key || "");
    };
  });

  // Marked read on OPEN rather than on close, so the highlight says what was
  // new when you got here and does not clear under you while you read it.
  try { localStorage.setItem(TOASTLOG_KEY + ".seen", String(Date.now())); } catch (e) {}
  // `showModal` on an open dialog throws.
  const dlg = document.getElementById("toastlog");
  if (!dlg.open) dlg.showModal();
  const hdr = document.querySelector("header");
  dlg.style.setProperty("--tray-top", (hdr ? Math.max(0, Math.round(hdr.getBoundingClientRect().bottom)) : 0) + "px");
  paintToastLogBadge();
}

// Why a logged blocker no longer needs anyone, or "" while its card is still held at the prompt.
function blockerGone(taskFor, body) {
  if (typeof lastTasks === "undefined" || !tasksLoaded) return "";
  const c = lastTasks.find(x => sameCard(x.id, taskFor));
  if (!c) return "the card has exited";
  if (over(c)) return "the card has exited";
  if (!isBlocker(c)) return "it is running now";
  return (body || "").startsWith(blockerReason(c)) ? "" : "it moved on";
}

// The poll has new cards: a question answered elsewhere stops asking in an open tray. Not while the flyout is on.
function trayQuestionsMoved() {
  if (typeof peekAskMoved === "function") peekAskMoved();
  const dlg = document.getElementById("toastlog");
  if (!dlg || !dlg.open || !dlg.querySelector(".peek-qa") || document.querySelector(".qa-fly.on")) return;
  openToastLog();
}

// Clearing is the last thing you do with the tray, so it closes it too.
function clearToastLog() {
  dismissToasts();
  saveToastLog([]);
  setHTML(document.getElementById("toastlog-list"), "");
  document.getElementById("toastlog").close();
  paintToastLogBadge();
}

// A time somebody can read at a glance. Today is a clock, older is a date:
// "11:54" answers "was that just now" and a date answers "was that today".
function shortWhen(ms) {
  const d = new Date(ms);
  const now = new Date();
  const sameDay = d.toDateString() === now.toDateString();
  const hh = String(d.getHours()).padStart(2, "0");
  const mm = String(d.getMinutes()).padStart(2, "0");
  if (sameDay) return `${hh}:${mm}`;
  return `${d.getMonth() + 1}/${d.getDate()} ${hh}:${mm}`;
}

addEventListener("DOMContentLoaded", paintToastLogBadge);
