#!/usr/bin/env bash
# Build a complete MyGo macOS App bundle using the shared macOS bundle contract.
# Standalone dev builds default to cn.rectcircle.fncpn.mygo (ADR-005); release
# packaging injects cn.rectcircle.fncpn via --bundle-id / BUNDLE_ID.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
if [ "${1:-}" = "--pkg" ]; then
  shift
  exec "$ROOT_DIR/scripts/build-macos-pkg.sh" --ui mygo "$@"
fi

UI=mygo
BUNDLE_ID="${BUNDLE_ID:-cn.rectcircle.fncpn.mygo}"
source "$ROOT_DIR/scripts/macos-app-common.sh"
macos_app_init "$@"

(
  cd "$ROOT_DIR/apps/shared/mygo"
  CGO_ENABLED=0 GOOS=darwin GOARCH="$GO_ARCH" go build \
    -trimpath \
    -ldflags "-s -w" \
    -o "$APP/Contents/MacOS/FnCPN" \
    .
)

macos_app_finish
