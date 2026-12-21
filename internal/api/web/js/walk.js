// The walk drawer: a fixed list of items an agent produced, a rail beside the terminal, and one item at a time.
//
// The drawer sits BESIDE the one xterm in the terms view and never builds a
// second one, so every guard `openTerm` has still applies and a popped-out `#term=` window gets the drawer too.
//
// TWO HALVES, deliberately. The `dock*` functions are the drawer and the rail: open and close, the poll, the
// selection, `j` `k` `g`, the progress bar. A TENANT supplies the rest: how to tell a card is one, where its items
// come from, how one is drawn, and what a key does. The walk is the first tenant (`walkTenant`, further down).
// Open Questions (u-004) is meant to be the second, with its own source, renderer and respond action, and must not
// need this half rewritten. Do not build it here.
//
// WHERE STATE LIVES. Walk state is a `Walk:` line in each finding file, never the store. The walker reads the
// same file, the line survives a renumbering, and it sits under Evidence so it is never copied into a comment.
// Every write goes through `PUT files/text` carrying the hash it read, which is the daemon's refusal of a stale
// write. Nothing here posts to GitHub.
//
// A REVIEW THE PULLS VIEW KNOWS IS READ AND WRITTEN THROUGH `/v1/prs/{id}`. When the attached card is the walker of
// a pulls row, the findings come from `GET findings`, an edit is `PUT findings/{key}` with the hash it read, and a
// mark is `POST findings/{key}/walk`, which the daemon keeps in walk.txt. The card's own files are only read for a
// findings folder no pulls row names. Same drawer either way.

// ── the drawer and the rail ─────────────────────────────

const dock = {
  tenant: null,     // who is using the drawer
  taskId: "",       // the card it is open on
  open: false,
  items: [],
  cur: "",          // the current item's key, not its index: an index moves when a file is inserted
  timer: 0,
  gen: 0,           // bumped on every open and reset, so a slow answer for a card that has gone is dropped
  want: "",         // a card whose drawer the operator left open, so a reattach puts it back
  loading: false,
  fileWalks: new Set(), // cards whose last read was a branch walk, so a reattach places it before the files are read again
  menu: false       // the finding's More menu is open
};

// A card is a tenant's when its probe says so. Called from `openTerm` for every attach.
// Cards whose probe failed (a 404 for a card this room does not hold). Asked again on its own event, not on every attach.
const walkProbeFailed = new Set();
// Cards whose folder answered 409, nothing git can walk: id -> where it said so. Not asked again until that moves.
const walkNoWalk = new Map();
function walkWhere(id) {
  const t = (typeof cardRows !== "undefined" && cardRows.get(id)) || (termTask && termTask.id === id ? termTask : null);
  return t ? [t.worktree || "", t.repo || "", t.branch || ""].join("\n") : "";
}
function walkStill(id) { return walkNoWalk.has(id) && walkNoWalk.get(id) === walkWhere(id); }
const WALK_LIST_MIN = 320;
let walkHome = null;
async function walkProbe(task) {
  dockReset();
  const btn = document.getElementById("t-walk");
  if (!btn || !task) return;
  walkHubBranchesLoad(task.repo);
  const gen = dock.gen;
  let yes = false;
  if (walkProbeFailed.has(task.id) || walkStill(task.id)) return;
  const where = walkWhere(task.id);
  try { yes = await walkTenant.probe(task); walkNoWalk.delete(task.id); } catch (e) {
    yes = false;
    if (e && e.status === 404) walkProbeFailed.add(task.id);
    if (e && e.status === 409) walkNoWalk.set(task.id, where);
  }
  if (gen !== dock.gen || !termTask || termTask.id !== task.id) return;
  btn.hidden = !yes;
  if (!yes) return;
  dock.tenant = walkTenant;
  dock.taskId = task.id;
  if (dock.want === task.id) dockOpen();
  else dockLoadQuiet();
}

// The pane is going, or is being pointed at another card. Closes the drawer without forgetting that it was
// wanted, so the reattach that follows a dropped socket puts it back.
function dockReset() {
  dock.gen++;
  clearTimeout(dock.timer);
  dock.timer = 0;
  clearTimeout(dock.retryTimer);
  dock.retryWait = dock.retryAt = 0;
  dock.open = false;
  dock.items = [];
  dock.cur = "";
  dock.taskId = "";
  dock.tenant = null;
  dock.editing = null;
  dock.conflict = null;
  dock.error = "";
  dock.menu = false;
  dock.loading = false;
  dock.again = false;
  walkSheet(false);
  const drawer = document.getElementById("walk-drawer");
  if (drawer) { drawer.hidden = true; walkPlace(); }
  const btn = document.getElementById("t-walk");
  if (btn) { btn.hidden = true; btn.classList.remove("go"); }
  const prLink = document.getElementById("t-walk-pr");
  if (prLink) prLink.hidden = true;
  walkTenant.reset();
}
function walkReset() { dockReset(); }

function toggleWalk() {
  if (dock.open) { dock.want = ""; dockClose(); }
  else dockOpen();
}

async function dockOpen(link) {
  const drawer = document.getElementById("walk-drawer");
  if (!drawer || !dock.tenant || !termTask || (!link && typeof flagOn === "function" && !flagOn("walk"))) return;
  dock.open = true;
  dock.want = dock.taskId;
  const done = typeof cardRows !== "undefined" && cardRows.get(dock.taskId);
  if (done && typeof walkSeenSet === "function") walkSeenSet(dock.taskId, done.recap_at);
  drawer.hidden = false;
  walkApplyWidth();
  walkPlace();
  const btn = document.getElementById("t-walk");
  if (btn) btn.classList.add("go");
  await dock.tenant.opened(dock);
  await dockLoad();
  drawer.focus({ preventScroll: true });
}

function dockClose() {
  const drawer = document.getElementById("walk-drawer");
  dock.open = false;
  clearTimeout(dock.timer);
  dock.timer = 0;
  walkSheet(false);
  if (drawer) { drawer.hidden = true; walkPlace(); }
  const btn = document.getElementById("t-walk");
  if (btn) btn.classList.remove("go");
  if (typeof term !== "undefined" && term) term.focus();
}
function walkClose() { dock.want = ""; dockClose(); }

// NO POLL. The list is read again when something says it may have changed: an event for this card (`dockKick`,
// from `onTaskEvent`), the tab becoming visible, and the 60s resync (`dockResync`). Findings are files an agent
// writes during a turn and no event says one landed, so the card's own events stand in. A burst is one read.
const DOCK_KICK_MS = 1000;
function dockKick(id) {
  if (!dock.tenant) { walkReprobe(id); return; }
  if (id && id !== dock.taskId) return;
  if (walkStill(dock.taskId)) return;
  // The first event reads at once, so a walk shows on the event. A burst after it is one more read, trailing.
  if (dock.timer) { dock.kicked = true; return; }
  dockResync();
  dock.timer = setTimeout(() => {
    dock.timer = 0;
    if (dock.kicked) { dock.kicked = false; dockResync(); }
  }, DOCK_KICK_MS);
}
// A card the probe said no to is asked again on its own events: a working card commits after it was attached.
const WALK_REPROBE_MS = 5000;
function walkReprobe(id) {
  if (dock.timer || !id || typeof termTask === "undefined" || !termTask || termTask.id !== id || walkStill(id)) return;
  // Its own event says a room holds it: the 404 came from a hub whose room was away.
  walkProbeFailed.delete(id);
  dock.timer = setTimeout(() => {
    dock.timer = 0;
    if (!dock.tenant && termTask && termTask.id === id && !document.hidden) walkProbe(termTask);
  }, WALK_REPROBE_MS);
}
// A read that failed on the room's side (5xx or no answer) is not asked again by every card event: it waits, doubling.
const DOCK_RETRY_MS = 2000;
const DOCK_RETRY_MAX_MS = 60000;
function dockResync() {
  if (!dock.tenant || document.hidden) return;
  if (dock.retryAt && Date.now() < dock.retryAt) return;
  // A read in flight may have listed the folder before the change: read once more when it lands.
  if (dock.loading) { dock.again = true; return; }
  dockLoad();
}
document.addEventListener("visibilitychange", () => { if (dock.open) dockResync(); });

// The button carries the progress even while the drawer is shut, so the list is read once when a card attaches.
async function dockLoadQuiet() {
  const gen = dock.gen;
  await dockLoad();
  if (gen !== dock.gen) return;
}

async function dockLoad() {
  const t = dock.tenant;
  if (!t || dock.loading) return;
  const gen = dock.gen;
  dock.loading = true;
  let got;
  try {
    got = await t.load(termTask, dock);
  } catch (e) {
    if (gen !== dock.gen) return;
    dock.loading = false;
    if (e && e.status === 409 && t === walkTenant && !t.hub && !t.commit && !t.dir && dock.taskId) walkNoWalk.set(dock.taskId, walkWhere(dock.taskId));
    if (!e || !e.status || e.status >= 500) {
      dock.retryWait = Math.min(DOCK_RETRY_MAX_MS, dock.retryWait ? dock.retryWait * 2 : DOCK_RETRY_MS);
      dock.retryAt = Date.now() + dock.retryWait;
      clearTimeout(dock.retryTimer);
      dock.retryTimer = setTimeout(() => { dock.retryAt = 0; if (gen === dock.gen) dockResync(); }, dock.retryWait);
    }
    dock.error = (e && e.message) || "the review could not be read";
    if (dock.linkDir && t === walkTenant && t.dir === dock.linkDir) { dock.linkDir = ""; toast("could not open that review", dock.error); }
    if (!dock.items.length) dockPaint();
    return;
  }
  // A read for a card that has gone leaves the flag alone: the reset cleared it and the new card's read may hold it.
  if (gen !== dock.gen) return;
  dock.loading = false;
  dock.error = "";
  dock.retryWait = dock.retryAt = 0;
  if (dock.again) { dock.again = false; dockResync(); }
  const was = dock.cur;
  const wasIdx = dock.items.findIndex(i => i.key === was);
  dock.items = got.items;
  if (dock.items.length && dock.items[0].kind === "file") dock.fileWalks.add(dock.taskId);
  else if (dock.items.length) dock.fileWalks.delete(dock.taskId);
  let idx = dock.items.findIndex(i => i.key === was);
  if (idx < 0 && dock.items.length) idx = Math.min(Math.max(wasIdx, 0), dock.items.length - 1);
  dock.cur = idx >= 0 ? dock.items[idx].key : "";
  dockPaint();
}

function dockSelect(key, focus) {
  if (dock.editing || dock.conflict) return;
  if (dock.cur !== key) dock.tenant.selected(dock, key);
  dock.cur = key;
  dock.menu = false;
  dockPaint();
  const row = document.querySelector('#walk-rail .wk-row.cur');
  if (row) row.scrollIntoView({ block: "nearest" });
  if (focus) document.getElementById("walk-drawer").focus({ preventScroll: true });
}
function dockStep(d) {
  const i = dock.items.findIndex(x => x.key === dock.cur);
  const n = Math.max(0, Math.min(dock.items.length - 1, i + d));
  if (dock.items[n]) dockSelect(dock.items[n].key);
}
function dockCurrent() { return dock.items.find(i => i.key === dock.cur) || null; }

