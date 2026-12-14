// ── getting a file out of a card ────────────────────────
//
// The counterpart to paste and drop. Those put bytes in; this takes them back
// out, which is the half that has no workaround at all once atrium is not on
// the machine you are sitting at.
//
// Every path comes from the server, including where "up" goes. The board never
// does path arithmetic, because that is where a traversal would come from if
// one were going to.

let filesAt = null;
let filesParent = "";

function toggleFiles() {
  const box = document.getElementById("d-files");
  const open = box.hidden;
  box.hidden = !open;
  document.getElementById("d-files-toggle").classList.toggle("open", open);
  if (open) loadFiles("");
}

// The attached session's directory, from the terminal bar.
//
// The card dialog with the file fold already open, rather than a second
// browser built into the pane. There is one containment check behind this,
// `internal/safepath`, and one listing endpoint, and a second front end onto
// them is a second place for the rules about what may be reached to be
// slightly different.
//
// It matters most in a popped-out window, and it works there for the same
// reason the board does: this is the daemon's own HTTP, so whatever carries
// the board over an overlay carries the file listing and the download with it.
// The machine being remote changes nothing about the path this takes.
// The attached session's directory, as a drawer in the pane.
//
// Opens over the terminal rather than beside it: the pane is already narrow in
// a popped-out window, and a split that leaves both halves too small to use is
// worse than one that swaps. The terminal keeps running underneath and its
// scrollback is untouched, so closing the drawer puts you back where you were.
function openTermFiles() {
  const box = document.getElementById("t-files-panel");
  if (!box) return;
  // CLOSING never needs a card. It used to share the `!termTask` guard with
  // opening, so a drawer left open while the terminal went away could not be
  // shut: the close button called a function that returned before touching
  // anything. Opening still needs one, since there is nothing to list without
  // a card.
  if (!box.hidden) { setTermFiles(false); return; }
  if (!termTask) return;
  setTermFiles(true);
  loadFiles("", termFilesCtx());
  focusFileList(termFilesCtx());
}

function setTermFiles(open, quiet) {
  const box = document.getElementById("t-files-panel");
  if (!box) return;
  box.hidden = !open;
  // Closed by any route means the next open starts its own history. Left set,
  // a drawer opened from the button after a terminal click would close itself
  // the first time an editor in it was shut.
  if (!open) {
    termFilesAuto = false;
    closeFileView(termFilesCtx(), true);
    if (!quiet) filesNavPush();
  }
  const btn = document.getElementById("t-files");
  if (btn) btn.classList.toggle("go", open);
  // The terminal's box changed, and xterm measures in characters, so it has to
  // be told. Without this the pane comes back with rows sized for the drawer.
  onTermResize();
}

// ESCAPE CLOSES THE DRAWER, and the editor first when one is open.
//
// Neither is a `<dialog>`, so neither gets this for free: they are panels
// inside the terminal pane, which is what lets the drawer replace the terminal
// rather than float over it. Everything else on this board that opens over
// something closes on escape, and these two were the exception nobody decided
// on.
//
// ONE LAYER PER PRESS, because they nest: the editor is drawn inside the
// drawer. Closing both on one press would be right for the case the editor
// opened the drawer, and `closeEditor` handles exactly that case by itself.
//
// Not routed through xterm's key handler. The drawer sets `#t-screen` to
// `display: none`, so while it is open there is no terminal on screen and no
// question about whether the runner wanted this key.
function drawerKey(e) {
  const drawer = document.getElementById("t-files-panel");
  if (!drawer || drawer.hidden) return;
  const ed = document.getElementById("t-edit");
  if (ed && !ed.hidden) {
    // The textarea has its own handler and has already run. Anything else with
    // focus, a button or the list, gets the same answer from here.
    if (e.key !== "Escape" || (e.target && e.target.id === "t-edit-text")) return;
    e.preventDefault();
    closeEditor();
    return;
  }
  const ctx = termFilesCtx();
  const pos = filesPos.term;
  if (e.key === "Escape") {
    e.preventDefault();
    if (pos.viewing) { closeFileView(ctx); return; }
    if (pos.q) { setFilesQ(ctx, ""); paintFiles(ctx); focusFileList(ctx); return; }
    setTermFiles(false);
    if (term) term.focus();
    return;
  }
  // The rest only from inside the drawer or the file shown in it, so a key meant for anything else is left alone.
  const t = e.target;
  const inFrame = t && t.ownerDocument && t.ownerDocument !== document;
  if (!inFrame && !(t && drawer.contains(t))) return;
  if (t && t.id === ctx.q) return;
  if (t && /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) && t.type !== "checkbox") return;
  if (e.ctrlKey || e.metaKey || (e.altKey && e.key !== "ArrowUp")) return;
  if (pos.viewing && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
    e.preventDefault();
    stepFileView(ctx, e.key === "ArrowLeft" ? -1 : 1);
    return;
  }
  const list = document.getElementById(ctx.list);
  const page = Math.max(1, Math.floor(list.clientHeight / 26) - 1);
  const go = to => { moveFileCur(ctx, to); if (pos.viewing) followFileCur(ctx); };
  switch (e.key) {
    case "ArrowDown": e.preventDefault(); go(pos.cur + 1); break;
    case "ArrowUp":
      e.preventDefault();
      if (e.altKey) termFilesUp(); else go(pos.cur - 1);
      break;
    case "PageDown": e.preventDefault(); go(pos.cur + page); break;
    case "PageUp": e.preventDefault(); go(pos.cur - page); break;
    case "Home": e.preventDefault(); go(0); break;
    case "End": e.preventDefault(); go(pos.shown.length - 1); break;
    case "Enter": e.preventDefault(); openFileRow(ctx, pos.cur); break;
    case "Backspace": e.preventDefault(); termFilesUp(); break;
    case " ": {
      e.preventDefault();
      const cb = list.querySelector(`.frow[data-i="${pos.cur}"] .fpick`);
      if (cb) { cb.checked = !cb.checked; paintPicked(ctx); }
      break;
    }
    case "/": {
      e.preventDefault();
      const q = document.getElementById(ctx.q);
      if (q) { q.focus(); q.select(); }
      break;
    }
  }
}
document.addEventListener("keydown", drawerKey);

// Which browser is being driven, so one implementation serves both.
//
// The alternative was a second copy of the listing, the walk and the download
// link for the pane, which is exactly the drift the containment rules must not
// have: two front ends onto one endpoint that disagree about what may be
// reached is how a check gets fixed in one of them.
function termFilesCtx() {
  return {
    id: termTask && termTask.id, at: "term",
    where: "t-files-where", up: "t-files-up", zip: "t-files-zip",
    del: "t-files-del", list: "t-files-list", note: "t-files-note",
    q: "t-files-q", qn: "t-files-qn", view: "t-fview"
  };
}
function dialogFilesCtx() {
  return {
    id: current && current.id, at: "dialog",
    where: "d-files-where", up: "d-files-up", zip: "d-files-zip",
    del: "d-files-del", list: "d-files-list", note: "d-files-note"
  };
}

// Where each browser is standing. Two of them, because the dialog and the pane
// can be open on different directories and one shared variable made walking in
// one of them move the other.
function filesPlace() {
  return { at: "", parent: "", root: "", rows: [], shown: [], total: 0, truncated: false, big: false, q: "", cur: -1,
    viewing: "", err: null };
}
const filesPos = { dialog: filesPlace(), term: filesPlace() };

// How every list is sorted, folders always first. Kept in this browser, since it is how this person reads a folder.
const FILES_SORT_KEY = "atrium.files.sort";
let filesSort = (() => {
  try {
    const s = JSON.parse(localStorage.getItem(FILES_SORT_KEY) || "");
    if (s && ["name", "size", "mtime"].includes(s.key)) return { key: s.key, desc: !!s.desc };
  } catch (e) {}
  return { key: "name", desc: false };
})();

function setFilesQ(ctx, q) {
  filesPos[ctx.at].q = q;
  const box = ctx.q && document.getElementById(ctx.q);
  if (box) box.value = q;
}

function focusFileList(ctx) {
  const list = document.getElementById(ctx.list);
  if (list) list.focus({ preventScroll: true });
}

async function loadFiles(path, ctx, keepQ) {
  ctx = ctx || dialogFilesCtx();
  if (!ctx.id) return;
  const pos = filesPos[ctx.at];
  const ask = path || "";
  if (!keepQ && ask !== pos.at) setFilesQ(ctx, "");
  pos.err = null;
  let res;
  try {
    // A folder cut at the room's cap is filtered by the room, so the filter finds what the cut left out.
    res = await api(`/v1/tasks/${ctx.id}/files/list` +
      (ask ? `?path=${encodeURIComponent(ask)}` : "") +
      (pos.q && pos.big ? `${ask ? "&" : "?"}q=${encodeURIComponent(pos.q)}` : ""));
  } catch (e) {
    pos.err = { msg: e.message, status: e.status || 0, path: ask };
    paintFiles(ctx);
    return;
  }
  const moved = pos.at !== res.path;
  pos.at = res.path;
  pos.parent = res.parent || "";
  pos.root = res.root || "";
  pos.rows = res.entries || [];
  pos.truncated = !!res.truncated;
  pos.total = res.total || pos.rows.length;
  if (!pos.q || !pos.big) pos.big = pos.truncated;
  if (moved) pos.cur = pos.rows.length ? 0 : -1;
  // Kept for the dialog's own callers, which still read the old names.
  if (ctx.at === "dialog") { filesAt = res.path; filesParent = pos.parent; }
  paintFiles(ctx);
  if (ctx.at === "term") filesNavPush();
}

// The drawer's place in the browser's history, so Back returns to the last folder or file. The URL stays the same.
let filesNavApplying = false;
function filesNavPush(replace) {
  if (filesNavApplying) return;
  const drawer = document.getElementById("t-files-panel");
  const pos = filesPos.term;
  const files = drawer && !drawer.hidden && termTask ? { card: termTask.id, at: pos.at, viewing: pos.viewing } : null;
  const was = history.state || {};
  if (JSON.stringify(was.files || null) === JSON.stringify(files)) return;
  const now = Object.assign({}, was, { files });
  if (replace) history.replaceState(now, "");
  else history.pushState(now, "");
}

// Registered after board.js's, which attaches the card first. A state for another card is left to that one.
addEventListener("popstate", async e => {
  const f = e.state && e.state.files;
  const drawer = document.getElementById("t-files-panel");
  if (!drawer) return;
  filesNavApplying = true;
  try {
    if (!f) { if (!drawer.hidden) setTermFiles(false); return; }
    if (!termTask || bareId(termTask.id) !== bareId(f.card)) return;
    const ctx = termFilesCtx(), pos = filesPos.term;
    if (drawer.hidden) setTermFiles(true);
    if (pos.at !== f.at) await loadFiles(f.at, ctx);
    const e2 = f.viewing && pos.shown.find(r => r.path === f.viewing);
    if (e2) { moveFileCur(ctx, pos.shown.indexOf(e2)); openFileView(ctx, e2); } else closeFileView(ctx, true);
  } finally {
    filesNavApplying = false;
  }
});


// A room that is not connected answers from the hub with one of these.
function filesOffline(status) { return status === 502 || status === 503 || status === 504; }

function filesHead() {
  const b = (k, label, right) => `<button type="button" class="fsort${right ? " r" : ""}${filesSort.key === k ? " on" : ""}"
    data-sort="${k}" data-tip="sort by ${label}">${label}${filesSort.key === k ?
      `<i>${filesSort.desc ? "&#9662;" : "&#9652;"}</i>` : ""}</button>`;
  return `<div class="frow fhead"><input type="checkbox" class="fpickall" aria-label="pick every file shown"
    data-tip="pick every file shown">${b("name", "name")}${b("size", "size", true)}${b("mtime", "modified", true)}<span></span></div>`;
}

