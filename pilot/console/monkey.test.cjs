'use strict';
const {spawn} = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const BASE = 'http://127.0.0.1:18882';
const START = BASE + '/#accounts';
const CHROME_CANDIDATES = [
  process.env.CHROME_BIN,
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/Applications/Chromium.app/Contents/MacOS/Chromium',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
  '/usr/bin/chromium-browser'
].filter(Boolean);
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

function rng(seed) {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6D2B79F5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

class CDP {
  constructor(url) {
    this.url = url;
    this.nextId = 0;
    this.pending = new Map();
    this.listeners = [];
  }
  async connect() {
    this.ws = new WebSocket(this.url);
    await new Promise((resolve, reject) => {
      this.ws.addEventListener('open', resolve, {once: true});
      this.ws.addEventListener('error', () => reject(Error('CDP socket failed')), {once: true});
    });
    this.ws.addEventListener('close', event => {
      if (process.env.TRACE) console.error('CDP socket closed', event.code, event.reason);
    });
    this.ws.addEventListener('message', event => {
      const message = JSON.parse(event.data);
      if (process.env.TRACE && message.id) console.error('CDP response', message.id, message.method || '');
      if (message.id) {
        const pending = this.pending.get(message.id);
        if (!pending) return;
        this.pending.delete(message.id);
        if (message.error) pending.reject(Object.assign(Error(message.error.message), {code: message.error.code}));
        else pending.resolve(message.result);
        return;
      }
      for (const listener of this.listeners) listener(message);
    });
  }
  send(method, params = {}) {
    const id = ++this.nextId;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(Error('CDP timeout: ' + method));
      }, 5000);
      const finish = callback => value => {
        clearTimeout(timer);
        callback(value);
      };
      this.pending.set(id, {resolve: finish(resolve), reject: finish(reject)});
      if (process.env.TRACE && !method.endsWith('dispatchMouseEvent')) console.error('CDP send', id, method);
      this.ws.send(JSON.stringify({id, method, params}));
    });
  }
  on(listener) {
    this.listeners.push(listener);
  }
  close() {
    this.ws?.close();
  }
}

async function waitForServer(url, timeout = 8000) {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    try {
      const response = await fetch(url, {signal: AbortSignal.timeout(500)});
      if (response.ok) return true;
    } catch {}
    await sleep(80);
  }
  return false;
}

async function ensurePreview() {
  if (await waitForServer(BASE + '/', 300)) return {stop: () => {}};
  const child = spawn(process.execPath, [path.join(__dirname, 'preview.cjs')], {
    cwd: __dirname,
    stdio: ['ignore', 'pipe', 'pipe']
  });
  let log = '';
  child.stdout.on('data', chunk => { log += chunk; });
  child.stderr.on('data', chunk => { log += chunk; });
  if (!await waitForServer(BASE + '/', 8000)) {
      child.kill('SIGKILL');
    throw Error('Preview server did not start: ' + log);
  }
  return {stop: () => child.kill('SIGKILL')};
}

async function launchChrome() {
  const binary = CHROME_CANDIDATES.find(candidate => fs.existsSync(candidate));
  if (!binary) throw Error('Chrome or Chromium not found; set CHROME_BIN');
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'raytone-monkey-'));
  const child = spawn(binary, [
    '--headless=new',
    '--remote-debugging-port=0',
    '--user-data-dir=' + profile,
    '--no-first-run',
    '--no-default-browser-check',
    '--disable-gpu',
    '--disable-extensions',
    '--disable-background-networking',
    '--disable-renderer-backgrounding',
    '--disable-background-timer-throttling',
    '--window-size=1280,900',
    'about:blank'
  ], {stdio: ['ignore', 'ignore', 'pipe']});
  let stderr = '';
  child.stderr.on('data', chunk => { stderr += chunk; });
  try {
    const portFile = path.join(profile, 'DevToolsActivePort');
    const deadline = Date.now() + 10000;
    while (!fs.existsSync(portFile) && Date.now() < deadline) {
      if (child.exitCode != null) throw Error('Chrome exited: ' + stderr.slice(-800));
      await sleep(40);
    }
    if (!fs.existsSync(portFile)) throw Error('Chrome did not open DevTools: ' + stderr.slice(-800));
    const [port, browserPath] = fs.readFileSync(portFile, 'utf8').trim().split('\n');
    let targets;
    for (let attempt = 0; attempt < 80; attempt++) {
      try {
        targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
        if (targets.some(target => target.type === 'page')) break;
      } catch {}
      await sleep(40);
    }
    const target = targets?.find(item => item.type === 'page');
    if (!target) throw Error('No Chrome page target');
    const cdp = new CDP(target.webSocketDebuggerUrl);
    await cdp.connect();
    return {
      cdp,
      port,
      browserPath,
      stop() {
        cdp.close();
        child.kill('SIGKILL');
        fs.rmSync(profile, {recursive: true, force: true});
      }
    };
  } catch (error) {
    child.kill('SIGKILL');
    fs.rmSync(profile, {recursive: true, force: true});
    throw error;
  }
}

