"""Raytone Edge Router administration over a pinned SSH connection."""
import argparse
import contextlib
import errno
import http.client
import http.server
import json
from pathlib import Path
import select
import signal
import subprocess
import threading
import time

from device import connect

URL = 'http://127.0.0.1:18882'
WEB = Path(__file__).with_name('console')
ASSETS = {'/': ('index.html', 'text/html'), '/i18n.js': ('i18n.js', 'text/javascript'),
          '/app.js': ('app.js', 'text/javascript'), '/uplinks.js': ('uplinks.js', 'text/javascript'),
          '/app.css': ('app.css', 'text/css')}


class Probe:
    def __init__(self):
        self.lock = threading.Lock()
        self.resources = contextlib.ExitStack()
        self.proc = None
        self.cache = None
        self.updated = 0

    def start(self):
        run = self.resources.enter_context(connect())
        self.proc = run('/srv/raytone-edge-router/edge/edgeadmin ctl', stream=True)

    def close(self):
        self.cache = None
        if self.proc is not None:
            with self.proc as proc:
                proc.stdin.close()
                try:
                    proc.wait(timeout=4)
                except subprocess.TimeoutExpired:
                    proc.kill()
            self.proc = None
        self.resources.close()

    def read(self, command=None):
        with self.lock:
            if not command and self.cache and time.monotonic() - self.updated < 1:
                return self.cache
            try:
                if self.proc is None or self.proc.poll() is not None:
                    self.close()
                    self.start()
                self.proc.stdin.write(json.dumps(command or {'action':'snapshot'}).encode()+b'\n')
                line = bytearray()
                deadline = time.monotonic() + 20
                while not line.endswith(b'\n'):
                    stream = self.proc.stdout
                    if not select.select([stream], [], [], max(0, deadline-time.monotonic()))[0]:
                        raise TimeoutError('等待无线设备超时')
                    chunk = stream.read(65536)
                    if not chunk or len(line) + len(chunk) > 524288:
                        raise ConnectionError('采集连接已结束')
                    line.extend(chunk)
                data = json.loads(line)
                if command:
                    self.cache = None
                    return data
                if data.get('error') or data.get('unavailable'):
                    raise RuntimeError('无法读取完整的双频授权表')
                self.updated = time.monotonic()
                self.cache = data
                return data
            except Exception:
                self.close()
                raise


class Console(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, code, body, kind):
        self.send_response(code)
        self.send_header('Content-Type', kind+'; charset=utf-8')
        self.send_header('Content-Length', str(len(body)))
        self.send_header('Cache-Control', 'no-store')
        self.send_header('X-Content-Type-Options', 'nosniff')
        self.send_header('Referrer-Policy', 'no-referrer')
        self.send_header('Cross-Origin-Resource-Policy', 'same-origin')
        self.send_header('Content-Security-Policy', "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'none'")
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.headers.get('Host') != URL.split('//')[1] or self.headers.get('Origin', URL) != URL:
            return self.reply(403, b'', 'text/plain')
        if self.path in ASSETS:
            file, kind = ASSETS[self.path]
            return self.reply(200, (WEB/file).read_bytes(), kind)
        if self.path not in ('/api/devices', '/api/accounts'):
            return self.reply(404, b'', 'text/plain')
        if self.headers.get('X-Edge-Console') != '1' or self.headers.get('Sec-Fetch-Site', 'same-origin') != 'same-origin':
            return self.reply(403, b'', 'text/plain')
        self.server.active = time.monotonic()
        try:
            if self.path == '/api/accounts':
                data = self.server.probe.read({'action':'status'})
            else:
                data = self.server.probe.read()
        except Exception:
            return self.reply(503, b'{"unavailable":true}', 'application/json')
        self.reply(200, json.dumps(data).encode(), 'application/json')

    def do_POST(self):
        if (self.path != '/api/accounts' or self.headers.get('Host') != URL.split('//')[1] or
                self.headers.get('Origin') != URL or self.headers.get('X-Edge-Console') != '1' or
                self.headers.get('Sec-Fetch-Site', 'same-origin') != 'same-origin' or
                self.headers.get('Content-Type') != 'application/json' or 'Transfer-Encoding' in self.headers):
            return self.reply(403, b'{}', 'application/json')
        try:
            self.connection.settimeout(12)
            size = int(self.headers.get('Content-Length', '0'))
            if not 0 < size <= 32768:
                return self.reply(413,b'{}','application/json')
            cmd = json.loads(self.rfile.read(size))
            if not isinstance(cmd,dict) or cmd.get('action') not in ('create','edit','rotate','disconnect','sessions','audit','providers','provider-switch','fetch-models','remove'):
                raise ValueError()
            data = self.server.probe.read(cmd)
        except ValueError:
            return self.reply(400,b'{}','application/json')
        except Exception:
            return self.reply(503,b'{}','application/json')
        self.reply(409 if 'error' in data else 200,json.dumps(data).encode(),'application/json')


def main():
    args = argparse.ArgumentParser(description=__doc__)
    args.add_argument('--open', action='store_true')
    options = args.parse_args()
    try:
        server = http.server.ThreadingHTTPServer(('127.0.0.1', 18882), Console)
    except OSError as error:
        if error.errno != errno.EADDRINUSE or not options.open:
            raise
        with contextlib.closing(http.client.HTTPConnection('127.0.0.1', 18882, timeout=3)) as client:
            client.request('GET', '/')
            reply = client.getresponse()
            if reply.status != 200 or reply.read(65536) != (WEB/'index.html').read_bytes():
                raise SystemExit('本机端口 18882 被其他程序占用。')
        subprocess.run(['/usr/bin/open', URL+'/'], check=True)
        return
    with server:
        server.daemon_threads = False
        server.probe = Probe()
        def stop(*unused):
            raise KeyboardInterrupt
        signal.signal(signal.SIGTERM, stop)
        signal.signal(signal.SIGHUP, stop)
        try:
            data = server.probe.read()
            print(f"已连接 MT6000，当前 {data['online']} 台。采集进程 RSS {data['rss_kib']} KiB。", flush=True)
            print('管理 Mac 本机访问', URL+'/', '按 Control+C 关闭。', flush=True)
            if options.open:
                subprocess.run(['/usr/bin/open', URL+'/'], check=False)
            server.timeout = 2
            server.active = time.monotonic()
            while True:
                server.handle_request()
        except KeyboardInterrupt:
            pass
        finally:
            with server.probe.lock:
                server.probe.close()


if __name__ == '__main__':
    main()
