'use strict';
// Actual assets; every browser request is fulfilled with synthetic data or blocked.
const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { chromium } = require('playwright-core');
const { navigate, openMenu } = require('./playwright-navigation.cjs');

const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const out = path.resolve(process.env.MW_POLISH_OUT || path.join(__dirname, 'evidence-ui-polish'));
const names = ['index.html', 'app.css', 'app.js', 'setup.html', 'setup.css', 'setup.js'];
const bodies = Object.fromEntries(names.map(name => [name, fs.readFileSync(path.join(assets, name))]));
fs.mkdirSync(out, { recursive: true });
const report = {
  isolation: 'Synthetic authenticated fixtures only. No production credentials, services, notifications or upstream requests.',
  themes: 'Light monochrome workspace and account pages, checked under both system preferences.',
  source_sha256: Object.fromEntries(names.map(name => [name, crypto.createHash('sha256').update(bodies[name]).digest('hex')])),
  cases: []
};
let browser;
before(async () => {
  browser = await chromium.launch({
    executablePath: process.env.MW_CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    args: ['--disable-background-networking', '--disable-component-update', '--no-first-run']
  });
  report.browser = browser.version();
});
after(async () => {
  await browser?.close();
  report.summary = { total: report.cases.length, passed: report.cases.filter(item => item.pass).length };
  fs.writeFileSync(path.join(out, 'qa-ui-polish.json'), JSON.stringify(report, null, 2));
});
const deferred = () => { let resolve; const promise = new Promise(done => { resolve = done; }); return { promise, resolve }; };
const configs = [
  { width: 1440, colorScheme: 'light', touch: false },
  { width: 768, colorScheme: 'dark', touch: false },
  { width: 390, colorScheme: 'light', touch: true },
  { width: 320, colorScheme: 'dark', touch: true }
];
const strategy = i => ({ id: 'condition_' + i, window: '1h', direction: 'both', threshold_percent: i + 2, cooldown: '30m', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' });
const initial = () => ({
  revision: 'polish-fixture', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s',
  external_links: { revision: 'links-initial', items: [] },
  telegram: { configured: false, enabled: false, sync_all: true },
  markets: { binance: { symbols: ['BTCUSDT', 'ETHUSDT'] }, alpaca: { symbols: ['AAPL'] } },
  webhooks: [{ id: 'default', name: '合成验收通知目标', configured: true, headers_configured: false }],
  templates: [{ id: 'template_1', name: '合成验收多窗口模板', strategies: [strategy(0), strategy(1)] }],
  alerts: [{ market: 'binance', symbol: 'BTCUSDT', strategies: Array.from({ length: 8 }, (_, i) => strategy(i)) }],
});
function status() {
  const now = new Date().toISOString();
  return { running: true, dry_run: true, last_results: [], recent_events: [],
    watch_quotes: [{ market: 'binance', symbol: 'BTCUSDT', price: 123.45, quote_time: now }],
  };
}
async function fixture(t, config, kind = 'app') {
  const context = await browser.newContext({ viewport: { width: config.width, height: 900 }, isMobile: config.touch, hasTouch: config.touch, colorScheme: config.colorScheme, serviceWorkers: 'block' });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const f = { page, context, kind, stored: initial(), loggedIn: kind === 'app', calls: [], errors: [], unknown: [], offline: false, gates: [] };
  page.on('pageerror', error => f.errors.push(error.message));
  page.on('dialog', dialog => {
    const accept = dialog.type() === 'confirm' ? f.confirm : dialog.type() === 'beforeunload' && f.allowReload;
    return accept ? dialog.accept() : dialog.dismiss();
  });
  if (context.routeWebSocket) await context.routeWebSocket('**/*', socket => { f.unknown.push('WebSocket'); socket.close(); });
  t.after(async () => { f.gates.forEach(gate => gate.resolve()); await context.close(); });
  await context.route('**/*', async route => {
    const request = route.request(), url = new URL(request.url());
    const json = (body, code = 200) => route.fulfill({ status: code, contentType: 'application/json', body: JSON.stringify(body) });
    if (url.origin !== 'https://polish.fixture.test') { f.unknown.push(url.origin); return route.abort(); }
    const name = url.pathname === '/' ? (kind === 'setup' ? 'setup.html' : 'index.html') : path.basename(url.pathname);
    if (url.pathname === '/assets/logo.png' && request.method() === 'GET') return route.fulfill({ contentType: 'image/png', path: path.join(assets, 'logo.png') });
    if (bodies[name] && request.method() === 'GET') return route.fulfill({ contentType: name.endsWith('.html') ? 'text/html' : name.endsWith('.css') ? 'text/css' : 'application/javascript', body: bodies[name] });
    f.calls.push({ path: url.pathname, method: request.method() });
    if (url.pathname === '/api/setup') {
      if (request.method() === 'GET') return json({ enabled: true });
      if (f.setupGate) await f.setupGate.promise;
      return json({ error: 'Synthetic setup rejection' }, 400);
    }
    if (url.pathname === '/api/session') {
      if (f.sessionGate) await f.sessionGate.promise;
      return json(f.loggedIn ? { csrf: 'synthetic-polish-session' } : {}, f.loggedIn ? 200 : 401);
    }
    if (url.pathname === '/api/login') {
      if (f.loginGate) await f.loginGate.promise;
      if (!f.acceptLogin) return json({ error: '合成登录错误' }, 401);
      f.loggedIn = true; return json({ csrf: 'synthetic-polish-session' });
    }
    if (url.pathname === '/api/settings' && request.method() === 'GET') return json(f.stored);
    if (url.pathname === '/api/external-links' && request.method() === 'POST') {
      const { revision, items } = request.postDataJSON();
      if (revision !== f.stored.external_links.revision) return json({}, 409);
      f.stored.external_links = { revision: 'links-' + f.calls.length, items };
      return json(f.stored.external_links);
    }
    if (request.method() === 'GET') {
      const updated_at = new Date().toISOString();
      if (url.pathname === '/api/markets' && url.searchParams.get('market') === 'binance') {
        return json({ market: 'binance', updated_at, items: [
          { symbol: 'TESTBUSDT', price: 50, change: 1, volume: 1000 },
          { symbol: 'SOLUSDT', price: 9, change: 0, volume: 800000 },
          { symbol: 'ETHUSDT', price: 150, change: -1, volume: 20000000 },
          { symbol: 'BTCUSDT', price: 120, change: 2.5, volume: 3200000 }
        ] });
      }
      if (url.pathname === '/api/market-meta') return json({ updated_at, items: [
        { symbol: 'TESTBUSDT', name: 'Sample (bStocks)', supply: 1000000000 },
        { symbol: 'BTCUSDT', name: 'Bitcoin', supply: 1000000 },
        { symbol: 'ETHUSDT', name: 'Ethereum', supply: 500000 },
        { symbol: 'SOLUSDT', name: 'Solana' }
      ] });
      const symbol = url.searchParams.get('symbol');
      if (url.pathname === '/api/equity-history' && f.stored.markets.alpaca.symbols.includes(symbol)) {
        const source = f.stored.equity_source;
        if (source === 'binance_stocks') {
          if (f.stockPrices) return json(f.stockPrices(symbol));
          if (symbol === 'MSFT') return json({ source, symbol, prices: [80, 82], day_base: 80, days: 1, updated_at });
          if (symbol === 'SPY') return json({ source, symbol, prices: [], updated_at });
          const prices = [98, 98.2, 98.1, 99, 99.25, 99.8, 101, 100.7, 101.25, 102, 100.8, 100, 100.4, 99.8, 100.7, 101];
          if (symbol === 'QQQ') return json({ source, symbol, prices: prices.reverse(), days: 5, hour_base: 99, day_base: 100, week_base: 101, updated_at: '2026-12-15T00:36:00Z' });
          return json({ source, symbol, prices, days: 5, hour_base: 100, day_base: 102, week_base: 98, updated_at });
        }
        return json({ source, symbol, prices: [98, ...Array.from({ length: 143 }, (_, i) => 99 + Math.sin(i / 5)), 102, ...Array(23).fill(100), 101], updated_at });
      }
      if (url.pathname === '/api/market-history' && ['BTCUSDT', 'ETHUSDT', 'SOLUSDT'].includes(symbol)) {
        const prices = symbol === 'BTCUSDT' ? [100, ...Array(167).fill(150), 120] : [8, 9];
        return json({ symbol, prices, updated_at });
      }
    }
    if (request.method() === 'POST' && ['/api/webhooks', '/api/symbol-alerts', '/api/alert-batch', '/api/alert-templates', '/api/settings'].includes(url.pathname)) {
      const data = request.postDataJSON();
      if (data.revision !== f.stored.revision) return json({}, 409);
      if (url.pathname === '/api/webhooks') {
        f.stored.webhooks = data.webhooks.map(({ id, name, url }) => ({ id, name, configured: Boolean(url), headers_configured: false }));
      } else if (url.pathname === '/api/settings') {
        const { default_webhook_id, poll_interval, dry_run } = data;
        Object.assign(f.stored, { default_webhook_id, poll_interval, dry_run });
      } else if (url.pathname === '/api/alert-templates') {
        f.stored.templates = data.templates;
      } else {
        const batch = url.pathname === '/api/alert-batch';
        if (batch) f.batchWrite = data;
        else f.alertWrite = data;
        for (const { market, symbol, strategies } of batch ? data.alerts : [data]) {
          const watch = f.stored.markets[market].symbols;
          if (!watch.includes(symbol)) {
            if (!data.add_to_watchlist) return json({}, 400);
            watch.push(symbol);
          }
          f.stored.alerts = f.stored.alerts.filter(alert => market !== alert.market || symbol !== alert.symbol);
          if (strategies.length) f.stored.alerts.push({ market, symbol, strategies });
        }
        if (data.save_template) f.stored.templates.push(data.save_template);
      }
      f.stored.revision = 'saved-' + f.calls.length;
      return json({ revision: f.stored.revision });
    }
    if (url.pathname === '/api/watchlist' && request.method() === 'POST') {
      f.watchWrite = request.postDataJSON();
      if (f.watchWrite.market !== 'binance' || f.watchWrite.revision !== f.stored.revision) return json({}, 409);
      f.stored.markets.binance.symbols = f.watchWrite.symbols;
      f.stored.revision = 'watch-updated';
      return json({ revision: f.stored.revision });
    }
    if (url.pathname === '/api/status') return json(f.offline ? { error: 'Synthetic offline state' } : (f.status || status)(), f.offline ? 503 : 200);
    if (url.pathname === '/api/webhook/status' && url.searchParams.get('webhook_id') === 'default') return json({ webhook_id: 'default', configured: true, dry_run: true, revision: f.stored.revision, cooldown_seconds: 0, last_test: null });
    f.unknown.push(request.method() + ' ' + url.pathname);
    return json({ error: 'Unknown synthetic route blocked' }, 599);
  });
  return f;
}
async function ready(f) {
  await f.page.waitForFunction(() => document.querySelector('#settings-fields') && !document.querySelector('#settings-fields').disabled && !document.querySelector('#refresh-status').disabled);
}
async function checkLogo(page) {
  const icon = await page.locator('link[rel="icon"]').getAttribute('href');
  assert.equal(icon, '/assets/logo.png');
  assert.ok(await page.locator('img.mark:visible').evaluate((img, href) =>
    img.complete && img.naturalWidth > 0 && img.currentSrc === new URL(href, location.href).href, icon));
}
async function geometry(page) {
  const value = await page.evaluate(() => ({ viewport: document.documentElement.clientWidth, scroll: document.documentElement.scrollWidth, scheme: getComputedStyle(document.documentElement).colorScheme }));
  assert.ok(value.scroll <= value.viewport + 1, 'Page must not overflow horizontally: ' + JSON.stringify(value));
  return value;
}
async function shot(f, result, name) {
  result.views ||= [];
  result.views.push({ name, ...await geometry(f.page) });
  await f.page.screenshot({ path: path.join(out, result.name + '-' + name + '.png'), fullPage: false, animations: 'disabled' });
}
async function style(locator) {
  return locator.evaluate(element => {
    const css = getComputedStyle(element);
    return { background: css.backgroundColor, shadow: css.boxShadow, borderStyle: css.borderTopStyle, borderWidth: css.borderTopWidth, borderColor: css.borderTopColor, radius: css.borderRadius, opacity: css.opacity };
  });
}
function gate(f, key) { const value = deferred(); f[key] = value; f.gates.push(value); return value; }
async function checked(f, result) { assert.deepEqual(f.errors, []); assert.deepEqual(f.unknown, []); result.pass = true; }

for (const config of [configs[0], configs[2]]) test(`refresh keeps alert and settings pages while fetching current data at ${config.width}px`, async t => {
  const result = { name: 'refresh-pages-' + config.width }; report.cases.push(result);
  const f = await fixture(t, config), p = f.page;
  await p.goto('https://polish.fixture.test/'); await ready(f);
  for (const tab of ['alerts', 'history', 'connections', 'runtime', 'links', 'status']) {
    await navigate(p, tab, config.touch ? 'touch' : 'click');
    if (tab === 'history') await p.click('[data-history-filter="alpaca"]');
    if (tab === 'status') await p.click('#result-details > summary');
    if (tab === 'links') {
      await p.fill('#link-name', '未保存的草稿');
      f.allowReload = true;
      f.stored.external_links = { revision: 'links-updated', items: [{ name: '最新日历', url: 'https://calendar.fixture.test/' }] };
    }
    const before = f.calls.length;
    await p.reload(); await ready(f);
    f.allowReload = false;
    const section = ['alerts', 'history'].includes(tab) ? 'alerts' : 'settings';
    const panel = await p.getAttribute('#tab-' + tab, 'aria-controls');
    assert.equal(await p.getAttribute('.section-nav [aria-current="page"]', 'id'), 'nav-' + section);
    assert.equal(await p.getAttribute('[data-tab][aria-current="page"]', 'data-tab'), tab);
    assert.ok(await p.isVisible('#' + panel), tab);
    assert.ok(await p.isHidden('#monitor-panel'));
    if (tab === 'alerts') {
      await p.click('#tab-strategies');
      await p.reload(); await ready(f);
      assert.ok(await p.isVisible('#strategies-panel'));
      await p.click('#close-template-manager');
      assert.ok(await p.isVisible('#alerts-panel'));
    }
    if (tab === 'history') assert.ok(await p.isVisible('#alert-history-details[open] [data-history-filter="alpaca"][aria-pressed="true"]'));
    if (tab === 'status') assert.ok(await p.isVisible('#result-details[open]'));
    if (tab === 'links') {
      assert.equal(await p.inputValue('#link-name'), '');
      assert.equal(await p.innerText('#custom-link-list a'), '最新日历');
    }
    const paths = f.calls.slice(before).map(call => call.path);
    assert.ok(paths.includes('/api/settings') && paths.includes('/api/status'), tab);
    assert.ok(!paths.includes('/api/markets') && !paths.includes('/api/market-meta'), tab);
  }
  assert.deepEqual(f.calls.filter(call => call.method !== 'GET'), []);
  await checked(f, result);
});

test('external links keep navigation and status usable with many entries', async t => {
  const result = { name: 'external-links-many' }; report.cases.push(result);
  const f = await fixture(t, { width: 901, colorScheme: 'light', touch: false }), p = f.page;
  f.stored.external_links.items = Array.from({ length: 12 }, (_, n) => ({ name: '市场资讯 ' + (n + 1), url: 'https://fixture.test/' + n }));
  await p.goto('https://polish.fixture.test/'); await ready(f);
  const custom = p.locator('#custom-nav-links a');
  assert.equal(await custom.count(), 12);
  const menu = p.locator('#navigation-slot');
  for (const width of [901, 320]) {
    await p.setViewportSize({ width, height: 600 });
    await openMenu(p);
    assert.ok(await p.isVisible('#refresh-status'));
    assert.ok(await custom.first().evaluate(a => a.clientWidth >= 60));
    assert.ok(await menu.evaluate(el => el.scrollHeight > el.clientHeight && el.scrollWidth <= el.clientWidth));
    await custom.last().focus();
    await custom.last().scrollIntoViewIfNeeded();
    assert.ok(await menu.evaluate(el => el.scrollTop > 0), 'long menus must scroll vertically');
    await shot(f, result, width === 320 ? 'phone' : 'narrow');
    await p.click('#menu-toggle');
    await openMenu(p);
    assert.ok(await menu.evaluate(el => {
      const current = el.querySelector('[aria-current="page"]').getBoundingClientRect();
      const slot = el.getBoundingClientRect();
      return current.top >= slot.top && current.bottom <= slot.bottom;
    }), 'reopening must reveal the active section');
    await p.click('#add-nav-link');
    assert.ok(await p.isVisible('#links-panel'));
    assert.equal(await p.getAttribute('#menu-toggle', 'aria-expanded'), 'false');
  }
  await checked(f, result);
});

test('external links can be added and renamed on desktop, reopened and removed on mobile', async t => {
  const result = { name: 'external-links' }; report.cases.push(result);
  const f = await fixture(t, { width: 1280, colorScheme: 'light', touch: false }), p = f.page;
  const news = { name: '方程式新闻', url: 'https://eqn.news/' };
  const first = { name: '行情日历', url: 'https://calendar.fixture.test/markets' };
  const revised = { name: '美股财报与交易所休市日历及重要经济数据发布时间', url: 'https://notes.fixture.test/markets?scope=us&view=week#calendar' };
  const links = p.locator('.section-nav a');
  async function checkLinks(...items) {
    const entries = await links.evaluateAll(nodes => nodes.map(a => ({
      name: a.textContent.trim(), url: a.href, rel: a.rel, target: a.target
    })));
    assert.deepEqual(entries, [news, ...items].map(item => ({ ...item, rel: 'external noreferrer', target: '' })));
    assert.deepEqual(f.stored.external_links.items, items);
  }
  async function openEditor() {
    await openMenu(p);
    await p.click('#add-nav-link');
    await p.locator('#links-panel').waitFor();
    assert.equal(await p.getAttribute('#tab-links', 'aria-current'), 'page');
  }
  async function save(item) {
    await p.fill('#link-name', item.name);
    await p.fill('#link-url', item.url);
    await p.click('#save-link');
    await links.filter({ hasText: item.name }).waitFor({ state: 'attached' });
    await checkLinks(item);
  }
  await p.goto('https://polish.fixture.test/'); await ready(f);
  await checkLinks();
  await openEditor();
  await save(first);
  await p.click('#custom-link-list [data-edit-link]');
  assert.equal(await p.inputValue('#link-name'), first.name);
  assert.equal(await p.inputValue('#link-url'), first.url);
  await save(revised);
  await shot(f, result, 'desktop');
  await p.reload(); await ready(f);
  await checkLinks(revised);
  await p.setViewportSize({ width: 320, height: 800 });
  await openMenu(p);
  const custom = links.filter({ hasText: revised.name });
  await custom.waitFor();
  const addLink = p.locator('#add-nav-link');
  const addBox = await addLink.boundingBox(), lastBox = await custom.boundingBox();
  assert.ok(addBox.y >= lastBox.y + lastBox.height && addBox.height >= 44);
  assert.ok(addBox.width < lastBox.width && Math.abs(addBox.x + addBox.width - lastBox.x - lastBox.width) < 1);
  const fontSize = el => parseFloat(getComputedStyle(el).fontSize);
  assert.ok(await addLink.evaluate(fontSize) < await custom.evaluate(fontSize));
  await shot(f, result, 'phone-menu');
  await p.route('https://notes.fixture.test/**', route => route.fulfill({ contentType: 'text/html', body: '<title>Fixture</title>' }));
  await custom.click();
  await p.waitForURL(revised.url);
  assert.equal(f.context.pages().length, 1);
  await p.goto('https://polish.fixture.test/'); await ready(f);
  await openEditor();
  await shot(f, result, 'phone-editor');
  const remove = p.locator('#custom-link-list [data-delete-link]');
  await remove.click();
  await checkLinks(revised);
  f.confirm = true;
  await remove.click();
  await remove.waitFor({ state: 'detached' });
  await checkLinks();
  assert.deepEqual(f.calls.filter(c => c.method !== 'GET').map(c => c.path), Array(3).fill('/api/external-links'));
  assert.deepEqual(f.stored, { ...initial(), external_links: f.stored.external_links });
  await checked(f, result);
});

test('market controls and live quotes fit the first viewport on desktop and phone', async t => {
  const result = { name: 'market-first-viewport' }; report.cases.push(result);
  const f = await fixture(t, { width: 1280, colorScheme: 'light', touch: false }), p = f.page;
  await p.setViewportSize({ width: 1280, height: 750 });
  await p.goto('https://polish.fixture.test/'); await ready(f);
  await p.click('[data-scope="watch"]');
  const quote = p.locator('#watch-table [data-symbol="BTCUSDT"] .quote-price');
  const markets = p.locator('#market-switch [data-market-switch]');
  assert.equal(await markets.count(), 2);
  for (const viewport of [{ width: 1280, height: 750 }, { width: 390, height: 844 }]) {
    await p.setViewportSize(viewport);
    await geometry(p);
    await checkLogo(p);
    assert.equal(await quote.innerText(), '123.45');
    for (const control of [markets.nth(0), markets.nth(1), quote]) {
      assert.ok(await control.isVisible());
      assert.ok(await control.evaluate(el => {
        const r = el.getBoundingClientRect();
        return r.left >= 0 && r.top >= 0 && r.right <= innerWidth && r.bottom <= innerHeight &&
          el.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
      }), 'the first price and both market switches must be visible without scrolling or overlays');
    }
    await p.locator('[data-market-switch="alpaca"]').press('Enter');
    assert.ok(await p.locator('#watch-table [data-symbol="AAPL"]').isVisible());
    await p.locator('[data-market-switch="binance"]').press('Enter');
    await p.click('[data-scope="watch"]');
    assert.equal(await quote.innerText(), '123.45');
  }
  await checked(f, result);
});

test('watch and alerted coins share the market grid while retaining their monitored prices and windows', async t => {
  const result = { name: 'watch-coins' }; report.cases.push(result);
  const f = await fixture(t, { width: 1280, colorScheme: 'light', touch: false }), p = f.page;
  await p.goto('https://polish.fixture.test/'); await ready(f);
  const table = p.locator('.coin-table:visible');
  const layout = () => table.evaluate(el => {
    const row = el.tBodies[0].rows[0];
    return {
      columns: [...el.tHead.rows[0].cells].filter(c => c.offsetWidth).map(c => c.dataset.col),
      height: row.offsetHeight, font: getComputedStyle(row).font,
      title: getComputedStyle(row.querySelector('.coin-title strong')).font,
      icon: row.querySelector('.coin-title use').getAttribute('href'),
      buttons: [...row.querySelectorAll('.row-icon')].map(b => b.getAttribute('aria-pressed'))
    };
  });
  await table.locator('[data-col="trend"] svg').first().waitFor();
  const expected = await layout();
  assert.equal(expected.columns.length, 11);
  for (const scope of ['watch', 'alerts']) {
    await p.click(`[data-scope="${scope}"]`);
    await table.locator('[data-col="trend"] svg').first().waitFor();
    assert.deepEqual(await layout(), expected);
    const btc = table.locator('[data-symbol="BTCUSDT"]');
    assert.equal(await btc.locator('.quote-price').innerText(), '123.45');
    assert.equal(await btc.locator('.coin-name').innerText(), 'Bitcoin');
    assert.equal(await btc.locator('[data-col="hour"]').innerText(), '▼20.00%');
    assert.equal(await btc.locator('[data-col="change"]').innerText(), '▲2.50%');
    assert.equal(await btc.locator('[data-col="week"]').innerText(), '▲20.00%');
    assert.equal(await btc.locator('.row-status').isVisible(), false);
    assert.equal(await table.locator('tbody tr').count(), scope === 'watch' ? 2 : 1);
    await shot(f, result, scope);
    await p.click('#watch-view');
    assert.equal(await btc.locator('[data-col="hour"]').isVisible(), false);
    assert.equal(await btc.locator('[data-column="change"]').innerText(), '—');
    assert.ok(await btc.locator('.row-status').isVisible());
    await p.click('#watch-view');
    assert.deepEqual(await layout(), expected);
  }
  await p.click('[data-scope="watch"]');
  await p.fill('#watch-search', 'Ethereum');
  assert.deepEqual(await table.locator('.coin-title strong').allTextContents(), ['ETH']);
  await p.fill('#watch-search', '');
  await p.setViewportSize({ width: 390, height: 800 });
  await shot(f, result, 'phone');
  const mobile = await layout();
  await p.click('[data-scope="all"]');
  assert.deepEqual(mobile, await layout());
  assert.ok(f.calls.every(call => call.method === 'GET'));
  await checked(f, result);
});

for (const source of ['binance_stocks', 'binance_futures']) test(`equity watch and alert grids on desktop and phone: ${source}`, async t => {
  const stocks = source === 'binance_stocks';
  const result = { name: 'watch-' + source }; report.cases.push(result);
  const f = await fixture(t, { width: 1280, colorScheme: 'light', touch: false }), p = f.page;
  f.stored.equity_source = source;
  f.stored.markets.alpaca.symbols = ['AAPL', 'QQQ'];
  f.stored.alerts.push({ market: 'alpaca', symbol: 'AAPL', strategies: [strategy(0)] });
  f.status = () => {
    const now = Date.now();
    const live = { market: 'alpaca', symbol: 'AAPL', price: 101, quote_time: new Date(now).toISOString(), status: 'watching',
      ...(stocks ? { feed: 'binance-stock-midpoint', bid: 100.99, ask: 101.01, phase: 'O', trading_status: 'TRADING_RESUMED' } : { feed: 'binance-equity-perp-last' }) };
    const retained = { ...live, symbol: 'QQQ', quote_time: new Date(now - 3600000).toISOString(),
      ...(stocks ? { status: 'market_closed', phase: 'C' } : { status: 'stale' }) };
    return { ...status(), watch_quotes: [live, retained],
      last_results: [{ ...live, status: 'observed', window: '1h', anchor_price: 100, change_percent: 1 }] };
  };
  await p.goto('https://polish.fixture.test/'); await ready(f);
  await p.click('[data-market-switch="alpaca"]');
  const table = p.locator('#watch-table.coin-table');
  const apple = table.locator('[data-symbol="AAPL"]');
  const quote = apple.locator('.quote-price');
  const stockColumns = ['bid', 'ask', 'spread', 'phase'];
  for (const width of [1280, 390]) {
    await p.setViewportSize({ width, height: 800 });
    for (const scope of ['watch', 'alerts']) {
      await p.click(`[data-scope="${scope}"]`);
      const cols = await table.locator('thead th:visible').evaluateAll(cells => cells.map(cell => cell.dataset.col));
      assert.deepEqual(cols.slice(0, 3), ['rank', 'asset', 'price']);
      assert.deepEqual(cols.filter(col => stockColumns.includes(col)), stocks ? stockColumns : []);
      assert.deepEqual(cols.slice(3, 7), ['hour', 'day', 'week', 'trend']);
      await apple.locator('[data-col="trend"] svg path').waitFor({ state: 'attached' });
      for (const [key, value] of [['hour', '▲1.00%'], ['day', '▼0.98%'], ['week', '▲3.06%']]) {
        assert.equal(await apple.locator(`[data-col="${key}"]`).innerText(), value);
      }
      assert.equal(await table.locator('thead [data-col="day"]').innerText(), stocks ? '1日' : '24h');
      assert.equal(await table.locator('thead [data-col="trend"]').innerText(), stocks ? '5 日走势' : '7 日走势');
      assert.ok(cols.includes('state') && cols.at(-1) === 'actions');
      assert.match(await table.locator('thead [data-col="time"]').innerText(), stocks ? /报价/ : /成交/);
      assert.deepEqual(await table.locator('.coin-title strong').allTextContents(), scope === 'watch' ? ['AAPL', 'QQQ'] : ['AAPL']);
      assert.equal(await apple.evaluate(row => row.offsetHeight), 50);
      assert.equal(await apple.locator('.row-icon.star[data-remove-symbol]').getAttribute('aria-pressed'), 'true');
      assert.equal(await apple.locator('.row-icon.bell[data-alert-symbol]').getAttribute('aria-pressed'), 'true');
      assert.match(await quote.innerText(), /101/);
      const visible = await quote.evaluate(el => {
        const r = el.getBoundingClientRect();
        const hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
        return r.width > 0 && r.left >= 0 && r.right <= innerWidth && r.top >= 0 && r.bottom <= innerHeight && el.contains(hit)
          ? true : { connected: el.isConnected, rect: [r.x, r.y, r.width, r.height], hit: hit?.tagName };
      });
      assert.equal(visible, true, `equity price is fully visible without scrolling · ${width} ${scope}`);
      if (scope === 'watch') {
        const warning = await table.locator('[data-symbol="QQQ"] [data-col="state"]').innerText();
        assert.match(warning, stocks ? /休市/ : /过期|失效|历史|仅参考|非实时/);
        assert.doesNotMatch(warning, /正常|正在观察/);
      }
      await shot(f, result, scope + '-' + width);
      const before = f.calls.length;
      await p.reload(); await ready(f);
      assert.equal(await p.locator('[data-market-switch="alpaca"]').getAttribute('aria-pressed'), 'true');
      assert.equal(await p.locator(`[data-scope="${scope}"]`).getAttribute('aria-pressed'), 'true');
      await apple.locator('[data-col="trend"] svg').waitFor();
      assert.ok(!f.calls.slice(before).some(req => req.path === '/api/markets'));
    }
    await p.click('#watch-view');
    assert.ok(await apple.locator('.row-status').isVisible());
    assert.match(await apple.locator('[data-column="change"]').innerText(), /1(?:\.0+)?%/);
    await apple.locator('.quote-details summary').click();
    assert.match(await apple.locator('.quote-details').innerText(), stocks ? /买卖报价中间价/ : /永续实际成交/);
    await shot(f, result, 'details-' + width);
    await apple.locator('.quote-details summary').click();
    await p.click('#watch-view');
  }
  if (stocks) {
    f.status = () => ({ ...status(), watch_quotes: [{ market: 'alpaca', symbol: 'QQQ', status: 'unavailable' }] });
    await p.click('[data-scope="watch"]');
    await p.reload(); await ready(f);
    const qqq = table.locator('[data-symbol="QQQ"]');
    await qqq.locator('[data-col="trend"] svg').waitFor();
    assert.equal(await qqq.locator('.quote-price').innerText(), '98');
    assert.match(await qqq.locator('.quote-reference').innerText(), /12-15.*仅参考/);
    assert.equal(await qqq.locator('[data-col="bid"]').innerText(), '—');
    assert.equal(await qqq.locator('[data-col="day"]').innerText(), '▼2.00%');
    assert.equal(await qqq.locator('[data-col="time"] time').getAttribute('datetime'), '2026-12-15T00:36:00Z');
    await shot(f, result, 'unavailable-phone');
    await p.setViewportSize({ width: 1280, height: 800 });
    await shot(f, result, 'unavailable-desktop');
    f.stored.markets.alpaca.symbols = ['MSFT', 'SPY'];
    await p.reload(); await ready(f);
    const partial = table.locator('[data-symbol="MSFT"]');
    await partial.locator('[data-col="trend"] svg').waitFor();
    assert.equal(await partial.locator('[data-col="day"]').innerText(), '▲2.50%');
    for (const key of ['hour', 'week']) assert.equal(await partial.locator(`[data-col="${key}"]`).innerText(), '—');
    assert.match(await partial.locator('[data-col="trend"]').getAttribute('title'), /1 个有报价交易日/);
    for (const key of ['price', 'hour', 'day', 'week', 'trend']) {
      assert.equal(await table.locator(`[data-symbol="SPY"] [data-col="${key}"]`).innerText(), '—');
    }
  }
  assert.ok(f.calls.every(call => call.method === 'GET'));
  await checked(f, result);
});

test('a dated Friday close replaces a retained stock quote without changing alert readings', async t => {
  const result = { name: 'stock-close' }; report.cases.push(result);
  const f = await fixture(t, { width: 1280, colorScheme: 'light', touch: false }), p = f.page;
  f.stored.markets.alpaca.symbols = ['QQQ', 'SPY', 'AAPL'];
  f.stored.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: [strategy(0)] }];
  const common = { source: 'binance_stocks', updated_at: '2026-12-18T05:00:00Z' };
  f.stockPrices = symbol => symbol === 'QQQ'
    ? { ...common, symbol, basis: 'close', venue: 'StockAnalysis', trade_date: '2026-12-18', prices: [640.57, 635, 633, 639, 667.39, 677.90], days: 5, day_base: 667.39, week_base: 640.57, next_week_base: 635 }
    : symbol === 'SPY' ? { ...common, symbol, basis: 'midpoint', stale: true, prices: [99.37], venue: 'Binance' }
    : { ...common, symbol, basis: 'delayed', prices: [89, 90], days: 1, venue: '东方财富', trade_date: '2026-12-18' };
  const retained = { market: 'alpaca', symbol: 'QQQ', feed: 'binance-stock-midpoint', status: 'market_closed',
    quote_time: '2026-12-15T00:36:00Z', price: 635.95, bid: 635.90, ask: 636, phase: 'C' };
  let live = false;
  f.status = () => ({ ...status(), watch_quotes: [live ?
    { ...retained, price: 680, bid: 679.99, ask: 680.01, phase: 'O', status: 'watching', quote_time: new Date().toISOString() } : retained] });
  await p.goto('https://polish.fixture.test/'); await ready(f);
  await p.click('[data-market-switch="alpaca"]');
  const row = p.locator('#watch-table tr[data-symbol="QQQ"]');
  const col = name => row.locator(`[data-col="${name}"]`);
  for (const scope of ['watch', 'alerts']) {
    await p.click(`[data-scope="${scope}"]`);
    await col('trend').locator('svg').waitFor();
    assert.equal(await col('price').locator('.quote-price').innerText(), '677.90');
    assert.match(await col('price').innerText(), /12-18.*收盘/);
    assert.match(await col('price').getAttribute('title'), /StockAnalysis/);
    assert.equal(await col('hour').innerText(), '—');
    assert.equal(await col('day').innerText(), '▲1.57%');
    assert.equal(await col('week').innerText(), '▲5.83%');
    assert.equal(await col('time').innerText(), '12-18 美东');
    assert.equal(await col('bid').innerText(), '—');
    if (scope === 'watch') {
      await p.locator('#watch-table tr[data-symbol="SPY"] .quote-reference').waitFor();
      assert.match(await p.locator('#watch-table tr[data-symbol="SPY"] .quote-reference').innerText(), /过期/);
      assert.match(await p.locator('#watch-table tr[data-symbol="AAPL"] .quote-reference').innerText(), /延迟/);
      await shot(f, result, scope);
      await p.setViewportSize({ width: 390, height: 800 });
    } else await shot(f, result, scope);
  }
  await p.click('#watch-view');
  assert.match(await col('price').innerText(), /635.95/);
  await p.click('[data-scope="watch"]');
  const missing = p.locator('#watch-table tr[data-symbol="SPY"]');
  assert.equal(await missing.locator('.quote-price').innerText(), '—', 'historical prices never fill the monitoring view');
  await p.click('[data-scope="alerts"]');
  assert.equal(await row.locator('[data-column="change"]').innerText(), '—');
  await p.click('#watch-view');
  live = true;
  await p.click('#refresh-status'); await ready(f);
  await row.locator('.quote-price').filter({ hasText: '680' }).waitFor();
  assert.equal(await col('bid').innerText(), '679.99');
  const subsequent = new Date().toISOString().slice(0, 10) > '2026-12-18';
  assert.equal(await col('day').innerText(), subsequent ? '▲0.31%' : '▲1.89%');
  assert.ok(f.calls.every(call => call.method === 'GET'));
  await checked(f, result);
});