// What the pane says with nothing to show: the error, or for a branch already merged, which merge landed it and a way in.
function walkEmptyHtml(d, t) {
  const b = walkTenant.branch, l = b && b.landed;
  if (d.tenant === walkTenant && l && !walkTenant.commit) {
    return `<div class="wk-empty"><h3>Already merged</h3>${esc(b.branch)} was merged into <code>${esc(walkShort(b.base))}</code> by <code>${
      esc(l.sha)} ${esc(l.subject)}</code>, so nothing is ahead of it and nothing is uncommitted.<div class="acts"><button type="button" class="wk-btn go" data-wk="landed" data-sha="${
      esc(l.sha)}">review the merge</button></div></div>`;
  }
  if (d.error) return `<div class="empty err">${esc(d.error)}<div class="acts"><button type="button" class="wk-btn go" data-wk="close">back to terminal</button></div></div>`;
  return `<div class="empty">${esc(t.empty)}</div>`;
}

function dockPaint() {
  const t = dock.tenant;
  const drawer = document.getElementById("walk-drawer");
  if (!t) return;
  const label = document.getElementById("t-walk-label");
  if (label) label.textContent = t.label(dock);
  const prRow = walkPrOf(dock.taskId);
  for (const id of ["t-walk-pr", "walk-ghlink"]) {
    const a = document.getElementById(id);
    if (!a) continue;
    a.hidden = !(prRow && prRow.url);
    if (!a.hidden) { a.href = prRow.url; a.textContent = walkLinkLabel(prRow); }
  }
  const btn = document.getElementById("t-walk");
  if (btn && !dock.open) btn.hidden = walkNothing(dock);
  if (!dock.open || !drawer) return;
  const head = t.header(dock);
  document.getElementById("walk-title").textContent = head.title;
  const prA = document.getElementById("walk-pr");
  if (prA && head.url) { prA.href = head.url; prA.dataset.tip = "open it on the forge, in a new tab"; }
  else if (prA) { prA.removeAttribute("href"); delete prA.dataset.tip; }
  const share = document.getElementById("walk-share");
  if (share) share.hidden = !walkB() || typeof walkPrExport !== "function";
  const nav = document.getElementById("walk-nav");
  if (nav) {
    nav.hidden = !walkB();
    if (!nav.hidden) {
      document.getElementById("walk-chg").textContent = walkChangeAt(dock);
      if (typeof walkPrCommentAt === "function") document.getElementById("walk-cmt").textContent = walkPrCommentAt();
    }
  }
  document.getElementById("walk-note").textContent = head.note;
  document.getElementById("walk-count").textContent = t.summary(dock.items);
  walkModePaint();
  walkBannerPaint();
  const more = document.getElementById("walk-more");
  more.textContent = head.more || "";
  more.hidden = !head.more;
  setHTML(document.getElementById("walk-rail"), dock.items.map((it, i) => t.railRow(it, i, dock)).join(""));
  // Held while a compose box is open: repainting it would throw away what was typed.
  if (!dock.editing) {
    const pane = document.getElementById("walk-item");
    const cur = dockCurrent();
    if (!cur) setHTML(pane, walkEmptyHtml(dock, t));
    else setHTML(pane, t.pane(cur, dock));
  }
  walkPlace();
}

// ── the tenant: findings in a review folder ────────────

const walkSevs = {
  blocking: "high", high: "high", critical: "high",
  med: "med", medium: "med",
  low: "low",
  nit: "nit"
};
const walkNameRe = /^(\d+)-([a-z]+)-(.+)-L(\d+)\.txt$/i;

// The label line: `MED controller/share.go line 165: committed = true`.
const walkLabelRe = /^(\S+)\s+(\S+)\s+line\s+(\d+):\s?(.*)$/;

// One turn of the talk about a finding, under Evidence: `Thread: reviewer 2026-11-09T14:13:00Z the answer`. A newline
// in the text is written `\n`, so a turn stays one line and the file's other lines are never touched.
const walkThreadRe = /^Thread:\s*(operator|reviewer)\s+(\S+)\s?(.*)$/;

function walkParseName(name) {
  const m = walkNameRe.exec(name);
  if (!m) return null;
  const sev = walkSevs[m[2].toLowerCase()];
  if (!sev) return null;
  return { num: m[1], sevWord: m[2], sev, file: m[3], line: Number(m[4]) };
}

function walkNow() { return new Date().toISOString().replace(/\.\d+Z$/, "Z"); }

// One finding file, read into the parts the drawer draws and the parts a write must put back untouched.
function walkParseFinding(name, text, hash, eol, meta) {
  const lines = text.split("\n");
  let ev = -1;
  for (let i = 3; i < lines.length; i++) if (lines[i].trim() === "Evidence") { ev = i; break; }
  const end = ev < 0 ? lines.length : ev;
  const label = (lines[1] || "").trim();
  const lm = walkLabelRe.exec(label);
  const link = /^https?:\/\//.test((lines[2] || "").trim()) ? lines[2].trim() : "";
  const bullets = lines.slice(3, end);
  while (bullets.length && !bullets[0].trim()) bullets.shift();
  while (bullets.length && !bullets[bullets.length - 1].trim()) bullets.pop();
  const comment = bullets.length ? [label, ""].concat(bullets).join("\n") : label;
  const evLines = ev < 0 ? [] : lines.slice(ev + 1);
  while (evLines.length && !evLines[evLines.length - 1].trim()) evLines.pop();
  const field = re => { for (const l of evLines) { const m = re.exec(l); if (m) return m[1].trim(); } return ""; };
  const nm = walkParseName(name) || { num: "", sev: "nit", sevWord: "", file: "", line: 0 };
  const path = lm ? lm[2] : nm.file;
  const code = lm ? lm[4].trim() : "";
  const id = field(/^Id:\s*(.+)$/);
  const wl = field(/^Walk:\s*(.+)$/);
  const wm = /^(accepted|posted|skipped|deferred)\s*(\S*)\s*(.*)$/.exec(wl);
  const thread = [];
  for (const l of evLines) {
    const m = walkThreadRe.exec(l);
    if (m) thread.push({ who: m[1], at: m[2], text: m[3].replace(/\\n/g, "\n") });
  }
  return {
    name, text, hash, eol: eol || "\n", mtime: (meta && meta.mtime) || "", size: (meta && meta.size) || 0,
    lines, ev, prUrl: (lines[0] || "").trim(), label, link, comment, evLines,
    num: nm.num, sev: nm.sev, sevText: lm ? lm[1].toUpperCase() : nm.sevWord.toUpperCase(),
    path, line: lm ? Number(lm[3]) : nm.line, code,
    id, leak: evLines.some(l => /^Leak:/.test(l)), thread,
    state: wm ? walkUiState(wm[1] === "posted" ? "done" : wm[1]) : "", stateAt: wm ? wm[2] : "", stateUrl: wm ? wm[3].trim() : "",
    key: "", isNew: false, flash: null
  };
}

// Which finding this is, across a rename. The `Id:` line when there is one, else the path and the code on the
// label line. The fallback is a display heuristic and never an identity: two findings on repeated code in one
// file collide on it, which `walkUniqueKeys` breaks by order.
function walkKeyOf(it) { return it.id ? "id:" + it.id : "pc:" + it.path + "\u0001" + it.code; }
function walkUniqueKeys(items) {
  const seen = new Map();
  for (const it of items) {
    const k = walkKeyOf(it);
    const n = seen.get(k) || 0;
    seen.set(k, n + 1);
    it.key = n ? k + "\u0001#" + n : k;
  }
}

// Setting or clearing the Walk line, on a text that may be stale. Pure, so a refused write can be redone on what
// the daemon handed back.
function walkSetWalkLine(text, line) {
  const lines = text.split("\n");
  const trail = lines.length && lines[lines.length - 1] === "";
  if (trail) lines.pop();
  let ev = -1;
  for (let i = 3; i < lines.length; i++) if (lines[i].trim() === "Evidence") { ev = i; break; }
  const out = lines.filter((l, i) => !(ev >= 0 && i > ev && /^Walk:/.test(l)));
  if (line) {
    if (ev < 0) out.push("", "Evidence");
    out.push(line);
  }
  return out.join("\n") + "\n";
}

// The comment part replaced, everything else (the PR line, the link line, Evidence) kept as it was.
function walkRebuild(text, comment) {
  const lines = text.split("\n");
  let ev = -1;
  for (let i = 3; i < lines.length; i++) if (lines[i].trim() === "Evidence") { ev = i; break; }
  const body = comment.replace(/\r\n/g, "\n").split("\n");
  while (body.length && !body[0].trim()) body.shift();
  while (body.length && !body[body.length - 1].trim()) body.pop();
  const label = body.shift() || "";
  while (body.length && !body[0].trim()) body.shift();
  const out = [lines[0] || "", label, lines[2] || ""];
  if (body.length) out.push("", ...body);
  if (ev >= 0) out.push("", ...lines.slice(ev));
  else out.push("");
  return out.join("\n");
}

// pr.diff into `path -> hunks`, each hunk a run of lines in diff order. A removed line is kept as `t: "-"` with no
// number: it is drawn so the change reads, and a number only the old side has is no use to a comment, so nothing
// anchors to one.
function walkParseDiff(text) {
  const files = new Map();
  const src = text.split("\n");
  if (src.length && src[src.length - 1] === "") src.pop();
  let cur = null, hunk = null, n = 0, header = false;
  for (const l of src) {
    if (l.startsWith("diff --git ")) { cur = null; hunk = null; header = true; continue; }
    if (header && l.startsWith("+++ ")) {
      let p = l.slice(4).trim();
      if (p === "/dev/null") { cur = null; continue; }
      if (p.startsWith("b/")) p = p.slice(2);
      cur = { path: p, hunks: [] };
      files.set(p, cur);
      continue;
    }
    const h = /^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(l);
    if (h) {
      header = false;
      if (!cur) { hunk = null; continue; }
      hunk = { lines: [] };
      cur.hunks.push(hunk);
      n = Number(h[1]);
      continue;
    }
    if (!hunk || header) continue;
    const c = l[0];
    if (c === "+") hunk.lines.push({ t: "+", n: n++, text: l.slice(1) });
    else if (c === " " || l === "") hunk.lines.push({ t: " ", n: n++, text: l.slice(1) });
    else if (c === "-") hunk.lines.push({ t: "-", n: null, text: l.slice(1) });
    // "\ No newline at end of file" carries no line.
  }
  return files;
}

function walkDiffFile(files, path) {
  if (!files) return null;
  if (files.has(path)) return files.get(path);
  const base = path.split("/").pop();
  for (const [p, f] of files) if (p.endsWith("/" + path) || p.split("/").pop() === base) return f;
  return null;
}

function walkNorm(s) { return String(s || "").replace(/\s+/g, " ").trim(); }

// Where finding `it` sits in the diff, and what is wrong with it, as text a person can read.
function walkLocate(it, files) {
  if (!files) return { warns: [], hunk: null };
  const f = walkDiffFile(files, it.path);
  if (!f) return { warns: [`${it.path} is not in pr.diff`], hunk: null };
  for (const h of f.hunks) {
    const idx = h.lines.findIndex(l => l.n === it.line);
    if (idx < 0) continue;
    const l = h.lines[idx];
    const warns = [];
    const a = walkNorm(l.text), b = walkNorm(it.code);
    if (b && a !== b && !a.includes(b) && !b.includes(a)) warns.push("line text differs from the diff");
    if (l.t !== "+") warns.push("unchanged line, GitHub will not take a comment here");
    return { warns, hunk: h, idx, path: f.path };
  }
  return { warns: ["unchanged line, GitHub will not take a comment here"], hunk: null };
}

// The pulls row whose walker is this card, from the rows the pulls view holds.
function walkPrOf(taskId) {
  if (typeof pulls === "undefined" || !taskId) return null;
  return pulls.rows.find(r => r.walker_task === taskId) || null;
}

