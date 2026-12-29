// The card map: one copy of the cards, which every view paints from. The list is fetched at load, on a resync, and at
// most once every few seconds on a task event without a whole row. Rows are handed out as shallow copies, because a
// view decorates what it is given.
let cardRows = new Map();
let cardsLoaded = false;
// When the list was last read whole, so a task event can tell how long ago
// the last pull was. See `tasksSoon`.
let cardsReadAt = 0;

// One read at a time, because a view drawn at boot and the first pass both want the list.
let cardsLoading = null;
// A pin the board has drawn and the room has not confirmed yet: id -> wanted value. A list read that began before the
// PATCH landed carries the old value and would flip the star back off.
const pinHeld = new Map();
// A card the board has terminated and the room has not confirmed yet, drawn dead so it leaves its column at once.
const killHeld = new Set();
// A board link an agent wrote as the loopback address opens nowhere but the agent's own machine, so the ask shows the
// origin this board was reached on.
function ownOriginLinks(t) {
  if (!t || typeof location === "undefined" || !location.origin || location.origin === "null") return t;
  const re = /https?:\/\/(?:127\.0\.0\.1|localhost|\[::1\])(?::\d+)?(?=\/|$|[\s)\]>"'])/gi;
  if (typeof t.ask === "string") t.ask = t.ask.replace(re, location.origin);
  if (t.seen && Array.isArray(t.seen.open_questions)) t.seen.open_questions = t.seen.open_questions.map(q => typeof q === "string" ? q.replace(re, location.origin) : q);
  return t;
}
function loadCards(signal) {
  if (cardsLoading) return cardsLoading;
  cardsLoading = (async () => {
    const { tasks } = await api("/v1/tasks", { signal });
    const next = new Map();
    (tasks || []).forEach(t => { if (t && t.id) next.set(t.id, ownOriginLinks(t)); });
    pinHeld.forEach((on, id) => { if (next.has(id)) next.set(id, Object.assign({}, next.get(id), { pinned: on })); });
    killHeld.forEach(id => { if (next.has(id)) next.set(id, Object.assign({}, next.get(id), { status: "dead" })); });
    if (cardsLoaded) next.forEach((t, id) => cleanupWhenDone(cardRows.get(id), t));
    cardRows = next;
    cardsLoaded = true;
    cardsReadAt = Date.now();
  })().finally(() => { cardsLoading = null; });
  return cardsLoading;
}

function cardList() {
  return Array.from(cardRows.values(), t => Object.assign({}, t));
}
// What the views DRAW: every card but a hidden minion. `cardList` keeps all of them, for the waiting list and the alerts.
function shownCards(list) { return (list || cardList()).filter(t => !cardHidden(t)); }

// A `task` event that carries the whole `/v1/tasks` row, marked `row: 1`. Every decoration on a row is omitempty, so a
// partial row over a whole one would drop them. Without the marker an event is a reason to read again.
function cardRowComplete(d) {
  return !!(d && d.row === 1 && d.id);
}

function upsertCard(row) {
  cleanupWhenDone(cardRows.get(row.id), row);
  if (killHeld.has(row.id)) row = Object.assign({}, row, { status: "dead" });
  cardRows.set(row.id, ownOriginLinks(row));
}

function dropCard(id) {
  return cardRows.delete(id);
}

// Records a launch's answer at once. The daemon's own `task` event is coalesced and comes later, and until then a
// repaint from the cache would see an unsupervised card and tear down the pane just opened. Merged under the cached id,
// because the answer comes back bare and the merged view keys by `room~id`. A card the cache has never seen is left for
// the list, or it would be drawn twice.
function cardLaunched(row) {
  if (!row || !row.id) return;
  const key = Array.from(cardRows.keys()).find(k => bareId(k) === bareId(row.id));
  if (!key) return;
  cardRows.set(key, Object.assign({}, cardRows.get(key), row, { id: key }));
}

// What is waiting on you, worked out from the cards. The same filter as `st.Waiting()` in internal/store/tasks.go: a
// waiting column, a wire name, not archived, oldest first. A card from a room that is not answering is left out.
function waitingRow(t) {
  return cardWaiting(t) &&
    !!t.wire_name && !t.archived_at && !t.offline;
}
// What the ready alert watches: every card at rest with a runner there, including an agent-launched one that ended its
// turn. Whether a card with a running child is done is the caller's (`hasRunningChild`).
function cardsReady(list) {
  return (list || cardList()).filter(t => waitingRow(t) && (!isMinion(t) || cardHasOpenQuestion(t)))
    .sort((a, b) => String(a.waiting_since || "").localeCompare(String(b.waiting_since || "")));
}
// A card that launched another still running is not waiting on the human, whatever its own status says. The ready
// alert reads this to hold back until the last child ends. Matched on the bare id, as the board does everywhere.
function hasRunningChild(t, all) {
  const me = bareId(t.task_id || t.id);
  return (all || []).some(c => (c.spawned_by_id || c.spawned_by) && c.status === "running" && !c.archived_at &&
    (c.spawned_by_id && bareId(c.spawned_by_id) === me ||
      (l => !!l && bareId(l.id) === me)(launcherOf(c, all))));
}
function cardsWaiting() {
  return cardList().filter(waitingRow)
    .sort((a, b) => String(a.waiting_since || "").localeCompare(String(b.waiting_since || "")));
}

// The permission queue, held the same way. Fetched at load, on a `permission` event and on a resync, and read from here
// by everything that draws it.
let permsLocal = [];
let permsLoaded = false;
async function loadPerms(signal) {
  permsLocal = (await api("/v1/permissions", { signal })).permissions || [];
  permsLoaded = true;
  return permsLocal;
}
// Every room's waiting requests, read with the local queue. See `remoteRequests`.
let remoteLocal = [];

// What a view paints from. The list is read first when it never has been, and a read that fails throws.
async function boardCards(signal) {
  if (!cardsLoaded) await loadCards(signal);
  return cardList();
}
