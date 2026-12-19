// ── clicking a path in the terminal ─────────────────────
//
// A path that scrolled past is a path you retype. The terminal knows where it
// is and the daemon knows what the card's directory holds, so between them a
// filename can be a link, and clicking it opens the file.
//
// THE HARD PART IS NOT UNDERLINING EVERYTHING. A terminal is full of things
// shaped like a filename and not one: `v2.1.263`, `zrok.io`, `foo.bar()`,
// `Opus 5`. Every rule that separates them by looking is wrong somewhere, and
// wrong here means a page of noise with a line under half the words.
//
// So nothing here decides. It finds candidates and asks `files/probe`, which
// answers which of them exist inside the card, and the rule becomes "it is a
// link if it is a file". The answer is CACHED PER CARD, hit and miss alike,
// because the same word turns up on a hundred lines and the point of asking
// is that it is asked once.
//
// Where a click goes is the other half, and it is not `files/open`. That
// starts an editor ON THE DAEMON'S MACHINE, which over a share is a window on
// a screen nobody is sitting in front of. These open atrium's own viewer,
// which opens where the click happened, and that is the whole reason the
// board is worth using from another machine.

// What the daemon has already answered, for one card. A hit is kept for the
// card's life, by token. A miss is kept by token AND THE TEXT OF ITS ROW: `the` is
// not a file and is not asked about again however the pointer moves, and output
// elsewhere in the terminal (a spinner redrawing one row) touches no other row's
// answer. A path hovered before the agent wrote it (a summary, an attachment named
// in a table) becomes a link once its row's text changes, because the row is then a
// new key and is asked again. No clock: a timer re-asked every row on every sweep,
// which was the storm.
const probeCache = new Map();

// How many cards keep their answers. A room with many cards answers a probe in seconds, so a switch back reuses them.
const probeCards = 16;

// More misses than this and the cache starts over, so a long session cannot grow it without bound.
const probeMissCap = 20000;

// The cache for a card, by bare id, kept across a switch to another card and back. The oldest card is dropped.
function probeKnown(id) {
  const key = bareId(id);
  const known = probeCache.get(key) || new Map();
  probeCache.delete(key);
  probeCache.set(key, known);
  if (probeCache.size > probeCards) probeCache.delete(probeCache.keys().next().value);
  return known;
}

// Asks in flight, so a second hover on a row before the first answer lands waits for it instead of asking again.
const probePending = new Map();

// The key a miss is stored under. NUL cannot be in a row's text or a token.
function probeMissKey(tok, row) { return "\u0000" + row + "\u0000" + tok; }

// Whether `tok` on the row `row` has an answer worth using: a hit, or a miss for this very row text.
function probeFresh(known, tok, row) {
  return known.has(tok) || known.has(probeMissKey(tok, row));
}

// The hit for `tok`, or null for a miss or nothing.
function probeHit(known, tok) {
  return known.get(tok) || null;
}

// The daemon's own bound, repeated here so a wide line is cut before it is
// sent rather than silently truncated on arrival.
const probeBatch = 64;

// How far a logical line may be chased across wrapped rows. A path is a
// reason to join rows together; a screenful of unbroken output is not.
const probeWrapRows = 64;

function useFileLinks(t, task) {
  if (!task || !task.worktree) return;
  const id = task.id;
  try {
    t.registerLinkProvider({
      provideLinks: (y, done) => flagOn("pathlinks") ? provideFileLinks(t, id, y, done) : done(undefined)
    });
  } catch (e) {
    // Not worth a word to the operator. What they lose is an underline.
    console.warn("path links would not register:", e);
  }
}

// Every path on one row, once the daemon has agreed they are paths.
//
// xterm asks per row and asks on hover, which is what makes a batch the right
// shape: the answer for the whole row is fetched in one request the first time
// the pointer crosses it, and never again.
async function provideFileLinks(t, id, y, done) {
  // By bare id: a room flip respells the card in place and this provider keeps the old spelling.
  if (!termTask || bareId(termTask.id) !== bareId(id)) { done(undefined); return; }
  id = termTask.id;
  const line = logicalLine(t, y);
  if (!line) { done(undefined); return; }

  const known = probeKnown(id);
  const spans = [], ask = [];
  const add = c => {
    const start = cellAt(line, c.start), end = cellAt(line, c.end - 1);
    // Only this row: a joined line can be thousands of characters.
    if (y < start.y || y > end.y) return;
    const cut = folderTail(c);
    const tail = cut && { start: cellAt(line, c.start + cut), end };
    spans.push({ token: c.token, folder: c.folder, range: { start, end }, tail });
    if (!probeFresh(known, c.token, line.text) && !ask.includes(c.token)) ask.push(c.token);
  };
  for (const c of fileCandidates(line.text)) {
    // Folders first: xterm takes the first link under the pointer, so a folder's own words open the folder.
    folderParts(c).forEach(add);
    add(c);
  }
  const pendKey = tok => probeMissKey(id + "\u0000" + tok, line.text);
  const fresh = ask.filter(tok => !probePending.has(pendKey(tok)));
  if (fresh.length) {
    const p = askProbe(id, fresh, line.text).finally(() => fresh.forEach(tok => probePending.delete(pendKey(tok))));
    fresh.forEach(tok => probePending.set(pendKey(tok), p));
  }
  if (ask.length) await Promise.all(ask.map(tok => probePending.get(pendKey(tok))));
  if (!termTask || bareId(termTask.id) !== bareId(id)) { done(undefined); return; }

  const links = [];
  let folderLinked = false;
  for (const s of spans) {
    const hit = probeHit(probeKnown(id), s.token);
    // Only what the room will open is underlined. Anything else stays plain text.
    // A directory underlines only its own name, as the folders above it do. A file underlines the whole path unless a
    // folder of it is a link: xterm drops a link overlapping an earlier one, and a sideways move reuses that answer.
    if (hit) links.push(fileLink(id, (hit.dir || folderLinked) && s.tail || s.range, hit));
    else if (!s.folder && docLinkPath(s.token)) links.push(docLink(s.range, s.token));
    folderLinked = !!s.folder && (folderLinked || !!hit);
  }
  done(links.length ? links : undefined);
}

// A path found in a folder the session works in, which the board may not open. Said once per card and path.
const heldTold = new Set();
function tellHeld(id, h) {
  const key = id + "\u0000" + h.path;
  if (heldTold.has(key)) return;
  heldTold.add(key);
  console.info("[atrium link]", { path: h.path, cwd: termTask && termTask.worktree, found: h.folder, result: "held: folder is not an open path" });
}

// Asks the daemon, and remembers both answers.
//
// A failure is silent and cached as nothing, so the terminal behaves exactly
// as it did before any of this existed. A decoration that cannot be drawn is
// not something to interrupt somebody about.
// Asks made within PROBE_WAIT_MS of each other for one card go out as one request.
const PROBE_WAIT_MS = 60;
const probeQueue = new Map();
function askProbe(id, paths, row) {
  let q = probeQueue.get(id);
  if (!q) {
    q = { items: [] };
    q.p = new Promise(r => setTimeout(r, PROBE_WAIT_MS)).then(() => { probeQueue.delete(id); return sendProbe(id, q.items); });
    probeQueue.set(id, q);
  }
  paths.forEach(path => q.items.push({ path, row }));
  return q.p;
}

async function sendProbe(id, items) {
  // Every path, a request at a time: the room answers for the first probeBatch of a request and no more, and a
  // path left out here is not cached, so it would wait for a second hover.
  const found = [], asked = new Set();
  const paths = [...new Set(items.map(i => i.path))];
  for (let i = 0; i < paths.length; i += probeBatch) {
    const batch = paths.slice(i, i + probeBatch);
    try {
      const r = await api(`/v1/tasks/${id}/files/probe`, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ paths: batch })
      });
      found.push(...(r.found || []));
      for (const h of r.held || []) tellHeld(id, h);
      batch.forEach(p => asked.add(p));
    } catch (e) {
      break;
    }
  }
  const hits = new Map(found.map(h => [h.path, h]));
  const known = probeKnown(id);
  // EVERY path asked about is written down, not just the ones that came back.
  // Remembering only the hits means every word that is not a file is asked
  // about again on the next hover, which is most of the words.
  if (known.size > probeMissCap) known.clear();
  for (const { path, row } of items) {
    if (!asked.has(path)) continue;
    if (hits.has(path)) known.set(path, hits.get(path));
    else known.set(probeMissKey(path, row), true);
  }
}

// One line per click for devtools: what was clicked, where the room found it and what the click did.
function linkLog(tok, hit, result) {
  console.info("[atrium link]", { path: tok, cwd: termTask && termTask.worktree, found: hit ? hit.rel : null,
    outsideCard: !!(hit && hit.outside), result });
}

// One link, with somewhere to go.
function fileLink(id, range, hit) {
  return {
    range,
    text: hit.rel,
    activate: (ev) => {
      // Left button only: xterm activates for any button, and a right click is the browser's menu, where copy lives.
      if (ev && ev.button) return;
      // A drag that selected text ends in a click, and was a copy. The terminal keeps its own selection.
      if (term && term.hasSelection && term.hasSelection()) return;
      ev.preventDefault();
      linkTipHide();
      hideTip();
      linkLog(hit.path, hit, hit.dir ? "directory in the drawer" : viewAtOnce(hit.rel) ? "viewer tab" : "menu");
      if (hit.dir) openFromTerminal(id, hit);
      else if (viewAtOnce(hit.rel)) openFileTabFor(id, hit.rel);
      else fileLinkMenu(ev, id, hit);
    }
  };
}

// `/d/<slug>` and `/d/<slug>@<n>`, a published document. The hub serves it rendered, so it is never a path of the card.
function docLinkPath(tok) {
  return /^\/d\/[a-z0-9-]{1,60}(@[1-9][0-9]*)?$/.test(tok) ? tok : "";
}

function docLink(range, tok) {
  return {
    range,
    text: tok,
    activate: (ev) => {
      if (ev && ev.button) return;
      if (term && term.hasSelection && term.hasSelection()) return;
      ev.preventDefault();
      openLinkReused(location.origin + tok);
    }
  };
}

function linkTipShow(ev, key, text) {
  const same = linkTip.path === key;
  clearTimeout(linkTip.timer);
  linkTip.timer = 0;
  // The same path again inside the grace is a repaint, not the pointer moving.
  if (same && tipEl.classList.contains("on") && tipEl.textContent === linkTip.text) return;
  // A different path replaces the old tip at once.
  if (!same) hideTip();
  linkTip.path = key;
  linkTip.text = text;
  tipSoon(() => placeTip(pointerAnchor(ev), text));
}

// THE TIP OUTLIVES A REPAINT OF ITS ROW.
//
// xterm drops the link under the pointer whenever its row is redrawn, which
// fires `leave`, and asks for it again, which fires `hover`. Hiding on `leave`
// and showing after the hover delay made the tip vanish and come back every
// time output touched the row. So `leave` waits a beat, and a `hover` on the
// same path inside it cancels the hide. Other tooltips are untouched.
const linkTipGrace = 150;
const linkTip = { path: "", text: "", timer: 0 };

function linkTipLeave() {
  clearTimeout(linkTip.timer);
  linkTip.timer = setTimeout(linkTipHide, linkTipGrace);
}

// Hides now, and forgets the path so the next hover starts from nothing.
function linkTipHide() {
  clearTimeout(linkTip.timer);
  linkTip.timer = 0;
  // Only if the tip is still ours: a scroll or a click may have hidden it and
  // something else may have been put up since.
  if (linkTip.path && (!tipEl.classList.contains("on") || tipEl.textContent === linkTip.text)) hideTip();
  linkTip.path = "";
  linkTip.text = "";
}

// The pointer leaving the terminal is leaving, not a repaint.
document.getElementById("t-screen").addEventListener("mouseleave", linkTipHide);

// A file the editor cannot show, judged by its name: the probe does not say what is inside. Images are what the
// view route streams as an image, and the rest are formats that are bytes, not text.
const binaryExt = /\.(png|jpe?g|gif|webp|bmp|ico|tiff?|avif|heic|pdf|zip|gz|tgz|bz2|xz|7z|rar|tar|exe|dll|so|dylib|bin|o|a|class|jar|wasm|mp3|mp4|m4a|wav|ogg|mov|avi|mkv|webm|woff2?|ttf|otf|eot|docx?|xlsx?|pptx?|db|sqlite3?)$/i;
function notEditable(rel) { return binaryExt.test(rel || ""); }

// What a click opens in the viewer without asking: an SVG is text, but it is read as a picture.
function viewAtOnce(rel) { return notEditable(rel) || /\.svg$/i.test(rel || ""); }

// A clicked file asks where it should open.
//
//   open rendered / open in a tab   atrium's viewer, in a new browser tab, streamed from the room that holds the
//                                   card. First and always offered. Markdown is rendered there. HTML is offered
//                                   both ways: drawn in a sandboxed frame, and as its source.
//   in atrium's editor              here, in this browser, in the drawer. Not for a binary.
//   open in your editor             `files/open`, which runs the operator's `editor_command` on the machine the
//                                   file is on. Offered ONLY when that is this browser's machine and the room has
//                                   one set (`fileOpensHere`). There is no default.
//
// The room's own setting decides, not the board's: a card on the hub's own room is opened by that room's command.
async function fileLinkMenu(ev, id, hit) {
  const at = { clientX: ev && ev.clientX || 0, clientY: ev && ev.clientY || 0 };
  const where = (termTask && termTask.id === id && termTask.room) || "";
  let cmd = "";
  try {
    const s = await api("/v1/settings", where ? { headers: { "X-Atrium-Room": where } } : undefined);
    cmd = (s && s.editor_command) || "";
  } catch (e) {
    cmd = (typeof pastePrefs !== "undefined" && pastePrefs && pastePrefs.editor_command) || "";
  }
  if (!termTask || termTask.id !== id) return;
  const md = !hit.dir && /\.(md|markdown)$/i.test(hit.rel);
  const html = !hit.dir && /\.html?$/i.test(hit.rel);
  const items = [{ label: md ? "open rendered" : html ? "open raw in a tab" : "open in a tab", out: true,
    act: () => openFileTabFor(id, hit.rel) }];
  if (html) {
    items.unshift({ label: "open rendered", out: true, act: () => openFileTabFor(id, hit.rel, true),
      tip: "drawn in a sandbox: no script runs and nothing outside the file loads" });
  }
  if (!notEditable(hit.rel) && !hit.outside) items.push({ label: "open in atrium's editor", act: () => openFromTerminal(id, hit) });
  if (cmd && !hit.outside && fileOpensHere(id, location.hostname, typeof hubRooms === "undefined" ? [] : hubRooms)) {
    items.push({
      label: "open in your editor",
      act: () => openOnDaemon(id, hit.rel)
    });
  }
  const typed = String(hit.path || "");
  if (typed && !/^([A-Za-z]:[\\/]|[\\/]|~)/.test(typed)) {
    const full = hit.outside ? hit.rel : String((termTask && termTask.worktree) || "").replace(/[\\/]+$/, "") + "/" + hit.rel;
    items.push({ label: "copy full path", act: () => {
      if (navigator.clipboard) navigator.clipboard.writeText(full).catch(() => {});
      toast("full path copied", full);
    } });
  }
  showMenu(at, items);
}

// Where a clicked path opens, WHICH IS HERE.
//
// `files/open` is deliberately not reachable from this. It runs a command on
// the daemon's machine, so over a share it opens a window beside the agent
// and not beside the person who clicked. The text editor in this page and the
// file browser in this pane are the two things that open where you are.
function openFromTerminal(id, hit) {
  if (!termTask || termTask.id !== id) return;
  // THE DRAWER FIRST, for a file as well as for a directory.
  //
  // The editor is a panel INSIDE the drawer, so opening it while the drawer
  // was hidden put the file on screen nowhere: it was read, the box was
  // filled in, and nothing appeared. It stayed invisible until something else
  // opened the drawer, and then a file clicked minutes earlier turned up. So
  // the click read as doing nothing and the next click read as opening the
  // wrong file.
  // Remember whether the drawer was already up. Closing the editor puts back
  // what was on screen before the click, which for a drawer this opened means
  // closing it too. See `closeEditor`.
  const wasOpen = !document.getElementById("t-files-panel").hidden;
  setTermFiles(true);
  if (hit.dir) {
    loadFiles(hit.rel, termFilesCtx());
    return;
  }
  termFilesAuto = !wasOpen;
  // The directory the file is in, drawn behind the editor. Closing the editor
  // then leaves the drawer somewhere related to what was clicked, rather than
  // wherever it happened to be last.
  const cut = hit.rel.lastIndexOf("/");
  loadFiles(cut > 0 ? hit.rel.slice(0, cut) : "", termFilesCtx());
  openEditor(id, hit.rel);
}

// placeTip measures whatever it is explaining, and a link has nothing to
// measure: the terminal is drawn on a canvas, so there is no element under the
// underline. The pointer stands in for one.
function pointerAnchor(ev) {
  const x = ev.clientX, y = ev.clientY;
  return {
    getBoundingClientRect: () => ({
      left: x, right: x, top: y - 8, bottom: y + 8, width: 0, height: 16
    })
  };
}

// One logical line, joined back together across the rows it wrapped onto.
//
// A long path is exactly the thing that wraps, and half of one probes as
// nothing. Rows are recorded with the offset each starts at, so a position in
// the joined text can be turned back into a cell.
//
// `translateToString(false)` is asked for without trimming ON PURPOSE: it pads
// every row out to the terminal's width, so an offset in the joined text maps
// to a column by arithmetic, and a token continued on the next row is joined
// with nothing between it.
function logicalLine(t, y) {
  const buf = t.buffer.active;
  let top = y;
  for (let n = 0; n < probeWrapRows && top > 1; n++) {
    const l = buf.getLine(top - 1);
    if (!l || !l.isWrapped) break;
    top--;
  }
  const rows = [];
  let text = "";
  for (let at = top; at < top + probeWrapRows; at++) {
    const l = buf.getLine(at - 1);
    if (!l) break;
    if (at !== top && !l.isWrapped) break;
    const s = l.translateToString(false);
    rows.push({ y: at, at: text.length, len: s.length });
    text += s;
  }
  return rows.length ? { rows, text } : null;
}

// An offset in the joined text, as the cell it is in. xterm counts columns
// from one and both ends of a range are inclusive.
function cellAt(line, off) {
  for (const r of line.rows) {
    if (off < r.at + r.len) return { x: off - r.at + 1, y: r.y };
  }
  const last = line.rows[line.rows.length - 1];
  return { x: Math.max(1, last.len), y: last.y };
}

