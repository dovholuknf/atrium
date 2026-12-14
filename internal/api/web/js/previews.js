// Share previews with anyone: one entry in Accessing Atrium, one card under Configured access modes and the list of
// pages on that share. It speaks /v1/previews/ on whichever machine the board is looking at: the hub's in the ALL view,
// a room's when one is named. access.js calls pvLoad, pvMenuItem, pvForm and pvCard.

const pvUI = { s: null, checks: [], timer: 0 };

async function pvCall(method, path, body) {
  const r = await fetch("/v1/previews" + path, {
    method, headers: { "Content-Type": "application/json" }, body: body ? JSON.stringify(body) : undefined });
  if (!r.ok) {
    let m = "";
    try { m = (await r.text()).trim(); const j = JSON.parse(m); if (j && j.error) m = j.error; } catch (e) { /* plain text */ }
    throw new Error(m || r.statusText);
  }
  return r.json();
}

async function pvLoad() {
  try { pvUI.s = await pvCall("GET", "/share"); } catch (e) { pvUI.s = null; }
}

const PV_ICO = () => `<span class="ac-ico" data-kind="zrok">${zrokLogo()}<i class="ac-badge"><svg viewBox="0 0 12 12" aria-hidden="true" ` +
  `fill="none" stroke="currentColor" stroke-width="1.1"><path d="M3 1.5h4l2 2v7H3z"/><path d="M7 1.5v2h2"/></svg></i></span>`;

const PV_LINKS = { "1h": "1 hour", "1d": "1 day", "7d": "7 days", "30d": "30 days", never: "never" };
const PV_PERMS = [["anyone", "anyone with the link"], ["password", "password"], ["signin", "sign in"]];

function pvMenuItem() {
  const set = pvUI.s && pvUI.s.set;
  return [PV_ICO(), "Share previews with anyone",
    set ? "Already set up. Edit it instead" : "Share one page at a time, open to anyone, behind a password, or behind a sign in"];
}

function pvOpen() {
  accessUI.menu = false;
  accessUI.adding = "previews";
  accessUI.form = { perm: ((pvUI.s || {}).config || {}).perm || "anyone" };
  accessUI.fresh = true;
  pvUI.checks = [];
  paintAccess();
  pvCheckSoon();
}

function pvPerm(v) { accessUI.form.perm = v; paintAccess(); pvCheckSoon(); }

function pvFormBody() {
  const f = accessUI.form, c = (pvUI.s || {}).config || {};
  const val = (id, d) => { const el = document.getElementById("ac-f-pv-" + id); return el ? el.value : d; };
  const perm = val("perm", f.perm || c.perm || "anyone");
  return {
    env: val("env", c.env || ""), name: val("name", c.name || "atrium-previews"), links: val("links", c.links || "1d"), perm,
    user: val("user", c.user || ""), pass: val("pass", ""), provider: val("prov", c.provider || "google"),
    allow: val("allow", (c.allow || []).join("\n")).split(/[\s,]+/).filter(Boolean),
    on: (document.getElementById("ac-f-pv-on") || { checked: true }).checked
  };
}

function pvCheckSoon() { clearTimeout(pvUI.timer); pvUI.timer = setTimeout(pvCheck, 250); }

async function pvCheck() {
  if (accessUI.adding !== "previews") return;
  try { pvUI.checks = await pvCall("POST", "/check", pvFormBody()); } catch (e) { pvUI.checks = [{ what: "setup", ok: false, why: e.message }]; }
  pvShowChecks();
}

function pvShowChecks() {
  const box = document.getElementById("ac-checks"), add = document.getElementById("ac-add");
  if (!box) return;
  box.innerHTML = pvUI.checks.map(c => `<div><b style="color:${c.ok ? "#2f9e44" : "#c92a2a"}">${c.ok ? "&#10003;" : "&#10007;"}</b> ${acEsc(c.why)}</div>`).join("");
  if (add) add.disabled = pvUI.checks.some(c => !c.ok);
}

