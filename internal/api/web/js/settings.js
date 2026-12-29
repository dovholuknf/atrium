// ── settings dialog ─────────────────────────────────────
const settingsDlg = document.getElementById("settings");
document.getElementById("gear").onclick = () => {
  // A fresh visit asks again which machine it is editing, if it has to ask.
  settingsRoom = "";
  paintSettings();
  // The hub's notify command, read once per open and not per repaint, so an unsaved edit survives a toggle.
  if (typeof loadHubNotify === "function") loadHubNotify();
  if (typeof loadGrowlLadder === "function") loadGrowlLadder();
  if (typeof loadHubPush === "function") loadHubPush();
  if (typeof loadHubHosts === "function") loadHubHosts();
  if (typeof loadHubProfile === "function") loadHubProfile();
  if (typeof loadHubPack === "function") loadHubPack();
  if (typeof loadHubTransports === "function") loadHubTransports();
  // Wires every field that saves itself. Here and not at load, because the panes are cut up at runtime. See
  // `wireSelfSaving`.
  wireSelfSaving();
  flagsAtOpen = flagsSnapshot();
  settingsDlg.showModal();
};

let flagsAtOpen = null;
const flagsSnapshot = () => JSON.stringify([...new Set(FLAGS.concat(EMERGING_AREAS))].map(f => flagOn(f)));

// The close event covers the button, Esc and a click outside. A close event that arrives after a reopen is not this close. A flag toggled back to where it started is no change.
settingsDlg.addEventListener("close", async () => {
  if (settingsDlg.open) return;
  const was = flagsAtOpen;
  flagsAtOpen = null;
  if (was === null || was === flagsSnapshot()) return;
  const go = await askUser({ title: "reload the board now?", bodyText: "Experimental features changed. They take hold on the next load.",
    buttons: [{ label: "later", value: null }, { label: "reload", value: true, style: "go" }] });
  if (go) location.reload();
});

function soundOptions(selected) {
  return Object.entries(SOUNDS)
    .map(([k, s]) => `<option value="${k}"${k === selected ? " selected" : ""}>${s.label}</option>`)
    .join("");
}

// One scale for the whole page. Every size in the stylesheet is a --fs-* value
// multiplied by this, so nothing is left behind at a fixed pixel size.
const UI_SCALE_KEY = "atrium.uiscale";

function uiScale() {
  const v = Number(localStorage.getItem(UI_SCALE_KEY));
  return v > 0 ? v : 1.1;
}

function applyUiScale() {
  document.documentElement.style.setProperty("--uiscale", String(uiScale()));
}
applyUiScale();

// How much room around things, separately from how big they are. Per browser, because it is about the screen being
// looked at.
const DENSITY_KEY = "atrium.density";

function density() {
  const v = Number(localStorage.getItem(DENSITY_KEY));
  return v > 0 ? v : 1;
}

function applyDensity() {
  document.documentElement.style.setProperty("--density", String(density()));
}
applyDensity();

// Which spinner a working card wears. Held in the browser like the density, since what a screen can afford to animate
// is about that screen.
const SPINNER_KEY = "atrium.spinner";

function spinnerKind() {
  const v = localStorage.getItem(SPINNER_KEY);
  return v === "steps" || v === "none" ? v : "current";
}

let spinTimer = 0;
function applySpinner() {
  const root = document.documentElement;
  root.dataset.spinner = spinnerKind();
  clearInterval(spinTimer);
  spinTimer = 0;
  if (spinnerKind() !== "steps") return;
  let f = 0;
  // Stopped with the tab, so a hidden board does not wake eight times a second for nothing.
  spinTimer = setInterval(() => {
    if (document.hidden) return;
    f = (f + 2) % 8;
    for (const el of document.querySelectorAll(".rmark.working")) el.dataset.f = String(f);
  }, 250);
}
applySpinner();

