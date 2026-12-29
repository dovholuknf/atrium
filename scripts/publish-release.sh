#!/usr/bin/env bash
# Put a built release on GitHub Releases: every archive, every package and the checksum file.
#
#   scripts/publish-release.sh v0.4.1              # says what it would upload
#   scripts/publish-release.sh v0.4.1 --publish    # actually does it
#
# It publishes only with --publish, because other people install from the result.
#
# docs/release/packaging.md says why GitHub Releases and not an apt repository or GHCR.

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$here"

version="${1:-}"
publish=no
notes_file=""
for arg in "$@"; do
  case "$arg" in
    --publish) publish=yes ;;
    --notes=*) notes_file="${arg#--notes=}" ;;
  esac
done

if [ -z "$version" ] || [ "${version#-}" != "$version" ]; then
  echo "usage: $0 <version> [--publish] [--notes=FILE]" >&2
  exit 2
fi

out="build.claude/release/$version"
if [ ! -d "$out" ]; then
  echo "no release at $out" >&2
  echo "build one:  scripts/release.sh $version && scripts/package-linux.sh $version" >&2
  exit 1
fi

# The checksum file is listed explicitly, because the scoop manifest's autoupdate block reads it from the release URL.
assets=""
for f in "$out"/*.zip "$out"/*.tar.gz "$out"/*.deb "$out"/*.rpm "$out"/*.pkg "$out"/*.msi; do
  [ -e "$f" ] && assets="$assets $f"
done
if [ -e "$out/checksums.txt" ]; then
  assets="$assets $out/checksums.txt"
else
  echo "there is no checksums.txt in $out, and a release without one is not one." >&2
  exit 1
fi

# Every asset is re-hashed here, which catches a checksums.txt written before the last rebuild.
echo "verifying $out/checksums.txt against what is actually there"
(
  cd "$out"
  if ! sha256sum -c checksums.txt --quiet; then
    echo "the checksums do not match the files. do not publish this." >&2
    exit 1
  fi
)
echo "  every hash matches."
echo

echo "release $version would carry:"
for f in $assets; do
  printf '  %10s  %s\n' "$(du -h "$f" | cut -f1)" "$(basename "$f")"
done
echo

# GitHub refuses a release body over 125000 characters (HTTP 422). Over 120000, publish a copy cut at a line and
# ending in a link to the full file at the tag.
max_notes=120000
if [ -n "$notes_file" ] && [ "$(wc -m <"$notes_file")" -gt "$max_notes" ]; then
  repo="${GITHUB_REPOSITORY:-dovholuknf/atrium}"
  trimmed="$(mktemp)"
  head -c "$max_notes" "$notes_file" | sed '$d' >"$trimmed"
  printf '\n---\n\nThese notes are cut to fit GitHub'"'"'s release body limit. The full list is [%s](https://github.com/%s/blob/%s/%s).\n' \
    "$notes_file" "$repo" "$version" "$notes_file" >>"$trimmed"
  echo "notes: $notes_file is over $max_notes characters, publishing a trimmed copy that links the full file"
  notes_file="$trimmed"
fi

if [ "$publish" != "yes" ]; then
  cat <<EOF
NOTHING WAS PUBLISHED. --publish was not passed.

what it would run:
  gh release create $version --title "atrium $version" ${notes_file:+--notes-file $notes_file} \\
$(for f in $assets; do echo "    $f \\"; done)
    --verify-tag

before that is safe, the tag has to exist and be pushed:
  git tag -a $version -m "atrium $version"
  git push origin $version
EOF
  exit 0
fi

if ! command -v gh >/dev/null 2>&1; then
  echo "gh is not on PATH. it is the only way this script talks to GitHub." >&2
  exit 1
fi

# Without `--verify-tag`, `gh release create` creates a missing tag off whatever HEAD is.
notes_arg=()
[ -n "$notes_file" ] && notes_arg=(--notes-file "$notes_file")
[ -z "$notes_file" ] && notes_arg=(--generate-notes)

# shellcheck disable=SC2086
gh release create "$version" \
  --title "atrium $version" \
  --verify-tag \
  "${notes_arg[@]}" \
  $assets

echo
echo "published $version."
echo
echo "still yours to do, because none of it is automatable from here:"
echo "  - update the scoop bucket: version, url and hash from checksums.txt"
echo "    (or let the autoupdate block in packaging/scoop-atrium.json do it)"
echo "  - nothing is signed. macOS will quarantine the darwin archives."
