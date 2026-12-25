#!/usr/bin/env bash

set -euo pipefail
export MACOSX_DEPLOYMENT_TARGET="${MACOSX_DEPLOYMENT_TARGET:-13.0}"
export CGO_CFLAGS="${CGO_CFLAGS:-} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
export CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
export COPYFILE_DISABLE=1
export COPY_EXTENDED_ATTRIBUTES_DISABLE=1

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
UI=mygo
BUNDLE_ID="${BUNDLE_ID:-cn.rectcircle.fncpn}"
CODESIGN_IDENTITY="${CODESIGN_IDENTITY:--}"
PKG_SIGN_IDENTITY="${PKG_SIGN_IDENTITY:-}"
while [ "$#" -gt 0 ]; do
  case "$1" in
    --ui)
      [ "$#" -ge 2 ] || { echo 'Missing --ui value' >&2; exit 2; }
      UI="$2"; shift 2 ;;
    --bundle-id)
      [ "$#" -ge 2 ] && [ -n "$2" ] || { echo 'Missing --bundle-id value' >&2; exit 2; }
      BUNDLE_ID="$2"; shift 2 ;;
    --dev)
      BUNDLE_ID="cn.rectcircle.fncpn.mygo"; shift ;;
    --help|-h)
      echo "Usage: $0 [--ui mygo|native|wails] [--bundle-id <id>] [--dev] (default: --ui mygo --bundle-id cn.rectcircle.fncpn)"
      exit 0 ;;
    *) echo "Unknown option: $1" >&2; exit 2 ;;
  esac
done
case "$UI" in mygo|native|wails) ;; *) echo 'UI must be mygo, native, or wails' >&2; exit 2 ;; esac
# The default MyGo release location stays stable; dev and alternate UI packages are isolated.
if [ -z "${DIST_DIR:-}" ]; then
  if [ "$BUNDLE_ID" != "cn.rectcircle.fncpn" ]; then
    DIST_DIR="${ROOT_DIR}/dist/dev"
  elif [ "$UI" = mygo ]; then
    DIST_DIR="${ROOT_DIR}/dist"
  else
    DIST_DIR="${ROOT_DIR}/dist/${UI}"
  fi
fi
source "${ROOT_DIR}/scripts/release-version.sh"
ARCH="${ARCH:-arm64}"
case "$ARCH" in
  arm64) GO_ARCH=arm64; MACH_ARCH=arm64 ;;
  amd64|x64) ARCH=x64; GO_ARCH=amd64; MACH_ARCH=x86_64 ;;
  *) echo "Unsupported macOS architecture: $ARCH (expected arm64 or x64)" >&2; exit 1 ;;
esac
if [ -n "$PKG_SIGN_IDENTITY" ]; then
  RELEASE_ARTIFACT="${DIST_DIR}/fncpn-${VERSION}-macos-${ARCH}.pkg"
else
  RELEASE_ARTIFACT="${DIST_DIR}/fncpn-${VERSION}-macos-${ARCH}-unsigned.pkg"
fi
if [ "${RELEASE:-0}" = 1 ]; then
 for artifact in "$RELEASE_ARTIFACT"; do
  if [ -e "$artifact" ]; then echo "Refusing to replace release artifact: $artifact" >&2; exit 1; fi
 done
fi
BUILD_DIR="$(mktemp -d "${TMPDIR:-/tmp}/fncpn-macos-pkg.XXXXXX")"
trap 'rm -rf "$BUILD_DIR"' EXIT
PAYLOAD="${BUILD_DIR}/root"
SCRIPTS="${BUILD_DIR}/scripts"
TOOL_DIR="${PAYLOAD}/Library/PrivilegedHelperTools/cn.rectcircle.fncpn"
APP_DIR="${PAYLOAD}/Applications/FnCPN.app"

if [ "$(uname -s)" != "Darwin" ]; then
  echo "macOS package must be built on macOS" >&2
  exit 1
fi
for tool in go python3 pkgbuild pkgutil plutil codesign bsdtar lsbom mkbom gzip iconutil otool lipo; do
  command -v "$tool" >/dev/null || {
    echo "missing build dependency: $tool" >&2
    exit 1
  }
done

mkdir -p \
  "$TOOL_DIR" \
  "${PAYLOAD}/Library/LaunchDaemons" \
  "${PAYLOAD}/Library/LaunchAgents" \
  "${PAYLOAD}/usr/local/bin" \
  "$SCRIPTS" \
  "$DIST_DIR"

(
  cd "$ROOT_DIR"
  go test ./...
  CGO_ENABLED=1 GOOS=darwin GOARCH="$GO_ARCH" CC="clang -arch $MACH_ARCH" go build \
    -trimpath \
    -ldflags "-s -w -X github.com/rectcircle/fn-connect-private-network/internal/version.Revision=${REVISION}" \
    -o "${TOOL_DIR}/fncpn" \
    ./cmd/fncpn
)

