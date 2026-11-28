'use strict';
const assert = require('node:assert/strict');
const { test } = require('node:test');
const { boot, until, item, snapshot, reply, stamp, pause, deferred } = require('./equation-fixture.cjs');
test('equation is an independent lazy read-only tab', async t => {
 const { $, reads, cards } = await boot(t);
 assert.equal(reads.length, 0);
 assert.ok($('#tab-equation'), 'missing independent 方程式异动 tab');
 $('#tab-equation').click();
 await until(() => cards().length === 1, 'equation card');
 assert.equal($('#equation-panel').hidden, false);
 assert.equal($('#equation-panel').closest('form'), null);
 assert.deepEqual([...reads[0].target.searchParams], [['channel', 'all'], ['limit', '20']]);
 assert.equal($('#equation-panel').querySelectorAll('input, select, textarea, [type="submit"]').length, 0);
 assert.match($('#equation-panel').textContent, /仅展示.*不发送通知/);
});

test('cards preserve literal original text, source identity, exact Beijing fractions and day basis', async t => {
 const events = [item(), item(18063, { symbol: 'AAPL', exchange: 'nasdaq', market: 'stock', rule: 'day', window: 300, pct: 2.5, price: 245.1234, reference_price: 239.14, session: 'pre' }), item(18062, { symbol: 'LABUSDT', exchange: 'binance', market: 'spot', window: 3600, pct: 0, price: 0.035 }), { ...item(18061, null), text: '币安合约美股暴涨 300%（原文不是结构）', detail_state: 'unavailable' }];
 const status = snapshot().status; status.state = 'degraded'; status.retry_at = stamp; status.channels[0].gap_pending = true; status.channels[0].error = '/private/token raw upstream';
 const { $, w, cards } = await boot(t, { equation: () => reply(snapshot(events, { status })) });
 $('#tab-equation').click(); await until(() => cards().length === 4, 'four semantic cards');
 assert.match(cards()[0].textContent, /币安 · 合约.*事件价格：0.03354.*窗口 1 分钟：-8.39%/s);
 assert.doesNotMatch(cards()[0].textContent, /最新价|报价时间/);
 assert.equal(cards()[0].querySelector('.equation-text').textContent, events[0].text);
 assert.equal(cards()[0].querySelectorAll('img, script').length, 0);
 assert.equal(cards()[0].querySelector('time').getAttribute('datetime'), stamp);
 assert.equal(cards()[0].querySelector('time').textContent, '2026-11-20 00:00:00.123456789 北京时间');
 assert.match(cards()[0].textContent, /接收时间：2026-11-20 00:00:01.0700 北京时间/);
 assert.match(cards()[1].textContent, /美股现货.*昨收参考价：239.14.*较昨收：\+2.5%.*盘前/s);
 assert.doesNotMatch(cards()[1].textContent, /窗口|5 分钟/);
 assert.match(cards()[2].textContent, /现货.*窗口 1 小时：0%/s);
 assert.match(cards()[3].querySelector('.equation-meta').textContent, /市场未知/);
 assert.equal(cards()[3].querySelector('.equation-metrics'), null);
 assert.match(cards()[3].textContent, /结构化信息暂不可用/);
 assert.match($('#equation-health').textContent, /采集降级.*上次成功采集.*退避至.*补漏中/s);
 assert.doesNotMatch($('#equation-health').textContent, /private|token|raw upstream/);
 for (const link of w.document.querySelectorAll('.equation-event a')) { assert.equal(link.rel, 'noopener noreferrer'); assert.equal(link.target, '_blank'); }
 assert.equal(w.document.querySelectorAll('[style], [onclick]').length, 0);
});

test('channel names agree across filters, health, event badges and pagination', async t => {
 const labels = ['全部', '短时价格异动', '数字货币重大行情', '美股重大行情'];
 const events = ['pricechange', 'major', 'tfmoves'].map((channel, index) => ({ ...item(53 - index), channel, channels: [channel] }));
 const { $, cards } = await boot(t, { equation: params => reply(snapshot(params.get('channel') === 'all' ? events : events.filter(event => event.channel === params.get('channel')))) });
 assert.deepEqual([...$('#equation-filter').querySelectorAll('button')].map(button => button.textContent), labels);
 $('#tab-equation').click(); await until(() => cards().length === 3, 'all named channels');
 assert.deepEqual([...$('#equation-health').querySelectorAll('strong')].map(label => label.textContent), labels.slice(1));
 assert.deepEqual(cards().map(card => card.querySelector('.badge').textContent), labels.slice(1));
 for (const [index, channel] of ['pricechange', 'major', 'tfmoves'].entries()) {
  $(`[data-equation-channel="${channel}"]`).click();
  await until(() => cards().length === 1 && !$('#equation-retry').disabled, `named ${channel} page`);
  assert.equal($('#equation-page').textContent, `${labels[index + 1]} · 第 1 页`);
 }
 assert.doesNotMatch($('#equation-panel').textContent, /巨幅异动|美股异动/);
});

