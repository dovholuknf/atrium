#!/usr/bin/env bash
# Syntax-check the board's JavaScript, and everything else about the board that
# no compiler is going to notice.
#
# The board is an HTML file, a stylesheet, and about two dozen plain scripts
# loaded in order, and nothing parses any of it until a browser does. A syntax
# error therefore shipped once as a blank dashboard with one line in a console
# nobody had open, and the error pointed at whatever token came after the
# mistake rather than at the mistake.
#
# The specific way it happened is worth knowing, because it will happen again:
# an HTML comment written INSIDE a JavaScript template literal, containing a
# backtick. The comment is not a comment to the JavaScript parser, so the
# backtick ended the string and the rest of the file parsed as nonsense.
#
# THE SCRIPTS SHARE ONE GLOBAL SCOPE. They are classic scripts on one page, not
# modules, so a function declared in one is callable from all of them and the
# load order in the head is the order the code runs in. Two things follow, and
# both are checked below: the order matters, and the right thing to parse is
# the CONCATENATION rather than any one file.
#
# Run by hand, and by CI, which does nothing but check out and call this.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
web="$here/internal/api/web"
page="$web/index.html"
css="$web/board.css"
sw="$web/sw.js"

if ! command -v node >/dev/null 2>&1; then
  echo "node is not on PATH, so the board's script cannot be parsed." >&2
  echo "this check is skipped rather than failed: it is a lint, not a build step." >&2
  exit 0
fi

# EVERY BOARD FILE AND EVERY UNIT IS IN A BUCKET. scripts/test-buckets.json says which page or surface owns each, and a new
# file outside one fails here, before the suite, because the touched-file planner would otherwise have to guess about it.
node "$here/scripts/check-test-buckets.js" || exit 1

# THE WHOLE SUITE IS FOR AFTER LANDING. Its headless run is most of a quarter of an hour, and before handing back a
# worker runs scripts/test-touched.sh, which runs only what the diff touched. Whoever lands runs this with FULL_SUITE=1.
# HEADLESS_UNITS=a,b runs these checks with just those headless units, and SKIP_HEADLESS=1 with none, so both stay
# allowed.
if [ "${FULL_SUITE:-}" != "1" ] && [ -z "${HEADLESS_UNITS:-}" ] && [ "${SKIP_HEADLESS:-}" != "1" ]; then
  echo "check-board.sh runs the whole board suite, and refuses to without FULL_SUITE=1." >&2
  echo "before handing back, run scripts/test-touched.sh, which runs what your diff touched." >&2
  echo "the whole suite runs after landing: FULL_SUITE=1 bash scripts/check-board.sh" >&2
  echo "a few headless units: HEADLESS_UNITS=a,b bash scripts/check-board.sh" >&2
  exit 2
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# The load order, read off the page. This is the new invariant: the page used
# to assert "exactly one script block", and what replaces it is that the head
# names the js files, in an order, and that every file on disk is named exactly
# once. A file added to `js/` and not referenced is dead code that looks live.
# A file referenced twice runs twice, which for this code means every listener
# bound twice and every keystroke sent twice.
grep -o 'src="/js/[A-Za-z0-9_-]*\.js"' "$page" | sed 's|src="/js/||; s|"||' > "$tmp/order.txt"

if [ ! -s "$tmp/order.txt" ]; then
  echo "index.html references no scripts under /js/. the check itself is broken," >&2
  echo "or the board was put back into one file without telling this script." >&2
  exit 1
fi

dupes=$(sort "$tmp/order.txt" | uniq -d)
if [ -n "$dupes" ]; then
  echo "these scripts are referenced more than once, so they would run twice:" >&2
  echo "$dupes" >&2
  exit 1
fi

( cd "$web/js" && ls *.js ) | sort > "$tmp/ondisk.txt"
# walk.html is a second page with its own scripts: a file only it loads is not dead.
grep -o 'src="/js/[A-Za-z0-9_-]*\.js"' "$web/walk.html" | sed 's|src="/js/||; s|"||' > "$tmp/walk.txt"
# readview.js loads the preview pages' mark-up, and page.go puts the frame's helper into a framed page.
{ grep -o '"js/[A-Za-z0-9_-]*\.js"' "$web/readview.js" | sed 's|"js/||; s|"||'
  grep -o 'js/[A-Za-z0-9_-]*\.js' "$here/internal/api/page.go" | sed 's|js/||'; } > "$tmp/preview.txt"
