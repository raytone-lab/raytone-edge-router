'use strict';
const {test,before,after}=require('node:test');
const assert=require('node:assert/strict');
const launchBrowser=require('../../tools/browser.cjs');
const server=require('./preview.cjs');
let browser,url,visit=0;
before(async()=>{
 await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
 url='http://127.0.0.1:'+server.address().port;
 browser=await launchBrowser();
});
after(async()=>{await browser?.close();server.close()});
async function pageFor(t,locale='zh-CN',width=1200){
 const page=await browser.newPage({locale,viewport:{width,height:900},reducedMotion:'reduce'});
 t.after(()=>page.close());page.setDefaultTimeout(3000);
 await page.route('**/*',route=>route.request().url().startsWith(url+'/')?route.continue():route.abort());
 await page.request.post(url+'/api/reset',{headers:{'X-Edge-Console':'1'},data:{}});
 return page;
}
async function open(page,hash,selector){
 visit++;
 await page.goto(url+'/?case='+visit+'#'+hash);
 await page.locator(selector).first().waitFor();
}
async function transform(page,path,modify){
 await page.route(url+path,async route=>{
  if(route.request().method()!=='GET')return route.continue();
  const response=await route.fetch(),json=await response.json();
  modify(json,route.request());
  await route.fulfill({response,json});
 });
}
test('account rows keep four clear columns and balanced spacing across languages and widths',async t=>{
 for(const locale of ['zh-CN','en']){
  const page=await pageFor(t,locale,1280);
  await open(page,'accounts','#people>.item');
  const setup=page.locator('.agentSetup');
  assert.equal(await setup.locator('#endpoint').isVisible(),false);
  await setup.locator('summary').press('Enter');
  assert.equal(await setup.locator('#endpoint').isVisible(),true);
  assert.equal(await setup.locator('#copyUrl').isVisible(),true);
  await setup.locator('summary').click();
  const expectedActions=locale==='en'?'Access and quota':'权限与额度';
  const expectedMore=locale==='en'?'More actions':'更多操作';
  for(const width of [1280,1024,1001,1000,941,940,768,701,700,600,390,320]){
   await page.setViewportSize({width,height:900});
   await page.waitForFunction(w=>innerWidth===w,width);
   const result=await page.evaluate(()=>{
    const rect=element=>{const r=element.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,width:r.width,height:r.height}};
    const overlaps=(a,b)=>Math.min(a.right,b.right)-Math.max(a.left,b.left)>1&&Math.min(a.bottom,b.bottom)-Math.max(a.top,b.top)>1;
    return {
     scrollWidth:document.documentElement.scrollWidth,
     innerWidth,
     rows:[...document.querySelectorAll('#people>.item')].map(row=>{
      const person=row.querySelector('.person'),permissions=row.querySelector('.permissions'),quota=row.querySelector('.quota'),actions=row.querySelector('.actions');
      const more=actions.querySelector('details.more');
      const rects={row:rect(row),person:rect(person),permissions:rect(permissions),quota:rect(quota),actions:rect(actions)};
      return {
       id:row.dataset.account,
       personButtons:[...person.querySelectorAll('button')].map(node=>node.dataset.focus),
       actionsChildren:[...actions.children].map(node=>node.tagName),
       actionLabel:actions.children[0].innerText,
       moreLabel:more.querySelector('summary').innerText,
       accessButtons:[...permissions.querySelectorAll('button')].map(node=>node.dataset.focus),
       hasQuota:quota.classList.contains('noLimit')||!!quota.querySelector('progress'),
       historyInFold:!!row.querySelector('.deviceFold .historyLink'),
       historyOutside:!!row.querySelector('.person .historyLink,.permissions .historyLink,.actions .historyLink'),
       overlaps:[['person','permissions'],['person','quota'],['person','actions'],['permissions','quota'],['permissions','actions'],['quota','actions']].filter(([first,second])=>overlaps(rects[first],rects[second])),
       rects
      };
     })
    };
   });
   assert.ok(result.scrollWidth<=result.innerWidth,`${locale} ${width} horizontal overflow`);
   assert.equal(result.rows.length,3);
   for(const row of result.rows){
    assert.deepEqual(row.personButtons,['connections'],`${locale} ${width} ${row.id} person controls`);
    assert.deepEqual(row.actionsChildren,['BUTTON','DETAILS'],`${locale} ${width} ${row.id} actions`);
    assert.equal(row.actionLabel,expectedActions);
    assert.equal(row.moreLabel,expectedMore);
    assert.ok(row.accessButtons.every(name=>name==='models'));
    assert.equal(row.hasQuota,true);
    assert.equal(row.historyInFold,true);
    assert.equal(row.historyOutside,false);
    assert.deepEqual(row.overlaps,[],`${locale} ${width} ${row.id} overlap`);
    const rowBox=row.rects.row;
    for(const key of ['person','permissions','quota','actions']){
     const box=row.rects[key];
     assert.ok(box.width>20&&box.height>10,`${locale} ${width} ${row.id} ${key} visible`);
     assert.ok(box.left>=-1&&box.right<=width+1,`${locale} ${width} ${row.id} ${key} horizontal bounds`);
     assert.ok(box.top>=rowBox.top-1&&box.bottom<=rowBox.bottom+1,`${locale} ${width} ${row.id} ${key} vertical bounds`);
    }
    if(width>940){
     assert.ok(row.rects.person.right<=row.rects.permissions.left+1);
     assert.ok(row.rects.permissions.right<=row.rects.quota.left+1);
     assert.ok(row.rects.quota.right<=row.rects.actions.left+1);
     const centers=['person','permissions','quota','actions'].map(key=>(row.rects[key].top+row.rects[key].bottom)/2);
     assert.ok(Math.max(...centers)-Math.min(...centers)<30,`${locale} ${width} ${row.id} single row alignment`);
    }else if(width>700){
     assert.ok(row.rects.person.right<=row.rects.permissions.left+1);
     assert.ok(row.rects.quota.right<=row.rects.actions.left+1);
     assert.ok(row.rects.quota.top>=row.rects.person.bottom-1);
     const topCenter=(row.rects.person.top+row.rects.person.bottom)/2,targetCenter=(row.rects.permissions.top+row.rects.permissions.bottom)/2;
     assert.ok(Math.abs(topCenter-targetCenter)<6,`${locale} ${width} ${row.id} top row alignment`);
    }else{
     assert.ok(row.rects.person.bottom<=row.rects.permissions.top+1);
     assert.ok(row.rects.permissions.bottom<=row.rects.quota.top+1);
     assert.ok(row.rects.quota.bottom<=row.rects.actions.top+1);
    }
   }
   if(width<=390){
    const row=page.locator('#people>.item').first();
    await row.locator('details.more>summary').click();
    const panel=row.locator('.morePanel');
    await panel.waitFor();
    const box=await panel.boundingBox();
    assert.ok(box.x>=-1&&box.x+box.width<=width+1,`${locale} ${width} more panel bounds`);
    assert.ok((await panel.locator('button').count())>=3);
    await panel.locator('button').first().focus();
    await page.keyboard.press('Escape');
    assert.equal(await panel.isVisible(),false);
    assert.equal(await row.locator('summary').evaluate(el=>el===document.activeElement),true);
   }
  }
 }
});
test('low-frequency actions live in labeled more while connection history lives inside the device fold',async t=>{
 const page=await pageFor(t,'zh-CN',1200),sent=[];
 page.on('request',request=>{if(request.method()==='POST')sent.push(request.postDataJSON())});
 await open(page,'accounts','#people>.item');
 const first=page.locator('#people>.item[data-account="team-0"]');
 for(const label of ['查看密码','用量','停用账号','查看连接记录']){
  assert.equal(await first.locator('details.more').evaluate((element,text)=>element.open&&element.innerText.includes(text),label),false,label);
 }
 assert.equal(await first.locator('[data-focus="reveal"]').isVisible(),false);
 await first.locator('details.more>summary').click();
 assert.deepEqual(await first.locator('.morePanel button').allInnerTexts(),['查看密码','用量','停用账号']);
 await first.locator('[data-focus="reveal"]').click();
 await page.locator('#dialog .pass').waitFor();
 assert.match(await page.locator('#dialog .pass').innerText(),/^Demo-/);
 assert.match(await page.locator('#dialog').innerText(),/复制密码/);
 assert.ok(sent.some(body=>body?.action==='reveal'&&body.id==='team-0'));
 await page.locator('#close').click();
 const last=page.locator('#people>.item[data-account="team-2"]');
 assert.match(await last.locator('.connections').innerText(),/0 台在线/);
 assert.equal(await last.locator('.deviceFold').evaluate(element=>element.inert),true);
 await last.locator('.connections').click();
 assert.equal(await last.locator('.deviceFold').evaluate(element=>element.inert),false);
 assert.match(await last.locator('.deviceFold').innerText(),/当前没有在线设备/);
 await last.locator('.deviceFold .historyLink').click();
 await page.locator('#editor .item').first().waitFor();
 assert.match(await page.locator('#detail h1').innerText(),/访客 · 连接记录/);
});
test('disabled, unsynced, unsettled, paused and unknown states stay visible without equating authorization to callable models',async t=>{
 const page=await pageFor(t,'zh-CN',1200);
 let mode='';
 await transform(page,'/api/accounts',(json,request)=>{
  const target=json.accounts.find(item=>item.policy.id==='team-0');
  if(mode==='disabled')target.policy.wifi=false;
  if(mode==='pending')target.synced=false;
  if(mode==='settled')Object.assign(target,{used:16500,held:85000});
  if(mode==='paused')for(const key in json.providerEnabled)json.providerEnabled[key]=false;
  if(mode==='unknown')delete json.providerEnabled;
  if(mode==='removable'){target.policy.wifi=false;target.removable=true}
 });
 const cases=[
  ['disabled',/已停用/,'重新启用'],
  ['pending',/授权待同步/],
  ['settled',/待结算/],
  ['paused',/没有已启用的授权来源/],
  ['unknown',/供应商状态未知/]
 ];
 for(const [name,pattern,moreLabel] of cases){
  mode=name;
  await open(page,'accounts','#people>.item');
  const first=page.locator('#people>.item[data-account="team-0"]');
  assert.match(await first.locator('.permissions').innerText(),pattern,name);
  assert.ok(await first.locator('.permissions .alert').count()>0,name);
  assert.equal(await first.locator('.modelCount').innerText(),'已授权 2 个模型',name);
  if(moreLabel){
   await first.locator('details.more>summary').click();
   assert.ok((await first.locator('.morePanel').innerText()).includes(moreLabel),name);
  }
 }
 mode='removable';
 await open(page,'accounts','#people>.item');
 const target=page.locator('#people>.item[data-account="team-0"]');
 await target.locator('details.more>summary').click();
 assert.deepEqual(await target.locator('.morePanel button').allInnerTexts(),['查看密码','用量','重新启用','永久删除']);
 assert.equal(await target.locator('.morePanel .danger').count(),1);
 await target.locator('[data-focus="remove"]').click();
 await page.locator('#confirmation').waitFor();
 assert.match(await page.locator('#confirmation button[value=ok]').innerText(),/永久删除/);
 assert.match(await page.locator('#question').innerText(),/设计组/);
 await page.locator('#confirmation button[value=cancel]').click();
});
test('background refresh keeps the open more panel, focus and actions on the same account after reordering',async t=>{
 const page=await pageFor(t,'zh-CN',1200);
 let reordered=false;
 await page.route(url+'/api/accounts',async route=>{
  if(route.request().method()!=='GET')return route.continue();
  const response=await route.fetch(),json=await response.json();
  if(reordered){
   json.accounts.reverse();
   json.accounts.find(item=>item.policy.id==='team-0').used=42000;
  }
  await route.fulfill({response,json});
 });
 await open(page,'accounts','#people>.item');
 const first=page.locator('#people>.item[data-account="team-0"]');
 await first.locator('details.more>summary').click();
 await first.locator('[data-focus="usage"]').focus();
 assert.equal(await first.locator('details.more').evaluate(element=>element.open),true);
 reordered=true;
 await page.waitForFunction(()=>typeof loadPage==='function');
 await page.evaluate(()=>loadPage());
 await page.waitForFunction(()=>document.querySelector('#people>.item')?.dataset.account==='team-2');
 const state=await page.evaluate(()=>{
  const row=document.querySelector('#people>.item[data-account="team-0"]');
  const active=document.activeElement;
  return {
   first:document.querySelector('#people>.item').dataset.account,
   open:row.querySelector('details.more').open,
   focusAccount:active.closest('#people .item')?.dataset.account,
   focusKey:active.dataset.focus
  };
 });
 assert.deepEqual(state,{first:'team-2',open:true,focusAccount:'team-0',focusKey:'usage'});
 await first.locator('[data-focus="toggle"]').click();
 await page.locator('#confirmation').waitFor();
 assert.match(await page.locator('#question').innerText(),/设计组.*2 台/);
 await page.locator('#confirmation button[value=cancel]').click();
});
