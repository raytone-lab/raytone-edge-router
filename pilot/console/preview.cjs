'use strict';
const http = require('node:http');
const fs = require('node:fs');
const {randomUUID} = require('node:crypto');
const presets = require('../../internal/gateway/catalog.json');
const port = process.argv.includes('--ephemeral')?0:18882;
const now = () => Math.floor(Date.now()/1000);
const invalid = {error:'invalid'};
const conflict = {error:'conflict'};
const customModels = ['demo-chat','demo-reasoner','demo-vision'];
const previewClients = [
 {client:'codex',clientVersion:'0.44.0',endpoint:'/v1/responses'},
 {client:'claude-code',clientVersion:'2.1.5',endpoint:'/v1/messages'},
 {client:'opencode',clientVersion:'1.2.3',endpoint:'/v1/chat/completions'},
 {client:'omp',clientVersion:'0.9.1',endpoint:'/v1/chat/completions'},
 {client:'pi',clientVersion:'1.0.4',endpoint:'/v1/responses'},
 {client:'openclaw',clientVersion:'2025.9.1',endpoint:'/v1/messages'},
 {client:'magpie',clientVersion:'1.2.3',endpoint:'/v1/chat/completions'},
 {client:'cursor',clientVersion:'1.7.2',endpoint:'/v1/chat/completions'},
 {client:'crush',clientVersion:'0.8.0',endpoint:'/v1/messages'},
 {client:'continue',clientVersion:'1.0.1',endpoint:'/v1/chat/completions'},
 {client:'aider',clientVersion:'0.82.1',endpoint:'/v1/chat/completions'},
 {client:'goose',clientVersion:'1.5.0',endpoint:'/v1/responses'},
 {client:'qwen',clientVersion:'0.9.0',endpoint:'/v1/chat/completions'},
 {client:'hermes',clientVersion:'2.0.0',endpoint:'/v1/messages'},
 {client:'playground',clientVersion:'',endpoint:'/playground'},
 {client:'',clientVersion:'',endpoint:''}
];

function keyRow(offered, off=false, key='demo-'+randomUUID(), skip=[]){
 return {ref:key.slice(5),mask:'demo••••••••'+key.slice(-4),off,offered,skip};
}

