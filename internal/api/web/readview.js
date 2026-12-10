// The read views' text size and width, shared by read.html, share.html and a card's .md page, under the same keys. Share publicly is read.html's and the .md page's.

// TEXT SIZE, for the document only. Browser zoom is per origin, so zooming this page zooms the board too. This
// sets a CSS variable instead and keeps the number under a key of its own, which every read tab shares and the
// board never reads.
const READ_FONT_KEY = "atrium.readfont";
const READ_FONT_DEFAULT = 15;
const READ_FONT_MIN = 9;
const READ_FONT_MAX = 36;

function readFontStored() {
  try {
    const v = Number(localStorage.getItem(READ_FONT_KEY));
    if (v >= READ_FONT_MIN && v <= READ_FONT_MAX) return Math.round(v);
  } catch (e) {}
  return READ_FONT_DEFAULT;
}

function setReadFont(px, save) {
  const size = Math.max(READ_FONT_MIN, Math.min(READ_FONT_MAX, Math.round(px || 0)));
  document.documentElement.style.setProperty("--read-fs", size + "px");
  const val = document.getElementById("zoom-val");
  if (val) val.textContent = size + "px";
  if (save) { try { localStorage.setItem(READ_FONT_KEY, String(size)); } catch (e) {} }
  return size;
}

if (document.getElementById("zoom-up")) {
  let cur = setReadFont(readFontStored(), false);
  const step = (d) => { cur = setReadFont(d === 0 ? READ_FONT_DEFAULT : cur + d, true); };
  document.getElementById("zoom-up").addEventListener("click", () => step(1));
  document.getElementById("zoom-down").addEventListener("click", () => step(-1));
  document.getElementById("zoom-val").addEventListener("dblclick", () => step(0));
  addEventListener("keydown", e => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey) return;
    const d = (e.key === "=" || e.key === "+") ? 1 : e.key === "-" ? -1 : e.key === "0" ? 0 : null;
    if (d === null) return;
    e.preventDefault();
    step(d);
  });
  // Another read tab changed it.
  addEventListener("storage", e => { if (e.key === READ_FONT_KEY) cur = setReadFont(readFontStored(), false); });
}

// READING WIDTH, for the document only, under a key of its own. `narrow` is the prose measure and the default.
const READ_WIDTH_KEY = "atrium.readwidth";
const READ_WIDTHS = ["narrow", "wide", "full"];

function readWidthStored() {
  try {
    const v = localStorage.getItem(READ_WIDTH_KEY);
    if (READ_WIDTHS.indexOf(v) >= 0) return v;
  } catch (e) {}
  return "narrow";
}

function setReadWidth(w, save) {
  if (READ_WIDTHS.indexOf(w) < 0) w = "narrow";
  document.documentElement.setAttribute("data-width", w);
  for (const b of document.querySelectorAll("#width button")) b.setAttribute("aria-pressed", String(b.dataset.width === w));
  if (save) { try { localStorage.setItem(READ_WIDTH_KEY, w); } catch (e) {} }
  return w;
}

if (document.getElementById("width")) {
  setReadWidth(readWidthStored(), false);
  for (const b of document.querySelectorAll("#width button")) b.addEventListener("click", () => setReadWidth(b.dataset.width, true));
  addEventListener("storage", e => { if (e.key === READ_WIDTH_KEY) setReadWidth(readWidthStored(), false); });
}

// SHARE PUBLICLY. One click makes a snapshot of this document and the images just drawn, and shows the address.
function shareExpiry(iso) {
  const ms = Date.parse(iso) - Date.now();
  if (!(ms > 0)) return "expired";
  const days = Math.floor(ms / 86400000);
  if (days >= 1) return "expires in " + days + (days === 1 ? " day" : " days");
  const hours = Math.max(1, Math.floor(ms / 3600000));
  return "expires in " + hours + (hours === 1 ? " hour" : " hours");
}