async function pvSave() {
  const add = document.getElementById("ac-add");
  if (add) add.disabled = true;
  try {
    pvUI.s = await pvCall("PUT", "/share", pvFormBody());
    accessUI.adding = ""; accessUI.form = {};
    await accessRefresh("saved");
  } catch (e) { accessUI.msg = e.message; paintAccess(); pvCheckSoon(); }
}

function pvPermFields(perm, c) {
  const pro = (pvUI.s || {}).providers || ["google", "github"];
  if (perm === "password") return accessRow("pv-user", "username", `<input id="ac-f-pv-user" value="${acEsc(c.user || "reader")}" spellcheck="false" autocomplete="off">`,
      "The username people type before the password.") +
    accessRow("pv-pass", "password", `<input id="ac-f-pv-pass" type="password" autocomplete="new-password" placeholder="${c.pass_set ? "kept as it is" : ""}">`,
      "The password people type. Everyone who has the link uses the same one.");
  if (perm === "signin") return accessRow("pv-prov", "provider", `<select id="ac-f-pv-prov">${pro.map(p =>
      `<option value="${p}" ${c.provider === p ? "selected" : ""}>${p === "github" ? "GitHub" : "Google"}</option>`).join("")}</select>`,
      "The account people sign in with before they see a page.") +
    accessRow("pv-allow", "allowed emails", `<textarea id="ac-f-pv-allow" rows="2" spellcheck="false" placeholder="*@example.com">${acEsc((c.allow || []).join("\n"))}</textarea>`,
      "One email per line, or a pattern such as *@example.com. Only these accounts get in.");
  return "";
}

function pvForm() {
  const s = pvUI.s || {}, c = s.config || {}, f = accessUI.form, perm = f.perm || c.perm || "anyone";
  const envs = s.envs || [];
  const rows =
    accessRow("pv-env", "environment", `<select id="ac-f-pv-env" onchange="pvCheckSoon()">${envs.length ? envs.map(e =>
      `<option value="${acEsc(e.dir)}" ${e.dir === (c.env || "") ? "selected" : ""}>${acEsc(e.label)}</option>`).join("") : `<option value="">none found</option>`}</select>`,
      "Which zrok account on this machine your shared pages go out through.") +
    accessRow("pv-name", "share name", `<input id="ac-f-pv-name" value="${acEsc(c.name || "atrium-previews")}" spellcheck="false" oninput="pvCheckSoon()">`,
      "The name in your public address, so the address never changes: 4 to 32 lowercase letters, numbers or hyphens.") +
    accessRow("pv-links", "links last", `<select id="ac-f-pv-links">${Object.keys(PV_LINKS).map(k =>
      `<option value="${k}" ${(c.links || "1d") === k ? "selected" : ""}>${PV_LINKS[k]}</option>`).join("")}</select>`,
      "How long a shared link works. It applies to every shared page, and atrium stops serving a page when its time is up.") +
    accessRow("pv-perm", "permissions", `<select id="ac-f-pv-perm" onchange="pvPerm(this.value)">${PV_PERMS.map(([v, t]) =>
      `<option value="${v}" ${perm === v ? "selected" : ""}>${t}</option>`).join("")}</select>`,
      "Who can open your shared pages. It is one choice for the whole share. Anyone with the link, a password you give people, or a sign in with an account whose email you allow.") +
    pvPermFields(perm, c) +
    accessRow("pv-on", "on", `<label class="ac-check"><input type="checkbox" id="ac-f-pv-on" ${c.set && !c.on ? "" : "checked"}> Start sharing as soon as this is saved</label>`, "");
  return `<div class="ac-add" style="max-width:600px"><h4 class="ac-name">${PV_ICO()} ${s.set ? "Edit" : "Add"} Share previews with anyone</h4>
    <div class="ac-grid" style="grid-template-columns:9em minmax(0,1fr)">${rows}</div>
    <div class="ac-status" id="ac-checks" style="margin-top:14px"></div>
    <div class="ac-foot"><span class="ac-status warn" id="ac-why">${acEsc(accessUI.msg)}</span>
      <button onclick="accessStartAdd('')">cancel</button>
      <button class="go" id="ac-add" disabled onclick="pvSave()">${s.set ? "save" : "add"}</button></div></div>`;
}

