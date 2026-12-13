// MARK UP A PREVIEW: the queue's mark-up (yqmark.js) on a card's /files/ page, behind the `markup` flag. readview.js
// loads it. The marks go to the card that owns the file as one message. An html file's frame has no sandbox attribute,
// but the room serves the file with a CSP sandbox, so its opaque origin cannot be read from here. pagemarkframe.js,
// which the room puts in it, reports its scroll and answers what is under a mark.
const yqView = { ask: { key: "page", pages: [document.body.dataset.path] }, page: 0 };
const pmark = { card: document.body.dataset.card, scroll: { x: 0, y: 0 }, events: new EventTarget(), asks: {}, n: 0, sent: "" };

function esc(s) {
  return String(s == null ? "" : s).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

function yqCard() { return { id: pmark.card }; }
function yqBoxVal() { return ""; }
function yqClearBox() {}
function yqPaintAsk() { pmarkNote(); yqmPaintChrome(); yqmPaintOverlay(); }

async function yqSay(id, text, said) {
  try {
    const r = await fetch("/v1/tasks/" + encodeURIComponent(id) + "/message", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text })
    });
    if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
    const d = String(((await r.json().catch(() => ({}))) || {}).delivered || "queued");
    pmark.sent = (said || "sent") + (d === "terminal" ? ", typed into its terminal" : d === "undeliverable" ? ", queued until it runs again" : ", queued for the card");
    pmark.bad = d === "undeliverable";
    return true;
  } catch (e) {
    pmark.sent = "Not sent: " + e.message + ". The marks are still here.";
    pmark.bad = true;
    pmarkNote();
    return false;
  }
}

function pmarkNote() {
  const n = document.getElementById("pmark-note");
  if (!n) return;
  n.textContent = pmark.sent;
  n.className = "sharenote" + (pmark.bad ? " bad" : "");
  n.hidden = !pmark.sent;
}

// An html file's frame: the page sees only the scroll it last reported, and asks the frame what a new mark covers.
function pmarkRemote(frame) {
  addEventListener("message", e => {
    const m = e.data;
    if (e.source !== frame.contentWindow || !m || typeof m.atrium !== "string") return;
    if (m.atrium === "mark-scroll") {
      pmark.scroll = { x: Number(m.x) || 0, y: Number(m.y) || 0 };
      pmark.events.dispatchEvent(new Event("scroll"));
    } else if (m.atrium === "mark-hits" && pmark.asks[m.id]) {
      const mark = pmark.asks[m.id];
      delete pmark.asks[m.id];
      if (mark.kind === "arrow") { mark.from = m.from || mark.from; mark.at = m.at || mark.at; } else if (Array.isArray(m.hits)) mark.hits = m.hits;
    }
  });
  const none = { sel: "", text: "" };
  yqm.doc = () => ({ win: pmark.events, doc: { scrollingElement: { scrollLeft: pmark.scroll.x, scrollTop: pmark.scroll.y }, elementFromPoint: () => null } });
  yqm.resolve = (mark) => {
    const id = "m" + (++pmark.n);
    pmark.asks[id] = mark;
    if (mark.kind === "arrow") { mark.from = mark.from || none; mark.at = mark.at || none; }
    const ask = { atrium: "mark-at", id, kind: mark.kind };
    for (const k of ["x1", "y1", "x2", "y2", "x", "y", "rx", "ry"]) if (k in mark) ask[k] = mark[k];
    try { frame.contentWindow.postMessage(ask, "*"); } catch (e) {}
  };
}

// Any other kind is drawn in this page: the layer lies over it and moves with it, so the scroll is always zero.
function pmarkLocal(box) {
  yqm.doc = () => {
    const r = box.getBoundingClientRect();
    return { win: pmark.events, doc: { scrollingElement: { scrollLeft: 0, scrollTop: 0 }, elementFromPoint: (x, y) =>
      document.elementsFromPoint(x + r.left, y + r.top).find(el => box.contains(el) && el !== box) || null } };
  };
}

function pmarkMain() {
  const head = document.querySelector("header"), grp = document.getElementById("share-grp");
  const body = document.querySelector(".pageframe, iframe.pdf, #md, pre.text, img.pic");
  if (!head || !grp || !body) return;
  const ctl = document.createElement("span");
  ctl.className = "markgrp";
  ctl.innerHTML = '<button class="sharebtn" type="button" data-yq-do="mk-toggle">Mark up the page</button>' +
    '<span class="zoom" id="yqm-tools" hidden><button type="button" data-yq-do="mk-tool" data-v="arrow">Arrow</button>' +
    '<button type="button" data-yq-do="mk-tool" data-v="circle">Circle</button><button type="button" data-yq-do="mk-tool" data-v="box">Box</button></span>' +
    '<button class="sharebtn send" type="button" id="yqm-send" data-yq-do="mk-send" hidden></button><span id="pmark-note" class="sharenote" hidden></span>';
  grp.after(ctl);
  const framed = body.tagName === "IFRAME";
  const wrap = document.createElement("div");
  wrap.className = "yqm-wrap" + (framed ? "" : " flow");
  wrap.id = "yqm-wrap";
  body.before(wrap);
  const inner = framed ? body : document.createElement("div");
  inner.id = "yq-frame";
  if (!framed) inner.append(body);
  const ov = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  ov.setAttribute("class", "yqm-ov");
  ov.id = "yqm-ov";
  const pop = document.createElement("div");
  pop.className = "yqm-pop";
  pop.id = "yqm-pop";
  pop.hidden = true;
  wrap.append(inner, ov, pop);
  if (framed && body.classList.contains("pageframe")) pmarkRemote(body); else if (framed) yqm.doc = () => null; else pmarkLocal(inner);
  document.addEventListener("click", e => {
    const b = e.target.closest && e.target.closest("[data-yq-do]");
    if (!b || !b.dataset.yqDo.startsWith("mk-")) return;
    if (b.dataset.yqDo === "mk-toggle" || b.dataset.yqDo === "mk-tool") { pmark.sent = ""; pmarkNote(); }
    yqmClick(b, b.dataset.yqDo);
  });
  yqmPaint();
}

pmarkMain();
