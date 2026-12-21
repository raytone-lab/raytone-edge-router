import http.server
import json
import os
import shlex
import pty
import select
import subprocess
import tempfile
import threading
import time
import unittest
from pathlib import Path

from build_setup import ROOT, compile_setup


class StandaloneSetup(unittest.TestCase):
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
            for proxy_var in ['HTTP_PROXY', 'http_proxy']:
                home = folder / proxy_var.replace('HTTP', 'upper').replace('http', 'lower')
                home.mkdir()
                conf = home / '.config/opencode/opencode.json'
                conf.parent.mkdir(parents=True)
                conf.write_text('{"username":"demo"}')
                env = {'PATH': '', 'HOME': str(home), 'USERPROFILE': str(home), 'TMPDIR': temp, 'TERM': 'dumb',
                       'NO_PROXY': 'example.invalid', 'no_proxy': 'example.invalid', proxy_var: f'http://127.0.0.1:{proxy}'}
                initial = sorted(home.rglob('*'))
                result = subprocess.run([app], cwd=folder, env=env, input=b'test-only\n', capture_output=True, timeout=10)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('交互式终端'.encode(), result.stdout)
                self.assertEqual(initial, sorted(home.rglob('*')))
                for action in ['cancel', 'accept', 'repeat']:
                    master, slave = pty.openpty()
                    with subprocess.Popen([app], cwd=folder, env=env, stdin=slave, stdout=slave, stderr=slave) as proc:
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
                            respond('输入已隐藏', b'test-onlx\x7fy')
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
                        restore = output.decode().split("恢复命令 ", 1)[1].strip()
                        self.assertEqual(shlex.split(restore)[:2], [str(app), '--restore'])
                        self.assertNotIn('node.exe', output.decode())
                        written = conf.stat().st_mtime_ns
                    else:
                        self.assertEqual(written, conf.stat().st_mtime_ns)
                        self.assertNotIn(b'[y/N]', output)
                backup, = (home / '.config/raytone-edge/backups').iterdir()
                self.assertEqual(shlex.split(restore)[2], str(backup))
                subprocess.run(shlex.split(restore), env=env, cwd=folder, check=True, timeout=8, capture_output=True)
                self.assertEqual(conf.read_text(), '{"username":"demo"}')
