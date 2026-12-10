// THE TRASH, the terminals tab's "trash" chip. What terminate moved here (internal/api/trash.go), when, by whom, and how
// long it has left, with undo and delete now per card. Opened from the chip, and after a terminate by the toast's undo.

function trashSize(n) {
  if (!(n > 0)) return "";
  return n >= 1073741824 ? (n / 1073741824).toFixed(1) + " GB" : n >= 1048576 ? Math.round(n / 1048576) + " MB" : Math.max(1, Math.round(n / 1024)) + " KB";
}

function trashWho(w) { return w === "user" || !w ? "you" : w.replace(/^agent:/, "agent "); }

function trashRowHTML(it) {
  const left = Math.max(0, Math.ceil((new Date(it.expires) - Date.now()) / 86400000));
  const at = new Date(it.at).toLocaleString([], { dateStyle: "medium", timeStyle: it.at.length > 10 ? "short" : undefined });
  const what = [it.worktree, it.branch ? "branch " + it.branch : "", trashSize(it.bytes)].filter(Boolean).join(" · ");
  return `<div class="close-wt trash-row" data-card="${esc(it.card)}">
    <div class="cw-what">${esc(it.title)}</div>
    <div class="cw-why">${esc(what || "no folder")}</div>
    <div class="cw-why">${esc(it.how)} by ${esc(trashWho(it.who))}, ${esc(at)}. Empties in ${left} day${left === 1 ? "" : "s"}.</div>
    <div class="trash-acts"><button type="button" class="go" data-act="restore">undo</button>
    <button type="button" class="no" data-act="delete">delete now</button></div></div>`;
}

async function openTrash() {
  let out;
  try { out = await api("/v1/trash"); }
  catch (e) { toast("could not read the trash", e.message); return; }
  const items = out.items || [];
  const body = items.length
    ? `<div class="hintline">Terminated cards stay here ${out.days} days, folder and branch untouched, then are deleted. ` +
      `Undo puts one back, paused.</div>` + items.map(trashRowHTML).join("")
    : `<div class="hintline">The trash is empty. Terminated cards wait here ${out.days} days before they are deleted.</div>`;
  const asked = askUser({
    plain: true, title: `Trash (${items.length})`, body,
    buttons: items.length > 1
      ? [{ label: "close", value: null }, { label: "delete all now", value: "all", style: "danger" }]
      : [{ label: "close", value: null }]
  });
  const bodyEl = document.getElementById("ask-body");
  bodyEl.onclick = async e => {
    const b = e.target.closest("button[data-act]");
    if (!b) return;
    const row = b.closest(".trash-row"), id = row.dataset.card;
    const it = items.find(x => x.card === id);
    b.disabled = true;
    try {
      if (b.dataset.act === "restore") await restoreCard(id, it.title);
      else await api(`/v1/trash/${encodeURIComponent(id)}/delete`, { method: "POST" });
      row.remove();
    } catch (err) { toast("could not do that", err.message); b.disabled = false; }
    refresh();
  };
  const ans = await asked;
  if (ans === "all" && await confirmUser("delete everything in the trash?", "The folders and branches go, and cannot be got back.", "delete all")) {
    for (const it of items) {
      try { await api(`/v1/trash/${encodeURIComponent(it.card)}/delete`, { method: "POST" }); } catch (err) { toast("could not delete " + it.title, err.message); }
    }
    refresh();
  }
}
