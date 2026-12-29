// The settings spine. The dialog is one flow of fields under `h3.s-section` headings, and the nav is built from those
// when it opens.

// Which pane was last looked at, so opening the gear again lands where you
// were rather than at the top. Per browser, since it is about this screen.
const SETTINGS_PANE = "atrium.settingsPane";

// Splits a long scroll into panes, for the settings dialog and the runners page. The nav is built from the headings, so
// adding a section is a heading and its fields. `data-pane` on a heading gives the pane a shorter name.
function splitIntoPanes(host, headingClass, key, opts) {
  opts = opts || {};
  if (!host || host.dataset.split) return;

  const headings = Array.from(host.querySelectorAll(":scope > ." + headingClass));
  if (headings.length < 2) return;

  // Everything from one heading up to the next is that pane.
  const panes = headings.map(h => {
    const pane = document.createElement("div");
    pane.className = "pane";
    pane.dataset.name = (h.dataset.pane || h.textContent || "").trim();
    let node = h;
    const take = [];
    while (node) {
      take.push(node);
      node = node.nextElementSibling;
      if (node && node.classList.contains(headingClass)) break;
    }
    take.forEach(n => pane.appendChild(n));
    return pane;
  });

  const nav = document.createElement("div");
  nav.className = "pane-nav";
  const box = document.createElement("div");
  box.className = "panes";
  panes.forEach(p => box.appendChild(p));

  panes.forEach(p => {
    const b = document.createElement("button");
    b.textContent = p.dataset.name;
    b.dataset.pane = p.dataset.name;
    b.onclick = () => showPane(host, p.dataset.name, key, opts);
    nav.appendChild(b);
  });

  const split = document.createElement("div");
  split.className = "pane-split";
  split.appendChild(nav);
  split.appendChild(box);
  host.appendChild(split);
  host.dataset.split = "1";

  let want = "";
  try { want = localStorage.getItem(key) || ""; } catch (e) {}
  showPane(host, want || panes[0].dataset.name, key, opts);
}

function showPane(host, name, key, opts) {
  if (!host) return;
  opts = opts || {};
  if (name === "accessing atrium") name = "atrium connections";
  const panes = Array.from(host.querySelectorAll(".pane"));
  // A remembered name that no longer exists falls back to the first.
  if (!panes.some(p => p.dataset.name === name)) {
    name = panes.length ? panes[0].dataset.name : "";
  }
  panes.forEach(p => { p.hidden = p.dataset.name !== name; });
  host.querySelectorAll(".pane-nav button").forEach(b => {
    b.classList.toggle("on", b.textContent === name);
  });
  // Scrolled back to the top, since the panes share one scroll box and
  // arriving halfway down a short pane reads as a rendering fault.
  (opts.scroller || host).scrollTop = 0;
  try { localStorage.setItem(key, name); } catch (e) {}
  if (opts.onShow) opts.onShow(name);
}

function settingsBody() { return document.querySelector("#settings .dlg-body"); }
function buildSettingsNav() {
  splitIntoPanes(settingsBody(), "s-section", SETTINGS_PANE);
  // The gear is the board's. A pop-out keeps the pane, because `paintSettings` fills its fields by id, but nothing can
  // select it.
  if (!termOnly()) return;
  const pane = Array.from(document.querySelectorAll("#settings .pane")).find(p => p.dataset.name === "notifications");
  if (!pane) return;
  pane.dataset.name = "notifications (board only)";
  const wasShown = !pane.hidden;
  pane.hidden = true;
  Array.from(document.querySelectorAll("#settings .pane-nav button"))
    .filter(b => b.textContent === "notifications").forEach(b => b.remove());
  // The remembered pane was the one just dropped. Show the first that is left,
  // without writing the choice back: that key is shared with the board.
  if (wasShown) {
    const first = Array.from(document.querySelectorAll("#settings .pane")).find(p => p !== pane);
    if (first) first.hidden = false;
    const nav = document.querySelector("#settings .pane-nav button");
    if (nav) nav.classList.add("on");
  }
}
function showSettingsPane(name) { showPane(settingsBody(), name, SETTINGS_PANE); }

// The controls that show a per-browser setting. Painted when the gear opens, and again when another window of this
// browser changes one of them, so an open dialog never shows what the other window just undid.
function paintSettingsPrefs() {
  const p = alerting.get();
  document.getElementById("s-vol").value = Math.round(p.volume * 100);
  document.getElementById("s-input").innerHTML = soundOptions(p.input);
  document.getElementById("s-perm").innerHTML = soundOptions(p.perm);
  document.getElementById("s-expiry").value = String(Number(p.expiry) || 0);
  document.getElementById("s-debounce").value = String(Number(p.debounce) || 0);
  document.getElementById("s-stuck").value = p.stuck || "alert";
  document.getElementById("s-quietdoers").checked = p.quietDoers !== false;
  paintAlertKinds(p);
  document.getElementById("s-cardsize").value = String(uiScale());
  document.getElementById("s-density").value = String(density());
  document.getElementById("s-spinner").value = spinnerKind();
  document.getElementById("s-hoverfocus").checked = hoverFocus;
  paintCleanCopy();
  if (typeof paintDictation === "function") paintDictation();
  document.getElementById("s-termreturn").value = termReturnMode();
  document.getElementById("s-termkeep").value = String(termKeepN());
  document.getElementById("s-termkeeplines").value = String(termKeepLines());
  document.getElementById("s-cardcolors").checked = cardColors;
  document.getElementById("s-cardthemes").value = cardThemesPlain ? "standard" : "custom";
  document.querySelectorAll("input[data-flag]").forEach(b => { b.checked = flagOn(b.dataset.flag); });
  if (typeof lookPaint === "function") lookPaint();
  for (const k of ["selected", "idle", "exited"])
    document.getElementById("s-termwear-" + k).checked = termWearOn[k];
  document.getElementById("s-inputlag").checked = lagOn;
  document.getElementById("s-typing").checked = typingOn;
}
// The per-kind table in the gear: one row per ALERT_KINDS entry with a notification box and a sound box. Written back as
// `alerts[kind][which]` in the one prefs object, so another window of this browser follows through `prefLive`.
function paintAlertKinds(p) {
  const t = document.getElementById("s-alerts");
  if (!t) return;
  t.innerHTML = `<thead><tr><th></th><th>notification</th><th>sound</th></tr></thead><tbody>` +
    ALERT_KINDS.map(k => `<tr><td><b>${esc(k.label)}</b> <span class="help" tabindex="0" data-tip="${esc(k.note)}">?</span></td>` +
      ["os", "sound"].map(w => `<td><input type="checkbox" data-kind="${k.id}" data-which="${w}"` +
        ` aria-label="${esc(k.label)}: ${w === "os" ? "notification" : "sound"}"` +
        `${alertWants(p, k.id, w) ? " checked" : ""}></td>`).join("") + `</tr>`).join("") + `</tbody>`;
}
document.getElementById("s-alerts").addEventListener("change", e => {
  const el = e.target;
  if (!el.dataset || !el.dataset.kind) return;
  const alerts = Object.assign({}, alerting.get().alerts);
  alerts[el.dataset.kind] = Object.assign({}, alerts[el.dataset.kind], { [el.dataset.which]: el.checked });
  alerting.set({ alerts });
  // A box just ticked on is heard once, so the row says what it will do.
  if (el.checked && el.dataset.which === "sound") alerting.preview(el.dataset.kind === "permission" ? alerting.get().perm : alerting.get().input);
});

prefLive(["atrium.sound", "atrium.termKeep*"], () => paintSettingsPrefs());

