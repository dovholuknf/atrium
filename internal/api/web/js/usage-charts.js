// The usage tab: what every card has spent over time, as inline SVG. The room sums its rows into buckets (GET
// /v1/usage) and sends a `usage` event as each is written. No chart library, because the board works offline and has no
// build step. Two rooms can hold the same card id, so every per-card key is the room, a bar and the bare id.

// "week" is not a length: it runs from the last weekly reset (see ucWeekSince), so its span here is the most it can be.
const UC_RANGES = { "1h": [3600, 60], "6h": [21600, 300], "24h": [86400, 900], "7d": [604800, 3600], "week": [604800, 3600] };
const UC_KINDS = [
  ["input", "uncached in", "input", "uck-in"],
  ["output", "out", "output", "uck-out"],
  ["cache_read", "cache read", "read", "uck-read"],
  ["cache_write_5m", "cache write 5m", "write5m", "uck-w5"],
  ["cache_write_1h", "cache write 1h", "write1h", "uck-w1"],
];
const UC_TOP_CARDS = 12;
const UC_USAGE_BUILD = "39a8da1"; // the first room build with /v1/usage

const UC = {
  range: "24h",
  room: "",
  card: null,      // {room, id} or null
  rooms: {},       // name -> {state: ok|old|down|absent, why, buckets: Map(startMs -> bucket)}
  since: 0,        // ms
  bw: 900,         // seconds
  loading: 0,      // load sequence, so a slow answer never paints over a newer one
  inflight: 0,
  pending: [],     // events that arrived while a load was in flight
  paintTimer: 0,
  cacheReads: false, // the daemon setting usage_cache_reads: cache reads drawn in the charts
  cacheKnown: false, // whether the daemon has been asked once
  weekReset: { day: "sun", time: "18:00", tz: "America/New_York" }, // the daemon setting usage_week_reset
  live: false,       // the paint now is from a live usage event, so changes are animated
  seen: new Map(),   // number key -> text as last painted, to find what changed
  bars: new Set(),   // burn bars already drawn, so only a new one grows
  kaCards: new Set(), // cards a live keep-alive row was seen on
  off: 0,            // pages back from now, 0 live (see ucPage)
  until: 0,          // ms, the end of a past page, 0 live
  hide: new Set(),   // rooms ticked off, out of every total
  lines: { tok: true, pw: true, p5: false }, // what the correlate chart draws
  hist: [],          // limit readings for the page, as UL.readings holds them
  sub: "charts",     // charts | reports
  plot: [],          // room|id keys of the cards drawn on the chart, in the order they were picked
  cardList: [],      // {key, room, id, v} for the picker, most spent first
  names: new Map(),  // id -> name, for cards the board no longer holds
  cardsShown: UC_TOP_CARDS,
};

function ucKey(room, id) { return room + "|" + id; }

function ucSums() {
  return { rows: 0, replies: 0, input: 0, output: 0, cache_write_5m: 0, cache_write_1h: 0, cache_read: 0, cost: 0 };
}

function ucAdd(a, b) {
  for (const k of Object.keys(a)) a[k] += Number(b && b[k]) || 0;
  return a;
}

function ucTokens(s) {
  return UC_KINDS.reduce((n, k) => n + (Number(s && s[k[0]]) || 0), 0);
}

// Counted tokens: uncached in, out and both cache writes. Cache reads are reported
// apart. The one place the rule lives; the rooms dashboard calls it too.
function ucCounted(s) {
  return UC_KINDS.reduce((n, k) => k[0] === "cache_read" ? n : n + (Number(s && s[k[0]]) || 0), 0);
}

// What the charts add up: counted tokens, or all five kinds with the toggle on.
function ucShown(s) { return UC.cacheReads ? ucTokens(s) : ucCounted(s); }

// The kinds a chart stacks.
function ucKindsShown() { return UC.cacheReads ? UC_KINDS : UC_KINDS.filter(k => k[0] !== "cache_read"); }

function ucTitle(room, id) {
  const t = (typeof lastTasks !== "undefined" ? lastTasks : []).find(x =>
    bareId(x.id) === id && (!room || (x.room || roomOf(x.id) || roomNow()) === room));
  if (t) return t.alias || t.display_title || t.wire_name || id.slice(0, 8);
  const n = UC.names.get(id);
  if (n === undefined) ucAskName(room, id);
  return n || id.slice(0, 8);
}

// A closed card is not in lastTasks, so its name is asked for once, by its full id.
async function ucAskName(room, id) {
  UC.names.set(id, "");
  try {
    const res = await plainFetch("/v1/tasks/" + encodeURIComponent(id), { headers: room ? { "X-Atrium-Room": room } : {} });
    if (!res.ok) return;
    const t = await res.json();
    const n = t.alias || t.display_title || t.wire_name || "";
    if (!n) return;
    UC.names.set(id, n);
    clearTimeout(UC.nameTimer);
    UC.nameTimer = setTimeout(() => { if (isViewing("usage")) ucPaint(); }, 150);
  } catch (e) { /* the short id stays */ }
}

// Which rooms to ask, and which to name as not askable.
function ucTargets() {
  const one = roomNow();
  if (one) return { ask: [one], absent: [] };
  if (UC.room) return { ask: [UC.room], absent: [] };
  if (typeof hubIsHub === "undefined" || !hubIsHub) return { ask: [""], absent: [] };
  const attached = hubRooms.map(r => r.name);
  const absent = (hubInventory || []).filter(r =>
    !attached.includes(r.name) && r.transport !== "local").map(r => r.name);
  return { ask: attached, absent };
}