// "view PR ziti-doc#12 on GitHub": the repo's short name and number, or a plain "view on GitHub" without them.
function walkLinkLabel(r) {
  const on = " on " + walkForgeName(r.url);
  const repo = String(r.org_repo || "").split("/").pop();
  if (!repo || !r.number) return "view" + on;
  return "view " + (r.kind === "issue" ? "issue" : "PR") + " " + repo + "#" + r.number + on;
}

// The API's walk words and the drawer's: done is posted.
// accepted is the operator agreeing it should be raised, dismissed is `skipped` on the wire. The wire words stay.
function walkUiState(s) {
  return s === "done" ? "posted" : s === "skipped" ? "dismissed" : s === "accepted" || s === "deferred" ? s : "";
}

// One finding of `GET /v1/prs/{id}/findings` as a drawer item. Its hunk becomes a one-file diff, so the code view
// is the one the file source draws.
function walkPrItem(f) {
  const it = walkParseFinding(f.file, f.text || "", f.hash, "\n", null);
  it.key = f.key;
  it.num = String(f.position).padStart(2, "0");
  it.sev = f.sev;
  it.path = f.path || it.path;
  it.line = f.line || 0;
  it.link = f.link || "";
  it.leak = !!f.leak;
  it.group = f.group || "";
  const w = f.walk || {};
  it.state = walkUiState(w.state); it.stateAt = w.at || ""; it.stateUrl = w.url || "";
  it.diff = f.hunk ? walkParseDiff(`diff --git a/${it.path} b/${it.path}\n+++ b/${it.path}\n${f.hunk}`) : null;
  return it;
}

// The branch's patch as one entry per file, deleted and binary files included, which walkParseDiff skips.
function walkSplitDiff(text) {
  const out = [];
  let f = null, n = 0, o = 0;
  for (const l of String(text || "").split("\n")) {
    const g = /^diff --git a\/(.+?) b\/(.+)$/.exec(l);
    if (g) { f = { path: g[2], from: g[1], status: "modified", add: 0, del: 0, lines: [], inHunk: false }; out.push(f); continue; }
    if (!f) continue;
    const h = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(l);
    if (h) { o = Number(h[1]); n = Number(h[2]); f.inHunk = true; f.lines.push({ t: "@", n: null, text: l }); continue; }
    if (!f.inHunk) {
      if (l.startsWith("new file")) f.status = "added";
      else if (l.startsWith("deleted file")) f.status = "deleted";
      else if (l.startsWith("rename from")) f.status = "renamed";
      else if (l.startsWith("Binary files") || l.startsWith("GIT binary patch")) f.status = "binary";
      continue;
    }
    if (l.startsWith("+")) { f.add++; f.lines.push({ t: "+", n: n++, o: null, text: l.slice(1) }); }
    else if (l.startsWith("-")) { f.del++; f.lines.push({ t: "-", n: null, o: o++, text: l.slice(1) }); }
    else if (l.startsWith(" ")) f.lines.push({ t: " ", n: n++, o: o++, text: l.slice(1) });
  }
  return out;
}

// A pair of lines changed in place: the middle that differs, as [from, to) in each, for the darker tint.
function walkWordSpan(a, b) {
  let s = 0;
  while (s < a.length && s < b.length && a[s] === b[s]) s++;
  let ea = a.length, eb = b.length;
  while (ea > s && eb > s && a[ea - 1] === b[eb - 1]) { ea--; eb--; }
  return { a: [s, ea], b: [s, eb] };
}

// The words of a run of `-` lines followed by an equal run of `+` lines, keyed by line index. Only 1:1 runs are paired.
function walkWords(lines) {
  const out = new Map();
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].t !== "-" || (i && lines[i - 1].t === "-")) continue;
    let d = i; while (d < lines.length && lines[d].t === "-") d++;
    let a = d; while (a < lines.length && lines[a].t === "+") a++;
    if (a - d !== d - i) continue;
    for (let k = 0; k < d - i; k++) {
      const w = walkWordSpan(lines[i + k].text, lines[d + k].text);
      if (w.a[0] === 0 && w.a[1] === lines[i + k].text.length && w.b[1] === lines[d + k].text.length) continue;
      out.set(i + k, w.a); out.set(d + k, w.b);
    }
  }
  return out;
}

function walkFileText(text, span) {
  if (!span || span[0] >= span[1]) return esc(text) || "&nbsp;";
  return esc(text.slice(0, span[0])) + `<mark class="wk-w">${esc(text.slice(span[0], span[1]))}</mark>` + esc(text.slice(span[1]));
}

// The forge a pull request URL is on, named from its host: the local hub is the board's own origin.
function walkForgeName(url) {
  let u;
  try { u = new URL(url); } catch (e) { return "the forge"; }
  const h = u.hostname.toLowerCase();
  if (h === location.hostname || h === "localhost" || h === "127.0.0.1" || h === "[::1]") return "the local hub";
  if (h === "github.com" || h.endsWith(".github.com")) return "GitHub";
  if (h.includes("gitlab")) return "GitLab";
  if (h.includes("bitbucket")) return "Bitbucket";
  if (h.includes("gitea") || h.includes("codeberg")) return "Gitea";
  return h;
}

// A 40-character commit id is not a name for a human to read.
function walkShort(ref) { if (/^(4b825dc642cb6eb9a060e54bf8d69288fbee4904|6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321)$/.test(ref || "")) return "the first commit"; return /^[0-9a-f]{40,64}$/.test(ref || "") ? ref.slice(0, 7) : ref; }

const walkFileLines = 2000;
// A file with more lines than this opens collapsed, so one big file cannot bury the rest.
const walkBigFile = 800;

// A change is a run of added or removed lines, as the file's line index of its first one.
function walkChanges(items) {
  const out = [];
  items.forEach(it => {
    if (it.kind !== "file") return;
    let inRun = false;
    it.file.lines.slice(0, walkFileLines).forEach((l, li) => {
      const ch = l.t === "+" || l.t === "-";
      if (ch && !inRun) out.push({ key: it.key, li });
      inRun = ch;
    });
  });
  return out;
}

function walkChangeIdx(list) {
  const at = walkTenant.at;
  return at ? list.findIndex(c => c.key === at.key && c.li === at.li) : -1;
}

function walkChangeAt(d) {
  const list = walkChanges(d.items), i = walkChangeIdx(list);
  if (i < 0) return list.length + (list.length === 1 ? " change" : " changes");
  return "change " + (i + 1) + " of " + list.length;
}

function walkChange(dir) {
  const list = walkChanges(dock.items);
  if (!list.length) return;
  let i = walkChangeIdx(list);
  if (i < 0) i = dir > 0 ? -1 : list.length;
  const c = list[Math.max(0, Math.min(list.length - 1, i + dir))];
  walkTenant.at = { key: c.key, li: c.li };
  walkTenant.folded.delete(c.key);
  if (dock.cur !== c.key) dockSelect(c.key); else dockPaint();
  const el = document.querySelector("#walk-item .wk-l.at");
  if (el) el.scrollIntoView({ block: "center" });
}

// A HUB BRANCH, WALKED WITH NO CARD, against its repository's main (GET /_hub/git/walk). walk.html opens one from
// #repo=&branch=, and a right click on a branch name in a terminal on the hub board opens that page.
function walkHubDiffPath(repo, branch) {
  return "/_hub/git/walk?repo=" + encodeURIComponent(repo) + "&branch=" + encodeURIComponent(branch);
}
function walkHubPage(repo, branch) {
  return "/walk.html#repo=" + encodeURIComponent(repo) + "&branch=" + encodeURIComponent(branch);
}
function walkHubOpen(repo, branch) { window.open(walkHubPage(repo, branch), "_blank", "noopener"); }

// The hub's branch names per repository, read from its snapshot when a card attaches, so a right click can tell a
// branch from any other word with a slash in it. claude/ names count without it: one pushed a moment ago is not in it.
const WALK_HUB_BRANCHES_MS = 60000;
const walkHubBranches = new Map();
async function walkHubBranchesLoad(repo) {
  if (!repo || typeof hubIsHub === "undefined" || !hubIsHub) return;
  const had = walkHubBranches.get(repo);
  if (had && Date.now() - had.at < WALK_HUB_BRANCHES_MS) return;
  walkHubBranches.set(repo, { at: Date.now(), names: had ? had.names : new Set() });
  try {
    const r = await api("/_hub/git/branches?repo=" + encodeURIComponent(repo));
    walkHubBranches.set(repo, { at: Date.now(), names: new Set((r.branches || []).map(b => b.name)) });
  } catch (e) {}
}
function walkHubIsBranch(repo, word) {
  if (!/^[A-Za-z0-9_][A-Za-z0-9._\/-]*$/.test(word) || word === "claude/main" || /\.\.|\/\/|\/$|\.$/.test(word)) return false;
  const had = walkHubBranches.get(repo);
  return /^claude\/./.test(word) || !!(had && had.names.has(word));
}