function paintSettings() {
  buildSettingsNav();
  if (typeof paintTermGear === "function") paintTermGear();
  paintSettingsPrefs();

  // The two housekeeping timers, held by the daemon because they are about the machine's data.
  loadHousekeeping();
  groupViewPick = "";
  paintGrouping();
  paintSwitchKey();
  paintSkipped();
  // Fetched when the gear opens and not on every poll. The event stream carries changes made elsewhere.
  loadOverlays();
  accessRefresh();
  const state = document.getElementById("s-notify-state");
  const hint = document.getElementById("s-notify-hint");
  const ask = document.getElementById("s-notify-ask");
  const perm = ("Notification" in window) ? Notification.permission : "unsupported";
  // A page cannot revoke its own permission, so once granted the button becomes whether atrium sends any.
  const toggle = document.getElementById("s-notify-toggle");
  const on = alerting.get().desktop !== false;

  // The chip reports what will happen, not what the browser allows: granted but turned off reads `off`.
  const said = (perm === "granted" && !on) ? "off"
    : perm === "default" ? "not asked yet"
    : perm;
  state.textContent = said;
  state.className = "chip" + (said === "granted" ? " accent" : perm === "denied" ? " warn" : "");
  ask.hidden = perm !== "default";
  toggle.hidden = perm !== "granted";
  toggle.textContent = on ? "turn off" : "turn on";
  toggle.className = on ? "no" : "go";
  // "denied" is sticky: the browser will not ask again, and the enable button
  // can do nothing about it. Say so rather than letting it look broken.
  ask.disabled = perm !== "default";
  hint.innerHTML = {
    granted: (on ? "" : "atrium is not sending any. turn them back on above. ") +
             "a page cannot revoke its own permission, so fully blocking them is a browser setting. " +
             "if nothing appears, Windows is swallowing them: " +
             "check <b>Settings &rsaquo; System &rsaquo; Notifications</b> is on, that your browser is " +
             "listed and enabled there, and that <b>Do not disturb</b> or <b>Focus assist</b> is off. " +
             "note that real alerts only fire while this tab is in the background, though " +
             "<b>send a test</b> works either way.",
    denied: "this browser has notifications blocked for this address and will not ask again. " +
            "click the icon at the left of the address bar, or open " +
            "<code>chrome://settings/content/notifications</code>, and allow " +
            `<code>${esc(location.host)}</code>. then reload.`,
    default: "click enable, then allow it in the browser prompt.",
    unsupported: "this browser has no notification support."
  }[perm] || "";
}

document.getElementById("s-expiry").addEventListener("change", e => {
  alerting.set({ expiry: Number(e.target.value) });
});
document.getElementById("s-debounce").addEventListener("change", e => {
  alerting.set({ debounce: Number(e.target.value) });
});
// Repainted at once, so turning it off takes the marks down without a poll.
document.getElementById("s-stuck").addEventListener("change", e => {
  alerting.set({ stuck: e.target.value });
  if (typeof repaintLists === "function") repaintLists();
});
document.getElementById("s-vol").addEventListener("input", e => {
  alerting.set({ volume: Number(e.target.value) / 100 });
});
document.getElementById("s-vol").addEventListener("change", () => alerting.preview(alerting.get().input));
document.getElementById("s-input").addEventListener("change", e => {
  alerting.set({ input: e.target.value });
  alerting.preview(e.target.value);
});
document.getElementById("s-perm").addEventListener("change", e => {
  alerting.set({ perm: e.target.value });
  alerting.preview(e.target.value);
});

function previewFor(which) {
  const p = alerting.get();
  alerting.preview(which === "perm" ? p.perm : p.input);
}

function toggleDesktop() {
  alerting.set({ desktop: alerting.get().desktop === false });
  paintSettings();
}

function askNotify() {
  if (!("Notification" in window)) { tellUser("atrium", "this browser has no notification support"); return; }
  if (Notification.permission === "denied") { paintSettings(); return; }
  // Some browsers still hand back a callback rather than a promise.
  const done = () => paintSettings();
  const result = Notification.requestPermission(done);
  if (result && typeof result.then === "function") result.then(done);
}

// Fires regardless of tab visibility, so the test proves the browser side
// works even while you are looking at this page.
function testNotify() {
  if (!("Notification" in window)) { tellUser("atrium", "this browser has no notification support"); return; }
  if (Notification.permission !== "granted") {
    tellUser("notifications are " + Notification.permission,
      "see the note under the buttons.");
    return;
  }
  const n = showNotification("atrium", "click this notification to prove it works", "perms");
  alerting.preview(alerting.get().perm);
  // Shown by the service worker, which hands nothing back. The button still
  // has to answer, so the answer is looked for. See `confirmTestShown`.
  if (!n) { confirmTestShown("atrium-perm"); return; }
  // Confirm in the page too, so a click is not a silent no-op.
  n.onclick = () => {
    window.focus();
    n.close();
    document.getElementById("settings").close();
    toast("notification click works", "it focused this window. real ones jump to the waiting item.");
    alerting.preview("chime");
  };
  n.onerror = () => toast("the browser could not show it",
    "Windows is blocking notifications for your browser. check Settings, System, Notifications.");
}

// Whether the test notification actually appeared, measured. The service worker returns nothing either way, so ask it
// which notifications are showing.
const testShownAfter = 600;
async function confirmTestShown(tag) {
  if (!swReg || !swReg.getNotifications) return;
  await new Promise(r => setTimeout(r, testShownAfter));
  let shown = [];
  try { shown = await swReg.getNotifications({ tag }); } catch (e) { return; }
  if (shown.length) {
    toast("it is on screen", "click it to prove the click gets you here too.");
    return;
  }
  toast("nothing appeared", "the browser accepted it and no notification was shown. " +
    "Windows is most likely blocking them for your browser: check Settings, System, Notifications.");
}

// Title carries the count so a background tab still tells you.
let titleParts = [0, 0];
function retitle(waiting, perms) {
  titleParts = [waiting, perms];
  const n = (waiting || 0) + (perms || 0) + (typeof pullsNavN === "number" ? pullsNavN : 0);
  document.title = n ? `(${n}) atrium` : "atrium";
}

// The title again, for a count that moved without a refresh pass: the pulls rows.
function retitleAgain() { retitle(titleParts[0], titleParts[1]); }

function badge(id, n) {
  const el = document.getElementById(id);
  el.textContent = n || "";
  el.classList.toggle("zero", !n);
}

// `id` is the key the card is drawn under, which for a request from a room is the room's name and the request's id. The
// card carries the two halves.
async function decide(id, decision, forever) {
  const onCard = document.querySelector(`#perms-list .perm[data-id="${id}"]`);
  // Answered from the Terminals tab's held strip, the perms card may not be drawn, and a room's request is in the queue.
  const queued = onCard ? null : remoteLocal.find(p => p.id === id);
  const room = (onCard && onCard.dataset.room) || (queued && queued.room) || "";
  const perm = (onCard && onCard.dataset.perm) || (queued && queued.perm_id) || id;
  let reason = "", prefix = "", kind = "command";
  if (decision === "block") {
    // A block includes guidance, so a refusal reads as "no, do it this way
    // instead" rather than "no".
    reason = await askText("why not?",
      "Handed straight back to the agent as the reason it was refused. " +
      "Telling it what to do instead is more useful than a wall.",
      "", "use a temp directory instead");
    if (reason === null) return;
  }
  if (forever) {
    // The scope lives on the card, set by the buttons underneath it.
    const card = onCard;
    const view = document.getElementById("pat-" + id);
    prefix = (card && card.dataset.pattern) || (view && view.textContent) || "";
    prefix = prefix.trim();
    kind = (card && card.dataset.kind) || "command";
    if (!prefix) { tellUser("atrium", "pick a scope for the rule first"); return; }
  }
  // Send the command only when you actually changed it.
  const cmdEl = document.getElementById("cmd-" + id);
  const command = cmdEl && cmdEl.value.trim() !== cmdEl.defaultValue.trim() ? cmdEl.value.trim() : "";

  // A wildcard typed into the command is almost always meant for the rule scope. The command box runs what is in it, so
  // a star becomes a shell glob.
  if (command && /[*?]/.test(command) && !/[*?]/.test(cmdEl.defaultValue)) {
    const asRule = await askUser({
      title: "that wildcard is in the command box",
      body: "The command box is what actually <b>runs</b>, so approving this would execute:" +
        `<code>${esc(command)}</code>` +
        "Wildcards belong in the scope line underneath, which decides what " +
        "<b>always</b> and <b>never</b> cover.",
      buttons: [
        { label: "run it as typed", value: false },
        { label: "use it as the rule scope", value: true, style: "go" }
      ]
    });
    if (asRule === null) return;
    if (asRule) {
      const card = document.querySelector(`#perms-list .perm[data-id="${id}"]`);
      if (card) {
        card.dataset.pattern = command;
        card.dataset.chosen = "1";
        const view = document.getElementById("pat-" + id);
        if (view) view.textContent = command;
      }
      cmdEl.value = cmdEl.defaultValue;
      // Re-read, so the restored command is what gets sent.
      return decide(id, decision, forever);
    }
  }
  // A request from a room goes to the room, because the channel the agent is blocked on is in that machine's process.
  // On a hub the room goes in `X-Atrium-Room`, since a permission path names no card.
  const onHub = typeof hubIsHub !== "undefined" && hubIsHub;
  const where = room && !onHub
    ? `/v1/rooms/${encodeURIComponent(room)}/permissions/${encodeURIComponent(perm)}/decide`
    : `/v1/permissions/${encodeURIComponent(perm)}/decide`;
  const headers = { "Content-Type": "application/json" };
  if (room && onHub) headers["X-Atrium-Room"] = room;
  try {
    await api(where, {
      method: "POST", headers,
      body: JSON.stringify({ decision, reason, forever: !!forever, prefix, kind, command })
    });
  } catch (e) {
    // Already answered somewhere else. A toast rather than an alert: there is
    // nothing to acknowledge.
    toast("too late", e.message);
  }
  // Acting on a card updates the view even mid-edit, or the click looks like it did nothing.
  forgetEdits(id);
  // Out of the held queue too, or the repaint below draws it again from a list read before it was answered.
  roomsRead.at = 0; // the cached room list still holds the answered request
  permsLocal = permsLocal.filter(p => p.id !== id);
  remoteLocal = remoteLocal.filter(p => p.id !== id);
  permsSoon();
  applyHeld();
}

