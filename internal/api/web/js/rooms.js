// Which room you are looking at.
//
// ── what this file is for ────────────────────────────────────────────────────
//
// A hub serves this board and holds nothing. The agents, the terminals and the
// database live in ROOMS, which are atriums on other machines dialling in. One
// room or twenty, the board is the same board.
//
// So the header grows one control: a counter that is also a selector. Leave it
// alone and you are looking at every room at once, which is the hub's whole
// point. Pick one and the entire board becomes that room's atrium, with no room
// column, no room field and nothing asking again.
//
// ── how the scoping actually happens ─────────────────────────────────────────
//
// ONE HEADER, ADDED IN ONE PLACE. `X-Atrium-Room` on every request this page
// makes. The hub reads it and stops merging: it becomes a byte pipe to that one
// room and the answers arrive exactly as that room wrote them.
//
// Added by wrapping `fetch` rather than by editing every call site, because
// there are over a hundred of those and the board was written before rooms
// existed. A wrapper is also the only way to catch the ones that do not go
// through `api()`: the uploads, the downloads and the icon posts.
//
// A websocket cannot carry a header, so the terminal attach gets the same
// answer as a query parameter, added by wrapping `WebSocket` for the same
// reason.
//
// ── and when there is no hub ─────────────────────────────────────────────────
//
// This file does nothing at all. `/_hub/health` is the only endpoint a hub has
// and a plain daemon answers it with a 404, so the probe below is the whole of
// the feature detection: no chip, no header, no wrapper doing anything. The
// same board serves both and cannot be built twice.

// ROOM_KEY is where the choice lives. Per browser rather than per machine: two
// people looking at one hub are usually looking at different rooms, and a
// choice stored on the hub would have them fighting over it.
const ROOM_KEY = "atrium.room";

// THE ROOMS DASHBOARD PREVIEW, `?demo=rooms` and nothing else. The query flag
// is read once, here, so every branch below agrees on it from the first request
// this page makes. It makes a plain daemon pretend to be a hub with four made-up
// rooms and feeds the dropdown fixture `room-stats` snapshots. See
// js/rooms-dash.js.
//
// NO TRACE WITHOUT IT. The demo's chosen room lives in sessionStorage under its
// own key, never in ROOM_KEY, and no request carries a room while it is on, so
// dropping the query string puts the board back exactly as it was.
//
// `roomsDemoLive` is set only once the page is known to be a board, never on a
// guest page or a popped-out terminal. See `startRooms`.
const ROOMS_DEMO = /(?:^|&)demo=rooms(?:&|$)/.test(location.search.slice(1));
const ROOMS_DEMO_KEY = "atrium.demo.room";
let roomsDemoLive = false;

// hubRooms is what is attached right now, and hubIsHub says whether to believe
// it. Both are read by the header chip and by the launch dialog.
let hubRooms = [];
let hubIsHub = false;
let hubProbed = false;
let hubProbedDone;
const hubProbedP = new Promise(r => { hubProbedDone = r; });

// The attached room set as last seen, joined into one string to compare by. Null
// until the first read, so the first poll seeds it without counting as a change.
// A change here churns every card's id (see `bareId` in notify.js), so it is
// what tells the alerter to re-seed rather than announce the whole board.
let attachedRoomKey = null;

// roomNow is the chosen room, or empty for all of them.
function roomNow() {
  if (ROOMS_DEMO) {
    try { return sessionStorage.getItem(ROOMS_DEMO_KEY) || ""; } catch (e) { return ""; }
  }
  try { return localStorage.getItem(ROOM_KEY) || ""; } catch (e) { return ""; }
}

// roomUnnamed is the all-rooms view of a hub with more than one room, where the hub answers a read it neither merges
// nor borrows with a 409 asking for a room.
function roomUnnamed() {
  return hubIsHub && hubRooms.length > 1 && !roomNow();
}

// pickRoom changes what the whole board is looking at.
//
// A RELOAD, AND THAT IS THE DESIGN RATHER THAN A SHORTCUT. Scoping changes the
// answer to every request this page has already made: the cards, the queue, the
// settings, the terminals, the rules. Repainting all of it in place would mean
// a re-fetch and a redraw of every pane, including the ones that are not open,
// and any pane that missed the memo would be showing another room's data next
// to this one's. A reload is one line and cannot be half done.
function pickRoom(name) {
  try {
    // WHAT THE NEXT PAGE PUTS OVER ITSELF WHILE IT COMES UP. Read by an inline
    // script in the head, before the first paint, because the reload shows the
    // stack and then jumps to the view you were on and the frame in between is
    // somebody else's screen. See the head of index.html.
    sessionStorage.setItem("atrium.switching", name || "all rooms");
  } catch (e) {}
  // The demo's rooms are made up, so choosing one is remembered for this tab
  // only and forgets nothing real. The reload keeps `?demo=rooms`.
  if (ROOMS_DEMO) {
    try {
      if (name) sessionStorage.setItem(ROOMS_DEMO_KEY, name);
      else sessionStorage.removeItem(ROOMS_DEMO_KEY);
    } catch (e) {}
    location.reload();
    return;
  }
  try {
    if (name) localStorage.setItem(ROOM_KEY, name);
    else localStorage.removeItem(ROOM_KEY);
    // AND THE TERMINAL YOU WERE READING IS FORGOTTEN, because it was on the
    // machine you just stopped looking at.
    //
    // The board remembers one card so a restart puts you back on it. That slot
    // has no idea which room it belongs to, so switching rooms left it holding
    // another machine's card: the terminals list came up empty, correctly,
    // while the board announced it was waiting for a session to come back that
    // is not on this machine and was never coming.
    localStorage.removeItem("atrium.term");
  } catch (e) {}
  location.reload();
}

// ── the header chip ─────────────────────────────────────────────────────────

// roomExpected is a room an operator marked away, connected or not, and only while the switch is on.
const roomExpected = r => flagOn("roomoff") && !!r.expected_offline;
// roomAway is by name, for the lists that hold attached rooms.
const roomAway = name => hubInventory.some(r => r.name === name && roomExpected(r));

// paintRooms draws the counter, which is the one thing on this board that says
// what you are looking at.
//
// `2/2 rooms` when looking at everything, the room's own name when scoped. The
// operator asked for this because the only sign a room was attached used to be
// the absence of the reconnecting dialog, which reads as broken rather than as
// working.
function paintRooms() {
  const el = document.getElementById("rooms");
  const conn = document.getElementById("conn");
  if (typeof frPaint === "function") frPaint();
  if (!el) return;
  // Shown on the stored scope alone, so it survives a room that is gone and a hub read that failed.
  const back = document.getElementById("rooms-all");
  if (back) back.hidden = !roomNow();
  if (!hubIsHub) {
    el.hidden = true;
    if (conn) conn.hidden = false;
    return;
  }
  el.hidden = false;

  // TWO CONCERNS, TWO INDICATORS. The room chip counts rooms. Whether THIS board
  // still has its stream to the hub is a different fact, and folding it into the
  // count was misleading: a chip reading `reconnecting` said the rooms were in
  // trouble when the rooms were fine and it was the browser's own link that had
  // dropped. So the count always counts, and `#conn` says `reconnecting` on its
  // own, shown only while the stream is down and hidden while it is up.
  const streamUp = !conn || conn.classList.contains("live");
  if (conn) conn.hidden = streamUp;

  const room = roomNow();
  const live = hubRooms.length;
  // THE DENOMINATOR IS WHAT IS MISSING, and this is the one place whose job is
  // to say so. Every count on this board is live only, on purpose: a badge
  // saying three agents want permission on a laptop that is shut is a number
  // you cannot act on and will look at anyway. `1/2 rooms` is where the other
  // half is reported, and nowhere else.
  //
  // A room that has NEVER connected is not counted either. It cannot have
  // cards, so nothing is missing because of it: it is inventory, and the rooms
  // tab is where inventory lives.
  //
  // NEITHER IS THE HUB'S OWN MACHINE. Off is a switch somebody threw, not a
  // room that went missing, so it must not sit in the denominator making the
  // counter read as though something needs looking at.
  const unexpected = hubInventory.filter(r => r.transport !== "local" && (r.first_seen || r.attached) && !r.attached &&
    !roomExpected(r) && !hubRooms.some(h => h.name === r.name));
  const here = room ? (hubRooms.some(r => r.name === room) ? 1 : 0) : hubRooms.filter(r => !roomAway(r.name)).length;

  const label = document.getElementById("rooms-t");
  let hint;
  if (room) {
    label.textContent = room;
    hint = here
      ? `scoped to ${room}. this is that machine's atrium.`
      : `scoped to ${room}, which is not attached right now.`;
  } else {
    const total = relTotal();
    label.textContent = `${here}/${total} room${total === 1 ? "" : "s"}`;
    label.dataset.n = `${here}/${total}`;
    hint = "";
  }
  el.classList.toggle("partial", flagOn("roomoff") && !room && unexpected.length > 0);
  // `down` belonged to the folded-in stream state and coloured the whole chip as
  // though a room were in trouble. The stream now speaks through `#conn`, so the
  // room chip is never `down`: it reports rooms and nothing else.
  el.classList.remove("down");
  el.classList.toggle("cold", here === 0);
  el.classList.toggle("scoped", !!room);

  // ROOMS SET UP DIFFERENTLY, said here because this chip is the one thing on the board that is always in view.
  // Missing hooks leave activity and the message channel inert on that machine with no sign anywhere, and it
  // went unseen for hours. Every attached room counts, scoped or not: the problem is on a machine you may not
  // be looking at. One line each, in the tooltip.
  const drift = roomsWithSetupIssues();
  const differing = relDiffering(drift, relGone()).size;
  let up = document.getElementById("rooms-u");
  if (!up) { up = document.createElement("span"); up.id = "rooms-u"; up.className = "upn"; el.appendChild(up); }
  up.hidden = !differing;
  up.innerHTML = differing ? `&middot; ${differing}<span class="w"> differ</span>` : "";
  el.classList.toggle("warn", differing > 0);
  el.classList.toggle("red", drift.some(d => d.issues.some(i => i.red)));
  // One popup on hover: the hint rides in the checklist rather than in a tooltip beside it.
  delete el.dataset.tip;
  paintSetupPop(drift, hint);
}

