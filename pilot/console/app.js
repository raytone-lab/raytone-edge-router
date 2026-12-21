'use strict';
const $ = s => document.querySelector(s);
const cards = [...document.querySelectorAll('.cards button')];
const direct = location.hostname!=='127.0.0.1';
let auth = direct ? sessionStorage.getItem('edgeSession') : '';
async function request(path,options={}) {
 const r=await fetch(path,{...options,headers:{...options.headers,'X-Edge-Console':'1','X-Edge-Session':auth||''},cache:'no-store'});
 if(direct&&r.status===401){sessionStorage.removeItem('edgeSession');location.reload();throw Error('请重新登录。')}
 return r;
}
let snapshot, selected = 0, loading = false, timer;
function node(kind, text) {
  const n = document.createElement(kind);
  n.textContent = text;
  return n;
}
function duration(seconds) {
  if (seconds == null) return '—';
  if (seconds < 60) return `${seconds} 秒`;
  const hours = Math.floor(seconds / 3600);
  return `${hours ? hours + ' 小时 ' : ''}${Math.floor(seconds / 60) % 60} 分钟`;
}
function row(device, band) {
  const tr = node('tr', '');
  const id = `终端 ${device.id.slice(0, 6).toUpperCase()}`;
  const label = node('td', device.name || id);
  label.title = id;
  if (device.mac) label.append(node('small', 'MAC ' + device.mac.toUpperCase()));
  const strength = node('td', '—');
  if (device.signal != null) {
    const bars = node('span', '');
    bars.className = 'signal';
    for (const cutoff of [-128,-77,-65,-50]) {
      const bar = node('i', '');
      if (device.signal >= cutoff) bar.className = 'on';
      bars.append(bar);
    }
    strength.replaceChildren(bars, `${device.signal} dBm`);
  }
  tr.append(label, node('td', device.ownerName || '未归属'), node('td', device.ip || '—'),
            node('td', band), strength, node('td', duration(device.seconds)));
  return tr;
}
function render() {
  const rows = new Map();
  const partial = snapshot?.ap.some(x => x.unavailable);
  const routes = {wan:'有线 WAN', wwan:'无线中继', unknown:'未确认', other:'其他线路'};
  const wired = {up:'网线已连接', down:'未检测到连接', unknown:'状态未知'};
  const channel = snapshot?.relay_channel ? ` · 信道 ${snapshot.relay_channel}` : '';
  $('#network').textContent = snapshot ? `IPv4 出口　${routes[snapshot.route]}${channel}　 /　 WAN 口　${wired[snapshot.wan]}` : '';
  $('.cards small').textContent = partial ? '仅统计可读取的热点' : '同一无线地址只计一次';
  cards.forEach((card,i) => {
    const ap = snapshot?.ap[i-1];
    card.setAttribute('aria-pressed', String(selected === i));
    card.classList.toggle('fault', !!ap?.unavailable);
    card.querySelector('b').textContent = (i ? ap?.devices.length : snapshot?.online) ?? '—';
    if (!i) return;
    card.querySelector('small').textContent = ap ? `${ap.ssid} · 信道 ${ap.channel}` : '等待热点信息';
    if (!ap) return;
    card.querySelector('span').textContent = ap.band;
    if (ap.unavailable) {
      card.querySelector('b').textContent = '—';
      card.querySelector('small').textContent = '热点暂不可用或读取失败';
      return;
    }
    if (selected && selected !== i) return;
    for (const d of ap.devices) {
      const bands = rows.get(d.id)?.bands || [];
      rows.set(d.id, {device:d, bands:[...bands,ap.band]});
    }
  });
  $('#devices tbody').replaceChildren(...Array.from(rows.values(), x => row(x.device,x.bands.join(' / '))));
  $('#empty').hidden = rows.size > 0;
  $('#empty').textContent = snapshot ? '当前没有已认证的无线终端' : '设备数据暂不可用';
  if (snapshot?.ap[selected-1]?.unavailable) $('#empty').textContent = '请在 LuCI 检查当前频段的热点与上游信道';
  $('#listTitle').textContent = selected ? `${cards[selected].querySelector('span').textContent} 终端` : '无线终端';
  const lab = snapshot?.lab;
  $('#lab').hidden = !lab;
  if (lab) {
    $('#counts').textContent = lab.matched ? `密码 A　${lab.a} 台　　密码 B　${lab.b} 台　　未归属　${lab.unknown} 台` : '正在核对无线授权，暂不显示台数';
    $('#rejoin').textContent = lab.rejoin ? '已观察到 A 断开并重新加入。' : lab.simultaneous ? '已观察到 A 两台、B 一台。等待一台 A 断开再加入。' : '请用两台设备连接 A，一台连接 B。';
  }

}
async function refresh() {
  if ($('main').hidden || loading || document.hidden || $('#devices').hidden) return;
  clearTimeout(timer);
  loading = true;
  const controller = new AbortController();
  const limit = setTimeout(() => controller.abort(), 15000);
  try {
    const response = await request('/api/devices', {signal:controller.signal});
    if (!response.ok) throw Error();
    snapshot = await response.json();
  } catch {
    snapshot = null;
  } finally {
    clearTimeout(limit);
    loading = false;
    $('#error').hidden = !!snapshot;
    render();
    if (!document.hidden) timer = setTimeout(refresh,4000);
  }
}
cards.forEach((c,i) => c.onclick = () => { selected = i; render(); });
document.addEventListener('visibilitychange', () => {
  if (document.hidden) { clearTimeout(timer); }
  else refresh();
});