test('upstream reg means in-session but a stock channel never invents market or exchange', async t => {
 const events = [item(49, { symbol: 'REG-EMPTY', session: 'reg', market: '', exchange: '', pct: 2.5, price: 245.123456789, reference_price: 239.14, rule: 'day' }), item(48, { symbol: 'REG-MISSING', session: 'reg' }), item(47, { symbol: 'REGULAR', session: 'regular' }), item(46, { symbol: 'UNKNOWN', session: 'REG' })].map(event => ({ ...event, channel: 'tfmoves', channels: ['tfmoves'] }));
 const { $, cards } = await boot(t, { equation: () => reply(snapshot(events)) });
 $('#tab-equation').click(); await until(() => cards().length === 4, 'real upstream session token');
 for (const card of cards().slice(0, 3)) assert.match(card.textContent, /时段：盘中/);
 assert.match(cards()[3].textContent, /时段：未知/);
 for (const card of cards()) {
  assert.match(card.querySelector('.equation-meta').textContent, /美股重大行情.*交易所未知 · 市场未知/);
  assert.doesNotMatch(card.textContent, /美股现货|纳斯达克|纽交所|最新价|最新价格/);
 }
 assert.match(cards()[0].textContent, /事件价格：245\.123456789.*昨收参考价：239\.14/s);
});

test('percent display rounds to at most two decimals and retains the exact source number', async t => {
 const percentages = [-8.385686970773005, 8.385686970773005, 2.5, 0, -0.004, 1234.56789];
 const expected = ['-8.39%', '+8.39%', '+2.5%', '0%', '-0%', '+1234.57%'];
 const events = percentages.map((pct, index) => item(45 - index, { symbol: `PCT-${index}`, pct, window: 60, price: 0.03354123456789, reference_price: 0.03661123456789 }));
 // Share the actual response objects so an implementation that overwrites raw pct is caught.
 const { $, cards } = await boot(t, { equation: () => ({ ...reply({}), json: async () => snapshot(events) }) });
 $('#tab-equation').click(); await until(() => cards().length === events.length, 'readable percentages');
 for (const [index, card] of cards().entries()) {
  const metric = [...card.querySelectorAll('.equation-metrics p')].find(line => line.textContent.startsWith('窗口'));
  assert.equal(metric.textContent, `窗口 1 分钟：${expected[index]}`);
  assert.equal(metric.title, `来源原始涨跌幅：${percentages[index]}%`);
  assert.equal(metric.className, percentages[index] > 0 ? 'positive' : percentages[index] < 0 ? 'negative' : '');
  assert.match(card.textContent, /事件价格：0\.03354123456789.*参考价格：0\.03661123456789/s);
  assert.doesNotMatch(card.textContent, /最新价|最新价格/);
 }
 assert.deepEqual(events.map(event => event.data.pct), percentages);
});

test('missing or unrecognized structured semantics stay unknown without coercing null numbers', async t => {
 const { $, cards } = await boot(t, { equation: () => reply(snapshot([item(41, { symbol: 'UNKNOWN', exchange: 'mystery', market: '__proto__', rule: 'other', session: 'constructor', window: null, pct: null, price: null, reference_price: null }), item(40, { symbol: 'MISSING', window: null })])) });
 $('#tab-equation').click(); await until(() => cards().length === 2, 'unknown semantic cards');
 assert.match(cards()[0].textContent, /mystery · 市场未知.*基准未知 · 涨跌幅未知.*时段：未知/s);
 assert.doesNotMatch(cards()[0].textContent, /事件价格|参考价格|0%|function|Object/);
 assert.match(cards()[1].textContent, /市场未知.*时段：未知/s);
});