// The checklist is a popover on hover of the pill, laid out the same in every state: rooms alphabetized, each with its
// problems grouped by kind and alphabetized inside the group, or on one line with a tick when it has none. A click in
// it pins it open so its text can be selected, and a click outside or Esc closes it.
function setupWhyNot(r, i) {
  if (i.kind === "hooks") return "settings.json unreadable";
  if (i.id === "git") return "install git there";
  return "";
}
// The newest release on GitHub, as the hub last read it. `/_hub/release` answers {latest, url, state, checked_at, hub} and
// is a 404 on an older hub, which leaves this null and the menu exactly as it was.
let releaseInfo = null;
async function loadRelease() {
  try {
    const res = await plainFetch("/_hub/release");
    releaseInfo = res.ok ? await res.json() : null;
  } catch (e) {
    releaseInfo = null;
  }
  paintRooms();
}
const relNums = v => String(v || "").replace(/^v/, "").split(/[-+]/)[0].split(".").map(n => parseInt(n, 10) || 0);
function relCmp(a, b) {
  const x = relNums(a), y = relNums(b);
  for (let i = 0; i < 3; i++) if ((x[i] || 0) !== (y[i] || 0)) return (x[i] || 0) < (y[i] || 0) ? -1 : 1;
  return 0;
}
// relState says how one machine stands: behind, current, ahead, or unknown when there is no fresh answer to compare with.
function relState(ver) {
  if (!releaseInfo || !ver) return "";
  if (releaseInfo.state !== "ok" || !releaseInfo.latest) return releaseInfo.state === "checking" ? "checking" : "unknown";
  const c = relCmp(ver, releaseInfo.latest);
  return c < 0 ? "behind" : c > 0 ? "ahead" : "current";
}
// relMark is the release half of a row's status. Ahead of the release is fine and reads as current.
function relMark(ver) {
  const st = relState(ver);
  if (st === "checking") return `<span class="mk">&hellip;</span>`;
  if (st === "unknown") return `<span class="mk" data-tip="not checked against the latest release">&ndash;</span>`;
  if (st === "behind") return `<span class="mk" data-tip="update available">behind ${esc(releaseInfo.latest)}</span>`;
  return `<span class="ok">&#10003;</span>`;
}
// relGone is the rooms the hub has seen and that are not attached now.
// relGoneItem says one thing about a room that is not attached: restarting when it said so before it went, else gone.
const relGoneItem = r => r.restarting_at
  ? `<span class="it"><span class="k">restarting</span> <span class="tx">into the new build, ${esc(shortTime(r.restarting_at))}</span></span>`
  : `<span class="it"><span class="k">not attached</span>, <span class="tx">last seen ${esc(shortTime(r.last_seen))}</span></span>`;
const relGone = () => hubInventory.filter(r => r.transport !== "local" && (r.attached || r.first_seen) &&
  !roomExpected(r) && !hubRooms.some(h => h.name === r.name)).sort((a, b) => a.name.localeCompare(b.name));
// relTotal is the one room count: the pill's denominator and the popup's "of N". The hub is not a room.
const relTotal = () => Math.max(hubRooms.filter(r => !roomAway(r.name)).length, hubInventory.filter(r =>
  r.transport !== "local" && (r.attached || r.first_seen) && !roomExpected(r)).length);
// relWarns is an issue that turns the pill: another build, or a red one. Behind the release, hooks to fix and not
// attached are said on their rows in plain color and never warn.
const relWarns = i => i.kind === "build" || relRedKinds.has(i.kind);
// relDiffering is the names that differ, the count the pill shows. The menu does not repeat it.
function relDiffering(drift, gone) {
  return new Set(drift.filter(d => d.issues.some(relWarns)).map(d => d.name));
}
const relRedKinds = new Set(["login", "runner", "hot"]);
const T = ' data-tip="click to focus"';
// rmRow is the one shape every room takes: dot, name, one status cell, and at most one button at the right.
const rmRow = (name, st, act, cls, room) => `<div class="rm${cls ? " " + cls : ""}"${room ? ` data-room="${esc(room)}"${T}` : ""}>` +
  `<h5>${esc(name)}</h5><span class="st">${st}</span><span class="act">${act || ""}</span></div>`;
const relVer = ver => releaseInfo && ver ? `<span class="ver">${esc(ver)}</span>${relMark(ver)}` : "";
function relRowHtml(name, ver, hub) {
  return rmRow(name, relVer(ver), hub ? "" : awayBtn(name), "", hub ? "" : name);
}
function relLine() {
  if (!releaseInfo) return "";
  const t = releaseInfo.checked_at ? shortTime(releaseInfo.checked_at) : "";
  const note = releaseInfo.state === "checking" ? "checking github"
    : releaseInfo.state === "ok" ? "checked " + t
    : t ? "last checked " + t : "never checked";
  return `<div class="relline"><span>releases: ${esc(note)}</span><span class="help" tabindex="0" data-tip="checks GitHub releases once a day.">?</span></div>`;
}

function setupChecklistHtml(drift, hint) {
  const by = new Map(drift.map(d => [d.name, d.issues]));
  const rooms = hubRooms.filter(r => r.setup && r.setup.answering && !roomAway(r.name)).sort((a, b) => a.name.localeCompare(b.name));
  const gone = relGone();
  // The header holds the hint and the releases line at the left and the hub at the right, over a divider. The hub is
  // not a room, so it is not in the list below it.
  const meta = (hint ? `<div class="hint">${esc(hint)}</div>` : "") + relLine();
  const hubRow = releaseInfo && releaseInfo.hub ? relRowHtml("hub", releaseInfo.hub, true) : "";
  const head = meta || hubRow ? `<div class="pophead"><div class="popmeta">${meta}</div>${hubRow}</div>` : "";
  const awayRows = hubInventory.filter(r => roomExpected(r))
    .map(r => [r.name, rmRow(r.name, `<span class="mk">away${r.expected_offline_at ? ` since ${esc(shortTime(r.expected_offline_at))}` : ""}</span><span class="help" tabindex="0" data-tip="${esc(r.expected_offline_note ? r.expected_offline_note + ". " + AWAY_HELP : AWAY_HELP)}">?</span>`,
      awayBtnOn(r.name, false), "away")]);
  if (!rooms.length && !gone.length && !awayRows.length) return head + `<div class="rm"><span class="none">no room has answered yet</span></div>`;
  // ONE list, alphabetized by name, whether the room is attached, not attached or away. Its dot and status say which.
  const html = rooms.map(r => [r.name, (() => {
    const issues = (by.get(r.name) || []).slice().sort((a, b) => a.kind.localeCompare(b.kind) || a.text.localeCompare(b.text));
    if (!issues.length) return releaseInfo && r.version ? relRowHtml(r.name, r.version) : rmRow(r.name, `<span class="ok">&#10003;</span>`, awayBtn(r.name), "", r.name);
    const idOf = i => i.kind === "hooks" ? (r.setup.hooks_unreadable ? "" : "hooks") : i.fix ? i.id : "";
    const ids = [...new Set(issues.map(idOf).filter(Boolean))];
    const ask = issues.some(i => i.kind === "hooks") ? `<button class="hookswhy" data-room="${esc(r.name)}" data-tip="what ${esc(r.name)}'s settings.json has, what this build wants, and why each differs">why?</button>` : "";
    const fix = ask + (ids.length ? `<button class="setupfix ico" data-room="${esc(r.name)}" data-id="${esc(ids.join(","))}" data-tip="fix ${esc(ids.join(", "))} on ${esc(r.name)}" aria-label="fix ${esc(ids.join(", "))} on ${esc(r.name)}">${fixIcon()}</button>` : "");
    const st = issues.map(i => {
      const text = i.kind === "hooks" ? i.text.replace(/^atrium claude hooks: /, "") : i.text;
      const why = idOf(i) ? "" : setupWhyNot(r, i);
      return `<span class="it${i.red ? " red" : relWarns(i) ? " warn" : ""}"${i.tip ? ` data-tip="${esc(i.tip)}"` : ""}><span class="k">${esc(i.kind)}</span> <span class="tx">${esc(text)}</span>${why ? ` <span class="why">(${esc(why)})</span>` : ""}</span>`;
    });
    if (relVer(r.version)) st.unshift(["current", "ahead"].includes(relState(r.version)) ? `<span class="ver">${esc(r.version)}</span>` : relVer(r.version));
    return rmRow(r.name, st.join(`<span class="sep"> &middot; </span>`), fix + awayBtn(r.name), issues.some(i => i.red) ? "bad red" : issues.some(relWarns) ? "bad" : "", r.name);
  })()]);
  const off = gone.map(r => [r.name, rmRow(r.name, relGoneItem(r), awayBtn(r.name), "", r.name)]);
  return head + [...html, ...off, ...awayRows].sort((a, b) => a[0].localeCompare(b[0])).map(x => x[1]).join("");
}
// awayBtn is the "mark away" control on a room row, only with the switch on. Rooms on the hub's own machine have it too.
// The hub row has none: the hub is not a room.
const awayBtn = name => flagOn("roomoff") ? awayBtnOn(name, true) : "";
// awayBtnOn is the away toggle as an icon. An open moon marks the room away. On an away row the moon is filled and lit,
// pressed, and a click brings the room back.
const awayBtnOn = (name, on) => {
  const tip = on ? `mark ${name} away: left out of the count until it reconnects` : `${name} is away. click to bring it back`;
  return `<button class="awaybtn ico" data-room="${esc(name)}" data-on="${on ? 1 : 0}" aria-pressed="${on ? "false" : "true"}"` +
    ` data-tip="${esc(tip)}" aria-label="${esc(tip)}">${awayIcon(!on)}</button>`;
};
// One stroke weight in currentColor, like copyIcon, so every skin colours them.
const awayIcon = away => `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true" fill="${away ? "currentColor" : "none"}"` +
  ` stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"><path d="M13.5 9.6A5.8 5.8 0 0 1 6.4 2.5a5.8 5.8 0 1 0 7.1 7.1z"/></svg>`;
const fixIcon = () => `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true" fill="none" stroke="currentColor"` +
  ` stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><path d="M10.2 2.3a3.4 3.4 0 0 0-4 4.4L2 10.9a1.5 1.5 0 0 0 2.1 2.1l4.2-4.2a3.4 3.4 0 0 0 4.4-4l-2 2-1.9-.5-.5-1.9z"/></svg>`;
const AWAY_HELP = "An away room is left out of the count and of differ, and launches skip it. The mark clears by itself the moment the room reconnects.";

function paintSetupPop(drift, hint) {
  const el = document.getElementById("rooms");
  let pop = document.getElementById("setuppop");
  if (!pop) {
    pop = document.createElement("div");
    pop.id = "setuppop";
    pop.hidden = true;
    document.body.appendChild(pop);
    let pinned = false, leave = 0;
    const close = () => { pinned = false; pop.hidden = true; };
    el.addEventListener("pointerenter", () => {
      clearTimeout(leave);
      const r = el.getBoundingClientRect();
      pop.hidden = false;
      pop.style.top = r.bottom + 2 + "px";
      pop.style.right = Math.max(8, window.innerWidth - r.right) + "px";
      const w = pop.getBoundingClientRect();
      if (w.left < 8) pop.style.right = Math.max(8, window.innerWidth - w.width - 8) + "px";
    });
    const away = () => { clearTimeout(leave); leave = setTimeout(() => { if (!pinned) pop.hidden = true; }, 250); };
    el.addEventListener("pointerleave", away);
    pop.addEventListener("pointerenter", () => clearTimeout(leave));
    pop.addEventListener("pointerleave", away);
    pop.addEventListener("pointerdown", () => { pinned = true; });
    el.addEventListener("click", close);
    document.addEventListener("pointerdown", e => { if (!pop.contains(e.target) && !el.contains(e.target)) close(); });
    document.addEventListener("keydown", e => { if (e.key === "Escape") close(); });
    const fixOne = (room, id) => id === "hooks" ? fixRoomHooks(room) : fixRoomSetup(room, id);
    pop.addEventListener("mouseup", e => {
      const row = e.target.closest && e.target.closest(".rm[data-room]");
      if (!row || e.target.closest("button, .help")) return;
      if (String(window.getSelection()).trim()) return;
      pickRoom(row.dataset.room);
    });
    pop.addEventListener("click", e => {
      const t = e.target.closest && e.target.closest("button");
      if (!t) return;
      if (t.classList.contains("awaybtn")) busyWhile(t, () => setRoomAway(t.dataset.room, t.dataset.on === "1"));
      else if (t.classList.contains("hookswhy")) openHooksWhy(t.dataset.room);
      else if (t.classList.contains("setupfix")) busyWhile(t, async () => { for (const id of t.dataset.id.split(",")) await fixOne(t.dataset.room, id); }, "fixing…");
    });
  }
  // Left alone when unchanged, so a repaint does not drop a selection.
  pop.dataset.hint = hint || "";
  const html = setupChecklistHtml(drift, hint);
  if (pop.innerHTML !== html) pop.innerHTML = html;
}

