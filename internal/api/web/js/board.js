// Being a guest. A lent session serves this same file, with only one card's routes allowed (`overlay_guest.go`), so the
// page has to know it is one.
let guestWord = "";
function isGuest() { return guestWord !== ""; }

// The daemon's sentence when this page is a guest, else the empty string. Held, because boot and every affordance that
// posts a file both ask.
let guestKnown = Promise.resolve("");

// `fetch` and not `api`, because the status is the question, and a network failure must not put a board into guest
// mode.
async function askIfGuest() {
  try {
    const res = await fetch("/v1/tasks", { cache: "no-store" });
    if (res.status !== 403) return "";
    return (await res.text()).trim() || "this link is one terminal.";
  } catch (e) { return ""; }
}

// Painting without repainting: replace a chunk of the page without destroying what did not change. `innerHTML = html`
// loses the selection, the scroll, the focus and the hover on every poll.
function selectionTouches(el) {
  if (!el) return false;
  const sel = window.getSelection();
  if (!sel || !sel.rangeCount || sel.isCollapsed) return false;
  return el.contains(sel.anchorNode) || el.contains(sel.focusNode);
}

function setHTML(el, html) {
  if (!el) return false;
  // The string this element was last painted from. `el.innerHTML` is a fresh serialization and never matches.
  if (el.__paintedFrom === html && el.__paintedKids === el.childNodes.length) return false;

  // An element of the same tag, not a `<template>`, because the parser drops rows outside a table and options outside a
  // select.
  const shadow = document.createElement(el.tagName);
  shadow.innerHTML = html;
  const changed = morphChildren(el, shadow);
  el.__paintedFrom = html;
  el.__paintedKids = el.childNodes.length;
  return changed;
}

// Reconcile one element's children against a freshly parsed copy. Children are matched by key, so a row that is still
// there keeps its node wherever it moved, and only what differs inside is patched.
function morphChildren(parent, source) {
  let changed = false;

  // The keyed children already on the page, so a row that MOVED is found and
  // re-used rather than rebuilt wherever it landed.
  const keyed = new Map();
  for (let n = parent.firstChild; n; n = n.nextSibling) {
    const k = morphKey(n);
    if (k && !keyed.has(k)) keyed.set(k, n);
  }

  // A re-inserted node restarts its animations and loses its hover, so rows already in order (the longest increasing
  // run) stay and only the rest move.
  const stay = keptInOrder(parent, source, keyed);
  const claimed = new Set();

  // `cursor` is where the next child belongs. Everything before it is done.
  let cursor = parent.firstChild;
  let want = source.firstChild;
  while (want) {
    // Read now: placing `want` moves it out of `source` and loses its sibling.
    const after = want.nextSibling;
    const k = morphKey(want);

    let mine = null;
    if (k) {
      mine = keyed.get(k) || null;
      if (mine) keyed.delete(k);
    } else if (cursor && !morphKey(cursor) &&
        cursor.nodeType === want.nodeType && cursor.nodeName === want.nodeName) {
      // Unkeyed markup, such as a heading or a run of text, matches by position and shape.
      mine = cursor;
    }

    // The key came back on a different kind of node, which is a replacement. Handled here, because `morphNode` would
    // remove the node the cursor is on.
    if (mine && (mine.nodeType !== want.nodeType || mine.nodeName !== want.nodeName)) {
      if (mine === cursor) cursor = cursor.nextSibling;
      parent.removeChild(mine);
      mine = null;
    }

    if (mine) {
      claimed.add(mine);
      if (mine !== cursor) {
        // Nodes between the cursor and a node that stays are keyed ones moving elsewhere or going stale: stepped over.
        if (stay.has(mine) && onlyKeyedBetween(cursor, mine)) cursor = mine;
        else { parent.insertBefore(mine, cursor); changed = true; }
      }
      if (morphNode(mine, want)) changed = true;
      if (mine === cursor) cursor = mine.nextSibling;
    } else {
      // New. Adopted from the parsed copy rather than cloned, since the copy
      // is thrown away either way.
      claimed.add(want);
      parent.insertBefore(want, cursor);
      changed = true;
    }
    want = after;
  }

  // Whatever was never claimed is gone.
  for (let n = parent.firstChild; n;) {
    const next = n.nextSibling;
    if (!claimed.has(n)) { parent.removeChild(n); changed = true; }
    n = next;
  }
  return changed;
}

// The keyed children already on the page that can stay where they are: of those the new markup still wants, the
// longest run whose old positions already run in the wanted order.
function keptInOrder(parent, source, keyed) {
  const at = new Map();
  let i = 0;
  for (let n = parent.firstChild; n; n = n.nextSibling) at.set(n, i++);
  const seen = new Set();
  const nodes = [];
  for (let w = source.firstChild; w; w = w.nextSibling) {
    const k = morphKey(w);
    const n = k && !seen.has(k) ? keyed.get(k) : null;
    if (!n) continue;
    seen.add(k);
    nodes.push(n);
  }
  const tails = [], prev = new Array(nodes.length).fill(-1);
  for (let j = 0; j < nodes.length; j++) {
    const v = at.get(nodes[j]);
    let lo = 0, hi = tails.length;
    while (lo < hi) { const mid = (lo + hi) >> 1; if (at.get(nodes[tails[mid]]) < v) lo = mid + 1; else hi = mid; }
    if (lo > 0) prev[j] = tails[lo - 1];
    tails[lo] = j;
  }
  const out = new Set();
  for (let j = tails.length ? tails[tails.length - 1] : -1; j >= 0; j = prev[j]) out.add(nodes[j]);
  return out;
}

// Whitespace between rows is unkeyed too and is drawn again whenever it is skipped, which costs nothing to see.
function onlyKeyedBetween(from, to) {
  for (let n = from; n && n !== to; n = n.nextSibling) {
    if (!morphKey(n) && !(n.nodeType === 3 && !n.nodeValue.trim())) return false;
  }
  return !!from;
}

// What makes two nodes the same node across a repaint. `data-id` is the card, and the rest are the containers a card
// sits in.
function morphKey(node) {
  if (!node || node.nodeType !== 1) return "";
  const d = node.dataset;
  if (!d) return "";
  if (d.morphKey !== undefined) return "m:" + d.morphKey;
  if (d.id !== undefined) return "i:" + d.id;
  if (d.column !== undefined) return "c:" + d.column;
  if (d.path !== undefined) return "p:" + d.path;
  if (d.status !== undefined) return "s:" + d.status;
  return "";
}

// One node against its new version, of the same kind. `morphChildren` guarantees that.
function morphNode(mine, want) {
  // Text and comments. Written only when the text differs, which is what keeps
  // a selection alive over a card whose age is ticking two chips away.
  if (mine.nodeType !== 1) {
    if (mine.nodeValue === want.nodeValue) return false;
    mine.nodeValue = want.nodeValue;
    return true;
  }
  let changed = morphAttrs(mine, want);
  // A subtree handed to something else, such as a terminal, is not the board's to reconcile. Its attributes still sync.
  if (mine.hasAttribute("data-morph-keep")) return changed;
  if (morphChildren(mine, want)) changed = true;
  return changed;
}

// Attributes and not properties, on purpose, so a field somebody has typed in keeps what they typed.
function morphAttrs(mine, want) {
  let changed = false;
  const wanted = want.attributes;
  for (let i = 0; i < wanted.length; i++) {
    const a = wanted[i];
    // dk is put on a row by the page after it is drawn, so a redraw keeps them rather than strip and re-add them
    if (a.name === "class") {
      const has = e => (e.getAttribute("class") || "").split(/\s+/), mineC = has(mine), wantC = has(want);
      const keep = ["dk"].filter(t => mineC.includes(t) && !wantC.includes(t));
      const v = keep.length ? (a.value + " " + keep.join(" ")).trim() : a.value;
      if (mine.getAttribute("class") !== v) { mine.setAttribute("class", v); changed = true; }
      continue;
    }
    if (mine.getAttribute(a.name) === a.value) continue;
    mine.setAttribute(a.name, a.value);
    changed = true;
  }
  const have = mine.attributes;
  // Backwards, since removing shortens the live collection underneath us.
  for (let i = have.length - 1; i >= 0; i--) {
    const name = have[i].name;
    if (want.hasAttribute(name)) continue;
    mine.removeAttribute(name);
    changed = true;
  }
  return changed;
}

// `scrollParent` lived here. scripts/test-morph.js reads the reconciler up to this line.

function ago(secs) {
  if (secs == null) return "";
  secs = Math.floor(secs);
  if (secs < 60) return secs + "s";
  // Compound d/h/m so "2h" doesn't hide the minutes -- 90061s -> "1d1h1m".
  // Zero units drop out; at least one of h/m is always present for secs >= 60.
  const d = Math.floor(secs / 86400);
  const h = Math.floor((secs % 86400) / 3600);
  const m = Math.floor((secs % 3600) / 60);
  // Two digits on everything but the leading unit, so a column of these lines up. Past a day the minutes are noise.
  const pad = n => String(n).padStart(2, "0");
  if (d) return d + "d" + (h ? pad(h) + "h" : "");
  if (h) return h + "h" + pad(m) + "m";
  return m + "m";
}

// Seconds since a timestamp the server sent, for the ages the server did not
// pre-compute into a field.
function sinceSecs(iso) {
  const t = new Date(iso);
  if (isNaN(t)) return null;
  return Math.max(0, (Date.now() - t.getTime()) / 1000);
}

