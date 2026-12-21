// ── the hub's agent pack, a row in the gear ──────────────────────────────────
//
// `GET /_hub/agent-pack` answers {repo, branch, manifest}, the manifest being the layout the hub holds, and the first two both empty when the hub names no pack. `POST` takes {repo, branch} and
// answers 403 from any machine but the hub's own, and then the row is read-only. An empty repo turns the pack off. Saving
// tells every attached room to apply it at once, and `POST /_hub/agent-pack/apply` does the same on demand, answering
// {told, unreached}. Only on a hub: a 404 hides the row. Read when the gear opens and on a stream reopen.

let apDirty = false;

function apEl(id) { return document.getElementById(id); }

async function loadHubPack() {
  const row = apEl("s-ap-row");
  if (!row) return;
  if (typeof isGuest === "function" && isGuest()) { row.hidden = true; return; }
  let r;
  try { r = await plainFetch("/_hub/agent-pack"); } catch (e) { return; }
  if (!r.ok) { row.hidden = true; return; }
  let v = {};
  try { v = (await r.json()) || {}; } catch (e) { return; }
  row.hidden = false;
  if (!row.dataset.dirtyWired) {
    row.dataset.dirtyWired = "1";
    for (const id of ["s-ap-repo", "s-ap-branch", "s-ap-manifest"]) apEl(id).addEventListener("input", () => { apDirty = true; });
  }
  if (apDirty) return;
  apEl("s-ap-repo").value = v.repo || "";
  apEl("s-ap-branch").value = v.repo ? (v.branch || "") : "";
  apEl("s-ap-manifest").value = v.manifest || "";
}

function apReadOnly() {
  for (const id of ["s-ap-repo", "s-ap-branch", "s-ap-manifest", "s-ap-save"]) apEl(id).disabled = true;
  apEl("s-ap-msg").textContent = "Set on the hub's machine.";
}

async function saveHubPack() {
  const msg = apEl("s-ap-msg");
  const body = { repo: apEl("s-ap-repo").value.trim(), branch: apEl("s-ap-branch").value.trim(),
    manifest: apEl("s-ap-manifest").value };
  msg.textContent = "saving";
  try {
    const r = await plainFetch("/_hub/agent-pack", { method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body) });
    if (r.status === 403) { apReadOnly(); return; }
    if (!r.ok) { msg.textContent = "the hub refused it: " + ((await r.text()) || r.status); return; }
    apDirty = false;
    const v = await r.json();
    apEl("s-ap-repo").value = v.repo || "";
    apEl("s-ap-branch").value = v.repo ? (v.branch || "") : "";
    apEl("s-ap-manifest").value = v.manifest || "";
    msg.textContent = v.repo ? "saved, the rooms are being told" : "saved, the agent pack is off";
  } catch (e) { msg.textContent = "could not reach the hub"; }
}

async function applyHubPackNow() {
  const msg = apEl("s-ap-msg");
  msg.textContent = "telling the rooms";
  try {
    const r = await plainFetch("/_hub/agent-pack/apply", { method: "POST" });
    if (!r.ok) { msg.textContent = "the hub refused it: " + ((await r.text()) || r.status); return; }
    const v = await r.json();
    const told = Array.isArray(v.told) ? v.told : [];
    const miss = Array.isArray(v.unreached) ? v.unreached : [];
    msg.textContent = "told " + told.length + (told.length === 1 ? " room" : " rooms") +
      (miss.length ? ", not reached: " + miss.join(", ") + " (they apply it on their own within minutes)" : "");
  } catch (e) { msg.textContent = "could not reach the hub"; }
}
