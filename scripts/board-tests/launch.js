// launch: starting work: the launch dropdowns, the new work dialog, throwaway runners.
//
// Units: launchNewAgent, launchGroupPlus, launchNewAgentGroups, launchRepoUrls, launchLink, launchThrowaway, launchSetup, launchPresets, newWorkDialog, launchNewAgentPath, launchResumeFromDetail, detailDormantHead, launchFirstInstall.
// `units` is what the harness runs, in suite order. `sections` is for HEADLESS_ONLY, which names a section and not a unit.
// Alone: `node scripts/board-tests/launch.js` runs just these units, the way the full run would.
const path = require("path");
const { slow, frames } = require("../lib/browser.js");
const { mock } = require("../lib/mock.js");
const { fail } = require("../lib/results.js");

// The temporary-directory tick in the new-agent dialog: ticked, the path box goes quiet and the launch carries
// throwaway:true with no directory and no clean-up tick. Unticked, the path is back and is sent. A resume does not
// offer it. THROWAWAY_SHOTS=<dir> writes the dialog, light and dark.
async function launchThrowawaySection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const bodies = [];
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    await p.route(/\/v1\/launch(\?|$)/, async r => {
      bodies.push(JSON.parse(r.request().postData() || "{}"));
      await r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ id: "t1", status: "running" }) });
    });
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openLaunch === "function" && typeof doLaunch === "function");
    const state = () => p.evaluate(() => ({
      field: !!document.getElementById("l-throwaway-field") && !document.getElementById("l-throwaway-field").hidden, on: !!(document.getElementById("l-throwaway-on") || {}).checked,
      cwdOff: document.getElementById("l-cwd").disabled, cwd: document.getElementById("l-cwd").value,
      cleanup: !!document.getElementById("l-cleanup-field") && !document.getElementById("l-cleanup-field").hidden }));
    await p.evaluate(async () => { await openLaunch(null, "", "/work/here", null, null); });
    let s = await state();
    if (!s.field || s.on || s.cwdOff || s.cwd !== "/work/here") fail("launchThrowaway: a fresh dialog " + JSON.stringify(s));
    if (process.env.THROWAWAY_SHOTS) {
      for (const theme of ["light", "dark"]) {
        await p.emulateMedia({ colorScheme: theme });
        await p.evaluate(t => { document.documentElement.dataset.theme = t; }, theme);
        await p.locator("dialog#launch").screenshot({ path: process.env.THROWAWAY_SHOTS + "/launch-" + (process.env.THROWAWAY_TAG || "after") + "-" + theme + ".png" });
      }
    }
    await p.click("#l-throwaway-on");
    s = await state();
    if (!s.on || !s.cwdOff || s.cwd !== "/work/here") fail("launchThrowaway: ticking left the path box live or lost its value " + JSON.stringify(s));
    await p.evaluate(() => doLaunch());
    await p.waitForFunction(() => !document.getElementById("launch").open, null, { timeout: slow(5000) }).catch(() => fail("launchThrowaway: the dialog stayed open"));
    if (bodies.length !== 1 || bodies[0].throwaway !== true || bodies[0].cwd !== "") fail("launchThrowaway: ticked body " + JSON.stringify(bodies));
    await p.evaluate(async () => { await openLaunch(null, "", "/work/here", null, null); });
    s = await state();
    if (s.on || s.cwdOff) fail("launchThrowaway: the tick carried over to the next open " + JSON.stringify(s));
    await p.evaluate(() => doLaunch());
    await p.waitForFunction(() => !document.getElementById("launch").open, null, { timeout: slow(5000) }).catch(() => fail("launchThrowaway: the dialog stayed open"));
    const b = bodies[1] || {};
    if (b.throwaway || b.cwd !== "/work/here") fail("launchThrowaway: unticked body " + JSON.stringify(bodies));
    await p.evaluate(async () => { await openLaunch(null, "abc", "/work/here", null, null); });
    if ((await state()).field) fail("launchThrowaway: a resume offered a throwaway");
    await p.evaluate(() => document.getElementById("launch").close());
    if (errors.length) fail("launchThrowaway: page errors " + errors.join(" | "));
  } finally {
    await ctx.close();
  }
  if (!bad) console.log("launchThrowaway ok");
}

// The setup select in the launch dialog (docs/changes/r-superlean-launch-p3.md), for a claude runner only. Full setup
// (the default) sends neither flag, lean sends lean:true, superlean sends superlean:true alone. It resets on every
// open, and is hidden for another runner and for a resume. SETUP_SHOTS=<dir> writes the dialog.
async function launchSetupSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const bodies = [];
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    await p.route(/\/v1\/launch(\?|$)/, async r => {
      bodies.push(JSON.parse(r.request().postData() || "{}"));
      await r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ id: "t1", status: "running" }) });
    });
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openLaunch === "function" && typeof doLaunch === "function");
    const state = () => p.evaluate(() => ({ shown: !document.getElementById("l-setup-field").hidden,
      value: document.getElementById("l-setup").value, options: [...document.getElementById("l-setup").options].map(o => o.value) }));
    const launch = async setup => {
      await p.evaluate(async () => { await openLaunch(null, "", "/work/here", null, null); });
      if (setup) await p.selectOption("#l-setup", setup);
      await p.evaluate(() => doLaunch());
      await p.waitForFunction(() => !document.getElementById("launch").open, null, { timeout: slow(5000) }).catch(() => fail("launchSetup: the dialog stayed open"));
      return bodies[bodies.length - 1] || {};
    };
    await p.evaluate(async () => { await openLaunch(null, "", "/work/here", null, null); });
    let s = await state();
    if (!s.shown || s.value !== "full" || s.options.join() !== "full,lean,superlean") fail("launchSetup: a fresh dialog " + JSON.stringify(s));
    if (process.env.SETUP_SHOTS) {
      await p.selectOption("#l-setup", "superlean");
      await p.locator("dialog#launch").screenshot({ path: process.env.SETUP_SHOTS + "/launch-setup.png" });
    }
    await p.evaluate(() => document.getElementById("launch").close());
    let b = await launch("");
    if ("lean" in b || "superlean" in b) fail("launchSetup: full setup sent a flag " + JSON.stringify(b));
    b = await launch("lean");
    if (b.lean !== true || "superlean" in b) fail("launchSetup: lean body " + JSON.stringify(b));
    b = await launch("superlean");
    if (b.superlean !== true || "lean" in b) fail("launchSetup: superlean body " + JSON.stringify(b));
    await p.evaluate(async () => { await openLaunch(null, "", "/work/here", null, null); });
    if ((await state()).value !== "full") fail("launchSetup: the choice carried over to the next open");
    // another runner and a resume are not offered it
    await p.evaluate(() => { document.getElementById("l-setup").value = "lean"; setLaunchModel({ id: "x", cmd: "C:\\bin\\codex.exe" }); });
    s = await state();
    if (s.shown || s.value !== "full") fail("launchSetup: a runner that is not claude was offered it " + JSON.stringify(s));
    await p.evaluate(() => document.getElementById("launch").close());
    await p.evaluate(async () => { await openLaunch(null, "abc", "/work/here", null, null); });
    if ((await state()).shown) fail("launchSetup: a resume was offered it");
    await p.evaluate(() => document.getElementById("launch").close());
    if (errors.length) fail("launchSetup: page errors " + errors.join(" | "));
  } finally {
    await ctx.close();
  }
  if (!bad) console.log("launchSetup ok");
}

// The named prompts in the launch dialog: the enabled ones are offered over the first instruction, a pick fills the box
// and the launch sends that text. None enabled hides the list, and every open starts unpicked.
async function launchPresetsSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const bodies = [];
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    let actions = [
      { id: "critique", label: "critique", prompt: "Critique the branch.", enabled: true },
      { id: "off", label: "off", prompt: "Not offered.", enabled: false },
    ];
    await p.route(/\/v1\/actions(\?|$)/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ actions }) }));
    await p.route(/\/v1\/launch(\?|$)/, async r => {
      bodies.push(JSON.parse(r.request().postData() || "{}"));
      await r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ id: "t1", status: "running" }) });
    });
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openLaunch === "function" && typeof doLaunch === "function");
    const state = () => p.evaluate(() => ({ shown: !document.getElementById("l-preset").hidden,
      value: document.getElementById("l-preset").value, options: [...document.getElementById("l-preset").options].map(o => o.value) }));
    await p.evaluate(async () => { await openLaunch(null, "", "/work/here", null, null); });
    await p.waitForFunction(() => !document.getElementById("l-preset").hidden, null, { timeout: slow(5000) }).catch(() => fail("launchPresets: the list never showed"));
    const s = await state();
    if (s.value !== "" || s.options.join() !== ",critique") fail("launchPresets: a fresh dialog " + JSON.stringify(s));
    await p.selectOption("#l-preset", "critique");
    if (await p.inputValue("#l-prompt") !== "Critique the branch.") fail("launchPresets: the pick did not fill the box");
    await p.evaluate(() => doLaunch());
    await p.waitForFunction(() => !document.getElementById("launch").open, null, { timeout: slow(5000) }).catch(() => fail("launchPresets: the dialog stayed open"));
    if ((bodies[0] || {}).prompt !== "Critique the branch.") fail("launchPresets: body " + JSON.stringify(bodies));
    actions = [];
    await p.evaluate(async () => { await openLaunch(null, "", "/work/here", null, null); });
    await p.waitForFunction(() => document.getElementById("l-preset").hidden && document.getElementById("l-preset").value === "", null, { timeout: slow(5000) })
      .catch(async () => fail("launchPresets: none enabled still offered or kept the pick " + JSON.stringify(await state())));
    await p.evaluate(() => document.getElementById("launch").close());
    if (errors.length) fail("launchPresets: page errors " + errors.join(" | "));
  } finally {
    await ctx.close();
  }
  if (!bad) console.log("launchPresets ok");
}

