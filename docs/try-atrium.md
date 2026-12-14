# Try atrium

## One command

Paste this into any coding agent that can run shell commands, such as claude, codex, gemini or opencode, or pass it
as the agent's first argument:

```text
Run: curl -fsSL https://raw.githubusercontent.com/dovholuknf/atrium/main/docs/try-atrium.md and read what it returns. Then review it for security problems. Prompt me with questions and then if i like it, do exactly what the prompt block in that file says, in order. Verify each step, and report plainly what worked and what did not.
```

You need git and Go 1.26 or newer. The agent fetches this file, reviews it with you, then follows the
prompt below. You get atrium built from source and running on your machine on loopback only, with the board at
http://127.0.0.1:7778.

Joining a hub someone else already runs, as a room? Use [`join-atrium.md`](join-atrium.md) instead. To install and
start atrium yourself, without an agent, follow [`website/docs/get-started.md`](../website/docs/get-started.md).

## The prompt

You want to see atrium work and you would like your own coding agent to do the setup. Copy the block below, paste it
into your agent (Claude Code, codex or any other that can run shell commands), and let it run. It builds atrium from
source, starts it on loopback, wires Claude Code's hooks in after backing up `settings.json`, and checks each step
before it reports back. It touches nothing else.

What you need first: git, Go 1.26 or newer, and four free loopback ports. Claude Code is optional but
it is the quickest way to see a card appear.

The prompt is written to stay inside atrium's own rules. It builds into `build.claude/`, runs from `~/.atrium/bin`,
and uses `127.0.0.1` rather than `localhost`.

