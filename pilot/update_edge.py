"""Update only the Raytone Edge Router account service via the paired management link."""
import argparse
import contextlib
import hashlib
import json
import re
import time
from admin import Probe
from device import connect
from install import CHECK, staging
from run import build, upload, DIGEST


def associations(run):
    raw = run(CHECK + '''cat /proc/sys/kernel/random/boot_id
date +%s
for ap in phy0-ap0 phy1-ap0; do iw dev "$ap" station dump; done''')
    boot, now, *lines = raw.splitlines()
    times = {}
    station = None
    for line in lines:
        if line.startswith('Station '):
            station = line.split()[1].lower()
            continue
        match = re.fullmatch(r'associated at \[boottime\]:\s+(\d+\.\d+s)', line.strip())
        if match and station:
            if station in times:
                raise RuntimeError('Ambiguous association')
            times[station] = match[1]
    return boot, int(now), times


def prepare(run):
    boot, now, before = associations(run)
    with contextlib.closing(Probe()) as probe:
        live = probe.read()
        status = probe.read({'action': 'status'})
        if not status['wireless'] or any(a['held'] or not a['synced'] for a in status['accounts']):
            raise RuntimeError('Wait for account synchronization and outstanding requests')
    boot2, end, after = associations(run)
    if boot != boot2 or before != after or end - now > 10:
        raise RuntimeError('Wireless snapshot changed')
    sessions = {d['session']: before[d['mac']] for ap in live['ap'] for d in ap['devices'] if d.get('session')}
    return json.dumps(dict(Boot=boot, At=now, Sessions=sessions)).encode()


def update(run, data):
    prior = run(CHECK + 'sha256sum edgeadmin').split()[0]
    if not re.fullmatch('[0-9a-f]{64}', prior):
        raise RuntimeError('Cannot identify installed binary')
    if prior == hashlib.sha256(data).hexdigest():
        return prior
    guard = CHECK + f'''test ! -L work
test ! -L edgeadmin
test ! -e work/edge.db.handoff
test "$(sha256sum magpie | cut -d ' ' -f1)" = {DIGEST}
test "$(sha256sum edgeadmin | cut -d ' ' -f1)" = {prior}
test "$(ubus call service list '{{"name":"raytone-edge-router"}}' | jsonfilter -e '@["raytone-edge-router"].instances.accounts.running')" = true
'''
    run(guard)
    with staging(run) as stage:
        digest = upload(run, stage + '/edgeadmin', data)
        handoff = prepare(run)
        run(guard + f'''test "$(sha256sum {stage}/edgeadmin | cut -d ' ' -f1)" = {digest}
umask 077
set -C
cat > work/edge.db.handoff
chown network:network work/edge.db.handoff
mv {stage}/edgeadmin edgeadmin
ubus call service signal '{{"name":"raytone-edge-router","instance":"accounts","signal":15}}'
''', handoff)
    for _ in range(15):
        time.sleep(1)
        if run(CHECK + '''test ! -e work/edge.db.handoff && netstat -lnt | grep -cE '192[.]168[.]8[.]1:(18882|18885) ' || true''') == '2':
            active = run(CHECK + 'sha256sum /proc/$(pidof edgeadmin)/exe').split()[0]
            if active == digest:
                return digest
    raise RuntimeError('Check the accounts instance and redeploy a known good build if needed')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.parse_args()
    from setup_packages import build_packages, publish_package
    packages = build_packages()
    hashes = {target: hashlib.sha256(data).hexdigest() for target, data in packages.items()}
    service = build('edgeadmin', setup_digests=hashes)
    with connect() as execute:
        for target, package in packages.items():
            print(target, 'SHA256', publish_package(execute, package))
        print('Raytone Edge Router SHA256', update(execute, service))