// The word under the pointer in the terminal, read off the buffer, a wrapped line joined to the rows it wraps into.
function termWordAt(e) {
  if (typeof term === "undefined" || !term || !term.element) return "";
  const scr = term.element.querySelector(".xterm-screen");
  if (!scr) return "";
  const r = scr.getBoundingClientRect();
  if (!r.width || !r.height || e.clientX < r.left || e.clientX >= r.right || e.clientY < r.top || e.clientY >= r.bottom) return "";
  const buf = term.buffer.active;
  let row = Math.floor((e.clientY - r.top) / (r.height / term.rows)) + buf.viewportY;
  let col = Math.floor((e.clientX - r.left) / (r.width / term.cols));
  const line = n => buf.getLine(n);
  if (!line(row)) return "";
  let first = row;
  while (first > 0 && line(first) && line(first).isWrapped) first--;
  let text = "";
  for (let n = first; line(n) && (n === first || line(n).isWrapped); n++) {
    if (n === row) col += text.length;
    text += line(n).translateToString(n + 1 < buf.length && line(n + 1) && line(n + 1).isWrapped ? false : true);
  }
  const stop = /[\s"'`()[\]{}<>,;|]/;
  if (col >= text.length || stop.test(text[col])) return "";
  let a = col, b = col;
  while (a > 0 && !stop.test(text[a - 1])) a--;
  while (b < text.length && !stop.test(text[b])) b++;
  return text.slice(a, b).replace(/[.:!?]+$/, "");
}

// A card's own branch walk with no file in any mode: the operator clicked "walk branch: nothing" on a clean card.
function walkNothing(d) {
  const b = walkTenant.branch;
  return d.tenant === walkTenant && !walkTenant.prId && !walkTenant.hub && !walkTenant.dir && !d.items.length &&
    !!b && !!b.modes && !Object.values(b.modes).some(n => n > 0);
}

// One line under the switch when the shown side leaves out work the card holds: committed changes while the walk is on
// the uncommitted ones, and the commits of a branch, one at a time.
function walkBannerPaint() {
  const bar = document.getElementById("walk-banner"), sel = document.getElementById("walk-commit");
  const b = walkTenant.branch;
  const live = !!b && !walkTenant.hub && !walkTenant.prId && dock.tenant === walkTenant;
  if (sel) {
    const cs = live && walkTenant.mode !== "unstaged" && walkTenant.mode !== "staged" ? b.commits || [] : [];
    sel.hidden = cs.length < 2;
    if (!sel.hidden) {
      setHTML(sel, `<option value="">all ${cs.length} commits</option>` + cs.map(c => `<option value="${esc(c.sha)}"${
        c.sha === walkTenant.commit ? " selected" : ""}>${esc(c.sha)} ${esc(c.subject)}</option>`).join(""));
      if (!sel.onchange) sel.onchange = () => walkCommitSet(sel.value);
    }
  }
  if (!bar) return;
  let text = "", act = "", mode = "";
  if (live && walkTenant.mode === "unstaged" && b.modes.branch > 0) {
    text = `This card also has ${b.modes.branch} committed ${b.modes.branch === 1 ? "file" : "files"}, not shown while you review the uncommitted changes.`;
    act = "show the branch"; mode = "branch";
  } else if (live && walkTenant.mode === "branch" && (b.dirty || []).length) {
    text = `${b.dirty.length} of these ${b.dirty.length === 1 ? "file is" : "files are"} uncommitted, marked in the list.`;
    act = "only uncommitted"; mode = "unstaged";
  }
  bar.hidden = !text;
  bar.innerHTML = text ? `<span>${esc(text)}</span><button type="button" class="wk-btn" data-wk="mode" data-mode="${mode}">${act}</button>` : "";
}
function walkCommitSet(sha) {
  walkTenant.commit = sha;
  if (!sha) walkTenant.mode = "branch";
  dock.items = []; dock.cur = ""; dock.error = "";
  dockLoad();
}

// The switch at the top of the walk: unstaged, staged or branch, each with how many files it holds.
function walkModePaint() {
  const box = document.getElementById("walk-mode");
  if (!box) return;
  const b = walkTenant.branch;
  box.hidden = !b || !b.modes || !!walkTenant.hub || !!walkTenant.prId;
  if (box.hidden) return;
  box.querySelectorAll("button[data-mode]").forEach(x => {
    x.classList.toggle("on", x.dataset.mode === walkTenant.mode);
    x.setAttribute("aria-pressed", x.dataset.mode === walkTenant.mode ? "true" : "false");
    x.querySelector(".n").textContent = b.modes[x.dataset.mode] || 0;
  });
  if (!box.onclick) box.onclick = e => { const x = e.target.closest("button[data-mode]"); if (x) walkModeSet(x.dataset.mode); };
}
function walkModeSet(m) {
  if (m === walkTenant.mode && !walkTenant.commit) return;
  walkTenant.mode = m;
  walkTenant.commit = "";
  dock.items = []; dock.cur = ""; dock.error = "";
  dockLoad();
}
function walkBackToTerm() {
  walkClose();
  if (typeof term !== "undefined" && term) term.focus();
}
// The folder an agent's walk link names, walked in this card's pane.
function walkDirOpen(dir) {
  const btn = document.getElementById("t-walk");
  dock.tenant = walkTenant; dock.taskId = termTask.id; if (btn) btn.hidden = false;
  walkTenant.dir = dir; walkTenant.mode = ""; dock.items = []; dock.cur = ""; dock.error = "";
  dock.linkDir = dir;
  dockClose(); dockOpen(true);
}
// `<board>/#card=<card>&walk=<folder>`, the link an agent prints for a handoff: { id, dir }, or null. Any http(s) origin
// is taken: it is this board that opens it, whichever address the link was written with.
function walkLinkOf(url) {
  let u;
  try { u = new URL(url); } catch (e) { return null; }
  if (!/^https?:$/.test(u.protocol)) return null;
  const q = new URLSearchParams(u.hash.slice(1));
  if (!q.get("card") || !q.get("walk")) return null;
  return { id: q.get("card"), dir: q.get("walk") };
}
// `<card>` is an id, or `<name>@<room>` which the handle route resolves, so a link names the card the way its address does.
// Every way this can fail ends in a toast that says why, and the flag does not gate a link that was asked for.
async function walkLinkOpen(id, dir) {
  try {
    if (/@/.test(id)) {
      try { id = (await api("/v1/tasks/" + encodeURIComponent(id))).id; } catch (e) { toast("could not open that review", "no card " + id + ": " + e.message); return; }
    }
    if (!termTask || !sameCard(termTask.id, id)) await landOnAlert(id, "", "");
    if (termTask && sameCard(termTask.id, id)) walkDirOpen(dir);
    else toast("could not open that review", "card " + id + " is not on this board or has no terminal to review in");
  } catch (e) {
    toast("could not open that review", (e && e.message) || String(e));
  }
}

// The hub branch under a right click in the card's terminal, or "".
function walkBranchAt(e) {
  if (typeof hubIsHub === "undefined" || !hubIsHub || typeof termTask === "undefined" || !termTask || !termTask.repo) return "";
  walkHubBranchesLoad(termTask.repo);
  const w = termWordAt(e);
  return w && walkHubIsBranch(termTask.repo, w) ? w : "";
}

// A file of the patch as a drawer item, with no finding behind it.
function walkFileItem(f, i) {
  return { kind: "file", file: f, key: "file:" + f.path, num: String(i + 1).padStart(2, "0"), sev: "nit", sevText: f.status.toUpperCase(),
    path: f.path, line: 0, label: f.path, state: "", stateAt: "", stateUrl: "", thread: [], leak: false, group: "", isNew: false };
}

const walkTenant = {
  name: "walk",
  empty: "no findings in this folder",
  diff: null,          // Map from walkParseDiff, or null
  diffNote: "",        // why there is none
  at: null,            // the change the walk stands on, { key, li }
  cache: new Map(),    // file name -> item, so an unchanged mtime costs nothing
  ctx: { key: "", above: 3, below: 3 },
  head: new Map(),     // diff path -> { lines } once `src/<path>` is read, null while it is not there
  evOpen: new Set(),   // keys whose Evidence is unfolded
  folded: new Set(),   // keys of files whose diff is collapsed
  allLines: new Set(), // keys of files shown past walkFileLines
  drafts: new Map(),   // key -> a reply not sent yet, so a repaint or a step away keeps it
  commit: "",          // one commit of the branch walked alone, "" for the whole branch
  prId: "",            // the pulls row this card walks, "" for a bare findings folder
  hub: null,           // { repo, branch } of a hub branch walked with no card, in walk.html

  reset() {
    this.prId = "";
    this.dir = "";
    this.mode = "";
    this.commit = "";
    this.branch = null;
    this.diff = null; this.diffNote = ""; this.cache = new Map(); this.head = new Map(); this.at = null;
    this.ctx = { key: "", above: 3, below: 3 };
  },

  async probe(task) {
    const row = walkPrOf(task.id);
    if (row) { this.prId = row.id; return true; }
    if (!task.worktree) return false;
    const res = await api(`/v1/tasks/${task.id}/files/list?path=findings`);
    this.findings = (res.entries || []).some(e => !e.dir && walkParseName(e.name));
    if (this.findings) return true;
    // Any answer is a git folder: one with nothing changed still walks. A folder not in git is refused.
    await api(`/v1/tasks/${task.id}/diff?probe=1`);
    return true;
  },

  // No findings: the branch against its base, a file at a time.
  async loadFiles(task) {
    const was = this.branch;
    this.branch = null;
    const q = new URLSearchParams();
    if (this.dir) q.set("dir", this.dir);
    if (this.mode && dock.open) q.set("mode", this.mode);
    if (this.commit) q.set("commit", this.commit);
    const br = this.hub ? await api(walkHubDiffPath(this.hub.repo, this.hub.branch))
      : await api(`/v1/tasks/${task.id}/diff` + (String(q) ? "?" + q : ""));
    if (br.mode === "commit" && was) Object.assign(br, { modes: was.modes, commits: was.commits, dirty: was.dirty });
    this.branch = br;
    if (!this.hub && br.mode) this.mode = br.mode;
    if (!this.hub && !br.diff) throw new Error(br.why || "nothing to review");
    if (this.hub) { if (typeof walkPr !== "undefined" && !walkPr.s) walkPr.s = walkPrBlank(); }
    else if (typeof walkPrLoad === "function") await walkPrLoad(task.id);
    return { items: walkSplitDiff(br.diff).map(walkFileItem) };
  },

  async opened(d) {
    if (this.prId || this.hub || this.findings === false) { this.diff = null; this.diffNote = ""; return; }
    // The diff is read when the drawer opens, and not on the poll: it is the head as reviewed, and does not move.
    this.diff = null; this.diffNote = "";
    try {
      const r = await api(`/v1/tasks/${d.taskId}/files/text?path=pr.diff`);
      this.diff = walkParseDiff(r.text);
    } catch (e) {
      this.diffNote = e && e.status === 400
        ? "pr.diff is too large to show here, so only the label's line is shown"
        : "this review has no diff yet, so each finding shows its own line and the code at it";
    }
  },

  // The findings of a pulls row. The text is parsed here the way a file is, and what the daemon already worked
  // out (key, place, walk state, the hunk) is laid over it.
  async loadPr(d) {
    let out;
    try { out = await api(`/v1/prs/${encodeURIComponent(this.prId)}/findings`); } catch (e) {
      // No review yet, or one not ready: the branch against its base, never an empty walk.
      if (e && e.body && (e.body.code === "not_ready" || e.body.code === "outside")) return this.loadFiles(termTask);
      throw e;
    }
    if (out && out.pr && typeof pullsApplyRow === "function") { pullsApplyRow(out.pr); pullsChanged(); }
    const next = (out.findings || []).map(f => walkPrItem(f));
    const prev = new Map(d.items.map(i => [i.key, i]));
    for (const it of next) {
      const before = prev.get(it.key);
      if (before) it.isNew = before.isNew;
      else if (d.items.length) it.isNew = true;
    }
    walkPanelAsk(this.prId);
    if (!next.length) return this.loadFiles(termTask);
    return { items: next };
  },

  async load(task, d) {
    if (this.hub) return this.loadFiles(task);
    if (this.prId) return this.loadPr(d);
    const res = await api(`/v1/tasks/${task.id}/files/list?path=findings`);
    const entries = (res.entries || []).filter(e => !e.dir && walkParseName(e.name))
      .sort((a, b) => a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
    const prev = d.items;
    const prevByKey = new Map(prev.map(i => [i.key, i]));
    const next = [];
    const cache = new Map();
    for (const e of entries) {
      let it = this.cache.get(e.name);
      if (!it || it.mtime !== (e.mtime || "") || it.size !== (e.size || 0)) {
        const r = await api(`/v1/tasks/${task.id}/files/text?path=${encodeURIComponent("findings/" + e.name)}`);
        const fresh = walkParseFinding(e.name, r.text, r.hash, r.eol, e);
        // A file we wrote ourselves, seen back: nothing changed that the operator did not do.
        const mine = it && it.wrote === r.hash;
        fresh.old = it && !mine ? it : null;
        it = fresh;
      }
      cache.set(e.name, it);
      next.push(it);
    }
    this.cache = cache;
    if (!next.length) return this.loadFiles(task);
    walkUniqueKeys(next);
    for (const it of next) {
      const before = prevByKey.get(it.key);
      // `new`: a key that was not there. A rename keeps its key, so it is not new, and it keeps its place.
      if (before) it.isNew = before.isNew;
      else if (prev.length) it.isNew = true;
      if (it.old) {
        const oldSet = new Map();
        for (const l of it.old.comment.split("\n")) oldSet.set(l, (oldSet.get(l) || 0) + 1);
        const changed = new Set();
        it.comment.split("\n").forEach((l, i) => {
          const n = oldSet.get(l) || 0;
          if (n > 0) oldSet.set(l, n - 1); else changed.add(i);
        });
        if (changed.size) {
          it.flash = { lines: changed, until: Date.now() + 2000 };
          const key = it.key;
          setTimeout(() => {
            const cur = dock.items.find(x => x.key === key);
            if (cur && cur.flash && Date.now() >= cur.flash.until - 50) { cur.flash = null; if (dock.open) dockPaint(); }
          }, 2100);
        }
        it.old = null;
      } else {
        const before2 = prevByKey.get(it.key);
        if (before2 && before2.flash && before2.flash.until > Date.now()) it.flash = before2.flash;
      }
    }
    return { items: next };
  },

  selected(d, key) {
    this.ctx = { key, above: 3, below: 3 };
    const it = d.items.find(i => i.key === key);
    if (it) it.isNew = false;
  },

  header(d) {
    const first = d.items[0];
    if (!first && d.error) return { title: this.branch && this.branch.branch ? `${this.branch.branch} vs ${walkShort(this.branch.base)}` : "nothing to review", note: "", more: "" };
    let title = "findings";
    if (first && first.kind === "file") {
      const b = this.branch || {};
      const row = walkPrOf(d.taskId);
      const br = b.branch || "branch", base = walkShort(b.base) || "base";
      const says = this.hub ? `showing branch ${br} against ${base}`
        : this.commit ? `showing one commit of ${br}`
        : b.mode === "unstaged" ? `showing the uncommitted changes in the card's folder on ${br}`
        : b.mode === "staged" ? `showing the staged changes in the card's folder on ${br}`
        : row ? `showing the diff of PR #${row.number}: ${br} against ${base}`
        : `showing this card's changes on ${br} against ${base}`;
      if (this.commit) return { title: `${b.branch || "branch"} · commit ${esc(walkShort(this.commit))}`, note: says, more: "", url: row && row.url || "" };
      const what = b.mode === "unstaged" ? "uncommitted changes" : b.mode === "staged" ? "staged changes" : "vs " + (walkShort(b.base) || "base");
      return { title: `${b.branch || "branch"} ${b.mode === "unstaged" || b.mode === "staged" ? "· " : ""}${what}`,
        note: says + (b.truncated ? " (patch cut short)" : ""), more: "", url: row && row.url || "" };
    }
    if (first) {
      const m = /github\.com\/([^/]+\/[^/]+)\/pull\/(\d+)/.exec(first.prUrl);
      if (m) title = `${m[1]} #${m[2]}`;
    }
    const wt = (termTask && termTask.worktree) || "";
    const sha = /-([0-9a-f]{7,40})$/.exec(wt.replace(/[\\/]+$/, "").split(/[\\/]/).pop());
    const live = walkPanelLive(d.taskId);
    return { title, note: sha ? "head " + sha[1] : "", more: this.prId && live ? "more pending" : "" };
  },

  summary(items) {
    if (items.length && items[0].kind === "file") return items.length + (items.length === 1 ? " file" : " files");
    const n = s => items.filter(i => i.state === s).length;
    const a = n("accepted"), p = n("posted"), d = n("dismissed"), f = n("deferred");
    return `${p + d} of ${items.length}` + (a || p || d || f
      ? `: ${a} accepted, ${p} posted, ${d} dismissed` + (f ? `, ${f} deferred` : "") : "");
  },

  label(d) {
    const n = d.items.length;
    const row = walkPrOf(d.taskId);
    if (row) return "review PR #" + row.number;
    if (n && d.items[0].kind === "file") return "review " + n + (n === 1 ? " changed file" : " changed files");
    if (!n && d.error) return walkTenant.branch && walkTenant.branch.landed ? "review · merged" : "review";
    return "review " + n + (n === 1 ? " finding" : " findings");
  },

  railRow(it, i, d) {
    if (it.kind === "file") {
      const cut = it.path.lastIndexOf("/") + 1, f = it.file;
      const was = f.from !== f.path ? `<span class="wk-was">&larr; ${esc(f.from.split("/").pop())}</span>` : "";
      const dirty = this.branch && (this.branch.dirty || []).includes(it.path) && this.mode === "branch" ? `<span class="wk-was">uncommitted</span>` : "";
      return `<button type="button" class="wk-row${it.key === d.cur ? " cur" : ""}" data-i="${i}" role="option"
        aria-selected="${it.key === d.cur}" data-tip="${esc(it.path)}"><span class="wk-n">${esc(it.num)}</span><span class="wk-fn"><span class="wk-dir">${
        esc(it.path.slice(0, cut))}</span>${esc(it.path.slice(cut))}${was}${dirty}</span>${typeof walkPrCommentCount === "function" && walkPrCommentCount(it.path) ? `<span class="wk-tc">${walkPrCommentCount(it.path)}</span>` : ""}<span class="wk-fc">${
        f.status === "binary" ? `<span class="wk-bin">binary</span>` : `+${f.add} -${f.del}`}</span></button>`;
    }
    const glyph = it.state === "posted" ? "✓" : it.state === "accepted" ? "●" : it.state === "dismissed" ? "─" : it.state === "deferred" ? "…" : "";
    const prev = d.items[i - 1];
    return `<button type="button" class="wk-row s-${it.sev}${it.key === d.cur ? " cur" : ""}${it.state ? " " + it.state : ""}${
        prev && prev.sev !== it.sev ? " brk" : ""}" data-i="${i}" role="option"
        aria-selected="${it.key === d.cur}" data-tip="${esc(it.label)}">
      <span class="wk-g">${glyph}</span><span class="wk-n">${esc(it.num)}</span><span class="wk-sev s-${it.sev}">${esc(it.sevText)}</span><span class="wk-rt"><span class="wk-t">${
        esc(walkTitle(it))}</span><span class="wk-p">${
        esc(it.path.split("/").pop())}:${it.line}</span></span>${
        it.thread.length ? `<span class="wk-tc${walkWaiting(it) ? " wait" : ""}" data-tip="turns with the review card">${it.thread.length}</span>` : ""}${
        it.leak ? `<span class="wk-lk" data-tip="a leak">◆</span>` : ""}${
        it.group ? `<span class="wk-grp" data-tip="from the review panel">${esc(it.group)}</span>` : ""}${
        it.isNew ? `<span class="wk-new">new</span>` : ""}</button>`;
  },

  // The finding: header, code at the head, comment as raw markdown, Evidence folded, the keys.
  pane(it, d) {
    if (it.kind === "file") return this.filePane(it);
    if (d.conflict && d.conflict.key === it.key) return this.compare(it, d.conflict);
    const files = it.diff !== undefined ? it.diff : this.diff;
    const loc = walkLocate(it, files);
    const warns = loc.warns.slice();
    if (!files && this.diffNote) warns.push(this.diffNote);
    const state = it.state
      ? `<span class="wk-state ${it.state}">${it.state} ${esc(it.stateAt)}${it.stateUrl ? " " + esc(it.stateUrl) : ""}</span>` : "";
    return `
      <div class="wk-fhead">
        <span class="wk-num">${esc(it.num)}</span>
        <span class="wk-sev s-${it.sev}">${esc(it.sevText)}</span>${it.leak ? `<span class="wk-leakchip">LEAK</span>` : ""}
        <span class="wk-where">${esc(it.path)} · line ${it.line}</span>${state}
        <span class="grow"></span>
        ${it.link ? `<button type="button" class="wk-btn" data-act="o" data-tip="open the line on GitHub (o)">⧉ open</button>` : ""}
      </div>
      ${warns.length ? `<div class="wk-warns">${warns.map(w => `<div class="wk-warn">${esc(w)}</div>`).join("")}</div>` : ""}
      ${this.codeHtml(it, loc)}
      <div class="wk-comment" data-tip="exactly what c copies">${this.commentHtml(it)}</div>
      ${this.evidenceHtml(it)}
      <div class="wk-actions${d.menu ? " menu-open" : ""}">
        <button type="button" class="wk-btn accept" data-act="y" data-tip="accept: it should be raised, not posted yet (y)">✓ Accept <kbd>y</kbd></button>
        <button type="button" class="wk-btn dismiss" data-act="s" data-tip="dismiss: do not raise it (s)">✕ Dismiss <kbd>s</kbd></button>
        <button type="button" class="wk-btn defer" data-act="f" data-tip="come back to it later (f)">⏸ Defer <kbd>f</kbd></button>
        <span class="grow"></span>
        <button type="button" class="wk-btn more" data-act="m" aria-haspopup="menu" aria-expanded="${!!d.menu}" data-tip="edit, copy, open, posted, undo (m)">More ▾</button>
        ${d.menu ? `<div class="wk-menu" role="menu">${walkSoloMode() ? "" : `
          <button type="button" role="menuitem" data-act="a">Ask in the terminal<kbd>a</kbd></button>`}
          <button type="button" role="menuitem" data-act="e">Edit the comment<kbd>e</kbd></button>
          <button type="button" role="menuitem" data-act="c">Copy the comment<kbd>c</kbd></button>
          <button type="button" role="menuitem" data-act="o"${it.link ? "" : " disabled"}>Open the line on GitHub<kbd>o</kbd></button>
          <button type="button" role="menuitem" data-act="d">Mark posted<kbd>d</kbd></button>
          <hr>
          <button type="button" role="menuitem" data-act="u"${it.state ? "" : " disabled"}>Undo, set it back to open<kbd>u</kbd></button>
        </div>` : ""}
      </div>
      ${this.threadHtml(it)}`;
  },

  // One file of the branch's patch, all its hunks. j and k step to the next file.
  filePane(it) {
    const f = it.file;
    const at = this.at && this.at.key === it.key ? this.at.li : -1;
    const hook = typeof walkPrAfterLine === "function";
    const cap = this.allLines.has(it.key) ? f.lines.length : walkFileLines;
    const shown = f.lines.slice(0, cap);
    const words = walkWords(shown);
    const askBtn = (li, what) => hook ? `<button type="button" class="wk-ask" data-wp="ask" data-li="${li}" data-tip="ask the agent about this ${what}">ask the agent</button>` : "";
    const big = f.lines.length > walkBigFile && !this.allLines.has(it.key);
    const folded = big || this.folded.has(it.key);
    const rows = folded ? "" : (hook ? walkPrStale(f.path) : "") + shown.map((l, li) => `<div class="wk-l${l.t === "+" ? " add" : l.t === "-" ? " del" : l.t === "@" ? " hk" : ""}${li === at ? " at" : ""}" data-li="${li}"><span class="wk-lo">${
      l.o === null || l.o === undefined ? "" : l.o}</span><span class="wk-ln"${l.n !== null && l.t !== "-" ? ` data-ln="${l.n}" data-tip="comment on line ${l.n}"` : ""}>${
      l.n === null ? "" : l.n}</span><span class="wk-mk">${l.t === "@" ? "" : l.t === " " ? "" : l.t}</span><span class="wk-tx">${l.t === "@" ? esc(l.text) + askBtn(li, "hunk") : walkFileText(l.text, words.get(li))}</span></div>${
      hook && l.n !== null && l.t !== "-" ? walkPrAfterLine(f.path, l.n) : ""}`).join("");
    const cut = big ? `<button type="button" class="wk-more" data-all="1">⋯ a large file, ${f.lines.length} lines. Show all of them</button>`
      : f.lines.length > cap ? `<button type="button" class="wk-more" data-all="1">⋯ ${f.lines.length - cap} more lines, show them</button>` : "";
    const none = f.lines.length ? "" : `<div class="wk-warn">${f.status === "binary" ? "a binary file, so there are no lines to show. It changed in the commit, open it from the card's files to look" : f.from !== f.path ? "moved from " + esc(f.from) + ", nothing else changed" : "no line changes (a mode change)"}</div>`;
    const blocks = 5, filled = f.add + f.del ? Math.max(1, Math.round(blocks * f.add / (f.add + f.del))) : 0;
    const bar = Array.from({ length: f.add + f.del ? blocks : 0 }, (_, i) => `<i class="${i < filled ? "a" : "d"}"></i>`).join("");
    return `<div class="wk-file"><div class="wk-fbar"><button type="button" class="wk-fold" data-fold="1" aria-expanded="${!folded}" data-tip="${folded ? "show" : "hide"} this file's diff">${
      folded ? "▸" : "▾"}</button><span class="wk-num">${esc(it.num)}</span><span class="wk-fpath">${
      esc(f.path)}${f.from !== f.path ? " <span class=\"wk-was\">(was " + esc(f.from) + ")</span>" : ""}</span><span class="wk-fstat">${f.status === "binary" ? `<b class="wk-bin">binary</b>` : `<b class="a">+${f.add}</b><b class="d">-${f.del}</b><span class="wk-sq">${bar}</span>`}</span>${askBtn(Math.max(0, f.lines.findIndex(l => l.t !== "@")), "file")}</div>${
      none}${folded ? "" : `<div class="wk-code">${rows}</div>`}</div>${big || !folded ? cut : ""}`;
  },

  // The talk with the review card about this finding: the `Thread:` lines, oldest first, and a box to say more.
  threadHtml(it) {
    const turns = it.thread.map(t => `<div class="wk-turn ${t.who === "reviewer" ? "rv" : "op"}">
        <div class="wk-av">${t.who === "reviewer" ? "rv" : "you"}</div>
        <div class="wk-bub"><div class="wk-who"><b>${t.who === "reviewer" ? "review card" : "you"}</b> · ${esc(walkWhen(t.at))}</div>
          <div class="wk-said">${esc(t.text).replace(/`([^`]+)`/g, "<code>$1</code>")}</div></div></div>`).join("");
    const draft = this.drafts.get(it.key) || "";
    return `<section class="wk-thread">
        <h3>Thread with the review card <span>${it.thread.length ? "· " + it.thread.length + (it.thread.length === 1 ? " turn" : " turns") + ", newest last" : "· ask it anything about this finding"}</span></h3>
        ${turns}${walkWaiting(it) ? `<div class="wk-wait">waiting for the review card to answer</div>` : ""}
        <div class="wk-reply">
          <textarea id="walk-reply" data-morph-key="${esc(it.key)}" spellcheck="true" aria-label="reply to the review card"
            placeholder="Reply to the review card about this finding…">${esc(draft)}</textarea>
          <div class="wk-rfoot"><span>sent tagged</span><span class="tag">finding ${esc(it.num)} · ${esc(it.path.split("/").pop())}:${it.line}</span>
            <span class="grow"></span><button type="button" class="wk-btn go" data-act="send" data-tip="send it to the review card (ctrl-enter)">Send ⏎</button></div>
        </div>
      </section>`;
  },

  // The head tree's copy of a file as lines, or null while it is unread or the run folder has no `src/` for it. The
  // read starts the first time a file is drawn and repaints when it lands. The head does not move, so it is kept.
  headOf(path) {
    if (!path || !dock.taskId) return null;
    const have = this.head.get(path);
    if (have !== undefined) return have && have.lines;
    this.head.set(path, null);
    const gen = dock.gen;
    api(`/v1/tasks/${dock.taskId}/files/text?path=${encodeURIComponent("src/" + path)}`).then(r => {
      if (gen !== dock.gen) return;
      const lines = String(r.text || "").replace(/\r\n/g, "\n").split("\n");
      if (lines.length && lines[lines.length - 1] === "") lines.pop();
      this.head.set(path, { lines });
      if (dock.open) dockPaint();
    }).catch(() => {});
    return null;
  },

  codeHtml(it, loc) {
    if (!loc.hunk) {
      return `<div class="wk-code"><div class="wk-l at"><span class="wk-ln">${it.line}</span><span class="wk-mk">▸</span><span class="wk-tx">${
        esc(it.code)}</span></div></div>`;
    }
    const ctx = this.ctx.key === it.key ? this.ctx : { above: 3, below: 3 };
    // Past the hunk the lines come from the head tree, when the run folder has it. Only the lines the view can reach
    // are built, since a file can be thousands of lines.
    let ls = loc.hunk.lines, idx = loc.idx;
    const head = this.headOf(loc.path);
    if (head) {
      const nums = ls.filter(l => l.n !== null).map(l => l.n);
      const first = Math.min(...nums), last = Math.max(...nums);
      const pre = [], post = [];
      for (let n = Math.max(1, first - ctx.above); n < first; n++) pre.push({ t: " ", n, text: head[n - 1] });
      for (let n = last + 1; n <= Math.min(head.length, last + ctx.below); n++) post.push({ t: " ", n, text: head[n - 1] });
      ls = pre.concat(ls, post);
      idx += pre.length;
    }
    const from = Math.max(0, idx - ctx.above), to = Math.min(ls.length - 1, idx + ctx.below);
    const rows = [];
    for (let i = from; i <= to; i++) {
      const l = ls[i];
      const mk = l.t === "+" ? "+" : l.t === "-" ? "-" : " ";
      rows.push(`<div class="wk-l${l.t === "+" ? " add" : l.t === "-" ? " del" : ""}${i === idx ? " at" : ""}"><span class="wk-ln">${
        l.n === null ? "" : l.n}</span><span class="wk-mk">${mk}${i === idx ? "▸" : ""}</span><span class="wk-tx">${
        esc(l.text) || "&nbsp;"}</span></div>`);
    }
    let above = from, below = ls.length - 1 - to;
    if (head) {
      // What is left of the file past the window is not in `ls`, so count it from the numbers.
      const firstN = ls.find(l => l.n !== null), lastN = [...ls].reverse().find(l => l.n !== null);
      if (firstN) above += firstN.n - 1;
      if (lastN) below += Math.max(0, head.length - lastN.n);
    }
    return `<div class="wk-code">${
      above > 0 ? `<button type="button" class="wk-more" data-more="above">⋯ ${above} more above</button>` : ""}${
      rows.join("")}${
      below > 0 ? `<button type="button" class="wk-more" data-more="below">⋯ ${below} more below</button>` : ""}</div>`;
  },

  commentHtml(it) {
    const flash = it.flash && it.flash.until > Date.now() ? it.flash.lines : null;
    return it.comment.split("\n").map((l, i) => `<div class="wk-cl${flash && flash.has(i) ? " flash" : ""}${
      i === 0 ? " lab" : ""}">${esc(l).replace(/`([^`]+)`/g, "<code>`$1`</code>") || "&nbsp;"}</div>`).join("");
  },

  evidenceHtml(it) {
    if (!it.evLines.length) return "";
    const f = re => { for (const l of it.evLines) { const m = re.exec(l); if (m) return m[1]; } return ""; };
    const cause = f(/^Cause:\s*([^(.]*)/).trim();
    const test = f(/^Test status:\s*(\S+)/).replace(/[.,]$/, "");
    const found = f(/^Found:\s*([a-z]+)/i);
    const bits = [cause, test ? (/^none/i.test(test) ? "no test" : "test: " + test) : "", found.toLowerCase()].filter(Boolean);
    const open = this.evOpen.has(it.key);
    return `<div class="wk-ev${open ? " open" : ""}"><button type="button" class="wk-evh" data-ev="1" aria-expanded="${open}">${
      open ? "▾" : "▸"} Evidence <span>${esc(bits.join(" · "))}</span></button>${
      open ? `<pre>${esc(it.evLines.filter(l => !walkThreadRe.test(l)).join("\n"))}</pre>` : ""}</div>`;
  },

  // A write that was refused: yours against what is on disk, and a way through either side.
  compare(it, c) {
    return `
      <div class="wk-fhead"><span class="wk-num">${esc(it.num)}</span><span class="wk-where">this file changed while you were editing it</span></div>
      ${c.said ? `<div class="wk-warns"><div class="wk-warn">${esc(c.said)}</div></div>` : ""}
      <div class="wk-cmp">
        <div><div class="wk-cmph">yours</div><pre id="walk-cmp-mine">${esc(c.mine)}</pre></div>
        <div><div class="wk-cmph">on disk</div><pre id="walk-cmp-disk">${esc(c.diskComment)}</pre></div>
      </div>
      <div class="wk-actions">
        <button type="button" class="go" data-act="keep" data-tip="write your comment over what is there now">keep mine</button>
        <button type="button" data-act="take" data-tip="drop your edit and use what is on disk">take theirs</button>
      </div>`;
  }
};

// ── keys and actions ────────────────────────────────────

function walkKeydown(e) {
  if (e.ctrlKey || e.metaKey || e.altKey) return;
  const t = e.target;
  if (t && (t.tagName === "TEXTAREA" || t.tagName === "INPUT" || t.tagName === "SELECT")) return;
  const k = e.key;
  const key = k === "Enter" ? "C" : k;
  if (k === "Enter" && t && (t.tagName === "BUTTON" || t.tagName === "A")) return;
  if (k === "Escape" && dock.menu) { e.preventDefault(); walkMenu(false); return; }
  const pop = document.getElementById("walk-share-pop");
  if (k === "Escape" && pop && !pop.hidden) { e.preventDefault(); walkShareToggle(false); return; }
  if (k === "Escape" && !dock.editing && !dock.conflict) { e.preventDefault(); walkClose(); return; }
  if (!"aAecCopsdyfujkgmn[]".includes(key) || key.length !== 1) return;
  if (dock.editing || dock.conflict) return;
  e.preventDefault();
  e.stopPropagation();
  walkAct(key);
}

async function walkAct(k) {
  if (k === "j") return dockStep(1);
  if (k === "k") return dockStep(-1);
  if (walkB() && (k === "n" || k === "p" || k === "nc" || k === "pc")) return walkChange(k === "n" || k === "nc" ? 1 : -1);
  if (walkB() && typeof walkPrStepComment === "function" && (k === "]" || k === "[" || k === "nm" || k === "pm")) {
    return walkPrStepComment(k === "]" || k === "nm" ? 1 : -1);
  }
  if (k === "g") {
    const it = dock.items.find(i => !i.state);
    if (it) dockSelect(it.key);
    return;
  }
  const it = dockCurrent();
  if (!it || it.kind === "file") return;
  if (k === "keep") return walkKeepMine(it);
  if (k === "take") return walkTakeTheirs(it);
  if (dock.editing || dock.conflict) return;
  const at = `${it.num} ${it.path.split("/").pop()}:${it.line}`;
  switch (k) {
    case "a": return walkAsk(`about ${at}, `, false);
    case "A": return walkAsk(`about ${at}, do we care? do we know?`, true);
    case "e": return walkEdit(it);
    case "c": return void walkCopy(it.comment, "copied the comment");
    case "C":
      if (await walkCopy(it.comment, "copied the comment")) walkOpenLink(it);
      return;
    case "o": return walkOpenLink(it);
    case "p": case "d": return walkPosted(it);
    case "y": return void walkWriteState(it, `Walk: accepted ${walkNow()}`, "accepted");
    case "s": return void walkWriteState(it, `Walk: skipped ${walkNow()}`, "skipped");
    case "f": return void walkWriteState(it, `Walk: deferred ${walkNow()}`, "deferred");
    case "m": return walkMenu();
    case "u":
      if (!it.state) { toast("nothing to undo", "this finding is still open"); return; }
      return void walkWriteState(it, null, "open");
  }
}

// A keystroke in the operator's own terminal, not a message. `POST /message` types and presses Enter and refuses a
// part-written line, which is right for someone else talking and wrong here. One frame, so it is not a chunked
// paste. `a` leaves the line unfinished and the cursor at its end, `A` submits.
function walkAsk(text, submit) {
  if (typeof termSock === "undefined" || !termSock || termSock.readyState !== WebSocket.OPEN) {
    toast("the terminal is not connected", "there is nobody to ask yet");
    return;
  }
  sendInput(text);
  if (submit) setTimeout(() => sendInput("\r"), 60);
  walkSheet(true);
  if (term) term.focus();
}

// The phone's terminal sheet (phone.css). `open` forces a side, no argument flips it. On a wide screen there is no
// sheet and this only keeps the class, which nothing there reads.
function walkSheet(open) {
  const body = document.querySelector(".term-body");
  const btn = document.getElementById("walk-sheet");
  if (!body) return;
  const on = open === undefined ? !body.classList.contains("sheet-open") : !!open;
  body.classList.toggle("sheet-open", on);
  if (btn) { btn.setAttribute("aria-expanded", String(on)); btn.textContent = on ? "▾ terminal" : "▴ terminal"; }
  if (on && open === undefined && term) term.focus();
}

async function walkCopy(text, said) {
  try {
    await navigator.clipboard.writeText(text);
  } catch (e) {
    // Reading or writing the clipboard is a permission that a share origin has not been asked for. A selection
    // and the browser's own copy command need none.
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.cssText = "position:fixed;opacity:0;top:0;left:0";
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try { ok = document.execCommand("copy"); } catch (e2) {}
    ta.remove();
    if (!ok) { toast("could not copy it", e && e.message ? e.message : "the clipboard refused"); return false; }
  }
  toast(said || "copied", text.split("\n")[0]);
  return true;
}

function walkOpenLink(it) {
  if (!it.link) { toast("no link", "the third line of this file is not a link"); return; }
  // The one way this board opens a link into a reused tab (u-006, defined in terminal-links.js). Not a
  // window.open of our own.
  openLinkReused(it.link);
}

async function walkPosted(it) {
  const url = await askUser({
    title: `mark ${it.num} posted`,
    body: "the URL of the comment on GitHub, if you have it. enter to skip.",
    input: true, placeholder: "https://github.com/...",
    buttons: [{ label: "cancel", value: null }, { label: "mark posted", value: true, style: "go" }]
  });
  if (url === null) return;
  const u = String(url).trim();
  return void walkWriteState(it, `Walk: posted ${walkNow()}${u ? " " + u : ""}`, "done", u);
}

// The one write of a finding's text. A pulls row's finding is named by its key, a file by its name.
async function walkPut(taskId, name, text, hash, eol, it) {
  if (walkTenant.prId && it) {
    return api(`/v1/prs/${encodeURIComponent(walkTenant.prId)}/findings/${encodeURIComponent(it.key)}`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text, hash, eol })
    });
  }
  return api(`/v1/tasks/${taskId}/files/text?path=${encodeURIComponent("findings/" + name)}`, {
    method: "PUT", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text, hash, eol })
  });
}