// fixRoomSetup is a checklist item's fix: `POST /v1/setup-check/fix` on that room, and the hub reads the room again.
async function fixRoomSetup(name, id) {
  try {
    const res = await api("/v1/setup-check/fix", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Atrium-Room": name },
      body: JSON.stringify({ id }),
    });
    toast("fixed " + id + " on " + name, res.backup ? "the old settings were copied to " + res.backup : "the file was created");
  } catch (e) {
    toast("nothing was changed on " + name, e.message);
  }
  try { await plainFetch("/_hub/setup-check?room=" + encodeURIComponent(name), { method: "POST" }); } catch (e) {}
  if (typeof loadHubRooms === "function") { hubRead = 0; await loadHubRooms(); }
  if (typeof renderRooms === "function") renderRooms();
}
// roomSetup is the hub's last read of one attached room's setup, or null before it has read it.
function roomSetup(name) {
  const r = hubRooms.find(x => x.name === name);
  return r && r.setup ? r.setup : null;
}

// roomsWithSetupIssues is the attached rooms that answered and are set up wrongly. A room that did not answer is
// "not answering", which is its own chip on its row and not a setup problem.
function roomsWithSetupIssues() {
  const out = [];
  const hubCommit = ((hubRooms.find(r => r.local && r.commit) || {}).commit) || "";
  for (const r of hubRooms) {
    const s = r.setup;
    if (!s || !s.answering || roomAway(r.name)) continue;
    const issues = Array.isArray(s.issues) ? s.issues.slice() : [];
    for (const i of roomAlertItems((roomStats[r.name] || {}).alert, r.name)) issues.push({ kind: i.kind, text: i.text, red: true });
    if (r.attached && r.login_needed && !issues.some(i => i.kind === "login")) issues.push({ kind: "login", text: r.login_needed, red: true });
    const c = r.commit || s.commit || "";
    // The same prefix compare as atrium-deploy's Get-RoomSkew, so the pill and the deploy check agree.
    if (c && hubCommit && !c.startsWith(hubCommit.slice(0, 7))) {
      issues.push({ kind: "build", text: "runs commit " + c.slice(0, 8) + ", hub " + hubCommit.slice(0, 8) });
    }
    if (issues.length) out.push({ name: r.name, issues });
  }
  return out;
}

// roomSetupNote is what a room's row says about its setup: the problems, one line each, and a fix button for the hooks.
function roomSetupNote(name) {
  const s = roomSetup(name);
  if (!s || !s.answering || !s.issues || !s.issues.length) return "";
  const q = esc(name).replace(/'/g, "&#39;");
  return s.issues.map(i => `<div class="setupline" data-kind="${esc(i.kind)}">
    <span class="chip warn">${esc(i.text)}</span>${i.kind === "hooks" && !s.hooks_unreadable
      ? `<button class="ghost setupfix" data-room="${esc(name)}"
        data-tip="write atrium's hooks into ${esc(name)}'s claude settings. A backup is kept first."
        onclick="busyWhile(this, () => fixRoomHooks('${q}'), 'fixing…')">fix</button>` : ""}
  </div>`).join("");
}

// fixRoomHooks is the row's fix: `POST /v1/hooks/install` for that room, the same call the hooks dialog makes, and its
// answer names the backup.
async function fixRoomHooks(name) {
  try {
    const res = await api("/v1/hooks/install", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Atrium-Room": name },
      body: "{}",
    });
    if (!res.changes) {
      toast("hooks wired on " + name, res.backup
        ? "the old settings were copied to " + res.backup : "the file was created");
      return;
    }
    const left = res.report && res.report.missing;
    const saved = res.backup ? "The old file is saved as " + res.backup + "." : "";
    const el = toast(left ? `hooks fixed on ${name}, ${left} still to fix` : `${name}'s hooks are up to date`,
      [...res.changes, saved].filter(Boolean).join(" "));
    const what = el && el.querySelector && el.querySelector(".what");
    if (what && saved && !what.querySelector("small")) {
      what.textContent = res.changes.join(" ") + " ";
      what.append(Object.assign(document.createElement("small"), { textContent: saved }));
    }
  } catch (e) {
    toast("nothing was changed on " + name, e.message);
  }
  // The hub reads the room again now rather than in five minutes, so the pill clears with the row.
  try { await plainFetch("/_hub/setup-check?room=" + encodeURIComponent(name), { method: "POST" }); } catch (e) {}
  if (typeof loadHubRooms === "function") { hubRead = 0; await loadHubRooms(); }
  if (typeof renderRooms === "function") renderRooms();
}

// openHooksWhy shows one room's hook rows as its settings.json has them, the rows this build wants, and the reason
// for each difference. The reasons are the room's own (claudeconf), so the board only lays them out.
async function openHooksWhy(name) {
  const dlg = document.getElementById("hookswhy");
  document.getElementById("hookswhy-title").textContent = name + "'s claude hooks";
  const body = document.getElementById("hookswhy-body");
  body.innerHTML = `<p class="hintline">reading ${esc(name)}'s settings.json…</p>`;
  if (!dlg.open) dlg.showModal();
  let rep;
  try { rep = await api("/v1/hooks", { headers: { "X-Atrium-Room": name } }); }
  catch (e) { body.innerHTML = `<p class="hintline">${esc(name)} did not answer: ${esc(e.message)}</p>`; return; }
  body.innerHTML = hooksWhyHtml(rep);
}

// hooksWhyHtml lays out a room's hook report: found rows, wanted rows, and each reason once under the rows it covers.
function hooksWhyHtml(rep) {
  const path = `<p class="hintline">file <code class="hw-path">${esc(rep.path || "")}</code>${rep.exists ? "" : " (not there yet, the fix creates it)"}</p>`;
  if (rep.unreadable) return path + `<p class="hw-reason">it does not parse, so atrium cannot check or fix its hooks: ${esc(rep.unreadable)}</p>`;
  if (rep.refused) return path + `<p class="hw-reason">${esc(rep.refused)}</p>`;
  const wantWhy = new Map((rep.hooks || []).filter(h => h.reason && !h.installed).map(h => [h.want, h.reason]));
  const table = (rows, mark) => {
    if (!rows || !rows.length) return `<p class="hintline">none</p>`;
    const whyOf = r => r ? r.reason || (r.new ? wantWhy.get(r.command) || "" : "") : "";
    return rows.map((r, n) => {
      const why = whyOf(r);
      return `<div class="hw-row${mark(r) ? " hw-diff" : ""}"><span class="hw-mark">${mark(r)}</span><span class="hw-hook">${esc(r.hook)}</span><code>${esc(r.command)}</code></div>` +
        (why && why !== whyOf(rows[n + 1]) ? `<p class="hw-reason">${esc(why)}</p>` : "");
    }).join("");
  };
  return path +
    `<h4>as found</h4>` + table(rep.rows, r => r.out ? "&minus; fix takes out" : r.reason ? "~ fix corrects" : "") +
    `<h4>what this build wants</h4>` + table(rep.wants, r => r.new ? "+ fix writes" : "");
}

