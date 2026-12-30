"""Run a bounded, nonpersistent ARM64 trial on the paired MT6000."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess as sp
import tempfile
from device import BASE, connect, setting

DIGEST = 'f8c3c8a9fd21185ee9696b6ef49577df796cdef1e4b9e9784d724547a81912e9'
ROOT = '/srv/raytone-edge-router/trial-v1'
GUARD = f'''set -eu
[ "$(cat /tmp/sysinfo/board_name)" = glinet,gl-mt6000 ]
[ "$(uname -m)" = aarch64 ]
[ ! -L /srv ] && [ ! -L /srv/raytone-edge-router ] && [ ! -L {ROOT} ] || exit 2
'''
UPLINK = """
route_dev=$(ip -4 route get 1.1.1.1 | awk '{for(i=1;i<NF;i++) if($i=="dev"){print $(i+1);exit}}')
uplink=unknown
for link in wan wwan; do
 status=$(ifstatus "$link" 2>/dev/null || true)
 if [ -n "$route_dev" ] && [ "$(echo "$status" | jsonfilter -e '@.up')" = true ] && [ "$(echo "$status" | jsonfilter -e '@.l3_device')" = "$route_dev" ]; then uplink=$link; fi
done
"""
REQUIRE_UPLINK = UPLINK + 'test "$uplink" != unknown\n'
INSTALL_PREFLIGHT = GUARD + '''
[ -z "$(uci changes)" ]
[ -z "$(netstat -lnt | awk '/:3425 |:18880 |:18881 |:18883 /')" ]
[ -z "$(pidof magpie || true)" ]
[ "$(awk '/MemAvailable/{print $2}' /proc/meminfo)" -gt 350000 ]
[ "$(df -k /overlay | awk 'END{print $4}')" -gt 1200000 ]
'''


PREFLIGHT = INSTALL_PREFLIGHT + REQUIRE_UPLINK


def snapshot(run):
    return dict(s.split('=', 1) for s in run(GUARD + UPLINK + '''
echo uplink=$uplink
echo wan=$(ifstatus wan | jsonfilter -e '@.up')
echo date=$(date -Iseconds)
echo free_KiB=$(df -k /overlay | awk 'END{print $4}')
echo available_KiB=$(awk '/MemAvailable/{print $2}' /proc/meminfo)
echo wwan=$(ifstatus wwan | jsonfilter -e '@.up')
echo config_changes=$(uci changes | wc -l)
for ap in phy0-ap0 phy1-ap0; do
 iw dev "$ap" info >/dev/null
 echo $ap=$(iw dev "$ap" station dump | grep -c 'authorized:.*yes' || true)
done
echo listeners=$(netstat -lnt | awk '/:3425 |:18880 |:18881 |:18883 /{n++}END{print n+0}')
nslookup downloads.openwrt.org 127.0.0.1 >/dev/null && echo dns=ok || echo dns=fail
wget -T 6 -O /dev/null https://downloads.openwrt.org/releases/25.12.6/targets/mediatek/filogic/sha256sums 2>/dev/null && echo https=ok || echo https=fail
''').splitlines())


def ssids():
    values = [setting('ssid24', 'RB_SSID24'), setting('ssid5', 'RB_SSID5')]
    if any(any(c.isspace() or c in '\'"\\' for c in value) for value in values):
        raise ValueError('SSID must not contain whitespace or quotes')
    return values


def build(name, *, setup_digests=None):
    ssid24, ssid5 = ssids()
    flags = f'-s -w -X main.ssid24={ssid24} -X main.ssid5={ssid5}'
    if setup_digests is not None:
        targets = {'windows-amd64', 'macos-universal', 'linux-amd64', 'linux-arm64'}
        if name != 'edgeadmin' or set(setup_digests) != targets:
            raise ValueError('Invalid setup package targets')
        for digest in setup_digests.values():
            if len(digest) != 64 or any(c not in '0123456789abcdef' for c in digest):
                raise ValueError('Invalid setup package digest')
        flags += ' -X main.setupPackageDigests=' + ','.join(f'{t}:{setup_digests[t]}' for t in sorted(targets))
    with tempfile.TemporaryDirectory() as tmp:
        target = Path(tmp, name)
        sp.run(['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags=' + flags, '-o', target, './cmd/'+name],
               cwd=BASE, env=dict(os.environ, CGO_ENABLED='0', GOOS='linux', GOARCH='arm64'), check=True)
        return target.read_bytes()


def upload(run, path, content):
    digest = hashlib.sha256(content).hexdigest()
    run(GUARD + f'''set -C
cat > {path}
[ "$(sha256sum {path} | cut -d ' ' -f1)" = {digest} ]
chmod 755 {path}
''', content, timeout=90)
    return digest


def cleanup(run):
    # Only remove this trial's tagged directory after every child has exited.
    run(GUARD + f'''[ -d {ROOT} ] || exit 0
[ "$(cat {ROOT}/.owner)" = raytone-edge-router-synthetic-trial-v1 ]
for proc in /proc/[0-9]*/exe; do
 case "$(readlink "$proc" || true)" in {ROOT}/*) exit 3;; esac
done
rm -rf {ROOT}
rmdir /srv/raytone-edge-router /srv 2>/dev/null || true
''')


def trial(run, binary, agent=False):
    data = binary.read_bytes()
    if hashlib.sha256(data).hexdigest() != DIGEST:
        raise ValueError('Expect official v0.1.6462 linux-arm64 binary')
    runner = build('trial')
    run(PREFLIGHT)
    result = {'before':snapshot(run)}
    print(result['before'], flush=True)
    run(PREFLIGHT + f'''mkdir -p /srv/raytone-edge-router
mkdir -m 711 {ROOT}
echo raytone-edge-router-synthetic-trial-v1 > {ROOT}/.owner
''')
    try:
        result['runner_sha256'] = upload(run, ROOT+'/trial', runner)
        result['magpie_sha256'] = upload(run, ROOT+'/magpie', data)
        print('ARM64 binaries verified on device', flush=True)
        output = run(PREFLIGHT + f'''cd {ROOT}
mkdir -m 700 state
chown nobody:nogroup state
umask 077
export RB_AGENT_TRIAL={int(agent)}
export GOGC=50 GOMEMLIMIT=32MiB GOMAXPROCS=2
export MAGPIE_ADDR=127.0.0.1:3425 MAGPIE_NO_ACCOUNTS=1 MAGPIE_NO_KEYCHAIN=1
export HOME={ROOT}/state XDG_DATA_HOME={ROOT}/state/data XDG_CACHE_HOME={ROOT}/state/cache XDG_CONFIG_HOME={ROOT}/state/config
export MAGPIE_UPDATE_FEED=http://127.0.0.1:1/disabled
start-stop-daemon -S -c nobody:nogroup -d {ROOT}/state -x {ROOT}/trial || echo failed
''', timeout=125, agent_evidence=result.setdefault('client', {}) if agent else None)
        if output.endswith('failed'):
            raise RuntimeError('Check aborted at '+output.splitlines()[0][:100] if output.startswith('stage=') else 'Runner failed')
        result['test'] = json.loads(output)
    finally:
        cleanup(run)
        result['after'] = snapshot(run)
        print(result['after'], flush=True)
    print(json.dumps(result['test'],indent=2))
    return result


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('mode',choices=('check','trial','agent','cleanup'))
    parser.add_argument('--binary',type=Path)
    parser.add_argument('--out',type=Path)
    args=parser.parse_args()
    with connect() as run:
        if args.mode=='check':
            run(PREFLIGHT)
            print(snapshot(run))
        elif args.mode=='cleanup':
            cleanup(run)
            print(snapshot(run))
        elif args.binary:
            result=trial(run,args.binary,agent=args.mode=='agent')
            if args.out:
                with args.out.open('x') as f:
                    json.dump(result,f,indent=2)
                    f.write('\n')
        else:
            parser.error('--binary required')
