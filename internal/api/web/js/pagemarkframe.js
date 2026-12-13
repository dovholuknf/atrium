// Inside an html preview's frame, sandboxed by the room's CSP: tells the preview page its scroll and answers what a
// mark covers, with the selector and text yqmAt and yqmHits in yqmark.js would read from a frame they could open.
(function () {
  if (window.parent === window) return;
  function scroll() {
    var s = document.scrollingElement || document.documentElement;
    return { x: s ? s.scrollLeft : 0, y: s ? s.scrollTop : 0 };
  }
  function selector(el) {
    var parts = [];
    while (el && el.nodeType === 1 && el.tagName !== "BODY" && el.tagName !== "HTML") {
      var s = el.tagName.toLowerCase();
      if (el.id) { parts.unshift("#" + CSS.escape(el.id)); break; }
      var same = Array.prototype.filter.call(el.parentNode.children, function (c) { return c.tagName === el.tagName; });
      if (same.length > 1) s += ":nth-of-type(" + (same.indexOf(el) + 1) + ")";
      parts.unshift(s);
      el = el.parentElement;
    }
    return parts.join(" > ") || "body";
  }
  function at(x, y) {
    var s = scroll(), el = document.elementFromPoint(x - s.x, y - s.y);
    if (!el) return { sel: "", text: "" };
    return { sel: selector(el), text: String(el.textContent || "").replace(/\s+/g, " ").trim().slice(0, 60) };
  }
  function hits(c) {
    var out = [], seen = {};
    var pts = [[0, 0], [-.6, 0], [.6, 0], [0, -.6], [0, .6], [-.45, -.45], [.45, -.45], [-.45, .45], [.45, .45]];
    pts.forEach(function (p) {
      var h = at(c.x + p[0] * c.rx, c.y + p[1] * c.ry);
      if (h.sel && !seen[h.sel]) { seen[h.sel] = 1; out.push(h); }
    });
    var real = out.filter(function (h) { return h.sel !== "body"; });
    return (real.length ? real : out).slice(0, 4);
  }
  function tell() {
    var s = scroll();
    parent.postMessage({ atrium: "mark-scroll", x: s.x, y: s.y }, "*");
  }
  addEventListener("scroll", tell, { passive: true });
  addEventListener("load", tell);
  tell();
  addEventListener("message", function (e) {
    var m = e.data;
    if (e.source !== parent || !m || m.atrium !== "mark-at") return;
    var out = { atrium: "mark-hits", id: m.id };
    if (m.kind === "arrow") { out.from = at(m.x1, m.y1); out.at = at(m.x2, m.y2); } else out.hits = hits(m);
    parent.postMessage(out, "*");
  });
})();
