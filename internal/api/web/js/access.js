// Atrium connections: the one settings screen for every way in. It draws into #access from an `accessApi` object, so
// the board binds it to the hub and a mock can bind it to nothing. Four headings (rooms, webhook, board, public), each
// with its own add and its rows, and the rooms waiting for approval under the rooms.

const ACCESS_KINDS = {
  ziti: { mark: "ziti", label: "OpenZiti" },
  zrok: { mark: "zrok", label: "zrok" },
  address: { mark: "addr", label: "my own address" }
};

const accessUI = { state: { auth: {}, entries: [], waiting: [] }, transports: [], readOnly: false, editing: "", adding: "", form: {}, msg: "", menu: "", group: "", kept: {} };

const accessApi = {
  async call(method, path, body) {
    const r = await fetch("/v1/access" + path, {
      method, headers: { "Content-Type": "application/json" }, body: body ? JSON.stringify(body) : undefined
    });
    if (!r.ok) throw new Error((await r.text()) || r.statusText);
    return r.status === 204 ? null : r.json();
  },
  load() { return this.call("GET", ""); },
  saveAuth(a) { return this.call("PUT", "/auth", a); },
  add(kind, form) { return this.call("POST", "/entries", { kind, ...form }); },
  revoke(id) { return this.call("DELETE", "/entries/" + encodeURIComponent(id)); },
  openUp(id, account) { return this.call("POST", "/entries/" + encodeURIComponent(id) + "/open", { account }); },
  approve(room) { return this.call("POST", "/rooms/" + encodeURIComponent(room) + "/approve"); }
};

