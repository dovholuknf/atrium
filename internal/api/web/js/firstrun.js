// First run: the connect panel, the getting-started checklist, launch in place, adopting a session and the harden
// wizard. Everything here reads the real API. boot.js stays last, so this file may only touch what is already loaded.
(function () {
  "use strict";
  const $ = id => document.getElementById(id);
  const help = tip => `<span class="help" tabindex="0" data-tip="${esc(tip)}">?</span>`;
  const K = {
    seen: "atrium.fr.seen", joined: "atrium.fr.joined", hidden: "atrium.fr.hidden", launched: "atrium.fr.launched",
    adopted: "atrium.fr.adopted", folder: "atrium.fr.folder", ctx: "atrium.fr.ctx", hardened: "atrium.fr.hardened", nudged: "atrium.fr.nudged", undo: "atrium.fr.undo",
  };
  const get = k => { try { return localStorage.getItem(k); } catch (e) { return null; } };
  const put = (k, v) => { try { if (v == null) localStorage.removeItem(k); else localStorage.setItem(k, v); } catch (e) {} };
  const board = () => typeof hubIsHub !== "undefined" && hubIsHub;
  const rooms = () => (typeof hubRooms === "undefined" ? [] : hubRooms);
  const cards = () => (typeof lastTasks === "undefined" || !tasksLoaded ? null : lastTasks);
  const slash = p => String(p || "").replace(/\\/g, "/").replace(/(.)\/+$/, "$1");
  const leaf = p => slash(p).split("/").filter(Boolean).pop() || p;
  const say = (t, b) => { try { toast(t, b); } catch (e) {} };

  let facts = null;
  async function loadFacts() {
    if (facts) return facts;
    try { facts = await api("/_hub/firstrun"); } catch (e) { facts = {}; }
    return facts;
  }
  const human = () => (facts && facts.user) || "you";

  // Folders worth offering: where cards have worked, and where Claude sessions already live on this machine.
  let folders = [];
  let found = [];
  async function loadFolders() {
    const out = [], seen = new Set();
    const add = (p, git) => { p = slash(p); if (p && !seen.has(p)) { seen.add(p); out.push({ path: p, git }); } };
    // Not a card's own checkout: copying that is never what is wanted, and it is not where the user's projects are. The
    // room's real card root, at a folder boundary, and ignoring case on a Windows path. The old names stand in when the
    // settings cannot be read. Only the chips are cut: `found` stays whole, for adopt.
    let root = "";
    try { root = slash((await api("/v1/settings")).card_root_now || ""); } catch (e) {}
    const cardOwn = p => {
      p = slash(p);
      const win = /^[a-z]:/i.test(p) || /^[a-z]:/i.test(root);
      const a = win ? p.toLowerCase() : p, r = win ? root.toLowerCase() : root;
      return (!!r && (a === r || a.startsWith(r + "/"))) || /\/(atrium-cards|cards\/[^/]+\/work)(\/|$)/.test(a);
    };
    try { ((await api("/v1/checkouts")).checkouts || []).filter(c => !cardOwn(c.root || c.path)).forEach(c => add(c.root || c.path, true)); } catch (e) {}
    try { found = (await api("/v1/sessions/found")).sessions || []; } catch (e) { found = []; }
    found.filter(s => !cardOwn(s.cwd)).forEach(s => add(s.cwd, null));
    folders = out;
    return out;
  }
  // The tooltip and the toasts live inside the top dialog while one is open (raiseToasts). A dialog repainted with
  // innerHTML would take them with it, and every ? on the board would go quiet until a reload. So they step out first.
  function keepHosts(d) {
    const desc = Object.getOwnPropertyDescriptor(Element.prototype, "innerHTML");
    Object.defineProperty(d, "innerHTML", { get() { return desc.get.call(this); }, set(v) {
      ["toasts", "tip"].map($).filter(h => h && this.contains(h)).forEach(h => document.body.appendChild(h));
      desc.set.call(this, v);
      if (this.open) raiseToasts();
    } });
    return d;
  }
  const onWindows = () => String((rooms()[0] || {}).os || "").toLowerCase() === "windows";
  // The board's own directory picker lists the room's disk, not the browser's. It sets the field, then says so.
  function pickFolder(id) {
    const into = $(id), dlg = $("browse");
    if (!into || !dlg) return;
    dlg.addEventListener("close", () => into.dispatchEvent(new Event("input", { bubbles: true })), { once: true });
    browseInto(id);
  }
  const home = p => String(p || "").replace(/^[A-Za-z]:\/Users\/[^/]+|^\/Users\/[^/]+|^\/home\/[^/]+/, "~");

  // ── what is known, and which pane that calls for ───────────────────────────
  function everConnected() {
    return typeof hubInventory !== "undefined" && hubInventory.some(r => r.transport !== "local" && (r.attached || r.first_seen));
  }
  function stage() {
    if (!board()) return "";
    if (!rooms().length) return everConnected() ? "" : "connect";
    if (get(K.joined) === "1") return "joined";
    const c = cards();
    if (c && c.length === 0 && get(K.hidden) !== "1") return "list";
    return "";
  }
  const doneFlags = () => ({
    hub: true, room: rooms().length > 0, folder: get(K.folder) === "1", ctx: get(K.ctx) === "1", launch: get(K.launched) === "1", adopt: get(K.adopted) === "1", harden: get(K.hardened) === "1",
  });
  function steps() {
    const d = doneFlags(), r = rooms()[0];
    return [
      { id: "hub", title: "the hub is running", sub: location.host, done: true,
        tip: "atrium run started the hub on this machine. It serves this board and holds nothing else: the agents run on rooms." },
      { id: "room", title: d.room ? "this machine is a room" : "connect this machine as a room", sub: d.room && r ? r.name + " as " + human() : "", done: d.room,
        tip: "A room is a machine that runs your agents and dials the hub. Your own laptop is the usual first one." },
      { id: "folder", title: "tell atrium where your projects live", sub: d.folder ? "set" : "", done: d.folder, act: "set folder", key: "folder", optional: true,
        tip: "Where new agents start, and whether they work in place or in a copy. Keeping it in one folder keeps everything your agents use in one place." },
      { id: "ctx", title: "atrium clears an agent's context at " + ctxK() + "k", sub: "a long context makes agents worse and costs more tokens", done: d.ctx, act: "change", key: "ctx", optional: true,
        tip: TIP_CTX },
      { id: "launch", title: "start your first agent in your own folder", sub: "", done: d.launch, act: "start an agent", key: "launch",
        tip: "It starts in a copy of the folder on its own branch, so your tree stays clean. Pick in place in the dialog if you would rather it edit your files directly." },
      { id: "adopt", title: "bring in a session you already have", sub: d.adopt ? "adopted" : "", done: d.adopt, act: "adopt a session", key: "adopt", optional: true,
        tip: "Claude sessions already on this machine can be taken over: atrium ends them where they run now and resumes them in a terminal it holds." },
      { id: "harden", title: "harden this setup", sub: d.harden ? "applied" : "", done: d.harden, act: "harden", key: "harden", optional: true,
        tip: "Optional. Permissions, which folders agents may send files to, the guard hook and who can open this board." },
    ];
  }
  const count = () => { const s = steps(); return [s.filter(x => x.done).length, s.length]; };
  const required = () => steps().every(x => x.done || x.optional);

  // ── the panes ──────────────────────────────────────────────────────────────
  const pane = document.createElement("div");
  pane.id = "fr-pane";
  pane.hidden = true;
  const tp = $("term-pane");
  if (tp) tp.appendChild(pane);

  function checklistHTML(inDialog) {
    const [n, t] = count();
    const rows = steps().map(s => `
      <div class="fr-step${s.done ? " done" : ""}" data-step="${s.id}">
        <span class="fr-tick" aria-hidden="true">${s.done ? "&#10003;" : ""}</span>
        <span class="fr-st">
          <span class="fr-t">${esc(s.title)}${help(s.tip)}${s.optional ? `<span class="chip">optional</span>` : ""}</span>
          ${s.sub ? `<code class="fr-sub">${esc(s.sub)}</code>` : ""}
        </span>
        ${s.act ? `<button type="button" class="${s.done ? "" : "go"}" data-act="${s.key}">${s.done && s.key !== "harden" ? "again" : esc(s.act)}</button>` : ""}
      </div>`).join("");
    return `<div class="fr-card">
      <div class="fr-head">
        <div><div class="fr-eyebrow">getting started</div><h2>${esc(human())}, ${(cards() || []).length ? "set up atrium" : "your board is empty"}</h2></div>
        <span class="fr-count">${n} of ${t}</span>
      </div>
      <div class="fr-bar"><i style="width:${Math.round(100 * n / t)}%"></i></div>
      <div class="fr-steps">${rows}</div>
      <div class="fr-foot">
        <button type="button" class="linkbtn" data-act="hide">${inDialog ? "close" : "hide this list"}</button>
        <span class="grow"></span>
        <button type="button" class="linkbtn" data-act="skip-all">skip setup</button>
      </div>
    </div>`;
  }

  function connectHTML() {
    return `<div class="fr-card">
      <div class="fr-head"><div><div class="fr-eyebrow">welcome to atrium</div><h2>connect this machine</h2></div></div>
      <div class="fr-steps">
        <div class="fr-step done"><span class="fr-tick">&#10003;</span><span class="fr-st"><span class="fr-t">the hub is running${help("atrium run started the hub on this machine. It serves this board and holds nothing else: the agents run on rooms.")}</span><code class="fr-sub">${esc(location.host)}</code></span></div>
        <div class="fr-step"><span class="fr-tick"></span><span class="fr-st"><span class="fr-t">connect a room${help("A room is a machine that runs your agents and dials the hub. Your own laptop is the usual first one.")}</span></span></div>
      </div>
      <div class="fr-form">
        <div class="field"><label class="eyebrow" for="fr-room">room name${help("The name is the key. The hub lists the room by it, and cards show it once there is more than one room.")}</label>
          <input type="text" id="fr-room" spellcheck="false" value="${esc((facts && facts.room) || "")}"></div>
        <div class="field"><label class="eyebrow" for="fr-human">joins as${help("The room acts as the account atrium runs under: sessions it starts are that account's, and every approval you give is recorded under this name.")}</label>
          <input type="text" id="fr-human" spellcheck="false" readonly value="${esc(human())}"></div>
      </div>
      <div class="fr-cmd" id="fr-cmd" hidden>
        <label class="eyebrow">run this on the other machine${help("The hub mints a one-time string for a room name. It is good once, for an hour, and for that name only.")}</label>
        <div class="copyrow"><input type="text" id="fr-cmdtext" readonly spellcheck="false"><button type="button" class="go" data-act="copy">copy</button></div>
        <div class="fr-waiting"><span class="spin"></span><span>waiting for it to check in</span></div>
      </div>
      <div class="fr-note warn" id="fr-err" hidden></div>
      <div class="fr-foot">
        <button type="button" class="linkbtn" data-act="other">join another machine instead</button>
        <span class="grow"></span>
        <button type="button" class="go big" data-act="join">join this machine</button>
      </div>
    </div>`;
  }

  let facts2 = null;
  async function joinedFacts() {
    const out = { machine: "", agent: "", agentOK: false, hooks: "", hooksOK: false, folders: 0 };
    const r = rooms()[0];
    out.machine = r ? (r.name + (r.os ? " &middot; " + esc(r.os) : "")) : "";
    try {
      const hs = ((await api("/v1/harnesses")).harnesses || []).filter(h => h.enabled && h.found);
      if (hs.length) { out.agent = hs[0].id + " at " + hs[0].found; out.agentOK = true; }
    } catch (e) {}
    try {
      const rep = await api("/v1/hooks");
      out.hooks = rep.path || "";
      out.hooksOK = rep.missing === 0;
      out.hookMissing = rep.missing;
    } catch (e) {}
    out.folders = (await loadFolders()).length;
    return out;
  }
  function joinedHTML(f) {
    const r = rooms()[0] || {};
    return `<div class="fr-card">
      <div class="fr-head"><div><div class="fr-eyebrow">connected</div><h2>${esc(r.name || "")} joined as ${esc(human())}</h2></div><span class="chip ok">attached</span></div>
      <div class="fr-found">
        <div class="fr-frow"><span class="fr-k">machine${help("What the room reported about itself when it checked in.")}</span><code>${f.machine}</code></div>
        <div class="fr-frow"><span class="fr-k">agent found${help("atrium looks for the agent programs on the room's PATH. A missing one can be added under runners.")}</span><code>${f.agentOK ? esc(f.agent) : "no agent program found on this machine's PATH. install claude, then add it under runners"}</code>${f.agentOK ? `<span class="chip ok">ready</span>` : `<span class="chip warn">missing</span>`}</span></div>
        <div class="fr-frow"><span class="fr-k">hooks${help("atrium reports what a session is doing through hooks in the agent's own settings.")}</span><code>${esc(f.hooks || "not read")}</code>${f.hooksOK ? `<span class="chip ok">installed</span>` : `<span class="chip warn">${f.hookMissing ? f.hookMissing + " missing" : "unknown"}</span>`}</div>
        <div class="fr-frow"><span class="fr-k">folders found${help("Folders cards have worked in and folders Claude sessions already live in. They are offered when you start an agent.")}</span><code>${f.folders ? f.folders + " on this machine" : "none yet. type a folder when you start an agent"}</code></div>
        <div class="fr-frow"><span class="fr-k">context cleared${help(TIP_CTX + " " + TIP_COLD)}</span><code>at ${ctxK()}k, so agents stay sharp and cheap</code><button type="button" data-act="ctx">change</button></div>
      </div>
      <div class="fr-foot">
        <span class="grow"></span>
        <button type="button" class="go big" data-act="continue">continue to the board</button>
      </div>
    </div>`;
  }

  let painted = "", lastStage = "";
  async function paint() {
    const st = stage();
    const key = st + "|" + count().join() + "|" + rooms().map(r => r.name).join() + "|" + get(K.hidden);
    if (st) put(K.seen, "1");
    if (st === "connect") put(K.joined, "1");
    if (key !== painted) {
      painted = key;
      if (st === "connect") { await loadFacts(); pane.innerHTML = connectHTML(); }
      else if (st === "joined") {
        await loadFacts(); await loadCtx();
        pane.innerHTML = joinedHTML(await joinedFacts());
      } else if (st === "list") { await loadFacts(); await loadCtx(); pane.innerHTML = checklistHTML(false); }
    }
    pane.dataset.stage = st;
    pane.hidden = !st;
    if (st && st !== lastStage) { try { switchView("terms"); } catch (e) {} }
    lastStage = st;
    const pill = $("fr-pill");
    if (pill) {
      const [n, t] = count();
      pill.hidden = !(board() && get(K.seen) === "1" && !st && rooms().length > 0 && get(K.hidden) !== "1" && !required());
      pill.querySelector(".n").textContent = n + "/" + t;
    }
    const list = $("fr-list");
    if (list && list.open) list.querySelector(".fr-body").innerHTML = checklistHTML(true);
  }
  window.frPaint = () => { paint().catch(() => {}); };
  window.frCardsMoved = () => {
    const c = cards();
    if (c && c.length && get(K.launched) !== "1") put(K.launched, "1");
    paint().catch(() => {});
    nudgeCheck(c || []);
  };

  // ── the header pill, and the dialog it opens ───────────────────────────────
  (function () {
    const pill = document.createElement("button");
    pill.id = "fr-pill"; pill.type = "button"; pill.hidden = true;
    pill.innerHTML = `<span class="fr-ring"></span>getting started <b class="n"></b>`;
    pill.onclick = () => openList();
    const before = $("working");
    if (before && before.parentNode) before.parentNode.insertBefore(pill, before);
    const dlg = document.createElement("dialog");
    dlg.id = "fr-list";
    dlg.innerHTML = `<div class="dlg-head"><div class="grow"><div class="dlg-eyebrow">atrium</div><h2>getting started</h2></div><button type="button" class="x" id="fr-list-x" aria-label="close">&times;</button></div><div class="dlg-body fr-body"></div>`;
    document.body.appendChild(dlg);
    dlg.querySelector("#fr-list-x").onclick = () => dlg.close();
  })();
  function openList() { const l = $("fr-list"); l.querySelector(".fr-body").innerHTML = checklistHTML(true); if (!l.open) l.showModal(); }
  window.openChecklist = openList;
  function closeList() { const l = $("fr-list"); if (l && l.open) l.close(); }

  // ── joining ────────────────────────────────────────────────────────────────
  let watching = 0;
  function watchForRoom() {
    clearInterval(watching);
    let tries = 0;
    watching = setInterval(async () => {
      tries++;
      try { hubRead = 0; await loadHubRooms(); } catch (e) {}
      if (rooms().length) {
        clearInterval(watching);
        try { refresh(); } catch (e) {}
        paint().catch(() => {});
      } else if (tries >= 60) {
        clearInterval(watching);
        fail("the room has not checked in after a minute. look at the hub's output for why, then try again");
        const b = pane.querySelector('[data-act="join"]');
        if (b) { b.disabled = false; b.textContent = "join this machine"; }
      }
    }, 1500);
  }
  function fail(msg) { const e = $("fr-err"); if (e) { e.textContent = msg; e.hidden = !msg; } }
  const roomName = () => (($("fr-room") || {}).value || "").trim();

  async function join(b) {
    const name = roomName();
    if (!name) { fail("a room needs a name. type one, such as the name of this machine"); $("fr-room").focus(); return; }
    fail("");
    b.disabled = true; b.textContent = "connecting...";
    try {
      await api("/_hub/firstrun/room", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name }) });
    } catch (e) {
      fail(e.message);
      b.disabled = false; b.textContent = "join this machine";
      return;
    }
    watchForRoom();
  }
  async function other(b) {
    const c = $("fr-cmd");
    if (!c.hidden) { c.hidden = true; b.textContent = "join another machine instead"; clearInterval(watching); return; }
    const name = roomName();
    if (!name) { fail("a room needs a name. type the other machine's name first"); $("fr-room").focus(); return; }
    fail("");
    try {
      const out = await api("/_hub/firstrun/join-string", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name }) });
      $("fr-cmdtext").value = "atrium room join " + out.line;
    } catch (e) { fail(e.message); return; }
    c.hidden = false; b.textContent = "hide the command";
    watchForRoom();
  }

  // ── every button in the panes ──────────────────────────────────────────────
  document.addEventListener("click", e => {
    const b = e.target.closest("[data-act]");
    if (!b || !(b.closest("#fr-pane") || b.closest("#fr-list"))) return;
    act(b.dataset.act, b);
  });
  // A step's dialog opened from the list gives the list back when it closes, unless it started or adopted a card.
  let backTo = null, madeCard = false;
  window.frNoBack = () => { backTo = null; };
  function fromList(dlg) {
    const was = $("fr-list").open;
    closeList();
    backTo = was ? dlg : null; madeCard = false;
  }
  const origCardLaunched = window.cardLaunched;
  window.cardLaunched = function (row) { madeCard = true; return origCardLaunched.apply(this, arguments); };
  function act(a, b) {
    if (a === "join") join(b);
    else if (a === "other") other(b);
    else if (a === "copy") {
      try { navigator.clipboard.writeText($("fr-cmdtext").value).catch(() => {}); } catch (e) {}
      b.textContent = "copied"; setTimeout(() => { b.textContent = "copy"; }, 1200);
    } else if (a === "continue") { put(K.joined, null); painted = ""; paint().catch(() => {}); }
    else if (a === "launch") { fromList($("na")); openNewAgent(false); }
    else if (a === "adopt") { fromList(adopt); openAdopt(); }
    else if (a === "harden") { fromList(hd); openHarden(); }
    else if (a === "folder") { fromList(fd); openFolderAsk(); }
    else if (a === "ctx") { fromList(cd); openCtxAsk(); }
    else if (a === "hide" || a === "skip-all") {
      put(K.hidden, "1"); closeList(); painted = ""; paint().catch(() => {});
      if (a === "hide") say("list hidden");
    }
  }

  // ── the nudge after the first card goes idle ───────────────────────────────
  window.frNudgeCheck = nudgeCheck;
  function nudgeCheck(c) {
    if (get(K.nudged) === "1" || get(K.hardened) === "1" || get(K.seen) !== "1" || $("fr-nudge")) return;
    const t = c.find(x => x.status === "needs-input" && x.waiting_reason !== "started" && x.waiting_reason !== "asked" &&
      x.supervised && !x.offline && !x.archived_at);
    if (!t) return;
    put(K.nudged, "1");
    const n = document.createElement("div");
    n.className = "fr-nudge"; n.id = "fr-nudge";
    n.innerHTML = `<div><b>${esc(t.display_title || "your agent")} is waiting for you</b><span>its first turn is done</span></div>
      <button type="button" class="go" data-nudge="harden">harden this setup</button>
      <button type="button" data-nudge="later">not now</button>`;
    document.body.appendChild(n);
    n.onclick = e => {
      const k = e.target.dataset.nudge; if (!k) return;
      n.remove();
      if (k === "harden") openHarden();
    };
  }

  // ── launch in place: the real new-agent dialog, changed where first run needs it ──
  let runIn = "copy";
  const origOpen = window.openNewAgent;
  window.openNewAgent = async function (tw, prefill, clone) {
    await origOpen(tw, prefill, clone);
    if (tw || clone || !naS) return;
    decorateNewAgent();
    const first = !cards() || cards().length === 0;
    // The choice made in the projects dialog, on every way in. A room that never saved one gets a copy.
    runIn = naS.launchMode === "place" ? "place" : "copy";
    if (first && !prefill && !naS.ref) { naS.kind = "folder"; fillFolder(); }
    naRender();
    (naS.kind === "folder" ? naEl("na-cwd") : naEl("na-repo")).focus();
    // Not awaited: whoever opened the dialog sets its groups the moment this returns.
    loadFolders().then(() => { if (naS && naEl("na").open) { if (first) fillFolder(); paintRun(); } });
  };
  function fillFolder() {
    if (naS.kind !== "folder" || naEl("na-cwd").value) return;
    const start = naRead(NA_START_KEY, "") || (folders[0] && folders[0].path) || "";
    if (!start) return;
    naEl("na-cwd").value = slash(start);
    naEl("na-cwd").dispatchEvent(new Event("input", { bubbles: true }));
  }
  const origRender = window.naRender;
  window.naRender = function () {
    if (!naS || naS.frozen) return;
    naS.copy = naS.kind === "folder" && runIn === "copy";
    origRender();
    if ($("fr-run")) paintRun();
  };
  const origLaunch = window.naLaunch;
  window.naLaunch = async function (tw) {
    if (tw || !naS || naS.kind !== "folder" || runIn !== "copy") return origLaunch(tw);
    const path = naFolder(), title = naTitle();
    if (!path) return origLaunch(tw);
    if (await gitAt(slash(path)) === false) {
      runIn = "place"; naRender();
      naSay("in a copy needs a git repository, and " + leaf(slash(path)) + " is not one. pick in place", true);
      return;
    }
    // The launch of a copy is a repo launch of that folder. The dialog is held as it is for the length of it, so it does
    // not flip to repo mode while it starts, and is put back as folder mode after.
    const mine = naS;
    Object.assign(mine, { kind: "repo", title, titleTouched: true, frozen: true });
    naSetRepo(path, null);
    try { return await origLaunch(tw); }
    finally {
      // The dialog may have been closed and opened again meanwhile, and naS is then a new object: restore only this
      // launch's own, and touch the page only while it is still the current one.
      mine.frozen = false;
      mine.kind = "folder"; mine.ref = ""; mine.link = null; mine.check = null;
      if (naS === mine && naEl("na").open) { naEl("na-repo").value = ""; naRender(); }
    }
  };
  function decorateNewAgent() {
    if ($("fr-run")) return;
    const two = document.querySelector("#na .two");
    const row = document.createElement("div");
    row.className = "field notw"; row.id = "fr-run-row";
    row.innerHTML = `<label class="eyebrow">where it works${help("In place: the agent edits the files in this folder directly, with no copy and no branch. In a copy: atrium makes a worktree under the card root on a new branch, and your folder is left alone. A copy needs a git repository.")}
      <span class="kindseg" id="fr-run"><button type="button" data-v="place" class="on">in place</button><button type="button" data-v="copy">in a copy</button></span></label>`;
    const chips = document.createElement("div"); chips.className = "fr-folders"; chips.id = "fr-folders";
    $("na-resolved").parentNode.insertBefore(chips, $("na-resolved"));
    two.parentNode.insertBefore(row, $("na-conf"));
    $("fr-run").addEventListener("click", e => { const v = e.target.dataset.v; if (v && !e.target.disabled) { runIn = v; naRender(); } });
    $("fr-folders").addEventListener("click", e => {
      const b = e.target.closest("button[data-path]"); if (!b) return;
      naS.kind = "folder"; $("na-cwd").value = b.dataset.path; $("na-cwd").dispatchEvent(new Event("input", { bubbles: true })); naRender();
    });
    const foot = document.querySelector("#na .dlg-foot");
    const adopt = document.createElement("button");
    adopt.type = "button"; adopt.className = "linkbtn"; adopt.id = "fr-na-adopt"; adopt.textContent = "adopt a session instead";
    adopt.onclick = () => { backTo = null; $("na").close(); openAdopt(); };
    foot.insertBefore(adopt, foot.firstChild);
  }
  function paintRun() {
    if (!naS || naS.frozen) return;
    const fold = naS && naS.kind === "folder";
    const row = $("fr-run-row"); if (!row) return;
    row.hidden = !fold; $("fr-folders").hidden = !fold || !folders.length;
    const cwd = slash(($("na-cwd").value || "").trim());
    const f = folders.find(x => x.path === cwd);
    const nogit = (!!f && f.git === false) || gitOf.get(cwd) === false;
    if (fold && cwd && !gitOf.has(cwd) && !(f && f.git != null)) {
      clearTimeout(gitTimer);
      gitTimer = setTimeout(() => gitAt(cwd).then(() => { if (naS && naEl("na").open) paintRun(); }), 300);
    }
    if (nogit && runIn === "copy") runIn = "place";
    $("fr-run").querySelectorAll("button").forEach(b => {
      b.classList.toggle("on", b.dataset.v === runIn);
      b.disabled = b.dataset.v === "copy" && nogit;
    });
    $("fr-folders").innerHTML = folders.map(x => `<button type="button" class="fr-fchip${x.path === cwd ? " on" : ""}" data-path="${esc(x.path)}">${esc(home(x.path))}${x.git === false ? `<span class="chip">no git</span>` : ""}</button>`).join("");
    // The folder's parent and name, since a leaf alone (`atrium`) reads as the product.
    if (fold) naGoLabel("launch in " + (cwd ? cwd.replace(/\/+$/, "").split("/").slice(-2).join("/") : "folder"));
  }
  document.addEventListener("input", e => { if (e.target.id === "na-cwd") setTimeout(paintRun, 0); });
  // A typed folder is not in the chips, so the room says whether it holds a .git. null is a folder it cannot see.
  const gitOf = new Map();
  let gitTimer = 0;
  async function gitAt(cwd) {
    if (gitOf.has(cwd)) return gitOf.get(cwd);
    let out = null;
    try { out = await api("/v1/browse?quiet=1&path=" + encodeURIComponent(cwd)); } catch (e) {}
    const known = out && out.path && slash(out.path).toLowerCase() === cwd.toLowerCase();
    gitOf.set(cwd, known ? !!out.repo : null);
    return gitOf.get(cwd);
  }

  // ── adopt an existing session ──────────────────────────────────────────────
  const adopt = document.createElement("dialog");
  adopt.id = "fr-adopt";
  document.body.appendChild(keepHosts(adopt));
  let pick = "", sessions = [], adoptMsg = "", scanVal = "";
  const taken = () => new Set((cards() || []).map(t => t.resume_id).filter(Boolean));
  const ago = at => {
    const s = Math.max(0, (Date.now() - Date.parse(at)) / 1000);
    return s < 90 ? "just now" : s < 5400 ? Math.round(s / 60) + " min ago" : s < 129600 ? Math.round(s / 3600) + " h ago" : Math.round(s / 86400) + " d ago";
  };
  function adoptHTML() {
    const list = sessions.filter(s => !taken().has(s.id));
    const held = sessions.filter(s => taken().has(s.id)).map(s => (cards() || []).find(t => t.resume_id === s.id)).filter(Boolean);
    const where = (rooms()[0] || {}).name || "this machine";
    return `<div class="dlg-head"><div class="grow"><div class="dlg-eyebrow">sessions on ${esc(where)}</div><h2>adopt a session${help("Adopting ends the session where it runs now and resumes it in a terminal atrium holds, in the same folder, with its history.")}</h2></div>
      <button type="button" class="x" data-ad="close" aria-label="close">&times;</button></div>
      <div class="dlg-body">
        ${list.length ? `<div class="fr-sessions" role="radiogroup">${list.map(s => `
          <button type="button" class="fr-sess${pick === s.id ? " on" : ""}" role="radio" aria-checked="${pick === s.id}" data-id="${esc(s.id)}">
            <span class="fr-radio"></span>
            <span class="fr-sl"><b>${esc(s.title || leaf(s.cwd))}</b><code>${esc(home(s.cwd))}</code></span>
            <span class="fr-sm">${esc(ago(s.at))}</span>
          </button>`).join("")}</div>`
        : `<div class="empty">${held.length ? "every session found is already on a card" : "no sessions found on this machine. claude keeps them under " + (onWindows() ? "%USERPROFILE%\\.claude\\projects" : "~/.claude/projects") + ". to make one, run claude in a project folder and send it a message, then scan again. scan a folder below if yours lives elsewhere"}</div>`}
        ${held.length ? `<div class="fr-note">already on a card, so not listed here: ${held.map(t => `<button type="button" class="linkbtn" data-ad="card" data-card="${esc(t.id)}">${esc(t.display_title || t.title || t.id)}</button>`).join(", ")}</div>` : ""}
        <div class="field fr-scan"><label class="eyebrow" for="fr-scan-in">also look in${help("A folder atrium has not searched. It reads the agent's own session files there and changes nothing.")}</label>
          <div class="copyrow"><input type="text" id="fr-scan-in" spellcheck="false" placeholder="${onWindows() ? "C:\\src\\another-project" : "~/src/another-project"}" value="${esc(scanVal)}"><button type="button" data-ad="browse">browse</button><button type="button" data-ad="scan">scan</button></div></div>
        ${adoptMsg ? `<div class="fr-note warn">${esc(adoptMsg)}</div>` : ""}
      </div>
      <div class="dlg-foot"><span class="grow"></span><button type="button" data-ad="close">close</button>
        <button type="button" class="go big" data-ad="go"${pick ? "" : " disabled"}>adopt</button></div>`;
  }
  window.openAdopt = async function () {
    pick = ""; adoptMsg = ""; sessions = []; scanVal = "";
    try { sessions = (await api("/v1/sessions/found")).sessions || []; } catch (e) { adoptMsg = "could not read the sessions on this machine: " + e.message; }
    adopt.innerHTML = adoptHTML();
    if (!adopt.open) adopt.showModal();
  };
  adopt.addEventListener("click", async e => {
    const s = e.target.closest(".fr-sess");
    if (s) { pick = s.dataset.id; adopt.innerHTML = adoptHTML(); return; }
    const b = e.target.closest("[data-ad]"); if (!b) return;
    if (b.dataset.ad === "close") adopt.close();
    else if (b.dataset.ad === "browse") pickFolder("fr-scan-in");
    else if (b.dataset.ad === "card") {
      const t = (cards() || []).find(x => x.id === b.dataset.card);
      backTo = null;
      adopt.close();
      if (t) { try { switchView("terms"); openTerm(t); } catch (err) {} }
    } else if (b.dataset.ad === "scan") {
      const v = $("fr-scan-in").value.trim();
      scanVal = v;
      if (!v) { $("fr-scan-in").focus(); return; }
      try {
        const more = (await api("/v1/sessions/found?dir=" + encodeURIComponent(v))).sessions || [];
        const ids = new Set(sessions.map(x => x.id));
        sessions = sessions.concat(more.filter(x => !ids.has(x.id)));
        adoptMsg = more.length ? "" : "no Claude sessions in " + v + ". open the folder in claude once, then scan again";
        if (more.length) pick = more[0].id;
      } catch (err) { adoptMsg = err.message; }
      adopt.innerHTML = adoptHTML();
    } else if (b.dataset.ad === "go") doAdopt(b);
  });
  adopt.addEventListener("input", e => { if (e.target.id === "fr-scan-in") scanVal = e.target.value; });
  async function doAdopt(b) {
    const s = sessions.find(x => x.id === pick); if (!s) return;
    b.disabled = true; b.textContent = "adopting...";
    let task;
    try {
      task = await api("/v1/launch", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ cwd: s.cwd, resume: s.id, title: s.title || leaf(s.cwd) }) });
    } catch (err) {
      adoptMsg = err.message;
      adopt.innerHTML = adoptHTML();
      return;
    }
    put(K.adopted, "1"); put(K.launched, "1");
    adopt.close();
    try { cardLaunched(task); refresh(); } catch (err) {}
    painted = ""; paint().catch(() => {});
    try { if (task.supervised) { switchView("terms"); openTerm(task); } } catch (err) {}
    say("adopted", s.title + " is now a card, resumed in " + home(s.cwd));
  }

  // ── where projects live: the room's launch_folder and launch_mode ────────────
  const fd = document.createElement("dialog");
  fd.id = "fr-folder";
  document.body.appendChild(keepHosts(fd));
  let FM = "copy";
  const MODES = [
    { v: "copy", t: "in a copy", rec: true, tip: "The agent gets its own copy of the repo on its own branch, kept apart from yours. It cannot commit to your branch or push as you, and its work reaches you only when you merge it. Pick this to keep the agent isolated, the atrium way." },
    { v: "place", t: "in place", tip: "The agent works in the same folder as your git, with your git setup. It can act on your behalf: commit, push, open a pull request, with no permission problems. Pick this when you want it to do what you would do." },
  ];
  function fdrender(folder) {
    fd.innerHTML = `<div class="dlg-head"><div class="grow"><div class="dlg-eyebrow">getting started</div><h2>where do your projects live?</h2></div>
        <button type="button" class="x" data-f="close" aria-label="close">&times;</button></div>
      <div class="dlg-body">
        <div class="fr-note">Pick the folder that holds your repos. New agents start there, and you can still pick any other folder when you start one.</div>
        <div class="fr-note">Why set it: everything your agents read and write stays in one place you already know, not spread over folders atrium made. The new agent dialog opens on that folder and completes the folders under it as you type.</div>
        <div class="field"><label class="eyebrow" for="fr-lf">projects folder</label>
          <div class="copyrow"><input type="text" id="fr-lf" spellcheck="false" autocomplete="off" placeholder="empty keeps today's behavior: no default folder" value="${esc(folder || "")}"><button type="button" data-f="browse">browse</button></div></div>
        <div class="field"><label class="eyebrow">how should a new agent work on a repo?</label>
          <div class="fr-opts" role="radiogroup">${MODES.map(o => `<button type="button" class="fr-opt${FM === o.v ? " on" : ""}" role="radio" aria-checked="${FM === o.v}" data-fm="${o.v}"><span class="fr-radio"></span><span class="fr-ot">${o.t}${o.rec ? " (atrium recommended)" : ""}</span>${help(o.tip)}</button>`).join("")}</div>
          <div class="fr-note">${esc(MODES.find(o => o.v === FM).tip)}</div></div>
        <div class="fr-note">You can change this later in settings, under new agents.</div>
      </div>
      <div class="dlg-foot"><button type="button" class="linkbtn" data-f="close">skip for now</button><span class="grow"></span>
        <button type="button" class="go big" data-f="save">save</button></div>`;
    attachFolderComplete($("fr-lf"));
  }
  window.openFolderAsk = async function () {
    let s = {};
    try { s = await api("/v1/settings"); } catch (e) {}
    FM = s.launch_mode === "place" ? "place" : "copy";
    fdrender(s.launch_folder ? s.launch_folder + "/" : "");
    if (!fd.open) fd.showModal();
  };
  fd.addEventListener("click", async e => {
    const o = e.target.closest("[data-fm]");
    if (o && !e.target.closest(".help")) { const f = $("fr-lf").value; FM = o.dataset.fm; fdrender(f); return; }
    const b = e.target.closest("[data-f]"); if (!b) return;
    if (b.dataset.f === "close") { fd.close(); return; }
    if (b.dataset.f === "browse") { pickFolder("fr-lf"); return; }
    b.disabled = true;
    try {
      await post("/v1/settings", { launch_folder: $("fr-lf").value.trim(), launch_mode: FM });
    } catch (err) { b.disabled = false; say("that did not stick", err.message); return; }
    put(K.folder, "1"); fd.close(); painted = ""; paint().catch(() => {});
    say("projects folder set", "new agents start there and work " + (FM === "place" ? "in place" : "in a copy"));
  });

  // ── when atrium clears an agent's context: the hub's claude limit and the room's cold handoff ──
  const TIP_CTX = "The longer an agent's context gets, the worse it works: it loses track of what was said early on and its answers slip. Every turn also sends the whole context again, so a long context costs more tokens on every turn. At the trigger atrium has the agent write a handoff, clears its context and has it read the handoff back, so it carries on with what matters in a small context. Only claude has a trigger unless you give other agents one. Change it later under settings, context limit, or for one card in its details.";
  const TIP_MIN = "Every clear costs something: the agent writes a handoff, then reads it back into a fresh context. With a small context that costs about as much as it saves, and the agent would stop to hand off so often that it gets little done. So atrium does not take a trigger under 50k. The highest trigger is 2000k.";
  const TIP_COLD = "A cached context is cheap to send again, but the cache expires when the agent sits idle, and the next turn then pays full price for the whole context. When atrium stops keeping an idle card's cache warm, it has the agent write its handoff and clears the context a few minutes before the cache expires, so the next turn starts small. Each card can switch this off in its menu.";
  let ctxS = null;
  async function loadCtx() {
    try { ctxS = await api("/v1/settings"); } catch (e) { ctxS = ctxS || {}; }
    return ctxS;
  }
  const ctxK = () => {
    const s = ctxS || {};
    return (s.context_limits || {}).claude || (s.context_limits_default || {}).claude || 200;
  };
  const cd = document.createElement("dialog");
  cd.id = "fr-ctx";
  document.body.appendChild(keepHosts(cd));
  let C = { val: "", cold: true, err: "" };
  const ctxMin = () => (ctxS && ctxS.context_limit_k_min) || 50, ctxMax = () => (ctxS && ctxS.context_limit_k_max) || 2000;
  function ctxCheck(v) {
    if (!/^[0-9]+$/.test(v)) return `"${v}" is not a number of thousands of tokens, like 300`;
    const n = Number(v);
    if (n < ctxMin()) return `${n}k is under the minimum. the lowest trigger allowed is ${ctxMin()}k`;
    if (n > ctxMax()) return `${n}k is over the highest trigger allowed, ${ctxMax()}k`;
    return "";
  }
  function cdrender() {
    const def = ((ctxS && ctxS.context_limits_default) || {}).claude || 200;
    cd.innerHTML = `<div class="dlg-head"><div class="grow"><div class="dlg-eyebrow">getting started</div><h2>when should atrium clear an agent's context?</h2></div>
        <button type="button" class="x" data-c="close" aria-label="close">&times;</button></div>
      <div class="dlg-body">
        <div class="fr-note">A long context makes agents worse and costs more tokens.</div>
        <div class="field"><label class="eyebrow" for="fr-ctx-n">the trigger${help(TIP_CTX)}</label>
          <div class="fr-num">when an agent's context reaches <input type="text" id="fr-ctx-n" inputmode="numeric" spellcheck="false" value="${esc(C.val)}"${C.err ? ' aria-invalid="true"' : ""}> thousand tokens, atrium has it write a handoff, then clears its context</div>
          <div class="fr-presets">${[100, 150, 200, 250, 300, 400].map(n => `<button type="button" class="fr-dot${String(n) === C.val ? " on" : ""}" data-pick="${n}">${n}k${n === def ? " <span>default</span>" : ""}</button>`).join("")}</div>
          <div class="fr-note warn"${C.err ? "" : " hidden"}>${esc(C.err)}</div></div>
        <div class="field"><label class="eyebrow">the minimum${help(TIP_MIN)}</label>
          <div class="fr-num fr-min"><b>${ctxMin()}k</b> is the lowest trigger allowed. below it a clear saves too little to be worth the handoff</div></div>
        <div class="field"><label class="eyebrow">also clear it${help(TIP_COLD)}</label>
          <div class="fr-opts"><button type="button" class="fr-opt${C.cold ? " on" : ""}" role="checkbox" aria-checked="${C.cold}" data-cold>
            <span class="fr-box"></span><span class="fr-ot">before its cache goes cold</span><span class="chip">default</span></button></div></div>
      </div>
      <div class="dlg-foot"><button type="button" class="linkbtn" data-c="keep">not sure? keep the defaults</button><span class="grow"></span>
        <button type="button" class="go big" data-c="save">save</button></div>`;
  }
  window.openCtxAsk = async function () {
    await loadCtx();
    C = { val: String(ctxK()), cold: ctxS.cache_cold_handoff !== false, err: "" };
    cdrender();
    if (!cd.open) cd.showModal();
  };
  const ctxDone = () => { put(K.ctx, "1"); cd.close(); painted = ""; paint().catch(() => {}); };
  cd.addEventListener("input", e => {
    if (e.target.id !== "fr-ctx-n") return;
    C.val = e.target.value.trim();
    cd.querySelectorAll("[data-pick]").forEach(b => b.classList.toggle("on", b.dataset.pick === C.val));
  });
  cd.addEventListener("click", async e => {
    if (e.target.closest(".help")) return;
    const keep = () => { const i = $("fr-ctx-n"); if (i) C.val = i.value.trim(); };
    const p = e.target.closest("[data-pick]");
    if (p) { C.val = p.dataset.pick; C.err = ""; cdrender(); return; }
    if (e.target.closest("[data-cold]")) { keep(); C.cold = !C.cold; cdrender(); return; }
    const b = e.target.closest("[data-c]"); if (!b) return;
    if (b.dataset.c === "close") { cd.close(); return; }
    if (b.dataset.c === "keep") { ctxDone(); return; }
    keep(); C.err = ctxCheck(C.val);
    if (C.err) { cdrender(); $("fr-ctx-n").focus(); return; }
    b.disabled = true;
    try {
      // The hub owns the limits list and the room owns the cold handoff, so they are two writes, the list kept whole.
      try { if (typeof roomNow === "function" && !roomNow()) writeRoom = ""; } catch (err) {}
      await post("/v1/settings", { context_limits: Object.assign({}, ctxS.context_limits || {}, { claude: Number(C.val) }) });
      await post("/v1/settings", { cache_cold_handoff: C.cold });
    } catch (err) { b.disabled = false; say("that did not stick", err.message); return; }
    ctxS = null; await loadCtx();
    ctxDone();
    say("saved", "atrium clears an agent's context at " + C.val + "k" + (C.cold ? ", and before its cache goes cold" : ""));
  });

  // ── the harden wizard: every step writes something the daemon really keeps ───
  const hd = document.createElement("dialog");
  hd.id = "fr-harden";
  document.body.appendChild(keepHosts(hd));
  const STEPS = ["permissions", "folders", "review"];
  const TITLES = ["permissions", "open folders", "review"];
  const GUARD_STOPS = "git push, pull and fetch to a forge, changes to branches that are not claude/*, and writing .env files";
  const TIP_GUARD = "The guard is a hook that runs before every tool call and refuses " + GUARD_STOPS + ". It does nothing until ATRIUM_GUARD=on is set in the environment atrium runs in, and it fails closed: a broken guard denies the call.";
  let H;
  const PERMS = [
    { v: "ask", t: "ask me every time", tip: "Every tool call waits for you. Nothing runs until you approve it, which is the safest and the slowest." },
    { v: "risky", t: "ask for risky calls only", tip: "Reads and searches in your project folders go through. Anything that writes, deletes, runs a shell or reaches the network waits for you. This is what most people want." },
    { v: "auto", t: "allow everything", tip: "Nothing waits. A session can run any command as the account the room runs under. Fine on an account kept only for agents, where the account is the boundary. Not for your own account." },
  ];
  // Drive letters upper case and a bare drive kept as its root: "d:" alone means the current folder on D, not D.
  const normFolder = v => {
    let p = String(v || "").trim().replace(/\\/g, "/");
    if (/^[a-z]:\/*$/i.test(p)) return p[0].toUpperCase() + ":/";
    return slash(p).replace(/^([a-z]):/, (m, c) => c.toUpperCase() + ":");
  };
  const covers = (a, b) => {
    const ci = /^[a-z]:/i.test(a), x = ci ? a.toLowerCase() : a, y = ci ? b.toLowerCase() : b;
    return x !== y && y.startsWith(x.endsWith("/") ? x : x + "/");
  };
  async function hInit() {
    H = { step: 0, applying: false, applied: false, err: "", perm: "risky", folders: {}, extraFolders: [], hook: true, sep: false,
      was: { auto: false, open: "", hook: false, sep: false, guard: false } };
    try {
      const s = await api("/v1/settings");
      H.was.auto = !!s.global_auto;
      H.was.open = String(s.open_paths || "");
      H.was.sep = H.sep = s.agent_account === "1";
    } catch (e) { H.err = "could not read the current settings: " + e.message; }
    try { const rep = await api("/v1/hooks"); H.was.hook = rep.missing === 0; H.hook = rep.missing !== 0; H.was.guard = !!rep.guard_on; } catch (e) {}
    const open = H.was.open.split("\n").map(x => x.trim()).filter(Boolean);
    open.forEach(p => { H.folders[normFolder(p)] = true; });
    await loadFolders();
    folders.forEach(f => { const p = normFolder(f.path); if (!(p in H.folders)) H.folders[p] = false; });
    H.perm = H.was.auto ? "auto" : "risky";
  }
  const permName = v => PERMS.find(x => x.v === v).t;
  function stepBody() {
    const s = STEPS[H.step];
    if (s === "permissions") return `<div class="field"><label class="eyebrow">this room runs as${help("The room acts as this account, and so does every agent it starts. If the account is kept only for agents, the account is the boundary and the agent cannot reach your own files.")}</label>
      <div class="fr-opts"><button type="button" class="fr-opt${H.sep ? " on" : ""}" role="checkbox" aria-checked="${H.sep}" data-sep="1"><span class="fr-box"></span><span class="fr-ot"><code>${esc(human())}</code> is a separate account only for agents</span></button></div></div>
      <div class="field"><label class="eyebrow">when an agent asks to run something${help("This is the permission gate. atrium holds a tool call until you answer, and this sets the default for every card. Standing rules under perms still win.")}</label>
      <div class="fr-opts" role="radiogroup">${PERMS.map(o => `<button type="button" class="fr-opt${H.perm === o.v ? " on" : ""}" role="radio" aria-checked="${H.perm === o.v}" data-perm="${o.v}"><span class="fr-radio"></span><span class="fr-ot">${o.t}</span>${help(o.tip)}${o.v === (H.sep ? "auto" : "risky") ? `<span class="chip ok">suggested</span>` : ""}${o.v === "auto" && !H.sep ? `<span class="chip warn">not advised</span>` : ""}</button>`).join("")}</div></div>`;
    if (s === "folders") {
      const on = Object.keys(H.folders).filter(f => H.folders[f]);
      const cover = f => on.find(o => covers(o, f));
      return `<div class="field"><label class="eyebrow">folders agents may send files to${help("Files leave a card only to the card itself or a folder on this list. Anything else is refused, whatever the agent was asked.")}</label>
      <div class="fr-opts">${Object.keys(H.folders).length ? Object.keys(H.folders).map(f => `<button type="button" class="fr-opt${H.folders[f] ? " on" : ""}${H.folders[f] && cover(f) ? " covered" : ""}" role="checkbox" aria-checked="${H.folders[f]}" data-folder="${esc(f)}"><span class="fr-box"></span><code class="fr-ot">${esc(home(f))}</code>${H.folders[f] && cover(f) ? `<span class="chip">covered by ${esc(home(cover(f)))}</span>` : ""}</button>`).join("") : `<div class="empty">no folders to offer yet. add one below, or leave it empty to keep files in the card only</div>`}</div>
      <div class="copyrow fr-addf"><input type="text" id="fr-addf" spellcheck="false" placeholder="${onWindows() ? "D:\\projects" : "~/another/folder"}"><button type="button" data-h="browsef">browse</button><button type="button" data-h="addf">add</button></div></div>`;
    }
    return `<div class="fr-review">${review().map(r => r[1] === r[2]
      ? `<div class="fr-rrow"><span class="fr-k">${r[0]}${r[3] ? help(r[3]) : ""}</span><b>${esc(r[2])}</b><span class="chip">no change</span></div>`
      : `<div class="fr-rrow"><span class="fr-k">${r[0]}${r[3] ? help(r[3]) : ""}</span><span class="fr-was">${esc(r[1])}</span><span class="fr-arrow">&rarr;</span><b>${esc(r[2])}</b></div>`).join("")}</div>${H.err ? `<div class="fr-note warn">${esc(H.err)}</div>` : ""}`;
  }
  const chosen = () => Object.keys(H.folders).filter(f => H.folders[f]).filter((f, _, all) => !all.some(o => covers(o, f)));
  function review() {
    const was = H.was.open.split("\n").map(x => x.trim()).filter(Boolean).map(normFolder);
    const guardNow = H.was.guard ? "on: stops " + GUARD_STOPS : "off. set ATRIUM_GUARD=on in the environment atrium runs in to switch it on";
    const sep = b => b ? "a separate account for agents" : "my own account";
    return [
      ["this room runs as " + human(), sep(H.was.sep), sep(H.sep)],
      ["permissions", H.was.auto ? permName("auto") : permName("ask"), permName(H.perm)],
      ["open folders", was.length ? was.map(home).join(", ") : "the card only", chosen().length ? chosen().map(home).join(", ") : "the card only"],
      ["the guard", guardNow, guardNow, TIP_GUARD],
    ];
  }
  function hdrender() {
    if (H.applied) {
      hd.innerHTML = `<div class="dlg-head"><div class="grow"><div class="dlg-eyebrow">harden this setup</div><h2>setup hardened</h2></div><button type="button" class="x" data-h="close" aria-label="close">&times;</button></div>
        <div class="dlg-body"><div class="fr-review">${review().map(r => `<div class="fr-rrow"><span class="fr-tick sm">&#10003;</span><span class="fr-k">${r[0]}</span><b>${esc(r[2])}</b></div>`).join("")}</div></div>
        <div class="dlg-foot"><button type="button" class="linkbtn" data-h="undo">undo all of it</button><span class="grow"></span><button type="button" class="go big" data-h="close">done</button></div>`;
      return;
    }
    if (H.applying) {
      hd.innerHTML = `<div class="dlg-head"><div class="grow"><div class="dlg-eyebrow">harden this setup</div><h2>applying</h2></div></div>
        <div class="dlg-body"><div class="fr-review">${review().map((r, i) => `<div class="fr-rrow" id="fr-ap${i}"><span class="fr-tick sm"></span><span class="fr-k">${r[0]}</span><b>${esc(r[2])}</b></div>`).join("")}</div></div>
        <div class="dlg-foot"><span class="grow"></span><button type="button" class="go big" disabled>applying...</button></div>`;
      return;
    }
    hd.innerHTML = `<div class="dlg-head"><div class="grow"><div class="dlg-eyebrow">harden this setup &middot; step ${H.step + 1} of ${STEPS.length}</div><h2>${TITLES[H.step]}</h2></div>
        <button type="button" class="x" data-h="close" aria-label="close">&times;</button></div>
      <div class="fr-steps-bar">${STEPS.map((s, i) => `<button type="button" class="fr-dot${i === H.step ? " on" : ""}${i < H.step ? " past" : ""}" data-h="goto" data-i="${i}"${i > H.step ? " disabled" : ""}>${i + 1}<span>${s}</span></button>`).join("")}</div>
      <div class="dlg-body">${stepBody()}</div>
      <div class="dlg-foot"><button type="button" class="linkbtn" data-h="close">skip for now</button><span class="grow"></span>
        <button type="button" data-h="back"${H.step === 0 ? " disabled" : ""}>back</button>
        <button type="button" class="go big" data-h="${H.step === STEPS.length - 1 ? "apply" : "next"}">${H.step === STEPS.length - 1 ? "apply" : "next"}</button></div>`;
  }
  window.openHarden = async function () {
    const n = $("fr-nudge"); if (n) n.remove();
    await hInit(); hdrender(); if (!hd.open) hd.showModal();
  };
  const post = (path, body) => api(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  async function applyAll() {
    const undo = { auto: H.was.auto, open: H.was.open, hook: H.was.hook, sep: H.was.sep, rules: [] };
    const tick = i => { const row = $("fr-ap" + i); if (row) row.querySelector(".fr-tick").innerHTML = "&#10003;"; };
    await post("/v1/settings", { agent_account: H.sep ? "1" : "" });
    tick(0);
    await post("/v1/settings", { global_auto: H.perm === "auto", global_auto_minutes: 0 });
    if (H.perm === "risky") {
      for (const f of folders.map(x => x.path)) {
        for (const tool of ["Read", "Glob", "Grep"]) {
          try { const r = await post("/v1/rules", { tool, prefix: f, kind: "path", decision: "approve", reason: "first-run setup: reads in a project folder" }); if (r && r.id) undo.rules.push(r.id); } catch (e) {}
        }
      }
    }
    tick(1);
    await post("/v1/settings", { open_paths: chosen().join("\n") });
    tick(2);
    if (H.hook && !H.was.hook) await post("/v1/hooks/install", {});
    tick(3);
    put(K.undo, JSON.stringify(undo));
  }
  async function undoAll() {
    let u = {};
    try { u = JSON.parse(get(K.undo) || "{}"); } catch (e) {}
    await post("/v1/settings", { global_auto: !!u.auto, global_auto_minutes: 0 });
    await post("/v1/settings", { open_paths: u.open || "", agent_account: u.sep ? "1" : "" });
    for (const id of u.rules || []) { try { await api("/v1/rules/" + encodeURIComponent(id), { method: "DELETE" }); } catch (e) {} }
  }
  [$("na"), adopt, fd, cd, hd].forEach(d => d.addEventListener("close", () => {
    if (backTo !== d) return;
    backTo = null;
    if (!madeCard) openList();
  }));
  hd.addEventListener("click", async e => {
    const t = e.target;
    const o = t.closest("[data-perm],[data-folder],[data-sep]");
    if (o && !o.disabled && !t.closest(".help")) {
      if (o.dataset.perm) H.perm = o.dataset.perm;
      else if (o.dataset.folder) H.folders[o.dataset.folder] = !H.folders[o.dataset.folder];
      else if (o.dataset.sep) H.sep = !H.sep;
      hdrender(); return;
    }
    const b = t.closest("[data-h]"); if (!b || b.disabled) return;
    const k = b.dataset.h;
    if (k === "close") { hd.close(); return; }
    if (k === "next") { H.step++; hdrender(); }
    else if (k === "back") { H.step--; hdrender(); }
    else if (k === "goto") { H.step = +b.dataset.i; hdrender(); }
    else if (k === "addf") {
      const v = $("fr-addf").value.trim(); if (!v) { $("fr-addf").focus(); return; }
      H.folders[normFolder(v)] = true; hdrender();
    } else if (k === "browsef") { pickFolder("fr-addf");
    } else if (k === "apply") {
      H.applying = true; H.err = ""; hdrender();
      try { await applyAll(); } catch (err) {
        H.applying = false; H.step = STEPS.length - 1;
        H.err = "could not apply it: " + err.message + ". nothing after that step was changed, so apply again or undo from the checklist";
        hdrender(); return;
      }
      H.applying = false; H.applied = true; put(K.hardened, "1");
      hdrender(); painted = ""; paint().catch(() => {});
    } else if (k === "undo") {
      try { await undoAll(); } catch (err) { say("could not undo it", err.message + ". set the values under settings"); return; }
      put(K.hardened, null); put(K.undo, null);
      hd.close(); painted = ""; paint().catch(() => {});
      say("undone", "permissions and open folders are back as they were. the guard hook stays installed: remove it under hooks");
    }
  });
})();
