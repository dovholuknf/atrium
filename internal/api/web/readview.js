// The read views' text size and width, shared by read.html, share.html and a card's .md page, under the same keys.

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