function paintFiles(ctx) {
  const pos = filesPos[ctx.at];
  const host = document.getElementById(ctx.list);
  if (!host) return;
  paintCrumbs(ctx, pos.err ? { root: pos.root, path: pos.err.path || pos.at } : { root: pos.root, path: pos.at });
  // Disabled rather than hidden at the top, so the control does not move
  // under the cursor as you walk up. After an error it goes back to the folder that last listed.
  const up = document.getElementById(ctx.up);
  if (up) up.disabled = pos.err ? filesOffline(pos.err.status) || !pos.at || pos.err.path === pos.at : !pos.parent;
  const note = document.getElementById(ctx.note);
  note.textContent = "";
  const qn = ctx.qn && document.getElementById(ctx.qn);
  if (qn) qn.textContent = "";

  if (pos.err) {
    const off = filesOffline(pos.err.status);
    const room = (ctx.at === "term" && termTask && termTask.room) || "the room";
    setHTML(host, `<div class="fstate oops"><b>${off ? `${esc(room)} is not reachable` : "could not open this folder"}</b>
      <span>${esc(pos.err.msg)}</span><span class="facts-row"><button type="button" data-retry>try again</button>${
        !off && pos.root ? `<button type="button" data-home>the card's folder</button>` : ""}</span></div>`);
    host.querySelector("[data-retry]").onclick = () => loadFiles(pos.err.path, ctx, true);
    const home = host.querySelector("[data-home]");
    if (home) home.onclick = () => loadFiles(pos.root, ctx);
    paintPicked(ctx);
    return;
  }

  const rows = filesShownBy(pos.rows, pos.q, filesSort);
  pos.shown = rows;
  if (pos.cur >= rows.length) pos.cur = rows.length - 1;
  if (qn && pos.q) qn.textContent = pos.big ? `${rows.length} found` : `${rows.length} of ${pos.rows.length}`;
  if (pos.truncated) {
    note.textContent = pos.q && pos.big ? `the first ${pos.rows.length} of ${pos.total} matches`
      : `the first ${pos.rows.length} of ${pos.total}, folders first. filter to find the rest.`;
  }
  if (!pos.rows.length && !(pos.q && pos.big)) {
    setHTML(host, `<div class="fstate">this folder is empty</div>`);
    paintPicked(ctx);
    return;
  }
  const picked = new Set([...host.querySelectorAll(".frow[data-i] .fpick:checked")].map(c => c.dataset.path));
  if (!rows.length) {
    setHTML(host, filesHead() + `<div class="fstate">nothing here is called “${esc(pos.q)}”<span class="facts-row">
      <button type="button" data-clearq>clear the filter</button></span></div>`);
  } else {
    setHTML(host, filesHead() + rows.map((e, i) => `
    <div class="frow${e.dir ? " dir" : ""}${i === pos.cur ? " cur" : ""}${e.path === pos.viewing ? " open" : ""}"
      role="option" data-i="${i}" data-path="${esc(e.path)}">
      <input type="checkbox" class="fpick" data-path="${esc(e.path)}" tabindex="-1"${picked.has(e.path) ? " checked" : ""}
        aria-label="pick ${esc(e.name)}">
      <${e.dir ? "span" : `a href="${esc(fileTabURL(ctx.id, e.path))}" tabindex="-1" draggable="false"`} class="fname"${
        e.name.length > 36 ? ` data-tip="${esc(e.name)}"` : ""}>${fileIcon(e)}<span class="fn">${
        esc(e.name)}${e.dir ? "/" : ""}</span></${e.dir ? "span" : "a"}>
      <span class="fsize">${e.dir ? "" : esc(bytes(e.size))}</span>
      <span class="fwhen">${esc(firstSeen(e.mtime))}</span>
      <span class="facts">${e.dir ? "" : `${editableHere(e) ? `<span class="chip edit" data-edit="${esc(e.path)}"
        data-tip="change it here, in this browser">edit</span>` : ""}<span class="chip share"
        data-share="${esc(e.path)}" data-tip="${esc(FILE_SHARE_TIP)}">share</span><a class="chip" tabindex="-1" download
        href="/v1/tasks/${ctx.id}/files?path=${encodeURIComponent(e.path)}" data-tip="save it to this computer">get</a>`}</span>
    </div>`).join(""));
  }

  // Wired rather than inlined: a filename with an apostrophe in it breaks an
  // onclick attribute, and HTML escaping does nothing about that.
  const clear = host.querySelector("[data-clearq]");
  if (clear) clear.onclick = () => { setFilesQ(ctx, ""); paintFiles(ctx); };
  host.querySelectorAll(".fsort").forEach(b => {
    b.onclick = () => {
      const k = b.dataset.sort;
      filesSort = filesSort.key === k ? { key: k, desc: !filesSort.desc } : { key: k, desc: k !== "name" };
      try { localStorage.setItem(FILES_SORT_KEY, JSON.stringify(filesSort)); } catch (e) {}
      paintFiles(ctx);
    };
  });
  host.querySelectorAll(".frow[data-i]").forEach(el => {
    el.onclick = ev => {
      if (ev.target.closest(".fpick, .facts a") || droppedASelection()) return;
      // The name is a link to the file's tab: a modified click is the browser's, a plain one opens it here.
      if (ev.target.closest("a.fname")) {
        if (ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.button) return;
        ev.preventDefault();
      }
      pos.cur = Number(el.dataset.i);
      const share = ev.target.closest(".chip.share");
      if (share) { shareFileRow(ctx.id, share.dataset.share, share); return; }
      const edit = ev.target.closest(".chip.edit");
      if (edit) { openEditor(ctx.id, edit.dataset.edit); return; }
      openFileRow(ctx, pos.cur);
    };
  });
  // A tick must not also open the row it is on.
  host.querySelectorAll(".fpick").forEach(el => {
    el.onclick = ev => ev.stopPropagation();
    el.onchange = () => paintPicked(ctx);
  });
  const all = host.querySelector(".fpickall");
  if (all) {
    all.onchange = () => {
      host.querySelectorAll(".frow[data-i] .fpick").forEach(c => { c.checked = all.checked; });
      paintPicked(ctx);
    };
  }
  paintPicked(ctx);
  const cur = host.querySelector(".frow.cur");
  if (cur) cur.scrollIntoView({ block: "nearest" });
}

const FILE_SHARE_TIP = "Share publicly: a copy at its own link, on the share set under Settings, accessing atrium. " +
  "A page, pdf, picture or text file opens as itself, with the pictures a page names, and anything else downloads " +
  "under its own name, up to 25 MiB.";

// Share publicly from the list: the same docshare call as a file's own page. A file already shared answers its link.
async function shareFileRow(id, path, el) {
  el.textContent = "sharing";
  try {
    const v = await api(`/v1/tasks/${encodeURIComponent(id)}/docshare`, { method: "POST",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify({ path, images: [] }) });
    let copied = false;
    try { await navigator.clipboard.writeText(v.address); copied = true; } catch (e) {}
    toast("Shared publicly", `${path} ${v.kind === "download" ? "downloads" : "opens"} at ${v.address}${copied ? ", link copied" : ""}`);
  } catch (e) {
    toast("Could not share " + path, e.message);
  }
  el.textContent = "share";
}

function moveFileCur(ctx, to) {
  const pos = filesPos[ctx.at];
  if (!pos.shown.length) return;
  pos.cur = Math.max(0, Math.min(pos.shown.length - 1, to));
  const host = document.getElementById(ctx.list);
  host.querySelectorAll(".frow.cur").forEach(r => r.classList.remove("cur"));
  const el = host.querySelector(`.frow[data-i="${pos.cur}"]`);
  if (el) { el.classList.add("cur"); el.scrollIntoView({ block: "nearest" }); }
}

// A folder walks in. A file opens beside the list in the pane, and in a tab from the card dialog, which has no room.
function openFileRow(ctx, i) {
  const e = filesPos[ctx.at].shown[i];
  if (!e) return;
  if (e.dir) { closeFileView(ctx, true); loadFiles(e.path, ctx); return; }
  if (ctx.view) openFileView(ctx, e);
  else openFileTabFor(ctx.id, e.path);
}

// Did this click just finish selecting text, rather than mean anything?
//
// Dragging across a filename to copy it ends in a `click` on whatever was under
// the pointer when the button came up, and the file rows answer a click by
// walking into a directory or opening an editor. So copying a path out of the
// list opened the thing you were copying the name of.
//
// CHECKED AT CLICK TIME, WHICH IS THE ONLY MOMENT IT ANSWERS CORRECTLY. A plain
// click collapses whatever was selected on mousedown, so by the time the click
// arrives there is no selection and this is false. A drag keeps its selection
// through mouseup, so the click that ends one sees it and this is true. That
// means an unrelated selection elsewhere on the page does NOT block a click
// here, which is the behaviour you want and is easy to get wrong by testing for
// a selection earlier in the sequence.
//
// `isSelecting` is the board's existing answer to the same question, used to
// hold repaints while somebody is mid-drag. Same test, so the two cannot drift.
function droppedASelection() {
  return typeof isSelecting === "function" && isSelecting();
}

// The download button, painted from what is ticked.
//
// `get all` was the wrong shape and said so out loud. "Everything under here"
// is a guess that is usually wrong by a build directory, and it made the case
// anybody actually has, four files out of two hundred, unreachable. So the
// button appears when something is picked, says how many, and is a plain link
// so the browser streams it and a large selection never exists in the page.
//
// Nothing ticked means no button rather than a disabled one. There is no
// sensible default download and offering one was the whole mistake.
function paintPicked(ctx) {
  const host = document.getElementById(ctx.list);
  const zip = document.getElementById(ctx.zip);
  if (!host || !zip) return;
  const boxes = [...host.querySelectorAll(".frow[data-i] .fpick")];
  const picked = boxes.filter(c => c.checked).map(c => c.dataset.path);
  const all = host.querySelector(".fpickall");
  if (all) {
    all.checked = boxes.length > 0 && picked.length === boxes.length;
    all.indeterminate = picked.length > 0 && picked.length < boxes.length;
  }

  const del = document.getElementById(ctx.del);
  zip.hidden = picked.length === 0;
  if (del) {
    del.hidden = picked.length === 0;
    del.onclick = () => deletePicked(ctx, picked);
    del.textContent = picked.length === 1 ? "delete 1" : `delete ${picked.length}`;
  }
  if (!picked.length) return;

  // ONE file downloads as itself. Several become a zip.
  //
  // Not two buttons. A zip holding a single file is a chore to open for no
  // reason, and offering both shapes every time turns every download into a
  // decision that has an obvious right answer. The count already decides it.
  if (picked.length === 1) {
    zip.href = `/v1/tasks/${ctx.id}/files?path=${encodeURIComponent(picked[0])}`;
    zip.textContent = "download";
  } else {
    zip.href = `/v1/tasks/${ctx.id}/files/zip?` +
      picked.map(p => "path=" + encodeURIComponent(p)).join("&");
    zip.textContent = `download ${picked.length} as a zip`;
  }
  zip.dataset.tip = picked.join("\n");
}

// ── a file, shown in the drawer ─────────────────────────────────────────────

// Beside the list where the pane is wide and over it where it is not, in read.html drawn bare (`?embed`).
function openFileView(ctx, e, replace) {
  const pos = filesPos[ctx.at];
  pos.viewing = e.path;
  document.getElementById("t-fview").hidden = false;
  document.getElementById("t-files-panel").classList.add("viewing");
  const where = document.getElementById("t-fview-where");
  where.textContent = e.name;
  where.dataset.tip = e.path;
  document.getElementById("t-fview-what").textContent = bytes(e.size);
  const files = pos.shown.filter(r => !r.dir);
  const at = files.findIndex(r => r.path === e.path);
  document.getElementById("t-fview-prev").disabled = at <= 0;
  document.getElementById("t-fview-next").disabled = at < 0 || at >= files.length - 1;
  const ed = document.getElementById("t-fview-edit");
  ed.hidden = !editableHere(e);
  ed.onclick = () => openEditor(ctx.id, e.path);
  document.getElementById("t-fview-tab").onclick = () => openFileTabFor(ctx.id, e.path);
  document.getElementById("t-fview-get").href = `/v1/tasks/${ctx.id}/files?path=${encodeURIComponent(e.path)}`;
  paintViewThere(ctx, e);
  // Replaced rather than set: a frame's own navigations are entries in the tab's history, and Back would walk them.
  document.getElementById("t-fview-frame").contentWindow.location.replace(
    "/read.html?embed#" + encodeURIComponent(ctx.id) + "/" + encodeURIComponent(e.path));
  document.getElementById(ctx.list).querySelectorAll(".frow").forEach(r => r.classList.toggle("open", r.dataset.path === e.path));
  filesNavPush(replace);
}

// Only where the window would open in front of you, and that room has an editor set.
async function paintViewThere(ctx, e) {
  const b = document.getElementById("t-fview-there");
  const help = document.getElementById("t-fview-there-help");
  b.hidden = help.hidden = true;
  if (!fileOpensHere(ctx.id, location.hostname, typeof hubRooms === "undefined" ? [] : hubRooms)) return;
  const cmd = await roomEditor((termTask && termTask.room) || "");
  if (!cmd || filesPos[ctx.at].viewing !== e.path) return;
  b.hidden = help.hidden = false;
  b.textContent = "open in your editor";
  help.dataset.tip = `Runs ${cmd} on this computer.`;
  b.onclick = () => openOnDaemon(ctx.id, e.path);
}

// The editor command of the room a card is on, which is the one `files/open` runs. "" when it has none.
async function roomEditor(room) {
  try {
    const s = await api("/v1/settings", room ? { headers: { "X-Atrium-Room": room } } : undefined);
    return (s && s.editor_command) || "";
  } catch (e) {
    return "";
  }
}

function stepFileView(ctx, by) {
  const pos = filesPos[ctx.at];
  const files = pos.shown.filter(r => !r.dir);
  const next = files[files.findIndex(r => r.path === pos.viewing) + by];
  if (!next) return;
  moveFileCur(ctx, pos.shown.indexOf(next));
  openFileView(ctx, next, true);
}

// With a file open, moving down the list shows each file in turn.
function followFileCur(ctx) {
  const pos = filesPos[ctx.at];
  const e = pos.shown[pos.cur];
  if (e && !e.dir) openFileView(ctx, e, true);
}

function closeFileView(ctx, quiet) {
  const pos = filesPos[ctx.at];
  if (!pos || !pos.viewing) return;
  pos.viewing = "";
  document.getElementById("t-fview").hidden = true;
  document.getElementById("t-fview-frame").contentWindow.location.replace("about:blank");
  document.getElementById("t-files-panel").classList.remove("viewing");
  document.getElementById(ctx.list).querySelectorAll(".frow.open").forEach(r => r.classList.remove("open"));
  focusFileList(ctx);
  if (!quiet) filesNavPush();
}

// The file in the frame is drawn on the card's colours, the drawer's own, rather than on the board's skin.
const FRAME_THEME = ["--bg-1", "--shell-0", "--body", "--head", "--label", "--dim", "--dimmest", "--stroke-dim", "--stroke",
  "--chip", "--lift", "--term-thumb", "--term-thumb-hi"];
function paintFrameTheme(doc) {
  const cs = getComputedStyle(document.getElementById("t-files-panel"));
  const bg = cs.getPropertyValue("--term-bg").trim(), fg = cs.getPropertyValue("--term-fg").trim();
  const st = doc.documentElement.style;
  FRAME_THEME.forEach(k => st.removeProperty(k));
  if (!bg || !fg) return;
  const mix = n => `color-mix(in srgb, ${fg} ${n}%, ${bg})`;
  const thumb = cs.getPropertyValue("--term-thumb").trim(), hi = cs.getPropertyValue("--term-thumb-hi").trim();
  [bg, mix(6), fg, fg, fg, mix(70), mix(50), mix(25), mix(40), mix(10), mix(14), thumb || mix(25), hi || mix(50)].forEach((v, i) => st.setProperty(FRAME_THEME[i], v));
}

// The frame is this origin's read.html, so after a click in it Esc and the arrows are still the drawer's.
function wireFileView() {
  const f = document.getElementById("t-fview-frame");
  if (!f) return;
  f.addEventListener("load", () => {
    let doc = null;
    try { doc = f.contentDocument; } catch (e) {}
    if (!doc || !doc.body) return;
    paintFrameTheme(doc);
    doc.addEventListener("keydown", drawerKey);
    const what = doc.getElementById("what");
    if (!what) return;
    const sync = () => { if (what.textContent) document.getElementById("t-fview-what").textContent = what.textContent; };
    new MutationObserver(sync).observe(what, { childList: true, characterData: true, subtree: true });
    sync();
  });
  const ctx = () => termFilesCtx();
  document.getElementById("t-fview-back").onclick = () => closeFileView(ctx());
  document.getElementById("t-fview-prev").onclick = () => stepFileView(ctx(), -1);
  document.getElementById("t-fview-next").onclick = () => stepFileView(ctx(), 1);
  let qTimer = 0;
  const q = document.getElementById("t-files-q");
  q.addEventListener("input", () => {
    const c = ctx(), pos = filesPos.term;
    pos.q = q.value;
    pos.cur = 0;
    clearTimeout(qTimer);
    if (pos.big) qTimer = setTimeout(() => loadFiles(pos.at, c, true), 200);
    else paintFiles(c);
  });
  q.addEventListener("keydown", e => {
    if (e.key !== "ArrowDown" && e.key !== "Enter") return;
    e.preventDefault();
    const c = ctx();
    focusFileList(c);
    if (e.key === "Enter") openFileRow(c, Math.max(0, filesPos.term.cur));
  });
}
wireFileView();

async function deletePicked(ctx, picked) {
  if (!picked.length) return;
  const names = picked.map(p => p.split(/[\\/]/).pop());
  if (!await confirmUser(
    picked.length === 1 ? `delete ${names[0]}?` : `delete ${picked.length} files?`,
    // Named, not counted. "Delete 4 files?" is a question nobody can check.
    `<code>${esc(names.join("\n"))}</code>This cannot be undone.`,
    "delete")) return;

  try {
    await api(`/v1/tasks/${ctx.id}/files?` +
      picked.map(p => "path=" + encodeURIComponent(p)).join("&"), { method: "DELETE" });
  } catch (e) {
    toast("could not delete", e.message);
    return;
  }
  toast(picked.length === 1 ? "deleted" : `deleted ${picked.length}`, names.join(", "));
  loadFiles(filesPos[ctx.at].at, ctx);
}

// Which files are worth opening in a text box.
//
// Extension only, and a short list. Guessing from content would mean reading
// the file to decide whether to offer to read it, and being wrong means an
// editor full of bytes that cannot survive a round trip: opening a PNG as text
// and saving it destroys it silently.
const EDITABLE = [
  "md", "txt", "markdown", "rst", "adoc", "log",
  "json", "yaml", "yml", "toml", "ini", "conf", "env", "csv", "tsv",
  "go", "js", "ts", "jsx", "tsx", "css", "html", "sh", "ps1", "py", "rb",
  "sql", "gitignore", "editorconfig", "mod", "sum"
];

function editable(name) {
  const bare = String(name || "").replace(/^\./, "");
  const ext = bare.includes(".") ? bare.split(".").pop().toLowerCase() : bare.toLowerCase();
  return EDITABLE.includes(ext);
}

// The room's `maxTextBytes`: the editor refuses a larger file, so it is not offered one.
const EDIT_MAX_BYTES = 2 << 20;
function editableHere(e) { return !e.dir && editable(e.name) && (Number(e.size) || 0) <= EDIT_MAX_BYTES; }

// The path as steps you can press.
//
// An `up` button says nothing about where it goes, and getting back from three
// deep was three presses of it. A breadcrumb is the same information already
// on screen, made pressable.
//
// Trimmed to the card's own directory. Everything above the worktree is a path
// this browser refuses to serve anyway, and drawing `C:` as a step you could
// press would offer a walk that always ends in `403`.
function paintCrumbs(ctx, res) {
  const host = document.getElementById(ctx.where);
  if (!host) return;
  const root = String(res.root || "").replace(/\/+$/, "");
  const at = String(res.path || "").replace(/\/+$/, "");
  const pop = document.getElementById(ctx.where + "-pop");
  if (pop) paintPathPop(pop, root, at);
  else host.dataset.tip = at;

  // The card's own directory by its leaf: its whole path is already on the card.
  const parts = crumbSteps(root, at);
  setHTML(host, parts.map((p, i) => {
    const last = i === parts.length - 1;
    return (i ? `<span class="sep">${p.whole ? "&#8942;" : "/"}</span>` : "") +
      `<span class="crumb${last ? " here" : ""}${p.whole ? " whole" : ""}"${
        last ? "" : ` data-go="${esc(p.path)}" tabindex="0"`}>${p.whole ? `<bdi>${esc(p.label)}</bdi>` : esc(p.label)}</span>`;
  }).join(""));
  host.querySelectorAll(".crumb[data-go]").forEach(el => {
    el.onclick = () => { closeFileView(ctx, true); loadFiles(el.dataset.go, ctx); };
    el.onkeydown = e => { if (e.key === "Enter") el.onclick(); };
  });
}

// Shown on hovering the breadcrumb: where this folder is on the machine and in the card, each to copy.
function paintPathPop(pop, root, at) {
  const rel = cardRelPath(root, at);
  const row = (label, p) => `<span class="fpl">${label}</span><code>${esc(p)}</code>
    <button type="button" class="fpcopy" data-copy="${esc(p)}" aria-label="copy the ${label} path" data-tip="copy">${copyIcon()}</button>`;
  setHTML(pop, row("absolute", at) + (rel && rel !== at ? row("in the card", rel) : ""));
  pop.querySelectorAll(".fpcopy").forEach(b => {
    b.onclick = async () => {
      let ok = true;
      try { await navigator.clipboard.writeText(b.dataset.copy); } catch (e) { ok = false; }
      b.dataset.tip = ok ? "copied" : "could not copy";
      b.classList.toggle("done", ok);
      setTimeout(() => { b.dataset.tip = "copy"; b.classList.remove("done"); }, 1400);
    };
  });
}

// What kind of thing a row is, as a mark.
//
// Drawn here rather than vendored. A file icon theme is several hundred SVGs
// for a set of extensions this board will never see, and the board has to work
// offline, which is the same reason xterm is vendored rather than fetched.
//
// Six shapes, not sixty. The question a glyph answers in a directory listing is
// "which of these is the code and which is the readme", and the color carries
// most of that: distinguishing `.ts` from `.tsx` at 11px is not something an
// icon can do anyway.
const FILE_KINDS = [
  { kind: "go", ext: ["go", "mod", "sum", "rs", "c", "h", "cs", "java", "py", "rb", "sh", "ps1", "js", "ts"] },
  { kind: "web", ext: ["html", "htm", "css", "svg", "jsx", "tsx", "vue"] },
  { kind: "doc", ext: ["md", "txt", "rst", "adoc", "log"] },
  { kind: "cfg", ext: ["json", "yaml", "yml", "toml", "ini", "conf", "env", "gitignore", "editorconfig"] },
  { kind: "img", ext: ["png", "jpg", "jpeg", "gif", "webp", "ico", "bmp"] }
];

function fileIcon(e) {
  if (e.dir) {
    return `<svg class="ficon" viewBox="0 0 16 16" width="13" height="13" fill="none"
      stroke="currentColor" stroke-width="1.4" stroke-linejoin="round">
      <path d="M1.8 12.8V3.6a.8.8 0 0 1 .8-.8h3.1l1.5 1.8h6a.8.8 0 0 1 .8.8v7.4a.8.8 0 0 1-.8.8H2.6a.8.8 0 0 1-.8-.8Z"/>
    </svg>`;
  }
  // The last dot, and a leading dot does not count: `.gitignore` is named
  // gitignore, not an empty name with an extension.
  const name = String(e.name || "");
  const bare = name.replace(/^\./, "");
  const ext = bare.includes(".") ? bare.split(".").pop().toLowerCase() : bare.toLowerCase();
  const found = FILE_KINDS.find(k => k.ext.includes(ext));
  const kind = found ? found.kind : "";
  // A page with a folded corner. The fold is what makes it read as a file at
  // this size rather than as a rectangle.
  return `<svg class="ficon ${kind}" viewBox="0 0 16 16" width="13" height="13" fill="none"
    stroke="currentColor" stroke-width="1.4" stroke-linejoin="round">
    <path d="M9.2 1.9H4a.8.8 0 0 0-.8.8v10.6a.8.8 0 0 0 .8.8h8a.8.8 0 0 0 .8-.8V5.5Z"/>
    <path d="M9.2 1.9v3.6h3.6"/>
  </svg>`;
}

// A file in a text box, and back to disk.
//
// Deliberately a textarea rather than an editor component. What this is for is
// changing a line in a TODO or a config an agent got nearly right, and
// CodeMirror is three hundred kilobytes to vendor for that. When syntax
// highlighting and a gutter start being the thing that is missing, the backlog
// entry says which one to reach for and why.
//
// The hash is the whole point. It comes back with the read, goes out with the
// write, and the daemon refuses if the file moved on. Editing a file an agent
// is also editing is otherwise last-write-wins at machine speed, and the loss
// is silent.
let editing = null;

async function openEditor(taskID, path) {
  let res;
  try {
    res = await api(`/v1/tasks/${taskID}/files/text?path=${encodeURIComponent(path)}`);
  } catch (e) {
    toast("could not read it", e.message);
    return;
  }
  editing = { taskID, path, hash: res.hash, eol: res.eol };

  document.getElementById("t-edit-where").textContent = res.path;
  document.getElementById("t-edit-where").dataset.tip = res.path;
  const box = document.getElementById("t-edit-text");
  box.value = res.text;
  editorState("");
  // Typed into means unsaved, said plainly, because a text box that looks the
  // same saved and unsaved is one you close without meaning to.
  box.oninput = () => editorState("not saved");
  paintEditorElsewhere();
  document.getElementById("t-edit").hidden = false;
  box.focus();
}

// ── the same file, somewhere else ───────────────────────────────────────────

// paintEditorElsewhere shows the button that opens the file in the operator's
// own editor, and only where that window would open in front of them.
//
// `files/open` runs a command where the FILE is, which is where the agent is
// and not necessarily where you are. A window opened on another machine is
// one nobody sees, so on any other machine there is no button.
async function paintEditorElsewhere() {
  const b = document.getElementById("t-edit-there");
  if (!b) return;
  b.hidden = true;
  const id = editing && editing.taskID;
  if (!fileOpensHere(id, location.hostname, typeof hubRooms === "undefined" ? [] : hubRooms)) return;
  const cmd = await roomEditor((typeof termTask !== "undefined" && termTask && termTask.room) || "");
  if (!cmd || !editing || editing.taskID !== id) return;
  b.hidden = false;
  b.textContent = "open in your editor";
  b.dataset.tip = "runs " + cmd + " on this computer";
}

// Where a file is read in a tab.
//
// Every file goes to `read.html`, atrium's viewer, which shows it by its type from the bytes of the view route.
// An HTML or SVG file an agent wrote must not run on this origin: see `fileview.go` and `read.js`.
// `render` asks for an HTML file drawn in a sandboxed frame rather than shown as its source.
function fileTabURL(id, path, render) {
  return "/read.html" + (render ? "?render" : "") + "#" + encodeURIComponent(id) + "/" + encodeURIComponent(path);
}

function openFileTabFor(id, path, render) {
  window.open(fileTabURL(id, path, render), "_blank", "noopener");
}

// openFileTab reads the editor's file in a browser tab, served by atrium.
function openFileTab() {
  if (!editing) return;
  openFileTabFor(editing.taskID, editing.path);
}

// openFileThere opens it with the editor command, on the machine it is on.
async function openFileThere() {
  if (!editing) return;
  try {
    await api(`/v1/tasks/${editing.taskID}/files/open`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path: editing.path })
    });
  } catch (e) { toast("could not open it there", e.message); return; }
  toast("opened", "on the machine the file is on");
}

