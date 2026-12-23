'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { boot, until, pause } = require('./render-performance-fixture.cjs');

test('number formatting preserves locale, precision, suffix and invalid-value behavior', async t => {
  const page = await boot(); t.after(page.close);
  const values = [0, -0, .0000000001, .00000000001, 1234567.12345678901, -1234567.12345678901, Number.MAX_VALUE, Number.MIN_VALUE,
    NaN, Infinity, -Infinity, null, undefined, '123.45'];
  for (const suffix of ['', '%', ' USD']) for (const value of values) {
    const expected = typeof value === 'number' && Number.isFinite(value) ? value.toLocaleString('zh-CN', { maximumFractionDigits: 10 }) + suffix : '—';
    assert.equal(page.w.__renderBench.displayNumber(value, suffix), expected);
  }
  page.check();
});

async function openStatus(page) {
  page.$('#tab-status').click();
  page.$('#result-details > summary').click();
  await pause();
  assert.equal(page.$('#result-details').open, true);
}

async function openHistory(page) {
  page.$('#tab-history').click();
  await pause();
  assert.equal(page.$('#alert-history-details').open, true);
}

function latest(page, symbol) {
  return { ...page.fixture.status,
    last_results: [{ ...page.fixture.status.last_results[0], symbol }],
    recent_events: [{ ...page.fixture.status.recent_events[0], symbol }]
  };
}

test('market report rows keep expansion and keyboard focus by identity across status polls', async t => {
  const page = await boot(); t.after(page.close);
  for (const [open, list, data] of [[openHistory, '#alert-history-list', 'recent_events'], [openStatus, '#result-list', 'last_results']]) {
    await open(page);
    const first = page.$(list + ' > details');
    first.querySelector('summary').click();
    first.querySelector('summary').focus();
    const source = page.fixture.status;
    page.w.__renderBench.renderStatus({ ...source, [data]: [...source[data]].reverse() }, true);
    const row = page.$(list + ' > details[open]');
    assert.equal(row?.dataset.rowKey, first.dataset.rowKey);
    assert.equal(row, page.$(list + ' > details:last-child'));
    assert.equal(page.w.document.activeElement, row.querySelector('summary'));
  }
  page.check();
});

test('a live poll keeps unchanged watch rows, refreshes a changed quote and skips an inactive market', async t => {
  const page = await boot(); t.after(page.close);
  const { renderStatus } = page.w.__renderBench;
  const first = () => page.$('#watch-table tbody tr');
  const before = first();
  const second = page.$('#watch-table tbody tr:nth-child(2)');
  const head = page.$('#watch-table thead tr');
  const action = before.querySelector('[data-alert-symbol]');
  action.focus();
  renderStatus(structuredClone(page.fixture.status), true);
  assert.equal(first(), before);
  const update = structuredClone(page.fixture.status);
  update.watch_quotes[0].price = 876;
  renderStatus(update, true);
  assert.equal(first().querySelector('.quote-price').textContent, '876');
  assert.equal(page.$('#watch-table tbody tr:nth-child(2)'), second);
  assert.equal(page.$('#watch-table thead tr'), head);
  assert.equal(page.w.document.activeElement, action);
  page.$('[data-market-switch="alpaca"]').click();
  page.$('#nav-settings').click();
  const hiddenHead = page.$('#watch-table thead tr');
  renderStatus(structuredClone(update), true);
  assert.equal(page.$('#watch-table thead tr'), hiddenHead);
  page.check();
});

test('spot polls update changed windows, warnings and sorting without stale controls', async t => {
  const page = await boot(); t.after(page.close);
  const { renderStatus } = page.w.__renderBench;
  const source = page.fixture.status;
  const table = page.$('#watch-table');
  const row = () => table.querySelector('tbody [data-symbol="SYN0USDT"]');
  const details = row().querySelector('details');
  details.open = true;
  details.querySelector('summary').focus();
  const changed = structuredClone(source);
  changed.last_results[0].status = 'triggered';
  changed.last_results[0].change_percent = -7;
  renderStatus(changed, true);
  assert.equal(row().querySelector('[data-column="change"]').textContent, '-7%');
  assert.equal(row().querySelector('details'), details);
  assert.match(row().querySelector('.quote-warning').title, /达到阈值/);
  renderStatus(source, true);
  assert.equal(row().querySelector('.quote-warning'), null);
  assert.equal(row().querySelectorAll('[data-column="change"]').length, 2);
  table.querySelector('[data-sort="price"]').click();
  changed.watch_quotes[0].price = 99999;
  renderStatus(changed, true);
  assert.equal(table.tBodies[0].lastElementChild, row());
  assert.equal(row().querySelector('.quote-price').textContent, '99,999');
  assert.equal(row().querySelector('details').open, true);
  assert.equal(page.w.document.activeElement, row().querySelector('summary'));
  page.check();
});

