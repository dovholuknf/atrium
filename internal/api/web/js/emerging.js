// ── emerging features ────────────────────────────────────
// One switch for each area that is not finished, kept on the hub at /v1/flags so every browser and origin reads the same.
// Off by default. Loaded by the board and the phone page.
const EMERGING_KEY = "atrium.emerging";
const FLAGS_KEY = "atrium.flags";
const FLAGS_HUB_KEY = "atrium.flags.hub";
const EMERGING_AREAS = ["board", "stack", "history", "audit", "items", "pulls", "hubrepos", "backlog", "hubdocs", "ciloop"];
const EMERGING_VIEWS = ["board", "stack", "history", "audit", "items", "pulls", "hubrepos", "backlog", "ciloop"];
const EMERGING_PLAIN_TABS = ["board", "stack", "history", "ciloop"];

// The hub's answer as last read, or what this browser kept before, only so the first paint before /v1/flags answers is
// not every default.
function flagsCached() {
  try { const v = localStorage.getItem(FLAGS_HUB_KEY); if (v !== null) return JSON.parse(v) || {}; } catch (e) {}
  return flagsLocal();
}

let flagsHub = flagsCached();

// A browser that had the old single "unfinished tabs" switch on brings it over for every area it had not set.
function emergingLegacy() {
  try { return localStorage.getItem(EMERGING_KEY) === "1"; } catch (e) { return false; }
}

function areaOn(name) {
  return flagsRead()[name] === true;
}

function emergingOn() {
  return EMERGING_AREAS.some(areaOn);
}

function emergingTabs() {
  EMERGING_PLAIN_TABS.forEach(v => { const t = document.querySelector('.tab[data-view="' + v + '"]'); if (t) t.hidden = !areaOn(v); });
}

function emergingApply() {
  document.documentElement.toggleAttribute("data-emerging", emergingOn());
  document.querySelectorAll("input[data-flag]").forEach(b => { b.checked = flagOn(b.dataset.flag); });
  emergingTabs();
  if (typeof paintAuditTab === "function") paintAuditTab();
  if (typeof paintItemsTab === "function") paintItemsTab();
  if (typeof paintHubReposTab === "function") paintHubReposTab();
  if (typeof paintBacklogTab === "function") paintBacklogTab();
  const pt = document.querySelector('.tab[data-view="pulls"]');
  const on = areaOn("pulls");
  if (pt) {
    pt.hidden = !(on && typeof pulls !== "undefined" && pulls.loaded);
    if (on && typeof loadPulls === "function") loadPulls();
  }
  window.dispatchEvent(new Event("emerging"));
  const cur = document.querySelector(".tab.on");
  if (cur && (cur.hidden || viewOff(cur.dataset.view)) && typeof switchView === "function") switchView("terms");
}

function emergingSet(on) {
  const f = flagsRead();
  EMERGING_AREAS.forEach(a => { f[a] = !!on; });
  flagsSave(f);
}

document.documentElement.toggleAttribute("data-emerging", emergingOn());
emergingTabs();

// On/off switches for finished parts of the board.
const FLAGS = ["walk", "queue", "chat", "usage", "chatter", "pathlinks", "mic", "popout", "lastread", "artifacts", "answers",
  "replies", "seen", "switcher", "paste", "attention", "headsup", "roomoff", "waitchip", "gatebar", "replytime", "stalls", "park", "takeover", "previews", "trash", "chatbar", "panechat", "markup"];
const FLAGS_DEFAULT_OFF = ["walk", "queue", "attention", "headsup", "roomoff", "waitchip", "gatebar", "replytime", "stalls", "park", "takeover", "previews", "trash", "chatbar", "panechat", "markup", "previewlive"];
const FLAG_VIEWS = { queue: "queue", chat: "chat", usage: "usage", chatter: "chatter" };

function flagsRead() {
  return flagsHub;
}

// What this browser kept before the hub held the flags, brought over once when the hub has none.
function flagsLocal() {
  let f = {};
  try { f = JSON.parse(localStorage.getItem(FLAGS_KEY) || "{}") || {}; } catch (e) {}
  if (emergingLegacy()) EMERGING_AREAS.forEach(a => { if (typeof f[a] !== "boolean") f[a] = true; });
  if (typeof f.previewlive !== "boolean") f.previewlive = true; // the old cookie said on for every board that never set it
  return f;
}

async function flagsLoad() {
  if (document.readyState === "loading") await new Promise(r => addEventListener("DOMContentLoaded", r, { once: true }));
  let v = null;
  try { const r = await fetch("/v1/flags", { cache: "no-store" }); if (r.ok) v = await r.json(); } catch (e) {}
  if (!v) return;
  const local = flagsLocal();
  if (!v.set && Object.keys(local).length) { flagsSave(local); return; }
  if (JSON.stringify(v.flags || {}) === JSON.stringify(flagsHub)) return;
  flagsHub = v.flags || {};
  try { localStorage.setItem(FLAGS_HUB_KEY, JSON.stringify(flagsHub)); } catch (e) {}
  flagsApply();
}

function flagsSave(f) {
  flagsHub = f;
  try { localStorage.setItem(FLAGS_HUB_KEY, JSON.stringify(f)); } catch (e) {}
  flagsApply();
  fetch("/v1/flags", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ flags: f }) })
    .catch(() => {});
}

function flagOn(name) {
  if (EMERGING_AREAS.includes(name)) return areaOn(name);
  const v = flagsRead()[name];
  return typeof v === "boolean" ? v : !FLAGS_DEFAULT_OFF.includes(name);
}

function viewOff(name) {
  return (EMERGING_VIEWS.includes(name) && !areaOn(name)) || (!!FLAG_VIEWS[name] && !flagOn(FLAG_VIEWS[name]))
    || (name === "queue" && flagOn("attention"));
}

function flagsMark() {
  document.documentElement.setAttribute("data-off", FLAGS.filter(f => !flagOn(f)).join(" "));
  Object.keys(FLAG_VIEWS).forEach(v => { const t = document.querySelector('.tab[data-view="' + v + '"]'); if (t) t.hidden = viewOff(v); });
  document.documentElement.toggleAttribute("data-emerging", emergingOn());
}

function flagsApply() {
  emergingApply();
  flagsMark();
  document.querySelectorAll("input[data-flag]").forEach(b => { b.checked = flagOn(b.dataset.flag); });
  window.dispatchEvent(new Event("emerging"));
  const cur = document.querySelector(".tab.on");
  if (cur && viewOff(cur.dataset.view) && typeof switchView === "function") switchView("terms");
  if (!flagOn("walk") && typeof dock !== "undefined" && dock.open && typeof walkClose === "function") walkClose();
  if (typeof paintSoon === "function") paintSoon();
}

function flagSet(name, on) {
  const f = flagsRead();
  f[name] = !!on;
  flagsSave(f);
}

flagsMark();
flagsLoad();
prefLive(FLAGS_HUB_KEY, () => { flagsHub = flagsCached(); flagsApply(); });
addEventListener("focus", flagsLoad);
document.addEventListener("visibilitychange", () => { if (!document.hidden) flagsLoad(); });
