'use strict';

// The administrator console is the only caller of this API.
function createUplinkPage(){
 const pane=$('#uplinks'),add=$('#addUplink'),list=$('#relays'),auto=$('#relayAuto'),note=$('#relayNote');
 const labels={'psk2':'WPA2','sae-mixed':'WPA2 / WPA3','sae':'WPA3'};
 const messages={
   busy:t('正在处理其他上游操作，请稍后再试。'),unavailable:t('暂时无法读取上游，请稍后刷新核对。'),
   settings:t('请检查上联配置，确认只有一个受管的中继已启用。'),storage:t('无法确认保存结果，请刷新核对。'),
   conflict:t('配置已变动，请刷新页面核对。'),duplicate:t('已保存同频段的这个 Wi-Fi，请在列表中编辑。'),
   password:t('请输入 8 到 63 字节的上游 Wi-Fi 密码。'),active:t('请先断开该上游或切换到其他 Wi-Fi。'),
   scan:t('扫描未完成，请重试或手动输入。'),invalid:t('请检查 Wi-Fi 名称、信道和加密方式。'),
   channel:t('此信道无法同时提供热点，请使用其他信道。'),limit:t('最多保存 32 个上游 Wi-Fi。'),
   connect:t('连接未成功，已恢复原选择。请核对上游密码、信道和地址分配。')
 };
 let state,epoch=0;
 const bandName=radio=>radio==='radio0'?'2.4 GHz':'5 GHz';
 const summary=w=>bandName(w.radio)+' · '+(w.channel==='auto'?t('自动信道'):t('信道 {channel}',{channel:w.channel}))+' · '+(labels[w.encryption]||t('其他加密'));
 async function call(body){
  const r=body?await request('/api/uplinks',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)}):await readRelay('/api/uplinks');
  const result=await r.json().catch(()=>({error:'unavailable'}));
  if(!r.ok||result.error)throw Object.assign(Error(messages[result.error]||messages.unavailable),{reason:result.error});
  return result;
 }
 let picked;
 async function load(action,selectedId){
  const id=++epoch;add.disabled=auto.disabled=true;note.textContent='';
  const data=await call();
  if(id!==epoch||rootTab()!=='#uplinks')return;
  render(data);
  if(data.conflict)return;
  const saved=data.items.find(item=>String(item.id)===selectedId);
  if(action==='edit'&&saved)form(saved);
  if(action==='add')picker(picked?.radio);
  if(action==='network')form(null,picked||{radio:'radio1'});
 }
 async function change(fields,source){
  const id=++epoch,version=pageVersion;
  auto.disabled=true;
  note.textContent=fields.action==='connect'||fields.connect?t('正在连接，热点可能短暂重连…'):t('正在保存…');
  if(source){source.disabled=true;source.textContent=fields.connect?t('正在连接…'):t('正在保存…')}
  try{
   const data=await call({...fields,revision:state.revision});
   if(id!==epoch||pane.hidden||version!==pageVersion||rootTab()!=='#uplinks')return;
   const saved=fields.action==='save'?(fields.id||data.items.find(item=>!state.items.some(old=>old.id===item.id))?.id):null;
   const focused=document.activeElement;
   const direction=fields.action==='move'&&focused.closest('.relayRow')===list.children[state.items.findIndex(item=>item.id===fields.id)]?focused.dataset.direction:null;
   leavePage();render(data,saved);
   if(direction){
    const index=data.items.findIndex(item=>item.id===fields.id);
    const moves=list.children[index]?.querySelector('.relayMoves');
    const candidate=moves?.children[direction];
    const next=candidate&&!candidate.disabled?candidate:moves?.querySelector('button:enabled');
    next?.focus();
   }
  }catch(err){
   if(id!==epoch||version!==pageVersion||rootTab()!=='#uplinks')return;
   if(!pane.hidden&&['connect','conflict','storage','unavailable'].includes(err.reason)){
    leavePage();try{await load()}catch{}
   }
   throw err;
  }finally{
   if(source){source.disabled=false;source.textContent=fields.connect?t('保存并立即连接'):t('保存为备用')}
   if(id===epoch&&!state.conflict){note.textContent='';auto.disabled=false}
  }
 }
 function startDrag(event){
  if(!event.isPrimary||event.button!==0||busy||auto.disabled||list.classList.contains('sorting'))return;
  if(event.target.closest('button')||event.pointerType!=='mouse'&&!event.target.closest('.relayRank'))return;
  const row=event.currentTarget,rows=[...list.querySelectorAll('.relayRow')];
  const from=rows.indexOf(row),network=state.items[from],pointer=event.pointerId;
  const boxes=rows.map(item=>item.getBoundingClientRect());
  const origin=boxes[from],startScroll=window.scrollY,version=pageVersion;
  const top=$('header').getBoundingClientRect().bottom;
  let target=from,clientY=event.clientY,frame,dragging=false;
  const controller=new AbortController(),options={signal:controller.signal};
  row.setPointerCapture(pointer);
  function place(offset){
   row.style.transform=`translateY(${offset}px)`;
   const next=boxes.reduce((position,box,index)=>{
    const edge=index<from?origin.top:origin.bottom;
    return position+Number(index!==from&&edge+offset>box.top+box.height/2);
   },0);
   if(next===target)return;
   target=next;
   rows.forEach((item,index)=>{
    const shift=index>=target&&index<from?1:index>from&&index<=target?-1:0;
    if(index!==from)item.style.transform=`translateY(${shift*origin.height}px)`;
    item.querySelector('.relayRank').textContent=String(1+(index===from?target:index+shift));
   });
  }
  function follow(){
   const delta=clientY-event.clientY+window.scrollY-startScroll;
   place(Math.max(boxes[0].top-origin.top,Math.min(delta,boxes.at(-1).bottom-origin.bottom)));
  }
  function update(){
   if(version!==pageVersion||!row.isConnected)return cancel();
   const speed=clientY<top+40?Math.max(-14,(clientY-top-40)/3):Math.min(14,Math.max(0,(clientY-innerHeight+40)/3));
   if(speed)window.scrollBy(0,speed);
   follow();
   frame=requestAnimationFrame(update);
  }
  function reset(){
   list.classList.remove('sorting');
   rows.forEach((item,index)=>{
    item.style.removeProperty('transform');
    item.querySelector('.relayRank').textContent=String(index+1);
   });
  }
  function finish(save){
   controller.abort();cancelAnimationFrame(frame);
   if(row.hasPointerCapture(pointer))row.releasePointerCapture(pointer);
   if(!dragging)return;
   row.classList.remove('dragging');
   if(!save||target===from||busy||version!==pageVersion)return reset();
   const offset=target<from?boxes[target].top-origin.top:boxes[target].bottom-origin.bottom;
   row.style.transform=`translateY(${offset}px)`;
   act(async()=>{
    try{await change({action:'move',id:network.id,position:target+1})}
    finally{reset()}
   });
  }
  function cancel(){finish(false)}
  row.addEventListener('pointermove',move=>{
   if(move.pointerId!==pointer)return;
   clientY=move.clientY;
   if(dragging||Math.abs(clientY-event.clientY)<5)return;
   dragging=true;list.classList.add('sorting');row.classList.add('dragging');update();
  },options);
  row.addEventListener('pointerup',end=>{
   if(end.pointerId!==pointer)return;
   if(dragging){clientY=end.clientY;follow()}
   finish(true);
  },options);
  row.addEventListener('lostpointercapture',end=>{if(end.pointerId===pointer)cancel()},options);
  window.addEventListener('keydown',key=>{if(key.key==='Escape')cancel()},options);
  for(const type of ['blur','resize','hashchange'])window.addEventListener(type,cancel,options);
 }
 function render(data,saved){
  state=data;
  auto.setAttribute('aria-checked',String(data.enabled));
  const active=data.items.find(item=>item.active);
  const running=data.running===true;
  let summaryText;
  if(!data.enabled)summaryText=t('自动切换已关闭，断网后请手动连接。');
  else if(data.conflict)summaryText=messages.settings;
  else if(data.reason==='wired')summaryText=t('正在使用有线 WAN，自动切换未运行。');
  else if(!active||data.reason==='no-selection')summaryText=t('无线中继已暂停，连接网络后恢复自动切换。');
  else if(!running)summaryText=t('自动切换暂未运行，请刷新或保存配置后核对。');
  else if(!data.items.some(item=>!item.active))summaryText=(active.connected?'':t('当前选用，尚未连通')+' · ')+t('尚无备用网络，无法自动切换。');
  else if(active.connected)summaryText='';
  else summaryText=t('「{ssid}」尚未连通，正在自动切换。',{ssid:active.ssid});
  $('#relaySummary').textContent=summaryText;
  $('#relaySummary').hidden=!summaryText;
  auto.disabled=add.disabled=data.conflict;
  note.textContent=data.conflict?messages.settings:'';
  if(!data.items.length){
   if(!list.querySelector('.relayEmpty'))list.replaceChildren($('#relayEmpty').content.cloneNode(true));
   $('#relayBar').hidden=true;list.querySelector('.relayStart').append(add);return;
  }
  $('#relayBar').hidden=false;$('#relayBar').append(add);list.replaceChildren();
  data.items.forEach((w,i)=>{
   const row=node('div','');row.className='relayRow';
   const rank=node('span',String(i+1));rank.className='relayRank';
   if(!data.conflict&&data.items.length>1){
    row.classList.add('sortable');rank.title=t('上下拖动调整连接优先级');
    row.addEventListener('pointerdown',startDrag);
   }
   const desc=tag(w.ssid,summary(w));desc.className='relayName';
   if(w.active&&!w.connected){
    const hint=node('small',t('先暂停中继，再点齿轮修改密码。'));hint.className='relayHint';desc.append(hint);
   }
   const moves=node('div','');moves.className='relayMoves';
   for(const step of [-1,1]){
    const m=iconButton(t(step===-1?'上移 {ssid}':'下移 {ssid}',{ssid:w.ssid}),step===-1?'M12 19V5m-6 6 6-6 6 6':'M12 5v14m-6-6 6 6 6-6',()=>change({action:'move',id:w.id,position:i+1+step}));
    m.dataset.direction=String(moves.childElementCount);
    m.disabled=i+step<0||i+step>=data.items.length||data.conflict;
    moves.append(m);
   }
   const status=node('span',w.connected?t('已连接'):w.active?t('当前选用，尚未连通'):t('已保存备用'));status.className='badge';
   row.classList.toggle('connected',!!w.connected);
   row.classList.toggle('pendingSelection',!!w.active&&!w.connected);
   const actions=node('div','');actions.className='actions';
   const toggle=button(w.active?(w.connected?t('断开'):t('暂停中继')):t('连接'),async()=>{
    let prompt;
    if(w.active&&w.connected)prompt=t('断开后无线中继会暂停，现有上网连接将中断。');
    else if(w.active)prompt=t('当前尚未连通，暂停不会中断现有上游连接，但本机热点可能短暂重连。稍后可点齿轮修改密码。');
    else if(active?.connected)prompt=t('连接「{ssid}」会从「{current}」切换，现有上网连接将中断，本机热点可能短暂重连。',{ssid:w.ssid,current:active.ssid});
    else if(active)prompt=t('连接「{ssid}」会替换当前选用的「{current}」，本机热点可能短暂重连。',{ssid:w.ssid,current:active.ssid});
    else prompt=t('连接「{ssid}」后，本机热点可能短暂重连。',{ssid:w.ssid});
    if(await ask(prompt+t('继续吗？')))await change({action:w.active?'disconnect':'connect',id:w.id});
   });
   toggle.disabled=data.conflict;actions.append(toggle);
   if(!w.active){
    const edit=iconButton(t('设置')+' · '+w.ssid,settingsGlyph,()=>location.hash='uplinks/edit/'+encodeURIComponent(w.id));edit.disabled=data.conflict;actions.append(edit);
   }
   row.append(rank,desc,status,moves,actions);list.append(row);
   if(w.id===saved){
    row.classList.add('justSaved');
    requestAnimationFrame(()=>row.scrollIntoView({block:'nearest'}));
   }
  });
 }
 function choose(values,initial){
  const sel=node('select','');
  for(const [id,name] of values)sel.append(new Option(name,id));
  sel.value=String(initial);return sel;
 }
 function form(saved,found){
  const w=saved||found,first=!state.items.some(v=>v.active);
  const name=node('input','');name.value=w?.ssid||'';name.autocomplete='off';name.maxLength=32;
  const channel=choose([['auto',t('2.4 GHz · 自动')],...[36,40,44,48,149,157,161].map(ch=>[ch,t('5 GHz · 信道 {channel}',{channel:ch})])],w?.radio==='radio0'?'auto':w?.channel||36);
  const security=choose(Object.entries(labels),w?.encryption||'psk2');
  const pw=node('input','');pw.type='password';pw.autocomplete='new-password';pw.maxLength=63;
  if(saved)pw.placeholder=t('留空保留原密码');
  const inputs=found?.ssid?[tag(found.ssid,summary(found))]:[field(t('Wi-Fi 名称'),name),field(t('频段与信道'),channel),field(t('加密方式'),security)];
  inputs.push(field(t('上游 Wi-Fi 密码'),pw));
  if(demoMode){
   if(!saved)pw.value='demo-wifi';
   inputs.push(node('small',saved?t('演示模式，请勿输入真实密码。'):t('已填入示例密码，可直接保存。')));
  }
  const remaining=state.items.filter(v=>v!==saved);
  const options=Array.from({length:remaining.length+1},(_,index)=>[index+1,index===0?t('第 1 位'):t('第 {position} 位 · 排在 {ssid} 后',{position:index+1,ssid:remaining[index-1].ssid})]);
  const pos=choose(options,1);
  function suggest(){
   const i=remaining.findIndex(v=>v.radio==='radio0');
   pos.value=String(saved?state.items.indexOf(saved)+1:(i<0?remaining.length+1:i+1));
  }
  suggest();channel.onchange=suggest;
  if(remaining.length){
   inputs.push(field(t('优先级'),pos));
   inputs.push(node('p',t('优先级只决定断网后的尝试顺序，不会立即切换当前线路。')));
  }
  const connect=first&&!saved;
  inputs.push(node('p',connect?t('保存后立即连接，本机热点可能短暂重连。'):t('保存为备用，不会切换当前上网线路。')));
  const save=button(connect?t('保存并立即连接'):t('保存为备用'),async()=>{
   const length=value=>new TextEncoder().encode(value).length;
   if(!name.value.trim()||length(name.value)>32||!channel.value||!security.value)throw Error(messages.invalid);
   if((!saved||pw.value)&&(length(pw.value)<8||length(pw.value)>63))throw Error(messages.password);
   if(saved&&!pw.value&&(name.value!==saved.ssid||security.value!==saved.encryption||(channel.value==='auto')!==(saved.radio==='radio0')))throw Error(t('更换网络、频段或加密方式时，请重新填写密码。'));
   const fields={action:'save',id:saved?.id,ssid:name.value,channel:channel.value,encryption:security.value,password:demoMode&&pw.value?'demo-wifi':pw.value,position:Number(pos.value),connect};
   pw.value='';
   await change(fields,save);
  },'primary');
  const footer=group();
  if(saved)footer.append(button(t('移除'),async()=>{
   if(await ask(t('移除「{ssid}」及保存的上游密码？',{ssid:saved.ssid})))await change({action:'remove',id:saved.id});
  },'danger'));
  footer.append(save);
  if(found?.ssid)inputs[0].className='relayPicked';
  footer.classList.add('relayFooter');
  openPage(saved?t('上游设置'):t('添加 Wi-Fi'),saved?'#uplinks':'#uplinks/add',...inputs,footer);
  hideProviderKey=()=>{pw.value=''};
  (found?.ssid?pw:name).focus({preventScroll:true});
 }
 function picker(radio='radio1'){
  const results=node('div','');results.className='relayResults';
  const band=choose([['radio1','5 GHz'],['radio0','2.4 GHz']],radio);band.setAttribute('aria-label',t('扫描频段'));
  const again=button(t('重新扫描'),()=>{scan()});
  function selectNetwork(network){picked=network;location.hash='uplinks/network'}
  const manual=button(t('手动输入'),()=>selectNetwork({radio:band.value}));
  const controls=group(band,again);
  if(state.items.length)controls.append(button(t('回到已保存网络'),()=>location.hash='uplinks'));
  controls.append(manual);
  controls.className='relayTools';
  const lookup=node('input','');lookup.type='search';lookup.placeholder=t('搜索 Wi-Fi');lookup.setAttribute('aria-label',lookup.placeholder);lookup.hidden=true;
  results.setAttribute('role','region');results.setAttribute('aria-label',t('添加上游 Wi-Fi'));
  async function scan(){
   const current=band.value,other=current==='radio1'?'radio0':'radio1';
   results.textContent=t('正在扫描 {band}…',{band:bandName(current)});lookup.hidden=true;band.disabled=again.disabled=manual.disabled=true;
   try{
    const data=await call({action:'scan',radio:current});
    if(!editor.contains(results))return;
    const items=data.networks||[];
    lookup.hidden=!items.length;lookup.value='';
    function draw(){
     results.replaceChildren();
     const query=lookup.value.trim();
     for(const w of items.filter(x=>x.ssid.toLowerCase().includes(query.toLowerCase()))){
      const known=state.items.find(v=>v.radio===current&&v.ssid===w.ssid);
      const item=button('',()=>selectNetwork({...w,radio:current}),'relayChoice');
      const info=known?t('已保存'):!w.encryption?t('不支持的加密方式'):!w.supported?t('信道受限'):labels[w.encryption];
      item.append(tag(w.ssid,t('{band} · 信道 {channel} · {info}',{band:bandName(current),channel:w.channel,info})),signalReading(w.signal));
      item.disabled=!!known||!w.supported;results.append(item);
     }
     if(results.childElementCount)return;
     const empty=node('div','');empty.className='relayEmptyResult';
     empty.append(node('strong',query?t('{band} 下没有匹配项',{band:bandName(current)}):t('{band} 下没有发现可添加的网络',{band:bandName(current)})));
     const actions=node('div','');actions.className='relayEmptyActions';
     if(query)actions.append(button(t('清除搜索'),()=>{lookup.value='';draw();lookup.focus()}));
     actions.append(button(t('扫描 {band}',{band:bandName(other)}),()=>{band.value=other;scan()}));
     actions.append(button(t('手动输入'),()=>selectNetwork({radio:current})));
     empty.append(actions);results.append(empty);
    }
    lookup.oninput=draw;
    draw();
   }catch(e){results.textContent=e.message}
   finally{band.disabled=again.disabled=manual.disabled=false}
  }
  band.onchange=scan;openPage(t('添加上游 Wi-Fi'),'#uplinks',controls,lookup,results);
  scan();
 }
 add.onclick=()=>location.hash='uplinks/add';
 auto.onclick=()=>act(()=>change({action:'auto',enabled:!state.enabled}));
 return {load};
}
