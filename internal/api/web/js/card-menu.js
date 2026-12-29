// The card's right-click menu.
const cardMenuEl = document.getElementById("cardmenu");

// Why a paused card cannot be started again, or "" when it can. Both answers come off the card: `resume_id` and
// `runner`.
function cannotResume(t) {
  const basic = cannotResumeCard(t);
  if (basic) return basic;
  // Resuming is per-runner configuration. Saying which runner and which field
  // turns "it will not resume" into something the operator can fix.
  const h = allHarnesses.find(x => x.id === t.runner);
  if (h && !(h.resume_args || []).length) {
    return `${t.runner} has no resume arguments configured. set them on the ` +
      `runner, with {resume} where the session id goes`;
  }
  return "";
}

// Whether resume is worth offering at all: there is a conversation to pick up
// and nothing already running it.
const canResume = (t) => !!t.resume_id && !t.supervised;

// A card launched lean starts lean again on every resume and restart, because the tag is on the card. See
// internal/daemon/lean.go. Each place that starts one says so and offers the full setup.
const LEAN_TAG = "atrium:lean";
const isLeanCard = (t) => (t.tags || []).some(x => x === LEAN_TAG);

// The card's tags without the lean marks, for a restart with the full setup.
const unleanTags = (t) =>
  (t.tags || []).filter(x => x !== LEAN_TAG && !x.startsWith("atrium:mcp:"));

// The resume menu's entries, with `with my full setup` on a lean card.
function resumeEntries(id, t) {
  const out = [
    {
      label: "the last conversation",
      act: () => resumeCard(id, t, lastPlace(id), t.resume_id || "")
    },
    { label: "choose…", act: () => resumeCard(id, t, lastPlace(id)) }
  ];
  if (isLeanCard(t)) {
    out.push({
      label: "with my full setup",
      help: "This card was launched lean, so it resumes lean: no user CLAUDE.md, " +
        "memory, skills or your own MCP servers. This resumes the last conversation " +
        "with all of them, and the card stops being lean.",
      act: () => resumeCard(id, t, lastPlace(id), t.resume_id || "", true)
    });
  }
  return out;
}

// A session that has only just come up, as opposed to one that finished a turn. Both are in the same column.
const justStarted = (t) => t.waiting_reason === "started";

// A session that put a question to you, as opposed to one that ran out of things to do.
const wasAsked = (t) => t.waiting_reason === "asked" || (!!t.ask && !t.ask_peer);

// The question went to another session and not to you. Still stopped and still counted, but not yours to answer.
const askedAPeer = (t) => !!t.ask && !!t.ask_peer;

// How far up a list of waiting cards a question puts one. Lower sorts first.
const askRank = (t) => wasAsked(t) ? 0 : askedAPeer(t) ? 1 : 2;

function readyBecause(t) {
  if (askedAPeer(t)) return `asked ${t.ask_peer} and is waiting on the answer`;
  if (wasAsked(t)) return "asked you a question and is waiting on the answer";
  return justStarted(t)
    ? "just came online and is waiting for its first instruction"
    : "finished its turn and wants your next instruction";
}

// Takes a card back. Resuming lifts the block on the card's requests and starts the runner. When the runner cannot
// start, the card must not say `running`.
function resumePausedCard(id) {
  return oneAtATime("launch:" + bareId(id), async () => {
    await patchTask(id, { status: "running" });
    refresh();
  });
}

// Starts a finished card's runner again, onto the same card, through the launch form filled in from the card.
function resumeCard(id, t, where, pick, full) {
  const why = cannotResume(t);
  if (why) { toast("cannot resume", why); return; }
  return resumeNow(id, t, where, pick, full);
}

// Resumes without asking anything, because the card already holds every answer.
async function pickSession(id, t) {
  let list = [];
  try {
    list = (await api(`/v1/tasks/${id}/sessions`)).sessions || [];
  } catch (e) {
    // The listing is a convenience over the card's own resume id, so a failure
    // to read it falls back to that rather than stopping the resume.
    return t.resume_id || "";
  }
  if (list.length <= 1) return (list[0] && list[0].id) || t.resume_id || "";

  const pick = await askUser({
    title: "which conversation?",
    body: `${list.length} in this directory. The one marked <b>current</b> is what ` +
      `this card would resume on its own.`,
    value: (list.find(s => s.current) || list[0]).id,
    // Show up to eight sessions for comparison, with current selected by default.
    size: 8,
    choices: list.map(s => ({
      value: s.id,
      label: `${s.title}  ·  ${firstSeen(s.at)}  ·  ${bytes(s.bytes)}` +
        (s.current ? "  ·  current" : "")
    })),
    buttons: [{ label: "cancel", value: null }, { label: "resume it", value: true, style: "go" }]
  });
  if (pick === null) return null;
  return String(pick).trim();
}

