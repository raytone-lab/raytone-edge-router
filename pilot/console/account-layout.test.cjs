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
async function pageFor(t,locale='zh-CN',width=1200,extra={}){
 const page=await browser.newPage({locale,viewport:{width,height:900},reducedMotion:'reduce',...extra});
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
test('primary navigation keeps the shell and title baseline fixed across scrolling and short pages',async t=>{
 for(const locale of ['zh-CN','en']){
  const page=await pageFor(t,locale);
  const session=await page.context().newCDPSession(page);
  await session.send('Emulation.setScrollbarsHidden',{hidden:false});
  await open(page,'accounts','#people .person');
  for(const width of [320,390,768,1024,1280]){
   await page.setViewportSize({width,height:740});
   let shell;
   const scrolling=new Set();
   for(const tab of ['devices','audit','providers','accounts','uplinks','overview','providers','audit']){
    await page.locator(`nav a[href="#${tab}"]`).click();
    await page.locator(`#${tab}:not([hidden])`).waitFor();
    const layout=await page.evaluate(()=>{
     const pane=document.querySelector('main>div:not([hidden])');
     const nav=document.querySelector('main nav');
     const root=document.documentElement;
     return {
      shell:[document.querySelector('header .wrap'),document.querySelector('main'),nav,pane].map(node=>{
       const {left,top,width}=node.getBoundingClientRect();
       return [left,top,width];
      }),
      visibleTitles:[...pane.querySelectorAll('.title,h1')].filter(node=>{const r=node.getBoundingClientRect();return r.width>2&&r.height>2}).length,
      scrolls:root.scrollHeight>root.clientHeight,
      fits:root.scrollWidth<=root.clientWidth&&nav.scrollWidth<=nav.clientWidth
     };
    });
    const label=`${locale} ${width} ${tab}`;
    shell??=layout.shell;
    assert.deepEqual(layout.shell,shell,label+' shell');
    assert.equal(layout.visibleTitles,0,label+' root title hidden');
    assert.ok(layout.fits,label+' overflow');
    scrolling.add(layout.scrolls);
   }
   assert.equal(scrolling.size,2,`${locale} ${width} must exercise both page lengths`);
  }
 }
});
test('secondary actions follow row hover and keyboard focus without shifting content or hiding open menus',async t=>{
 const page=await pageFor(t);
 const exposed=locator=>locator.evaluateAll(nodes=>nodes.length>0&&nodes.every(node=>node.checkVisibility({opacityProperty:true,visibilityProperty:true})));
 const concealed=locator=>locator.evaluateAll(nodes=>nodes.length>0&&nodes.every(node=>!node.checkVisibility({opacityProperty:true,visibilityProperty:true})));
 for(const [route,expand,selector,target,anchor] of [
  ['accounts',null,'#people>.item','[data-focus=access],summary','.person strong'],
  ['accounts','.agentSetup summary','.agentUrl','#copyUrl','#endpoint'],
  ['providers','.supplierInfo','.supplierFold:not([inert]) .supplierKey','.iconAction','code'],
  ['providers/edit/rb-deepseek',null,'#editor .keyRow','.iconAction','.keyMask'],
  ['uplinks',null,'.relayRow:not(.connected)','.iconAction','.relayName strong']
 ]){
  await open(page,route,expand||selector);
  if(expand)await page.locator(expand).first().click();
  const row=page.locator(selector).first(),buttons=row.locator(target),text=row.locator(anchor).first();
  await text.scrollIntoViewIfNeeded();
  await page.mouse.move(0,0);
  assert.ok(await concealed(buttons),selector+' at rest');
  const bounds=await text.boundingBox();
  await text.hover();
  assert.ok(await exposed(buttons),selector+' on hover');
  assert.deepEqual(await text.boundingBox(),bounds);
  await page.mouse.move(0,0);
  await buttons.first().focus();
  assert.ok(await exposed(buttons),selector+' on focus');
  if(route==='accounts'&&!expand){
   await page.keyboard.press('Tab');
   await page.keyboard.press('Enter');
   assert.ok(await row.locator('.morePanel').isVisible());
   await page.locator('#create').focus();
   assert.ok(await exposed(buttons));
   await row.locator('summary').press('Escape');
  }
  await page.locator('nav a').first().focus();
  assert.ok(await concealed(buttons));
  assert.ok(await exposed(page.locator('nav a,main .addAction:visible,.supplierHead .switch:visible,.relayRow .actions button:not(.iconAction):visible')));
  await page.emulateMedia({forcedColors:'active'});
  assert.ok(await exposed(buttons),selector+' forced colors');
  assert.ok(await buttons.evaluateAll(nodes=>nodes.every(n=>n.offsetHeight>=48&&n.offsetWidth>=48)),selector+' forced colors targets');
  await page.emulateMedia({forcedColors:'none'});
  await page.setViewportSize({width:390,height:844});
  assert.ok(await exposed(buttons),selector+' phone');
  await page.setViewportSize({width:1200,height:900});
 }
});
test('supplier settings, brand links and device row focus stay reachable without hover or tiny targets',async t=>{
 const page=await pageFor(t);
 const exposed=locator=>locator.evaluateAll(nodes=>nodes.length>0&&nodes.every(node=>node.checkVisibility({opacityProperty:true,visibilityProperty:true})));
 await open(page,'providers','.supplierInfo');
 await page.locator('.supplierInfo').first().click();
 await page.waitForFunction(()=>document.querySelector('.supplierInfo').getAttribute('aria-expanded')==='true');
 const buttons=page.locator('.supplierFold:not([inert]) .supplierDetails>.line').first().locator('.iconAction'),anchor=page.locator('.supplierFold:not([inert]) .supplierDetails>.line strong').first();
 await buttons.first().scrollIntoViewIfNeeded();
 await page.mouse.move(0,0);
 assert.ok(await exposed(buttons),'supplier settings visible at rest');
 const before=await buttons.first().boundingBox();
 await anchor.hover();
 assert.ok(await exposed(buttons),'supplier settings visible on hover');
 assert.deepEqual(await buttons.first().boundingBox(),before,'hover does not shift settings');
 await page.mouse.move(0,0);
 await page.locator('#addProvider').focus();
 assert.ok(await exposed(buttons),'supplier settings stay visible when focus elsewhere');
 await page.emulateMedia({forcedColors:'active'});
 assert.ok(await exposed(buttons),'supplier settings visible in forced colors');
 await page.emulateMedia({forcedColors:'none'});
 for(const width of [320,390,1200]){
  await page.setViewportSize({width,height:844});
  const shell=await page.evaluate(()=>{const b=document.querySelector('header a.brand').getBoundingClientRect(),h=document.querySelector('header');return {brandH:b.height,headerH:h.offsetHeight,overflow:document.documentElement.scrollWidth>innerWidth}});
  assert.ok(shell.brandH>=48&&shell.headerH<=57&&!shell.overflow,'header brand target at '+width+' '+JSON.stringify(shell));
  if(width===390)assert.ok(await buttons.first().evaluate(el=>{const r=el.getBoundingClientRect();return r.width>=48&&r.height>=48}));
 }
 await open(page,'devices','.deviceLink');
 for(let i=0;i<50;i++){
  const focused=await page.evaluate(()=>{const a=document.activeElement;return a&&a.classList.contains('deviceLink')&&a.matches(':focus-visible')});
  if(focused)break;
  await page.keyboard.press('Tab');
 }
 const ring=await page.evaluate(()=>{
  const a=document.activeElement;
  if(!a||!a.classList.contains('deviceLink')||!a.matches(':focus-visible'))return {focused:false};
  const tr=a.closest('tr');
  return {focused:true,trOutline:getComputedStyle(tr).outlineWidth,aOutline:getComputedStyle(a).outlineStyle,trH:tr.getBoundingClientRect().height};
 });
 assert.ok(ring.focused&&ring.trOutline==='2px'&&ring.aOutline==='none','device focus ring wraps whole row: '+JSON.stringify(ring));
});

test('nav selection has exactly one navy state on every frame with fixed icon positions',async t=>{
 for(const reducedMotion of ['no-preference','reduce']){
  const page=await pageFor(t,'zh-CN',1440,{reducedMotion});
  await page.bringToFront();
  await open(page,'overview','#connection');
  await page.waitForFunction(()=>document.querySelector('#connection').textContent!=='正在读取设备');
  const slots=await page.evaluate(()=>[...document.querySelectorAll('main nav a')].map(a=>{const r=a.getBoundingClientRect();return {href:a.getAttribute('href'),top:r.top,left:r.left}}));
  for(const target of ['#audit','#providers','#accounts','#overview']){
   await page.evaluate(()=>{
    window.__navTrace=[];window.__navDone=false;const t0=performance.now();
    const step=()=>{
     const links=[...document.querySelectorAll('main nav a')].map(a=>{const cs=getComputedStyle(a),plate=getComputedStyle(a,'::before'),r=a.getBoundingClientRect();return {href:a.getAttribute('href'),cur:a.getAttribute('aria-current'),bg:plate.backgroundColor,motion:plate.animationName,color:cs.color,top:r.top,left:r.left,tf:cs.transform}});
     window.__navTrace.push({links,pill:!!document.querySelector('.selectionMotion'),sw:document.querySelector('main nav').classList.contains('switching')});
     if(performance.now()-t0<400)requestAnimationFrame(step);else window.__navDone=true;
    };
    requestAnimationFrame(step);
   });
   await page.locator('nav a[href="'+target+'"]').click();
   await page.waitForFunction(()=>window.__navDone);
   const trace=await page.evaluate(()=>window.__navTrace);
   assert.ok(trace.length>=8,'sampled frames '+trace.length);
   for(const frame of trace){
    assert.ok(!frame.pill&&!frame.sw,'no floating selection proxy');
    const navyLinks=frame.links.filter(l=>l.bg==='rgb(24, 38, 73)');
    assert.equal(navyLinks.length,1,'exactly one navy nav item: '+JSON.stringify(navyLinks));
    const current=frame.links.find(l=>l.cur==='true');
    assert.ok(current&&current.href===navyLinks[0].href&&current.color==='rgb(255, 255, 255)','aria-current matches navy item');
    assert.equal(current.motion,reducedMotion==='reduce'?'none':'navSettle');
    for(const l of frame.links){
     const base=slots.find(s=>s.href===l.href);
     assert.ok(Math.abs(l.top-base.top)<0.5&&Math.abs(l.left-base.left)<0.5&&l.tf==='none','icon position fixed: '+JSON.stringify(l));
    }
   }
   assert.equal(trace.at(-1).links.find(l=>l.cur==='true').href,target);
  }
 }
 const motionPage=await pageFor(t,'zh-CN',1440,{reducedMotion:'no-preference'});
 await open(motionPage,'providers','.supplierInfo');
 const timing=await motionPage.evaluate(()=>{
  const bad=[];
  for(const [sel,pseudo] of [['main nav a',null],['.switch',':before'],['.switch',':after'],['.deviceFold',null],['dialog',null]]){
   const el=document.querySelector(sel);if(!el)continue;
   const cs=getComputedStyle(el,pseudo);
   for(const prop of ['transitionTimingFunction','animationTimingFunction']){
    for(const m of cs[prop].matchAll(/cubic-bezier\(([^)]+)\)/g)){
     const nums=m[1].split(',').map(Number);
     if(nums.length!==4||nums.some(n=>!(n>=0&&n<=1)))bad.push(sel+':'+m[0]);
    }
   }
  }
  return bad;
 });
 assert.deepEqual(timing,[]);
});

