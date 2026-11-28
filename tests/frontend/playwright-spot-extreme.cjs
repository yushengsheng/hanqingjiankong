'use strict';
// Real Chromium over immutable candidate asset bytes; no upstream requests or saved credentials.
const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { createHash } = require('node:crypto');
const { chromium } = require('playwright-core');

const assetDir = process.env.MW_SPOT_EXTREME_ASSETS || path.resolve(__dirname, '../../internal/webpanel/assets');
const evidence = process.env.MW_SPOT_EXTREME_EVIDENCE;
const assets = Object.fromEntries(['index.html', 'app.js', 'app.css'].map(name => [name, fs.readFileSync(path.join(assetDir, name))]));
const manifest = Object.fromEntries(Object.entries(assets).map(([name, bytes]) => [name, createHash('sha256').update(bytes).digest('hex')]));
console.log('Spot Chromium candidate SHA-256:', JSON.stringify(manifest));
if (evidence) {
  fs.mkdirSync(path.join(evidence, 'assets'), { recursive: true });
  for (const [name, bytes] of Object.entries(assets)) fs.writeFileSync(path.join(evidence, 'assets', name), bytes);
  fs.writeFileSync(path.join(evidence, 'asset-sha256.json'), JSON.stringify(manifest, null, 2) + '\n');
}

const origin = 'https://spot-extreme.fixture.test';
let browser;
before(async () => {
  browser = await chromium.launch({ executablePath: process.env.MW_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-component-update', '--no-first-run'] });
});
after(async () => { await browser?.close(); });

const stamp = '2026-11-19T16:00:00.123456789Z';
const current = { symbol: 'ETHBTC', base_asset: 'ETH', quote_asset: 'BTC', state: 'fresh', price: 0.0321, quote_time: stamp };
const prior = { symbol: 'BNBUSDC', base_asset: 'BNB', quote_asset: 'USDC', state: 'historical', price: 402.27, quote_time: '2026-11-19T11:01:02.0700-05:00' };
const long = '现货测试' + 'LONG'.repeat(12);
const unavailable = { symbol: `${long}EUR`, base_asset: long, quote_asset: 'EUR', state: 'unavailable' };
const settings = { revision: 'fixture', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s', markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: [], strategies: [] } } };
const directory = [current, prior, unavailable, ...Array.from({ length: 49 }, (_, i) => ({ ...unavailable, symbol: `SPOT${i}EUR` }))];

async function fixture(t, { width, mobile = false }) {
  const context = await browser.newContext({ serviceWorkers: 'block', viewport: { width, height: 850 }, timezoneId: 'America/Los_Angeles', isMobile: mobile, hasTouch: mobile });
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  const rejected = [], errors = [], reads = [];
  page.on('pageerror', error => errors.push(error.message));
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()); });
  t.after(async () => { await context.close(); assert.deepEqual(rejected, []); assert.deepEqual(errors, []); });
  await context.routeWebSocket('**/*', socket => { rejected.push(socket.url()); socket.close(); });
  await context.route('**/*', async route => {
    const request = route.request();
    const url = new URL(request.url());
    const json = body => route.fulfill({ json: body });
    if (url.origin === origin && request.method() === 'GET') {
      switch (url.pathname) {
        case '/': return route.fulfill({ body: assets['index.html'], contentType: 'text/html; charset=utf-8' });
        case '/assets/app.js': return route.fulfill({ body: assets['app.js'], contentType: 'application/javascript' });
        case '/assets/app.css': return route.fulfill({ body: assets['app.css'], contentType: 'text/css' });
        case '/api/session': return json({ csrf: 'synthetic-fixture' });
        case '/api/status': return json({ running: true, dry_run: true });
        case '/api/settings': return json(settings);
        case '/api/binance-stocks-catalog': return json({ revision: 'catalog', configured: false });
        case '/api/webhook/status': return json({ configured: false, dry_run: true, revision: 'fixture' });
        case '/api/stock-extreme-symbols': return json({ total: 0, items: [] });
        case '/api/spot-extreme-symbols': {
          const [q, offset, limit] = ['q', 'offset', 'limit'].map(key => url.searchParams.get(key));
          if (q !== null && /^\d+$/.test(offset) && limit === '50' && [...url.searchParams].length === 3) {
            reads.push({ q, offset: Number(offset), limit: Number(limit) });
            const matches = directory.filter(item => item.symbol.includes(q));
            return json({ total: matches.length, items: matches.slice(Number(offset), Number(offset) + Number(limit)), catalog_at: stamp, ...(q ? { catalog_error: 'upstream detail must not be rendered' } : {}) });
          }
          break;
        }
      }
    }
    rejected.push(`${request.method()} ${url.href}`);
    return route.abort();
  });
  await page.goto(origin);
  await page.waitForFunction(() => document.querySelector('#status-updated')?.textContent.startsWith('状态读取于') && !document.querySelector('#refresh-status').disabled);
  return { page, reads };
}

