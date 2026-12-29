// The stack lists cards across all board columns, waiting cards first by default. Each pill picks a sort field, and
// pressing it again reverses it. Activity and wait time are separate clocks.
const STACK_SORTS = {
  activity: {
    label: "last active",
    first: "most recently active first", last: "quietest first",
    cmp: cardActivityCmp
  },
  waited: {
    label: "waiting on you",
    first: "questions first, then waiting longest", last: "newest first",
    // A question outranks any amount of waiting, because somebody's work is behind it.
    cmp: (a, b) => {
      const now = Date.now();
      return askRank(a) - askRank(b) || cardWaitSeconds(b, now) - cardWaitSeconds(a, now);
    }
  },
  status: {
    label: "status",
    first: "blocked, then ready, then working", last: "over and put down first",
    cmp: (a, b) => {
      const rank = t => t.status === "needs-permission" ? 0
        : t.status === "needs-input" ? 1
        : t.status === "running" ? 2
        : t.status === "paused" ? 3 : 4;
      return rank(a) - rank(b) || cardActivityCmp(a, b);
    }
  },
  name: {
    label: "name", first: "a to z", last: "z to a",
    cmp: (a, b) => (a.display_title || "").localeCompare(b.display_title || "")
  },
  project: {
    label: "project", first: "a to z", last: "z to a",
    cmp: (a, b) => (a.worktree || "").localeCompare(b.worktree || "")
  },
  runner: {
    label: "runner", first: "a to z", last: "z to a",
    cmp: (a, b) => (a.runner || "").localeCompare(b.runner || "")
  },
  // Untagged last, so sorting by tag surfaces what you have filed rather than
  // what you have not.
  tag: {
    label: "tag", first: "a to z, untagged last", last: "untagged first, then z to a",
    cmp: (a, b) => {
      const at = (a.tags || []).join(" "), bt = (b.tags || []).join(" ");
      if (!at && !bt) return 0;
      if (!at) return 1;
      if (!bt) return -1;
      return at.localeCompare(bt);
    }
  }
};
// Which columns the stack is showing, as column ids from COLUMNS. Ready alone by default.
const STACK_SHOW_KEY = "atrium.stack.show";

function stackShow() {
  try {
    const v = JSON.parse(localStorage.getItem(STACK_SHOW_KEY) || "null");
    // `shelved` was this column's old name, and a device may still hold it.
    if (Array.isArray(v)) return new Set(v.map(x => x === "shelved" ? "paused" : x));
  } catch (e) {}
  return new Set(["needs-input"]);
}

// The subagents chip, off by default (js/filter-drawer.js `subagentRollup`). Stored as "on" and cleared when it goes
// off, so a stored value always means it differs from the default.
const STACK_SUBS_KEY = "atrium.stack.subagents";
function stackSubsOn() {
  try { return localStorage.getItem(STACK_SUBS_KEY) === "on"; } catch (e) { return false; }
}
function toggleStackSubs() {
  try {
    if (stackSubsOn()) localStorage.removeItem(STACK_SUBS_KEY); else localStorage.setItem(STACK_SUBS_KEY, "on");
  } catch (e) {}
  paintStackShow();
  paintStack();
}

prefLive([STACK_SHOW_KEY, STACK_SUBS_KEY], () => { paintStackShow(); paintStack(); });

function setStackShow(next) {
  localStorage.setItem(STACK_SHOW_KEY, JSON.stringify([...next]));
  paintStackShow();
  paintStack();
}

// Clicking a pill adds or removes that column. Turning the last one off shows everything, because an empty list reads
// as broken.
function toggleStackShow(id) {
  const on = stackShow();
  if (on.has(id)) on.delete(id); else on.add(id);
  setStackShow(on);
}

// Which columns get a pill here. `inbox` and `needs permission` do not, because their names only make sense on the
// board.
const STACK_PILL_SKIP = ["backlog", "needs-permission"];

function paintStackShow() {
  const on = stackShow();
  const all = on.size === 0;
  // `all` first, because it is the way back from any filter.
  document.getElementById("stack-seg").innerHTML =
    `<button class="${all ? "on" : ""}" data-v=""
       onclick="setStackShow(new Set())"
       data-tip="every card, whatever state it is in"
       >all <i class="pillcount"></i></button>` +
    COLUMNS.filter(c => !STACK_PILL_SKIP.includes(c.id)).map(c =>
      `<button class="${on.has(c.id) ? "on" : ""}" data-v="${esc(c.id)}"
        onclick="toggleStackShow('${esc(c.id)}')"
        data-tip="${esc(c.label)}: click to add or remove"
        >${esc(c.label)} <i class="pillcount"></i></button>`).join("") +
    fdChip("subagents", stackSubsOn(), "toggleStackSubs()",
      "a subagent is not a row of its own: its parent's row says how many it has. one that needs you still shows", "subagents") +
    emptyGroupsChip("stack");
}

// Activity by default. Kept per tab, so it survives a reload and a change on one tab never moves another.
const STACK_SORT_KEY = "atrium.stack.sort";
function readStackSort() {
  let v = "";
  try { v = localStorage.getItem(STACK_SORT_KEY) || ""; } catch (e) {}
  const [key, dir] = v.split(":");
  return STACK_SORTS[key] ? { key, desc: dir === "desc" } : { key: "activity", desc: false };
}
let stackSort = readStackSort().key;
let stackDesc = readStackSort().desc;
let allStack = [];

function setStackSort(key) {
  if (stackSort === key) stackDesc = !stackDesc;
  else { stackSort = key; stackDesc = false; }
  try { localStorage.setItem(STACK_SORT_KEY, stackSort + (stackDesc ? ":desc" : "")); } catch (e) {}
  paintStackSort();
  paintStack();
}

