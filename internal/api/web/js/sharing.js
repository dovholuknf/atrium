// Lending one session. A board over an overlay hands over every card, and a share hands over one terminal.
let sharedCards = new Map();

async function loadShares() {
  try {
    const r = await api("/v1/shares");
    const next = new Map();
    (r.shares || []).forEach(s => next.set(s.task_id, s));
    sharedCards = next;
  } catch (e) { /* an older daemon has no shares. not worth saying. */ }
  paintSharing();
}

// What is published right now, in the header, whenever anything is, because a share is visible from outside this
// machine.
function paintSharing() {
  const el = document.getElementById("sharing");
  if (!el) return;
  const n = sharedCards.size;
  el.hidden = n === 0;
  if (!n) return;
  el.textContent = n === 1 ? "1 session shared" : n + " sessions shared";
  el.dataset.tip = "click to see what is published, and stop it";
}

// The list, and a way to stop each one, including a share whose card is gone.
async function openSharing() {
  try {
    await paintShareList();
  } catch (e) {
    toast("could not open the list", e.message || String(e));
  }
}

async function paintShareList() {
  await loadShares();
  if (!sharedCards.size) {
    await tellUser("nothing is shared", "no session is published right now.");
    return;
  }
  const rows = [...sharedCards.values()].map(s => {
    const t = (lastTasks || []).find(c => c.id === s.task_id);
    const name = t ? (t.display_title || t.id) : s.task_id;
    // An address that is recorded but not served now, because the card has no terminal. It works again when a runner
    // starts there.
    const waiting = s.live === false
      ? `<span class="hintline warn">waiting for a terminal on this card. the address
           is still yours and comes back when one starts.</span>`
      : "";
    return `<div class="sharerow">
      <div class="grow">
        <b>${esc(name)}</b>
        <span class="hintline">${esc(s.mode || "")}${s.token ? " &middot; " + esc(s.token) : ""}</span>
        <div class="copyrow">
          <input readonly value="${esc(s.address || "")}" onclick="this.select()">
          <button onclick='copyText(this, ${
            JSON.stringify(s.address || "").replace(/'/g, "&#39;")})'>copy</button>
        </div>
        ${waiting}
      </div>
      <button class="no" onclick="stopSharingById('${esc(s.task_id)}')">stop</button>
    </div>`;
  }).join("");
  await tellUser("what is published",
    "Each of these is reachable from outside this machine by anyone holding its " +
    "address, and each SURVIVES A RESTART: the address is reserved, so it comes " +
    "back up with the daemon rather than dying with it. Stopping one is the only " +
    "thing that gives the address up, and it cannot be got back." + rows);
}

// Stops by id and not by card, so a share outlives finding its card. The list closes first, so the toast lands on the
// board.
function stopSharingById(id) { return oneAtATime("share:" + id, () => stopSharingByIdNow(id)); }

async function stopSharingByIdNow(id) {
  if (askDlg && askDlg.open) askDlg.close();
  try {
    await api(`/v1/tasks/${id}/share`, { method: "DELETE" });
  } catch (e) {
    toast("could not stop the share", e.message);
    return;
  }
  sharedCards.delete(id);
  paintSharing();
  toast("stopped sharing", "the address is released");
  refresh();
}

// The `shared` chip's own way out, on a right click.
function stopSharingChip(e, id) {
  e.preventDefault();
  e.stopPropagation();
  // `lastTasks`, for the same reason as above: `cards` is not a thing.
  const t = (lastTasks || []).find(c => c.id === id);
  stopSharing(t || { id });
}

// What the menu offers for one card: share it, or stop, as a flyout with one section per overlay. The ways to start a
// share only appear when that overlay is ready.
function shareItem(t) {
  if (!t || !t.supervised) return null;
  const live = sharedCards.get(t.id);
  const ready = k => (overlays || []).some(o => o.kind === k && o.ready);
  const sub = [];

  // Stopping comes first and does not need the overlay to be ready, because the card is published either way. Every
  // share is a zrok share today.
  if (live) {
    sub.push({ head: "with zrok" });
    // The wording is a warning, because stopping gives the address up for good.
    sub.push({ label: "stop sharing, for good", act: () => stopSharing(t) });
    // Only when the overlay is down. The daemon forgets the share now, and handing the reserved name back waits for
    // zrok.
    if (!ready("zrok")) {
      sub.push({ quiet: "zrok is not reachable right now" });
      sub.push({ quiet: "stopping still unpublishes this card" });
    }
  } else if (ready("zrok")) {
    sub.push({ head: "with zrok" });
    sub.push({ label: "a link anyone can open", act: () => confirmShare(t, "public") });
    sub.push({ label: "private, they need zrok too", act: () => confirmShare(t, "private") });
  }
  if (ready("ziti")) {
    sub.push({ head: "with openziti" });
    sub.push({ quiet: "lending one session is not built yet" });
  }
  // Only reachable when nothing is published and nothing is ready.
  if (!sub.length) {
    sub.push({ quiet: "no overlay is set up yet" });
    sub.push({ quiet: "see the gear, atrium connections" });
  }

  return {
    label: live ? "sharing" : "share this session",
    on: live ? true : undefined,
    help: "Publishes THIS terminal, and nothing else, at its own address. " +
      "The rest of the board, your other sessions and your files are not " +
      "reachable through it.",
    sub
  };
}

// The warning, once the way out has been picked. The address is the whole credential, and there is no watch-only.
async function confirmShare(t, mode) {
  const ok = await askUser({
    title: "share " + (t.display_title || "this session") + "?",
    body: "Publishes <b>this terminal only</b>, at an address of its own. The board, " +
      "your other sessions, your files and your settings are not reachable through " +
      "it: the daemon serves a handler that answers for this one card and refuses " +
      "everything else." +
      "<br><br><b>Whoever has the address drives the session.</b> There is no login, " +
      "so the link is the whole credential, and anyone holding it types into this " +
      "terminal as you would. There is no watch-only: it was a checkbox that made " +
      "handing out a link feel safer than it is." +
      (mode === "public"
        ? "<br><br>Anyone who opens the link is in. They need nothing installed."
        : "<br><br>They need zrok themselves, and the command to run rather than a link.") +
      "<br><br><b>The address is durable.</b> It is reserved, unguessable, and this " +
      "card's from now on: it survives a restart, and it comes back when this card " +
      "next has a terminal. Handing it over once is enough. Only stopping the share " +
      "gives it up, and it does not come back. Permission prompts still come to you, " +
      "on this board.",
    buttons: [{ label: "cancel", value: null }, { label: "share it", value: true, style: "go" }]
  });
  if (!ok) return;
  await runShare(t, mode);
}

