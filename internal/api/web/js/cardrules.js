// The pure rules for ordering, grouping and filtering cards, loaded by the board and by the phone page so there is one copy.
// No DOM and no other script is needed, so the order this loads in only matters to what calls it.

// Defaults, shown in the settings dialog as the starting point and used when nothing has been written.
const DEFAULT_GROUP_BY = `// Return the group name for a card, or "" for no group.
// The whole task is available: worktree, runner, status, title, why, pid.
const path = (task.worktree || "").replace(/\\\\/g, "/");
if (!path) return "";

// .../<forge>/<org>/<repo>/... -> "org/repo"
const forge = path.match(/\\/(?:github|gitlab|bitbucket)[^/]*\\/([^/]+)\\/([^/]+)/i);
if (forge) return forge[1] + "/" + forge[2];

// A card home is <root>/cards/<slug>/work: its project is its clone origin's org/repo, or none.
if (/\\/cards\\/[^/]+\\/work$/.test(path)) return task.org && task.repo ? task.org + "/" + task.repo : "";

// Otherwise the last two segments, which is usually parent/leaf.
const parts = path.split("/").filter(Boolean);
if (parts.length >= 2) return parts.slice(-2).join("/");
return parts[0] || "";`;

// A FORGE'S SHORT LABEL AND ITS HOST NAME ARE ONE HOST, and the short label is the canonical form (the hub's git paths and
// hubrepos.js already say `github`). A checkout kept under `.../github.com/org/repo` and one under `.../github/org/repo` are the
// same forge, so they group, filter and colour as one. Twin of store.ForgeLabel in Go: the two lists have to agree.
// Only the heading changes. A URL to the forge still says github.com.
const FORGE_HOST_LABELS = { "github.com": "github", "bitbucket.org": "bitbucket", "gitlab.com": "gitlab" };
function forgeHostLabel(h) {
  const s = String(h == null ? "" : h);
  return FORGE_HOST_LABELS[s.toLowerCase()] || s;
}

// A git remote URL as {host, org, repo}, or null. A hub remote `.../git/hub/<host>/<owner>/<repo>` names the forge after
// `git/hub`, because a card home has only that remote. A local path is a repo with no host or owner.
function originParts(url) {
  const s = String(url == null ? "" : url).trim().replace(/\\/g, "/");
  if (!s) return null;
  let host = "";
  let path = s;
  const scheme = s.match(/^([a-z][a-z0-9+.-]*):\/\/(?:[^@/]*@)?([^/:]*)(?::\d+)?(\/.*)?$/i);
  // A one-letter host before the colon is a Windows drive, not a remote.
  const scp = !scheme && s.match(/^(?:[^@/]+@)?([^/:]{2,}):(.*)$/);
  if (scheme && scheme[1].toLowerCase() !== "file") {
    host = scheme[2];
    path = scheme[3] || "";
  } else if (scheme) {
    path = scheme[3] || "";
  } else if (scp) {
    host = scp[1];
    path = scp[2];
  }
  let segs = path.replace(/\/+$/, "").replace(/\.git$/i, "").split("/").filter(Boolean);
  const hub = segs.findIndex((x, i) => x === "git" && segs[i + 1] === "hub");
  if (host && hub >= 0 && segs.length >= hub + 5) {
    host = segs[hub + 2];
    segs = segs.slice(hub + 3);
  }
  if (!segs.length) return null;
  const repo = segs[segs.length - 1];
  if (!host) return { host: "", org: "", repo };
  return { host: forgeHostLabel(host).toLowerCase(), org: segs.slice(0, -1).join("/"), repo };
}

const DEFAULT_GROUP_ORDER = `// Sort two group names. Return <0, 0, or >0.
// Alphabetical, with anything ungrouped last.
if (!a) return 1;
if (!b) return -1;
return a.localeCompare(b);`;

// THE NAMED RULES, one per entry in the settings dialog's "group by" picker. Plain code, never a stored expression: the board
// stores only the NAME the operator picked. Each takes a task and returns the group name, "" for no group. `project` is the
// default rule above and `repo` is the repo alone, without the org.
const GROUP_RULES = {
  repo: t => {
    const parts = String(t.worktree || "").replace(/\\/g, "/").split("/").filter(Boolean);
    const at = parts.findIndex(x => /^(github|gitlab|bitbucket)/i.test(x));
    return at >= 0 && parts[at + 2] ? parts[at + 2] : (parts[parts.length - 1] || "");
  },
  room: t => String(t.room || ""),
  status: t => String(t.status || ""),
  runner: t => String(t.runner || ""),
  // The part of a tag before its first colon (`origin:agent` is `origin`). A card lands under each prefix it carries.
  prefix: t => [...new Set((t.tags || []).filter(x => String(x).includes(":")).map(x => String(x).split(":")[0]))]
};

// The labels the picker shows, in order. `code` is the operator's own expression.
const GROUP_CHOICES = [
  ["project", "project", "org/repo read from the worktree path"],
  ["repo", "repo", "the repo name alone, without the org"],
  ["room", "room", "the room the card runs on"],
  ["status", "status", "working, waiting, and so on"],
  ["runner", "runner", "which agent runs the card"],
  ["prefix", "tag prefix", "the part of a tag before its colon, so origin:agent files under origin"],
  ["tag", "tag", "every tag on the card, a card with several appears under each"],
  ["custom", "your groups", "the named buckets you made with the + button"],
  ["recency", "age", "1h, 4h, today, yesterday, this week, this month, dormant"],
  ["code", "your own code", "a JavaScript rule you type"]
];

// The ways to order the groups, `code` being the comparator you type.
const GROUP_ORDERS = [
  ["name", "name", "alphabetical, anything ungrouped last"],
  ["recent", "most recent activity", "the group holding the card that did something most recently first"],
  ["count", "card count", "the biggest group first"],
  ["code", "your own code", "a JavaScript comparator you type"]
];

