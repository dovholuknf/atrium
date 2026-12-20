// Five alternative views of the rooms panel, for review. A switch on the panel (today, A to E) picks one.
// The switch and this file go when one is chosen. Nothing here asks the hub for anything new: the board's card list,
// the room-stats snapshots and the rooms' own /v1/usage, the endpoint the usage tab reads.

const RV_KEY = "atrium.rooms.view";
const RV_VIEWS = [
  ["today", "today", "the panel as it is now"],
  ["A", "spend", "A, spend: rooms ranked by what they used, split by who asked, with the top cards inside each"],
  ["B", "inbox", "B, inbox: what needs you and what just finished, with rooms reduced to a strip"],
  ["C", "rhythm", "C, rhythm: when each room was busy over 48 hours, an hour at a time"],
  ["D", "cards", "D, cards: the cards that spent most, whichever room they are in"],
  ["E", "fleet", "E, fleet: every room in one sortable table"],
];
const RV = { usage: {}, inflight: false, ui: { open: "", hour: -1, show: "all", rooms: new Set(), sort: "spend", col: "rate", dir: -1 } };
let rvTimer = 0;

function rvView() {
  try { return localStorage.getItem(RV_KEY) || "today"; } catch (e) { return "today"; }
}

function rvSwitchHTML(view) {
  return `<div class="rp-switch" role="group" aria-label="review: pick a view"><span class="rp-sw-l">view</span>` +
    RV_VIEWS.map(v => `<button type="button" class="${v[0] === view ? "on" : ""}" data-rv="view:${v[0]}" data-tip="${esc(v[2])}">${v[0] === "today" ? "today" : v[0]}</button>`).join("") +
    `<span class="rp-sw-n">${esc((RV_VIEWS.find(v => v[0] === view) || RV_VIEWS[0])[1])}</span></div>`;
}

// ── data ────────────────────────────────────────────────────────────────────

const rvCounted = s => s ? (s.input || 0) + (s.output || 0) + (s.cache_write_5m || 0) + (s.cache_write_1h || 0) : 0;

// A room's own /v1/usage, 48 hours in hours. The preview has no endpoint, so it makes the same shape up.
async function rvLoadUsage() {
  if (RV.inflight) return;
  RV.inflight = true;
  const since = new Date(Date.now() - 48 * 3600000).toISOString();
  try {
    await Promise.all(hubRooms.map(async r => {
      let buckets = [];
      if (roomsDemoLive) buckets = rvDemoBuckets(r.name);
      else {
        try {
          const res = await plainFetch(`/v1/usage?since=${encodeURIComponent(since)}&bucket=3600`, { headers: { "X-Atrium-Room": r.name } });
          if (res.ok) buckets = ((await res.json()) || {}).buckets || [];
        } catch (e) { return; }
      }
      RV.usage[r.name] = { at: Date.now(), buckets: buckets.map(b => ({
        t: Date.parse(b.t), n: rvCounted(b.total),
        cards: Object.fromEntries(Object.entries(b.cards || {}).map(([id, s]) => [id, rvCounted(s)])) })) };
    }));
  } finally { RV.inflight = false; }
  rvRepaint();
}

function rvEnsureUsage() {
  const stale = hubRooms.some(r => !RV.usage[r.name] || Date.now() - RV.usage[r.name].at > 60000);
  if (stale && !RV.inflight) setTimeout(rvLoadUsage, 0);
}

function rvDemoBuckets(room) {
  const st = roomsDemoState[room];
  const base = st ? st.rate.reduce((n, v) => n + v, 0) / st.rate.length * 60 : 1e6;
  const cards = roomCards(room);
  const hour = Math.floor(Date.now() / 3600000) * 3600000;
  const out = [];
  for (let i = 47; i >= 0; i--) {
    const w = 0.15 + 0.85 * Math.abs(Math.sin((i + room.charCodeAt(room.length - 1)) / 3.1)) * (i % 24 > 14 ? 0.3 : 1);
    const total = Math.round(base * w);
    const per = {};
    cards.forEach((t, k) => { per[bareId(t.id)] = { input: Math.round(total * 0.8 / (k + 1.4) / 2), output: Math.round(total * 0.1 / (k + 1.4)) }; });
    out.push({ t: new Date(hour - i * 3600000).toISOString(), total: { input: Math.round(total * 0.78), output: Math.round(total * 0.1), cache_write_5m: Math.round(total * 0.12) }, cards: per });
  }
  return out;
}