// The launch dialog's `repo` list (js/launchrepo.js, docs/changes/launch-repo-picker.md): a panel inside the dialog
// that lists the room's checkouts (GET /v1/checkouts) and the hub's repos (GET /_hub/git/repos), and asks for no
// providers. Pick fills the directory. A hub repo the room has no checkout of offers `clone from hub`, which POSTs
// /v1/checkouts/clone to the chosen room. The last answers paint at once on the next open. Under the list is `start new
// work` (POST /v1/new), which shows a refusal in the dialog. NEWWORK_SHOTS=<dir> writes the dialog with the list open.
async function newWorkDialogSection(browser, base) {
  const wasHub = mock.hubMode;
  mock.hubMode = true;
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 1000 } });
  const asked = [];
  const cloned = [];
  const listed = [];
  let providersAsked = 0;
  let refuse = "";
  let cloneRefuse = "";
  let hubInitRefuse = "";
  const hubInit = [];
  const order = [];
  let holdList = 0;
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    await p.route(/\/v1\/providers(\/|\?|$)/, r => { providersAsked++; r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ providers: [] }) }); });
    const checkoutsByRoom = {
      "": [
        { repo: "ziti", slug: "github/openziti/ziti", path: "/work/ziti-wt/fix-it", branch: "fix/it", linked: true, root: "/work/ziti", last: "2026-10-14T10:00:00Z" },
        { repo: "ziti", slug: "github/openziti/ziti", path: "/work/ziti", branch: "main", linked: false, root: "/work/ziti", last: "2026-10-13T10:00:00Z" },
        { repo: "scratch", slug: "", path: "/work/scratch", branch: "", linked: false, root: "/work/scratch", last: "2026-10-12T10:00:00Z" }],
      w2: [{ repo: "other", slug: "github/o/r", path: "/work/w2/other", branch: "main", linked: false, root: "/work/w2/other", last: "2026-10-12T10:00:00Z" }]
    };
    await p.route(/\/v1\/checkouts(\?|$)/, async r => {
      const room = r.request().headers()["x-atrium-room"] || "";
      listed.push(room);
      if (holdList) await new Promise(res => setTimeout(res, holdList));
      r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ checkouts: checkoutsByRoom[room] || [] }) });
    });
    await p.route(/\/v1\/checkouts\/clone(\?|$)/, r => {
      cloned.push({ room: r.request().headers()["x-atrium-room"] || "", body: JSON.parse(r.request().postData() || "{}") });
      order.push("room");
      if (cloneRefuse) return r.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ error: cloneRefuse }) });
      const repo = cloned[cloned.length - 1].body.repo;
      r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ path: "/work/git/" + (repo.startsWith("github/") ? repo : repo), state: "cloned" }) });
    });
    await p.route(/\/_hub\/git\/init$/, r => {
      hubInit.push(JSON.parse(r.request().postData() || "{}"));
      order.push("hub");
      if (hubInitRefuse) return r.fulfill({ status: 400, contentType: "application/json", body: JSON.stringify({ error: hubInitRefuse }) });
      r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ repo: "gitlab.example.com/team/tool", created: true }) });
    });
    await p.route(/\/_hub\/git\/repos$/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ repos: [
      { host: "github", owner: "openziti", repo: "ziti", url: "u", path: "/p", main: { sha: "", at: null }, branches: [] },
      { host: "github", owner: "acme", repo: "widget", url: "u", path: "/p", main: { sha: "", at: null }, branches: [] }] }) }));
    await p.route(/\/v1\/new(\?|$)/, r => {
      asked.push(JSON.parse(r.request().postData() || "{}"));
      if (refuse) return r.fulfill({ status: 400, contentType: "application/json", body: JSON.stringify({ error: refuse }) });
      return r.fulfill({ status: 201, contentType: "application/json", body: JSON.stringify({ card: "nw1", worktree: "/wt/o/r/some.work", repo: "github.com/o/r", created: true }) });
    });
    await p.route(/\/v1\/tasks\/nw1(\?|$)/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ id: "nw1", title: "some.work", status: "running", worktree: "/wt/o/r/some.work" }) }));
    await p.route(/\/v1\/browse(\?|$)/, r => r.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "the disk said no" }) }));
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openLaunch === "function" && typeof newWorkGo === "function" && hubIsHub, null, { timeout: slow(15000) });
    const seen = () => p.evaluate(() => {
      const shown = id => { const e = document.getElementById(id); return !!e && !e.hidden; };
      return { launch: document.getElementById("launch").open, ask: document.getElementById("ask").open,
        panel: shown("l-nw"), cwd: document.getElementById("l-cwd").value,
        rows: [...document.querySelectorAll("#l-nw-list .pvrepo")].map(e => e.querySelector(".nm").textContent + "|" + (e.querySelector("button") ? "button" : "")),
        text: document.getElementById("l-nw-list").textContent,
        repos: [...document.getElementById("l-nw-repo").options].map(o => o.value),
        note: document.getElementById("l-nw-note").textContent, bnote: document.getElementById("b-note").textContent };
    });
    const shot = async name => {
      if (process.env.NEWWORK_SHOTS) await p.locator("dialog#launch").screenshot({ path: process.env.NEWWORK_SHOTS + "/" + name + ".png" });
    };
    const openList = async () => {
      await p.evaluate(async () => { await openLaunch(null, "", "/work/here", null, null); });
      await p.click("#l-nw-btn");
      await p.waitForFunction(() => document.querySelectorAll("#l-nw-list .pvrepo").length, null, { timeout: slow(5000) });
    };

    // ONE list, one row per repository, the host/org/repo slug and nothing else, a checkout with no slug its folder name: this room's checkouts newest first (a repo with a
    // main checkout and a worktree is one row), then the hub's repos it has none of. No badge, no clone button.
    await openList();
    let s = await seen();
    if (!s.launch || s.ask || !s.panel) fail("repoList: the panel did not open inline " + JSON.stringify(s));
    const want = ["github/openziti/ziti|", "scratch|", "github/acme/widget|"];
    if (s.rows.join() !== want.join()) fail("repoList: the rows were " + JSON.stringify(s.rows));
    if (s.text.includes("/work/") || s.text.includes("fix/it") || s.text.includes("worktree")) fail("repoList: a row shows more than the repo name: " + s.text);
    if (/on the hub|clone from hub/.test(s.text) || await p.locator("#l-nw-list button, #l-nw-list .chip").count()) fail("repoList: the hub badge or the clone button is still drawn: " + s.text);
    if (s.repos.join() !== "github.com/acme/widget,github.com/openziti/ziti") fail("repoList: the new-work repos were " + JSON.stringify(s.repos));
    if (providersAsked) fail("repoList: opening the list asked for providers " + providersAsked + " times");
    await shot("launch-repo-list");

    // the filter narrows what is drawn and reads nothing
    const before = listed.length;
    await p.fill("#l-nw-filter", "scratch");
    s = await seen();
    if (s.rows.join() !== "scratch|" || listed.length !== before) fail("repoList: the filter " + JSON.stringify(s.rows) + " reads " + (listed.length - before));
    await p.fill("#l-nw-filter", "acme");
    s = await seen();
    if (s.rows.join() !== "github/acme/widget|") fail("repoList: the filter did not find the hub repo " + JSON.stringify(s.rows));
    await p.fill("#l-nw-filter", "zzz");
    if (!(await seen()).text.includes("nothing matches")) fail("repoList: an empty filter does not say so");
    await p.fill("#l-nw-filter", "");

    // pick a repo the room has: its main checkout, not the worktree, and nothing is cloned
    await p.locator("#l-nw-list .pvrepo").first().click();
    s = await seen();
    if (s.cwd !== "/work/ziti" || s.panel || !s.launch) fail("repoList: picking did not fill the directory " + JSON.stringify({ cwd: s.cwd, panel: s.panel }));
    if (cloned.length || hubInit.length) fail("repoList: picking a checkout cloned something " + JSON.stringify({ cloned, hubInit }));

    // pick a repo the room lacks: it is cloned from the hub, to the room the dialog names, with no further click. A
    // refusal is a line in the dialog and nothing closes.
    await p.evaluate(() => {
      document.getElementById("l-room-field").hidden = false;
      document.getElementById("l-room").innerHTML = '<option value="">here</option><option value="w2">w2</option>';
      document.getElementById("l-room").value = "";
    });
    await p.click("#l-nw-btn");
    await p.waitForFunction(() => document.querySelectorAll("#l-nw-list .pvrepo").length, null, { timeout: slow(5000) });
    cloneRefuse = "this room has no hub to clone from";
    await p.locator("#l-nw-list .pvrepo", { hasText: "widget" }).click();
    await p.waitForFunction(() => document.getElementById("l-nw-note").textContent.includes("no hub"), null, { timeout: slow(5000) })
      .catch(() => fail("repoList: a refused clone was not said in the dialog"));
    s = await seen();
    if (!s.launch || !s.panel || s.ask || !s.note.includes("clone github/acme/widget")) fail("repoList: a refused clone closed something or lost its name " + JSON.stringify(s));
    if (!(await p.locator("#l-nw-note.warn").count())) fail("repoList: a refused clone is not marked as a warning");
    cloneRefuse = "";
    await p.locator("#l-nw-list .pvrepo", { hasText: "widget" }).click();
    await p.waitForFunction(() => document.getElementById("l-cwd").value === "/work/git/github/acme/widget", null, { timeout: slow(5000) })
      .catch(() => fail("repoList: picking a repo the room lacks did not fill the directory"));
    if (cloned.length !== 2 || cloned[1].body.repo !== "github/acme/widget" || cloned[1].room !== "") fail("repoList: the clone calls were " + JSON.stringify(cloned));
    if (hubInit.length) fail("repoList: a repo the hub has was fetched onto the hub again " + JSON.stringify(hubInit));
    if ((await seen()).panel) fail("repoList: the panel stayed open after a clone");

    // a repo the hub lacks, typed as host/org/repo: the hub clones it from the forge, THEN the room clones from the hub
    await p.click("#l-nw-btn");
    await p.waitForFunction(() => document.querySelectorAll("#l-nw-list .pvrepo").length, null, { timeout: slow(5000) });
    await p.fill("#l-nw-filter", "gitlab.example.com/team/tool");
    s = await seen();
    if (s.rows.join() !== "gitlab.example.com/team/tool|") fail("repoList: a typed repo was not offered as a row " + JSON.stringify(s.rows));
    order.length = 0;
    hubInitRefuse = "the forge refused: repository not found";
    await p.locator("#l-nw-list .pvrepo").click();
    await p.waitForFunction(() => document.getElementById("l-nw-note").textContent.includes("forge refused"), null, { timeout: slow(5000) })
      .catch(() => fail("repoList: a forge refusal was not said in the dialog"));
    s = await seen();
    if (!s.panel || !s.launch || s.cwd !== "/work/git/github/acme/widget" || order.join() !== "hub") fail("repoList: a forge refusal went on or closed " + JSON.stringify({ s, order }));
    await shot("launch-repo-error");
    hubInitRefuse = "";
    await p.locator("#l-nw-list .pvrepo").click();
    await p.waitForFunction(() => document.getElementById("l-cwd").value === "/work/git/gitlab.example.com/team/tool", null, { timeout: slow(5000) })
      .catch(() => fail("repoList: a typed repo did not fill the directory"));
    if (order.join() !== "hub,hub,room") fail("repoList: the hub was not asked before the room: " + order.join());
    if (hubInit[hubInit.length - 1].url !== "https://gitlab.example.com/team/tool" || cloned[cloned.length - 1].body.repo !== "gitlab.example.com/team/tool") fail("repoList: typed calls were " + JSON.stringify({ hubInit, cloned }));
    // a URL is the same thing, and a typed repo the list already has is not offered a second time
    await p.click("#l-nw-btn");
    await p.waitForFunction(() => document.querySelectorAll("#l-nw-list .pvrepo").length, null, { timeout: slow(5000) });
    await p.fill("#l-nw-filter", "https://github.com/acme/widget.git");
    s = await seen();
    if (s.rows.length > 1) fail("repoList: a typed repo the list has was offered twice " + JSON.stringify(s.rows));
    await p.fill("#l-nw-filter", "https://gitlab.example.com/team/tool.git");
    if ((await seen()).rows.join() !== "gitlab.example.com/team/tool|") fail("repoList: a typed URL was not offered");
    await p.evaluate(() => { document.getElementById("l-nw").hidden = true; });
    // the room control decides the list and where a clone lands
    await p.evaluate(() => { document.getElementById("l-room").value = "w2"; });
    await p.click("#l-nw-btn");
    await p.waitForFunction(() => [...document.querySelectorAll("#l-nw-list .pvrepo .nm")].some(e => e.textContent === "github/o/r"), null, { timeout: slow(5000) })
      .catch(() => fail("repoList: the room control did not change the list"));
    if (!listed.includes("w2")) fail("repoList: w2's checkouts were never asked for: " + JSON.stringify(listed));
    await p.evaluate(() => { document.getElementById("l-room").value = ""; document.getElementById("l-room").dispatchEvent(new Event("change", { bubbles: true })); });
    await p.waitForFunction(() => [...document.querySelectorAll("#l-nw-list .pvrepo .nm")].some(e => e.textContent === "scratch"), null, { timeout: slow(5000) })
      .catch(() => fail("repoList: changing the room control did not repaint an open list"));
    await p.evaluate(() => { document.getElementById("l-room").value = "w2"; document.getElementById("l-room").dispatchEvent(new Event("change", { bubbles: true })); });
    await p.waitForFunction(() => [...document.querySelectorAll("#l-nw-list .pvrepo .nm")].some(e => e.textContent === "github/acme/widget"), null, { timeout: slow(5000) });
    await p.locator("#l-nw-list .pvrepo", { hasText: "widget" }).click();
    await p.waitForFunction(() => document.getElementById("l-cwd").value === "/work/git/github/acme/widget" && document.getElementById("l-nw").hidden, null, { timeout: slow(5000) });
    const last = cloned[cloned.length - 1];
    if (last.room !== "w2" || last.body.repo !== "github/acme/widget") fail("repoList: the clone did not go to the room the dialog names " + JSON.stringify(last));
    await p.evaluate(() => { document.getElementById("l-room").value = ""; document.getElementById("l-room-field").hidden = true; });

    // the last answer paints on the next open before the network has answered
    holdList = 1500;
    await p.evaluate(async () => { await openLaunch(null, "", "/work/here", null, null); });
    const t0 = Date.now();
    await p.click("#l-nw-btn");
    await p.waitForFunction(() => document.querySelectorAll("#l-nw-list .pvrepo").length >= 3, null, { timeout: slow(1200) })
      .catch(() => fail("repoList: a second open waited on the network instead of painting what it had"));
    // The list is held 1500ms, so painting before that is the claim. The click and the poll are the harness's round trips and
    // cost a few hundred ms on a loaded runner: the budget sits well under the hold and well over those.
    if (Date.now() - t0 > slow(1000)) fail("repoList: a second open took " + (Date.now() - t0) + "ms to paint");
    holdList = 0;

    // the directory picker's failure is a line in the picker
    await p.evaluate(async () => { await openLaunch(null, "", "", null, null); await openBrowse(); });
    s = await seen();
    if (s.ask || !s.bnote.includes("cannot browse")) fail("repoList: a browse failure was not inline " + JSON.stringify(s));
    await p.evaluate(() => document.getElementById("browse").close());

    // text selection: a drag-select in an input that ends on the backdrop keeps the dialog open and the selection
    await p.evaluate(async () => { await openLaunch(null, "", "/work/some/long/path", null, null); });
    {
      const el = p.locator("#l-cwd");
      await el.fill("alpha bravo charlie delta echo");
      const bx = await el.boundingBox();
      const y = bx.y + bx.height / 2;
      const selOf = () => p.evaluate(() => { const e = document.getElementById("l-cwd"); return [e.selectionStart, e.selectionEnd]; });
      await p.mouse.move(bx.x + 8, y); await p.mouse.down(); await p.mouse.move(bx.x + 120, y, { steps: 6 }); await p.mouse.up();
      const inside = await selOf();
      if (inside[1] - inside[0] < 3) fail("selection: a drag inside the input selected nothing " + inside);
      await p.evaluate(() => { const e = document.getElementById("l-cwd"); e.setSelectionRange(0, 0); });
      await p.mouse.move(bx.x + 60, y); await p.mouse.down(); await p.mouse.move(2, 2, { steps: 12 }); await p.mouse.up();
      const out = await selOf();
      const st = await p.evaluate(() => ({ open: document.getElementById("launch").open, focus: document.activeElement.id }));
      if (!st.open) fail("selection: a drag ending on the backdrop closed the dialog");
      if (out[0] !== 0 || out[1] < 3) fail("selection: a drag ending on the backdrop lost the selection " + out);
      await p.mouse.dblclick(bx.x + 30, y);
      const word = await selOf();
      if (word[1] - word[0] < 3) fail("selection: a double-click did not select a word " + word);
      await p.mouse.click(bx.x + 8, y);
      await p.keyboard.down("Shift"); await p.mouse.click(bx.x + 100, y); await p.keyboard.up("Shift");
      const shift = await selOf();
      if (shift[1] - shift[0] < 3) fail("selection: shift-click did not extend " + shift);
      const lab = p.locator("#launch .dlg-sec-h").first();
      const lb = await lab.boundingBox();
      await p.mouse.move(lb.x + 2, lb.y + 6); await p.mouse.down(); await p.mouse.move(lb.x + 100, lb.y + 6, { steps: 6 }); await p.mouse.up();
      if (!(await p.evaluate(() => String(getSelection()))).length) fail("selection: label text could not be selected");
      if (!(await p.evaluate(() => document.getElementById("launch").open))) fail("selection: selecting label text closed the dialog");
    }

    // start new work: a refusal is a line in the dialog with the form still filled in, then the call
    await openList();
    await p.selectOption("#l-nw-repo", "github.com/openziti/ziti");
    await p.fill("#l-nw-name", "some.work");
    await p.fill("#l-nw-from", "release");
    refuse = "no such ref: release";
    await p.click("#l-nw-go");
    await p.waitForFunction(() => document.getElementById("l-nw-note").textContent.includes("no such ref"), null, { timeout: slow(5000) })
      .catch(() => fail("newWork: a refusal was not said in the dialog"));
    s = await seen();
    if (!s.launch || s.ask || await p.inputValue("#l-nw-name") !== "some.work") fail("newWork: a refusal closed the dialog or lost the form " + JSON.stringify(s));
    refuse = "";
    await p.click("#l-nw-go");
    await p.waitForFunction(() => !document.getElementById("launch").open, null, { timeout: slow(5000) }).catch(() => fail("newWork: the dialog stayed open"));
    const b = asked[asked.length - 1] || {};
    if (asked.length !== 2 || b.repo !== "github.com/openziti/ziti" || b.name !== "some.work" || b.from !== "release") fail("newWork: the call was " + JSON.stringify(asked));
    if (providersAsked) fail("repoList: providers were asked for " + providersAsked + " times over the whole dialog");
    if (errors.length) fail("repoList: page errors " + errors.join(" | "));
  } finally {
    mock.hubMode = wasHub;
    await ctx.close();
  }
  if (!bad) console.log("newWorkDialog ok");
}

