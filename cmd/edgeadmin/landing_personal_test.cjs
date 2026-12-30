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
  const checkModelActions = async () => {
    const aligned = await el('.row:visible').evaluateAll(rows => {
      const heading = document.querySelector('.model-head span')
      const title = document.createRange()
      title.selectNodeContents(heading)
      const start = heading.offsetWidth ? title.getBoundingClientRect().left : null
      return rows.every(row => {
        const copy = row.querySelector('[data-copy]').getBoundingClientRect()
        const play = row.querySelector('[data-playground-open]')?.getBoundingClientRect()
        const code = row.querySelector('code')
        const name = code.getBoundingClientRect()
        const rect = row.getBoundingClientRect()
        if (innerWidth<=640) {
          if (getComputedStyle(code).gridRowStart !== '1') return false
          if (Math.abs(name.top - rect.top - parseFloat(getComputedStyle(row).paddingTop)) > 1) return false
          const usage = row.querySelector('.model-usage')
          if (usage && usage.offsetWidth) {
            const ub = usage.getBoundingClientRect()
            if (ub.top < name.bottom + 1 || ub.bottom > rect.bottom + 1) return false
          }
        }
        if (start !== null && Math.abs(start-name.left)>1) return false
        if (Math.abs(copy.top+copy.bottom-rect.top-rect.bottom)>3) return false
        if (name.height<=parseFloat(getComputedStyle(code).lineHeight)+1) {
          if (innerWidth>=1056 && rect.height>44) return false
          if (innerWidth<=640 && !row.querySelector('.model-usage') && rect.height>56) return false
        }
        const logo = row.querySelector('.badge use')
        if (logo) {
          const mark = logo.getBoundingClientRect()
          const slot = logo.closest('.badge').getBoundingClientRect()
          const offset = Math.hypot(mark.x+mark.width/2-slot.x-slot.width/2,mark.y+mark.height/2-slot.y-slot.height/2)
          if (!mark.width || !mark.height || offset > slot.width/10) return false
        }
        return Math.abs(rect.right-copy.right)<1 && name.right<=(play||copy).left && (!play || play.right<=copy.left)
      })
    })
    assert.ok(aligned, 'Keep single-line rows compact, align model names with their heading and center marks and trailing actions')
    const copyAxis = await page.evaluate(() => {
      if (innerWidth > 640) return true
      const mc = document.querySelector('.mobile-copy')
      if (!mc || !mc.checkVisibility({opacityProperty:true})) return true
      const h1 = document.querySelector('main h1'), wrap = document.querySelector('main.wrap')
      const icon = mc.querySelector('svg')?.getBoundingClientRect(), box = mc.getBoundingClientRect(), hb = h1.getBoundingClientRect(), wr = wrap.getBoundingClientRect()
      if (!icon || box.height < 48 || box.width < 48) return false
      const sameRow = Math.abs(box.top - hb.top) < hb.height
      if (sameRow ? box.left < hb.right + 7 : box.top < hb.bottom) return false
      const mt = document.querySelector('.mobile-try'), mtVisible = mt && mt.checkVisibility({opacityProperty:true})
      if (mtVisible && Math.abs(mt.getBoundingClientRect().top - box.top) < 2) return Math.abs(mt.getBoundingClientRect().left - icon.right - 8) <= 1.5
      return Math.abs(icon.right - wr.right) <= 1.5
    })
    assert.ok(copyAxis, 'mobile copy icon aligns with content right edge or spacing token gap at ' + await page.evaluate(() => innerWidth))
  }
  await load('ready')
  const ids = await el('.row code').allTextContents()
  const eligible = ids.filter(id => !/image|embedding/.test(id))
  const iconsVisible = (scope, expected) => scope.locator('svg.icon').evaluateAll((icons, show) =>
    icons.length > 0 && icons.every(icon => icon.checkVisibility({opacityProperty:true, visibilityProperty:true}) === show), expected)
  const rows = el('.row')
  const firstRow = rows.first()
  const endpoint = el('[data-copy="endpoint"]')
  await page.emulateMedia({reducedMotion:'reduce'})
  await page.mouse.move(0,0)
  assert.ok(await iconsVisible(rows,false))
  assert.ok(await iconsVisible(endpoint,true))
  assert.ok(await iconsVisible(el('.access [data-copy="setup-link"]'),true))
  assert.ok(await iconsVisible(el('.play-entry'),true))
  for (const row of await rows.all()) {
    await row.scrollIntoViewIfNeeded()
    const before = await row.locator('code').boundingBox()
    await row.locator('code').hover()
    assert.ok(await iconsVisible(row,true))
    assert.deepEqual(await row.locator('code').boundingBox(), before)
  }
  await endpoint.hover()
  assert.ok(await iconsVisible(endpoint,true))
  assert.ok(await iconsVisible(rows,false))
  await page.mouse.move(0,0)
  assert.ok(await iconsVisible(endpoint,true))
  assert.ok(await iconsVisible(el('.access [data-copy="setup-link"]'),true))
  await el('.play-entry').focus()
  await page.keyboard.press('Tab')
  assert.ok(await firstRow.locator('.row-try').evaluate(node => node === document.activeElement))
  assert.ok(await iconsVisible(firstRow,true))
  await page.keyboard.press('Tab')
  await page.keyboard.press('Enter')
  assert.equal(await page.evaluate(() => window.copied),ids[0])
  await page.keyboard.press('Tab')
  assert.ok(await iconsVisible(rows.nth(1),true))
  assert.ok(await firstRow.locator('.copy-check').evaluate(icon => icon.checkVisibility({opacityProperty:true})))
  await endpoint.focus()
  assert.ok(await iconsVisible(endpoint,true))
  const rules = el('.limits summary')
  assert.ok(await visible('.usage-info > .note'))
  assert.equal(await visible('.limits p'),false)
  await rules.press('Enter')
  assert.ok(await visible('.limits p'))
  await refresh('pending')
  assert.ok(await visible('.limits p'))
  await rules.press('Enter')
  assert.equal(await visible('.limits p'),false)
  await page.emulateMedia({reducedMotion:'no-preference'})
  await load('ready')
  const touch = await browser.newPage({hasTouch:true,viewport:{width:1280,height:900}})
  await touch.setContent(pages.ready)
  assert.ok(await iconsVisible(touch.locator('.row,.action'),true))
  await touch.locator('.row-try').first().tap()
  assert.equal(await touch.locator('#playground-model').inputValue(),eligible[0])
  await touch.close()
  for (const q of ['', '  ', ' GLM ', ' image ', 'EMBEDDING', 'xxxx', 'KIMI', ...ids]) {
    await search(q)
    const found = ids.filter(id => id.includes(q.trim().toLowerCase()))
    const playable = found.filter(id => eligible.includes(id))
    assert.deepEqual(await el('.row:visible code').allTextContents(), found)
    assert.equal(await el('.count').innerText(), found.length === ids.length ? String(ids.length) : `${found.length} / ${ids.length}`)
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
      if (!found.length) {
        assert.equal(await el('[data-search-clear]:visible').count(),1)
        assert.equal(await visible('.model-head'),false)
        await el('.catalog [data-search-clear]').click()
        assert.deepEqual(await el('.row:visible code').allTextContents(),ids)
        assert.ok(await el('input[type=search]').evaluate(input=>input===document.activeElement))
      }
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
    await page.setViewportSize({width:1440,height:1000})
    await checkModelActions()
    const desktopType = await page.evaluate(() => {
      const bad = []
      for (const node of document.querySelectorAll('main *')) {
        if (!node.checkVisibility({opacityProperty:true}) || node.closest('button:disabled')) continue
        if (![...node.childNodes].some(n => n.nodeType === 3 && n.textContent.trim())) continue
        const cs = getComputedStyle(node), fs = parseFloat(cs.fontSize)
        if (!['400','600'].includes(cs.fontWeight) || !Number.isInteger(fs) || fs < 12) bad.push(node.tagName + ':' + cs.fontSize + '/' + cs.fontWeight)
      }
      if (getComputedStyle(document.querySelector('.manual-line a.note')).color !== 'rgb(24, 38, 73)') bad.push('link token')
      return bad
    })
    assert.deepEqual(desktopType, [])
    if (en) assert.doesNotMatch(await el('main').innerText(), /\p{Script=Han}/u)
    if (process.env.PORTAL_SCREENSHOTS && !en) await page.screenshot({path: `${process.env.PORTAL_SCREENSHOTS}/desktop.png`,fullPage:true})
    for (const button of await el('.row-action').all()) {
      const id = await button.evaluate(b => b.closest('.row').querySelector('code').textContent)
      assert.ok((await button.getAttribute('aria-label')).includes(id))
      assert.equal(await button.innerText(), '')
    }
    for (const [target, value, label] of [
      ['endpoint', process.env.PORTAL_URL+'v1', en ? 'Endpoint copied' : '已复制接口地址'],
      ['setup-link', process.env.PORTAL_URL+'#setup', en ? 'Computer setup link copied' : '已复制电脑配置链接'],
      ...ids.map((id, i) => ['model-'+i, id, en ? 'Model ID copied' : '已复制模型 ID'])
    ]) {
      const button = el(`[data-copy="${target}"]:visible`)
      await button.click()
      assert.equal(await page.evaluate(() => window.copied), value)
      assert.equal(await el('#feedback').textContent(), label)
      assert.ok(await button.locator('.copy-check').isVisible())
      await page.evaluate(() => { document.execCommand = () => false; navigator.clipboard.writeText = () => { throw Error() } })
      await button.click()
      assert.equal(await page.evaluate(() => getSelection().toString()), value)
      assert.match(await el('#feedback').textContent(), /Ctrl/)
      assert.ok(await button.locator('.copy-sheets').isVisible())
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
  const checkMobileRhythm = async label => {
    const issues = await page.evaluate(() => {
      const out = [], vis = n => n.checkVisibility({opacityProperty:true,visibilityProperty:true})
      const keys = [...document.querySelectorAll('.access .key')].filter(vis).map(n => n.getBoundingClientRect().left)
      const icons = [...document.querySelectorAll('.access .action .icon')].filter(vis).map(n => n.getBoundingClientRect().left)
      const codeLefts = [...document.querySelectorAll('.access .action code')].map(n => n.getBoundingClientRect().left)
      if (keys.length && !keys.every(x => Math.abs(x - keys[0]) < 1)) out.push('label axis')
      if (icons.length && !icons.every(x => Math.abs(x - icons[0]) < 1)) out.push('icon axis')
      if (codeLefts.length && !codeLefts.every(x => Math.abs(x - codeLefts[0]) < 1)) out.push('url axis')
      for (const code of document.querySelectorAll('.access .action code')) {
        const r = code.getBoundingClientRect(), range = document.createRange()
        range.selectNodeContents(code)
        const tops = [...new Set([...range.getClientRects()].map(b => Math.round(b.top * 10)))]
        if (tops.length !== 1) out.push('wrapped ' + code.id)
        const icon = code.closest('.action').querySelector('.icon').getBoundingClientRect()
        if (r.right > icon.left + 1) out.push('overlap ' + code.id)
        if (code.scrollWidth > code.clientWidth + 1) out.push('overflow ' + code.id)
        if (!vis(code.closest('.action').querySelector('.icon'))) out.push('copy icon hidden')
      }
      for (const node of document.querySelectorAll('main *, header *')) {
        if (!vis(node) || node.closest('button:disabled')) continue
        if (![...node.childNodes].some(n => n.nodeType === 3 && n.textContent.trim())) continue
        const cs = getComputedStyle(node), fs = parseFloat(cs.fontSize)
        if (!['400','600'].includes(cs.fontWeight) || !Number.isInteger(fs) || fs < 12) out.push('type ' + node.tagName + ':' + cs.fontSize + '/' + cs.fontWeight)
      }
      for (const s of document.querySelectorAll('.stats strong')) if (getComputedStyle(s).fontSize !== '16px') out.push('stats size')
      for (const a of document.querySelectorAll('.held a,.quota-hint a')) {
        if (!vis(a)) continue
        const b = a.getBoundingClientRect()
        if (b.width < 48 || b.height < 48) out.push('refresh target ' + b.width + 'x' + b.height)
      }
      const link = document.querySelector('.manual-line a.note')
      if (link && getComputedStyle(link).color !== 'rgb(24, 38, 73)') out.push('link color')
      const mt = document.querySelector('.mobile-try')
      if (mt) {
        if (getComputedStyle(mt).borderTopLeftRadius !== '8px') out.push('mobile try radius')
        const circle = mt.querySelector('circle')
        if (!circle || getComputedStyle(circle).display === 'none') out.push('mobile try icon')
      }
      const hw = document.querySelector('header .wrap')
      if (hw.scrollWidth > hw.clientWidth + 1 || hw.getBoundingClientRect().height > 56) out.push('header wrap ' + hw.getBoundingClientRect().height)
      if (document.documentElement.scrollWidth > innerWidth) out.push('doc overflow')
      return out
    })
    assert.deepEqual(issues, [], label)
  }
  for (const width of [320, 390]) {
    await page.setViewportSize({width, height: 640})
    await load('phone')
    assert.equal(await visible('#setup-dialog'), false)
    assert.equal(await visible('[data-setup-open]'), false)
    if (process.env.PORTAL_SCREENSHOTS) await page.screenshot({path: `${process.env.PORTAL_SCREENSHOTS}/phone-${width}.png`})
    await checkModelActions()
    await checkMobileRhythm('phone at ' + width)
    assert.ok(await iconsVisible(el('.row,.action'),true))
    const box = await el('.mobile-try').boundingBox()
    assert.ok(box && box.y + box.height <= 640)
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    for (const item of await el('.action,.row-action,.mobile-try,.mobile-copy,.play-entry').all()) {
      assert.ok(await item.evaluate(node => {
        const box = node.getBoundingClientRect()
        const icon = node.querySelector('svg').getBoundingClientRect()
        return box.width >= 48 && box.height >= 48 && icon.width > 0 && icon.left >= box.left && icon.right <= box.right && node.getAttribute('aria-label') && node.title
      }), await item.getAttribute('aria-label'))
    }
    await el('.mobile-try').click()
    assert.ok(await visible('#playground-dialog'))
    await close()
    await el('.mobile-copy').click()
    assert.equal(await page.evaluate(() => window.copied), process.env.PORTAL_URL+'#setup')
    for (const name of ['pending', 'spent', 'images', 'held']) {
      await refresh(name)
      assert.equal(await visible('.mobile-try'), name === 'held')
      assert.equal(await el('.mobile-quota').count(), 0)
      if (name === 'pending' || name === 'spent') {
        assert.ok(await visible('.summary #quota-status'))
        assert.equal(await el('main [data-refresh]:visible').count(), 1)
        assert.ok(await el('.mobile-actions').evaluate(n => n.getBoundingClientRect().height <= 49))
      } else if (name === 'held') {
        assert.equal(await visible('#quota-status'), false)
        assert.ok(await visible('.summary p.held'))
        assert.equal(await el('main [data-refresh]:visible').count(), 0)
      } else {
        assert.ok(await visible('.mobile-actions [data-play-empty]'))
      }
      await checkMobileRhythm(name + ' at ' + width)
    }
    await load('english')
    await checkMobileRhythm('english at ' + width)
  }
  const touchPortal = await browser.newPage({hasTouch:true, viewport:{width:390,height:844}})
  for (const name of ['ready', 'pending', 'spent']) {
    await touchPortal.setContent(pages[name])
    await touchPortal.emulateMedia({reducedMotion:'reduce'})
    assert.equal(await touchPortal.locator('main [data-refresh]:visible').count(), name === 'ready' ? 0 : 1)
    const bad = await touchPortal.evaluate(() => {
      const out = []
      for (const a of document.querySelectorAll('main .held a, main .quota-hint a')) {
        if (!a.checkVisibility({opacityProperty:true})) continue
        const r = a.getBoundingClientRect()
        if (r.width < 48 || r.height < 48) out.push(r.width + 'x' + r.height)
      }
      return out
    })
    assert.deepEqual(bad, [])
  }
  await touchPortal.close()
  for (const lang of ['en','zh-CN']) {
    await load('catalog-'+lang)
    for (const width of [320,390,768,1024,1440]) {
      await page.setViewportSize({width,height:844})
      await checkModelActions()
      const invariant = await page.evaluate(() => {
        const rows = [...document.querySelectorAll('.row')]
        const headings = document.querySelectorAll('.model-head span')
        const within = n => n.scrollWidth <= n.clientWidth+1
        if (!within(document.documentElement) || ![...document.querySelectorAll('.action,.manual-line,.catalog-head')].every(within)) return false
        const labels = [...document.querySelectorAll('.access .key')].filter(node=>node.offsetWidth)
        const icons = [...document.querySelectorAll('.access .action .icon')].filter(node=>node.getBoundingClientRect().width)
        const axis = node=>node.getBoundingClientRect().left
        if (!labels.every(node=>Math.abs(axis(node)-axis(labels[0]))<1)) return false
        if (!icons.every(node=>Math.abs(axis(node)-axis(icons[0]))<1)) return false
        if (innerWidth>=1056) {
          const text = document.createRange()
          const edges = [...document.querySelectorAll('.access code,.manual-line .note')].map(node=>{
            text.selectNodeContents(node)
            return text.getBoundingClientRect().right
          })
          if (Math.max(...edges)-Math.min(...edges)>1) return false
        }
        return rows.every(row => {
          const code = row.querySelector('code').getBoundingClientRect()
          const action = row.querySelector('.row-actions').getBoundingClientRect()
          return within(row) && [...row.querySelectorAll('.model-requests,.model-tokens')].every((n,i) => {
            if (!n.offsetWidth) return innerWidth<=640
            const cell = n.getBoundingClientRect()
            return within(n) && cell.right<=action.left && (innerWidth<=640 ? cell.top>=code.bottom-1 : cell.left>=code.right && Math.abs(cell.right-headings[i+1].getBoundingClientRect().right)<1)
          })
        })
      })
      assert.ok(invariant,lang+' client fields, data columns and long identifiers at '+width)
      const target=el('.row').nth(3)
      await target.locator('.row-try').click()
      const select=el('#playground-model')
      assert.equal(await el('#playground-model-name').textContent(),await target.locator('code').textContent())
      await select.selectOption({index:7})
      assert.equal(await el('#playground-model-name').textContent(),await select.inputValue())
      assert.ok(await el('#playground-dialog').evaluate(d=>d.scrollWidth<=d.clientWidth+1))
      await close()
      await target.locator('[data-copy]').click()
      assert.equal(await page.evaluate(()=>window.copied),await target.locator('code').textContent())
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