// roomPickerRows builds the menu's rows from what is attached and known now.
//
// Factored out of `openRooms` so the same markup serves the open action and the
// live re-render (see `refreshRoomsMenu`): the menu that is already open must
// paint the exact rows it would paint if reopened, or a room that just attached
// would read one way open and another way reopened.
function roomPickerRows() {
  const room = roomNow();
  // THE TILES COME FROM rooms-dash.js, which knows nothing about this menu, so
  // the same tile can sit on a rooms page later. The all-rooms tile goes first
  // because it is the board-wide total and the way back from a scope.
  const view = typeof rvView === "function" ? rvView() : "today";
  const rows = view === "today" ? [allRoomsTileHTML(hubRooms, room === "")] : [rvViewHTML(view)];
  if (view === "today") for (const r of hubRooms) rows.push(roomTileHTML(r, roomStats[r.name], room === r.name));
  if (typeof rvSwitchHTML === "function") rows.unshift(rvSwitchHTML(view));
  // Rooms that dialled in before and are not attached now. Listed after the live
  // ones and dimmed, because the board handles an offline room by showing what it
  // last said, so switching to one is a real thing to do. A room that has never
  // connected stays out: it has nothing to show and belongs on the rooms tab.
  // The currently scoped room is drawn by the block below, so it is skipped here.
  const off = [];
  for (const r of hubInventory) {
    if (r.attached || !r.first_seen || r.transport === "local") continue;
    if (r.name === room) continue;
    if (hubRooms.some(h => h.name === r.name)) continue;
    const name = esc(r.name);
    const q = name.replace(/'/g, "&#39;");
    // A REJECT AFFORDANCE, ON A NOT-ATTACHED ROW ONLY. A stale or duplicate
    // record sits here with nothing to remove it, so this culls it from the
    // hub. It is a plain element rather than a nested button, because a button
    // inside a button is not markup a browser will honour, and it stops the
    // click so choosing to forget a room is never also choosing to look at it.
    off.push(`<button class="cold rtile-off" data-room="${name}"
      onclick="pickRoom('${q}')">
        <span class="dot"></span>
        <strong>${name}</strong>
        <span class="meta"${roomExpected(r) ? ` data-tip="${esc(r.expected_offline_note || "away")}"` : ""}>${roomExpected(r)
          ? "away" : "disconnected"}${r.last_seen
          ? " &middot; " + esc(shortTime(r.last_seen)) : ""}</span>
        <span class="roomx" aria-label="forget ${name}, removing this stale room from the hub" data-tip="forget ${name}, removing this stale room from the hub"
          onclick="event.stopPropagation();rejectRoom('${q}')">&times;</span></button>`);
  }
  // A room that was chosen and has since gone. Kept in the list so there is
  // something to click your way out of.
  if (room && !hubRooms.some(r => r.name === room)) {
    off.push(`<button class="on cold rtile-off" data-room="${esc(room)}">
      <span class="dot"></span>
      <strong>${esc(room)}</strong>
      <span class="meta">not attached</span></button>`);
  }
  if (off.length) rows.push(`<div class="rtile-offs">${off.join("")}</div>`);
  if (!hubRooms.length) {
    rows.push(`<div class="none">no room is attached. the hub serves this board
      and holds nothing, so until a room connects there is nothing to show.</div>`);
  }
  return rows.join("");
}

// openRooms is the menu the chip opens.
function openRooms() {
  const menu = document.getElementById("rooms-menu");
  if (!menu) return;
  if (!menu.hidden) { menu.hidden = true; return; }
  menu.innerHTML = roomPickerRows();
  menu.hidden = false;
  if (typeof rvFit === "function") rvFit(menu);
  // Placed from the chip rather than anchored to it, because the menu lives at
  // the end of the body and not inside the header. Clamped to the left so a
  // long room name cannot push it off the edge of a narrow window.
  // The tiles can be taller than a phone, so the panel scrolls inside itself.
  popFit(menu, document.getElementById("rooms"), { gap: 8, align: "end", shrink: true });
}

// refreshRoomsMenu repaints the OPEN picker when the attached-room set changes.
//
// The chip's counter is reactive on the `rooms` event, but the dropdown painted
// once on open and then held a snapshot: a room brought online while the menu
// was open still read as "disconnected" until the user closed and reopened it.
// Called from `loadHubRooms`, so it rides the existing `rooms` event and the
// backstop poll rather than a timer of its own.
//
// Only the rows are rewritten. The menu stays open and keeps its placement: the
// top and left set on open are left untouched so it does not jump or reposition
// under the user while they are reading it.
function refreshRoomsMenu() {
  const menu = document.getElementById("rooms-menu");
  if (!menu || menu.hidden) return;
  menu.innerHTML = roomPickerRows();
}

// roomChip is a card's room, in the aggregate view.
//
// Drawn as a tag because that is what the operator asked for: it sits with the
// tags and it can be filtered on later. Clicking it does the more useful thing
// than filtering, which is to focus the whole board on that room.
//
// USED BY EVERY LIST THAT MERGES ROOMS, which is the board, the stack and the
// history. The history called a name that had never existed, so its rows threw
// on every render and the tab drew nothing at all on a hub: a missing function
// is a silent, total failure of one view.
//
// Never drawn when scoped, because then every card is from the same room and a
// chip saying so on all of them is noise.
function roomChip(t) {
  if (!hubIsHub || roomNow() || !t || !t.room) return "";
  // NOT ON A CARD IN THE OFFLINE GROUP. That group says which rooms it holds,
  // once, in its heading, so a chip on every card repeats it. And this chip's
  // job is to focus the board on that room, which for a machine that is not
  // answering is an invitation to a board that can show nothing.
  if (t.offline) return "";
  const name = esc(t.room);
  return `<span class="chip room" style="--rhue:${roomHue(t.room)}"
    data-tip="on ${name}. click to focus on it."
    onclick="event.stopPropagation();pickRoom('${name.replace(/'/g, "&#39;")}')"
    >${name}</span>`;
}

// ── the rooms pane ──────────────────────────────────────────────────────────


// hubAttachedRows is the attached rooms, as rows for the rooms pane.
//
// Drawn beside the machines that check in rather than in a pane of their own.
// They are two ways of being the same thing, and splitting them is what made a
// hub with two rooms show an empty room list. See `renderRooms` in runners.js.
async function hubAttachedRows() {
  await loadHubRooms();
  // A PLAIN DAEMON IS A ROOM TOO, and drawing it as one is not decoration.
  //
  // A room's settings live behind the cog on its row. On a board with no hub
  // there are no rows, so without this the editor command, the picker roots,
  // the shell and the rest would have nowhere to be opened from: they would be
  // in the page and unreachable. The daemon IS the hub with its own room, which
  // is decision 3, and this is what that looks like on a machine running one
  // atrium by itself.
  if (!hubIsHub) return thisMachineRow(await loadHubLink());
  const rest = hubInventory;

  if (!rest.length) {
    return `<div class="panel"><div class="empty">
      No rooms yet. A hub serves the board; the agents run on rooms, which are machines
      that dial in. <a href="#" onclick="openRoomJoin();return false;">Add one</a> to get started.
    </div></div>`;
  }

  // Live first, then rooms that have gone quiet, then ones that were added but
  // have never dialled in. What is running is what the board is for.
  const live = rest.filter(r => r.attached);
  const off = rest.filter(r => !r.attached && r.first_seen);
  const never = rest.filter(r => !r.attached && !r.first_seen);

  // HEADERS ONLY WHEN THERE IS MORE THAN ONE KIND. When every room is just
  // connected, "connected rooms" over the top of them is a label for the
  // obvious. It earns its place only when it is telling live apart from the rest.
  const kinds = [live, off, never].filter(g => g.length).length;
  const group = (title, list) => !list.length ? "" :
    (kinds > 1
      ? `<div class="roomgroup"><span>${esc(title)}</span></div>` : "") +
    `<div class="panel roomlist">` + list.map(roomRow).join("") + `</div>`;

  return group("connected rooms", live) +
    group("disconnected", off) +
    group("added but never connected", never);
}

// thisMachineRow is the one row a board with no hub draws.
//
// No name, because there is nothing to tell it apart from: one atrium, one
// machine, and a name would be a label for a set of one. No transport badge and
// no state chip either, for the same reason. What it carries is the cog, which
// is the whole point of drawing it.
function thisMachineRow(link) {
  return `<div class="panel roomlist"><div class="roomrow has-hint">
    <div class="roomrow-top">
      <b class="roomname">this machine</b>
      <span class="grow"></span>
      <button class="ghost roomcog" data-room="" aria-label="settings for this machine" data-tip="settings for this machine"
        >&#9881;</button>
    </div>
    <div class="hintline">Editor, paste, shell and scrollback settings are behind the cog.</div>
    ${hubLinkLine(link)}
  </div></div>`;
}

// loadHubLink asks this room how its link to its hub is doing. Null on a plain daemon, which answers 404 because it has
// no hub, and on any failure: this line is an extra and must never stop the pane drawing.
async function loadHubLink() {
  try {
    const res = await plainFetch("/v1/hub-link");
    return res.ok ? await res.json() : null;
  } catch (e) {
    return null;
  }
}

// hubLinkLine says a room is NOT attached to its hub and why, with the address it tried.
//
// The hub cannot say this, because a room that never dials is a row it has no news of. Only the room knows its dial
// timed out, so its own board is where it shows. Nothing at all while attached: a line that says all is well under every
// row is the noise `roomLine` leaves out.
function hubLinkLine(link) {
  if (!link || link.up) return "";
  if (link.unreachable && link.unreachable.length) {
    const room = link.room ? `Room <b>${esc(link.room)}</b>` : "This room";
    return `<div class="hintline hublink-down">${room} cannot reach the hub at any known address.
      Tried ${link.unreachable.map(a => `<code>${esc(a)}</code>`).join(", ")}.
      If the hub moved, <code>atrium room hub &lt;host:port&gt;</code> points this room at its new address.</div>`;
  }
  const tried = link.hub ? ` Tried <code>${esc(link.hub)}</code>.` : "";
  const why = link.error ? ` ${esc(link.error)}.` : "";
  return `<div class="hintline hublink-down">Not attached to its hub.${tried}${why}
    If the hub moved, <code>atrium room hub &lt;host:port&gt;</code> points this room at its new address.</div>`;
}

// roomRow is one room, however it is doing.
//
// NO BUTTON TO FOCUS A ROOM. The counter in the header is the selector, and a
// second control doing the same thing in a different place is a second thing to
// find, to keep in step and to be surprised by. This list says what is there.
// The header says which one you are in.
function roomRow(r) {
  const here = roomNow() === r.name;
  const line = roomLine(r);
  return `<div class="roomrow${line ? " has-hint" : ""}">
    <div class="roomrow-top">
      <b class="roomname">${esc(r.name)}</b>
      ${transportBadge(r.attached && r.via ? r.via : r.transport, r.attached && r.fallback)}
      ${r.attached ? pathBadges(r.paths, r.name) : ""}
      ${sshBadge(r)}
      ${loginBadge(r)}
      ${roomState(r)}
      ${r.marked || r.state === "marked-for-deletion"
        ? `<span class="chip no">marked for deletion</span>` : ""}
      ${here ? `<span class="chip">showing this one</span>` : ""}
      ${r.attached && roomSetup(r.name) && !roomSetup(r.name).answering
        ? `<span class="chip no" data-tip="the hub asked this room about its setup and got no answer">not answering</span>` : ""}
      <span class="grow"></span>
      <button class="ghost roomcog" data-room="${esc(r.name)}"
        aria-label="settings for this room" data-tip="settings for this room">&#9881;</button>
    </div>
    ${line ? `<div class="hintline">${line}</div>` : ""}
    ${r.attached ? roomSetupNote(r.name) : ""}
  </div>`;
}

// transportBadge is how a room reaches this hub.
//
// A BADGE AND NOTHING MORE. Worth seeing at a glance, never worth a column:
// transport is ancillary noise and must not become a concept in the UI.
//
// A FALLBACK IS WORTH A COLOUR. A room on a later transport in its order is
// attached and working, and also one repair away from its first choice, which
// is something to notice without being an alarm.
// zitiLogo is the OpenZiti logo mark, vendored inline so the board needs no fetch and works offline or over an
// overlay. Source: github.com/openziti/branding, images/logos/Ziti.svg (MIT licence, the repo's LICENSE), the
// gradient disc with the white bolt, paths unchanged. The gradient id is unique per badge: a shared id breaks
// the moment the first copy is hidden or removed.
let zitiLogoSeq = 0;
function zitiLogo() {
  const id = "zlg" + (++zitiLogoSeq);
  // No whitespace between the tags: it would become text nodes in the chip and show up in its textContent.
  return `<svg class="zlogo" viewBox="0 0 201.4 201.4" aria-hidden="true">` +
    `<linearGradient id="${id}" gradientUnits="userSpaceOnUse" x1="154.4149" y1="206.1329" x2="43.0052" y2="-12.521">` +
    `<stop offset="0.004" stop-color="#FC0147"/><stop offset="0.039" stop-color="#F4044D"/><stop offset="0.9" stop-color="#0068F9"/>` +
    `</linearGradient>` +
    `<circle fill="url(#${id})" cx="100.7" cy="100.7" r="100.7"/>` +
    `<path fill="#fff" d="M101.1,10.6L44.7,96.4l32,20.9l5.3-8.1L98.7,189l55.5-86.3l-31.1-20.4l-5.3,8.2L101.1,10.6z M126.4,96.7l13.7,9.2l-36.5,55.9L86.8,82l-13.6,20.8L59.8,94l36.7-56.1l16.6,79.2L126.4,96.7z"/>` +
    `</svg>`;
}

// ZROK_MARK is the zrok rocket, the one copy. Source: github.com/openziti/zrok,
// the project's logo SVG (Apache-2.0 licence, the repo's LICENSE), the rocket path traced unchanged in its own green.
const ZROK_MARK = {
  viewBox: "41.62 64.03 125.8 166.27",
  fill: "#9BF316",
  d: "m 104.52059,64.027974 c 0,0 -12.300998,16.684095 -17.163248,24.964306 -4.8623,8.28022 -7.86765,12.84754 -10.59501,26.3339 -2.72736,13.48636 -1.27406,42.21319 -1.27406,42.21319 l -18.58752,20.04004 -15.280273,49.9615 40.422833,-6.79427 a 22.714797,11.567473 0 0 0 22.320548,9.54731 22.714797,11.567473 0 0 0 22.32712,-9.55945 l 40.72649,6.84277 -15.28027,-49.95979 -18.58916,-20.04001 c 0,0 1.45496,-28.72857 -1.2724,-42.21493 -2.72736,-13.48636 -5.73437,-18.05368 -10.59667,-26.3339 -4.8608,-8.277646 -17.14905,-24.947062 -17.15668,-24.957378 z m -0.0151,14.741718 c 0.52421,0.860497 14.76063,18.300498 18.34492,32.586238 3.65093,14.55125 3.25036,30.16797 2.29067,46.75483 -0.68395,11.82081 -5.48912,37.13724 -8.2384,50.97445 a 22.714797,11.567473 0 0 0 -12.54073,-1.9254 22.714797,11.567473 0 0 0 -12.237098,1.84921 c -2.75047,-13.84452 -7.55003,-39.12307 -8.23343,-50.93462 -0.95969,-16.58687 -1.36026,-32.20531 2.29067,-46.75656 3.57561,-14.25109 17.733538,-31.579359 18.323398,-32.548148 z m -27.999198,95.069708 6.36686,35.53319 -30.30472,9.08328 10.94985,-35.7998 z m 56.021568,0.0351 12.988,8.81667 10.9482,35.80155 -30.30311,-9.08504 z",
};

// zrokLogo is the rocket as a transport badge mark, at the same size as the ziti one.
function zrokLogo() {
  return `<svg class="zlogo zrlogo" viewBox="${ZROK_MARK.viewBox}" aria-hidden="true">` +
    `<path d="${ZROK_MARK.d}"/></svg>`;
}

function transportBadge(t, fallback) {
  const svg = d => `<svg viewBox="0 0 12 12" aria-hidden="true">${d}</svg>`;
  const icons = {
    // a padlock: mutual TLS
    mtls: svg('<rect x="2.5" y="5.5" width="7" height="5" rx="1"/><path d="M4 5.5V4a2 2 0 0 1 4 0v1.5"/>'),
    // the OpenZiti mark: an overlay service
    ziti: zitiLogo(),
    // the zrok rocket: a private share
    zrok: zrokLogo(),
  };
  const marks = {
    direct: ["mTLS", "a direct connection, over mutual TLS", "mtls"],
    ziti: ["ziti", "over an OpenZiti service", "ziti"],
    zrok: ["zrok", "over a private zrok share", "zrok"],
    "zrok-public": ["zrok", "over a public zrok share", "zrok"],
    local: ["here", "this hub's own machine, over a pipe inside one process", ""],
  };
  const m = marks[t] || [t || "?", "how this room reaches the hub", ""];
  const cls = "chip tp" + (m[2] ? " tp-" + m[2] : "") + (fallback ? " warn" : "");
  const tip = fallback ? `${m[1]}: on ${m[0]} because its first choice did not answer` : m[1];
  return `<span class="${cls}" data-tip="${esc(tip)}">${icons[m[2]] || ""}${esc(m[0])}${
    fallback ? ` <span class="tp-fb">fallback</span>` : ""}</span>`;
}


// pathBadges: one small badge per transport KIND, in a fixed order, from the room's own view of each way to the hub
// (`paths` on the room record, see internal/link/pathstate.go). on is solid, up outlined, down wears the warning colour
// with the error in the tip, none and unlistened are greyed with a reason. A kind with two rungs shows its best one.
// Empty for a room that does not report paths, which is an older build and says nothing rather than something false.
function pathBadges(paths, room) {
  if (!Array.isArray(paths) || !paths.length) return "";
  const rank = { off: 6, on: 5, up: 4, down: 3, unlistened: 2, none: 1 };
  const why = {
    on: "the control connection is here", up: "answered a probe from the room",
    down: "did not answer the room", none: "this room has no way to dial it",
    unlistened: "the hub is not listening on it", off: "turned off on purpose. the room does not dial it",
  };
  const label = { direct: "direct", ziti: "ziti", zrok: "zrok" };
  // "mTLS" is claimed only for a rung that says it presents a client certificate (`mtls` on the path).
  const shown = p => (p.kind === "direct" && p.mtls ? "mTLS" : label[p.kind]);
  const best = {};
  for (const p of paths) {
    if (!label[p.kind]) continue;
    if (!best[p.kind] || (rank[p.state] || 0) > (rank[best[p.kind].state] || 0)) best[p.kind] = p;
  }
  const out = ["direct", "ziti", "zrok"].filter(k => best[k]).map(k => {
    const p = best[k];
    const state = rank[p.state] ? p.state : "none";
    let tip = `${shown(p)}: ${state}, ${why[state]}`;
    if (p.addr) tip += ` (${p.addr})`;
    if (p.rtt_ms) tip += `, ${p.stale ? "last measured connect time" : "connect time"} ${p.rtt_ms} ms`;
    if (p.last_error) tip += `. ${p.last_error}`;
    // A path that keeps failing is flagged, on the badge and in its tip.
    const hot = p.hammering ? " hot" : "";
    if (p.hammering) tip += `. dials to its controller keep failing, backing off`;
    // ziti and zrok carry a switch: pressing the badge turns that transport off, or back on. The room refuses to turn
    // off its last working path to the hub.
    if (room && (p.kind === "ziti" || p.kind === "zrok") && state !== "none" && state !== "unlistened") {
      const turnOn = state === "off";
      tip += `. press to turn it ${turnOn ? "on" : "off"}`;
      return `<button type="button" class="chip pth pth-${state}${hot} pthtoggle" data-room="${esc(room)}"
        data-kind="${p.kind}" data-on="${turnOn ? "1" : "0"}" data-tip="${esc(tip)}">${shown(p)}${
        turnOn ? " off" : ""}${p.hammering ? " !" : ""}</button>`;
    }
    return `<span class="chip pth pth-${state}${hot}" data-tip="${esc(tip)}">${shown(p)}</span>`;
  });
  return out.length ? `<span class="pths" role="group" aria-label="paths to the hub">${out.join("")}</span>` : "";
}

// sshList says who a room's remote access is open to, as a sentence part: `hub and m1mini`.
function sshList(a) {
  const f = (a.from || []).map(x => x === "*" ? "the hub and every room" : x);
  if (f.length < 2) return f[0] || "nobody";
  return f.slice(0, -1).join(", ") + " and " + f[f.length - 1];
}

// sshBadge is on when the room says it carries an ssh stream to its own sshd, and draws nothing otherwise.
//
// OBSERVED, NEVER A SWITCH. The room says it, and only a person at that machine can change it, so there is no
// control here. The count is how many streams are open right now.
function sshBadge(r) {
  const a = r && r.attached && r.remote_access;
  if (!a || !a.on) return "";
  return `<span class="chip" data-tip="${esc("remote access on, from " + (a.from || []).join(", "))}"
    >ssh${a.open ? " " + esc(a.open) : ""}</span>`;
}

// loginBadge is a red chip on a room whose claude login is revoked, and nothing otherwise.
//
// OBSERVED. The room read the line off a card's screen and said so on its beat, and it refuses new claude launches
// until the screens stop showing it. The chip is also the one control: after a `/login` on that machine, pressing it
// lifts the refusal at once rather than waiting for the room to see a clean screen. See
// internal/daemon/loginneeded.go.
function loginBadge(r) {
  if (!r || !r.attached || !r.login_needed) return "";
  return `<button type="button" class="chip no loginlift" data-room="${esc(r.name)}"
    data-tip="${esc(r.login_needed + ". press it once you have, to let launches through again")}">login needed</button>`;
}

// The chip is wired by delegation like the cog, in the CAPTURE phase so the dashboard tile it sits on, which is itself
// a button that picks the room, never hears the press.
document.addEventListener("click", async e => {
  const b = e.target.closest && e.target.closest(".loginlift");
  if (!b) return;
  e.preventDefault();
  e.stopPropagation();
  const room = b.getAttribute("data-room") || "";
  if (!await confirmUser("lift the login refusal?",
    `Launches onto <b>${esc(room)}</b> are refused until claude is logged in there. Lift it if you have run <code>/login</code>.`,
    "lift it")) return;
  try {
    await api("/v1/login-needed", { method: "DELETE", headers: { "X-Atrium-Room": room } });
  } catch (err) {
    toast("could not lift it", err.message);
  }
}, true);

// The transport switch, wired by delegation in the capture phase for the same reason as the login chip. The room
// answers a refusal in a sentence, and that sentence is what is shown.
document.addEventListener("click", async e => {
  const b = e.target.closest && e.target.closest(".pthtoggle");
  if (!b) return;
  e.preventDefault();
  e.stopPropagation();
  const room = b.getAttribute("data-room") || "";
  const kind = b.getAttribute("data-kind") || "";
  const on = b.getAttribute("data-on") === "1";
  if (!on && !await confirmUser(`turn ${kind} off?`,
    `<b>${esc(room)}</b> stops dialling ${esc(kind)} and closes its context. Runners are not touched. The room refuses if ` +
    `this is its last working path to the hub.`, `turn ${kind} off`, "transport-off")) return;
  try {
    await api("/v1/link/transports", {
      method: "POST", headers: { "X-Atrium-Room": room, "Content-Type": "application/json" },
      body: JSON.stringify({ transport: kind, on }),
    });
    toast(`${kind} ${on ? "on" : "off"} for ${room}`, "");
  } catch (err) {
    toast(`could not turn ${kind} ${on ? "on" : "off"}`, err.message);
  }
}, true);

// sshFact is the room's facts row, in words, for every state the hub can know it in.
function sshFact(r) {
  if (!r.attached) return null;
  const a = r.remote_access;
  if (!a) return `unknown <span class="by">this room is older than remote access</span>`;
  if (a.forced) return `off <span class="by">forced by ATRIUM_REMOTE_ACCESS in the room's environment</span>`;
  if (!a.on) {
    return `off. turned on at the room's machine with <code>atrium room remote-access on</code>`;
  }
  const n = a.open || 0;
  return esc(`on, port ${a.port || 22}, from ${sshList(a)}. ${n} stream${n === 1 ? "" : "s"} open`);
}

// sshConfigBlock is the Host block that reaches a room from the machine VIEWING the board, which is the machine that
// will paste it. Windows OpenSSH runs ProxyCommand without a shell, so the command is quoted there. It assumes atrium
// is on that machine's PATH, and `atrium ssh-proxy --print-config <room>` prints the absolute-path form when it is not.
function sshConfigBlock(room, platform) {
  const win = /^win/i.test(platform || "");
  return `Host ${room}\n  ProxyCommand ${win ? '"atrium.exe"' : "atrium"} ssh-proxy %n\n` +
    `  HostKeyAlias ${room}.atrium\n  ServerAliveInterval 30\n  ServerAliveCountMax 3\n  CheckHostIP no\n`;
}

// copySshConfig puts that block on the clipboard, and the button says so for a moment.
function copySshConfig(btn) {
  const room = btn && btn.dataset ? btn.dataset.room : "";
  return copyAliasHandle(btn, "", sshConfigBlock(room, navigator.platform));
}

// roomState is the one chip that says how the room is doing.
function roomState(r) {
  // ATTACHED IN NAME ONLY. The control connection beats while no data connection
  // arrives, so nothing on this board can reach the room. Not "attached".
  if (r.attached && r.starved) {
    return `<span class="chip warn" data-tip="its control connection is up but no data connection is reaching the hub, so the board cannot reach it. see the room's log">attached, unreachable</span>`;
  }
  if (r.attached) return `<span class="chip live idle">attached ${esc(shortTime(r.since))}</span>`;
  // THE HUB'S OWN ROOM IS OFF, NOT MISSING. Nothing has failed to connect: this
  // is the machine the board is served from, and running agents on it is a
  // switch somebody has not thrown.
  if (r.transport === "local") return `<span class="chip">not running agents</span>`;
  if (!r.first_seen) {
    return r.waiting ? `<span class="chip">waiting to join</span>`
      : `<span class="chip">no join string outstanding</span>`;
  }
  return `<span class="chip no">last heard from ${esc(shortTime(r.last_seen))}</span>`;
}

// roomLine is the sentence under a room, and it is different for each state
// because the useful thing to say about each one is different.
function roomLine(r) {
  // A LIVE ROOM NEEDS NO LINE. It is attached, it works, and repeating that
  // under every row was the noise. Only say something when there is something
  // to do about it.
  if (r.attached) return "";
  if (!r.first_seen) {
    return r.waiting
      ? `Waiting to connect — run the join string on that machine.`
      : `Never connected. <code>atrium rooms token ${esc(r.name)}</code> for a new one.`;
  }
  const cards = r.cards ? `${r.cards} card${r.cards === 1 ? "" : "s"} last seen. ` : "";
  return cards + `Offline until it's back.`;
}

// loadInventory asks what rooms EXIST, which is a different question from what
// is attached and has its own endpoint for exactly that reason.
//
// `/_hub/rooms` is the live list, and the picker, the grouping, the counters
// and the question about where a write lands all mean that one. A laptop
// somebody shut last week belongs on this tab and nowhere else.
//
// A hub with no record of its rooms answers `durable: false` and hands back
// what is attached. Drawn the same way, because a hub that can only see what is
// connected is telling the truth about what it knows.
let hubInventory = [];
async function loadInventory() {
  try {
    const out = await cappedFetch(plainFetch, "/_hub/inventory", undefined, async res => {
      if (!res.ok) throw new Error("no inventory");
      return res.json();
    });
    hubInventory = (out.rooms || []).slice().sort((a, b) =>
      String(a.name).localeCompare(String(b.name)));
  } catch (e) {
    hubInventory = hubRooms.map(r => Object.assign({ attached: true }, r));
  }
  return hubInventory;
}

// The cog is wired by DELEGATION, not by an inline handler, and that is a rule
// rather than a preference.
//
// A room name is durable data somebody typed, and building `onclick="openRoomCog(
// '...')"` out of it means hand-escaping a string for two nested contexts at
// once: an HTML attribute and the JavaScript inside it. Entity escaping does not
// do that job, because character references are decoded BEFORE the handler is
// compiled, so a name carrying a quote either breaks the button or runs as code.
// The board may be served over an overlay, which makes that worth ruling out by
// construction instead of by trusting the name check on the way in.
//
// The name rides in a `data-` attribute, where it is only ever text, and the
// listener reads it back as a string. There is no second context to escape for.
document.addEventListener("click", e => {
  const cog = e.target.closest && e.target.closest(".roomcog");
  if (!cog) return;
  e.preventDefault();
  openRoomCog(cog.getAttribute("data-room") || "");
});

// openRoomCog is the settings for one room.
//
// THE COG IS PER ROOM BECAUSE THE SETTINGS ARE. A room is the unit, not a
// machine: one machine can hold more than one room, and a hub can be a room
// itself. Everything that is a fact about one room belongs behind here.
//
// What it holds today is what the hub knows. The editor command, where pasted
// files land, the picker roots, the worktree command, the shell and the
// scrollback are still in `settings -> this machine`, and moving them here is
// the next piece of work.
// roomCfgFor is the room whose settings are open, empty for none.
//
// IT IS ALSO HOW THE FIELDS KNOW WHERE TO WRITE. The savers were written
// against one machine and call `/v1/settings` with no idea a hub exists. They
// land in the right place because this sets `writeRoom`, which the fetch
// wrapper puts on every write. Clearing it on close is not tidiness: a stale
// one would send the next save somewhere nobody was looking.
//
// The empty string is a real value here and means "no hub", where every request
// already goes to the only atrium there is.
let roomCfgFor = "";
let roomCfgOpen = false;

async function openRoomCog(name) {
  const dlg = document.getElementById("roomcfg");
  if (!dlg) return;
  const r = hubInventory.find(x => String(x.name) === String(name));
  if (name && !r) { tellUser("rooms", "that room is not on this hub any more"); return; }

  roomCfgFor = name || "";
  roomCfgOpen = true;
  writeRoom = roomCfgFor;

  document.getElementById("rc-heading").textContent = name ? "room " + name : "this machine";
  paintRoomFacts(r);

  // AN OFFLINE ROOM ANSWERS NOTHING. The only authoritative answer about a room
  // comes from that room, so there is no version of this pane that reads from
  // the cache: the cache holds what the board drew, not what a machine is set
  // up to do. The fields are hidden rather than shown empty, because an empty
  // box that saves nowhere is worse than no box.
  const live = !name || (r && r.attached);
  showRoomFields(live, r && r.transport === "local" ? "own" : "offline");
  if (live) await loadRoomCfg();

  // The fields in here save themselves on change, and the wiring is done once
  // per element. Called here rather than at startup because this dialog can be
  // opened before the settings one ever is.
  if (typeof wireSelfSaving === "function") wireSelfSaving();
  if (!dlg.open) dlg.showModal();
}

// paintRoomFacts is what the hub knows without asking the room.
function paintRoomFacts(r) {
  const table = document.getElementById("rc-facts");
  const state = document.getElementById("rc-state");
  const field = document.getElementById("rc-facts-field");
  if (!table || !field) return;
  if (!r) {
    // A board with no hub. There is one atrium and it is this one, so there is
    // nothing to say about which machine this is.
    field.hidden = true;
    return;
  }
  field.hidden = false;
  const when = t => t ? new Date(t).toLocaleString() : "never";
  const facts = [
    ["name", esc(r.name) + ` <span class="by">what the board calls it</span>`],
    ["calls itself", esc(r.self_name || "hasn't connected yet")],
    ["connects over", esc((r.attached && r.via) || r.transport || "") +
      (r.attached && r.fallback ? ` <span class="by">(fallback)</span>` : "")],
    ["version", esc(r.version || "unknown")],
    ["first seen", esc(when(r.first_seen))],
    ["last seen", esc(when(r.last_seen))],
  ];
  // REMOTE ACCESS, said and never set from here. The button copies the ssh config block for the machine this board is
  // open on.
  const ssh = sshFact(r);
  if (ssh) {
    facts.splice(3, 0, ["remote access", ssh + ` <button type="button" class="copybit ssh-copy" data-room="${esc(r.name)}"
      data-tip="copy the ssh config block for this machine" aria-label="copy the ssh config block"
      onclick="copySshConfig(this)">${copyIcon()}</button>`]);
  }
  setHTML(table, facts
    .map(f => `<tr><td class="by">${f[0]}</td><td>${f[1]}</td></tr>`).join(""));

  const marked = r.state === "marked-for-deletion";
  state.innerHTML = (marked
    ? `<b>Marked for deletion.</b> No new work starts here; what's running finishes.
       Take the mark off to use it again. `
    : ``) +
    `Add, re-key or remove a room from a terminal on the hub: <code>atrium rooms</code>.
     The board can't do it, since anyone who can open this page could reach it.`;

  const mark = document.getElementById("rc-mark");
  if (mark) {
    // NOT FOR THE HUB'S OWN ROOM. Marking is "start no new cards here, I am
    // going to remove this", and removing the machine the board is served from
    // is not a thing this button could do. The switch above is what turns that
    // room off, and it is the honest control for it.
    mark.hidden = r.transport === "local";
    document.getElementById("rc-mark-help").hidden = mark.hidden;
    mark.textContent = marked ? "take the mark off" : "mark for deletion";
    mark.className = marked ? "go" : "no";
  }
  const eo = document.getElementById("rc-eo");
  if (eo) {
    eo.hidden = !(flagOn("roomoff") && r.transport !== "local");
    const expected = !!r.expected_offline;
    const note = document.getElementById("rc-eo-note");
    note.hidden = expected;
    note.value = "";
    const btn = document.getElementById("rc-eo-btn");
    // The same moon and hover tip as the rooms popover's away button. Open moon marks away, filled moon brings it back.
    const tip = expected ? `${r.name} is away. click to bring it back` : `mark ${r.name} away: left out of the count until it reconnects`;
    btn.innerHTML = awayIcon(expected);
    btn.className = (expected ? "go" : "no") + " ico";
    btn.dataset.tip = tip;
    btn.setAttribute("aria-label", tip);
    btn.setAttribute("aria-pressed", expected ? "true" : "false");
    if (expected && r.expected_offline_note) state.innerHTML += ` <b>Away:</b> ${esc(r.expected_offline_note)}`;
  }
}

// showRoomFields hides the settings themselves for a room that cannot answer.
//
// `why` is which kind of not-answering this is, because the two read completely
// differently to whoever opened the pane. A room that is offline is a machine
// somebody has to go and look at. The hub's own room being off is a switch two
// inches above, and calling that "not answering" would be alarming about a
// thing the reader just chose.
function showRoomFields(on, why) {
  const body = document.querySelector("#roomcfg .dlg-body");
  if (!body) return;
  const keep = ["rc-facts-field", "rc-own-field", "rc-offline-field"];
  Array.from(body.children).forEach(el => {
    if (keep.indexOf(el.id) >= 0) return;
    el.hidden = !on;
  });
  const off = document.getElementById("rc-offline-field");
  if (!off) return;
  off.hidden = on;
  if (on) return;
  off.innerHTML = why === "own"
    ? `<span class="hintline">Nothing runs here yet. Turn agents on above and this
       machine's settings show up.</span>`
    : `<span class="hintline"><b>Offline.</b> Its settings live on that machine, so there's
       nothing to change from here until it's back. Above is what it last told us.</span>`;
}

// loadRoomCfg fills the fields from the room they belong to.
//
// An explicit header rather than the wrapper's, because the wrapper only scopes
// READS when the whole board is scoped. This pane is the case where one room is
// being asked about while the board is looking at all of them.
async function loadRoomCfg() {
  let s;
  try {
    const h = roomCfgFor ? { "X-Atrium-Room": roomCfgFor } : {};
    s = await plainFetch("/v1/settings", { headers: h }).then(x => x.json());
  } catch (e) {
    toast("could not read that room's settings", e.message);
    return;
  }
  fillMachineFields(s);
  if (typeof fillCardRoot === "function") fillCardRoot(s);
  if (typeof loadDiskPanel === "function") loadDiskPanel();
}

// closeRoomCfg puts the write scope back.
function closeRoomCfg() {
  const dlg = document.getElementById("roomcfg");
  if (dlg && dlg.open) dlg.close();
  else forgetRoomCfg();
}

// forgetRoomCfg is the part that must happen however this dialog went away.
//
// ESCAPE CLOSES A MODAL DIALOG AND CALLS NOTHING. Hanging the scope reset off
// the close button alone meant one press of escape left `writeRoom` pointing at
// the room whose pane had been open, and the next setting saved from anywhere
// on the board would go there instead. Silent, and only visible later as one
// machine having the other's editor command. Found by review.
function forgetRoomCfg() {
  roomCfgOpen = false;
  roomCfgFor = "";
  writeRoom = "";
  // And the settings dialog's own remembered answer, which was a choice made
  // when per-machine settings lived there. Leaving it set would have the same
  // effect one dialog over.
  if (typeof settingsRoom !== "undefined") settingsRoom = "";
  renderRooms();
}

// Every way out of the dialog, including the ones nothing on this page calls:
// escape, the backdrop, and a form inside it.
//
// Wired now when the markup is already here, and on load when it is not, since
// which of those is true depends on where in the page this script is included
// and that is not a thing this file should have an opinion about.
(function wireRoomCfgClose() {
  const dlg = document.getElementById("roomcfg");
  if (dlg) { dlg.addEventListener("close", forgetRoomCfg); return; }
  document.addEventListener("DOMContentLoaded", () => {
    const late = document.getElementById("roomcfg");
    if (late) late.addEventListener("close", forgetRoomCfg);
  });
})();

// markFromCog is the mark button inside the room's own pane.
async function markFromCog() {
  const r = hubInventory.find(x => String(x.name) === String(roomCfgFor));
  if (!r) return;
  await markRoom(r.name, r.state !== "marked-for-deletion");
  await openRoomCog(roomCfgFor);
}

// setRoomAway is the popover's button: mark a room away, or take the mark off.
async function setRoomAway(name, on) {
  try {
    const got = await plainFetch("/_hub/inventory/expect-offline", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name, on, note: "" })
    });
    if (!got.ok) throw new Error(((await got.json().catch(() => ({}))).error) || "the hub refused that");
  } catch (e) { tellText("rooms", e.message); return; }
  hubRead = 0;
  await loadHubRooms();
  renderRooms();
}

