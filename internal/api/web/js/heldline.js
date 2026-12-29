// "Messages waiting, clear the line": a notice in the attached terminal pane while the operator's own typed line holds
// queued peer messages. Read from the card's live activity: `held_peer` with `held_for` "line". Repainted whenever the
// list is.
function heldLineText(count) {
  const n = Math.max(1, Number(count) || 1);
  return "&#9993;&#xFE0E; " + n + (n === 1 ? " message" : " messages") + " waiting, clear the line to deliver";
}

function followHeldLine(list) {
  const el = document.getElementById("t-heldline");
  if (!el) return;
  let show = false, count = 1;
  if (typeof termTask !== "undefined" && termTask && !isGuest() && Array.isArray(list)) {
    const t = list.find(x => x && sameCard(x.id, termTask.id));
    const a = t && t.supervised !== false && t.activity;
    if (a && a.held_peer && a.held_for === "line") { show = true; count = a.held_count; }
  }
  // A phone draws no notice box: the envelope on the bell nudges and carries the count. See js/phone-bell.js.
  if (typeof phoneToasts === "function" && phoneToasts()) {
    if (!el.hidden) { el.hidden = true; el.innerHTML = ""; }
    phoneHeld(show ? count : 0);
    return;
  }
  if (typeof phoneHeld === "function") phoneHeld(0);
  if (!show) { if (!el.hidden) { el.hidden = true; el.innerHTML = ""; } return; }
  const html = '<span class="hl-text">' + heldLineText(count) + "</span>" +
    '<span class="hl-menu"><button type="button" class="hl-item" data-act="let-through">Let it through</button>' +
    '<button type="button" class="hl-item" data-act="type-anyway" data-tip="types what is waiting now, even though ' +
    'atrium cannot tell what is on the line. use it after a restart, when Let it through refuses">Type anyway</button></span>';
  // Only the words move when the count does, so a menu the pointer is in is not rebuilt under it.
  const words = el.querySelector(".hl-text");
  if (!words) el.innerHTML = html;
  else if (words.innerHTML !== heldLineText(count)) words.innerHTML = heldLineText(count);
  el.hidden = false;
}

// "Let it through": clears the operator's line so the held messages go in. The line is copied to the clipboard first,
// in the click, because only a click may write it. If atrium cannot read the line exactly it stops there and a toast
// says so. The button keeps the mousedown from moving the terminal's focus.
let letThroughBusy = false;
async function letItThrough() {
  const t = typeof termTask !== "undefined" ? termTask : null;
  if (!t || letThroughBusy) return;
  letThroughBusy = true;
  try {
    const base = "/v1/tasks/" + encodeURIComponent(t.id);
    let s = null;
    try { s = await api(base + "/typing"); } catch (e) { toast("could not read your line", (e && e.message) || String(e)); return; }
    const line = s && s.line ? String(s.line) : "";
    let copied = false;
    if (line) {
      try { await navigator.clipboard.writeText(line); copied = true; } catch (e) {}
    }
    if (!line || !s.exact) {
      toast(copied ? "your text is on the clipboard" : "could not read your line",
        copied ? "atrium cannot be sure of the line, so it left it alone" : "nothing was cleared");
      return;
    }
    try {
      await api(base + "/let-through", { method: "POST", body: JSON.stringify({ line }) });
    } catch (e) {
      toast("could not let it through", (copied ? "your text is on the clipboard. " : "") + ((e && e.message) || String(e)));
    }
  } finally {
    letThroughBusy = false;
  }
}

// "Type anyway": types the held messages past the gate, for a line that cannot be read, and leaves the line alone. A
// dialog or a new-context cycle refuses it, and the toast carries the reason. See internal/daemon/forcesay.go.
async function typeAnyway() {
  const t = typeof termTask !== "undefined" ? termTask : null;
  if (!t || letThroughBusy) return;
  letThroughBusy = true;
  try {
    await api("/v1/tasks/" + encodeURIComponent(t.id) + "/type-anyway", { method: "POST", body: "{}" });
  } catch (e) {
    toast("could not type it", (e && e.message) || String(e));
  } finally {
    letThroughBusy = false;
  }
}

document.addEventListener("mousedown", e => {
  if (e.target && e.target.closest && e.target.closest("#t-heldline")) e.preventDefault();
});
document.addEventListener("click", e => {
  const b = e.target && e.target.closest && e.target.closest("#t-heldline [data-act=let-through]");
  if (b) { letItThrough(); return; }
  const a = e.target && e.target.closest && e.target.closest("#t-heldline [data-act=type-anyway]");
  if (a) typeAnyway();
});

// The menu opens by CSS on hover or focus, so it is fitted when either happens, once it is showing (js/popfit.js).
for (const ev of ["pointerover", "focusin"]) {
  document.addEventListener(ev, e => {
    const hl = e.target.closest && e.target.closest(".heldline");
    const menu = hl && hl.querySelector(".hl-menu");
    if (menu) requestAnimationFrame(() => popFly(menu));
  });
}