test('admin pages keep integer token font sizes, 400/600 weights and link tokens across viewports',async t=>{
 const routes=[['overview','#connection'],['devices','#devices tbody tr'],['accounts','#people .item'],['audit','#bills .request'],['providers','.supplierInfo'],['uplinks','.relayRow']];
 for(const [width,height,mobile] of [[320,640,true],[390,844,true],[1440,1000,false]]){
  const page=await pageFor(t,'zh-CN',width,{isMobile:mobile,hasTouch:mobile,viewport:{width,height}});
  for(const [hash,ready] of routes){
   await open(page,hash,ready);
   if(hash==='overview')await page.waitForFunction(()=>document.querySelector('#connection').textContent!=='正在读取设备');
   const bad=await page.evaluate(()=>{
    const out=[];
    for(const node of document.querySelectorAll('main *')){
     if(!node.checkVisibility({opacityProperty:true,visibilityProperty:true})||node.closest('button:disabled'))continue;
     if(![...node.childNodes].some(n=>n.nodeType===3&&n.textContent.trim()))continue;
     const cs=getComputedStyle(node),fs=parseFloat(cs.fontSize);
     if(!['400','600'].includes(cs.fontWeight)||!Number.isInteger(fs)||fs<12)out.push(node.tagName+'.'+node.className+':'+cs.fontSize+'/'+cs.fontWeight+' '+node.textContent.trim().slice(0,16));
    }
    const b=document.querySelector('header a.brand').getBoundingClientRect();
    if(b.height<48)out.push('brand height '+b.height);
    if(document.querySelector('header').offsetHeight>57)out.push('header wrapped');
    if(document.documentElement.scrollWidth>innerWidth)out.push('h overflow');
    for(const link of document.querySelectorAll('#people .modelCount'))if(getComputedStyle(link).color!=='rgb(24, 38, 73)')out.push('modelCount color');
    return out.slice(0,12);
   });
   assert.deepEqual(bad,[],hash+' at '+width+' bad tokens');
  }
  await open(page,'accounts/new','#editor input');
  const formCheck=await page.evaluate(()=>{
   const out=[];
  for(const cb of document.querySelectorAll('#editor input[type=checkbox]')){
   if(!cb.checkVisibility())continue;
   const cs=getComputedStyle(cb),r=cb.getBoundingClientRect();
   if(r.width!==16||r.height!==16||cs.borderTopLeftRadius!=='4px'||cs.appearance!=='none')out.push('checkbox '+r.width+'x'+r.height+' '+cs.borderTopLeftRadius+' '+cs.appearance);
  }
  if(!out.length&&document.querySelectorAll('#editor input[type=checkbox]').length===0)out.push('missing custom checkboxes');
   return out;
  });
  assert.deepEqual(formCheck,[],'checkbox tokens at '+width);
 }
});

