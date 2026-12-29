// ── runners ─────────────────────────────────────────────
let allHarnesses = [];
// Model names this board has been asked for before, newest first. A history and not a catalog: the box accepts
// anything.
let modelsSeen = [];
// The operator's own model picker, read from Claude Code's settings by the
// daemon. Empty on a machine that has not configured one, which is most.
let modelPicker = [];
let launchTarget = null;

// Which pane of the runners page was last open, remembered the same way the
// settings dialog remembers its own. Per browser: it is about this screen.
const RUNNERS_PANE = "atrium.runnersPane";

// Goes to the runners page and to the pane the caller asked for. The dialog is closed first, because a modal over the
// page cannot be worked around. The pane is asked for after `renderRunners`, because there are no panes before the
// first visit.
function paneLink(pane, label) {
  return `<a href="#" onclick="document.getElementById('ask').close();` +
    `goRunners('${pane}');return false">${label}</a>`;
}

function goRunners(pane) {
  switchView("runners");
  const host = document.getElementById("runners");
  if (pane && host && host.dataset.split) {
    showPane(host, pane, RUNNERS_PANE);
  }
}

function splitRunners() {
  // No `scroller`: the page scrolls in `#runners` itself (chrome.css), which is what `showPane` resets by default.
  splitIntoPanes(document.getElementById("runners"), "r-section", RUNNERS_PANE);
}

// The room list, read once per tick, because this pane, the permission queue and the alert loop all want it. A failure
// is an empty list and not the last good one, so a room that has gone stops being drawn.
let roomsRead = { at: 0, rooms: [], answered: false };
async function loadRooms() {
  if (Date.now() - roomsRead.at < 2000) return roomsRead.rooms;
  let rooms = [], answered = true;
  try {
    rooms = (await api("/v1/rooms")).rooms || [];
  } catch (e) {
    answered = false;
  }
  roomsRead = { at: Date.now(), rooms, answered };
  return rooms;
}

// Every request waiting for a human on another machine, in the shape the local
// queue arrives in, so one panel and one alert path can draw both.
async function remoteRequests() {
  const out = [];
  for (const r of await loadRooms()) {
    for (const q of r.requests || []) out.push(remoteView(r, q));
  }
  return out;
}

// One remote request, made to look local. The id is namespaced by the room, because each machine numbers its own
// requests. The bare id travels alongside, because the decision is addressed to that room. The task id is namespaced so
// it cannot match a local card.
function remoteView(room, q) {
  return Object.assign({}, q, {
    id: room.name + "/" + q.id,
    perm_id: q.id,
    task_id: q.task_id ? room.name + "/" + q.task_id : "",
    room: room.name,
    room_board: room.board || "",
    room_stale: !!room.stale
  });
}

// A remote card's terminal, as a link to the board that owns it. The fragment replaces any already on the address,
// because a URL has one. Not offered for a card with nothing behind it to attach to.
const TERM_LINK_STATES = ["needs-input", "needs-permission", "running"];
function termLinkTo(board, card) {
  if (!board || !card || !card.id || !card.runner) return "";
  if (!TERM_LINK_STATES.includes(card.status)) return "";
  return String(board).split("#")[0] + "#term=" + encodeURIComponent(card.id);
}

