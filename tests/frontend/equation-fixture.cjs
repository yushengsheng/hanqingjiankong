'use strict';
// Synthetic isolated GET fixtures only: no production state, notifications, or upstream.
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM, VirtualConsole } = require('jsdom');
const assert = require('node:assert/strict');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const stamp = '2026-11-19T16:00:00.123456789Z';
const settings = { revision: 'fixture', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s', markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: [], strategies: [] } } };
const item = (no = 18064, data = { signal: 'price_move', symbol: 'LABUSDT', exchange: 'binance', market: 'perp', window: 60, pct: -8.385686970773005, price: 0.03354, reference_price: 0.03661 }) => ({ no, channel: 'pricechange', channels: ['pricechange'], published_at: stamp, received_at: '2026-11-19T16:00:01.0700Z', text: '<img src=x onerror="alert(1)"> 中文原文', source: 'Price Monitor', url: `https://eqn.news/monitor/${no}`, detail_state: 'ready', historical: false, data });
const snapshot = (items = [item()], extra = {}) => ({ source: 'equationnews', display_only: true, notifications_enabled: false, status: { state: 'ok', last_success: stamp, retry_at: '', channels: ['pricechange', 'major', 'tfmoves'].map(key => ({ key, name: key, last_success: stamp, last_event: stamp, gap_pending: false, error: '' })) }, items, next_cursor: '', has_more: false, ...extra });
const reply = (body, status = 200) => ({ ok: status === 200, status, json: async () => structuredClone(body) });
const pause = (ms = 0) => new Promise(resolve => setTimeout(resolve, ms));
const deferred = () => { let finish; const response = new Promise(resolve => { finish = resolve; }); return { response, finish }; };
async function until(condition, name) { const end = performance.now() + 2500; while (!condition() && performance.now() < end) await pause(5); assert.ok(condition(), `Timed out: ${name}`); }
async function boot(t, { equation = () => reply(snapshot()) } = {}) {
 const errors = [], unexpected = [], reads = [], calls = [], timers = [];
 const vc = new VirtualConsole(); vc.on('jsdomError', error => errors.push(error.message));
 const dom = new JSDOM(fs.readFileSync(path.join(assets, 'index.html'), 'utf8'), { url: 'https://equation.fixture.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole: vc });
 const w = dom.window, $ = selector => w.document.querySelector(selector); let authenticated = true;
 const setTimeout = w.setTimeout.bind(w); w.setTimeout = (fn, ms, ...args) => { const id = setTimeout(fn, ms, ...args); timers.push({ fn, ms, id }); return id; };
 t.after(async () => { await pause(); w.close(); assert.deepEqual(unexpected, []); assert.deepEqual(errors, []); });
 w.fetch = async (url, options) => {
  const target = new URL(url, w.location.href); calls.push(`${options.method} ${target.pathname}`);
  if (target.origin === w.location.origin) {
   if (options.method === 'GET') switch (target.pathname) {
    case '/api/session': return authenticated ? reply({ csrf: 'fixture' }) : reply({}, 401);
    case '/api/settings': return reply(settings);
    case '/api/status': return reply({ running: true, dry_run: true });
    case '/api/binance-stocks-catalog': return reply({ revision: 'catalog', configured: false });
    case '/api/webhook/status': return reply({ configured: false, dry_run: true, revision: 'fixture' });
    case '/api/equation-events': reads.push({ target, options }); return equation(target.searchParams, options);
   }
   if (options.method === 'POST' && target.pathname === '/api/logout') { authenticated = false; return reply({}); }
   if (options.method === 'POST' && target.pathname === '/api/login') { authenticated = true; return reply({ csrf: 'fixture-relogin' }); }
  }
  unexpected.push(`${options.method} ${target.href}`); return reply({}, 404);
 };
 w.eval(fs.readFileSync(path.join(assets, 'app.js'), 'utf8'));
 await until(() => $('#status-updated')?.textContent.startsWith('状态读取于'), 'initial status');
 return { $, w, reads, calls, timers, cards: () => [...w.document.querySelectorAll('.equation-event')] };
}
module.exports = { assets, stamp, settings, item, snapshot, reply, pause, deferred, until, boot };
