// Chromium asks Windows whether the account's password is blank by logging on with an empty one, once per fresh profile.
// Each is a failed logon (event 4625), and ten lock the account. The answer is cached in the profile's Local State, so
// loading this writes that answer into every new profile a browser is started on. The default headless shell never asks,
// so only a script that starts a full browser (executablePath, channel, headed) needs it.
//
// room-toolchain.ps1 also puts a copy on a Windows room and preloads it into every node (NODE_OPTIONS), so nothing here
// may throw.
const childProcess = require("child_process");
const fs = require("fs");
const path = require("path");

// A string, because Chromium stores an int64 pref as one and ignores a number.
const STATE = { password_manager: { os_password_blank: false, os_password_last_changed: "9223372036854775807" } };
const BROWSER = /(^|[\\/])(chrome|chromium|msedge|brave)(\.exe)?$/i;

function seed(command, args) {
  try {
    if (!BROWSER.test(command)) return;
    const dir = args.map(a => /^--user-data-dir=(.+)$/.exec(a)).filter(Boolean).map(m => m[1])[0];
    if (!dir) return;
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, "Local State"), JSON.stringify(STATE), { flag: "wx" });
  } catch (e) {}
}

if (process.platform === "win32" && !childProcess.spawnSync.seeded) {
  // The prototype is under spawn, execFile and an ES module's import of either.
  const proto = childProcess.ChildProcess.prototype, spawn = proto.spawn;
  proto.spawn = function (o) { if (o) seed(o.file, o.args); return spawn.apply(this, arguments); };
  for (const name of ["spawnSync", "execFileSync"]) {
    const sync = childProcess[name];
    childProcess[name] = function (command, args) { seed(command, args); return sync.apply(this, arguments); };
    childProcess[name].seeded = true;
  }
  require("module").syncBuiltinESMExports();
}

module.exports = { seed };
