const assert = require('node:assert/strict')
const fs = require('node:fs')
const vm = require('node:vm')

class Element {
  constructor(tag) {
    this.tag = tag
    this.dataset = {}
    this.children = []
  }
  get options() { return this.children }
  append(...items) { this.children.push(...items) }
  replaceChildren(...items) { this.children = items }
  querySelectorAll(tag) {
    return this.children.flatMap(el => el.tag === tag ? [el] : el.querySelectorAll(tag))
  }
  setAttribute(key, value) { this[key] = value }
  focus() {}
}

const nodes = new Map()
function get(id) {
  if (!nodes.has(id)) nodes.set(id, new Element(id))
  return nodes.get(id)
}

let posts = 0
const context = vm.createContext({
  document: {
    cookie: '', documentElement: {}, getElementById: get,
    createElement: tag => new Element(tag), querySelector: get, querySelectorAll: () => [],
  },
  navigator: {languages: ['de', 'en-US']},
  history: {replaceState() {}}, location: {hash: '#' + 'a'.repeat(64)},
  Option: class extends Element {
    constructor(text, value) { super('option'); this.textContent = text; this.value = value }
  },
  fetch() { posts++ }, window: {addEventListener() {}}, setTimeout() {},
})
const evaluate = code => vm.runInContext(code, context)
evaluate(fs.readFileSync(0, 'utf8'))
assert.equal(context.document.documentElement.lang, 'en')
const messages = evaluate('messages')
assert.deepEqual(Object.keys(messages.en).sort(), Object.keys(messages['zh-CN']).sort())
const statuses = ['已跳过', '手动配置', '无需修改', '待写入', '恢复原文件', '移除新增文件']
assert.equal(new Set(statuses.map(key => messages.en.status[key])).size, statuses.length)
for (const key of statuses) assert.doesNotMatch(messages.en.status[key], /\p{Script=Han}/u)
assert.match(messages.en.status['恢复原文件'], /Restore/)
assert.match(messages.en.status['移除新增文件'], /Remove/)

for (const languages of [[], ['fr'], ['enough'], ['zh-HK', 'en'], ['en-GB', 'zh']]) {
  context.navigator.languages = languages
  for (const preference of ['', 'invalid', 'en', 'zh-CN']) {
    context.document.cookie = 'other=en; raytone_setup_lang=' + preference
    const fallback = languages[0] === 'en-GB' ? 'en' : 'zh-CN'
    assert.equal(context.detectLanguage(), ['en','zh-CN'].includes(preference) ? preference : fallback)
  }
}

const data = {
  Ticket: 'pending', Models: ['m1', 'm2'], Codex: true, Count: 1,
  Clients: [{Name: 'Codex', Hint: '专用启动器', EnglishHint: 'Dedicated launcher', Status: '待写入', Paths: ['用户/config']}],
}
context.review(data)
get('choice').value = 'm2'
const details = () => get('clients').querySelectorAll('details')[0]
details().open = true
evaluate("activeError = {Error:'已取消', EnglishError:'Cancelled'}")
for (let i = 0; i < 8; i++) {
  const lang = i % 2 === 0 ? 'zh-CN' : 'en'
  get('language').onclick()
  assert.equal(context.detectLanguage(), lang)
  assert.equal(context.document.documentElement.lang, lang)
  assert.equal(get('warning').textContent, messages[lang].configWarn)
  assert.equal(get('alert').textContent, lang === 'en' ? 'Cancelled' : '已取消')
  assert.equal(get('choice').value, 'm2')
  assert.equal(evaluate('preview.Ticket'), 'pending')
  assert.equal(details().open, true)
  assert.equal(details().children[1].textContent, '用户/config')
  assert.equal(posts, 0)
}
