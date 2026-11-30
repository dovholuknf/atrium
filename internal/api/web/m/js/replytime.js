// Times each reply on the phone page, for finding where the seconds between the beep and the text go. Off unless the
// replytime switch is on (the board's experimental features, or `/m?replytime=1` on the phone, `=0` to end it).
//
// A record opens when a card's `output_at` moves, which is the room saying a reply is stored. Every step after it is
// stamped with the clock and whether the page was visible: how the page learned (stream event or list read), the beep,
// each replies read with its start and duration, the render of the thread, and the page leaving or coming to the front.
// It is sent to the room as one `[replytime]` line when the thread has rendered after a read that started once the page
// knew, or after 30 s with no render. A send that fails waits for the next one.
(function () {
  "use strict";

  const PENDING = "atrium.replytime.pending";
  const GIVE_UP = 30000;
  const recs = new Map();
  const outs = new Map();
  let how = "poll";
  let baseline = false;

  const on = () => typeof flagOn === "function" && flagOn("replytime");
  const vis = () => (document.visibilityState === "visible" ? "v" : "h");
  const ms = s => { const n = Date.parse(s); return isNaN(n) ? 0 : n; };

  try {
    const m = /[?&]replytime=([01])(&|$)/.exec(location.search);
    if (m && typeof flagSet === "function") flagSet("replytime", m[1] === "1");
  } catch (e) {}

  function step(rec, name, extra) {
    rec.steps.push([Date.now(), name, vis(), extra == null ? "" : extra]);
  }

  function send(rec) {
    clearTimeout(rec.timer);
    recs.delete(rec.id);
    const body = { out: rec.out, out_ms: ms(rec.out), steps: rec.steps };
    let queue = [];
    try { queue = JSON.parse(localStorage.getItem(PENDING) || "[]"); } catch (e) {}
    queue.push({ id: rec.id, body });
    const rest = [];
    queue.reduce((p, q) => p.then(() => window.mNet.api("/v1/tasks/" + encodeURIComponent(q.id) + "/replytime", {
      method: "POST", body: JSON.stringify(q.body),
    }).catch(() => { rest.push(q); })), Promise.resolve()).then(() => {
      try { localStorage.setItem(PENDING, JSON.stringify(rest.slice(-20))); } catch (e) {}
    });
  }

  function open(id, out) {
    const old = recs.get(id);
    if (old) { step(old, "superseded"); send(old); }
    const rec = { id, out, steps: [], timer: 0 };
    rec.timer = setTimeout(() => { step(rec, "gave-up"); send(rec); }, GIVE_UP);
    recs.set(id, rec);
    step(rec, "learned", how);
  }

  function onCards() {
    if (!on() || !window.mNet.loaded()) return;
    window.mStore.cards().forEach(t => {
      const out = t.output_at || "";
      const prev = outs.get(t.id);
      outs.set(t.id, out);
      if (baseline && out && out !== prev) open(t.id, out);
    });
    baseline = true;
  }

  window.mTime = {
    src(h) { how = h; },
    beep(ids, kind, blocked) {
      if (!on()) return;
      ids.forEach(id => { const r = recs.get(id); if (r) step(r, "beep", kind + (blocked ? " silent" : "")); });
    },
    fetchStart(id, why) {
      const r = on() && recs.get(id);
      if (!r) return null;
      const t0 = Date.now();
      step(r, "fetch-start", why);
      return failed => {
        step(r, "fetch-end", (failed ? "failed " : "") + (Date.now() - t0) + "ms");
        r.read = failed ? r.read : t0;
      };
    },
    render(id, newest) {
      const r = on() && recs.get(id);
      if (!r) return;
      step(r, "render", "newest reply " + (newest || ""));
      if (r.read && r.read >= r.steps[0][0]) send(r);
    },
  };

  window.mStore.on("cards", onCards);
  window.mStore.on("live", () => { recs.forEach(r => step(r, "live", String(!!window.mNet.live()))); });
  document.addEventListener("visibilitychange", () => { recs.forEach(r => step(r, "visibility", document.visibilityState)); });
})();