function editorState(s) {
  const el = document.getElementById("t-edit-state");
  if (el) el.textContent = s;
}

// Whether the drawer was opened BY opening a file, rather than by the button.
//
// A click on a path in the terminal opens the drawer and then the editor on
// top of it, so shutting the editor left the drawer standing over the terminal
// and a second escape was needed to get back to where the click started. Two
// keys to undo one click, and the second one is a surprise, because nobody
// opened the drawer.
//
// Opened by the BUTTON it stays, which is the other half of the rule: that is
// somebody asking for the file list, and the editor closing over it should
// leave the list they asked for.
let termFilesAuto = false;

// A FILE BELONGS TO THE CARD IT WAS OPENED ON, AND SO DOES THE DRAWER.
//
// The editor is one set of elements in the pane, not one per card, so before this
// it stayed on screen over whichever terminal was attached next, still saving to
// the card it was read from. Leaving a card now puts its open drawer in this map,
// with its folder and file and any open file's text, scroll and unsaved mark,
// and arriving on one takes it back out. Keyed by bare id like the rest of the
// list, and memory only: a reload has never kept an open file and this does not start.
const fileViews = new Map();

function fileViewLeave() {
  const drawer = document.getElementById("t-files-panel");
  if (!termTask || !drawer || drawer.hidden) return;
  const pos = filesPos.term;
  const v = { at: pos.at, viewing: pos.viewing, q: pos.q, auto: termFilesAuto };
  const ed = document.getElementById("t-edit");
  if (editing && ed && !ed.hidden) {
    const box = document.getElementById("t-edit-text");
    Object.assign(v, { editing, text: box.value, scroll: box.scrollTop,
      state: document.getElementById("t-edit-state").textContent });
    ed.hidden = true;
    editing = null;
  }
  fileViews.set(bareId(termTask.id), v);
  termFilesAuto = false;
  setTermFiles(false, true);
}