# UI builders output a complete App bundle with parameterized Bundle ID (ADR-005).
ARCH="$ARCH" BUNDLE_ID="$BUNDLE_ID" CODESIGN_IDENTITY="$CODESIGN_IDENTITY" \
  "$ROOT_DIR/scripts/build-${UI}-macos.sh" \
  --output "$APP_DIR" --daemon "${TOOL_DIR}/fncpn" --bundle-id "$BUNDLE_ID"
# Installed Apps use the fixed helper path. Standalone Apps bundle their daemon.
rm "${APP_DIR}/Contents/Resources/fncpn"

cp -X "${ROOT_DIR}/apps/macos/packaging/cn.rectcircle.fncpn.privileged.plist" \
  "${PAYLOAD}/Library/LaunchDaemons/"
# The client LaunchAgent is user-managed: ship its template inside the app bundle
# and let the app install it into ~/Library/LaunchAgents on first launch.
mkdir -p "${APP_DIR}/Contents/Resources"
cp -X "${ROOT_DIR}/apps/macos/packaging/cn.rectcircle.fncpn.client.plist" \
  "${APP_DIR}/Contents/Resources/client-agent.plist"
cp -X "${ROOT_DIR}/apps/macos/packaging/install-prompt.applescript" \
  "${ROOT_DIR}/apps/macos/packaging/install-prompt.plist" \
  "${APP_DIR}/Contents/Resources/"
cp -X "${ROOT_DIR}/apps/macos/packaging/scripts/preinstall" "$SCRIPTS/"
cp -X "${ROOT_DIR}/apps/macos/packaging/scripts/postinstall" "$SCRIPTS/"
cp -X "${ROOT_DIR}/apps/macos/packaging/uninstall.sh" "${TOOL_DIR}/"

chmod 0755 \
  "${TOOL_DIR}/fncpn" \
  "${TOOL_DIR}/uninstall.sh" \
  "${APP_DIR}/Contents/MacOS/FnCPN" \
  "${SCRIPTS}/preinstall" \
  "${SCRIPTS}/postinstall"
chmod 0644 \
  "${APP_DIR}/Contents/Resources/install-prompt.applescript" \
  "${APP_DIR}/Contents/Resources/install-prompt.plist" \
  "${APP_DIR}/Contents/Info.plist" \
  "${APP_DIR}/Contents/Resources/client-agent.plist" \
  "${PAYLOAD}/Library/LaunchDaemons/cn.rectcircle.fncpn.privileged.plist"

python3 - "${APP_DIR}/Contents/Info.plist" "$BUNDLE_ID" "$MACOSX_DEPLOYMENT_TARGET" <<'PYINFO'
import pathlib, plistlib, sys
info = plistlib.loads(pathlib.Path(sys.argv[1]).read_bytes())
if info.get("CFBundleIdentifier") != sys.argv[2]:
    sys.exit(f"CFBundleIdentifier mismatch: got {info.get('CFBundleIdentifier')!r}, want {sys.argv[2]!r}")
if info.get("LSMinimumSystemVersion") != sys.argv[3]:
    sys.exit(f"LSMinimumSystemVersion mismatch: got {info.get('LSMinimumSystemVersion')!r}, want {sys.argv[3]!r}")
PYINFO

if [ "$CODESIGN_IDENTITY" = "-" ]; then
  codesign --force --sign - "${TOOL_DIR}/fncpn"
  codesign --force --sign - "${APP_DIR}"
else
  codesign --force --options runtime --timestamp --sign "$CODESIGN_IDENTITY" "${TOOL_DIR}/fncpn"
  codesign --force --options runtime --timestamp --sign "$CODESIGN_IDENTITY" "${APP_DIR}"
fi
codesign --verify --strict "${TOOL_DIR}/fncpn"
codesign --verify --deep --strict "${APP_DIR}"
find "$PAYLOAD" -name '._*' -delete
if find "$PAYLOAD" -name '._*' -print -quit | grep -q .; then
  echo "AppleDouble file remains in package payload" >&2
  exit 1
fi
ln -s "/Library/PrivilegedHelperTools/cn.rectcircle.fncpn/fncpn" \
  "${PAYLOAD}/usr/local/bin/fncpn"

OUTPUT="${DIST_DIR}/fncpn-${VERSION}-macos-${ARCH}-unsigned.pkg"
if [ -n "${PKG_SIGN_IDENTITY:-}" ]; then
  OUTPUT="${DIST_DIR}/fncpn-${VERSION}-macos-${ARCH}.pkg"
