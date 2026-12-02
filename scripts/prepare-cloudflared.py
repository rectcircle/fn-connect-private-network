#!/usr/bin/env python3
"""Stage a pinned official connector in an fnOS package; never download at runtime."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import struct
import sys
import tempfile
import urllib.request

ROOT = Path(__file__).resolve().parent.parent

def stage(architecture, destination):
    lock = json.loads((ROOT / 'packaging/dependencies/cloudflared.json').read_text(encoding='utf-8'))
    asset = lock['assets'][architecture]
    cache = ROOT / '.dev/dependencies/cloudflared' / lock['version']
    cache.mkdir(parents=True, exist_ok=True)
    binary = cache / ('cloudflared-linux-' + architecture)
    if not binary.exists():
        fd, temporary = tempfile.mkstemp(dir=cache)
        try:
            with os.fdopen(fd, 'wb') as output, urllib.request.urlopen(asset['url'], timeout=120) as response:
                shutil.copyfileobj(response, output)
            if hashlib.sha256(Path(temporary).read_bytes()).hexdigest() != asset['sha256']:
                raise ValueError('cloudflared download SHA256 mismatch')
            os.replace(temporary, binary)
        finally:
            if os.path.exists(temporary):
                os.unlink(temporary)
    contents = binary.read_bytes()
    if hashlib.sha256(contents).hexdigest() != asset['sha256']:
        raise ValueError('cached cloudflared SHA256 mismatch')
    if contents[:6] != b'\x7fELF\x02\x01' or struct.unpack_from('<H', contents, 18)[0] != {'amd64': 62, 'arm64': 183}[architecture]:
        raise ValueError('cloudflared ELF architecture mismatch')
    destination = Path(destination)
    destination.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(binary, destination / 'cloudflared')
    (destination / 'cloudflared').chmod(0o755)
    shutil.copyfile(ROOT / 'packaging/dependencies/cloudflared.LICENSE', destination / 'LICENSE')
    (destination / 'manifest.json').write_text(json.dumps({'version': lock['version'], 'architecture': architecture, **asset}, indent=2) + '\n', encoding='utf-8')

if __name__ == '__main__':
    stage(sys.argv[1], sys.argv[2])