const CHECK_SOURCE = `(() => {
  const issues = [];
  const visible = el => {
    if (!el || !el.isConnected) return false;
    if (el.closest('[hidden]')) return false;
    if (el.closest('dialog:not([open])')) return false;
    const style = getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden' || Number(style.opacity) === 0) return false;
    const box = el.getBoundingClientRect();
    return box.width > 0 && box.height > 0;
  };
  const bodyText = (document.body?.innerText || '').trim();
  if (!document.body || !bodyText) issues.push('blank-body');
  const technical = /(TypeError|ReferenceError|SyntaxError|RangeError|InvalidStateError|NotAllowedError|NotFoundError|NotSupportedError|SecurityError|DOMException|Cannot read propert|Cannot set propert|is not a function|is not defined|undefined is not|Failed to execute|Uncaught)/i;
  for (const el of document.querySelectorAll('#alert,#warning,#error,[role="alert"],.modelStatus,#login p')) {
    if (visible(el) && technical.test(el.textContent || '')) issues.push('technical-error:' + (el.textContent || '').trim().slice(0, 100));
  }
  const main = document.querySelector('main');
  const login = document.querySelector('#login');
  if ((!main || main.hidden || main.inert) && (!login || login.hidden || login.inert)) issues.push('blank-screen');
  if (main && !main.hidden) {
    if (main.inert) issues.push('main-inert');
    const detail = document.querySelector('#detail');
    const detailVisible = !!detail && visible(detail);
    const panes = [...main.children].filter(el => el.tagName === 'DIV' && visible(el));
    const context = 'hash=' + location.hash + ' panes=' + panes.map(el => el.id).join(',') + ' children=' + [...main.children].map(el => el.tagName + '#' + el.id + ':' + (el.hidden ? 'hidden' : visible(el) ? 'visible' : 'invisible')).join(',');
    if (detailVisible) {
      if (panes.length) issues.push('visible-panes:details-open ' + context);
    } else if (panes.length !== 1) {
      issues.push('visible-panes:' + panes.length + ' ' + context);
    }
    const current = [...document.querySelectorAll('nav a[aria-current="true"]')];
    if (current.length !== 1) issues.push('current-nav:' + current.length);
    else {
      const hashRoot = location.hash.split('/')[0] || '#overview';
      let root = hashRoot === '#management' ? '#overview' : hashRoot;
      if (detailVisible && hashRoot === '#management') {
        const back = document.querySelector('#detail .backLink')?.getAttribute('href') || '#overview';
        const origin = [...document.querySelectorAll('nav a')].find(a => {
          const href = a.getAttribute('href');
          return back === href || back.startsWith(href + '/');
        });
        if (origin) root = origin.getAttribute('href');
      }
      if (detailVisible ? current[0].hash !== root : panes.length === 1 && current[0].hash !== '#' + panes[0].id) issues.push('nav-pane-mismatch:' + current[0].hash + '/' + (detailVisible ? root : panes.map(el => el.id).join(',')));
    }
  }
  const idCounts = new Map();
  for (const el of document.querySelectorAll('[id]')) idCounts.set(el.id, (idCounts.get(el.id) || 0) + 1);
  for (const [id, count] of idCounts) if (count > 1) issues.push('duplicate-id:' + id + 'x' + count);
  const popovers = [...document.querySelectorAll('[popover]:popover-open')].filter(visible);
  if (popovers.length > 1) issues.push('stacked-popovers:' + popovers.length);
  const menus = [...document.querySelectorAll('.selectMenu')].filter(visible);
  if (menus.length > 1) issues.push('stacked-select-menus:' + menus.length);
  const dialogs = [...document.querySelectorAll('dialog[open]')].filter(visible);
  if (dialogs.length > 2) issues.push('stacked-dialogs:' + dialogs.length);
  if (new Set(dialogs.map(el => el.id)).size !== dialogs.length) issues.push('duplicate-dialog');
  const containers = [
    ['#daily > *', 'daily-row'],
    ['#bills > *', 'bill-row'],
    ['#upstreams > *', 'supplier'],
    ['#relays > *', 'relay'],
    ['#people > *', 'account-row'],
    ['#devices tbody > tr', 'device-row'],
    ['[data-i18n].vendor', 'vendor-card']
  ];
  for (const [selector, name] of containers) {
    const elements = [...document.querySelectorAll(selector)].filter(visible);
    if (elements.length < 2) continue;
    const seen = new Set();
    for (const el of elements) {
      const signature = (el.innerText || el.textContent || '').replace(/\\s+/g, ' ').trim();
      if (!signature) continue;
      if (seen.has(signature)) {
        issues.push('duplicate-card:' + name + ':' + signature.slice(0, 80));
        break;
      }
      seen.add(signature);
    }
  }
  return issues;
})()`;

