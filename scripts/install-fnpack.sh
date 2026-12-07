#!/usr/bin/env bash
set -euo pipefail
# Official fnpack 1.3.4 for Apple Silicon.
output="${1:?Usage: install-fnpack.sh OUTPUT}"
curl --fail --location --retry 3 https://static2.fnnas.com/fnpack/fnpack-1.3.4-darwin-arm64 -o "$output"
printf '7ebe7f98fd4ace4be29991a4c5c7637de265740d6f19db2177d351e5ed307e6f  %s\n' "$output" | shasum -a 256 -c -
chmod 0755 "$output"
