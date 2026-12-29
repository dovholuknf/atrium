// How much room the session list gets: three modes and a dragged width, kept in this browser.
const TERMLIST_MIN = 150, TERMLIST_MAX = 520;
let termListMode = localStorage.getItem("atrium.termlist.mode") || "full";
let termListW = Number(localStorage.getItem("atrium.termlist.w")) || 260;
if (!["full", "mini", "off"].includes(termListMode)) termListMode = "full";

// A phone is a different screen from a desktop, and a font or a width is a fact about the screen, so those settings are
// kept apart for each.

// ── warming a card on hover ──
// A switch starts with a fetch of the card, so a pointer that rests on a row fetches it first.
const PREWARM_DWELL_MS = 100;
const PREWARM_MAX = 2;
const PREWARM_FRESH_MS = 3000;
const prewarmed = new Map();
let prewarmTimer = 0, prewarmFlying = 0;

function prewarmCard(id) {
  if (!id || prewarmFlying >= PREWARM_MAX) return;
  const had = prewarmed.get(id);
  if (had && Date.now() - had.at < PREWARM_FRESH_MS) return;
  prewarmFlying++;
  const p = api(`/v1/tasks/${id}`);
  prewarmed.set(id, { at: Date.now(), p });
  const done = () => { prewarmFlying--; };
  // Only its own entry: a click can take this one and a second rest start another for the same id before this
  // one fails, and that newer one must survive.
  p.then(done, () => { done(); if ((prewarmed.get(id) || {}).p === p) prewarmed.delete(id); });
}

// The card a click is about to fetch, from the prewarm if it is fresh. Taken
// once: a second click fetches again.
function takePrewarmed(id) {
  const had = prewarmed.get(id);
  prewarmed.delete(id);
  return had && Date.now() - had.at < PREWARM_FRESH_MS ? had.p : null;
}

function prewarmRowOf(e) {
  if (e.pointerType !== "mouse" || !e.target || !e.target.closest) return null;
  const row = e.target.closest("#term-list .card.tab[data-id]");
  return row && !row.classList.contains("cold") ? row : null;
}
document.addEventListener("pointerover", e => {
  const row = prewarmRowOf(e);
  if (!row) return;
  clearTimeout(prewarmTimer);
  const id = row.dataset.id;
  if (typeof termTask !== "undefined" && termTask && termTask.id === id) return;
  prewarmTimer = setTimeout(() => prewarmCard(id), PREWARM_DWELL_MS);
});
document.addEventListener("pointerout", e => {
  const row = prewarmRowOf(e);
  if (row && !row.contains(e.relatedTarget)) clearTimeout(prewarmTimer);
});

// The ended group's open rooms (see termEndedHTML). Defined up here because prefLive below reads it at load.
const TERM_ENDED_KEY = "atrium.termended";
const CLOSED_TAG = "atrium:closed";
const termClosedGone = t => !t.supervised && (t.tags || []).includes(CLOSED_TAG);

// What the list shows: the drawer's chips. A doer is an agent-launched session, tagged `origin:agent` by the hub
// (isDoer, js/cardrules.js).
function clearLegacyHideKey() {
  try {
    ["atrium.hidedoers", "atrium.hideagents", "atrium.hidesubagents", "atrium.termtray", "atrium.showstopped"]
      .forEach(k => { localStorage.removeItem(k); localStorage.removeItem(k + ".mobile"); });
  } catch (e) {}
}
clearLegacyHideKey();

// The one switch for hidden minions, read by `cardHidden` at call time. The board and the stack draw from the same key,
// so a change repaints them too.
function repaintMinionViews() {
  const tab = document.querySelector(".tab.on");
  const view = tab && tab.dataset.view;
  if (typeof repaintLists === "function" && view !== "terms" && view !== "chat") repaintLists();
}

function toggleTermShow(id) {
  if (!TERM_CHIPS.includes(id)) return;
  termShowFlip(id, typeof foldedColumns === "function" ? foldedColumns() : null);
  paintTermShow();
  renderTermList();
  if (id === "minions") repaintMinionViews();
}

// The chips, painted on change and once at load. The counts are written into them by `renderTermList`, so the button
// under the pointer is not replaced every poll.
function paintTermShow() {
  const el = document.getElementById("term-show");
  if (!el) return;
  const on = termShow();
  el.innerHTML =
    fdChip("paused", on.has("paused"), "toggleTermShow('paused')",
      "cards with no agent running that you can resume: ones you paused, and idle ones that were parked", "paused") +
    fdChip("dead", on.has("dead"), "toggleTermShow('dead')",
      "pinned rows whose session has exited, and the ended group. a click starts one again", "dead") +
    fdChip("subagents", on.has("subagents"), "toggleTermShow('subagents')",
      "off: a parent's subagents are folded under it, with a count. a count and a ! chip say what needs you. on: parents start open", "subagents") +
    fdChip("minions", on.has("minions"), "toggleTermShow('minions')",
      "off: the throwaway sessions an item launched are left out of every list, here, on the board and in the stack. one that needs you still shows. on: they are listed", "minions") +
    (flagOn("trash") ? `<button onclick="openTrash()" data-v="trash" data-tip="cards you terminated, kept for a few days. undo or delete them for good">trash <i class="pillcount"></i></button>` : "") +
    emptyGroupsChip("terms");
}
prefLive([TERM_SHOW_KEY + "*"], () => { paintTermShow(); renderTermList(); repaintMinionViews(); });

// Which kind of row a card is, to the chips. `live`: a runner is up, or it was joined from the operator's own terminal.
// `paused`: no process, and it can be resumed.



// Is this row cold: no live connection. An idle session at its prompt is still `supervised`, so it is not cold.
function termHeldLine(t) {
  if (!t || t.status !== "needs-permission" || typeof permsLocal === "undefined") return "";
  const p = permsLocal.find(x => x.task_id === t.id);
  if (!p) return "";
  return `<div class="theld" data-tip="held on this request. answer it on the permissions tab or the card"
    ><b>${esc(p.tool || "")}</b> ${esc(p.command || "")}</div>`;
}
// A done that left work out, unchecked or uncommitted: a warning and how many notes. Click opens the details.
function termLeftoverChip(t) {
  // A launched card's leftovers are its launcher's, and a card that works again drops them.
  if (!t || t.status !== "done" || t.spawned_by_id || t.spawned_by) return "";
  const parts = [t.report_dirty ? t.report_dirty + (t.report_dirty === 1 ? " file" : " files") + " not committed" : "",
    t.done_skipped ? "1 skipped" : "", t.done_unverified ? "1 unverified" : ""].filter(Boolean);
  if (!parts.length) return "";
  const tip = parts.join(", ") + ". click for the details";
  return `<span class="chip warn tleft" role="button" tabindex="0" data-tip="${esc(tip)}" data-id="${esc(t.id)}" ` +
    `onclick="event.stopPropagation();openPeek(this.dataset.id,this,'menu')" ` +
    `onkeydown="if(event.key==='Enter'||event.key===' '){event.preventDefault();event.stopPropagation();openPeek(this.dataset.id,this,'menu')}"` +
    `><span class="tleft-i">&#9888;</span> ${parts.length}</span>`;
}
// Live but not attachable: joined from a terminal atrium does not hold.

// A click on a joined row asks what you want, because attaching is the one thing it cannot do: atrium does not hold its
// terminal.
async function joinedClick(id) {
  if (permsLocal.some(p => p.task_id === id)) {
    forgetTerm();
    if (termNarrow()) setTermListOpen(false);
    return;
  }
  let t;
  try { t = await api(`/v1/tasks/${id}`); }
  catch (e) { toast("could not open it", e.message); return; }
  const on = flagOn("takeover");
  const pick = await askUser({
    title: t.display_title,
    body: "This session runs in a terminal atrium does not hold, so it cannot be attached.<br><br>" + (!on ?
      "To move it here, quit it in that terminal, then click <b>resume here</b>. <b>open it here too</b> starts a " +
      "second copy of the same conversation while the first still runs." :
      "<b>end it</b> stops that session and keeps its card to resume later. <b>take it over</b> stops it and " +
      "resumes the same conversation here, in a terminal atrium holds. Anything typed in the other terminal is lost."),
    buttons: [
      { label: "cancel", value: null },
      ...(on ? [{ label: "end it", value: "end" }, { label: "take it over", value: "take" }]
        : [{ label: "resume here", value: "resume", style: "go" }]),
      { label: "open it here too", value: "here" },
      { label: "details", value: "details" },
      { label: "message it", value: "say", style: on ? "go" : "" }
    ]
  });
  if (pick === "details") { openTask(id); return; }
  if (pick === "resume") { resumeHere(id); return; }
  if (pick === "here") {
    try { await api(`/v1/tasks/${id}/resume`, { method: "POST" }); }
    catch (e) { toast("not opened", e.message); return; }
    alsoOpenSet(id, true);
    attachTask(id);
    return;
  }
  if (pick === "end" || pick === "take") {
    try { await api(`/v1/tasks/${id}/move-in` + (pick === "end" ? "?resume=0" : ""), { method: "POST" }); }
    catch (e) { toast(pick === "end" ? "not ended" : "not taken over", e.message); return; }
    if (pick === "take") attachTask(id); else toast("ended", t.display_title);
    return;
  }
  if (pick !== "say") return;
  const text = await askUser({ title: "message " + t.display_title, input: true,
    body: "It is queued and reaches the session when its next turn ends. " +
      "A session sitting idle takes none, so it waits until someone types into that other terminal.",
    buttons: [{ label: "cancel", value: null }, { label: "send", value: true, style: "go" }] });
  if (!text || !String(text).trim()) return;
  let r;
  try {
    r = await api(`/v1/tasks/${id}/message`, { method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text: String(text).trim(), when: "done" }) });
  } catch (e) { toast("not sent", e.message); return; }
  if (r && r.delivered === "undeliverable") { toast("not delivered", r.warning || "nothing can carry it to that session"); return; }
  toast("message waiting", (r && r.warning) || "it reaches " + t.display_title + " when its next turn ends");
  refresh();
}

// Picks a session's conversation up in a terminal atrium holds. The room refuses while the session still runs elsewhere.
async function resumeHere(id) {
  try { await api(`/v1/tasks/${encodeURIComponent(id)}/resume?quit=1`, { method: "POST" }); }
  catch (e) { toast("not resumed", e.message); return; }
  attachTask(id);
}

// Messages queued for a session atrium cannot type to.
function termWaitingChip(t) {
  const n = t.messages_undelivered || 0;
  if (!n || !termJoined(t)) return "";
  const tip = `${n} message${n === 1 ? "" : "s"} not read yet. delivered when its next turn ends`;
  return `<span class="chip tqueued" aria-label="${tip}" data-tip="${tip}">${n} waiting</span>`;
}

// Cards opened here while their outside terminal still runs, whose banner has not been dismissed. Per viewer, so localStorage.
const ALSO_OPEN_KEY = "atrium.alsoOpen";
function alsoOpenRead() {
  try { return JSON.parse(localStorage.getItem(ALSO_OPEN_KEY) || "{}") || {}; } catch (e) { return {}; }
}
function alsoOpenSet(id, on) {
  const m = alsoOpenRead();
  if (on) m[bareId(id)] = 1; else delete m[bareId(id)];
  try { localStorage.setItem(ALSO_OPEN_KEY, JSON.stringify(m)); } catch (e) {}
  paintAlsoOpen();
}
function paintAlsoOpen() {
  const el = document.getElementById("t-also");
  if (el) el.hidden = !(termTask && alsoOpenRead()[bareId(termTask.id)]);
}

// Whether a chip being off is what would take this row out, and only the attached one is spared it: the pane is never
// pulled out from under the operator. Such a row is drawn as it is, with a chip that says why it is still here.

// Whether the list holds this card at all, given the chips. Live rows always, the rest by their chip.

// The sort and the group have controls in two places, the filter drawer and the gear, and one state.

// The sort as a pair rather than a chip that names its own state.
function setTermSort(byActivity) {
  if (sortByActivity !== !!byActivity || termSortStarted) setTermSortMode(byActivity ? "activity" : "name");
}

function termSortHTML() {
  return `<button class="${sortByActivity || termSortStarted ? "" : "on"}" onclick="setTermSort(false)"
        data-tip="alphabetical by name">name</button>
      <button class="${sortByActivity ? "on" : ""}" onclick="setTermSort(true)"
        data-tip="working sessions first, then newest activity, waiting on you breaks a tie"
        >activity</button>
      <button class="${termSortStarted ? "on" : ""}" onclick="setTermSortMode('started')"
        data-tip="newest card first, by when it was started">started</button>`;
}

function paintTermGear() {
  const sort = document.getElementById("gear-term-sort");
  if (sort) setHTML(sort, termSortHTML());
  const drawer = document.getElementById("term-sort");
  if (drawer) setHTML(drawer, termSortHTML());
  if (typeof paintGroupSegs === "function") paintGroupSegs();
}
paintTermShow();
paintTermGear();

// The phone dropdown. On a phone the list is a switcher over the terminal, shut until the trigger is tapped.
let termListOpen = false;
// The `filters` button this replaced kept its own key. 
try { localStorage.removeItem("atrium.termfilters"); } catch (e) {}

// The class the phone stylesheet reads, set from state so a poll's re-render keeps it.
function applyTermDrop(lay) {
  lay.classList.toggle("tl-open", termListOpen);
}

function setTermListOpen(open) {
  termListOpen = !!open;
  const lay = document.getElementById("term-layout");
  if (lay) lay.classList.toggle("tl-open", termListOpen);
  // A frame later, after the layout xterm has to measure.
  requestAnimationFrame(onTermResize);
}
function toggleTermListOpen() { setTermListOpen(!termListOpen); }

// u-023: the card picker of the phone tray (#t-pick in the terminal bar). Same list as the "atrium" row.
function termPickTap() {
  // A card's own window has no list to open, so the picker there is the switcher.
  if (typeof termOnly === "function" && termOnly() && typeof openSwitcher === "function") { openSwitcher(); return; }
  toggleTermListOpen();
  const b = document.getElementById("t-pick");
  if (b) b.setAttribute("aria-expanded", termListOpen ? "true" : "false");
}

// The collapsed trigger: the attached session's name and a caret. Hidden by CSS except on a phone with a terminal
// attached.
function termDropHTML() {
  const t = termTask;
  const label = t
    ? (String(t.display_title || "").trim() || terminalLabel(t) || "this session")
    : "choose a session";
  return `<div class="termdrop">
      <button class="termdrop-cur" onclick="toggleTermListOpen()"
        data-tip="switch session"><span class="tname">${esc(label)}</span
        ><span class="caret">&#9662;</span></button>
    </div>`;
}