// One room, everything the five views read off it.
function rvRoom(r) {
  const s = roomStats[r.name] || {};
  const tk = s.tokens;
  const cards = roomCards(r.name);
  const u = RV.usage[r.name];
  const now = Date.now();
  const hours = new Array(48).fill(0);
  const perCard = {};
  if (u) {
    for (const b of u.buckets) {
      const i = 47 - Math.floor((now - b.t) / 3600000);
      if (i < 0 || i > 47) continue;
      hours[i] += b.n;
      if (i >= 24) for (const [id, n] of Object.entries(b.cards)) perCard[id] = (perCard[id] || 0) + n;
    }
  }
  const started = s.process && Date.parse(s.process.started_at || "");
  return { r, name: r.name, snap: s, tk, cards, a: agentCounts(cards), hours, perCard, have: !!u,
    rate: tk ? tk.per_min_5m || 0 : 0, day: tk ? counted(tk.last_24h) : 0, cache: tk && tk.last_24h ? tk.last_24h.cache_read : 0,
    causes: tk && tk.by_cause_24h ? tk.by_cause_24h : null, series: tk ? tk.series_per_min : null,
    up: started ? Math.max(0, (now - started) / 1000) : null, m: s.machine, d: s.disk };
}

const rvAll = () => hubRooms.map(rvRoom);
const rvTitle = t => t.alias || t.display_title || t.wire_name || String(t.id || "").slice(0, 8);
const rvAge = iso => { const t = Date.parse(iso || ""); return t ? ago(Math.max(0, (Date.now() - t) / 1000)) : ""; };
const rvTok = n => n ? fmtShort(n) : RD_DASH;
const rvChip = name => `<span class="chip room" style="--rhue:${roomHue(name)}">${esc(name)}</span>`;
const rvEmpty = what => `<div class="rp-empty">${what}</div>`;
const rvCause = { operator: "you", peer: "peers", keepalive: "keep-alive" };

function rvDelta(now, prev) {
  if (!prev) return "";
  const p = Math.round(100 * (now - prev) / prev);
  return `<span class="rp-delta ${p > 0 ? "up" : "down"}" data-tip="against the 24 hours before">${p > 0 ? "&#9650;" : "&#9660;"} ${Math.abs(p)}% vs yesterday</span>`;
}

// ── A: spend ────────────────────────────────────────────────────────────────

