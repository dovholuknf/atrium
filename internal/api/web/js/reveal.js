// Going to a card opens what hides it: its board column, the groups in it, the stack's group, the terminals list's
// headings, the pinned bucket, and its launcher's row.

// The card and every card above it, by who launched whom, nearest first.
function revealChain(t) {
  const out = [t];
  const seen = new Set([t.id]);
  for (let cur = t; cur && (cur.spawned_by_id || cur.spawned_by);) {
    const up = launcherOf(cur, lastTasks);
    if (!up || seen.has(up.id)) break;
    seen.add(up.id);
    out.push(up);
    cur = up;
  }
  return out;
}

// What is in the way of this card, as edits to the two stores. Returns true when anything changed.
function revealFolds(t) {
  const list = foldedColumns();
  let changed = false;
  const open = key => { const i = list.indexOf(key); if (i >= 0) { list.splice(i, 1); changed = true; } };
  const openInverted = key => { if (!list.includes(key)) { list.push(key); changed = true; } };
  const chain = revealChain(t);

  // The rows of the cards that launched it.
  // A parent's fold means the opposite on each side of the terminals' subagents chip (see `termKidsShut`).
  const subsOn = typeof termSubsOn === "function" ? termSubsOn() : true;
  // A row already drawn in the list was clicked there, so a collapse the user made on its launcher stays.
  const drawn = document.querySelector(`#term-list [data-id="${CSS.escape(t.id)}"]`);
  if (!drawn) chain.slice(1).forEach(up => (subsOn ? open : openInverted)(termKidsKey(up)));

  const col = COLUMNS.find(c => c.statuses.includes(t.status));
  const bcol = boardColumnOf(t);
  const bg = typeof grouper === "function" ? grouper("board") : null;
  if (col) {
    open(col.id);
    open(bcol);
    if (col.statuses.length > 1) open("group:" + t.status);
    if (t.offline) openInverted("offline:" + col.id);
  }
  if (t.offline) openInverted("offline:stack");
  const lane = bcol;
  const projects = (g, prefix, c) => {
    let names = [];
    try { names = g ? g.of(c) || [] : []; } catch (e) { names = []; }
    names.filter(Boolean).forEach(name => {
      const shutByDefault = prefix === "proj:" && name === UNTAGGED && groupingPrefs(g.view).mode === "custom";
      const key = prefix === "proj:" ? laneFoldKey(lane, name) : prefix + name;
      if (shutByDefault) openInverted(key); else open(key);
    });
  };
  projects(bg, "proj:", t);
  projects(typeof grouper === "function" ? grouper("stack") : null, "proj:stack:", t);

  // The terminals list's headings are left as they are. A shut one holding the card carries its bridge instead, see
  // `placeTabBridge`.

  if (!changed) return false;
  try { localStorage.setItem("atrium.folded", JSON.stringify(list)); } catch (e) {}
  return true;
}

// A chip can hide the card too: the view's column chip, and the subagents chip. Turns on just the one that hides it, in
// the view on screen. The terminals list is not touched, because its headings carry a bridge. Returns true when a chip
// was turned on.
function revealChips(t) {
  const tab = document.querySelector(".tab[data-view].on");
  const view = tab && tab.dataset.view;
  const pool = shownCards(lastTasks).filter(x => !x.offline);
  let changed = false;
  if (view === "board" && typeof boardShow === "function") {
    const on = boardShow(), bcol = boardColumnOf(t);
    if (!t.offline && !on.has(bcol)) {
      on.add(bcol);
      try {
        if (on.size === BOARD_COLUMNS.length) localStorage.removeItem(BOARD_SHOW_KEY);
        else localStorage.setItem(BOARD_SHOW_KEY, JSON.stringify([...on]));
      } catch (e) {}
      changed = true;
    }
    if (!t.offline && !boardSubsOn() && subagentRollup(pool, false).rolled.has(t.id)) { toggleBoardSubs(); changed = true; }
  } else if (view === "stack" && typeof stackShow === "function") {
    const on = stackShow(), col = COLUMNS.find(c => c.statuses.includes(t.status));
    if (!t.offline && col && on.size && !on.has(col.id)) {
      on.add(col.id);
      try { localStorage.setItem(STACK_SHOW_KEY, JSON.stringify([...on])); } catch (e) {}
      changed = true;
    }
    if (!t.offline && !stackSubsOn() && subagentRollup(pool, false).rolled.has(t.id)) { toggleStackSubs(); changed = true; }
  }
  return changed;
}

// Scrolled to once the lists have painted what was opened. The first row of the card that is drawn and on screen.
function revealScroll(id) {
  const sel = `[data-id="${CSS.escape(id)}"]`;
  const row = [...document.querySelectorAll("#board " + sel + ", #stack-list " + sel + ", #term-list " + sel)]
    .find(el => el.offsetParent !== null);
  if (row) row.scrollIntoView({ block: "nearest" });
}

function revealCard(id) {
  const t = typeof lastTasks !== "undefined" && lastTasks.find(x => x.id === id);
  if (!t) return false;
  let changed = false;
  try { changed = revealFolds(t); } catch (e) { return false; }
  let chipped = false;
  try { chipped = revealChips(t); } catch (e) {}
  changed = changed || chipped;
  if (changed && typeof repaintLists === "function") repaintLists();
  // Two frames: the repaint of the list may itself wait a frame, and the row is not there to scroll to until it has.
  requestAnimationFrame(() => requestAnimationFrame(() => revealScroll(id)));
  return changed;
}
