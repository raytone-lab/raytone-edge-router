import argparse
import hashlib
import os
import subprocess
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
TARGETS = ('windows-amd64', 'darwin-amd64', 'darwin-arm64', 'linux-amd64', 'linux-arm64')


def compile_setup(output, target=None, overlay=None):
    env = dict(os.environ, CGO_ENABLED='0')
    if target:
        env['GOOS'], env['GOARCH'] = target.split('-')
    args = ['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags=-s -w']
    if overlay:
        args.append(f'-overlay={overlay}')
    subprocess.run([*args, '-o', output, './cmd/raytone-setup'], env=env, cwd=ROOT, check=True)


def build_packages(output):
    output.mkdir(parents=True, exist_ok=True)
    hashes = {}
    with tempfile.TemporaryDirectory() as tmp:
        for target in TARGETS:
            path = Path(tmp, target)
            compile_setup(path, target)
            data = path.read_bytes()
            if not 0 < len(data) <= 8 << 20:
                raise ValueError(f'Unexpected package size for {target}')
            if target == 'windows-amd64':
                offset = int.from_bytes(data[60:64], 'little')
                if data[:2] != b'MZ' or data[offset:offset+6] != b'PE\0\0d\x86':
                    raise ValueError('Expected a Windows x64 application')
            digest = hashlib.sha256(data).hexdigest()
            dest = output / f'setup-{digest}.bin'
            if not dest.exists():
                with dest.open('xb') as f:
                    f.write(data)
                dest.chmod(0o444)
            if dest.is_symlink() or dest.read_bytes() != data or dest.stat().st_mode & 0o222:
                raise ValueError(f'Invalid artifact for {target}')
            hashes[target] = digest
    return hashes


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('output', type=Path)
    args = parser.parse_args()
    print(','.join(f'{k}:{v}' for k, v in build_packages(args.output.resolve()).items()))