// Drops the edit state for a card that has been answered, so it no longer holds the view paused.
function forgetEdits(id) {
  const card = document.querySelector(`#perms-list .perm[data-id="${id}"]`);
  if (!card) return;
  card.querySelectorAll("textarea, input").forEach(f => {
    f.dataset.touched = "";
    if (f.defaultValue !== undefined) f.value = f.defaultValue;
  });
  card.remove();
}

// Measure the open card's inventory again and redraw its disk chip.
async function measureCardDisk() {
  if (!current) return;
  const chip = document.getElementById("d-disk");
  if (chip) chip.textContent = "measuring…";
  try {
    const out = await api(`/v1/tasks/${encodeURIComponent(current.id)}/resources/measure`, { method: "POST" });
    current.disk_bytes = out.disk_bytes || 0;
    if (chip) chip.textContent = (diskLabel(current.disk_bytes) || "nothing") + " on disk";
  } catch (e) {
    if (chip) chip.textContent = "could not measure";
    toast("could not measure the card", e.message);
  }
}

async function openTask(id) {
  if (typeof revealCard === "function") revealCard(id);
  current = await api(`/v1/tasks/${id}`);
  if (typeof loadHomes === "function") await loadHomes();
  paintDetailHead(current);
  // The session's own account, when there is one. Editable. Folded shut each time the dialog opens, because open it
  // fetches a listing.
  const filesField = document.getElementById("d-files-field");
  filesField.hidden = !current.worktree;
  document.getElementById("d-files").hidden = true;
  document.getElementById("d-files-toggle").classList.remove("open");
  // Token use on record, folded the same way. See js/usage.js.
  paintUsageField();
  // The question, named the way the row names it, because one asked of another session is not yours to answer.
  const askField = document.getElementById("d-ask-field");
  askField.hidden = !current.ask;
  document.getElementById("d-ask").value = current.ask || "";
  document.getElementById("d-ask-label").textContent = current.ask_peer
    ? "asked " + current.ask_peer
    : "this agent has a question";
  document.getElementById("d-ask-how").textContent = current.ask_peer
    ? "it put this to " + current.ask_peer + " rather than to you. it is still stopped, so " +
      "saying something here still reaches it."
    : "";
  paintMoreAsks(current.id, current.asks_open || 0);

  const recapField = document.getElementById("d-recap-field");
  recapField.hidden = !current.recap;
  document.getElementById("d-recap").value = current.recap || "";
  document.getElementById("d-recap-when").textContent = current.recap_at
    ? "said so " + firstSeen(current.recap_at) + ". edit it if it is wrong, or clear it."
    : "";
  const whyEl = document.getElementById("d-why");
  if (whyFor !== current.id || !whyDirty()) { whyFor = current.id; whyEl.value = current.why || ""; }
  if (tagsFor !== current.id || !tagsDirty()) { tagsFor = current.id; tagDraft = (current.tags || []).slice(); }
  paintTags();

  // Terminate is only offered when atrium knows the process. A window-mode
  // launch owns itself, so saying so beats a button that cannot work.
  document.getElementById("d-runner").innerHTML = [
    current.resume_id
      ? `<button class="go big" onclick="resumeCurrent()">resume</button>`
      : `<span class="dis"><button class="big" disabled>resume</button>${helpTip("There is no earlier session on this card to pick up. It appears once the agent has run.")}</span>`,
    current.pid > 0
      ? `<button class="no small" onclick="killTask()">terminate</button>`
      : `<span class="dis"><button class="no small" disabled>terminate</button>${helpTip("Nothing is running under atrium, so there is nothing to stop. If the agent runs in a terminal of its own, close it there.")}</span>`
  ].join("");
  detail.showModal();
}

// The head is the card: it wears the card's palette, its state chip, the `@alias` pill and the path chip with their
// copy glyphs.
function paintDetailHead(t) {
  const asleep = dormantOn(t);
  const paused = !asleep && cardPaused(t);
  const wear = detailWear(t);
  detail.className = "wide" + (wear ? wear.cls : "");
  detail.setAttribute("style", wear ? wear.style : "");
  const row = document.getElementById("d-row");
  row.className = "card tab dt-row" + (wear ? wear.cls : "") + (asleep ? " dormant" : "") + (paused ? " paused" : "");
  document.getElementById("d-title").textContent = t.display_title;
  document.getElementById("d-where").textContent = terminalLabel(t) || t.worktree || "";
  document.getElementById("d-state").innerHTML = asleep ? `<span class="dmark"></span>`
    : paused ? `<span class="pmark"></span>` : workingNow(t) ? `<i class="tkidspin"></i>` : "";
  document.getElementById("d-chips").innerHTML = `<span class="chip">${esc(t.runner || "?")}</span>` +
    (asleep ? `<span class="chip dchip">dormant</span>` : paused ? `<span class="chip pchip">paused</span>` : "");
  const pathChip = (typeof homePathChips === "function" && homePathChips(t)) || (t.worktree
    ? `<span class="chip path" data-path="${esc(t.worktree)}"><button type="button" class="copybit" data-tip="copy this path"
        onclick="event.stopPropagation();copyPath(this.parentNode)">${copyIcon()}</button><span class="ptext">${esc(t.worktree)}</span></span>`
    : "");
  const handle = t.alias ? fullHandle(t) : "";
  document.getElementById("d-pills").innerHTML = (t.alias
    ? `<span class="tname"><strong class="as-alias">${aliasText(t).replace(/^@/, `<span class="at">@</span>`)}</strong
        ><button type="button" class="copybit" data-tip="copy ${esc(handle)}" aria-label="copy ${esc(handle)}"
        onclick="copyAliasHandle(this, '${esc(t.alias)}', '${esc(handle)}')">${copyIcon()}</button></span>`
    : "") + `<span class="chips d-pathchips">${pathChip}</span>`;
  const says = document.getElementById("d-says");
  says.hidden = !asleep && !paused;
  says.textContent = asleep
    ? "Parked " + (firstSeen(t.parked_at) ? firstSeen(t.parked_at) + " " : "") + "after sitting idle. Nothing is running: no cpu, no memory. " +
      "Resume wakes it and picks the same conversation up."
    : paused ? "Paused. Nothing is running: no cpu, no memory. Resume starts it again on the same conversation." : "";
}

// Reads its arguments off `current`, because a quote in a path would break out of an inline handler's string.
function resumeCurrent() {
  if (!current) return;
  const t = current;
  detail.close();
  const room = roomOf(t.id);
  const why = cannotResume(t) ||
    (room && !hubRooms.some(r => r.name === room) ? "room " + room + " is not attached to this hub" : "");
  if (why) return resumeAsk(t, why);
  return resumeNow(t.id, t, lastPlace(t.id), t.resume_id, false, msg => resumeAsk(t, msg));
}

