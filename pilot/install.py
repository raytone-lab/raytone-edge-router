"""Install the router service over the paired LAN connection."""
from contextlib import contextmanager
import hashlib
import re
import sys
from pathlib import Path
from run import GUARD, INSTALL_PREFLIGHT, DIGEST, build, connect, upload

EDGE='/srv/raytone-edge-router/edge'
INIT='/etc/init.d/raytone-edge-router'
HOTPLUG='/etc/hotplug.d/net/95-raytone-edge-router'
CHECK=GUARD+f'''
[ ! -L {EDGE} ]
[ "$(cat {EDGE}/owner)" = raytone-edge-router-v1 ]
cd {EDGE}
'''

def prepare_management(run):
    # Provision with the management AP disabled. Verify wired login and both
    # listeners before enabling the AP in the console and printing its card.
    nft = Path(__file__).with_name('raytone-admin.nft').read_bytes()
    script = Path(__file__).with_name('prepare-admin.uc').read_bytes()
    run(GUARD + 'nft -c -f -', nft)
    run(GUARD + 'ucode -c -o /dev/null -', script)
    upload(run,'/etc/raytone-admin.nft',nft)
    if run(GUARD + 'chmod 600 /etc/raytone-admin.nft\numask 077\nucode -',script) != 'ready':
        raise RuntimeError('Check isolated management configuration')
    run(GUARD + '''
fw4 check
ubus call network reload
sleep 3
fw4 check
/etc/init.d/firewall reload
/etc/init.d/dnsmasq reload
nft list chain netdev raytone_admin wired >/dev/null
nft list chain inet raytone_guard input >/dev/null
test "$(uci -q get wireless.rtadmin.disabled)" = 1
''',timeout=40)

def install(run):
    binary=Path('/tmp/magpie-cli-linux-arm64').read_bytes()
    if hashlib.sha256(binary).hexdigest()!=DIGEST: raise ValueError('Magpie checksum mismatch')
    service=build('edgeadmin')
    run(INSTALL_PREFLIGHT+f'''
[ ! -e {EDGE} ] && [ ! -e {INIT} ] && [ ! -e {HOTPLUG} ] || exit 4
[ -z "$(netstat -lnt | grep -E ':(18882|18885) ' || true)" ]
for ap in phy0-ap0 phy1-ap0; do
 [ -S /var/run/hostapd/$ap ]
 [ ! -s /var/run/hostapd-$ap.psk ]
done
test ! -e /usr/libexec/raytone-uplink.uc
test ! -e /etc/init.d/raytone-uplink
test ! -e /etc/config/raytone_uplink
test ! -e /etc/raytone-admin.nft
test -z "$(uci -q get network.rtadmin || true)"
test -z "$(uci -q get wireless.rtadmin || true)"
''')
    # Only the factory installer prepares the DHCP interface. No credentials.
    if run(GUARD+"umask 077; ucode -", Path(__file__).with_name('prepare-uplink.uc').read_bytes()) != 'ready':
        raise RuntimeError('Check empty uplink configuration')
    prepare_management(run)
    run(GUARD+f'''
mkdir -p /srv/raytone-edge-router
mkdir -m 711 {EDGE}
cd {EDGE}
echo raytone-edge-router-v1 >owner
mkdir -m 700 work state
chown network:network work
chown nobody:nogroup state
''')
    upload(run,'/usr/libexec/raytone-uplink.uc',Path(__file__).with_name('raytone-uplink.uc').read_bytes())
    upload(run,'/etc/init.d/raytone-uplink',Path(__file__).with_name('raytone-uplink.init').read_bytes())
    run(CHECK+'chmod 600 /usr/libexec/raytone-uplink.uc\n/etc/init.d/raytone-uplink enable\n/etc/init.d/raytone-uplink start')
    upload(run,EDGE+'/edgeadmin',service)
    upload(run,EDGE+'/magpie',binary)
    upload(run,HOTPLUG,Path(__file__).with_name('raytone-edge-router.hotplug').read_bytes())
    upload(run,INIT,Path(__file__).with_name('raytone-edge-router.init').read_bytes())
    run(CHECK+'''
umask 077
export HOME=$PWD/state XDG_DATA_HOME=$PWD/state/data XDG_CONFIG_HOME=$PWD/state/config XDG_STATE_HOME=$PWD/state/log XDG_CACHE_HOME=$PWD/state/cache TMPDIR=$PWD/state
export MAGPIE_ADDR=127.0.0.1:3425 MAGPIE_NO_ACCOUNTS=1 MAGPIE_NO_KEYCHAIN=1 MAGPIE_UPDATE_FEED=http://127.0.0.1:1/disabled
mg() { start-stop-daemon -S -c nobody:nogroup -d "$PWD/state" -x "$PWD/magpie" -- "$@"; }
mg gateway-key add edgeadmin >work/admin
test -s work/admin
chown network:network work/admin
id=$(mg gateway-key list | awk '/edgeadmin/{print $1}')
[ -n "$id" ]
mg gateway-key admin "$id" local >/dev/null
mg lan tunnels on >/dev/null
/etc/init.d/raytone-edge-router enable
/etc/init.d/raytone-edge-router start
''')

@contextmanager
def staging(run):
    # Keep uploads on the same filesystem so each rename is atomic.
    path = run(CHECK + 'umask 077\nmktemp -d .update.XXXXXX')
    if not re.fullmatch(r'\.update\.[a-zA-Z0-9]{6}', path):
        raise RuntimeError('Unexpected staging path')
    try:
        yield EDGE + '/' + path
    finally:
        run(CHECK + f'rm -f {path}/edgeadmin {path}/init {path}/hotplug\nrmdir {path}')


def upgrade(run):
    data=build('edgeadmin')
    run(CHECK+f'''test ! -e edgeadmin.next
[ ! -e {HOTPLUG} ] || grep -q '^# raytone-edge-router managed$' {HOTPLUG}
grep -q '^edge=/srv/raytone-edge-router/edge$' {INIT}
''')
    with staging(run) as stage:
        upload(run,stage+'/init',Path(__file__).with_name('raytone-edge-router.init').read_bytes())
        upload(run,stage+'/hotplug',Path(__file__).with_name('raytone-edge-router.hotplug').read_bytes())
        upload(run,stage+'/edgeadmin',data)
        run(CHECK+f'''mv {stage}/init {INIT}
mv {stage}/hotplug {HOTPLUG}
chmod 600 work/edge.db*
{INIT} enable
mv {stage}/edgeadmin edgeadmin
/etc/init.d/raytone-edge-router restart
''')

if __name__=='__main__':
    with connect() as run:
        {'install':install,'upgrade':upgrade}[sys.argv[1]](run)
        print('service started')
