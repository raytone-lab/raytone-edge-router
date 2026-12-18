// Manufacturing only. Stream once to ucode on a clean unit before first boot.
// Never copy a site's station profiles or reset an already configured device.
import { cursor } from 'uci';
let c=cursor(), zone=null, clients=0;
if (length(c.changes())) die('pending settings');
c.foreach('wireless','wifi-iface',function(w){if (w.mode=='sta') clients++;});
if (clients || c.get('raytone_uplink','main','priority')) die('unit already has an uplink');
if (c.get('network','wwan') && (c.get('network','wwan','proto')!='dhcp' ||
    c.get('network','wwan','device') || c.get('network','wwan','type'))) die('existing wwan');
c.foreach('firewall','zone',function(z){
    let nets=z.network || [];
    if (type(nets)=='string') nets=split(nets,' ');
    if (z.name=='wan') {
        if (zone || z.masq!='1') die('check WAN zone');
        zone={id:z['.name'],nets};
    } else if (index(nets,'wwan')>=0) die('wwan owned by another zone');
});
if (!zone) die('missing WAN zone');
if (!c.get('network','wwan')) {
    if (!c.set('network','wwan','interface') || !c.set('network','wwan','proto','dhcp') ||
        !c.commit('network')) die('network config failed');
}
if (index(zone.nets,'wwan')<0) {
    push(zone.nets,'wwan');
    if (!c.set('firewall',zone.id,'network',zone.nets) || !c.commit('firewall'))
        die('firewall config failed');
}
print('ready\n');
