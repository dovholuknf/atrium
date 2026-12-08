// scripts/room-auth.ps1, RUN against fake rooms: a fake ssh that runs the remote script in a fake home. No real room, no real secret, no network beyond 127.0.0.1.
// subject: scripts/room-auth.ps1
const fs = require("fs");
const path = require("path");
const { spawn, spawnSync } = require("child_process");

let bad = 0;
const fail = (msg) => { console.error("FAIL: " + msg); bad++; };
const has = (text, re, what) => { if (!re.test(text)) fail(what + "\n--- output ---\n" + text); };
const lacks = (text, re, what) => { if (re.test(text)) fail(what + "\n--- output ---\n" + text); };

const pw = spawnSync("pwsh", ["-NoProfile", "-Command", "$PSVersionTable.PSVersion.Major"], { encoding: "utf8" });
if (pw.error || pw.status !== 0) { console.log("test-room-auth: pwsh is not here, SKIPPED"); process.exit(0); }

const script = path.join(__dirname, "room-auth.ps1");
const win = process.platform === "win32";
const root = path.join(__dirname, "..", "build.claude", "room-auth-test-" + process.pid);
// inside the fake ssh and the stubs, which Git's sh runs on Windows, a path is C:/x
const sp = (p) => p.split("\\").join("/");
const w = (f, text, mode) => { fs.mkdirSync(path.dirname(f), { recursive: true }); fs.writeFileSync(f, text, { mode: mode || 0o644 }); };
fs.rmSync(root, { recursive: true, force: true });

const TOKENS = ["sk-ant-oat01-FAKE-one.1", "sk-ant-oat01-FAKE-two.2", "sk-ant-oat01-FAKE-three.3"];
const sroot = sp(root), stubs = path.join(root, "stubs"), sstubs = sp(stubs);
w(path.join(root, "bin", "fake-ssh.sh"), `#!/bin/sh
echo "$*" >> "${sroot}/argv.log"
while [ "$1" = -o ]; do shift 2; done
target=$1; shift
home="${sroot}/home/$target"
if [ ! -d "$home" ]; then echo "ssh: could not resolve $target" >&2; exit 255; fi
if [ "$*" = "uname -s" ]; then echo Linux; exit 0; fi
HOME="$home" SHELL=/bin/sh PATH="${win ? "$PATH" : sstubs + ":/usr/bin:/bin"}" exec sh -c "$*"
`, 0o755);
const sshCmd = win ? path.join(root, "bin", "ssh.cmd") : path.join(root, "bin", "fake-ssh.sh");
if (win) w(sshCmd, "@echo off\r\nsh \"%~dp0fake-ssh.sh\" %*\r\n");
// claude setup-token runs in the console the script runs in and prints nothing the script has to catch
const marker = path.join(root, "claude-ran");
if (win) w(path.join(stubs, "claude.cmd"), `@echo off\r\necho x >> "${marker}"\r\n`);
else w(path.join(stubs, "claude"), `#!/bin/sh\necho x >> "${marker}"\n`, 0o755);
for (const h of ["a", "b", "c"]) fs.mkdirSync(path.join(root, "home", h), { recursive: true });
const roomsFile = path.join(root, "rooms.json");
w(roomsFile, JSON.stringify({ rooms: [{ name: "a", ssh: "a" }, { name: "gone", ssh: "gone" }, { name: "b", ssh: "b" }, { name: "c", ssh: "c" }] }));
const envOf = (h) => path.join(root, "home", h, ".atrium", "room-auth", "env");
const lines = (f) => fs.readFileSync(f, "utf8").trim().split("\n").length;

function run(stdin) {
  return new Promise((resolve) => {
    const p = spawn("pwsh", ["-NoProfile", "-File", script, "-RoomsFile", roomsFile, "-Ssh", sshCmd],
      { env: { ...process.env, PATH: stubs + path.delimiter + process.env.PATH }, stdio: ["pipe", "pipe", "pipe"] });
    let out = "";
    p.stdout.on("data", (d) => (out += d));
    p.stderr.on("data", (d) => (out += d));
    p.stdin.end(stdin);
    p.on("close", (code) => resolve({ code, out }));
  });
}

(async () => {
  try {
    let r = await run(TOKENS.join("\n") + "\n");
    has(r.out, /^room-auth a\s*$/m, "each room is named");
    has(r.out, /^skip gone\s*$/m, "a room ssh cannot reach is skipped and the loop goes on");
    has(r.out, /^stored c, restart it\s*$/m, "the room after a skipped one is stored");
    if (r.code !== 0) fail("a run with a skipped room exits " + r.code + "\n" + r.out);
    if (lines(marker) !== 3) fail("claude setup-token ran " + lines(marker) + " times, want once per reachable room");
    ["a", "b", "c"].forEach((h, n) => {
      if (!fs.existsSync(envOf(h))) { fail("no env file on " + h); return; }
      if (fs.readFileSync(envOf(h), "utf8") !== "CLAUDE_CODE_OAUTH_TOKEN=" + TOKENS[n] + "\n") fail("env file on " + h + ": " + fs.readFileSync(envOf(h), "utf8"));
      if (!win && (fs.statSync(envOf(h)).mode & 0o777) !== 0o600) fail("env file mode on " + h);
    });
    lacks(r.out, new RegExp(TOKENS.join("|")), "a token was printed");
    lacks(fs.readFileSync(path.join(root, "argv.log"), "utf8"), new RegExp(TOKENS.join("|")), "a token reached an ssh command line");

    // a rerun replaces the token and keeps the other lines
    fs.appendFileSync(envOf("a"), "OTHER=1\n");
    await run("sk-ant-oat01-FAKE-again.4\nx\nx\n");
    if (fs.readFileSync(envOf("a"), "utf8") !== "OTHER=1\nCLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-FAKE-again.4\n") fail("rerun left " + fs.readFileSync(envOf("a"), "utf8"));

    // a blank paste writes nothing and fails the run
    fs.rmSync(path.join(root, "home", "a"), { recursive: true });
    fs.mkdirSync(path.join(root, "home", "a"));
    r = await run("\n\n\n");
    has(r.out, /fail a no usable token/, "a blank token is refused");
    if (r.code !== 1) fail("blank token exit " + r.code);
    if (fs.existsSync(envOf("a"))) fail("a blank token was written");
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
  if (bad) { console.error(bad + " failed"); process.exit(1); }
  console.log("test-room-auth: ok");
})();
