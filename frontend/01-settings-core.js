'use strict';
// GENERATED: edit frontend/*.js in the fixed scripts/build_frontend.py source list.
// See frontend/README.md; regenerate with python3 scripts/build_frontend.py.
(() => {
  const $ = selector => document.querySelector(selector);
  const state = {
    csrf: '', authenticated: false, epoch: 0, baseline: null, revision: '', modern: false, alertEditor: null, alertDrafts: new Map(), symbolAppliedTemplate: new Map(), templateDrafts: [], templateEditor: null, templateDirty: false, endpointDirty: false, endpointTests: new Map(),
    dirty: false, saving: false, watchSaving: false, loading: false, conflict: false, strategySerial: 0,
    webhookStatus: null, webhookStatusBusy: false, webhookStatusError: '', webhookTesting: false, webhookAttempt: null, webhookNotice: '',
    statusTimer: null, statusBusy: false, loggingOut: false, tab: 'monitor', market: 'binance', lastStatus: null, stockWatchDisplay: null, stockWatchDisplayCurrent: false, statusOffline: false, sort: '', sortDirection: 1,
    historyFilter: 'all', recentEvents: [], templateEdits: new Map(), templateEditorInitial: '',
    extremeMarket: 'binance', extremeCrypto: 'binance', extremeWindow: {}, extremeSaving: null, extremeStatus: null, stockExtremeStatus: null, stockRankGeneration: 0, stockRankNeedsRefresh: true, extremeEdits: {}, extremeNotices: {}
  };
  const markets = ['binance', 'alpaca'];
  const marketLabels = { binance: '数字货币', alpaca: '美股', binance_futures: '币安合约' };
  const equityFutures = () => state.baseline?.equity_source === 'binance_futures';
  const equityStocks = () => state.baseline?.equity_source === 'binance_stocks';
  const publicEquity = () => equityFutures() || equityStocks();
  const numericStrategyFields = new Set(['threshold_percent', 'reset_ratio']);
  const strategyFields = ['id', 'window', 'direction', 'threshold_percent', 'cooldown', 'reset_ratio', 'anchor_tolerance', 'max_price_age'];
  const strategyCards = market => Array.from(document.querySelectorAll(`#${market}-strategies .strategy-card`));
  const symbols = market => {
    const raw = $(`#${market}-symbols`).value;
    const saved = state.baseline?.markets[market].symbols;
    // Alias normalization is for user input, not an implicit saved-identity migration.
    return saved && raw === saved.join('\n') ? [...saved] : [...new Set(symbolTokens(raw, market))];
  };
  const narrowASCII = value => String(value).replace(/[！-～]/g, character => String.fromCharCode(character.charCodeAt(0) - 0xfee0)).replace(/\u3000/g, ' ');
  function canonicalSymbol(value, market, futures = equityFutures(), stocks = equityStocks()) {
    const text = narrowASCII(value).replace(/[a-z]/g, character => character.toUpperCase()).replace(/\s/gu, '');
    if (market === 'alpaca' && futures) return text.replace(/[/\-]/g, '').replace(/^(.+)USDT$/, '$1');
    if (market === 'alpaca' && stocks) return text.replace(/^(.+)\/USDT$/, '$1');
    return market === 'binance' ? text.replace(/[/_-]/g, '') : text;
  }
  const quoteSymbols = ['FDUSD', 'USDT', 'USDC', 'BUSD', 'TUSD', 'USDP', 'DAI', 'USD', 'BTC', 'ETH', 'BNB', 'EUR', 'TRY'];
  function symbolTokens(value, market) {
    return narrowASCII(value).split(/[,，;；\r\n]+/u).flatMap(group => {
      const futures = market === 'alpaca' && equityFutures();
      const joined = market === 'binance' || futures ? group.replace(/\s*([/_-])\s*/gu, '$1') : group.replace(equityStocks() && market === 'alpaca' ? /\s*([./-])\s*/gu : /\s*([.-])\s*/gu, '$1');
      const parts = joined.trim().split(/\s+/u).filter(Boolean);
      const tokens = [];
      for (let index = 0; index < parts.length; index++) {
        let token = canonicalSymbol(parts[index], market, false);
        const next = canonicalSymbol(parts[index + 1] || '', market, false);
        const complete = quoteSymbols.some(quote => token.length > quote.length && token.endsWith(quote));
        if (market === 'binance' && !complete && quoteSymbols.includes(next)) { token += next; index++; }
        if (futures && !token.endsWith('USDT') && next === 'USDT') { token += next; index++; }
        tokens.push(canonicalSymbol(token, market));
      }
      return tokens;
    });
  }

  const durationFields = new Set(['window', 'cooldown', 'anchor_tolerance', 'max_price_age']);
  const durationUnits = {
    nanoseconds: 'ns', nanosecond: 'ns', '纳秒': 'ns', ns: 'ns',
    microseconds: 'us', microsecond: 'us', '微秒': 'us', us: 'us', 'µs': 'µs', 'μs': 'μs',
    milliseconds: 'ms', millisecond: 'ms', '毫秒': 'ms', ms: 'ms',
    seconds: 's', second: 's', secs: 's', sec: 's', '秒': 's', s: 's',
    minutes: 'm', minute: 'm', mins: 'm', min: 'm', '分钟': 'm', '分': 'm', m: 'm',
    hours: 'h', hour: 'h', hrs: 'h', hr: 'h', '小时': 'h', '时': 'h', h: 'h',
    days: 'd', day: 'd', '天': 'd', d: 'd'
  };
  const durationPattern = new RegExp(`((?:\\d+(?:\\.\\d*)?|\\.\\d+))(${Object.keys(durationUnits).sort((a, b) => b.length - a.length).join('|')})`, 'g');
  function canonicalDuration(value) {
    const text = narrowASCII(value).toLowerCase().replace(/\s/gu, '').replace(/^\+/, '');
    if (text === '0') return '0';
    let end = 0;
    const components = [];
    for (const match of text.matchAll(durationPattern)) {
      if (match.index !== end) return null;
      components.push(match[1] + durationUnits[match[2]]);
      end = match.index + match[0].length;
    }
    if (!end || end !== text.length || (components.length > 1 && components.some(component => component.endsWith('d')))) return null;
    return components.join('');
  }

  function seconds(value) {
    const text = canonicalDuration(value) || '';
    if (text === '0') return 0;
    if (/^(?:\d+(?:\.\d*)?|\.\d+)d$/.test(text)) return Number(text.slice(0, -1)) * 86400;
    const units = { ns: 1e-9, us: 1e-6, 'µs': 1e-6, 'μs': 1e-6, ms: 1e-3, s: 1, m: 60, h: 3600 };
    const pattern = /((?:\d+(?:\.\d*)?|\.\d+))(ns|us|µs|μs|ms|s|m|h)/g;
    let end = 0;
    let total = 0;
    for (const match of text.matchAll(pattern)) {
      if (match.index !== end) return NaN;
      total += Number(match[1]) * units[match[2]];
      end = match.index + match[0].length;
    }
    return end === text.length && end > 0 && Number.isFinite(total) ? total : NaN;
  }

  function numericText(value, percent = false) {
    let text = narrowASCII(value).replace(/\s/gu, '');
    if (percent && text.endsWith('%')) text = text.slice(0, -1);
    if (!/^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?$/.test(text) || !Number.isFinite(Number(text))) return null;
    return text;
  }

  // Expand only the decimal point, never the amount through Number: that
  // would round long coefficients before Go's nanosecond conversion.
  function durationAmount(value) {
    if (value.length > 512) return null;
    const text = numericText(value);
    if (text === null || text.startsWith('-')) return null;
    const [coefficient, exponent = '0'] = text.replace(/^\+/, '').toLowerCase().split('e');
    const shift = Number(exponent);
    if (Math.abs(shift) > 512) return null;
    const [whole, fraction = ''] = coefficient.split('.');
    const digits = whole + fraction;
    const point = whole.length + shift;
    let decimal = point <= 0 ? `0.${'0'.repeat(-point)}${digits}`
      : point >= digits.length ? digits + '0'.repeat(point - digits.length)
      : `${digits.slice(0, point)}.${digits.slice(point)}`;
    decimal = decimal.replace(/^0+(?=\d)/, '');
    return decimal.length <= 512 ? decimal : null;
  }

  function readStrategy(card) {
    const strategy = {};
    for (const name of strategyFields) {
      const value = card.querySelector(`[data-field="${name}"]`).value;
      const numeric = numericStrategyFields.has(name) ? numericText(value, name === 'threshold_percent') : null;
      strategy[name] = numericStrategyFields.has(name) ? numeric === null ? NaN : Number(numeric) : durationFields.has(name) ? canonicalDuration(value) ?? value : value;
    }
    return strategy;
  }

  const alertKey = (market, symbol) => `${market}:${symbol}`;
  const alertMutationBlocked = () => !state.modern || !state.baseline || state.saving || state.watchSaving || state.extremeSaving || state.loading || state.loggingOut || state.conflict || state.webhookTesting;
  const cloneAlertStrategies = strategies => (strategies || []).map(strategy => Object.fromEntries([...strategyFields, 'webhook_id'].map(name => [name, strategy[name]])));

  function basePayload() {
    return {
      revision: state.revision,
      poll_interval: canonicalDuration($('#poll-interval').value) ?? $('#poll-interval').value,
      dry_run: $('#dry-run').checked,
      markets: Object.fromEntries(markets.map(market => [market, { symbols: symbols(market), strategies: strategyCards(market).map(readStrategy) }]))
    };
  }

  function updateStrategyHeadings() {
    const directions = { up: '上涨', down: '下跌', both: '上涨或下跌' };
    for (const market of markets) {
      const cards = strategyCards(market);
      cards.forEach((card, index) => {
        const strategy = readStrategy(card);
        card.querySelector('[data-role="strategy-title"]').textContent = `警报 ${index + 1}`;
        card.querySelector('[data-role="strategy-summary"]').textContent = `全部${marketLabels[market]}：过去 ${readableDuration(strategy.window)}${directions[strategy.direction] || '未选择方向'}达到 ${Number.isFinite(strategy.threshold_percent) ? strategy.threshold_percent : '未填写'}%，最短 ${readableDuration(strategy.cooldown)}重复通知。`;
        card.querySelector('[data-action="remove-strategy"]').setAttribute('aria-label', `移除${marketLabels[market]}策略 ${strategy.id || index + 1}`);
      });
      $(`#${market}-symbol-count`).textContent = String(symbols(market).length);
      $(`#${market}-strategy-count`).textContent = String(cards.length);
      $(`#${market}-condition-count`).textContent = String(symbols(market).length * cards.length);
      $(`#${market}-strategies-empty`).hidden = cards.length !== 0;
      $(`#add-${market}-strategy`).disabled = cards.length >= 10;
    }
  }

  function updateFormState() {
    if (!$('#settings-form')) return;
    const baseline = state.baseline;
    const payload = basePayload();
    const baselinePayload = baseline ? { revision: state.revision, poll_interval: baseline.poll_interval, dry_run: baseline.dry_run, markets: baseline.markets } : null;
    const hasSecrets = ['#webhook-url', '#webhook-headers', ...(publicEquity() ? [] : ['#alpaca-key', '#alpaca-secret'])].some(selector => $(selector).value !== '');
    state.dirty = Boolean(baseline && (JSON.stringify(payload) !== JSON.stringify(baselinePayload) || hasSecrets || $('#clear-webhook').checked));
    $('#save-button').disabled = !baseline || !state.dirty || state.saving || state.watchSaving || state.extremeSaving || state.loggingOut || state.loading || state.conflict;
    $('#save-button').textContent = state.saving ? '正在保存…' : '保存配置';
    $('#settings-fields').disabled = !baseline || state.saving || state.watchSaving || state.loggingOut || state.loading;
    $('#reload-button').disabled = state.saving || state.watchSaving || state.extremeSaving || state.loggingOut || state.loading;
    $('#reload-button').textContent = state.dirty || hasIndependentDrafts() ? '放弃更改' : '重新载入';
    $('#conflict-reload').disabled = state.saving || state.watchSaving || state.extremeSaving || state.loggingOut || state.loading;
    $('#conflict-reload').hidden = !state.conflict;
    $('#logout-button').disabled = state.saving || state.watchSaving || state.extremeSaving || state.binanceCatalogSaving || state.loggingOut;
    $('#dirty-label').textContent = state.saving ? '正在保存，请稍候' : state.conflict ? '配置需要重新载入' : state.dirty ? '有未保存的更改' : baseline ? '配置已同步' : '配置尚未载入';
    $('#mode-warning').hidden = !baseline || $('#dry-run').checked;
    $('#webhook-url').disabled = $('#clear-webhook').checked || !baseline || state.saving || state.watchSaving || state.extremeSaving || state.loggingOut || state.loading;
    $('#webhook-headers').disabled = $('#webhook-url').disabled;
    $('#alpaca-key').disabled = $('#alpaca-secret').disabled = publicEquity() || !baseline || state.saving || state.watchSaving || state.extremeSaving || state.loggingOut || state.loading;
    $('.save-bar').hidden = state.tab === 'extreme' || state.tab === 'equation' || (!state.dirty && !hasIndependentDrafts(false) && !state.saving && !state.conflict);
    for (const market of markets) {
      $(`#${market}-strategy-count`).closest('span').hidden = true;
      $(`#${market}-condition-count`).closest('span').hidden = true;
      $(`#${market}-add-button`).disabled = state.watchSaving || state.extremeSaving || state.saving || state.loading || state.conflict || state.webhookTesting;
    }
    renderWebhookState();
    updateStrategyHeadings();
    renderDraftSymbols();
    renderWatchTable();
    endpointState();
    renderSavedRuntime();
    renderBinanceCatalog();
    renderExtremeSettings();
    $('#save-templates-button').disabled = !state.templateDirty || state.saving || state.watchSaving || state.extremeSaving || state.loading || state.loggingOut || state.conflict || state.webhookTesting;
    $('#add-template-button').disabled = state.saving || state.watchSaving || state.extremeSaving || state.loading || state.loggingOut || state.conflict;
  }

  function addStrategy(market, strategy, draft = false) {
    const card = $('#strategy-template').content.firstElementChild.cloneNode(true);
    const serial = ++state.strategySerial;
    for (const name of strategyFields) {
      const input = card.querySelector(`[data-field="${name}"]`);
      input.value = strategy[name] ?? '';
      input.id = `strategy-${serial}-${name}`;
      const field = input.closest('.field');
      field.querySelector('label').htmlFor = input.id;
      const hint = field.querySelector('.field-hint');
      if (hint) { hint.id = `${input.id}-hint`; input.setAttribute('aria-describedby', hint.id); }
    }
    card.querySelector('[data-role="draft-note"]').hidden = !draft;
    for (const name of ['window', 'cooldown', 'anchor_tolerance', 'max_price_age']) enhanceDuration(card.querySelector(`[data-field="${name}"]`), name);
    if (market && $(`#${market}-strategies`)) $(`#${market}-strategies`).append(card);
    return card;
  }

  const extremeWindows = ['5m', '1h', '4h', '24h'];
  const extremeRuleValues = [...extremeWindows.map(win => `threshold_${win}`), 'cooldown'];
  const extremeConfigKeys = { binance: 'extreme', binance_stocks: 'stock_extreme' };
  const extremeSections = {
    notifications: { button: '#save-extreme-btn', notice: '#extreme-message', toggle: '#extreme-notifications-toggle', title: '通知' },
    thresholds: { button: '#save-extreme-thresholds', notice: '#extreme-threshold-message', toggle: '#extreme-threshold-toggle', title: '阈值' }
  };
  function safeExtreme(value) {
    if (!value || typeof value.enabled !== 'boolean' || typeof value.notify_wechat !== 'boolean' || extremeWindows.some(win => !Number.isFinite(value[`threshold_${win}`]) || value[`threshold_${win}`] <= 0)) throw new Error('服务器返回的极端配置格式不完整，请重新载入。');
    return Object.fromEntries(['enabled', 'notify_wechat', ...extremeWindows.map(win => `threshold_${win}`), 'cooldown', 'webhook_id'].filter(key => Object.hasOwn(value, key)).map(key => [key, value[key]]));
  }

  function safeSettings(data) {
    if (data && Object.hasOwn(data, 'equity_source') && !['alpaca', 'binance_futures', 'binance_stocks'].includes(data.equity_source)) throw new Error('服务器返回的美股行情来源无效，请重新载入。');
    if (data && (Object.hasOwn(data,'alerts') || Object.hasOwn(data,'webhooks')) && (!Array.isArray(data.alerts) || !Array.isArray(data.webhooks))) throw new Error('服务器返回的逐标的警报或通知目标格式不完整，请重新载入。');
    if (!data || typeof data.revision !== 'string' || !data.revision || typeof data.poll_interval !== 'string' || typeof data.dry_run !== 'boolean' || !data.markets || markets.some(market => {
      const group = data.markets[market];
      return !group || !Array.isArray(group.symbols) || group.symbols.some(symbol => typeof symbol !== 'string') || !Array.isArray(group.strategies) || group.strategies.some(strategy => !strategy || strategyFields.some(name => numericStrategyFields.has(name) ? typeof strategy[name] !== 'number' || !Number.isFinite(strategy[name]) : typeof strategy[name] !== 'string'));
    })) {
      throw new Error('服务器返回的配置格式不完整，请重新载入。');
    }
    return {
      revision: data.revision, poll_interval: data.poll_interval, dry_run: data.dry_run,
      ...(data.extreme == null ? {} : { extreme: safeExtreme(data.extreme) }),
      ...(data.stock_extreme == null ? {} : { stock_extreme: safeExtreme(data.stock_extreme) }),
      equity_source: data.equity_source ?? 'alpaca',
      webhook_configured: data.webhook_configured === true,
      alpaca_configured: data.alpaca_configured === true,
      markets: Object.fromEntries(markets.map(market => [market, {
        symbols: [...new Set(data.markets[market].symbols.map(symbol => canonicalSymbol(symbol, market, false)))],
        strategies: data.markets[market].strategies.map(strategy => Object.fromEntries(strategyFields.map(name => [name, strategy[name]])))
      }])),
      ...(Array.isArray(data.alerts) && Array.isArray(data.webhooks) ? {
        alerts: data.alerts.map(alert => {
          if (!alert || !markets.includes(alert.market) || typeof alert.symbol !== 'string' || !Array.isArray(alert.strategies)) throw new Error('警报格式不完整');
          return { market: alert.market, symbol: canonicalSymbol(alert.symbol, alert.market, false), strategies: alert.strategies.map(strategy => {
            if (!strategy || typeof strategy.webhook_id !== 'string' || strategyFields.some(name => numericStrategyFields.has(name) ? typeof strategy[name] !== 'number' || !Number.isFinite(strategy[name]) : typeof strategy[name] !== 'string')) throw new Error('警报条件格式不完整');
            return Object.fromEntries([...strategyFields, 'webhook_id'].map(name => [name, strategy[name]]));
          }) };
        }),
        webhooks: data.webhooks.map(target => {
          if (!target || typeof target.id !== 'string' || !target.id || typeof target.name !== 'string' || typeof target.configured !== 'boolean' || typeof target.headers_configured !== 'boolean') throw new Error('通知目标格式不完整');
          return { id: target.id, name: target.name, configured: target.configured, headers_configured: target.headers_configured };
        }),
        templates: (Array.isArray(data.templates) ? data.templates : []).map(tpl => {
          if (!tpl || typeof tpl.id !== 'string' || !tpl.id || typeof tpl.name !== 'string' || !Array.isArray(tpl.strategies)) throw new Error('模板格式不完整');
          return {
            id: tpl.id,
            name: tpl.name,
            strategies: tpl.strategies.map(strategy => {
              if (!strategy || typeof strategy.webhook_id !== 'string' || strategyFields.some(name => numericStrategyFields.has(name) ? typeof strategy[name] !== 'number' || !Number.isFinite(strategy[name]) : typeof strategy[name] !== 'string')) throw new Error('模板条件格式不完整');
              return Object.fromEntries([...strategyFields, 'webhook_id'].map(name => [name, strategy[name]]));
            })
          };
        })
      } : {}),
      migration_note: typeof data.migration_note === 'string' ? data.migration_note : ''
    };
  }

  function clearSecretInputs() {
    for (const selector of ['#webhook-url', '#webhook-headers', '#alpaca-key', '#alpaca-secret']) $(selector).value = '';
    $('#clear-webhook').checked = false;
  }

  function applySettings(data, { discardExtremeDrafts = true } = {}) {
    const settings = safeSettings(data);
    // Cached evaluations belong to the previous saved rules, even if their windows match.
    const revisionChanged = state.revision && state.revision !== settings.revision;
    state.baseline = settings;
    if (discardExtremeDrafts) { state.extremeEdits = {}; state.extremeNotices = {}; }
    state.modern = Array.isArray(settings.alerts);
    state.revision = settings.revision;
    if (revisionChanged) invalidateRuntimeStatus();
    if (state.modern) {
      state.alertDrafts.clear();
      state.alertEditor = null;
      $('#alert-dialog').hidden = true;
      if ($('#template-dialog')) $('#template-dialog').hidden = true;
      $('#app-view .topbar').inert = false;
      $('#runtime-toggle').inert = false;
      $('#settings-form').inert = false;
      $('.section-nav').inert = false;
      $('#market-switch').inert = false;
      state.templateDrafts = (settings.templates || []).map(t => ({ ...t, strategies: cloneAlertStrategies(t.strategies) }));
      state.templateEdits.clear(); state.templateEditor = null; state.templateEditorInitial = '';
      renderEndpoints();
      renderTemplates();
    }
    $('[data-tab="strategies"]').hidden = false;
    const credentialsBody = $('#credentials-section').querySelector('.section-body');
    let legacyPart = true;
    for (const child of credentialsBody.children) { if (child.classList.contains('separated')) legacyPart = false; child.hidden = state.modern && legacyPart; }
    $('#alpaca-credentials').hidden = publicEquity();
    $('#equity-connection-hint').hidden = !publicEquity();
    $('#equity-connection-hint').textContent = equityStocks() ? '行情来自币安股票公开 WebSocket 流，无需 API 密钥或券商凭据。使用 USD 买卖报价中间价，非永续、非 bStocks 代币；警报需积累对应窗口的股票历史。' : '美股行情来自币安公开接口，无需 API 密钥。股票/ETF USDT 永续合约实际成交价，非美股现货。';
    marketLabels.alpaca = equityStocks() ? '币安美股（股票）' : equityFutures() ? '币安美股永续' : '美股';
    $('[data-market-switch="alpaca"]').textContent = marketLabels.alpaca;
    $('#alpaca-title').textContent = marketLabels.alpaca;
    $('#alpaca-section .section-heading .muted').textContent = equityStocks() ? '币安真实股票公开报价，USD 买卖报价中间价；非永续、非 bStocks 代币。' : equityFutures() ? '币安股票/ETF USDT 永续合约实际成交行情，非美股现货；与现货和指数价可能有价差。' : 'Alpaca 美股关注池。仅使用此处策略，受交易时段与数据权限限制。';
    $('#equity-source-badge').textContent = equityStocks() ? '币安 · 股票 · USD' : equityFutures() ? '币安 · USDT 股票/ETF永续' : 'Alpaca · 美股';
    $('#alpaca-add-symbol').placeholder = equityFutures() ? 'QQQ / AAPL；QQQUSDT 同义' : '完整代码，如 QQQ、AAPL';
    const stockHint = equityStocks() ? '股票代码如 QQQ、AAPL；支持显式 QQQ/USDT 输入为 QQQ，不自动剥除普通代码的 USDT 后缀。保留点与短横线，大小写及全角同义；逗号、分号、空白或换行分隔，重复合并。' : equityFutures() ? 'QQQ、qqq、QQQUSDT、QQQ/USDT、QQQ USDT、QQQ-USDT 及全角同义，保存为 QQQ。仅观察币安实际支持的股票/ETF USDT 永续合约，不是美股现货。' : '大小写、全角及代码内空白同义，保留点与短横线；重复合并。逗号、分号、空白或换行分隔。';
    $('#alpaca-symbols-hint').textContent = stockHint;
    $('#alpaca-watchlist .quick-add .field-hint').textContent = stockHint;
    $('#alpaca-watchlist .batch-tools .field-hint').textContent = stockHint;
    if (state.modern && state.tab === 'strategies') state.tab = 'monitor';
    updateView();
    if (state.conflict && !state.webhookTesting) { state.webhookNotice = ''; state.webhookAttempt = null; }
    state.conflict = false;
    $('#poll-interval').value = settings.poll_interval;
    if ($('#poll-interval').parentElement.querySelector('.duration-editor')) {
      $('#poll-interval').parentElement.querySelector('.duration-editor').remove();
    }
    enhanceDuration($('#poll-interval'), 'poll_interval');
    $('#dry-run').checked = settings.dry_run;
    for (const market of markets) {
      $(`#${market}-symbols`).value = settings.markets[market].symbols.join('\n');
      $(`#${market}-strategies`).replaceChildren();
      settings.markets[market].strategies.forEach(strategy => addStrategy(market, strategy));
    }
    message($('#migration-note'), settings.migration_note);
    clearSecretInputs();
    $('#webhook-badge').textContent = settings.webhook_configured ? '已配置 · 不回显' : '未配置';
    $('#alpaca-badge').textContent = settings.alpaca_configured ? '已配置 · 不回显' : '未配置';
    $('#revision-label').textContent = `版本 ${settings.revision}`;
    renderExtremeView();
    updateFormState();
  }

  function rejectInput(input, text) {
    if (input) {
      const section = input.closest('.market-section');
      if (section) { state.tab = 'strategies'; state.market = section.dataset.market; }
      else if (input.closest('.watchlist-panel')) { state.tab = 'monitor'; state.market = input.id.startsWith('alpaca-') ? 'alpaca' : 'binance'; }
      else state.tab = 'connections';
      updateView();
      if (input.closest('#runtime-section')) showRuntimeEditor(true);
      if (input.hidden) {
        input.hidden = false;
        const unit = document.getElementById(`${input.id}-unit`);
        const amount = document.getElementById(`${input.id}-amount`);
        if (unit) unit.value = 'custom';
        if (amount) amount.hidden = true;
      }
      input.setCustomValidity(text);
      input.setAttribute('aria-invalid', 'true');
      const details = input.closest('details');
      if (details) details.open = true;
      input.focus();
      input.reportValidity();
    }
    message($('#save-message'), text, 'error');
    return false;
  }

  function validateForm() {
    const durationHint = '支持大小写、空格、全角及中英文单位；天(d)仅可独立使用，不支持与小时等混合。';
    const interval = seconds($('#poll-interval').value);
    if (!Number.isFinite(interval) || interval < 1 || interval > 3600) return rejectInput($('#poll-interval'), `行情轮询间隔必须在 1s 至 1h 之间，并带有效时长单位。${durationHint}`);
    let totalConditions = 0;
    for (const market of markets) {
      if (symbols(market).length > 100) return rejectInput($(`#${market}-symbols`), `${marketLabels[market]}关注列表最多 100 个标的。`);
      if (strategyCards(market).length > 10) return rejectInput(strategyCards(market)[10].querySelector('[data-field="id"]'), `${marketLabels[market]}最多 10 条统一策略。`);
      totalConditions += symbols(market).length * strategyCards(market).length;
      for (const symbol of symbols(market)) {
        if (!/^[A-Z0-9][A-Z0-9.-]{0,31}$/.test(symbol)) return rejectInput($(`#${market}-symbols`), `${marketLabels[market]}标的规范化后须为 1–32 位英文或数字，可含点和短横线；请检查非法字符。`);
      }
      const ids = new Set();
      for (const card of strategyCards(market)) {
        const input = name => card.querySelector(`[data-field="${name}"]`);
        const strategy = readStrategy(card);
        if (!/^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(strategy.id)) return rejectInput(input('id'), '策略 ID 须为 1–128 位英文、数字、短横线或下划线，且以英文或数字开头。');
        if (ids.has(strategy.id)) return rejectInput(input('id'), '本市场策略 ID 重复，请使用唯一 ID。');
        ids.add(strategy.id);
        const windowSize = seconds(strategy.window);
        if (!Number.isFinite(windowSize) || windowSize < 60 || windowSize > 2592000) return rejectInput(input('window'), `回看窗口须在 1m 至 30d 之间。${durationHint}`);
        if (!['up', 'down', 'both'].includes(strategy.direction)) return rejectInput(input('direction'), '请选择有效的触发方向。');
        if (!input('threshold_percent').value || !Number.isFinite(strategy.threshold_percent) || strategy.threshold_percent <= 0) return rejectInput(input('threshold_percent'), '触发阈值必须是大于 0 的有限数字，5 表示 5%。');
        if (!input('reset_ratio').value || !Number.isFinite(strategy.reset_ratio) || strategy.reset_ratio <= 0 || strategy.reset_ratio >= 1) return rejectInput(input('reset_ratio'), '重新布防比例必须大于 0 且小于 1。');
        for (const [name, label, allowZero] of [['cooldown', '通知冷却时间', true], ['anchor_tolerance', '参考时间容许偏差', false], ['max_price_age', '行情最长有效期', false]]) {
          const value = seconds(strategy[name]);
          if (!Number.isFinite(value) || (allowZero ? value < 0 : value <= 0)) return rejectInput(input(name), `${label}必须是${allowZero ? '非负' : '正'}时长，并带有效单位。${durationHint}`);
        }
      }
    }
    if (totalConditions > 500) return rejectInput($('#binance-symbols'), '两个市场的应用条件总数最多 500 个（各市场关注标的数 × 策略数之和）。请减少标的或策略。');
    return true;
  }

  async function reloadSettings(ask = true) {
    if (state.saving || state.watchSaving || state.extremeSaving || state.loggingOut || state.loading) return;
    if (ask && (state.dirty || hasIndependentDrafts()) && !window.confirm('重新载入会放弃所有未保存更改，包括新填写的凭据。继续吗？')) return;
    $('#binance-catalog-key').value = '';
    const epoch = state.epoch;
    state.loading = true;
    $('#watch-table tbody').replaceChildren();
    $('#retry-settings').disabled = true;
    updateFormState();
    message($('#save-message'), '正在载入配置…');
    try {
      const data = await api('/api/settings');
      if (epoch !== state.epoch) return;
      applySettings(data);
      message($('#save-message'), '已载入服务器配置。', 'success');
      message($('#page-message'), '');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      message($('#save-message'), error.message, 'error');
      if (!state.baseline) message($('#page-message'), `配置读取失败：${error.message}`, 'error');
    } finally {
      if (epoch === state.epoch) {
        state.loading = false;
        $('#retry-settings').hidden = Boolean(state.baseline);
        $('#retry-settings').disabled = false;
        updateFormState();
      }
    }
    if (state.authenticated && state.baseline) refreshWebhookStatus();
  }

  function renderWebhookState() {
    if (!$('#webhook-saved-state')) return;
    const saved = state.baseline;
    $('#webhook-saved-state').textContent = saved ? saved.webhook_configured ? '已保存 · 仅保留，不回显' : '未配置' : '保存状态未知';
    $('#webhook-url').placeholder = saved?.webhook_configured ? '已保存；留空不变，填写则替换' : '填写 HTTPS 地址，保存后生效';
    $('#webhook-mode-state').textContent = !saved ? '自动通知模式未知' : saved.dry_run ? '演练中：自动通知关闭' : '正式通知已启用';
    $('#webhook-mode-state').className = `badge${saved && !saved.dry_run ? ' warning' : ''}`;
    const last = state.webhookStatus?.last_test;
    const blocked = state.dirty || state.conflict || state.webhookStatusError || state.webhookNotice || !state.webhookStatus || state.webhookStatus.revision !== state.revision || !state.webhookStatus.configured || state.webhookStatus.cooldown_seconds > 0 || ['sending', 'unknown'].includes(last?.status);
    $('#test-webhook').disabled = !saved?.webhook_configured || Boolean(blocked) || state.webhookStatusBusy || state.webhookTesting || state.watchSaving || state.loading || state.saving || state.loggingOut;
    $('#test-webhook').textContent = state.webhookTesting ? '正在发送测试…' : '发送一次测试';
    $('#test-webhook').title = state.dirty ? '请先保存或放弃所有未保存更改，再测试已保存配置。' : '';
    $('#refresh-webhook-test').disabled = state.webhookStatusBusy || state.webhookTesting || !saved;
    const guidance = state.dirty ? '请先保存或放弃所有未保存更改，再测试已保存配置。 ' : '';
    const cooldown = state.webhookStatus?.cooldown_seconds > 0 ? ` 测试冷却剩余 ${state.webhookStatus.cooldown_seconds} 秒（上次读取值）；稍后刷新测试状态。` : '';
    if (state.webhookNotice) message($('#webhook-test-result'), guidance + state.webhookNotice + cooldown, 'warning');
    else if (state.webhookStatusError) message($('#webhook-test-result'), guidance + state.webhookStatusError, 'warning');
    else if (last) { renderWebhookResult(last); $('#webhook-test-result').textContent = guidance + $('#webhook-test-result').textContent + cooldown; }
    else message($('#webhook-test-result'), guidance + '尚无测试记录；服务重启会清空记录，不代表配置丢失。' + cooldown, cooldown ? 'warning' : '');
  }

  function renderWebhookResult(result) {
    const http = Number.isInteger(result.http_status) && result.http_status >= 100 && result.http_status <= 599 ? `（HTTP ${result.http_status}）` : '';
    const text = result.status === 'accepted' ? `通知服务已接受HTTP请求，电话是否拨通请自行确认。${http}`
      : result.status === 'rejected' ? `通知服务拒绝了测试请求${http}；请检查通知服务。`
      : result.status === 'unknown' ? '测试结果未知：可能已送达，请先确认，勿重复测试。'
      : '正在发送测试，请勿重复操作。';
    const old = result.revision !== state.revision ? '针对旧配置，不代表当前地址。' : '';
    message($('#webhook-test-result'), `${old}${text} 事件 ID：${result.event_id || '尚未返回'}；开始：${displayTime(result.started_at)}；完成：${displayTime(result.finished_at)}。`, result.status === 'accepted' ? 'warning' : '');
  }

  async function testWebhook() {
    updateFormState();
    if ($('#test-webhook').disabled) return;
    if (!window.confirm('将向已保存Webhook发送一次真实请求，即使演练也可能触发电话/费用。是否继续？')) return;
    const epoch = state.epoch;
    const revision = state.revision;
    const requestID = window.crypto.randomUUID();
    state.webhookTesting = true;
    state.webhookAttempt = { request_id: requestID, revision, event_id: null };
    state.webhookNotice = '正在发送测试，请勿重复操作。';
    renderWebhookState();
    try {
      const result = await api('/api/webhook/test', { method: 'POST', body: { revision, confirm: true, request_id: requestID } });
      if (epoch !== state.epoch) return;
      state.webhookAttempt.event_id = result.event_id;
      state.webhookNotice = '未能核对当次测试结果：可能已送达，请先确认，勿重复测试。';
      await refreshWebhookStatus();
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      if (error.status === 409) {
        state.conflict = true;
        state.webhookNotice = '配置已变化，请重新载入最新配置后检查；不要重复测试。';
        updateFormState();
      } else {
        state.webhookNotice = error.status && error.status < 500 ? '服务器未接受此次测试，请刷新测试状态并检查配置。' : '测试结果未知：可能已送达，请先确认，勿重复测试。';
        await refreshWebhookStatus();
      }
    } finally {
      if (epoch === state.epoch) { state.webhookTesting = false; renderWebhookState(); }
    }
  }

  async function refreshWebhookStatus() {
    if (!state.authenticated || !state.baseline || state.webhookStatusBusy || state.modern) return;
    const epoch = state.epoch;
    const revision = state.revision;
    state.webhookStatusBusy = true;
    renderWebhookState();
    try {
      const data = await api('/api/webhook/status');
      if (epoch !== state.epoch || revision !== state.revision) return;
      if (!data || typeof data.configured !== 'boolean' || typeof data.dry_run !== 'boolean' || typeof data.revision !== 'string' || !data.revision || !Number.isInteger(data.cooldown_seconds) || data.cooldown_seconds < 0 || !Object.hasOwn(data, 'last_test')) throw new Error('状态格式不完整');
      state.webhookStatus = data;
      state.webhookStatusError = '';
      if (data.revision !== state.revision) {
        state.conflict = true;
        state.webhookNotice = '配置已变化，请重新载入最新配置后检查；不要重复测试。';
        updateFormState();
        return;
      }
      const attempt = state.webhookAttempt;
      const last = data.last_test;
      if (attempt && last?.request_id === attempt.request_id && last.revision === attempt.revision && typeof last.event_id === 'string' && last.event_id && (attempt.event_id === null || last.event_id === attempt.event_id)) state.webhookNotice = '';
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      if (revision !== state.revision) return;
      state.webhookStatusError = '测试状态读取失败；配置与登录不受影响，可刷新测试状态。';
    } finally {
      if (epoch === state.epoch) {
        state.webhookStatusBusy = false;
        renderWebhookState();
        if (state.authenticated && revision !== state.revision) refreshWebhookStatus();
      }
    }
  }

  function secretPayload() {
    const result = {};
    if ($('#clear-webhook').checked) {
      result.clear_webhook = true;
    } else {
      const url = $('#webhook-url').value;
      if (url.trim()) {
        let parsed;
        try { parsed = new URL(url); } catch { rejectInput($('#webhook-url'), 'Webhook 地址必须为有效的 HTTPS URL。'); return null; }
        if (parsed.protocol !== 'https:' || !parsed.hostname || parsed.username || parsed.password || parsed.hash) { rejectInput($('#webhook-url'), 'Webhook 地址须使用 HTTPS，且不能包含用户信息或片段。'); return null; }
        result.webhook_url = url;
      }
      const headersText = $('#webhook-headers').value;
      if (headersText.trim()) {
        let headers;
        try { headers = JSON.parse(headersText); } catch { rejectInput($('#webhook-headers'), '请求头必须是有效的 JSON 对象，键和值均为字符串。'); return null; }
        if (!headers || typeof headers !== 'object' || Array.isArray(headers) || Object.entries(headers).some(([name, value]) => !/^[!#$%&'*+.^_`|~A-Za-z0-9-]+$/.test(name) || typeof value !== 'string' || /[\r\n]/.test(value))) { rejectInput($('#webhook-headers'), '请求头必须是 JSON 对象，名称合法、值为字符串，且不能包含换行。'); return null; }
        result.webhook_headers = headers;
      }
    }
    if (publicEquity()) return result;
    const key = $('#alpaca-key').value;
    const secret = $('#alpaca-secret').value;
    if (key.trim()) result.alpaca_key = key;
    if (secret.trim()) result.alpaca_secret = secret;
    if (!state.baseline.alpaca_configured && Boolean(key.trim()) !== Boolean(secret.trim())) {
      rejectInput(key.trim() ? $('#alpaca-secret') : $('#alpaca-key'), '首次配置 Alpaca 时，请同时填写 API Key 和 API Secret。');
      return null;
    }
    return result;
  }

  function durationNanos(value) {
    const text = canonicalDuration(value) || '';
    const limit = 1n << 63n;
    if (text === '0') return 0n;
    if (/^(?:\d+(?:\.\d*)?|\.\d+)d$/.test(text)) {
      // Standalone days use float64 multiplication in config.duration.UnmarshalYAML.
      const nanos = Number(text.slice(0, -1)) * 86400000000000;
      return Number.isFinite(nanos) && nanos < Number(limit) ? BigInt(Math.trunc(nanos)) : null;
    }
    const units = { ns: 1n, us: 1000n, 'µs': 1000n, 'μs': 1000n, ms: 1000000n, s: 1000000000n, m: 60000000000n, h: 3600000000000n };
    const pattern = /((?:\d+(?:\.\d*)?|\.\d+))(ns|us|µs|μs|ms|s|m|h)/g;
    let end = 0;
    let total = 0n;
    for (const match of text.matchAll(pattern)) {
      if (match.index !== end) return null;
      const [whole, digits = ''] = match[1].split('.');
      const unit = units[match[2]];
      let nanos = BigInt(whole || '0') * unit;
      // Match Go's leadingFraction precision and truncate each component, not the sum.
      let fraction = 0n;
      let scale = 1;
      for (const digit of digits) {
        const next = fraction * 10n + BigInt(digit);
        if (next > limit) break;
        fraction = next;
        scale *= 10;
      }
      if (fraction > 0n) nanos += BigInt(Math.trunc(Number(fraction) * (Number(unit) / scale)));
      total += nanos;
      if (total >= limit) return null;
      end = match.index + match[0].length;
    }
    return end === text.length && end > 0 ? total : null;
  }

  function sameDuration(expected, actual) {
    const nanos = durationNanos(expected);
    return nanos !== null && nanos === durationNanos(actual);
  }

  function sameTemplates(expected, actual) {
    if (!Array.isArray(expected) || !Array.isArray(actual) || expected.length !== actual.length) return false;
    return expected.every((t, idx) => {
      const o = actual[idx];
      return o && t.id === o.id && t.name === o.name && t.strategies.length === o.strategies.length &&
        t.strategies.every((s, i) => [...strategyFields, 'webhook_id'].every(name => durationFields.has(name) ? sameDuration(s[name], o.strategies[i][name]) : s[name] === o.strategies[i][name]));
    });
  }

  function sameSavedSettings(expected, actual) {
    if ((expected.equity_source ?? state.baseline?.equity_source ?? 'alpaca') !== actual.equity_source) return false;
    if (!sameDuration(expected.poll_interval, actual.poll_interval) || expected.dry_run !== actual.dry_run) return false;
    for (const market of markets) {
      const wanted = expected.markets[market];
      const saved = actual.markets[market];
      if (JSON.stringify(wanted.symbols) !== JSON.stringify(saved.symbols) || wanted.strategies.length !== saved.strategies.length) return false;
      for (let index = 0; index < wanted.strategies.length; index += 1) {
        for (const name of strategyFields) {
          const value = wanted.strategies[index][name];
          const readback = saved.strategies[index][name];
          if (['window', 'cooldown', 'anchor_tolerance', 'max_price_age'].includes(name) ? !sameDuration(value, readback) : value !== readback) return false;
        }
      }
    }
    return true;
  }

  async function saveSettings(event) {
    event.preventDefault();
    if (state.tab === 'extreme' || state.tab === 'equation' || !state.baseline || !state.dirty || state.saving || state.watchSaving || state.extremeSaving || state.loading || state.loggingOut || state.conflict) return;
    for (const input of document.querySelectorAll('#settings-form input, #settings-form textarea, #settings-form select')) { input.setCustomValidity(''); input.removeAttribute('aria-invalid'); }
    if (!validateForm()) return;
    const secrets = secretPayload();
    if (!secrets) return;
    const payload = { ...basePayload(), ...secrets };
    if (!state.modern && !payload.dry_run && markets.some(market => payload.markets[market].symbols.length > 0 && payload.markets[market].strategies.length > 0) && (payload.clear_webhook || !(state.baseline.webhook_configured || payload.webhook_url))) { rejectInput($('#webhook-url'), '正式通知模式需要已配置的 Webhook。若要删除通知地址，请先开启安全演练，或清空全部关注列表进入待机。'); return; }
    if (payload.clear_webhook && !window.confirm('确认删除已配置的 Webhook 和认证请求头？保存后无法在面板恢复旧值。')) return;
    if (!payload.dry_run && !window.confirm('即将保存正式通知配置。达到阈值时可能发送 Webhook，并触发电话；修改规则也可能立即重新触发。确认继续？')) return;
    const baseline = state.baseline;
    const epoch = state.epoch;
    state.saving = true;
    updateFormState();
    message($('#save-message'), '正在保存并核对服务器配置…');
    let writeAccepted = false;
    try {
      const data = await api('/api/settings', { method: 'POST', body: payload });
      if (epoch !== state.epoch) return;
      writeAccepted = true;
      clearSecretInputs();
      if (typeof data.revision !== 'string' || !data.revision) throw new Error('服务器未返回配置版本。');
      const verified = safeSettings(await api('/api/settings'));
      if (epoch !== state.epoch) return;
      if (verified.revision !== data.revision) { state.conflict = true; throw new Error('保存后配置版本又发生变化。请重新载入最新配置后检查。'); }
      if (!sameSavedSettings(payload, verified)) throw new Error('保存后读回的关注列表或策略与提交内容不一致，未能核对保存结果。');
      if (!Object.values(extremeConfigKeys).every(key => sameExtreme(baseline[key], verified[key]))) throw new Error('保存后读回的极端监控配置发生意外变更。');
      const expectedWebhook = payload.clear_webhook ? false : Boolean(payload.webhook_url || state.baseline.webhook_configured);
      const expectedAlpaca = Boolean(state.baseline.alpaca_configured || (payload.alpaca_key && payload.alpaca_secret));
      if (verified.webhook_configured !== expectedWebhook || verified.alpaca_configured !== expectedAlpaca) throw new Error('保存后读回的凭据配置状态不一致，未能核对保存结果。');
      if (state.modern) {
        if (!sameAlerts(state.baseline.alerts, verified.alerts || []) || JSON.stringify(state.baseline.webhooks) !== JSON.stringify(verified.webhooks)) throw new Error('其他警报或通知目标读回不一致。');
        mergeVerified(verified);
        $('#poll-interval').value = verified.poll_interval;
        $('#poll-interval').parentElement.querySelector('.duration-editor')?.remove();
        enhanceDuration($('#poll-interval'), 'poll_interval');
        $('#dry-run').checked = verified.dry_run;
        for (const market of markets) $(`#${market}-symbols`).value = verified.markets[market].symbols.join('\n');
        $('#alpaca-badge').textContent = verified.alpaca_configured ? '已配置 · 不回显' : '未配置';
      } else applySettings(verified, { discardExtremeDrafts: false });
      refreshWebhookStatus();
      message($('#save-message'), typeof data.message === 'string' ? data.message : '配置已保存。', 'success');
      if (state.modern) message($('#page-message'), '运行设置保存成功 · 已读回核对。', 'success');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      const uncertain = writeAccepted || !error.status || error.status >= 500;
      if (error.status === 409 || uncertain) state.conflict = true;
      const text = error.status === 409
        ? `${error.message} 本地更改仍保留；请重新载入最新配置，避免覆盖他人修改。`
        : uncertain ? `${error.message} ${writeAccepted ? '服务器已接受保存，但未能核对最新配置。' : '尚不能确认服务器是否已保存。'}请重新载入确认，暂不重复提交。` : error.message;
      message($('#save-message'), text, 'error');
    } finally { if (epoch === state.epoch) { state.saving = false; updateFormState(); } }
  }