function applyTermList() {
  const lay = document.getElementById("term-layout");
  if (!lay) return;
  applyTermDrop(lay);
  // `mini` and `off` mean nothing on a phone, where the list is not beside the terminal.
  const narrow = termNarrow();
  lay.classList.toggle("tl-mini", !narrow && termListMode === "mini");
  lay.classList.toggle("tl-off", !narrow && termListMode === "off");
  lay.style.setProperty("--termw", clampTermW(termListW) + "px");
  const cl = document.getElementById("chat-layout");
  if (cl) cl.style.setProperty("--termw", clampTermW(termListW) + "px");
  const ql = document.getElementById("yq-layout");
  if (ql) ql.style.setProperty("--termw", clampTermW(termListW) + "px");
}

// Puts the bridge across the gutter, level with the attached card. Measured, because the gap, the handle, the list's
// width and the scroll all move.
function bridgeSides() {
  const chat = typeof chatLent !== "undefined" && chatLent;
  return chat
    ? { chat, lay: document.getElementById("chat-layout"), pane: document.getElementById("chat-pane"), live: !!chatId }
    : { chat, lay: document.getElementById("term-layout"), pane: document.getElementById("term-pane"), live: !!term };
}

function placeTabBridge() {
  const first = document.getElementById("tab-bridge");
  if (!first) return;
  const side = bridgeSides();
  // A shut group holding the attached row stands in for it: its heading is the tab.
  // So does a collapsed parent row holding it as a hidden child.
  const cards = [...document.querySelectorAll("#term-list .card.on, #term-list .tgroup.carries, #term-list .card.carries")];
  const bridges = [first, ...first.parentNode.querySelectorAll(".tabbridge.extra")];
  while (bridges.length < cards.length) {
    const b = first.cloneNode(false);
    b.removeAttribute("id");
    b.classList.add("extra");
    bridges[bridges.length - 1].after(b);
    bridges.push(b);
  }
  // The pane wears the attached row's frame, so the row, the bridge and the pane are one outline. Set before the
  // bridges, which reach across it.
  const pane = side.pane;
  const fw = cards.length && side.live ? getComputedStyle(cards[0]).getPropertyValue("--framew").trim() : "";
  if (pane) {
    if (fw) {
      pane.style.setProperty("--framew", fw);
      pane.style.setProperty("--framec", getComputedStyle(cards[0]).borderTopColor);
    } else {
      pane.style.removeProperty("--framew");
      pane.style.removeProperty("--framec");
    }
  }
  bridges.forEach((b, i) => {
    if (i < cards.length) placeOneBridge(b, cards[i], side);
    else b.hidden = true;
  });
}

// The terminals tab's search box and label pills move out of the strip into `#term-head` while the list is full and beside
// the pane, and back to the strip otherwise. Moved only when the place changes, so typing in it keeps its focus.
let termHeadHome = null;
function termHeadPlace() {
  const head = document.getElementById("term-head"), lay = document.getElementById("term-layout");
  const q = document.getElementById("term-q"), match = document.getElementById("term-match");
  const label = document.getElementById("term-label");
  if (!head || !lay || !q || !match || !label) return;
  const fy = document.getElementById("yq-for");
  const on = !termNarrow() && termListMode === "full" && !(typeof chatLent !== "undefined" && chatLent)
    && !document.body.classList.contains("solo");
  if (on && q.parentNode !== head) {
    termHeadHome = { line: q.parentNode, row: label.parentNode, at: label.parentNode.previousSibling, hint: q.placeholder };
    head.append(...(fy ? [fy] : []), q, match, label);
    termHeadHome.row.remove();
    q.placeholder = "filter";
    q.dataset.tip = termHeadHome.hint;
  } else if (!on && q.parentNode === head && termHeadHome) {
    q.placeholder = termHeadHome.hint;
    delete q.dataset.tip;
    termHeadHome.line.append(...(fy ? [fy] : []), q, match);
    termHeadHome.row.append(label);
    termHeadHome.at.after(termHeadHome.row);
  }
  head.hidden = !on;
  lay.classList.toggle("tl-headed", on);
}
addEventListener("resize", () => termHeadPlace());

// Keeps the attached row, and so its bridge, in the list's view after an attach or a render that moved it out. Never on
// a scroll: a row the human scrolled away stays away, and a scroll owed waits until their hand is off the list.
const TERM_HANDS_OFF_MS = 4000;
const termKeep = { id: "", was: false, owed: false, folded: false, hand: -Infinity };

// `row` and `box` are tops and bottoms on screen. Answers whether a scroll is still owed, and how far to scroll now.
function termKeepScroll({ row, box, attached, was, owed, folded, idle }) {
  const above = row.top - box.top, below = row.bottom - box.bottom;
  if (above >= -2 && below <= 2) return { owed: false, by: 0 };
  if (!attached && !owed && (!was || folded)) return { owed: false, by: 0 };
  if (idle < TERM_HANDS_OFF_MS) return { owed: true, by: 0 };
  // The least that shows it, and the top of one taller than the box.
  return { owed: false, by: above < 0 ? above : Math.min(above, below) };
}

// The attached row nearest to being in view, or the shut heading or folded parent that carries its bridge. Null when
// there is no bridge to keep.
function termKeepAt() {
  const side = bridgeSides(), scroll = document.querySelector("#term-list .termscroll");
  if (!scroll || !side.live || termNarrow() || (termListMode === "off" && !side.chat)) return null;
  const s = scroll.getBoundingClientRect();
  if (!s.height) return null;
  const box = { top: side.pane ? Math.max(s.top, side.pane.getBoundingClientRect().top) : s.top, bottom: s.bottom };
  const out = r => Math.max(box.top - r.top, r.bottom - box.bottom, 0);
  const row = [...scroll.querySelectorAll(".card.on, .tgroup.carries, .card.carries")]
    .map(el => el.getBoundingClientRect()).filter(r => r.height).sort((a, b) => out(a) - out(b))[0];
  return row ? { scroll, row, box, shown: out(row) <= 2, id: side.chat ? chatId : (termTask || {}).id || "" } : null;
}

function termKeepShown() {
  const at = termKeepAt();
  if (!at) return;
  const got = termKeepScroll({ row: at.row, box: at.box, attached: at.id !== termKeep.id, was: termKeep.was,
    owed: termKeep.owed, folded: termKeep.folded, idle: performance.now() - termKeep.hand });
  Object.assign(termKeep, { id: at.id, owed: got.owed, folded: false });
  if (got.by) at.scroll.scrollTop += got.by;
}

function termKeepWire(host) {
  const hand = () => { termKeep.hand = performance.now(); termKeep.owed = false; };
  host.addEventListener("wheel", hand, { passive: true });
  host.addEventListener("touchmove", hand, { passive: true });
  // The scrollbar: a press on the box itself and not on a row.
  host.addEventListener("pointerdown", e => { if (e.target.classList.contains("termscroll")) hand(); });
  // A fold the human opened may push the row out, and what they opened is what they want to see.
  host.addEventListener("click", e => { if (e.target.closest(".tgroup, .tkidfold, .endedmore")) termKeep.folded = true; }, true);
}

const FUNNEL_FLARE = 7;

function placeOneBridge(bridge, card, side) {
  side = side || bridgeSides();
  const lay = side.lay;
  if (lay) lay.classList.add("bridged");
  if (card) card.classList.remove("seamless");
  // Nothing attached, or the list is not beside the terminal to begin with.
  // In `off` the list floats OVER the pane, so there is no gutter to cross.
  if (!lay || !card || (termListMode === "off" && !side.chat) || !side.live || document.querySelector("#walk-drawer:not([hidden])")) { bridge.hidden = true; return; }

  const l = lay.getBoundingClientRect();
  // A shut group's heading is moved and sized by less than a device pixel onto whole ones, so the frame it paints and the funnel drawn
  // beside it round the same way, whatever the ratio or the scroll.
  if (card.classList.contains("tgroup") || card.classList.contains("carries")) {
    const dpr = window.devicePixelRatio || 1, was = Number(card.dataset.nudge) || 0;
    // A transition on the heading would animate the height this sets and the one measured below.
    card.style.transition = "none";
    // Measured bare again only when what the height depends on changed, so the inline height is not rewritten every pass.
    const key = [dpr, card.className, card.offsetWidth, getComputedStyle(card).paddingTop, card.textContent, document.fonts && document.fonts.status].join("|");
    if (card.dataset.natkey !== key) {
      card.style.height = card.style.minHeight = "";
      card.dataset.nat = card.getBoundingClientRect().height; card.dataset.natkey = key;
    }
    const h0 = Number(card.dataset.nat), hs = Math.ceil(h0 * dpr - 0.02) / dpr, hv = Math.abs(hs - h0) > 0.02 ? hs + "px" : "";
    if (card.style.height !== hv) card.style.height = card.style.minHeight = hv;
    const top = card.getBoundingClientRect().top - was, to = Math.round(top * dpr) / dpr - top;
    if (Math.abs(to - was) > 0.02) { card.style.top = to + "px"; card.dataset.nudge = to; }
  }
  const c = card.getBoundingClientRect();
  const list = document.getElementById("term-list");
  // Clipped by the box the rows scroll in, not the whole list, so a card
  // scrolled up to the tray's edge loses its bridge there.
  const lr = (list.querySelector(".termscroll") || list).getBoundingClientRect();

  // Every rectangle on a `display: none` subtree is zero, which would read as a card scrolled out of sight. Leave the
  // bridge alone.
  if (!l.width && !l.height) return;

  // Scrolled out of sight, so there is nothing for the bridge to join.
  if (c.bottom <= lr.top + 2 || c.top >= lr.bottom - 2) { bridge.hidden = true; return; }

  const pane = side.pane;
  const p = pane ? pane.getBoundingClientRect() : { left: lr.right };
  // From just inside the card's right edge to the inside of the pane's left
  // border, so it overlaps both and no seam shows at either end.
  const pw = pane ? parseFloat(getComputedStyle(pane).borderLeftWidth) || 1 : 1;
  const dpr = window.devicePixelRatio || 1;
  const snap = v => Math.round(v * dpr) / dpr;
  // The heading is painted inside the scroller, which sits on a whole device pixel of its own.
  const snapIn = (v, origin) => (Math.round(origin * dpr) + Math.round((v - origin) * dpr)) / dpr;
  const funnel = card.classList.contains("tgroup") || card.classList.contains("carries");
  const hfrom = funnel ? snap(c.left) : 0, from = funnel ? snap(c.right - 2) : c.right - 2, to = p.left + pw;
  if (to <= from) { bridge.hidden = true; return; }
  // A row scrolled up past the pane's top has nothing to meet there.
  const ceil = pane ? Math.max(lr.top, p.top) : lr.top;
  if (c.bottom <= ceil + 2) { bridge.hidden = true; return; }

  bridge.hidden = false;
  // Across the heading only: a heading is drawn over its bridge, and a folded parent row would be painted out by it.
  const whole = card.classList.contains("tgroup") && c.top >= lr.top && c.bottom <= lr.bottom;
  if (funnel) card.classList.toggle("seamless", whole);
  const start = whole ? hfrom : from;
  bridge.style.left = (start - l.left) + "px";
  bridge.style.width = (to - start) + "px";
  // A shut group's bridge is a funnel: the heading's height at the heading, FLARE taller each side where it meets the pane.
  // The heading's frame is whole device pixels, and so is the straight run drawn beside it, see `funnelrun`.
  const ct = funnel ? snap(c.top) : c.top, cb = funnel ? snap(c.bottom) : c.bottom;
  const up = funnel ? snap(Math.max(0, Math.min(FUNNEL_FLARE, ct - ceil))) : 0;
  const down = funnel ? snap(Math.max(0, Math.min(FUNNEL_FLARE, lr.bottom - cb))) : 0;
  const top = Math.max(ct - up, ceil), bottom = Math.min(cb + down, lr.bottom);
  bridge.style.top = (top - l.top) + "px";
  bridge.style.height = (bottom - top) + "px";
  bridge.classList.toggle("funnel", funnel);
  if (funnel) {
    const w = to - start, h = bottom - top, bw = parseFloat(getComputedStyle(card).getPropertyValue("--framew")) || 1;
    const hw = from - start, x = hw + (to - from) * 0.4, y0 = Math.max(0, up), y1 = h - Math.max(0, down), sw0 = Math.max(1, Math.floor(bw * dpr + 1e-6)) / dpr, k = sw0 / 2;
    // The straight run is drawn without antialiasing so its edges land on whole device pixels, as the heading's frame
    // does, and only the flare is smoothed, from just inside the run.
    const rx = x + 2, stk = "fill:var(--tabc)";
    bridge.innerHTML = `<svg width="${w}" height="${h}" viewBox="0 0 ${w} ${h}"><polygon style="fill:var(--tabbg)" points="${x},${y0} ${w},0 ${w},${h} ${x},${y1}"/><path style="fill:none;stroke:var(--tabc);stroke-width:${sw0}" d="M${x - 2},${y0 + k} L${x},${y0 + k} L${w},${k} M${x - 2},${y1 - k} L${x},${y1 - k} L${w},${h - k}"/><g class="funnelrun" shape-rendering="crispEdges"><rect style="fill:var(--tabbg)" x="${whole ? 0 : hw}" y="${y0}" width="${whole ? rx : rx - hw}" height="${y1 - y0}"/><rect style="${stk}" x="0" y="${y0}" width="${rx}" height="${sw0}"/><rect style="${stk}" x="0" y="${y1 - sw0}" width="${rx}" height="${sw0}"/></g></svg>`;
  } else if (bridge.firstChild) bridge.textContent = "";
  // The colours are the card's, whatever theme it is wearing.
  const cs = getComputedStyle(card);
  // A skin's card is a gradient, which has no background colour to copy. Its row says what to use.
  const flat = /rgba\(.*,\s*0\)$|transparent/.test(cs.backgroundColor);
  bridge.style.setProperty("--tabbg", flat ? cs.getPropertyValue("--tabbg").trim() || cs.backgroundColor : cs.backgroundColor);
  bridge.style.setProperty("--tabc", funnel ? cs.borderLeftColor : cs.borderTopColor);
  // A worn row's frame says how thick it is in `--framew`, and the bridge's edge has to match.
  bridge.style.setProperty("--tabw", cs.getPropertyValue("--framew").trim() || cs.borderTopWidth);
}