// expectOfflineFromCog marks the room in its own pane as offline on purpose, or takes the mark off.
async function expectOfflineFromCog() {
  const r = hubInventory.find(x => String(x.name) === String(roomCfgFor));
  if (!r) return;
  try {
    const got = await plainFetch("/_hub/inventory/expect-offline", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name: r.name, on: !r.expected_offline, note: document.getElementById("rc-eo-note").value })
    });
    if (!got.ok) {
      const why = await got.json().catch(() => ({}));
      throw new Error(why.error || "the hub refused that");
    }
  } catch (e) { tellText("rooms", e.message); return; }
  hubRead = 0;
  await loadHubRooms();
  renderRooms();
  await openRoomCog(roomCfgFor);
}

// markRoom is the one change the board can make to a room.
async function markRoom(name, marked) {
  try {
    const got = await plainFetch("/_hub/inventory/mark", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name: name, marked: !!marked })
    });
    if (!got.ok) {
      const why = await got.json().catch(() => ({}));
      throw new Error(why.error || "the hub refused that");
    }
  } catch (e) { tellText("rooms", e.message); return; }
  hubRead = 0;
  await loadHubRooms();
  renderRooms();
}

// rejectRoom culls a stale or duplicate room record from the hub's picker.
//
// FORGET, NOT BAN, and the confirm says so: the record goes, the machine is
// untouched, and a room still running `atrium2 join` writes itself back down
// and reappears. The hub refuses an attached room by name, so this is offered
// only on a not-attached row, and any refusal it does answer with is shown as
// the sentence the hub sent rather than a generic apology.
//
// Named apart from runners.js `forgetRoom`, which drops a legacy `/v1/rooms`
// federation record on the room daemon. This is the hub's own known-set, at
// `/_hub/inventory/forget`, and the two must not be confused.
async function rejectRoom(name) {
  if (!await confirmUser("forget " + name + "?",
    "Removes it from this hub's room list. Nothing on that machine changes. If it is still " +
    "running atrium, it reappears when it reconnects. Use this to clear a stale or duplicate room.",
    "forget it")) return;
  if (roomsDemoLive) { roomsDemoForget(name); hubRead = 0; await loadHubRooms(); return; }
  try {
    const got = await plainFetch("/_hub/inventory/forget", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name: name })
    });
    if (!got.ok) {
      const why = await got.json().catch(() => ({}));
      throw new Error(why.error || "the hub refused that");
    }
  } catch (e) { tellText("rooms", e.message); return; }
  hubRead = 0;
  await loadHubRooms();
  refreshRoomsMenu();
  renderRooms();
}

