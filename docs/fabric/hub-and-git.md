# The hub and git

Status: built. How atrium moves code between cards, rooms, the hub and GitHub today, and why it is built that way.
The long designs are `docs/fabric/hub-forge-design.md` (the hub's store, pushes, the pass-through, the lookup) and
`docs/fabric/git-sync-design.md` (the `git_repos` mirror, sync and collect). This page links to them rather than
repeating them.

The four diagrams are hand-written SVG in `docs/fabric/hub-and-git/`, in the operator's slide style. Edit the SVG
itself. There is no generator.

![Rooms keep the work. The hub keeps finished work.](hub-and-git/01-rooms-keep-the-work.svg)

## The ethos

Each rule below is there because something broke, or would have, without it.

- **Rooms dial out, and nothing dials a room.** Every byte of git between a room and the hub rides a connection the
  room dialled: the link's `git` kind for the room's fetches and pushes, the data pool for the hub's sync and collect.
  So no room listens on a port for git, and a hub restart is a room noticing a closed socket and dialling again
  (`internal/link/AGENTS.md`, decision 17 in `docs/fabric/hub-decisions.md`).
- **The room is the stable thing and the hub is the disposable thing.** The hub is the half that changes all day, so
  stopping it must cost nobody a session. Sessions, terminals, agents, clones and worktrees all stay on the rooms.
  Decision 19 gave the hub the integration branches, which reversed "the hub holds no work", and kept the property
  that sentence protected: a hub that is down means nothing lands, and every card carries on.
- **The hub holds only what it must.** Its own `main`, `claude/main`, the branches rooms pushed, and the rows that
  say who pushed what and what is queued to land. It is not a mirror of every repository and it keeps no copy of
  work in progress. A forge branch is fetched only when a card asks for it (`hub-forge-design.md` 3.5).
- **Finished means pushed to the hub.** A feature that is only on a room is not finished. Rooms push a branch when it
  is done, and the change record's "Pushed" line reads the hub's push log, not a forge.
- **Work in progress is reached live, or not at all.** A fetch of a room's branch through the hub is passed through to
  that room and stored nowhere. When the room is off, the answer is `503 <room> is not connected`, never an old copy.
  The one standing copy is the `git_repos` mirror's collect of a room's `claude/*` into `refs/rooms/<room>/`, which
  feeds the hub machine's checkout (`git-sync-design.md` 7).
- **Plain git rules.** Branches under their normal names, no force push, a non-fast-forward refused, and the first
  card to push a branch owns it. A second pusher is refused as on any git server. No two branch names may differ only
  in case, because a ref is a file on an NTFS disk.
- **An agent never moves an integration branch and never reaches origin.** A card pushes its own `claude/<id>` to the
  `hub` remote and asks the merge queue. The hub moves `claude/main`. Only the operator moves `main`, and only the
  operator's own push puts anything on GitHub.
- **No single wall holds the push rule.** The operator's tool hook allows `git push hub <branch>` only when `hub`
  resolves to atrium's forwarder. The room's forwarder is the only place a card's push can go and carries the card's
  token. The hub's rules run before git sees the push. A hook that matches command text is not a wall on its own
  (`git-sync-design.md` 1), so the other two are.
- **Storage failure halts rather than degrades.** A hub whose `hub.db` breaks stops, as a room does. A hub that kept
  going without knowing who owns a branch or what is queued would land the wrong thing. The work is on the rooms, so
  the halt costs little (`internal/hubstore/AGENTS.md`).
- **The hub never runs a repository's code.** It merges with `git merge-tree --write-tree` in its bare store, with no
  checkout and no hook from the repository. Tests run on a room, which already owns processes and toolchains.

## What lives where

![What lives on a room, the hub and GitHub](hub-and-git/02-what-lives-where.svg)

| Where | What | Who writes it |
| --- | --- | --- |
| a room's clone | `<scm>/<host>/<owner>/<repo>`, with remotes `origin` (the forge) and `hub` | the operator, or `atrium_git_clone` |
| a card's worktree | `<repo>-worktrees/<id>` on `claude/<id>`, cut from `claude/main` | the card |
| what a room serves | its `claude/*` and its live cards' branches, never `claude/main`, `hub-main` or the clone's defaults | the room's own configuration (`gitsync/served.go`) |
| the hub's store | bare repositories at `<git.store>/<host>/<owner>/<repo>.git` | see the refs below |
| `main` | the hub's own, seeded from the forge's default branch once | the operator, `atrium merge land`, or the forge while nobody else wrote it |
| `claude/main` | the integration branch, the only branch a room syncs from the hub | the merge queue, or the operator |
| `claude/<id>` and other branches | finished work, pushed | the card that first pushed it, then that card's successors |
| `refs/atrium/merge/<n>` | a merge request's candidate | the hub |
| `refs/forge/<branch>`, `refs/atrium/pr/<N>` | a forge branch a card asked for, a PR's head | the hub, fetching from the forge |
| `refs/rooms/<room>/claude/*` | a `git_repos` mirror's collect of a room's branches | the hub, every five minutes |
| `hub.db` | the push log, the merge queue and its lands, the rooms | the hub (`internal/hubstore`) |
| GitHub | `origin/main`, PRs, CI | the operator's own push |

A card reaches the hub at `http://127.0.0.1:<agent port>/git/hub/<host>/<owner>/<repo>.git`, its room's forwarder.
The room sets the card's token in the card's git environment, scoped to that URL with `http.<url>.extraHeader`, so a
fetch from any other remote never carries it. `atrium_git_url` answers which source has a branch and gives the URL.

## How a change moves

![How a change gets from a card to GitHub](hub-and-git/03-a-change-moves.svg)

1. **Commit.** A card works in its own worktree on `claude/<id>`, cut from `claude/main`. Nothing leaves the room.
2. **Push.** `git push hub claude/<id>`, or `atrium_git_push`. The room's forwarder deletes any card header the client
   sent and sets its own, then forwards over the link. The hub decides the push before git sees it
   (`gitsync/receive.go`, `receive_rules.go`): who is pushing, ref names, case collisions, a stale old sha, branch
   ownership, and no card push to `main`, `claude/main`, a tag or a delete of a branch it did not push. Then git's own
   fast-forward check runs, and the push log gets a row naming the room and the card. A push to `claude/main` from a
   card is refused with "only the operator and the merge queue move claude/main. push your branch and run atrium
   merge".
3. **Ask.** `atrium_merge request` (or `atrium merge`). The hub refuses a branch that is not `claude/*`, is not in its
   store, or is not at the sha asked. One queue per repository, one request at a time, in order. The hub computes the
   merge in its bare store and keeps the candidate at `refs/atrium/merge/<n>`.
4. **Test.** One room, the merge room (the `merge_room` setting, else the room on the hub's machine), fetches the
   candidate into a repository of its own and runs `bash scripts/test-touched.sh` on it. Red goes back to the
   requester with the failing tests. A conflict starts one merger card, whose own request then lands by the clean path.
5. **Land on `claude/main`.** On green the hub moves `claude/main` to the candidate with `update-ref`, from the base it
   tested and only that base, under the lock every push holds. A tip that moved meanwhile is a refusal, never a lost
   commit. On a `git_repos` mirror, the hub machine's checkout is fast-forwarded with it. The branch is deleted on the
   hub and on the rooms, and the requester and its launcher hear `merged <sha>`. Rooms take the new `claude/main` at
   their next sync.
6. **Reach origin.** Only the operator does this. `atrium merge land` cuts one commit on the hub's `main` with
   `claude/main`'s tree, operator only and never automatic, and putting it on the forge is the operator's own push.
   For atrium itself that push is `scripts/ci-loop/push-to-github.ps1`, which runs in the operator's own shell with
   the operator's GitHub login and takes one-line requests from an inbox. `push <name> [<onto>]` makes one commit on
   `origin/<onto>` (default `main`) with every file that differs in `hub/claude/<name>`, force-pushes it to
   `origin/<name>`, and opens a PR to `main` with auto-merge, unless it edits CI. A branch that mixes CI and other
   files is split into `origin/<name>-ci`, CI only and a PR without auto-merge, and `origin/<name>`. The PR text is
   written to `<inbox>/<request>.pr.md` before the request file, its first line the title and the rest the
   description. Without it nothing is pushed. No agent holds a forge credential, and nothing in atrium writes to a
   forge (`internal/link/AGENTS.md`).

## When something is down

![When a room, the hub or hub.db fails](hub-and-git/04-when-something-is-down.svg)

| | Stops | Keeps going | Comes back |
| --- | --- | --- | --- |
| a room | its work in progress (`503 <room> is not connected`), its cards (drawn dimmed from the hub's cache), merges if it is the merge room | what it pushed, `claude/main`, every other room | on attach the hub syncs it and collects from it |
| the hub | pushes, merges, a new `claude/main`, messages and launches across rooms | every session, clone, worktree and commit on the rooms, and each room's own board on `:7781` | rooms redial, and every attach syncs and collects |
| `hub.db` | the hub halts: no push log, no merge queue | rooms it already knew stay attached from memory, and git refs are atomic, so a ref is at its old sha or its new one | a snapshot every ten minutes, kept in tiers for a month (`atrium backups`) |

A merge room or a hub git that is broken holds the queue and refuses nobody. The request is queued again with the
reason shown, and the queue moves when the room is back (`internal/gitsync/merge.go`).

## Read next

- `docs/fabric/hub-forge-design.md`: the store, the push rules, the pass-through, the lookup, and the operator's
  interview answers behind them.
- `docs/fabric/git-sync-design.md`: the `git_repos` mirror, sync and collect, and the transport over the link.
- `docs/fabric/hub-decisions.md`: decisions 11, 17 and 19.
- `internal/gitsync/AGENTS.md`, `internal/hubstore/AGENTS.md`, `internal/link/AGENTS.md`: the invariants in code.