// The arrow points down when the largest value is first. Each sort also says in words which end it is showing.
window.addEventListener("storage", e => {
  if (e.key !== STACK_SORT_KEY) return;
  const v = readStackSort();
  stackSort = v.key;
  stackDesc = v.desc;
  paintStackSort();
  paintStack();
});

function paintStackSort() {
  document.getElementById("stack-sort").innerHTML =
    Object.entries(STACK_SORTS).map(([k, s]) => {
      const on = k === stackSort;
      // The cmp puts the first-listed end first, so reversing shows the other.
      const end = on ? (stackDesc ? s.last : s.first) : "";
      return `<button class="${on ? "on" : ""}" data-sort="${k}"
        onclick="setStackSort('${k}')"
        data-tip="${on ? end + ". click again to reverse" : "sort by " + s.label}"
        >${s.label}${on ? (stackDesc ? " &#8595;" : " &#8593;") : ""}
         <i class="pillcount"></i></button>`;
    }).join("");
}

// Writes a count into the pills of one segment, keyed by the pill's value. Set on the element, so the pill under the
// pointer is not replaced.
function pillCounts(segID, counts) {
  const seg = document.getElementById(segID);
  if (!seg) return;
  seg.querySelectorAll("button").forEach(b => {
    const slot = b.querySelector(".pillcount");
    if (!slot) return;
    const key = b.dataset.v !== undefined ? b.dataset.v : b.dataset.sort;
    const n = counts[key];
    slot.textContent = n === undefined ? "" : String(n);
    slot.classList.toggle("zero", n === 0);
  });
}

async function renderStack(signal) {
  let everything;
  try { everything = await boardCards(signal); } catch (e) { return; }
  // Split once, here, so everything below works on cards from machines that answer.
  allStack = everything.filter(t => !t.offline);
  offlineStack = everything.filter(t => t.offline);
  lastTasks = everything; tasksLoaded = true;
  if (typeof pullsTasksMoved === "function") pullsTasksMoved();
  if (typeof trayQuestionsMoved === "function") trayQuestionsMoved();
  if (typeof ulOnCards === "function") ulOnCards();
  newCardNote(everything);
  paintWorking(allStack);
  if (typeof cacheRefresh === "function") cacheRefresh(everything);
  paintStack();
}

// offlineStack is what the rooms that are not answering last said they held.
// Drawn in its own group at the bottom and counted nowhere.
let offlineStack = [];

// The parents' `N subagents` badges, set by paintStack for stackRow to read.
let stackSubBadge = new Map();

// The line under the title bar, in words: `ready 34 · name ↑ · by age`.
function stackSummary(show, n) {
  const ids = COLUMNS.filter(c => show.has(c.id) && !STACK_PILL_SKIP.includes(c.id)).map(c => c.label);
  const what = (show.size === 0 ? "all" : ids.join(" + ")) + " " + n;
  const s = STACK_SORTS[stackSort] || STACK_SORTS.activity;
  const g = typeof groupingPrefs === "function" ? groupingPrefs("stack") : { on: false };
  return [what + (stackSubsOn() ? " + subagents" : ""), s.label + (stackDesc ? " \u2193" : " \u2191"), groupWords(g)].join(" \u00b7 ");
}

function paintStack() {
  const q = fdSearchText("stack");
  const show = stackShow();
  // Which statuses the chosen columns hold, resolved from COLUMNS so the two
  // views cannot disagree about what a column contains.
  const wanted = new Set();
  COLUMNS.forEach(c => { if (show.has(c.id)) c.statuses.forEach(s => wanted.add(s)); });

  // A resting minion is not drawn or counted (`cardHidden`). `allStack` keeps it for the working count and the tag list.
  const pool = shownCards(allStack), offPool = shownCards(offlineStack);

  // Subagents roll up into their parent unless the chip is on. Worked out before the search, so a parent's badge does
  // not change with what you typed.
  const roll = subagentRollup(pool, stackSubsOn());
  stackSubBadge = roll.badge;
  const matchesText = t => cardMatchesText(t, q);

  const list = pool.filter(t => {
    if (roll.rolled.has(t.id)) return false;
    // The attached card stays whatever the chips and the search say (`fdAttached`).
    if (fdAttached(t)) return true;
    // No column chosen means every card. See toggleStackShow.
    if (wanted.size && !wanted.has(t.status)) return false;
    return matchesText(t);
  });

  // What each pill would ADD, counted against the same search text. A count
  // that described the current list would be the same number on every pill.
  const searched = pool.filter(t => !roll.rolled.has(t.id) && matchesText(t));
  const counts = { "": searched.length, subagents: roll.rollable };
  COLUMNS.forEach(c => {
    counts[c.id] = searched.filter(t => c.statuses.includes(t.status)).length;
  });
  pillCounts("stack-seg", counts);
  // Only on the sort that has an empty state worth knowing about. A count on
  // name or runner would be the same total written four more times.
  pillCounts("stack-sort", { waited: searched.filter(isWaiting).length });

  const visible = pool.length - roll.rolled.size;
  fdStatus("stack", {
    summary: stackSummary(show, list.length),
    match: list.length === visible ? "" : `${list.length} of ${visible}`
  });

  const s = STACK_SORTS[stackSort] || STACK_SORTS.activity;
  // The tiebreak is applied here, so every sort gets it. Two pins that tie fall back to their hand rank.
  list.sort((a, b) => s.cmp(a, b) || (a.pinned && b.pinned ? byRank(a, b) : cardTieBreak(a, b)));
  if (stackDesc) list.reverse();
  // Pinned to the top, after the reverse so it stays there. The pass is stable, so the pins keep the sort's order.
  list.sort((a, b) => (b.pinned ? 1 : 0) - (a.pinned ? 1 : 0));

  if (!list.length) {
    // The offline group is still drawn under it, because that work exists.
    setHTML(document.getElementById("stack-list"),
      `<div class="panel"><div class="empty">${pool.length
        ? "nothing matches that filter"
        : offPool.length ? "nothing is running right now" : "no agents yet"}</div></div>` +
      stackOfflineHTML(offPool));
    return;
  }

  // The same grouping the board uses. The chosen sort orders the rows inside each group. Work on a machine that is not
  // answering goes last and shut.
  const g = grouper("stack");
  const live = list.length
    ? (g ? stackGroupsHTML(list, g) : `<div class="panel">` + stackRows(list) + `</div>`)
    : "";
  setHTML(document.getElementById("stack-list"), live + stackOfflineHTML(offPool));

  if (groupingFault) {
    toast("grouping code", groupingFault);
    groupingFault = "";
  }
}