function clampTermW(px) {
  return Math.max(TERMLIST_MIN, Math.min(TERMLIST_MAX, Math.round(px || 0)));
}

// Two buttons, not one cycle, so `mini` can go back to `full`.
const TERM_LIST_MODES = ["off", "mini", "full"];

function setTermListMode(mode) {
  if (!TERM_LIST_MODES.includes(mode) || mode === termListMode) return;
  termListMode = mode;
  try { localStorage.setItem("atrium.termlist.mode", mode); } catch (e) {}
  applyTermList();
  renderTermList();
  // A frame later, after the layout xterm has to measure.
  requestAnimationFrame(onTermResize);
}

// Another window of this browser changed how the list looks: its mode and width, the folded groups, the ended group.
// Read again and drawn the way the control in that window drew it. The chips have their own (see `paintTermShow`).
prefLive(["atrium.termlist.*", "atrium.termfolded", TERM_ENDED_KEY + "*"], () => {
  const mode = localStorage.getItem("atrium.termlist.mode") || "full";
  termListMode = TERM_LIST_MODES.includes(mode) ? mode : "full";
  termListW = Number(localStorage.getItem("atrium.termlist.w")) || 260;
  applyTermList();
  paintTermGear();
  renderTermList();
  requestAnimationFrame(onTermResize);
});

function stepTermList(by) {
  const at = TERM_LIST_MODES.indexOf(termListMode);
  const to = TERM_LIST_MODES[at + by];
  if (to) setTermListMode(to);
}

// Called by the rail, which is the way back from `off`.
function showTermList() { setTermListMode("mini"); }

// Only the directions that go anywhere.
const TL_GRIP = `<svg viewBox="0 0 12 12" width="18" height="18" aria-hidden="true"><path
  d="M1 4L8 11M1 7.5L4.5 11M1 11L1.01 11" fill="none" stroke="currentColor" stroke-width="1.6"
  stroke-linecap="round"/></svg>`;
function termListButtons() {
  const at = TERM_LIST_MODES.indexOf(termListMode);
  let out = "";
  if (at > 0) {
    out += `<button class="termsort tlcycle" onclick="stepTermList(-1)"
      data-tip="${termListMode === "full"
        ? "shrink it to just the names"
        : "hide it, and hover the edge to peek"}" aria-label="narrow the list">${TL_GRIP}</button>`;
  }
  if (at < TERM_LIST_MODES.length - 1) {
    out += `<button class="termsort tlcycle tlwider" onclick="stepTermList(1)"
      data-tip="${termListMode === "off"
        ? "put the list back"
        : "show the whole name"}" aria-label="widen the list">${TL_GRIP}</button>`;
  }
  return out;
}

// Dragging the width. Pointer capture, so the drag survives the pointer leaving the handle.
let gripFrom = 0, gripWas = 0;
function startGrip(e) {
  // The grip drags the list's width beside the terminal. Hidden on a phone.
  if (termListMode === "off" && e.currentTarget.id === "term-grip") return;
  e.preventDefault();
  // The element is held in a local, because `currentTarget` is null once the event has been dispatched.
  const el = e.currentTarget;
  gripFrom = e.clientX;
  gripWas = clampTermW(termListW);
  el.setPointerCapture(e.pointerId);
  el.classList.add("dragging");
  document.body.classList.add("gripping");
  const move = ev => setTermW(gripWas + (ev.clientX - gripFrom));
  const done = () => {
    el.classList.remove("dragging");
    document.body.classList.remove("gripping");
    el.removeEventListener("pointermove", move);
    el.removeEventListener("pointerup", done);
    el.removeEventListener("pointercancel", done);
    saveTermW();
  };
  el.addEventListener("pointermove", move);
  el.addEventListener("pointerup", done);
  el.addEventListener("pointercancel", done);
}

function gripKey(e) {
  const step = e.shiftKey ? 40 : 10;
  if (e.key === "ArrowLeft") { e.preventDefault(); setTermW(termListW - step); saveTermW(); }
  else if (e.key === "ArrowRight") { e.preventDefault(); setTermW(termListW + step); saveTermW(); }
  else return;
}

// The width is set on the element as it moves and written down only when the
// drag ends. A localStorage write per pointermove is a write per frame.
function setTermW(px) {
  termListW = clampTermW(px);
  const lay = document.getElementById("term-layout");
  if (lay) lay.style.setProperty("--termw", termListW + "px");
  // The chat tab borrows the list and the grip, so it carries the same width.
  const cl = document.getElementById("chat-layout");
  if (cl) cl.style.setProperty("--termw", termListW + "px");
  const ql = document.getElementById("yq-layout");
  if (ql) ql.style.setProperty("--termw", termListW + "px");
  // Live, so the terminal reflows under the handle.
  onTermResize();
}

function saveTermW() {
  try { localStorage.setItem("atrium.termlist.w", String(termListW)); } catch (e) {}
}

// The name at eight characters, for the collapsed list. Built from the repo and the branch, because the start of the
// full address is what every entry shares.
function shortLabel(task) {
  if (!task) return "";
  const leaf = s => {
    const segs = String(s || "").replace(/\\/g, "/").split("/").filter(Boolean);
    return segs.length ? segs[segs.length - 1] : "";
  };
  // `atrium:main` is one segment of a label, and the half before the colon is
  // the half worth keeping.
  const base = String(task.repo || "").trim()
    || leaf(task.worktree)
    || leaf(terminalLabel(task) || task.display_title);
  return base.split(":")[0].slice(0, 10);
}

// A session's menu, on a right click in the list or Shift+right click in its terminal.
async function termMenu(e, id) {
  e.preventDefault();
  e.stopPropagation();
  const t = await api(`/v1/tasks/${id}`);
  // The runners, for the resume check: whether a card's runner has resume arguments.
  await loadHarnesses();
  showMenu(e, termMenuItems(id, t));
}

// The items, apart from the drawing so a test and the phone sheet read the same list.
function termMenuItems(id, t) {
  // A finished card has nothing to restart or stop, unless its runner outlived a done report, as a card with no
  // launcher's does.
  const over = ["done", "dead", "paused"].includes(t.status) && !t.supervised;
  const stopped = t.status === "paused";
  return [
    // The one used nearly every time. Only where atrium owns the terminal, since it types the exit keys. A parked
    // card has no process to exit and restart would only do what resume does.
    !over && !t.parked_at && t.supervised ? {
      label: "restart",
      help: "Types the runner's exit keys (claude: ctrl-d twice), waits for it to leave, then starts it again " +
        "on this card, resuming the same conversation with the same model, effort, arguments and settings. " +
        "A runner that will not leave is left running and the card says so. For a fresh conversation use " +
        "new context.",
      act: () => restartCard(id)
    } : null,
    // A stopped card is paused with its request block still up, so resuming lifts the block and starts the runner.
    stopped ? {
      label: "resume",
      help: "Starts this card's runner again and picks the conversation back up where it stopped.",
      limited: !!cannotResume(t),
      tip: cannotResume(t) || "",
      act: () => cannotResume(t) ? toast("cannot resume", cannotResume(t)) : resumePausedCard(id)
    } : t.parked_at ? {
      label: "resume",
      help: "This card is parked, so nothing is running. Starting it again resumes the same " +
        "conversation, and its prompt cache is probably cold, so the first turn runs on a full context.",
      act: () => resumeParked(id)
    } : t.worktree && canResume(t) && !cannotResume(t) ? {
      label: "resume",
      help: "Starts a runner in this card's directory and picks the conversation back up where it stopped. It " +
        "opens where this card was last open.",
      sub: resumeEntries(id, t)
    } : null,
    // Absent while a cycle runs, since a second one would type over the first. A failed cycle may be run again.
    t.supervised && !over && !(t.new_context && t.new_context.step !== "failed") ? {
      label: "new context",
      help: "Asks the session to commit or stash and write everything relevant to its own HANDOFF.<name>.md, " +
        "waits for that turn to end, clears the context, and then tells it to read the file and continue. " +
        "Ctrl+Alt+N in its terminal does the same.",
      act: () => newContext(id)
    } : null,
    typeof walkMenuItem === "function" ? walkMenuItem(t) : null,
    typeof groupItem === "function" ? groupItem(id, t, true) : null,
    typeof outOfGroupItem === "function" ? outOfGroupItem(id, t, true) : null,
    { sep: true },
    // Everything about what this card is, the context limit included (settings-spine.js).
    { label: "settings", act: () => openTask(id) },
    typeof openLookFor === "function" && !t.parked_at ? {
      label: "look…",
      help: "Opens the look page on this card's theme and font, to change them for this card alone.",
      act: () => openLookFor(id)
    } : null,
    { sep: true },
    typeof naCloneItem === "function" ? naCloneItem(id, t) : null,
    // What the board calls paused. It stops the runner and the card keeps its place, hidden from this list unless
    // the paused filter is on. Resume starts it again.
    (t.supervised && !over || stopped && !t.supervised && !t.parked_at) && flagOn("park") ? {
      label: "park",
      help: "Stops this card's process now, so it uses no CPU and no memory. The card stays on the board, dormant, and " +
        "resume starts the same conversation again. Its prompt cache will be cold, so the first turn reads a full context.",
      act: () => oneAtATime("park:" + id, () => parkNow(id))
    } : null,
    t.supervised && !over || t.parked_at && !stopped ? {
      label: "pause",
      help: "Pauses the agent so it can be resumed later. The card stays on the board, and is left out of this " +
        "list unless the paused filter is on.",
      act: () => oneAtATime("pause:" + id, () => patchTask(id, { status: "paused" }).then(refresh))
    } : null,
    // A cold row is only here because it is pinned, so dismissing it is unpinning it.
    !t.supervised && t.pinned ? {
      label: "dismiss",
      help: "Takes this exited terminal out of the list by unpinning it. The card and its history stay on the board.",
      act: () => togglePin(id, false)
    } : null,
    {
      label: flagOn("trash") ? "terminate" : "terminate and clean up", danger: true,
      help: flagOn("trash")
        ? "Stops the agent and moves the card to the trash for 7 days, where it can be restored. A tick in the " +
          "dialog deletes the folder and branch it was working in now instead, here and on the hub, when atrium " +
          "created them. It asks about changes that exist nowhere else."
        : "Stops the agent and removes the folder and branch it was working in, here and on the hub, when atrium " +
          "created them. A worktree it did not create is named first, with a tick that decides whether it goes. " +
          "It asks about changes that exist nowhere else.",
      act: () => cleanUpCard(id, t),
      sub: t && t.throwaway ? undefined : [{
        label: "and don't clean up",
        help: "Stops the session and ends the card. The folder, the branch and any hub branch are left untouched.",
        act: () => endCardKeeping(id, t)
      }]
    }
  ].filter(Boolean);
}

// Attach to a card and land on its shell. Attach first, so the toggle describes the right card.
async function closeShellFor(id) {
  try {
    await api(`/v1/tasks/${id}/shell`, { method: "DELETE" });
  } catch (e) {
    toast("could not close it", e.message);
    return;
  }
  toast("shell closed", "the agent's terminal is untouched");
  refresh();
}

async function openShellFor(id) {
  await attachTask(id);
  // `attachTask` may have raised a popped-out window instead, and then this pane is showing something else.
  if (!termTask || termTask.id !== id) return;
  await showTerminal("shell");
}

// The name is an override, so it survives the runner reconnecting and
// reporting its directory again.
async function renameTask(id, currentName) {
  const name = await askText("rename this session",
    "Shown on the card and in the terminal list. Kept when the runner " +
    "reconnects and reports its own name again.", currentName || "");
  if (name === null) return;
  await patchTask(id, { overrides: { title: name.trim() } });
  refresh();
}

// The card's own context limit (`context_limit_k`, thousands of tokens). Empty clears it, and the hub's limit for its
// harness applies.
async function setTaskContextLimit(id, t) {
  const own = t.overrides && t.overrides.context_limit_k || "";
  const v = await askText("context limit for this card",
    `In thousands of tokens, from 50 to ${(t.context_size && t.context_size.ceiling_k) || 2000}. Now ${limitFrom(t)}. Past it atrium cycles the card's context. ` +
    "This is the card's own setting and wins over the hub's limit for its harness (settings). Leave it empty " +
    "to go back to that.", own);
  if (v === null) return;
  await patchTask(id, { overrides: { context_limit_k: v.trim() } });
  refresh();
}

// Which repository this is, when the answer read off the path is wrong. The override wins over what the launcher
// recorded and over the guess from the worktree.
async function setTaskRepo(id, current) {
  const repo = await askText("which repository is this",
    "Decides where this session sits in the terminal list, which groups by " +
    "forge, org and repo read out of the worktree path. Atrium guesses this " +
    "when nothing told it. Leave it empty to go back to the guess.",
    current || "");
  if (repo === null) return;
  await patchTask(id, { overrides: { repo: repo.trim() } });
  refresh();
}

// Where a session lives, as the path its heading is built from: `terminalLabel` split at the colon, before which is the
// place and after which the leaf.
function termPathOf(t) {
  const p = terminalParts(t);
  const label = terminalLabel(t) || t.display_title || "";
  return { segs: termPlaceOf(t), leaf: p.leaf || label };
}

// The heading is the checkout's git remote and nothing else, so a card with no remote stays ungrouped.
function termPlaceOf(t) {
  const o = originParts(t && t.origin);
  if (!o) return [];
  return [o.host, ...o.org.split("/"), o.repo].filter(Boolean);
}

// The name somebody gave this card, when the path does not already say it. `terminalLabel` never looks at it.
function termExtraName(t) {
  const shown = String((t && t.display_title) || "").trim();
  const base = String((t && t.title) || "").trim();
  if (!shown || shown === base) return "";
  const path = terminalLabel(t) || "";
  return path.toLowerCase().includes(shown.toLowerCase()) ? "" : shown;
}

// What a row reads as, for deciding whether two of them read the same.
function termRowName(t) {
  const extra = termExtraName(t);
  const path = terminalLabel(t) || (t && t.display_title) || "";
  return extra ? path + " " + extra : path;
}

// Two rows that read the same cannot be chosen between, so sessions with one label get a suffix: the runner when that
// differs, else a short id.
let termSuffix = new Map();