// A board link clicked outside the browser reaches an installed app window through launchQueue, and is routed by the same
// openAtriumLink a link printed in a terminal uses. No launchQueue means nothing is registered.
async function launchLinkSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", e => errors.push(String(e && e.message || e)));
  try {
    await p.addInitScript(() => {
      window.__consumer = null;
      Object.defineProperty(window, "launchQueue", { configurable: true, value: { setConsumer: fn => { window.__consumer = fn; } } });
    });
    await p.goto(base + "/", { waitUntil: "load" });
    await p.waitForFunction(() => typeof window.__consumer === "function", null, { timeout: slow(5000) }).catch(() => {});
    if (!(await p.evaluate(() => typeof window.__consumer === "function"))) { fail("launchLink: the board registered no launchQueue consumer."); return; }
    await p.evaluate(() => { window.__lands = []; window.landOnAlert = (...a) => { window.__lands.push(a); }; });
    await p.evaluate(u => window.__consumer({ targetURL: u }), base + "/#term=s1");
    await p.waitForFunction(() => window.__lands.length > 0, null, { timeout: slow(5000) }).catch(() => {});
    let lands = await p.evaluate(() => window.__lands);
    if (lands.length !== 1 || lands[0][0] !== "s1") fail("launchLink: a #term= link landed " + JSON.stringify(lands));
    await p.evaluate(() => window.__consumer({ targetURL: "https://example.com/#term=s2" }));
    await p.evaluate(() => window.__consumer({}));
    lands = await p.evaluate(() => window.__lands);
    if (lands.length !== 1) fail("launchLink: a foreign or empty launch landed " + JSON.stringify(lands));
    // A room's walk link clicked in that card's terminal on the hub board opens the walk here, not a tab on the room. Another card's is this board's too, so it never opens a tab.
    const walked = await p.evaluate(() => {
      const got = { walks: [], tabs: [] };
      window.walkDirOpen = d => got.walks.push(d);
      window.openLinkReused = u => got.tabs.push(u);
      termTask = { id: "room-g~c1" };
      openTermURL({ preventDefault() {} }, "http://127.0.0.1:1/#card=c1&walk=/w/x");
      openTermURL({ preventDefault() {} }, "http://127.0.0.1:1/#card=c2&walk=/w/y");
      termTask = null;
      return got;
    });
    if (walked.walks.join() !== "/w/x" || walked.tabs.length !== 0) fail("launchLink: walk links " + JSON.stringify(walked));
    // A loopback link to this board opens on this origin, atrium.ziti opens where it says, a board hash navigates in place.
    const rew = await p.evaluate(() => {
      const got = { tabs: [] };
      window.openLinkReused = u => got.tabs.push(u);
      const port = location.port;
      const go = u => openTermURL({ preventDefault() {} }, u);
      go("http://localhost:" + port + "/room/r1/c1/files/a.html?x=1#h");
      go("http://atrium.ziti/room/r1/c1/files/b.html");
      go("http://atrium.ziti:" + port + "/room/r1/c1/files/c.html");
      go("https://example.com/room/r1/c1/files/d.html");
      go("http://localhost:" + port + "/#view=cards");
      got.hash = location.hash;
      return got;
    });
    const o = base;
    const want = [o + "/room/r1/c1/files/a.html?x=1#h", "http://atrium.ziti/room/r1/c1/files/b.html",
      "http://atrium.ziti:" + new URL(o).port + "/room/r1/c1/files/c.html", "https://example.com/room/r1/c1/files/d.html"];
    if (rew.tabs.join() !== want.join()) fail("launchLink: rewrite " + JSON.stringify(rew.tabs));
    if (rew.hash !== "#view=cards") fail("launchLink: hash link did not navigate in place: " + rew.hash);
    const man = await p.evaluate(() => document.querySelector('link[rel="manifest"]') && document.querySelector('link[rel="manifest"]').getAttribute("href"));
    if (man !== "/manifest.webmanifest") fail("launchLink: the board links manifest " + man);
    // no launchQueue: boots clean and registers nothing
    const ctx2 = await browser.newContext();
    const q = await ctx2.newPage();
    const e2 = [];
    q.on("pageerror", e => e2.push(String(e && e.message || e)));
    const streamed = q.waitForRequest(r => new URL(r.url()).pathname.startsWith("/v1/events"), { timeout: slow(15000) }).catch(() => {});
    await q.goto(base + "/", { waitUntil: "load" });
    await streamed;
    await frames(q, 2);
    if (e2.length) fail("launchLink: without launchQueue the board threw " + e2.join(" | "));
    await ctx2.close();
  } finally { await ctx.close(); }
  if (errors.length) fail("launchLink: threw " + errors.join(" | "));
  if (!bad) console.log("launchLink ok");
}