// Sharing, narrated. The POST blocks for as long as zrok takes, so the dialog shows each step as the daemon reports it.
const SHARE_STEPS_BY_MODE = {
  public: [
    ["env", "checking this machine's zrok environment"],
    ["name", "reserving the address"],
    ["create", "asking the zrok instance for the share"],
    ["listen", "opening the listener that answers it"]
  ],
  private: [
    ["env", "checking this machine's zrok environment"],
    ["create", "asking the zrok instance for the share"],
    ["listen", "opening the listener that answers it"]
  ]
};
let SHARE_STEPS = SHARE_STEPS_BY_MODE.public;

const shareDlg = document.getElementById("sharedlg");
// Which card the open dialog is about, how far it has got, and whether it has finished. An event can arrive after the
// answer did, and must not repaint a finished dialog.
let shareFor = null, shareAt = 0, shareEnded = true;

// Escape does not abandon a share in flight, because closing the dialog would not stop it and the share would be live
// unseen.
shareDlg.addEventListener("cancel", e => { if (!shareEnded) e.preventDefault(); });

function sharePaintSteps(at, bad) {
  setHTML(document.getElementById("share-steps"), SHARE_STEPS.map(([key, label], i) => {
    let cls = "", mark = "&#183;";
    if (i < at) { cls = "ok"; mark = "&#10003;"; }
    else if (i === at && bad) { cls = "bad"; mark = "&#10005;"; }
    else if (i === at) { cls = "now"; mark = `<span class="shspin"></span>`; }
    return `<div class="shstep ${cls}"><span class="mark">${mark}</span>` +
      `<span>${esc(label)}</span></div>`;
  }).join(""));
}

function shareButtons(list) {
  const bar = document.getElementById("share-actions");
  bar.innerHTML = "";
  list.forEach(b => {
    const el = document.createElement("button");
    el.textContent = b.label;
    if (b.style) el.className = b.style;
    el.onclick = b.act;
    bar.appendChild(el);
  });
}

// One at a time: see oneAtATime in js/core.js.
function runShare(t, mode) { return oneAtATime("share:" + t.id, () => runShareNow(t, mode)); }

async function runShareNow(t, mode) {
  shareFor = t.id;
  shareAt = 0;
  shareEnded = false;
  SHARE_STEPS = SHARE_STEPS_BY_MODE[mode] || SHARE_STEPS_BY_MODE.public;
  document.getElementById("share-title").textContent =
    "sharing " + (t.display_title || "this session");
  setHTML(document.getElementById("share-out"), "");
  shareButtons([]);
  sharePaintSteps(0, false);
  if (!shareDlg.open) shareDlg.showModal();

  let out;
  try {
    out = await api(`/v1/tasks/${t.id}/share`, {
      method: "POST",
      body: JSON.stringify({ mode })
    });
  } catch (e) {
    shareFailed(t, mode, e.message);
    return;
  }
  shareEnded = true;
  sharedCards.set(t.id, out);
  showShareLink(t, out);
  refresh();
}

// A failure, on the step it happened on, with the daemon's sentence shown whole.
function shareFailed(t, mode, why) {
  shareEnded = true;
  sharePaintSteps(shareAt, true);
  setHTML(document.getElementById("share-out"),
    `<div class="shwhy">${esc(why || "it did not say why")}</div>`);
  shareButtons([
    { label: "close", act: () => shareDlg.close() },
    { label: "try again", style: "go", act: () => runShare(t, mode) }
  ]);
}

// The address, in the same dialog, with the steps still above it.
function showShareLink(t, s) {
  sharePaintSteps(SHARE_STEPS.length, false);
  setHTML(document.getElementById("share-out"),
    `<div class="asktext" style="margin:14px 0 0">` +
    (s.mode === "public"
      ? "Send them this link. It opens straight into the terminal."
      : "They need zrok. This is the command they run.") +
    // A copy button too, because a selection is easy to lose.
    `<div class="copyrow">
       <input readonly id="share-link" value="${esc(s.address)}" onclick="this.select()">
       <button class="go" onclick='copyText(this, ${
         JSON.stringify(s.address).replace(/'/g, "&#39;")})'>copy</button>
     </div>` +
    `<br><b>Whoever has this drives the session.</b> ` +
    "It survives a restart and stops only when you say so." +
    // The token, because it is what releases the share if one is ever left
    // behind on the account. Small, and only useful in that one moment.
    (s.token ? `<br><span class="hintline">zrok token <code>${esc(s.token)}</code></span>` : "") +
    `</div>`);
  shareButtons([{ label: "done", style: "go", act: () => shareDlg.close() }]);
  setTimeout(() => {
    const el = document.getElementById("share-link");
    if (el) { el.focus(); el.select(); }
  }, 60);
}

// Asks first, because stopping gives a reserved address up for good.
function stopSharing(t) { return oneAtATime("share:" + t.id, () => stopSharingNow(t)); }

async function stopSharingNow(t) {
  if (!await confirmUser("stop sharing, and give up the address?",
    "This card's link stops working and <b>cannot be got back</b>. The address is " +
    "released from your zrok account, and sharing this card again gives a different " +
    "one that whoever you sent this to will not have." +
    "<br><br>A restart does not do this. If you only want it down for now, leave it: " +
    "it comes back by itself.", "stop it for good")) return;
  try {
    await api(`/v1/tasks/${t.id}/share`, { method: "DELETE" });
  } catch (e) {
    toast("could not stop the share", e.message);
    return;
  }
  sharedCards.delete(t.id);
  paintSharing();
  toast("stopped sharing", t.display_title || t.id);
  refresh();
}

// Deletes a card, and says that the session's transcript stays, because that file is Claude Code's.
function deleteCard(id, t) { return oneAtATime("forget:" + id, () => deleteNow(id, t)); }