test('report updates retain unchanged nodes and refresh the affected price, delivery and time labels', async t => {
  const page = await boot(); t.after(page.close);
  const { renderStatus } = page.w.__renderBench;
  const next = structuredClone(page.fixture.status);
  await openStatus(page);
  const result = page.$('#result-list :first-child');
  const stable = page.$('#result-list > details:last-child');
  next.last_results[0].price = 321;
  renderStatus(next, true);
  assert.equal(page.$('#result-list > details:last-child'), stable);
  assert.equal(page.$('#result-list :first-child'), result);
  assert.match(page.$('#result-list .current-price').textContent, /321/);
  await openHistory(page);
  const card = page.$('#alert-history-list > details');
  const delivery = structuredClone(next);
  Object.assign(delivery.recent_events[0], { test: false, webhook_status: 'failed' });
  renderStatus(delivery, true);
  assert.notEqual(page.$('#alert-history-list > details'), card);
  assert.match(page.$('#alert-history-list .delivery').textContent, /失败/);
  const after = page.$('#alert-history-list > details');
  renderStatus(structuredClone(delivery), true);
  assert.equal(page.$('#alert-history-list > details'), after);
  page.w.Date.now = () => Date.parse(delivery.recent_events[0].created_at) + 120000;
  renderStatus(structuredClone(delivery), true);
  assert.match(page.$('#alert-history-list .history-time-group').textContent, /2 分钟前/);
  page.check();
});

test('changing stock quotes refreshes both views without replacing the focused disclosure', async t => {
  const page = await boot(); t.after(page.close);
  await openStatus(page);
  const { renderStatus } = page.w.__renderBench;
  const stock = { ...page.fixture.status.last_results[0], feed: 'binance-stock-midpoint',
    market: 'alpaca', symbol: 'SYN', price: 12, anchor_price: 11, bid: 11, ask: 13, phase: 'PRE', trading_status: 'FIRST' };
  const apply = record => renderStatus({ ...page.fixture.status, last_results: [record] }, true);
  apply(stock);
  const row = () => page.$('#result-list > details');
  const summary = row().querySelector('summary');
  summary.click();
  summary.focus();
  const newer = { ...stock, price: 10, anchor_price: 20, change_percent: -50,
    bid: 9, ask: 11, phase: 'O', trading_status: 'SECOND',
    quote_time: '2026-12-22T18:00:00.123456Z', anchor_time: '2026-12-22T17:59:00Z' };
  apply(newer);
  assert.equal(row().querySelector('summary'), summary);
  assert.equal(page.w.document.activeElement, summary);
  assert.equal(row().open, true);
  assert.equal(summary.querySelector('.current-price').textContent, '10 USD');
  assert.equal(summary.querySelector('.anchor-price').textContent, '20 USD');
  assert.equal(summary.querySelector('.negative').textContent, '▼50.00%');
  const values = () => Object.fromEntries([...row().querySelectorAll('dl > div')].map(pair => [pair.firstElementChild.textContent, pair.lastElementChild.textContent]));
  assert.deepEqual(values(), {
    买卖报价中间价: '10 USD', 参考价格: '20 USD', 窗口涨跌幅: '-50%',
    报价时间: '2026-12-23 02:00:00.123456 北京时间', 参考时间: '2026-12-23 01:59:00 北京时间',
    数据源: 'binance-stock-midpoint', 买价: '9 USD', 卖价: '11 USD', 市场阶段: '盘中', 交易状态: 'SECOND'
  });
  apply({ ...newer, quote_time: null, price: 20, change_percent: undefined });
  assert.equal(values().窗口涨跌幅, '0%');
  assert.equal(values().报价时间, '—');
  assert.equal(summary.querySelector('.negative'), null);
  apply({ ...newer, feed: 'binance-equity-perp-last', status: 'triggered', detail: 'detail updated', event_id: 'event-updated' });
  assert.equal(values().买价, undefined);
  assert.equal(values().当前价格, '10 USDT');
  assert.match(row().textContent, /达到阈值/);
  assert.match(row().textContent, /detail updated/);
  assert.match(row().textContent, /event-updated/);
  assert.equal(row().open, true);
  assert.equal(page.w.document.activeElement, row().querySelector('summary'));
  page.check();
});

