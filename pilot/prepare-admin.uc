// MT6000 provisioning. Add only new sections. Keep the AP off until the
// firewall, DHCP and management service have been checked through LAN 5.
import { cursor } from 'uci';
import { open, readfile } from 'fs';
let c=cursor();
if (length(c.changes())) die('pending settings');
let lan=c.get('network','lan','ipaddr');
if (type(lan)=='array' && length(lan)==1) lan=lan[0];
if (c.get('network','lan','device')!='br-lan' || index(['192.168.8.1','192.168.8.1/24'],lan)<0 ||
    c.get('wireless','radio0','band')!='2g' || !readfile('/sys/class/net/lan5/brport/port_no') ||
    !readfile('/etc/raytone-admin.nft')) die('check board settings');
c.foreach('firewall','zone',function(z){
    if (z.name=='rtadmin' || index(z.network || [],'rtadmin')>=0) die('existing zone');
});
c.foreach('network','device',function(d){
    if (d.name=='br-rtadmin') die('existing bridge');
});
c.foreach('wireless','wifi-iface',function(w){
    if (w.ifname=='rtadmin0' || w.network=='rtadmin') die('existing AP');
});
if (system("ip -4 route show match 192.168.9.1 | grep -v '^default ' | grep -q .")==0)
    die('check management subnet');
let rng=open('/dev/urandom','r');
let suffix=hexenc(rng.read(2)), secret=hexenc(rng.read(12));
if (length(suffix)!=4 || length(secret)!=24) die('random source');
function add(pkg,id,kind,values) {
    if (c.get(pkg,id) || !c.set(pkg,id,kind)) die('section conflict');
    for (let k,v in values) if (!c.set(pkg,id,k,v)) die('option failed');
}
add('network','rtadmin_bridge','device',{type:'bridge',name:'br-rtadmin',bridge_empty:'1'});
add('network','rtadmin','interface',{device:'br-rtadmin',proto:'static',ipaddr:'192.168.9.1',
    netmask:'255.255.255.0',delegate:'0'});
// No default gateway or DNS. This network only serves local administration.
add('dhcp','rtadmin','dhcp',{interface:'rtadmin',start:'100',limit:'50',leasetime:'12h',
    dhcpv4:'server',ra:'disabled',dhcpv6:'disabled',ndp:'disabled',dhcp_option:['3','6']});
add('firewall','rtadmin','zone',{name:'rtadmin',network:['rtadmin'],input:'REJECT',forward:'REJECT',output:'ACCEPT'});
add('firewall','rtadmin_dhcp','rule',{name:'Management-DHCP',family:'ipv4',src:'rtadmin',
    proto:'udp',src_port:'68',dest_port:'67',target:'ACCEPT'});
add('firewall','rtadmin_web','rule',{name:'Management-Web',family:'ipv4',src:'rtadmin',
    proto:'tcp',src_ip:'192.168.9.0/24',dest_ip:'192.168.9.1',dest_port:'80 18882',target:'ACCEPT'});
add('firewall','rtadmin_guard','include',{type:'nftables',position:'ruleset-post',path:'/etc/raytone-admin.nft'});
add('wireless','rtadmin','wifi-iface',{device:'radio0',mode:'ap',network:'rtadmin',ifname:'rtadmin0',
    disabled:'1',isolate:'1',encryption:'sae-mixed',wps_pushbutton:'0',ssid:'Raytone-Admin-'+uc(suffix),key:secret});
for (let pkg in ['firewall','network','dhcp','wireless']) if (!c.commit(pkg)) die('commit failed');
print('ready\n');
