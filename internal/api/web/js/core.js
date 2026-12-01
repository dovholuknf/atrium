// A phone, in pixels.
//
// THIS NUMBER IS DECLARED TWICE, HERE AND AS `@media (max-width: 480px)`, AND
// THE TWO HAVE TO AGREE. There is no way to have one: a media query cannot
// read a constant and `matchMedia` would put the literal back on this side
// anyway. What can be done is to notice when they drift, so
// `scripts/check-phone.js` reads both out of this file and compares them.
//
// Two of them apart is not a crash. It is a toast cap that applies at a width
// where the layout it was written for has not started yet, which looks like
// nothing at all until somebody counts toasts on a phone.
const PHONE = 480;

// The columns, in the order you should read them: what is blocking an agent
// right now, then what is waiting on you, then what is moving, then what is
// over, then what you put down.
//
// `statuses` is what a column holds. Only `finished` holds more than one, and
// it groups them: done and dead are both over, and separating them across the
// board put two columns of things needing nothing next to each other.
//
// `takes` is the status a card filed into the column by hand lands in, since a
// column holding two statuses has to pick one. `accepts: false` means the
// column is not offered as a destination at all.
//
// `backlog` is the inbox now. It used to be absent from this list, because
// nothing ever created a card in it and an empty column on every screen is a
// column you learn to skip past. Intake creates cards in it: work that is real
// and has no session yet.
//
// It stays hidden while it is empty, which is the same judgement as before
// rather than a reversal of it. Nobody who has not wired up a source should
// have a permanently empty column in front of them.
const COLUMNS = [
  {
    // Last in the DOM, first here, because reading order is what this array
    // decides and an inbox is where you start. See docs/runtime/intake-design.md.
    //
    // `accepts: false` for the usual reason plus one of its own: filing a
    // card back into the inbox would claim it had never been started, and the
    // session it already had would still be running.
    id: "backlog", label: "inbox", statuses: ["backlog"],
    accepts: false, hideWhenEmpty: true,
    why: "Work a source found that nobody has started.\n\n" +
      "There is no runner behind these, so nothing here is costing an agent " +
      "anything. Press start to give one a runner.\n\n" +
      "Hidden until you wire up a source."
  },
  // `accepts: false` keeps these two out of the move-to menu. They are
  // reports, not buckets: a card is in them because an agent said so. Filing
  // one into needs-permission would claim a request that does not exist, and
  // into needs-input would claim an agent is waiting when it is not.
  {
    id: "needs-permission", label: "needs permission", statuses: ["needs-permission"],
    accepts: false,
    why: "An agent is frozen waiting for your answer.\n\n" +
      "There is no timeout and nothing else will answer for it. First column " +
      "because it is the one costing time right now."
  },
  {
    // `ready` rather than `needs input`. The status stored underneath is
    // still `needs-input`, and this is only what it is called.
    //
    // The word comes from the gwt session ledger, which has been in daily use
    // far longer than this board and calls the same moment `done`: the turn
    // ended and it is your move. `done` was not available here, because a
    // board also has to say "this work is finished, stop showing it to me",
    // which is a claim only a human makes and which no ledger tracking
    // sessions has a word for. Two vocabularies for one event is worse than
    // either, so this takes the third word that means what both do.
    id: "needs-input", label: "ready", statuses: ["needs-input"],
    accepts: false,
    why: "The turn ended and it is your move.\n\n" +
      "Nothing here is frozen mid-tool, which is why it sits below " +
      "permissions."
  },
  {
    // The counterpart to `ready`, and the ledger's `thinking`. Kept as
    // `running` because a card here may be running a build or a test rather
    // than a model, and the live activity badge already says `thinking` when
    // that is what it is actually doing.
    id: "running", label: "running", statuses: ["running"],
    why: "Working, or believed to be.\n\n" +
      "With a known process id, atrium asks the operating system every twenty " +
      "seconds, so a card here is alive and its idle time only means it is " +
      "sitting at a prompt.\n\n" +
      "Without one there is nothing to ask, so silence is the only signal. " +
      "Those are marked NO CONTACT and eventually treated as gone, and come " +
      "back the moment the session says anything."
  },
  {
    id: "finished", label: "finished", statuses: ["done", "dead"], takes: "done",
    why: "Over, in two kinds.\n\n" +
      "done: the session ended and its directory is still there, so the " +
      "conversation can be picked back up.\n" +
      "dead: the process AND the directory are gone, so there is nothing to " +
      "come back to.\n\n" +
      "Clear deletes a group and its history."
  },
  {
    id: "paused", label: "paused", statuses: ["paused"], takes: "paused",
    why: "Put down on purpose, to come back to.\n\n" +
      "Requests from a paused session are refused until you resume it, and " +
      "clear never takes one."
  }
];