test('source links reject every noncanonical URL and wrong event identity', async t => {
 const bad = ['http://eqn.news/monitor/18064', 'https://eqn.news.evil.test/monitor/18064', 'https://evil@eqn.news/monitor/18064', 'https://eqn.news:443/monitor/18064', 'https://eqn.news/monitor/18064?next=evil', 'https://eqn.news/monitor/18064#x', 'https://eqn.news/monitor/18063', 'javascript:alert(1)', 'https://eqn.news/monitor/../18064', 'https://eqn.news/monitor/%31%38%30%36%34'];
 const { $, cards } = await boot(t, { equation: () => reply(snapshot(bad.map(url => ({ ...item(), url })))) });
 $('#tab-equation').click(); await until(() => cards().length === bad.length, 'unsafe URLs');
 assert.equal($('#equation-list').querySelectorAll('a').length, 0);
});

test('stable cursor pages freeze history, prev uses cache and a first-page refresh resets boundaries', async t => {
 let newest = 200;
 const { $, reads, cards, timers } = await boot(t, { equation: params => reply(params.get('before') ? snapshot([item(198)], { next_cursor: '', has_more: false }) : snapshot([item(newest), item(199)], { next_cursor: 'opaque+/=', has_more: true })) });
 $('#tab-equation').click(); await until(() => cards().length === 2, 'newest page');
 $('#equation-next').click(); await until(() => cards()[0]?.dataset.eventNo === '198', 'older page');
 assert.equal(reads[1].target.searchParams.get('before'), 'opaque+/=');
 assert.match($('#equation-page').textContent, /第 2 页.*暂停自动刷新/);
 assert.equal($('#equation-next').disabled, true);
 assert.match($('#equation-health').textContent, /分页快照 · 非当前采集状态/);
 const count = timers.filter(row => row.fn.name === 'loadEquation').length;
 assert.equal(count, 1, 'only newest page schedules automatic polling');
 newest = 201;
 $('#equation-prev').click(); assert.deepEqual(cards().map(card => card.dataset.eventNo), ['200', '199']); assert.equal(reads.length, 2);
 $('#equation-next').click(); assert.equal(cards()[0].dataset.eventNo, '198'); assert.equal(reads.length, 2);
 $('#equation-prev').click(); $('#equation-retry').click(); await until(() => cards()[0]?.dataset.eventNo === '201', 'new first page');
 $('#equation-next').click(); await until(() => reads.length === 4, 'new pagination boundary');
});

test('filter failure keeps the last read explicitly noncurrent; retry and empty state recover', async t => {
 let fail = true;
 const { $, reads, cards } = await boot(t, { equation: params => params.get('channel') === 'all' ? reply(snapshot()) : fail ? reply({ error: '/private upstream token' }, 503) : reply(snapshot([])) });
 $('#tab-equation').click(); await until(() => cards().length === 1, 'initial card');
 $('[data-equation-channel="major"]').click(); assert.match($('#equation-message').textContent, /非当前/);
 await until(() => $('#equation-message').textContent.includes('读取失败'), 'filter failure');
 assert.equal(cards().length, 1); assert.match($('#equation-page').textContent, /上次读取.*全部/); assert.equal($('#equation-next').disabled, true);
 assert.doesNotMatch($('#equation-panel').textContent, /private|upstream token/);
 fail = false; $('#equation-retry').click(); await until(() => !$('#equation-empty').hidden, 'empty recovery');
 assert.equal(cards().length, 0); assert.match($('#equation-page').textContent, /数字货币重大行情.*第 1 页/);
 $('[data-equation-channel="pricechange"]').click(); await until(() => reads.length === 4 && !$('#equation-retry').disabled, 'price filter');
 $('[data-equation-channel="tfmoves"]').click(); await until(() => reads.length === 5 && !$('#equation-retry').disabled, 'stock filter');
 assert.deepEqual(reads.map(read => read.target.searchParams.get('channel')), ['all', 'major', 'major', 'pricechange', 'tfmoves']);
});