function stableKey(text) {
  return String(text)
    .replace(/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi, '<uuid>')
    .replace(/\b\d{4,}\b/g, '<n>')
    .replace(/\s+/g, ' ')
    .trim()
    .slice(0, 240);
}

class Monkey {
  constructor(cdp) {
    this.cdp = cdp;
    this.errors = [];
    this.dialogs = [];
    this.contextLost = 0;
    this.token = 'monkey-start';
    cdp.on(message => this.handleEvent(message));
  }
  handleEvent(message) {
    if (message.method === 'Runtime.exceptionThrown') {
      const details = message.params.exceptionDetails;
      const text = details.exception?.description || details.text || 'exception';
      this.errors.push('exception:' + text.split('\n')[0]);
    } else if (message.method === 'Runtime.consoleAPICalled' && ['error', 'assert'].includes(message.params.type)) {
      const text = message.params.args.map(arg => arg.value ?? arg.description ?? '').join(' ');
      if (text) this.errors.push('console:' + text);
    } else if (message.method === 'Page.javascriptDialogOpening') {
      this.dialogs.push('native-dialog:' + message.params.type + ':' + message.params.message);
      this.cdp.send('Page.handleJavaScriptDialog', {accept: false}).catch(() => {});
    }
  }
  async evaluate(expression, options = {}) {
    const result = await this.cdp.send('Runtime.evaluate', {
      expression,
      awaitPromise: true,
      returnByValue: true,
      userGesture: true,
      ...options
    });
    if (result.exceptionDetails) {
      const text = result.exceptionDetails.exception?.description || result.exceptionDetails.text;
      throw Object.assign(Error(text), {evaluation: true});
    }
    return result.result.value;
  }
  async init() {
    await this.cdp.send('Page.enable');
    await this.cdp.send('Runtime.enable');
    await this.cdp.send('Network.enable');
    await this.cdp.send('Log.enable');
  }
  async reset(start = this.startHash || '#accounts') {
    this.startHash = start;
    const response = await fetch(BASE + '/api/reset', {
      method: 'POST',
      headers: {'X-Edge-Console': '1', 'Content-Type': 'application/json'},
      body: '{}'
    });
    if (!response.ok) throw Error('Reset failed: HTTP ' + response.status);
    await this.cdp.send('Network.clearBrowserCookies').catch(() => {});
    await this.cdp.send('Network.setCookie', {name: 'raytone_lang', value: 'zh-CN', url: BASE}).catch(() => {});
    await this.cdp.send('Emulation.clearDeviceMetricsOverride').catch(() => {});
    this.errors.length = 0;
    this.dialogs.length = 0;
    await this.setToken();
    await this.cdp.send('Page.navigate', {url: BASE + '/' + start});
    await this.waitReady();
    this.token = 'monkey-' + Date.now() + '-' + Math.random();
    await this.setToken();
    await sleep(25);
    this.errors.length = 0;
    this.dialogs.length = 0;
  }
  async setToken() {
    await this.safeEvaluate(`window.__raytoneMonkeyToken = ${JSON.stringify(this.token)}`).catch(() => {});
  }
  async ensureLoaded() {
    for (let attempt = 0; attempt < 120; attempt++) {
      try {
        const state = await this.evaluate(`({token: window.__raytoneMonkeyToken || null, ready: document.readyState})`);
        if (state.token === this.token && state.ready === 'complete') return false;
        await this.waitReady();
        await this.setToken();
        return true;
      } catch (error) {
        const message = String(error.message || error);
        if (/Execution context was destroyed|Cannot find context|Inspected target navigated/i.test(message)) {
          await sleep(30);
          continue;
        }
        throw error;
      }
    }
    return false;
  }
  async waitReady(timeout = 7500) {
    const deadline = Date.now() + timeout;
    while (Date.now() < deadline) {
      try {
        const ready = await this.evaluate(`(() => {
          const main = document.querySelector('main');
          const active = main && [...main.children].find(el => el.tagName === 'DIV' && !el.hidden);
          return document.readyState === 'complete' && !!main && !main.hidden && !!active && !active.inert;
        })()`);
        if (ready) return;
      } catch {}
      await sleep(30);
    }
    throw Error('Timed out waiting for console ready');
  }
  async safeEvaluate(expression) {
    for (let attempt = 0; attempt < 120; attempt++) {
      try {
        return await this.evaluate(expression);
      } catch (error) {
        const message = String(error.message || error);
        if (/Execution context was destroyed|Cannot find context|Inspected target navigated|Target closed|navigation/i.test(message)) {
          this.contextLost++;
          await sleep(30);
          continue;
        }
        throw error;
      }
    }
    throw Error('Execution context kept disappearing');
  }
  async inspect(waitMs) {
    let issues;
    for (let attempt = 0; attempt < 100; attempt++) {
      try {
        issues = await this.evaluate(`new Promise(resolve => setTimeout(() => resolve(${CHECK_SOURCE}), ${waitMs}))`);
        break;
      } catch (error) {
        const message = String(error.message || error);
        if (/Execution context was destroyed|Cannot find context|Inspected target navigated|Target closed|navigation/i.test(message)) {
          await sleep(30);
          continue;
        }
        throw error;
      }
    }
    if (!issues) throw Error('Invariant evaluation did not settle');
    await sleep(5);
    const newErrors = this.errors.splice(0);
    const newDialogs = this.dialogs.splice(0);
    for (const text of newErrors) issues.push(text);
    for (const text of newDialogs) issues.push(text);
    return issues;
  }
  async candidates() {
    return this.safeEvaluate(`(() => {
      const visible = el => {
        if (!el || !el.isConnected) return false;
        if (el.closest('[hidden]')) return false;
        if (el.closest('dialog:not([open])')) return false;
        if (el.closest('[inert]')) return false;
        const style = getComputedStyle(el);
        if (style.display === 'none' || style.visibility === 'hidden' || style.pointerEvents === 'none') return false;
        const box = el.getBoundingClientRect();
        return box.width > 1 && box.height > 1 && box.bottom > 0 && box.right > 0 && box.top < innerHeight && box.left < innerWidth;
      };
      const hit = el => {
        const box = el.getBoundingClientRect();
        const x = box.left + box.width / 2, y = box.top + box.height / 2;
        const found = document.elementFromPoint(x, y);
        return !!found && (found === el || el.contains(found));
      };
      const unique = el => el.id && document.querySelectorAll('#' + CSS.escape(el.id)).length === 1;
      const selector = el => {
        if (unique(el)) return '#' + CSS.escape(el.id);
        const parts = [];
        let node = el;
        while (node && node.nodeType === 1 && node !== document.documentElement) {
          if (unique(node)) {
            parts.unshift('#' + CSS.escape(node.id));
            break;
          }
          let index = 0;
          for (let sibling = node; sibling; sibling = sibling.previousElementSibling) {
            if (sibling.tagName === node.tagName) index++;
          }
          let part = node.tagName.toLowerCase() + ':nth-of-type(' + index + ')';
          if (node.getAttribute('href')) part += '[href=' + JSON.stringify(node.getAttribute('href')) + ']';
          parts.unshift(part);
          node = node.parentElement;
        }
        return parts.join(' > ');
      };
      const controls = [...document.querySelectorAll('a[href],button,input,select,textarea,label,[role="button"],[role="option"],[role="switch"],[onclick]')];
      const out = [];
      for (const el of controls) {
        if (!visible(el) || !hit(el)) continue;
        if (el.matches(':disabled') || el.closest('fieldset:disabled')) continue;
        if (el.matches('input[type="hidden"]')) continue;
        const box = el.getBoundingClientRect();
        out.push({
          selector: selector(el),
          tag: el.tagName.toLowerCase(),
          type: el.getAttribute('type') || '',
          role: el.getAttribute('role') || '',
          text: (el.innerText || el.getAttribute('aria-label') || el.getAttribute('title') || '').replace(/\\s+/g, ' ').trim().slice(0, 60),
          editable: (el.matches('input:not([type="checkbox"]):not([type="radio"]):not([type="button"]):not([type="submit"]):not([type="range"]):not([type="file"]):not([type="color"])') || el.matches('textarea')),
          width: box.width,
          height: box.height
        });
      }
      return out;
    })()`);
  }
  async locate(selector, scroll = true) {
    return this.safeEvaluate(`(() => {
      const el = document.querySelector(${JSON.stringify(selector)});
      if (!el || !el.isConnected) return {missing: true, reason: 'missing'};
      if (el.closest('[inert]')) return {missing: true, reason: 'inert'};
      if (el.closest('dialog:not([open])')) return {missing: true, reason: 'closed-dialog'};
      if (el.closest('[hidden]')) return {missing: true, reason: 'hidden'};
      const style = getComputedStyle(el);
      if (style.display === 'none' || style.visibility === 'hidden') return {missing: true, reason: 'css-hidden'};
      if (${scroll}) el.scrollIntoView({block: 'center', inline: 'center', behavior: 'instant'});
      const box = el.getBoundingClientRect();
      if (box.width < 1 || box.height < 1) return {missing: true, reason: 'zero-size'};
        return {x: box.left + box.width / 2, y: box.top + box.height / 2, disabled: el.matches(':disabled')};
    })()`);
  }
  async clickPoint(x, y) {
    const expression = `(() => {
      const hit = document.elementFromPoint(${Number(x)}, ${Number(y)});
      if (!hit) return {hit: false};
      const base = {bubbles: true, cancelable: true, view: window, clientX: ${Number(x)}, clientY: ${Number(y)}, button: 0};
      hit.dispatchEvent(new PointerEvent('pointerdown', {...base, buttons: 1, pointerId: 1, pointerType: 'mouse', isPrimary: true}));
      hit.dispatchEvent(new MouseEvent('mousedown', {...base, buttons: 1, detail: 1}));
      hit.dispatchEvent(new PointerEvent('pointerup', {...base, buttons: 0, pointerId: 1, pointerType: 'mouse', isPrimary: true}));
      hit.dispatchEvent(new MouseEvent('mouseup', {...base, buttons: 0, detail: 1}));
      const active = hit.closest('button,a[href],input,label,select,textarea,[onclick],[role="button"],[role="option"],[role="switch"]');
      if (active && typeof active.click === 'function') active.click();
      else hit.dispatchEvent(new MouseEvent('click', {...base, buttons: 0, detail: 1}));
      return {hit: true, tag: hit.tagName.toLowerCase()};
    })()`;
    try {
      return await this.evaluate(expression, {awaitPromise: false});
    } catch (error) {
      const message = String(error.message || error);
      if (/Execution context was destroyed|Cannot find context|Inspected target navigated/i.test(message)) return {navigated: true};
      throw error;
    }
  }
  async perform(action) {
    if (action.type === 'click') {
      if (process.env.TRACE) console.error('  locate', action.selector);
      const point = await this.locate(action.selector);
      if (process.env.TRACE) console.error('  located', point);
      if (point.missing) return {missing: true, reason: point.reason};
      if (point.disabled) return {missing: true, reason: 'disabled'};
      const clicks = action.selector === '#language' ? 1 : action.count;
      for (let index = 0; index < clicks; index++) {
        if (process.env.TRACE) console.error('  click', index, point.x, point.y);
        const clicked = await this.clickPoint(point.x, point.y);
        if (process.env.TRACE) console.error('  clicked', index, clicked);
        if (clicked?.navigated) break;
        if (index < clicks - 1) await sleep(action.interval);
      }
      return {ok: true};
    }
    if (action.type === 'fill') {
      return this.safeEvaluate(`(() => {
        const el = document.querySelector(${JSON.stringify(action.selector)});
        if (!el || !el.isConnected) return {missing: true, reason: 'missing'};
        if (el.closest('[inert]') || el.closest('dialog:not([open])') || el.closest('[hidden]')) return {missing: true, reason: 'hidden'};
        if (el.matches(':disabled')) return {missing: true, reason: 'disabled'};
        el.focus({preventScroll: true});
        const prototype = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
        const setter = Object.getOwnPropertyDescriptor(prototype, 'value')?.set;
        if (setter) setter.call(el, ${JSON.stringify(action.value)});
        else el.value = ${JSON.stringify(action.value)};
        el.dispatchEvent(new InputEvent('input', {bubbles: true, inputType: 'insertText', data: ${JSON.stringify(action.value)}}));
        el.dispatchEvent(new Event('change', {bubbles: true}));
        return {ok: true};
      })()`);
    }
    if (action.type === 'key') {
      const keys = {
        Tab: {code: 'Tab', vk: 9},
        Enter: {code: 'Enter', vk: 13},
        Escape: {code: 'Escape', vk: 27},
        Backspace: {code: 'Backspace', vk: 8},
        ArrowDown: {code: 'ArrowDown', vk: 40},
        ArrowUp: {code: 'ArrowUp', vk: 38},
        ArrowLeft: {code: 'ArrowLeft', vk: 37},
        ArrowRight: {code: 'ArrowRight', vk: 39},
        Space: {code: 'Space', vk: 32, key: ' ', text: ' '}
      };
      const spec = keys[action.key];
      await this.cdp.send('Input.dispatchKeyEvent', {
        type: spec.text ? 'keyDown' : 'rawKeyDown',
        key: spec.key || action.key,
        code: spec.code,
        windowsVirtualKeyCode: spec.vk,
        nativeVirtualKeyCode: spec.vk,
        text: spec.text || ''
      });
      await this.cdp.send('Input.dispatchKeyEvent', {
        type: 'keyUp',
        key: spec.key || action.key,
        code: spec.code,
        windowsVirtualKeyCode: spec.vk,
        nativeVirtualKeyCode: spec.vk
      });
      return {ok: true};
    }
    if (action.type === 'resize') {
      await this.cdp.send('Emulation.setDeviceMetricsOverride', {
        width: action.width,
        height: action.height,
        deviceScaleFactor: 1,
        mobile: false
      });
      return {ok: true};
    }
    if (action.type === 'scroll') {
      await this.safeEvaluate(`window.scrollBy(${action.dx}, ${action.dy})`);
      return {ok: true};
    }
    throw Error('Unknown action ' + action.type);
  }
  async run(actions, options = {}) {
    const {stopOnFailure = true, settle = 35} = options;
    for (let index = 0; index < actions.length; index++) {
      const action = actions[index];
      let outcome;
      try {
        outcome = await this.perform(action);
      } catch (error) {
        const message = String(error.message || error);
        if (/Execution context was destroyed|Cannot find context|Inspected target navigated/i.test(message)) {
          await this.waitReady().catch(() => {});
          await sleep(settle);
          const issues = await this.inspect(0);
          if (issues.length && stopOnFailure) return {failed: true, violation: this.violation(issues, index), step: index};
          continue;
        }
        if (error.evaluation) return {failed: true, violation: {key: 'action-error:' + stableKey(message), issues: [message]}, step: index, outcome: {missing: true}};
        throw error;
      }
      if (outcome?.missing) {
        if (options.strict) return {failed: false, stale: true, step: index};
        continue;
      }
      await sleep(settle);
      if (await this.ensureLoaded()) await sleep(settle);
      const issues = await this.inspect(0);
      if (issues.length) {
        const violation = this.violation(issues, index);
        if (stopOnFailure) return {failed: true, violation, step: index, outcome};
        (options.all ||= []).push(violation);
      }
    }
    await sleep(40);
    const tail = await this.inspect(0);
    if (tail.length) {
      const violation = this.violation(tail, actions.length - 1);
      if (stopOnFailure) return {failed: true, violation, step: actions.length - 1};
      (options.all ||= []).push(violation);
    }
    return options.all?.length ? {failed: true, violation: options.all[0], all: options.all} : {failed: false};
  }
  violation(issues, step) {
    const primary = issues[0];
    const key = /^(exception|console):/.test(primary) ? stableKey(primary) : primary.split(' ')[0].slice(0, 160);
    return {key, issues, step};
  }
}

