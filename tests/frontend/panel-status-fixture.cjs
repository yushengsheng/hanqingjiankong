'use strict';
const now = '2026-11-19T16:00:00.123Z';
const settings = { revision: 'panel-fixture', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s', alerts: [], webhooks: [], templates: [], telegram: { configured: false, enabled: false, sync_all: true }, markets: { binance: { symbols: ['BTCUSDT'] }, alpaca: { symbols: [] } } };
const panelStatus = (price = 123.45) => ({
  running: true, dry_run: true, last_results: [], recent_events: [],
  watch_quotes: [{ market: 'binance', symbol: 'BTCUSDT', price, status: 'watching', quote_time: now }]
});
const marketResponses = {
  '/api/markets': { market: 'binance', updated_at: now, items: [{ symbol: 'DEMOUSDT', price: 2, change: 1, volume: 1000 }] },
  '/api/market-meta': { updated_at: now, items: [{ symbol: 'DEMOUSDT', name: 'Demo', supply: 100 }] },
  '/api/equity-history': { source: 'binance_stocks', symbol: 'AAPL', prices: [] },
  '/api/market-history': { updated_at: now, symbol: 'DEMOUSDT', prices: [1, 2] }
};
const responseFor = (pathname, status) => ({
  ...marketResponses,
  '/api/session': { csrf: 'synthetic-panel-fixture' },
  '/api/settings': settings,
  '/api/status': status,
  '/api/black-friday': { items: [], sources: [] },
}[pathname.split('?')[0]]);
module.exports = { now, marketResponses, panelStatus, responseFor };
