// Tooltips: one floating panel, measured and then placed below its bubble, and flipped or slid when it would go off
// screen.
const tipEl = document.getElementById("tip");

function placeTip(anchor, text) {
  tipEl.textContent = text;
  tipEl.classList.add("on");
  // Measure first: size depends on the text, and position depends on size.
  tipEl.style.left = "0px";
  tipEl.style.top = "0px";
  const pad = 10;
  // Never wider than the window, so the panel cannot introduce a horizontal
  // scrollbar no matter how long the text is.
  tipEl.style.maxWidth = Math.min(420, window.innerWidth - pad * 2) + "px";
  // Below by default, above when there is no room below, never off any edge (js/popfit.js).
  popFit(tipEl, anchor, { pad, gap: 9, slide: true, prefer: anchor.hasAttribute("data-tip-above") ? "above" : undefined });
}

function hideTip() { tipEl.classList.remove("on"); tipSoon(null); tipAt = null; }

// Appears after half a second of staying put, so passing over a control does not set it off. Keyboard focus is not
// delayed.
const tipAfter = 500;
let tipTimer = 0;

function tipSoon(fn) {
  clearTimeout(tipTimer);
  if (fn) tipTimer = setTimeout(fn, tipAfter);
}

// Every `data-tip` on the board, and no native `title`: `scripts/check-titles.sh` fails the build on a new one. The
// listeners are on the document, so nothing is wired per render. A long press opens one on a phone, and a tap does not.
function tipAnchor(node) {
  const a = node && node.closest && node.closest("[data-tip]");
  return a && a.dataset.tip ? a : null;
}
let tipAt = null;

function showTip(anchor) {
  // Repainted out from under the pointer while it waited: no pointerout came.
  if (!anchor.isConnected || !anchor.dataset.tip) return hideTip();
  tipAt = anchor;
  placeTip(anchor, anchor.dataset.tip);
}

document.addEventListener("pointerover", e => {
  let a = tipAnchor(e.target);
  if (a === tipAt && a) return;
  // A card's details popover is that card's one hover (js/peek.js).
  if (a && typeof peekOwnsTip === "function" && peekOwnsTip(a, e)) a = null;
  if (!a) { if (tipAt) hideTip(); return; }
  // Read when it fires, because the text may have changed while you hovered.
  tipSoon(() => showTip(a));
  tipAt = a;
});
document.addEventListener("pointerout", e => {
  // Moving between the children of one anchor is not leaving it.
  const a = tipAnchor(e.target);
  if (a && a.contains(e.relatedTarget)) return;
  if (a) hideTip();
});
// A click is the answer to what the tooltip was explaining. The native one
// goes away on press too.
document.addEventListener("pointerdown", hideTip, true);
document.addEventListener("focusin", e => {
  const a = tipAnchor(e.target);
  if (!a) return;
  // A `?` opens on any focus. Anything else only for the keyboard, or a click on a button would pin its tooltip.
  if (!a.classList.contains("help") && !e.target.matches(":focus-visible")) return;
  tipSoon(null);
  showTip(a);
});
document.addEventListener("focusout", hideTip);
// Escape takes the tip away and nothing else, so it does not also close the dialog the tip is in.
document.addEventListener("keydown", e => {
  if (e.key !== "Escape" || !tipEl.classList.contains("on")) return;
  e.preventDefault();
  e.stopPropagation();
  hideTip();
}, true);
window.addEventListener("scroll", e => { if (!fromTerminal(e)) hideTip(); }, true);
window.addEventListener("resize", hideTip);

// The copy mode button lives in static markup, so it has no text until
// something paints it. Painting only on attach left it blank until clicked.
paintCopyMode();

wireFilters("rules-seg", "rules-q", paintRules);
wireFilters("hist-seg", "hist-q", paintHistory);
// The show pills are built and wired by paintStackShow, since each is a
// toggle rather than one of a set. The search box is wired by the drawer (js/filter-drawer.js).
paintStackShow();
paintStackSort();
paintBoardShow();
paintBoardSort();
paintGroupSegs();
loadGlobalAuto();
rememberOpen("rules-d", "atrium.rules.open");
rememberOpen("hist-d", "atrium.history.open");

