// A card's alias: the name to mention it by, taken wherever a handle is. A launched worker starts with its title's
// prefix. Unique among live cards, and the room refuses one in use. See internal/store/alias.go.

// Aliases and titles are unique per room only. On a hub board a name worn by cards on two or more rooms is
// shown as `name@room`, and a unique one stays bare. A room's own board has one room, so nothing is shared.
const sharedNameCache = new WeakMap();
function sharedNames(list, field) {
  let byField = sharedNameCache.get(list);
  if (!byField) sharedNameCache.set(list, byField = {});
  if (byField[field]) return byField[field];
  const rooms = new Map();
  for (const t of list) {
    const n = String((t && t[field]) || "").trim();
    if (!n || !t.room) continue;
    if (!rooms.has(n)) rooms.set(n, new Set());
    rooms.get(n).add(t.room);
  }
  const shared = new Set();
  rooms.forEach((r, n) => { if (r.size > 1) shared.add(n); });
  return byField[field] = shared;
}

// `field` is "alias" or "display_title".
function shownName(t, field, list) {
  const name = String((t && t[field]) || "").trim();
  const all = list || (typeof lastTasks === "undefined" ? [] : lastTasks);
  return name && t.room && sharedNames(all, field).has(name) ? name + "@" + t.room : name;
}

// What the copy button copies: always the handle `atrium_say` takes.
function fullHandle(t) {
  return t.room ? t.alias + "@" + t.room : "@" + t.alias;
}

// The chip on the card. Nothing for a card with no alias, unless its default was held by another card: then a `no
// alias` chip says who has it (`alias_note`).
function aliasChip(t) {
  if (t && !t.alias && t.alias_note) {
    return `<span class="chip warn"
      data-tip="${esc(t.alias_note + ". click to give it another")}"
      onclick="event.stopPropagation();setTaskAlias('${t.id}', '')">no alias</span>`;
  }
  if (!t || !t.alias) return "";
  // No tooltip: the chip is the handle, and the icon after it copies it.
  return `<span class="chip alias"
    onclick="event.stopPropagation();setTaskAlias('${t.id}', '${esc(t.alias)}')">${aliasText(t)}</span>` +
    `<button type="button" class="copybit alias-copy" data-tip="copy ${esc(fullHandle(t))}" aria-label="copy ${esc(fullHandle(t))}"
    onclick="event.stopPropagation();copyAliasHandle(this, '${esc(t.alias)}', '${esc(fullHandle(t))}')">${copyIcon()}</button>`;
}

// Short `@alias` where it is unique, long `alias@room` where another room has it too.
function aliasText(t) {
  const n = shownName(t, "alias");
  return esc(n === t.alias ? "@" + n : n);
}

// `@handle` to the clipboard, and the icon says so for a moment: a check mark, no toast.
async function copyAliasHandle(btn, alias, text) {
  try {
    await navigator.clipboard.writeText(text || "@" + alias);
  } catch (e) {
    if (btn) btn.textContent = "✗";
    setTimeout(() => { if (btn) btn.innerHTML = copyIcon(); }, 1200);
    return;
  }
  if (!btn) return;
  btn.textContent = "✓";
  btn.classList.add("copied");
  setTimeout(() => { btn.innerHTML = copyIcon(); btn.classList.remove("copied"); }, 1200);
}

// The menu entry, beside rename on both surfaces.
function aliasMenuItem(t) {
  if (!t) return null;
  return {
    label: "alias…", note: t.alias ? "@" + t.alias : (t.alias_note ? "taken" : ""),
    help: "A short name to mention this card by, like @dotfiles. Other sessions can " +
      "say it to atrium_say and atrium tell in place of the handle." +
      (t.alias_note ? " " + t.alias_note + "." : ""),
    act: () => setTaskAlias(t.id, t.alias || "")
  };
}

// Empty clears it. A clash comes back from the room naming the holder, and
// `patchTask` puts that in a toast.
async function setTaskAlias(id, current) {
  const raw = await askText("alias for this card",
    "The name to mention it by, like @dotfiles. Lowercase letters, digits, '.', '_' or '-'. " +
    "It has to be free among the live cards. Leave it empty to clear it.",
    current || "", "sa89");
  if (raw === null) return;
  await patchTask(id, { alias: raw.trim() });
  refresh();
  // The terminal bar follows at once, in a popped-out window too. What the room kept is read back, so a refused alias
  // leaves the bar as it was.
  if (typeof termTask !== "undefined" && termTask && sameCard(termTask.id, id)) {
    try { followTermAlias([await api("/v1/tasks/" + encodeURIComponent(id))]); } catch (e) {}
  }
}

// The terminal bar. A card with an alias wears it in the name's slot (see `.as-alias` in css/terminal.css), and the
// address moves to the tooltip. A click on the label reads and sets the alias.
function paintTermAlias(task, el, label) {
  if (!task || !el) return;
  el.classList.toggle("as-alias", !!task.alias);
  el.classList.add("can-alias");
  el.onclick = () => { if (termTask) setTaskAlias(termTask.id, termTask.alias || ""); };
  if (!task.alias) {
    el.dataset.tip = [el.dataset.tip, task.alias_note, "click to give it an alias"]
      .filter(Boolean).join(" · ");
    return;
  }
  const n = shownName(task, "alias");
  el.innerHTML = n === task.alias ? `<span class="at">@</span>${esc(n)}` : esc(n);
  // The chip wears no tooltip. The copy icon beside it (`#t-copy`) copies the handle.
  delete el.dataset.tip;
}

// Repaints the bar when the attached card's alias changed under it. Not on an exited pane, whose label says so.
function followTermAlias(list) {
  if (typeof termTask === "undefined" || !termTask || !Array.isArray(list)) return;
  const t = list.find(x => x && sameCard(x.id, termTask.id));
  if (!t) return;
  if ((t.alias || "") === (termTask.alias || "") && (t.alias_note || "") === (termTask.alias_note || "")) return;
  termTask.alias = t.alias || "";
  termTask.alias_note = t.alias_note || "";
  const pane = document.getElementById("term-pane");
  if (pane && pane.classList.contains("dead")) return;
  paintTermTitle(termTask);
}