// THE BOARD'S COLUMNS, which follow the card's state and not its stored status (`boardColumnOf`, js/cardrules.js). `COLUMNS`
// above is still the stored statuses, which the stack's pills, the move-to menu and the reveal use. A board column holds a card
// when `boardColumnOf` says so, and `takes` is the status a card moved into it by hand lands in.
const BOARD_COLUMNS = [
  {
    id: "backlog", label: "inbox", takes: "backlog", accepts: false, hideWhenEmpty: true,
    why: "Work a source found that nobody has started.\n\n" +
      "There is no runner behind these, so nothing here is costing an agent " +
      "anything. Press start to give one a runner.\n\n" +
      "Hidden until you wire up a source."
  },
  {
    id: "needs-you", label: "needs you", accepts: false,
    why: "A live agent is waiting for you, whoever launched it.\n\n" +
      "A permission is first, because that agent is frozen. Then a question, " +
      "then a turn that ended and is your move. Longest wait first.\n\n" +
      "A ready card whose agent is gone is not here: it is done."
  },
  {
    id: "working", label: "working", accepts: false,
    why: "A live agent that is not waiting on you.\n\n" +
      "Mid-turn, or sitting at a prompt with nothing to say. The runner mark " +
      "spins while it works."
  },
  {
    id: "done", label: "done", takes: "done",
    why: "Every card with no agent running: finished, dead, an agent that went " +
      "away, parked, or paused.\n\n" +
      "The state chip on each card says which. Pinned cards come first. Only " +
      "the recent few are drawn here, the rest are one click away in the stack."
  }
];

// What a status is called, as opposed to what it is stored as.
//
// The stored names are the schema's and they are not changing: they are in
// CHECK constraints, in the rules, in the API and in every card's history. This
// is the one place that decides what a human reads, so the column heading, the
// stack chip, the terminal switcher and the card dialog cannot drift apart and
// call one state three things.
const STATUS_LABEL = {
  "needs-input": "ready",
  "needs-permission": "needs permission",
  // Stored as `backlog` since the first migration. Called `offered` because
  // that is what it means now: something found this and nobody has picked it
  // up. Backlog is a word for a list you are behind on, and an inbox nobody
  // has looked at is not the same feeling as one you are behind on.
  "backlog": "offered"
};
const statusLabel = (s) => STATUS_LABEL[s] || s;

// cardTieBreak is in js/cardrules.js.

// Tell extensions to leave the board's text boxes alone.
//
// A password manager or an email alias extension decides what to offer from
// the shape of an input, and a bare text box with no autocomplete hint is the
// shape they guess at. One of them drew a "create a random email that forwards
// to your inbox" card over the terminal's find bar, and the board has fifty
// five text inputs it could do that to.
//
// NONE OF THESE IS A STANDARD. They are the flags the common extensions
// actually read, and an extension is free to ignore all of them, in which case
// it is the place to turn it off. This is the most a page can do.
//
// Stamped in one pass rather than written on fifty five tags, and again on
// focus so a box built by a dialog after load is covered without a mutation
// observer watching the whole document.
const NO_AUTOFILL = {
  autocomplete: "off",
  "data-1p-ignore": "",
  "data-lpignore": "true",
  "data-bwignore": "",
  "data-form-type": "other"
};

function leaveThisAlone(el) {
  if (!el || el.dataset.noFill) return;
  // A password box is the one place an extension is welcome, and the board has
  // none. Guarded anyway so this cannot become the reason one stops working.
  if (el.type === "password") return;
  el.dataset.noFill = "1";
  for (const [k, v] of Object.entries(NO_AUTOFILL)) {
    if (!el.hasAttribute(k)) el.setAttribute(k, v);
  }
}

function stampInputs(root) {
  (root || document).querySelectorAll("input, textarea").forEach(leaveThisAlone);
}