// Takes the new text into the item and the cache without waiting for the poll. The mtime is left alone on
// purpose, so the poll still re-reads it, and `wrote` lets that read know the change was ours.
function walkAdopt(it, text, hash, key) {
  const fresh = walkParseFinding(it.name, text, hash, it.eol, { mtime: it.mtime, size: it.size });
  fresh.wrote = hash;
  fresh.key = it.key;
  fresh.isNew = it.isNew;
  if (walkTenant.prId) {
    // The walk state is not in the text here, and the daemon may have given an edited finding a new key.
    fresh.key = key || it.key;
    if (dock.cur === it.key) dock.cur = fresh.key;
    fresh.diff = it.diff;
    fresh.num = it.num;
    fresh.link = it.link;
    fresh.state = it.state; fresh.stateAt = it.stateAt; fresh.stateUrl = it.stateUrl;
  }
  const i = dock.items.indexOf(it);
  if (i >= 0) dock.items[i] = fresh;
  if (!walkTenant.prId) walkTenant.cache.set(it.name, fresh);
  return fresh;
}

// accepted, posted, dismissed, undo. Only the Walk line changes, so when the file has moved on it is safe to say the same
// thing again on what the daemon hands back, once. An edit is not like that and goes through the compare.
async function walkWriteState(it, line, state, url) {
  if (walkTenant.prId) return walkMark(it, state, url);
  let text = it.text, hash = it.hash;
  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      const out = walkSetWalkLine(text, line);
      const res = await walkPut(dock.taskId, it.name, out, hash, it.eol);
      walkAdopt(it, out, res.hash);
      dockPaint();
      return true;
    } catch (e) {
      if (e.status === 409 && e.body && e.body.hash && attempt === 0) { text = e.body.text; hash = e.body.hash; continue; }
      toast("could not write it", e.message);
      return false;
    }
  }
  return false;
}

