# scripts/

Everything that is not the Go binary: the test and CI runners, the board checks, release and packaging, room
provisioning, sg4's live start, stop and deploy scripts, and seed data. Read a script's header before running it.
Most take `-WhatIf`, `-Check` or a dry run by default.

## Tests and CI

- **`test.sh` is the one way to run Go tests**, for a person and for CI. `unit` (the default), `all` adds
  `-tags integration`, `full` adds `-tags integration,git`, `tags a,b` adds `-tags a,b`. A file named
  `*_integration_test.go` starts with `//go:build integration` and does not compile without the tag. CI is the only
  place integration tests run as a matter of course.
- **A board unit on `flaky-suite.json` that fails its shard and passes alone on the retry is a PASS, marked and never
  clean.** `test-board-sharded.js` exits 0 and prints `PASSED ON RETRY (slow or stalled, first try failed)` with the
  first-try error and both timings, and the flaky board jobs give their units that one retry. `ci.sh` writes
  `retried.tsv` and a summary section, `ci-rollup.js` and `ci-flake-ledger.js` list it. An unlisted unit that passes
  on retry is `LOAD`, listed the same way, not clean, and passes the run. A unit that fails both tries still fails.
  `test-board-sharded-retry.js` pins it.
- **`flaky-sync.js <run id>` keeps `flaky-suite.json` to the tests that failed in the last 15 main runs.** It records the
  run's failed jobs in `flaky-jobs.jsonl` (from the `failing-tests` artifact `ci-rollup.js` uploads, else the job list and
  logs), adds and removes entries by text edit, and logs each move in `flaky-history.md`. `--dry-run` writes nothing, and
  `test-flaky-sync.js` pins it.
- **`flaky-suite.json` is empty until a test fails in CI, and the flaky jobs run only while it has entries.** With no
  entries `ci-select.sh` prints `false` for every `flaky_<os>_<go|playwright>` job (`FLAKY_SUITE_FILE` points it at another file), `ci.yml`
  skips the six flaky jobs, and the check jobs still start because a skipped need is not `failure`. `flaky-sync.js`
  adding an entry turns them on again. `test-ci-select.js` and `test-flaky-sync.js` pin both cases.
- **A unit test is under 10ms.** `unit-budget.go` prints each test over 10ms and fails the run on one over 20ms
  that is over 20ms again when run alone, which it marks `load` when it is not. The fix is to move the test into an
  integration file, not to raise the number.
- **Every run is kept** under `build.claude/test-runs/` (the raw `-json` stream and a table, slowest first), so the
  time of a test is never a reason to run the suite again.
- **A manual dispatch can run one os and one suite.** `scripts/ci-select.sh --os all|ubuntu|macos|windows --suite
  all|go|ui` picks the groups, the workflow's `select` job calls it and each job's `if:` and matrix read its outputs.
  Groups named `flaky-board*` or `board*` are ui, every other group is go (`go-checks-visual` included). A push runs
  all. `ci-notify.sh --expected-skipped N` does not count the N jobs the selection skipped as red, any other skip is
  still red. Example: `gh workflow run ci.yml --ref main -f os=windows -f suite=ui`. `test-ci-select.js` pins it.
- **`ci.sh` holds all of CI's logic.** `.github/workflows/ci.yml` only checks out, installs Go and node, and calls it.
  It runs on Linux, macOS and Windows with Git Bash, so nothing in it may assume a tool Git Bash lacks. `--only` runs
  one step and `--list` names them. `--group` runs one workflow job's steps: `go-test-1` and `go-test-2` are the Go
  suite in two halves (daemon cut by test name), `board-1` and `board-2` the gating board units in two halves by
  `board-suite-weights.json`, `go-checks` the rest including the small checks, which run once on the linux job.
  `go-test` and `board` are each whole. The flaky suite is `flaky-go` (Go, no node) and `flaky-board`
  (node and playwright, no Go): the flaky board units and check scripts in one job. `go-checks-visual` and `go-all` merge go-checks, board-visual and (go-all)
  the whole go-test into one job, to use fewer runners. A `board-visual` failure is recorded but never fails the exit
  status. The board groups install no Go. `board-1-visual` is board-1 plus board-visual, `race-board-2` is board-2 plus
  go-race, `build-board-1` is board-1 plus go-build: they balance the ubuntu and windows jobs, and the last two install Go.
  status. `ci-linux.sh` runs it in docker as a non-root user with no pwsh.
- **CI ends by checking the tree is as it was.** A test that rewrites a tracked file or leaves a new one fails it.
- `test-time-guard.sh` prints `WARN PACKAGE` for a package over 60s and `WARN TEST` for a test over 5s, or over the
  ceiling on its line in `test-time-allow.txt`. It always exits 0: speed is not a functional check. `ci.sh` runs it as
  its own step and puts the WARN lines in `time-guard.log` and `summary.md`.
- **`lint.sh` runs staticcheck and errcheck, pinned, and fails on any finding.** It runs for linux and again for
  windows, with tags `integration,git`. Windows findings that predate the run sit in `lint-baseline-windows.txt`, a line
  is `file: check: message` with no line number, and a line that no longer occurs fails too, so delete it.
  `lint.sh ./pkg` checks only those packages (`test-touched.sh` does). `errcheck-excludes.txt` lists the calls whose error cannot matter. `ci.sh` runs it as the `lint` step.
- `check-imports.go` pins the Go import graph to the layer table in the file. A new edge or a package with no row
  fails it, and `ci.sh` runs it in `go-build`.
- `check-test-globals.go` fails on a `_test.go` file assigning a package-level var. Hooks, delays and clocks belong on
  the struct that uses them.