function demo(){
 const catalog = {...presets}, providers = {}, providerEnabled = {}, keyPools = {};
 for(const id of ['rb-deepseek','rb-openai','rb-qwen']){
  const models = catalog[id].models;
  providers[id] = models.slice(0,id==='rb-qwen'?1:2);
  providerEnabled[id] = id!=='rb-qwen';
  const rows = [keyRow(models)];
  if(id==='rb-deepseek')rows.push(keyRow(models),keyRow(models,true));
  keyPools[id] = {revision:1,rows};
 }
 const routes = () => Object.entries(providers).flatMap(([id,models])=>models.map(model=>id+'/'+model));
 const accounts = [], sessions = [], calls = [], passwords = new Map();
 const password = () => 'Demo-'+randomUUID().slice(0,8);
 for(const [index,name] of ['设计组','研发组','访客'].entries()){
  const id = 'team-'+index, models = [routes().slice(0,2),routes().slice(1,4),[]][index];
  const policy = {id,name,models,limit:models.length?100000:0,wifi:true,revision:1};
  accounts.push({policy,synced:true,held:0,requests:0,used:0});
  passwords.set(id,password());
 }
 const start = now();
 const day = new Date((start+28800)*1000).toISOString().slice(0,10);
 const midnight = Date.parse(day+'T00:00:00+08:00')/1000;
 for(const [index,name] of ['MacBook Pro','iPad Air','工作站','访客手机'].entries()){
  const account = accounts[[0,0,1,2][index]], device = 'demo0'+index;
  const session = {id:'S00'+index,account:account.policy.id,device,name,band:index%2?'2.4 GHz':'5 GHz',start:start-5400+index*300,end:index===3?start-600:0,used:0};
  sessions.push(session);
  const models = account.policy.models;
  for(let count=0;models.length&&count<5+index;count++){
   const row = calls.length+1, used = 320+row*107, client = previewClients[row%previewClients.length];
   calls.push({row,id:'demo-request-'+row,account:session.account,session:session.id,device,model:models[count%models.length],used,at:Math.max(midnight,session.start+120+count*420),code:200,status:'done',...client});
   session.used+=used;account.used+=used;account.requests++;
  }
 }
 calls.sort((first,second)=>second.at-first.at);
 const management = {ssid:'Raytone-Admin',enabled:true,active:true,revision:1};
 const networks = ['Studio-5G','Raytone-Lab','Studio-Guest','Meeting Room','Home-Office','移动热点'].map((ssid,index)=>({
  ssid,radio:index<3?'radio1':'radio0',channel:['36','149','44','6','11','1'][index],
  encryption:['sae-mixed','sae','psk2'][index%3],signal:-39-index*5,supported:true
 }));
 const items = [0,1,3].map(index=>({...networks[index],id:randomUUID(),channel:index===3?'auto':networks[index].channel,active:!index,connected:!index}));
 const uplinks = {items,revision:1,enabled:true,conflict:false};
 function relayState(){
  const active=items.some(item=>item.active);
  let reason='';
  if(!uplinks.enabled)reason='off';
  else if(!active)reason='no-selection';
  return {...uplinks,running:!reason,reason};
 }
 function relay(body){
  if(!body)return relayState();
  const {action,id,radio,position,ssid,channel,encryption} = body;
  if(action==='scan')return {networks:networks.filter(net=>net.radio===radio)};
  if(body.revision!==uplinks.revision)return conflict;
  const index = items.findIndex(item=>item.id===id);
  if(id&&index<0)return conflict;
  if(action==='auto')uplinks.enabled=!!body.enabled;
  else if(action==='save'){
   const band = channel==='auto'?'radio0':'radio1';
   if(items.some(item=>item.id!==id&&item.ssid===ssid&&item.radio===band))return {error:'duplicate'};
   if(!id&&items.length>=32)return {error:'limit'};
   if(items[index]?.active)return {error:'active'};
   if(id)items.splice(index,1);
   const active = !!body.connect&&!items.some(item=>item.active);
   items.splice(position-1,0,{id:id||randomUUID(),ssid,channel,encryption,radio:band,active,connected:active});
  }else if(index<0)return invalid;
  else if(action==='move')items.splice(position-1,0,items.splice(index,1)[0]);
  else if(action==='remove'&&!items[index].active)items.splice(index,1);
  else if(action==='connect'||action==='disconnect'){
   for(const item of items)item.connected=item.active=action==='connect'&&item.id===id;
  }else return invalid;
  uplinks.revision++;
  return relayState();
 }
 function devices(){
  const current = items.find(item=>item.connected);
  const ap = ['2.4 GHz','5 GHz'].map((band,index)=>({band,ssid:'Raytone-Demo',channel:index?Number(current?.channel)||36:6,devices:[]}));
  let online=0;
  for(const session of sessions.filter(item=>!item.end)){
   const owner = session.account, ownerName = accounts.find(item=>item.policy.id===owner).policy.name;
   ap.find(item=>item.band===session.band).devices.push({id:session.device,session:session.id,name:session.name,owner,ownerName,ip:'192.0.2.'+(10+online),signal:-44-online*8,seconds:now()-session.start});
   online++;
  }
  return {ap,online,route:current?'wwan':'wan',wan:current?'down':'up',relay_channel:current?.channel==='auto'?6:current?.channel,setup:{accounts:accounts.length,providers:Object.keys(providers).length}};
 }
 function supplier(action,change){
  const {keys,models,name,url,protocol,ref} = change;
  const id = change.id||'custom-'+randomUUID();
  if(change.id&&!Object.hasOwn(catalog,id))return invalid;
  const pool = keyPools[id];
  if(action==='reveal-provider')return pool?.rows.some(row=>row.ref===ref)?{key:'demo-'+ref}:invalid;
  if(pool?.revision!==change.revision)return conflict;
  if(action==='provider-switch'&&pool)return {enabled:providerEnabled[id]=!!change.enabled};
  const offered = catalog[id]?.models||customModels;
  if(action==='fetch-models')return {preview:randomUUID(),counts:keys.map(key=>key.off?0:offered.length),offers:keys.map(key=>key.off?[]:offered),models:offered};
  if(action!=='providers')return invalid;
  if(JSON.stringify(change.previous)!==JSON.stringify(providers[id]))return conflict;
  const selected=new Set(change.remove?[]:models),prefix=id+'/',affected=[];
  for(const {policy} of accounts){
   const routes=policy.models.filter(route=>route.startsWith(prefix)&&!selected.has(route.slice(prefix.length)));
   if(!routes.length)continue;
   const confirmed=change.revocations?.[policy.id];
   if(confirmed?.revision!==policy.revision||!Array.isArray(confirmed.routes)||JSON.stringify(confirmed.routes.sort())!==JSON.stringify(routes.sort()))return conflict;
   affected.push({policy,routes});
  }
  if(Object.keys(change.revocations||{}).length!==affected.length)return conflict;
  if(change.remove){
   delete providers[id];delete providerEnabled[id];delete keyPools[id];
   if(!Object.hasOwn(presets,id))delete catalog[id];
  }else{
   if(!keys.some(key=>!key.off)||models.some(model=>!offered.includes(model)))return invalid;
   const rows = keys.map(key=>{
    const old = pool?.rows.find(row=>row.ref===key.ref);
    const value = old?'demo-'+old.ref:/^demo-[a-f0-9-]{36}$/.test(key.key)?key.key:'demo-'+randomUUID();
    return keyRow(offered,key.off,value,key.skip);
   });
   if(!change.id)catalog[id]={name,url,protocol,models:offered};
   providers[id]=models;providerEnabled[id]??=true;keyPools[id]={rows,revision:(pool?.revision||0)+1};
  }
  for(const {policy,routes} of affected){
   policy.models=policy.models.filter(route=>!routes.includes(route));
   policy.revision++;
  }
  return {ok:true,id};
 }
 function removable({policy,synced}){
  return !policy.wifi&&synced&&!sessions.some(item=>item.account===policy.id)&&!calls.some(item=>item.account===policy.id);
 }
 function accountApi(body){
  if(!body)return {accounts:accounts.map(account=>({...account,removable:removable(account)})),ap:devices().ap,wireless:true,day,defaultLimit:100000,maxProviderModels:128,providers,providerEnabled,keyPools,catalog,presets:Object.keys(presets),models:routes(),url:'http://preview.invalid/v1'};
  const {action,id,session,before,models,limit,wifi,revision} = body;
  if(body.provider)return supplier(action,body.provider);
  if(action==='sessions')return {sessions:sessions.filter(item=>item.account===id)};
  if(action==='audit')return {calls:calls.filter(call=>(!id||call.account===id)&&(!session||call.session===session)&&(!body.day||new Date((call.at+28800)*1000).toISOString().slice(0,10)===body.day)&&(!before||call.row<before)).slice(0,100)};
  if(action==='disconnect'){
   const target = sessions.find(item=>item.id===session);
   if(!target||target.end||target.account!==id||target.device!==body.device)return conflict;
   target.end=now();return {ok:true};
  }
  const account = accounts.find(item=>item.policy.id===id);
  if(action!=='create'&&(!account||revision!==account.policy.revision))return conflict;
  const result = {id:id||randomUUID(),synced:true,wireless:true};
  if(action==='remove'){
   if(!removable(account))return {error:'history'};
   accounts.splice(accounts.indexOf(account),1);passwords.delete(id);return result;
  }
  if(action==='create'||action==='edit'){
   const name = body.name.trim();
   if(!name||models.some(model=>!routes().includes(model)))return invalid;
   if(accounts.some(item=>item!==account&&item.policy.name===name))return {error:'duplicate'};
   const policy = {id:result.id,name,wifi,models,limit,revision:(revision||0)+1};
   if(account)account.policy=policy;
   else accounts.push({policy,synced:true,held:0,used:0,requests:0});
  }else if(action==='rotate')account.policy.revision++;
  else if(action!=='reveal')return invalid;
  if(action==='rotate'||(action==='edit'&&!wifi)){
   for(const item of sessions)if(item.account===id&&!item.end)item.end=now();
  }
  if(action==='rotate'||action==='create')passwords.set(result.id,password());
  if(action!=='edit')result.pass=passwords.get(result.id);
  return result;
 }
 return (path,body)=>{
  if(path==='/api/accounts')return accountApi(body);
  if(path==='/api/devices')return devices();
  if(path==='/api/uplinks')return relay(body);
  if(path==='/api/management'){
   if(body){
    if(body.revision!==management.revision)return conflict;
    management.enabled=management.active=!!body.enabled;management.revision++;
   }
   return management;
  }
  return invalid;
 };
}