// Onto the card itself, so the room comes off its tagged id and not the board's last launch room.
async function resumeAsk(t, why) {
  if (!await openLaunch(t.runner || "claude", t.resume_id, t.worktree || "", t.id)) return;
  const note = document.getElementById("l-reason");
  note.textContent = "could not resume it as it is: " + why;
  note.hidden = false;
}

// Patches the card the detail dialog is open on. Goes through patchTask so
// pausing and resuming report what happened to the runner either way.
async function patch(body) {
  if (!current) return;
  await patchTask(current.id, body);
  refresh();
}

async function move(status) {
  // Moving a card answers anything it is holding. Say so before doing it,
  // because the agent on the other end is frozen until something answers.
  if (current && status !== "needs-permission") {
    let pending = [];
    try {
      pending = ((await api("/v1/permissions")).permissions || [])
        .filter(p => p.task_id === current.id);
    } catch (e) {}
    if (pending.length) {
      const what = pending.length === 1 ? "1 request" : `${pending.length} requests`;
      const extra = status === "paused"
        ? " While it stays paused, anything else it asks for is blocked too, " +
          "with the same explanation."
        : "";
      if (!await confirmUser(`this is holding ${what}`,
        `<b>${esc(current.display_title)}</b> has an agent waiting on it. ` +
        `Moving it to <b>${esc(status)}</b> answers ${pending.length === 1 ? "it" : "them"} ` +
        `with block, so the agent is released and told why rather than waiting forever.${extra}`,
        `move it to ${status}`, "move-while-pending")) {
        return;
      }
    }
  }
  await patch({ status });
  detail.close();
}

let attachSeq = 0;
async function attachTask(id) {
  const seq = ++attachSeq;
  swMark("click");
  // Attaching is looking at it, so a new card's mark goes. See js/newcard.js.
  newCardClear(id);
  // And whatever folds hide its row in the lists are opened, so it can be found there. See js/reveal.js.
  if (typeof revealCard === "function") revealCard(id);
  // Already in a window of its own, so raise that. Two views must not both take input on one terminal
  // (docs/terminal/supervision-design.md).
  if (poppedOut(id)) {
    const what = await popOutTask(id);
    // Said from what happened, because a claim can be a heartbeat stale. A raised window says nothing more.
    if (what === "raised") {
      if (!soloBus) toast("it is in its own window", "raised it for you");
    } else if (what === "opened") {
      toast("it was not there any more", "opened it again");
    }
    // `unreachable` and `blocked` have both already said so.
    return;
  }
  // Recorded where it is actually reached. The popped-out path above records its own side. See `rememberPlace`.
  rememberPlace(id, "here");
  // The card is already in the board's list, with the fields the single read answers with, so its terminal opens at
  // once and the read only refreshes it.
  const listed = typeof lastTasks !== "undefined" && lastTasks.find(t => t.id === id);
  // `supervised` is the whole test: atrium holds the runner, so there is something to attach to. (A card with no
  // runner is never supervised, so `termCold` would add nothing here.)
  if (listed && listed.supervised) {
    const shown = Object.assign({}, listed);
    const warm = takePrewarmed(id);
    swMark("card", warm ? "list+prewarm" : "list");
    const read = warm || api(`/v1/tasks/${id}`);
    openTerm(shown);
    refreshAttachedCard(shown, read);
    return;
  }
  try {
    const warm = takePrewarmed(id);
    const card = await (warm || api(`/v1/tasks/${id}`));
    // A later attach won while this read was out, and opening this card now would put the pane back on it.
    if (seq !== attachSeq) return;
    swMark("card", warm ? "prewarm" : "get");
    openTerm(card);
  }
  catch (e) { toast("could not attach", e.message); }
}

// The answer to the read `attachTask` left running. Applied only if the pane still shows that card: `shown` is the
// object `openTerm` set as `termTask`, so identity is the test.
const REFRESH_FIELDS = ["display_title", "title", "pid", "status", "runner", "worktree", "parked_at"];
async function refreshAttachedCard(shown, read) {
  let fresh;
  try { fresh = await read; } catch (e) { rlog("late card read failed for", shown.id, "-", e && e.message); return; }
  if (!fresh || termTask !== shown) return;
  if (!REFRESH_FIELDS.some(k => shown[k] !== fresh[k])) return;
  // Only the fields the pane draws: an older read must not undo an id retag, a theme save or an alias set while it
  // was out.
  for (const k of REFRESH_FIELDS) if (k in fresh) shown[k] = fresh[k];
  // A pane that already says it exited stays as it is. The socket closes first, and the read that answers after
  // would put the live name, pid and path back over a dead pane.
  const pane = document.getElementById("term-pane");
  if (pane && pane.classList.contains("dead")) return;
  paintTermTitle(shown);
  paintTermChips(shown);
  renderTermList();
}

// Whether this card is showing in a window of its own. Two sources: a handle this page opened, and a claim from a
// window that outlived a reload of this one.
function poppedOut(id) {
  const held = popOuts.get(id);
  if (held && !held.closed) return true;
  const at = soloHeld.get(id);
  if (!at) return false;
  // Gone quiet. Dropped rather than left, so this answers the same way next
  // time without waiting for anything else to notice.
  if (Date.now() - at > soloClaimFor) { soloHeld.delete(id); return false; }
  return true;
}

function attachCurrent() {
  if (!current) return;
  const task = current;
  detail.close();
  openTerm(task);
}

// Keyed with the card menu's terminate. See oneAtATime in js/core.js.
function killTask() {
  if (!current) return;
  return oneAtATime("kill:" + current.id, () => killTaskNow(current));
}

async function killTaskNow(t) {
  if (!await killAsk(t)) return;
  detail.close();
  await killGo(t.id, t);
}

// Recap commits on change. Tags and the description wait for "Save changes".
const patchOnChange = (id, build) =>
  document.getElementById(id).addEventListener("change", e => patch(build(e.target.value)));

patchOnChange("d-recap", v => ({ recap: v }));

// Tags and the description are held until "Save changes", so a poll repaint must not overwrite a draft.
let tagDraft = [], tagsFor = "", whyFor = "";
const whyDirty = () => document.getElementById("d-why").value !== ((current && current.why) || "");
document.getElementById("d-why").addEventListener("input", () => paintSave());
const tagsDirty = () => JSON.stringify(tagDraft) !== JSON.stringify((current && current.tags) || []);
function paintTags() {
  setHTML(document.getElementById("d-tag-chips"), tagDraft.map(t =>
    `<span class="chip tagchip">${esc(t)}<button type="button" class="tag-x" aria-label="remove ${esc(t)}"` +
    ` onclick="dropTag('${esc(t).replace(/'/g, "&#39;")}')">&times;</button></span>`).join(""));
  paintKnownTags();
  paintSave();
}
function dropTag(t) { tagDraft = tagDraft.filter(x => x !== t); paintTags(); }
document.getElementById("d-tags").addEventListener("keydown", e => {
  if (e.key !== "Enter" && e.key !== ",") return;
  e.preventDefault();
  const v = e.target.value.trim().toLowerCase();
  e.target.value = "";
  if (v) addTag(v);
});

// Every tag already in use, so the second card gets the same spelling as the first.
function knownTags() {
  const seen = new Set();
  (allStack || []).forEach(t => (t.tags || []).forEach(x => { if (isPickableGroup(x)) seen.add(x); }));
  return [...seen].sort();
}

function paintKnownTags() {
  const host = document.getElementById("d-tag-known");
  if (!host) return;
  const typed = document.getElementById("d-tags").value.trim().toLowerCase();
  const mine = new Set(tagDraft);
  const rest = typed ? knownTags().filter(t => !mine.has(t) && t.includes(typed)).slice(0, 6) : [];
  setHTML(host, rest.map(t =>
    `<a onclick="addTag('${esc(t).replace(/'/g, "&#39;")}')">${esc(t)}</a>`).join(""));
}
function helpTip(t) { return `<span class="help" tabindex="0" data-tip="${esc(t)}">?</span>`; }

function addTag(tag) {
  if (!tagDraft.includes(tag)) tagDraft.push(tag);
  paintTags();
}

