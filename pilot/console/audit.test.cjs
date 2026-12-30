'use strict';
const {test,before,after}=require('node:test');
const assert=require('node:assert/strict');
const http=require('node:http');
const fs=require('node:fs');
const path=require('node:path');
const launchBrowser=require('../../tools/browser.cjs');
const DAY='2026-12-22';
const TODAY=Date.parse('2026-12-22T10:00:00+08:00')/1000;
const YESTERDAY=Date.parse('2026-12-21T23:55:00+08:00')/1000;
let server,browser,baseUrl;
function shanghaiDay(at){return new Date((at+28800)*1000).toISOString().slice(0,10)}
function stamp(at){return new Date(at*1000).toLocaleString('zh-CN',{hour12:false,timeZone:'Asia/Shanghai'})}
function call(overrides={}){
 return {row:10,id:'call-default',account:'design-account',device:'designdevice1',session:'DS1',model:'demo/model',at:TODAY,held:0,used:100,status:'settled',code:200,day:DAY,...overrides};
}
function account(id,name,overrides={}){
 return {policy:{id,name,models:['demo/model'],limit:100000,wifi:true,revision:1},requests:1,used:0,held:0,synced:true,...overrides};
}
function state(overrides={}){
 const calls=overrides.calls||[
  call({row:2,id:'req-rd',account:'rd-account',device:'rddevice',session:'RD1',used:77,at:TODAY+60,day:DAY}),
  call({row:1,id:'req-design',account:'design-account',device:'designdevice1',session:'DS1',used:3210,at:TODAY,day:DAY})
 ];
 const sessions=overrides.sessions||[
  {id:'DS1',account:'design-account',device:'abcdef123456',name:'MacBook Pro',band:'5 GHz',start:YESTERDAY-300,end:YESTERDAY+900,used:3210},
  {id:'DS2',account:'design-account',device:'fedcba654321',name:'iPad Air',band:'2.4 GHz',start:TODAY-3600,end:0,used:150}
 ];
 return {
  defaultLimit:100000,maxProviderModels:128,day:DAY,url:'http://127.0.0.1/v1',wireless:true,ap:[],
  accounts:[account('design-account','设计组',{requests:12,used:10580,held:500}),account('rd-account','研发组',{requests:1,used:77,held:0})],
  calls,sessions,catalog:{},presets:[],providers:{},providerEnabled:{},keyPools:{},models:[],
  ...overrides
 };
}
function selectCalls(data,body){
 return data.calls.filter(item=>(!body.id||item.account===body.id)&&(!body.session||item.session===body.session)&&(!body.day||(item.day||shanghaiDay(item.at))===body.day)&&(!body.before||item.row<body.before)).sort((a,b)=>b.row-a.row).slice(0,100);
}
function fulfill(route,data,status=200){
 return route.fulfill({status,contentType:'application/json',body:JSON.stringify(data)});
}
async function waitUntil(fn,label,timeout=5000){
 const end=Date.now()+timeout;
 while(Date.now()<end){
  try{const value=await fn();if(value)return value}catch{}
  await new Promise(resolve=>setTimeout(resolve,10));
 }
 throw Error('Timed out: '+label);
}
async function waitText(page,selector,text){
 await page.waitForFunction(({selector,text})=>(document.querySelector(selector)?.textContent||'').includes(text),{selector,text});
}
async function waitCount(page,selector,count){
 await page.waitForFunction(({selector,count})=>document.querySelectorAll(selector).length===count,{selector,count});
}
async function openApp(t,options={}){
 const context=await browser.newContext({locale:options.locale||'zh-CN',viewport:options.viewport||{width:390,height:844},reducedMotion:options.reducedMotion||'reduce'});
 const page=await context.newPage();
 page.setDefaultTimeout(5500);
 const data=options.state||state();
 const requests=[];
 let responder=options.responder||null;
 await page.route('**/api/accounts',async route=>{
  const request=route.request();
  if(request.method()==='GET')return fulfill(route,data);
  let body={};
  try{body=request.postDataJSON()}catch{}
  if(body.action==='audit'){
   const entry={body,fulfilled:false};
   entry.wait=new Promise(resolve=>{entry.release=resolve});
   entry.respond=async(response,status=200)=>{
    if(entry.fulfilled)return;
    entry.fulfilled=true;
    try{await fulfill(route,response,status)}catch{}
    entry.release();
   };
   requests.push(entry);
   if(responder){await responder(entry);await entry.wait;return}
   return entry.respond({calls:selectCalls(data,body)});
  }
  if(body.action==='sessions')return fulfill(route,{sessions:data.sessions.filter(item=>item.account===body.id)});
  if(body.action==='fetch-models')return fulfill(route,{preview:'draft',counts:[1],offers:data.catalog['rb-openai']?.models||[],models:data.catalog['rb-openai']?.models||[]});
  if(body.action==='providers')return fulfill(route,{ok:true});
  return fulfill(route,{ok:true});
 });
 await page.goto(baseUrl+'/'+(options.hash||'#audit'));
 if(options.ready)await options.ready(page);
 t.after(()=>context.close());
 return {context,page,requests,data,setResponder:fn=>{responder=fn}};
}
async function recordTexts(page){return page.$$eval('#bills .item',items=>items.map(item=>item.textContent))}
function deferredQueue(){
 const queue=[];
 return {responder:async entry=>{queue.push(entry)},queue,async next(){return waitUntil(()=>queue.length?queue.shift():null,'queued audit request')}};
}
before(async()=>{
 server=http.createServer((request,response)=>{
  const url=new URL(request.url,'http://127.0.0.1');
  let file=url.pathname==='/'?'/index.html':url.pathname;
  if(!/^\/(index\.html|app\.js|app\.css|tokens\.css|i18n\.js|uplinks\.js|favicon\.svg|logos\/[\w.-]+\.svg)$/.test(file)){response.writeHead(404);response.end();return}
  fs.readFile(path.join(__dirname,file),(error,content)=>{
   if(error){response.writeHead(404);response.end();return}
   const type={html:'text/html',css:'text/css',js:'text/javascript',svg:'image/svg+xml'}[file.split('.').pop()];
   response.setHeader('Content-Type',type+'; charset=utf-8');
   response.setHeader('Cache-Control','no-store');
   if(file==='/index.html')return response.end(content.toString('utf8').replace('<html lang="zh-CN">','<html lang="zh-CN" data-demo>'));
   response.end(content);
  });
 });
 await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
 baseUrl='http://127.0.0.1:'+server.address().port;
 browser=await launchBrowser();
});
after(async()=>{
 await browser?.close();
 await new Promise(resolve=>server?.close(resolve));
});
test('audit scope switches clear old rows immediately and ignore late or failed responses',async t=>{
 const first=call({row:10,id:'req-design-loaded',account:'design-account',session:'DS1',used:3210});
 const rd=call({row:20,id:'req-rd-loaded',account:'rd-account',device:'rddevice',session:'RD1',used:77});
 const app=await openApp(t,{hash:'#audit',state:state({calls:[call({row:30,id:'req-initial-design',account:'design-account',session:'DS1'}),call({row:29,id:'req-initial-rd',account:'rd-account',device:'rddevice',session:'RD1'})]})});
 const {page,requests,setResponder}=app;
 await waitCount(page,'#bills .item',2);
 const queue=deferredQueue();
 setResponder(queue.responder);
 await page.click('#daily .usageRow[value="design-account"]');
 let immediate=await page.evaluate(()=>({
  bills:document.querySelector('#bills').textContent,
  items:document.querySelectorAll('#bills .item').length,
  filter:document.querySelector('#filter').value,
  design:document.querySelector('.usageRow[value="design-account"]').getAttribute('aria-pressed'),
  rd:document.querySelector('.usageRow[value="rd-account"]').getAttribute('aria-pressed'),
  scope:document.querySelector('#scope').getAttribute('aria-label'),
  hash:location.hash,
  decoded:decodeURIComponent(location.hash)
 }));
 assert.equal(immediate.bills,'正在加载设计组的请求…');
 assert.equal(immediate.items,0);
 assert.equal(immediate.filter,'design-account');
 assert.equal(immediate.design,'true');
 assert.equal(immediate.rd,'false');
 assert.equal(immediate.scope,'设计组 · 全部日期 · 上海时间');
 assert.match(immediate.hash,/account=design-account/);
 assert.equal(immediate.decoded.includes('设计组'),false);
 const designRequest=await queue.next();
 assert.equal(designRequest.body.id,'design-account');
 assert.equal(designRequest.body.session,'');
 assert.equal(designRequest.body.day,'');
 await designRequest.respond({calls:[first]});
 await waitText(page,'#bills','req-design-loaded');
 assert.deepEqual((await recordTexts(page)).every(text=>text.includes('设计组')&&!text.includes('研发组')),true);
 setResponder(queue.responder);
 await page.selectOption('#filter','rd-account');
 assert.equal(await page.locator('#scope').getAttribute('aria-label'),'研发组 · 全部日期 · 上海时间');
 assert.equal(await page.locator('#bills').textContent(),'正在加载研发组的请求…');
 assert.equal(await page.locator('#bills .item').count(),0);
 const rdFailed=await queue.next();
 assert.equal(rdFailed.body.id,'rd-account');
 await rdFailed.respond({error:'invalid'},500);
 await waitText(page,'#bills','暂时无法读取研发组的请求 · 重试');
 assert.equal(await page.locator('#filter').inputValue(),'rd-account');
 assert.equal(await page.locator('#scope').getAttribute('aria-label'),'研发组 · 全部日期 · 上海时间');
 assert.equal(await page.locator('#bills .item').count(),0);
 await page.click('#bills .billRetry');
 assert.equal(await page.locator('#bills').textContent(),'正在加载研发组的请求…');
 const rdRetry=await queue.next();
 assert.equal(rdRetry.body.id,'rd-account');
 await rdRetry.respond({calls:[rd]});
 await waitText(page,'#bills','req-rd-loaded');
 assert.deepEqual((await recordTexts(page)).every(text=>text.includes('研发组')),true);
 setResponder(queue.responder);
 await page.selectOption('#filter','design-account');
 const staleDesign=await queue.next();
 assert.equal(staleDesign.body.id,'design-account');
 assert.equal(await page.locator('#bills').textContent(),'正在加载设计组的请求…');
 await page.selectOption('#filter','rd-account');
 const freshRd=await queue.next();
 assert.equal(freshRd.body.id,'rd-account');
 await staleDesign.respond({calls:[first]});
 await new Promise(resolve=>setTimeout(resolve,30));
 assert.equal(await page.locator('#bills').textContent(),'正在加载研发组的请求…');
 assert.equal(await page.locator('#bills .item').count(),0);
 await freshRd.respond({calls:[rd]});
 await waitText(page,'#bills','req-rd-loaded');
 assert.deepEqual((await recordTexts(page)).every(text=>text.includes('研发组')&&!text.includes('设计组')),true);
 await page.selectOption('#filter','design-account');
 const failedStale=await queue.next();
 await page.selectOption('#filter','rd-account');
 const liveRd=await queue.next();
 assert.equal(failedStale.body.id,'design-account');
 assert.equal(liveRd.body.id,'rd-account');
 await failedStale.respond({error:'invalid'},500);
 await new Promise(resolve=>setTimeout(resolve,30));
 assert.equal(await page.locator('#scope').getAttribute('aria-label'),'研发组 · 全部日期 · 上海时间');
 assert.equal((await page.locator('#bills').textContent()).includes('暂时无法读取'),false);
 await liveRd.respond({calls:[rd]});
 await waitText(page,'#bills','req-rd-loaded');
 await page.selectOption('#filter','design-account');
 const empty=await queue.next();
 await empty.respond({calls:[]});
 await waitText(page,'#bills','当前筛选范围内没有模型请求。');
 assert.equal(await page.locator('#scope').getAttribute('aria-label'),'设计组 · 全部日期 · 上海时间');
 assert.equal(await page.locator('#bills .item').count(),0);
 assert.ok(requests.length>=8);
});
test('audit pagination keeps same-scope rows and retries a failed next page',async t=>{
 const calls=Array.from({length:200},(_,index)=>call({row:200-index,id:'page-row-'+index,account:'design-account',session:'DS1',used:1,day:DAY}));
 const app=await openApp(t,{hash:'#audit/account/design-account',state:state({calls})});
 const {page,requests,setResponder}=app;
 await waitCount(page,'#bills .item',100);
 assert.equal(await page.locator('#more').isVisible(),true);
 const queue=deferredQueue();
 setResponder(queue.responder);
 await page.click('#more');
 assert.equal(await page.locator('#bills .item').count(),100);
 assert.equal(await page.locator('#billStatus').textContent(),'正在加载更多…');
 const next=await queue.next();
 assert.equal(next.body.before,101);
 assert.equal(next.body.id,'design-account');
 await next.respond({calls:calls.slice(100).map((item,index)=>({...item,row:100-index}))});
 await waitCount(page,'#bills .item',200);
 assert.equal(await page.locator('#billStatus').textContent(),'');
 const firstPage=await page.locator('#bills .item').count();
 await page.click('#more');
 const failed=await queue.next();
 assert.equal(failed.body.before,1);
 assert.equal(await page.locator('#bills .item').count(),firstPage);
 await failed.respond({error:'invalid'},500);
 await waitText(page,'#billStatus','暂时无法读取设计组的请求 · 重试');
 assert.equal(await page.locator('#bills .item').count(),firstPage);
 await page.click('#billStatus .billRetry');
 const retry=await queue.next();
 assert.equal(retry.body.before,1);
 await retry.respond({calls:[]});
 await page.waitForFunction(()=>!document.querySelector('#scope').hasAttribute('aria-busy'));
 assert.equal(await page.locator('#bills .item').count(),firstPage);
 assert.equal(await page.locator('#more').isVisible(),false);
 assert.equal(await page.locator('#billStatus').textContent(),'');
 assert.ok(requests.length>=3);
});
test('session audit shows the real connection total and time range before the account daily total',async t=>{
 const ds2Calls=Array.from({length:150},(_,index)=>call({row:249-index,id:'ds2-row-'+index,account:'design-account',device:'fedcba654321',session:'DS2',used:1,at:TODAY+300+index,day:DAY}));
 const ds1Calls=[
  call({row:400,id:'ds1-midnight-before',account:'design-account',device:'abcdef123456',session:'DS1',used:1000,at:YESTERDAY,day:'2026-12-21'}),
  call({row:399,id:'ds1-after-midnight',account:'design-account',device:'abcdef123456',session:'DS1',used:2210,at:YESTERDAY+900,day:DAY}),
  call({row:398,id:'ds1-pending',account:'design-account',device:'abcdef123456',session:'DS1',used:0,held:500,status:'pending',code:0,at:YESTERDAY+910,day:DAY})
 ];
 const data=state({calls:[...ds1Calls,...ds2Calls],sessions:[
  {id:'DS1',account:'design-account',device:'abcdef123456',name:'MacBook Pro',band:'5 GHz',start:YESTERDAY-300,end:YESTERDAY+900,used:3210},
  {id:'DS2',account:'design-account',device:'fedcba654321',name:'iPad Air',band:'2.4 GHz',start:TODAY-3600,end:0,used:150}
 ]});
 const app=await openApp(t,{hash:'#accounts/sessions/design-account',state:data});
 const {page,requests}=app;
 await page.waitForSelector('#editor .item');
 await page.locator('#editor .item').filter({hasText:'ABCDEF'}).locator('button').first().click();
 await waitCount(page,'#bills .item',3);
 await page.waitForSelector('#sessionSummaryBody .item');
 assert.equal((await page.locator('#audit h1').textContent()).includes('设计组 · 本次连接'),true);
 assert.equal(await page.locator('#auditTitleBar').isVisible(),true);
 const summary=await page.locator('#sessionSummaryBody').textContent();
 assert.equal(summary.includes(stamp(YESTERDAY-300)),true);
 assert.equal(summary.includes(stamp(YESTERDAY+900)),true);
 assert.equal(summary.includes('2026/12/21'),true);
 assert.equal(summary.includes('2026/12/22'),true);
 assert.equal(summary.includes('ABCDEF'),true);
 assert.equal(summary.includes('5 GHz'),true);
 assert.equal(await page.locator('#sessionSummaryBody [data-tokens]').getAttribute('data-tokens'),'3210');
 assert.equal(await page.locator('#sessionSummaryBody [data-tokens]').textContent(),'3.21K');
 assert.equal(await page.locator('#usageHeading').textContent(),'账号今日合计 · 所有设备');
 assert.equal((await page.locator('#usageDay').textContent()).includes(DAY),true);
 assert.equal(await page.locator('#daily .usageRow').count(),1);
 const dailyTokens=await page.$$eval('#daily [data-tokens]',nodes=>nodes.map(node=>node.dataset.tokens));
 assert.equal(dailyTokens.includes('10580'),true);
 assert.equal(dailyTokens.includes('500'),true);
 assert.equal(await page.locator('#scope').textContent(),'设计组 · 本次连接');
 const pending=page.locator('#bills .item').filter({hasText:'ds1-pending'});
 assert.equal((await pending.textContent()).includes('预留'),true);
 assert.equal(await pending.locator('[data-tokens]').getAttribute('data-tokens'),'500');
 const sessionRequest=requests.find(entry=>entry.body.session==='DS1');
 assert.equal(sessionRequest.body.id,'design-account');
 assert.equal(sessionRequest.body.day,'');
 await page.evaluate(()=>{location.hash='#audit/account/design-account/DS2'});
 await waitUntil(async()=>{
  const text=await page.locator('#sessionSummaryBody [data-tokens]').getAttribute('data-tokens').catch(()=>null);
  return text==='150';
 },'DS2 summary');
 await waitCount(page,'#bills .item',100);
 assert.equal(await page.locator('#sessionSummaryBody').textContent().then(text=>text.includes('FEDCBA')),true);
 assert.equal(await page.locator('#daily .usageRow').count(),1);
 assert.equal(await page.locator('#more').isVisible(),true);
 const ds2Request=requests.find(entry=>entry.body.session==='DS2');
 assert.equal(ds2Request.body.id,'design-account');
 assert.equal(ds2Request.body.day,'');
 assert.equal((await page.locator('#audit h1').textContent()).includes('设计组 · 本次连接'),true);
});
test('usage figures and the no-quota mark share their heading edges in both number modes',async t=>{
 const data=state();
 const guest=account('guest','Guest');
 guest.policy.limit=0;
 guest.policy.models=[];
 data.accounts.push(guest);
 for(const locale of ['zh-CN','en']){
  const {page}=await openApp(t,{locale,state:data});
  await waitCount(page,'.usageRow',data.accounts.length);
  for(const width of [320,390]){
   await page.setViewportSize({width,height:900});
   assert.ok(await page.locator('.usageRow').evaluateAll(rows=>rows.every(row=>row.offsetHeight<=120&&row.scrollWidth<=row.clientWidth)),`${locale} ${width} compact mobile usage`);
  }
  for(const width of [672,768,1024,1280,1440]){
   await page.setViewportSize({width,height:900});
   for(const mode of ['compact','exact']){
    const errors=await page.evaluate(()=>{
     const text=document.createRange();
     function edge(element,index){
      text.selectNodeContents(element);
      const rect=text.getBoundingClientRect();
      return index===0||index===5?rect.left:rect.right;
     }
     const headers=Array.from(document.querySelectorAll('.usageHead span'),edge);
     const errors=[];
     for(const row of document.querySelectorAll('.usageRow')){
      Array.from(row.children).forEach((cell,index)=>{
       const x=edge(cell.querySelector('.quotaLabel')||cell,index);
       if(Math.abs(x-headers[index])>1)errors.push([row.value,index,x,headers[index]]);
      });
      if(innerWidth>=1056&&row.offsetHeight>48)errors.push([row.value,'height',row.offsetHeight]);
     }
     return errors;
    });
    assert.deepEqual(errors,[],`${locale} ${width} ${mode}`);
    await page.locator('#audit .tokenSwitch').click();
   }
  }
 }
});
test('audit lists keep full-width rows with matching content insets across widths and languages',async t=>{
 for(const locale of ['zh-CN','en-US']){
  const {page}=await openApp(t,{locale,state:state(),hash:'#audit'});
  await waitCount(page,'#bills .item',2);
  for(const width of [320,390,620,768,1024,1440]){
   await page.setViewportSize({width,height:900});
   const offsets=await page.evaluate(()=>{
    const rect=node=>node.getBoundingClientRect();
    const pane=rect(document.querySelector('#audit'));
    const issues=[];
    const inset=innerWidth<=620?8:innerWidth<1056?12:16;
    const check=(label,row,first,last)=>{
     const box=rect(row),left=rect(first);
     if(!box.width)return;
     const right=last?rect(last).right:box.right-parseFloat(getComputedStyle(row).paddingRight);
     const container=row.closest('#bills')?rect(document.querySelector('#bills')):pane;
     for(const [kind,edge,paneEdge] of [['row-left',box.left,container.left],['row-right',box.right,container.right],['content-left',left.left,box.left+inset],['content-right',right,box.right-inset]]){
      if(Math.abs(edge-paneEdge)>0.5)issues.push([label,kind,edge,paneEdge]);
     }
    };
    for(const row of document.querySelectorAll('#daily .usageHead,#daily .usageRow')){
     check(row.className,row,row.firstElementChild,row.lastElementChild);
    }
    for(const row of document.querySelectorAll('#bills .requestHead')){
     check('requestHead',row,row.firstElementChild);
    }
    for(const row of document.querySelectorAll('#bills .request>summary')){
     check('requestSummary',row,row.firstElementChild,row.querySelector('.requestExpand'));
    }
    if(Math.abs(rect(document.querySelector('#usageHeading')).left-pane.left)>0.5)issues.push(['heading']);
    if(!document.querySelector('#auditTitleBar').hidden)issues.push(['global-title-visible']);
    for(const node of [document.querySelector('.billViewport'),...document.querySelectorAll('#bills .request')]){
     if(node.scrollWidth>node.clientWidth)issues.push(['scroll',node.scrollWidth,node.clientWidth]);
    }
    return issues;
   });
   assert.deepEqual(offsets,[],`${locale} ${width}`);
  }
 }
});
test('mobile and keyboard summary activation reveals audit detail, focuses it and syncs non-sensitive filters',async t=>{
 for(const keyboard of [false,true]){
  const data=state({calls:[call({row:2,id:'req-design',account:'design-account',session:'DS1',used:3210}),call({row:1,id:'req-rd',account:'rd-account',device:'rddevice',session:'RD1',used:77})]});
  const app=await openApp(t,{hash:'#audit',state:data,viewport:{width:390,height:844},reducedMotion:'reduce'});
  const {page,setResponder}=app;
  await waitCount(page,'#bills .item',2);
  assert.equal(await page.locator('.usageRow[value="design-account"]').getAttribute('title'),'查看历次请求');
  const queue=deferredQueue();
  setResponder(queue.responder);
  if(keyboard){await page.focus('.usageRow[value="design-account"]');await page.keyboard.press('Enter')}
  else await page.click('.usageRow[value="design-account"]');
  const stateNow=await page.evaluate(()=>{
   const scope=document.querySelector('#scope').getBoundingClientRect();
   const header=document.querySelector('header').getBoundingClientRect();
   return {
    focused:document.activeElement?.id,
    scope:document.querySelector('#scope').textContent,
    bills:document.querySelector('#bills').textContent,
    actions:document.querySelector('#scopeActions').textContent,
    hash:location.hash,
    top:scope.top,
    bottom:scope.bottom,
    headerBottom:header.bottom,
    height:innerHeight
   };
  });
  assert.equal(stateNow.focused,'scope');
  assert.equal(await page.locator('#scope').getAttribute('aria-label'),'设计组 · 全部日期 · 上海时间');
  assert.equal(stateNow.scope,'上海时间');
  assert.equal(stateNow.bills,'正在加载设计组的请求…');
  assert.equal(stateNow.actions.includes('清除筛选'),true);
  assert.equal(stateNow.actions.includes('返回今日汇总'),true);
  assert.match(stateNow.hash,/account=design-account/);
  assert.equal(decodeURIComponent(stateNow.hash).includes('设计组'),false);
  assert.ok(stateNow.top>=stateNow.headerBottom-1&&stateNow.bottom<=stateNow.height,JSON.stringify(stateNow));
  const request=await queue.next();
  assert.equal(request.body.id,'design-account');
  assert.equal(request.body.day,'');
  assert.equal(request.body.session,'');
  await request.respond({calls:[call({row:2,id:'req-design',account:'design-account',session:'DS1',used:3210})]});
  await waitText(page,'#bills','req-design');
  await page.getByRole('button',{name:'返回今日汇总'}).click();
  const returned=await page.evaluate(()=>{
   const heading=document.querySelector('#usageHeading').getBoundingClientRect();
   const header=document.querySelector('header').getBoundingClientRect();
   return {focused:document.activeElement?.id,top:heading.top,bottom:heading.bottom,headerBottom:header.bottom,height:innerHeight};
  });
  assert.equal(returned.focused,'usageHeading');
  assert.ok(returned.top>=returned.headerBottom-1&&returned.bottom<=returned.height,JSON.stringify(returned));
  setResponder(null);
  await page.reload();
  await waitCount(page,'#bills .item',1);
  assert.equal(await page.locator('#filter').inputValue(),'design-account');
  assert.equal(await page.locator('#scope').getAttribute('aria-label'),'设计组 · 全部日期 · 上海时间');
  assert.equal(await page.locator('.usageRow[value="design-account"]').getAttribute('aria-pressed'),'true');
  assert.match(decodeURIComponent(await page.evaluate(()=>location.hash)),/account=design-account/);
  setResponder(queue.responder);
  await page.selectOption('#auditDate',DAY);
  assert.equal(await page.locator('#bills').textContent(),'正在加载设计组的请求…');
  assert.equal(await page.locator('#bills .item').count(),0);
  assert.equal(await page.locator('#scope').getAttribute('aria-label'),'设计组 · '+DAY+' · 上海时间');
  const dated=await queue.next();
  assert.equal(dated.body.id,'design-account');
  assert.equal(dated.body.day,DAY);
  await dated.respond({calls:[call({row:5,id:'req-design-today',account:'design-account',session:'DS1',used:3210})]});
  await waitText(page,'#bills','req-design-today');
  assert.match(await page.evaluate(()=>location.hash),new RegExp('date='+DAY));
  setResponder(null);
  await page.reload();
  await waitCount(page,'#bills .item',1);
  assert.equal(await page.locator('#auditDate').inputValue(),DAY);
  assert.equal(await page.locator('#scope').getAttribute('aria-label'),'设计组 · '+DAY+' · 上海时间');
  setResponder(queue.responder);
  await page.getByRole('button',{name:'清除筛选'}).click();
  assert.equal(await page.locator('#scope').getAttribute('aria-label'),'全部账号 · 全部日期 · 上海时间');
  assert.equal(await page.locator('#scopeActions button').count(),0);
  assert.equal(await page.locator('#filter').inputValue(),'');
  assert.equal(await page.locator('#auditDate').inputValue(),'');
  assert.equal(await page.evaluate(()=>location.hash),'#audit');
  const cleared=await queue.next();
  assert.equal(cleared.body.id,'');
  assert.equal(cleared.body.day,'');
  await cleared.respond({calls:[]});
  await waitText(page,'#bills','用个人密码连接 Wi-Fi');
 }
});
test('audit history restores filter scope and scroll position on back and forward',async t=>{
 const data=state({calls:[call({row:2,id:'req-design',account:'design-account',session:'DS1',used:3210}),call({row:1,id:'req-rd',account:'rd-account',device:'rddevice',session:'RD1',used:77})]});
 const app=await openApp(t,{hash:'#audit',state:data,viewport:{width:390,height:844},reducedMotion:'reduce'});
 const {page,setResponder}=app;
 await waitCount(page,'#bills .item',2);
 const queue=deferredQueue();
 setResponder(queue.responder);
 await page.evaluate(()=>window.scrollTo(0,180));
 await page.locator('.usageRow[value="design-account"]').evaluate(el=>el.addEventListener('click',()=>{window.__clickY=window.scrollY},{once:true,capture:true}));
 await page.click('.usageRow[value="design-account"]');
 const clickY=await page.evaluate(()=>window.__clickY);
 assert.ok(clickY>0,'saved scroll position is non-zero');
 const designRequest=await queue.next();
 await designRequest.respond({calls:[call({row:2,id:'req-design',account:'design-account',session:'DS1',used:3210})]});
 await waitText(page,'#bills','req-design');
 const detailY=await page.evaluate(()=>history.state.scrollY);
 await page.selectOption('#auditDate',DAY);
 assert.equal(await page.locator('#bills').textContent(),'正在加载设计组的请求…');
 const datedRequest=await queue.next();
 assert.equal(datedRequest.body.id,'design-account');
 assert.equal(datedRequest.body.day,DAY);
 await datedRequest.respond({calls:[call({row:6,id:'req-design-date',account:'design-account',session:'DS1',used:3210})]});
 await waitText(page,'#bills','req-design-date');
 await page.goBack();
 await waitText(page,'#bills','正在加载设计组的请求…');
 assert.equal(await page.evaluate(()=>location.hash),'#audit?account=design-account');
 assert.equal(await page.locator('#filter').inputValue(),'design-account');
 assert.equal(await page.locator('#scope').getAttribute('aria-label'),'设计组 · 全部日期 · 上海时间');
 assert.equal(await page.locator('#bills .item').count(),0);
 const backRequest=await queue.next();
 assert.equal(backRequest.body.id,'design-account');
 assert.equal(backRequest.body.day,'');
 await backRequest.respond({calls:[call({row:2,id:'req-design-back',account:'design-account',session:'DS1',used:3210})]});
 await waitText(page,'#bills','req-design-back');
 assert.ok(Math.abs((await page.evaluate(()=>window.scrollY))-detailY)<2);
 await page.goBack();
 await waitText(page,'#bills','正在加载全部账号的请求…');
 assert.equal(await page.evaluate(()=>location.hash),'#audit');
 assert.equal(await page.locator('#filter').inputValue(),'');
 assert.equal(await page.locator('#scope').getAttribute('aria-label'),'全部账号 · 全部日期 · 上海时间');
 const allRequest=await queue.next();
 assert.equal(allRequest.body.id,'');
 assert.equal(allRequest.body.day,'');
 await allRequest.respond({calls:[call({row:2,id:'req-design-global',account:'design-account',session:'DS1',used:3210})]});
 await waitText(page,'#bills','req-design-global');
 assert.ok(Math.abs((await page.evaluate(()=>window.scrollY))-clickY)<2);
 await page.goForward();
 await waitText(page,'#bills','正在加载设计组的请求…');
 assert.equal(await page.evaluate(()=>location.hash),'#audit?account=design-account');
 assert.equal(await page.locator('#scope').getAttribute('aria-label'),'设计组 · 全部日期 · 上海时间');
 const forwardRequest=await queue.next();
 assert.equal(forwardRequest.body.id,'design-account');
 assert.equal(forwardRequest.body.day,'');
 await forwardRequest.respond({calls:[call({row:2,id:'req-design-forward',account:'design-account',session:'DS1',used:3210})]});
 await waitText(page,'#bills','req-design-forward');
 assert.ok(Math.abs((await page.evaluate(()=>window.scrollY))-detailY)<2);
 await page.goForward();
 await waitText(page,'#bills','正在加载设计组的请求…');
 assert.equal(await page.evaluate(()=>location.hash),'#audit?account=design-account&date='+DAY);
 assert.equal(await page.locator('#scope').getAttribute('aria-label'),'设计组 · '+DAY+' · 上海时间');
 assert.equal(await page.locator('#auditDate').inputValue(),DAY);
 const forwardDated=await queue.next();
 assert.equal(forwardDated.body.day,DAY);
 await forwardDated.respond({calls:[call({row:6,id:'req-design-date-forward',account:'design-account',session:'DS1',used:3210})]});
 await waitText(page,'#bills','req-design-date-forward');
});
test('language switch prompts before discarding an edited draft and never persists it',async t=>{
 const holder='草稿持有人汪先生';
 const app=await openApp(t,{hash:'#accounts/new',state:state()});
 const {page}=app;
 const nameInput='#editor input[maxlength="40"]';
 await page.waitForSelector(nameInput);
 await page.fill(nameInput,holder);
 const storageText=async()=>page.evaluate(()=>[document.cookie,Object.values(localStorage).join('\n'),Object.values(sessionStorage).join('\n')].join('\n'));
 assert.equal((await storageText()).includes(holder),false);
 await page.click('#language');
 await page.waitForSelector('#confirmation[open]');
 assert.equal((await page.locator('#question').textContent()).includes('放弃'),true);
 assert.equal(await page.locator('#confirmation button[value=ok]').textContent(),'放弃草稿并切换');
 assert.equal(await page.locator(nameInput).inputValue(),holder);
 assert.equal(await page.evaluate(()=>document.documentElement.lang),'zh-CN');
 await page.click('#confirmation button[value=cancel]');
 await page.waitForFunction(()=>!document.querySelector('#confirmation').open);
 assert.equal(await page.locator(nameInput).inputValue(),holder);
 assert.equal(await page.evaluate(()=>document.documentElement.lang),'zh-CN');
 assert.equal((await storageText()).includes(holder),false);
 await page.click('#language');
 await page.waitForSelector('#confirmation[open]');
 await Promise.all([page.waitForNavigation({waitUntil:'load'}),page.click('#confirmation button[value=ok]')]);
 assert.equal(await page.evaluate(()=>document.documentElement.lang),'en');
 assert.equal(await page.locator(nameInput).inputValue(),'');
 assert.equal((await storageText()).includes(holder),false);
 await page.evaluate(()=>{location.hash='#audit'});
 await waitText(page,'#scope','Shanghai time');
 await Promise.all([page.waitForNavigation({waitUntil:'load'}),page.click('#language')]);
 assert.equal(await page.evaluate(()=>document.documentElement.lang),'zh-CN');
});
test('closed audit filters show the complete selected date and owner even for names with a shared prefix',async t=>{
 const names=['Holder-'.repeat(5)+'A','Holder-'.repeat(5)+'B'];
 const data=state();
 data.accounts.forEach(({policy},index)=>policy.name=names[index]);
 for(const locale of ['en','zh-CN']){
  const {page}=await openApp(t,{locale,state:data,hash:'#audit'});
  await page.locator('#auditDate').selectOption(DAY);
  for(const width of [320,390,768,1280]){
   await page.setViewportSize({width,height:850});
   await page.locator('#auditDate').click();
   const selectedDate=page.locator('.selectMenu:popover-open [aria-selected=true] .menuDate');
   await selectedDate.waitFor();
   assert.ok((await selectedDate.innerText()).includes(DAY));
   assert.ok(await selectedDate.evaluate(label=>label.scrollWidth<=label.clientWidth&&getComputedStyle(label).whiteSpace==='nowrap'),`${locale} selected date fits at ${width}`);
   await page.keyboard.press('Escape');
   for(const {policy} of data.accounts){
    await page.selectOption('#filter',policy.id);
    const values=page.locator('.auditChoice span');
    assert.deepEqual(await values.allInnerTexts(),[DAY,policy.name]);
    assert.ok(await values.evaluateAll(nodes=>nodes.every(node=>node.offsetHeight>0&&node.scrollWidth<=node.clientWidth+1&&node.getBoundingClientRect().right<=innerWidth)));
   }
  }
 }
});
test('rapidly reopening a filter never stacks a fading menu over the new menu',async t=>{
 const {page}=await openApp(t,{reducedMotion:'no-preference'});
 await page.locator('#filter option').first().waitFor({state:'attached'});
 for(const delay of [0,30,90,170]){
  const counts=await page.locator('#filter').evaluate(async(select,delay)=>{
   const counts=[];
   for(let i=0;i<4;i++){
    select.click();
    counts.push([...document.querySelectorAll('.selectMenu')].filter(menu=>menu.getClientRects().length).length);
    await new Promise(resolve=>setTimeout(resolve,delay));
   }
   return counts;
  },delay);
  assert.deepEqual(counts,[1,1,1,1]);
  await page.keyboard.press('Escape');
 }
});
test('request client metadata maps known ids, rejects malformed values and folds into mobile model line',async t=>{
 const clients=[['codex','Codex','0.44.0','/v1/responses'],['claude-code','Claude Code','2.1.5','/v1/messages'],['opencode','OpenCode','1.2.3-beta.1','/v1/chat/completions'],['omp','OMP','','/v1/chat/completions'],['pi','Pi','1.0','/v1/responses'],['openclaw','OpenClaw','2025.9.1','/v1/messages'],['magpie','Magpie','1.2.3+45','/v1/chat/completions'],['cursor','Cursor','1.7.2','/v1/chat/completions'],['crush','Crush','0.8.0','/v1/messages'],['continue','Continue','1.0.1','/v1/chat/completions'],['aider','Aider','0.82.1','/v1/chat/completions'],['goose','Goose','1.5.0','/v1/responses'],['qwen','Qwen Code','0.9.0','/v1/chat/completions'],['hermes','Hermes','2.0.0','/v1/messages'],['playground','网页试用','','/playground']];
 const calls=clients.map(([client,label,clientVersion,endpoint],index)=>call({row:100-index,id:'client-'+client,model:'gpt-5.4',client,clientVersion,endpoint}));
 calls.push(
  call({row:20,id:'client-uppercase',model:'gpt-5.4',client:'Codex',clientVersion:'1.2.3',endpoint:'/v1/responses'}),
  call({row:19,id:'client-unknown',model:'gpt-5.4',client:'unknown-client',clientVersion:'<script>alert(1)</script>',endpoint:'/v1/embeddings'}),
  call({row:18,id:'client-types',model:'gpt-5.4',client:42,clientVersion:['1.0'],endpoint:{path:'/v1/responses'}}),
  call({row:17,id:'client-long-version',model:'gpt-5.4',client:'codex',clientVersion:'1.2.3-'+'a'.repeat(40),endpoint:'/v1/responses'}),
  call({row:16,id:'client-space',model:'gpt-5.4',client:'cursor',clientVersion:' 1.2.3',endpoint:'/v1/responses '}),
  call({row:15,id:'client-history',model:'gpt-5.4'})
 );
 for(const locale of ['zh-CN','en-US']){
  const {page}=await openApp(t,{locale,state:state({calls}),hash:'#audit?account=design-account&date='+DAY});
  await waitCount(page,'#bills .item',calls.length);
  const rows=page.locator('#bills .item');
  const labels=clients.map(([,label])=>locale==='zh-CN'?label:label==='网页试用'?'Web playground':label);
  assert.deepEqual(await rows.locator('.requestClient').allInnerTexts(),[...labels,'—','—','—','Codex','Cursor','—']);
  await page.setViewportSize({width:1280,height:850});
  assert.deepEqual(await page.locator('#bills .requestHead span').allInnerTexts(),locale==='zh-CN'?['账号','时间','客户端','模型 ID','Token','结果']:['Account','Time','Client','Model ID','Token','Result']);
  for(const index of calls.keys()){
   const row=rows.nth(index);
   const meta=row.locator('.requestMeta');
   await row.locator('summary').press('Enter');
   const fields=await meta.locator('dd').allInnerTexts();
   const expected=index<clients.length
    ?[labels[index],clients[index][2],clients[index][3]].filter(Boolean)
    :[['/v1/responses'],[],[],['Codex','/v1/responses'],['Cursor'],[]][index-clients.length];
   assert.equal(fields.length,4+expected.length);
   assert.deepEqual(fields.slice(4),expected);
   await row.locator('.requestExpand').click();
  }
  for(const width of [320,390,620]){
   await page.setViewportSize({width,height:844});
   const first=rows.first();
   await first.locator('summary').press('Enter');
   const shape=await first.evaluate(row=>{
    const bounds=[...row.querySelectorAll('.requestMeta>div')].map(el=>el.getBoundingClientRect());
    return {lines:new Set(bounds.map(box=>box.y)).size,room:row.closest('.billViewport').clientHeight,used:row.getBoundingClientRect().height};
   });
   assert.equal(shape.lines,4,locale+' '+width);
   assert.ok(shape.used<=shape.room,JSON.stringify(shape));
   await first.locator('summary').press('Enter');
  }
  await page.setViewportSize({width:390,height:844});
  const heights=await page.evaluate(()=>[...document.querySelectorAll('#bills .item')].map(item=>({height:item.querySelector('summary').getBoundingClientRect().height,model:item.querySelector('.requestModel').innerText,clientWidth:item.querySelector('.requestClient').getBoundingClientRect().width})));
  for(const [index,item] of heights.entries()){
   assert.ok(item.clientWidth===0);
   assert.ok(item.height<=108);
   const name=index<15?labels[index]:index===18?'Codex':index===19?'Cursor':'';
   assert.equal(item.model,name?name+' · gpt-5.4':'gpt-5.4');
  }
  assert.ok(await page.evaluate(()=>[document.documentElement,...document.querySelectorAll('.billViewport,#bills .item,.requestCell')].every(el=>el.scrollWidth<=el.clientWidth+1)));
 }
});
test('request filters stay paired and rows keep account, time, model, tokens and result aligned with identifiers folded',async t=>{
 const long='request-id-'.repeat(16);
 const data=state({calls:[
  call({row:3,id:long,model:'source/'+long,session:'session-'+long,device:'abcdef12345',used:3210,code:201}),
  call({row:2,status:'pending',code:0,held:500,used:0}),
  call({row:1,code:429})
 ]});
 for(const locale of ['zh-CN','en-US']){
  const {page}=await openApp(t,{locale,state:data,hash:'#audit?account=design-account&date='+DAY});
  await waitCount(page,'#bills .item',3);
  const rows=page.locator('#bills .item'),first=rows.first();
  assert.deepEqual(await rows.locator('.requestResult').allTextContents(),locale==='zh-CN'?['成功','预留','HTTP 429']:['Success','Held','HTTP 429']);
  assert.equal(await first.locator('.requestModel').innerText(),long);
  assert.equal(await rows.nth(1).locator('[data-tokens]').getAttribute('data-tokens'),'500');
  assert.equal(await page.locator('#scope').innerText(),locale==='zh-CN'?'上海时间':'Shanghai time');
  assert.equal(await page.locator('#filter').inputValue(),'design-account');
  assert.equal(await page.locator('#auditDate').inputValue(),DAY);
  for(const width of [320,390,620,768,880,1024,1280]){
   await page.setViewportSize({width,height:850});
   const layout=await page.evaluate(()=>{
    const box=el=>el.getBoundingClientRect().toJSON();
    const bounds=selector=>box(document.querySelector(selector));
    return {
     title:bounds('#requestsTitle'),date:bounds('#auditDate'),account:bounds('#filter'),
     head:[...document.querySelectorAll('.requestHead span')].map(box),
     rows:[...document.querySelectorAll('#bills summary')].map(row=>({rect:box(row),cells:[...row.children].map(box)}))
    };
   });
   const {title,date,account,head,rows:boxes}=layout,at=locale+' '+width;
   const pane=await page.locator('#audit').evaluate(el=>el.getBoundingClientRect().toJSON());
   assert.ok(Math.abs(date.top-account.top)<2&&date.right<=account.left&&account.right<=pane.right+1,at);
   assert.ok(width>800?title.right<=date.left&&title.bottom>date.top:title.bottom<=date.top,at);
   assert.equal(await page.locator('#scopeActions button').count(),2);
   assert.ok(boxes[1].rect.height<=(width<=620?108:66),at);
   assert.equal(head.length,6);
   for(const {cells,rect} of boxes){
    assert.equal(cells.length,7);
    const visible=cells.filter(cell=>cell.width>0&&cell.height>0);
    assert.equal(visible.length,width<=620?6:7,at);
    for(const [index,cell] of visible.entries()){
     assert.ok(cell.left>=rect.left-1&&cell.right<=rect.right+1,at);
     for(const other of visible.slice(index+1))assert.ok(cell.right<=other.left||cell.bottom<=other.top||other.right<=cell.left,at);
     if(width>620&&index<6)assert.ok(Math.abs(cell.left-head[index].left)<1,at);
    }
    if(width<=620)assert.ok(visible[2].top>=visible[0].bottom&&visible[3].top>=visible[2].bottom&&Math.abs(visible[5].top-visible[3].top)<6,at);
   }
   const meta=first.locator('.requestMeta');
   assert.equal(await meta.isVisible(),false);
   await first.locator('summary').press('Enter');
   assert.equal(await meta.isVisible(),true);
   assert.deepEqual(await meta.locator('dd').allTextContents(),['ABCDEF','session-'+long,long,'HTTP 201']);
   assert.ok(await page.evaluate(()=>[document.documentElement,...document.querySelectorAll('.billViewport,#bills .item,.requestCell,.requestMeta')].every(el=>el.scrollWidth<=el.clientWidth+1)),at);
   await first.locator('.requestExpand').click();
   assert.equal(await meta.isVisible(),false);
  }
 }
});
