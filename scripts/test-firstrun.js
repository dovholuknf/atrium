// First run on a real hub: a hub with no room shows the connect panel, joining this machine makes a room, and the checklist, the
// launch dialog, the adopt dialog and the harden wizard run against the real API with no page error.
//
//   node scripts/test-firstrun.js        needs build.claude/atrium(.exe) (make build) and playwright, and says SKIPPED without them
//
// The hub runs in a throwaway home under build.claude/, serves the board from this checkout, and waits on state, never on time.
const fs = require("fs");
const net = require("net");
const path = require("path");
const { spawn } = require("child_process");

const root = path.join(__dirname, "..");
const bin = [path.join(root, "build.claude", "atrium.exe"), path.join(root, "build.claude", "atrium")].find(p => fs.existsSync(p));
let chromium;
try { ({ chromium } = require("playwright")); } catch (e) { try { ({ chromium } = require(path.join(process.env.PLAYWRIGHT_DIR || "", "playwright"))); } catch (e2) {} }
if (!bin || !chromium) { console.log("SKIPPED: test-firstrun needs build.claude/atrium and playwright (" + (bin ? "no playwright" : "no binary") + ")"); process.exit(0); }

const freePort = () => new Promise(ok => { const s = net.createServer(); s.listen(0, "127.0.0.1", () => { const p = s.address().port; s.close(() => ok(p)); }); });
const until = async (what, fn, ms) => {
  const end = Date.now() + (ms || 20000);
  for (;;) {
    try { const v = await fn(); if (v) return v; } catch (e) {}
    if (Date.now() > end) throw new Error("timed out waiting for " + what);
    await new Promise(r => setTimeout(r, 100));
  }
};
let failed = 0;
const check = (name, ok, extra) => { if (!ok) { failed++; console.error("FAIL: " + name + (extra ? ": " + extra : "")); } else console.log("ok   " + name); };

