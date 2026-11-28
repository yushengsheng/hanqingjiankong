'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { JSDOM, VirtualConsole } = require('jsdom');

const assets = join(__dirname, '../../internal/webpanel/assets');
async function openDirectory(t, reply) {
  const errors = [];
  const vc = new VirtualConsole();
  vc.on('jsdomError', error => errors.push(error.message));
  const dom = new JSDOM(readFileSync(join(assets, 'index.html'), 'utf8'), { url: 'https://panel.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole: vc });
  t.after(() => dom.window.close());
  const config = { enabled: true, notify_wechat: false, threshold_5m: 10, threshold_1h: 20, threshold_4h: 30, threshold_24h: 50, cooldown: 14400000000000 };
  const opts = { revision: 'test', dry_run: true, poll_interval: '30s', equity_source: 'binance_stocks', markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: [], strategies: [] } }, alerts: [], webhooks: [], templates: [], extreme: config, stock_extreme: config };
  const paths = { '/api/session': { csrf: 'fixture' }, '/api/settings': opts, '/api/webhook/status': { revision: 'test', configured: false, dry_run: true }, '/api/binance-stocks-catalog': { revision: 'test', configured: false }, '/api/status': { running: true, dry_run: true } };
  const { window } = dom;
  let loaded = false;
  let expire = false;
  window.fetch = async (url, init = {}) => {
    assert.equal(init.method || 'GET', 'GET');
    const u = new URL(url, 'https://panel.test/');
    assert.equal(u.origin, 'https://panel.test');
    let body;
    if (expire && u.pathname === '/api/stock-extreme-symbols') return { ok: false, status: 401, json: async () => ({ error: 'session expired' }) };
    if (u.pathname === '/api/stock-extreme-symbols') { loaded = true; body = reply; }
    else {
      assert.ok(Object.hasOwn(paths, url), `unexpected route ${url}`);
      body = paths[url];
    }
    return { ok: true, status: 200, json: async () => structuredClone(body) };
  };
  window.eval(readFileSync(join(assets, 'app.js'), 'utf8'));
  const $ = selector => window.document.querySelector(selector);
  const until = async (check, description) => {
    for (let i = 0; i < 200; i++) {
      if (check()) return;
      await new Promise(resolve => setTimeout(resolve, 10));
    }
    assert.fail(`did not reach ${description}`);
  };
  await until(() => !$('#app-view')?.hidden && !$('#settings-fields')?.disabled, 'settings rendered');
  $('#tab-extreme').click();
  $('[data-extreme-market="binance_stocks"]').click();
  await until(() => loaded && $('#extreme-stock-table tbody tr'), 'directory rows');
  assert.deepEqual(errors, []);
  $.expireDirectorySession = async () => {
    expire = true;
    const search = $('#extreme-stock-search');
    search.value = 'AAPL';
    search.dispatchEvent(new window.Event('input', { bubbles: true }));
    await until(() => !$('#login-view').hidden, 'expired login');
  };
  return $;
}

const row = symbol => ({ symbol, state: 'unavailable' });

test('market cap directory identifies server ranking and uses USD without hiding unvalued symbols', async t => {
  const $ = await openDirectory(t, { total: 3, items: [
    { ...row('ZZZ'), market_cap_usd: 1250000000000 }, { ...row('AAA'), market_cap_usd: 250000000 }, row('ETF'),
  ], market_cap_at: '2026-11-19T18:36:22Z', market_cap_count: 2, market_cap_source: 'Licensed fixture' });
  const rows = [...$('#extreme-stock-table tbody').rows];
  assert.deepEqual(rows.map(r => r.querySelector('th').firstElementChild?.textContent || r.querySelector('th').textContent), ['ZZZ', 'AAA', 'ETF']);
  assert.match(rows[0].querySelector('.stock-market-cap').textContent, /12,500 亿 USD/);
  assert.match(rows[1].querySelector('.stock-market-cap').textContent, /2\.5 亿 USD/);
  assert.match(rows[2].querySelector('.stock-market-cap').textContent, /暂无市值/);
  assert.match($('#extreme-stock-cap-summary').textContent, /市值从高到低.*2.*Licensed fixture.*2026-11-20 02:36:22 北京时间/);
});

test('market cap directory says when no ordering data is available', async t => {
  const $ = await openDirectory(t, { total: 1, items: [row('AAPL')], market_cap_count: 0 });
  assert.match($('#extreme-stock-cap-summary').textContent, /暂无可用市值.*按代码排序/);
  assert.match($('#extreme-stock-table tbody tr').textContent, /AAPL.*暂无市值/);
});

test('market cap directory visibly distinguishes a stale imported dataset', async t => {
  const $ = await openDirectory(t, { total: 1, items: [{ ...row('AAPL'), market_cap_usd: 50 }],
    market_cap_at: '2026-11-19T18:36:22Z', market_cap_source: 'Licensed fixture', market_cap_count: 1, market_cap_status: 'stale' });
  assert.match($('#extreme-stock-cap-summary').textContent, /市值快照已过期/);
  assert.match($('#extreme-stock-table tbody .stock-market-cap').textContent, /50 USD/);
});

test('an imported market-cap snapshot with zero matches still shows its validity and provenance', async t => {
  const at = '2026-11-19T18:36:22Z';
  for (const { name, status, error, validity } of [
    { name: 'ready', status: 'ready', validity: /市值快照在有效期内/ },
    { name: 'stale', status: 'stale', validity: /市值快照已过期/ },
    { name: 'failed update', status: 'stale', error: 'invalid_market_cap_snapshot', validity: /市值快照已过期.*市值更新失败/ },
  ]) {
    await t.test(name, async t => {
      const $ = await openDirectory(t, { total: 2, items: [row('AAA'), row('ZZZ')], market_cap_count: 0,
        market_cap_at: at, market_cap_source: 'Licensed fixture', market_cap_status: status, market_cap_error: error });
      const summary = $('#extreme-stock-cap-summary');
      assert.match(summary.textContent, validity);
      assert.match(summary.textContent, /0 个标的匹配.*按代码排序/);
      assert.match(summary.textContent, /来源：Licensed fixture.*数据截至：2026-11-20 02:36:22 北京时间/);
      assert.equal(summary.querySelector('time').getAttribute('datetime'), at);
      assert.doesNotMatch(summary.textContent, /市值从高到低|invalid_market_cap_snapshot/);
      assert.deepEqual([...$('#extreme-stock-table tbody').rows].map(r => [r.cells[0].textContent, r.querySelector('.stock-market-cap').textContent]),
        [['AAA', '暂无市值'], ['ZZZ', '暂无市值']]);
    });
  }
});

test('directory session expiry removes imported market-cap source metadata', async t => {
  const $ = await openDirectory(t, { total: 1, items: [{ ...row('AAPL'), market_cap_usd: 123 }],
    market_cap_at: '2026-11-19T18:36:22Z', market_cap_source: 'Licensed fixture', market_cap_count: 1 });
  assert.match($('#extreme-stock-cap-summary').textContent, /Licensed fixture/);
  await $.expireDirectorySession();
  assert.equal($('#extreme-stock-cap-summary'), null);
  assert.equal($('#extreme-stock-table'), null);
  assert.doesNotMatch($('body').textContent, /Licensed fixture/);
});