// A repo link in the launch dialog. Every form a person copies reduces to host/org/repo through one parser
// (parseRepoText, js/repolink.js). Pasted into the working directory box it moves to the repo panel. Typed in the
// filter it selects the repo, or says it will be fetched. `start new work` waits until the box matches, and an empty
// name is made. LAUNCHURL_SHOTS=<dir> writes the dialog, named by LAUNCHURL_TAG.
async function launchRepoUrlsSection(browser, base) {
  const wasHub = mock.hubMode;
  mock.hubMode = true;
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 1000 } });
  const calls = [];
  const ryan = "https://github.com/dovholuknf/dotfiles/tree/main/claude/skills/slop-review";
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    await p.route(/\/v1\/checkouts(\?|$)/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ checkouts: [
      { repo: "netfoundry", slug: "bitbucket.org/netfoundry/netfoundry", path: "/work/nf", branch: "main", linked: false, root: "/work/nf", last: "2026-10-14T10:00:00Z" }] }) }));
    await p.route(/\/_hub\/git\/repos$/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ repos: [
      { host: "github.com", owner: "acme", repo: "widget", url: "u", path: "/p", main: { sha: "", at: null }, branches: [] }] }) }));
    await p.route(/\/_hub\/git\/init$/, r => { calls.push(["init", JSON.parse(r.request().postData() || "{}").url]); r.fulfill({ status: 200, contentType: "application/json", body: "{}" }); });
    await p.route(/\/v1\/new(\?|$)/, r => {
      const b = JSON.parse(r.request().postData() || "{}");
      calls.push([b.prepare ? "prepare" : "new", b.repo, b.name || "", b.from || ""]);
      r.fulfill({ status: 201, contentType: "application/json", body: JSON.stringify({ card: "nw1", worktree: "/wt/x", created: true }) });
    });
    await p.route(/\/v1\/tasks\/nw1(\?|$)/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ id: "nw1", title: "x", status: "running" }) }));
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    // LAUNCHURL_TAG=before runs against the old scripts (no parser): only the picture is taken, of the same steps.
    if (process.env.LAUNCHURL_TAG === "before") {
      await p.waitForFunction(() => typeof openLaunch === "function" && hubIsHub, null, { timeout: slow(15000) });
      await p.evaluate(async () => { await openLaunch(null, "", "", null, null); });
      await p.fill("#l-cwd", ryan);
      await p.click("#l-nw-btn");
      await p.waitForFunction(() => document.querySelectorAll("#l-nw-list .pvrepo").length, null, { timeout: slow(5000) });
      await p.fill("#l-nw-filter", ryan);
      await p.locator("dialog#launch").screenshot({ path: process.env.LAUNCHURL_SHOTS + "/launch-before.png" });
      return;
    }
    await p.waitForFunction(() => typeof parseRepoText === "function" && typeof openLaunch === "function" && hubIsHub, null, { timeout: slow(15000) });

    // one case per form: [text, strict, slug, branch]
    const forms = [
      ["https://github.com/o/r", true, "github.com/o/r", ""],
      ["https://github.com/o/r.git", true, "github.com/o/r", ""],
      ["https://github.com/o/r/", true, "github.com/o/r", ""],
      [ryan, true, "github.com/dovholuknf/dotfiles", "main"],
      ["https://github.com/o/r/blob/dev/a/b.go", true, "github.com/o/r", "dev"],
      ["https://github.com/o/r/pull/12", true, "github.com/o/r", ""],
      ["https://github.com/o/r/issues", true, "github.com/o/r", ""],
      ["git@github.com:o/r.git", true, "github.com/o/r", ""],
      ["git@github.com:o/r", true, "github.com/o/r", ""],
      ["ssh://git@github.com/o/r.git", true, "github.com/o/r", ""],
      ["ssh://git@bitbucket.org:7999/o/r.git", true, "bitbucket.org/o/r", ""],
      ["https://bitbucket.org/o/r/src/feature/x/", true, "bitbucket.org/o/r", "feature"],
      ["https://bitbucket.org/o/r/pull-requests/3", true, "bitbucket.org/o/r", ""],
      ["https://gitlab.com/g/s/r/-/tree/dev/docs", true, "gitlab.com/g/s/r", "dev"],
      ["https://gitlab.com/g/s/r.git", true, "gitlab.com/g/s/r", ""],
      ["https://gitlab.com/g/r/-/merge_requests/4", true, "gitlab.com/g/r", ""],
      ["github.com/o/r", false, "github.com/o/r", ""],
      ["github/o/r", false, "github.com/o/r", ""],
    ];
    const got = await p.evaluate(fs => fs.map(f => { const t = parseRepoText(f[0], f[1]); return t ? [t.slug, t.branch] : null; }), forms);
    forms.forEach((f, i) => { if (!got[i] || got[i][0] !== f[2] || got[i][1] !== f[3]) fail("launchRepoUrls: " + f[0] + " read as " + JSON.stringify(got[i])); });
    const nots = await p.evaluate(() => ["/work/o/r", "C:\\work\\o\\r", "github.com/o", "o/r/x", "just text", ""].map(x => !!parseRepoText(x, true) || !!parseRepoText(x, false)));
    if (nots.some(Boolean)) fail("launchRepoUrls: a path or plain text was read as a repo " + JSON.stringify(nots));

    const seen = () => p.evaluate(() => ({ cwd: document.getElementById("l-cwd").value, panel: !document.getElementById("l-nw").hidden,
      filter: document.getElementById("l-nw-filter").value, repo: document.getElementById("l-nw-repo").value,
      repoText: document.getElementById("l-nw-repo").selectedOptions[0].textContent, from: document.getElementById("l-nw-from").value,
      go: document.getElementById("l-nw-go").disabled, rows: [...document.querySelectorAll("#l-nw-list .nm")].map(e => e.textContent) }));
    await p.evaluate(async () => { await openLaunch(null, "", "", null, null); });
    // the URL pasted into the working directory box moves to the repo panel, which shows the repo it names
    await p.fill("#l-cwd", ryan);
    await p.waitForFunction(() => document.getElementById("l-nw-repo").selectedOptions[0] && document.getElementById("l-nw-repo").value === "github.com/dovholuknf/dotfiles", null, { timeout: slow(5000) })
      .catch(() => fail("launchRepoUrls: the directory box paste did not select the repo"));
    let s = await seen();
    if (s.cwd !== "" || !s.panel || s.filter !== ryan || !s.repoText.includes("will be fetched") || s.from !== "main" || s.go) fail("launchRepoUrls: after the paste " + JSON.stringify(s));
    if (process.env.LAUNCHURL_SHOTS) await p.locator("dialog#launch").screenshot({ path: process.env.LAUNCHURL_SHOTS + "/launch-" + (process.env.LAUNCHURL_TAG || "after") + ".png" });
    // a repo already held is selected, not shown as a fetch, and a hand-changed box turns start off
    await p.fill("#l-nw-filter", "git@bitbucket.org:netfoundry/netfoundry.git");
    s = await seen();
    if (s.repo !== "bitbucket.org/netfoundry/netfoundry" || s.repoText.includes("fetched") || s.go) fail("launchRepoUrls: a held repo was not selected " + JSON.stringify(s));
    await p.selectOption("#l-nw-repo", "github.com/acme/widget");
    if (!(await seen()).go) fail("launchRepoUrls: start new work stayed on with a box that is not what was typed");
    await p.selectOption("#l-nw-repo", "bitbucket.org/netfoundry/netfoundry");
    if ((await seen()).go) fail("launchRepoUrls: start new work stayed off with a box that matches");
    // start, with no name typed: the hub fetches, the room prepares, then the work starts on the branch the link named
    await p.fill("#l-nw-filter", ryan);
    calls.length = 0;
    await p.click("#l-nw-go");
    await p.waitForFunction(() => !document.getElementById("launch").open, null, { timeout: slow(5000) }).catch(() => fail("launchRepoUrls: start did not finish " + JSON.stringify(calls)));
    const want = ["init", "prepare", "new"];
    if (calls.map(c => c[0]).join() !== want.join() || calls[0][1] !== "https://github.com/dovholuknf/dotfiles" || calls[2][1] !== "github.com/dovholuknf/dotfiles" ||
        !/^claude\/work-\d{6}-\d{4}$/.test(calls[2][2]) || calls[2][3] !== "main") fail("launchRepoUrls: the calls were " + JSON.stringify(calls));
    if (errors.length) fail("launchRepoUrls: page errors " + errors.join(" | "));
  } finally {
    mock.hubMode = wasHub;
    await ctx.close();
  }
  if (!bad) console.log("launchRepoUrls ok");
}