fi
PKG_BUNDLE_ID="${BUNDLE_ID:-cn.rectcircle.fncpn}"
RAW_OUTPUT="${BUILD_DIR}/raw.pkg"
FLATTENED_OUTPUT="${BUILD_DIR}/flattened.pkg"
EXPANDED_PACKAGE="${BUILD_DIR}/expanded"
BOM_LIST="${BUILD_DIR}/bom.list"
rm -f "$OUTPUT" "$RAW_OUTPUT" "$FLATTENED_OUTPUT"
# App, helper and launchd templates form one installation unit at fixed paths.
# Explicit metadata is required: older pkgbuild versions default to relocation.
COMPONENT_PLIST="${BUILD_DIR}/components.plist"
python3 - "$COMPONENT_PLIST" <<'PYCOMPONENT'
import plistlib
import sys
with open(sys.argv[1], "wb") as output:
    plistlib.dump([{
        "RootRelativeBundlePath": "Applications/FnCPN.app",
        "BundleIsRelocatable": False,
        "BundleIsVersionChecked": False,
        "BundleHasStrictIdentifier": True,
        "BundleOverwriteAction": "upgrade",
    }], output)
PYCOMPONENT
# The recommended-ownership path can fail while flushing pkgbuild's temporary
# BOM. Preserve source ownership here, then normalize both archive formats below.
pkgbuild \
  --root "$PAYLOAD" \
  --component-plist "$COMPONENT_PLIST" \
  --scripts "$SCRIPTS" \
  --identifier "$PKG_BUNDLE_ID" \
  --version "$PACKAGE_VERSION" \
  --install-location / \
  --ownership preserve \
  --filter '(^|/)\._[^/]*$' \
  --filter '(^|/)\.DS_Store$' \
  "$RAW_OUTPUT"

pkgutil --expand "$RAW_OUTPUT" "$EXPANDED_PACKAGE"
python3 - "$EXPANDED_PACKAGE/PackageInfo" "$PKG_BUNDLE_ID" <<'PYVERIFY'
import sys
import xml.etree.ElementTree as ET
info = ET.parse(sys.argv[1]).getroot()
if info.get("identifier") != sys.argv[2]:
    sys.exit(f"PackageInfo identifier mismatch: got {info.get('identifier')!r}, want {sys.argv[2]!r}")
if info.findall("./relocate/bundle"):
    sys.exit("relocatable bundle found in built package")
if not any(bundle.get("path", "").lstrip("./") == "Applications/FnCPN.app"
           for bundle in info.findall("./bundle")):
    sys.exit("fixed application path missing from built package")
PYVERIFY
lsbom "$EXPANDED_PACKAGE/Bom" |
  awk -F '\t' -v OFS='\t' '
    $1 !~ /(^|\/)\._/ {
      if (NF < 3) exit 1
      $3 = "0/0"
      print
    }
  ' > "$BOM_LIST"
mkbom -i "$BOM_LIST" "$EXPANDED_PACKAGE/Bom.filtered"
mv "$EXPANDED_PACKAGE/Bom.filtered" "$EXPANDED_PACKAGE/Bom"
if lsbom "$EXPANDED_PACKAGE/Bom" | grep -Eq '(^|/)\._'; then
  echo "AppleDouble entry found in built package BOM" >&2
  exit 1
fi
if ! lsbom "$EXPANDED_PACKAGE/Bom" |
  awk -F '\t' 'NF < 3 || $3 != "0/0" {exit 1} END {if (NR == 0) exit 1}'; then
  echo "non-root owner found in built package BOM" >&2
  exit 1
fi
rm -f "$EXPANDED_PACKAGE/Payload"
(
  cd "$PAYLOAD"
  find . -print |
    bsdtar -cf - \
      --format cpio \
      --uid 0 \
      --gid 0 \
      --uname root \
      --gname wheel \
      --no-xattrs \
      --no-mac-metadata \
      --no-recursion \
      -T -
) | gzip -9 > "$EXPANDED_PACKAGE/Payload"
if ! bsdtar -tv --numeric-owner -f "$EXPANDED_PACKAGE/Payload" |
  awk 'NF < 4 || $3 != "0" || $4 != "0" {exit 1} END {if (NR == 0) exit 1}'; then
  echo "non-root owner found in built package payload" >&2
  exit 1
fi
if [ -n "${PKG_SIGN_IDENTITY:-}" ]; then
  pkgutil --flatten "$EXPANDED_PACKAGE" "$FLATTENED_OUTPUT"
  productsign --sign "$PKG_SIGN_IDENTITY" "$FLATTENED_OUTPUT" "$OUTPUT"
  pkgutil --check-signature "$OUTPUT" >/dev/null
else
  pkgutil --flatten "$EXPANDED_PACKAGE" "$OUTPUT"
fi

if pkgutil --payload-files "$OUTPUT" | grep -Eq '(^|/)\._'; then
  echo "AppleDouble file found in built package" >&2
  exit 1
fi

echo "$OUTPUT"
