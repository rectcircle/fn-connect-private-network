#!/usr/bin/env python3
"""Fail builds when the embedded BPF object or source changed without regeneration."""
import hashlib
import json
from pathlib import Path

root = Path(__file__).resolve().parent.parent / 'internal/cftcp/bpf'
manifest = json.loads((root / 'manifest.json').read_text())
for name, key in [('algorithm.bpf.c', 'sourceSHA256'), ('algorithm_bpfel.o', 'objectSHA256')]:
    actual = hashlib.sha256((root / name).read_bytes()).hexdigest()
    if actual != manifest[key]:
        raise SystemExit(f'{name} changed; rebuild using scripts/build-cloudflare-tcp.sh')