function termNoteDuplicates(tasks) {
  const by = new Map();
  for (const t of tasks) {
    const k = termRowName(t);
    if (!k) continue;
    if (!by.has(k)) by.set(k, []);
    by.get(k).push(t);
  }
  const out = new Map();
  for (const group of by.values()) {
    if (group.length < 2) continue;
    // Only when the runner tells every one of them apart.
    const runners = new Set(group.map(t => String(t.runner || "").trim()));
    const byRunner = runners.size === group.length && !runners.has("");
    for (const t of group) {
      out.set(t.id, byRunner
        ? ` (${String(t.runner).trim()})`
        : ` (${String(t.id).slice(-4)})`);
    }
  }
  termSuffix = out;
}

// The strip as a tree of headings, so a shared prefix is said once and the rows keep the part that differs.
function termTree(list) {
  const root = { name: "", rows: [], kids: new Map() };
  for (const t of list) {
    const { segs } = termPathOf(t);
    let node = root;
    for (const seg of segs) {
      if (!node.kids.has(seg)) node.kids.set(seg, { name: seg, rows: [], kids: new Map() });
      node = node.kids.get(seg);
    }
    node.rows.push(t);
  }
  const condense = node => {
    for (const [key, kid] of node.kids) {
      let k = kid;
      while (!k.rows.length && k.kids.size === 1) {
        const [only] = k.kids.values();
        k = { name: k.name + "/" + only.name, rows: only.rows, kids: only.kids };
      }
      condense(k);
      node.kids.set(key, k);
    }
  };
  condense(root);
  return root;
}


// A card whose ground is dark gets `.dk`, which brings its star and pie to the tile's text colour. CSS cannot read a ground that
// a skin, a selected colour or a worn theme sets, so this reads it back. Run when the list is drawn and when the skin changes.
let termToneProbe = null;
function termTone(root) {
  const cards = [...(root || document).querySelectorAll(".term-list .card")];
  // one probe outside the list, so reading a row never writes into it
  if (!termToneProbe) {
    termToneProbe = document.createElement("span");
    termToneProbe.style.cssText = "position:fixed;left:-9999px;visibility:hidden;pointer-events:none";
    document.body.appendChild(termToneProbe);
  }
  const grounds = cards.map(c => {
    const cs = getComputedStyle(c), own = c.classList.contains("on") && !c.classList.contains("bare") && !c.classList.contains("plain");
    termToneProbe.style.backgroundColor = (own && cs.getPropertyValue("--tabbg").trim()) || cs.getPropertyValue("--card-0").trim() || "transparent";
    return (getComputedStyle(termToneProbe).backgroundColor.match(/[\d.]+/g) || []).map(Number);
  });
  cards.forEach((c, i) => {
    const m = grounds[i];
    if (m.length >= 3) c.classList.toggle("dk", 0.299 * m[0] + 0.587 * m[1] + 0.114 * m[2] < 140);
  });
}

// The one state slot, beside the runner mark: the spinner while it works, else the pie while the cache is warm with a
// refresh coming, else the snowflake.
function termStateSlot(t) {
  if (dormantOn(t)) return `<span class="tstate"><span class="dmark"></span></span>`;
  if (workingNow(t)) return `<span class="tstate"><i class="tkidspin"></i></span>`;
  const chip = typeof keepaliveChip === "function" ? keepaliveChip(t) : "";
  if (/class="chip keepalive cache[^"]*\bpie\b/.test(chip)) return `<span class="tstate">${chip}</span>`;
  return `<span class="tstate">${typeof kaTitleMark === "function" ? kaTitleMark(t) : ""}</span>`;
}

// One entry in the switcher: a board card, with the same class. `deep` says a heading above already names the place.

// `termInheritedTheme` and `termRowWear` moved to js/themes.js, which the phone list reads too.

// A parked card shows as asleep, and only with the park flag on. With it off a parked row fades as a cold one.


function termRow(t, deep, kid, inherit, plain) {
  // The entry wears its own terminal's colours, so the list reads as tabs onto the panes.
  const on = termTask && t.id === termTask.id;
  // A collapsed parent holding the attached card stands in for it and carries its bridge, as a shut group does
  // (`termGroupHead`).
  const carries = !on && termKidTotal(t) > 0 && termKidsShut(t) && termHoldsOn(t);
  const wear = carries ? termRowWear(termTask) : termRowWear(t, inherit);
  if (on) themeTrace("row", t);
  const style = wear.vars;
  const full = terminalLabel(t) || t.display_title;
  const leaf = termPathOf(t).leaf;
  const tail = termSuffix.get(t.id) || "";
  // The name leads and the address follows, because every session in one checkout has the same address.
  const path = (deep ? leaf : full) || "";
  const lead = cardLead(t, "terms");
  const named = lead.main;
  const primary = (named || path) + tail;
  const secondary = named ? path : "";
  // The hover keeps the whole address and the name whatever the row had room to draw.
  const hover = named ? (lead.other ? named + " · " + lead.other : named) + " · " + full + tail : full + tail;
  // Kept against the filter: the open pane is never hidden (`termKept`). Not drawn grey, because grey means the filter
  // would take the row out.
  const keptOpen = on && termCold(t) && termKept(t, termShow());
  const keptWord = attachIsInFlight(t.id) ? "opening" : "attached";
  const keptChip = keptOpen
    ? `<span class="chip accent kept" aria-label="${keptWord}. the filter would hide it" data-tip="${
      keptWord === "opening" ? "being started again here, so the filter keeps it listed"
        : "open in the pane, so the filter keeps it listed"}">${keptWord}</span>` : "";
  const dormantChip = `<span class="chip dchip" data-tip="parked: nothing is running, no cpu and no memory. resume picks the same conversation up">dormant</span>`;
  const allKids = termKids.get(t.id) || [];
  const shut = termKidTotal(t) > 0 && termKidsShut(t);
  // A fold hides every child, one that needs you included: the warn chip on the parent is the signal (`termKidsToggle`).
  const shown = shut || plain ? [] : allKids;
  const down = themeSource(t) || (inherit && termTintOf(inherit));
  const kids = shown.map(k => termRow(k, false, true, down)).join("");
  return `
    <div class="card tab ${on ? "on" : ""}${carries ? "carries" : ""}${kid ? " kid" : ""}${
           // COLD, NOT GONE. Only ever a pinned row, since an unpinned one
           // without a runner is not drawn at all. Greyed rather than removed
           // so the bucket keeps the shape you gave it, and it still answers
           // a click: there is nothing to attach to, so it offers to start
           // the session again where it was.
           termCold(t) && !keptOpen ? " cold" : keptOpen ? " kept" : ""}${dormantOn(t) ? " dormant" : ""}${waitRowCls(t)}${!kid && !plain && termAgeOrder() ? " noreorder" : ""}${wear.cls}${newCardClass(t)}"
         data-id="${t.id}"${kid || plain ? "" : termAgeOrder() ? "" : ` draggable="true"`}
         data-tip="${esc(hover + (termCold(t) ? (t.parked_at ? "\nparked after sitting idle. resume it from the right-click menu"
           : "\nthis one has exited. resume it from the right-click menu") +
           (keptOpen ? "\nthe filter would hide it, but it is open in the pane, so it stays until you switch away" : "")
           : t.starting && !t.supervised ? "\natrium is starting this one. its runner is not up yet"
           : termJoined(t) ? "\njoined from your own terminal. atrium cannot attach to it. click for what you can do" : ""))}"
         style="${style}"
         ${plain ? "" : `onclick="${termJoined(t) ? `joinedClick('${t.id}')` : `attachTask('${t.id}')`}"
         oncontextmenu="termMenu(event, '${t.id}')"`}>
      ${ctxLine(t)}
      <div class="card-line">
        <div class="title">
          <span class="pin ${t.pinned ? "on" : ""}"
            aria-label="${t.pinned ? "always here. click to unpin" : "keep this here"}"
            data-tip="${t.pinned ? "always here. click to unpin" : "keep this here"}"
            ${plain ? "" : `onclick="event.stopPropagation();togglePin('${t.id}', ${!t.pinned})"`}
            >${t.pinned ? "&#9733;" : "&#9734;"}</span>${termStateSlot(t)}<span
            class="tstack"><span
            class="tname${secondary ? "" : " aspath"}"
            >${esc(primary)}</span>${
              // Where it lives, under the name and dimmed. Only when the name is
              // its own: an unnamed card already shows the address as its name,
              // so a second copy of it under itself says nothing.
              secondary
                ? `<span class="tpath">${esc(secondary)}</span>`
                : ""
            }</span>
        </div>
        ${termRowChips(t, keptChip + (dormantOn(t) ? dormantChip : ""))}${plain ? "" : termKidsToggle(t, termKidTotal(t), termKidTotal(t) - shown.length, shut)}
      </div>${termHeldLine(t)}
    </div>${kids ?`<div class="tkids">${kids}</div>` : ""}`;
}

// The spawned cards drawn under each parent row, by parent id. Rebuilt on every render by `termNest`.
let termKids = new Map();
// The same, over every card the list could hold, drawn or not: a chip, the search or a cold row can leave a parent's
// children out of `termKids`, and the parent still has them. The popup's children section reads these (`termChildInfo`).
let termKidsPool = new Map();
// The count on a row is what expanding it shows, so hidden children are not counted.
function termKidTotal(t) { return termKidsCount(t.id, () => true); }

// A parent's fold lives in the same list as the group folds, keyed by the bare id so a room-set change keeps it. It
// records what differs from the default, which the subagents chip sets.
function termKidsKey(t) { return cardKidsKey(t); }
function termKidsShut(t) { return termSubsOn() ? isFolded(termKidsKey(t)) : !isFolded(termKidsKey(t)); }

// Is the human owed something by this card. A worker that ended its turn for the agent that launched it is needs-input
// too, but it is waiting on that agent.
function termOwesHuman(t) {
  if (!t || !isWaiting(t)) return false;
  if (t.status === "needs-permission" || isBlocker(t) || isStuck(t)) return true;
  return cardHasOpenQuestion(t) && !(t.seen && t.seen.seen_via === "launcher");
}

// How many cards under this one, at any depth, satisfy `pred`.
function termKidsCount(id, pred, kids) { return cardKidsCount(id, pred, kids || termKids); }

// What the row's badges mean, for the popup's children section. `pool` is every card and `t` the parent. The visible
// tree is the one the list draws, so its counts are the row's.
function termChildInfo(t, pool) {
  const cards = (pool || []).filter(c => !c.offline);
  const show = termShow();
  const every = termNest(cards).kids;
  const direct = every.get(t.id) || [];
  if (!direct.length) return null;
  const visible = termNest(cards.filter(c => c.id === t.id || termListed(c, show))).kids;
  const shown = visible.get(t.id) || [];
  const shownIds = new Set(shown.map(c => c.id));
  const hidden = direct.filter(c => !shownIds.has(c.id));
  const waiting = collectKids(t.id, termOwesHuman, visible);
  const paused = hidden.filter(cardPaused).length;
  const all = collectKids(t.id, () => true, every);
  const bucket = c => cardPaused(c) ? "paused" : termOwesHuman(c) ? "need" : workingNow(c) ? "working" : cardLive(c) || c.supervised ? "move" : "ended";
  const by = { need: [], working: [], move: [], paused: [], ended: [] };
  all.forEach(c => by[bucket(c)].push(c));
  by.ended.sort((a, b) => cardIdleSeconds(a) - cardIdleSeconds(b));
  return { total: all.length, shown: shown.length, hidden: hidden.length, paused, dead: hidden.length - paused,
    running: by.working.length, waiting, by,
    // What the popup lists: who needs you, who is working, whose move it is, then the last few that ended.
    list: by.need.concat(by.working, by.move, by.ended.slice(0, 3)) };
}
// The cards under `id`, at any depth, that satisfy `pred`.
function collectKids(id, pred, kids) {
  return (kids.get(id) || []).flatMap(k => (pred(k) ? [k] : []).concat(collectKids(k.id, pred, kids)));
}

// The chevron on a parent row. A button, for the keyboard. Folded, it counts the cards under it, how many run and how
// many need the human.
function termKidsToggle(t, total, hidden, shut) {
  if (!total) return "";
  const run = shut ? termKidsCount(t.id, workingNow) : 0;
  const wait = shut ? termKidsCount(t.id, termOwesHuman) : 0;
  const base = shut ? "show the cards this one launched" : "hide the cards this one launched";
  const say = [run && run + " running", wait && wait + " need" + (wait === 1 ? "s" : "") + " you"].filter(Boolean);
  const tip = shut ? `${total} under this one${say.length ? ": " + say.join(", ") : ""}. click to show them` : base;
  return `<button type="button" class="tkidfold${shut ? " shut" : ""}${run ? " running" : ""}" aria-expanded="${shut ? "false" : "true"}"
    aria-label="${tip}" data-tip="${tip}"
    onclick="event.stopPropagation();toggleKids('${t.id}')"
    ><span class="tcaret">${shut ? "&#9656;" : "&#9662;"}</span>${shut ? `<span class="chip tkidn">${total}</span>${
      run ? `<span class="chip tkidrun"><i class="tkidspin"></i>${run}</span>` : ""}${
      wait ? `<span class="chip warn tkidwait">${wait}&#8239;!</span>` : ""}` : ""}</button>`;
}

function toggleKids(id) {
  cardKidsToggle(id, foldedColumns());
  repaintLists();
}

// A second window follows, as the grouping does. The browser fires this in every OTHER window.
addEventListener("storage", e => {
  if (!e.key || e.key === "atrium.folded") repaintLists();
});

function termNest(list) { return cardNest(list); }

// What a row waits on you for, or null: its open questions (the last turn's and atrium asks) and its gate.
function waitsOf(t) {
  if (!t || termCold(t)) return null;
  const s = t.seen;
  const qs = s && s.answered === false ? s.open_questions || [] : [];
  const unread = s && s.answered === false && !qs.length && s.questions_unparsed ? 1 : 0;
  const mine = !!t.ask && !t.ask_peer;
  const n = mine ? Math.max(1, Number(t.asks_open) || 1) : 0;
  const verb = mine && t.ask_verb ? String(t.ask_verb).toLowerCase() : "";
  const acts = verb ? [{ verb, text: t.ask }] : [];
  const asks = mine ? [t.ask].concat(n > 1 ? [`+${n - 1} more`] : []) : [];
  const q = qs.length + unread + (mine ? n : 0);
  if (!q) return null;
  const lines = qs.concat(unread ? ["questions atrium could not read"] : [], asks);
  const tip = [
    q ? q + " question" + (q > 1 ? "s" : "") + ":\n" + lines.map((x, i) => "  " + (i + 1) + ". " + x).join("\n") : "",
    acts.length ? acts.length + " to act on:\n" + acts.map(a => "  " + a.verb + ": " + a.text).join("\n") : ""
  ].filter(Boolean).join("\n\n");
  return { q, a: acts.length, word: acts.length === 1 ? acts[0].verb : String(acts.length), tip };
}