// A mark on a pulls row's finding: the daemon replaces that finding's line in walk.txt and answers the counts, which
// the row in the pulls view takes at once.
async function walkMark(it, state, url) {
  try {
    const body = { state };
    if (url) body.url = url;
    const out = await pullsPost(`/v1/prs/${encodeURIComponent(walkTenant.prId)}/findings/${encodeURIComponent(it.key)}/walk`, body);
    const w = (out && out.walk) || { state, at: "", url: "" };
    it.state = walkUiState(w.state); it.stateAt = w.at || ""; it.stateUrl = w.url || "";
    const row = typeof pulls === "undefined" ? null : pulls.rows.find(r => r.id === walkTenant.prId);
    if (row && out && out.counts) { row.walk = out.counts; pullsChanged(); }
    dockPaint();
    return true;
  } catch (e) {
    toast("could not mark it", e.message);
    return false;
  }
}

function walkEdit(it) {
  dock.editing = { key: it.key, text: it.text, hash: it.hash };
  const pane = document.getElementById("walk-item");
  // setHTML remembers what it last painted, and this is not that.
  pane.__paintedFrom = null;
  pane.innerHTML = `
    <div class="wk-fhead"><span class="wk-num">${esc(it.num)}</span><span class="wk-where">editing the comment</span></div>
    <textarea id="walk-edit-text" class="wk-edit" spellcheck="false" aria-label="the comment"></textarea>
    <div class="wk-actions">
      <button type="button" class="go" data-act="save" data-tip="write it (ctrl-s)">save</button>
      <button type="button" data-act="cancel" data-tip="leave the file alone (escape)">cancel</button>
    </div>`;
  const ta = document.getElementById("walk-edit-text");
  ta.value = it.comment;
  ta.focus();
}

