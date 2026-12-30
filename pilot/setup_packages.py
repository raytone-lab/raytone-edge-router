import gzip
import hashlib
import re
import subprocess
import sys
import tempfile
from pathlib import Path

from device import BASE, setting
from install import CHECK, staging


def team_id():
    value = setting('apple_team_id', 'APPLE_TEAM_ID')
    if not re.fullmatch(r'[A-Z0-9]{10}', value):
        raise ValueError('Expected a 10-character Apple Team ID')
    return value


def build_command(temp, local):
    return [
        sys.executable, '-B', str(BASE / 'tools/build_setup.py'), temp,
        '--macos-archive', str(local / 'raytone-setup-macos.zip'),
        '--macos-team-id', team_id(),
        '--windows-exe', str(local / 'raytone-setup-windows.exe'),
        '--windows-sha256', (local / 'raytone-setup-windows.sha256').read_text().strip(),
    ]


def build_packages():
    with tempfile.TemporaryDirectory() as temp:
        local = BASE / '.local'
        manifest = subprocess.check_output(build_command(temp, local), text=True)
        hashes = dict(item.split(':', 1) for item in manifest.strip().split(','))
        return {target: Path(temp, f'setup-{digest}.bin').read_bytes() for target, digest in hashes.items()}


def publish_package(run, data):
    digest = hashlib.sha256(data).hexdigest()
    filename = f'setup-{digest}.bin'
    state = run(CHECK + f'''test ! -L {filename}
if test -e {filename}; then
    test -f {filename}
    test "$(ls -ln {filename} | cut -c1-10)" = "-r--r--r--"
    test "$(sha256sum {filename} | cut -d ' ' -f1)" = {digest}
    echo present
else
    test "$(df -k . | awk 'END{{print $4}}')" -gt 65000
    echo absent
fi''')
    if state == 'absent':
        with staging(run) as stage:
            run(CHECK + f'''set -C
umask 077
gzip -dc > {stage}/edgeadmin
test "$(sha256sum {stage}/edgeadmin | cut -d ' ' -f1)" = {digest}
chmod 0444 {stage}/edgeadmin
test ! -e {filename}
mv {stage}/edgeadmin {filename}
''', gzip.compress(data, compresslevel=3, mtime=0), timeout=180)
    elif state != 'present':
        raise RuntimeError('Unexpected setup package state')
    return digest
