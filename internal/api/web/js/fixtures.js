// Fixtures: terminals that come up with the daemon, as ordered rows.

let allFixtures = [];

async function renderFixtures() {
  const host = document.getElementById("fixture-list");
  if (!host) return;
  try { allFixtures = (await api("/v1/fixtures")).fixtures || []; } catch (e) { return; }

  if (!allFixtures.length) {
    setHTML(host, `<div class="panel"><div class="empty">
      nothing starts on its own yet. add one for the session you open every morning.
    </div></div>`);
    return;
  }

  // `i` and `mine` are the position within the machine, because a fixture's number is its start order there.
  setHTML(host, roomGroups(allFixtures, (f, i, mine) => `
    <div class="row line${f.last_error ? " broke" : ""}">
      ${switchChip("fixture", f.id, f.room, f.enabled)}
      <span class="ord">${i + 1}</span>
      <span class="tool">${esc(f.label || repoLeaf(f.cwd) || f.harness)}</span>
      <code class="grow ell" data-tip="${esc(f.cwd)}">${esc(f.cwd || "(the runner's own directory)")}</code>
      <span class="by">${esc(f.harness)}</span>
      ${f.resume ? `<span class="by">resumes</span>` : `<span class="by">fresh</span>`}
      ${f.theme ? `<span class="chip">${esc(f.theme)}</span>` : ""}
      <button onclick="moveFixture('${esc(f.id)}','${esc(f.room || "")}',-1)"
        ${i === 0 ? "disabled" : ""}
        aria-label="start this one earlier" data-tip="start this one earlier">&#9650;</button>
      <button onclick="moveFixture('${esc(f.id)}','${esc(f.room || "")}',1)"
        ${i === mine.length - 1 ? "disabled" : ""}
        aria-label="start this one later" data-tip="start this one later">&#9660;</button>
      <button onclick="startFixtureNow('${esc(f.id)}','${esc(f.room || "")}')"
        data-tip="start it now, without restarting atrium">start</button>
      <button onclick="editFixture('${esc(f.id)}','${esc(f.room || "")}')">edit</button>
    </div>` +
    // Why the last start failed, under the row, because the notification sends you here. It stays until a start works.
    (f.last_error ? `<div class="row line why-broke">
      <span class="chip warn">did not start</span>
      <code class="grow ell" data-tip="${esc(f.last_error)}">${esc(f.last_error)}</code>
      ${f.last_run_at ? `<span class="by">${esc(firstSeen(f.last_run_at))}</span>` : ""}
    </div>` : "")));
}

// The on/off switch, one control for every configuration row that has one. The pill that says which it is, is the
// switch.
function switchChip(kind, id, room, on, disabled) {
  const sw = SWITCHES[kind];
  return `<button type="button" class="chip toggle${on ? " accent" : ""}" role="switch"
    aria-checked="${on ? "true" : "false"}" data-switch="${esc(kind)}"
    data-id="${esc(id)}" data-room="${esc(room || "")}"
    data-tip="${esc(disabled || sw.title(on))}"${disabled ? " disabled" : ""}
    >${on ? "on" : "off"}</button>`;
}

// The title says what a click does, not what the state is: the word on the
// pill already says that.
function switchTitle(noun) {
  return on => on ? `on. click to disable this ${noun}` : `off. click to enable this ${noun}`;
}

function paintSwitch(btn, on) {
  const sw = SWITCHES[btn.dataset.switch];
  btn.classList.toggle("accent", on);
  btn.setAttribute("aria-checked", on ? "true" : "false");
  btn.textContent = on ? "on" : "off";
  btn.dataset.tip = sw.title(on);
}

// A row put back whole with `enabled` changed. Every one of these saves leaves the daemon-owned columns alone.
function putEnabled(path) {
  return (row, on) => api(path(row), {
    method: "PUT", headers: { "Content-Type": "application/json" },
    body: JSON.stringify(Object.assign({}, row, { enabled: on }))
  });
}

// `pick` says the row belongs to one machine, so a merged hub view asks which
// before writing, the way every editor does. `find` defaults to id and room.
const SWITCHES = {
  // Off keeps the definition and only stops the auto-start. Turning one on does not start it now.
  fixture: {
    rows: () => allFixtures, pick: "fixture",
    title: on => on ? "on. click to stop it starting with atrium" : "off. click to start it with atrium",
    save: putEnabled(f => `/v1/fixtures/${encodeURIComponent(f.id)}`),
    after: () => renderFixtures()
  },
  runner: {
    rows: () => allHarnesses, pick: "runner", title: switchTitle("runner"),
    save: putEnabled(h => `/v1/harnesses/${encodeURIComponent(h.id)}`),
    after: () => { renderRunners(); refresh(); }
  },
  // Turning a source back on also clears its failure count.
  source: {
    rows: () => allSources, pick: "source", title: switchTitle("source"),
    save: putEnabled(s => "/v1/sources/" + encodeURIComponent(s.id)),
    after: () => renderSources()
  },
  recogniser: {
    rows: () => allRecognisers, pick: "recogniser", title: switchTitle("recogniser"),
    save: putEnabled(r => "/v1/recognisers/" + encodeURIComponent(r.id)),
    after: () => renderRecognisers()
  },
  action: {
    rows: () => allActions, pick: "action", title: switchTitle("action"),
    save: putEnabled(a => "/v1/actions/" + encodeURIComponent(a.id)),
    after: () => renderActions()
  },
  // Keyed by name, and not grouped by room, the same as its editor.
  provider: {
    find: id => (allProviders || []).find(p => p.name === id), title: switchTitle("provider"),
    save: putEnabled(p => "/v1/providers/" + encodeURIComponent(p.name)),
    after: () => renderProviders()
  }
};

// Flip a switch. The pill changes at once, and a refusal puts it back and says why.
async function flipSwitch(btn) {
  const sw = SWITCHES[btn.dataset.switch];
  if (!sw || btn.disabled || btn.dataset.busy) return;
  const id = btn.dataset.id, room = btn.dataset.room;
  const row = sw.find ? sw.find(id, room) : rowOf(sw.rows(), id, room);
  if (!row) return;
  if (sw.pick && !await chooseWriteRoom(row, sw.pick)) return;
  const was = btn.getAttribute("aria-checked") === "true";
  btn.dataset.busy = "1";
  paintSwitch(btn, !was);
  try {
    await sw.save(row, !was);
  } catch (e) {
    paintSwitch(btn, was);
    delete btn.dataset.busy;
    tellText("atrium", e.message);
    return;
  }
  delete btn.dataset.busy;
  sw.after();
}

document.addEventListener("click", e => {
  const btn = e.target.closest && e.target.closest("button.chip.toggle[data-switch]");
  if (!btn) return;
  e.preventDefault();
  flipSwitch(btn);
});

// Reordering by swapping sort values with the neighbor, because the list is short.
async function moveFixture(id, room, delta) {
  // Within its own machine, or it would swap sort values with a row on another machine and neither would move.
  const mine = (allFixtures || []).filter(f => (f.room || "") === (room || ""));
  const i = mine.findIndex(f => f.id === id);
  const j = i + delta;
  if (i < 0 || j < 0 || j >= mine.length) return;
  if (!await chooseWriteRoom(mine[i], "fixture")) return;

  const a = mine[i], b = mine[j];
  const at = a.sort, bt = b.sort;
  // Equal sorts fall back to creation order, which makes a swap a no-op. Give
  // them distinct ones based on position instead.
  a.sort = (at === bt) ? j : bt;
  b.sort = (at === bt) ? i : at;
  try {
    await api(`/v1/fixtures/${a.id}`, {
      method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(a)
    });
    await api(`/v1/fixtures/${b.id}`, {
      method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(b)
    });
  } catch (e) {
    toast("could not reorder", e.message);
  }
  renderFixtures();
}

// Opens the form. A null id is a new one.
async function editFixture(id, room) {
  // Which machine this is for, settled before anything is typed. See `chooseWriteRoom` in js/rooms.js.
  if (!await chooseWriteRoom(rowOf(allFixtures, id, room), "fixture")) return;
  const f = rowOf(allFixtures, id, room) || {
    id: "", label: "", harness: "", cwd: "", theme: "",
    // A new fixture resumes and starts, because that is what somebody adding
    // one means. Anyone who wants otherwise is one click away from it.
    resume: true, enabled: true,
    sort: allFixtures.length
  };
  const dlg = document.getElementById("fixture");
  dlg.dataset.editing = f.id;
  document.getElementById("f-heading").textContent = f.id ? "fixture" : "new fixture";

  const enabled = allHarnesses.filter(h => h.enabled);
  document.getElementById("f-harness").innerHTML = enabled.map(h =>
    `<option value="${esc(h.id)}"${h.id === f.harness ? " selected" : ""}>${esc(h.label)}</option>`
  ).join("");
  // Every theme, with an explicit entry for "let the project decide".
  document.getElementById("f-theme").innerHTML = themeOptionsHTML(f.theme || "");

  document.getElementById("f-label").value = f.label || "";
  document.getElementById("f-cwd").value = f.cwd || "";
  document.getElementById("f-theme").value = f.theme || "";
  document.getElementById("f-resume").checked = !!f.resume;
  // Empty means latest, which is what an existing fixture with resume on
  // should always have been doing.
  document.getElementById("f-resume-mode").value =
    f.resume_mode === "card" ? "card" : "latest";
  document.getElementById("f-enabled").checked = !!f.enabled;
  document.getElementById("f-delete").hidden = !f.id;

  if (!enabled.length) {
    tellUser("atrium", "no runner is enabled yet. turn one on under " +
      paneLink("runners", "rooms &rsaquo; runners") + " first.");
    return;
  }
  dlg.showModal();
}

