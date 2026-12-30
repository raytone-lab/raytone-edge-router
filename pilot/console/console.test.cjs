'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');

const launchBrowser=require('../../tools/browser.cjs');
let browser;

function device(id, extra = {}) {
  return { id, name: id, owner: 'owner', ownerName: 'Demo', ip: '192.0.2.10', signal: -48, seconds: 120, ...extra };
}

function accessPoint(band, devices, extra = {}) {
  return { band, ssid: band === '5 GHz' ? 'Raytone-Edge-5G' : 'Raytone-Edge', channel: band === '5 GHz' ? 36 : 6, devices, ...extra };
}

function makeWorld(overrides = {}) {
  const world = {
    allowAnonymous: false,
    relayWired: false,
    requests: [],
    savedRequests: [],
    management: { ssid: 'Raytone-Admin', enabled: true, active: true, revision: 'a'.repeat(64) },
    uplinks: {
      enabled: true,
      conflict: false,
      revision: 'b'.repeat(64),
      items: [
        { id: 'u1', ssid: 'Studio-5G', radio: 'radio1', channel: '36', encryption: 'sae-mixed', active: true, connected: true },
        { id: 'u2', ssid: 'Raytone-Lab', radio: 'radio1', channel: '149', encryption: 'sae', active: false, connected: false }
      ]
    },
    scan: { radio1: [], radio0: [] },
    snapshot: {
      route: 'wwan',
      wan: 'down',
      relay_channel: 36,
      online: 1,
      setup: { accounts: 1, providers: 1 },
      ap: [accessPoint('2.4 GHz', [device('same')]), accessPoint('5 GHz', [device('same')])]
    },
    accounts: []
  };
  const result = { ...world, ...overrides };
  result.requests = [];
  result.savedRequests = [];
  return result;
}

function relayStatus(world) {
  const uplink = world.uplinks;
  const active = uplink.items.some(item => item.active);
  let reason = '';
  if (!uplink.enabled) reason = 'off';
  else if (uplink.conflict) reason = 'conflict';
  else if (!active) reason = 'no-selection';
  else if (world.relayWired) reason = 'wired';
  return { ...uplink, running: !reason, reason };
}

function sendJSON(response, status, payload) {
  response.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8', 'Cache-Control': 'no-store' });
  response.end(JSON.stringify(payload));
}

async function readBody(request) {
  let text = '';
  for await (const part of request) text += part;
  return text ? JSON.parse(text) : {};
}

function serveFile(response, pathname) {
  const names = { '/': 'index.html', '/tokens.css': 'tokens.css', '/app.css': 'app.css', '/i18n.js': 'i18n.js', '/app.js': 'app.js', '/uplinks.js': 'uplinks.js' };
  let file = names[pathname];
  if (!file && pathname.startsWith('/logos/')) file = pathname.slice(1);
  if (!file || file.includes('..')) { response.writeHead(404).end(); return; }
  const full = path.join(__dirname, file);
  if (!fs.existsSync(full)) { response.writeHead(404).end(); return; }
  const type = file.endsWith('.html') ? 'text/html' : file.endsWith('.css') ? 'text/css' : file.endsWith('.svg') ? 'image/svg+xml' : 'text/javascript';
  response.writeHead(200, { 'Content-Type': type + '; charset=utf-8' });
  response.end(fs.readFileSync(full));
}