document.getElementById("s-sweep").addEventListener("change", e => {
  saveHousekeeping("sweep_dead_after", e.target.value);
});
// Turning this one on destroys something, so it is confirmed every time. Turning it off is not.
document.getElementById("s-prune").addEventListener("change", async e => {
  const value = e.target.value;
  if (value !== "off") {
    const label = e.target.options[e.target.selectedIndex].textContent;
    if (!await confirmUser("delete finished cards " + label + "?",
      "Every done or dead card older than that is deleted, along with its whole audit log: what " +
      "the session ran, what it was allowed to do, and what answered each request. There is no " +
      "other copy.<br><br>Paused cards and the inbox are never touched.",
      "delete them")) {
      loadHousekeeping();
      return;
    }
  }
  saveHousekeeping("prune_after", value);
});
document.getElementById("s-incoming").addEventListener("change", e => {
  saveHousekeeping("incoming_keep_days", e.target.value);
});
document.getElementById("s-cardsize").addEventListener("change", e => {
  localStorage.setItem(UI_SCALE_KEY, e.target.value);
  applyUiScale();
});
document.getElementById("s-density").addEventListener("change", e => {
  localStorage.setItem(DENSITY_KEY, e.target.value);
  applyDensity();
});
document.getElementById("s-spinner").addEventListener("change", e => {
  localStorage.setItem(SPINNER_KEY, e.target.value);
  applySpinner();
});
prefLive([UI_SCALE_KEY, DENSITY_KEY, SPINNER_KEY], () => {
  applyUiScale();
  applyDensity();
  applySpinner();
  document.getElementById("s-spinner").value = spinnerKind();
  document.getElementById("s-cardsize").value = String(uiScale());
  document.getElementById("s-density").value = String(density());
});

// The grouping controls, seeded with the defaults. Every tab keeps its own grouping, so a tab selector says which one
// these set. It opens on the tab the dialog was opened from.
let groupViewPick = "";
function settingsGroupView() { return GROUP_VIEWS.includes(groupViewPick) ? groupViewPick : groupView(); }

function pickGroupView(view) {
  groupViewPick = view;
  paintGrouping();
}

function paintGrouping() {
  const view = settingsGroupView();
  const g = groupingPrefs(view);
  const pick = document.getElementById("s-group-view");
  if (pick) {
    pick.innerHTML = GROUP_VIEWS.map(v =>
      `<button class="${v === view ? "on" : ""}" data-view="${v}" onclick="pickGroupView('${v}')"
         data-tip="set the grouping of the ${esc(GROUP_VIEW_NAMES[v])} tab. each tab keeps its own"
         >${esc(GROUP_VIEW_NAMES[v])}</button>`).join("");
  }
  // The button says what grouping IS, and pressing it flips that. A button
  // reading "on" is ambiguous about whether that is the state or the action.
  const btn = document.getElementById("s-group-toggle");
  btn.textContent = g.on ? "enabled" : "disabled";
  btn.dataset.tip = g.on ? "click to disable grouping" : "click to enable grouping";
  btn.className = g.on ? "go" : "";
  const mode = document.getElementById("s-group-mode");
  mode.innerHTML = GROUP_CHOICES.map(([v, label, tip]) =>
    `<option value="${v}" title="${esc(tip)}">${esc(label)}</option>`).join("");
  mode.value = usesCode(g) ? "code" : (g.mode || "project");
  mode.disabled = !g.on;
  const ord = document.getElementById("s-group-orderby");
  ord.innerHTML = GROUP_ORDERS.map(([v, label, tip]) =>
    `<option value="${v}" title="${esc(tip)}">${esc(label)}</option>`).join("");
  ord.value = groupOrderChoice(g);
  ord.disabled = !g.on;
  document.getElementById("s-group-code").hidden = !g.on || !usesCode(g);
  document.getElementById("s-order-code").hidden = !g.on || groupOrderChoice(g) !== "code";
  document.getElementById("s-group-by").value = g.by || DEFAULT_GROUP_BY;
  document.getElementById("s-group-order").value = g.order || DEFAULT_GROUP_ORDER;
}

function toggleGrouping() {
  const view = settingsGroupView();
  const g = groupingPrefs(view);
  setGrouping({ on: !g.on }, view);
  paintGrouping();
  paintGroupSegs();
}

// Settings that save themselves, on `change`, which fires on blur and only when the value changed. `data-saves` names
// the save function, which says what happened.
let settingsRoom = "";