// stackOfflineHTML is the rows whose machine is not answering. Shut by default, so a fold entry here means opened.
function stackOfflineHTML(rows) {
  if (!rows.length) return "";
  const open = isFolded("offline:stack") ? " open" : "";
  const rooms = [...new Set(rows.map(t => t.room).filter(Boolean))].sort();
  return `<details class="stackgroup offline" data-fold="offline:stack"${open}>
    <summary>
      <span class="gname">not answering</span>
      <span class="gn">${rows.length}</span>
      <span class="chip">${esc(rooms.join(", "))}</span>
    </summary>
    <div class="hintline">What ${rooms.length === 1 ? "that machine" : "those machines"} last
      said. Nothing here can be opened or changed until
      ${rooms.length === 1 ? "it is" : "they are"} back.</div>
    <div class="panel">${stackRows(rows, "offline")}</div>
  </details>`;
}

// The stack split into project groups, each its own panel so the color reads
// down the edge the way it does on the board.
function stackGroupsHTML(list, g) {
  const byName = new Map();
  for (const t of list) {
    for (const name of g.of(t)) {
      if (!byName.has(name)) byName.set(name, []);
      byName.get(name).push(t);
    }
  }
  seedGroups(byName, g);
  if (byName.size < 2 && byName.has("")) {
    return `<div class="panel">` + stackRows(list) + `</div>`;
  }

  return [...byName.keys()].sort(g.cmp).map(name => {
    const mine = byName.get(name);
    // A group you made keeps the order you set, whatever the pills say. See
    // `byRank`. Pins stay on top of it, as they do everywhere on the stack.
    if (g.handOrdered && name !== UNTAGGED) {
      mine.sort((a, b) => (b.pinned ? 1 : 0) - (a.pinned ? 1 : 0) || byRank(a, b));
    }
    if (!name) {
      return `<div class="panel">` + stackRows(mine) + `</div>`;
    }
    const key = "stack:" + name;
    // Its own fold namespace. The stack draws one group per project, and the board draws one per project per column.
    const fold = "proj:" + key;
    // An empty group starts shut. The list records what differs from how it comes, as on the board, and
    // `data-fold-shut` tells the toggle listener this one is inverted.
    const empty = mine.length === 0;
    const shut = (isFolded(fold) === empty) ? " open" : "";
    return `<details class="stackgroup"${shut} style="--ghue:${groupHue(name)}"
      data-morph-key="${esc(key)}" data-fold="${esc(fold)}"${empty ? ` data-fold-shut="1"` : ""}>
      <summary oncontextmenu="groupMenu(event, '${esc(name).replace(/'/g, "&#39;")}')">
        <span class="gname" data-tip="${esc(name)} &mdash; right click to recolor">${esc(name)}</span>
        <span class="gn">${mine.length}</span>
      </summary>
      <div class="panel">${mine.length ? stackRows(mine, name) : emptyGroupHint(name)}</div>
    </details>`;
  }).join("");
}

// The big number follows the sort, so the column never reads as out of order.
function bigNumber(t, now) {
  if (stackSort === "activity") return cardIdleSeconds(t, now);
  if (stackSort === "waited") return cardWaitSeconds(t, now);
  return isWaiting(t) ? cardWaitSeconds(t, now) : cardIdleSeconds(t, now);
}

function bigNumberMeans(t) {
  if (stackSort === "activity") return "how long since it last did anything";
  if (stackSort === "waited") {
    return isWaiting(t)
      ? "how long it has been waiting for you"
      : "not waiting for anything";
  }
  return isWaiting(t)
    ? "how long it has been waiting for you"
    : "how long since it last did anything";
}

// The moment the big number is counting from.
function bigNumberAt(t) {
  if (stackSort === "activity") return t.last_activity_at;
  if (stackSort === "waited") return t.waiting_since || t.last_activity_at;
  return isWaiting(t) ? (t.waiting_since || t.last_activity_at) : t.last_activity_at;
}

function bigNumberAtMeans(t) {
  if (stackSort === "waited" && !isWaiting(t)) return "not waiting for anything";
  return "when: " + bigNumberMeans(t).replace(/^how long (since|it has been) /, "");
}

// One card as a row, with the state and its duration in one chip.
function stackRows(list, scope) {
  const pinned = list.filter(t => t.pinned).length;
  if (!pinned || pinned === list.length) return list.map(stackRow).join("");
  scope = scope || "all";
  return stackSectionHTML("pinned", scope, 41, list.slice(0, pinned))
    + stackSectionHTML("the rest", scope, 210, list.slice(pinned));
}

function stackSectionHTML(label, scope, hue, rows) {
  const kind = label === "pinned" ? "pinned" : "rest";
  const fold = "sect:" + kind + ":" + scope;
  const open = isFolded(fold) ? "" : " open";
  return `<details class="stackgroup stacksec"${open} style="--ghue:${hue}"
    data-morph-key="${esc(fold)}" data-fold="${esc(fold)}">
    <summary>
      <span class="gname">${label}</span>
      <span class="gn">${rows.length}</span>
    </summary>
    ${rows.map(stackRow).join("")}
  </details>`;
}

