import hashlib
import http.server
import io
import json
import os
import plistlib
import shlex
import pty
import select
import struct
import subprocess
import tarfile
import tempfile
import threading
import time
import unittest
import zipfile
from pathlib import Path

from build_setup import DOWNLOADS, ROOT, build_packages, compile_setup, linux_archive, macos_requirement, windows_release


class StandaloneSetup(unittest.TestCase):
    def test_notarized_macos_archive_requires_configured_team_id(self):
        self.assertEqual(macos_requirement('ABCDE12345'), 'anchor apple generic and certificate leaf[subject.OU] = "ABCDE12345" and identifier "com.raytone.edge.setup"')
        for invalid in [None, '', 'ABCDE1234', 'abcde12345', 'ABCDE123456', 'ABCDE1234"']:
            with self.assertRaises(ValueError):
                macos_requirement(invalid)
        with tempfile.TemporaryDirectory() as temp:
            with self.assertRaises(ValueError):
                build_packages(Path(temp), signed=Path(temp) / 'missing.zip')

    def test_archives_match_their_architectures_and_preserve_execution_permissions(self):
        with tempfile.TemporaryDirectory() as temp:
            folder = Path(temp)
            digests = build_packages(folder)
            self.assertEqual(set(digests), {'macos-universal', 'linux-amd64', 'linux-arm64', 'windows-amd64'})
            self.assertEqual(set(folder.iterdir()), {folder / f'setup-{d}.bin' for d in digests.values()})
            for target, digest in digests.items():
                with self.subTest(target=target):
                    path = folder / f'setup-{digest}.bin'
                    data = path.read_bytes()
                    self.assertEqual(path.stat().st_mode & 0o777, 0o444)
                    self.assertEqual(hashlib.sha256(data).hexdigest(), digest)
                    self.assertLessEqual(len(data), 8 << 20)
                    if target == 'windows-amd64':
                        self.assertTrue(data.startswith(b'MZ'))
                        continue
                    if target.startswith('linux-'):
                        with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as archive:
                            self.assertEqual(archive.getnames(), ['Raytone-Setup'])
                            entry = archive.getmember('Raytone-Setup')
                            self.assertTrue(entry.isfile())
                            self.assertEqual(entry.mode, 0o755)
                            binary = archive.extractfile(entry).read()
                            self.assertEqual(binary[:6], b'\x7fELF\x02\x01')
                            machine = struct.unpack_from('<H', binary, 18)[0]
                            self.assertEqual(machine, 62 if target == 'linux-amd64' else 183)
                            for name in DOWNLOADS:
                                if name.startswith('linux-') and name != target:
                                    with self.assertRaises(ValueError):
                                        linux_archive(binary, name)
                        continue
                    base = 'Raytone Setup.app/Contents/'
                    with zipfile.ZipFile(io.BytesIO(data)) as archive:
                        info = plistlib.loads(archive.read(base + 'Info.plist'))
                        self.assertEqual(info['CFBundleIdentifier'], 'com.raytone.edge.setup')
                        self.assertEqual(archive.read(base + 'Resources/' + info['CFBundleIconFile'])[:4], b'icns')
                        for locale, label, text in [('en', 'Raytone Setup', 'Wi-Fi'), ('zh-Hans', 'Raytone 模型配置', '授权模型')]:
                            resource = base + 'Resources/' + locale + '.lproj/InfoPlist.strings'
                            values = plistlib.loads(archive.read(resource))
                            self.assertEqual(values['CFBundleDisplayName'], label)
                            self.assertIn(text, values['NSLocalNetworkUsageDescription'])
                            self.assertEqual(archive.getinfo(resource).external_attr >> 16, 0o100644)
                        entry = base + 'MacOS/' + info['CFBundleExecutable']
                        self.assertEqual([i.filename for i in archive.infolist() if (i.external_attr >> 16) & 0o111], [entry])
                        binary = archive.read(entry)
                        self.assertEqual(struct.unpack_from('>II', binary), (0xcafebabe, 2))
                        for i, expected in enumerate([0x1000007, 0x100000c]):
                            cpu, _, offset, size, align = struct.unpack_from('>IIIII', binary, 8 + i * 20)
                            self.assertEqual(cpu, expected)
                            self.assertEqual(offset % (1 << align), 0)
                            self.assertLessEqual(offset + size, len(binary))
                            self.assertEqual(struct.unpack_from('<II', binary, offset), (0xfeedfacf, cpu))

    def test_windows_release_binds_verified_digest_and_exact_build(self):
        with tempfile.TemporaryDirectory() as temp:
            exe = Path(temp) / 'setup.exe'
            pe = 128
            unsigned = bytearray(512)
            struct.pack_into('<I', unsigned, 60, pe)
            unsigned[pe:pe+6] = bytes.fromhex('504500006486')
            signed = unsigned + struct.pack('<IHH8s', 16, 0x200, 2, b'fixture')
            struct.pack_into('<I', signed, pe+88, 123)
            struct.pack_into('<II', signed, pe+168, len(unsigned), 16)
            exe.write_bytes(signed)
            digest = hashlib.sha256(signed).hexdigest()
            self.assertEqual(windows_release(exe, digest, unsigned), signed)
            for index in range(len(signed)):
                changed = signed.copy()
                changed[index] ^= 1
                exe.write_bytes(changed)
                with self.assertRaises(ValueError):
                    windows_release(exe, digest, unsigned)
                if index < len(unsigned) and not pe+88 <= index < pe+92:
                    with self.assertRaises(ValueError):
                        windows_release(exe, hashlib.sha256(changed).hexdigest(), unsigned)
            for invalid in [unsigned, signed[:-1], signed + b'extra']:
                exe.write_bytes(invalid)
                with self.assertRaises(ValueError):
                    windows_release(exe, hashlib.sha256(invalid).hexdigest(), unsigned)

    def test_standalone_without_external_runtime(self):
        requests = []

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                requests.append((self.server.server_port, self.path, self.headers.get('Authorization')))
                self.send_response(200)
                self.send_header('Content-Type', 'application/json')
                self.end_headers()
                self.wfile.write(b'{"data":[{"id":"local-test-model"}]}')

        def endpoint():
            server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Handler)
            self.addCleanup(server.server_close)
            self.addCleanup(server.shutdown)
            threading.Thread(target=server.serve_forever, daemon=True).start()
            return server.server_port

        direct, proxy = endpoint(), endpoint()
        with tempfile.TemporaryDirectory() as temp:
            folder = Path(temp).resolve()
            source = ROOT / "cmd/raytone-setup/clients.go"
            host = '192.168.8.1:18885'
            self.assertEqual(source.read_text().count(host), 1)
            local = folder / 'clients.go'
            local.write_text(source.read_text().replace(host, f'127.0.0.1:{direct}'))
            overlay = folder / 'overlay.json'
            overlay.write_text(json.dumps({'Replace': {str(source): str(local)}}))
            app = folder / "测试 user's setup (1)"
            compile_setup(app, overlay=overlay)
            (folder / '.env').write_text('XDG_CONFIG_HOME=/invalid\n')
            for proxy_var, language in [('HTTP_PROXY', 'zh-CN'), ('http_proxy', 'en')]:
                english = language == 'en'
                home = folder / proxy_var.replace('HTTP', 'upper').replace('http', 'lower')
                home.mkdir()
                conf = home / '.config/opencode/opencode.json'
                conf.parent.mkdir(parents=True)
                conf.write_text('{"username":"demo"}')
                env = {'RAYTONE_SETUP_LANG': language, 'PATH': '', 'HOME': str(home), 'USERPROFILE': str(home), 'TMPDIR': temp, 'TERM': 'dumb',
                       'NO_PROXY': 'example.invalid', 'no_proxy': 'example.invalid', proxy_var: f'http://127.0.0.1:{proxy}'}
                initial = sorted(home.rglob('*'))
                result = subprocess.run([app, "--cli"], cwd=folder, env=env, input=b'test-only\n', capture_output=True, timeout=10)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(('interactive terminal' if english else '交互式终端').encode(), result.stdout)
                self.assertEqual(initial, sorted(home.rglob('*')))
                for action in ['cancel', 'accept', 'repeat']:
                    master, slave = pty.openpty()
                    with subprocess.Popen([app, "--cli"], cwd=folder, env=env, stdin=slave, stdout=slave, stderr=slave) as proc:
                        os.close(slave)
                        output = b''
                        try:
                            def respond(prompt, value):
                                nonlocal output
                                deadline = time.monotonic() + 7
                                while prompt.encode() not in output and time.monotonic() < deadline:
                                    if select.select([master], [], [], 0.2)[0]:
                                        chunk = os.read(master, 65536)
                                        if not chunk:
                                            break
                                        output += chunk
                                self.assertIn(prompt, output.decode(errors='replace'))
                                os.write(master, value + b'\r')
                            respond('input hidden' if english else '输入已隐藏', b'test-onlx\x7fy')
                            if action != 'repeat':
                                respond('[y/N]', b'y' if action == 'accept' else b'n')
                            limit = time.monotonic() + 6
                            while proc.poll() is None or select.select([master], [], [], 0)[0]:
                                if not select.select([master], [], [], 0.1)[0]:
                                    if time.monotonic() > limit:
                                        self.fail('setup timed out')
                                    continue
                                try:
                                    chunk = os.read(master, 65536)
                                except OSError:
                                    break
                                if not chunk:
                                    break
                                output += chunk
                            self.assertEqual(proc.wait(timeout=4), 0)
                        finally:
                            if proc.poll() is None:
                                proc.kill()
                            os.close(master)
                    self.assertNotIn(b'test-onl', output)
                    self.assertEqual(requests.pop(), (direct, '/v1/models', 'Bearer test-only'))
                    self.assertEqual(requests, [])
                    if action == 'cancel':
                        self.assertEqual(initial, sorted(home.rglob('*')))
                    elif action == 'accept':
                        self.assertIn('local-test-model', conf.read_text())
                        restore = output.decode().split("Restore command " if english else "恢复命令 ", 1)[1].strip()
                        self.assertEqual(shlex.split(restore)[:2], [str(app), '--restore'])
                        self.assertNotIn('node.exe', output.decode())
                        written = conf.stat().st_mtime_ns
                    else:
                        self.assertEqual(written, conf.stat().st_mtime_ns)
                        self.assertNotIn(b'[y/N]', output)
                backup, = (home / '.config/raytone-edge/backups').iterdir()
                self.assertEqual(shlex.split(restore)[2], str(backup))
                result = subprocess.run(shlex.split(restore), env=env, cwd=folder, check=True, timeout=8, capture_output=True)
                self.assertIn(('Restored' if english else '已恢复').encode(), result.stdout)
                self.assertEqual(conf.read_text(), '{"username":"demo"}')
