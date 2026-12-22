'use strict';
const $ = s => document.querySelector(s);
const cards = [...document.querySelectorAll('.cards button')];
const metrics = [...document.querySelectorAll('.metrics a')];
const direct = location.hostname!=='127.0.0.1';
const demoMode=!direct&&document.documentElement.hasAttribute('data-demo');
let auth = direct ? sessionStorage.getItem('edgeSession') : '';
async function request(path,options={}) {
 const r=await fetch(path,{...options,headers:{...options.headers,'X-Edge-Console':'1','X-Edge-Session':auth||''},cache:'no-store'});
 if(direct&&r.status===401){sessionStorage.removeItem('edgeSession');location.reload();throw Error(t('请重新登录。'))}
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
  if (seconds < 60) return t('{seconds} 秒', {seconds});
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  return hours ? t('{hours} 小时 {minutes} 分钟', {hours, minutes}) : t('{minutes} 分钟', {minutes});
}
function row(device, band) {
  const tr = node('tr', '');
  const id = t('终端 {id}', {id:device.id.slice(0, 6).toUpperCase()});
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
  const owner = node('td', device.ownerName || t('未归属'));
  const elapsed = node('td', duration(device.seconds));
  owner.dataset.label = t('账号');
  elapsed.dataset.label = t('连接时长');
  tr.append(label, owner, node('td', device.ip || '—'), node('td', band), strength, elapsed);
  return tr;
}
function render() {
  const rows = new Map();
  const partial = snapshot?.ap.some(x => x.unavailable);
  const routes = {wan:t('有线 WAN'), wwan:t('无线中继'), unknown:t('未确认'), other:t('其他线路')};
  const wired = {up:t('网线已连接'), down:t('未检测到连接'), unknown:t('状态未知')};
  const channel = snapshot?.relay_channel ? t(' · 信道 {channel}', {channel:snapshot.relay_channel}) : '';
  $('#connection').textContent = snapshot ? (partial ? t('部分热点不可用') : t('设备在线')) : t('设备数据暂不可用');
  $('#connection').classList.toggle('online', !!snapshot && !partial);
  $('#routeStatus').textContent = routes[snapshot?.route] || '—';
  $('#wanStatus').textContent = wired[snapshot?.wan] || '—';
  $('#relayStatus').textContent = snapshot?.route === 'wwan' ? t('使用中')+channel : t('管理');
  $('#network').textContent = snapshot ? t('IPv4 出口　{route}{channel}　 /　 WAN 口　{wan}', {route:routes[snapshot.route], channel, wan:wired[snapshot.wan]}) : '';
  $('.cards small').textContent = partial ? t('仅统计可读取的热点') : t('同一无线地址只计一次');
  cards.forEach((card,i) => {
    const ap = snapshot?.ap[i-1];
    metrics[i].querySelector('b').textContent = ap?.unavailable ? '—' : (i ? ap?.devices.length : snapshot?.online) ?? '—';
    card.setAttribute('aria-pressed', String(selected === i));
    card.classList.toggle('fault', !!ap?.unavailable);
    card.querySelector('b').textContent = (i ? ap?.devices.length : snapshot?.online) ?? '—';
    if (!i) return;
    card.querySelector('small').textContent = ap ? t('{ssid} · 信道 {channel}', {ssid:ap.ssid, channel:ap.channel}) : t('等待热点信息');
    if (!ap) return;
    card.querySelector('span').textContent = ap.band;
    if (ap.unavailable) {
      card.querySelector('b').textContent = '—';
      card.querySelector('small').textContent = t('热点暂不可用或读取失败');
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
  $('#empty').textContent = snapshot ? t('当前没有已认证的无线终端') : t('设备数据暂不可用');
  if (snapshot?.ap[selected-1]?.unavailable) $('#empty').textContent = t('请在 LuCI 检查当前频段的热点与上游信道');
  $('#listTitle').textContent = selected ? t('{band} 终端', {band:cards[selected].querySelector('span').textContent}) : t('无线终端');
  const lab = snapshot?.lab;
  $('#lab').hidden = !lab;
  if (lab) {
    $('#counts').textContent = lab.matched ? t('密码 A　{a} 台　　密码 B　{b} 台　　未归属　{unknown} 台', {a:lab.a, b:lab.b, unknown:lab.unknown}) : t('正在核对无线授权，暂不显示台数');
    $('#rejoin').textContent = lab.rejoin ? t('已观察到 A 断开并重新加入。') : lab.simultaneous ? t('已观察到 A 两台、B 一台。等待一台 A 断开再加入。') : t('请用两台设备连接 A，一台连接 B。');
  }

}
async function refresh() {
  if ($('main').hidden || loading || document.hidden || !detail.hidden || ($('#devices').hidden && $('#overview').hidden)) return;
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
metrics.forEach((metric,index) => metric.onclick = () => { selected = index; render(); });
document.addEventListener('visibilitychange', () => {
  if (document.hidden) { clearTimeout(timer); }
  else refresh();
});

let state, accountTimer, filter='', session='', busy=false, pageVersion=0;
const modal=$('#dialog'), content=$('#content');
const uiLocale=()=>document.documentElement.lang==='en'?'en-US':'zh-CN';
const amount=n=>n.toLocaleString(uiLocale());
const compactTokens=new Intl.NumberFormat('en-US',{notation:'compact',maximumFractionDigits:2});
let fullTokens=false;
function tokenNumber(value){
 const n=node('span',fullTokens?amount(value):compactTokens.format(value));
 n.dataset.tokens=value;
 n.title=t('{count} Token',{count:amount(value)});
 return n;
}
function tokenSwitch(){
 const toggle=node('button','');
 toggle.type='button';
 toggle.className='tokenSwitch';
 toggle.title=t('K 为千，M 为百万，B 为十亿');
 toggle.textContent=fullTokens?t('显示简写'):t('显示完整数值');
 toggle.onclick=()=>{
  fullTokens=!fullTokens;
  for(const n of document.querySelectorAll('[data-tokens]')){
   const value=Number(n.dataset.tokens);
   n.textContent=fullTokens?amount(value):compactTokens.format(value);
  }
  for(const control of document.querySelectorAll('.tokenSwitch'))control.textContent=fullTokens?t('显示简写'):t('显示完整数值');
 };
 return toggle;
}
$('#audit .title').append(tokenSwitch());
const stamp=n=>new Date(n*1000).toLocaleString(uiLocale(),{hour12:false,timeZone:'Asia/Shanghai'});
function button(label,fn,style='') {const b=node('button',label); b.type='button';b.className=style;b.onclick=()=>act(fn);return b;}
function group(...children){const line=node('div','');line.className='line item';line.append(...children);return line;}
function tag(title,sub){const n=node('div','');n.append(node('strong',title));if(sub)n.append(node('small',sub));return n;}
function field(text,input){const n=node('label',text);n.append(input);return n;}
function check(text,value){const n=node('label','');const cb=node('input','');cb.type='checkbox';cb.checked=value;n.append(cb,text);return n;}
async function api(body,signal){
 const opts={signal,headers:{'X-Edge-Console':'1'},cache:'no-store'};
 if(body){opts.method='POST';opts.headers['Content-Type']='application/json';opts.body=JSON.stringify(body);}
 const r=await request('/api/accounts',opts);
 if(!r.headers.get('Content-Type')?.includes('application/json'))throw Error(t('管理接口不可用，请刷新页面或检查后台服务。'));
 const data=await r.json().catch(()=>null);
 if(!data||data.unavailable)throw Error(t('暂时无法连接路由器，请检查管理连接。'));
 if(!r.ok||data.error)throw new Error(t(({discovery:'请重新拉取模型并核对密钥和地址。',credential:'无法读取凭据，请核对本机密钥和备份。',history:'已有接入或用量记录，请保留停用账号。',endpoint:'请核对协议、供应商、密钥和模型。地址须使用公网 HTTPS 域名或内网固定 IPv4。',invalid:'请检查账号、授权模型及额度',duplicate:'该名称已使用，请增加区分信息',conflict:'配置已变更，请刷新后再试',provider:'供应商设置未完成，请检查凭据并重新保存'})[data.error]||'无法确认操作结果，请刷新核对。'));
 return data;
}
async function act(fn){if(busy)return;busy=true;$('#alert').hidden=true;$('#warning').textContent='';try{await fn()}catch(e){const target=modal.open?$('#warning'):$('#alert');target.textContent=e.message;target.hidden=false}finally{busy=false}}
let hideProviderKey=()=>{};
function openDialog(title,...fields){hideProviderKey();hideProviderKey=()=>{};$('#heading').textContent=title;content.replaceChildren(...fields);$('#warning').textContent='';if(!modal.open)modal.showModal()}
$('#close').onclick=()=>modal.close();
modal.onclose=()=>{
 if(modal.open)return;
 clearSensitive();
 for(const input of content.querySelectorAll('input[type=password]'))input.value='';
 const secret=content.querySelector('.pass');if(secret)secret.textContent='';
 setTimeout(()=>{if(!modal.open)content.replaceChildren()},200);
};
const detail=$('#detail'),editor=$('#editor'),confirmation=$('#confirmation');
function clearSensitive(){hideProviderKey();hideProviderKey=()=>{}}
function ask(message){
 $('#question').textContent=message;confirmation.returnValue='cancel';
 return new Promise(resolve=>{
  confirmation.onclose=()=>resolve(confirmation.returnValue==='ok');
  confirmation.showModal();
 });
}
function backLink(hash){
 const link=node('a',t('返回'));link.className='backLink';link.href=hash;
 link.onclick=event=>{
  if(event.metaKey||event.ctrlKey||event.shiftKey||event.altKey)return;
  event.preventDefault();
  if(history.state?.parent===hash)history.back();
  else location.replace(hash);
 };
 return link;
}
function showMenu(select){
 const menu=node('div','');menu.className='selectMenu';menu.popover='auto';menu.setAttribute('role','listbox');
 menu.setAttribute('aria-label',select.getAttribute('aria-label')||select.labels[0]?.firstChild.textContent||t('选项'));
 const items=Array.from(select.options,option=>{
  const item=node('button',option.label);item.type='button';item.disabled=option.disabled;
  item.setAttribute('role','option');item.setAttribute('aria-selected',String(option.selected));
  item.onclick=()=>{
   menu.hidePopover();select.focus({preventScroll:true});
   if(option.selected)return;
   select.value=option.value;
   select.dispatchEvent(new Event('input',{bubbles:true}));
   select.dispatchEvent(new Event('change',{bubbles:true}));
  };
  return item;
 });
 menu.append(...items);
 (select.closest('dialog')||document.body).append(menu);
 const bounds=select.getBoundingClientRect(),below=innerHeight-bounds.bottom;
 const up=below<Math.min(320,items.length*50+10)&&bounds.top>below;
 menu.style.width=Math.min(innerWidth-24,Math.max(180,bounds.width))+'px';
 menu.style.left=Math.max(12,Math.min(bounds.left,innerWidth-parseFloat(menu.style.width)-12))+'px';
 menu.style[up?'bottom':'top']=(up?innerHeight-bounds.top:bounds.bottom)+6+'px';
 menu.style.maxHeight=Math.min(320,(up?bounds.top:below)-18)+'px';
 menu.style.transformOrigin=up?'bottom':'top';
 menu.onkeydown=event=>{
  const index=items.indexOf(document.activeElement);
  const next={ArrowDown:index+1,ArrowUp:index-1,Home:0,End:items.length-1}[event.key];
  if(next!==undefined){event.preventDefault();items[next]?.focus()}
  if(event.key==='Tab')menu.hidePopover();
 };
 const dismiss=event=>{if(event.target!==menu&&menu.matches(':popover-open'))menu.hidePopover()};
 const listeners=new AbortController();
 for(const type of ['scroll','resize','hashchange'])window.addEventListener(type,dismiss,{capture:true,signal:listeners.signal});
 menu.onbeforetoggle=event=>{
  if(event.newState==='closed'){
   listeners.abort();select.classList.remove('expanded');
   setTimeout(()=>menu.remove(),220);
  }
 };
 select.classList.add('expanded');menu.showPopover();items[select.selectedIndex]?.focus({preventScroll:true});
 const chosen=items[select.selectedIndex];
 if(chosen)menu.scrollTop=Math.max(0,chosen.offsetTop-menu.clientHeight/2);
}
function interceptSelect(event){
 const select=event.target;
 if(!(select instanceof HTMLSelectElement)||select.disabled||!select.options.length||!select.showPopover)return;
 if(event.type==='keydown'&&![' ','Enter','ArrowDown','ArrowUp'].includes(event.key))return;
 if(event.button>0)return;
 event.preventDefault();
 if(event.type==='mousedown')return;
 select.focus({preventScroll:true});showMenu(select);
}
document.addEventListener('mousedown',interceptSelect);
document.addEventListener('click',interceptSelect);
document.addEventListener('keydown',interceptSelect);
function openPage(title,parent,...fields){
 clearSensitive();
 detail.inert=false;
 const heading=$('#detail h1');heading.textContent=title;
 heading.prepend(backLink(parent));
 const switching=fields[0]===editor.firstElementChild&&fields[0]?.classList.contains('choices');
 if(switching){
  while(editor.lastChild!==fields[0])editor.lastChild.remove();
  editor.append(...fields.slice(1));
 }else editor.replaceChildren(...fields);
 detail.hidden=false;
 document.title=title+' · Raytone Edge Router';if(!switching)window.scrollTo(0,0);
}
function rootTab(){return location.hash.split('/')[0]||'#overview'}
let pageMotion;
function enterPage(page){
 pageMotion?.cancel();
 if(page.id==='overview'||matchMedia('(prefers-reduced-motion: reduce)').matches)return;
 pageMotion=page.animate([
  {opacity:.18,transform:'translateY(10px)'},
  {opacity:1,transform:'translateY(0)'}
 ],{duration:320,easing:'cubic-bezier(.22,.8,.25,1)'});
}
function leavePage(){
 if(detail.hidden)return;
 clearSensitive();editor.replaceChildren();detail.hidden=true;
 history.replaceState(null,'',rootTab());
 enterPage($(rootTab()));
 document.title=$('nav a[aria-current=true]').textContent+' · Raytone Edge Router';
}
const publicModel=m=>m.slice(m.indexOf('/')+1);
function modelChips(models){
 const list=node('div','');list.className='modelIds';
 list.append(...models.map(id=>node('code',id)));
 return list;
}
let expandedAccount='';
async function removeAccount(account){
 const version=pageVersion;
 const {id,revision,name,wifi,models,limit}=account;
 const history=(await api({action:'sessions',id})).sessions.length||(await api({action:'audit',id})).calls.length;
 if(version!==pageVersion)return;
 if(history&&!wifi)throw Error(t('此账号已停用。为保留连接和用量记录，不能永久删除。'));
 const prompt=history?t('「{name}」已有使用记录，不能永久删除。停用后将断开设备，账号和历史记录仍会保留。确认停用？',{name}):t('永久移除 Wi-Fi 账号「{name}」？原密码将失效，操作无法撤销。',{name});
 if(!await ask(prompt)||version!==pageVersion)return;
 try{
  if(wifi){
   const result=await api({action:'edit',id,revision,name,wifi:false,models,limit});
   if(!result.wireless||!result.synced)throw Error(t('停用设置尚未同步，请刷新核对。'));
  }
  if(!history)await api({action:'remove',id,revision:wifi?revision+1:revision});
  expandedAccount='';
  if(version===pageVersion)leavePage();
 }finally{
  if(version===pageVersion)await loadPage();
 }
}
function dailyBalance({policy:{limit},used,held}){
 const left=Math.max(0,limit-used-held);
 if(!limit)return {left,percent:'—',low:false};
 const hundredths=Math.round(left*10000/limit);
 let percent=hundredths/100+'%';
 if(left>0&&hundredths===0)percent='<0.01%';
 if(left<limit&&hundredths===10000)percent='>99.99%';
 return {left,percent,low:left*10<=limit};
}
function placeQuotaTip(){
 if($('#accounts').hidden)return;
 const people=$('#people');
 const quota=people.querySelector('.quota:not(.noLimit):hover')||people.querySelector('progress:focus-visible')?.parentElement;
 const tip=quota?.querySelector('.quotaTip');
 if(!tip)return;
 const space=quota.getBoundingClientRect().top-$('header').getBoundingClientRect().bottom;
 people.classList.toggle('tipBelow',space<tip.offsetHeight+8);
}
window.addEventListener('scroll',placeQuotaTip,{passive:true});
window.addEventListener('resize',placeQuotaTip);
function quotaMeter(account,balance,view){
 const {policy:{limit,name},used,held}=account;
 const {left,percent,low}=balance;
 const audit=view==='audit';
 const quota=node('span','');
 quota.className='quota';
 if(!limit){
  quota.classList.add('noLimit');
  quota.textContent=audit?'—':t('未设置 Token 额度');
  return quota;
 }
 quota.classList.toggle('low',low);
 const caption=node('span','');
 if(audit)caption.append(tokenNumber(left));
 else caption.textContent=t('剩余 {left} Token',{left:compactTokens.format(left)});
 caption.className='quotaLabel';
 const ratio=node('span',percent);
 ratio.className='quotaPercent';
 const meter=node('progress','');
 meter.max=limit;
 meter.value=left;
 meter.setAttribute('aria-label',t('{name} 今日剩余 Token',{name}));
 const exact=t('剩余 {left} / {limit} Token',{left:amount(left),limit:amount(limit)});
 const detail=held?t('已用 {used} · 预留 {held}',{used:amount(used),held:amount(held)}):t('已用 {used}',{used:amount(used)});
 meter.setAttribute('aria-valuetext',t('{percent}，{exact}，{detail}',{percent,exact,detail}));
 quota.append(caption,ratio,meter);
 if(!audit){
  meter.tabIndex=0;
  meter.onfocus=quota.onpointerenter=quota.onpointerleave=placeQuotaTip;
  quota.onclick=()=>meter.focus({preventScroll:true});
  const tip=node('span',exact);
  tip.className='quotaTip';
  tip.setAttribute('aria-hidden','true');
  tip.append(node('small',detail));
  quota.append(tip);
 }
 return quota;
}
const rowPolicies=new WeakMap();
function showAccounts(){
 $('#endpoint').textContent=state.url;
 $('#health').textContent=state.wireless?state.accounts.length:t('{count} · 无线设置未生效，请检查热点',{count:state.accounts.length});
 const rows=state.accounts.map((account,index)=>{
  const {policy:a,synced}=account;
  const balance=dailyBalance(account);
  const connected=new Map();
  for(const ap of state.ap)for(const device of ap.devices||[]){
   if(device.owner!==a.id)continue;
   if(!connected.has(device.id))connected.set(device.id,{device,bands:[]});
   connected.get(device.id).bands.push(ap.band);
  }
  const count=connected.size;
  const models=a.models||[];
  const info=tag(a.name);
  if(direct||demoMode)info.append(button(t('查看密码'),async()=>{
   const {pass}=await api({action:'reveal',id:a.id,revision:a.revision});
   if(location.hash==='#accounts'&&!document.hidden)showPassword(a.name,pass);
  },'reveal'));
  const names=[...new Set(models.map(publicModel))].sort();
  const access=node('div','');
  const status=!a.wifi?t('已停用'):!names.length?t('仅上网'):!synced||!state.wireless?t('授权待同步'):!balance.left?t('今日额度已用完'):'';
  if(names.length)access.append(button(t('{count} 个模型',{count:names.length}),()=>location.hash='accounts/models/'+encodeURIComponent(a.id),'modelCount'));
  if(status)access.append(node(names.length?'small':'strong',status));
  info.className='person';
  const panel=node('div',''),body=node('div','');
  panel.className='deviceFold';panel.id='device-fold-'+index;panel.append(body);
  const devices=button(t('{count} 台在线',{count}),()=>{
   expandedAccount=expandedAccount===a.id?'':a.id;
   for(const trigger of document.querySelectorAll('#people .connections')){
    const open=trigger===devices&&expandedAccount===a.id;
    trigger.setAttribute('aria-expanded',String(open));
    document.getElementById(trigger.getAttribute('aria-controls')).inert=!open;
   }
  },count?'connections online':'connections');
  devices.setAttribute('aria-controls',panel.id);
  devices.setAttribute('aria-expanded',String(expandedAccount===a.id));
  panel.inert=expandedAccount!==a.id;
  for(const {device,bands} of connected.values()){
   const line=node('div','');line.className='connectedDevice';
   line.append(tag(device.name||t('终端 {id}',{id:device.id.slice(0,6).toUpperCase()}),[device.ip,...bands].filter(Boolean).join(' · ')),
    node('span',[device.signal!=null?device.signal+' dBm':'',device.seconds!=null?t('已连接 {duration}',{duration:duration(device.seconds)}):''].filter(Boolean).join(' · ')));
   body.append(line);
  }
  if(!count)body.append(node('p',t('当前没有在线设备')));
  body.append(button(t('查看连接记录'),()=>location.hash='accounts/sessions/'+encodeURIComponent(a.id),'historyLink'));
  access.className='permissions';access.prepend(devices);
  const quota=quotaMeter(account,balance,'accounts');
  const actions=node('div','');actions.className='actions';
  actions.append(button(t('用量'),()=>auditFor(a.id)),button(t('设置'),()=>location.hash='accounts/edit/'+encodeURIComponent(a.id)));
  actions.append(button(t('移除'),()=>removeAccount(a),'removeAccount'));
  const row=group(info,access,quota,actions,panel);
  rowPolicies.set(row,JSON.stringify(a));
  return row;
 });
 const people=$('#people');
 if(!rows.length){people.replaceChildren(node('p',t('暂无个人账号。新建账号后，将生成一份可在两种频段使用的密码。')));return}
 rows.forEach((row,index)=>{
  const current=people.children[index];
  if(!current)people.append(row);
  else if(rowPolicies.get(current)!==rowPolicies.get(row)||!current.isEqualNode(row)){
   const controls='button,progress[tabindex]';
   const focusIndex=Array.from(current.querySelectorAll(controls)).indexOf(document.activeElement);
   current.replaceWith(row);
   if(focusIndex>=0&&rowPolicies.get(current)===rowPolicies.get(row))row.querySelectorAll(controls)[focusIndex]?.focus({preventScroll:true});
  }
 });
 while(people.children.length>rows.length)people.lastChild.remove();
}
function edit(a){
 const name=node('input','');name.value=a?.name||'';name.maxLength=40;name.placeholder=t('姓名或备注');
 const wifi=check(t('允许连接 Wi-Fi'),a?.wifi??true);
 const allow=check(t('允许使用模型'),!!a?.models?.length);
 const grants=node('div','');grants.className='grants';
 const byProvider=new Map();
 const models=state.models.map(route=>{
  const id=route.split('/')[0];
  if(!byProvider.has(id)){
   const list=node('div','');list.className='modelList';
    const catalog=state.catalog[id],provider=state.presets?.includes(id)?t(catalog.name):catalog.name;
    const name=provider+(state.providerEnabled?.[id]===false?t(' · 已关闭'):'');
    list.setAttribute('role','group');list.setAttribute('aria-label',name);
   grants.append(node('strong',name),list);byProvider.set(id,list);
  }
  const option=check(publicModel(route),a?.models?.includes(route)||false);
  byProvider.get(id).append(option);return option;
 });
 const limit=node('input','');limit.type='number';limit.min=1;limit.max=1e9;limit.value=a?.limit||state.defaultLimit;
 const options=node('div','');options.append(grants,field(t('每日共享额度 · Token'),limit));
 if(!models.length)options.prepend(node('p',t('请先在供应商与模型页面配置可用模型。')));
 const toggle=()=>{options.hidden=!allow.firstChild.checked};toggle();allow.firstChild.onchange=toggle;
 const save=button(t('保存'),async()=>{
  const enabled=allow.firstChild.checked;const selected=state.models.filter((m,i)=>models[i].firstChild.checked);
  if(!name.value.trim()||enabled&&(!selected.length||!limit.checkValidity()||!limit.value))throw Error(t('请填写持有人，开通模型时须选择模型并设置正整数额度。'));
  if(a?.wifi&&!wifi.firstChild.checked&&!await ask(t('停用会断开此账号的所有设备。确认停用？')))return;
  await mutation({action:a?'edit':'create',id:a?.id,revision:a?.revision,name:name.value,wifi:wifi.firstChild.checked,models:enabled?selected:[],limit:enabled?Number(limit.value):0});
 },'primary');
 const actions=group(save);
 if(a)actions.append(button(t('重置密码'),async()=>{if(await ask(t('原密码将立即失效。所有设备需要重新连接 Wi-Fi 并更新 Agent 的 API Key。确认重置？')))await mutation({action:'rotate',id:a.id,revision:a.revision})},'danger'));
 openPage(a?t('账号设置'):t('新建账号'),'#accounts',field(t('持有人'),name),wifi,allow,options,actions);name.focus();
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
function copyButton(label,source,caption=t('复制')){
 let resetTimer;
 const control=button('',async()=>{
  const value=typeof source==='function'?await source():source.textContent;
  if(!value||!control.isConnected||document.hidden)return;
  try{await copyText(value)}catch{
   reset();
   if(typeof source==='function')throw Error(t('复制失败，请在供应商设置中点击密钥查看并手动复制。'));
   window.getSelection().selectAllChildren(source);
   throw Error(t('已选中内容，请手动复制。'));
  }
  clearTimeout(resetTimer);
  control.classList.add('copied');
  control.setAttribute('aria-label',t('已复制'));
  resetTimer=setTimeout(reset,1700);
 },'copyAction');
 function reset(){
  control.classList.remove('copied');
  control.setAttribute('aria-label',label);
 }
 control.title=label;control.setAttribute('aria-label',label);
 control.append($('#copyIcon').content.cloneNode(true));
 const text=node('span','');text.className='copyCaption';text.setAttribute('aria-hidden','true');
 text.append(node('span',caption),node('span',t('已复制')));control.append(text);
 return control;
}
const copyUrl=copyButton(t('复制 Base URL'),$('#endpoint'));
copyUrl.id='copyUrl';$('#endpoint').after(copyUrl);
function showPassword(holder,pass){
 const code=node('code',pass);code.className='pass';
 const copy=copyButton(t('复制密码'),code,t('复制密码'));
 openDialog(t('{holder} 的 Wi-Fi 密码',{holder}),code,copy,node('p',t('开通模型后，Agent 的 API Key 也填这份密码。')));
 setTimeout(()=>{if(code.isConnected)modal.close()},30000);
}
function hidePassword(){hideProviderKey();if(content.querySelector('.pass')){content.replaceChildren();modal.close()}}
document.addEventListener('visibilitychange',()=>{if(document.hidden)hidePassword()});
window.addEventListener('pagehide',hidePassword);
async function mutation(data){
 const version=pageVersion;
 const result=await api(data);
 if(version!==pageVersion)return;
 leavePage();
 if(result.pass&&location.hash==='#accounts'&&!document.hidden){
  const holder=data.name?.trim()||state.accounts.find(x=>x.policy.id===data.id)?.policy.name;
  showPassword(holder,result.pass);
 }else modal.close();
 if(!result.wireless||!result.synced){const msg=modal.open?$('#warning'):$('#alert');msg.textContent=t('账号已保存，设置尚未生效。请刷新后核对账号权限。');msg.hidden=false}
 state=await api();showAccounts();
}
async function sessions(a){
 const version=pageVersion,data=await api({action:'sessions',id:a.id});
 if(version!==pageVersion)return;
 const list=data.sessions.map(s=>{
  const usage=button('',()=>auditFor(a.id,s.id));
  usage.append(tokenNumber(s.used),t(' Token'));
  const line=group(tag(t('终端 {id} · {band}',{id:s.device.slice(0,6).toUpperCase(),band:s.band}),s.end?t('{start} · 已断开 {end}',{start:stamp(s.start),end:stamp(s.end)}):t('{start} · 在线',{start:stamp(s.start)})),usage);
  if(!s.end)line.append(button(t('断开'),async()=>{if(await ask(t('断开本次连接？持有密码仍可重连。'))){await api({action:'disconnect',session:s.id});if(version===pageVersion)await sessions(a)}}));
  return line;
 });
 const intro=node('p',list.length?t('最近 100 次连接 · 点击用量查看明细'):t('暂无个人密码接入记录'));
 if(list.length){intro.className='line';intro.append(tokenSwitch())}
 openPage(t('{name} · 连接记录',{name:a.name}),'#accounts',intro,...list);
}
function auditFor(id,sessionId=''){
 const account=encodeURIComponent(id);
 location.hash='audit/account/'+account+(sessionId?'/'+encodeURIComponent(sessionId):'');
}
function dailyUsage(){
 $('#usageDay').textContent=t('{day} · 上海时间',{day:state.day});
 const labels=[t('Wi-Fi 账号'),t('请求数'),t('已用 Token'),t('预留 Token'),t('每日额度'),t('剩余 Token')];
 const head=node('div','');head.className='usageHead';
 head.append(...labels.map(label=>node('span',label)));
 const scoped=$('#filter').hidden;
 const accounts=scoped?state.accounts.filter(item=>item.policy.id===filter):state.accounts;
 const rows=accounts.map(account=>{
  const {policy:a,requests,used,held}=account;
  const row=node('button','');row.className='usageRow';row.onclick=()=>changeAudit(a.id);
  row.disabled=scoped;row.value=a.id;
  row.setAttribute('aria-pressed',String(filter===a.id));
  row.append(node('strong',a.name));
  [requests,used,held,a.limit].forEach((n,i)=>{
   const cell=node('span','');
   cell.append(i?tokenNumber(n):amount(n));cell.dataset.label=labels[i+1];row.append(cell);
  });
  const quota=quotaMeter(account,dailyBalance(account),'audit');
  quota.dataset.label=labels.at(-1);
  row.append(quota);
  return row;
 });
 $('#daily').replaceChildren(...(rows.length?[head,...rows]:[node('p',t('暂无 Wi-Fi 账号。'))]));
}
async function changeAudit(id){
 if(filter===id)return;
 const version=pageVersion;
 $('#alert').hidden=true;$('#more').hidden=true;
 filter=id;session='';$('#filter').value=id;
 for(const row of document.querySelectorAll('.usageRow'))row.setAttribute('aria-pressed',String(row.value===id));
 try{await bills()}catch(error){
  if(version!==pageVersion||filter!==id)return;
  $('#bills').replaceChildren(node('p',error.message));
 }
}
let billRequest=0;
async function bills(before=0){
 const version=pageVersion;
 const requestId=++billRequest;
 const d=await api({action:'audit',id:filter,session,before});
 if(requestId!==billRequest||version!==pageVersion||rootTab()!=='#audit')return false;
 $('#scope').textContent=session?t('指定会话 · {session}',{session}):t('全部日期 · 上海时间');
 if(!before){
  const list=$('#bills');list.replaceChildren();list.parentElement.scrollTop=0;
  if(!matchMedia('(prefers-reduced-motion: reduce)').matches)list.animate([{opacity:.25},{opacity:1}],{duration:220,easing:'ease-out'});
 }
 for(const r of d.calls){
  const a=state.accounts.find(x=>x.policy.id===r.account)?.policy;
  const charge=tag('',r.id);
  if(r.status==='pending')charge.firstChild.append(t('预留'),' ',tokenNumber(r.held),t(' Token'));
  else charge.firstChild.append(tokenNumber(r.used),t(' Token · HTTP {code}',{code:r.code}));
  $('#bills').append(group(tag(a?.name||t('未知账号'),stamp(r.at)),tag(publicModel(r.model),t('设备 {id} · {session}',{id:r.device.slice(0,6).toUpperCase(),session:r.session})),charge));
 }
 if(!before&&!d.calls.length)$('#bills').append(node('p',session||filter?t('当前筛选范围内没有模型请求。'):!state.accounts.length?t('请先新建 Wi-Fi 账号并授权模型。'):t('用个人密码连接 Wi-Fi 后，在 Agent 发送一条消息，再刷新查看用量。')));
 $('#more').hidden=d.calls.length<100;$('#more').onclick=()=>act(()=>bills(d.calls.at(-1).row));
 return true;
}
const protocols={chat:'OpenAI Chat Completions',anthropic:'Anthropic Messages'};
const brands=new Map(Object.entries({
 'rb-kimi':'kimi-color','rb-kimi-global':'kimi-color','rb-moonshot-cn':'kimi-color','rb-moonshot-global':'kimi-color',
 'rb-glm-api':'zhipu-color','rb-glm-code':'zhipu-color','rb-zai-api':'zai','rb-zai-code':'zai',
 'rb-deepseek':'deepseek-color','rb-qwen':'qwen-color','rb-openrouter':'openrouter-color',
 'rb-openai':'openai','rb-anthropic':'anthropic',iruidong:'raytone'
}));
function brandIcon(id,name){
 const icon=node('span',name.slice(0,1));icon.className='vendorIcon';icon.setAttribute('aria-hidden','true');
 if(brands.has(id)){
  const image=new Image();image.alt='';image.src='/logos/'+brands.get(id)+'.svg';
  image.onerror=()=>icon.textContent=name.slice(0,1);icon.replaceChildren(image);
 }
 return icon;
}
let savedSupplier='';
let replacementTarget=null;
function providers(){
 const focusId=savedSupplier;savedSupplier='';
 const configured=Object.keys(state.providers);
 const enabled=configured.filter(id=>state.providerEnabled[id]);
 const totals=node('div','');totals.className='supplierTotals';
 totals.append(tag(t('已接入供应商'),t('{enabled} / {total} 家已启用',{enabled:enabled.length,total:configured.length})),node('span',t('{count} 个模型',{count:state.models.length})),button(t('管理账号授权'),()=>location.hash='accounts'));
 const rows=Object.entries(state.providers).map(([id,models])=>{
  const p=state.catalog[id],pool=state.keyPools?.[id],displayName=state.presets?.includes(id)?t(p.name):p.name;
  const row=node('article','');row.className='supplier';
  const fold=node('div','');fold.className='supplierFold';fold.inert=true;
  const details=node('div','');details.id='details-'+id;details.className='supplierDetails';
  const clip=node('div','');clip.append(details);fold.append(clip);
  const expand=button('',()=>{
   const opening=fold.inert;
   for(const trigger of document.querySelectorAll('.supplierInfo[aria-expanded=true]')){
    trigger.setAttribute('aria-expanded','false');
    trigger.closest('.supplier').querySelector('.supplierFold').inert=true;
   }
   fold.inert=!opening;expand.setAttribute('aria-expanded',String(opening));
  },'supplierInfo');
  expand.setAttribute('aria-controls',details.id);expand.setAttribute('aria-expanded','false');
  const icon=brandIcon(id,displayName);
  const name=node('span','');name.className='supplierName';
  const address=node('small',p.url);address.title=p.url;
  name.append(node('strong',displayName),address);
  const keys=node('span',pool?t('{count} 把密钥',{count:pool.rows.length}):t('密钥不可用'));
  expand.append(icon,name,node('span',t('{count} 个模型',{count:models.length})),keys);
  const toggle=button('',async()=>{
   toggle.disabled=true;
   const enabled=!state.providerEnabled[id];
   try{
    const result=await api({action:'provider-switch',provider:{id,enabled,previous:models,revision:pool.revision}});
    if(result.enabled!==enabled)throw Error(t('请刷新核对供应商状态。'));
    state.providerEnabled[id]=enabled;
   }catch(e){
    try{state=await api();providers()}catch{delete state.providerEnabled[id]}
    throw e;
   }finally{reflect()}
  },'switch');
  toggle.setAttribute('role','switch');toggle.setAttribute('aria-label',displayName);
  function reflect(){
   const on=state.providerEnabled?.[id];
   toggle.disabled=on==null||!pool;
   toggle.setAttribute('aria-checked',String(!!on));
   toggle.title=on==null?t('无法读取供应商状态'):on?t('关闭供应商'):t('开启供应商');
   row.classList.toggle('paused',on===false);
   totals.querySelector('small').textContent=t('{enabled} / {total} 家已启用',{enabled:configured.filter(key=>state.providerEnabled[key]).length,total:configured.length});
  }
  reflect();
  const chevron=node('span','');chevron.className='chevron';chevron.setAttribute('aria-hidden','true');expand.append(chevron);
  const header=node('div','');header.className='supplierHead';header.append(expand,toggle);
  const active=pool?.rows.filter(k=>!k.off).length;
  const meta=node('div','');meta.className='line';
  const settings='providers/edit/'+encodeURIComponent(id);
  meta.append(node('p',t('接口协议 · {protocol}',{protocol:protocols[p.protocol]})),button(t('设置'),()=>location.hash=settings));
  details.append(meta,node('strong',t('已选模型')),models.length?modelChips(models):node('p',t('未选择模型')));
  if(pool){
   const masks=node('div','');masks.className='supplierKeys';
   const heading=node('strong',t('API 密钥'));
   heading.append(node('small',t('已启用 {active} / {total}',{active,total:pool.rows.length})));
   for(const [index,key] of pool.rows.entries()){
    const line=node('div','');line.className='supplierKey';
    const status=node('span',key.off?t('已停用'):index?t('备用'):t('首选'));
    status.className=key.off?'off':index?'standby':'preferred';
    const copy=copyButton(t('复制完整密钥 {mask}',{mask:key.mask}),async()=>{
     const version=pageVersion;
     const result=await api({action:'reveal-provider',provider:{id,ref:key.ref}});
     if(version===pageVersion&&!fold.inert)return result.key;
    });
    copy.disabled=!direct&&!demoMode;
    const replace=button(t('更换'),()=>{
     replacementTarget={id,ref:key.ref};location.hash=settings;
    });
    replace.setAttribute('aria-label',t('更换密钥 {mask}',{mask:key.mask}));
    line.append(status,node('code',key.mask),copy,replace);masks.append(line);
   }
   details.append(heading,masks);
  }
  if(id===focusId||(!focusId&&demoMode&&id===configured[0])){
   fold.inert=false;expand.setAttribute('aria-expanded','true');
   if(focusId)requestAnimationFrame(()=>row.scrollIntoView({block:'nearest'}));
  }
  row.append(header,fold);return row;
 });
 $('#upstreams').replaceChildren(...(rows.length?[totals,...rows]:[]));
 $('#providerEmpty').hidden=rows.length>0;
 $(rows.length?'#providers .title':'#firstProvider').append($('#addProvider'));
}
async function saveProvider(provider){
 const version=pageVersion;
 const result=await api({action:'providers',provider});
 if(version===pageVersion){savedSupplier=provider.remove?'':provider.id||result.id;modal.close();location.hash='providers'}

}
function chooseProvider(selectedId){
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
  if(ids.includes(selectedId))return providerForm(selectedId,ids);
  const card=button('',()=>location.hash='providers/add/'+encodeURIComponent(ids.find(id=>state.providers[id])||ids[0]));
  const display=t(name),icon=brandIcon(ids[0],display);
  card.append(icon,tag(display,configured?t('已添加 · 设置'):ids.length>1?ids.map(id=>t(state.catalog[id].variant)).join(' / '):''));
  const words=[display,name,...ids.map(id=>state.catalog[id].url)].join(' ').toLowerCase();
  cards.push({card,words});grid.append(card);
 }
 const search=node('input','');search.type='search';search.placeholder=t('搜索厂商或域名');search.setAttribute('aria-label',t('搜索供应商'));
 const empty=node('p',t('未找到厂商，可选择自定义供应商。'));empty.hidden=true;
 search.oninput=()=>{for(const {card,words} of cards)card.hidden=!words.includes(search.value.trim().toLowerCase());empty.hidden=cards.some(({card})=>!card.hidden)};
 const tools=node('div','');tools.className='vendorTools';tools.append(search,button(t('＋ 自定义供应商'),()=>providerForm()));
 openPage(t('添加供应商'),'#providers',tools,grid,empty);
}
function optionsRow(label,items,current,change){
 const row=node('div','');row.className='choices';row.setAttribute('role','group');row.setAttribute('aria-label',label);
 const select=id=>{
  for(const b of row.children)b.setAttribute('aria-pressed',String(b.value===id));
  row.style.setProperty('--position',items.findIndex(([key])=>key===id));
 };
 row.style.setProperty('--count',items.length);
 for(const [id,name] of items){const b=button(name,()=>{select(id);change(id)});b.value=id;row.append(b)}
 select(current);return row;
}
function iconButton(label,path,fn){
 const b=button('',fn,'keyIcon');b.title=label;b.setAttribute('aria-label',label);
 const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg'),shape=document.createElementNS(ns,'path');
 svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('aria-hidden','true');shape.setAttribute('d',path);svg.append(shape);b.append(svg);return b;
}
const mediaGroups=[
 ['视频',/(?:^|-)(?:video|cogvideox?|joyai-echo|veo|sora|kling|seedance|hailuo|t2v|i2v|v2v)(?=\d|-|$)/],
 ['音频',/(?:^|-)(?:audio|music|speech|voice|asr|tts|stt|transcribe|whisper|fun-?asr|sensevoice(?:small)?|cosyvoice|ace-step|yue|suno)(?=\d|-|$)/],
 ['图像',/(?:^|-)(?:image|img|vision|vl|ocr|glm-\d+v|dall-e|flux|cogview|imagen|seedream|stable-diffusion|sdxl|t2i|i2i)(?=\d|-|$)/]
];
const modelFamilies=[
 ['Qwen',/^(?:qwen|qwq|qvq|tongyi)(?=\d|-|$)/],
 ['Kimi',/^(?:(?:kimi|moonshot(?:ai)?)(?=\d|-|$)|k[23](?:-|$))/],
 ['GLM',/^(?:chatglm|glm|zhipu(?:ai)?|z-ai)(?=\d|-|$)/],
 ['DeepSeek',/^deepseek(?=\d|-|$)/],
 ['MiniMax',/^minimax(?=\d|-|$)/],
 ['Gemma',/^(?:med)?gemma(?=\d|-|$)/],
 ['Gemini',/^gemini(?=\d|-|$)/],
 ['OpenAI',/^(?:openai|gpt|o\d+|codex)(?=\d|-|$)/],
 ['Claude',/^(?:claude|anthropic)(?=\d|-|$)/],
 ['Llama',/^(?:meta-)?llama(?=\d|-|$)/],
 ['Mistral',/^(?:mistral|mixtral|codestral)(?=\d|-|$)/],
 ['Grok',/^grok(?=\d|-|$)/],
 ['豆包',/^doubao(?=\d|-|$)/],
 ['Raytone',/^raytone(?=\d|-|$)/]
];
const groupOrder=[...modelFamilies,...mediaGroups].map(([name])=>name).concat('其他');
function modelGroup(id){
 const path=id.toLowerCase().replace(/[._:+-]+/g,'-').split('/').reverse();
 for(const [group,pattern] of mediaGroups)if(pattern.test(path[0]))return group;
 for(const part of path)for(const [group,pattern] of modelFamilies)if(pattern.test(part))return group;
 return '其他';
}
function providerForm(id='',variants=[],tabs=null){
 $('#notice').textContent='';
 const p=state.catalog[id],previous=state.providers[id],fields=[],pool=state.keyPools?.[id];
 const name=node('input',''),url=node('input',''),input=node('input','');
 let rows=(pool?.rows||[]).map(k=>({...k,excluded:new Set((k.skip||[]).map(i=>k.offered[i]))}));
 let expanded=false,editing=null,pending=null,scope=null,preview='',protocol='chat';
 const chosen=new Set(previous),limit=state.maxProviderModels;
 const panel=node('div',''),summary=node('strong',''),keyList=node('div',''),entry=node('div','');
 panel.className='storedKey';keyList.className='keyList';entry.className='keyEntry';
 input.type=$('#login input').type;input.autocomplete='off';input.maxLength=1024;input.setAttribute('aria-label',t('供应商 API Key'));
 const finish=button(t('添加'),()=>commit()),cancel=button(t('取消'),()=>{editKey(null);renderKeys()});
 const hint=node('p','');hint.className='keyHint';hint.setAttribute('role','status');
 if(previous)hint.textContent=t('至少保留一把启用的密钥。更换、停用或移除后，点击「保存」生效。');
 const more=button('',()=>{expanded=!expanded;renderKeys()},'keyMore');
 const add=button(t('＋ 添加密钥'),()=>{editKey(null);entry.hidden=false;add.hidden=true;input.focus()},'addKey');
 entry.append(input,finish,cancel);panel.append(summary,keyList,more,add,entry,hint);
 if(demoMode){
  panel.append(button(t('使用示例 Key'),()=>{
   if(!p){
    if(!name.value)name.value=t('示例供应商');
    if(!url.value)url.value='https://demo.invalid/v1';
   }
   commit(['demo-sample']);
  },'sampleKey'),node('small',t('仅供演示，请勿输入真实密钥。')));
 }
 let hideTimer,viewRequest,showing;
 function hide(){
  clearTimeout(hideTimer);viewRequest?.abort();viewRequest=null;
  if(showing){showing.field.textContent=showing.mask;showing.field.setAttribute('aria-pressed','false');showing=null}
 }
 async function readKey(row){
  hide();const ctrl=new AbortController();viewRequest=ctrl;
  try{
   const value=row.key||(await api({action:'reveal-provider',provider:{id,ref:row.ref}},ctrl.signal)).key;
   if(!ctrl.signal.aborted&&panel.isConnected&&(p||modal.open)&&!document.hidden)return value;
  }catch(e){if(!ctrl.signal.aborted)throw e}
 }
 function editKey(row){
  hide();editing=row;input.value='';entry.hidden=!row&&!!rows.length;add.hidden=!entry.hidden;
  input.placeholder=row?t('粘贴新密钥以替换 {mask}',{mask:row.mask}):t('粘贴 API Key，可一次粘贴多行');finish.textContent=row?t('替换'):t('添加');cancel.hidden=!rows.length;
  input.setAttribute('aria-label',row?t('替换密钥 {mask}',{mask:row.mask}):t('供应商 API Key'));
  if(row){input.focus();input.scrollIntoView({block:'nearest'})}
 }
 function commit(values){
  const keys=[...new Set(values||[input.value.trim()])];
  if(!keys.length||keys.some(k=>!k||k.length<10||k.length>1024||/[^!-~]|,/.test(k)))throw Error(t('请检查 API Key，每行填写一把。'));
  if(editing&&keys.length!==1)throw Error(t('替换时请只粘贴一把密钥。'));
  const other=rows.filter(r=>r!==editing);
  const fresh=keys.filter(key=>!other.some(r=>r.key===key)).map(key=>{
   if(demoMode)key='demo-'+crypto.randomUUID();
   const n=key.length<16?2:4;return {key,off:editing?.off??false,excluded:new Set(),mask:key.slice(0,n)+'••••••••'+key.slice(-n)};
  });
  if(!fresh.length)throw Error(t('密钥已添加。'));
  if(other.length+fresh.length>64)throw Error(t('每家最多添加 64 把密钥。'));
  if(editing)rows[rows.indexOf(editing)]=fresh[0];else rows.push(...fresh);
  if(rows.length>5)expanded=true;
  changedKeys();
  fresh.at(-1).info?.closest('.keyRow')?.scrollIntoView({block:'nearest'});
 }
 input.onpaste=e=>{
  const text=e.clipboardData.getData('text').trim();if(!/[\r\n,]/.test(text))return;
  e.preventDefault();act(()=>commit(text.split(/[\r\n,]+/).map(k=>k.trim()).filter(Boolean)));
 };
 input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();finish.click()}};
 function changedKeys(){
  const primary=rows.findIndex(k=>!k.off);if(primary>0)rows.unshift(...rows.splice(primary,1));
  editKey(null);reset(false);renderKeys();
  if(rows.length)hint.textContent=ready()?t('密钥变更尚未保存。点击「保存」后生效。'):t('密钥变更尚未保存。请拉取模型，选择后保存。');
 }
 function renderKeys(){
  hide();keyList.replaceChildren();keyList.hidden=!rows.length;
  const active=rows.filter(r=>!r.off).length;
  if(!rows.length)hint.textContent=t('添加后会在这里显示脱敏密钥。拉取并选择模型后，点击「保存」完成配置。');
  summary.textContent=rows.length?t('API Key · {count} 把，{active} 把启用',{count:rows.length,active}):t('供应商 API Key');
  more.hidden=rows.length<=5;more.textContent=expanded?t('收起'):t('展开全部 {count} 把密钥',{count:rows.length});more.setAttribute('aria-expanded',String(expanded));
  for(const [index,row] of rows.entries()){
   if(!expanded&&index===5)break;
   const line=node('div','');line.className='keyRow'+(row.off?' off':'');
   const mask=button(row.mask,async()=>{
    if(showing?.field===mask){hide();return}
    const value=await readKey(row);if(!value||!mask.isConnected)return;
    mask.textContent=value;mask.setAttribute('aria-pressed','true');showing={field:mask,mask:row.mask};hideTimer=setTimeout(hide,30000);
   },'keyMask');
   mask.title=t('点击查看完整密钥');mask.setAttribute('aria-pressed','false');mask.disabled=!direct&&!demoMode&&!row.key;
   const copy=copyButton(t('复制完整密钥 {mask}',{mask:row.mask}),()=>readKey(row));copy.disabled=mask.disabled;
   const edit=iconButton(t('更换密钥'),'M4 16L17 3l4 4L8 20l-5 1z M14 6l4 4',()=>editKey(row));
   const info=button('',()=>showScope(scope===row?null:row),'keyCount');
   row.info=info;updateCount(row);
   const toggle=button(row.off?t('启用'):t('停用'),()=>{row.off=!row.off;changedKeys()});toggle.disabled=!row.off&&active===1;
   const lastActive=!row.off&&active===1;
   if(lastActive)toggle.title=t('至少保留一把启用的密钥');
   const remove=button(t('移除'),async()=>{
    hide();
    const message=row.ref?t('保存后将停止使用这把密钥，账号可能失去部分模型权限。'):t('这把密钥尚未保存，将从当前草稿中移除。');
    if(!await ask(t('移除密钥 {mask}？{message}',{mask:row.mask,message}))||!line.isConnected)return;
    rows.splice(index,1);changedKeys();
    if(!rows.length)input.focus();
   },'removeKey');
   remove.disabled=lastActive&&(!!previous||rows.length>1);
   if(remove.disabled)remove.title=t('请先添加或启用其他密钥，也可以直接更换当前密钥');
   const prefer=index===0?node('span',t('首选')):button(t('设为首选'),()=>{rows.unshift(...rows.splice(index,1));changedKeys()});
   prefer.className='prefer';if(row.off)prefer.disabled=true;
   const label=node('div','');label.className='keyLabel';label.append(mask);
   if(!row.ref)label.append(node('small',t('未保存')));
   line.append(label,copy,edit,info,toggle,remove,prefer);keyList.append(line);
  }
 }
 if(p){
   if(variants.length>1){
   if(!tabs)tabs=optionsRow(t('地区或套餐'),variants.map(key=>[key,t(state.catalog[key].variant)+(state.providers[key]?t(' · 已添加'):'')]),id,key=>{
    const hash='#providers/add/'+encodeURIComponent(key);
    if(location.hash===hash)return;
    history.replaceState(history.state,'',hash);
    providerForm(key,variants,tabs);
   });
   fields.push(tabs);
  }
  const endpoint=node('div','');endpoint.className='endpoint';endpoint.append(node('small',protocols[p.protocol]),node('code',p.url));fields.push(endpoint);
 }else{
  name.maxLength=48;name.placeholder=t('供应商名称');url.type='url';url.placeholder='https://api.example.com/v1';url.maxLength=400;
  fields.push(field(t('名称'),name),optionsRow(t('上游协议'),Object.entries(protocols),protocol,v=>{
   if(v===protocol)return;
   protocol=v;url.value='';url.placeholder=v==='chat'?'https://api.example.com/v1':'https://api.example.com';reset(true);
  }),field('Base URL',url),node('small',t('公网使用 HTTPS 域名。可信内网可填固定地址，如 http://192.168.8.20:11434/v1。')));
 }
 function form(){
  if(!entry.hidden&&input.value.trim())commit();
  if(!rows.length||editing)throw Error(t('请先填写 API Key。'));
  const keys=rows.map(({ref,key,off,offered,excluded})=>({ref,key,off,skip:(offered||[]).flatMap((m,i)=>excluded.has(m)?[i]:[])}));
  const change={id,keys,revision:pool?.revision};
  if(!id){
   if(!name.value.trim()||!/^https?:\/\//.test(url.value)||!url.checkValidity())throw Error(t('请填写名称和完整的服务地址。'));
   Object.assign(change,{name:name.value.trim(),protocol,url:url.value.trim()});
  }
  return change;
 }
 const title=node('strong',t('模型')),list=node('div',''),search=node('input','');
 let onlySelected=false;
 const view=optionsRow(t('模型筛选'),[['all',t('全部')],['selected',t('已选')]],'all',value=>{
  onlySelected=value==='selected';list.scrollTop=0;renderModels();
 });
 const back=button(t('全部密钥'),()=>showScope(null),'scopeBack');
 const header=group(title,back);header.classList.add('scopeHeading');
 list.className='modelList providerModels';list.setAttribute('role','group');search.type='search';search.placeholder=t('搜索模型 ID');search.setAttribute('aria-label',t('搜索模型 ID'));
 const selectVisible=button('',()=>selectModels(!shown.every(selected)),'selectVisible');
 const category=node('select','');category.setAttribute('aria-label',t('模型分组'));
 const tools=group(search,category,view,selectVisible);tools.classList.add('modelTools');
 const ready=()=>rows.some(r=>!r.off)&&rows.every(r=>r.off||(r.offered?.length&&(!preview||r.preview===preview)));
 const selected=m=>scope?!scope.excluded.has(m):chosen.has(m);
 function updateCount(row){
  if(!row.info)return;
  const total=row.offered?.length,n=total-row.excluded.size;
  row.info.textContent=row.failed?t('拉取失败'):preview&&!row.off&&row.preview!==preview?t('待拉取'):total?t('{count} 个模型',{count:n===total?n:n+'/'+total}):row.off?t('已停用'):t('待拉取');
  row.info.disabled=!total||!!pending||!!(preview&&!row.off&&row.preview!==preview);row.info.classList.toggle('failed',!!row.failed);
  row.info.setAttribute('aria-pressed',String(row===scope));
 }
 function resetFilters(){
  search.value='';category.value='';onlySelected=false;list.scrollTop=0;
 }
 function showScope(row){
  hide();scope=row;resetFilters();
  renderModels();header.scrollIntoView({block:'nearest'});
 }
 function coverage(){
  const counts=new Map();
  for(const r of rows)if(!r.off)for(const m of r.offered||[]){
   if(!r.excluded.has(m))counts.set(m,(counts.get(m)||0)+1);
  }
  return counts;
 }
 const save=button(t('保存'),async()=>{
  const change=form();
  if(!ready())throw Error(t('请先拉取所有启用密钥的模型。'));
  if(rows.some(r=>!r.off&&r.excluded.size===r.offered.length))throw Error(t('请为每把启用的密钥保留至少一个模型，或停用该密钥。'));
  const counts=coverage(),models=[...chosen].filter(m=>counts.has(m));
  if(!previous&&!models.length)throw Error(t('请至少选择一个模型。'));
  await saveProvider({...change,previous,models,preview});
 },'primary');
 const pull=button(t('拉取模型'),()=>{});
 const status=node('p','');status.setAttribute('role','status');status.className='modelStatus';
 function selectModels(select,visible=shown){
  if(scope){
   for(const m of visible){if(select)scope.excluded.delete(m);else scope.excluded.add(m)}
  }else{
   if(select&&new Set([...chosen,...visible].filter(m=>coverageNow.has(m))).size>limit)throw Error(t('每家最多选择 {limit} 个模型，请先搜索缩小范围。',{limit}));
   for(const m of visible){if(select)chosen.add(m);else chosen.delete(m)}
  }
  if(!select&&visible===shown)onlySelected=false;
  renderModels();
 }
 let shown=[],coverageNow=new Map();
 function modelOption(m,known){
  const option=check(m,selected(m));
  if(!scope&&known)option.append(node('small',t('{count} 把密钥',{count:coverageNow.get(m)})));
  option.firstChild.disabled=!!pending;
  option.firstChild.onchange=()=>{
   const checked=option.firstChild.checked;option.firstChild.checked=!checked;
   act(()=>selectModels(checked,[m]));
  };
  return option;
 }
 function renderModels(){
  rows.forEach(updateCount);coverageNow=coverage();
  const known=ready(),all=scope?scope.offered:known?[...coverageNow.keys()].sort():[...chosen];
  const query=search.value.trim().toLowerCase();
  const count=all.filter(selected).length;
  const groups=new Map(groupOrder.map(name=>[name,[]]));
  for(const m of all)groups.get(modelGroup(m)).push(m);
  const names=groupOrder.filter(name=>groups.get(name).length);
  const current=category.value;
  category.hidden=names.length<2;
  category.replaceChildren(new Option(t('全部分组'),''),...names.map(name=>new Option(t(name)+' · '+groups.get(name).length,name)));
  category.value=names.includes(current)&&!category.hidden?current:'';
  shown=(groups.get(category.value)||all).filter(m=>(!onlySelected||selected(m))&&m.toLowerCase().includes(query));
  const visible=new Set(shown);
  const fragment=document.createDocumentFragment();
  for(const name of names){
   const models=groups.get(name),matches=models.filter(m=>visible.has(m));
   if(!matches.length)continue;
   const section=node('div','');section.className='modelGroup';
   section.setAttribute('role','group');section.setAttribute('aria-label',t(name));
   const heading=node('div','');heading.className='modelHeading';
   heading.append(node('strong',t(name)),node('span',t('已选 {selected} / {total}',{selected:models.filter(selected).length,total:models.length})));
   section.append(heading,...matches.map(m=>modelOption(m,known)));
   fragment.append(section);
  }
  if(!shown.length)fragment.append(node('p',onlySelected&&!count?t('尚未选择模型'):t('没有符合条件的模型')));
  const focused=list.contains(document.activeElement)?[...list.querySelectorAll('input')].indexOf(document.activeElement):-1;
  list.replaceChildren(fragment);
  if(focused>=0){
   const inputs=list.querySelectorAll('input');
   const target=inputs[Math.min(focused,inputs.length-1)]||view.querySelector('[aria-pressed=true]');
   target.focus({preventScroll:true});
  }
  view.style.setProperty('--position',Number(onlySelected));
  for(const tab of view.children)tab.setAttribute('aria-pressed',String((tab.value==='selected')===onlySelected));
  selectVisible.disabled=!!pending||!shown.length;
  const clear=shown.length&&shown.every(selected);
  selectVisible.textContent=query?(clear?t('取消选择结果'):t('全选结果')):category.value?(clear?t('取消本组全选'):t('全选本组')):(clear?t('取消全选'):t('全选'));
  title.textContent=t('{name} · 已选 {count} / {total}',{name:scope?scope.mask:t('模型'),count,total:all.length});
  list.setAttribute('aria-label',scope?t('密钥模型'):t('供应商模型'));
  back.hidden=!scope;pull.hidden=!!scope;
  save.disabled=!!pending||!known||(!previous&&![...chosen].some(model=>coverageNow.has(model)));
  pull.disabled=!!pending;
  pull.textContent=pending?t('拉取中…'):known?t('刷新模型'):t('拉取模型');
  list.hidden=tools.hidden=!all.length;
 }
 function reset(clearKey){
  pending?.abort();pending=null;scope=null;status.textContent='';$('#warning').textContent='';
  if(clearKey){preview='';rows=[];editKey(null);renderKeys();chosen.clear()}
  resetFilters();renderModels();
 }
 url.oninput=()=>reset(true);
 search.oninput=category.onchange=()=>{list.scrollTop=0;renderModels()};
 pull.onclick=()=>act(async()=>{
  if(pending)return;
  const change=form();hide();status.textContent='';
  const request=new AbortController();pending=request;renderModels();
  try{
   const result=await api({action:'fetch-models',provider:change},request.signal);
   if(pending!==request||!pull.isConnected||(!p&&!modal.open))return;
   rows.forEach((r,i)=>r.failed=result.counts[i]===-1);
   const failed=rows.filter(r=>r.failed).length;
   if(failed||!result.preview){status.textContent=t('{failed} 把密钥拉取失败，已保留原选择。请重试或停用失败的密钥。',{failed});return}
   preview=result.preview;
   rows.forEach((r,i)=>{
    if(r.off)return;
    r.preview=preview;r.offered=result.offers[i];r.excluded=new Set(r.offered.filter(m=>r.excluded.has(m)));
   });
   for(const m of chosen)if(!result.models.includes(m))chosen.delete(m);
   hint.textContent=t('已拉取 {count} 个模型。选择模型后点击「保存」，即可在「供应商与模型」中管理。',{count:result.models.length});
   resetFilters();
  }catch(e){if(pending===request&&pull.isConnected&&(p||modal.open))status.textContent=e.message}
  finally{if(pending===request){pending=null;renderModels()}}
 });
 editKey(null);renderKeys();header.append(pull);fields.push(panel,header,status,tools,list);
 const actions=group();actions.classList.add('vendorActions');
 const display=state.presets?.includes(id)?t(p.family||p.name):p?.name;
 if(previous)actions.append(button(t('移除供应商'),async()=>{if(await ask(t('确认移除 {name} 和该供应商的密钥？',{name:display}))){pending?.abort();await saveProvider({id,previous,revision:pool?.revision,remove:true})}},'danger'));
 actions.append(save);renderModels();
 if(p){
  openPage(display,variants.length?'#providers/add':'#providers',...fields,actions);
  $('#detail .backLink').after(brandIcon(id,display));
  if(replacementTarget?.id===id){
   const target=rows.find(row=>row.ref===replacementTarget.ref);
   replacementTarget=null;
   if(target)requestAnimationFrame(()=>{if(panel.isConnected&&!detail.inert)editKey(target)});
  }
 }else openDialog(t('自定义供应商'),...fields,actions);
 hideProviderKey=()=>{hide();pending?.abort()};modal.scrollTop=0;
}
$('#addProvider').onclick=()=>location.hash='providers/add';
$('#create').onclick=()=>location.hash='accounts/new';
$('#filter').onchange=event=>changeAudit(event.target.value);
const uplinkPage=createUplinkPage();
const links=[...document.querySelectorAll('nav a')];
const navigation=$('main nav');
const pill=node('span','');pill.className='selectionMotion';pill.setAttribute('aria-hidden','true');
let selectionMotion;
function selectSection(active){
 const previous=navigation.querySelector('[aria-current=true]');
 if(previous===active)return;
 const from=(pill.isConnected?pill:previous)?.getBoundingClientRect();
 selectionMotion?.cancel();selectionMotion=null;
 pill.remove();navigation.classList.remove('switching');
 for(const link of links)link.setAttribute('aria-current',String(link===active));
 if(!from?.width||matchMedia('(prefers-reduced-motion: reduce)').matches||!active.animate)return;
 const target=active.getBoundingClientRect();
 if(!target.width||!target.height)return;
 Object.assign(pill.style,{left:active.offsetLeft+'px',top:active.offsetTop+'px',width:target.width+'px',height:target.height+'px'});
 navigation.classList.add('switching');navigation.append(pill);
 const motion=pill.animate([
  {transform:`translate(${from.left-target.left}px,${from.top-target.top}px) scale(${from.width/target.width},${from.height/target.height})`},
  {transform:'none'}
 ],{duration:360,easing:'cubic-bezier(.22,1.04,.3,1)'});
 selectionMotion=motion;
 motion.onfinish=motion.oncancel=()=>{
  if(selectionMotion!==motion)return;
  selectionMotion=null;navigation.classList.remove('switching');pill.remove();
 };
}
window.addEventListener('resize',()=>selectionMotion?.cancel());
async function loadPage(){
 const tab=location.hash,version=pageVersion;
 const [root,action,encoded]=tab.split('/'),id=decodeURIComponent(encoded||'');
 if(root==='#uplinks')return uplinkPage.load(action,id);
 if(root==='#management'&&(direct||demoMode))return managementPanel();
 const data=await api();if(version!==pageVersion||tab!==location.hash)return;state=data;
 if(root==='#accounts'){
  showAccounts();
  const account=state.accounts.find(item=>item.policy.id===id)?.policy;
  if(action==='new')edit();
  if(account&&action==='edit')edit(account);
  if(account&&action==='sessions')await sessions(account);
  if(account&&action==='models')openPage(t('{name} · 授权模型',{name:account.name}),'#accounts',modelChips((account.models||[]).map(publicModel)));
 }else if(root==='#providers'){
  providers();
  if(action==='add')chooseProvider(id);
  if(action==='edit'&&Object.hasOwn(state.providers,id))providerForm(id);
 }else if(root==='#audit'){
  const account=action==='account'&&state.accounts.find(item=>item.policy.id===id)?.policy;
  filter=account?id:'';
  session=account?decodeURIComponent(tab.split('/')[3]||''):'';
  const heading=$('#audit h1');
  heading.textContent=account?t('{name} · 用量',{name:account.name}):t('用量审计');
  if(account)heading.prepend(backLink(session?'#accounts/sessions/'+encodeURIComponent(id):'#accounts'));
  $('#filter').hidden=!!account;
  $('#filter').replaceChildren(new Option(t('全部账号'),''),...state.accounts.map(({policy:a})=>new Option(a.name,a.id)));
  $('#filter').value=filter;
  dailyUsage();
  await bills();
 }
}
async function navigate(){
 clearTimeout(timer);clearInterval(accountTimer);confirmation.close('cancel');modal.close();clearSensitive();$('#alert').hidden=true;
 detail.inert=true;
 for(const input of editor.querySelectorAll('input[type=password]'))input.value='';
 const tab=location.hash,version=++pageVersion;
 if(replacementTarget&&tab!=='#providers/edit/'+encodeURIComponent(replacementTarget.id))replacementTarget=null;
 const active=links.find(a=>a.hash===rootTab())||links[0];
 if(active.hash!=='#audit'){session='';filter=''}
 const live=active.hash==='#devices'||(active.hash==='#overview'&&!((direct||demoMode)&&tab==='#management'));
 if(!live){
  const current=$('main > div:not([hidden])');
  if(current)current.inert=true;
  try{await loadPage()}catch(e){
   if(version!==pageVersion||tab!==location.hash)return;
   $('#alert').textContent=e.message;$('#alert').hidden=false;
  }
  if(version!==pageVersion||tab!==location.hash)return;
 }
 selectSection(active);
 for(const a of links)$(a.hash).hidden=a!==active;
 if(detail.inert){editor.replaceChildren();detail.hidden=true;detail.inert=false}
 $(active.hash).inert=false;
 enterPage(detail.hidden?$(active.hash):detail);
 if(detail.hidden)document.title=t(active.dataset.i18n||active.textContent)+' · Raytone Edge Router';window.scrollTo(0,0);
 if(live)refresh();
 if(active.hash==='#accounts')accountTimer=setInterval(()=>{if(!document.hidden&&!modal.open&&detail.hidden)act(loadPage)},5000);
}
async function managementPanel(change){
 const version=pageVersion;
 const options=change?{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(change)}:{};
 const res=await request('/api/management',options);
 const info=await res.json();
 if(version!==pageVersion)return;
 if(!res.ok||!info.ssid)throw Error(info.error==='conflict'?t('配置有变化，请重新打开。'):t('无法读取管理 Wi-Fi 状态，请通过 LAN 5 检查配置。'));
 const {ssid,enabled,active,revision}=info;
 const panel=node('div','');panel.className='adminPanel';
 const toggle=button('',async()=>{
   if(enabled&&!await ask(t('关闭管理 Wi-Fi 会断开管理热点，重新开启需要连接 LAN 5。确定关闭？')))return;
   toggle.disabled=true;
   if(enabled&&location.hostname==='192.168.9.1'){
     panel.append(node('p',t('连接断开后，请通过 LAN 5 访问 http://192.168.8.1:18882/')));
   }
   try{await managementPanel({enabled:!enabled,revision})}finally{toggle.disabled=false}
 },'switch');
 toggle.setAttribute('role','switch');toggle.setAttribute('aria-label',t('启用管理 Wi-Fi'));
 toggle.setAttribute('aria-checked',String(enabled));
 panel.append(group(tag(ssid,enabled?(active?t('2.4 GHz · 已开启'):t('已启用，等待热点就绪')):t('已关闭')),toggle));
 panel.append(tag(t('管理 Wi-Fi'),'http://192.168.9.1:18882/'),tag('LAN 5','http://192.168.8.1:18882/'));
 panel.append(node('p',t('管理 Wi-Fi 仅用于本机管理。关闭后仍可通过 LAN 5 登录。')));
 const parent=history.state?.parent;
 openPage(t('管理 Wi-Fi'),links.some(link=>link.hash===parent?.split('/')[0])?parent:'#overview',panel);
}
function start(){
 $('#preview').hidden=direct;
 if(demoMode)$('#overview').append(button(t('恢复初始示例数据'),async()=>{
  if(!await ask(t('恢复所有示例数据？本次演示中的修改将被清除。')))return;
  const result=await request('/api/reset',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'});
  if(!result.ok)throw Error(t('重置失败，请稍后重试。'));
  history.replaceState(null,'',rootTab());location.reload();
 },'resetDemo'));
 $('#login').hidden=true;$('main').hidden=false;$('#logout').hidden=!direct;$('#management').hidden=!direct&&!demoMode;
 window.addEventListener('hashchange',event=>{
  if(!history.state)history.replaceState({parent:new URL(event.oldURL).hash||'#overview'},'',location.href);
  navigate();
 });navigate();
}
$('#logout').onclick=async()=>{
 try{await request('/api/logout',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'})}
 finally{sessionStorage.removeItem('edgeSession');location.reload()}
};
if(direct&&!auth){
 $('#login').hidden=false;document.title=t('管理员登录')+' · Raytone Edge Router';
 $('#login form').onsubmit=async e=>{
 e.preventDefault();const input=$('#login input'),btn=$('#login button'),msg=$('#login p');btn.disabled=true;msg.textContent='';
 try{
  const body=JSON.stringify({pass:input.value});input.value='';
  const r=await fetch('/api/login',{method:'POST',headers:{'X-Edge-Console':'1','Content-Type':'application/json'},body});
  if(!r.ok){msg.textContent=r.status===429?t('请稍后再试。'):r.status===401?t('管理员密码校验失败。'):t('请连接管理 Wi-Fi 或 LAN 5。');return}
  auth=(await r.json()).session;sessionStorage.setItem('edgeSession',auth);start();
 }catch{msg.textContent=t('登录失败，请检查连接。')}finally{btn.disabled=false}
 };
}else start();
