// A cleared context leaves a line. The room writes OSC 7777;atrium-clear into the stream when `/clear` is typed (see
// `clearMarkOSC`, internal/daemon/screen.go). The OSC handler in openTerm pushes the visible page into scrollback, and
// this draws "context cleared" there.

const CL_QUIET = 300;

function clTime(at) {
  try { return new Date(at).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" }); } catch (e) { return ""; }
}

function clState(t) { return t._cl || (t._cl = { live: false, divs: [], timer: 0 }); }

function clDropAll(t) {
  const C = clState(t);
  for (const d of C.divs.slice()) {
    try { d.dec.dispose(); } catch (e) {}
    try { d.marker.dispose(); } catch (e) {}
  }
  C.divs = [];
}

// Per terminal, once it is built.
function clInit(t) {
  const C = clState(t);
  t.onWriteParsed(() => {
    if (C.live) return;
    clearTimeout(C.timer);
    C.timer = setTimeout(() => { C.live = true; }, CL_QUIET);
  });
  const reset = t.reset.bind(t);
  t.reset = () => {
    clDropAll(t);
    clearTimeout(C.timer);
    C.live = false;
    return reset();
  };
}

// The first row of the new screen, now that the page above it has been kept.
function clMark(t) {
  const b = t.buffer.active;
  if (b.type !== "normal") return;
  const C = clState(t);
  const marker = t.registerMarker(-b.cursorY);
  if (!marker) return;
  if (C.divs.some(d => !d.marker.isDisposed && d.marker.line === marker.line)) { marker.dispose(); return; }
  const label = C.live ? "context cleared · " + clTime(Date.now()) : "context cleared";
  let dec;
  try { dec = t.registerDecoration({ marker, x: 0, width: t.cols, height: 1 }); } catch (e) {}
  if (!dec) { marker.dispose(); return; }
  dec.onRender(el => {
    el.classList.add("atrium-clearline");
    el.style.width = "100%";
    el.dataset.label = label;
  });
  const d = { marker, dec };
  C.divs.push(d);
  marker.onDispose(() => { C.divs = C.divs.filter(x => x !== d); });
}