// Deletes one conversation: its transcript, which is Claude Code's file.
function forgetSessions(id, t) { return oneAtATime("forget:" + id, () => forgetSessionsNow(id, t)); }

async function forgetSessionsNow(id, t) {
  let list = [];
  try {
    list = (await api(`/v1/tasks/${id}/sessions`)).sessions || [];
  } catch (e) {
    toast("could not read them", e.message);
    return;
  }
  if (!list.length) { toast("nothing to forget", "no conversations here"); return; }

  const pick = await askUser({
    title: "forget which conversation?",
    body: "The transcript is deleted. Anything still running is untouched, and " +
      "a card pointing at it starts fresh next time instead.",
    value: (list.find(s => !s.current) || list[0]).id,
    choices: list.map(s => ({
      value: s.id,
      label: `${s.title}  ·  ${firstSeen(s.at)}  ·  ${bytes(s.bytes)}` +
        (s.current ? "  ·  current" : "")
    })),
    buttons: [{ label: "cancel", value: null },
              { label: "forget it", value: true, style: "no" }]
  });
  if (pick === null) return;

  const gone = list.find(s => s.id === pick);
  // Named in the confirmation rather than shown as a uuid, because the id is
  // not what anybody recognises it by.
  if (!await confirmUser(`forget "${(gone && gone.title) || pick}"?`,
    "The transcript goes. This cannot be undone.", "forget it")) return;

  try {
    await api(`/v1/tasks/${id}/sessions/${encodeURIComponent(pick)}`, { method: "DELETE" });
  } catch (e) {
    toast("could not forget it", e.message);
    return;
  }
  toast("forgotten", (gone && gone.title) || pick);
}

// A resume is not over when the launch answers, because a big conversation takes several seconds to show anything. The
// card says so until then.
window.addEventListener("resume-opening", e => openingPaint(e.detail.id));

// The chip on the card or row. In the template, so a redraw keeps it.
function openingChip(t) {
  const o = openingState(t.id);
  if (!o) return "";
  return o.state === "slow"
    ? `<span class="chip warn opening slow" data-tip="${esc(o.why)}">${esc(o.why)}</span>`
    : `<span class="chip opening" data-tip="${esc(openingText + ". the terminal appears when the runner prints its first line")}"><span class="busy-spin" aria-hidden="true"></span>${openingText}</span>`;
}

// Redraws the chip in place and the pane's line, without waiting for a refresh.
function openingPaint(id) {
  const key = bareId(id);
  document.querySelectorAll(".card[data-id], .stackrow[data-id]").forEach(el => {
    if (bareId(el.dataset.id) !== key) return;
    const chips = el.querySelector(".chips");
    if (!chips) return;
    const old = chips.querySelector(".opening");
    if (old) old.remove();
    const t = (typeof lastTasks !== "undefined" ? lastTasks : []).find(x => bareId(x.id) === key) || { id };
    chips.insertAdjacentHTML("afterbegin", openingChip(t));
  });
  if (typeof termTask !== "undefined" && termTask && bareId(termTask.id) === key) {
    termWait(openingSay(key));
    const box = document.getElementById("t-wait");
    if (box) box.classList.toggle("slow", !!(openingState(key) && openingState(key).state === "slow"));
  }
}

// The "already opening" toast, kept so the opening ending in a reason, or in output, takes it down rather than leaving
// it up over the answer. Called from openingSlow and openingEnd in js/resume-opening.js.
let openingToast = null;
function openingToastGone() {
  if (openingToast && openingToast.dismiss) openingToast.dismiss();
  openingToast = null;
}