async function saveFixture() {
  const dlg = document.getElementById("fixture");
  const id = dlg.dataset.editing || "";
  const known = allFixtures.find(x => x.id === id);
  const body = {
    id,
    label: document.getElementById("f-label").value.trim(),
    harness: document.getElementById("f-harness").value,
    cwd: document.getElementById("f-cwd").value.trim(),
    theme: document.getElementById("f-theme").value.trim(),
    resume: document.getElementById("f-resume").checked,
    resume_mode: document.getElementById("f-resume-mode").value,
    enabled: document.getElementById("f-enabled").checked,
    // Keeps its place in the order, or goes last when it is new.
    sort: known ? known.sort : allFixtures.length,
    // Carried through, or saving would forget which card this starts onto and
    // the next start would open a second one beside it.
    task_id: known ? known.task_id : ""
  };
  let saved;
  try {
    saved = await api(id ? `/v1/fixtures/${id}` : "/v1/fixtures", {
      method: id ? "PUT" : "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body)
    });
  } catch (e) {
    tellText("atrium", e.message);
    return;
  }
  dlg.close();
  renderFixtures();

  // Offers to start a new fixture now, because otherwise it does nothing until the next restart. Only on create, and
  // only when enabled.
  if (id || !body.enabled) return;
  const newID = (saved && saved.id) || "";
  if (!newID) return;
  if (!await confirmUser("start it now?",
    "It comes up with atrium from now on. Starting it now means you do not have to " +
    "restart the daemon to get the terminal you just asked for.",
    "start it", "fixture-start-now")) return;
  startFixtureNow(newID);
}

async function deleteFixture() {
  const id = document.getElementById("fixture").dataset.editing;
  if (!id) return;
  if (!await confirmUser("delete this fixture?",
    "It stops coming up with atrium. The card it started and anything running on it are " +
    "left alone.", "delete it")) return;
  try {
    await api(`/v1/fixtures/${id}`, { method: "DELETE" });
  } catch (e) {
    tellText("atrium", e.message);
    return;
  }
  document.getElementById("fixture").close();
  renderFixtures();
}

// One at a time: see oneAtATime in js/core.js.
function startFixtureNow(id, room) { return oneAtATime("fixture:" + id, () => startFixtureNowNow(id, room)); }

async function startFixtureNowNow(id, room) {
  if (!await chooseWriteRoom(rowOf(allFixtures, id, room), "fixture")) return;
  try {
    await api(`/v1/fixtures/${id}/start`, { method: "POST" });
    toast("starting", "it will appear in terminals");
  } catch (e) {
    toast("could not start it", e.message);
  }
  refresh();
}

// Which runner's hooks file a row belongs to, or "" when atrium has none for it. Matched on the command, because the id
// is free text.
function hookTargetFor(h) {
  const cmd = (h.cmd || "").toLowerCase().replace(/\\/g, "/");
  const leaf = cmd.split("/").pop().replace(/\.(exe|cmd|bat|ps1)$/, "");
  if (leaf === "claude") return "claude";
  if (leaf === "codex") return "codex";
  return "";
}

// What a runner with no hooks can tell atrium, which is nothing. Said on the row, because a blank reads as wired.
const REPORTS_NOTHING =
  "this runner has no hook system, so atrium learns nothing from it: no activity, " +
  "no session starting or ending, and no id to resume from. its card shows the " +
  "terminal, the permission gate and whatever you typed on the card itself.";

// The missing-hooks reminder can be turned off, in the same store as every other "do not ask me again".
const HOOK_NAG = "hooks-nag";

// The way in, on the row it belongs with. With the reminder off the button stays and only the count and the colour go.
function hooksChip(h) {
  const target = hookTargetFor(h);
  if (!target) return `<span class="by missing" data-tip="${esc(REPORTS_NOTHING)}">n/a</span>`;
  const rep = target === "codex" ? codexHooks : hookReport;
  // A row atrium could wire and has not looked at yet, so no count.
  if (!rep) return `<button onclick="openHooks()" data-tip="${esc(target)} hooks">hooks</button>`;
  if (rep.refused) {
    return `<button onclick="openHooks()"
      data-tip="${esc(rep.refused)}">hooks: cannot wire</button>`;
  }
  const n = skippedConfirms()[HOOK_NAG] ? 0 : rep.missing;
  return `<button class="${n ? "go" : ""}" onclick="openHooks()"
    data-tip="${n ? "atrium cannot see what these sessions are doing" : esc(target) + " hooks"}"
    >hooks${n ? `: ${n} missing` : ""}</button>`;
}

// Runner setup: what stops a runner working in the folders atrium launches it in, such as an untrusted folder or a
// missing sign-in. The daemon runs the checks.
function setupChip(h) {
  const s = h.setup;
  if (!s) return "";
  const n = s.failing || 0;
  return `<button class="${n ? "go" : ""}" data-setup="${esc(s.adapter)}"
    onclick="openRunnerSetup('${esc(h.id)}','${esc(h.room || "")}')"
    data-tip="${n ? "this runner will stop or run restricted where atrium launches it" : "setup checks pass"}"
    >setup${n ? `: ${n} to fix` : " ok"}</button>`;
}

function openRunnerSetup(id, room) {
  const dlg = document.getElementById("runner-setup");
  dlg.dataset.id = id;
  dlg.dataset.room = room || "";
  renderRunnerSetup();
  dlg.showModal();
}

const SETUP_STATE = { ok: "found", fail: "missing", warn: "missing", "n/a": "" };

// One check as a row, then the fix under it: a button per target for a fix
// atrium applies, the command with a copy button for one it only explains.
function setupCheckRow(c, h) {
  const cls = SETUP_STATE[c.state] || "";
  let fix = "";
  if (c.fix === "apply") {
    const targets = (c.targets && c.targets.length) ? c.targets : [""];
    fix = targets.map(t => `<div class="row line">
      ${t ? `<code class="grow ell" data-tip="${esc(t)}">${esc(t)}</code>` : `<span class="grow"></span>`}
      <button class="go" data-setup-fix="${esc(c.id)}"
        onclick='fixRunnerSetup(${JSON.stringify(c.id).replace(/'/g, "&#39;")},${
          JSON.stringify(t).replace(/'/g, "&#39;")})'>${esc(c.fix_label || "fix")}</button></div>`).join("");
  } else if (c.fix === "explain" && c.command) {
    fix = `<div class="row line copypath"><code class="grow">${esc(c.command)}</code>
      <button onclick='copyText(this, ${JSON.stringify(c.command).replace(/'/g, "&#39;")})'
        data-tip="copy this command">copy</button></div>`;
  }
  const where = c.path
    ? `<div class="row line copypath"><span class="hintline">file</span><code class="grow ell">${esc(c.path)}</code>
        <button onclick='copyText(this, ${JSON.stringify(c.path).replace(/'/g, "&#39;")})'
          data-tip="copy this path">copy</button></div>`
    : "";
  return `<div class="row line" data-setup-check="${esc(c.id)}">
      <span class="tool">${esc(c.label)}</span>
      <span class="grow"></span>
      <span class="by ${cls}">${esc(c.state)}</span>
    </div>
    <div class="row line"><span class="hintline">${esc(c.detail || "")}</span></div>${fix}${
      c.state === "ok" || c.state === "n/a" ? "" : where}`;
}

function renderRunnerSetup() {
  const dlg = document.getElementById("runner-setup");
  const h = rowOf(allHarnesses, dlg.dataset.id, dlg.dataset.room);
  const host = document.getElementById("runner-setup-status");
  if (!h || !h.setup || !host) return;
  const s = h.setup;
  document.getElementById("runner-setup-title").textContent = `${h.label} setup`;
  const bin = s.installed
    ? `<span class="by found" data-tip="${esc(s.exe)}" data-tip-above>installed${s.version ? " " + esc(s.version) : ""}</span>
       <code class="grow ell" data-tip="${esc(s.exe)}" data-tip-above>${esc(s.exe)}</code>`
    : `<span class="by missing">not installed</span><span class="grow"></span>`;
  setHTML(host, `<div class="panel"><div class="row line">${bin}</div>` +
    (s.checks || []).map(c => setupCheckRow(c, h)).join("") + `</div>`);
}

// Applying one fix. Confirmed first and never skippable, for the reason
// installHooks gives: this edits a file atrium does not own.
async function fixRunnerSetup(check, target) {
  const dlg = document.getElementById("runner-setup");
  const h = rowOf(allHarnesses, dlg.dataset.id, dlg.dataset.room);
  if (!h || !h.setup) return;
  const c = (h.setup.checks || []).find(x => x.id === check);
  if (!c) return;
  const what = target ? ` for <b>${esc(target)}</b>` : "";
  if (!await confirmUser(`${esc(c.fix_label || "fix")}?`,
    `Atrium edits <b>${esc(c.path || "the runner's config")}</b>${what}. A copy of the old file is kept ` +
    `beside it, and nothing already in the file is changed or removed.`, c.fix_label || "fix")) return;
  if (!await chooseWriteRoom(h, "runner")) return;
  let got;
  try {
    got = await api(`/v1/harnesses/${encodeURIComponent(h.id)}/setup/fix`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ check, target: target || "" })
    });
  } catch (e) {
    tellText("could not fix it", e.message);
    return;
  }
  h.setup = got.report;
  renderRunnerSetup();
  toast(got.changed ? "fixed" : "nothing to change",
    got.backup ? `the old file is at ${got.backup}` : (got.path || ""));
  refresh();
}

async function openHooks() {
  document.getElementById("hooks").showModal();
  await loadHooks();
  renderHooks();
}