const WEIRD_VALUES = [
  '<script>alert(1)</script>',
  '<img src=x onerror=alert(1)>',
  'password {name} {count}',
  '　全角空格\t\n回车',
  '🚀🔥👨‍👩‍👧‍👦',
  'DIRECTION \u202Eoverride\u202C',
  'A'.repeat(300),
  'base64://?&=#%00%FF',
  '../../../etc/passwd',
  '"\'`$(){}[]\\',
  '0',
  '-1',
  '1e309',
  'NaN',
  '999999999999999999999999999999',
  'null true false undefined',
  '\u200B\u200D',
  'DROP TABLE accounts; --',
  'https://evil.invalid/path?x=1',
  '中文 English 🧪'
];

function chooseWeighted(random, items, weights) {
  const total = weights.reduce((sum, weight) => sum + weight, 0);
  let roll = random() * total;
  for (let index = 0; index < items.length; index++) {
    roll -= weights[index];
    if (roll <= 0) return index;
  }
  return items.length - 1;
}

async function generateAction(monkey, random) {
  const candidates = await monkey.candidates();
  const editable = candidates.filter(item => item.editable);
  const roll = random();
  if (candidates.length && roll < 0.62) {
    const chosen = candidates[Math.floor(random() * candidates.length)];
    let count = 1;
    const countRoll = random();
    if (chosen.selector !== '#language') {
      if (countRoll > 0.82) count = 4 + Math.floor(random() * 3);
      else if (countRoll > 0.62) count = 3;
      else if (countRoll > 0.38) count = 2;
    }
    const intervals = [35, 55, 80, 110, 150, 200];
    return {type: 'click', selector: chosen.selector, count, interval: intervals[Math.floor(random() * intervals.length)], label: chosen.text};
  }
  if (editable.length && random() < 0.62) {
    const chosen = editable[Math.floor(random() * editable.length)];
    const value = WEIRD_VALUES[Math.floor(random() * WEIRD_VALUES.length)];
    return {type: 'fill', selector: chosen.selector, value, label: chosen.text};
  }
  if (random() < 0.42) {
    const keyChoices = ['Tab', 'Enter', 'Escape', 'Backspace', 'ArrowDown', 'ArrowUp', 'ArrowLeft', 'ArrowRight', 'Space'];
    const key = keyChoices[Math.floor(random() * keyChoices.length)];
    return {type: 'key', key};
  }
  if (random() < 0.5) {
    return {type: 'scroll', dx: Math.round((random() - 0.5) * 1200), dy: Math.round((random() - 0.5) * 1400)};
  }
  const widths = [320, 390, 480, 800, 1024, 1280, 1440];
  return {type: 'resize', width: widths[Math.floor(random() * widths.length)], height: 700 + Math.floor(random() * 300)};
}

