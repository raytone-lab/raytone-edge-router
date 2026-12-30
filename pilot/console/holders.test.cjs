'use strict';
const {test,before,after}=require('node:test');
const assert=require('node:assert/strict');
const launchBrowser=require('../../tools/browser.cjs');
const server=require('./preview.cjs');
let browser,url;
before(async()=>{
 await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
 url='http://127.0.0.1:'+server.address().port;
 browser=await launchBrowser();
});
after(async()=>{await browser?.close();server.close()});
async function pageFor(t,locale='zh-CN',width=1200){
 const page=await browser.newPage({locale,viewport:{width,height:850},reducedMotion:'reduce'});
 t.after(()=>page.close());page.setDefaultTimeout(2500);
 await page.route('**/*',route=>route.request().url().startsWith(url+'/')?route.continue():route.abort());
 await page.request.post(url+'/api/reset',{headers:{'X-Edge-Console':'1'},data:{}});
 return page;
}
async function transform(page,path,modify){
 await page.route(url+path,async route=>{
  const response=await route.fetch(),json=await response.json();
  modify(json,route.request().postDataJSON());
  await route.fulfill({response,json});
 });
}
const click=(scope,text)=>scope.getByText(text,{exact:true}).click();
const confirm=async(page,label)=>{
 const ok=page.locator('#confirmation [value=ok]');assert.equal(await ok.innerText(),label);await ok.click();
};
async function moreAction(target,label){
 await target.locator('summary[aria-label^="更多操作"]').click();
 await click(target.locator('.morePanel'),label);
}
const row=page=>page.locator('#people>.item').first();
let visit=0;
async function open(page,hash,selector){
 visit++;
 await page.goto(url+'/?case='+visit+'#'+hash);
 await page.locator(selector).first().waitFor();
}
test('only disabled unused accounts can be removed, changing eligibility never sends edit',async t=>{
 const page=await pageFor(t),sent=[];
 page.on('request',r=>{if(r.method()==='POST')sent.push(r.postDataJSON())});
 await open(page,'accounts','#people .person');
 const first=row(page);
 await moreAction(first,'停用账号');assert.match(await page.locator('#question').innerText(),/设计组.*2 台/);await confirm(page,'停用账号');
 await first.getByText('重新启用').waitFor({state:'attached'});assert.equal(await first.locator('[data-focus=remove]').count(),0);
 await first.locator('.connections').click();await click(first,'查看连接记录');await page.locator('#editor .item').first().waitFor();assert.match(await page.locator('#editor').innerText(),/已断开/);
 await open(page,'accounts/new','#editor input');await page.locator('#editor input').first().fill('未使用');
 await click(page.locator('#editor'),'创建并生成个人密码');await page.locator('.pass').waitFor();await page.locator('#close').click();
 const last=page.locator('#people>.item').last();await last.getByText('未使用').waitFor();assert.equal(await last.locator('[data-focus=remove]').count(),0);
 await moreAction(last,'停用账号');await confirm(page,'停用账号');await last.getByText('永久删除').waitFor({state:'attached'});await moreAction(last,'永久删除');
 const start=sent.length;
 await page.route(url+'/api/accounts',async route=>{
  if(route.request().postDataJSON()?.action==='remove')return route.fulfill({status:400,json:{error:'history'}});
  const response=await route.fetch(),json=await response.json();json.accounts.at(-1).removable=false;await route.fulfill({response,json});
 });
 await confirm(page,'永久删除');await page.locator('#alert').waitFor();assert.match(await page.locator('#alert').innerText(),/记录/);
 assert.deepEqual(sent.slice(start).map(x=>x.action),['remove']);assert.equal(await last.locator('[data-focus=remove]').count(),0);
 await page.unroute(url+'/api/accounts');await moreAction(last,'重新启用');await confirm(page,'重新启用');await last.getByText('停用账号').waitFor({state:'attached'});
 await moreAction(last,'停用账号');await confirm(page,'停用账号');await last.getByText('永久删除').waitFor({state:'attached'});await moreAction(last,'永久删除');await confirm(page,'永久删除');await page.getByText('未使用',{exact:true}).waitFor({state:'detached'});
});
test('public IDs count once across enabled source subsets and balance clamps at zero',async t=>{
 const page=await pageFor(t);let mask,used,held;
 await transform(page,'/api/accounts',data=>{
  const a=data.accounts[0];a.policy.models=['rb-deepseek/shared','rb-openai/shared','rb-openai/other'];
  data.providerEnabled={'rb-deepseek':!!(mask&1),'rb-openai':!!(mask&2)};Object.assign(a,{used,held});
 });
 for([mask,used,held] of [[0,16500,83500],[1,100000,0],[2,99999,0],[3,100001,1]]){
  await open(page,'accounts','.modelCount');const first=row(page);
  assert.equal(await first.locator('.modelCount').innerText(),mask===1?'已授权 2 · 来源已启用 1':'已授权 2 个模型');
  assert.equal(await first.locator('progress').evaluate(n=>n.value),Math.max(0,100000-used-held));
  const text=await first.innerText();assert.equal(text.includes('今日额度已用完'),used>=100000);assert.equal(text.includes('83.5K 待结算'),held===83500);
  await first.locator('.modelCount').click();await page.locator('#editor summary').first().waitFor();
  assert.deepEqual(await page.locator('#editor summary').allTextContents(),['shared','other']);
  await page.locator('#editor summary').first().click();assert.equal(await page.locator('#editor details[open] p').count(),2);
 }
});
test('unknown counts and missing session identity never invent zero or a disconnect',async t=>{
 const page=await pageFor(t);let mode;
 await transform(page,'/api/accounts',(data,body)=>{
  if(body)return;
  if(mode===4)delete data.providerEnabled;
  if(mode===0)data.ap=[];
  if(mode===1)data.ap[0].unavailable=true;
  if(mode===2)data.ap[1].devices[0].session+='-new';
  if(mode===3)delete data.ap[0].devices[0].owner;
 });
 for(mode of [0,1,3]){
  await open(page,'accounts','.connections');const first=row(page);
  assert.match(await first.locator('.connections').innerText(),/未知|至少/);await moreAction(first,'停用账号');assert.match(await page.locator('#question').innerText(),/全部设备/);
  await click(page.locator('#confirmation'),'取消');
 }
 mode=4;await open(page,'accounts','.modelCount');assert.match(await row(page).innerText(),/供应商状态未知/);
 await row(page).locator('.modelCount').click();await page.locator('#editor summary').first().click();assert.match(await page.locator('#editor details[open]').innerText(),/状态未知/);
 await open(page,'providers','.supplierTotals');
 assert.match(await page.locator('.supplierTotals').innerText(),/状态未知/);
 assert.equal(await page.locator('.supplier .switch:enabled').count(),0);
 mode=2;
 for(const suffix of ['S000/demo00','S000/demo00-other','S00/demo00']){
  await open(page,'accounts/sessions/team-0/'+suffix,'#editor button');assert.match(await page.locator('#editor').innerText(),/无法核对/);assert.equal(await page.locator('#editor .danger').count(),0);
 }
 await transform(page,'/api/devices',data=>{delete data.ap[0].devices[0].session;delete data.ap[1].devices[0].owner});
 await open(page,'devices','tbody tr');assert.equal(await page.locator('tbody tr').first().getByRole('link',{name:/查看连接记录/}).count(),1);
 assert.equal(await page.locator('tbody tr').nth(1).locator('button,a').count(),0);
});
test('disconnect is bound to owner, full device and live session and cannot be replayed',async t=>{
 const page=await pageFor(t,'zh-CN',390);await open(page,'devices','tbody tr');
 const device=(await (await page.request.get(url+'/api/devices')).json()).ap[0].devices[0];
 const payload={action:'disconnect',id:device.owner,session:device.session,device:device.id};
 const post=data=>page.request.post(url+'/api/accounts',{headers:{'X-Edge-Console':'1'},data});
 for(const key of ['id','device','session'])assert.equal((await post({...payload,[key]:payload[key]+'x'})).ok(),false);
 await page.locator('tbody tr').first().getByRole('link',{name:/查看本次连接/}).press('Enter');await page.locator('#editor .danger').waitFor();
 const title=await page.locator('#detail h1').innerText();for(const text of [device.name,device.ip,device.ownerName])assert.ok(title.includes(text));
 await click(page.locator('#editor'),'断开这台设备');const pending=page.waitForRequest(r=>r.postDataJSON()?.action==='disconnect');await confirm(page,'断开这台设备');
 assert.deepEqual((await pending).postDataJSON(),payload);await page.locator('#editor .item').first().waitFor();assert.equal((await post(payload)).ok(),false);
 const data=await (await page.request.get(url+'/api/accounts')).json();assert.equal(data.accounts[0].policy.wifi,true);assert.equal(data.ap.flatMap(a=>a.devices).length,2);
});
test('empty, unselected and paused catalogs preserve the holder without implicit grants',async t=>{
 const page=await pageFor(t);let mode;
 await transform(page,'/api/accounts',(data,body)=>{
  if(body)return;
  if(mode<2)data.models=[];
  if(mode===0)data.providers={};
  if(mode===2)for(const key in data.providerEnabled)data.providerEnabled[key]=false;
 });
 for(mode of [1,2,0]){
  await open(page,'accounts/new','#editor input');await page.locator('#editor input').first().fill('草稿');await click(page.locator('#editor'),'允许使用模型');
  assert.match(await page.locator('#editor').innerText(),[/请先接入供应商/,/尚未选择模型/,/均已暂停/][mode]);
  if(mode!==2)assert.doesNotMatch(await page.locator('#editor').innerText(),/请选择至少一个模型/);
  assert.equal(await page.locator('#editor input[type=number]').isVisible(),mode===2);assert.ok(await page.locator('#editor .primary').isDisabled());
 }
 await click(page.locator('#editor'),'去接入供应商');await page.waitForURL(/#providers\/add$/);mode=3;
 await page.locator('nav a[href="#accounts"]').click();await click(page,'继续账号授权');await page.locator('#editor .grants').waitFor();
 assert.equal(await page.locator('#editor input').first().inputValue(),'草稿');assert.equal(await page.locator('#editor .grants :checked').count(),0);
 await page.locator('#editor .grants input').first().check();assert.match(await page.locator('#editor').innerText(),/授权 1 个模型.*共享/);
 await open(page,'accounts/edit/team-0','#editor input');await page.locator('#editor input').first().fill('未保存');await click(page.locator('#editor'),'重置密码');
 assert.match(await page.locator('#question').innerText(),/丢弃.*失效.*API Key/);await click(page.locator('#confirmation'),'取消');assert.equal(await page.locator('#editor input').first().inputValue(),'未保存');
});
test('only settled usage can exhaust a quota, refresh reflects releases and a new day',async t=>{
 const page=await pageFor(t);let used,held;
 await transform(page,'/api/accounts',data=>Object.assign(data.accounts[0],{used,held}));
 for([used,held] of [[16500,83500],[16500,85000],[16500,0],[100000,0],[0,0]]){
  await open(page,'accounts','.quota');const first=row(page),text=await first.innerText();
  assert.equal(text.includes('今日额度已用完'),used>=100000);
  assert.equal(text.includes('待结算'),held>0);
  assert.equal(await first.locator('progress').evaluate(n=>n.value),Math.max(0,100000-used-held));
 }
});
test('internet-only creation, edits and rotation have distinct effects on unsaved fields',async t=>{
 const page=await pageFor(t),sent=[];
 await transform(page,'/api/accounts',(data,body)=>{
  if(body)sent.push(body);
  else{data.models=[];data.providers={}}
 });
 await open(page,'accounts/new','#editor input');const editor=page.locator('#editor');
 await editor.locator('input').first().fill('独立');await click(editor,'允许使用模型');await click(editor,'先创建仅上网账号');
 await click(editor,'创建并生成个人密码');await page.locator('.pass').waitFor();await page.locator('#close').click();
 assert.deepEqual(sent[0],{action:'create',name:'独立',wifi:true,models:[],limit:0});
 const last=page.locator('#people>.item').last();await last.getByText('独立').waitFor();
 await last.getByRole('button',{name:/权限与额度/}).click();await editor.locator('input').first().fill('已保存');await click(editor,'保存权限与额度');
 await last.getByText('已保存').waitFor();assert.equal(await page.locator('.pass').isVisible(),false);
 await last.getByRole('button',{name:/权限与额度/}).click();await editor.locator('input').first().fill('放弃');await click(editor,'重置密码');await confirm(page,'丢弃修改并重置密码');
 await page.locator('.pass').waitFor();assert.deepEqual(sent.map(x=>x.action),['create','edit','rotate']);
 assert.equal(sent[2].name,undefined);assert.match(await last.innerText(),/已保存/);
});
test('English actions fit phone and desktop widths',async t=>{
 const page=await pageFor(t,'en-US');
 for(const width of [390,1200]){
  await page.setViewportSize({width,height:850});
  for(const [hash,selector,text] of [['accounts','.connections','Access and quota'],['devices','tbody tr','View connection'],['accounts/new','#editor input','Create and generate']]){
   await open(page,hash,selector);assert.ok((await page.locator('main').ariaSnapshot()).includes(text));assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
   if(process.env.HOLDERS_SHOTS)await page.screenshot({path:process.env.HOLDERS_SHOTS+'/'+width+'-'+hash.replace('/','-')+'.png'});
  }
 }
});
test('collapsed providers identify duplicate names and distinguish switches without repeating unique endpoints',async t=>{
 for(const locale of ['zh-CN','en-US']){
  const page=await pageFor(t,locale);
  let repeat=false;
  await transform(page,'/api/accounts',data=>{
   const ids=Object.keys(data.providers);
   for(const [i,id] of ids.entries()){
    data.catalog[id].name=i<2?'Test':'Other';
    data.catalog[id].url='https://example.invalid/v1/'+(repeat?0:i);
   }
  });
  for(repeat of [false,true]){
   await open(page,'providers','.supplierInfo');
   const names=page.locator('.supplierName'),switches=page.locator('.supplier .switch');
   assert.equal(await names.count(),3);
   assert.equal(await names.last().innerText(),'Other');
   assert.equal(await page.locator('.supplierInfo[aria-expanded=true]').count(),0);
   assert.equal(new Set(await switches.evaluateAll(els=>els.map(el=>el.getAttribute('aria-label').split(' · ').slice(0,-1).join(' · ')))).size,3);
   for(const width of [320,390,1024,1248]){
    await page.setViewportSize({width,height:810});
    assert.equal(new Set(await names.allInnerTexts()).size,3);
    assert.ok(await names.evaluateAll(els=>els.every(el=>el.scrollWidth<=el.clientWidth+1)));
   }
   await page.locator('.supplierInfo').last().click();
   assert.ok((await page.locator('.supplierDetails').last().innerText()).includes('https://example.invalid/v1/'+(repeat?0:2)));
  }
 }
});