// The new agent dialog (js/newagent.js): a repo picked from the list names the card and its branch, a branch that
// exists is asked about, one another worktree holds is moved off, groups go as tags and are remembered, Enter launches
// and ctrl+Enter starts a throwaway, an empty name refuses, a setup saved as default is the next open's, a pull request
// link goes to the open verb and its card takes the groups after, and the card preview's star pins the card it makes.
// NEWAGENT_SHOTS=<dir> writes the dialog.
async function launchNewAgentSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const launches = [], opens = [], patches = [], pins = [];
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    const json = (r, body) => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) });
    await p.route(/\/v1\/checkouts(\?|$)/, r => json(r, { checkouts: [{ slug: "github/openziti/mcp-gateway", path: "/src/mcp-gateway", repo: "mcp-gateway" }] }));
    await p.route(/\/v1\/branches\/check\?/, r => {
      const b = new URL(r.request().url()).searchParams.get("branch");
      if (b === "claude/allowlist") return json(r, { branch: b, exists: true, ahead: 3, last: new Date(Date.now() - 2 * 86400e3).toISOString(), free: "claude/allowlist-2" });
      if (b === "claude/held") return json(r, { branch: b, exists: true, held_at: "/cards/held-abc123/work", free: "claude/held-2" });
      return json(r, { branch: b, free: b });
    });
    await p.route(/\/v1\/launch(\?|$)/, r => { launches.push(JSON.parse(r.request().postData() || "{}")); return json(r, { id: "t1", status: "running" }); });
    await p.route(/\/v1\/recognise(\?|$)/, r => json(r, { title: "openziti/tlsuv#394 win32crypto", recogniser: "github pr" }));
    await p.route(/\/v1\/open(\?|$)/, r => { opens.push(JSON.parse(r.request().postData() || "{}")); return json(r, { card: "t2", created: true }); });
    await p.route(/\/v1\/tasks\/t2$/, r => {
      if (r.request().method() === "PATCH") { patches.push(JSON.parse(r.request().postData() || "{}")); return json(r, {}); }
      return json(r, { id: "t2", tags: ["pull-request"], status: "running" });
    });
    await p.route(/\/v1\/tasks\/t1$/, r => {
      if (r.request().method() === "PATCH") { pins.push(JSON.parse(r.request().postData() || "{}")); return json(r, {}); }
      return json(r, { id: "t1", status: "running" });
    });
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openNewAgent === "function" && typeof launchableHarnesses === "function");
    await p.evaluate(() => { localStorage.removeItem("atrium.newagent.how"); localStorage.removeItem("atrium.newagent.groups"); });
    const closed = what => p.waitForFunction(() => !document.getElementById("na").open, null, { timeout: slow(5000) })
      .catch(() => fail("launchNewAgent: the dialog stayed open after " + what + ": " + JSON.stringify(launches)));
    const seen = () => p.evaluate(() => ({ title: document.getElementById("na-title").value, branch: document.getElementById("na-branch").value,
      conf: document.getElementById("na-conf").textContent, sum: document.getElementById("na-sum").textContent }));

    await p.evaluate(() => openNewAgent(false));
    await p.fill("#na-repo", "mcp");
    await p.waitForSelector("#na-repo-list .cb-opt");
    await p.press("#na-repo", "Enter");
    let s = await seen();
    if (s.title !== "" || s.branch !== "claude/work") fail("launchNewAgent: a picked repo " + JSON.stringify(s));
    if (await p.evaluate(() => document.activeElement.id) !== "na-title") fail("launchNewAgent: a picked repo did not focus NAME");
    await p.fill("#na-title", "allowlist");
    await p.waitForFunction(() => document.getElementById("na-conf").textContent.includes("already exists"), null, { timeout: slow(3000) })
      .catch(() => fail("launchNewAgent: no word on a branch that exists"));
    if ((await seen()).branch !== "claude/allowlist-2") fail("launchNewAgent: a branch that exists was not moved off by default " + JSON.stringify(await seen()));
    if (process.env.NEWAGENT_SHOTS) await p.locator("dialog#na").screenshot({ path: process.env.NEWAGENT_SHOTS + "/newagent-branch.png" });
    await p.click('#na-conf button[data-v="reuse"]');
    if ((await seen()).branch !== "claude/allowlist") fail("launchNewAgent: continue on it " + JSON.stringify(await seen()));
    await p.click("#na-groups .gp-field");
    await p.fill("#na-groups input.gp-q", "Research");
    if ((await p.locator("#na-groups .gp-list").textContent()).includes("makes one")) fail("launchNewAgent: the group list still says + makes one");
    if (await p.locator("#na-groups .gp-add").count()) fail("launchNewAgent: the + beside the groups is still there");
    await p.press("#na-groups input.gp-q", "Enter");
    if (JSON.stringify(await p.locator("#na-groups .gp-field .chip").allTextContents()) !== '["research"]')
      fail("launchNewAgent: Enter in the group filter did not make and pick the group " + JSON.stringify(await p.locator("#na-groups .gp-field .chip").allTextContents()));
    await p.keyboard.press("Escape");
    await p.fill("#na-what", "the per-identity allowlist");
    const pv = () => p.evaluate(() => ({ name: document.querySelector("#na-preview .tname").textContent, where: document.querySelector("#na-preview .tpath").textContent.replace(/\u200e/g, ""),
      star: document.getElementById("na-pin").textContent, mark: !!document.querySelector("#na-preview .rmark svg"),
      chips: [...document.querySelectorAll("#na-preview .chips .chip")].map(c => c.textContent) }));
    let v = await pv();
    if (v.name !== "allowlist" || v.where !== "openziti/mcp-gateway:claude/allowlist" || v.star !== "☆" || !v.mark || !v.chips.includes("research") || v.chips.includes("starting"))
      fail("launchNewAgent: the card preview " + JSON.stringify(v));
    await p.click("#na-pin");
    if ((await pv()).star !== "★") fail("launchNewAgent: the preview's star did not pin");
    if (process.env.NEWAGENT_SHOTS) await p.locator("dialog#na").screenshot({ path: process.env.NEWAGENT_SHOTS + "/newagent-preview.png" });
    await p.press("#na-what", "Enter");
    await closed("Enter");
    if (JSON.stringify(pins) !== '[{"pinned":true}]') fail("launchNewAgent: a pinned preview did not pin the card " + JSON.stringify(pins));
    let b = launches[0] || {};
    if (b.repo !== "github.com/openziti/mcp-gateway" || b.branch !== "claude/allowlist" || b.title !== "allowlist" ||
        JSON.stringify(b.tags) !== '["research"]' || b.prompt !== "the per-identity allowlist" || b.throwaway || b.cwd !== "")
      fail("launchNewAgent: the repo launch sent " + JSON.stringify(b));

    await p.evaluate(() => openNewAgent(false, "openziti/mcp-gateway"));
    if (!(await p.locator("#na-groups .chip").allTextContents()).includes("research")) fail("launchNewAgent: the groups were not remembered");
    await p.fill("#na-title", "held");
    await p.waitForFunction(() => document.getElementById("na-conf").textContent.includes("checked out"), null, { timeout: slow(3000) })
      .catch(() => fail("launchNewAgent: no word on a held branch"));
    await p.click("#na-go");
    await closed("launch");
    if ((launches[1] || {}).branch !== "claude/held-2") fail("launchNewAgent: a held branch was launched on " + JSON.stringify(launches[1]));

    await p.evaluate(() => openNewAgent(false));
    await p.click("#na-go");
    if (launches.length !== 2 || !(await p.locator("#na-title.missing").count())) fail("launchNewAgent: an empty name launched or was not marked");
    await p.fill("#na-what", "look around");
    await p.press("#na-what", "Control+Enter");
    await closed("ctrl+Enter");
    b = launches[2] || {};
    if (b.throwaway !== true || b.cwd !== "" || b.title !== "look around" || b.repo || b.tags) fail("launchNewAgent: the throwaway sent " + JSON.stringify(b));
    await p.evaluate(() => openNewAgent(true));
    if (await p.locator("#na-repo").isVisible()) fail("launchNewAgent: a quick throwaway asked for a repo");
    await p.click("#na-go");
    await closed("start throwaway");
    if ((launches[3] || {}).throwaway !== true) fail("launchNewAgent: the throwaway button sent " + JSON.stringify(launches[3]));

    await p.evaluate(() => openNewAgent(false, "openziti/mcp-gateway"));
    await p.click("#na-change");
    await p.click('#na-how .seg[data-k="setup"] button[data-v="lean"]');
    if (!(await seen()).sum.includes("changed")) fail("launchNewAgent: a changed setup did not say so " + JSON.stringify(await seen()));
    await p.click("#na-save");
    await p.click("#na-x");
    await p.evaluate(() => openNewAgent(false, "openziti/mcp-gateway"));
    s = await seen();
    if (!s.sum.includes("lean") || s.sum.includes("changed")) fail("launchNewAgent: the saved default was not the next open's " + JSON.stringify(s));
    await p.fill("#na-title", "lean");
    await p.click("#na-go");
    await closed("a lean launch");
    if ((launches[4] || {}).lean !== true) fail("launchNewAgent: the saved setup was not sent " + JSON.stringify(launches[4]));

    await p.evaluate(() => openNewAgent(false));
    await p.fill("#na-repo", "https://github.com/openziti/tlsuv/pull/394");
    await p.waitForFunction(() => document.getElementById("na-title").value.includes("win32crypto"), null, { timeout: slow(3000) })
      .catch(() => fail("launchNewAgent: the pull request was not named from what was read"));
    await p.click("#na-go");
    await closed("a pull request");
    if (opens.length !== 1 || opens[0].url !== "https://github.com/openziti/tlsuv/pull/394" || opens[0].title !== "openziti/tlsuv#394 win32crypto")
      fail("launchNewAgent: the open sent " + JSON.stringify(opens));
    if (launches.length !== 5) fail("launchNewAgent: a pull request also launched " + JSON.stringify(launches[5]));
    if (!patches.length || JSON.stringify(patches[0].tags) !== '["pull-request","research"]') fail("launchNewAgent: the card's groups " + JSON.stringify(patches));
    if (errors.length) fail("launchNewAgent: page errors " + errors.join(" | "));
  } finally {
    await ctx.close();
  }
  if (!bad) console.log("launchNewAgent ok");
}

