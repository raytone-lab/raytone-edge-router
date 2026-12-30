"""Pinned SSH transport from the management Mac. No changes to known_hosts."""
import base64
import contextlib
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import stat
import subprocess as sp
import tempfile

HOST = os.environ.get('RB_ROUTER_HOST', '192.168.8.1')
BASE = Path(__file__).resolve().parents[1]
NETWORK = ipaddress.ip_network(HOST + '/24', strict=False)


def local_settings():
    path = BASE / '.local' / 'settings.json'
    try:
        status = path.lstat()
    except FileNotFoundError:
        return {}
    if not stat.S_ISREG(status.st_mode) or status.st_mode & 0o077:
        raise RuntimeError('Local settings must be a private regular file')
    data = json.loads(path.read_text())
    if not isinstance(data, dict) or any(not isinstance(k, str) or not isinstance(v, str) for k, v in data.items()):
        raise RuntimeError('Check local settings')
    return data


def setting(name, env):
    value = os.environ.get(env)
    if value:
        return value
    value = local_settings().get(name)
    if value:
        return value
    raise RuntimeError(f'Set {env} or {name} in .local/settings.json')


def local_record_text():
    records = list(BASE.parent.glob('000*.md'))
    if len(records) != 1:
        raise RuntimeError('Check local device record')
    record = records[0]
    status = record.lstat()
    if (not stat.S_ISREG(status.st_mode) or status.st_uid != os.getuid()
            or status.st_mode & 0o077):
        raise RuntimeError('Check local device record permissions')
    return record.read_text()


def router_fingerprint():
    value = os.environ.get('RB_ROUTER_FINGERPRINT')
    if not value:
        value = local_settings().get('router_fingerprint')
    if not value and os.environ.get('RB_USE_LOCAL_RECORD') == '1':
        values = re.findall(r'SHA256:([A-Za-z0-9+/=]+)', local_record_text())
        if len(values) != 1:
            raise RuntimeError('Check local device record fingerprint')
        value = values[0]
    if not value:
        raise RuntimeError('Set RB_ROUTER_FINGERPRINT, router_fingerprint in .local/settings.json, or RB_USE_LOCAL_RECORD=1')
    value = value.removeprefix('SHA256:').rstrip('=')
    if not re.fullmatch(r'[A-Za-z0-9+/]{43}', value):
        raise RuntimeError('Check router host key fingerprint')
    return value


def physical_devices():
    output = sp.check_output(['/usr/sbin/networksetup', '-listallhardwareports'], text=True)
    devices = []
    port = None
    for line in output.splitlines():
        if line.startswith('Hardware Port: '):
            port = line.removeprefix('Hardware Port: ')
        elif line.startswith('Device: ') and port is not None:
            if port.lower() != 'wi-fi':
                devices.append(line.removeprefix('Device: '))
            port = None
    return devices


def interface_address(interface):
    try:
        address = sp.check_output(
            ['/usr/sbin/ipconfig', 'getifaddr', interface], text=True, stderr=sp.DEVNULL).strip()
    except sp.CalledProcessError:
        return None
    try:
        ip = ipaddress.ip_address(address)
    except ValueError:
        return None
    if (ip not in NETWORK or ip in (NETWORK.network_address, NETWORK.broadcast_address)
            or address == HOST):
        return None
    route = sp.run(['/sbin/route', '-n', 'get', '-ifscope', interface, HOST],
                   text=True, capture_output=True)
    if route.returncode or f'interface: {interface}' not in map(str.strip, route.stdout.splitlines()):
        return None
    return address


def wired_link():
    links = [(interface, address) for interface in physical_devices()
             if (address := interface_address(interface))]
    if len(links) != 1:
        raise RuntimeError('Check the physical LAN 5 management link first')
    return links[0]


def wired_address():
    return wired_link()[1]


@contextlib.contextmanager
def connect():
    fingerprint = router_fingerprint()
    # Resolve the current lease for each connection. Bind the SSH socket to Ethernet
    # even when Wi-Fi is also connected to this router.
    interface, source = wired_link()
    scan = sp.check_output(['ssh-keyscan', '-T', '4', '-t', 'ed25519', HOST], stderr=sp.DEVNULL)
    scan, = [line for line in scan.splitlines(keepends=True) if line.startswith(HOST.encode() + b' ')]
    name, kind, key = scan.split()
    digest = hashlib.sha256(base64.b64decode(key, validate=True)).digest()
    if (name != HOST.encode() or kind != b'ssh-ed25519' or
            base64.b64encode(digest).decode().rstrip('=') != fingerprint):
        raise RuntimeError('Unexpected router identity')
    with tempfile.TemporaryDirectory(prefix='rb-', dir='/tmp') as tmp:
        hosts = Path(tmp, 'pinned')
        hosts.write_bytes(scan)
        env = os.environ.copy()
        if env.get('RB_USE_LOCAL_RECORD') == '1':
            helper = Path(tmp, 'ask')
            helper.write_text('''#!/usr/bin/env python3
import os, pathlib, re, stat
p, = pathlib.Path(os.environ['RB_ROOT']).glob('000*.md')
s = p.lstat()
if not stat.S_ISREG(s.st_mode) or s.st_uid != os.getuid() or s.st_mode & 0o077:
    raise SystemExit(1)
section = p.read_text().split('## ')[1]
if 'OpenWrt' not in section.splitlines()[0]:
    raise SystemExit(1)
value, = [v for line in section.splitlines()[:6] if '密码' in line for v in re.findall('`([^`]+)`', line)]
print(value)
''')
            helper.chmod(0o700)
            env.update(SSH_ASKPASS=str(helper), SSH_ASKPASS_REQUIRE='force', RB_ROOT=str(BASE.parent))
        proxy = f'/usr/bin/nc -4 -n -b {interface} -s {source} {HOST} 22'
        args = ['ssh', '-F', '/dev/null', '-T', '-oProxyCommand=' + proxy, '-oConnectTimeout=5',
                '-oNumberOfPasswordPrompts=1', '-oStrictHostKeyChecking=yes',
                '-oGlobalKnownHostsFile=/dev/null', '-oHostKeyAlgorithms=ssh-ed25519',
                '-oUserKnownHostsFile=' + str(hosts), 'root@' + HOST]

        def execute(script, data=b'', timeout=25, agent_evidence=None, *, stream=False, agent_client=None):
            if stream:
                return sp.Popen(args + [script], stdin=sp.PIPE, stdout=sp.PIPE, stderr=sp.DEVNULL,
                                env=env, bufsize=0)
            if agent_evidence is not None:
                from agent import run_agent
                return run_agent(args, env, script, agent_evidence, data, agent_client)
            result = sp.run(args + [script], input=data, env=env, capture_output=True, timeout=timeout)
            if result.returncode:
                # Never print the command or remote output. It may contain a secret.
                raise RuntimeError(f'Router command failed ({result.returncode})')
            return result.stdout.decode().strip()
        yield execute