// Which hooks are wired, and the offer to wire them. Activity, subagent counts and reaching an idle session need them.
async function loadHooks() {
  const before = hookReport ? hookReport.missing : null;
  try { hookReport = await api("/v1/hooks"); } catch (e) { return; }

  // Codex keeps its hooks in its own file. Loaded only when codex is a runner this machine uses.
  codexHooks = null;
  if ((allHarnesses || []).some(h => h.id === "codex" && h.enabled)) {
    try { codexHooks = await api("/v1/hooks?runner=codex"); } catch (e) { codexHooks = null; }
  }

  // Nothing left to do closes the dialog, but only on the way to zero and not when it was opened with everything wired.
  paintHookSteps();

  if (before !== null && before > 0 && hookReport.missing === 0) {
    const dlg = document.getElementById("hooks");
    if (dlg.open) dlg.close();
    toast("all hooks wired", "sessions started from now on report what they are doing");
  }
}

// One hook, as a row, for both runners. `runner` is empty for claude.
function hookRow(h, runner) {
  const done = h.installed && !h.stale;
  // Both paths in the tooltip, so `points elsewhere` can be acted on.
  const drift = h.stale
    ? `this entry runs:\n${h.found || "(nothing)"}\n\natrium is running:\n${h.want || ""}`
    : (h.found || "");
  const state = h.stale
    ? `<span class="by missing" data-tip="${esc(drift)}">points elsewhere</span>`
    : done
      ? `<span class="by found" data-tip="${esc(h.found || "")}">wired</span>`
      : `<span class="by missing">not wired</span>`;
  // Each row decides for itself, so somebody can want one event and not another.
  const arg = runner ? `,'${esc(runner)}'` : "";
  const act = done ? "" : `
    <button class="go" onclick="installHooks(['${esc(h.event)}']${arg})"
      data-tip="write this one entry">wire it</button>` +
    // The manual steps read the claude report, so they are offered only there
    // rather than showing the wrong command for the other runner.
    (runner ? "" : `
    <button onclick="showHookSteps('${esc(h.event)}')"
      data-tip="the command to run yourself">manually</button>`);
  // An optional hook is off on purpose and not missing. What it does is said in full, because it changes what a session
  // does.
  const state2 = h.optional && !h.installed
    ? `<span class="by" data-tip="offered, not installed by default">off</span>`
    : state;
  const warn = h.warn
    ? `<div class="row line"><span class="hintline warn">${esc(h.warn)}</span></div>`
    : "";
  return `<div class="row line${h.optional ? " optional" : ""}">
    <span class="tool">${esc(h.hook)}</span>
    <span class="grow ell" data-tip="${esc(h.why)}">${esc(h.why)}</span>
    ${state2}
    ${act}
  </div>${warn}`;
}

function renderHooks() {
  const host = document.getElementById("hook-status");
  const rep = hookReport;
  if (!host || !rep) return;

  const rows = (rep.hooks || []).map(h => hookRow(h, "")).join("");

  // Which file was changed.
  const where = `<div class="row line copypath">
      <code>${esc(rep.path)}</code>
      <button onclick='copyText(this, ${JSON.stringify(rep.path).replace(/'/g, "&#39;")})'
        data-tip="copy this path">copy</button>
      ${rep.exists ? "" : `<span class="by">does not exist yet</span>`}
    </div>`;

  if (rep.unreadable) {
    setHTML(host, `<div class="panel">${where}${rows}
      <div class="row line"><span class="by missing">that file is not valid json, so atrium
      will not write to it. fix it and reload.</span></div></div>`);
    return;
  }

  const quiet = !!skippedConfirms()[HOOK_NAG];
  // The rows do them one at a time. These do the lot, which is what you want
  // the first time and never again.
  const action = rep.missing === 0
    ? `<span class="by found">all wired. sessions started from now on report what they are doing.</span>`
    : `<button class="go" onclick="installHooks()">do all ${rep.missing} for me</button>
       <button onclick="showHookSteps()">let me do them all manually</button>`;

  // The reminder is separate from the wiring, and stays offerable once it is
  // off: not wiring these is a choice, and so is changing your mind.
  const nag = rep.missing === 0 ? "" : quiet
    ? `<button onclick="setHookNag(false)"
         data-tip="show the count on the claude row again">remind me again</button>`
    : `<button onclick="setHookNag(true)"
         data-tip="keep the button, drop the count and the color">stop reminding me</button>`;

  setHTML(host, `<div class="panel">${where}${rows}
    <div class="row line">${nag}<span class="grow"></span>${action}</div></div>` +
    codexPanel());
}

// Codex's hooks, in codex's own file, so in a panel of their own. Drawn only when codex is a runner this machine uses.
function codexPanel() {
  const rep = codexHooks;
  if (!rep) return "";
  const rows = (rep.hooks || []).map(h => hookRow(h, "codex")).join("");
  const where = `<div class="row line copypath">
      <code>${esc(rep.path)}</code>
      <button onclick='copyText(this, ${JSON.stringify(rep.path).replace(/'/g, "&#39;")})'
        data-tip="copy this path">copy</button>
      ${rep.exists ? "" : `<span class="by">does not exist yet</span>`}
    </div>`;
  // Writing the file is not enough for codex, and saying so is the difference
  // between a button that worked and a button that appeared to.
  const trust = rep.trust
    ? `<div class="row line"><span class="hintline warn">${esc(rep.trust)}</span></div>`
    : "";
  // A runner atrium cannot point at this binary, with the reason. Codex strips no quotes from a hook command, so a path
  // with a space in it cannot work.
  const action = rep.refused
    ? `<span class="by missing" data-tip="${esc(rep.refused)}">cannot be wired here</span>`
    : rep.missing === 0
      ? `<span class="by found">all wired.</span>`
      : `<button class="go" onclick="installHooks(null, 'codex')"
           >do all ${rep.missing} for me</button>`;
  const refused = rep.refused
    ? `<div class="row line"><span class="hintline warn">${esc(rep.refused)}</span></div>`
    : "";
  return `<h3 class="s-section">codex</h3>
    <div class="panel">${where}${rows}${refused}${trust}
      <div class="row line"><span class="grow"></span>${action}</div></div>`;
}

let hookReport = null;
// Codex's own hooks, in its own file. Null when codex is not a runner this
// machine uses, which is not the same as none installed.
let codexHooks = null;

// Claude Code's name for the hook that carries one atrium event, for saying
// which one a button is about.
function hookNameFor(event, rep) {
  const r = rep || hookReport;
  const h = (r && r.hooks || []).find(x => x.event === event);
  return h ? h.hook : event;
}

// The line that would go into settings.json for one event, which is what
// claude code will actually run.
function installedCommandFor(event, rep) {
  const r = rep || hookReport;
  const h = (r && r.hooks || []).find(x => x.event === event);
  return h ? h.want : "";
}

// Always confirmed: this edits a file atrium does not own, and a broken settings.json breaks every claude session on
// the machine.
async function installHooks(events, runner) {
  // Which report this is about. Codex keeps its own, in its own file.
  const rep = runner === "codex" ? codexHooks : hookReport;
  if (!rep) return;
  const label = runner === "codex" ? "Codex" : "Claude Code";
  const n = events ? events.length : rep.missing;
  const which = events
    ? `the <b>${esc(hookNameFor(events[0], rep))}</b> entry`
    : `${n} entr${n === 1 ? "y" : "ies"}`;
  // No path here: it is already on screen in the dialog behind this one, and
  // `.asktext code` is a block, so an inline one breaks the sentence in half.
  const hook = events ? hookNameFor(events[0], rep) : "";
  const body = events
    ? `${label} will run this on every <b>${esc(hook)}</b>:` +
      `<code>${esc(installedCommandFor(events[0], rep))}</code>` +
      "It joins anything already registered under that hook rather than replacing it."
    : `Atrium registers ${which}, one per hook, each running this binary with the ` +
      "name of the event. Anything already registered is left alone.";

  if (!await confirmUser(events ? `wire ${hook}?` : "wire these hooks?",
    body +
    "<br><br>A copy of your settings is kept first. Sessions already running keep their old " +
    "settings until they are restarted.",
    n === 1 ? "wire it" : "wire them")) return;
  try {
    const res = await api("/v1/hooks/install", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ events: events || [], runner: runner || "" })
    });
    // Codex will not run a hook it has not been shown, so saying "wired" and
    // stopping would be a button that reports success and changes nothing.
    const next = runner === "codex" && codexHooks && codexHooks.trust
      ? " " + codexHooks.trust
      : "";
    toast("hooks wired", (res.backup
      ? "the old settings were copied to " + res.backup
      : "the file was created") + next);
  } catch (e) {
    toast("nothing was changed", e.message);
  }
  // The dialog and the chip behind it both read the same report.
  await loadHooks();
  renderHooks();
  renderRunners();
}

// The manual route: `hook install` commands to run, not the hook command that belongs inside settings.json. One event
// named shows only that step.
function showHookSteps(only) {
  stepsFilter = only || "";
  document.getElementById("steps").showModal();
  paintHookSteps();
}

// Which hook the open steps dialog is about, empty for all of them. Kept so
// the dialog can be redrawn when settings.json changes underneath it.
let stepsFilter = "";

// Redraws the steps without the ones already done, and closes when none are left.
function paintHookSteps() {
  const dlg = document.getElementById("steps");
  const rep = hookReport;
  if (!dlg.open || !rep) return;

  const wanted = (rep.hooks || [])
    .filter(h => !stepsFilter || h.event === stepsFilter)
    .filter(h => !h.installed || h.stale);

  if (!wanted.length) {
    dlg.close();
    return;
  }
  renderHookSteps(rep, wanted);
}