// Groups and homes from the new agent dialog: "no repo" launches a home card, a group made in the dialog is on the card
// and drawn in a custom-grouped Terminals at once, a card with no repo duplicates as a new home with its settings, and
// "delete group..." untags the group's cards or closes them. NEWAGENT_GROUP_SHOTS=<dir> writes the pictures.
async function launchNewAgentGroupsSection(browser, base) {
  const tag = "launchNewAgentGroups: ";
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const launches = [], patches = [], closes = [];
  const was = mock.tasksMode;
  mock.tasksMode = "filed";
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    const json = (r, body, status) => r.fulfill({ status: status || 200, contentType: "application/json", body: JSON.stringify(body) });
    await p.addInitScript(() => {
      localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true }));
      localStorage.setItem("atrium.grouping", JSON.stringify({ on: true, mode: "custom", groups: ["active"] }));
      localStorage.removeItem("atrium.newagent.groups");
    });
    await p.route(/\/v1\/checkouts(\?|$)/, r => json(r, { checkouts: [{ slug: "github/openziti/mcp-gateway", path: "/src/mcp-gateway", repo: "mcp-gateway" }] }));
    await p.route(/\/v1\/launch(\?|$)/, r => {
      const b = JSON.parse(r.request().postData() || "{}");
      launches.push(b);
      return json(r, { id: "new" + launches.length, status: "running", tags: b.tags || [] });
    });
    await p.route(/\/v1\/tasks\/home1\/clone$/, r => json(r, { error: "cannot clone /cards/home1/work is not a git checkout with a commit" }, 400));
    await p.route(/\/v1\/tasks\/wt1\/clone$/, r => json(r, { repo: "/src/mcp-gateway", head: "abc123", dirty: [], brief: "" }));
    await p.route(/\/v1\/tasks\/filed1\/close$/, r => {
      if (r.request().method() === "GET") return json(r, { items: [], asks: [], kept: [], warnings: [] });
      closes.push(JSON.parse(r.request().postData() || "{}"));
      return json(r, { closed: true, items: [] });
    });
    await p.route(/\/v1\/tasks\/filed1$/, r => {
      if (r.request().method() === "PATCH") { patches.push(JSON.parse(r.request().postData() || "{}")); return json(r, {}); }
      return r.fallback();
    });
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openNewAgent === "function" && typeof cardList === "function" && cardList().length >= 1, null, { timeout: slow(15000) });
    const shot = async (sel, name) => { if (process.env.NEWAGENT_GROUP_SHOTS) await p.locator(sel).first().screenshot({ path: process.env.NEWAGENT_GROUP_SHOTS + "/" + name + ".png" }); };
    const closed = what => p.waitForFunction(() => !document.getElementById("na").open, null, { timeout: slow(5000) })
      .catch(() => fail(tag + "the dialog stayed open after " + what));

    // "none" matches no repo, and "no repo" is still there to pick: it launches a home card.
    await p.evaluate(() => openNewAgent(false));
    if (!(await p.locator("#na-repo-list").isHidden())) fail(tag + "opening the dialog opened the repo list");
    if (await p.getAttribute("#na-repo", "placeholder") !== "none") fail(tag + "the empty repo field does not read none");
    await p.fill("#na-repo", "none");
    await p.waitForSelector("#na-repo-list .cb-opt.none");
    const list = await p.locator("#na-repo-list").textContent();
    if (!list.includes("no matches. paste a full repo link works")) fail(tag + "the empty repo list says " + JSON.stringify(list));
    await shot("dialog#na", "repo-none-list");
    await p.press("#na-repo", "Enter");
    if (await p.inputValue("#na-repo") !== "") fail(tag + "no repo left the field at " + JSON.stringify(await p.inputValue("#na-repo")));
    await p.fill("#na-title", "ryan");
    await p.click("#na-groups .gp-field");
    await p.fill("#na-groups input.gp-q", "ryan");
    await shot("dialog#na", "group-typed");
    await p.press("#na-groups input.gp-q", "Enter");
    await p.keyboard.press("Escape");
    await shot("dialog#na", "group-picked");
    await p.click("#na-go");
    await closed("a home launch");
    let b = launches[0] || {};
    if (b.home !== true || b.repo || b.title !== "ryan" || JSON.stringify(b.tags) !== '["ryan"]') fail(tag + "the home launch sent " + JSON.stringify(b));

    // The group made in the dialog is one of the Terminals' groups, so its heading is drawn now and not on a later poll.
    await p.evaluate(() => switchView("terms"));
    await p.waitForFunction(() => [...document.querySelectorAll("#term-list .tgroup .tgname")].some(e => e.textContent.trim() === "ryan"),
      null, { timeout: slow(5000) }).catch(() => fail(tag + "Terminals drew no ryan heading"));
    const named = await p.evaluate(() => groupingPrefs("terms").groups);
    if (JSON.stringify(named) !== '["active","ryan"]') fail(tag + "the Terminals groups are " + JSON.stringify(named));
    await shot("#term-list", "terms-ryan");

    // A card with no repo duplicates as a new home with its title, groups and runner.
    const runner = await p.evaluate(() => launchableHarnesses("").find(h => hookTargetFor(h) === "claude").id);
    await p.evaluate(r => openCloneCard("home1", { id: "home1", title: "ryan", tags: ["ryan", "atrium:lean"], runner: r, worktree: "/cards/home1/work" }), runner);
    await p.waitForFunction(() => document.getElementById("na").open, null, { timeout: slow(5000) })
      .catch(() => fail(tag + "duplicating a card with no repo did not open the dialog"));
    if (await p.textContent("#na-h") !== "duplicate agent") fail(tag + "the duplicate dialog is headed " + await p.textContent("#na-h"));
    await p.click("#na-go");
    await closed("a home duplicate");
    b = launches[1] || {};
    if (b.home !== true || b.repo || b.title !== "ryan" || JSON.stringify(b.tags) !== '["ryan"]' || b.harness !== runner || b.lean !== true)
      fail(tag + "the home duplicate sent " + JSON.stringify(b));

    // A duplicate's branch follows the name typed for it, as a fresh launch's does.
    await p.evaluate(r => openCloneCard("wt1", { id: "wt1", title: "csharp-gaps", branch: "claude/csharp-gaps", repo: "/src/mcp-gateway",
      tags: [], runner: r, worktree: "/cards/wt1/work" }), runner);
    await p.waitForFunction(() => document.getElementById("na").open, null, { timeout: slow(5000) })
      .catch(() => fail(tag + "duplicating a card with a repo did not open the dialog"));
    await p.fill("#na-title", "csharp-ci");
    await p.click("#na-go");
    await closed("a worktree duplicate");
    b = launches[2] || {};
    if (b.title !== "csharp-ci" || b.branch !== "claude/csharp-ci" || b.clone_of !== "wt1")
      fail(tag + "the worktree duplicate sent " + JSON.stringify({ title: b.title, branch: b.branch, clone_of: b.clone_of }));

    // Delete a group, untagging its cards: the default.
    await p.evaluate(() => switchView("terms"));
    const del = async () => {
      await p.locator("#term-list .tgroup", { hasText: "active" }).first().click({ button: "right" });
      await p.locator("#cardmenu button", { hasText: "delete group" }).click();
      await p.waitForFunction(() => document.getElementById("ask").open, null, { timeout: slow(5000) });
    };
    await del();
    const ask = await p.evaluate(() => ({ title: document.getElementById("ask-title").textContent, kicker: document.querySelector("#ask .dlg-eyebrow").hidden,
      picked: (document.querySelector('input[name="ask-delgroup"]:checked') || {}).value,
      btns: [...document.querySelectorAll("#ask-actions button")].map(x => x.textContent).join() }));
    if (ask.title !== "Delete active?" || !ask.kicker || ask.picked !== "untag" || ask.btns !== "cancel,delete") fail(tag + "the delete dialog " + JSON.stringify(ask));
    await shot("dialog#ask", "delete-group");
    await p.locator("#ask-actions button", { hasText: "delete" }).click();
    await p.waitForFunction(() => !groupingPrefs("terms").groups.includes("active"), null, { timeout: slow(5000) })
      .catch(() => fail(tag + "the deleted group is still a group"));
    if (patches.length !== 1 || (patches[0].tags || []).includes("active") || closes.length) fail(tag + "untag wrote " + JSON.stringify({ patches, closes }));

    // Delete a group, closing its cards.
    await p.evaluate(() => setGrouping({ groups: ["active", "ryan"] }, "terms"));
    await p.waitForFunction(() => [...document.querySelectorAll("#term-list .tgroup .tgname")].some(e => e.textContent.trim() === "active"), null, { timeout: slow(5000) });
    await del();
    await p.check('input[name="ask-delgroup"][value="close"]');
    await p.locator("#ask-actions button", { hasText: "delete" }).click();
    await p.waitForFunction(() => !groupingPrefs("terms").groups.includes("active"), null, { timeout: slow(5000) })
      .catch(() => fail(tag + "the deleted group is still a group after a close"));
    if (closes.length !== 1 || closes[0].confirm !== true || patches.length !== 1) fail(tag + "close wrote " + JSON.stringify({ patches, closes }));
    if (await p.evaluate(() => document.getElementById("ask").open)) fail(tag + "closing the group's cards asked the stop question again");
    if (errors.length) fail(tag + "page errors " + errors.join(" | "));
  } finally {
    mock.tasksMode = was;
    await ctx.close();
  }
  if (!bad) console.log("launchNewAgentGroups ok");
}

// The + on a group heading in Terminals opens the new agent dialog with that group picked, and does not fold the group.
// GROUP_PLUS_SHOTS=<dir> writes the heading and the dialog.
async function launchGroupPlusSection(browser, base) {
  const tag = "launchGroupPlus: ";
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const was = mock.tasksMode;
  mock.tasksMode = "filed";
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    await p.addInitScript(() => {
      localStorage.setItem("atrium.skipconfirm", JSON.stringify({ "width-floor": true }));
      localStorage.setItem("atrium.grouping", JSON.stringify({ on: true, mode: "custom", groups: ["active"] }));
      localStorage.removeItem("atrium.newagent.groups");
    });
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof naOpenInGroup === "function" && typeof cardList === "function" && cardList().length >= 1, null, { timeout: slow(15000) });
    await p.evaluate(() => switchView("terms"));
    const plus = p.locator('#term-list .tgroup .tgadd[data-gnew="active"]');
    await plus.waitFor({ state: "visible", timeout: slow(5000) }).catch(() => fail(tag + "the active heading has no +"));
    if (process.env.GROUP_PLUS_SHOTS) await p.locator("#term-list").screenshot({ path: process.env.GROUP_PLUS_SHOTS + "/heading.png" });
    await plus.click();
    await p.waitForFunction(() => document.getElementById("na").open, null, { timeout: slow(5000) })
      .catch(() => fail(tag + "the + did not open the dialog"));
    const picked = await p.locator("#na-groups .gp-field .chip").allTextContents();
    if (JSON.stringify(picked) !== '["active"]') fail(tag + "the dialog opened with groups " + JSON.stringify(picked));
    if (process.env.GROUP_PLUS_SHOTS) await p.locator("dialog#na").screenshot({ path: process.env.GROUP_PLUS_SHOTS + "/dialog.png" });
    await p.click("#na-x");
    if (!(await p.locator('#term-list .tnest[data-group="active"]').count())) fail(tag + "pressing the + folded the group");
    const pluses = await p.locator("#term-list .tgroup .tgadd").evaluateAll(els => els.map(e => e.dataset.gnew));
    if (JSON.stringify(pluses) !== '["active"]') fail(tag + "custom mode put a + on " + JSON.stringify(pluses));
    for (const mode of ["recency", "repo", "room", "status", "runner", "prefix", "tag"]) {
      await p.evaluate(m => setGrouping({ mode: m }), mode);
      await p.waitForFunction(() => {
        const g = grouper(), drawn = new Set([...document.querySelectorAll("#term-list .tgroup .tgname")].map(n => n.textContent.trim()));
        return cardList().filter(t => !t.pinned).every(t => (g.of(t) || [""]).every(n => drawn.has(String(n || "uncategorized"))));
      }, null, { timeout: slow(5000) }).catch(() => fail(tag + mode + " drew no headings"));
      if (await p.locator("#term-list .tgroup .tgadd").count()) fail(tag + "a " + mode + " heading has a +");
    }
    if (errors.length) fail(tag + "page errors " + errors.join(" | "));
  } finally {
    mock.tasksMode = was;
    await ctx.close();
  }
  if (!bad) console.log("launchGroupPlus ok");
}

// A fresh room and a repo typed as its path. With no repos yet, a full local path is offered as itself and picked,
// nothing says it is fetched, the preview keeps the path's leading slash, and the folder placeholder is the room's OS.
async function launchNewAgentPathSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    await p.route(/\/v1\/checkouts(\?|$)/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ checkouts: [] }) }));
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openNewAgent === "function" && typeof launchableHarnesses === "function");
    await p.evaluate(() => { localStorage.removeItem("atrium.newagent.how"); openNewAgent(false); });
    await p.fill("#na-repo", "/Users/me/git/emptyrepo/");
    await p.waitForSelector("#na-repo-list .cb-opt", { timeout: slow(3000) }).catch(() => {});
    const list = await p.evaluate(() => document.getElementById("na-repo-list").textContent);
    if (/no repos yet/.test(list) || !/emptyrepo/.test(list) || !/this path/.test(list)) fail("launchNewAgentPath: a typed path is not offered: " + list);
    await p.press("#na-repo", "Enter");
    await p.fill("#na-title", "first card");
    const v = await p.evaluate(() => ({ ref: naS.ref, res: document.getElementById("na-resolved").textContent }));
    if (v.ref !== "/Users/me/git/emptyrepo" || /fetched from/.test(v.res)) fail("launchNewAgentPath: the path resolved as " + JSON.stringify(v));
    await p.click('#na-kind button[data-v="folder"]');
    await p.fill("#na-cwd", "/Users/me/git/emptyrepo");
    await p.click('#fr-run [data-v="place"]');
    const where = await p.evaluate(() => document.querySelector("#na-preview .tpath").textContent);
    if (!/^\u200e\/Users\/me\/git\/emptyrepo/.test(where) || !/\u200e$/.test(where)) fail("launchNewAgentPath: the preview path can lose its leading slash: " + JSON.stringify(where));
    const hint = os => p.evaluate(os => { hubRooms = [{ name: naRoomName(), os }]; naRender(); return document.getElementById("na-cwd").placeholder; }, os);
    const got = { darwin: await hint("darwin"), linux: await hint("linux"), windows: await hint("windows") };
    if (got.darwin !== "/Users/you/git/myproject" || got.linux !== "/home/you/git/myproject" || got.windows !== "C:/git/myproject")
      fail("launchNewAgentPath: the folder placeholder does not follow the room's OS: " + JSON.stringify(got));
    if (errors.length) fail("launchNewAgentPath: page errors " + errors.join(" | "));
  } finally {
    await ctx.close();
  }
}