test('market board computes live columns and supports sorting, filtering, alerts and favorites', async t => {
  const result = { name: 'market-board' }; report.cases.push(result);
  const f = await fixture(t, { width: 1280, colorScheme: 'light', touch: false }), p = f.page;
  await p.goto('https://polish.fixture.test/'); await ready(f);
  const rows = p.locator('#market-table tbody tr');
  const order = () => rows.locator('.coin-title strong').allTextContents();
  const btc = rows.filter({ has: p.locator('[data-favorite="BTCUSDT"]') });
  const cell = col => btc.locator(`[data-col="${col}"]`);
  await cell('trend').locator('svg path').waitFor();
  await cell('supply').locator('progress').waitFor();
  assert.deepEqual(await order(), ['BTC', 'ETH', 'SOL']);
  assert.equal(await cell('price').textContent(), '120');
  assert.equal(await cell('hour').textContent(), '▼20.00%');
  assert.equal(await cell('change').textContent(), '▲2.50%');
  assert.equal(await cell('week').textContent(), '▲20.00%');
  assert.equal(await cell('cap').textContent(), '$120M');
  assert.equal(await cell('volume').textContent(), '$3.2M');
  assert.equal(await cell('supply').locator('progress').evaluate(el => el.position), 1 / 21);
  assert.equal(await btc.locator('[data-set-alert]').getAttribute('aria-pressed'), 'true');
  await shot(f, result, 'desktop');

  const price = p.locator('#market-table thead [data-col="price"]');
  await price.locator('button').click();
  assert.equal(await price.getAttribute('aria-sort'), 'descending');
  assert.deepEqual(await order(), ['ETH', 'BTC', 'SOL']);
  await price.locator('button').click();
  assert.deepEqual(await order(), ['SOL', 'BTC', 'ETH']);
  await p.fill('#watch-search', 'solana');
  assert.deepEqual(await order(), ['SOL']);
  await p.fill('#watch-search', 'sol/usdt');
  assert.deepEqual(await order(), ['SOL']);
  assert.equal(await rows.locator('[data-col="cap"]').textContent(), '—');
  assert.equal(await rows.locator('[data-col="week"]').textContent(), '—');

  await p.setViewportSize({ width: 390, height: 844 });
  await shot(f, result, 'phone');
  const scroll = p.locator('#board .board-scroll');
  assert.ok(await scroll.evaluate(el => {
    el.scrollLeft = el.scrollWidth;
    return ['auto', 'scroll'].includes(getComputedStyle(el).overflowX) && el.scrollLeft > 0;
  }), 'wide data columns scroll inside the board');
  const star = p.locator('[data-favorite="SOLUSDT"]');
  assert.equal(await star.getAttribute('aria-pressed'), 'false');
  await p.locator('[data-set-alert="SOLUSDT"]').click();
  await p.locator('#alert-dialog').waitFor();
  assert.match(await p.locator('#alert-dialog-title').textContent(), /SOL\s*\/?\s*USDT/);
  assert.match(await p.locator('#alert-scope').textContent(), /加入自选/);
  await p.locator('#close-alert-dialog').click();
  assert.ok(f.calls.every(call => call.method === 'GET'));
  await star.click();
  await p.locator('[data-favorite="SOLUSDT"][aria-pressed="true"]:enabled').waitFor();
  assert.deepEqual(f.watchWrite, { revision: 'polish-fixture', market: 'binance', symbols: ['BTCUSDT', 'ETHUSDT', 'SOLUSDT'] });
  assert.deepEqual(f.calls.filter(call => call.method !== 'GET'), [{ path: '/api/watchlist', method: 'POST' }]);
  await p.locator('[data-scope="watch"]').click();
  assert.ok(await p.locator('#watch-table [data-symbol="SOLUSDT"]').isVisible());
  await checked(f, result);
});