let state, accountTimer, filter='', session='', busy=false, pageVersion=0;
const modal=$('#dialog'), content=$('#content');
const amount=n=>n.toLocaleString('zh-CN');
const stamp=n=>new Date(n*1000).toLocaleString('zh-CN',{hour12:false,timeZone:'Asia/Shanghai'});
function button(label,fn,style='') {const b=node('button',label); b.type='button';b.className=style;b.onclick=()=>act(fn);return b;}
function group(...children){const line=node('div','');line.className='line item';line.append(...children);return line;}
function tag(title,sub){const n=node('div','');n.append(node('strong',title));if(sub)n.append(node('small',sub));return n;}
function field(text,input){const n=node('label',text);n.append(input);return n;}
function check(text,value){const n=node('label','');const cb=node('input','');cb.type='checkbox';cb.checked=value;n.append(cb,text);return n;}
async function api(body,signal){
 const opts={signal,headers:{'X-Edge-Console':'1'},cache:'no-store'};
 if(body){opts.method='POST';opts.headers['Content-Type']='application/json';opts.body=JSON.stringify(body);}
 const r=await request('/api/accounts',opts);
 if(!r.headers.get('Content-Type')?.includes('application/json'))throw Error('管理接口不可用，请刷新页面或检查后台服务。');
 const data=await r.json().catch(()=>null);
 if(!data||data.unavailable)throw Error('暂时无法连接路由器，请检查管理连接。');
 if(!r.ok||data.error)throw new Error(({discovery:'请重新拉取模型并核对密钥和地址。',credential:'无法读取凭据，请核对本机密钥和备份。',history:'已有接入或用量记录，请保留停用账号。',endpoint:'请核对协议、供应商、密钥和模型。地址须使用公网 HTTPS 域名或内网固定 IPv4。',invalid:'请检查账号、授权模型及额度',duplicate:'该名称已使用，请增加区分信息',conflict:'配置已变更，请刷新后再试',provider:'供应商设置未完成，请检查凭据并重新保存'})[data.error]||'无法确认操作结果，请刷新核对。');
 return data;
}
async function act(fn){if(busy)return;busy=true;$('#alert').hidden=true;$('#warning').textContent='';try{await fn()}catch(e){const target=modal.open?$('#warning'):$('#alert');target.textContent=e.message;target.hidden=false}finally{busy=false}}
let hideProviderKey=()=>{};
function openDialog(title,...fields){hideProviderKey();hideProviderKey=()=>{};$('#heading').textContent=title;content.replaceChildren(...fields);$('#warning').textContent='';if(!modal.open)modal.showModal()}
$('#close').onclick=()=>modal.close();modal.onclose=()=>{hideProviderKey();hideProviderKey=()=>{};content.replaceChildren()};
const publicModel=m=>m.slice(m.indexOf('/')+1);
function modelChips(models){
 const list=node('div','');list.className='modelIds';
 list.append(...models.map(id=>node('code',id)));
 return list;
}
function showAccounts(){
 $('#endpoint').textContent=state.url;
 $('#health').textContent=`${state.accounts.length} 个账号${state.wireless?'':' · 无线设置未生效，请检查热点'}`;
 const rows=state.accounts.map(({policy:a,held,used,synced})=>{
  const count=new Set(state.ap.flatMap(ap=>ap.devices).filter(d=>d.owner===a.id).map(d=>d.id)).size;
  const left=Math.max(0,a.limit-held-used);
  const models=a.models||[];
  const info=tag(a.name);
  if(direct)info.append(button('查看密码',async()=>{
   const {pass}=await api({action:'reveal',id:a.id,revision:a.revision});
   if(location.hash==='#accounts'&&!document.hidden)showPassword(a.name,pass);
  },'reveal'));
  const names=[...new Set(models.map(publicModel))].sort();
  const access=node('div','');
  const status=!a.wifi?'已停用':!names.length?'仅上网':!synced||!state.wireless?'授权待同步':!left?'今日额度已用完':'';
  if(names.length)access.append(button(names.length+' 个模型',()=>openDialog(a.name+' · 授权模型',modelChips(names)),'modelCount'));
  if(status)access.append(node(names.length?'small':'strong',status));
  const quota=tag(amount(used)+' / '+amount(a.limit),'剩余 '+amount(left)+(held?' · 预留 '+amount(held):''));
  return group(info,button(`${count} 台`,()=>sessions(a)),access,quota,button('用量',()=>auditFor(a.id)),button('设置',()=>edit(a)));
 });
 $('#people').replaceChildren(...(rows.length?rows:[node('p','暂无个人账号。新建账号后，将生成一份可在两种频段使用的密码。')]));
}
function edit(a){
 const name=node('input','');name.value=a?.name||'';name.maxLength=40;name.placeholder='姓名或备注';
 const wifi=check('允许连接 Wi-Fi',a?.wifi??true);
 const allow=check('允许使用模型',!!a?.models?.length);
 const grants=node('div','');grants.className='grants';
 const byProvider=new Map();
 const models=state.models.map(route=>{
  const id=route.split('/')[0];
  if(!byProvider.has(id)){
   const list=node('div','');list.className='modelList';
   const name=state.catalog[id].name+(state.providerEnabled?.[id]===false?' · 已关闭':'');
   list.setAttribute('role','group');list.setAttribute('aria-label',name);
   grants.append(node('strong',name),list);byProvider.set(id,list);
  }
  const option=check(publicModel(route),a?.models?.includes(route)||false);
  byProvider.get(id).append(option);return option;
 });
 const limit=node('input','');limit.type='number';limit.min=1;limit.max=1e9;limit.value=a?.limit||state.defaultLimit;
 const options=node('div','');options.append(grants,field('每日共享额度 · Token',limit));
 if(!models.length)options.prepend(node('p','请先在供应商与模型页面配置可用模型。'));
 const toggle=()=>{options.hidden=!allow.firstChild.checked};toggle();allow.firstChild.onchange=toggle;
 const save=button('保存',async()=>{
  const enabled=allow.firstChild.checked;const selected=state.models.filter((m,i)=>models[i].firstChild.checked);
  if(!name.value.trim()||enabled&&(!selected.length||!limit.checkValidity()||!limit.value))throw Error('请填写持有人，开通模型时须选择模型并设置正整数额度。');
  if(a?.wifi&&!wifi.firstChild.checked&&!confirm('停用会断开此账号的所有设备。确认停用？'))return;
  await mutation({action:a?'edit':'create',id:a?.id,revision:a?.revision,name:name.value,wifi:wifi.firstChild.checked,models:enabled?selected:[],limit:enabled?Number(limit.value):0});
 },'primary');
 const actions=group(save);
 if(a)actions.append(button('重置密码',async()=>{if(confirm('原密码将立即失效。所有设备需要重新连接 Wi-Fi 并更新 Agent 的 API Key。确认重置？'))await mutation({action:'rotate',id:a.id,revision:a.revision})},'danger'));
 if(a&&!a.wifi)actions.append(button('删除未使用账号',async()=>{if(confirm('删除这个从未接入过的停用账号？')){await api({action:'remove',id:a.id,revision:a.revision});modal.close();await loadPage()}},'danger'));
 openDialog(a?'账号设置':'新建账号',field('持有人',name),wifi,allow,options,actions);name.focus();
}
async function copyText(value){
 if(navigator.clipboard?.writeText){
  try{await navigator.clipboard.writeText(value);return}catch{}
 }
 const focus=document.activeElement;
 const buffer=node('textarea','');
 buffer.readOnly=true;buffer.className='copyBuffer';buffer.value=value;
 (modal.open?modal:document.body).append(buffer);
 try{
  buffer.focus({preventScroll:true});buffer.select();
  if(!document.execCommand('copy'))throw Error('copy');
 }finally{
  buffer.value='';buffer.remove();focus?.focus({preventScroll:true});
 }
}
async function copyField(source,btn){
 const label=btn.textContent;
 try{await copyText(source.textContent);btn.textContent='已复制'}
 catch{window.getSelection().selectAllChildren(source);btn.textContent='请手动复制'}
 btn.disabled=true;setTimeout(()=>{btn.disabled=false;btn.textContent=label},1800);
}
const copyPath='M8 8 H20 V21 H8 Z M5 16 H3 V3 H15 V5';
function copied(btn){
 const path=btn.querySelector('path'),label=btn.title;
 if(!btn.classList.contains('copied')){
  path.setAttribute('d','M4 12l5 5 11-11');btn.classList.add('copied');
  btn.setAttribute('aria-label','已复制');
 }
 clearTimeout(btn.resetTimer);
 btn.resetTimer=setTimeout(()=>{
  path.setAttribute('d',copyPath);btn.classList.remove('copied');btn.setAttribute('aria-label',label);
 },1400);
}
const copyUrl=iconButton('复制 Base URL',copyPath,async()=>{
 const source=$('#endpoint');
 try{await copyText(source.textContent)}catch{
  const selection=window.getSelection();selection.selectAllChildren(source);
  throw Error('地址已选中，请手动复制。');
 }
 copied(copyUrl);
});
copyUrl.id='copyUrl';$('#endpoint').after(copyUrl);
function showPassword(holder,pass){
 const code=node('code',pass);code.className='pass';
 const copy=button('复制密码',()=>copyField(code,copy),'primary');
 openDialog(`${holder} 的 Wi-Fi 密码`,code,copy,node('p','开通模型后，Agent 的 API Key 也填这份密码。'));
 setTimeout(()=>{if(code.isConnected)modal.close()},30000);
}
function hidePassword(){hideProviderKey();if(content.querySelector('.pass')){content.replaceChildren();modal.close()}}
document.addEventListener('visibilitychange',()=>{if(document.hidden)hidePassword()});
window.addEventListener('pagehide',hidePassword);
async function mutation(data){
 const result=await api(data);
 if(result.pass&&location.hash==='#accounts'&&!document.hidden){
  const holder=data.name?.trim()||state.accounts.find(x=>x.policy.id===data.id)?.policy.name;
  showPassword(holder,result.pass);
 }else modal.close();
 if(!result.wireless||!result.synced){const msg=modal.open?$('#warning'):$('#alert');msg.textContent='账号已保存，设置尚未生效。请刷新后核对账号权限。';msg.hidden=false}
 state=await api();showAccounts();
}
async function sessions(a){const data=await api({action:'sessions',id:a.id});const list=data.sessions.map(s=>{
 const line=group(tag(`终端 ${s.device.slice(0,6).toUpperCase()} · ${s.band}`,`${stamp(s.start)} · ${s.end?'已断开 '+stamp(s.end):'在线'}`),button(`${amount(s.used)} Token`,()=>auditFor(a.id,s.id)));
 if(!s.end)line.append(button('断开',async()=>{if(confirm('断开本次连接？持有密码仍可重连。')){await api({action:'disconnect',session:s.id});await sessions(a)}}));return line});openDialog(a.name,node('p',list.length?'最近 100 次连接 · 点击用量查看明细':'暂无个人密码接入记录'),...list)}