addEventListener("DOMContentLoaded", () => stampInputs());
addEventListener("focusin", e => leaveThisAlone(e.target));

// Is this card's activity describing a process that is no longer there.
//
// Activity is held in memory and outlives the status change that filed the
// card, so a card can sit in `done` carrying a `thinking` from an hour ago. The
// board and the terminal strip both suppressed the live marks for anything
// `done` OR `dead` because of that, and it was too blunt: a session filed done
// and then kept working showed no spinner at all while its terminal scrolled.
//
// `dead` IS the one status that means the process is known to have gone, and
// `done` is not. That distinction is already made where `terminate` is offered,
// for the same reason and in the same words: a card is filed when its work is
// finished and its runner may still be sitting at a prompt.
//
// So the test is the runner rather than the column. Atrium owning a live pty is
// what makes the activity current, because the hooks feeding it belong to that
// process. A card that is over with nothing supervised is the stale case this
// was always guarding against.
//
// Both surfaces read this one function, so they cannot drift into two answers
// about one card.
function staleActivity(t) {
  if (!t) return true;
  if (t.status === "dead") return true;
  if (t.supervised) return false;
  return over(t);
}

const detail = document.getElementById("detail");
let current = null;

// Fits a box to its content: a textarea cannot say "as tall as what is in me",
// so the height is cleared, measured, then set. The CSS cap turns a very long
// command into a scroll rather than a card that runs off the page.
//
// Called after a value is set and on every keystroke, since editing adds and
// removes lines.
function autosize(el) {
  if (!el) return;
  el.style.height = "auto";
  el.style.height = (el.scrollHeight + 2) + "px";
}

// A session that ran out, on a page that never navigates.
//
// The published board asks who you are and that session expires. Every request
// this page makes is a fetch, so the redirect the guard sends a browser is
// never followed by anything: the board simply fills up with failures while
// the answer, a login, is one navigation away.
//
// Sent to renew rather than to sign in. A provider that still knows this
// browser answers without showing anybody anything, so an expiry in the middle
// of a working day costs a page load and no typing. `back` is the page as it
// stands, so a renewal puts somebody back where they were.
//
// ONCE. A board mid-poll has several requests in flight and they all come back
// unauthorized together, and each one would otherwise start its own navigation.
let signingInAgain = false;
function signInAgain() {
  if (signingInAgain) return;
  signingInAgain = true;
  location.assign("/auth/renew?back=" +
    encodeURIComponent(location.pathname + location.search));
}

// A CAP ON HOW MANY BOARD FETCHES ARE IN FLIGHT AT ONCE.
//
// Every request the board makes goes through here, and a flapping room used to
// answer each flap with a whole fresh fan-out of seven-plus fetches, none of
// them bounded. A room that attaches and detaches every few seconds stacked
// those passes until the tab had emptied Chrome's per-tab socket pool, and from
// then on every fetch failed with ERR_INSUFFICIENT_RESOURCES, which fed still
// more retries. Past the cap a call waits its turn rather than opening one more
// socket, so a storm can never exhaust the pool no matter the event rate.
// The browser's six sockets per host less the event stream's: a sixth fetch waits inside the browser, unseen here.
const API_MAX_INFLIGHT = 5;
// Writes hold half the slots at most: the browser also spends a socket per event stream, so reads need the rest.
const API_MAX_WRITES = API_MAX_INFLIGHT / 2;
let apiInflight = 0;
let apiWrites = 0;
const apiQueue = [];
// Reads never take the last slot, so a paste upload is not queued behind reads that each hold one for up to 15s.
const apiFits = (write) => apiInflight < API_MAX_INFLIGHT && (write ? apiWrites < API_MAX_WRITES : apiInflight - apiWrites < API_MAX_INFLIGHT - 1);
function apiTake(write) {
  apiInflight++;
  if (write) apiWrites++;
}
// An upload is a person waiting on it, so it goes at once, over the cap: fetchyield.js frees it a socket.
function apiSlot(path, wait, write, now) {
  if (now || apiFits(write)) { apiTake(write); return Promise.resolve(); }
  return new Promise((res, rej) => {
    let timer = 0;
    const take = () => { clearTimeout(timer); res(); };
    take.write = write;
    take.path = path;
    apiQueue.push(take);
    // Six calls that never answer must not hold every later read in this queue forever.
    if (wait) timer = setTimeout(() => {
      const i = apiQueue.indexOf(take);
      if (i < 0) return;
      apiQueue.splice(i, 1);
      rej(new Error(path + " waited " + wait / 1000 + "s for a free connection"));
    }, wait);
  });
}
function apiRelease(write) {
  apiInflight--;
  if (write) apiWrites--;
  // A write is somebody's click, so it goes ahead of every queued read: a paste sat 32s behind a reattach's reads.
  let i = apiQueue.findIndex(t => t.write && apiFits(true));
  if (i < 0) i = apiQueue.findIndex(t => apiFits(t.write));
  if (i < 0) return;
  const next = apiQueue.splice(i, 1)[0];
  apiTake(next.write);
  next();
}