// ── which room a change lands in ────────────────────────────────────────────
//
// Reading is merged: the hub asks every room for its runners, its fixtures,
// its sources, its recognisers and its actions, and hands back one list with
// the room on each row. Writing cannot be. "Add this runner" across four
// machines is a question, not a guess, and the hub refuses it outright.
//
// So a change carries the room it is for. Editing an existing row uses that
// row's room, which is never ambiguous. Adding something new, with more than
// one room and none chosen, asks once.

// writeRoom is the room the open editor is for, empty for none.
let writeRoom = "";

// roomGroups draws a list of configuration rows, grouped by the machine they
// are on.
//
// A HEADING AND A PANEL PER ROOM, not a pill on every row. Twelve runners from
// three machines in one box is a list you have to read sideways to use: the
// thing that tells you which machine you are looking at is a small chip near
// the right edge, repeated twelve times, and the boundary between one machine
// and the next is not drawn at all. Grouped, the boundary IS the drawing, the
// name is said once, and the rows go back to being about the runner.
//
// One plain panel when there is nothing to group by: no hub, or a board scoped
// to one room, or rows that carry no room at all.
function roomGroups(rows, row) {
  rows = rows || [];
  const panel = list => `<div class="panel">` + list.map(row).join("") + `</div>`;
  if (!hubIsHub || roomNow() || !rows.some(r => r && r.room)) return panel(rows);

  // The header's order, so every pane on the page lists machines the same way
  // round. Anything from a room that has since detached goes last rather than
  // disappearing: it is still on that machine.
  const known = hubRooms.map(r => r.name);
  const extra = rows.map(r => (r && r.room) || "")
    .filter(n => n && known.indexOf(n) < 0);
  const names = known.concat([...new Set(extra)]);

  return names.map(name => {
    const mine = rows.filter(r => r && (r.room || "") === name);
    if (!mine.length) return "";
    // The room's name heads its group, and its cog opens that room's settings,
    // the same one the rooms tab opens. It is that machine's set-up, reached
    // from the list of what runs on it.
    return `<div class="col-head roomgroup"><span>${esc(name)}</span>
      <span class="grow"></span>
      <button class="ghost roomcog" data-room="${esc(name)}"
        aria-label="settings for ${esc(name)}" data-tip="settings for ${esc(name)}">&#9881;</button></div>` + panel(mine);
  }).join("");
}