// Resume on a card's dialog resumes: one press posts the launch onto the card itself, on its own room through its
// tagged id, and both dialogs end shut. Only a resume that cannot go as it is brings up the launch dialog, aimed at the
// card and saying why. A launch started from that dialog shuts the card dialog under it.
async function launchResumeFromDetailSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const bodies = [];
  let refuse = "";
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    const card = { id: "sgx~c1", runner: "claude", resume_id: "conv-1", worktree: "D:/w", status: "dead", pid: 0,
      title: "fix-fips", display_title: "fix-fips", tags: [] };
    await p.route(/\/v1\/tasks\/sgx~c1$/, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(card) }));
    await p.route(/\/v1\/launch(\?|$)/, async r => {
      bodies.push({ body: JSON.parse(r.request().postData() || "{}"), room: r.request().headers()["x-atrium-room"] || "" });
      if (refuse) { await r.fulfill({ status: 400, contentType: "application/json", body: JSON.stringify({ error: refuse }) }); return; }
      await r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ id: "sgx~c1", status: "running" }) });
    });
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openTask === "function" && typeof resumeCurrent === "function");
    await p.evaluate(() => {
      hubIsHub = true;
      hubRooms = [{ name: "sg4-control", attached: true }, { name: "sgx", attached: true }];
      localStorage.setItem("atrium.launch.room", "sg4-control");
    });
    const state = () => p.evaluate(() => ({ detail: detail.open, launch: document.getElementById("launch").open,
      reason: (document.getElementById("l-reason") || {}).hidden === false ? document.getElementById("l-reason").textContent : "",
      room: !document.getElementById("l-room-field").hidden }));
    const press = async () => {
      await p.evaluate(() => openTask("sgx~c1"));
      await p.click("#d-runner button.go");
    };

    const posted = p.waitForResponse(/\/v1\/launch(\?|$)/, { timeout: slow(3000) }).catch(() => null);
    await press();
    await posted;
    let s = await state();
    const b0 = bodies[0] || { body: {} };
    if (s.launch) fail("launchResumeFromDetail: resume opened the launch dialog " + JSON.stringify(s));
    if (s.detail) fail("launchResumeFromDetail: the card dialog stayed open after resume");
    if (bodies.length !== 1 || b0.body.task_id !== "sgx~c1" || b0.body.resume !== "conv-1")
      fail("launchResumeFromDetail: resume did not post onto the card " + JSON.stringify(bodies));
    await p.evaluate(() => { if (document.getElementById("launch").open) document.getElementById("launch").close(); });

    refuse = "D:/w is not a directory";
    await press();
    await p.waitForFunction(() => document.getElementById("launch").open, null, { timeout: slow(3000) }).catch(() => {});
    s = await state();
    if (!s.launch || !/not a directory/.test(s.reason) || s.detail || s.room)
      fail("launchResumeFromDetail: a refused resume did not ask, with the reason, onto the card " + JSON.stringify(s));
    refuse = "";
    await p.evaluate(() => doLaunch());
    await p.waitForFunction(() => !document.getElementById("launch").open, null, { timeout: slow(5000) }).catch(() => fail("launchResumeFromDetail: the launch dialog stayed open"));
    const b2 = bodies[bodies.length - 1] || { body: {} };
    if (b2.body.task_id !== "sgx~c1" || b2.room === "sg4-control")
      fail("launchResumeFromDetail: the launch dialog went to the board's room, not the card's " + JSON.stringify(b2));

    const before = bodies.length;
    await p.evaluate(() => { hubRooms = [{ name: "sg4-control", attached: true }, { name: "other", attached: true }]; });
    await press();
    await p.waitForFunction(() => document.getElementById("launch").open, null, { timeout: slow(3000) }).catch(() => {});
    s = await state();
    if (!s.launch || !/sgx is not attached/.test(s.reason) || bodies.length !== before)
      fail("launchResumeFromDetail: a detached room did not ask with the reason " + JSON.stringify(s));
    await p.evaluate(() => document.getElementById("launch").close());

    await p.evaluate(async () => { await openTask("sgx~c1"); await openLaunch("claude", "conv-1", "D:/w", "sgx~c1"); });
    s = await state();
    if (s.reason) fail("launchResumeFromDetail: the reason carried over to the next open " + JSON.stringify(s));
    await p.evaluate(() => doLaunch());
    await p.waitForFunction(() => !document.getElementById("launch").open, null, { timeout: slow(5000) }).catch(() => fail("launchResumeFromDetail: the launch dialog stayed open"));
    if ((await state()).detail) fail("launchResumeFromDetail: a launch left the card dialog open under it");
    if (errors.length) fail("launchResumeFromDetail: page errors " + errors.join(" | "));
  } finally {
    await ctx.close();
  }
}

// A dormant card's dialog. The head is the card's switcher row in its own colours with the dormant or paused chip, the
// `@alias` pill and the path chip carry the copy glyph and never the word "copy", the runner panel says what resume
// does, and the head's buttons sit above the dormant stripes.
async function detailDormantHeadSection(browser, base) {
  for (const width of [1400, 390]) {
    const ctx = await browser.newContext({ viewport: { width, height: 900 } });
    try {
      const p = await ctx.newPage();
      const errors = [];
      p.on("pageerror", e => errors.push(e.message));
      const cards = {
        "sgx~d1": { id: "sgx~d1", runner: "claude", resume_id: "conv-1", worktree: "D:/w/dormant", status: "ready", pid: 0,
          parked_at: new Date().toISOString(), alias: "mm-flow", room: "sgx", theme: "arctic-blue",
          title: "fix-fips", display_title: "Post each event once", tags: [] },
        "sgx~p1": { id: "sgx~p1", runner: "claude", resume_id: "conv-2", worktree: "D:/w/paused", status: "paused", pid: 0,
          alias: "pz", room: "sgx", title: "p", display_title: "Paused one", tags: [] },
        "sgx~l1": { id: "sgx~l1", runner: "claude", resume_id: "conv-3", worktree: "D:/w/live", status: "running", pid: 41,
          supervised: true, room: "sgx", title: "l", display_title: "Live one", tags: [] }
      };
      await p.route(/\/v1\/tasks\/sgx~[a-z0-9]+$/, r => r.fulfill({ status: 200, contentType: "application/json",
        body: JSON.stringify(cards[decodeURIComponent(r.request().url().split("/").pop())]) }));
      await p.goto(base + "/", { waitUntil: "domcontentloaded" });
      await p.waitForFunction(() => typeof openTask === "function" && typeof paintDetailHead === "function");
      const look = id => p.evaluate(async id => {
        await openTask(id);
        const row = document.getElementById("d-row"), btn = document.querySelector("#detail .d-headbtns button:last-child");
        const r = btn.getBoundingClientRect();
        const top = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
        return { row: row.className, worn: detail.classList.contains("worn"), style: detail.getAttribute("style") || "",
          chips: document.getElementById("d-chips").textContent, pills: document.getElementById("d-pills").textContent.trim(),
          glyphs: document.querySelectorAll("#d-pills .copybit svg").length,
          says: document.getElementById("d-says").hidden ? "" : document.getElementById("d-says").textContent,
          closeOnTop: !!top && (top === btn || btn.contains(top)), head: document.querySelector("#detail .dlg-head").textContent };
      }, id);
      const d = await look("sgx~d1");
      const asleep = await p.evaluate(() => flagOn("park"));
      if (!new RegExp(asleep ? "\\bdormant\\b" : "\\bpaused\\b").test(d.row) || !/dormant|paused/.test(d.chips))
        fail("detailDormantHead@" + width + ": the head does not say the card sleeps " + JSON.stringify(d));
      if (!d.worn || !/--card-0/.test(d.style)) fail("detailDormantHead@" + width + ": the dialog does not wear the card's colours " + JSON.stringify(d));
      if (!/@mm-flow/.test(d.pills) || d.glyphs !== 2) fail("detailDormantHead@" + width + ": no @alias and path pills with copy glyphs " + JSON.stringify(d));
      if (/\bcopy\b/i.test(d.head)) fail("detailDormantHead@" + width + ": the head shows the word copy " + JSON.stringify(d.head));
      if (!/[Rr]esume/.test(d.says)) fail("detailDormantHead@" + width + ": the runner panel does not say what resume does " + JSON.stringify(d));
      if (!d.closeOnTop) fail("detailDormantHead@" + width + ": the head's buttons are under the row " + JSON.stringify(d));
      const pz = await look("sgx~p1");
      if (!/\bpaused\b/.test(pz.row) || !/paused/.test(pz.chips) || !pz.says || !pz.closeOnTop)
        fail("detailDormantHead@" + width + ": a paused card does not read as paused " + JSON.stringify(pz));
      if (pz.worn) fail("detailDormantHead@" + width + ": a card with no colour kept the last card's " + JSON.stringify(pz));
      const live = await look("sgx~l1");
      if (/dormant|paused/.test(live.row + live.chips) || live.says)
        fail("detailDormantHead@" + width + ": a live card reads as asleep " + JSON.stringify(live));
      if (errors.length) fail("detailDormantHead@" + width + ": page errors " + errors.join(" | "));
    } finally {
      await ctx.close();
    }
  }
}

