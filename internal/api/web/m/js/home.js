// The home: "needs you", the cards waiting on the operator, oldest wait first, and a switch to every card.
//
// A card needs the operator for one or more REASONS, worked out here from the card JSON and the pending permissions:
//   permission  a request is frozen waiting for an answer      (perms, or status needs-permission)
//   questions   its last turn ended on questions nobody answered (seen.open_questions, asks_open)
//   report      a card the operator launched has reported and he has not touched it since (reported_at, human_at)
//   held        a message for the card is held and not just waiting for the turn (activity.held_peer)
//   unseen      a finished turn nobody has read                  (seen.unseen, see js/seen.js)
//   ready       it is waiting for his next prompt                (status needs-input)
// The row shows the most pressing one and says how many more there are. Its age is the OLDEST wait among them.
(function () {
  "use strict";

  const U = window.mUtil;
  const MODE_KEY = "atrium.m.mode";
  const LEAVE_MS = 320;

  // Most pressing first. A frozen agent costs time right now, a finished turn can wait a little.
  const ORDER = ["permission", "questions", "report", "held", "unseen", "ready"];

  function permsFor(card, perms) {
    const bare = window.mNet.bareId(card.id);
    return perms.filter(p => window.mNet.bareId(p.task_id) === bare);
  }

  // What the pending request would run, short enough for a row.
  function permText(p) {
    const cmd = String(p.command || "").split("\n")[0].trim();
    const short = cmd.length > 64 ? cmd.slice(0, 63) + "…" : cmd;
    if (!short) return "wants to use " + U.esc(p.tool || "a tool");
    if (!p.tool || p.tool === "Bash") return "wants to run <code>" + U.esc(short) + "</code>";
    return "wants to use " + U.esc(p.tool) + " <code>" + U.esc(short) + "</code>";
  }

  // What a card waits on you for, as the board's waitsOf counts it (js/terminal-list.js): the last turn's open questions
  // and atrium asks, plus the card's own permission, halt and blocked growlers.
  const CARD_GROWL = ["permission", "halt", "blocked"];
  function waitCount(t) {
    if (!t || t.archived_at || t.offline || runnerGone(t) || t.status === "dead" || t.status === "paused" || t.status === "backlog") return 0;
    const s = t.seen;
    const qs = s && s.answered === false ? s.open_questions || [] : [];
    const unread = s && s.answered === false && !qs.length && s.questions_unparsed ? 1 : 0;
    const mine = !!t.ask && !t.ask_peer;
    const bare = window.mNet.bareId(t.id);
    const gs = window.mStore.growls().filter(g => g.state === "open" && CARD_GROWL.indexOf(g.reason) >= 0 &&
      window.mNet.bareId(g.card || g.card_id || "") === bare).length;
    return qs.length + unread + (mine ? Math.max(1, Number(t.asks_open) || 1) : 0) + gs;
  }

  // The reasons this card needs the operator, each {kind, text (html), since (ms, 0 when unknown)}.
  function reasons(t, perms, now) {
    if (!t || t.archived_at || t.offline) return [];
    if (t.status === "dead" || t.status === "paused" || t.status === "backlog" || runnerGone(t)) return [];
    now = now || Date.now();
    const out = [];
    const mine = permsFor(t, perms || []);
    if (mine.length || t.status === "needs-permission") {
      const first = mine.slice().sort((a, b) => U.ts(a.requested_at) - U.ts(b.requested_at))[0];
      const since = first ? U.ts(first.requested_at) : U.ts(t.waiting_since);
      out.push({
        kind: "permission", since,
        text: mine.length > 1 ? "wants " + mine.length + " permissions" :
          first ? permText(first) : "is waiting for a permission",
      });
    }
    const s = t.seen || {};
    const qs = s.answered === false ? (s.open_questions || []) : [];
    const unparsed = s.answered === false && !!s.questions_unparsed;
    const nq = qs.length || t.asks_open || 0;
    if (nq || unparsed) {
      out.push({
        kind: "questions", since: U.ts(s.questions_at) || U.ts(s.turn_ended_at) || U.ts(t.ask_at),
        text: nq ? "asks " + nq + (nq === 1 ? " question" : " questions") : "asked questions",
      });
    }
    // A report is for the operator only on a card he launched, and only until he has touched it since.
    if (t.spawned_by === "@human" && t.reported_at && U.ts(t.reported_at) > U.ts(t.human_at)) {
      out.push({ kind: "report", since: U.ts(t.reported_at), text: "report waiting" });
    }
    const a = t.activity || {};
    if (a.held_peer && !a.held_quiet && a.held_count > 0) {
      const n = a.held_count;
      out.push({
        kind: "held", since: a.held_seconds ? now - a.held_seconds * 1000 : 0,
        text: n === 1 ? "1 message held for it" : n + " messages held for it",
      });
    }
    if (s.unseen && s.turn_ended_at && !runnerGone(t)) {
      const at = U.ts(s.turn_ended_at);
      const age = U.ago(now - at);
      out.push({ kind: "unseen", since: at,
        text: (age === "now" ? "finished just now" : "finished " + age + " ago") + ", not read" });
    }
    if (t.status === "needs-input" && !out.length && !runnerGone(t)) {
      out.push({
        kind: "ready", since: U.ts(t.waiting_since),
        text: t.waiting_reason === "started" ? "started, waiting for its first prompt" : "waiting for you",
      });
    }
    out.sort((x, y) => ORDER.indexOf(x.kind) - ORDER.indexOf(y.kind));
    return out;
  }

  function needsList(cards, perms, now) {
    const rows = [];
    cards.forEach(t => {
      const rs = reasons(t, perms, now);
      if (!rs.length) return;
      const known = rs.map(r => r.since).filter(Boolean);
      const since = known.length ? Math.min.apply(null, known) : U.ts(t.last_activity_at) || 0;
      rows.push({ card: t, reasons: rs, since });
    });
    // OLDEST WAIT FIRST. A card with no known age goes last rather than jumping the queue.
    rows.sort((a, b) => (a.since || Infinity) - (b.since || Infinity) || String(a.card.id).localeCompare(String(b.card.id)));
    return rows;
  }

  // The device's view of the list: order, grouping and filters, remembered in localStorage. Sorting, grouping and the
  // subagent test are the board's own rules from js/cardrules.js.
  const OPTS_KEY = "atrium.m.homeopts";
  const OPT_DEFAULTS = { needsMe: false };
  function loadOpts() {
    try { return { needsMe: JSON.parse(localStorage.getItem(OPTS_KEY) || "{}").needsMe === true }; }
    catch (e) { return Object.assign({}, OPT_DEFAULTS); }
  }
  let opts = loadOpts();
  // The show chips are the desktop terminal list's own (`termShow` and `termShowFlip` in js/cardrules.js), so the phone
  // lists the same cards. Only "needs me only" is the phone's.
  function saveOpts() { try { localStorage.setItem(OPTS_KEY, JSON.stringify(opts)); } catch (e) {} }

  // The desktop terminal list's sort and group: `cardListOrder` and `cardListSections` in js/cardrules.js, from the
  // same keys. The all list is sorted by the pill. The needs list keeps the order in which each wait began.
  function sortRows(rows) {
    const at = new Map(rows.map(r => [r.card, r]));
    const cards = cardListOrder(rows.map(r => r.card), cardSortMode(), cardGroupModeOf(cardGroupingPrefs("terms")) === "recency",
      t => U.cardName(t).title);
    return cards.map(c => at.get(c));
  }

  // Whether the filter keeps a row. `revealed` is the tap on "hidden by filters", which shows what it hides until the filter
  // changes. Needs me only is how the needs list is already made, so it changes the all list.
  let revealed = false;
  function keepRow(r, forAll) {
    return !(forAll && opts.needsMe && !r.reasons.length);
  }

  // The rows as [{key, label, rows}] sections. No label means no heading, which is grouping off.
  function sections(rows, kids) {
    const p = cardGroupingPrefs("terms");
    const by = new Map(rows.map(r => [r.card, r]));
    const cut = cardListSections(rows.map(r => r.card), p, kids);
    if (!cut) return [{ key: "", label: "", rows }];
    return cut.filter(g => g.cards.length || emptyGroupsOn("terms")).map(g => ({ key: "g:" + g.name, label: g.name || (p.mode === "tag" || p.mode === "custom" ? UNTAGGED : "uncategorized"),
      rows: g.cards.map(c => by.get(c)), many: true }));
  }

  // The desktop terminal list's nesting: `cardNest`, `cardNestOrder`, `cardKidsCount` and the fold in js/cardrules.js.
  // Grouping cuts the top rows only. In the needs list only the kids move, under their launcher.
  function nestRows(rows, forAll) {
    const by = new Map(rows.map(r => [r.card, r]));
    const cards = rows.map(r => r.card);
    const nest = cardNest(cards);
    const free = cards.filter(c => !nest.nested.has(c.id));
    const byAge = cardGroupModeOf(cardGroupingPrefs("terms")) === "recency";
    const top = forAll ? cardNestOrder(cards, free, nest.kids, cardSortMode(), byAge) : free;
    return { top: top.map(c => by.get(c)), kids: nest.kids, by };
  }

  // The fold on a parent row, in the desktop's markup (`termKidsToggle`): the caret, and folded the count of what is under it at
  // any depth, how many are working and how many need you. A button of its own, since the row is one already.
  function foldHTML(t, kids, shut, perms, now) {
    const total = cardKidsCount(t.id, () => true, kids);
    if (!total) return "";
    const run = shut ? cardKidsCount(t.id, workingNow, kids) : 0;
    const wait = shut ? cardKidsCount(t.id, k => reasons(k, perms, now).length > 0, kids) : 0;
    const say = [run && run + " running", wait && wait + " need" + (wait === 1 ? "s" : "") + " you"].filter(Boolean);
    const tip = shut ? total + " under this one" + (say.length ? ": " + say.join(", ") : "") + ". tap to show them"
      : "hide the cards this one launched";
    return '<button type="button" class="tkidfold cl-fold' + (shut ? " shut" : "") + (run ? " running" : "") + '" data-kids="' + U.esc(t.id) +
      '" aria-expanded="' + String(!shut) + '" aria-label="' + U.esc(tip) + '"><span class="tcaret">' + (shut ? "&#9656;" : "&#9662;") + "</span>" +
      (shut ? '<span class="chip tkidn">' + total + " sub</span>" +
        (run ? '<span class="chip tkidrun"><i class="tkidspin"></i>' + run + " run</span>" : "") +
        (wait ? '<span class="chip warn tkidwait">' + wait + " need you</span>" : "") : "") + "</button>";
  }

  // The all list is the desktop terminal list's own set of cards: `termListed` against the show chips, so paused, dead, minion
  // and subagent cards are hidden the way the desktop hides them. With the dead chip on, the cards that ended come back too.
  // A card that needs you is listed whatever the chips say, so this list always holds the whole needs list.
  function allList(cards, perms, now) {
    const show = termShow();
    const rows = [];
    cards.forEach(t => {
      if (t.archived_at) return;
      const rs = reasons(t, perms, now);
      if (rs.length || termListed(t, show) || termJustQuit(t) || (show.has("dead") && termEnded(t) && !cardHidden(t))) rows.push({ card: t, reasons: rs });
    });
    return rows;
  }

  // ── the view ─────────────────────────────────────────────────────────────
  let mode = "needs";
  try { if (localStorage.getItem(MODE_KEY) === "all") mode = "all"; } catch (e) {}
  const els = {};
  const nodes = new Map(); // key -> element, so a row is reused and never redrawn from nothing

  function q(id) { return document.getElementById(id); }

  // The desktop terminal list's row (`termRow`, js/terminal-list.js), in its markup and classes, so the same CSS draws
  // it. The status glyph and the age are not drawn. `inherit` is the launcher's theme, which tints a nested child with
  // none of its own.
  function coldMark(t) {
    // The title's snowflake once the cache is cold (`kaTitleMark`, js/keepalive.js, which needs the board's toast).
    const k = t.keepalive;
    if (!k || t.archived_at) return "";
    const wu = Date.parse(k.warm_until || "") || 0;
    const cold = k.state === "on" ? wu > 0 && wu <= Date.now() : (k.state === "off" || /^stopped/.test(String(k.state))) && wu <= Date.now();
    return cold ? '<span class="kamark on" role="img" aria-label="cache is cold">\u2744</span>' : "";
  }
  function rowHTML(item, o) {
    const t = item.card, cold = termCold(t);
    const wear = termRowWear(t, o.inherit);
    const full = terminalLabel(t) || t.display_title || "";
    const path = (o.deep ? terminalParts(t).leaf : "") || full;
    const main = U.cardName(t).main;
    const named = main && main !== path;
    const op = openingState(t.id);
    const w = op ? 0 : waitCount(t);
    const opening = op ? (op.state === "slow" ? '<span class="opening slow">' + U.esc(op.why) + "</span>"
      : '<span class="opening"><span class="m-spin" aria-hidden="true"></span>' + openingText + "\u2026</span>") : "";
    const room = o.many ? window.mNet.roomOf(t.id) || t.room || "" : "";
    const roomChip = room ? '<span class="chip room" style="--rhue:' + roomHue(room) + '">' + U.esc(room) + "</span>" : "";
    const first = item.reasons && item.reasons[0];
    const kind = op ? "working" : first ? first.kind : workingNow(t) ? "working" : "done";
    const doing = opening || (first ? first.text : U.esc(U.activityText(t)));
    // The needs list shows the wait it is ordered by. Any other list, and either one cut by age, shows the activity time
    // that places the row.
    const known = o.byWait ? (item.reasons || []).map(r => r.since).filter(Boolean) : [];
    const since = known.length ? Math.min.apply(null, known) : treeActivityAt(t, o.kids).getTime();
    const age = since ? U.ago(Date.now() - since) : "";
    const ageTip = known.length ? "waiting since" : "last activity";
    const ageEl = age ? '<span class="cl-age" role="img" data-tip="' + ageTip + '" aria-label="' + ageTip + " " + age + '">' + age + "</span>" : "";
    const sub = '<div class="cl-sub">' + (doing ? '<span class="cl-why" data-k="' + kind + '">' + doing + "</span>" : "") + (o.fold || "") + "</div>";
    const slot = dormantOn(t) ? '<span class="tstate"><span class="dmark"></span></span>'
      : workingNow(t) ? '<span class="tstate"><i class="tkidspin"></i></span>' : '<span class="tstate">' + coldMark(t) + "</span>";
    const perm = !op && t.status === "needs-permission" ? permsFor(t, o.perms)[0] : null;
    const held = perm ? '<div class="theld"><b>' + U.esc(perm.tool || "") + "</b> " + U.esc(String(perm.command || "").split("\n")[0]) + "</div>" : "";
    return '<div class="card tab row' + (o.kid ? " kid" : "") + (cold ? " cold" : "") + (dormantOn(t) ? " dormant" : "") +
      (w ? " wyou" : "") + wear.cls + '" data-id="' + U.esc(t.id) + '" style="' + U.esc(wear.vars) + '">' +
      '<div class="card-line"><div class="title"><span class="pin ' + (t.pinned ? "on" : "") + '">' + (t.pinned ? "&#9733;" : "&#9734;") + "</span>" + slot +
      '<span class="tstack"><span class="tname' + (named ? "" : " aspath") + '">' + U.esc(named ? main : path) + "</span></span></div>" +
      roomChip + (dormantOn(t) ? '<span class="chip dchip">dormant</span>' : "") + ageEl + "</div>" + sub + held + "</div>";
  }

  function makeWrap(key, cls) {
    const w = document.createElement("div");
    w.className = "rw " + cls;
    w.dataset.key = key;
    const inner = document.createElement("div");
    inner.className = "rw-in";
    w.appendChild(inner);
    return w;
  }

  function reconcile(entries) {
    const host = els.list;
    const keep = new Set(entries.map(e => e.key));
    // Leavers slide shut where they are.
    nodes.forEach((el, key) => {
      if (keep.has(key) || el.classList.contains("leaving")) return;
      el.classList.add("leaving");
      const done = () => { el.remove(); if (nodes.get(key) === el) nodes.delete(key); };
      if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) done();
      else setTimeout(done, LEAVE_MS);
    });
    let anchor = null;
    entries.forEach(e => {
      let el = nodes.get(e.key);
      if (el && el.classList.contains("leaving")) {
        // It came back before it finished leaving.
        el.classList.remove("leaving");
      }
      if (!el) {
        el = makeWrap(e.key, e.head ? "head" : "ent");
        nodes.set(e.key, el);
        el.classList.add("entering");
        el.addEventListener("animationend", () => el.classList.remove("entering"), { once: true });
      }
      const inner = el.firstChild;
      if (inner.dataset.sig !== e.sig) { inner.innerHTML = e.html; inner.dataset.sig = e.sig; }
      // How deep under its launcher the row is drawn. 0 is a top row.
      el.classList.toggle("kid", !!e.depth);
      if (e.depth) el.style.setProperty("--depth", String(e.depth)); else el.style.removeProperty("--depth");
      // Placed after the previous entry, and only moved when it is not already there.
      const want = anchor ? anchor.nextSibling : host.firstChild;
      if (el !== want) host.insertBefore(el, want);
      anchor = el;
    });
  }

  function render() {
    if (!els.list) return;
    const net = window.mNet, store = window.mStore;
    const perms = store.perms(), now = Date.now();
    // A resting minion is left out of the list and its counts (`cardHidden`). One with a permission waiting is not: the
    // phone knows a permission by its card id, which `cardHidden` cannot see.
    const cards = store.cards().filter(c => !cardHidden(c) || permsFor(c, perms).length);
    const many = net.manyRooms();
    // The theme code reads the card list to tint a nested child from its launcher (`launcherColor`, `termInheritedTheme`).
    window.lastTasks = cards;
    const needs = needsList(cards, perms, now);
    const everyRow = allList(cards, perms, now);
    const all = everyRow.length;

    els.h1.textContent = mode === "needs" ? "Needs you" : "Every session";
    els.segNeeds.innerHTML = "needs you <em>" + needs.length + "</em>";
    els.segAll.innerHTML = "all <em>" + all + "</em>";
    els.segNeeds.setAttribute("aria-selected", String(mode === "needs"));
    els.segAll.setAttribute("aria-selected", String(mode === "all"));
    els.seg.dataset.mode = mode;
    paintOpts();

    const loaded = net.loaded();
    els.skel.hidden = loaded;
    const entries = [];
    let hidden = 0;
    if (loaded) {
      const forAll = mode === "all";
      const listed = forAll ? everyRow : needs;
      const passing = listed.filter(r => keepRow(r, forAll));
      hidden = listed.length - passing.length;
      const kept = revealed ? listed : passing;
      const rows = forAll ? sortRows(kept) : kept;
      const nest = nestRows(rows, forAll);
      const subs = termSubsOn();
      const groupMode = cardGroupModeOf(cardGroupingPrefs("terms"));
      const deep = groupMode === "project";
      const byWait = !forAll && groupMode !== "recency";
      // A row, then the rows under it while it is open, at any depth. A heading counts them all, as the desktop's does.
      // `inherit` is the theme a child with none of its own is tinted from, passed down as the desktop's `termRow` does.
      const push = (n, sk, depth, inherit, under) => {
        const kids = nest.kids.get(n.card.id) || [];
        const shut = kids.length > 0 && cardKidsShut(n.card, subs);
        const fold = kids.length ? foldHTML(n.card, nest.kids, shut, perms, now) : "";
        const html = rowHTML(n, { kid: depth > 0, inherit, many, perms, deep: deep && under, fold, byWait, kids: nest.kids });
        entries.push({ key: "c:" + (sk ? sk + "|" : "") + n.card.id, html, sig: html, depth });
        const down = themeSource(n.card) || (inherit && termTintOf(inherit)) || null;
        if (!shut) kids.forEach(k => push(nest.by.get(k), sk, depth + 1, down, under));
      };
      sections(nest.top, nest.kids).forEach(s => {
        if (s.label) {
          const n = s.rows.length + s.rows.reduce((m, r) => m + cardKidsCount(r.card.id, () => true, nest.kids), 0);
          const html = '<h2 class="grp">' + U.esc(s.label) + " <em>" + n + "</em></h2>";
          entries.push({ key: "h:" + s.key, html, sig: html, head: true });
        }
        s.rows.forEach(n => push(n, s.key, 0, null, !!s.label));
      });
    }
    reconcile(entries);

    // The designed empty states.
    const none = loaded && entries.length === 0;
    els.empty.hidden = !(none && mode === "needs");
    els.none.hidden = !(none && mode === "all" && all === 0);
    paintChips(hidden);
    if (none && mode === "needs") {
      els.emptyAll.hidden = all === 0;
      els.emptyAll.textContent = all === 1 ? "1 session is working or resting" : all + " sessions are working or resting";
    }
    document.title = (needs.length ? "(" + needs.length + ") " : "") + "atrium";
  }

  // The view control: one button that opens a panel of order, grouping and filters.
  function paintOpts() {
    if (!els.opts) return;
    els.optsBtn.setAttribute("aria-expanded", String(!els.opts.hidden));
    const gp = cardGroupingPrefs("terms");
    const on = (cardSortMode() !== "activity" ? 1 : 0) + (cardGroupModeOf(gp) !== "project" ? 1 : 0) + (opts.needsMe ? 1 : 0) + termShow().size + (emptyGroupsOn("terms") ? 0 : 1);
    els.optsBtn.dataset.on = String(on);
    els.opts.querySelectorAll("[data-opt]").forEach(b => {
      const v = b.dataset.val, k = b.dataset.opt;
      const cur = k === "sort" ? cardSortMode() === v : k === "group" ? cardGroupModeOf(gp) === v : k === "show" ? termShow().has(v) :
        k === "emptyGroups" ? emptyGroupsOn("terms") : opts[k];
      b.setAttribute("aria-pressed", String(cur));
    });
  }

  // The two things that can make the list look short: the room this page is scoped to, and the filters.
  function paintChips(hidden) {
    const room = window.mNet.room();
    els.room.hidden = !room;
    if (room) els.roomName.textContent = "room: " + room;
    els.hidden.hidden = !hidden;
    if (hidden) {
      els.hidden.textContent = revealed ? "showing " + hidden + " hidden by filters. hide them again" : hidden + " hidden by filters. show";
    }
  }

  function setOpt(k, v) {
    revealed = false;
    if (k === "sort") cardSortStore(v);
    else if (k === "group") cardWriteGrouping(v === "off" ? { on: false } : { on: true, mode: v, picked: true }, "terms");
    else if (k === "show") termShowFlip(v);
    else if (k === "emptyGroups") emptyGroupsFlip("terms");
    else { opts[k] = v; saveOpts(); }
    // A different order or grouping is a different arrangement, not a move, so rows are not animated across it.
    nodes.forEach(el => el.remove());
    nodes.clear();
    render();
  }

  // Another window of this browser changed the list's order, grouping, filters or its needs/all switch.
  prefLive([OPTS_KEY, MODE_KEY, "atrium.termSort", "atrium.grouping*", "atrium.folded", "atrium.terms.show*", "atrium.emptygroups.*"], () => {
    opts = loadOpts();
    try { mode = localStorage.getItem(MODE_KEY) === "all" ? "all" : "needs"; } catch (e) {}
    nodes.forEach(el => el.remove());
    nodes.clear();
    paintOpts();
    render();
  });

  function setMode(m) {
    if (m === mode) return;
    mode = m;
    try { localStorage.setItem(MODE_KEY, m); } catch (e) {}
    // The two lists are different sets, so they are not animated into each other.
    nodes.forEach(el => el.remove());
    nodes.clear();
    window.scrollTo(0, 0);
    render();
  }

  function init() {
    els.h1 = q("m-h1");
    els.seg = q("m-seg");
    els.segNeeds = q("m-seg-needs");
    els.segAll = q("m-seg-all");
    els.list = q("m-list");
    els.skel = q("m-skel");
    els.empty = q("m-empty");
    els.emptyAll = q("m-empty-all");
    els.none = q("m-none");
    els.room = q("m-room-chip");
    els.roomName = q("m-room-name");
    els.hidden = q("m-hidden");
    q("m-room-all").addEventListener("click", () => window.mNet.clearRoom());
    els.hidden.addEventListener("click", () => { revealed = !revealed; render(); });
    els.opts = q("m-opts");
    els.optsBtn = q("m-opts-btn");
    els.optsBtn.addEventListener("click", () => { els.opts.hidden = !els.opts.hidden; paintOpts(); });
    els.opts.addEventListener("click", e => {
      const b = e.target.closest("[data-opt]");
      if (!b) return;
      const k = b.dataset.opt;
      setOpt(k, b.dataset.val === undefined ? !opts[k] : b.dataset.val);
    });
    els.segNeeds.addEventListener("click", () => setMode("needs"));
    els.segAll.addEventListener("click", () => setMode("all"));
    els.list.addEventListener("click", e => {
      // A fold opens or shuts in place, so the rows under it slide in and out rather than the list being redrawn.
      const f = e.target.closest(".tkidfold");
      if (f) { cardKidsToggle(f.dataset.kids); render(); return; }
      const b = e.target.closest(".row");
      if (b && window.mCard) window.mCard.open(b.dataset.id);
    });
    window.mStore.on("cards", render);
    window.mStore.on("perms", render);
    window.mStore.on("growls", render);
    window.mNet.on("rooms", render);
    // Ages are the one thing that moves with the clock. Repainted, never fetched.
    setInterval(() => { if (document.visibilityState === "visible") render(); }, 30000);
    render();
  }

  window.mHome = { init, render, reasons, needsList, allList, mode: () => mode, setMode, opts: () => Object.assign({}, opts) };
})();