async function ucFetchRoom(room, since, bw, card, group, until) {
  const q = `/v1/usage?since=${encodeURIComponent(new Date(since).toISOString())}&bucket=${bw}` +
    (card ? "&card=" + encodeURIComponent(card) : "") + (group ? "&group=" + group : "") +
    (until ? "&until=" + encodeURIComponent(new Date(until).toISOString()) : "");
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 15000);
  try {
    const res = await plainFetch(q, { headers: room ? { "X-Atrium-Room": room } : {}, signal: ctrl.signal });
    if (res.status === 404) return { state: "old", why: "too old to keep usage" };
    if (!res.ok) return { state: "down", why: "did not answer" };
    return { state: "ok", series: await res.json() };
  } catch (e) {
    return { state: "down", why: "did not answer" };
  } finally {
    clearTimeout(timer);
  }
}

function ucIngest(series, bw) {
  const m = new Map();
  const ms = bw * 1000;
  for (const b of (series && series.buckets) || []) {
    const t = Math.floor(Date.parse(b.t) / ms) * ms;
    let cur = m.get(t);
    if (!cur) m.set(t, cur = { t, total: ucSums(), cards: {}, causes: {} });
    ucAdd(cur.total, b.total);
    ucIngestGroups(cur, b);
    for (const [id, s] of Object.entries(b.cards || {})) ucAdd(cur.cards[id] || (cur.cards[id] = ucSums()), s);
    for (const [c, s] of Object.entries(b.causes || {})) ucAdd(cur.causes[c] || (cur.causes[c] = ucSums()), s);
  }
  return m;
}

async function loadUsageTab() {
  let [span, bw] = UC_RANGES[UC.range];
  UC.until = 0;
  const page = UC.off ? ucPage(UC.range, UC.off, ucNow()) : null;
  if (!page && UC.range === "week") {
    // From the last reset to now. A short stretch early in the week gets finer buckets.
    span = Math.max(ucNow() - ucWeekSince(ucNow()), 0) / 1000;
    bw = span <= 21600 ? 300 : span <= 86400 ? 900 : 3600;
  }
  UC.bw = bw;
  UC.since = page ? page.since : UC.range === "week" ? ucWeekSince(ucNow()) : Math.floor((Date.now() - span * 1000) / 1000) * 1000;
  UC.until = page ? page.until : 0;
  const { ask, absent } = ucTargets();
  ucAskSetting();
  const seq = ++UC.loading;
  UC.inflight++;
  UC.lastRead = Date.now();
  const rooms = {};
  for (const r of absent) rooms[r] = { state: "absent", why: "not attached", buckets: new Map() };
  const asked = UC.card ? [UC.card.room] : ask;
  const got = await Promise.all(asked.map(r => Promise.all([
    ucFetchRoom(r, UC.since, bw, UC.card ? UC.card.id : "", ucGroupParam(), UC.until),
    ucFetchHist(r, UC.since, UC.until)]).then(([x, h]) => [r, x, h])));
  UC.inflight--;
  if (seq !== UC.loading) return;
  UC.hist = [];
  for (const [r, x, h] of got) {
    rooms[r] = { state: x.state, why: x.why || "", buckets: x.series ? ucIngest(x.series, bw) : new Map(), noGroups: ucNoGroups(x.series) };
    UC.hist.push(...h);
  }
  UC.rooms = rooms;
  if (typeof ulLoad === "function") ulLoad(asked);
  const held = UC.pending.splice(0);
  for (const e of held) ucApply(e);
  if (!UC.until) {
    ucLoadItems(asked, UC.since);
    ucLoadTurns(asked, UC.since);
  }
  ucPaint();
}

// The newest bucket grows by the row, in the room it came from.
function onUsageEvent(e) {
  let d;
  try { d = JSON.parse(e.data); } catch (err) { return; }
  if (!d || !d.task_id) return;
  ucGroupStale();
  if (UC.inflight) { UC.pending.push(d); return; }
  if (!isViewing("usage")) return;
  ucApply(d);
  ucSchedulePaint();
}

function ucEventRoom(d) {
  return d.room || roomNow() ||
    (typeof hubIsHub !== "undefined" && hubIsHub && hubRooms.length === 1 ? hubRooms[0].name : "");
}

function ucApply(d) {
  const room = ucEventRoom(d);
  const id = d.room ? String(d.task_id).replace(d.room + "~", "") : bareId(d.task_id);
  if (UC.card && (UC.card.room !== room || UC.card.id !== id)) return;
  const r = UC.rooms[room];
  if (!r || r.state !== "ok") return;
  const ms = UC.bw * 1000;
  const at = Date.parse(d.ended_at) || Date.now();
  if (at < UC.since || (UC.until && at >= UC.until)) return;
  const t = Math.floor(at / ms) * ms;
  let b = r.buckets.get(t);
  if (!b) r.buckets.set(t, b = { t, total: ucSums(), cards: {}, causes: {} });
  const row = {
    rows: 1, input: d.input, output: d.output, cache_write_5m: d.cache_write_5m,
    cache_write_1h: d.cache_write_1h, cache_read: d.cache_read,
  };
  ucAdd(b.total, row);
  ucAdd(b.cards[id] || (b.cards[id] = ucSums()), row);
  ucAdd(b.causes[d.cause || "unknown"] || (b.causes[d.cause || "unknown"] = ucSums()), row);
  if (d.cause === "keepalive") UC.kaCards.add(ucKey(room, id));
}