function rvSpend() {
  const rooms = rvAll().sort((a, b) => b.day - a.day);
  const total = rooms.reduce((n, x) => n + x.day, 0);
  const rate = rooms.reduce((n, x) => n + x.rate, 0);
  const prev = rooms.reduce((n, x) => n + x.hours.slice(0, 24).reduce((m, v) => m + v, 0), 0);
  const top = Math.max(1, ...rooms.map(x => x.day));
  const rows = rooms.map(x => {
    const c = x.causes || {};
    const sum = Object.values(c).reduce((n, v) => n + v, 0) || 1;
    const seg = ["operator", "peer", "keepalive"].filter(k => c[k]).map(k =>
      `<i class="c-${k}" style="width:${(100 * c[k] / sum).toFixed(1)}%" data-tip="${rvCause[k]}: ${fmtShort(c[k])}"></i>`).join("");
    const open = RV.ui.open === x.name;
    const cards = Object.entries(x.perCard).sort((a, b) => b[1] - a[1]).slice(0, 4).map(([id, n]) => {
      const t = x.cards.find(q => bareId(q.id) === id);
      return `<div class="rp-sub"><span class="t">${esc(t ? rvTitle(t) : id.slice(0, 8))}</span><span class="rp-mini"><i style="width:${Math.round(100 * n / (x.day || 1))}%"></i></span><b>${fmtShort(n)}</b></div>`;
    }).join("") || `<div class="rp-sub rd-dim">${x.have ? "no card spent anything in 24h" : "reading usage..."}</div>`;
    return `<div class="rp-rank${open ? " open" : ""}" data-rv="open:${esc(x.name)}">
      <div class="rp-rk-h"><span class="caret">${open ? "&#9662;" : "&#9656;"}</span><strong>${esc(x.name)}</strong>
        <span class="rp-bar" style="width:${Math.max(4, Math.round(100 * x.day / top))}%">${seg || "<i class='c-operator' style='width:100%'></i>"}</span>
        <b class="n">${rvTok(x.day)}</b>
        <span class="rp-rate"><b>${fmtShort(x.rate)}</b>/min</span>${sparkSVG(x.series, "tok")}
        <button type="button" class="rp-go" data-rv="pick:${esc(x.name)}" data-tip="focus the board on ${esc(x.name)}">open</button></div>
      ${open ? `<div class="rp-rk-b">${cards}</div>` : ""}</div>`;
  }).join("");
  return `<div class="rp-hero"><div><div class="rd-h">tokens, last 24h, every room</div>
      <div class="rp-big">${rvTok(total)} ${rvDelta(total, prev)}</div></div>
      <div class="rp-legend"><span><i class="c-operator"></i>you</span><span><i class="c-peer"></i>peers</span><span><i class="c-keepalive"></i>keep-alive</span></div>
      <div class="rp-hero-r"><b>${fmtShort(rate)}</b>/min now</div></div>` + (rows || rvEmpty("no room is attached")) +
    `<div class="rp-foot">tap a room to see the cards behind its number</div>`;
}

// ── B: inbox ────────────────────────────────────────────────────────────────

function rvInbox() {
  const rooms = rvAll();
  const all = rooms.flatMap(x => x.cards.map(t => Object.assign({ _room: x.name }, t)));
  const need = all.filter(t => t.status === "needs-permission" || (t.status === "needs-input" && cardAsks(t)))
    .sort((a, b) => String(a.last_activity_at).localeCompare(String(b.last_activity_at)));
  const day = Date.now() - 86400000;
  const fin = all.filter(t => t.status === "done" && Date.parse(t.last_activity_at || "") >= day)
    .sort((a, b) => String(b.last_activity_at).localeCompare(String(a.last_activity_at)));
  const run = all.filter(t => t.status === "running").length;
  const pick = RV.ui.rooms;
  const keep = t => !pick.size || pick.has(t._room);
  const strip = rooms.map(x => `<button type="button" class="rp-pill${pick.has(x.name) ? " on" : ""}${x.a.needs_you ? " ask" : ""}" data-rv="room:${esc(x.name)}"
      data-tip="${esc(x.name)}: ${x.a.running} running, ${x.a.needs_you} need you, ${fmtShort(x.rate)} tokens a minute">
      <i class="dot"></i>${esc(x.name)}${x.a.needs_you ? ` <b>${x.a.needs_you}</b>` : ""}<small>${fmtShort(x.rate)}/m</small></button>`).join("");
  const row = (t, kind) => {
    const q = kind === "need" ? (t.status === "needs-permission" ? "wants permission" : (t.seen.open_questions[0] || "has a question")) : "";
    return `<div class="rp-card ${kind}" data-rv="open-card:${esc(t._room)}|${esc(t.id)}">
      <span class="mark">${kind === "need" ? "!" : "&#10003;"}</span>
      <span class="body"><span class="t">${esc(rvTitle(t))}</span>${q ? `<span class="q">${esc(q)}</span>` : ""}</span>
      ${rvChip(t._room)}<span class="age">${esc(rvAge(t.last_activity_at))}</span></div>`;
  };
  const n = need.filter(keep), f = fin.filter(keep);
  const showN = RV.ui.show !== "fin", showF = RV.ui.show !== "need";
  const seg = ["all", "need", "fin"].map(k => `<button type="button" class="${RV.ui.show === k ? "on" : ""}" data-rv="show:${k}">${{ all: "all", need: "needs you", fin: "finished" }[k]}</button>`).join("");
  return `<div class="rp-bar2"><div class="rp-strip">${strip}</div><div class="rp-seg">${seg}</div></div>` +
    (showN ? `<div class="rd-h rp-sec">needs you <b>${n.length}</b></div>` + (n.map(t => row(t, "need")).join("") || rvEmpty("nobody is waiting on you")) : "") +
    (showF ? `<div class="rd-h rp-sec">finished in the last 24h <b>${f.length}</b></div>` + (f.slice(0, 8).map(t => row(t, "fin")).join("") || rvEmpty("nothing finished yet")) +
      (f.length > 8 ? `<div class="rp-foot">and ${f.length - 8} more</div>` : "") : "") +
    `<div class="rp-foot">${run} running now &middot; tap a pill to look at one room</div>`;
}

