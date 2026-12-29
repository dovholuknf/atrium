// A phone, in pixels. Declared here and as `@media (max-width: 480px)`, because a media query cannot read a constant.
// `scripts/check-phone.js` checks that the two agree.
const PHONE = 480;

// The columns, in reading order. `statuses` is what a column holds. `takes` is the status a card filed there by hand
// gets. `accepts: false` means the column is not offered as a destination. `backlog` is the inbox, and stays hidden
// while it is empty.
const COLUMNS = [
  {
    // First, because an inbox is where you start. See docs/runtime/intake-design.md. `accepts: false`, because filing a
    // card back here would claim it was never started.
    id: "backlog", label: "inbox", statuses: ["backlog"],
    accepts: false, hideWhenEmpty: true,
    why: "Work a source found that nobody has started.\n\n" +
      "There is no runner behind these, so nothing here is costing an agent " +
      "anything. Press start to give one a runner.\n\n" +
      "Hidden until you wire up a source."
  },
  // `accepts: false` keeps these two out of the move-to menu, because a card is in them only when an agent said so.
  {
    id: "needs-permission", label: "needs permission", statuses: ["needs-permission"],
    accepts: false,
    why: "An agent is frozen waiting for your answer.\n\n" +
      "There is no timeout and nothing else will answer for it. First column " +
      "because it is the one costing time right now."
  },
  {
    // Called `ready`, stored as `needs-input`. Not `done`, which is a claim only a human makes.
    id: "needs-input", label: "ready", statuses: ["needs-input"],
    accepts: false,
    why: "The turn ended and it is your move.\n\n" +
      "Nothing here is frozen mid-tool, which is why it sits below " +
      "permissions."
  },
  {
    // The counterpart to `ready`. `running` and not `thinking`, because a card may be running a build or a test.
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

// The board's columns, which follow the card's state (`boardColumnOf`, js/cardrules.js). `COLUMNS` above is the stored
// statuses, for the stack's pills, the move-to menu and the reveal. `takes` is the status a card moved here by hand
// gets.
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

// What a status is called, as opposed to how it is stored. The one place that decides what a human reads.
const STATUS_LABEL = {
  "needs-input": "ready",
  "needs-permission": "needs permission",
  // Stored as `backlog`, called `offered`: something found this and nobody has picked it up.
  "backlog": "offered"
};
const statusLabel = (s) => STATUS_LABEL[s] || s;

// cardTieBreak is in js/cardrules.js.

// Tells extensions to leave the board's text boxes alone. These are not standards, only the flags the common extensions
// read. Stamped in one pass, and again on focus for a box a dialog builds later.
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

// Whether this card's activity describes a process that is no longer there. Activity is held in memory and outlives the
// status change. The test is the runner and not the column, because a card filed done may still have a live one.

const detail = document.getElementById("detail");
let current = null;

// Fits a textarea to its content. The CSS cap turns a very long command into a scroll. Called after a value is set and
// on every keystroke.
function autosize(el) {
  if (!el) return;
  el.style.height = "auto";
  el.style.height = (el.scrollHeight + 2) + "px";
}

// A session that ran out, on a page that never navigates. A fetch does not follow the redirect to the login, so the
// page goes there itself, once, however many requests come back unauthorized together. `back` returns to the page as it
// stands.
let signingInAgain = false;
function signInAgain() {
  if (signingInAgain) return;
  signingInAgain = true;
  location.assign("/auth/renew?back=" +
    encodeURIComponent(location.pathname + location.search));
}

// A cap on how many board fetches are in flight at once, because a flapping room stacks whole refresh passes until the
// tab runs out of sockets.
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

// How many fetches in a row have failed at the socket, so the refresh loop can back off. Any answer, even a 500, clears
// it.
let apiFailStreak = 0;

// One settings read at a time per scope. A read made while one is in flight shares its answer, each caller with its own
// copy. A finished read is never shared, so a read after a save asks the daemon.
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

// A read that does not answer gives its slot back. The hub holds a proxied read for as long as its room is silent, and
// the browser allows six connections per host. A write is bounded more loosely, and an upload is not bounded.
const API_READ_TIMEOUT = 15000;
const API_WRITE_TIMEOUT = 60000;

// One hub-health gate for every poller. A read that comes back 502/503/504, or never reaches the hub, closes it, and
// later reads wait. One probe of `/v1/health` opens it again. Writes are never held, because a person who clicked
// should see it fail.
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
    // A network error and not an HTTP status. An aborted superseded fetch lands here too, but a read that timed out
    // counts as the wire failing.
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
    // The body, whatever shape it is in: `{"error": "..."}`, or the plain sentence `http.Error` writes.
    let msg = "";
    let body = null;
    try { msg = await res.text(); } catch (e) {}
    try {
      body = JSON.parse(msg);
      msg = body.error || msg;
    } catch (e) {}
    const err = new Error(String(msg).trim() || res.statusText);
    // The rest of the body, for a refusal with the fields to do something about it. A refused resume names the card
    // holding the conversation.
    err.status = res.status;
    if (body && typeof body === "object") err.body = body;
    throw err;
  }
  return res.status === 204 ? null : res.json();
};

// One fetch through the same cap and failure accounting as api(), for callers that must skip the room header api()
// carries, such as the hub endpoints.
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

// A card's disk, as the inventory measured it: "" for nothing measured, then KB, MB or GB.
function diskLabel(n) {
  n = Number(n) || 0;
  if (n <= 0) return "";
  if (n < 1048576) return Math.max(1, Math.round(n / 1024)) + " KB";
  if (n < 1073741824) return (n / 1048576).toFixed(n < 10485760 ? 1 : 0) + " MB";
  return (n / 1073741824).toFixed(1) + " GB";
}

// Holds a reader's place across a redraw of a newest-first list: a row is found again and put back at the same offset.
// Only when the reader has scrolled down. Used by the audit and history panes.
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

// The atrium mark, an A drawn as two legs and a crossbar, so there is no image file to fetch.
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

// The mark on its own navy field, as a PNG data URL, because a tab strip can be any colour.
function atriumMarkURL(size) {
  const c = document.createElement("canvas");
  c.width = c.height = size;
  const g = c.getContext("2d");
  g.fillStyle = "#0B1B2E";
  g.fillRect(0, 0, size, size);
  drawAtriumA(g, size);
  return c.toDataURL("image/png");
}

// One request per press, and the press shows: a spinner and a working label, with the row's other actions disabled
// until it answers. A second call while the first is in flight is refused. `work` answers or throws, and a throw is
// shown in the dialog it came from, else as a `tellUser`. `btn` is the element or its id.
async function busyWhile(btn, work, label) {
  if (typeof btn === "string") btn = document.getElementById(btn);
  if (!btn) return work();
  return busyNow(btn, work, label);
}

// The same guard for a request with no button left to wear it. Keyed by what the request is about, such as `kill:<card
// id>`.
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
  // The row of actions the button sits in: a dialog's footer or toolbar, or a card's `.actions`. The whole dialog only
  // when the button is in none.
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