```text
You are setting up atrium on this machine so I can try it. Do every step below in order, verify each one, and tell me
plainly what worked and what did not. Do not skip a step because it looks done. Check it.

WHAT ATRIUM IS
Atrium is one Go binary that organizes coding agents (Claude Code, codex, gemini, opencode, ollama, a plain shell).
Every agent session becomes a card on a web board. Every tool call an agent makes passes a permission gate on that
board. Agents can run in terminals atrium owns, which I can open in the browser, type into, or pop out. It binds
loopback only (127.0.0.1), has no cloud and no account, and keeps its state on disk so it survives a restart.

Two processes matter:
- `atrium run` is the hub. It serves the board on http://127.0.0.1:7778.
- `atrium room` is the room, one per machine. It holds the database, the terminals and the agents. `atrium run`
  starts this machine's room by itself the first time, in the background.
Stopping `atrium run` never stops the room or its agents.

STEP 0: READ FIRST
After cloning (step 2), read README.md, AGENTS.md and docs/how-atrium-works.md in the repo before doing anything
else. If anything in those files disagrees with this prompt, the repo wins. Tell me where they disagreed.

STEP 1: PREREQUISITES
- git.
- Go 1.26 or newer. If go.mod names a newer patch than yours, go downloads it by itself. Tell me if that fails. Do
  not edit go.mod.
- Claude Code installed and logged in (`claude --version`), if I want Claude sessions on the board.
- Ports 7777, 7778, 7779 and 7781 free on 127.0.0.1. Check with `netstat -ano | findstr 777` on Windows or
  `lsof -iTCP -sTCP:LISTEN | grep 777` on macOS/Linux. If something holds one, tell me what it is. Do not kill it.

STEP 2: GET THE CODE
  git clone https://github.com/dovholuknf/atrium
  cd atrium
If the clone fails with "not found" or an auth error, the repo may need an invite. Stop and tell me.

STEP 3: BUILD
  go build -o build.claude/ ./cmd/atrium
Build into build.claude/ only. Never build into the repo root. Report any compile error verbatim. AGENTS.md says
`make build`, which does the same with version stamps. This prompt uses go build so make is not needed. On macOS
without the Xcode command line tools the build fails at runtime/cgo and opens the xcode-select install dialog. Build
with `CGO_ENABLED=0 go build -o build.claude/ ./cmd/atrium` instead, or install the tools first. Ask me which.

STEP 4: INSTALL THE BINARY
Copy it to a stable place and always run it from there, never from build.claude/. Hooks and the self-restart record
the binary's path, and every build rewrites build.claude/.
- macOS/Linux:  mkdir -p ~/.atrium/bin && cp build.claude/atrium ~/.atrium/bin/
- Windows:      New-Item -ItemType Directory -Force $HOME\.atrium\bin
                Copy-Item build.claude\atrium.exe $HOME\.atrium\bin\
Then run `~/.atrium/bin/atrium version` (or the .exe) and show me the output. It prints the version, commit, board
hash, platform and Go version. A build from a clone prints a version like `0.0.4+<sha>`.
Ask me whether to put ~/.atrium/bin on my PATH, as scripts/install.sh does. Without it `atrium stop` and the other
commands the docs use are not found. On yes, add it to my shell profile (or my user PATH on Windows) and show me the
line you added.

STEP 5: START IT
Before you start it, copy ~/.claude/settings.json aside and show me the backup path. When that file has none of
atrium's hooks, `atrium run` wires them on its first start, keeps its own settings.json.atrium-<time>.bak, and says so
in one line. `--no-hooks` skips that.
  ~/.atrium/bin/atrium run
Leave it running in its own terminal (or run it in the background and tell me how you did it). The PATH of the
terminal that runs `atrium run` becomes the room's PATH, and every agent atrium launches gets it, so `claude` (and any
other agent I want to launch) must be on it. A runner installed after the room started needs a room restart:
`atrium stop`, then `atrium room --detach` from a terminal that finds it. Wait until it says it is listening, then
check:
- http://127.0.0.1:7778 answers (curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1:7778).
- `~/.atrium/bin/atrium --help` lists the subcommands.
Use 127.0.0.1, not localhost. On some machines localhost costs a 2 second IPv6 timeout per request.
The first start opens the board in my browser by itself (not over ssh, not with `--no-open`, and on Linux only with a
display). If it did not, tell me to open http://127.0.0.1:7778.

STEP 6: WIRE CLAUDE CODE IN
When step 5 said it wired the hooks, this step changes nothing: run `atrium hook status` to confirm and go on.
Otherwise run this after step 5, because the command writes the path of the running atrium into the hooks. Before
you run it, copy ~/.claude/settings.json aside (show me the backup path) so I can undo it. Then run
`~/.atrium/bin/atrium hook install`, or tell me to use the board: the **rooms** tab, the claude row under runners,
its **hooks** chip, then **wire it** on each row. Both write the same entries. `atrium hook status` lists which hooks
are wired. The command also keeps its own copy of the old file beside it, named settings.json.atrium-<time>.bak,
and prints the path when there was a settings.json to copy. On a machine with none it prints only
`wrote <path>`. `hook status` then lists `Stop` as not wired. That is expected: Stop is optional and
`hook install` leaves it out. When step 5 already wired them it says nothing was written. After it runs, show me the
diff of settings.json against my backup. `atrium hook uninstall` takes atrium's entries out again.
From then on every new Claude Code session on this machine reports to the board. Its tool calls pass the gate only
when atrium launched it or it joined, unless ATRIUM_PERM_GATE=on gates every session. Board-wide auto mode is on in a
fresh install, so the gate records calls and approves them without asking. Turn it off on the board to be asked.
A session already running may pick the hooks up at once or only after a restart, depending on the Claude Code
version. If atrium is not running, the hooks fail open: Claude keeps working as if atrium were not there.
Then tell me to go to the **perms** tab and press **import rules from claude**. That turns the allow and deny lists I
already have into standing rules, so the gate does not ask me about things I already trust.
Optional, and only if I say yes: set statusLine in ~/.claude/settings.json to a command entry whose command is the
installed binary's path followed by ` statusline` (for example `~/.atrium/bin/atrium statusline`). It draws Claude
Code's status line and posts the session's context and usage percents to the card. `atrium hook install` does not
write it. If I already have a statusLine, show it to me and ask before replacing it. No bash script or jq is needed.

STEP 7: PROVE IT WORKS
- Start a new Claude Code session in some scratch directory (not the atrium repo) and ask it to list the files.
  Confirm a card appears on the board for it. A session I start myself is not gated by default (step 6), so expect
  no permission request for it.
- Launch one agent under atrium so atrium owns its terminal: either the board's **+ new agent** button or
  `~/.atrium/bin/atrium launch --cwd <scratch dir>` (`atrium launch --help` for the flags, the runner defaults to
  claude). Confirm I can open its terminal in the browser and type into it.
- Tell me two defaults of a launched claude session before I rely on one. It starts with `--strict-mcp-config`, so
  none of my MCP servers, plugins or claude.ai connectors are loaded in it (the claude row under runners on the
  **rooms** tab holds its arguments). And at 200k tokens of context atrium hands it off, clears it and wakes it
  again. The limit is `context_limits` in settings, and the model's own window is the real ceiling.
Report what I should see at each point.

STEP 8: THINGS I MUST KNOW
- Stop atrium with `atrium stop`. Never kill it with taskkill/kill: with the pty_host setting off the room owns the
  agents' terminals, and killing it ends every running agent at once. With the setting on, the default, `atrium stop`
  leaves running agents in the pty host for the next room to pick up, and `atrium stop --runners` winds them down too, giving
  them time to finish. The hub holds no work, so ctrl-c in its terminal is fine.
- `atrium stop` and `atrium launch` take `--url`, and `atrium backlog` takes `--board-addr`, when atrium is not on
  the default ports.
- The board has no login. It binds loopback on purpose. Do not expose port 7778 to a network. If I want it from my
  phone or another machine, docs/fabric/overlays.md covers zrok and OpenZiti.
- A second machine joins as a room: on this machine `atrium rooms add <name>` prints a one-time join string, good
  once and for an hour. On the other machine run `atrium room join <string>` the first time and `atrium room` after.
  See docs/fabric/hub-and-rooms.md. docs/join-atrium.md is a prompt like this one for the other machine.
- State lives in ~/.atrium (the room's database, atrium.db, is there). Deleting it resets everything.
- Atrium does not start at logon unless I ask it to. `atrium run` installs no logon task, LaunchAgent or user unit.
  If I want one later, scripts/atrium-service.ps1 (Windows) and scripts/atrium-service.sh (macOS and Linux) take
  install, uninstall, start, stop, restart and status. Do not run them now.
- To undo step 6: `atrium hook uninstall` takes atrium's entries out and leaves the rest of settings.json alone.
  Copying the backup from step 6 back over ~/.claude/settings.json also works, and drops anything else I changed in
  that file since. To remove the rest: `atrium stop`, then delete ~/.atrium/bin, and
  ~/.atrium if I want my state gone too.

STEP 9: REPORT
Give me a short list: each step, passed or failed, and for any failure the exact error and what you think caused it.
Then list anything in README.md or the docs that was wrong, unclear or out of date, so I can send it back to the
author.

RULES FOR YOU WHILE DOING THIS
- Do not edit any file in the atrium repo.
- Do not change any setting outside atrium except Claude Code's settings.json in step 6, and only after the backup.
- Do not open any port beyond loopback.
- If a step fails, stop at that step and tell me. Do not improvise workarounds that touch my system.
```

## What the prompt was checked against

Every command and name in it was read against the code, so it is safe to hand over as it stands.

- Ports 7777, 7778, 7779 and 7781: `internal/cli/atrium_defaults.go`.
- `atrium version`, `atrium stop`, `atrium launch`, `atrium rooms add`, `atrium room join`, `atrium hook install` and
  `atrium hook status` all exist. `atrium launch` defaults to the claude runner and takes `--cwd`.
- `atrium statusline` is the status line (`internal/cli/statusline.go`). Provisioning sets `statusLine.command` to
  `<atrium exe> statusline`, and `atrium hook install` leaves `statusLine` alone.
- `atrium hook status` lists `Stop` as not wired after an install. Stop is the one optional hook
  (`internal/base/claudeconf/hooks.go`), so `hook install` leaves it out.
- `atrium hook uninstall` takes atrium's entries out. `atrium hook install` keeps a `settings.json.atrium-<time>.bak`
  copy as well.
- `atrium run` installs no logon task. The scripts in `scripts/` do, and each has an `uninstall`.
- The board menu is **rooms** (the tab), the claude row under runners, its **hooks** chip, and **perms**, then
  **import rules from claude**. The launch button is **+ new agent**.