sort -u "$tmp/order.txt" "$tmp/walk.txt" "$tmp/preview.txt" > "$tmp/named.txt"
if ! diff -u "$tmp/ondisk.txt" "$tmp/named.txt" > "$tmp/order.diff"; then
  echo "the files in internal/api/web/js do not match what index.html loads." >&2
  echo "a file on disk and not in the head never runs. one in the head and not" >&2
  echo "on disk is a 404 and everything after it still runs, which is worse." >&2
  sed -n '1,40p' "$tmp/order.diff" >&2
  exit 1
fi

# The whole script, in load order, and the whole page with it inlined. Both
# come from `board-source.js`, which the node checkers use too, so there is one
# answer to "what does the browser end up with" rather than two that drift.
node "$here/scripts/board-source.js" --script > "$tmp/board.js"
node "$here/scripts/board-source.js" > "$tmp/page.html"

if [ ! -s "$tmp/board.js" ]; then
  echo "the concatenated board script is empty. the check itself is broken." >&2
  exit 1
fi
if ! grep -q '^<script>$' "$tmp/page.html"; then
  echo "could not rebuild the one-file page for the checkers." >&2
  echo "the head's script tags are not in the shape board-source.js expects." >&2
  exit 1
fi
whole="$tmp/page.html"

fail=0
# --check parses without running, which is what is wanted: this code expects a
# browser and would not survive being executed here.
if ! node --check "$tmp/board.js"; then
  echo "the board's script does not parse. see the line above." >&2
  echo "line numbers are relative to the CONCATENATION of the files under" >&2
  echo "internal/api/web/js, in the order index.html loads them:" >&2
  awk '{ printf "  %s\n", $0 }' "$tmp/order.txt" >&2
  fail=1
fi

# And each file on its own, so the error names a file rather than an offset
# into 17,000 lines. A file can fail here and the concatenation still parse,
# since a block left open in one file is closed by the next, and that is worth
# reporting: it means a seam is in the wrong place.
while read -r f; do
  if ! node --check "$web/js/$f" 2>"$tmp/one.err"; then
    echo "js/$f does not parse on its own:" >&2
    cat "$tmp/one.err" >&2
    fail=1
  fi
done < "$tmp/order.txt"

if ! node --check "$sw"; then
  echo "sw.js does not parse." >&2
  fail=1
fi

# The settings dialog is one flow of fields, and its left-hand nav is built at
# runtime by cutting that flow at every `h3.s-section` that is a DIRECT child
# of the dialog body. Nesting one inside a field, or moving a control out of
# the body, breaks the dialog into one giant pane or none.
#
# Parsing cannot catch that: the markup is still valid and the script still
# runs. So it is checked here, against the real file, rather than discovered by
# opening the gear.
if ! node "$here/scripts/check-settings-panes.js" "$whole"; then
  echo "the settings dialog would not partition into panes. see above." >&2
  fail=1
fi

# The runners page is cut the same way, by the same function, with the same
# hazard. Checked separately because its headings are labelled explicitly and
# its lists are named, and neither of those is true of the dialog.
if ! node "$here/scripts/check-runner-panes.js" "$whole"; then
  echo "the runners page would not partition into panes. see above." >&2
  fail=1
fi

# The runner setup chip and dialog, RUN against a fake row. A fix button that
# posts to the wrong place, or a sign-in check that grows a fix button, draws
# fine and is wrong. See docs/runtime/runner-setup-design.md.
if ! node "$here/scripts/check-runner-setup.js" "$whole"; then
  echo "the runner setup chip or dialog is broken" >&2
  fail=1
fi

# The terminal pane's invariants. Every one of these is a bug that has already
# been hit, and all of them are invisible until somebody types: a keystroke
# arriving twice, a paste arriving as one Enter per line, output from a socket
# that should have been closed. None of it is reachable from a parser.
if ! node "$here/scripts/check-terminal.js" "$whole"; then
  echo "a terminal invariant is broken. see above." >&2
  fail=1
