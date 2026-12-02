#!/usr/bin/env bash
# Rebuild the architecture-neutral little-endian CO-RE program embedded in Go.
# Installed NASes do not need clang, bpftool, kernel headers or downloads.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
compiler="${BPF_CLANG:-clang}"
cd "$root"
"$compiler" -target bpfel -O2 -g -fdebug-prefix-map="$root"=. -Wall -Werror -c internal/cftcp/bpf/algorithm.bpf.c -o internal/cftcp/bpf/algorithm_bpfel.o
python3 - <<'PYMANIFEST'
import hashlib, json
from pathlib import Path
root = Path('internal/cftcp/bpf')
value = {key: hashlib.sha256((root / name).read_bytes()).hexdigest()
         for name, key in [('algorithm.bpf.c', 'sourceSHA256'), ('algorithm_bpfel.o', 'objectSHA256')]}
(root / 'manifest.json').write_text(json.dumps(value, indent=2) + '\n', encoding='utf-8')
PYMANIFEST
