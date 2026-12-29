// Quick replies: the one-press answers a card or a growler offers, drawn the same on the board, the phone board and /m.
// A plain script with no dependencies.
const replies = (function () {
  "use strict";

  const FIXED = ["yes", "go ahead", "no", "stop"];
  const STOP = "stop";
  const NARROW = 28, WIDE = 60;
  const BLOCK = /\{choices\}([\s\S]*?)\{\/choices\}/;

  function split(text) {
    const s = String(text == null ? "" : text);
    const m = BLOCK.exec(s);
    if (!m) return { text: s, choices: [] };
    const choices = m[1].split("\n").map(l => l.trim()).filter(Boolean);
    return { text: (s.slice(0, m.index) + s.slice(m.index + m[0].length)).trim(), choices };
  }

  // The buttons for a card or a growler row, as the room read them: `replies` is the list to offer, and `fixed` shows
  // the fixed four. The renderer never chooses again. A row that carries neither but has an `ask` text gets that text's
  // own `{choices}` block, for a room that predates the fields.
  function of(card) {
    if (!card || (typeof flagOn === "function" && !flagOn("replies"))) return [];
    let list = Array.isArray(card.replies) ? card.replies.filter(r => typeof r === "string" && r.trim()) : [];
    if (!list.length && typeof card.ask === "string") list = split(card.ask).choices;
    if (list.length) return list.includes(STOP) ? list : list.concat(STOP);
    return card.fixed ? FIXED.slice() : [];
  }

  // An open question: the room said `fixed: false` and offered nothing, so the reply box is the answer. A card that
  // does not say is not one, or every ready card would raise the keyboard.
  function wantsBox(card) {
    return !!card && card.fixed === false && of(card).length === 0;
  }

  // The words that fit. Narrow: the first clause, then a word boundary and `...`. Wide: only the cut.
  function label(opt, narrow) {
    let s = String(opt).replace(/\s+/g, " ").trim();
    const max = narrow ? NARROW : WIDE;
    if (narrow) {
      let at = s.length;
      for (const sep of [",", ":", " - ", " so ", " to ", " because "]) {
        const i = s.indexOf(sep);
        if (i > 0 && i < at) at = i;
      }
      s = s.slice(0, at).trim();
    }
    if (s.length <= max) return s;
    const room = max - 3;
    let cut = s.lastIndexOf(" ", room);
    if (cut < Math.floor(room / 2)) cut = room;
    return s.slice(0, cut).replace(/[\s,;:.-]+$/, "") + "...";
  }

  function isNarrow() {
    try { return window.matchMedia("(max-width: 600px)").matches; } catch (e) { return false; }
  }

  // opts.narrow   cut labels for a phone. Defaults to the viewport.
  // opts.cls      more classes for the row, for the surface's own layout.
  // opts.disabled every button disabled, for a question already answered.
  // The full words are on `data-choice` and `title`. The caller listens, this binds nothing.
  function buttons(list, opts) {
    opts = opts || {};
    const narrow = opts.narrow == null ? isNarrow() : !!opts.narrow;
    const row = document.createElement("div");
    row.className = "rq-row" + (opts.cls ? " " + opts.cls : "");
    for (const o of list) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "rq-btn";
      b.dataset.choice = o;
      b.setAttribute("data-tip", o);
      b.textContent = label(o, narrow);
      if (opts.disabled) b.disabled = true;
      row.appendChild(b);
    }
    return row;
  }

  return { FIXED, split, of, wantsBox, label, buttons };
})();
// compose.js reads it off `window`, and a top level `const` is not a property of it.
window.replies = replies;