async function deleteNow(id, t) {
  const running = t.supervised || t.pid > 0;
  // Two things are called the session: the card, which is atrium's record, and the conversation, which is Claude Code's
  // transcript. Which one was meant decides what this does.
  const conv = String(t.resume_id || "").trim();
  const opts = [{ value: "card", label: "the card only, keeping the conversation" }];
  if (conv) {
    opts.unshift({
      value: "both", label: "the card and its conversation transcript"
    });
  }
  const pick = await askUser({
    title: "delete " + (t.display_title || "this card") + "?",
    body: "<b>The card</b> is atrium's record: its history, its events and everything it was " +
      "told. <b>The conversation</b> is Claude Code's own transcript, the thing " +
      "<code>--resume</code> reads, and it lives outside atrium." +
      (conv ? "<br><br>This card's conversation is <code>" + esc(conv) + "</code>. Deleting " +
        "the card alone leaves it there, still resumable from a terminal."
            : "<br><br>This card has no recorded conversation, so there is nothing but the " +
              "card to delete.") +
      (running
        ? "<br><br><b>Its runner is still going.</b> Deleting the card does not stop it: " +
          "atrium stops knowing about it. Terminate it first if that is what you meant."
        : "") +
      "<br><br>Other conversations in the same directory are never touched.",
    choices: opts,
    buttons: [{ label: "cancel", value: null }, { label: "delete", value: true, style: "danger" }]
  });
  if (!pick) return;

  // The transcript FIRST. Its endpoint hangs off the card, so deleting the
  // card first would leave nothing to ask.
  if (pick === "both" && conv) {
    try {
      await api(`/v1/tasks/${id}/sessions/${encodeURIComponent(conv)}`, { method: "DELETE" });
    } catch (e) {
      toast("could not delete the conversation", e.message + ". the card was left alone.");
      return;
    }
  }
  try {
    await api(`/v1/tasks/${id}`, { method: "DELETE" });
  } catch (e) {
    toast("could not delete it", e.message);
    return;
  }
  // Attached to the one that just went, so forget the remembered card too, or the board waits for it.
  if (termTask && termTask.id === id) {
    try { localStorage.removeItem("atrium.term"); } catch (err) {}
    closeTerm();
  }
  toast("deleted", t.display_title || id);
  refresh();
}