// A second resume while the first is opening. Says so rather than launching.
function openingPoint(id) {
  const key = bareId(id);
  document.querySelectorAll(`.card[data-id], .stackrow[data-id]`).forEach(el => {
    if (bareId(el.dataset.id) !== key) return;
    const chip = el.querySelector(".opening");
    if (!chip) return;
    chip.classList.remove("nudge");
    void chip.offsetWidth;
    chip.classList.add("nudge");
  });
  openingToast = toast("already opening", "this conversation is on its way. it appears here when it has output");
}

// One at a time per card, so a second resume while the first is starting is
// refused here. See oneAtATime in js/core.js.
function resumeNow(id, t, where, pick, full, fail) {
  const o = openingState(id);
  if (o && o.state === "opening") { openingPoint(id); return undefined; }
  return oneAtATime("launch:" + bareId(id), () => resumeStart(id, t, where, pick, full, fail));
}

async function resumeStart(id, t, where, pick, full, fail) {
  // Which conversation, when the directory has more than one. Returns the card's own resume id when there is nothing to
  // choose between, and null when cancelled. Skipped when the caller already knows.
  const resume = pick ? pick : await pickSession(id, t);
  if (resume === null) return;

  // /v1/launch refuses a paused card, so it comes back first.
  // The daemon starts the runner on that move, so a resume it reports is done and a launch on top would be refused.
  if (t.status === "paused") {
    const moved = await patchTask(id, { status: "running" });
    if (!moved) return;
    if (moved.resumed) { refresh(); return; }
  }
  openingStart(id);
  const start = (withResume) => api("/v1/launch", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify(resumeLaunchBody(id, t, withResume, full))
  });

  let task;
  try {
    task = await start(resume);
  } catch (e) {
    // A refused resume offers the ways out: the daemon knows which card is holding the conversation.
    const busy = e.body && e.body.kind === "resume-busy" ? e.body : null;
    if (!busy && fail) { openingEnd(id); fail(e.message); return; }
    if (!busy) {
      openingSlow(id, resumeFailText(e));
      tellText("could not start it", e.message);
      return;
    }
    // The conversation id is the thing the operator would search for and the
    // one thing the old dialog never showed.
    const pick = await askUser({
      title: "already open somewhere else",
      bodyText: e.message + "\n\nconversation " + (busy.resume || "unknown"),
      buttons: [
        { label: "cancel", value: null },
        { label: "attach to " + (busy.holder_title || "it"), value: "attach" },
        { label: "start fresh here", value: "fresh", style: "go" }
      ]
    });
    if (pick === "attach") { openingEnd(id); attachTask(busy.holder_id); return; }
    if (pick !== "fresh") { openingEnd(id); return; }
    // The guard allows two runners in one directory with separate transcripts.
    try {
      task = await start("");
    } catch (e2) {
      openingSlow(id, resumeFailText(e2));
      tellText("could not start it", e2.message);
      return;
    }
  }
  if (!task || !task.supervised) { openingEnd(id); refresh(); return; }
  // Before the pane opens on it, so a repaint from the cache in the moments before the daemon's own event lands
  // agrees that the card is supervised and leaves the pane up. See `cardLaunched` in js/cards.js.
  cardLaunched(task);
  if (where === "window") { popOutTask(task.id); openingEnd(id); return; }
  switchView("terms");
  openTerm(task);
  // openTerm cleared the pane's line, and the chip is already up.
  openingPaint(id);
}

// Whether a terminal window can be opened on the desktop, and the command for it. A machine setting, so it comes off
// `/v1/settings`. Empty means none is configured.
async function machineTerminal() {
  try {
    return ((await api("/v1/settings")).terminal_command || "").trim();
  } catch (e) {
    return "";
  }
}

// The board view the hub serves for this card's worktree at `<name>.localhost`, or null.
async function cardBoardView(t) {
  if (!t.worktree) return null;
  const norm = p => String(p || "").replace(/\\/g, "/").replace(/\/+$/, "").toLowerCase();
  try {
    const res = await fetch("/_hub/views", { cache: "no-store" });
    if (!res.ok) return null;
    const views = (await res.json()).views || [];
    return views.find(v => norm(v.dir) === norm(t.worktree)) || null;
  } catch (e) {
    return null;
  }
}