function paintSave() {
  const dirty = tagsDirty() || whyDirty();
  document.getElementById("d-save").disabled = !dirty;
  document.getElementById("d-save-note").textContent = dirty ? "edits are kept when you save" : "";
}

async function saveChanges() {
  const body = {};
  if (tagsDirty()) body.tags = tagDraft;
  if (whyDirty()) body.why = document.getElementById("d-why").value;
  if (Object.keys(body).length) await patch(body);
  paintSave();
}

// Holding the repaint while you type is turned off, because the edit survives a repaint.
const HOLD_WHILE_TYPING = false;

let heldUpdate = false;

// Stops the board rewriting itself until you say otherwise, for inspecting a node in devtools.
let paintPaused = false;
// The banner's own words, kept so unpausing puts them back. The hold-while-typing case shares the banner.
const HELD_TYPING = "&#8635;&nbsp; paused while you type, click to catch up";
function togglePaintPause(on) {
  paintPaused = (on === undefined) ? !paintPaused : !!on;
  const el = document.getElementById("held");
  if (el) el.innerHTML = paintPaused
    ? "&#10073;&#10073;&nbsp; frozen for inspection. shift-P or click to resume"
    : HELD_TYPING;
  showHeld(paintPaused);
  if (!paintPaused) refresh();
}
document.addEventListener("keydown", e => {
  // Shift and P, and not while anything is taking text: a capital P belongs in
  // whatever is being typed.
  if (e.key !== "P" || e.ctrlKey || e.altKey || e.metaKey) return;
  const el = document.activeElement;
  if (el && (el.tagName === "TEXTAREA" || el.tagName === "INPUT" || el.isContentEditable)) return;
  e.preventDefault();
  togglePaintPause();
});

function isEditing() {
  if (paintPaused) return true;
  if (!HOLD_WHILE_TYPING) return false;
  const el = document.activeElement;
  if (el && (el.tagName === "TEXTAREA" || (el.tagName === "INPUT" && el.type !== "range"))
      && !el.closest("dialog")) {
    return true;
  }
  // A pattern or command you changed but have not acted on yet counts as an
  // edit in progress even after the field loses focus.
  return [...document.querySelectorAll("#perms-list .pat, #perms-list .cmd.edit")]
    .some(f => f.dataset.touched === "1" || (f.defaultValue !== undefined && f.value !== f.defaultValue));
}

// Is something selected right now. A repaint can throw away the nodes a selection is anchored in, so one waits.
function isSelecting() {
  const sel = typeof getSelection === "function" ? getSelection() : null;
  if (!sel || !sel.rangeCount || sel.isCollapsed) return false;
  return String(sel).length > 0;
}

// Catch up as soon as the selection goes away, and not at the next poll.
function keepUpWithSelection() {
  document.addEventListener("selectionchange", () => {
    if (heldUpdate && !isSelecting() && !isEditing()) paintSoon();
  });
}

function showHeld(show) {
  document.getElementById("held").classList.toggle("on", !!show);
}

function applyHeld() {
  // The banner is one button for two reasons to be paused, so pressing it answers both.
  if (paintPaused) { togglePaintPause(false); return; }
  heldUpdate = false;
  showHeld(false);
  repaintLists();
}

// `fromStore` is a pass that re-read nothing the lists draw from. The views that paint from held cards repaint, and the
// runners page and the history, which fetch their own, do not.
function repaintLists(signal, fromStore) {
  const view = document.querySelector(".tab.on").dataset.view;
  if (fromStore && (view === "runners" || view === "history")) return;
  const render = {
    board: renderBoard, stack: renderStack, perms: renderPerms,
    runners: renderRunners, terms: renderTerms,
    // The chat view's list is the terminals' list. The conversation beside it is the phone page, live by its own stream.
    chat: () => renderTermList(),
    queue: () => Promise.resolve(renderTermList()).then(() => yqPaint()),
    history: () => renderHistory(false, true),
    // The audit pane is live by its own `audit` delta (`onAuditEvent`), so there is nothing to repaint.
    audit: () => Promise.resolve(),
    // Not live at all: read on open and on `more`, so a board event repaints nothing. See js/chatter.js.
    chatter: () => Promise.resolve(),
    // Live by its own `backlog` and `report` events. See js/backlog.js.
    backlog: () => Promise.resolve(),
    // Read on open and on its refresh button. See js/hubrepos.js.
    hubrepos: () => Promise.resolve(),
    // Sample data that repaints itself on a click, so a board event has nothing to do. See js/ciloop.js.
    ciloop: () => Promise.resolve(),
    // Live by its own `pr` events, like the audit pane. See js/pulls.js.
    pulls: () => { pullsPaint(); return Promise.resolve(); },
    // Live by its own `usage` events. See js/usage-charts.js.
    usage: () => Promise.resolve(),
    // Read on open, and every 3s while a probe runs. See js/caps.js.
    caps: () => Promise.resolve(),
    // Read on open, on an `item` event and on its own timer. See js/items.js.
    items: () => Promise.resolve()
  }[view];
  // A view nobody wired up must not stop the repaint, because every other list is behind this call.
  if (typeof render !== "function") {
    console.error("no renderer for the " + view + " view");
    return;
  }
  // Returned so a refresh pass can await the paint's own fetches, and given the pass's abort signal so the watchdog can
  // cancel them.
  return render(signal).catch(e => console.error(e));
}

// One refresh for a burst of events. A working agent changes its card constantly.
const REFRESH_DEBOUNCE = 300;
const REFRESH_MAXWAIT = 1500;
let refreshTimer = 0;
let refreshFirst = 0;
function passSoon() {
  const now = Date.now();
  if (!refreshFirst) refreshFirst = now;
  if (refreshTimer) clearTimeout(refreshTimer);
  const wait = Math.min(REFRESH_DEBOUNCE,
    Math.max(0, refreshFirst + REFRESH_MAXWAIT - now));
  refreshTimer = setTimeout(() => {
    refreshTimer = 0;
    refreshFirst = 0;
    runPass();
  }, wait);
}

// What the next pass has to re-read. Each thing is fetched only when something said it changed, and a pass with nothing
// marked repaints from what is held.
const want = { tasks: true, perms: true, shares: true, health: true };
function wantAll() { want.tasks = want.perms = want.shares = want.health = true; }

// Everything, soon. The stream reopening, a room coming or going, and every
// action on the page that changed something and wants to see the result.
function refreshSoon() { wantAll(); passSoon(); }
// Nothing new to read: repaint from what is held.
function paintSoon() { passSoon(); }
function permsSoon() { want.perms = true; passSoon(); }
function healthSoon() { want.health = true; passSoon(); }

// What `/v1/health` says, applied. Also what the `health` event says (r-017): it is sent on a halt, when the
// settle window opens and once when it closes, so nothing re-reads while settling. It carries no build.
function applyHealth(h) {
  // Before anything else reads it. A daemon that is still putting sessions back says so here, and the arrival
  // alert re-seeds rather than announcing six terminals you restarted yourself.
  alerting.settling(!!h.settling);
  const el = document.getElementById("halted");
  el.style.display = h.halted ? "flex" : "none";
  if (h.halted) {
    document.getElementById("halt-t").innerHTML =
      `agents are parked and will not reconnect until you restart. <code>${esc(h.cause)}</code>`;
  }
}
function onHealthEvent(e) {
  let h = null;
  try { h = JSON.parse(e.data); } catch (err) {}
  if (!h || typeof h !== "object") { healthSoon(); return; }
  applyHealth(h);
}

// A task event that is not a whole row says a card changed and not what to, so the list is read again, at most once
// every TASKS_EVERY. Trailing, so the read comes after the burst.
const TASKS_EVERY = 5000;
let tasksTimer = 0;
function tasksSoon() {
  if (tasksTimer) return;
  const fire = () => {
    // A read still in flight has not stamped cardsReadAt yet, so firing now would queue a second read behind it.
    if (cardsLoading) { cardsLoading.then(fire, fire); return; }
    const wait = cardsReadAt + TASKS_EVERY - Date.now();
    if (wait > 0) { tasksTimer = setTimeout(fire, wait); return; }
    tasksTimer = 0;
    want.tasks = true;
    passSoon();
  };
  tasksTimer = setTimeout(fire, Math.max(0, cardsReadAt + TASKS_EVERY - Date.now()));
}