function ucSchedulePaint() {
  if (UC.paintTimer) return;
  UC.paintTimer = setTimeout(() => {
    UC.paintTimer = 0;
    if (!isViewing("usage")) return;
    UC.live = true;
    try { ucPaint(); } finally { UC.live = false; }
  }, 500);
}

// The stream came back, so what was missed while it was down is asked for.
function onUsageStreamOpen() {
  if (isViewing("usage")) loadUsageTab();
}

// ---- painting ----

function ucPaint() {
  const body = document.getElementById("uc-body");
  if (!body) return;
  for (const b of document.querySelectorAll("#uc-ranges button")) b.classList.toggle("on", b.dataset.range === UC.range);
  const cr = document.getElementById("uc-cache");
  if (cr) {
    cr.classList.toggle("on", UC.cacheReads);
    cr.setAttribute("aria-pressed", String(UC.cacheReads));
    const lab = document.getElementById("uc-cache-label");
    if (lab) lab.textContent = UC.cacheReads ? "cache reads shown" : "cache reads hidden";
    cr.setAttribute("data-tip", UC.cacheReads
      ? "Cache reads are drawn in the charts and counted in every total. Click to count them apart, since they are most of the input and swamp the rest"
      : "Cache reads are counted apart and left out of the charts and totals, since they are most of the input and swamp the rest. Click to draw them");
  }
  ucPaintChips();
  ucPaintPager();
  for (const b of document.querySelectorAll("#uc-sub button")) b.classList.toggle("on", b.dataset.sub === UC.sub);
  const names = Object.keys(UC.rooms);
  const okRooms = names.filter(n => UC.rooms[n].state === "ok" && !UC.hide.has(n));
  const missing = names.filter(n => UC.rooms[n].state !== "ok");
  const merged = new Map();
  const cardRows = new Map();   // key -> {room, id, sums}
  const causes = {};
  for (const n of okRooms) {
    for (const [t, b] of UC.rooms[n].buckets) {
      let m = merged.get(t);
      if (!m) merged.set(t, m = { t, total: ucSums(), rooms: {} });
      ucAdd(m.total, b.total);
      for (const [id, s] of Object.entries(b.cards)) {
        const k = ucKey(n, id);
        let c = cardRows.get(k);
        if (!c) cardRows.set(k, c = { room: n, id, sums: ucSums(), per: new Map() });
        ucAdd(c.sums, s);
        c.per.set(t, (c.per.get(t) || 0) + ucShown(s));
      }
      for (const [c, s] of Object.entries(b.causes)) ucAdd(causes[c] || (causes[c] = ucSums()), s);
    }
  }
  UC.cardList = [...cardRows.values()].map(c => ({ key: ucKey(c.room, c.id), room: c.room, id: c.id, v: ucShown(c.sums) }))
    .filter(c => c.v > 0).sort((a, b) => b.v - a.v);
  ucPaintPick(names.filter(n => UC.rooms[n].state === "ok"));
  ucPaintCardPop();
  const series = [...merged.values()].sort((a, b) => a.t - b.t);
  const total = ucSums();
  for (const m of series) ucAdd(total, m.total);
  const cnt = document.getElementById("uc-count");
  cnt.textContent = total.rows ? `${total.rows} turns` : "";
  cnt.setAttribute("data-tip", "rows the room recorded in this range, one per prompt, keep-alive refresh or subagent turn");
  let html = "";
  for (const n of missing) {
    html += UC.rooms[n].state === "old" ? ucOldLine(n) :
      `<div class="ucmissing" data-room="${esc(n)}"><b>${esc(n || "this room")}</b> ${esc(UC.rooms[n].why)}. ` +
      `Its usage is not in these charts.</div>`;
  }
  // A room no card has reported from has no limits and no week to reset, so it says that rather than dashes.
  const never = !series.length && !UC.until && (typeof UL === "undefined" || !UL.readings.length);
  const rs = document.getElementById("uc-reset");
  if (rs) rs.parentElement.hidden = never;
  if (never) {
    UC.cor = null;
    body.innerHTML = html + `<div class="empty ucnever">Nothing yet. Usage shows here once a card ends a turn.</div>`;
    ucAfterPaint(body);
    return;
  }
  if (!series.length) {
    UC.cor = null;
    html += `<div class="empty">${okRooms.length ? "No turn ended in this range." : UC.sub === "reports" ? "Nothing to report." : "Nothing to draw."}</div>` + (UC.until ? "" : ulSection());
    body.innerHTML = html;
    ucAfterPaint(body);
    return;
  }
  if (UC.sub === "reports") {
    UC.cor = null;
    html += `<h4 class="uch">tokens by cause</h4>` + ucCauseTable(causes) + (UC.until ? "" : ulSection() + ucItems() + ucTurns());
  } else {
    html += ucCorrelate(okRooms);
    html += ucCardsHead() + ucGroups(series) + ucCards(ucGroupFilter(cardRows), series);
    html += `<h4 class="uch">burn rate <span class="ucnote">${UC.cacheReads ? "" : "counted "}tokens per minute, stacked by kind</span></h4>` +
      ucBurn(series) + ucLegend() +
      `<h4 class="uch">tokens by kind</h4>` + ucSplit(total, causes, cardRows);
  }
  body.innerHTML = html;
  ucAfterPaint(body);
}