// A comparator over group names for a named order, given each group's cards. Ties and ungrouped fall back to the name.
function groupOrderCmp(order, cardsOf) {
  const byName = (a, b) => !a ? 1 : !b ? -1 : a.localeCompare(b);
  if (order === "count") return (a, b) => (cardsOf(b).length - cardsOf(a).length) || byName(a, b);
  if (order === "recent") {
    const now = Date.now();
    const age = n => Math.min(Infinity, ...cardsOf(n).map(t => cardIdleSeconds(t, now)));
    return (a, b) => {
      const x = age(a), y = age(b);
      return x === y ? byName(a, b) : x - y;
    };
  }
  return byName;
}

// THE GROUP SUBMENUS ("add to group", "remove from group") list names A to Z, whatever order the view keeps them in,
// and a group made in the last ten minutes wears a "new" tag. A group is only a name in the browser's `groups` list, so
// when it was made is kept beside it in `made`, a name to epoch milliseconds. A group with no entry there (made before
// this was recorded, or typed into the settings by hand) is not new.
const GROUP_NEW_MS = 10 * 60 * 1000;
function groupMenuNames(names) {
  return (names || []).slice().sort((a, b) => a.localeCompare(b));
}
function groupIsNew(name, made, now) {
  const at = made && made[name];
  return typeof at === "number" && (now === undefined ? Date.now() : now) - at < GROUP_NEW_MS;
}
// A TAG A PERSON PICKED, as opposed to the machine's: `atrium:*`, `origin:*`, `dept:*`, `link:*`, `pr:*`, `pull-request` and model names.
const MACHINE_TAG = /^(atrium:|origin:|dept:|link:|pr:|claude-)|^(pull-request|sonnet|opus|haiku)$/;
function isPickedTag(tag) { return !MACHINE_TAG.test(String(tag).trim().toLowerCase()); }
// The group name a person typed, as the tag it becomes: trimmed and lower case.
function groupNameOf(raw) { return String(raw || "").trim().toLowerCase(); }

// A group a person can pick: no colon (those are system tags) and not the pull-request tag.
function isPickableGroup(g) {
  const s = String(g);
  return !s.includes(":") && s !== "pull-request";
}

// A DOER IS AN AGENT-LAUNCHED SESSION, see the note in js/terminal-list.js. Matched exactly as the daemon's `hasOriginTag` does.
const DOER_TAG = "origin:agent";
function isDoer(t) {
  return !!(t && Array.isArray(t.tags) &&
    t.tags.some(x => String(x).trim().toLowerCase() === DOER_TAG));
}

// A SUBAGENT IS A WORKER, the card the launch cap counts: tagged `atrium:subagent` (SubagentTag). A resident an agent launched
// (a director, the orchestrator) has `origin:agent` and not this, so it is a doer and not a subagent. The quiet rule and the
// terminals "subagents" hide toggle both key on this one tag, so "subagent" means one thing on the board.
const SUBAGENT_TAG = "atrium:subagent";
function isSubagent(t) {
  return !!(t && Array.isArray(t.tags) &&
    t.tags.some(x => String(x).trim().toLowerCase() === SUBAGENT_TAG));
}

// AN INTERVIEW IS NEVER NESTED. A card tagged `atrium:interview` shows in its own tag group, a top row, whoever launched it:
// the human has to find it, and a fold under its launcher hid it. THE ONE RULE every list that nests a card under the card
// that launched it asks (terminals `termNest`, stack and board `subagentRollup`).
const INTERVIEW_TAG = "atrium:interview";
function isInterview(t) {
  return !!(t && Array.isArray(t.tags) &&
    t.tags.some(x => String(x).trim().toLowerCase() === INTERVIEW_TAG));
}
// A MINION IS THE THROWAWAY SESSION AN ITEM GETS, tagged `atrium:minion` by the orchestrator's launch (no Go stamps it). It wins
// over `atrium:director`, which its launch also carries, and an item worker without this tag is not one. Matched exactly.
const MINION_TAG = "atrium:minion";
function isMinion(t) {
  return !!(t && Array.isArray(t.tags) &&
    t.tags.some(x => String(x).trim().toLowerCase() === MINION_TAG));
}
// The debug toggle that shows hidden minions. Nothing registers one yet, so they are hidden.
let minionShownFn = null;
function setMinionShown(fn) { minionShownFn = typeof fn === "function" ? fn : null; }
function minionShown() { return !!(minionShownFn && minionShownFn()); }
// Files a done report left uncommitted. Only while the card is done, so a card that works again drops it.
function cardLeftover(t) { return t && t.status === "done" ? Number(t.report_dirty) || 0 : 0; }
// A launched card's leftovers are its launcher's to handle, so the human is not asked.
function cardLeftoverIsHumans(t) { return cardLeftover(t) > 0 && !(t.spawned_by_id || t.spawned_by); }
// A card HAS SOMETHING FOR THE HUMAN: waiting on them, an open question, a permission, or stuck. Not one whose room is silent.
function cardNeedsYou(t) {
  if (!t || t.offline) return false;
  return cardWaiting(t) || cardHasOpenQuestion(t) || t.status === "needs-permission" ||
    (typeof isStuck === "function" && isStuck(t));
}
// ONE ANSWER TO "IS THIS CARD LEFT OUT OF EVERY LIST RIGHT NOW". A view filter only: the card list still holds it, so counts
// and alerts see it. A minion that needs you, or is the attached one, is not hidden.
function cardHidden(t) {
  if (!isMinion(t) || minionShown() || cardNeedsYou(t)) return false;
  return !(typeof termTask !== "undefined" && termTask && termTask.id === t.id);
}
// A director, or a card launched with top_level, stays a top row. Any other card nests under its launcher, tagged or not: a
// CLI launch and a re-parent add no tag.
const DIRECTOR_TAG = "atrium:director";
const TOP_LEVEL_TAG = "atrium:top-level";
function nestsUnderLauncher(t) {
  const has = tag => !!(t && Array.isArray(t.tags) && t.tags.some(x => String(x).trim().toLowerCase() === tag));
  return !!t && (isSubagent(t) || !has(DIRECTOR_TAG)) && !isInterview(t) && !has(TOP_LEVEL_TAG);
}