// `task`: a whole row goes into the map and repaints with no request. A popped-out window only cares about its own
// card. See `soloTaskEvent`.
function onTaskEvent(e) {
  let d = null;
  try { d = JSON.parse(e.data); } catch (err) {}
  if (typeof dockKick === "function") dockKick(d && d.id);
  hearActivity(d);
  if (cardRowComplete(d) && typeof composeFollow === "function") composeFollow(d);
  if (termOnly()) { soloTaskEvent(d); return; }
  if (cardRowComplete(d)) {
    const wentDone = typeof walkOfferEvent === "function" && walkOfferEvent(d, cardRows.get(d.id));
    upsertCard(d);
    if (wentDone) runPass(); else paintSoon();
    return;
  }
  // A card the board has never heard of is read for now, so its alert does not wait for TASKS_EVERY. Once per id,
  // because an id that never lists would make every event a read.
  if (d && d.id && !cardRows.has(d.id) && !askedFor.has(d.id)) {
    askedFor.add(d.id);
    want.tasks = true;
    passSoon();
    return;
  }
  tasksSoon();
}
// Ids a task event named before the list held them, so each is read for once. See `onTaskEvent`.
const askedFor = new Set();

// A card doing something, told to the ready alert so it can wait for quiet. A whole row counts only when its live
// activity changed, because its clocks always tick.
function hearActivity(d) {
  if (!d || !d.id || typeof alerting === "undefined") return;
  if (!cardRowComplete(d)) { alerting.activity(d.id); return; }
  const was = termOnly() ? soloRow : cardRows.get(d.id);
  const shape = a => JSON.stringify(a || null, (k, v) => /seconds$/.test(k) ? undefined : v);
  if (!was || shape(was.activity) !== shape(d.activity)) alerting.activity(d.id);
}

// `task-removed`: with an id, that card goes. Without one it was the sweep,
// which does not say which, so the list is read again.
let roomsSeen = null;
function onTaskRemovedEvent(e) {
  let d = {};
  try { d = JSON.parse(e.data) || {}; } catch (err) {}
  if (termOnly()) { soloTaskEvent(d.id ? d : null); return; }
  if (d.id) { dropCard(d.id); paintSoon(); return; }
  want.tasks = true;
  passSoon();
}

// The safety resync, the only poll left on the page, for a stream that dropped without closing. Only while the page is
// visible: a hidden tab reads everything when it is shown.
const RESYNC_MS = (typeof window !== "undefined" && window.__atriumResyncMs) || 60000;
function startResync() {
  setInterval(() => {
    if (document.visibilityState !== "visible") return;
    runRefresh();
    // The room chip too. See `startRooms`.
    if (typeof hubIsHub !== "undefined" && hubIsHub) loadHubRooms();
    if (typeof dockResync === "function") dockResync();
  }, RESYNC_MS);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") refreshSoon();
  });
}

// Single-flight: one full pass at a time. A trigger during a pass marks the board dirty and runs exactly one more, so a
// burst of events cannot pile up fetches. A pass that hangs past RUN_TIMEOUT is aborted.
const RUN_TIMEOUT =
  (typeof window !== "undefined" && window.__atriumRunTimeout) || 30000;
let refreshInFlight = false;
let refreshDirty = false;
let refreshController = null;
// Counts passes as they start, so a waiter can ask for one that began after it
// did. The hub restart cover waits on one. See `onRefreshSettled`.
let refreshSeq = 0;
// A full pass: everything read again. Boot, the safety resync, and the tests.
function runRefresh() { wantAll(); runPass(); }
function runPass() {
  if (refreshInFlight) { refreshDirty = true; return; }
  refreshInFlight = true;
  const seq = ++refreshSeq;
  refreshDirty = false;
  if (refreshController) refreshController.abort();
  refreshController = typeof AbortController !== "undefined"
    ? new AbortController() : null;
  const ctrl = refreshController;
  let watchdog = 0;
  const guard = new Promise(done => {
    watchdog = setTimeout(() => {
      // Abort the stale pass to release its sockets, and mark the board dirty so the next one repaints.
      if (ctrl) ctrl.abort();
      refreshDirty = true;
      done();
    }, RUN_TIMEOUT);
  });
  Promise.race([
    Promise.resolve(pass(ctrl && ctrl.signal)).catch(() => {}),
    guard
  ]).finally(() => {
    clearTimeout(watchdog);
    refreshInFlight = false;
    if (typeof onRefreshSettled === "function") onRefreshSettled(seq);
    if (typeof onDownRefreshSettled === "function") onDownRefreshSettled(seq);
    if (refreshDirty) {
      refreshDirty = false;
      const streak = typeof apiFailStreak === "number" ? apiFailStreak : 0;
      const backoff = streak > 0 ? Math.min(5000, 500 * streak) : 0;
      setTimeout(runPass, backoff);
    }
  });
}

// Called after an action that changed a card, so the result shows now. A control that only changes how the lists are
// drawn calls `repaintLists`.
function refresh() {
  want.tasks = true;
  return pass();
}