// ── C: rhythm ───────────────────────────────────────────────────────────────

function rvRhythm() {
  const rooms = rvAll();
  const peak = Math.max(1, ...rooms.flatMap(x => x.hours.slice(24)));
  const sel = RV.ui.hour;
  const hr = i => { const d = new Date(Date.now() - (47 - i) * 3600000); return String(d.getHours()).padStart(2, "0") + ":00"; };
  const rows = rooms.map(x => `<div class="rp-hrow"><strong>${esc(x.name)}</strong><span class="cells">` +
    x.hours.slice(24).map((v, k) => `<i class="${sel === k + 24 ? "sel" : ""}" style="--a:${(v / peak).toFixed(2)}" data-rv="hour:${k + 24}" data-tip="${esc(x.name)} ${hr(k + 24)}: ${fmtShort(v)}"></i>`).join("") +
    `</span><b>${rvTok(x.day)}</b></div>`).join("");
  const tot = new Array(24).fill(0);
  rooms.forEach(x => x.hours.slice(24).forEach((v, k) => { tot[k] += v; }));
  const top = tot.indexOf(Math.max(...tot));
  let detail = `<div class="rp-foot">tap an hour to see who spent it. the busiest was ${hr(top + 24)}.</div>`;
  if (sel >= 24) {
    const per = rooms.map(x => [x.name, x.hours[sel]]).filter(p => p[1]).sort((a, b) => b[1] - a[1]);
    detail = `<div class="rp-sel"><div class="rd-h">${hr(sel)} to ${hr(sel + 1)}</div>` +
      (per.map(p => `<div class="rp-sub"><span class="t">${esc(p[0])}</span><span class="rp-mini"><i style="width:${Math.round(100 * p[1] / per[0][1])}%"></i></span><b>${fmtShort(p[1])}</b></div>`).join("") || `<div class="rp-sub rd-dim">${rooms.every(x => x.have) ? "quiet" : "reading usage..."}</div>`) + `</div>`;
  }
  const yest = rooms.reduce((n, x) => n + x.hours.slice(0, 24).reduce((m, v) => m + v, 0), 0);
  const today = tot.reduce((n, v) => n + v, 0);
  return `<div class="rp-hero"><div><div class="rd-h">the last 24 hours, an hour a column</div><div class="rp-big">${rvTok(today)} ${rvDelta(today, yest)}</div></div></div>` +
    rows + `<div class="rp-axis"><span>24h ago</span><span>12h</span><span>now</span></div>` + detail;
}

// ── D: cards ────────────────────────────────────────────────────────────────