// Every word on a line that is worth asking the daemon about.
//
// Tokens are cut at whitespace and at the brackets and quotes that wrap a path
// in prose, in a shell line or in a stack trace. What survives is TRIMMED
// rather than rejected, because the characters around a path are not part of
// it: `"internal/api/api.go",` is a path with three characters of punctuation
// stuck to it, and probing it whole finds nothing.
function fileCandidates(text) {
  const out = [];
  // The curly quotes and the box-drawing bar are cut at too: a reply's prose and a table both wrap a path in them,
  // and Claude Code draws a code span with the backticks gone, so what is left to cut at is whatever styled it.
  const re = /[^\s"'`()\[\]{}<>,;|‘’“”│]+/g;
  let m;
  while ((m = re.exec(text))) {
    const lead = (m[0].match(/^[('"`\[{<*]+/) || [""])[0].length;
    const text = trimCandidate(m[0].slice(lead));
    // A `file://` URL is the path it names, underlined whole.
    const token = fileURLPath(text) || text;
    if (!token || !worthProbing(token)) continue;
    out.push(token === text ? { token, start: m.index + lead, end: m.index + lead + token.length }
      : { token, text, start: m.index + lead, end: m.index + lead + text.length });
  }
  return out;
}

// The path in `file:///D:/a%20b/x.html` or `file:///home/x`, decoded. "" for anything else.
function fileURLPath(tok) {
  const m = /^file:\/\/(?:localhost)?(\/[^?#]*)$/i.exec(tok);
  if (!m) return "";
  let p = m[1];
  try { p = decodeURIComponent(p); } catch (e) {}
  return /^\/[A-Za-z]:\//.test(p) ? p.slice(1) : p;
}

// The folders an absolute path sits in, each as a candidate over its own name only, so the rest of the path stays the
// path's. The room judges each one like any other token, so a folder outside the allowed places is not a link.
function folderParts(c) {
  const tok = c.token;
  if (c.text || !/^([A-Za-z]:[\\/]|\/)/.test(tok)) return [];
  const out = [];
  let from = tok.indexOf(":") === 1 ? 3 : 1;
  for (let i = from; i < tok.length; i++) {
    if (tok[i] !== "/" && tok[i] !== "\\") continue;
    if (i > from) out.push({ token: tok.slice(0, i), start: c.start + from, end: c.start + i, folder: true });
    from = i + 1;
  }
  return out;
}

// Where the last name of an absolute path starts, as an offset in its token. 0 for a folder part, a relative path or
// a path ending in a separator.
function folderTail(c) {
  const tok = c.token;
  if (c.folder || c.text || !/^([A-Za-z]:[\\/]|\/)/.test(tok)) return 0;
  const i = Math.max(tok.lastIndexOf("/"), tok.lastIndexOf("\\"));
  return i + 1 < tok.length && i >= (tok.indexOf(":") === 1 ? 2 : 0) ? i + 1 : 0;
}

// The punctuation stuck to the end of a path, taken off.
function trimCandidate(tok) {
  // `*` is markdown bold or italics closing over the path, `**path**`.
  tok = tok.replace(/[)'"`\]}>*]+$/, "");
  // `internal/api/api.go:248:1`, which is how a compiler, a vet run and a test
  // failure all say where they are. The line number is not part of the name,
  // and leaving it on means none of those ever link.
  //
  // The TRAILING COLON is matched here rather than left to the sentence
  // punctuation below, because the two cannot be applied in the other order:
  // `api.go:248:1:` ends in a colon, so stripping punctuation first leaves
  // `api.go:248:1` and the line number is then past its last chance to go.
  tok = tok.replace(/:\d+(:\d+)?:?$/, "");
  // Sentence punctuation last, since a full stop can follow a line number.
  return tok.replace(/[.,:;!?]+$/, "");
}

// A cheap refusal before the daemon is asked. NOT a judgement about what looks
// like a path: that is the daemon's job and the reason it has one. This only
// drops what could not be a file in this card under any reading, so that a
// line of English costs one small request instead of one per word.
function worthProbing(tok) {
  if (tok.length < 2 || tok.length > 512) return false;
  // A flag.
  if (tok[0] === "-") return false;
  // A URL. Its host resembles a filename and is not one, which is most of
  // what this endpoint exists to refuse, but there is no need to ask.
  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(tok)) return false;
  // A version, a duration, a hash, a count. Nothing to open.
  if (!/[a-zA-Z_]/.test(tok)) return false;
  // Characters a path cannot hold on either platform.
  if (/[*?<>|]/.test(tok)) return false;
  return true;
}
// ── finding something in the scrollback ─────────────────────────────────────
//
// xterm's own search addon rather than anything written here. It walks the
// terminal BUFFER, which is the only place the text exists: the WebGL renderer
// draws to a canvas, so nothing on screen is in the DOM and the browser's
// ctrl-f has nothing to match. Decorations paint every other hit down the
// scrollbar, which is what makes "17 of 240" mean something.
let termSearch = null;
let findCase = false, findRe = false;
let findWho = "all", findWhoHits = [], findWhoAt = -1;

function useSearch(t) {
  termSearch = null;
  // Loudly, because everything downstream of this degrades to "finds nothing"
  // rather than to an error. The vendored bundle sets `self.SearchAddon`, so
  // an undefined global means the script tag did not load, which is a 404 or a
  // build that dropped the file, not a search problem.
  if (typeof SearchAddon === "undefined") {
    console.error("the search addon did not load. /vendor/xterm-addon-search.js " +
      "defines SearchAddon and nothing did. ctrl-f will find nothing.");
    return;
  }
  try {
    termSearch = new SearchAddon.SearchAddon();
    t.loadAddon(termSearch);
    // The count comes back on an event rather than from the call, because the
    // addon searches lazily and a buffer of two hundred thousand lines is not
    // walked before it has to be.
    if (termSearch.onDidChangeResults) {
      termSearch.onDidChangeResults(r => paintFindCount(r));
    }
  } catch (e) {
    console.warn("the search addon would not load:", e);
    termSearch = null;
  }
}

// ── a URL in the output, clickable ──────────────────────
//
// The board prints its own address at people and they could not click it. Over
// a share the address is the one thing you most want out of the terminal and
// the least want to retype, so it was copied by eye into a bar.
//
// xterm's own addon rather than a fourth matcher here. Its regular expression
// is the one part of this nobody should be writing twice, and the file-path
// provider beside it is deliberately the opposite kind of thing: that one asks
// the daemon because looking cannot tell a filename from a version string,
// while a URL announces itself with a scheme and needs no permission to
// recognise.
//
// REGISTERED FIRST, which is the contract between the two. xterm collects
// every provider's answer for a row and then throws away links that overlap
// something an EARLIER provider claimed, so registration order decides who
// owns a run of text both matched. Reversing it lets the path matcher claim
// the inside of a URL, and the failure is a link that opens the wrong thing
// rather than a link that is missing.
// The URL under the pointer, set by the addon's hover and leave. A canvas has no anchor, so this is the only way to know.
let termHoverURL = "";

// xterm activates a link on mouse up of ANY button, so a right click or the end of a drag-select opened it.
let termDownAt = null;
document.getElementById("t-screen").addEventListener("mousedown", e => { termDownAt = { x: e.clientX, y: e.clientY }; }, true);
function plainLinkClick(ev, t) {
  if (ev.button !== 0) return false;
  if (t.hasSelection()) return false;
  return !termDownAt || Math.abs(ev.clientX - termDownAt.x) < 4 && Math.abs(ev.clientY - termDownAt.y) < 4;
}

function useWebLinks(t) {
  // Loudly, for the same reason the search addon is: what a missing bundle
  // looks like is a URL that is simply not a link, which is also what this
  // feature looked like before it existed. One sentence tells the two apart.
  if (typeof WebLinksAddon === "undefined") {
    console.error("the web links addon did not load. /vendor/xterm-addon-web-links.js " +
      "defines WebLinksAddon and nothing did. URLs in the terminal will not be clickable.");
    return;
  }
  try {
    t.loadAddon(new WebLinksAddon.WebLinksAddon((ev, uri) => { if (plainLinkClick(ev, t)) openTermURL(ev, uri); }, {
      hover: (ev, text) => { termHoverURL = text; },
      leave: () => { termHoverURL = ""; },
    }));
  } catch (e) {
    console.warn("the web links addon would not load:", e);
  }
}

// A URL a program broke with a newline of its own at the edge of the terminal. xterm joins only rows the terminal wrapped
// itself, so the web links addon sees the first half of such a URL and a click opens a truncated address. A row that
// runs to the last column and is followed by a row that did not wrap from it is read as one URL.
function useHardWrapLinks(t) {
  try {
    t.registerLinkProvider({ provideLinks: (y, done) => done(hardWrapLinks(t, y)) });
  } catch (e) {
    console.warn("wrapped url links would not register:", e);
  }
}

function hardWrapLinks(t, y) {
  const buf = t.buffer.active;
  const text = r => { const l = buf.getLine(r - 1); return l ? l.translateToString(true) : null; };
  const full = r => { const x = text(r); return x !== null && x.length >= t.cols - 1 && !/\s$/.test(x); };
  const joins = r => { const n = buf.getLine(r); return !!n && !n.isWrapped && /^\S/.test(n.translateToString(true)); };
  let first = y;
  while (first > 1 && full(first - 1) && joins(first - 1) && !buf.getLine(first - 1).isWrapped) first--;
  const rows = [], lens = [];
  for (let r = first; r <= buf.length; r++) {
    const x = text(r);
    rows.push(x); lens.push(x.length);
    if (!(full(r) && joins(r) && r < first + probeWrapRows)) break;
  }
  if (rows.length < 2) return undefined;
  const all = rows.join("");
  const at = off => {
    for (let i = 0, base = 0; i < rows.length; i++, base += lens[i - 1]) {
      if (off < base + lens[i]) return { x: off - base + 1, y: first + i };
    }
    return { x: lens[lens.length - 1], y: first + rows.length - 1 };
  };
  const out = [];
  for (const m of all.matchAll(/https?:\/\/[^\s<>"'`]+/g)) {
    const uri = m[0].replace(/[.,;:!?)\]]+$/, "");
    const start = at(m.index), end = at(m.index + uri.length - 1);
    if (start.y === end.y || y < start.y || y > end.y) continue;
    out.push({
      range: { start, end }, text: uri,
      activate: (ev, u) => { if (plainLinkClick(ev, t)) openTermURL(ev, u); },
      hover: (ev, u) => { termHoverURL = u; }, leave: () => { termHoverURL = ""; },
    });
  }
  return out.length ? out : undefined;
}

// A URL opens in a new tab, and that is all it does.
//
// NOT atrium's file viewer, which is where a clicked PATH goes. A URL is not a
// file in the card and the daemon has no business being asked about it.
//
// It is opened by `openLinkReused`, which reuses one tab per pull request
// rather than opening a new one per click.
function openTermURL(ev, uri) {
  ev.preventDefault();
  if (openAtriumLink(uri)) return;
  const here = boardLinkHere(uri);
  if (here && !termOnly() && here.pathname === "/" && here.hash.length > 1) { location.hash = here.hash; return; }
  openLinkReused(here ? here.href : uri);
}

// A URL that names this board under another spelling (localhost, 127.0.0.1, [::1] on this port, or the host the
// board is open on), as the same path, query and hash on `location.origin`. null for any other URL.
function boardLinkHere(url) {
  let u;
  try { u = new URL(url); } catch (e) { return null; }
  if (u.protocol !== "http:" && u.protocol !== "https:") return null;
  const loop = h => h === "127.0.0.1" || h === "localhost" || h === "[::1]";
  const mine = u.host === location.host || (loop(u.hostname) && u.port === location.port);
  if (!mine) return null;
  return new URL(u.pathname + u.search + u.hash, location.origin);
}

// ── a link to this board stays in the board ──────────────────────────────
//
// `http://127.0.0.1:7778/#term=<id>` printed in a terminal is an address of atrium's own, and `window.open` on it
// lands in an ordinary browser tab beside the installed app window the board runs in. So a URL on this board's
// origin that names a card is routed through the one handler every alert click already uses, `landOnAlert`, and
// no window is opened. A popped-out terminal hands it to the main board over the solo channel instead.

// Whether `u` (a URL) is served by the same board: this origin, or the same port on another loopback spelling.
function sameBoardOrigin(u) {
  return u.origin === location.origin || !!boardLinkHere(u.href);
}

// What card a board URL names: `{ id }` for `#term=<id>`, `{ path }` for a card's readable address, else null.
function atriumLinkRoute(url) {
  let u;
  try { u = new URL(url); } catch (e) { return null; }
  if (u.protocol !== "http:" && u.protocol !== "https:") return null;
  if (!sameBoardOrigin(u)) return null;
  if (/^#term=./.test(u.hash)) {
    try { return { id: decodeURIComponent(u.hash.slice("#term=".length)) }; } catch (e) { return null; }
  }
  const s = cardUrlShape(u.pathname);
  if (s && s.kind !== "room") return { path: cardUrlLookupPath(s) };
  return null;
}

// How long a popped-out window waits for a main board to say it took the link, before opening one itself.
const atriumLinkWaitMs = 600;

// Routes a board link in place. True when it was taken (or is being), false for anything the caller should open
// as an ordinary link.
function openAtriumLink(url) {
  const wl = typeof walkLinkOf === "function" ? walkLinkOf(url) : null;
  if (wl) { walkLinkOpen(wl.id, wl.dir); return true; }
  const r = atriumLinkRoute(url);
  if (!r) return false;
  if (termOnly()) {
    if (!soloBus) return false;
    const ask = r.id ? Promise.resolve(r.id) : api(r.path).then(t => t.id).catch(() => "");
    ask.then(id => {
      if (!id) { openLinkReused(url); return; }
      let taken = false;
      const on = e => { if ((e.data || {}).type === "landed" && sameCard(e.data.taskFor, id)) taken = true; };
      soloBus.addEventListener("message", on);
      soloBus.postMessage({ type: "land", taskFor: id, goTo: "", key: "", ack: true });
      try { if (window.opener && !window.opener.closed) window.opener.focus(); } catch (e) {}
      setTimeout(() => {
        soloBus.removeEventListener("message", on);
        // No main board answered: open one, which lands on the card (`landFromURL`).
        if (!taken) openLinkReused(location.origin + "/?land=" + encodeURIComponent(id));
      }, atriumLinkWaitMs);
    });
    return true;
  }
  if (r.id) landOnAlert(r.id, "", "");
  else api(r.path).then(t => landOnAlert(t.id, "", ""), () => openLinkReused(url));
  return true;
}

// ── a link clicked outside the browser ───────────────────────────────────
//
// With the board installed as an app (manifest.webmanifest: `handle_links: preferred`, `launch_handler` focus-existing),
// a `http://127.0.0.1:7778/#term=<id>` clicked in another program is handed to the running app window instead of a new
// tab. The browser does not navigate that window, it delivers the URL through `launchQueue`. It goes through
// `openAtriumLink`, the same route a link printed in a terminal takes, so there is one router. No `launchQueue` (any
// other browser, or the board in a tab) and nothing here runs.
function captureLaunchLinks() {
  if (!window.launchQueue || typeof window.launchQueue.setConsumer !== "function") return;
  let first = true;
  window.launchQueue.setConsumer(p => {
    const url = p && p.targetURL;
    const fresh = first;
    first = false;
    if (!url) return;
    // A cold launch on a link already loaded it: the page booted on that hash, and landing again would double it.
    if (fresh && url === location.href) return;
    openAtriumLink(url);
  });
}
captureLaunchLinks();

// The name of the window a link opens into. One per pull request for
// github.com/<org>/<repo>/pull/<n> and anything under it, so a walk that clicks
// a deep link per finding keeps one tab. Anything else is one per origin plus
// path, with no query and no hash. "" for a URL that is not http or https.
function linkWindowName(url) {
  let u;
  try { u = new URL(url); } catch (e) { return ""; }
  if (u.protocol !== "http:" && u.protocol !== "https:") return "";
  const host = u.host.toLowerCase();
  const pr = u.pathname.match(/^\/([^/]+)\/([^/]+)\/pull\/(\d+)(?:\/|$)/);
  if (host === "github.com" && pr) return "atrium-link-" + host + "/" + pr[1] + "/" + pr[2] + "/pull/" + pr[3];
  return "atrium-link-" + host + u.pathname;
}

// Opens a link into its named window and brings that window forward. Called by
// the terminal's links and by the review walk's `o` and `C`.
//
// `window.open(url, name)` and not `rel=noopener`: Chrome ignores the name and
// opens a new tab whenever noopener is set. The opener is cut by hand instead,
// at once, so the page cannot reach back into the board.
//
// The referrer is withheld by the page's `<meta name="referrer">` in
// index.html and not here. The old `rel=noreferrer` did it, because a published
// board's address is not something to hand to whatever an agent printed a link
// to, but `noreferrer` implies `noopener` and so brings the new tab back, and
// `window.open` has no per-call referrer option that avoids it.
//
// A popup blocker makes `window.open` return null. That is not an error here.
function openLinkReused(url) {
  const name = linkWindowName(url);
  if (!name) return null;
  let w = null;
  try { w = window.open(url, name); } catch (e) { return null; }
  if (!w) return null;
  try { w.opener = null; } catch (e) {}
  try { w.focus(); } catch (e) {}
  return w;
}

// ── the "not replayed here" notice's two actions ─────────
//
// An attach that held pre-restart history back starts with a grey line whose
// `open` and `load` are OSC 8 links with an `atrium:` scheme (`carryLinkNotice`
// in internal/daemon/carryover.go). Each carries a nonce this page made up for
// the socket and sent as `?link=`. A program can print an `atrium:` link too,
// but it never sees the nonce, so its link is dropped at parse time and does
// nothing if clicked.

// This socket's nonce, or "" when the pane attached to something with no
// history to offer (a shell).
let carryNonce = "";
// The card whose next attach asks for all of it, once.
let carryAllNext = "";
// The load in flight: the spinner, and the timer that gives up on it.
let carryLoading = null;

function newCarryNonce() {
  const a = new Uint8Array(16);
  crypto.getRandomValues(a);
  return Array.from(a, b => b.toString(16).padStart(2, "0")).join("");
}

// `open` or `load` for a link this socket's notice drew, "" for anything else.
function carryAction(uri) {
  if (!carryNonce || !/^atrium:/i.test(uri || "")) return "";
  let u;
  try { u = new URL(uri); } catch (e) { return ""; }
  if (u.searchParams.get("n") !== carryNonce) return "";
  if (u.pathname === "carry/open") return "open";
  if (u.pathname === "carry/load") return "load";
  return "";
}

// THE PARSE-TIME HALF. Runs ahead of xterm's own OSC 8 handler and swallows
// every link that is not http(s) or this socket's own, so a forged one is plain
// text. `linkHandler` has to allow non-http schemes for ours to be a link at
// all, and this keeps every other scheme as unclickable as it was before.
function useCarryLinks(t) {
  try {
    t.parser.registerOscHandler(8, data => {
      const uri = data.slice(data.indexOf(";") + 1);
      if (!uri || /^https?:/i.test(uri)) return false;
      return !carryAction(uri);
    });
  } catch (e) {
    console.warn("the notice's links would not register:", e);
  }
}

// THE CLICK-TIME HALF, xterm's `linkHandler` option. The nonce is checked again
// because a line can outlive the socket that drew it.
const termLinkHandler = {
  allowNonHttpProtocols: true,
  activate: (ev, uri) => {
    const act = carryAction(uri);
    if (act) {
      if (ev && ev.button) return;
      if (ev) ev.preventDefault();
      carryAct(act, uri);
      return;
    }
    if (!/^https?:/i.test(uri)) return;
    // No confirm: it opened on every PR link an agent printed, and the tab opens with no opener, so the page it
    // loads cannot reach the board. The operator 2026-10-07: "how do i prevent this popup?"
    const w = open();
    if (!w) return;
    try { w.opener = null; } catch (e) {}
    const here = boardLinkHere(uri);
    w.location.href = here ? here.href : uri;
  },
  // An OSC 8 link wins over the web links addon on its cells, so its hover is the one that names a web link.
  hover: (ev, uri) => { if (/^https?:/i.test(uri) && !carryAction(uri)) termHoverURL = uri; },
  leave: () => { termHoverURL = ""; },
};

function carryAct(act, uri) {
  const t = termTask;
  if (!t) return;
  if (act === "open") {
    openOlderScrollback(t.id);
    return;
  }
  // LOAD IT IN. xterm cannot put bytes above its scrollback, so this is a
  // reset and a re-attach that asks for all of it. `onopen` does the reset.
  let n = 0;
  try { n = Number(new URL(uri).searchParams.get("b")) || 0; } catch (e) {}
  carryAllNext = t.id;
  carryLoadBegin(n);
  connectTerm(t.id);
}

// The paste spinner's box, saying what is landing.
function carryLoadBegin(n) {
  carryLoadEnd();
  carryLoading = { timer: setTimeout(carryLoadEnd, 60000) };
  showPasting(n ? "loading " + pasteSize(n) + " of history" : "loading the history");
}

function carryLoadEnd() {
  if (!carryLoading) return;
  clearTimeout(carryLoading.timer);
  carryLoading = null;
  pasteEnd();
}

// Where a load's replay has been parsed, so the spinner can go. The replay is
// the first big frame. Every frame ahead of it is a short line.
function carryLoadDone(bytes, done) {
  if (!carryLoading || bytes.length < 4096) return done;
  return function () {
    if (done) done.apply(this, arguments);
    carryLoadEnd();
  };
}

// The colours are the theme's. A hit highlighted in board-blue on a dark green
// terminal is the same mistake the rest of the chrome just stopped making.
//
// `incremental` is what TYPING wants, not what stepping wants, and it was the
// wrong way round. It means "search again from the start of the current match",
// which is right while the word is still being typed, because it keeps the
// first hit from running away as the pattern gets longer. Applied to Enter it
// does the opposite of stepping: the search restarts at the match you are
// already on and finds it again, so pressing next repeatedly never leaves the
// first hit.
function findOpts(typing) {
  const th = themeFor(termTask);
  return {
    caseSensitive: findCase,
    regex: findRe,
    decorations: {
      matchBackground: th.selectionBackground || "#173A57",
      matchBorder: th.cursor || "#00E3B0",
      matchOverviewRuler: th.cursor || "#00E3B0",
      activeMatchBackground: th.cursor || "#00E3B0",
      activeMatchBorder: th.cursor || "#00E3B0",
      activeMatchColorOverviewRuler: th.cursor || "#00E3B0"
    },
    incremental: !!typing
  };
}

function openFind() {
  const bar = document.getElementById("t-find");
  const q = document.getElementById("t-find-q");
  if (!bar || !q) return;
  bar.hidden = false;
  placeToasts();
  // Selected rather than cleared, so pressing ctrl-f again and typing replaces
  // the last search, and pressing it to look at the old one still works.
  q.focus();
  q.select();
  if (q.value) runFind(false);
}

function closeFind() {
  const bar = document.getElementById("t-find");
  if (bar) bar.hidden = true;
  placeToasts();
  clearFind();
  // Back to the terminal, or the next thing typed goes into a box nobody can
  // see. WITHOUT SCROLLING: closing the find bar used to jump to the bottom,
  // so searching for something above the fold and pressing escape lost the
  // result you had just found. See `focusTerm`.
  focusTerm();
}

function clearFind() {
  // THE SEARCH HAS TO BE FORGOTTEN, not just undecorated, and this is the
  // whole of the terminal-jumps-to-the-bottom bug.
  //
  // The addon caches the last term and re-runs the search on EVERY chunk of
  // output: `onWriteParsed` schedules `findPrevious` two hundred milliseconds
  // later. Re-selecting a match calls the public `scrollLines` to bring it into
  // view, so a search somebody ran once kept dragging the viewport to the same
  // place forever, every time a runner printed and on every re-render a focus
  // or a blur caused.
  //
  // It looked like a focus bug for hours. It is not: focus merely re-renders,
  // and the re-render is what re-selected the stale match. Nothing in atrium
  // scrolls, and both of xterm's own scroll-on-input paths are off.
  //
  // `clearDecorations()` with no argument drops `_cachedSearchTerm`, which is
  // what stops the rescheduling. The argument means KEEP the term, so do not
  // pass one here however tempting the name looks.
  if (termSearch) {
    termSearch.clearDecorations();
    if (termSearch.clearActiveDecoration) termSearch.clearActiveDecoration();
  }
  // And the selection with it, since a selection left on a match is the other
  // half of what makes the old result look live.
  if (term) term.clearSelection();
}

// `step` means move to another hit. Typing searches from where you are without
// moving on, so the first match found while typing does not run away as the
// word gets longer.
function runFind(step, back) {
  const q = document.getElementById("t-find-q");
  if (!q) return;
  // A find moves the view to its match, so output after a key typed into the terminal must not follow to the bottom.
  stopFollow();
  // SAID, not returned silently. Without the addon there is no search at all,
  // and the box still accepts typing and still looks like it is working, which
  // is indistinguishable from a search that matches nothing. That ambiguity
  // cost an evening: "it finds nothing" and "it is not searching" look the
  // same from the outside and have nothing in common as bugs.
  if (!termSearch) {
    paintFindCount(null, "no search addon loaded");
    return;
  }
  const text = q.value;
  if (!text) {
    termSearch.clearDecorations();
    paintFindCount(null);
    return;
  }
  if (findWho !== "all") {
    termSearch.clearDecorations();
    try {
      findBySpeaker(text, step, back);
    } catch (e) {
      if (!findRe) throw e;
      paintFindCount(null, "bad pattern");
    }
    return;
  }
  try {
    const found = step && back
      ? termSearch.findPrevious(text, findOpts(false))
      : termSearch.findNext(text, findOpts(!step));
    // The addon answers false for "no match" and reports the count on its own
    // event. Both are needed: the event does not fire when the search found
    // nothing at all, so a miss would otherwise leave the previous count on
    // screen and read as a hit.
    if (!found) paintFindCount(null, "no matches");
  } catch (e) {
    // A half-typed regular expression is the ordinary case here, not an error
    // worth a dialog: `(foo` is what `(foo|bar)` looks like on the way in.
    //
    // ANYTHING ELSE IS SAID OUT LOUD. This catch used to swallow every failure
    // into an empty count, so a search that threw on its first call looked
    // exactly like a search that matched nothing, forever, with nothing in the
    // console either.
    if (findRe) {
      paintFindCount(null, "bad pattern");
      return;
    }
    console.error("the terminal search threw:", e);
    paintFindCount(null, "search failed, see the console");
  }
}

function toggleFind(which) {
  if (which === "case") findCase = !findCase;
  if (which === "re") findRe = !findRe;
  if (which === "who") {
    findWho = { all: "me", me: "agent", agent: "all" }[findWho];
    const who = document.getElementById("t-find-who");
    if (who) { who.textContent = findWho; who.classList.toggle("on", findWho !== "all"); }
    runFind(false);
    return;
  }
  const el = document.getElementById(which === "case" ? "t-find-case" : "t-find-re");
  if (el) el.classList.toggle("on", which === "case" ? findCase : findRe);
  runFind(false);
}

// Claude Code paints the operator's prompt rows with a background tint and the agent's text on the default one.
// A wrapped row takes the speaker of the row it continues, so a long or pasted prompt stays mine to its end.
function rowIsMine(b, y) {
  while (y > 0 && b.getLine(y).isWrapped) y--;
  const c = b.getLine(y).getCell(0);
  return !!c && !c.isBgDefault();
}

// The search addon matches text and nothing else, so a speaker search walks the buffer itself: each logical line
// (wrapped rows joined) of the chosen speaker, matched as a string, the hit mapped back to its cells and selected.
function findBySpeaker(text, step, back) {
  const b = term.buffer.active;
  const re = new RegExp(findRe ? text : text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), findCase ? "g" : "gi");
  const hits = [];
  for (let y = 0; y < b.length; y++) {
    if (b.getLine(y).isWrapped) continue;
    if (rowIsMine(b, y) !== (findWho === "me")) continue;
    let s = "";
    const at = [];
    for (let r = y; r < b.length && (r === y || b.getLine(r).isWrapped); r++) {
      const l = b.getLine(r);
      for (let x = 0; x < term.cols; x++) {
        const c = l.getCell(x);
        if (!c || c.getWidth() === 0) continue;
        const ch = c.getChars() || " ";
        for (let i = 0; i < ch.length; i++) at.push({ y: r, x, w: c.getWidth() });
        s += ch;
      }
    }
    for (const m of s.matchAll(re)) {
      if (!m[0].length) continue;
      const a = at[m.index], z = at[m.index + m[0].length - 1];
      hits.push({ y: a.y, x: a.x, n: (z.y - a.y) * term.cols + z.x + z.w - a.x });
    }
  }
  const prev = findWhoHits[findWhoAt];
  findWhoHits = hits;
  if (!hits.length) { findWhoAt = -1; term.clearSelection(); paintFindCount(null, "no matches"); return; }
  if (step) {
    findWhoAt = ((findWhoAt + (back ? -1 : 1)) % hits.length + hits.length) % hits.length;
  } else {
    const i = prev ? hits.findIndex(h => h.y > prev.y || (h.y === prev.y && h.x >= prev.x)) : 0;
    findWhoAt = i < 0 ? 0 : i;
  }
  const h = hits[findWhoAt];
  term.select(h.x, h.y, h.n);
  if (h.y < b.viewportY || h.y >= b.viewportY + term.rows) term.scrollToLine(Math.max(0, h.y - (term.rows >> 1)));
  paintFindCount({ resultIndex: findWhoAt, resultCount: hits.length });
}

function paintFindCount(r, msg) {
  const el = document.getElementById("t-find-n");
  if (!el) return;
  if (msg) { el.textContent = msg; return; }
  if (!r || !r.resultCount) { el.textContent = ""; return; }
  // `resultIndex` is -1 until something is selected, which is the state while
  // a search is still running over a long buffer.
  el.textContent = (r.resultIndex >= 0 ? (r.resultIndex + 1) + " of " : "") + r.resultCount;
}

// Ctrl-SHIFT-F when the terminal does not have focus.
//
// xterm's key handler only sees keystrokes aimed at the terminal, and the
// common case is exactly the other one: you have just clicked a card in the
// switcher, or scrolled with the mouse, and the focus is anywhere but the
// grid. Without this, find worked only if you had typed into the terminal
// first, which is indistinguishable from not working.
//
// SHIFT, so ctrl-f stays the browser's. The board is a page as well as a
// terminal, and taking the browser's own find away from a document full of
// card names and paths costs more than it buys. Ctrl-shift-f is what an editor
// binds to "find in everything", which is the closer meaning anyway.
addEventListener("keydown", e => {
  if (!(e.ctrlKey || e.metaKey) || !e.shiftKey || e.code !== "KeyF") return;
  const terms = document.getElementById("terms");
  if (!term || !terms || terms.hidden) return;
  // Somebody typing in a real text box wants their browser's find, or wants
  // nothing. The one exception is the find box itself, where the shortcut
  // means "select what is in here and start over".
  const el = document.activeElement;
  const tag = el ? el.tagName : "";
  if ((tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") && el.id !== "t-find-q") return;
  e.preventDefault();
  openFind();
});

// Reload when the daemon starts serving a board this page is not.
//
// A restart replaces what is served and touches nothing already running, so a
// window open since before a fix is still executing the old JavaScript. On the
// board that is a reload away and obvious. On a POPPED-OUT TERMINAL it is
// neither: those stay open for days, and the symptom is a fix that works in
// every window opened afterwards and not in the one you are looking at.
//
// The build id is a hash of the board the binary carries, so this fires when
// the page and the daemon genuinely differ and never on an ordinary restart of
// the same build.
//
// Reloading a popped-out terminal costs the scrollback and nothing else: the
// card id is in the URL, the runner is untouched, and it reattaches on load.
let boardBuild = loadedBuild();
// Set once the reload is asked for. The page keeps running until it unloads, and
// the hub restart cover must not come down in that gap. See js/hubrestart.js,
// which also puts the cover back up on the reloaded page.
let boardReloading = false;
let buildTarget = "";
let buildWait = 0;
let lastTypedAt = 0;
const BUILD_IDLE_MS = 3000;
for (const ev of ["keydown", "input", "paste", "compositionupdate"]) addEventListener(ev, () => { lastTypedAt = Date.now(); }, true);

// The build the page response named. A first health read can land after a restart and name the next build instead.
function loadedBuild() {
  try {
    const t = performance.getEntriesByType("navigation")[0].serverTiming.find(e => e.name === "build");
    return t ? t.description : "";
  } catch (e) { return ""; }
}

function checkBuild(build) {
  if (!build) return;
  if (!boardBuild) { boardBuild = build; return; }
  // The `board` event already dealt with this build: it reloaded, or said so and left the choice to whoever is typing.
  if (boardScriptStale && boardSeen && build === boardSeen.build) return;
  buildTarget = build === boardBuild ? "" : build;
  reloadWhenIdle();
}

// The hub says `board` when the files it serves change. A stylesheet change is swapped into the open page, and a script
// change reloads it only while nothing is in progress, else says so in a toast. Never a reload under a dialog or a key.
let boardSeen = null;
let boardScriptStale = false;
function boardEvent(d) {
  if (!d || !d.build) return;
  const was = boardSeen;
  boardSeen = d;
  if (!boardBuild) { boardBuild = d.build; return; }
  if (d.build === boardBuild) return;
  // A first event that names another build than the one the page loaded cannot say what changed, so it counts as a script.
  if (was && d.rest === was.rest && !boardScriptStale) { swapStyles(d.css); boardBuild = d.build; return; }
  if (was && d.rest === was.rest) { swapStyles(d.css); return; }
  boardScriptStale = true;
  if (typingNow() || document.querySelector("dialog[open]")) {
    if (flagOn("headsup")) { hubBoardUpdated(); return; }
    const t = toast("board updated", "");
    const what = t && t.querySelector(".what");
    if (what && !what.querySelector("a")) {
      const a = document.createElement("a");
      a.href = location.href;
      a.textContent = "reload";
      a.addEventListener("click", e => { e.preventDefault(); location.reload(); });
      what.appendChild(a);
    }
    return;
  }
  buildTarget = d.build;
  reloadWhenIdle();
}

// A copy of each board stylesheet beside the old one, which goes once the copy has loaded, so nothing flashes unstyled.
// The query only gets past the cache, and the server ignores it.
function swapStyles(tag) {
  for (const old of document.querySelectorAll('link[rel="stylesheet"]')) {
    const u = new URL(old.href, location.href);
    if (u.origin !== location.origin || u.pathname.startsWith("/vendor/")) continue;
    u.searchParams.set("v", tag);
    const next = old.cloneNode();
    next.href = u.href;
    next.onload = () => old.remove();
    next.onerror = () => next.remove();
    old.after(next);
  }
}

function reloadWhenIdle() {
  clearTimeout(buildWait);
  if (!buildTarget || boardReloading) return;
  if (typingNow() || (window.atriumVoice && window.atriumVoice.busy())) { buildWait = setTimeout(reloadWhenIdle, 1000); return; }
  boardReloading = true;
  // Written here, not trusted to have been written earlier: this is the reload that must come back to where you were.
  rememberWhereYouAre();
  saveDrafts();
  location.reload();
}

// Only keys in the last few seconds hold the reload. A draft does not: it is kept across it (`saveDrafts`), since a box
// left holding text, or a field the board itself filled, held it forever and an open board never took a deploy.
function typingNow() {
  return Date.now() - lastTypedAt < BUILD_IDLE_MS;
}

// AN UNSENT DRAFT OUTLIVES THE RELOAD. Every box typed in is written to this tab's sessionStorage with the card it
// belongs to, and after the reload it goes back into that box the first time the box is on screen for that card: the
// card dialog opened on it, or its terminal attached. A box is put back only while empty, so nothing typed since is lost.
const DRAFTS_KEY = "atrium.drafts";
const typedBoxes = new Set();
const draftBox = el => el && el.id && !el.classList.contains("xterm-helper-textarea") && (el.tagName === "TEXTAREA" ||
  (el.tagName === "INPUT" && !/^(button|checkbox|radio|submit|reset|range|color|file|hidden|password)$/.test(el.type)));
addEventListener("input", e => { if (e.isTrusted && draftBox(e.target)) typedBoxes.add(e.target.id); }, true);
let draftsPending = (() => {
  try {
    const d = JSON.parse(sessionStorage.getItem(DRAFTS_KEY) || "[]");
    sessionStorage.removeItem(DRAFTS_KEY);
    return Array.isArray(d) ? d : [];
  } catch (e) { return []; }
})();

function draftCard(el) {
  if (el.closest("#detail")) return (typeof current !== "undefined" && current && current.id) || "";
  if (el.closest("#term-pane")) return (termTask && termTask.id) || "";
  return "";
}

function saveDrafts() {
  const out = draftsPending.slice();
  for (const id of typedBoxes) {
    const el = document.getElementById(id);
    if (!draftBox(el) || !el.value.trim() || el.value === el.defaultValue) continue;
    out.push({ box: id, card: draftCard(el), value: el.value });
  }
  try { if (out.length) sessionStorage.setItem(DRAFTS_KEY, JSON.stringify(out)); } catch (e) {}
}

function restoreDrafts() {
  draftsPending = draftsPending.filter(d => {
    const el = document.getElementById(d.box);
    if (!draftBox(el)) return false;
    if (el.value || !el.getClientRects().length || draftCard(el) !== d.card) return true;
    el.value = d.value;
    typedBoxes.add(d.box);
    el.dispatchEvent(new Event("input", { bubbles: true }));
    return false;
  });
  if (!draftsPending.length && draftWatch) { draftWatch.disconnect(); draftWatch = null; }
}
// A box comes on screen by a dialog opening or a panel unhiding, and those are the only changes worth a look.
let draftWatch = null;
if (draftsPending.length) {
  draftWatch = new MutationObserver(restoreDrafts);
  draftWatch.observe(document.documentElement, { subtree: true, attributes: true, attributeFilter: ["open", "hidden"] });
}

// Is the daemon there at all.
//
// The one question that separates "the runner exited" from "atrium is
// restarting", and neither the websocket close code nor its reason can answer
// it: a daemon shutting down and a runner quitting both close normally.
async function daemonAnswers() {
  try {
    const res = await fetch("/v1/health", { cache: "no-store" });
    if (!res.ok) return false;
    // The reconnect path is the one that matters most for this: a popped-out
    // window asks here on every retry, so a daemon that came back on a new
    // build is noticed at the moment it comes back rather than on the next
    // five second poll.
    try { checkBuild((await res.clone().json()).build); } catch (e) {}
    return true;
  } catch (e) {
    return false;
  }
}

// What the pane says while it is not connected to anything.
//
// One function, called from every path that waits, so the message cannot be
// left up by one of them and cleared by another.
function termWait(say) {
  const box = document.getElementById("t-wait");
  const line = document.getElementById("t-wait-say");
  if (!box || !line) return;
  if (!say) { box.hidden = true; return; }
  line.textContent = say;
  // A resume that gave up turns the spinner into its reason. Decided here and not only where the opening is painted,
  // because openTerm and the reconnect paths call this too, and each of them used to put the spinner back.
  const o = typeof openingState === "function" && termTask ? openingState(termTask.id) : null;
  box.classList.toggle("slow", !!o && o.state === "slow");
  box.hidden = false;
}

// The session's name, for a sentence about it. Falls back to something rather
// than to nothing: "reconnecting to" with a blank after it reads as truncated.
function waitName(t) {
  return (t && (t.alias || t.display_title || shortLabel(t))) || "the session";
}

// WHICH OF THE ATTACHED CARD'S TWO TERMINALS THE PANE IS SHOWING.
//
// `runner` or `shell`. Reset to `runner` whenever the pane attaches to a
// different card, because a shell belongs to the card it was opened in and
// carrying the choice across would attach to the wrong thing or to nothing.
let termKind = "runner";
// Which card `termKind` is an answer about. See `openTerm`.
let termKindFor = "";

// The toggle, shown only when there is a choice to make.
//
// A card with no runner atrium owns has no terminal here at all, so offering
// `agent` and `shell` on it would be two buttons where one leads nowhere. The
// pair appears with the runner, which is also the only case where a wedged
// agent is a thing that can happen.
function paintTermKind() {
  const wrap = document.getElementById("t-kind");
  if (!wrap) return;
  // AND NOT WHEN THERE IS NO SHELL TO OFFER.
  //
  // Two cases, both of which drew a button that could only fail.
  //
  // A CARD WHOSE RUNNER IS ITSELF A SHELL. `agent | shell` there offers to
  // switch between a shell and a shell, and calls the first one an agent.
  // Atrium no longer ships a shell runner, but a database from before that
  // has one and cards that ran under it are still on the board.
  //
  // A MACHINE WITH NO SHELL. `shell_command_now` always names something,
  // because the search behind it ends at `cmd.exe` or `/bin/sh` whether or not
  // either is installed. `shell_command_ok` is whether that name actually
  // resolves, which is the question this control is really asking.
  const shellCard = !!(termTask && isShellRunner({ id: termTask.runner || "",
    cmd: termTask.runner || "" }));
  // Absent rather than false while settings are still loading: the daemon has
  // a shell far more often than not, and hiding the control on every attach
  // until a poll lands would be a worse wrong answer.
  const canShell = !pastePrefs || pastePrefs.shell_command_ok !== false;
  wrap.hidden = !(termTask && termTask.supervised) || shellCard || !canShell;
  const agent = document.getElementById("t-kind-agent");
  const shell = document.getElementById("t-kind-shell");
  if (agent) agent.classList.toggle("on", termKind !== "shell");
  if (shell) shell.classList.toggle("on", termKind === "shell");
  if (typeof paneChatPaint === "function") paneChatPaint();
}

// Switch the pane between the runner's terminal and the card's shell.
//
// ASKING FOR THE SHELL IS WHAT CREATES IT. The board does not track which
// cards have one: a shell outlives a reload and is closed by an idle sweep the
// browser knows nothing about, so anything the page remembered would be wrong
// within the hour. `POST .../shell` is idempotent, so pressing this twice is
// the same as pressing it once.
async function showTerminal(kind) {
  if (!termTask) return;
  if (kind === termKind) return;
  if (kind === "shell") {
    try {
      await api(`/v1/tasks/${termTask.id}/shell`, { method: "POST" });
    } catch (e) {
      // The failures here are readable ones: the directory is gone, the
      // configured shell is not installed. This is the whole reason opening a
      // shell is a POST rather than something the websocket does on the way
      // up: a close code cannot say either of those.
      toast("no shell here", e.message);
      return;
    }
  }
  const task = termTask;
  termKind = kind;
  termKindFor = task.id;
  paintTermKind();
  // Tear the socket down and dial the other terminal. Not two sockets: one
  // pane shows one thing, and both writing into one screen is the situation
  // popping out exists to avoid.
  closeTerm(true);
  openTerm(task);
}

// A RETRY ONLY FOR THE CARD THE PANE STILL SHOWS.
//
// Every reconnect is a timer that closed over the card it was scheduled for, and the pane can move on before it
// fires. A hub restart makes this the common case: retries are pending for seconds, and clicking another session
// in that time left the old one's timer to dial its card under the new one's header, so keystrokes went to a
// different session than the one named above the terminal. The timer asked only whether SOME terminal existed.
function redialTerm(taskID) {
  if (!term || !termTask || bareId(termTask.id) !== bareId(taskID)) return;
  connectTerm(taskID);
}

// The card a socket was dialled for, read off its own URL, so it is what the wire says rather than a field kept beside it.
function sockCard(sock) {
  const m = sock && /\/v1\/tasks\/([^/?]+)\/attach/.exec(sock.url || "");
  return m ? decodeURIComponent(m[1]) : "";
}

function connectTerm(taskID) {
  // The same rule for every caller: never dial a card the pane is not showing.
  if (termTask && bareId(termTask.id) !== bareId(taskID)) return;
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  // ONE SOCKET PER PANE, ALWAYS.
  //
  // Reconnecting is scheduled from several branches of `onclose`, and there is
  // nothing stopping this being entered while an earlier socket is still open
  // or still connecting. The old one is not closed by being replaced: it keeps
  // receiving, keeps writing into the same terminal, and every byte from the
  // runner lands twice. It reads as a broken keyboard rather than as two
  // sockets, because the doubling shows up in what you type.
  //
  // Closed rather than trusted to have gone. `close()` on an already-closed
  // socket does nothing.
  if (termSock) { try { termSock.close(); } catch (e) {} }
  // Absent means the runner, which is what the daemon assumes too, so the
  // parameter is only ever added rather than always sent. That keeps the
  // ordinary URL identical to what it was before shells existed.
  let kind = "?kind=shell";
  carryNonce = "";
  if (termKind !== "shell") {
    // A fresh nonce for the notice's links on every socket, and all of the
    // pre-restart history when its `load` asked for it. See `carryAction`.
    carryNonce = newCarryNonce();
    kind = "?link=" + carryNonce;
    if (carryAllNext === taskID) kind += "&carry=all";
  }
  carryAllNext = "";
  // A new socket says what it is attached to for itself. Held over, this would
  // be the previous session's answer applied to this one, and switching from
  // an agent to a card's shell would bracket a paste the shell never asked for.
  termCaps = {};
  cursorReset();
  // The same for the pty's size. The new socket's `{"t":"size"}` sets it again
  // before the replay, and a room too old to send one gets this window's size.
  termPtyCols = 0;
  termPtyRows = 0;
  applyPtySize();
  // The width floor is the daemon's number. Asked once per window, and a pane
  // built on the default is re-sized when it arrives.
  if (!pastePrefs) pasteSettings().then(() => fitTerm());
  swMark("ws-new");
  termSock = new WebSocket(`${proto}//${location.host}/v1/tasks/${taskID}/attach${kind}`);
  termSock.binaryType = "arraybuffer";
  // Per socket, not per pane: a reconnect that succeeds must not leave the
  // next disconnect thinking it never opened.
  let opened = false;
  if (!attachSince) attachSince = Date.now();

  termSock.onopen = () => {
    opened = true;
    // Opened while another terminal is showing (it was hidden before it connected): this terminal's own business,
    // none of the pane's. Its size goes out when it is shown. See `keepPark`.
    if (termSock !== sock) {
      const slot = keptSlotOf(sock);
      if (slot) { termSlotRun(slot, () => { termReplayed = true; }); slot.sizeUnsent = true; }
      clearAttachInFlight(taskID);
      return;
    }
    attachSince = 0;
    // Back. The announcement has been spent, so the next close is judged on
    // its own: leaving it armed would make a session ended half an hour from
    // now look like the tail of this restart.
    restartAt = 0;
    // Back after a single-session restart too, for the same reason. The card is
    // up, so the expectation has done its job and a later exit is an exit.
    clearSessionRestart(taskID);
    termWait(typeof openingSay === "function" ? openingSay(taskID) : "");
    // RESET BEFORE THE REPLAY LANDS, on a reconnect only.
    //
    // The daemon replays the whole scrollback on every attach. A session switch
    // builds a new terminal, so its replay fills an empty screen, but a
    // reconnect keeps this one and the replay would append a second copy of
    // everything under the old content, with a second history/live boundary.
    // That was the mess after a hub restart. `termReplayed` is false on a fresh
    // terminal's first open and true on every open after, so this is a reattach
    // when it is already set. The replay that follows repaints the current
    // screen once, and it carries the same scrollback the buffer holds, so
    // nothing is lost.
    const reattach = termReplayed;
    termReplayed = true;
    traceCtl({ ev: reattach ? "sock-open-reset" : "sock-open" });
    if (reattach && term) {
      // No "reconnected" line here: the reset wipes it, and the replay's own
      // "everything above is history … live from here" boundary already marks
      // the seam. On the first open below there is nothing to reset, so the
      // line still earns its place after a wait.
      lrLeave("reset");
      resetTerm(term);
      term._atriumPushed = "";
    } else if (attachSaidGone && term) {
      term.write("\r\n\x1b[38;5;79m[atrium] reconnected\x1b[0m\r\n");
    }
    attachSaidGone = false;
    // The attach settled, so the pane is no longer in flight and nothing may
    // spin it. The retry and reattach backoffs go back to their short delay so
    // the next real outage recovers quickly. See `attachInFlight`.
    clearAttachInFlight(taskID);
    attachTries = 0;
    resetReattach();
    sendResize();
    sendFocus();
    sendHeldInput(taskID);
    focusTerm();
    // The replay is landing: back to where it was left once it has gone quiet. See js/lastread.js.
    if (term) lrAfterOpen(term);
    // THE BRIDGE, once there is a terminal for it to reach.
    //
    // It had three callers, the strip render, a resize and the pane teardown,
    // and none of them was this. `placeTabBridge` gives up when `term` is
    // null, and on the restore path the strip renders before the socket
    // opens, so the one call that fired measured a terminal that did not
    // exist yet. The row drew itself attached and the span across the gutter
    // was missing, which the stylesheet's own comment says reads as broken.
    //
    // A frame later for the same reason the strip defers it: the pane is
    // still settling into the layout that was just written.
    requestAnimationFrame(placeTabBridge);
  };
  const sock = termSock;
  // GUARDED BY IDENTITY, the same way `onclose` is.
  //
  // A socket that has stopped being the current one can still deliver a
  // message: closing is asynchronous, and anything already in flight arrives
  // afterwards. Writing it would put a runner's output into a terminal that is
  // now showing something else, or into the same one twice.
  termSock.onmessage = e => {
    if (termSock === sock && termTask) openingEnd(termTask.id);   // ends a resume's "opening"
    // A kept terminal's socket while another one is showing: into its own terminal and nothing else.
    if (termSock !== sock) {
      const slot = keptSlotOf(sock);
      if (slot) keepFrame(slot, e.data);
      return;
    }
    if (!term) return;
    // The scroll goes in the WRITE CALLBACK, not after the call. `term.write`
    // is asynchronous: it queues the bytes and parses them later, so scrolling
    // on the next line scrolls a buffer that has not grown yet, which is the
    // same off-by-one-echo mistake `sendInput` was making on its own.
    noteScrollAct("output");
    feedReadyQuiet();
    traceOut(e.data);
    // Output is binary, so text is the daemon. See `takeTermCaps`.
    if (typeof e.data === "string") {
      if (takeTermCaps(e.data) || takeTermSize(e.data) || takePasteDone(e.data, sock) || takeInRefused(e.data)) return;
      term.write(e.data, lagOnOutput(followScroll));
      return;
    }
    const bytes = new Uint8Array(e.data);
    pasteOutAt = Date.now();
    writeRunnerOutput(term, bytes, carryLoadDone(bytes, lagOnOutput(followScroll)));
  };
  termSock.onclose = async ev => {
    // A kept terminal's socket closing in the background (the runner exited, the room or hub restarted, the link
    // dropped): nothing to wait on or retry behind the operator's back. It is let go, and showing that card later is
    // an ordinary attach with its replay.
    if (termSock !== sock) {
      const slot = keptSlotOf(sock);
      if (slot) keepDispose(slot);
      return;
    }
    if (!term) return;
    // A close belonging to a socket that is no longer the one attached.
    //
    // This is the race behind "I clicked a session and it said nothing
    // attached, then I clicked again and it was there". Switching sessions
    // calls `closeTerm(true)`, which closes the old socket and builds the new
    // one immediately. The OLD socket's close event lands a moment later, and
    // nothing here distinguished it, so it ran the teardown path and cleared
    // the terminal that had just been attached.
    //
    // Compared by identity rather than by a flag, so it covers every way a
    // socket stops being the current one, including ways nobody has thought
    // of yet.
    if (termSock !== sock) return;
    // A paste in flight on this socket is over: a failed write closes it and sends no in-done.
    if (pasteFlight && pasteFlight.sock === sock) pasteEnd("the socket closing");
    traceCtl({ ev: "sock-close", code: ev ? ev.code : 0, reason: ev ? ev.reason : "" });
    carryLoadEnd();

    // The daemon's own word for what just happened, or an empty string when
    // the close did not come from it at all: a connection that dropped carries
    // no reason. See `whyClosed` in internal/daemon/attach.go.
    const why = (ev && ev.reason) || "";

    // THE DAEMON SAID IT IS RESTARTING, on the close frame itself.
    //
    // Believed the same way the `going-down` event is, and for the same
    // reason: it is the daemon saying so rather than this page inferring it
    // from a socket that went quiet. The two carry the same news by two routes
    // and either one arriving is enough, so this fills in the announcement
    // when the event was the one that got lost.
    if (why === "restarting" && !restartComing()) restartAt = Date.now();

    // THIS ONE SESSION was asked to restart from the cog. The daemon exits the
    // runner and lands the same conversation on the same card a few seconds
    // later, so `runner exited` here is expected and is not the end of
    // anything. Ahead of that branch, which would otherwise mark the pane dead
    // and detach. Scoped to this card and short-lived, so a plain exit after
    // the window is still an exit. See `armSessionRestart`.
    if (sessionRestartComing(taskID)) {
      attachSaidGone = false;
      if (!attachSince) attachSince = Date.now();
      if (Date.now() - attachSince < attachRetryFor) {
        termWait("restarting " + waitName(termTask) + ". reconnecting…");
        setTimeout(() => { redialTerm(taskID); }, attachRetryDelay());
        return;
      }
    }

    // A SHELL CLOSING IS NOT A SESSION GOING AWAY, and every branch below this
    // one assumes it is.
    //
    // Typing `exit` in a shell ends it, the daemon forgets it, and the next
    // attach with `?kind=shell` has nothing to attach to. Falling through meant
    // retrying that for five minutes, and in a popped-out window the retry
    // branch is unconditional, so the window sat saying it was waiting for a
    // session to come back that had never left. The runner was up the whole
    // time, one button away.
    //
    // So: go back to the runner, say so, and stop. Deliberately NOT reopening
    // the shell. A shell is opened because somebody pressed a button, and one
    // that respawns itself when closed is a shell you cannot get rid of.
    // A RESTART WAS ANNOUNCED, so this close is expected and is not the end of
    // anything. Ahead of every other branch because it is the one fact here
    // rather than an inference: the daemon said so before it touched a single
    // runner. See `armRestart`.
    if (restartComing()) {
      if (!attachSince) attachSince = Date.now();
      if (Date.now() - attachSince < attachRetryFor) {
        termWait("atrium is restarting. reconnecting to " + waitName(termTask) + "…");
        setTimeout(() => { redialTerm(taskID); }, attachRetryDelay());
        return;
      }
    }

    // NOT A RESTART, AND THE DAEMON SAID WHY IT CLOSED.
    //
    // Everything below this treats a close as something to wait out, which is
    // right for a dropped connection and wrong for a session that ended
    // because somebody typed `exit`. The retry then hammers an attach for a
    // card whose runner is deliberately gone: five minutes of failed
    // connections in the console and a pane that will not settle.
    if (why === "runner exited") {
      attachSince = 0;
      attachSaidGone = false;
      termWait("");
      // THE TEARDOWN HAS TO KNOW THIS TOO, and it is several calls away from
      // here: this branch closes the pane, and the pane's teardown is what
      // decides whether to spend ninety seconds waiting for the session to
      // come back. Without the word being written down, it waited on every
      // exit. See `noteAttachEnded`.
      noteAttachEnded(taskID, why);
      // A window that IS this session says so and tears itself down.
      //
      // THE `markTermDead` CALL IS THE POINT, and its absence was the bug. This
      // branch used to write the line below and return, so the entire
      // teardown, the countdown, and the close were unreachable: `markTermDead`
      // was defined, was the only caller of `offerSoloClose`, and was called
      // from nowhere at all. Three separate attempts fixed things downstream of
      // a function that never ran.
      //
      // The scrollback is untouched by it, which is what the operator wants
      // left: the exit, and for claude the resume id.
      if (termOnly()) {
        term.write("\r\n\x1b[38;5;244m[atrium] this session has ended\x1b[0m\r\n");
        markTermDead();
        return;
      }
      term.write("\r\n\x1b[38;5;244m[atrium] detached\x1b[0m\r\n");
      setTimeout(() => closeTerm(), 900);
      return;
    }

    // The same answer whether it closed under you or was already gone when a
    // reload asked for it. Both are "there is no shell", and neither is worth
    // waiting on: the button makes another one.
    if (termKind === "shell") {
      termKind = "runner";
      paintTermKind();
      term.write("\r\n\x1b[38;5;244m[atrium] " +
        (opened ? "shell closed. back to the agent"
                : "that shell is gone. back to the agent") +
        "\x1b[0m\r\n");
      attachSince = 0;
      termWait("");
      setTimeout(() => { if (term && termTask) connectTerm(termTask.id); }, 120);
      return;
    }

    if (!attachSince) attachSince = Date.now();
    const within = Date.now() - attachSince < attachRetryFor;

    // Never opened: keep trying until it works or the window runs out.
    //
    // Deliberately NOT clever about why. An earlier version asked the daemon
    // whether it was up, and declared the card dead when it answered while
    // still refusing the attach. That reasoning breaks the exact case this
    // exists for: a daemon comes back BEFORE its fixtures do, so there is
    // always a stretch where `/v1/health` answers and the card has no runner
    // yet. It would have cleared the pane a second before the terminal
    // appeared.
    //
    // The page is addressed by card id and that id does not change. Waiting
    // for it to start answering is the whole job, and five minutes of patience
    // costs nothing next to clearing a window that was about to work.
    if (!opened && within) {
      // One line, once, and only after long enough that this is not the
      // ordinary launch race. Silence for five minutes reads as broken.
      if (!attachSaidGone && Date.now() - attachSince > attachRaceFor) {
        attachSaidGone = true;
        term.write("\r\n\x1b[38;5;244m[atrium] waiting for atrium\x1b[0m\r\n");
      }
      if (Date.now() - attachSince > attachRaceFor) {
        // NOT CALLED A RESTART UNLESS ONE WAS ANNOUNCED. This branch is every
        // attach that never opened, which is usually a fixture that has not
        // started yet, and naming it a restart put a sentence on screen that
        // the operator could see was false. The branch below this one, which
        // has actually asked whether the daemon is there, is the one entitled
        // to say it.
        termWait(restartComing()
          ? "atrium is restarting. reconnecting to " + waitName(termTask) + "…"
          : "reconnecting to " + waitName(termTask) + "…");
      }
      setTimeout(() => { redialTerm(taskID); }, attachRetryDelay());
      return;
    }

    // Was open, and now is not. Ask who left.
    if (within && !(await daemonAnswers())) {
      // Another path may have re-attached while the daemon was being asked.
      if (termSock !== sock) return;
      if (!attachSaidGone) {
        attachSaidGone = true;
        term.write("\r\n\x1b[38;5;244m[atrium] atrium went away. reconnecting" +
          "\x1b[0m\r\n");
      }
      termWait("atrium is restarting. reconnecting to " + waitName(termTask) + "…");
      setTimeout(() => { redialTerm(taskID); }, attachRetryDelay());
      return;
    }

    // A WINDOW THAT IS ONE TERMINAL KEEPS TRYING, whatever left.
    //
    // The branch above asks the daemon who went away and gets a useful answer
    // most of the time. It gets the WRONG answer during a restart, because of
    // the order a wind-down happens in: supervised runners are stopped while
    // the HTTP listener is still up. So the runner dies, `daemonAnswers()`
    // says yes, and this reads as "the runner exited" when it is the first
    // second of a restart. On the board that costs a cleared pane and the
    // waiter picks it up again. In a popped-out window it took the window's
    // entire reason for existing, and the only way back was F5.
    //
    // There is nothing to weigh here. This window IS that card: if the card
    // comes back it should reattach, and if it is really gone the scrollback
    // holds the exit and the resume id, and the window can be closed. So it
    // retries for the whole window rather than deciding.
    if (termOnly() && within) {
      if (!attachSaidGone) {
        attachSaidGone = true;
        term.write("\r\n\x1b[38;5;244m[atrium] waiting for this session to come back" +
          "\x1b[0m\r\n");
      }
      termWait("waiting for " + waitName(termTask) + " to come back…");
      setTimeout(() => { redialTerm(taskID); }, attachRetryDelay());
      return;
    }

    attachSince = 0;
    termWait("");
    if (attachSaidGone) {
      attachSaidGone = false;
      term.write("\r\n\x1b[38;5;203m[atrium] gave up waiting for atrium\x1b[0m\r\n");
    }
    term.write("\r\n\x1b[38;5;244m[atrium] detached\x1b[0m\r\n");
    // The socket also closes when the runner exits, leaving a live-looking
    // header over a dead terminal, with the session list saying there is
    // nothing to attach to. Keeping the scrollback around left a dead terminal
    // on screen next to a list saying there was nothing there, which reads as
    // stale rather than as history. The resume id lives on the card, so
    // clearing costs nothing.
    setTimeout(() => closeTerm(), 900);
  };
  // Nothing written here. Every failed attempt during a restart fires this,
  // and `onclose` follows immediately with the one message worth reading.
  termSock.onerror = () => {};

  // ONE KEYSTROKE LISTENER PER TERMINAL, NOT PER SOCKET.
  //
  // `onData` registers a listener and returns a disposable. This function runs
  // again on every reconnect, and the terminal object survives a reconnect, so
  // without disposing the previous one each attempt left another listener
  // behind and every keypress was sent once per listener. It comes out as
  // `eexxiitt` in the terminal, which reads like a broken keyboard rather than
  // like a leak.
  //
  // Every reconnect path hits this: the restart retry, the popped-out window's
  // wait, and falling back to the agent when a shell closes.
  if (termData) { try { termData.dispose(); } catch (e) {} }
  // `sendInput` rather than `send`: it is the one place every kind of input
  // goes through, and it is what puts the view back at the bottom.
  // Watched before it is sent, so path completion knows what has been typed.
  // See `noteTyped`: it tracks atrium's OWN keystrokes and gives up the moment
  // anything could have moved the cursor.
  // NOT EVERYTHING ON `onData` IS SOMETHING SOMEBODY TYPED, and believing it
  // was is what made a scrolled-up terminal jump to the bottom on a click.
  //
  // A terminal user interface asks to be told about focus and about the mouse,
  // and Claude Code asks for both. xterm answers by SENDING ESCAPE SEQUENCES
  // AS INPUT: `ESC [ I` when the terminal is focused, `ESC [ O` when it is
  // blurred, and a coordinate report on every click. They arrive here exactly
  // like a keystroke, because to the application they are the same channel.
  //
  // They still have to be SENT, or the runner stops knowing where the pointer
  // is and whether it has focus. What they must not do is count as the
  // operator typing, which has two consequences that cost hours:
  //
  //   `sendInput` scrolls to the bottom on input, so clicking anywhere in a
  //   terminal you had scrolled up threw your position away.
  //
  //   `noteTyped` abandons its buffer on anything that is not a printable
  //   character, so every focus change silently switched off path completion.
  termData = term.onData(d => {
    // xterm raises this while it parses, which is outside `termSlotRun`, so a hidden terminal's answers (to a device
    // attributes or cursor position query) arrive here with the globals of whichever terminal is showing. They go
    // back on the hidden terminal's own socket, and are nothing to the pane: no lag, typed or scroll bookkeeping.
    if (termSock !== sock) {
      if (keptSlotOf(sock) && sock.readyState === WebSocket.OPEN) {
        try { sock.send(JSON.stringify({ t: "in", d })); } catch (e) {}
      }
      return;
    }
    const report = isAutoReport(d);
    const lagT = lagKeyDown(report);
    if (!report) { noteTyped(d); noteEngaged(termTask && termTask.id); }
    sendInput(d, report);
    lagKeySent(lagT, d.length);
  });
  // Resize is handled once, globally, by the observers near onTermResize.
  // Adding a listener here leaked one per connect.
}

function send(msg) {
  sendFrame(JSON.stringify(msg));
}

// A frame already serialised, for a big paste that had to be measured first.
function sendFrame(s) {
  if (!termSock || termSock.readyState !== WebSocket.OPEN) return;
  // THE HEADER AND THE SOCKET MUST NAME THE SAME CARD. If they ever do not, nothing is sent: typing into a
  // session other than the one on screen is worse than a pane that closes. See `redialTerm`.
  const wired = sockCard(termSock);
  if (wired && termTask && bareId(wired) !== bareId(termTask.id)) {
    const shown = termTask.id;
    if (term) term.write("\r\n\x1b[38;5;203m[atrium] this pane was attached to another session, so it was closed. pick " + shown + " again\x1b[0m\r\n");
    rlog("pane for", shown, "had a socket for", wired, "- closed");
    closeTerm(true);
    return;
  }
  traceIn(s);
  termSock.send(s);
}

// Input to the runner, whatever produced it: a keystroke, a paste, a path
// after an upload.
//
// ONE FRAME, however big it is. DO NOT CHUNK THIS.
//
// Chunking is the obvious answer and it is wrong, and the way it is wrong is
// worth writing down because it looks like an improvement. A paste that
// arrived as four hundred 16KB frames was read by Claude Code as four hundred
// separate pastes: it detects a paste from a burst of input, so every chunk
// boundary became a new one and a single file came out as
// `[Pasted text #1 +18 lines][Pasted text #2 +10 lines]` a hundred and
// forty-six times over. The pty has no framing, so the receiver has nothing to
// reassemble from except timing, and timing is what splitting destroys.
//
// The size limit that started all this belongs on the daemon, and that is
// where it was fixed: `coder/websocket` reads 32KB per message by default and
// CLOSES THE CONNECTION when one is bigger, which is why pasting a text file
// said `detached`. See `internal/daemon/attach.go`.
// Everything the operator sends to the runner goes through here.
//
// ANY INPUT PUTS YOU BACK AT THE BOTTOM. You cannot see what you are sending
// from three screens up, and the alternative is typing into a terminal that
// looks like it is ignoring you.
//
// HERE rather than in the keystroke handler, and rather than on xterm's own
// `scrollOnUserInput`. Both of those only cover keys xterm itself handled, and
// the paths that matter most do not go through xterm at all: a paste is
// intercepted before xterm sees it so the clipboard's files are reachable, and
// a dropped file writes its path in the same way. Those were exactly the
// inputs that left the view where it was.
// ── completing a path in the terminal ───────────────────
//
// Tab belongs to whatever is running in the pty. There is no way to add
// completion to somebody else's input line by asking nicely, so this works from
// the outside, and the whole design is about giving up early rather than being
// clever.
//
// WHAT CANNOT BE KNOWN: where the cursor is, or what the line currently holds.
// The runner redraws, wraps, recalls history and rewrites the line whenever it
// likes. Anything that inserts text on an assumption about cursor position will
// eventually corrupt what somebody typed, which is far worse than no
// completion.
//
// WHAT CAN BE KNOWN EXACTLY: what atrium itself has sent. Every keystroke goes
// through one place. `typed` is a record of what left since the last Enter, not
// an inference about the screen.
//
// So the rule is: track what we sent, ABANDON the moment anything ambiguous
// happens, and offer nothing while abandoned. Silence beats wrong text.
let typed = "";
// Whether the tracked buffer is still believable. Anything that could have
// moved the cursor or rewritten the line sets this false until the next Enter.
let typedSure = true;

// noteTyped follows the keystrokes atrium sends.
//
// The list of things that abandon tracking is the load-bearing part. An arrow
// key moves the cursor, so the tail of the buffer is no longer the token under
// it. A control sequence can do anything. Anything multi-character is a paste
// or an escape sequence rather than a keystroke.
function noteTyped(d) {
  if (d === "\r" || d === "\n") {
    // A new line, and a fresh start. This is the only thing that restores
    // confidence, which is why an abandoned buffer stays abandoned until the
    // operator submits something.
    typed = "";
    typedSure = true;
    return;
  }
  if (d === "\x7f" || d === "\b") {
    // Backspace is the one edit that can be followed exactly.
    typed = typed.slice(0, -1);
    return;
  }
  // A TAB WE PASSED THROUGH IS NOT A REASON TO STOP TRACKING, and treating it
  // as one is what made this feature disable itself.
  //
  // Tab arrives here as `\t`, a control character, so the rule below abandoned
  // on it. Since Tab is the TRIGGER, one press that completed nothing turned
  // completion off until the next Enter, and every press after that kept it
  // off. In practice that was almost every abandon.
  //
  // It is safe to ignore because a Tab does not move the cursor. If the runner
  // does something with it the buffer goes stale, and the next completion
  // finds a directory that does not match and stays silent, which is the same
  // outcome as not offering.
  if (d === "\t") return;
  if (d.length !== 1 || d < " ") {
    // An escape sequence, a control character, or a paste. Any of them can put
    // the cursor somewhere this has no way to know about.
    //
    // The buffer is CLEARED as well as doubted. Leaving it meant the next
    // keystrokes appended onto text that no longer describes the line, so the
    // tracker held a plausible-looking string that was missing whatever
    // happened during the abandon.
    typedSure = false;
    typed = "";
    return;
  }
  // THREE WAYS BACK, not just Enter, because a tracker that can only be
  // re-armed by submitting a line spends most of its life switched off.
  //
  // A SPACE starts a fresh token. A token is bounded by whitespace, so
  // whatever follows one is a whole token this will have seen every character
  // of, whatever happened before. The buffer is cleared with it.
  if (d === " " && !typedSure) {
    typedSure = true;
    typed = "";
    return;
  }
  // A SEPARATOR re-arms without clearing, which is a weaker claim and a
  // deliberate one. `/` and `\` are only typed while writing a path, so the
  // characters before them in this token were typed in sequence and are very
  // likely what is on the line. That is not a guarantee, which is why the
  // buffer is kept rather than trusted: a prefix that turns out to be wrong
  // names a directory that does not exist, the daemon refuses it, and nothing
  // is offered. Silence is still the failure mode.
  //
  // Without this, `cat \worktrees\` could never re-arm mid-path, which is
  // exactly when somebody wants Tab.
  if ((d === "/" || d === "\\") && !typedSure) {
    typedSure = true;
  }
  typed += d;
}

// pathToken is the token being typed, when it looks like a path.
//
// A `/` or a `\` in it is what makes it a path rather than a word, which is the
// operator's own suggestion and is the right test: on Windows both separators
// turn up and a token may mix them.
//
// Empty when there is nothing to complete or when tracking was abandoned.
function pathToken() {
  if (!typedSure) return "";
  const tail = typed.split(/[\s"']/).pop() || "";
  if (!tail || !/[\\/]/.test(tail)) return "";
  return tail;
}

// completePath is Tab, when atrium is confident enough to answer it.
//
// Returns true when it handled the key. FALSE MEANS PASS TAB THROUGH, which is
// what keeps the runner's own completion working everywhere this does not
// apply, and it is the answer in every uncertain case.
async function completePath() {
  const token = pathToken();
  if (!token) return false;

  // Split at the last separator: everything before it is the directory to
  // list, and what follows is the prefix to match.
  const cut = Math.max(token.lastIndexOf("/"), token.lastIndexOf("\\"));
  let dir = token.slice(0, cut) || "/";
  const prefix = token.slice(cut + 1);
  // `d:\wo` cuts to `d:`, which is a drive and not a directory. The daemon
  // refuses it, so without this every from-scratch Windows path failed at the
  // first separator and Tab looked dead.
  if (/^[a-zA-Z]:$/.test(dir)) dir += "/";

  let entries;
  try {
    const r = await api("/v1/browse?path=" + encodeURIComponent(dir));
    entries = (r.entries || []).filter(e =>
      e.name.toLowerCase().startsWith(prefix.toLowerCase()));
  } catch (e) {
    // OUTSIDE THE BROWSE ROOTS, which is the ordinary case rather than an
    // error, and it is why this feature looked like it did nothing at all.
    //
    // The picker is deliberately bounded to the home directory plus every
    // directory a card already uses, because unbounded it is a recursive
    // listing of the whole machine the moment the board is published. Nothing
    // about completion is worth widening that.
    //
    // But a bound on what may be LISTED is not a bound on what may be
    // OFFERED. The roots themselves are already public to this board, so a
    // token that resolves to nothing listable falls back to matching the
    // roots, which is what makes `cd d:\wo` useful from an empty line.
    entries = await rootsMatching(token);
    if (!entries.length) return false;
    if (entries.length === 1) {
      sendCompletion(token, entries[0]);
      return true;
    }
    // Named for what they ARE rather than as generic matches. These are not
    // the contents of a directory: they are the places this board already
    // knows about, which is why they can be offered when the directory itself
    // cannot be listed.
    showCompletions(entries, "places atrium knows");
    return true;
  }
  if (!entries.length) return false;

  if (entries.length === 1) {
    sendCompletion(prefix, entries[0]);
    return true;
  }
  // The longest prefix every candidate shares. Completing that much is what a
  // shell does and it is the half of Tab that needs no interface.
  let common = entries[0].name;
  for (const e of entries) {
    while (common && !e.name.toLowerCase().startsWith(common.toLowerCase())) {
      common = common.slice(0, -1);
    }
  }
  if (common.length > prefix.length) {
    sendCompletion(prefix, { name: common, dir: false });
    return true;
  }
  // Nothing more is unambiguous, so show what is there. Drawn rather than
  // sent: printing a list into the terminal would be atrium writing into a
  // runner's screen, which it has no business doing.
  showCompletions(entries);
  return true;
}

// rootsMatching offers the browse roots that start with what has been typed.
//
// `/v1/browse` with no path answers with the roots, which is how the picker
// opens. Matched case-insensitively and on either separator, because a Windows
// path gets typed with backslashes and the daemon reports forward ones.
//
// The NAME is the whole remaining path rather than one segment, so completing
// a root jumps straight to it. That is the right behaviour here: a root is a
// place the operator already works, and offering it one directory at a time
// through directories that are not themselves listable would offer nothing.
async function rootsMatching(token) {
  let roots;
  try {
    roots = (await api("/v1/browse")).entries || [];
  } catch (e) {
    return [];
  }
  const want = token.replace(/\\/g, "/").toLowerCase();
  return roots
    .filter(r => (r.path || "").toLowerCase().startsWith(want))
    .map(r => ({ name: r.path, dir: true }));
}

// sendCompletion types only the characters that are MISSING.
//
// Never a whole line, never a backspace-and-retype. Both assume the line is
// what atrium thinks it is, and that assumption is the one thing this design
// refuses to make.
function sendCompletion(prefix, entry) {
  let add = entry.name.slice(prefix.length);
  if (entry.dir) add += "/";
  if (!add) return;
  noteTyped(add.length === 1 ? add : "");
  if (add.length !== 1) {
    // Sent as one frame, which noteTyped cannot follow character by character,
    // so the buffer is caught up by hand rather than abandoned.
    typed += add;
  }
  sendInput(add);
}

// showCompletions puts the candidates on screen, over the terminal.
//
// TWO THINGS MAKE THIS READABLE and the first version had neither.
//
// It says what it is. A list appearing over a terminal with no heading is a
// thing that just happened TO you, and the first reaction is to work out what
// broke rather than to read it.
//
// And it shows what DIFFERS. Twenty three roots under `D:/worktrees/` rendered
// as twenty three full paths is a wall in which every line begins with the
// same forty characters, so the eye has nothing to sort on. The shared part is
// said once, in the heading, and each row carries only its own tail.
function showCompletions(entries, what) {
  const host = document.getElementById("term-pane") || document.body;
  let el = document.getElementById("t-complete");
  if (!el) {
    el = document.createElement("div");
    el.id = "t-complete";
    host.appendChild(el);
  }
  const shown = entries.slice(0, 60);
  const shared = sharedPrefix(shown.map(e => e.name));
  const more = entries.length > shown.length
    ? ` <span class="candmore">and ${entries.length - shown.length} more</span>` : "";

  setHTML(el,
    `<div class="candhead">${esc(entries.length)} ${esc(what || "matches")}${
      shared ? ` under <code>${esc(shared)}</code>` : ""}${more}
      <span class="candhint">keep typing to narrow, or press escape</span></div>` +
    shown.map(e =>
      `<span class="cand">${esc(e.name.slice(shared.length))}${e.dir ? "/" : ""}</span>`
    ).join(""));
  el.hidden = false;
  clearTimeout(el._t);
  // Dismissed on a timer as well as on the next keystroke, because it sits
  // over a terminal and a list that outstays its welcome is in the way.
  el._t = setTimeout(() => { el.hidden = true; }, 8000);
}

// sharedPrefix is the longest run every candidate starts with, cut back to a
// separator so the heading names a DIRECTORY rather than half a word.
//
// Without the cut back, `posture-bug` and `posture-check-proof` would share
// `posture-` and the heading would end mid-name, which reads as a truncation
// bug rather than as a common parent.
function sharedPrefix(names) {
  if (names.length < 2) return "";
  let p = names[0];
  for (const n of names) {
    while (p && !n.startsWith(p)) p = p.slice(0, -1);
  }
  const cut = Math.max(p.lastIndexOf("/"), p.lastIndexOf("\\"));
  return cut < 0 ? "" : p.slice(0, cut + 1);
}

function hideCompletions() {
  const el = document.getElementById("t-complete");
  if (el) el.hidden = true;
}

// followScrollUntil is when to stop dragging the view down with the output.
//
// SCROLLING WHEN THE INPUT LEAVES IS NOT ENOUGH, and believing it was is why
// this read as fixed while still being wrong. The scroll below happens at the
// moment the bytes are SENT. The runner has not seen them yet. What moves the
// bottom of the buffer is the echo that comes back and the prompt redrawing
// around it, and by then the scroll has already been and gone. A twenty line
// paste lands with the view about twenty lines short, which is worse than not
// scrolling at all, because it looks like it worked.
//
// So the view follows the output afterwards, until the operator scrolls (`stopFollow`). Scrolled up with nothing typed,
// the view stays. Typed, it goes to the bottom and keeps following (u-016). Not xterm's own follow alone, whose
// scrolled-up flag a scroll event nobody made can set again after a notch of the wheel.
let followScrollUntil = 0;

function stopFollow() { followScrollUntil = 0; }

// `quiet` sends the bytes without treating them as something somebody typed.
//
// For the reports xterm generates on its own: focus, blur and the mouse. They
// go to the runner like any other input and they must not move the view. See
// `isAutoReport`, and the note on the `onData` handler for what this cost.
//
// `pasted` says the bytes came from a paste gesture (the paste event, the paste
// box, right click, a drop or a pasted file's path) and starts the spinner's
// clock. Typed keys never pass it, whatever their length.
//
// Input that arrives while a big paste waits to paint is queued behind it. See
// `sendBigPaste`.
// Typed while the pane's socket is down, as through a room restart: sent, in order, once that card's socket opens.
let inputHeld = null;

function holdInput(id, d, pasted) {
  if (!inputHeld || bareId(inputHeld.id) !== bareId(id)) inputHeld = { id, keys: [] };
  inputHeld.keys.push([d, pasted]);
}

function sendHeldInput(id) {
  const h = inputHeld;
  inputHeld = null;
  if (!h || bareId(h.id) !== bareId(id)) return;
  for (const [d, pasted] of h.keys) sendInput(d, false, pasted);
}

function sendInput(text, quiet, pasted) {
  const d = String(text == null ? "" : text);
  if (!quiet && typeof composeGate === "function" && composeGate(d, pasted)) return;
  if (!quiet) {
    phoneFollow();
    if (term) term.scrollToBottom();
    followScrollUntil = Infinity;
  }
  if (!quiet && termTask && (!termSock || termSock.readyState !== WebSocket.OPEN)) { holdInput(termTask.id, d, pasted); return; }
  if (pasteHeld) { pasteHeld.push([d, quiet, pasted]); return; }
  if (pasted && !quiet) { sendPaste(d); return; }
  send({ t: "in", d });
  if (!quiet && !pasted && typeof composeNoteTyped === "function") composeNoteTyped(d);
}

// ── a paste, while it is on its way ─────────────────────
//
// A paste is one frame (see above), so the board hands it off in a single call
// and then has nothing to show until the runner answers. Over a slow link even a
// short one can be a terminal that looks like it ignored you.
//
// LANDED MEANS TWO THINGS, in order. The socket has drained, `bufferedAmount` at
// zero, so every byte has left this browser. Then the first output after that,
// which is the runner having read the pty and redrawn. Output before the drain
// does not count, because the runner cannot have read what has not left yet.
// Output after it may be something the runner was printing anyway. That is the
// accepted imprecision: the drain is exact and the echo is a good sign, and there
// is nothing closer to "the runner has it" that the board can see.
//
// Capped, because a runner that prints nothing on a paste would leave it up for
// good. At the cap it just goes: the bytes left, and waiting longer says nothing.

// Any size. What starts it is where the bytes came from, not how many there are
// (see `sendInput`). Drawn AT ONCE.
//
// WHAT ENDS IT IS THE RUNNER SHOWING THE PASTE. The room answering `in-done` only says the pty write returned,
// and a runner that is busy shows the paste seconds later, so the bar used to go while nothing had appeared. Now
// the terminal's own buffer is read each tick for what a runner prints for a paste: Claude Code's
// `[Pasted text #N +M lines]` or `[Image #N]`, or the pasted text itself when it is short, on the input line: the
// `pasteEchoRows` rows up to the cursor. One more of those than before the paste ends it at once. The cap is the
// fallback for a runner that shows nothing.
const pasteGiveUpMs = 20000;
const pasteEchoRows = 30;
const pasteEchoMarkers = /\[(Pasted text|Image) #\d+/g;

// A PASTE THE RUNNER SHOWS WITH NO MARKER. Claude Code expands a paste of the same text again into the raw text, too
// long for the needle, so no echo is ever seen. Output after the send that then goes quiet for `pasteSettleMs` is the
// runner done with it. Claude Code can leave that expanded screen half drawn, so its own redraw key follows.
const pasteSettleMs = 500;
let pasteOutAt = 0;

function pasteRepaint() {
  if (termKind !== "runner" || !termTask || termTask.runner !== "claude") return;
  sendInput("\x0c", true);
}

// A BIG PASTE LANDS LONG AFTER IT DRAINS, and nothing above sees that.
//
// Over loopback a 1MB frame drains in about 25ms and a 10MB one in about 160ms.
// The daemon reads the whole frame and only then writes it to the pty, which is
// where a big paste spends its time, so the first output after the drain is
// usually the runner redrawing while it is still reading. Ended there, the box
// was up for a frame or less, and a 1MB paste never painted it at all.
//
// And `send` itself holds the main thread, about 7ms per MB, so a box put up on
// the 20ms timer waits behind the send it is meant to cover.
//
// So every paste puts the box up FIRST and the frame leaves once it has painted.
//
// A paste frame carries an `id` and the room answers `{"t":"in-done","id":...}` once the pty write returned. That is
// logged and nothing more: the echo ends the bar.
const pasteBigAt = 256 * 1024;

// The daemon's read limit on one attach frame. A bigger one CLOSES THE SOCKET,
// the paste is lost, and the terminal reconnects. See `SetReadLimit` in
// internal/daemon/attach.go.
const pasteFrameMax = 4 << 20;

// Input that arrived while a big paste waits for its box to paint, in order, or
// null when none is waiting.
let pasteHeld = null;

// EVERY PASTE, at any size: the box goes up before anything is measured or
// sent, and the frame leaves after it has painted. The synchronous `send` holds
// the main thread, so a box raised in the same task would wait behind it.
let pasteSeq = 0;
const pasteSeqBase = Date.now().toString(36);

function sendPaste(d) {
  const big = d.length >= pasteBigAt;
  const first = d.replace(/\x1b\[20[01]~/g, "").split(/\r|\n/).map(s => s.trim()).find(Boolean) || "";
  pasteBegin(d.length, d.length <= 4000 ? first.slice(0, 30) : "");
  const f = pasteFlight;
  const sock = termSock;
  const id = f.g.id;
  f.id = id;
  pasteHeld = [];
  let gone = false;
  const go = () => {
    if (gone) return;
    gone = true;
    const s = JSON.stringify({ t: "in", d, id });
    const bytes = big ? new TextEncoder().encode(s).length : s.length;
    if (bytes > pasteFrameMax) {
      pasteHeld = null;
      pasteFlightEnd(f);
      pasteFail("paste failed: too big");
      toast("that paste is too big",`${pasteSize(bytes)}, and a terminal takes up to ${pasteSize(pasteFrameMax)} at once`);
      return;
    }
    // THE TERMINAL CHANGED UNDER IT: a switch to another card or a reconnect.
    // The paste and whatever was typed behind it belong to the one it was
    // aimed at, so none of it goes to this one.
    if (termSock !== sock) {
      pasteHeld = null;
      pasteFlightEnd(f);
      pasteFail("paste failed: the terminal changed");
      toast("that paste did not go","the terminal changed before it left");
      return;
    }
    sendFrame(s);
    lagPasteMark("sent");
    pasteLog(f.g, "sent", pasteSize(bytes));
    if (pasteFlights.has(f)) { f.sent = true; f.sentAt = Date.now(); }
    phoneFollow();
    if (term) term.scrollToBottom();
    followScrollUntil = Infinity;
    const q = pasteHeld;
    pasteHeld = null;
    for (const [d2, quiet, pasted] of q) sendInput(d2, quiet, pasted);
  };
  // After the next paint. The timer alone covers a frame that never comes.
  requestAnimationFrame(() => setTimeout(go, 0));
  setTimeout(go, 100);
}

// The newest paste in flight, or null, and every one still in flight. A second paste does not replace the first: each one
// ends on its own echo or the cap, and the bar stays up until the last has.
let pasteFlight = null;
const pasteFlights = new Set();

// One paste is done. The bar goes with the last of them.
function pasteFlightEnd(f, why) {
  clearTimeout(f.timer);
  if (!pasteFlights.delete(f)) return;
  if (pasteFlights.size) {
    pasteLog(f.g, "cleared", why || "the board");
    if (pasteFlight === f) pasteFlight = [...pasteFlights].pop();
    return;
  }
  pasteEnd(why);
}

function pasteBegin(n, needle) {
  clearTimeout(pasteWaitTimer);
  lagPasteStart("paste");
  const now = Date.now();
  const g = pasteG || pasteVia("other");
  pasteG = null;
  const f = { sock: termSock, t0: now, n, timer: 0, shown: false, sent: false, sentAt: 0, id: "", done: false,
    needle: needle || "", g,
    echoed: false, drained: false, base: 0 };
  // An older paste still waiting on its marker will put one on the line, and that one is not this paste's.
  f.base = pasteEchoCount(f) + [...pasteFlights].filter(o => !o.echoed && o.sock === f.sock).length;
  pasteFlights.add(f);
  pasteFlight = f;
  pasteShownG = g;
  pasteLog(g, "begin", `${g.how} ${pasteSize(n)}`);
  const tick = () => {
    if (!pasteFlights.has(f)) return;
    const t = Date.now();
    if (termSock !== f.sock || !f.sock || t - f.t0 > pasteGiveUpMs) { pasteFlightEnd(f, "cap"); return; }
    if (f.sent && !f.drained && f.sock.bufferedAmount === 0) { f.drained = true; lagPasteMark("drained"); }
    if (!f.shown) { f.shown = true; pasteShow(f); lagPasteMark("shown"); pasteLog(g, "bar shown"); }
    if (f.sent && !f.echoed && pasteEchoCount(f) > f.base) { f.echoed = true; pasteLog(g, "echo seen"); }
    if (f.echoed) { pasteFlightEnd(f, "echo"); return; }
    if (f.sent && pasteOutAt > f.sentAt && t - pasteOutAt >= pasteSettleMs) {
      pasteFlightEnd(f, "settled");
      pasteRepaint();
      return;
    }
    f.timer = setTimeout(tick, 50);
  };
  tick();
}

// How many times the input line shows a paste: a runner's marker for one, or its first line.
function pasteEchoCount(f) {
  if (!term) return 0;
  const b = term.buffer.active;
  const at = b.baseY + b.cursorY;
  let n = 0;
  let all = "";
  for (let y = Math.max(0, at - pasteEchoRows); y <= at; y++) {
    const row = b.getLine(y);
    if (!row) continue;
    const s = row.translateToString(true);
    n += (s.match(pasteEchoMarkers) || []).length;
    all += s;
  }
  // Every time it shows, without whitespace: a second paste of the same path joins the first's line, and the runner
  // wraps it anywhere, so one hit per row never rose and only the cap ended the bar.
  const needle = f.needle.replace(/\s+/g, "");
  if (needle) n += all.replace(/\s+/g, "").split(needle).length - 1;
  return n;
}

// `[atrium paste]`, one line per step with the paste's id and the ms since its gesture, so devtools shows whether a
// paste happened and where it stopped.
let pasteG = null;
let pasteShownG = null;

function pasteVia(how) {
  const g = { how, t0: performance.now(), id: "p" + pasteSeqBase + "." + (++pasteSeq) };
  pasteG = g;
  return g;
}

function pasteLog(g, step, extra) {
  if (g) console.debug(`[atrium paste] ${g.id} +${Math.round(performance.now() - g.t0)}ms ${step}${extra ? " " + extra : ""}`);
}

// `{"t":"in-done","id":...}`: the room's pty write returned. Logged, and not what ends the bar.
function takePasteDone(data, sock) {
  if (!data || data[0] !== "{") return false;
  let msg;
  try { msg = JSON.parse(data); } catch (e) { return false; }
  if (!msg || msg.t !== "in-done") return false;
  const f = [...pasteFlights].find(o => o.sock === sock && o.id && o.id === msg.id);
  if (f) {
    lagPasteMark("in-done");
    f.done = true;
    pasteLog(f.g, "in-done");
  }
  return true;
}

// `{"t":"in-refused","why":...}`: the room dropped typing because a new context is
// under way. Said once per key, so a held key does not stack toasts.
function takeInRefused(data) {
  if (!data || data[0] !== "{") return false;
  let msg;
  try { msg = JSON.parse(data); } catch (e) { return false; }
  if (!msg || msg.t !== "in-refused") return false;
  // The compose box keeps what was typed. A socket with no card to compose for falls back to the toast.
  if (!composeAsked()) return true;
  if (!composeRefused()) toast("Typing dropped", msg.why || "input is refused during a new context", null, "in-refused");
  return true;
}

// Reading the clipboard or uploading a file, before there are bytes to send.
// The box goes up at once, on the gesture, and the paste that follows replaces
// it without a gap. Capped like a paste, so a clipboard prompt nobody answers
// cannot leave it up.
let pasteWaitTimer = 0;
// The upload the bar is waiting on, so the cap and the bar's x can call it back instead of letting it land late.
let pasteUpload = null;
function pasteUploadStart() {
  pasteUpload = typeof AbortController === "undefined" ? null : new AbortController();
  return pasteUpload;
}
function pasteUploadAbort() {
  const c = pasteUpload;
  pasteUpload = null;
  if (c) c.abort();
}
function pasteCancel() {
  pasteUploadAbort();
  pasteEnd("cancelled");
}
function pasteWaiting(say, how) {
  lagPasteStart(how);
  if (pasteFlights.size) return;
  pasteShownG = pasteG && pasteG.how === how ? pasteG : pasteVia(how);
  showPasting(say);
  lagPasteMark("shown");
  pasteLog(pasteShownG, "bar shown", say);
  clearTimeout(pasteWaitTimer);
  pasteWaitTimer = setTimeout(() => { pasteUploadAbort(); pasteEnd("cap"); }, pasteGiveUpMs);
}

function pasteSize(n) {
  return n < 1024 ? n + "B" : n < 1024 * 1024 ? Math.round(n / 1024) + "KB" : (n / 1048576).toFixed(1) + "MB";
}

function pasteShow(f) {
  showPasting("pasting " + pasteSize(f.n));
}

// The spinner box itself, which a load of the pre-restart history wears too.
function showPasting(say) {
  const host = document.getElementById("term-pane");
  if (!host) return;
  let el = document.getElementById("t-pasting");
  if (!el) {
    el = document.createElement("div");
    el.id = "t-pasting";
    el.setAttribute("role", "status");
    host.appendChild(el);
    el.addEventListener("click", e => { if (e.target.closest(".pastex")) pasteCancel(); });
  }
  clearTimeout(pasteFailTimer);
  el.classList.remove("failed");
  setHTML(el, `<span class="shspin"></span><span>${esc(say)}</span><span class="rail"><i></i></span>` +
    `<button type="button" class="pastex" aria-label="cancel the paste">\u00d7</button>`);
  el.hidden = false;
  host.classList.add("pasting");
  placeToasts();
}

// A paste that did not leave says so in the same bar, red, for a few seconds.
let pasteFailTimer = 0;
function pasteFail(say) {
  showPasting(say);
  const el = document.getElementById("t-pasting");
  if (!el) return;
  el.classList.add("failed");
  pasteLog(pasteShownG, "fail", say);
  setHTML(el, `<span class="shspin"></span><span>${esc(say)}</span>`);
  pasteFailTimer = setTimeout(() => { if (!pasteFlights.size) pasteEnd("failed"); }, 5000);
}

// Every paste in flight ends here at once. One paste ending among others is `pasteFlightEnd`.
function pasteEnd(why) {
  pasteFlights.forEach(o => clearTimeout(o.timer));
  pasteFlights.clear();
  clearTimeout(pasteWaitTimer);
  pasteFlight = null;
  lagPasteMark("cleared"); lagPasteDone(why || "the board"); pasteLog(pasteShownG, "bar cleared", why || "the board"); pasteShownG = null;
  const el = document.getElementById("t-pasting");
  if (el) el.hidden = true;
  const host = document.getElementById("term-pane");
  if (host) host.classList.remove("pasting");
  placeToasts();
}

// Did xterm generate this by itself, rather than a person producing it.
//
// Three shapes, and all three arrive on the same channel as a keystroke:
//
//	ESC [ I            the terminal gained focus
//	ESC [ O            it lost focus
//	ESC [ < b ; x ; y M/m   a mouse report, SGR encoding, one per click
//	ESC [ M b x y      the older X10 mouse encoding
//
// Conservative on purpose. Anything not matched here is treated as typing,
// which is the direction that merely scrolls when it should not have, rather
// than swallowing a keystroke somebody meant.
function isAutoReport(d) {
  if (d === "\x1b[I" || d === "\x1b[O") return true;
  if (/^\x1b\[<\d+;\d+;\d+[Mm]$/.test(d)) return true;
  if (/^\x1b\[M/.test(d)) return true;
  return false;
}

// followScroll keeps the view at the bottom while the echo of what was just
// sent arrives. Called after every write, and a no-op for all the ones that are
// not answering something the operator did.
function followScroll() {
  if (!term || Date.now() > followScrollUntil) return;
  term.scrollToBottom();
}

// What this window can SHOW, not what it draws. A window drawing a wider pty's
// width must not report that width back, or the pty could never narrow again.
function sendResize() {
  clearTimeout(resizeSettleTimer);
  resizeSettleTimer = 0;
  if (!term) return;
  // A phone view never takes part in the pty's size. See `termPhone`.
  //
  // NOT ONE FRAME, not even one equal to the current size. Any sender enters the
  // daemon's viewers and `agreedViewport` takes the SHORTEST height, so a phone
  // that sent once would be a permanent voter and pin the pty down later. Both
  // send sites (the attach and `sendResizeSettled`) come through here.
  //
  // A phone that is the first viewer after a restart therefore sends nothing and
  // the pty stays at its launch size until a desktop attaches. That is intended.
  // Do not "fix" it by letting the phone set the first size.
  if (termPhone()) return;
  send({ t: "resize", cols: Math.max(termFitCols || term.cols, termMinCols()), rows: termFitRows || term.rows });
}

// THIS WINDOW WAS JUST USED. Two board windows can show one terminal and the pty has one size, so the room sizes it
// for the window that last had focus (or typed, which it sees for itself). Said when this window gains focus and when
// the attach opens in a focused window. A window that is not the one in front says nothing, and a phone view never
// votes (see `sendResize`). A room that does not know the frame ignores it.
function sendFocus() {
  if (!term || termPhone()) return;
  if (!document.hasFocus()) return;
  send({ t: "focus" });
}
addEventListener("focus", sendFocus);
document.addEventListener("visibilitychange", () => { if (!document.hidden) sendFocus(); });

// THE WIDTH FLOOR. A runner's terminal never goes under this many columns.
//
// Claude reprints its whole conversation at every width it passes through and
// keeps the old copy in the scrollback, so a narrow width leaves a narrow copy
// nobody can read. A pane under the floor sends the floor, draws the floor's
// width, and scrolls sideways. The room enforces the same number, so an old tab
// cannot get under it either. A shell does not reprint and is exempt. The
// number is the daemon's (`terminal_min_cols_now`), with its default until the
// settings have arrived.
function termMinCols() {
  if (termKind === "shell") return 0;
  const n = pastePrefs && Number(pastePrefs.terminal_min_cols_now);
  return n > 0 ? n : 120;
}

// Said once, the first time a pane is under the floor. Once per page, and
// never again once "do not show this again" is ticked in this browser.
const FLOOR_NOTICE = "width-floor";
let floorNoticed = false;

async function noteUnderFloor() {
  if (floorNoticed) return;
  floorNoticed = true;
  if (skippedConfirms()[FLOOR_NOTICE]) return;
  const n = termMinCols();
  await askUser({
    title: "this terminal scrolls sideways",
    body: `<p>A runner's terminal will not go narrower than <b>${n} columns</b>. A narrower window ` +
      `scrolls sideways instead.</p>` +
      `<p>A narrower claude terminal leaves a narrow copy of the conversation in the scrollback for ` +
      `good.</p>` +
      `<p><a href="#" onclick="openFloorSetting(); return false">change the floor in settings</a></p>`,
    rememberKey: FLOOR_NOTICE,
    rememberLabel: "do not show this again",
    buttons: [{ label: "got it", value: true, style: "go" }]
  });
}

// Opens the settings cog on the board pane, with the floor field in view and
// highlighted.
function openFloorSetting() {
  const ask = document.getElementById("ask");
  if (ask && ask.open) ask.close();
  document.getElementById("gear").click();
  showSettingsPane("board");
  const field = document.getElementById("s-mincols-field");
  if (!field) return;
  field.scrollIntoView({ block: "center" });
  field.classList.remove("flash");
  void field.offsetWidth;
  field.classList.add("flash");
  const box = document.getElementById("s-mincols");
  if (box) box.focus();
}

// fitTerm is `termFit.fit()`, drawing at the pty's size where that differs.
//
// The fit addon only knows this window's box. It proposes what fits, and xterm
// is sized to the larger of that and the pty's width, and the smaller of that
// and the pty's height. See `termPtyCols` and `termPtyRows`.
function fitTerm() {
  if (!term || !termFit) return;
  const dims = termFit.proposeDimensions();
  if (!dims || !(dims.cols > 0) || !(dims.rows > 0)) return;
  dims.rows = rowsInPane(dims.rows);
  termFitCols = dims.cols;
  termFitRows = dims.rows;
  // A phone draws the pty's exact grid, not what its box fits. See `termPhone`.
  if (termPhone() && termPtyCols > 0 && termPtyRows > 0) {
    if (termPtyCols !== term.cols || termPtyRows !== term.rows) {
      try { term._core._renderService.clear(); } catch (e) {}
      term.resize(termPtyCols, termPtyRows);
    }
    markWide();
    phoneZoomFit();
    return;
  }
  const floor = termMinCols();
  const cols = Math.max(dims.cols, termPtyCols, floor);
  const rows = ptyRowsFor(dims.rows);
  if (dims.cols < floor) noteUnderFloor();
  if (cols !== term.cols || rows !== term.rows) {
    // What the addon's own fit does first, so a resize does not leave stale
    // glyphs from the old grid.
    try { term._core._renderService.clear(); } catch (e) {}
    term.resize(cols, rows);
  }
  markWide();
}

// The fit addon takes the pane's border-box height as the room, so `#t-screen`'s own padding is counted as rows and the
// last row ends below the pane's clip. The rows are the ones that fit in the pane's content box.
function rowsInPane(rows) {
  const host = document.getElementById("t-screen");
  if (!host || !(host.clientHeight > 0) || typeof getComputedStyle !== "function") return rows;
  let cell = 0;
  try { cell = term._core._renderService.dimensions.css.cell.height; } catch (e) {}
  if (!(cell > 0)) return rows;
  const st = getComputedStyle(host);
  const room = host.clientHeight - (parseFloat(st.paddingTop) || 0) - (parseFloat(st.paddingBottom) || 0);
  return Math.max(1, Math.min(rows, Math.floor(room / cell + 0.001)));
}

// The rows to draw for a fit of `fit` rows: the pty's whenever the daemon has said one (t-003c). Rows follow the
// TALLEST viewer, so a pane shorter than the pty draws all of it and `markWide` clips it (`tall`). A taller pane
// keeps the grid at the top of the pane. An old room never makes the pty taller than a viewer, so there the pty's
// rows are never above the fit and `tall` never switches on.
function ptyRowsFor(fit) {
  return termPtyRows > 0 ? termPtyRows : fit;
}

// applyPtySize re-sizes the grid after the daemon said the pty's size moved.
function applyPtySize() {
  if (!term) return;
  // A kept terminal follows the pty's grid so what it parses lines up, and touches nothing on the page.
  if (termBgRun) {
    const cols = Math.max(termFitCols || term.cols, termPtyCols, termMinCols());
    const rows = ptyRowsFor(termFitRows || term.rows);
    if (cols !== term.cols || rows !== term.rows) term.resize(cols, rows);
    return;
  }
  if (termPhone() && termPtyCols > 0 && termPtyRows > 0) {
    if (termPtyCols !== term.cols || termPtyRows !== term.rows) term.resize(termPtyCols, termPtyRows);
    markWide();
    sizeTermHost();
    phoneZoomFit();
    return;
  }
  const fit = termFitCols || term.cols;
  const cols = Math.max(fit, termPtyCols, termMinCols());
  const rows = ptyRowsFor(termFitRows || term.rows);
  if (cols !== term.cols || rows !== term.rows) term.resize(cols, rows);
  markWide();
  // A row change moves the grid's height, and the host is sized to it.
  sizeTermHost();
}

// A GRID WIDER THAN THE PANE SCROLLS SIDEWAYS.
//
// `.xterm` is sized to the grid in pixels and `#t-screen` scrolls it, so the
// narrow window reads the pty's full width with a horizontal scrollbar. The fit
// addon measures `#t-screen`, not `.xterm`, so the next fit still proposes what
// the pane can show and this is not a feedback loop.
function markWide() {
  const host = document.getElementById("t-screen");
  // This terminal's own element, not the first `.xterm` in the pane: others may be kept hidden beside it.
  const el = term && term.element;
  if (!host || !el) return;
  const phone = termPhone();
  const wide = phone || (termFitCols > 0 && term.cols > termFitCols);
  host.classList.toggle("wide", wide);
  host.classList.toggle("phone", phone);
  // The vertical twin (t-003c). Never on a phone, whose grid is bottom anchored and panned by `keepCursorInView`.
  const tall = !phone && termFitRows > 0 && term.rows > termFitRows;
  host.classList.toggle("tall", tall);
  if (tall) tallClip(); else if (host.scrollTop && !phone) host.scrollTop = 0;
  if (!wide) { el.style.width = ""; return; }
  let cell = 0;
  try { cell = term._core._renderService.dimensions.css.cell.width; } catch (e) {}
  // The vertical scrollbar's room on top of the grid, the same allowance the
  // fit addon subtracts.
  el.style.width = cell ? Math.ceil(term.cols * cell + 16) + "px" : "";
}

// A GRID TALLER THAN THE PANE IS CLIPPED, and the clip follows the cursor (t-003c).
//
// Rows follow the tallest viewer, so a shorter pane draws the pty's full height. `.xterm` is sized to the grid
// (`sizeTermHost`) and `#t-screen.tall` clips it with `overflow-y: hidden`, so xterm's own scrollbar stays the only
// vertical one. The fit addon measures `#t-screen`, so it still proposes what the pane can show: no feedback loop.
//
// THE RULE (from @rnd): show the cursor row and every row below it down to the last non-blank one, as much as fits.
// Claude Code draws 2 to 4 rows under the cursor (the input box border, the status line, the mode line). If that is
// taller than the pane, the cursor row plus one wins. While xterm's own viewport is scrolled up nothing moves, so
// the wheel brings the hidden rows into view the way it does everywhere else.
//
// The scroll is set in whole rows, so it is exact against the 6px padding above the grid and needs no measuring.
function tallClip() {
  if (!term) return;
  const host = document.getElementById("t-screen");
  if (!host || !host.classList.contains("tall")) return;
  const b = term.buffer.active;
  if (b.viewportY < b.baseY) return;
  let ch = 0;
  try { ch = term._core._renderService.dimensions.css.cell.height; } catch (e) {}
  if (!ch) return;
  const pad = parseFloat(getComputedStyle(host).paddingTop) || 0;
  const show = Math.max(1, Math.floor((host.clientHeight - pad) / ch));
  let last = Math.min(b.cursorY + 1, term.rows - 1);
  for (let r = term.rows - 1; r > last; r--) {
    const line = b.getLine(b.baseY + r);
    if (line && line.translateToString(true).trim().length) { last = r; break; }
  }
  if (last - b.cursorY + 1 > show) last = Math.min(b.cursorY + 1, term.rows - 1);
  const top = Math.max(0, Math.min(term.rows - show, last - show + 1));
  const want = Math.round(top * ch);
  if (Math.abs(host.scrollTop - want) > 0.5) host.scrollTop = want;
}

// On a clipped desktop grid the helper textarea sits at the cursor (terminal.css), which the clip keeps in view, so
// a focus has nothing to scroll to. xterm moves it only on its next render, so it is moved here on every parsed
// write, and the clip is re-run at once. Also on a focus, as the last word on where the pane sits (u-017's fight).
function tallFollow() {
  if (!term) return;
  const host = document.getElementById("t-screen");
  if (!host || !host.classList.contains("tall")) return;
  phoneSyncTextarea(true);
  tallClip();
}

// A DRAG IS ONE RESIZE, not one per step.
//
// Claude Code redraws its whole conversation every time it is told a new size,
// and never clears the scrollback first. A window drag fires a fit per pixel
// step (170, 171, 172, 173, 174 columns in a recorded trace), and each one sent
// its own resize, so one drag left one full copy of the transcript in the
// scrollback per step. The operator's terminal held one message 87 times after a
// single drag.
//
// xterm still fits live, so the pane follows the mouse. Only the frame to the
// daemon waits until the size has held still for `resizeSettleMs`, and then it
// sends whatever the size is by then. The attach sends at once through
// `sendResize`, which also cancels a pending one.
const resizeSettleMs = 250;
let resizeSettleTimer = 0;

function sendResizeSettled() {
  clearTimeout(resizeSettleTimer);
  const t = term;
  resizeSettleTimer = setTimeout(() => {
    resizeSettleTimer = 0;
    // A terminal switch in the meantime attached the new one at its own size.
    if (term !== t) return;
    sendResize();
  }, resizeSettleMs);
}

// A FIT MUST NOT MOVE YOU. Scrolling up and then changing window focus used to
// put you back at the bottom.
//
// Nothing here scrolled on purpose. `fit()` works out rows and columns and
// hands them to xterm's `resize()`, and xterm clamps the viewport to the bottom
// whenever the row count changes. Anything producing a layout event runs this,
// and a focus change is one of them: a scrollbar appearing, the window manager,
// the board's own chrome settling. So a position the operator set by hand was
// thrown away by an update nobody asked for, which is the same complaint as the
// board repainting and losing the scroll, on the other surface.
//
// Two guards, and the first one covers most of it. A fit that changes nothing
// is not a resize: focus moving does not usually change the size at all, so the
// cheapest fix is to stop telling xterm about a size it already has.
//
// When the size DID change, where you were is restored, measured as DISTANCE
// FROM THE BOTTOM rather than as an absolute line. A width change reflows the
// buffer, so the line you were reading has a different index afterwards and
// there is no exact answer. The rows between you and the end are few and the
// rows above are many, so anchoring to the end is the approximation that lands
// closest to where you were looking.
//
// Being at the bottom already is left alone, because following new output is
// what anybody wants from there. `sendInput` handles the other deliberate
// exception: after you TYPE, `followScroll` keeps the view down for a moment.
// The rule the operator gave is exactly that, said from this side: stay put
// until I type.
// HOW BIG THE TEXT IN THE TERMINAL IS, and nothing else on the page.
//
// Browser zoom was the only tool and it scales the tabs, the card strip, the
// bar and every chip with it. The operator's words: "scale the font IN the
// terminal separate from the browser so that it doesn't scale the ui elements
// with the text".
//
// PER CARD, AND REMEMBERED IN THIS BROWSER. It is not on the daemon.
//
// The first version of this died with the pane, on the reasoning that it
// answers "I cannot read this right now" rather than "this is how I like
// terminals". That reasoning was fine and the implementation of it was not:
// `openTerm` builds a terminal every time you SWITCH to another session, so
// clicking a second card and coming back put the size straight back to
// fourteen. The operator's words: "changing terminals shouldn't clear it".
//
// So it is stored the way a popped-out window's size already is, keyed by
// card, in `localStorage`. Per card rather than one number for the board,
// because the original ask was per terminal and it is a real difference: one
// agent drawing wide tables and another printing a log want different answers.
//
// NOT ON THE DAEMON, which is the line that is still worth holding. This is a
// property of the screen somebody is reading, not of the work, so it has no
// business travelling to another machine or being served to a guest holding a
// share of one session.
//
// AND NOT ONE SIZE ACROSS A DESKTOP AND A PHONE. The size is the screen's, and
// a phone is a different screen: a font read comfortably on a wide monitor drew
// the runner's output about half again too big on a phone, because the two were
// sharing one stored number. `termDeviceKey` puts the phone's answer under its
// own key, so each screen keeps the size it was last read at and neither writes
// over the other.
const TERM_FONT_DEFAULT = 14;
const TERM_FONT_MIN = 8;
const TERM_FONT_MAX = 32;
let termFontSize = TERM_FONT_DEFAULT;

const termFontKey = (id) => termDeviceKey("atrium.termfont." + id);

// What this card's terminal was last read at, or the default.
//
// Guarded like `readSize` is, because a stored zero or a NaN left by an older
// shape would open a terminal at a size with no glyphs in it, which looks
// exactly like a terminal that failed to attach.
function readTermFont(id) {
  try {
    const v = Number(localStorage.getItem(termFontKey(id)));
    if (v >= TERM_FONT_MIN && v <= TERM_FONT_MAX) return Math.round(v);
  } catch (e) {}
  return TERM_FONT_DEFAULT;
}

// A FONT CHANGE IS A RESIZE, which is the part that makes this more than a
// setting. xterm measures in CELLS, so changing the size changes how many rows
// and columns fit, and that number goes to the runner.
//
// So it goes through `onTermResize` rather than fitting on its own. That
// function already does the two things this path needs and both took a while
// to get right: it ignores a fit that changed nothing, since reaching xterm's
// `resize` with the same numbers snaps a scrolled-up terminal to the bottom,
// and it restores the viewport afterwards and HOLDS it while the runner
// repaints. `check-terminal.js` rules 9 through 12 exist because of those.
// Reimplementing the fit here would be a second copy of that to get wrong.
//
// It does resize the pty for every other viewer, since `setViewport` agrees on
// the smallest attached viewport. Left that way deliberately: a terminal has
// one size, an exemption would mean the agent drawing into a width nobody is
// looking at, and the second-view refusal means it is one viewer nearly always.
function setTermFont(px) {
  if (!term) return;
  const size = Math.max(TERM_FONT_MIN, Math.min(TERM_FONT_MAX, Math.round(px || 0)));
  if (size === termFontSize) return;
  termFontSize = size;
  term.options.fontSize = size;
  // A font change resizes the grid at the SAME pixel box: more or fewer cells
  // fit. Clear the box mark `paneBoxUnchanged` keeps, or the re-fit below would
  // be skipped as a no-op and the font change would not take.
  term._atriumBox = null;
  // Written against the card rather than against the pane, so switching to
  // another session and back finds it again. See the note above `readTermFont`
  // for why that is not the same as making it a preference.
  if (termTask && termTask.id) {
    try { localStorage.setItem(termFontKey(termTask.id), String(size)); } catch (e) {}
  }
  onTermResize();
}

// Another window of this browser read this card at another size. Only the card this window is attached to follows.
prefLive("atrium.termfont.*", key => {
  if (key === null || !termTask || key !== termFontKey(termTask.id)) return;
  setTermFont(readTermFont(termTask.id));
});

// THE TERMINAL'S FONT. A face is taste, where the size answers the screen: one default per browser, and a repo or a
// card may wear another. The card wins over its repo, the repo over the default.
const TERM_FONT_DEFAULT_STACK = "'Cascadia Mono', 'Cascadia Code', 'JetBrains Mono', 'Fira Code', Consolas, " +
  "ui-monospace, monospace";
const TERM_FONT_FAMILY_KEY = "atrium.termfontfamily";
const TERM_FONT_REPOS_KEY = "atrium.termfontfamily.repos";
const TERM_FONT_CARDS_KEY = "atrium.termfontfamily.cards";
// `bundled` ships in vendor/fonts, so a phone can wear what the desktop does. `prop` is a proportional face.
const TERM_FONT_FACES = [
  { name: "JetBrains Mono", bundled: true },
  { name: "Cascadia Mono" }, { name: "Cascadia Code" }, { name: "Fira Code" }, { name: "Consolas" },
  { name: "Source Code Pro" }, { name: "IBM Plex Mono" }, { name: "Roboto Mono" }, { name: "Hack" },
  { name: "DejaVu Sans Mono" }, { name: "Liberation Mono" }, { name: "Ubuntu Mono" }, { name: "Menlo" },
  { name: "SF Mono" }, { name: "Monaco" }, { name: "Courier New" },
  { name: "Segoe UI", prop: true }, { name: "Arial", prop: true }, { name: "Helvetica", prop: true },
  { name: "Verdana", prop: true }, { name: "Tahoma", prop: true }, { name: "Trebuchet MS", prop: true },
  { name: "Georgia", prop: true }, { name: "Times New Roman", prop: true }, { name: "Inter", prop: true }
];

// The bundled face has a family of its own, so it never answers to the plain name in the board's stacks.
const termFontFamilyOf = (name) => name === "JetBrains Mono" ? "JetBrains Mono Bundled" : name;
const termFontKnown = (name) => TERM_FONT_FACES.some(f => f.name === name);

// The stored default face, or "" for the default list. Only a name this build offers is honoured.
function readTermFontFamily() {
  try {
    const v = localStorage.getItem(TERM_FONT_FAMILY_KEY);
    if (termFontKnown(v)) return v;
  } catch (e) {}
  return "";
}

// The repo or card overrides, as { key: face }.
function readTermFontMap(storeKey) {
  try {
    const m = JSON.parse(localStorage.getItem(storeKey) || "{}");
    const out = {};
    for (const k of Object.keys(m || {})) if (termFontKnown(m[k])) out[k] = m[k];
    return out;
  } catch (e) { return {}; }
}

// The face a card wears: its own, then its repo's, then the default.
function termFontFor(task) {
  if (task) {
    const own = readTermFontMap(TERM_FONT_CARDS_KEY)[task.id];
    if (own) return own;
    const repo = repoKeyOf(task);
    const rep = repo && readTermFontMap(TERM_FONT_REPOS_KEY)[repo];
    if (rep) return rep;
  }
  return readTermFontFamily();
}

// The chosen face first, then the default list behind it for the glyphs it lacks (box drawing, powerline).
function termFontStack(name) {
  return name ? "'" + termFontFamilyOf(name) + "', " + TERM_FONT_DEFAULT_STACK : TERM_FONT_DEFAULT_STACK;
}

// A bundled face is always there, and nothing loads it until it is picked. An installed face is told by drawing
// against two fallbacks: a missing one measures as the fallback does.
const termFontHave = new Map();
function termFontInstalled(f) {
  if (termFontHave.has(f.name)) return termFontHave.get(f.name);
  let ok = false;
  try {
    if (f.bundled) ok = true;
    else {
      const ctx = document.createElement("canvas").getContext("2d");
      const w = (fam) => { ctx.font = "40px " + fam; return ctx.measureText("mmmmmmmmmmlliWW0O").width; };
      ok = ["monospace", "serif"].some(base => w("'" + f.name + "', " + base) !== w(base));
    }
  } catch (e) {}
  termFontHave.set(f.name, ok);
  return ok;
}

// A face change re-measures the cell, so it is a resize exactly as a size change is, and for the same reason it goes
// through `onTermResize`. The bundled face is loaded first, or the cell is measured against the fallback.
async function setTermFontFamily(name) {
  try { localStorage.setItem(TERM_FONT_FAMILY_KEY, name); } catch (e) {}
  await applyTermFontFamily();
}
// An empty face removes the override.
async function setTermFontOverride(kind, key, name) {
  const storeKey = kind === "card" ? TERM_FONT_CARDS_KEY : TERM_FONT_REPOS_KEY;
  const m = readTermFontMap(storeKey);
  if (name) m[key] = name; else delete m[key];
  try { localStorage.setItem(storeKey, JSON.stringify(m)); } catch (e) {}
  await applyTermFontFamily();
}
async function applyTermFontFamily() {
  const stack = termFontStack(termFontFor(termTask));
  try { await document.fonts.load("14px " + stack.split(",")[0]); } catch (e) {}
  if (!term || term.options.fontFamily === stack) return;
  term.options.fontFamily = stack;
  term._atriumBox = null;
  onTermResize();
}
prefLive([TERM_FONT_FAMILY_KEY, TERM_FONT_REPOS_KEY, TERM_FONT_CARDS_KEY], () => applyTermFontFamily());

// SIZE THE GRID TO ITS ROWS. xterm draws whole rows, so the grid is
// `rows * cellHeight` and rarely the exact height of `#t-screen`: the leftover
// is up to one line, and a pty shorter than the pane adds whole rows to it.
//
// `.xterm` is sized to the grid exactly and `#t-screen`'s
// `justify-content: flex-start` parks it under the bar, so the leftover falls
// below the last row. It used to be `flex-end`, which moved the whole leftover
// above the first row: the empty band at the top of a terminal. `fit()` measures
// `#t-screen`, not `.xterm`, so writing this height back is not a feedback loop:
// the next fit proposes the same rows.
//
// Called after every fit, since both the row count (a resize) and the cell
// height (a font change) move the grid.
function sizeTermHost() {
  if (!term) return;
  const host = document.getElementById("t-screen");
  const el = term.element;
  if (!host || !el) return;
  let cell = 0;
  try { cell = term._core._renderService.dimensions.css.cell.height; } catch (e) {}
  // Nothing measured yet: leave the 100% fallback in place rather than collapse
  // the host to zero.
  if (!cell) { el.style.height = ""; return; }
  const b = term.buffer.active, atBottom = b.viewportY >= b.baseY, was = el.style.height;
  el.style.height = Math.round(term.rows * cell) + "px";
  // A taller grid clamps xterm's scrollTop before xterm grows its scroll area, and xterm reads the clamp's scroll
  // event as the operator scrolling up, so output stops following (u-016). The read clamps now, and the scroll event
  // runs before the frame's callbacks, so the bottom is put back after xterm has taken it.
  if (atBottom && el.style.height !== was) {
    void el.offsetHeight;
    const t = term;
    requestAnimationFrame(() => { if (term === t) t.scrollToBottom(); });
  }
  tallClip();
}

// A RE-FIT COSTS NOTHING WHEN THE PANE'S PIXELS DID NOT MOVE, so do not pay it.
//
// A room-set change re-renders the strip and moves the header, and both fire
// `onTermResize` through the ResizeObserver even when the terminal's own box did
// not change. `fit()` then hands xterm a `resize` to the size it already has,
// which reflows the buffer and snaps a scrolled-up pane to the bottom, and on a
// room flip it is that reflow that leaves the cursor misplaced. So skip the fit
// when the element is the size it was at the last one.
//
// The box is the one the fit addon measures, the parent of `.xterm`. `.xterm`'s
// own height is pinned to rows * cell by `sizeTermHost`, so measuring it never
// sees the pane grow or shrink in height and the last row ends up under the
// hint bar.
//
// The mark is kept ON THE TERM INSTANCE, so a freshly opened terminal (which has
// no mark yet) always fits once, and a terminal switch does not inherit the old
// one's box. Returns true when there is nothing to do.
function paneBoxUnchanged() {
  if (!term || !term.element) return false;
  const pane = term.element.parentElement || term.element;
  const box = pane.clientWidth + "x" + pane.clientHeight;
  if (term._atriumBox === box) return true;
  term._atriumBox = box;
  return false;
}

function onTermResize() {
  // The bridge is placed either way. It spans the gap between the list and
  // the pane, and that gap moves whenever anything else does, attached
  // terminal or not.
  placeTabBridge();
  if (!termFit || !term) return;
  // Skip a re-fit when the pane's pixels did not move. See `paneBoxUnchanged`.
  if (paneBoxUnchanged()) return;

  const before = term.buffer.active;
  const wasAtBottom = before.viewportY >= before.baseY;
  const fromBottom = before.baseY - before.viewportY;
  const wasCols = term.cols, wasRows = term.rows, wasFit = termFitCols, wasFitRows = termFitRows;

  fitTerm();
  // After the fit, whatever it decided: the grid may have changed rows, or the
  // cell height may have moved under a font change with the rows the same.
  sizeTermHost();
  phoneKeepSoon();

  const changed = term.cols !== wasCols || term.rows !== wasRows;
  noteScrollAct(changed ? "fit(changed)" : "fit(same)");
  // TEMPORARY, and paired with `watchScroll`. See the note there: the point is
  // to say WHO moved the viewport rather than to keep narrowing the field.
  if (scrollDebugOn()) {
    console.debug("[atrium] fit:", {
      changed, wasCols, wasRows, cols: term.cols, rows: term.rows,
      wasAtBottom, fromBottom,
      viewportY: before.viewportY, baseY: before.baseY
    });
  }
  // A resize even when the pty's size kept the grid still. See `termFitCols`.
  if (termFitCols !== wasFit || termFitRows !== wasFitRows) sendResizeSettled();
  if (!changed) return;
  if (wasAtBottom) return;
  holdScrollAt(fromBottom);
}

// HOLDING A POSITION AGAINST THE RUNNER, not just against the renderer.
//
// A single restore after the fit was not enough and the reason is not in the
// browser. Telling the runner its new size makes it REPAINT: a terminal user
// interface redraws on being told its size, and it draws with absolute cursor
// moves that put the view at the end. That output arrives over the websocket
// milliseconds later, after any `requestAnimationFrame`, and drags the viewport
// back down.
//
// So the position is re-asserted for as long as that repaint takes, rather
// than once. `followScroll` is the same idea pointing the other way: after you
// type, the view is pinned to the bottom for a moment because output is coming.
// This pins it where you left it for a moment, because output is coming.
//
// It stops at the first sign the operator moved, so it cannot fight a scroll,
// and it ends on its own so it can never hold a terminal that has been
// legitimately scrolled by something else.
const holdScrollFor = 600;
let holdUntil = 0, holdFrom = 0, holdTimer = 0;


// Focus the terminal WITHOUT the browser scrolling to it.
//
// `term.focus()` focuses xterm's hidden textarea, which sits at the cursor, and
// a browser scrolls a focused element into view. `preventScroll` is the whole
// answer for the focuses atrium performs itself, and closing the find bar is
// the one that surprised the operator: search for something above the fold,
// press escape, and the result you were reading is gone.
function focusTerm() {
  if (!term) return;
  const ta = term.textarea;
  if (ta && ta.focus) {
    ta.focus({ preventScroll: true });
    return;
  }
  term.focus();
}



// ── the phone view (t-003b) ──────────────────────────────────────────────────
//
// A PHONE IS A VIEWER THAT NEVER TAKES PART IN THE PTY'S SIZE. A pty has one
// size and every height change on Windows ConPTY ends in a repaint that can
// lose or duplicate lines in the desktop's terminal. A phone attaching, rotating
// or opening its keyboard is a height change each time, so on a phone the
// board sends no `resize` at all (`sendResize`). The daemon only counts a viewer
// once it sends one, so the pty never moves for a phone, and the `{"t":"size"}`
// frame still arrives at attach and whenever another window moves it.
//
// The grid is then exactly the pty's (`fitTerm`, `applyPtySize`), wider than the
// screen, and the pane scrolls it. It opens with the grid's width fitted to the
// screen; a pinch changes xterm's font size, and `#t-screen` scrolls the result.
// `fontSize` rather than a CSS transform, because a transform breaks xterm's
// mouse, selection and link coordinates and `markWide` already sizes `.xterm` to
// the grid in pixels.
//
// WHAT COUNTS AS A PHONE, first answer wins: the per-card override
// (`termViewMode`), then `localStorage["atrium.termphone"]` ("1" on, "0" off,
// for testing), then `termAutoPhone`: a primary pointer that is coarse AND a
// window whose shorter side is at most 700px. Not `termNarrow()`, because a
// narrow DESKTOP window must still size the pty, and never the user agent.
const TERM_PHONE_KEY = "atrium.termphone";
const termViewKey = (id) => "atrium.termview." + id;

// The per-terminal override, "desktop" (watch at desktop size, the phone view) or
// "fit" (fit this screen, which sends resizes and joins the size vote), or "".
function termViewMode() {
  try { return localStorage.getItem(termViewKey(termTask && termTask.id)) || ""; } catch (e) { return ""; }
}

// Touch-first AND narrow, never the user agent. The narrow test uses the shorter
// side of the window so rotating a phone does not change the answer.
function termAutoPhone() {
  const mm = window.matchMedia;
  return !!(mm && mm.call(window, "(pointer: coarse)").matches &&
    Math.min(window.innerWidth, window.innerHeight) <= 700);
}

function termPhone() {
  const m = termViewMode();
  if (m === "desktop") return true;
  if (m === "fit") return false;
  try {
    const f = localStorage.getItem(TERM_PHONE_KEY);
    if (f === "1") return true;
    if (f === "0") return false;
  } catch (e) {}
  return termAutoPhone();
}

// The one button that changes the mode. "Fit this screen" sends resizes and joins
// the size vote, which is what brings item 74 back while another window is
// watching. THE BOARD CANNOT TELL whether another viewer is attached (the attach
// carries no viewer count), so the warning is always shown and never greyed.
function toggleTermView() {
  if (!termTask) return;
  const to = termPhone() ? "fit" : "desktop";
  try { localStorage.setItem(termViewKey(termTask.id), to); } catch (e) {}
  // A reload drops this window's vote on the daemon: a viewer stays counted
  // until its socket closes.
  location.reload();
}

function syncTermViewButton() {
  const row = document.getElementById("t-view");
  if (!row) return;
  const coarse = !!(window.matchMedia && window.matchMedia("(pointer: coarse)").matches);
  row.hidden = !(coarse || termViewMode());
  const b = document.getElementById("t-view-btn");
  if (b) b.textContent = termPhone() ? "fit this screen" : "watch at desktop size";
}

const PHONE_FONT_MIN = 2;
const PHONE_INT_HOLD_MS = 600;
const PHONE_FONT_MAX = 32;
const termZoomKey = (id) => termDeviceKey("atrium.termzoom." + id);

// The zoom this card was last read at on this phone, or 0 for "fit the width".
function readPhoneZoom() {
  try {
    const v = Number(localStorage.getItem(termZoomKey(termTask && termTask.id)));
    if (v >= PHONE_FONT_MIN && v <= PHONE_FONT_MAX) return v;
  } catch (e) {}
  return 0;
}

function phoneCellWidth() {
  try { return term._core._renderService.dimensions.css.cell.width || 0; } catch (e) { return 0; }
}

// Sets the font and re-lays the grid out. The grid's cols and rows do not change.
function phoneSetFont(px) {
  if (!term) return;
  const size = Math.max(PHONE_FONT_MIN, Math.min(PHONE_FONT_MAX, Math.round(px * 100) / 100));
  if (size === term.options.fontSize) return;
  term.options.fontSize = size;
  markWide();
  sizeTermHost();
}

prefLive("atrium.termzoom.*", key => {
  if (key === null || !termTask || !term || key !== termZoomKey(termTask.id)) return;
  const z = readPhoneZoom();
  if (z && termPhone()) phoneSetFont(z);
});

// The font at which the grid's whole width fits the screen, or 0 if unmeasured.
function phoneFitFont() {
  const host = document.getElementById("t-screen");
  const cell = phoneCellWidth();
  if (!host || !term || !cell || !term.cols) return 0;
  // `markWide` adds 16px for the vertical scrollbar.
  const room = host.clientWidth - 16;
  return room > 0 ? term.options.fontSize * room / (term.cols * cell) : 0;
}

// The zoom a card opens at: the whole width in landscape, and in portrait about 60
// columns across (about 11px) rather than a thumbnail of all of them.
function phoneDefaultFont(fitAll) {
  const portrait = window.innerHeight > window.innerWidth;
  if (!portrait || !term || term.cols <= 60) return fitAll;
  return Math.min(PHONE_FONT_MAX, Math.max(fitAll, fitAll * term.cols / 60));
}

// Called whenever the grid's size or the pane's box moved. Unless the reader has
// zoomed this card, keep the grid's width fitted to the screen.
function phoneZoomFit() {
  if (!term || !termPhone() || phonePinch) return;
  const zoom = readPhoneZoom();
  if (zoom) { phoneSetFont(zoom); return; }
  // The cell width is not linear in the font (letter spacing is fixed pixels),
  // and is only known after a layout at that font, so it converges in a few
  // passes.
  let all = 0;
  for (let i = 0; i < 6; i++) {
    const f = phoneFitFont();
    if (!f) return;
    all = f;
    if (Math.abs(f - term.options.fontSize) < 0.02) break;
    phoneSetFont(f);
  }
  // Fitted to the width. Portrait then opens larger, at about 60 columns across.
  const want = phoneDefaultFont(all);
  if (want > all + 0.02) phoneSetFont(want);
}

// KEEP THE CURSOR ROW, plus one, INSIDE THE VISUAL VIEWPORT. Standalone: it takes
// the pan container and the terminal and reads nothing else of the board.
//
// The on-screen keyboard shrinks `visualViewport` and not the layout, and nothing
// may resize (a resize moves the pty), so the rows under the keyboard are reached
// by scrolling the pan container. It gets bottom padding for the part of it the
// keyboard covers, or the last rows could never scroll clear of it.
// Where this code last left the pane, so its own scroll event is recognised and is not read as the reader.
let phoneOwn = { l: 0, t: 0 };

// Where the grid's first row is on screen, in viewport px. The grid is bottom anchored on a phone (u-023, margin-top
// auto in phone.css), so a pane taller than the grid leaves the spare height ABOVE it and the offset is not the pane's
// padding. It is read from the grid element itself, which already includes the pan.
function phoneGridTop(host, hostBox) {
  const x = host.querySelector(".xterm");
  if (x) return x.getBoundingClientRect().top;
  return hostBox.top + (parseFloat(getComputedStyle(host).paddingTop) || 0) - host.scrollTop;
}

function keepCursorInView(host, t, noPan) {
  if (!host || !t) return;
  const b = t.buffer.active;
  if (b.viewportY < b.baseY) return;
  let cw = 0, ch = 0;
  try {
    const d = t._core._renderService.dimensions.css.cell;
    cw = d.width; ch = d.height;
  } catch (e) {}
  if (!cw || !ch) return;
  const vv = window.visualViewport;
  const hostBox = host.getBoundingClientRect();
  const visTop = Math.max(hostBox.top, vv ? vv.offsetTop : 0);
  const visBottom = Math.min(hostBox.bottom, vv ? vv.offsetTop + vv.height : window.innerHeight);
  const covered = Math.max(0, hostBox.bottom - visBottom);
  // Plus the cursor row and the one below it, which the last row needs too.
  const pad = (covered ? Math.ceil(covered + ch * 2) : 0) + "px";
  if (host.style.paddingBottom !== pad) host.style.paddingBottom = pad;
  // The pane's own top padding, then the rows above the cursor.
  if (noPan) return;
  const rowTop = phoneGridTop(host, hostBox) + b.cursorY * ch;
  const rowBottom = rowTop + ch * 2;
  if (rowBottom > visBottom) host.scrollTop += rowBottom - visBottom;
  else if (rowTop < visTop) host.scrollTop -= visTop - rowTop;
  const colLeft = hostBox.left + b.cursorX * cw - host.scrollLeft;
  if (colLeft + cw > hostBox.right) host.scrollLeft += colLeft + cw - hostBox.right;
  else if (colLeft < hostBox.left) host.scrollLeft -= hostBox.left - colLeft;
  phoneOwn = { l: host.scrollLeft, t: host.scrollTop };
}

// WHY THE PHONE BOUNCED (u-017). Focusing a terminal scrolls its helper textarea into view, and
// terminal.css parked that textarea at the grid's top-left. Panned to the cursor, that corner is off
// screen, so the browser scrolled `#t-screen` (and the page) back to the top, then this keep scrolled to
// the cursor again, and the visualViewport resize/scroll those caused re-ran it, every frame. Three
// rules stop it: the textarea sits AT the cursor on a phone (terminal.css), so there is nothing to
// scroll to; the keep acts only when the cursor row or the visible box CHANGED (`phoneKeepKey`), so it
// never answers its own scroll; and the page itself is held at 0 (`phonePageHold`).
// xterm moves its helper textarea to the cursor only when it next renders, a frame after the write. A focus
// in that gap would scroll to a stale row, so it is moved here, synchronously, on every parsed write.
function phoneSyncTextarea(tall) {
  if (!term || !term.textarea || (!tall && !termPhone())) return;
  try {
    const d = term._core._renderService.dimensions.css.cell, b = term.buffer.active;
    if (!d.width || !d.height) return;
    const ta = term.textarea, top = Math.round(b.cursorY * d.height) + "px", left = Math.round(b.cursorX * d.width) + "px";
    if (ta.style.top !== top) ta.style.top = top;
    if (ta.style.left !== left) ta.style.left = left;
  } catch (e) {}
}

// MANUAL PAN STATE (u-017b). `phoneTouching`: a finger is on the pane. `phoneManual`: the reader scrolled it
// by hand, so the cursor follow is off until `phoneFollow`: typing, the key bar, a paste, a tap on the round
// down button (#t-follow), or panning back to within about one row of the cursor (u-023, the chat-app pattern).
let phoneTouching = false, phoneManual = false, phoneManualPos = null;
// The absolute cursor line when the reader panned away, so the button can count the lines that arrived since.
let phoneAwayAt = -1;

// The pane opened another card or detached: the pan state belongs to the card it was made on.
function phoneManualReset() {
  phoneTouching = false; phoneManual = false; phoneManualPos = null; phoneAwayAt = -1;
  phoneOwn = { l: 0, t: 0 }; phoneKeepKey = "";
  phoneFollowChip(false);
}

// The round down button. Shown only while a manual pan has the cursor out of view, with a small count of the lines
// that arrived since. No arg or false hides it and forgets the count.
function phoneFollowChip(on, count) {
  const c = document.getElementById("t-follow");
  if (!c) return;
  c.hidden = !on;
  const n = c.querySelector(".n");
  if (!on) { if (n) n.hidden = true; return; }
  const k = count || 0;
  if (n) { n.hidden = k < 1; n.textContent = k > 99 ? "99+" : String(k); }
  c.setAttribute("aria-label", k > 0 ? "back to the cursor, " + k + " new lines" : "back to the cursor");
}

// How far the cursor cell lies outside the visible part of the pane, in px (0 while it is inside). Vertical or
// horizontal, whichever is bigger: a reader panned sideways to read a wide line is away from the cursor too.
function phoneCursorGap(host) {
  if (!term) return 0;
  let cw = 0, ch = 0;
  try { const d = term._core._renderService.dimensions.css.cell; cw = d.width; ch = d.height; } catch (e) {}
  if (!cw || !ch) return 0;
  const b = term.buffer.active, hb = host.getBoundingClientRect();
  const vv = window.visualViewport;
  const top = Math.max(hb.top, vv ? vv.offsetTop : 0), bottom = Math.min(hb.bottom, vv ? vv.offsetTop + vv.height : window.innerHeight);
  const rowTop = phoneGridTop(host, hb) + b.cursorY * ch;
  const colLeft = hb.left + b.cursorX * cw - host.scrollLeft;
  const dy = Math.max(0, top - (rowTop + ch), rowTop - bottom);
  const dx = Math.max(0, hb.left - (colLeft + cw), colLeft - hb.right);
  return Math.max(dy, dx);
}

// Runs on a manual pan and on output while panned away. Within about one row of the cursor follow resumes by itself,
// otherwise the button shows with the count of new lines.
function phoneFollowUpdate(panned) {
  if (!phoneManual || !term) return;
  const host = document.getElementById("t-screen");
  if (!host) return;
  const b = term.buffer.active, abs = b.baseY + b.cursorY;
  if (phoneAwayAt < 0) phoneAwayAt = abs;
  let ch = 0;
  try { ch = term._core._renderService.dimensions.css.cell.height; } catch (e) {}
  const gap = phoneCursorGap(host);
  // Only the reader's own pan may resume the follow. Output alone just updates the button.
  if (panned && gap <= (ch || 20)) { phoneFollow(true); return; }
  if (gap <= 0) { phoneFollowChip(false); return; }
  phoneFollowChip(true, Math.max(0, abs - phoneAwayAt));
}

// The reader typed or tapped follow: the cursor is followed again, and brought into view now.
// `smooth`: the tap on the button animates back to the cursor. Nothing is ever resized.
function phoneFollow(smooth) {
  if (!phoneManual) return;
  phoneManual = false; phoneManualPos = null; phoneAwayAt = -1;
  phoneFollowChip(false);
  // keepCursorInView returns while xterm's own viewport is above the bottom, so bring it down first (u-023).
  try { if (term) term.scrollToBottom(); } catch (e) {}
  const host = document.getElementById("t-screen");
  if (smooth === "tap" && host) {
    host.style.scrollBehavior = "smooth";
    setTimeout(() => { host.style.scrollBehavior = ""; }, 600);
  }
  phoneKeepSoon(true);
}

// The reader moved the pane. A scroll that is exactly where this code left it is its own echo.
function phoneManualScroll(host) {
  if (!termPhone()) return;
  if (!phoneManual && host.scrollLeft === phoneOwn.l && host.scrollTop === phoneOwn.t) return;
  // Once the pan is manual EVERY scroll that is not our echo updates the remembered spot, touching or not:
  // a fling keeps scrolling after touchend, and a focus must restore where it ended, not where it began.
  if (!phoneTouching && !phoneManual) return;
  phoneManual = true;
  phoneManualPos = { l: host.scrollLeft, t: host.scrollTop };
  phoneFollowUpdate(true);
}

function wirePhonePan() {
  const host = document.getElementById("t-screen");
  if (!host || host._phonePan) return;
  host._phonePan = true;
  host.addEventListener("touchstart", () => { phoneTouching = true; }, { passive: true });
  const up = () => { phoneTouching = false; };
  host.addEventListener("touchend", up, { passive: true });
  host.addEventListener("touchcancel", up, { passive: true });
  host.addEventListener("scroll", () => phoneManualScroll(host), { passive: true });
  // a wheel or trackpad (the desktop-size override on a laptop) is a reader panning too
  host.addEventListener("wheel", () => { phoneTouching = true; requestAnimationFrame(() => { phoneManualScroll(host); phoneTouching = false; }); }, { passive: true });
  // In .term-body, whose bottom is the screen's, so the chip rides just above the phone key bar (and in full
  // screen) without a measurement.
  const pane = host.parentElement;
  if (pane && !document.getElementById("t-follow")) {
    const c = document.createElement("button");
    c.id = "t-follow"; c.type = "button"; c.hidden = true;
    c.setAttribute("aria-label", "back to the cursor");
    c.innerHTML = '<span class="arrow" aria-hidden="true">\u2193</span><span class="n" hidden></span>';
    c.addEventListener("pointerdown", (e) => e.preventDefault());
    c.addEventListener("click", () => phoneFollow("tap"));
    pane.appendChild(c);
  }
  // A focus scroll the browser did for the textarea must not move a pan the reader chose.
  document.addEventListener("focusin", (e) => {
    if (!phoneManual || !phoneManualPos || !e.target || !e.target.classList || !e.target.classList.contains("xterm-helper-textarea")) return;
    requestAnimationFrame(() => {
      if (!phoneManual || !phoneManualPos) return;
      host.scrollLeft = phoneManualPos.l; host.scrollTop = phoneManualPos.t;
      phoneOwn = { l: host.scrollLeft, t: host.scrollTop };
    });
  });
}

let phoneKeepKey = "";
function phoneKeepCursor(force) {
  if (!term || !termPhone()) return;
  const host = document.getElementById("t-screen");
  if (!host) return;
  const vv = window.visualViewport;
  const hb = host.getBoundingClientRect();
  const b = term.buffer.active;
  const key = [b.cursorY, b.cursorX, b.viewportY, b.baseY, term.rows, term.options.fontSize,
    Math.round(hb.top), Math.round(hb.bottom), Math.round(hb.left), Math.round(hb.right),
    vv ? Math.round(vv.offsetTop) + "," + Math.round(vv.height) : ""].join("|");
  if (!force && key === phoneKeepKey) return;
  phoneKeepKey = key;
  // A MANUAL PAN WINS (u-017b). While a finger is down, and after the reader has panned by hand, the pane
  // is never moved (only its bottom padding is kept). It follows the cursor again only on the reader's input
  // (`phoneFollow`), never on output.
  keepCursorInView(host, term, phoneTouching || phoneManual);
  if (phoneManual) phoneFollowUpdate();
}

let phoneKeepQueued = false, phoneKeepForce = false;
function phoneKeepSoon(force) {
  if (!termPhone()) return;
  if (force === true) phoneKeepForce = true;
  if (phoneKeepQueued) return;
  phoneKeepQueued = true;
  requestAnimationFrame(() => {
    const f = phoneKeepForce;
    phoneKeepQueued = false; phoneKeepForce = false;
    phoneKeepCursor(f);
  });
}

// The page never scrolls in the terminal view: only `#t-screen` does. A browser's scroll to a focused
// element can still move the overflow:hidden page, which on iOS shows as the top of the board with the
// terminal gone. Undo it, writing only when it is off zero so it cannot loop.
function phonePageHold() {
  if (!termPhone()) return;
  const t = document.getElementById("terms");
  if (!t || t.hidden) return;
  const se = document.scrollingElement;
  if (window.scrollX || window.scrollY || (se && (se.scrollTop || se.scrollLeft))) window.scrollTo(0, 0);
  if (document.body.scrollTop || document.body.scrollLeft) { document.body.scrollTop = 0; document.body.scrollLeft = 0; }
}

// TAP TO POSITION THE CURSOR (u-017c). A tap on a cell of the input moves the cursor there by sending arrow
// keys, the way xterm's altClickMovesCursor does, in ONE `sendInput` so the runner sees a single frame.
//
// WHERE THE INPUT IS: Claude Code draws it between two horizontal rules (rows of ─), its first row starting
// with a prompt marker ("> ") and every wrapped row indented by the same width. From the cursor row, walk up to
// the rule above and down to the rule below; the input is the rows between them. No rule found on either side,
// or no marker on the first row: the answer is "not an input" and a tap does nothing. Output above the rule is
// never touched, so there a tap stays a pan or a select.
//
// WHERE THE TEXT ENDS on a row: xterm's own trimmed row text (trailing blanks are not text), never less than
// the prompt width and never less than the cursor on the cursor's row. A tap past it lands on its end. The
// arrow count is in CHARACTERS: a wide glyph fills two cells and is one arrow.
//
// ROWS: only the cursor's own row. A tap on another row sends NOTHING, not Up/Down and not Left/Right either
// (they would be counted from the wrong row). The daemon's line tracker (typedLine) cannot know what Up/Down do
// (history recall), so it marks the line "unsure", and an unsure line HOLDS every queued say until it is
// cleared. A stray tap must not hold every message to the session.
const PHONE_TAP_MOVE = 10, PHONE_TAP_MS = 400;
const phoneRuleRow = (t) => { const x = t.replace(/\s+/g, ""); return x.length >= 8 && (x.match(/─/g) || []).length >= x.length * 0.8; };

function phoneTapKeys(row, col) {
  if (!term) return "";
  const b = term.buffer.active;
  if (b.viewportY < b.baseY || term.hasSelection()) return "";
  const line = (r) => b.getLine(b.viewportY + r);
  const text = (r) => { const l = line(r); return l ? l.translateToString(true) : ""; };
  const cy = b.cursorY;
  let up = -1, down = -1;
  for (let r = cy - 1; r >= 0; r--) if (phoneRuleRow(text(r))) { up = r; break; }
  for (let r = cy + 1; r < term.rows; r++) if (phoneRuleRow(text(r))) { down = r; break; }
  if (up < 0 || down < 0) return "";
  const first = up + 1, last = down - 1;
  if (row < first || row > last || cy < first || cy > last) return "";
  const m = /^\s*[>❯›]\s/.exec(text(first));
  if (!m) return "";
  const pre = m[0].length;
  const endOf = (r) => Math.max(pre, text(r).length, r === cy ? b.cursorX : 0);
  if (row !== cy) return "";
  const chars = (r, from, to) => {
    const l = line(r); let n = 0;
    for (let i = Math.min(from, to); i < Math.max(from, to); i++) {
      const c = l && l.getCell(i);
      if (!c || c.getWidth() !== 0) n++;
    }
    return n;
  };
  const target = Math.max(pre, Math.min(col, endOf(row)));
  const app = !!(term.modes && term.modes.applicationCursorKeysMode);
  const key = (c) => (app ? "\x1bO" : "\x1b[") + c;
  const from = b.cursorX;
  const n = chars(row, from, target);
  return n ? key(target < from ? "D" : "C").repeat(n) : "";
}

function wirePhoneTap() {
  const host = document.getElementById("t-screen");
  if (!host || host._phoneTap) return;
  host._phoneTap = true;
  let t0 = null;
  host.addEventListener("touchstart", (e) => {
    t0 = e.touches.length === 1 ? { x: e.touches[0].clientX, y: e.touches[0].clientY, t: performance.now(),
      l: host.scrollLeft, tp: host.scrollTop } : null;
  }, { passive: true });
  host.addEventListener("touchmove", (e) => {
    if (!t0) return;
    if (e.touches.length !== 1 || Math.hypot(e.touches[0].clientX - t0.x, e.touches[0].clientY - t0.y) > PHONE_TAP_MOVE) t0 = null;
  }, { passive: true });
  host.addEventListener("touchend", (e) => {
    const s = t0; t0 = null;
    if (!s || !term || !termPhone() || phonePinch || e.touches.length) return;
    if (performance.now() - s.t > PHONE_TAP_MS || host.scrollLeft !== s.l || host.scrollTop !== s.tp) return;
    const scr = term.element && term.element.querySelector(".xterm-screen");
    let cw = 0, ch = 0;
    try { const d = term._core._renderService.dimensions.css.cell; cw = d.width; ch = d.height; } catch (err) {}
    if (!scr || !cw || !ch) return;
    const r = scr.getBoundingClientRect();
    const col = Math.floor((s.x - r.left) / cw), row = Math.floor((s.y - r.top) / ch);
    if (col < 0 || row < 0 || row >= term.rows || col >= term.cols) return;
    const keys = phoneTapKeys(row, col);
    if (keys) sendInput(keys, false);
  }, { passive: true });
}

// Pinch: two fingers change the font by the ratio of their distance, and the
// point between them stays under the fingers. One finger is left to the browser,
// which scrolls the nearest scroller (xterm's history, then `#t-screen`).
let phonePinch = null;
function wirePhonePinch() {
  const host = document.getElementById("t-screen");
  if (!host || host._phonePinch) return;
  host._phonePinch = true;
  const dist = (t) => Math.hypot(t[0].clientX - t[1].clientX, t[0].clientY - t[1].clientY);
  host.addEventListener("touchstart", (e) => {
    if (!termPhone() || !term || e.touches.length !== 2) { phonePinch = null; return; }
    phonePinch = { d: dist(e.touches) || 1, font: term.options.fontSize };
  }, { passive: true });
  host.addEventListener("touchmove", (e) => {
    if (!phonePinch || e.touches.length !== 2 || !term) return;
    e.preventDefault();
    const box = host.getBoundingClientRect();
    const mx = (e.touches[0].clientX + e.touches[1].clientX) / 2 - box.left;
    const my = (e.touches[0].clientY + e.touches[1].clientY) / 2 - box.top;
    const fx = (host.scrollLeft + mx) / (host.scrollWidth || 1);
    const fy = (host.scrollTop + my) / (host.scrollHeight || 1);
    phoneSetFont(phonePinch.font * dist(e.touches) / phonePinch.d);
    host.scrollLeft = fx * host.scrollWidth - mx;
    host.scrollTop = fy * host.scrollHeight - my;
  }, { passive: false });
  const end = (e) => {
    if (!phonePinch || e.touches.length >= 2) return;
    phonePinch = null;
    if (termTask && termTask.id && term) {
      try { localStorage.setItem(termZoomKey(termTask.id), String(term.options.fontSize)); } catch (err) {}
    }
  };
  host.addEventListener("touchend", end, { passive: true });
  host.addEventListener("touchcancel", end, { passive: true });
}

// The key bar. A phone keyboard has no Esc or arrows, and Claude Code's menus
// (a question with choices, plan approval, /resume, interrupt) need them. Keys go
// through `sendInput`, the path a typed key takes; ctrl-c is the signal frame.
function phoneKey(name) {
  if (!term) return;
  const app = !!(term.modes && term.modes.applicationCursorKeysMode);
  const arrow = (c) => (app ? "\x1bO" : "\x1b[") + c;
  const keys = {
    esc: "\x1b", up: arrow("A"), down: arrow("B"), right: arrow("C"), left: arrow("D"),
    tab: "\t", btab: "\x1b[Z", enter: "\r"
  };
  if (name === "int") { send({ t: "signal", s: "int" }); return; }
  if (keys[name] != null) sendInput(keys[name], false);
}

function wirePhoneKeys() {
  const bar = document.getElementById("t-keys");
  if (!bar || bar._wired) return;
  bar._wired = true;
  // A tap must not move focus, or the on-screen keyboard opens or closes.
  const hold = (e) => e.preventDefault();
  bar.addEventListener("pointerdown", hold);
  bar.addEventListener("mousedown", hold);
  // EVERY key is one pointer press with capture, so the press stays ours if the finger drifts off the key, and
  // it is cancelled by a drag past 10px or by the browser taking the touch. Held PHONE_LABEL_MS (400) it shows
  // the key's name in words (its aria-label) in a bubble above it, and that press is a question, not a key: the
  // click that follows the release is swallowed. A short tap sends the key as before. ctrl-c interrupts a turn,
  // so a stray tap must not: it fires once at PHONE_INT_HOLD_MS (600, after its label is up) and never again
  // however long it is held, and a short tap does nothing (the click handler skips `int`).
  let pressTimer = 0, intTimer = 0, pressId = -1, pressX = 0, pressY = 0, pressBtn = null, swallow = false;
  const pressEnd = () => {
    clearTimeout(pressTimer); clearTimeout(intTimer); pressTimer = intTimer = 0; pressId = -1;
    if (pressBtn) pressBtn.classList.remove("hold");
    pressBtn = null; phoneKeyLabel(null);
  };
  bar.addEventListener("pointerdown", (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    pressEnd(); swallow = false;
    pressId = e.pointerId; pressX = e.clientX; pressY = e.clientY; pressBtn = b;
    try { b.setPointerCapture(e.pointerId); } catch (err) {}
    const isInt = b.dataset.key === "int";
    if (isInt) b.classList.add("hold");
    pressTimer = setTimeout(() => { pressTimer = 0; swallow = true; phoneKeyLabel(b); }, PHONE_LABEL_MS);
    if (isInt) intTimer = setTimeout(() => {
      intTimer = 0; swallow = true; const k = pressBtn; pressEnd(); if (k) k.blur(); phoneKey("int");
    }, PHONE_INT_HOLD_MS);
  });
  bar.addEventListener("pointermove", (e) => {
    if (e.pointerId !== pressId) return;
    if (Math.hypot(e.clientX - pressX, e.clientY - pressY) > 10) { swallow = true; pressEnd(); }
  });
  for (const ev of ["pointerup", "pointercancel", "lostpointercapture"]) bar.addEventListener(ev, (e) => {
    if (e.pointerId === pressId || ev === "pointercancel") {
      if (ev === "pointercancel") swallow = true;
      pressEnd();
    }
  });
  // The browser's own long press on a key (a context menu, a callout) is not what a held key means.
  bar.addEventListener("contextmenu", (e) => e.preventDefault());
  // A press that showed its label, or slid off, or fired ^C, sends nothing on release. Capture phase so it
  // also stops the attach key's own onclick.
  bar.addEventListener("click", (e) => {
    if (!swallow) return;
    swallow = false; e.preventDefault(); e.stopPropagation();
    const b = e.target.closest("button"); if (b) b.blur();
  }, true);
  bar.addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.dataset.key && b.dataset.key !== "int") phoneKey(b.dataset.key);
    b.blur();
  });
}

// The long press label: one bubble, made on first use, fixed above the key and clamped to 8px from either edge
// of the viewport so a key at the end of the bar cannot push it off screen. `null` hides it.
const PHONE_LABEL_MS = 400;
function phoneKeyLabel(btn) {
  let el = document.getElementById("t-keylabel");
  if (!btn) { if (el) el.classList.remove("on"); return; }
  if (!el) {
    el = document.createElement("div");
    el.id = "t-keylabel"; el.setAttribute("aria-hidden", "true");
    document.body.appendChild(el);
  }
  el.textContent = btn.getAttribute("aria-label") || btn.textContent;
  el.classList.add("on");
  popFit(el, btn, { prefer: "above", align: "center", gap: 8 });
}

// THE KEYBOARD SIZES THE LAYOUT (u-019). `--vvh` and `--vvt` are the visual viewport's height and offset, and the
// phone layout (`body.term-phone`, `body.term-full`, phone.css) is that tall, so the key bar stays just above the
// keyboard. Set on a visualViewport RESIZE only, once per frame, and never on its scroll: a scroll is the page
// being panned under the keyboard, not a new height, and answering it would refit for nothing.
let phoneVVQueued = false, phoneVVLast = "";
function phoneVVSoon() {
  if (phoneVVQueued) return;
  phoneVVQueued = true;
  requestAnimationFrame(() => {
    phoneVVQueued = false;
    const vv = window.visualViewport;
    if (!vv) return;
    const v = Math.round(vv.height) + "|" + Math.round(vv.offsetTop);
    if (v === phoneVVLast) return;
    phoneVVLast = v;
    const st = document.documentElement.style;
    st.setProperty("--vvh", Math.round(vv.height) + "px");
    st.setProperty("--vvt", Math.round(vv.offsetTop) + "px");
    phoneKeepCursor();
  });
}

// u-023: on a phone "fit this screen" sits in the tray (the terminal bar), not under the key bar. A desktop keeps it in
// the footer, where it always was.
function phoneFitPlace(phone) {
  const v = document.getElementById("t-view"), bar = document.querySelector(".term-bar"), foot = document.querySelector(".term-foot");
  if (!v || !bar || !foot) return;
  if (phone && v.parentElement !== bar) bar.appendChild(v);
  else if (!phone && v.parentElement === bar) foot.insertBefore(v, document.getElementById("t-typing") || null);
}

// The soft keyboard belongs to the composer on a phone. `inputmode="none"` keeps it from opening for xterm's
// textarea, which stays focusable so a hardware keyboard still types into the terminal. See js/tcompose.js.
function phoneInputMode() {
  if (!term || !term.textarea) return;
  if (termPhone()) term.textarea.setAttribute("inputmode", "none");
  else term.textarea.removeAttribute("inputmode");
}

function syncPhoneView() {
  document.body.classList.toggle("term-phone", termPhone());
  phoneFitPlace(termPhone());
  if (typeof tcomposeSync === "function") tcomposeSync();
  phoneInputMode();
  syncTermViewButton();
  keepEnforce();
  if (window.visualViewport && !window._phoneVV) {
    window._phoneVV = true;
    phoneVVSoon();
    window.visualViewport.addEventListener("resize", () => { phoneVVSoon(); phoneKeepSoon(); });
    window.visualViewport.addEventListener("scroll", () => { phonePageHold(); phoneKeepSoon(); });
    window.addEventListener("scroll", phonePageHold, { passive: true });
    // A tap focuses the terminal: whatever the browser scrolled for it, put the cursor back in view.
    document.addEventListener("focusin", (e) => {
      if (e.target && e.target.classList && e.target.classList.contains("xterm-helper-textarea")) {
        phonePageHold(); phoneKeepSoon(true);
      }
    });
  }
  wirePhoneKeys();
  wirePhonePinch();
  wirePhonePan();
  wirePhoneTap();
  if (term) { markWide(); phoneZoomFit(); sizeTermHost(); }
}