function wireSelfSaving() {
  // Both dialogs: the machine settings behind a room's cog, and the board's own. Both hold fields that save themselves.
  document.querySelectorAll("#settings [data-saves], #roomcfg [data-saves]").forEach(el => {
    if (el.dataset.wired) return;
    el.dataset.wired = "1";
    el.addEventListener("change", async () => {
      const fn = window[el.dataset.saves];
      if (typeof fn !== "function") return;
      // Which machine, when the board is looking at all of them, because a hub with two rooms refuses a write that
      // names none. Skipped for a field in a room's own pane.
      const inRoomPane = !!el.closest("#roomcfg");
      if (!inRoomPane && typeof hubIsHub !== "undefined" && hubIsHub &&
          typeof roomNow === "function" && !roomNow()) {
        if (!settingsRoom) {
          if (!await chooseWriteRoom(null, "setting")) return;
          settingsRoom = writeRoom;
        } else {
          writeRoom = settingsRoom;
        }
      }
      try {
        await fn();
        flashSaved(el);
      } catch (e) {}
    });
  });
}

// A green edge for a moment, to show which field was saved.
function flashSaved(el) {
  el.classList.add("justsaved");
  setTimeout(() => el.classList.remove("justsaved"), 1400);
}

function paintGroupSegs() {
  const opts = [
    ["project", "by project", "cut the cards into projects, read from the worktree path"],
    ["tag", "by tag", "cut the cards into the tags you applied. a card with several appears under each"],
    ["custom", "by group",
      "your own named buckets. the + button adds one, and a card's menu files " +
      "it into one. every group is a tag under the hood, so the choices stick " +
      "across browsers"],
    // `by age` and not `by when`, which reads as a sort.
    ["recency", "by age",
      "1h, 4h, today, yesterday, this week, this month, and everything older, which is dormant"],
    ["off", "off", "one flat list, in the order the sort above put them"]
  ];
  const htmlFor = (mode, view) => opts.map(([v, label, title]) =>
    `<button class="${v === mode ? "on" : ""}" data-group="${v}" onclick="setGroupMode('${v}', '${view}')"
       data-tip="${esc(title)}">${esc(label)}</button>`).join("");
  // A `+ new group` button beside the picker, only while `custom` is on.
  const plusFor = mode => mode === "custom"
    ? `<button class="groupplus" onclick="addCustomGroup()"
         data-tip="add a group. it is a tag under the hood: files a card into this bucket by tagging it">+ new group</button>`
    : "";
  // The strip is rebuilt on every render, so it calls this afterwards. Each strip shows its own tab's setting.
  [["stack-group", "stack"], ["board-group", "board"], ["term-group", "terms"], ["term-drawer-group", "terms"]].forEach(([id, view]) => {
    const el = document.getElementById(id);
    if (!el) return;
    const p = groupingPrefs(view);
    const mode = p.on ? (usesCode(p) ? "code" : (p.mode || "project")) : "off";
    setHTML(el, htmlFor(mode, view) + plusFor(mode));
  });
}

// Global auto mode: every session, including ones that do not exist yet. Held by the daemon, so it is one answer for
// the machine and it survives a restart.
let globalAuto = false;
// Seconds left on a deadline, sent by the daemon, because the browser's clock may be off.
let globalAutoLeft = 0;
// Whether a settings read has ever landed in this page, and whether the last one failed. A hub that was just restarted
// answers `/v1/settings` with a 409 until a room attaches, and the button has to say it does not know.
let globalAutoRead = false;
let globalAutoStale = false;
function globalAutoNeedsRead() { return globalAutoStale; }

function paintGlobalAuto() {
  const b = document.getElementById("gauto");
  if (!b) return;
  if (globalAutoStale && !globalAutoRead) {
    b.className = "gauto unknown";
    b.textContent = "auto: unknown";
    b.dataset.tip = "the daemon has not answered whether requests are gated. retrying.";
    return;
  }
  b.className = (globalAuto ? "gauto on" : "gauto") + (globalAutoStale ? " stale" : "");
  // How long is left goes on the switch, because "approving everything" is easy to leave on.
  b.textContent = globalAuto
    ? (globalAutoLeft ? "approving everything, " + leftLabel(globalAutoLeft) : "approving everything")
    : "asking";
  b.dataset.tip = (globalAutoStale ? "the last answer, the daemon is not answering right now. retrying. " : "") +
    (globalAuto
      ? (globalAutoLeft
          ? "every session is approved without asking, until this runs out. click to start asking again."
          : "every session is approved without asking, with no deadline. click to start asking again.")
      : "requests are gated. click to approve everything from every session.");
  // The phone shows auto mode as a dot on the bell, so the bell repaints its words too.
  if (typeof paintNotifyOff === "function") paintNotifyOff();
}

