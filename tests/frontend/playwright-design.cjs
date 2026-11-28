'use strict';
// Isolated real-Chromium acceptance. Synthetic visual fixtures are NOT live results.
// NODE_PATH=... MW_DESIGN_PHASE=red|green [MW_DESIGN_ASSETS=...] node --test this-file
// No import of playwright-mw.cjs: that module runs its own suite on require.
const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { chromium } = require('playwright-core');
const root = path.resolve(__dirname, '../..');
const phase = process.env.MW_DESIGN_PHASE || 'green';
const assets = path.resolve(process.env.MW_DESIGN_ASSETS || path.join(root, 'internal/webpanel/assets'));
const out = path.resolve(process.env.MW_DESIGN_OUT || path.join(__dirname, 'evidence-design', phase));
for (const [name, value] of Object.entries({ assets, out })) {
  assert.ok(value.startsWith(root + path.sep), `${name} must stay inside the isolated copy: ${value}`);
}
fs.mkdirSync(out, { recursive: true });
const thresholds = ['5m', '1h', '4h', '24h'];
const catalogPath = '/api/binance-stocks-catalog';
const deferred = () => { let resolve; const promise = new Promise(r => { resolve = r; }); return { promise, resolve }; };
const historicalQuoteTime = '2026-11-19T16:35:22.105Z';
const symbols = ['BTCUSDT', 'ETHUSDT', 'SOLUSDT', '1000PEPEUSDT', '1000SHIBUSDT', 'DOGEUSDT', 'AVAXUSDT', 'POLUSDT', 'FARTCOINUSDT', '1000BONKUSDT'];
const assetBodies = Object.fromEntries(['index.html', 'app.js', 'app.css'].map(n => [n, fs.readFileSync(path.join(assets, n))]));
// Freeze source bytes for the run: parent may keep editing its owned assets.
// Persist exact tested bytes alongside hashes, never mix builds across cases.
fs.mkdirSync(path.join(out, 'tested-assets'), { recursive: true });
for (const [name, body] of Object.entries(assetBodies)) fs.writeFileSync(path.join(out, 'tested-assets', name), body);
const report = {
  phase, generated_at: new Date().toISOString(), source_root: root, assets,
  isolation: 'Actual local HTML/CSS/JS in Chromium; all page requests route.fulfill, unknown URLs fail closed. All quotes, events, target names and revisions are synthetic visual/test fixtures, not production observations. No login or notification service used.',
  fixture: { symbols, rows_per_board: 10, initial_notify_wechat: false, initial_thresholds: [20, 25, 50, 80] },
  source_sha256: Object.fromEntries(Object.entries(assetBodies).map(([n, body]) => [n, crypto.createHash('sha256').update(body).digest('hex')])),
  browser: null, cases: [],
};
let browser;
before(async () => {
  browser = await chromium.launch({ executablePath: process.env.MW_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-component-update', '--no-first-run'] });
  report.browser = await browser.version();
});
after(async () => {
  await browser?.close();
  report.summary = { total: report.cases.length, passed: report.cases.filter(x => x.pass).length, failed: report.cases.filter(x => !x.pass).length, unexpected_requests: report.cases.flatMap(x => x.unknown || []), console_errors: report.cases.flatMap(x => x.console_errors || []), page_errors: report.cases.flatMap(x => x.page_errors || []) };
  fs.writeFileSync(path.join(out, 'qa-design.json'), JSON.stringify(report, null, 2));
  console.log(`DESIGN_QA_JSON=${path.join(out, 'qa-design.json')}`);
});
const initial = () => ({ revision: 'design-r1', equity_source: 'binance_stocks', poll_interval: '30s', dry_run: true, webhook_configured: true, alpaca_configured: false, markets: { binance: { symbols: symbols.slice(), strategies: [] }, alpaca: { symbols: ['AAPL', 'BRK.B'], strategies: [] } }, alerts: [], webhooks: [{ id: 'default', name: '视觉验收专用 · Synthetic target', configured: true, headers_configured: true }], templates: [{ id: 'tpl_one', name: '常用异动 · Synthetic template', strategies: [{ id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' }] }], extreme: { enabled: true, notify_wechat: false, threshold_5m: 20, threshold_1h: 25, threshold_4h: 50, threshold_24h: 80, webhook_id: 'default', cooldown: 14400000000000 } });
function rankItems(stress, negative = false) {
  return symbols.map((symbol, i) => ({ symbol: stress ? `VERYLONG_${symbol}_${'EXCEPTIONALLYLONGSYMBOL'.repeat(6)}USDT` : symbol, market: i % 2 ? 'binance_futures' : 'binance', price: stress ? 999999999999.12345 : [91324.125, 3180.42, 184.527, 0.012354, 0.024583, 0.192343, 27.126, 0.26173, 0.65311, 0.023412][i], change: (negative ? -1 : 1) * (82.35 - i * 3.37), quote_time: new Date().toISOString(), has_5m: true, change_5m: negative ? -23.4 : 24, has_1h: true, change_1h: negative ? -32.5 : 50, has_4h: true, change_4h: negative ? -58.4 : 60.2, has_24h: true, change_24h: negative ? -82.35 : 82.35 }));
}
function makeStatus(f) {
  const now = new Date().toISOString();
  const gainers = f.empty ? [] : rankItems(f.stress); const losers = f.empty ? [] : rankItems(f.stress, true);
  const board = items => Object.fromEntries(thresholds.map(w => [w, items]));
  const spot = items => items.map(item => ({ ...item, market: 'binance' }));
  const futures = items => items.filter(item => item.market === 'binance_futures');
  const stock = { symbol: 'AAPL', market: 'binance_stocks', price: 123.45, change: 12.5, quote_time: now };
  const dryRun = f.runtimeDryRun ?? f.stored.dry_run;
  const stockConfig = { ...f.stored.stock_extreme, notify_wechat: f.stored.stock_extreme.notify_wechat && !dryRun };
  return { running: true, dry_run: dryRun, last_results: [], recent_events: [], quotes: {},
    extreme_status: { enabled: true, config: { ...f.stored.extreme, webhook_id: '', ...f.cryptoApplied }, last_updated: f.stale ? new Date(Date.now() - 180000).toISOString() : now,
      spot_count: 518, futures_count: 758, spot_connected: !f.disconnected, futures_connected: f.futuresConnected ?? !f.disconnected, last_receive: now, spot_last_receive: now, futures_last_receive: now, stale_count: f.stale ? 42 : 0,
      gainers: board(gainers), losers: board(losers), spot_gainers: board(spot(gainers)), spot_losers: board(spot(losers)), futures_gainers: board(futures(gainers)), futures_losers: board(futures(losers)) },
    stock_extreme_status: { alerts_ready: f.stockAlertsReady, config: stockConfig, catalog_count: 55, fresh_count: 2, historical_count: 1, unavailable_count: 52, connected: !f.stockDisconnected, last_receive: now, catalog_at: now, catalog_error: f.catalogError || '', currency: 'USD', gainers: { '24h': [stock], '5m': [{ ...stock, change: 4 }] }, losers: { '24h': [{ ...stock, change: -10 }] } } };
}
async function fixture({ width = 1280, height = 900, stress = false, empty = false, custom, dialog = d => d.accept() } = {}) {
  const context = await browser.newContext({ viewport: { width, height }, timezoneId: 'America/Los_Angeles', serviceWorkers: 'block' });
  const page = await context.newPage(); page.setDefaultTimeout(5000);
  const f = { page, context, stored: initial(), calls: [], errors: [], console: [], unknown: [], offline: false, expired: false, stale: false, disconnected: false, stress, empty, expectedHttpErrors: false };
  f.stored.stock_extreme = { ...f.stored.extreme, threshold_5m: 8, webhook_id: '' };
  page.on('pageerror', e => f.errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') f.console.push(m.text()); });
  page.on('dialog', dialog);
  if (context.routeWebSocket) await context.routeWebSocket('**/*', ws => { f.unknown.push('WebSocket:' + ws.url()); ws.close(); });
  await context.route('**/*', async route => {
    const req = route.request(); const url = new URL(req.url());
    const call = { url: url.pathname, ...(url.pathname === '/api/stock-extreme-symbols' ? { query: Object.fromEntries(url.searchParams) } : {}), origin: url.origin, method: req.method(), body: req.postData(), headers: req.headers() }; f.calls.push(call);
    const json = (body, status = 200) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
    const reject = () => { f.unknown.push(req.url()); return json({ error: 'Unknown URL blocked by isolated design acceptance' }, 599); };
    if (url.origin !== 'https://design.fixture.test') return reject();
    if (custom && await custom(call, f, route, json)) return;
    if (url.pathname === '/' && call.method === 'GET') return route.fulfill({ contentType: 'text/html', body: assetBodies['index.html'] });
    if (['/assets/app.js', '/assets/app.css'].includes(url.pathname) && call.method === 'GET') return route.fulfill({ contentType: url.pathname.endsWith('.js') ? 'application/javascript' : 'text/css', body: assetBodies[path.basename(url.pathname)] });
    if (url.pathname === '/api/session' && call.method === 'GET') return json({ csrf: 'synthetic-design-csrf' });
    if (url.pathname === catalogPath && call.method === 'GET') {
      const revision = f.catalogRevision || 'fixture-catalog';
      return json(f.catalogConfigured ? { revision, configured: true, symbol_count: 55, checked_at: historicalQuoteTime } : { revision, configured: false });
    }
    if (url.pathname === '/api/settings' && call.method === 'GET') return json(f.stored);
    if (url.pathname === '/api/status' && call.method === 'GET') return json(f.expired ? { error: 'Synthetic expired session' } : f.offline ? { error: 'Synthetic offline' } : makeStatus(f), f.expired ? 401 : f.offline ? 503 : 200);
    if (url.pathname === '/api/spot-extreme-symbols' && call.method === 'GET') return json({ total: 0, items: [] });
    if (url.pathname === '/api/stock-extreme-symbols' && call.method === 'GET') {
      const items = [{ symbol: 'AAPL', price: 123.45, state: 'fresh', quote_time: new Date().toISOString(), phase: 'O' },
        { symbol: 'BRK.B', price: 500, state: 'historical', quote_time: historicalQuoteTime, phase: 'O' },
        ...Array.from({ length: 53 }, (_, i) => ({ symbol: `LIST${String(i + 1).padStart(2, '0')}`, state: 'unavailable' }))];
      const matched = items.filter(item => item.symbol.includes((call.query.q || '').toUpperCase()));
      const offset = Number(call.query.offset), limit = Number(call.query.limit);
      return json({ total: matched.length, items: matched.slice(offset, offset + limit) });
    }
    if (url.pathname === '/api/extreme-settings' && call.method === 'POST') {
      const { revision, market, section, ...values } = JSON.parse(call.body);
      if (revision !== f.stored.revision || !['binance', 'binance_stocks'].includes(market) || !['notifications', 'thresholds'].includes(section)) return json({ error: 'Expected a market-scoped section write' }, 400);
      const fields = section === 'notifications' ? ['notify_wechat'] : thresholds.map(win => `threshold_${win}`);
      if (Object.keys(values).length !== fields.length || !fields.every(key => Object.hasOwn(values, key))) return json({ error: 'Expected only fields of the selected section' }, 400);
      const key = market === 'binance' ? 'extreme' : 'stock_extreme';
      f.stored = { ...f.stored, revision: 'design-r' + (f.calls.filter(c => c.url === '/api/extreme-settings').length + 1), [key]: { ...f.stored[key], ...values } };
      return json({ revision: f.stored.revision });
    }
    return reject();
  });
  await page.goto('https://design.fixture.test/');
  await ready(page); return f;
}
async function ready(p) { await p.waitForFunction(() => document.querySelector('#settings-fields') && !document.querySelector('#settings-fields').disabled && !document.querySelector('#refresh-status').disabled); }
async function refresh(p) { await p.locator('#refresh-status').evaluate(el => el.click()); await ready(p); }
async function openSettings(p, ...sections) {
  for (const section of (sections.length ? sections : ['notifications', 'threshold'])) {
    const button = p.locator(`#extreme-${section}-toggle`);
    if (await button.getAttribute('aria-expanded') === 'false') await button.click();
  }
}
async function text200(p) {
  // Remove prior per-view fixture scaling before snapshotting newly rendered DOM.
  // Snapshot ALL sizes before mutation: otherwise ancestor inheritance compounds.
  await p.evaluate(() => {
    document.querySelector('#qa-text-200')?.remove();
    document.querySelectorAll('[class*="qa-font-"]').forEach(el => [...el.classList].filter(c => c.startsWith('qa-font-')).forEach(c => el.classList.remove(c)));
    const sizes = [...document.querySelectorAll('body,body *')].map(el => [el, parseFloat(getComputedStyle(el).fontSize)]);
    const sheet = document.createElement('style'); sheet.id = 'qa-text-200';
    sheet.textContent = sizes.map(([el, size], i) => { el.classList.add('qa-font-' + i); return `.qa-font-${i}{font-size:${size * 2}px!important}`; }).join('\n'); document.head.append(sheet);
  });
}
async function geometry(p) {
  return p.evaluate(() => {
    const visible = e => e.getClientRects().length && !e.closest('[hidden],details:not([open]) > :not(summary)');
    const rect = e => { const r = e.getBoundingClientRect(); return { x: r.x, y: r.y, top: r.top + scrollY, width: r.width, height: r.height, right: r.right, bottom: r.bottom }; };
    const transparent = c => c === 'transparent' || c === 'rgba(0, 0, 0, 0)';
    const elements = [...document.querySelectorAll('body *')].filter(visible);
    const controls = elements.filter(e => e.matches('button,summary')).map(e => ({ id: e.id, text: e.textContent.trim().slice(0, 90), disabled: e.disabled || false, ...rect(e), outline: getComputedStyle(e).outline, background: getComputedStyle(e).backgroundColor }));
    const rows = [...document.querySelectorAll('.rank-item')].filter(visible);
    const rowStyle = rows.map(e => { const s = getComputedStyle(e); return { background: s.backgroundColor, border: [s.borderTopWidth,s.borderRightWidth,s.borderBottomWidth,s.borderLeftWidth], radius: s.borderRadius, shadow: s.boxShadow, ...rect(e) }; });
    const rankOverflow = rows.flatMap(row => [...row.querySelectorAll('*')].filter(visible).map(e => ({ id: e.id, class: e.className, ...rect(e), parent: rect(row) })).filter(r => r.x < r.parent.x - 1 || r.right > r.parent.right + 1));
    const clipping = elements.filter(e => e.matches('.rank-symbol,.rank-price,.rank-quote-time,.rank-pill') && (e.scrollWidth > e.clientWidth + 2 || getComputedStyle(e).textOverflow === 'ellipsis')).map(e => ({ class: e.className, text: e.textContent, client: e.clientWidth, scroll: e.scrollWidth, overflow: getComputedStyle(e).overflow, ...rect(e) }));
    const overflow = elements.filter(e => { const r = e.getBoundingClientRect(); return r.right > document.documentElement.clientWidth + 1 || r.left < -1; }).filter(e => !e.closest('.table-scroll') && !e.matches('.skip-link:not(:focus)')).map(e => ({ tag: e.tagName, id: e.id, class: e.className, text: e.textContent.slice(0, 60), ...rect(e) }));
    const boards = [...document.querySelectorAll('.ranking-board')].filter(visible).map(rect);
    const surfaces = elements.filter(e => e.matches('.config-section,.results-section,.ranking-board,.cards-grid > article')).map(e => { const s = getComputedStyle(e); return { id: e.id, class: e.className, background: s.backgroundColor, image: s.backgroundImage, border: s.borderColor, radius: s.borderRadius }; });
    return { width: document.documentElement.clientWidth, scroll: document.documentElement.scrollWidth, font: getComputedStyle(document.body).fontFamily, bodyBackground: getComputedStyle(document.body).backgroundColor, controls, rowStyle, rankOverflow, clipping, overflow, boards, surfaces, firstRank: rows[0] ? rect(rows[0]) : null, flatRows: rowStyle.every(s => (transparent(s.background) || s.background === 'rgb(255, 255, 255)') && parseFloat(s.border[0]) === 0 && parseFloat(s.border[1]) === 0 && parseFloat(s.border[3]) === 0 && parseFloat(s.radius) === 0 && s.shadow === 'none') };
  });
}
async function shots(p, result, name) {
  await p.evaluate(() => scrollTo(0, 0));
  for (const fullPage of [false, true]) {
    const file = `${name}-${fullPage ? 'full' : 'viewport'}.png`;
    await p.screenshot({ path: path.join(out, file), fullPage, animations: 'disabled' });
    (result.screenshots ||= []).push(file);
  }
}
async function finish(f, r) {
  r.unknown = f.unknown; r.page_errors = f.errors; r.console_errors = f.expectedHttpErrors ? f.console.filter(x => !/^Failed to load resource: the server responded with a status of (400|401|409|503)/.test(x)) : f.console;
  r.expected_http_console = f.expectedHttpErrors ? f.console.filter(x => /^Failed to load resource: the server responded with a status of (400|401|409|503)/.test(x)) : [];
  r.calls = f.calls.map(({ headers, ...c }) => c);
  if (r.unknown.length) (r.failures ||= []).push('Unexpected requests: ' + JSON.stringify(r.unknown));
  if (r.page_errors.length || r.console_errors.length) (r.failures ||= []).push('Unexpected console/page errors: ' + JSON.stringify([r.page_errors, r.console_errors]));
  r.pass = !(r.failures?.length || r.error);
  await f.context.close();
}
function check(r, condition, message, detail) { if (!condition) (r.failures ||= []).push(message + (detail === undefined ? '' : ': ' + JSON.stringify(detail))); }
async function business(name, fn, options) {
  test(name, async () => {
    const r = { name, kind: 'behavior' }; report.cases.push(r); let f;
    try { f = await fixture(options); await fn(f, r); } catch (e) { r.error = e.message; }
    finally { if (f) await finish(f, r); }
    assert.ok(r.pass, JSON.stringify(r));
  });
}

for (const width of [1280, 1920, 768, 390, 320]) for (const scale of [1, 2]) for (const stress of [false, true]) {
  const height = width <= 390 ? 844 : 900;
  test(`Unified monitor ${width}x${height} text ${scale * 100}% ${stress ? 'stress' : 'real-length'} symbols`, async () => {
    const r = { name: `${width}-${scale}-${stress ? 'stress' : 'real'}`, kind: 'visual', width, height, text_scale: scale, stress, geometry: [] }; report.cases.push(r);
    let f;
    try {
      f = await fixture({ width, height, stress }); const p = f.page;
      await p.click('#tab-extreme'); if (scale === 2) await text200(p);
      const details = p.locator('#extreme-threshold-details');
      check(r, await details.count() === 1 && !await details.isVisible(), 'threshold settings default collapsed');
      const source = p.locator('details#extreme-source-details');
      check(r, await source.count() === 1, 'source diagnostics use details#extreme-source-details');
      if (await source.count()) {
        check(r, !await source.evaluate(e => e.open), 'source diagnostics default collapsed');
        const diag = p.locator('#extreme-source-diagnostics');
        check(r, await diag.count() === 1 && await diag.evaluate(e => e.closest('details')?.id === 'extreme-source-details'), 'verbose receive diagnostics contained by source disclosure');
        const sourceSummary = source.locator(':scope > summary');
        await sourceSummary.focus(); await p.keyboard.press('Enter');
        check(r, await source.evaluate(e => e.open), 'keyboard Enter opens diagnostics');
        check(r, await diag.isVisible(), 'verbose diagnostics remain available on demand');
        await p.keyboard.press('Enter'); await p.evaluate(() => scrollTo(0,0));
      }
      check(r, await p.locator('#extreme-data-health').isVisible(), 'health summary visible outside closed details');
      check(r, await p.locator('#extreme-data-health').evaluate(e => !e.closest('details')), 'health warning never nested inside details');
      for (const id of ['extreme-notifications-toggle', 'extreme-threshold-toggle', 'extreme-status-badge', 'extreme-threshold-summary', 'reload-extreme-btn']) {
        check(r, await p.locator('#' + id).isVisible(), `${id} visible when settings collapsed`);
      }
      for (const id of ['extreme-toggle-btn-on','extreme-toggle-btn-off','save-extreme-btn','save-extreme-thresholds']) {
        check(r, !await p.locator('#' + id).isVisible(), `${id} hidden when settings collapsed`);
      }
      check(r, await p.locator('#extreme-gainers-list .rank-item').count() === 10 && await p.locator('#extreme-losers-list .rank-item').count() === 10, 'ten actual rendered rows per board');
      for (const [list, negative] of [['#extreme-gainers-list', false], ['#extreme-losers-list', true]]) {
        const rendered = await p.locator(list + ' .rank-symbol').allTextContents();
        check(r, JSON.stringify(rendered) === JSON.stringify(rankItems(stress, negative).map(i => i.symbol)), 'all complete symbols retained byte-for-byte', rendered);
      }
      const semanticStyles = await p.locator('.rank-pill,.rank-tag').evaluateAll(es => es.map(e => { const s = getComputedStyle(e); return { class: e.className, color: s.color, background: s.backgroundColor }; }));
      check(r, semanticStyles.every(s => s.background === 'rgba(0, 0, 0, 0)' || s.background === 'transparent' || s.background === 'rgb(255, 255, 255)' || (s.class.includes('rank-tag') && (() => { const rgb = s.background.match(/\d+/g)?.slice(0,3).map(Number); return rgb && Math.max(...rgb) - Math.min(...rgb) <= 12; })())), 'no green/red change chips or purple market tags', semanticStyles.slice(0, 8));
      check(r, semanticStyles.filter(s => s.class.includes('rank-pill positive')).every(s => { const c = s.color.match(/\d+/g).map(Number); return c[1] > c[0] && c[1] > c[2]; }) && semanticStyles.filter(s => s.class.includes('rank-pill negative')).every(s => { const c = s.color.match(/\d+/g).map(Number); return c[0] > c[1] && c[0] > c[2]; }), 'gain/loss numbers retain semantic green/red');
      const extreme = { tab: 'extreme', ...await geometry(p) }; r.geometry.push(extreme);
      if (scale === 1 && width === 1280) check(r, extreme.firstRank?.top < 560, '1280 first rank top < 560', extreme.firstRank);
      if (scale === 1 && width === 390) check(r, extreme.firstRank?.top < 740, '390 first rank top < 740', extreme.firstRank);
      if (width >= 1280) check(r, extreme.boards.length === 2 && Math.abs(extreme.boards[0].y - extreme.boards[1].y) < 2 && extreme.boards[1].x > extreme.boards[0].x, 'desktop dual boards share top baseline', extreme.boards);
      check(r, extreme.flatRows, 'data rows must not be individual bordered/background cards', extreme.rowStyle.slice(0, 1));
      check(r, extreme.rankOverflow.length === 0, 'rank contents stay within row', extreme.rankOverflow.slice(0, 4));
      check(r, extreme.clipping.length === 0, 'complete symbol, price, timestamp and change remain readable, never ellipsized', extreme.clipping.slice(0, 4));
      await shots(p, r, `${r.name}-extreme`);
      if ([320, 390, 1280].includes(width) && stress) {
        await p.getByRole('button', { name: '币安美股', exact: true }).click();
        await p.waitForSelector('#extreme-stock-table tbody tr');
        await openSettings(p);
        if (scale === 2) await text200(p);
        const stocks = { tab: 'stock-extreme', ...await geometry(p) }; r.geometry.push(stocks);
        check(r, stocks.scroll <= width && stocks.overflow.length === 0, 'stock market and directory stay within viewport', stocks.overflow.slice(0, 4));
        check(r, stocks.rankOverflow.length === 0 && stocks.clipping.length === 0, 'USD stock rankings remain fully legible', stocks.rankOverflow.slice(0, 4));
        check(r, stocks.controls.filter(c => ['save-extreme-thresholds', 'extreme-stock-prev', 'extreme-stock-next'].includes(c.id)).every(c => c.height >= 44), 'stock threshold and pagination actions have 44px targets');
        await shots(p, r, `${r.name}-stock-extreme`);
        await p.getByRole('button', { name: '币安数字货币', exact: true }).click();
        if (scale === 2) await text200(p);
      }
      // Keyboard disclosure and visible focus; no DOM-forced open for acceptance.
      if (await details.count()) {
        const summary = p.locator('#extreme-threshold-toggle');
        await summary.focus(); await p.keyboard.press('Space');
        check(r, await details.isVisible(), 'keyboard Space opens threshold details');
        const focus = await summary.evaluate(e => { const s = getComputedStyle(e); return { focused: document.activeElement === e, visible: e.matches(':focus-visible'), outline: s.outlineStyle, width: s.outlineWidth, shadow: s.boxShadow }; });
        check(r, focus.focused && focus.visible && (focus.outline !== 'none' && parseFloat(focus.width) > 0 || focus.shadow !== 'none'), 'visible keyboard focus ring', focus);
        check(r, await p.locator('.extreme-thresholds-grid input').evaluateAll(es => es.every(e => e.getClientRects().length && !e.disabled)), 'all four threshold inputs editable after disclosure');
        const expanded = await geometry(p); r.expanded_geometry = expanded;
        check(r, expanded.scroll <= width, 'expanded settings no document overflow', { scroll: expanded.scroll, width });
        await shots(p, r, `${r.name}-settings-open`);
        await summary.focus(); await p.keyboard.press('Space');
      }
      for (const tab of ['monitor', 'strategies', 'connections']) {
        await p.click('#tab-' + tab); if (scale === 2) await text200(p); await p.evaluate(() => scrollTo(0,0));
        r.geometry.push({ tab, ...await geometry(p) });
        await shots(p, r, `${r.name}-${tab}`);
      }
      for (const g of r.geometry) {
        check(r, g.scroll <= width, `${g.tab}: document width fits viewport`, { scroll: g.scroll, width });
        check(r, g.overflow.length === 0, `${g.tab}: no off-canvas content`, g.overflow.slice(0, 4));
        const small = g.controls.filter(b => b.height < 43.5 || b.width < 43.5);
        check(r, small.length === 0, `${g.tab}: every visible button/summary is >=44x44`, small);
        check(r, g.surfaces.every(s => s.image === 'none'), `${g.tab}: quiet solid monitor surfaces, no gradients`);
      }
      check(r, new Set(r.geometry.map(g => g.font)).size === 1, 'all four tabs share the system typeface');
      check(r, new Set(r.geometry.map(g => g.bodyBackground)).size === 1, 'all four tabs share a neutral canvas');
    } catch (e) { r.error = e.message; }
    finally { if (f) await finish(f, r); }
    assert.ok(r.pass, `${r.name}: ${JSON.stringify({ failures: r.failures, error: r.error })}`);
  });
}

business('Both markets open independent notification and threshold forms from compact setting buttons', async (f, r) => {
  const p = f.page;
  await p.click('#tab-extreme');
  for (const market of ['币安数字货币', '币安美股']) {
    await p.getByRole('button', { name: market, exact: true }).click();
    for (const [buttonId, fieldId, summaryId] of [['extreme-notifications-toggle', 'extreme-toggle-btn-on', 'extreme-status-badge'], ['extreme-threshold-toggle', 'extreme-thresh-5m', 'extreme-threshold-summary']]) {
      const button = p.locator('#' + buttonId);
      assert.equal(await p.locator('#' + summaryId).isVisible(), true);
      assert.equal(await p.locator('#' + fieldId).isVisible(), false);
      assert.equal(await button.getAttribute('aria-expanded', { timeout: 1000 }), 'false');
      assert.equal(await button.textContent(), '设置');
      await button.focus(); await button.press('Enter');
      assert.equal(await button.getAttribute('aria-expanded'), 'true');
      assert.equal(await p.locator('#' + fieldId).isVisible(), true);
      await button.click();
      assert.equal(await p.locator('#' + fieldId).isVisible(), false);
    }
  }
  assert.equal(f.calls.filter(c => c.method === 'POST').length, 0);
});

business('Extreme markets share rankings without blending spot, futures or USD stocks', async (f, r) => {
  const p = f.page;
  await p.click('#tab-extreme');
  const market = p.locator('#extreme-market-switch');
  assert.equal(await market.getByRole('button', { name: '币安数字货币' }).getAttribute('aria-pressed', { timeout: 1000 }), 'true');
  const gainers = p.locator('#extreme-gainers-list');
  assert.match(await gainers.textContent(), /BTCUSDT.*USDT/);
  assert.doesNotMatch(await gainers.textContent(), /合约/);
  await p.getByRole('button', { name: '合约 · USDⓈ-M USDT', exact: true }).click();
  assert.match(await gainers.textContent(), /ETHUSDT.*合约/);
  assert.doesNotMatch(await gainers.textContent(), /BTCUSDT/);
  await market.getByRole('button', { name: '币安美股' }).click();
  assert.match(await gainers.textContent(), /AAPL.*美股.*123\.45 USD/);
  assert.doesNotMatch(await gainers.textContent(), /USDT|合约/);
  assert.equal(await market.getByRole('button', { name: '币安美股' }).getAttribute('aria-pressed'), 'true');
  await p.getByRole('button', { name: '5分钟' }).click();
  assert.match(await gainers.textContent(), /AAPL.*\+4\.00%/);
  await market.getByRole('button', { name: '币安数字货币' }).click();
  assert.match(await gainers.textContent(), /ETHUSDT.*合约/);
  assert.equal(await p.getByRole('button', { name: '24小时' }).getAttribute('aria-pressed'), 'true');
});

business('Saved notify=false and 20/25/50/80 are preserved across reload; draft is not effective', async (f, r) => {
  const p = f.page;
  for (let i = 0; i < 2; i++) {
    await p.click('#tab-extreme');
    assert.deepEqual(await p.locator('.extreme-thresholds-grid input').evaluateAll(es => es.map(e => e.value)), ['20','25','50','80']);
    assert.match(await p.locator('#extreme-status-badge').textContent(), /已保存.*静音/);
    if (!i) { await p.reload(); await ready(p); }
  }
  await openSettings(p, 'notifications');
  await p.click('#extreme-toggle-btn-on');
  assert.match(await p.locator('#extreme-status-badge').textContent(), /已保存.*静音/);
  assert.match(await p.locator('#extreme-status-desc').textContent(), /未保存.*开启/);
  assert.equal(f.calls.filter(c => c.url === '/api/extreme-settings').length, 0);
  await shots(p, r, 'notify-unsaved-draft');
});

for (const readiness of [undefined, false, true]) business(`Stock notification indicator follows runtime readiness ${readiness}`, async (f, r) => {
  const p = f.page;
  f.stockAlertsReady = readiness;
  f.stored.dry_run = false;
  f.catalogConfigured = true;
  await p.reload(); await ready(p);
  await p.click('#tab-extreme');
  await p.getByRole('button', { name: '币安美股', exact: true }).click();
  assert.match(await p.locator('#extreme-status-badge').textContent(), /已保存.*静音/);
  assert.equal(await p.locator('#extreme-stock-alert-readiness').isVisible(), false);
  await openSettings(p, 'notifications');
  await p.click('#extreme-toggle-btn-on');
  await p.click('#save-extreme-btn');
  await p.waitForFunction(() => document.querySelector('#extreme-status-badge').textContent.includes('开启'));
  await refresh(p);
  if (readiness === true) {
    await p.waitForFunction(() => document.querySelector('#extreme-status-badge').classList.contains('success'));
    assert.doesNotMatch(await p.locator('#extreme-overview-notify').textContent(), /暂停/);
  } else {
    assert.match(await p.locator('#extreme-stock-alert-readiness').textContent(), readiness === undefined ? /当前暂停（状态未知）/ : /当前暂停.*记录功能不可用/);
    assert.match(await p.locator('#extreme-overview-notify').textContent(), /已保存.*开启.*暂停/);
  }
  assert.match(await p.locator('#extreme-gainers-list').textContent(), /AAPL.*USD/);
});

business('Extreme notification indicators pause on status 503 and dry-run and recover without requiring all stocks', async f => {
  const p = f.page;
  f.stored.dry_run = false;
  f.stored.extreme.notify_wechat = f.stored.stock_extreme.notify_wechat = true;
  f.stockAlertsReady = f.catalogConfigured = true;
  f.expectedHttpErrors = true;
  await p.reload(); await ready(p);
  await p.click('#tab-extreme');
  const market = p.locator('#extreme-market-switch');
  const badge = p.locator('#extreme-status-badge');
  const overview = p.locator('#extreme-overview-notify');
  const verifyBoth = async (cause) => {
    for (const name of ['币安数字货币', '币安美股']) {
      await market.getByRole('button', { name, exact: true }).click();
      if (!cause) await p.waitForFunction(() => document.querySelector('#extreme-status-badge').classList.contains('success'));
      assert.equal((await badge.getAttribute('class')).includes('success'), !cause);
      assert.match(await overview.textContent(), cause ?? /已保存.*开启.*运行端已启用/);
      assert.doesNotMatch(await overview.textContent(), /已接受|已送达/);
    }
  };
  await verifyBoth();
  f.offline = true; await refresh(p);
  await verifyBoth(/已保存.*开启.*当前暂停.*状态未知/);
  f.offline = false; f.runtimeDryRun = true; await refresh(p);
  await verifyBoth(/当前暂停.*运行端处于安全演练/);
  f.runtimeDryRun = false; f.stockDisconnected = true; await refresh(p);
  assert.match(await overview.textContent(), /当前暂停.*行情连接已断开/);
  assert.doesNotMatch(await badge.getAttribute('class'), /success/);
  f.stockDisconnected = false; await refresh(p);
  await verifyBoth();
});

business('Extreme stock readiness stays paused until a clear is read back', async f => {
  const p = f.page;
  f.stored.dry_run = false;
  f.stored.stock_extreme.notify_wechat = f.stockAlertsReady = f.catalogConfigured = true;
  await p.reload(); await ready(p);
  await p.click('#tab-extreme'); await p.click('[data-extreme-market="binance_stocks"]');
  const badge = p.locator('#extreme-status-badge');
  const overview = p.locator('#extreme-overview-notify');
  await badge.and(p.locator('.success')).waitFor();
  const gate = f.clearReadback = deferred();
  try {
    await p.click('#tab-connections'); await p.click('#binance-catalog-toggle');
    const readback = p.waitForRequest(req => req.url().endsWith(catalogPath) && req.method() === 'GET');
    await p.click('#binance-catalog-clear'); await readback;
    await p.click('#tab-extreme');
    assert.doesNotMatch(await badge.getAttribute('class'), /success/);
    assert.match(await overview.textContent(), /当前暂停.*状态未知/);
    gate.resolve();
    await p.waitForFunction(() => document.querySelector('#extreme-overview-notify').textContent.includes('未配置目录 Key'));
    assert.doesNotMatch(await badge.getAttribute('class'), /success/);
  } finally { gate.resolve(); }
}, { custom: async (call, f, route, json) => {
  if (call.url !== catalogPath || !f.clearReadback) return false;
  if (call.method === 'POST') {
    assert.deepEqual(JSON.parse(call.body), { revision: 'fixture-catalog', clear: true });
    f.catalogCleared = true;
  } else {
    if (!f.catalogCleared) return false;
    await f.clearReadback.promise;
  }
  await json({ revision: 'cleared-catalog', configured: false });
  return true;
} });

business('Extreme stock readiness rechecks the saved Key on its periodic poll', async f => {
  const p = f.page;
  f.stored.dry_run = false;
  f.stored.stock_extreme.notify_wechat = f.stockAlertsReady = f.catalogConfigured = true;
  await p.clock.install();
  await p.reload(); await ready(p);
  await p.click('#tab-extreme'); await p.click('[data-extreme-market="binance_stocks"]');
  const readyBadge = p.locator('#extreme-status-badge.success');
  const overview = p.locator('#extreme-overview-notify');
  await readyBadge.waitFor();
  f.catalogError = 'Binance Stocks directory rejected its API key';
  await refresh(p);
  assert.equal(await readyBadge.count(), 0);
  assert.match(await overview.textContent(), /当前暂停.*目录凭据不可用/);
  f.catalogError = 'Binance Stocks directory request failed';
  await refresh(p);
  await readyBadge.waitFor();
  assert.match(await p.locator('#extreme-data-health').textContent(), /目录更新失败/);
  await p.click('#extreme-threshold-toggle'); await p.fill('#extreme-thresh-5m', '19');
  // Another session clears the Key while the scanner still reports a live socket.
  f.catalogConfigured = false; f.catalogRevision = 'external-clear';
  await p.clock.fastForward(5000);
  await p.waitForFunction(() => document.querySelector('#extreme-overview-notify').textContent.includes('未配置目录 Key'));
  assert.equal(await readyBadge.count(), 0);
  assert.equal(await p.inputValue('#extreme-thresh-5m'), '19');
  assert.equal(f.calls.filter(c => c.method === 'POST').length, 0);
});

business('Extreme crypto readiness requires an active feed and the applied Telegram rules', async f => {
  const p = f.page;
  f.stored.dry_run = false;
  f.stored.extreme.notify_wechat = true;
  await p.reload(); await ready(p);
  await p.click('#tab-extreme');
  const readyBadge = p.locator('#extreme-status-badge.success');
  const overview = p.locator('#extreme-overview-notify');
  assert.equal(await readyBadge.count(), 1, 'legacy saved Webhook metadata is not part of the applied chat rules');
  f.disconnected = true; await refresh(p);
  assert.equal(await readyBadge.count(), 0);
  assert.match(await overview.textContent(), /当前暂停.*行情连接已断开/);
  f.futuresConnected = true; await refresh(p);
  assert.equal(await readyBadge.count(), 1);
  f.cryptoApplied = { cooldown: f.stored.extreme.cooldown + 1 };
  await refresh(p);
  assert.equal(await readyBadge.count(), 0);
  assert.match(await overview.textContent(), /当前暂停.*阈值或冷却.*不一致/);
  f.cryptoApplied = {}; await refresh(p);
  assert.equal(await readyBadge.count(), 1);
});

business('Stock directory paginates and distinguishes fresh, historical and unobserved listings', async (f, r) => {
  const p = f.page;
  await p.click('#tab-extreme');
  assert.equal(f.calls.filter(c => c.url === '/api/stock-extreme-symbols').length, 0);
  await p.getByRole('button', { name: '币安美股', exact: true }).click();
  await p.waitForSelector('#extreme-stock-table tbody tr');
  assert.match(await p.locator('#extreme-market-counts').textContent(), /目录 55.*新鲜 2.*历史 1/);
  const rows = p.locator('#extreme-stock-table tbody tr');
  assert.equal(await rows.count(), 50);
  assert.match(await rows.nth(0).textContent(), /AAPL.*123\.45 USD.*新鲜/);
  assert.match(await rows.nth(1).textContent(), /BRK\.B.*500 USD.*历史报价.*2026/);
  const historicalTime = rows.nth(1).locator('time');
  assert.equal(await historicalTime.getAttribute('datetime'), historicalQuoteTime);
  assert.equal(await historicalTime.innerText(), '2026-11-20 00:35:22.105 北京时间');
  assert.match(await rows.nth(2).textContent(), /LIST01.*尚无可用报价/);
  assert.doesNotMatch((await rows.allTextContents()).join(' '), /停牌/);
  await p.click('#extreme-stock-next');
  await p.waitForFunction(() => document.querySelector('#extreme-stock-page').textContent.includes('51–55'));
  assert.equal(await rows.count(), 5);
  assert.match(await rows.last().textContent(), /LIST53/);
  assert.equal(await p.locator('#extreme-stock-next').isDisabled(), true);
  await p.locator('#extreme-stock-search').fill('brk.b');
  await p.waitForFunction(() => document.querySelector('#extreme-stock-page').textContent.includes('1–1'));
  assert.equal(await rows.count(), 1);
  assert.match(await rows.first().textContent(), /BRK\.B/);
  assert.deepEqual(f.calls.filter(c => c.url === '/api/stock-extreme-symbols').slice(0, 3).map(c => c.query), [
    { q: '', offset: '0', limit: '50' }, { q: '', offset: '50', limit: '50' }, { q: 'brk.b', offset: '0', limit: '50' }
  ]);
  await p.locator('#extreme-stock-search').fill('not-listed');
  await p.waitForFunction(() => document.querySelector('#extreme-stock-list-message').textContent.includes('没有匹配'));
  assert.equal(await rows.count(), 0);
  await p.getByRole('button', { name: '币安数字货币', exact: true }).click();
  assert.equal(await p.locator('#extreme-stock-directory').isVisible(), false);
});

business('Independent extreme drafts save only their section and market after verified GET', async (f, r) => {
  const p = f.page; await p.click('#tab-extreme'); await openSettings(p);
  const postBodies = () => f.calls.filter(c => c.url === '/api/extreme-settings').map(c => JSON.parse(c.body));
  for (const [i, win] of thresholds.entries()) await p.fill('#extreme-thresh-' + win, String([21,26,51,81][i]));
  await p.click('#extreme-toggle-btn-on'); await p.click('#save-extreme-btn');
  await p.waitForFunction(() => document.querySelector('#extreme-message').textContent.includes('已保存'));
  assert.deepEqual(postBodies(), [{ revision: 'design-r1', market: 'binance', section: 'notifications', notify_wechat: true }]);
  assert.equal(f.stored.extreme.webhook_id, 'default');
  assert.match(await p.locator('#extreme-status-desc').textContent(), /仅 Telegram，不触发 Webhook/);
  assert.equal(f.stored.extreme.threshold_5m, 20);
  assert.match(await p.locator('#extreme-threshold-summary').textContent(), /已保存.*20%.*未保存草稿/);
  assert.equal(await p.inputValue('#extreme-thresh-5m'), '21');
  await p.locator('[data-extreme-market="binance_stocks"]').click(); await openSettings(p);
  assert.equal(await p.inputValue('#extreme-thresh-5m'), '8');
  assert.match(await p.locator('#extreme-status-badge').textContent(), /已保存.*静音/);
  await p.fill('#extreme-thresh-5m', '9'); await p.click('#extreme-toggle-btn-on');
  await p.click('#save-extreme-thresholds');
  await p.waitForFunction(() => document.querySelector('#extreme-threshold-message').textContent.includes('已保存'));
  assert.deepEqual(postBodies()[1], { revision: 'design-r2', market: 'binance_stocks', section: 'thresholds', threshold_5m: 9, threshold_1h: 25, threshold_4h: 50, threshold_24h: 80 });
  assert.equal(f.stored.stock_extreme.notify_wechat, false);
  assert.match(await p.locator('#extreme-status-desc').textContent(), /未保存.*开启/);
  await p.locator('[data-extreme-market="binance"]').click(); await openSettings(p);
  assert.equal(await p.inputValue('#extreme-thresh-5m'), '21');
  await p.click('#save-extreme-thresholds');
  await p.waitForFunction(() => document.querySelector('#extreme-threshold-message').textContent.includes('已保存'));
  const posts = f.calls.filter(c => c.url === '/api/extreme-settings'); assert.equal(posts.length, 3);
  assert.deepEqual(postBodies()[2], { revision: 'design-r3', market: 'binance', section: 'thresholds', threshold_5m: 21, threshold_1h: 26, threshold_4h: 51, threshold_24h: 81 });
  assert.equal(f.stored.extreme.webhook_id, 'default');
  assert.equal(f.stored.stock_extreme.webhook_id, '');
  for (const post of posts) {
    assert.equal(post.headers['x-csrf-token'], 'synthetic-design-csrf');
    assert.ok(f.calls.slice(f.calls.indexOf(post) + 1).some(c => c.url === '/api/settings' && c.method === 'GET'));
  }
  await p.locator('[data-extreme-market="binance_stocks"]').click();
  assert.equal(await p.evaluate(() => { const e = new Event('beforeunload', { cancelable: true }); dispatchEvent(e); return e.defaultPrevented; }), true);
  await openSettings(p, 'notifications');
  await p.click('#save-extreme-btn');
  await p.waitForFunction(() => document.querySelector('#extreme-message').textContent.includes('已保存'));
  assert.deepEqual(postBodies()[3], { revision: 'design-r4', market: 'binance_stocks', section: 'notifications', notify_wechat: true });
  assert.equal(await p.evaluate(() => { const e = new Event('beforeunload', { cancelable: true }); dispatchEvent(e); return e.defaultPrevented; }), false);
  await p.reload(); await ready(p); await p.click('#tab-extreme');
  assert.deepEqual(await p.locator('.extreme-thresholds-grid input').evaluateAll(es => es.map(e => e.value)), ['21','26','51','81']);
  assert.match(await p.locator('#extreme-status-badge').textContent(), /已保存.*开启/);
  await p.locator('[data-extreme-market="binance_stocks"]').click();
  assert.equal(await p.inputValue('#extreme-thresh-5m'), '9');
  assert.match(await p.locator('#extreme-status-badge').textContent(), /已保存.*开启/);
  r.payloads = postBodies(); await shots(p, r, 'threshold-verified-save');
});

for (const width of [1280, 390, 320]) {
  test(`Compact connection controls at ${width}px`, async () => {
    const r = { name: `connections-compact-${width}`, kind: 'behavior' }; report.cases.push(r);
    const confirmations = [];
    const f = await fixture({ width, dialog: d => { confirmations.push(d.message()); return d.dismiss(); }, custom: async (c, f, route, json) => {
      if (c.url === '/api/settings' && c.method === 'GET') {
        f.stored.poll_interval = '47s';
        await json(f.stored);
        return true;
      }
      if (c.url === '/api/status' && c.method === 'GET') {
        await json({ ...makeStatus(f), dry_run: false, poll_interval: '55s' });
        return true;
      }
      if (c.url !== '/api/binance-stocks-catalog' || c.method !== 'GET') return false;
      await json({ revision: 'configured-fixture', configured: true, symbol_count: 7959, checked_at: '2026-11-22T05:31:57Z', api_key_preview: 'Ab12⋯Cd34' });
      return true;
    } });
    try {
      const p = f.page;
      const toggle = p.getByRole('button', { name: '设置运行与轮询' });
      const catalog = p.getByRole('button', { name: '设置币安美股目录' });
      const saved = p.locator('#runtime-saved-summary');
      const preview = p.locator('#binance-catalog-key-preview');
      await p.click('#tab-connections');
      assert.equal(await toggle.count(), 1, 'one compact runtime control beside the connection heading');
      assert.equal(await toggle.evaluate(e => e.closest('.page-title-row').querySelector('h1')?.textContent), '连接设置');
      assert.match(await saved.textContent(), /安全演练.*47 秒/);
      for (const [control, editor] of [[toggle, 'runtime-section'], [catalog, 'binance-catalog-section']]) {
        assert.equal(await control.textContent(), '设置');
        assert.equal(await control.getAttribute('aria-expanded'), 'false');
        assert.equal(await control.getAttribute('aria-controls'), editor);
        assert.equal(await control.evaluate(e => e.closest('summary, a') || e.querySelector('button, input, a')), null);
      }
      for (const selector of ['#dry-run', '#poll-interval-amount', '#binance-catalog-key', '#binance-catalog-refresh']) {
        assert.equal(await p.locator(selector).isVisible(), false, selector);
      }
      await p.waitForFunction(() => document.querySelector('#binance-catalog-badge').textContent.includes('7959'));
      assert.equal(await p.locator('#binance-catalog-badge').isVisible(), true);
      assert.equal(await preview.textContent(), 'Ab12⋯Cd34');
      assert.ok(await preview.isVisible());
      if (width === 320) await text200(p);
      const settingsStyle = control => control.evaluate(e => {
        const s = getComputedStyle(e);
        return [s.color, s.backgroundColor, s.borderColor, s.fontSize, s.minHeight];
      });
      assert.deepEqual(await settingsStyle(toggle), await settingsStyle(catalog));
      assert.ok(await toggle.evaluate(e => {
        const [red, green, blue] = getComputedStyle(e).color.match(/\d+/g).map(Number);
        return blue > red && blue > green;
      }));
      for (const control of [toggle, catalog]) {
        const box = await control.boundingBox();
        assert.ok(box?.height >= 44, 'disclosure touch target must be at least 44px tall');
      }
      assert.equal((await geometry(p)).overflow.length, 0);
      await shots(p, r, `connections-folded-${width}`);
      await toggle.focus(); await toggle.press('Enter');
      assert.equal(await toggle.getAttribute('aria-expanded'), 'true');
      assert.equal(await p.locator('#dry-run').isVisible(), true);
      assert.equal(await p.locator('#poll-interval-amount').isVisible(), true);
      await p.locator('#dry-run').uncheck();
      assert.equal(await p.locator('#mode-warning').isVisible(), true);
      await p.fill('#poll-interval-amount', '0');
      assert.match(await saved.textContent(), /安全演练.*47 秒/, 'editor changes cannot update the saved summary');
      await toggle.click();
      assert.equal(await p.locator('#mode-warning').isVisible(), false);
      await p.click('#save-button');
      assert.equal(await toggle.getAttribute('aria-expanded'), 'true', 'invalid collapsed input must reopen');
      assert.equal(await p.locator('#poll-interval').getAttribute('aria-invalid'), 'true');
      assert.equal(await p.locator('#poll-interval').evaluate(e => e === document.activeElement), true);
      await p.fill('#poll-interval', '40s');
      await p.click('#tab-monitor'); await p.click('#tab-connections');
      assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
      await toggle.click();
      assert.equal(await p.inputValue('#poll-interval'), '40s', 'closing and navigating retain the runtime draft');
      await catalog.focus(); await catalog.press('Space');
      assert.equal(await catalog.getAttribute('aria-expanded'), 'true');
      assert.equal(await p.locator('#binance-catalog-key').isVisible(), true);
      assert.equal(await p.inputValue('#binance-catalog-key'), '');
      assert.equal(await p.locator('#binance-catalog-clear').isVisible(), true);
      await p.fill('#binance-catalog-key', 'draft');
      await catalog.click();
      assert.equal(await catalog.getAttribute('aria-expanded'), 'false');
      assert.equal(await p.locator('#binance-catalog-key').isVisible(), false);
      assert.equal(await preview.textContent(), 'Ab12⋯Cd34');
      assert.equal(await p.locator('#binance-catalog-badge').isVisible(), true);
      assert.equal(await p.locator('#binance-catalog-draft').isVisible(), true);
      assert.equal((await geometry(p)).overflow.length, 0);
      await catalog.click();
      assert.equal(await p.inputValue('#binance-catalog-key'), 'draft');
      await toggle.click();
      assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
      await p.click('#tab-monitor'); await p.click('#tab-connections');
      assert.equal(await catalog.getAttribute('aria-expanded'), 'false');
      await catalog.click();
      assert.equal(await p.inputValue('#binance-catalog-key'), 'draft');
      await p.click('#save-button');
      assert.equal(confirmations.length, 1);
      assert.match(confirmations[0], /正式通知配置.*Webhook.*电话/);
      assert.deepEqual(f.calls.filter(c => c.method !== 'GET'), [], 'layout, invalid form and dismissed live-mode warning must never write');
    } catch (e) { r.error = e.message; } finally { await finish(f, r); }
    assert.ok(r.pass, JSON.stringify(r));
  });
}

test('Catalog preview only displays an exact authenticated GET mask', async () => {
  const r = { name: 'catalog-preview-privacy', kind: 'behavior' }; report.cases.push(r);
  const completeKey = 'Ab12' + 'hiddenMiddleXY'.repeat(4) + 'Cd34';
  let response = { revision: 'configured-fixture', configured: true, symbol_count: 7959, checked_at: '2026-11-22T05:31:57Z', api_key_preview: 'Ab12⋯Cd34' };
  const f = await fixture({ custom: async (c, f, route, json) => {
    if (c.url !== '/api/binance-stocks-catalog' || c.method !== 'GET') return false;
    await json(response);
    return true;
  } });
  try {
    const p = f.page;
    const preview = p.locator('#binance-catalog-key-preview');
    const read = p.locator('#binance-catalog-refresh');
    await p.click('#tab-connections');
    await preview.waitFor({ state: 'visible' });
    assert.equal(await preview.textContent(), 'Ab12⋯Cd34');
    await p.click('#binance-catalog-toggle');
    for (const malformed of [completeKey, 'Ab12...Cd34', 'Ab12…Cd34', 'Ab12⋯Cd34\n', ' Ab12⋯Cd34', '<img src=x>', [], null, undefined]) {
      response = { ...response, api_key_preview: malformed };
      const readback = p.waitForResponse(x => x.url().endsWith('/api/binance-stocks-catalog'));
      await read.click();
      await readback;
      await preview.waitFor({ state: 'hidden' });
      assert.equal(await preview.textContent(), '');
      assert.match(await p.locator('#binance-catalog-badge').textContent(), /已配置 · 7959 个标的/);
      assert.equal(await p.inputValue('#binance-catalog-key'), '');
      assert.ok(!(await p.content()).includes(completeKey));
    }
    assert.deepEqual(f.calls.filter(c => c.method !== 'GET'), []);
  } catch (e) { r.error = e.message; } finally { await finish(f, r); }
  assert.ok(r.pass, JSON.stringify(r));
});

// Dedicated fixture construction supports request barriers without importing legacy suite.
test('Readback barrier, in-flight threshold edits, independent drafts and global save mutex', async () => {
  const r = { name: 'readback-mutex', kind: 'behavior' }; report.cases.push(r);
  let release; const gate = new Promise(resolve => { release = resolve; }); let held = false;
  const f = await fixture({ custom: async (c, f, route, json) => { if (c.url === '/api/settings' && c.method === 'GET' && f.calls.some(x => x.url === '/api/extreme-settings')) { held = true; await gate; await json(f.stored); return true; } } });
  try {
    const p = f.page; await p.click('#tab-connections');
    await p.getByRole('button', { name: '设置运行与轮询' }).click();
    // Use the actual structured duration editor; the canonical raw input is hidden.
    await p.selectOption('#poll-interval-unit', 's');
    await p.fill('#poll-interval-amount', '45');
    assert.equal(await p.inputValue('#poll-interval'), '45s');
    await p.click('#tab-extreme'); await openSettings(p); await p.click('#extreme-toggle-btn-on'); await p.click('#save-extreme-btn');
    for (let i = 0; i < 100 && !held; i++) await p.waitForTimeout(10); assert.equal(held, true);
    assert.doesNotMatch(await p.locator('#extreme-message').textContent(), /已保存/);
    assert.equal(await p.locator('#logout-button').isDisabled(), true); assert.equal(await p.locator('#reload-extreme-btn').isDisabled(), true);
    await p.fill('#extreme-thresh-5m', '99');
    await p.locator('#settings-form').dispatchEvent('submit');
    assert.equal(f.calls.filter(c => c.url === '/api/settings' && c.method === 'POST').length, 0);
    release(); await p.waitForFunction(() => document.querySelector('#extreme-message').textContent.includes('仍有独立草稿未保存'));
    assert.equal(await p.inputValue('#extreme-thresh-5m'), '99'); assert.equal(await p.inputValue('#poll-interval'), '45s');
    await p.click('#tab-connections'); await p.click('#tab-extreme'); assert.equal(await p.inputValue('#extreme-thresh-5m'), '99');
    r.payload = JSON.parse(f.calls.find(c => c.url === '/api/extreme-settings').body); assert.deepEqual(r.payload, { revision: 'design-r1', market: 'binance', section: 'notifications', notify_wechat: true });
  } catch (e) { r.error = e.message; } finally { release(); await finish(f, r); }
  assert.ok(r.pass, JSON.stringify(r));
});

for (const scenario of ['POST 401','POST 400','POST 409','POST 503','empty revision','numeric revision','readback 401','readback 503','unchanged revision','changed revision','threshold mismatch','other market mismatch','unrelated config mismatch','target flag mismatch','template mismatch','cooldown mismatch']) {
  test('Chromium revision / unknown-result fence: ' + scenario, async () => {
    const r = { name: scenario, kind: 'fence' }; report.cases.push(r);
    const f = await fixture({ custom: async (c, f, route, json) => {
      if (c.url === '/api/extreme-settings') {
        if (scenario.startsWith('POST ')) { await json({ error: 'Synthetic rejection' }, Number(scenario.slice(5))); return true; }
        if (scenario === 'empty revision' || scenario === 'numeric revision') { await json(scenario === 'empty revision' ? {} : { revision: 2 }); return true; }
      }
      if (c.url === '/api/settings' && c.method === 'GET' && f.calls.some(x => x.url === '/api/extreme-settings')) {
        if (scenario.startsWith('readback ')) { await json({ error: 'Synthetic readback failure' }, Number(scenario.slice(9))); return true; }
        const read = structuredClone(f.stored);
        if (scenario === 'unchanged revision') { read.revision = 'design-r1'; read.extreme.notify_wechat = false; }
        if (scenario === 'changed revision') read.revision = 'design-r-concurrent';
        if (scenario === 'threshold mismatch') read.extreme.threshold_1h = 77;
        if (scenario === 'other market mismatch') read.stock_extreme.threshold_1h = 77;
        if (scenario === 'unrelated config mismatch') read.poll_interval = '60s';
        if (scenario === 'target flag mismatch') read.webhooks[0].configured = false;
        if (scenario === 'template mismatch') read.templates[0].name = 'Synthetic concurrent rename';
        if (scenario === 'cooldown mismatch') read.extreme.cooldown = 1;
        await json(read); return true;
      }
    } }); f.expectedHttpErrors = true;
    try {
      const p = f.page; await p.click('#tab-extreme'); await openSettings(p, 'notifications'); await p.click('#extreme-toggle-btn-on'); await p.click('#save-extreme-btn');
      if (scenario.endsWith('401')) { await p.waitForSelector('#login-view:not([hidden])'); assert.equal(await p.locator('#configuration-slot > *').count(), 0); }
      else if (scenario === 'POST 400') { await p.waitForFunction(() => document.querySelector('#extreme-message').textContent.includes('未保存：')); assert.equal(await p.locator('#save-extreme-btn').isDisabled(), false); }
      else {
        await p.waitForFunction(() => document.querySelector('#extreme-message').textContent.includes('暂不重复'));
        assert.equal(await p.locator('#save-extreme-btn').isDisabled(), true);
        assert.equal(await p.locator('#extreme-toggle-btn-on').getAttribute('aria-pressed'), 'true');
        assert.match(await p.locator('#revision-label').textContent(), /design-r1/);
        await p.locator('#save-extreme-btn').dispatchEvent('click'); await p.waitForTimeout(25);
      }
      assert.equal(f.calls.filter(c => c.url === '/api/extreme-settings').length, 1);
    } catch (e) { r.error = e.message; } finally { await finish(f, r); }
    assert.ok(r.pass, JSON.stringify(r));
  });
}

test('Chromium epoch fence ignores late old-session POST after session restoration', async () => {
  const r = { name: 'epoch-fence', kind: 'fence' }; report.cases.push(r);
  let release; const gate = new Promise(resolve => { release = resolve; });
  const f = await fixture({ custom: async (c, f, route, json) => { if (c.url === '/api/extreme-settings') { if (f.calls.filter(x => x.url === c.url).length === 1) { await gate; await json({ revision: 'late-old-session' }); } else await json({ error: 'Synthetic conflict' }, 409); return true; } } }); f.expectedHttpErrors = true;
  try {
    const p = f.page; await p.click('#tab-extreme'); await openSettings(p, 'notifications'); await p.click('#extreme-toggle-btn-on'); await p.click('#save-extreme-btn');
    f.expired = true; await p.locator('#refresh-status').evaluate(e => e.click()); await p.waitForSelector('#login-view:not([hidden])');
    assert.equal(await p.locator('#configuration-slot > *').count(), 0);
    f.expired = false; await p.locator('#session-retry').dispatchEvent('click'); await ready(p);
    release(); await p.waitForTimeout(75); assert.match(await p.locator('#revision-label').textContent(), /design-r1/);
    await p.click('#tab-extreme'); await openSettings(p, 'notifications'); await p.click('#extreme-toggle-btn-on'); await p.click('#save-extreme-btn');
    await p.waitForFunction(() => document.querySelector('#extreme-message').textContent.includes('暂不重复'));
    const posts = f.calls.filter(c => c.url === '/api/extreme-settings'); assert.equal(posts.length, 2); assert.equal(JSON.parse(posts[1].body).revision, 'design-r1');
  } catch (e) { r.error = e.message; } finally { release(); await finish(f, r); }
  assert.ok(r.pass, JSON.stringify(r));
});

for (const health of ['disconnected','stale','offline','stale-disconnected']) business('Visible external warning with diagnostics folded: ' + health, async (f, r) => {
  const p = f.page; await p.click('#tab-extreme');
  if (health === 'stale-disconnected') { f.stale = true; f.disconnected = true; } else f[health] = true;
  f.expectedHttpErrors = health === 'offline';
  await p.locator('#refresh-status').evaluate(e => e.click());
  await p.waitForFunction(() => document.querySelector('#extreme-data-health').classList.contains('warning'));
  const warning = p.locator('#extreme-data-health'); assert.equal(await warning.isVisible(), true); assert.equal(await warning.evaluate(e => !!e.closest('details')), false);
  const source = p.locator('#extreme-source-details');
  assert.equal(await source.count(), 1); assert.equal(await source.evaluate(e => e.open), false);
  assert.match(await warning.textContent(), health === 'offline' ? /读取失败/ : health === 'stale' || health === 'stale-disconnected' ? /过期|陈旧/ : /断开|断线/);
  if (health === 'stale-disconnected') {
    assert.match(await warning.textContent(), /合约.*断开/);
    assert.match(await warning.textContent(), /过期交易对：42/);
  }
  await shots(p, r, 'health-' + health);
});

for (const width of [1280, 390, 320]) test(`Warm honest empty boards ${width}`, async () => {
  const r = { name: 'empty-' + width, kind: 'empty' }; report.cases.push(r);
  const f = await fixture({ width, height: 844, empty: true });
  try {
    const p = f.page; await p.click('#tab-extreme');
    assert.equal(await p.locator('.rank-item').count(), 0);
    const copy = await p.locator('#extreme-gainers-empty,#extreme-losers-empty').allTextContents();
    assert.equal(copy.length, 2); assert.ok(copy.every(t => /暂无|等待|收集|积累/.test(t) && !/出错|失败|错误/.test(t)));
    r.copy = copy; const g = await geometry(p); assert.ok(g.scroll <= width); await shots(p, r, 'empty-' + width);
  } catch (e) { r.error = e.message; } finally { await finish(f, r); }
  assert.ok(r.pass, JSON.stringify(r));
});