// The bare card id, with any `room~` tag stripped. Here rather than in js/notify.js because the phone page nests by it
// too. Mirrors the hub's splitTag in internal/link/rooms.go: the aggregate view tags ids as `room~id` only
// while MORE THAN ONE room is attached, so one card is `room~id` with two rooms
// and bare with one. A room dropping (2 -> 1) flips every id at once, and a
// diff on the raw id reads that as every card arriving. Diffing on the bare id
// keeps a card's identity across the flip. Card ids are uuids and carry no `~`
// of their own, so the first `~` is the tag join.
function bareId(id) {
  const s = String(id);
  const i = s.indexOf("~");
  return i > 0 ? s.slice(i + 1) : s;
}

// The room a card lives in, read off the tag the hub writes on its id. The other
// half of `bareId`: the aggregate view addresses a card as `room~id` while MORE
// THAN ONE room is attached and serves it bare with one (see the hub's tagFor /
// splitTag in internal/link/rooms.go), so the tag is present EXACTLY when there
// is more than one room and telling them apart matters. Answers "" for a bare id,
// which is one room attached or scoped mode, and the badge that reads this then
// draws nothing on its own. The tag is the room name, not an id.
function roomOf(id) {
  const s = String(id);
  const i = s.indexOf("~");
  return i > 0 ? s.slice(0, i) : "";
}

// THE CARD THAT LAUNCHED `t`, from `cards`, or null. Every list that nests a child under its launcher asks this one
// function (terminals `termNest`, stack and board `subagentRollup`, reveal, the usage groups), so a child on another room
// nests exactly like a same-room one. A launcher on the same room is named by `spawned_by_id`, matched on the bare id.
// One on ANOTHER room is only known by its handle, `spawned_by` = "name@room" (the hub qualifies it), so that is read as
// the launcher's wire name (or alias) on the card whose id is tagged `room~`. A bare `spawned_by` is a launcher on the child's
// own room, which the room did not resolve to an id. `byBare` is an optional prebuilt
// bare-id index, so a list does not rescan itself for every child.
function launcherOf(t, cards, byBare) {
  if (!t) return null;
  let p = null;
  if (t.spawned_by_id) {
    const want = bareId(t.spawned_by_id);
    p = byBare ? byBare.get(want) : (cards || []).find(x => bareId(x.id) === want);
  }
  if (!p && t.spawned_by) {
    const at = String(t.spawned_by).lastIndexOf("@");
    const name = at > 0 ? t.spawned_by.slice(0, at) : String(t.spawned_by);
    const room = at > 0 ? t.spawned_by.slice(at + 1) : roomOf(t.id);
    if (name && (room || at <= 0)) {
      const local = s => { const i = String(s).lastIndexOf("/"); return i >= 0 ? String(s).slice(i + 1) : String(s); };
      p = (cards || []).find(x => x !== t && roomOf(x.id) === room &&
        (x.wire_name === name || (x.wire_name && local(x.wire_name) === local(name)) || (x.alias && x.alias === name)));
    }
  }
  return p && p !== t ? p : null;
}

// SPAWNED CARDS FILE UNDER THEIR PARENT, whatever the sort or the grouping. A card that nests under its launcher
// (`nestsUnderLauncher`) whose launcher is in the list is drawn inside the launcher's row, so it cannot sit beside it under
// the same name. Done on the sorted list before grouping, so every group mode sees only the top rows and the kids keep the
// sort's order. A pinned card stays a row of its own because pinning is a deliberate placement. A child whose parent is
// not in the list, or whose lineage loops, stays a normal row. The desktop terminal list (`termNest`) and the phone list
// both nest with this, so a card nests the same on each.
function cardNest(list) {
  const byBare = new Map(list.map(t => [bareId(t.id), t]));
  const parentOf = t => {
    if (!nestsUnderLauncher(t) || t.pinned) return null;
    return launcherOf(t, list, byBare);
  };
  const kids = new Map();
  const nested = new Set();
  for (const t of list) {
    const p = parentOf(t);
    if (!p) continue;
    const seen = new Set([t]);
    let up = p;
    while (up && !seen.has(up)) { seen.add(up); up = parentOf(up); }
    if (up) continue;
    if (!kids.has(p.id)) kids.set(p.id, []);
    kids.get(p.id).push(t);
    nested.add(t.id);
  }
  return { kids, nested };
}

// A launcher and everything it launched sort as one unit, on the first place any card in the group holds in the sorted
// list. A pinned row keeps its own place, since its order is the one somebody dragged. By name nothing is fresher.
// `mode` is `cardSortMode`'s answer, `byAge` whether the list is cut by age (no pinned bucket there).
function cardNestOrder(sorted, top, kids, mode, byAge) {
  if (mode !== "started" && mode !== "activity") return top;
  const at = new Map(sorted.map((t, i) => [t.id, i]));
  const lead = t => mode === "started" ? at.get(t.id) : (kids.get(t.id) || []).reduce((n, k) => Math.min(n, lead(k)), at.get(t.id));
  const key = new Map(top.map(t => [t.id, t.pinned && !byAge ? at.get(t.id) : lead(t)]));
  return top.slice().sort((a, b) => key.get(a.id) - key.get(b.id));
}