test('touch desktop keeps account actions ready on the first tap and a copied address keeps its feedback',async t=>{
 const page=await browser.newPage({hasTouch:true,viewport:{width:1280,height:900},reducedMotion:'reduce',locale:'zh-CN'});
 t.after(()=>page.close());page.setDefaultTimeout(3000);
 await open(page,'accounts','#people>.item');
 const summary=page.locator('#people .more summary').first();
 assert.ok(await summary.evaluate(el=>el.checkVisibility({opacityProperty:true})&&el.offsetWidth>=48&&el.offsetHeight>=48));
 await summary.tap();
 assert.ok(await page.locator('#people .morePanel').first().isVisible());
 await summary.tap();
 const desktop=await pageFor(t);
 await open(desktop,'accounts','.agentSetup');
 await desktop.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:text=>{window.copied=text}}}));
 await desktop.locator('.agentSetup summary').click();
 await desktop.locator('#copyUrl').click();
 await desktop.locator('#copyUrl.copied').waitFor();
 await desktop.mouse.move(0,0);
 await desktop.locator('#create').focus();
 assert.ok(await desktop.locator('#copyUrl').evaluate(el=>el.checkVisibility({opacityProperty:true})&&window.copied===document.querySelector('#endpoint').textContent));
});
test('list page primary actions are labelled buttons aligned with list toolbars',async t=>{
 const labels={
  'zh-CN':{create:'新建账号',provider:'添加供应商',uplink:'添加 Wi-Fi'},
  en:{create:'New account',provider:'Add provider',uplink:'Add Wi-Fi'}
 };
 for(const locale of ['zh-CN','en']){
  const page=await pageFor(t,locale);
  const toolbarWidths=[320,390,768,1024,1440];
  const toolbarHeight=width=>width<=800?48:34;
  await open(page,'audit','#daily .usageRow');
  for(const width of toolbarWidths){
   await page.setViewportSize({width,height:900});
   const heights=await page.locator('.auditChoice').evaluateAll(fields=>fields.map(field=>field.offsetHeight));
   assert.deepEqual(heights,[toolbarHeight(width),toolbarHeight(width)],`${locale} filters ${width}`);
  }
  for(const [route,button,list,bar,label] of [
   ['accounts','#create','#people','.accountBar',labels[locale].create],
   ['providers','#addProvider','#upstreams','#providerBar',labels[locale].provider],
   ['uplinks','#addUplink','#relays','#relayBar',labels[locale].uplink]
  ]){
   await open(page,route,button);
   for(const width of toolbarWidths){
    await page.setViewportSize({width,height:900});
    const info=await page.evaluate(({button,list,bar})=>{
     const b=document.querySelector(button),l=document.querySelector(list),barNode=document.querySelector(bar);
     const r=b.getBoundingClientRect(),lr=l.getBoundingClientRect(),br=barNode.getBoundingClientRect();
     const cs=getComputedStyle(b),svg=b.querySelector('svg')?.getBoundingClientRect();
     const health=document.querySelector('#health')?.getBoundingClientRect();
     return {
      text:b.innerText.trim(),iconAction:b.classList.contains('iconAction'),iconW:svg?.width||0,
      bg:cs.backgroundColor,paddingLeft:cs.paddingLeft,
      h:r.height,w:r.width,rightDelta:Math.abs(r.right-lr.right),barVisible:!barNode.hidden,
      barAboveList:br.bottom<=lr.top+0.5,noOverlap:!health||health.right<=r.left+0.5,
      fits:document.documentElement.scrollWidth<=document.documentElement.clientWidth
     };
    },{button,list,bar});
    const tag=`${locale} ${route} ${width}`;
    assert.equal(info.text,label,tag+' visible label');
    assert.equal(info.iconAction,false,tag+' not iconAction');
    assert.ok(info.iconW>=16,tag+' plus icon');
    assert.equal(info.bg,'rgb(24, 38, 73)',tag+' navy fill');
    assert.equal(info.paddingLeft,'12px',tag+' horizontal padding');
    assert.equal(info.h,toolbarHeight(width),tag+' height');
    assert.ok(info.rightDelta<=1,tag+' right aligned '+info.rightDelta);
    assert.ok(info.barVisible,tag+' toolbar visible');
    assert.ok(info.barAboveList,tag+' toolbar above list');
    assert.ok(info.noOverlap,tag+' no meta overlap');
    assert.ok(info.fits,tag+' no horizontal overflow');
   }
  }
  await page.setViewportSize({width:390,height:844});
  await open(page,'accounts','#create');
  await page.locator('#create').click();
  await page.waitForSelector('#detail:not([hidden])');
  assert.ok((await page.locator('#detail h1').innerText()).includes(labels[locale].create));
 }
});
test('moving a relay by keyboard keeps focus on the moved network, including both limits',async t=>{
 for(const locale of ['zh-CN','en']){
  const page=await pageFor(t,locale,390);
  await open(page,'uplinks','.relayRow');
  const row=page.locator('.relayRow').filter({hasText:'Raytone-Lab'});
  for(const [from,to,move] of [[2,1,0],[1,2,1],[2,3,1],[3,2,0]]){
   assert.equal(await row.locator('.relayRank').innerText(),String(from));
   await row.locator('.relayMoves button').nth(move).press('Enter');
   await page.waitForFunction(rank=>document.activeElement.closest('.relayRow')?.querySelector('.relayRank').innerText===String(rank),to);
   assert.ok(await row.evaluate(el=>el.contains(document.activeElement)&&!document.activeElement.disabled));
   assert.equal(await page.locator('.relayRow.connected strong').innerText(),'Studio-5G');
  }
 }
});
test('primary, backup and disabled keys reserve identical edit and copy positions',async t=>{
 for(const locale of ['zh-CN','en']){
  const page=await pageFor(t,locale);
  await open(page,'providers/edit/rb-deepseek','.keyRow');
  for(const width of [320,390,768,1024,1440]){
   await page.setViewportSize({width,height:900});
   const keys=await page.locator('.keyRow').evaluateAll(rows=>rows.map(row=>{
    const box=selector=>row.querySelector(selector).getBoundingClientRect();
    const edit=box('.iconAction:not(.copyAction)'),copy=box('.copyAction');
    return {mask:box('.keyMask').left,edit:edit.left,copy:copy.left,height:row.offsetHeight,aligned:edit.right<=copy.left&&Math.abs(edit.top-copy.top)<1};
   }));
   assert.equal(keys.length,3);
   for(const key of keys){
    assert.ok(key.aligned,`${locale} ${width} actions`);
    if(width===768)assert.ok(key.height<=112,`${locale} tablet key row ${key.height}`);
    for(const column of ['mask','edit','copy'])assert.ok(Math.abs(key[column]-keys[0][column])<1,`${locale} ${width} ${column}`);
   }
  }
 }
});
test('failed key reads and model selection warnings stay separate from key controls',async t=>{
 const page=await pageFor(t,'en',390);
 await page.route(url+'/api/accounts',route=>route.request().method()==='POST'&&route.request().postDataJSON().action==='reveal-provider'?route.fulfill({status:400,json:{error:'invalid'}}):route.continue());
 await open(page,'providers/edit/rb-deepseek','.keyRow');
 const row=page.locator('.keyRow').first();
 await row.locator('.keyCount').click();
 await page.locator('#editor .selectVisible').click();
 await row.locator('.providerError').waitFor();
 await row.locator('.keyReveal').click();
 await row.locator(':scope > [role=status]').waitFor();
 for(const width of [320,390,768,1024,1440]){
  await page.setViewportSize({width,height:900});
  const boxes=await row.evaluate(el=>[...el.children].map(node=>node.getBoundingClientRect().toJSON()));
  const error=boxes.pop(),receipt=boxes.pop();
  assert.ok(error.height>0&&receipt.height>0&&receipt.bottom<=error.top&&boxes.every(box=>box.bottom<=receipt.top),`key feedback at ${width}`);
 }
});
test('network arrows fit the row and single-line device rows do not stack padding on actions',async t=>{
 for(const locale of ['zh-CN','en']){
  const page=await pageFor(t,locale,1440);
  await open(page,'overview','.networkList>*');
  for(const width of [320,768,1440]){
   await page.setViewportSize({width,height:900});
   assert.ok(await page.locator('.networkList>*').evaluateAll(rows=>rows.every(row=>row.scrollWidth<=row.clientWidth)),`${locale} ${width} chevron`);
  }
  await open(page,'devices','#devices tbody tr');
  assert.ok(await page.locator('#devices tbody tr').evaluateAll(rows=>rows.every(row=>row.offsetHeight<=42)),locale+' compact device list');
 }
});
test('different network states and optional settings keep relay actions on the same axes',async t=>{
 for(const locale of ['zh-CN','en']){
  const page=await pageFor(t,locale);
  await open(page,'uplinks','.relayRow');
  for(const width of [320,390,768,1024,1440]){
   await page.setViewportSize({width,height:900});
   const rows=await page.locator('.relayRow').evaluateAll(nodes=>nodes.map(row=>{
    const rect=selector=>row.querySelector(selector).getBoundingClientRect();
    const button=rect('.actions button'),moves=rect('.relayMoves'),status=rect('.badge');
    return {name:rect('.relayName').left,move:moves.left,toggle:button.left,status:status.right,
     offset:Math.abs((button.top+button.bottom-moves.top-moves.bottom)/2),
     overlap:Math.min(moves.right,button.right)-Math.max(moves.left,button.left)};
   }));
   assert.equal(rows.length,3);
   for(const row of rows){
    for(const key of ['name','move','toggle','status'])assert.ok(Math.abs(row[key]-rows[0][key])<1,`${locale} ${width} ${key}`);
    assert.ok(row.offset<2&&row.overlap<=0,`${locale} ${width} action alignment`);
   }
  }
 }
});
test('long account, provider, device, key and model labels stay readable at all list widths',async t=>{
 for(const locale of ['zh-CN','en']){
  const page=await pageFor(t,locale);
  const label='LongName'.repeat(5);
  await transform(page,'/api/accounts',data=>{
   data.accounts[0].policy.name=label;
   data.ap[0].devices[0].name=label;
   data.catalog['rb-deepseek'].name=label;
   const models=Array.from({length:32},(_,i)=>label.repeat(3)+i);
   data.models=models.map(model=>'rb-deepseek/'+model);
   data.accounts[0].policy.models=data.models;
   data.providers['rb-deepseek']=models;
   for(const row of data.keyPools['rb-deepseek'].rows)row.offered=models;
  });
  const checks=[['accounts','.person strong','.connections'],['accounts/models/team-0','.accessModel','.accessModel summary'],['accounts/edit/team-0','.grants label'],['providers','.supplierName strong','.supplierInfo'],['providers/edit/rb-deepseek','.providerModels label'],['providers/add','.vendors button']];
  for(const [hash,selector,expand] of checks){
   await open(page,hash,selector);
   if(expand)await page.locator(expand).first().click();
   for(const width of [320,390,768,1024,1440]){
    await page.setViewportSize({width,height:844});
    const overflow=await page.evaluate(()=>[document.documentElement,...document.querySelectorAll('.supplierName strong,.supplierKey,.keyRow,.keyMask,.permissions,.connectedDevice,.modelTools,.grants label,.modelGroup label,.accessModel,.vendors button,.title')].filter(n=>n.offsetWidth&&n.scrollWidth>n.clientWidth+1).map(n=>[n.className||n.tagName,n.scrollWidth,n.clientWidth]));
    assert.deepEqual(overflow,[],locale+' '+hash+' '+width);
   }
  }
 }
});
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
       name:person.querySelector('strong').innerText,
       actionLabel:actions.children[0].getAttribute('aria-label'),
       moreLabel:more.querySelector('summary').getAttribute('aria-label'),
       icons:[actions.children[0],more.querySelector('summary')].map(el=>({box:rect(el),label:el.innerText,title:el.title})),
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
    for(const key of ['person','permissions','quota','actions']){
     assert.ok(Math.abs(row.rects[key].left-result.rows[0].rects[key].left)<1,`${locale} ${width} ${row.id} ${key} column`);
    }
    assert.deepEqual(row.personButtons,['connections'],`${locale} ${width} ${row.id} person controls`);
    assert.deepEqual(row.actionsChildren,['BUTTON','DETAILS'],`${locale} ${width} ${row.id} actions`);
    assert.equal(row.actionLabel,expectedActions+' · '+row.name);
    assert.equal(row.moreLabel,expectedMore+' · '+row.name);
    for(const {box,label,title} of row.icons){
     assert.ok(title.includes(row.name)&&!label.trim());
     if(width<=1000)assert.ok(box.width>=48&&box.height>=48);
    }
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
     assert.ok(Math.max(...centers)-Math.min(...centers)<2,`${locale} ${width} ${row.id} single row alignment`);
    }else if(width>700){
     assert.ok(rowBox.height<=120,`${locale} ${width} tablet account ${rowBox.height}`);
     assert.ok(row.rects.person.right<=row.rects.permissions.left+1);
     assert.ok(row.rects.quota.right<=row.rects.actions.left+1);
     assert.ok(row.rects.quota.top>=row.rects.person.bottom-1);
     const topCenter=(row.rects.person.top+row.rects.person.bottom)/2,targetCenter=(row.rects.permissions.top+row.rects.permissions.bottom)/2;
     assert.ok(Math.abs(topCenter-targetCenter)<6,`${locale} ${width} ${row.id} top row alignment`);
    }else{
     assert.ok(row.rects.person.bottom<=row.rects.permissions.top+1);
     assert.ok(row.rects.permissions.bottom<=row.rects.quota.top+1);
     assert.ok(row.rects.permissions.right<=row.rects.actions.left+1);
     assert.ok(row.rects.person.bottom<=row.rects.actions.top+1);
     assert.ok(row.rects.actions.bottom<=row.rects.quota.top+1);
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
 assert.ok(await page.getByRole('button',{name:'复制密码'}).isVisible());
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

test('custom provider uses full page route, single-line choices and clean action bar end to end',async t=>{
 const page=await pageFor(t,'zh-CN',1440,{viewport:{width:1440,height:1000}});
 await open(page,'providers/add','#editor .vendors button');
 await page.locator('#editor .vendorTools button').filter({hasText:'自定义供应商'}).click();
 await page.waitForURL(/#providers\/add\/custom$/);
 await page.locator('#editor input[maxlength="48"]').waitFor();
 const shell=await page.evaluate(()=>({
  dialog:document.querySelector('#dialog').open,
  detailHidden:document.querySelector('#detail').hidden,
  title:document.querySelector('#detail h1').textContent.trim(),
  back:document.querySelector('#detail .backLink').getAttribute('href')
 }));
 assert.deepEqual(shell,{dialog:false,detailHidden:false,title:'自定义供应商',back:'#providers/add'});
 for(const width of [320,390,1440]){
  await page.setViewportSize({width,height:900});
  const issues=await page.evaluate(()=>{
   const out=[],choices=[...document.querySelectorAll('#editor .choices')].find(c=>c.getAttribute('aria-label')==='上游协议');
   const buttons=[...choices.querySelectorAll('button')];
   if(buttons.length!==2)return ['missing protocol buttons'];
   const rects=buttons.map(b=>b.getBoundingClientRect());
   if(Math.abs(rects[0].width-rects[1].width)>1)out.push('unequal widths '+rects.map(r=>r.width));
   for(const b of buttons){
    const range=document.createRange();range.selectNodeContents(b);
    const tops=[...new Set([...range.getClientRects()].filter(r=>r.width>0).map(r=>Math.round(r.top)))];
    if(tops.length!==1)out.push('wrapped '+b.textContent+' lines='+tops.length);
   }
   if(choices.scrollWidth>choices.clientWidth+1)out.push('choices scroll '+choices.scrollWidth+'/'+choices.clientWidth);
   if(choices.getBoundingClientRect().right>innerWidth+1)out.push('choices past viewport');
   if(document.documentElement.scrollWidth>innerWidth)out.push('doc overflow');
   const va=document.querySelector('#editor .vendorActions'),cs=getComputedStyle(va),r=va.getBoundingClientRect(),er=document.querySelector('#editor').getBoundingClientRect();
   if(cs.position==='sticky')out.push('sticky vendorActions');
   if(parseFloat(cs.marginBottom)<0)out.push('negative margin bottom');
   if(cs.borderTopStyle!=='solid'||parseFloat(cs.borderTopWidth)<1)out.push('missing top rule');
   if(r.right>er.right+1||r.bottom>er.bottom+1)out.push('action bar escapes editor');
   return out;
  });
  assert.deepEqual(issues,[],'custom form geometry at '+width);
 }
 const protoButtons=page.locator('#editor .choices[aria-label="上游协议"] button');
 await protoButtons.filter({hasText:'Anthropic'}).click();
 assert.equal(await protoButtons.filter({hasText:'Anthropic'}).getAttribute('aria-pressed'),'true');
 assert.equal(await page.locator('#editor input[type="url"]').getAttribute('placeholder'),'https://api.example.com');
 await protoButtons.filter({hasText:'OpenAI Chat'}).click();
 assert.equal(await page.locator('#editor input[type="url"]').getAttribute('placeholder'),'https://api.example.com/v1');
 await page.locator('#detail .backLink').click();
 await page.waitForURL(/#providers\/add$/);
 await page.locator('#editor .vendors button').first().waitFor();
 assert.equal(await page.locator('#detail h1').innerText(),'添加供应商');
 assert.equal(await page.locator('#detail .backLink').getAttribute('href'),'#providers');

 await open(page,'providers/add/custom','#editor input[maxlength="48"]');
 assert.equal(await page.locator('#dialog').evaluate(d=>d.open),false);
 await page.locator('#editor input[maxlength="48"]').fill('自定义实验室');
 await page.locator('#editor input[type="url"]').fill('https://api.example.com/v1');
 await page.locator('#editor .keyEntry input').fill('sk-test-1234567890abcdef');
 await page.locator('#editor .keyEntry button').first().click();
 await page.locator('#editor .keyRow').first().waitFor();
 await page.locator('#editor .scopeHeading button').filter({hasText:'拉取模型'}).click();
 await page.locator('#editor .providerModels label').first().waitFor();
 assert.equal(await page.locator('#dialog').evaluate(d=>d.open),false);
 const modelChecks=await page.locator('#editor .providerModels input[type=checkbox]').evaluateAll(nodes=>nodes.map(n=>{
  const cs=getComputedStyle(n),r=n.getBoundingClientRect();
  return {w:r.width,h:r.height,radius:cs.borderTopLeftRadius,appearance:cs.appearance};
 }));
 assert.ok(modelChecks.length===3&&modelChecks.every(m=>m.w===16&&m.h===16&&m.radius==='4px'&&m.appearance==='none'),JSON.stringify(modelChecks));
 for(const id of ['demo-chat','demo-reasoner'])await page.locator('#editor .providerModels label').filter({hasText:id}).click();
 assert.equal(await page.locator('#editor .providerModels input[type=checkbox]:checked').count(),2);
 const save=page.locator('#editor .vendorActions .primary');
 assert.equal(await save.isEnabled(),true);
 await save.click();
 await page.waitForURL(/#providers$/);
 await page.locator('.supplier').filter({hasText:'自定义实验室'}).first().waitFor();
 assert.ok(await page.locator('.supplier').filter({hasText:'自定义实验室'}).first().innerText().then(t=>t.includes('demo-chat')),'saved supplier lists selected custom models');
 assert.equal(await page.locator('#dialog').evaluate(d=>d.open),false);
 assert.match(await page.locator('#notice').innerText(),/供应商已保存/);
});

test('all checkboxes chevrons and audit quota cells follow token rules',async t=>{
 const page=await pageFor(t,'zh-CN',1440,{viewport:{width:1440,height:1000}});
 await open(page,'accounts/edit/team-0','#editor .grants .modelList');
 for(const width of [390,1440]){
  await page.setViewportSize({width,height:900});
  const cbIssues=await page.evaluate(()=>{
   const out=[];
   const boxes=[...document.querySelectorAll('#editor input[type=checkbox]')].filter(n=>n.checkVisibility());
   if(boxes.length<5)out.push('too few checkboxes '+boxes.length);
   if(!boxes.some(b=>b.closest('.modelList'))||!boxes.some(b=>!b.closest('.modelList')))out.push('missing one checkbox group');
   for(const cb of boxes){
    const cs=getComputedStyle(cb),r=cb.getBoundingClientRect();
    if(r.width!==16||r.height!==16||cs.borderTopLeftRadius!=='4px'||cs.appearance!=='none')out.push('box style '+JSON.stringify([r.width,r.height,cs.borderTopLeftRadius,cs.appearance]));
    if(cb.checked&&(cs.backgroundColor!=='rgb(24, 38, 73)'||cs.borderTopColor!=='rgb(24, 38, 73)'))out.push('checked color '+cs.backgroundColor);
   }
   return out;
  });
  assert.deepEqual(cbIssues,[],'checkbox styles at '+width);
 }
 const labelIndex=await page.locator('#editor .grants .modelList input[type=checkbox]').evaluateAll(nodes=>nodes.findIndex(n=>!n.checked));
 assert.ok(labelIndex>=0,'at least one unchecked grant checkbox exists');
 const stableLabel=page.locator('#editor .grants .modelList label').nth(labelIndex),target=stableLabel.locator('input');
 const before=await target.isChecked();
 await stableLabel.click();
 assert.equal(await target.isChecked(),!before,'modelList label click toggles checkbox');
 await stableLabel.click();
 assert.equal(await target.isChecked(),before,'modelList label toggles back');

 const routes=[
  ['overview','.networkList'],
  ['accounts/models/team-0','.accessModel'],
  ['accounts/edit/team-0','#editor .grants'],
  ['providers','.supplierInfo'],
  ['providers/add','.vendors button'],
  ['providers/edit/rb-deepseek','.providerModels label'],
  ['audit','#daily .usageRow']
 ];
 const specs=[['.supplierInfo .chevron',null],['.accessModel summary',':before'],['.agentSetup summary',':after'],['#providerEmpty summary',':after'],['#bills .requestExpand',':after'],['.auditChoice',':after'],['.networkList>a',':after'],['#devices .deviceLink',':after']];
 for(const [hash,ready] of routes){
  await open(page,hash,ready);
  if(hash==='providers')await page.locator('.supplierInfo').first().click();
  if(hash==='accounts/models/team-0'){
   const dirIssues=await page.evaluate(()=>{
    const out=[];
    for(const d of document.querySelectorAll('.accessModel details')){
     const wasOpen=d.open;
     d.open=false;const closed=new DOMMatrix(getComputedStyle(d.querySelector('summary'),':before').transform);
     d.open=true;const openM=new DOMMatrix(getComputedStyle(d.querySelector('summary'),':before').transform);
     d.open=wasOpen;
     if(!(closed.b<-.99&&openM.a>.99))out.push('chevron direction '+closed.b+' -> '+openM.b);
    }
    return out;
   });
   assert.deepEqual(dirIssues,[],'accessModel chevron points right closed and down open');
  }
  for(const width of [390,1440]){
   await page.setViewportSize({width,height:900});
   const bad=await page.evaluate((specs)=>{
    const issues=[];
    for(const s of document.querySelectorAll('summary'))if(s.checkVisibility()&&getComputedStyle(s).listStyleType!=='none')issues.push('native summary marker');
    for(const [sel,pseudo] of specs)for(const node of document.querySelectorAll(sel)){
     const cs=getComputedStyle(node,pseudo||null);
     if(!cs.backgroundImage.includes('/logos/disclosure.svg'))issues.push(sel+' missing disclosure icon');
    }
    for(const node of document.querySelectorAll('.connections,.historyLink,.vendors button,.relayChoice')){
     if(getComputedStyle(node,':after').content!=='none')issues.push(node.className+' redundant arrow');
    }
    return issues;
   },specs);
   assert.deepEqual(bad,[],hash+' chevron tokens at '+width);
  }
 }
 await page.setViewportSize({width:1440,height:900});
 await open(page,'audit','#daily .usageRow');
 const headGap=await page.evaluate(()=>{
  const heads=[...document.querySelectorAll('.usageHead span')],text=n=>{const r=document.createRange();r.selectNodeContents(n);return r.getBoundingClientRect()},a=text(heads[4]),b=text(heads[5]),q=text(document.querySelector('#daily .usageRow .quotaLabel'));
  return {gap:b.left-a.right,align:getComputedStyle(heads[5]).textAlign,labelDelta:q.left-b.left};
 });
 assert.equal(headGap.align,'left');
 assert.ok(headGap.gap>=24,'daily quota and remaining headers separated: '+headGap.gap);
 assert.ok(Math.abs(headGap.labelDelta)<=1,'remaining header left aligns with quotaLabel left: '+headGap.labelDelta);
 for(const width of [320,390]){
  await page.setViewportSize({width,height:900});
  const quotaIssues=await page.evaluate(()=>{
   const out=[];
   for(const quota of document.querySelectorAll('#daily .usageRow .quota')){
    if(!quota.checkVisibility())continue;
    if(quota.classList.contains('noLimit')){
     if(getComputedStyle(quota,':before').display!=='block')out.push('noLimit label not block');
     continue;
    }
    const label=quota.querySelector('.quotaLabel').getBoundingClientRect(),pct=quota.querySelector('.quotaPercent').getBoundingClientRect(),bar=quota.querySelector('progress').getBoundingClientRect(),top=quota.getBoundingClientRect().top;
    if(label.top-top<16)out.push('label shares row with values '+(label.top-top));
    if(Math.abs(label.top-pct.top)>1)out.push('label and percent rows differ');
    if(Math.abs(label.left-bar.left)>1)out.push('label left not aligned to bar '+label.left+' vs '+bar.left);
    if(Math.abs(pct.right-bar.right)>1)out.push('percent right not aligned to bar');
    if(bar.top-Math.max(label.bottom,pct.bottom)<6)out.push('bar gap too small '+(bar.top-Math.max(label.bottom,pct.bottom)));
   }
   return out;
  });
  assert.deepEqual(quotaIssues,[],'mobile quota rhythm at '+width);
 }
});
