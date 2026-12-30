'use strict';
const $ = s => document.querySelector(s);
const cards = [...document.querySelectorAll('.cards button')];
const metrics = [...document.querySelectorAll('.metrics a')];
const direct = location.hostname!=='127.0.0.1';
const demoMode=!direct&&document.documentElement.hasAttribute('data-demo');
let auth = direct ? sessionStorage.getItem('edgeSession') : '';
async function request(path,options={}) {
 const r=await fetch(path,{...options,headers:{...options.headers,'X-Edge-Console':'1','X-Edge-Session':auth||''},cache:'no-store'});
 if(direct&&r.status===401){sessionStorage.removeItem('edgeSession');sessionStorage.setItem('edgeLoginNotice','expired');location.reload();throw Error(t('请重新登录。'))}
 return r;
}
let snapshot, selected = bandIndex(), loading = false, timer, managementState = null, networkSetupSkipped = sessionStorage.getItem('edgeNetworkSetupSkipped') === '1';
function node(kind, text) {
  const n = document.createElement(kind);
  n.textContent = text;
  return n;
}
function bandIndex(hash = location.hash) {
 const [root, band] = hash.split('/');
 if (root !== '#devices') return 0;
 return band === '2g' ? 1 : band === '5g' ? 2 : 0;
}
function bandHash(index) {
 return index === 0 ? '#devices' : index === 1 ? '#devices/2g' : '#devices/5g';
}
function selectBand(index) {
 const target = bandHash(index);
 if (location.hash !== target) location.hash = target;
}
function duration(seconds) {
  if (seconds == null) return '—';
  if (seconds < 60) return t('{seconds} 秒', {seconds});
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  return hours ? t('{hours} 小时 {minutes} 分钟', {hours, minutes}) : t('{minutes} 分钟', {minutes});
}
function signalReading(value){
 const reading=node('span','');reading.className='signalReading';
 if(value==null){reading.textContent='—';return reading}
 const bars=node('span','');bars.className='signal';bars.setAttribute('aria-hidden','true');
 for(const cutoff of [-128,-77,-65,-50]){
  const bar=node('i','');
  if(value>=cutoff)bar.className='on';
  bars.append(bar);
 }
 reading.append(bars,value+' dBm');
 return reading;
}
function row(device, band) {
  const tr = node('tr', '');
  const id = t('终端 {id}', {id:device.id.slice(0, 6).toUpperCase()});
  const label = node('td', '');
  const name = device.name || id;
  const owner = node('td', device.ownerName || device.owner || t('未归属'));
  if(device.owner){
    const holder=encodeURIComponent(device.owner);
    const target='#accounts/sessions/'+holder;
    const connection=node('a',name);
    connection.className='deviceLink';
    connection.href=device.session?target+'/'+encodeURIComponent(device.session)+'/'+encodeURIComponent(device.id):target;
    connection.title=device.session?t('查看本次连接'):t('查看连接记录');
    connection.setAttribute('aria-label',name+' · '+connection.title);
    label.append(connection);
    const account=node('a',owner.textContent);
    account.href='#accounts/models/'+holder;
    account.setAttribute('aria-label',t('查看账号 {name}',{name:owner.textContent}));
    owner.replaceChildren(account);
  }else{
    label.textContent=name;
    owner.append(node('small',t('请核验设备使用的个人密码。')));
  }
  label.title = id;
  if (device.mac) label.append(node('small', 'MAC ' + device.mac.toUpperCase()));
  const strength = node('td', '');
  strength.append(signalReading(device.signal));
  const elapsed = node('td', duration(device.seconds));
  elapsed.dataset.label = t('连接时长');
  tr.append(label, owner, node('td', device.ip || '—'), node('td', band), strength, elapsed);
  return tr;
}
function setupLink(label, target) {
  const link = node('a', t(label));
  link.href = target;
  link.className = 'onboardingLink';
  return link;
}
function renderManagementStatus() {
  const status = $('#managementStatus');
  if (!status) return;
  status.classList.toggle('online',!!managementState?.enabled&&!!managementState.active);
  if (!managementState) { status.textContent = t('状态未知'); return; }
  status.textContent = !managementState.enabled ? t('已关闭') : managementState.active ? t('已开启') : t('等待就绪');
}
function renderSetup() {
  const section = $('#onboarding'), setup = snapshot?.setup;
  if (!section) return;
  if (!setup) { section.hidden = true; return; }
  const accounts = Number(setup.accounts) || 0;
  const providers = Number(setup.providers) || 0;
  const goals = $('#onboardingGoals');
  goals.replaceChildren();
  if (!accounts) goals.append(setupLink('创建 Wi-Fi 账号', '#accounts/new'));
  if (!providers) goals.append(setupLink('接入模型供应商', '#providers/add'));
  const ready = snapshot?.route === 'wan' || snapshot?.route === 'wwan';
  const network = !!snapshot && !ready && !networkSetupSkipped;
  $('#networkSetup').hidden = !network;
  section.hidden = !goals.childElementCount && !network;
}
let relayRead;
async function readRelay(path) {
  if (relayRead?.path === path) return (await relayRead.result).clone();
  const previous = relayRead?.result;
  const result = previous ? previous.catch(() => {}).then(() => request(path)) : request(path);
  relayRead = {path, result};
  try {
    return (await result).clone();
  } finally {
    if (relayRead?.result === result) relayRead = null;
  }
}
async function loadManagementStatus(version) {
  if (!direct && !demoMode) return;
  try {
    const response = await readRelay('/api/management');
    const info = await response.json();
    if (version !== pageVersion) return;
    managementState = response.ok && info.ssid ? info : null;
  } catch {
    if (version !== pageVersion) return;
    managementState = null;
  }
  renderManagementStatus();
}
function render() {
  const rows = new Map();
  const aps = Array.isArray(snapshot?.ap) ? snapshot.ap : [];
  const partial = aps.some(x => x.unavailable);
  const missingBands = aps.filter(x => x.unavailable).map(x => x.band).filter(Boolean);
  const recognized = new Map();
  for (const ap of aps) {
    if (ap.unavailable) continue;
    for (const d of ap.devices || []) if (!recognized.has(d.id)) recognized.set(d.id, d);
  }
  const wired = {up:t('网线已连接'), down:t('未检测到连接'), unknown:t('状态未知')};
  const channel = snapshot?.relay_channel ? t(' · 信道 {channel}', {channel:snapshot.relay_channel}) : '';
  const routeKnown = snapshot?.route === 'wan' || snapshot?.route === 'wwan';
  const routeText = snapshot?.route === 'wan' ? t('有线 WAN 已连接') : snapshot?.route === 'wwan' ? t('无线中继已连接') : snapshot?.route === 'other' ? t('其他线路') : t('上网出口未确认');
  $('#connection').textContent = snapshot ? routeText : t('设备数据暂不可用');
  $('#connection').classList.toggle('online', !!snapshot && routeKnown && !partial);
  $('#wanStatus').textContent = wired[snapshot?.wan] || '—';
  $('#wanStatus').classList.toggle('online',snapshot?.wan==='up');
  $('#relayStatus').classList.toggle('online',snapshot?.route==='wwan');
  $('#relayStatus').textContent = !snapshot ? '—' : snapshot.route === 'wwan' ? t('使用中')+channel : t('未使用');
  const separator = document.documentElement.lang === 'en' ? ', ' : '、';
  const scopeText = t('已识别 {count} 台 · {bands} 未读到', {count:recognized.size, bands:missingBands.join(separator)});
  const total = metrics[0];
  total.querySelector('b').textContent = !snapshot ? '—' : partial ? '—' : String(recognized.size);
  total.querySelector('.metricLabel').textContent = t('在线无线终端');
  $('#totalScope').hidden = !partial;
  $('#totalScope').textContent = partial ? scopeText : '';
  $('#coverageBar').hidden = !partial;
  const bandChanged=cards[selected].getAttribute('aria-pressed')!=='true';
  cards.forEach((card,i) => {
    card.setAttribute('aria-pressed', String(selected === i));
    if (!i) {
      card.querySelector('b').textContent = !snapshot ? '—' : partial ? '—' : String(recognized.size);
      const scope = card.querySelector('small');
      scope.hidden = !partial;
      scope.textContent = partial ? scopeText : '';
      return;
    }
    const ap = aps[i-1];
    const unavailable = !!ap?.unavailable;
    const value = !ap || unavailable ? '—' : String((ap.devices || []).length);
    card.classList.toggle('fault', unavailable);
    card.querySelector('b').textContent = value;
    metrics[i].querySelector('b').textContent = value;
    card.querySelector('span').textContent = ap?.band || (i === 1 ? '2.4 GHz' : '5 GHz');
    card.querySelector('small').textContent = !ap ? t('等待热点信息') : unavailable ? t('热点暂不可用或读取失败') : t('{ssid} · 信道 {channel}', {ssid:ap.ssid, channel:ap.channel});
    if (unavailable || !ap) return;
    if (selected && selected !== i) return;
    for (const d of ap.devices || []) {
      const bands = rows.get(d.id)?.bands || [];
      rows.set(d.id, {device:d, bands:[...bands,ap.band]});
    }
  });
  const body=$('#devices tbody');
  const focused=body.contains(document.activeElement)?document.activeElement:null;
  body.replaceChildren(...Array.from(rows.values(), x => row(x.device,x.bands.join(' / '))));
  if(focused)body.querySelector('a[href="'+CSS.escape(focused.hash)+'"]')?.focus({preventScroll:true});
  $('#empty').hidden = rows.size > 0;
  $('#empty').textContent = !snapshot ? t('设备数据暂不可用') : selected === 0 && partial ? t('可读取的热点中没有已认证终端，请检查未读取的频段') : t('当前没有已认证的无线终端');
  if (snapshot && aps[selected-1]?.unavailable) $('#empty').textContent = t('请在 LuCI 检查当前频段的热点与上游信道');
  const band = selected ? cards[selected].querySelector('span').textContent : '';
  $('#bandFilter').hidden = !selected;
  if (selected) {
    $('#clearBand').textContent = t('仅 {band} ×', {band});
    $('#clearBand').setAttribute('aria-label', t('清除 {band} 筛选', {band}));
  }
  if(bandChanged&&!$('#devices').hidden&&matchMedia('(prefers-reduced-motion: no-preference)').matches){
    const results=rows.size?body:$('#empty');
    const opacity=Math.min(.82,Number(getComputedStyle(results).opacity));
    for(const motion of results.getAnimations())if(motion.id==='bandResults')motion.cancel();
    results.animate([{opacity},{opacity:1}],{
      id:'bandResults',duration:180,easing:'ease-out'
    });
  }
  const lab = snapshot?.lab;
  $('#lab').hidden = !lab;
  if (lab) {
    $('#counts').textContent = lab.matched ? t('密码 A　{a} 台　　密码 B　{b} 台　　未归属　{unknown} 台', {a:lab.a, b:lab.b, unknown:lab.unknown}) : t('正在核对无线授权，暂不显示台数');
    $('#rejoin').textContent = lab.rejoin ? t('已观察到 A 断开并重新加入。') : lab.simultaneous ? t('已观察到 A 两台、B 一台。等待一台 A 断开再加入。') : t('请用两台设备连接 A，一台连接 B。');
  }
  renderSetup();
  renderManagementStatus();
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
cards.forEach((c,i) => c.onclick = () => selectBand(i));
$('#clearBand').onclick = $('#allBands').onclick = () => selectBand(0);
$('#refreshDevices').onclick = () => refresh();
$('#skipNetworkSetup').onclick = () => {
  networkSetupSkipped = true;
  sessionStorage.setItem('edgeNetworkSetupSkipped', '1');
  renderSetup();
};
$('#checkWan').onclick = () => {
  refresh();
  document.querySelector('.networkList')?.scrollIntoView({ block: 'nearest' });
};
document.addEventListener('visibilitychange', () => {
  if (document.hidden) { clearTimeout(timer); }
  else refresh();
});

let state, accountTimer, filter='', session='', auditDate='', auditMode='global', busy=false, pageVersion=0;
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
$('#audit .usageTools').append(tokenSwitch());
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
function ask(message,confirmLabel){
 $('#question').textContent=message;confirmation.classList.toggle('impact',message.includes('\n'));confirmation.returnValue='cancel';
 const ok=confirmation.querySelector('button[value=ok]');
 ok.textContent=confirmLabel||t('确认');
 return new Promise(resolve=>{
  confirmation.onclose=()=>{ok.textContent=t('确认');resolve(confirmation.returnValue==='ok')};
  confirmation.showModal();
 });
}
function editingDraft(){
 const fields='input:not([type=hidden]):not([type=checkbox]):not([type=radio]):not([type=search]),textarea,select';
 if(modal.open&&content.querySelector(fields))return true;
 if(detail.hidden||editor.querySelector('.vendors'))return false;
 return !!editor.querySelector(fields);
}
globalThis.beforeLanguageSwitch=async()=>{
 if(!editingDraft())return true;
 return ask(t('切换语言将放弃当前未保存的草稿，确定继续？'),t('放弃草稿并切换'));
};
const editGlyph='M3.5 20.5 4.6 16 16.4 4.2a2.4 2.4 0 0 1 3.4 3.4L8 19.4zM14.5 6.1l3.4 3.4M13 20.5h7.5';
const settingsGlyph='M10 2.5h4l.7 2.4 2.1 1.2 2.4-.6 2 3.5-1.8 1.8v2.4l1.8 1.8-2 3.5-2.4-.6-2.1 1.2-.7 2.4h-4l-.7-2.4-2.1-1.2-2.4.6-2-3.5 1.8-1.8v-2.4L2.8 9l2-3.5 2.4.6 2.1-1.2zM15.25 12a3.25 3.25 0 1 1-6.5 0 3.25 3.25 0 1 1 6.5 0Z';
const glyphNames=new Map([[settingsGlyph,'settings'],[editGlyph,'edit']]);
function iconControl(control,label,path){
 control.title=label;
 control.setAttribute('aria-label',label);
 control.classList.add('iconAction');
 if(glyphNames.has(path))control.dataset.glyph=glyphNames.get(path);
 const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg'),shape=document.createElementNS(ns,'path');
 svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('aria-hidden','true');
 shape.setAttribute('d',path);svg.append(shape);control.replaceChildren(svg);
 return control;
}
function iconButton(label,path,fn){return iconControl(button('',fn),label,path)}
const addGlyph='M12 5v14M5 12h14';
function addControl(control){
 control.classList.add('addAction');
 const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg'),shape=document.createElementNS(ns,'path');
 svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('aria-hidden','true');
 shape.setAttribute('d',addGlyph);svg.append(shape);
 control.prepend(svg);
 return control;
}
for(const add of document.querySelectorAll('#create,#addProvider,#addUplink'))addControl(add);
iconControl($('#close'),t('关闭'),'M6 6l12 12M6 18 18 6');
iconControl($('#adminHotspotLink'),t('管理员热点'),'M2.5 7.5a13.5 13.5 0 0 1 19 0M6 11a8.5 8.5 0 0 1 12 0M7 15.5h10v5.5H7zM9.5 15.5v-1a2.5 2.5 0 0 1 5 0v1');
function backLink(hash){
 const link=iconControl(node('a',''),t('返回'),'M20 12H4m7-7-7 7 7 7');link.classList.add('backLink');link.href=hash;
 link.onclick=event=>{
  if(event.metaKey||event.ctrlKey||event.shiftKey||event.altKey)return;
  event.preventDefault();
  if(history.state?.parent===hash)history.back();
  else location.replace(hash);
 };
 return link;
}
function showMenu(select,keyboard){
 for(const previous of document.querySelectorAll('.selectMenu')){
  if(previous.matches(':popover-open'))previous.hidePopover();
  previous.remove();
 }
 const menu=node('div','');menu.className='selectMenu';menu.popover='auto';menu.setAttribute('role','listbox');
 menu.classList.toggle('keyboard',keyboard);
 menu.setAttribute('aria-label',select.getAttribute('aria-label')||select.labels[0]?.firstChild.textContent||t('选项'));
 const items=Array.from(select.options,option=>{
  const item=node('button',option.label);item.type='button';item.disabled=option.disabled;
  if(select.id==='auditDate'&&option.value){
   const dateLabel=node('span',option.label);
   dateLabel.className='menuDate';
   dateLabel.dataset.date=option.value;
   item.setAttribute('aria-label',option.label);
   item.replaceChildren(dateLabel);
  }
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
 const bounds=(select.closest('.auditChoice')||select).getBoundingClientRect(),below=innerHeight-bounds.bottom;
 const up=below<Math.min(320,items.length*50+10)&&bounds.top>below;
 const width=Math.min(document.documentElement.clientWidth,bounds.width);
 menu.style.width=width+'px';
 menu.style.left=Math.max(0,Math.min(bounds.left,document.documentElement.clientWidth-width))+'px';
 menu.style[up?'bottom':'top']=(up?innerHeight-bounds.top:bounds.bottom)+6+'px';
 menu.style.maxHeight=Math.min(320,(up?bounds.top:below)-18)+'px';
 menu.style.transformOrigin=up?'bottom':'top';
 if(up)menu.classList.add('opensUp');
 menu.onkeydown=event=>{
  const index=items.indexOf(document.activeElement);
  const next={ArrowDown:index+1,ArrowUp:index-1,Home:0,End:items.length-1}[event.key];
  if(next!==undefined){
   menu.classList.add('keyboard');
   event.preventDefault();
   const step=event.key==='End'||event.key==='ArrowUp'?-1:1;
   let position=next;
   while(items[position]?.disabled)position+=step;
   items[position]?.focus();
  }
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
 select.classList.add('expanded');menu.showPopover();
 for(const label of menu.querySelectorAll('.menuDate')){
  if(label.scrollWidth>label.clientWidth)label.textContent=label.dataset.date;
 }
 items[select.selectedIndex]?.focus({preventScroll:true});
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
 select.focus({preventScroll:true});showMenu(select,event.type==='keydown');
}
document.addEventListener('mousedown',interceptSelect);
document.addEventListener('click',interceptSelect);
document.addEventListener('keydown',interceptSelect);
function openPage(title,parent,...fields){
 clearSensitive();
 detail.inert=false;
 const heading=$('#detail h1');heading.replaceChildren(backLink(parent),title.content??title);
 const switching=fields[0]?.classList.contains('choices')&&editor.firstElementChild?.classList.contains('choices');
 editor.replaceChildren(...fields);
 detail.hidden=false;
 document.title=(title.text??title)+' · Raytone Edge Router';if(!switching)window.scrollTo(0,0);
}
function rootTab(){return location.hash.split('?')[0].split('/')[0]||'#overview'}
function leavePage(){
 if(detail.hidden)return;
 clearSensitive();editor.replaceChildren();detail.hidden=true;
 history.replaceState(null,'',rootTab());
 document.title=$('nav a[aria-current=true]').title+' · Raytone Edge Router';
}
const publicModel=m=>m.slice(m.indexOf('/')+1);
function modelChips(models){
 const list=node('div','');list.className='modelIds';
 list.append(...models.map(id=>node('code',id)));
 return list;
}
let expandedAccount='';
document.addEventListener('click',event=>{
 const menu=$('#people .more[open]');
 if(menu&&!menu.querySelector('summary').contains(event.target))menu.open=false;
});
document.addEventListener('keydown',event=>{
 const menu=event.target.closest?.('#people .more[open]');
 if(menu&&event.key==='Escape'){
  menu.open=false;
  menu.querySelector('summary').focus();
 }
});
function devicesPartial(){
 return !state.wireless||!state.ap||state.ap.length<2||state.ap.some(ap=>ap.unavailable||!Array.isArray(ap.devices)||ap.devices.some(device=>!device.owner));
}
function accountDevices(id){
 const connected=new Map();
 for(const ap of state.ap||[])for(const device of ap.devices||[]){
  if(device.owner!==id)continue;
  if(!connected.has(device.id))connected.set(device.id,{device,bands:[]});
  connected.get(device.id).bands.push(ap.band);
 }
 return connected;
}
function disablePrompt(name,count){
 return (count==null?t('停用「{name}」并断开该账号的全部设备。',{name}):t('停用「{name}」并断开 {count} 台设备。',{name,count}))+t('账号与历史记录将保留。');
}
async function changeAccount(id,remove=false){
 const version=pageVersion,record=state?.accounts.find(item=>item.policy.id===id);
 if(!record)return;
 const a=record.policy,partial=devicesPartial(),count=partial?null:accountDevices(id).size;
 const {revision,name,wifi,models,limit}=a;
 const label=remove?t('永久删除'):wifi?t('停用账号'):t('重新启用');
 const prompt=remove?t('永久删除「{name}」？原密码将失效，操作无法撤销。',{name}):wifi?disablePrompt(name,count):t('重新启用「{name}」？原密码将恢复有效。',{name});
 if(!await ask(prompt,label)||version!==pageVersion)return;
 try{
  const result=await api(remove?{action:'remove',id,revision}:{action:'edit',id,revision,name,wifi:!wifi,models:models||[],limit});
  if(!remove&&(!result.wireless||!result.synced))throw Error(t('账号已保存，设置尚未生效。请刷新后核对账号权限。'));
  expandedAccount='';
 }finally{
  if(version===pageVersion)await loadPage();
 }
}
function modelSources(routes){
 const groups=new Map();
 for(const route of routes||[]){
  const model=publicModel(route),id=route.split('/')[0];
  if(!groups.has(model))groups.set(model,new Set());
  groups.get(model).add(id);
 }
 return groups;
}
function accessSummary(account,balance,groups){
 const enabled=[...groups.values()].filter(ids=>[...ids].some(id=>state.providerEnabled?.[id]===true)).length;
 const reasons=[];
 if(!account.policy.wifi)reasons.push(t('已停用'));
 if(!account.synced||!state.wireless)reasons.push(t('授权待同步'));
 if(!groups.size)reasons.push(t('仅上网'));
 else{
  if(!enabled)reasons.push([...groups.values()].some(ids=>[...ids].some(id=>state.providerEnabled?.[id]==null))?t('供应商状态未知'):t('没有已启用的授权来源'));
  if(!balance.left)reasons.push(account.used>=account.policy.limit?t('今日额度已用完 · 上海时间 00:00 重置'):t('当前可用 0 · {held} 待结算。请求结算后可刷新查看。',{held:compactTokens.format(account.held)}));
 }
 const label=enabled&&enabled<groups.size?t('已授权 {count} · 来源已启用 {enabled}',{count:groups.size,enabled}):t('已授权 {count} 个模型',{count:groups.size});
 return {label,status:reasons.join(' · '),reasons};
}
function accountModels(account){
 const a=account.policy,groups=modelSources(a.models);
 const {label,status}=accessSummary(account,dailyBalance(account),groups);
 const tools=group(button(t('修改授权'),()=>location.hash='accounts/edit/'+encodeURIComponent(a.id)),button(t('查看供应商'),()=>location.hash='providers'),button(t('查看连接记录'),()=>location.hash='accounts/sessions/'+encodeURIComponent(a.id)));
 tools.className='actions modelLinks';
 const fields=[tag(label,status),tools];
 if(groups.size)fields.push(node('small',t('来源启用不代表上游已验证可用。')));
 for(const [model,ids] of groups){
  const details=node('details',''),summary=node('summary','');
  summary.append(node('code',model));details.append(summary);
  for(const id of ids){
   const name=state.catalog[id]?.name||id;
   const enabled=state.providerEnabled?.[id];
   const source=node('p','');
   const stateLabel=node('span',enabled==null?t('状态未知'):enabled?t('已启用'):t('已暂停'));
   if(enabled)stateLabel.className='online';
   source.append(node('span',state.presets?.includes(id)?t(name):name),stateLabel);
   details.append(source);
  }
  const entry=group(details,copyButton(t('复制')+' '+model,summary.firstChild));
  entry.classList.add('accessModel');fields.push(entry);
 }
 openPage(t('{name} · 授权模型',{name:a.name}),'#accounts',...fields);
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
  quota.textContent=audit||!account.policy.models?.length?'—':t('未设置 Token 额度');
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
  meter.dataset.focus='quota';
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
 $('#health').textContent=t(state.wireless?'{count} 个账号':'{count} · 无线设置未生效，请检查热点',{count:state.accounts.length});
 if(accountDraft){
  if(accountDraft.id&&!state.accounts.some(item=>item.policy.id===accountDraft.id))accountDraft=null;
  else $('#health').append(button(t('继续账号授权'),()=>location.hash=accountDraft.id?'accounts/edit/'+encodeURIComponent(accountDraft.id):'accounts/new'));
 }
 if(!state.accounts.some(item=>item.policy.id===expandedAccount))expandedAccount='';
 const openAccount=$('#people .more[open]')?.closest('[data-account]').dataset.account;
 const partial=devicesPartial();
 const rows=state.accounts.map((account,index)=>{
  const {policy:a}=account;
  const balance=dailyBalance(account);
  const connected=accountDevices(a.id);
  const count=connected.size;
  const models=modelSources(a.models);
  const info=node('div','');
  info.className='person';
  info.append(node('strong',a.name));
  const {label,status,reasons}=accessSummary(account,balance,models);
  const access=node('div','');
  access.className='permissions';
  if(models.size){
   const modelsButton=button(label,()=>location.hash='accounts/models/'+encodeURIComponent(a.id),'modelCount');
   modelsButton.dataset.focus='models';
   access.append(modelsButton);
  }
  if(status){
   const alert=models.size>0||reasons.some(reason=>reason!==t('仅上网'));
   const statusNode=node(models.size?'small':'strong',status);
   if(alert)statusNode.className='alert';
   access.append(statusNode);
  }
  const panel=node('div',''),body=node('div','');
  panel.className='deviceFold';panel.id='device-fold-'+index;panel.append(body);
  const devices=button(partial?(count?t('至少 {count} 台在线',{count}):t('在线数量未知')):t('{count} 台在线',{count}),()=>{
   expandedAccount=expandedAccount===a.id?'':a.id;
   for(const trigger of document.querySelectorAll('#people .connections')){
    const open=trigger===devices&&expandedAccount===a.id;
    trigger.setAttribute('aria-expanded',String(open));
    document.getElementById(trigger.getAttribute('aria-controls')).inert=!open;
   }
  },count?'connections online':'connections');
  devices.dataset.focus='connections';
  devices.setAttribute('aria-controls',panel.id);
  devices.setAttribute('aria-expanded',String(expandedAccount===a.id));
  panel.inert=expandedAccount!==a.id;
  info.append(devices);
  for(const {device,bands} of connected.values()){
   const line=node('div','');line.className='connectedDevice';
   line.append(tag(device.name||t('终端 {id}',{id:device.id.slice(0,6).toUpperCase()}),[device.ip,...bands].filter(Boolean).join(' · ')),
    signalReading(device.signal),
    node('span',device.seconds==null?'—':t('已连接 {duration}',{duration:duration(device.seconds)})));
   body.append(line);
  }
  if(partial||!count)body.append(node('p',partial?t('设备数据不完整，请刷新核对。'):t('当前没有在线设备')));
  const history=button(t('查看连接记录'),()=>location.hash='accounts/sessions/'+encodeURIComponent(a.id),'historyLink');
  history.dataset.focus='history';
  body.append(history);
  const quota=quotaMeter(account,balance,'accounts');
  const actions=node('div','');actions.className='actions';
  const accessButton=iconButton(t('权限与额度')+' · '+a.name,editGlyph,()=>location.hash='accounts/edit/'+encodeURIComponent(a.id));
  accessButton.dataset.focus='access';
  const more=node('details','');more.className='more';
  more.open=openAccount===a.id;
  const summary=iconControl(node('summary',''),t('更多操作')+' · '+a.name,'M5 12h.01M12 12h.01M19 12h.01');
  summary.dataset.focus='more';
  const morePanel=node('div','');morePanel.className='morePanel';
  if(direct||demoMode){
   const reveal=button(t('查看密码'),async()=>{
    const current=state.accounts.find(item=>item.policy.id===a.id);
    if(!current)return;
    const {pass}=await api({action:'reveal',id:current.policy.id,revision:current.policy.revision});
    if(location.hash==='#accounts'&&!document.hidden)showPassword(current.policy.name,pass);
   },'reveal');
   reveal.dataset.focus='reveal';
   morePanel.append(reveal);
  }
  const usage=button(t('用量'),()=>auditFor(a.id));
  usage.dataset.focus='usage';
  morePanel.append(usage);
  const toggle=button(a.wifi?t('停用账号'):t('重新启用'),()=>changeAccount(a.id));
  toggle.dataset.focus='toggle';
  morePanel.append(toggle);
  if(!a.wifi&&account.synced&&account.removable===true){
   const remove=button(t('永久删除'),()=>changeAccount(a.id,true),'danger');
   remove.dataset.focus='remove';
   morePanel.append(remove);
  }
  more.append(summary,morePanel);
  actions.append(accessButton,more);
  const row=group(info,access,quota,actions,panel);
  row.dataset.account=a.id;
  rowPolicies.set(row,JSON.stringify(a));
  return row;
 });
 const people=$('#people');
 if(!rows.length){people.replaceChildren(node('p',t('暂无个人账号。新建账号后，将生成一份可在两种频段使用的密码。')));return}
 const active=document.activeElement;
 const focusRow=active?.closest?.('#people .item');
 const focusAccount=focusRow?.dataset.account;
 const focusKey=active?.dataset?.focus;
 const existing=new Map();
 for(const child of people.children)if(child.dataset?.account)existing.set(child.dataset.account,child);
 const ordered=rows.map(row=>{
  const current=existing.get(row.dataset.account);
  if(!current)return row;
  if(rowPolicies.get(current)!==rowPolicies.get(row)||!current.isEqualNode(row))current.replaceWith(row);
  else return current;
  return row;
 });
 for(const child of [...people.children])if(!ordered.includes(child))child.remove();
 ordered.forEach((row,index)=>{
  if(people.children[index]!==row)people.insertBefore(row,people.children[index]||null);
 });
 if(focusAccount&&focusKey){
  const target=people.querySelector('[data-account="'+CSS.escape(focusAccount)+'"] [data-focus="'+CSS.escape(focusKey)+'"]');
  const current=document.activeElement;
  if(target&&current!==target&&(!current||current===document.body||!people.contains(current)))target.focus({preventScroll:true});
 }
}
let accountDraft;
function edit(a){
 const draft=accountDraft?.id===a?.id?accountDraft:null;
 accountDraft=null;
 const name=node('input','');name.value=draft?.name??a?.name??'';name.maxLength=40;name.placeholder=t('姓名或备注');
 const wifi=check(t('允许连接 Wi-Fi'),draft?.wifi??a?.wifi??true);
 const allow=check(t('允许使用模型'),!!draft||!!a?.models?.length);
 const grants=node('div','');grants.className='grants';
 const byProvider=new Map();
 const routes=state.models||[];
 const models=routes.map(route=>{
  const id=route.split('/')[0];
  if(!byProvider.has(id)){
   const list=node('div','');list.className='modelList';
   const catalog=state.catalog[id],provider=state.presets?.includes(id)?t(catalog.name):catalog.name;
   const name=provider+(state.providerEnabled?.[id]==null?' · '+t('状态未知'):state.providerEnabled[id]?'':t(' · 已关闭'));
   list.setAttribute('role','group');list.setAttribute('aria-label',name);
   grants.append(node('strong',name),list);byProvider.set(id,list);
  }
  const option=check(publicModel(route),a?.models?.includes(route)||false);
  byProvider.get(id).append(option);return option;
 });
 const limit=node('input','');limit.type='number';limit.min=1;limit.max=1e9;limit.value=draft?.limit??(a?.limit||state.defaultLimit);
 const options=node('div','');options.append(grants,field(t('每日共享额度 · Token'),limit));
 const setup=node('div',''),summary=node('small','');summary.setAttribute('role','status');
 const paused=models.length&&[...byProvider.keys()].every(id=>state.providerEnabled?.[id]===false);
 const configured=Object.keys(state.providers).length>0;
 setup.append(node('p',paused?t('所有来源均已暂停，请先启用供应商。'):configured?t('供应商尚未选择模型，请先配置模型。'):t('请先接入供应商，再选择模型。')),
  button(configured?t('查看供应商'):t('去接入供应商'),()=>{
   accountDraft={id:a?.id,name:name.value,wifi:wifi.firstChild.checked,limit:limit.value};
   location.hash=configured?'providers':'providers/add';
  }),button(a?t('仅保留上网权限'):t('先创建仅上网账号'),()=>{allow.firstChild.checked=false;update();save.focus()}));
 const selected=()=>allow.firstChild.checked?routes.filter((route,i)=>models[i].firstChild.checked):[];
 const save=button(a?t('保存权限与额度'):t('创建并生成个人密码'),async()=>{
  const enabled=allow.firstChild.checked,granted=selected();
  if(!name.value.trim()||enabled&&(!granted.length||!limit.checkValidity()||!limit.value))throw Error(t('请填写持有人，开通模型时须选择模型并设置正整数额度。'));
  if(a?.wifi&&!wifi.firstChild.checked&&!await ask(disablePrompt(name.value,null),t('保存并停用')))return;
  await mutation({action:a?'edit':'create',id:a?.id,revision:a?.revision,name:name.value,wifi:wifi.firstChild.checked,models:granted,limit:enabled?Number(limit.value):0});
 },'primary');
 function update(){
  const enabled=allow.firstChild.checked,count=modelSources(selected()).size;
  setup.hidden=!enabled||!!models.length&&!paused;
  options.hidden=!enabled||!models.length;
  save.disabled=enabled&&!count;
  summary.textContent=!enabled?t('仅上网'):count?t('授权 {count} 个模型 · 每日额度由此账号的设备共享',{count}):models.length?t('请选择至少一个模型'):'';
  if(!wifi.firstChild.checked)summary.textContent=[t('已停用'),summary.textContent].filter(Boolean).join(' · ');
 }
 allow.onchange=wifi.onchange=grants.onchange=update;update();
 const fields=[field(t('持有人'),name),wifi,allow,setup,options,group(summary,save)];
 if(a)fields.push(node('h2',t('个人凭证')),button(t('重置密码'),async()=>{
  if(await ask(t('未保存的修改将丢弃。原密码将立即失效，所有设备需要重新连接 Wi-Fi 并更新 Agent 的 API Key。'),t('丢弃修改并重置密码')))await mutation({action:'rotate',id:a.id,revision:a.revision});
 },'danger'));
 openPage(a?t('权限与额度'):t('新建账号'),'#accounts',...fields);name.focus();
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
let fullKeyConfirmed=false;
function keyCopyButton(mask,read,receipt){
 const control=copyButton(t('复制完整密钥 {mask}',{mask}),async()=>{
  if(!fullKeyConfirmed){
   const accepted=await ask(t('将完整密钥 {mask} 复制到剪贴板？其他应用可能读取明文。',{mask}),t('复制完整密钥'));
   if(!accepted||!control.isConnected||document.hidden)return;
   fullKeyConfirmed=true;
  }
  if(receipt)receipt.textContent='';
  return read();
 },receipt);
 return control;
}
function copyButton(label,source,receipt){
 let resetTimer;
 const control=button('',async()=>{
  clearTimeout(resetTimer);
  reset();
  const value=typeof source==='function'?await source():source.textContent;
  if(!value||!control.isConnected||document.hidden)return;
  try{await copyText(value)}catch{
   if(receipt){receipt.textContent=t('复制失败，请重试。');return}
   if(typeof source==='function')throw Error(t('复制失败，请在供应商设置中选择「显示 30 秒」并手动复制。'));
   window.getSelection().selectAllChildren(source);
   throw Error(t('已选中内容，请手动复制。'));
  }
  control.classList.add('copied');
  status.textContent=t('已复制');
  resetTimer=setTimeout(reset,1700);
 },'iconAction copyAction');
 function reset(){
  control.classList.remove('copied');
  status.textContent='';
 }
 control.title=label;control.setAttribute('aria-label',label);
 const status=node('span','');status.className='copyStatus';status.setAttribute('role','status');
 control.append($('#copyIcon').content.cloneNode(true),status);
 return control;
}
const copyUrl=copyButton(t('复制 Base URL'),$('#endpoint'));
copyUrl.id='copyUrl';$('#endpoint').after(copyUrl);
function showPassword(holder,pass){
 const code=node('code',pass);code.className='pass';
 const line=node('div','');line.className='passwordLine';
 line.append(code,copyButton(t('复制密码'),code));
 openDialog(t('{holder} 的 Wi-Fi 密码',{holder}),line,node('p',t('开通模型后，Agent 的 API Key 也填这份密码。')));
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
async function sessions(a,sessionId,deviceId){
 const version=pageVersion,data=await api({action:'sessions',id:a.id});
 if(version!==pageVersion)return;
 const history='accounts/sessions/'+encodeURIComponent(a.id);
 const online=(state.ap||[]).flatMap(ap=>ap.devices||[]).filter(d=>d.owner===a.id);
 function connection(s){
  return online.find(d=>d.session&&d.session===s.id&&d.id===s.device&&!s.end);
 }
 if(sessionId){
  const matches=data.sessions.filter(s=>s.id===sessionId&&s.device===deviceId&&connection(s));
  const actions=node('div','');actions.className='actions sessionActions';
  actions.append(button(t('查看连接记录'),()=>location.hash=history));
  if(matches.length===1){
   const s=matches[0],device=connection(s);
   const name=device.name||device.id,context=[device.ip,a.name].filter(Boolean).join(' · ');
   const title=[name,context].filter(Boolean).join(' · ');
   const identity=node('span',name);identity.className='sessionIdentity';
   identity.append(node('small',context));
   const facts=node('dl','');facts.className='sessionFacts';
   for(const [label,value] of [[t('频段'),s.band],[t('接入时间'),stamp(s.start)],[t('连接编号'),s.id]]){
    const field=node('div','');field.append(node('dt',label),node('dd',value));facts.append(field);
   }
   actions.append(button(t('断开这台设备'),async()=>{
    if(!await ask(t('断开「{name}」的本次连接？密码仍有效，设备可能自动重连。',{name:title}),t('断开这台设备'))||version!==pageVersion)return;
    try{await api({action:'disconnect',id:a.id,session:s.id,device:s.device})}
    catch(error){if(version===pageVersion)await loadPage();throw error}
    if(version===pageVersion)location.replace('#'+history);
   },'danger'));
   openPage({text:title,content:identity},'#'+history,facts,actions);
  }else openPage(a.name,'#'+history,node('p',t('无法核对本次连接，设备可能已离线或重连。')),actions);
  return;
 }
 const list=data.sessions.map(s=>{
  const usage=button('',()=>auditFor(a.id,s.id),'sessionUsage');
  usage.title=t('查看历次请求');
  usage.append(tokenNumber(s.used),t(' Token'));
  const device=connection(s);
  const title=device?[device.name||device.id,device.ip,s.band].filter(Boolean).join(' · '):t('终端 {id} · {band}',{id:s.device,band:s.band});
  const line=group(tag(title,s.end?t('{start} · 已断开 {end}',{start:stamp(s.start),end:stamp(s.end)}):t('{start} · 在线',{start:stamp(s.start)})),usage);
  line.classList.add('sessionRow');
  if(device)line.append(iconButton(t('查看本次连接')+' · '+title,'M5 12h14m-6-6 6 6-6 6',()=>location.hash=history+'/'+encodeURIComponent(s.id)+'/'+encodeURIComponent(s.device)));
  return line;
 });
 const intro=node('p',list.length?t('最近 100 次连接'):t('暂无个人密码接入记录'));
 if(list.length){intro.className='line sessionHeading';intro.append(tokenSwitch())}
 else intro.className='emptyState';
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
  const name=node('strong',a.name);
  if(!scoped)row.title=t('查看历次请求');
  row.append(name);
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
function auditAccount(id){return state?.accounts.find(item=>item.policy.id===id)?.policy}
function auditSubject(){
 if(session)return t('本次连接');
 if(filter)return auditAccount(filter)?.name||t('未知账号');
 return t('全部账号');
}
function auditTitle(){
 if(session)return t('{name} · 本次连接',{name:auditAccount(filter)?.name||t('未知账号')});
 if(auditMode==='account')return t('{account} · 上海时间',{account:auditAccount(filter)?.name||t('未知账号')});
 return t('上海时间');
}
function renderAuditScope(){
 if(!state)return;
 const select=$('#filter');
 select.replaceChildren(new Option(t('全部账号'),''),...state.accounts.map(({policy:a})=>new Option(a.name,a.id)));
 select.value=filter;
 select.hidden=auditMode!=='global';
 select.previousElementSibling.textContent=auditSubject();
 const date=$('#auditDate');
 const options=[new Option(t('全部日期'),'')];
 if(state.day)options.push(new Option(t('今天 · {day}',{day:state.day}),state.day));
 if(auditDate&&auditDate!==state.day)options.push(new Option(auditDate,auditDate));
 date.replaceChildren(...options);
 date.value=auditDate;
 date.hidden=auditMode==='session';
 date.previousElementSibling.textContent=auditDate||date.selectedOptions[0].label;
 for(const row of document.querySelectorAll('.usageRow'))row.setAttribute('aria-pressed',String(row.value===filter));
 $('#scope').textContent=auditTitle();
 $('#scope').setAttribute('aria-label',session?auditTitle():t('{account} · {date} · 上海时间',{account:auditSubject(),date:auditDate||t('全部日期')}));
 const actions=$('#scopeActions');
 actions.replaceChildren();
 const showClear=auditMode==='global'?(!!filter||!!auditDate):auditMode==='account'?!!auditDate:false;
 if(showClear){
  const clear=node('button',t('清除筛选'));clear.type='button';clear.className='scopeAction';clear.onclick=()=>clearAuditFilters();actions.append(clear);
 }
 if(!showClear&&auditMode==='global')return;
 const back=node('button',t('返回今日汇总'));back.type='button';back.className='scopeAction';back.onclick=()=>goToAuditSummary();actions.append(back);
}
function renderAuditView(){
 renderAuditScope();
 $('#usageHeading').textContent=session?t('账号今日合计 · 所有设备'):t('今日用量');
 $('#sessionSummary').hidden=auditMode!=='session';
 if(auditMode!=='session')$('#sessionSummaryBody').replaceChildren();
 dailyUsage();
}
function showAuditLoading(){
 billController?.abort();billController=null;
 billRequest++;
 $('#bills').replaceChildren(node('p',t('正在加载{scope}的请求…',{scope:auditSubject()})));
 $('#bills').parentElement.scrollTop=0;
 $('#more').hidden=true;$('#more').disabled=false;
 $('#billStatus').replaceChildren();
 $('#scope').setAttribute('aria-busy','true');
}
function auditErrorMessage(before){
 const p=node('p','');p.className='billMessage';
 p.append(node('span',t('暂时无法读取{scope}的请求',{scope:auditSubject()})),' · ');
 const retry=node('button',t('重试'));retry.type='button';retry.className='billRetry';
 retry.onclick=()=>{if(retry.disabled)return;bills(before)};
 p.append(retry);return p;
}
function auditDateFrom(hash){
 const raw=new URLSearchParams(hash.split('?')[1]||'').get('date')||'';
 return /^\d{4}-\d{2}-\d{2}$/.test(raw)?raw:'';
}
function auditTargetFromHash(hash){
 const [path,query='']=hash.split('?');
 const [root,action,encoded,encodedSession]=path.split('/');
 if(root!=='#audit')return null;
 const id=decodeURIComponent(encoded||'');
 const date=auditDateFrom(hash);
 if(action==='account'&&state.accounts.some(item=>item.policy.id===id)){
  const sessionId=decodeURIComponent(encodedSession||'');
  return {mode:sessionId?'session':'account',filter:id,session:sessionId,date:sessionId?'':date};
 }
 const params=new URLSearchParams(query);
 const wanted=params.get('account')||'';
 return {mode:'global',filter:state.accounts.some(item=>item.policy.id===wanted)?wanted:'',session:'',date};
}
function applyAuditTarget(target,{loading=false}={}){
 auditMode=target.mode;filter=target.filter;session=target.session;auditDate=target.date;
 renderAuditView();
 if(target.mode==='session')$('#sessionSummaryBody').replaceChildren(node('p',t('正在读取本次连接…')));
 if(loading)showAuditLoading();
}
function auditHash(){
 const params=[];
 if(auditMode==='global'){
  if(filter)params.push('account='+encodeURIComponent(filter));
  if(auditDate)params.push('date='+encodeURIComponent(auditDate));
  return '#audit'+(params.length?'?'+params.join('&'):'');
 }
 let hash='#audit/account/'+encodeURIComponent(filter);
 if(session)hash+='/'+encodeURIComponent(session);
 if(auditMode==='account'&&auditDate)params.push('date='+encodeURIComponent(auditDate));
 return hash+(params.length?'?'+params.join('&'):'');
}
function syncAuditHash(scroll=window.scrollY){
 const next=auditHash();
 if(location.hash===next)return;
 history.replaceState({...history.state,scrollY:scroll},'',location.href);
 const parent=history.state?.parent||location.hash.split('?')[0]||'#overview';
 history.pushState({parent,scrollY:scroll},'',next);
}
function revealAuditElement(element,anchor=element){
 if(!element)return;
 const top=Math.max(0,Math.min(document.documentElement.scrollHeight-innerHeight,anchor.getBoundingClientRect().top+window.scrollY-$('header').getBoundingClientRect().height-12));
 const reduce=matchMedia('(prefers-reduced-motion: reduce)').matches;
 window.scrollTo({top,behavior:reduce?'auto':'smooth'});
 element.focus({preventScroll:true});
 history.replaceState({...history.state,scrollY:top},'',location.href);
}
function revealAuditDetail(){revealAuditElement($('#scope'),$('#requestsTitle'))}
function goToAuditSummary(){revealAuditElement($('#usageHeading'))}
function clearAuditFilters(){
 if(auditMode==='global'){filter='';auditDate='';}
 else if(auditMode==='account')auditDate='';
 else return;
 const scroll=window.scrollY;
 renderAuditView();
 syncAuditHash(scroll);
 bills();
 revealAuditDetail();
}
async function changeAudit(id){
 if(auditMode==='global'&&filter===id&&!session&&!auditDate){revealAuditDetail();return}
 const scroll=window.scrollY;
 auditMode='global';filter=id;session='';auditDate='';
 renderAuditView();
 syncAuditHash(scroll);
 bills();
 revealAuditDetail();
}
const requestClientNames={codex:'Codex','claude-code':'Claude Code',opencode:'OpenCode',omp:'OMP',pi:'Pi',openclaw:'OpenClaw',magpie:'Magpie',cursor:'Cursor',crush:'Crush',continue:'Continue',aider:'Aider',goose:'Goose',qwen:'Qwen Code',hermes:'Hermes',playground:'网页试用'};
const requestEndpoints=new Set(['/v1/chat/completions','/v1/responses','/v1/messages','/playground']);
const requestVersion=/^[0-9]{1,4}(?:\.[0-9]{1,4}){0,3}(?:-(?:alpha|beta|rc|dev|preview)(?:\.?[0-9]{1,4})?)?(?:\+(?:build\.)?[0-9]{1,6})?$/;
function requestClientName(value){
 if(typeof value!=='string'||!Object.hasOwn(requestClientNames,value))return '—';
 return value==='playground'?t(requestClientNames[value]):requestClientNames[value];
}
function requestClientVersion(value){
 return typeof value==='string'&&value.length<=32&&requestVersion.test(value)?value:'—';
}
function requestEndpoint(value){
 return typeof value==='string'&&requestEndpoints.has(value)?value:'—';
}
let billRequest=0,billController=null,sessionRequest=0;
async function bills(before=0){
 const version=pageVersion;
 const requestId=++billRequest;
 billController?.abort();
 const controller=new AbortController();billController=controller;
 const scope={filter,session,date:auditDate};
 renderAuditScope();
 $('#scope').setAttribute('aria-busy','true');
 if(!before){
  $('#bills').replaceChildren(node('p',t('正在加载{scope}的请求…',{scope:auditSubject()})));
  $('#bills').parentElement.scrollTop=0;
  $('#more').hidden=true;$('#more').disabled=false;$('#billStatus').replaceChildren();
 }else{
  $('#more').disabled=true;$('#billStatus').replaceChildren(node('span',t('正在加载更多…')));
 }
 try{
  const d=await api({action:'audit',id:scope.filter,session:scope.session,day:scope.date,before},controller.signal);
  if(requestId!==billRequest||version!==pageVersion||rootTab()!=='#audit'||filter!==scope.filter||session!==scope.session||auditDate!==scope.date)return false;
  const rows=d.calls.filter(r=>(!scope.filter||r.account===scope.filter)&&(!scope.session||r.session===scope.session));
  if(!before){
   const list=$('#bills');list.replaceChildren();
   if(!$('#audit').hidden&&!matchMedia('(prefers-reduced-motion: reduce)').matches){
    const style=getComputedStyle(list);
    list.animate([{opacity:.55},{opacity:1}],{duration:parseFloat(style.getPropertyValue('--duration-moderate-02')),easing:style.getPropertyValue('--ease-productive').trim()});
   }
  }
  if(!before&&rows.length){
   const head=node('div','');head.className='requestHead';
   for(const label of [t('账号'),t('时间'),t('客户端'),t('模型 ID'),'Token',t('结果')])head.append(node('span',label));
   $('#bills').append(head);
  }
  for(const r of rows){
   const a=state.accounts.find(x=>x.policy.id===r.account)?.policy;
   const pending=r.status==='pending';
   const row=node('details','');row.className='item request';
   const summary=node('summary','');
   const cell=(cls,child)=>{
    const c=node('span','');c.className='requestCell '+cls;c.append(child);return c;
   };
   const client=requestClientName(r.client);
   const meta=node('dl','');meta.className='requestMeta';
   const fields=[[t('设备'),(r.device||'').slice(0,6).toUpperCase()],[t('会话'),r.session||'—'],[t('请求 ID'),r.id]];
   if(!pending)fields.push([t('状态码'),'HTTP '+r.code]);
   const clientVersion=client==='—'||r.client==='playground'?'—':requestClientVersion(r.clientVersion);
   const endpoint=requestEndpoint(r.endpoint);
   if(client!=='—')fields.push([t('客户端'),client]);
   if(clientVersion!=='—')fields.push([t('版本'),clientVersion]);
   if(endpoint!=='—')fields.push([t('接口'),endpoint]);
   for(const [label,value] of fields){
    const item=node('div',''),term=node('dt',label),detail=node('dd',''),code=node('code',value);
    detail.append(code);item.append(term,detail);meta.append(item);
   }
   const expand=node('span','');expand.className='requestExpand';expand.setAttribute('aria-hidden','true');summary.title=t('详情');
   const success=r.code>=200&&r.code<300;
   const result=pending?t('预留'):success?t('成功'):'HTTP '+r.code;
   row.dataset.result=pending?'pending':success?'success':'error';
   const model=cell('requestModel','');
   const inlineClient=node('span',client==='—'?'':client+' · ');inlineClient.className='requestClientInline';
   model.append(inlineClient,publicModel(r.model));
   summary.append(
    cell('requestAccount',node('strong',a?.name||t('未知账号'))),
    cell('requestTime',stamp(r.at)),
    cell('requestClient',client),
    model,
    cell('requestTokens',tokenNumber(pending?r.held:r.used)),
    cell('requestResult',result),expand
   );
   row.append(summary,meta);
   $('#bills').append(row);
  }
  if(!before&&!rows.length)$('#bills').append(node('p',scope.session||scope.filter?t('当前筛选范围内没有模型请求。'):!state.accounts.length?t('请先新建 Wi-Fi 账号并授权模型。'):t('用个人密码连接 Wi-Fi 后，在 Agent 发送一条消息，再刷新查看用量。')));
  const more=$('#more'),cursor=rows.at(-1)?.row;
  more.hidden=rows.length<100;more.disabled=false;
  more.onclick=()=>{if(more.disabled||cursor==null)return;bills(cursor)};
  $('#billStatus').replaceChildren();$('#scope').removeAttribute('aria-busy');
  return true;
 }catch(error){
  if(requestId!==billRequest||version!==pageVersion||rootTab()!=='#audit'||controller.signal.aborted||filter!==scope.filter||session!==scope.session||auditDate!==scope.date)return false;
  const message=auditErrorMessage(before);
  if(!before){$('#bills').replaceChildren(message);$('#more').hidden=true;$('#billStatus').replaceChildren();}
  else{$('#more').hidden=true;$('#billStatus').replaceChildren(message);}
  $('#more').disabled=false;$('#scope').removeAttribute('aria-busy');
  return false;
 }
}
async function loadSessionSummary(accountId,sessionId){
 const version=pageVersion,requestId=++sessionRequest;
 const body=$('#sessionSummaryBody');
 body.replaceChildren(node('p',t('正在读取本次连接…')));
 try{
  const data=await api({action:'sessions',id:accountId});
  if(version!==pageVersion||requestId!==sessionRequest||rootTab()!=='#audit'||session!==sessionId||filter!==accountId)return;
  const found=data.sessions.find(item=>item.id===sessionId);
  if(!found)throw Error();
  const range=found.end?t('{start} · 已断开 {end}',{start:stamp(found.start),end:stamp(found.end)}):t('{start} · 在线',{start:stamp(found.start)});
  const device=t('终端 {id} · {band}',{id:(found.device||'').slice(0,6).toUpperCase(),band:found.band||''});
  const total=node('span','');total.className='sessionTotal';total.append(tokenNumber(found.used),t(' Token'));
  body.replaceChildren(group(tag(range,device),total));
 }catch{
  if(version!==pageVersion||requestId!==sessionRequest||rootTab()!=='#audit'||session!==sessionId||filter!==accountId)return;
  const p=node('p','');p.className='billMessage';
  p.append(node('span',t('暂时无法读取本次连接信息')),' · ');
  const retry=node('button',t('重试'));retry.type='button';retry.className='billRetry';
  retry.onclick=()=>{if(retry.disabled)return;loadSessionSummary(accountId,sessionId)};
  p.append(retry);
  body.replaceChildren(p);
 }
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
 const names=new Map(configured.map(id=>{
  const name=state.catalog[id].name;
  return [id,state.presets?.includes(id)?t(name):name];
 }));
 function providerStatus(){
  if(configured.some(id=>state.providerEnabled?.[id]==null))return t('状态未知');
  return t('{enabled} / {total} 家已启用',{enabled:configured.filter(id=>state.providerEnabled[id]).length,total:configured.length});
 }
 const totals=node('div','');totals.className='supplierTotals';
 const statusText=node('strong',providerStatus());
 totals.append(statusText,node('span',t('{count} 个模型',{count:state.models.length})),button(t('管理账号授权'),()=>location.hash='accounts'));
 const rows=Object.entries(state.providers).map(([id,models])=>{
  const p=state.catalog[id],pool=state.keyPools?.[id],displayName=names.get(id);
  const duplicates=configured.filter(other=>other!==id&&names.get(other)===displayName);
  const identifier=duplicates.some(other=>state.catalog[other].url===p.url)?id:duplicates.length?p.url:'';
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
  name.append(node('strong',displayName));
  if(identifier)name.append(node('small',identifier));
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
  toggle.setAttribute('role','switch');
  const switchHint=node('small','');
  function reflect(){
   const on=state.providerEnabled?.[id];
   toggle.disabled=on==null||!pool;
   toggle.setAttribute('aria-checked',String(!!on));
   toggle.title=on==null?t('无法读取供应商状态'):on?t('暂停此供应商的调用，保留授权（所有账号）'):t('恢复此供应商的调用（所有已授权账号）');
   toggle.setAttribute('aria-label',[displayName,identifier,toggle.title].filter(Boolean).join(' · '));
   switchHint.textContent=on==null?toggle.title:on?t('关闭后所有账号暂停调用，授权保留。'):t('所有账号已暂停调用，授权保留。');
   row.classList.toggle('paused',on===false);
   statusText.textContent=providerStatus();
  }
  reflect();
  const chevron=node('span','');chevron.className='chevron';chevron.setAttribute('aria-hidden','true');expand.append(chevron);
  const header=node('div','');header.className='supplierHead';header.append(expand,toggle);
  const meta=node('div','');meta.className='line';
  const settings='providers/edit/'+encodeURIComponent(id);
  meta.append(tag(protocols[p.protocol],p.url),iconButton(t('设置')+' · '+displayName,settingsGlyph,()=>location.hash=settings));
  details.append(meta,switchHint,node('strong',t('已选模型')),models.length?modelChips(models):node('p',t('未选择模型')));
  if(pool){
   const masks=node('div','');masks.className='supplierKeys';
   const heading=node('strong',t('API 密钥'));
   let active=0;
   for(const [index,key] of pool.rows.entries()){
    if(!key.off)active++;
    const line=node('div','');line.className='supplierKey';
    const status=node('span',key.off?t('已停用'):index?t('备用'):t('首选'));
    status.className=key.off?'off':index?'standby':'preferred';
    const mask=key.mask.replace(/•+/,'••••');
    const copy=keyCopyButton(mask,async()=>{
     const version=pageVersion;
     const result=await api({action:'reveal-provider',provider:{id,ref:key.ref}});
     if(version===pageVersion&&!fold.inert)return result.key;
    });
    copy.disabled=!direct&&!demoMode;
    const replace=iconButton(t('更换密钥 {mask}',{mask}),editGlyph,()=>{
     replacementTarget={id,ref:key.ref};location.hash=settings;
    });
    line.append(status,node('code',mask),replace,copy);masks.append(line);
   }
   heading.append(node('small',t('已启用 {active} / {total}',{active,total:pool.rows.length})));
   details.append(heading,masks);
  }
  if(id===focusId){
   fold.inert=false;expand.setAttribute('aria-expanded','true');
   requestAnimationFrame(()=>row.scrollIntoView({block:'nearest'}));
  }
  row.append(header,fold);return row;
 });
 $('#upstreams').replaceChildren(...(rows.length?[totals,...rows]:[]));
 $('#providerEmpty').hidden=rows.length>0;
 $('#providerBar').hidden=!rows.length;$(rows.length?'#providerBar':'#firstProvider').append($('#addProvider'));
}
async function saveProvider(provider,display,onConfirm){
 const version=pageVersion;
 if(provider.previous){
  const prefix=provider.id+'/',selected=new Set(provider.remove?[]:provider.models);
  const revocations=Object.create(null),lines=[];
  for(const {policy:a} of state.accounts){
   const grants=a.models||[];
   const routes=grants.filter(route=>route.startsWith(prefix)&&!selected.has(route.slice(prefix.length)));
   if(!routes.length)continue;
   revocations[a.id]={revision:a.revision,routes};
   lines.push('\n'+a.name);
   for(const route of routes){
    const model=route.slice(prefix.length);
    const others=grants.filter(r=>!r.startsWith(prefix)&&r.slice(r.indexOf('/')+1)===model);
    lines.push(route+' · '+(others.length?t('仍有同名模型授权：{routes}',{routes:others.join(', ')}):t('无其他同名模型授权')));
   }
  }
  const count=Object.keys(revocations).length;
  if(count||provider.remove){
   const title=provider.remove?t('确认移除 {name} 和该供应商的密钥？',{name:display}):t('将撤销以下账号的模型授权');
   const label=!count?t('移除供应商'):provider.remove?t('移除并撤销 {count} 个账号的相关授权',{count}):t('保存并撤销 {count} 个账号的相关授权',{count});
   if(count)lines.push('\n'+t('如需临时停用，请返回供应商列表关闭开关。所有账号的调用将暂停，授权保留。'));
   if(!await ask([title,...lines].join('\n'),label)||version!==pageVersion)return;
   onConfirm?.();
   provider.revocations=revocations;
  }
 }
 const result=await api({action:'providers',provider});
 if(version===pageVersion){savedSupplier=provider.remove?'':provider.id||result.id;if(modal.open)modal.close();location.hash='providers'}

}
function chooseProvider(selectedId){
 if(selectedId==='custom')return providerForm();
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
 const tools=node('div','');tools.className='vendorTools';tools.append(search,button(t('自定义供应商'),()=>{location.hash='providers/add/custom'}));
 openPage(t('添加供应商'),'#providers',tools,grid,empty);
}
function optionsRow(label,items,current,change,allow){
 const row=node('div','');row.className='choices';row.setAttribute('role','group');row.setAttribute('aria-label',label);
 const select=id=>{
  for(const b of row.children)b.setAttribute('aria-pressed',String(b.value===id));
  row.style.setProperty('--position',items.findIndex(([key])=>key===id));
 };
 row.style.setProperty('--count',items.length);
 for(const [id,name] of items){const b=button(name,async()=>{if(allow&&!await allow(id))return;select(id);return change(id)});b.value=id;row.append(b)}
 select(current);return row;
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
function providerForm(id='',variants=[],previousVariant){
 $('#notice').textContent='';
 const p=state.catalog[id],previous=state.providers[id],fields=[],pool=state.keyPools?.[id];
 const name=node('input',''),url=node('input',''),input=node('input','');
 let rows=(pool?.rows||[]).map(k=>({...k,excluded:new Set((k.skip||[]).map(i=>k.offered[i]))}));
 let expanded=false,editing=null,pending=null,scope=null,preview='',protocol='chat',dirty=false;
 const chosen=new Set(previous),limit=state.maxProviderModels;
 const original=new Set(previous),initial=new Map(rows.map((row,i)=>[row,{off:row.off,excluded:new Set(row.excluded),index:i}]));
 const changes=node('p',''),failure=node('p','');changes.className='providerChanges';failure.className='providerError';failure.setAttribute('role','alert');
 const invalid=row=>!row.off&&row.offered?.length&&row.excluded.size===row.offered.length;
 const keyName=row=>t('密钥尾号 {suffix}',{suffix:row.mask.split('•').pop().slice(-4)});
 const keyError=row=>keyName(row)+' · '+t('此密钥至少保留 1 个模型，或将它停用');
 const panel=node('div',''),summary=node('strong',''),keyList=node('div',''),entry=node('div','');
 panel.className='storedKey';keyList.className='keyList';entry.className='keyEntry';
 input.type=$('#login input').type;input.autocomplete='off';input.maxLength=1024;input.setAttribute('aria-label',t('供应商 API Key'));
 const finish=button(t('添加'),()=>commit()),cancel=button(t('取消'),()=>{editKey(null);renderKeys()});
 const hint=node('p','');hint.className='keyHint';hint.setAttribute('role','status');
 if(previous)hint.textContent=t('至少保留一把启用的密钥。更改在保存后生效。');
 const more=button('',()=>{expanded=!expanded;renderKeys()},'keyMore');
 const add=iconButton(t('添加密钥'),addGlyph,()=>{editKey(null);entry.hidden=false;add.hidden=true;input.focus()});
 add.classList.add('addKey');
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
  if(showing){showing.field.textContent=showing.mask;showing.control.textContent=t('显示 30 秒');showing.control.setAttribute('aria-pressed','false');showing=null}
 }
 async function readKey(row){
  hide();const ctrl=new AbortController();viewRequest=ctrl;
  try{
   const value=row.key||(await api({action:'reveal-provider',provider:{id,ref:row.ref}},ctrl.signal)).key;
   if(!ctrl.signal.aborted&&panel.isConnected&&!detail.inert&&!document.hidden)return value;
  }catch{if(!ctrl.signal.aborted)row.receipt.textContent=t('无法读取密钥，请重试。')}
 }
 function editKey(row){
  hide();editing=row;input.value='';entry.hidden=!row&&!!rows.length;add.hidden=!entry.hidden;
  input.placeholder=row?t('粘贴新密钥以替换 {mask}',{mask:row.mask}):t('粘贴 API Key，可一次粘贴多行');finish.textContent=row?t('替换'):t('添加');cancel.hidden=!rows.length;
  input.setAttribute('aria-label',row?t('替换密钥 {mask}',{mask:row.mask}):t('供应商 API Key'));
  if(row){input.focus();input.scrollIntoView({block:'nearest'})}
 }
 function commit(values){
  checkTarget();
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
  if(rows.length)hint.textContent=ready()?t('密钥变更尚未保存。点击「保存供应商全部更改」后生效。'):t('密钥变更尚未保存。请拉取模型，选择后保存。');
 }
 function renderKeys(){
  hide();keyList.replaceChildren();keyList.hidden=!rows.length;
  const active=rows.filter(r=>!r.off).length;
  if(!rows.length)hint.textContent=t('添加密钥后，拉取并选择模型，再保存更改。');
  summary.textContent=rows.length?t('API Key · {count} 把，{active} 把启用',{count:rows.length,active}):t('供应商 API Key');
  more.hidden=rows.length<=5;more.textContent=expanded?t('收起'):t('展开全部 {count} 把密钥',{count:rows.length});more.setAttribute('aria-expanded',String(expanded));
  for(const [index,row] of rows.entries()){
   if(!expanded&&index===5)break;
   const line=node('div','');line.className='keyRow'+(row.off?' off':'');
   const mask=node('span',row.mask);mask.className='keyMask';
   const receipt=node('span','');receipt.setAttribute('role','status');row.receipt=receipt;
   const reveal=button(t('显示 30 秒'),async()=>{
    if(showing?.field===mask){hide();return}
    receipt.textContent='';const value=await readKey(row);if(!value||!mask.isConnected)return;
    mask.textContent=value;reveal.textContent=t('立即隐藏');reveal.setAttribute('aria-pressed','true');showing={field:mask,mask:row.mask,control:reveal};hideTimer=setTimeout(hide,30000);
   },'keyReveal');
   reveal.setAttribute('aria-pressed','false');
   const copy=keyCopyButton(row.mask,()=>readKey(row),receipt);
   reveal.disabled=copy.disabled=!direct&&!demoMode&&!row.key;
   const edit=iconButton(t('更换密钥 {mask}',{mask:row.mask}),editGlyph,()=>editKey(row));
   const info=button('',()=>showScope(row),'keyCount');
   row.error=node('span','');row.error.className='providerError';row.error.id='key-error-'+index;
   info.setAttribute('aria-describedby',row.error.id);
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
   line.setAttribute('role','group');line.setAttribute('aria-label',keyName(row));
   line.append(label,prefer,info,toggle,remove,reveal,edit,copy,receipt,row.error);keyList.append(line);
  }
 }
 let base='',draftProtocol=protocol;
 const targetPrompt=group(),targetText=node('span','');targetText.setAttribute('role','alert');targetPrompt.hidden=true;
 function targetChanged(){return !p&&(rows.length||input.value||pending||preview)&&(url.value.trim()!==base||draftProtocol!==protocol)}
 function stageTarget(){
  if(!targetChanged()){base=url.value.trim();protocol=draftProtocol;targetPrompt.hidden=true}
  else{
   hide();targetPrompt.hidden=false;targetText.textContent=t('将清除 {count} 把草稿密钥、未添加的输入和拉取结果。',{count:rows.length});
  }
  panel.inert=!targetPrompt.hidden;renderModels();
 }
 function checkTarget(){
  if(!targetChanged()){base=url.value.trim();protocol=draftProtocol;return}
  stageTarget();url.focus();throw Error(targetText.textContent);
 }
 if(p){
   if(variants.length>1){
   const tabs=optionsRow(t('地区或套餐'),variants.map(key=>[key,t(state.catalog[key].variant)+(state.providers[key]?t(' · 已添加'):'')]),id,key=>{
    const hash='#providers/add/'+encodeURIComponent(key);
    if(location.hash===hash)return;
    history.replaceState(history.state,'',hash);
    providerForm(key,variants,id);
    editor.querySelector('.choices [aria-pressed=true]')?.focus({preventScroll:true});
   },async key=>{
    if(key===id)return false;
    if(!dirty&&!input.value&&!preview&&!pending)return true;
    hide();
    return await ask(t('切换地区或套餐将丢弃未保存的密钥、模型选择和拉取结果。'),t('放弃草稿并切换'))&&tabs.isConnected;
   });
   if(previousVariant)tabs.style.setProperty('--previous-position',variants.indexOf(previousVariant));
   fields.push(tabs);
  }
  const endpoint=node('div','');endpoint.className='endpoint';endpoint.append(node('small',protocols[p.protocol]),node('code',p.url));fields.push(endpoint);
 }else{
  name.maxLength=48;name.placeholder=t('供应商名称');url.type='url';url.placeholder='https://api.example.com/v1';url.maxLength=400;
  const setProtocol=v=>{
   draftProtocol=v;url.placeholder=v==='chat'?'https://api.example.com/v1':'https://api.example.com';stageTarget();
  };
  const picker=()=>optionsRow(t('上游协议'),[['chat','OpenAI Chat'],['anthropic','Anthropic']],protocol,setProtocol);
  let protocolPicker=picker();targetPrompt.classList.add('targetPrompt');
  targetPrompt.append(targetText,button(t('保留原地址'),()=>{
   url.value=base;const restored=picker();protocolPicker.replaceWith(restored);protocolPicker=restored;
   setProtocol(protocol);url.focus();
  }),button(t('更换并清除'),()=>{reset(true);stageTarget();input.focus()},'danger'));
  fields.push(field(t('名称'),name),protocolPicker,field('Base URL',url),targetPrompt,node('small',t('公网使用 HTTPS 域名。可信内网可填固定地址，如 http://192.168.8.20:11434/v1。')));
 }
 function form(){
  checkTarget();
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
 const back=button(t('返回供应商模型'),()=>showScope(null),'scopeBack');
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
  row.error.textContent=invalid(row)?keyError(row):'';
  row.info.setAttribute('aria-invalid',String(!!invalid(row)));
  row.info.textContent=preview&&!row.off&&row.preview!==preview||!total?row.failed?t('拉取失败'):row.off?t('已停用'):t('待拉取'):t('编辑可用模型（{count}）',{count:n});
  row.info.disabled=!total||!!pending||!!(preview&&!row.off&&row.preview!==preview);row.info.classList.toggle('failed',!!row.failed);
  row.info.setAttribute('aria-pressed',String(row===scope));
 }
 function resetFilters(){
  search.value='';category.value='';onlySelected=false;list.scrollTop=0;
 }
 function showScope(row){
  hide();scope=row;list.scrollTop=0;
  renderModels();title.focus({preventScroll:true});header.scrollIntoView({block:'center'});
 }
 function coverage(){
  const counts=new Map();
  for(const r of rows)if(!r.off)for(const m of r.offered||[]){
   if(!r.excluded.has(m))counts.set(m,(counts.get(m)||0)+1);
  }
  return counts;
 }
 title.tabIndex=-1;title.setAttribute('aria-live','polite');
 const save=button(t('保存供应商全部更改'),async()=>{
  failure.textContent='';hide();
  try{
   const change=form();
   if(!ready())throw Error(t('请先拉取所有启用密钥的模型。'));
   const bad=rows.find(invalid);
   if(bad){
    expanded=true;renderKeys();resetFilters();showScope(bad);
    failure.textContent=keyError(bad);bad.info.focus({preventScroll:true});bad.info.closest('.keyRow').scrollIntoView({block:'center'});return;
   }
   const models=[...chosen].filter(m=>coverageNow.has(m));
   if(!previous&&!models.length)throw Error(t('请至少选择一个模型。'));
   await saveProvider({...change,previous,models,preview});
   if(savedSupplier){
    const next=node('a',t('为账号分配模型'));next.href='#accounts';
    $('#notice').replaceChildren(t('供应商已保存，未自动授权。')+' ',next);
   }
  }catch(e){failure.textContent=e.message;failure.scrollIntoView({block:'nearest'})}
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
  selectVisible.textContent=(query||onlySelected?(clear?t('取消选择结果'):t('全选结果')):category.value?(clear?t('取消本组全选'):t('全选本组')):(clear?t('取消全选'):t('全选')))+' ('+shown.length+')';
  title.textContent=t('{name} · 已选 {count} / {total}',{name:scope?keyName(scope)+' · '+t('可提供的模型'):t('提供给账号授权的模型'),count,total:all.length});
  const changed=rows.filter((row,i)=>{
   const old=initial.get(row);
   return !old||old.off!==row.off||(i===0)!==(old.index===0)||old.excluded.size!==row.excluded.size||[...row.excluded].some(m=>!old.excluded.has(m));
  });
  for(const row of initial.keys())if(!rows.includes(row))changed.push(row);
  const enabled=m=>chosen.has(m)&&(!known||coverageNow.has(m));
  dirty=changed.length>0||chosen.size!==original.size||[...chosen].some(model=>!original.has(model));
  changes.textContent=t('变更密钥 {keys} 把 · 可授权模型 +{added} / −{removed}',{keys:changed.length,added:[...chosen].filter(m=>enabled(m)&&!original.has(m)).length,removed:[...original].filter(m=>!enabled(m)).length})+(changed.length?' · '+changed.map(keyName).join(', '):'');
  const bad=rows.find(invalid);failure.textContent=bad?keyError(bad):'';
  list.setAttribute('aria-label',scope?t('密钥模型'):t('供应商模型'));
  back.hidden=!scope;pull.hidden=!!scope;
  pull.disabled=!!pending||!targetPrompt.hidden;
  save.disabled=pull.disabled||!known||(!previous&&!bad&&![...chosen].some(model=>coverageNow.has(model)));
  pull.textContent=pending?t('拉取中…'):known?t('刷新模型'):t('拉取模型');
  list.hidden=tools.hidden=!all.length;
 }
 function reset(clearKey){
  pending?.abort();pending=null;scope=null;status.textContent='';$('#warning').textContent='';$('#alert').hidden=true;
  if(clearKey){preview='';rows=[];editKey(null);renderKeys();chosen.clear()}
  resetFilters();renderModels();
 }
 url.oninput=stageTarget;
 search.oninput=category.onchange=()=>{list.scrollTop=0;renderModels()};
 pull.onclick=()=>act(async()=>{
  if(pending)return;
  const change=form();hide();status.textContent='';
  const request=new AbortController();pending=request;renderModels();
  try{
   const result=await api({action:'fetch-models',provider:change},request.signal);
   if(pending!==request||!pull.isConnected||detail.inert)return;
   rows.forEach((r,i)=>r.failed=result.counts[i]===-1);
   const failed=rows.filter(r=>r.failed).length;
   if(failed||!result.preview){status.textContent=t('{failed} 把密钥拉取失败，已保留原选择。请重试或停用失败的密钥。',{failed});return}
   preview=result.preview;
   rows.forEach((r,i)=>{
    if(r.off)return;
    r.preview=preview;r.offered=result.offers[i];r.excluded=new Set(r.offered.filter(m=>r.excluded.has(m)));
   });
   for(const m of chosen)if(!result.models.includes(m))chosen.delete(m);
   hint.textContent=t('已拉取 {count} 个模型。选择后保存更改。',{count:result.models.length});
   resetFilters();
  }catch(e){if(pending===request&&pull.isConnected&&!detail.inert)status.textContent=e.message}
  finally{if(pending===request){pending=null;renderModels()}}
 });
 editKey(null);renderKeys();header.append(pull);fields.push(panel,header,status,tools,list);
 const actions=group();actions.classList.add('vendorActions');
 const display=state.presets?.includes(id)?t(p.family||p.name):p?.name;
 if(previous)actions.append(button(t('移除供应商'),async()=>{
  failure.textContent='';hide();
  try{await saveProvider({id,previous,revision:pool?.revision,remove:true},display,()=>pending?.abort())}
  catch(e){failure.textContent=e.message;failure.scrollIntoView({block:'nearest'})}
 },'danger'));
 fields.push(changes);actions.prepend(failure);actions.append(save);renderModels();
 openPage(p?display:t('自定义供应商'),p?(variants.length?'#providers/add':'#providers'):'#providers/add',...fields,actions);
 if(p){
  $('#detail .backLink').after(brandIcon(id,display));
  if(replacementTarget?.id===id){
   const target=rows.find(row=>row.ref===replacementTarget.ref);
   replacementTarget=null;
   if(target)requestAnimationFrame(()=>{if(panel.isConnected&&!detail.inert)editKey(target)});
  }
 }
 hideProviderKey=()=>{hide();pending?.abort()};
}
$('#addProvider').onclick=()=>location.hash='providers/add';
$('#create').onclick=()=>location.hash='accounts/new';
$('#filter').onchange=event=>{
 if(auditMode!=='global')return;
 const value=event.target.value;
 if(value===filter)return;
 const scroll=window.scrollY;
 filter=value;
 renderAuditView();
 syncAuditHash(scroll);
 bills();
};
$('#auditDate').onchange=event=>{
 const value=event.target.value;
 if(value===auditDate||auditMode==='session')return;
 const scroll=window.scrollY;
 auditDate=value;
 renderAuditView();
 syncAuditHash(scroll);
 bills();
};
const uplinkPage=createUplinkPage();
const links=[...document.querySelectorAll('nav a')];
function managementOrigin(){
 const parent=history.state?.parent||'';
 const link=links.find(a=>parent===a.hash||parent.startsWith(a.hash+'/'));
 return link?{link,hash:parent}:{link:links[0],hash:'#overview'};
}
function setupAntennas(){
 const shadows=document.querySelectorAll('.hero .antennaShadow');
 document.querySelectorAll('.hero .pivot').forEach((pivot,index)=>{
  const shadow=shadows[index];
  const target=document.createElementNS('http://www.w3.org/2000/svg','rect');
  for(const [name,value] of Object.entries({class:'antennaTarget',x:-24,y:-10,width:48,height:144,rx:8}))target.setAttribute(name,value);
  pivot.append(target);
  pivot.setAttribute('role','button');
  pivot.setAttribute('tabindex','0');
  pivot.setAttribute('aria-label',t('天线 {number} 展开',{number:index+1}));
  pivot.setAttribute('aria-pressed','true');
  function toggle(){
   const opening=pivot.getAttribute('aria-pressed')==='false';
   pivot.setAttribute('aria-pressed',String(opening));
   shadow.classList.toggle('folded',!opening);
   for(const part of [pivot,shadow]){
    for(const motion of part.getAnimations()){
     const {delay,duration}=motion.effect.getTiming();
     const elapsed=Math.max(0,motion.currentTime-delay);
     motion.effect.updateTiming({delay:0});
     motion.currentTime=elapsed;
     motion.playbackRate=(opening?1:-1)*duration/600;
     if(opening?elapsed<duration:elapsed>0)motion.play();
     else motion.pause();
    }
   }
  }
  pivot.addEventListener('click',toggle);
  pivot.addEventListener('keydown',event=>{
   if(event.key!=='Enter'&&event.key!==' ')return;
   event.preventDefault();
   if(!event.repeat)toggle();
  });
 });
}
function selectSection(active){
 const previous=links.find(link=>link.getAttribute('aria-current')==='true');
 if(previous===active)return;
 const direction=previous?Math.sign(links.indexOf(active)-links.indexOf(previous)):0;
 const horizontal=matchMedia('(max-width:1000px)').matches;
 active.style.setProperty(horizontal?'--nav-x':'--nav-y',(direction*8)+'px');
 active.style.setProperty(horizontal?'--nav-y':'--nav-x','0px');
 for(const link of links)link.setAttribute('aria-current',String(link===active));
}
async function loadPage(){
 const tab=location.hash,version=pageVersion;
 const [path]=tab.split('?');
 const [root,action,encoded]=path.split('/'),id=decodeURIComponent(encoded||'');
 if(root==='#uplinks')return uplinkPage.load(action,id);
 if(root==='#management'&&(direct||demoMode))return managementPanel();
 const data=await api();if(version!==pageVersion||tab!==location.hash)return;state=data;
 if(root==='#accounts'){
  showAccounts();
  const record=state.accounts.find(item=>item.policy.id===id),account=record?.policy;
  if(action==='new')edit();
  if(account&&action==='edit')edit(account);
  if(account&&action==='sessions')await sessions(account,...tab.split('/').slice(3,5).map(value=>decodeURIComponent(value)));
  if(account&&action==='models')accountModels(record);
 }else if(root==='#providers'){
  providers();
  if(action==='add')chooseProvider(id);
  if(action==='edit'&&Object.hasOwn(state.providers,id))providerForm(id);
 }else if(root==='#audit'){
  const target=auditTargetFromHash(tab);
  applyAuditTarget(target);
  const account=target.filter?state.accounts.find(item=>item.policy.id===target.filter)?.policy:null;
  const heading=$('#audit h1'),drillDown=target.mode!=='global'&&!!account;
  heading.textContent=drillDown?(target.mode==='session'?t('{name} · 本次连接',{name:account.name}):t('{name} · 用量',{name:account.name})):t('模型用量');
  $('#auditTitleBar').hidden=!drillDown;
  if(drillDown)heading.prepend(backLink(target.session?'#accounts/sessions/'+encodeURIComponent(account.id):'#accounts'));
  if(target.mode==='session')await Promise.all([bills(),loadSessionSummary(account.id,target.session)]);
  else await bills();
 }
}
async function navigate(restoreY){
 clearTimeout(timer);clearInterval(accountTimer);confirmation.close('cancel');modal.close();clearSensitive();$('#alert').hidden=true;
 detail.inert=true;
 for(const input of editor.querySelectorAll('input[type=password]'))input.value='';
 const tab=location.hash,version=++pageVersion;
 if(replacementTarget&&tab!=='#providers/edit/'+encodeURIComponent(replacementTarget.id))replacementTarget=null;
 const mgmt=rootTab()==='#management'&&(direct||demoMode);
 const active=mgmt?managementOrigin().link:(links.find(a=>a.hash===rootTab())||links[0]);
 selectSection(active);
 if(!mgmt&&active.hash==='#devices')selected=bandIndex(tab);
 if(active.hash!=='#audit'){session='';filter='';auditDate='';auditMode='global'}
 const live=!mgmt&&(active.hash==='#devices'||active.hash==='#overview');
 if(!live){
  const current=$('main > div:not([hidden])');
  if(current)current.inert=true;
  if(active.hash==='#audit'&&!$('#audit').hidden&&state){
   const target=auditTargetFromHash(tab);
   if(target)applyAuditTarget(target,{loading:true});
  }
  try{await loadPage()}catch(e){
   if(version!==pageVersion||tab!==location.hash)return;
   $('#alert').textContent=e.message;$('#alert').hidden=false;
  }
  if(version!==pageVersion||tab!==location.hash)return;
 }
 if(active.hash==='#overview'&&$('#overview').hidden){
  for(const pivot of document.querySelectorAll('.hero .pivot'))pivot.setAttribute('aria-pressed','true');
  for(const shadow of document.querySelectorAll('.hero .antennaShadow'))shadow.classList.remove('folded');
 }
 for(const a of links)$(a.hash).hidden=a!==active;
 if(detail.inert){editor.replaceChildren();detail.hidden=true;detail.inert=false}
 $(active.hash).inert=false;
 if(active.hash==='#devices'&&snapshot)render();
 if(detail.hidden)document.title=active.title+' · Raytone Edge Router';window.scrollTo(0,typeof restoreY==='number'?restoreY:0);
 if(live)refresh();
 if(live&&active.hash==='#overview')loadManagementStatus(version);
 if(active.hash==='#accounts')accountTimer=setInterval(()=>{if(!document.hidden&&!modal.open&&detail.hidden)act(loadPage)},5000);
}
async function managementPanel(change){
 const version=pageVersion;
 const options=change?{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(change)}:{};
 const res=change?await request('/api/management',options):await readRelay('/api/management');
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
 toggle.setAttribute('role','switch');toggle.setAttribute('aria-label',t('启用管理员热点'));
 toggle.setAttribute('aria-checked',String(enabled));
 const identity=tag(ssid,enabled?(active?t('2.4 GHz · 已开启'):t('已启用，等待热点就绪')):t('已关闭'));
 identity.dataset.status=enabled?(active?'active':'pending'):'off';
 panel.append(group(identity,toggle));
 for(const [label,url] of [[t('管理员热点'),'http://192.168.9.1:18882/'],['LAN 5','http://192.168.8.1:18882/']]){
  const card=tag(label,url);
  card.className='adminAddress';
  card.append(copyButton(t('复制')+' · '+label+' · '+url,card.querySelector('small')));
  panel.append(card);
 }
 const origin=managementOrigin();
 openPage(t('管理员热点'),origin.hash,panel);
}
function start(){
 setupAntennas();
 $('#preview').hidden=direct;
 if(demoMode)$('#overview').append(button(t('恢复初始示例数据'),async()=>{
  if(!await ask(t('恢复所有示例数据？本次演示中的修改将被清除。')))return;
  const result=await request('/api/reset',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'});
  if(!result.ok)throw Error(t('重置失败，请稍后重试。'));
  history.replaceState(null,'',rootTab());location.reload();
 },'resetDemo'));
 const canManage=direct||demoMode;
 $('#login').hidden=true;$('main').hidden=false;$('#logout').hidden=!direct;$('#management').hidden=!canManage;$('#adminHotspotLink').hidden=!canManage;
 window.addEventListener('hashchange',event=>{
  const restoreY=history.state?.scrollY;
  const previousHash=new URL(event.oldURL).hash;
  if(!history.state)history.replaceState({parent:previousHash||'#overview'},'',location.href);
  const bandRoutes=Array.from(cards,(card,index)=>bandHash(index));
  if(!$('#devices').hidden&&detail.hidden&&bandRoutes.includes(previousHash)&&bandRoutes.includes(location.hash)){
   selected=bandIndex();
   render();
   return;
  }
  navigate(restoreY);
 });navigate();
}
 $('#logout').onclick=async()=>{
  try{await request('/api/logout',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'})}
  finally{sessionStorage.removeItem('edgeSession');sessionStorage.setItem('edgeLoginNotice','logout');location.reload()}
 };
 if(direct&&!auth){
  $('#login').hidden=false;document.title=t('管理员登录')+' · Raytone Edge Router';
  const notice=sessionStorage.getItem('edgeLoginNotice');sessionStorage.removeItem('edgeLoginNotice');
  if(notice==='expired')$('#login p[role=alert]').textContent=t('管理会话已失效，请重新登录。');
  else if(notice==='logout')$('#login p[role=alert]').textContent=t('已退出登录。');
  $('#login form').onsubmit=async e=>{
 e.preventDefault();const input=$('#login input'),btn=$('#login button'),msg=$('#login p[role=alert]');btn.disabled=true;msg.textContent='';
 try{
  const body=JSON.stringify({pass:input.value});input.value='';
  const r=await fetch('/api/login',{method:'POST',headers:{'X-Edge-Console':'1','Content-Type':'application/json'},body});
  if(!r.ok){msg.textContent=r.status===429?t('请稍后再试。'):r.status===401?t('管理员密码校验失败。'):t('请连接管理 Wi-Fi 或 LAN 5。');return}
  auth=(await r.json()).session;sessionStorage.setItem('edgeSession',auth);start();
 }catch{msg.textContent=t('登录失败，请检查连接。')}finally{btn.disabled=false}
 };
}else start();