async function pass(signal) {
  // A popped-out window polls for one card, or it would alert for every other one.
  if (termOnly()) return soloRefresh();

  // The roll call, on every board poll. A solo window's claim can expire while the window is still open, as through a
  // hub restart, and this gets it back.
  if (soloBus) soloBus.postMessage({ type: "solo-who" });

  // A running deadline is re-read from the daemon, so the label cannot drift. A read that failed is retried here too.
  if (want.health && (globalAutoStale || (globalAuto && globalAutoLeft > 0))) loadGlobalAuto();

  // A pass is done only when everything it started has settled, so the jobs are awaited at the end.
  const jobs = [];

  // Taken now, put back if the read fails. See `want`.
  const take = { tasks: want.tasks, perms: want.perms, shares: want.shares, health: want.health };
  want.tasks = want.perms = want.shares = want.health = false;
  const cards = take.tasks
    ? loadCards(signal).catch(() => { want.tasks = true; })
    : Promise.resolve();
  // The local queue and every room's, read together because they are drawn
  // and counted as one. A failed local read keeps what was held.
  const permsJob = take.perms
    ? Promise.all([
        loadPerms(signal).catch(() => { want.perms = true; }),
        remoteRequests().catch(() => [])
      ]).then(([, remote]) => { remoteLocal = remote; })
    : Promise.resolve();

  // The alerts below read `lastTasks`, which the view sets as it paints, so they wait for the paint.
  let painted = Promise.resolve();
  if (isEditing()) {
    // Hold the repaint, but keep the counters, sounds and toasts live: those
    // are what tell you something arrived.
    heldUpdate = true;
    showHeld(true);
  } else if (isSelecting()) {
    // Withheld without saying so. See `isSelecting`.
    heldUpdate = true;
  } else {
    if (heldUpdate) { heldUpdate = false; showHeld(false); }
    painted = Promise.all([cards, permsJob])
      .then(() => repaintLists(signal, !take.tasks && !take.perms));
    jobs.push(painted);
  }

  // What is lent out, so a card can say so and the menu knows without asking.
  // Read at load, on a resync, and after this page starts or stops a share.
  if (take.shares) jobs.push(loadShares());

  // Waiting and permissions are worked out whichever view is open, for the badges, the title and the alert. The nag
  // covers every machine.
  jobs.push(Promise.all([cards, permsJob, painted]).then(() => {
    const waiting = cardsLoaded ? cardsWaiting() : null;
    const ready = cardsLoaded ? cardsReady() : null;
    const local = permsLoaded ? permsLocal : null;
    const remote = remoteLocal;
    // A local queue never read stays null, so the badge keeps what it said and does not drop to zero.
    const perms = local ? local.concat(remote) : (remote.length ? remote : null);
    if (waiting) {
      // The count is for the title and the alerts. A blocked tool is left to the permission alert, a new session does
      // not ring, and a card waiting on its own children is not waiting on you.
      const every = cardList();
      alerting.check("waiting", ready.filter(t =>
        t.status !== "needs-permission" && !justStarted(t) && !hasRunningChild(t, every)), t => ({
        title: wasAsked(t)
          ? `${t.display_title} asked you something`
          // Named for what it is. A card stopped on another session still rings, because that peer may never answer.
          : askedAPeer(t)
          ? `${t.display_title} is waiting on ${t.ask_peer}`
          : `${t.display_title} is ${statusLabel(t.status)}`,
        body: readyBecause(t)
      }));
    }
    // A card that was not there before, whoever made it. The waiting alert leaves `justStarted` cards out, so this is
    // the one that says it.
    if (lastTasks && lastTasks.length) {
      alerting.check("arrived", lastTasks.filter(t => !over(t)), t => ({
        title: `${t.display_title} is on the board`,
        body: t.why || t.worktree || "a new card"
      }));
      // A running card whose screen says it finished, with no turn-end. Worded as a guess, and keyed on when it was
      // flagged so a later stall rings again. See looksidle.go.
      alerting.check("looksidle", lastTasks
        .filter(t => t.activity && t.activity.looks_idle && !over(t) && !isWaiting(t) && !hasRunningChild(t, lastTasks))
        .map(t => Object.assign({}, t, {
          id: `${t.id}#idle#${t.activity.idle_at}`, task_id: t.id
        })), t => ({
        title: `${t.display_title} looks idle`,
        body: "looks idle (no turn-end received)"
      }));
      // An agent-launched card that is stuck: it stopped without reporting, or one tool call has run too long. The room
      // steps `escalation.count` on its backoff (internal/daemon/a2a.go), and each step rings once. Only when the
      // gear's setting says alert.
      if (alerting.get().stuck === "alert") {
        alerting.check("stuck", lastTasks
          .filter(t => isStuck(t) && !isBlocker(t))
          .map(t => Object.assign({}, t, {
            id: `${t.id}#${t.escalation.source}#${t.escalation.count}`, task_id: t.id
          })), t => ({
          title: t.escalation.text,
          body: t.spawned_by ? `launched by ${t.spawned_by}` : (t.why || t.worktree || "")
        }));
      }
      // A blocker rings whatever the setting says: a card that never got going, held at a prompt. Each step of the
      // backoff rings once.
      alerting.check("blocker", lastTasks
        .filter(t => isBlocker(t))
        .map(t => Object.assign({}, t, {
          id: `${t.id}#${t.escalation.source}#${t.escalation.count}`, task_id: t.id
        })), t => ({
        title: `${t.display_title} is BLOCKED`,
        body: blockerReason(t) + (t.spawned_by ? ` Launched by ${t.spawned_by}.` : "")
      }));
      paintToastLogBadge();
    }
    if (perms) {
      badge("c-perm", perms.length);
      // Named too, because which agent is frozen decides whether it can wait. Not while board-wide auto is about to
      // answer it. See `permsToAnnounce`.
      alerting.check("permission", permsToAnnounce(perms), p => ({
        title: `${p.agent || "an agent"} needs permission`,
        body: permLine(p)
      }));
      alerting.nag(perms);
    }
    // Retire any toast whose request or task has since been answered.
    if (waiting && perms) {
      reapToasts(new Set([...waiting.map(t => t.id), ...ready.map(t => t.id), ...perms.map(p => p.id),
        ...lastTasks.filter(isBlocker).map(t => `${t.id}#${t.escalation.source}#${t.escalation.count}`)]));
    }
    // Cards that are ready, plus requests waiting to be answered. The waiting list holds both, so the blocked ones are
    // left out here or they count twice.
    retitle(waiting && waiting.filter(t => t.status !== "needs-permission").length,
      perms && perms.length);
  }));

  // Health at load, on a resync and on a `halted` event. A new build only arrives with a restart, which reopens the
  // stream.
  if (take.health) jobs.push(api("/v1/health", { signal }).then(h => {
    checkBuild(h.build);
    applyHealth(h);
  }).catch(() => { want.health = true; }));

  // Wait for the whole fan-out, so the single-flight guard runs the next pass only when every socket is back.
  await Promise.allSettled(jobs);
}