const PV_PERM_LINE = c => c.perm === "password" ? "password, user " + c.user
  : c.perm === "signin" ? "sign in with " + (c.provider === "github" ? "GitHub" : "Google") + ", allowed " + (c.allow || []).join(", ")
  : "anyone with the link";

function pvWhen(iso) {
  const ms = Date.now() - Date.parse(iso), m = Math.round(ms / 60000);
  if (!(ms >= 0) || m < 1) return "just now";
  if (m < 60) return m + " min ago";
  const h = Math.round(m / 60);
  if (h < 24) return h + (h === 1 ? " hour ago" : " hours ago");
  const d = Math.round(h / 24);
  return d + (d === 1 ? " day ago" : " days ago");
}

function pvLeft(p) {
  if (!p.expires_at) return "expires never";
  const ms = Date.parse(p.expires_at) - Date.now();
  if (ms <= 0) return "ended " + pvWhen(p.expires_at);
  const h = Math.max(1, Math.round(ms / 3600000));
  return "expires in " + (h >= 48 ? Math.round(h / 24) + " days" : h + (h === 1 ? " hour" : " hours"));
}

function pvFrom(p) {
  const t = typeof lastTasks === "undefined" ? null : lastTasks.find(x => x.id === p.card);
  const name = t ? (t.display_title || t.alias || "") : "";
  return name || p.card ? "from " + acEsc(name || p.card) + " · " : "";
}

function pvRow(p) {
  const gone = p.ended;
  const actions = gone ? `<button onclick="pvAgain('${acEsc(p.id)}')">share again</button><button onclick="pvStop('${acEsc(p.id)}')">remove</button>`
    : `<button onclick="pvCopy('${acEsc(p.address)}', this)">copy link</button><button onclick="pvStop('${acEsc(p.id)}')">stop</button>`;
  return `<div class="ac-row ${gone ? "gone" : "live"}"><span class="pv-ico">${p.kind === "md" ? "md" : "html"}</span>
    <span class="grow"><span class="ac-name">${acEsc(p.path)} <span class="ac-chip ${gone ? "warn" : "on"}" style="display:inline-block;margin-left:6px;vertical-align:middle">${gone ? "expired" : "live"}</span></span>
      <span class="ac-sub pv-line"><span class="pv-url">/p/${acEsc(p.id)}/</span></span>
      <span class="ac-sub">${pvFrom(p)}shared ${acEsc(pvWhen(p.updated_at))} · ${acEsc(pvLeft(p))}</span></span>
    <span class="ac-actions">${actions}</span></div>`;
}

function pvCard() {
  const s = pvUI.s;
  if (!s || !s.set) return "";
  const c = s.config, on = s.on, live = s.state === "on";
  const env = (s.envs || []).find(e => e.dir === (c.env || ""));
  const desc = ["One zrok share", s.address || (live ? "" : "not running"), env ? "env " + env.label : ""].filter(Boolean).join(" · ");
  const row = `<div class="ac-row ${live ? "live" : ""}">${PV_ICO()}
    <span class="grow"><span class="ac-name">Share previews with anyone</span>
      <span class="ac-sub ac-desc pv-wrap" data-tip="${acEsc(desc)}">${acEsc(desc)}</span>
      <span class="ac-sub">share name ${acEsc(c.name)} · each page is a path on it · links last ${acEsc(PV_LINKS[c.links] || c.links)}</span>
      <span class="ac-sub">permissions · ${acEsc(PV_PERM_LINE(c))}</span>
      ${s.state === "failing" ? `<span class="ac-sub warn">${acEsc(s.why)}</span>` : ""}</span>
    <span class="ac-chip ${live ? "on" : s.state === "failing" ? "warn" : ""}">${acEsc(s.state)}</span>
    <span class="ac-actions"><button onclick="pvOpen()">edit</button><button onclick="pvOnOff(${!on})">turn ${on ? "off" : "on"}</button>
      <button onclick="pvRemove()">remove</button></span></div>`;
  const pages = s.pages || [], n = pages.filter(p => !p.ended).length, ended = pages.length - n;
  let list;
  if (!on) list = `<div class="ac-empty pv-list" style="margin-left:24px">Off. The share is stopped, so no page is public.</div>`;
  else if (!pages.length) list = `<div class="ac-empty pv-list" style="margin-left:24px">No pages on this share yet.</div>`;
  else list = `<div class="pv-list">${pages.map(pvRow).join("")}</div>`;
  return row + `<h4 class="ac-sec" style="margin-top:6px;font-size:var(--fs-sm)">Pages on this share${on ? ` <span class="ac-sub" style="display:inline;margin-left:6px">${n} live${ended ? ", " + ended + " ended" : ""}</span>` : ""}</h4>${list}`;
}