// Draws a context menu at the pointer, for the board and the terminal list. Entries marked `more` sit behind a
// "more..." row that redraws the menu with them in place.
function showMenu(e, items, opened) {
  const hidden = opened ? [] : items.filter(it => it && it.more);
  if (hidden.length) {
    const all = items;
    const at = items.indexOf(hidden[0]);
    items = items.filter(it => !(it && it.more));
    items.splice(at, 0, { label: "more...", expand: true, act: () => showMenu(e, all, true) });
  }
  // Dropping entries leaves separators with nothing between them, or one
  // stranded at an end.
  items = items.filter(Boolean).filter((it, i, all) =>
    !it.sep || (i > 0 && i < all.length - 1 && !all[i - 1].sep));

  cardMenuEl.innerHTML = items.map((it, i) => it.sep
    ? `<div class="sep"></div>`
    // A number, with a button each way and a field to type in.
    : it.step
    ? `<div class="stepper" data-i="${i}">
        <span class="steplabel">${esc(it.label)}${
          it.help ? `<span class="help" tabindex="0" data-tip="${esc(it.help)}">?</span>` : ""}<span
          class="stepmark" role="status" aria-live="polite"></span></span>
        <button class="stepdown" aria-label="smaller" data-tip="smaller">&minus;</button>
        <input class="stepval" type="number" inputmode="numeric"
          min="${it.min}" max="${it.max}" value="${it.get()}"
          aria-label="${esc(it.label)}">
        <button class="stepup" aria-label="bigger" data-tip="bigger">+</button>
      </div>`
    : `<button class="${it.danger ? "danger" : ""}${it.limited ? " limited" : ""}${
        it.on === undefined ? "" : " toggle" + (it.on ? " on" : "")}"
        data-i="${i}"${it.tip ? ` data-tip="${esc(it.tip)}"` : ""}>${it.icon ? `<span style="margin-right:6px">${it.icon}</span>` : ""}${esc(it.label)}${
        // A box with an arrow out of its corner: this row opens somewhere else.
        it.out ? `<svg class="out" viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"
          style="margin-left:6px;vertical-align:-1px" fill="none" stroke="currentColor" stroke-width="1.5"
          stroke-linecap="round" stroke-linejoin="round"><path d="M12 9v4a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1V5a1 1 0 0 1
          1-1h4M10 2h4v4M14 2 7 9"/></svg>` : ""}${
        // The board's own bubble, not the browser's. A native tooltip arrives
        // a second late, in the operating system's font, at the pointer rather
        // than against the thing it explains, and it is the one part of a menu
        // that cannot be styled at all.
        it.help ? `<span class="help" tabindex="0" data-tip="${esc(it.help)}">?</span>` : ""}${
        it.tag ? `<span class="rowtag">${esc(it.tag)}<span class="copybit" data-tip="copy ${esc(it.tag)}"
          onclick="event.stopPropagation();copyAliasHandle(this,'','${esc(it.tag)}')">${copyIcon()}</span></span>` : ""}${
        // A toggle says what it IS. The label stays put and a lamp beside it
        // carries the state, rather than the label flipping between "auto
        // mode" and "stop auto mode", which asks you to work out which of
        // those two sentences describes now and which describes the click.
        it.on === undefined ? "" : `<span class="lamp">${it.on ? "on" : "off"}</span>`}${
        it.sub ? `<span class="more">&#9656;</span>` : ""}${
        // A flyout, drawn inside the row that owns it so hovering across the
        // gap between the two does not close it. Two destinations for one
        // intention: attaching here, or attaching in its own window.
        // A flyout can be grouped. `head` labels a group and `quiet` states
        // something the group cannot do, and NEITHER IS CLICKABLE: only
        // `.subitem` carries a `data-j`, so a heading has nothing to run and
        // cannot be reached by the handler below.
        it.sub ? `<span class="sub">${it.sub.map((s, j) => s.head
          ? `<span class="subhead">${esc(s.head)}</span>`
          : s.quiet
            ? `<span class="subnote">${esc(s.quiet)}</span>`
            : `<span class="subitem" data-i="${i}" data-j="${j}"
                >${s.icon || ""}${esc(s.label)}${s.tag ? `<span class="newtag">${esc(s.tag)}</span>` : ""}${
                s.help ? `<span class="help" tabindex="0" data-tip="${esc(s.help)}">?</span>` : ""}</span>`).join("")}</span>` : ""}</button>`
  ).join("");
  // Direct children only. A stepper row holds two buttons with no `data-i`, which would look up `items[NaN]`.
  cardMenuEl.querySelectorAll(":scope > button").forEach(b => b.onclick = ev => {
    ev.stopPropagation();
    // The question mark explains and never runs the entry.
    if (ev.target.closest(".help")) return;
    const it = items[Number(b.dataset.i)];
    // A row that only opens a flyout does nothing when pressed. Closing the
    // menu on it would take the choice away at the moment it was offered.
    if (it.sub && !it.act) return;
    // "more..." redraws the menu in place, so it stays open.
    if (it.expand) { it.act(); return; }
    closeCardMenu();
    it.act();
  });
  cardMenuEl.querySelectorAll(".subitem").forEach(s => s.onclick = ev => {
    ev.stopPropagation();
    if (ev.target.closest(".help")) return;
    closeCardMenu();
    items[Number(s.dataset.i)].sub[Number(s.dataset.j)].act();
  });
  // The menu stays open, because a number is adjusted with several presses.
  cardMenuEl.querySelectorAll(".stepper").forEach(row => {
    const it = items[Number(row.dataset.i)];
    const input = row.querySelector(".stepval");
    const mark = row.querySelector(".stepmark");
    let markTimer = 0, sent = null;
    // A setter answers false, or a promise of false, when the save failed.
    const apply = async (n) => {
      let ok;
      const p = it.set(n);
      input.value = it.get();
      try { ok = await p; } catch (err) { ok = false; }
      input.value = it.get();
      sent = input.value;
      clearTimeout(markTimer);
      mark.textContent = ok === false ? "failed" : "saved";
      mark.className = "stepmark " + (ok === false ? "bad" : "ok");
      markTimer = setTimeout(() => { mark.textContent = ""; mark.className = "stepmark"; }, ok === false ? 4000 : 1600);
    };
    row.querySelector(".stepdown").onclick = ev => { ev.stopPropagation(); apply(it.get() - 1); };
    row.querySelector(".stepup").onclick = ev => { ev.stopPropagation(); apply(it.get() + 1); };
    // Clicking into the field, and typing in it, must not reach the document
    // listener that dismisses an open menu, nor the board's own shortcuts.
    input.onclick = ev => ev.stopPropagation();
    // Enter and the change Chromium fires for the same Enter are one save.
    const typed = () => { if (input.value !== sent) { sent = input.value; apply(Number(input.value)); } };
    input.oninput = () => { sent = null; };
    input.onkeydown = ev => {
      ev.stopPropagation();
      if (ev.key === "Enter") { ev.preventDefault(); typed(); }
      if (ev.key === "Escape") closeCardMenu();
    };
    // On the way out as well as on Enter, so a value typed and then clicked
    // away from is not silently discarded.
    input.onchange = typed;
  });
  wireFlyouts();

  // Placed once it has a size, so a card near an edge does not open a menu off screen. Its flyouts are fitted as each
  // one opens (wireFlyouts).
  cardMenuEl.style.left = "0px";
  cardMenuEl.style.top = "0px";
  cardMenuEl.classList.add("on");
  popFit(cardMenuEl, { x: e.clientX, y: e.clientY });
}

// A flyout that forgives a slip. It stays open for a moment, because reaching it means moving diagonally across other
// rows.
const flyoutGrace = 325;
let flyoutTimer = 0;

function wireFlyouts() {
  cardMenuEl.querySelectorAll("button").forEach(b => {
    if (!b.querySelector(".sub")) return;
    b.addEventListener("pointerenter", () => {
      clearTimeout(flyoutTimer);
      // One at a time. Two open flyouts overlap, and the one underneath is
      // reachable by pointer while being invisible.
      cardMenuEl.querySelectorAll("button.subopen").forEach(o => {
        if (o !== b) o.classList.remove("subopen");
      });
      // Re-entering inside the grace window must not re-measure: popFly resets the flip and the slide, so the flyout
      // would jump from under the pointer.
      if (b.classList.contains("subopen")) return;
      b.classList.add("subopen");
      // Measured now that it is showing: flips left, slides up, scrolls inside itself (js/popfit.js).
      popFly(b.querySelector(".sub"), { flip: "flipx" });
    });
    b.addEventListener("pointerleave", () => {
      clearTimeout(flyoutTimer);
      flyoutTimer = setTimeout(() => b.classList.remove("subopen"), flyoutGrace);
    });
  });
}

function closeCardMenu() {
  clearTimeout(flyoutTimer);
  // The menu is hidden and not removed, so a control inside it would keep the focus and take every keystroke.
  if (cardMenuEl.contains(document.activeElement)) document.activeElement.blur();
  cardMenuEl.classList.remove("on");
  cardMenuEl.querySelectorAll("button.subopen").forEach(b => b.classList.remove("subopen"));
}
document.addEventListener("click", closeCardMenu);
document.addEventListener("keydown", e => { if (e.key === "Escape") closeCardMenu(); });
// Scrolling closes it, because it is placed at a point on the page. Except a scroll of the terminal, which scrolls by
// itself.
window.addEventListener("scroll", e => {
  if (fromTerminal(e)) return;
  closeCardMenu();
}, true);

// A wheel, a swipe or a key in the terminal is the person moving on, unlike output scrolling it.
for (const kind of ["wheel", "touchmove", "keydown"]) {
  document.getElementById("t-screen").addEventListener(kind, () => {
    if (cardMenuEl.classList.contains("on")) closeCardMenu();
  }, { capture: true, passive: true });
}

// Did this event come from inside the terminal's own scrolling area.
function fromTerminal(e) {
  const t = e.target;
  if (!t || !t.closest) return false;
  return !!t.closest("#t-screen");
}

// One at a time per card: see oneAtATime in js/core.js.
function killById(id) { return oneAtATime("kill:" + id, () => killNow(id)); }

async function killNow(id) {
  const t = cardRows.get(id) || await api(`/v1/tasks/${id}`);
  if (!await killAsk(t)) return;
  await killGo(id, t);
}

// The words are what Daemon.Kill does (internal/daemon/launch.go): it kills the process tree and marks the card dead,
// and touches nothing on disk.
function killAsk(t) {
  return confirmUser(`terminate ${t.display_title}?`,
    "Stops the runner. The card, its history, worktree and branch stay.", "terminate", "kill-runner", {
      plain: true, style: "danger",
      help: `Kills ${t.pid > 0 ? "process " + t.pid : "the runner's process"} and every process it started. ` +
        "A turn in progress is lost. The card moves to done."
    });
}

// The card leaves its column on the click, because the room waits up to five seconds for the process to go. A failure
// puts it back and says why in a toast.
async function killGo(id, t) {
  const was = cardRows.get(id);
  killHeld.add(id);
  if (was) { cardRows.set(id, Object.assign({}, was, { status: "dead" })); repaintLists(undefined, true); }
  try {
    await api(`/v1/tasks/${id}/kill`, { method: "POST" });
  } catch (e) {
    killHeld.delete(id);
    if (was) { cardRows.set(id, was); repaintLists(undefined, true); }
    toast(`could not terminate ${t.display_title}`, e.message);
    refresh();
    return;
  }
  // A read already in flight started before the kill landed, so the hold outlives it.
  Promise.resolve(cardsLoading).catch(() => {}).then(() => killHeld.delete(id));
  refresh();
}

// Closing a card frees what its inventory lists. See internal/api/close.go. One press shows what goes and what is kept,
// and a worktree holding work nowhere else is asked about with no default answer.
function isLinkCard(t) { return !!t && (t.tags || []).some(g => String(g).startsWith("link:")); }

// "clean up when done", chosen when a link is opened. The card carries this tag, and when a board sees it reach done
// the close above is offered.
const CLEANUP_TAG = "cleanup:when-done";
const CLEANUP_OFFERED_TAG = "cleanup:offered";

function cleanupWhenDone(prev, row) {
  if (!prev || !row || row.status !== "done" || prev.status === "done") return;
  if (!(row.tags || []).includes(CLEANUP_TAG)) return;
  cleanupOffer(row);
}

// The claim is the server's, one atomic swap (POST /v1/tasks/{id}/cleanup-offer): 200 for the one board that made it,
// 409 for the rest. The close is shown on a 200 and on nothing else.
async function cleanupOffer(row) {
  try {
    await api("/v1/tasks/" + encodeURIComponent(row.id) + "/cleanup-offer", { method: "POST" });
  } catch (e) {
    return;
  }
  closeCardAsk(row.id, row);
}

// What the close dialog calls each inventory row's kind (store.Res* in internal/store/resources.go). `hubbranch` is the
// hub branch inventory's row, named here ahead of it so it lists the day it lands.
const CLOSE_KIND_WORDS = {
  worktree: "the worktree", branch: "the branch here", ref: "the ref", dir: "the folder", review: "the review's source copy",
  proc: "the process", port: "the port", overlay: "the overlay folder", identity: "the identity",
  hubbranch: "the branch on the hub", clone: "the clone it made"
};

// via {owner, room} closes what an owner with no card holds, through the sweep (internal/api/sweep.go).
function closeCardAsk(id, t, via) { return oneAtATime("close:" + id, () => closeCardNow(id, t, via)); }

async function closeCardNow(id, t, via) {
  const post = body => via
    ? api("/v1/sweep/close", {
      method: "POST", headers: Object.assign({ "Content-Type": "application/json" }, via.room ? { "X-Atrium-Room": via.room } : {}),
      body: JSON.stringify(Object.assign({ owner: via.owner }, body))
    })
    : api(`/v1/tasks/${encodeURIComponent(id)}/close`, {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body)
    });
  let pv;
  try { pv = via ? await post({}) : await api(`/v1/tasks/${encodeURIComponent(id)}/close`); }
  catch (e) { toast("could not read what closing it frees", e.message); return; }
  const title = (t && t.display_title) || id;
  // One dialog: the summary, each asked worktree with its choice inline, and one button. It stays up and names each
  // step as the server says it (close-progress).
  const sized = n => (typeof diskLabel === "function" && n ? ` (${esc(diskLabel(n))})` : "");
  const going = (pv.items || []).filter(it => it.action === "free" || it.action === "ask")
    .map(it => `<li>${esc(CLOSE_KIND_WORDS[it.kind] || it.kind)} ${esc(it.ref)}${it.kind === "worktree" ? sized(it.bytes) : ""}</li>`).join("");
  const kept = (pv.kept || []).map(k => `<li>${esc(k)}</li>`).join("");
  const unpushed = (pv.asks || []).filter(a => a.unpushed > 0 || a.dirty > 0);
  const warns = (unpushed.length ? [`<li class="warn">${unpushed.length === 1 ? "one folder holds" : unpushed.length +
    " folders hold"} work that is on no remote and not on the hub. pick what happens to it below</li>`] : [])
    .concat((pv.warnings || []).map(w => `<li>${esc(w)}</li>`)).join("");
  const pick = (a, v, label, cls) => `<label${cls ? ` class="${cls}"` : ""}><input type="radio" name="cw-${esc(String(a.seq))}" ` +
    `value="${v}"${v === (pv.can_stash ? "stash" : "keep") ? " checked" : ""}> ${label}</label>`;
  const rows = (pv.asks || []).map(a =>
    `<div class="close-wt" data-seq="${esc(String(a.seq))}"><div class="cw-what"><b>${esc(a.path)}</b>${sized(a.bytes)} on ` +
    `<b>${esc(a.branch || "no branch")}</b></div><div class="cw-why">${a.dirty} changed files, ${a.unpushed} commits on no ` +
    `remote and not on the hub</div><div class="cw-pick">` + pick(a, "keep", "keep") +
    (pv.can_stash ? pick(a, "stash", "stash to the hub") : "") + pick(a, "delete", "delete, the work is gone", "cw-del") +
    `</div></div>`).join("") +
    ((pv.asks || []).length && !pv.can_stash
      ? `<div class="cw-note">This room cannot stash to the hub, so keep is the answer unless you pick delete.</div>` : "");
  const body =
    (going ? `Closing deletes${sized(pv.disk_bytes)}:<ul>${going}</ul>` : "Nothing on disk to delete.<br>") +
    (warns ? `<ul>${warns}</ul>` : "") + rows +
    `Kept:<ul>${kept}</ul>` +
    (via ? "No card holds these." : "The card goes to <b>done</b>. A re-paste of the link starts a fresh card.") +
    `<ul class="close-steps" id="close-steps" aria-live="polite"></ul>`;
  const run = async () => {
    const answers = {};
    document.querySelectorAll("#ask-body .close-wt").forEach(row => {
      const on = row.querySelector("input:checked");
      if (on) answers[row.dataset.seq] = on.value;
      row.querySelectorAll("input").forEach(i => { i.disabled = true; });
    });
    closeProgressId = "close-" + Date.now().toString(36) + Math.random().toString(36).slice(2, 7);
    closeFailed = false;
    setClosing(id, true);
    try {
      const out = await post({ confirm: true, answers, progress: closeProgressId });
      const said = [];
      (out.stashes || []).forEach(s => said.push("stashed " + s.branch + (s.expires ? ", on the hub until " + s.expires : "")));
      if (out.left) said.push(out.left + " left on the card");
      (out.warnings || []).forEach(w => said.push(w));
      toast(closeNotDone(out) ? "closed " + title + ", not cleaned up yet" : "closed " + title, said.join(". "));
      // A row that did not free is a failure even when no step event said so (a stream that was down).
      (out.items || []).filter(it => it.error).forEach(it =>
        closeStepSay({ key: "row:" + it.kind + ":" + it.ref, line: it.kind + " " + it.ref, state: "fail", detail: it.error }));
      refresh();
      return closeFailed ? "stay" : "close";
    } catch (e) {
      closeStepSay({ key: "error", line: "could not close it", state: "fail", detail: e.message });
      toast("could not close it", e.message);
      refresh();
      return "stay";
    } finally {
      closeProgressId = "";
      setClosing(id, false);
    }
  };
  const asked = askUser({
    title: `close ${title}?`, body,
    buttons: [{ label: "cancel", value: null }, { label: "close it", value: true, style: "go", hold: run }]
  });
  // The default is stash, or keep when the room cannot stash. Never delete.
  const first = document.querySelector("#ask-body .close-wt input:checked");
  if (first) first.focus();
  await asked;
}

// WHAT A CLOSE IS DOING, in the close dialog. The server broadcasts each step as `close-progress` carrying the id this
// close sent: running, then ok or fail with what git said. A row per step, in the order they arrive.
let closeProgressId = "";
let closeFailed = false;

function closeStepSay(d) {
  const ul = document.getElementById("close-steps");
  if (!ul) return;
  let li = [...ul.children].find(x => x.dataset.key === d.key);
  if (!li) {
    li = document.createElement("li");
    li.dataset.key = d.key;
    ul.appendChild(li);
  }
  li.className = d.state;
  const secs = d.state !== "run" && d.seconds >= 1 ? ` ${d.seconds.toFixed(1)}s` : "";
  li.innerHTML = `<span class="cs-mark"></span><span>${esc(d.line)}</span>` +
    (d.detail || secs ? `<span class="cs-detail">${esc(d.detail || "")}${esc(secs)}</span>` : "");
  if (d.state === "fail") closeFailed = true;
}

function onCloseProgress(e) {
  let d;
  try { d = JSON.parse(e.data); } catch (err) { return; }
  if (!d || !closeProgressId || d.id !== closeProgressId || !d.key) return;
  closeStepSay(d);
}

// A card being closed reads "closing" on the board until the close is over. The rules are written per id into one style
// element, so a redraw of the card does not lose it.
const closingIds = new Set();

function setClosing(id, on) {
  if (on) closingIds.add(id); else closingIds.delete(id);
  let st = document.getElementById("closing-style");
  if (!st) {
    st = document.createElement("style");
    st.id = "closing-style";
    document.head.appendChild(st);
  }
  st.textContent = [...closingIds].map(i => {
    const sel = `.card[data-id="${CSS.escape(i)}"], .stackrow[data-id="${CSS.escape(i)}"]`;
    return `${sel} { opacity: .55; position: relative; }\n` +
      sel.split(", ").map(s => s + "::after").join(", ") +
      ` { content: "closing"; position: absolute; right: 8px; top: 6px; font: 600 11px/1 var(--sans); ` +
      `color: rgb(var(--warn-rgb)); }`;
  }).join("\n");
}

// Terminate and clean up, the terminals tab menu's last entry. The same close as `closeCardAsk`, without its two
// questions.
const CLEANUP_ASK_KEY = "cleanup-unsaved";

function cleanUpCard(id, t, asked) { return oneAtATime("close:" + id, () => cleanUpNow(id, t, asked)); }

// closeNotDone is a close that left a row on the card it tried and failed to free. A row kept on purpose has no error.
function closeNotDone(out) { return (out.items || []).some(it => it.action === "keep" && it.error); }

// stopBody is the stop question's text for the card's folder atrium did not make (pv.foreign), or for none.
function stopBody(f, t) {
  const said = t && t.throwaway ? "Its folder and this card are deleted." : "Its files stay.";
  if (f && f.tangent && !f.why) return `Deletes <b>${esc(f.path)}</b> and everything in it.`;
  if (!f || f.main) return said;
  if (!f.why) {
    // Only a folder in the room's card root starts ticked: any other worktree may be the operator's own.
    return (f.in_card_root ? "" : said) +
      `<div class="field"><label class="check"><input type="checkbox" id="ask-adopt"${f.in_card_root ? " checked" : ""}>` +
      `<span>Also delete worktree <b>${esc(f.path)}</b>` + (f.branch ? ` and branch <b>${esc(f.branch)}</b>` : "") +
      `</span></label></div>`;
  }
  if (!f.repo) return said;
  const q = s => /\s/.test(s) ? `"${s}"` : s;
  const cmds = [`git -C ${q(f.repo)} worktree remove ${q(f.path)}`];
  if (f.branch) cmds.push(`git -C ${q(f.repo)} branch -d ${q(f.branch)}`);
  return `${said} Atrium does not offer to delete it: ${esc(f.why)}. To delete it yourself:` +
    `<div class="cmdrow"><code>${esc(cmds.join("\n"))}</code><button type="button" class="copybit" ` +
    `data-copy="${esc(cmds.join("\n"))}" data-tip="copy" aria-label="copy the commands" ` +
    `onclick="copyAliasHandle(this,'',this.dataset.copy)">${copyIcon()}</button></div>`;
}

async function cleanUpTrashNow(id, t, asked) {
  let pv;
  try { pv = await api(`/v1/tasks/${encodeURIComponent(id)}/close`); }
  catch (e) { toast("could not read what cleaning up frees", e.message); return; }
  const title = (t && t.display_title) || id;
  // A folder atrium did not make (a gwt worktree) stays unless the stop question's tick asks for it too.
  const f = pv.foreign;
  const answers = {};
  let adopt = false;
  if (!asked) {
    // One tick at most. A folder atrium made offers to skip the trash. The operator's own worktree offers to go to the
    // trash too. A main checkout, or a folder atrium may not remove, offers nothing.
    const own = !f || (f.tangent && !f.why);
    const theirs = !own && !f.main && !f.why;
    // A throwaway holds nothing worth a trash. Work only its folder has still asks, with the box ticked.
    const throwaway = own && !!(t && t.throwaway);
    const quick = throwaway && !(f && (f.dirty || f.unpushed));
    const ok = quick || await askUser({
      plain: true,
      title: `Terminate ${title}?`,
      body: own
        ? `Ends the session and the card, and moves them to the trash for ${TRASH_DAYS} days. The card's menu ` +
          `restores it.<div class="field"><label class="check"><input type="checkbox" id="ask-skip-trash"${throwaway ? " checked" : ""}>` +
          `<span>delete it now instead (cannot be undone)</span></label></div>`
        : theirs
          ? `Ends the session and the card. Its files stay.<div class="field"><label class="check">` +
            `<input type="checkbox" id="ask-adopt"><span>also move worktree <b>${esc(f.path)}</b>` +
            (f.branch ? ` and branch <b>${esc(f.branch)}</b>` : "") + ` to the trash</span></label></div>`
          : "Ends the session and the card. " + stopBody(f, t),
      buttons: [{ label: "cancel", value: null }, { label: own ? "move to the trash" : "terminate", value: true, style: "danger" }]
    });
    if (!ok) return;
    const skipTrash = own && (quick || document.getElementById("ask-skip-trash").checked);
    if (!skipTrash) { await trashCard(id, title, theirs && document.getElementById("ask-adopt").checked); return; }
    adopt = !!(f && !f.why && f.tangent);
    if (adopt && (f.dirty || f.unpushed)) {
      // Enter takes the LAST button, so keep is it: a tick is not reason enough to lose work.
      const buttons = [{ label: "cancel", value: null }, { label: "delete it", value: "delete", style: "no" }];
      if (pv.can_stash) buttons.push({ label: "stash to the hub", value: "stash" });
      buttons.push({ label: "keep it", value: "keep", style: "go" });
      const ans = await askUser({
        title: `${f.branch || "this folder"} has work found nowhere else`,
        body: `${f.dirty} changed files and ${f.unpushed} commits are only in this folder.`,
        buttons
      });
      if (ans === null) return;
      if (ans === "keep") adopt = false; else answers.adopt = ans;
    }
  }
  if (asked) { await trashCard(id, title, false); return; }
  for (const a of pv.asks || []) {
    if (skippedConfirms()[CLEANUP_ASK_KEY]) { answers[String(a.seq)] = "delete"; continue; }
    // Enter takes the LAST button, so delete is not it: stash is, or keep when the room cannot stash.
    const buttons = [{ label: "cancel", value: null }, { label: "delete it", value: "delete", style: "no" }];
    buttons.push(pv.can_stash ? { label: "stash to the hub", value: "stash" } : { label: "keep it", value: "keep" });
    const ans = await askUser({
      title: "work only this folder has",
      body: `<b>${esc(a.path)}</b> on <b>${esc(a.branch || "no branch")}</b>: ` +
        `${a.dirty} changed files, ${a.unpushed} commits on no remote and not on the hub.<br><br>` +
        (pv.can_stash ? `<b>stash</b> pushes it to the hub as stash/&lt;card&gt;/&lt;branch&gt;, then removes it. ` :
          `This room cannot stash to the hub, so <b>keep</b> leaves it on disk. `) +
        `<b>delete</b> removes it, and the work is gone.`,
      buttons,
      rememberKey: CLEANUP_ASK_KEY,
      rememberLabel: "never show me this again, just delete"
    });
    if (ans === null) return;
    // askUser stored the tick on any answer but a cancel. Only a delete may leave it standing.
    if (ans !== "delete") skipConfirm(CLEANUP_ASK_KEY, false);
    answers[String(a.seq)] = ans;
  }
  try {
    const out = await api(`/v1/tasks/${encodeURIComponent(id)}/close`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true, answers, adopt })
    });
    const said = [];
    (out.stashes || []).forEach(s => said.push("stashed " + s.branch + (s.expires ? ", on the hub until " + s.expires : "")));
    if (out.left) said.push(out.left + " left on the card");
    (out.warnings || []).forEach(w => said.push(w));
    if (out.session_error) toastWhy("could not terminate " + title, out.session_error, out.log);
    else if (closeNotDone(out)) toast("not cleaned up yet: " + title, said.join(". "));
    else toast((out.items || []).length ? "cleaned up " + title : "terminated " + title, said.join(". "));
  } catch (e) {
    toast("could not clean up", e.message);
  }
  refresh();
}

