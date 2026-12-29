#!/usr/bin/env bash
# Every skin sets the same variables, and every one of them exists in :root. A skin that forgets one falls through to
# the default skin's value and nothing fails.
#
# The first skin block in the file is the reference, so a variable added to the palette fails here until every skin has
# it.

set -euo pipefail

# Every stylesheet, concatenated, because a skin's custom properties can be in more than one file. The awk below matches
# on the indentation.
web="$(dirname "$0")/../internal/api/web"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

board="$work/all.css"
if [ -d "$web/css" ]; then
  cat "$web/css"/*.css > "$board"
elif [ -f "$web/board.css" ]; then
  cp "$web/board.css" "$board"
fi
[ -s "$board" ] || { echo "no board stylesheet under $web" >&2; exit 1; }

# Every `body[data-skin="x"] { ... }` block, flattened to `skin var` pairs.
awk '
  /^  :root\[data-skin="[^"]+"\] \{[ ]*$/ {
    match($0, /"[^"]+"/)
    skin = substr($0, RSTART + 1, RLENGTH - 2)
    inblock = 1
    next
  }
  inblock && /^  }/ { inblock = 0; next }
  inblock {
    n = split($0, parts, ";")
    for (i = 1; i <= n; i++) {
      if (match(parts[i], /--[a-z0-9-]+[ ]*:/)) {
        v = substr(parts[i], RSTART, RLENGTH)
        sub(/[ ]*:$/, "", v)
        print skin, v
      }
    }
  }
' "$board" | sort -u > "$work/pairs"

# The skin and the derivations must be on the same element. A custom property is resolved against the element it is
# declared on, so derivations on `:root` with overrides on `body` leave every derived colour at the default.
if grep -q '^  body\[data-skin=' "$board"; then
  echo "a skin is declared on \`body\`. it has to be on \`:root\`, beside the" >&2
  echo "derivations, or every derived colour stays at the default." >&2
  exit 1
fi

# Every value has to be a colour. CSS drops a malformed declaration without an error, and the variable falls back to its
# `:root` default.
awk '
  /^  :root\[data-skin="[^"]+"\] \{[ ]*$/ { inblock = 1 }
  inblock && /^  }/ { inblock = 0 }
  inblock {
    n = split($0, parts, ";")
    for (i = 1; i <= n; i++) {
      if (match(parts[i], /--[a-z0-9-]+[ ]*:[ ]*#[^ ]*/)) {
        v = substr(parts[i], RSTART, RLENGTH)
        sub(/^.*#/, "", v)
        if (v !~ /^[0-9A-Fa-f]{6}$/ && v !~ /^[0-9A-Fa-f]{3}$/) print FILENAME ": #" v
      }
    }
  }
' "$board" > "$work/badhex"

if [ -s "$work/badhex" ]; then
  echo "these are not colours:" >&2
  sed 's/^/  /' "$work/badhex" >&2
  exit 1
fi

skins=$(cut -d' ' -f1 "$work/pairs" | sort -u)
count=$(echo "$skins" | wc -l | tr -d ' ')

if [ "$count" -lt 2 ]; then
  echo "found $count skins. expected the whole set." >&2
  exit 1
fi

reference=$(echo "$skins" | head -1)
grep "^$reference " "$work/pairs" | cut -d' ' -f2 | sort > "$work/reference"
echo "reference skin: $reference ($(wc -l < "$work/reference" | tr -d ' ') variables)"

fail=0
for skin in $skins; do
  grep "^$skin " "$work/pairs" | cut -d' ' -f2 | sort > "$work/this"
  missing=$(comm -23 "$work/reference" "$work/this")
  # --on-danger, --on-teal and --wait-rgb are the variables a skin may set or leave: tokens.css gives each a default for dark
  # skins and the light skins override it (--on-danger to white, --wait-rgb to an orange dark enough for paper).
  extra=$(comm -13 "$work/reference" "$work/this" | grep -vx -e '--on-danger' -e '--on-teal' -e '--wait-rgb' || true)
  if [ -n "$missing" ]; then
    echo "  $skin is MISSING: $(echo "$missing" | tr '\n' ' ')" >&2
    fail=1
  fi
  if [ -n "$extra" ]; then
    echo "  $skin sets what no other skin sets: $(echo "$extra" | tr '\n' ' ')" >&2
    fail=1
  fi
  [ -n "$missing$extra" ] || echo "  ok   $skin"
done

# A skin variable with no default is one the default board renders wrong.
root=$(awk '/^  :root \{/ { inroot = 1; next } inroot && /^  \}/ { inroot = 0 } inroot' "$board")
while read -r v; do
  echo "$root" | grep -q -- "$v[ ]*:" || { echo "  $v is set by skins but has no :root default" >&2; fail=1; }
done < "$work/reference"

# The picker is built from the daemon's list, and the validator refuses against it. A skin in only one of the two cannot
# be chosen or changes nothing.
go="$(dirname "$0")/../internal/api/skins.go"
if [ -f "$go" ]; then
  awk '/^var Skins = \[\]string\{/ { inlist = 1; next }
       inlist && /^\}/ { inlist = 0 }
       inlist { if (match($0, /"[^"]+"/)) print substr($0, RSTART + 1, RLENGTH - 2) }
      ' "$go" | sort > "$work/golist"
  # The default lives in `:root` and has no `body[data-skin=]` rule, so it is dropped here.
  default=$(grep -oE 'DefaultSkin = "[^"]+"' "$go" | head -1 | cut -d'"' -f2)
  grep -v "^$default$" "$work/golist" > "$work/golist-css" || true
  echo "$skins" | sort > "$work/csslist"
  onlygo=$(comm -23 "$work/golist-css" "$work/csslist")
  onlycss=$(comm -13 "$work/golist-css" "$work/csslist")
  if [ -n "$onlygo" ]; then
    echo "  in skins.go with no rule in the stylesheet: $(echo "$onlygo" | tr '\n' ' ')" >&2
    fail=1
  fi
  if [ -n "$onlycss" ]; then
    echo "  in the stylesheet but not offered by skins.go: $(echo "$onlycss" | tr '\n' ' ')" >&2
    fail=1
  fi
  [ -n "$onlygo$onlycss" ] || echo "  ok   skins.go offers every one of them, and no others"
fi

[ "$fail" -eq 0 ] || exit 1
echo "all $count skins agree, and every variable has a default."