const acEsc = s => String(s == null ? "" : s).replace(/[&<>"']/g, c =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

async function accessRefresh(msg) {
  try { accessUI.state = await accessApi.load(); accessUI.msg = msg || ""; await pvLoad(); }
  catch (e) { accessUI.msg = "could not read the list: " + e.message; }
  paintAccess();
}

async function accessDo(fn, done) {
  try { await fn(); accessUI.adding = ""; accessUI.form = {}; await accessRefresh(done); }
  catch (e) { accessUI.msg = e.message; paintAccess(); }
}

function accessField(name) {
  const el = document.getElementById("ac-f-" + name);
  return el ? el.value : "";
}

function accessStartAdd(kind, mode, group) {
  const g = AC_GROUPS.find(x => x.k === group);
  accessUI.adding = kind; accessUI.form = { ...(mode ? { mode } : {}), ...(g && g.serves ? { serves: g.serves } : {}) };
  accessUI.group = group || ""; accessUI.menu = ""; accessUI.fresh = true; paintAccess();
}
function accessToggleMenu(group) { accessUI.menu = accessUI.menu === group ? "" : group; paintAccess(); }
document.addEventListener("click", e => {
  if (accessUI.menu && !(e.target.closest && e.target.closest(".ac-menu"))) { accessUI.menu = ""; paintAccess(); }
});

// The marks are the real logos: the OpenZiti disc and the zrok rocket come from rooms.js, a lock or a globe marks
// zrok private or public, and a plain link glyph stands for an address of one's own.
const AC_SVG = {
  lock: `<svg viewBox="0 0 12 12" aria-hidden="true"><rect x="2" y="5.2" width="8" height="5.6" rx="1.3" fill="currentColor"/>` +
    `<path d="M3.8 5.2V3.8a2.2 2.2 0 0 1 4.4 0v1.4" fill="none" stroke="currentColor" stroke-width="1.3"/></svg>`,
  globe: `<svg viewBox="0 0 12 12" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.1"><circle cx="6" cy="6" r="4.8"/>` +
    `<ellipse cx="6" cy="6" rx="2.1" ry="4.8"/><path d="M1.2 6h9.6"/></svg>`,
  addr: `<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" ` +
    `stroke-linejoin="round"><path d="M10 14a4.5 4.5 0 0 0 6.4 0l3-3a4.5 4.5 0 0 0-6.4-6.4l-1.1 1.1"/>` +
    `<path d="M14 10a4.5 4.5 0 0 0-6.4 0l-3 3a4.5 4.5 0 0 0 6.4 6.4l1.1-1.1"/></svg>`
};

function accessIcon(kind, mode) {
  if (kind === "previews") return PV_ICO();
  const logo = kind === "ziti" ? zitiLogo() : kind === "zrok" ? zrokLogo() : AC_SVG.addr;
  const badge = kind === "zrok" && mode ? `<i class="ac-badge">${mode === "public" ? AC_SVG.globe : AC_SVG.lock}</i>` : "";
  return `<span class="ac-ico" data-kind="${kind}">${logo}${badge}</span>`;
}

// The four headings, in the words the operator uses. Each lists only the ways in that suit it: `serves` is what a new
// entry of the group is set to serve, and `ways` its kinds of entry.
const AC_ICO = {
  rooms: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"><rect x="2" y="3" width="12" height="8" rx="1.5"/><path d="M5.5 14h5M8 11v3"/></svg>`,
  ci: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M5 4L1.5 8 5 12M11 4l3.5 4L11 12M9.2 2.5l-2.4 11"/></svg>`,
  board: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"><rect x="1.5" y="2.5" width="13" height="11" rx="2"/><path d="M1.5 6h13"/></svg>`,
  public: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4"><circle cx="8" cy="8" r="6"/><ellipse cx="8" cy="8" rx="2.6" ry="6"/><path d="M2 8h12"/></svg>`,
  plus: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M8 3v10M3 8h10"/></svg>`,
  edit: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M10.5 2.5l3 3L5 14H2v-3z"/></svg>`,
  info: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><circle cx="8" cy="8" r="6"/><path d="M8 7.2V11M8 5v.1"/></svg>`,
  copy: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="5.5" y="5.5" width="8" height="8" rx="1.5"/><path d="M10.5 5.5v-2a1 1 0 0 0-1-1h-6a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2"/></svg>`,
  trash: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 4.5h11M6 4.5v-2h4v2M4 4.5l.7 8.5h6.6l.7-8.5"/></svg>`,
  stop: `<svg viewBox="0 0 16 16" fill="currentColor"><rect x="4" y="4" width="8" height="8" rx="1.5"/></svg>`,
  warn: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2L1.5 13.5h13z"/><path d="M8 6.5v3.3M8 11.7v.1"/></svg>`
};
const AC_GROUPS = [
  { k: "rooms", t: "Room Connections", serves: "link", none: "No room can reach this hub yet.", ways: [
    ["ziti", "", "OpenZiti", "Rooms join through an OpenZiti network"],
    ["zrok", "private", "zrok private", "A private share, closed to all but your accounts"],
    ["address", "", "My own address", "Rooms dial your interface, hostname or proxy"]] },
  { k: "ci", t: "Webhook Connections", none: "No CI job can report to this hub yet.", ways: [] },
  { k: "board", t: "Board Connections", serves: "board", none: "The board opens only on this machine.", ways: [
    ["ziti", "", "OpenZiti", "Open the board from anywhere your identity reaches"],
    ["zrok", "public", "zrok public", "A reserved URL behind your sign-in"],
    ["address", "", "My own address", "Your interface, hostname or proxy"]] },
  { k: "public", t: "Public Connections", none: "No page is shared with anyone.", ways: [] }
];

// Which heading a hub transport or an entry sits under.
function accessGroupOf(t) { return t.name.includes("ci") ? "ci" : t.name.includes("board") ? "board" : "rooms"; }
function accessEntryGroup(e) {
  return e.serves === "board" || (e.serves !== "link" && e.kind === "zrok" && e.mode === "public") ? "board" : "rooms";
}

// A transport that is on, one that is not off, or one switched off here and kept so it can be switched back on, is a row.
function accessShown(t) { return t.on || t.state !== "off" || !!accessUI.kept[t.name]; }

// What a heading's "+ add" offers: the new entries of its kinds, then each hub transport of the group that is off and
// unlisted, which is bound on the hub with a click. One item opens its form directly.
function accessWays(g) {
  const off = accessUI.readOnly ? [] : accessUI.transports.filter(t => t.switchable && !accessShown(t) && accessGroupOf(t) === g.k);
  if (g.k === "public") return pvUI.s && pvUI.s.set ? [] : [{ k: "previews", t: "Share previews with anyone", s: "Share one page at a time, open to anyone, behind a password, or behind a sign in",
    go: "pvOpen()" }];
  return [...g.ways.map(([k, m, t, s]) => ({ k, m, t, s, go: `accessStartAdd('${k}','${m}','${g.k}')` })),
    ...off.map(t => ({ k: t.name.includes("zrok") ? "zrok" : "ziti", m: "", t: t.label || t.name, s: "Off now, bind it on the hub",
      go: `accessTurnOn('${acEsc(t.name)}')` }))];
}

function accessMenu(g) {
  const ways = accessWays(g);
  if (!ways.length) return "";
  const direct = ways.length === 1, open = accessUI.menu === g.k;
  return `<span class="ac-menu"><button class="ac-plus" ${direct ? "" : `aria-haspopup="menu"`} aria-expanded="${open}"
      onclick="${direct ? ways[0].go : `accessToggleMenu('${g.k}')`}">${AC_ICO.plus} add</button>${open && !direct ? `<div class="ac-drop" role="menu">${
    ways.map(w => `<button role="menuitem" data-tip="${acEsc(w.s)}" onclick="${w.go}">${accessIcon(w.k, w.m)}<span class="ac-opt">${acEsc(w.t)}<small>${acEsc(w.s)}</small></span></button>`).join("")
  }</div>` : ""}</span>`;
}
function accessTurnOn(name) { accessUI.menu = ""; accessUI.adding = ""; accessUI.form = {}; paintAccess(); putHubTransport({ name, on: true }); }
function accessPick(name, v) { accessUI.form[name] = v; paintAccess(); }

function accessExposes(kind, f) {
  return (kind === "zrok" && f.mode === "public") || (kind === "address" && f.mode === "oidc");
}

function accessNoAuth(on) { accessUI.form.noauth = on; accessUI.form.noauthSure = false; paintAccess(); }
function accessNoAuthSure(yes) {
  accessUI.form.noauth = yes; accessUI.form.noauthSure = yes; paintAccess();
}

function accessSubmitAdd() {
  const f = { ...accessUI.form, name: accessField("name") };
  for (const n of ["controller", "token", "address", "serves", "account", "cert", "key"]) {
    const v = accessField(n); if (v) f[n] = v;
  }
  if (accessUI.adding === "ziti" && f.mode === "token") f.ack = !!(document.getElementById("ac-f-ack") || {}).checked;
  if (accessGate(accessUI.adding, f)) return;
  const provider = accessField("provider").trim();
  accessDo(async () => {
    if (provider) {
      await accessApi.saveAuth({ provider, client: accessField("client"),
        allow: accessField("allow").split(/[\s,]+/).filter(Boolean) });
    }
    await accessApi.add(accessUI.adding, f);
  }, "added " + (f.name || accessUI.adding));
}

function accessRevoke(id) { accessDo(() => accessApi.revoke(id), "revoked"); }
function accessOpenUp(id) {
  const a = prompt("zrok account to let in");
  if (a) accessDo(() => accessApi.openUp(id, a.trim()), "opened to " + a.trim());
}
function accessApprove(room) { accessDo(() => accessApi.approve(room), room + " approved"); }

function accessSignIn(a, f, canSkip) {
  const tip = "Atrium holds no password. Anyone not on the allow list is told so and sees nothing of the board.";
  const warn = canSkip && f.noauth && !f.noauthSure ? `<div class="ac-warn"><b>Are you sure?</b> Anyone who learns this URL
      can open the board and drive every card on it.
      <div class="ac-warnbtns"><button onclick="accessNoAuthSure(true)">Yes, no sign-in</button>
      <button class="go" onclick="accessNoAuth(false)">Keep sign-in</button></div></div>` : "";
  const skip = canSkip ? `<label class="ac-check"><input type="checkbox" id="ac-noauth" ${f.noauth ? "checked" : ""}
      onchange="accessNoAuth(this.checked)"> This is a private URL, I don't need sign-in</label>${warn}` : "";
  return `<div class="ac-signin"><h5 class="ac-title">Sign-in
      <span class="help" tabindex="0" data-actip="${acEsc(tip)}">?</span></h5>
    <div class="ac-grid">
      <label for="ac-f-provider">provider</label>
      <input type="text" id="ac-f-provider" value="${acEsc(a.provider)}" oninput="accessRegate()"
        placeholder="https://accounts.example.com">
      <label for="ac-f-client">client id</label>
      <input type="text" id="ac-f-client" value="${acEsc(a.client)}">
      <label for="ac-f-allow">allow list</label>
      <textarea id="ac-f-allow" rows="2" placeholder="one email per line">${acEsc((a.allow || []).join("\n"))}</textarea>
    </div>${skip}</div>`;
}

// The reason "add" is disabled, or "" when it may go. An exposing flow needs a sign-in provider, or for an own
// address the private-URL box confirmed.
function accessGate(kind, f) {
  if (!accessExposes(kind, f)) return "";
  if (accessField("provider").trim() || f.noauthSure) return "";
  return kind === "zrok" ? "Fill in the sign-in provider to add." : "Fill in the sign-in provider, or confirm it is a private URL.";
}
function accessRegate() {
  const why = accessGate(accessUI.adding, accessUI.form);
  document.getElementById("ac-why").textContent = why;
  document.getElementById("ac-add").disabled = !!why;
}

// One row of the ledger: a rail on the left edge (green live, red failing, grey otherwise), the logo, a name over a
// plain subline, the status word beside the switch. Raw paths and ids ride in the details hover, never in the row.
function accessLine(r) {
  const word = r.word || "Off";
  const det = (r.det || []).filter(x => x[1]);
  return `<div class="ac-row" data-s="${r.s}" ${r.attrs || ""}>
    ${r.icon}
    <div class="ac-main"><div class="ac-nm">${acEsc(r.name)}${r.flag ? ` <span class="ac-flag" tabindex="0" data-tip="${acEsc(r.flag)}">from flag</span>` : ""}${
      r.help ? ` <span class="help" tabindex="0" data-tip="${acEsc(r.help)}">?</span>` : ""}</div>
      <div class="ac-sb">${r.sub}</div></div>
    <span class="ac-st">${acEsc(word)}</span>
    <span class="ac-actions">${r.extra || ""}${det.length ? `<span class="ac-det" tabindex="0" data-tip="${acEsc(det.map(x => x[0] + ": " + x[1]).join("\n"))}">${AC_ICO.info} details</span>` : ""}${r.acts || ""}</span>
    ${r.sw || `<span class="ac-sw-gap"></span>`}
    ${r.why ? `<div class="ac-why">${AC_ICO.warn}<span>${r.why}</span></div>` : ""}${r.edit || ""}</div>`;
}
const accessIconBtn = (click, label, svg, cls) => `<button class="ac-ib ${cls || ""}" onclick="${click}" aria-label="${acEsc(label)}" data-tip="${acEsc(label)}">${svg}</button>`;

function accessEntry(e) {
  const k = ACCESS_KINDS[e.kind] || { mark: e.kind, label: e.kind };
  const live = e.state === "live";
  const extra = e.kind === "zrok" && e.mode === "private"
    ? `<button class="ac-ghost" onclick="accessOpenUp('${acEsc(e.id)}')">open it up</button>` : "";
  const sub = [k.label + (e.mode ? " " + e.mode : ""), "serves " + (e.serves || "both")].map(acEsc).join(", ");
  const prompt = e.prompt ? `Open <a href="${acEsc(e.prompt.url)}" target="_blank" rel="noopener">${acEsc(e.prompt.url)}</a>
        and enter <b>${acEsc(e.prompt.code)}</b> to finish signing in.` : "";
  return accessLine({ s: live ? "live" : "off", icon: accessIcon(e.kind, e.mode), name: e.name, sub,
    word: e.state ? e.state.charAt(0).toUpperCase() + e.state.slice(1) : "Off", why: prompt, extra,
    det: [["identity", e.identity], ["address", e.url]],
    acts: accessIconBtn(`accessRevoke('${acEsc(e.id)}')`, "revoke", AC_ICO.trash, "no") });
}

// A hub transport (the board, the room link or the CI hook over ziti, or a zrok share) in the same list as the
// entries. One that is off and not kept here is not configured, so it waits in its heading's add menu instead.
function accessTransport(t) {
  const kind = t.name.includes("zrok") ? "zrok" : "ziti";
  const bare = !!t.no_service;
  const can = !accessUI.readOnly && t.switchable;
  const open = accessUI.editing === t.name;
  const s = t.state === "bound" ? "live" : t.state === "failing" ? "failing" : "off";
  const word = s === "live" ? "Live" : s === "failing" ? "Failing" : t.state === "off" ? "Off" : t.state.charAt(0).toUpperCase() + t.state.slice(1);
  const flag = !t.locked && (t.seeded || []).length ? `Set by flag: ${t.seeded.join(", ")}. The first change here replaces it.` : "";
  const edit = open ? `<div class="ac-grid ac-edit">
      <label for="ac-f-svc">service</label><input id="ac-f-svc" value="${acEsc(t.service)}" placeholder="${acEsc(t.default_service || "service")}" spellcheck="false">
      <label for="ac-f-idn">identity</label><input id="ac-f-idn" value="${acEsc(t.identity)}" placeholder="${acEsc(t.identity_used || "identity file")}" spellcheck="false">
      <span></span><span class="ac-foot"><button onclick="accessEditTransport('')">cancel</button>
      <button class="go" onclick="accessApplyTransport('${acEsc(t.name)}')">apply</button></span></div>` : "";
  const sw = can ? `<button class="ac-sw" role="switch" aria-checked="${t.on}" data-st="${s}" aria-label="${acEsc(t.label || t.name)}"
      onclick="accessSwitchTransport('${acEsc(t.name)}', ${!t.on})"></button>` : "";
  return accessLine({ s, icon: accessIcon(kind, t.name.includes("zrok") ? "private" : ""), name: t.label || t.name, flag, help: t.locked,
    sub: kind === "zrok" ? "zrok, private" : "OpenZiti", word, sw, edit, attrs: `data-transport="${acEsc(t.name)}"`,
    det: [["service", t.service], ["identity", t.identity], ["detail", t.detail]],
    why: t.state === "failing" && t.last_error ? acEsc(t.last_error) : "",
    acts: can && !bare ? accessIconBtn(`accessEditTransport('${acEsc(t.name)}')`, "edit", AC_ICO.edit) : "" });
}
function accessSwitchTransport(name, on) {
  if (!on) accessUI.kept[name] = true;
  putHubTransport({ name, on });
}
function accessEditTransport(name) { accessUI.editing = name; paintAccess(); }
function accessApplyTransport(name) {
  putHubTransport({ name, on: true, service: accessField("svc"), identity: accessField("idn") });
}

// A labelled row of the form grid. The hint rides in a hover ? beside the label, never as grey text under a control.
function accessRow(id, label, control, tip) {
  return `<label for="ac-f-${id}">${label}${tip ? ` <span class="help" tabindex="0" data-actip="${acEsc(tip)}">?</span>` : ""}</label>${control}`;
}
function accessSelect(id, name, cur, opts) {
  return `<select id="ac-f-${id}" onchange="accessPick('${name}', this.value)">${opts.map(([v, t]) =>
    `<option value="${v}" ${cur === v ? "selected" : ""}>${t}</option>`).join("")}</select>`;
}
function accessFile(id, label, accept, tip) {
  const got = accessUI.form["file_" + id];
  return `<label for="ac-file-${id}">${label} <span class="help" tabindex="0" data-actip="${acEsc(tip)}">?</span></label>
    <span class="ac-file"><input type="file" id="ac-file-${id}" accept="${accept}" onchange="accessRead('${id}', this)">
    <span class="ac-sub">${got ? acEsc(got) : "no file chosen"}</span></span>`;
}
function accessRead(id, input) {
  const file = input.files[0];
  if (!file) return;
  file.text().then(txt => { accessUI.form[id] = txt; accessUI.form["file_" + id] = file.name; paintAccess(); });
}

function accessForm() {
  const kind = accessUI.adding, f = accessUI.form;
  if (!kind) return "";
  if (kind === "previews") return pvForm();
  let rows = accessRow("name", "name", `<input id="ac-f-name" placeholder="phone, office, lab">`) +
    accessRow("serves", "serves", accessSelect("serves", "serves", f.serves || "both",
      [["both", "the board and the room link"], ["board", "the board"], ["link", "the room link"]]));
  let after = "";
  if (kind === "ziti") {
    const how = f.how || "url", mode = f.mode || "cert";
    rows += accessRow("how", "join", accessSelect("how", "how", how,
      [["url", "by URL, sign in at the network's IdP"], ["jwt", "with a .jwt file"], ["import", "with a cert and key"]]),
      "A URL signs in at the network's IdP. A .jwt is enrolled by atrium. A cert and key import is like Desktop Edge for Windows.");
    if (how === "url") {
      rows += accessRow("mode", "enroll", accessSelect("mode", "mode", mode,
        [["cert", "to a cert (recommended)"], ["token", "to a token"]]),
        "A cert identity starts on its own. A token identity needs an IdP sign-in on every start.");
      if (mode === "token") rows += `<span></span><div class="ac-warn"><b>Read this.</b> A token identity cannot start on its
          own. Every time this hub or a room starts it asks somebody to sign in at the IdP first, and nothing comes up
          until they do. <label><input type="checkbox" id="ac-f-ack"> I understand</label></div>`;
      rows += accessRow("controller", "controller", `<input id="ac-f-controller" placeholder="https://ctrl.example.com:1280">`);
    } else if (how === "jwt") {
      rows += accessFile("token", ".jwt file", ".jwt,.txt", "The enrollment token from your controller. Atrium enrolls it.");
    } else {
      rows += accessFile("cert", "certificate", ".pem,.crt,.cer", "The identity certificate, as a PEM file.") +
        accessFile("key", "key", ".pem,.key", "The private key that goes with the certificate.");
    }
  } else if (kind === "zrok") {
    const pub = f.mode === "public";
    rows += accessRow("token", "zrok token", `<input id="ac-f-token" placeholder="only if this machine has no zrok environment yet">`,
      pub ? "A reserved atrium- URL on the public edge. It always sits behind a sign-in."
        : "Created closed and granted to this hub's account. \"open it up\" lets others in.");
    if (!pub) rows += accessRow("reach", "reach", accessSelect("reach", "reach", f.reach || "account",
      [["account", "just my account"], ["anyone", "any zrok user"]]),
      "Who may open the share. Either way they still sign in at the guard when one is set.");
    if (pub) after = accessSignIn(accessUI.state.auth || {}, f, false);
  } else {
    const mode = f.mode || "mtls";
    rows += accessRow("address", "address", `<input id="ac-f-address" placeholder="host:port, or a hostname behind your reverse proxy">`) +
      accessRow("mode", "guard", accessSelect("mode", "mode", mode,
        [["mtls", "mutual TLS"], ["oidc", "sign-in, for a board behind your proxy or VPN"]]),
        "Mutual TLS is today's direct link. A sign-in guards a board you put behind your own proxy or VPN.");
    if (mode === "oidc") after = accessSignIn(accessUI.state.auth || {}, f, true);
  }
  const gate = accessGate(kind, f);
  return `<div class="ac-add"><h4 class="ac-name">${accessIcon(kind, f.mode)} Add ${acEsc((ACCESS_KINDS[kind] || {}).label)}${kind === "zrok" ? " " + (f.mode || "private") : ""}</h4>
    <div class="ac-grid">${rows}${after}</div>
    <div class="ac-foot"><span class="ac-status warn" id="ac-why">${acEsc(gate)}</span>
      <button onclick="accessStartAdd('')">cancel</button>
      <button class="go" id="ac-add" ${gate ? "disabled" : ""} onclick="accessSubmitAdd()">add</button></div></div>`;
}
function accessGroup(g) {
  const s = accessUI.state;
  const rows = accessUI.transports.filter(t => accessShown(t) && accessGroupOf(t) === g.k).map(accessTransport)
    .concat((s.entries || []).filter(e => accessEntryGroup(e) === g.k).map(accessEntry));
  const pub = g.k === "public";
  if (pub && pvUI.s && pvUI.s.set) rows.push(pvCard());
  const mine = accessUI.group === g.k && accessUI.adding || (pub && accessUI.adding === "previews");
  const wait = g.k === "rooms" && (s.waiting || []).length ? s.waiting.map(r => `<div class="ac-row" data-s="wait"><span class="ac-ico"></span>
      <div class="ac-main"><div class="ac-nm">${acEsc(r.name)}</div>
      <div class="ac-sb">Reached the hub over ${acEsc(r.via)}. It sees nothing until you approve it.</div></div>
      <span class="ac-st">Waiting</span><span class="ac-actions"><button class="go" onclick="accessApprove('${acEsc(r.name)}')">approve</button></span><span class="ac-sw-gap"></span></div>`).join("") : "";
  const body = (mine ? `<div class="ac-formbox">${accessForm()}</div>` : "") + wait + rows.join("") ||
    `<div class="ac-empty">${g.none}</div>`;
  return `<section class="ac-g" data-g="${g.k}"><div class="ac-gh"><span class="ac-gt">${AC_ICO[g.k]} ${g.t}</span><span class="ac-rule"></span>${accessMenu(g)}</div>${body}</section>`;
}
function paintAccess() {
  const host = document.getElementById("access");
  if (!host) return;
  const typed = {};
  if (!accessUI.fresh) host.querySelectorAll("[id^=ac-f-]").forEach(el => { typed[el.id] = el.type === "checkbox" ? el.checked : el.value; });
  accessUI.fresh = false;
  const s = accessUI.state;
  const shown = accessUI.transports.filter(accessShown), pv = pvUI.s && pvUI.s.set ? pvUI.s : null;
  const live = shown.filter(t => t.state === "bound").length + (s.entries || []).filter(e => e.state === "live").length + (pv && pv.state === "on" ? 1 : 0);
  const bad = shown.filter(t => t.state === "failing").length + (pv && pv.state === "failing" ? 1 : 0);
  const off = shown.filter(t => t.state === "off").length + (pv && !pv.on ? 1 : 0);
  const none = !shown.length && !(s.entries || []).length && !pv;
  const tally = none ? `<span class="ac-pill off"><i></i>No way in configured</span>` : `<span class="ac-pill"><i></i>${live} live</span>` +
    (bad ? `<span class="ac-pill bad"><i></i>${bad} failing</span>` : "") + (off ? `<span class="ac-pill off"><i></i>${off} off</span>` : "");
  host.innerHTML = `<div class="ac-top">${tally}<span class="hintline" id="ac-msg">${acEsc(accessUI.msg)}</span></div>
    <div class="ac-sheet">${AC_GROUPS.filter(g => g.k !== "public" || flagOn("previews")).map(accessGroup).join("")}</div>
     ${accessUI.readOnly ? `<span class="hintline">The hub's own transports are set on the hub's machine.</span>` : ""}`;
  for (const id in typed) {
    const el = document.getElementById(id);
    if (el) { if (el.type === "checkbox") el.checked = typed[id]; else el.value = typed[id]; }
  }
  if (accessUI.adding === "previews") pvShowChecks();
  else if (accessUI.adding) accessRegate();
  clearTimeout(accessUI.poll);
  if ((s.entries || []).some(e => e.state === "signing in")) accessUI.poll = setTimeout(() => accessRefresh(accessUI.msg), 3000);
}