async function cleanUpOldNow(id, t, asked) {
  let pv;
  try { pv = await api(`/v1/tasks/${encodeURIComponent(id)}/close`); }
  catch (e) { toast("could not read what cleaning up frees", e.message); return; }
  const title = (t && t.display_title) || id;
  // A folder atrium did not make (a gwt worktree) stays unless the stop question's tick asks for it too.
  const f = pv.foreign;
  const answers = {};
  let adopt = false;
  // A question whose whole answer is "Its files stay." offers nothing to the click that asked to clean up.
  const nothingToSay = !(t && t.throwaway) && (!f || f.main || (f.why && !f.repo));
  if (!asked && !nothingToSay && (f || (!(pv.items || []).length && !(pv.asks || []).length))) {
    const ok = await askUser({
      plain: true,
      title: `Terminate ${title}?`,
      body: "Ends the session and the card. " + stopBody(f, t),
      buttons: [{ label: "cancel", value: null }, { label: "terminate", value: true, style: "danger" }]
    });
    if (!ok) return;
    const tick = document.getElementById("ask-adopt");
    adopt = !!(f && !f.why && (f.tangent || (tick && tick.checked)));
    if (adopt && (f.dirty || f.unpushed)) {
      // Enter takes the LAST button, so keep is it: a tick is not reason enough to lose work.
      const buttons = [{ label: "cancel", value: null }, { label: "delete it", value: "delete", style: "no" }];
      if (pv.can_stash) buttons.push({ label: "stash to the hub", value: "stash" });
      buttons.push({ label: "keep it", value: "keep", style: "go" });
      const ans = await askUser({
        title: `${f.branch || "this folder"} has work found nowhere else`,
        body: `${f.dirty} changed files and ${f.unpushed} commits are only in this folder.`,
        buttons
      });
      if (ans === null) return;
      if (ans === "keep") adopt = false; else answers.adopt = ans;
    }
  }
  for (const a of pv.asks || []) {
    if (skippedConfirms()[CLEANUP_ASK_KEY]) { answers[String(a.seq)] = "delete"; continue; }
    // Enter takes the LAST button, so delete is not it: stash is, or keep when the room cannot stash.
    const buttons = [{ label: "cancel", value: null }, { label: "delete it", value: "delete", style: "no" }];
    buttons.push(pv.can_stash ? { label: "stash to the hub", value: "stash" } : { label: "keep it", value: "keep" });
    const ans = await askUser({
      title: "work only this folder has",
      body: `<b>${esc(a.path)}</b> on <b>${esc(a.branch || "no branch")}</b>: ` +
        `${a.dirty} changed files, ${a.unpushed} commits on no remote and not on the hub.<br><br>` +
        (pv.can_stash ? `<b>stash</b> pushes it to the hub as stash/&lt;card&gt;/&lt;branch&gt;, then removes it. ` :
          `This room cannot stash to the hub, so <b>keep</b> leaves it on disk. `) +
        `<b>delete</b> removes it, and the work is gone.`,
      buttons,
      rememberKey: CLEANUP_ASK_KEY,
      rememberLabel: "never show me this again, just delete"
    });
    if (ans === null) return;
    // askUser stored the tick on any answer but a cancel. Only a delete may leave it standing.
    if (ans !== "delete") skipConfirm(CLEANUP_ASK_KEY, false);
    answers[String(a.seq)] = ans;
  }
  try {
    const out = await api(`/v1/tasks/${encodeURIComponent(id)}/close`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true, answers, adopt })
    });
    const said = [];
    (out.stashes || []).forEach(s => said.push("stashed " + s.branch + (s.expires ? ", on the hub until " + s.expires : "")));
    if (out.left) said.push(out.left + " left on the card");
    (out.warnings || []).forEach(w => said.push(w));
    if (out.session_error) toastWhy("could not terminate " + title, out.session_error, out.log);
    else if (closeNotDone(out)) toast("not cleaned up yet: " + title, said.join(". "));
    else toast((out.items || []).length ? "cleaned up " + title : "terminated " + title, said.join(". "));
  } catch (e) {
    toast("could not clean up", e.message);
  }
  refresh();
}

