// Small pure helpers for the phone page. Copied in, not shared, so the board can change without touching this page. `esc` is
// the one in js/util-core.js.
(function () {
  "use strict";

  // Milliseconds since something, as a short quiet age. Compound past a minute is noise on a phone.
  function ago(ms) {
    if (ms == null || isNaN(ms)) return "";
    const s = Math.max(0, Math.floor(ms / 1000));
    if (s < 45) return "now";
    const m = Math.floor(s / 60);
    if (m < 60) return Math.max(1, m) + "m";
    const h = Math.floor(m / 60);
    if (h < 24) return h + "h";
    return Math.floor(h / 24) + "d";
  }

  function ts(x) {
    if (!x) return 0;
    const n = Date.parse(x);
    return isNaN(n) ? 0 : n;
  }

  // The alias first, since that is what the operator calls a card, then the title it wears on the board.
  function cardName(t) {
    const title = String((t && (t.display_title || t.title)) || "untitled");
    const alias = String((t && t.alias) || "");
    return { alias, title, main: alias || title, sub: alias && alias !== title ? title : "" };
  }

  // The board's names for the stored statuses (STATUS_LABEL in js/core.js).
  const STATUS = {
    "needs-input": "ready",
    "needs-permission": "needs permission",
    running: "running",
    done: "done",
    dead: "gone",
    paused: "paused",
    backlog: "offered",
  };
  function statusLabel(t) { return STATUS[t && t.status] || String((t && t.status) || ""); }

  // What the runner is doing right now, in words. Nothing when it is not doing anything worth saying.
  function activityText(t) {
    const a = t && t.activity;
    if (!t || t.status === "dead" || t.status === "done" || t.status === "paused") return "";
    if (runnerGone(t)) return "its runner is gone";
    if (t.status === "needs-permission") return "waiting on a permission";
    if (t.status === "needs-input") return "waiting for you";
    if (!a || !a.what) return t.status === "running" ? "working" : "";
    let w = a.what === "tool" ? (a.tool ? "running " + a.tool : "running a tool") : String(a.what);
    if (a.seconds > 5) {
      const m = Math.floor(a.seconds / 60);
      w += " for " + (m >= 1 ? m + "m" : Math.floor(a.seconds) + "s");
    }
    if (a.dialog) w = "a dialog is open on its screen";
    return w;
  }

  // When a telemetry figure was observed. `seconds` is an age stamped when the room last sent the card, so it stops
  // aging in the phone's store, and `since` is the absolute time the room received the figure.
  function observed(tel) {
    const s = ts(tel && tel.since);
    return s || 0;
  }

  // The newest 5h and weekly reading among these cards, by when each was observed. Readings of one reset window take the
  // highest percent, as a limit only climbs until its reset.
  function newestLimits(cards, now) {
    const best = {};
    for (const t of cards) {
      if (!t || !t.telemetry) continue;
      const at = observed(t.telemetry);
      for (const k of ["five_hour", "weekly"]) {
        const l = t.telemetry[k], reset = l ? ts(l.resets_at) : 0;
        if (!l || typeof l.pct !== "number" || (reset && reset < now)) continue;
        const b = best[k];
        // Inside one reset window a percent only climbs, so the highest is the true one: an idle card keeps an old
        // reading under a newer observed time. Across windows the newest observation wins.
        const same = b && Math.abs(reset - b.reset) < 60000;
        if (!b || (same ? l.pct > b.pct : at > b.at)) best[k] = { pct: Math.round(l.pct), reset, at };
      }
    }
    return best;
  }

  window.mUtil = { esc, ago, ts, cardName, statusLabel, activityText, observed, newestLimits };
})();