async function pvAct(fn, done) {
  try { pvUI.s = await fn(); await accessRefresh(done); } catch (e) { accessUI.msg = e.message; paintAccess(); }
}
function pvOnOff(on) { pvAct(() => pvCall("POST", "/share/" + (on ? "on" : "off")), on ? "sharing is on" : "sharing is off"); }
function pvAgain(id) {
  const p = ((pvUI.s || {}).pages || []).find(x => x.id === id);
  if (!p) return;
  pvAct(async () => {
    const r = await fetch("/v1/tasks/" + encodeURIComponent(p.card) + "/docshare", { method: "POST",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify({ path: p.path, images: [] }) });
    if (!r.ok) {
      let m = "";
      try { m = (await r.text()).trim(); const j = JSON.parse(m); if (j && j.error) m = j.error; } catch (e) { /* plain text */ }
      throw new Error(m || r.statusText);
    }
    return pvCall("DELETE", "/pages/" + encodeURIComponent(id));
  }, "shared again");
}
function pvStop(id) { pvAct(() => pvCall("DELETE", "/pages/" + encodeURIComponent(id)), "stopped"); }
function pvRemove() {
  if (confirm("Remove Share previews with anyone? Every page on it stops being public and the name is given back.")) {
    pvAct(() => pvCall("DELETE", "/share"), "removed");
  }
}
function pvCopy(url, btn) {
  if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(url).then(() => { btn.textContent = "copied"; }, () => {});
}

// A link of the form /#settings=<pane>&find=<switch> opens settings on that pane and lights the row. The gear's own handler
// is called directly, so a modal that is open does not stop it: the settings dialog is shown last and sits on top.
function settingsDeepLink() {
  const q = new URLSearchParams(location.hash.slice(1));
  const pane = q.get("settings");
  if (!pane) return false;
  const find = (q.get("find") || "").trim().toLowerCase();
  try {
    if (!settingsDlg.open) document.getElementById("gear").onclick();
    showSettingsPane(pane);
    const f = document.getElementById("s-xfind");
    if (f && f.value) { f.value = ""; f.dispatchEvent(new Event("input")); }
    if (find) {
      const rows = Array.from(document.querySelectorAll("#settings .pane:not([hidden]) .xrow, #settings .pane:not([hidden]) .s-grid > label"));
      const hit = rows.find(r => (r.dataset.xname || r.textContent.trim().toLowerCase()) === find
        || (r.querySelector("[data-flag]") || {}).dataset?.flag === find) || rows.find(r => (r.dataset.xname || r.textContent.trim().toLowerCase()).startsWith(find));
      if (hit) {
        document.querySelectorAll("#settings .found").forEach(r => r.classList.remove("found"));
        xOpen(hit.closest(".xgroup"));
        hit.scrollIntoView({ block: "center" });
        void hit.offsetWidth;
        hit.classList.add("found");
        setTimeout(() => hit.classList.remove("found"), 2400);
      }
    }
  } catch (e) {}
  history.replaceState(null, "", location.pathname + location.search);
  return true;
}
addEventListener("load", settingsDeepLink);
addEventListener("hashchange", settingsDeepLink);