function walkEditDone() {
  dock.editing = null;
  dockPaint();
  document.getElementById("walk-drawer").focus({ preventScroll: true });
}

async function walkSave() {
  const ed = dock.editing;
  const it = ed && dock.items.find(i => i.key === ed.key);
  if (!it) { walkEditDone(); return; }
  const mine = document.getElementById("walk-edit-text").value;
  const out = walkRebuild(ed.text, mine);
  try {
    const res = await walkPut(dock.taskId, it.name, out, ed.hash, it.eol, it);
    walkAdopt(it, out, res.hash, res.key);
    toast("saved", it.name);
    walkEditDone();
  } catch (e) {
    if (e.status === 409 && e.body && e.body.hash) {
      // Nothing was written. Both sides are kept on screen and it is the operator's call which one stands.
      const disk = walkParseFinding(it.name, e.body.text, e.body.hash, it.eol);
      dock.editing = null;
      dock.conflict = { key: it.key, mine, disk: e.body.text, diskHash: e.body.hash, diskComment: disk.comment,
        said: walkTenant.prId ? e.message : "" };
      dockPaint();
      return;
    }
    toast("could not save it", e.message);
  }
}

async function walkKeepMine(it) {
  const c = dock.conflict;
  if (!c) return;
  const out = walkRebuild(c.disk, c.mine);
  try {
    const res = await walkPut(dock.taskId, it.name, out, c.diskHash, it.eol, it);
    walkAdopt(it, out, res.hash, res.key);
    dock.conflict = null;
    toast("kept yours", it.name);
    dockPaint();
  } catch (e) {
    if (e.status === 409 && e.body && e.body.hash) {
      // It moved again while the compare was open. Show the newer disk side rather than overwrite it blind.
      const disk = walkParseFinding(it.name, e.body.text, e.body.hash, it.eol);
      dock.conflict = Object.assign({}, c, { disk: e.body.text, diskHash: e.body.hash, diskComment: disk.comment });
      dockPaint();
      return;
    }
    toast("could not save it", e.message);
  }
}

function walkTakeTheirs(it) {
  const c = dock.conflict;
  if (!c) return;
  dock.conflict = null;
  // The daemon's copy becomes ours, so the next write quotes its hash.
  walkAdopt(it, c.disk, c.diskHash);
  dockPaint();
}

// The review panel the walker launched: cards whose launcher is the walker and whose runner is still up, plus one
// while the live walker has started the panel and launched nothing yet (the daemon's `activity.panel`).
function walkPanelLive(walkerId) {
  if (typeof lastTasks === "undefined" || !walkerId) return 0;
  const w = lastTasks.find(t => t.id === walkerId);
  return lastTasks.filter(t => cardLive(t) && (l => !!l && l.id === walkerId)(launcherOf(t, lastTasks))).length +
    (cardLive(w) && w.activity && w.activity.panel ? 1 : 0);
}

// When the panel's merged.md has landed and was not applied, ask once per version of it what to do with it.
const walkPanelAsked = new Set();
async function walkPanelAsk(prId) {
  if (!dock.open || walkPanelLive(dock.taskId)) return;
  const base = `/v1/prs/${encodeURIComponent(prId)}/panel`;
  let p;
  try { p = await api(base); } catch (e) { return; }
  if (!p.found || p.applied || !p.count || walkPanelAsked.has(p.hash)) return;
  walkPanelAsked.add(p.hash);
  const skip = p.skipped ? `, ${p.skipped} line${p.skipped === 1 ? "" : "s"} skipped` : "";
  const mode = await askUser({
    title: "the review panel is done",
    body: `It wrote ${p.count} finding${p.count === 1 ? "" : "s"}${skip}. Keep both lists, merge in the ones on lines ` +
      `the drawer does not have, or replace the drawer's findings with the panel's?`,
    buttons: [{ label: "not now", value: null }, { label: "replace", value: "replace" },
      { label: "merge", value: "merge" }, { label: "keep both", value: "both", style: "go" }]
  });
  if (!mode) { walkPanelAsked.delete(p.hash); return; }
  try {
    await pullsPost(base, { mode, hash: p.hash });
    toast("review panel", mode === "both" ? "kept both" : mode === "merge" ? "merged" : "replaced");
    dockResync();
  } catch (e) {
    toast("could not apply the panel", e.message);
  }
}

// ── the thread with the review card ─────────────────────

// The finding in a few words for the rail: its first bullet, else the code on the label line.
function walkTitle(it) {
  const b = it.comment.split("\n").slice(1).map(l => l.replace(/^\s*[*-]\s*/, "").trim()).find(Boolean);
  return b || it.code || it.label;
}

function walkWaiting(it) { return it.thread.length > 0 && it.thread[it.thread.length - 1].who === "operator"; }

function walkWhen(at) {
  const t = new Date(at);
  if (isNaN(t)) return at;
  const hm = t.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  return t.toDateString() === new Date().toDateString() ? hm : t.toLocaleDateString([], { month: "short", day: "numeric" }) + " " + hm;
}

function walkSoloMode() { return !!document.querySelector("#walk-drawer.solo"); }

function walkMenu(open) {
  dock.menu = open === undefined ? !dock.menu : !!open;
  dockPaint();
  const to = document.querySelector(dock.menu ? "#walk-drawer .wk-menu button:not([disabled])" : '#walk-drawer [data-act="m"]');
  if (to) to.focus({ preventScroll: true });
}

