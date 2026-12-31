# scripts/live: running atrium on sg4

These are sg4's own scripts for starting, stopping and deploying atrium. They live in the repo so they are reviewed
and versioned, and they RUN from `C:\Users\claude\.atrium2\scripts\`. After a change here lands on `claude/main`,
copy them over with:

```powershell
pwsh -File D:\git\github\dovholuknf\atrium\scripts\live\install-live-scripts.ps1
```

## What runs on sg4

| Process | Binary | Ports | Directory |
| --- | --- | --- | --- |
| the hub (`run --no-room`) | `C:\Users\claude\.atrium\bin\atrium.exe` | board 7778, link 7779 | `.atrium2\hub` |
| the claude-sg4 room | the same binary | board 7781, agents 7777 | `D:\atrium\claude-sg4` |
| the sg4-control room (`--isolated`) | `C:\Users\claude\.atrium\ctl-bin\atrium.exe` | board 7791, agents 7787 | `D:\atrium\sg4-control` |

Each room folder holds `config` (keys, database, scrollback and the rest the room keeps beside its database), `logs`
(`room.out`, `room.err` and the newest 20 kept) and `cards` (card homes, unless the room's `card_root` names another).

The board you open is the hub's, http://127.0.0.1:7778. It shows every room, including the ones on m1mini and sg3,
which run on their own machines and are not started or stopped by anything here.

sg4-control has its own binary so that a claude-sg4 deploy, which matches processes by the `.atrium\bin` directory,
never stops it. That binary, `.atrium\ctl-bin`, is pinned on purpose and updated by hand, so deploys do not refresh it.

## Rebooting Windows

Nothing starts atrium at boot. Run every command below from a plain PowerShell window, not from a terminal inside
atrium: a room stopping takes the scripts running in its terminals with it.

Before the reboot:

```powershell
pwsh -File C:\Users\claude\.atrium2\scripts\stop-atrium.ps1
```

It asks claude-sg4 (and sg4-control first, only with -Control -IKnowItKillsMyShell), to wind down (runners are parked and what to reopen is saved), forces each one
only after its restart_wrap_wait_s plus 45 seconds, and then stops the hub. Rooms on other machines lose the hub until it is back. Their runners
wait on the backoff they already have and reattach by themselves.

After you log in again:

```powershell
pwsh -File C:\Users\claude\.atrium2\scripts\start-atrium.ps1
```

It starts the hub, then claude-sg4 (sg4-control too unless -NoControl), and leaves alone any of them that is already running. Then open
http://127.0.0.1:7778 and resume the cards you want back. The orchestrator is on sg4-control.

Both scripts take `-WhatIf`, which says what they would do and does nothing.

## The scripts

| Script | What it does |
| --- | --- |
| `start-atrium.ps1` | Hub, claude-sg4, sg4-control and the remote rooms. Exits 1 if sg4-control does not answer on 7791 or a remote room does not come back on the hub. `-NoControl` and `-NoRemote` skip them. |
| `start-atrium-remote.ps1` | Each remote room the hub does not list (sg3, sgg, sgg-zrok, m1mini), started over ssh. `-Rooms` picks some. |
| `stop-atrium.ps1` | claude-sg4, hub. sg4-control too, first, only with both `-Control` and `-IKnowItKillsMyShell`. |
| `start-atrium-hub.ps1` | The hub alone. |
| `start-atrium-room.ps1` | The claude-sg4 room alone, when the hub is up and the room is not. |
| `start-atrium-control.ps1` | The sg4-control room alone. `-Join '<join string>'` on its first run on a machine. |
| `build-deploy.ps1` | Build from a clean `claude/main` with the commit stamped in. |
| `deploy-hub-only.ps1` | Swap the binary and restart the hub. Rooms are not touched. |
| `deploy-ready.ps1`, `deploy-batch.ps1` | Restart the room on a new build when the board is idle. Both first print the hub's deploy queue and save it as `DEPLOY-QUEUE.md` for HANDOFF. |
| `maintenance-window.ps1` | Hold the room restart for a window. |
| `install-live-scripts.ps1` | Copy this directory over the live copies. |
| `cutover-room-layout.ps1` | Once: stop everything, `atrium room move` both rooms under `D:\atrium`, install, start. |
| `live-common.ps1` | Shared paths and functions. Dot-sourced by the others, never run alone. |

## Rules every script here keeps

- **A kill is not a stop.** A room owns a pseudo terminal per runner, and killing it ends every runner at once. Stop a
  room by `POST /v1/shutdown`, as `stop-atrium.ps1` does, or with `atrium stop`.
- **Match a process by its directory and subcommand, never by image name.** `atrium.exe` in `.atrium\bin` is also the
  binary every Claude Code hook runs, several times a second. Stopping by name stops the hooks in flight.
- **Swap a binary by two renames, never a copy over the live name.** `Install-Atrium` in `live-common.ps1`.

## Known leftovers

- The scheduled task `atrium2-watchdog` points at `C:\Users\claude\.atrium2\start-atrium2.ps1`, which no longer
  exists. It starts nothing. Boot autostart is shelved, see `docs/release/packaging.md` before adding one.

## Refusing to run under a room

`atrium-deploy.ps1`, `deploy-batch.ps1`, `stop-atrium.ps1` and every `start-atrium*.ps1` refuse, even under `-WhatIf`,
when an ancestor process is an atrium room (matched by command line, never image name). Run them from a terminal that
is not under atrium, such as a fresh `wt.exe` window. The check is `refuse-supervised.ps1`, and
`test-refuse-supervised.ps1` tests it with fake processes. sg4-control is in no default and takes both `-Control` and
`-IKnowItKillsMyShell`, or neither.

It also refuses from inside a job object that holds a room and no desktop (no terminal or shell), which catches a
process whose parent has already exited. Not from any job: on sg4 the whole interactive session is one job. The start
scripts start the hub and rooms with `Start-Jobless` in `live-common.ps1`: as the scheduled task `atrium-live-<tag>`
when the shell is itself in a job (run once now, hidden, no trigger, deleted once its run begins, so never a boot or
logon entry), then through WMI when the task does not run (breakaway only leaves the innermost
job, so a room started from a terminal tab stayed in the tab's job, and on 2026-11-09 a WMI start from a card still left
the deployed sg4-control in that card's job), else with
`CREATE_BREAKAWAY_FROM_JOB`. The process starts in its root folder, never the caller's, and writes its own logs
(`--log-dir`: `hub.out` and `hub.err`, `room.out` and `room.err`), with no shell redirect. It says when the result is
still in a job. `test-start-jobless.ps1` covers it.

A room that answers a stop with 409 (its pty host would die with it) is never stopped with --runners by these scripts on their own. The stop fails, says how many runners are held and nothing has changed. Pass -KillRunners to deploy-batch.ps1, atrium-deploy.ps1 or stop-atrium.ps1 to end them anyway. test-stop-room-409.ps1 covers it.

## A target already on the build is left alone

`atrium-deploy.ps1` and `deploy-batch.ps1` ask the hub what each target runs (the hub's own commit from its deploy
queue, a room's from its connection) and never restart one that already runs the build. `-Control` alone therefore
deploys only sg4-control once the hub and the rooms are current, and `-Rooms ... -Control` in one call does the control
room last with the hub restarted at most once. A target the hub cannot place is deployed. `test-deploy-current.ps1`
and `test-deploy-batch-preflight.ps1` cover it.

## ssh routes to remote rooms

`atrium-deploy.ps1` reaches a remote room by its bare name first, then `<room>.atrium`, which rides the hub and works
when the bare name times out or does not resolve. It says which route answered and uses it for every later ssh and scp
call to that room. A room is "offline" only when neither route answered. `Resolve-SshRoute` in `live-common.ps1` does
the choice and `test-ssh-route.ps1` tests it with a fake probe, under Windows PowerShell 5.1 or pwsh 7.

The bare probe is capped at 10s with no retry. On mac the swap runs detached (nohup) and writes
`~/.atrium/deploy-swap.out`, because over .atrium the ssh session dies with the room. On Windows the swap runs in the
session and a dropped session is no verdict, so the hub decides. Either way the deploy waits on the hub for the room.

### Which ssh user a room needs

`atrium-deploy.ps1` reads each room's login from one place: `ssh_user` on the hub's room record when it has one, else
`scripts/live/room-ssh.json` (`{ "sgg": { "user": "localai" } }`), else ssh's own choice. The user goes on every
candidate, so sgg is tried as `localai@sgg`, then `localai@sgg.atrium`. A host that answers and rejects the key is
reported as `failed - ssh refused as <user>`, not offline. The connect allows 25s because a cold connect to sgg takes
about 10s.

sgg-zrok is a second room on sgg, so its row in `atrium-deploy.ps1` carries `SshName = 'sgg'` and it is reached, user
included, by sgg's name and never its own.

agent-ubuntu is a WSL distro on claudevm, so its row carries `SshName = 'claudevm'` and `Wsl = 'agent-ubuntu'`. scp puts
the build in the VM's home, and every later command runs in the distro through `wsl` (`ConvertTo-WslCommand`).
The swap runs there as a systemd user unit, because WSL kills a nohup child as soon as the `wsl` call exits.

sg4vm is the Windows room on claudevm itself, so its row carries `SshName = 'claudevm'` too. Its binary and store are
on D:.