function describeAction(action) {
  if (action.type === 'click') {
    const repeat = action.count > 1 ? ' ×' + action.count + ' (rapid, ' + action.interval + 'ms)' : '';
    return `点击 ${action.selector}${action.label ? ' 「' + action.label + '」' : ''}${repeat}`;
  }
  if (action.type === 'fill') return `在 ${action.selector} 输入 ${JSON.stringify(action.value.length > 40 ? action.value.slice(0, 40) + '…(' + action.value.length + ')' : action.value)}`;
  if (action.type === 'key') return `按键 ${action.key}`;
  if (action.type === 'resize') return `窗口调整为 ${action.width}×${action.height}`;
  if (action.type === 'scroll') return `滚动 (${action.dx}, ${action.dy})`;
  return JSON.stringify(action);
}

async function replay(monkey, actions, targetKey) {
  await monkey.reset(monkey.startHash);
  let result;
  try {
    result = await monkey.run(actions, {stopOnFailure: true, settle: 35});
  } catch (error) {
    const message = String(error.message || error);
    if (/Execution context was destroyed|Cannot find context|Inspected target navigated/i.test(message)) {
      await monkey.waitReady().catch(() => {});
      const issues = await monkey.inspect(35);
      result = issues.length ? {failed: true, violation: monkey.violation(issues, actions.length - 1), step: actions.length - 1} : {failed: false};
    } else {
      throw error;
    }
  }
  if (!result.failed) return {reproduced: false};
  if (targetKey && result.violation.key !== targetKey) return {reproduced: false, other: result.violation};
  return {reproduced: true, ...result};
}