// How many fetches in a row have failed at the socket, so the refresh loop can
// back off rather than re-firing the same storm into a tab that cannot reach the
// hub. A fetch that resolves at all, even a 500, clears it: the wire is up.
let apiFailStreak = 0;

// ONE SETTINGS READ AT A TIME PER SCOPE.
//
// A load asks `/v1/settings` from the skin, the global auto button, and again
// from each of those when the hub's room list lands, all inside the first
// read's round trip. On a hub that answer costs over 100ms, so four reads were
// four times that. A plain read made while one for the same scope is in flight
// waits for it instead, and each caller gets its own copy of the answer. Only
// the in-flight read is shared, never a finished one, so a read made after a
// save or a reconnect still asks the daemon.
const settingsInflight = new Map();
const api = async (path, opts) => {
  if (path === "/v1/settings" && !opts) {
    const scope = typeof roomNow === "function" ? roomNow() : "";
    let p = settingsInflight.get(scope);
    if (!p) {
      p = apiFetch(path).finally(() => settingsInflight.delete(scope));
      settingsInflight.set(scope, p);
    }
    return structuredClone(await p);
  }
  return apiFetch(path, opts);
};

// A READ THAT DOES NOT ANSWER GIVES ITS SLOT BACK.
//
// After a hub-only restart, the room can sit attached and silent for minutes,
// and the hub holds every proxied read open for as long as that lasts. Each of
// those held a slot above until the room came back, so a board filled the cap
// with them and queued everything behind: the watchdog aborts only what carries
// its signal. Worse, the browser allows six connections per host across every
// tab and popped-out window on it, each event stream takes one, and the held
// reads took the rest, so even `/v1/health`, which the hub answers itself,
// never left the browser. A read is bounded here, whoever made it, and so is its
// wait for a slot. A write is bounded more loosely, since six hung writes held
// every slot and froze the board. An upload is not: it may take as long as it
// takes.
const API_READ_TIMEOUT = 15000;
const API_WRITE_TIMEOUT = 60000;

// ONE HUB-HEALTH GATE FOR EVERY POLLER.
//
// A hub restart used to answer every poller on the board with its own 503: themes,
// settings, harnesses, providers, prs, permissions, rooms, shares, usage, tasks,
// each logging a failure for a thing that was already known. A read that comes
// back 502/503/504 (or never reaches the hub at all) closes this gate, and from
// then on every read waits here instead of asking. One probe of `/v1/health`,
// which the hub answers itself, opens it again. Writes are never held: a person
// who clicked something should see it fail.
let hubGateP = null;
const HUB_GATE_PROBE_MS = 1000;
const hubGateStatus = (s) => s === 502 || s === 503 || s === 504;
// A card's own path answered 503 by a hub is that card's room away, and the hub that answered is up.
const hubGateCard = (path) => /^\/v1\/tasks\/[^/?]+\/./.test(path);
function hubGateTrip() {
  if (hubGateP) return;
  let open;
  hubGateP = new Promise(res => { open = res; });
  (async () => {
    for (;;) {
      await new Promise(res => setTimeout(res, HUB_GATE_PROBE_MS));
      let timer = 0;
      try {
        const ctrl = new AbortController();
        timer = setTimeout(() => ctrl.abort(), 4000);
        const r = await window.fetch("/v1/health", { cache: "no-store", signal: ctrl.signal });
        clearTimeout(timer);
        if (r.ok) break;
      } catch (e) { clearTimeout(timer); }
    }
    hubGateP = null;
    open();
  })();
}