const WAIT_HAND = `<svg viewBox="0 0 16 16" width="11" height="11" aria-hidden="true"><path fill="currentColor"
  d="M7.2 1.6c.6 0 1 .4 1 1V7h.4V2.2c0-.6.4-1 1-1s1 .4 1 1V7h.4V3.4c0-.6.4-1 1-1s1 .4 1 1v6.2c0 3-2.1 5.2-4.9 5.2-1.7 0-3-.7-4-2.1L2.3 9.6c-.4-.5-.3-1.1.2-1.4.5-.3 1.1-.2 1.4.2l1.3 1.7V3.2c0-.6.4-1 1-1 .4 0 .7.2.9.5V2.6c0-.6.4-1 1-1z"/></svg>`;

function waitRowCls(t) { return waitsOf(t) ? " wyou" : ""; }

// The card itself: its terminal, with its ask strip under it, or one click away with the attention flag off.
function waitOpen(id) {
  const a = typeof yqAsks === "function" && yqAsks(lastTasks).find(x => x.card && x.card.id === id);
  if (!a) return attachTask(id);
  if (yqAttn()) return yqOpenAsk(a);
  Object.assign(yqView, { key: a.key, ask: a, mode: "term", at: Date.now(), qi: 0, drop: false, page: 0, sent: null, listed: false });
  attachTask(id);
  yqPaintAsk(true);
}

// The ? for a live row whose card has an open atrium ask or gate, which the last turn's questions do not cover. Off with the wait chip, which says it.
function askMark(t) {
  if (flagOn("waitchip") || termCold(t) || typeof gbAsk !== "function") return "";
  const a = gbAsk(t);
  if (!a) return "";
  const tip = a.verb.toLowerCase() + ": " + a.why;
  return `<span class="chip warn questions" aria-label="${esc("waiting on you. " + tip)}" data-tip="${esc(tip)}">?</span>`;
}

function waitChip(t) {
  if (!flagOn("waitchip")) return "";
  const w = waitsOf(t);
  if (!w) return "";
  const id = esc(t.id);
  const q = w.q ? `<span class="wq">? ${w.q}</span>` : "";
  const a = w.a ? `<span class="wa">${WAIT_HAND}${esc(w.word)}</span>` : "";
  return `<span class="chip wchip wtip${w.q ? " hasq" : ""}${w.a ? " hasa" : ""}" role="button" tabindex="0" data-tip="${esc(w.tip)}"
    aria-label="${esc("waiting on you. " + w.tip)}"
    onclick="event.stopPropagation();waitOpen('${id}')"
    onkeydown="if(event.key==='Enter'||event.key===' '){event.preventDefault();event.stopPropagation();waitOpen('${id}')}"
    >${q}${a}</span>`;
}

// The operator's last answer to one of this card's pages, until the card asks again. See js/verdict.js.
function verdictChip(t) {
  const v = t.verdict;
  if (!v) return "";
  const ok = v.verdict === "approve";
  const tip = (ok ? "you approved " + v.path + " " : v.path + ", ") + new Date(v.at).toLocaleString() + (ok || !v.note ? "" : ": " + v.note);
  return `<span class="chip verdict ${ok ? "v-approve" : "v-try"}" aria-label="${esc(tip)}" data-tip="${esc(tip)}">${ok ? "approved" : "changes requested"}</span>`;
}

// The chips on the right of a terminal row: a held peer message, and the
// popped-out marker. Drawn in one .chips box so a row can carry both.
function termRowChips(t, lead) {
  const held = termHeldChip(t);
  const room = termRoomChip(t);
  const popped = poppedOut(t.id)
    // Says where it is rather than letting you click and wonder why nothing
    // happened. Clicking raises that window.
    ? `<span class="chip accent"
         aria-label="this session is showing in a window of its own. click to raise it" data-tip="this session is showing in a window of its own. click to raise it"
         >&#8599;</span>`
    : "";
  // Unread and unanswered, which is where the operator is looking while workers
  // run. See js/seen.js.
  const stuck = typeof stuckMark === "function" ? stuckMark(t) : "";
  const ncx = typeof newContextChip === "function" ? newContextChip(t) : "";
  // A card atrium is launching has no runner yet, which is not the same as one joined from another terminal.
  const joined = t.starting && !t.supervised ? `<span class="chip">starting</span>`
    : termJoined(t) ? `<span class="chip">joined</span>` : "";
  // The past-the-limit mark, which the strip did not draw. A card cycling its context shows that instead.
  const lim = t.new_context ? "" : ctxWarnMark(t);
  const minion = isMinion(t) ? `<span class="chip" data-tip="a throwaway session an item launched. it is listed because it needs you">minion</span>` : "";
  const landed = t.landed_kept
    ? `<span class="chip warn" aria-label="${esc(t.landed_kept)}" data-tip="${esc(t.landed_kept)}">landed</span>` : "";
  const wk = typeof walkChip === "function" ? walkChip(t) : "";
  const inner = (lead || "") + minion + wk + termLeftoverChip(t) + stuck + newCardChip(t) + lim + ncx + seenChips(t, true, (typeof yqAttn === "function" && yqAttn()) || (flagOn("waitchip") && !termCold(t))) + held + askMark(t) + waitChip(t) + room + popped + joined + termWaitingChip(t) + verdictChip(t) + landed;
  return inner ? `<div class="chips">${inner}</div>` : "";
}

// Which room this card runs in. Nothing with one room attached, where every id is bare and `roomOf` answers "".
function termRoomChip(t) {
  const room = roomOf(t && t.id);
  if (!room) return "";
  return `<span class="chip room" style="--rhue:${roomHue(room)}"
    data-tip="this card runs in room ${esc(room)}"
    >${esc(room)}</span>`;
}

// A pulsing bang when a peer message is held against its sender, and a quiet envelope when it only waits as it was sent
// to. The room holds one while the operator's line has text on it, and retries.
function termHeldChip(t) {
  const a = t && t.activity;
  if (!a || !a.held_peer) return "";
  const secs = Number(a.held_seconds) || 0;
  const count = Number(a.held_count) || 1;
  if (a.held_quiet) {
    return `<span class="chip queued" onclick="event.stopPropagation()"
      data-tip="${esc(termQueuedTip(count, secs, a.held_turn, a.held_escalate_min))}">${termHeldLabel(count)}</span>`;
  }
  return `<span class="chip held" onclick="event.stopPropagation()"
    data-tip="${esc(termHeldTip(count, secs, a.held_for, a.held_turn))}">${termHeldLabel(count)}</span>`;
}

// The drawn envelope of the mail chip (peek-answers.js MAIL_SVG), so it centres against the count the same way.
function termHeldLabel(count) {
  return MAIL_SVG + (count > 1 ? `<span class="mail-n">${count}</span>` : "");
}

// The quiet mark's tooltip: how many, how long, and the one rule that holds
// them.
function termQueuedTip(count, secs, turn, escalateMin) {
  const one = count === 1;
  const why = turn === "runner"
    ? "because this runner does not take input mid-turn"
    : "sent to arrive when the session's turn ends";
  return `${count} ${one ? "message" : "messages"} queued for this agent for ${termHeldAge(secs)}, ${why}. ` +
    `${one ? "It goes" : "They go"} in when the turn ends, or after ${Number(escalateMin) || 15} minutes if the turn runs ` +
    `that long`;
}

// The held chip's tooltip, singular or plural throughout.
function termHeldTip(count, secs, why, turn) {
  const one = count === 1;
  const these = one ? "this message" : "these messages";
  const theTurn = {
    asked: `the session's turn, which ${one ? "it" : "the oldest"} was sent to wait for`,
    runner: "the session's turn, because this runner does not take input mid-turn",
  }[turn] || "the session's turn, which has to end first";
  const blocked = {
    turn: [theTurn, "They go in when the turn ends", "It goes in when the turn ends"],
    dialog: ["a dialog open in this terminal, which typing would answer",
      "Answer the dialog to dequeue " + these],
    line: ["input in this terminal", "Submit your text to dequeue " + these],
  }[why];
  const waited = `${count} ${one ? "message has" : "messages have"} been waiting to be delivered to this agent ` +
    `for ${termHeldAge(secs)}`;
  // "new-context" is a card cycling its context, and "" or anything unknown is a hold the daemon cannot name,
  // so neither is the operator's line.
  if (why === "new-context") {
    return `${waited} and ${one ? "is" : "are"} held while a new-context cycle is in progress. ` +
      `${one ? "It goes" : "They go"} in after its wake prompt`;
  }
  if (!blocked) return `${waited} and ${one ? "is" : "are"} about to be retried`;
  const todo = one && blocked[2] ? blocked[2] : blocked[1];
  return `${waited} and ${one ? "is" : "are"} blocked by ${blocked[0]}. ${todo}`;
}

// The held age in full, hours, minutes and seconds, with the leading zero units
// left off: 16s, 2m 5s, 1h 0m 3s.
function termHeldAge(secs) {
  secs = Math.max(0, Math.floor(secs));
  const h = Math.floor(secs / 3600), m = Math.floor(secs % 3600 / 60), s = secs % 60;
  if (h) return `${h}h ${m}m ${s}s`;
  if (m) return `${m}m ${s}s`;
  return `${s}s`;
}

// The whole strip, everything under where it lives. Pinned rows are a bucket at the top.
function termGroupsHTML(list) {
  const folded = termFolded();
  // The board's grouping, on the strip: `grouper` and `groupingPrefs` are read here and not copied. Grouping by project
  // is drawn as this strip's own tree.
  const p = typeof groupingPrefs === "function" ? groupingPrefs("terms") : null;
  const g = typeof grouper === "function" ? grouper("terms") : null;
  // Off means a flat list. `grouper()` also answers null for a mode this strip draws its own way, so off is asked about
  // first.
  if (p && !p.on) return list.map(t => termRow(t, false)).join("");
  if (!g || !p || (p.mode === "project" && !String(p.by || "").trim())) {
    return termNodeHTML(termTree(list), 0, "", folded);
  }
  return termFlatGroupsHTML(list, g, folded);
}

// One heading per group, in the grouper's own order. A card can land in several groups, so rows are collected and not
// partitioned.
function termFlatGroupsHTML(list, g, folded) {
  const by = new Map();
  for (const t of list) {
    let names = [];
    try { names = g.of(t) || []; } catch (e) { names = []; }
    if (!names.length) names = [""];
    for (const n of names) {
      const key = String(n ?? "");
      if (!by.has(key)) by.set(key, []);
      by.get(key).push(t);
    }
  }
  if (typeof seedGroups === "function") seedGroups(by, g);
  const names = [...by.keys()].sort((a, b) => {
    try { return g.cmp(a, b); } catch (e) { return a.localeCompare(b); }
  });
  return names.map(name => {
    // The same word the tree uses for no name.
    const shown = name || "uncategorized";
    const at = "g:" + shown;
    // An empty group starts shut, and `open:` + the heading records somebody opening it.
    const nobody = by.get(name).length === 0;
    const off = nobody ? !folded.has("open:" + at) : folded.has(at);
    // A group you made is a drop target, see `wireTermDrag`. Its rows keep the strip's sort.
    const mine = g.handOrdered && name && name !== UNTAGGED;
    // The group's colour, from the same `groupHue` the stack and the board read.
    const hue = name && typeof groupHue === "function" ? groupHue(name) : null;
    const style = hue === null ? "" : ` style="--ghue:${hue}"`;
    // The heading takes the board's group menu on a right click. `untagged` is no group and gets none.
    const menu = name && name !== UNTAGGED ? name : "";
    const head = termHeading(shown, at, termRowsCount(by.get(name)), off, menu, style, mine, by.get(name), nobody);
    if (off) {
      if (mine) termFoldedRows.set(name, by.get(name));
      return head;
    }
    const rows = by.get(name);
    // `untagged` in custom mode is where a row is dragged to take it OUT of
    // the group it came from. See `wireUngroupDrop`.
    const out = g.handOrdered && name === UNTAGGED ? ` data-ungroup="1"` : "";
    return head + `<div class="tnest${hue === null ? "" : " hued"}"${style}${out}${
      mine ? ` data-group="${esc(name)}"` : ""}>${rows.length
      ? rows.map(t => termRow(t, false)).join("") : emptyGroupHint(shown)}</div>`;
  }).join("");
}

// Is this card filed into one of your groups. A pinned card is drawn in the pinned bucket, and in custom mode also
// under each named group.
function termFiled(t) {
  const g = typeof grouper === "function" ? grouper("terms") : null;
  if (!g || !g.handOrdered) return false;
  try { return g.of(t).some(n => n && n !== UNTAGGED); } catch (e) { return false; }
}

// A drag moves rows by hand, so the DOM can disagree with the markup last painted, and `setHTML` would skip the
// repaint. Forget it first.
function repaintTermList() {
  const host = document.getElementById("term-list");
  if (host) host.__paintedFrom = null;
  renderTermList();
}

// Which groups are folded, kept in this browser and keyed by path, because it is how somebody is reading the list right
// now.
const TERM_FOLDED = "atrium.termfolded";

function termFolded() {
  try { return new Set(JSON.parse(localStorage.getItem(TERM_FOLDED) || "[]")); }
  catch (e) { return new Set(); }
}

function toggleTermGroup(path, empty) {
  const folded = termFolded();
  if (empty) path = "open:" + path;
  if (folded.has(path)) folded.delete(path);
  else folded.add(path);
  try { localStorage.setItem(TERM_FOLDED, JSON.stringify([...folded])); } catch (e) {}
  renderTermList();
}

