const { marketResponses } = require('./panel-status-fixture.cjs');
const fs = require('fs');
const path = require('path');
const http = require('http');
const { chromium } = require('playwright-core');
const { navigate } = require('./playwright-navigation.cjs');

const assetsDir = path.resolve(__dirname, '../../internal/webpanel/assets');

const mockSettings = {
  equity_source: 'binance_stocks',
  revision: 'qa-rev-1',
  poll_interval: '30s',
  dry_run: false,
  telegram: { configured: false, enabled: false, sync_all: true },
  markets: {
    binance: {
      symbols: ['BTCUSDT', 'ETHUSDT', 'SOLUSDT']
    },
    alpaca: {
      symbols: ['QQQ', 'AAPL', 'NVDA', 'TSLA']
    }
  },
  webhooks: [
    { id: 'default', name: '微信告警主通道', configured: true, headers_configured: true },
    { id: 'backup-desk', name: '交易室桌面推送', configured: true, headers_configured: false }
  ],
  templates: [
    {
      id: 'tpl_quick_drop',
      name: '急跌防范 (1h 跌 3% / 24h 跌 8%)',
      strategies: [
        { id: 's1', window: '1h', direction: 'down', threshold_percent: 3, cooldown: '30m', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' },
        { id: 's2', window: '1d', direction: 'down', threshold_percent: 8, cooldown: '2h', reset_ratio: 0.8, anchor_tolerance: '5m', max_price_age: '5m', webhook_id: 'backup-desk' }
      ]
    },
    {
      id: 'tpl_breakout',
      name: '双向突破 5%',
      strategies: [
        { id: 's1', window: '4h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.7, anchor_tolerance: '3m', max_price_age: '2m', webhook_id: 'default' }
      ]
    }
  ],
  alerts: [
    {
      market: 'binance',
      symbol: 'BTCUSDT',
      strategies: [
        { id: 's1', window: '1h', direction: 'down', threshold_percent: 3, cooldown: '30m', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' }
      ]
    },
    {
      market: 'alpaca',
      symbol: 'QQQ',
      strategies: [
        { id: 's1', window: '1h', direction: 'both', threshold_percent: 4, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' }
      ]
    }
  ]
};

const mockStatus = {
  running: true,
  dry_run: false,
  last_tick: new Date().toISOString(),
  rules: 2,
  observations: [
    { market: 'binance', symbol: 'BTCUSDT', price: 92450.5, quote_time: new Date().toISOString(), stale: false },
    { market: 'binance', symbol: 'ETHUSDT', price: 3420.15, quote_time: new Date().toISOString(), stale: false },
    { market: 'alpaca', symbol: 'QQQ', price: 512.45, quote_time: new Date().toISOString(), stale: false }
  ],
  results: []
};

const server = http.createServer((req, res) => {
  const url = new URL(req.url, 'http://127.0.0.1');
  console.log('REQ:', req.method, url.pathname);
  if (url.pathname === '/api/login') {
    res.setHeader('Set-Cookie', 'panel_session=mock-token; Path=/; HttpOnly; SameSite=Strict');
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ message: '登录成功' }));
    return;
  }
  if (req.method === 'GET' && marketResponses[url.pathname]) {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(marketResponses[url.pathname]));
    return;
  }
  if (url.pathname === '/api/session') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ authenticated: true, csrf: 'mock-csrf' }));
    return;
  }
  if (url.pathname === '/api/settings') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(mockSettings));
    return;
  }
  if (url.pathname === '/api/status') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(mockStatus));
    return;
  }
  if (url.pathname === '/api/webhook/status' && url.searchParams.get('webhook_id') === 'default') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ webhook_id: 'default', configured: true, dry_run: false, cooldown_seconds: 0, revision: mockSettings.revision, last_test: null }));
    return;
  }

  const relPath = url.pathname.replace(/^\/assets\//, '/');
  let filePath = path.join(assetsDir, relPath === '/' ? 'index.html' : relPath);
  if (!fs.existsSync(filePath)) {
    res.writeHead(404);
    res.end('Not found');
    return;
  }
  const ext = path.extname(filePath);
  const types = { '.html': 'text/html; charset=utf-8', '.css': 'text/css; charset=utf-8', '.js': 'application/javascript; charset=utf-8', '.png': 'image/png' };
  res.writeHead(200, { 'Content-Type': types[ext] || 'text/plain' });
  res.end(fs.readFileSync(filePath));
});