test('add a channel inline and save the first alert and template together', async t => {
  const result = { name: 'market-first-alert' }; report.cases.push(result);
  const f = await fixture(t, { width: 1280, colorScheme: 'light', touch: false }), p = f.page;
  Object.assign(f.stored, { webhooks: [], alerts: [], templates: [] });
  for (const market of Object.values(f.stored.markets)) market.symbols = [];
  await p.goto('https://polish.fixture.test/'); await ready(f);
  const bell = p.locator('[data-set-alert="BTCUSDT"]');
  await bell.click();
  await p.click('#close-alert-dialog');
  assert.equal(await p.locator('.save-bar').isVisible(), false, 'untouched example does not create a draft');
  await bell.click();
  const drawer = p.locator('#alert-dialog .modal-panel');
  await drawer.evaluate(el => Promise.all(el.getAnimations().map(a => a.finished)));
  const panel = await drawer.boundingBox();
  assert.equal(panel.x + panel.width, p.viewportSize().width);
  assert.equal(panel.height, p.viewportSize().height);
  assert.ok(panel.x > 0, 'desktop drawer must keep the market in view');
  await p.click('#alert-dialog [data-quick="short"]');
  await p.click('#alert-conditions [data-window-preset="15m"]');
  await p.click('#alert-conditions [data-direction="up"]');
  await p.fill('#alert-conditions [data-field="threshold_percent"]', '3.5');
  await p.click('#choose-connection');
  await p.locator('#inline-channel').waitFor();
  assert.ok(await p.locator('#alert-dialog').isVisible());
  assert.equal(await p.locator('#tab-monitor').getAttribute('aria-current'), 'page');
  await p.fill('#inline-channel [data-endpoint-field="name"]', '测试通知');
  await p.fill('#inline-channel [data-endpoint-field="url"]', 'https://example.invalid/test');
  await p.click('#save-inline-channel');
  await p.locator('#inline-channel').waitFor({ state: 'hidden' });
  assert.equal(await p.inputValue('#alert-conditions [data-field="webhook_id"]'), f.stored.webhooks[0].id);
  await p.check('#save-as-template');
  await p.fill('#alert-template-name', '首次提醒');
  await shot(f, result, 'save-template');
  await p.click('#save-symbol-alerts');
  await p.locator('#alert-dialog').waitFor({ state: 'hidden' });
  assert.equal(f.alertWrite.add_to_watchlist, true);
  assert.equal(f.alertWrite.strategies[0].window, '15m');
  assert.equal(f.alertWrite.strategies[0].direction, 'up');
  assert.equal(f.alertWrite.strategies[0].threshold_percent, 3.5);
  assert.equal(f.alertWrite.strategies[0].webhook_id, f.stored.webhooks[0].id);
  assert.equal(f.stored.templates[0].name, '首次提醒');
  assert.equal(f.stored.templates[0].strategies[0].threshold_percent, 3.5);
  assert.equal(await bell.getAttribute('aria-pressed'), 'true');
  await p.click('[data-scope="alerts"]');
  await p.locator('#watch-table [data-symbol="BTCUSDT"]').waitFor();
  await navigate(p, 'connections');
  assert.equal(await p.locator('.endpoint-alert-count').textContent(), '1 条警报');
  assert.equal(await p.locator('#endpoint-list .endpoint-card-editor').isVisible(), false);
  await p.click('.endpoint-card summary.endpoint-more');
  assert.equal(await p.locator('[data-edit-endpoint]').getAttribute('aria-expanded'), 'false');
  assert.ok(await p.locator('[data-test-endpoint]').isVisible());
  assert.deepEqual(f.calls.filter(c => c.method !== 'GET').map(c => c.path), ['/api/webhooks', '/api/symbol-alerts']);
  await navigate(p, 'strategies');
  await p.click('[data-edit-template]');
  await p.fill('#template-name-input', '短线提醒');
  const threshold = p.locator('#template-conditions [data-field="threshold_percent"]');
  if (!await threshold.isVisible()) await p.click('#template-conditions [data-action="toggle-edit"]');
  await threshold.fill('8');
  await p.click('#confirm-template-btn');
  await p.locator('#template-dialog').waitFor({ state: 'hidden' });
  assert.equal(f.stored.templates[0].name, '短线提醒');
  assert.equal(f.stored.templates[0].strategies[0].threshold_percent, 8);
  assert.equal(f.stored.alerts[0].strategies[0].threshold_percent, 3.5);
  assert.deepEqual(f.calls.filter(c => c.method !== 'GET').map(c => c.path), ['/api/webhooks', '/api/symbol-alerts', '/api/alert-templates']);
  await checked(f, result);
});

