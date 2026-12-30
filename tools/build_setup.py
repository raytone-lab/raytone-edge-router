import argparse
import gzip
import hashlib
import io
import os
import plistlib
import re
import struct
import subprocess
import sys
import tarfile
import tempfile
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
TARGETS = ('windows-amd64', 'darwin-amd64', 'darwin-arm64', 'linux-amd64', 'linux-arm64')
DOWNLOADS = {
    'windows-amd64': 'raytone-setup-windows.exe',
    'macos-universal': 'raytone-setup-macos.zip',
    'linux-amd64': 'raytone-setup-linux-amd64.tar.gz',
    'linux-arm64': 'raytone-setup-linux-arm64.tar.gz',
}


MAC_LANGUAGES = {
    'zh-Hans': {
        'CFBundleDisplayName': 'Raytone 模型配置',
        'NSLocalNetworkUsageDescription': '在当前 Wi-Fi 下连接 Raytone 路由器，读取授权模型列表。',
    },
    'en': {
        'CFBundleDisplayName': 'Raytone Setup',
        'NSLocalNetworkUsageDescription': 'Connect to your Raytone router over Wi-Fi to get the list of models available to your account.',
    },
}
MAC_RESOURCES = {'Resources/Raytone.icns', *(f'Resources/{lang}.lproj/InfoPlist.strings' for lang in MAC_LANGUAGES)}


def compile_setup(output, target=None, overlay=None):
    env = dict(os.environ, CGO_ENABLED='0')
    if target:
        env['GOOS'], env['GOARCH'] = target.split('-')
    args = ['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags=-s -w']
    if overlay:
        args.append(f'-overlay={overlay}')
    subprocess.run([*args, '-o', output, './cmd/raytone-setup'], env=env, cwd=ROOT, check=True)


def linux_archive(data, target):
    machine = 62 if target == 'linux-amd64' else 183
    if data[:6] != b'\x7fELF\x02\x01' or int.from_bytes(data[18:20], 'little') != machine:
        raise ValueError(f'Expected a {target} executable')
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode='w') as archive:
        entry = tarfile.TarInfo('Raytone-Setup')
        entry.mode = 0o755
        entry.size = len(data)
        archive.addfile(entry, io.BytesIO(data))
    return gzip.compress(buf.getvalue(), compresslevel=9, mtime=0)


def universal_binary(binaries):
    out = bytearray(48)
    struct.pack_into('>II', out, 0, 0xcafebabe, 2)
    for index, (arch, cpu) in enumerate([('amd64', 0x1000007), ('arm64', 0x100000c)]):
        data = binaries['darwin-' + arch]
        magic, actual, subtype = struct.unpack_from('<III', data)
        if magic != 0xfeedfacf or actual != cpu:
            raise ValueError('Expected a macOS ' + arch + ' executable')
        out.extend(bytes(-len(out) % 16384))
        struct.pack_into('>IIIII', out, 8 + index * 20, cpu, subtype, len(out), len(data), 14)
        out.extend(data)
    return out


def macos_requirement(team_id):
    if not isinstance(team_id, str) or not re.fullmatch(r'[A-Z0-9]{10}', team_id):
        raise ValueError('Supply a 10-character Apple Team ID to verify the notarized macOS archive')
    return f'anchor apple generic and certificate leaf[subject.OU] = "{team_id}" and identifier "com.raytone.edge.setup"'


def notarized_archive(path, expected, team_id):
    if sys.platform != 'darwin' or path.is_symlink() or not path.is_file() or path.stat().st_size > 8 << 20:
        raise ValueError('Expected a notarized macOS ZIP on a Mac')
    data = path.read_bytes()
    folder = expected.parent / 'signed'
    app = folder / expected.name
    layout = {'Info.plist', *MAC_RESOURCES, 'MacOS/Raytone-Setup', '_CodeSignature/CodeResources', 'CodeResources'}
    names = {expected.name + '/Contents/' + item for item in layout}
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        files = [entry for entry in archive.infolist() if not entry.is_dir()]
        if len(files) != len(names) or {entry.filename for entry in files} != names or sum(entry.file_size for entry in files) > 20 << 20:
            raise ValueError('Unexpected macOS application layout')
        for entry in archive.infolist():
            if entry.is_dir():
                if not any(name.startswith(entry.filename) for name in names):
                    raise ValueError('Unexpected macOS application directory')
                continue
            executable = entry.filename.endswith('/MacOS/Raytone-Setup')
            mode = entry.external_attr >> 16
            if mode != (0o100755 if executable else 0o100644):
                raise ValueError('Unexpected macOS application permissions')
            file = archive.extract(entry, folder)
            if executable:
                Path(file).chmod(0o755)
    requirement = macos_requirement(team_id)
    subprocess.run(['codesign', '--verify', '--strict', '--all-architectures', '-R=' + requirement, app], check=True)
    subprocess.run(['xcrun', 'stapler', 'validate', app], stdout=subprocess.DEVNULL, check=True)
    for name in ['Info.plist', *MAC_RESOURCES]:
        if (app / 'Contents' / name).read_bytes() != (expected / 'Contents' / name).read_bytes():
            raise ValueError('Notarized app metadata differs from this build')

    def build_id(bundle, arch):
        output = bundle.parent / arch
        subprocess.run(['lipo', bundle / 'Contents/MacOS/Raytone-Setup', '-thin', arch, '-output', output], check=True)
        return subprocess.check_output(['go', 'tool', 'buildid', output]).strip()

    for arch in ['x86_64', 'arm64']:
        actual = build_id(app, arch)
        if not actual or actual != build_id(expected, arch):
            raise ValueError('Notarized app differs from this build. Sign and notarize the updated setup application.')
    return data