function ucPaintChips() {
  const sel = document.getElementById("uc-room");
  if (sel) {
    const show = typeof hubIsHub !== "undefined" && hubIsHub && !roomNow();
    sel.hidden = !show;
    if (show) {
      const opts = [""].concat(hubRooms.map(r => r.name));
      const html = opts.map(n => `<option value="${esc(n)}">${n ? esc(n) : "all rooms"}</option>`).join("");
      // Only when the set changes, so an open select is not rebuilt under the operator by every refresh.
      if (sel.dataset.opts !== html && document.activeElement !== sel) {
        sel.dataset.opts = html;
        sel.innerHTML = html;
      }
      sel.value = UC.room;
    }
  }
  const chip = document.getElementById("uc-card");
  if (chip) {
    chip.hidden = !UC.card;
    if (UC.card) {
      chip.innerHTML = `${UC.card.room ? `<span class="ucroom">${esc(UC.card.room)}</span> ` : ""}` +
        `<b>${esc(ucTitle(UC.card.room, UC.card.id))}</b> <button data-clear="1" data-tip="Show every card" aria-label="Show every card">×</button>`;
    }
  }
}

function ucLegend() {
  return `<div class="uclegend">` + UC_KINDS.map(k =>
    `<span class="uctip" data-tip="${esc(USAGE_TIPS[k[2]])}"><i class="${k[3]}"></i>${k[1]}</span>`).join("") + `</div>`;
}

function ucFmtWhen(ms) {
  const d = new Date(ms);
  const hm = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  return ucWide() ? d.toLocaleDateString([], { month: "short", day: "numeric" }) + " " + hm : hm;
}

// The whole range on one axis, so a quiet stretch reads as a gap.
// The clock. A test sets UC.now so a fixture never depends on the real time of day. A past page ends at its until.
function ucNow() { return UC.until ? UC.until - 1 : UC.now || Date.now(); }

// Whether the range is days long, so a time wants its date and the axis wants midnights.
function ucWide() { return UC.range === "7d" || UC.range === "week"; }

// ---- the weekly reset: a weekday and wall time in a named zone, the daemon's setting usage_week_reset ----

const UC_DAYS = ["sun", "mon", "tue", "wed", "thu", "fri", "sat"];