// Called with the new card already attached, since the listing is read through it. It rewrites the history entry the
// attach just made rather than adding one, so Back leaves the card rather than first closing a drawer it brought back.
async function fileViewEnter() {
  const v = termTask && fileViews.get(bareId(termTask.id));
  if (!v) return;
  fileViews.delete(bareId(termTask.id));
  const ctx = termFilesCtx();
  setTermFiles(true);
  termFilesAuto = v.auto;
  if (v.editing) {
    editing = v.editing;
    editing.taskID = termTask.id;
    document.getElementById("t-edit-where").textContent = editing.path;
    document.getElementById("t-edit-where").dataset.tip = editing.path;
    const box = document.getElementById("t-edit-text");
    box.value = v.text;
    box.oninput = () => editorState("not saved");
    editorState(v.state);
    paintEditorElsewhere();
    document.getElementById("t-edit").hidden = false;
    box.scrollTop = v.scroll;
  }
  const card = termTask;
  setFilesQ(ctx, v.q || "");
  filesNavApplying = true;
  try {
    await loadFiles(v.at, ctx, true);
    const e = v.viewing && termTask === card && filesPos.term.shown.find(r => r.path === v.viewing);
    if (e) { moveFileCur(ctx, filesPos.term.shown.indexOf(e)); openFileView(ctx, e); }
  } finally {
    filesNavApplying = false;
  }
  if (termTask === card) filesNavPush(true);
}

// A card that is gone takes its file with it.
function fileViewPrune(tasks) {
  if (!fileViews.size || !Array.isArray(tasks)) return;
  const live = new Set(tasks.filter(t => t.supervised).map(t => bareId(t.id)));
  for (const k of Array.from(fileViews.keys())) if (!live.has(k)) fileViews.delete(k);
}

function closeEditor() {
  const box = document.getElementById("t-edit");
  if (box) box.hidden = true;
  editing = null;
  if (termFilesAuto) {
    termFilesAuto = false;
    setTermFiles(false);
    // Back to the terminal, since that is what was on screen when the path was
    // clicked. Without this the keyboard is left on a pane that is gone.
    if (term) term.focus();
  }
}

async function saveEditor() {
  if (!editing) return;
  const text = document.getElementById("t-edit-text").value;
  editorState("saving");

  let res;
  try {
    res = await api(`/v1/tasks/${editing.taskID}/files/text?path=${
      encodeURIComponent(editing.path)}`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text, hash: editing.hash, eol: editing.eol })
    });
  } catch (e) {
    // A conflict is not a failure to report and forget. The file changed under
    // you, and the useful thing is to say so and leave what you typed alone so
    // it can be reconciled rather than lost.
    editorState("not saved");
    toast("it changed while you were editing", e.message +
      " nothing was written. close and reopen to see what it says now.");
    return;
  }
  editing.hash = res.hash;
  editorState("saved");
  toast("saved", editing.path.split(/[\\/]/).pop());
}

// Opens a file in the editor, ON THE MACHINE THE SESSION RUNS ON.
//
// Worth being exact about, because over an overlay the obvious reading is
// wrong: this does not open anything on the machine holding the browser. The
// daemon runs the command, so the window appears wherever the daemon is, which
// is the same machine the agent is editing on and is the point.
async function openOnDaemon(id, path) {
  try {
    await api(`/v1/tasks/${id}/files/open`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path })
    });
  } catch (e) {
    toast("could not open it", e.message);
    return;
  }
  toast("opening", path.split(/[\\/]/).pop() + " on the machine running this session");
}

function filesUp() {
  if (filesPos.dialog.parent) loadFiles(filesPos.dialog.parent, dialogFilesCtx());
}
function termFilesUp() {
  if (filesPos.term.parent) loadFiles(filesPos.term.parent, termFilesCtx());
}

// A size a person reads. Exact bytes matter for nothing here.
function bytes(n) {
  n = Number(n) || 0;
  if (n < 1024) return n + "B";
  if (n < 1024 * 1024) return Math.round(n / 1024) + "K";
  if (n < 1024 * 1024 * 1024) return (n / 1024 / 1024).toFixed(1) + "M";
  return (n / 1024 / 1024 / 1024).toFixed(1) + "G";
}

// Export a conversation: choose a session, then raw or reduced output.
// Skip the session picker when there is only one conversation. Use a download
// link so large transcripts stream without buffering in the page. The response
// supplies the filename.
async function saveSession(id, t) {
  let list = [];
  try {
    list = (await api(`/v1/tasks/${id}/sessions`)).sessions || [];
  } catch (e) {
    toast("could not read them", e.message);
    return;
  }
  if (!list.length) { toast("nothing to save", "no conversations here"); return; }

  let pick = list[0].id;
  if (list.length > 1) {
    pick = await askUser({
      title: "save which conversation?",
      body: `${list.length} in this directory. The one marked <b>current</b> is ` +
        `the one this card is on.`,
      value: (list.find(s => s.current) || list[0]).id,
      choices: list.map(s => ({
        value: s.id,
        label: `${s.title}  ·  ${firstSeen(s.at)}  ·  ${bytes(s.bytes)}` +
          (s.current ? "  ·  current" : "")
      })),
      buttons: [{ label: "cancel", value: null }, { label: "next", value: true, style: "go" }]
    });
    if (pick === null) return;
  }

  const mode = await askUser({
    title: "how much of it?",
    body: "The conversation is what you said and what the agent said back, as " +
      "markdown, with the tool calls, their results and the thinking dropped. " +
      "Everything is the transcript exactly as the runner wrote it.",
    value: "md",
    choices: [
      { value: "md", label: "the conversation, as markdown" },
      { value: "raw", label: "everything, as written (.jsonl)" }
    ],
    buttons: [{ label: "cancel", value: null }, { label: "save it", value: true, style: "go" }]
  });
  if (mode === null) return;

  const a = document.createElement("a");
  a.href = `/v1/tasks/${id}/sessions/${encodeURIComponent(pick)}/export?mode=${mode}`;
  a.download = "";
  document.body.appendChild(a);
  a.click();
  a.remove();
}

// ── actions on a card ───────────────────────────────────
//
// The things you say to an agent often enough to have got tired of typing.
// Stored by the daemon so they are the same on every board, which is right for
// something about the work rather than about the screen.

let allActions = [];

async function loadActions() {
  try { allActions = (await api("/v1/actions")).actions || []; } catch (e) { allActions = []; }
  return allActions;
}

// Which actions belong on one card. The same two conditions the daemon
// applies, because the board offering one the daemon would refuse is worse
// than offering none.
function actionsFor(t) {
  if (!t) return [];
  const tags = (t.tags || []).map(x => String(x).toLowerCase());
  return allActions.filter(a => {
    if (!a.enabled) return false;
    if (a.runner && String(a.runner).toLowerCase() !== String(t.runner || "").toLowerCase()) return false;
    if (a.tag && !tags.includes(String(a.tag).toLowerCase())) return false;
    return true;
  });
}

// Actions as menu entries, so they are reachable from a card or from the
// terminal rather than only from inside the card dialog.
//
// The thing an action is for is saying something to a session you are looking
// at. Having to open that session's dialog to reach one put a room between you
// and the sentence.
//
// Loaded lazily and offered as a flyout, so the menu stays the same shape
// whether you have written two of these or twenty.
function actionItems(t) {
  const mine = actionsFor(t);
  if (!mine.length) return null;
  return {
    label: "say something",
    help: "Prompts you wrote, sent to this session. Typed into its terminal " +
      "when atrium owns one, and queued for its next tool call otherwise.",
    sub: mine.map(a => ({
      label: a.label + (a.after === "exit" ? " and exit" : ""),
      act: () => runCardAction(a.id, t)
    }))
  };
}

// One at a time: see oneAtATime in js/core.js.
function runCardAction(id, task) { return oneAtATime("action:" + id + ":" + (task && task.id), () => runCardActionNow(id, task)); }

async function runCardActionNow(id, task) {
  // The card dialog passes nothing and means `current`, which is what every
  // call did before actions appeared in menus.
  const on = task || current;
  if (!on) return;
  const action = allActions.find(a => a.id === id);
  if (!action) return;
  // Confirmed only when it ends the session. Sending a prompt is undoable by
  // sending another one; quitting is not.
  if (action.after === "exit" && !await confirmUser(action.label + ", then quit?",
    "The prompt is sent, then the runner is asked to exit the way its harness says to." +
    "<br><br>If it is still working, it finishes what it is doing first. If atrium does not " +
    "own its terminal it will be told to wrap up and will need closing where it runs.",
    "send it")) return;

  let res;
  try {
    res = await api(`/v1/tasks/${on.id}/action`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action: id })
    });
  } catch (e) { tellText("that did not go", e.message); return; }

  // Which of the two routes it took, said out loud, because they are different
  // promises: typed means it has already landed, queued means it has not and
  // will not until the session makes its next tool call or ends its turn.
  const how = res.delivered === "terminal"
    ? "typed into its terminal."
    : "queued. it arrives on the session's next tool call or at the end of its turn.";
  toast(action.label, how + (res.note ? " " + res.note : ""));
  refresh();
}

// The two housekeeping timers.
//
// Daemon side, not browser side, because they are about what happens to the
// machine's data rather than about how this screen looks. Every other setting
// in this dialog is a preference and these two are not.
//
// A stored value the dropdown has no option for is added rather than silently
// shown as something else. Somebody who set an unusual age by hand should see
// the age they set, not the nearest one on a list.
async function loadHousekeeping() {
  let s;
  try { s = await api("/v1/settings"); } catch (e) { return; }
  setTimerValue("s-sweep", s.sweep_dead_after, "60");
  setTimerValue("s-prune", s.prune_after, "off");
  setTimerValue("s-incoming", s.incoming_keep_days, "7");
  // Everything per-room is filled by the room's own pane, from that room, and
  // NOT from here. This endpoint answers for whichever room the board is
  // scoped to, which on a hub looking at all of them is no particular one.
  // Filling a shell command or a picker root from that would put one machine's
  // answer in a box that saves to another.
  pastePrefs = s;
  fillSkins(s);
  fillUserStyles(s);
  syncInputLag(s);
  fillMinCols(s);
  fillContextLimits(s);
  fillWorkerPolicy(s);
  if (typeof fillLandK === "function") fillLandK();
  if (typeof paintKeepaliveSettings === "function") paintKeepaliveSettings(s);
}

