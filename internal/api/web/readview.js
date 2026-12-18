// The read views' text size and width, shared by read.html, share.html and a card's .md page, under the same keys. Share
// publicly is read.html's and every page a card's /files/ link draws.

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

// SHARE PUBLICLY. One click makes a snapshot of this document and the images just drawn, and shows the address. Once
// it is shared the header is the link, Copy, the expiry and who may open it, and the rest sits behind a cog.
function shareExpiry(iso) {
  if (!iso) return "never expires";
  const ms = Date.parse(iso) - Date.now();
  if (!(ms > 0)) return "expired";
  const days = Math.floor(ms / 86400000);
  if (days >= 1) return "expires in " + days + (days === 1 ? " day" : " days");
  const hours = Math.max(1, Math.floor(ms / 3600000));
  return "expires in " + hours + (hours === 1 ? " hour" : " hours");
}

const SHARE_PERMS = {
  anyone: ["anyone with the link", '<path d="M2 6a4 4 0 1 0 8 0a4 4 0 1 0-8 0M2 6h8M6 2c1.5 1.4 1.5 6.6 0 8M6 2c-1.5 1.4-1.5 6.6 0 8"/>'],
  password: ["password", '<rect x="2.5" y="5.5" width="7" height="5" rx="1"/><path d="M4 5.5V4a2 2 0 0 1 4 0v1.5"/>'],
  signin: ["sign in", '<circle cx="6" cy="4" r="2"/><path d="M2 10.5c.6-2 2.1-3 4-3s3.4 1 4 3"/>']
};

const SHARE_COG = '<svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true">' +
  '<circle cx="8" cy="8" r="2.2"/><path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2M3.4 3.4l1.4 1.4M11.2 11.2l1.4 1.4M3.4 12.6l1.4-1.4M11.2 4.8l1.4-1.4"/></svg>';

// The board's flags: a /files/ page carries the server's answer on its body, and the board's read view asks the hub.
let readFlagsAsk = null;
function readFlags() {
  const d = document.body ? document.body.dataset : {};
  if (d.source === "page") return Promise.resolve({ previews: d.previews === "1", markup: d.markup === "1" });
  if (!readFlagsAsk) {
    readFlagsAsk = fetch("/v1/flags", { cache: "no-store" }).then(r => r.ok ? r.json() : {}).then(v => (v && v.flags) || {})
      .catch(() => ({}));
  }
  return readFlagsAsk;
}

