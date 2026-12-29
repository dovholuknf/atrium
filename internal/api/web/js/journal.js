// The Journal tab of the notifications tray: yesterday, today and the week, two reports, and the 07:30 prompt. Behind the
// `journal` flag. The reports are built on the hub (GET /_hub/journal) and drawn here as they came.
let journalMode = "today";
let journalGroup = "dovholuknf";
let journalData = null;
const JOURNAL_ASKED_KEY = "atrium.journal.asked";

function journalDay() { return new Date().toLocaleDateString("sv"); }

function journalPromptDue() {
  const n = new Date();
  if (n.getHours() * 60 + n.getMinutes() < 7 * 60 + 30) return false;
  try { return localStorage.getItem(JOURNAL_ASKED_KEY) !== journalDay(); } catch (e) { return false; }
}

function journalMd(md) {
  let list = false, out = "";
  const close = () => { if (list) { out += "</ul>"; list = false; } };
  String(md || "").split("\n").forEach(l => {
    if (l.startsWith("# ")) { close(); out += `<h3 class="jr-t">${esc(l.slice(2))}</h3>`; }
    else if (l.startsWith("## ")) { close(); out += `<h4 class="jr-h">${esc(l.slice(3))}</h4>`; }
    else if (l.startsWith("- ")) { if (!list) { out += "<ul>"; list = true; } out += `<li>${esc(l.slice(2))}</li>`; }
  });
  close();
  return out;
}

function journalParks() {
  const ps = ((journalData && journalData.park) || []).filter(p => p.group === journalGroup);
  if (!ps.length) return "";
  return `<h4 class="jr-h">Park now</h4>` + ps.map(p =>
    `<div class="jr-park"><span>${esc(p.name)}, quiet ${p.days} days</span><button data-park="${esc(p.card)}">park</button></div>`).join("");
}

function journalPaint() {
  const host = document.getElementById("journal-panel");
  if (!host) return;
  const seg = (items, cur, attr) => items.map(m =>
    `<button class="jr-seg${m === cur ? " on" : ""}" ${attr}="${m}">${m}</button>`).join("");
  const body = !journalData ? `<p class="jr-mut">loading</p>`
    : journalData.error ? `<p class="jr-mut">${esc(journalData.error)}</p>`
    : journalMd((journalData.reports || {})[journalGroup]) + journalParks();
  const ask = journalPromptDue()
    ? `<div class="jr-ask">07:30 Generate today's report? <button data-ask="yes">generate</button><button data-ask="later">later</button></div>` : "";
  setHTML(host, ask + `<div class="jr-bar">${seg(["yesterday", "today", "week"], journalMode, "data-mode")}<span class="jr-gap"></span>${
    seg(["dovholuknf", "openziti"], journalGroup, "data-group")}</div>${body}`);
  host.querySelectorAll("[data-mode]").forEach(b => { b.onclick = () => { journalMode = b.dataset.mode; journalLoad(); }; });
  host.querySelectorAll("[data-group]").forEach(b => { b.onclick = () => { journalGroup = b.dataset.group; journalPaint(); }; });
  host.querySelectorAll("[data-ask]").forEach(b => {
    b.onclick = () => {
      if (b.dataset.ask === "yes") { try { localStorage.setItem(JOURNAL_ASKED_KEY, journalDay()); } catch (e) {} journalMode = "today"; journalLoad(); }
      else journalPaint();
    };
  });
  host.querySelectorAll("[data-park]").forEach(b => {
    b.onclick = async () => { await parkNow(b.dataset.park); journalLoad(); };
  });
}

async function journalLoad() {
  journalData = null;
  journalPaint();
  try { journalData = await api(`/_hub/journal?mode=${journalMode}`); }
  catch (e) { journalData = { error: e.message || "the journal did not load" }; }
  journalPaint();
}

function journalShow(on) {
  const panel = document.getElementById("journal-panel"), list = document.getElementById("toastlog-list");
  const tab = document.getElementById("toastlog-journal");
  if (!panel || !list) return;
  panel.hidden = !on;
  list.hidden = on;
  if (tab) tab.setAttribute("aria-pressed", String(on));
  if (on) journalLoad();
}

function journalToggle() {
  const panel = document.getElementById("journal-panel");
  journalShow(!!panel && panel.hidden);
}

function journalFlag() {
  const on = typeof flagOn === "function" && flagOn("journal");
  const tab = document.getElementById("toastlog-journal");
  if (tab) tab.hidden = !on;
  if (!on) journalShow(false);
}

window.addEventListener("emerging", journalFlag);
journalFlag();