// fillMachineFields writes one room's settings into the pane behind its cog.
//
// SEPARATE FROM THE BOARD'S OWN SETTINGS because the two are different kinds of
// thing that happened to share a dialog. The skin, the notifications and the
// housekeeping timers are one answer for one board. The editor command, the
// picker roots, the worktree command and the shell are facts about a machine,
// and a board serving four of them has four answers.
function fillMachineFields(s) {
  if (!s) return;
  const ed = document.getElementById("s-editor");
  if (ed) ed.value = s.editor_command || "";
  const lfo = document.getElementById("s-launch-folder");
  if (lfo) { lfo.value = s.launch_folder || ""; attachFolderComplete(lfo); }
  const lmo = document.getElementById("s-launch-mode");
  if (lmo) lmo.value = s.launch_mode || "";
  pastePrefs = s;
  const keep = document.getElementById("s-pastekeep");
  if (keep) keep.value = (s.paste_keep === "scrap") ? "scrap" : "keep";
  const pre = document.getElementById("s-pastepre");
  // Never set shows the default, because that is what the next paste will use.
  // The stored `none` shows empty, which is also what it does.
  if (pre) pre.value = preambleOf(s);
  // Empty stays empty, and the placeholder carries the default. A box filled
  // in with today's default reads as a choice somebody made.
  const mb = document.getElementById("s-sbmb");
  if (mb) {
    mb.value = s.scrollback_mb || "";
    mb.placeholder = s.scrollback_mb_now || 16;
    mb.max = s.scrollback_mb_max || 512;
  }
  const lines = document.getElementById("s-sblines");
  if (lines) {
    lines.value = s.scrollback_lines || "";
    lines.placeholder = s.scrollback_lines_now || 50000;
    lines.max = s.scrollback_lines_max || 1000000;
  }
  applyScrollback();
  showScrollbackCost(s);

  const roots = document.getElementById("s-browseroots");
  if (roots) roots.value = s.browse_roots || "";
  const openPaths = document.getElementById("s-openpaths");
  if (openPaths) openPaths.value = s.open_paths || "";
  const openAnywhere = document.getElementById("s-openext-anywhere");
  if (openAnywhere) openAnywhere.checked = s.open_external_anywhere === true;
  const shared = document.getElementById("s-shared-loc");
  if (shared) shared.value = s.shared_location || "";
  const handoff = document.getElementById("s-handoffdir");
  if (handoff) handoff.value = s.context_handoff_dir || "";
  const shell = document.getElementById("s-shell");
  if (shell) shell.value = s.shell_command || "";
  const dictServer = document.getElementById("s-dictserver");
  const onHub = s.hub_dictate_url !== undefined;
  if (dictServer) dictServer.value = (onHub ? s.hub_dictate_server : s.dictate_server) || "";
  const dictModel = document.getElementById("s-dictmodel");
  if (dictModel) dictModel.value = (onHub ? s.hub_dictate_model : s.dictate_model) || "";
  const dictURL = document.getElementById("s-dicturl");
  if (dictURL) { dictURL.closest(".field").hidden = !onHub; dictURL.value = s.hub_dictate_url || ""; }
  showDictState(s, onHub);
  showForgeSettings(s);
  const exitWake = document.getElementById("s-exitwake");
  if (exitWake) exitWake.checked = s.unexpected_exit_wake !== false;
  const cruft = document.getElementById("s-cruft");
  if (cruft) cruft.checked = s.cruft_nightly === true;
  const guardRoot = document.getElementById("s-guardroot");
  if (guardRoot) guardRoot.checked = s.guard_card_root === true;
  const mcpHTTP = document.getElementById("s-mcphttp");
  if (mcpHTTP) mcpHTTP.checked = s.mcp_http === true;
  const codexSL = document.getElementById("s-codexsl");
  if (codexSL) codexSL.checked = s.codex_statusline === true;
  const stuckInTool = document.getElementById("s-stuckintool");
  if (stuckInTool) stuckInTool.checked = s.stuck_in_tool === true;
  const sayThrough = document.getElementById("s-saythrough");
  if (sayThrough) sayThrough.checked = s.say_through_draft === true;
  const nameLinks = document.getElementById("s-namelinks");
  if (nameLinks) nameLinks.checked = s.name_links === true;
  fillOperatorPush();
  fillIdlePark(s);
  // What an empty box comes out as. A search of the daemon's own PATH, so it
  // is not something the person reading the box could work out from here.
  const shellNow = document.getElementById("s-shell-now");
  if (shellNow) shellNow.textContent = s.shell_command_now || "";
  const now = document.getElementById("s-browseroots-now");
  if (now) {
    const list = s.browse_roots_now || [];
    // What it resolved to, always, not only when the box is empty. A
    // configured root that does not exist is dropped, and the only way to
    // notice is to be shown what survived.
    now.textContent = list.length
      ? "Right now: " + list.join(", ")
      : "Right now: nothing resolves, so the picker has nowhere to open.";
  }
  // NOT CACHED AS THE BOARD'S ANSWER. `pastePrefs` is what a paste and a new
  // terminal read without asking, and they are about the card in front of you,
  // which is not necessarily on the room whose settings somebody just opened.
  // Looking at sparta's shell command must not decide where athens' next
  // screenshot lands. It is only taken when the board is scoped to that room,
  // where the two are the same question.
  if (typeof roomNow === "function" && roomNow() &&
      (typeof roomCfgFor === "undefined" || roomNow() === roomCfgFor)) {
    pastePrefs = s;
  }
}

// afterMachineSave refreshes whichever pane the field that saved is in.
//
// The savers below were written when there was one machine and one dialog.
// They now run from a room's own pane, and re-reading the hub's answer would
// paint one machine's settings into boxes that just saved to another.
function afterMachineSave() {
  if (typeof roomCfgOpen !== "undefined" && roomCfgOpen) return loadRoomCfg();
  return loadHousekeeping();
}

// The name of the skin that has no rule of its own, because it IS `:root`.
// Learned from the daemon's list rather than written here, so there is still
// only one place a skin is named. Seeded so a page that never reaches the
// daemon does not treat the default as a skin and set an attribute for it.
let defaultSkin = "harbour";

// THE PICKER IS BUILT FROM THE DAEMON'S LIST, not from a list in this file.
//
// There are three places a skin could be named: the stylesheet, the daemon's
// validator, and this picker. Two of them are already checked against each
// other by `scripts/check-skins.sh`. A third list here would be the one that
// silently drifts, because a picker offering a name the daemon refuses fails
// at the moment somebody chooses it, which is a long way from where it was
// typed.
function fillSkins(s) {
  const names = s.board_skins || [];
  if (names.length) defaultSkin = names[0];
  const sel = document.getElementById("s-skin");
  if (!sel || !names.length) return;
  const now = s.board_skin || names[0];
  sel.innerHTML = names.map(n =>
    `<option value="${esc(n)}"${n === now ? " selected" : ""}>${esc(n)}</option>`).join("");
  if (!skinSaving) applySkin(now);
}

// Where this room reads the operator's own stylesheet. A room with no state folder has none to name.
function fillUserStyles(s) {
  const f = document.getElementById("s-userstyles-field");
  if (!f) return;
  document.getElementById("s-userstyles").textContent = s.user_css || "";
  f.hidden = !s.user_css;
}

// A SAVE IN FLIGHT OWNS THE SKIN. A settings read answered before the save
// reached the daemon carries the old skin, and painting it put the old colours
// back over the one just picked, for good. Set for the length of the write.
let skinSaving = "";

// Wearing it. One attribute on `body`, which every skin rule keys off.
//
// The default is the palette in `:root` and has no rule of its own, so it is
// spelled by REMOVING the attribute rather than by setting it to a name that
// matches nothing. Those two look identical on screen and are not: an
// attribute matching no rule is also what a typo does, and this way the state
// on the element says which happened.
function applySkin(name) {
  if (!name || name === defaultSkin) document.documentElement.removeAttribute("data-skin");
  else document.documentElement.setAttribute("data-skin", name);
  if (typeof termTone === "function") termTone(document);
}

// THE LAB: one floating panel for trying a look against the real thing, with
// whatever is on screen as the preview. The board's skin and a terminal's theme
// both open it, so there is one title strip, one set of arrows, one set of keys
// and one place that decides what escape means.
//
// It is told what it is trying (`openLab`) and knows nothing else: the caller
// owns what a preview paints, what keeping saves and what cancelling puts back.
// Nothing happens on blur. A look is judged by looking at the board or the
// terminal, and looking means clicking it, so a panel that committed and closed
// on blur would close itself the first time you tried to use it. It is answered
// with `use it` or `cancel` and by nothing else.
//
// What it is given:
//   id        who has it open, so the right owner can close it (`labIs`)
//   title     the strip
//   options   the <option> markup, already built, with `value` selected
//   value     what was there, which `use it` compares against
//   preview   (value) paint it, unsaved
//   keep      (value) async, save it
//   cancel    () put back what was there
//   fallback  {label, tip, value}: the third answer, the one you take without
//             wanting to browse
//   extra     {label, tip, act(value)}: one more button, when there is one
let labNow = null;

// Where the panel was left, so it comes back there. Per browser: it is about
// this screen and where the operator does not mind something sitting.
const SKINLAB_AT = "atrium.skinlab.at";

function openLab(spec) {
  const lab = document.getElementById("skinlab");
  const sel = document.getElementById("skinlab-pick");
  if (!lab || !sel) return;
  // Whatever was being tried is answered first, so two owners never share it.
  if (labNow) cancelLab();
  labNow = spec;
  document.getElementById("skinlab-title").textContent = spec.title;
  sel.innerHTML = spec.options;
  sel.value = spec.value;
  document.getElementById("skinlab-copy").innerHTML = copyIcon();
  const own = !!spec.answers;
  document.getElementById("skinlab").classList.toggle("showing", !!spec.show);
  document.getElementById("skinlab-std").hidden = own;
  document.getElementById("skinlab-hint").hidden = own;
  document.getElementById("skinlab-mine").hidden = !own;
  if (own) {
    document.getElementById("skinlab-mine").innerHTML = spec.answers.map((a, i) =>
      `<button${a.go ? ' class="go"' : ""} onclick="busyWhile(this, () => answerLab(${i}), 'saving…')">${esc(a.label)}</button>`).join("") +
      `<button onclick="cancelLab()">cancel</button>`;
  } else {
    const fb = document.getElementById("skinlab-default");
    fb.textContent = spec.fallback.label;
    fb.dataset.tip = spec.fallback.tip;
  }
  document.getElementById("skinlab-more").hidden = own || !spec.extra;
  paintLabShow(spec.value);
  if (spec.extra) {
    const more = document.getElementById("skinlab-extra");
    more.textContent = spec.extra.label;
    more.dataset.tip = spec.extra.tip;
  }
  // Shown before it is placed, because placing it measures it and a hidden
  // element measures as nothing.
  lab.hidden = false;
  placeSkinLab();
  sel.focus();
}

// Whether the panel is open for this owner.
function labIs(id) { return !!labNow && labNow.id === id; }

// Gone without an answer, for an owner whose subject went away under it.
function closeLab(id) {
  if (!labIs(id)) return;
  document.getElementById("skinlab").hidden = true;
  labNow = null;
}

// The select takes the arrow keys itself and fires `change` on each; escape and
// enter are the panel's.
function labKey(e) {
  if (!labNow) return;
  if (e.key === "Escape") { e.preventDefault(); cancelLab(); }
  else if (e.key === "Enter" && e.target.id === "skinlab-pick") { e.preventDefault(); if (labNow.answers) answerLab(0); else keepLab(); }
}

function previewLab(value) {
  if (!labNow) return;
  labNow.preview(value);
  paintLabShow(value);
}

// The name in the picker to the clipboard, so a theme can be named without retyping it.
function copyLabName(btn) {
  const name = document.getElementById("skinlab-pick").value;
  if (name) copyAliasHandle(btn, "", name);
}

// The panel's card and terminal sample, for owners that have one to show.
function paintLabShow(value) {
  const el = document.getElementById("skinlab-show");
  if (!el) return;
  el.hidden = !(labNow && labNow.show);
  if (el.hidden) return;
  const s = labNow.show(value);
  paintShowcase(el, s.palette, s.task);
}

// One of an owner's own answers: the panel closes first, then the answer runs with what was selected.
async function answerLab(i) {
  const spec = labNow;
  if (!spec || !spec.answers[i]) return;
  const name = document.getElementById("skinlab-pick").value;
  document.getElementById("skinlab").hidden = true;
  labNow = null;
  await spec.answers[i].act(name);
}

// The board's: from the settings dialog and the header.
function openSkinLab() {
  // A second press closes it, so the header button is a toggle rather than a
  // way to open something you then have to answer.
  if (labIs("skin")) { cancelLab(); return; }

  const names = (pastePrefs && pastePrefs.board_skins) || [];
  if (!names.length) {
    toast("no skins yet", "the daemon has not said which ones it has. open the gear once");
    return;
  }
  // The gear covers most of the board, and the board is what is being judged.
  const gear = document.getElementById("settings");
  if (gear && gear.open) gear.close();

  const now = currentSkin();
  openLab({
    id: "skin", title: "how the board looks", value: now,
    options: names.map(n => `<option value="${esc(n)}">${esc(n)}</option>`).join(""),
    preview: previewSkin, keep: keepSkin, cancel: () => previewSkin(now),
    fallback: { label: "use the default", tip: "back to the one it came with", value: defaultSkin }
  });
}

// Wherever it was left, clamped back into view.
//
// A remembered position outlives the window it was chosen in: a panel put in
// the bottom right of a wide monitor is off screen entirely on a laptop, with
// no way to reach it and nothing to say where it went.
// ANCHORED TO THE NEAREST EDGE, NOT TO A COORDINATE.
//
// A panel positioned by `left` and `top` keeps those numbers when the window
// gets smaller, so one parked in the top right slides off the right edge and
// there is nothing left to grab. Storing which edges it was NEAR and how far
// from them means the browser holds it there for free: `right: 24px` stays
// 24px from the right whatever the window does.
//
// Which edge is decided by which half it sits in, per axis, on the drag that
// put it there. That matches what somebody meant: a panel tucked top right is
// a panel that belongs top right.
function labAt() {
  try {
    const at = JSON.parse(localStorage.getItem(SKINLAB_AT) || "null");
    if (at && typeof at.x === "number" && typeof at.y === "number") return at;
  } catch (e) {}
  // Under the header, out of the way of the tabs, on the side the gear is.
  return { side: "right", x: 24, vside: "top", y: 88 };
}