// When a session was first seen, as a date, because a duration does not say which day it started.
function firstSeen(iso) {
  if (!iso) return "";
  const t = new Date(iso);
  if (isNaN(t)) return "";
  const now = new Date();
  const sameDay = t.toDateString() === now.toDateString();
  const pad = n => String(n).padStart(2, "0");
  // Seconds, because the stack is ordered by this and two rows a few seconds apart would look unsorted. Dropped for
  // anything older than today.
  const clock = `${pad(t.getHours())}:${pad(t.getMinutes())}:${pad(t.getSeconds())}`;
  if (sameDay) return `today ${clock}`;

  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (t.toDateString() === yesterday.toDateString()) return `yesterday ${clock}`;

  const short = `${pad(t.getHours())}:${pad(t.getMinutes())}`;

  const MONTHS = ["jan", "feb", "mar", "apr", "may", "jun",
                  "jul", "aug", "sep", "oct", "nov", "dec"];
  const date = `${MONTHS[t.getMonth()]} ${t.getDate()}`;
  // The year only when it is not this one, since it is noise the rest of the
  // time and this board is mostly looking at the last few days.
  return t.getFullYear() === now.getFullYear()
    ? `${date} ${short}`
    : `${date} ${t.getFullYear()}`;
}

const isWaiting = cardWaiting;

const VIEWS = ["board", "stack", "perms", "runners", "terms", "queue", "chat", "history", "usage", "audit", "chatter", "pulls", "hubrepos", "backlog", "items", "caps", "ciloop"];

// Back and forward, over the board's own moves. Each view and each attached terminal is a history entry.
let navApplying = false;

function navState() {
  const r = routeNow();
  return {
    atrium: true,
    view: r.view,
    sub: r.sub,
    reqTab: r.tab,
    req: r.req,
    card: termTask ? termTask.id : "",
    // The item whose page is open on the items tab, so back closes the page rather than leaving the tab.
    item: typeof itemsOpenId === "function" && isViewing("items") ? itemsOpenId() : ""
  };
}

// Pushed only when something changed, or every repaint would stack an entry.
function navPush() {
  if (termOnly() || navApplying) return;
  const now = navState();
  const was = history.state;
  if (was && was.atrium && routeHash(routeOfState(was)) === routeHash(routeOfState(now)) && was.card === now.card && (was.item || "") === now.item) return;
  // The FIRST entry is replaced rather than pushed, or the first press of back
  // leaves the board for whatever was open in this tab before it.
  if (was && was.atrium) history.pushState(now, "", routeURL(now));
  else history.replaceState(now, "", routeURL(now));
  routeRecord(now);
}

// What the board settled on by itself, such as the first request picked once the list arrived. It rewrites the entry
// rather than adding one, so back does not step through things nobody did.
function navReplace() {
  if (termOnly() || navApplying || !history.state || !history.state.atrium) return;
  const now = navState();
  // The file drawer's place on this entry (js/notes-files.js), which Back and Forward return to.
  if (history.state.files) now.files = history.state.files;
  history.replaceState(now, "", routeURL(now));
  routeRecord(now);
}

// Going back is not a new move. `navApplying` stops `switchView` and `attachTask` recording it.
addEventListener("popstate", async (e) => {
  const s = e.state;
  // Not one of atrium's entries, or a solo window, which has none.
  if (!s || !s.atrium || termOnly()) return;
  routeRecord(s);
  const settled = routeApply(routeOfState(s));
  navApplying = true;
  try {
    if (s.view === "items" && typeof itemsShow === "function" && (s.item || "") !== itemsOpenId()) itemsShow(s.item || null, true);
    if (s.view === "terms" && s.card && (!termTask || termTask.id !== s.card)) {
      await attachTask(s.card);
    }
  } finally {
    navApplying = false;
  }
  await settled;
});

function switchView(name) {
  if (viewOff(name)) name = "terms";
  // A popped-out window is one terminal and has no tabs to come back by, so any indirect way to another view stops
  // here.
  if (termOnly() && name !== "terms") return;
  if (name !== "terms" && typeof lrLeave === "function") lrLeave("tab");
  document.querySelectorAll(".tab[data-view]").forEach(t => t.classList.toggle("on", t.dataset.view === name));
  VIEWS.forEach(v => document.getElementById(v).hidden = v !== name);
  // The session list is lent to the chat view while it is open. See js/chat.js.
  if (typeof chatView === "function") chatView(name === "chat");
  // The board's toolbar is a sibling of the board rather than a child, so that
  // redrawing the columns does not take the control you just clicked with it.
  document.getElementById("board-bar").hidden = name !== "board";
  document.getElementById("board-count").hidden = name !== "board";
  // The filter drawer starts shut on every tab and every switch. See js/filter-drawer.js.
  fdReset();
  // Painted on the way in, because the pills may never have been drawn.
  if (name === "board") { paintBoardShow(); paintBoardSort(); }
  // Fetched when you go there and not on every poll, because its table only grows.
  if (name === "history") renderHistory(false);
  // Read when you go there, like history. It is kept current by `usage` events
  // while it is open. See js/usage-charts.js.
  if (name === "usage" && typeof loadUsageTab === "function") loadUsageTab();
  // A command box built while this view was hidden measured as zero, so it is sized on the way in.
  if (name === "perms") sizeCommands();
  // Anything measured while this view was hidden came out as zero, so the bridge is placed on the way in.
  if (name === "terms") requestAnimationFrame(placeTabBridge);
  if (name === "terms" && typeof lrReturn === "function") requestAnimationFrame(() => lrReturn("tab"));
  placeToasts();
  // Which card this window is reading just changed if the terminals view came or went.
  sayWhetherFocused();
  // Fetched on the way in, like history. It also refreshes on an `audit` delta and on stream reconnect. See
  // js/audit.js.
  if (name === "audit" && typeof loadAudit === "function") loadAudit();
  // Read on the way in and on `more`, never polled and not live. See js/chatter.js.
  if (name === "chatter" && typeof loadChatter === "function") loadChatter(false);
  // Read once. The rows are kept current by `pr` events and by the stream reopening. See js/pulls.js.
  if (name === "pulls" && typeof loadPulls === "function" && !pulls.loaded) loadPulls();
  // Read when you go there, and on its refresh button. No stream event. See js/hubrepos.js.
  if (name === "hubrepos" && typeof loadHubRepos === "function") loadHubRepos();
  // Read on the way in, and again on a `backlog` or `report` event. See js/backlog.js.
  if (name === "backlog" && typeof loadBacklog === "function") loadBacklog();
  // Read on the way in, and every 3s while a probe is running. See js/caps.js.
  if (name === "caps" && typeof loadCaps === "function") loadCaps();
  if (name === "ciloop" && typeof loadCiLoop === "function") loadCiLoop();
  // Read on the way in, on an `item` event, and every 5s while it is on screen. See js/items.js.
  if (name === "items" && typeof startItems === "function") startItems();
  // Where you were, so a reload puts you back. In localStorage, because the URL already names a card in a solo window.
  rememberWhereYouAre();
  // And a place to come back to. Not while going back, or pressing back would
  // record the arrival and leave forward pointing at where you just were.
  if (!navApplying) navPush();
  repaintLists();
}

// Where you are, read off the page. Several paths change the view without going through `switchView`, so a remembered
// name would be wrong.
function rememberWhereYouAre() {
  if (termOnly()) return;
  try {
    const now = VIEWS.find(isViewing);
    if (now) localStorage.setItem("atrium.view", now);
    // Only ever written, never cleared here. The first poll after a restart lists the card as not supervised and clears
    // the pane, and clearing this too would lose the place to restore.
    if (termTask) localStorage.setItem("atrium.term", termTask.id);
  } catch (e) {}
}
document.querySelectorAll(".tab[data-view]").forEach(t => t.onclick = () => switchView(t.dataset.view));

// What the runner is doing right now, as a chip: working and hung otherwise look the same.
function activityChip(t) {
  const a = t.activity;
  // Nothing a finished card is doing is worth drawing. Activity lives in memory and can outlast the status change.
  if (a && a.looks_idle && !isWaiting(t) && t.status !== "paused" && !staleActivity(t)) return looksIdleChip(a);
  if (!a || !a.what || isWaiting(t) || t.status === "paused" || staleActivity(t)) return "";
  const label = a.what === "tool"
    ? (a.tool ? `running ${esc(a.tool)}` : "running a tool")
    : esc(a.what);
  // "Running Bash for 40 minutes" says something the tool name alone does not.
  const age = a.seconds > 5 ? ` ${ago(a.seconds)}` : "";
  // The count or the list, whichever says there is something to show.
  const subs = Math.max(a.subagents || 0, (a.running || []).length);
  const sub = subs > 0
    ? `<span class="chip sub" data-tip="${esc(subagentTitle(a))}"
         onclick="event.stopPropagation();toggleSubagents(this)"
         >&#8618; ${subs}</span>`
    : "";
  // Compacting is explained, because a message sent now lands in a conversation about to forget it.
  const why = a.what === "compacting"
    ? ` data-tip="this session is rewriting its context and is about to forget most of it. ` +
      `nothing says when a compaction ends, so this clears on the next thing the session does."`
    : "";
  return `<span class="chip live ${esc(a.what)}"${why}>${label}${age}</span>${sub}`;
}

// The card reads running but its screen is quiet on an idle prompt: the turn-end hook never arrived. A hollow still
// ring in place of the spinner, so the board does not claim work it cannot see.
function looksIdleChip(a) {
  const tip = `no turn-end from the agent. its screen has been idle for ${ago(a.idle_seconds || 0)}.`;
  return `<span class="chip warn icon looksidle" aria-label="${esc(tip)}" data-tip="${esc(tip)}"
    ><svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true" fill="none"
    stroke="currentColor" stroke-width="1.6" stroke-linecap="round">
    <path d="M8 2.5a5.5 5.5 0 1 0 5.5 5.5" stroke-dasharray="26 8"/></svg></span>`;
}