// Time left, rounded the way a person reads it. Rounded UP for minutes, so
// something with fifty seconds on it does not read as being over.
function leftLabel(secs) {
  secs = Number(secs) || 0;
  if (secs <= 0) return "";
  if (secs < 3600) return Math.ceil(secs / 60) + "m left";
  const h = Math.floor(secs / 3600);
  const m = Math.round((secs % 3600) / 60);
  return m ? h + "h " + m + "m left" : h + "h left";
}

async function loadGlobalAuto() {
  try {
    const s = await api("/v1/settings");
    globalAuto = !!s.global_auto;
    globalAutoLeft = s.global_auto_seconds || 0;
    // Puts the scope's skin on from this same read. Called on every stream reopen, so a skin the first read could not
    // fetch heals here.
    globalAutoRead = true;
    globalAutoStale = false;
    if (typeof applyResolvedSkin === "function") applyResolvedSkin(s);
    globalAutoRetryMs = 0;
  } catch (e) {
    globalAutoStale = true;
    globalAutoRetry();
  }
  paintGlobalAuto();
}

// A failed read retries on its own backoff, 2s doubling to 30s, only while it is stale. One timer at a time.
let globalAutoRetryMs = 0;
let globalAutoRetryTimer = null;
function globalAutoRetry() {
  if (globalAutoRetryTimer) return;
  globalAutoRetryMs = Math.min(globalAutoRetryMs ? globalAutoRetryMs * 2 : 2000, 30000);
  globalAutoRetryTimer = setTimeout(() => {
    globalAutoRetryTimer = null;
    if (globalAutoStale) loadGlobalAuto();
  }, globalAutoRetryMs);
}

// Turning it on asks for how long, and cannot be skipped. Turning it off never asks. Enter takes the last button, an
// hour. One at a time, so a second press does not flip it back (see oneAtATime in js/core.js).
function toggleGlobalAuto() { return oneAtATime("global-auto", toggleGlobalAutoNow); }

async function toggleGlobalAutoNow() {
  const on = !globalAuto;
  let minutes = 0;
  if (on) {
    const choice = await askUser({
      title: "approve everything, from every session?",
      body: "Every request from every session on this machine is approved without asking, " +
        "including sessions that have not started yet." +
        "<br><br>Everything is still recorded, and <b>never</b> rules and paused cards still " +
        "block. Read what any session did with <b>what did it do?</b>" +
        "<br><br>How long for?",
      buttons: [
        { label: "cancel", value: null },
        { label: "until I turn it off", value: 0 },
        { label: "for four hours", value: 240 },
        { label: "for an hour", value: 60, style: "go" }
      ]
    });
    if (choice === null || choice === undefined) return;
    minutes = Number(choice) || 0;
  }
  let s;
  try {
    s = await api("/v1/settings", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ global_auto: on, global_auto_minutes: minutes })
    });
    globalAuto = !!s.global_auto;
    globalAutoLeft = s.global_auto_seconds || 0;
    globalAutoRead = true;
    globalAutoStale = false;
  } catch (e) {
    toast("that did not stick", e.message);
    return;
  }
  paintGlobalAuto();
  // At once and not on the next poll, because the drain has answered everything queued and refresh retires those
  // alerts.
  refresh();
  // The drained count is said, because those requests were just answered on your behalf.
  const drained = on && s.drained
    ? ` ${s.drained} request${s.drained === 1 ? "" : "s"} that ${
        s.drained === 1 ? "was" : "were"} already waiting ${
        s.drained === 1 ? "was" : "were"} approved.`
    : "";
  toast(on ? "approving everything" : "asking again",
    on ? "nothing on this machine will stop to ask you." + drained
       : "requests are gated again");
}

