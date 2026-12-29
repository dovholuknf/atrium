#!/usr/bin/env bash
# Build the deb and the rpm, both architectures, from an already-built release.
#
#   scripts/release.sh v0.4.1        # first: the binaries and the archives
#   scripts/package-linux.sh v0.4.1  # then: the packages
#
# Separate from release.sh, because this needs nfpm and release.sh needs only a Go toolchain.

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$here"

version="${1:-}"
if [ -z "$version" ]; then
  version="$(bash scripts/version.sh)"
fi

# The leading v comes off, because dpkg requires an upstream version to begin with a digit. `dev` is left alone.
pkgversion="${version#v}"

out="build.claude/release/$version"
if [ ! -d "$out" ]; then
  echo "no release at $out" >&2
  echo "build one first:  scripts/release.sh $version" >&2
  exit 1
fi

# A copy of nfpm on PATH is used as-is. Otherwise a pinned version is built into build.claude/bin.
nfpm_version="v2.43.0"
nfpm="$(command -v nfpm || true)"
if [ -z "$nfpm" ]; then
  for candidate in "$here/build.claude/bin/nfpm" "$here/build.claude/bin/nfpm.exe"; do
    [ -x "$candidate" ] && nfpm="$candidate" && break
  done
fi
if [ -z "$nfpm" ]; then
  echo "nfpm is not here. building it into build.claude/bin ($nfpm_version)"
  GOBIN="$here/build.claude/bin" go install "github.com/goreleaser/nfpm/v2/cmd/nfpm@$nfpm_version"
  for candidate in "$here/build.claude/bin/nfpm" "$here/build.claude/bin/nfpm.exe"; do
    [ -x "$candidate" ] && nfpm="$candidate" && break
  done
fi
if [ -z "$nfpm" ]; then
  echo "could not build nfpm, so no deb and no rpm." >&2
  exit 1
fi

echo "atrium $version -> deb and rpm (package version $pkgversion)"
echo "  nfpm: $nfpm"
echo

# nfpm does not expand environment variables in `contents.src`, so one fixed path is named in the config and the right
# binary is copied onto it once per architecture.
stage="build.claude/pkg"
mkdir -p "$stage"

# Any package already in here is swept away first. A run that failed halfway leaves a zero-byte .deb behind, and it
# would go into checksums.txt and the release.
rm -f "$out"/*.deb "$out"/*.rpm

for arch in amd64 arm64; do
  binary="$out/atrium_${version}_linux_${arch}/atrium"
  if [ ! -f "$binary" ]; then
    echo "  no linux/$arch binary at $binary, skipping" >&2
    continue
  fi
  cp "$binary" "$stage/atrium"
  for format in deb rpm; do
    printf '  %-5s %-6s ' "$format" "$arch"
    VERSION="$pkgversion" ARCH="$arch" \
      "$nfpm" package -f packaging/nfpm.yaml -p "$format" -t "$out"
  done
done
rm -rf "$stage"

echo
# One checksum file, rewritten from what is present, so a line cannot survive the artefact it describes. It covers the
# archives as well as the packages, because every manifest points at it.
(
  cd "$out"
  # Every artefact type, not only the two this script writes, so running the packagers in any order drops nothing.
  #
  # Collected and not globbed into sha256sum, because a glob that matches nothing is passed through literally and fails
  # the script under `pipefail`.
  artefacts=""
  for f in ./*.zip ./*.tar.gz ./*.deb ./*.rpm ./*.pkg ./*.msi; do
    [ -e "$f" ] && artefacts="$artefacts $f"
  done
  # shellcheck disable=SC2086
  sha256sum $artefacts | sed 's#\./##' | sort -k2 | tee checksums.txt
)

echo
echo "in $out"
echo
echo "nothing was published and nothing was signed. see docs/release/packaging.md."