// Opens this card's directory in a terminal window on the machine the session runs on, which may not be the one holding
// the browser.
async function openDesktopTerminal(id) {
  try {
    await api(`/v1/tasks/${id}/open-terminal`, { method: "POST" });
  } catch (e) {
    toast("could not open a terminal", e.message);
    return;
  }
  toast("opening a terminal", "on the machine this card's directory is on");
}

function resumePausedItem(id, t) {
  const why = cannotResume(t);
  return {
    label: "resume",
    limited: !!why,
    tip: why
      ? "The card comes back and stops refusing its requests, but " +
        "nothing starts, so it lands in finished: " + why
      : "Starts the runner again from where the conversation left off.",
    act: () => resumePausedCard(id)
  };
}

// The flyout under "new agent here": one row per runner, each of which starts that runner in this card's directory on
// the click.
function newAgentSub(id, t) {
  // A session already here means a new card in the same directory. Nothing here means this card takes the runner.
  const onto = t.supervised ? null : id;
  // Only the runners on this card's machine, because `allHarnesses` is merged across every attached room.
  const mine = (allHarnesses || []).filter(h => (h.room || "") === (t.room || ""));
  const runnable = mine.filter(h => h.enabled && h.found && !isShellRunner(h));

  const sub = runnable.map(h => ({
    label: h.label || h.id,
    act: () => launchRunnerHere(h.id, t.worktree, onto, t.room)
  }));
  // Which machine these are on, only when there is more than one.
  if (t.room) sub.unshift({ quiet: "on " + t.room });
  // Only when no runner on that machine has a command that resolves. The form is still offered, because a runner is
  // configured there.
  if (!sub.length) {
    sub.push({ quiet: t.room
      ? `no runner on ${t.room} is ready`
      : "no runner on this machine is ready" });
  }
  sub.push({
    label: "fill in a form…",
    act: () => openLaunch(t.runner || null, "", t.worktree, onto, null, "here")
  });
  return sub;
}

// Whether a harness row is a bare shell. By its command and not its id, because an operator may rename the row or add
// another.
function isShellRunner(h) {
  const cmd = (h.cmd || "").toLowerCase();
  return h.id === "shell" ||
    ["pwsh", "powershell", "cmd", "bash", "sh", "zsh", "fish"].includes(cmd);
}

// Files this card into one of the operator's `custom` groups. Only shown when custom mode is on and there is a group to
// file it into. A group is a tag.
function groupItem(id, t, terms) {
  if (typeof groupingPrefs !== "function") return null;
  const p = groupingPrefs();
  if (p.mode !== "custom") return null;
  const groups = Array.isArray(p.groups) ? p.groups : [];
  if (!groups.length && !terms) return null;
  const mine = new Set(t.tags || []);
  const sub = groupMenuNames(groups).map(name => ({
    label: name,
    tag: groupIsNew(name, p.made) ? "new" : "",
    on: mine.has(name),
    act: () => {
      const next = new Set(mine);
      if (next.has(name)) next.delete(name); else next.add(name);
      patchTask(id, { tags: [...next] }).then(refresh);
    }
  }));
  // The last entry makes a group and files the card into it in one step. A name that is already a group only files
  // the card, so typing one twice never makes a duplicate. Esc, or cancel, makes nothing.
  if (terms) sub.push({ label: "create group...", act: () => createGroupFor(id, t) });
  return {
    label: "add to group",
    help: "Files this card into one of your named buckets. It is the same as " +
      "putting the group's tag on the card.",
    sub
  };
}

async function createGroupFor(id, t) {
  const raw = await askText("create a group",
    "The card goes into it as soon as it is made. A name that is already a group just files the card there.",
    "", "e.g. discourse");
  const name = groupNameOf(raw);
  if (raw === null || !name) return;
  const p = groupingPrefs();
  const groups = Array.isArray(p.groups) ? p.groups.slice() : [];
  const made = !groups.includes(name);
  if (made) {
    groups.push(name);
    setGrouping({ groups, made: Object.assign({}, p.made, { [name]: Date.now() }) });
  }
  const tags = t.tags || [];
  // patchTask toasts a failure and answers undefined. A group made for a card that never got in is taken back.
  if (!tags.includes(name) && await patchTask(id, { tags: tags.concat(name) }) === undefined && made) {
    const now = groupingPrefs(), stamps = Object.assign({}, now.made);
    delete stamps[name];
    setGrouping({ groups: (now.groups || []).filter(n => n !== name), made: stamps });
  }
  refresh();
}