function stackLeadHTML(t, w) {
  return `<b${cardLeadTip(t, "stack")}>${w ? "<span class=\"pulse\"></span>" : ""}${typeof kaTitleMark === "function" ? kaTitleMark(t) : ""}${esc(cardLead(t, "stack").main)}</b>`;
}

function stackRow(t) {
  const w = isWaiting(t);
  const dark = isOutOfContact(t);
  const wear = cardWear(t);
  return `<div class="row stackrow ${w ? "attn" : ""}${t.auto_approve ? " autoon" : ""}${
      t.pinned ? " pinned" : ""}${wear ? wear.cls : ""}${newCardClass(t)}"${
      wear ? ` style="${wear.style}"` : ""}
    data-id="${t.id}"
    onclick="cardMenu(event, '${t.id}')"
    oncontextmenu="cardMenu(event, '${t.id}')">
    ${pinStar(t)}
    ${runnerMark(t.runner)}
    <div class="wait ${w ? "" : "quiet"}" data-tip="${esc(bigNumberMeans(t))}"
      >${ago(cardSecs(bigNumber(t)))}</div>
    <div class="who">
      ${stackLeadHTML(t, w)}
      <span>${esc(t.worktree || "no directory")}</span>
      ${askLine(t)}
      ${t.why ? `<span class="why">${esc(t.why)}</span>` : ""}
    </div>
    <div class="chips">
      ${subsBadgeHTML(stackSubBadge.get(t.id))}
      ${stuckMark(t)}
      ${openingChip(t)}
      ${newCardChip(t)}
      ${tagChips(t)}
      ${modelChip(t)}
      ${noteChip(t)}
      ${originChip(t)}
      ${recapChip(t)}
      ${activityChip(t)}
      ${typeof keepaliveChip === "function" ? keepaliveChip(t) : ""}
      ${ctxWarnMark(t)}
      ${contextChip(t)}
      ${newContextChip(t)}
      ${seenChips(t)}
      ${dark ? `<span class="chip nocontact">no contact</span>` : ""}
      ${t.auto_approve ? `<span class="chip auto">auto</span>` : ""}
      ${stateChip(t, w)}
      ${t.offline ? `<span class="chip nocontact"
        data-tip="${esc("room " + (t.room || "") + " is offline. cannot restore terminal")}"
        >&#128683;</span>` : ""}
      ${t.status === "backlog" && !t.offline ? `<span class="chip attach"
        data-tip="start this, with what the source already knew filled in"
        onclick="event.stopPropagation();startOffered('${t.id}')">start</span>` : ""}
      ${t.supervised && !t.offline ? `<span class="chip attach"
        onclick="event.stopPropagation();attachTask('${t.id}')">attach</span>
      <span class="chip attach icon"
        aria-label="open this terminal in its own window" data-tip="open this terminal in its own window"
        onclick="event.stopPropagation();popOutTask('${t.id}')">${popIcon()}</span>` : ""}
    </div>
    <i class="since" data-tip="${esc(bigNumberAtMeans(t))}"
      >${esc(firstSeen(bigNumberAt(t)))}</i>
  </div>`;
}

// The state, and its duration only when that is not already the big number on the left.
function stateChip(t, w) {
  // One `now` for both, so the two are compared as the same instant.
  const now = Date.now();
  const dur = w ? cardWaitSeconds(t, now) : cardIdleSeconds(t, now);
  const said = bigNumber(t, now) === dur;
  // A question asked says so, in place of the status.
  const label = wasAsked(t) ? "asked you"
    : askedAPeer(t) ? "asked a peer" : cardStatusLabel(t);
  const asking = wasAsked(t) || askedAPeer(t);
  return `<span class="chip ${asking ? "warn asked" : w ? "warn" : over(t) ? "" : "accent"}"
    data-tip="${esc(wasAsked(t) ? "it put a question to you and is waiting"
      : askedAPeer(t) ? "it put a question to " + t.ask_peer + " and is waiting on that session"
      : t.status)}"
    >${esc(label)}${said ? "" : " " + ago(dur)}</span>`;
}

// The "opens in a new window" mark. Drawn, because the characters for it render badly in the board's mono stack.
function copyIcon() {
  // 14px against a 12px line, because an icon at the text's own size reads as smaller.
  return `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"
    fill="none" stroke="currentColor" stroke-width="1.4"
    stroke-linecap="round" stroke-linejoin="round">
    <rect x="5.5" y="5.5" width="9" height="9.5" rx="1.5"/>
    <path d="M10.5 5.5V3a1.5 1.5 0 0 0-1.5-1.5H3A1.5 1.5 0 0 0 1.5 3v6A1.5 1.5 0 0 0 3 10.5h2.5"/>
  </svg>`;
}

function popIcon() {
  return `<svg viewBox="0 0 16 16" width="11" height="11" aria-hidden="true"
    fill="none" stroke="currentColor" stroke-width="1.6"
    stroke-linecap="round" stroke-linejoin="round">
    <path d="M13 9.5V13a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h3.5"/>
    <path d="M9.5 2H14v4.5"/><path d="M14 2 7.5 8.5"/>
  </svg>`;
}

// Shared with paintStack's filter, and used by stackRow.
function over(t) { return ["done", "dead"].includes(t.status); }

// A launched card the room says is stuck. The room clears `escalation` when the card moves. See internal/daemon/a2a.go.
function isStuck(t) {
  return !!(t && t.escalation && t.escalation.count > 0 && !over(t));
}

// The stuck mark, wherever the card is drawn: a stopped clock in the warn colour. The gear's "stuck agents" setting at
// off removes it.
function stuckMark(t) {
  if (isBlocker(t)) return blockerMark(t);
  if (!isStuck(t) || (typeof alerting !== "undefined" && alerting.get().stuck === "off")) return "";
  const since = new Date(t.escalation.since);
  const when = isNaN(since) ? "" : ". stuck since " + (since.toDateString() === new Date().toDateString()
    ? since.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : since.toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" }));
  const tip = t.escalation.text + when;
  return `<span class="chip warn icon stuck" aria-label="${esc(tip)}" data-tip="${esc(tip)}"
    >${stuckIcon()}</span>`;
}

// A blocker: a launched card that never got going. The room says so with "launch-idle" (no hook activity since launch)
// or "launch-prompt" (a known prompt is on screen), and clears it on the first activity.
function isBlocker(t) {
  return !!(t && t.escalation && /^launch-(idle|prompt)$/.test(t.escalation.source) && !over(t));
}

// What it is waiting for, in words. Never the silent-stop wording.
function blockerReason(t) {
  const e = t.escalation;
  if (e.source === "launch-prompt") {
    if (e.prompt === "folder-trust") return "Claude Code is asking whether to trust " + (t.worktree || "this folder") +
      ". Atrium cannot answer it. Open the terminal and choose trust, or exit the card.";
    if (e.prompt === "login") return "Claude Code is waiting for a login. Atrium cannot sign in for it. Open the terminal and sign in, or exit the card.";
    if (e.prompt === "update") return "Claude Code is waiting at an update prompt. Open the terminal and answer it, or exit the card.";
  }
  if (e.source === "launch-idle") return "Nothing has happened since it launched (" + e.text.replace(/^no activity since launch,? ?/, "") +
    "). Open the terminal to see what it is waiting on, or exit the card.";
  return e.text + ". Open the terminal to see what it is waiting on, or exit the card.";
}

// The blocker mark, red with an exclamation. Not silenced by the gear's "stuck agents" setting, because it holds the
// agent as a permission does.
function blockerMark(t) {
  const tip = "BLOCKED: " + blockerReason(t);
  return `<span class="chip bad icon blocker" aria-label="${esc(tip)}" data-tip="${esc(tip)}"
    >${blockerIcon()}</span>`;
}

function blockerIcon() {
  return `<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"
    fill="none" stroke="currentColor" stroke-width="2"
    stroke-linecap="round" stroke-linejoin="round">
    <path d="M8 2.5v7"/><path d="M8 13h.01"/>
  </svg>`;
}

function stuckIcon() {
  return `<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"
    fill="none" stroke="currentColor" stroke-width="1.6"
    stroke-linecap="round" stroke-linejoin="round">
    <circle cx="8" cy="8.5" r="6"/><path d="M8 5v3.5"/><path d="M6 1.5h4"/>
    <path d="M5.5 11.5h5"/>
  </svg>`;
}

// A pinned card sorts above everything on the stack and stays in the terminal switcher with or without a terminal.
function setPinLocal(id, on) {
  const row = cardRows.get(id);
  if (!row) return false;
  row.pinned = on;
  repaintLists(undefined, true);
  return true;
}

async function togglePin(id, on) {
  const row = cardRows.get(id);
  const was = row ? !!row.pinned : !on;
  const flipped = setPinLocal(id, on);
  pinHeld.set(id, on);
  const release = () => { if (pinHeld.get(id) === on) pinHeld.delete(id); };
  try {
    await api(`/v1/tasks/${id}`, {
      method: "PATCH", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ pinned: on })
    });
  } catch (e) {
    release();
    toast("that did not stick", e.message);
    if (flipped) setPinLocal(id, was); else refresh();
    return;
  }
  // A read already in flight started before the PATCH landed, so the hold outlives it.
  Promise.resolve(cardsLoading).catch(() => {}).then(release);
  if (!flipped) refresh();
}

// The star on a card, wherever cards are drawn.
function pinStar(t) {
  // Nothing to press on a card from a room that is not answering, because the hub would refuse the change. Drawn still.
  if (t.offline) {
    return `<span class="pin ${t.pinned ? "on" : ""}"
      data-tip="${t.pinned ? "pinned" : ""}">${t.pinned ? "&#9733;" : "&#9734;"}</span>`;
  }
  return `<span class="pin ${t.pinned ? "on" : ""}"
    aria-label="${t.pinned ? "pinned. click to unpin" : "pin this to the top and to terminals"}"
    data-tip="${t.pinned ? "pinned. click to unpin" : "pin this to the top and to terminals"}"
    onclick="event.stopPropagation();togglePin('${t.id}', ${!t.pinned})"
    >${t.pinned ? "&#9733;" : "&#9734;"}</span>`;
}

// A pinned card with no terminal, clicked. There is nothing to attach to, so
// this offers to start one the same way the detail dialog does.
async function resumePinned(id) {
  let t;
  try { t = await api(`/v1/tasks/${id}`); } catch (e) { return; }
  current = t;
  // Onto the same card, or the pinned one would stay cold while a second did the work.
  openLaunch(t.runner || "claude", t.resume_id || "", t.worktree || "", t.id);
}

// What the operator called this card, in the tag's own colour. Clicking one filters to it.
function tagChips(t) {
  // The room the card is on, first, and only when looking at several. See `js/rooms.js`.
  return roomChip(t) + (t.tags || []).filter(isPickedTag).map(tag =>
    `<span class="chip tag" style="--ghue:${groupHue(tag)}"
       data-tip="show only ${esc(tag)}"
       onclick="event.stopPropagation();filterByTag('${esc(tag).replace(/'/g, "&#39;")}')"
       >${esc(tag)}</span>`).join("");
}

// What the session said it did, as a chip on a finished card.
function recapChip(t) {
  if (t.status !== "done" && t.status !== "dead") return "";
  if (!t.recap) {
    // Not on a dead card, because a killed session never got the chance.
    if (t.status !== "done") return "";
    return `<span class="chip norecap"
      data-tip="this finished without saying what it did. only a human moving the card produces that,
             or a session that ended before it could say. nothing is wrong, there is just no account
             of it."
      >no recap</span>`;
  }
  return `<span class="chip recap" data-tip="${esc(t.recap)}">recap</span>`;
}


// A note written and held. The text is in the tooltip. No send button, because sending is done from the card.
function noteChip(t) {
  const note = (t.note || "").trim();
  if (!note) return "";
  return `<span class="chip note"
    data-tip="${esc("held, not sent:\n\n" + note + "\n\nopen the card to send it")}"
    >note</span>`;
}

// Which model this session is running on, when it is not the runner's default.
function modelChip(t) {
  const model = (t.model || "").trim();
  const effort = (t.effort || "").trim();
  const args = t.launch_args || [];
  const envKeys = t.launch_env_keys || [];
  if (!model && !effort && !args.length && !envKeys.length) return "";
  const label = [model, effort && `${effort} effort`].filter(Boolean).join(" · ") || "launch options";
  const tip = [
    model && `model ${model}`,
    effort && `effort ${effort}`,
    args.length && `extra args: ${args.join(" ")}`,
    envKeys.length && `extra env: ${envKeys.join(", ")}`,
  ].filter(Boolean).join(". ");
  return `<span class="chip model"
    data-tip="${esc("this session was started with " + tip + ". chosen once when it launched, " +
      "and kept across a restart")}"
    >${esc(label)}</span>`;
}

// Where this work came from, as a link.
function originChip(t) {
  if (!t.source && !t.external_id && !t.url) return "";
  const label = t.external_id || t.source || "link";
  const title = [t.source, t.external_id, t.url].filter(Boolean).join(" ");
  const href = inertURL(t.url);
  if (!href) {
    // No url, or one that is not safe to make clickable. Both render as text.
    return `<span class="chip origin" data-tip="${esc(title)}">${esc(label)}</span>`;
  }
  return `<a class="chip origin" href="${esc(href)}" target="_blank" rel="noopener noreferrer"
      data-tip="${esc(title)}" onclick="event.stopPropagation()">${esc(label)}</a>`;
}

// A url that is safe to put in an href, or empty. Escaping does nothing about the scheme, and `javascript:` would run
// in the board's own context.
function inertURL(raw) {
  const value = String(raw || "").trim();
  if (!value) return "";
  try {
    // Resolved against the page, so `/x` and `./x` work and a bare word does
    // not silently become a scheme.
    const u = new URL(value, location.href);
    return (u.protocol === "http:" || u.protocol === "https:") ? u.href : "";
  } catch (e) {
    return "";
  }
}

// Types a tag into the stack's search box, which already filters on it.
function filterByTag(tag) {
  switchView("stack");
  fdSetSearch("stack", "#" + tag);
  paintStack();
}

// Which harness a row is, as an abstract shape in the runner chip's colour.
const RUNNER_MARKS = {
  // A seven-spoke burst.
  claude: `<path d="M12 3v18M4.5 6.5l15 11M19.5 6.5l-15 11M3 12h18"
    stroke="currentColor" stroke-width="2.4" stroke-linecap="round"/>`,
  // A ring, for the loop a codex session runs in.
  codex: `<circle cx="12" cy="12" r="7.5" fill="none"
    stroke="currentColor" stroke-width="2.4"/>
    <circle cx="12" cy="12" r="2.4" fill="currentColor"/>`,
  // A head and two ears, read as a llama at this size.
  ollama: `<rect x="8" y="9" width="8" height="12" rx="3" fill="currentColor"/>
    <rect x="8" y="3" width="2.6" height="5" rx="1.3" fill="currentColor"/>
    <rect x="13.4" y="3" width="2.6" height="5" rx="1.3" fill="currentColor"/>`,
  // A prompt.
  shell: `<path d="M5 7l5 5-5 5M12.5 17H19"
    stroke="currentColor" stroke-width="2.4" fill="none"
    stroke-linecap="round" stroke-linejoin="round"/>`
};

function runnerMark(runner) {
  const key = (runner || "").toLowerCase();
  const body = RUNNER_MARKS[key];
  // An unknown harness gets its first letter. Adding a shape for it would be
  // inventing a meaning atrium does not have.
  const inner = body
    || `<text x="12" y="16.5" text-anchor="middle" font-size="13"
         font-family="var(--sans)" font-weight="700"
         fill="currentColor">${esc((runner || "?").slice(0, 1).toUpperCase())}</text>`;
  return `<span class="rmark" data-runner="${esc(key)}" data-tip="${esc(runner || "unknown runner")}">
    <svg viewBox="0 0 24 24" aria-hidden="true">${inner}</svg></span>`;
}

// Pending cards are built once and then left alone, because a rebuild would revert a pattern being typed. This only
// adds new ones and removes answered ones.
function waitedFor(requestedAt) {
  const t = Date.parse(requestedAt || "");
  if (!t) return "asked just now";
  const secs = Math.max(0, Math.round((Date.now() - t) / 1000));
  if (secs < 45) return "asked just now";
  return "frozen for " + ago(secs);
}

function permCard(p) {
  const el = document.createElement("div");
  el.className = "row perm";
  el.dataset.id = p.id;
  // Where the answer goes. The room is kept on the card, because the poll that produced it may have been replaced by
  // the time of the click.
  el.dataset.room = p.room || "";
  el.dataset.perm = p.perm_id || p.id;
  el.style.cssText = "cursor:default;align-items:flex-start;flex-wrap:wrap";
  // One input only: the command, and editing it changes what runs. The scope is chosen from the buttons underneath.
  el.innerHTML = `
    <div class="who">
      <b>${esc(p.tool)}</b>
      <span>${p.agent ? `<span class="asker">${esc(p.agent)}</span> &middot; ` : ""}${
        waitedFor(p.requested_at)}</span>
      <!-- WHICH MACHINE, said before the command. The command is what gets
           read and approved, and a recursive delete of a build directory
           means one thing on this machine and another on a cloud instance. A
           queue that merges two machines and does not say which is a queue
           you cannot safely press approve in. -->
      ${p.room ? `<div class="hintline">
        <span class="chip warn">on ${esc(p.room)}</span>
        ${p.room_stale ? `<span class="chip warn">that room has gone quiet</span>` : ""}
        This runs on <b>${esc(p.room)}</b>, not here. Your answer is handed to that
        machine and it releases its own agent, so <b>always</b> and <b>never</b> write
        the rule in <b>${esc(p.room)}</b>'s rule list rather than in this one.</div>` : ""}
      <label class="eyebrow" for="cmd-${p.id}">command</label>
      <span class="hintline">this is what runs. edit it to run something else</span>
      <textarea class="cmd edit" id="cmd-${p.id}" rows="1" spellcheck="false"
        oninput="autosize(this)"
        aria-label="whatever is in here is what runs once you approve" data-tip="whatever is in here is what runs once you approve"></textarea>
      ${p.details ? `<details class="change" open>
        <summary>what changes</summary>
        <pre class="diff">${diffHTML(p.details)}</pre>
      </details>` : ""}
      <div class="scope">
        <span class="lbl">stop asking about, if you press always or never</span>
        <code class="patview" id="pat-${p.id}"></code>
        <div class="hints">
          ${hintsFor(p).map(h =>
            `<button class="hint ${h.kind === "path" ? "path" : ""}" data-v="${esc(h.value)}"
              data-kind="${esc(h.kind || "command")}" data-tip="${esc(h.why)}">${
              esc((h.icon ? h.icon + " " : "") + h.label)}</button>`).join("")}
          <button class="hint custom" data-custom="1" data-tip="type your own pattern">custom&hellip;</button>
        </div>
      </div>
    </div>
    <!-- Two pairs, each reading the same way: what happens, then how long it
         lasts. "block" against "approve once" made the first look like the
         standing answer and the second like the exception. -->
    <div class="actions">
      <button class="go" data-do="approve"
        data-tip="let this one through. the next matching request asks again">approve once</button>
      <button class="no" data-do="block"
        data-tip="refuse this one. the next matching request asks again">block once</button>
      <button class="go" data-do="approve" data-forever="1"
        data-tip="approve, and never ask again about the scope shown">always</button>
      <button class="no" data-do="block" data-forever="1"
        data-tip="block, and never ask again about the scope shown">never</button>
    </div>`;

  // Values are set as properties, not markup, so nothing re-serialises them.
  const cmd = el.querySelector(".cmd.edit");
  cmd.value = p.command;
  cmd.defaultValue = p.command;
  // Not autosized here, because `el` is still detached and measures zero. See `sizeCommands`.

  const view = el.querySelector(".patview");
  // The kind decides how the pattern is read: a command shape, or a directory.
  const setScope = (value, btn, kind) => {
    el.dataset.pattern = value;
    el.dataset.kind = kind || "command";
    view.textContent = value;
    view.classList.toggle("path", el.dataset.kind === "path");
    el.querySelectorAll(".hint").forEach(x => x.classList.toggle("on", x === btn));
  };
  // The default scope is the command shape, because a whole directory grants more than was read.
  const hints = [...el.querySelectorAll(".hint:not(.custom)")]
    .find(b => b.dataset.kind !== "path");
  setScope(prefixOf(p.tool, p.command), hints || null, "command");

  // Retyping the command re-derives the scope, unless you picked one yourself.
  cmd.addEventListener("input", () => {
    if (el.dataset.chosen === "1") return;
    setScope(prefixOf(p.tool, cmd.value), null, "command");
  });
  el.querySelectorAll(".hint").forEach(b => b.addEventListener("click", async () => {
    if (b.dataset.custom) {
      const choice = await askUser({
        title: "stop asking about",
        body: "Two ways to say it.<br><br>" +
          "<b>A command shape</b> matches the start of the command, or the whole " +
          "thing when it contains <code>*</code> or <code>?</code>.<br><br>" +
          "<b>A folder</b> matches any command that touches anything inside it, " +
          "whatever the command is and however the path is quoted.",
        buttons: [
          { label: "a command shape", value: "command", style: "go" },
          { label: "a folder", value: "path" }
        ]
      });
      if (choice === null) return;
      const v = await askText(
        choice === "path" ? "which folder" : "which command shape",
        choice === "path"
          ? "Anything under this folder stops asking. Name the narrowest one that covers your work."
          : "Plain text matches the <b>start</b> of the command. " +
            "Add <code>*</code> or <code>?</code> to match against the whole thing.",
        el.dataset.pattern || "");
      if (v === null || !v.trim()) return;
      el.dataset.chosen = "1";
      setScope(v.trim(), b, choice);
      return;
    }
    el.dataset.chosen = "1";
    setScope(b.dataset.v, b, b.dataset.kind);
  }));
  // Through `busyWhile`, so a slow answer shows and cannot be sent twice. Keyed on the request, so the terminal pane's
  // copy is held too.
  el.querySelectorAll(".actions button").forEach(b => b.addEventListener("click", () =>
    oneAtATime("decide:" + p.id, () =>
      busyWhile(b, () => decide(p.id, b.dataset.do, b.dataset.forever === "1"), "sending…"))));
  return el;
}

async function renderPerms() {
  // One queue for every machine, so a request on another one is not missed.
  const [permissions, remote] = await Promise.all([
    // From what the pass holds (js/cards.js), read on a `permission` event.
    // Only a tab opened before the first read asks for itself.
    permsLoaded ? permsLocal : loadPerms(),
    permsLoaded ? remoteLocal : remoteRequests()
  ]);
  const list = permissions.concat(remote).sort((a, b) =>
    (Date.parse(a.requested_at) || 0) - (Date.parse(b.requested_at) || 0));
  const host = document.getElementById("perms-list");

  let panel = host.querySelector(".panel.perms");
  if (!panel) {
    host.innerHTML = `<div class="panel perms"></div>`;
    panel = host.querySelector(".panel.perms");
  }

  const want = new Set(list.map(p => p.id));
  // Drop answered ones.
  panel.querySelectorAll(".perm").forEach(el => {
    if (!want.has(el.dataset.id)) el.remove();
  });
  // Add new ones. Anything already on screen keeps whatever you typed in it.
  const have = new Set([...panel.querySelectorAll(".perm")].map(el => el.dataset.id));
  list.forEach(p => { if (!have.has(p.id)) panel.appendChild(permCard(p)); });

  let empty = panel.querySelector(".empty");
  if (!list.length && !empty) {
    panel.innerHTML = `<div class="empty">no pending permissions</div>`;
  } else if (list.length && empty) {
    empty.remove();
  }

  sizeCommands();

  renderRules();
  renderPermHistory();
}

// Grows every command box to hold its whole command. It can only be measured where it is drawn, so it runs when a card
// is added, the view is shown or the window is resized.
function sizeCommands() {
  if (document.getElementById("perms").hidden) return;
  document.querySelectorAll("#perms-list .cmd.edit").forEach(autosize);
}

// Rotating a phone is a resize, and so is the desk monitor a popped-out window
// gets dragged onto.
addEventListener("resize", sizeCommands);

// Everything already answered, newest first. Auto-approved requests never
// appear in the pending queue, so this is the only place they are visible.
let allHistory = [];

// Permission decisions, which is not the card history in the history view.
async function renderPermHistory() {
  try {
    allHistory = (await api("/v1/permissions/history?limit=300")).permissions || [];
  } catch (e) { return; }
  const auto = allHistory.filter(p => p.decided_by && p.decided_by !== "you").length;
  document.getElementById("hist-count").innerHTML =
    `${allHistory.length}${auto ? ` &middot; ${auto} by rule` : ""}`;
  paintHistory();
}

function paintHistory() {
  const q = (document.getElementById("hist-q").value || "").toLowerCase();
  const only = document.querySelector("#hist-seg .on").dataset.v;
  const byRule = p => p.decided_by && p.decided_by !== "you";
  const list = allHistory.filter(p => {
    if (only === "rule" && !byRule(p)) return false;
    if (only === "you" && byRule(p)) return false;
    if ((only === "approve" || only === "block") && p.decision !== only) return false;
    // The agent is searchable too, so "show me everything the deploy session
    // did" is one filter rather than a scan.
    return !q || (p.tool + " " + p.command + " " + (p.decided_by || "") + " " +
      (p.agent || "")).toLowerCase().includes(q);
  });

  document.getElementById("hist-match").textContent =
    list.length === allHistory.length ? "" : `${list.length} of ${allHistory.length}`;

  sortHistory(list);

  // One line per decision. The command is cut, with the whole thing on hover. A rule name is a link to the rule.
  setHTML(document.getElementById("perm-history-list"), list.length
    ? `<div class="panel">` + list.map(p => `
        <div class="row line">
          <span class="chip ${p.decision === "approve" ? "accent" : "warn"}">${p.decision}</span>
          <span class="stamp">${when(p.decided_at)}</span>
          <span class="asker ell" data-tip="${esc(p.agent || "")}">${esc(p.agent || "?")}</span>
          <span class="tool">${esc(p.tool)}</span>
          <code class="grow ell" data-tip="${esc(p.command)}">${esc(p.command)}</code>
          <span class="by" data-tip="${esc(p.reason || "")}">${p.decided_by === "auto"
            ? `<span class="auto" data-tip="auto mode answered this, nobody was asked">auto</span>`
            : byRule(p)
              ? `rule ${ruleLink(p.decided_by)}`
              : p.rule_created
                ? `you, made rule ${ruleLink(p.rule_created)}`
                : "you"}</span>
        </div>`).join("") + `</div>`
    : `<div class="panel"><div class="empty">${allHistory.length
        ? "nothing matches that filter" : "nothing decided yet"}</div></div>`);
}

// A rule pattern rendered as a link to the rule itself.
function ruleLink(pattern) {
  return `<code class="rulelink" data-tip="go to this rule"
    onclick="event.stopPropagation();gotoRule('${esc(pattern).replace(/'/g, "&#39;")}')"
    >${esc(pattern)}</code>`;
}

// Opens the standing rules, finds the rule and flashes it.
async function gotoRule(pattern) {
  const rules = document.getElementById("rules-d");
  if (rules && !rules.open) rules.open = true;
  const q = document.getElementById("rules-q");
  if (q) { q.value = pattern; paintRules(); }
  // A frame for the list to repaint before hunting for the row.
  setTimeout(() => {
    const row = [...document.querySelectorAll("#rules-list .row.line code")]
      .find(c => c.textContent.trim().replace(/^\u{1F4C1}\s*/u, "") === pattern);
    const target = row && row.closest(".row");
    if (!target) { toast("no rule matches", pattern + " is no longer in the list"); return; }
    target.scrollIntoView({ behavior: "smooth", block: "center" });
    target.classList.remove("flash");
    void target.offsetWidth;
    target.classList.add("flash");
  }, 60);
}