// The trash is behind the "trash" experimental flag: off is the terminate that deletes, unchanged.
function cleanUpNow(id, t, asked) { return flagOn("trash") ? cleanUpTrashNow(id, t, asked) : cleanUpOldNow(id, t, asked); }

const TRASH_DAYS = 7;

async function trashCard(id, title, adopt) {
  try {
    const out = await api(`/v1/tasks/${encodeURIComponent(id)}/close`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true, trash: true, adopt, trashed_by: "user" })
    });
    if (out.session_error) toastWhy("could not terminate " + title, out.session_error, out.log);
    else {
      const el = toast("moved " + title + " to the trash", `Kept ${TRASH_DAYS} days.`);
      const a = document.createElement("a");
      a.textContent = " undo";
      a.href = "#";
      a.addEventListener("click", e => { e.preventDefault(); e.stopPropagation(); restoreCard(id, title); });
      if (el) el.querySelector(".what").appendChild(a);
    }
  } catch (e) {
    toast("could not move it to the trash", e.message);
  }
  refresh();
}

async function restoreCard(id, title) {
  try {
    await api(`/v1/tasks/${encodeURIComponent(id)}/restore`, { method: "POST" });
    toast("restored " + title, "It is paused. Resume it from the terminals tab.");
  } catch (e) {
    toast("could not restore it", e.message);
  }
  refresh();
}

