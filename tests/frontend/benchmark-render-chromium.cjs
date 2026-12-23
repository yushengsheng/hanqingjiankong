'use strict';
const { marketResponses } = require('./panel-status-fixture.cjs');
// Explicit browser benchmark. All inputs and authentication are synthetic; no request leaves the fixture.
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { chromium } = require('playwright-core');
const { inputs } = require('./render-performance-fixture.cjs');
const defaults = path.resolve(__dirname, '../../internal/webpanel/assets');
const stats = samplesMs => { const values = [...samplesMs].sort((a,b)=>a-b); return { samplesMs, medianMs: values[Math.floor(values.length/2)], p95Ms: values[Math.ceil(values.length*.95)-1] }; };
(async () => {
  const directory = process.env.MW_PERF_ASSETS ? path.resolve(process.env.MW_PERF_ASSETS) : defaults;
  const source = fs.readFileSync(path.join(directory, 'app.js'), 'utf8');
  const script = source.replace(/\}\)\(\);\s*$/, 'window.__renderBench = {displayNumber, renderStatus};\n})();');
  if (source === script) throw new Error('Test bridge could not attach');
  const data = inputs(100, 5), unknown = [], errors = [];
  data.settings.markets.alpaca.symbols = Array.from({ length: 20 }, (_, i) => 'ST' + String.fromCharCode(65 + i));
  const browser = await chromium.launch({ executablePath: process.env.MW_CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', args: ['--disable-background-networking', '--no-first-run'] });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: 'block' });
    const page = await context.newPage();
    page.on('pageerror', error => errors.push(error.message));
    if (context.routeWebSocket) await context.routeWebSocket('**/*', socket => { unknown.push('WebSocket'); socket.close(); });
    await context.route('**/*', async route => {
      const request = route.request(), url = new URL(request.url());
      if (url.origin !== 'https://render.fixture.test') { unknown.push(url.origin); return route.abort(); }
      const name = url.pathname === '/' ? 'index.html' : path.basename(url.pathname);
      if (url.pathname === '/assets/logo.png' && request.method() === 'GET') return route.fulfill({ contentType: 'image/png', path: path.join(directory, 'logo.png') });
      if (['index.html', 'app.css', 'app.js'].includes(name)) return route.fulfill({ contentType: name.endsWith('.html') ? 'text/html' : name.endsWith('.css') ? 'text/css' : 'application/javascript', body: name === 'app.js' ? script : fs.readFileSync(path.join(directory, name)) });
      const json = body => route.fulfill({ contentType: 'application/json', body: JSON.stringify(body) });
      if (request.method() === 'GET' && marketResponses[url.pathname]) return json(marketResponses[url.pathname]);
      switch (url.pathname) {
        case '/api/session': return json({ csrf: 'synthetic-benchmark' });
        case '/api/settings': return json(data.settings);
        case '/api/status': return json(data.status);
        default: unknown.push(request.method() + ' ' + url.pathname); return route.abort();
      }
    });
    await page.addInitScript(() => {
      const setTimeout = window.setTimeout.bind(window);
      window.setTimeout = (fn, ms, ...args) => ms === 5000 ? 0 : setTimeout(fn, ms, ...args);
    });
    await page.goto('https://render.fixture.test/');
    await page.waitForFunction(() => document.querySelector('#status-updated')?.textContent.startsWith('状态读取于'));
    await page.click('[data-scope="watch"]');
    // Each sample receives a new object as it would on an actual poll. Exclude JSON decoding.
    async function sample(view, change) {
      const { times, replaced } = await page.evaluate(({ status, view, change }) => {
        const source = JSON.stringify(status);
        const list = document.querySelector(view);
        const times = [];
        let replaced = 0;
        for (let n = 0; n < 17; n++) {
          const next = JSON.parse(source);
          if (change === 'one') next.last_results[0].price += n + 1;
          if (change === 'all') {
            for (const row of next.last_results) row.price += n + 1;
            for (const row of next.watch_quotes) row.price += n + 1;
          }
          const old = list.lastElementChild;
          const start = performance.now();
          window.__renderBench.renderStatus(next, true);
          if (n < 2) continue;
          times.push(performance.now() - start);
          if (old !== list.lastElementChild) replaced++;
        }
        return { times, replaced };
      }, { status: data.status, view, change });
      return { ...stats(times), replaced };
    }
    const polls = { watch: await sample('#watch-table tbody', 'none'), watchChanged: await sample('#watch-table tbody', 'all') };
    const measurement = await page.evaluate(status => {
      const { displayNumber, renderStatus } = window.__renderBench;
      const values = Array.from({ length: 2000 }, (_, i) => (i % 2 ? -1 : 1) * (1234567.0123456789 + i / 7));
      values.push(0, -0, Number.MIN_VALUE, Number.MAX_VALUE, 1e-10, 1e21, NaN, Infinity);
      const format = [], render = [];
      for (let round = 0; round < 7; round++) {
        let start = performance.now();
        for (let n = 0; n < 5; n++) for (const value of values) displayNumber(value);
        format.push(performance.now() - start);
        start = performance.now(); renderStatus(status, true); render.push(performance.now() - start);
      }
      return { format, render, formatOperationsPerSample: values.length * 5,
        resultNodes: document.querySelector('#result-list').querySelectorAll('*').length,
        historyNodes: document.querySelector('#alert-history-list').querySelectorAll('*').length };
    }, data.status);
    // MW_PERF_ASSETS can point at an older build with both disclosures on the watch page.
    const separatePages = await page.locator('#tab-status').count() > 0;
    async function selectTop(selector) {
      const button = page.locator(selector);
      if (await button.isHidden()) await page.click('#menu-toggle');
      await button.click();
    }
    async function openStatus() {
      if (await page.locator('#nav-settings').count()) await selectTop('#nav-settings');
      const menu = page.locator('#system-menu:not([open]) > summary');
      if (await menu.count()) await menu.click();
      await page.locator('#tab-status').click();
    }
    if (separatePages) await openStatus();
    await page.locator('#result-details > summary').click();
    await page.waitForFunction(() => document.querySelectorAll('#result-list .result-card').length === 500);
    const nativeDetails = { openedResultCards: await page.locator('#result-list .result-card').count() };
    polls.results = await sample('#result-list', 'none');
    polls.oneChanged = await sample('#result-list', 'one');
    polls.allChanged = await sample('#result-list', 'all');
    if (await page.locator('#nav-alerts').count()) await selectTop('#nav-alerts');
    await page.locator(separatePages ? '#tab-history' : '#alert-history-details > summary').click();
    await page.waitForFunction(() => document.querySelectorAll('#alert-history-list .history-card').length === 50);
    polls.history = await sample('#alert-history-list', 'none');
    nativeDetails.openedHistoryCards = await page.locator('#alert-history-list .history-card').count();
    await page.evaluate(status => window.__renderBench.renderStatus({ ...status,
      last_results: [{ ...status.last_results[0], symbol: 'LATESTUSDT' }], recent_events: [{ ...status.recent_events[0], symbol: 'LATESTUSDT' }]
    }, true), data.status);
    await page.waitForFunction(() => document.querySelector('#alert-history-list').textContent.includes('LATESTUSDT'));
    await page.locator('#alert-history-details > summary').click();
    if (separatePages) {
      await openStatus();
      await page.locator('#result-details > summary').click();
    }
    await page.waitForFunction(() => document.querySelector('#result-list').textContent.includes('LATESTUSDT'));
    nativeDetails.latestStateVisible = true;
    await page.locator('#result-details > summary').click();
    if (separatePages) await page.waitForFunction(() => !document.querySelector('#result-list').children.length && !document.querySelector('#alert-history-list').children.length);
    else await page.waitForTimeout(30);
    nativeDetails.closedResultCards = await page.locator('#result-list .result-card').count();
    nativeDetails.closedHistoryCards = await page.locator('#alert-history-list .history-card').count();
    await selectTop('#tab-monitor');
    await page.click('[data-market-switch="alpaca"]');
    await selectTop('#nav-settings');
    polls.hiddenStocks = await sample('#watch-table tbody', 'none');
    if (unknown.length || errors.length) throw new Error('Unexpected fixture request or browser exception');
    console.log(JSON.stringify({ environment: 'Real Chrome isolated synthetic 1440x900 DOM; synchronous status rendering, excludes HTTP and paint latency', browser: browser.version(),
      bundleSHA256: crypto.createHash('sha256').update(source).digest('hex'), repeats: 7, fixture: { symbols:100, conditions:500, events:50, detailsOpen:false, historyOpen:false },
      formatOperationsPerSample:measurement.formatOperationsPerSample, format: stats(measurement.format), statusRender:stats(measurement.render),
      finalResultNodes:measurement.resultNodes, finalHistoryNodes:measurement.historyNodes, polls, nativeDetails }, null, 2));
    await context.close();
  } finally { await browser.close(); }
})().catch(error => { console.error(error.stack); process.exitCode = 1; });