test('phone alert center pauses, copies and replaces only selected rules in a single save', async t => {
  const result = { name: 'alert-center' }; report.cases.push(result);
  const f = await fixture(t, { width: 390, colorScheme: 'light', touch: true }), p = f.page;
  f.stored.alerts[0].strategies = [strategy(3), strategy(4)];
  f.stored.webhooks.push({ ...f.stored.webhooks[0], id: 'second', name: '备用通知' });
  f.stored.default_webhook_id = '';
  await p.goto('https://polish.fixture.test/'); await ready(f);
  await navigate(p, 'runtime', 'touch');
  await p.selectOption('#default-channel', 'second');
  await p.tap('#save-button');
  await p.locator('.save-bar').waitFor({ state: 'hidden' });
  assert.equal(f.stored.default_webhook_id, 'second');
  await navigate(p, 'monitor', 'touch');
  await p.tap('[data-set-alert="ETHUSDT"]');
  assert.equal(await p.inputValue('#alert-conditions [data-field="webhook_id"]'), 'second');
  await p.tap('#close-alert-dialog');
  await navigate(p, 'alerts', 'touch');
  const rows = p.locator('#alerts-list tr[data-symbol]');
  const btc = p.locator('#alerts-list tr[data-symbol="BTCUSDT"][data-strategy-id="condition_3"]');
  const toggle = btc.locator('[data-alert-toggle]');
  const rules = symbol => f.stored.alerts.find(item => item.symbol === symbol)?.strategies || [];
  assert.equal(await rows.count(), 2);
  await toggle.tap();
  await p.locator('#alerts-list [data-alert-toggle][aria-pressed="false"]').waitFor();
  assert.equal(rules('BTCUSDT')[0].paused, true);
  assert.ok(!rules('BTCUSDT')[1].paused);
  await shot(f, result, 'paused');
  await toggle.tap();
  await p.locator('#alerts-list [data-alert-toggle][aria-pressed="false"]').waitFor({ state: 'detached' });
  assert.ok(!rules('BTCUSDT')[0].paused);
  await btc.locator('[data-alert-menu]').tap();
  await p.tap('#alerts-menu [data-alert-action="copy"]');
  await p.fill('#alerts-copy-symbol', 'SOLUSDT');
  await p.tap('#alerts-copy-confirm');
  const sol = p.locator('#alerts-list tr[data-symbol="SOLUSDT"]');
  await sol.waitFor();
  assert.equal(rules('SOLUSDT')[0].threshold_percent, 5);
  assert.equal(rules('SOLUSDT')[0].webhook_id, 'default');
  assert.ok(f.stored.markets.binance.symbols.includes('SOLUSDT'));
  await btc.locator('[data-alert-select]').check();
  await sol.locator('[data-alert-select]').check();
  await p.selectOption('#alerts-template', 'template_1');
  await shot(f, result, 'batch');
  const writes = () => f.calls.filter(c => c.path === '/api/alert-batch' && c.method === 'POST').length;
  assert.equal(writes(), 3);
  await p.tap('#alerts-apply');
  assert.equal(writes(), 3, 'dismissing the confirmation must not write');
  f.confirm = true;
  await p.tap('#alerts-apply');
  await rows.nth(4).waitFor();
  assert.equal(writes(), 4);
  assert.equal(f.batchWrite.alerts.length, 2);
  assert.deepEqual(rules('SOLUSDT').map(s => s.threshold_percent), [2, 3]);
  assert.deepEqual(rules('BTCUSDT').map(s => s.threshold_percent).sort(), [2, 3, 6]);
  await p.check('#alerts-select-all');
  await p.tap('#alerts-delete');
  await rows.first().waitFor({ state: 'detached' });
  assert.equal(writes(), 5);
  assert.deepEqual(f.stored.alerts, []);
  assert.deepEqual(f.stored.markets.binance.symbols, ['BTCUSDT', 'ETHUSDT', 'SOLUSDT']);
  await checked(f, result);
});