function rvCards() {
  const rooms = rvAll();
  const pick = RV.ui.rooms;
  const items = [];
  for (const x of rooms) {
    if (pick.size && !pick.has(x.name)) continue;
    for (const t of x.cards) {
      const n = x.perCard[bareId(t.id)] || 0;
      if (n || t.status === "running") items.push({ t, n, room: x.name });
    }
  }
  const by = { spend: (a, b) => b.n - a.n, context: (a, b) => ((b.t.telemetry || {}).pct || 0) - ((a.t.telemetry || {}).pct || 0),
    recent: (a, b) => String(b.t.last_activity_at).localeCompare(String(a.t.last_activity_at)) }[RV.ui.sort];
  items.sort(by);
  const top = Math.max(1, ...items.map(i => i.n));
  const sum = items.reduce((n, i) => n + i.n, 0);
  const rows = items.slice(0, 10).map((i, k) => {
    const c = i.t.telemetry || {};
    const ctx = typeof c.pct === "number" ? `<span class="rp-ctx${c.pct >= 85 ? " hot" : c.pct >= 60 ? " warm" : ""}" data-tip="context ${c.pct}% full"><i style="width:${c.pct}%"></i></span>` : `<span class="rp-ctx blank"></span>`;
    return `<div class="rp-lead" data-rv="open-card:${esc(i.room)}|${esc(i.t.id)}"><span class="no">${k + 1}</span>
      <span class="st ${esc(i.t.status)}" data-tip="${esc(i.t.status)}"></span>
      <span class="t">${esc(rvTitle(i.t))}</span>${rvChip(i.room)}
      <span class="rp-mini wide"><i style="width:${Math.round(100 * i.n / top)}%"></i></span><b>${rvTok(i.n)}</b>${ctx}
      <span class="mdl">${esc(String(c.model || "").replace(/^claude-/, ""))}</span></div>`;
  }).join("");
  const chips = rooms.map(x => `<button type="button" class="rp-pill${pick.has(x.name) ? " on" : ""}" data-rv="room:${esc(x.name)}">${esc(x.name)}</button>`).join("");
  const sorts = ["spend", "context", "recent"].map(k => `<button type="button" class="${RV.ui.sort === k ? "on" : ""}" data-rv="sort:${k}">${k}</button>`).join("");
  const have = rooms.every(x => x.have);
  return `<div class="rp-bar2"><div class="rp-strip">${chips}</div><div class="rp-seg">${sorts}</div></div>
    <div class="rp-hero"><div><div class="rd-h">what the cards spent, 24h</div><div class="rp-big">${rvTok(sum)}</div></div>
      <div class="rp-hero-r">${items.length} card${items.length === 1 ? "" : "s"}${pick.size ? " in " + pick.size + " room" + (pick.size === 1 ? "" : "s") : ""}</div></div>` +
    (rows || rvEmpty(have ? "no card has spent anything" : "reading usage...")) +
    `<div class="rp-foot">bar is spend, the small gauge is how full its context is</div>`;
}

// ── E: fleet ────────────────────────────────────────────────────────────────

function rvFleet() {
  const rooms = rvAll();
  const hub = roomsHubBuild();
  const cols = [
    ["name", "room", x => x.name], ["via", "via", x => x.r.via || x.r.transport || ""],
    ["up", "up", x => x.up || 0], ["cpu", "cpu", x => x.m && typeof x.m.cpu_pct === "number" ? x.m.cpu_pct : -1],
    ["mem", "mem", x => x.m && x.m.mem_total_bytes ? 100 * x.m.mem_used_bytes / x.m.mem_total_bytes : -1],
    ["disk", "disk used", x => x.d && x.d.total_bytes ? 100 * (1 - x.d.free_bytes / x.d.total_bytes) : -1],
    ["run", "run", x => x.a.running], ["need", "ask", x => x.a.needs_you],
    ["rate", "tok/min", x => x.rate], ["day", "24h", x => x.day],
  ];
  const c = cols.find(k => k[0] === RV.ui.col) || cols[8];
  rooms.sort((a, b) => { const p = c[2](a), q = c[2](b); return (typeof p === "string" ? p.localeCompare(q) : p - q) * RV.ui.dir * (c[0] === "name" ? -1 : 1); });
  const heat = (v, warm, hot) => v < 0 ? RD_DASH : `<span class="rp-h ${v >= hot ? "hot" : v >= warm ? "warm" : ""}" style="--a:${(v / 100).toFixed(2)}">${Math.round(v)}%</span>`;
  const head = cols.map(k => `<th class="${RV.ui.col === k[0] ? "on" : ""}" data-rv="col:${k[0]}">${k[1]}${RV.ui.col === k[0] ? (RV.ui.dir < 0 ? " &#9662;" : " &#9652;") : ""}</th>`).join("");
  const body = rooms.map(x => `<tr data-rv="pick:${esc(x.name)}"><td class="nm"><i class="dot live"></i>${esc(x.name)}${hub && x.r.version && x.r.version !== hub ? ` <span class="chip warn" data-tip="not the hub's build">build</span>` : ""}</td>
    <td>${esc(x.r.via || x.r.transport || "")}${x.r.fallback ? " !" : ""}</td><td>${x.up == null ? RD_DASH : esc(ago(x.up))}</td>
    <td>${heat(cols[3][2](x), 60, 90)}</td><td>${heat(cols[4][2](x), 70, 90)}</td><td>${heat(cols[5][2](x), 75, 90)}</td>
    <td>${x.a.running}</td><td class="${x.a.needs_you ? "ask" : ""}">${x.a.needs_you}</td><td>${rvTok(x.rate)}</td><td>${rvTok(x.day)}</td></tr>`).join("");
  const sum = f => rooms.reduce((n, x) => n + f(x), 0);
  return `<table class="rp-fleet"><thead><tr>${head}</tr></thead><tbody>${body}</tbody>
    <tfoot><tr><td class="nm">${rooms.length} rooms</td><td></td><td></td><td></td><td></td><td></td><td>${sum(x => x.a.running)}</td><td>${sum(x => x.a.needs_you)}</td><td>${fmtShort(sum(x => x.rate))}</td><td>${fmtShort(sum(x => x.day))}</td></tr></tfoot></table>
    <div class="rp-foot">tap a heading to sort, a row to open the room</div>`;
}