function placeSkinLab() {
  const lab = document.getElementById("skinlab");
  if (!lab) return;
  const at = labAt();
  const box = lab.getBoundingClientRect();
  const w = box.width || 288;
  const h = box.height || 170;

  // Clamped even when anchored, because a remembered offset can be larger than
  // the window it is being restored into.
  const maxX = Math.max(8, window.innerWidth - w / 2);
  const maxY = Math.max(8, window.innerHeight - h / 2);
  const x = Math.min(Math.max(at.x, 8 - w / 2), maxX);
  const y = Math.min(Math.max(at.y, 8 - h / 2), maxY);

  if (at.side === "right") {
    lab.style.right = x + "px";
    lab.style.left = "auto";
  } else {
    lab.style.left = x + "px";
    lab.style.right = "auto";
  }
  if (at.vside === "bottom") {
    lab.style.bottom = y + "px";
    lab.style.top = "auto";
  } else {
    lab.style.top = y + "px";
    lab.style.bottom = "auto";
  }
}

// Where it ended up, as a distance from whichever edge it is nearer.
function rememberLabAt(lab) {
  const box = lab.getBoundingClientRect();
  const midX = box.left + box.width / 2;
  const midY = box.top + box.height / 2;
  const at = midX > window.innerWidth / 2
    ? { side: "right", x: Math.round(window.innerWidth - box.right) }
    : { side: "left", x: Math.round(box.left) };
  Object.assign(at, midY > window.innerHeight / 2
    ? { vside: "bottom", y: Math.round(window.innerHeight - box.bottom) }
    : { vside: "top", y: Math.round(box.top) });
  try { localStorage.setItem(SKINLAB_AT, JSON.stringify(at)); } catch (e) {}
  placeSkinLab();
}

// A window that shrank past a remembered offset still has to leave something
// to grab. The anchoring above handles the ordinary case on its own.
addEventListener("resize", () => {
  const lab = document.getElementById("skinlab");
  if (lab && !lab.hidden) placeSkinLab();
});

// Walk the list without opening the select. The whole point of the panel is
// seeing each one against the real board, and that reads better as a step than
// as a dropdown covering the thing you are looking at.
function stepLab(by) {
  const sel = document.getElementById("skinlab-pick");
  if (!sel || !sel.options.length) return;
  sel.selectedIndex = (sel.selectedIndex + by + sel.options.length) % sel.options.length;
  previewLab(sel.value);
}

// DRAGGING. The element is held in a local rather than read off the event,
// because `currentTarget` is null by the time a later handler runs, and the
// listeners then never come off and the panel follows the pointer with no
// button held. That exact bug cost an evening on the terminal list's grip.
let labFrom = null;
function startLabDrag(e) {
  const lab = document.getElementById("skinlab");
  const grip = e.currentTarget;
  if (!lab || !grip) return;
  const box = lab.getBoundingClientRect();
  labFrom = { dx: e.clientX - box.left, dy: e.clientY - box.top, w: box.width, h: box.height };
  grip.setPointerCapture(e.pointerId);

  // Dragged in `left` and `top`, because a pointer gives an absolute position
  // and doing the edge arithmetic on every frame buys nothing. It is converted
  // to an edge anchor once, on release.
  const move = ev => {
    if (!labFrom) return;
    const x = ev.clientX - labFrom.dx;
    const y = ev.clientY - labFrom.dy;
    lab.style.right = "auto";
    lab.style.bottom = "auto";
    // Half of it has to stay reachable. Clamping fully inside is worse: it
    // snaps a panel somebody deliberately tucked against an edge.
    lab.style.left = Math.min(Math.max(x, 8 - labFrom.w / 2),
      window.innerWidth - labFrom.w / 2) + "px";
    lab.style.top = Math.min(Math.max(y, 8 - labFrom.h / 2),
      window.innerHeight - labFrom.h / 2) + "px";
  };
  const done = () => {
    grip.removeEventListener("pointermove", move);
    grip.removeEventListener("pointerup", done);
    grip.removeEventListener("pointercancel", done);
    try { grip.releasePointerCapture(e.pointerId); } catch (err) {}
    labFrom = null;
    rememberLabAt(lab);
  };
  grip.addEventListener("pointermove", move);
  grip.addEventListener("pointerup", done);
  grip.addEventListener("pointercancel", done);
  e.preventDefault();
}

// The third answer, and the reason there are three rather than two. Getting
// back to the one it shipped with means finding it in a list of twenty, and it
// is the one choice somebody makes without wanting to browse.
async function defaultLab() {
  if (!labNow) return;
  const sel = document.getElementById("skinlab-pick");
  sel.value = labNow.fallback.value;
  previewLab(sel.value);
  await keepLab();
}

// Another button beside the answers, for what an owner can do from here that is
// not an answer.
function extraLab() {
  const sel = document.getElementById("skinlab-pick");
  if (labNow && labNow.extra) labNow.extra.act(sel.value);
}

// What is on screen right now, which is the attribute rather than the setting.
// They differ exactly while a preview is up, and this is the value `cancel` has
// to put back.
function currentSkin() {
  return document.documentElement.getAttribute("data-skin") || defaultSkin;
}

// Painted everywhere, and not saved. `applySkin` moves this window and the
// broadcast moves the others, which is what makes the preview honest.
function previewSkin(name) {
  applySkin(name);
  try { soloBus && soloBus.postMessage({ type: "skin-preview", name }); } catch (e) {}
}

async function keepLab() {
  const spec = labNow;
  if (!spec) return;
  const name = document.getElementById("skinlab-pick").value;
  document.getElementById("skinlab").hidden = true;
  labNow = null;
  if (name !== spec.value) await spec.keep(name);
}

function cancelLab() {
  const spec = labNow;
  if (!spec) return;
  document.getElementById("skinlab").hidden = true;
  labNow = null;
  spec.cancel();
}

// Through the same path the settings dialog uses, so there is one place that
// writes this and one place that handles the refusal.
async function keepSkin(name) {
  const picked = document.getElementById("s-skin");
  if (picked) picked.value = name;
  await saveSkin(name);
}

async function saveSkin(name) {
  const sel = document.getElementById("s-skin");
  const want = name || (sel && sel.value);
  if (!want) return;
  // A SKIN FOLLOWS THE ROOM PICKER AND NOTHING ELSE. In the ALL view it is the
  // hub's, so the write must carry no room and reach the hub. `writeRoom` is set
  // by a machine-setting editor and never cleared, so a stale one would send the
  // skin to that room instead. Clear it when looking at all rooms so the fetch
  // wrapper adds no header. A room-scoped view routes by `roomNow` regardless.
  try { if (typeof roomNow === "function" && !roomNow()) writeRoom = ""; } catch (e) {}
  // Painted before the round trip, because this is the one setting whose whole
  // point is what it looks like. Waiting for the daemon to answer means half a
  // second of the old colours while you are staring at the control you just
  // moved.
  applySkin(want);
  skinSaving = want;
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ board_skin: want })
    });
  } catch (e) {
    skinSaving = "";
    // Put it back. A skin that did not save and stayed on screen is a board
    // that changes colour by itself at the next reload.
    toast("that did not save", e.message);
    fillSkins(pastePrefs || {});
    return;
  }
  skinSaving = "";
  applySkin(want);
  rememberSkin(want);
  // The daemon took it, so the skin is as settled as a read would leave it.
  skinSettled = true;
  // Every popped-out terminal is a separate window with its own body, and a
  // skin is board-wide by definition, so they repaint now rather than at their
  // next reload.
  try { soloBus && soloBus.postMessage({ type: "skin", name: want }); } catch (e) {}
}

// THE SKIN IS REMEMBERED IN THIS BROWSER AS WELL AS ON THE DAEMON, and the
// local copy is not the source of truth. It exists to kill the flash.
//
// The daemon holds the setting, which is what makes it follow to a phone. But
// reading it takes a round trip, and until it lands the page is painted in the
// default palette, so every load of every window flickers navy for a moment
// before going black. Applying the remembered one at parse time and then
// reconciling means the flash only happens the first time a new browser sees
// the board, which is the one time it is honest.
const SKIN_KEY = "atrium.skin";

// PER SCOPE, because the skin now follows the room picker: ALL wears the hub's,
// each room wears its own. One key would mean the reload after a scope change
// flashes the skin of the scope you just left before the daemon's answer lands.
// Keying the remembered skin by scope makes the flash show the right one. It is
// still not the source of truth: the daemon holds the setting, and this only
// kills the flash. A plain daemon has no rooms, so `roomNow` is empty and this
// is `atrium.skin`, exactly as it was.
function skinKey() {
  try {
    const room = typeof roomNow === "function" ? roomNow() : "";
    return room ? SKIN_KEY + "." + room : SKIN_KEY;
  } catch (e) { return SKIN_KEY; }
}

function rememberSkin(name) {
  const key = skinKey();
  try { name ? localStorage.setItem(key, name) : localStorage.removeItem(key); } catch (e) {}
}

// Wear the skin a `/v1/settings` answer names for the current scope, and remember
// it. Split out of `bootSkin` so the same resolution can run more than once.
//
// IT HAS TO RUN MORE THAN ONCE, and that is the bug this fixes. `bootSkin` reads
// settings once at load, but a hub that is still bringing its rooms up answers
// `/v1/settings` with a 409 (`needsARoom`) until it has a room to borrow from, so
// the read at load can fail outright. A skin picked for a scope then never
// painted: the board sat on the default until a full manual reload, which on a
// deploy-restart is exactly when the operator reloads and sees the dark default.
// So the reconnect path (see loadGlobalAuto) and a room attaching (see
// loadHubRooms) re-run this from the settings they read, and the skin heals the
// moment the daemon can answer rather than at the next reload.
//
// The daemon's answer wins, including when it says the default: a skin cleared
// from another browser has to reach this one.
//
// Left alone while a preview is up: the skin lab paints an unsaved skin, and a
// reconnect or a room attaching mid-preview must not yank it back to the saved
// one under the operator's hand. See `previewSkin`.
//
// SETTLED ONCE A SETTINGS READ HAS ACTUALLY RESOLVED A SKIN. The heal exists for
// the load that could not read settings yet (the 409 a hub still bringing its
// rooms up gives), so the room-set-change path re-reads until it lands. But once
// it HAS landed, a room merely attaching or leaving must not re-resolve the skin
// under the operator: their applied skin is their SELECTED scope's, not whatever
// the attached set now borrows. `loadHubRooms` reads this to gate its re-apply.
let skinSettled = false;
function skinHasSettled() { return skinSettled; }
function applyResolvedSkin(s) {
  if (!s) return;
  if (typeof repoColorsHave === "function") repoColorsHave(s);
  if (labIs("skin")) return;
  if (skinSaving) return;
  const names = s.board_skins || [];
  const now = s.board_skin || names[0] || "";
  if (now && names.length && now !== names[0]) {
    document.documentElement.setAttribute("data-skin", now);
    rememberSkin(now);
  } else {
    document.documentElement.removeAttribute("data-skin");
    rememberSkin("");
  }
  // A skin resolved from a real answer. The room-set-change re-apply stops here.
  skinSettled = true;
}

async function bootSkin() {
  try {
    const remembered = localStorage.getItem(skinKey());
    if (remembered) document.documentElement.setAttribute("data-skin", remembered);
  } catch (e) {}
  let s;
  try { s = await api("/v1/settings"); } catch (e) { return; }
  applyResolvedSkin(s);
  // The same answer pasteSettings would fetch. Kept, so the next caller does not read it again.
  if (!pastePrefs) {
    pastePrefs = s;
    applyScrollback();
    if (typeof kaRepaint === "function") kaRepaint();
  }
}

async function saveBrowseRoots() {
  const el = document.getElementById("s-browseroots");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ browse_roots: el.value })
    });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", "the picker opens in " +
    ((pastePrefs.browse_roots_now || []).length || 0) + " place(s)");
}

async function saveOpenPaths() {
  const el = document.getElementById("s-openpaths");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ open_paths: el.value })
    });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", "terminal links open from " + (el.value.trim() ? "those folders too" : "atrium's own folders only"));
}

async function saveOpenExtAnywhere() {
  const el = document.getElementById("s-openext-anywhere");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ open_external_anywhere: !!el.checked })
    });
  } catch (e) {
    toast("that did not save", e.message);
    afterMachineSave();
    return;
  }
  afterMachineSave();
  toast("saved", el.checked
    ? "a document or picture path anywhere on this machine may open with its default app"
    : "open externally reaches only atrium's folders and the ones listed");
}

async function saveSharedLocation() {
  const el = document.getElementById("s-shared-loc");
  if (!el) return;
  try {
    await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ shared_location: el.value })
    });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  // Says the part that is easy to miss. The file is written when the daemon
  // starts, so saving this changes nothing until it does, and somebody who
  // saves it and immediately looks for the file finds nothing there.
  toast("saved", el.value.trim()
    ? "written at the next restart"
    : "the shared address file is off");
}

