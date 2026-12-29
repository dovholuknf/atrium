// The bar over a card's html page: Approve, or Request changes with a note. pagepreview.go puts it on the wrapper, never
// on a public copy. The answer goes to POST /v1/tasks/<card>/verdict, which says it to the card. See internal/api/verdict.go.
(function () {
  const head = document.querySelector("body > header"), data = document.body.dataset;
  if (window.self !== window.top || !head || data.source !== "page" || data.kind !== "html") return;
  const at = "/v1/tasks/" + encodeURIComponent(data.card);
  const bar = document.createElement("div");
  bar.className = "vbar v-approve";
  bar.id = "vbar";
  let view = null, state = "", note = "", why = "", tried = "", drawn = "", marks = 0;

  const esc = s => String(s == null ? "" : s).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const button = (go, label, cls, off) => `<button type="button" class="yq-btn ${cls || ""}" data-go="${go}"${off ? " disabled" : ""}>${label}</button>`;
  const acts = (...b) => `<span class="vacts">${b.join("")}</span>`;
  const both = off => acts(button("approve", "Approve", "primary", off), button("note", "Request changes", "", off));
  const line = (text, b) => `<span class="vtext" role="status">${text}</span>${b || ""}`;
  const dim = s => s ? ` <span class="yq-dim">${s}</span>` : "";
  const card = () => `<b>${esc(view.card)}</b>`;
  const said = () => view.verdict && view.verdict.note ? `<br><span class="yq-dim">"${esc(view.verdict.note)}"</span>` : "";

  function clock(iso) {
    const d = new Date(iso), now = new Date();
    const t = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
    return d.toDateString() === now.toDateString() ? "at " + t : "on " + d.toLocaleDateString([], { month: "short", day: "numeric" }) + " at " + t;
  }
  function ago(iso) {
    const m = Math.floor((Date.now() - Date.parse(iso)) / 60000);
    if (m < 1) return "just now";
    if (m < 60) return m + " min ago";
    const h = Math.floor(m / 60);
    return h < 24 ? h + " h ago" : Math.floor(h / 24) + " d ago";
  }
  // The link in an ask is this page, so it is left out.
  function asks() {
    const s = view.ask.text.replace(/\bhttps?:\/\/\S+/g, "").replace(/\s+/g, " ").trim();
    return esc(s.length > 240 ? s.slice(0, 240) + "..." : s);
  }

  // The state the server's answer puts the bar in, when nothing is being typed or sent.
  function standing() {
    const v = view.verdict;
    if (view.closed) return "closed";
    if (view.ask && (!v || Date.parse(view.ask.at) > Date.parse(v.at))) return "asked";
    if (!v) return "open";
    if (v.verdict === "approve") return "approved";
    return Date.parse(view.changed_at) > Date.parse(v.at) ? "rebuilt" : "changes";
  }

  function reads(now) {
    if (view.resumed) return " was parked and is starting again.";
    if (view.kept) return " is paused and reads it when it runs again.";
    return now;
  }
  function record() {
    if (!view.item) return "";
    if (view.held) return dim(esc(view.item) + " stays at mocked until its AI mock review is in");
    return dim((view.recorded ? "Recorded on " : view.recorded === false ? "Not recorded on " : "") + esc(view.item));
  }
  function box() {
    const send = marks ? "Send with " + marks + " mark" + (marks === 1 ? "" : "s") : "Send changes";
    return `<div class="vnote"><textarea class="yq-reply" id="vnote" aria-label="what to change" placeholder="What should change?">${esc(note)}</textarea>` +
      acts(button("changes", send, "send"), button("cancel", "Cancel")) + `</div>`;
  }
  const draws = {
    asked: () => line(`${card()} asks: ${asks()}${dim(esc((view.item ? view.item + ", " : "") + ago(view.ask.at)))}`, both()),
    open: () => line(`Made by ${card()}${dim(esc(view.item))}`, both()),
    note: () => line(`Request changes from ${card()}`) + box(),
    sending: () => line(`Sending to ${card()}`, both(true)),
    approved: () => line(`<b>Approved</b> ${clock(view.verdict.at)}. ${esc(view.card)}${reads(" has it.")}${record()}`, acts(button("note", "Request changes instead"))),
    changes: () => line(`<b>Changes requested</b> ${clock(view.verdict.at)}. ${esc(view.card)}${reads(" reads it at its next step.")}${said()}`, acts(button("note", "Add to it"))),
    rebuilt: () => line(`<b>New version</b>, ${ago(view.changed_at)}. You asked ${clock(view.verdict.at)}:${said()}`, both()),
    failed: () => tried === "changes" ? line(`<span class="bad">Not sent: ${esc(why)}.</span> Your note is kept.`) + box()
      : line(`<span class="bad">Not sent: ${esc(why)}.</span>`, both()),
    closed: () => line(`${card()} is closed, so nothing reads an answer here.${why ? ` <span class="bad">${esc(why)}</span>` : ""}`, acts(button("reopen", "Reopen the card")))
  };

  function keep() {
    const t = document.getElementById("vnote");
    if (t) note = t.value;
  }
  function draw(to, focus) {
    keep();
    state = to;
    const html = draws[to]();
    // The same words again are not written, or a screen reader says them at every refresh.
    if (html !== drawn) bar.innerHTML = drawn = html;
    bar.classList.toggle("asked", to === "asked" || to === "rebuilt");
    // Marks go with the note from here, so the header's own send is not shown beside it.
    document.body.classList.toggle("has-vbar", to !== "closed");
    if (!bar.isConnected) head.after(bar);
    const t = focus && document.getElementById("vnote");
    if (t) t.focus();
  }

  async function reason(r) {
    const text = (await r.text().catch(() => "")).trim();
    try { return String(JSON.parse(text).error || text); } catch (e) { return text || r.statusText || "it did not work"; }
  }
  const bare = e => String(e.message || e).replace(/\.$/, "");

  async function read() {
    const r = await fetch(at + "/verdict?path=" + encodeURIComponent(data.path), { cache: "no-store" });
    if (!r.ok) throw new Error(await reason(r));
    return r.json();
  }
  // A read that comes back while a note is open, or after an answer was sent, is dropped.
  async function refresh() {
    const was = view;
    const busy = () => view !== was || state === "note" || state === "sending" || state === "failed";
    if (busy()) return;
    try {
      const v = await read();
      if (busy()) return;
      if (was && was.resumed && v.verdict && was.verdict && v.verdict.at === was.verdict.at) v.resumed = true;
      view = v;
      draw(standing());
    } catch (e) {}
  }

  async function send(verdict) {
    keep();
    const list = verdict === "changes" && marks ? yqmList() : [];
    if (verdict === "changes" && !note.trim() && !list.length) {
      const t = document.getElementById("vnote");
      t.placeholder = "Say what should change first";
      t.focus();
      return;
    }
    const body = { path: data.path, verdict, note: verdict === "changes" ? note : "", marks: list.length ? yqmCompose(data.path, list, "") : "" };
    tried = verdict;
    draw("sending");
    try {
      const r = await fetch(at + "/verdict", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
      if (!r.ok) throw new Error(await reason(r));
      view = await r.json();
    } catch (e) {
      why = bare(e);
      draw("failed", true);
      return;
    }
    note = "";
    if (list.length) {
      yqm.marks[yqmKey()] = [];
      yqm.cur = -1;
      yqm.on = false;
      yqmHidePop(true);
      yqPaintAsk();
    }
    draw(verdict === "approve" ? "approved" : "changes");
  }

  async function reopen(b) {
    b.disabled = true;
    why = "";
    try {
      const r = await fetch(at + "/resume", { method: "POST" });
      if (!r.ok) throw new Error(await reason(r));
      view = await read();
    } catch (e) { why = bare(e) + "."; }
    draw(standing());
  }

  bar.addEventListener("click", e => {
    const b = e.target.closest("[data-go]");
    if (!b || b.disabled) return;
    const go = b.dataset.go;
    if (go === "note") draw("note", true);
    else if (go === "cancel") { draw(standing()); note = ""; }
    else if (go === "reopen") reopen(b);
    else send(go);
  });

  // js/yqmark.js says how many marks are drawn. The first one opens the note box, without taking the mark's own focus.
  window.verdictMarks = n => {
    const more = n > marks;
    if (n === marks) return;
    marks = n;
    if (!view || view.closed || state === "sending") return;
    if (more || state === "note" || state === "failed") draw(state === "failed" ? "failed" : "note");
  };

  document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(); });
  setInterval(() => { if (!document.hidden) refresh(); }, 20000);
  refresh();
})();