function renderHookSteps(rep, wanted) {
  const only = stepsFilter;

  const steps = wanted.map(h => {
    const cmd = installCommand(rep, h.event);
    return `
    <div class="step">
      <div class="steptop">
        <b>${esc(h.hook)}</b>
        <span class="by">${esc(h.why)}</span>
        <span class="grow"></span>
        <button onclick='copyText(this, ${JSON.stringify(cmd).replace(/'/g, "&#39;")})'
          data-tip="copy this command">copy</button>
      </div>
      <pre class="code">${esc(cmd)}</pre>
    </div>`;
  }).join("");

  // All of them at once, for anyone who would rather run one line.
  const all = only ? "" : `
    <div class="step">
      <div class="steptop">
        <b>all of them</b>
        <span class="by">one command, same result as the button</span>
        <span class="grow"></span>
        <button onclick='copyText(this, ${JSON.stringify(installCommand(rep, "")).replace(/'/g, "&#39;")})'
          data-tip="copy this command">copy</button>
      </div>
      <pre class="code">${esc(installCommand(rep, ""))}</pre>
    </div>`;

  document.getElementById("steps-path").textContent = rep.path;
  document.getElementById("steps-copy").onclick = e => copyText(e.target, rep.path);
  setHTML(document.getElementById("steps-list"), all + steps);
}

// The command that installs one hook, or all of them when event is empty. By absolute path, because `atrium` may not be
// on the PATH.
function installCommand(rep, event) {
  const h = (rep.hooks || [])[0];
  // `want` is `<exe> hook --event x`, so everything before " hook " is the
  // binary, quotes and all.
  const exe = h ? h.want.split(" hook ")[0] : "atrium";
  return exe + " hook install" + (event ? " --event " + event : "");
}

// Copies one command and says so on the button that was pressed. A toast for
// this would be a notification about a click you just made.
async function copyText(btn, text) {
  try {
    await navigator.clipboard.writeText(text);
    btn.textContent = "copied";
  } catch (e) {
    btn.textContent = "could not copy";
  }
  setTimeout(() => { btn.textContent = "copy"; }, 1400);
}

// Opens the runner form filled in from what was found. Anything unknown is left empty with the reason, because a
// guessed flag fails on first use.
function linesToList(v) {
  return (v || "").split("\n").map(s => s.trim()).filter(Boolean);
}

async function editHarness(id, room, seed) {
  // `seed` is a row to fill the form from while still adding a new one. `id` alone says whether this is an edit.
  const src = seed || rowOf(allHarnesses, id, room);
  if (!await chooseWriteRoom(src, "runner")) return;
  const h = src || {
    id: "", label: "", cmd: "", args: [], resume_args: [], prompt_args: [], model_args: [], cwd: "", env: {},
    launch_mode: "window", rules_source: "", package: "", notes: "", enabled: false
  };
  document.getElementById("h-heading").textContent =
    id ? "edit " + h.label : seed ? "duplicate " + (seed.from || "") : "add a runner";
  document.getElementById("h-id").value = h.id;
  document.getElementById("h-id").disabled = !!id;
  document.getElementById("h-label").value = h.label || "";
  document.getElementById("h-cmd").value = h.cmd || "";
  document.getElementById("h-args").value = (h.args || []).join("\n");
  document.getElementById("h-resume").value = (h.resume_args || []).join("\n");
  document.getElementById("h-fork").value = (h.fork_args || []).join("\n");
  document.getElementById("harness").dataset.forkCopy = h.fork_copy || "";
  document.getElementById("h-prompt").value = (h.prompt_args || []).join("\n");
  document.getElementById("h-model").value = (h.model_args || []).join("\n");
  document.getElementById("h-effort").value = (h.effort_args || []).join("\n");
  document.getElementById("h-model-env").value = h.model_env || "";
  document.getElementById("h-effort-env").value = h.effort_env || "";
  document.getElementById("h-exit").value = (h.exit_keys || []).join("\n");
  document.getElementById("h-prepare").value = h.prepare || "";
  document.getElementById("h-bracket").checked = !!h.bracketed_paste;
  document.getElementById("h-midturn").checked = !!h.mid_turn_input;
  document.getElementById("h-queuesmid").checked = !!h.queues_mid_turn;
  document.getElementById("h-cwd").value = h.cwd || "";
  document.getElementById("h-env").value =
    Object.entries(h.env || {}).map(([k, v]) => `${k}=${v}`).join("\n");
  document.getElementById("h-rules").value = h.rules_source || "";
  document.getElementById("h-login-read").value = h.login_read || "";
  document.getElementById("h-login-fix").value = h.login_fix || "";
  document.getElementById("h-package").value = h.package || "";
  document.getElementById("h-notes").value = h.notes || "";
  document.querySelectorAll("#h-mode button").forEach(b =>
    b.classList.toggle("on", b.dataset.v === (h.launch_mode || "window")));
  document.getElementById("h-delete").style.display = id ? "" : "none";
  // What DELETE would act on, which is nothing for a form that is adding.
  document.getElementById("harness").dataset.editing = id || "";
  document.getElementById("harness").dataset.enabled = h.enabled ? "1" : "0";
  document.getElementById("harness").showModal();
}

document.querySelectorAll("#h-mode button").forEach(b => b.addEventListener("click", () => {
  document.querySelectorAll("#h-mode button").forEach(x => x.classList.toggle("on", x === b));
}));

function harnessFromForm() {
  const env = {};
  linesToList(document.getElementById("h-env").value).forEach(line => {
    const i = line.indexOf("=");
    if (i > 0) env[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  });
  const dlg = document.getElementById("harness");
  return {
    id: document.getElementById("h-id").value.trim(),
    label: document.getElementById("h-label").value.trim(),
    enabled: dlg.dataset.enabled === "1",
    cmd: document.getElementById("h-cmd").value.trim(),
    args: linesToList(document.getElementById("h-args").value),
    resume_args: linesToList(document.getElementById("h-resume").value),
    fork_args: linesToList(document.getElementById("h-fork").value),
    fork_copy: dlg.dataset.forkCopy || "",
    prompt_args: linesToList(document.getElementById("h-prompt").value),
    model_args: linesToList(document.getElementById("h-model").value),
    effort_args: linesToList(document.getElementById("h-effort").value),
    model_env: document.getElementById("h-model-env").value.trim(),
    effort_env: document.getElementById("h-effort-env").value.trim(),
    exit_keys: linesToList(document.getElementById("h-exit").value),
    prepare: document.getElementById("h-prepare").value.trim(),
    // Sent on every save, so editing a runner for something else does not
    // quietly clear it: the PUT replaces the whole row.
    bracketed_paste: document.getElementById("h-bracket").checked,
    // The same: whether a message is typed in mid-turn. See saywhen.go.
    mid_turn_input: document.getElementById("h-midturn").checked,
    // The same: whether a mid-turn line only lands in the runner's queued box. See saywhen.go.
    queues_mid_turn: document.getElementById("h-queuesmid").checked,
    cwd: document.getElementById("h-cwd").value.trim(),
    env,
    launch_mode: document.querySelector("#h-mode button.on").dataset.v,
    rules_source: document.getElementById("h-rules").value,
    login_read: document.getElementById("h-login-read").value,
    login_fix: document.getElementById("h-login-fix").value.trim(),
    // Sent on every save for the same reason bracketed paste is: the PUT
    // replaces the whole row, so a field left out is a field cleared.
    package: document.getElementById("h-package").value.trim(),
    notes: document.getElementById("h-notes").value.trim()
  };
}

async function saveHarness() {
  const h = harnessFromForm();
  if (!h.id) { tellUser("atrium", "give it an id"); return; }
  try {
    await api(`/v1/harnesses/${encodeURIComponent(h.id)}`, {
      method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(h)
    });
  } catch (e) { tellText("atrium", e.message); return; }
  document.getElementById("harness").close();
  refresh();
}

async function deleteHarness() {
  const id = document.getElementById("harness").dataset.editing;
  if (!id) return;
  if (!await confirmUser("delete this runner?",
    `<b>${esc(id)}</b> is removed from the list. Anything it already started keeps running.`,
    "delete it")) return;
  try { await api(`/v1/harnesses/${encodeURIComponent(id)}`, { method: "DELETE" }); }
  catch (e) { tellText("atrium", e.message); return; }
  document.getElementById("harness").close();
  refresh();
}

// A copy of a runner, to change one thing about.
function copyHarness(id, room) {
  const src = rowOf(allHarnesses, id, room);
  if (!src) return;
  editHarness("", room, Object.assign({}, src, {
    id: nextCopyID(src.id, room),
    label: src.label ? src.label + " copy" : "",
    enabled: false,
    // What it was a copy OF, for the heading. Not a field on a harness.
    from: src.label || src.id
  }));
}

// nextCopyID suggests an id that is free ON THAT MACHINE. A room's runners are
// its own, so `claude-copy` being taken on sparta says nothing about athens.
function nextCopyID(id, room) {
  const taken = new Set((allHarnesses || [])
    .filter(h => (h.room || "") === (room || ""))
    .map(h => h.id));
  const base = id + "-copy";
  if (!taken.has(base)) return base;
  for (let n = 2; n < 100; n++) {
    if (!taken.has(base + n)) return base + n;
  }
  return base;
}

// Launch, for a named runner or with a picker. `ontoTask` starts onto a card that already exists, so a resume keeps its
// history on one card.
async function startOffered(id) {
  const t = (lastTasks || []).find(x => x.id === id);
  if (!t) return;
  await openLaunch(t.runner || null, "", t.worktree, t.id, {
    title: t.display_title || t.title || "",
    why: t.why || "",
    prompt: t.prompt || "",
    tags: t.tags || [],
    // The link the source raised it with, for the recogniser to turn into a directory.
    url: t.url || ""
  });
}

// `where` is the destination for whatever this starts: "here" for the terminals tab, "window" for its own window. Held
// on the dialog, because the menu decides it and `doLaunch` reads it.
let launchWhere = "here";

// What the last recognised url worked out, held for `doLaunch`: the fields the dialog has no box for, such as the repo,
// the branch and the window.
let launchResolved = null;

function clearResolved(url) {
  launchResolved = null;
  fillLaunchRepo();
  const box = document.getElementById("l-url");
  if (box) box.value = url || "";
  const note = document.getElementById("l-link-note");
  if (note) {
    note.textContent = url || "";
    note.classList.remove("warn");
  }
  const field = document.getElementById("l-link-field");
  if (field) field.hidden = !url;
}

// Paste a link, fill the form in. It starts nothing. `known` is what the paste box already read the link as, so it is
// not asked twice.
async function recogniseLink(known) {
  const url = document.getElementById("l-url").value.trim();
  const note = document.getElementById("l-link-note");
  if (!url) return;
  note.classList.remove("warn");
  note.textContent = "recognising...";
  let got;
  try {
    got = known || await api("/v1/recognise", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ url })
    });
  } catch (e) {
    note.classList.add("warn");
    // A url nothing matches is a 404 and reads as one. Not a failure: this
    // atrium has no row for that shape yet, and the fix is to write one.
    const none = /404|no recogniser/i.test(e.message);
    note.textContent = none
      ? "nothing here knows what that is yet. add a row for it under runners, recognisers."
      : e.message;
    return none ? "none" : null;
  }
  launchResolved = got;

  // An empty answer never clears what somebody typed.
  const put = (id, v) => { if (v) document.getElementById(id).value = v; };
  put("l-cwd", got.cwd);
  put("l-title", got.title);
  put("l-prompt", got.prompt);
  put("l-tags", (got.tags || []).join(", "));
  // What the directory box said after the recognise, so a launch can tell a directory typed over from one left alone.
  got.shownCwd = document.getElementById("l-cwd").value.trim();

  const bits = [got.label || got.recogniser];
  if (got.fetch_error) bits.push("the fetch failed, so anything it would have added " +
    "is missing: " + got.fetch_error);
  // A link the open verb takes makes its own worktree, so the directory not being there yet is not a problem.
  const opens = !!pastedOpenKind();
  const problem = opens ? "" : got.problem;
  if (problem) bits.push(problem);
  if (opens) bits.push("go makes the worktree for you");
  note.textContent = bits.join(". ");
  // A missing worktree, a hole in a template or a broken fetch all read the
  // same way here: something to go and do before pressing launch.
  note.classList.toggle("warn", !!(problem || got.fetch_error));
  note.title = got.fetch_detail || "";
  fillLaunchRepo();
  if (opens) { linkRoomDefault(got); noteHolder(); }
  syncMore();
  return got;
}

