'use strict';
const { marketResponses } = require('./panel-status-fixture.cjs');
// Run with playwright-core available via NODE_PATH and Chrome via MW_CHROME (optional).
// All requests are intercepted; no server, real notifications or production settings.
const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const { navigate } = require('./playwright-navigation.cjs');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright-core');

const assetDir = process.env.MW_DIAGNOSTICS_ASSETS || path.resolve(__dirname, '../../internal/webpanel/assets');
const assets = Object.fromEntries(['index.html', 'app.js', 'app.css'].map(name => [name, fs.readFileSync(path.join(assetDir, name))]));
const origin = 'https://diagnostics.fixture.test';
let browser;
before(async () => {
  browser = await chromium.launch({ executablePath: process.env.MW_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-component-update', '--no-first-run'] });
});
after(async () => { await browser?.close(); });

const settings = () => ({ revision: 'r1', equity_source: 'binance_stocks', poll_interval: '30s', dry_run: true, telegram: { configured: false, enabled: false, sync_all: true },
  markets: { binance: { symbols: [] }, alpaca: { symbols: [] } }, alerts: [], templates: [], webhooks: [] });

async function fixture(t, { viewport, timezoneId, now, diagnostics = () => ({}) } = {}) {
  const context = await browser.newContext({ serviceWorkers: 'block', viewport, timezoneId });
  const unknown = [], errors = [], writes = [];
  t.after(async () => { await context.close(); assert.deepEqual(unknown, []); assert.deepEqual(errors, []); });
  const page = await context.newPage();
  if (now) await page.clock.setFixedTime(new Date(now));
  page.setDefaultTimeout(4000);
  page.on('pageerror', error => errors.push(error.message));
  if (context.routeWebSocket) await context.routeWebSocket('**/*', ws => { unknown.push(ws.url()); ws.close(); });
  const saved = settings();
  await context.route('**/*', async route => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const json = (body, status = 200) => route.fulfill({ json: body, status });
    if (url.origin === origin && method === 'GET') {
      if (url.pathname === '/') return route.fulfill({ body: assets['index.html'], contentType: 'text/html' });
      if (url.pathname === '/assets/app.js') return route.fulfill({ body: assets['app.js'], contentType: 'application/javascript' });
      if (url.pathname === '/assets/app.css') return route.fulfill({ body: assets['app.css'], contentType: 'text/css' });
      if (url.pathname === '/assets/logo.png') return route.fulfill({ contentType: 'image/png', path: path.join(assetDir, 'logo.png') });
      if (marketResponses[url.pathname]) return json(marketResponses[url.pathname]);
      if (url.pathname === '/api/session') return json({ csrf: 'synthetic-csrf' });
      if (url.pathname === '/api/settings') return json(saved);
      if (url.pathname === '/api/status') return json({ running: true, dry_run: true, last_results: [] });
      if (url.pathname === '/api/diagnostics') return json(diagnostics());
    }
    if (url.origin === origin && method === 'POST') {
      const body = request.postDataJSON();
      writes.push([url.pathname, body]);
      if (url.pathname === '/api/settings') return json({ error: 'Unexpected global save' }, 400);
    }
    unknown.push(`${method} ${url.href}`);
    return route.abort();
  });
  await page.goto(origin);
  await page.waitForFunction(() => !document.querySelector('#settings-fields')?.disabled && !document.querySelector('#refresh-status').disabled);
  return { page, writes };
}

test('diagnostics disclosure is read-only on mobile and never submits an unrelated dirty form', async t => {
  let reads = 0;
  const { page, writes } = await fixture(t, { viewport: { width: 320, height: 900 }, diagnostics: () => { reads++; return {}; } });
  assert.equal(reads, 0);
  await navigate(page, 'runtime');
  await page.fill('#poll-interval-amount', '37');
  assert.equal(reads, 0);
  await navigate(page, 'diagnostics');
  await page.locator('#runtime-diagnostics[open]').waitFor();
  await page.waitForFunction(() => document.querySelector('#diagnostics-message').textContent.includes('未知'));
  assert.equal(reads, 1);
  await page.click('#refresh-diagnostics');
  await page.waitForFunction(() => !document.querySelector('#refresh-diagnostics').disabled);
  assert.equal(reads, 2);
  await page.click('#runtime-diagnostics > summary');
  assert.equal(await page.locator('#runtime-diagnostics').evaluate(el => el.open), false);
  await navigate(page, 'runtime');
  assert.equal(await page.inputValue('#poll-interval-amount'), '37');
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  assert.deepEqual(writes, []);
});

const { diagnosticsFixture } = require('./diagnostics-fixture.cjs');
for (const textScale of [100, 200]) test(`diagnostics populated cards fit 320px at ${textScale}% text without writes`, async t => {
  const { page, writes } = await fixture(t, { viewport: { width: 320, height: 900 }, timezoneId: 'America/Los_Angeles', now: '2026-11-19T16:00:00Z', diagnostics: diagnosticsFixture });
  await navigate(page, 'diagnostics');
  await page.waitForSelector('[data-diagnostic="telegram.sending"]');
  if (textScale === 200) await page.addStyleTag({ content: '.runtime-diagnostics, .runtime-diagnostics * { font-size: 200% !important; } .runtime-diagnostics * * { font-size: inherit !important; }' });
  assert.equal(await page.locator('[data-diagnostic="telegram.sending"]').textContent(), '1');
  assert.match(await page.locator('[data-diagnostic="telegram.health"]').textContent(), /需关注/);
  const geometry = await page.evaluate(() => {
    const cards = [...document.querySelectorAll('.diagnostics-card')];
    return { viewport: innerWidth, scrollWidth: document.documentElement.scrollWidth, cardCount: cards.length,
      valuesFit: cards.every(card => [...card.querySelectorAll('dd')].every(dd => {
        const box = dd.getBoundingClientRect(), parent = card.getBoundingClientRect();
        return box.left >= parent.left && box.right <= parent.right && dd.scrollWidth <= dd.clientWidth + 1;
      })) };
  });
  t.diagnostic(JSON.stringify(geometry));
  assert.equal(geometry.cardCount, 2);
  assert.equal(geometry.valuesFit, true);
  assert.ok(geometry.scrollWidth <= geometry.viewport, JSON.stringify(geometry));
  assert.equal(await page.locator('[style], [onclick]').count(), 0);
  assert.deepEqual(writes, []);
});
