#!/usr/bin/env bash
# Build atrium for every platform it runs on, and hash the results.
#
#   scripts/release.sh v0.4.1
#   scripts/release.sh            # dev build of every platform, for a smoke test
#
# It does not sign, publish or tag anything. The version is read, never written.

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$here"

version="${1:-}"
if [ -z "$version" ]; then
  version="$(bash scripts/version.sh)"
fi
# The commit is read from git, and the environment can override it, because the reproducibility probe in
# scripts/cut-release.sh builds in a directory with no .git.
codeid="$(go run ./tools/codeid 2>/dev/null || true)"
commit="${ATRIUM_COMMIT:-$(git rev-parse HEAD 2>/dev/null || echo unknown)}"

# Under build.claude like everything else. It is gitignored, which is what makes
# it safe to fill with binaries.
out="build.claude/release/$version"
rm -rf "$out"
mkdir -p "$out"

echo "atrium $version ($commit)"
echo

# The platforms atrium runs on. The probe in cut-release.sh overrides this to rebuild a single target.
targets="${ATRIUM_TARGETS:-windows/amd64 linux/amd64 linux/arm64 darwin/arm64 darwin/amd64}"

for target in $targets; do
  goos="${target%/*}"
  goarch="${target#*/}"
  ext=""
  [ "$goos" = "windows" ] && ext=".exe"

  name="atrium_${version}_${goos}_${goarch}"
  binary="$out/$name/atrium$ext"
  mkdir -p "$out/$name"

  printf '  %-22s' "$target"
  # CGO_ENABLED=0, because `modernc.org/sqlite` is pure Go and a machine with a C toolchain must not produce a binary
  # that needs one.
  #
  # `-buildvcs=false`, because Go stamps the revision and a dirty flag when it sees a .git, so one commit would build
  # two different binaries in a checkout and in an export.
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build \
    -trimpath \
    -buildvcs=false \
    -ldflags "-s -w \
      -X github.com/dovholuknf/atrium/internal/api.CodeID=$codeid \
      -X github.com/dovholuknf/atrium/internal/cli.Version=$version \
      -X github.com/dovholuknf/atrium/internal/cli.Commit=$commit" \
    -o "$binary" ./cmd/atrium

  # The service scripts travel with the archive, so a user who runs no installer can still register autostart as
  # themselves, with no elevation: `scripts\atrium-service.ps1 install` on Windows, `scripts/atrium-service.sh install`
  # with the unit and the plist elsewhere.
  mkdir -p "$out/$name/scripts"
  if [ "$goos" = "windows" ]; then
    cp scripts/atrium-service.ps1 scripts/atrium-autostart.ps1 "$out/$name/scripts/"
  else
    cp scripts/atrium-service.sh "$out/$name/scripts/"
    mkdir -p "$out/$name/packaging"
    cp packaging/atrium.service packaging/atrium.plist "$out/$name/packaging/"
  fi

  # zip for Windows, because scoop reads one, and tar.gz everywhere else.
  (
    cd "$out"
    if [ "$goos" = "windows" ]; then
      # `zip` is not on a stock Windows box with Git Bash, so PowerShell's `Compress-Archive` is the fallback, looked
      # for by full path as well as on PATH.
      pwsh_exe=""
      for candidate in pwsh powershell.exe \
        /c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe; do
        if command -v "$candidate" >/dev/null 2>&1; then pwsh_exe="$candidate"; break; fi
      done
      if command -v zip >/dev/null 2>&1; then
        zip -q -r "$name.zip" "$name"
      elif [ -n "$pwsh_exe" ]; then
        "$pwsh_exe" -NoProfile -Command \
          "Compress-Archive -Path '$name' -DestinationPath '$name.zip' -Force" >/dev/null
      else
        echo "no zip and no powershell: cannot package the windows build" >&2
        exit 1
      fi
      echo "$name.zip"
    else
      tar -czf "$name.tar.gz" "$name"
      echo "$name.tar.gz"
    fi
  )
done

echo
# One checksum file covering everything, which is the shape every package manager reads.
(
  cd "$out"
  # Collected and not globbed into sha256sum, because a glob that matches nothing is passed through literally and fails
  # under `pipefail`. The probe in cut-release.sh builds one target, so one of the two globs is always empty.
  archives=""
  for f in ./*.zip ./*.tar.gz; do
    [ -e "$f" ] && archives="$archives $f"
  done
  # shellcheck disable=SC2086
  sha256sum $archives | sed 's#\./##' | tee checksums.txt
)

echo
echo "in $out"
echo
echo "not done here, on purpose: nothing is signed, nothing is published, and"
echo "no tag was created. see docs/release/packaging.md for what each ecosystem needs."