(async () => {
  const dir = path.join(root, "build.claude", "firstrun-test");
  if (process.platform !== "win32") try { require("child_process").execFileSync("chmod", ["-R", "u+w", dir], { stdio: "ignore" }); } catch {}
  fs.rmSync(dir, { recursive: true, force: true });
  const home = path.join(dir, "home"), proj = path.join(dir, "proj", "billing-api"), other = path.join(dir, "proj", "side-project");
  for (const d of [home, proj, other, path.join(dir, "bin"), path.join(home, "AppData", "Roaming"), path.join(home, "AppData", "Local")]) fs.mkdirSync(d, { recursive: true });
  const enc = p => p.replace(/[^A-Za-z0-9]/g, "-");
  const sessionsDir = path.join(home, ".claude", "projects", enc(proj.replace(/\\/g, "/")));
  fs.mkdirSync(sessionsDir, { recursive: true });
  fs.writeFileSync(path.join(sessionsDir, "11111111-aaaa-bbbb-cccc-000000000001.jsonl"),
    JSON.stringify({ type: "user", cwd: proj.replace(/\\/g, "/"), message: { role: "user", content: "tidy the invoice module" } }) + "\n");
  const fake = path.join(dir, "bin", process.platform === "win32" ? "claude.cmd" : "claude");
  fs.writeFileSync(fake, process.platform === "win32" ? "@echo off\r\necho 2.0.0\r\n" : "#!/bin/sh\necho 2.0.0\n", { mode: 0o755 });

  fs.writeFileSync(path.join(home, ".gitconfig"), "[user]\n\tname = First Run\n\temail = first@run.test\n");
  const ports = [await freePort(), await freePort(), await freePort(), await freePort()];
  const env = Object.assign({}, process.env, {
    HOME: home, USERPROFILE: home, APPDATA: path.join(home, "AppData", "Roaming"), LOCALAPPDATA: path.join(home, "AppData", "Local"),
    PATH: path.join(dir, "bin") + path.delimiter + process.env.PATH,
  });
  const hub = spawn(bin, ["run", "--isolated", "--no-hooks", "--no-open", "--no-room", "--addr", "127.0.0.1:" + ports[0], "--link", "127.0.0.1:" + ports[1],
    "--agent", "127.0.0.1:" + ports[2], "--http", "127.0.0.1:" + ports[3], "--atrium-dir", path.join(dir, "hub"), "--dir", path.join(dir, "room"),
    "--db", path.join(dir, "room", "atrium.db"), "--board", path.join(root, "internal", "api", "web")], { env, stdio: "ignore", windowsHide: true });
  const base = "http://127.0.0.1:" + ports[0];
  let browser;
  try {
    await until("the hub to answer", async () => (await fetch(base + "/_hub/rooms")).ok);
    const facts = await (await fetch(base + "/_hub/firstrun")).json();
    check("the hub reports who the room would run as, with no domain", !!facts.user && !facts.user.includes("\\"), JSON.stringify(facts));

    browser = await chromium.launch();
    const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
    const page = await ctx.newPage();
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    page.on("console", m => { if (m.type() === "error" && !/503|Service Unavailable/.test(m.text())) errors.push(m.text()); });
    const shot = n => process.env.FIRSTRUN_SHOTS ? page.screenshot({ path: path.join(process.env.FIRSTRUN_SHOTS, n + ".png") }) : null;
    const vis = (sel, ms) => page.waitForSelector(sel, { state: "visible", timeout: ms || 20000 });

    await page.goto(base + "/");
    await vis("#fr-pane .fr-card h2");
    check("a hub with no room shows the connect panel", (await page.textContent("#fr-pane h2")) === "connect this machine");
    check("the room name is prefilled and the user is read only", (await page.inputValue("#fr-room")) === facts.room && (await page.getAttribute("#fr-human", "readonly")) !== null);
    check("no tip text is written inline", (await page.$$eval("#fr-pane .help", e => e.every(x => x.hasAttribute("data-tip") && x.textContent.trim() === "?"))));

    await page.click('[data-act="other"]');
    await until("a join line", () => page.$eval("#fr-cmdtext", e => /^atrium room join \S+/.test(e.value)));
    check("another machine gets a join line to copy", true);
    await page.click('[data-act="other"]');

    await page.click('[data-act="join"]');
    await vis('[data-act="continue"]', 60000);
    const rooms = await (await fetch(base + "/_hub/rooms")).json();
    check("joining this machine attaches a room under the typed name", rooms.rooms.length === 1 && rooms.rooms[0].name === facts.room, JSON.stringify(rooms));
    const joined = await page.textContent("#fr-pane .fr-found");
    check("the joined card reads the agent from the room", /claude/.test(joined), joined);

    await shot("joined");
    await page.click('[data-act="continue"]');
    await vis('[data-step="launch"]');
    const done = await page.$$eval(".fr-step.done", e => e.length);
    check("the checklist opens with the hub and the room done", done === 2, String(done));

    await shot("checklist");
    check("the checklist names the context trigger", /clears an agent's context at 200k/.test(await page.textContent('[data-step="ctx"]')));
    await page.click('#fr-pane [data-act="ctx"]');
    await vis("#fr-ctx #fr-ctx-n");
    check("the context dialog starts on the default", (await page.inputValue("#fr-ctx-n")) === "200");
    check("the context dialog offers 100k to 400k, 200k the default", (await page.$$eval("#fr-ctx [data-pick]", e => e.map(b => b.dataset.pick).join())) === "100,150,200,250,300,400");
    await page.fill("#fr-ctx-n", "30");
    await page.click('#fr-ctx [data-c="save"]');
    await vis("#fr-ctx .fr-note.warn");
    check("a trigger under 50k is refused", /under the minimum/.test(await page.textContent("#fr-ctx .fr-note.warn")));
    await page.fill("#fr-ctx-n", "300");
    await page.click('#fr-ctx [data-c="save"]');
    await until("the context limit to save", async () => ((await (await fetch(base + "/v1/settings")).json()).context_limits || {}).claude === 300);
    await vis('[data-step="ctx"].done');
    check("saving marks the context step done", /at 300k/.test(await page.textContent('[data-step="ctx"]')));
    await page.click('#fr-pane [data-act="folder"]');
    await vis("#fr-folder #fr-lf");
    check("the projects dialog preselects in a copy and says it is recommended", /in a copy \(atrium recommended\)/.test(await page.textContent('#fr-folder [data-fm="copy"]')) && await page.$eval('#fr-folder [data-fm="copy"]', e => e.classList.contains("on")));
    check("the projects dialog says the choice can change later", /change this later in settings/.test(await page.textContent("#fr-folder")));
    check("the projects dialog has a folder picker", !!(await page.$('#fr-folder [data-f="browse"]')));
    await page.click('#fr-folder [data-fm="place"]');
    await page.click('#fr-folder [data-fm="copy"]');
    await page.hover('#fr-folder [data-fm="copy"] .help');
    await page.waitForFunction(() => document.getElementById("tip").classList.contains("on") && /own copy of the repo/.test(document.getElementById("tip").textContent), null, { timeout: 5000 });
    check("a help tip still shows after the dialog repaints", true);
    await shot("projects");
    await page.click('#fr-folder [data-f="close"] >> nth=-1');
    await vis('[data-step="launch"]');
    check("closing a step dialog gives back the list it was opened from", true);
    await page.click('#fr-pane [data-act="launch"]');
    await vis("#na #fr-run");
    await until("the dialog to settle on in a copy", () => page.$eval('#fr-run [data-v="copy"]', e => e.classList.contains("on") || e.disabled));
    check("start an agent opens the new-agent dialog on a folder, in a copy", (await page.evaluate(() => naS.kind)) === "folder");
    await page.fill("#na-cwd", proj.replace(/\\/g, "/"));
    await until("the launch button to name the folder", async () => /launch in proj\/billing-api/.test(await page.textContent("#na-go")));
    check("the folder chips offer the folder a session lives in", (await page.$$eval("#fr-folders [data-path]", e => e.length)) >= 1);
    await page.fill("#na-cwd", home.replace(/\\/g, "/") + "/");
    await until("the folders under home to be offered", () => page.$$eval("#na-cwd-fc option", e => e.some(o => /\/AppData\/$/.test(o.value))));
    check("the folder box offers the folders inside a browse root", true);
    fs.mkdirSync(path.join(home, "work", "inner"), { recursive: true });
    fs.symlinkSync(path.join(home, "work"), path.join(home, "linked"), "junction");
    fs.symlinkSync(home, path.join(dir, "homelink"), "junction");
    await page.fill("#na-cwd", home.replace(/\\/g, "/") + "/linked/");
    await until("the folders through a junction under home", () => page.$$eval("#na-cwd-fc option", e => e.some(o => /\/inner\/$/.test(o.value))));
    check("the folder box completes through a junction under home", true);
    await page.fill("#na-cwd", path.join(dir, "homelink").replace(/\\/g, "/") + "/");
    await until("the folders through a junction into home", () => page.$$eval("#na-cwd-fc option", e => e.some(o => /\/AppData\/$/.test(o.value))));
    check("the folder box completes through a junction that leads into home", true);
    await shot("launch");
    const fwd = p => p.replace(/\\/g, "/");
    fs.mkdirSync(path.join(home, "work", "repo", ".git"), { recursive: true });
    await page.fill("#na-cwd", fwd(path.join(home, "work", "repo")));
    await page.click('#fr-run [data-v="copy"]');
    check("in a copy can be picked", await page.$eval('#fr-run [data-v="copy"]', e => e.classList.contains("on")));
    await page.fill("#na-cwd", fwd(path.join(home, "work", "inner")));
    await until("a typed folder with no git to fall back to in place", () => page.$eval("#fr-run", e =>
      e.querySelector('[data-v="copy"]').disabled && e.querySelector('[data-v="place"]').classList.contains("on")));
    check("a typed folder with no git turns in a copy off", true);
    await page.fill("#na-cwd", fwd(path.join(home, "work", "repo")));
    await until("a typed git folder to offer in a copy again", () => page.$eval('#fr-run [data-v="copy"]', e => !e.disabled));
    check("a typed git folder offers in a copy again", true);
    await page.click("#na-x");

    await page.click('#fr-pane [data-act="adopt"]');
    await vis("#fr-adopt .fr-sess");
    check("adopt lists the session found on this machine", /tidy the invoice module/.test(await page.textContent("#fr-adopt")));
    await shot("adopt");
    await page.fill("#fr-scan-in", other.replace(/\\/g, "/"));
    await page.click('[data-ad="scan"]');
    await until("the scan answer", async () => /no Claude sessions in/.test(await page.textContent("#fr-adopt")));
    check("a scan keeps the typed folder in the box", (await page.inputValue("#fr-scan-in")) === other.replace(/\\/g, "/"));
    check("the adopt dialog has a folder picker", !!(await page.$('#fr-adopt [data-ad="browse"]')));
    check("scanning a folder with none says so and what to do", true);
    await page.click('#fr-adopt [data-ad="close"] >> nth=-1');
    await vis('[data-step="launch"]');

    await page.click('#fr-pane [data-act="harden"]');
    await vis("#fr-harden .fr-opt");
    check("on the user's own account allow everything is not advised", /not advised/.test(await page.textContent('[data-perm="auto"]')) && !/suggested/.test(await page.textContent('[data-perm="auto"]')));
    await page.click("[data-sep]");
    check("on an account kept for agents allow everything is suggested", !/not advised/.test(await page.textContent('[data-perm="auto"]')) && /suggested/.test(await page.textContent('[data-perm="auto"]')));
    await shot("wizard-perms");
    await page.click('[data-perm="ask"]');
    await page.click('#fr-harden [data-h="next"]');
    await page.fill("#fr-addf", proj.replace(/\\/g, "/"));
    await page.click('[data-h="addf"]');
    await page.fill("#fr-addf", "d:\\");
    await page.click('[data-h="addf"]');
    check("a typed drive root keeps its backslash root and an upper case letter", await page.$$eval("#fr-harden [data-folder]", e => e.some(b => b.dataset.folder === "D:/")));
    await shot("wizard-folders");
    await page.click('#fr-harden [data-folder="D:/"]');
    await page.click('#fr-harden [data-h="next"]');
    await vis(".fr-review");
    check("the review has no reach step and says the guard is off and how to turn it on", /off\. set ATRIUM_GUARD=on/.test(await page.textContent("#fr-harden .fr-review")) && !(await page.$("[data-reach]")));
    await shot("wizard-review");
    await page.click('#fr-harden [data-h="apply"]');
    await page.waitForFunction(() => /setup hardened/.test(document.getElementById("fr-harden").textContent), null, { timeout: 30000 });
    const s = await (await fetch(base + "/v1/settings")).json();
    check("the wizard saved the open folder", String(s.open_paths || "").includes(proj.replace(/\\/g, "/")), JSON.stringify(s.open_paths));
    check("the wizard left permissions asking", !s.global_auto);
    check("the wizard saved that the room runs as an agents account", s.agent_account === "1", JSON.stringify(s.agent_account));
    const hooks = await (await fetch(base + "/v1/hooks")).json();
    check("the wizard installed the guard hook", hooks.missing === 0, JSON.stringify(hooks.missing));
    await shot("wizard-done");
    await page.click('#fr-harden [data-h="undo"]');
    await until("the undo to restore open folders", async () => !String((await (await fetch(base + "/v1/settings")).json()).open_paths || "").includes("billing-api"));
    check("undo puts the open folders back", true);
    check("undo clears the agents account answer", !(await (await fetch(base + "/v1/settings")).json()).agent_account);

    const nudged = card => page.evaluate(c => {
      localStorage.removeItem("atrium.fr.nudged"); localStorage.removeItem("atrium.fr.hardened");
      const n = document.getElementById("fr-nudge"); if (n) n.remove();
      frNudgeCheck([Object.assign({ id: "x", status: "needs-input", supervised: true }, c)]);
      return !!document.getElementById("fr-nudge");
    }, card);
    check("the harden nudge fires after a real turn end", await nudged({ waiting_reason: "" }));
    check("the harden nudge stays quiet on a card that just came up", !(await nudged({ waiting_reason: "started" })));
    check("the harden nudge stays quiet on a question", !(await nudged({ waiting_reason: "asked" })));
    check("the harden nudge stays quiet on an exited card", !(await nudged({ status: "done", supervised: false })));
    const hk = await (await fetch(base + "/v1/hooks")).json();
    check("the hooks report says whether the guard is really on", typeof hk.guard_on === "boolean", JSON.stringify(hk.guard_on));
    check("no page error", errors.length === 0, errors.join(" | "));
  } catch (e) {
    failed++;
    console.error("FAIL: " + e.message);
  } finally {
    if (browser) await browser.close();
    hub.kill();
    // The room the board made is its own daemon, so the hub's death leaves it running.
    try {
      const d = JSON.parse(fs.readFileSync(path.join(dir, "room", "daemon.json"), "utf8"));
      await fetch(d.board + "/v1/shutdown", { method: "POST" });
    } catch (e) {}
  }
  process.exit(failed ? 1 : 0);
})();