// Each experimental group folds on its heading, and the folds are kept in this browser. A find or a deep link opens the group it lands in.
const xShut = () => { try { return JSON.parse(localStorage.getItem("atrium.xgroups") || "[]"); } catch (e) { return []; } };
const xName = (g) => g.querySelector(".ac-sub").textContent.trim();
function xPaint() {
  const shut = xShut();
  document.querySelectorAll("#settings .xgroup").forEach(g => {
    const on = shut.includes(xName(g));
    g.classList.toggle("shut", on);
    g.querySelector(".ac-sub").setAttribute("aria-expanded", String(!on));
  });
}
function xOpen(g) {
  if (!g) return;
  try { localStorage.setItem("atrium.xgroups", JSON.stringify(xShut().filter(n => n !== xName(g)))); } catch (e) {}
  xPaint();
}
document.addEventListener("DOMContentLoaded", () => {
  document.querySelectorAll("#settings .xgroup > .ac-sub").forEach(h => { h.tabIndex = 0; h.setAttribute("role", "button"); });
  xPaint();
});
function xToggle(h) {
  const g = h.closest(".xgroup"), n = xName(g), shut = xShut();
  try { localStorage.setItem("atrium.xgroups", JSON.stringify(shut.includes(n) ? shut.filter(x => x !== n) : shut.concat(n))); } catch (e) {}
  xPaint();
}
document.addEventListener("click", (ev) => { const h = ev.target.closest && ev.target.closest("#settings .xgroup > .ac-sub"); if (h) xToggle(h); });
document.addEventListener("keydown", (ev) => {
  const h = ev.target.closest && ev.target.closest("#settings .xgroup > .ac-sub");
  if (h && (ev.key === "Enter" || ev.key === " ")) { ev.preventDefault(); xToggle(h); }
});

// The find box narrows the tiles as you type, opens every group that still has one, and a group with none left hides.
document.addEventListener("input", (ev) => {
  const f = ev.target;
  if (!f || f.id !== "s-xfind") return;
  const q = f.value.trim().toLowerCase();
  document.querySelectorAll("#settings .xgroup").forEach(g => {
    let any = false;
    g.querySelectorAll(".xrow").forEach(r => {
      const on = !q || r.textContent.toLowerCase().includes(q) || (r.dataset.xname || "").includes(q)
        || Array.from(r.querySelectorAll("[data-flag]")).some(i => i.dataset.flag.includes(q));
      r.hidden = !on;
      if (on) any = true;
    });
    g.hidden = !any;
  });
  xPaint();
  if (q) document.querySelectorAll("#settings .xgroup:not([hidden])").forEach(g => g.classList.remove("shut"));
});

// A form's ? bubble opens in the empty space right of the form block, never over a field, and docks at the bottom of a
// narrow window. It is the board's own #tip panel.
(function () {
  const tip = () => document.getElementById("tip");
  const hide = () => {
    const t = tip();
    if (!t) return;
    t.classList.remove("on");
    t.style.position = t.style.right = t.style.bottom = "";
  };
  const show = (h) => {
    const t = tip(), blk = h.closest(".ac-add");
    if (!t || !blk) return;
    t.textContent = h.dataset.actip;
    t.classList.add("on");
    const w = Math.min(320, innerWidth - 20), r = h.getBoundingClientRect(), br = blk.getBoundingClientRect();
    t.style.maxWidth = w + "px";
    if (br.right + 14 + w <= innerWidth) {
      t.style.position = t.style.right = t.style.bottom = "";
      t.style.left = br.right + 14 + "px";
      t.style.top = Math.max(10, r.top - 8) + "px";
      return;
    }
    t.style.position = "fixed";
    t.style.left = t.style.right = "12px";
    t.style.maxWidth = "none";
    t.style.top = "auto";
    t.style.bottom = "12px";
    const over = r.bottom + 12 - t.getBoundingClientRect().top;
    if (over > 0) { const sc = document.scrollingElement; sc.scrollTop += over; }
  };
  const helpOf = e => e.target.closest && e.target.closest(".ac-add .help[data-actip]");
  document.addEventListener("pointerover", e => { const h = helpOf(e); if (h) show(h); });
  document.addEventListener("pointerout", e => { if (helpOf(e)) hide(); });
  document.addEventListener("focusin", e => { const h = helpOf(e); if (h) show(h); });
  document.addEventListener("focusout", e => { if (helpOf(e)) hide(); });
})();