// Which room a launch goes to when nobody said. A scoped board launches in its room. On the hub's ALL view it is the
// room that holds the link's repo, else the one last launched on.
const LAUNCH_ROOM_STORE = "atrium.launch.room";

function lastLaunchRoom() {
  try { return localStorage.getItem(LAUNCH_ROOM_STORE) || ""; } catch (e) { return ""; }
}

// Remembered from what a launch answered: the room an open says it went to, else the room tag on the card's id, else
// the room the request named.
function rememberLaunchRoom(room, id) {
  let r = String(room || "");
  const s = String(id || "");
  if (!r && s.indexOf("~") > 0) r = s.slice(0, s.indexOf("~"));
  if (!r) return;
  try { localStorage.setItem(LAUNCH_ROOM_STORE, r); } catch (e) {}
}

// The rooms that hold host/org/repo, asked of each room at once (`/v1/scm/has`, the same question the hub's own
// placement asks). A room that does not answer in time does not hold it.
async function roomsHolding(repo) {
  const rooms = (typeof hubRooms === "undefined" ? [] : hubRooms) || [];
  if (!repo || !rooms.length) return [];
  const ask = r => Promise.race([
    api("/v1/scm/has?repo=" + encodeURIComponent(repo), { headers: { "X-Atrium-Room": r.name } })
      .then(x => (x && x.has ? r.name : ""), () => ""),
    new Promise(res => setTimeout(() => res(""), 2500))
  ]);
  return (await Promise.all(rooms.map(ask))).filter(Boolean);
}

function linkRepoOf(got) {
  const v = (got && got.vars) || {};
  const host = String(v.host || (got && got.host) || "").toLowerCase();
  return host && v.org && v.repo ? host + "/" + v.org + "/" + v.repo : "";
}

// The room box, for a recognised link: the holder when there is one, else what fillLaunchRoom already put there (the
// last room). Changed by hand in the meantime, it is left alone.
async function linkRoomDefault(got) {
  const field = document.getElementById("l-room-field");
  const sel = document.getElementById("l-room");
  if (!field || field.hidden || !sel) return;
  const before = sel.value;
  const holders = await roomsHolding(linkRepoOf(got));
  if (!holders.length || sel.value !== before || launchResolved !== got) return;
  if (holders.includes(sel.value)) return;
  sel.value = holders[0];
  if (typeof sel.onchange === "function") sel.onchange();
}

// Who holds the link, said in the dialog before go. Hub only. A newer ask wins, so a slow answer never writes over it.
let holderAsk = 0;

async function noteHolder() {
  const ask = ++holderAsk;
  const note = document.getElementById("l-link-note");
  const field = document.getElementById("l-room-field");
  const url = launchResolved && launchResolved.url;
  if (!note || !url || !field || field.hidden || !pastedOpenKind()) return;
  let h;
  try {
    h = await api("/_hub/pr-claims/holder?url=" + encodeURIComponent(url) +
      "&repo=" + encodeURIComponent(launchRepoNow()));
  } catch (e) { return; }
  if (ask !== holderAsk || !h || !h.owner) return;
  const room = document.getElementById("l-room").value;
  if (room && h.owner === room) return;
  const live = !!h.card;
  note.classList.add("warn");
  note.textContent = h.owner + " is already working on this" +
    (live ? ", go brings its card up" : (room ? ", go moves it to " + room : ""));
}

// The room an open with no dialog goes to on the ALL view, by the same rule. "" leaves it to the hub, which puts a
// link a room already claimed on that room.
async function linkRoomFor(got) {
  const rooms = (typeof hubRooms === "undefined" ? [] : hubRooms) || [];
  const scoped = typeof roomNow === "function" ? roomNow() : "";
  if (!hubIsHub || scoped || rooms.length < 2) return "";
  const holders = await roomsHolding(linkRepoOf(got));
  const last = lastLaunchRoom();
  if (holders.includes(last)) return last;
  if (holders.length) return holders[0];
  return rooms.some(r => r.name === last) ? last : "";
}

// A link pasted on the board, outside any box, opens at once (js/link-opening.js). One nothing recognises comes back to
// the bar with the reason.
document.addEventListener("paste", async e => {
  if (!flagOn("paste")) return;
  const t = e.target;
  if ((t && (t.closest ? t.closest("input, textarea, select, [contenteditable], .xterm") : null)) ||
      document.querySelector("dialog[open]")) return;
  const text = ((e.clipboardData && e.clipboardData.getData("text")) || "").trim();
  if (!QUICKPASTE_URL.test(text)) return;
  e.preventDefault();
  await quickPasteGo(text, false);
});

// What an open is doing, on the card it is becoming (js/link-opening.js). The server sends each step as an
// `open-progress` event with this id.
let openProgressId = "";

function onOpenProgress(e) {
  let d;
  try { d = JSON.parse(e.data); } catch (err) { return; }
  if (!d || !d.id || !d.step) return;
  linkOpeningStep(d.id, d.step);
}

// Clears the model when the dialog opens or the runner changes, and hides the control for a runner without model_args,
// such as a shell.
function setLaunchModel(h) {
  // The setup select resets and hides the same way: it is a claude runner's, and each launch starts on full setup.
  const setupField = document.getElementById("l-setup-field");
  if (setupField) {
    setupField.hidden = !(h && hookTargetFor(h) === "claude");
    document.getElementById("l-setup").value = "full";
  }
  // The effort box resets and hides the same way, for a runner with no way to
  // take one.
  const effortField = document.getElementById("l-effort-field");
  const effortBox = document.getElementById("l-effort");
  if (effortField && effortBox) {
    effortField.hidden = !(h && ((h.effort_args || []).length || (h.effort_env || "").trim()));
    effortBox.value = "";
  }
  const field = document.getElementById("l-model-field");
  const box = document.getElementById("l-model");
  if (!field || !box) return;

  const can = !!(h && ((h.model_args || []).length || (h.model_env || "").trim()));
  field.hidden = !can;
  box.value = "";
  if (!can) return;

  const list = document.getElementById("l-model-seen");
  if (list) list.innerHTML = modelsSeen.map(m => `<option value="${esc(m)}">`).join("");

  // The operator's own picker, as buttons. `default` is the empty box.
  const pick = document.getElementById("l-model-pick");
  if (!pick) return;
  pick.hidden = !modelPicker.length;
  if (!modelPicker.length) return;
  pick.innerHTML = [{ ID: "", Label: "default" }].concat(modelPicker).map(m =>
    `<button type="button" data-model="${esc(m.ID || m.model || "")}"
       >${esc(m.Label || m.label || m.ID || m.model)}</button>`).join("");
  pick.querySelectorAll("button").forEach(b => {
    b.onclick = () => { box.value = b.dataset.model; paintModelPick(); };
  });
  paintModelPick();
}

// Which button the box is currently showing, so typing an id by hand lights its button.
function paintModelPick() {
  const box = document.getElementById("l-model");
  const pick = document.getElementById("l-model-pick");
  if (!box || !pick) return;
  const now = box.value.trim();
  pick.querySelectorAll("button").forEach(b =>
    b.classList.toggle("on", b.dataset.model === now));
}

// setThrowaway disables the directory box because atrium makes the path. The typed value is kept, so unticking the box
// restores it and the path is asked for again.
function setThrowaway(on) {
  const cwd = document.getElementById("l-cwd");
  if (!cwd) return;
  cwd.disabled = on;
}

// setHome is the new-home tick: it quiets the directory box like a throwaway, shows the repo and branch boxes, and
// unticks the throwaway, since each is its own answer to where the card works.
function setHome(on) {
  const fields = document.getElementById("l-home-fields");
  if (fields) fields.hidden = !on;
  const cwd = document.getElementById("l-cwd");
  if (cwd) cwd.disabled = on || document.getElementById("l-throwaway-on").checked;
}

