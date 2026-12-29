#!/usr/bin/env bash
# Build the macOS installer, both architectures, from an already-built release.
#
#   scripts/release.sh v0.4.1        # first: the binaries and the archives
#   scripts/package-macos.sh v0.4.1  # then: the .pkg installers
#
# It runs only on a Mac, because `pkgbuild` and `productbuild` ship with Apple's developer tools. On any other platform
# it says so and exits.
#
# It does not notarize, and signs only when ATRIUM_INSTALLER_IDENTITY names a "Developer ID Installer: ..." identity. An
# unsigned .pkg installs after a right-click-open or a one-time Gatekeeper approval. Notarization is listed at the end.

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$here"

version="${1:-}"
if [ -z "$version" ]; then
  version="$(bash scripts/version.sh)"
fi

# The leading v comes off, matching package-linux.sh. `installer` compares versions to decide whether one package
# supersedes another.
pkgversion="${version#v}"

out="build.claude/release/$version"
if [ ! -d "$out" ]; then
  echo "no release at $out" >&2
  echo "build one first:  scripts/release.sh $version" >&2
  exit 1
fi

if [ "$(uname -s)" != "Darwin" ]; then
  echo "scripts/package-macos.sh builds a .pkg and needs Apple's pkgbuild and" >&2
  echo "productbuild, which exist only on macOS. this is $(uname -s)." >&2
  echo "run it on a Mac. the darwin binaries in $out are what it packages." >&2
  exit 2
fi

for tool in pkgbuild productbuild; do
  command -v "$tool" >/dev/null 2>&1 || {
    echo "$tool is not on PATH. install the Xcode command line tools:" >&2
    echo "  xcode-select --install" >&2
    exit 1
  }
done

identity="${ATRIUM_INSTALLER_IDENTITY:-}"
echo "atrium $version -> macOS .pkg (package version $pkgversion)"
if [ -n "$identity" ]; then
  echo "  signing with: $identity"
else
  echo "  UNSIGNED. set ATRIUM_INSTALLER_IDENTITY to sign. see the notes below."
fi
echo

# Any .pkg already here is swept away first, because a run that failed halfway leaves a partial file that would be
# hashed.
rm -f "$out"/*.pkg

# The execute bit can be lost when the payload is unpacked on a case-insensitive volume, so it is set here.
chmod +x packaging/macos/scripts/postinstall

for arch in arm64 amd64; do
  # macOS and its installer call GOARCH amd64 x86_64. The archive directory uses the GOARCH form, the installer metadata
  # Apple's.
  case "$arch" in
    amd64) macarch="x86_64" ;;
    arm64) macarch="arm64" ;;
  esac

  binary="$out/atrium_${version}_darwin_${arch}/atrium"
  if [ ! -f "$binary" ]; then
    echo "  no darwin/$arch binary at $binary, skipping" >&2
    continue
  fi

  printf '  %-6s ' "$arch"

  # The payload root, mirroring an installed system. /usr/local and not /usr/bin, because /usr is on the read-only
  # system volume.
  root="build.claude/macos/$arch/root"
  rm -rf "$root"
  mkdir -p "$root/usr/local/bin" \
           "$root/usr/local/share/atrium" \
           "$root/usr/local/share/doc/atrium"

  cp "$binary" "$root/usr/local/bin/atrium"
  chmod 0755 "$root/usr/local/bin/atrium"

  # The plist template travels with the package, so the postinstall can render it for whoever is at the console, as
  # scripts/atrium-service.sh does.
  cp packaging/atrium.plist "$root/usr/local/share/atrium/atrium.plist"
  cp README.md "$root/usr/local/share/doc/atrium/README.md"
  cp docs/release/packaging.md "$root/usr/local/share/doc/atrium/packaging.md"

  component="build.claude/macos/$arch/atrium-component.pkg"
  pkgbuild \
    --root "$root" \
    --identifier io.github.dovholuknf.atrium \
    --version "$pkgversion" \
    --install-location / \
    --scripts packaging/macos/scripts \
    "$component" >/dev/null

  # The distribution wraps the component so the installer refuses the wrong architecture. A distribution cannot expand a
  # variable, so the @PLACEHOLDERS@ are substituted here.
  dist="build.claude/macos/$arch/distribution.xml"
  sed -e "s#@VERSION@#$pkgversion#g" \
      -e "s#@ARCH@#$macarch#g" \
      -e "s#@TITLE@#atrium $version#g" \
      -e "s#@COMPONENT@#atrium-component.pkg#g" \
      packaging/macos/distribution.xml.in > "$dist"

  final="$out/atrium_${version}_darwin_${arch}.pkg"
  sign=()
  [ -n "$identity" ] && sign=(--sign "$identity")
  productbuild \
    --distribution "$dist" \
    --package-path "build.claude/macos/$arch" \
    "${sign[@]+"${sign[@]}"}" \
    "$final" >/dev/null

  echo "$(basename "$final")"
done

rm -rf build.claude/macos

echo
# One checksum file, rewritten from what is present, and it covers every artefact type. See package-linux.sh.
(
  cd "$out"
  # Collected and not globbed into sha256sum. See package-linux.sh.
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
if [ -z "$identity" ]; then
  cat <<'EOF'
NOTHING WAS SIGNED. To ship this without a Gatekeeper warning the operator must supply:

  1. A "Developer ID Installer" certificate, from an Apple Developer account
     ($99/year). Then re-run with:
       ATRIUM_INSTALLER_IDENTITY="Developer ID Installer: Name (TEAMID)" \
         scripts/package-macos.sh <version>

  2. Notarization, which is a separate step after signing and needs an
     app-specific password or an App Store Connect API key:
       xcrun notarytool submit atrium_<version>_darwin_<arch>.pkg \
         --apple-id you@example.com --team-id TEAMID --password <app-pw> --wait
       xcrun stapler staple atrium_<version>_darwin_<arch>.pkg

An unsigned .pkg still installs: right-click the file and choose Open, or clear
the quarantine with  xattr -d com.apple.quarantine atrium_<version>_darwin_<arch>.pkg
EOF
fi
