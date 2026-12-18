// The helpers the board, the phone page, the walk and the read view share. Every page that loads one of their scripts
// loads this first: index.html, m/index.html, walk.html, read.html, share.html, and readview.js for pagemark.js.

// The single quote too, so a value is safe in either kind of quoted attribute.
function esc(s) {
  return String(s == null ? "" : s).replace(/[&<>"']/g,
    c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

// The body up to `cap` bytes and no further: a server that ignores a range, or a file with no known size, would otherwise
// be read whole before being cut. The read is cancelled past the cap. `over` says the body ran past it, `total` is the
// whole file's size as the headers tell it, and `cut` is either of those saying there was more than `bytes`.
async function readCapped(r, cap) {
  const range = /\/(\d+)$/.exec(r.headers.get("Content-Range") || "");
  const total = range ? Number(range[1]) : Number(r.headers.get("Content-Length")) || 0;
  const parts = [];
  let n = 0, over = false;
  if (r.body && r.body.getReader) {
    const reader = r.body.getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      parts.push(value);
      n += value.length;
      if (n > cap) { over = true; try { await reader.cancel(); } catch (e) {} break; }
    }
  } else {
    const all = new Uint8Array(await r.arrayBuffer());
    parts.push(all);
    n = all.length;
    over = n > cap;
  }
  const bytes = new Uint8Array(Math.min(n, cap));
  let at = 0;
  for (const c of parts) {
    if (at >= bytes.length) break;
    const take = Math.min(c.length, bytes.length - at);
    bytes.set(c.subarray(0, take), at);
    at += take;
  }
  return { bytes, over, total: Math.max(total, bytes.length), cut: over || total > bytes.length };
}
