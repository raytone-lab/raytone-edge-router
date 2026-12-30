'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const {spawn}=require('node:child_process');
const {once}=require('node:events');
const launchBrowser=require('../../tools/browser.cjs');

test('provider changes revoke only confirmed account routes',async t=>{
 const server=spawn(process.execPath,[require.resolve('./preview.cjs'),'--ephemeral'],{stdio:['ignore','pipe','inherit']});
 t.after(()=>server.kill());
 const [line]=await Promise.race([once(server.stdout,'data'),once(server,'exit').then(()=>{throw Error('Preview exited')})]);
 const origin=line.toString().trim();
 const browser=await launchBrowser();
 t.after(()=>browser.close());
 for(const locale of ['zh-CN','en']){
  const page=await browser.newPage({locale,viewport:{width:390,height:844}});
  page.setDefaultTimeout(4000);
  await page.route('**/*',route=>route.request().url().startsWith(origin+'/')?route.continue():route.abort());
  const api=async body=>(await (body?page.request.post(origin+'/api/accounts',{data:body,headers:{'X-Edge-Console':'1'}}):page.request.get(origin+'/api/accounts'))).json();
  const reset=()=>page.request.post(origin+'/api/reset',{data:{},headers:{'X-Edge-Console':'1'}});
  await reset();
  await page.goto(origin+'/#providers');
  const toggle=page.locator('.supplier .switch').first();
  await page.locator('.supplierInfo').first().click();
  for(const width of [320,390,1280]){
   await page.setViewportSize({width,height:844});
   const rows=page.locator('.supplierFold:not([inert]) .supplierKey');
   for(const row of await rows.all()){
    const mask=await row.locator('code').innerText();
    const copy=row.getByRole('button',{name:(locale==='en'?'Copy full key ':'复制完整密钥 ')+mask});
    assert.ok(await copy.isVisible());
    assert.ok(await row.evaluate(el=>{
     const [code,edit,copy]=['code','button:not(.copyAction)','.copyAction'].map(selector=>el.querySelector(selector).getBoundingClientRect());
     const lineHeight=parseFloat(getComputedStyle(el.querySelector('code')).lineHeight);
     return code.height<=lineHeight+1&&el.scrollWidth<=el.clientWidth&&code.right<=edit.left&&edit.right<=copy.left&&Math.abs(copy.top-edit.top)<1&&(innerWidth>1000||[copy,edit].every(box=>box.width>=48&&box.height>=48));
    }));
   }
  }
  await page.setViewportSize({width:390,height:844});
  const initial=await api();
  const pool=initial.keyPools['rb-deepseek'].rows;
  const enabled=pool.filter(key=>!key.off).length;
  assert.ok((await page.locator('.supplierFold:not([inert]) .supplierDetails').innerText()).includes(`${enabled} / ${pool.length}`));
  const copy=page.locator('.supplierKey .copyAction').first();
  const reads=[];
  page.on('request',req=>{if(req.method()==='POST'&&req.postDataJSON()?.action==='reveal-provider')reads.push(req.postDataJSON().provider.ref)});
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:value=>{window.copied=value}}}));
  for(const choice of ['cancel','ok']){
   await copy.click();
   await page.locator('#confirmation').waitFor();
   assert.ok((await page.locator('#question').innerText()).includes(await page.locator('.supplierKey code').first().innerText()));
   assert.deepEqual(reads,[]);
   await page.locator('#confirmation [value='+choice+']').click();
  }
  await page.locator('.supplierKey .copied').first().waitFor();
  assert.equal(reads.length,1);
  assert.equal(await page.evaluate(()=>window.copied),'demo-'+reads[0]);
  const second=page.locator('.supplierKey').nth(1);
  await second.locator('.copyAction').click();
  await second.locator('.copied').waitFor();
  assert.equal(reads.length,2);
  assert.notEqual(reads[1],reads[0]);
  assert.equal(await page.evaluate(()=>window.copied),'demo-'+reads[1]);
  for(const enabled of [false,true]){
   await toggle.click();
   await page.locator(`.supplier .switch[aria-checked="${enabled}"]`).first().waitFor();
   await page.waitForFunction(on=>document.querySelector('.supplier .switch').getAttribute('aria-checked')===String(on),enabled);
   assert.deepEqual((await api()).accounts,initial.accounts);
  }
  const id='rb-deepseek',edit=origin+'/#providers/edit/'+id;
  const save=page.locator('#editor .vendorActions .primary'),dialog=page.locator('#confirmation'),ok=dialog.locator('[value=ok]');
  await page.goto(edit);
  await save.click();
  await page.waitForURL(origin+'/#providers');
  assert.deepEqual((await api()).accounts,initial.accounts);
  for(const remove of [false,true]){
   await reset();
   await page.goto(edit);
   await page.reload();
   if(!remove)await page.locator('#editor .providerModels label').filter({hasText:'deepseek-v4-pro'}).click();
   const action=remove?page.locator('#editor .vendorActions .danger'):save;
   await action.click();
   await dialog.waitFor();
   const text=await dialog.innerText();
   for(const name of ['设计组','研发组','rb-deepseek/deepseek-v4-pro'])assert.ok(text.includes(name),text);
   assert.equal(text.includes('rb-deepseek/deepseek-v4-flash'),remove);
   assert.match(await ok.innerText(),locale==='en'?/2 accounts/:/撤销 2 个账号/);
   assert.ok(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth));
   await dialog.locator('[value=cancel]').click();
   assert.deepEqual((await api()).accounts,initial.accounts);
   await action.click();
   const request=page.waitForRequest(r=>r.method()==='POST'&&r.url()===origin+'/api/accounts');
   await ok.click();
   const body=(await request).postDataJSON();
   await page.waitForURL(origin+'/#providers');
   const after=await api();
   for(const {policy:a} of after.accounts){
    const old=initial.accounts.find(x=>x.policy.id===a.id).policy;
    assert.deepEqual(a.models,old.models.filter(r=>remove?!r.startsWith(id+'/'):r!==id+'/deepseek-v4-pro'));
    assert.equal(a.revision,old.revision+Number(a.models.length!==old.models.length));
   }
   await reset();
   for(const stale of [undefined,{},Object.fromEntries(Object.entries(body.provider.revocations).map(([k,v])=>[k,{...v,revision:v.revision+1}]))]){
    assert.deepEqual(await api({...body,provider:{...body.provider,revocations:stale}}),{error:'conflict'});
    assert.deepEqual((await api()).accounts,initial.accounts);
   }
  }
  await page.route(origin+'/api/accounts',async route=>{
   if(route.request().method()!=='GET')return route.continue();
   const snapshot=await api();
   snapshot.accounts[0].policy.models.push('other/deepseek-v4-pro','third/lab/deepseek-v4-pro');
   await route.fulfill({json:snapshot});
  });
  await page.goto(edit);
  await page.reload();
  await page.locator('#editor .providerModels label').filter({hasText:'deepseek-v4-pro'}).click();
  await save.click();
  await dialog.waitFor();
  const summary=await dialog.innerText();
  assert.match(summary,/other\/deepseek-v4-pro/);
  assert.doesNotMatch(summary,/third\/lab/);
  assert.match(summary,locale==='en'?/No other authorized source/:/无其他同名模型授权/);
  await api({action:'rotate',id:'team-0',revision:1});
  const changed=await api();
  await ok.click();
  const conflict=page.locator('#editor .vendorActions .providerError[role=alert]');
  await conflict.waitFor();
  assert.match(await conflict.innerText(),locale==='en'?/Configuration changed/:/配置已变更/);
  assert.ok(await conflict.evaluate(el=>el.getBoundingClientRect().top>=0&&el.getBoundingClientRect().bottom<=innerHeight));
  assert.deepEqual((await api()).accounts,changed.accounts);
  assert.deepEqual((await api()).providers,initial.providers);
  await page.unroute(origin+'/api/accounts');
  await page.goto(origin+'/#providers/add/rb-kimi');
  const switcher=page.locator('#editor .choices').first();
  const variant=id=>switcher.locator('button[value="'+id+'"]');
  const draft=page.locator('#editor .keyEntry input');
  for(const [from,to,added] of [['rb-kimi','rb-kimi-global',false],['rb-kimi-global','rb-kimi',true]]){
   await draft.fill('demo-only-region-draft');
   if(added)await draft.press('Enter');
   await variant(to).click();await dialog.waitFor();
   await dialog.locator('[value=cancel]').click();
   assert.equal(await variant(from).getAttribute('aria-pressed'),'true');
   if(added)assert.equal(await page.locator('#editor .keyMask').count(),1);
   else assert.equal(await draft.inputValue(),'demo-only-region-draft');
   await variant(to).click();await ok.click();await page.waitForURL(origin+'/#providers/add/'+to);
   assert.equal(await variant(to).getAttribute('aria-pressed'),'true');
   assert.equal(await draft.inputValue(),'');
   assert.equal(await page.locator('#editor .keyMask').count(),0);
  }
  await page.close();
 }
});