// Stop the live marks while the tab is not on screen. One class on the body, and the rules that move anything read it.
function stillWhenHidden() {
  const paint = () => document.body.classList.toggle("tabhidden", document.hidden);
  document.addEventListener("visibilitychange", paint);
  paint();
}

// What the count is made of, for the tooltip. A runner that reports no id adds no name, so this can be shorter than the
// count.
function subagentTitle(a) {
  const running = a.running || [];
  if (!running.length) {
    return `${a.subagents} subagent${a.subagents === 1 ? "" : "s"} running. ` +
      "this runner does not say which. click to expand.";
  }
  const named = running.map(s => s.type || "unnamed").join(", ");
  const missing = a.subagents - running.length;
  return missing > 0
    ? `${named}, and ${missing} this runner did not name. click to expand.`
    : `${named}. click to expand.`;
}

// The subagents themselves, under the card that spawned them. Built when the chip is opened, because most cards have
// none.
function subagentList(a) {
  const running = a.running || [];
  const rows = running.map(s =>
    `<div class="sub-row">
       <span class="sub-kind">${esc(s.type || "unnamed")}</span>
       <span class="sub-age">${ago(s.seconds)}</span>
     </div>`).join("");
  const missing = a.subagents - running.length;
  // Said rather than hidden. A count that does not match the list is the kind
  // of thing that reads as a bug, and the reason is worth one line.
  const rest = missing > 0
    ? `<div class="sub-row quiet">${missing} more, which this runner did not name</div>`
    : "";
  return `<div class="subagents">${rows}${rest}</div>`;
}

// Opens or closes the list under the card the chip belongs to.
function toggleSubagents(chip) {
  const card = chip.closest(".card, .stackrow");
  if (!card) return;
  const open = card.querySelector(":scope > .subagents");
  if (open) { open.remove(); chip.classList.remove("open"); return; }
  const id = card.dataset.id;
  const t = (lastTasks || []).find(x => x.id === id);
  if (!t || !t.activity) return;
  card.insertAdjacentHTML("beforeend", subagentList(t.activity));
  chip.classList.add("open");
}

// How much of its context window a session has burned, from its statusline. Drawn from CTX_WARM up.
const CTX_WARM = 60;
const CTX_HOT = 85;

function contextChip(t) {
  const c = t.telemetry;
  // Nothing a finished card burned is worth drawing.
  if (!c || over(t) || t.status === "paused") return "";
  // The limits are drawn with or without a context figure, because a fresh session's account can still be about to
  // stop.
  const limits = limitChip("5h", c.five_hour) + limitChip("week", c.weekly);
  if (!c.pct) return limits;
  const heat = c.pct >= CTX_HOT ? " hot" : c.pct >= CTX_WARM ? " warm" : "";
  return `<span class="chip ctx${heat}" data-tip="${esc(contextTitle(c))}">ctx ${c.pct}%</span>` + limits;
}

// Past its context limit (the daemon's `warn`) a card gets the amber mark, and atrium cycles its context.
function ctxWarnMark(t) {
  const c = t.context_size;
  if (!c || over(t) || t.status === "paused") return "";
  if (!c.warn) return "";
  const tip = `past its context limit, ${limitFrom(t)} tokens. ` +
    (c.cycle ? `atrium is cycling its context. ` : `its context cycle is off. `) +
    `hover the card for its details`;
  return `<span class="chip warn icon ctxwarn" aria-label="${esc(tip)}" data-tip="${esc(tip)}"
    ><svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true" fill="none" stroke="currentColor"
      stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"
      ><path d="M2.5 4.5h11M2.5 8h11M2.5 11.5h6"/><path d="M12 10.5v3M12 15.2v.1"/></svg></span>`;
}

// The context line along a row's bottom edge: the context now against the land-the-plane line, as in ctxMeter
// (js/peek.js). Good under 60% of it, amber from 60%, danger from 85%.
const CTX_LINE_WARM = 0.6;
const CTX_LINE_HOT = 0.85;
function ctxLine(t) {
  const c = t.context_size;
  if (!c || over(t) || t.status === "paused" || typeof ctxMeter !== "function") return "";
  const land = landOver(t);
  // Colour by the fraction of the limit: the theme's good colour, yellow from 60%, red from 85%.
  const frac = Number(c.tokens) / (landThePlaneK(t) * 1000);
  const heat = land || frac >= CTX_LINE_HOT ? " hot" : frac >= CTX_LINE_WARM ? " warm" : "";
  const once = land && !t.new_context ? " over" : "";
  return ctxMeter(c.tokens, landThePlaneK(t) * 1000, "ctxline" + heat + once, landTip(t));
}

// What is behind the percentage, for the tooltip: the tokens and the model, because windows differ in size.
function contextTitle(c) {
  const parts = [];
  if (c.used && c.window) {
    parts.push(`${fmtTokens(c.used)} of ${fmtTokens(c.window)} tokens`);
  } else {
    parts.push(`${c.pct}% of the context window`);
  }
  if (c.model) parts.push(c.model);
  for (const [label, lim] of [["5h limit", c.five_hour], ["weekly limit", c.weekly]]) {
    if (!lim) continue;
    parts.push(`${label} ${lim.pct}%${lim.resets_at ? `, resets ${resetsIn(lim.resets_at)}` : ""}`);
  }
  // Aged, because a figure is only ever about when it was taken and a
  // statusline stops posting the moment its terminal stops drawing.
  parts.push(`reported ${c.seconds > 5 ? ago(c.seconds) + " ago" : "just now"}`);
  return parts.join(" · ");
}

// A rolling account limit, drawn only when it is close enough to change what you do next.
const LIMIT_SHOW = 80;

function limitChip(label, lim) {
  if (!lim || lim.pct < LIMIT_SHOW) return "";
  const when = lim.resets_at ? `, resets ${resetsIn(lim.resets_at)}` : "";
  return `<span class="chip limit"
    data-tip="this account is at ${lim.pct}% of its ${label} limit${when}"
    >${label} ${lim.pct}%</span>`;
}

// When a limit comes back, as a duration.
function resetsIn(iso) {
  const at = new Date(iso);
  if (isNaN(at)) return "";
  const secs = Math.floor((at - Date.now()) / 1000);
  return secs <= 0 ? "any moment" : `in ${ago(secs)}`;
}

// Tokens, short. A context window is six digits and a card is a thing you scan.
function fmtTokens(n) {
  return n >= 1000 ? `${Math.round(n / 1000)}k` : String(n);
}

// A card atrium cannot vouch for: nothing heard from the session, and no process id to ask about. It may be working or
// it may have ended.
const isOutOfContact = (t) =>
  t.status === "running" && !t.pid && cardIdleAge(t) > NO_CONTACT_AFTER_SECONDS;

// The mark of a card: the runner's shape, spinning while the card is working. The one running mark.
function cardMark(t, state) {
  const mark = runnerMark(t.runner);
  if ((state || cardState(t)) !== "working") return mark;
  return mark.replace('class="rmark"', `class="rmark working ${esc((t.activity && t.activity.what) || "")}"`);
}