async function shrink(monkey, actions, violation, log) {
  let best = actions.slice(0, violation.step + 1);
  let attempts = 0;
  const test = async (candidate, label) => {
    if (!candidate.length) return false;
    attempts++;
    const outcome = await replay(monkey, candidate, violation.key);
    if (outcome.reproduced) log(`  shrink[${attempts}] ${label}: ${candidate.length} steps`);
    return outcome.reproduced;
  };
  if (!await test(best, 'full prefix')) {
    return {steps: best, verified: false, attempts};
  }
  let granularity = 2;
  while (best.length >= 2) {
    const chunkSize = Math.ceil(best.length / granularity);
    const chunks = [];
    for (let start = 0; start < best.length; start += chunkSize) chunks.push(best.slice(start, start + chunkSize));
    let reduced = false;
    for (const chunk of chunks) {
      const complement = best.filter(action => !chunk.includes(action));
      if (!complement.length) continue;
      if (await test(complement, `remove ${chunk.length}`)) {
        best = complement;
        granularity = Math.max(2, granularity - 1);
        reduced = true;
        break;
      }
    }
    if (!reduced) {
      if (granularity >= best.length) break;
      granularity = Math.min(best.length, granularity * 2);
    }
    if (attempts > 260) break;
  }
  for (let index = 0; index < best.length; index++) {
    const action = best[index];
    if (action.type !== 'click' || action.count <= 1) continue;
    let count = action.count;
    while (count > 1) {
      const smaller = {...action, count: count - 1};
      const candidate = best.map((item, i) => i === index ? smaller : item);
      if (!await test(candidate, `reduce clicks to ${smaller.count}`)) break;
      best = candidate;
      count = smaller.count;
    }
  }
  const verified = await test(best, 'final');
  return {steps: best, verified, attempts};
}

