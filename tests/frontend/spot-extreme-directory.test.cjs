'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { createServer } = require('node:http');
const path = require('node:path');
const { test } = require('node:test');
const { JSDOM, VirtualConsole } = require('jsdom');

const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const html = fs.readFileSync(path.join(assets, 'index.html'), 'utf8');
const script = fs.readFileSync(path.join(assets, 'app.js'), 'utf8');
const catalogAt = '2026-11-19T16:00:00.123456789Z';
const quoteTime = '2026-11-19T11:01:02.0700-05:00';
const fresh = { symbol: 'ETHBTC', base_asset: 'ETH', quote_asset: 'BTC', state: 'fresh', price: 0.0321, quote_time: quoteTime };
const historical = { symbol: 'BNBUSDC', base_asset: 'BNB', quote_asset: 'USDC', state: 'historical', price: 401.2, quote_time: catalogAt };
const unavailable = { symbol: '示例EUR', base_asset: '示例', quote_asset: 'EUR', state: 'unavailable' };
const settings = {
  revision: 'fixture', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s',
  markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: [], strategies: [] } },
};
const directoryPage = (items, extra = {}) => ({ items, total: items.length, catalog_at: catalogAt, ...extra });
const reply = (body, status = 200) => ({ ok: status === 200, status, json: async () => structuredClone(body) });
const spotTab = '[data-extreme-crypto="binance"]';
const futuresTab = '[data-extreme-crypto="binance_futures"]';
const stocksTab = '[data-extreme-market="binance_stocks"]';
const cryptoTab = '[data-extreme-market="binance"]';
const spotDirectory = '#extreme-spot-directory';
const spotMessage = '#extreme-spot-list-message';
const spotSearch = '#extreme-spot-search';
const rowsOf = document => [...document.querySelectorAll('#extreme-spot-table tbody tr')];
const pause = (ms = 0) => new Promise(resolve => setTimeout(resolve, ms));
const deferred = () => { let finish; const response = new Promise(resolve => { finish = resolve; }); return { response, finish }; };
const search = ($, w, text) => { $(spotSearch).value = text; $(spotSearch).dispatchEvent(new w.Event('input', { bubbles: true })); };
async function until(condition, name) {
  const deadline = performance.now() + 2000;
  while (!condition() && performance.now() < deadline) await pause(5);
  assert.ok(condition(), `Timed out waiting for ${name}`);
}