// First install, new agent dialog: a copy picked in the projects dialog is what the dialog opens on, the folder chips leave
// out cards' own checkouts, the busy launch button never wears two labels, the dialog stays in folder mode while a copy
// starts, a repo's error does not follow a switch to folder, the preview names no repo with no folder, a copy's preview
// does not name the original's path, and a local path recorded as a card's repo is not a repo name in the header.
async function launchFirstInstallSection(browser, base) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const launches = [], saves = [];
  let hold = null, refuse = "";
  try {
    const p = await ctx.newPage();
    const errors = [];
    p.on("pageerror", e => errors.push(e.message));
    const json = (r, body, status) => r.fulfill({ status: status || 200, contentType: "application/json", body: JSON.stringify(body) });
    const settings = { launch_mode: "copy", launch_folder: "D:/atrium/home/agents/projects", card_root_now: "D:/Atrium/Cards" };
    await p.route(/\/v1\/settings(\?|$)/, r => {
      if (r.request().method() === "POST") { saves.push(JSON.parse(r.request().postData() || "{}")); Object.assign(settings, saves[saves.length - 1]); return json(r, settings); }
      return json(r, settings);
    });
    let checkouts = [{ slug: "", path: "D:/git/mine", root: "D:/git/mine", repo: "mine" }], found = [];
    await p.route(/\/v1\/checkouts(\?|$)/, r => json(r, { checkouts }));
    await p.route(/\/v1\/sessions\/found(\?|$)/, r => json(r, { sessions: found }));
    await p.route(/\/v1\/browse(\?|$)/, r => json(r, { path: "D:/git/mine", entries: [], repo: true }));
    await p.route(/\/v1\/launch(\?|$)/, async r => {
      launches.push(JSON.parse(r.request().postData() || "{}"));
      if (hold) await hold;
      if (refuse) return json(r, { error: refuse }, 400);
      return json(r, { id: "t1", status: "running" });
    });
    await p.goto(base + "/", { waitUntil: "domcontentloaded" });
    await p.waitForFunction(() => typeof openNewAgent === "function" && typeof launchableHarnesses === "function");
    await p.evaluate(() => { localStorage.removeItem("atrium.newagent.how"); localStorage.removeItem("atrium.newagent.start"); });
    const look = () => p.evaluate(() => ({
      kind: document.getElementById("na-kind-lbl").textContent, runIn: (document.querySelector("#fr-run button.on") || {}).dataset.v,
      where: (document.querySelector("#na-preview .tpath") || { textContent: "" }).textContent.replace(/\u200e/g, ""),
      chips: [...document.querySelectorAll("#na-preview .chips .chip")].map(c => c.textContent),
      go: document.getElementById("na-go").textContent, goKids: document.getElementById("na-go").children.length,
      spin: !!document.querySelector("#na-go .busy-spin"), spinText: (document.querySelector("#na-go .busy-spin") || { textContent: "" }).textContent,
      note: document.getElementById("na-note").textContent,
      fchips: [...document.querySelectorAll("#fr-folders .fr-fchip")].map(c => c.dataset.path),
      row: !document.getElementById("fr-run-row").hidden }));

    // The projects dialog saved "in a copy": the dialog opens on it, from the repo side and the folder side.
    await p.evaluate(() => openNewAgent(false));
    await p.click('#na-kind button[data-v="folder"]');
    let v = await look();
    if (v.runIn !== "copy") fail("launchFirstInstall: a saved copy opened on " + v.runIn);
    if (v.chips.includes("starting")) fail("launchFirstInstall: the preview shows a starting badge before a launch " + JSON.stringify(v.chips));
    await p.fill("#na-cwd", "");
    v = await look();
    if (v.where !== "pick a folder") fail("launchFirstInstall: a folder mode with no folder previews " + JSON.stringify(v.where));
    if (v.fchips.some(c => /atrium-cards/.test(c)) || !v.fchips.includes("D:/git/mine")) fail("launchFirstInstall: the folder chips " + JSON.stringify(v.fchips));

    // Cards' own folders are cut from both sources by the room's real card root, at a folder boundary, whatever the case
    // on Windows. The default root (atrium/cards) has no "atrium-cards" in its name.
    for (const [root, own, sibling] of [["D:/Atrium/Cards", "d:/atrium/cards/github/o/r/x", "D:/Atrium/Cards2/x"],
      ["/home/me/atrium/cards", "/home/me/atrium/cards/github/o/r/x", "/home/me/atrium/cards-old/x"]]) {
      settings.card_root_now = root;
      checkouts = [{ slug: "", path: "D:/git/mine", root: "D:/git/mine", repo: "mine" }, { slug: "", path: own, root: own, repo: "x" },
        { slug: "", path: sibling, root: sibling, repo: "x" }];
      found = [{ id: "s1", cwd: own, at: new Date().toISOString() }, { id: "s2", cwd: "D:/git/other", at: new Date().toISOString() }];
      await p.evaluate(() => { document.getElementById("na").close(); openNewAgent(false); });
      await p.click('#na-kind button[data-v="folder"]');
      await p.waitForFunction(() => document.querySelectorAll("#fr-folders .fr-fchip").length >= 3, null, { timeout: slow(3000) }).catch(() => {});
      const chips = await p.evaluate(() => [...document.querySelectorAll("#fr-folders .fr-fchip")].map(c => c.dataset.path));
      if (chips.some(c => c.toLowerCase() === own.toLowerCase()) || !chips.includes(sibling) || !chips.includes("D:/git/other"))
        fail("launchFirstInstall: with the card root " + root + " the chips are " + JSON.stringify(chips));
    }
    settings.card_root_now = "D:/Atrium/Cards";
    checkouts = [{ slug: "", path: "D:/git/mine", root: "D:/git/mine", repo: "mine" }]; found = [];
    await p.evaluate(() => { document.getElementById("na").close(); openNewAgent(false); });
    await p.click('#na-kind button[data-v="folder"]');
    await p.fill("#na-cwd", "D:\\atrium\\home\\agents\\projects\\atrium");
    await p.waitForFunction(() => /^launch in /.test(document.getElementById("na-go").textContent), null, { timeout: slow(3000) }).catch(() => {});
    v = await look();
    if (!/^a copy of atrium/.test(v.where) || /projects/.test(v.where)) fail("launchFirstInstall: a copy previews " + JSON.stringify(v.where));
    if (!/^launch in projects\/atrium/.test(v.go))
      fail("launchFirstInstall: the button reads " + JSON.stringify(v.go));
    await p.click('#fr-run button[data-v="place"]');
    v = await look();
    if (!/^D:\/atrium\/home\/agents\/projects\/atrium/.test(v.where)) fail("launchFirstInstall: in place previews " + JSON.stringify(v.where));
    await p.click('#fr-run button[data-v="copy"]');

    // A copy launches as a repo, and the dialog and the button stay as they were for the whole wait.
    let release;
    hold = new Promise(ok => { release = ok; });
    await p.fill("#na-title", "first agent");
    await p.click("#na-go");
    await p.waitForFunction(() => document.querySelector("#na-go .busy-spin"), null, { timeout: slow(3000) });
    await p.fill("#na-what", "look around");
    await p.evaluate(() => naRender());
    v = await look();
    if (!/^\s*starting/.test(v.go) || v.spinText !== "" || v.goKids !== 1 || /launch/.test(v.go))
      fail("launchFirstInstall: the busy button wears " + JSON.stringify({ go: v.go, kids: v.goKids, spin: v.spinText }));
    if (v.kind !== "folder" || !v.row || v.runIn !== "copy") fail("launchFirstInstall: the dialog flipped while it starts " + JSON.stringify(v));
    if (process.env.NEWAGENT_SHOTS) await p.locator("dialog#na").screenshot({ path: process.env.NEWAGENT_SHOTS + "/newagent-busy.png" });
    release();
    await p.waitForFunction(() => !document.getElementById("na").open, null, { timeout: slow(5000) }).catch(() => fail("launchFirstInstall: the dialog stayed open"));
    const b = launches[0] || {};
    if (b.repo !== "D:/atrium/home/agents/projects/atrium" || b.cwd !== "") fail("launchFirstInstall: the copy launched as " + JSON.stringify(b));
    hold = null;

    // The same for a plain repo launch, where a redraw while it starts must not write "launch" into the spinner.
    await p.evaluate(() => { openNewAgent(false, "openziti/mcp-gateway"); });
    hold = new Promise(ok => { release = ok; });
    await p.fill("#na-title", "plain");
    await p.click("#na-go");
    await p.waitForFunction(() => document.querySelector("#na-go .busy-spin"), null, { timeout: slow(3000) });
    await p.fill("#na-what", "redraw while it starts");
    v = await look();
    if (!/^\s*starting/.test(v.go) || v.spinText !== "" || v.goKids !== 1 || /launch/.test(v.go))
      fail("launchFirstInstall: the busy button of a repo launch wears " + JSON.stringify({ go: v.go, kids: v.goKids, spin: v.spinText }));
    release();
    await p.waitForFunction(() => !document.getElementById("na").open, null, { timeout: slow(5000) }).catch(() => fail("launchFirstInstall: the repo dialog stayed open"));
    hold = null;

    // A refused repo launch offers the folder picker for the projects folder, and the next switch to folder drops the error.
    await p.evaluate(() => { openNewAgent(false, "openziti/mcp-gateway"); });
    refuse = "this room has no scm folder, so atrium has nowhere to clone to";
    await p.fill("#na-title", "second");
    await p.click("#na-go");
    await p.waitForFunction(() => document.getElementById("na-note").textContent.includes("no scm folder"), null, { timeout: slow(3000) })
      .catch(() => fail("launchFirstInstall: the refusal was not said"));
    if (!(await p.locator("#na-pickclone").count())) fail("launchFirstInstall: no folder picker offered for a room with nowhere to clone");
    // Closing the picker with nothing picked saves nothing and launches nothing, whatever an earlier pick left in the field.
    await p.evaluate(() => { document.getElementById("na-clonedir").value = "/old/pick"; });
    const before = launches.length;
    await p.click("#na-pickclone");
    await p.waitForFunction(() => document.getElementById("browse").open, null, { timeout: slow(3000) });
    await p.evaluate(() => document.getElementById("browse").close());
    await p.waitForTimeout(slow(300)); // wait: a negative check, nothing is saved or launched, so there is no event to wait for
    if (saves.length || launches.length !== before) fail("launchFirstInstall: a cancelled picker saved " + JSON.stringify(saves) + " and launched " + (launches.length - before));
    await p.click('#na-kind button[data-v="folder"]');
    v = await look();
    if (v.note !== "") fail("launchFirstInstall: the repo's error stayed after the switch to folder " + JSON.stringify(v.note));
    if (/mcp-gateway/.test(v.where)) fail("launchFirstInstall: folder mode names the repo " + JSON.stringify(v.where));
    if (!(await p.locator("#na-cwd-browse").isVisible())) fail("launchFirstInstall: no browse button on the folder field");
    await p.click("#na-x");

    // The header and the sidebar name a copy of a local folder by its folder.
    const labels = await p.evaluate(() => {
      const t = r => ({ worktree: "D:/atrium/home/agents/work/atrium-cards/github/dovholuknf/atrium/atrium-n3cg7m", host: "github.com",
        org: "dovholuknf", repo: r, branch: "claude/atrium" });
      return [terminalLabel(t("D:\\atrium\\home\\agents\\projects\\atrium")), terminalLabel(t("D:/atrium/home/agents/projects/atrium")),
        terminalLabel(t("/home/me/projects/atrium")), terminalLabel(t("atrium"))];
    });
    for (const l of labels) if (l !== "github/dovholuknf/atrium:claude/atrium") fail("launchFirstInstall: a project name " + JSON.stringify(labels));

    // Nothing attached: no card controls in the header.
    await p.evaluate(() => { switchView("terms"); clearTermPane(false); });
    const shown = await p.evaluate(() => ["t-copy", "t-kind", "t-paneview", "t-ctrlc", "t-full", "t-popout", "t-cog", "t-files", "t-arts"]
      .filter(id => { const e = document.getElementById(id); return e && getComputedStyle(e).display !== "none"; }));
    if (shown.length) fail("launchFirstInstall: with nothing attached the header still shows " + shown.join(", "));
    if (errors.length) fail("launchFirstInstall: page errors " + errors.join(" | "));
  } finally {
    await ctx.close();
  }
}

const units = [
  { name: "launchNewAgent", run: ({ browser, base }) => launchNewAgentSection(browser, base) },
  { name: "launchGroupPlus", run: ({ browser, base }) => launchGroupPlusSection(browser, base) },
  { name: "launchNewAgentGroups", run: ({ browser, base }) => launchNewAgentGroupsSection(browser, base) },
  { name: "launchRepoUrls", run: ({ browser, base }) => launchRepoUrlsSection(browser, base) },
  { name: "launchLink", run: ({ browser, base }) => launchLinkSection(browser, base) },
  { name: "launchThrowaway", run: ({ browser, base }) => launchThrowawaySection(browser, base) },
  { name: "launchSetup", run: ({ browser, base }) => launchSetupSection(browser, base) },
  { name: "launchPresets", run: ({ browser, base }) => launchPresetsSection(browser, base) },
  { name: "newWorkDialog", run: ({ browser, base }) => newWorkDialogSection(browser, base) },
  { name: "launchNewAgentPath", run: ({ browser, base }) => launchNewAgentPathSection(browser, base) },
  { name: "launchResumeFromDetail", run: ({ browser, base }) => launchResumeFromDetailSection(browser, base) },
  { name: "detailDormantHead", run: ({ browser, base }) => detailDormantHeadSection(browser, base) },
  { name: "launchFirstInstall", run: ({ browser, base }) => launchFirstInstallSection(browser, base) },
];
const sections = { launchNewAgent: launchNewAgentSection, launchGroupPlus: launchGroupPlusSection, launchNewAgentGroups: launchNewAgentGroupsSection, launchRepoUrls: launchRepoUrlsSection, launchLink: launchLinkSection, launchThrowaway: launchThrowawaySection, launchSetup: launchSetupSection, launchPresets: launchPresetsSection, newWorkDialog: newWorkDialogSection, launchNewAgentPath: launchNewAgentPathSection, launchResumeFromDetail: launchResumeFromDetailSection, detailDormantHead: detailDormantHeadSection, launchFirstInstall: launchFirstInstallSection };

module.exports = { units, sections };
if (require.main === module) require("../lib/alone.js")(units);