// rowOf finds a configuration row by id AND room.
//
// THE ROOM IS PART OF THE KEY once lists are merged. Two machines can both
// have a runner called `claude`, an action called `review` or a fixture called
// `notes`, and looking one up by id alone returns whichever room answered
// first. Editing sparta's runner and saving it to athens is the kind of wrong
// nobody notices until the wrong machine starts behaving oddly.
function rowOf(list, id, room) {
  return (list || []).find(x => x.id === id && (!room || (x.room || "") === room));
}

// chooseWriteRoom settles which room an editor is about to change.
//
// Answers false when the question was asked and dismissed, which the caller
// treats as "do not open the dialog": an editor with no room to save into
// would fail on the save, after the typing.
async function chooseWriteRoom(row, what) {
  writeRoom = "";
  // Not a hub, or already scoped to one room: the request goes where every
  // other request on this page goes and nothing extra is needed.
  if (!hubIsHub || roomNow()) return true;
  if (row && row.room) { writeRoom = row.room; return true; }
  if (hubRooms.length === 1) { writeRoom = hubRooms[0].name; return true; }
  if (!hubRooms.length) {
    tellUser("no room", "No room is attached, so there is nowhere to put this. " +
      "A hub serves the board and holds nothing.");
    return false;
  }
  const pick = await askUser({
    title: "which machine?",
    body: `A ${esc(what)} belongs to one machine. You are looking at all of them, ` +
      `so say which one this is for.`,
    buttons: hubRooms.map(r => ({ label: r.name, value: r.name, style: "go" }))
      .concat([{ label: "cancel", value: null }])
  });
  if (!pick) return false;
  writeRoom = pick;
  return true;
}

// ── scoping every request this page makes ───────────────────────────────────