async function startApp(world = makeWorld()) {
  const app = { world, requests: [], savedRequests: world.savedRequests };
  const server = http.createServer(async (request, response) => {
    const pathname = new URL(request.url, 'http://localhost').pathname;
    if (!pathname.startsWith('/api/')) { serveFile(response, pathname); return; }
    let body = {};
    if (request.method === 'POST') {
      try { body = await readBody(request); } catch { sendJSON(response, 400, { error: 'invalid' }); return; }
    }
    app.requests.push({ path: pathname, method: request.method, body });
    if (pathname === '/api/login') {
      if (body.pass === 'good') sendJSON(response, 200, { session: 'ok' });
      else sendJSON(response, 401, { error: 'login' });
      return;
    }
    if (!world.allowAnonymous && request.headers['x-edge-session'] !== 'ok') {
      sendJSON(response, 401, { error: 'login' });
      return;
    }
    if (pathname === '/api/logout') { sendJSON(response, 200, {}); return; }
    if (pathname === '/api/devices') { sendJSON(response, 200, world.snapshot); return; }
    if (pathname === '/api/management') {
      if (request.method === 'POST') {
        world.management = { ...world.management, enabled: !!body.enabled, active: !!body.enabled };
      }
      sendJSON(response, 200, world.management);
      return;
    }
    if (pathname === '/api/uplinks') {
      if (request.method === 'GET') { sendJSON(response, 200, relayStatus(world)); return; }
      const uplink = world.uplinks;
      if (body.action === 'scan') { sendJSON(response, 200, { networks: world.scan[body.radio] || [] }); return; }
      if (body.action === 'auto') uplink.enabled = !!body.enabled;
      else if (body.action === 'disconnect') {
        for (const item of uplink.items) if (item.id === body.id) item.active = item.connected = false;
      } else if (body.action === 'connect') {
        for (const item of uplink.items) {
          item.active = item.id === body.id;
          item.connected = item.id === body.id;
        }
      } else if (body.action === 'save') {
        world.savedRequests.push(body);
        const active = body.connect === true && !uplink.items.some(item => item.active);
        const item = { id: body.id || 'new-uplink', ssid: body.ssid, radio: body.channel === 'auto' ? 'radio0' : 'radio1', channel: body.channel, encryption: body.encryption, active, connected: active };
        const index = uplink.items.findIndex(old => old.id === body.id);
        if (index >= 0) uplink.items[index] = item;
        else uplink.items.push(item);
      }
      sendJSON(response, 200, relayStatus(world));
      return;
    }
    if (pathname === '/api/accounts') {
      if (request.method === 'POST') {
        if (body.action === 'audit') sendJSON(response, 200, { calls: [] });
        else if (body.action === 'sessions') sendJSON(response, 200, { sessions: [] });
        else sendJSON(response, 200, {});
        return;
      }
      sendJSON(response, 200, {
        accounts: world.accounts,
        ap: world.snapshot.ap,
        wireless: true,
        day: '2026-12-22',
        defaultLimit: 100000,
        maxProviderModels: 128,
        providers: {},
        providerEnabled: {},
        keyPools: {},
        catalog: {},
        presets: [],
        models: [],
        url: 'http://router.invalid/v1'
      });
      return;
    }
    sendJSON(response, 404, {});
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const port = server.address().port;
  app.url = 'http://localhost:' + port;
  app.loopbackUrl = 'http://127.0.0.1:' + port;
  app.close = () => new Promise(resolve => { server.close(resolve); server.closeAllConnections(); });
  return app;
}

async function openApp(app, options = {}) {
  const context = await browser.newContext({ viewport: options.viewport || { width: 1280, height: 900 } });
  const language = options.lang || 'zh-CN';
  await context.addCookies([{ name: 'raytone_lang', value: language, url: options.url || app.url }]);
  if (options.auth) {
    const token = options.auth;
    await context.addInitScript(value => {
      if (sessionStorage.getItem('edgeTestSeeded')) return;
      sessionStorage.setItem('edgeTestSeeded', '1');
      sessionStorage.setItem('edgeSession', value);
    }, token);
  }
  const page = await context.newPage();
  page.setDefaultTimeout(5500);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  page.on('console', message => { if (message.type() === 'error' && !message.text().includes('Failed to load resource')) errors.push(message.text()); });
  await page.goto((options.url || app.url) + '/' + (options.hash || '#overview'));
  return { context, page, errors };
}

async function waitText(page, selector, text) {
  await page.waitForFunction(([target, expected]) => (document.querySelector(target)?.textContent || '').includes(expected), [selector, text]);
}

function assertClean(errors) {
  assert.deepEqual(errors, []);
}

test.before(async () => {
  browser = await launchBrowser();
});

test.after(async () => {
  await browser?.close();
});

test('uplink status separates preference, selection, connection and server running state', async () => {
  const scenarios = [
    {
      name: 'running',
      world: makeWorld(),
      summary: '',
      badge: '已连接',
      button: '断开',
      settings: 1
    },
    {
      name: 'no selection',
      world: makeWorld({ uplinks: { enabled: true, conflict: false, revision: 'b'.repeat(64), items: [{ id: 'u1', ssid: 'Studio-5G', radio: 'radio1', channel: '36', encryption: 'sae-mixed', active: false, connected: false }] } }),
      summary: '无线中继已暂停，连接网络后恢复自动切换。',
      badge: '已保存备用',
      button: '连接',
      settings: 1
    },
    {
      name: 'selected not connected',
      world: makeWorld({ uplinks: { enabled: true, conflict: false, revision: 'b'.repeat(64), items: [{ id: 'u1', ssid: 'Studio-5G', radio: 'radio1', channel: '36', encryption: 'sae-mixed', active: true, connected: false }] } }),
      summary: '尚未连通',
      badge: '当前选用，尚未连通',
      button: '暂停中继',
      settings: 0
    },
    {
      name: 'one connected uplink',
      world: makeWorld({ uplinks: { enabled: true, conflict: false, revision: 'b'.repeat(64), items: [{ id: 'u1', ssid: 'Studio-5G', radio: 'radio1', channel: '36', encryption: 'sae-mixed', active: true, connected: true }] } }),
      summary: '尚无备用网络',
      badge: '已连接',
      button: '断开',
      settings: 0
    },
    {
      name: 'wired route',
      world: makeWorld({ relayWired: true }),
      summary: '正在使用有线 WAN，自动切换未运行。',
      badge: '已连接',
      button: '断开',
      settings: 1
    }
  ];
  for (const scenario of scenarios) {
    const app = await startApp(scenario.world);
    const view = await openApp(app, { hash: '#uplinks', auth: 'ok' });
    try {
      await view.page.locator('.relayRow').first().waitFor();
      assert.equal(await view.page.locator('#relaySummary').isVisible(), !!scenario.summary);
      if (!scenario.summary) assert.equal(await view.page.locator('#relayAuto').getAttribute('aria-checked'), 'true');
      const summary = await view.page.locator('#relaySummary').textContent();
      assert.ok(summary.includes(scenario.summary), scenario.name);
      assert.ok(!summary.includes('待机'), scenario.name);
      if (scenario.world.uplinks.items.length === 1 && scenario.world.uplinks.items[0].active) assert.ok(summary.includes('无法自动切换'), scenario.name);
      if (scenario.name === 'no selection') assert.ok(!summary.includes('依次尝试连接'), scenario.name);
      const row = view.page.locator('.relayRow').first();
      assert.equal((await row.locator('.badge').textContent()).trim(), scenario.badge, scenario.name);
      assert.equal((await row.locator('.actions button').first().textContent()).trim(), scenario.button, scenario.name);
      assert.equal(await view.page.locator('.relayRow .actions').getByRole('button', { name: /^设置 · / }).count(), scenario.settings, scenario.name);
      if (scenario.name === 'selected not connected') {
        assert.ok((await row.textContent()).includes('先暂停中继'));
        const settings = await view.page.locator('.relayRow .actions').getByRole('button', { name: /^设置 · / }).count();
        assert.equal(settings, 0);
      }
      assertClean(view.errors);
    } finally {
      await view.context.close();
      await app.close();
    }
  }
});

test('manual pause and auto preference use server state and explicit confirmations', async () => {
  const world = makeWorld({ uplinks: { enabled: true, conflict: false, revision: 'b'.repeat(64), items: [{ id: 'u1', ssid: 'Studio-5G', radio: 'radio1', channel: '36', encryption: 'sae-mixed', active: true, connected: false }] } });
  const app = await startApp(world);
  const view = await openApp(app, { hash: '#uplinks', auth: 'ok' });
  try {
    await waitText(view.page, '#relaySummary', '尚未连通');
    const pause = view.page.locator('.relayRow .actions button').first();
    assert.equal((await pause.textContent()).trim(), '暂停中继');
    await pause.click();
    const prompt = await view.page.locator('#question').textContent();
    assert.ok(prompt.includes('不会中断现有上游连接'));
    assert.ok(prompt.includes('本机热点可能短暂重连'));
    await view.page.locator('#confirmation button[value=ok]').click();
    await waitText(view.page, '#relaySummary', '无线中继已暂停');
    assert.equal(app.requests.filter(item => item.path === '/api/uplinks' && item.body.action === 'disconnect').length, 1);
    assert.equal(await view.page.locator('.relayRow .actions').getByRole('button', { name: /^设置 · / }).count(), 1);
    await view.page.locator('#relayAuto').click();
    await waitText(view.page, '#relaySummary', '自动切换已关闭');
    assert.equal(await view.page.locator('#relayAuto').getAttribute('aria-checked'), 'false');
    const auto = app.requests.filter(item => item.path === '/api/uplinks' && item.body.action === 'auto').at(-1);
    assert.equal(auto.body.enabled, false);
    assertClean(view.errors);
  } finally {
    await view.context.close();
    await app.close();
  }
});

test('admin hotspot has a fixed header entry, real status and existing close warning', async () => {
  const world = makeWorld();
  const app = await startApp(world);
  const view = await openApp(app, { hash: '#overview', auth: 'ok' });
  try {
    await waitText(view.page, '#managementStatus', '已开启');
    const link = view.page.locator('#adminHotspotLink');
    assert.equal(await link.isVisible(), true);
    assert.equal(await link.getAttribute('href'), '#management');
    assert.equal(await link.getAttribute('aria-label'), '管理员热点');
    const overview = view.page.locator('.networkList');
    assert.ok((await overview.textContent()).includes('无线中继'));
    assert.equal(await overview.locator('#relayEntry').getAttribute('href'), '#uplinks');
    assert.ok((await overview.textContent()).includes('管理员热点'));
    assert.equal(await overview.locator('#management').getAttribute('href'), '#management');
    assert.equal(await overview.locator('small:visible').count(), 0);
    const ends = await overview.locator('a > span').evaluateAll(nodes => nodes.map(n => n.getBoundingClientRect().right));
    assert.ok(Math.abs(ends[0] - ends[1]) < 1);
    assert.ok((await overview.locator('#management').textContent()).includes('已开启'));
    await link.click();
    await waitText(view.page, '#detail h1', '管理员热点');
    await view.page.locator('.adminPanel .switch').click();
    const warning = await view.page.locator('#question').textContent();
    assert.ok(warning.includes('关闭管理 Wi-Fi 会断开管理热点'));
    assert.ok(warning.includes('LAN 5'));
    await view.page.locator('#confirmation button[value=ok]').click();
    await waitText(view.page, '#detail', '已关闭');
    await view.page.locator('#detail .backLink').click();
    await waitText(view.page, '#managementStatus', '已关闭');
    assertClean(view.errors);
  } finally {
    await view.context.close();
  }
  world.allowAnonymous = true;
  const hidden = await openApp(app, { hash: '#overview', url: app.loopbackUrl });
  try {
    await hidden.page.waitForSelector('#main:not([hidden]), main:not([hidden])');
    await hidden.page.waitForTimeout(150);
    assert.equal(await hidden.page.locator('#adminHotspotLink').isVisible(), false);
    assert.equal(await hidden.page.locator('#management').isVisible(), false);
    assertClean(hidden.errors);
  } finally {
    await hidden.context.close();
    await app.close();
  }
});

test('overview separates router reachability, uplink certainty and hotspot coverage', async () => {
  const partialWorld = makeWorld({
    snapshot: {
      route: 'unknown',
      wan: 'down',
      relay_channel: 0,
      online: 1,
      setup: { accounts: 1, providers: 1 },
      ap: [accessPoint('2.4 GHz', [device('d1')]), accessPoint('5 GHz', [], { unavailable: true })]
    }
  });
  const partial = await startApp(partialWorld);
  const partialView = await openApp(partial, { hash: '#overview', auth: 'ok' });
  try {
    await waitText(partialView.page, '#connection', '上网出口未确认');
    assert.equal(await partialView.page.locator('#connection').evaluate(node => node.classList.contains('online')), false);
    assert.equal((await partialView.page.locator('#metricTotal b').textContent()).trim(), '—');
    assert.equal((await partialView.page.locator('#metricTotal .metricLabel').textContent()).trim(), '在线无线终端');
    assert.equal(await partialView.page.locator('#totalScope').isVisible(), true);
    assert.equal((await partialView.page.locator('#totalScope').textContent()).trim(), '已识别 1 台 · 5 GHz 未读到');
    assert.equal(await partialView.page.locator('#coverageBar').isVisible(), true);
    assert.ok((await partialView.page.locator('#coverageBar').textContent()).includes('重新读取'));
    assert.ok((await partialView.page.locator('#coverageBar').textContent()).includes('查看热点状态'));
    assert.equal(await partialView.page.locator('.cards button').nth(2).getAttribute('aria-pressed'), 'false');
    await partialView.page.locator('.metrics a').nth(2).click();
    await partialView.page.waitForURL(/#devices\/5g$/);
    await waitText(partialView.page, '#empty', '请在 LuCI 检查当前频段的热点与上游信道');
    assert.equal(await partialView.page.locator('.cards button').nth(2).getAttribute('aria-pressed'), 'true');
    assertClean(partialView.errors);
  } finally {
    await partialView.context.close();
    await partial.close();
  }
  const emptyPartialWorld = makeWorld({
    snapshot: {
      route: 'unknown',
      wan: 'down',
      relay_channel: 0,
      online: 0,
      setup: { accounts: 1, providers: 1 },
      ap: [accessPoint('2.4 GHz', []), accessPoint('5 GHz', [], { unavailable: true })]
    }
  });
  const emptyPartial = await startApp(emptyPartialWorld);
  const emptyPartialView = await openApp(emptyPartial, { hash: '#overview', auth: 'ok' });
  try {
    await waitText(emptyPartialView.page, '#totalScope', '已识别 0 台 · 5 GHz 未读到');
    assert.equal((await emptyPartialView.page.locator('#metricTotal b').textContent()).trim(), '—');
    await emptyPartialView.page.locator('#metricTotal').click();
    await emptyPartialView.page.waitForURL(/#devices$/);
    await waitText(emptyPartialView.page, '#empty', '可读取的热点中没有已认证终端');
    assert.ok(!(await emptyPartialView.page.locator('#empty').textContent()).includes('当前没有已认证'));
    assertClean(emptyPartialView.errors);
  } finally {
    await emptyPartialView.context.close();
    await emptyPartial.close();
  }
  const emptyWorld = makeWorld({
    snapshot: {
      route: 'wan',
      wan: 'up',
      relay_channel: 0,
      online: 0,
      setup: { accounts: 1, providers: 1 },
      ap: [accessPoint('2.4 GHz', []), accessPoint('5 GHz', [])]
    }
  });
  const empty = await startApp(emptyWorld);
  const emptyView = await openApp(empty, { hash: '#overview', auth: 'ok' });
  try {
    await waitText(emptyView.page, '#connection', '有线 WAN 已连接');
    assert.equal(await emptyView.page.locator('#connection').evaluate(node => node.classList.contains('online')), true);
    assert.equal((await emptyView.page.locator('#metricTotal b').textContent()).trim(), '0');
    assert.equal(await emptyView.page.locator('#totalScope').isVisible(), false);
    assert.equal(await emptyView.page.locator('#coverageBar').isVisible(), false);
    await emptyView.page.locator('#metricTotal').click();
    await waitText(emptyView.page, '#empty', '当前没有已认证的无线终端');
    assertClean(emptyView.errors);
  } finally {
    await emptyView.context.close();
    await empty.close();
  }
  const duplicateWorld = makeWorld({
    snapshot: {
      route: 'unknown',
      wan: 'down',
      relay_channel: 0,
      online: 3,
      setup: { accounts: 1, providers: 1 },
      ap: [
        accessPoint('2.4 GHz', [device('shared', { name: 'Shared' }), device('only24', { name: 'Only24' })]),
        accessPoint('5 GHz', [device('shared', { name: 'Shared' }), device('only5', { name: 'Only5' })])
      ]
    }
  });
  const duplicate = await startApp(duplicateWorld);
  const duplicateView = await openApp(duplicate, { hash: '#overview', auth: 'ok' });
  try {
    await waitText(duplicateView.page, '#connection', '上网出口未确认');
    assert.equal((await duplicateView.page.locator('#metricTotal b').textContent()).trim(), '3');
    await duplicateView.page.locator('#metricTotal').click();
    await duplicateView.page.waitForURL(/#devices$/);
    await duplicateView.page.waitForSelector('#devices tbody tr');
    assert.equal(await duplicateView.page.locator('#devices tbody tr').count(), 3);
    const shared = await duplicateView.page.locator('#devices tbody tr', { hasText: 'Shared' }).textContent();
    assert.ok(shared.includes('2.4 GHz / 5 GHz'));
    assertClean(duplicateView.errors);
  } finally {
    await duplicateView.context.close();
    await duplicate.close();
  }
});

test('overview onboarding recommends only incomplete paths and allows LAN-only skip', async () => {
  const cases = [
    { setup: { accounts: 0, providers: 0 }, route: 'unknown', links: ['创建 Wi-Fi 账号', '接入模型供应商'], hrefs: ['#accounts/new', '#providers/add'], network: true, hidden: false },
    { setup: { accounts: 0, providers: 0 }, route: 'wan', links: ['创建 Wi-Fi 账号', '接入模型供应商'], hrefs: ['#accounts/new', '#providers/add'], network: false, hidden: false },
    { setup: { accounts: 1, providers: 0 }, route: 'wan', links: ['接入模型供应商'], hrefs: ['#providers/add'], network: false, hidden: false },
    { setup: { accounts: 0, providers: 1 }, route: 'wwan', links: ['创建 Wi-Fi 账号'], hrefs: ['#accounts/new'], network: false, hidden: false },
    { setup: { accounts: 1, providers: 1 }, route: 'wan', links: [], hrefs: [], network: false, hidden: true },
    { setup: { accounts: 1, providers: 1 }, route: 'unknown', links: [], hrefs: [], network: true, hidden: false }
  ];
  for (const item of cases) {
    const status = { wan: '有线 WAN 已连接', wwan: '无线中继已连接', unknown: '上网出口未确认' }[item.route];
    const world = makeWorld({ snapshot: { route: item.route, wan: item.route === 'wan' ? 'up' : 'down', relay_channel: 0, online: 0, setup: item.setup, ap: [accessPoint('2.4 GHz', []), accessPoint('5 GHz', [])] } });
    const app = await startApp(world);
    const view = await openApp(app, { hash: '#overview', auth: 'ok' });
    try {
      await waitText(view.page, '#connection', status);
      assert.equal(await view.page.locator('#connection').innerText(), status);
      assert.equal(await view.page.locator('.networkList > *:visible').count(), 3);
      assert.equal(new Set(item.hrefs).size, item.hrefs.length);
      assert.equal(await view.page.locator('#onboarding').isVisible(), !item.hidden, JSON.stringify(item));
      assert.deepEqual((await view.page.locator('.onboardingLink').allTextContents()).map(text => text.trim()), item.links, JSON.stringify(item));
      assert.deepEqual(await view.page.locator('.onboardingLink').evaluateAll(nodes => nodes.map(node => node.getAttribute('href'))), item.hrefs, JSON.stringify(item));
      assert.equal(await view.page.locator('#networkSetup').isVisible(), item.network, JSON.stringify(item));
      if (item.network) {
        assert.equal(await view.page.locator('#checkWan').isVisible(), true);
        assert.equal(await view.page.locator('#networkSetup a[href="#uplinks"]').isVisible(), true);
        assert.equal(await view.page.locator('#skipNetworkSetup').isVisible(), true);
      }
      if (item.setup.accounts === 1 && item.setup.providers === 1 && item.route === 'unknown') {
        await view.page.locator('#skipNetworkSetup').click();
        assert.equal(await view.page.locator('#onboarding').isVisible(), false);
        await view.page.reload();
        await waitText(view.page, '#connection', status);
        assert.equal(await view.page.locator('#onboarding').isVisible(), false);
      }
      assertClean(view.errors);
    } finally {
      await view.context.close();
      await app.close();
    }
  }
});

test('band deep links, filters, history and unavailable bands stay consistent', async () => {
  const world = makeWorld({
    snapshot: {
      route: 'wwan',
      wan: 'down',
      relay_channel: 36,
      online: 3,
      setup: { accounts: 1, providers: 1 },
      ap: [
        accessPoint('2.4 GHz', [device('d24', { name: 'TwoFour' }), device('both', { name: 'Both' })]),
        accessPoint('5 GHz', [device('d5', { name: 'Five' }), device('both', { name: 'Both' })])
      ]
    }
  });
  const app = await startApp(world);
  const view = await openApp(app, { hash: '#overview', auth: 'ok' });
  try {
    await view.page.waitForSelector('#overview .metrics a');
    await view.page.locator('#overview .metrics a').nth(2).click();
    await view.page.waitForURL(/#devices\/5g$/);
    await view.page.waitForSelector('#devices:not([hidden])');
    assert.equal(await view.page.locator('.cards button').nth(2).getAttribute('aria-pressed'), 'true');
    assert.equal(await view.page.locator('#bandFilter').isVisible(), true);
    assert.equal((await view.page.locator('#clearBand').textContent()).trim(), '仅 5 GHz ×');
    assert.equal(await view.page.locator('#allBands').isVisible(), true);
    assert.equal(await view.page.locator('#devices tbody tr').count(), 2);
    assert.ok((await view.page.locator('#devices tbody tr', { hasText: 'Five' }).textContent()).includes('5 GHz'));
    await view.page.locator('nav a[href="#accounts"]').click();
    await view.page.waitForURL(/#accounts$/);
    await view.page.locator('nav a[href="#devices"]').click();
    await view.page.waitForURL(/#devices$/);
    await view.page.waitForSelector('#devices:not([hidden])');
    assert.equal(await view.page.locator('.cards button').nth(0).getAttribute('aria-pressed'), 'true');
    assert.equal(await view.page.locator('#bandFilter').isVisible(), false);
    assert.equal(await view.page.locator('#devices tbody tr').count(), 3);
    await view.page.locator('.cards button').nth(2).click();
    await view.page.waitForURL(/#devices\/5g$/);
    await view.page.locator('nav a[href="#devices"]').click();
    await view.page.waitForURL(/#devices$/);
    await view.page.goBack();
    await view.page.waitForURL(/#devices\/5g$/);
    await view.page.waitForSelector('#devices:not([hidden])');
    assert.equal(await view.page.locator('.cards button').nth(2).getAttribute('aria-pressed'), 'true');
    assert.equal(await view.page.locator('#bandFilter').isVisible(), true);
    await view.page.reload();
    await view.page.waitForSelector('#devices tbody tr');
    assert.equal(await view.page.locator('.cards button').nth(2).getAttribute('aria-pressed'), 'true');
    await view.page.locator('#clearBand').click();
    await view.page.waitForURL(/#devices$/);
    await view.page.waitForSelector('#devices:not([hidden])');
    assert.equal(await view.page.locator('.cards button').nth(0).getAttribute('aria-pressed'), 'true');
    assert.equal(await view.page.locator('#bandFilter').isVisible(), false);
    assertClean(view.errors);
  } finally {
    await view.context.close();
    await app.close();
  }
  const faultWorld = makeWorld({
    snapshot: {
      route: 'wwan',
      wan: 'down',
      relay_channel: 36,
      online: 1,
      setup: { accounts: 1, providers: 1 },
      ap: [accessPoint('2.4 GHz', [device('d1')]), accessPoint('5 GHz', [], { unavailable: true })]
    }
  });
  const fault = await startApp(faultWorld);
  const faultView = await openApp(fault, { hash: '#devices/5g', auth: 'ok' });
  try {
    await faultView.page.waitForSelector('#devices:not([hidden])');
    await waitText(faultView.page, '#empty', '请在 LuCI 检查当前频段的热点与上游信道');
    assert.equal(await faultView.page.locator('.cards button').nth(2).getAttribute('aria-pressed'), 'true');
    assert.equal(await faultView.page.locator('.cards button').nth(2).evaluate(node => node.classList.contains('fault')), true);
    assert.equal(await faultView.page.locator('#bandFilter').isVisible(), true);
    assertClean(faultView.errors);
  } finally {
    await faultView.context.close();
    await fault.close();
  }
});

test('scan picker distinguishes empty bands and searches and form labels match submitted connect mode', async () => {
  const scanWorld = makeWorld({
    scan: {
      radio1: [
        { ssid: 'Studio-5G', radio: 'radio1', channel: '36', encryption: 'sae-mixed', signal: -39, supported: true },
        { ssid: 'OpenNet', radio: 'radio1', channel: '44', encryption: '', supported: false },
        { ssid: 'Guest-5G', radio: 'radio1', channel: '149', encryption: 'psk2', signal: -60, supported: true }
      ],
      radio0: []
    }
  });
  const app = await startApp(scanWorld);
  const view = await openApp(app, { hash: '#uplinks/add', auth: 'ok' });
  try {
    await view.page.waitForSelector('.relayResults .relayChoice');
    assert.equal(await view.page.locator('.relayTools select').inputValue(), 'radio1');
    assert.ok((await view.page.locator('.relayTools').textContent()).includes('回到已保存网络'));
    assert.equal(await view.page.locator('.relayChoice', { hasText: 'Studio-5G' }).isDisabled(), true);
    assert.equal(await view.page.locator('.relayChoice', { hasText: 'OpenNet' }).isDisabled(), true);
    assert.equal(await view.page.locator('.relayChoice', { hasText: 'Guest-5G' }).isDisabled(), false);
    for (const {ssid, signal} of scanWorld.scan.radio1) {
      const reading = view.page.locator('.relayChoice', {hasText: ssid}).locator('.signalReading');
      assert.equal(await reading.innerText(), signal == null ? '—' : signal+' dBm');
      assert.equal(await reading.locator('.signal .on').count(), signal == null ? 0 : signal === -39 ? 4 : 3);
    }
    const search = view.page.locator('#editor input[type=search]');
    await search.fill('zzzz');
    await waitText(view.page, '.relayEmptyResult', '5 GHz 下没有匹配项');
    assert.deepEqual((await view.page.locator('.relayEmptyActions button').allTextContents()).map(text => text.trim()), ['清除搜索', '扫描 2.4 GHz', '手动输入']);
    await view.page.locator('.relayEmptyActions button', { hasText: '清除搜索' }).click();
    assert.equal(await view.page.locator('.relayChoice').count(), 3);
    assert.equal(await search.inputValue(), '');
    await view.page.locator('.relayTools select').selectOption('radio0');
    await waitText(view.page, '.relayEmptyResult', '2.4 GHz 下没有发现可添加的网络');
    assert.deepEqual((await view.page.locator('.relayEmptyActions button').allTextContents()).map(text => text.trim()), ['扫描 5 GHz', '手动输入']);
    await view.page.locator('.relayTools button', { hasText: '回到已保存网络' }).click();
    await view.page.waitForURL(/#uplinks$/);
    assertClean(view.errors);
  } finally {
    await view.context.close();
    await app.close();
  }
  for (const connect of [false, true]) {
    const world = makeWorld({
      uplinks: {
        enabled: true,
        conflict: false,
        revision: 'b'.repeat(64),
        items: connect
          ? [{ id: 'u1', ssid: 'Studio-5G', radio: 'radio1', channel: '36', encryption: 'sae-mixed', active: false, connected: false }]
          : [{ id: 'u1', ssid: 'Studio-5G', radio: 'radio1', channel: '36', encryption: 'sae-mixed', active: true, connected: true }]
      }
    });
    const formApp = await startApp(world);
    const formView = await openApp(formApp, { hash: '#uplinks/network', auth: 'ok' });
    try {
      await formView.page.waitForSelector('.relayFooter .primary');
      const button = formView.page.locator('.relayFooter .primary');
      assert.equal((await button.textContent()).trim(), connect ? '保存并立即连接' : '保存为备用');
      const text = await formView.page.locator('#editor').textContent();
      assert.ok(text.includes(connect ? '保存后立即连接，本机热点可能短暂重连。' : '保存为备用，不会切换当前上网线路。'));
      assert.ok(text.includes('优先级只决定断网后的尝试顺序，不会立即切换当前线路。'));
      await formView.page.locator('#editor input').first().fill('Lab-Net');
      await formView.page.locator('#editor input[type=password]').fill('test-pass-123');
      await button.click();
      await formView.page.waitForURL(/#uplinks$/);
      assert.equal(world.savedRequests.length, 1);
      assert.equal(world.savedRequests[0].action, 'save');
      assert.equal(world.savedRequests[0].connect, connect);
      assertClean(formView.errors);
    } finally {
      await formView.context.close();
      await formApp.close();
    }
  }
});

test('login presents only the credential and action until feedback is needed', async t => {
  const app = await startApp(makeWorld());
  t.after(() => app.close());
  for (const lang of ['zh-CN', 'en']) {
    const view = await openApp(app, { hash: '#audit', lang });
    try {
      const form = view.page.locator('#login form');
      for (const width of [320, 390, 768, 1248]) {
        await view.page.setViewportSize({ width, height: 720 });
        assert.deepEqual(await form.locator(':scope > :visible').evaluateAll(nodes => nodes.map(n => n.tagName)), ['H1', 'LABEL', 'BUTTON']);
        assert.ok(await form.evaluate(f => f.scrollWidth <= f.clientWidth && f.getBoundingClientRect().bottom <= innerHeight));
        assert.equal(await form.locator('button').innerText(), lang === 'en' ? 'Log in' : '登录');
      }
      assertClean(view.errors);
    } finally {
      await view.context.close();
    }
  }
});

test('device rows link each owner name and keep the correct connection scope', async t => {
  const world = makeWorld();
  const app = await startApp(world);
  t.after(() => app.close());
  for (const lang of ['zh-CN', 'en']) {
    const devices = [device('d1', { owner: 'alpha', ownerName: '研发组', session: 's1' }), device('d2', { owner: 'beta', ownerName: 'Team 2' }), device('d3', { owner: '', ownerName: '' })];
    world.snapshot.ap = [accessPoint('2.4 GHz', devices), accessPoint('5 GHz', [])];
    const view = await openApp(app, { auth: 'ok', hash: '#devices', lang });
    try {
      const rows = view.page.locator('#devices tbody tr');
      await rows.nth(2).waitFor();
      for (const width of [320, 390, 770, 1248]) {
        await view.page.setViewportSize({ width, height: 840 });
        const tops = await view.page.locator('.cards button b').evaluateAll(nodes => nodes.map(n => n.getBoundingClientRect().top));
        assert.ok(Math.max(...tops)-Math.min(...tops)<1, lang+' hotspot counts at '+width);
        const centered = await view.page.locator('.cards button b').evaluateAll(nodes => nodes.every(node => {
          const count = node.getBoundingClientRect();
          const card = node.closest('button').getBoundingClientRect();
          return Math.abs(count.left + count.width / 2 - card.left - card.width / 2) < 1;
        }));
        assert.ok(centered, lang+' centered hotspot counts at '+width);
        assert.equal(await rows.nth(2).locator('a,button').count(), 0);
        for (const [i, item] of devices.slice(0, 2).entries()) {
          const cell = rows.nth(i).locator('td').nth(1);
          const name = cell.locator('a');
          assert.equal(await name.count(), 1);
          assert.equal(await name.innerText(), item.ownerName);
          assert.equal(await name.getAttribute('href'), '#accounts/models/' + item.owner);
          const action = lang === 'en' ? (i ? 'Connection history' : 'View connection') : (i ? '查看连接记录' : '查看本次连接');
          const link = rows.nth(i).getByRole('link', { name: item.name + ' · ' + action });
          assert.equal(await link.getAttribute('href'), '#accounts/sessions/' + item.owner + (item.session ? '/' + item.session + '/' + item.id : ''));
          const hits = await rows.nth(i).evaluate(row => {
            const hit = el => {
              const r = el.getBoundingClientRect();
              return document.elementFromPoint(r.left+r.width/2,r.top+r.height/2)?.closest('a')?.hash;
            };
            return [hit(row.cells[2]),hit(row.cells[1].querySelector('a'))];
          });
          assert.deepEqual(hits,[await link.getAttribute('href'),await name.getAttribute('href')]);
          assert.ok(await cell.evaluate(n => n.scrollWidth <= n.clientWidth + 1));
        }
      }
      assertClean(view.errors);
    } finally {
      await view.context.close();
    }
  }
});

test('login distinguishes expiry, logout and rejected credentials', async () => {
  const app = await startApp(makeWorld());
  const first = await openApp(app, { hash: '#devices' });
  try {
    assert.equal(await first.page.locator('#login').isVisible(), true);
    assert.equal(await first.page.locator('main').isVisible(), false);
    assert.equal(await first.page.locator('#login input').getAttribute('type'), 'password');
    assert.equal(await first.page.locator('#login input').getAttribute('autocomplete'), 'current-password');
    await first.page.locator('#login input').fill('wrong');
    await first.page.locator('#login button').click();
    await waitText(first.page, '#login p[role=alert]', '管理员密码校验失败。');
    await first.page.locator('#login input').fill('good');
    await first.page.locator('#login button').click();
    await first.page.waitForSelector('#devices:not([hidden])');
    await first.page.waitForSelector('#devices tbody tr');
    assert.equal(await first.page.locator('main').isVisible(), true);
    assertClean(first.errors);
  } finally {
    await first.context.close();
  }
  const expired = await openApp(app, { hash: '#devices', auth: 'expired' });
  try {
    await expired.page.waitForSelector('#login:not([hidden])');
    await waitText(expired.page, '#login p[role=alert]', '管理会话已失效，请重新登录。');
    assert.equal(await expired.page.locator('main').isVisible(), false);
    assert.equal(await expired.page.evaluate(() => sessionStorage.getItem('edgeSession')), null);
    assert.equal(await expired.page.locator('#devices').isVisible(), false);
    await expired.page.locator('#login input').fill('good');
    await expired.page.locator('#login button').click();
    await expired.page.waitForSelector('#devices:not([hidden])');
    assert.ok(expired.page.url().endsWith('#devices'));
    await expired.page.waitForSelector('#devices tbody tr');
    assertClean(expired.errors);
  } finally {
    await expired.context.close();
  }
  const logout = await openApp(app, { hash: '#overview', auth: 'ok' });
  try {
    await logout.page.waitForSelector('#overview:not([hidden])');
    await logout.page.locator('#logout').click();
    await logout.page.waitForSelector('#login:not([hidden])');
    const notice = await logout.page.locator('#login p[role=alert]').textContent();
    assert.equal(notice.trim(), '已退出登录。');
    assert.ok(!notice.includes('失效'));
    assert.equal(await logout.page.locator('main').isVisible(), false);
    assertClean(logout.errors);
  } finally {
    await logout.context.close();
    await app.close();
  }
});

test('navigation fits every language, entry, width, focus and language switch', async () => {
  const labels = {
    'zh-CN': ['路由器概览', '在线终端', '账号与授权', '模型用量', '供应商与模型', '无线中继'],
    en: ['Router overview', 'Online clients', 'Accounts & access', 'Model usage', 'Providers & models', 'Wireless relay']
  };
  const hashes = ['#overview', '#devices', '#accounts', '#audit', '#providers', '#uplinks'];
  const widths = [320, 360, 390, 414, 480, 600, 700, 720, 760, 761, 768, 800, 820, 853, 900, 1024, 1280];
  const app = await startApp(makeWorld());
  try {
    for (const lang of ['zh-CN', 'en']) {
      for (let index = 0; index < hashes.length; index++) {
        const hash = hashes[index];
        const view = await openApp(app, { lang, hash, auth: 'ok' });
        try {
          await view.page.waitForSelector('nav a[aria-current="true"]');
          assert.deepEqual(await view.page.locator('nav a').evaluateAll(nodes => nodes.map(el => el.getAttribute('aria-label'))), labels[lang], lang + ' ' + hash);
          for (const width of widths) {
            await view.page.setViewportSize({ width, height: 900 });
            const measured = await view.page.evaluate(expectedTitle => {
              const nav = document.querySelector('main nav');
              const active = nav.querySelector('[aria-current="true"]');
              const box = active.getBoundingClientRect();
              const navBox = nav.getBoundingClientRect();
              const pane = document.querySelector('main > div:not([hidden])');
              const heading = pane?.querySelector('h1');
              const headingBox = heading?.getBoundingClientRect();
              active.focus();
              return {
                navOverflow: nav.scrollWidth > nav.clientWidth + 1,
                docOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth + 1,
                activeText: active.getAttribute('aria-label'),
                headerFits: document.querySelector('header').offsetHeight<=parseInt(getComputedStyle(document.documentElement).getPropertyValue('--header-height'))+1,
                usableIcons: [...nav.querySelectorAll('a')].every(link => {
                  const r=link.getBoundingClientRect();
                  return r.width>=48 && r.height>=48 && (innerWidth>1000 ? r.left===box.left : r.top===box.top) && link.title===link.getAttribute('aria-label') && !link.innerText.trim() && link.querySelector('svg').getBoundingClientRect().width>0;
                }),
                activeInside: box.left >= navBox.left - 1 && box.right <= navBox.right + 1 && box.top >= navBox.top - 1 && box.bottom <= navBox.bottom + 1,
                activeClipped: active.scrollWidth > active.clientWidth + 1,
                title: document.title,
                headingHidden: !!headingBox && headingBox.width <= 2 && headingBox.height <= 2,
                headingText: heading?.textContent.trim(),
                headingAlign: heading ? getComputedStyle(heading).textAlign : '',
                visibleH1: pane ? [...pane.querySelectorAll('h1')].filter(node => { const r = node.getBoundingClientRect(); return r.width > 2 && r.height > 2; }).length : 0,
                heroModel: document.querySelector('#overview .heroModel')?.textContent.trim(),
                focused: document.activeElement === active && active.tabIndex >= 0,
                expectedTitle
              };
            }, labels[lang][index]);
            assert.equal(measured.navOverflow, false, `${lang} ${hash} nav overflow at ${width}`);
            assert.equal(measured.docOverflow, false, `${lang} ${hash} document overflow at ${width}`);
            assert.equal(measured.activeText, labels[lang][index], `${lang} ${hash} at ${width}`);
            assert.equal(measured.headerFits, true, `${lang} ${hash} wrapped header at ${width}`);
            assert.equal(measured.usableIcons, true, `${lang} ${hash} icon geometry at ${width}`);
            assert.equal(measured.activeInside, true, `${lang} ${hash} active outside nav at ${width}`);
            assert.equal(measured.activeClipped, false, `${lang} ${hash} active clipped at ${width}`);
            assert.ok(measured.title.includes(labels[lang][index]), `${lang} ${hash} title at ${width}`);
            assert.equal(measured.headingHidden, true, `${lang} ${hash} root h1 must not render visibly at ${width}`);
            assert.equal(measured.headingText, labels[lang][index], `${lang} ${hash} h1 text at ${width}`);
            assert.notEqual(measured.headingAlign, 'center', `${lang} ${hash} h1 centered at ${width}`);
            assert.equal(measured.visibleH1, 0, `${lang} ${hash} visible h1 count at ${width}`);
            if (hash === '#overview') assert.equal(measured.heroModel, 'AX6000', `${lang} device model subtitle at ${width}`);
            assert.equal(measured.focused, true, `${lang} ${hash} focus at ${width}`);
          }
          assertClean(view.errors);
        } finally {
          await view.context.close();
        }
      }
    }
    for (let index = 0; index < hashes.length; index++) {
      const hash = hashes[index];
      const view = await openApp(app, { lang: 'zh-CN', hash, auth: 'ok', viewport: { width: 768, height: 900 } });
      try {
        await Promise.all([view.page.waitForEvent('load'), view.page.locator('#language').click()]);
        await view.page.waitForFunction(expected => document.querySelector('nav a[aria-current="true"]')?.getAttribute('aria-label') === expected, labels.en[index]);
        const measured = await view.page.evaluate(() => {
          const nav = document.querySelector('main nav');
          const active = nav.querySelector('[aria-current="true"]');
          const box = active.getBoundingClientRect();
          const navBox = nav.getBoundingClientRect();
          return {
            navOverflow: nav.scrollWidth > nav.clientWidth + 1,
            docOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth + 1,
            activeInside: box.left >= navBox.left - 1 && box.right <= navBox.right + 1 && box.top >= navBox.top - 1 && box.bottom <= navBox.bottom + 1,
            clipped: active.scrollWidth > active.clientWidth + 1,
            lang: document.documentElement.lang
          };
        });
        assert.equal(measured.lang, 'en');
        assert.equal(measured.navOverflow, false, hash);
        assert.equal(measured.docOverflow, false, hash);
        assert.equal(measured.activeInside, true, hash);
        assert.equal(measured.clipped, false, hash);
        assertClean(view.errors);
      } finally {
        await view.context.close();
      }
    }
  } finally {
    await app.close();
  }
});

test('admin hotspot detail keeps nav highlight aligned with back target and origin', async () => {
  const app = await startApp(makeWorld());
  try {
    for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
      const view = await openApp(app, { hash: '#overview', auth: 'ok', viewport });
      try {
        await view.page.waitForSelector('nav a[aria-current="true"]');
        for (const origin of ['#devices', '#accounts', '#providers', '#uplinks', '#overview']) {
          await view.page.locator(`nav a[href="${origin}"]`).click();
          await view.page.waitForFunction(hash => location.hash === hash && !document.querySelector(hash).hidden, origin);
          await view.page.locator('#adminHotspotLink').click();
          await view.page.waitForFunction(() => location.hash === '#management' && !document.querySelector('#detail').hidden && !!document.querySelector('.adminPanel'));
          const opened = await view.page.evaluate(() => ({
            current: document.querySelector('nav a[aria-current="true"]').getAttribute('href'),
            back: document.querySelector('#detail .backLink').getAttribute('href')
          }));
          assert.deepEqual(opened, { current: origin, back: origin }, `management from ${origin} at ${viewport.width}`);
          await view.page.locator('#detail .backLink').click();
          await view.page.waitForFunction(hash => location.hash === hash && document.querySelector('#detail').hidden && !document.querySelector(hash).hidden, origin);
          const backState = await view.page.evaluate(() => ({
            current: document.querySelector('nav a[aria-current="true"]').getAttribute('href'),
            hash: location.hash
          }));
          assert.deepEqual(backState, { current: origin, hash: origin });
        }
        assertClean(view.errors);
      } finally {
        await view.context.close();
      }
    }
    const direct = await openApp(app, { hash: '#management', auth: 'ok', viewport: { width: 1440, height: 900 } });
    try {
      await direct.page.waitForFunction(() => !document.querySelector('#detail').hidden && !!document.querySelector('.adminPanel'));
      const initial = await direct.page.evaluate(() => ({
        current: document.querySelector('nav a[aria-current="true"]').getAttribute('href'),
        back: document.querySelector('#detail .backLink').getAttribute('href')
      }));
      assert.deepEqual(initial, { current: '#overview', back: '#overview' });
      await direct.page.locator('#detail .backLink').click();
      await direct.page.waitForFunction(() => location.hash === '#overview' && document.querySelector('#detail').hidden && !document.querySelector('#overview').hidden);
      assert.equal(await direct.page.locator('nav a[aria-current="true"]').getAttribute('href'), '#overview');
      assertClean(direct.errors);
    } finally {
      await direct.context.close();
    }
  } finally {
    await app.close();
  }
});

test('phone and management card templates keep spacing tokens, label grouping and status hierarchy', () => {
  const tokensRaw = fs.readFileSync(path.join(__dirname, 'tokens.css'), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
  const tokens = {};
  for (const m of tokensRaw.matchAll(/(--[a-z0-9-]+)\s*:\s*([^;}]+)/g)) tokens[m[1]] = m[2].trim();
  const px = value => {
    const v = value.trim();
    const m = v.match(/^var\((--[a-z0-9-]+)\)$/) || v.match(/^([0-9.]+)px$/);
    assert.ok(m, 'px token value: ' + value);
    return v.startsWith('var(') ? parseFloat(tokens[m[1]]) : parseFloat(m[1]);
  };
  const ruleBody = (css, selector) => {
    const m = css.match(new RegExp(selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '\\{([^}]*)\\}'));
    assert.ok(m, 'rule exists: ' + selector);
    return m[1];
  };
  const assertSpacingTokens = css => {
    for (const m of css.matchAll(/(?<![a-z-])(?:padding|margin)(?:-(?:top|bottom|left|right))?\s*:\s*([^;}]+)/g)) {
      for (const part of m[1].trim().split(/\s+/)) assert.ok(part === '0' || part === 'auto' || part.startsWith('var(--spacing-'), `non-token spacing ${part} in ${m[1]}`);
    }
  };

  const mgmtSource = fs.readFileSync(path.join(__dirname, '..', 'management_card.py'), 'utf8');
  const lines = mgmtSource.split('\n');
  const styleIdx = lines.findIndex(l => l.includes('<style>{tokens}'));
  assert.ok(styleIdx >= 0, 'management card style marker');
  const rawCss = lines[styleIdx + 1].split('</style>')[0];
  const css = rawCss.replace(/\{\{/g, '{').replace(/\}\}/g, '}');
  assert.equal(css.split('{').length, css.split('}').length);
  assertSpacingTokens(css);
  const small = ruleBody(css, 'small');
  assert.ok(small.includes('font-size:var(--font-size-label-sm)') && small.includes('line-height:var(--line-height-label-sm)'));
  assert.ok(px('var(--font-size-label-sm)') >= 12);
  const smallMargin = small.match(/margin\s*:\s*([^;}]+)/)[1].trim().split(/\s+/);
  const topGap = px(smallMargin[0]), bottomGap = px(smallMargin[2]);
  assert.ok(topGap > bottomGap && bottomGap * 2 <= topGap, `label grouping gaps ${topGap}/${bottomGap}`);
  const mobileCss = css.slice(css.indexOf('@media(max-width:672px)'));
  const imgMargin = ruleBody(mobileCss, 'img').match(/margin\s*:\s*([^;}]+)/)[1].trim().split(/\s+/)[0];
  const secPad = ruleBody(css, 'section').match(/padding\s*:\s*([^;}]+)/)[1].trim().split(/\s+/)[0];
  assert.equal(px(imgMargin), px(secPad), 'mobile QR top gap equals section bottom padding');
  assert.ok(css.includes('.brandDot') && mgmtSource.includes('<span class="brandDot" aria-hidden="true"></span>'));
  assert.ok(ruleBody(css, '.brandDot').includes('background:var(--color-brand-gold)'));
  for (const legacy of ['5vw', 'padding:5%', 'padding:18px', 'gap:20px', 'margin:6px 0', 'line-height:1.7', 'border-top:6px']) assert.ok(!css.includes(legacy), legacy);

  const cardHtml = fs.readFileSync(path.join(__dirname, '..', 'card.html'), 'utf8');
  const design = fs.readFileSync(path.join(__dirname, '..', '..', 'DESIGN.md'), 'utf8');
  const ownStyle = cardHtml.slice(cardHtml.indexOf('<style>') + 7, cardHtml.indexOf('</style>')).replace('@TOKENS@', '');
  assert.ok(design.includes('最大宽度 720px'));
  assert.ok(ruleBody(ownStyle, 'main').includes('max-width:720px'));
  assertSpacingTokens(ownStyle);
  const script = cardHtml.slice(cardHtml.indexOf('<script>'));
  assert.ok(script.includes("document.querySelector('h1').textContent = '入网卡已过期'"));
  assert.ok(!script.includes("querySelector('main').textContent ="));
  assert.ok(script.includes('cards.remove()'));
});

test('fast navigation shares the same hotspot read, serializes different relay reads and recovers from failed reads', async t => {
  const app = await startApp();
  t.after(() => app.close());
  const view = await openApp(app, { hash: '#devices', auth: 'ok' });
  t.after(() => view.context.close());
  const page = view.page;
  const observed = await page.evaluate(async () => {
    const original = window.fetch;
    let active = 0, peak = 0, reject = false;
    const calls = [];
    window.fetch = async (path, options) => {
      if (!['/api/management', '/api/uplinks'].includes(path)) return original(path, options);
      calls.push(path);
      peak = Math.max(peak, ++active);
      try {
        await new Promise(resolve => setTimeout(resolve, 45));
        if (reject) { reject = false; throw Error('offline'); }
        return await original(path, options);
      } finally { active--; }
    };
    const visit = async hash => {
      history.replaceState(null, '', hash);
      await navigate();
    };
    try {
      await visit('#overview');
      await visit('#overview');
      await visit('#management');
      const same = calls.splice(0);
      await Promise.all([visit('#uplinks'), visit('#overview'), visit('#management')]);
      const mixed = calls.splice(0);
      reject = true;
      await Promise.all([visit('#uplinks'), visit('#management')]);
      return { same, mixed, peak, recovered: !document.querySelector('#detail').hidden && !!document.querySelector('.adminPanel .switch') && document.querySelector('#alert').hidden };
    } finally { window.fetch = original; }
  });
  assert.deepEqual(observed, { same: ['/api/management'], mixed: ['/api/uplinks', '/api/management'], peak: 1, recovered: true });
  assertClean(view.errors);
});

test('relay and admin hotspot icons carry bidirectional arrow and wifi lock geometry', async t => {
  const app = await startApp(makeWorld());
  t.after(() => app.close());
  const view = await openApp(app, { hash: '#overview', auth: 'ok', viewport: { width: 1440, height: 900 } });
  t.after(() => view.context.close());
  await view.page.waitForSelector('nav a[aria-current="true"]');
  await view.page.waitForFunction(() => !!document.querySelector('#adminHotspotLink svg path'));
  const geometry = await view.page.evaluate(() => {
    const sym = (path, map) => {
      let match = 0, total = 0;
      const hit = (x, y) => path.isPointInStroke(new DOMPoint(x, y));
      for (let x = 1; x <= 23; x += 0.4) for (let y = 1; y <= 23; y += 0.4) {
        const [nx, ny] = map(x, y);
        const a = hit(x, y), b = hit(nx, ny);
        if (a || b) { total++; if (a === b) match++; }
      }
      return total ? match / total : 0;
    };
    const relay = document.querySelector('nav a[href="#uplinks"] svg path');
    const admin = document.querySelector('#adminHotspotLink svg path');
    const hit = (x, y) => admin.isPointInStroke(new DOMPoint(x, y));
    return {
      relayRotSym: sym(relay, (x, y) => [24 - x, 24 - y]),
      adminMirrorSym: sym(admin, (x, y) => [24 - x, y]),
      lockBody: hit(7, 18.25) && hit(17, 18.25) && hit(12, 21) && !hit(12, 18.25),
      wifiArcsAbove: hit(12, 3.59) && hit(12, 8.52) && !hit(12, 10.3),
      distinctIcons: new Set([...document.querySelectorAll('main nav a svg path')].map(p => p.getAttribute('d'))).size,
      navCount: document.querySelectorAll('main nav a').length
    };
  });
  assert.ok(geometry.relayRotSym > 0.98, 'relay icon must have bidirectional arrow symmetry: ' + geometry.relayRotSym);
  assert.ok(geometry.adminMirrorSym > 0.98, 'admin hotspot icon must be symmetric (no asymmetric checkmark): ' + geometry.adminMirrorSym);
  assert.equal(geometry.lockBody, true, 'admin hotspot icon must draw hollow padlock body');
  assert.equal(geometry.wifiArcsAbove, true, 'admin hotspot icon must draw separated wifi arcs above lock');
  assert.equal(geometry.distinctIcons, geometry.navCount);
  assertClean(view.errors);
});

test('onboarding card countdown pill follows wait, ready, urgent and expired semantics', async t => {
  const cardSource = fs.readFileSync(path.join(__dirname, '..', 'card.html'), 'utf8');
  const tokens = fs.readFileSync(path.join(__dirname, 'tokens.css'), 'utf8');
  const html = cardSource
    .replace('@TOKENS@', tokens)
    .replace(/@QR_[AB]@/g, '')
    .replace(/@KEY_[AB]@/g, 'demo-key')
    .replace("const expires = Number('@EXPIRES@')", 'let expires = Date.now() + 400000');
  const page = await browser.newPage({ viewport: { width: 390, height: 844 } });
  t.after(() => page.close());
  await page.addInitScript(() => { window.setTimeout = () => 0; });

  const expected = t => t > 295
    ? { state: 'wait', prefix: '请等', color: 'rgb(41, 83, 151)', bg: 'rgb(232, 239, 251)', cards: false }
    : t <= 60
      ? { state: 'urgent', prefix: '剩余', color: 'rgb(134, 87, 9)', bg: 'rgb(255, 248, 234)', cards: true }
      : { state: 'ready', prefix: '剩余', color: 'rgb(8, 114, 78)', bg: 'rgb(223, 246, 237)', cards: true };

  const samples = [...new Set([300, 299, 296, 295, 294, 120, 61, 60, 59, 25, 1, ...Array.from({ length: 24 }, (_, i) => (i * 7919) % 330 + 1)])].sort((a, b) => b - a);
  for (const width of [320, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto('about:blank');
    await page.setContent(html);
    for (const seconds of samples) {
      const actual = await page.evaluate(rem => {
        expires = Date.now() + rem * 1000;
        update();
        const clock = document.querySelector('time'), cs = getComputedStyle(clock);
        const cardsEl = document.querySelector('section');
        return {
          state: clock.dataset.state,
          text: clock.textContent,
          color: cs.color,
          bg: cs.backgroundColor,
          cardsVisible: !cardsEl.hidden && cardsEl.style.visibility === 'visible',
          overflow: document.documentElement.scrollWidth > innerWidth
        };
      }, seconds);
      const want = expected(seconds);
      assert.equal(actual.state, want.state, `state at ${seconds}s`);
      assert.equal(actual.text.startsWith(want.prefix), true, `text at ${seconds}s: ${actual.text}`);
      assert.equal(actual.color, want.color, `color at ${seconds}s`);
      assert.equal(actual.bg, want.bg, `bg at ${seconds}s`);
      assert.equal(actual.cardsVisible, want.cards, `cards visibility at ${seconds}s`);
      assert.equal(actual.overflow, false, `no horizontal overflow at ${seconds}s / ${width}px`);
    }
  }
  for (const seconds of [0, -1, -60]) {
    await page.goto('about:blank');
    await page.setContent(html);
    const expired = await page.evaluate(rem => {
      expires = Date.now() + rem * 1000;
      update();
      return {
        header: !!document.querySelector('header'),
        cards: !!document.querySelector('main section'),
        footer: !!document.querySelector('footer'),
        h1: document.querySelector('h1')?.textContent,
        fontSize: getComputedStyle(document.querySelector('h1')).fontSize
      };
    }, seconds);
    assert.deepEqual(expired, { header: false, cards: false, footer: false, h1: '入网卡已过期', fontSize: '28px' }, `expired at ${seconds}s`);
  }
});