// For a poller that reads with a bare fetch and so cannot go through api(): wait here while the hub is down.
async function hubGateHold() { while (hubGateP) await hubGateP; }

const apiFetch = async (path, opts) => {
  const read = !opts || !opts.method || opts.method === "GET";
  for (;;) {
    if (read) while (hubGateP) await hubGateP;
    await apiSlot(path, read ? API_READ_TIMEOUT : 0, !read, !read && opts.body instanceof FormData);
    // The gate may have closed while this waited for a slot.
    if (!read || !hubGateP) break;
    apiRelease();
  }
  let timer = 0, timedOut = false;
  const limit = read ? API_READ_TIMEOUT : (opts.body instanceof FormData ? 0 : API_WRITE_TIMEOUT);
  if (limit && typeof AbortController !== "undefined") {
    const ctrl = new AbortController();
    const outer = opts && opts.signal;
    if (outer) {
      if (outer.aborted) ctrl.abort();
      else outer.addEventListener("abort", () => ctrl.abort(), { once: true });
    }
    timer = setTimeout(() => { timedOut = true; ctrl.abort(); }, limit);
    opts = Object.assign({}, opts, { signal: ctrl.signal });
  }
  let res;
  try {
    res = await fetch(path, opts);
  } catch (err) {
    clearTimeout(timer);
    // A network or resource error, not an HTTP status. This is where a socket
    // pool run dry shows up, and where an aborted superseded fetch lands too.
    // A read that timed out is the wire failing, not a pass being superseded.
    if (timedOut || !(err && err.name === "AbortError")) apiFailStreak++;
    if (read && !(err && err.name === "AbortError")) hubGateTrip();
    apiRelease(!read);
    throw timedOut ? new Error(path + " did not answer in " + limit / 1000 + "s") : err;
  }
  clearTimeout(timer);
  apiFailStreak = 0;
  if (read && hubGateStatus(res.status) && !hubGateCard(path)) hubGateTrip();
  try {
    return await apiFinish(res);
  } finally {
    apiRelease(!read);
  }
};

const apiFinish = async (res) => {
  if (res.status === 401) signInAgain();
  if (!res.ok && res.status !== 204) {
    // THE BODY, WHATEVER SHAPE IT IS IN.
    //
    // Most of the daemon answers a failure as `{"error": "..."}`, and this read
    // that field and fell back to `res.statusText` when the parse failed. Every
    // refusal written with `http.Error` is a plain sentence, so it failed the
    // parse and arrived here as the word `Forbidden` with the sentence thrown
    // away. `guestHandler` is where that showed: a lent session refusing an
    // upload says what the link is and what it is for, and the board printed
    // "that did not go up: Forbidden".
    let msg = "";
    let body = null;
    try { msg = await res.text(); } catch (e) {}
    try {
      body = JSON.parse(msg);
      msg = body.error || msg;
    } catch (e) {}
    const err = new Error(String(msg).trim() || res.statusText);
    // THE REST OF THE BODY, FOR A REFUSAL THAT HAS SOMEWHERE TO GO.
    //
    // Most failures are a sentence and the sentence is the whole answer. A few
    // carry the fields needed to DO something about them: a refused resume
    // names the card already holding the conversation, so the dialog can offer
    // to attach to it rather than describing that in prose. Throwing only the
    // message threw those away.
    //
    // On the error rather than a second return value, so every existing caller
    // is untouched and the ones that care opt in.
    err.status = res.status;
    if (body && typeof body === "object") err.body = body;
    throw err;
  }
  return res.status === 204 ? null : res.json();
};