let api = demo();
const server=http.createServer(async (request,response)=>{
 const host='127.0.0.1:'+server.address().port;
 const {url,headers,method} = request;
 response.setHeader('Cache-Control','no-store');
 if(headers.host!==host||(headers.origin&&headers.origin!=='http://'+host)||!['GET','POST'].includes(method))return response.writeHead(403).end();
 const path = url.split('?')[0];
 if(path.startsWith('/api/')){
  response.setHeader('Content-Type','application/json');
  try{
   let body;
   if(method==='POST'){
    if(headers['x-edge-console']!=='1'||headers['content-type']!=='application/json')return response.writeHead(403).end();
    let text='';request.setEncoding('utf8');
    for await(const part of request){text+=part;if(text.length>262144)return response.writeHead(413).end()}
    body=JSON.parse(text);
    if(path==='/api/reset'){api=demo();return response.end('{}')}
   }
   const result = api(path,body);
   return response.writeHead(result.error?400:200).end(JSON.stringify(result));
  }catch{return response.writeHead(400).end(JSON.stringify(invalid))}
 }
 const file = path==='/'?'/index.html':path;
 if(method!=='GET'||!/^\/(index\.html|navigation\.test\.html|tokens\.css|app\.css|i18n\.js|app\.js|uplinks\.js|favicon\.svg|logos\/[\w.-]+\.svg)$/.test(file))return response.writeHead(404).end();
 fs.readFile(__dirname+file,'utf8',(error,text)=>{
  if(error)return response.writeHead(404).end();
  const type = {html:'text/html',css:'text/css',js:'text/javascript',svg:'image/svg+xml'}[file.split('.').pop()];
  response.setHeader('Content-Type',type+'; charset=utf-8');
  response.end(file==='/index.html'?text.replace('<html lang="zh-CN">','<html lang="zh-CN" data-demo>'):text);
 });
});
if(require.main===module)server.listen(port,'127.0.0.1',()=>console.log('http://127.0.0.1:'+server.address().port));
module.exports=server;