function rvViewHTML(view) {
  rvEnsureUsage();
  if (!hubRooms.length) return rvEmpty("no room is attached. the hub serves this board and holds nothing, so until a room connects there is nothing to show.");
  return `<div class="rp-body rp-${view}">` + { A: rvSpend, B: rvInbox, C: rvRhythm, D: rvCards, E: rvFleet }[view]() + `</div>`;
}

// ── wiring ──────────────────────────────────────────────────────────────────

function rvRepaint() {
  const menu = document.getElementById("rooms-menu");
  if (!menu || menu.hidden) return;
  const top = menu.scrollTop;
  menu.innerHTML = roomPickerRows();
  menu.scrollTop = top;
  rvFit(menu);
}

function rvFit(menu) {
  menu.classList.toggle("rv", rvView() !== "today");
}

function rvRepaintSoon() {
  if (rvTimer) return;
  rvTimer = setTimeout(() => { rvTimer = 0; rvRepaint(); }, 800);
}

function rvAct(menu, spec) {
  const i = spec.indexOf(":");
  const k = spec.slice(0, i), v = spec.slice(i + 1);
  const u = RV.ui;
  if (k === "view") {
    try { localStorage.setItem(RV_KEY, v); } catch (e) {}
    menu.innerHTML = roomPickerRows();
    rvFit(menu);
    if (typeof popFit === "function") popFit(menu, document.getElementById("rooms"), { gap: 8, align: "end", shrink: true });
    return;
  }
  if (k === "open") u.open = u.open === v ? "" : v;
  else if (k === "hour") u.hour = u.hour === +v ? -1 : +v;
  else if (k === "show") u.show = v;
  else if (k === "sort") u.sort = v;
  else if (k === "room") { if (u.rooms.has(v)) u.rooms.delete(v); else u.rooms.add(v); }
  else if (k === "col") { if (u.col === v) u.dir = -u.dir; else { u.col = v; u.dir = -1; } }
  else if (k === "pick") { pickRoom(v); return; }
  else if (k === "open-card") {
    const [room, id] = v.split("|");
    if (roomNow() === room) { menu.hidden = true; if (typeof attachTask === "function" && !roomsDemoLive) attachTask(id); } else pickRoom(room);
    return;
  }
  rvRepaint();
}

function rvWire() {
  const menu = document.getElementById("rooms-menu");
  if (!menu) return;
  // Stopped here so the outside-click closer, which runs after a repaint has detached the target, never sees it.
  menu.addEventListener("click", e => {
    const el = e.target.closest && e.target.closest("[data-rv]");
    if (!el || !menu.contains(el)) return;
    e.stopPropagation();
    rvAct(menu, el.dataset.rv);
  });
}
rvWire();