// One fetch through the same in-flight cap and failure accounting api() uses,
// for the few callers that CANNOT go through api(). The hub endpoints are the
// case: they are fetched with `plainFetch` on purpose, to skip the room header
// api() would carry, and so they would otherwise open sockets outside the cap.
// A flapping room polls `/_hub/rooms` and `/_hub/inventory`, so a popped-out
// window that never touched the board's own refresh could still drain the pool
// through this door. `read` runs while the slot is still held, so the socket is
// counted until its body is drained, not just until the headers arrive.
async function cappedFetch(fetchFn, path, opts, read) {
  const isRead = !opts || !opts.method || opts.method === "GET";
  for (;;) {
    if (isRead) while (hubGateP) await hubGateP;
    await apiSlot(path, isRead ? API_READ_TIMEOUT : 0, !isRead);
    if (!isRead || !hubGateP) break;
    apiRelease();
  }
  let answered = false;
  try {
    const res = await fetchFn(path, opts);
    answered = true;
    if (isRead && hubGateStatus(res.status)) hubGateTrip();
    const out = read ? await read(res) : res;
    apiFailStreak = 0;
    return out;
  } catch (err) {
    if (!(err && err.name === "AbortError")) {
      apiFailStreak++;
      // A hub that answered 404 ("not a hub" on a plain daemon) is up. Only a read that never got an answer is a reason
      // to hold every poller.
      if (isRead && !answered) hubGateTrip();
    }
    throw err;
  } finally {
    apiRelease(!isRead);
  }
}

const esc = (s) => (s == null ? "" : String(s)).replace(/[&<>"]/g,
  c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));

// A card's disk, as the inventory measured it: "" for nothing measured, then KB, MB or GB.
function diskLabel(n) {
  n = Number(n) || 0;
  if (n <= 0) return "";
  if (n < 1048576) return Math.max(1, Math.round(n / 1024)) + " KB";
  if (n < 1073741824) return (n / 1048576).toFixed(n < 10485760 ? 1 : 0) + " MB";
  return (n / 1073741824).toFixed(1) + " GB";
}

// ── holding a reader's place across a redraw ────────────────────────────────
//
// A newest-first list that redraws on a live event gets its new rows on top, and
// every row below moves down. Holding scrollTop alone still moves what the reader
// was on, so the top visible row is noted by its `data-id` and put back at the
// same offset. Only when the reader has scrolled down: at the top there is
// nothing to hold, and the new rows show. Used by the audit and history panes.
function scrollAnchor(list, rowSel) {
  if (!list || list.scrollTop <= 0) return null;
  const top = list.getBoundingClientRect().top;
  for (const row of list.querySelectorAll(rowSel)) {
    const r = row.getBoundingClientRect();
    if (r.bottom > top) return { id: row.dataset.id, offset: r.top - top, scrollTop: list.scrollTop };
  }
  return null;
}

// A row that is gone from the redraw, or a list with no ids, keeps the old
// scrollTop instead.
function restoreScrollAnchor(list, rowSel, a) {
  if (!a) return;
  const row = a.id ? list.querySelector(rowSel + '[data-id="' + CSS.escape(a.id) + '"]') : null;
  if (!row) { list.scrollTop = a.scrollTop; return; }
  const top = list.getBoundingClientRect().top;
  list.scrollTop += (row.getBoundingClientRect().top - top) - a.offset;
}

// ── the atrium mark ─────────────────────────────────────────────────────────
//
// An A for atrium: two legs and a crossbar. It is drawn rather than fetched,
// so there is no image file anywhere and nothing to load before it appears.
//
// ONE DRAWING, TWO PLACES. The tab wears it and every desktop notification
// wears it. A second copy of these dozen lines is how the two end up nearly
// the same, which reads worse than either being wrong: a mark that shifts
// between the tab and the notification looks like a rendering fault.
//
// The coordinates are written for a 128 box and scaled, because a notification
// wants a large mark and a tab wants a small one. The line width scales with
// them, which is the reason to scale at all: a 12px stroke on a 16px icon is a
// smear.
function drawAtriumA(g, size) {
  const s = size / 128;
  const grad = g.createLinearGradient(24 * s, 96 * s, 104 * s, 32 * s);
  grad.addColorStop(0, "#00E3B0");
  grad.addColorStop(1, "#28C2FF");
  g.strokeStyle = grad;
  g.lineWidth = 12 * s;
  g.lineCap = "round";
  g.lineJoin = "round";
  g.beginPath();
  g.moveTo(30 * s, 100 * s);
  g.lineTo(64 * s, 28 * s);
  g.lineTo(98 * s, 100 * s);
  g.moveTo(44 * s, 72 * s);
  g.lineTo(84 * s, 72 * s);
  g.stroke();
}