// How many cards under this one, at any depth, satisfy `pred`. `kids` is `cardNest`'s map.
function cardKidsCount(id, pred, kids) {
  return (kids.get(id) || []).reduce((n, k) => n + (pred(k) ? 1 : 0) + cardKidsCount(k.id, pred, kids), 0);
}

// A PARENT'S FOLD lives in `atrium.folded` with the group folds, keyed by the bare id so a room-set change keeps it. It
// records what is NOT as it comes, and what it comes as is the subagents chip's say (`subsOn`): off, a parent comes folded
// and an entry means expanded; on, it comes expanded and an entry means folded.
function cardKidsKey(t) { return "kids:" + bareId(t.id); }
function cardFoldList() {
  try {
    const v = JSON.parse(localStorage.getItem("atrium.folded") || "[]");
    return Array.isArray(v) ? v : [];
  } catch (e) { return []; }
}
function cardKidsShut(t, subsOn) {
  const marked = cardFoldList().includes(cardKidsKey(t));
  return subsOn ? marked : !marked;
}
// Flips a parent's fold. `list` is the fold list to start from, so the board can pass its own migrated read of it.
function cardKidsToggle(id, list) {
  const key = cardKidsKey({ id });
  list = (list || cardFoldList()).slice();
  const i = list.indexOf(key);
  if (i >= 0) list.splice(i, 1); else list.push(key);
  try { localStorage.setItem("atrium.folded", JSON.stringify(list)); } catch (e) {}
}

// A CARD'S OPEN QUESTION, from the parsed list, an unparsed one, or a question put to the operator (asks_open).
function cardHasOpenQuestion(t) {
  const s = t && t.seen;
  const open = !!s && s.answered === false && ((Array.isArray(s.open_questions) && s.open_questions.length > 0) || !!s.questions_unparsed);
  return open || ((t && t.asks_open) || 0) > 0;
}

// GREY MEANS NOT RUNNING, AND NOTHING ELSE. A card with a live runner that is waiting for the operator is orange, whatever its
// origin tag says: an agent-launched interview is waiting on a person like any other. The one rule every surface shares
// (stack, terminals, phone, counts, bell) is `runnerGone`, and a card is grey exactly when it is over or its runner is gone.
//
// A runner is gone when the status still says it is alive (running, needs-input, needs-permission) and nothing vouches for it:
// atrium does not hold its terminal (`supervised`, api.go Supervised), it is not being launched (`starting`), and no process id
// was reported for the reaper to ask the OS about (`pid`, daemon/reaper.go only files a card dead whose pid is gone, and
// exempts a waiting card with no pid, because it is quiet and not necessarily gone). A joined terminal has a pid, so it is live.
// A running card with no pid is given the no-contact window before it counts as gone, since hooks may still be reaching it.
const NO_CONTACT_AFTER_SECONDS = 20 * 60;
const LIVE_STATUSES = ["running", "needs-input", "needs-permission"];
function runnerGone(t) {
  if (!t || !LIVE_STATUSES.includes(t.status)) return false;
  // `supervised` absent is unknown, not gone: the daemon always sends it, so only an explicit false counts.
  if (t.supervised !== false || t.starting || t.offline || t.pid > 0) return false;
  // A request in the queue has a hook on the other end, with or without a runner atrium holds.
  if (t.status === "needs-permission" && typeof permsLocal !== "undefined" && permsLocal.some(p => p.task_id === t.id)) {
    return false;
  }
  if (t.parked_at) return true;
  return t.status !== "running" || cardIdleAge(t) > NO_CONTACT_AFTER_SECONDS;
}
// PAUSED IS NOT DEAD. A DEAD card has no agent and cannot be revived. A PAUSED card has no agent running either, but it
// CAN be resumed: the operator paused it (status `paused`) or it sat idle and was parked (`parked_at`, no process). A
// paused card is never "ready": ready means a live runner is waiting on you.
function cardPaused(t) {
  if (!t || t.offline) return false;
  if (t.status === "paused") return true;
  return !!t.parked_at && !t.supervised;
}
// What a card's state is called, where the stored status would mislead: a parked card keeps the status it had, which
// reads "ready", and nothing is running to be ready.
function cardStatusLabel(t) {
  return cardPaused(t) ? "paused" : statusLabel(t && t.status);
}

// Waiting on the operator: a waiting status and a runner there to answer.
function cardWaiting(t) {
  return !!t && (t.status === "needs-input" || t.status === "needs-permission") && !runnerGone(t);
}

// A runner is up: being launched, or alive by its status with nothing saying it went.
function cardLive(t) {
  return !!t && (!!t.starting || (LIVE_STATUSES.includes(t.status) && !runnerGone(t)));
}
// A card whose live activity mark is old news: dead, or over with nothing supervised. The comment on why is in git history
// (it stood in js/core.js); the test is the runner rather than the column.
function staleActivity(t) {
  if (!t) return true;
  if (t.status === "dead") return true;
  if (t.supervised) return false;
  return t.status === "done";
}
// IS THIS SESSION WORKING RIGHT NOW: a live `activity.what` that is not idle, on a card that is not waiting on the operator,
// not paused, and whose activity is not stale. The board, the stack and the terminals all ask this one function.
function workingNow(t) {
  const a = t && t.activity;
  return !!(a && a.what && a.what !== "idle" && !a.looks_idle &&
    !cardWaiting(t) && t.status !== "paused" && !staleActivity(t));
}
// ONE WORD FOR HOW A CARD IS DRAWN, EVERYWHERE. Grey is "off" and nothing else.
//   unreachable  its room is not answering, so nothing says it stopped
//   waiting      a live runner is waiting on the operator, whoever launched it
//   working      a live runner is mid-turn
//   live         a live runner that is neither
//   off          no runner: gone, parked, paused, done, dead, an inbox card
function cardState(t) {
  if (!t) return "off";
  if (t.offline) return "unreachable";
  if (cardWaiting(t)) return "waiting";
  if (cardLive(t)) return workingNow(t) ? "working" : "live";
  return "off";
}