// One list for both ways of being a room: attached, which dials the hub and stays connected, and checking in, which
// POSTs a summary on a timer.
let renderRoomsSeq = 0;
async function renderRooms() {
  const el = document.getElementById("room-list");
  if (!el) return;
  const mine = ++renderRoomsSeq;
  const attached = typeof hubAttachedRows === "function" ? await hubAttachedRows() : "";
  const rooms = await loadRooms();
  if (mine !== renderRoomsSeq) return;
  if (!roomsRead.answered) {
    // A daemon too old to have the endpoint. Not an error worth drawing:
    // nothing has ever been in this list on that machine.
    setHTML(el, attached);
    return;
  }
  if (!rooms.length) {
    setHTML(el, attached + (attached ? "" : `<div class="panel"><div class="empty">
      No machines are here. <a href="#" onclick="openRoomJoin();return false;">Add
      a room</a> to see what to run on one.
    </div></div>`));
    return;
  }
  setHTML(el, attached + rooms.map(r => {
    // A stale room is shown and not hidden, or a machine that died looks like one that was never there.
    const when = r.stale
      ? `<span class="chip warn">not heard from for ${esc(shortTime(r.last_seen))}</span>`
      : `<span class="chip live idle">checked in ${esc(shortTime(r.last_seen))}</span>`;
    // When a stale room drops off the list. The seconds come from the daemon, so the page holds no copy of the
    // constant.
    const gone = r.stale
      ? `<div class="hintline">Either that machine stopped or it cannot reach this one. What is
           listed below is what it last said. It drops off this list in
           ${esc(ago(r.forget_in_seconds))} unless it checks in again, and nothing here is kept
           when it does.</div>`
      : "";
    const cards = (r.cards || []).length
      ? `<div class="roomcards">` + r.cards.map(c => {
          // A pty cannot leave the machine that made it, so the card's title links to that machine's own board with
          // this terminal open. Only for a card with a runner on it.
          const to = termLinkTo(r.board, c);
          const name = esc(c.title || c.id);
          return `<div class="roomcard">
             <span class="grow">${to
               ? `<a href="${esc(to)}" target="_blank" rel="noreferrer"
                    data-tip="open this terminal on ${esc(r.name)}'s own board">${name}</a>`
               : name}</span>
             ${c.doing ? `<span class="by">${esc(c.doing)}</span>` : ""}
             <span class="chip ${c.status === "needs-input" || c.status === "needs-permission"
               ? "warn" : ""}">${esc(c.status)}</span>
           </div>`;
        }).join("") + `</div>`
      : `<div class="empty">nothing running there right now</div>`;
    // Requests are only counted here. They are answered in the perms tab.
    const asking = (r.requests || []).length;
    return `<div class="panel roomrow">
      <div class="col-head" style="margin:0 0 8px">
        <span>${esc(r.name)}</span>
        ${when}
        ${r.waiting ? `<span class="chip warn">${r.waiting} waiting</span>` : ""}
        <span class="grow"></span>
        <span class="by">${esc(r.host || "")}${r.version ? " &middot; " + esc(r.version) : ""}</span>
        <!-- The name comes back through the DOM, not through the handler. A
             room names ITSELF on check-in, so this string arrives from another
             machine, and one containing an escaped quote closes an inline
             handler no matter how the quote was escaped on the way in. -->
        <button class="no" data-room="${esc(r.name)}"
          onclick="forgetRoom(this.dataset.room)">forget</button>
      </div>
      ${gone}
      ${cards}
      ${asking ? `<div class="hintline"><b>${asking}</b> ${asking === 1
          ? "agent there is frozen waiting to be allowed something"
          : "agents there are frozen waiting to be allowed something"}.
        <a href="#" onclick="switchView('perms');return false">answer ${asking === 1
          ? "it" : "them"} here</a>, in the perms tab, without leaving this board.</div>` : ""}
      ${r.board
        // The link is the point of the row. Terminals do not federate, so
        // everything this board cannot do for a remote card is done there.
        ? `<div class="hintline">Its terminals stay on that machine.
             <a href="${esc(r.board)}" target="_blank" rel="noreferrer">open ${esc(r.name)}'s
             own board</a> to attach to one.</div>`
        : `<div class="hintline">That room did not say where its own board is, so there is
             no way to attach to anything on it from here.</div>`}
      ${roomWork(r)}
    </div>`;
  }).join(""));
}

// Whether this room will take work, and the workspace a directory would be checked against.
function roomWork(r) {
  if (!r.launches) {
    return `<div class="hintline">This room reports its cards and does not take work.
      It was started with <code>--no-launch</code>, so anything queued for it stays queued.</div>`;
  }
  if (r.busy) {
    return `<div class="hintline">This room is starting what it was last handed, so it is
      taking nothing else right now. Anything queued for it goes on its next check-in.</div>`;
  }
  const where = r.workspace
    ? `A queued launch may name a directory inside <code>${esc(r.workspace)}</code>, and nowhere else.`
    : `A queued launch may not name a directory, so each one runs where that machine's own
       runner is configured to. Atrium does not make the directory.`;
  return `<div class="hintline">${where}
    <a href="#" onclick="openDispatch('${esc(r.name)}');return false">send work to
    ${esc(r.name)}</a></div>`;
}

// Work this machine has handed to another one. A failed item stays drawn with its reason until it is swept.
async function renderDispatch() {
  const el = document.getElementById("dispatch-list");
  if (!el) return;
  let items;
  try {
    items = (await api("/v1/dispatch")).dispatches || [];
  } catch (e) {
    // An older daemon has no queue. Nothing has ever been in it there.
    setHTML(el, "");
    return;
  }
  if (!items.length) {
    setHTML(el, `<div class="panel"><div class="empty">
      Nothing is queued for another machine. Hand an item to a room and it starts there the
      next time that room checks in.
    </div></div>`);
    return;
  }
  setHTML(el, `<div class="panel">` + items.map(d => {
    const cls = d.state === "failed" ? "warn" : d.state === "running" ? "live idle" : "";
    // The reason it did not start, in that machine's own words, is the row.
    // Nothing else here is worth the space if this is filled in.
    const what = d.error
      ? `<div class="hintline">${esc(d.error)}</div>`
      : d.card_url
        ? `<div class="hintline"><a href="${esc(d.card_url)}" target="_blank"
             rel="noreferrer">open it on ${esc(d.room)}</a></div>`
        : d.prompt
          ? `<div class="hintline">${esc(d.prompt.slice(0, 160))}</div>`
          : "";
    return `<div class="roomcard" style="display:block">
      <div style="display:flex;gap:8px;align-items:center">
        <span class="grow">${esc(d.title || d.harness)} &middot; ${esc(d.room)}</span>
        ${d.cwd ? `<span class="by">${esc(d.cwd)}</span>` : ""}
        <span class="chip ${cls}">${esc(d.state)}</span>
        ${d.state === "queued"
          // Only while it is still here. Once a room has taken it there is
          // nothing to withdraw: the hub never dials a room, so it cannot
          // reach in and stop what it started.
          ? `<button onclick="cancelDispatch('${esc(d.id)}')">withdraw</button>`
          : ""}
      </div>
      ${what}
    </div>`;
  }).join("") + `</div>`);
}

