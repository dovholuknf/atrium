// The open questions of a card, answered one by one, with one "Send answers" that posts every answered one as "Qn (label): answer" per line. card.js draws `html(t)` and calls `bind(host, repaint)`, which owns the clicks.
(function () {
  "use strict";

  const U = window.mUtil;
  const MD = window.mMd;
  const SHORT = 34;
  // A question that starts on an auxiliary verb and offers no "or" is a yes or no question.
  const YES_NO = /^(should|is|are|do|does|did|can|could|will|would|shall|may|has|have|was|were)\b(?!.*\bor\b)/i;
  const MIC = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3zM5 11a7 7 0 0 0 14 0M12 18v3" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>';

  const REC = /\s*\(recommended\)/i;
  const URL_RE = /https?:\/\/[^\s<>"'`]+/g;
  // "(a) one (b) two (c) three" in a question: one button each. Fewer than two is not a list.
  function options(q) {
    const re = /\(([a-z])\)\s*(.+?)(?=\s*\([a-z]\)|$)/gi, out = [];
    let m;
    while ((m = re.exec(String(q)))) out.push({ k: m[1].toLowerCase(), rec: REC.test(m[2]), v: m[2].replace(REC, "").replace(/[\s,;]+or[\s?.!]*$/i, "").replace(/[\s?.!]+$/, "") });
    return out.length > 1 ? out : [];
  }
  // The question as html, a URL a tappable span (a link inside a button does not take a tap), the rest as inline markdown.
  function qhtml(q) {
    const parts = [];
    let at = 0, m;
    URL_RE.lastIndex = 0;
    while ((m = URL_RE.exec(q))) {
      const tail = /[.,;:!?)]+$/.exec(m[0]), u = tail ? m[0].slice(0, -tail[0].length) : m[0], safe = MD.safeURL(u);
      parts.push(MD.inline(q.slice(at, m.index)));
      parts.push(safe ? '<span class="q-link" role="link" data-href="' + U.esc(safe) + '">' + U.esc(u) + "</span>" : U.esc(u));
      at = m.index + u.length;
      URL_RE.lastIndex = at;
    }
    parts.push(MD.inline(q.slice(at)));
    return parts.join("");
  }
  // A yes or no question ends on "?", lists no (a)/(b) options, does not open on a wh-word and has no "or" outside parentheses and backticks.
  function yesNo(q) {
    const t = String(q).trim();
    if (YES_NO.test(t)) return true;
    return /\?$/.test(t) && !/^(which|what|who|whom|whose|when|where|why|how)\b/i.test(t) && !options(t).length && !/\bor\b/i.test(t.replace(/`[^`]*`/g, "").replace(/\([^)]*\)/g, ""));
  }
  function short(a) {
    const l = String(a).split("\n")[0].trim();
    return l.length > SHORT ? l.slice(0, SHORT - 1) + "…" : l;
  }
  // A question in about eight words, the label an answer carries so it still says which question it answers after the
  // agent renumbers or asks again. The desktop's `qaShort` (js/peek-answers.js) is the same rule.
  function label(q) {
    return String(q).replace(/^[\s\W_]+/, "").split(/\s+/).slice(0, 8).join(" ").replace(/[\s?:.,;!]+$/, "");
  }
  function clock(iso) {
    const d = new Date(iso);
    return isNaN(d) ? "" : d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
  }
  // The questions of a set that hold an answer, in order.
  const filled = a => Object.keys(a).map(Number).sort((x, y) => x - y);
  // `Q2 (first eight words): answer` a line, `re 10:12 ` ahead of one from an earlier set. `old` is the earlier sets, oldest first.
  function message(answers, qs, old) {
    const line = (tag, set, a) => filled(a).map(i => tag + "Q" + (i + 1) + " (" + label(set[i] || "") + "): " + String(a[i]).replace(/\s+/g, " ").trim());
    const out = [];
    (old || []).forEach(g => out.push(...line("re " + (clock(g.at) || "earlier") + " ", g.qs, g.ans)));
    out.push(...line("", qs || [], answers));
    return out.join("\n");
  }
  // The next question after `from` with no answer, wrapping, or -1.
  function next(n, answers, from) {
    for (let k = 1; k < n; k++) {
      const i = (from + k) % n;
      if (answers[i] === undefined) return i;
    }
    return -1;
  }

  // One state per card. A new question set starts clean, and the set it replaces moves to `old` when it held an answer,
  // so a new set arriving mid-answer loses nothing. What was picked or typed goes only when it is sent or cleared by hand: a
  // turn with no questions leaves the state as it is, and a new set waits while an answer is being typed or sent.
  // `ans` is by question, `draft` is what the open question's box holds.
  const states = new Map();
  const typing = s => !s.sent && s.open >= 0 && !!s.draft.trim();
  function stateOf(id, qs, at) {
    const key = qs.join("\n");
    let s = states.get(id);
    if (s && (s.busy || typing(s) || !qs.length)) return s;
    if (!s || s.key !== key) {
      const old = s && !s.sent ? s.old.slice() : [];
      if (s && !s.sent && filled(s.ans).length) old.push({ at: s.at, qs: s.qs, ans: s.ans });
      s = { key, at: at || "", qs, old, ans: {}, open: -1, draft: "", seed: "", sent: false, busy: false, note: "" };
      states.set(id, s);
    }
    return s;
  }
  const count = s => filled(s.ans).length + s.old.reduce((n, g) => n + filled(g.ans).length, 0);
  // The answers with the open question's box put in. An emptied box takes its entry out.
  function folded(s) {
    const f = { ans: Object.assign({}, s.ans), old: s.old }, v = s.draft.trim();
    if (s.open >= 0) { if (v) f.ans[s.open] = v; else delete f.ans[s.open]; }
    return f;
  }
  const holds = s => !s.sent && (typing(s) || count(s) > 0);
  const live = t => (t.seen && t.seen.answered === false && t.seen.open_questions) || [];
  const stateFor = t => stateOf(t.id, live(t), t.seen && t.seen.questions_at);
  // Whether the card's own open questions are the ones on screen, not a set that waits behind a half typed answer.
  const shows = t => live(t).length > 0 && stateFor(t).key === live(t).join("\n");
  // The composer's Send takes the answers with it. `take` is what would go now, the open box's text included, or null when
  // it holds no answer or is already sending. `start` marks it sending, `end(note)` settles it:
  // no note is sent, a note is why it was not.
  let redraw = () => {};
  const changed = () => window.dispatchEvent(new CustomEvent("m-answers"));
  function take(id) {
    const t = window.mStore && window.mStore.card(id);
    if (!t) return null;
    const s = stateFor(t);
    if (s.sent || s.busy) return null;
    const f = folded(s);
    if (!count(f)) return null;
    return {
      text: message(f.ans, s.qs, s.old),
      start() { s.ans = f.ans; s.open = -1; s.draft = ""; s.busy = true; s.note = ""; redraw(); },
      end(note) { s.busy = false; if (note) s.note = note; else s.sent = true; redraw(); }
    };
  }
  // An earlier set, its answered questions only, each with a way to take its answer out.
  function oldHtml(g, gi) {
    return '<li class="q-old"><p class="q-oldh">Earlier questions' + (clock(g.at) ? ", " + U.esc(clock(g.at)) : "") + "</p><ol>" +
      filled(g.ans).map(i => '<li class="q-item done"><div class="q-head"><span class="q-n">' + (i + 1) + '</span><span class="q-main"><span class="q-text">' +
        qhtml(g.qs[i] || "") + '</span><span class="q-ans">' + U.esc(short(g.ans[i])) + '</span></span><button type="button" class="q-edit q-drop" data-g="' + gi + '" data-q="' + i + '">remove</button></div></li>').join("") + "</ol></li>";
  }

  function html(t) {
    const s = stateFor(t), qs = s.qs;
    if (s.sent || (!live(t).length && !holds(s))) return "";
    const n = count(s);
    return '<ol class="q-list">' + s.old.map(oldHtml).join("") + (s.old.length ? '<li class="q-oldh q-newh">New questions' + (clock(s.at) ? ", " + U.esc(clock(s.at)) : "") + "</li>" : "") + qs.map((x, i) => {
      const done = s.ans[i] !== undefined, open = s.open === i;
      return '<li class="q-item' + (done ? " done" : "") + (open ? " open" : "") + '" data-i="' + i + '">' +
        '<button type="button" class="q-head" aria-expanded="' + open + '"><span class="q-n">' + (i + 1) + '</span><span class="q-main"><span class="q-text">' + qhtml(x) + "</span>" +
        (done ? '<span class="q-ans">' + U.esc(short(s.ans[i])) + "</span>" : "") + "</span>" + (done && !open ? '<span class="q-edit">edit</span>' : "") + "</button>" +
        (open ? '<div class="q-form">' + (options(x).length ? '<div class="q-opts">' + options(x).map(o => '<button type="button" class="q-opt' + (o.rec ? " rec" : "") + (s.ans[i] === "(" + o.k + ") " + o.v ? " on" : "") + '" data-v="' + U.esc("(" + o.k + ") " + o.v) + '"><b>' + o.k + "</b><span>" + U.esc(o.v) + "</span>" + (o.rec ? "<i>recommended</i>" : "") + "</button>").join("") + "</div>" : yesNo(x) ? '<div class="q-chips"><button type="button" class="q-chip' + (REC.test(x) ? " rec" : "") + (s.ans[i] === "yes" ? " on" : "") + '" data-v="yes">Yes</button><button type="button" class="q-chip' + (s.ans[i] === "no" ? " on" : "") + '" data-v="no">No</button></div>' : "") +
          '<div class="q-row"><textarea class="q-box" rows="1" placeholder="Your answer" enterkeyhint="enter" autocapitalize="sentences" aria-label="answer to question ' + (i + 1) + '">' + U.esc(s.seed) + "</textarea>" +
          (window.atriumVoice && !document.body.classList.contains("chat-embed") ? '<button type="button" class="q-mic mc-mic" aria-label="hold to talk"><span class="mc-busy">transcribing</span><span class="mc-ic">' + MIC + "</span></button>" : "") + '<button type="button" class="q-done">Done</button></div></div>' : "") + "</li>";
    }).join("") + "</ol>" +
      '<button type="button" class="q-send" id="q-send"' + (n && !s.busy ? "" : " disabled") + ">" + (s.busy ? "Sending…" : "Send answers" + (n ? " (" + n + ")" : "")) + "</button>" +
      (s.note || n ? '<p class="quiet q-sendnote">' + U.esc(s.note || n + " answered. Only those are sent.") + "</p>" : "");
  }

  // The box is as tall as its text, from two lines up to half the screen, then it scrolls. The cap is set here too, not only in css, so a layout that reads the height late cannot leave it taller.
  function grow(t) { t.style.height = "auto"; t.style.height = Math.min(t.scrollHeight, Math.round(innerHeight * .5)) + "px"; }

  // Puts new markup in, and what is typed in the open question stays with its caret: the markup carries the text only as
  // of the last repaint.
  function draw(host, markup, id) {
    const at = () => { const li = host.querySelector(".q-item.open"); return li ? { i: li.dataset.i, box: li.querySelector(".q-box") } : null; };
    const was = at(), caret = was && was.box === document.activeElement && [was.box.selectionStart, was.box.selectionEnd];
    host.innerHTML = markup;
    const now = at(), s = states.get(id);
    if (!now || !s) return;
    now.box.value = s.draft; grow(now.box);
    if (caret && was.i === now.i) { now.box.focus({ preventScroll: true }); now.box.setSelectionRange(caret[0], caret[1]); }
  }

  // `cur()` is the open card, `repaint()` redraws the block.
  function bind(host, cur, paint) {
    const here = () => { const c = cur(); return c ? { c, s: stateFor(c) } : null; };
    // The box is drawn from `seed`, not `draft`, so a typed letter never changes the block's markup and a poll's repaint leaves the focused box alone.
    const repaint = () => { const h = here(); if (h) h.s.seed = h.s.draft; paint(); changed(); };
    redraw = repaint;
    const focusOpen = () => {
      const li = host.querySelector(".q-item.open");
      if (!li) return;
      const t = li.querySelector(".q-box");
      grow(t);
      t.focus({ preventScroll: true });
      t.setSelectionRange(t.value.length, t.value.length);
      // A question taller than most of the screen is not centred, which would cut its top and its Done: the row (box, mic, Done) is kept in view.
      setTimeout(() => (li.offsetHeight > innerHeight * .6 ? li.querySelector(".q-row") : li).scrollIntoView({ block: li.offsetHeight > innerHeight * .6 ? "nearest" : "center", behavior: "smooth" }), 60);
    };
    const open = (s, i) => { s.open = i; s.draft = s.ans[i] || ""; repaint(); focusOpen(); };
    // `go` moves on to the next unanswered one, otherwise the question just closes.
    const commit = (h, v, go) => {
      const { s } = h, i = s.open;
      s.draft = v;
      Object.assign(s, folded(s));
      s.draft = "";
      s.open = go ? next(s.qs.length, s.ans, i) : -1;
      repaint();
      if (s.open >= 0) focusOpen();
      else if (document.activeElement && host.contains(document.activeElement)) document.activeElement.blur();
    };
    async function send(h) {
      const { c } = h, q = take(c.id);
      if (!q) return;
      q.start();
      const r = window.mCompose && window.mCompose.sendText ? await window.mCompose.sendText(c.id, q.text) : { ok: false, note: "not sent: the composer is not loaded" };
      q.end(r.ok ? "" : r.note || "not sent");
    }
    host.addEventListener("click", e => {
      const h = here(), li = e.target.closest && e.target.closest(".q-item");
      if (!h) return;
      if (e.target.closest("#q-send")) { send(h); return; }
      const drop = e.target.closest(".q-drop");
      if (drop) {
        const g = h.s.old[+drop.dataset.g];
        if (g && !h.s.busy) {
          delete g.ans[drop.dataset.q];
          h.s.old = h.s.old.filter(x => filled(x.ans).length);
          repaint();
        }
        return;
      }
      if (!li) return;
      const link = e.target.closest(".q-link");
      if (link) { window.open(link.dataset.href, "_blank", "noopener,noreferrer"); return; }
      if (li.closest(".q-old")) return;
      const i = +li.dataset.i, box = li.querySelector(".q-box");
      if (e.target.closest(".q-head")) {
        if (h.s.open === i) commit(h, box.value, false);
        else {
          Object.assign(h.s, folded(h.s));
          open(h.s, i);
        }
        return;
      }
      const chip = e.target.closest(".q-chip, .q-opt");
      if (chip) { commit(h, chip.dataset.v, true); return; }
      if (e.target.closest(".q-done")) { commit(h, box.value, true); return; }
    });
    // The mic is the composer's own recorder (hold to talk, the boop, transcribed on the hub), wired to each button as it is drawn.
    const wireMics = () => host.querySelectorAll(".q-mic:not([data-wired])").forEach(mic => {
      if (!window.mCompose || !window.mCompose.wireMic) return;
      mic.dataset.wired = "1";
      window.mCompose.wireMic(mic, {
        id: cur() ? cur().id : "", live: () => mic.isConnected,
        say: (kind, text) => { const h = here(); if (h && kind === "refused") { h.s.note = text; paint(); } },
        add: text => {
          const box = mic.closest(".q-item").querySelector(".q-box"), h = here();
          box.value += (box.value && !/\s$/.test(box.value) ? " " : "") + text;
          if (h) h.s.draft = box.value;
          changed();
          grow(box);
          box.focus({ preventScroll: true });
        }
      });
    });
    new MutationObserver(wireMics).observe(host, { childList: true, subtree: true });
    host.addEventListener("input", e => {
      if (!e.target.classList.contains("q-box")) return;
      const h = here();
      if (h) h.s.draft = e.target.value;
      changed();
      grow(e.target);
      // A long answer grows the box up to its cap and then scrolls inside it, and the row stays where Done can be reached.
      e.target.closest(".q-row").scrollIntoView({ block: "nearest" });
    });
    // Not while a word is being composed, where Enter commits the word, and not on a touch-only device, where Return is a newline.
    host.addEventListener("keydown", e => {
      if (!e.target.classList.contains("q-box") || e.key !== "Enter" || e.shiftKey || e.isComposing || e.keyCode === 229) return;
      if (!window.matchMedia("(any-pointer: fine)").matches) return;
      const h = here();
      if (!h) return;
      e.preventDefault();
      commit(h, h.s.draft, true);
    });
    // The buttons never take focus, so a tap on one neither opens nor closes the soft keyboard.
    host.addEventListener("pointerdown", e => { if (e.target.closest && e.target.closest(".q-mic, .q-chip, .q-opt, .q-done")) e.preventDefault(); });
  }

  window.mAnswers = { html, bind, yesNo, options, short, message, next, label, take, draw, shows, holding: () => Array.from(states.values()).some(holds) };
})();