fi

# The reconciler. Every list on the board paints through one function that no
# longer replaces what it draws into, and what that rests on is a key on every
# row. A row that loses its key is destroyed and rebuilt like it always was,
# and nothing says so: the board looks right and the scroll goes to the top.
if ! node "$here/scripts/check-morph.js" "$whole"; then
  echo "the board would throw away where you were. see above." >&2
  fail=1
fi

if ! node "$here/scripts/check-artifacts-skins.js"; then
  echo "the artifacts pane is not legible in every skin. see above." >&2
  fail=1
fi

# And the reconciler RUN, against a few hundred lines of DOM implemented in the
# test. What it asserts is not that the board draws: it is that a row nobody
# changed comes out the same object, never written to, because that object is
# what holds the scroll and the selection. A reconciler that rebuilds a row it
# could have kept looks identical on screen and has the original bug.
if ! node "$here/scripts/test-morph.js"; then
  echo "the reconciler does not keep what did not change. see above." >&2
  fail=1
fi

# The terminal strip's grouping, RUN against a list of sessions. What it
# asserts is the nesting that comes out of the renderer rather than the tree
# that goes into it, because a correct tree flattened wrongly is exactly how a
# single member org ended up drawn inside the group above it, wearing the rest
# of its own path on the row.
if ! node "$here/scripts/test-term-nesting.js"; then
  echo "the terminal strip nests rows under the wrong headings. see above." >&2
  fail=1
fi

if ! node "$here/scripts/test-launch-runners-fresh.js"; then
  echo "the new agent dialog reuses a stale runner list. see above." >&2
  fail=1
fi

if ! node "$here/scripts/test-launcher-same-room.js"; then
  echo "a worker launched on its launcher's room does not nest under it. see above." >&2
  fail=1
fi

if ! node "$here/scripts/test-nested-sort.js"; then
  echo "a nested card or its parent files by something other than the sort key. see above." >&2
  fail=1
fi

# Run sorting checks with tied cards and different input orders to catch
# rows that would otherwise move between unchanged polls.
if ! node "$here/scripts/test-sort-order.js"; then
  echo "the stack or the strip does not sort the same way twice. see above." >&2
  fail=1
fi

# Custom groups: one with no cards is still drawn, and a card tagged for two is
# drawn in both.
if ! node "$here/scripts/test-custom-groups.js"; then
  echo "the board's custom groups are drawn wrong. see above." >&2
  fail=1
fi

# The reconnect-flood guard, RUN against re-tagged card sets. A single room
# dropping flips every card id between `room~id` and bare when the count crosses
# 1<->2, and the alert diff used to read that as the whole board arriving. This
# asserts the bare-id diff and the room-set reseed keep it silent while a real
# arrival still speaks.
if ! node "$here/scripts/test-notify-reseed.js"; then
  echo "a room dropping would flood the board with arrivals. see above." >&2
  fail=1
fi

# The room-flip reattach guard, RUN against a re-tagged task list. The SAME
# 1<->2 flip that re-tags card ids also stranded the attached pane: it held the
# id from before the flip, the render read it as gone by raw id, tore it down,
# and the watchdog re-attached the id the single-card endpoint still resolved,
# forever. This asserts the attached card is matched and re-resolved by its bare
# id in both directions, a genuinely gone card is still torn down, and the
# in-flight guard survives the flip.
if ! node "$here/scripts/test-term-retag.js"; then
  echo "a room-set change would spin the terminal pane's reattach loop. see above." >&2
  fail=1
fi

# The tab-return cursor guard, RUN against a visibility toggle. The SAME reflow
# that garbles input on a room flip also happens when a browser tab is hidden and
# comes back: a box change that landed while the tab was away flushes to a re-fit
# on return, reflows the grid, and a non-binding viewer is left showing its old
# cursor. This asserts a return that reflowed the grid re-attaches once, a return
# that changed nothing does not, and a solo window is skipped.
if ! node "$here/scripts/test-term-tabreturn.js"; then
  echo "a tab return would leave the terminal cursor misplaced. see above." >&2
  fail=1