const dir = '#extreme-spot-directory';
const waitRows = (page, count) => page.waitForFunction(n => document.querySelector('#extreme-spot-table').tBodies[0].rows.length === n, count);
for (const [width, mobile] of [[390, true], [768, false], [1440, false]]) {
  test(`real Chromium: Spot directory at ${width}px (${mobile ? 'mobile' : 'desktop'} viewport)`, async t => {
    const { page, reads } = await fixture(t, { width, mobile });
    assert.deepEqual(reads, []);
    await page.click('#tab-extreme');
    const directory = page.locator(dir);
    await directory.waitFor({ state: 'visible' });
    await waitRows(page, 50);
    assert.match(await directory.innerText(), /全部计价币种.*USDT.*榜单/);
    const rendered = page.locator('#extreme-spot-table tbody tr');
    assert.equal(await rendered.first().innerText().then(text => text.replace(/\s+/g, ' ')), 'ETHBTC 0.0321 BTC 最新报价 2026-11-20 00:00:00.123456789 北京时间');
    assert.match(await rendered.nth(1).innerText(), /402\.27 USDC\s+历史报价/);
    assert.equal(await rendered.nth(1).locator('time').getAttribute('datetime'), prior.quote_time);
    assert.equal(await rendered.nth(2).locator('th').innerText(), unavailable.symbol);
    assert.match(await rendered.nth(2).innerText(), /— EUR\s+尚无可用报价/);
    assert.equal(await rendered.nth(2).locator('time').count(), 0);
    const geometry = await page.evaluate(() => {
      const root = document.documentElement;
      const directory = document.querySelector('#extreme-spot-directory');
      const box = directory.getBoundingClientRect();
      const inside = rect => rect.left >= box.left - 0.5 && rect.right <= box.right + 0.5;
      const sizes = [...directory.querySelectorAll('input, button')].map(el => { const rect = el.getBoundingClientRect(); return [inside(rect), rect.height]; });
      const cellsFit = [...directory.querySelectorAll('tbody tr:first-child > *, tbody tr:nth-child(3) > *, #extreme-spot-catalog time')].every(el => {
        const range = document.createRange();
        range.selectNodeContents(el);
        const cell = el.getBoundingClientRect();
        return [...range.getClientRects()].every(rect => inside(rect) && rect.left >= cell.left - 0.5 && rect.right <= cell.right + 0.5);
      });
      return { root: root.clientWidth, scrollWidth: root.scrollWidth, sizes, cellsFit,
        timeSize: Number.parseFloat(getComputedStyle(directory.querySelector('tbody time')).fontSize),
        last: directory.parentElement.lastElementChild === directory };
    });
    assert.equal(geometry.root, width, JSON.stringify(geometry));
    assert.ok(geometry.scrollWidth <= geometry.root && geometry.cellsFit && geometry.timeSize >= 12 && geometry.last, JSON.stringify(geometry));
    for (const [inside, height] of geometry.sizes) assert.ok(inside && height >= 44, JSON.stringify(geometry));
    if (evidence) await directory.screenshot({ path: path.join(evidence, `spot-${width}px.png`), animations: 'disabled' });

    await page.click('#extreme-spot-next');
    await waitRows(page, 2);
    assert.match(await page.locator('#extreme-spot-page').innerText(), /51–52 \/ 52/);
    assert.equal(await page.locator('#extreme-spot-next').isDisabled(), true);
    const query = long.slice(0, 4);
    await page.fill('#extreme-spot-search', query);
    await page.press('#extreme-spot-search', 'Enter');
    await waitRows(page, 1);
    assert.equal(await rendered.first().locator('th').innerText(), unavailable.symbol);
    assert.match(await page.locator('#extreme-spot-list-message').innerText(), /目录更新失败.*上次成功/);
    assert.doesNotMatch(await directory.innerText(), /upstream detail/);
    assert.equal(await page.locator('#extreme-spot-catalog time').getAttribute('datetime'), stamp);
    assert.ok(reads.some(read => read.offset === 50 && read.q === ''));
    assert.ok(reads.some(read => read.offset === 0 && read.q === query));

    await page.click('[data-extreme-crypto="binance_futures"]');
    await directory.waitFor({ state: 'hidden' });
    const count = reads.length;
    await page.click('[data-extreme-market="binance_stocks"]');
    await page.locator('#extreme-stock-directory').waitFor({ state: 'visible' });
    assert.equal(await directory.isVisible(), false);
    const nextStatus = page.waitForResponse(response => new URL(response.url()).pathname === '/api/status', { timeout: 8000 });
    await nextStatus; // Extreme polls automatically; the manual refresh lives on the monitor tab.
    await page.waitForFunction(() => !document.querySelector('#refresh-status').disabled);
    assert.equal(reads.length, count);
  });
}