// Queue work for a machine. `room` prefills the name when it came from a row.
function openDispatch(room) {
  document.getElementById("dp-room").value = room || "";
  document.getElementById("dp-runner").value = "claude";
  document.getElementById("dp-dir").value = "";
  document.getElementById("dp-title").value = "";
  document.getElementById("dp-prompt").value = "";
  document.getElementById("dispatch").showModal();
  document.getElementById(room ? "dp-prompt" : "dp-room").focus();
}

async function doDispatch() {
  const body = {
    room: document.getElementById("dp-room").value.trim(),
    harness: document.getElementById("dp-runner").value.trim(),
    cwd: document.getElementById("dp-dir").value.trim(),
    title: document.getElementById("dp-title").value.trim(),
    prompt: document.getElementById("dp-prompt").value,
  };
  try {
    await api("/v1/dispatch", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  } catch (e) {
    tellText("atrium", e.message);
    return;
  }
  document.getElementById("dispatch").close();
  tellText("atrium", `queued for ${body.room}. it starts there the next time that machine
    checks in, which is within twenty seconds if it is up.`);
  renderDispatch();
}

// One at a time: see oneAtATime in js/core.js.
function cancelDispatch(id) { return oneAtATime("dispatch:" + id, () => cancelDispatchNow(id)); }

async function cancelDispatchNow(id) {
  try {
    await api("/v1/dispatch/" + encodeURIComponent(id), { method: "DELETE" });
  } catch (e) {
    // The refusal says to stop it on that machine, which is the useful half.
    tellText("atrium", e.message);
  }
  renderDispatch();
}

// Drops a room from the list now. Not a block list: a machine still running `atrium room` comes straight back, and the
// dialog says so.
async function forgetRoom(name) {
  if (!await confirmUser("forget " + name + "?",
    "It comes off this board now instead of aging out. Nothing on that machine changes and " +
    "nothing is remembered here: if it is still running atrium room it reappears within a " +
    "heartbeat. Use this for a machine that has actually gone.",
    "forget it")) return;
  try {
    await api("/v1/rooms/" + encodeURIComponent(name), { method: "DELETE" });
  } catch (e) { tellText("could not forget it", e.message); return; }
  renderRooms();
}

// What to run on the other machine, with the parts this hub knows filled in. Opening this creates nothing.
let roomJoinInfo = null;

async function openRoomJoin() {
  // The token is minted on the hub's own machine and never from this page, or anybody who can open the board could
  // enrol a machine that runs agents.
  if (typeof hubIsHub !== "undefined" && hubIsHub) {
    tellUser("add a room",
      "<p>The hub names its rooms, so adding one is where the name is chosen. " +
      "On the machine running the hub:</p>" +
      "<pre>atrium rooms add &lt;name&gt;</pre>" +
      "<p>That prints one line. On the machine your agents are on, paste it:</p>" +
      "<pre>atrium room join atr1_...</pre>" +
      "<p>The string is good once, for an hour, and for that name only. It is shown " +
      "once, because the hub keeps a hash of it rather than the string. " +
      "<code>atrium rooms token &lt;name&gt;</code> mints another and retires the " +
      "old one.</p>" +
      "<p>The room dials the hub, so nothing needs opening on either side, and the hub " +
      "can be restarted without touching the sessions running there.</p>");
    return;
  }
  const dlg = document.getElementById("roomjoin");
  try {
    roomJoinInfo = await api("/v1/rooms/join");
  } catch (e) { tellText("could not work out the command", e.message); return; }

  // The ways in, best first. Ziti leads when it is configured, because neither machine has to be reachable from the
  // other.
  const ways = [];
  if (roomJoinInfo.service) {
    ways.push({ v: "ziti", label: "over the ziti service " + roomJoinInfo.service });
  }
  if (roomJoinInfo.share) {
    ways.push({ v: "share", label: "at this board's zrok address" });
  }
  ways.push({ v: "hub", label: "at an address on your own network" });
  const sel = document.getElementById("rj-reach");
  sel.innerHTML = ways.map(w =>
    `<option value="${esc(w.v)}">${esc(w.label)}</option>`).join("");
  // A configured service nobody is answering on is a command that fails, so it
  // is offered but not chosen. See the hint under the picker.
  sel.value = (roomJoinInfo.service && roomJoinInfo.service_running) ? "ziti" : ways[0].v;

  document.getElementById("rj-identity").value = "";
  document.getElementById("rj-name").value = "";
  document.getElementById("rj-board").value = "";
  document.getElementById("rj-beat").textContent =
    "It checks in every " + roomJoinInfo.heartbeat_seconds + "s, is called stale after " +
    ago(roomJoinInfo.stale_seconds) + " of silence, and stops being listed after " +
    ago(roomJoinInfo.forget_seconds) + ".";
  roomCommand();
  document.getElementById("rj-copy").onclick = e =>
    copyText(e.target, document.getElementById("rj-cmd").value);
  dlg.showModal();
}

// Builds the command from whatever is in the dialog, on every keystroke.
function roomCommand() {
  const info = roomJoinInfo || {};
  const way = document.getElementById("rj-reach").value;
  const hub = document.getElementById("rj-hub");
  const identity = document.getElementById("rj-identity-field");
  const hubField = document.getElementById("rj-hub-field");

  identity.style.display = way === "ziti" ? "" : "none";
  hubField.style.display = way === "ziti" ? "none" : "";

  // Refilled when the way in changes, and only then: retyping over somebody's
  // correction on every keystroke would make the field impossible to edit.
  if (hub.dataset.way !== way) {
    hub.dataset.way = way;
    hub.value = way === "share" ? (info.share || "") : (info.address || "");
  }
  document.getElementById("rj-hub-hint").textContent = way === "share"
    ? "The zrok share, which is a public link. Anyone who can open it can post to it, and this " +
      "board has no login unless you put one in front of it."
    : "Only works where that machine can already reach this one. This daemon listens on " +
      (info.local || "this machine") + ", so a loopback address here reports nowhere.";
  document.getElementById("rj-reach-hint").textContent = way !== "ziti"
    ? "The room posts to this URL on a timer. It has to be reachable from over there."
    : (info.service_running
      ? "The board is being answered on that service now. Neither machine has to be reachable " +
        "from the other, because both dial the network."
      : "That service is configured but this board is NOT being answered on it. Start the " +
        "OpenZiti overlay in settings first, or the room retries against nothing.");

  const parts = ["atrium", "room"];
  if (way === "ziti") {
    parts.push("--service", quoteArg(info.service || ""));
    parts.push("--identity", quoteArg(document.getElementById("rj-identity").value.trim() ||
      "/path/to/identity.json"));
  } else {
    parts.push("--hub", quoteArg(hub.value.trim() || "http://this-board:7778"));
  }
  const name = document.getElementById("rj-name").value.trim();
  // Left out when empty rather than sent blank. The room defaults to its own
  // hostname, and an empty --name is refused by the hub.
  if (name) parts.push("--name", quoteArg(name));
  const board = document.getElementById("rj-board").value.trim();
  if (board) parts.push("--board", quoteArg(board));
  document.getElementById("rj-cmd").value = parts.join(" ");
}

// Quotes a value only when it needs it. Double quotes work in both a POSIX shell and PowerShell.
function quoteArg(v) {
  return /[\s"']/.test(v) ? '"' + v.split('"').join('\\"') + '"' : v;
}

// A timestamp as something short enough to sit in a chip.
function shortTime(iso) {
  if (!iso) return "never";
  const t = Date.parse(iso);
  if (isNaN(t)) return iso;
  return ago(Math.max(0, Math.round((Date.now() - t) / 1000)));
}

async function renderRunners() {
  splitRunners();
  // Not awaited. A room list that is slow, or a daemon too old to have the
  // endpoint, must not hold up the rest of this page.
  renderRooms();
  renderDispatch();
  try { allHarnesses = (await api("/v1/harnesses")).harnesses || []; } catch (e) { return; }
  // Before the list is drawn: the claude row carries the count.
  await loadHooks();

  // Whether the command exists. The daemon resolves it the same way launching does.
  document.getElementById("harness-list").innerHTML = roomGroups(allHarnesses, h => `
    <div class="row line">
      ${switchChip("runner", h.id, h.room, h.enabled,
        // Only turning ON is refused: a runner whose command has gone can still
        // be switched off, so it stops being offered.
        !h.found && !h.enabled ? "its command is not on PATH, so it cannot be enabled" : "")}
      <span class="tool">${esc(h.label)}</span>
      <code class="grow ell" data-tip="${esc([h.cmd].concat(h.args || []).join(" "))}">${
        esc([h.cmd].concat(h.args || []).join(" "))}</code>
      ${h.found
        ? `<span class="by found" data-tip="${esc(h.found)}">on PATH</span>`
        : `<span class="by missing" data-tip="${esc(h.cmd)} is not on the daemon's PATH, so starting this would fail">not found</span>`}
      <span class="by">${esc(h.launch_mode)}</span>
      ${h.mid_turn_input
        ? `<span class="by midturn" data-tip="a message sent immediately is typed in mid-turn, as soon as the input line is empty">mid-turn</span>`
        : `<span class="by midturn off" data-tip="every message waits for this runner's turn to end. edit to change">turn end</span>`}
      <span class="hookcell">${hooksChip(h)}</span>
      ${h.setup ? `<span class="setupcell">${setupChip(h)}</span>` : ""}
      <button onclick="editHarness('${esc(h.id)}','${esc(h.room || "")}')">edit</button>
      <button data-tip="a copy of this runner, to change one thing about"
        onclick="copyHarness('${esc(h.id)}','${esc(h.room || "")}')">duplicate</button>
    </div>`);

  renderFixtures();
  renderSources();
  renderProviders();
  renderRecognisers();
  renderActions();
  // Only paints when the dialog is open. Nothing to draw otherwise.
  if (document.getElementById("hooks").open) renderHooks();
  if (document.getElementById("runner-setup").open) renderRunnerSetup();
}

// Everything that has ever run here. Paged, because nothing prunes it unless pruning is on.

let historyShown = 0;
const HISTORY_PAGE = 100;

// `more` appends the next page. `live` is a board event's repaint: it reads again every page already shown and holds
// the reader's row. Anything else is a new list from the top. The newest render wins, and the row count is kept so a
// repaint that supersedes "show more" still draws that page.
let historySeq = 0, historyWant = 0;

// A live repaint while a fresh load is in flight is skipped: it would outrank the fresh load (the newer `seq` wins)
// and draw the old page count over the search that was just typed.
let historyFresh = 0;
async function renderHistory(more, live) {
  const host = document.getElementById("history-list");
  if (!host) return;
  if (live && historyFresh) return;
  const seq = ++historySeq;
  if (more) historyWant = historyShown + HISTORY_PAGE;
  else if (!live) { historyWant = 0; historyFresh = seq; }
  const pages = live ? Math.max(1, Math.ceil(Math.max(historyShown, historyWant) / HISTORY_PAGE)) : 1;
  const from = more ? historyShown : 0;

  const q = document.getElementById("h-q").value.trim();
  const recap = document.getElementById("h-recap").value;
  let rows = [], total = 0;
  try {
    for (let i = 0; i < pages; i++) {
      const res = await api(`/v1/history?limit=${HISTORY_PAGE}&offset=${from + i * HISTORY_PAGE}` +
        `&recap=${encodeURIComponent(recap)}&q=${encodeURIComponent(q)}`);
      const got = res.tasks || [];
      rows = rows.concat(got);
      total = res.total || 0;
      if (got.length < HISTORY_PAGE) break;
    }
  } catch (e) { if (historyFresh === seq) historyFresh = 0; return; }
  if (historyFresh === seq) historyFresh = 0;
  if (seq !== historySeq) return;

  historyShown = from + rows.length;
  document.getElementById("h-count").textContent = total
    ? `${historyShown} of ${total}`
    : "nothing yet";
  document.getElementById("h-more").hidden = historyShown >= total;

  const html = rows.map(historyRow).join("");
  if (more) {
    host.querySelector(".panel").insertAdjacentHTML("beforeend", html);
    return;
  }
  const anchor = live ? scrollAnchor(host, ".row.line") : null;
  setHTML(host, rows.length
    ? `<div class="panel">` + html + `</div>`
    : `<div class="panel"><div class="empty">nothing matches.</div></div>`);
  if (live) restoreScrollAnchor(host, ".row.line", anchor);
  else host.scrollTop = 0;
}

function historyRow(t) {
  // A quiet mark and not a status, because a card can be archived and done, or archived and dead.
  const gone = t.archived_at
    ? `<span class="by" data-tip="off the board since ${esc(t.archived_at)}">archived</span>` : "";
  return `<div class="row line" data-id="${esc(t.id)}" onclick="openTask('${t.id}')" style="cursor:pointer">
    ${runnerMark(t.runner)}
    <span class="tool">${esc(t.display_title)}</span>
    <span class="grow ell" data-tip="${esc(t.recap || t.why || t.worktree || "")}">${
      esc(t.recap || t.why || t.worktree || "")}</span>
    ${originChip(t)}
    ${roomChip(t)}
    ${t.recap
      ? `<span class="chip recap">recap</span>`
      : `<span class="by" data-tip="no account of what this session did">&mdash;</span>`}
    <span class="chip" data-tip="${esc(t.status)}">${esc(statusLabel(t.status))}</span>
    ${gone}
    <span class="by" data-tip="${esc(t.created_at)}">${esc(firstSeen(t.created_at))}</span>
  </div>`;
}

function moreHistory() { renderHistory(true); }

// Typing searches, with a pause, because every keystroke is a query against a
// table that only grows.
let historyTimer = null;
["h-q", "h-recap"].forEach(id => {
  const el = document.getElementById(id);
  if (!el) return;
  el.addEventListener("input", () => {
    clearTimeout(historyTimer);
    historyTimer = setTimeout(() => renderHistory(false), 220);
  });
  el.addEventListener("change", () => renderHistory(false));
});

// ── the actions editor ──────────────────────────────────

async function renderActions() {
  const host = document.getElementById("action-list");
  if (!host) return;
  await loadActions();

  if (!allActions.length) {
    setHTML(host, `<div class="panel"><div class="empty">
      no actions. one is a named prompt you can send to any card without typing it again.
    </div></div>`);
    return;
  }

  setHTML(host, roomGroups(allActions, a => `
    <div class="row line">
      ${switchChip("action", a.id, a.room, a.enabled)}
      <span class="tool">${esc(a.label)}</span>
      <code class="grow ell" data-tip="${esc(a.prompt)}">${esc(a.prompt)}</code>
      ${a.after === "exit" ? `<span class="by" data-tip="asks the runner to quit afterwards"
        >and exit</span>` : ""}
      ${a.tag ? `<span class="chip tag" style="--ghue:${groupHue(a.tag)}">${esc(a.tag)}</span>` : ""}
      ${a.runner ? `<span class="by">${esc(a.runner)}</span>` : ""}
      <button data-edit="${esc(a.id)}" data-room="${esc(a.room || "")}">edit</button>
    </div>`));
  host.querySelectorAll("button[data-edit]").forEach(b => {
    b.onclick = () => editAction(b.dataset.edit, b.dataset.room);
  });
}

async function editAction(id, room) {
  if (!await chooseWriteRoom(rowOf(allActions, id, room), "action")) return;
  const a = rowOf(allActions, id, room) || {
    id: "", label: "", prompt: "", after: "keep", tag: "", runner: "",
    enabled: true, sort: allActions.length * 10
  };
  const dlg = document.getElementById("action");
  dlg.dataset.editing = a.id;
  document.getElementById("a-heading").textContent = a.id ? "action" : "new action";

  document.getElementById("a-label").value = a.label || "";
  document.getElementById("a-prompt").value = a.prompt || "";
  document.getElementById("a-after").value = a.after || "keep";
  document.getElementById("a-tag").value = a.tag || "";
  document.getElementById("a-enabled").checked = !!a.enabled;
  document.getElementById("a-delete").hidden = !a.id;

  // Every runner, not only the enabled ones: an action can outlive a runner
  // being switched off and should still say which one it was for.
  document.getElementById("a-runner").innerHTML =
    `<option value="">any runner</option>` + (allHarnesses || []).map(h =>
      `<option value="${esc(h.id)}"${h.id === a.runner ? " selected" : ""}
        >${esc(h.label)}</option>`).join("");

  dlg.showModal();
}

async function saveAction() {
  const dlg = document.getElementById("action");
  const id = dlg.dataset.editing || "new";
  const body = {
    id: dlg.dataset.editing || "",
    label: document.getElementById("a-label").value.trim(),
    prompt: document.getElementById("a-prompt").value.trim(),
    after: document.getElementById("a-after").value,
    tag: document.getElementById("a-tag").value.trim(),
    runner: document.getElementById("a-runner").value,
    enabled: document.getElementById("a-enabled").checked
  };
  try {
    await api("/v1/actions/" + encodeURIComponent(id), {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body)
    });
  } catch (e) { tellText("could not save it", e.message); return; }
  dlg.close();
  renderActions();
}

async function deleteAction() {
  const id = document.getElementById("action").dataset.editing;
  if (!id) return;
  if (!await confirmUser("delete this action?",
    "It stops being offered on any card. Nothing that has already been sent is affected.",
    "delete it")) return;
  try {
    await api("/v1/actions/" + encodeURIComponent(id), { method: "DELETE" });
  } catch (e) { tellText("could not delete it", e.message); return; }
  document.getElementById("action").close();
  renderActions();
}

// Sources: commands atrium runs on a timer, whose stdout becomes cards in the inbox. One that has failed three times
// running is switched off, and the row keeps the reason.

let allSources = [];

async function renderSources() {
  const host = document.getElementById("source-list");
  if (!host) return;
  try { allSources = (await api("/v1/sources")).sources || []; } catch (e) { return; }

  if (!allSources.length) {
    setHTML(host, `<div class="panel"><div class="empty">
      nothing is looking for work. a source is a command that prints intake items.
      add one with add a source above.
    </div></div>`);
    return;
  }

  setHTML(host, roomGroups(allSources, s => `
    <div class="row line">
      ${switchChip("source", s.id, s.room, s.enabled)}
      <span class="tool">${esc(s.label || s.id)}</span>
      <code class="grow ell" data-tip="${esc([s.cmd].concat(s.args || []).join(" "))}">${
        esc([s.cmd].concat(s.args || []).join(" "))}</code>
      <span class="by" data-tip="how often it runs">${esc(everyLabel(s.interval_secs))}</span>
      ${sourceStateChip(s)}
      <button onclick="editSource('${esc(s.id)}','${esc(s.room || "")}')">edit</button>
    </div>`));
}

// How a source is doing, as one chip. The chip carries the reason, because a failing source and one nobody turned on
// are both "off".
function sourceStateChip(s) {
  if (s.last_error) {
    const off = !s.enabled
      ? "switched off after " + s.failures + " failures in a row. "
      : "failed " + s.failures + " time(s) in a row. ";
    return `<span class="chip warn" data-tip="${esc(off + s.last_error)}">failing</span>`;
  }
  if (!s.last_run_at) {
    return `<span class="by" data-tip="it has not run yet">never run</span>`;
  }
  return `<span class="by" data-tip="${esc(s.last_run_at)}">found ${s.last_count} last time</span>`;
}

// An interval as something readable. Seconds are what the field takes, because
// that is what the row stores, and nobody reads 900 as a quarter of an hour.
function everyLabel(secs) {
  secs = Number(secs) || 0;
  if (secs % 3600 === 0 && secs >= 3600) return "every " + (secs / 3600) + "h";
  if (secs % 60 === 0 && secs >= 60) return "every " + (secs / 60) + "m";
  return "every " + secs + "s";
}

async function editSource(id, room) {
  if (!await chooseWriteRoom(rowOf(allSources, id, room), "source")) return;
  const s = rowOf(allSources, id, room) || {
    id: "", label: "", cmd: "", args: [], cwd: "",
    // Off by default. A source is a command somebody just wrote, and the first
    // thing to do with one is run it by hand and read what it printed.
    interval_secs: 900, enabled: false
  };
  const dlg = document.getElementById("source");
  dlg.dataset.editing = s.id;
  document.getElementById("s-heading").textContent = s.id ? "source" : "new source";

  const idBox = document.getElementById("s-id");
  idBox.value = s.id || "";
  // The id is the key, so changing it would make a second source rather than
  // renaming one. Editable exactly once.
  idBox.disabled = !!s.id;

  document.getElementById("s-label").value = s.label || "";
  document.getElementById("s-cmd").value = s.cmd || "";
  document.getElementById("s-args").value = (s.args || []).join("\n");
  document.getElementById("s-cwd").value = s.cwd || "";
  document.getElementById("s-interval").value = s.interval_secs || 900;
  document.getElementById("s-enabled").checked = !!s.enabled;
  document.getElementById("s-delete").hidden = !s.id;
  document.getElementById("s-run").hidden = !s.id;

  showSourceStatus(s);
  dlg.showModal();
}

function showSourceStatus(s) {
  const field = document.getElementById("s-status-field");
  const box = document.getElementById("s-status");
  if (!s.id || !s.last_run_at) {
    field.hidden = true;
    return;
  }
  field.hidden = false;
  box.textContent = s.last_error
    ? "failed at " + s.last_run_at + " (" + s.failures + " in a row): " + s.last_error
    : "ran at " + s.last_run_at + " and found " + s.last_count + " item(s).";
}

async function saveSource() {
  const id = document.getElementById("s-id").value.trim();
  if (!id) { tellUser("atrium", "a source needs an id."); return; }
  const body = {
    id,
    label: document.getElementById("s-label").value.trim(),
    cmd: document.getElementById("s-cmd").value.trim(),
    // Split on lines and never on spaces. A path with a space in it is one
    // argument, and splitting on whitespace is how that stops being true.
    args: document.getElementById("s-args").value
      .split("\n").map(x => x.trim()).filter(Boolean),
    cwd: document.getElementById("s-cwd").value.trim(),
    interval_secs: Number(document.getElementById("s-interval").value) || 900,
    enabled: document.getElementById("s-enabled").checked
  };
  try {
    await api("/v1/sources/" + encodeURIComponent(id), {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body)
    });
  } catch (e) { tellText("could not save it", e.message); return; }
  document.getElementById("source").close();
  renderSources();
}