- **`test-touched.sh` is what a worker runs before handing back**: the Go packages, headless units and node tests
  its diff touched, each with the reason it was picked (`test-touched-plan.js` makes the plan,
  `test-touched-selftest.js` checks it). A touched package runs with every build tag its test files carry except
  `git`, which only `ATRIUM_TEST_GIT=1` adds (CI runs it in `test.sh full`), and the run fails when one of its test
  files needs another tag the run does not pass. The whole board suite is for after landing: `check-board.sh`,
  `test-board-headless.js` and `test-board-sharded.js` refuse a full run without `FULL_SUITE=1`.
- **A script that starts a full browser (`executablePath`, `channel`, headed) loads `lib/no-logon-probe.js` first.** On
  Windows each fresh profile otherwise makes one failed logon, and ten lock the account. The default headless shell makes
  none. `test-no-logon-probe.js` pins it. `room-toolchain.ps1` preloads the same file into every node of a Windows room's
  account (`NODE_OPTIONS`), for the scripts a card writes itself. Deleting it from `~/.atrium/toolchain` without clearing
  the variable stops every node there.
- `check-board.sh` syntax-checks the board, which nothing else parses before a browser does. `check-powershell.ps1`
  checks every `.ps1` parses, Windows job only. The `test-*.ps1` files are tests of scripts and run on Windows only.
- **`merge-check.ps1` is every check a merge needs**, and refuses a branch that adds a `CLAUDE.md`. Those are
  untracked links into dotagents. `new-worktree.ps1` links them into a new worktree, and `setup-merge-worktree.ps1`
  makes the worktree merges happen in, so the main checkout is not locked.

## Rules for the scripts that touch a running atrium

From `scripts/live/README.md`, and they hold for anything here that stops or swaps atrium:

- **A kill is not a stop.** Stop a room with `POST /v1/shutdown` or `atrium stop`.
- **Match a process by its directory and subcommand, never by image name.** `atrium.exe` is also the binary every
  Claude Code hook runs, several times a second.
- **Swap a binary by two renames, never a copy over the live name.**
- **Run stop and start from a shell atrium does not supervise.** A room stopping takes the scripts in its terminals
  with it.
- **The live scripts RUN from a deployed copy**, not from this checkout. After a change lands,
  `install-live-scripts.ps1` copies them over.
- **A hub-only deploy asks `hub-restart-gate.ps1` first**, which waits until no board is in use. Exit 0 is go, 3 and 4
  are do not restart.

## Credentials

**Atrium holds the name of a command and never a credential.** A source (`sources/`) is an argv and an interval, and a
notify command (`notify/`) gets four fields in its environment and stdin, never a token in its argv. Neither may print
a token.

## Release

`cut-release.sh` is a dry run unless `--execute`, and each refusal has its own exit code, which `check-release.sh`
asserts. `release.sh` builds every platform and hashes the results. The `package-*` scripts build the installers from
that.

`make-release.sh prepare <ver> --execute` makes the version commit on the current branch, by hand, and it reaches main
by a normal merge. The ci-loop `release <ver>` verb refuses unless origin main's head has that VERSION, the tag is new,
`ci.yml` succeeded on that sha and no commit message since the last tag, the notes or the tag name an AI vendor or
attribution, then signs the tag (`git tag -s`) in the loop user's shell and pushes it, which starts `release.yml`. The
`make-release` workflow only publishes a tag that already exists. No workflow opens or merges a PR.

The ci-loop `push <name>` opens its PR from text the sender writes first: `.uncommitted\ci-loop\inbox\<request>.pr.md`,
before the `<request>.txt` file. The first line is the PR title and the rest is the description, in plain words: what
changes for clint and why. The loop refuses, and pushes nothing, when the file is missing, when the title names a file,
a script, a path or one of the branch's commit subjects, or when there is no description. After the title the description has `Features:`, `Changes:` and `Bugs fixed:`
sections of bullets, an empty section left out and at least one present. It holds no other prose, no "How it was
checked" line, and is at most 500 words, and the loop refuses anything else with the rule it broke. A branch with no
open PR is also refused, and nothing is pushed, while another open PR to main has a `batch-*` head. A branch that already has an open PR needs no file.

## The layout

| | |
| --- | --- |
| `test.sh` / `unit-budget.go` / `test-time-guard*.sh` / `ci-report.go` | running the Go suite, and its budgets |
| `ci.sh` / `ci-linux.sh` | everything CI runs, and the same on Linux in docker |
| `check-*.{sh,js,ps1,go}` | checks that no compiler makes: the board, skins, titles, PowerShell, test globals |
| `test-*.js` / `shoot-*.js` / `measure-*.js` / `board-*` | board tests, screenshots, measurements, the sharded suite |
| `merge-check.ps1` / `new-worktree.ps1` / `setup-merge-worktree.ps1` | merging, and worktrees with their `CLAUDE.md` links |
| `install-git-hooks.ps1` | the `post-merge` hook that runs `atrium merged`, never failing a merge |
| `provision-room.ps1` / `room-*.ps1` | making a machine a room over ssh: toolchain, account, folders, gate, spec, start, check |
| `room-auth.ps1` / `room-auth-rooms.json` | one claude token per room, written to its `~/.atrium/room-auth/env` over ssh stdin |
| `live/` | sg4's own start, stop and deploy scripts. Its README is the rules |
| `release.sh` / `cut-release.sh` / `publish-release.sh` / `package-*` | building and publishing a release |
| `scrub-history.go` / `land-history.go` | rewriting messages and authors before a push to GitHub. Never pushes |
| `backlog-*.ps1` | the backlog's file layout |
| `sources/` / `notify/` / `recognisers/` | example sources and notify commands, and the recogniser rows a hub seeds |
| `atrium-service.*` / `atrium-autostart.ps1` / `start-atrium.ps1` | running atrium as a scheduled task or service |
