#!/usr/bin/env bash
# Check the board's JavaScript, stylesheets and markup, which no compiler sees.
#
# The scripts are classic scripts that share one global scope, so the load order matters, and what has to parse is the
# concatenation.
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

# Every board file and every unit is in a bucket (scripts/test-buckets.json), or the touched-file planner would have to
# guess.
node "$here/scripts/check-test-buckets.js" || exit 1

# The whole suite is slow, and a worker runs scripts/test-touched.sh instead. Whoever lands runs this with FULL_SUITE=1.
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

# The load order, read off the page. Every js file on disk is named exactly once: an unnamed one is dead code, and one
# named twice binds every listener twice.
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
# readview.js loads the preview pages' mark-up, page.go the frame's helper, and pagepreview.go the verdict bar.
{ grep -o '"js/[A-Za-z0-9_-]*\.js"' "$web/readview.js" | sed 's|"js/||; s|"||'
  grep -oh 'js/[A-Za-z0-9_-]*\.js' "$here/internal/api/page.go" "$here/internal/api/pagepreview.go" | sed 's|js/||'; } > "$tmp/preview.txt"
sort -u "$tmp/order.txt" "$tmp/walk.txt" "$tmp/preview.txt" > "$tmp/named.txt"
if ! diff -u "$tmp/ondisk.txt" "$tmp/named.txt" > "$tmp/order.diff"; then
  echo "the files in internal/api/web/js do not match what index.html loads." >&2
  echo "a file on disk and not in the head never runs. one in the head and not" >&2
  echo "on disk is a 404 and everything after it still runs, which is worse." >&2
  sed -n '1,40p' "$tmp/order.diff" >&2
  exit 1
fi

# The whole script, in load order, and the whole page with it inlined, from the `board-source.js` the node checkers use.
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

# And each file on its own, so the error names a file. A file can fail here while the concatenation parses, because a
# block left open in one is closed by the next.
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

# The settings dialog's nav is built at runtime by cutting the dialog body at every `h3.s-section` that is a direct
# child of it. A nested heading still parses and breaks the dialog into one pane or none.
if ! node "$here/scripts/check-settings-panes.js" "$whole"; then
  echo "the settings dialog would not partition into panes. see above." >&2
  fail=1
fi

# The runners page is cut the same way. Checked separately, because its headings are labelled and its lists are named.
if ! node "$here/scripts/check-runner-panes.js" "$whole"; then
  echo "the runners page would not partition into panes. see above." >&2
  fail=1
fi

# The runner setup chip and dialog, run against a fake row. See docs/runtime/runner-setup-design.md.
if ! node "$here/scripts/check-runner-setup.js" "$whole"; then
  echo "the runner setup chip or dialog is broken" >&2
  fail=1
fi

# The terminal pane's invariants, which stay invisible until somebody types.
if ! node "$here/scripts/check-terminal.js" "$whole"; then
  echo "a terminal invariant is broken. see above." >&2
  fail=1
fi

# The reconciler rests on a key on every row. A row without one is rebuilt on every paint, and loses the scroll.
if ! node "$here/scripts/check-morph.js" "$whole"; then
  echo "the board would throw away where you were. see above." >&2
  fail=1
fi

if ! node "$here/scripts/check-artifacts-skins.js"; then
  echo "the artifacts pane is not legible in every skin. see above." >&2
  fail=1
fi

# And the reconciler run against a small DOM: a row nobody changed must come out the same object, never written to.
if ! node "$here/scripts/test-morph.js"; then
  echo "the reconciler does not keep what did not change. see above." >&2
  fail=1
fi

# The suite's own mock: the read of one card answers the card its list holds, never the default one.
if ! node "$here/scripts/test-mock-card-read.js"; then
  echo "the mocked daemon answers a card's own read with another card. see above." >&2
  fail=1
fi

# The terminal strip's grouping, run against a list of sessions. It asserts the nesting that the renderer draws.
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

# The reconnect-flood guard, run against re-tagged card sets. A room dropping can flip every card id between `room~id`
# and bare, and that must not alert as a whole board arriving.
if ! node "$here/scripts/test-notify-reseed.js"; then
  echo "a room dropping would flood the board with arrivals. see above." >&2
  fail=1
fi

# The room-flip reattach guard, run against a re-tagged task list. The attached card is matched by its bare id in both
# directions, a card that is gone is still torn down, and the in-flight guard survives the flip.
if ! node "$here/scripts/test-term-retag.js"; then
  echo "a room-set change would spin the terminal pane's reattach loop. see above." >&2
  fail=1
fi