// The calendar date and wall clock `t` has in `tz`.
function ucZoned(t, tz) {
  const p = {};
  for (const x of new Intl.DateTimeFormat("en-US", { timeZone: tz, hourCycle: "h23", year: "numeric", month: "numeric",
    day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" }).formatToParts(new Date(t))) p[x.type] = Number(x.value);
  return { y: p.year, m: p.month - 1, d: p.day, h: p.hour, i: p.minute, s: p.second };
}

// The instant a wall clock reads on a date in `tz`. Two passes, so a date across a clock change lands right.
function ucWallToInstant(y, m, d, h, i, tz) {
  const wall = Date.UTC(y, m, d, h, i);
  let t = wall;
  for (let k = 0; k < 2; k++) {
    const z = ucZoned(t, tz);
    t += wall - Date.UTC(z.y, z.m, z.d, z.h, z.i, z.s);
  }
  return t;
}

// Every weekly reset from the last one before `from` (so the one that opened the range is there) up to the next
// one after `now`, oldest first. Empty when the zone is one this browser does not know.
function ucWeekResets(now, from) {
  const c = UC.weekReset, [h, i] = String(c.time).split(":").map(Number), want = UC_DAYS.indexOf(c.day);
  try {
    const z = ucZoned(now, c.tz);
    const at = day => { const x = new Date(day); return ucWallToInstant(x.getUTCFullYear(), x.getUTCMonth(), x.getUTCDate(), h, i, c.tz); };
    const WEEK = 7 * 86400000;
    let day = Date.UTC(z.y, z.m, z.d);
    while (new Date(day).getUTCDay() !== want) day -= 86400000;
    while (at(day) > now) day -= WEEK;
    const out = [at(day + WEEK)];
    for (let k = 0; k < 60; k++, day -= WEEK) {
      const t = at(day);
      out.unshift(t);
      if (t <= from) break;
    }
    return out;
  } catch (e) { return []; }
}

// The last reset at or before `now`: where "this week" begins. A week back when the setting cannot be read.
function ucWeekSince(now) {
  const rs = ucWeekResets(now, now).filter(t => t <= now);
  return rs.length ? rs[rs.length - 1] : now - 7 * 86400000;
}

// The next reset after `now`, or 0.
function ucWeekNext(now) {
  const n = ucWeekResets(now, now).find(t => t > now);
  return n || 0;
}

// "Sun 18:00 ET" for the setting, as the mark and the pace line name it.
function ucWeekName(t) {
  const c = UC.weekReset;
  const d = c.day[0].toUpperCase() + c.day.slice(1);
  let zone = c.tz;
  try { zone = new Intl.DateTimeFormat("en-US", { timeZone: c.tz, timeZoneName: "short" }).formatToParts(new Date(t)).find(x => x.type === "timeZoneName").value; } catch (e) { /* the name stays */ }
  return `${d} ${c.time} ${zone}`;
}

// The resets inside [x0, end], as marks: svg lines through a chart `W` wide and `H` tall, `X` mapping time to x, and
// the labels over it. The first label only, since a label a week is not a comb but two would be.
function ucWeekMarks(x0, end, now, W, H, X) {
  let svg = "", over = "";
  let named = false;
  for (const t of ucWeekResets(now, x0)) {
    if (t < x0 || t > end) continue;
    const x = X(t);
    svg += `<line class="ucwkresetln" data-at="${t}" x1="${x.toFixed(2)}" x2="${x.toFixed(2)}" y1="0" y2="${H}"></line>`;
    if (named) continue;
    named = true;
    over += `<span class="ucwkresetlab${x > W * .8 ? " ucend" : ""}" data-at="${t}" style="left:${(x / W * 100).toFixed(2)}%">weekly reset ${esc(ucWeekName(t))}</span>`;
  }
  return { svg, over };
}

function ucAxis(series, now) {
  const ms = UC.bw * 1000;
  const first = Math.floor(UC.since / ms) * ms;
  const last = Math.floor((now || ucNow()) / ms) * ms;
  return { first, n: Math.max(1, Math.round((last - first) / ms) + 1), ms };
}

function ucBurn(series) {
  const ax = ucAxis(series);
  const per = UC.bw / 60;
  const byT = new Map(series.map(s => [s.t, s]));
  let peak = 1;
  for (const s of series) peak = Math.max(peak, ucShown(s.total) / per);
  const W = 600, H = 150, bw = W / ax.n;
  let bars = "";
  for (let i = 0; i < ax.n; i++) {
    const s = byT.get(ax.first + i * ax.ms);
    if (!s) continue;
    let y = H;
    let segs = "";
    for (const k of ucKindsShown()) {
      const h = (Number(s.total[k[0]]) || 0) / per / peak * (H - 4);
      if (h <= 0) continue;
      y -= h;
      segs += `<rect class="${k[3]}" x="${(i * bw).toFixed(2)}" y="${y.toFixed(2)}" width="${Math.max(bw - 0.6, 0.4).toFixed(2)}" height="${h.toFixed(2)}"></rect>`;
    }
    bars += `<g data-t="${s.t}">${segs}</g>`;
  }
  const band = ulBand(ax, W, H);
  const wk = ucWeekMarks(ax.first, ax.first + ax.n * ax.ms, ucNow(), W, H, t => (t - ax.first) / (ax.n * ax.ms) * W);
  return `<div class="ucchart" data-chart="burn">${band.label}${wk.over}<svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" role="img" ` +
    `aria-label="tokens per minute over time">${band.svg}${bars}${wk.svg}</svg>` +
    `<div class="ucaxis"><span>${ucFmtWhen(ax.first)}</span><span data-n="peak" data-tip="${esc(USAGE_TIPS.peak)}">peak ${usageTokens(Math.round(peak))}/min</span>` +
    `<span>${ucFmtWhen(ax.first + (ax.n - 1) * ax.ms)}</span></div>` +
    `<b class="ucburntag" hidden></b><div class="ucread" aria-live="off">hover a bar</div></div>`;
}

// Where the time axis puts its labels: hours on the day ranges, local midnights on the week. `hourly` is the
// zoomed chart, which holds one 5h window and so wants a label an hour.
function ucTicks(first, end, hourly) {
  const out = [], d = new Date(first);
  if (ucWide() && !hourly && end - first >= 2 * 86400000) {
    d.setHours(0, 0, 0, 0);
    while (d.getTime() < first) d.setDate(d.getDate() + 1);
    for (; d.getTime() <= end; d.setDate(d.getDate() + 1)) out.push([d.getTime(), d.toLocaleDateString([], { weekday: "short", day: "numeric" })]);
    return out;
  }
  const step = hourly ? 60 : { "1h": 10, "6h": 60, "24h": 180 }[UC.range] || 180;
  if (step < 60) d.setMinutes(Math.floor(d.getMinutes() / step) * step, 0, 0); else d.setMinutes(0, 0, 0);
  const ok = t => step < 60 || t.getHours() % (step / 60) === 0;
  while (d.getTime() < first || !ok(d)) d.setTime(d.getTime() + (step < 60 ? step : 60) * 60000);
  for (; d.getTime() <= end; d.setTime(d.getTime() + step * 60000)) out.push([d.getTime(), ulPad(d.getHours()) + ":" + ulPad(d.getMinutes())]);
  return out;
}

// A round tick step (1, 2 or 5 times a power of ten) that puts about four ticks under `max`. 0 when there is no max.
function ucNiceStep(max) {
  if (!(max > 0) || !isFinite(max)) return 0;
  const raw = max / 4, p = 10 ** Math.floor(Math.log10(raw)), f = raw / p;
  return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10) * p;
}

function ucCards(cardRows, series) {
  const ax = ucAxis(series);
  const rows = [...cardRows.values()].sort((a, b) => ucShown(b.sums) - ucShown(a.sums));
  const top = rows.slice(0, UC.cardsShown);
  const rest = rows.slice(UC.cardsShown);
  let peak = 0;
  const cell = (label, room, id, per, cost, other) => {
    let m = 0;
    for (const v of per.values()) m = Math.max(m, v);
    peak = Math.max(peak, m);
    return { label, room, id, per, cost, other };
  };
  const cells = top.map(c => cell(ucTitle(c.room, c.id), c.room, c.id, c.per, ucShown(c.sums), false));
  if (rest.length) {
    const per = new Map();
    let cost = 0;
    for (const c of rest) {
      cost += ucShown(c.sums);
      for (const [t, v] of c.per) per.set(t, (per.get(t) || 0) + v);
    }
    cells.push(cell(`${rest.length} more`, "", "", per, cost, true));
  }
  const W = 200, H = 40, bw = W / ax.n;
  let html = `<div class="ucminis ucminis-cards">`;
  for (const c of cells) {
    let m = 0;
    for (const v of c.per.values()) m = Math.max(m, v);
    let bars = "";
    for (const [t, v] of c.per) {
      const i = Math.round((t - ax.first) / ax.ms);
      if (i < 0 || i >= ax.n || !(v > 0)) continue;
      const h = v / (m || 1) * (H - 2);
      bars += `<rect class="uck-bar" x="${(i * bw).toFixed(2)}" y="${(H - h).toFixed(2)}" width="${Math.max(bw - 0.4, 0.4).toFixed(2)}" height="${h.toFixed(2)}"></rect>`;
    }
    const attrs = c.other ? "" : ` data-room="${esc(c.room)}" data-id="${esc(c.id)}"`;
    const pi = c.other ? -1 : UC.plot.indexOf(ucKey(c.room, c.id));
    html += `<div class="ucmini${c.other ? " other" : ""}${pi >= 0 ? " sel ucpc" + (pi % UC_PLOT_COLOURS) : ""}"${attrs} data-key="${esc(ucKey(c.room, c.id))}">` +
      `<div class="ucminit"><span class="uctitle">${c.room && UC.rooms && Object.keys(UC.rooms).length > 1 ? `<span class="ucroom">${esc(c.room)}</span> ` : ""}${esc(c.label)}</span>` +
      `<b data-n="card:${esc(ucKey(c.room, c.id))}" data-tip="${esc(USAGE_TIPS.cardTotal)}">${usageTokens(c.cost)}</b></div>` +
      `<svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">${bars}</svg></div>`;
  }
  html += `</div>`;
  if (rest.length) html += `<div class="ucmorebtns ucranges"><button type="button" data-more="10">10 more</button><button type="button" data-more="all">all ${rows.length}</button></div>`;
  else if (UC.cardsShown > UC_TOP_CARDS) html += `<div class="ucmorebtns ucranges"><button type="button" data-more="less">fewer</button></div>`;
  return html;
}

function ucSplit(total, causes, cardRows) {
  const sum = ucShown(total) || 1;
  let bar = "", legend = "";
  for (const k of ucKindsShown()) {
    const v = Number(total[k[0]]) || 0;
    if (v > 0) bar += `<span class="${k[3]}" style="width:${(v / sum * 100).toFixed(2)}%" data-tip="${k[1]}: ${usageTokens(v)}"></span>`;
    legend += `<span class="uctip" data-tip="${esc(USAGE_TIPS[k[2]])}"><i class="${k[3]}"></i>${k[1]} <b data-n="kind:${k[0]}">${usageTokens(v)}</b></span>`;
  }
  let line = "";
  if (!UC.cacheReads) {
    const read = Number(total.cache_read) || 0;
    const all = read + ucCounted(total);
    const pct = all ? Math.round(read / all * 100) : 0;
    line = `<div class="uclegend uccacheline" data-tip="${esc(ucCacheTip())}">cache reads <b data-n="cacheread">${usageTokens(read)}</b> · not in these charts · ` +
      `${pct}% of input was served from the cache${ucKeepalivePhrase(causes, cardRows)}</div>`;
  }
  return `<div class="ucsplit">${bar}</div><div class="uclegend">${legend}</div>${line}`;
}

function ucCauseTable(causes) {
  const rows = Object.entries(causes).sort((a, b) => ucShown(b[1]) - ucShown(a[1]));
  if (!rows.length) return "";
  const dim = !UC.cacheReads;
  return `<div class="uccauses${dim ? " withread" : ""}">` + rows.map(([c, s]) =>
    `<span${USAGE_TIPS["cause_" + c] ? ` data-tip="${esc(USAGE_TIPS["cause_" + c])}"` : ""}>${esc(USAGE_CAUSES[c] || c)}</span>` +
    `<span data-n="ccount:${esc(c)}" data-tip="${esc(USAGE_TIPS.causeCount)}">${esc(usageCount(c, s))}</span>` +
    `<span data-n="ctok:${esc(c)}" data-tip="${esc(UC.cacheReads ? USAGE_TIPS.causeAll : USAGE_TIPS.causeCounted)}">${usageTokens(ucShown(s))}</span>` +
    (dim ? `<span class="uccread" data-n="cread:${esc(c)}" data-tip="${esc(USAGE_TIPS.read)}">${usageTokens(s.cache_read)} cache read</span>` : "")).join("") + `</div>`;
}

// ---- the too-old line, the cache and keep-alive line, and the polish rules ----

// The build of a room, as the hub lists it (the tab reads what the rooms pane already holds).
function ucRoomBuild(name) {
  const all = [].concat(typeof hubRooms !== "undefined" ? hubRooms : [],
    typeof hubInventory !== "undefined" && hubInventory ? hubInventory : []);
  const r = all.find(x => x.name === name && x.version);
  if (!r) return "";
  const v = String(r.version);
  const m = v.match(/\b[0-9a-f]{7,40}\b/);
  return m ? m[0].slice(0, 7) : v.slice(0, 12);
}

// A 404 from /v1/usage: the room's build predates the endpoint.
function ucOldLine(name) {
  const build = ucRoomBuild(name);
  return `<div class="ucmissing" data-room="${esc(name)}"><b>${esc(name || "this room")}</b> ` +
    `${build ? `build ${esc(build)} ` : ""}predates usage (needs ${UC_USAGE_BUILD} or later). ` +
    `Update the room to see its usage here.</div>`;
}

// The keep-alive phrase: what the refreshes counted, and how many cards they kept warm in this range.
function ucKeepalivePhrase(causes, cardRows) {
  const ka = causes && causes.keepalive;
  if (!ka || !(ka.rows > 0)) return "";
  const warm = new Set([...UC.kaCards].filter(k => cardRows && cardRows.has(k)));
  for (const [k, c] of (cardRows || new Map())) {
    const t = (typeof lastTasks !== "undefined" ? lastTasks : []).find(x =>
      bareId(x.id) === c.id && (!c.room || (x.room || roomOf(x.id) || roomNow()) === c.room));
    if (t && t.keepalive && t.keepalive.refreshes > 0) warm.add(k);
  }
  const n = warm.size;
  return ` · <span data-n="kaphrase">keep-alive spent ${usageTokens(ucCounted(ka))} counted and kept ${n} card${n === 1 ? "" : "s"} warm</span>`;
}

// The hint. The board holds no break-even figure (the daemon keeps each card's budget in
// its own keepalive rows and sends the board only refreshes and state), so it stays a definition.
function ucCacheTip() {
  return "cache reads are input tokens read back from the prompt cache, apart from the counted tokens. " +
    "the percentage is cache read over cache read plus uncached in plus cache write. " +
    "keep-alive is the refreshes that keep a card's cache warm while it is idle, counted the same way";
}

// After each paint: fade the numbers that changed and grow the bars that are new, on a live
// event only. A load, a range change or a toggle is a redraw, never an animation.
function ucAfterPaint(body) {
  const live = UC.live;
  const seen = new Map();
  for (const el of body.querySelectorAll("[data-n]")) {
    const k = el.getAttribute("data-n"), v = el.textContent;
    seen.set(k, v);
    if (live && UC.seen.has(k) && UC.seen.get(k) !== v) el.classList.add("ucfade");
  }
  UC.seen = seen;
  const bars = new Set();
  for (const g of body.querySelectorAll(".ucchart[data-chart=burn] g[data-t]")) {
    const k = UC.range + "|" + UC.room + "|" + g.dataset.t;
    bars.add(k);
    if (live && UC.bars.size && !UC.bars.has(k)) g.classList.add("ucgrow");
  }
  UC.bars = bars;
}

// ---- the card's own small chart, in its details ----

async function paintCardUsageChart(t) {
  const box = document.getElementById("d-usage-chart");
  if (!box || !t) return;
  const room = t.room || roomOf(t.id) || roomNow();
  const id = bareId(t.id);
  const since = Math.floor((Date.now() - 86400000) / 1000) * 1000;
  const got = await ucFetchRoom(room, since, 900, id);
  if (!current || current.id !== t.id) return;
  if (got.state !== "ok") { box.innerHTML = `<div class="ucnote">24h chart: ${esc(got.why)}</div>`; return; }
  const m = ucIngest(got.series, 900);
  const first = Math.floor(since / 900000) * 900000;
  const n = 97;
  let peak = 1;
  for (const b of m.values()) peak = Math.max(peak, ucShown(b.total));
  const W = 300, H = 40, bw = W / n;
  let bars = "";
  for (const b of m.values()) {
    const i = Math.round((b.t - first) / 900000);
    if (i < 0 || i >= n) continue;
    let y = H;
    for (const k of ucKindsShown()) {
      const h = (Number(b.total[k[0]]) || 0) / peak * (H - 2);
      if (h <= 0) continue;
      y -= h;
      bars += `<rect class="${k[3]}" x="${(i * bw).toFixed(2)}" y="${y.toFixed(2)}" width="${Math.max(bw - 0.3, 0.3).toFixed(2)}" height="${h.toFixed(2)}"></rect>`;
    }
  }
  box.innerHTML = m.size
    ? `<svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">${bars}</svg>` +
      `<div class="ucnote">last 24h · <a href="#" data-openusage="1">open in the usage tab</a></div>`
    : `<div class="ucnote">no turn in the last 24h</div>`;
  const a = box.querySelector("[data-openusage]");
  if (a) a.onclick = ev => {
    ev.preventDefault();
    const dlg = document.getElementById("detail");
    if (dlg && dlg.close) dlg.close();
    UC.card = { room, id };
    switchView("usage");
  };
}

// ---- the cache reads toggle: a daemon setting, asked for once and told by the settings event ----

function ucHaveSetting(s) {
  if (s && s.usage_week_reset && s.usage_week_reset.tz) {
    const w = s.usage_week_reset;
    if (w.day !== UC.weekReset.day || w.time !== UC.weekReset.time || w.tz !== UC.weekReset.tz) {
      UC.weekReset = { day: w.day, time: w.time, tz: w.tz };
      if (typeof isViewing === "function" && isViewing("usage")) {
        if (UC.range === "week") loadUsageTab(); else ucPaint();
      }
    }
    ucPaintReset();
  }
  if (!s || typeof s.usage_cache_reads !== "boolean") return;
  UC.cacheKnown = true;
  if (s.usage_cache_reads === UC.cacheReads) return;
  UC.cacheReads = s.usage_cache_reads;
  if (typeof isViewing === "function" && isViewing("usage")) ucPaint();
}

async function ucAskSetting() {
  if (UC.cacheKnown) return;
  UC.cacheKnown = true;
  try { ucHaveSetting(await api("/v1/settings")); } catch (e) { /* stays off */ }
}

async function ucSetCacheReads(on) {
  UC.cacheReads = on;
  ucPaint();
  try {
    ucHaveSetting(await api("/v1/settings", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ usage_cache_reads: on }),
    }));
  } catch (e) { /* shown here anyway, and the daemon is asked again on the next open */ UC.cacheKnown = false; }
}

