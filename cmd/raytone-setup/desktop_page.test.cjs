const {test} = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const launchBrowser=require('../../tools/browser.cjs');
const source = readFileSync(`${__dirname}/desktop_page.go`, 'utf8')
const [html, js] = source.split('const desktopPage = `')[1].split('`\n\nconst desktopJS = `')

test('wizard actions and receipts match the reviewed items in each language', async t => {
  const browser = await launchBrowser()
  t.after(() => browser.close())
  for (const locale of ['zh-CN','en-US']) {
    const page = await browser.newPage({locale})
    page.setDefaultTimeout(2500)
    const zh = locale === 'zh-CN'
    let preview, result
    let sequence = 0
    await page.route('**/*', route => {
      const req = route.request()
      const path = new URL(req.url()).pathname
      if (path === '/') return route.fulfill({contentType:'text/html', body:html.replace('` + host + `','localhost')})
      if (path === '/app.js') return route.fulfill({contentType:'text/javascript', body:js.trim().slice(0,-1)})
      if (path !== '/action') return route.abort()
      const action = req.postDataJSON().Action
      return route.fulfill({json:action==='backups'?{Backups:['20260101T000000Z-1234567890abcdef']}:action==='apply'?result:preview})
    })
    const start = async (statuses,count=0,restore=false) => {
      preview = {Ticket:'fixture', Models:['one'], Count:count, Clients:statuses.map((Status,i)=>({Name:['Codex','Cursor','OpenCode'][i],Status,Hint:'detail'}))}
      await page.goto(`http://127.0.0.1/?case=${++sequence}#`+'a'.repeat(64))
      if (restore) {
        await page.click('#backups')
        await page.click('#inspect')
      } else {
        await page.fill('#login input','fixture')
        await page.click('#detect')
      }
      await page.waitForSelector('#review')
    }
    for (const [items,action] of [[[],'redetect'],[['已跳过'],'redetect'],[['手动配置'],'manual'],[['手动配置','已跳过'],'manual'],[['无需修改'],'finish']]) {
      await start(items)
      assert.equal(await page.isVisible('#apply'),false)
      assert.equal(await page.getAttribute('#proceed','data-action'),action)
      if (action==='redetect') {
        await page.click('#proceed')
        await page.waitForSelector('#login')
        assert.equal(await page.inputValue('#login input'),'')
      }
      if (action==='manual') {
        await page.click('#proceed')
        assert.equal(await page.locator('#clients .client:focus').count(),1)
      }
    }
    for (const known of [true,false]) {
      await start(['待写入','手动配置','已跳过'],1)
      assert.match(await page.innerText('#apply'),/1/)
      result = {Count:1, Results:known?[{...preview.Clients[0],Status:'已写入'},...preview.Clients.slice(1)]:null}
      await page.click('#apply')
      await page.waitForSelector('#done')
      assert.match(await page.innerText('#title'),known?/1.*2/:zh?/结果待核对/:/Results need checking/)
      assert.equal(await page.locator('#tips .client').count(),3)
    }
    await start(['恢复原文件','恢复原文件','移除新增文件'],3,true)
    assert.match(await page.innerText('#apply'),zh?/还原 2 .*移除 1/:/Restore 2 .*remove 1/)
    await page.close()
  }
})