# The tab-return cursor guard, run against a visibility toggle. A return that reflowed the grid re-attaches once, a
# return
# that changed nothing does not, and a solo window is skipped.
if ! node "$here/scripts/test-term-tabreturn.js"; then
  echo "a tab return would leave the terminal cursor misplaced. see above." >&2
  fail=1
fi

# The resize settle, run against a fake clock. Claude Code reprints its whole conversation on every resize, so a drag
# must send one.
if ! node "$here/scripts/test-term-resize-settle.js"; then
  echo "a window drag would reprint the transcript once per step. see above." >&2
  fail=1
fi

# The held cursor, run against stubs with codex's frame shape. A runner whose profile holds the cursor never has it
# painted at a cell it was only drawing, and any other runner is written straight through.
if ! node "$here/scripts/test-term-cursor.js"; then
  echo "the terminal cursor is painted away from the prompt, or claude's is held. see above." >&2
  fail=1
fi

# The refresh-storm guard, run against a room that keeps attaching and detaching. A burst collapses into one refresh, a
# pass in flight queues at most one more, a superseding pass aborts the last, and a failing tab backs off.
if ! node "$here/scripts/test-refresh-storm.js"; then
  echo "a flapping room would storm the board with fetches. see above." >&2
  fail=1
fi

# The seen report, run against a fake clock. A window behind another one, scrolled up, or attached to a shell must not
# mark a turn read. See docs/runtime/seen-design.md.
if ! node "$here/scripts/test-seen.js"; then
  echo "a turn would be reported seen when nobody was looking. see above." >&2
  fail=1
fi

# The turn-end notification rules, RUN: an idle agent-launched card is a ready alert, and a card being typed in never is.
if ! node "$here/scripts/test-notify-rules.js"; then
  echo "a turn end would go unannounced, or a card being typed in would alert. see above." >&2
  fail=1
fi

# A script that starts a full browser on Windows without the profile seed locks the account out after ten launches.
if ! node "$here/scripts/test-no-logon-probe.js"; then
  echo "a browser launch would make a failed Windows logon. see above." >&2
  fail=1
fi

# The same guards in a real browser, with the board on a localhost port and every endpoint mocked. Skips itself, exit 0,
# when Playwright or its browser is not installed.
#
# SKIP_HEADLESS=1 leaves it out, for a caller that runs the headless run on its own.
# HEADLESS_SHARDED=1 runs it as parallel shards (scripts/test-board-sharded.js), with one merged report.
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

# The filter drawer in a real browser (docs/backlog/ui/u-011-interview.md). Skips itself, exit 0, without Playwright.
# SKIP_HEADLESS=1 leaves it out, and so does SKIP_DRAWER_CHECK=1, because ci.sh runs it in the flaky job.
if [ "${SKIP_HEADLESS:-}" != "1" ] && [ "${SKIP_DRAWER_CHECK:-}" != "1" ]; then
  if ! node "$here/scripts/check-board-drawer.js"; then
    echo "the filter drawer does not behave as the interview says. see above." >&2
    fail=1
  fi
fi

# The card's invariants. The text on a card is there to be copied, so nothing may make a card draggable. The file drop
# targets are guarded too.
if ! node "$here/scripts/check-cards.js" "$whole"; then
  echo "a card invariant is broken. see above." >&2
  fail=1
fi

# Which words in the terminal get offered to `files/probe`, run against real lines of output. A path with a comma stuck
# to it would silently never be a link.
if ! node "$here/scripts/check-path-tokens.js" "$whole"; then
  echo "the terminal's path candidates are wrong. see above." >&2
  fail=1
fi

# The switcher: one keystroke, and a popped-out window that can change which card it is. Both fail silently.
if ! node "$here/scripts/check-switcher.js" "$whole"; then
  echo "a switcher invariant is broken. see above." >&2
  fail=1
fi

# The permissions queue at phone width.
if ! node "$here/scripts/check-phone.js" "$whole" "$sw"; then
  echo "a phone invariant is broken. see above." >&2
  fail=1
fi

# No two elements share an id. `getElementById` returns the first match, so a duplicate draws one view into another
# view's hidden element.
dupes=$(grep -o 'id="[^"]*"' "$page" | sort | uniq -d)
if [ -n "$dupes" ]; then
  echo "two elements share an id, so getElementById silently picks the first:" >&2
  echo "$dupes" >&2
  fail=1
else
  echo "every id on the page is unique."
fi

# No native title tooltips, which ignore the skin. The allowlist and its reasons are in scripts/title-allowlist.txt.
if ! bash "$here/scripts/check-titles.sh"; then
  fail=1
fi

if [ "$fail" != "0" ]; then
  exit 1
fi

echo "the board parses."
