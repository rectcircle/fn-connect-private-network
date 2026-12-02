#!/bin/bash
set -euo pipefail
export PATH=/opt/go/bin:$PATH
test "$(go env GOARCH)" = loong64
cd /workspace
sh scripts/test-linux-activation.sh
cd apps/shared/wails
go test -tags webkit2_41 -timeout 10m ./...