// The walk in a tab of its own (walk.html), on the same card and the same findings.
function walkPopOut() {
  if (!dock.taskId) return;
  const q = "task=" + encodeURIComponent(dock.taskId) + (walkTenant.prId ? "&pr=" + encodeURIComponent(walkTenant.prId) : "") +
    (walkTenant.dir ? "&dir=" + encodeURIComponent(walkTenant.dir) : "") + (walkTenant.mode ? "&mode=" + walkTenant.mode : "");
  window.open("/walk.html#" + q, "atrium-walk-" + dock.taskId);
}

// A line added at the end of Evidence, every other line kept as it was.
function walkAppendEv(text, line) {
  const lines = text.split("\n");
  if (lines.length && lines[lines.length - 1] === "") lines.pop();
  if (!lines.some((l, i) => i >= 3 && l.trim() === "Evidence")) lines.push("", "Evidence");
  lines.push(line);
  return lines.join("\n") + "\n";
}

// Adding a turn only appends, so a file the review card wrote meanwhile is safe to append to again, once.
async function walkAddLine(it, line) {
  let text = it.text, hash = it.hash;
  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      const out = walkAppendEv(text, line);
      const res = await walkPut(dock.taskId, it.name, out, hash, it.eol, it);
      walkAdopt(it, out, res.hash, res.key);
      dockPaint();
      return true;
    } catch (e) {
      if (e.status === 409 && e.body && e.body.hash && attempt === 0) { text = e.body.text; hash = e.body.hash; continue; }
      toast("could not write it to the thread", e.message);
      return false;
    }
  }
  return false;
}

// The reply goes into the finding's file as an operator turn, then to the review card as a say (queued, never typed
// over a human), tagged with the finding and telling it where its answer goes.
async function walkReply() {
  const it = dockCurrent();
  const ta = document.getElementById("walk-reply");
  if (!it || !ta || !dock.taskId) return;
  const said = ta.value.trim();
  if (!said) return;
  const one = said.replace(/\r?\n/g, "\\n");
  if (!await walkAddLine(it, `Thread: operator ${walkNow()} ${one}`)) return;
  walkTenant.drafts.delete(it.key);
  const box = document.getElementById("walk-reply");
  if (box) box.value = "";
  const file = (walkTenant.prId ? "" : "findings/") + it.name;
  const text = `About review finding ${it.num} ${it.path}:${it.line} (${file}): ${said}\n\n` +
    `Answer in that finding's file: add one line at the end of Evidence, "Thread: reviewer <UTC time> <your answer>", ` +
    `with any newline in the answer written as \\n. Change nothing else in the file.`;
  await walkReviewSay(text);
}

async function walkReviewSay(text) {
  try {
    await api(`/v1/tasks/${encodeURIComponent(dock.taskId)}/message`, {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text })
    });
  } catch (e) {
    toast("it is in the thread but did not reach the review card", e.message);
  }
}

// ── the drawer's own wiring ─────────────────────────────

function walkApplyWidth() {
  const d = document.getElementById("walk-drawer");
  if (!d || d.classList.contains("solo") || d.classList.contains("wk-b")) return;
  let w = 0;
  try { w = Number(localStorage.getItem("atrium.walk.w")) || 0; } catch (e) {}
  if (window.matchMedia("(max-width: 900px)").matches) w = 0;
  d.style.width = w ? w + "px" : "";
}

// Where the open drawer lies. Never beside the terminal: a pane that loses width is a pty resize, and the runner
// redraws its whole conversation for one. The list's column when it shows at 320px or more, else over the
// terminal's right edge. A narrow window keeps phone.css's stack, which never sends a resize either.
function walkListSpot() {
  const lay = document.getElementById("term-layout");
  const list = document.getElementById("term-list");
  if (!lay || !list || list.parentElement !== lay) return null;
  if (window.matchMedia("(max-width: 900px)").matches || lay.classList.contains("tl-off")) return null;
  if (getComputedStyle(list).display === "none" || list.offsetWidth < WALK_LIST_MIN) return null;
  return { lay, list };
}

// Where a branch walk's files lie, by the whole window and never the pane or the divider: a narrow window gives the
// left rail to the files, a wide one keeps the card tiles there and the files beside the diff.
const WALK_WIDE = 1400;
function walkRailSpot() {
  if (window.innerWidth >= WALK_WIDE) return null;
  const lay = document.getElementById("term-layout");
  const list = document.getElementById("term-list");
  if (!lay || !list || list.parentElement !== lay) return null;
  if (window.matchMedia("(max-width: 900px)").matches || lay.classList.contains("tl-off")) return null;
  if (getComputedStyle(list).display === "none") return null;
  return { lay, list };
}

// The branch walk: the files replace the card list's column and the diff lies over the top of the terminal.
function walkB() { return dock.open && (dock.items.length ? dock.items[0].kind === "file" : dock.fileWalks.has(dock.taskId)); }

function walkPlace() {
  const d = document.getElementById("walk-drawer");
  if (!d || !walkHome) return;
  const b = walkB();
  const lspot = d.hidden ? null : walkListSpot();
  const spot = b ? null : lspot;
  d.classList.toggle("wk-b", b);
  const files = document.getElementById("walk-files");
  const rail = document.getElementById("walk-rail");
  const bspot = b && !d.hidden ? walkRailSpot() : null;
  const railTo = bspot ? files : d.querySelector(".walk-body");
  if (files && rail && rail.parentElement !== railTo) railTo.insertBefore(rail, railTo.firstChild);
  if (files) {
    files.hidden = railTo !== files;
    if (!files.hidden) {
      const l = bspot.list;
      Object.assign(files.style, { left: l.offsetLeft + "px", top: l.offsetTop + "px",
        width: l.offsetWidth + "px", height: l.offsetHeight + "px" });
    }
  }
  const to = spot ? spot.lay : walkHome;
  if (d.parentElement !== to) {
    const had = d.contains(document.activeElement);
    if (spot) to.appendChild(d);
    else to.insertBefore(d, to.firstChild);
    if (had) d.focus({ preventScroll: true });
  }
  d.classList.toggle("in-list", !!spot);
  if (spot) {
    const l = spot.list;
    Object.assign(d.style, { left: l.offsetLeft + "px", top: l.offsetTop + "px",
      width: l.offsetWidth + "px", height: l.offsetHeight + "px" });
  } else {
    Object.assign(d.style, { left: "", top: "", width: "", height: "" });
    walkApplyWidth();
  }
  if (typeof walkPrBottom === "function") walkPrBottom();
  if (typeof placeToasts === "function") placeToasts();
  if (walkPlace.shown !== !d.hidden) { walkPlace.shown = !d.hidden; if (typeof placeTabBridge === "function") requestAnimationFrame(placeTabBridge); }
}

function walkGripDown(e) {
  const grip = e.currentTarget;
  const d = document.getElementById("walk-drawer");
  if (!d) return;
  const x0 = e.clientX, w0 = d.getBoundingClientRect().width;
  const room = d.parentElement ? d.parentElement.clientWidth : window.innerWidth;
  grip.setPointerCapture(e.pointerId);
  const move = ev => {
    const w = Math.max(320, Math.min(w0 + x0 - ev.clientX, room));
    d.style.width = w + "px";
  };
  const up = () => {
    grip.removeEventListener("pointermove", move);
    grip.removeEventListener("pointerup", up);
    grip.removeEventListener("pointercancel", up);
    try { localStorage.setItem("atrium.walk.w", String(Math.round(d.getBoundingClientRect().width))); } catch (e2) {}
  };
  grip.addEventListener("pointermove", move);
  grip.addEventListener("pointerup", up);
  grip.addEventListener("pointercancel", up);
}

(function walkWire() {
  const drawer = document.getElementById("walk-drawer");
  if (!drawer) return;
  walkHome = drawer.parentElement;
  const replace =() => { if (dock.open) walkPlace(); };
  addEventListener("resize", replace);
  const lay = document.getElementById("term-layout");
  const list = document.getElementById("term-list");
  if (window.ResizeObserver && list) new ResizeObserver(replace).observe(list);
  if (lay) new MutationObserver(replace).observe(lay, { attributes: true, attributeFilter: ["class"] });
  const files = document.createElement("aside");
  files.id = "walk-files"; files.className = "walk-files"; files.hidden = true; files.tabIndex = -1;
  if (lay) lay.appendChild(files);
  drawer.addEventListener("keydown", walkKeydown);
  files.addEventListener("keydown", walkKeydown);
  const onClick = e => {
    // Found before the menu shuts: walk.html repaints by innerHTML, which takes the clicked node out of the page.
    const el = e.target.closest("[data-act],[data-i],[data-more],[data-ev],[data-fold],[data-all],[data-wk]");
    const inDrawer = el && (drawer.contains(el) || files.contains(el));
    if (dock.menu && !e.target.closest('.wk-menu,[data-act="m"]')) { dock.menu = false; dockPaint(); }
    if (!inDrawer) return;
    if (el.dataset.i !== undefined) {
      const it = dock.items[Number(el.dataset.i)];
      if (it) dockSelect(it.key, true);
      return;
    }
    if (el.dataset.more) {
      const c = walkTenant.ctx;
      if (c.key !== dock.cur) { c.key = dock.cur; c.above = 3; c.below = 3; }
      c[el.dataset.more] += 5;
      dockPaint();
      return;
    }
    if (el.dataset.wk === "mode") return void walkModeSet(el.dataset.mode);
    if (el.dataset.wk === "landed") return void walkCommitSet(el.dataset.sha);
    if (el.dataset.wk === "close") return void walkBackToTerm();
    if (el.dataset.all) { walkTenant.allLines.add(dock.cur); dockPaint(); return; }
    if (el.dataset.fold) {
      const cur = dockCurrent();
      if (cur && cur.file && cur.file.lines.length > walkBigFile && !walkTenant.allLines.has(dock.cur)) walkTenant.allLines.add(dock.cur);
      else if (walkTenant.folded.has(dock.cur)) walkTenant.folded.delete(dock.cur);
      else walkTenant.folded.add(dock.cur);
      dockPaint();
      return;
    }
    if (el.dataset.ev) {
      if (walkTenant.evOpen.has(dock.cur)) walkTenant.evOpen.delete(dock.cur);
      else walkTenant.evOpen.add(dock.cur);
      dockPaint();
      return;
    }
    const a = el.dataset.act;
    if (a === "save") return void walkSave();
    if (a === "cancel") return walkEditDone();
    if (a === "send") return void walkReply();
    if (a !== "m" && dock.menu) { dock.menu = false; dockPaint(); }
    walkAct(a);
  };
  drawer.addEventListener("click", onClick);
  files.addEventListener("click", onClick);
  drawer.addEventListener("input", e => {
    const it = dockCurrent();
    if (it && e.target && e.target.id === "walk-reply") walkTenant.drafts.set(it.key, e.target.value);
  });
  // ctrl-s saves and escape leaves, the same reflexes the file editor has.
  drawer.addEventListener("keydown", e => {
    if (e.target && e.target.id === "walk-reply") {
      if ((e.ctrlKey || e.metaKey) && e.key === "Enter") { e.preventDefault(); e.stopPropagation(); walkReply(); }
      return;
    }
    if (e.target && e.target.id === "walk-edit-text") {
      if ((e.ctrlKey || e.metaKey) && e.key === "s") { e.preventDefault(); e.stopPropagation(); walkSave(); }
      else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); walkEditDone(); }
      return;
    }
  });
})();
