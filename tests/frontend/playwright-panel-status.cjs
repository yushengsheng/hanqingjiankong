'use strict';
// Real loopback HTTP + gzip + Chromium. No credentials, upstreams or POSTs.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { createServer } = require('node:http');
const { createHash } = require('node:crypto');
const { gzipSync } = require('node:zlib');
const { chromium } = require('playwright-core');
const { now, panelStatus, responseFor } = require('./panel-status-fixture.cjs');
const assetDir = process.env.MW_PANEL_ASSETS || path.resolve(__dirname, '../../internal/webpanel/assets');
const evidence = process.env.MW_PANEL_EVIDENCE;
const assets = Object.fromEntries(['index.html', 'app.js', 'app.css'].map(name => [name, fs.readFileSync(path.join(assetDir, name))]));
const manifest = Object.fromEntries(Object.entries(assets).map(([name, bytes]) => [name, createHash('sha256').update(bytes).digest('hex')]));
console.log('Panel Chromium asset SHA-256:', JSON.stringify(manifest));

for (const width of [390, 1440]) test(`Chromium ${width}px: gzip status provides current watch prices`, async t => {
  const requests = [], blocked = [], errors = [];
  let price = 123.45;
  const server = createServer((req, res) => {
    requests.push({ method: req.method, url: req.url, headers: req.headers });
    if (req.method !== 'GET') { res.writeHead(405).end(); return; }
    if (req.url === '/favicon.ico') { res.writeHead(204).end(); return; }
    if (req.url === '/assets/logo.png') { res.writeHead(200, { 'Content-Type': 'image/png' }).end(fs.readFileSync(path.join(assetDir, 'logo.png'))); return; }
    const file = { '/': 'index.html', '/assets/app.js': 'app.js', '/assets/app.css': 'app.css' }[req.url];
    if (file) {
      const type = file.endsWith('.html') ? 'text/html; charset=utf-8' : file.endsWith('.js') ? 'application/javascript' : 'text/css';
      res.writeHead(200, { 'Content-Type': type }).end(assets[file]);
      return;
    }
    const body = responseFor(new URL(req.url, 'http://fixture.test').pathname, panelStatus(price));
    if (body === undefined) { blocked.push(req.url); res.writeHead(404).end(); return; }
    const bytes = Buffer.from(JSON.stringify(body));
    if (req.url === '/api/status') {
      const zipped = gzipSync(bytes);
      res.writeHead(200, { 'Content-Type': 'application/json', 'Content-Encoding': 'gzip', 'Content-Length': zipped.length }).end(zipped);
    } else res.writeHead(200, { 'Content-Type': 'application/json' }).end(bytes);
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise(resolve => { server.close(resolve); server.closeAllConnections(); }));
  const origin = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({ executablePath: process.env.MW_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-component-update', '--no-first-run'] });
  t.after(() => browser.close());
  const context = await browser.newContext({ serviceWorkers: 'block', viewport: { width, height: 900 }, timezoneId: 'America/Los_Angeles' });
  t.after(() => context.close());
  await context.route('**/*', route => {
    const request = route.request();
    if (new URL(request.url()).origin === origin && request.method() === 'GET') return route.continue();
    blocked.push(`${request.method()} ${request.url()}`);
    return route.abort();
  });
  await context.routeWebSocket('**/*', socket => { blocked.push(socket.url()); socket.close(); });
  await context.addInitScript(stamp => {
    const RealDate = Date;
    window.Date = class extends RealDate { constructor(...args) { super(...(args.length ? args : [stamp])); } static now() { return RealDate.parse(stamp); } };
  }, now);
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  page.on('pageerror', error => errors.push(error.message));
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()); });
  const initial = page.waitForResponse(response => response.url() === `${origin}/api/status`);
  await page.goto(origin);
  assert.equal((await initial).headers()['content-encoding'], 'gzip');
  await page.waitForFunction(() => document.querySelector('#status-updated')?.textContent.startsWith('状态读取于') && !document.querySelector('#refresh-status').disabled);
  await page.click('[data-scope="watch"]');
  assert.equal(await page.locator('#watch-table .quote-price').innerText(), '123.45');
  price = 678.9;
  const compressed = page.waitForResponse(response => response.url() === `${origin}/api/status`);
  await page.click('#refresh-status');
  const response = await compressed;
  assert.equal(response.headers()['content-encoding'], 'gzip');
  const payload = await response.json();
  assert.equal(payload.watch_quotes[0].price, price);
  await page.waitForFunction(() => !document.querySelector('#refresh-status').disabled);
  assert.equal(await page.locator('#watch-table .quote-price').innerText(), '678.9');
  const statuses = requests.filter(request => request.url === '/api/status');
  assert.ok(statuses.length >= 2);
  for (const request of statuses) {
    assert.equal(request.method, 'GET');
    assert.match(request.headers['accept-encoding'], /gzip/);
    assert.equal(request.headers.accept, 'application/json');
  }
  assert.deepEqual(blocked, []);
  assert.deepEqual(errors, []);
  if (evidence) {
    fs.mkdirSync(evidence, { recursive: true });
    await page.locator('#watch-table').screenshot({ path: path.join(evidence, `panel-${width}px.png`), animations: 'disabled' });
    fs.writeFileSync(path.join(evidence, `panel-${width}px.json`), JSON.stringify({ manifest, width, requests, blocked, errors, price, gzip: true }, null, 2) + '\n');
  }
});
