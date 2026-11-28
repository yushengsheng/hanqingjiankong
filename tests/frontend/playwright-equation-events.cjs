'use strict';
// Real Chromium consumes only candidate bytes and explicitly synthetic GET fixtures.
const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { createHash } = require('node:crypto');
const { chromium } = require('playwright-core');
const { assets: assetDir, settings, item, snapshot, stamp } = require('./equation-fixture.cjs');
const assets = Object.fromEntries(['index.html', 'app.js', 'app.css'].map(name => [name, fs.readFileSync(path.join(assetDir, name))]));
const manifest = Object.fromEntries(Object.entries(assets).map(([name, bytes]) => [name, createHash('sha256').update(bytes).digest('hex')]));
const evidence = process.env.MW_EQUATION_EVIDENCE;
console.log('Equation Chromium synthetic candidate SHA-256:', JSON.stringify(manifest));
if (evidence) { fs.mkdirSync(evidence, { recursive: true }); fs.writeFileSync(path.join(evidence, 'asset-sha256.json'), JSON.stringify(manifest, null, 2) + '\n'); }
const origin = 'https://equation.fixture.test';
let browser;
before(async () => { browser = await chromium.launch({ executablePath: '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-component-update', '--no-first-run'] }); });
after(async () => { await browser?.close(); });
const long = 'LONG'.repeat(35);
const events = [item(), { ...item(18063, { symbol: `AAPL${long}`, exchange: '', market: '', rule: 'day', window: 60, pct: 2.5, price: 245.123456789, reference_price: 239.14, session: 'reg' }), channel: 'tfmoves', channels: ['tfmoves'] }, { ...item(18062, null), text: `结构未知${long}\n币安合约暴涨 300% 只是一段原文`, detail_state: 'unavailable', url: 'https://eqn.news.evil.test/monitor/18062' }];

async function fixture(t, width) {
 const context = await browser.newContext({ serviceWorkers: 'block', viewport: { width, height: 900 }, timezoneId: 'America/Los_Angeles' });
 const page = await context.newPage(); page.setDefaultTimeout(6000);
 const rejected = [], errors = [], reads = [];
 let fail = false;
 page.on('pageerror', error => errors.push(error.message));
 page.on('console', message => { if (message.type() === 'error' && !message.text().includes('503')) errors.push(message.text()); });
 t.after(async () => { await context.close(); assert.deepEqual(rejected, []); assert.deepEqual(errors, []); });
 await context.routeWebSocket('**/*', socket => { rejected.push(socket.url()); socket.close(); });
 await context.route('**/*', async route => {
  const request = route.request(), url = new URL(request.url());
  const json = body => route.fulfill({ json: body });
  if (url.origin === origin && request.method() === 'GET') switch (url.pathname) {
   case '/': return route.fulfill({ body: assets['index.html'], contentType: 'text/html; charset=utf-8' });
   case '/assets/app.js': return route.fulfill({ body: assets['app.js'], contentType: 'application/javascript' });
   case '/assets/app.css': return route.fulfill({ body: assets['app.css'], contentType: 'text/css' });
   case '/api/session': return json({ csrf: 'synthetic-fixture' });
   case '/api/settings': return json(settings);
   case '/api/status': return json({ running: true, dry_run: true });
   case '/api/webhook/status': return json({ configured: false, dry_run: true, revision: 'fixture' });
   case '/api/binance-stocks-catalog': return json({ revision: 'catalog', configured: false });
   case '/api/equation-events': {
    reads.push(Object.fromEntries(url.searchParams));
    if (fail) return route.fulfill({ status: 503, json: { error: '/private/store.db raw upstream error' } });
    const channel = url.searchParams.get('channel'), before = url.searchParams.get('before');
    let items = before ? [item(18060)] : channel === 'all' ? events : events.filter(row => row.channels.includes(channel));
    const doc = snapshot(items, { has_more: channel === 'all' && !before, next_cursor: channel === 'all' && !before ? 'opaque+/=' : '' });
    doc.status.state = 'degraded'; doc.status.retry_at = stamp; doc.status.channels[0].gap_pending = true; doc.status.channels[0].error = 'raw upstream';
    return json(doc);
   }
  }
  rejected.push(`${request.method()} ${url.href}`); return route.abort();
 });
 await page.goto(origin);
 await page.waitForFunction(() => document.querySelector('#status-updated')?.textContent.startsWith('状态读取于') && !document.querySelector('#refresh-status').disabled);
 return { page, reads, fail: value => { fail = value; } };
}

async function geometry(page, width) {
 const result = await page.evaluate(() => {
  const panel = document.querySelector('#equation-panel'), box = panel.getBoundingClientRect();
  const inside = rect => rect.left >= box.left - .5 && rect.right <= box.right + .5;
  const leaves = [...panel.querySelectorAll('h3, .badge, time, .equation-text, button, a')];
  return {
   root: document.documentElement.clientWidth, scroll: document.documentElement.scrollWidth,
   fit: leaves.every(element => { const range = document.createRange(); range.selectNodeContents(element); return [...range.getClientRects()].every(inside); }),
   controls: [...panel.querySelectorAll('button, a')].map(element => { const rect = element.getBoundingClientRect(); return { id: element.id || element.textContent, inside: inside(rect), height: rect.height, display: getComputedStyle(element).display }; }),
   timeSize: parseFloat(getComputedStyle(panel.querySelector('time')).fontSize),
  };
 });
 assert.equal(result.root, width, JSON.stringify(result));
 assert.ok(result.scroll <= result.root && result.fit && result.controls.every(row => row.inside && row.height >= 44) && result.timeSize >= 12, JSON.stringify(result));
 return result;
}

