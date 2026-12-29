#!/usr/bin/env bash
#
# Check a scrollback change against what the operator saw.
#
# It compares with two things the change has no say in: a capture of the pane, taken with ctrl-a ctrl-c, and the
# renderer at HEAD.
#
#   - Render the ring with HEAD's renderer. If that reproduces the capture, the harness models reality.
#   - Render it with the working tree's renderer and show the difference.
#
# If the first step does not reproduce the capture, stop, because the second one means nothing.
#
#   bash scripts/replay-proof.sh <raw.bin> <what-the-pane-showed.txt> <cols> <rows>

set -u
cd "$(dirname "$0")/.."

raw=${1:?usage: replay-proof.sh <raw.bin> <pane-capture.txt> <cols> <rows>}
saw=${2:?}
cols=${3:?}
rows=${4:?}
out=$(dirname "$raw")

strip() { sed -e 's/\x1b\[[0-9;?]*[a-zA-Z]//g' -e 's/\x1b\][^\x07]*\x07//g' -e 's/\r//g' "$1"; }

render() {
  go run ./cmd/atrium replay "$raw" --mode screen --cols "$cols" --rows "$rows" \
    --out "$out/screen.txt" 2>/dev/null
}

# HEAD's renderer, swapped in and put back on any exit, including a failed build.
keep=$(mktemp)
cp internal/daemon/screen/screen.go "$keep"
restore() { cp "$keep" internal/daemon/screen/screen.go; rm -f "$keep"; }
trap restore EXIT

echo "== step 1: does HEAD's renderer reproduce what the pane showed? =="
git show HEAD:internal/daemon/screen/screen.go > internal/daemon/screen/screen.go
render
cp "$out/screen.txt" "$out/head.txt"
restore
trap - EXIT

echo "== step 2: the working tree =="
render
cp "$out/screen.txt" "$out/tree.txt"

# Compared on the lines and not the bytes, because the capture carries the live tail and a width note that the replay
# does not.
strip "$saw" | sed 's/[[:space:]]*$//' | sort -u > /tmp/saw.lines
for f in head tree; do
  strip "$out/$f.txt" | sed 's/[[:space:]]*$//' | sort -u > /tmp/$f.lines
done

n_saw=$(wc -l < /tmp/saw.lines)
echo
printf 'the pane showed %d distinct lines\n\n' "$n_saw"
for f in head tree; do
  same=$(comm -12 /tmp/saw.lines /tmp/$f.lines | wc -l)
  blank=$(awk '{ if ($0 ~ /^[[:space:]]*\r?$/) b++ } END { print b+0 }' "$out/$f.txt")
  tot=$(wc -l < "$out/$f.txt")
  awk -v n="$f" -v s="$same" -v t="$n_saw" -v b="$blank" -v l="$tot" \
    'BEGIN { printf "%-6s matches %4d of %4d pane lines (%5.1f%%)   %5d lines, %4d blank (%.0f%%)\n",
             n, s, t, t?100*s/t:0, l, b, l?100*b/l:0 }'
done

sawblank=$(awk '{ if ($0 ~ /^[[:space:]]*\r?$/) b++ } END { print b+0 }' "$saw")
sawtot=$(wc -l < "$saw")
awk -v b="$sawblank" -v l="$sawtot" \
  'BEGIN { printf "%-6s %45s   %5d lines, %4d blank (%.0f%%)\n", "pane", "", l, b, 100*b/l }'
