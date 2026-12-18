// One request from raytone-uplink's private pipe. No user supplied commands,
// configuration paths or UCI option names. Replies contain public fields only.
import { cursor } from 'uci';
import { connect } from 'ubus';
import { stdin, readfile } from 'fs';
import { sha256 } from 'digest';

let req = json(stdin.read('line'));
let c = cursor();
let cfg = 'raytone_uplink';
let bus = connect(null, 30000);
let allowed = [36,40,44,48,149,157,161];

function fail(reason) { die(reason); }
function check(ok) { if (!ok) fail('storage'); }
function valid(s, min, max) {
    if (type(s) != 'string' || length(s)<min || length(s)>max) return false;
    for (let i=0; i<length(s); i++)
        if (ord(s,i)<32 || ord(s,i)==127) return false;
    return true;
}
function band(ch) { return ch == 'auto' ? 'radio0' : 'radio1'; }
function usable(ch) { return ch === 'auto' || index(allowed,+ch)>=0 && sprintf('%d',+ch)===ch; }
function scan(radio) {
    if (radio != 'radio0' && radio != 'radio1') fail('invalid');
    let root = radio == 'radio0' ? 'phy0-' : 'phy1-';
    let device = readfile('/sys/class/net/'+root+'sta0/ifindex') ? root+'sta0' : root+'ap0';
    let result = bus.call('iwinfo','scan',{device});
    if (type(result.results) != 'array') fail('scan');
    let list = [], known = {};
    for (let r in result.results) {
        if (!valid(r.ssid,1,32) || !r.channel || (r.channel<=14) != (radio=='radio0')) continue;
        let e=r.encryption || {}, auth=e.authentication || [];
        let psk=index(auth,'psk')>=0 && index(e.wpa || [],2)>=0;
        let sae=index(auth,'sae')>=0;
        let encryption=sae ? (psk?'sae-mixed':'sae') : psk?'psk2':'';
        let k=sprintf('%J',[r.ssid,encryption,r.channel]);
        if (known[k] && known[k].signal >= r.signal) continue;
        known[k]={ssid:r.ssid, channel:r.channel, signal:r.signal, encryption,
                  supported:!!encryption && (radio=='radio0' || index(allowed,r.channel)>=0)};
    }
    for (let k,v in known) push(list,v);
    sort(list,(a,b)=>b.signal-a.signal);
    return {networks:slice(list,0,128)};
}

