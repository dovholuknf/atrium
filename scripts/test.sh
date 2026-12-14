#!/usr/bin/env bash
# The Go tests. One script, run by you and by CI.
#
#   bash scripts/test.sh                        unit tests, every package
#   bash scripts/test.sh unit ./internal/store/ unit tests, one package
#   bash scripts/test.sh all                    unit AND integration tests. CI runs this, and only CI
#   bash scripts/test.sh tags integration,git   unit tests and the tests behind those build tags
#
# Anything after the mode goes to `go test` as given: packages, -run, -v, -json, -p, -timeout.
#
# UNIT AND INTEGRATION ARE SPLIT BY A BUILD TAG. A unit test runs in under 10ms, uses no external dependency (no
# database, no files on disk, no sockets, no processes) and never sleeps or waits on a timer. Every other test is
# an integration test and lives in a file named `*_integration_test.go` whose first line is
#
#   //go:build integration
#
# Without `-tags integration` Go does not compile those files at all, so `go test ./...` and `unit` cannot run one
# by accident. CI runs every test on every push, and CI is the only place integration tests run. Run one by hand
# only when CI fails on it, or when you add or change one.

set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$here"
# a room started by WMI or restart-into may lack the PATH record, so go is looked for where room-toolchain.ps1 puts it
command -v go >/dev/null 2>&1 || PATH="$HOME/.local/share/atrium-tools/go/bin:$PATH"
# KILLED, IT TAKES ITS TREE: go test, its linkers and every process a test started. On m1mini a killed run left 222
# linkers running. Each long step runs under `wait`, since bash holds a trap until a foreground child exits.
killtree() {
  kill -STOP "$1" 2>/dev/null
  local c
  for c in $(pgrep -P "$1" 2>/dev/null); do killtree "$c"; done
  kill -TERM "$1" 2>/dev/null; kill -CONT "$1" 2>/dev/null
}
trap 'trap - INT TERM HUP; for c in $(pgrep -P $$ 2>/dev/null); do killtree "$c"; done; exit 130' INT TERM HUP

mode="${1:-unit}"
case "$mode" in
  unit) tags=() ;;
  all) tags=(-tags integration) ;;
  full) tags=(-tags integration,git) ;;
  tags) [ $# -ge 2 ] || { echo "usage: scripts/test.sh tags a,b [go test arguments]" >&2; exit 2; }
    tags=(-tags "$2"); shift ;;
  -*|./*) mode=unit; tags=() ; set -- unit "$@" ;;
  *) echo "usage: scripts/test.sh [unit|all|full|tags a,b] [go test arguments]" >&2; exit 2 ;;
esac
shift

# An integration file without the tag on its first line compiles into the unit run and fails its budget.
untagged=$(git ls-files '*_integration_test.go' | while read -r f; do
  head -n 1 "$f" | tr -d '\r' | grep -Eq '^//go:build (.*[ (&|])?integration([ )&|].*)?$' || echo "$f"
done)
if [ -n "$untagged" ]; then
  echo "these integration test files do not start with //go:build integration:" >&2
  echo "$untagged" >&2
  exit 1
fi

# No package named means every package.
pkgs=()
for a in "$@"; do
  case "$a" in ./*|github.com/*) pkgs=(x) ;; esac
done
[ ${#pkgs[@]} -eq 0 ] && set -- "$@" $(go list -m -f '{{.Path}}/...')

# -count=1 because a cached pass is not a pass.
#
# A UNIT RUN HAS A BUDGET: scripts/unit-budget.go reads the -json stream, prints each test over 10ms, and fails the
# run when one took over 20ms, and over 20ms again when run alone. An integration run has no budget.
#
# EVERY RUN IS KEPT, so the time of a test is never a reason to run the suite again. Under build.claude/test-runs/:
#
#   <stamp>-<mode>.jsonl   the raw `go test -json` stream
#   <stamp>-<mode>.tsv     each top-level test: ms, result, package, test, slowest first
#   latest-<mode>.tsv      a copy of the newest table
#
# -json given by hand still keeps the stream, but prints it raw and writes no table, since the stream is then yours.
runs="build.claude/test-runs"
mkdir -p "$runs"
# The pid too: ci.sh runs two of these side by side, and one second is not a unique name.
stamp="$(date +%Y%m%d-%H%M%S)-$$"
raw="$runs/$stamp-$mode.jsonl"
tsv="$runs/$stamp-$mode.tsv"

wrap=1; vflag=(); timeout=(-timeout 40m)
for a in "$@"; do
  case "$a" in -json|-test.json) wrap=0 ;; -v|-test.v) vflag=(-v) ;; -timeout*|-test.timeout*) timeout=() ;; esac
done
# go test's own default is 10m PER PACKAGE, and gitsync alone takes longer than that.
set -- ${timeout[@]+"${timeout[@]}"} "$@"
budget=true
[ "$mode" != unit ] && budget=false

if [ "$wrap" = 0 ]; then
  { go test -count=1 ${tags[@]+"${tags[@]}"} "$@" | tee "$raw"; exit "${PIPESTATUS[0]}"; } &
  wait $!
  exit $?
fi
{
  go test -json -count=1 ${tags[@]+"${tags[@]}"} "$@" | tee "$raw" |
    go run scripts/unit-budget.go -budget="$budget" -times "$tsv" ${tags[@]+"${tags[@]}"} ${vflag[@]+"${vflag[@]}"}
  codes=("${PIPESTATUS[@]}")
  [ "${codes[0]}" = 0 ] && [ "${codes[2]}" = 0 ]
} &
wait $!
rc=$?
cp -f "$tsv" "$runs/latest-$mode.tsv" 2>/dev/null
echo "test times: $tsv" >&2
exit $rc
