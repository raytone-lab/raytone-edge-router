package main

const desktopPage = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>模型客户端配置 · Raytone</title>
<style>
:root{font:14px/1.65 -apple-system,BlinkMacSystemFont,"PingFang SC",system-ui,sans-serif;--navy:#182649;--gold:#dfae39;--muted:#606a7d;--edge:#263d6314;color:var(--navy)}
*{box-sizing:border-box}
[hidden]{display:none!important}
body{margin:0;min-height:100vh;background:linear-gradient(145deg,#faf5ef 0%,#f0f5fd 40%,#edf2fa 62%,#f7f8fb) fixed}
header{border-bottom:1px solid var(--edge);background:#ffffffad}
.row,header>div,.brand,.actions,.field,.steps,.stage{display:flex;align-items:center;gap:10px}
.row,.actions,header>div{justify-content:space-between}
header>div{width:min(96%,980px);height:62px;margin:auto;padding:0 12px}
.brand{font-size:18px;font-weight:650;letter-spacing:-.5px}
.brand svg{width:32px;height:32px}
.brand small{border-left:1px solid #c9cfda;padding-left:12px;margin-left:4px;font-size:13px;font-weight:500;letter-spacing:0}
.header-actions{display:flex;align-items:center;gap:4px;flex:none;margin-left:auto}
#language{padding:5px 10px;min-height:32px;font-size:12px}
main{max-width:668px;width:94%;margin:clamp(28px,9vh,98px) auto 48px}
.steps{margin:0 auto 22px;max-width:440px;gap:16px;padding:0 8px}
.steps i{flex:1;height:1px;background:#c5cedf}
.stage{color:var(--muted);font-size:13px;gap:7px;font-weight:500}
.stage strong{font-weight:inherit}
.stage span{border-radius:50%;width:24px;text-align:center;font:600 12px/24px system-ui;background:#ffffffcf;border:1px solid var(--edge)}
.stage[aria-current]{color:var(--navy);font-weight:650}
.stage[aria-current] span{background:var(--navy);color:white}
article{padding:32px 36px 27px;background:white;border-radius:18px;border:1px solid var(--edge);box-shadow:0 10px 42px #2533570a,0 1px 3px #25335705;overflow-wrap:anywhere}
h1,h2,p{margin:0}
h1{font-size:23px;line-height:1.45;letter-spacing:-.4px;outline:none}
h2{font-size:15px}
p,.text,small{color:var(--muted)}
p{margin:8px 0 20px}
button,input,select{font:inherit;border:1px solid #d6deeb;border-radius:9px;background:white;color:inherit}
button{cursor:pointer;font-weight:550;padding:8px 17px;font-size:13px;min-height:39px}
button:hover{background:#f5f7fc}
button:disabled{opacity:.55;cursor:wait}
button:focus-visible,select:focus-visible,.field:focus-within,summary:focus-visible{outline:3px solid #5186d84d;outline-offset:2px}
.primary{background:var(--navy);border-color:var(--navy);color:white;padding-inline:23px}
.primary:hover{background:#2c406b}
.text{padding:4px;background:transparent;border:none}
label{display:block;font-weight:600;margin:16px 0 7px}
.field{border:1px solid #cbd4e3;border-radius:10px;padding:2px 12px;gap:4px}
input{flex:1;min-width:0;font-size:15px;background:transparent;outline:none;border:0;padding:10px 0}
select{max-width:100%;width:100%;padding:10px;background:#fafbfd}
.notice,.badge{background:#f2f6fc;color:#45587a}
.notice{margin-top:18px;border-radius:11px;display:flex;align-items:flex-start;gap:10px;padding:13px 14px;font-size:13px}
.notice svg{width:18px;height:18px;margin-top:2px;flex:none;fill:none;stroke:currentColor;stroke-width:1.7;stroke-linejoin:round;stroke-linecap:round}
.actions{margin-top:25px;padding-top:18px;border-top:1px solid var(--edge);flex-wrap:wrap}
footer{text-align:center;font-size:12px;color:var(--muted);margin:18px auto}
#alert{background:#fff2ed;padding:12px 15px;color:#9b421f;border-radius:9px;margin-top:18px;white-space:pre-line}
#alert:empty{display:none}
#busy{text-align:center;color:#435579;margin-top:12px}
details{margin:14px 0}
summary{cursor:pointer;font-size:13px;font-weight:550}
#ids{margin-top:8px;max-height:130px;overflow:auto}
#ids span{display:inline-block;border:1px solid #e5eaf5;border-radius:7px;padding:2px 8px;font-size:12px;margin:3px 4px 0 0}
.client{padding:12px 0;border-top:1px solid var(--edge)}
.client small{display:block;margin-top:4px;font-size:12px}
.client details{margin:5px 0 0;font-size:12px;color:var(--muted)}
.client summary{font-size:12px}
.client:focus{outline:3px solid #5186d84d;outline-offset:2px;border-radius:8px}
.badge{font-size:12px;padding:2px 10px;border-radius:50px;flex:none}
.warn{color:#885305;background:#fff6df}
.ok{background:#e2f5ee;color:#0c7152}
.fail{background:#fff2ed;color:#9b421f}
#result{background:#f6f8fc;border-radius:10px;padding:14px;color:#435579;font-size:13px;white-space:pre-wrap}
#result:empty{display:none}
#codex small{display:block;margin:6px 0 15px}
@media(max-width:560px){article{padding:22px 18px}h1{font-size:20px}.stage{gap:4px;font-size:12px}.steps{gap:6px}.brand small{font-size:12px}.primary{padding-inline:14px}}
@media(max-width:440px){.brand small{display:none}.stage span{flex:none}.stage{line-height:1.3}.client .row{flex-wrap:wrap}}
@media(max-width:380px){header>div{padding:0 8px}.brand{font-size:16px;gap:6px}.brand svg{width:26px;height:26px}.brand small{padding-left:8px;margin-left:0;font-size:11px}button{padding:8px 11px}.primary{padding-inline:12px}#language{padding:6px 8px}.header-actions{gap:2px}}
</style>
<script src="/app.js" defer></script>
</head>
<body>
<header><div><div class="brand"><svg viewBox="0 0 40 40" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.7" stroke-linecap="round"><path d="M14 3h12M7 9h16M3 15h24M2 21h13M3 27h21M8 33h9M15 38h10"/><path stroke="var(--gold)" d="M29 9h3M33 15h4M21 21h17M30 27h7M23 33h9"/></svg>Raytone<small id="brandSub">模型客户端配置</small></div><div class="header-actions"><button type="button" id="language" aria-label="切换到英文">English</button><button type="button" class="text" id="exit">退出向导</button></div></div></header>
<main>
<div class="steps" id="steps"><div class="stage" aria-current="step"><span>1</span><strong data-stage="1">连接路由器</strong></div><i></i><div class="stage"><span>2</span><strong data-stage="2">预览改动</strong></div><i></i><div class="stage"><span>3</span><strong data-stage="3">完成</strong></div></div>
<article>
<h1 id="title" tabindex="-1">连接你的 Raytone 路由器</h1>
<p id="intro">输入连接当前 Wi-Fi 时使用的个人密码，查看可用模型和本机客户端。</p>
<form id="login" autocomplete="off">
<label for="password" id="pwLabel">个人 Wi-Fi 密码</label>
<div class="field"><input type="password" id="password" placeholder="输入个人密码" required maxlength="512" autocomplete="off" spellcheck="false"><button type="button" id="show" class="text" aria-pressed="false">显示</button></div>
<div class="notice"><svg viewBox="0 0 24 24"><path d="M12 2 3 6v5c0 5 4 9 9 11 5-2 9-6 9-11V6zM8 12l3 3 5-6"/></svg><span id="loginNotice" data-host="` + host + `"></span></div>
<div class="actions"><button type="button" class="text" id="backups">恢复本机备份</button><button class="primary" id="detect">检测客户端</button></div>
</form>
<section id="choose" hidden>
<label for="history" id="chooseLabel">备份时间（本地时间）</label><select id="history"></select>
<div class="actions"><button type="button" data-cancel="back">返回</button><button type="button" id="inspect" class="primary">查看恢复内容</button></div>
</section>
<section id="review" hidden>
<details id="models"><summary id="model-count"></summary><div id="ids"></div></details>
<div id="codex" hidden><label for="choice" id="codexLabel">Codex 默认模型</label><select id="choice"></select><small id="codexHint">选择路由器模型会切换普通 Codex 的供应商。原模型会保留，使用原供应商时请另开 codex -p original。</small></div>
<div id="clients"></div>
<div class="notice" id="warning"></div>
<div class="actions"><button type="button" data-cancel="cancel">取消</button><button type="button" id="reviewDone" hidden>完成并退出</button><button type="button" class="primary" id="apply">确认配置</button><button type="button" class="primary" id="proceed" hidden></button></div>
</section>
<section id="done" hidden>
<div id="result"></div>
<div id="tips"></div>
<div class="actions"><button type="button" data-cancel="home">返回首页</button><button type="button" class="primary" id="finish">完成并退出</button></div>
</section>
<div role="alert" id="alert"></div><div role="status" id="busy" hidden>正在处理，请稍候…</div>
</article>
<footer>向导只在本机运行，关闭页面后自动退出</footer>
</main>
</body>
</html>`

const desktopJS = `'use strict';
const $=id=>document.getElementById(id);
const token=location.hash.slice(1);
const expires=Date.now()+14*60*1000;
history.replaceState(null,'','/');
const post=(action,data={})=>fetch('/action',{method:'POST',headers:{'Content-Type':'application/json','X-Raytone-Session':token},body:JSON.stringify({Action:action,...data}),credentials:'omit',keepalive:action==='close'});
const messages={
  'zh-CN':{
    sub:'模型客户端配置',title:'模型客户端配置 · Raytone',exit:'退出向导',lang:'English',langAria:'切换到英文',busy:'正在处理，请稍候…',footer:'向导只在本机运行，关闭页面后自动退出',
    s1:'连接路由器',s2:'预览改动',s3:'完成',
    loginTitle:'连接你的 Raytone 路由器',loginIntro:'输入连接当前 Wi-Fi 时使用的个人密码，查看可用模型和本机客户端。',
    pwLabel:'个人 Wi-Fi 密码',pwPlaceholder:'输入个人密码',show:'显示',hide:'隐藏',
    loginNotice:'请确认已连接可信 Wi-Fi。程序通过局域网 HTTP 向 {host} 校验密码。预览时不会修改配置。',
    backups:'恢复本机备份 · 无需输入 Wi-Fi 密码',detect:'检测客户端',historyLabel:'备份时间（本地时间）',inspect:'查看恢复内容',
    codexLabel:'Codex 默认模型',codexHint:'选择路由器模型会切换普通 Codex 的供应商。原模型会保留，使用原供应商时请另开 codex -p original。',
    back:'返回',cancel:'取消',apply:'确认配置',confirmRestore:'确认恢复',finish:'完成并退出',home:'返回首页',
    files:n=>'查看 '+n+' 个文件',fileCount:n=>'本次将修改 '+n+' 个文件。请确认下方内容。',
    applyFiles:n=>'备份并写入 '+n+' 个文件',
    restoreButton:(r,m)=>{const parts=[];if(r)parts.push('还原 '+r+' 个文件');if(m)parts.push('移除 '+m+' 个新增文件');return parts.length?parts.join('并'):'确认恢复'},
    restoreIntro:(r,m)=>{const parts=[];if(r)parts.push('将还原 '+r+' 个文件');if(m)parts.push('移除 '+m+' 个新增文件');return parts.length?parts.join('，并')+'。请确认下方内容。':'请确认下方内容。'},
    noChanges:'当前没有需要写入的更改。',noClients:'未检测到支持的客户端。请先安装并启动客户端，然后返回重新检测；重新检测需要再次输入个人 Wi-Fi 密码。',
    allCurrent:'所有受支持的客户端都已是最新配置，无需修改。',manualOnly:'以下客户端需要手动配置，请按下方步骤完成并自行验证连接。',
    skippedOnly:'部分客户端已跳过，未写入更改。请查看下方原因；重新检测需要再次输入个人 Wi-Fi 密码。',
    manualSkipped:'部分客户端需要手动配置，另有客户端已跳过，未写入更改。请按下方步骤操作并查看跳过的原因。',
    codexRequired:'原默认模型已不可用，请先在上方选择替代模型。',redetect:'返回并重新检测',viewManual:'查看手动步骤',
    restoreTitle:'确认要恢复的文件',reviewTitle:'检查客户端配置',restoreWarn:'将还原以下文件并移除当时新增的文件。如有后续修改，程序会停止恢复。',configWarn:'写入前会备份原文件。个人 Wi-Fi 密码将以明文保存在本机配置或启动器凭据中，请勿分享。',
    models:n=>'可用模型（'+n+'）',keepDefault:'保留当前默认设置',
    doneTimeout:'本次配置已超时',doneConnect:'本次连接已结束',doneExit:'配置向导已退出',doneBad:'请从配置程序打开向导',doneClose:'可以关闭此页面。如需继续，请重新打开配置程序。',
    doneRestored:'已恢复原配置',doneWritten:'配置文件已写入',donePartial:'仅完成部分操作',doneFail:'未能完成操作',doneUnchanged:'无需修改',doneCheck:'结果待核对',
    doneRestoredLine:(r,m)=>'已还原 '+r+' 个文件，已移除 '+m+' 个新增文件。请重新打开相关客户端并自行验证连接。',
    doneWrittenLine:n=>'已写入 '+n+' 个文件。请重启对应客户端并自行验证连接。',
    donePendingLine:n=>n>0?'已写入 '+n+' 个文件。请重启对应客户端并自行验证连接，并按下方状态处理其余项目。':'未写入任何文件。请按下方状态处理各项。',
    doneUnchangedLine:'所有受支持的客户端都已是最新配置，无需写入文件。',
    doneCheckLine:'未能取得逐项写入结果。请检查本机客户端配置和备份目录，确认实际写入情况。',
    doneMixed:(n,p)=>'已写入 '+n+' 个文件，另有 '+p+' 项需处理',donePending:p=>'另有 '+p+' 项需处理',
    restoreHint:'如需撤销本次写入，请在首页选择「恢复本机备份」。',
    backupDir:'备份目录',noBackups:'本机还没有配置备份。',
    chooseTitle:'恢复本机备份',chooseIntro:'请选择要撤销的配置记录。若有多次更改，请从最新一次开始。',
    codexModelLabel:(provider,model)=>'（供应商 '+provider+'，模型 '+model+'）',
    status:{'已跳过':'已跳过','手动配置':'手动配置','无需修改':'无需修改','待写入':'待写入','恢复原文件':'恢复原文件','移除新增文件':'移除新增文件','已写入':'已写入','已还原':'已还原','已移除':'已移除','失败':'失败','需选择':'需选择'}
  },
  en:{
    sub:'Client setup',title:'Client setup · Raytone',exit:'Exit wizard',lang:'中文',langAria:'Switch to Chinese',busy:'Working…',footer:'The wizard runs locally and exits when this page closes',
    s1:'Connect',s2:'Review',s3:'Done',
    loginTitle:'Connect to your Raytone router',loginIntro:'Enter your personal Wi-Fi password to see available models and the clients installed on this computer.',
    pwLabel:'Personal Wi-Fi password',pwPlaceholder:'Enter personal password',show:'Show',hide:'Hide',
    loginNotice:'Use only trusted Wi-Fi. The wizard verifies your password over HTTP at {host}. Previewing changes leaves your files untouched.',
    backups:'Restore local backup · No Wi-Fi password needed',detect:'Detect clients',historyLabel:'Backup time (local time)',inspect:'View restore details',
    codexLabel:'Default Codex model',codexHint:'Selecting a router model changes the default provider for Codex. Your original model is kept. Run codex -p original to use the original provider.',
    back:'Back',cancel:'Cancel',apply:'Apply configuration',confirmRestore:'Confirm restore',finish:'Finish and exit',home:'Back to start',
    files:n=>'View '+n+(n===1?' file':' files'),
    fileCount:n=>n===1?'1 file will be changed. Please confirm the details below.':n+' files will be changed. Please confirm the details below.',
    applyFiles:n=>n===1?'Back up and write 1 file':'Back up and write '+n+' files',
    restoreButton:(r,m)=>{const parts=[];if(r)parts.push('restore '+r+(r===1?' file':' files'));if(m)parts.push('remove '+m+(m===1?' new file':' new files'));if(!parts.length)return 'Confirm restore';const text=parts.join(' and ');return text.charAt(0).toUpperCase()+text.slice(1)},
    restoreIntro:(r,m)=>{const parts=[];if(r)parts.push(r===1?'1 file will be restored':r+' files will be restored');if(m)parts.push(m===1?'1 new file will be removed':m+' new files will be removed');return (parts.length?parts.join(' and '):'No files will change')+'. Confirm the details below.'},
    noChanges:'There are no changes to write.',noClients:'No supported clients found. Install and launch a client, then return to scan again; you will need to enter your personal Wi-Fi password again.',
    allCurrent:'All supported clients are up to date. No files need to be modified.',manualOnly:'The clients below need manual setup. Follow the steps and verify the connection yourself.',
    skippedOnly:'Some clients were skipped, so no changes were written. Check the reasons below; scanning again requires entering your personal Wi-Fi password again.',
    manualSkipped:'Some clients need manual setup and others were skipped, so no changes were written. Follow the steps below and review the skipped reasons.',
    codexRequired:'The original default model is unavailable. Choose a replacement model above first.',redetect:'Back and scan again',viewManual:'View manual steps',
    restoreTitle:'Confirm files to restore',reviewTitle:'Review client configuration',restoreWarn:'This will restore the original files and remove files created during setup. If a file has changed since then, the restore will stop.',configWarn:'Original files are backed up before writing. Your personal Wi-Fi password is stored in plain text in local configuration files or launcher credentials. Do not share it.',
    models:n=>'Available models ('+n+')',keepDefault:'Keep current default',
    doneTimeout:'This setup has timed out',doneConnect:'The connection has ended',doneExit:'The setup wizard has exited',doneBad:'Open the wizard from the setup program',doneClose:'You can close this page. To continue, reopen the setup program.',
    doneRestored:'Configuration restored',doneWritten:'Configuration files written',donePartial:'Only part of the operation completed',doneFail:'The operation could not be completed',doneUnchanged:'No changes needed',doneCheck:'Results need checking',
    doneRestoredLine:(r,m)=>r+(r===1?' file restored, ':' files restored, ')+m+(m===1?' new file removed. ':' new files removed. ')+'Restart the affected clients and verify the connection.',
    doneWrittenLine:n=>n+(n===1?' file has':' files have')+' been written. Restart the affected clients and verify the connection.',
    donePendingLine:n=>n>0?(n===1?'1 file has been written. ':n+' files have been written. ')+'Restart the affected clients and verify the connection, then handle the remaining items below.':'No files were written. Handle each item below.',
    doneUnchangedLine:'All supported clients are up to date. No files were written.',
    doneCheckLine:'Per-item write results were not returned. Check the local client configuration and backup directory to confirm what was written.',
    doneMixed:(n,p)=>(n===1?'1 file written, ':n+' files written, ')+p+(p===1?' more item needs attention':' more items need attention'),
    donePending:p=>p+(p===1?' item needs attention':' items need attention'),
    restoreHint:'To undo this write, choose “Restore local backup” on the start screen.',
    backupDir:'Backup directory',noBackups:'No configuration backups on this computer yet.',
    chooseTitle:'Restore local backup',chooseIntro:'Choose the configuration record to undo. If there were multiple changes, start from the most recent one.',
    codexModelLabel:(provider,model)=>' (provider '+provider+', model '+model+')',
    status:{'已跳过':'Skipped','手动配置':'Manual setup','无需修改':'Up to date','待写入':'Ready to write','恢复原文件':'Restore original','移除新增文件':'Remove new file','已写入':'Written','已还原':'Restored','已移除':'Removed','失败':'Failed','需选择':'Choose a model'}
  }
};
const preference='raytone_setup_lang=';
function detectLanguage(){
  try{
    const value=document.cookie.split(';').map(s=>s.trim()).find(s=>s.startsWith(preference))?.slice(preference.length);
    if(value==='en'||value==='zh-CN')return value;
  }catch{}
  for(const tag of [...(navigator.languages||[]),navigator.language]){
    if(/^en(-[a-z0-9]{1,8})*$/i.test(tag))return 'en';
    if(/^zh(-[a-z0-9]{1,8})*$/i.test(tag))return 'zh-CN';
  }
  return 'zh-CN';
}
let lang=detectLanguage();
const dict=()=>messages[lang];
const localized=(item,key)=>lang==='en'&&item['English'+key]||item[key];
let busy=false,closed=false,restoring=false,picked='',view='login';
let preview=null,result=null,activeError=null,backupOptions={},manualTarget=null;
function backupDate(name){
  const m=/^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})Z-.+$/.exec(name);
  if(!m)return name;
  const d=new Date(Date.UTC(+m[1],+m[2]-1,+m[3],+m[4],+m[5],+m[6]));
  if(isNaN(d.getTime()))return name;
  return d.toLocaleString(lang==='en'?'en-US':'zh-CN');
}
function backupLabel(name){
  const choice=backupOptions[name];
  const parts=[backupDate(name)+'  ·  '+name.slice(-6)];
  if(choice){
    const clients=(lang==='en'&&choice.EnglishClients&&choice.EnglishClients.length?choice.EnglishClients:choice.Clients)||[];
    if(clients.length)parts.push(clients.join(lang==='en'?', ':'、'));
  }
  return parts.join('  ·  ');
}

async function request(action,data,success){
  if(busy||closed)return;
  if(Date.now()>=expires)return end('doneTimeout');
  busy=true;
  activeError=null;
  $('alert').textContent='';
  $('busy').hidden=false;
  const controls=document.querySelectorAll('button:not(:disabled),select:not(:disabled),input:not(:disabled)');
  controls.forEach(b=>b.disabled=true);
  try{
    const response=await post(action,data);
    if(!response.ok)throw Error();
    const v=await response.json();
    if(v.Error && action!=='apply'){
      activeError=v;
      renderError();
      if(action==='codex') $('choice').value=picked;
      if(action==='restore'&&v.Clients?.length)review(v);
      return;
    }
    success(v);
  }catch{
    if(action==='apply')success({});
    else end('doneConnect');
  }finally{
    $('busy').hidden=true;
    controls.forEach(b=>b.disabled=false);
    busy=false;
  }
}
function element(tag,text,cls=''){
  const el=document.createElement(tag);
  el.textContent=text;
  el.className=cls;
  return el;
}

function renderClients(clientItems,summary=false){
  const target=summary?$('tips'):$('clients');
  const expanded=Array.from(target.querySelectorAll('details'),el=>el.open);
  let index=0;
  manualTarget=null;
  target.replaceChildren();
  for(const item of clientItems){
    const status=item.Status||'';
    const box=element('div','','client');
    box.dataset.status=status;
    box.tabIndex=-1;
    const row=element('div','','row');
    row.append(element('h2',localized(item,'Name')));
    const color=['已跳过','手动配置','需选择'].includes(status)?'warn':status==='失败'?'fail':['无需修改','已写入','已还原','已移除'].includes(status)?'ok':'';
    row.append(element('span',dict().status[status]||status,'badge '+color));
    box.append(row);
    const hint=localized(item,'Hint');
    if(hint)box.append(element('small',hint));
    const reason=localized(item,'Reason');
    if(reason&&reason!==hint)box.append(element('small',reason));
    if(item.Paths&&item.Paths.length){
      const detail=element('details','');
      detail.open=!!expanded[index++];
      const label=summary&&status==='失败'?dict().status['已写入']+' · ':'';
      detail.append(element('summary',label+dict().files(item.Paths.length)));
      for(const path of item.Paths) detail.append(element('div',path));
      box.append(detail);
    }
    if(!summary&&status==='手动配置'&&!manualTarget)manualTarget=box;
    target.append(box);
  }
}

function renderError(){
  $('alert').textContent=activeError==='noBackups'?dict().noBackups:activeError?localized(activeError,'Error'):'';
}
function renderPassword(){
  const shown=$('password').type==='text';
  $('show').textContent=shown?dict().hide:dict().show;
  $('show').setAttribute('aria-pressed',String(shown));
}
function renderCodexOptions(v){
  const d=dict(),info=v.CodexDefault,choice=$('choice');
  const current=choice.value;
  const options=[];
  if(info){
    if(info.Keep)options.push(new Option(localized(info,'KeepLabel'),''));
    else if(info.Required){const placeholder=new Option(localized(info,'Placeholder'),'');placeholder.disabled=true;options.push(placeholder)}
    for(const id of v.Models||[])options.push(new Option(info.Provider?id+d.codexModelLabel(info.Provider,id):id,id));
  }else{
    options.push(new Option(d.keepDefault,''),...(v.Models||[]).map(id=>new Option(id,id)));
  }
  choice.replaceChildren(...options);
  const available=Array.from(choice.options).map(o=>o.value);
  choice.value=available.includes(current)?current:(available.includes(picked)?picked:'');
}
function render(){
  const d=dict();
  document.documentElement.lang=lang;
  document.title=d.title;
  $('brandSub').textContent=d.sub;
  $('language').textContent=d.lang;
  $('language').title=d.langAria;
  $('language').setAttribute('aria-label',d.langAria);
  for(const id of ['exit','backups','detect','inspect','codexLabel','codexHint','pwLabel','finish','busy']) $(id).textContent=d[id];
  $('password').placeholder=d.pwPlaceholder;
  $('loginNotice').textContent=d.loginNotice.replace('{host}',$('loginNotice').dataset.host);
  $('chooseLabel').textContent=d.historyLabel;
  document.querySelector('footer').textContent=d.footer;
  for(const b of document.querySelectorAll('[data-cancel]'))b.textContent=d[b.dataset.cancel];
  for(const b of document.querySelectorAll('[data-stage]'))b.textContent=d['s'+b.dataset.stage];
  renderPassword();
  renderError();
  let title=d[view+'Title'],intro=d[view+'Intro'];
  if(closed){
    title=d[view];
    intro=d.doneClose;
  }else if(view==='choose'){
    for(const option of $('history').options)option.textContent=backupLabel(option.value);
  }else if(view==='review'){
    const clients=preview.Clients||[];
    const required=!restoring&&!!(preview.CodexDefault&&preview.CodexDefault.Required);
    const count=preview.Count||0;
    const restoreCount=clients.filter(item=>item.Status==='恢复原文件').length;
    const removeCount=clients.filter(item=>item.Status==='移除新增文件').length;
    const manualCount=clients.filter(item=>item.Status==='手动配置').length;
    const skippedCount=clients.filter(item=>item.Status==='已跳过').length;
    const applyVisible=restoring?count>0:!required&&count>0;
    title=restoring?d.restoreTitle:d.reviewTitle;
    if(restoring){
      intro=preview.Error?d.doneFail:count?d.restoreIntro(restoreCount,removeCount):d.noChanges;
      $('reviewDone').textContent=d.finish;
    }else if(required){
      intro=d.codexRequired;
    }else if(!clients.length){
      intro=d.noClients;
    }else if(count>0){
      intro=d.fileCount(count);
    }else if(manualCount>0&&skippedCount>0){
      intro=d.manualSkipped;
    }else if(manualCount>0){
      intro=d.manualOnly;
    }else if(skippedCount>0){
      intro=d.skippedOnly;
    }else{
      intro=d.allCurrent;
    }
    $('apply').hidden=!applyVisible;
    $('apply').textContent=restoring?d.restoreButton(restoreCount,removeCount):d.applyFiles(count);
    $('warning').hidden=!applyVisible;
    $('warning').textContent=restoring?d.restoreWarn:d.configWarn;
    $('proceed').hidden=true;
    $('reviewDone').hidden=!(restoring&&!count&&!preview.Error);
    if(!restoring){
      $('model-count').textContent=d.models(preview.Models.length);
      if(preview.Codex)renderCodexOptions(preview);
      if(!applyVisible&&!required){
        if(!clients.length){
          $('proceed').hidden=false;
          $('proceed').textContent=d.redetect;
          $('proceed').dataset.action='redetect';
          $('reviewDone').hidden=false;
          $('reviewDone').textContent=d.finish;
        }else if(manualCount>0){
          $('proceed').hidden=false;
          $('proceed').textContent=d.viewManual;
          $('proceed').dataset.action='manual';
          $('reviewDone').hidden=false;
          $('reviewDone').textContent=d.finish;
        }else if(skippedCount>0){
          $('proceed').hidden=false;
          $('proceed').textContent=d.redetect;
          $('proceed').dataset.action='redetect';
          $('reviewDone').hidden=false;
          $('reviewDone').textContent=d.finish;
        }else{
          $('proceed').hidden=false;
          $('proceed').textContent=d.finish;
          $('proceed').dataset.action='finish';
        }
      }
    }
    renderClients(clients);
  }else if(view==='done'){
    const results=result.Results;
    const written=result.Count;
    const known=Number.isInteger(written)&&written>=0&&Array.isArray(results)&&results.length>0&&results.length===(preview.Clients||[]).length;
    const pending=known?results.filter(item=>!['已写入','无需修改','已还原','已移除'].includes(item.Status)).length:0;
    let resultText=result.Backup?d.backupDir+'\n'+result.Backup:'';
    if(result.Backup)resultText+='\n'+d.restoreHint;
    $('result').textContent=resultText;
    if(!known){
      title=d.doneCheck;
      intro=d.doneCheckLine;
      renderClients((preview.Clients||[]).map(item=>({...item,Status:d.doneCheck})),true);
    }else if(restoring){
      title=result.Error?(written>0?d.donePartial:d.doneFail):written?d.doneRestored:d.doneUnchanged;
      intro=d.doneRestoredLine(results.filter(item=>item.Status==='已还原').length,results.filter(item=>item.Status==='已移除').length);
      renderClients(results,true);
    }else if(pending>0){
      title=written>0?d.doneMixed(written,pending):d.donePending(pending);
      intro=d.donePendingLine(written);
      renderClients(results,true);
    }else if(written>0){
      title=d.doneWritten;
      intro=d.doneWrittenLine(written);
      renderClients(results,true);
    }else{
      title=d.doneUnchanged;
      intro=d.doneUnchangedLine;
      renderClients(results,true);
    }
  }
  $('title').textContent=title;
  $('intro').textContent=intro;
}
function screen(name,stage=0){
  view=name;
  for(const id of ['login','choose','review','done'])$(id).hidden=id!==name;
  $('steps').hidden=!stage;
  document.querySelectorAll('.stage').forEach((el,i)=>{
    if(i+1===stage)el.setAttribute('aria-current','step');
    else el.removeAttribute('aria-current');
  });
  render();
  $('title').focus();
}
function clearInput(){
  $('password').value='';
  $('password').type='password';
  renderPassword();
}
function reset(){
  clearInput();
  restoring=false;
  picked='';
  backupOptions={};
  manualTarget=null;
  preview=result=activeError=null;
  for(const id of ['history','choice','ids','clients','result','tips'])$(id).replaceChildren();
  $('models').open=false;
}
function end(key){
  closed=true;
  reset();
  $('exit').hidden=true;
  document.querySelector('footer').hidden=true;
  screen(key);
}
function review(v){
  preview=v;
  $('models').hidden=restoring;
  $('codex').hidden=!v.Codex;
  if(!restoring)$('ids').replaceChildren(...v.Models.map(id=>element('span',id)));
  screen('review',restoring?0:2);
}
$('language').onclick=()=>{
  lang=lang==='en'?'zh-CN':'en';
  try{document.cookie=preference+lang+'; Path=/; Max-Age=31536000; SameSite=Lax'}catch{}
  render();
};
$('show').onclick=()=>{
  const input=$('password');
  input.type=input.type==='text'?'password':'text';
  renderPassword();
};
$('login').onsubmit=e=>{
  e.preventDefault();
  const key=$('password').value;
  clearInput();
  request('preview',{Password:key},review);
};
$('choice').onchange=()=>{
  const model=$('choice').value;
  request('codex',{Ticket:preview.Ticket,Model:model},v=>{picked=model;review(v)});
};
$('apply').onclick=()=>request('apply',{Ticket:preview.Ticket},v=>{
  result=v;
  preview.Ticket='';
  activeError=v.Error?v:null;
  screen('done',restoring?0:3);
});
$('backups').onclick=()=>request('backups',{},v=>{
  const items=v.Backups||[];
  if(!items.length){activeError='noBackups';renderError();return}
  backupOptions={};
  for(const choice of v.BackupChoices||[])backupOptions[choice.Name]=choice;
  clearInput();
  $('history').replaceChildren(...items.map(name=>new Option(backupLabel(name),name)));
  restoring=true;
  screen('choose');
});
$('inspect').onclick=()=>request('restore',{Backup:$('history').value},review);
for(const b of document.querySelectorAll('[data-cancel]'))b.onclick=()=>request('reset',{},()=>{
  reset();
  screen('login',1);
});
function closeWizard(){request('close',{},()=>end('doneExit'))}
$('reviewDone').onclick=closeWizard;
$('proceed').onclick=()=>{
  if(!preview)return;
  const action=$('proceed').dataset.action;
  if(action==='finish')return closeWizard();
  if(action==='manual'){
    if(manualTarget){manualTarget.scrollIntoView?.({block:'center'});manualTarget.focus?.();}
    return;
  }
  request('reset',{},()=>{reset();screen('login',1);});
};
$('exit').onclick=$('finish').onclick=closeWizard;
window.addEventListener('pagehide',()=>{if(!closed)post('close').catch(()=>{})});
if(!/^[a-f0-9]{64}$/.test(token))end('doneBad');
else render();
setTimeout(()=>{if(!closed&&!busy)end('doneTimeout')},expires-Date.now());`