test('collapsed read-only details keep current summaries without constructing their bodies', async t => {
  const page = await boot(); t.after(page.close);
  assert.equal(page.$('#result-details').open, false);
  assert.equal(page.$('#alert-history-details').open, false);
  assert.equal(page.$('#result-list').children.length, 0);
  assert.equal(page.$('#alert-history-list').children.length, 0);
  assert.match(page.$('#alert-history-count').textContent, /3/);
  assert.match(page.$('#status-updated').textContent, /状态读取于/);
  const reads = page.calls.length;
  page.w.__renderBench.renderStatus(latest(page, 'LATESTUSDT'), true);
  await openStatus(page);
  assert.match(page.$('#result-list').textContent, /LATESTUSDT/);
  await openHistory(page);
  assert.equal(page.$('#result-list').children.length, 0);
  assert.match(page.$('#alert-history-list').textContent, /LATESTUSDT/);
  assert.equal(page.calls.length, reads, 'opening details uses the current detached status, without another request');
  page.check();
});

test('closing details releases rendered rows and reopening uses updates received while closed', async t => {
  const page = await boot(); t.after(page.close);
  for (const [enter, selector, list] of [
    [openStatus, '#result-details', '#result-list'],
    [openHistory, '#alert-history-details', '#alert-history-list']
  ]) {
    await enter(page);
    assert.ok(page.$(list).children.length);
    page.$(selector + ' > summary').click();
    await pause();
    assert.equal(page.$(list).children.length, 0);
    page.w.__renderBench.renderStatus(latest(page, 'NEWERUSDT'), true);
    assert.equal(page.$('#result-list').children.length, 0);
    assert.equal(page.$('#alert-history-list').children.length, 0);
    page.$(selector + ' > summary').click();
    await pause();
    assert.match(page.$(list).textContent, /NEWERUSDT/);
    page.w.__renderBench.renderStatus(page.fixture.status, true);
  }
  page.check();
});

test('leaving status or history releases rows and preserves drafts until the next visit', async t => {
  const page = await boot(); t.after(page.close);
  const draft = page.$('#binance-batch-input'); draft.value = 'DRAFTUSDT';
  draft.dispatchEvent(new page.w.Event('input', { bubbles: true }));
  await openStatus(page);
  await openHistory(page);
  assert.ok(page.$('#alert-history-list').children.length);
  page.$('#tab-connections').click();
  await pause();
  page.w.__renderBench.renderStatus(latest(page, 'RETURNUSDT'), true);
  assert.equal(page.$('#alert-history-details').open, false);
  assert.equal(page.$('#result-details').open, false);
  assert.equal(page.$('#result-list').children.length, 0);
  assert.equal(page.$('#alert-history-list').children.length, 0);
  await openStatus(page);
  assert.match(page.$('#result-list').textContent, /RETURNUSDT/);
  await openHistory(page);
  assert.match(page.$('#alert-history-list').textContent, /RETURNUSDT/);
  page.$('#tab-monitor').click();
  assert.equal(page.$('#binance-batch-input').value, 'DRAFTUSDT');
  page.check();
});

test('new authenticated sessions cannot render a previous session snapshot while the new status is pending', async t => {
  const page = await boot(); let release;
  t.after(async () => { release?.(); await page.close(); });
  await openStatus(page);
  await openHistory(page);
  page.$('#logout-button').click();
  await until(() => !page.$('#login-view').hidden, 'logged out');
  page.gates.status = new Promise(resolve => { release = resolve; });
  page.fixture.status = latest(page, 'NEWSESSIONUSDT');
  page.$('#username').value = 'synthetic-user'; page.$('#password').value = 'x';
  page.$('#login-form').dispatchEvent(new page.w.Event('submit', { bubbles: true, cancelable: true }));
  await until(() => page.calls.filter(call => call.url === '/api/status').length === 2, 'new session status pending');
  await openHistory(page);
  assert.equal(page.$('#alert-history-list').children.length, 0);
  await openStatus(page);
  assert.equal(page.$('#result-list').children.length, 0);
  assert.ok([...page.w.document.querySelectorAll('.quote-price')].every(node => node.textContent === '—'), 'a new session does not borrow the previous session quotes');
  release();
  await until(() => page.$('#result-list').textContent.includes('NEWSESSIONUSDT'), 'new session details');
  await openHistory(page);
  assert.match(page.$('#alert-history-list').textContent, /NEWSESSIONUSDT/);
  page.check();
});