def mac_archive(folder, binaries, signed=None, macos_team_id=None):
    app = folder / 'Raytone Setup.app'
    contents = app / 'Contents'
    (contents / 'MacOS').mkdir(parents=True)
    (contents / 'Resources').mkdir()
    (contents / 'Resources/Raytone.icns').write_bytes((ROOT / 'tools/Raytone.icns').read_bytes())
    for lang, strings in MAC_LANGUAGES.items():
        locale = contents / 'Resources' / f'{lang}.lproj'
        locale.mkdir()
        (locale / 'InfoPlist.strings').write_bytes(plistlib.dumps(strings))
    executable = contents / 'MacOS/Raytone-Setup'
    executable.write_bytes(universal_binary(binaries))
    executable.chmod(0o755)
    (contents / 'Info.plist').write_bytes(plistlib.dumps({
        'CFBundleName': 'Raytone Setup',
        'CFBundleDevelopmentRegion': 'zh-Hans',
        **MAC_LANGUAGES['zh-Hans'],
        'CFBundleIdentifier': 'com.raytone.edge.setup',
        'CFBundleExecutable': executable.name,
        'CFBundleIconFile': 'Raytone.icns',
        'CFBundlePackageType': 'APPL',
        'CFBundleShortVersionString': '1.0',
        'CFBundleVersion': '1',
        'LSUIElement': True,
    }))
    if signed is not None:
        return notarized_archive(signed, app, macos_team_id)
    if sys.platform == 'darwin':
        subprocess.run(['codesign', '--force', '--sign', '-', '--timestamp=none', str(app)], check=True)
        subprocess.run(['codesign', '--verify', '--strict', '--all-architectures', str(app)], check=True)
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, 'w') as archive:
        for path in sorted(app.rglob('*')):
            if path.is_file():
                entry = zipfile.ZipInfo(path.relative_to(folder).as_posix())
                entry.create_system = 3
                entry.external_attr = (0o100755 if path == executable else 0o100644) << 16
                archive.writestr(entry, path.read_bytes(), compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
    return buf.getvalue()


def windows_release(path, verified_sha256, unsigned):
    if path.is_symlink() or not path.is_file() or path.stat().st_size > 8 << 20:
        raise ValueError('Expected a Windows release executable')
    data = path.read_bytes()
    if hashlib.sha256(data).hexdigest() != verified_sha256.lower():
        raise ValueError('Windows executable differs from the file verified by SignTool')
    pe = int.from_bytes(unsigned[60:64], 'little')
    checksum = pe + 88
    security_directory = pe + 168
    if len(data) <= len(unsigned) + 8 or security_directory + 8 > len(unsigned):
        raise ValueError('Missing Windows certificate table')
    start, size = struct.unpack_from('<II', data, security_directory)
    if start != len(unsigned) or start + size != len(data) or size % 8 or struct.unpack_from('<IHH', data, start) != (size, 0x200, 2):
        raise ValueError('Invalid Windows certificate table')
    if (data[:checksum] != unsigned[:checksum] or
            data[checksum+4:security_directory] != unsigned[checksum+4:security_directory] or
            data[security_directory+8:start] != unsigned[security_directory+8:]):
        raise ValueError('Signed Windows application differs from this build')
    return data


def build_packages(output, signed=None, *, windows_exe=None, windows_sha256=None, macos_team_id=None):
    if (windows_exe is None) != (windows_sha256 is None):
        raise ValueError('Supply both the signed Windows executable and its verified SHA-256')
    if signed is not None:
        macos_requirement(macos_team_id)
    output.mkdir(parents=True, exist_ok=True)
    hashes = {}
    with tempfile.TemporaryDirectory() as tmp:
        binaries = {}
        for target in TARGETS:
            path = Path(tmp, target)
            compile_setup(path, target)
            data = path.read_bytes()
            if not 0 < len(data) <= 8 << 20:
                raise ValueError(f'Unexpected executable size for {target}')
            binaries[target] = data
        windows = binaries['windows-amd64']
        offset = int.from_bytes(windows[60:64], 'little')
        if windows[:2] != b'MZ' or windows[offset:offset+6] != b'PE\0\0d\x86':
            raise ValueError('Expected a Windows x64 application')
        if windows_exe is not None:
            windows = windows_release(windows_exe, windows_sha256, windows)
        for target in DOWNLOADS:
            if target == 'macos-universal':
                data = mac_archive(Path(tmp), binaries, signed, macos_team_id)
            elif target.startswith('linux-'):
                data = linux_archive(binaries[target], target)
            else:
                data = windows
            if not 0 < len(data) <= 8 << 20:
                raise ValueError(f'Unexpected package size for {target}')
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
    parser.add_argument('--macos-archive', type=Path)
    parser.add_argument('--macos-team-id')
    parser.add_argument('--windows-exe', type=Path)
    parser.add_argument('--windows-sha256')
    args = parser.parse_args()
    packages = build_packages(args.output.resolve(), args.macos_archive, windows_exe=args.windows_exe, windows_sha256=args.windows_sha256, macos_team_id=args.macos_team_id)
    print(','.join(f'{k}:{v}' for k, v in packages.items()))