// A group heading. The control is only as wide as the caret and the name, so a click on the empty space beside it folds
// nothing.
function termHeading(name, path, count, folded, group, style, movable, rows, empty) {
  const total = termTotals.get(path);
  const shown = total > count ? `${count}/${total}` : `${count}`;
  const tip = total > count ? ` (${total - count} hidden by the search)` : "";
  // A group name is free text, and HTML escaping is not JavaScript escaping: an apostrophe would close the quoted
  // argument.
  const arg = esc(path).replace(/'/g, "&#39;");
  const menu = group && typeof groupMenu === "function"
    ? ` oncontextmenu="groupMenu(event, '${esc(group).replace(/'/g, "&#39;")}')"` : "";
  const how = movable ? ". drag to move it, right click to rename, remove or recolor it"
    : group ? ". right click to recolor it. groups reorder by hand in the custom grouping" : "";
  // A shut group holding the attached session carries its bridge. See `placeTabBridge`.
  const carries = folded && rows && rows.some(termHoldsOn);
  // It wears the attached row's colours, so the heading, the bridge and the pane frame are one colour.
  const wear = carries ? termRowWear(termTask) : null;
  const run = folded && rows ? termRunningIn(rows) : 0;
  const asleep = folded && rows ? rows.filter(dormantOn).length : 0;
  if (wear) style = ` style="${(style || "").replace(/^ style="|"$/g, "")};${wear.vars}"`;
  return `<button class="tgroup${style ? " hued" : ""}${movable ? " movable" : ""}${carries ? " carries" + wear.cls : ""}"${style || ""}${
      movable ? ` draggable="true" data-ghead="${esc(group)}"` : ""}
      onclick="toggleTermGroup('${arg}'${empty ? ", true" : ""})"${menu}
      data-tip="${folded ? "show" : "hide"} ${esc(name)}${tip}${how}"
      >${movable ? `<span class="tgrip" aria-hidden="true">&#10303;</span>` : ""}<span
        class="tcaret">${folded ? "&#9656;" : "&#9662;"}</span
      ><span class="tgname">${esc(name)}</span
      ><span class="tgcount">${shown}</span>${
      group && movable ? `<span class="tgadd" role="button" aria-label="new agent in ${esc(group)}" data-tip="new agent in ${esc(group)}" data-gnew="${esc(group)}">+</span>` : ""}${
      asleep ? `<span class="chip tgdorm" data-tip="${asleep} dormant in here"><i class="dmark"></i>${asleep}</span>` : ""}${
      run ? `<span class="chip tkidrun" data-tip="${run} running"><i class="tkidspin"></i>${run}</span>` : ""}</button>`;
}

// How many cards in these rows, or under them at any depth, are running. A folded group draws none of them.
function termRunningIn(rows) {
  const seen = new Map();
  const walk = t => { if (!seen.has(t.id)) { seen.set(t.id, t); (termKids.get(t.id) || []).forEach(walk); } };
  rows.forEach(walk);
  return [...seen.values()].filter(workingNow).length;
}

// Is the attached session this row, or one drawn inside it.
function termHoldsOn(t) {
  return !!termTask && (t.id === termTask.id || (termKids.get(t.id) || []).some(termHoldsOn));
}

// How many rows each heading would hold with nothing hidden, keyed by the same
// path `termHeading` is given. Rebuilt on every render. See `termCountTotals`.
let termTotals = new Map();

// termCountTotals counts each heading over the unfiltered list, keyed as the drawing code keys it: `g:name` for a flat
// grouping, the slash path for the tree, and `uncategorized`.
function termCountTotals(list, kids) {
  const out = new Map();
  const p = typeof groupingPrefs === "function" ? groupingPrefs("terms") : null;
  const g = typeof grouper === "function" ? grouper("terms") : null;
  if (p && !p.on) return out;
  if (!g || !p || (p.mode === "project" && !String(p.by || "").trim())) {
    const walk = (node, path) => {
      const at = node.name ? (path ? path + "/" + node.name : node.name) : "";
      if (at) out.set(at, termCount(node, kids));
      for (const kid of node.kids.values()) walk(kid, at);
    };
    const root = termTree(list);
    walk(root, "");
    out.set("uncategorized", termRowsCount(root.rows, kids));
    return out;
  }
  for (const t of list) {
    let names = [];
    try { names = g.of(t) || []; } catch (e) { names = []; }
    if (!names.length) names = [""];
    for (const n of names) {
      const at = "g:" + (String(n ?? "") || "uncategorized");
      out.set(at, (out.get(at) || 0) + 1 + termKidsCount(t.id, () => true, kids));
    }
  }
  return out;
}

// Rows at this level first, then the levels under it. The root has no name and draws no heading.
function termNodeHTML(node, depth, path, folded) {
  const at = node.name ? (path ? path + "/" + node.name : node.name) : "";
  const isFolded = at !== "" && folded.has(at);
  let out = node.name ? termHeading(node.name, at, termCount(node), isFolded, "", "", false, isFolded && termNodeRows(node)) : "";
  if (isFolded) return out;

  // At the root, loose rows get a heading of their own, or they read as having escaped the grouping.
  const loose = node.name ? "" : (() => {
    if (!node.rows.length) return "";
    if (!node.kids.size) return node.rows.map(t => termRow(t, false)).join("");
    const isOff = folded.has("uncategorized");
    const head = termHeading("uncategorized", "uncategorized", termRowsCount(node.rows), isOff, "", "", false, node.rows);
    if (isOff) return head;
    return head + `<div class="tnest">${node.rows.map(t => termRow(t, true)).join("")}</div>`;
  })();

  // Every level is a heading, including one holding a single row, so the list does not change shape as sessions come
  // and go.
  let inner = node.name ? node.rows.map(t => termRow(t, true)).join("") : "";
  // Headings are always in name order, whatever the rows are sorted by, so they do not move as sessions work.
  for (const kid of [...node.kids.values()].sort((a, b) => a.name.localeCompare(b.name))) {
    inner += termNodeHTML(kid, depth + 1, at, folded);
  }
  // The root has no heading, so it has nothing to indent under and no guide to
  // draw. Wrapping it would push the whole strip right for no reason.
  return node.name ? out + `<div class="tnest">${inner}</div>` : out + inner + loose;
}

// A heading counts its rows and every card nested under them, at any depth, as the folded chevron does.
function termRowsCount(rows, kids) {
  return rows.length + rows.reduce((n, t) => n + termKidsCount(t.id, () => true, kids), 0);
}

// Every row under a heading, at any depth.
function termNodeRows(node) {
  return [...node.rows, ...[...node.kids.values()].flatMap(termNodeRows)];
}

// How many sessions are under a heading, at any depth. A folded group has to
// say what is inside it, or folding loses information rather than hiding it.
function termCount(node, kids) {
  let n = termRowsCount(node.rows, kids);
  for (const kid of node.kids.values()) n += termCount(kid, kids);
  return n;
}

// Sort the strip in place before grouping or rendering. Keeping this separate
// lets test-sort-order.js check stability across different input orders.
function termOrder(tasks) {
  // The rule is js/cardrules.js `cardListOrder`, which the phone list sorts by too. Name leads with display_title, then the address.
  return cardListOrder(tasks, termSortStarted ? "started" : sortByActivity ? "activity" : "name",
    typeof termAgeOrder === "function" && termAgeOrder(), terminalLabel);
}

// A launcher and everything it launched sort as one unit: `cardNestOrder` in js/cardrules.js, shared with the phone list.
function termGroupOrder(sorted, top, kids) {
  return cardNestOrder(sorted, top, kids, termSortStarted ? "started" : sortByActivity ? "activity" : "name",
    typeof termAgeOrder === "function" && termAgeOrder());
}

// The line under the title bar, in words: `5 shown · activity · by project`. The chips say what is in the five.
function termSummary(show, n) {
  const what = n + " shown";
  const g = typeof groupingPrefs === "function" ? groupingPrefs("terms") : { on: false };
  return [what, termSortStarted ? "started" : sortByActivity ? "activity" : "name", groupWords(g)].join(" \u00b7 ");
}

async function renderTermList() {
  // Cheap and idempotent, and it means the mode survives a reload without
  // finding a second place to call it from.
  applyTermList();
  let all = [];
  const readFrom = Date.now();
  try { all = await boardCards(); } catch (e) { return; }
  // The header's count, because this view does not call `renderBoard`.
  if (typeof paintWorking === "function") paintWorking(all);
  // The new-context bar follows the card, or it keeps saying a step that has passed.
  const open = termTask && all.find(t => t.id === termTask.id);
  if (open) {
    if (typeof composeFromList === "function") composeFromList(open, readFrom); else termTask.new_context = open.new_context;
    if (typeof composeBar === "function") composeBar(termTask);
  }
  // And the board's copy of the list, which nothing else sets while this view is showing. The arrival alert reads it.
  lastTasks = all; tasksLoaded = true;
  if (typeof frCardsMoved === "function") frCardsMoved();
  if (typeof pullsTasksMoved === "function") pullsTasksMoved();
  if (typeof trayQuestionsMoved === "function") trayQuestionsMoved();
  if (typeof cacheRefresh === "function") cacheRefresh(all);
  newCardNote(all);
  // The bar's alias, when it changed under the open terminal. See js/alias.js.
  if (typeof followTermAlias === "function") followTermAlias(all);
  // And the "clear the line" notice, from the same list. See js/heldline.js.
  if (typeof followHeldLine === "function") followHeldLine(all);

  // Terminals, and the pinned bucket whether or not it is running. An unpinned row is a live terminal, gone when its
  // runner goes.
  const show = termShow();
  const pool = all.filter(t => !t.offline && !(t.tags || []).some(g => g.startsWith("atrium:trashed:")));
  const tasks = pool.filter(t => termListed(t, show));
  // The badge counts what is actually attachable, since it is a count of live terminals rather than of rows. Over the
  // whole pool, whatever the chips say: the nav badge is a fact about the board, not about how this screen reads it.
  badge("c-term", pool.filter(t => termRowKind(t) === "live" && t.supervised).length);

  // The attached session is gone, so the pane showing it is stale. Driven off the poll, because a socket close can be
  // missed.
  reconcileAttached(tasks);

  // The search narrows what is drawn, except the attached row (`fdAttached`). The chips decided `tasks`, and this
  // decides `shown`.
  const q = fdSearchText("terms");
  const shown = q ? tasks.filter(t => fdAttached(t) || cardMatchesText(t, q)) : tasks;
  termOrder(shown);
  // Spawned cards move under their parent row, so the lists below hold top rows only. See `termNest`.
  const nest = termNest(shown);
  termKids = nest.kids;
  termKidsPool = termNest(all.filter(t => !t.offline)).kids;
  const top = termGroupOrder(shown, shown.filter(t => !nest.nested.has(t.id)), nest.kids);
  // What each heading would hold with nothing searched away, so it can say `7/15`.
  const nestAll = q ? termNest(tasks) : nest;
  // By age every card is in its age bucket, pinned or not, so there is no pinned bucket.
  const gp = typeof groupingPrefs === "function" ? groupingPrefs("terms") : null;
  const byAge = !!(gp && gp.on && gp.mode === "recency");
  termTotals = termCountTotals(tasks.filter(t => !nestAll.nested.has(t.id) && (byAge || !t.pinned || termFiled(t))), nestAll.kids);
  // Before anything is drawn, and over the rows that will BE drawn: a card
  // filtered out above cannot be confused with one on screen.
  termNoteDuplicates(shown);
  const pinnedTasks = byAge ? [] : top.filter(t => t.pinned);
  pinnedNow = pinnedTasks.map(t => t.id);

  const host = document.getElementById("term-list");
  // The phone's collapsed switcher (`termDropHTML`), then the rows in `.termscroll`, a box of their own, so the
  // controls above stay put.
  const endedAll = pool.filter(t => termEnded(t) && !termJustQuit(t));
  const justQuit = pool.filter(t => termJustQuit(t) && !termListed(t, show) && (!q || cardMatchesText(t, q)));
  const ended = show.has("dead") ? (q ? endedAll.filter(t => cardMatchesText(t, q)) : endedAll) : [];
  const deadCold = pool.filter(t => termRowKind(t) === "dead");
  const nestPool = termNest(tasks);
  const counts = {
    paused: pool.filter(t => termRowKind(t) === "paused").length,
    dead: deadCold.length + endedAll.length,
    subagents: nestPool.nested.size,
    minions: pool.filter(isMinion).length
  };
  pillCounts("term-show", counts);
  const listed = shown.length + ended.length;
  fdStatus("terms", {
    summary: termSummary(show, listed + justQuit.length),
    match: q && listed !== tasks.length + (show.has("dead") ? endedAll.length : 0)
      ? `${listed} of ${tasks.length + (show.has("dead") ? endedAll.length : 0)}` : ""
  });
  // Pinned rows the dead chip keeps out of the bucket, so an empty bucket can say why.
  const deadPinned = show.has("dead") ? 0 : deadCold.length;
  termKeep.was = !!(termKeepAt() || {}).shown;
  setHTML(host, typeof yqForOn === "function" && yqForOn()
    ? termDropHTML() + `<div class="termbody"><div class="termscroll yq-list" id="yq-forlist"></div></div>`
    : tasks.length || ended.length || justQuit.length || endedAll.length || deadCold.length
    ? termDropHTML() + `<div class="termbody">` +
      `<div class="termscroll">` +
      (byAge ? "" : termBucketHTML(pinnedTasks, tasks.filter(t => t.pinned).length,
        termFolded().has(PINNED_FOLD), deadPinned)) +
      termGroupsHTML(top.filter(t => byAge || !t.pinned || termFiled(t))) +
      (justQuit.length ? `<div class="termended" data-just-quit>${justQuit.map(termEndedRow).join("")}</div>` : "") +
      termEndedHTML(ended) +
      `</div><div class="tlcorner">${termListButtons()}</div></div>`
    : `<div class="panel"><div class="empty">
         no terminals yet. launch a card, or attach to a running session.
       </div></div>`);

  // A frame later, so it is measured on the layout just written.
  termTone(host);
  termHeadPlace();
  if (typeof yqAttn === "function" && yqAttn()) yqPaint();
  else if (typeof gbPaint === "function") gbPaint();
  requestAnimationFrame(placeTabBridge);
  // Scrolling the rows or rolling the tray moves the attached card under a bridge that does not move with it. One
  // listener on the host, set once.
  if (!host.dataset.bridged) {
    host.dataset.bridged = "1";
    host.addEventListener("scroll", placeTabBridge, { passive: true, capture: true });
    host.addEventListener("transitionend", placeTabBridge);
    termKeepWire(host);
  }
  wireTermDrag(host);
  // After `setHTML`, which threw away the div these buttons live in.
  if (typeof paintGroupSegs === "function") paintGroupSegs();
  // The gear's terminal list section follows the list.
  paintTermGear();
  // A link still being opened sits at the top of the list too (js/link-opening.js).
  if (typeof linkOpeningPaint === "function") linkOpeningPaint();
  termKeepShown();
}

// The ended cards. A card whose session ended stays findable, folded under a heading at the end of the list.
const TERM_ENDED_MAX = 30;
const termEndedMore = new Set();


function termEndedOpen() {
  try { return new Set(JSON.parse(localStorage.getItem(termDeviceKey(TERM_ENDED_KEY)) || "[]")); }
  catch (e) { return new Set(); }
}

function toggleTermEnded(room) {
  const open = termEndedOpen();
  if (open.has(room)) open.delete(room); else open.add(room);
  try { localStorage.setItem(termDeviceKey(TERM_ENDED_KEY), JSON.stringify([...open])); } catch (e) {}
  renderTermList();
}

function termEndedAt(t) { return Date.parse(t.last_activity_at || t.reported_at || "") || 0; }

// How it ended, as the one line a row shows.
function termEndedHow(t) {
  const recap = String(t.recap || "");
  const needs = /(?:^|\n)needs: (.*)/.exec(recap);
  if (t.report_sha) return "done " + String(t.report_sha).slice(0, 8);
  if (needs) return "blocked: " + needs[1].trim();
  const first = recap.split("\n").map(s => s.trim()).find(Boolean);
  if (first) return "report: " + first;
  if (t.outside) return t.status === "dead" ? "its terminal closed" : "quit in its own terminal";
  return t.status === "dead" ? "crashed" : "exited";
}

function termEndedRow(t) {
  const at = termEndedAt(t);
  const when = at ? ago((Date.now() - at) / 1000) + " ago" : "";
  const how = termEndedHow(t);
  const id = String(t.id).replace(/\\/g, "\\\\").replace(/'/g, "\\'");
  const resume = t.worktree && canResume(t) && !cannotResume(t)
    ? `<button class="endedresume" data-tip="start it here on the same conversation" onclick="event.stopPropagation();resumeHere('${esc(id)}')">resume</button>` : "";
  return `<div class="endedrow" data-ended-id="${esc(t.id)}" onclick="openTask('${esc(id)}')"
      oncontextmenu="termMenu(event, '${esc(id)}')">
      <div class="endedmain">
        <span class="endedtitle" data-tip="${esc(t.display_title || t.title || t.id)}">${esc(t.display_title || t.title || t.id)}</span>
        <span class="endedhow" data-tip="${esc(how)}">${esc(how)}</span>
      </div>
      <span class="endedwhen">${esc(when)}</span>${resume}
    </div>`;
}

function termEndedHTML(ended) {
  if (!ended.length) return "";
  const rooms = new Map();
  for (const t of ended) {
    const r = t.room || "";
    if (!rooms.has(r)) rooms.set(r, []);
    rooms.get(r).push(t);
  }
  const open = termEndedOpen();
  return [...rooms.entries()].map(([room, list]) => {
    list.sort((a, b) => termEndedAt(b) - termEndedAt(a));
    const isOpen = open.has(room);
    const all = termEndedMore.has(room);
    const jsRoom = esc(room.replace(/\\/g, "\\\\").replace(/'/g, "\\'"));
    const rows = isOpen ? list.slice(0, all ? list.length : TERM_ENDED_MAX).map(termEndedRow).join("") : "";
    const more = isOpen && !all && list.length > TERM_ENDED_MAX
      ? `<button class="endedmore" onclick="termEndedMore.add('${jsRoom}');renderTermList()">show older (${list.length - TERM_ENDED_MAX})</button>`
      : "";
    const name = rooms.size > 1 || room ? "ended · " + (room || "this room") : "ended";
    return `<div class="termended${isOpen ? " open" : ""}" data-ended-room="${esc(room)}">
      <button class="tgroup endedhead" onclick="toggleTermEnded('${jsRoom}')"
        data-tip="${isOpen ? "hide" : "show"} the cards whose session ended"
        ><span class="tcaret">${isOpen ? "&#9662;" : "&#9656;"}</span
        ><span class="tgname">${esc(name)}</span
        ><span class="tgcount">${list.length}</span></button>
      ${rows}${more}
    </div>`;
  }).join("");
}

// The fold key for the pinned bucket. `*` is not legal in a path, so it cannot collide with a group called `pinned`.
const PINNED_FOLD = "*pinned";

// The pinned ids in the order last drawn. A folded bucket draws no rows, and a drop onto it needs the order.
let pinnedNow = [];

// The pinned bucket: a heading, and the rows in the order somebody put them. Flat, because a tree would override that
// order.
function termBucketHTML(pinned, total, folded, deadHidden) {
  const rows = folded ? "" : pinned.map(t => termRow(t, false)).join("");
  const hidden = total - pinned.length;
  const empty = folded ? "" : hidden > 0
    ? `<div class="empty bucketdrop">${hidden} hidden by the search</div>`
    : deadHidden > 0
    ? `<div class="empty bucketdrop">${deadHidden} dead, behind the dead filter. drag a terminal here to keep it</div>`
    : `<div class="empty bucketdrop">drag a terminal here to keep it</div>`;
  const count = hidden > 0 ? `${pinned.length}/${total}` : `${pinned.length}`;
  const tip = hidden > 0 ? ` (${hidden} hidden by the search)` : "";
  const run = folded ? termRunningIn(pinned) : 0;
  return `<div class="termbucket${folded ? " folded" : ""}" data-bucket="1">
      <button class="tgroup pinnedhead${folded && pinned.some(termHoldsOn) ? " carries" : ""}" onclick="toggleTermGroup('${PINNED_FOLD}')"
        data-tip="${folded ? "show" : "hide"} the pinned terminals${tip}"
        ><span class="tcaret">${folded ? "&#9656;" : "&#9662;"}</span
        ><span class="tgname">pinned</span
        ><span class="tgcount">${count}</span>${run
          ? `<span class="chip tkidrun" data-tip="${run} running"><i class="tkidspin"></i>${run}</span>` : ""}</button>
      ${rows || empty}
    </div>`;
}

// Where a drag started, held because `dataTransfer` cannot be read during
// `dragover` and the drop indicator has to be drawn while the pointer moves.
let termDragID = "";
// And the row itself. A card in two of your groups is drawn twice with one id,
// so the id alone cannot say which of the two is being moved.
let termDragEl = null;

// Dragging a row into the bucket pins it where it lands. Dragging one inside it reorders.
function wireTermDrag(host) {
  host.onmousedown = e => {
    const row = e.button === 0 && termAgeOrder() && e.target.closest(".card.tab:not(.kid)");
    termAgePress = row ? { x: e.clientX, y: e.clientY } : null;
  };
  host.onmousemove = e => {
    if (!termAgePress || !(e.buttons & 1)) { termAgeDragEnd(host); return; }
    if (!termAgeHeld && Math.hypot(e.clientX - termAgePress.x, e.clientY - termAgePress.y) < 5) return;
    termAgeHeld = true;
    host.classList.add("agedrag");
    termSortNote(e, AGE_LOCK_WORDS);
  };
  host.onmouseleave = host.onmouseup = () => termAgeDragEnd(host);
  if (!termAgeEsc) {
    termAgeEsc = e => { if (e.key === "Escape") termAgeDragEnd(document.getElementById("term-list")); };
    document.addEventListener("keydown", termAgeEsc);
  }
  host.querySelectorAll(".card.tab:not(.kid)").forEach(el => {
    el.ondragstart = e => {
      termDragID = el.dataset.id;
      termDragEl = el;
      e.dataTransfer.effectAllowed = "move";
      // Firefox refuses to start a drag with nothing set.
      e.dataTransfer.setData("text/plain", termDragID);
      e.dataTransfer.setData("application/x-atrium-card", termDragID);
      // A folded heading takes the drop across the whole row. A tick later, because changing the layout inside
      // `dragstart` can cancel the drag in Chrome.
      setTimeout(() => { if (termDragEl === el) host.classList.add("rowdrag"); });
    };
    el.ondragend = () => {
      const aborted = !!termDragID;
      termDragID = "";
      termDragEl = null;
      host.querySelectorAll(".dropover").forEach(x => x.classList.remove("dropover"));
      host.querySelectorAll(".tdropslot").forEach(x => x.remove());
      host.querySelectorAll(".tgroup[data-ghead]").forEach(termUnpeek);
      host.classList.remove("rowdrag");
      termSortNote(null);
      // An abandoned drag puts the strip back, or it shows an order that was never written until the next poll.
      if (aborted) repaintTermList();
    };
  });

  host.querySelectorAll(".tnest[data-group]").forEach(wireGroupDrop);
  host.querySelectorAll(".tgroup[data-ghead]").forEach(el => wireHeadDrag(host, el));
  host.querySelectorAll(".tnest[data-ungroup]").forEach(wireUngroupDrop);

  const bucket = host.querySelector(".termbucket");
  if (!bucket) return;

  bucket.ondragover = e => {
    if (!termDragID) return;
    // Without this the browser refuses the drop and the gesture ends in the
    // page's own "no" cursor.
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    bucket.classList.add("dropover");
    const over = e.target.closest(".card.tab:not(.kid)");
    const moving = host.querySelector(`.card.tab[data-id="${termDragID}"]`);
    if (!moving || !over || over === moving) return;
    // Above or below, by which half of the row the pointer is in, or the last position could not be reached.
    const box = over.getBoundingClientRect();
    const after = e.clientY > (box.top + box.height / 2);
    bucket.insertBefore(moving, after ? over.nextSibling : over);
  };
  bucket.ondragleave = e => {
    if (!bucket.contains(e.relatedTarget)) bucket.classList.remove("dropover");
  };
  bucket.ondrop = async e => {
    e.preventDefault();
    bucket.classList.remove("dropover");
    const id = termDragID;
    termDragID = "";
    if (!id) return;
    const moving = host.querySelector(`.card.tab[data-id="${id}"]`);
    // Dropped on the heading or on an empty bucket, over no row. It goes on the end.
    if (moving && !bucket.contains(moving)) bucket.appendChild(moving);
    // Off the DOM when the bucket is open, because that is what the operator sees. A folded one has no rows, so the
    // last drawn order stands.
    const ids = bucket.classList.contains("folded")
      ? pinnedNow.filter(x => x !== id).concat(id)
      : [...bucket.querySelectorAll(".card.tab:not(.kid)")].map(x => x.dataset.id);
    // Bare, because the ids go in the BODY and the hub only untags the path.
    // A tagged id matches no row in the room's store and the order is lost.
    const bare = ids.map(bareId);
    // Painted from the held map at once, the two writes behind it. A refusal puts the pin back.
    const wasPinned = !!(cardRows.get(id) || {}).pinned;
    setPinLocal(id, true);
    host.__paintedFrom = null;
    try {
      // Pinned first and then ordered, because the daemon does not count it in the bucket until the pin.
      await api(`/v1/tasks/${id}`, {
        method: "PATCH", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ pinned: true })
      });
      await api("/v1/tasks/pin-order", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ ids: bare })
      });
    } catch (err) {
      toast("that order did not stick", err.message);
      setPinLocal(id, wasPinned);
    }
    host.__paintedFrom = null;
    refresh();
  };
}

// One of your groups as a drop target. The row gets the group's tag, keeps any other, and the strip's sort places it.
function wireGroupDrop(nest) {
  const name = nest.dataset.group;
  nest.ondragover = e => {
    if (termHeadDrag) return headDragOver(e, name);
    if (!termDragEl) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    nest.classList.add("dropover");
    termDropSlot(nest, name, e);
  };
  nest.ondragleave = e => {
    if (nest.contains(e.relatedTarget)) return;
    nest.classList.remove("dropover");
    nest.querySelectorAll(":scope > .tdropslot").forEach(x => x.remove());
    termSortNote(null);
    const head = nest.previousElementSibling;
    if (nest.classList.contains("tpeek") && !(head && head.contains(e.relatedTarget))) termUnpeek(head);
  };
  nest.ondrop = async e => {
    if (termHeadDrag) return headDrop(e);
    e.preventDefault();
    // The pinned bucket has a drop of its own and this one has already done it.
    e.stopPropagation();
    nest.classList.remove("dropover");
    await fileIntoGroup(name);
  };
}

// The dragged row goes into the group named, keeping any group it was already in, and the strip repaints.
async function fileIntoGroup(name) {
  const el = termDragEl;
  termDragEl = null;
  termDragID = "";
  if (!el) return;
  const id = el.dataset.id;
  const t = lastTasks.find(x => x.id === id);
  const tags = (t && t.tags) || [];
  if (!tags.includes(name)) await patchTask(id, { tags: tags.concat(name) });
  repaintTermList();
}

// Where the dragged row will land, drawn as an empty slot. The sort decides, so it is where `termOrder` puts the card
// and not under the pointer.
function termDropSlot(nest, name, e) {
  let slot = nest.querySelector(":scope > .tdropslot");
  const t = termDragEl && lastTasks.find(x => x.id === termDragEl.dataset.id);
  const rows = [...nest.querySelectorAll(":scope > .card.tab:not(.kid)")];
  const there = rows.map(r => lastTasks.find(x => x.id === r.dataset.id)).filter(Boolean);
  const here = !!t && (there.includes(t) || (t.tags || []).includes(name));
  termSortNote(here ? e : null);
  if (!t || here) { if (slot) slot.remove(); return; }
  const list = termOrder(there.concat(t));
  const next = list[list.indexOf(t) + 1];
  const before = next ? rows.find(r => r.dataset.id === next.id) : null;
  if (!slot) {
    slot = document.createElement("div");
    slot.className = "tdropslot";
    slot.textContent = termSortWords();
  }
  if (slot.parentNode !== nest || slot.nextSibling !== before) nest.insertBefore(slot, before);
}

// Age order cuts the list into age buckets, so there is no hand order to drag a row into.
const AGE_LOCK_WORDS = "order by age disables rearrange";
let termAgePress = null, termAgeHeld = false, termAgeEsc = null;
function termAgeDragEnd(host) {
  termAgePress = null; termAgeHeld = false;
  if (host) host.classList.remove("agedrag");
  termSortNote(null);
}
function termAgeOrder() {
  const gp = typeof groupingPrefs === "function" ? groupingPrefs("terms") : null;
  return !!(gp && gp.on && gp.mode === "recency");
}

function termSortWords() {
  return termSortStarted ? "newest first" : sortByActivity ? "sorted by activity" : "sorted by name";
}

// The badge above the pointer, clear of the drag image, while a row is over its own list. No event hides it.
function termSortNote(e, words) {
  let note = document.getElementById("tdragnote");
  if (!e) { if (note) note.hidden = true; return; }
  if (!note) {
    note = document.createElement("div");
    note.id = "tdragnote";
    document.body.appendChild(note);
  }
  note.textContent = words || termSortWords();
  note.style.left = (e.clientX + 14) + "px";
  note.style.top = (e.clientY - 44) + "px";
  note.hidden = false;
}

// The rows of each folded group of yours as last drawn, so a drag over its heading can open it for a look.
let termFoldedRows = new Map();

// A folded group opens while a row is over it, and folds again after. The stored fold never changes.
function termPeek(head, name) {
  const nest = document.createElement("div");
  nest.className = "tnest tpeek" + (head.classList.contains("hued") ? " hued" : "");
  const hue = head.style.getPropertyValue("--ghue");
  if (hue) nest.style.setProperty("--ghue", hue);
  nest.dataset.group = name;
  const rows = termFoldedRows.get(name) || [];
  nest.innerHTML = rows.length ? rows.map(t => termRow(t, false)).join("") : emptyGroupHint(name);
  head.after(nest);
  wireGroupDrop(nest);
  const caret = head.querySelector(".tcaret");
  if (caret) caret.innerHTML = "&#9662;";
  return nest;
}

function termUnpeek(head) {
  head.classList.remove("dropover");
  const nest = head.nextElementSibling;
  if (!nest || !nest.classList.contains("tpeek")) return;
  nest.remove();
  const caret = head.querySelector(".tcaret");
  if (caret) caret.innerHTML = "&#9656;";
}

// `untagged` as a drop target, in custom mode. The row leaves only the group it was dragged from.
function wireUngroupDrop(nest) {
  nest.ondragover = e => {
    if (!termDragEl) return;
    termDropSlot(nest, "", e);
    if (!termDragEl.closest(".tnest[data-group]")) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    nest.classList.add("dropover");
  };
  nest.ondragleave = e => {
    if (nest.contains(e.relatedTarget)) return;
    nest.classList.remove("dropover");
    nest.querySelectorAll(":scope > .tdropslot").forEach(x => x.remove());
    termSortNote(null);
  };
  nest.ondrop = async e => {
    e.preventDefault();
    e.stopPropagation();
    nest.classList.remove("dropover");
    const el = termDragEl;
    termDragEl = null;
    termDragID = "";
    const from = el && el.closest(".tnest[data-group]");
    if (from) {
      const t = lastTasks.find(x => x.id === el.dataset.id);
      const tags = (t && t.tags) || [];
      const name = from.dataset.group;
      if (tags.includes(name)) await patchTask(el.dataset.id, { tags: tags.filter(x => x !== name) });
    }
    repaintTermList();
  };
}

// The name of the group whose heading is being dragged, or "". Apart from `termDragID` and `termDragEl`, so the two
// kinds of drag are never mistaken for each other.
let termHeadDrag = "";

// A heading of yours, dragged to reorder the groups, with its rows. The drop writes `p.groups`, so the stack and the
// board follow.
function wireHeadDrag(host, el) {
  el.ondragstart = e => {
    termHeadDrag = el.dataset.ghead;
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", termHeadDrag);
    e.dataTransfer.setData("application/x-atrium-card", termHeadDrag);
    el.classList.add("dragging");
  };
  el.ondragend = () => {
    const aborted = !!termHeadDrag;
    termHeadDrag = "";
    el.classList.remove("dragging");
    host.querySelectorAll(".dropover").forEach(x => x.classList.remove("dropover"));
    // Let go anywhere but a heading or a group, and the strip goes back to the
    // order that was written, for the reason an abandoned row drag does.
    if (aborted) repaintTermList();
  };
  el.ondragover = e => {
    if (termHeadDrag) return headDragOver(e, el.dataset.ghead);
    // A FOLDED GROUP TAKES A ROW on its heading and stays folded. An open one takes it in the nest below.
    if (!termDragEl) return;
    let nest = headBlock(el.dataset.ghead).nest;
    if (nest && !nest.classList.contains("tpeek")) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    if (!nest) nest = termPeek(el, el.dataset.ghead);
    el.classList.add("dropover");
    nest.classList.add("dropover");
    termDropSlot(nest, el.dataset.ghead, e);
  };
  el.ondragleave = e => {
    const nest = el.nextElementSibling;
    if (el.contains(e.relatedTarget) || !nest || !nest.classList.contains("tpeek")) return;
    if (!nest.contains(e.relatedTarget)) termUnpeek(el);
  };
  el.ondrop = e => {
    if (termHeadDrag) return headDrop(e);
    const nest = headBlock(el.dataset.ghead).nest;
    if (!termDragEl || (nest && !nest.classList.contains("tpeek"))) return;
    e.preventDefault();
    e.stopPropagation();
    el.classList.remove("dropover");
    fileIntoGroup(el.dataset.ghead);
  };
}

// A group's heading and, when it is open, the nest drawn under it.
function headBlock(name) {
  const host = document.getElementById("term-list");
  const q = CSS.escape(name);
  return {
    head: host.querySelector(`.tgroup[data-ghead="${q}"]`),
    nest: host.querySelector(`.tnest[data-group="${q}"]`)
  };
}

// Over another group: the dragged one goes above it or below it, by which half
// of that group's block the pointer is in, the same rule the rows use.
function headDragOver(e, over) {
  e.preventDefault();
  e.dataTransfer.dropEffect = "move";
  if (!over || over === termHeadDrag) return;
  const from = headBlock(termHeadDrag), to = headBlock(over);
  if (!from.head || !to.head) return;
  const top = to.head.getBoundingClientRect().top;
  const bottom = (to.nest || to.head).getBoundingClientRect().bottom;
  const after = e.clientY > (top + bottom) / 2;
  const parent = to.head.parentNode;
  const anchor = after ? (to.nest || to.head).nextSibling : to.head;
  if (anchor === from.head) return;
  parent.insertBefore(from.head, anchor);
  if (from.nest) parent.insertBefore(from.nest, from.head.nextSibling);
}

// The order is read off the headings on screen. A group in the list that is not drawn keeps its place at the end.
function headDrop(e) {
  e.preventDefault();
  e.stopPropagation();
  const name = termHeadDrag;
  termHeadDrag = "";
  if (!name) return;
  const host = document.getElementById("term-list");
  const drawn = [...host.querySelectorAll(".tgroup[data-ghead]")].map(b => b.dataset.ghead);
  const had = Array.isArray(groupingPrefs().groups) ? groupingPrefs().groups : [];
  const groups = drawn.filter(n => had.includes(n)).concat(had.filter(n => !drawn.includes(n)));
  host.__paintedFrom = null;
  if (groups.join("\n") === had.join("\n")) { renderTermList(); return; }
  setGrouping({ groups });
}

// How long to keep trying to attach to a runner that is not there yet. `/v1/launch` answers before the runner is
// registered, and after a restart the daemon answers before its fixtures start.
const attachRetryFor = 5 * 60 * 1000;
const attachRetryEvery = 700;
// The retry delay grows and is capped, so a quick restart recovers at once and a card that is gone is not hammered.
const attachRetryMax = 8000;
let attachTries = 0;
function attachRetryDelay() {
  const d = Math.min(attachRetryMax, attachRetryEvery * Math.pow(2, attachTries));
  attachTries++;
  return d;
}
// How long a refused attach stays silent. The gap after `/v1/launch` is well under a second, so anything longer is a
// wait worth naming.
const attachRaceFor = 4000;
let attachSince = 0;
// Said once per outage rather than once per attempt. At 700ms a five minute
// wait is four hundred lines of the same sentence.
let attachSaidGone = false;

// The card an attach is in flight for. The cached task list lags the live card, so without this a render tears down the
// attach and starts another, without end.
let attachInFlight = "";
function markAttachInFlight(card) { attachInFlight = card || ""; }
function clearAttachInFlight(card) {
  if (!card || bareId(attachInFlight) === bareId(card)) attachInFlight = "";
}
function attachIsInFlight(card) {
  return !!card && !!attachInFlight && bareId(attachInFlight) === bareId(card);
}

// The attached pane, reconciled against the freshly polled list: re-resolve first, and tear down only if nothing is
// left. A room-set change flips an id between `room~id` and bare, so the card is found by its bare id. It is the same
// card, and its socket stays open.
function reconcileAttached(tasks) {
  keepReconcile(tasks);
  fileViewPrune(tasks);
  if (!termTask) return false;
  const live = tasks.find(t => t.supervised && bareId(t.id) === bareId(termTask.id));
  if (termDeadFor) {
    if (live) openTerm(live);
    return false;
  }
  if (live && live.id !== termTask.id) {
    retagTermId(live.id);
    // The room set changed, which moves the header's height and re-fits the terminal, and the re-fit can leave the
    // cursor misplaced.
    resyncCursorAfterFlip();
  }
  if (!attachIsInFlight(termTask.id) && !live) { clearTermPane(); return true; }
  return false;
}

// A room flip re-attaches the pane once, so the cursor is restored as on a first attach. Once per flip and never from
// the render loop.
let cursorResyncPending = false;
function resyncCursorAfterFlip() {
  if (termOnly() || !term || !termTask) return;
  if (cursorResyncPending) return;
  cursorResyncPending = true;
  // A frame later, so the flip's re-render and its re-fit have settled before the
  // reconnect measures and replays into the pane.
  requestAnimationFrame(() => {
    cursorResyncPending = false;
    if (term && termTask) connectTerm(termTask.id);
  });
}

// A tab return can reflow the grid the way a room flip does and leave the cursor misplaced, so it re-attaches too, but
// only when the grid changed while the tab was hidden.
let preHideGrid = "";
function onTabVisibility() {
  if (document.visibilityState !== "visible") {
    preHideGrid = term ? term.cols + "x" + term.rows : "";
    return;
  }
  const was = preHideGrid;
  preHideGrid = "";
  if (!was || termOnly() || !term || !termTask) return;
  // A frame later, so the return's own fit can run first, then force one. `onTermResize` does nothing when the box did
  // not move.
  requestAnimationFrame(() => {
    if (termOnly() || !term || !termTask) return;
    onTermResize();
    if (term.cols + "x" + term.rows !== was) resyncCursorAfterFlip();
  });
}
document.addEventListener("visibilitychange", onTabVisibility);

function retagTermId(id) {
  if (!termTask || !id || id === termTask.id) return;
  const was = termTask.id;
  rlog("room set changed; re-resolving", was, "to", id);
  termTask.id = id;
  // `termKindFor` keys the runner/shell choice to the attached card; move it so
  // the next open of this card does not read as a different one and reset it.
  if (typeof termKindFor !== "undefined" && termKindFor === was) termKindFor = id;
  // The reload slot, under the id this hub now serves. Not in a solo window, which is addressed by its hash.
  if (!termOnly()) {
    try {
      if (localStorage.getItem("atrium.term") === was) localStorage.setItem("atrium.term", id);
    } catch (e) {}
  }
}

// A reattach after a teardown is scheduled and backs off, never run straight out of the render that noticed, or the two
// feed each other.
let reattachTimer = 0, reattachCard = "", reattachTries = 0;
const reattachMin = 500;
const reattachMax = 8000;
function scheduleReattach(card) {
  if (!card) return;
  // openTerm is already on it, or a reattach for it is already queued. Either
  // way, do not stack a second one.
  if (attachIsInFlight(card)) return;
  // Bare id, for the reason `attachIsInFlight` gives.
  if (reattachTimer && bareId(reattachCard) === bareId(card)) return;
  if (reattachTimer) clearTimeout(reattachTimer);
  reattachCard = card;
  const wait = Math.min(reattachMax, reattachMin * Math.pow(2, reattachTries));
  reattachTries++;
  reattachTimer = setTimeout(() => {
    reattachTimer = 0;
    reattachCard = "";
    waitAndAttach(card);
  }, wait);
}
// Cleared when an attach settles, so the next genuine outage starts from the
// short delay again rather than from wherever a previous flap left the backoff.
function resetReattach() {
  reattachTries = 0;
  reattachCard = "";
  if (reattachTimer) { clearTimeout(reattachTimer); reattachTimer = 0; }
}

// Draw the terminal on the GPU. xterm's fallback is the DOM, a `<span>` per styled run rebuilt every frame, which is
// enormously expensive.
function useWebgl(t) {
  t._atriumGl = null;
  if (typeof WebglAddon === "undefined") return;
  let addon;
  try {
    addon = new WebglAddon.WebglAddon();
  } catch (e) {
    console.warn("no webgl renderer, falling back to the DOM one:", e);
    return;
  }
  addon.onContextLoss(() => {
    console.warn("webgl context lost, falling back to the DOM renderer");
    addon.dispose();
    if (t._atriumGl === addon) t._atriumGl = null;
  });
  try {
    t.loadAddon(addon);
    // Held so a terminal kept out of sight can give its context back and take another on return.
    t._atriumGl = addon;
  } catch (e) {
    console.warn("webgl renderer would not load:", e);
    addon.dispose();
  }
}

// A hidden terminal drawn by xterm's DOM renderer must not redraw on scroll. xterm redraws its selection on every
// scrolled line without looking at whether it is paused.
function holdHiddenRedraw(t) {
  const rs = t && t._core && t._core._renderService;
  if (!rs || typeof rs.handleSelectionChanged !== "function" || !("_isPaused" in rs) || !rs._selectionState) return;
  const real = rs.handleSelectionChanged;
  rs.handleSelectionChanged = function (start, end, columnSelectMode) {
    if (!this._isPaused) return real.call(this, start, end, columnSelectMode);
    this._selectionState.start = start;
    this._selectionState.end = end;
    this._selectionState.columnSelectMode = columnSelectMode;
    this._needsSelectionRefresh = true;
    this._needsFullRefresh = true;
  };
  // xterm runs a paused resize at the next idle moment, a hidden DOM redraw of seconds, so it waits for the unpause.
  const task = rs._pausedResizeTask;
  if (task && typeof task.set === "function" && typeof task.flush === "function") {
    let held = null;
    rs._pausedResizeTask = {
      set(fn) { held = fn; },
      flush() { const fn = held; held = null; if (fn) fn(); }
    };
  }
}

// Gives the GPU context back. The renderer falls to xterm's own, paused while the terminal is hidden, and kept from
// redrawing anyway by `holdHiddenRedraw`.
function dropWebgl(t) {
  const addon = t && t._atriumGl;
  if (!addon) return;
  t._atriumGl = null;
  try { addon.dispose(); } catch (e) {}
}

