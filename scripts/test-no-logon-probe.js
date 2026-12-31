#!/usr/bin/env node
// subject: scripts/lib/no-logon-probe.js
//
// A full browser on a fresh profile makes a failed Windows logon unless lib/no-logon-probe.js seeded the profile. This
// checks the seed, and that every script that starts a full browser loads it. No browser.
const fs = require("fs");
const os = require("os");
const path = require("path");
const { execFileSync } = require("child_process");
const { seed } = require("./lib/no-logon-probe.js");

let bad = 0;
const ok = (c, m) => { if (!c) { console.error("FAIL: " + m); bad++; } };

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "logon-probe-"));
try {
  const file = path.join(tmp, "new", "Local State");
  const chrome = "C:\\x\\chrome.exe";
  seed("C:\\x\\Code.exe", ["--user-data-dir=" + path.dirname(file)]);
  ok(!fs.existsSync(file), "a program that is not a browser is left alone");
  seed(chrome, ["--no-first-run", "--user-data-dir=" + path.dirname(file)]);
  const pm = JSON.parse(fs.readFileSync(file, "utf8")).password_manager;
  ok(pm.os_password_blank === false, "a new profile says the password is not blank");
  ok(pm.os_password_last_changed === "9223372036854775807", "the date is an int64 kept as a string");
  fs.writeFileSync(file, "{}");
  seed(chrome, ["--user-data-dir=" + path.dirname(file)]);
  ok(fs.readFileSync(file, "utf8") === "{}", "a profile that has a Local State keeps it");
  // a preload in every node must never throw
  seed(undefined, undefined);
  seed(chrome, undefined);
  seed(chrome, ["--user-data-dir=" + path.join(file, "under-a-file")]);

  // the hook, on a stand-in named chrome.exe that is not there: the profile is written before the start fails
  if (process.platform === "win32") {
    const none = path.join(tmp, "chrome.exe");
    const run = `const cp = require("child_process"), a = d => ["--user-data-dir=" + process.argv[1] + "/" + d];
      cp.spawn(${JSON.stringify(none)}, a("spawn")).on("error", () => {}); cp.execFile(${JSON.stringify(none)}, a("execFile"), () => {});
      cp.spawnSync(${JSON.stringify(none)}, a("spawnSync")); try { cp.execFileSync(${JSON.stringify(none)}, a("execFileSync")); } catch (e) {}
      import("node:child_process").then(m => m.spawn(${JSON.stringify(none)}, a("esm")).on("error", () => {}));`;
    execFileSync(process.execPath, ["-e", run, tmp], { env: { ...process.env, NODE_OPTIONS: `--require "${path.join(__dirname, "lib/no-logon-probe.js").replace(/\\/g, "/")}"` } });
    for (const d of ["spawn", "execFile", "spawnSync", "execFileSync", "esm"]) ok(fs.existsSync(path.join(tmp, d, "Local State")), d + " seeds the profile");
  }
} finally { fs.rmSync(tmp, { recursive: true, force: true }); }

const root = path.join(__dirname, "..");
const FULL = /\blaunch(PersistentContext)?\([^;]*\b(executablePath|channel|headless: *false)\b|launchPersistentContext\(|launchOptions:/;
const files = execFileSync("git", ["ls-files", "*.js", "*.mjs", "*.cjs"], { cwd: root, encoding: "utf8" }).split("\n")
  .filter(f => f && f !== "scripts/test-no-logon-probe.js" && !f.includes("/vendor/"));
const full = files.filter(f => fs.existsSync(path.join(root, f))).map(f => [f, fs.readFileSync(path.join(root, f), "utf8")])
  .filter(([, src]) => /playwright/.test(src) && FULL.test(src));
ok(full.length > 0, "the scan finds the scripts that start a full browser");
for (const [f, src] of full) ok(/require\("\.\.?\/lib\/no-logon-probe\.js"\)/.test(src), f + " starts a full browser and does not require lib/no-logon-probe.js");

console.log(bad ? bad + " failed" : "no-logon-probe: ok, " + full.length + " scripts start a full browser: " + full.map(x => x[0]).join(", "));
process.exit(bad ? 1 : 0);