test('queued details toggles ignore a document removed during logout', async t => {
  const page = await boot(); t.after(page.close);
  const previous = page.$('#result-details');
  previous.open = true;
  page.$('#runtime-diagnostics').open = true;
  page.$('#alert-history-details').open = true;
  page.$('#logout-button').click();
  await until(() => !page.$('#login-view').hidden, 'logged out before queued toggle');
  await pause();
  assert.equal(previous.isConnected, false);
  assert.equal(page.$('#configuration-slot').children.length, 0);
  assert.equal(page.$('#navigation-slot').children.length, 0);
  page.check();
});

test('late session checks cannot dismiss a newer restored workspace', async t => {
  const page = await boot(); t.after(page.close);
  const fetch = page.w.fetch;
  let reply;
  page.w.fetch = (url, options) => url === '/api/session'
    ? new Promise(resolve => { reply = resolve; }) : fetch(url, options);
  const resume = () => page.w.dispatchEvent(new page.w.PageTransitionEvent('pageshow', { persisted: true }));
  resume();
  page.w.fetch = fetch;
  resume();
  await until(() => page.calls.filter(call => call.url === '/api/status').length === 2, 'newer session restored');
  reply({ ok: false, status: 401, json: async () => ({}) });
  await pause();
  assert.equal(page.$('#login-view').hidden, true);
  assert.ok(page.$('#watch-table'));
  page.check();
});

test('watch rows preserve market, first quote, equivalent windows and conflicting references', async t => {
  const page = await boot({ count: 2, conditions: 2 }); t.after(page.close);
  const { renderStatus } = page.w.__renderBench;
  const { status } = page.fixture;
  const [first, second] = status.last_results;
  const quote = status.watch_quotes[0];
  const row = () => page.$('#watch-table tbody tr[data-symbol="SYN0USDT"]');
  const cells = () => Array.from(row().querySelectorAll('td[data-column="change"]'), el => el.textContent);
  renderStatus({ ...status,
    watch_quotes: [{ ...quote, market: 'alpaca', price: 7 }, { ...quote, price: 12 }, { ...quote, price: 24 }],
    last_results: [{ ...first, market: 'alpaca' }, { ...first, window: '60s', change_percent: 1234.567 },
      { ...second, window: '300000ms', change_percent: -0.001 }, { ...first, window: '1h' }]
  }, true);
  assert.equal(row().querySelector('.quote-price').textContent, '12');
  assert.deepEqual(cells(), ['+1,234.57%', '-<0.01%']);
  assert.doesNotMatch(row().textContent, /部分窗口待采集/);
  renderStatus({ ...status, last_results: [first, { ...first, window: '60s', anchor_price: 1 }, { ...second, window: 'invalid' }] }, true);
  assert.deepEqual(cells(), ['多参考', '—']);
  assert.match(row().textContent, /部分窗口待采集/);
  page.check();
});

test('an unrepresentable move stays unavailable in both the watch table and the evaluation report', async t => {
  const page = await boot({ count: 1, conditions: 1 }); t.after(page.close);
  const data = structuredClone(page.fixture.status);
  const row = data.last_results[0];
  Object.assign(row, { price: 110, anchor_price: 1e-308, status: 'evaluation_error' });
  delete row.change_percent;
  page.w.__renderBench.renderStatus(data, true);
  assert.equal(page.$('#watch-table td[data-column="change"]').textContent, '—');
  await openStatus(page);
  assert.equal(page.$('#result-list summary .numeric:not(.current-price,.anchor-price)').textContent, '—');
  assert.equal(page.$('#result-list .badge').textContent, '规则评估异常');
  page.check();
});

test('an unchanged live quote clears the offline warning on reconnect', async t => {
  const page = await boot(); t.after(page.close);
  const fetch = page.w.fetch;
  page.w.fetch = async (url, options) => url === '/api/status' ? { ok: false, status: 503, json: async () => ({}) } : fetch(url, options);
  page.$('#refresh-status').click();
  await until(() => page.$('#connection-badge').classList.contains('warning'), 'offline');
  assert.match(page.$('#watch-table .row-status').textContent, /离线/);
  page.w.fetch = fetch;
  page.$('#refresh-status').click();
  await until(() => page.$('#connection-badge').classList.contains('connected'), 'reconnected');
  assert.doesNotMatch(page.$('#watch-table .row-status').textContent, /离线/);
  page.check();
});