// One card on the board. One chip carries both the state and how long it has been that way.
function cardHTML(t, wearAs) {
  const w = isWaiting(t);
  const state = cardState(t);
  // `wearAs` is the theme preview's: a palette from `wearOf`, or null for the skin's own look, whatever the setting says.
  const wear = wearAs === undefined ? cardWear(t) : wearAs;
  // Clickable for the actions done most. Not draggable, because a drag takes the pointer before the text can be
  // selected.
  return `<div class="card s-${state}${w ? " waiting" : ""}${
      t.auto_approve ? " autoon" : ""}${termCold(t) ? " cold" : ""}${t.parked_at && !t.supervised ? " parked" : ""}${wear ? wear.cls : ""}${newCardClass(t)}"${
      wear ? ` style="${wear.style}"` : ""}
    onclick="cardMenu(event, '${t.id}')"
    data-id="${t.id}" data-rank="${t.rank}"
    oncontextmenu="cardMenu(event, '${t.id}')">
    ${ctxLine(t)}
    <div class="card-line">
      <div class="title"${cardLeadTip(t, "board")}>${
        t.pinned ? '<span class="pin on" data-tip="pinned">&#9733;</span>' : ""}${
        cardMark(t, state)}${typeof kaTitleMark === "function" ? kaTitleMark(t) : ""}${esc(cardLead(t, "board").main)}</div>
      <div class="chips">
      ${subsBadgeHTML(boardSubBadge.get(t.id))}
      ${openingChip(t)}
      ${newCardChip(t)}
      ${typeof aliasChip === "function" ? aliasChip(t) : ""}
      ${modelChip(t)}
      ${tagChips(t)}
      ${noteChip(t)}
      ${originChip(t)}
      ${typeof roomMoveChip === "function" ? roomMoveChip(t) : ""}
      ${recapChip(t)}
      ${activityChip(t)}
      ${ctxWarnMark(t)}
      ${contextChip(t)}
      ${seenChips(t)}
      ${w
        ? `<span class="chip state owed" data-tip="${t.status === "needs-permission"
              ? "how long this agent has been frozen waiting to be answered"
              : "how long since it finished its turn and asked for you"}"
             >${esc(statusLabel(t.status))} ${ago(cardSecs(cardWaitSeconds(t)))}</span>`
        : `<span class="chip state" data-tip="${t.status === "dead" ? "how long since this stopped"
             : t.status === "done" ? "how long since you marked it done"
             : t.status === "running" ? "how long since it last did anything"
             : "how long since anything was heard from it"}"
             >${esc(cardPaused(t) ? "paused" : statusLabel(runnerGone(t) ? "stopped" : t.status))} ${ago(cardIdleAge(t))}</span>`}
      ${t.auto_approve ? `<span class="chip auto"
        data-tip="auto mode: requests from this session are approved without asking, and recorded"
        >auto</span>` : ""}
      ${t.report_unverified ? `<span class="chip warn"
        data-tip="${esc("this session reported done at " + (t.report_sha || "") +
          ", and that commit is not in its worktree. it may have landed somewhere else.")}"
        >sha unverified</span>` : ""}
      ${cardLeftover(t) ? `<span class="chip${cardLeftoverIsHumans(t) ? " warn" : ""}"
        data-tip="${esc("this session reported done with changes in its worktree not committed or not tracked. " +
          "only what it committed will land.")}"
        >done, ${t.report_dirty} file${t.report_dirty === 1 ? "" : "s"} not committed</span>` : ""}
      ${t.restart_wake ? `<span class="chip"
        data-tip="${esc("typed in once after the next restart brings this runner back: " + t.restart_wake.text)}"
        >wake queued</span>` : ""}
      ${newContextChip(t)}${parkedChip(t)}
      ${typeof keepaliveChip === "function" ? keepaliveChip(t) : ""}
      ${stuckMark(t)}
      ${sharedCards.has(t.id) ? `<span class="chip shared"
        data-tip="${esc("this session is published at " + (sharedCards.get(t.id).address || "") +
          ". anyone with that address types into it as you would. right click to stop.")}"
        oncontextmenu="stopSharingChip(event, '${t.id}')"
        >shared</span>` : ""}
      ${t.status === "backlog" && !t.offline ? `<span class="chip attach"
        data-tip="open the launch dialog with what the source already knew filled in.
               this card is the target, so starting it does not make a second one"
        onclick="event.stopPropagation();startOffered('${t.id}')">start</span>` : ""}
      ${t.offline ? `<span class="chip nocontact"
        data-tip="${esc("room " + (t.room || "") + " is offline. cannot restore terminal")}"
        >&#128683;</span>` : ""}
      </div>
    </div>
    ${askLine(t)}
    ${t.why ? `<div class="why">${esc(t.why)}</div>` : ""}
  </div>`;
}

// A question the session raised, drawn as a question and not as the note in `why`.
function askLine(t) {
  if (!t.ask) return "";
  const peer = !!t.ask_peer;
  const label = peer ? `asked ${t.ask_peer}` : "this agent has a question";
  // And how many more there are. `t.ask` is only the oldest.
  const more = (t.asks_open || 0) - 1;
  const rest = more > 0 ? `<span class="askmore">+${more} more</span>` : "";
  const tip = peer
    ? "it put this to " + t.ask_peer + " rather than to you. it is still stopped, "
      + "so this is where you find out when no answer comes back. press to say "
      + "something to this card anyway"
    : "the session raised this itself. press to answer it: saying anything to "
      + "this card answers it, and the question comes off";
  // `stopPropagation`, because the row's own handler would open the same dialog and take the focus off the box.
  return `<div class="ask act" data-tip="${esc(tip)}"
    onclick="event.stopPropagation();answerAsk('${esc(t.id)}')"
    ><span class="asklabel">${esc(label)}</span>${esc(t.ask)}${rest}</div>`;
}

// Opens the card the question is on, with the cursor in the box that answers it. Not re-opened when it is already up,
// because `openTask` repaints under the reader.
async function paintMoreAsks(id, open) {
  const box = document.getElementById("d-ask-more");
  if (!box) return;
  box.hidden = true;
  setHTML(box, "");
  if (!id || open < 2) return;
  let asks;
  try {
    asks = (await api(`/v1/tasks/${encodeURIComponent(id)}/asks`)).asks || [];
  } catch (e) {
    return;
  }
  // The dialog may have moved to another card while this was in flight, and
  // one card's questions drawn on another is worse than none.
  if (!current || current.id !== id) return;
  // The first is the one the field above is already showing.
  const rest = asks.slice(1);
  if (!rest.length) return;
  setHTML(box, `<div class="askrest">
    <span class="asklabel">and ${rest.length} more</span>
    ${rest.map(a => `<div class="askrestone">${esc(a.text)}${
      a.peer ? `<span class="by"> asked ${esc(a.peer)}</span>` : ""}</div>`).join("")}
  </div>`);
  box.hidden = false;
}

// Takes every outstanding question off a card and tells the session nothing. The count comes back, because another may
// have been asked since the menu was drawn.

// One chip while a step runs, gone when the wake prompt lands. A step that
// stopped leaves a red one with the reason, and clicking it takes it off.
function newContextChip(t) {
  const n = t.new_context;
  if (!n) return "";
  if (n.step === "failed") {
    return `<span class="chip warn cycle" data-tip="${esc("new context stopped, and nothing further was typed. " +
      (n.reason || "") + ". click to dismiss this, or run new context again")}"
      onclick="event.stopPropagation();dismissNewContext('${t.id}')"
      >new context failed</span>`;
  }
  const word = NEW_CONTEXT_WORDS[n.step] || n.step;
  // What the operator queued while atrium was typing waits on the card until the cycle ends. The way out ("let me
  // type") is on the terminal's own bar and in the compose box. See js/compose.js.
  const q = Number(n.queued) || 0;
  const queued = q ? `<span class="chip nq" data-tip="typed into the card when the new context ends"
    >${q} message${q === 1 ? "" : "s"} queued</span>` : "";
  return `<span class="chip cycle" data-tip="${esc("context cycle, step " + n.n + " of " + n.of + ": " + n.label +
    (n.reason ? " (" + n.reason + ")" : ""))}"
    >context ${n.n}/${n.of}: ${esc(word)}</span>${queued}`;
}
const NEW_CONTEXT_WORDS = { limit: "waiting for ack", clear: "clearing", wake: "waking", capture: "handoff" };

// A parked card: idle, no process, waking on the first key or a say with wake.
function parkedChip(t) {
  if (!t.parked_at) return "";
  return `<span class="chip" data-tip="${esc("parked: idle with no process since " +
    new Date(t.parked_at).toLocaleTimeString() + ". press a key in its terminal, or resume it from the right-click menu")}"
    >parked</span>`;
}

async function resumeParked(id) {
  try {
    await api(`/v1/tasks/${encodeURIComponent(id)}/resume`, { method: "POST" });
    toast("Resuming", "Picking up the same conversation where it left off.");
  } catch (e) {
    toast("could not resume", e.message);
    return;
  }
  refresh();
}

async function parkNow(id) {
  try {
    await api(`/v1/tasks/${encodeURIComponent(id)}/park`, { method: "POST" });
    termMarkParking(id);
    toast("Parked", "Stopped. It uses no CPU or memory until you resume it, and resume picks up the same conversation.");
  } catch (e) {
    toast("could not park", e.message);
    return;
  }
  refresh();
}

async function dismissNewContext(id) {
  try {
    await api(`/v1/tasks/${encodeURIComponent(id)}/new-context`, { method: "DELETE" });
  } catch (e) {
    toast("could not dismiss", e.message);
    return;
  }
  refresh();
}

// The menu entry and Ctrl+Alt+N both land here.
async function newContext(id) {
  try {
    const r = await api(`/v1/tasks/${encodeURIComponent(id)}/new-context`, { method: "POST" });
    const file = (r && r.new_context && r.new_context.file) || "its handoff file";
    toast("new context started",
      `it is asked to write ${file} and run atrium ready, then cleared, then told to read it back`, "", null, id);
  } catch (e) {
    toast("could not start a new context", e.message);
    return;
  }
  refresh();
}

async function dismissAsks(id) {
  try {
    const r = await api(`/v1/tasks/${encodeURIComponent(id)}/asks`, { method: "DELETE" });
    const n = r.dismissed || 0;
    toast(n === 1 ? "question dismissed" : `${n} questions dismissed`,
      "nothing was sent to the session");
  } catch (e) {
    toast("could not dismiss", e.message);
    return;
  }
  refresh();
}

async function answerAsk(id) {
  if (!id) return;
  if (!(detail.open && current && current.id === id)) await openTask(id);
}

// Grouping cards by project. A card shows its leaf directory, which does not say which repo it belongs to.

// GROUPING_KEY, GROUPING_DEFAULTS, UNTAGGED and the grouping prefs live in js/cardrules.js, which the phone page loads too.

// Used when nothing has been written, and shown in the settings dialog. DEFAULT_GROUP_BY and the project rule are in
// js/cardrules.js, which the phone page loads too.


// DEFAULT_GROUP_ORDER is in js/cardrules.js too.


// On by default. `mode` is what a group is: a project read out of the path, or a tag. `by` and `order` are the
// operator's own code.


// Every tab keeps its own view, in `atrium.grouping.<tab>`. The shared `atrium.grouping` holds the groups themselves
// and their colours.
const GROUP_VIEW_NAMES = { board: "board", stack: "stack", terms: "terminals" };


// The tab you are looking at, for the callers that are not drawing a particular one. The board is the fallback because
// it is the page that is always there.
function groupView() {
  if (typeof isViewing !== "function") return "board";
  return GROUP_VIEWS.find(isViewing) || "board";
}


function groupingPrefs(view) {
  return cardGroupingPrefs(GROUP_VIEWS.includes(view) ? view : groupView());
}

function setGrouping(patch, view) {
  view = GROUP_VIEWS.includes(view) ? view : groupView();
  cardWriteGrouping(patch, view);
  repaintLists();
}

// A second window follows. The grouping is kept in this browser, and only the window that wrote the change repaints
// itself.
window.addEventListener("storage", e => {
  if (e.key === GROUPING_KEY || GROUP_VIEWS.some(v => e.key === groupViewKey(v))) refresh();
});

// Compiles a function body once per render. A compile or a call that throws falls back to the default and reports once,
// so a broken function cannot take the board down.
let groupingFault = "";
function compiled(body, fallback, ...args) {
  const src = (body || "").trim() ? body : fallback;
  try {
    return new Function(...args, src);
  } catch (e) {
    groupingFault = "your grouping code did not compile: " + e.message;
    try { return new Function(...args, fallback); } catch (e2) { return null; }
  }
}

// Builds the grouper and the sorter for one render, each already wrapped so a
// throw on one card cannot stop the board drawing the rest.

// The group order the operator picked by name. Code when they typed a comparator or picked it, else a named order.
function groupOrderChoice(p) {
  return p.orderBy || (String(p.order || "").trim() ? "code" : "name");
}

// Whether the operator's own group-by expression is in charge. Picking `your own code` says so, and a board that saved
// code before the picker existed (no `picked`, code written) keeps running it.
function usesCode(p) {
  return p.mode === "code" || (!p.picked && !!String(p.by || "").trim());
}

// Wraps a grouper so its groups are ordered by the named order, from the cards on the board now. The hand-ordered and age
// groupers keep their own order, which is the point of them.
function withGroupOrder(g, p) {
  const o = groupOrderChoice(p);
  if (!g || g.handOrdered || o === "name" || p.mode === "recency") return g;
  if (o === "code") {
    if (usesCode(p)) return g;
    const order = compiled(p.order, DEFAULT_GROUP_ORDER, "a", "b");
    if (!order) return g;
    return Object.assign({}, g, { cmp: (a, b) => { try { return Number(order(a, b)) || 0; } catch (e) { return a.localeCompare(b); } } });
  }
  const cache = new Map();
  const cardsOf = n => {
    if (!cache.size) (lastTasks || []).forEach(t => (g.of(t) || []).forEach(k => {
      if (!cache.has(k)) cache.set(k, []);
      cache.get(k).push(t);
    }));
    return cache.get(n) || [];
  };
  return Object.assign({}, g, { cmp: groupOrderCmp(o, cardsOf) });
}

function grouper(view) {
  view = GROUP_VIEWS.includes(view) ? view : groupView();
  const g = withGroupOrder(grouperByMode(view), groupingPrefs(view));
  // Says which tab it was made for, so what draws the groups reads that tab's setting and not whichever is on screen.
  return g ? Object.assign(g, { view }) : g;
}

function grouperByMode(view) {
  const p = groupingPrefs(view);
  if (!p.on) return null;
  groupingFault = "";

  // The named rules, age, tag and your own groups are js/cardrules.js `cardGrouperFor`, which the phone page shares.
  const shared = cardGrouperFor(p);
  if (shared) return shared;

  const by = compiled(usesCode(p) ? p.by : "", DEFAULT_GROUP_BY, "task");
  // The typed comparator only when it was picked. A named order is applied by withGroupOrder.
  const order = groupOrderChoice(p) === "code" ? compiled(p.order, DEFAULT_GROUP_ORDER, "a", "b") : null;
  if (!by) return null;

  const safeBy = t => {
    try { return String(by(t) ?? ""); }
    catch (e) {
      groupingFault = groupingFault || "your grouping code threw: " + e.message;
      return "";
    }
  };
  const safeOrder = (a, b) => {
    if (!order) return groupOrderCmp("name")(a, b);
    try { return Number(order(a, b)) || 0; }
    catch (e) {
      groupingFault = groupingFault || "your ordering code threw: " + e.message;
      return a.localeCompare(b);
    }
  };
  // One group per card, wrapped as a list so every caller reads the same
  // shape whichever mode is on.
  return { many: false, of: t => [safeBy(t)], cmp: safeOrder };
}

// A colour per group, hashed from the name so it needs no setup. An override wins when there is one.
function groupHue(name) {
  const set = groupingPrefs().hues || {};
  if (set[name] !== undefined) return set[name];
  let h = 0;
  for (let i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) % 360;
  return h;
}


async function aliasCustomGroup(name) {
  const p = groupingPrefs();
  const raw = await askText("tags for " + name,
    "A card carrying any of these tags is drawn in this group too. Separate them with commas.",
    ((p.aliases || {})[name] || []).join(", "), "e.g. prs, atrium:pr, pull-request");
  if (raw === null) return;
  const aliases = Object.assign({}, p.aliases);
  const also = [...new Set(String(raw).split(",").map(groupNameOf).filter(x => x && x !== name))];
  if (also.length) aliases[name] = also; else delete aliases[name];
  setGrouping({ aliases });
}

// The palette offered when recoloring. Spread around the wheel so two picks
// are always tellable apart, which is the whole job of the color.
const GROUP_HUES = [0, 25, 45, 65, 95, 140, 170, 195, 215, 250, 285, 320];

// Right click a group heading to recolor it, and in `custom` mode to reorder,
// rename, or remove the group from the view.
function groupMenu(e, name) {
  e.preventDefault();
  e.stopPropagation();
  const p = groupingPrefs();
  const set = p.hues || {};
  const custom = p.mode === "custom";
  const groups = Array.isArray(p.groups) ? p.groups : [];
  const at = groups.indexOf(name);
  const inView = custom && at >= 0;
  showMenu(e, [
    { label: name, act: () => {} },
    { sep: true },
    inView && at > 0
      ? { label: "move up", act: () => moveCustomGroup(name, -1) } : null,
    inView && at < groups.length - 1
      ? { label: "move down", act: () => moveCustomGroup(name, 1) } : null,
    inView ? { label: "rename…", act: () => renameCustomGroup(name) } : null,
    inView ? {
      label: "also matches tags…",
      help: "Other tags that put a card in this group, for cards tagged a different way for the same thing.",
      act: () => aliasCustomGroup(name)
    } : null,
    inView ? {
      label: "remove from the view",
      note: "does not untag any card",
      help: "Removes this group from the list. The tag stays on every card " +
        "and files them into this bucket again if you add the group back.",
      act: () => removeCustomGroup(name)
    } : null,
    inView ? { sep: true } : null,
    { label: "recolor…", act: () => pickGroupHue(name) },
    set[name] !== undefined
      ? { label: "back to the automatic color", act: () => setGroupHue(name, null) }
      : null,
    name !== UNTAGGED ? { label: "delete group…", act: () => deleteGroupAsk(name) } : null
  ]);
}

// Delete a group: its tag comes off every card, or every card in it is closed and cleaned up, then the group is gone.
async function deleteGroupAsk(name) {
  const cards = cardList().filter(t => (t.tags || []).includes(name));
  const n = cards.length, them = n === 1 ? "its card" : `its ${n} cards`;
  const how = await askUser({
    plain: true,
    title: `Delete ${name}?`,
    body: n ? `<div class="field ask-pick"><label class="check"><input type="radio" name="ask-delgroup" value="untag" checked>` +
      `<span>untag ${them}</span></label><label class="check"><input type="radio" name="ask-delgroup" value="close">` +
      `<span>close ${them}</span></label></div>` : "",
    buttons: [{ label: "cancel", value: null }, { label: "delete", value: true, style: "no" }]
  });
  if (!how) return;
  const pick = document.querySelector('input[name="ask-delgroup"]:checked');
  const close = !!(n && pick && pick.value === "close");
  for (const t of cards) {
    if (close) await cleanUpCard(t.id, t, true);
    else await patchTask(t.id, { tags: (t.tags || []).filter(x => x !== name) });
  }
  if ((groupingPrefs().groups || []).includes(name)) removeCustomGroup(name);
  refresh();
}

// Add a new group to the `custom` view. The name is a tag, so `NormalizeTags` lower-cases and trims it. A duplicate is
// a no-op with a toast.
async function addCustomGroup() {
  const raw = await askText("name this group",
    "It is a tag under the hood, so a card is filed into it by carrying that " +
    "tag. Anything already carrying the tag lands in it right away.",
    "", "e.g. discourse");
  if (raw === null) return;
  const name = groupNameOf(raw);
  if (!name) return;
  const p = groupingPrefs();
  const groups = Array.isArray(p.groups) ? p.groups.slice() : [];
  if (groups.includes(name)) {
    toast("already a group", "the view already has one called " + name);
    return;
  }
  groups.push(name);
  setGrouping({ groups, made: Object.assign({}, p.made, { [name]: Date.now() }) });
}

function removeCustomGroup(name) {
  const p = groupingPrefs();
  const groups = (p.groups || []).filter(x => x !== name);
  const made = Object.assign({}, p.made);
  delete made[name];
  const aliases = Object.assign({}, p.aliases);
  delete aliases[name];
  setGrouping({ groups, made, aliases });
}

function moveCustomGroup(name, delta) {
  const p = groupingPrefs();
  const groups = (p.groups || []).slice();
  const at = groups.indexOf(name);
  const to = at + delta;
  if (at < 0 || to < 0 || to >= groups.length) return;
  groups.splice(at, 1);
  groups.splice(to, 0, name);
  setGrouping({ groups });
}

async function renameCustomGroup(name) {
  const raw = await askText("rename " + name,
    "The old tag stays on every card. This changes the group's name in the " +
    "view and cards under it will move as their tags update. Retag the cards " +
    "if you want the tag renamed too.",
    name, "new name");
  if (raw === null) return;
  const next = String(raw).trim().toLowerCase();
  if (!next || next === name) return;
  const p = groupingPrefs();
  const groups = (p.groups || []).map(x => x === name ? next : x);
  const made = Object.assign({}, p.made);
  if (name in made) { made[next] = made[name]; delete made[name]; }
  const aliases = Object.assign({}, p.aliases);
  if (name in aliases) { aliases[next] = aliases[name].filter(x => x !== next); delete aliases[name]; }
  setGrouping({ groups, made, aliases });
}

function setGroupHue(name, hue) {
  const hues = Object.assign({}, groupingPrefs().hues || {});
  if (hue === null) delete hues[name]; else hues[name] = hue;
  setGrouping({ hues });
}

// Swatches rather than a color input, because the color is a hue on a fixed
// lightness: a full picker would offer combinations the board cannot draw.
function pickGroupHue(name) {
  const body = `<div class="swatches">` + GROUP_HUES.map(h =>
    `<button class="swatch" style="--ghue:${h}" data-hue="${h}"
      aria-label="hue ${h}" data-tip="hue ${h}"></button>`).join("") + `</div>`;
  askUser({
    title: "color for " + name,
    body,
    buttons: [{ label: "cancel", value: null }]
  });
  // Wired after the dialog has drawn its body.
  setTimeout(() => {
    document.querySelectorAll("#ask-body .swatch").forEach(b => b.onclick = () => {
      setGroupHue(name, Number(b.dataset.hue));
      askDlg.close();
    });
  }, 0);
}

// Renders a list of cards, split into groups when grouping is on. A pin is a sort key, not a group: `pinnedFirst` puts
// pinned cards first inside each.
function pinnedFirst(cards) {
  const pins = cards.filter(t => t.pinned).sort(byRank);
  return pins.concat(cards.filter(t => !t.pinned));
}

function cardsHTML(cards, g, keyPrefix) {
  if (!cards.length) return '<div class="empty">empty</div>';

  const rest = cards;
  const head = "";

  if (!g) return head + rest.map(t => cardHTML(t)).join("");

  // A card can belong to several groups when grouping by tag, so it appears
  // under each. Anything else returns one name and this reads the same.
  const byName = new Map();
  for (const t of rest) {
    for (const name of g.of(t)) {
      if (!byName.has(name)) byName.set(name, []);
      byName.get(name).push(t);
    }
  }
  seedGroups(byName, g);
  // One group holding everything is not a grouping, so it is not drawn as one.
  if (byName.size < 2 && byName.has("")) return head + rest.map(t => cardHTML(t)).join("");

  return head + [...byName.keys()].sort(g.cmp).map(name => {
    const mine = byName.get(name);
    // Cards in none of the operator's groups are the board's own heap, so they
    // keep the sort. Every named group is theirs and keeps its rank.
    if (g.handOrdered && name !== UNTAGGED) mine.sort(byRank);
    if (!name) return mine.map(t => cardHTML(t)).join("");
    const key = keyPrefix + ":" + name;
    // Folded by lane and name, so shutting a group in one column leaves it open in another.
    const fold = laneFoldKey(keyPrefix, name);
    // Untagged in `custom` mode starts shut, because a curated view is for the buckets you built. The fold list records
    // what changed from the default.
    const shutByDefault = mine.length === 0
      || (name === UNTAGGED && groupingPrefs(g.view).mode === "custom");
    const shut = (isFolded(fold) === shutByDefault) ? " open" : "";
    // Work you started and left. Findable, and greyed so it does not compete.
    const cold = name === "dormant" ? " dormant" : "";
    // Keyed by the group's own name, so reordering the groups moves them
    // rather than rewriting each one with the next one's contents.
    return `<details class="cardgroup project${cold}"${shut}
      style="--ghue:${groupHue(name)}" data-morph-key="${esc(key)}"
      data-fold="${esc(fold)}"${shutByDefault ? ` data-fold-shut="1"` : ""}>
      <summary oncontextmenu="groupMenu(event, '${esc(name).replace(/'/g, "&#39;")}')">
        <span class="gname" data-tip="${esc(name)} &mdash; right click to recolor">${esc(name)}</span>
        <span class="gn">${mine.length}</span>
      </summary>
      ${mine.length ? mine.map(t => cardHTML(t)).join("") : emptyGroupHint(name)}
    </details>`;
  }).join("");
}

// The order of a list somebody arranged by hand: the pinned bucket and every custom group. `cardTieBreak` keeps two
// equal ranks from swapping between polls.
function byRank(a, b) {
  return (a.rank || 0) - (b.rank || 0) || cardTieBreak(a, b);
}

// The empty groups chip of a tab's SHOW row. On by default, so what is stored is the off, per tab.
const EMPTY_GROUPS_TIP = "on: groups with no cards are listed, with a 0. off: they are left out, and one comes back when a card lands in it";
function emptyGroupsChip(view) {
  return fdChip("empty groups", emptyGroupsOn(view), "toggleEmptyGroups('" + view + "')", EMPTY_GROUPS_TIP, "emptygroups");
}
function toggleEmptyGroups(view) {
  emptyGroupsFlip(view);
  repaintEmptyGroups(view);
}
function repaintEmptyGroups(view) {
  const paint = { stack: "paintStackShow", board: "paintBoardShow", terms: "paintTermShow" }[view];
  if (paint && typeof window[paint] === "function") window[paint]();
  if (FD_TABS[view]) FD_TABS[view].repaint();
}
prefLive([EMPTY_GROUPS_KEY + ".*"], k => repaintEmptyGroups(String(k || "").slice(EMPTY_GROUPS_KEY.length + 1)));

// Adds the groups a grouper wants drawn whether or not a card is in them, unless the tab's chip says to leave them out.
function seedGroups(byName, g) {
  if (g && g.view && !emptyGroupsOn(g.view)) return;
  for (const name of (g && g.always) || []) {
    if (!byName.has(name)) byName.set(name, []);
  }
}

// What an empty group says: the tag it is made from, which is its name. An empty group also starts SHUT (see
// the callers), so this is read once somebody opens it.
function emptyGroupHint(tag) {
  return `<div class="empty groupempty">Nothing has the '${esc(tag)}' tag</div>`;
}

// The fold key of one group in one lane. `keyPrefix` is the column id, or the status inside a column that holds
// several. The name goes after a `|`, which `migrateLaneFolds` relies on.
function laneFoldKey(keyPrefix, name) { return "proj:" + keyPrefix + "|" + name; }
function pinFoldKey(keyPrefix) { return "pin:" + keyPrefix; }

// Every group the board has drawn, shut or open, as the elements carrying a fold key.
function boardGroupEls() {
  return [...document.querySelectorAll("#board details[data-fold]")];
}

// Collapse all or expand all for the board tab. Writes the fold list in one go and repaints once.
function foldAllGroups(shut) {
  const list = foldedColumns();
  for (const el of boardGroupEls()) {
    const key = el.dataset.fold;
    const inverted = key.startsWith("offline:") || el.dataset.foldShut === "1";
    const want = inverted ? !shut : shut;
    const i = list.indexOf(key);
    if (want && i < 0) list.push(key);
    if (!want && i >= 0) list.splice(i, 1);
  }
  localStorage.setItem("atrium.folded", JSON.stringify(list));
  repaintLists();
}

// Is this group shut?
function isFolded(key) { return foldedColumns().includes(key); }

// Every fold on the board is written down from one listener, on the `toggle` a `<details>` fires after it has changed
// state.
addEventListener("toggle", e => {
  const el = e.target;
  if (!el || el.nodeType !== 1 || !el.dataset) return;
  const key = el.dataset.fold;
  if (!key) return;
  const list = foldedColumns();
  const i = list.indexOf(key);
  // The list records a group that is not as it comes, so a group that starts shut stores the opposite.
  const inverted = key.startsWith("offline:") || el.dataset.foldShut === "1";
  const shut = inverted ? !!el.open : !el.open;
  // It has to return here. A repaint sets `open`, which fires `toggle`, and a refresh on that is a loop.
  if (shut === (i >= 0)) return;
  if (shut) list.push(key); else list.splice(i, 1);
  localStorage.setItem("atrium.folded", JSON.stringify(list));
  // A column's width depends on whether any of its groups are open, so do not wait for the next poll.
  repaintLists();
}, true);

// The last set of cards either view drew, so something built on demand can find its card without a fetch.
let lastTasks = [];
let tasksLoaded = false;

// How many supervised sessions are mid-turn, in the header: any `activity.what` but `idle` and empty.
function paintWorking(tasks) {
  const el = document.getElementById("working");
  if (!el) return;
  const n = (tasks || []).filter(t =>
    t.supervised && t.activity && t.activity.what && t.activity.what !== "idle").length;
  el.hidden = n === 0;
  // The slim phone header shows the count beside the status dot (css/phone.css).
  const cn = document.getElementById("conn-n");
  if (cn) { cn.hidden = n === 0; cn.textContent = String(n); }
  if (!n) return;
  el.textContent = n === 1 ? "1 working" : n + " working";
  el.dataset.n = String(n);
  el.dataset.tip = n === 1
    ? "one session is mid-turn. click to go to the terminals"
    : n + " sessions are mid-turn. click to go to the terminals";
}

// When two cards share a title, fall back to the wire name, which is unique.
function disambiguateTitles(tasks) {
  const counts = {};
  for (const t of tasks) {
    const key = t.display_title || "";
    counts[key] = (counts[key] || 0) + 1;
  }
  for (const t of tasks) {
    const key = t.display_title || "";
    if (counts[key] > 1 && t.wire_name) {
      t.display_title = key + " (" + localWire(t.wire_name) + ")";
    }
  }
}

// localWire strips this atrium's tenant prefix off a wire name. A local name never contains a slash (store/tenant.go).
function localWire(name) {
  const i = name.lastIndexOf("/");
  return i >= 0 ? name.slice(i + 1) : name;
}

async function renderBoard(signal) {
  const tasks = await boardCards(signal);
  // Split once, here, so everything below works on cards from rooms that answer and no count has to filter for it.
  const everything = tasks || [];
  disambiguateTitles(everything);
  // A resting minion is left out of every list drawn below and every count taken from them (`cardHidden`). The working
  // indicator, `lastTasks` and the new card note still see it: hiding is a view filter, never a loss.
  const shown = shownCards(everything);
  const live = shown.filter(t => !t.offline);
  lastTasks = everything; tasksLoaded = true;
  if (typeof pullsTasksMoved === "function") pullsTasksMoved();
  if (typeof trayQuestionsMoved === "function") trayQuestionsMoved();
  // The drawer's filters: the search text, and the subagents that roll up into their parent's card. The rollup is
  // worked out before the search, so a badge does not move with what was typed.
  const q = fdSearchText("board");
  const roll = subagentRollup(live, boardSubsOn());
  boardSubBadge = roll.badge;
  const keepCard = t => !roll.rolled.has(t.id) && (fdAttached(t) || cardMatchesText(t, q));
  const all = live.filter(keepCard);
  const offline = shown.filter(t => t.offline && cardMatchesText(t, q));
  // A column holding the attached card is drawn whatever its chip says (`fdAttached`).
  const showCols = boardShow();
  const heldCol = BOARD_COLUMNS.find(c => live.some(t => fdAttached(t) && boardColumnOf(t) === c.id));
  const drawCols = new Set(showCols);
  if (heldCol) drawCols.add(heldCol.id);
  paintBoardCounts(live.filter(t => !roll.rolled.has(t.id) && cardMatchesText(t, q)), roll.rollable);
  paintBoardCount(shown);
  fdStatus("board", {
    summary: boardSummary(showCols),
    match: all.length === live.length - roll.rolled.size && offline.length === shown.filter(t => t.offline).length
      ? "" : `${all.length} of ${live.length - roll.rolled.size}`
  });
  if (typeof ulOnCards === "function") ulOnCards();
  newCardNote(everything);
  paintWorking(everything.filter(t => !t.offline));
  const g = grouper("board");

  const html = BOARD_COLUMNS.filter(col => {
    // A column whose chip is off is not drawn, and the others take its width.
    if (!drawCols.has(col.id)) return false;
    // The inbox is the one column hidden when empty, because nothing files into it by hand.
    if (!col.hideWhenEmpty) return true;
    // Work on a machine that is not answering still earns the column its header.
    return all.some(t => boardColumnOf(t) === col.id) ||
      offline.some(t => boardColumnOf(t) === col.id);
  }).map(col => {
    const inCol = columnOrder(all.filter(t => boardColumnOf(t) === col.id));
    const mine = col.id === "needs-you" ? needsYouOrder(inCol) : pinnedFirst(inCol);
    // Done is the record, not work, so only the recent few are drawn.
    const drawn = col.id === "done" ? doneCap(mine) : mine;
    const folded = foldedColumns().includes(col.id) ? " folded" : "";
    // A column with nothing to show gives its width back.
    const shown = mine.length;
    // With auto mode on nothing can arrive in permissions, so an empty one is not drawn. It still shows if something is
    // in it: a paused card or a never rule still blocks.
    const bare = mine.length === 0;
    // `moot` is not here: that column has already returned above.
    const vacant = (bare || shown === 0) ? " vacant" : "";

    // A column holding one status is a flat list. One holding several splits into groups, each with its own count and
    // clear. An empty one drops its group headings.
    const lost = offline.filter(t => boardColumnOf(t) === col.id);
    const body = (bare && !lost.length ? `<div class="empty">empty</div>` : cardsHTML(drawn, g, col.id) + doneMoreHTML(mine, drawn)) +
      (lost.length ? offlineGroupHTML(lost, g, col.id) : "");

    // Width follows how much is in it, by the square root, so a full column does not squeeze the rest.
    const weight = col.id === "done" ? 0 : Math.min(4, Math.max(1, Math.sqrt(mine.length)));

    return `<section class="col${folded}${vacant}${col.id === "done" ? " fixed" : ""}" data-column="${col.id}"
      ${vacant || col.id === "done" ? "" : `style="flex-grow:${weight.toFixed(2)}"`}>
      <div class="col-head" onclick="toggleColumn('${col.id}')">
        <span><span class="fold">&#9662;</span>${esc(col.label)}</span>
        <span class="help" tabindex="0" onclick="event.stopPropagation()"
          data-tip="${esc(col.why)}">?</span>
        ${col.id === "done" && mine.some(t => PRUNABLE.includes(t.status))
          ? `<span class="chip sweep" data-tip="delete every finished and dead card. paused and parked cards stay"
               onclick="event.stopPropagation();pruneFinished()">clear</span>` : ""}
        <span class="n">${mine.length}</span>
      </div>
      <div class="cards">${body}</div>
    </section>`;
  }).join("");
  // Every handler a card has is an attribute in its own markup, so it comes back with the card.
  setHTML(document.getElementById("board"), html);

  // Reported after the render, so a broken function shows an error and a board
  // drawn with the defaults rather than a blank page.
  if (groupingFault) {
    toast("grouping code", groupingFault);
    groupingFault = "";
  }
}

// The drawer on the board. SHOW is one chip per column, all on by default.
const BOARD_SHOW_KEY = "atrium.board.show";
const BOARD_SUBS_KEY = "atrium.board.subagents";
let boardSubBadge = new Map();

function boardShow() {
  try {
    const v = JSON.parse(localStorage.getItem(BOARD_SHOW_KEY) || "null");
    if (Array.isArray(v)) {
      const on = new Set(v.filter(id => BOARD_COLUMNS.some(c => c.id === id)));
      if (on.size) return on;
    }
  } catch (e) {}
  return new Set(BOARD_COLUMNS.map(c => c.id));
}
function toggleBoardShow(id) {
  const on = boardShow();
  if (on.has(id)) on.delete(id); else on.add(id);
  try {
    if (!on.size || on.size === BOARD_COLUMNS.length) localStorage.removeItem(BOARD_SHOW_KEY);
    else localStorage.setItem(BOARD_SHOW_KEY, JSON.stringify([...on]));
  } catch (e) {}
  paintBoardShow();
  repaintLists();
}
function boardSubsOn() {
  try { return localStorage.getItem(BOARD_SUBS_KEY) === "on"; } catch (e) { return false; }
}
function toggleBoardSubs() {
  try {
    if (boardSubsOn()) localStorage.removeItem(BOARD_SUBS_KEY); else localStorage.setItem(BOARD_SUBS_KEY, "on");
  } catch (e) {}
  paintBoardShow();
  repaintLists();
}
prefLive([BOARD_SHOW_KEY, BOARD_SUBS_KEY], () => { paintBoardShow(); repaintLists(); });

function paintBoardShow() {
  const el = document.getElementById("board-seg");
  if (!el) return;
  const on = boardShow();
  setHTML(el, BOARD_COLUMNS.map(c => fdChip(c.label, on.has(c.id), `toggleBoardShow('${esc(c.id)}')`,
    c.label + ": click to show or hide this column", c.id)).join("") +
    fdChip("subagents", boardSubsOn(), "toggleBoardSubs()",
      "a subagent is not a card of its own: its parent's card says how many it has. one that needs you still shows", "subagents") +
    emptyGroupsChip("board"));
  boardPillCounts();
}
// The chips' counts, written onto the pills by `paintBoardCounts` as each render learns them and kept here so a repaint
// of the pills does not blank them until the next poll.
let boardCounts = {};
function paintBoardCounts(cards, rollable) {
  boardCounts = { subagents: rollable };
  BOARD_COLUMNS.forEach(c => { boardCounts[c.id] = cards.filter(t => boardColumnOf(t) === c.id).length; });
  boardPillCounts();
}
// THE COUNT LINE above the board: `6 running: 3 need you, 3 working` and `111 done` at the right. Both come from `boardColumnOf`, so
// they cannot disagree with the columns. "Running" is a runner being alive, which is what the two live columns hold.
function paintBoardCount(cards) {
  const el = document.getElementById("board-count");
  if (!el) return;
  const n = id => cards.filter(t => boardColumnOf(t) === id).length;
  const need = n("needs-you"), work = n("working");
  setHTML(el, `<span class="running">${need + work} running: ${need} need you, ${work} working</span>` +
    `<span class="done">${n("done")} done</span>`);
}

// Who comes first in needs you: a permission (that agent is frozen), then an open question, then a turn that ended. Longest
// wait first inside each. Not the board's sort: this column is ordered by what is owed.
function needsYouOrder(cards) {
  const rank = t => t.status === "needs-permission" ? 0 : cardHasOpenQuestion(t) ? 1 : 2;
  const now = Date.now();
  return cards.slice().sort((a, b) => rank(a) - rank(b) || cardWaitSeconds(b, now) - cardWaitSeconds(a, now) || cardTieBreak(a, b));
}

// Done draws the 6 most recent, or every one finished in the last 24 hours up to 12. Pinned cards come first under the
// same cap.
const DONE_MIN = 6, DONE_MAX = 12;
function doneCap(cards) {
  const day = cards.filter(t => cardIdleAge(t) < 86400).length;
  return cards.slice(0, Math.min(DONE_MAX, Math.max(DONE_MIN, day)));
}
function doneMoreHTML(all, drawn) {
  const more = all.length - drawn.length;
  if (more <= 0) return "";
  const pins = all.filter(t => t.pinned).length;
  return `<div class="more" onclick="openDoneInStack()" data-tip="open the stack with only finished cards shown">${more} more finished${
    pins ? `, ${pins} of them pinned` : ""} \u00b7 open in the stack</div>`;
}
function openDoneInStack() {
  setStackShow(new Set(["finished", "paused"]));
  switchView("stack");
}
async function pruneFinished() {
  const tasks = await boardCards();
  const n = (tasks || []).filter(t => PRUNABLE.includes(t.status)).length;
  if (!n) return;
  const ok = await confirmUser(`clear ${n} finished card${n === 1 ? "" : "s"}?`,
    "Their history goes with them. Anything still running, parked or paused is untouched.", "clear");
  if (!ok) return;
  const res = await api("/v1/tasks/prune", { method: "POST", body: JSON.stringify({ statuses: PRUNABLE }) });
  toast("cleared", `${res.removed} card${res.removed === 1 ? "" : "s"} gone`);
  refresh();
}

function boardPillCounts() { pillCounts("board-seg", boardCounts); }

function boardSummary(show) {
  const g = groupingPrefs("board");
  const parts = [groupWords(g), BOARD_SORTS[boardSortMode()].label];
  if (show.size < BOARD_COLUMNS.length) parts.unshift(show.size + " of " + BOARD_COLUMNS.length + " columns");
  if (boardSubsOn()) parts.push("subagents");
  return parts.join(" \u00b7 ");
}

// What order the cards come out in, inside whatever they are grouped by.
const BOARD_SORTS = {
  activity: {
    label: "activity",
    title: "most recently active first. for a card that is over, that is when it finished"
  },
  name: {
    label: "name",
    title: "a to z, by what the card is called"
  },
  manual: {
    label: "manual",
    title: "the order you set with a card's move up and move down. that is the only " +
      "thing that writes it, so this is the one sort that holds still"
  }
};

const BOARD_SORT_KEY = "atrium.boardsort";

// Activity by default, which is what the board was reaching for and missing.
function boardSortMode() {
  const v = localStorage.getItem(BOARD_SORT_KEY);
  return BOARD_SORTS[v] ? v : "activity";
}

prefLive(BOARD_SORT_KEY, () => { paintBoardSort(); repaintLists(); });

function setBoardSort(v) {
  if (!BOARD_SORTS[v]) return;
  localStorage.setItem(BOARD_SORT_KEY, v);
  paintBoardSort();
  repaintLists();
}

function paintBoardSort() {
  const el = document.getElementById("board-sort");
  if (!el) return;
  const mode = boardSortMode();
  setHTML(el, Object.entries(BOARD_SORTS).map(([v, s]) =>
    `<button class="${v === mode ? "on" : ""}" data-sort="${v}" onclick="setBoardSort('${v}')"
       data-tip="${esc(s.title)}">${esc(s.label)}</button>`).join(""));
}

function columnOrder(cards) {
  const mode = boardSortMode();
  // Rank is what the API already ordered by, so manual is the list untouched.
  if (mode === "manual") return cards;
  const by = mode === "name"
    ? (a, b) => (a.display_title || "").localeCompare(b.display_title || "")
    : cardActivityCmp;
  // `cardTieBreak` is the shared one. Two cards at the same age with no
  // tiebreak swap places between polls, which reads as the board twitching.
  return cards.slice().sort((a, b) => by(a, b) || cardTieBreak(a, b));
}

// Statuses the daemon will delete. Anything else has no clear control, because
// pressing one that does nothing is worse than not having it.
const PRUNABLE = ["done", "dead"];

// One status inside a column that holds several. Collapsible. `data-status` is only the reconciler's key.
function offlineGroupHTML(cards, g, keyPrefix) {
  const key = "offline:" + keyPrefix;
  const open = isFolded(key) ? " open" : "";
  // The rooms these came from, said once at the top rather than on every card.
  const rooms = [...new Set(cards.map(t => t.room).filter(Boolean))].sort();
  return `<details class="cardgroup offline" data-fold="${esc(key)}"${open}>
    <summary>
      <span class="gname">not answering</span>
      <span class="gn">${cards.length}</span>
      <span class="chip">${esc(rooms.join(", "))}</span>
    </summary>
    <div class="hintline">What ${rooms.length === 1 ? "that machine" : "those machines"}
      last said ${cards.length === 1 ? "was" : "were"} here. Nothing on
      ${rooms.length === 1 ? "it" : "them"} can be opened or changed until
      ${rooms.length === 1 ? "it is" : "they are"} back.</div>
    ${cards.map(t => cardHTML(t)).join("")}
  </details>`;
}

// A group that starts shut inverts the fold list, so the offline group reads `isFolded` as "open".

function groupHTML(status, cards, g) {
  const shut = isFolded("group:" + status) ? "" : " open";
  return `<details class="cardgroup" data-status="${esc(status)}"${shut}
    data-fold="group:${esc(status)}">
    <summary>
      <span class="gname">${esc(status)}</span>
      <span class="gn">${cards.length}</span>
      ${PRUNABLE.includes(status) && cards.length
        ? `<span class="chip sweep" data-tip="delete every ${esc(status)} card"
             onclick="event.stopPropagation();event.preventDefault();pruneColumn('${status}')"
             >clear</span>` : ""}
    </summary>
    ${cardsHTML(cards, g, status)}
  </details>`;
}

// Groups reuse the folded-columns list, prefixed. Written by the `toggle` listener above.

// Moving a card by hand, from its menu. There is no dragging, because a card's text is for selecting.

// The columns a card can be filed into, as a flyout. Built from COLUMNS, so a new column turns up here, and `accepts:
// false` keeps one out.
function moveItem(id, t) {
  const to = COLUMNS
    .filter(c => c.accepts !== false && c.id !== "paused")
    .map(c => c.takes || c.statuses[0])
    .filter(s => s !== t.status);
  if (!to.length) return null;
  return {
    label: "move it to…",
    help: "Files this card in another column. The ones not offered are " +
      "reports rather than buckets: a card is in needs permission or in ready " +
      "because an agent said so, and filing one there by hand would claim " +
      "something that never happened.",
    sub: to.map(s => ({
      label: statusLabel(s),
      act: () => patchTask(id, { status: s }).then(refresh)
    }))
  };
}