// The weekly reset control: a button that names the setting and opens a small form to change it.
function ucPaintReset() {
  const b = document.getElementById("uc-reset");
  if (!b) return;
  const lab = document.getElementById("uc-reset-label");
  if (lab) lab.textContent = "resets " + ucWeekName(ucNow());
  const c = UC.weekReset;
  const f = id => document.getElementById(id);
  if (f("uc-reset-day") && !f("uc-reset-form").contains(document.activeElement)) {
    f("uc-reset-day").value = c.day;
    f("uc-reset-time").value = c.time;
    f("uc-reset-tz").value = c.tz;
  }
}

async function ucSaveReset() {
  const f = id => document.getElementById(id);
  const err = f("uc-reset-err");
  err.textContent = "";
  const body = { usage_week_reset: { day: f("uc-reset-day").value, time: f("uc-reset-time").value, tz: f("uc-reset-tz").value } };
  try {
    ucHaveSetting(await api("/v1/settings", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }));
    f("uc-reset-form").hidden = true;
  } catch (e) { err.textContent = e.message; }
}

// ---- wiring, by delegation ----

document.addEventListener("click", ev => {
  const rb = ev.target.closest && ev.target.closest("#uc-ranges button");
  const cb = ev.target.closest && ev.target.closest("#uc-cache");
  if (cb) { ucSetCacheReads(!UC.cacheReads); return; }
  if (ev.target.closest && ev.target.closest("#uc-reset")) { const f = document.getElementById("uc-reset-form"); f.hidden = !f.hidden; ucPaintReset(); return; }
  if (ev.target.closest && ev.target.closest("#uc-reset-save")) { ucSaveReset(); return; }
  if (rb) { UC.range = rb.dataset.range; UC.off = 0; loadUsageTab(); return; }
  const more = ev.target.closest && ev.target.closest(".ucmorebtns button");
  if (more) { const m = more.dataset.more; UC.cardsShown = m === "all" ? Infinity : m === "less" ? UC_TOP_CARDS : UC.cardsShown + 10; ucPaint(); return; }
  const sub = ev.target.closest && ev.target.closest("#uc-sub button");
  if (sub) { UC.sub = sub.dataset.sub; ucPaint(); return; }
  const mini = ev.target.closest && ev.target.closest(".ucmini[data-id]");
  if (mini) { ucTogglePlot(mini.dataset.key); return; }
});