// WHICH BOARD COLUMN A CARD IS IN. The board's columns follow the state, not the stored
// status: `needs you` holds a live runner waiting on the operator, `working` a live runner doing or ready to do something,
// and `done` every card with no agent running (finished, dead, runner gone, parked, paused). A ready card whose runner is
// gone is done, never needs you. The inbox is the stored status `backlog`. A card on a room that is not answering is
// `unreachable`, which says nothing about its runner, so it is filed by the status it last had.
function boardColumnOf(t) {
  if (!t || t.status === "backlog") return "backlog";
  const s = cardState(t);
  if (s === "waiting") return "needs-you";
  if (s === "working" || s === "live") return "working";
  if (s === "unreachable") {
    return t.status === "needs-input" || t.status === "needs-permission" ? "needs-you" : t.status === "running" ? "working" : "done";
  }
  return "done";
}

// The project rule as a callable, compiled from the same source the settings dialog shows and cached.
let cardProjectRule;
function cardProjectOf(task) {
  if (cardProjectRule === undefined) {
    try { cardProjectRule = new Function("task", DEFAULT_GROUP_BY); } catch (e) { cardProjectRule = null; }
  }
  if (!cardProjectRule) return "";
  try { return String(cardProjectRule(task) ?? ""); } catch (e) { return ""; }
}

// Seconds since the card last did anything, as of `now`. `last_activity_at` is a fact about the card and is preferred.
// `idle_seconds` is a count taken when the row was read, so rows read at different times (a list a minute old beside a row an
// event just replaced) cannot be compared by it. It is the fallback for a card with no stamp, and a card with neither is
// the quietest there is.
function cardIdleSeconds(t, now) {
  const at = Date.parse(t && t.last_activity_at);
  // Not clamped: a stamp a little ahead of this clock is still ordered ahead of one a little behind it.
  if (!isNaN(at)) return ((now == null ? Date.now() : now) - at) / 1000;
  if (t && typeof t.idle_seconds === "number") return t.idle_seconds;
  return Infinity;
}

// Seconds the card has been waiting for the operator, as of `now`. The daemon makes `wait_seconds` the same way it makes
// `idle_seconds` (time since a stamp, at the moment the row is serialised), so it goes stale the same way. `waiting_since` is the
// stamp and is preferred. A card that is not waiting has neither and reads 0.
function cardWaitSeconds(t, now) {
  const at = Date.parse(t && t.waiting_since);
  if (!isNaN(at)) return ((now == null ? Date.now() : now) - at) / 1000;
  return t && typeof t.wait_seconds === "number" ? t.wait_seconds : 0;
}

// A count of seconds for display: never negative, and 0 where there is nothing to count.
function cardSecs(x) { return isFinite(x) ? Math.max(0, x) : 0; }

// The idle age to show a person or to decide on: the same number the sort placed the card by, as a plain count of seconds
// that is never negative or infinite. A card with no stamp at all reads 0.
function cardIdleAge(t, now) { return cardSecs(cardIdleSeconds(t, now)); }

// Most recently active first, the board's "last active" sort and the phone page's. One `now` for both cards of a comparison,
// so two cards with the same stamp tie exactly and the caller's tie break decides.
function cardActivityCmp(a, b) {
  const now = Date.now(), x = cardIdleSeconds(a, now), y = cardIdleSeconds(b, now);
  return x === y ? 0 : x - y;
}

// Two group names in the default order, alphabetical with anything ungrouped last.
let cardGroupRule;
function cardGroupCmp(a, b) {
  if (cardGroupRule === undefined) {
    try { cardGroupRule = new Function("a", "b", DEFAULT_GROUP_ORDER); } catch (e) { cardGroupRule = null; }
  }
  return cardGroupRule ? cardGroupRule(a, b) : String(a).localeCompare(String(b));
}

// Break sorting ties by creation time, then id, so rows stay in the same
// order even when polls return them in a different sequence. Both the stack
// and terminal strip use this.
function cardTieBreak(a, b) {
  return (a.created_at || "").localeCompare(b.created_at || "") ||
    (a.id || "").localeCompare(b.id || "");
}

// ── THE TERMINAL LIST'S SORT AND GROUP, shared by the desktop strip (js/terminal-list.js, js/board.js) and the phone page
// (m/js/home.js). One implementation and one stored setting: `atrium.termSort` and the `terms` view of `atrium.grouping`.
// The settings live in the browser's localStorage, so a phone and a desktop share the keys and the format, and each
// browser keeps its own values.

const GROUPING_KEY = "atrium.grouping";
const GROUPING_DEFAULTS = { on: true, mode: "project", by: "", order: "", orderBy: "", picked: false, label: "title", hues: {}, groups: [], made: {} };
// A card with no tags still has to land somewhere when grouping by tag, and "" would sort it in with a group named "".
const UNTAGGED = "untagged";
const GROUP_VIEWS = ["board", "stack", "terms"];
const GROUP_VIEW_FIELDS = ["on", "mode", "by", "order", "orderBy", "picked", "label"];
function groupViewKey(view) { return GROUPING_KEY + "." + view; }

function readJSONKey(key) {
  try { return JSON.parse(localStorage.getItem(key) || "{}") || {}; } catch (e) { return {}; }
}

// A tab's grouping: the shared key (named groups, colours) under the tab's own view fields.
function cardGroupingPrefs(view) {
  const shared = readJSONKey(GROUPING_KEY);
  const own = readJSONKey(groupViewKey(view));
  const mine = {};
  GROUP_VIEW_FIELDS.forEach(f => { if (own[f] !== undefined) mine[f] = own[f]; });
  const out = Object.assign({}, GROUPING_DEFAULTS, shared, mine);
  if (out.mode === "window" || out.mode === "needs") out.mode = "project";
  return out;
}