// Runs it now, without waiting for the interval, to test a new script.
async function runSourceNow() {
  const id = document.getElementById("source").dataset.editing;
  if (!id) return;
  let res;
  try {
    res = await api("/v1/sources/" + encodeURIComponent(id) + "/run", { method: "POST" });
  } catch (e) {
    tellText("could not run it", e.message);
    return;
  }
  await renderSources();
  const fresh = allSources.find(x => x.id === id);
  if (fresh) showSourceStatus(fresh);
  if (res.error) {
    tellText("the source failed", res.error);
    return;
  }
  tellText("atrium", res.created
    ? res.created + " new item(s) are in the inbox."
    : "it ran and there was nothing new.");
}

async function deleteSource() {
  const id = document.getElementById("source").dataset.editing;
  if (!id) return;
  // The cards it raised stay. They are work, and deleting the thing that found
  // it does not make it not work.
  if (!await confirmUser("delete this source?",
    "Nothing looks for this kind of work any more. The cards it already raised stay on the " +
    "board: they are work, and deleting the thing that found it does not make it not work.",
    "delete it")) return;
  try {
    await api("/v1/sources/" + encodeURIComponent(id), { method: "DELETE" });
  } catch (e) { tellText("could not delete it", e.message); return; }
  document.getElementById("source").close();
  renderSources();
}