document.addEventListener("change", ev => {
  if (ev.target && ev.target.id === "uc-room") { UC.room = ev.target.value; UC.card = null; loadUsageTab(); }
});

document.addEventListener("mousemove", ev => {
  const g = ev.target.closest && ev.target.closest(".ucchart[data-chart=burn] g[data-t]");
  if (!g) return;
  const chart = g.closest(".ucchart");
  const t = Number(g.dataset.t);
  const nodes = [...UC_KINDS]; // all five, whatever the toggle says
  let b = null;
  for (const n of Object.keys(UC.rooms)) {
    const x = UC.rooms[n].buckets && UC.rooms[n].buckets.get(t);
    if (x) { b = b || ucSums(); ucAdd(b, x.total); }
  }
  if (!b) return;
  const d = new Date(t);
  const when = `${UH_DOW[d.getDay()]} ${ulPad(d.getMonth() + 1)}-${ulPad(d.getDate())} ${ucHM(t)}`;
  const rate = ucShown(b) / (UC.bw / 60);
  chart.querySelector(".ucread").textContent = ucFmtWhen(t) + " · " +
    nodes.map(k => `${k[1]} ${usageTokens(b[k[0]])}`).join(" · ");
  const tag = chart.querySelector(".ucburntag");
  if (!tag) return;
  tag.textContent = `${when} · ${usageTokens(ucShown(b))} tokens · ${ucNum(rate)}/min`;
  tag.hidden = false;
  const r = chart.getBoundingClientRect(), px = ev.clientX - r.left;
  tag.style.left = px.toFixed(1) + "px";
  tag.classList.toggle("flip", px + tag.offsetWidth + 10 > r.width && px > r.width - px);
});

document.addEventListener("mouseout", ev => {
  const chart = ev.target.closest && ev.target.closest(".ucchart[data-chart=burn]");
  if (!chart || (ev.relatedTarget && chart.contains(ev.relatedTarget))) return;
  const tag = chart.querySelector(".ucburntag");
  if (tag) tag.hidden = true;
});

const ucNum = n => isFinite(n) ? usageTokens(Math.round(n)) : "–";