// Writes a patch the way `setGrouping` always has: view fields to the tab's key, the rest to the shared key.
function cardWriteGrouping(patch, view) {
  const sharedPatch = {};
  const viewPatch = {};
  Object.keys(patch).forEach(k => (GROUP_VIEW_FIELDS.includes(k) ? viewPatch : sharedPatch)[k] = patch[k]);
  if (Object.keys(sharedPatch).length) {
    localStorage.setItem(GROUPING_KEY, JSON.stringify(Object.assign(readJSONKey(GROUPING_KEY), sharedPatch)));
  }
  if (Object.keys(viewPatch).length) {
    const now = cardGroupingPrefs(view);
    const next = {};
    GROUP_VIEW_FIELDS.forEach(f => { next[f] = now[f]; });
    localStorage.setItem(groupViewKey(view), JSON.stringify(Object.assign(next, viewPatch)));
  }
}

// ONE WORD FOR THE GROUP PILL ON SHOW: the mode, or "off".
function cardGroupModeOf(p) {
  return p.on ? (p.mode === "code" || (!p.picked && !!String(p.by || "").trim()) ? "code" : (p.mode || "project")) : "off";
}

// A group is its own tag plus the aliases set on it. A card matching two groups is drawn in each.
function groupMatches(p, name, tags) {
  const also = (p.aliases && p.aliases[name]) || [];
  return (tags || []).some(x => x === name || also.includes(x));
}

// The buckets, newest first. Dormant last.
const RECENCY_ORDER = ["1h", "4h", "today", "yesterday", "this week", "this month", "dormant"];

// The newest activity anywhere in a card's tree. A child row is drawn under its parent and never gets a group of its own.
function treeActivityAt(t) {
  let at = new Date(t.last_activity_at);
  for (const k of (typeof termKids !== "undefined" && termKids.get(t.id)) || []) {
    const kid = treeActivityAt(k);
    if (isNaN(at) || kid > at) at = kid;
  }
  return at;
}

// Which age bucket a card falls in. Calendar boundaries, not rolling windows, and the buckets nest so a card lands in one.
function recencyBucket(t) {
  const at = treeActivityAt(t);
  if (isNaN(at)) return "dormant";
  const now = Date.now();
  if (now - at <= 3600000) return "1h";
  if (now - at <= 4 * 3600000) return "4h";
  const startOfToday = new Date();
  startOfToday.setHours(0, 0, 0, 0);
  if (at >= startOfToday) return "today";
  const startOfYesterday = new Date(startOfToday);
  startOfYesterday.setDate(startOfYesterday.getDate() - 1);
  if (at >= startOfYesterday) return "yesterday";
  // Seven days back from the start of today, not the week containing Monday.
  const weekAgo = new Date(startOfToday);
  weekAgo.setDate(weekAgo.getDate() - 7);
  if (at >= weekAgo) return "this week";
  const monthAgo = new Date(startOfToday);
  monthAgo.setMonth(monthAgo.getMonth() - 1);
  if (at >= monthAgo) return "this month";
  return "dormant";
}

// The grouper for the modes that read nothing but the card and the saved prefs: a named rule, age, tag and your own
// groups. Null for project and for typed code, which the board compiles. `of` answers a LIST of group names.
function cardGrouperFor(p) {
  const code = p.mode === "code" || (!p.picked && !!String(p.by || "").trim());
  if (code) return null;
  if (GROUP_RULES[p.mode]) {
    const rule = GROUP_RULES[p.mode];
    return { many: p.mode === "prefix", of: t => { const r = rule(t); return Array.isArray(r) ? (r.length ? r : [""]) : [r]; },
      cmp: groupOrderCmp("name") };
  }
  if (p.mode === "recency") {
    return { of: t => [recencyBucket(t)], cmp: (a, b) => RECENCY_ORDER.indexOf(a) - RECENCY_ORDER.indexOf(b) };
  }
  if (p.mode === "tag") {
    return {
      many: true,
      of: t => (t.tags && t.tags.length ? t.tags : [UNTAGGED]),
      cmp: (a, b) => a === UNTAGGED ? 1 : b === UNTAGGED ? -1 : a.localeCompare(b)
    };
  }
  if (p.mode === "custom") {
    const groups = Array.isArray(p.groups) ? p.groups : [];
    const at = new Map(groups.map((n, i) => [n, i]));
    return {
      many: true,
      // Drawn even when empty: a group you just made has no cards yet.
      always: groups.slice(),
      // Held to the rank you set, not to the sort.
      handOrdered: true,
      of: t => {
        const mine = groups.filter(n => groupMatches(p, n, t.tags));
        return mine.length ? mine : [UNTAGGED];
      },
      cmp: (a, b) => a === UNTAGGED ? 1 : b === UNTAGGED ? -1 : (at.get(a) ?? 1e9) - (at.get(b) ?? 1e9)
    };
  }
  return null;
}

// The saved sort of the terminal list: "name", "activity" (the default) or "started".
function cardSortMode() {
  let v = null;
  try { v = localStorage.getItem("atrium.termSort"); } catch (e) { /* the default */ }
  return v === "started" ? "started" : v === "0" ? "name" : "activity";
}
function cardSortStore(mode) {
  localStorage.setItem("atrium.termSort", mode === "started" ? "started" : mode === "activity" ? "1" : "0");
}