function shareMain(id, path, imagesOf) {
  const grp = document.getElementById("share-grp");
  let on = false;
  try { on = JSON.parse(localStorage.getItem("atrium.flags") || "{}").previews === true; } catch (e) {}
  if (!grp || !on) return;
  const base = "/v1/tasks/" + encodeURIComponent(id) + "/docshare";
  let busy = false;
  let flashTimer = 0;
  const reasonOf = async (r) => {
    let m = "";
    try { m = (await r.text()).trim(); } catch (e) {}
    try { const j = JSON.parse(m); if (j && j.error) m = j.error; } catch (e) {}
    return m || r.statusText || "it did not work";
  };
  const fit = () => {
    const head = grp.closest("header");
    if (!head) return;
    grp.classList.remove("stack");
    if (head.offsetHeight > 56) grp.classList.add("stack");
  };
  addEventListener("resize", fit);
  const el = (tag, cls, text) => {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text) n.textContent = text;
    return n;
  };
  const button = (label, on, cls) => {
    const b = el("button", "sharebtn" + (cls ? " " + cls : ""), label);
    b.type = "button";
    b.disabled = busy;
    b.onclick = on;
    return b;
  };
  const help = (text) => {
    const h = el("span", "help", "?");
    h.tabIndex = 0;
    h.dataset.tip = text;
    return h;
  };
  const draw = (view, note, bad) => {
    grp.replaceChildren();
    if (view && view.address && !view.ended) {
      grp.append(button("Copy public link", async (e) => {
        const b = e.currentTarget;
        try { await navigator.clipboard.writeText(view.address); b.textContent = "Copied"; } catch (x) { b.textContent = view.address; }
      }, "go"),
      button("Update", () => act("POST", true), ""),
      button("Stop", () => act("DELETE"), ""));
      const tail = el("span", "nowrap");
      tail.append(el("span", "sharenote", shareExpiry(view.expires_at) + (view.where ? ", " + view.where : "")),
        help("Update copies the page as it is now to the same link. Stop ends the link right away."));
      grp.append(tail);
    } else {
      const tail = el("span", "nowrap");
      tail.append(button("Share publicly", () => act("POST", false), "go"),
        help("Makes a public copy of this page at its own link. Who can open it is set under Settings, accessing atrium. The copy stays as it is until you press Update."));
      grp.append(tail);
    }
    if (note) grp.append(el("span", "sharenote" + (bad ? " bad" : ""), note));
    fit();
  };
  let view = null;
  const flash = (note, bad) => {
    draw(view, note, bad);
    clearTimeout(flashTimer);
    if (!bad) flashTimer = setTimeout(() => draw(view), 4000);
  };
  const act = async (method, update) => {
    if (busy) return;
    busy = true;
    draw(view, method === "DELETE" ? "stopping" : "sharing");
    try {
      let r;
      if (method === "DELETE") {
        r = await fetch(base + "?path=" + encodeURIComponent(path), { method });
        if (!r.ok && r.status !== 404) throw new Error(await reasonOf(r));
        view = null;
        busy = false;
        flash("stopped");
        return;
      }
      r = await fetch(base, { method, headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path: path, images: imagesOf().slice(), update: !!update }) });
      if (!r.ok) throw new Error(await reasonOf(r));
      view = await r.json();
      busy = false;
      flash(update ? "updated" : "shared");
    } catch (e) {
      busy = false;
      flash("Could not do it: " + e.message, true);
    }
  };
  const settings = () => { window.open("/#settings=accessing%20atrium", "_blank", "noopener"); };
  fetch(base + "/setup").then(r => r.ok ? r.json() : { ready: false }).catch(() => ({ ready: false })).then(async (st) => {
    if (!st.ready) {
      const tail = el("span", "nowrap");
      tail.append(button("Share publicly", settings, "go"),
        help("Sharing is not turned on yet. This button takes you to Settings, where you turn it on."));
      grp.replaceChildren(tail);
      fit();
      return;
    }
    try {
      const r = await fetch(base + "?path=" + encodeURIComponent(path));
      view = r.ok ? await r.json() : null;
    } catch (e) {}
    draw(view);
  });
}

// The .md page names its card and file on the body, and its images are the relative ones the document draws.
if (document.body && document.body.dataset.source === "page" && document.getElementById("share-grp")) {
  const d = document.body.dataset;
  shareMain(d.card, d.path, () => {
    const dir = d.path.split("/").slice(0, -1);
    const out = [];
    for (const im of document.querySelectorAll("#md img[src]")) {
      const ref = (im.getAttribute("src") || "").split(/[?#]/)[0];
      if (ref === "" || /^[a-z][a-z0-9+.-]*:/i.test(ref) || ref.startsWith("/") || ref.startsWith("//")) continue;
      const parts = dir.slice();
      for (const s of ref.split("/")) {
        let seg = s;
        try { seg = decodeURIComponent(s); } catch (e) {}
        if (seg === "..") parts.pop(); else if (seg !== "" && seg !== ".") parts.push(seg);
      }
      const p = parts.join("/");
      if (out.indexOf(p) < 0) out.push(p);
    }
    return out;
  });
}

// The ? beside a share button explains it in a panel under the header, docked 12px from each side on a phone.
(function () {
  let box = null;
  const hide = () => { if (box) box.hidden = true; };
  const show = (h) => {
    if (!box) {
      box = document.createElement("div");
      box.className = "sharetip";
      document.body.appendChild(box);
    }
    box.textContent = h.dataset.tip;
    box.hidden = false;
    const head = h.closest("header"), r = h.getBoundingClientRect();
    box.style.top = (head ? head.getBoundingClientRect().bottom : r.bottom) + 6 + "px";
    const w = Math.min(320, innerWidth - 24);
    box.style.width = w + "px";
    box.style.left = Math.max(12, Math.min(r.left, innerWidth - w - 12)) + "px";
  };
  const helpOf = e => e.target.closest && e.target.closest(".sharegrp .help");
  document.addEventListener("pointerover", e => { const h = helpOf(e); if (h) show(h); });
  document.addEventListener("pointerout", e => { if (helpOf(e)) hide(); });
  document.addEventListener("focusin", e => { const h = helpOf(e); if (h) show(h); });
  document.addEventListener("focusout", e => { if (helpOf(e)) hide(); });
})();