// A toast that says the summary and keeps the raw errors behind a "why" link, so the line stays one line.
function toastWhy(title, summary, log) {
  const el = toast(title, summary);
  if (!el || !(log || []).length) return el;
  const a = document.createElement("a");
  a.textContent = " why";
  a.href = "#";
  a.addEventListener("click", e => {
    e.preventDefault();
    e.stopPropagation();
    askUser({ title: "close log", body: `<pre>${esc(log.join("\n"))}</pre>`, buttons: [{ label: "ok", value: true }] });
  });
  el.querySelector(".what").appendChild(a);
  return el;
}

function endCardKeeping(id, t) { return oneAtATime("close:" + id, () => endCardKeepingNow(id, t)); }

async function endCardKeepingNow(id, t) {
  try {
    const out = await api(`/v1/tasks/${encodeURIComponent(id)}/close`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ confirm: true, keep: true })
    });
    if (out && out.session_error) toast("could not terminate " + ((t && t.display_title) || id), out.session_error);
    else toast("terminated " + ((t && t.display_title) || id), "nothing was cleaned up");
  } catch (e) {
    toast("could not terminate", e.message);
  }
  refresh();
}

// Forgets the open card. Closes the dialog first, because its controls would edit nothing.
async function forgetCurrent() {
  if (!current) return;
  const { id, display_title } = current;
  document.getElementById("detail").close();
  await forgetCard(id, display_title);
}