// Sorts `tasks` in place: by `mode`, then the pinned bucket above it unless the list is cut by age (no pinned bucket there).
// `label` is the name a row leads with, for the name sort.
function cardListOrder(tasks, mode, byAge, label) {
  if (mode === "started") {
    // Instants, not strings: rooms stamp with different offsets, so the text order is not the time order.
    const began = t => Date.parse(t.created_at) || 0;
    tasks.sort((a, b) => began(b) - began(a) || (a.id || "").localeCompare(b.id || ""));
  } else if (mode === "activity") {
    // Working first, then the latest stamp as an instant, waiting only breaks a tie.
    const at = t => Date.parse(t.last_activity_at || t.created_at || "") || 0;
    tasks.sort((a, b) => {
      const act = (workingNow(b) ? 1 : 0) - (workingNow(a) ? 1 : 0);
      if (act) return act;
      const recent = at(b) - at(a);
      if (recent) return recent;
      const w = (cardWaiting(b) ? 1 : 0) - (cardWaiting(a) ? 1 : 0);
      return w || cardTieBreak(a, b);
    });
  } else {
    const named = t => String(t.display_title || "").trim() || (label ? label(t) : "") || "";
    tasks.sort((a, b) => named(a).localeCompare(named(b)) || cardTieBreak(a, b));
  }
  if (byAge) return tasks;
  // The pinned bucket keeps its dragged order (rank) above the sort, and two tied ranks fall through to it.
  tasks.sort((a, b) => (b.pinned ? 1 : 0) - (a.pinned ? 1 : 0) ||
    (a.pinned && b.pinned ? (a.rank || 0) - (b.rank || 0) : 0));
  return tasks;
}

// The cards cut into headings, as [{name, cards}] in the grouper's order. A card with several tags is under each. Null
// when grouping is off, so the caller draws one flat list. Project is the project the worktree path names.
function cardListSections(cards, p) {
  if (!p.on) return null;
  const g = cardGrouperFor(p) || { of: t => [cardProjectOf(t)], cmp: groupOrderCmp("name") };
  const by = new Map();
  for (const t of cards) {
    let names = [];
    try { names = g.of(t) || []; } catch (e) { names = []; }
    if (!names.length) names = [""];
    for (const n of names) {
      const key = String(n ?? "");
      if (!by.has(key)) by.set(key, []);
      by.get(key).push(t);
    }
  }
  for (const name of g.always || []) if (!by.has(name)) by.set(name, []);
  let cmp = g.cmp;
  const order = p.orderBy || "name";
  if (!g.handOrdered && p.mode !== "recency" && (order === "recent" || order === "count")) {
    cmp = groupOrderCmp(order, n => by.get(n) || []);
  }
  return [...by.keys()].sort((a, b) => { try { return cmp(a, b); } catch (e) { return a.localeCompare(b); } })
    .map(name => ({ name, cards: by.get(name) }));
}

// ── the terminal list's show chips, row kinds and cold test ──────────────────────────────────────────────────────────────
// Shared by the desktop terminal list (js/terminal-list.js) and the phone card list (m/js/home.js), so both list the same cards.
// The explanations of each rule are with the code that draws the desktop list.
function termNarrow() {
  return !!(window.matchMedia && window.matchMedia("(max-width: 900px)").matches);
}
function termDeviceKey(base) { return termNarrow() ? base + ".mobile" : base; }

const TERM_SHOW_KEY = "atrium.terms.show";
//   - `minions`: off, the throwaway sessions an item launched are left out of every list (`cardHidden`). On, they are
//     drawn like any session, with a `minion` chip. It is the debug toggle, and the board and stack read THIS key too,
//     so there is one switch and not three (`minionShown`, js/cardrules.js).
const TERM_CHIPS = ["paused", "dead", "subagents", "minions"];

function termShow() {
  try {
    const v = JSON.parse(localStorage.getItem(termDeviceKey(TERM_SHOW_KEY)) || "null");
    // `shelved` was this chip's old name, and a device may still hold it.
    if (Array.isArray(v)) return new Set(v.map(x => x === "shelved" ? "paused" : x).filter(x => TERM_CHIPS.includes(x)));
  } catch (e) {}
  return new Set();
}
function termSubsOn() { return termShow().has("subagents"); }

setMinionShown(() => termShow().has("minions"));

const termParking = new Map();
function termMarkParking(id) { termParking.set(id, Date.now() + 30000); }
function termParkingNow(t) { return !t.parked_at && (termParking.get(t.id) || 0) > Date.now(); }

function termRowKind(t) {
  if (t.status === "paused") return "paused";
  if (t.supervised || termJoined(t)) return "live";
  if (t.parked_at || termParkingNow(t)) return "paused";
  if (t.pinned) return "dead";
  return "";
}

const TERM_LIVE_STATUS = ["running", "needs-input", "needs-permission"];
function termCold(t) {
  if (t && t.supervised) return false;
  // A parked card keeps its status but its process is gone.
  if (t && t.parked_at) return true;
  return !(t && TERM_LIVE_STATUS.includes(t.status)) || runnerGone(t);
}

// The request a card is held on, drawn under its row so it is answered from where the card is seen.

function termJoined(t) { return !!t && !t.supervised && !termCold(t); }

function dormantOn(t) { return !!t.parked_at && flagOn("park"); }

function termKept(t, show) {
  if (typeof termTask === "undefined" || !termTask || t.id !== termTask.id) return false;
  const k = termRowKind(t);
  return (k === "paused" && !show.has("paused")) || (k === "dead" && !show.has("dead"));
}

function termListed(t, show) {
  if (cardHidden(t)) return false;
  const k = termRowKind(t);
  return k === "live" || dormantOn(t) || (k !== "" && (termKept(t, show) || (k === "paused" && show.has("paused")) ||
    (k === "dead" && show.has("dead"))));
}

function termEnded(t) {
  return !!t && !t.offline && !t.supervised && !t.pinned && !t.parked_at && !termParkingNow(t) &&
    (t.status === "done" || t.status === "dead");
}