// Takes this card out of a group. Its own entry, because pressing a ticked group in `add to group` is not an obvious
// way out.
function outOfGroupItem(id, t, terms) {
  if (typeof groupingPrefs !== "function") return null;
  const p = groupingPrefs();
  if (p.mode !== "custom") return null;
  const tags = t.tags || [];
  const inside = (Array.isArray(p.groups) ? p.groups : []).filter(n => tags.includes(n));
  if (!inside.length) return null;
  const out = name => () => patchTask(id, { tags: tags.filter(x => x !== name) }).then(refresh);
  const subOf = names => groupMenuNames(names).map(name => ({ label: name, tag: groupIsNew(name, p.made) ? "new" : "", act: out(name) }));
  const help = "Takes the group's tag off this card. Nothing else about the card changes.";
  if (terms) {
    return inside.length === 1
      ? { label: "remove from group", help, act: out(inside[0]) }
      : { label: "remove from group", help, sub: subOf(inside) };
  }
  if (inside.length === 1) return { label: "remove from " + inside[0], help, act: out(inside[0]) };
  return { label: "remove from group", help, sub: subOf(inside) };
}

async function cardMenu(e, id) {
  // With text selected this menu stands aside, on both buttons, so a sweep across a card can be copied.
  if (selectionTouches(e.target.closest(".card, .stackrow"))) return;
  e.preventDefault();
  e.stopPropagation();
  // Where "details" pops up: beside the card that was clicked, found now
  // because the board may redraw it while the menu is being built.
  const anchor = e.target.closest(".card, .stackrow");

  // A card on a machine that is not answering opens no menu, because the hub would refuse every entry. It says so once.
  const known = (typeof lastTasks !== "undefined" ? lastTasks : []).find(x => x.id === id);
  if (known && known.offline) {
    tellUser("that machine is not answering",
      `<p>The room <b>${esc(known.room || "")}</b> is offline, so nothing on this card can
        be opened or changed.</p>
      <p class="by">What is shown of it is what that machine last said. It all works again
        when the room is back, and nothing is queued up in the meantime.</p>`);
    return;
  }
  // The card, and whether this machine has a terminal command, read together so the menu opens once.
  const [t, termCmd] = await Promise.all([
    api(`/v1/tasks/${id}`),
    machineTerminal()
  ]);
  const view = await cardBoardView(t);
  // Read once and held, because the menu is drawn on a click and must not wait for a round trip.
  if (!allActions.length) await loadActions();
  await loadHarnesses();

  // A finished card has nothing to terminate, pause or put in auto mode, unless its runner outlived it.
  const over = ["done", "dead", "paused"].includes(t.status) && !t.supervised;

  // Ordered by what you came to do: look at it, get to its terminal, run something in its directory, then change what
  // it is.
  const autoOn = !!t.auto_approve || !!globalAuto;

  const items = [
    t.supervised ? { label: "attach", act: () => attachTask(id) } : null,
    t.supervised && flagOn("popout") ? { label: "pop out", icon: popIcon(), act: () => popOutTask(id) } : null,
    t.supervised ? { sep: true } : null,
    // The compact details: context now and the token totals. The same view a
    // one-second hover opens. See js/peek.js.
    {
      label: "details",
      act: () => openPeek(id, anchor && anchor.isConnected ? anchor
        : document.querySelector(`.card[data-id="${CSS.escape(id)}"], .stackrow[data-id="${CSS.escape(id)}"]`) ||
          { x: e.clientX, y: e.clientY }, "menu")
    },
    { label: "copy id", act: () => { if (navigator.clipboard) navigator.clipboard.writeText(id).catch(() => {}); toast(id, "id copied"); } },
    { sep: true },
    // Offered only when a shell is open. It holds a process and a working directory until the idle sweep.
    t.shell ? { label: "close its shell", act: () => closeShellFor(id) } : null,
    { sep: true },
    // Runs something in this card's directory. A session started outside atrium cannot be taken over, because a pty
    // cannot be adopted. See `docs/terminal/supervision-design.md`.
    t.worktree ? {
      label: "new agent here",
      help: t.supervised
        ? "One is already running here. This starts a SECOND runner in the same " +
          "directory, on its own card and its own conversation. Both will be " +
          "editing the same files."
        : "Starts a runner in this card's directory, onto this card. A fresh " +
          "conversation, not the old one.",
      sub: newAgentSub(id, t)
    } : null,
    // Only when it can resume: the session is over and its directory is still on disk.
    t.worktree && canResume(t) && !cannotResume(t) ? {
      // A parked or paused card has a plain resume of its own further down, and no two rows in a menu share a label.
      label: t.parked_at || t.status === "paused" ? "resume another conversation" : "resume",
      help: "Starts a runner in this card's directory and picks the " +
        "conversation back up where it stopped. It opens where this card was " +
        "last open, so there is nothing to answer.",
      sub: resumeEntries(id, t)
    } : null,
    t.worktree ? {
      label: "forget a conversation…",
      help: "A directory collects transcripts, most of them two exchanges and " +
        "an exit. Deleting one only removes the transcript.",
      act: () => forgetSessions(id, t)
    } : null,
    // The reduced transcript, to read later. `saveSession` lives with the file download it works like.
    t.worktree ? {
      label: "save a conversation…",
      help: "Writes one to a file: what you and the agent said as markdown, " +
        "or the whole transcript exactly as the runner wrote it.",
      act: () => saveSession(id, t)
    } : null,
    // A real terminal window on the desktop. `wt.exe` returns at once, so atrium does not supervise it. Offered only
    // when a command is configured and the card has a directory.
    t.worktree && termCmd ? {
      label: "open in a terminal window",
      help: "Runs " + termCmd + " with this card's directory. The window opens " +
        "on the machine atrium is on, which is the machine holding these files, " +
        "not the one showing this board. atrium does not watch it.",
      act: () => openDesktopTerminal(id)
    } : null,
    // This worktree's own copy of the board, in a new tab, when the hub serves one.
    view ? {
      label: "open its board view",
      help: "The board as this card's worktree has it, at " + view.url + ". Same " +
        "cards and data as this board; only the page differs, and it reloads when " +
        "a file in that worktree changes.",
      act: () => window.open(view.url, "_blank", "noopener")
    } : null,
    { sep: true },
    actionItems(t),
    shareItem(t),
    { sep: true },
    // Where the card goes, and where it sits.
    moveItem(id, t),
    nudgeItems(id, t),
    groupItem(id, t),
    outOfGroupItem(id, t),
    { label: t.pinned ? "unpin" : "pin to the top", act: () => togglePin(id, !t.pinned) },
    // A toggle, drawn as the state it is in.
    over ? null : globalAuto ? {
      label: "auto mode", on: true, limited: true,
      help: "The board-wide switch is approving everything, including this " +
        "card, so this card's own switch has nothing to decide. Turn the " +
        "board-wide one off in the header first.",
      act: () => toast("already approving everything",
        "the board-wide switch covers this card. turn it off in the header first")
    } : {
      label: "auto mode",
      on: !!t.auto_approve,
      help: t.auto_approve
        ? "Approving without asking. Everything is still recorded."
        : "Approve this card's requests without asking. A standing never rule " +
          "and a paused card still win.",
      act: () => patchTask(id, { auto_approve: !t.auto_approve }).then(refresh)
    },
    // Pausing stops a runner, so it needs one atrium owns. Shown and dimmed with the reason where it cannot. Resuming
    // is never dimmed.
    t.status === "paused" ? resumePausedItem(id, t)
      : t.parked_at && !t.supervised
        ? { label: "pause",
            help: "Marks this parked card paused, so the board shows it paused and not dormant.",
            act: () => oneAtATime("pause:" + id, () => patchTask(id, { status: "paused" }).then(refresh)) }
      : over ? null
        : t.supervised
          ? { label: "pause",
              help: "Stops its runner.",
              act: () => oneAtATime("pause:" + id, () => patchTask(id, { status: "paused" }).then(refresh)) }
          : { label: "pause",
              limited: true,
              tip: "Pausing stops the runner, and atrium can only stop one it " +
                "started. This session is running somewhere else.",
              act: () => toast("cannot pause",
                "atrium does not own this process, so it cannot stop it") },
    // Whether another session may type into this terminal. On by default.
    t.supervised ? {
      label: "peers may type here", on: t.peer_typing !== false,
      help: "Another session's message goes into this terminal when nobody is " +
        "typing in it, marked with who it came from. A part-written line is " +
        "never interrupted, and with this off everything is queued instead.",
      act: () => patchTask(id, { peer_typing: t.peer_typing === false }).then(refresh)
    } : null,
    // A parked card has no process. Resume starts it on the conversation it had.
    t.parked_at ? {
      label: "resume",
      help: "This card was parked after sitting idle, so nothing is running. " +
        "Starting it again resumes the same conversation, and its prompt cache " +
        "is probably cold, so the first turn runs on a full context.",
      act: () => resumeParked(id)
    } : null,
    // The same conversation in a fresh process. Dimmed with the reason where atrium does not own the terminal, because
    // it types the exit keys.
    !over && !t.parked_at && t.supervised ? {
      label: "restart",
      help: (isLeanCard(t) ? "Comes back lean. " : "") + "Types the runner's exit keys (claude: ctrl-d twice), waits for it to leave, then starts it again " +
        "on this card, resuming the same conversation with the same model, effort, arguments and settings. " +
        "A runner that will not leave is left running and the card says so. For a fresh conversation use " +
        "handoff / clear context.",
      act: () => restartCard(id)
    } : null,
    // Cycles the context: the room has it write HANDOFF.<name>.md, clears it, and tells it to read the file back.
    // Ctrl+Alt+N does the same, but some layouts send Ctrl+Alt for AltGr.
    t.supervised && !over ? {
      label: "handoff / clear context",
      help: "Has the session commit or stash and write a HANDOFF.<name>.md, clears its context and tells it to " +
        "read the file and continue, the same as Ctrl+Alt+N in its terminal.",
      act: () => newContext(id)
    } : null,
    // The cache keep-alive for this card. Only on a Claude card, which is the
    // only kind with a switch. See js/keepalive.js.
    typeof walkMenuItem === "function" ? walkMenuItem(t) : null,
    typeof keepaliveMenuItem === "function" ? keepaliveMenuItem(t, refresh) : null,
    typeof coldHandoffMenuItem === "function" ? coldHandoffMenuItem(t, refresh) : null,
    typeof roomMoveMenuItem === "function" ? roomMoveMenuItem(t) : null,
    // A PR's walker can be moved, with the review, to another room. See prMove in js/pulls.js.
    typeof walkPrOf === "function" && walkPrOf(id) && prMoveOffered() ? {
      label: "move to another room",
      help: "Moves this PR's review to another room and starts a new card there on the PR's worktree, set as " +
        "its reviewer. This card is left where it is.",
      act: () => prMoveAsk(e, walkPrOf(id), t)
    } : null,
    // The name to mention this card by. See js/alias.js.
    typeof aliasMenuItem === "function" ? aliasMenuItem(t) : null,
    typeof parentMenuItem === "function" ? parentMenuItem(t) : null,
    // Marks a question as answered in the terminal, which atrium cannot see.
    (t.asks_open || 0) ? {
      label: t.asks_open === 1 ? "dismiss the question" : `dismiss ${t.asks_open} questions`,
      help: "Says nothing to the session. Takes the outstanding questions off this card without sending it " +
        "anything. For the ones you already answered by typing in its terminal, " +
        "which atrium cannot see.",
      act: () => dismissAsks(id)
    } : null,
    { sep: true },
    // Everything about what this card is, in one dialog.
    { label: "settings…", act: () => openTask(id) },
    { sep: true },
    // The work on its link is over: frees the worktree, branch, refs and review it holds. See closeCardAsk in
    // js/sharing.js.
    typeof isLinkCard === "function" && (isLinkCard(t) || t.disk_bytes) ? {
      label: "close…",
      help: "Stops the session, archives the review (its findings stay) and removes the worktree, its " +
        "branch and the fetched PR ref. A worktree with work nowhere else is asked about first: keep, stash or " +
        "delete. The card goes to done.",
      act: () => closeCardAsk(id, t)
    } : null,
    t.pid > 0 && !over
      ? { label: "terminate", danger: true, act: () => killById(id) } : null,
    // Deletes the card. Last, and marked dangerous.
    { label: "forget this session…", danger: true, act: () => deleteCard(id, t) }
  ];
  showMenu(e, items);
}

