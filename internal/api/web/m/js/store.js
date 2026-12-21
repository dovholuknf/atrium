// The phone page's data: the cards and the pending permissions, kept current from the same API and event stream the
// board reads. Nothing here loads the board's scripts, so a desktop change cannot break the phone.
//
// `window.mStore` is the contract with compose.js and perms.js: cards, perms and on, plus the growlers that
// growl.js reads. Everything else this page needs from the network lives on `window.mNet`.
//
// EVENT DRIVEN. The stream says what changed and only that is re-read. The one poll is a safety resync of 60s while
// the page is visible, for what a stream that dropped without closing cannot say.
(function () {
  "use strict";

  const ROOM_KEY = "atrium.room"; // js/rooms.js, the room the operator scoped the board to
  const RESYNC_MS = (window.__mResyncMs) || 60000;
  const BACKOFF = [1000, 2000, 4000, 8000, 15000, 30000];

  const cards = new Map();
  let perms = [];
  let live = false;
  let loaded = false;
  // True from a page coming back to the front until the list read after it lands. What the store holds then is whatever
  // it held when the page went away, so a figure drawn from it (the usage line) waits rather than flashing old.
  let stale = false, hiddenAt = 0;
  let hub = false;
  let rooms = [];
  // The hub's growlers, whole set each time. Nothing is fetched: the hub says the set when a stream opens and on
  // every change, and a page with no hub never hears one.
  let growls = [];
  let growlsRemind = [];
  const subs = { cards: new Set(), perms: new Set(), live: new Set(), rooms: new Set(), growls: new Set() };

  function roomNow() {
    try { return localStorage.getItem(ROOM_KEY) || ""; } catch (e) { return ""; }
  }

  // The board's fetch wrapper puts the room it is scoped to in one header, and this page reads the same choice.
  function api(path, opts) {
    opts = Object.assign({}, opts);
    const room = roomNow();
    const headers = new Headers(opts.headers || {});
    if (room && !headers.get("X-Atrium-Room")) headers.set("X-Atrium-Room", room);
    if (opts.body && !headers.get("Content-Type")) headers.set("Content-Type", "application/json");
    opts.headers = headers;
    return fetch(path, opts).then(async res => {
      if (res.status === 401) { const err = new Error("sign in again"); err.status = 401; throw err; }
      if (!res.ok && res.status !== 204) {
        let msg = "", body = null;
        try { msg = await res.text(); } catch (e) {}
        try { body = JSON.parse(msg); msg = body.error || msg; } catch (e) {}
        const err = new Error(String(msg).trim() || res.statusText || ("HTTP " + res.status));
        err.status = res.status;
        // The rest of a refusal, for the one that has somewhere to go: a name two rooms hold lists them.
        if (body && typeof body === "object") err.body = body;
        throw err;
      }
      if (res.status === 204) return null;
      const ct = res.headers.get("Content-Type") || "";
      return ct.indexOf("json") >= 0 ? res.json() : res.text();
    });
  }

  // Copied from js/notify.js (bareId, roomOf): the aggregate view tags an id as `room~id` only while more than one
  // room is attached.
  function bareId(id) {
    const s = String(id);
    const i = s.indexOf("~");
    return i > 0 ? s.slice(i + 1) : s;
  }
  function roomOf(id) {
    const s = String(id);
    const i = s.indexOf("~");
    return i > 0 ? s.slice(0, i) : "";
  }

  // Changes are announced once per turn of the event loop, however many arrived together.
  const dirty = { cards: false, perms: false, live: false, rooms: false, growls: false };
  let flushing = false;
  function mark(kind) {
    dirty[kind] = true;
    if (flushing) return;
    flushing = true;
    queueMicrotask(() => {
      flushing = false;
      for (const k of Object.keys(dirty)) {
        if (!dirty[k]) continue;
        dirty[k] = false;
        subs[k].forEach(fn => { try { fn(); } catch (e) { console.error(e); } });
      }
    });
  }

  // ── reads ────────────────────────────────────────────────────────────────
  // A read that failed is tried again on a backoff while the page is in front. Right after a hub restart the stream can be
  // up before the room answers, and the one read the stream opening asks for would otherwise stand for the 60s resync.
  // Counted per read, so one that keeps failing backs off on its own. Not retried on a refusal: a 401 or 403 stays one
  // until somebody signs in again.
  let tasksFails = 0, permsFails = 0;
  const retryMs = n => Math.min(1000 * Math.pow(2, Math.max(0, n - 1)), 15000);
  const refused = e => !!e && (e.status === 401 || e.status === 403);
  let tasksTimer = 0, tasksBusy = false, tasksAgain = false;
  // Rows and removals the stream delivered while a list read was in flight, id to the row or null. The read's answer
  // may be older than they are, so they are laid over it.
  let during = null;
  function tasksSoon(ms) {
    clearTimeout(tasksTimer);
    tasksTimer = setTimeout(loadTasks, ms == null ? 150 : ms);
  }
  async function loadTasks() {
    if (tasksBusy) { tasksAgain = true; return; }
    tasksBusy = true;
    during = new Map();
    try {
      const r = await api("/v1/tasks");
      const next = new Map();
      ((r && r.tasks) || []).forEach(t => { if (t && t.id) next.set(t.id, t); });
      during.forEach((row, id) => { if (row) next.set(id, row); else next.delete(id); });
      cards.clear();
      next.forEach((v, k) => cards.set(k, v));
      loaded = true;
      stale = false;
      tasksFails = 0;
      if (window.mTime) window.mTime.src("list-read");
      mark("cards");
    } catch (e) {
      // Keep what is held, and ask again soon.
      if (!refused(e) && document.visibilityState === "visible") tasksSoon(retryMs(++tasksFails));
    }
    tasksBusy = false;
    during = null;
    if (tasksAgain) { tasksAgain = false; tasksSoon(); }
  }

  let permsTimer = 0, permsBusy = false, permsAgain = false;
  function permsSoon(ms) {
    clearTimeout(permsTimer);
    permsTimer = setTimeout(loadPerms, ms == null ? 150 : ms);
  }
  async function loadPerms() {
    if (permsBusy) { permsAgain = true; return; }
    permsBusy = true;
    try {
      const r = await api("/v1/permissions");
      perms = (r && r.permissions) || [];
      permsFails = 0;
      mark("perms");
    } catch (e) {
      if (!refused(e) && document.visibilityState === "visible") permsSoon(retryMs(++permsFails));
    }
    permsBusy = false;
    if (permsAgain) { permsAgain = false; permsSoon(); }
  }

  async function loadRooms() {
    try {
      const res = await fetch("/_hub/rooms", { headers: { Accept: "application/json" } });
      if (!res.ok) throw new Error("not a hub");
      const got = await res.json();
      hub = true;
      rooms = ((got && got.rooms) || []).map(r => r.name).filter(Boolean).sort();
    } catch (e) {
      hub = false;
      rooms = [];
    }
    mark("rooms");
  }

  // ── the skin ─────────────────────────────────────────────────────────────
  // The remembered one is applied by the page head before the first paint. This is the daemon's answer, which wins,
  // the same rule as `applyResolvedSkin` in js/notes-files.js.
  async function loadSkin() {
    try {
      const s = await api("/v1/settings");
      const names = (s && s.board_skins) || [];
      const now = (s && s.board_skin) || names[0] || "";
      const root = document.documentElement;
      const key = "atrium.skin" + (roomNow() ? "." + roomNow() : "");
      if (now && names.length && now !== names[0]) {
        root.setAttribute("data-skin", now);
        try { localStorage.setItem(key, now); } catch (e) {}
      } else {
        root.removeAttribute("data-skin");
        try { localStorage.removeItem(key); } catch (e) {}
      }
      window.dispatchEvent(new Event("m-skin"));
    } catch (e) {}
  }

  // ── the stream ───────────────────────────────────────────────────────────
  let es = null, attempt = 0, retryTimer = 0;
  function eventsURL() {
    if (!hub) return "/v1/events";
    const room = roomNow();
    return room ? "/v1/events/room/" + encodeURIComponent(room) : "/v1/events/hub";
  }
  function setLive(v) {
    if (live === v) return;
    live = v;
    mark("live");
  }
  function onTask(e) {
    let d = null;
    try { d = JSON.parse(e.data); } catch (err) {}
    // A row the daemon marks whole (`row: 1`) is put in place. Anything else is a reason to read again, because a
    // partial row over a whole one would strip the asks and the seen state from a card.
    if (d && d.row === 1 && d.id) {
      cards.set(d.id, d);
      if (during) during.set(d.id, d);
      if (window.mTime) window.mTime.src("event");
      mark("cards");
      return;
    }
    tasksSoon();
  }
  function onRemoved(e) {
    let d = {};
    try { d = JSON.parse(e.data) || {}; } catch (err) {}
    if (d.id) {
      if (during) during.set(d.id, null);
      if (cards.delete(d.id)) mark("cards");
      return;
    }
    tasksSoon();
  }
  // The chat tab keeps a frame per card and hides the ones not shown. A hidden frame holds no stream, so the browser's
  // handful of connections to this host are not spent on pages nobody is looking at.
  let parked = false;
  function connect() {
    clearTimeout(retryTimer);
    if (parked) return;
    if (es) { try { es.close(); } catch (e) {} es = null; }
    const src = new EventSource(eventsURL());
    es = src;
    src.onopen = () => {
      attempt = 0;
      setLive(true);
      // The stream coming back is the first sign the daemon is back, and whatever this page held was decided by a
      // daemon that may not be the one running now.
      tasksSoon(0);
      permsSoon(0);
      loadSkin();
    };
    src.onerror = () => {
      setLive(false);
      // Reopened here, with a backoff, rather than left to the browser's fixed retry, so the live dot tells the truth
      // about a drop and a long outage does not hammer the hub.
      try { src.close(); } catch (e) {}
      if (es === src) es = null;
      const wait = BACKOFF[Math.min(attempt, BACKOFF.length - 1)] * (0.8 + Math.random() * 0.4);
      attempt++;
      clearTimeout(retryTimer);
      retryTimer = setTimeout(connect, wait);
    };
    src.addEventListener("task", onTask);
    src.addEventListener("task-removed", onRemoved);
    src.addEventListener("permission", () => permsSoon());
    src.addEventListener("rooms", () => { loadRooms(); tasksSoon(); });
    src.addEventListener("change-request", () => { if (window.mRequests) window.mRequests.onEvent(); });
    src.addEventListener("item", () => { if (window.mItems) window.mItems.onEvent(); });
    src.addEventListener("growls", e => {
      let d = null;
      try { d = JSON.parse(e.data); } catch (err) { return; }
      if (!d || !Array.isArray(d.growls)) return;
      growls = d.growls;
      growlsRemind = Array.isArray(d.remind) ? d.remind : [];
      mark("growls");
    });
  }

  // The safety resync, and a page coming back to the front reads everything again.
  setInterval(() => {
    if (document.visibilityState !== "visible" || parked) return;
    tasksSoon(0);
    permsSoon(0);
  }, RESYNC_MS);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") hiddenAt = Date.now();
    if (document.visibilityState !== "visible" || parked) return;
    if (loaded && hiddenAt && Date.now() - hiddenAt > 5000) stale = true;
    if (!es) { attempt = 0; connect(); }
    tasksSoon(0);
    permsSoon(0);
  });
  window.addEventListener("online", () => { if (!live) { attempt = 0; connect(); } });
  let wornVars = [];
  window.addEventListener("message", e => {
    if (e.source !== window.parent || e.origin !== location.origin || !e.data || typeof e.data.atriumChatWear !== "object") return;
    // Card colours set to standard in this browser (js/themes.js `cardThemesPlain`; "plain" is the older spelling): the
    // card's palette is not worn.
    const vars = /^(standard|plain)$/.test(localStorage.getItem("atrium.cardThemes") || "") ? {} : e.data.atriumChatWear || {};
    for (const k of wornVars) if (!(k in vars)) document.body.style.removeProperty(k);
    for (const k of Object.keys(vars)) document.body.style.setProperty(k, vars[k]);
    wornVars = Object.keys(vars);
    document.body.classList.toggle("worn", wornVars.length > 0);
  });
  window.addEventListener("message", e => {
    if (e.source !== window.parent || e.origin !== location.origin || !e.data || typeof e.data.atriumChatPark !== "boolean") return;
    if (parked === e.data.atriumChatPark) return;
    parked = e.data.atriumChatPark;
    if (parked) {
      clearTimeout(retryTimer);
      if (es) { try { es.close(); } catch (err) {} es = null; }
      return;
    }
    attempt = 0;
    connect();
  });

  function on(kind, fn) {
    const set = subs[kind];
    if (!set) throw new Error("mStore.on: unknown kind " + kind);
    set.add(fn);
    return () => set.delete(fn);
  }

  window.mStore = {
    cards() { return Array.from(cards.values()); },
    card(id) {
      if (cards.has(id)) return cards.get(id);
      // The same card under a different tag: one room attached is bare, two is `room~id`.
      const bare = bareId(id);
      for (const [k, v] of cards) if (bareId(k) === bare) return v;
      return null;
    },
    perms() { return perms.slice(); },
    // Open and snoozed rows in the hub's order, and the ids a reminder tick named.
    growls() { return growls.slice(); },
    remind() { return growlsRemind.slice(); },
    // After the hub answered a dismiss or an undo, so the strip moves before the next event confirms it.
    setGrowl(row) {
      if (!row || !row.id) return;
      const i = growls.findIndex(g => g.id === row.id);
      if (i >= 0) growls[i] = row;
      else growls.push(row);
      growls.sort((a, c) => (a.urgency || 9) - (c.urgency || 9) || String(a.raised_at).localeCompare(String(c.raised_at)));
      mark("growls");
    },
    dropGrowl(id) {
      const n = growls.length;
      growls = growls.filter(g => g.id !== id);
      if (growls.length !== n) mark("growls");
    },
    on(kind, fn) { return on(kind, fn); },
  };

  window.mNet = {
    api,
    live() { return live; },
    loaded() { return loaded; },
    fresh() { return !stale; },
    hub() { return hub; },
    rooms() { return rooms.slice(); },
    room: roomNow,
    // Leaves the room this page was scoped to, and reads everything again: the cards, the permissions and the stream,
    // which is addressed by room.
    clearRoom() {
      try { localStorage.removeItem(ROOM_KEY); } catch (e) {}
      cards.clear();
      loaded = false;
      mark("cards");
      mark("rooms");
      connect();
      tasksSoon(0);
      permsSoon(0);
    },
    roomOf,
    bareId,
    // A card read alone, put in place when the list has not been read yet, so a page named for one card need not wait for
    // all of them.
    seed(row) {
      if (!row || !row.id || cards.has(row.id)) return;
      cards.set(row.id, row);
      mark("cards");
    },
    // Reads the cards now, for a caller that has just changed one.
    refresh() { tasksSoon(0); },
    on(kind, fn) { return on(kind, fn); },
    // The board's own room chip is the reference: with several rooms attached and none chosen, tags are shown.
    manyRooms() { return hub && (roomNow() ? false : rooms.length > 1); },
    start() {
      loadSkin();
      loadRooms().then(connect, connect);
    },
  };
})();