for (const width of [320, 768, 1440]) test(`real Chromium equation tab: ${width}px, foreign timezone, pagination, recovery and 200% text`, async t => {
 const fixtureData = await fixture(t, width); const { page, reads } = fixtureData;
 assert.deepEqual(reads, []);
 await page.click('#tab-connections'); await page.click('#runtime-toggle'); await page.selectOption('#poll-interval-unit', 's'); await page.fill('#poll-interval-amount', '45');
 await page.click('#tab-equation');
 await page.waitForFunction(() => document.querySelectorAll('.equation-event').length === 3 && !document.querySelector('#equation-retry').disabled);
 assert.deepEqual(reads[0], { channel: 'all', limit: '20' });
 assert.equal(await page.locator('#settings-form').isVisible(), false);
 const first = page.locator('.equation-event').first();
 assert.equal(await first.locator('.equation-text').innerText(), events[0].text);
 assert.equal(await first.locator('img, script').count(), 0);
 assert.equal(await first.locator('time').first().getAttribute('datetime'), stamp);
 assert.equal(await first.locator('time').first().innerText(), '2026-11-20 00:00:00.123456789 北京时间');
 assert.deepEqual(await page.locator('#equation-filter button').allTextContents(), ['全部', '短时价格异动', '数字货币重大行情', '美股重大行情']);
 assert.deepEqual(await page.locator('#equation-health strong').allTextContents(), ['短时价格异动', '数字货币重大行情', '美股重大行情']);
 assert.match(await first.innerText(), /币安 · 合约[\s\S]*事件价格：0.03354[\s\S]*窗口 1 分钟：-8.39%/);
 assert.equal(await first.locator('.negative').getAttribute('title'), '来源原始涨跌幅：-8.385686970773005%');
 assert.match(await page.locator('.equation-event').nth(1).innerText(), /美股重大行情[\s\S]*交易所未知 · 市场未知[\s\S]*事件价格：245\.123456789[\s\S]*较昨收：\+2.5%[\s\S]*时段：盘中/);
 assert.doesNotMatch(await page.locator('.equation-event').nth(1).innerText(), /窗口|美股现货|纳斯达克|纽交所|最新价|最新价格/);
 assert.match(await page.locator('.equation-event').nth(2).innerText(), /市场未知[\s\S]*结构化信息暂不可用/);
 assert.equal(await page.locator('.equation-event').nth(2).locator('a').count(), 0);
 assert.equal(await first.locator('a').getAttribute('rel'), 'noopener noreferrer');
 assert.match(await page.locator('#equation-health').innerText(), /采集降级[\s\S]*退避至[\s\S]*补漏中/);
 assert.doesNotMatch(await page.locator('#equation-panel').innerText(), /raw upstream/);
 const sizes = [await geometry(page, width)];
 // A stylesheet rule simulates enlarged user text without mutating product inline styles.
 await page.addStyleTag({ content: 'html { font-size: 200% !important; } #equation-panel :is(p, h3, span, strong, time, button, a) { font-size: 1rem !important; }' });
 sizes.push(await geometry(page, width));
 assert.deepEqual(await page.locator('[style], [onclick]').evaluateAll(elements => elements.map(element => [element.tagName, element.id, element.getAttribute('style'), element.getAttribute('onclick')])), []);
 // Screenshot caret suppression may leave empty style attrs on unrelated inputs; check before capture.
 if (evidence) { await page.locator('#equation-panel').screenshot({ path: path.join(evidence, `equation-${width}px-200pct.png`), animations: 'disabled', caret: 'initial' }); fs.writeFileSync(path.join(evidence, `geometry-${width}.json`), JSON.stringify(sizes, null, 2) + '\n'); }
 await page.click('#equation-next'); await page.waitForFunction(() => document.querySelector('.equation-event')?.dataset.eventNo === '18060');
 assert.equal(reads[1].before, 'opaque+/='); assert.match(await page.locator('#equation-page').innerText(), /第 2 页.*暂停自动刷新/);
 await page.click('#equation-prev'); await page.waitForFunction(() => document.querySelectorAll('.equation-event').length === 3); assert.equal(reads.length, 2);
 fixtureData.fail(true); await page.click('#equation-retry'); await page.waitForFunction(() => document.querySelector('#equation-message').textContent.includes('读取失败'));
 assert.match(await page.locator('#equation-message').innerText(), /非当前状态/); assert.equal(await page.locator('.equation-event').count(), 3);
 assert.doesNotMatch(await page.locator('#equation-panel').innerText(), /private|raw upstream/);
 fixtureData.fail(false); await page.click('#equation-retry'); await page.waitForFunction(() => document.querySelector('#equation-message').hidden && !document.querySelector('#equation-retry').disabled);
 await page.getByRole('button', { name: '数字货币重大行情', exact: true }).click(); await page.locator('#equation-empty').waitFor({ state: 'visible' });
 assert.match(await page.locator('#equation-page').innerText(), /数字货币重大行情.*第 1 页/);
 await page.getByRole('button', { name: '美股重大行情', exact: true }).click(); await page.waitForFunction(() => document.querySelectorAll('.equation-event').length === 1 && !document.querySelector('#equation-retry').disabled);
 assert.match(await page.locator('#equation-page').innerText(), /美股重大行情.*第 1 页/);
 assert.match(await page.locator('.equation-event').innerText(), /较昨收/);
 await page.click('#tab-connections'); assert.equal(await page.inputValue('#poll-interval'), '45s');
 const count = reads.length; await page.click('#tab-monitor'); await page.click('#refresh-status'); await page.waitForTimeout(5500);
 assert.equal(reads.length, count, 'inactive tab must not poll across a full polling interval');
 console.log(`Equation ${width}px verified geometry:`, JSON.stringify(sizes));
});