for (const config of configs) test(`polish workspace ${config.width}px ${config.colorScheme} ${config.touch ? 'touch' : 'pointer'}`, async t => {
  const result = { name: `workspace-${config.width}-${config.colorScheme}` }; report.cases.push(result);
  const f = await fixture(t, config), p = f.page;
  await p.goto('https://polish.fixture.test/'); await ready(f);
  assert.equal((await geometry(p)).scheme, 'light');
  await checkLogo(p);
  await shot(f, result, 'monitor');
  const action = config.touch ? 'touch' : 'click';
  const selected = p.locator('[data-market-switch][aria-pressed="true"]');
  const inactive = p.locator('[data-market-switch][aria-pressed="false"]');
  const activeColor = (await style(selected)).background;
  const idleColor = (await style(inactive)).background;
  assert.notEqual(activeColor, idleColor, 'market selection must have a distinct background');
  for (const name of ['alpaca', 'binance']) {
    const market = p.locator(`[data-market-switch="${name}"]`);
    assert.equal(await market.getAttribute('aria-pressed'), 'false');
    if (config.touch) await market.tap(); else await market.click();
    assert.equal(await market.getAttribute('aria-pressed'), 'true');
    assert.equal(await selected.count(), 1);
    await p.mouse.move(0, 0);
    await p.waitForFunction(([active, idle]) => {
      const color = pressed => getComputedStyle(document.querySelector(`[data-market-switch][aria-pressed="${pressed}"]`)).backgroundColor;
      return color(true) === active && color(false) === idle;
    }, [activeColor, idleColor]);
  }
  await p.click('[data-scope="watch"]');
  await p.locator('[data-alert-symbol="BTCUSDT"]').click();
  await p.locator('#alert-dialog:not([hidden])').waitFor();
  const body = p.locator('#alert-dialog .modal-body');
  assert.equal(await body.evaluate(el => getComputedStyle(el).overscrollBehaviorY), 'contain');
  const footer = p.locator('#alert-dialog .modal-footer');
  assert.ok(await footer.isVisible());
  assert.ok(await body.evaluate(el => el.scrollHeight > el.clientHeight), 'Fixture must exercise an actually scrollable dialog');
  const position = await p.evaluate(() => scrollY);
  await body.hover(); await p.mouse.wheel(0, 1600); await p.waitForTimeout(80);
  assert.equal(await p.evaluate(() => scrollY), position, 'Dialog scrolling must not move the workspace');
  await shot(f, result, 'alert-dialog');
  if (config.width === 320 || config.width === 390) {
    const card = p.locator('#alert-conditions .strategy-card').first();
    assert.ok(await card.locator('.strategy-editor').isVisible(), 'first condition opens ready to edit');
    await card.locator('[data-action="toggle-edit"]').click();
    assert.equal(await card.locator('.strategy-editor').isVisible(), false);
    await card.locator('[data-action="toggle-edit"]').click();
    await card.locator('.strategy-advanced > summary').click();
    await card.locator('.strategy-advanced .field-grid').evaluate(el => el.scrollIntoView({ block: 'center' }));
    const header = await p.locator('#alert-dialog .modal-header').boundingBox();
    const bottom = await footer.boundingBox();
    assert.ok(header.y >= 0 && bottom.y + bottom.height <= p.viewportSize().height,
      'Advanced settings must scroll inside the fixed dialog header and footer');
  }
  await p.locator('#close-alert-dialog').click(); await p.locator('#alert-dialog').waitFor({ state: 'hidden' });
  await navigate(p, 'strategies', action);
  const card = p.locator('.template-card').first();
  // The opener can sit directly beneath the first row after the drawer slides in.
  await p.mouse.move(0, 0);
  await p.locator('#strategies-panel .modal-panel').evaluate(el => Promise.all(el.getAnimations().map(a => a.finished)));
  const resting = await style(card);
  if (config.touch) {
    await card.locator('.template-card-title').tap();
    assert.equal((await style(card)).borderColor, resting.borderColor, 'Touch must not latch hover border');
  } else {
    await card.hover();
    await p.waitForFunction(color => getComputedStyle(document.querySelector('.template-card')).borderTopColor !== color, resting.borderColor);
  }
  await p.locator('#add-template-button').click(); await p.locator('#template-dialog:not([hidden])').waitFor();
  assert.equal(await p.locator('#template-dialog .modal-body').evaluate(el => getComputedStyle(el).overscrollBehaviorY), 'contain');
  await shot(f, result, 'template-dialog');
  await p.locator('#close-template-dialog').click();
  await navigate(p, 'connections', action); await shot(f, result, 'connections');
  await navigate(p, 'runtime', action);
  assert.equal(await p.locator('#runtime-section').isVisible(), true);
  await shot(f, result, 'runtime');
  await navigate(p, 'monitor', action);
  f.offline = true;
  await p.locator('#refresh-status').click(); await p.waitForFunction(() => document.querySelector('#connection-badge').textContent.includes('读取失败'));
  await shot(f, result, 'status-error');
  f.offline = false; await p.locator('#refresh-status').click(); await ready(f);
  await p.emulateMedia({ forcedColors: 'active' });
  await p.locator('[data-alert-symbol="BTCUSDT"]').click();
  const forced = await style(p.locator('#alert-dialog .modal-panel'));
  assert.equal(forced.borderStyle, 'solid'); assert.ok(parseFloat(forced.borderWidth) >= 1);
  assert.equal(forced.shadow, 'none');
  assert.ok(!['transparent', 'rgba(0, 0, 0, 0)'].includes(forced.borderColor));
  await shot(f, result, 'forced-colors');
  result.forcedColors = forced;
  await checked(f, result);
});

