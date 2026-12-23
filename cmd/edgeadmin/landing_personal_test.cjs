const assert = require('node:assert/strict')
const launchBrowser = require('../../tools/browser.cjs')
const pages = JSON.parse(require('node:fs').readFileSync(0, 'utf8'))

async function check(browser) {
  const page = await browser.newPage()
  page.setDefaultTimeout(2500)
  const failures = []
  page.on('pageerror', error => failures.push(error.message))
  let state
  await page.context().route('**/*', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/welcome/seen') return route.fulfill({status: 204})
    if (path !== '/') failures.push(path)
    if (!pages[state] || path !== '/') return route.abort()
    return route.fulfill({contentType: 'text/html', body: pages[state], status: state === 'denied' ? 403 : 200})
  })
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', {value: {writeText(text) { window.copied = text }}})
  })
  const load = async name => {
    state = name
    await page.goto('http://127.0.0.1/')
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => resolve())))
  }
  const refresh = async name => {
    state = name
    await page.evaluate(() => pageRefresh())
  }
  const el = s => page.locator(s)
  const visible = s => el(s).isVisible()
  const search = q => el('input[type=search]').fill(q)
  const close = () => page.keyboard.press('Escape')
  await load('ready')
  const ids = await el('.row code').allTextContents()
  const eligible = ids.filter(id => !/image|embedding/.test(id))
  for (const q of ['', '  ', ' GLM ', ' image ', 'EMBEDDING', 'xxxx', 'KIMI', ...ids]) {
    await search(q)
    const found = ids.filter(id => id.includes(q.trim().toLowerCase()))
    const playable = found.filter(id => eligible.includes(id))
    assert.deepEqual(await el('.row:visible code').allTextContents(), found)
    assert.equal(await el('.count').innerText(), `找到 ${found.length} 个，共 6 个`)
    assert.equal(await visible('.play-entry'), !!playable.length)
    assert.equal(await visible('.catalog [data-play-empty]'), !!found.length && !playable.length)
    assert.equal(await visible('.catalog [data-search-clear]'), !found.length)
    if (playable.length) {
      await el('.play-entry').click()
      assert.equal(await el('#playground-model').inputValue(), playable[0])
      await close()
    } else {
      await page.evaluate(() => openPlayground())
      assert.equal(await visible('#playground-dialog'), false)
      if (!found.length) await el('.catalog [data-search-clear]').click()
    }
  }
  await search('')
  assert.deepEqual(await el('.row:has(.row-try) code').allTextContents(), eligible)
  for (const button of await el('.row-try').all()) {
    const id = await button.evaluate(b => b.closest('.row').querySelector('code').textContent)
    await button.click()
    assert.equal(await el('#playground-model').inputValue(), id)
    await close()
  }
  await search('glm')
  await el('.play-entry').click()
  await refresh('changed')
  assert.equal(await visible('#playground-dialog'), false)
  assert.equal(await visible('.play-entry'), false)
  assert.equal(await el('.row:visible').count(), 0)
  for (const name of ['images', 'embeddings']) {
    await load(name)
    assert.equal(await el('[data-playground-open]:visible').count(), 0)
    assert.ok(await visible('.catalog [data-play-empty]'))
  }
  await load('ready')
  await el('.play-entry').click()
  for (const name of ['pending', 'ready', 'spent', 'ready']) {
    await refresh(name)
    assert.equal(await el('#playground-send').isDisabled(), name !== 'ready')
    assert.equal(await visible('#playground-quota'), name !== 'ready')
    if (name !== 'ready') await page.evaluate(() => sendPlayground())
  }
  await refresh('offline')
  assert.ok(await visible('[data-retry]'))
  assert.doesNotMatch(await el('main').innerHTML(), /Private owner|deepseek|test-proof|data-tokens/)
  state = 'ready'
  await el('[data-retry]').click()
  await el('#owner').waitFor()
  await refresh('denied')
  assert.doesNotMatch(await el('main').innerHTML(), /Private owner|deepseek|test-proof|data-tokens/)
  await refresh('manual')
  assert.ok(await visible('.setup-unavailable'))
  assert.equal(await el('[data-setup-open], [data-setup-download], [data-copy="setup-link"]').count(), 0)
  for (const lang of ['ready', 'english']) {
    await load(lang)
    const en = lang === 'english'
    if (en) assert.doesNotMatch(await el('main').innerText(), /\p{Script=Han}/u)
    for (const [target, value, label] of [
      ['endpoint', process.env.PORTAL_URL+'v1', en ? 'Endpoint copied' : '已复制接口地址'],
      ['setup-link', process.env.PORTAL_URL+'#setup', en ? 'Computer setup link copied' : '已复制电脑配置链接'],
      ...ids.map((id, i) => ['model-'+i, id, en ? 'Model ID copied' : '已复制模型 ID'])
    ]) {
      const button = el(`[data-copy="${target}"]:visible`)
      await button.click()
      assert.equal(await page.evaluate(() => window.copied), value)
      assert.equal(await el('#feedback').textContent(), label)
      await page.evaluate(() => { document.execCommand = () => false; navigator.clipboard.writeText = () => { throw Error() } })
      await button.click()
      assert.equal(await page.evaluate(() => getSelection().toString()), value)
      assert.match(await el('#feedback').textContent(), /Ctrl/)
      await page.evaluate(() => { navigator.clipboard.writeText = text => { window.copied = text } })
    }
    await el('[data-setup-open]').click()
    await el('[data-setup-os="linux"]').click()
    for (const cpu of ['arm64', 'amd64']) {
      await el('#linux-cpu').selectOption(cpu)
      const link = el('[data-setup-download="linux"]')
      const file = `setup-linux-${cpu}.tar.gz`
      assert.equal(await link.getAttribute('href'), '/'+file)
      assert.equal(await link.getAttribute('download'), 'raytone-'+file)
      assert.match(await link.innerText(), cpu === 'arm64' ? /Linux ARM64/ : /Linux x64/)
    }
  }
  await load('welcome')
  await el('[data-setup-close]').last().click()
  assert.equal(await visible('#setup-dialog'), false)
  for (const width of [320, 390]) {
    await page.setViewportSize({width, height: 640})
    await load('phone')
    assert.equal(await visible('#setup-dialog'), false)
    assert.equal(await visible('[data-setup-open]'), false)
    if (process.env.PORTAL_SCREENSHOTS) await page.screenshot({path: `${process.env.PORTAL_SCREENSHOTS}/phone-${width}.png`})
    const box = await el('.mobile-try').boundingBox()
    assert.ok(box && box.y + box.height <= 640)
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    for (const item of await el('.action .copy-label').all()) {
      assert.ok(await item.evaluate(node => {
        const label = node.getBoundingClientRect()
        const icon = node.nextElementSibling.getBoundingClientRect()
        return label.bottom > icon.top && label.top < icon.bottom
      }))
    }
    await el('.mobile-try').click()
    assert.ok(await visible('#playground-dialog'))
    await close()
    await el('.mobile-copy').click()
    assert.equal(await page.evaluate(() => window.copied), process.env.PORTAL_URL+'#setup')
    for (const name of ['pending', 'spent', 'images']) {
      await refresh(name)
      assert.equal(await visible('.mobile-try'), false)
      assert.ok(await visible(name === 'images' ? '.mobile-actions [data-play-empty]' : '.mobile-quota'))
    }
  }
  const offline = await browser.newPage({javaScriptEnabled: false, viewport: {width: 320, height: 640}})
  for (const name of ['phone', 'manual']) {
    await offline.setContent(pages[name])
    assert.deepEqual(await offline.locator('.row code:visible').allTextContents(), ids)
    assert.equal(await offline.locator('#endpoint').innerText(), process.env.PORTAL_URL+'v1')
    assert.equal(await offline.locator('[data-playground-open]:visible, [data-setup-open]:visible').count(), 0)
    assert.equal(await offline.locator('a[download]:visible').count(), name === 'phone' ? 4 : 0)
  }
  assert.deepEqual(failures, [])
}

launchBrowser().then(async browser => {
  try { await check(browser) } finally { await browser.close() }
}).catch(error => { console.error(error); process.exitCode = 1 })
