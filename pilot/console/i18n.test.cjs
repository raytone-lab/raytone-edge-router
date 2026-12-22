'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const {strings,chooseLanguage,translate,cookieHeader}=require('./i18n.js');
const catalog=require('../../internal/gateway/catalog.json');

test('only a supported choice overrides the first supported browser language',()=>{
 for(const [languages,expected] of [
  [[], 'zh-CN'],[['fr','ja'],'zh-CN'],[['fr','en-GB','zh'],'en'],
  [['zh-Hant-TW','en-US'],'zh-CN'],[['en','zh-CN'],'en'],[['en-','zh'],'zh-CN']
 ]){
  for(const cookie of ['','en-session=1','raytone_lang=unknown','raytone_lang=en-x','raytone_lang=zh','raytone_lang=%']){
   assert.equal(chooseLanguage(cookie,languages),expected,JSON.stringify({cookie,languages}));
  }
  for(const preference of ['en','zh-CN']){
   const cookie='other=1; '+cookieHeader(preference).split(';')[0]+'; last=2';
   assert.equal(chooseLanguage(cookie,languages),preference);
  }
 }
 assert.equal(chooseLanguage('',[],'en-US'),'en');
});

test('every static label, literal translation and built-in provider has English text',()=>{
 const labels=new Set();
 for(const file of ['index.html','app.js','uplinks.js']){
  const source=fs.readFileSync(path.join(__dirname,file),'utf8');
  for(const [,key] of source.matchAll(/'([^'\n]*\p{Script=Han}[^'\n]*)'/gu))labels.add(key);
  for(const [,key] of source.matchAll(/\bt\('([^'\n]*)'/g))labels.add(key);
  for(const [,key] of source.matchAll(/data-(?:page-title|i18n(?:-aria-label)?)="([^"]*)"/g))labels.add(key);
 }
 for(const {name,variant,family} of Object.values(catalog)){
  for(const key of [name,variant,family])if(key)labels.add(key);
 }
 const missing=[...labels].filter(key=>/[\p{Script=Han}，]/u.test(key)&&!Object.hasOwn(strings,key));
 assert.deepEqual(missing,[]);
});

test('translations preserve placeholder names and insert provided values exactly once',()=>{
 const fields=text=>[...text.matchAll(/\{(\w+)\}/g)].map(match=>match[1]).sort();
 for(const [zh,en] of Object.entries(strings)){
  assert.deepEqual(fields(en),fields(zh),zh);
  assert.doesNotMatch(en,/\p{Script=Han}/u);
  assert.equal(translate('zh-CN',zh),zh);
  for(const key of new Set(fields(zh))){
   const input='连接中 <test>& $& {ssid}';
   for(const lang of ['zh-CN','en']){
    assert.equal(translate(lang,zh,{[key]:input}).split(input).length-1,fields(zh).filter(k=>k===key).length,zh);
   }
  }
 }
 for(const count of [0,1,2,8]){
  assert.equal(translate('en','{count} 个模型',{count}),count+(count===1?' model':' models'));
  assert.equal(translate('en','{count} Token',{count:String(count)}),count+(count===1?' token':' tokens'));
  assert.equal(translate('en','剩余 {left} Token',{left:String(count)}),count+(count===1?' token left':' tokens left'));
  assert.equal(translate('en','{count} 把密钥',{count}),count+(count===1?' key':' keys'));
 }
});