function profiles() {
    let ids=c.get(cfg,'main','priority') || [];
    if (type(ids)!='array') fail('settings');
    let items=[], active=[], seen={};
    c.foreach('wireless','wifi-iface',function(w) {
        if (w.mode=='sta' && w.network=='wwan' && w.disabled!='1') push(active,w['.name']);
    });
    for (let id in ids) {
        if (!match(id,/^[a-zA-Z0-9_]+$/) || id=='priority' || id=='enabled' || seen[id]) fail('settings');
        let w=c.get_all('wireless',id);
        if (!w) continue;
        if (w['.type']!='wifi-iface' || w.mode!='sta' || w.network!='wwan' ||
            index(['radio0','radio1'],w.device)<0) fail('settings');
        let ch=c.get(cfg,'main',id);
        seen[id]=true;
        push(items,{id, ssid:w.ssid, radio:w.device, channel:ch,
                    encryption:split(w.encryption || '', '+')[0], active:w.disabled!='1'});
    }
    let enabled=c.get(cfg,'main','enabled')!='0';
    let conflict=length(active)>1 || length(active)==1 && !seen[active[0]];
    let revision=sha256(sprintf('%J',[items,enabled,active]));
    return {items,enabled,conflict,revision};
}
function link(item) {
    let s=bus.call('network.interface.wwan','status',{});
    if (!s || !s.up || !s.l3_device) return false;
    let info=bus.call('iwinfo','info',{device:s.l3_device});
    return info && info.ssid==item.ssid && (info.channel<=14)==(item.radio=='radio0');
}
function status() {
    let out=profiles();
    for (let w in out.items) if (w.active) w.connected=!!link(w);
    return out;
}
function policy(ids) {
    if (length(ids)) check(c.set(cfg,'main','priority',ids));
    else if (c.get(cfg,'main','priority')) check(c.delete(cfg,'main','priority'));
    check(c.commit(cfg));
}
function move(ids, id, pos) {
    if (type(pos)!='int' || pos<1 || pos>length(ids)+1) fail('invalid');
    splice(ids,pos-1,0,id);
}
function applyRadio(old, next) {
    if (old) check(c.set('wireless',old.id,'disabled','1'));
    if (next) {
        if (!usable(next.channel) || band(next.channel)!=next.radio) fail('channel');
        check(c.set('wireless',next.id,'disabled','0'));
    }
    let ch=next && next.radio=='radio1' ? next.channel : '36';
    check(c.set('wireless','radio1','channel',ch));
    check(c.set('wireless','radio1','htmode',+ch>=149?'HE20':'HE80'));
    check(c.commit('wireless'));
    let same=old && next && old.radio=='radio1' && next.radio=='radio1' && old.channel==ch;
    return system(same?'/sbin/wifi up radio1 >/dev/null 2>&1':'/sbin/wifi reload >/dev/null 2>&1')==0;
}
function selectLink(old,next) {
    let ok=applyRadio(old,next);
    if (ok && !next) return;
    if (ok) for (let i=0; i<25; i++) {
        sleep(1000);
        if (i==5) for (let ap in ['phy0-ap0','phy1-ap0'])
            if (trim(readfile('/sys/class/net/'+ap+'/carrier') || '')=='0')
                bus.call('hostapd.'+ap,'update_beacon',{});
        if (link(next) && trim(readfile('/sys/class/net/phy0-ap0/carrier') || '')=='1' &&
            trim(readfile('/sys/class/net/phy1-ap0/carrier') || '')=='1') return;
    }
    let now=cursor();
    if (length(now.changes()) || (next && now.get('wireless',next.id,'disabled')!='0')) fail('conflict');
    c=now;
    check(applyRadio(next,old));
    fail('connect');
}
// The management AP is never a relay candidate. Only its disabled flag is writable.
function adminInfo() {
    let ap=c.get_all('wireless','rtadmin');
    if (!ap || ap['.type']!='wifi-iface' || ap.device!='radio0' || ap.mode!='ap' ||
        ap.network!='rtadmin' || ap.ifname!='rtadmin0' || !valid(ap.ssid,1,32) ||
        ap.isolate!='1' || index(['sae','sae-mixed','psk2'],ap.encryption)<0 ||
        !valid(ap.key,8,63) || c.get('network','rtadmin','device')!='br-rtadmin' ||
        c.get('network','rtadmin','ipaddr')!='192.168.9.1') fail('settings');
    let enabled=ap.disabled!='1';
    let active=enabled && trim(readfile('/sys/class/net/rtadmin0/carrier') || '')=='1';
    return {ssid:ap.ssid,enabled,active,revision:sha256(sprintf('%J',[ap.ssid,enabled]))};
}
function adminToggle(q) {
    if (type(q.enabled)!='bool') fail('invalid');
    let state=adminInfo();
    if (length(c.changes()) || state.revision!==q.revision) fail('conflict');
    if (q.enabled===state.enabled) return state;
    if (q.enabled && (c.get('wireless','radio0','disabled')=='1' ||
        system('nft list chain inet raytone_guard input >/dev/null 2>&1')!=0)) fail('settings');
    check(c.set('wireless','rtadmin','disabled',q.enabled?'0':'1'));
    check(c.commit('wireless'));
    check(system('/sbin/wifi reload >/dev/null 2>&1')==0);
    return adminInfo();
}
function handle(q) {
    if (q.action=='admin-info') return adminInfo();
    if (q.action=='admin-toggle') return adminToggle(q);
    if (q.action=='list') return status();
    if (q.action=='scan') return scan(q.radio);
    let state=profiles(), items=state.items;
    if (state.revision!==q.revision || length(c.changes())) fail('conflict');
    if (state.conflict || c.get('network','wwan','proto')!='dhcp') fail('settings');
    let ids=map(items,w=>w.id);
    let current=filter(items,w=>w.active)[0];
    let id=q.id, at=index(ids,id), item=items[at];
    if (q.action=='auto') {
        if (type(q.enabled)!='bool') fail('invalid');
        check(c.set(cfg,'main','enabled',q.enabled?'1':'0'));
        check(c.commit(cfg));
    } else if (q.action=='save') {
        if (!valid(q.ssid,1,32) || !usable(q.channel) || index(['psk2','sae','sae-mixed'],q.encryption)<0) fail('invalid');
        let radio=band(q.channel);
        if ((q.connect===true && current) || (id && (at<0 || item.active))) fail('active');
        if (!id && length(items)>=32) fail('limit');
        if (!id || q.password) {
            if (!valid(q.password,8,63)) fail('password');
        } else if (q.ssid!==item.ssid || q.encryption!==item.encryption || radio!=item.radio) fail('password');
        for (let w in items) if (w.id!=id && w.radio==radio && w.ssid===q.ssid) fail('duplicate');
        let fresh=!id;
        if (fresh) {
            let n=1;
            id='uplink_extra'+n;
            while (c.get('wireless',id) || c.get(cfg,'main',id)) id='uplink_extra'+(++n);
            check(c.set('wireless',id,'wifi-iface'));
        } else splice(ids,at,1);
        move(ids,id,q.position);
        let fields={mode:'sta',network:'wwan',disabled:'1',device:radio,ssid:q.ssid,encryption:q.encryption};
        if (q.password) fields.key=q.password;
        for (let k,v in fields) check(c.set('wireless',id,k,v));
        if (c.get('wireless',id,'bssid')) check(c.delete('wireless',id,'bssid'));
        check(c.set(cfg,'main',id,q.channel));
        check(c.commit('wireless'));
        if (!c.set(cfg,'main','priority',ids) || !c.commit(cfg)) {
            if (fresh) { c.delete('wireless',id); c.commit('wireless'); }
            fail('storage');
        }
        if (q.connect===true) {
            selectLink(null,{id,radio,ssid:q.ssid,channel:q.channel});
        }
    } else {
        if (at<0) fail('invalid');
        if (q.action=='move') {
            splice(ids,at,1);
            move(ids,id,q.position);
            policy(ids);
        } else if (q.action=='remove') {
            if (item.active) fail('active');
            splice(ids,at,1);
            check(c.delete('wireless',id));
            check(c.delete(cfg,'main',id));
            check(c.commit('wireless'));
            policy(ids);
        } else if (q.action=='connect' && !item.active) selectLink(current,item);
        else if (q.action=='disconnect' && item.active) selectLink(item,null);
        else fail('invalid');
    }
    return status();
}
let out;
try {
    if (!match(req.nonce || '',/^[0-9a-f]{32}$/) || time()>req.until) fail('busy');
    out=handle(req);
} catch (e) {
    let code=e.message;
    if (index(['busy','scan','storage','invalid','limit','conflict','settings','active','password','duplicate','channel','connect'],code)<0)
        code='storage';
    out={error:code};
}
print(sprintf('%J',{nonce:req.nonce,data:out}),'\n');