function auditFor(id,s=''){filter=id;session=s;modal.close();location.hash='audit'}
function dailyUsage(){
 $('#usageDay').textContent=state.day+' · 上海时间';
 const labels=['Wi-Fi 账号','请求数','已用 Token','预留 Token','剩余 Token','每日额度'];
 const head=node('div','');head.className='usageHead';
 head.append(...labels.map(label=>node('span',label)));
 const rows=state.accounts.map(({policy:a,requests,used,held})=>{
  const row=button('',async()=>{
   filter=a.id;session='';$('#filter').value=filter;
   if(await bills())$('#scope').closest('section').scrollIntoView({block:'start'});
  },'usageRow');
  row.setAttribute('aria-pressed',String(filter===a.id));
  row.append(node('strong',a.name));
  [requests,used,held,Math.max(0,a.limit-used-held),a.limit].forEach((n,i)=>{
   const cell=node('span',amount(n));cell.dataset.label=labels[i+1];row.append(cell);
  });
  return row;
 });
 $('#daily').replaceChildren(...(rows.length?[head,...rows]:[node('p','暂无 Wi-Fi 账号。')]));
}
async function bills(before=0){
 const version=pageVersion;
 const d=await api({action:'audit',id:filter,session,before});
 if(version!==pageVersion||location.hash!=='#audit')return false;
 if(!before)dailyUsage();
 $('#scope').textContent=session?'指定会话 · '+session:'全部日期 · 上海时间';
 if(!before)$('#bills').replaceChildren();
 for(const r of d.calls){const a=state.accounts.find(x=>x.policy.id===r.account)?.policy;
 $('#bills').append(group(tag(a?.name||'未知账号',stamp(r.at)),tag(publicModel(r.model),`设备 ${r.device.slice(0,6).toUpperCase()} · ${r.session}`),tag(r.status==='pending'?`预留 ${r.held}`:`${amount(r.used)} Token · HTTP ${r.code}`,r.id)))}
 if(!before&&!d.calls.length)$('#bills').append(node('p',session||filter?'当前筛选范围内没有模型请求。':!state.accounts.length?'请先新建 Wi-Fi 账号并授权模型。':'用个人密码连接 Wi-Fi 后，在 Agent 发送一条消息，再刷新查看用量。'));
 $('#more').hidden=d.calls.length<100;$('#more').onclick=()=>act(()=>bills(d.calls.at(-1).row));
 return true;
}
const protocols={chat:'OpenAI Chat Completions',anthropic:'Anthropic Messages'};
function providers(){
 const rows=Object.entries(state.providers).map(([id,models])=>{
  const p=state.catalog[id],pool=state.keyPools?.[id];
  const row=node('article','');row.className='supplier';
  const details=node('div','');details.id='details-'+id;details.className='supplierDetails';details.hidden=true;
  const expand=button('',()=>{
   details.hidden=!details.hidden;
   expand.setAttribute('aria-expanded',String(!details.hidden));
  },'supplierInfo');
  expand.setAttribute('aria-controls',details.id);expand.setAttribute('aria-expanded','false');
  const icon=node('span',Array.from(p.name)[0]);icon.className='vendorIcon';icon.setAttribute('aria-hidden','true');
  const name=node('span','');name.className='supplierName';
  const address=node('small',p.url);address.title=p.url;
  name.append(node('strong',p.name),address);
  const keys=node('span',pool?pool.rows.length+' 把密钥':'密钥不可用');
  expand.append(icon,name,node('span',models.length+' 个模型'),keys);
  const toggle=button('',async()=>{
   toggle.disabled=true;
   const enabled=!state.providerEnabled[id];
   try{
    const result=await api({action:'provider-switch',provider:{id,enabled,previous:models,revision:pool.revision}});
    if(result.enabled!==enabled)throw Error('请刷新核对供应商状态。');
    state.providerEnabled[id]=enabled;
   }catch(e){
    try{state=await api();providers()}catch{delete state.providerEnabled[id]}
    throw e;
   }finally{reflect()}
  },'switch');
  toggle.setAttribute('role','switch');toggle.setAttribute('aria-label',p.name);
  function reflect(){
   const on=state.providerEnabled?.[id];
   toggle.disabled=on==null||!pool;
   toggle.setAttribute('aria-checked',String(!!on));
   toggle.title=on==null?'无法读取供应商状态':on?'关闭供应商':'开启供应商';
   row.classList.toggle('paused',on===false);
  }
  reflect();
  const chevron=node('span','');chevron.className='chevron';chevron.setAttribute('aria-hidden','true');expand.append(chevron);
  const header=node('div','');header.className='supplierHead';header.append(expand,toggle);
  const active=pool?.rows.filter(k=>!k.off).length;
  const meta=node('div','');meta.className='line';
  meta.append(node('p',protocols[p.protocol]+(pool?' · '+active+'/'+pool.rows.length+' 把密钥启用':'')),button('设置',()=>providerForm(id)));
  details.append(meta,models.length?modelChips(models):node('p','未选择模型'));
  row.append(header,details);return row;
 });
 $('#upstreams').replaceChildren(...(rows.length?rows:[node('p','添加供应商后，可在 Wi-Fi 账号中授权模型。')]));
}
async function saveProvider(provider){
 await api({action:'providers',provider});modal.close();state=await api();providers();

}
function chooseProvider(){
 const families=new Map();
 for(const [id,p] of Object.entries(state.catalog)){
  if(!state.presets.includes(id))continue;
  const name=p.family||p.name;
  if(!families.has(name))families.set(name,[]);
  families.get(name).push(id);
 }
 const grid=node('div','');grid.className='vendors';
 const cards=[];
 for(const [name,ids] of families){
  ids.sort((a,b)=>Number(state.catalog[a].variant==='国际'||a.endsWith('-code'))-Number(state.catalog[b].variant==='国际'||b.endsWith('-code')));
  const configured=ids.some(id=>state.providers[id]);
  const card=button('',()=>providerForm(ids.find(id=>state.providers[id])||ids[0],ids));
  const icon=node('span',name.slice(0,1));icon.setAttribute('aria-hidden','true');
  card.append(icon,tag(name,configured?'已添加 · 设置':ids.length>1?ids.map(id=>state.catalog[id].variant).join(' / '):''));
  const words=[name,...ids.map(id=>state.catalog[id].url)].join(' ').toLowerCase();
  cards.push({card,words});grid.append(card);
 }
 const search=node('input','');search.type='search';search.placeholder='搜索厂商或域名';search.setAttribute('aria-label','搜索供应商');
 const empty=node('p','未找到厂商，可选择自定义供应商。');empty.hidden=true;
 search.oninput=()=>{for(const {card,words} of cards)card.hidden=!words.includes(search.value.trim().toLowerCase());empty.hidden=cards.some(({card})=>!card.hidden)};
 const tools=node('div','');tools.className='vendorTools';tools.append(search,button('＋ 自定义供应商',()=>providerForm()));
 openDialog('添加供应商',tools,grid,empty);search.focus();
}
function optionsRow(label,items,current,change){
 const row=node('div','');row.className='choices';row.setAttribute('role','group');row.setAttribute('aria-label',label);
 const select=id=>{for(const b of row.children)b.setAttribute('aria-pressed',String(b.value===id))};
 for(const [id,name] of items){const b=button(name,()=>{select(id);change(id)});b.value=id;row.append(b)}
 select(current);return row;
}
function iconButton(label,path,fn){
 const b=button('',fn,'keyIcon');b.title=label;b.setAttribute('aria-label',label);
 const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg'),shape=document.createElementNS(ns,'path');
 svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('aria-hidden','true');shape.setAttribute('d',path);svg.append(shape);b.append(svg);return b;
}
function providerForm(id='',variants=[]){
 $('#notice').textContent='';
 const p=state.catalog[id],previous=state.providers[id],fields=[],pool=state.keyPools?.[id];
 const name=node('input',''),url=node('input',''),input=node('input','');
 let rows=(pool?.rows||[]).map(k=>({...k,excluded:new Set((k.skip||[]).map(i=>k.offered[i]))}));
 let expanded=false,editing=null,pending=null,scope=null,preview='',protocol='chat';
 const chosen=new Set(previous),limit=state.maxProviderModels;
 const panel=node('div',''),summary=node('strong',''),keyList=node('div',''),entry=node('div','');
 panel.className='storedKey';keyList.className='keyList';entry.className='keyEntry';
 input.type=$('#login input').type;input.autocomplete='off';input.maxLength=1024;input.setAttribute('aria-label','供应商 API Key');
 const finish=button('添加',()=>commit()),cancel=button('取消',()=>{editKey(null);renderKeys()});
 const more=button('',()=>{expanded=!expanded;renderKeys()},'keyMore');
 const add=button('＋ 添加密钥',()=>{editKey(null);entry.hidden=false;add.hidden=true;input.focus()},'addKey');
 entry.append(input,finish,cancel);panel.append(summary,keyList,more,add,entry);
 let hideTimer,viewRequest,showing;
 function hide(){
  clearTimeout(hideTimer);viewRequest?.abort();viewRequest=null;
  if(showing){showing.field.textContent=showing.mask;showing.field.setAttribute('aria-pressed','false');showing=null}
 }
 async function readKey(row){
  hide();const ctrl=new AbortController();viewRequest=ctrl;
  try{
   const value=row.key||(await api({action:'reveal-provider',provider:{id,ref:row.ref}},ctrl.signal)).key;
   if(!ctrl.signal.aborted&&panel.isConnected&&modal.open&&!document.hidden)return value;
  }catch(e){if(!ctrl.signal.aborted)throw e}
 }
 function editKey(row){
  hide();editing=row;input.value='';entry.hidden=!row&&!!rows.length;add.hidden=!entry.hidden;
  input.placeholder=row?'粘贴新的 API Key':'粘贴 API Key，可一次粘贴多行';finish.textContent=row?'替换':'添加';cancel.hidden=!rows.length;
  if(row){input.focus();input.scrollIntoView({block:'nearest'})}
 }
 function commit(values){
  const keys=[...new Set(values||[input.value.trim()])];
  if(!keys.length||keys.some(k=>!k||k.length<10||k.length>1024||/[^!-~]|,/.test(k)))throw Error('请检查 API Key，每行填写一把。');
  if(editing&&keys.length!==1)throw Error('替换时请只粘贴一把密钥。');
  const other=rows.filter(r=>r!==editing);
  const fresh=keys.filter(key=>!other.some(r=>r.key===key)).map(key=>{
   const n=key.length<16?2:4;return {key,off:false,excluded:new Set(),mask:key.slice(0,n)+'••••••••'+key.slice(-n)};
  });
  if(!fresh.length)throw Error('密钥已添加。');
  if(other.length+fresh.length>64)throw Error('每家最多添加 64 把密钥。');
  if(editing)rows[rows.indexOf(editing)]=fresh[0];else rows.push(...fresh);
  changedKeys();
 }
 input.onpaste=e=>{
  const text=e.clipboardData.getData('text').trim();if(!/[\r\n,]/.test(text))return;
  e.preventDefault();act(()=>commit(text.split(/[\r\n,]+/).map(k=>k.trim()).filter(Boolean)));
 };
 input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();finish.click()}};
 function changedKeys(){
  const primary=rows.findIndex(k=>!k.off);if(primary>0)rows.unshift(...rows.splice(primary,1));
  editKey(null);reset(false);renderKeys();
 }
 function renderKeys(){
  hide();keyList.replaceChildren();keyList.hidden=!rows.length;
  const active=rows.filter(r=>!r.off).length;
  summary.textContent=rows.length?`API Key · ${rows.length} 把，${active} 把启用`:'供应商 API Key';
  more.hidden=rows.length<=5;more.textContent=expanded?'收起':`展开全部 ${rows.length} 把密钥`;more.setAttribute('aria-expanded',String(expanded));
  for(const [index,row] of rows.entries()){
   if(!expanded&&index===5)break;
   const line=node('div','');line.className='keyRow'+(row.off?' off':'');
   const mask=button(row.mask,async()=>{
    if(showing?.field===mask){hide();return}
    const value=await readKey(row);if(!value||!mask.isConnected)return;
    mask.textContent=value;mask.setAttribute('aria-pressed','true');showing={field:mask,mask:row.mask};hideTimer=setTimeout(hide,30000);
   },'keyMask');
   mask.title='点击查看完整密钥';mask.setAttribute('aria-pressed','false');mask.disabled=!direct&&!row.key;
   const copy=iconButton('复制密钥',copyPath,async()=>{
    const value=await readKey(row);if(!value)return;
    try{await copyText(value)}catch{throw Error('浏览器无法复制，请点击掩码后手动复制。')}
    copied(copy);
   });copy.disabled=mask.disabled;
   const edit=iconButton('更换密钥','M4 16L17 3l4 4L8 20l-5 1z M14 6l4 4',()=>editKey(row));
   const info=button('',()=>showScope(scope===row?null:row),'keyCount');
   row.info=info;updateCount(row);
   const toggle=button(row.off?'启用':'停用',()=>{row.off=!row.off;changedKeys()});toggle.disabled=!row.off&&active===1;
   const remove=button('移除',()=>{rows.splice(index,1);changedKeys()},'removeKey');remove.disabled=!row.off&&active===1;
   const prefer=index===0?node('span','首选'):button('设为首选',()=>{rows.unshift(...rows.splice(index,1));changedKeys()});
   prefer.className='prefer';if(row.off)prefer.disabled=true;
   line.append(mask,copy,edit,info,toggle,remove,prefer);keyList.append(line);
  }
 }
 if(p){
  if(variants.length>1)fields.push(optionsRow('地区或套餐',variants.map(k=>[k,state.catalog[k].variant+(state.providers[k]?' · 已添加':'')]),id,k=>{if(k!==id){pending?.abort();providerForm(k,variants)}}));
  const endpoint=node('div','');endpoint.className='endpoint';endpoint.append(node('small',protocols[p.protocol]),node('code',p.url));fields.push(endpoint);
 }else{
  name.maxLength=48;name.placeholder='供应商名称';url.type='url';url.placeholder='https://api.example.com/v1';url.maxLength=400;
  fields.push(field('名称',name),optionsRow('上游协议',Object.entries(protocols),protocol,v=>{
   if(v===protocol)return;
   protocol=v;url.value='';url.placeholder=v==='chat'?'https://api.example.com/v1':'https://api.example.com';reset(true);
  }),field('Base URL',url),node('small','公网使用 HTTPS 域名。可信内网可填固定地址，如 http://192.168.8.20:11434/v1。'));
 }
 function form(){
  if(!entry.hidden&&input.value.trim())commit();
  if(!rows.length||editing)throw Error('请先填写 API Key。');
  const keys=rows.map(({ref,key,off,offered,excluded})=>({ref,key,off,skip:(offered||[]).flatMap((m,i)=>excluded.has(m)?[i]:[])}));
  const change={id,keys,revision:pool?.revision};
  if(!id){
   if(!name.value.trim()||!/^https?:\/\//.test(url.value)||!url.checkValidity())throw Error('请填写名称和完整的服务地址。');
   Object.assign(change,{name:name.value.trim(),protocol,url:url.value.trim()});
  }
  return change;
 }
 const title=node('strong','模型'),list=node('div',''),search=node('input',''),only=check('仅所选',false);
 const back=button('全部密钥',()=>showScope(null),'scopeBack');
 const header=group(title,back);header.classList.add('scopeHeading');
 list.className='modelList';list.setAttribute('role','group');search.type='search';search.placeholder='搜索模型 ID';search.setAttribute('aria-label','搜索模型 ID');
 const selectAll=button('全选',()=>selectModels(true)),selectNone=button('全不选',()=>selectModels(false));
 const tools=group(search,only,selectAll,selectNone);tools.classList.add('modelTools');
 const ready=()=>rows.length&&rows.every(r=>r.off||(r.offered?.length&&(!preview||r.preview===preview)));
 const selected=m=>scope?!scope.excluded.has(m):chosen.has(m);
 function updateCount(row){
  if(!row.info)return;
  const total=row.offered?.length,n=total-row.excluded.size;
  row.info.textContent=row.failed?'拉取失败':preview&&!row.off&&row.preview!==preview?'待拉取':total?(n===total?n:n+'/'+total)+' 个模型':row.off?'已停用':'待拉取';
  row.info.disabled=!total||!!pending||!!(preview&&!row.off&&row.preview!==preview);row.info.classList.toggle('failed',!!row.failed);
  row.info.setAttribute('aria-pressed',String(row===scope));
 }
 function showScope(row){
  hide();scope=row;search.value='';only.firstChild.checked=false;list.scrollTop=0;
  renderModels();header.scrollIntoView({block:'nearest'});
 }
 function coverage(){
  const counts=new Map();
  for(const r of rows)if(!r.off)for(const m of r.offered||[]){
   if(!r.excluded.has(m))counts.set(m,(counts.get(m)||0)+1);
  }
  return counts;
 }
 const save=button('保存',async()=>{
  const change=form();
  if(!ready())throw Error('请先拉取所有启用密钥的模型。');
  if(rows.some(r=>!r.off&&r.excluded.size===r.offered.length))throw Error('请为每把启用的密钥保留至少一个模型，或停用该密钥。');
  const counts=coverage(),models=[...chosen].filter(m=>counts.has(m));
  if(!previous&&!models.length)throw Error('请至少选择一个模型。');
  await saveProvider({...change,previous,models,preview});
 },'primary');
 const pull=button('拉取模型',()=>{});
 const status=node('p','');status.setAttribute('role','status');status.className='modelStatus';
 function selectModels(select,visible=shown){
  if(scope){
   for(const m of visible){if(select)scope.excluded.delete(m);else scope.excluded.add(m)}
  }else{
   if(select&&new Set([...chosen,...visible].filter(m=>coverageNow.has(m))).size>limit)throw Error(`每家最多选择 ${limit} 个模型，请先搜索缩小范围。`);
   for(const m of visible){if(select)chosen.add(m);else chosen.delete(m)}
  }
  if(!select&&visible===shown)only.firstChild.checked=false;
  renderModels();
 }
 let shown=[],coverageNow=new Map();
 function renderModels(){
  rows.forEach(updateCount);coverageNow=coverage();
  const known=ready(),all=scope?scope.offered:known?[...coverageNow.keys()].sort():[...chosen];
  const query=search.value.trim().toLowerCase();
  shown=all.filter(m=>(!only.firstChild.checked||selected(m))&&m.toLowerCase().includes(query));
  const count=all.filter(selected).length;
  selectAll.disabled=!!pending||shown.every(selected);
  selectNone.disabled=!!pending||!shown.some(selected);
  title.textContent=(scope?scope.mask:'模型')+` · 已选 ${count} / ${all.length}`;
  list.setAttribute('aria-label',scope?'密钥模型':'供应商模型');
  back.hidden=!scope;pull.hidden=!!scope;
  save.disabled=!!pending||(!previous&&!chosen.size);
  pull.disabled=!!pending;
  pull.textContent=pending?'拉取中…':known||rows.some(r=>r.failed)?'重新获取模型':'拉取模型';
  list.hidden=tools.hidden=!all.length;
  const fragment=document.createDocumentFragment();
  for(const m of shown){
   const option=check(m,selected(m));
   if(!scope&&known)option.append(node('small',`${coverageNow.get(m)} 把密钥`));
   option.firstChild.disabled=!!pending;
   option.firstChild.onchange=()=>{
    const checked=option.firstChild.checked;option.firstChild.checked=!checked;
    act(()=>selectModels(checked,[m]));
   };
   fragment.append(option);
  }
  if(!shown.length)fragment.append(node('p','没有符合条件的模型'));
  list.replaceChildren(fragment);
 }
 function reset(clearKey){
  pending?.abort();pending=null;scope=null;status.textContent='';$('#warning').textContent='';
  if(clearKey){preview='';rows=[];editKey(null);renderKeys();chosen.clear()}
  only.firstChild.checked=false;search.value='';renderModels();
 }
 url.oninput=()=>reset(true);
 search.oninput=only.firstChild.onchange=renderModels;
 pull.onclick=()=>act(async()=>{
  if(pending)return;
  const change=form();hide();status.textContent='';
  const request=new AbortController();pending=request;renderModels();
  try{
   const result=await api({action:'fetch-models',provider:change},request.signal);
   if(pending!==request||!pull.isConnected||!modal.open)return;
   rows.forEach((r,i)=>r.failed=result.counts[i]===-1);
   const failed=rows.filter(r=>r.failed).length;
   if(failed||!result.preview){status.textContent=`${failed} 把密钥拉取失败，已保留原选择。请重试或停用失败的密钥。`;return}
   preview=result.preview;
   rows.forEach((r,i)=>{
    if(r.off)return;
    r.preview=preview;r.offered=result.offers[i];r.excluded=new Set(r.offered.filter(m=>r.excluded.has(m)));
   });
   for(const m of chosen)if(!result.models.includes(m))chosen.delete(m);
   only.firstChild.checked=false;search.value='';
  }catch(e){if(pending===request&&pull.isConnected&&modal.open)status.textContent=e.message}
  finally{if(pending===request){pending=null;renderModels()}}
 });
 editKey(null);renderKeys();header.append(pull);fields.push(panel,header,status,tools,list);
 const actions=group();actions.classList.add('vendorActions');
 if(!p||variants.length)actions.append(button('返回厂商列表',()=>{pending?.abort();chooseProvider()}));
 if(previous)actions.append(button('移除供应商',async()=>{if(confirm('确认移除 '+p.name+' 和该供应商的密钥？')){pending?.abort();await saveProvider({id,previous,revision:pool?.revision,remove:true})}},'danger'));
 actions.append(save);renderModels();openDialog(p?.family||p?.name||'自定义供应商',...fields,actions);
 hideProviderKey=()=>{hide();pending?.abort()};modal.scrollTop=0;
}
$('#addProvider').onclick=()=>act(async()=>{state=await api();chooseProvider()});
$('#create').onclick=()=>act(async()=>{state=await api();edit()});
$('#filter').onchange=e=>{filter=e.target.value;session='';act(()=>bills())};
const uplinkPage=createUplinkPage();
const links=[...document.querySelectorAll('nav a')];
async function loadPage(){
 const tab=location.hash,version=pageVersion;
 if(tab==='#uplinks')return uplinkPage.load();
 const data=await api();if(version!==pageVersion||tab!==location.hash)return;state=data;
 if(tab==='#accounts')showAccounts();else if(tab==='#providers')providers();else if(tab==='#audit'){
 $('#filter').replaceChildren(new Option('全部账号',''),...state.accounts.map(({policy:a})=>new Option(a.name,a.id)));$('#filter').value=filter;await bills();}
}
async function navigate(){
 clearTimeout(timer);clearInterval(accountTimer);modal.close();$('#alert').hidden=true;
 const tab=location.hash,version=++pageVersion;
 const active=links.find(a=>a.hash===tab)||links[0];
 if(active.hash!=='#audit'){session='';filter=''}
 if(active.hash!=='#devices'){
  const current=$('main > div:not([hidden])');
  if(current)current.inert=true;
  try{await loadPage()}catch(e){
   if(version!==pageVersion||tab!==location.hash)return;
   $('#alert').textContent=e.message;$('#alert').hidden=false;
  }
  if(version!==pageVersion||tab!==location.hash)return;
 }
 for(const a of links){a.setAttribute('aria-current',String(a===active));$(a.hash).hidden=a!==active}
 $(active.hash).inert=false;
 document.title=active.textContent+' · Raytone Edge Router';window.scrollTo(0,0);
 if(active.hash==='#devices')refresh();
 if(active.hash==='#accounts')accountTimer=setInterval(()=>{if(!document.hidden&&!modal.open)act(loadPage)},5000);
}
async function managementPanel(change){
 const options=change?{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(change)}:{};
 const res=await request('/api/management',options);
 const info=await res.json();
 if(!res.ok||!info.ssid)throw Error(info.error==='conflict'?'配置有变化，请重新打开。':'无法读取管理 Wi-Fi 状态，请通过 LAN 5 检查配置。');
 const {ssid,enabled,active,revision}=info;
 const panel=node('div','');panel.className='adminPanel';
 const toggle=button('',async()=>{
   if(enabled&&!confirm('关闭管理 Wi-Fi 会断开管理热点，重新开启需要连接 LAN 5。确定关闭？'))return;
   toggle.disabled=true;
   if(enabled&&location.hostname==='192.168.9.1'){
     openDialog('关闭管理 Wi-Fi',node('p','连接断开后，请通过 LAN 5 访问 http://192.168.8.1:18882/'));
   }
   try{await managementPanel({enabled:!enabled,revision})}finally{toggle.disabled=false}
 },'switch');
 toggle.setAttribute('role','switch');toggle.setAttribute('aria-label','启用管理 Wi-Fi');
 toggle.setAttribute('aria-checked',String(enabled));
 panel.append(group(tag(ssid,enabled?(active?'2.4 GHz · 已开启':'已启用，等待热点就绪'):'已关闭'),toggle));
 panel.append(tag('管理 Wi-Fi','http://192.168.9.1:18882/'),tag('LAN 5','http://192.168.8.1:18882/'));
 panel.append(node('p','管理 Wi-Fi 仅用于本机管理。关闭后仍可通过 LAN 5 登录。'));
 openDialog('管理 Wi-Fi',panel);
}
$('#management').onclick=()=>act(()=>managementPanel());
function start(){
 $('#login').hidden=true;$('main').hidden=false;$('#logout').hidden=!direct;$('#management').hidden=!direct;
 window.addEventListener('hashchange',navigate);navigate();
}
$('#logout').onclick=async()=>{
 try{await request('/api/logout',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'})}
 finally{sessionStorage.removeItem('edgeSession');location.reload()}
};
if(direct&&!auth){
 $('#login').hidden=false;document.title='管理员登录 · Raytone Edge Router';
 $('#login form').onsubmit=async e=>{
 e.preventDefault();const input=$('#login input'),btn=$('#login button'),msg=$('#login p');btn.disabled=true;msg.textContent='';
 try{
  const body=JSON.stringify({pass:input.value});input.value='';
  const r=await fetch('/api/login',{method:'POST',headers:{'X-Edge-Console':'1','Content-Type':'application/json'},body});
  if(!r.ok){msg.textContent=r.status===429?'请稍后再试。':r.status===401?'管理员密码校验失败。':'请连接管理 Wi-Fi 或 LAN 5。';return}
  auth=(await r.json()).session;sessionStorage.setItem('edgeSession',auth);start();
 }catch{msg.textContent='登录失败，请检查连接。'}finally{btn.disabled=false}
 };
}else start();