document.getElementById("l-home-on").addEventListener("change", e => {
  if (e.target.checked) {
    document.getElementById("l-throwaway-on").checked = false;
    syncMore();
  }
  setHome(e.target.checked);
});

document.getElementById("l-throwaway-on").addEventListener("change", e => {
  if (e.target.checked) {
    document.getElementById("l-home-on").checked = false;
    setHome(false);
  }
  setThrowaway(e.target.checked);
  // A throwaway has nothing of a link's to clean up.
  syncMore();
});

// Typing an id by hand lights the matching button, and typing something else
// lights none.
document.getElementById("l-model").addEventListener("input", paintModelPick);

// loadHarnesses fills the runner list once and answers with it, because it is configuration. The runners tab replaces
// it when something changes, and `fresh` asks again.
async function loadHarnesses(fresh) {
  if (allHarnesses.length && !fresh) return allHarnesses;
  try {
    const got = await api("/v1/harnesses");
    allHarnesses = got.harnesses || [];
    // What has been typed into the model box before, which rides along with
    // the runners because both are read the moment the dialog opens.
    modelsSeen = got.models || [];
    // The operator's own picker, when they have one. See
    // `internal/claudeconf/models.go`.
    modelPicker = got.model_picker || [];
  } catch (e) {}
  return allHarnesses;
}

// launchRunnerHere starts a runner in a directory with no dialog. The other fields are left empty and not guessed at.
function launchRunnerHere(harnessID, cwd, ontoTask, room) { return oneAtATime("launch:" + (ontoTask ? bareId(ontoTask) : harnessID + "@" + cwd), () => launchRunnerHereNow(harnessID, cwd, ontoTask, room)); }

async function launchRunnerHereNow(harnessID, cwd, ontoTask, room) {
  // On the card's own machine, because the directory is that machine's. Empty on a plain daemon and on a scoped board.
  const headers = { "Content-Type": "application/json" };
  if (room) headers["X-Atrium-Room"] = room;
  let task;
  try {
    task = await api("/v1/launch", {
      method: "POST",
      headers,
      // AS HELD, tag and all. The hub routes by the tag and strips it on the
      // way into the room. See docs/fabric/card-room-routing.md.
      body: JSON.stringify({ harness: harnessID, cwd: cwd || "", task_id: ontoTask || "" })
    });
  } catch (e) { tellText("could not start it", e.message); return; }
  // The answer is the daemon's word on the card, ahead of its own event. See `cardLaunched` in js/cards.js.
  cardLaunched(task);
  if (task && task.supervised) {
    switchView("terms");
    openTerm(task);
    return;
  }
  switchView("board");
}

// launchRoomNow is the room a launch will start in, as the dialog has it. Empty when the room field is not shown.
function launchRoomNow() {
  const field = document.getElementById("l-room-field");
  if (!field || field.hidden) return "";
  return document.getElementById("l-room").value || "";
}

// launchableHarnesses is the runners a card can start on the given room: turned on, and with their command found there
// (`found`). An empty room means the one machine there is.
function launchableHarnesses(room) {
  return allHarnesses.filter(h =>
    h.enabled && h.found && (!room || (h.room || "") === room));
}

// defaultHarness is the runner preselected when none was chosen: claude when it is usable, so a setup that had it keeps
// it, else the first usable one. The room's DefaultRunner makes the same choice.
function defaultHarness(usable) {
  return usable.find(h => h.id === "claude") || usable[0] || null;
}

// refreshLaunchRunners fills the runner picker from the selected room and keeps the current choice when it can. Answers
// the selected row, or null when the room has none. Does nothing when the picker is hidden.
function refreshLaunchRunners(preferId) {
  if (document.getElementById("l-pick-field").hidden) return null;
  const picker = document.getElementById("l-harness");
  const note = document.getElementById("l-pick-note");
  const go = document.getElementById("l-go");
  const room = launchRoomNow();
  const usable = launchableHarnesses(room);

  if (!usable.length) {
    picker.innerHTML = "";
    if (go) go.disabled = true;
    if (note) {
      note.hidden = false;
      const link = "<a href=\"#\" onclick=\"document.getElementById('launch').close();" +
        "goRunners('runners');return false\">set one up</a>";
      note.innerHTML = room
        ? "No runner on " + esc(room) + " is turned on and installed. " + link +
          " on that machine first."
        : "No runner is turned on and installed. " + link + " first.";
    }
    return null;
  }
  if (go) go.disabled = false;
  if (note) { note.hidden = true; note.innerHTML = ""; }

  const want = usable.find(h => h.id === preferId) || defaultHarness(usable);
  picker.innerHTML = usable.map(x =>
    `<option value="${esc(x.id)}"${x.id === want.id ? " selected" : ""}>${esc(x.label)}</option>`).join("");
  launchTarget.harness = want.id;
  setLaunchModel(want);
  return want;
}

// The named prompts (`allActions`, js/notes-files.js) offered as the opening message. Picking one fills the box, which
// stays editable. Painted from what is held, then again when the read lands.
function fillLaunchPresets() {
  const sel = document.getElementById("l-preset");
  const paint = () => {
    const keep = sel.value;
    const on = allActions.filter(a => a.enabled && a.prompt);
    sel.innerHTML = "";
    sel.add(new Option("start from a named prompt", ""));
    for (const a of on) sel.add(new Option(a.label || a.id, a.id));
    sel.value = on.some(a => a.id === keep) ? keep : "";
    sel.hidden = !on.length;
  };
  sel.value = "";
  paint();
  loadActions().then(paint);
  sel.onchange = () => {
    const a = allActions.find(x => x.id === sel.value);
    if (a) document.getElementById("l-prompt").value = a.prompt;
  };
}

async function openLaunch(id, resume, cwd, ontoTask, prefill, where) {
  launchWhere = where === "window" ? "window" : "here";
  // Held already, from the read bootBoard starts. Awaiting it anyway would put a round trip between the click and the
  // dialog, and the dialog would show before or after its options depending on the network.
  if (!allHarnesses.length) await loadHarnesses();
  if (!allHarnesses.some(h => h.enabled)) {
    tellUser("atrium", "no runner is enabled yet. turn one on under " +
      paneLink("runners", "rooms &rsaquo; runners") + " first.");
    goRunners("runners");
    return;
  }
  const picking = !id;
  document.getElementById("l-reason").hidden = true;
  // New work starts closed and empty each time the dialog opens (js/launchrepo.js).
  document.getElementById("l-nw").hidden = true;
  document.getElementById("l-nw-name").value = "";
  document.getElementById("l-nw-from").value = "";

  // The room is settled before the runner list is drawn, because the runners offered are that room's.
  document.getElementById("l-pick-field").hidden = !picking;
  fillLaunchRoom(ontoTask);

  const picker = document.getElementById("l-harness");
  // Changing the runner re-asks the model question, because the answer is per runner.
  picker.onchange = () => {
    launchTarget.harness = picker.value;
    setLaunchModel(launchableHarnesses(launchRoomNow()).find(x => x.id === picker.value));
  };

  // A resume or a specific runner names its row, and a fresh pick draws from the selected room. launchTarget is set
  // first because the room and runner controls read it.
  const fallback = allHarnesses.find(x => x.id === id) ||
    allHarnesses.find(x => x.enabled) || allHarnesses[0];
  launchTarget = { harness: (fallback && fallback.id) || id || "", resume: resume || "", task_id: ontoTask || "" };
  let h = fallback;
  if (picking) {
    h = refreshLaunchRunners(id) || fallback;
  } else {
    // Picker hidden, so no room filtering applies. Clear any dead-end state a
    // previous open left on the launch button and the note.
    const go = document.getElementById("l-go");
    if (go) go.disabled = false;
    const note = document.getElementById("l-pick-note");
    if (note) { note.hidden = true; note.innerHTML = ""; }
  }

  document.getElementById("l-heading").textContent =
    resume ? "resume " + (h.label || h.id) : picking ? "new agent" : "start " + (h.label || h.id);
  const pre = prefill || {};
  document.getElementById("l-cwd").value = cwd || h.cwd || "";
  document.getElementById("l-title").value = pre.title || "";
  document.getElementById("l-why").value = pre.why || "";
  document.getElementById("l-prompt").value = pre.prompt || "";
  fillLaunchPresets();
  document.getElementById("l-tags").value = (pre.tags || []).join(", ");

  // Every dialog starts with nothing recognised, or the previous link's repo and branch would go onto this card unseen.
  clearResolved(pre.url || "");
  // Resuming has nothing to recognise. An offered card usually carries a link and no directory, so its url is put in
  // the box.
  if (resume) document.getElementById("l-link-field").hidden = true;

  // A resumed conversation already has its instruction, and the daemon refuses
  // both. Hidden rather than disabled, so there is nothing to wonder about.
  document.getElementById("l-prompt-field").hidden = !!resume;

  // Reset throwaway on every open. Only offer it for a new directory choice;
  // resumed conversations and existing cards already have directories.
  document.getElementById("l-throwaway-field").hidden = !!resume || !!ontoTask;
  document.getElementById("l-throwaway-on").checked = false;
  setThrowaway(false);
  document.getElementById("l-home-field").hidden = !!resume || !!ontoTask;
  document.getElementById("l-home-on").checked = false;
  document.getElementById("l-home-repo").value = "";
  document.getElementById("l-home-branch").value = "";
  setHome(false);
  if (typeof loadHomes === "function") loadHomes();
  // Off every time, like the model: deleting what a link made is asked for each time it is wanted.
  document.getElementById("l-cleanup-on").checked = false;

  // Resuming is opt-out, because starting fresh by accident discards the conversation.
  const rf = document.getElementById("l-resume-field");
  rf.hidden = !resume;
  if (resume) {
    document.getElementById("l-resume-on").checked = true;
    document.getElementById("l-resume-note").textContent =
      "unchecked, this starts a fresh conversation in the same directory.";
  }

  // The model control resets every time, because it is for one launch only.
  setLaunchModel(h);
  // A resume keeps the setup its card was started with (the tag is on the card), so it is not asked again.
  if (resume) document.getElementById("l-setup-field").hidden = true;

  // Terminate and remove, only when the dialog is aimed at an existing card. The dialog closes first, so a confirmation
  // is not stacked on it.
  const termBtn = document.getElementById("l-terminate");
  const forgetBtn = document.getElementById("l-forget");
  if (termBtn && forgetBtn) {
    termBtn.hidden = !ontoTask;
    forgetBtn.hidden = !ontoTask;
    termBtn.onclick = null;
    forgetBtn.onclick = null;
    if (ontoTask) {
      termBtn.onclick = async () => {
        document.getElementById("launch").close();
        await killById(ontoTask);
      };
      forgetBtn.onclick = async () => {
        document.getElementById("launch").close();
        let t;
        try { t = await api(`/v1/tasks/${ontoTask}`); }
        catch (e) { toast("could not load the card", e.message); return; }
        await deleteCard(ontoTask, t);
      };
    }
  }

  syncMore();
  // `quiet` fills the dialog in and does not show it: Enter in the paste box opens the link with the defaults the
  // dialog would have had, and the dialog only appears if something needs fixing. See quickPasteGo.
  if (!pre.quiet) {
    document.getElementById("launch").showModal();
    document.getElementById("l-cwd").focus();
    launchRestTerminal();
  }
  return true;
}