test('filter/tab/visibility generations abort and fence old successes and old auth failures', async t => {
 const pending = [];
 const { $, w, reads, cards, timers } = await boot(t, { equation: (_params, options) => { const d = deferred(); pending.push({ ...d, signal: options.signal }); return d.response; } });
 $('#tab-equation').click(); $('[data-equation-channel="major"]').click();
 assert.equal(pending[0].signal.aborted, true);
 pending[1].finish(reply(snapshot([{ ...item(20), channel: 'major', channels: ['major'] }])));
 await until(() => cards()[0]?.dataset.eventNo === '20', 'current filter');
 pending[0].finish(reply({}, 401)); await pause(); assert.equal($('#login-view').hidden, true);
 $('#equation-retry').click(); $('#tab-monitor').click();
 assert.equal(pending[2].signal.aborted, true);
 const poll = timers.find(row => row.fn.name === 'loadEquation'); poll.fn(); assert.equal(reads.length, 3, 'inactive tab cannot poll');
 $('#tab-equation').click(); pending[3].finish(reply(snapshot([{ ...item(21), channel: 'major', channels: ['major'] }])));
 await until(() => cards()[0]?.dataset.eventNo === '21', 'tab reentry');
 pending[2].finish(reply(snapshot([{ ...item(19), channel: 'major' }]))); await pause(); assert.equal(cards()[0].dataset.eventNo, '21');
 $('#equation-retry').click(); Object.defineProperty(w.document, 'hidden', { configurable: true, value: true }); w.document.dispatchEvent(new w.Event('visibilitychange'));
 assert.equal(pending[4].signal.aborted, true); poll.fn(); assert.equal(reads.length, 5);
 Object.defineProperty(w.document, 'hidden', { configurable: true, value: false }); w.document.dispatchEvent(new w.Event('visibilitychange'));
 assert.equal(reads.length, 6); assert.match($('#equation-message').textContent, /非当前/);
 pending[4].finish(reply({}, 401)); await pause(); assert.equal($('#login-view').hidden, true);
 pending[5].finish(reply(snapshot([{ ...item(22), channel: 'major', channels: ['major'] }])));
 await until(() => cards()[0]?.dataset.eventNo === '22', 'visible recovery');
});

test('auth generations clear private cached events and fence previous-session replies', async t => {
 const pending = [];
 const { $, w, cards } = await boot(t, { equation: () => { const d = deferred(); pending.push(d); return d.response; } });
 $('#tab-equation').click(); $('#logout-button').click(); await until(() => !$('#login-view').hidden, 'logout');
 $('#username').value = 'fixture'; $('#password').value = 'fixture'; $('#login-form').dispatchEvent(new w.Event('submit', { bubbles: true, cancelable: true }));
 await until(() => $('#status-updated')?.textContent.startsWith('状态读取于'), 'relogin');
 $('#tab-equation').click(); assert.equal(cards().length, 0);
 pending[1].finish(reply(snapshot([item(30)]))); await until(() => cards()[0]?.dataset.eventNo === '30', 'new session');
 pending[0].finish(reply(snapshot([item(29)]))); await pause(); assert.equal(cards()[0].dataset.eventNo, '30');
});

test('ordinary status reads and tab switches preserve unrelated settings drafts without equation writes', async t => {
 const { $, w, reads, calls, cards } = await boot(t);
 $('#tab-connections').click(); $('#runtime-toggle').click();
 $('#poll-interval').value = '45s'; $('#poll-interval').dispatchEvent(new w.Event('input', { bubbles: true }));
 $('#webhook-url').value = 'https://draft.invalid/private'; $('#webhook-url').dispatchEvent(new w.Event('input', { bubbles: true }));
 $('#tab-equation').click(); await until(() => cards().length === 1, 'read-only tab');
 assert.equal($('#settings-form').hidden, true); assert.equal($('.save-bar').hidden, true);
 const before = reads.length; $('#refresh-status').click(); await pause(); assert.equal(reads.length, before);
 $('#tab-connections').click(); assert.equal($('#poll-interval').value, '45s'); assert.equal($('#webhook-url').value, 'https://draft.invalid/private');
 assert.equal($('#settings-form').hidden, false); assert.equal($('.save-bar').hidden, false);
 assert.deepEqual(calls.filter(call => call.startsWith('POST')), []);
});

test('malformed snapshot and repeated cursor fail closed while preserving the good page', async t => {
 let bad = false;
 const { $, cards } = await boot(t, { equation: params => reply(bad ? { ...snapshot(), notifications_enabled: true } : params.get('before') ? snapshot([item(12)], { has_more: true, next_cursor: 'next' }) : snapshot([item(13)], { has_more: true, next_cursor: 'next' })) });
 $('#tab-equation').click(); await until(() => cards()[0]?.dataset.eventNo === '13', 'good page');
 $('#equation-next').click(); await until(() => $('#equation-message').textContent.includes('读取失败'), 'repeated cursor rejection');
 assert.equal(cards()[0].dataset.eventNo, '13'); assert.match($('#equation-page').textContent, /上次读取/);
 $('#equation-prev').click(); bad = true; $('#equation-retry').click(); await until(() => $('#equation-message').textContent.includes('读取失败'), 'bad contract');
 assert.equal(cards()[0].dataset.eventNo, '13');
});
