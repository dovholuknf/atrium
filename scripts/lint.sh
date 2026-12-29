#!/usr/bin/env bash
# staticcheck and errcheck. Fails on any finding.
#
#   bash scripts/lint.sh                      the whole repo
#   bash scripts/lint.sh ./internal/small ... only these packages
#
# Runs for GOOS=linux and again for GOOS=windows, with the tags integration and git, so every box sees the same files
# and the Windows-only files are linted too. Windows findings listed in scripts/lint-baseline-windows.txt are allowed. errcheck excludes are in scripts/errcheck-excludes.txt.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$here"
command -v go >/dev/null 2>&1 || PATH="$HOME/.local/share/atrium-tools/go/bin:$PATH"

staticcheck_pkg=honnef.co/go/tools/cmd/staticcheck@v0.8.2
errcheck_pkg=github.com/kisielk/errcheck@v1.30.0
tags=integration,git

pkgs=("$@")
if [ ${#pkgs[@]} -eq 0 ]; then
  while IFS= read -r m; do pkgs+=("$m/..."); done < <(go list -m -f '{{.Path}}' | tr -d '\r')
fi

work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
# built for the host, then run against each GOOS: GOOS in front of go install would build a binary this box cannot start
{ GOBIN="$work/bin" go install "$staticcheck_pkg" && GOBIN="$work/bin" go install "$errcheck_pkg"; } || { echo "FAILED: lint tools did not install" >&2; exit 1; }
export CGO_ENABLED=0

# findings for one GOOS: the normalised lines of both tools, sorted
findings() {
  "$work/bin/staticcheck" -tags "$tags" "${pkgs[@]}" >"$work/sc.txt" 2>"$work/sc.err"
  if [ $? -gt 1 ]; then cat "$work/sc.err" >&2; return 1; fi
  "$work/bin/errcheck" -exclude scripts/errcheck-excludes.txt -tags "$tags" "${pkgs[@]}" >"$work/ec.txt" 2>"$work/ec.err"
  if [ $? -gt 1 ]; then cat "$work/ec.err" >&2; return 1; fi
  {
    sed -n 's/^\([^:]*\):[0-9]*:[0-9]*: \(.*\) (\([A-Z]*[0-9]*\))$/\1: \3: \2/p' "$work/sc.txt"
    sed -n 's/^\([^:]*\):[0-9]*:[0-9]*:[[:space:]]*\(.*\)$/\1: errcheck: \2/p' "$work/ec.txt"
  } | sed -e ":a" -e "s|^\([^:]*\)\\\\|\1/|" -e "ta" | LC_ALL=C sort
}

baseline=scripts/lint-baseline-windows.txt
: >"$work/all.txt"
for goos in linux windows; do
  export GOOS=$goos
  findings >"$work/now.txt" || { echo "FAILED: lint tools did not run ($goos)" >&2; exit 1; }
  if [ "$(wc -l <"$work/sc.txt")" -gt 0 ] && ! grep -q . "$work/now.txt"; then
    echo "FAILED: lint could not read the tool output ($goos)" >&2; cat "$work/sc.txt" >&2; exit 1
  fi
  if [ "$goos" = windows ]; then
    grep -v '^#' "$baseline" | LC_ALL=C sort >"$work/base.txt"
    # a partial run lints only some packages, so it cannot tell which baseline lines are gone
    LC_ALL=C comm -13 "$work/base.txt" "$work/now.txt" >"$work/new.txt"
    [ ${#pkgs[@]} -gt 0 ] || { LC_ALL=C comm -23 "$work/base.txt" "$work/now.txt" | sed 's/^/gone from the baseline: /' >>"$work/new.txt"; }
    mv "$work/new.txt" "$work/now.txt"
  fi
  sed "s/^/[$goos] /" "$work/now.txt" >>"$work/all.txt"
done

if [ -s "$work/all.txt" ]; then
  echo "FAILED: lint found $(wc -l <"$work/all.txt" | tr -d ' ') finding(s):" >&2
  sed 's/^/  /' "$work/all.txt" >&2
  exit 1
fi
echo "ok: lint (linux and windows)"