// The terminal behind the dialog stops using the GPU while it is open, because a visible WebGL terminal makes every
// press slow. See docs/backlog/ui/launch-dialog-notes.md.
function launchRestTerminal() {
  const dlg = document.getElementById("launch");
  const t = typeof term !== "undefined" ? term : null;
  if (!t || !t._atriumGl) return;
  dropWebgl(t);
  dlg.addEventListener("close", () => {
    if (typeof term !== "undefined" && term === t && !t._atriumGl) useWebgl(t);
  }, { once: true });
}

// Which machine this card starts on, asked only when there is more than one answer. A card already on the board is not
// asked, because it is already somewhere.
function fillLaunchRoom(ontoTask) {
  const field = document.getElementById("l-room-field");
  if (!field) return;
  const rooms = (typeof hubRooms === "undefined" ? [] : hubRooms);
  const scoped = typeof roomNow === "function" ? roomNow() : "";
  if (!hubIsHub || scoped || ontoTask || rooms.length < 2) {
    field.hidden = true;
    return;
  }
  const sel = document.getElementById("l-room");
  sel.innerHTML = rooms.map(r =>
    `<option value="${esc(r.name)}">${esc(r.name)}${r.host ? " — " + esc(r.host) : ""}</option>`
  ).join("");
  // The room this board last launched on, when it is still here. A link's repo held by a room moves it there once the
  // link is read (linkRoomDefault).
  const last = lastLaunchRoom();
  if (rooms.some(r => r.name === last)) sel.value = last;
  // Changing the machine re-draws the runner list, because a runner offered
  // here is one the selected room can actually start. See refreshLaunchRunners.
  sel.onchange = () => { refreshLaunchRunners(launchTarget && launchTarget.harness); noteHolder(); };
  field.hidden = false;
}

// What the dialog shows of a link: the line naming it, when there is one.
function syncMore() {
  const link = String((document.getElementById("l-url") || {}).value || "").trim() !== "";
  const field = document.getElementById("l-link-field");
  if (field && !document.getElementById("l-resume-field").hidden) field.hidden = true;
  else if (field) field.hidden = !link;
  // What only a link has: the clean up tick. A throwaway has nothing of a link's to clean up.
  const away = document.getElementById("l-throwaway-on");
  const cleanup = document.getElementById("l-cleanup-field");
  if (cleanup) cleanup.hidden = !link || !!(away && away.checked);
}

// A pasted pull request needs a worktree before it is a card. The room makes it through `pr-worktree`.
function pastedPR() {
  const r = launchResolved;
  const v = (r && r.vars) || {};
  if (!r || !(r.tags || []).includes("pull-request") || !v.org || !v.repo || !(Number(v.num) > 0)) return null;
  if (document.getElementById("l-cwd").value.trim() !== (r.cwd || "").trim()) return null;
  return { host: r.host || v.host || "", org: v.org, repo: v.repo, number: Number(v.num) };
}

// What the open verb would make of the recognised link: "pr", "issue", "branch", "support", or "". The board's copy of
// `classify` in internal/api/openkinds.go. The server decides in the end.
function pastedOpenKind(resolved) {
  const r = resolved || launchResolved;
  if (!r) return "";
  const v = r.vars || {};
  const host = String(v.host || r.host || "").trim();
  const named = !!(host && String(v.org || "").trim() && String(v.repo || "").trim());
  const num = Number(v.num) || 0;
  const branch = String(r.branch || "").trim();
  const fills = branch !== "" && !branch.includes("{");
  if ((r.tags || []).includes("pull-request")) return named && num > 0 ? "pr" : "";
  if (named && num > 0 && fills) return "issue";
  if (named && num <= 0 && fills) return "branch";
  if (!named && host && num > 0 && fills) return "support";
  return "";
}

// The repos the board's cards are in, "host/org/repo", newest card first, a handful. The repo field's other choices
// besides the row's default.
function recentRepos(max) {
  const seen = new Set();
  const out = [];
  const cards = (lastTasks || []).slice().sort((a, b) =>
    String(b.created_at || "").localeCompare(String(a.created_at || "")));
  for (const t of cards) {
    if (!t.host || !t.org || !t.repo) continue;
    const slug = String(t.host).toLowerCase() + "/" + t.org + "/" + t.repo;
    if (seen.has(slug.toLowerCase())) continue;
    seen.add(slug.toLowerCase());
    out.push(slug);
    if (out.length >= (max || 6)) break;
  }
  return out;
}

// The repo field, shown only for a link that names no repo (Interview Q6). The row's default selected, then the
// recent repos, then "no repo", which the open takes as `none`: a scratch folder of the card's own.
function fillLaunchRepo() {
  const field = document.getElementById("l-repo-field");
  const sel = document.getElementById("l-repo");
  if (!field || !sel) return;
  if (pastedOpenKind() !== "support") {
    field.hidden = true;
    sel.innerHTML = "";
    return;
  }
  const def = String(launchResolved.default_repo || "").trim();
  const repos = (def ? [def] : []).concat(recentRepos(6).filter(x => x.toLowerCase() !== def.toLowerCase()));
  sel.innerHTML = repos.map(x =>
    `<option value="${esc(x)}">${esc(x)}${x === def ? " (default)" : ""}</option>`).join("") +
    '<option value="none">no repo</option>';
  sel.value = def || "none";
  field.hidden = false;
}

// The `repo` the open is sent: "" leaves the row's default to the server, which is what Enter sends.
function launchRepoNow() {
  const field = document.getElementById("l-repo-field");
  if (!field || field.hidden) return "";
  const v = document.getElementById("l-repo").value;
  const def = String((launchResolved && launchResolved.default_repo) || "").trim();
  return v === def ? "" : v;
}

// `at` is for a caller with no launch dialog (the move of a review to another room): {room, say(text, warn)}. The
// worktree is then made on that room and the dialog's fields are left alone.
function pastedSay(at, text, warn) {
  if (at && at.say) { at.say(text, warn); return; }
  const note = document.getElementById("l-link-note");
  note.classList.toggle("warn", !!warn);
  note.textContent = text;
}

async function makePastedWorktree(pr, at) {
  const providers = (await api("/v1/providers")).providers || [];
  const p = providers.find(x => x.worktrees && (x.host || "github.com") === pr.host);
  if (!p) return null;
  pastedSay(at, "making the worktree for " + pr.org + "/" + pr.repo + "#" + pr.number + "...");
  const headers = { "Content-Type": "application/json" };
  const chosen = document.getElementById("l-room-field");
  if (at && at.room) {
    headers["X-Atrium-Room"] = at.room;
  } else if (chosen && !chosen.hidden && document.getElementById("l-room").value) {
    headers["X-Atrium-Room"] = document.getElementById("l-room").value;
  }
  let room = "";
  let made;
  try {
    made = await cappedFetch(fetch, "/v1/providers/" + encodeURIComponent(p.name) + "/pr-worktree", {
      method: "POST", headers, body: JSON.stringify(pr)
    }, async res => { room = res.headers.get("X-Atrium-Placed-Room") || ""; return apiFinish(res); });
  } catch (e) {
    // The forge's own sentence, as it came, beside the link it is about.
    pastedSay(at, e.message, true);
    throw e;
  }
  if (!at) document.getElementById("l-cwd").value = made.path;
  pastedSay(at, (made.existed ? "the worktree was already there: " : "made the worktree: ") + made.path);
  return { path: made.path, room };
}

// The review of a pasted pull request, started on the room the launch goes to. An error is the dialog's note and the
// card still launches. Answers the row, and whether this paste made it, or null when there is no row.
async function startPastedReview(pr, room, at) {
  const headers = { "Content-Type": "application/json" };
  if (room) headers["X-Atrium-Room"] = room;
  try {
    const out = await api("/v1/prs", { method: "POST", headers, body: JSON.stringify({ url: at ? at.url : launchResolved.url || "" }) });
    if (!out || !out.pr) return null;
    return { row: out.pr, created: out.created !== false };
  } catch (e) {
    pastedSay(at, "the review did not start: " + e.message, true);
    return null;
  }
}

// The card of a row that is already under review, when it is still there to attach.
async function liveWalkerOf(row, room) {
  if (!row || !row.walker_task) return null;
  const headers = room ? { "X-Atrium-Room": room } : {};
  try {
    const t = await api("/v1/tasks/" + encodeURIComponent(row.walker_task), { headers });
    return t && t.id && t.status !== "done" && t.status !== "dead" ? t : null;
  } catch (e) {
    return null;
  }
}