// Deleting one card, as opposed to clearing a whole column.
function forgetCard(id, title) { return oneAtATime("forget:" + id, () => forgetNow(id, title)); }

async function forgetNow(id, title) {
  if (!await confirmUser(`forget ${title}?`,
    "The card and its whole history go. Anything still running is untouched.",
    "forget it")) return;
  try { await api(`/v1/tasks/${id}`, { method: "DELETE" }); }
  catch (e) { toast("could not forget it", e.message); }
  refresh();
}

// Deletes every card in a finished column, one at a time (see oneAtATime in js/core.js). The daemon refuses to sweep a
// paused card.
function pruneColumn(status) { return oneAtATime("prune:" + status, () => pruneColumnNow(status)); }

async function pruneColumnNow(status) {
  const tasks = await boardCards();
  const n = (tasks || []).filter(t => t.status === status).length;
  if (!n) return;
  const ok = await confirmUser(
    `clear ${n} ${status} card${n === 1 ? "" : "s"}?`,
    "Their history goes with them. Anything still running is untouched.",
    "clear");
  if (!ok) return;
  const res = await api("/v1/tasks/prune", {
    method: "POST", body: JSON.stringify({ statuses: [status] })
  });
  // A toast, not a dialog. You already answered one, and the cards visibly
  // going is the confirmation.
  toast("cleared", `${res.removed} card${res.removed === 1 ? "" : "s"} gone`);
  refresh();
}

// Which columns are collapsed, remembered so the board opens the way you left
// it rather than re-drowning you in the big one every reload.
function foldedColumns() {
  try {
    const list = JSON.parse(localStorage.getItem("atrium.folded") || "[]");
    if (!Array.isArray(list)) return [];
    return migrateLaneFolds(list);
  } catch (e) { return []; }
}

// Spreads an old board-wide fold entry over every lane once, because folds are kept per lane now ("proj:<lane>|web",
// "pin:<lane>").
function migrateLaneFolds(list) {
  const old = k => typeof k === "string" && k.startsWith("proj:") && !k.startsWith("proj:stack:") && !k.includes("|");
  if (!list.some(old)) return list;
  const lanes = [...new Set(COLUMNS.flatMap(c => [c.id, ...c.statuses]).concat(BOARD_COLUMNS.map(c => c.id)))];
  const out = [];
  for (const k of list) {
    if (!old(k)) { if (!out.includes(k)) out.push(k); continue; }
    const name = k.slice(5);
    for (const lane of lanes) {
      const nk = name === "pinned" ? "pin:" + lane : "proj:" + lane + "|" + name;
      if (!out.includes(nk)) out.push(nk);
    }
  }
  try { localStorage.setItem("atrium.folded", JSON.stringify(out)); } catch (e) {}
  return out;
}

function toggleColumn(id) {
  const folded = foldedColumns();
  const i = folded.indexOf(id);
  if (i >= 0) folded.splice(i, 1); else folded.push(id);
  localStorage.setItem("atrium.folded", JSON.stringify(folded));
  const el = document.querySelector(`.col[data-column="${id}"]`);
  if (el) el.classList.toggle("folded", i < 0);
}