// Up and down, one place at a time, within the list the card is drawn in. `rank` is the operator's own order.
function nudgeItems(id, t) {
  if (!handList(t) && boardSortMode() !== "manual") return null;
  return {
    label: "move it up or down",
    help: "Its place in the pinned bucket or in your group, which is yours " +
      "to set: nothing else writes it, and no sort moves it.",
    sub: [
      { label: "up", act: () => nudgeCard(id, -1) },
      { label: "down", act: () => nudgeCard(id, 1) }
    ]
  };
}

// Moves a card one place, past exactly one neighbour. The neighbours come off the screen, because that is the list
// somebody is looking at.
async function nudgeCard(id, delta) {
  const board = document.getElementById("board");
  const card = board && !board.hidden
    ? board.querySelector('.card[data-id="' + id + '"]') : null;
  let ranks;
  if (card) {
    const scope = card.closest(".cardgroup") || card.closest(".col");
    const cards = [...scope.querySelectorAll(".card")];
    ranks = { at: cards.indexOf(card), of: cards.map(el => Number(el.dataset.rank)) };
  } else {
    // The stack and the strip draw no ranks, so the list comes from the cards: the pinned bucket, or the first of your
    // groups the card is in.
    const t = lastTasks.find(x => x.id === id);
    const hand = t && handList(t);
    if (!hand) {
      toast("cannot move it", "it is not in the pinned bucket or one of your groups");
      return;
    }
    ranks = { at: hand.indexOf(t), of: hand.map(x => x.rank || 0) };
  }
  const to = ranks.at + delta;
  if (ranks.at < 0 || to < 0 || to >= ranks.of.length) return;

  const past = ranks.of[to];
  // What is on the far side of the card being passed, or nothing at the end of the list, where a step is one whole
  // rank.
  const beyond = to + delta >= 0 && to + delta < ranks.of.length ? ranks.of[to + delta] : null;
  const rank = beyond === null ? past + delta : (past + beyond) / 2;

  await patchTask(id, { rank });
  refresh();
}