// The launched card is the row's walker, so the walk drawer finds the row by it.
async function setPastedWalker(row, task, room, at) {
  const headers = { "Content-Type": "application/json" };
  if (room) headers["X-Atrium-Room"] = room;
  try {
    const out = await api("/v1/prs/" + encodeURIComponent(row.id) + "/walker", {
      method: "POST", headers, body: JSON.stringify({ action: "set", task })
    });
    if (out && out.pr && typeof pullsApplyRow === "function") pullsApplyRow(out.pr);
  } catch (e) {
    pastedSay(at, "the card is not tied to the review: " + e.message, true);
  }
}

// Through `busyWhile`, so the press shows and a second one, by click or by
// Enter, is refused while the first is starting. See js/core.js.
function doLaunch() {
  if (!launchTarget) return;
  return busyWhile("l-go", launchNow, "starting…");
}

async function launchNow(opening) {
  const picker = document.getElementById("l-harness");
  const resumeOff = !document.getElementById("l-resume-field").hidden &&
    !document.getElementById("l-resume-on").checked;
  // Send an empty directory for throwaways. The daemon ignores the flag when
  // a directory is supplied, so a previous field value must not carry through.
  const throwaway = !document.getElementById("l-throwaway-field").hidden &&
    document.getElementById("l-throwaway-on").checked;
  const homeOn = !document.getElementById("l-home-field").hidden && document.getElementById("l-home-on").checked;
  const cleanup = !document.getElementById("l-cleanup-field").hidden &&
    document.getElementById("l-cleanup-on").checked;
  // Every recognised link goes to the open verb unless the directory was typed over, which names a place to start in.
  const opening_ = !throwaway && !homeOn && !!launchResolved &&
    document.getElementById("l-cwd").value.trim() === (launchResolved.shownCwd || "");
  // Which machine it starts on: the room box, else linkRoomFor's answer, else the hub decides.
  const headers = { "Content-Type": "application/json" };
  const roomField = document.getElementById("l-room-field");
  let room = "";
  if (roomField && !roomField.hidden) room = document.getElementById("l-room").value;
  else if (opening && opening.room) room = opening.room;
  if (room) headers["X-Atrium-Room"] = room;
  // A pasted link is one call: the worktree, the card and a pull request's review row, undone on the room if a step
  // fails. One that names no piece of work is refused as not_openable and launches the old way.
  let out = null;
  if (opening_) {
    const url = launchResolved.url || document.getElementById("l-url").value.trim();
    const id = (opening && opening.id) || linkOpeningId();
    openProgressId = id;
    if (!linkOpenings.has(id)) linkOpeningBegin(id, url, launchResolved.title || "");
    else linkOpeningName(id, launchResolved.title || "");
    const launch = document.getElementById("launch");
    if (launch.open) launch.close();
    // The room gives up a worktree at 3 minutes, so an answer that has not come by 5 never will (a room restarted under it).
    const ctrl = new AbortController();
    const giveUp = setTimeout(() => ctrl.abort(), 300000);
    linkOpenings.get(id).abort = () => ctrl.abort();
    try {
      out = await api("/v1/open", {
        method: "POST", headers, signal: ctrl.signal, body: JSON.stringify({
          progress: id,
          url,
          why: document.getElementById("l-why").value.trim(),
          harness: document.getElementById("l-pick-field").hidden ? launchTarget.harness : picker.value,
          title: document.getElementById("l-title").value.trim(),
          prompt: document.getElementById("l-prompt").value.trim(),
          model: document.getElementById("l-model").value.trim(),
          effort: document.getElementById("l-effort").value.trim(),
          repo: launchRepoNow(),
          // A room chosen by name takes a link another room holds, unless that room has a card live on it.
          pick: !!(roomField && !roomField.hidden && room)
        })
      });
    } catch (e) {
      if (!(e.body && e.body.code === "not_openable")) {
        const held = e && e.body && (e.body.code === "held" || e.body.code === "launch_failed") ? e.body.card : "";
        if (held) {
          linkOpeningEnd(id);
          toast(url, "already has a card, here it is");
          await linkOpeningGoto(held);
          return;
        }
        linkOpeningFail(id, e && e.name === "AbortError" ? "the room did not answer in 5 minutes" : (e && e.message) || String(e), held);
        return;
      }
    } finally {
      clearTimeout(giveUp);
      if (openProgressId === id) openProgressId = "";
    }
    linkOpeningEnd(id);
  }
  if (out) {
    if (out.live) {
      // The holder has a card live on it: that card comes up, here or in its own window, and nothing was launched.
      toast(out.title || out.key || "that link", "already running on " + (out.held_by || "another room"));
      const live = out.card ? await api("/v1/tasks/" + encodeURIComponent(out.card)) : null;
      if (!live) { switchView("board"); return; }
      if (poppedOut(live.id)) { popOutTask(live.id); return; }
      switchView("terms");
      openTerm(live);
      return;
    }
    rememberLaunchRoom(out.room || room, out.card);
    if (out.created === false) {
      const pr = pastedPR();
      toast(pr ? pr.org + "/" + pr.repo + "#" + pr.number : out.title || out.key || "that link",
        out.pr ? "already under review, attached its card" : "already open, attached its card");
    }
    const card = out.card ? await api("/v1/tasks/" + encodeURIComponent(out.card)) : null;
    if (typeof refresh === "function") refresh();
    if (!card) { switchView("board"); return; }
    if (launchWhere === "window") { popOutTask(card.id); return; }
    switchView("terms");
    openTerm(card);
    return;
  }
  const body = Object.assign({}, launchTarget, {
    harness: document.getElementById("l-pick-field").hidden ? launchTarget.harness : picker.value,
    // As held, `room~id` and all. The hub routes by the tag and strips it. See docs/fabric/card-room-routing.md.
    task_id: launchTarget.task_id || "",
    // No resume id means no resume arguments, so the daemon starts fresh.
    resume: resumeOff ? "" : launchTarget.resume,
    throwaway,
    cwd: throwaway || homeOn ? "" : document.getElementById("l-cwd").value.trim(),
    title: document.getElementById("l-title").value.trim(),
    why: document.getElementById("l-why").value.trim(),
    // Split on commas and never on spaces, the same rule everywhere else: a
    // tag with a space in it is one tag.
    tags: document.getElementById("l-tags").value
      .split(",").map(x => x.trim()).filter(Boolean).concat(cleanup ? [CLEANUP_TAG] : []),
    // Empty while resuming, since the field is hidden and the daemon refuses
    // a prompt and a resume together.
    prompt: resumeOff || !launchTarget.resume
      ? document.getElementById("l-prompt").value.trim() : "",
    // An empty model uses the runner default for new cards. Existing cards keep
    // their saved model when no replacement is supplied.
    model: document.getElementById("l-model").value.trim(),
    // The same for the effort. See docs/runtime/launch-options-design.md.
    effort: document.getElementById("l-effort").value.trim()
  });
  // Full setup says nothing, so a plain launch posts what it always did. Superlean implies lean on the room, so only
  // the one flag goes.
  if (!document.getElementById("l-setup-field").hidden) {
    const setup = document.getElementById("l-setup").value;
    if (setup === "lean") body.lean = true;
    else if (setup === "superlean") body.superlean = true;
  }
  // What the recogniser knew, sent only when there was something.
  if (launchResolved) {
    Object.assign(body, {
      repo: launchResolved.repo || "",
      org: launchResolved.org || "",
      host: launchResolved.host || "",
      branch: launchResolved.branch || "",
      window: launchResolved.window || "",
      theme: launchResolved.theme || "",
      source_kind: launchResolved.kind || "",
      source_url: launchResolved.url || ""
    });
  }
  if (homeOn) {
    body.home = true;
    body.repo = document.getElementById("l-home-repo").value.trim();
    body.branch = document.getElementById("l-home-branch").value.trim();
  }
  // A launch through the hub takes seconds, and a modal held open that long left every click on the board dead, so
  // the dialog shuts first. A refusal brings it back still filled in, and `busyWhile` puts the reason in it.
  const dlg = document.getElementById("launch");
  const shown = dlg.open;
  dlg.close();
  if (detail.open) detail.close();
  const starting = shown ? toast("starting " + (body.title || body.harness), body.cwd || room || "") : null;
  let task;
  try {
    task = await api("/v1/launch", {
      method: "POST", headers, body: JSON.stringify(body)
    });
  } catch (e) {
    if (shown) dlg.showModal();
    throw e;
  } finally {
    if (starting && starting.dismiss) starting.dismiss();
  }
  // The room a launch went to is the default the next link opens on (linkRoomFor), whichever way it launched.
  rememberLaunchRoom(room, task && task.id);
  // Recorded for a launch onto a card the board already lists. A brand new card is left for the list to bring. See
  // `cardLaunched` in js/cards.js.
  cardLaunched(task);

  // Straight to the terminal you just started.
  if (task && task.supervised) {
    if (launchWhere === "window") {
      // Its own window. The board does not attach first, because the pane would flicker.
      popOutTask(task.id);
      return;
    }
    switchView("terms");
    openTerm(task);
    return;
  }
  switchView("board");
}

// xterm sizes itself in characters and has to be told that its box changed.
addEventListener("resize", onTermResize);
// The header changes height when a badge appears or the nav wraps, neither of
// which fires a window resize, and both of which change the terminal's box.
if (window.ResizeObserver) {
  const header = document.querySelector("header");
  if (header) {
    new ResizeObserver(() => onTermResize()).observe(header);
  }
  // The pane itself, so switching views or opening a permission strip inside
  // it re-fits without waiting for a window resize that will never come.
  const screen = document.getElementById("t-screen");
  if (screen) new ResizeObserver(() => onTermResize()).observe(screen);
}