fi

# The resize settle, RUN against a fake clock. Claude Code reprints its whole
# conversation on every resize, so a drag that sent one per step piled a copy of
# the transcript into the scrollback per step. This asserts a drag sends one.
if ! node "$here/scripts/test-term-resize-settle.js"; then
  echo "a window drag would reprint the transcript once per step. see above." >&2
  fail=1
fi

# The terminal trace ring, RUN against stubs. It is the evidence for a garble
# nobody can reproduce on demand, so it must stay bounded on a busy terminal and
# must save the exact bytes xterm was handed.
if ! node "$here/scripts/test-term-trace.js"; then
  echo "the terminal trace ring is unbounded or saves the wrong bytes. see above." >&2
  fail=1
fi

# The held cursor, RUN against stubs with codex's measured frame shape. A
# runner whose profile holds the cursor must never have it painted at a cell it
# was only drawing, and a runner that does not must be written straight through.
if ! node "$here/scripts/test-term-cursor.js"; then
  echo "the terminal cursor is painted away from the prompt, or claude's is held. see above." >&2
  fail=1
fi

# The refresh-storm guard, RUN against a simulated flap storm. A room that
# attaches and detaches every few seconds used to make the board answer every
# flip with a fresh fan-out of fetches, until the tab emptied its socket pool
# and everything failed with ERR_INSUFFICIENT_RESOURCES. This asserts a burst
# collapses into one refresh, a pass in flight queues at most one more, a
# superseding pass aborts the last, and a failing tab backs off.
if ! node "$here/scripts/test-refresh-storm.js"; then
  echo "a flapping room would storm the board with fetches. see above." >&2
  fail=1
fi

# The seen report, RUN against a fake clock. A turn reported seen from a window
# behind another one, or scrolled up, or attached to a shell, marks a turn read
# that nobody read, and nothing on screen says so. See docs/runtime/seen-design.md.
if ! node "$here/scripts/test-seen.js"; then
  echo "a turn would be reported seen when nobody was looking. see above." >&2
  fail=1
fi

# The turn-end notification rules, RUN: an idle agent-launched card is a ready alert, and a card being typed in never is.
if ! node "$here/scripts/test-notify-rules.js"; then
  echo "a turn end would go unannounced, or a card being typed in would alert. see above." >&2
  fail=1
fi

# The same guards in a real browser: that the live-style board paints its task
# and history lists from the daemon's answers, and that a fetch which hangs
# forever does not leave the board frozen blank (the watchdog runs a later pass
# that repaints). Serves the concatenated board off a throwaway localhost port
# with mocked endpoints and drives headless Chromium. Skips itself, exit 0, when
# Playwright or its browser is not installed, the same as the node guard above:
# it is a check, not a build step.
#
# SKIP_HEADLESS=1 leaves it out, for a caller that runs the headless run on its own (timed, or a few sections). It
# is about 13 minutes of the check, and every other check here together is under two seconds.
# HEADLESS_SHARDED=1 runs it as parallel shards instead (scripts/test-board-sharded.js), with one merged report.
if [ "${SKIP_HEADLESS:-}" = "1" ]; then
  echo "headless run skipped (SKIP_HEADLESS=1)."
elif [ "${HEADLESS_SHARDED:-}" = "1" ]; then
  # the same suite in parallel shards, one merged report: scripts/test-board-sharded.js (docs/test-plan.md, HV)
  # each shard sets its own HEADLESS_UNITS, so the ones asked for here go as --units
  units_arg=()
  [ -n "${HEADLESS_UNITS:-}" ] && units_arg=(--units "$HEADLESS_UNITS")
  if ! node "$here/scripts/test-board-sharded.js" ${units_arg[@]+"${units_arg[@]}"}; then
    echo "the sharded headless board run failed. see above." >&2
    fail=1
  fi
elif ! node "$here/scripts/test-board-headless.js"; then
  echo "the board blanks on a hung fetch, or does not paint its lists. see above." >&2
  fail=1