async function main() {
  const args = process.argv.slice(2);
  const option = (name, fallback) => {
    const index = args.indexOf('--' + name);
    return index >= 0 ? Number(args[index + 1]) : fallback;
  };
  const seeds = option('seeds', 6);
  const steps = option('steps', 90);
  const baseSeed = option('seed', 1);
  const verbose = args.includes('--verbose');
  const startFlagIndex = args.indexOf('--start');
  const startOverride = startFlagIndex >= 0 ? args[startFlagIndex + 1] : null;
  const starts = ['#accounts', '#providers', '#uplinks', '#audit', '#devices', '#overview', '#accounts/new', '#providers/add', '#accounts/edit/team-0', '#providers/edit/rb-deepseek', '#accounts/sessions/team-0', '#accounts/models/team-0'];
  const preview = await ensurePreview();
  const chrome = await launchChrome();
  const monkey = new Monkey(chrome.cdp);
  let failed = false;
  try {
    await monkey.init();
    for (let offset = 0; offset < seeds && !failed; offset++) {
      const seed = baseSeed + offset;
      const random = rng(seed);
      const start = startOverride || starts[offset % starts.length];
      await monkey.reset(start);
      if (verbose) console.log(`seed ${seed} start=${start}`);
      const actions = [];
      const violations = [];
      for (let step = 0; step < steps; step++) {
        let action;
        for (let retry = 0; retry < 8; retry++) {
          try {
            if (process.env.TRACE) console.error('generate start', step + 1);
            action = await generateAction(monkey, random);
            if (process.env.TRACE) console.error('generate end', step + 1);
            break;
          } catch (error) {
            const message = String(error.message || error);
            if (/Execution context was destroyed|Cannot find context|Inspected target navigated/i.test(message)) {
              await monkey.waitReady().catch(() => {});
              await sleep(35);
              continue;
            }
            throw error;
          }
        }
        if (!action) {
          await monkey.waitReady();
          action = await generateAction(monkey, random);
        }
        actions.push(action);
        if (verbose) console.log(`[seed ${seed}] ${step + 1}. ${describeAction(action)}`);
        let outcome;
        try {
          if (process.env.TRACE) console.error('perform start', step + 1);
          outcome = await monkey.perform(action);
          if (process.env.TRACE) console.error('perform end', step + 1);
        } catch (error) {
          const message = String(error.message || error);
          if (/Execution context was destroyed|Cannot find context|Inspected target navigated/i.test(message)) {
            await monkey.waitReady().catch(() => {});
            await sleep(35);
            outcome = {ok: true};
          } else {
            throw error;
          }
        }
        if (outcome?.missing) continue;
        await sleep(35);
        if (await monkey.ensureLoaded()) await sleep(35);
        if (process.env.TRACE) console.error('inspect start', step + 1);
        let issues;
        for (let retry = 0; retry < 50; retry++) {
          try {
            issues = await monkey.inspect(0);
            break;
          } catch (error) {
            const message = String(error.message || error);
            if (/Execution context was destroyed|Cannot find context|Inspected target navigated/i.test(message)) {
              await monkey.waitReady().catch(() => {});
              await sleep(35);
              continue;
            }
            throw error;
          }
        }
        if (process.env.TRACE) console.error('inspect end', step + 1, issues);
        if (issues?.length) {
          const violation = monkey.violation(issues, step);
          violations.push(violation);
          failed = true;
          console.log(`\nFAIL seed=${seed} start=${start} after ${actions.length} actions`);
          console.log('Violations:');
          for (const issue of violation.issues) console.log('  - ' + issue);
          console.log(`Root violation key: ${violation.key}`);
          console.log('Shrinking ' + actions.length + ' actions...');
          const proof = await replay(monkey, actions, violation.key);
          if (!proof.reproduced) {
            console.log('  replay of full prefix did not reproduce; keeping original prefix');
            console.log('Random sequence:');
            actions.slice(0, step + 1).forEach((item, index) => console.log(`  ${index + 1}. ${describeAction(item)}`));
          } else {
            const reduced = await shrink(monkey, actions, violation, console.log);
            console.log(`Minimal reproducing sequence (${reduced.steps.length} steps, verified=${reduced.verified}, replays=${reduced.attempts}):`);
            reduced.steps.forEach((item, index) => console.log(`  ${index + 1}. ${describeAction(item)}`));
            if (reduced.steps.length > 5) console.log('  warning: minimal sequence is longer than 5 steps');
            console.log('\nOriginal sequence (seed=' + seed + ', ' + actions.length + ' actions):');
            actions.forEach((item, index) => console.log(`  ${index + 1}. ${describeAction(item)}`));
            console.log('\nReplay JSON: ' + JSON.stringify(reduced.steps));
          }
          break;
        }
      }
      if (!failed) console.log(`seed ${seed} (${start}): PASS (${actions.length} actions)`);
    }
  } finally {
    chrome.stop();
    preview.stop();
  }
  process.exit(failed ? 1 : 0);
}

if (require.main === module) {
  main().catch(error => {
    console.error(error.stack || error);
    process.exit(1);
  });
}
module.exports = {Monkey, launchChrome, ensurePreview, rng};