// The mark on its own navy field, as a PNG data URL.
//
// The field is part of the mark. A tab strip is somebody else's background,
// and the gradient on whatever white or grey a browser is using that day is a
// shape with no weight to it.
function atriumMarkURL(size) {
  const c = document.createElement("canvas");
  c.width = c.height = size;
  const g = c.getContext("2d");
  g.fillStyle = "#0B1B2E";
  g.fillRect(0, 0, size, size);
  drawAtriumA(g, size);
  return c.toDataURL("image/png");
}

// ONE REQUEST PER PRESS, AND THE PRESS SHOWS.
//
// Every button that fires a request goes through here. The moment it is
// pressed it wears a spinner and a working label, and it and the other actions
// in its row are disabled until the request answers.
// A second press, a second Enter, or a second call from code while the first is
// in flight is refused here, not left for the daemon to reject: the resume
// dialog took two clicks on a `launch` that showed nothing, and the second one
// raised an error on a card the first had already started.
//
// `work` answers or throws. A throw re-enables everything and says why: inside
// a dialog, as a line in that dialog, so the failure is not a modal stacked on
// the modal that raised it and the form is still there to correct; anywhere
// else, as a `tellUser`. Callers that already report their own failures catch
// them and never throw, and lose nothing.
//
// `btn` is the element or its id. A missing button runs `work` unguarded, so a
// caller reached from somewhere the button is not drawn still works. Answers
// what `work` answered, or undefined when refused or failed.
async function busyWhile(btn, work, label) {
  if (typeof btn === "string") btn = document.getElementById(btn);
  if (!btn) return work();
  return busyNow(btn, work, label);
}

// The same guard for a request with no button left to wear it: a card menu
// entry that closed its menu, or a confirmation that answered and went away.
// Keyed by what the request is about, `kill:<card id>` say, so a second
// `terminate` on the same card while the first is still asking or posting is
// refused, and one on another card is not.
const busyKeys = new Set();
async function oneAtATime(key, work) {
  if (busyKeys.has(key)) return undefined;
  busyKeys.add(key);
  try {
    return await work();
  } finally {
    busyKeys.delete(key);
  }
}

async function busyNow(btn, work, label) {
  if (btn.dataset.busy) return undefined;
  // The row of actions the button sits in, which is where its siblings are: a
  // dialog's footer or toolbar, or a card's `.actions`. The whole dialog only
  // when the button is in none, so a message sent from the card dialog does
  // not grey out every control on the card.
  const scope = btn.closest(".dlg-foot, .toolbar, .actions") || btn.closest("dialog");
  const held = scope
    ? [...scope.querySelectorAll("button")].filter(b =>
      b !== btn && !b.disabled && !b.closest(".dlg-head"))
    : [];
  // The reason is put before the footer, outside `scope`, so the last press's line is looked for in the whole dialog.
  // Left there, a second press stacked a second copy of the same sentence.
  const dlgNow = btn.closest("dialog");
  (dlgNow || scope || btn.parentElement).querySelectorAll(".busy-why").forEach(x => x.remove());
  const was = { html: btn.innerHTML, disabled: btn.disabled, width: btn.style.minWidth };
  btn.style.minWidth = btn.offsetWidth ? btn.offsetWidth + "px" : was.width;
  btn.dataset.busy = "1";
  btn.setAttribute("aria-busy", "true");
  btn.disabled = true;
  btn.innerHTML = "<span class=\"busy-spin\" aria-hidden=\"true\"></span>" + esc(label || "working…");
  held.forEach(b => { b.disabled = true; });
  const done = () => {
    delete btn.dataset.busy;
    btn.removeAttribute("aria-busy");
    btn.innerHTML = was.html;
    btn.disabled = was.disabled;
    btn.style.minWidth = was.width;
    held.forEach(b => { b.disabled = false; });
  };
  try {
    const out = await work();
    done();
    return out;
  } catch (e) {
    done();
    const msg = (e && e.message) || String(e);
    const dlg = btn.closest("dialog");
    if (dlg && dlg.open) {
      const line = document.createElement("p");
      line.className = "busy-why";
      line.setAttribute("role", "alert");
      line.textContent = msg;
      (btn.parentElement || dlg).insertAdjacentElement("beforebegin", line);
      // Gone when the dialog closes, so the next open does not wear the last failure.
      dlg.addEventListener("close", () => line.remove(), { once: true });
    } else if (typeof tellUser === "function") {
      tellText("that did not work", msg);
    }
    return undefined;
  }
}