fi

# The filter drawer on the stack, the board and the terminals tab, in a real browser: closed on load, ctrl-/ to the
# search box, a click opens it over the list without moving it, a chip applies at once, an outside click closes it and
# is swallowed, Esc gives the focus back, each tab keeps its own settings, and at 390px a finger pulls it down, with the
# nine steps of docs/backlog/ui/u-011-interview.md. Skips itself, exit 0, without Playwright. Left out by SKIP_HEADLESS=1
# like the run above, since it needs the same browser. SKIP_DRAWER_CHECK=1 leaves it out: ci.sh runs it in the flaky job.
if [ "${SKIP_HEADLESS:-}" != "1" ] && [ "${SKIP_DRAWER_CHECK:-}" != "1" ]; then
  if ! node "$here/scripts/check-board-drawer.js"; then
    echo "the filter drawer does not behave as the interview says. see above." >&2
    fail=1
  fi
fi

# The card's invariants. All of them are about one thing: the text on a card is
# there to be copied. Dragging a card between columns made that impossible for
# as long as it existed, and the same two attributes would do it again.
#
# The other half of that file guards the drop targets that are NOT cards, since
# they are what a future pass at "remove the drag code" takes by accident.
if ! node "$here/scripts/check-cards.js" "$whole"; then
  echo "a card invariant is broken. see above." >&2
  fail=1
fi

# Which words in the terminal get offered to `files/probe`, run against real
# lines of output. The endpoint decides what is a file, so the board's own job
# is the trim and a very small refusal, and both fail quietly: a path with a
# comma stuck to it is simply never a link, and there is nothing on screen that
# says why.
if ! node "$here/scripts/check-path-tokens.js" "$whole"; then
  echo "the terminal's path candidates are wrong. see above." >&2
  fail=1
fi

# The switcher: one keystroke, and a popped-out window that can change which
# card it is. Both halves fail silently. A browser that ignores preventDefault
# says nothing, and a claim that is not released heals itself in fifteen
# seconds, so the symptom is a flicker rather than an error.
if ! node "$here/scripts/check-switcher.js" "$whole"; then
  echo "a switcher invariant is broken. see above." >&2
  fail=1
fi

# The permissions queue at phone width. Same reasoning as the terminal: the
# markup stays valid and the script keeps running with every one of these
# broken, and what breaks instead is which button a thumb lands on. Nobody
# narrows a window to 390 pixels on the way past, so it is checked here.
if ! node "$here/scripts/check-phone.js" "$whole" "$sw"; then
  echo "a phone invariant is broken. see above." >&2
  fail=1
fi

# FOLLOW-UP: the responsive/mobile assertions (no sideways document scroll at
# 390/768/1150, no blank header control, tap targets) from the css-changes pass
# still need porting into `test-board-headless.js` above. The header overflow FIX
# (chrome.css) shipped; its dedicated headless guard is not yet in the shared
# harness, so do not claim it here with a duplicate run.

# NO TWO ELEMENTS SHARE AN id.
#
# `getElementById` returns the FIRST match and says nothing about the second,
# so a duplicate is not an error anywhere: it is a view that draws into another
# view's hidden element. That shipped as a history tab everybody took for
# unimplemented, and the permissions decision log it was stealing the element
# from drew nothing at all. Two working features, each invisible.
#
# Checked against the page rather than the concatenation, because ids live in
# the markup, and the markup is the only place this can be true.
dupes=$(grep -o 'id="[^"]*"' "$page" | sort | uniq -d)
if [ -n "$dupes" ]; then
  echo "two elements share an id, so getElementById silently picks the first:" >&2
  echo "$dupes" >&2
  fail=1
else
  echo "every id on the page is unique."
fi

# NO NATIVE title TOOLTIPS. The browser draws them in its own white box and the
# system font, whatever the skin, and there are a couple of hundred places a new
# one could slip back in. The allowlist and the reason for each entry are in
# scripts/title-allowlist.txt.
if ! bash "$here/scripts/check-titles.sh"; then
  fail=1
fi

if [ "$fail" != "0" ]; then
  exit 1
fi

echo "the board parses."