async function shareMain(id, path, imagesOf) {
  const grp = document.getElementById("share-grp");
  const on = (await readFlags()).previews === true;
  if (!grp || !on) return;
  const base = "/v1/tasks/" + encodeURIComponent(id) + "/docshare";
  let busy = false;
  let flashTimer = 0;
  let setup = {};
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
  const perm = () => {
    const p = SHARE_PERMS[setup.perm];
    if (!p) return "";
    const s = el("span", "shareprot");
    s.title = "who can open the link, set under Settings, atrium connections";
    s.innerHTML = '<svg viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.1" aria-hidden="true">' + p[1] + "</svg>";
    s.append(p[0]);
    return s;
  };
  const link = (addr, dead) => {
    const a = el("a", "sharelink" + (dead ? " dead" : ""), addr);
    a.title = dead ? "this link no longer opens" : addr;
    if (!dead) { a.href = addr; a.target = "_blank"; a.rel = "noopener"; }
    return a;
  };
  let cog = null, menu = null, moved = [];
  const fold = (shared) => {
    const head = grp.closest("header");
    if (!head) return;
    if (!shared) {
      if (!cog) return;
      head.classList.remove("shared");
      for (const n of moved) head.insertBefore(n, cog);
      moved = [];
      menu.hidden = true;
      cog.remove();
      return;
    }
    if (!cog) {
      cog = el("span", "sharecogwrap");
      const btn = el("button", "sharebtn sharecog");
      btn.type = "button";
      btn.setAttribute("aria-label", "more");
      btn.setAttribute("aria-expanded", "false");
      btn.innerHTML = SHARE_COG;
      menu = el("div", "sharemenu");
      menu.hidden = true;
      const open = (o) => { menu.hidden = !o; btn.setAttribute("aria-expanded", String(o)); };
      btn.onclick = (e) => { e.stopPropagation(); open(menu.hidden); };
      document.addEventListener("click", (e) => { if (menu && !menu.hidden && !e.target.closest(".sharemenu")) open(false); });
      document.addEventListener("keydown", (e) => { if (e.key === "Escape" && menu && !menu.hidden) open(false); });
      cog.append(btn, menu);
    }
    head.classList.add("shared");
    menu.replaceChildren(button("Stop sharing", () => act("DELETE"), "stop"));
    for (const n of [...head.children]) {
      if (n === grp || n === cog || n.tagName === "CODE" || n.classList.contains("markgrp") || moved.indexOf(n) >= 0) continue;
      moved.push(n);
    }
    for (const n of moved) menu.append(n);
    head.append(cog);
  };
  const draw = (view, note, bad) => {
    grp.replaceChildren();
    grp.classList.toggle("shared", !!(view && view.address));
    if (view && view.address && !view.ended && !view.stopped) {
      const tail = el("span", "nowrap");
      tail.append(button("Copy", async (e) => {
        const b = e.currentTarget, a = grp.querySelector(".sharelink");
        try { await navigator.clipboard.writeText(view.address); b.textContent = "Copied"; } catch (x) {
          const r = document.createRange();
          r.selectNodeContents(a);
          getSelection().removeAllRanges();
          getSelection().addRange(r);
          b.textContent = "Selected";
        }
        setTimeout(() => { b.textContent = "Copy"; }, 1500);
      }, "go"), el("span", "sharenote", shareExpiry(view.expires_at) + ","), perm(),
      help("The link opens a copy of this page as it was when you shared it" + (view.where ? ", " + view.where : "") +
        ". Who can open it is set under Settings, atrium connections. Stop sharing, under the cog, ends the link right away."));
      grp.append(link(view.address), tail);
      fold(true);
    } else if (view && view.address) {
      fold(false);
      const tail = el("span", "nowrap");
      tail.append(el("span", "sharenote bad", view.stopped ? "stopped" : "expired"),
        button("Share again", () => act("POST", true), "go"),
        help("Share again makes a fresh copy of this page as it is now, with the same protection."));
      grp.append(link(view.address, true), tail);
    } else {
      fold(false);
      const tail = el("span", "nowrap");
      tail.append(button("Share publicly", () => act("POST", false), "go"), perm(),
        help("Makes a public copy of this page at its own link. Who can open it is set under Settings, atrium connections. The copy stays as it was when you pressed it."));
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
        view = view && view.address ? { address: view.address, stopped: true } : null;
        busy = false;
        draw(view);
        return;
      }
      r = await fetch(base, { method, headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path: path, images: imagesOf().slice(), update: !!update }) });
      if (!r.ok) throw new Error(await reasonOf(r));
      view = await r.json();
      busy = false;
      flash(update ? "shared again" : "shared");
    } catch (e) {
      busy = false;
      flash("Could not do it: " + e.message, true);
    }
  };
  const settings = () => { window.open("/#settings=atrium%20connections", "_blank", "noopener"); };
  fetch(base + "/setup").then(r => r.ok ? r.json() : { ready: false }).catch(() => ({ ready: false })).then(async (st) => {
    setup = st || {};
    if (!setup.ready) {
      const tail = el("span", "nowrap");
      if (setup.down) {
        tail.append(button("Share publicly", settings, "go"), el("span", "sharenote bad", "the share is down on this machine"),
          help("The share is set up but not answering, so no link would open" + (setup.why ? ": " + setup.why : "") + ". This button opens Settings, atrium connections."));
      } else {
        tail.append(button("Set up sharing", settings, "go"), el("span", "sharenote", "not set up yet"),
          help("Sharing is not set up yet. This button opens Settings, atrium connections, where you set it up once."));
      }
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

// A /files/ page names its card and file on the body, and its images are the relative ones a markdown document draws.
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

// MARK UP, behind the `markup` flag on top of `previews`: js/pagemark.js puts the queue's mark-up on this page.
(async function () {
  const me = document.currentScript;
  if (!me || !document.body || document.body.dataset.source !== "page" || !document.getElementById("share-grp")) return;
  const f = await readFlags();
  if (!f.markup || !f.previews) return;
  const css = document.createElement("link");
  css.rel = "stylesheet";
  css.href = new URL("css/yourqueue.css", me.src).href;
  document.head.append(css);
  const load = (name, then) => {
    const s = document.createElement("script");
    s.src = new URL(name, me.src).href;
    if (then) s.onload = then;
    document.body.append(s);
  };
  load("js/util-core.js", () => load("js/yqmark.js", () => load("js/pagemark.js")));
})();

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

// A link clicked inside a preview frame reaches the server with no marker, so the wrapper it draws re-asks for the bare page.
// A page that cannot be bare, a markdown file, keeps its wrapper and hides the header instead of asking again.
if (document.body && document.body.dataset.source === "page" && document.getElementById("share-grp") && window.self !== window.top) {
  const u = new URL(location.href);
  if (u.searchParams.get("__frame") === "1") {
    const h = document.querySelector("body > header");
    if (h) h.hidden = true;
  } else {
    u.searchParams.set("__frame", "1");
    location.replace(u.href);
  }
}