// Which shell a pane opens. Empty puts the search back.
async function saveShellCommand() {
  const el = document.getElementById("s-shell");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ shell_command: String(el.value || "").trim() })
    });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  // Says the part that is easy to miss. A shell already open keeps being what
  // it was, because it is a running process rather than a setting.
  toast("saved", el.value.trim()
    ? "the next shell you open runs " + el.value.trim()
    : "back to whatever this machine has: " + (pastePrefs.shell_command_now || ""));
}

// The unexpected-exit notice, on or off for this room.
async function saveExitWake() {
  const el = document.getElementById("s-exitwake");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ unexpected_exit_wake: !!el.checked })
    });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", el.checked
    ? "a session this room interrupts mid-turn is told so when it comes back"
    : "nothing is typed after this room goes away mid-turn");
}

// The nightly cruft pass, on or off for this room.
async function saveCruft() {
  const el = document.getElementById("s-cruft");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", { method: "POST", body: JSON.stringify({ cruft_nightly: !!el.checked }) });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", el.checked ? "this room runs the cruft pass every night" : "this room does not run the cruft pass");
}

// Whether the guard keeps a card's writes inside its own folder, on or off for this room.
async function saveGuardRoot() {
  const el = document.getElementById("s-guardroot");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", { method: "POST", body: JSON.stringify({ guard_card_root: !!el.checked }) });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", el.checked ? "cards started from now on keep to their own folder" : "cards may write anywhere in the card root");
}

// Whether a claude card gets atrium-control over HTTP from this room, on or off for this room.
async function saveMcpHTTP() {
  const el = document.getElementById("s-mcphttp");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", { method: "POST", body: JSON.stringify({ mcp_http: !!el.checked }) });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", el.checked ? "cards started from now on get atrium-control over HTTP" : "cards started from now on get a control process again");
}

// Whether a codex card gets atrium's status line from this room, on or off for this room.
async function saveCodexStatusline() {
  const el = document.getElementById("s-codexsl");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", { method: "POST", body: JSON.stringify({ codex_statusline: !!el.checked }) });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", el.checked ? "codex cards started from now on get atrium's status line" : "codex cards started from now on keep codex's own");
}

// Whether a card stuck in a tool call with idle processes is flagged, on or off for this room.
async function saveStuckInTool() {
  const el = document.getElementById("s-stuckintool");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", { method: "POST", body: JSON.stringify({ stuck_in_tool: !!el.checked }) });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", el.checked ? "a tool call that waits on nothing is flagged" : "a long tool call is flagged only by its time");
}

// Whether a say is let through a typed line and the line put back, on or off for this room.
async function saveSayThroughDraft() {
  const el = document.getElementById("s-saythrough");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", { method: "POST", body: JSON.stringify({ say_through_draft: !!el.checked }) });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", el.checked ? "a say goes through your typed line and your text is put back" : "a say waits for your line to be empty");
}

// Whether the links atrium hands out name the card, on or off for this room.
async function saveNameLinks() {
  const el = document.getElementById("s-namelinks");
  if (!el) return;
  try {
    pastePrefs = await api("/v1/settings", { method: "POST", body: JSON.stringify({ name_links: !!el.checked }) });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", el.checked ? "links from now on name the card" : "links from now on carry the card's id");
}

// Operator pushes to the hub: the switch, a token made once, and its revoke. They live on the hub, not on this room.
async function operatorPushCall(body) {
  const r = await fetch("/_hub/git/operator-push", body ? { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : {});
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || ("the hub answered " + r.status));
  return j;
}

async function fillOperatorPush() {
  const on = document.getElementById("s-operatorpush"), row = document.getElementById("s-operatorpush-tok");
  if (!on || !row) return;
  try {
    const j = await operatorPushCall();
    on.checked = j.on === true;
    row.querySelector("[data-revoke]").hidden = !j.has_token;
  } catch (e) {
    on.disabled = true;
    row.hidden = true;
  }
}

async function saveOperatorPush() {
  const el = document.getElementById("s-operatorpush");
  try {
    await operatorPushCall({ on: !!el.checked });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  toast("saved", el.checked ? "git push hub works with your push token" : "your push token is refused");
}

async function newOperatorPushToken() {
  try {
    const j = await operatorPushCall({ new_token: true });
    document.getElementById("s-operatorpush-out").textContent =
      "printf 'protocol=http\\nhost=<the hub remote host:port>\\nusername=operator\\npassword=" + j.token + "\\n' | git credential approve";
    document.getElementById("s-operatorpush-out").hidden = false;
    toast("push token made", "shown once. run the command under it");
  } catch (e) {
    toast("that did not save", e.message);
  }
  fillOperatorPush();
}

async function revokeOperatorPushToken() {
  try { await operatorPushCall({ revoke: true }); } catch (e) { toast("that did not save", e.message); return; }
  document.getElementById("s-operatorpush-out").hidden = true;
  toast("revoked", "the push token no longer works");
  fillOperatorPush();
}

// The idle park timer is seconds on the wire and minutes in the box. `idle_park_after_now` is what is in force,
// a number of seconds or "off". The floor and the default are the room's own answer.
let idlePark = { min: 1800, def: 7200 };

function fillIdlePark(s) {
  const on = document.getElementById("s-idlepark-on");
  const min = document.getElementById("s-idlepark-min");
  if (!on || !min) return;
  const now = s.idle_park_after_now;
  idlePark.min = Number(s.idle_park_after_min) || idlePark.min;
  idlePark.def = Number(s.idle_park_after_default) || idlePark.def;
  on.checked = now !== "off";
  min.value = now === "off" ? "" : Math.round(Number(now || idlePark.def) / 60);
  min.min = Math.ceil(idlePark.min / 60);
  min.placeholder = Math.round(idlePark.def / 60);
  min.disabled = !on.checked;
  const hint = document.getElementById("s-idlepark-hint");
  if (hint) hint.textContent = "Off by default. Only a card an agent launched is ever parked, never one you started. " +
    "Turned on, it suggests " + Math.round(idlePark.def / 60) + " minutes and the least it takes is " +
    Math.round(idlePark.min / 60) + ".";
}

async function saveIdlePark() {
  const on = document.getElementById("s-idlepark-on");
  const min = document.getElementById("s-idlepark-min");
  if (!on || !min) return;
  let v = "off";
  if (on.checked) {
    const m = min.value.trim() === "" ? idlePark.def / 60 : Number(min.value);
    if (!Number.isFinite(m) || m * 60 < idlePark.min) {
      toast("not saved", "the least is " + Math.round(idlePark.min / 60) + " minutes, so a card is not parked between two of its own turns");
      try {
        const h = typeof roomCfgFor !== "undefined" && roomCfgFor ? { "X-Atrium-Room": roomCfgFor } : {};
        fillIdlePark(await plainFetch("/v1/settings", { headers: h }).then(x => x.json()));
      } catch (e) {}
      return;
    }
    v = String(Math.round(m * 60));
  }
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ idle_park_after: v })
    });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  await afterMachineSave();
  toast("saved", v === "off" ? "idle cards are not parked" : "an idle card is parked after " + (Number(v) / 60) + " minutes");
}

// Both halves together, since they are one decision in two units.
async function saveScrollback() {
  const mb = document.getElementById("s-sbmb");
  const lines = document.getElementById("s-sblines");
  if (!mb || !lines) return;
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({
        scrollback_mb: String(mb.value || "").trim(),
        scrollback_lines: String(lines.value || "").trim()
      })
    });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  // The browser's half is live. The daemon's is not, and saying so beats
  // somebody scrolling up in a session started an hour ago and finding the
  // old limit still in force.
  applyScrollback();
  afterMachineSave();
  toast("scrollback saved",
    `${pastePrefs.scrollback_lines_now} lines here, now. ` +
    `${pastePrefs.scrollback_mb_now}MB in the daemon, for sessions started from here on.`);
}

// The width floor's box. Empty shows as empty with the default as its
// placeholder, and the reset link shows only when the floor is not the default.
function fillMinCols(s) {
  const box = document.getElementById("s-mincols");
  const reset = document.getElementById("s-mincols-reset");
  if (!box || !s) return;
  const def = Number(s.terminal_min_cols_default) || 120;
  box.value = s.terminal_min_cols || "";
  box.placeholder = def;
  if (s.terminal_min_cols_min) box.min = s.terminal_min_cols_min;
  if (s.terminal_min_cols_max) box.max = s.terminal_min_cols_max;
  if (reset) {
    reset.textContent = `reset to default (${def})`;
    reset.hidden = (Number(s.terminal_min_cols_now) || def) === def;
  }
}

// Saved with no room in the ALL view, so the hub passes it to every room. It is
// one rule for the whole board even though each room enforces it.
async function saveMinCols(value) {
  const box = document.getElementById("s-mincols");
  if (!box) return;
  const want = value !== undefined ? value : String(box.value || "").trim();
  try { if (typeof roomNow === "function" && !roomNow()) writeRoom = ""; } catch (e) {}
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ terminal_min_cols: want })
    });
  } catch (e) {
    toast("that did not save", e.message);
    fillMinCols(pastePrefs || {});
    return;
  }
  fillMinCols(pastePrefs);
  flashSaved(box);
  if (typeof applyPtySize === "function") applyPtySize();
  toast("width floor saved",
    `a runner's terminal goes no narrower than ${pastePrefs.terminal_min_cols_now} columns`);
}

function resetMinCols() { saveMinCols(""); }

// The context limit per harness, the hub's list, typed as `claude=200, codex=300`.
function contextLimitsText(m) {
  return Object.keys(m || {}).sort().map(k => `${k}=${m[k]}`).join(", ");
}

function fillContextLimits(s) {
  const box = document.getElementById("s-ctxlimits");
  const reset = document.getElementById("s-ctxlimits-reset");
  if (!box || !s) return;
  const def = contextLimitsText(s.context_limits_default || { claude: 200 });
  const now = contextLimitsText(s.context_limits || {});
  box.value = now === def ? "" : now;
  box.placeholder = def;
  if (reset) {
    reset.textContent = `reset to default (${def})`;
    reset.hidden = !now || now === def;
  }
}

// parseContextLimits reads the box, or throws saying which entry is wrong.
function parseContextLimits(text) {
  const out = {};
  for (const part of String(text || "").split(/[,\n]/)) {
    const entry = part.trim();
    if (!entry) continue;
    const m = /^([^=\s]+)\s*=\s*(\d+)\s*k?$/i.exec(entry);
    if (!m) throw new Error(`"${entry}" is not harness=k, like claude=200`);
    out[m[1]] = Number(m[2]);
  }
  return out;
}

async function saveContextLimits(value) {
  const box = document.getElementById("s-ctxlimits");
  if (!box) return;
  let limits;
  try { limits = parseContextLimits(value !== undefined ? value : box.value); } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  // The hub's list: the write carries no room, so the hub reads it and hands it to every room.
  try { if (typeof roomNow === "function" && !roomNow()) writeRoom = ""; } catch (e) {}
  try {
    const r = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ context_limits: limits })
    });
    if (r && r.context_limits) pastePrefs = Object.assign({}, pastePrefs, { context_limits: r.context_limits });
  } catch (e) {
    toast("that did not save", e.message);
    fillContextLimits(pastePrefs || {});
    return;
  }
  fillContextLimits(pastePrefs);
  flashSaved(box);
  refresh();
  toast("context limits saved",
    `atrium cycles a card past ${contextLimitsText(pastePrefs.context_limits) || "its default"}`);
}

function resetContextLimits() { saveContextLimits(""); }

// The default worker model and the worker budget, the hub's. Both empty is off.
function fillWorkerPolicy(s) {
  const model = document.getElementById("s-workermodel");
  const budget = document.getElementById("s-workerbudget");
  const p = (s && s.worker_policy) || {};
  if (model) model.value = p.model || "";
  if (budget) budget.value = p.budget_usd > 0 ? String(p.budget_usd) : "";
}

async function saveWorkerPolicy() {
  const model = document.getElementById("s-workermodel");
  const budget = document.getElementById("s-workerbudget");
  if (!model || !budget) return;
  const usd = budget.value.trim() === "" ? 0 : Number(budget.value);
  if (!(usd >= 0)) {
    toast("that did not save", "the budget is dollars, 0 or more");
    fillWorkerPolicy(pastePrefs || {});
    return;
  }
  // The hub's policy: the write carries no room, so the hub reads it and hands it to every room.
  try { if (typeof roomNow === "function" && !roomNow()) writeRoom = ""; } catch (e) {}
  try {
    const r = await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ worker_policy: { model: model.value.trim(), budget_usd: usd } })
    });
    if (r && r.worker_policy) pastePrefs = Object.assign({}, pastePrefs, { worker_policy: r.worker_policy });
  } catch (e) {
    toast("that did not save", e.message);
    fillWorkerPolicy(pastePrefs || {});
    return;
  }
  fillWorkerPolicy(pastePrefs);
  flashSaved(budget);
  refresh();
  const p = (pastePrefs && pastePrefs.worker_policy) || {};
  toast("worker settings saved",
    `${p.model ? "workers default to " + p.model : "no default model"}, ${p.budget_usd > 0 ? "budget $" + p.budget_usd : "no budget"}`);
}