// Whether a request names a card, so the card and not `writeRoom` routes it.
// `prune` and `pin-order` sit under `/v1/tasks/` and are not cards.
function namesACard(url, init) {
  const m = /\/v1\/tasks\/([^/?#]+)/.exec(url);
  if (m) return m[1] !== "prune" && m[1] !== "pin-order";
  if (!/\/v1\/launch(?:[?#]|$)/.test(url)) return false;
  const body = init && init.body;
  if (typeof body !== "string") return false;
  try { return !!(JSON.parse(body) || {}).task_id; } catch (e) { return false; }
}

const wireFetch = window.fetch.bind(window);
// A room is not a hub: hub-only paths wait for /_hub/rooms and, when it says so, are answered here instead of 404ing on the wire.
const hubProbeWait = () => Promise.race([hubProbedP, new Promise(r => setTimeout(r, 3000))]);
const plainFetch = async (input, init) => {
  const url = (input && input.url) ? input.url : String(input);
  if (url.startsWith("/_hub/") && !url.startsWith("/_hub/rooms")) {
    if (!hubProbed) await hubProbeWait();
    if (hubProbed && !hubIsHub) return new Response('{"error":"not a hub"}', { status: 404 });
  }
  return wireFetch(input, init);
};
window.fetch = function (input, init) {
  // The room being looked at, or, for a CHANGE made while looking at all of
  // them, the room the open editor is for. See `chooseWriteRoom`.
  //
  // Writes only, and even then not every write. `writeRoom` outlives the
  // editor that set it (nothing clears it on every exit, see forgetRoomCfg for
  // the one path that does), so it is a board-global that a LATER write picks
  // up by accident. A card action carries its own card in the path and must
  // route by that, never by whatever editor was last open: otherwise a paste
  // or a terminate on a local card inherits an offline room and the hub refuses
  // it. So `writeRoom` reaches only the writes with no card of their own to
  // route by (a launch, a per-machine editor save). A card-scoped write uses
  // the explicit board scope or nothing, and the hub reads the card id.
  //
  // A WRITE NAMES A CARD if its url is `/v1/tasks/<id>` or deeper, or it is a
  // launch onto a card. `PATCH /v1/tasks/<id>` counts: a drag into a group
  // carried `writeRoom` to the wrong room and came back "no rows" (backlog-2
  // item 63). See docs/fabric/card-room-routing.md.
  const how = String((init && init.method) || (input && input.method) || "GET").toUpperCase();
  const url = (input && input.url) ? input.url : String(input);
  const cardScoped = namesACard(url, init);
  const write = how !== "GET" && how !== "HEAD";
  // The demo's rooms do not exist, so nothing is routed to one.
  const room = ROOMS_DEMO ? "" : roomNow() || (write && !cardScoped ? writeRoom : "");
  if (!room) return plainFetch(input, init);
  // A Request object carries its own headers, so it is rebuilt rather than
  // having an init merged onto it, which fetch ignores for most fields.
  if (typeof Request !== "undefined" && input instanceof Request) {
    // AN EXPLICIT ROOM WINS. The launch dialog names the room a card is to
    // start in, which may not be the one being looked at.
    if (input.headers.get("X-Atrium-Room")) return plainFetch(input, init);
    const next = new Request(input, init);
    next.headers.set("X-Atrium-Room", room);
    return plainFetch(next);
  }
  const opts = Object.assign({}, init);
  const headers = new Headers(opts.headers || {});
  if (!headers.get("X-Atrium-Room")) headers.set("X-Atrium-Room", room);
  opts.headers = headers;
  return plainFetch(input, opts);
};

const PlainSocket = window.WebSocket;
window.WebSocket = function (url, protocols) {
  const room = ROOMS_DEMO ? "" : roomNow();
  let u = String(url);
  if (room && u.indexOf("atrium_room=") < 0) {
    u += (u.indexOf("?") < 0 ? "?" : "&") + "atrium_room=" + encodeURIComponent(room);
  }
  return protocols === undefined ? new PlainSocket(u) : new PlainSocket(u, protocols);
};
window.WebSocket.prototype = PlainSocket.prototype;
["CONNECTING", "OPEN", "CLOSING", "CLOSED"].forEach((k, i) => {
  window.WebSocket[k] = i;
});

// eventsURL is which stream this board wants.
//
// A PATH RATHER THAN THE HEADER ABOVE, because `EventSource` sets no headers.
// That is the whole reason the hub has three spellings of this endpoint.
function eventsURL() {
  // `?tab=` names this page to the hub, which counts a tab visible while its stream is open. See js/hubnotify.js.
  const tab = "?tab=" + encodeURIComponent(hubTabId);
  if (!hubIsHub || roomsDemoLive) return "/v1/events" + tab;
  const room = roomNow();
  return (room ? "/v1/events/room/" + encodeURIComponent(room) : "/v1/events/hub") + tab;
}

// ── the cover, while a room is being changed ────────────────────────────────

// nameTheSwitch fills in which room is being moved to.
//
// The cover is already up by the time this runs: the head script put it there
// before the first paint, and this only writes the name into it. Naming it
// from here rather than from the head keeps the part that has to happen before
// anything is drawn down to one line.
function nameTheSwitch() {
  let to = "";
  try { to = sessionStorage.getItem("atrium.switching") || ""; } catch (e) {}
  if (!to) return;
  const what = document.querySelector("#switching .s-what");
  if (what) what.innerHTML = `opening <b>${esc(to)}</b>`;
  // A COVER THAT NEVER LIFTS IS WORSE THAN THE FLASH IT HID. Boot has paths
  // that never reach the line which takes it away: a guest page, a terminal
  // only window, anything that throws on the way. Eight seconds is far longer
  // than a board takes to come up and far shorter than somebody will sit
  // looking at a spinner before reaching for F5.
  setTimeout(doneSwitching, 8000);
}

// doneSwitching takes the cover away, once the board is on the right view.
//
// The flag is cleared FIRST. A reload during the switch would otherwise come
// up covered again, and a cover with nothing behind it to wait for is a board
// that looks hung.
function doneSwitching() {
  let was = "";
  try {
    was = sessionStorage.getItem("atrium.switching") || "";
    sessionStorage.removeItem("atrium.switching");
  } catch (e) {}
  document.documentElement.classList.remove("switching");
  if (was) landOnATerminal();
}

// landOnATerminal picks up this room's session, after a switch.
//
// THE REMEMBERED CARD WAS ON THE MACHINE YOU JUST LEFT, so `pickRoom` forgets
// it: waiting for a session that is not here was the bug before this. But
// forgetting it alone means arriving at the terminals view with a list of one
// and an empty pane beside it, which is the board making you click the only
// thing there.
//
// So the equivalent card on THIS machine is opened instead. Most recently
// active, because that is the one "where was I" means on a machine you have
// not been looking at.
//
// Only when there is nothing else going on: still on the terminals view, still
// nothing attached, and something to attach to. Any of those failing means
// somebody has already decided, and a board that overrides that is a board
// arguing with you.
async function landOnATerminal() {
  if (typeof isViewing === "function" && !isViewing("terms")) return;
  if (typeof termTask !== "undefined" && termTask) return;
  let tasks = [];
  try { tasks = await boardCards(); } catch (e) { return; }
  const live = tasks
    .filter(t => t.supervised && !t.archived_at)
    .sort((a, b) => String(b.last_activity_at || "").localeCompare(String(a.last_activity_at || "")));
  if (!live.length) return;
  if (typeof termTask !== "undefined" && termTask) return;
  attachTask(live[0].id);
}

// ── finding out whether this is a hub at all ────────────────────────────────

// roomSetDelta is the rooms that came or went between two attached-set keys, as
// a Set of names. Both keys are the newline-joined name lists loadHubRooms
// compares by; the older one is null on the first read, treated as empty. Used
// to tell whether the SELECTED room is the one whose attachment just changed.
function roomSetDelta(prevKey, nextKey) {
  const prev = prevKey ? prevKey.split("\n") : [];
  const next = nextKey ? nextKey.split("\n") : [];
  const a = new Set(prev);
  const b = new Set(next);
  const out = new Set();
  prev.forEach(n => { if (!b.has(n)) out.add(n); });
  next.forEach(n => { if (!a.has(n)) out.add(n); });
  return out;
}

// loadHubRooms asks what is attached. Answers false when this is a plain daemon,
// which is how everything above turns itself off.
let hubRead = 0;
async function loadHubRooms() {
  // Throttled, because the rooms pane, the header chip and the poll all ask
  // within the same frame after a refresh and would otherwise put three
  // identical requests on the wire and disagree about the answer.
  if (Date.now() - hubRead < 2000) return hubIsHub;
  hubRead = Date.now();
  // The preview's pretend hub answers from memory and asks nothing.
  if (roomsDemoLive) { hubProbed = true; hubProbedDone(); return roomsDemoHub(); }
  let got;
  try {
    // Through the shared cap, not a raw plainFetch: a flapping room asks this on
    // every flip, and a popped-out window has no other refresh to bound it.
    got = await cappedFetch(plainFetch, "/_hub/rooms", undefined, async res => {
      if (!res.ok) throw new Error("not a hub");
      return res.json();
    });
  } catch (e) {
    hubIsHub = false;
    hubProbed = true;
    hubProbedDone();
    paintRooms();
    return false;
  }
  hubProbed = true;
  hubProbedDone();
  return applyHubRooms(got.rooms || [], null);
}

// Paints the room set. `inv` is the durable inventory when the `rooms` event carried it, and null when it has to be
// fetched. Everything `loadHubRooms` did after its read lives here so the event paints the same way a fetch does.
async function applyHubRooms(rooms, inv) {
  hubIsHub = true;
  hubRooms = rooms.slice().sort((a, b) =>
    String(a.name).localeCompare(String(b.name)));
  // A room attaching or detaching flips every card's id between `room~id` and
  // bare when the count crosses 1<->2, which the alerter would otherwise read as
  // the whole board arriving at once. Re-seed its baseline on that tick so it
  // announces nothing. Done here, the moment the set is read, rather than after
  // `loadInventory`, so the reseed lands before the refresh that follows.
  const roomKey = hubRooms.map(r => r.name).join("\n");
  if (attachedRoomKey !== null && roomKey !== attachedRoomKey &&
      typeof alerting !== "undefined" && alerting.reseed) {
    alerting.reseed();
  }
  // A ROOM ATTACHING RE-RESOLVES THE SKIN ONLY TO HEAL A LOAD THAT COULD NOT
  // READ SETTINGS YET, or when the room that changed IS the scope the operator
  // is looking at. A hub still bringing its rooms up answers `/v1/settings` with
  // a 409, so the load-time read (see bootSkin) fails and the board sits on the
  // default; the first room to attach makes the read succeed and the skin heals
  // here, since the stream was already open and the reconnect path did not fire.
  //
  // ONCE THE SKIN HAS SETTLED, a room merely attaching or leaving must NOT
  // re-resolve it. The applied skin belongs to the operator's SELECTED scope
  // (ALL wears the hub's, each room its own), so a room the operator is not
  // looking at coming or going must leave the theme alone. Re-resolving on every
  // flip is the bug this fixes: a room connecting swapped the theme to its own
  // skin and its leaving reverted it, under an operator who never changed scope.
  // The one exception is a change to the SELECTED room itself, which the picker's
  // scope pins and which should re-read that room's own skin. See applyResolvedSkin.
  if (roomKey !== attachedRoomKey && typeof bootSkin === "function") {
    const settled = typeof skinHasSettled === "function" && skinHasSettled();
    const sel = typeof roomNow === "function" ? roomNow() : "";
    const changed = roomSetDelta(attachedRoomKey, roomKey);
    if (!settled || (sel && changed.has(sel))) bootSkin();
  }
  // The global auto button heals on the same tick, for the same reason: its
  // read failed while no room was there to answer it. See `loadGlobalAuto`.
  if (roomKey !== attachedRoomKey && typeof globalAutoNeedsRead === "function" &&
      globalAutoNeedsRead()) {
    loadGlobalAuto();
  }
  attachedRoomKey = roomKey;
  // THE DURABLE LIST COMES WITH IT, because the header's counter needs both
  // halves: how many rooms are answering, and how many exist to answer. Asked
  // here rather than only when the rooms tab is open, or the counter would
  // report nothing missing until somebody went looking for it, which is the
  // opposite of what a counter is for.
  if (inv) hubInventory = inv.slice().sort((a, b) => String(a.name).localeCompare(String(b.name)));
  else await loadInventory();
  paintRooms();
  // The audit tab is hub-only too, and this is where "is this a hub" is decided.
  if (typeof paintAuditTab === "function") paintAuditTab();
  if (typeof paintHubReposTab === "function") paintHubReposTab();
  // The pulls rows offer `move` only while more than one room is attached.
  if (typeof pullsPaint === "function") pullsPaint();
  if (typeof paintBacklogTab === "function") paintBacklogTab();
  if (typeof paintItemsTab === "function") paintItemsTab();
  if (typeof paintCapsTab === "function") paintCapsTab();
  // The chip repainted above; the OPEN dropdown has to as well, or a room that
  // just attached keeps reading "disconnected" in a menu the user left open.
  refreshRoomsMenu();
  return true;
}

// The `rooms` event (f-008) carries `attached`, `inventory` and `durable`, built by the same functions as the two
// endpoints. Paints from it with no request. Without `attached` (an older hub) or without `inventory` (a store that
// could not be read) it fetches as it always did.
function paintHubRoomsEvent(d) {
  if (!d || !Array.isArray(d.attached)) return loadHubRooms();
  return applyHubRooms(d.attached, Array.isArray(d.inventory) ? d.inventory : null);
}

// startRooms wires the chip up. Called once, before the event stream opens,
// because `eventsURL` cannot answer until the probe has.
async function startRooms() {
  nameTheSwitch();
  // THE PREVIEW RUNS ON A BOARD ONLY. A lent session's guest page and a
  // popped-out terminal never get `room-stats`, so they never get the fixture
  // that stands in for it either. Asked here because boot has already started
  // the guest question by the time this runs.
  if (ROOMS_DEMO && !(typeof termOnly === "function" && termOnly()) && !(await guestKnown)) {
    roomsDemoLive = true;
    roomsDemoStart();
  }
  if (!await loadHubRooms()) return;
  loadRelease();
  // Every minute and not every half hour: the answer carries the hub's own build, which changes when the hub restarts.
  setInterval(loadRelease, 60000);
  // NO POLL OF ITS OWN. The merged stream says `rooms` the moment membership
  // changes. A board scoped to one room is not on that stream, so its counter is
  // read again by the safety resync (see `startResync`), once a minute.
  document.addEventListener("click", e => {
    const menu = document.getElementById("rooms-menu");
    if (!menu || menu.hidden) return;
    if (e.target.closest("#rooms") || e.target.closest("#rooms-menu")) return;
    menu.hidden = true;
  });
}