for (const config of configs) test(`polish account pages ${config.width}px ${config.colorScheme}`, async t => {
  const result = { name: `accounts-${config.width}-${config.colorScheme}` }; report.cases.push(result);
  const f = await fixture(t, config, 'login'), p = f.page;
  const session = gate(f, 'sessionGate');
  await p.goto('https://polish.fixture.test/');
  await p.locator('#login-fields:disabled').waitFor(); await shot(f, result, 'login-loading');
  session.resolve(); await p.locator('#login-fields:not(:disabled)').waitFor();
  await checkLogo(p);
  assert.equal((await geometry(p)).scheme, 'light');
  const login = p.locator('#login-button'), resting = await style(login);
  if (config.touch) { await login.tap(); assert.equal((await style(login)).background, resting.background, 'Touch must not latch primary-button hover'); }
  else {
    await login.hover();
    await p.waitForFunction(background => getComputedStyle(document.querySelector('#login-button')).backgroundColor !== background, resting.background);
    assert.notEqual((await style(login)).background, resting.background);
    await p.mouse.down(); result.pressed = await login.evaluate(el => el.matches(':active')); await p.mouse.up();
    assert.equal(result.pressed, true);
  }
  await p.locator('#username').fill('合成验收账户'); await p.locator('#password').fill('x');
  const holdLogin = gate(f, 'loginGate'); await login.click();
  await p.locator('#login-fields:disabled').waitFor(); assert.ok(await login.isDisabled());
  await shot(f, result, 'login-disabled'); holdLogin.resolve();
  await p.waitForFunction(() => document.querySelector('#login-message').textContent.includes('合成登录错误'));
  await shot(f, result, 'login-error');
  const s = await fixture(t, config, 'setup'), setup = s.page;
  await setup.goto('https://polish.fixture.test/');
  await setup.waitForFunction(() => document.querySelector('#setup-message').textContent.includes('一次性设置链接'));
  assert.ok(await setup.locator('#setup-submit').isDisabled()); await shot(s, result, 'setup-locked');
  await setup.goto('https://polish.fixture.test/?ready=1#setup=' + 'a'.repeat(64));
  await setup.locator('#setup-fields:not(:disabled)').waitFor();
  assert.equal(await setup.evaluate(() => location.hash), '');
  assert.equal((await geometry(setup)).scheme, 'light');
  await checkLogo(setup);
  await shot(s, result, 'setup-ready');
  const setupButton = setup.locator('#setup-submit'), setupResting = await style(setupButton);
  if (config.touch) {
    await setupButton.tap();
    assert.equal((await style(setupButton)).background, setupResting.background, 'Touch must not latch setup-button hover');
  } else {
    await setupButton.hover();
    await setup.waitForFunction(color => getComputedStyle(document.querySelector('#setup-submit')).backgroundColor !== color, setupResting.background);
    await setup.mouse.down(); result.setupPressed = await setupButton.evaluate(el => el.matches(':active')); await setup.mouse.up();
    assert.equal(result.setupPressed, true);
  }
  await setup.locator('#username').fill('合成验收账户'); await setup.locator('#password').fill('x'); await setup.locator('#password-confirm').fill('y');
  await setup.locator('#setup-submit').click();
  await setup.waitForFunction(() => document.querySelector('#setup-message').textContent.includes('两次密码一致'));
  assert.equal(s.calls.filter(call => call.path === '/api/setup' && call.method === 'POST').length, 0);
  await shot(s, result, 'setup-validation');
  await setup.locator('#password-confirm').fill('x');
  const holdSetup = gate(s, 'setupGate'); await setup.locator('#setup-submit').click();
  assert.ok(await setup.locator('#setup-submit').isDisabled()); await shot(s, result, 'setup-disabled');
  holdSetup.resolve();
  await setup.waitForFunction(() => document.querySelector('#setup-message').textContent.includes('设置未确认完成'));
  await shot(s, result, 'setup-error');
  await setup.emulateMedia({ forcedColors: 'active' });
  const forced = await style(setup.locator('main'));
  assert.equal(forced.borderStyle, 'solid'); assert.ok(parseFloat(forced.borderWidth) >= 1);
  assert.equal(forced.shadow, 'none');
  assert.ok(!['transparent', 'rgba(0, 0, 0, 0)'].includes(forced.borderColor));
  result.setupForcedColors = forced;
  await checked(f, result); await checked(s, result);
});
