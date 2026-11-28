'use strict';
// Synthetic only: conflicting legacy boards make accidental fallback observable.
const now = '2026-11-19T16:00:00.123Z';
const settings = { revision: 'panel-fixture', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s', markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: [], strategies: [] } } };
const row = (symbol, market, change) => ({ symbol, market, price: 123.45, change, quote_time: now, has_24h: true, change_24h: change });
const spotUp = row('SPOTUPUSDT', 'binance', 12.5);
const spotDown = row('SPOTDOWNUSDT', 'binance', -8.5);
const futuresUp = row('FUTUREUPUSDT', 'binance_futures', 25);
const futuresDown = row('FUTUREDOWNUSDT', 'binance_futures', -17);
const fullStatus = () => ({ running: true, dry_run: true, extreme_status: {
  enabled: true, spot_connected: true, futures_connected: true, spot_count: 10, futures_count: 12,
  last_updated: now, spot_last_receive: now, futures_last_receive: now,
  gainers: { '24h': [row('LEGACYSPOTUSDT', 'binance', 999), row('LEGACYFUTUREUSDT', 'binance_futures', 999)] },
  losers: { '24h': [row('LEGACYDOWNUSDT', 'binance', -999)] },
  spot_gainers: { '24h': [spotUp] }, spot_losers: { '24h': [spotDown] },
  futures_gainers: { '24h': [futuresUp] }, futures_losers: { '24h': [futuresDown] },
} });
const panelStatus = () => {
  const status = fullStatus();
  delete status.extreme_status.gainers;
  delete status.extreme_status.losers;
  return status;
};
const responseFor = (pathname, status) => ({
  '/api/session': { csrf: 'synthetic-panel-fixture' },
  '/api/settings': settings,
  '/api/status': status,
  '/api/binance-stocks-catalog': { revision: 'panel-catalog', configured: false },
  '/api/webhook/status': { configured: false, dry_run: true, revision: settings.revision },
  '/api/spot-extreme-symbols': { total: 0, items: [] },
  '/api/stock-extreme-symbols': { total: 0, items: [] },
}[pathname]);
module.exports = { now, fullStatus, panelStatus, responseFor };