async function saveHandoffDir() {
  const el = document.getElementById("s-handoffdir");
  if (!el) return;
  try {
    await api("/v1/settings", {
      method: "POST",
      body: JSON.stringify({ context_handoff_dir: el.value.trim() })
    });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  afterMachineSave();
  toast("saved", el.value.trim()
    ? "the next context cycle writes its handoff there"
    : "handoffs go to the card's folder, else to handoffs beside the room's database");
}

// The land-the-plane line's box. A per-browser pref (landThePlaneK, js/peek.js), so no daemon call: write it,
// redraw, say what is in force. A box left empty is the default.
function fillLandK() {
  const box = document.getElementById("s-landk");
  const reset = document.getElementById("s-landk-reset");
  if (!box) return;
  let raw = "";
  try { raw = localStorage.getItem(LAND_K_KEY) || ""; } catch (e) {}
  box.value = raw === "" ? "" : String(landThePlaneRawK());
  box.placeholder = LAND_K_DEFAULT;
  if (reset) reset.hidden = landThePlaneRawK() === LAND_K_DEFAULT;
}

function saveLandK(value) {
  const box = document.getElementById("s-landk");
  const want = value !== undefined ? value : String(box && box.value || "").trim();
  const n = Number(want);
  if (want !== "" && !(Number.isInteger(n) && n >= LAND_K_MIN && n <= LAND_K_MAX)) {
    toast("that did not save", `the land-the-plane line takes a whole number of thousands of tokens from ${LAND_K_MIN} to ${LAND_K_MAX}`);
    fillLandK();
    return;
  }
  setLandThePlaneK(want);
  fillLandK();
  if (box) flashSaved(box);
  landRedraw();
  toast("land-the-plane line saved",
    `a card is marked LAND from ${landThePlaneRawK()}k tokens of context, never below its warn size`);
}

function resetLandK() { saveLandK(""); }

// A change here or in another window: redraw every row and field that carries the line.
function landRedraw() {
  if (typeof renderTermList === "function") { try { renderTermList(); } catch (e) {} }
  if (typeof refresh === "function") { try { refresh(); } catch (e) {} }
}
addEventListener("storage", e => { if (e.key === LAND_K_KEY || e.key === null) { fillLandK(); landRedraw(); } });
addEventListener("DOMContentLoaded", fillLandK);

// pastePrefs is the last answer from the daemon, kept so that a paste does not
// have to ask first. Null until something has looked, which pasteSettings does
// once per window.
let pastePrefs = null;

// How many lines a terminal keeps.
//
// Synchronous, because it is read while xterm is being constructed and there
// is no awaiting that. Whatever the last GET said, and the daemon's own
// default when nothing has been asked yet, so the two ends agree by default
// rather than by coincidence.
function scrollbackLines() {
  const n = pastePrefs && Number(pastePrefs.scrollback_lines_now);
  return n > 0 ? n : 50000;
}

// A terminal that was built before the settings arrived. xterm takes a new
// scrollback at any time and keeps what it already holds, so this costs
// nothing and closes the window where a popped-out terminal opened on the
// fallback and stayed there.
function applyScrollback() {
  if (term) term.options.scrollback = scrollbackLines();
}

// Display total scrollback capacity using live ring counts from the daemon.
// Hide the line when counts are unavailable.
function scrollbackCost(s) {
  const runners = Number(s.scrollback_runners);
  const shells = Number(s.scrollback_shells);
  const total = Number(s.scrollback_mb_total);
  if (!(runners >= 0) || !(shells >= 0) || !(total >= 0)) return "";
  const per = Number(s.scrollback_mb_now) || 16;
  const live = [];
  if (runners > 0) live.push(runners + (runners === 1 ? " runner" : " runners"));
  if (shells > 0) live.push(shells + (shells === 1 ? " shell" : " shells"));
  if (!live.length) {
    return per + " MB per session, nothing running, so none of it is resident yet.";
  }
  return per + " MB per session, " + live.join(" and ") + " running, so up to " + scrollbackSize(total) + ".";
}

// Megabytes as somebody would say them out loud. `bytes()` is for a file
// listing and reads as "4.0G"; this one is in the middle of a sentence.
function scrollbackSize(mb) {
  if (mb < 1024) return mb + " MB";
  const gb = mb / 1024;
  return (Number.isInteger(gb) ? gb : gb.toFixed(1)) + " GB";
}

// The cost line under the scrollback field. Hidden when the daemon says
// nothing, so an older daemon shows the field with no line rather than an
// empty sentence.
function showScrollbackCost(s) {
  const el = document.getElementById("s-sbcost");
  if (!el) return;
  const line = scrollbackCost(s || {});
  el.textContent = line ? "Right now that is " + line : "";
  el.hidden = !line;
}

// preambleOf turns what is stored into what gets typed.
//
// Three cases and only three: unset means the daemon's default, the sentinel
// means nothing at all, anything else is what somebody wrote.
function preambleOf(s) {
  const raw = s.paste_preamble;
  if (raw === undefined || raw === null || raw === "") {
    return s.paste_preamble_default || "";
  }
  if (raw === (s.paste_preamble_none || "none")) return "";
  return raw;
}

const PASTE_WORDING = {
  image: "check out the image here: ",
  text: "read the file here: ",
  pdf: "read the pdf here: ",
  archive: "unpack and look inside the archive here: ",
  other: "take a look at the file here: ",
  mixed: "take a look at these files: ",
};

// Extension first, MIME second, because a drop of an unknown extension has an empty MIME.
function pasteKindOfFile(f) {
  const ext = ((f.name || "").match(/\.([^.\/\\]+)$/) || [])[1];
  const e = (ext || "").toLowerCase();
  const mime = f.type || "";
  if (/^(png|jpe?g|gif|webp|bmp|svg)$/.test(e)) return "image";
  if (/^(md|markdown|txt|log|json|ya?ml|csv|toml)$/.test(e)) return "text";
  if (e === "pdf") return "pdf";
  if (/^(zip|tar|gz|tgz|7z|rar)$/.test(e)) return "archive";
  if (mime.startsWith("image/")) return "image";
  if (mime.startsWith("text/")) return "text";
  if (mime === "application/pdf") return "pdf";
  return "other";
}

// pasteKindOf is the one kind every file in the batch shares, or "mixed".
function pasteKindOf(files) {
  const kinds = new Set(Array.from(files || [], pasteKindOfFile));
  if (kinds.size === 0) return "other";
  return kinds.size === 1 ? Array.from(kinds)[0] : "mixed";
}

// A custom string or the sentinel wins for every kind. Only an unset setting gets the wording for the batch.
function preambleForFiles(s, files) {
  const raw = s.paste_preamble;
  if (raw === undefined || raw === null || raw === "") return PASTE_WORDING[pasteKindOf(files)];
  return preambleOf(s);
}

// pasteSettings fetches once per window and caches. A popped-out terminal is
// its own window and never opens the settings dialog, so it cannot rely on
// loadHousekeeping having run.
async function pasteSettings() {
  if (pastePrefs) return pastePrefs;
  try { pastePrefs = await api("/v1/settings"); } catch (e) { pastePrefs = {}; }
  // A terminal may already be up, built on the fallback. Now that the real
  // answer is here, it gets it.
  applyScrollback();
  return pastePrefs;
}

// Both paste settings, saved together, because they are one decision about
// what a paste does and reading them back separately is how the two disagree.
async function savePastePrefs() {
  const keep = document.getElementById("s-pastekeep");
  const pre = document.getElementById("s-pastepre");
  if (!keep || !pre) return;
  // Empty is stored as the sentinel, or it would read back as the default and
  // the box would refill itself with words somebody just deleted.
  const body = {
    paste_keep: keep.value,
    paste_preamble: pre.value === "" ? "none" : pre.value,
  };
  try {
    pastePrefs = await api("/v1/settings", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body)
    });
  } catch (e) {
    toast("that did not save", e.message);
    return;
  }
  toast("saved", keep.value === "scrap"
    ? "pasted files land in a folder that is emptied on restart"
    : "pasted files stay in the card");
}

// Saved on a button rather than on every keystroke: a half-typed command is a
// program name that does not exist, and the failure would arrive later, from
// the open button, with no obvious connection to the typing.
async function saveEditorCommand() {
  const ed = document.getElementById("s-editor");
  if (!ed) return;
  await saveHousekeeping("editor_command", ed.value.trim());
  toast(ed.value.trim() ? "editor set" : "editor cleared",
    ed.value.trim() || "the open button will say it is not configured");
}


function setTimerValue(id, value, fallback) {
  const sel = document.getElementById(id);
  if (!sel) return;
  // Unset means the default the daemon applies, which is not the same as off.
  const want = (value === undefined || value === null || value === "") ? fallback : String(value);
  if (!Array.from(sel.options).some(o => o.value === want)) {
    const o = document.createElement("option");
    o.value = want;
    o.textContent = "after " + want + " seconds";
    sel.appendChild(o);
  }
  sel.value = want;
}

async function saveDictServer() {
  const el = document.getElementById("s-dictserver");
  if (el) await saveHousekeeping("dictate_server", el.value.trim());
}

// One line of status under the speech to text fields: where audio goes, or why nothing will.
let dictPoll = 0;
function showDictState(s, onHub) {
  const out = document.getElementById("s-dictstate");
  if (!out) return;
  showDictInstall(s, onHub);
  if (!onHub) { out.textContent = s.dictate_server && s.dictate_model ? "transcribed on this room" : "off"; return; }
  out.textContent = !s.hub_dictate_where ? "off, nothing is transcribed on the hub"
    : s.hub_dictate_url ? "on, audio is sent to " + s.hub_dictate_where
    : "on, transcribed on your hub";
}

// The enable switch: what will be downloaded, from where, and how far along it is.
function showDictInstall(s, onHub) {
  const box = document.getElementById("s-dictinstall");
  const inst = s.hub_dictate_install;
  if (!box) return;
  box.hidden = !onHub || !inst;
  if (box.hidden) return;
  const mb = n => Math.round(n / 1048576) + " MB";
  const on = !!(s.hub_dictate_server && s.hub_dictate_model);
  const st = inst.status || {}, plan = inst.plan || {};
  const text = document.getElementById("s-dictplan");
  const enable = document.getElementById("s-dictenable"), disable = document.getElementById("s-dictdisable");
  enable.disabled = st.state === "working" || !plan.supported;
  enable.hidden = on && st.state !== "failed";
  disable.hidden = !on;
  enable.textContent = "download and enable (" + mb(plan.total) + ")";
  if (!plan.supported) text.textContent = plan.reason;
  else if (st.state === "working") text.textContent = (st.note || "working") + ", " + mb(st.got) + " of " + mb(plan.total);
  else if (st.state === "failed") text.textContent = "failed: " + st.note;
  else if (on) text.textContent = "running from " + plan.dir;
  else text.textContent = mb(plan.total) + " from " + plan.source + ", into " + plan.dir;
  if (on) {
    const sv = document.getElementById("s-dictserver"), md = document.getElementById("s-dictmodel");
    if (sv) sv.value = s.hub_dictate_server; if (md) md.value = s.hub_dictate_model;
  }
  clearTimeout(dictPoll);
  if (st.state === "working") dictPoll = setTimeout(async () => {
    try { const n = await api("/v1/settings"); showDictState(n, n.hub_dictate_url !== undefined); } catch (e) {}
  }, 1000);
}

async function enableDictation(on) {
  const plan = ((await api("/v1/settings")).hub_dictate_install || {}).plan || {};
  if (on && !window.confirm("Download " + Math.round(plan.total / 1048576) + " MB from " + plan.source + " into " +
    plan.dir + "?\n\nBoth files are checked against checksums built into atrium.")) return;
  try {
    const s = await api("/v1/settings", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ dictate_enable: on, confirm_download: on })
    });
    if (s) showDictState(s, true);
  } catch (e) { tellText("that did not stick", e.message); }
}

async function saveDictURL() {
  const el = document.getElementById("s-dicturl");
  if (!el) return;
  const url = el.value.trim();
  const post = confirmed => api("/v1/settings", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ dictate_url: url, confirm_plain_http: confirmed })
  });
  try {
    let s;
    try { s = await post(false); }
    catch (e) {
      if (!/confirm to use it/.test(e.message) || !window.confirm(e.message + ".\n\nUse it anyway?")) throw e;
      s = await post(true);
    }
    if (s) showDictState(s, true);
  } catch (e) { tellText("that did not stick", e.message); }
}

async function saveDictModel() {
  const el = document.getElementById("s-dictmodel");
  if (el) await saveHousekeeping("dictate_model", el.value.trim());
}

async function saveLaunchFolder() {
  const el = document.getElementById("s-launch-folder");
  if (!el) return;
  await saveHousekeeping("launch_folder", el.value.trim());
  toast(el.value.trim() ? "projects folder set" : "projects folder cleared",
    el.value.trim() ? "new agents start there" : "new agents have no default folder");
}
async function saveLaunchMode() {
  const el = document.getElementById("s-launch-mode");
  if (!el) return;
  await saveHousekeeping("launch_mode", el.value);
  toast("new agents", el.value === "place" ? "work in place by default" : el.value === "copy" ? "work in a copy by default" : "have no default");
}

async function saveHousekeeping(field, value) {
  const body = {};
  body[field] = value;
  try {
    await api("/v1/settings", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body)
    });
  } catch (e) { tellText("that did not stick", e.message); }
}


// Fills the line under forge logins from a settings answer: the alerts open now on a room with no hub.
function showForgeSettings(s) {
  const out = document.getElementById("s-forge-state");
  const open = s.forge_access || [];
  if (out) out.textContent = open.map(a => a.message).join(". ");
}