// The hand-ordered list a card is in, in rank order, or null. Pinned wins, then the first of your groups in the order
// they are listed.
function handList(t) {
  if (!t) return null;
  if (t.pinned) return lastTasks.filter(x => x.pinned).sort(byRank);
  const p = groupingPrefs();
  if (!p.on || p.mode !== "custom") return null;
  const name = (Array.isArray(p.groups) ? p.groups : []).find(n => groupMatches(p, n, t.tags));
  if (!name) return null;
  return lastTasks.filter(x => !x.pinned && groupMatches(p, name, x.tags)).sort(byRank);
}

async function patchTask(id, body) {
  try {
    const res = await api(`/v1/tasks/${id}`, {
      method: "PATCH", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body)
    });
    // Pausing stops a runner and resuming starts it again, neither of which
    // is visible from a card moving between columns.
    if (body.status === "paused") {
      const t = (lastTasks || []).find(x => x.id === id);
      toast((t ? cardLead(t, "board").main || id : id) + " paused", "its runner was stopped");
    }
    if (res && res.resumed) { toast("resumed", "picked up where it left off"); return res; }
    if (res && res.resume_note) {
      // Nothing started, so a card in `running` would have no process. Corrected here, so the menu, the dialog and an
      // agent's call all agree.
      if (body.status === "running") {
        await api(`/v1/tasks/${id}`, {
          method: "PATCH", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ status: "dead" })
        });
        toast("back, but not running", res.resume_note);
      } else {
        toast("not resumed", res.resume_note);
      }
    }
    return res;
  } catch (e) { toast("that did not stick", e.message); }
}

