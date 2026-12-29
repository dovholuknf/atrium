// On a phone a toast is a shake of the bell and not a box, because a box covers the terminal. `toast` (wrapped in
// toast-log.js) still records the entry, so the bell's count goes up and tapping it opens the log.

// The query is inline because a toast can fire from an earlier script, before a const here has been initialised.
function phoneToasts() {
  return !!(window.matchMedia && window.matchMedia("(max-width: 900px) and (pointer: coarse)").matches);
}

// What `toast` answers on a phone, so a caller that takes the return value back finds the shape it expects.
var phoneToastStub = {
  dismiss() {}, again() {}, answered() {}, remove() {}, dataset: {},
  classList: { contains() { return false; }, add() {}, remove() {} }
};

// Shakes one glyph. A class plus a counter: the class is what the CSS animates and the counter is what says a
// nudge happened even after the class has gone.
function nudgeEl(el) {
  if (!el) return;
  el.dataset.nudges = String(Number(el.dataset.nudges || 0) + 1);
  el.classList.remove("nudge");
  void el.offsetWidth;
  el.classList.add("nudge");
  clearTimeout(el._nudgeT);
  el._nudgeT = setTimeout(() => el.classList.remove("nudge"), 900);
}

// `which` is "bell" or "mail". Both bells are nudged, and whichever is hidden costs nothing.
function nudgeBell(which) {
  const sel = which === "mail"
    ? ["#toastlog-open .hmsg", "#phone-bell .pb-mail"]
    : ["#toastlog-open .glyph", "#phone-bell .pb-bell"];
  sel.forEach(s => nudgeEl(document.querySelector(s)));
}

// The header's bell has a box, or it does not. A popped-out window's bar bell counts as one while the bar is out.
function headerBellShown() {
  const cl = document.body.classList;
  // a phone's terminal bar slides in from above only with the tray open, so its bell is out of reach until then
  const barOut = !cl.contains("term-phone") || cl.contains("tray-open");
  return ["toastlog-open", "t-bell"].some(id => {
    const b = document.getElementById(id);
    return !!(b && b.getClientRects().length && (id !== "t-bell" || barOut));
  });
}

var phoneHeldN = 0; // var: a held count can arrive before this line runs

// Repaints both bells' extras from what is known: the unseen count, the notify-off glyph and the held count.
function phoneBellPaint() {
  const pb = document.getElementById("phone-bell");
  if (!pb) return;
  const hb = document.getElementById("toastlog-open");
  const cnt = hb && hb.querySelector(".count");
  const n = cnt ? cnt.textContent : "";
  const set = (sel, txt) => { const e = pb.querySelector(sel); if (e) e.textContent = txt; };
  set(".pb-bell .pb-n", n);
  const g = hb && hb.querySelector(".glyph");
  if (g) set(".pb-bell .glyph", g.textContent);
  const label = hb ? hb.getAttribute("aria-label") : "";
  if (label) { pb.setAttribute("aria-label", label); pb.dataset.tip = label; }
  pb.querySelector(".pb-bell").classList.toggle("has", !!n);
  const mail = pb.querySelector(".pb-mail");
  mail.hidden = phoneHeldN <= 0;
  set(".pb-mail .pb-n", phoneHeldN > 0 ? String(phoneHeldN) : "");
  const hm = hb && hb.querySelector(".hmsg");
  if (hm) {
    hm.hidden = phoneHeldN <= 0;
    const hn = hm.querySelector(".pb-n");
    if (hn) hn.textContent = phoneHeldN > 0 ? String(phoneHeldN) : "";
  }
  // One bell on screen: this badge only while the header's own has no box.
  pb.hidden = !phoneToasts() || headerBellShown();
}

// A held message count, from `followHeldLine`. A rise, or the first one, nudges the envelope.
function phoneHeld(count) {
  const next = Math.max(0, Number(count) || 0);
  const rose = next > phoneHeldN;
  phoneHeldN = next;
  phoneBellPaint();
  if (rose) nudgeBell("mail");
}

// The auto mode dot rides on the bell, so its words ride on the bell's label too. Phone only, so a desktop's
// bell says exactly what it always did.
function phoneBellAutoNote() {
  if (!phoneToasts() || typeof globalAuto === "undefined" || !globalAuto) return "";
  return ". auto mode is on, every request is approved without asking";
}

addEventListener("DOMContentLoaded", () => {
  phoneBellPaint();
  if (window.MutationObserver) {
    new MutationObserver(phoneBellPaint).observe(document.body, { attributes: true, attributeFilter: ["class"] });
  }
});
addEventListener("resize", phoneBellPaint);