// Where a session lives and what it is on, kept apart.
//
// `terminalLabel` joins these with a colon and the strip's tree used to take
// them apart again by splitting on the last one. That is fine until a field
// carries a colon of its own, and one did: a card launched from a shell had
// `main:desktop-edge-win` stored as its BRANCH, so the joined label was
// `github/openziti/desktop-edge-win:main:desktop-edge-win`, the split kept
// `desktop-edge-win:main` as a path segment, and the card got a heading of its
// own beside the repo it belongs to.
//
// Nothing here validates the branch, deliberately. A branch is whatever git
// says and atrium does not get to have opinions about it. What this fixes is
// the round trip: the two halves are handed over as two values, so no amount
// of punctuation in either can make the reader mistake one for the other.
function terminalParts(task) {
  if (!task) return { where: "", branch: "" };
  const label = terminalLabel(task);
  const branch = String(task.branch || "").trim();
  // The label falls back to `display_title` when there is no path to show, and
  // then there is no `where` to split off.
  if (!branch || !label.endsWith(":" + branch)) {
    return { where: "", branch: "", leaf: label };
  }
  return { where: label.slice(0, label.length - branch.length - 1), branch, leaf: branch };
}

// A card home is `<card root>/cards/<slug>-<6>/work`, a path that names no project.
function isCardHomePath(path) {
  return /\/cards\/[^/]+\/work$/.test(path);
}

function terminalLabel(task) {
  if (!task) return "";
  const path = String(task.worktree || "").replace(/\\/g, "/").replace(/\/+$/, "");
  const segs = path.split("/").filter(Boolean);
  // `display_repo` and not `repo`: the daemon resolves an override, then what
  // the launcher recorded, then a guess read off the path. A card launched
  // without a repo used to leave this empty, and with nothing to anchor on the
  // label fell back to the last three path segments. For a worktree kept below
  // its checkout that is three directories that mean nothing, which the strip
  // then drew as three nested headings holding one row.
  const repo = String(task.display_repo || task.repo || "").trim();
  const branch = String(task.branch || "").trim();

  // Last match, not first: a repo called `ziti` under `.../github/openziti/ziti`
  // would otherwise anchor on the org when the two share a name.
  let at = -1;
  for (let i = 0; i < segs.length; i++) {
    if (repo && segs[i] === repo) at = i;
  }

  let where = "";
  // A card home's repo can read as its own `work` folder, which would anchor on `cards/<slug>/work` and hide the card's name.
  if (at >= 0 && !isCardHomePath(path)) {
    where = segs.slice(Math.max(0, at - 2), at + 1).join("/");
  } else if (task.host && task.org && repo) {
    where = [task.host, task.org, repo].join("/");
  } else if (isCardHomePath(path)) {
    where = "";
  } else if (segs.length) {
    // No repo on the card. That happens for a worktree atrium has not been
    // able to ask git about, and for a directory that is not a checkout at
    // all.
    //
    // The last segment is dropped when it IS the branch, or the name appears
    // twice: `openziti/ziti/discourse-6036:discourse-6036` reads as two
    // different things and is one. Dropping it leaves the repo as the last
    // segment, which is what the branch should hang off.
    let tail = segs;
    if (branch && tail[tail.length - 1] === branch) tail = tail.slice(0, -1);
    // Never the drive letter, which is the same on every card and says
    // nothing.
    where = tail.slice(Math.max(1, tail.length - 3)).join("/");
  }

  // `github.com` and `github` are one host: the heading, the filters and the repo colours all read this label.
  if (where) {
    const w = where.split("/");
    w[0] = forgeHostLabel(w[0]);
    where = w.join("/");
  }

  if (where && branch) return where + ":" + branch;
  if (where) return where;
  return task.display_title || "";
}

// A STABLE colour per room, so sg4 and sgg are told apart at a glance rather than
// read letter by letter. Hashed from the name the same way `groupHue` colours a
// project group, then landed on a curated wheel of hues spread far enough apart
// that two rooms are always tellable, and offset from the group palette so a room
// chip does not echo the group heading beside it. A given room always gets the
// same hue and different rooms get different ones, with nothing configured. The
// chip renders it through `--rhue` and the skin decides the rest, so it stays
// legible on a paper board and a dark one alike (see `.chip.room` in cards.css).
// The palette lives inside the function so the strip's harness can lift it whole.
function roomHue(name) {
  const hues = [205, 150, 285, 25, 175, 320, 95, 250, 45, 190, 130, 350];
  const s = String(name || "");
  let h = 0;
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) % 2147483647;
  return hues[h % hues.length];
}

const EMPTY_GROUPS_KEY = "atrium.emptygroups";
function emptyGroupsOn(view) {
  try { return localStorage.getItem(EMPTY_GROUPS_KEY + "." + view) !== "off"; } catch (e) { return true; }
}

// Flips one show chip and stores the list. A parent's fold means the opposite on each side of the subagents chip, so the
// entries written under the other meaning are dropped and every parent starts the way the chip says. `folds` is the
// fold list to clean, which the board passes as its own migrated read of it.
function termShowFlip(id, folds) {
  const on = termShow();
  if (on.has(id)) on.delete(id); else on.add(id);
  try {
    if (on.size) localStorage.setItem(termDeviceKey(TERM_SHOW_KEY), JSON.stringify([...on]));
    else localStorage.removeItem(termDeviceKey(TERM_SHOW_KEY));
    if (id === "subagents") {
      localStorage.setItem("atrium.folded", JSON.stringify((folds || cardFoldList()).filter(k => !k.startsWith("kids:"))));
    }
  } catch (e) {}
}

function emptyGroupsFlip(view) {
  try {
    if (emptyGroupsOn(view)) localStorage.setItem(EMPTY_GROUPS_KEY + "." + view, "off");
    else localStorage.removeItem(EMPTY_GROUPS_KEY + "." + view);
  } catch (e) {}
}
