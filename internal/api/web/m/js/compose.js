// The phone page's composer: one real textarea for one card, mounted into #m-compose.
//
// A REAL TEXTAREA, so autocorrect, dictation, swipe typing, paste, tap-to-cursor and the magnifier are the
// phone's own. Nothing here rewrites what the person types while they type it.
//
// SEND is the button, and Enter too where there is a hardware keyboard: Enter sends and Shift+Enter is a newline.
// On a touch-only device Enter inserts a newline, because a phone keyboard has no shift to say "this one is a
// newline". The message goes through `POST /v1/tasks/{id}/message`, the same call the board's say box makes
// (the answer box in js/yourqueue.js), and the answer is reported as the daemon gave it:
//
//   terminal            typed into the session's terminal already. Says "sent".
//   queued              the typing gate was shut (someone typing at the desk, a dialog open, a turn the runner
//                       will not take input in, a turn in progress). Says when the agent reads it: at its next
//                       step, or when its turn ends (`when` is "done"). Never "sent".
//   queued-unconfirmed  queued, and nothing is known to be able to drain it. Queued, plus the daemon's warning.
//   parked, undeliverable
//                       nothing was queued. The text stays in the box and the reason is shown.
//
// LINE BREAKS. The daemon types a message as one bracketed paste followed by Enter when the runner's
// harness has `bracketed_paste` (`typeLabelledGuarded` in internal/daemon/messages.go). Without it a raw
// newline is an Enter and submits the message early. So for a runner that cannot take a paste, or one whose
// harness this page could not read, the composer JOINS the lines with a space and says so under the box while
// the person is typing. It does not refuse: a dictated paragraph with a stray break should still go.
//
// A DRAFT per card lives in localStorage and is cleared only by a send the daemon accepted. Every storage
// access is wrapped, because a private window throws.
//
// ATTACHED FILES (u-028). `attach(files)` uploads a batch in ONE request and shows one chip per file above the box: a
// thumbnail for an image (an object URL of the local File, revoked when the chip goes), a glyph and the name for
// anything else. The chip says "uploading" while the request is in flight and shows the reason when it fails. The
// compact bar puts the returned paths in its box at the caret, and the chip's X removes the exact span of text its path
// was inserted as, tracked through later edits. Everywhere else the path stays on the chip and is appended to the
// message when it is sent, so the box shows the thumbnail and no path, and the X only drops the chip. A paste that
// carries an image and no text goes through the same `attach`. Upload computes its own destination server side
// and takes no path, so nothing here can aim it anywhere.
//
// No timers that fetch. The only requests are the send, one read of `/v1/harnesses`, made the first time a
// card's capability is needed, and an upload when a file is attached.
(function () {
  "use strict";

  const DRAFT = "atrium.m.draft.";
  const MAX_LINES = 6;

  let cur = null; // the one mounted composer
  const harnesses = new Map(); // room name ("" for one room) to a Promise of { runner id: bracketed_paste }

  function guard(fn) { try { return fn(); } catch (e) { return null; } }
  function readDraft(id) { return guard(() => localStorage.getItem(DRAFT + id)) || ""; }
  function writeDraft(id, text) {
    guard(() => text ? localStorage.setItem(DRAFT + id, text) : localStorage.removeItem(DRAFT + id));
  }

  // Which runners take a bracketed paste, read once per room. On a hub with two rooms the plain list is the merged
  // one and a runner id alone names whichever room answered last, so the read goes to the card's own room. A failed
  // read answers an empty map, so every runner is treated as one that cannot, which is the safe reading. It is
  // retried on the next mount.
  function pasteMap(room) {
    room = room || "";
    if (!harnesses.has(room)) {
      const net = window.mNet;
      const read = net && net.api
        ? net.api("/v1/harnesses", room ? { headers: { "X-Atrium-Room": room } } : {})
        : fetch("/v1/harnesses").then(r => r.ok ? r.json() : Promise.reject(new Error(r.status)));
      harnesses.set(room, read
        .then(j => {
          const m = {};
          for (const h of (j && j.harnesses) || []) m[h.id] = !!h.bracketed_paste;
          return m;
        })
        .catch(() => { harnesses.delete(room); return {}; }));
    }
    return harnesses.get(room);
  }

  function cardOf(id) {
    return guard(() => window.mStore && window.mStore.card(id)) || null;
  }

  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }

  // The page follows the visual viewport. Where the layout viewport shrinks with the keyboard
  // (interactive-widget=resizes-content) the gap is zero and this does nothing. Where it does not (iOS), the
  // gap is what the keyboard covers, and the composer is lifted by it.
  function followKeyboard(root) {
    const vv = window.visualViewport;
    if (!vv) return () => {};
    let raf = 0;
    const apply = () => {
      raf = 0;
      const gap = Math.max(0, Math.round(window.innerHeight - vv.height - vv.offsetTop));
      root.style.setProperty("--mc-lift", gap + "px");
      root.classList.toggle("lifted", gap > 0);
    };
    const on = () => { if (!raf) raf = requestAnimationFrame(apply); };
    vv.addEventListener("resize", on);
    vv.addEventListener("scroll", on);
    apply();
    return () => {
      vv.removeEventListener("resize", on);
      vv.removeEventListener("scroll", on);
      if (raf) cancelAnimationFrame(raf);
    };
  }

  function grow(ta, maxLines) {
    // Measuring the box takes it to its natural height for a moment, which lets the thread above it grow and clamp its
    // scroll position. The thread's place is put back, so typing never moves it.
    const sc = document.getElementById("m-card-scroll"), top = sc ? sc.scrollTop : 0;
    try { growNow(ta, maxLines); } finally { if (sc && sc.scrollTop !== top) sc.scrollTop = top; }
  }
  function growNow(ta, maxLines) {
    ta.style.height = "auto";
    const cs = getComputedStyle(ta);
    const line = parseFloat(cs.lineHeight) || 22;
    const pad = parseFloat(cs.paddingTop) + parseFloat(cs.paddingBottom);
    const max = line * (maxLines || MAX_LINES) + pad;
    ta.style.height = Math.min(ta.scrollHeight, max) + "px";
    ta.style.overflowY = ta.scrollHeight > max ? "auto" : "hidden";
  }

  // What a daemon answer means, as { kind, text }. kind is sent, queued or refused.
  function outcome(res) {
    const d = res && res.delivered;
    const warn = res && res.warning ? " " + res.warning : "";
    if (d === "terminal") return { kind: "sent", text: "sent" };
    if (d === "parked" || d === "undeliverable") {
      return { kind: "refused", text: "not sent." + (warn || " The session cannot be reached.") };
    }
    // queued, queued-unconfirmed, or anything a newer daemon adds. Anything that is not a terminal write is
    // not "sent".
    const when = res && res.when === "done" ? "when its turn ends" : "at its next step";
    return { kind: "queued", text: "queued, the agent reads it " + when + "." + warn };
  }

  // HOLD TO TALK, shared by the composer and the phone's answer box. o is { id, say(kind, text), add(text), live() }.
  function wireMic(mic, o) {
    const v = window.atriumVoice;
    const cap = v.capturable();
    const why = cap ? "" : v.blocked();
    if (why) mic.dataset.st = "refused";
    mic.addEventListener("contextmenu", e => e.preventDefault());
    // An insecure page (http over ziti) has no microphone, so a tap opens the phone's own recorder, and the clip it
    // makes is transcribed like a held one.
    const rec = cap ? el("input") : null;
    if (rec) {
      mic.setAttribute("aria-label", "tap to record");
      rec.type = "file";
      rec.accept = "audio/*";
      rec.setAttribute("capture", "");
      rec.hidden = true;
      mic.after(rec);
      mic.addEventListener("click", () => { if (!mic.dataset.st) rec.click(); });
      rec.addEventListener("change", async () => {
        const f = rec.files && rec.files[0];
        rec.value = "";
        if (!f) return;
        mic.dataset.st = "transcribing";
        o.say("", "");
        try {
          const text = await v.fromFile(o.id, f);
          if (!o.live()) return;
          if (!text) { o.say("", ""); return; }
          o.add(text);
        } catch (err) {
          if (o.live()) o.say("refused", "dictation: " + err.message);
        } finally {
          if (mic.dataset.st === "transcribing") mic.dataset.st = "";
        }
      });
    }
    mic.addEventListener("pointerdown", e => {
      e.preventDefault();
      if (cap) return;
      if (why) { o.say("refused", why); return; }
      if (mic.dataset.st) return;
      mic.setPointerCapture(e.pointerId);
      // A phone takes about two seconds to open the mic, so "listening" waits for the recorder, and comes with the boop.
      mic.dataset.st = "starting";
      v.start().then(() => {
        if (mic.dataset.st !== "starting" || !v.active()) return;
        mic.dataset.st = "listening";
        o.say("busy", "listening, release to " + "add it" + ", slide off to cancel");
      }, err => { if (mic.dataset.st === "starting") { mic.dataset.st = ""; o.say("refused", err.message); } });
    });
    const drop = () => {
      if (mic.dataset.st !== "listening" && mic.dataset.st !== "starting") return;
      mic.dataset.st = ""; v.cancel(); o.say("", "");
    };
    mic.addEventListener("pointercancel", drop);
    mic.addEventListener("pointermove", e => {
      if (mic.dataset.st !== "listening") return;
      const r = mic.getBoundingClientRect();
      if (Math.hypot(e.clientX - (r.left + r.width / 2), e.clientY - (r.top + r.height / 2)) > 90) drop();
    });
    mic.addEventListener("pointerup", async () => {
      if (mic.dataset.st === "starting") { drop(); return; }
      if (mic.dataset.st !== "listening") return;
      mic.dataset.st = "transcribing";
      o.say("", "");
      try {
        const text = await v.stop(o.id);
        if (!o.live()) return;
        if (!text) { o.say("hint", "hold the mic while you speak, then let go"); return; }
        o.add(text);
      } catch (err) {
        if (o.live()) o.say("refused", "dictation: " + err.message);
      } finally {
        if (mic.dataset.st === "transcribing") mic.dataset.st = why ? "refused" : "";
      }
    });
  }

  // HOST AGNOSTIC. The composer does not know where its text goes, the host says.
  //
  //   opts.send(text)   how the text leaves, returning (or resolving to) { kind, text } as `outcome` does, or
  //                     throwing. Default: POST /v1/tasks/{id}/message, the /m page's way. The board's phone
  //                     terminal passes a function that writes into the attached terminal (js/tcompose.js).
  //   opts.canPaste()   whether the runner takes a bracketed paste. Default: read the harness list.
  //   opts.maxLines     where the box stops growing and scrolls. Default 6.
  //   opts.compact      a one line bar for a host with little room (the board's terminal).
  //   opts.follow       lift over the keyboard by the visual viewport. Default true. The board's phone layout
  //                     is already sized to the visual viewport, so it passes false.
  //   opts.noteMs       clear the note after this long, so it does not hold height. Default: kept.
  //   opts.upload(files) how a batch goes up, resolving to { paths: [...] } in file order. Default: POST
  //                     /v1/tasks/{id}/files as multipart. The board passes its own `api` call.
  //   opts.canUpload()  whether files may be attached at all (a guest link has no file endpoint). Default true.
  //
  // A SEND NEVER HAPPENS DURING AN IME COMPOSITION. Android keyboards compose a swiped word in the box and
  // fire compositionstart, update and end, then input. Send is the button, so what has to hold is that the
  // tap commits the word first (a blur ends the composition and the box holds the final text) and only then
  // reads the box. See `commitComposition`.
  function mount(host, cardId, opts) {
    unmount();
    opts = opts || {};
    const maxLines = opts.maxLines || MAX_LINES;
    const offs = [];
    const root = el("div", "mc" + (opts.compact ? " compact" : ""));
    root.dataset.card = cardId;

    const note = el("div", "mc-note");
    note.setAttribute("role", "status");
    note.setAttribute("aria-live", "polite");

    const files = el("div", "mc-files");
    files.setAttribute("role", "group");
    files.setAttribute("aria-label", "attached files");

    const row = el("div", "mc-row");
    const ta = el("textarea", "mc-box");
    ta.rows = 1;
    ta.placeholder = "Message this session";
    ta.setAttribute("aria-label", "message to this session");
    ta.setAttribute("enterkeyhint", "enter");
    ta.setAttribute("autocapitalize", "sentences");
    ta.setAttribute("autocomplete", "off");
    ta.setAttribute("spellcheck", "true");
    const send = el("button", "mc-send");
    send.type = "button";
    send.disabled = true;
    send.setAttribute("aria-label", "send");
    // An arrow, drawn, so there is no font dependence.
    send.innerHTML = '<svg viewBox="0 0 24 24" width="22" height="22" aria-hidden="true">' +
      '<path d="M12 19V5M6 11l6-6 6 6" fill="none" stroke="currentColor" stroke-width="2.4" ' +
      'stroke-linecap="round" stroke-linejoin="round"/></svg>';
    // The file picker, on the phone page only. The terminal's compact bar takes pastes and drops. It takes images too,
    // and a phone offers its camera from the same picker, so there is no camera button of its own.
    if (!opts.compact && !(opts.canUpload && !opts.canUpload())) {
      const pick = (label, svg, accept) => {
        const input = el("input", "mc-input");
        input.type = "file";
        input.hidden = true;
        input.accept = accept;
        input.multiple = true;
        const btn = el("button", "mc-attach mc-pick");
        btn.type = "button";
        btn.setAttribute("aria-label", label);
        btn.innerHTML = svg;
        btn.addEventListener("pointerdown", e => e.preventDefault());
        btn.addEventListener("click", () => input.click());
        input.addEventListener("change", () => { const got = Array.from(input.files || []); input.value = ""; if (got.length) attach(got); });
        return [btn, input];
      };
      const ico = d => '<svg viewBox="0 0 24 24" width="22" height="22" aria-hidden="true"><path d="' + d + '" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>';
      const file = pick("attach a file or image", ico("M21 12.5l-8.5 8.5a5.5 5.5 0 0 1-8-8L13 4.5a3.7 3.7 0 0 1 5.2 5.2l-8.6 8.6a1.8 1.8 0 0 1-2.6-2.6l8-8"),
        "image/*,application/pdf,text/*,.md,.json,.csv,.log");
      row.append(file[0], file[1]);
      row.classList.add("with-attach");
    }
    const mic = window.atriumVoice && !document.body.classList.contains("chat-embed") && !(opts.compact && !document.body.classList.contains("term-phone")) ? el("button", "mc-mic") : null;
    if (mic) {
      mic.type = "button";
      mic.setAttribute("aria-label", "hold to talk");
      mic.innerHTML = '<span class="mc-busy">transcribing</span><span class="mc-ic">' +
        '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3zM5 11a7 7 0 0 0 14 0M12 18v3" ' +
        'fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg></span>';
      row.append(ta, mic, send);
    } else row.append(ta, send);
    // Quick replies, one row above the box, drawn by js/replies.js from what the card says. Nothing is drawn for a card
    // that offers none, and an open question (no buttons) puts the caret in the box.
    const quick = el("div", "mc-quick-host");
    root.append(quick, files, note, row);
    host.replaceChildren(root);

    const state = {
      quick, el: root, host, id: cardId, offs, sending: 0, pasteOK: null, ta, refresh: () => refresh(),
      atts: [], uploading: 0, last: "", opts, files, cmts: [], hide: !opts.compact
    };
    cur = state;
    state.say = (kind, text) => say(kind, text);

    const timed = () => {
      const t = window.atriumVoice.timing(), s = x => ((x || 0) / 1000).toFixed(1) + "s";
      return t ? " (convert " + s(t.convert) + ", trip " + s(t.trip) + ", whisper " + s(t.whisper) + ", " + t.kb + " KB)" : "";
    };
    const say = (kind, text) => {
      note.dataset.kind = kind || "";
      note.textContent = text || "";
      note.classList.toggle("on", !!text);
      clearTimeout(state.noteTimer);
      if (text && opts.noteMs && kind !== "hint" && kind !== "busy") {
        state.noteTimer = setTimeout(() => say("", ""), opts.noteMs);
      }
    };
    const refresh = () => {
      // Not while a file is still going up: the message would leave without its path.
      // The terminal's bar waits for its files. The phone page lets the message go and waits for them itself.
      send.disabled = opts.compact ? !ta.value.trim() || state.uploading > 0 : !ta.value.trim() && !state.atts.some(a => a.status === "up" || (state.hide && a.status === "ok")) && !state.cmts.length;
      writeDraft(cardId, ta.value);
      grow(ta, maxLines);
    };
    const hint = () => {
      if (state.sending) return;
      // Said while typing, before it is a surprise.
      if (/\n/.test(ta.value.trim()) && state.pasteOK === false) {
        say("hint", "This runner takes one line, so your line breaks are joined with spaces.");
      } else if (note.dataset.kind === "hint") {
        say("", "");
      }
    };

    // The runner's paste capability, for the line-break note and for the send.
    const capabilityRead = async () => {
      if (opts.canPaste) { state.pasteOK = !!opts.canPaste(); return state.pasteOK; }
      const card = cardOf(cardId);
      const net = window.mNet;
      const room = card && net ? net.roomOf(card.id) || card.room || "" : "";
      const map = await pasteMap(room);
      state.pasteOK = !!(card && map[card.runner]);
      return state.pasteOK;
    };
    // A send never waits on the runner list for more than a moment: a read that has not answered is read as "cannot".
    const capability = () => Promise.race([capabilityRead(), new Promise(r => setTimeout(() => r(false), 2000))]);
    capability().then(hint);

    ta.addEventListener("input", () => { follow(state, ta.value); refresh(); hint(); });
    // Enter sends and Shift+Enter is a newline, the chat convention. Not while a word is being composed, where Enter
    // commits the word, and not on a device whose only pointer is a finger, whose keyboard cannot say Shift.
    const hardKeys = () => { try { return window.matchMedia("(any-pointer: fine)").matches; } catch (err) { return false; } };
    ta.addEventListener("keydown", e => {
      if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.keyCode === 229 || state.composing) return;
      if (!hardKeys()) return;
      e.preventDefault();
      submit();
    });
    ta.addEventListener("paste", e => {
      if (opts.canUpload && !opts.canUpload()) return;
      const dt = e.clipboardData;
      if (!dt) return;
      const got = [];
      for (const item of dt.items || []) {
        if (item.kind !== "file") continue;
        const f = item.getAsFile();
        if (f) got.push(f);
      }
      if (!got.length) for (const f of dt.files || []) got.push(f);
      // A clipboard that also carries text is a text paste: a page's copied image comes with its markup, and
      // the person meant the words.
      if (!got.length || dt.getData("text/plain")) return;
      e.preventDefault();
      attach(got);
    });
    files.addEventListener("click", e => {
      const x = e.target.closest(".mc-fx");
      if (!x) return;
      const a = state.atts.find(t => t.el === x.parentNode);
      if (a) removeAtt(state, a);
    });
    ta.addEventListener("compositionstart", () => { state.composing = true; });
    ta.addEventListener("compositionend", () => { state.composing = false; });
    // Keeps the caret and the keyboard: the button never takes focus, so a tap on it neither opens nor closes
    // the soft keyboard.
    send.addEventListener("pointerdown", e => e.preventDefault());
    send.addEventListener("click", () => {
      commitComposition();
      submit();
    });
    // HOLD TO TALK. Release appends the words and a newline to the box, and only send sends. Sliding off cancels.
    if (mic) wireMic(mic, { id: cardId, say, live: () => cur === state, add: text => {
      const pre = ta.value && !/\s$/.test(ta.value) ? "\n" : "";
      ta.value += pre + text + "\n";
      refresh();
      hint();
      say("sent", "added, read it and press send" + timed());
    } });
    // A tap while a word is still being composed ends the composition, so the box holds the final text.
    function commitComposition() {
      if (!state.composing && !ta.matches(":focus")) return;
      if (state.composing) {
        const v = ta.value, at = ta.selectionEnd;
        ta.blur();
        ta.focus({ preventScroll: true });
        if (ta.value !== v) ta.value = v;
        try { ta.setSelectionRange(at, at); } catch (err) {}
        state.composing = false;
      }
    }

    // A SEND FREES THE BOX AT ONCE. The text leaves the box, the draft and the chips as soon as it is sent, the box
    // takes the next message while this one is in flight, and the answer only decides what the note says. A send
    // that fails puts its text back in front of whatever has been typed since. `m-send` tells card.js, which
    // draws the message in the thread as pending and then as delivered, queued or not sent.
    let sendSeq = 0;
    const tell = (name, detail) => { try { window.dispatchEvent(new CustomEvent(name, { detail })); } catch (e) {} };
    async function submit() {
      let text = ta.value.trim();
      // Files still going up leave with the message: it waits for them, with its pending row, and the box is free.
      const held = state.atts.filter(a => a.status === "up");
      // Review comments (the file viewer's tapped lines) are chips that go in this one message, each as a header, the quoted
      // diff line and then what was typed.
      const cm = state.cmts.slice();
      const all = state.atts.slice();
      if (!text && !held.length && !cm.length && !(state.hide && all.some(a => a.status === "ok"))) return;
      const key = cardId + ":" + (++sendSeq);
      const typed = text;
      state.cmts = [];
      cm.forEach(c => c.el.remove());
      state.files.classList.toggle("on", state.atts.length > 0);
      held.forEach(a => { a.held = true; });
      // The settled chips leave with the message and come back with its text if it fails.
      const settled = state.atts.filter(a => a.status !== "up");
      ta.value = "";
      state.last = "";
      writeDraft(cardId, "");
      settled.forEach(a => dropAtt(state, a, true));
      state.sending++;
      root.classList.add("sending");
      say("busy", held.length ? "sending when the upload finishes" : "sending");
      refresh();
      ta.focus({ preventScroll: true });
      const names = (state.hide ? all.filter(a => a.status !== "err") : held).map(a => a.name).join(" ");
      tell("m-send", { id: cardId, key, text: typed || (cm.length ? cm.length + " review comment" + (cm.length > 1 ? "s" : "") : names), state: "pending" });
      let ok = false, why = "";
      const tSend = performance.now(), marks = [];
      const mark = n => marks.push(n + " " + Math.round(performance.now() - tSend));
      try {
        if (held.length || (state.hide && all.length)) {
          await Promise.all(held.map(a => a.batch));
          // A file whose chip was taken off while it went up is not part of the message.
          const bad = held.filter(a => a.status !== "ok" && a.status !== "gone");
          if (bad.length) { why = bad.map(a => a.name + " did not upload: " + (a.err || "failed")).join("; "); throw new Error(why); }
          const add = (state.hide ? all : held).filter(a => a.status === "ok").map(a => a.path).filter(pth => typed.indexOf(pth) < 0);
          text = (typed + " " + add.join(" ")).trim();
        }
        if (cm.length) text = quoteAll(cm) + (text ? "\n" + text : "");
        // An unknown capability is read as "cannot", so a send never guesses a paste into a runner that
        // submits on a raw newline.
        mark("uploaded");
        const paste = state.pasteOK == null ? await capability() : state.pasteOK;
        mark("capability");
        const joined = !paste && /\n/.test(text);
        if (joined) text = text.split(/\s*\n\s*/).filter(Boolean).join(" ");
        let o;
        if (opts.send) {
          o = await opts.send(text);
        } else {
          const r = await fetch("/v1/tasks/" + encodeURIComponent(cardId) + "/message", {
            method: "POST", headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ text, when: "immediate" })
          });
          let body = null, raw = "";
          try { raw = await r.text(); body = JSON.parse(raw); } catch (e) {}
          if (!r.ok) throw new Error((body && body.error) || raw.trim() || r.statusText || "failed");
          o = outcome(body);
        }
        mark("sent");
        if (!o || !o.kind) o = { kind: "sent", text: "sent" };
        ok = o.kind !== "refused";
        say(o.kind, o.text + (ok && joined ? " (line breaks joined)" : ""));
        if (ok) tell("m-sent", { id: cardId, text, kind: o.kind });
        tell("m-send", { id: cardId, key, text, state: ok ? o.kind : "failed" });
      } catch (e) {
        mark("failed");
        say("refused", "not sent: " + (e && e.message ? e.message : e));
        tell("m-send", { id: cardId, key, text: typed || held.map(a => a.name).join(" "), state: "failed" });
      } finally {
        console.info("[atrium send] " + cardId + " " + Math.round(performance.now() - tSend) + "ms: " + marks.join(", "));
        // The comments are not lost with a message that did not go: their chips come back.
        if (!ok) cm.slice().reverse().forEach(c => { state.cmts.unshift(c); state.files.insertBefore(c.el, state.files.firstChild); });
        state.files.classList.toggle("on", state.atts.length > 0 || state.cmts.length > 0);
        state.sending--;
        if (!state.sending) root.classList.remove("sending");
        held.forEach(a => { a.held = false; });
        if (ok) {
          held.forEach(a => dropAtt(state, a));
          settled.forEach(revoke);
        } else {
          // Back in the box, ahead of anything typed since, with the chips and the paths of the files that went up.
          ta.value = typed + (ta.value ? "\n" + ta.value : "");
          state.last = ta.value;
          for (const a of settled.slice().reverse()) {
            state.atts.push(a);
            state.files.insertBefore(a.el, state.files.firstChild);
            if (state.hide) continue;
            const at = a.path ? ta.value.indexOf(a.path) : -1;
            a.broken = at < 0;
            if (at >= 0) { a.start = at; a.end = at + a.path.length; }
          }
          state.files.classList.toggle("on", state.atts.length > 0);
          const landed = held.filter(a => a.status === "ok" && state.atts.includes(a));
          if (landed.length) landAtts(state, landed);
        }
        refresh();
      }
    }

    // A press sends the option's full words as one message and leaves the draft where it was. The box is loaned the
    // words for the length of the synchronous start of `submit`, which takes them and empties the box.
    quick.addEventListener("click", e => {
      const b = e.target.closest("[data-choice]");
      if (!b || b.disabled || !state.el.isConnected) return;
      const draft = ta.value;
      ta.value = b.dataset.choice;
      submit();
      ta.value = draft;
      state.last = draft;
      writeDraft(cardId, draft);
      refresh();
    });
    quick.addEventListener("pointerdown", e => e.preventDefault());
    const cardNow = () => (opts.card ? guard(opts.card) : cardOf(cardId));
    let shown = "", focused = false;
    const drawQuick = () => {
      const c = cardNow();
      const list = window.replies ? window.replies.of(c) : [];
      const key = list.join("\n");
      if (key !== shown) {
        shown = key;
        quick.replaceChildren(...(list.length ? [window.replies.buttons(list, { narrow: true, cls: "mc-quick" })] : []));
      }
      // An open question has no buttons, so the box takes the focus, once: the only answer is words.
      if (!focused && c && c.status === "needs-input" && window.replies && window.replies.wantsBox(c) && !opts.compact) {
        focused = true;
        ta.focus({ preventScroll: true });
      }
    };
    drawQuick();
    if (window.mStore && window.mStore.on && !opts.card) offs.push(window.mStore.on("cards", drawQuick));
    state.drawQuick = drawQuick;

    if (opts.follow !== false) offs.push(followKeyboard(root));

    ta.value = readDraft(cardId);
    state.last = ta.value;
    refresh();
    if (ta.value && !opts.compact) say("hint", "Draft kept.");
  }

  // ---- attached files

  // Where one edit landed, as the old range [p, oldEnd) replaced by new text ending at newEnd: the common prefix
  // and suffix of the two strings, which is exact for a single edit.
  function editOf(a, b) {
    let p = 0;
    const max = Math.min(a.length, b.length);
    while (p < max && a.charCodeAt(p) === b.charCodeAt(p)) p++;
    let ea = a.length, eb = b.length;
    while (ea > p && eb > p && a.charCodeAt(ea - 1) === b.charCodeAt(eb - 1)) { ea--; eb--; }
    return { p, oldEnd: ea, newEnd: eb };
  }

  // The box changed from state.last to `now`: move every tracked span with it. A span the edit reached into is
  // no longer known by position and is found by its text when it is removed.
  function follow(state, now) {
    const old = state.last;
    state.last = now;
    if (old === now) return;
    const ed = editOf(old, now);
    const delta = ed.newEnd - ed.oldEnd;
    for (const a of state.atts) {
      if (a.start == null || a.broken) continue;
      if (a.end <= ed.p) continue;
      if (a.start >= ed.oldEnd) { a.start += delta; a.end += delta; continue; }
      a.broken = true;
    }
  }

  function revoke(a) {
    if (!a.url) return;
    try { URL.revokeObjectURL(a.url); } catch (e) {}
    a.url = "";
  }

  function clearAtts(state) {
    for (const a of state.atts) revoke(a);
    state.atts = [];
    state.files.replaceChildren();
    state.files.classList.remove("on");
  }

  // What a send takes with it: every settled chip goes, and a chip still going up stays to show its progress until its
  // message has left. A thumbnail kept for a chip that may come back is revoked once the message is out.
  function dropAtt(state, a, keepThumb) {
    const i = state.atts.indexOf(a);
    if (i >= 0) state.atts.splice(i, 1);
    if (!keepThumb) revoke(a);
    if (a.el) a.el.remove();
    state.files.classList.toggle("on", state.atts.length > 0);
  }

  // Paths put in the box, each remembered by position so its chip's X can take it out again.
  function landAtts(state, landed) {
    if (state.hide) return;
    let at = place(state, landed.map(a => a.path).join(" "));
    for (const a of landed) { a.start = at; a.end = at + a.path.length; at = a.end + 1; }
  }

  // ── review comments ──────────────────────────────────────────────────────
  // One comment is a line of a diff: { path, line, kind: "+" | "-" | " ", text, where, head }. `where` says which view it
  // was read in ("turn 21:14", "uncommitted", "since base") and `head` is the short sha the diff was against. The message
  // always names the repo-relative path, never the basename, so it can be acted on without knowing which card.
  const baseOf = p => String(p).split("/").pop();

  // The quote goes into the agent's terminal, and a file's name or a line of it can carry bytes that act there: an ESC that ends
  // the paste early (ESC [ 2 0 1 ~), a ^C, a newline that starts another message. So every C0 and C1 control but tab, and the
  // Unicode line separators, are put in as a visible form that shows what is in the file without doing it.
  function visible(s) {
    return String(s).replace(/[\u0000-\u0008\u000a-\u001f\u007f-\u009f\u2028\u2029]/g, ch => {
      const n = ch.charCodeAt(0);
      if (n < 0x20) return String.fromCharCode(0x2400 + n);
      if (n === 0x7f) return "\u2421";
      if (n === 0x2028 || n === 0x2029) return "\u23ce";
      return "\\x" + n.toString(16);
    });
  }
  const cmtKey = c => c.path + "\u0000" + c.kind + "\u0000" + c.line;

  function quoteOne(c) {
    const at = "line " + c.line + (c.kind === "-" ? ", removed" : "");
    const head = "review comment on " + visible(c.path) + " " + at + " (" + visible(c.where) + ", head " + visible(c.head) + "):";
    // Indented, with its +/-, so it reads as a quotation and not as the instruction. A context line has a space there.
    return head + "\n    " + (c.kind === "-" || c.kind === "+" ? c.kind : " ") + visible(c.text);
  }

  function quoteAll(list) { return list.map(quoteOne).join("\n"); }

  // Adds a chip for a tapped line. Tapping the same line again takes it off. False when no composer is mounted.
  function addComment(c) {
    const state = cur;
    if (!state) return false;
    const i = state.cmts.findIndex(x => cmtKey(x) === cmtKey(c));
    if (i >= 0) { removeComment(state, state.cmts[i]); return true; }
    const chip = el("div", "mc-file mc-cmt");
    const name = el("span", "mc-fname", visible(baseOf(c.path)) + ":" + c.line + (c.kind === "-" ? " removed" : ""));
    const x = el("button", "mc-fx", "✕");
    x.type = "button";
    x.setAttribute("aria-label", "remove the comment on " + baseOf(c.path) + " line " + c.line);
    x.addEventListener("pointerdown", e => e.preventDefault());
    x.addEventListener("click", () => removeComment(state, c));
    chip.append(name, x);
    c.el = chip;
    state.cmts.push(c);
    state.files.appendChild(chip);
    state.files.classList.add("on");
    state.files.scrollLeft = state.files.scrollWidth;
    state.refresh();
    return true;
  }

  function removeComment(state, c) {
    const i = state.cmts.indexOf(c);
    if (i < 0) return;
    state.cmts.splice(i, 1);
    c.el.remove();
    state.files.classList.toggle("on", state.atts.length > 0 || state.cmts.length > 0);
    state.refresh();
    try { window.dispatchEvent(new CustomEvent("m-comment-removed", { detail: { key: cmtKey(c) } })); } catch (e) {}
  }

  function chipOf(a) {
    const c = el("div", "mc-file");
    let mark;
    if (a.url) {
      mark = el("img", "mc-thumb");
      mark.src = a.url;
      mark.alt = "";
    } else {
      mark = el("span", "mc-glyph", "📄");
      mark.setAttribute("aria-hidden", "true");
    }
    const name = el("span", "mc-fname", a.name);
    const st = el("span", "mc-fstate");
    const x = el("button", "mc-fx", "✕");
    x.type = "button";
    x.setAttribute("aria-label", "remove " + a.name);
    // Takes no focus, so the keyboard and the caret stay where they are.
    x.addEventListener("pointerdown", e => e.preventDefault());
    c.append(mark, name, st, x);
    a.el = c;
    a.stEl = st;
    paintChip(a);
    return c;
  }

  function paintChip(a) {
    const word = a.status === "up" ? "uploading" + (a.pct != null ? " " + a.pct + "%" : "") : a.status === "err" ? a.err : "";
    a.el.dataset.state = a.status;
    a.stEl.textContent = word;
    a.el.setAttribute("aria-label", a.name + (word ? ": " + word : ""));
  }

  // Puts `text` at the caret as `insert` does and returns where it landed, so a caller can name spans in it.
  function place(state, text) {
    const ta = state.ta;
    const v = ta.value;
    let a = ta.selectionStart, b = ta.selectionEnd;
    if (typeof a !== "number") { a = b = v.length; }
    const before = v.slice(0, a), after = v.slice(b);
    const lead = before && !/\s$/.test(before) ? " " : "";
    const tail = /^\s/.test(after) ? "" : " ";
    const put = lead + text.trim() + tail;
    ta.value = before + put + after;
    follow(state, ta.value);
    const at = before.length + put.length;
    state.refresh();
    ta.focus();
    try { ta.setSelectionRange(at, at); } catch (e) {}
    return before.length + lead.length;
  }

  // The chip goes and so does its path, and nothing else in the text.
  function removeAtt(state, a) {
    const i = state.atts.indexOf(a);
    if (i < 0) return;
    state.atts.splice(i, 1);
    revoke(a);
    a.el.remove();
    state.files.classList.toggle("on", state.atts.length > 0);
    if (state.hide) { state.refresh(); return; }
    if (!a.path) return;
    const ta = state.ta;
    const v = ta.value;
    let s = a.broken ? -1 : a.start;
    if (s < 0 || v.slice(s, s + a.path.length) !== a.path) s = v.indexOf(a.path);
    if (s < 0) return;
    const caret = ta.selectionStart;
    ta.value = v.slice(0, s) + v.slice(s + a.path.length);
    follow(state, ta.value);
    try {
      const c = caret > s ? Math.max(s, caret - a.path.length) : caret;
      ta.setSelectionRange(c, c);
    } catch (e) {}
    state.refresh();
  }

  // One console line per upload, always on: the browser's wait for a connection, the bytes and the reply, with the hub's
  // and the room's steps from Server-Timing. The same id is in the hub's and the room's log lines.
  function uploadLine(id, upId, list, bytes, t0) {
    const path = "/v1/tasks/" + encodeURIComponent(id) + "/files";
    const ent = guard(() => performance.getEntriesByType("resource").filter(e => e.name.endsWith(path)).pop());
    const steps = [];
    if (ent) {
      steps.push("queue " + Math.round(ent.requestStart - ent.startTime), "upload+room " + Math.round(ent.responseStart - ent.requestStart),
        "reply " + Math.round(ent.responseEnd - ent.responseStart));
      for (const s of ent.serverTiming || []) steps.push(s.name + " " + Math.round(s.duration));
    }
    console.info("[atrium upload] " + upId + " " + (list.length === 1 ? list[0].name : list.length + " files") + " " + bytes + "B " +
      Math.round(performance.now() - t0) + "ms: " + steps.join(", "));
  }

  // One request for the batch. XHR rather than fetch, because only it reports how much has gone up.
  function defaultUpload(id, list, progress) {
    const form = new FormData();
    for (const f of list) form.append("file", f, f.name);
    const room = guard(() => localStorage.getItem("atrium.room"));
    return new Promise((resolve, reject) => {
      const x = new XMLHttpRequest();
      const upId = Date.now().toString(36) + Math.random().toString(36).slice(2, 6), t0 = performance.now();
      let bytes = 0;
      for (const f of list) bytes += f.size;
      x.open("POST", "/v1/tasks/" + encodeURIComponent(id) + "/files");
      x.setRequestHeader("X-Atrium-Upload", upId);
      if (room) x.setRequestHeader("X-Atrium-Room", room);
      if (progress && x.upload) x.upload.onprogress = e => { if (e.lengthComputable && e.total) progress(Math.min(100, Math.round(e.loaded * 100 / e.total))); };
      x.onerror = () => reject(new Error("the upload could not reach the room"));
      x.onload = () => {
        uploadLine(id, upId, list, bytes, t0);
        let body = null;
        try { body = JSON.parse(x.responseText); } catch (e) {}
        if (x.status < 200 || x.status >= 300) return reject(new Error((body && body.error) || String(x.responseText || "").trim() || x.statusText || "failed"));
        resolve(body || {});
      };
      x.send(form);
    });
  }

  // Uploads a batch as one request and returns once every chip has settled, with the paths that went in.
  async function attach(list) {
    const state = cur;
    list = Array.from(list || []);
    if (!state || !list.length) return [];
    if (state.opts.canUpload && !state.opts.canUpload()) return [];
    const mine = list.map(f => ({
      file: f, name: f.name || "file", status: "up", path: "", err: "", start: null, end: null, broken: false,
      url: f.type && f.type.indexOf("image/") === 0 ? guard(() => URL.createObjectURL(f)) || "" : ""
    }));
    for (const a of mine) {
      state.atts.push(a);
      state.files.appendChild(chipOf(a));
    }
    state.files.classList.add("on");
    state.files.scrollLeft = state.files.scrollWidth;
    state.uploading++;
    state.refresh();
    // A send made while this is going up waits on `batch`.
    let done;
    const batch = new Promise(r => { done = r; });
    mine.forEach(a => { a.batch = batch; });
    try {
      return await run(state, list, mine);
    } finally {
      done();
    }
  }

  async function run(state, list, mine) {
    let res = null, failed = "";
    const progress = pct => { for (const a of mine) { a.pct = pct; if (a.status === "up" && a.el) paintChip(a); } };
    try {
      res = await (state.opts.upload ? state.opts.upload(list) : defaultUpload(state.id, list, progress));
    } catch (e) {
      failed = e && e.message ? e.message : String(e || "failed");
    }
    state.uploading--;
    if (cur !== state) { for (const a of mine) revoke(a); return []; }
    const paths = (res && res.paths) || [];
    const landed = [];
    mine.forEach((a, i) => {
      if (!state.atts.includes(a)) { a.status = "gone"; return; } // its chip was removed while it was going up
      if (failed || !paths[i]) { a.status = "err"; a.err = failed || "no path came back"; }
      else { a.status = "ok"; a.path = String(paths[i]); landed.push(a); }
      paintChip(a);
    });
    // A message already waiting on these takes their paths itself.
    const loose = landed.filter(a => !a.held);
    if (loose.length) {
      landAtts(state, loose);
    } else {
      state.refresh();
    }
    return landed.map(a => a.path);
  }

  function unmount() {
    if (!cur) return;
    clearAtts(cur);
    cur.offs.forEach(f => { try { f(); } catch (e) {} });
    if (cur.host && cur.el.parentNode === cur.host) cur.host.replaceChildren();
    cur = null;
  }

  // Text put into the box at the caret, where the person left it, with the words either side kept. A space is
  // added before it when it would run into a word and after it, so the next thing typed is a new word. The box
  // is then focused, so the keyboard comes up. Returns false when nothing is mounted. Used for the paths of
  // uploaded files.
  function insert(text) {
    if (!cur || !text) return false;
    place(cur, text);
    return true;
  }

  // A reply to a bubble: its text as a markdown quote, "> " on every line, cut to QUOTE_MAX characters with an ellipsis, then
  // a blank line and the caret after it. A draft already in the box is kept above the quote, so the caret lands at the end
  // and the reply is typed under what is quoted. Returns false for no text or nothing mounted.
  const QUOTE_MAX = 300;
  function quote(text) {
    if (!cur) return false;
    let t = String(text || "").replace(/\r\n?/g, "\n").trim();
    if (!t) return false;
    // Counted in characters, not UTF-16 units, so an emoji at the cut is whole or gone.
    const chars = Array.from(t);
    if (chars.length > QUOTE_MAX) t = chars.slice(0, QUOTE_MAX).join("").trimEnd() + "\u2026";
    const q = t.split("\n").map(l => "> " + l).join("\n") + "\n\n";
    const ta = cur.ta, draft = ta.value.replace(/\s+$/, "");
    ta.value = (draft ? draft + "\n\n" : "") + q;
    follow(cur, ta.value);
    cur.refresh();
    ta.focus({ preventScroll: true });
    try { ta.setSelectionRange(ta.value.length, ta.value.length); } catch (e) {}
    ta.scrollTop = ta.scrollHeight;
    ta.dispatchEvent(new Event("input", { bubbles: true }));
    return true;
  }

  // Whether a send or an upload is in flight on the mounted card, which a page reload would lose.
  const busy = () => !!cur && (cur.sending > 0 || cur.uploading > 0);
  // Whether the mounted box holds something a reload would lose and nothing saves: an attached file or a review comment.
  const holding = () => !!cur && (cur.atts.length > 0 || cur.cmts.length > 0);
  // A message that did not come from the box, with the same pending row, paste fallback and delivery note. Resolves to
  // { ok, note }, never throws.
  let textSeq = 0;
  async function sendText(cardId, text) {
    const tell = (name, detail) => { try { window.dispatchEvent(new CustomEvent(name, { detail })); } catch (e) {} };
    const key = cardId + ":t" + (++textSeq);
    tell("m-send", { id: cardId, key, text, state: "pending" });
    try {
      const card = cardOf(cardId), net = window.mNet;
      const map = await pasteMap(card && net ? net.roomOf(card.id) || card.room || "" : "");
      const out = card && map[card.runner] ? text : text.split(/\s*\n\s*/).filter(Boolean).join(" ");
      const r = await fetch("/v1/tasks/" + encodeURIComponent(cardId) + "/message", {
        method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text: out, when: "immediate" })
      });
      let body = null, raw = "";
      try { raw = await r.text(); body = JSON.parse(raw); } catch (e) {}
      if (!r.ok) throw new Error((body && body.error) || raw.trim() || r.statusText || "failed");
      const o = outcome(body);
      const ok = o.kind !== "refused";
      if (ok) tell("m-sent", { id: cardId, text, kind: o.kind });
      tell("m-send", { id: cardId, key, text, state: ok ? o.kind : "failed" });
      return { ok, note: o.text };
    } catch (e) {
      tell("m-send", { id: cardId, key, text, state: "failed" });
      return { ok: false, note: "not sent: " + (e && e.message ? e.message : e) };
    }
  }
  // A queued note goes once card.js sees the message in the session.
  window.addEventListener("m-delivered", e => {
    const id = e.detail && e.detail.id, n = cur && cur.el.querySelector(".mc-note"), bare = x => window.mNet ? window.mNet.bareId(x) : String(x);
    if (cur && id && bare(id) === bare(cur.id) && n && n.dataset.kind === "queued") cur.say("", "");
  });
  window.mCompose = { mount, unmount, insert, quote, attach, busy, holding, addComment, quoteAll, sendText, wireMic };
  // Words from a clip sent again after a reload join the card's draft, never sent. The desk's js/dictate.js overrides this.
  if (window.atriumVoice) window.atriumVoice.onRecovered = (text, card) => {
    if (!text || !card) return;
    if (cur && cur.id === card) { insert(text + "\n"); cur.say("hint", "words from a clip sent again after the page reloaded were added"); return; }
    const d = readDraft(card);
    writeDraft(card, (d ? d.replace(/\s*$/, "\n") : "") + text);
  };
  let voiceNote = "";
  window.addEventListener("atrium-voice-pending", e => {
    const d = e.detail || {}, n = cur && cur.el.querySelector(".mc-note");
    if (!n) return;
    const had = voiceNote && n.textContent === voiceNote;
    voiceNote = d.retry ? "the hub is not answering, sending the clip again (" + d.retry + "). It is kept until it answers." :
      d.pending ? d.pending + (d.pending === 1 ? " clip is" : " clips are") + " kept and sent again when the hub answers." : "";
    if (voiceNote) cur.say(d.retry ? "busy" : "hint", voiceNote);
    else if (had) cur.say("", "");
  });
  // The board's header mic, over this page in the chat view, hands its words here to land in the box like a held mic's.
  window.addEventListener("message", e => {
    if (e.source !== window.parent || e.origin !== location.origin || !e.data || typeof e.data.atriumDictate !== "string") return;
    insert(e.data.atriumDictate + "\n");
  });
})();