// Recognisers: rows that say what a url means. Atrium knows nothing about any source system. A row is a pattern and a
// set of templates, and the table ships empty.

let allRecognisers = [];

async function renderRecognisers() {
  const host = document.getElementById("recogniser-list");
  if (!host) return;
  try { allRecognisers = (await api("/v1/recognisers")).recognisers || []; } catch (e) { return; }

  if (!allRecognisers.length) {
    setHTML(host, `<div class="panel"><div class="empty">
      nothing recognises a url yet. a recogniser is a pattern and a set of templates,
      and scripts/recognisers has working examples for github and bitbucket.
    </div></div>`);
    return;
  }

  // In the order they are asked, which is the order they are drawn. Somebody
  // debugging "why did the wrong row answer" is looking for exactly this.
  setHTML(host, roomGroups(allRecognisers, r => `
    <div class="row line">
      ${switchChip("recogniser", r.id, r.room, r.enabled)}
      <span class="by" data-tip="asked in this order, lowest first">${esc(String(r.rank))}</span>
      <span class="tool">${esc(r.label || r.id)}</span>
      <code class="grow ell" data-tip="${esc(r.pattern)}">${esc(r.pattern)}</code>
      ${r.fetch ? `<span class="chip" data-tip="${esc("fetches more facts with: " + r.fetch)}">fetch</span>` : ""}
      ${r.last_error ? `<span class="chip warn" data-tip="${
        esc("the fetch failed " + r.failures + " time(s) in a row: " + r.last_error)
      }">fetch failing</span>` : ""}
      <button class="editrec" data-id="${esc(r.id)}" data-room="${esc(r.room || "")}">edit</button>
    </div>`));

  // The id comes back through the DOM and not an inline handler. It is free text, and HTML escaping does nothing about
  // an apostrophe in a JavaScript string.
  host.querySelectorAll(".editrec").forEach(b =>
    b.onclick = () => editRecogniser(b.dataset.id, b.dataset.room));
}

async function editRecogniser(id, room) {
  if (!await chooseWriteRoom(rowOf(allRecognisers, id, room), "recogniser")) return;
  const r = rowOf(allRecognisers, id, room) || {
    id: "", label: "", pattern: "", enabled: false,
    // Below whatever is already there, so a new row cannot silently swallow
    // urls a more specific one was answering.
    rank: 100,
    kind: "", title: "", tags: "", cwd: "", prompt: "", branch: "", window: "", theme: "",
    fetch: "", fetch_args: [], fetch_cwd: "", default_repo: ""
  };
  const dlg = document.getElementById("recogniser");
  dlg.dataset.editing = r.id;
  document.getElementById("r-heading").textContent = r.id ? "recogniser" : "new recogniser";

  const idBox = document.getElementById("r-id");
  idBox.value = r.id || "";
  // The id is the key, so changing it would make a second row rather than
  // renaming one. Editable exactly once.
  idBox.disabled = !!r.id;

  document.getElementById("r-label").value = r.label || "";
  document.getElementById("r-pattern").value = r.pattern || "";
  document.getElementById("r-rank").value = r.rank == null ? 100 : r.rank;
  document.getElementById("r-cwd").value = r.cwd || "";
  document.getElementById("r-title").value = r.title || "";
  document.getElementById("r-prompt").value = r.prompt || "";
  document.getElementById("r-tags").value = r.tags || "";
  document.getElementById("r-branch").value = r.branch || "";
  document.getElementById("r-window").value = r.window || "";
  document.getElementById("r-theme").value = r.theme || "";
  document.getElementById("r-kind").value = r.kind || "";
  document.getElementById("r-default-repo").value = r.default_repo || "";
  document.getElementById("r-fetch").value = r.fetch || "";
  document.getElementById("r-fetch-args").value = (r.fetch_args || []).join("\n");
  document.getElementById("r-fetch-cwd").value = r.fetch_cwd || "";
  document.getElementById("r-enabled").checked = !!r.enabled;
  document.getElementById("r-delete").hidden = !r.id;
  document.getElementById("r-try").value = "";
  document.getElementById("r-try-out").hidden = true;

  const field = document.getElementById("r-status-field");
  const box = document.getElementById("r-status");
  if (r.id && (r.last_error || r.last_used_at)) {
    field.hidden = false;
    box.textContent = r.last_error
      ? "the fetch failed at " + r.last_used_at + " (" + r.failures + " in a row): " + r.last_error
      : "used at " + r.last_used_at + ", and the fetch worked.";
  } else {
    field.hidden = true;
  }
  dlg.showModal();
}

async function saveRecogniser() {
  const id = document.getElementById("r-id").value.trim();
  if (!id) { tellUser("atrium", "a recogniser needs an id."); return; }
  const body = {
    id,
    label: document.getElementById("r-label").value.trim(),
    pattern: document.getElementById("r-pattern").value.trim(),
    rank: Number(document.getElementById("r-rank").value) || 0,
    cwd: document.getElementById("r-cwd").value.trim(),
    title: document.getElementById("r-title").value.trim(),
    // Not trimmed on the right the way the others are: a first instruction is
    // prose and its own line breaks are the author's.
    prompt: document.getElementById("r-prompt").value,
    tags: document.getElementById("r-tags").value.trim(),
    branch: document.getElementById("r-branch").value.trim(),
    window: document.getElementById("r-window").value.trim(),
    theme: document.getElementById("r-theme").value.trim(),
    kind: document.getElementById("r-kind").value.trim(),
    default_repo: document.getElementById("r-default-repo").value.trim(),
    fetch: document.getElementById("r-fetch").value.trim(),
    // Split on lines and never on spaces, the same rule a source's arguments
    // follow. A path with a space in it is one line and stays one argument.
    fetch_args: document.getElementById("r-fetch-args").value
      .split("\n").map(x => x.trim()).filter(Boolean),
    fetch_cwd: document.getElementById("r-fetch-cwd").value.trim(),
    enabled: document.getElementById("r-enabled").checked
  };
  try {
    await api("/v1/recognisers/" + encodeURIComponent(id), {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body)
    });
  } catch (e) {
    // A pattern that does not compile comes back here, naming the position in the expression.
    tellText("could not save it", e.message);
    return;
  }
  document.getElementById("recogniser").close();
  renderRecognisers();
}

async function deleteRecogniser() {
  const id = document.getElementById("recogniser").dataset.editing;
  if (!id) return;
  if (!await confirmUser("delete this recogniser?",
    "Urls of this shape stop filling a dialog in. The cards it already filled stay: they are " +
    "work, and deleting the thing that recognised the link does not make it not work.",
    "delete it")) return;
  try {
    await api("/v1/recognisers/" + encodeURIComponent(id), { method: "DELETE" });
  } catch (e) { tellText("could not delete it", e.message); return; }
  document.getElementById("recogniser").close();
  renderRecognisers();
}

// Tries a url against the whole table as saved, and names the row that answered.
async function tryRecogniser() {
  const url = document.getElementById("r-try").value.trim();
  const out = document.getElementById("r-try-out");
  if (!url) return;
  out.hidden = false;
  out.textContent = "asking...";
  let got;
  try {
    got = await api("/v1/recognise", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ url })
    });
  } catch (e) {
    out.textContent = e.message;
    return;
  }
  const lines = [got.recogniser + " answered, as " + (got.label || got.recogniser)];
  const say = (k, v) => { if (v) lines.push("  " + k + ": " + v); };
  say("directory", got.cwd + (got.cwd_exists ? "" : "   (not here)"));
  say("title", got.title);
  say("tags", (got.tags || []).join(", "));
  say("repo", [got.org, got.repo].filter(Boolean).join("/"));
  say("host", got.host);
  say("branch", got.branch);
  say("window", got.window);
  say("kind", got.kind);
  say("prompt", got.prompt);
  if (got.fetch_error) lines.push("\nthe fetch failed: " + got.fetch_error);
  if (got.fetch_detail) lines.push("  " + got.fetch_detail);
  if (got.problem) lines.push("\n" + got.problem);
  out.textContent = lines.join("\n");
}