function connect() {
  // `/v1/events` on a plain daemon, and one of the hub's two spellings on a hub. An EventSource sets no headers, so the
  // room goes in the URL. See `js/rooms.js`.
  const es = new EventSource(
    typeof eventsURL === "function" ? eventsURL() : "/v1/events");
  const conn = document.getElementById("conn");
  const label = document.getElementById("conn-t");
  // A reconnect means the daemon went and came back, so settings are re-read. A stale "approving everything" badge
  // would stop the operator watching the queue.
  es.onopen = () => {
    conn.classList.add("live");
    conn.classList.remove("down");
    label.textContent = "live";
    // On a hub the room counter carries this, so that two indicators cannot
    // disagree about whether the board is connected. See `paintRooms`.
    if (typeof paintRooms === "function") paintRooms();
    loadGlobalAuto();
    if (typeof loadHubHosts === "function") loadHubHosts();
    if (typeof loadHubProfile === "function") loadHubProfile();
    if (typeof loadHubPack === "function") loadHubPack();
    if (typeof loadHubTransports === "function") loadHubTransports();
    // Assume the daemon is coming up until it says otherwise, because the first list of cards can be read before the
    // health flag that explains it.
    alerting.settling(true);
    // The growlers the reopened stream says first were open before it dropped, so they seed rather than ring.
    if (typeof growlReseed === "function") growlReseed();
    // And pull the cards now, because after a restart the held state is stale. `refreshSoon` is debounced.
    refreshSoon();
    // A stream that dropped may have missed an `audit` delta. `onAuditEvent` does nothing while the pane is closed. See
    // js/audit.js.
    if (typeof onAuditEvent === "function") onAuditEvent();
    // Rows written while the stream was down were never announced, so an open
    // usage tab reads again.
    if (typeof onUsageStreamOpen === "function") onUsageStreamOpen();
    // Same for the pulls rows: an event may have been missed. See js/pulls.js.
    if (typeof onPullsStreamOpen === "function") onPullsStreamOpen();
    // A hub restart cover comes down on the stream coming back, and a pause is
    // re-read. See js/hubrestart.js.
    if (typeof onHubStreamOpen === "function") onHubStreamOpen();
    if (typeof onBoardStreamUp === "function") onBoardStreamUp();
  };
  es.onerror = () => {
    boardOnStream = false;
    conn.classList.remove("live");
    conn.classList.add("down");
    label.textContent = "reconnecting";
    if (typeof paintRooms === "function") paintRooms();
    // The hub restart cover counts this as the old hub going. See
    // js/hubrestart.js.
    if (typeof onHubStreamDrop === "function") onHubStreamDrop();
    // And the down cover, when nobody said atrium would go. See js/down.js.
    if (typeof onBoardStreamDown === "function") onBoardStreamDown();
    // A refusal (a 4xx) closes an EventSource for good, so nothing would clear the pill: open it again.
    if (es.readyState === EventSource.CLOSED) setTimeout(connect, 3000);
  };
  // Each event re-reads only what it is about. See `want`.
  es.addEventListener("task", onTaskEvent);
  es.addEventListener("task-removed", onTaskRemovedEvent);
  es.addEventListener("permission", permsSoon);
  es.addEventListener("halted", healthSoon);
  es.addEventListener("health", onHealthEvent);
  // A card that has gone takes its remembered placement with it. See `rememberPlace`. The sweep carries no id, so
  // placements for swept cards linger, which is harmless.
  es.addEventListener("task-removed", e => {
    try {
      const d = JSON.parse(e.data) || {};
      if (d.id) forgetPlace(d.id);
    } catch (err) {}
  });
  // A review row changed: the whole row, which replaces the one held. See js/pulls.js.
  es.addEventListener("pr", e => {
    if (typeof onPrEvent === "function") onPrEvent(e);
  });
  // A step of a pasted link being opened: a line over the board, not a dialog. See js/fixtures.js.
  es.addEventListener("open-progress", e => {
    if (typeof onOpenProgress === "function") onOpenProgress(e);
  });
  // A step of a close: a row in the close dialog. See closeCardNow in js/sharing.js.
  es.addEventListener("close-progress", e => {
    if (typeof onCloseProgress === "function") onCloseProgress(e);
  });
  es.addEventListener("backlog", () => {
    if (typeof onBacklogEvent === "function") onBacklogEvent();
  });
  es.addEventListener("item", () => {
    if (typeof onItemEvent === "function") onItemEvent();
  });
  es.addEventListener("report", () => {
    if (typeof onBacklogEvent === "function") onBacklogEvent();
  });
  es.addEventListener("audit", () => {
    if (typeof onAuditEvent === "function") onAuditEvent();
  });
  // A usage row was written: one turn's spend, added to the newest bucket of the usage tab when it is open. A row moves
  // no card, so no refresh. See js/usage-charts.js.
  es.addEventListener("usage", e => {
    if (typeof onUsageEvent === "function") onUsageEvent(e);
  });
  // A room's numbers for the rooms dashboard, drawn into its tile in the open room menu. See js/rooms-dash.js.
  es.addEventListener("room-stats", e => {
    let d;
    try { d = JSON.parse(e.data); } catch (err) { return; }
    if (typeof onRoomStats === "function") onRoomStats(d);
    if (typeof loadHomes === "function") loadHomes();
  });
  es.addEventListener("keepalive", e => {
    if (typeof onKeepaliveEvent === "function") onKeepaliveEvent(e);
    let d = null;
    try { d = JSON.parse(e.data); } catch (err) {}
    // The card's own `task` event follows with its whole row, so only an event naming no card reads the list.
    if (!d || !d.task_id) tasksSoon();
  });
  // A room's notice for a person: a held notice, or a line it cleared. See docs/changes/r-hold-notices.md.
  es.addEventListener("notice", e => {
    let d = {};
    try { d = JSON.parse(e.data) || {}; } catch (err) { return; }
    if (d.toast) toast(d.source || "notice", d.toast, "", "", d.about_card || d.task_id || "");
  });
  // A stop waiting for its sessions to go quiet before it restarts. See internal/daemon/stopkeep.go.
  es.addEventListener("stop-hold", e => {
    let d = {};
    try { d = JSON.parse(e.data) || {}; } catch (err) { return; }
    stopHoldNotice(d.why, Number(d.wait_seconds) || 0);
  });
  es.addEventListener("going-down", e => {
    stopHoldClear();
    let why = "";
    try { why = (JSON.parse(e.data) || {}).why || ""; } catch (err) {}
    armRestart(why);
  });
  // The hub is about to restart, or is waiting to. See js/hubrestart.js.
  es.addEventListener("hub-restart", e => {
    let d = {};
    try { d = JSON.parse(e.data) || {}; } catch (err) { return; }
    if (typeof onHubRestart === "function") onHubRestart(d);
  });
  // The hub's whole set of growlers, said on every change and once when the stream opens. See js/growl.js.
  es.addEventListener("growls", e => { if (typeof onGrowlsEvent === "function") onGrowlsEvent(e); });
  // A change request was opened or moved (data {id, state, repo, title, source, target, owner}). See js/changereq.js.
  es.addEventListener("change-request", () => { if (typeof crOnEvent === "function") crOnEvent(); });
  // An item moved: handed to a room, started there, or refused. `renderDispatch` is a single fetch, so redraw.
  es.addEventListener("dispatch", () => { renderDispatch(); });
  // A room came or went. Only the merged stream carries this. `loadHubRooms` is asked anyway, because the event does
  // not carry the host and the uptime the chip draws.
  es.addEventListener("rooms", e => {
    let d = null;
    try { d = JSON.parse(e.data); } catch (err) {}
    // Before the refresh: a room coming or going churns every id, and a late reseed announces its idle cards as new.
    if (typeof alerting !== "undefined" && alerting.reseed) alerting.reseed();
    paintHubRoomsEvent(d);
    // A mark, a join string or a stats change says `rooms` too, and moves no card: only a room coming or going re-reads.
    const names = d && Array.isArray(d.attached) ? d.attached.map(r => (r && r.name) || String(r)).sort().join(",") : null;
    const moved = names === null || names !== roomsSeen;
    if (moved) refreshSoon(); else paintSoon();
    roomsSeen = names;
    // The hub lends `/v1/themes` from its first attached room, so a board loaded before that room was back lacks its themes.
    if (moved || themesStale()) loadThemes().then(() => { if (termTask) previewTheme(termTask.theme || ""); repaintWearers(); });
  });
  es.addEventListener("board", e => {
    try { boardEvent(JSON.parse(e.data)); } catch (err) {}
  });
  es.addEventListener("overlays", e => {
    let next;
    try { next = JSON.parse(e.data) || []; } catch (err) { return; }
    noticeSharesThatDied(overlays, next);
    overlays = next;
  });
  es.addEventListener("share-progress", e => {
    let d;
    try { d = JSON.parse(e.data) || {}; } catch (err) { return; }
    // A share finished coming up, so read the list again. Stopping one has no event, so that waits for the resync
    // unless this tab stopped it.
    if (d.step === "done") { want.shares = true; passSoon(); }
    if (shareEnded || !shareFor || d.task_id !== shareFor) return;
    // `done` is ignored on purpose. The POST carries the object the dialog
    // needs, so finishing here would race it and win with less information.
    if (d.step === "done") return;
    if (d.step === "failed") { sharePaintSteps(shareAt, true); return; }
    const i = SHARE_STEPS.findIndex(s => s[0] === d.step);
    if (i < 0) return;
    shareAt = i;
    sharePaintSteps(i, false);
  });
  es.addEventListener("settings", e => {
    try {
      const s = JSON.parse(e.data);
      globalAuto = !!s.global_auto;
      globalAutoLeft = s.global_auto_seconds || 0;
      globalAutoRead = true;
      globalAutoStale = false;
      if (typeof ucHaveSetting === "function") ucHaveSetting(s);
      if (typeof repoColorsHave === "function") repoColorsHave(s);
    } catch (err) { return; }
    paintGlobalAuto();
  });
  // A forge CLI this room needs is missing, logged out or short of a scope. The daemon says it once per change, with
  // what to run and where. `cleared` ends it.
  es.addEventListener("forge-access", e => {
    let d;
    try { d = JSON.parse(e.data) || {}; } catch (err) { return; }
    if (d.cleared || !d.message) return;
    const title = d.tool + " access is missing on " + d.room;
    const held = notifyHeld("runners");
    if (!held) alerting.play("permission", "", "system");
    alerting.notify(title, d.message, "runners", "", "forge:" + d.key, "", "");
    if (!held) toast(title, d.message, "runners");
  });
  // The fixtures that came up with the daemon. Only the ones that were meant to open and did not are said, because the
  // absence of a card is not an event.
  es.addEventListener("fixtures-started", e => {
    let d;
    try { d = JSON.parse(e.data) || {}; } catch (err) { return; }
    const bad = d.failed || [];
    if (!bad.length) return;
    const ok = Number(d.started) || 0;
    const title = `${bad.length} fixture${bad.length === 1 ? "" : "s"} did not start`;
    // Named when there are few enough to name. A count alone sends you to the
    // page to find out which, and when it is one that is the whole answer.
    const body = (ok ? `${ok} started. ` : "") +
      (bad.length <= 3
        ? bad.map(f => f.label).join(", ")
        : bad.slice(0, 3).map(f => f.label).join(", ") + ` and ${bad.length - 3} more`);
    // Held with the rest while notifications are off. `play` exempts a permission kind and the toast skips `notify`, so
    // both are gated here.
    const held = notifyHeld("runners");
    if (!held) alerting.play("permission", "", "system");
    alerting.notify(title, body, "runners", "", "fixtures", "", "");
    if (!held) toast(title, body + ". the rooms tab says why", "runners");
  });
  // Atrium is asking a registry whether a newer runner is published, and a launch is waiting on the answer. Said,
  // because a button that does nothing for seconds looks hung.
  es.addEventListener("runner-check", e => {
    let d;
    try { d = JSON.parse(e.data) || {}; } catch (err) { return; }
    const el = document.getElementById("conn-t");
    if (!el) return;
    if (d.checking) {
      el.dataset.was = el.dataset.was || el.textContent;
      el.textContent = `checking ${d.label || d.runner || "runner"}`;
      return;
    }
    el.textContent = el.dataset.was || "live";
    delete el.dataset.was;
  });
  // A theme was brought, edited or deleted. Every window reloads the table and repaints its own terminal.
  es.addEventListener("themes", async () => {
    await loadThemes();
    if (termTask) previewTheme(termTask.theme || "");
  });
  es.addEventListener("hooks", async () => {
    await loadHooks();
    if (document.getElementById("hooks").open) renderHooks();
    if (document.querySelector(".tab.on").dataset.view === "runners") renderRunners();
  });
}

