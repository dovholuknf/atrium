const NA_HOW_KEY = "atrium.newagent.how";
const NA_GROUPS_KEY = "atrium.newagent.groups";
const NA_RECENT_GROUPS_KEY = "atrium.newagent.recentgroups";
const NA_START_KEY = "atrium.newagent.start";
const NA_EFFORTS = ["", "low", "medium", "high", "max"];
const NA_SETUPS = [["full", "full setup"], ["lean", "lean"], ["superlean", "superlean"]];

let naS = null;
let naCheckSeq = 0;
let naCheckTimer = 0;

const naEl = id => document.getElementById(id);
function naRead(key, dflt) {
  try { return JSON.parse(localStorage.getItem(key) || "null") || dflt; } catch (e) { return dflt; }
}
function naWrite(key, v) {
  try { localStorage.setItem(key, JSON.stringify(v)); } catch (e) {}
}
// `atrium run` opens the board on a first start at #start=<the folder it ran in>, the default until the first launch.
(function naTakeStart() {
  const m = /^#start=(.+)$/.exec(location.hash);
  if (!m) return;
  try { naWrite(NA_START_KEY, decodeURIComponent(m[1])); } catch (e) {}
  history.replaceState(history.state, "", location.pathname + location.search);
})();
function naSlug(s, n) {
  const full = String(s || "").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
  if (full.length <= n) return full;
  const cut = full.slice(0, n + 1), at = cut.lastIndexOf("-");
  return (at > n / 2 ? cut.slice(0, at) : cut.slice(0, n)).replace(/-+$/, "");
}
const naFirstLine = s => (String(s || "").split("\n")[0] || "").trim();
const naClip = (s, n) => s.length > n ? s.slice(0, n - 1).trimEnd() + "…" : s;
const naIsPath = t => /^[a-z]:[\\/]|^\//i.test(t);
function naShort(ref) {
  if (naIsPath(ref)) return ref.replace(/[\\/]+$/, "").split(/[\\/]/).pop();
  return ref.replace(/^github(\.com)?\//i, "");
}

function naDraining(r) {
  return (typeof hubInventory === "undefined" ? [] : hubInventory || []).some(x => x.name === r && x.draining);
}
function naRooms() {
  const rooms = (typeof hubRooms === "undefined" ? [] : hubRooms) || [];
  const scoped = typeof roomNow === "function" ? roomNow() : "";
  return typeof hubIsHub !== "undefined" && hubIsHub && !scoped && rooms.length > 1 ? rooms.map(r => r.name) : [];
}
function naRoomName() {
  const scoped = typeof roomNow === "function" ? roomNow() : "";
  const rooms = (typeof hubRooms === "undefined" ? [] : hubRooms) || [];
  return naS.how.room || scoped || (rooms.length === 1 ? rooms[0].name : "") || "this room";
}
function naHarness() {
  const all = launchableHarnesses(naS.how.room || "");
  return all.find(h => h.id === naS.how.harness) || defaultHarness(all);
}
const naCanModel = h => !!(h && ((h.model_args || []).length || (h.model_env || "").trim()));
const naCanEffort = h => !!(h && ((h.effort_args || []).length || (h.effort_env || "").trim()));
const naIsClaude = h => !!(h && hookTargetFor(h) === "claude");

function naDefaultHow() {
  const saved = naRead(NA_HOW_KEY, {});
  const rooms = naRooms();
  const last = typeof lastLaunchRoom === "function" ? lastLaunchRoom() : "";
  const room = rooms.includes(saved.room) ? saved.room : rooms.includes(last) ? last : rooms[0] || "";
  const usable = launchableHarnesses(room);
  const h = usable.find(x => x.id === saved.harness) || defaultHarness(usable);
  return { room, harness: h ? h.id : "", model: saved.model || "", effort: saved.effort || "", setup: saved.setup || "full" };
}
function naSameAsDefault() {
  const d = naDefaultHow(), h = naS.how;
  return ["room", "harness", "model", "effort", "setup"].every(k => (d[k] || "") === (h[k] || ""));
}

function naParse(text) {
  const t = String(text || "").trim();
  if (!t) return null;
  if (naIsPath(t)) return { ref: t.replace(/\\/g, "/").replace(/(.)\/+$/, "$1"), link: null };
  let m = t.match(/^([\w.-]+)\/([\w.-]+)#(\d+)$/);
  if (m) return { ref: "github.com/" + m[1] + "/" + m[2], link: { kind: "issue", num: +m[3], url: "https://github.com/" + m[1] + "/" + m[2] + "/issues/" + m[3] } };
  if (/^[\w.-]+\/[\w.-]+$/.test(t) && !/^github(\.com)?\//i.test(t)) return { ref: "github.com/" + t, link: null };
  const p = parseRepoText(t, false);
  if (!p) return null;
  const ref = p.host + "/" + p.owner + "/" + p.repo;
  m = t.match(/\/(pull|pulls|issues)\/(\d+)/);
  if (m) return { ref, link: { kind: m[1] === "issues" ? "issue" : "pr", num: +m[2], url: t } };
  if (p.branch) return { ref, link: { kind: "branch", head: p.branch, url: t } };
  return { ref, link: null };
}

const naOpens = () => !!(naS.link && naS.link.num);
const naFolder = () => (naS.kind === "folder" && !naS.tw ? naEl("na-cwd").value.trim().replace(/\\/g, "/").replace(/(.)\/+$/, "$1") : "");
function naAutoTitle() {
  const what = naClip(naFirstLine(naS.what), 64);
  if (naFolder()) return what || naShort(naFolder());
  if (!naS.ref) return what;
  const r = naS.link, short = naShort(naS.ref);
  if (r && r.num) return r.title || (short + "#" + r.num + (what ? " " + what : ""));
  if (r && r.kind === "branch") return short + "@" + r.head + (what ? " " + what : "");
  return what;
}
const naTitle = () => naS.titleTouched ? naS.title : naAutoTitle();
const naStripRef = t => t.replace(/^\S+\/\S+?(?:#\d+|@\S+)?(\s+|$)/, "").trim();
function naAutoBranch() {
  if (!naS.ref || naOpens()) return "";
  if (naS.link && naS.link.kind === "branch") return naS.link.head;
  const named = naS.titleTouched ? naStripRef(naS.title) : naFirstLine(naS.what);
  return "claude/" + (naSlug(named, 38) || "work");
}
const naWantedBranch = () => naS.branchTouched ? naS.branch.trim() : naAutoBranch();
function naBranch() {
  const want = naWantedBranch(), c = naS.check;
  if (!c || c.branch !== want) return want;
  if (c.held_at || (c.exists && naS.brChoice !== "reuse")) return c.free || want;
  return want;
}

function naRows() {
  const memo = launchRepoMemo[naS.how.room || ""];
  if (!memo) return null;
  return launchRepoRows(memo).map(r => {
    const ref = r.slug || (r.name && r.name.split("/").length === 3 ? r.name.replace(/^github\//i, "github.com/") : r.path);
    return { ref, name: naShort(ref || r.name), here: !r.slug, tip: r.tip };
  }).filter(r => r.ref);
}
function naRowOf(ref) {
  const rows = naRows() || [];
  const k = launchRepoKey(ref);
  return rows.find(r => launchRepoKey(r.ref) === k) || null;
}
function naListItems() {
  const raw = naEl("na-repo").value.trim(), q = raw.toLowerCase();
  const p = naParse(raw);
  const rows = naRows();
  if (!rows) return [{ empty: "reading the repos…" }];
  const match = rows.filter(r => !q || (p && launchRepoKey(r.ref) === launchRepoKey(p.ref)) ||
    (r.name + " " + r.tip).toLowerCase().includes(q));
  const here = match.filter(r => r.here), hub = match.filter(r => !r.here);
  const items = [];
  if (p && !rows.some(r => launchRepoKey(r.ref) === launchRepoKey(p.ref))) items.push({ ref: p.ref, name: naShort(p.ref), meta: naIsPath(p.ref) ? "this path" : "fetch it" });
  if (here.length) items.push({ sec: q ? "repos" : "recent" }, ...here.map(r => ({ ref: r.ref, name: r.name, meta: "" })));
  if (hub.length) items.push({ sec: "on the hub, not here" }, ...hub.map(r => ({ ref: r.ref, name: r.name, meta: "clone" })));
  if (!items.length) items.push({ empty: rows.length ? "no matches. paste a full repo link works" : "no repos yet" });
  items.push({ ref: "", none: true, name: "no repo", meta: "its own folder" });
  return items;
}
function naHL(name, q) {
  const i = q ? name.toLowerCase().indexOf(q.toLowerCase()) : -1;
  if (i < 0) return esc(name);
  return esc(name.slice(0, i)) + "<b>" + esc(name.slice(i, i + q.length)) + "</b>" + esc(name.slice(i + q.length));
}
function naPaintList() {
  const el = naEl("na-repo-list");
  el.hidden = !naS.listOpen;
  naEl("na-repo").setAttribute("aria-expanded", String(naS.listOpen));
  naSyncPop();
  if (!naS.listOpen) return;
  const q = naEl("na-repo").value.trim();
  const items = naListItems();
  const picks = items.filter(i => i.ref || i.none);
  naS.listIdx = Math.max(0, Math.min(naS.listIdx, picks.length - 1));
  let n = -1;
  el.innerHTML = items.map(i => {
    if (i.empty) return `<div class="empty">${esc(i.empty)}</div>`;
    if (i.sec) return `<div class="sec">${esc(i.sec)}</div>`;
    n++;
    return `<div class="cb-opt ${n === naS.listIdx ? "on" : ""}${i.none ? " none" : ""}" data-n="${n}"><span class="nm">${i.none ? esc(i.name) : naHL(i.name, q)}</span><span class="meta">${esc(i.meta)}</span></div>`;
  }).join("");
  el.querySelectorAll(".cb-opt").forEach(o => o.onmousedown = e => { e.preventDefault(); naPick(picks[+o.dataset.n]); });
  const on = el.querySelector(".cb-opt.on");
  if (on) on.scrollIntoView({ block: "nearest" });
}
function naPick(it) {
  naS.listOpen = false;
  if (!it) { naRender(); return; }
  if (it.none) { naS.check = null; naSetRepo("", null); naEl("na-what").focus(); return; }
  const p = naParse(naEl("na-repo").value);
  naSetRepo(it.ref, p && launchRepoKey(p.ref) === launchRepoKey(it.ref) ? p.link : null);
  naEl("na-title").focus();
}

function naSetRepo(ref, link) {
  naS.ref = ref || "";
  naS.link = link ? Object.assign({}, link) : null;
  naS.brChoice = link && link.kind === "branch" ? "reuse" : "new";
  naEl("na-repo").value = ref ? naShort(ref) + (link && link.num ? "#" + link.num : link && link.head ? "@" + link.head : "") : "";
  if (naS.link && naS.link.num) naRecognise(naS.link);
  naRender();
}

async function naRecognise(link) {
  link.reading = true;
  try {
    const got = await api("/v1/recognise", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ url: link.url }) });
    link.title = (got && got.title) || "";
    link.label = (got && (got.label || got.recogniser)) || "";
  } catch (e) {
    link.problem = /404|no recogniser/i.test(e.message) ? "nothing here knows that link yet" : e.message;
  }
  link.reading = false;
  if (naS && naS.link === link) naRender();
}

function naQueueCheck() {
  clearTimeout(naCheckTimer);
  const want = naWantedBranch();
  if (naS.tw || !naS.ref || naOpens() || !want) { naS.check = null; return; }
  if (naS.check && naS.check.branch === want && naS.check.ref === naS.ref) return;
  const seq = ++naCheckSeq, ref = naS.ref, room = naS.how.room;
  naCheckTimer = setTimeout(async () => {
    let got = null;
    try {
      got = await api("/v1/branches/check?repo=" + encodeURIComponent(ref) + "&branch=" + encodeURIComponent(want),
        { headers: launchRepoHeaders(room) });
    } catch (e) { got = null; }
    if (seq !== naCheckSeq || !naS) return;
    naS.check = got ? Object.assign(got, { ref }) : null;
    naRender();
  }, 250);
}
function naAgo(iso) {
  const s = (Date.now() - Date.parse(iso)) / 1000;
  if (!(s >= 0)) return "";
  if (s < 3600) return Math.max(1, Math.round(s / 60)) + " min ago";
  if (s < 86400) return Math.round(s / 3600) + " hours ago";
  return Math.round(s / 86400) + " days ago";
}
function naHolder(id) {
  const bare = String(id || "").replace(/^.*~/, "");
  return bare ? (lastTasks || []).find(t => String(t.id).replace(/^.*~/, "") === bare) : null;
}
function naPaintConflicts() {
  const el = naEl("na-conf");
  const c = naS.check, want = naWantedBranch();
  if (!c || c.branch !== want || naS.tw) { el.innerHTML = ""; return; }
  if (c.held_at) {
    const t = naHolder(c.held_by);
    const who = t ? `the card <b>${esc(t.display_title || t.title || t.id)}</b>` : `<code>${esc(c.held_at)}</code>`;
    el.innerHTML = `<div class="cf"><div class="msg"><code>${esc(want)}</code> is checked out by ${who}. git keeps a branch in one worktree at a time, so this card gets <code>${esc(c.free)}</code>.</div>` +
      (t ? `<div class="act"><button type="button" class="linkbtn" id="na-open-holder">open that card instead</button></div>` : "") + `</div>`;
    const b = naEl("na-open-holder");
    if (b) b.onclick = () => { if (window.frNoBack) frNoBack(); naEl("na").close(); switchView("terms"); openTerm(t); };
    return;
  }
  if (c.exists) {
    const last = c.last ? ", the last one " + naAgo(c.last) : "";
    el.innerHTML = `<div class="cf"><div class="msg">the branch <code>${esc(want)}</code> already exists: ${c.ahead} commits past its base${esc(last)}.</div>` +
      `<div class="act"><div class="seg"><button type="button" data-v="new" class="${naS.brChoice !== "reuse" ? "on" : ""}">new branch <code>${esc(c.free)}</code></button>` +
      `<button type="button" data-v="reuse" class="${naS.brChoice === "reuse" ? "on" : ""}">continue on <code>${esc(want)}</code></button></div></div></div>`;
    el.querySelectorAll(".seg button").forEach(b => b.onclick = () => { naS.brChoice = b.dataset.v; naRender(); });
    return;
  }
  el.innerHTML = "";
}

function naGroupChoices(sel, tagsOn) {
  const p = typeof groupingPrefs === "function" ? groupingPrefs() : {};
  const named = p.mode === "custom" && Array.isArray(p.groups) ? p.groups : [];
  const tags = [], now = Date.now();
  if (tagsOn) (lastTasks || []).filter(t => cardState(t) !== "off" || cardIdleSeconds(t, now) < 30 * 86400)
    .forEach(t => (t.tags || []).forEach(g => tags.push(g)));
  return [...new Set([...sel, ...naRead(NA_RECENT_GROUPS_KEY, []), ...named, ...tags])].filter(isPickableGroup);
}
function naGroupCount(g) { return (lastTasks || []).filter(t => (t.tags || []).includes(g)).length; }
function naSyncPop() {
  document.querySelectorAll("#na .dlg-body").forEach(b =>
    b.classList.toggle("popped", !!b.querySelector('.gpick[data-open="1"], #na-repo-list:not([hidden])')));
}
function naPaintGroups(root, sel, set) {
  root._paint = () => naPaintGroups(root, sel, set);
  const open = root.dataset.open === "1";
  const q = root.dataset.q || "", tagsOn = root.dataset.tags === "1";
  const all = naGroupChoices(sel, tagsOn).filter(g => g.toLowerCase().includes(q.trim().toLowerCase()))
    .sort((a, b) => (sel.includes(b) - sel.includes(a)) || naGroupCount(b) - naGroupCount(a) || a.localeCompare(b));
  const make = groupNameOf(q);
  const fresh = make && isPickableGroup(make) && !all.some(g => groupNameOf(g) === make) ? make : "";
  root.innerHTML =
    `<button type="button" class="gp-field" aria-expanded="${open}" aria-haspopup="listbox">` +
      (sel.length ? sel.map(g => `<span class="chip accent">${esc(g)}</span>`).join("") : `<span class="ph">no group</span>`) +
      `<span class="caret">▾</span></button>` +
    (open ? `<div class="gp-list" role="listbox"><div class="gp-tools"><input type="text" class="gp-q" placeholder="find or make a group" value="${esc(q)}">` +
      `<label class="check"><input type="checkbox" class="gp-tg" ${tagsOn ? "checked" : ""}><span>include tags</span></label></div>` +
      (fresh ? `<div class="gp-make" role="option"><span>${esc(fresh)}</span><kbd>&#9166;</kbd><span class="n">new group</span></div>` : "") +
      (all.length ? all.map(g =>
      `<label class="check"><input type="checkbox" data-g="${esc(g)}" ${sel.includes(g) ? "checked" : ""}><span>${esc(g)}</span>` +
      `<span class="n">${naGroupCount(g) || ""}</span></label>`).join("") : fresh ? "" : `<div class="empty">no groups yet</div>`) + `</div>` : "");
  naSyncPop();
  root.querySelector(".gp-field").onclick = () => {
    root.dataset.open = open ? "" : "1";
    root.dataset.q = "";
    root._paint();
    const c = !open && root.querySelector(".gp-q");
    if (c) c.focus();
  };
  const qi = root.querySelector(".gp-q");
  const take = () => {
    const g = fresh || all.find(x => groupNameOf(x) === make);
    if (!g) return;
    root.dataset.q = "";
    set(sel.includes(g) ? sel : [...sel, g]);
    const n = root.querySelector(".gp-q");
    if (n) n.focus();
  };
  if (qi) {
    qi.oninput = () => { root.dataset.q = qi.value; root._paint(); const n = root.querySelector(".gp-q"); n.focus(); n.setSelectionRange(n.value.length, n.value.length); };
    qi.onkeydown = e => { if (e.key === "Enter") { e.preventDefault(); e.stopPropagation(); take(); } };
    root.querySelector(".gp-tg").onchange = e => { root.dataset.tags = e.target.checked ? "1" : ""; root._paint(); };
  }
  const mk = root.querySelector(".gp-make");
  if (mk) mk.onmousedown = e => { e.preventDefault(); take(); };
  root.querySelectorAll(".gp-list input[data-g]").forEach(c => c.onchange = () => {
    const g = c.dataset.g;
    set(c.checked ? [...sel, g] : sel.filter(x => x !== g));
    const again = root.querySelector(`.gp-list input[data-g="${CSS.escape(g)}"]`);
    if (again) again.focus();
  });
  root.onkeydown = e => {
    if (e.key === "Escape" && root.dataset.open === "1") {
      e.preventDefault(); e.stopPropagation();
      root.dataset.open = "";
      root._paint();
      root.querySelector(".gp-field").focus();
    }
  };
}
document.addEventListener("mousedown", e => {
  document.querySelectorAll('#na .gpick[data-open="1"]').forEach(r => {
    if (!r.contains(e.target)) { r.dataset.open = ""; r._paint(); }
  });
});

function naSummary() {
  const h = naHarness(), how = naS.how;
  if (!h) return "<b>" + esc(naRoomName()) + "</b> · no runner here";
  const parts = ["<b>" + esc(naRoomName()) + "</b>", esc(h.label || h.id)];
  if (naCanModel(h) && how.model) parts.push(esc(naModelLabel(how.model)));
  if (naCanEffort(h) && how.effort) parts.push(esc(how.effort) + " effort");
  if (naIsClaude(h)) parts.push(esc((NA_SETUPS.find(s => s[0] === how.setup) || NA_SETUPS[0])[1]));
  return parts.join(" · ") + (naSameAsDefault() ? "" : ' <span class="ch">• changed</span>');
}
function naModelLabel(id) {
  const m = (modelPicker || []).find(x => (x.ID || x.model) === id);
  return m ? (m.Label || m.label || id) : id;
}
function naPaintHow() {
  const el = naEl("na-how"), how = naS.how, h = naHarness();
  const rows = [];
  const seg = (k, opts) => `<div class="seg" data-k="${k}">` + opts.map(([v, label, sub]) =>
    `<button type="button" data-v="${esc(v)}" class="${(how[k] || "") === v ? "on" : ""}">${esc(label)}${sub ? `<span class="sub">${esc(sub)}</span>` : ""}</button>`).join("") + `</div>`;
  const rooms = naRooms();
  if (rooms.length) rows.push(["room", seg("room", rooms.map(r => [r, r, naDraining(r) ? "draining" : ""]))]);
  const usable = launchableHarnesses(how.room || "");
  rows.push(["runner", usable.length ? seg("harness", usable.map(x => [x.id, x.label || x.id]))
    : `<span class="none">no runner on ${esc(naRoomName())} is turned on and installed</span>`]);
  if (naCanModel(h)) rows.push(["model", seg("model", [["", "default"]].concat((modelPicker || []).map(m => [m.ID || m.model, m.Label || m.label || m.ID || m.model])))]);
  if (naCanEffort(h)) rows.push(["effort", seg("effort", NA_EFFORTS.map(v => [v, v || "default"]))]);
  if (naIsClaude(h)) rows.push(["setup", seg("setup", NA_SETUPS)]);
  const same = naSameAsDefault();
  const save = `<div class="savebar">` + (naS.savedFlash ? `<span class="ok">✓ saved: every new agent starts like this</span>`
    : same ? "" : `<span>changed for this launch only</span>`) +
    `<button type="button" id="na-save" ${same ? "disabled" : ""}>save as default</button></div>`;
  el.innerHTML = rows.map(([k, body], i) => `<span class="k">${k}</span><div class="rowend">${body}${i === rows.length - 1 ? save : ""}</div>`).join("");
  el.querySelectorAll(".seg[data-k]").forEach(sg => sg.querySelectorAll("button").forEach(b => b.onclick = () => {
    naS.how[sg.dataset.k] = b.dataset.v;
    if (sg.dataset.k === "room") {
      const u = launchableHarnesses(b.dataset.v);
      if (!u.some(x => x.id === naS.how.harness)) naS.how.harness = (defaultHarness(u) || {}).id || "";
      naS.check = null;
      naLoadRepos();
    }
    naS.savedFlash = false;
    naRender();
  }));
  naEl("na-save").onclick = () => {
    naWrite(NA_HOW_KEY, Object.assign({}, naS.how));
    naS.savedFlash = true;
    naRender();
  };
}

function naPaintPreview(title, br) {
  const h = naHarness(), how = naS.how, r = naS.link, el = naEl("na-preview");
  // Folder mode names the folder and never the repo picked before the switch. A copy of a folder lives under the card root,
  // so its line says whose copy it is and not the original's path.
  const fold = naS.kind === "folder" && !naS.tw, dir = naFolder();
  const short = !fold && naS.ref ? naShort(naS.ref) : "";
  const where = fold ? (!dir ? "pick a folder" : naS.copy ? "a copy of " + naShort(dir) + ", on its own branch" : dir) :
    !short ? "its own folder under the card root" : r && r.num ? short + "#" + r.num + ", on the branch the room names" : short + ":" + br;
  const pinTip = naS.pinned ? "pinned when it starts. click to unpin" : "keep it at the top and in terminals when it starts";
  const model = h && naCanModel(h) && how.model ? naModelLabel(how.model) : "";
  const effort = h && naCanEffort(h) && how.effort ? how.effort + " effort" : "";
  const rooms = naRooms(), room = how.room || "";
  const chips = naS.groups.map(g => `<span class="chip accent">${esc(g)}</span>`).join("") +
    (model || effort ? `<span class="chip" data-tip="started with this model and effort">${esc([model, effort].filter(Boolean).join(" · "))}</span>` : "") +
    (r && r.num ? `<span class="chip" data-tip="${esc(r.url)}">#${r.num}</span>` : "") +
    (rooms.length && room ? `<span class="chip room" style="--rhue:${roomHue(room)}" data-tip="this card runs in room ${esc(room)}">${esc(room)}</span>` : "");
  el.innerHTML = `<div class="term-list na-pv"><div class="card tab"><div class="card-line"><div class="title">` +
    `<span class="pin ${naS.pinned ? "on" : ""}" id="na-pin" role="button" tabindex="0" aria-label="${pinTip}" data-tip="${pinTip}">${naS.pinned ? "&#9733;" : "&#9734;"}</span>` +
    runnerMark(h ? hookTargetFor(h) || h.label || h.id : "") +
    `<span class="tstack"><span class="tname${title.trim() ? "" : " ph"}">${esc(title.trim() || "what the card is called")}</span>` +
    // .tpath is rtl to cut at the front, which moves a leading slash to the end without the marks.
    `<span class="tpath">&lrm;${esc(where)}&lrm;</span></span></div>` +
    `<div class="chips">${chips}</div></div></div></div>`;
  const pin = naEl("na-pin");
  pin.onclick = () => { naS.pinned = !naS.pinned; naRender(); };
  pin.onkeydown = e => { if (e.key === " " || e.key === "Enter") { e.preventDefault(); e.stopPropagation(); pin.click(); } };
}

function naRender() {
  // Held while a copy of a folder launches as a repo, so the dialog keeps showing the folder the user picked.
  if (!naS || naS.frozen) return;
  const d = naEl("na");
  d.classList.toggle("tw-mode", naS.tw);
  naEl("na-h").textContent = naS.clone ? "duplicate agent" : naS.tw ? "⚡ quick throwaway" : "new agent";
  naEl("na-repo-clr").hidden = !naEl("na-repo").value;

  const res = naEl("na-resolved"), r = naS.link, room = esc(naRoomName());
  const row = naS.ref ? naRowOf(naS.ref) : null;
  if (r && r.num) {  } else if (r && r.num) {
    const k = r.kind === "pr" ? "pr" : "issue";
    res.innerHTML = r.reading ? `<span class="spin"></span><span class="txt">reading ${esc(naShort(naS.ref))}#${r.num}…</span>`
      : `<span class="kind ${k}">${k} #${r.num}</span><span class="txt">${esc(r.title || r.problem || "")}${r.title ? " · " : ""}${r.title ? "the room names its branch" : ""}</span>`;
  } else if (r && r.kind === "branch") {
    res.innerHTML = `<span class="kind branch">branch</span><span class="txt">continues <b>${esc(r.head)}</b></span>`;
  } else if (naS.ref && !naRows()) {
    res.innerHTML = "";
  } else if (naS.ref && !row) {
    res.innerHTML = naIsPath(naS.ref) ? "" : `<span class="kind clone">fetch</span><span class="txt">not on the hub yet: fetched from ${esc(naS.ref.split("/")[0])} first</span>`;
  } else if (naS.ref && !row.here) {
    res.innerHTML = `<span class="kind clone">clone</span><span class="txt">on the hub, not on ${room}: cloned first</span>`;
  } else {
    res.innerHTML = naS.ref ? `<span class="txt" style="color:var(--dim)">a new worktree under the card root</span>` : "";
  }

  naPaintGroups(naEl("na-groups"), naS.groups, gs => { naS.groups = gs; naRender(); });

  const t = naTitle();
  if (document.activeElement !== naEl("na-title")) naEl("na-title").value = t;
  naQueueCheck();
  const br = naBranch();
  if (document.activeElement !== naEl("na-branch")) naEl("na-branch").value = br;
  naEl("na-brline").style.visibility = naS.ref && !naOpens() && !naFolder() ? "" : "hidden";
  const fold = naS.kind === "folder";
  naEl("na-repo").closest(".cb").hidden = fold;
  naEl("na-cwd").hidden = !fold;
  naEl("na-cwd-browse").hidden = !fold;
  naEl("na-cwd").placeholder = naCwdHint();
  naEl("na-kind-lbl").textContent = fold ? "folder" : "repo";
  naEl("na-kind").querySelectorAll("button").forEach(b => b.classList.toggle("on", b.dataset.v === (fold ? "folder" : "repo")));
  naEl("na-brline").classList.toggle("moved", br !== naWantedBranch());
  naPaintConflicts();
  naEl("na-need").hidden = !!t.trim();
  if (t.trim()) naEl("na-title").classList.remove("missing");
  naEl("na-reset").hidden = !(naS.titleTouched || naS.branchTouched) || !naS.ref;
  naEl("na-reset").textContent = naS.link ? "\u21BA from the link" : "\u21BA name it again";

  naPaintPreview(t, br);
  naEl("na-sum").innerHTML = naSummary();
  naEl("na-change").textContent = naS.howOpen ? "close" : "change";
  naEl("na-change").setAttribute("aria-expanded", String(naS.howOpen));
  naEl("na-how").hidden = !naS.howOpen;
  if (naS.howOpen) naPaintHow();
  naGoLabel(naS.tw ? "start throwaway" : "launch");
  naEl("na-go").disabled = !naHarness();
  naPaintList();
}
// The launch button's word. Not while a launch is in flight: `busyWhile` has swapped the button's contents for a spinner
// and "starting...", and the first child is then the spinner, which turned "launch" and spun it over the busy label.
function naGoLabel(text) {
  const go = naEl("na-go");
  if (go.dataset.busy || !go.firstElementChild || go.firstElementChild.classList.contains("busy-spin")) return;
  go.firstElementChild.textContent = text;
}
// A folder as the room's machine writes one. A room that does not say its OS is guessed from this browser.
function naCwdHint() {
  const rooms = (typeof hubRooms === "undefined" ? [] : hubRooms) || [];
  const r = rooms.find(x => x.name === naRoomName());
  const os = (r && r.os) || (/Win/.test(navigator.platform || "") ? "windows" : /Mac/.test(navigator.platform || "") ? "darwin" : "linux");
  return os === "windows" ? "C:/git/myproject" : os === "darwin" ? "/Users/you/git/myproject" : "/home/you/git/myproject";
}
function naSay(text, warn) {
  const n = naEl("na-note");
  n.textContent = text || "";
  n.classList.toggle("warn", !!warn);
}

// The board's directory picker over a field, then `input` on it so the dialog reads the new value.
// `fresh` empties the field first, so closing the picker with no pick leaves it empty and `then` gets "".
function naBrowse(fieldID, then, fresh) {
  const dlg = document.getElementById("browse");
  if (fresh) naEl(fieldID).value = "";
  dlg.addEventListener("close", () => {
    const f = naEl(fieldID);
    f.dispatchEvent(new Event("input", { bubbles: true }));
    if (then) then(f.value.trim());
  }, { once: true });
  browseInto(fieldID);
}
naEl("na-cwd-browse").onclick = () => naBrowse("na-cwd");

// A repo is copied under the room's projects folder. A room with none cannot clone, and its refusal is met with a picker
// for the folder in place of a command to run. The pick is saved as the projects folder and the launch goes on.
const naNoCloneFolder = msg => /\b(scm folder|scm_root|nowhere to clone|projects folder|clone folder)\b/i.test(msg || "");
function naOfferCloneFolder(msg) {
  naSay(msg, true);
  const b = document.createElement("button");
  b.type = "button"; b.className = "linkbtn"; b.id = "na-pickclone"; b.textContent = "choose a projects folder";
  b.onclick = () => naBrowse("na-clonedir", async dir => {
    if (!dir) return;
    try {
      await api("/v1/settings", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ launch_folder: dir }) });
    } catch (e) { naSay("could not save that folder: " + e.message, true); return; }
    naSay("projects folder set to " + dir);
    naLaunch(naS.tw);
  }, true);
  naEl("na-note").append(" ", b);
}

async function naLoadRepos() {
  const room = naS.how.room || "";
  if (await loadLaunchRepos(room) && naS && naEl("na").open && (naS.how.room || "") === room) naRender();
}

async function openNewAgent(tw, prefill, clone) {
  await loadHarnesses(true);
  if (!allHarnesses.some(h => h.enabled)) { openLaunch(); return; }
  naS = {
    tw: !!tw, ref: "", link: null, what: "", title: "", titleTouched: false, branch: "", branchTouched: false,
    groups: naRead(NA_GROUPS_KEY, []), how: naDefaultHow(), howOpen: false, savedFlash: false,
    kind: "repo", listOpen: false, listIdx: 0, brChoice: "new", check: null, pinned: false, clone: null
  };
  if (clone) Object.assign(naS, clone.state, { clone: clone.src });
  naEl("na-what").value = clone ? "copy of " + clone.src.title : "";
  naEl("na-repo").value = clone ? naShort(naS.ref) : "";
  naEl("na-title").classList.remove("missing");
  naEl("na-cwd").value = "";
  attachFolderComplete(naEl("na-cwd"));
  let lf = {};
  if (!clone && !tw) { try { lf = await api("/v1/settings"); } catch (e) {} }
  if (lf.launch_folder) naEl("na-cwd").value = lf.launch_folder + "/";
  // What the projects dialog saved, for whatever decorates this dialog (js/firstrun.js reads it for in place or in a copy).
  naS.launchMode = lf.launch_mode || "";
  naEl("na-groups").dataset.open = "";
  naSay("");
  naGrowWhat();
  naEl("na").showModal();
  naRender();
  naLoadRepos();
  const start = clone || tw ? "" : naRead(NA_START_KEY, "");
  const p = prefill || start ? naParse(prefill || start) : null;
  if (p) naSetRepo(p.ref, p.link);
  else if (lf.launch_mode === "place") { naS.kind = "folder"; naRender(); naEl("na-cwd").focus(); return; }
  if (clone) naEl("na-title").focus();
  else if (p || tw) naEl("na-what").focus();
  else naEl("na-repo").focus();
}

async function naOpenInGroup(g) {
  await openNewAgent(false);
  if (!naS) return;
  naS.groups = [g];
  naRender();
}

// Capture, so the heading's own click (fold) never sees a press on its +.
document.addEventListener("click", e => {
  const b = e.target.closest && e.target.closest(".tgroup .tgadd");
  if (!b) return;
  e.preventDefault();
  e.stopPropagation();
  naOpenInGroup(b.dataset.gnew);
}, true);

naEl("na-repo").addEventListener("click", () => { naS.listOpen = true; naS.listIdx = 0; naRender(); });
naEl("na-repo").addEventListener("blur", () => {
  setTimeout(() => {
    if (!naS || !naS.listOpen) return;
    naS.listOpen = false;
    const p = naParse(naEl("na-repo").value);
    if (p && (p.ref !== naS.ref || JSON.stringify(p.link) !== JSON.stringify(naS.link && { kind: naS.link.kind, num: naS.link.num, url: naS.link.url, head: naS.link.head }))) naSetRepo(p.ref, p.link);
    else if (!naEl("na-repo").value.trim()) { naS.ref = ""; naS.link = null; }
    naRender();
  }, 0);
});
naEl("na-repo").addEventListener("input", () => {
  const p = naParse(naEl("na-repo").value);
  if (p && p.link) { naS.listOpen = false; naSetRepo(p.ref, p.link); naEl("na-what").focus(); return; }
  naS.listOpen = true;
  naS.listIdx = 0;
  naRender();
});
naEl("na-repo").addEventListener("keydown", e => {
  const picks = naListItems().filter(i => i.ref || i.none);
  if (e.key === "ArrowDown") { e.preventDefault(); naS.listOpen = true; naS.listIdx = Math.min(naS.listIdx + 1, picks.length - 1); naPaintList(); }
  else if (e.key === "ArrowUp") { e.preventDefault(); naS.listIdx = Math.max(naS.listIdx - 1, 0); naPaintList(); }
  else if (e.key === "Enter" && naS.listOpen && !(e.ctrlKey || e.metaKey)) { e.preventDefault(); e.stopPropagation(); naPick(picks[naS.listIdx]); }
  else if (e.key === "Escape" && naS.listOpen) { e.preventDefault(); e.stopPropagation(); naS.listOpen = false; naRender(); }
});
naEl("na-repo-clr").onclick = () => { naS.ref = ""; naS.link = null; naS.check = null; naEl("na-repo").value = ""; naEl("na-repo").focus(); };

naEl("na-what").addEventListener("input", () => {
  const v = naEl("na-what").value, url = (v.match(/https?:\/\/\S+/i) || [])[0];
  const p = url && !naS.tw ? naParse(url) : null;
  if (p && (p.ref !== naS.ref || (p.link && (!naS.link || p.link.url !== naS.link.url)))) {
    if (v.trim() === url) naEl("na-what").value = "";
    naSetRepo(p.ref, p.link);
  }
  naS.what = naEl("na-what").value;
  naGrowWhat();
  naRender();
});
function naGrowWhat() {
  const w = naEl("na-what");
  w.style.height = "36px";
  if (w.scrollHeight > w.clientHeight) w.style.height = Math.min(w.scrollHeight + 2, 132) + "px";
  w.style.overflowY = w.scrollHeight > 132 ? "auto" : "hidden";
}
naEl("na-title").addEventListener("input", () => { naS.title = naEl("na-title").value; naS.titleTouched = true; naRender(); });
naEl("na-branch").addEventListener("input", () => { naS.branch = naEl("na-branch").value; naS.branchTouched = true; naRender(); });
naEl("na-reset").onclick = () => { naS.titleTouched = naS.branchTouched = false; naRender(); };
naEl("na-change").onclick = () => { naS.howOpen = !naS.howOpen; naRender(); };
naEl("na-kind").querySelectorAll("button").forEach(b => b.onclick = () => {
  naS.kind = b.dataset.v;
  naS.listOpen = false;
  // What the last launch said belongs to the mode it was tried in.
  naSay("");
  document.querySelectorAll("#na .busy-why").forEach(x => x.remove());
  naRender();
  naEl(naS.kind === "folder" ? "na-cwd" : "na-repo").focus();
});
naEl("na-cwd").addEventListener("input", naRender);
naEl("na-x").onclick = () => naEl("na").close();
naEl("na").addEventListener("close", () => { naEl("na-preview").innerHTML = ""; });
naEl("na-full").onclick = () => { naS.tw = false; naRender(); naEl("na-repo").focus(); };
naEl("na-go").onclick = () => naLaunch(naS.tw);
naEl("na-tw").onclick = () => naLaunch(true);
naEl("na").addEventListener("keydown", e => {
  if (e.key !== "Enter" || e.isComposing) return;
  const t = e.target;
  if (t.id === "na-what" && e.shiftKey) return;
  if (t.tagName === "BUTTON" || (t.closest && t.closest(".gpick"))) return;
  e.preventDefault();
  naLaunch(e.ctrlKey || e.metaKey ? true : naS.tw);
});

function naCloneItem(id, t) {
  const why = t.worktree ? "" : "this card has no folder to copy";
  return {
    label: "duplicate agent", limited: !!why, tip: why,
    help: "Opens the new agent form filled in from this card: a new worktree on a new branch from its commit, its " +
      "uncommitted changes, its runner settings and BRIEF.md, and, on a runner that can, a fork of its conversation. This card is untouched.",
    act: () => why ? toast("cannot clone", why) : openCloneCard(id, t)
  };
}
async function openCloneCard(id, t) {
  const tags = t.tags || [], tagged = k => tags.filter(g => g.startsWith(k)).map(g => g.slice(k.length));
  const title = (t.overrides && t.overrides.title) || t.title || t.display_title || id;
  const setup = tags.includes("atrium:superlean") ? "superlean" : tags.includes("atrium:lean") ? "lean" : "full";
  let src;
  try { src = await api(`/v1/tasks/${id}/clone`); } catch (e) {
    if (t.repo) { toast("cannot clone", e.message); return; }
    // A card with no repo has no checkout to copy, so its duplicate is a new empty home with the same settings.
    await openNewAgent(false, "", {
      state: { ref: "", title, titleTouched: true, groups: tags.filter(isPickableGroup),
        how: { room: roomOf(id), harness: t.runner, model: t.model || "", effort: t.effort || "", setup } },
      src: { id: id.replace(/^.*~/, ""), title, runner: t.runner, home: true }
    });
    return;
  }
  await openNewAgent(false, "", {
    state: {
      ref: src.repo || t.repo || "", title: "", titleTouched: true,
      groups: tags.filter(isPickableGroup),
      how: { room: roomOf(id), harness: t.runner, model: t.model || "", effort: t.effort || "", setup }
    },
    src: {
      id: id.replace(/^.*~/, ""), title, runner: t.runner, noFork: src.no_fork || "", head: src.head || "", dirty: src.dirty || [], brief: src.brief || "",
      base: src.head || "", argv: t.launch_args || [], theme: t.theme || "",
      agents: tagged("atrium:agent:").join(","), skills: tagged("atrium:skill:").join(",")
    }
  });
}
function naCloneNoFork(c) {
  const h = naHarness();
  if (c.noFork) return c.noFork;
  if (!h || h.id !== c.runner) return "a conversation can only be forked on the runner that holds it";
  return (h.fork_args || []).length ? "" : "this runner has no recipe to fork a conversation";
}
function naCloneBody(body, c) {
  const list = k => (c[k] || "").split(",").filter(Boolean);
  Object.assign(body, { clone_of: c.id, clone_carry: c.dirty.length > 0, clone_fork: !naCloneNoFork(c),
    base: c.base, theme: c.theme, brief: c.brief, args: c.argv });
  if ((body.lean || body.superlean) && list("agents").length) body.lean_agents = list("agents");
  if ((body.lean || body.superlean) && list("skills").length) body.lean_skills = list("skills");
}
function naBody(h) {
  const how = naS.how, body = { harness: h.id, prompt: naEl("na-what").value.trim() };
  if (naCanModel(h) && how.model) body.model = how.model;
  if (naCanEffort(h) && how.effort) body.effort = how.effort;
  if (naIsClaude(h) && how.setup === "lean") body.lean = true;
  if (naIsClaude(h) && how.setup === "superlean") body.superlean = true;
  return body;
}

// naDrainOK is the human's yes to a launch on a draining room, for the one retry.
let naDrainOK = false;

async function naLaunch(tw) {
  const h = naHarness();
  if (!h) return;
  const title = naTitle().trim();
  if (!tw && !title) {
    naEl("na-title").classList.add("missing");
    naEl("na-title").focus();
    return;
  }
  naS.tw = !!tw;
  const room = naS.how.room || "";
  const headers = launchRepoHeaders(room, { "Content-Type": "application/json" });
  if (naDrainOK) headers["X-Atrium-Drain-Approved"] = "yes";
  const body = naBody(h);
  return busyWhile("na-go", async () => {
    naSay("");
    let task;
    try {
      if (tw) {
        const what = naFirstLine(body.prompt);
        task = await api("/v1/launch", { method: "POST", headers,
          body: JSON.stringify(Object.assign(body, { throwaway: true, cwd: "", title: naClip(what, 70) || "throwaway" })) });
      } else if (naFolder()) {
        task = await api("/v1/launch", { method: "POST", headers,
          body: JSON.stringify(Object.assign(body, { cwd: naFolder(), title, tags: naS.groups.slice() })) });
      } else if (naOpens()) {
        const out = await api("/v1/open", { method: "POST", headers, body: JSON.stringify({
          url: naS.link.url, title, prompt: body.prompt, harness: h.id, model: body.model || "", effort: body.effort || "", pick: !!room }) });
        if (out.card && naS.groups.length) await naTag(out.card, naS.groups);
        task = out.card ? await api("/v1/tasks/" + encodeURIComponent(out.card)) : null;
      } else {
        if (naS.ref && !naRowOf(naS.ref) && typeof hubIsHub !== "undefined" && hubIsHub && !naIsPath(naS.ref)) {
          naSay("the hub is fetching " + naShort(naS.ref) + "…");
          await api("/_hub/git/init", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ url: "https://" + naS.ref }) });
          naSay("");
        }
        Object.assign(body, { cwd: "", title, tags: naS.groups.slice() });
        if (naS.ref) {
          const c = naS.check, br = naBranch();
          Object.assign(body, { repo: naS.ref, branch: br });
          if (naS.link && naS.link.kind === "branch" && br === naS.link.head && !(c && c.exists)) body.base = "origin/" + br;
          if (naS.clone) naCloneBody(body, naS.clone);
        } else {
          body.home = true;
        }
        task = await api("/v1/launch", { method: "POST", headers, body: JSON.stringify(body) });
      }
    } catch (e) {
      if (/is draining/.test(e.message) && !naDrainOK && confirm("This room is draining. Launch here anyway?")) {
        naDrainOK = true;
        try { return await naLaunch(tw); } finally { naDrainOK = false; }
      }
      if (naNoCloneFolder(e.message)) naOfferCloneFolder(e.message); else naSay(e.message, true);
      return;
    }
    if (!tw && naS.pinned && task) task = await naPin(task);
    if (!tw) {
      naWrite(NA_GROUPS_KEY, naS.groups);
      naWrite(NA_RECENT_GROUPS_KEY, [...new Set([...naS.groups, ...naRead(NA_RECENT_GROUPS_KEY, [])])].slice(0, 12));
      naNameGroups(naS.groups);
    }
    if (!tw) { try { localStorage.removeItem(NA_START_KEY); } catch (e) {} }
    naEl("na").close();
    if (typeof rememberLaunchRoom === "function") rememberLaunchRoom(room, task && task.id);
    if (!task) { switchView("board"); return; }
    cardLaunched(task);
    if (typeof refresh === "function") refresh();
    if (task.supervised) { switchView("terms"); openTerm(task); return; }
    switchView("board");
  }, "starting…");
}

