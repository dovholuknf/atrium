// THE TERMINAL LIST'S SORT AND GROUP FOLLOW THE OPERATOR. Loaded by the board and by the phone page, after prefs-live.js.
//
// The list's choices live in localStorage (js/cardrules.js reads and writes them), so each browser had its own. This
// mirrors a few of those keys to the daemon's `list_view` setting and back, so a phone and a desktop show the same groups
// in the same order with nothing set on the phone.
//
//   - On load: the daemon's value, when it has one, is written into localStorage and the list is told through the same
//     `storage` event another window would send. When it has none, this browser's own keys seed it, once.
//   - On a write to one of the keys here (from any code, through localStorage.setItem): sent to the daemon, a moment later.
//   - On coming back to the tab: read again, so a change made on the other device shows.
//
// A grouping EXPRESSION (`by`, `order`) is never sent. It is code this browser compiles, and it stays in this browser's
// localStorage (internal/api/AGENTS.md). A browser grouping by an expression sends no mode either, so the shared mode is
// left as it was. The phone reading a shared mode keeps its own expression fields, which are empty unless typed there.
//
// Shown per device and not shared: the show chips (a phone and a desktop differ on purpose), folds, needs/all.
(function () {
  const KEYS = ["atrium.termSort", "atrium.grouping", "atrium.grouping.terms", "atrium.emptygroups.terms"];
  const CODE_FIELDS = ["by", "order"];
  // Set while a change here has not reached the daemon, so a reload before the send does not put the old value back.
  const UNSENT = "atrium.listview.unsent";
  const store = window.localStorage;
  const rawSet = Storage.prototype.setItem;
  let live = false;
  let timer = 0;
  let sending = false;

  const parse = v => { try { return JSON.parse(v); } catch (e) { return null; } };
  const isObj = v => v && typeof v === "object" && !Array.isArray(v);

  // What this browser would send: its keys, with the expression fields out. `forbid` is whether the browser is grouping
  // by code, in which case the mode is not a thing the other devices can follow.
  function mine() {
    const out = {};
    for (const k of KEYS) {
      const raw = store.getItem(k);
      if (raw === null) continue;
      if (k === "atrium.termSort" || k.startsWith("atrium.emptygroups")) { out[k] = raw; continue; }
      const o = parse(raw);
      if (!isObj(o)) continue;
      const clean = Object.assign({}, o);
      const code = clean.mode === "code" || (!clean.picked && String(clean.by || "").trim() !== "");
      CODE_FIELDS.forEach(f => delete clean[f]);
      if (code) { delete clean.mode; delete clean.picked; }
      out[k] = clean;
    }
    return out;
  }

  const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

  async function send() {
    timer = 0;
    sending = true;
    try {
      const res = await fetch("/v1/settings", { method: "POST", headers: sharedViewHeaders(true), body: JSON.stringify({ list_view: mine() }) });
      // A refused value would be refused again, so only signed out or a server fault keeps the mark, as a newer change does.
      if (res.status < 500 && res.status !== 401 && !timer) store.removeItem(UNSENT);
    } catch (e) { /* the mark stays, so the next load or change sends it */ }
    sending = false;
  }

  function sharedViewHeaders(json) {
    const h = {};
    if (json) h["Content-Type"] = "application/json";
    try {
      const room = store.getItem("atrium.room") || "";
      if (room) h["X-Atrium-Room"] = room;
    } catch (e) {}
    return h;
  }

  // Writes the daemon's value into localStorage, keeping this browser's own expression fields. Returns the keys changed.
  function apply(shared) {
    const changed = [];
    for (const k of KEYS) {
      if (!(k in shared)) continue;
      let next;
      if (k === "atrium.termSort" || k.startsWith("atrium.emptygroups")) next = String(shared[k]);
      else if (isObj(shared[k])) {
        const own = parse(store.getItem(k)) || {};
        next = {};
        CODE_FIELDS.forEach(f => { if (own[f] !== undefined) next[f] = own[f]; });
        // This browser grouping by code keeps it: the shared value has no mode to give it.
        Object.assign(next, shared[k]);
        next = JSON.stringify(next);
      } else continue;
      if (store.getItem(k) === next) continue;
      rawSet.call(store, k, next);
      changed.push(k);
    }
    return changed;
  }

  // The board's api() shares one settings read between callers. The phone page has no global api(), so it reads directly.
  async function readSettings() {
    if (typeof api === "function") return api("/v1/settings");
    const res = await fetch("/v1/settings", { headers: sharedViewHeaders(false) });
    if (!res.ok) throw new Error(res.statusText);
    return res.json();
  }

  async function pull() {
    if (store.getItem(UNSENT)) {
      live = true;
      await send();
      return;
    }
    let s;
    try { s = await readSettings(); } catch (e) { return; }
    const shared = s && s.list_view;
    if (shared && Object.keys(shared).length) {
      for (const k of apply(shared)) {
        // The event another window of this browser would have sent, so the list repaints the way it does for that.
        try { dispatchEvent(new StorageEvent("storage", { key: k, storageArea: store })); } catch (e) {}
      }
    } else if (Object.keys(mine()).length) {
      await send();
    }
    live = true;
  }

  Storage.prototype.setItem = function (k, v) {
    rawSet.apply(this, arguments);
    if (this === store && live && KEYS.includes(k)) {
      rawSet.call(store, UNSENT, "1");
      clearTimeout(timer);
      timer = setTimeout(send, 300);
    }
  };

  // core.js, which defines api(), loads after this file.
  document.addEventListener("DOMContentLoaded", pull);
  document.addEventListener("visibilitychange", () => { if (!document.hidden && !sending && !timer) pull(); });
})();