(async () => {
  await new Promise(r => server.listen(0, '127.0.0.1', r));
  const port = server.address().port;
  const baseUrl = `http://127.0.0.1:${port}`;
  console.log('Mock server listening on port', port);

  const browser = await chromium.launch({
    executablePath: '/usr/bin/google-chrome',
    args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-gpu']
  });

  const outDir = process.env.MW_EVIDENCE_DIR || path.resolve(__dirname, 'evidence-mw');
  fs.mkdirSync(outDir, { recursive: true });

  // 1. Desktop 1280x800
  {
    const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
    page.on('console', msg => console.log('PAGE LOG:', msg.type(), msg.text()));
    page.on('pageerror', err => console.log('PAGE ERR:', err));
    page.on('requestfailed', req => console.log('REQ FAIL:', req.url(), req.failure()));
    await page.goto(baseUrl);
    await page.waitForTimeout(1000);
    console.log('App view hidden:', await page.$eval('#app-view', el => el.hidden));
    console.log('Login view hidden:', await page.$eval('#login-view', el => el.hidden));
    await page.waitForSelector('#app-view:not([hidden])', { timeout: 5000 });

    // Screenshot main watchlist
    await page.click('[data-scope="watch"]');
    await page.screenshot({ path: path.join(outDir, '01-desktop-watchlist.png'), fullPage: false });

    // Open Alert Dialog on BTCUSDT (which has saved alerts)
    await page.click('[data-alert-symbol="BTCUSDT"]');
    await page.waitForSelector('#alert-dialog:not([hidden])');
    await page.screenshot({ path: path.join(outDir, '02-desktop-alert-modal-compact.png'), fullPage: false });

    // Click "设置" on condition 1 to expand in-place editor
    await page.click('#alert-conditions .condition-card:first-child [data-action="toggle-edit"]');
    await page.waitForTimeout(100);
    await page.screenshot({ path: path.join(outDir, '02-desktop-alert-modal-expanded.png'), fullPage: false });

    await page.click('#close-alert-dialog');

    // Switch to Templates Tab
    await navigate(page, 'strategies');
    await page.screenshot({ path: path.join(outDir, '03-desktop-templates.png'), fullPage: false });

    // Switch to Webhooks/Connections Tab
    await navigate(page, 'connections');
    await page.locator('#named-webhooks').scrollIntoViewIfNeeded();
    await page.screenshot({ path: path.join(outDir, '04-desktop-connections.png'), fullPage: false });

    await page.close();
  }

  // 2. Mobile 375x812 (iPhone standard)
  {
    const page = await browser.newPage({ viewport: { width: 375, height: 812 } });
    await page.goto(baseUrl);
    await page.waitForSelector('#app-view:not([hidden])');
    await page.click('[data-scope="watch"]');
    await page.screenshot({ path: path.join(outDir, '05-mobile-watchlist.png'), fullPage: false });

    // Mobile Templates
    await navigate(page, 'strategies');
    await page.screenshot({ path: path.join(outDir, '06-mobile-templates.png'), fullPage: false });

    // Mobile Connections
    await navigate(page, 'connections');
    await page.screenshot({ path: path.join(outDir, '07-mobile-connections.png'), fullPage: false });

    await page.close();
  }

  // 3. Narrow 320x640 (SE / compact mobile)
  {
    const page = await browser.newPage({ viewport: { width: 320, height: 640 } });
    await page.goto(baseUrl);
    await page.waitForSelector('#app-view:not([hidden])');
    await navigate(page, 'connections');
    const scrollWidth = await page.evaluate(() => document.documentElement.scrollWidth);
    const clientWidth = await page.evaluate(() => document.documentElement.clientWidth);
    console.log(`320px check: scrollWidth=${scrollWidth}, clientWidth=${clientWidth}`);
    if (scrollWidth > clientWidth) {
      console.error('FAIL: Horizontal overflow detected on 320px viewport!');
    } else {
      console.log('PASS: No horizontal overflow on 320px viewport.');
    }
    await page.close();
  }

  await browser.close();
  server.close();
  console.log('Playwright QA completed successfully.');
})();
