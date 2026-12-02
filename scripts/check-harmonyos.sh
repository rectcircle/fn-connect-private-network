#!/bin/bash
set -Eeuo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
python3 -m unittest discover -s scripts/harmonyos -p '*_test.py'
go test ./apps/harmonyos/go ./apps/harmonyos/diagnostics/go ./internal/platform/harmonyos ./internal/support ./internal/clienthost ./internal/client
HARMONYOS_NODE=$(PYTHONPATH=scripts/harmonyos python3 -c 'from setup_macos import cli_root; print(cli_root()/"tool/node/bin/node")')
"$HARMONYOS_NODE" apps/harmonyos/tests/multidevice.cjs
"$HARMONYOS_NODE" apps/harmonyos/tests/settings.cjs
"$HARMONYOS_NODE" apps/harmonyos/tests/entry-core.cjs
python3 scripts/sync-version.py --check
python3 scripts/sync-localizations.py --check
python3 scripts/harmonyos/setup_macos.py --check