async function boot(t, { spot = () => reply(directoryPage([fresh, historical, unavailable])), status = () => reply({ running: true, dry_run: true }) } = {}) {
  const errors = [], unexpected = [], reads = [];
  const console = new VirtualConsole();
  console.on('jsdomError', error => errors.push(error.message));
  const dom = new JSDOM(html, { url: 'https://spot.fixture.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole: console });
  const w = dom.window, $ = selector => w.document.querySelector(selector);
  let authenticated = true;
  t.after(async () => { await pause(); w.close(); assert.deepEqual(unexpected, []); assert.deepEqual(errors, []); });
  w.fetch = async (url, options) => {
    const { method } = options;
    const target = new URL(url, w.location.href);
    if (target.origin === w.location.origin) {
      if (method === 'GET') {
        switch (target.pathname) {
          case '/api/session': return authenticated ? reply({ csrf: 'fixture' }) : reply({}, 401);
          case '/api/status': return status();
          case '/api/settings': return reply(settings);
          case '/api/binance-stocks-catalog': return reply({ revision: 'catalog', configured: false });
          case '/api/webhook/status': return reply({ configured: false, dry_run: true, revision: 'fixture' });
          case '/api/stock-extreme-symbols': return reply(directoryPage([]));
          case '/api/spot-extreme-symbols': reads.push(target); return spot(target.searchParams, options);
        }
      } else if (method === 'POST' && target.pathname === '/api/logout') {
        authenticated = false;
        return reply({});
      } else if (method === 'POST' && target.pathname === '/api/login') {
        authenticated = true;
        return reply({ csrf: 'fixture-relogin' });
      }
    }
    unexpected.push(`${method} ${target.href}`);
    return reply({}, 404);
  };
  w.eval(script);
  await until(() => $('#status-updated')?.textContent.startsWith('状态读取于'), 'initial status');
  return { $, w, reads, rows: () => rowsOf(w.document) };
}

test('the all-quote Binance Spot directory is last and only shown on Extreme → USDT 现货', async t => {
  const { $, w, reads, rows } = await boot(t);
  assert.equal(reads.length, 0);
  $('#tab-extreme').click();
  assert.ok($(spotDirectory), 'missing the separate Binance Spot directory');
  assert.equal($(spotDirectory).hidden, false);
  assert.equal($('#extreme-panel').lastElementChild, $(spotDirectory));
  assert.match($(spotDirectory).textContent, /币安现货目录.*全部计价币种.*USDT.*榜单/s);
  assert.deepEqual([...reads[0].searchParams], [['q', ''], ['offset', '0'], ['limit', '50']]);
  await until(() => rows().length === 3, 'three quote states');
  assert.deepEqual(rows().map(row => [...row.cells].slice(0, 3).map(cell => cell.textContent)), [
    ['ETHBTC', '0.0321 BTC', '最新报价'], ['BNBUSDC', '401.2 USDC', '历史报价'], ['示例EUR', '— EUR', '尚无可用报价'],
  ]);
  const time = rows()[0].querySelector('time');
  assert.equal(time.getAttribute('datetime'), quoteTime);
  assert.equal(time.textContent, '2026-11-20 00:01:02.0700 北京时间');
  assert.match($('#extreme-spot-table thead').textContent, /报价源时间/);
  assert.doesNotMatch($(spotDirectory).textContent, /成交时间/);
  assert.equal(rows()[2].querySelector('time'), null);
  const ids = [...w.document.querySelectorAll('[id]')].map(e => e.id);
  assert.equal(ids.length, new Set(ids).size);
  assert.equal($(spotSearch).form.id, 'extreme-form');
  assert.equal(w.document.querySelectorAll('[style], [onclick]').length, 0);
  $(futuresTab).click();
  assert.equal($(spotDirectory).hidden, true);
  $(stocksTab).click();
  assert.equal($(spotDirectory).hidden, true);
  $(cryptoTab).click();
  assert.equal($(spotDirectory).hidden, true, 'future selection remains selected');
  $('#tab-monitor').click();
  assert.equal(reads.length, 1, 'hidden market and tab surfaces make no Spot requests');
  $('#tab-extreme').click();
  $(spotTab).click();
  assert.equal($(spotDirectory).hidden, false);
  assert.equal(reads.length, 2);
});

test('Spot pagination and a debounced Unicode search use bounded GETs', async t => {
  const source = Array.from({ length: 52 }, (_, i) => ({ ...fresh, symbol: `COIN${i}BTC` }));
  const query = '锚/币 +&';
  const { $, w, reads, rows } = await boot(t, { spot: params => {
    const offset = Number(params.get('offset')), limit = Number(params.get('limit'));
    return reply(params.get('q') === query ? directoryPage([]) : directoryPage(source.slice(offset, offset + limit), { total: source.length }));
  } });
  $('#tab-extreme').click();
  await until(() => rows().length === 50, '50 results on page one');
  assert.match($('#extreme-spot-page').textContent, /1–50 \/ 52/);
  assert.equal($('#extreme-spot-prev').disabled, true);
  $('#extreme-spot-next').click();
  await until(() => rows()[0]?.cells[0].textContent === 'COIN50BTC', 'page two');
  assert.equal(rows().length, 2);
  assert.match($('#extreme-spot-page').textContent, /51–52 \/ 52/);
  assert.equal($('#extreme-spot-next').disabled, true);
  $('#extreme-spot-prev').click();
  await until(() => rows().length === 50, 'page one after Previous');
  search($, w, '锚');
  search($, w, `  ${query}  `);
  assert.equal(reads.length, 3, 'no immediate reads on intermediate input');
  await until(() => $(spotMessage).textContent.includes('没有匹配'), 'empty searched page');
  assert.equal(reads.length, 4);
  assert.deepEqual([...reads[3].searchParams], [['q', query], ['offset', '0'], ['limit', '50']]);
  assert.deepEqual(reads.slice(0, 3).map(url => url.searchParams.get('offset')), ['0', '50', '0']);
  assert.match(reads[3].search, /%26/);
  assert.equal(rows().length, 0);
  assert.equal($('#extreme-spot-table').hidden, true);
});

test('the Spot search enforces the server UTF-8 byte limit without truncating a query', async t => {
  const { $, w, reads } = await boot(t);
  $('#tab-extreme').click();
  const tooLong = '币'.repeat(43);
  search($, w, tooLong);
  $(spotSearch).dispatchEvent(new w.KeyboardEvent('keydown', { key: 'Enter', cancelable: true, bubbles: true }));
  assert.equal(reads.length, 1, 'the server must not receive an oversized query');
  assert.equal($(spotSearch).value, tooLong);
  assert.match($(spotMessage).textContent, /最多 128 字节/);
  const withinLimit = `${'币'.repeat(42)}EU`;
  search($, w, withinLimit);
  await until(() => reads.length === 2, 'maximum-size UTF-8 search');
  assert.equal(reads[1].searchParams.get('q'), withinLimit);
});

test('a failed Spot read keeps the prior results explicitly marked as last-read', async t => {
  const { $, w, rows } = await boot(t, { spot: params => params.get('q') ? reply({ error: 'raw upstream text' }, 503) : reply(directoryPage([fresh, historical])) });
  $('#tab-extreme').click();
  await until(() => rows()[0]?.cells[2].textContent === '最新报价', 'fresh initial page');
  search($, w, 'new query');
  assert.match($(spotMessage).textContent, /正在读取/);
  await until(() => $(spotMessage).textContent.includes('读取失败'), 'read failure');
  assert.match($(spotMessage).textContent, /上次读取/);
  assert.doesNotMatch($(spotDirectory).textContent, /raw upstream text/);
  assert.equal(rows().length, 2);
  assert.deepEqual(rows().map(row => row.cells[2].textContent), ['上次读取 · 非实时', '历史报价']);
  assert.equal(rows()[0].querySelector('time').getAttribute('datetime'), quoteTime);
  assert.match($('#extreme-spot-page').textContent, /上次读取.*1–2 \/ 2/);
});

test('leaving Spot aborts its pending fetch on the wire', async t => {
  let received = false, closed = false, signal;
  const server = createServer((req, res) => {
    received = true;
    res.on('close', () => { closed = true; });
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise(resolve => { server.close(resolve); server.closeAllConnections(); }));
  const { $, w } = await boot(t, { spot: (_params, options) => {
    signal = options.signal;
    return fetch(`http://127.0.0.1:${server.address().port}/spot`, options);
  } });
  // Use the native signal brand required by Node's real fetch.
  w.AbortController = AbortController;
  $('#tab-extreme').click();
  await until(() => received, 'pending Spot request on loopback');
  assert.equal(signal.aborted, false);
  $(futuresTab).click();
  assert.equal(signal.aborted, true, 'futures selection must abort the signal passed to fetch');
  await until(() => closed, 'aborted loopback response closed');
});

test('leaving Spot invalidates in-flight reads and cancels hidden debounces', async t => {
  const requests = [];
  const { $, w, reads, rows } = await boot(t, { spot: (_params, { signal }) => { const next = deferred(); requests.push({ ...next, signal }); return next.response; } });
  $('#tab-extreme').click();
  $(futuresTab).click();
  $(spotTab).click();
  assert.equal(reads.length, 2, 'returning from futures starts a new read even when the old one is unsettled');
  requests[1].finish(reply(directoryPage([historical])));
  await until(() => rows()[0]?.cells[0].textContent === historical.symbol, 'post-futures page');
  requests[0].finish(reply(directoryPage([fresh])));
  await pause();
  assert.equal(rows()[0]?.cells[0].textContent, historical.symbol);

  search($, w, 'abc');
  $('#tab-monitor').click();
  await pause(230);
  assert.equal(reads.length, 2, 'a pending search must not read outside Extreme');
  $('#tab-extreme').click();
  assert.equal(reads[2].searchParams.get('q'), 'abc');
  $(stocksTab).click();
  $(cryptoTab).click();
  assert.equal(reads.length, 4);
  requests[3].finish(reply(directoryPage([fresh])));
  await until(() => rows()[0]?.cells[0].textContent === fresh.symbol, 'post-stocks page');
  requests[2].finish(reply({}, 401));
  await pause();
  assert.equal($('#login-view').hidden, true, 'a hidden request cannot log out the current view');

  search($, w, 'fast');
  $(spotSearch).dispatchEvent(new w.KeyboardEvent('keydown', { key: 'Enter', cancelable: true, bubbles: true }));
  assert.equal(reads.length, 5);
  search($, w, 'new');
  assert.equal(requests[4].signal.aborted, true, 'new input cancels the old fetch before its debounce fires');
  requests[4].finish(reply(directoryPage([historical])));
  await until(() => reads.length === 6, 'new debounced request');
  assert.equal(rows()[0]?.cells[0].textContent, fresh.symbol, 'search input invalidates an older reply before its debounce fires');
  requests[5].finish(reply(directoryPage([])));
  await until(() => rows().length === 0, 'cleared results from the current query');
});

test('Spot state and request identity do not cross an authenticated session reset', async t => {
  const requests = [];
  const { $, w, reads, rows } = await boot(t, { spot: (_params, { signal }) => { const next = deferred(); requests.push({ ...next, signal }); return next.response; } });
  $('#tab-extreme').click();
  search($, w, 'previous session');
  $(spotSearch).dispatchEvent(new w.KeyboardEvent('keydown', { key: 'Enter', cancelable: true, bubbles: true }));
  $('#logout-button').click();
  assert.equal(requests[1].signal.aborted, true, 'logout cancels the active fetch immediately');
  await until(() => !$('#login-view').hidden, 'logout readback');
  $('#username').value = 'fixture';
  $('#password').value = 'fixture';
  $('#login-form').dispatchEvent(new w.Event('submit', { bubbles: true, cancelable: true }));
  await until(() => $('#status-updated')?.textContent.startsWith('状态读取于'), 'login readback');
  $('#tab-extreme').click();
  assert.equal(reads.length, 3);
  assert.equal(reads[2].searchParams.get('q'), '');
  requests[2].finish(reply(directoryPage([unavailable])));
  await until(() => rows()[0]?.cells[0].textContent === unavailable.symbol, 'current session page');
  requests[1].finish(reply(directoryPage([fresh])));
  requests[0].finish(reply({}, 401));
  await pause();
  assert.equal(rows()[0]?.cells[0].textContent, unavailable.symbol);
  assert.equal($('#login-view').hidden, true);
});

test('reactivating a suspended tab keeps Spot rows last-read until the resumed request succeeds', async t => {
  const interrupted = deferred(), statusOnResume = deferred(), spotOnResume = deferred();
  const okStatus = reply({ running: true, dry_run: true });
  let status = okStatus;
  const requests = [];
  const { $, w, rows } = await boot(t, {
    status: () => status,
    spot: (_params, { signal }) => {
      requests.push(signal);
      return [reply(directoryPage([fresh, historical])), interrupted.response, spotOnResume.response][requests.length - 1];
    },
  });
  $('#tab-extreme').click();
  await until(() => rows()[0]?.cells[2].textContent === '最新报价', 'fresh initial Spot rows');
  $('#refresh-status').click();
  await until(() => requests.length === 2 && !$('#refresh-status').disabled, 'pending Spot poll before suspension');

  let hidden = false;
  Object.defineProperty(w.document, 'hidden', { get: () => hidden });
  const visibilityChange = value => {
    hidden = value;
    w.document.dispatchEvent(new w.Event('visibilitychange'));
  };
  visibilityChange(true);
  status = statusOnResume.response;
  visibilityChange(false);
  assert.equal($('#refresh-status').disabled, true, 'status read is pending on resume');
  assert.equal(requests.length, 2);
  assert.deepEqual(rows().map(row => row.cells[2].textContent), ['上次读取 · 非实时', '历史报价']);
  assert.match($('#extreme-spot-page').textContent, /上次读取.*1–2 \/ 2/);
  assert.equal(rows()[0].querySelector('time').getAttribute('datetime'), quoteTime);

  assert.equal(requests[1].aborted, true, 'suspension aborts the older fetch');
  statusOnResume.finish(okStatus);
  await until(() => requests.length === 3, 'pending Spot read on resume');
  interrupted.finish(reply(directoryPage([unavailable])));
  await pause();
  assert.equal(rows()[0].cells[0].textContent, fresh.symbol);
  assert.equal(rows()[0].cells[2].textContent, '上次读取 · 非实时');

  spotOnResume.finish(reply(directoryPage([{ ...fresh, price: 0.04 }])));
  await until(() => rows()[0]?.cells[2].textContent === '最新报价', 'fresh Spot rows after resume');
  assert.equal(rows()[0].cells[1].textContent, '0.04 BTC');
  assert.doesNotMatch($('#extreme-spot-page').textContent, /上次读取/);
});

test('the visible directory updates with the status refresh and distinguishes catalog refresh failures', async t => {
  let page = { total: 0, items: [] };
  const { $, w, reads, rows } = await boot(t, { spot: () => reply(page) });
  $('#tab-extreme').click();
  await until(() => $(spotMessage).textContent.includes('尚未取得'), 'catalog pending');
  assert.equal(rows().length, 0);

  const quote = { ...fresh, price: 0.00000000000000012 };
  page = directoryPage([quote], { catalog_error: 'upstream implementation detail' });
  $('#refresh-status').click();
  await until(() => rows().length === 1, 'status refresh reads the visible Spot page');
  assert.notEqual(rows()[0].cells[1].textContent, '0 BTC', 'small positive prices are not rounded to zero');
  assert.equal(rows()[0].cells[2].textContent, '最新报价', 'catalog refresh failure does not invalidate a valid quote');
  assert.match($(spotMessage).textContent, /目录更新失败.*上次成功/);
  assert.doesNotMatch($(spotMessage).textContent, /upstream implementation detail/);
  const catalogTime = $('#extreme-spot-catalog time');
  assert.equal(catalogTime.getAttribute('datetime'), catalogAt);
  assert.equal(catalogTime.textContent, '2026-11-20 00:00:00.123456789 北京时间');

  page = directoryPage([{ ...quote, quote_time: '2026-11-20T00:00:00' }]);
  $('#refresh-status').click();
  await until(() => rows()[0]?.cells[3].textContent === '时间无效', 'invalid timestamp does not invent a source time');
  assert.equal($(spotMessage).hidden, true);
  $(futuresTab).click();
  $('#refresh-status').click();
  await until(() => !$('#refresh-status').disabled, 'hidden status refresh');
  assert.equal(reads.length, 3, 'the status refresh does not read the hidden Spot directory');
});

test('a search with no confirmed catalog does not claim no matches', async t => {
  const { $, w, rows } = await boot(t, { spot: () => reply({ total: 0, items: [], catalog_error: 'no catalog available' }) });
  $('#tab-extreme').click();
  search($, w, 'ETH');
  await until(() => $(spotMessage).textContent.includes('失败'), 'catalog failure after search');
  assert.match($(spotMessage).textContent, /尚未取得.*目录.*失败/);
  assert.doesNotMatch($(spotMessage).textContent, /没有匹配/);
  assert.equal(rows().length, 0);
  assert.equal($('#extreme-spot-page').textContent, '', 'no catalog cannot substantiate a count of zero');
  assert.equal($('#extreme-spot-catalog').hidden, true);
});