// The custom grouping draws only the groups on its list, so a group picked here joins it.
function naNameGroups(gs) {
  if (typeof groupingPrefs !== "function") return;
  const p = groupingPrefs("terms"), groups = Array.isArray(p.groups) ? p.groups.slice() : [];
  const fresh = gs.map(groupNameOf).filter(g => g && !groups.includes(g));
  if (!fresh.length) return;
  const made = Object.assign({}, p.made);
  fresh.forEach(g => { groups.push(g); made[g] = Date.now(); });
  setGrouping({ groups, made }, "terms");
}

// The open verb makes the card and knows nothing of groups, so they are patched on after.
async function naTag(id, groups) {
  const t = await api("/v1/tasks/" + encodeURIComponent(id)).catch(() => null);
  const tags = [...new Set([...((t && t.tags) || []), ...groups])];
  await api("/v1/tasks/" + encodeURIComponent(id), { method: "PATCH", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ tags }) }).catch(e => toast("could not put it in its groups", e.message));
}

async function naPin(task) {
  try {
    await api("/v1/tasks/" + encodeURIComponent(task.id), { method: "PATCH", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ pinned: true }) });
    return Object.assign({}, task, { pinned: true });
  } catch (e) {
    toast("could not pin it", e.message);
    return task;
  }
}
