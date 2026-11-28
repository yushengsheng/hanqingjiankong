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

  function textNode(tag, text, className = '') {
    const element = document.createElement(tag);
    element.textContent = text;
    if (className) element.className = className;
    return element;
  }

  const beijingClock = new Intl.DateTimeFormat('en-GB', {
    timeZone: 'Asia/Shanghai', calendar: 'gregory', numberingSystem: 'latn', hourCycle: 'h23',
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'
  });
  const missingTime = value => value == null || value === '' || value === '0001-01-01T00:00:00Z';

  function parseSourceTime(value) {
    if (typeof value !== 'string' || missingTime(value)) return null;
    const match = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(\.\d+)?(Z|[+-]\d{2}:\d{2})$/.exec(value);
    if (!match) return null;
    const [, clock, fraction = '', zone] = match;
    const calendarDate = new Date(`${clock}Z`);
    // Reject dates Date would silently normalize (e.g. February 30 or 24:00).
    if (!Number.isFinite(calendarDate.getTime()) || calendarDate.toISOString().slice(0, 19) !== clock) return null;
    const milliseconds = fraction.slice(1, 4).padEnd(3, '0');
    const date = new Date(`${clock}.${milliseconds}${zone}`);
    return Number.isFinite(date.getTime()) ? { date, fraction } : null;
  }

  function formatSourceTime({ date, fraction }) {
    const parts = Object.fromEntries(beijingClock.formatToParts(date).map(({ type, value }) => [type, value]));
    // Offsets shift whole seconds; keep the exact source fraction rather than Date's milliseconds.
    return `${parts.year.padStart(4, '0')}-${parts.month}-${parts.day} ${parts.hour}:${parts.minute}:${parts.second}${fraction} 北京时间`;
  }

  function displayTime(value) {
    const source = parseSourceTime(value);
    return source ? formatSourceTime(source) : missingTime(value) ? '—' : '时间无效';
  }

  function sourceTime(value, className = '') {
    const source = parseSourceTime(value);
    if (!source) return textNode('span', missingTime(value) ? '—' : '时间无效', className);
    const time = textNode('time', formatSourceTime(source), className);
    time.dateTime = value;
    return time;
  }

  function displayNumber(value, suffix = '') {
    return typeof value === 'number' && Number.isFinite(value) ? `${value.toLocaleString('zh-CN', { maximumFractionDigits: 10 })}${suffix}` : '—';
  }
  const stockQuote = quote => quote?.feed === 'binance-stock-midpoint';
  const quoteCurrency = quote => stockQuote(quote) ? ' USD' : quote?.feed === 'binance-equity-perp-last' ? ' USDT' : '';
  const stockAmount = value => typeof value === 'number' && Number.isFinite(value) && value > 0 ? displayNumber(value, ' USD') : '—';
  const stockPhase = quote => ({ ON: '隔夜', PRE: '盘前', O: '盘中', POST: '盘后', C: '休市' })[quote?.phase] || '未知';
  const stockWarmup = result => result?.status === 'warming_up' && (stockQuote(result) || result?.market === 'alpaca' && equityStocks()) ? `积累股票历史（需 ${readableDuration(result.window) || '对应窗口'}）` : '';

  function resultHeading(result) {
    if (typeof result.symbol !== 'string' || !result.symbol) return typeof result.rule_id === 'string' ? result.rule_id : '未标识规则';
    const windowSize = typeof result.window === 'string' ? seconds(result.window) : NaN;
    let windowLabel = typeof result.window === 'string' ? result.window : '';
    for (const [unit, label] of [[86400, '天'], [3600, '小时'], [60, '分钟'], [1, '秒']]) {
      if (windowSize > 0 && windowSize % unit === 0) { windowLabel = `${windowSize / unit} ${label}`; break; }
    }
    return [result.symbol, windowLabel, marketLabels[result.market]].filter(Boolean).join(' · ');
  }

  const wideSpreadLabel = '价差过宽 · 暂停警报';
  const spreadRecoveryLabel = '价差已回落 · 等待下一轮评估';

  function renderStatus(data, verifiesStockRank) {
    if (!data || typeof data.running !== 'boolean' || typeof data.dry_run !== 'boolean' || (data.last_results != null && !Array.isArray(data.last_results)) || (data.watch_quotes != null && !Array.isArray(data.watch_quotes))) throw new Error('服务器返回的运行状态格式不完整。');
    state.lastStatus = data;
    state.diagnosticStatusVerified = verifiesStockRank;
    state.diagnosticStatusAt = Date.now();
    const labels = {
      observed: ['已观察', 'neutral'], triggered: ['达到阈值', 'warning'], unavailable: ['休市或数据不可用', 'warning'],
      market_closed: ['市场休市 · 不可评估', 'warning'], market_halted: ['市场停牌或暂停 · 不可评估', 'warning'], disconnected: ['行情连接已断开 · 不可评估', 'warning'],
      wide_spread: [wideSpreadLabel, 'warning'],
      stale: ['行情过期或无效', 'warning'], warming_up: ['等待历史参考价', 'neutral'], invalid_reference: ['历史参考价无效', 'warning'],
      storage_error: ['数据存储异常', 'error'], evaluation_error: ['规则评估异常', 'error']
    };
    const details = {
      'market closed or provider request unavailable; check feed access and network': '市场休市或数据源不可用，请检查数据访问权限与网络。',
      'invalid, future or stale current price': '当前行情无效、时间在未来或已过期。',
      'stock bid-ask spread above limit; display only, alerts suspended': '买卖价差超过上限；当前报价仅供查看，不参与警报或历史参考价。',
      'price storage failed': '当前行情写入失败。', 'reference lookup failed': '历史参考价查询失败。',
      'historical reference unavailable': '缺少窗口内合格的历史参考价，暂不评估。',
      'reference storage failed': '历史参考价写入失败。', 'rule evaluation failed': '规则评估失败。'
    };
    $('#running-badge').textContent = data.running ? '监控运行中' : '监控未运行';
    $('#actual-mode').textContent = data.dry_run ? '实际：安全演练' : '实际：正式通知';
    $('#actual-mode').className = `badge ${data.dry_run ? '' : 'warning'}`.trim();
    $('#last-tick').replaceChildren('最近采集：', sourceTime(data.last_tick));
    const fragment = document.createDocumentFragment();
    for (const result of data.last_results || []) {
      if (!result || typeof result !== 'object') continue;
      const card = textNode('article', '', 'result-card');
      const heading = textNode('div', '', 'result-card-heading');
      heading.append(textNode('h3', resultHeading(result)));
      labels.credentials_required = ['警报未启用 · 需要数据凭据', 'warning'];
      const [label, kind] = stockWarmup(result) ? [stockWarmup(result), 'neutral'] : labels[result.status] || [`未知状态（${String(result.status || '未返回')}）`, 'neutral'];
      heading.append(textNode('span', label, `badge ${kind}`));
      card.append(heading);
      const list = document.createElement('dl');
      list.className = 'result-values';
      const positive = value => typeof value === 'number' && Number.isFinite(value) && value > 0;
      const zeroOmitted = positive(result.price) && positive(result.anchor_price) && ['observed', 'triggered', 'evaluation_error'].includes(result.status);
      const change = stockQuote(result) || result.market === 'alpaca' && equityStocks() ? resultChange(result) : typeof result.change_percent === 'number' ? result.change_percent : zeroOmitted ? 0 : undefined;
      const values = [
        [stockQuote(result) ? '买卖报价中间价' : '当前价格', stockQuote(result) ? stockAmount(result.price) : displayNumber(result.price, quoteCurrency(result))], ['参考价格', stockQuote(result) ? stockAmount(result.anchor_price) : displayNumber(result.anchor_price, quoteCurrency(result))], ['窗口涨跌幅', displayNumber(change, '%')],
        [stockQuote(result) ? '报价时间' : '成交时间', sourceTime(result.quote_time)], ['参考时间', sourceTime(result.anchor_time)], ['数据源', typeof result.feed === 'string' ? result.feed : '—'],
        ...(stockQuote(result) ? [['买价', stockAmount(result.bid)], ['卖价', stockAmount(result.ask)], ['市场阶段', stockPhase(result)], ['交易状态', typeof result.trading_status === 'string' && result.trading_status ? result.trading_status : '未知']] : [])
      ];
      for (const [name, value] of values) {
        const pair = document.createElement('div');
        const detail = document.createElement('dd');
        detail.append(value);
        pair.append(textNode('dt', name), detail);
        list.append(pair);
      }
      card.append(list);
      if (typeof result.detail === 'string' && result.detail) card.append(textNode('p', details[result.detail] || result.detail, 'result-detail'));
      if (typeof result.event_id === 'string' && result.event_id) card.append(textNode('p', `事件 ID：${result.event_id}（不代表已送达）`, 'field-hint mono'));
      fragment.append(card);
    }
    $('#result-list').replaceChildren(fragment);
    $('#results-empty').hidden = $('#result-list').children.length > 0;
    $('#results-empty').textContent = '服务器尚无监控结果。请等待监控完成第一轮采集。';
    $('#status-updated').replaceChildren('状态读取于 ', sourceTime(new Date().toISOString()), '；页面可见时每 5 秒更新，不刷新正在编辑的配置。');
    renderAlertHistory(data.recent_events || []);
    state.extremeStatus = data.extreme_status || null;
    const stockStatus = data.stock_extreme_status || null;
    // Catalog credential storage commits before the independent scanner applies
    // a clear. Require the empty, disconnected state, not merely a newer HTTP read.
    const clearApplied = stockStatus?.catalog_count === 0 && stockStatus.connected === false &&
      !stockStatus.bid_connections && !stockStatus.quote_live_count;
    if (verifiesStockRank) {
      const awaitingClear = state.binanceCatalogKnownMissing && !clearApplied;
      // Never promote a directory request made before the common stock status
      // was verified, even if its response arrives after the new status.
      if (state.binanceCatalogAwaitingClear !== awaitingClear ||
          (state.stockRankNeedsRefresh && !awaitingClear)) markStockDirectoryLastRead();
      state.binanceCatalogAwaitingClear = awaitingClear;
      state.stockRankNeedsRefresh = awaitingClear;
      if (!awaitingClear) state.stockExtremeStatus = stockStatus;
      if (!awaitingClear) state.stockWatchDisplay = data.stock_watch_display ?? null;
      state.stockWatchDisplayCurrent = !awaitingClear;
    }
    renderWatchTable();
    renderExtremeView();
    renderDiagnosticMarkets();
    if (stockDirectoryVisible()) refreshStockExtremeDirectory();
    loadSpotDirectory();
  }

  function eventCurrency(e) {
    if (e.market === 'binance_stocks') return 'USD';
    if (e.market === 'alpaca') return e.feed === 'binance-equity-perp-last' ? 'USDT' : 'USD';
    const currencies = ['FDUSD', 'USDT', 'USDC', 'TUSD', 'BUSD', 'BTC', 'ETH', 'BNB', 'EUR', 'USD', 'TRY', 'BRL', 'AUD', 'GBP', 'JPY', 'DAI'];
    return currencies.find(q => e.symbol && e.symbol.endsWith(q) && e.symbol.length > q.length) || 'USDT';
  }

  function timeAgo(value) {
    const date = parseSourceTime(value)?.date;
    if (!date) return '';
    const diff = Math.floor((Date.now() - date.getTime()) / 1000);
    if (diff < 0) return '';
    if (diff < 60) return '刚刚';
    if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
    if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
    if (diff < 86400 * 30) return `${Math.floor(diff / 86400)} 天前`;
    return `${Math.floor(diff / (86400 * 30))} 个月前`;
  }

  function renderAlertHistory(events = state.recentEvents || []) {
    state.recentEvents = Array.isArray(events) ? events : [];
    const listEl = $('#alert-history-list');
    const emptyEl = $('#alert-history-empty');
    const countEl = $('#alert-history-count');
    if (!listEl || !emptyEl) return;

    const allEvents = state.recentEvents;
    const filter = state.historyFilter || 'all';
    const isCrypto = event => ['binance', 'binance_futures'].includes(event.market);
    const isEquity = event => ['alpaca', 'binance_stocks'].includes(event.market);
    const filtered = filter === 'all' ? allEvents : allEvents.filter(filter === 'binance' ? isCrypto : isEquity);

    if (countEl) {
      countEl.textContent = `最近记录：${allEvents.length} 次触发（最多 50 条）`;
    }

    const binanceCount = allEvents.filter(isCrypto).length;
    const alpacaCount = allEvents.filter(isEquity).length;
    const btnAll = $('[data-history-filter="all"]');
    const btnBinance = $('[data-history-filter="binance"]');
    const btnAlpaca = $('[data-history-filter="alpaca"]');
    if (btnAll) btnAll.textContent = `全部 (${allEvents.length})`;
    if (btnBinance) btnBinance.textContent = `数字货币 (${binanceCount})`;
    if (btnAlpaca) btnAlpaca.textContent = `美股 (${alpacaCount})`;

    document.querySelectorAll('[data-history-filter]').forEach(btn => {
      btn.classList.toggle('active', btn.dataset.historyFilter === filter);
    });

    if (filtered.length === 0) {
      listEl.replaceChildren();
      emptyEl.hidden = false;
      emptyEl.textContent = allEvents.length === 0
        ? '尚无警报触发历史。当行情达到设定阈值触发警报时，将在此自动展示。'
        : `当前筛选（${filter === 'binance' ? '数字货币' : '美股'}）下暂无触发历史。`;
      return;
    }

    emptyEl.hidden = true;
    const fragment = document.createDocumentFragment();
    for (const e of filtered) {
      if (!e || typeof e !== 'object') continue;
      const card = document.createElement('article');
      const extremePeriod = ({ 300: '5m', 3600: '1h', 14400: '4h', 86400: '24h' })[seconds(e.window)];
      const extremeEvent = (isCrypto(e) || e.market === 'binance_stocks') && !e.webhook_id && extremePeriod && e.rule_id === `extreme-${e.market}-${e.symbol}-${extremePeriod}`;
      const exchange24h = extremeEvent && isCrypto(e) && seconds(e.window) === 86400;
      const isDown = e.direction === 'down' || (typeof e.change_percent === 'number' && e.change_percent < 0);
      card.className = `history-card ${isDown ? 'direction-down' : 'direction-up'}`;

      const currency = eventCurrency(e);
      const marketName = e.market === 'binance_stocks' ? '币安美股' : marketLabels[e.market] || '美股';
      const targetObj = (state.baseline?.webhooks || []).find(w => w.id === e.webhook_id);
      const targetName = targetObj ? targetObj.name : '';

      // Header row
      const header = textNode('div', '', 'history-card-header');
      const titleGroup = textNode('div', '', 'history-title-group');
      titleGroup.append(textNode('span', marketName, 'badge'));
      titleGroup.append(textNode('strong', e.symbol, 'history-symbol'));

      const changeNum = typeof e.change_percent === 'number' && Number.isFinite(e.change_percent) ? Math.abs(e.change_percent).toFixed(2) : '--';
      const changeStr = `${isDown ? '下跌' : '上涨'} ${changeNum}%`;
      titleGroup.append(textNode('span', changeStr, `condition-pill pill-move ${isDown ? 'negative' : 'positive'}`));

      if (e.window) {
        titleGroup.append(textNode('span', exchange24h ? '交易所滚动24小时统计' : `回看 ${formatWindowSummary(e.window)}`, 'condition-pill pill-window'));
      }
      if (typeof e.threshold_percent === 'number' && Number.isFinite(e.threshold_percent)) {
        titleGroup.append(textNode('span', `阈值 ≥ ${e.threshold_percent}%`, 'condition-pill'));
      }
      if (targetName) {
        titleGroup.append(textNode('span', `目标: ${targetName}`, 'condition-pill pill-target'));
      }
      titleGroup.append(textNode('span', e.test ? '安全演练触发' : '正式模式触发', 'badge'));
      header.append(titleGroup);

      const timeGroup = textNode('div', '', 'history-time-group');
      timeGroup.append(sourceTime(e.created_at, 'history-time'));
      const ago = timeAgo(e.created_at);
      if (ago) timeGroup.append(textNode('span', `(${ago})`, 'muted'));
      header.append(timeGroup);
      card.append(header);

      // Body
      const body = textNode('div', '', 'history-card-body');

      // Reason
      const reasonRow = textNode('div', '', 'history-reason');
      const reasonLabel = textNode('strong', '触发原因：');
      const reasonText = textNode('span', `${exchange24h ? '交易所滚动24小时统计' : `滚动窗口 ${formatWindowSummary(e.window)}`}，实际${isDown ? '下跌' : '上涨'} ${changeNum}%，达到 ≥ ${e.threshold_percent}%`);
      reasonRow.append(reasonLabel, reasonText);
      body.append(reasonRow);
      const webhookStates = { not_queued: '未入队', pending: '待发送', accepted: 'HTTP 请求已接受（不代表最终送达）', failed: '发送失败', cancelled: '已取消', expired: '已过期' };
      const webhook = e.webhook_status === 'not_queued' && extremeEvent ? '未入队（极端事件不触发 Webhook）' : webhookStates[e.webhook_status] || '投递状态未知';
      body.append(textNode('p', `Webhook：${webhook}。触发记录不代表 Telegram 或电话已送达；此处无 Telegram 送达证明。`, 'field-hint'));

      // Prices
      const priceRow = textNode('div', '', 'history-prices');
      const curPriceText = `当前触发价：${displayNumber(e.price, currency ? ' ' + currency : '')}`;
      const anchorPriceText = `参考基准价：${displayNumber(e.anchor_price, currency ? ' ' + currency : '')}`;
      priceRow.append(textNode('span', curPriceText));
      priceRow.append(textNode('span', '·', 'history-sep'));
      priceRow.append(textNode('span', anchorPriceText));
      const historyQuoteTime = (label, value) => {
        const text = textNode('span', label, 'muted');
        text.append(sourceTime(value));
        return text;
      };
      if (e.quote_time) {
        priceRow.append(textNode('span', '·', 'history-sep'));
        priceRow.append(historyQuoteTime('行情时间：', e.quote_time));
      }
      priceRow.append(historyQuoteTime('参考时间：', e.anchor_time));
      body.append(priceRow);

      // Meta
      const metaRow = textNode('div', '', 'history-meta');
      metaRow.append(textNode('span', `事件 ID：${e.event_id || '—'}`, 'muted mono'));
      if (e.feed) {
        metaRow.append(textNode('span', `数据源：${e.feed}`, 'muted'));
      }
      body.append(metaRow);

      card.append(body);
      fragment.append(card);
    }
    listEl.replaceChildren(fragment);
  }

  function renderCryptoExtremeHealth(st) {
    $('#extreme-market-counts').textContent = st ? `${state.statusOffline ? '上次读取 · ' : ''}已接收 ${st.spot_count ?? '—'} 现货 + ${st.futures_count ?? '—'} 合约交易对` : '等待行情接入';
    const updated = parseSourceTime(st?.last_updated)?.date.getTime();
    const stale = !Number.isFinite(updated) || Date.now() - updated > 30000 || updated > Date.now() + 5000;
    const health = state.statusOffline ? '状态读取失败：下方仅保留上次榜单，不能视为当前行情。'
      : !st ? '尚未读取榜单状态。' : stale ? '榜单更新时间已过期或无效，不能视为实时行情。' : '榜单更新已读取；交易对新鲜度请以行情时间与连接状态为准。';
    const connected = key => typeof st?.[key] === 'boolean' ? st[key] ? '已连接' : '断开' : '连接状态未提供';
    const connections = `现货：${connected('spot_connected')}；合约：${connected('futures_connected')}。`;
    const receives = `最近接收：${displayTime(st?.last_receive)}；现货：${displayTime(st?.spot_last_receive)}；合约：${displayTime(st?.futures_last_receive)}。`;
    const staleCount = Number.isInteger(st?.stale_count) ? `过期交易对：${st.stale_count}。` : '过期覆盖数未提供。';
    const sourceSummary = `现货：${connected('spot_connected')} · 合约：${connected('futures_connected')} · 过期交易对：${Number.isInteger(st?.stale_count) ? st.stale_count : '未提供'}`;
    const compactHealth = !st ? health : `${state.statusOffline || stale ? health + ' ' : ''}${state.statusOffline ? '上次读取：' : ''}${sourceSummary}`;
    const healthMessage = $('#extreme-data-health');
    message(healthMessage, compactHealth, state.statusOffline || stale || st?.spot_connected === false || st?.futures_connected === false ? 'warning' : '');
    if (st && !stale && !state.statusOffline) healthMessage.append(' · 榜单更新 ', sourceTime(st.last_updated));
    $('#extreme-source-diagnostics').textContent = `${health} 榜单更新：${displayTime(st?.last_updated)}。${connections} ${receives} ${staleCount}`;
    $('#extreme-source-scope').textContent = '仅覆盖币安 USDT 现货与 USDⓈ-M USDT 合约，不含其他报价及 COIN-M 币本位合约。数量为已接收的新鲜交易对，不代表独立币种数或完整上市覆盖。各分榜显示对应市场排名；页面约每 5 秒读取状态，不保证每个交易对均有新报价。';
    $('#extreme-source-windows').textContent = '5m / 1h / 4h 需积累真实历史。24h 为交易所滚动统计口径，使用实际参考时刻；现货日窗按分钟对齐，可能比 24 小时多不足 1 分钟。';
  }

  function renderStockExtremeHealth(st) {
    const lastRead = state.statusOffline || state.stockRankNeedsRefresh;
    const hasCount = key => Number.isSafeInteger(st?.[key]) && st[key] >= 0;
    const liveBidCount = hasCount('quote_live_count');
    const snapshotCount = hasCount('snapshot_count');
    const bidConnections = hasCount('bid_connections');
    const bidSubscribed = hasCount('bid_subscribed');
    const snapshotFailed = typeof st?.snapshot_error === 'string' && st.snapshot_error !== '';
    const priceFeed = liveBidCount || snapshotCount || bidConnections || bidSubscribed || snapshotFailed ? '价格行情' : '行情';
    const liveSubset = liveBidCount ? `（其中实时买一 ${st.quote_live_count}）` : '';
    const snapshots = snapshotCount ? ` · 买一快照 ${st.snapshot_count}` : '';
    $('#extreme-market-counts').textContent = st ? `${lastRead ? '上次读取 · ' : ''}目录 ${st.catalog_count} · 新鲜 ${st.fresh_count}${liveSubset}${snapshots} · 历史 ${st.historical_count} · 尚无可用报价 ${st.unavailable_count}` : '等待币安美股目录与行情';
    const receive = parseSourceTime(st?.last_receive)?.date.getTime();
    const stale = !Number.isFinite(receive) || Date.now() - receive > 20000 || receive > Date.now() + 5000;
    const health = state.statusOffline ? '状态读取失败：仅保留上次榜单，不能视为当前行情。' : lastRead ? '尚未核实当前币安美股行情状态。' : !st ? '尚未读取币安美股状态。'
      : !st.connected ? `${priceFeed}连接断开或尚未接入。` : stale ? `尚无新鲜${priceFeed}更新。` : `${priceFeed}已连接。`;
    const catalogWarning = st?.catalog_error ? ' 目录更新失败，覆盖情况以最近成功获取的目录为准。' : '';
    const snapshotWarning = snapshotFailed ? ' 买一快照查询失败。' : '';
    message($('#extreme-data-health'), `${health}${lastRead ? '' : catalogWarning + snapshotWarning}`, lastRead || !st?.connected || stale || catalogWarning || snapshotFailed ? 'warning' : '');
    const bidDiagnostics = bidConnections || bidSubscribed ? ` 买一连接数：${bidConnections ? st.bid_connections : '—'}；已订阅标的：${bidSubscribed ? st.bid_subscribed : '—'}。` : '';
    $('#extreme-source-diagnostics').textContent = `${lastRead && st ? '上次读取 · ' : ''}目录更新：${displayTime(st?.catalog_at)}。${priceFeed === '价格行情' ? '价格行情' : ''}最近接收：${displayTime(st?.last_receive)}。${bidDiagnostics}`;
    $('#extreme-source-scope').textContent = '币安美股使用 USD 报价。榜单优先使用实时买一，买一榜暂无结果时显示可用的原始价格榜；同一个窗口的涨跌榜不混用两种价格。Telegram 通知仍只用原始价格，不使用买一或快照。新鲜报价不证明当前可交易。';
    $('#extreme-source-windows').textContent = '各窗口只比较同一来源的有效现价与历史参考价。买一历史在进程运行期间积累；快照、已过期报价和其他来源不补进实时买一榜。';
  }

  function setExtremeSelection(selector, key, selected) {
    document.querySelectorAll(selector).forEach(button => {
      const active = button.dataset[key] === selected;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
    });
  }

  const stockRankMaxAge = 20_000; // Matches stockradar.FreshAge for bids and original prices.
  let stockRankExpiryTimer;

  function renderExtremeView() {
    const market = state.extremeMarket;
    const stocks = market === 'binance_stocks';
    const st = stocks ? state.stockExtremeStatus : state.extremeStatus;
    setExtremeSelection('[data-extreme-market]', 'extremeMarket', market);
    setExtremeSelection('[data-extreme-crypto]', 'extremeCrypto', state.extremeCrypto);
    $('#extreme-crypto-filter').hidden = stocks;
    $('#extreme-stock-directory').hidden = !stocks;
    syncSpotDirectoryVisibility();
    $('#extreme-scope-label').textContent = stocks ? 'USD · 现货股票' : state.extremeCrypto === 'binance_futures' ? 'USDⓈ-M · USDT 合约' : 'USDT · 现货';
    $('#extreme-rank-price-note').hidden = !stocks;
    if (stocks) renderStockExtremeHealth(st);
    else renderCryptoExtremeHealth(st);

    renderExtremeSettings();
    renderExtremeRankings();
  }

  function renderExtremeRankings() {
    window.clearTimeout(stockRankExpiryTimer);
    const market = state.extremeMarket;
    const stocks = market === 'binance_stocks';
    const rankMarket = stocks ? market : state.extremeCrypto;
    const currency = stocks ? 'USD' : 'USDT';
    const st = stocks ? state.stockExtremeStatus : state.extremeStatus;
    const win = state.extremeWindow[market] || (stocks ? '5m' : '24h');
    setExtremeSelection('[data-extreme-window]', 'extremeWindow', win);
    const directions = ['gainers', 'losers'];
    const rowsFor = board => (board?.[win] || []).filter(item => item.market === rankMarket);
    const now = Date.now();
    const rankLastRead = state.statusOffline || (stocks && state.stockRankNeedsRefresh);
    let nextExpiry = Infinity;
    const currentStockRows = rows => rankLastRead ? rows : rows.filter(item => {
      const time = parseSourceTime(item.quote_time)?.date.getTime();
      const expiry = time + stockRankMaxAge + 1;
      if (!(time <= now && now < expiry)) return false;
      nextExpiry = Math.min(nextExpiry, expiry);
      return true;
    });
    const bidRows = stocks && Object.fromEntries(directions.map(side => [side, currentStockRows(rowsFor(st?.bid_rank?.[side]))]));
    const hasBidRows = stocks && directions.some(side => bidRows[side].length > 0);
    const useBid = stocks && !!st?.bid_rank && (hasBidRows || !directions.some(side => rowsFor(st?.[side]).length > 0));
    const rankSource = useBid ? (rankLastRead ? '买一（上次读取）' : hasBidRows ? '实时买一' : '买一')
      : stocks ? `原始价格${rankLastRead ? '（上次读取）' : ''}` : '';
    document.querySelectorAll('#extreme-panel .rank-columns').forEach(columns => {
      columns.children[0].textContent = stocks ? '标的' : '交易对';
      columns.children[1].textContent = `${rankLastRead ? '上次读取报价' : useBid ? '买一价' : '最新价'} · ${currency}`;
      columns.children[2].textContent = `${win} 涨跌幅`;
    });
    const separate = !stocks && directions.some(side => ['spot', 'futures'].some(prefix => st && Object.hasOwn(st, `${prefix}_${side}`)));
    // Legacy-only fixtures may serve Spot. Never mix them into dedicated boards or Futures.
    const cryptoBoard = direction => separate ? st?.[`${rankMarket === 'binance' ? 'spot' : 'futures'}_${direction}`] : rankMarket === 'binance' ? st?.[direction] : undefined;
    $('#extreme-panel').querySelectorAll('.ranking-board-caption').forEach(label => { label.textContent = stocks || separate ? 'TOP 10' : '总榜前十 · 筛选'; });
    for (const direction of directions) {
      const title = direction === 'gainers' ? '涨幅榜' : '跌幅榜';
      $(`#extreme-${direction}-title`).textContent = rankSource ? `${title} · ${rankSource}` : title;
      const board = stocks ? st?.[direction] : cryptoBoard(direction);
      const rows = useBid ? bidRows[direction] : stocks ? currentStockRows(rowsFor(board)) : rowsFor(board);
      renderRankList($(`#extreme-${direction}-list`), $(`#extreme-${direction}-empty`), rows, win, currency, separate, direction, useBid, rankLastRead);
      if (stocks && rows.length === 0) {
        const opposite = direction === 'gainers' ? 'losers' : 'gainers';
        const oppositeRows = useBid ? bidRows[opposite] : currentStockRows(rowsFor(st?.[opposite]));
        $(`#extreme-${direction}-empty`).textContent = stockRankEmptyReason(st, win, direction, useBid, rankLastRead, oppositeRows.length > 0);
      } else if (!stocks && rows.length === 0) {
        const prefix = rankMarket === 'binance' ? 'spot' : 'futures';
        const other = direction === 'gainers' ? 'losers' : 'gainers';
        const opposite = cryptoBoard(other);
        $(`#extreme-${direction}-empty`).textContent = cryptoRankEmptyReason(st, win, direction, prefix, rowsFor(opposite).length > 0);
      }
    }
    if (state.tab === 'extreme' && !document.hidden && Number.isFinite(nextExpiry)) {
      stockRankExpiryTimer = window.setTimeout(renderExtremeRankings, nextExpiry - Date.now());
    }
  }

  function cryptoRankEmptyReason(st, win, direction, prefix, hasOpposite) {
    const market = prefix === 'spot' ? '现货' : '合约';
    const side = direction === 'gainers' ? '上涨' : '下跌';
    const lead = `暂无 ${win} ${market}${side}标的。`;
    const connected = st?.[`${prefix}_connected`];
    if (state.statusOffline || !st || typeof connected !== 'boolean') return `${lead}状态未核实，请等待当前行情状态读取。`;
    if (!connected) return `${lead}${market}行情连接已断开或尚未接入。`;
    if (st[`${prefix}_count`] === 0) return `${lead}没有新鲜${market}行情；等待有效报价。`;
    if (hasOpposite) return `${lead}当前仅有${direction === 'gainers' ? '下跌' : '上涨'}方向入榜；其他标的可能持平或缺少参考价。`;
    return win === '24h' ? `${lead}可能缺少新鲜报价或交易所滚动 24h 统计，也可能持平或方向不符。`
      : `${lead}可能缺少新鲜报价或 ${win} 真实历史参考价，需继续积累；也可能价格持平或方向不符。`;
  }

  function stockRankEmptyReason(st, win, direction, useBid, lastRead, hasOpposite) {
    const side = direction === 'gainers' ? '上涨' : '下跌';
    const source = useBid ? '买一' : '原始价格';
    const lead = `暂无 ${win} ${side}标的。`;
    if (lastRead || !st || typeof st.connected !== 'boolean') return `${lead}状态未核实，不能判断当前排行；请等待状态读取。`;
    if (st.connected === false) return `${lead}行情连接已断开或尚未接入；不能据此判断休市。`;
    const fresh = useBid ? st.quote_live_count : st.fresh_count;
    if (fresh === 0) return `${lead}没有新鲜${source}行情；需有效的当前报价，不据此判断交易时段。`;
    if (hasOpposite) return `${lead}当前仅有${direction === 'gainers' ? '下跌' : '上涨'}方向入榜；其他标的可能持平、方向不符或缺少同源${source}历史参考价。`;
    if (Number.isSafeInteger(fresh) && fresh > 0) return `${lead}已收到新鲜${useBid ? '买一' : '报价（不保证原始价格榜具备合格现价）'}；可能缺少 ${win} 同源历史参考价，需继续积累；也可能价格持平或方向不符。`;
    return `${lead}可能缺少有效的当前${source}或对应窗口的真实历史参考价，也可能价格持平或涨跌方向不符；新鲜行情覆盖数未知。`;
  }

  function markStockRankLastRead() {
    state.diagnosticStatusVerified = false;
    renderDiagnosticMarkets();
    state.stockRankGeneration += 1;
    state.stockRankNeedsRefresh = true;
    state.stockWatchDisplayCurrent = false;
    markStockDirectoryLastRead();
    renderWatchTable();
    if (state.authenticated && state.extremeMarket === 'binance_stocks' && $('#extreme-panel')) {
      renderExtremeView();
    }
  }

  function invalidateRuntimeStatus() {
    state.lastStatus = null;
    state.stockWatchDisplay = null;
    markStockRankLastRead();
  }

  const stockDirectoryLimit = 50;
  const lastReadQuote = '上次读取 · 非实时';
  const newStockDirectory = () => ({ query: '', offset: 0, total: 0, loaded: false, items: [], cap: null, lastRead: false, request: 0, timer: null, busy: null });
  let stockDirectory = newStockDirectory();
  const stockDirectoryVisible = () => state.authenticated && !state.loggingOut && state.tab === 'extreme' && state.extremeMarket === 'binance_stocks';
  function markStockDirectoryLastRead() {
    stockDirectory.request += 1;
    stockDirectory.lastRead = true;
    if (stockDirectory.loaded) renderStockDirectory();
  }

  function refreshStockExtremeDirectory() {
    loadStockDirectory();
    const saved = savedExtreme('binance_stocks');
    // Recheck along with the visible status poll, even for a previously configured key.
    // This is a local saved-state GET, not an upstream directory request.
    const checkReadiness = saved?.enabled && saved.notify_wechat && !state.baseline.dry_run && !state.stockRankNeedsRefresh &&
      state.lastStatus?.running && !state.lastStatus.dry_run && state.stockExtremeStatus?.connected === true;
    // A verified missing Key can be replaced in another session, including
    // while hidden or muted. Do not require a verified scanner to find it.
    if (!document.hidden && !state.statusOffline && (state.binanceCatalogKnownMissing || checkReadiness)) refreshBinanceCatalog();
  }

  function resetStockDirectory() {
    window.clearTimeout(stockDirectory.timer);
    stockDirectory = newStockDirectory();
  }

  function stockDirectoryControls() {
    const { offset, total, loaded } = stockDirectory;
    $('#extreme-stock-page').textContent = !loaded ? '' : total ? `${offset + 1}–${Math.min(total, offset + stockDirectoryLimit)} / ${total} 个标的` : '0 个标的';
    $('#extreme-stock-prev').disabled = !loaded || offset === 0;
    $('#extreme-stock-next').disabled = !loaded || offset + stockDirectoryLimit >= total;
  }

  function changeStockDirectory(query, offset, delayed = false) {
    window.clearTimeout(stockDirectory.timer);
    Object.assign(stockDirectory, { query, offset, loaded: false, items: [], lastRead: false, request: stockDirectory.request + 1, timer: null });
    renderStockDirectory();
    stockDirectoryControls();
    message($('#extreme-stock-list-message'), '正在读取币安美股目录…');
    if (delayed) stockDirectory.timer = window.setTimeout(() => { stockDirectory.timer = null; loadStockDirectory(); }, 200);
    else loadStockDirectory();
  }

  function renderStockDirectory() {
    const { items, lastRead, cap } = stockDirectory;
    const cached = lastRead || state.statusOffline || state.stockRankNeedsRefresh;
    const summary = $('#extreme-stock-cap-summary');
    summary.replaceChildren();
    if (cap && (cap.count > 0 || cap.status === 'ready' || cap.status === 'stale')) {
      const order = cap.count > 0 ? `市值从高到低 · 目录中 ${cap.count} 个有市值` : '目录中 0 个标的匹配市值快照，当前按代码排序';
      summary.append(`${cached ? '上次读取 · ' : ''}${order} · 来源：${cap.source || '已导入数据'} · 数据截至：`, sourceTime(cap.at), '。');
      if (cap.count > 0) summary.append('无市值的标的排在末尾，按代码排序；ETF 不用基金规模代替市值。');
      if (cap.status === 'stale') summary.append(' 市值快照已过期，仅供参考。');
      else if (cap.count === 0) summary.append(' 市值快照在有效期内。');
      if (cap.error) summary.append(cap.count > 0 ? ' 市值更新失败，现有排序使用上次有效数据。' : ' 市值更新失败，显示上次成功导入的快照信息。');
    } else if (cap) {
      summary.textContent = `${cap.error ? '市值数据不可用' : '暂无可用市值'}，当前按代码排序。`;
    }
    const labels = { fresh: cached ? lastReadQuote : '新鲜报价', historical: '历史报价', unavailable: '尚无可用报价' };
    const fragment = document.createDocumentFragment();
    for (const item of items) {
      const row = document.createElement('tr');
      const symbol = textNode('th', item.symbol);
      symbol.scope = 'row';
      const snapshot = item.state === 'snapshot' || (item.state === 'historical' && item.price_kind === 'bid' && !!item.queried_at);
      const hasQuote = snapshot || item.state === 'fresh' || item.state === 'historical';
      const price = textNode('td', hasQuote ? stockAmount(item.price) : '—');
      let label = Object.hasOwn(labels, item.state) ? labels[item.state] : '状态未知';
      if (snapshot) label = item.state === 'historical' ? '历史买一快照' : cached ? '上次读取 · 买一快照' : '买一快照';
      else if (item.state === 'fresh' && item.price_kind === 'bid') label = cached ? `${lastReadQuote} · 买一` : '实时买一';
      else if (item.state === 'historical' && item.price_kind === 'bid') label = '历史买一';
      else if (item.state === 'fresh' && item.price_kind === 'price') label = cached ? `${lastReadQuote} · 价格` : '新鲜价格';
      else if (item.state === 'historical' && item.price_kind === 'price') label = '历史价格';
      const status = textNode('td', label);
      const when = textNode('td', '—');
      if (snapshot) {
        when.replaceChildren('查询时间：', sourceTime(item.queried_at));
      } else if (hasQuote) {
        const source = sourceTime(item.quote_time);
        when.replaceChildren(source);
        if (source.matches('time') && item.phase) when.append(textNode('span', ` · ${stockPhase(item)}`, 'muted'));
      }
      const capUSD = typeof item.market_cap_usd === 'number' && Number.isFinite(item.market_cap_usd) && item.market_cap_usd > 0 ? item.market_cap_usd : null;
      const capDisplay = capUSD && (capUSD >= 1e8 ? displayNumber(capUSD / 1e8, ' 亿 USD') : displayNumber(capUSD, ' USD'));
      const capCell = textNode('td', capDisplay || '暂无市值', 'stock-market-cap');
      if (capUSD) capCell.title = displayNumber(capUSD, ' USD');
      row.append(symbol, price, status, when, capCell);
      fragment.append(row);
    }
    $('#extreme-stock-table tbody').replaceChildren(fragment);
    $('#extreme-stock-table').hidden = items.length === 0;
  }

  async function loadStockDirectory() {
    if (!stockDirectoryVisible() || stockDirectory.timer !== null || stockDirectory.busy === stockDirectory.request) return;
    const epoch = state.epoch, { query, offset } = stockDirectory;
    const request = ++stockDirectory.request;
    stockDirectory.busy = request;
    const current = () => epoch === state.epoch && request === stockDirectory.request && !state.loggingOut;
    try {
      const params = new URLSearchParams({ q: query, offset, limit: stockDirectoryLimit });
      const page = await api(`/api/stock-extreme-symbols?${params}`);
      if (!current()) return;
      if (!Number.isSafeInteger(page.total) || page.total < 0 || !Array.isArray(page.items) ||
          page.items.length !== Math.min(stockDirectoryLimit, Math.max(0, page.total - offset)) ||
          page.items.some(item => !item || typeof item.symbol !== 'string')) throw new Error('目录响应格式无效');
      if (offset > 0 && offset >= page.total) {
        changeStockDirectory(query, Math.max(0, Math.floor((page.total - 1) / stockDirectoryLimit) * stockDirectoryLimit));
        return;
      }
      const cap = {
        count: Number.isSafeInteger(page.market_cap_count) && page.market_cap_count > 0 ? page.market_cap_count : 0,
        at: typeof page.market_cap_at === 'string' ? page.market_cap_at : '',
        source: typeof page.market_cap_source === 'string' ? page.market_cap_source : '',
        status: page.market_cap_status,
        error: Boolean(page.market_cap_error),
      };
      Object.assign(stockDirectory, { total: page.total, loaded: true, items: page.items, cap,
        lastRead: state.statusOffline || state.stockRankNeedsRefresh || (state.binanceCatalogKnownMissing && page.items.length > 0) });
      renderStockDirectory();
      const empty = query ? '没有匹配的目录标的。' : '尚未取得币安美股目录。';
      message($('#extreme-stock-list-message'), page.items.length ? '' : empty);
    } catch (error) {
      if (!current()) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      stockDirectory.lastRead = true;
      renderStockDirectory();
      message($('#extreme-stock-list-message'), stockDirectory.items.length ? '目录读取失败，仅保留上次读取的目录与报价。' : '目录读取失败，请稍后重试。', 'warning');
    } finally {
      if (epoch === state.epoch && request === stockDirectory.request) {
        stockDirectory.busy = null;
        if (!state.loggingOut) stockDirectoryControls();
      }
    }
  }

  const spotDirectoryLimit = 50;
  const spotDirectoryVisible = () => state.authenticated && !state.loggingOut && state.tab === 'extreme' &&
    state.extremeMarket === 'binance' && state.extremeCrypto === 'binance';
  const newSpotDirectory = () => ({ query: '', offset: 0, page: null, lastRead: false, timer: null, request: null });
  let spotDirectory = newSpotDirectory();

  function invalidateSpotDirectory() {
    window.clearTimeout(spotDirectory.timer);
    spotDirectory.timer = null;
    const request = spotDirectory.request;
    spotDirectory.request = null;
    request?.abort();
    // Cached rows may reappear before either status or directory refresh completes.
    if (spotDirectory.page && !spotDirectory.lastRead) {
      spotDirectory.lastRead = true;
      renderSpotDirectory();
      spotDirectoryControls();
    }
  }

  function resetSpotDirectory() {
    invalidateSpotDirectory();
    spotDirectory = newSpotDirectory();
  }

  function syncSpotDirectoryVisibility() {
    const section = $('#extreme-spot-directory');
    const visible = spotDirectoryVisible();
    if (visible === !section.hidden) return;
    section.hidden = !visible;
    if (visible) loadSpotDirectory();
    else invalidateSpotDirectory();
  }

  function spotDirectoryControls() {
    const { page, query, request, timer } = spotDirectory;
    const range = !page ? '' : page.total ? `${page.offset + 1}–${page.offset + page.items.length} / ${page.total} 个交易对` : '0 个交易对';
    $('#extreme-spot-page').textContent = page && spotDirectory.lastRead ? `上次读取 · ${range}` : range;
    const canPage = page && page.query === query && request === null && timer === null;
    $('#extreme-spot-prev').disabled = !canPage || page.offset === 0;
    $('#extreme-spot-next').disabled = !canPage || page.offset + spotDirectoryLimit >= page.total;
  }

  function changeSpotDirectory(query, offset, delayed = false) {
    if (!spotDirectoryVisible()) return;
    invalidateSpotDirectory();
    Object.assign(spotDirectory, { query, offset });
    if (!validSpotDirectoryQuery(query)) {
      message($('#extreme-spot-list-message'), '搜索词最多 128 字节，请缩短后重试。', 'warning');
      spotDirectoryControls();
      return;
    }
    message($('#extreme-spot-list-message'), '正在读取币安现货目录…');
    if (delayed) {
      spotDirectory.timer = window.setTimeout(() => { spotDirectory.timer = null; loadSpotDirectory(); }, 200);
      spotDirectoryControls();
    } else loadSpotDirectory();
  }

  function renderSpotDirectory() {
    const items = spotDirectory.page?.items || [];
    const labels = { fresh: spotDirectory.lastRead ? lastReadQuote : '最新报价', historical: '历史报价', unavailable: '尚无可用报价' };
    const catalog = $('#extreme-spot-catalog');
    const catalogTime = spotDirectory.page?.catalogAt;
    catalog.replaceChildren();
    catalog.hidden = missingTime(catalogTime);
    if (!catalog.hidden) catalog.append('目录上次成功更新：', sourceTime(catalogTime));
    const fragment = document.createDocumentFragment();
    for (const item of items) {
      const row = document.createElement('tr');
      const symbol = textNode('th', item.symbol);
      symbol.scope = 'row';
      const hasQuote = ['fresh', 'historical'].includes(item.state) && Number.isFinite(item.price) && item.price > 0;
      const amount = hasQuote ? (item.price < 1e-10 ? String(item.price) : displayNumber(item.price)) : '—';
      const price = textNode('td', `${amount} ${item.quote_asset}`);
      const status = textNode('td', labels[hasQuote ? item.state : 'unavailable']);
      const when = document.createElement('td');
      when.append(sourceTime(hasQuote ? item.quote_time : null));
      row.append(symbol, price, status, when);
      fragment.append(row);
    }
    const table = $('#extreme-spot-table');
    table.tBodies[0].replaceChildren(fragment);
    table.hidden = items.length === 0;
  }

  // URLSearchParams and Blob both encode strings as UTF-8, including non-ASCII symbols.
  const validSpotDirectoryQuery = query => new Blob([query]).size <= 128;

  async function loadSpotDirectory() {
    if (!spotDirectoryVisible() || document.hidden || spotDirectory.timer !== null || spotDirectory.request !== null) return;
    const epoch = state.epoch, { query, offset } = spotDirectory;
    if (!validSpotDirectoryQuery(query)) return;
    const request = new AbortController();
    spotDirectory.request = request;
    const notice = $('#extreme-spot-list-message');
    // A detached view has no owner for a pending DOM update.
    const visibleOwner = () => notice.isConnected && epoch === state.epoch && spotDirectoryVisible() && !document.hidden;
    const current = () => spotDirectory.request === request && visibleOwner();
    if (!spotDirectory.page || query !== spotDirectory.page.query || offset !== spotDirectory.page.offset) message(notice, '正在读取币安现货目录…');
    spotDirectoryControls();
    try {
      const params = new URLSearchParams({ q: query, offset, limit: spotDirectoryLimit });
      const page = await api(`/api/spot-extreme-symbols?${params}`, { controller: request });
      if (!current()) return;
      if (!Number.isSafeInteger(page?.total) || page.total < 0 || !Array.isArray(page.items) ||
          page.items.length !== Math.min(spotDirectoryLimit, Math.max(0, page.total - offset)) ||
          page.items.some(item => !item || typeof item.symbol !== 'string' || !item.symbol || typeof item.quote_asset !== 'string' || !item.quote_asset ||
            !['fresh', 'historical', 'unavailable'].includes(item.state))) throw new Error('目录响应格式无效');
      if (offset > 0 && offset >= page.total) {
        changeSpotDirectory(query, Math.max(0, Math.floor((page.total - 1) / spotDirectoryLimit) * spotDirectoryLimit));
        return;
      }
      const catalogTime = typeof page.catalog_at === 'string' ? page.catalog_at : '';
      const confirmed = Boolean(parseSourceTime(catalogTime)) || page.total > 0;
      const catalogError = typeof page.catalog_error === 'string' && Boolean(page.catalog_error);
      if (confirmed) {
        spotDirectory.page = { total: page.total, items: page.items, query, offset, catalogAt: catalogTime };
      }
      spotDirectory.lastRead = !confirmed && Boolean(spotDirectory.page);
      renderSpotDirectory();
      const empty = confirmed && !page.items.length ? (query ? '没有匹配的现货交易对。' : '目录暂无现货交易对。') : '';
      if (catalogError && confirmed) message(notice, `目录更新失败，当前使用上次成功取得的目录。${empty}`, 'warning');
      else if (!confirmed) {
        const pending = `尚未取得币安现货目录${catalogError ? '，目录更新失败，请稍后重试' : '，等待首次载入'}。`;
        message(notice, `${pending}${spotDirectory.lastRead ? '下方保留上次读取结果，不代表当前行情。' : ''}`, catalogError ? 'warning' : '');
      } else message(notice, empty);
    } catch (error) {
      if (!current()) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      spotDirectory.lastRead = Boolean(spotDirectory.page);
      renderSpotDirectory();
      message(notice, spotDirectory.page ? '目录读取失败，下方保留上次读取结果，不代表当前行情。' : '目录读取失败，请稍后重试。', 'warning');
    } finally {
      if (spotDirectory.request === request) {
        spotDirectory.request = null;
        if (visibleOwner()) spotDirectoryControls();
      }
    }
  }

  function renderRankList(container, emptyEl, items, activeWin, currency, marketRanking, direction, useBid, lastRead) {
    if (!container || !emptyEl) return;
    if (!items || items.length === 0) {
      container.replaceChildren();
      emptyEl.hidden = false;
      if (useBid) {
        emptyEl.textContent = `暂无 ${activeWin} ${direction === 'gainers' ? '上涨' : '下跌'}标的。需有新鲜买一和同源历史参考价，也可能价格持平或方向不符。目录仍显示可用报价。`;
        return;
      }
      emptyEl.textContent = currency === 'USD'
        ? `暂无 ${activeWin} ${direction === 'gainers' ? '上涨' : '下跌'}标的。可能缺少有效的当前原始价格或对应窗口的真实历史参考价，也可能价格持平或涨跌方向不符。`
        : marketRanking ? `暂无 ${activeWin} 异动数据；需当前报价和真实历史参考。` : `总榜暂无符合筛选的 ${activeWin} 数据。`;
      return;
    }
    emptyEl.hidden = true;
    const fragment = document.createDocumentFragment();
    items.forEach((item, idx) => {
      const row = document.createElement('div');
      row.className = 'rank-item';

      const left = document.createElement('div');
      left.className = 'rank-left';

      const pos = textNode('span', `#${idx + 1}`, 'rank-pos');
      const symWrap = document.createElement('div');
      symWrap.className = 'rank-symbol-wrap';

      const symName = textNode('span', item.symbol, 'rank-symbol');
      const tagsRow = document.createElement('div');
      tagsRow.className = 'rank-tags-row';

      const isSpot = item.market === 'binance';
      const mktTag = textNode('span', currency === 'USD' ? '美股' : isSpot ? '现货' : '合约', 'rank-tag');
      tagsRow.append(mktTag);

      symWrap.append(symName, tagsRow);
      left.append(pos, symWrap);

      const right = document.createElement('div');
      right.className = 'rank-right';

      const priceCol = document.createElement('div');
      priceCol.className = 'rank-price-col';
      const priceText = displayNumber(item.price, ` ${currency}`);
      const priceEl = textNode('span', priceText, 'rank-price');
      priceCol.append(priceEl);
      const quoteLabel = `${lastRead ? `${lastReadQuote} · ` : ''}行情时间：`;
      const quoteTime = textNode('span', quoteLabel, 'field-hint rank-quote-time');
      quoteTime.append(sourceTime(item.quote_time));
      symWrap.append(quoteTime);

      // Mini-pills for other windows
      const otherPills = document.createElement('div');
      otherPills.className = 'rank-other-pills';
      for (const w of ['5m', '1h', '4h', '24h']) {
        if (w === activeWin) continue;
        const hasKey = 'has_' + w;
        const chgKey = 'change_' + w;
        if (item[hasKey]) {
          const chg = item[chgKey];
          const sign = chg > 0 ? '+' : '';
          const p = textNode('span', `${w}:${sign}${chg.toFixed(1)}%`);
          otherPills.append(p);
        }
      }
      priceCol.append(otherPills);

      // Active window change pill
      const changeNum = item.change || 0;
      const isPositive = changeNum >= 0;
      const sign = isPositive ? '+' : '';
      const pill = textNode('span', `${sign}${changeNum.toFixed(2)}%`, `rank-pill ${isPositive ? 'positive' : 'negative'}`);

      right.append(priceCol, pill);
      row.append(left, right);
      fragment.append(row);
    });
    container.replaceChildren(fragment);
  }

  const savedExtreme = market => state.baseline?.[extremeConfigKeys[market]];
  const extremeEdit = (market, section) => state.extremeEdits[market]?.[section];
  const extremeSaving = (market, section) => state.extremeSaving?.market === market && state.extremeSaving?.section === section;
  function extremeDirty(market, section) {
    const saved = savedExtreme(market), draft = extremeEdit(market, section);
    if (!saved || draft === undefined) return false;
    return section === 'notifications' ? draft !== saved.notify_wechat : extremeWindows.some(win => Number(draft[win]) !== saved[`threshold_${win}`]);
  }

  function hasExtremeDrafts() {
    return Object.keys(extremeConfigKeys).some(market => Object.keys(extremeSections).some(section => extremeDirty(market, section)));
  }

  function showExtremeEditor(toggle, open) {
    document.getElementById(toggle.getAttribute('aria-controls')).hidden = !open;
    toggle.setAttribute('aria-expanded', String(open));
  }

  function closeExtremeEditors() {
    for (const { toggle } of Object.values(extremeSections)) showExtremeEditor($(toggle), false);
  }

  function updateExtremeControls() {
    const market = state.extremeMarket;
    const busy = state.extremeSaving || state.saving || state.watchSaving || state.loading || state.loggingOut;
    const readOnly = !savedExtreme(market);
    for (const [section, info] of Object.entries(extremeSections)) {
      $(info.button).disabled = Boolean(readOnly || !extremeDirty(market, section) || busy || state.conflict || state.webhookTesting);
      $(info.button).textContent = extremeSaving(market, section) ? '正在保存并核对…' : `保存${info.title}`;
    }
    $('#extreme-config-section').querySelectorAll('input, [data-extreme-notify]').forEach(input => { input.disabled = readOnly; });
    $('#reload-extreme-btn').disabled = Boolean(busy);
    $('#reload-extreme-btn').textContent = state.conflict ? '重新载入确认结果' : hasExtremeDrafts() ? '放弃更改，重新载入' : '重新载入配置';
    $('#extreme-conflict').hidden = !state.conflict;
  }

  function setExtremeNotice(market, section, text, kind = '') {
    (state.extremeNotices[market] ??= {})[section] = { text, kind };
    if (market === state.extremeMarket) message($(extremeSections[section].notice), text, kind);
  }

  function extremeNotificationPause(market, saved) {
    if (!saved.enabled) return '：已保存配置未启用扫描。';
    if (state.baseline.dry_run) return '：已保存的运行模式为安全演练。';
    const runtime = state.lastStatus;
    const stocks = market === 'binance_stocks';
    if (state.conflict) return '（状态未知）：配置尚未核实，请重新载入。';
    if (stocks && state.binanceCatalog?.configured === false) return '：未配置目录 Key。';
    if (state.statusOffline || !runtime || (stocks && state.stockRankNeedsRefresh)) return '（状态未知）：尚未核实当前运行状态。';
    if (!runtime.running) return '：监控未运行。';
    if (runtime.dry_run) return '：运行端处于安全演练。';
    const scanner = stocks ? state.stockExtremeStatus : runtime.extreme_status;
    const applied = scanner?.config;
    if (applied?.enabled === false || applied?.notify_wechat === false) return '：运行端未启用此市场的通知。';
    if (applied?.enabled !== true || applied?.notify_wechat !== true) return '（状态未知）：尚未核实运行端通知配置。';
    if (!extremeRuleValues.every(key => Number.isFinite(applied[key]) && applied[key] > 0 && Number.isFinite(saved[key]) && saved[key] > 0)) {
      return '（状态未知）：尚未核实运行端或已保存的阈值与冷却时间。';
    }
    // Extreme events are chat-only; the scanner ignores saved Webhook metadata.
    if (extremeRuleValues.some(key => applied[key] !== saved[key])) return '：运行端与已保存的阈值或冷却时间不一致。';
    if (stocks) {
      if (scanner.connected === false) return '：美股行情连接已断开。';
      if (scanner.alerts_ready === false) return '：美股警报记录功能不可用。';
      if (['Binance Stocks directory settings could not be read', 'Binance Stocks directory rejected its API key'].includes(scanner.catalog_error)) return '：美股目录凭据不可用。';
      if (scanner.connected !== true || scanner.alerts_ready !== true || state.binanceCatalog?.configured !== true) return '（状态未知）：尚未核实美股行情连接、警报记录功能或目录凭据。';
    } else if (scanner.spot_connected !== true && scanner.futures_connected !== true) {
      return scanner.spot_connected === false && scanner.futures_connected === false
        ? '：数字货币现货与合约行情连接已断开。'
        : '（状态未知）：尚未核实数字货币行情连接。';
    }
    return '';
  }

  function renderExtremeSettings() {
    const market = state.extremeMarket;
    const saved = savedExtreme(market);
    const notify = extremeEdit(market, 'notifications') ?? saved?.notify_wechat;
    const thresholdDraft = extremeEdit(market, 'thresholds');
    const notifyDraftDirty = extremeDirty(market, 'notifications');
    const thresholdDraftDirty = extremeDirty(market, 'thresholds');
    setExtremeSelection('[data-extreme-notify]', 'extremeNotify', String(notify));
    const badge = $('#extreme-status-badge');
    const stocks = market === 'binance_stocks';
    const pause = saved?.notify_wechat ? extremeNotificationPause(market, saved) : '';
    const ready = saved?.notify_wechat && !pause;
    badge.className = ready ? 'badge success' : 'badge neutral';
    badge.textContent = saved ? `已保存：Telegram 通知${saved.notify_wechat ? '开启' : '关闭（静音）'}` : '通知配置尚未载入';
    message($('#extreme-stock-alert-readiness'), pause ? `当前暂停${pause}` : '', 'warning');
    const scope = stocks ? '此配置仅适用于币安美股。' : '币安 USDT 现货与 USDⓈ-M 合约共用此配置。';
    $('#extreme-status-desc').textContent = `${notifyDraftDirty ? `未保存草稿：Telegram 通知${notify ? '开启' : '静音'}。` : ''}${scope} 静音不停止扫描 · 仅 Telegram，不触发 Webhook · 已保存不代表已送达。`;
    $('#extreme-overview-notify').textContent = `${saved ? `已保存：Telegram 通知${saved.notify_wechat ? '开启' : '静音'}` : 'Telegram 通知配置待载入'}${pause ? ` · 当前暂停${pause}` : ready ? ' · 运行端已启用' : ''}${notifyDraftDirty || thresholdDraftDirty ? ' · 有未保存更改' : ''}`;
    for (const win of extremeWindows) {
      const input = $(`#extreme-thresh-${win}`);
      const value = thresholdDraft?.[win] ?? String(saved?.[`threshold_${win}`] ?? '');
      if (input.value !== value) input.value = value;
    }
    const summary = extremeWindows.map(win => `${win} ≥ ${saved?.[`threshold_${win}`]}%`).join('  /  ');
    $('#extreme-threshold-summary').textContent = saved ? `已保存：${summary}${thresholdDraftDirty ? ' · 有未保存草稿' : ''}` : '阈值配置尚未载入';
    const cooldown = Number.isFinite(saved?.cooldown) ? readableDuration(`${saved.cooldown / 1e9}s`) : '';
    $('#extreme-threshold-hint').textContent = `${scope} 按涨跌幅绝对值触发。${cooldown ? `同一标的、同一窗口冷却 ${cooldown}；` : ''}不同窗口互不影响。仅保存此处的阈值，不改变通知开关。`;
    for (const [section, info] of Object.entries(extremeSections)) {
      const notice = state.extremeNotices[market]?.[section];
      message($(info.notice), notice?.text || '', notice?.kind);
    }
    updateExtremeControls();
  }

  function sameExtreme(expected, actual) {
    return expected === undefined || actual === undefined ? expected === actual
      : ['enabled', 'notify_wechat', ...extremeRuleValues, 'webhook_id'].every(key => expected[key] === actual[key]);
  }

  async function saveExtremeSettings(section) {
    const market = state.extremeMarket;
    if ($(extremeSections[section].button).disabled || !extremeDirty(market, section)) return;
    const draft = extremeEdit(market, section);
    const payload = section === 'notifications' ? { notify_wechat: draft }
      : Object.fromEntries(extremeWindows.map(win => [`threshold_${win}`, Number(draft[win])]));
    if (section === 'thresholds' && extremeWindows.some(win => !Number.isFinite(payload[`threshold_${win}`]) || payload[`threshold_${win}`] <= 0 || payload[`threshold_${win}`] > Number($(`#extreme-thresh-${win}`).max))) {
      setExtremeNotice(market, section, '请检查阈值：须为大于 0 且不超过各输入上限的有限数字。', 'error');
      return;
    }
    const baseline = state.baseline;
    const revision = state.revision;
    const epoch = state.epoch;
    const configKey = extremeConfigKeys[market];
    const expected = { ...baseline, [configKey]: { ...baseline[configKey], ...payload } };
    state.extremeSaving = { market, section };
    updateFormState();
    setExtremeNotice(market, section, '正在保存并读回核对…');
    let accepted = false;
    try {
      const result = await api('/api/extreme-settings', { method: 'POST', body: { revision, market, section, ...payload } });
      if (epoch !== state.epoch) return;
      accepted = true;
      if (typeof result.revision !== 'string' || !result.revision) throw new Error('服务器未返回配置版本。');
      const verified = safeSettings(await api('/api/settings'));
      if (epoch !== state.epoch) return;
      if (verified.revision === revision || verified.revision !== result.revision || !Object.values(extremeConfigKeys).every(key => sameExtreme(expected[key], verified[key])) || !sameSavedSettings(baseline, verified) ||
        baseline.webhook_configured !== verified.webhook_configured || baseline.alpaca_configured !== verified.alpaca_configured ||
        !sameAlerts(baseline.alerts || [], verified.alerts || []) || !sameTemplates(baseline.templates || [], verified.templates || []) ||
        JSON.stringify(baseline.webhooks) !== JSON.stringify(verified.webhooks)) throw new Error('保存后读回的配置或版本不一致。');
      // Merge only the saved baseline, never overwrite edits made while awaiting IO.
      mergeVerified(verified);
      if (!extremeDirty(market, section)) delete state.extremeEdits[market][section];
      setExtremeNotice(market, section, `${extremeSections[section].title}已保存 · 已读回核对。${Object.keys(extremeSections).some(part => extremeDirty(market, part)) ? '仍有独立草稿未保存。' : ''}`, 'success');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      const uncertain = accepted || !error.status || error.status >= 500;
      if (error.status === 409 || uncertain) state.conflict = true;
      setExtremeNotice(market, section, state.conflict ? '保存结果未知或配置冲突；草稿仍保留，请重新载入确认，暂不重复提交。' : `未保存：${error.message}；草稿仍保留。`, 'error');
    } finally {
      if (epoch === state.epoch) { state.extremeSaving = null; renderExtremeSettings(); updateFormState(); }
    }
  }

  async function refreshStatus() {
    if (!state.authenticated || state.statusBusy || state.loggingOut || !$('#status-message')) return;
    const epoch = state.epoch;
    const revision = state.revision;
    const stockRankGeneration = state.stockRankGeneration;
    const startedVisible = !document.hidden;
    state.statusBusy = true;
    $('#refresh-status').disabled = true;
    window.clearTimeout(state.statusTimer);
    try {
      const data = await api('/api/status');
      if (epoch !== state.epoch || revision !== state.revision) return;
      // A list request started before/during the outage cannot prove recovery.
      if (state.statusOffline) stockDirectory.request += 1;
      state.statusOffline = false;
      renderStatus(data, startedVisible && !document.hidden && stockRankGeneration === state.stockRankGeneration);
      $('#connection-badge').textContent = '服务器已连接';
      $('#connection-badge').className = 'badge connected';
      message($('#status-message'), '');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      $('#connection-badge').textContent = '状态读取失败';
      $('#connection-badge').className = 'badge warning';
      message($('#status-message'), `${error.message} 下方仅保留上次成功读取的数据，不能视为当前状态。`, 'error');
      state.statusOffline = true;
      state.diagnosticStatusVerified = false;
      renderDiagnosticMarkets();
      if (state.binanceCatalogBusy && !state.binanceCatalogSaving) invalidateBinanceCatalog();
      stockDirectory.request += 1;
      stockDirectory.lastRead = true;
      renderStockDirectory();
      renderWatchTable();
      renderExtremeView();
      loadSpotDirectory();
    } finally {
      if (epoch === state.epoch) {
        state.statusBusy = false;
        if ($('#refresh-status')) $('#refresh-status').disabled = false;
        if (state.authenticated && !document.hidden) {
          // A resume may have found this request busy. Replace it once; a failure
          // in the current generation falls back to the normal polling interval.
          const missedResume = !startedVisible || stockRankGeneration !== state.stockRankGeneration;
          state.statusTimer = window.setTimeout(refreshStatus, missedResume ? 0 : 5000);
        }
      }
    }
  }

  let diagnosticsRequest = null;
  function invalidateDiagnostics() {
    diagnosticsRequest = null;
    if ($('#diagnostics-message')) {
      message($('#diagnostics-message'), '诊断状态未核实，请刷新；保留内容仅为上次读取。', 'warning');
      $('#refresh-diagnostics').disabled = false;
    }
  }

  async function refreshDiagnostics() {
    const panel = $('#runtime-diagnostics');
    if (!state.authenticated || state.loggingOut || document.hidden || !panel?.open || diagnosticsRequest) return;
    const request = {}, epoch = state.epoch;
    diagnosticsRequest = request;
    const current = () => diagnosticsRequest === request && epoch === state.epoch && panel.isConnected && panel.open && !document.hidden;
    $('#refresh-diagnostics').disabled = true;
    message($('#diagnostics-message'), '正在读取运行诊断…');
    try {
      const data = await api('/api/diagnostics');
      if (!current()) return;
      renderDiagnostics(data);
      $('#diagnostics-updated').replaceChildren('诊断快照检查于 ', diagnosticTime(data?.checked_at), '；不会自动重试通知。');
    } catch (error) {
      if (!current()) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      message($('#diagnostics-message'), '诊断读取失败，当前状态未知；已有内容仅为上次读取，不代表正常。', 'warning');
    } finally {
      if (diagnosticsRequest === request) { diagnosticsRequest = null; if (panel.isConnected) $('#refresh-diagnostics').disabled = false; }
    }
  }

  const diagnosticCount = value => Number.isSafeInteger(value) && value >= 0;
  const diagnosticNumber = value => typeof value === 'number' && Number.isFinite(value) && value >= 0;
  const diagnosticTime = value => parseSourceTime(value) ? sourceTime(value) : textNode('span', '未知');
  function diagnosticCard(key, title) {
    const card = textNode('article', '', 'diagnostics-card');
    card.dataset.diagnosticCard = key;
    const list = document.createElement('dl');
    card.append(textNode('h3', title), list);
    $('#diagnostics-values').append(card);
    return (field, label, value) => {
      const row = document.createElement('div'), detail = document.createElement('dd');
      detail.dataset.diagnostic = `${key}.${field}`;
      detail.append(value);
      row.append(textNode('dt', label), detail);
      list.append(row);
    };
  }

  let diagnosticMarketsTimer;
  function renderDiagnosticMarkets() {
    window.clearTimeout(diagnosticMarketsTimer);
    const values = $('#diagnostics-values');
    if (!values || !$('#runtime-diagnostics')?.open) return;
    values.querySelectorAll('[data-diagnostic-card="stock"], [data-diagnostic-card="spot"], [data-diagnostic-card="futures"]').forEach(card => card.remove());
    const now = Date.now();
    const verified = state.diagnosticStatusVerified === true && !state.statusOffline && !document.hidden && state.lastStatus && now - state.diagnosticStatusAt <= 10000;
    for (const [key, title, scanner, prefix, market, maxAge] of [
      ['stock', '币安美股 · 行情与窗口', state.stockExtremeStatus, '', 'binance_stocks', 20000],
      ['spot', '币安现货 · 行情与窗口', state.extremeStatus, 'spot', 'binance', 120000],
      ['futures', '币安合约 · 行情与窗口', state.extremeStatus, 'futures', 'binance_futures', 120000]
    ]) {
      const add = diagnosticCard(key, title);
      const current = verified && (key !== 'stock' || !state.stockRankNeedsRefresh);
      const count = value => diagnosticCount(value) ? `${current ? '' : '上次读取 · '}${value}` : '未知';
      const qualified = row => {
        const at = parseSourceTime(row?.quote_time)?.date.getTime();
        return row?.market === market && at <= now && now - at <= maxAge;
      };
      const connected = scanner?.[prefix ? `${prefix}_connected` : 'connected'];
      add('current', '状态资格', current && scanner ? '当前代际已核实（仍需检查源时间）' : scanner ? '上次读取 · 当前状态未知' : '未知 · 尚无已核实状态');
      add('connected', '行情连接', typeof connected === 'boolean' ? `${current ? '' : '上次读取 · '}${connected ? '已连接' : '断开'}` : '未知');
      add('fresh_count', key === 'stock' ? '新鲜报价覆盖（含买一子集）' : '新鲜交易对覆盖', count(scanner?.[prefix ? `${prefix}_count` : 'fresh_count']));
      if (key === 'stock') for (const [field, label] of [['catalog_count', '目录数'], ['quote_live_count', '其中实时买一'], ['snapshot_count', '买一快照数'], ['bid_connections', '买一连接数'], ['bid_subscribed', '已订阅买一数']]) add(field, label, count(scanner?.[field]));
      const boards = prefix ? [{ gainers: scanner?.[`${prefix}_gainers`], losers: scanner?.[`${prefix}_losers`] }]
        : [scanner, scanner?.bid_rank];
      const sourceTimes = boards.flatMap(board => ['gainers', 'losers'].flatMap(side => extremeWindows.flatMap(win => Array.isArray(board?.[side]?.[win]) ? board[side][win] : [])))
        .filter(row => row?.market === market && parseSourceTime(row?.quote_time))
        .sort((a, b) => Date.parse(b.quote_time) - Date.parse(a.quote_time));
      const source = sourceTimes.find(qualified)?.quote_time || sourceTimes[0]?.quote_time;
      const sourceDetail = document.createDocumentFragment();
      sourceDetail.append(current ? '' : '上次读取 · ', diagnosticTime(source));
      const sourceAt = parseSourceTime(source)?.date.getTime();
      if (sourceAt != null && (sourceAt > now || now - sourceAt > maxAge)) sourceDetail.append(' · 过期或未来时间，非实时');
      add('source_time', '榜单样本最新源时间（非全市场）', sourceDetail);
      const receive = document.createDocumentFragment();
      receive.append(current ? '' : '上次读取 · ', diagnosticTime(scanner?.[prefix ? `${prefix}_last_receive` : 'last_receive']));
      add('last_receive', '最近接收（不是源时间）', receive);
      for (const win of extremeWindows) {
        for (const [field, label, board] of prefix ? [['window', '', boards[0]]] : [['price', '原始价格', scanner], ['bid', '买一', scanner?.bid_rank]]) {
          const up = board?.gainers?.[win], down = board?.losers?.[win];
          add(`${field}_${win}`, `${win} ${label}榜单样本`, current && connected === true && Array.isArray(up) && Array.isArray(down)
            ? `${up.filter(qualified).length} 上涨 / ${down.filter(qualified).length} 下跌（非全市场窗口覆盖）` : current ? '未知' : '上次读取 · 当前窗口覆盖未知');
        }
      }
    }
    diagnosticMarketsTimer = window.setTimeout(renderDiagnosticMarkets, 1000);
  }

  function renderDiagnostics(data) {
    $('#diagnostics-values').replaceChildren();
    let incomplete = !parseSourceTime(data?.checked_at);
    for (const channel of ['telegram', 'webhook']) {
      const snapshot = data?.[channel], available = snapshot?.available === true;
      const add = diagnosticCard(channel, channel === 'telegram' ? 'Telegram 队列' : 'Webhooks 队列');
      const count = value => diagnosticCount(value) ? String(value) : (incomplete = true, '未知');
      add('available', '存储读取', available ? '可用' : '不可用 · 状态未知');
      if (!available) incomplete = true;
      const counts = available ? snapshot.counts : null;
      const statuses = channel === 'telegram'
        ? { pending: '待处理', retryable: '可重试', waiting_session: '等待会话', sending: '发送中', unknown: '结果未知（保留明细）', failed: '失败（保留明细）', invalid: '无效（保留明细）', expired: '已过期', accepted: '服务已接受', cancelled: '已取消' }
        : { pending: '待处理', accepted: '服务已接受', failed: '失败', expired: '已过期', cancelled: '已取消' };
      for (const [status, label] of Object.entries(statuses)) add(status, label, count(counts?.[status]));
      if (channel === 'telegram') {
        const unresolved = available ? snapshot.unresolved_counts : null;
        for (const [status, label] of Object.entries({ unknown: '未解决 · 结果未知', failed: '未解决 · 失败（含归档）', invalid: '未解决 · 无效（含归档）' })) add(`unresolved_${status}`, label, count(unresolved?.[status]));
        const known = ['unknown', 'failed', 'invalid'].every(key => diagnosticCount(unresolved?.[key]));
        add('health', '未解决记录', known ? Object.values({ unknown: unresolved.unknown, failed: unresolved.failed, invalid: unresolved.invalid }).some(value => value > 0) ? '需关注 · 不会自动重放' : '未解决记录为 0（不代表送达或发送器正常）' : '未知');
        add('sending_note', '发送中说明', diagnosticCount(counts?.sending) ? counts.sending > 0 ? '在途或中断不确定；等待发送器恢复判定，不自动重试' : '无保留发送中记录' : '未知');
        for (const [field, label] of [['cursor', '消费游标'], ['source_max_rowid', '源最大行号'], ['unconsumed_rows', '尚未消费行数'], ['pending_age_unavailable_count', '等待年龄未知行数']]) add(field, label, count(available ? snapshot[field] : null));
        const waiting = ['pending', 'retryable', 'waiting_session'].every(key => diagnosticCount(counts?.[key]))
          ? counts.pending + counts.retryable + counts.waiting_session : null;
        const age = available ? snapshot.oldest_pending_age_seconds : null;
        add('oldest_pending_age', '最老等待年龄', diagnosticNumber(age) ? `${age} 秒` : waiting === 0 ? '无等待记录' : '未知（旧记录可能缺少创建时间）');
        const poll = available ? parseSourceTime(snapshot.last_poll)?.date.getTime() : null;
        const pollAge = poll == null ? null : (Date.now() - poll) / 1000;
        add('last_poll', '最近轮询开始（非送达成功）', pollAge != null && pollAge >= 0
          ? `开始于 ${displayTime(snapshot.last_poll)} · ${Math.floor(pollAge)} 秒前${pollAge > 90 ? ' · 超过 90 秒，发送器活性需检查' : ' · 仅表示轮询已开始'}` : '未知 · 未核实发送器活性');
        const pause = available ? parseSourceTime(snapshot.target_paused_until)?.date.getTime() : null;
        add('target_pause', '目标退避', !available ? '未知' : pause != null ? `${pause > Date.now() ? '暂停至' : '上次暂停截止'} ${displayTime(snapshot.target_paused_until)}`
          : snapshot.target_paused === false && snapshot.target_paused_until === null ? '无目标退避' : '未知');
      } else {
        add('health', '队列提示', available && typeof snapshot.needs_attention === 'boolean'
          ? snapshot.needs_attention ? '需关注' : '当前快照未标记需关注（不保证送达）' : '未知');
      }
      for (const [field, label] of [['database_bytes', '数据库大小'], ['wal_bytes', 'WAL 大小']]) {
        const value = available ? snapshot[field] : null;
        add(field, label, diagnosticCount(value) ? `${value} B` : (incomplete = true, '未知'));
      }
    }
    $('#diagnostics-values').append(textNode('p', '计数为保留明细，未解决失败/无效另含归档；不是终身总数。未做实际发送测试，不保证设备送达。', 'field-hint'));
    renderDiagnosticMarkets();
    message($('#diagnostics-message'), incomplete ? '诊断数据不完整或存储不可用，部分运行指标未知。' : '已读取只读诊断快照；队列记录与发送器活性需分别判断，不代表通知送达。', incomplete ? 'warning' : '');
  }

  function mountConfiguration() {
    window.clearTimeout(stockRankExpiryTimer);
    $('#configuration-slot').replaceChildren($('#configuration-template').content.cloneNode(true));
    state.baseline = null;
    state.dirty = false;
    state.conflict = false;
    $('#settings-form').addEventListener('submit', saveSettings);
    $('#extreme-form').addEventListener('submit', event => event.preventDefault());
    $('#refresh-diagnostics').addEventListener('click', refreshDiagnostics);
    $('#runtime-diagnostics').addEventListener('toggle', () => {
      if ($('#runtime-diagnostics').open) refreshDiagnostics();
      else invalidateDiagnostics();
    });
    state.tab = 'monitor';
    mountEquation();
    state.market = 'binance';
    invalidateRuntimeStatus();
    state.stockExtremeStatus = null;
    state.statusOffline = false;
    for (const market of markets) {
      const section = $(`#${market}-section`);
      $('#strategies-panel').append(section);
      const panel = section.querySelector('.watchlist-panel');
      panel.id = `${market}-watchlist`;
      const raw = panel.querySelector('.field');
      const tools = $('#watchlist-tools-template').content.firstElementChild.cloneNode(true);
      tools.querySelectorAll('[data-control]').forEach(element => { element.id = `${market}-${element.dataset.control}`; });
      tools.querySelectorAll('[data-label]').forEach(label => { label.htmlFor = `${market}-${label.dataset.label}`; });
      tools.querySelector('[data-control="raw-slot"]').append(raw);
      panel.prepend(tools);
      $(`#${market}-add-symbol`).placeholder = market === 'alpaca' ? '完整代码，如 QQQ、AAPL' : '完整代码，如 BTCUSDT';
      $(`#${market}-add-button`).textContent = '添加观察';
      $('#watchlists-slot').append(panel);
      $(`#${market}-symbols-hint`).textContent = market === 'binance'
        ? '完整替换草稿列表；大小写、全角和交易对内空格或 / - _ 同义，重复自动合并。不补 USDT。逗号、分号或换行明确分组；清空后保存停止此市场监控。'
        : '完整替换草稿列表；大小写与全角同义，保留点和短横线，重复自动合并。逗号、分号、空白或换行分隔；清空后保存停止此市场监控。';
      const add = batch => appendSymbols(market, batch);
      $(`#${market}-add-button`).addEventListener('click', () => add(false));
      $(`#${market}-batch-add`).addEventListener('click', () => add(true));
      $(`#${market}-add-symbol`).addEventListener('keydown', event => { if (event.key === 'Enter') { event.preventDefault(); add(false); } });
      $(`#${market}-draft-symbols`).addEventListener('click', event => {
        const button = event.target.closest('[data-remove-symbol]');
        if (!button) return;
        $(`#${market}-symbols`).value = symbols(market).filter(symbol => symbol !== button.dataset.removeSymbol).join('\n');
        updateFormState();
      });
    }
    $('#connections-panel').append($('#credentials-section'), $('#named-webhooks'));
    $('#binance-catalog-toggle').addEventListener('click', () => {
      const open = $('#binance-catalog-section').hidden;
      showConnectionEditor('#binance-catalog-toggle', open);
      if (open) ($('#binance-catalog-key:enabled') || $('#binance-catalog-refresh:enabled'))?.focus();
    });
    $('#binance-catalog-save').addEventListener('click', () => saveBinanceCatalog(false));
    $('#binance-catalog-clear').addEventListener('click', () => saveBinanceCatalog(true));
    $('#binance-catalog-refresh').addEventListener('click', refreshBinanceCatalog);
    $('#binance-catalog-key').addEventListener('keydown', event => {
      if (event.key === 'Enter') { event.preventDefault(); saveBinanceCatalog(false); }
    });
    $('#add-endpoint').addEventListener('click', () => { if (!state.watchSaving && endpointCards().length < 20) { addEndpointCard({ id: window.crypto.randomUUID(), name: '', configured: false }, true); endpointState(); } });
    $('#save-endpoints').addEventListener('click', saveEndpoints);
    $('#add-alert-condition').addEventListener('click', () => addAlertCondition(null, true));
    $('#save-symbol-alerts').addEventListener('click', saveSymbolAlerts);
    $('#clear-symbol-alerts')?.addEventListener('click', clearCurrentSymbolAlerts);
    $('#apply-template-btn')?.addEventListener('click', applySelectedTemplate);
    $('#apply-template-select')?.addEventListener('change', () => {
      if ($('#apply-template-select')?.value) applySelectedTemplate();
    });
    $('#add-template-button')?.addEventListener('click', () => openTemplateDialog(null));
    $('#save-templates-button')?.addEventListener('click', saveTemplates);
    $('#close-template-dialog')?.addEventListener('click', closeTemplateDialog);
    $('#add-template-condition')?.addEventListener('click', () => addTemplateCondition(null, true));
    $('#confirm-template-btn')?.addEventListener('click', confirmTemplateEdit);
    $('#template-name-input')?.addEventListener('input', updateFormState);
    $('#template-dialog')?.addEventListener('keydown', event => {
      if (event.key === 'Escape') { event.preventDefault(); closeTemplateDialog(); }
      if (event.key === 'Tab') {
        const controls = [...$('#template-dialog').querySelectorAll('button,input,select,textarea')].filter(element => !element.disabled && !element.hidden && !element.closest('details:not([open])'));
        const first = controls[0], last = controls[controls.length - 1];
        if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus(); }
        else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus(); }
      }
    });
    $('#template-dialog')?.addEventListener('click', event => {
      if (event.target === $('#template-dialog')) closeTemplateDialog();
    });
    $('#template-conditions')?.addEventListener('click', event => {
      const toggle = event.target.closest('[data-action="toggle-edit"]');
      if (toggle) {
        const card = toggle.closest('.strategy-card');
        const editor = card?.querySelector('[data-role="strategy-editor"]');
        if (editor) {
          editor.hidden = !editor.hidden;
          toggle.textContent = editor.hidden ? '设置' : '收起';
          syncConditionSummary(card);
        }
        return;
      }
      const collapse = event.target.closest('[data-action="collapse-edit"]');
      if (collapse) {
        const card = collapse.closest('.strategy-card');
        const editor = card?.querySelector('[data-role="strategy-editor"]');
        const toggleBtn = card?.querySelector('[data-action="toggle-edit"]');
        if (editor) {
          editor.hidden = true;
          if (toggleBtn) toggleBtn.textContent = '设置';
          syncConditionSummary(card);
        }
        return;
      }
      const remove = event.target.closest('[data-action="remove-strategy"]');
      if (remove && !state.watchSaving) {
        remove.closest('.strategy-card')?.remove();
        renumberConditions('#template-conditions');
        updateFormState();
      }
    });
    $('#template-conditions')?.addEventListener('input', event => {
      const card = event.target.closest('.strategy-card');
      if (card) syncConditionSummary(card);
      updateFormState();
    });
    $('#template-conditions')?.addEventListener('change', event => {
      const card = event.target.closest('.strategy-card');
      if (card) syncConditionSummary(card);
      updateFormState();
    });
    $('#template-list')?.addEventListener('click', event => {
      const editBtn = event.target.closest('[data-edit-template]');
      if (editBtn) { openTemplateDialog(editBtn.dataset.editTemplate); return; }
      const delBtn = event.target.closest('[data-remove-template]');
      if (delBtn) { removeTemplate(delBtn.dataset.removeTemplate); return; }
    });
    $('#close-alert-dialog').addEventListener('click', closeAlertDialog);
    $('#alert-dialog').addEventListener('keydown', event => {
      if (event.key === 'Escape') { event.preventDefault(); closeAlertDialog(); }
      if (event.key === 'Tab') {
        const controls = [...$('#alert-dialog').querySelectorAll('button,input,select,textarea')].filter(element => !element.disabled && !element.hidden && !element.closest('details:not([open])'));
        const first = controls[0], last = controls[controls.length - 1];
        if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus(); }
        else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus(); }
      }
    });
    $('#alert-dialog').addEventListener('click', event => {
      if (event.target === $('#alert-dialog')) closeAlertDialog();
    });
    $('#alert-conditions').addEventListener('input', event => {
      const card = event.target.closest('.strategy-card');
      if (card) syncConditionSummary(card);
      updateFormState();
    });
    $('#alert-conditions').addEventListener('change', event => {
      const card = event.target.closest('.strategy-card');
      if (card) syncConditionSummary(card);
      updateFormState();
    });
    $('#alert-conditions').addEventListener('click', event => {
      const toggle = event.target.closest('[data-action="toggle-edit"]');
      if (toggle) {
        const card = toggle.closest('.strategy-card');
        const editor = card?.querySelector('[data-role="strategy-editor"]');
        if (editor) {
          editor.hidden = !editor.hidden;
          toggle.textContent = editor.hidden ? '设置' : '收起';
          syncConditionSummary(card);
        }
        return;
      }
      const collapse = event.target.closest('[data-action="collapse-edit"]');
      if (collapse) {
        const card = collapse.closest('.strategy-card');
        const editor = card?.querySelector('[data-role="strategy-editor"]');
        const toggleBtn = card?.querySelector('[data-action="toggle-edit"]');
        if (editor) {
          editor.hidden = true;
          if (toggleBtn) toggleBtn.textContent = '设置';
          syncConditionSummary(card);
        }
        return;
      }
      const remove = event.target.closest('[data-action="remove-strategy"]');
      if (remove && !state.watchSaving) {
        remove.closest('.strategy-card')?.remove();
        renumberConditions('#alert-conditions');
        updateFormState();
      }
    });
    $('#monitor-panel').append($('#alert-history-section'), $('#results-section'));
    $('#alert-history-filter')?.addEventListener('click', event => {
      const btn = event.target.closest('[data-history-filter]');
      if (btn) {
        state.historyFilter = btn.dataset.historyFilter;
        renderAlertHistory();
      }
    });
    const historyDetails = $('#alert-history-details');
    const historyToggleHint = $('#alert-history-toggle-hint');
    if (historyDetails && historyToggleHint) {
      const updateHint = () => {
        historyToggleHint.textContent = historyDetails.open ? '点击收起' : '点击展开';
      };
      historyDetails.addEventListener('toggle', updateHint);
      historyDetails.querySelector('summary')?.addEventListener('click', () => {
        setTimeout(updateHint, 0);
      });
    }
    $('#extreme-window-filter')?.addEventListener('click', event => {
      const btn = event.target.closest('[data-extreme-window]');
      if (btn) {
        state.extremeWindow[state.extremeMarket] = btn.dataset.extremeWindow;
        renderExtremeView();
      }
    });
    $('#extreme-market-switch').addEventListener('click', event => {
      const btn = event.target.closest('[data-extreme-market]');
      if (!btn) return;
      if (state.extremeMarket !== btn.dataset.extremeMarket) closeExtremeEditors();
      state.extremeMarket = btn.dataset.extremeMarket;
      renderExtremeView();
      if (stockDirectoryVisible()) refreshStockExtremeDirectory();
    });
    $('#extreme-stock-search').addEventListener('input', event => changeStockDirectory(event.target.value.trim(), 0, true));
    $('#extreme-stock-search').addEventListener('keydown', event => {
      if (event.key !== 'Enter') return;
      event.preventDefault();
      changeStockDirectory(event.target.value.trim(), 0);
    });
    for (const [id, direction] of [['prev', -1], ['next', 1]]) {
      $(`#extreme-stock-${id}`).addEventListener('click', event => {
        if (!event.currentTarget.disabled) changeStockDirectory(stockDirectory.query, stockDirectory.offset + direction * stockDirectoryLimit);
      });
    }
    $('#extreme-crypto-filter').addEventListener('click', event => {
      const btn = event.target.closest('[data-extreme-crypto]');
      if (!btn) return;
      state.extremeCrypto = btn.dataset.extremeCrypto;
      renderExtremeView();
    });
    $('#extreme-spot-search').addEventListener('input', event => changeSpotDirectory(event.target.value.trim(), 0, true));
    $('#extreme-spot-search').addEventListener('keydown', event => {
      if (event.key !== 'Enter' || event.isComposing) return;
      event.preventDefault();
      changeSpotDirectory(event.target.value.trim(), 0);
    });
    for (const [id, direction] of [['prev', -1], ['next', 1]]) {
      $(`#extreme-spot-${id}`).addEventListener('click', event => {
        if (!event.currentTarget.disabled) changeSpotDirectory(spotDirectory.query, spotDirectory.page.offset + direction * spotDirectoryLimit);
      });
    }
    $('#extreme-toggle-control').addEventListener('click', event => {
      const btn = event.target.closest('[data-extreme-notify]');
      const market = state.extremeMarket;
      if (!btn || btn.disabled) return;
      (state.extremeEdits[market] ??= {}).notifications = btn.dataset.extremeNotify === 'true';
      if (!extremeSaving(market, 'notifications') && !state.conflict) setExtremeNotice(market, 'notifications', '');
      renderExtremeSettings();
      updateFormState();
    });
    for (const [section, info] of Object.entries(extremeSections)) {
      $(info.button).addEventListener('click', () => saveExtremeSettings(section));
      $(info.toggle).addEventListener('click', event => showExtremeEditor(event.currentTarget, event.currentTarget.getAttribute('aria-expanded') === 'false'));
    }
    $('#reload-extreme-btn').addEventListener('click', () => reloadSettings());
    $('.extreme-thresholds-grid').addEventListener('input', event => {
      const market = state.extremeMarket;
      if (event.target.disabled) return;
      (state.extremeEdits[market] ??= {}).thresholds = Object.fromEntries(extremeWindows.map(win => [win, $(`#extreme-thresh-${win}`).value]));
      if (!extremeSaving(market, 'thresholds') && !state.conflict) setExtremeNotice(market, 'thresholds', '');
      renderExtremeSettings();
    });
    document.querySelectorAll('[data-tab]').forEach(button => button.addEventListener('click', () => { state.tab = button.dataset.tab; updateView(); }));
    document.querySelectorAll('[data-market-switch]').forEach(button => button.addEventListener('click', () => { state.market = button.dataset.marketSwitch; updateView(); }));
    updateView();
    $('#settings-form').addEventListener('input', event => {
      if (event.target.setCustomValidity) event.target.setCustomValidity('');
      event.target.removeAttribute('aria-invalid');
      for (const market of markets) {
        if (event.target.id !== `${market}-symbols`) continue;
        const tokens = symbolTokens(event.target.value, market);
        const duplicates = tokens.length - new Set(tokens).size;
        message($(`#${market}-symbol-message`), duplicates ? `已合并重复 ${duplicates} 项；保存时使用规范代码。` : '', 'success');
      }
      updateFormState();
    });
    $('#settings-form').addEventListener('change', updateFormState);
    for (const market of markets) {
      $(`#add-${market}-strategy`).addEventListener('click', () => {
        if (strategyCards(market).length >= 10) return;
        const ids = new Set(strategyCards(market).map(card => readStrategy(card).id));
        let serial = 1;
        while (ids.has(`s${serial}`)) serial += 1;
        const card = addStrategy(market, { id: `s${serial}`, window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m' }, true);
        updateFormState();
        card.querySelector('[data-duration-value="window"]').focus();
      });
      $(`#${market}-strategies`).addEventListener('click', event => {
        const button = event.target.closest('[data-action="remove-strategy"]');
        if (!button) return;
        const card = button.closest('.strategy-card');
        const id = readStrategy(card).id;
        if (!window.confirm(`移除${marketLabels[market]}策略「${id}」？所有本市场标的将不再应用此条件，保存后生效。`)) return;
        card.remove();
        updateFormState();
        $(`#add-${market}-strategy`).focus();
      });
    }
    $('#reload-button').addEventListener('click', () => reloadSettings());
    $('#conflict-reload').addEventListener('click', () => reloadSettings());
    $('#refresh-status').addEventListener('click', refreshStatus);
    $('#refresh-webhook-test').addEventListener('click', refreshWebhookStatus);
    $('#test-webhook').addEventListener('click', testWebhook);
    $('#watch-search').addEventListener('input', renderWatchTable);
    $('#watch-table').addEventListener('click', event => {
      const sort = event.target.closest('[data-sort]');
      if (sort) {
        state.sortDirection = state.sort === sort.dataset.sort ? -state.sortDirection : 1;
        state.sort = sort.dataset.sort;
        renderWatchTable();
        return;
      }
      const alertButton = event.target.closest('[data-alert-symbol]');
      if (alertButton) { openAlertDialog(state.market, alertButton.dataset.alertSymbol); return; }
      const button = event.target.closest('[data-remove-symbol]');
      if (!button) return;
      saveWatchlist(state.market, state.baseline.markets[state.market].symbols.filter(symbol => symbol !== button.dataset.removeSymbol));
    });
    updateFormState();
  }

  function enhanceDuration(raw, name) {
    const container = document.createElement('div');
    container.className = 'duration-editor';
    const amountField = textNode('div', '', 'field');
    const unitField = textNode('div', '', 'field');
    const amount = document.createElement('input');
    amount.type = 'text'; amount.inputMode = 'decimal';
    amount.dataset.durationValue = name;
    amount.id = `${raw.id}-amount`;
    const amountLabel = textNode('label', '数值', 'sr-only'); amountLabel.htmlFor = amount.id;
    amountField.append(amountLabel, amount);
    const unit = document.createElement('select');
    unit.id = `${raw.id}-unit`; unit.dataset.durationUnit = name;
    const unitLabel = textNode('label', '单位', 'sr-only'); unitLabel.htmlFor = unit.id;
    for (const [value, label] of [['s', '秒'], ['m', '分钟'], ['h', '小时'], ['d', '天'], ['custom', '自定义时长']]) {
      const option = textNode('option', label); option.value = value; unit.append(option);
    }
    unitField.append(unitLabel, unit); container.append(amountField, unitField); raw.before(container);
    const sync = () => {
      let simple = /^((?:\d+(?:\.\d*)?|\.\d+))(s|m|h|d)$/.exec(raw.value);
      // Go serializes exact whole hours as 1h0m0s. Display a friendly unit,
      // but leave the authoritative raw token untouched until the user edits.
      if (!simple) {
        const nanos = durationNanos(raw.value);
        if (nanos !== null) {
          for (const [unitName, factor] of [['d',86400000000000n],['h',3600000000000n],['m',60000000000n],['s',1000000000n]]) {
            if ((nanos > 0n || unitName === 's') && nanos % factor === 0n) {simple = [raw.value,String(nanos/factor),unitName];break;}
          }
        }
      }
      unit.value = simple ? simple[2] : 'custom';
      if (simple) amount.value = simple[1];
      amount.hidden = !simple; amount.required = Boolean(simple); raw.hidden = Boolean(simple);
    };
    const write = () => {
      const custom = unit.value === 'custom';
      amount.hidden = custom; amount.required = !custom; raw.hidden = !custom;
      if (!custom) {
        const numeric = durationAmount(amount.value);
        const duration = numeric === null ? '' : `${numeric}${unit.value}`;
        raw.value = durationNanos(duration) === null ? '' : duration;
      }
      updateFormState();
      const card = raw.closest('.strategy-card');
      if (card) syncConditionSummary(card);
    };
    amount.addEventListener('input', write); unit.addEventListener('change', write);
    raw.addEventListener('input', () => { if (document.activeElement !== raw) sync(); });
    if (name === 'window') {
      const presets = textNode('div', '', 'window-presets');
      for (const value of ['15m', '1h', '4h', '1d', '7d']) {
        const button = textNode('button', value, 'preset-button'); button.type = 'button'; button.dataset.windowPreset = value;
        button.addEventListener('click', () => {
          raw.value = value;
          sync();
          updateFormState();
          const card = raw.closest('.strategy-card');
          if (card) syncConditionSummary(card);
        });
        presets.append(button);
      }
      container.after(presets);
    }
    sync();
  }

  function readableDuration(value) {
    const size = seconds(value);
    for (const [unit, label] of [[86400, '天'], [3600, '小时'], [60, '分钟'], [1, '秒']]) {
      if (size > 0 && size % unit === 0) return `${size / unit} ${label}`;
    }
    return value || '未填写';
  }

  function resultChange(result) {
    if (!result) return undefined;
    if ((stockQuote(result) || result.market === 'alpaca' && equityStocks()) && (!['observed', 'triggered', 'evaluation_error'].includes(result.status) || !(result.price > 0) || !(result.anchor_price > 0))) return undefined;
    if (typeof result.change_percent === 'number' && Number.isFinite(result.change_percent)) return result.change_percent;
    const positive = value => typeof value === 'number' && Number.isFinite(value) && value > 0;
    return positive(result.price) && positive(result.anchor_price) && ['observed', 'triggered', 'evaluation_error'].includes(result.status) ? 0 : undefined;
  }

  function aggregateWindow(results, window) {
    const matching = results.filter(result => sameDuration(window, result.window));
    const positive = value => typeof value === 'number' && Number.isFinite(value) && value > 0;
    const valid = matching.filter(result => ['observed', 'triggered', 'evaluation_error'].includes(result.status) && positive(result.price) && positive(result.anchor_price) && resultChange(result) !== undefined);
    const first = valid[0];
    const conflict = valid.some(result => result.anchor_price !== first.anchor_price || (result.anchor_time || '') !== (first.anchor_time || '') || result.price !== first.price || resultChange(result) !== resultChange(first));
    return { results: matching, conflict, change: conflict ? undefined : resultChange(first) };
  }

  // Directory references never replace the alert quote, aggregates or sort keys.
  function stockWatchReferences() {
    const items = state.stockWatchDisplay;
    const saved = state.baseline?.markets.alpaca.symbols || [];
    if (!equityStocks() || state.market !== 'alpaca' || !Array.isArray(items)) return new Map();
    const seen = new Set();
    // Exact identities only: reject ambiguous or out-of-watchlist payloads as a whole.
    for (const item of items) {
      if (!item || typeof item.symbol !== 'string' || !saved.includes(item.symbol) || seen.has(item.symbol)) return new Map();
      seen.add(item.symbol);
    }
    const validTime = value => {
      const source = parseSourceTime(value);
      const time = source?.date.getTime(), now = Date.now();
      // Date truncates sub-milliseconds; do not admit a lexically future source.
      return Number.isFinite(time) && (time < now || time === now && !/[1-9]/.test(source.fraction.slice(4)));
    };
    return new Map(items.filter(item => item.display_only === true &&
      (item.market === undefined || item.market === 'binance_stocks') &&
      ['fresh', 'snapshot', 'historical'].includes(item.state) && ['bid', 'price'].includes(item.price_kind) &&
      Number.isFinite(item.price) && item.price > 0 &&
      (item.state === 'snapshot' || !missingTime(item.queried_at)
        ? item.price_kind === 'bid' && item.state !== 'fresh' && missingTime(item.quote_time) && validTime(item.queried_at)
        : validTime(item.quote_time))).map(item => [item.symbol, item]));
  }

  function stockWatchReferenceLabel(item) {
    const snapshot = !missingTime(item.queried_at);
    const kind = snapshot ? (item.state === 'historical' ? '历史买一快照' : '买一快照')
      : item.state === 'historical' ? (item.price_kind === 'bid' ? '历史买一' : '历史原价')
      : item.price_kind === 'bid' ? '买一参考' : '原价参考';
    const cached = state.statusOffline || !state.stockWatchDisplayCurrent || state.binanceCatalogKnownMissing;
    return `${cached ? '上次读取 · 非实时 · ' : ''}${kind} · 仅展示 · 不用于警报`;
  }

  function renderWatchTable() {
    if (!$('#watch-table')) return;
    const focused = document.activeElement;
    const focusSort = focused.closest('#watch-table') ? focused.dataset.sort : undefined;
    const focusRemove = focused.closest('#watch-table') ? focused.dataset.removeSymbol : undefined;
    const focusAction = focused.closest('#watch-table') && focused.dataset.alertSymbol !== undefined ? 'alertSymbol' : undefined;
    const focusSymbol = focusAction ? focused.dataset[focusAction] : undefined;
    const market = state.market;
    const table = $('#watch-table');
    const sameMarket = table.dataset.market === market;
    const openQuotes = new Set(sameMarket ? [...table.querySelectorAll('tbody tr[data-symbol]')].filter(row => row.querySelector('.quote-details')?.open).map(row => row.dataset.symbol) : []);
    const focusQuote = sameMarket && focused.matches('.quote-details > summary') ? focused.closest('tr')?.dataset.symbol : undefined;
    table.dataset.market = market;
    const saved = state.baseline?.markets[market] || { symbols: [], strategies: [] };
    const alertsFor = symbol => state.baseline?.alerts?.find(alert => alert.market === market && alert.symbol === symbol)?.strategies || [];
    const windowStrategies = state.modern ? (state.baseline.alerts || []).filter(alert => alert.market === market).flatMap(alert => alert.strategies) : saved.strategies;
    const windows = windowStrategies.map(strategy => strategy.window).filter((window, index, list) => list.findIndex(other => sameDuration(window, other)) === index);
    const head = document.createElement('tr');
    const columns = [['标的', 'symbol'], [market === 'alpaca' && equityStocks() ? '参考价（USD）' : market === 'alpaca' && equityFutures() ? '最新价（USDT）' : '最新价', 'price'], ...windows.map((window, index) => [readableDuration(window), `change:${index}`]), ['状态', 'status'], ['操作', '']];
    for (const [title, key] of columns) {
      const cell = textNode('th', '');
      cell.scope = 'col';
      cell.dataset.column = key.startsWith('change:') ? 'change' : key || 'actions';
      if (key) {
        const button = textNode('button', `${title}${state.sort === key ? state.sortDirection === 1 ? ' ↑' : ' ↓' : ''}`, 'sort-button');
        button.type = 'button';
        button.dataset.sort = key;
        cell.append(button);
        cell.setAttribute('aria-sort', state.sort === key ? state.sortDirection === 1 ? 'ascending' : 'descending' : 'none');
      } else cell.textContent = title;
      head.append(cell);
    }
    $('#watch-table thead').replaceChildren(head);
    const fragment = document.createDocumentFragment();
    const labels = { credentials_required: '警报未启用 · 需要数据凭据', observed: '已观察', triggered: '达到阈值 ≠ 已送达', unavailable: '休市或数据不可用', stale: '行情过期或无效', warming_up: '等待历史参考价', invalid_reference: '历史参考价无效', storage_error: '数据存储异常', evaluation_error: '规则评估异常', market_closed: '市场休市 · 不可评估', market_halted: '市场停牌或暂停 · 不可评估', disconnected: '行情连接已断开 · 不可评估', wide_spread: wideSpreadLabel };
    const query = canonicalSymbol($('#watch-search').value, market);
    const matching = saved.symbols.filter(symbol => canonicalSymbol(symbol, market).includes(query));
    const symbolWindows = symbol => state.modern ? alertsFor(symbol).map(strategy => strategy.window) : windows;
    const resultsFor = symbol => (state.lastStatus?.last_results || []).filter(result => result && result.market === market && result.symbol === symbol && symbolWindows(symbol).some(window => sameDuration(window, result.window)));
    const quoteFor = symbol => (state.lastStatus?.watch_quotes || []).find(quote => quote && quote.market === market && quote.symbol === symbol);
    const stockReferences = stockWatchReferences();
    const quoteLabels = { watching: '正在观察', delayed: '公开参考 · 可能延迟/休市 · 不用于警报', stale: '行情过期或无效', unavailable: '行情暂不可用', market_closed: '市场休市 · 不可评估', market_halted: '市场停牌或暂停 · 不可评估', disconnected: '行情连接已断开 · 不可评估', credentials_required: '警报需要数据凭据', wide_spread: wideSpreadLabel };
    const rows = new Map(matching.map(symbol => {
      const results = resultsFor(symbol);
      const quote = quoteFor(symbol);
      const displayOnly = quote?.status === 'wide_spread';
      const recovering = quote?.status === 'watching' && stockQuote(quote) && results.some(r => r.status === 'wide_spread' && Date.parse(quote.quote_time) >= Date.parse(r.quote_time));
      const spreadStatus = displayOnly ? wideSpreadLabel : recovering ? spreadRecoveryLabel : '';
      return [symbol, { results, spreadStatus, windows: windows.map(window => aggregateWindow(results, window)) }];
    }));
    const sortValue = symbol => {
      const { results, spreadStatus, windows: aggregates } = rows.get(symbol);
      if (state.sort === 'symbol') return symbol;
      if (state.sort === 'status') return spreadStatus || quoteLabels[quoteFor(symbol)?.status] || results.map(result => labels[result.status] || result.status).join(' / ') || '待采集';
      if (state.sort === 'price') { const price = (quoteFor(symbol) || results.find(result => typeof result.price === 'number' && Number.isFinite(result.price) && result.price > 0))?.price; return typeof price === 'number' && Number.isFinite(price) && price > 0 ? price : undefined; }
      if (!spreadStatus && state.sort.startsWith('change:')) return aggregates[Number(state.sort.split(':')[1])]?.change;
      return undefined;
    };
    if (state.sort) matching.sort((left, right) => {
      const a = sortValue(left), b = sortValue(right);
      if (a === undefined || b === undefined) return a === b ? 0 : a === undefined ? 1 : -1;
      return (typeof a === 'number' ? a - b : String(a).localeCompare(String(b))) * state.sortDirection;
    });
    for (const symbol of matching) {
      const { results, spreadStatus, windows: aggregates } = rows.get(symbol);
      const row = document.createElement('tr');
      row.dataset.symbol = symbol;
      const pending = !symbols(market).includes(symbol);
      const symbolCell = textNode('th', `${symbol}${pending ? ' · 待移除' : ''}`);
      symbolCell.scope = 'row'; symbolCell.dataset.column = 'symbol'; symbolCell.dataset.label = '标的';
      row.append(symbolCell);
      const quote = quoteFor(symbol);
      const price = quote || results.find(result => typeof result.price === 'number' && Number.isFinite(result.price) && result.price > 0);
      const originalTime = parseSourceTime(price?.quote_time)?.date.getTime();
      const freshOriginal = stockQuote(price) && Number.isFinite(price.price) && price.price > 0 &&
        !state.statusOffline && !state.stockRankNeedsRefresh &&
        ['watching', 'observed', 'triggered', 'evaluation_error', 'wide_spread'].includes(price.status) &&
        originalTime <= Date.now() && Date.now() - originalTime <= stockRankMaxAge;
      const reference = !freshOriginal ? stockReferences.get(symbol) : null;
      const cell = textNode('td', '', 'numeric quote-cell');
      cell.append(textNode('span', reference ? stockAmount(reference.price) : price && typeof price.price === 'number' && Number.isFinite(price.price) && price.price > 0 ? displayNumber(price.price, quoteCurrency(price)) : '—', 'quote-price'));
      if (reference) cell.append(textNode('small', stockWatchReferenceLabel(reference), 'quote-time quote-provenance'));
      else if (market === 'alpaca' && equityStocks() && price?.price > 0) cell.append(textNode('small', `${freshOriginal ? '原警报报价 · 买卖报价中间价' : '历史原警报报价 · 买卖报价中间价 · 仅参考'}${state.statusOffline || state.stockRankNeedsRefresh ? ' · 上次读取 · 非实时' : ''}`, 'quote-time quote-provenance'));
      const stampTime = reference ? reference.queried_at || reference.quote_time : price?.quote_time;
      if (!missingTime(stampTime)) {
        const stamp = sourceTime(stampTime, 'quote-stamp');
        if (stamp.matches('time')) stamp.title = stamp.textContent;
        stamp.prepend(reference ? reference.queried_at ? '查询时间：' : reference.state === 'historical' ? '历史源时间：' : '源时间：' : '报价 ');
        cell.append(stamp);
      }
      if (reference || quote || stockQuote(price) || price?.feed === 'binance-equity-perp-last') {
        const details = textNode('details', '', 'quote-details');
        details.open = openQuotes.has(symbol);
        details.append(textNode('summary', '报价详情'));
        if (reference) {
          details.append(textNode('small', `展示参考价：${stockAmount(reference.price)} · ${stockWatchReferenceLabel(reference)}`, 'quote-time'));
          const when = textNode('small', reference.queried_at ? '展示价查询时间（非报价时间）：' : '展示价源时间：', 'quote-time');
          when.append(sourceTime(reference.queried_at || reference.quote_time));
          details.append(when, textNode('small', `展示市场阶段：${stockPhase(reference)}`, 'quote-time'));
          details.append(textNode('small', `原警报报价：${stockAmount(price?.price)} · 原观察状态：${quote?.status || price?.status || '未返回'}`, 'quote-time'));
        }
        if (quote || stockQuote(price)) {
          const when = textNode('small', '报价时间：', 'quote-time');
          when.append(sourceTime(price.quote_time));
          details.append(when);
        }
        if (price?.feed === 'binance-equity-perp-last') details.append(textNode('small', '币安永续实际成交 · binance-equity-perp-last', 'quote-time'));
        if (stockQuote(price)) {
          details.append(textNode('small', `买价：${stockAmount(price.bid)} · 卖价：${stockAmount(price.ask)}`, 'quote-time stock-bbo'));
          if (Number.isFinite(price.bid) && price.bid > 0 && Number.isFinite(price.ask) && price.ask >= price.bid && Number.isFinite(price.price) && price.price > 0) {
            const spread = (price.ask - price.bid) / price.price * 100;
            const cap = price.spread_limit_percent;
            const rounded = spread.toFixed(2);
            const measured = spread > 0 && spread < .01 ? '<0.01' : price.status === 'wide_spread' && +rounded <= cap ? `>${cap}` : rounded;
            const limit = Number.isFinite(cap) && cap > 0 ? `（警报上限 ${cap}%）` : '';
            details.append(textNode('small', `价差：${measured}%${limit}`, 'quote-time'));
          }
          details.append(textNode('small', `市场阶段：${stockPhase(price)} · 交易状态：${typeof price.trading_status === 'string' && price.trading_status ? price.trading_status : '未知'}`, 'quote-time stock-session'));
          details.append(textNode('small', '买卖报价中间价 · binance-stock-midpoint', 'quote-time'));
          if (['market_closed', 'market_halted', 'disconnected', 'stale', 'unavailable'].includes(price.status)) details.append(textNode('small', '保留报价 · 当前不可评估', 'quote-time'));
          if (price.status === 'wide_spread') details.append(textNode('small', '仅展示，不参与警报或历史参考价', 'quote-time'));
        }
        cell.append(details);
      }
      cell.dataset.column = 'price';
      cell.dataset.label = columns[1][0];
      row.append(cell);
      for (const [index, window] of windows.entries()) {
        const aggregate = aggregates[index];
        const change = spreadStatus ? undefined : aggregate.change;
        const changeText = !spreadStatus && aggregate.conflict ? '多参考' : typeof change !== 'number' ? '—' : change !== 0 && Math.abs(change) < 0.01 ? `${change > 0 ? '+' : '-'}<0.01%` : `${change > 0 ? '+' : ''}${change.toLocaleString('zh-CN', {maximumFractionDigits: 2})}%`;
        const cell = textNode('td', changeText, `numeric ${change > 0 ? 'positive' : change < 0 ? 'negative' : ''}`);
        cell.dataset.column = 'change';
        cell.dataset.label = `${readableDuration(window)}涨跌幅`;
        cell.title = spreadStatus || `${readableDuration(window)}：${aggregate.conflict ? '参考不一致；' : ''}${aggregate.results.map(result => stockWarmup(result) || labels[result.status] || result.status).join(' / ') || '待采集'}`;
        row.append(cell);
      }
      const statuses = spreadStatus ? [] : results.map(result => stockWarmup(result) || labels[result.status] || `未知状态（${result.status || '未返回'}）`);
      if (quote) {
        statuses.unshift(spreadStatus || quoteLabels[quote.status] || '观察状态未知');
        if (quote.feed === 'yahoo-public' && quote.status !== 'delayed') statuses.push(quoteLabels.delayed);
      }
      if (state.modern ? !alertsFor(symbol).length : !saved.strategies.length) statuses.push('仅观察 · 未配置警报');
      if (!spreadStatus && aggregates.some(aggregate => aggregate.conflict)) statuses.push('参考不一致');
      if (symbolWindows(symbol).some(window => !results.some(result => sameDuration(window, result.window)))) statuses.push('部分窗口待采集');
      const statusText = statuses.length ? [...new Set(statuses)].join(' / ') : saved.strategies.length ? '待采集' : '仅观察 · 未配置警报';
      const statusCell = textNode('td', '', `row-status${state.statusOffline || quote && !['watching', 'delayed'].includes(quote.status) || aggregates.some(aggregate => aggregate.conflict) || results.some(result => !['observed', 'warming_up'].includes(result.status)) ? ' degraded' : ''}`);
      const historyWindows = spreadStatus ? [] : results.filter(result => result.status === 'warming_up').map(result => result.window).filter((window, index, list) => list.findIndex(other => sameDuration(window, other)) === index);
      const history = historyWindows.length ? `积累历史：${historyWindows.map(window => readableDuration(window).replace(/\s/g, '')).join('、')}` : '';
      const visibleStatuses = [...new Set(statuses)].filter(text => !['正在观察', '已观察', '等待历史参考价'].includes(text) && !text.startsWith('积累股票历史（需 '));
      const priority = text => {
        if (text.includes('连接已断开')) return 0;
        if (text.includes('停牌或暂停')) return 1;
        if (text.includes('市场休市')) return 2;
        if (text.includes('未知')) return 3;
        if (text.includes('过期') || text.includes('不可用') || text === spreadStatus) return 4;
        if (text.includes('异常') || text.includes('无效') || text.includes('未启用') || text.includes('需要数据凭据')) return 5;
        if (text.includes('达到阈值')) return 6;
        if (text.includes('参考不一致')) return 7;
        return 8;
      };
      visibleStatuses.sort((left, right) => priority(left) - priority(right));
      const compact = [...visibleStatuses, ...(history ? [history] : [])];
      if (!compact.length) compact.push(statuses.includes('已观察') ? '已观察' : quote?.status === 'watching' ? '正在观察' : statusText);
      statusCell.append(textNode('span', `${state.statusOffline ? '离线 · 上次：' : ''}${compact[0]}`, 'status-primary'));
      statusCell.append(textNode('span', compact.slice(1).join(' / '), 'status-secondary'));
      statusCell.append(textNode('span', state.statusOffline ? `离线 · 上次：${statusText}` : statusText, 'sr-only'));
      statusCell.dataset.column = 'status'; statusCell.dataset.label = '状态'; row.append(statusCell);
      const action = document.createElement('td');
      action.dataset.column = 'actions'; action.dataset.label = '操作';
      const actionGroup = textNode('div', '', 'watch-actions');
      action.append(actionGroup);
      if (state.modern) {
        const configured = alertsFor(symbol).length > 0;
        const alert = textNode('button', configured ? '警报 · 已配置' : '警报 · 未配置', `button alert-action ${configured ? 'configured' : 'unconfigured'}`);
        alert.type = 'button'; alert.dataset.alertSymbol = symbol;
        alert.disabled = alertMutationBlocked();
        alert.title = configured ? '编辑此标的已保存警报' : '自定义设置：为此标的配置警报';
        actionGroup.append(alert);
      }
      const remove = textNode('button', pending ? '待移除' : '移除观察', 'button quiet danger-text');
      remove.type = 'button';
      remove.dataset.removeSymbol = symbol;
      remove.disabled = pending || state.watchSaving || state.extremeSaving || state.saving || state.loading || state.loggingOut || state.conflict;
      remove.setAttribute('aria-label', `移除观察 ${symbol}`);
      remove.title = `从自选列表中移除 ${symbol}`;
      actionGroup.append(remove);
      row.append(action);
      fragment.append(row);
    }
    $('#watch-table tbody').replaceChildren(fragment);
    $('#watch-empty').hidden = matching.length > 0;
    $('#watch-empty').textContent = saved.symbols.length ? '没有匹配的已保存自选。' : '此市场没有已保存自选。添加观察即可开始，无需警报或凭据。';
    const changed = JSON.stringify(symbols(market)) !== JSON.stringify(saved.symbols);
    message($('#watch-draft-note'), changed ? '自选草稿已更改；表中仍为服务器已保存列表。保存后应用，未保存的新代码不显示行情。' : '', 'warning');
    if (focusQuote !== undefined) {
      [...table.querySelectorAll('tbody tr[data-symbol]')].find(row => row.dataset.symbol === focusQuote)?.querySelector('.quote-details > summary')?.focus({ preventScroll: true });
    } else if (focusSort !== undefined || focusRemove !== undefined || focusAction !== undefined) {
      const replacement = [...$('#watch-table').querySelectorAll('button')].find(button => focusAction ? button.dataset[focusAction] === focusSymbol : focusSort !== undefined ? button.dataset.sort === focusSort : button.dataset.removeSymbol === focusRemove);
      if (replacement && !replacement.disabled) replacement.focus({ preventScroll: true });
    }
  }

  function appendSymbols(market, batch) {
    const input = $(`#${market}-${batch ? 'batch-input' : 'add-symbol'}`);
    const additions = batch ? symbolTokens(input.value, market) : [canonicalSymbol(input.value, market)].filter(Boolean);
    const current = batch ? symbols(market) : state.baseline?.markets[market].symbols || [];
    const seen = new Set(current);
    let duplicates = 0;
    let error = '';
    if (!additions.length) error = '请填写完整交易代码。';
    for (const symbol of [...current, ...additions]) {
      if (!/^[A-Z0-9][A-Z0-9.-]{0,31}$/.test(symbol)) { error = '代码须为 1–32 位英文或数字，可含点和短横线；请检查非法字符。'; break; }
    }
    for (const symbol of additions) { if (seen.has(symbol)) duplicates++; seen.add(symbol); }
    if (seen.size > 100) error = '每市场最多 100 个标的。';
    message($(`#${market}-symbol-message`), error || `${duplicates ? `已合并重复 ${duplicates} 项；` : ''}已加入草稿，保存后开始观察。`, error ? 'error' : 'success');
    if (error) return;
    if (!batch) {
      if (seen.size === current.length) { message($(`#${market}-symbol-message`), '已在观察列表中，重复代码已合并。', 'success'); input.value = ''; return; }
      saveWatchlist(market, [...seen], input);
      return;
    }
    $(`#${market}-symbols`).value = [...seen].join('\n');
    input.value = '';
    updateFormState();
    input.focus();
  }

  async function saveWatchlist(market, wanted, input = null) {
    if (!state.baseline || state.watchSaving || state.extremeSaving || state.saving || state.loading || state.loggingOut || state.conflict || state.webhookTesting) return;
    const notice = $(`#${market}-symbol-message`);
    if (JSON.stringify(symbols(market)) !== JSON.stringify(state.baseline.markets[market].symbols)) {
      message(notice, '此市场完整列表有未保存草稿；请先保存或放弃列表编辑，再即时添加或移除。其他策略和凭据草稿不受影响。', 'warning');
      return;
    }
    const epoch = state.epoch;
    const expected = { ...state.baseline, markets: { ...state.baseline.markets, [market]: { ...state.baseline.markets[market], symbols: wanted } } };
    state.watchSaving = true;
    updateFormState();
    message(notice, '正在保存观察列表并读回核对…');
    let accepted = false;
    try {
      const result = await api('/api/watchlist', { method: 'POST', body: { revision: state.revision, market, symbols: wanted } });
      if (epoch !== state.epoch) return;
      accepted = true;
      if (typeof result.revision !== 'string' || !result.revision) throw new Error('missing revision');
      const verified = safeSettings(await api('/api/settings'));
      if (epoch !== state.epoch) return;
      const expectedAlerts = state.modern ? expected.alerts.filter(alert => alert.market !== market || wanted.includes(alert.symbol)) : [];
      if (verified.revision !== result.revision || !sameSavedSettings(expected, verified) || verified.webhook_configured !== expected.webhook_configured || verified.alpaca_configured !== expected.alpaca_configured || state.modern && (!sameAlerts(expectedAlerts,verified.alerts || []) || JSON.stringify(expected.webhooks) !== JSON.stringify(verified.webhooks))) throw new Error('readback mismatch');
      // Merge saved baseline only. Never remount editors or clear unrelated secrets.
      state.baseline = verified;
      state.revision = verified.revision;
      invalidateRuntimeStatus();
      $(`#${market}-symbols`).value = verified.markets[market].symbols.join('\n');
      $('#revision-label').textContent = `版本 ${verified.revision}`;
      if (input) input.value = '';
      if (state.modern) for (const alert of expected.alerts) { if (alert.market === market && !wanted.includes(alert.symbol)) state.alertDrafts.delete(alertKey(market,alert.symbol)); }
      message(notice, '观察列表已保存并核对；未保存的警报与连接草稿仍保留。', 'success');
      refreshWebhookStatus();
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      const uncertain = accepted || !error.status || error.status >= 500;
      if (error.status === 409 || uncertain) state.conflict = true;
      message(notice, error.status === 409 ? '配置已变化；本地草稿仍保留，请重新载入后检查，不会自动覆盖。' : uncertain ? '观察保存结果未能核对；请重新载入确认，暂不重复提交。本地草稿仍保留。' : '观察列表未保存，请检查代码、数量或访问权限；输入与草稿仍保留。', 'error');
    } finally {
      if (epoch === state.epoch) { state.watchSaving = false; updateFormState(); }
    }
  }

  function renderTemplates() {
    const list = $('#template-list');
    if (!list) return;
    list.replaceChildren();
    const templates = state.templateDrafts;
    if ($('#templates-empty')) $('#templates-empty').hidden = templates.length > 0;
    const saved = state.baseline?.templates || [];
    state.templateDirty = !sameTemplates(templates, saved);
    if ($('#save-templates-button')) {
      $('#save-templates-button').disabled = !state.templateDirty || state.watchSaving || state.extremeSaving || state.saving || state.conflict;
    }
    for (const tpl of templates) {
      const card = textNode('article', '', 'template-card');
      card.dataset.templateId = tpl.id;
      const header = textNode('div', '', 'template-card-header');
      header.append(textNode('h3', tpl.name, 'template-card-title'));
      header.append(textNode('span', `${tpl.strategies.length} 个条件`, 'badge'));
      const body = textNode('div', '', 'template-card-body');
      if (tpl.strategies.length === 0) {
        body.append(textNode('p', '未配置任何条件。', 'field-hint'));
      } else {
        for (const s of tpl.strategies) {
          const target = (state.baseline?.webhooks || []).find(w => w.id === s.webhook_id);
          const dirText = s.direction === 'up' ? '上涨' : s.direction === 'down' ? '下跌' : '涨跌';
          body.append(textNode('span', `${readableDuration(s.window)} ${dirText} ≥ ${s.threshold_percent}%${target ? ` · ${target.name}` : ''}`, 'template-condition-pill'));
        }
      }
      const actions = textNode('div', '', 'template-card-actions');
      const editBtn = textNode('button', '编辑模板', 'button secondary');
      editBtn.type = 'button'; editBtn.dataset.editTemplate = tpl.id;
      const delBtn = textNode('button', '删除', 'button quiet danger-text');
      delBtn.type = 'button'; delBtn.dataset.removeTemplate = tpl.id;
      actions.append(editBtn, delBtn);
      card.append(header, body, actions);
      list.append(card);
    }
  }

  function availableTemplates() {
    return state.templateDrafts;
  }

  function formatWindowSummary(raw) {
    if (!raw) return '';
    const simple = readableDuration(raw);
    if (simple && simple !== '未填写') return simple.replace(/\s+/g, '');
    const match = String(raw).match(/^(\d+(?:\.\d+)?)(h|m|s|d)$/);
    if (!match) return raw;
    const unitMap = { h: '小时', m: '分钟', s: '秒', d: '天' };
    return `${match[1]}${unitMap[match[2]] || match[2]}`;
  }

  function syncConditionSummary(card) {
    if (!card) return;
    const windowInput = card.querySelector('[data-field="window"]');
    const dirSelect = card.querySelector('[data-field="direction"]');
    const threshInput = card.querySelector('[data-field="threshold_percent"]');
    const targetSelect = card.querySelector('[data-field="webhook_id"]');

    const rawWindow = windowInput?.value?.trim() || '';
    const dir = dirSelect?.value || 'both';
    const rawThresh = threshInput?.value?.trim() || '';

    const pillWindow = card.querySelector('[data-role="pill-window"]');
    const pillMove = card.querySelector('[data-role="pill-move"]');
    const pillTarget = card.querySelector('[data-role="pill-target"]');

    if (pillWindow) {
      pillWindow.textContent = rawWindow ? `回看 ${formatWindowSummary(rawWindow)}` : '回看未设';
    }
    if (pillMove) {
      const dirText = dir === 'up' ? '仅上涨' : dir === 'down' ? '仅下跌' : '双向';
      const threshClean = rawThresh ? `${rawThresh.replace(/%$/, '')}%` : '--%';
      pillMove.textContent = `${dirText} ≥ ${threshClean}`;
    }
    if (pillTarget) {
      if (targetSelect) {
        const selectedOpt = targetSelect.options[targetSelect.selectedIndex];
        const name = selectedOpt?.textContent?.replace(/（未配置地址）$/, '').trim();
        if (targetSelect.value && name && name !== '请选择已保存通知目标' && name !== '无默认目标（套用时手动选择）') {
          pillTarget.textContent = `目标: ${name}`;
          pillTarget.hidden = false;
        } else {
          pillTarget.textContent = '未选目标';
          pillTarget.hidden = false;
        }
      } else {
        pillTarget.hidden = true;
      }
    }
  }

  function syncConditionState() {
    const alertCards = $('#alert-conditions')?.querySelectorAll('.strategy-card') || [];
    const addAlertBtn = $('#add-alert-condition');
    const alertEmpty = $('#alert-conditions-empty');
    if (alertEmpty) alertEmpty.hidden = alertCards.length > 0;
    if (addAlertBtn) {
      addAlertBtn.disabled = alertCards.length >= 10;
      addAlertBtn.textContent = alertCards.length >= 10 ? '＋ 添加条件（已达 10 条上限）' : '＋ 添加条件';
    }

    const tplCards = $('#template-conditions')?.querySelectorAll('.strategy-card') || [];
    const addTplBtn = $('#add-template-condition');
    const tplEmpty = $('#template-conditions-empty');
    if (tplEmpty) tplEmpty.hidden = tplCards.length > 0;
    if (addTplBtn) {
      addTplBtn.disabled = tplCards.length >= 10;
      addTplBtn.textContent = tplCards.length >= 10 ? '＋ 添加条件（已达 10 条上限）' : '＋ 添加条件';
    }
  }

  function renumberConditions(container) {
    const el = typeof container === 'string' ? $(container) : container;
    if (!el) return;
    const cards = [...el.querySelectorAll('.strategy-card')];
    cards.forEach((card, index) => {
      const title = card.querySelector('[data-role="strategy-title"]');
      if (title) title.textContent = `条件 ${index + 1}`;
    });
    syncConditionState();
  }

  function addTemplateCondition(strategy = null, startExpanded = false) {
    const cards = [...$('#template-conditions').querySelectorAll('.strategy-card')];
    if (cards.length >= 10) return;
    const ids = new Set(cards.map(readStrategy).map(item => item.id));
    let serial = 1; while (ids.has(`s${serial}`)) serial++;
    const values = strategy || { id: `s${serial}`, window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: '' };
    const card = addStrategy(null, values, !strategy);
    card.classList.add('condition-card');
    $('#template-conditions').append(card);
    card.querySelector('[data-role="strategy-title"]').textContent = `条件 ${cards.length + 1}`;

    const select = document.createElement('select'); select.dataset.field = 'webhook_id'; select.id = `template-target-${++state.strategySerial}`;
    const label = textNode('label', '默认通知目标（可选）'); label.htmlFor = select.id;
    const empty = textNode('option', '无默认目标（套用时手动选择）'); empty.value = ''; select.append(empty);
    for (const target of state.baseline?.webhooks || []) { const option = textNode('option', target.name + (target.configured ? '' : '（未配置地址）')); option.value = target.id; option.disabled = !target.configured; select.append(option); }
    select.value = values.webhook_id || '';
    const field = textNode('div', '', 'field'); field.append(label, select);
    const targetSlot = card.querySelector('[data-role="target-slot"]');
    if (targetSlot) targetSlot.append(field); else card.append(field);

    const toggleBtn = card.querySelector('[data-action="toggle-edit"]');
    const editor = card.querySelector('[data-role="strategy-editor"]');
    const editorFooter = card.querySelector('[data-role="editor-footer"]');
    if (toggleBtn) toggleBtn.hidden = false;
    if (editorFooter) editorFooter.hidden = false;
    if (editor) {
      editor.hidden = !startExpanded;
      if (toggleBtn) toggleBtn.textContent = startExpanded ? '收起' : '设置';
    }

    syncConditionSummary(card);
    syncConditionState();
    if (startExpanded) card.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' });
  }

  function readTemplateConditions() {
    return [...$('#template-conditions').querySelectorAll('.strategy-card')].map(card => ({ ...readStrategy(card), webhook_id: card.querySelector('[data-field="webhook_id"]')?.value || '' }));
  }

  function openTemplateDialog(templateId = null) {
    if (state.watchSaving || state.extremeSaving || state.saving) return;
    state.templateEditor = templateId;
    const tpl = templateId ? state.templateDrafts.find(t => t.id === templateId) : null;
    const edit = state.templateEdits.get(templateId || '__new__');
    $('#template-dialog-title').textContent = tpl ? '编辑警报模板' : '新增警报模板';
    $('#template-name-input').value = edit ? edit.name : tpl ? tpl.name : '';
    $('#template-conditions').replaceChildren();
    if (edit) {
      $('#template-conditions').append(...edit.nodes);
    } else if (tpl && tpl.strategies.length > 0) {
      tpl.strategies.forEach((strat) => addTemplateCondition(strat, false));
    } else {
      addTemplateCondition(null, true);
    }
    syncConditionState();
    $('#template-dialog').hidden = false;
    state.templateEditorInitial = edit ? edit.initial : templateEditorFingerprint();
    $('#runtime-toggle').inert = true;
    $('#app-view .topbar').inert = true; $('#settings-form').inert = true; $('.section-nav').inert = true;
    message($('#template-message'), '');
    $('#template-name-input').focus();
  }

  function templateEditorFingerprint() {
    return JSON.stringify([$('#template-name-input').value, [...$('#template-conditions').querySelectorAll('input,select,textarea')].map(input => [input.dataset.field || input.id, input.value])]);
  }

  function closeTemplateDialog(force = false) {
    if (force !== true && !$('#template-dialog').hidden) {
      state.templateEdits.set(state.templateEditor || '__new__', { name: $('#template-name-input').value, nodes: [...$('#template-conditions').children], initial: state.templateEditorInitial, dirty: templateEditorFingerprint() !== state.templateEditorInitial });
    }
    $('#template-dialog').hidden = true;
    $('#runtime-toggle').inert = false;
    $('#app-view .topbar').inert = false; $('#settings-form').inert = false; $('.section-nav').inert = false;
    state.templateEditor = null;
    updateFormState();
  }

  function confirmTemplateEdit() {
    const name = $('#template-name-input').value.trim();
    if (!name || name.length > 80) {
      message($('#template-message'), '模板名称须填写 1–80 个字符。', 'error');
      $('#template-name-input').focus();
      return;
    }
    const strategies = readTemplateConditions();
    const valid = strategies.every(strategy =>
      /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(strategy.id) &&
      ['up', 'down', 'both'].includes(strategy.direction) &&
      Number.isFinite(strategy.threshold_percent) && strategy.threshold_percent > 0 &&
      strategy.reset_ratio > 0 && strategy.reset_ratio < 1 &&
      seconds(strategy.window) >= 60 && seconds(strategy.window) <= 2592000 &&
      seconds(strategy.cooldown) >= 0 && seconds(strategy.anchor_tolerance) > 0 && seconds(strategy.max_price_age) > 0 &&
      (!strategy.webhook_id || state.baseline.webhooks.some(target => target.id === strategy.webhook_id && target.configured))
    );
    if (!valid || new Set(strategies.map(s => s.id)).size !== strategies.length) {
      message($('#template-message'), '请检查条件参数：窗口 1m–30d、正百分比，并选择已配置的通知目标（或留空）。', 'error');
      return;
    }
    const id = state.templateEditor || `tpl_${window.crypto.randomUUID().replace(/-/g, '').slice(0, 16)}`;
    const newTpl = { id, name, strategies };
    const existingIndex = state.templateDrafts.findIndex(t => t.id === id);
    if (existingIndex >= 0) {
      state.templateDrafts[existingIndex] = newTpl;
    } else {
      if (state.templateDrafts.length >= 30) {
        message($('#template-message'), '最多支持 30 个模板。', 'error');
        return;
      }
      state.templateDrafts.push(newTpl);
    }
    state.templateEdits.delete(state.templateEditor || '__new__');
    closeTemplateDialog(true);
    renderTemplates();
    updateFormState();
    message($('#templates-message'), `模板「${name}」已添加；可在标的警报直接套用，点击上方「保存模板变更」持久保存。`, 'info');
  }

  function removeTemplate(templateId) {
    if (state.watchSaving || state.extremeSaving || state.saving) return;
    const tpl = state.templateDrafts.find(t => t.id === templateId);
    if (!tpl) return;
    if (!window.confirm(`确认删除警报模板「${tpl.name}」？已应用此模板的标的不受影响。`)) return;
    state.templateDrafts = state.templateDrafts.filter(t => t.id !== templateId);
    state.templateEdits.delete(templateId);
    renderTemplates();
    updateFormState();
  }

  async function saveTemplates() {
    if ($('#save-templates-button').disabled || state.watchSaving || state.extremeSaving || state.saving) return;
    const baseline = state.baseline;
    const payload = state.templateDrafts;
    await independentSave('/api/alert-templates', { templates: payload }, verified =>
      sameSavedSettings(baseline, verified) && sameAlerts(baseline.alerts, verified.alerts || []) &&
      sameTemplates(payload, verified.templates || []),
      $('#templates-message'),
      () => {
        state.templateDrafts = (state.baseline.templates || []).map(t => ({ ...t, strategies: cloneAlertStrategies(t.strategies) }));
        renderTemplates();
      }
    );
  }

  function hasIndependentDrafts(includeExtreme = true) {
    if (includeExtreme && hasExtremeDrafts()) return true;
    if ($('#binance-catalog-key')?.value) return true;
    if ([...state.templateEdits.values()].some(edit => edit.dirty) || ($('#template-dialog') && !$('#template-dialog').hidden && templateEditorFingerprint() !== state.templateEditorInitial)) return true;
    if (!state.modern || !state.baseline) return false;
    if (state.endpointDirty) return true;
    if (state.templateDirty) return true;
    for (const [key, strategies] of state.alertDrafts) {
      const saved = state.baseline.alerts.find(alert => alertKey(alert.market,alert.symbol) === key)?.strategies || [];
      if (!sameAlerts([{ market: 'binance', symbol: 'draft', strategies }],[{ market: 'binance', symbol: 'draft', strategies: saved }])) return true;
    }
    if (state.alertEditor) {
      const { market, symbol } = state.alertEditor;
      const saved = state.baseline.alerts.find(alert => alert.market === market && alert.symbol === symbol)?.strategies || [];
      if (!sameAlerts([{ market, symbol, strategies: readAlertConditions() }],[{ market, symbol, strategies: saved }])) return true;
    }
    return false;
  }
  function readAlertConditions() {
    return [...$('#alert-conditions').querySelectorAll('.strategy-card')].map(card => ({ ...readStrategy(card), webhook_id: card.querySelector('[data-field="webhook_id"]').value }));
  }
  function addAlertCondition(strategy = null, startExpanded = false) {
    const cards = [...$('#alert-conditions').querySelectorAll('.strategy-card')];
    if (cards.length >= 10) return;
    const ids = new Set(cards.map(readStrategy).map(item => item.id));
    let serial = 1; while (ids.has(`s${serial}`)) serial++;
    const values = strategy || { id: `s${serial}`, window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: '' };
    const card = addStrategy(null, values, !strategy);
    card.classList.add('condition-card');
    $('#alert-conditions').append(card);
    card.querySelector('[data-role="strategy-title"]').textContent = `条件 ${cards.length + 1}`;

    const select = document.createElement('select'); select.dataset.field = 'webhook_id'; select.id = `alert-target-${++state.strategySerial}`;
    const label = textNode('label', '通知目标'); label.htmlFor = select.id;
    const empty = textNode('option', '请选择已保存通知目标'); empty.value = ''; select.append(empty);
    const configuredTargets = (state.baseline.webhooks || []).filter(target => target.configured);
    for (const target of state.baseline.webhooks || []) { const option = textNode('option', target.name + (target.configured ? '' : '（未配置地址）')); option.value = target.id; option.disabled = !target.configured; select.append(option); }
    select.value = values.webhook_id || (configuredTargets.length === 1 ? configuredTargets[0].id : '');
    const field = textNode('div', '', 'field'); field.append(label, select);
    const targetSlot = card.querySelector('[data-role="target-slot"]');
    if (targetSlot) targetSlot.append(field); else card.append(field);

    const toggleBtn = card.querySelector('[data-action="toggle-edit"]');
    const editor = card.querySelector('[data-role="strategy-editor"]');
    const editorFooter = card.querySelector('[data-role="editor-footer"]');
    if (toggleBtn) toggleBtn.hidden = false;
    if (editorFooter) editorFooter.hidden = false;
    if (editor) {
      editor.hidden = !startExpanded;
      if (toggleBtn) toggleBtn.textContent = startExpanded ? '收起' : '设置';
    }

    syncConditionSummary(card);
    syncConditionState();
    if (startExpanded) card.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' });
  }
  function findMatchingTemplate(strategies) {
    if (!strategies || strategies.length === 0) return null;
    return availableTemplates().find(tpl => {
      if (tpl.strategies.length !== strategies.length) return false;
      return tpl.strategies.every((s, i) => {
        const e = strategies[i];
        if (!e) return false;
        return sameDuration(s.window, e.window) &&
          s.direction === e.direction &&
          s.threshold_percent === e.threshold_percent &&
          sameDuration(s.cooldown, e.cooldown) &&
          s.reset_ratio === e.reset_ratio &&
          sameDuration(s.anchor_tolerance, e.anchor_tolerance) &&
          sameDuration(s.max_price_age, e.max_price_age) &&
          (s.webhook_id === e.webhook_id || (!s.webhook_id && !e.webhook_id));
      });
    }) || null;
  }

  function openAlertDialog(market, symbol) {
    if (alertMutationBlocked() || !state.baseline.markets[market]?.symbols.includes(symbol)) return;
    state.alertEditor = { market, symbol };
    const key = alertKey(market, symbol);
    const saved = state.baseline.alerts.find(alert => alert.market === market && alert.symbol === symbol)?.strategies || [];
    $('#alert-conditions').replaceChildren();
    const existing = state.alertDrafts.get(key) || saved;
    existing.forEach((strat) => addAlertCondition(strat, false));
    syncConditionState();
    $('#alert-dialog-title').textContent = `${marketLabels[market]} · ${symbol} 警报`;
    $('#alert-target-guidance').hidden = state.baseline.webhooks.some(target => target.configured);

    const select = $('#apply-template-select');
    if (select) {
      select.replaceChildren(textNode('option', '— 选择模板快速填充 —', ''));
      select.firstElementChild.value = '';
      for (const tpl of availableTemplates()) {
        const opt = textNode('option', `${tpl.name} (${tpl.strategies.length}个条件)`);
        opt.value = tpl.id;
        select.append(opt);
      }
      let storedTplId = state.symbolAppliedTemplate.get(key);
      if (!storedTplId) {
        try { storedTplId = localStorage.getItem('mw_applied_tpl_' + key); } catch {}
      }
      let matched = null;
      if (storedTplId) {
        const storedTpl = availableTemplates().find(t => t.id === storedTplId);
        if (storedTpl && findMatchingTemplate(existing)?.id === storedTpl.id) {
          matched = storedTpl;
        }
      }
      if (!matched) {
        matched = findMatchingTemplate(existing);
      }
      select.value = matched ? matched.id : '';
    }
    const clearBtn = $('#clear-symbol-alerts');
    if (clearBtn) clearBtn.hidden = saved.length === 0;

    $('#alert-dialog').hidden = false;
    $('#runtime-toggle').inert = true;
    $('#app-view .topbar').inert = true; $('#settings-form').inert = true; $('.section-nav').inert = true; $('#market-switch').inert = true;
    message($('#alert-message'), '');
    $('#close-alert-dialog').focus();
  }

  function applySelectedTemplate() {
    const select = $('#apply-template-select');
    if (!select || !select.value) {
      message($('#alert-message'), '请先在下拉列表中选择一个警报模板。', 'warning');
      return;
    }
    const tpl = availableTemplates().find(t => t.id === select.value);
    if (!tpl) return;
    const { market, symbol } = state.alertEditor;
    const key = alertKey(market, symbol);
    state.symbolAppliedTemplate.set(key, tpl.id);
    try { localStorage.setItem('mw_applied_tpl_' + key, tpl.id); } catch {}
    $('#alert-conditions').replaceChildren();
    const configuredTargets = (state.baseline?.webhooks || []).filter(w => w.configured);
    tpl.strategies.forEach((s, idx) => {
      const webhook_id = s.webhook_id || (configuredTargets.length === 1 ? configuredTargets[0].id : '');
      addAlertCondition({ ...s, id: `s${idx + 1}`, webhook_id }, false);
    });
    message($('#alert-message'), `已套用模板「${tpl.name}」；可点击小卡片「设置」微调指标，点击右下角保存生效。`, 'success');
    select.value = tpl.id;
    syncConditionState();
    updateFormState();
  }

  async function clearCurrentSymbolAlerts() {
    if (!state.alertEditor || state.watchSaving || state.conflict) return;
    const { market, symbol } = state.alertEditor;
    const saved = state.baseline.alerts.find(alert => alert.market === market && alert.symbol === symbol)?.strategies || [];
    if (!saved.length) {
      closeAlertDialog();
      return;
    }
    if (!window.confirm(`确认清除「${symbol}」的全部警报？\n标的将保留在自选观察中。`)) return;
    const baseline = state.baseline;
    const expected = baseline.alerts.filter(alert => alert.market !== market || alert.symbol !== symbol);
    const normalize = list => [...list].sort((a,b) => alertKey(a.market,a.symbol).localeCompare(alertKey(b.market,b.symbol)));
    await independentSave('/api/symbol-alerts', { market, symbol, strategies: [] }, verified =>
      sameSavedSettings(baseline, verified) && JSON.stringify(baseline.webhooks) === JSON.stringify(verified.webhooks) &&
      sameAlerts(normalize(expected), normalize(verified.alerts || [])),
      $('#alert-message'),
      () => {
        state.alertDrafts.delete(alertKey(market, symbol));
        state.symbolAppliedTemplate.delete(alertKey(market, symbol));
        try { localStorage.removeItem('mw_applied_tpl_' + alertKey(market, symbol)); } catch {}
        closeAlertDialog(true);
      }
    );
  }
  function closeAlertDialog(force = false) {
    const forced = force === true;
    if ((!forced && state.watchSaving) || !state.alertEditor) return;
    const { market, symbol } = state.alertEditor;
    if (!forced) state.alertDrafts.set(alertKey(market, symbol), readAlertConditions());
    $('#alert-dialog').hidden = true;
    $('#runtime-toggle').inert = false;
    $('#app-view .topbar').inert = false; $('#settings-form').inert = false; $('.section-nav').inert = false; $('#market-switch').inert = false;
    state.alertEditor = null;
    updateFormState();
    [...$('#watch-table').querySelectorAll('[data-alert-symbol]')].find(button => button.dataset.alertSymbol === symbol)?.focus();
  }
  function sameAlerts(expected, actual) {
    if (expected.length !== actual.length) return false;
    return expected.every((alert, index) => {
      const other = actual[index];
      return other && alert.market === other.market && alert.symbol === other.symbol && alert.strategies.length === other.strategies.length && alert.strategies.every((strategy, i) => [...strategyFields, 'webhook_id'].every(name => durationFields.has(name) ? sameDuration(strategy[name], other.strategies[i][name]) : strategy[name] === other.strategies[i][name]));
    });
  }
  function mergeVerified(verified) {
    state.baseline = verified; state.revision = verified.revision; invalidateRuntimeStatus();
    $('#revision-label').textContent = `版本 ${verified.revision}`;
    refreshWebhookStatus();
  }
  async function independentSave(path, payload, verify, notice, onSuccess) {
    if (state.saving || state.watchSaving || state.extremeSaving || state.loading || state.loggingOut || state.conflict || state.webhookTesting) return;
    const epoch = state.epoch;
    state.watchSaving = true; updateFormState(); $('#alert-fields').disabled = true;
    message(notice, '正在保存并读回核对…');
    let accepted = false;
    try {
      const result = await api(path, { method: 'POST', body: { revision: state.revision, ...payload } });
      if (epoch !== state.epoch) return;
      accepted = true;
      if (path === '/api/webhooks') for (const card of endpointCards()) { card.querySelector('[data-endpoint-field="url"]').value = ''; card.querySelector('[data-endpoint-field="headers"]').value = ''; }
      const verified = safeSettings(await api('/api/settings'));
      if (epoch !== state.epoch) return;
      if (!result.revision || verified.revision !== result.revision || !verify(verified)) throw new Error('readback mismatch');
      mergeVerified(verified); onSuccess?.();
      message(notice, path === '/api/symbol-alerts' && payload.market === 'alpaca' && payload.strategies.length && verified.equity_source === 'alpaca' && !verified.alpaca_configured ? '保存成功 · 已读回核对。警报未启用：需要 Alpaca 数据凭据；公开参考不用于报警。' : '保存成功 · 已读回核对。', 'success');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      if (accepted || !error.status || error.status >= 500 || error.status === 409) state.conflict = true;
      message(notice, state.conflict ? '保存结果未能核对或配置冲突；草稿仍保留，请重新载入确认，暂不重复提交。' : '未保存：请检查参数、通知目标或引用关系；草稿仍保留。', 'error');
    } finally { if (epoch === state.epoch) { state.watchSaving = false; $('#alert-fields').disabled = false; updateFormState(); } }
  }
  async function saveSymbolAlerts() {
    if (!state.alertEditor || state.watchSaving || state.conflict) return;
    const strategies = readAlertConditions();
    const valid = strategies.every(strategy => /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(strategy.id) && ['up','down','both'].includes(strategy.direction) && Number.isFinite(strategy.threshold_percent) && strategy.threshold_percent > 0 && strategy.reset_ratio > 0 && strategy.reset_ratio < 1 && seconds(strategy.window) >= 60 && seconds(strategy.window) <= 2592000 && seconds(strategy.cooldown) >= 0 && seconds(strategy.anchor_tolerance) > 0 && seconds(strategy.max_price_age) > 0 && state.baseline.webhooks.some(target => target.id === strategy.webhook_id && target.configured));
    if (!valid || new Set(strategies.map(strategy => strategy.id)).size !== strategies.length) { message($('#alert-message'), '请检查条件：窗口 1m–30d、正百分比、唯一 ID、有效时长，并选择已保存的通知目标。', 'error'); return; }
    const { market, symbol } = state.alertEditor;
    if (!state.baseline.dry_run && strategies.length && !window.confirm('保存此标的正式警报可能触发通知或电话，确认继续？')) return;
    const baseline = state.baseline;
    const expected = baseline.alerts.filter(alert => alert.market !== market || alert.symbol !== symbol);
    if (strategies.length) expected.push({ market, symbol, strategies });
    const normalize = list => [...list].sort((a,b) => alertKey(a.market,a.symbol).localeCompare(alertKey(b.market,b.symbol)));
    await independentSave('/api/symbol-alerts', { market, symbol, strategies }, verified => sameSavedSettings(baseline, verified) && JSON.stringify(baseline.webhooks) === JSON.stringify(verified.webhooks) && sameAlerts(normalize(expected), normalize(verified.alerts || [])), $('#alert-message'), () => state.alertDrafts.delete(alertKey(market,symbol)));
  }

  function endpointCards() { return [...$('#endpoint-list').querySelectorAll('.endpoint-card')]; }
  function endpointDraft() {
    return endpointCards().map(card => ({ id: card.dataset.endpointId, name: card.querySelector('[data-endpoint-field="name"]').value, url: card.querySelector('[data-endpoint-field="url"]').value, headers: card.querySelector('[data-endpoint-field="headers"]').value }));
  }
  function endpointState() {
    if (!state.modern || !$('#endpoint-list')) return;
    const draft = endpointDraft();
    const saved = state.baseline.webhooks.map(target => ({ id: target.id, name: target.name, url: '', headers: '' }));
    state.endpointDirty = JSON.stringify(draft) !== JSON.stringify(saved);
    $('#save-endpoints').disabled = !state.endpointDirty || state.watchSaving || state.extremeSaving || state.saving || state.conflict || state.webhookTesting;
    $('#add-endpoint').disabled = draft.length >= 20 || state.watchSaving || state.extremeSaving || state.saving || state.conflict;
    for (const card of endpointCards()) {
      const target = state.baseline.webhooks.find(item => item.id === card.dataset.endpointId);
      const record = state.endpointTests.get(card.dataset.endpointId);
      card.querySelector('[data-test-endpoint]').disabled = !target?.configured || state.endpointDirty || state.dirty || hasIndependentDrafts() || state.watchSaving || state.extremeSaving || state.saving || state.loading || state.conflict || state.webhookTesting || record?.busy === true || record?.blocked === true;
      for (const control of card.querySelectorAll('input,textarea,[data-remove-endpoint]')) control.disabled = state.watchSaving || state.extremeSaving || state.saving || state.webhookTesting;
    }
  }
  function addEndpointCard(target, isNew = false) {
    const card = textNode('article', '', 'endpoint-card'); card.dataset.endpointId = target.id;

    const summary = textNode('div', '', 'endpoint-card-summary');
    const header = textNode('div', '', 'endpoint-card-header');
    const title = textNode('div', '', 'endpoint-card-title');
    const nameText = textNode('span', target.name || '未命名连接', 'endpoint-name-text');
    title.append(nameText);
    const saved = textNode('span', target.configured ? '已配置' : '未配置', `badge ${target.configured ? 'success' : ''}`);
    saved.dataset.endpointSaved = '';
    header.append(title, saved);

    const meta = textNode('div', '', 'endpoint-card-meta');
    meta.append(textNode('span', 'HTTPS Webhook', 'endpoint-meta-item'));
    meta.append(textNode('span', target.configured ? '安全地址已保存（不回显）' : '待配置有效 HTTPS URL', 'endpoint-meta-item'));
    meta.append(textNode('span', target.headers_configured ? '包含认证请求头' : '默认请求头', 'endpoint-meta-item'));
    const refCount = (state.baseline?.alerts || []).flatMap(a => a.strategies).filter(s => s.webhook_id === target.id).length;
    meta.append(textNode('span', `关联 ${refCount} 个标的警报`, 'endpoint-meta-item'));

    const controls = textNode('div', '', 'endpoint-card-actions');
    const editToggle = textNode('button', '修改', 'button secondary'); editToggle.type = 'button'; editToggle.dataset.editEndpoint = target.id;
    const test = textNode('button', '发送一次测试', 'button secondary'); test.type = 'button'; test.dataset.testEndpoint = target.id;
    const refresh = textNode('button', '刷新测试状态', 'button secondary'); refresh.type = 'button'; refresh.dataset.refreshEndpoint = target.id;
    const remove = textNode('button', '删除目标', 'button quiet danger-text'); remove.type = 'button'; remove.dataset.removeEndpoint = target.id;
    controls.append(editToggle, test, refresh, remove);

    const result = textNode('p', '尚无测试状态；测试可能触发电话或费用。', 'notice'); result.dataset.endpointResult = ''; result.setAttribute('role', 'status'); result.setAttribute('aria-live', 'polite');
    summary.append(header, meta, controls, result);
    card.append(summary);

    const editor = textNode('div', '', 'endpoint-card-editor');
    if (!isNew && target.configured) editor.hidden = true;

    for (const [name, label, tag] of [['name', '通知目标名称', 'input'], ['url', '替换 HTTPS 地址（留空保留）', 'input'], ['headers', '替换认证请求头 JSON（留空保留）', 'textarea']]) {
      const field = textNode('div', '', 'field'); const input = document.createElement(tag);
      input.dataset.endpointField = name; input.id = `endpoint-${++state.strategySerial}-${name}`;
      input.autocomplete = 'off'; input.spellcheck = false;
      if (tag === 'input') input.type = name === 'url' ? 'password' : 'text';
      input.value = name === 'name' ? target.name : '';
      if (name === 'url') input.placeholder = target.configured ? '已保存；留空不变，填写则替换' : '新目标必须填写 HTTPS 地址';
      const caption = textNode('label', label); caption.htmlFor = input.id; field.append(caption, input);
      if (name === 'headers') { const details = document.createElement('details'); details.append(textNode('summary', '高级认证请求头'), field); editor.append(details); } else editor.append(field);
    }
    const closeRow = textNode('div', '', 'runtime-line');
    const doneBtn = textNode('button', '完成编辑', 'button secondary');
    doneBtn.type = 'button';
    doneBtn.addEventListener('click', () => {
      editor.hidden = true;
      editToggle.textContent = '修改';
      nameText.textContent = card.querySelector('[data-endpoint-field="name"]').value.trim() || '未命名连接';
    });
    closeRow.append(doneBtn);
    editor.append(closeRow);
    card.append(editor);

    editToggle.addEventListener('click', () => {
      editor.hidden = !editor.hidden;
      editToggle.textContent = editor.hidden ? '修改' : '收起';
      if (!editor.hidden) card.querySelector('[data-endpoint-field="name"]').focus();
    });
    card.addEventListener('input', () => {
      endpointState(); updateFormState();
      nameText.textContent = card.querySelector('[data-endpoint-field="name"]').value.trim() || '未命名连接';
    });
    test.addEventListener('click', () => testEndpoint(target.id));
    refresh.addEventListener('click', () => refreshEndpoint(target.id));
    remove.addEventListener('click', () => {
      if (state.watchSaving || state.webhookTesting) return;
      if (state.baseline.alerts.some(alert => alert.strategies.some(strategy => strategy.webhook_id === target.id))) { message($('#endpoints-message'), '此目标仍被警报引用，请先修改或删除对应警报。', 'error'); return; }
      if (!window.confirm('移除通知目标？保存后会删除该目标地址与认证。')) return;
      card.remove(); endpointState();
    });
    $('#endpoint-list').append(card); return card;
  }
  function renderEndpoints() {
    $('#endpoint-list').replaceChildren(); state.endpointDirty = false; state.endpointTests.clear();
    state.baseline.webhooks.forEach(addEndpointCard); endpointState();
  }
  function endpointResult(id, text, kind = '') {
    const card = endpointCards().find(card => card.dataset.endpointId === id);
    if (card) message(card.querySelector('[data-endpoint-result]'),text,kind);
  }
  async function saveEndpoints() {
    endpointState(); if ($('#save-endpoints').disabled) return;
    const baseline = state.baseline;
    const payload = [];
    for (const draft of endpointDraft()) {
      const name = draft.name.trim();
      if (!name || name.length > 80) { message($('#endpoints-message'),'每个通知目标须填写 1–80 字的名称。','error'); return; }
      const target = { id: draft.id, name };
      if (draft.url) {
        let url; try { url = new URL(draft.url); } catch {}
        if (!url || url.protocol !== 'https:' || !url.hostname || url.username || url.password || url.hash) { message($('#endpoints-message'),'通知地址必须为 HTTPS，且不能包含用户信息或片段。','error'); return; }
        target.url = draft.url;
      } else if (!baseline.webhooks.some(item => item.id === draft.id)) { message($('#endpoints-message'),'新通知目标必须填写 HTTPS 地址。','error'); return; }
      if (draft.headers.trim()) {
        let headers; try { headers = JSON.parse(draft.headers); } catch {}
        if (!headers || Array.isArray(headers) || typeof headers !== 'object' || Object.entries(headers).some(([key,value]) => !/^[!#$%&'*+.^_`|~A-Za-z0-9-]+$/.test(key) || typeof value !== 'string' || /[\r\n]/.test(value))) { message($('#endpoints-message'),'请求头须为合法名称与字符串值的 JSON 对象，不允许换行。','error'); return; }
        target.headers = headers;
      }
      payload.push(target);
    }
    const expected = payload.map(target => ({ id: target.id, name: target.name, configured: Boolean(target.url || baseline.webhooks.find(item => item.id === target.id)?.configured), headers_configured: target.headers ? true : Boolean(baseline.webhooks.find(item => item.id === target.id)?.headers_configured) }));
    await independentSave('/api/webhooks',{ webhooks: payload }, verified => sameSavedSettings(baseline,verified) && sameAlerts(baseline.alerts,verified.alerts || []) && JSON.stringify(expected) === JSON.stringify(verified.webhooks),$('#endpoints-message'),() => {
      for (const card of endpointCards()) {
        card.querySelector('[data-endpoint-field="url"]').value = '';
        card.querySelector('[data-endpoint-field="headers"]').value = '';
        const target = state.baseline.webhooks.find(item => item.id === card.dataset.endpointId);
        card.querySelector('[data-endpoint-saved]').textContent = target.configured ? '已配置 · 正常' : '未配置地址';
        card.querySelector('[data-endpoint-field="url"]').placeholder = '已保存；留空不变，填写则替换';
        const editor = card.querySelector('.endpoint-card-editor');
        if (editor) editor.hidden = true;
      }
      state.endpointTests.clear(); endpointState();
    });
  }
  async function refreshEndpoint(id, attempt = null) {
    if (!state.baseline?.webhooks.some(target => target.id === id) || state.endpointTests.get(id)?.busy) return;
    const epoch = state.epoch, revision = state.revision;
    const record = state.endpointTests.get(id) || {}; record.busy = true; state.endpointTests.set(id,record);
    try {
      const data = await api(`/api/webhook/status?webhook_id=${encodeURIComponent(id)}`);
      if (epoch !== state.epoch || revision !== state.revision) return;
      if (data.webhook_id !== id || data.revision !== revision) { state.conflict = true; throw new Error('revision'); }
      if (typeof data.configured !== 'boolean' || !Number.isInteger(data.cooldown_seconds) || data.cooldown_seconds < 0 || !Object.hasOwn(data,'last_test')) throw new Error('format');
      const last = data.last_test;
      if (last && (last.webhook_id !== id || !['sending','accepted','rejected','unknown'].includes(last.status))) throw new Error('target mismatch');
      const requested = attempt || record.attempt;
      if (requested && (!last || last.request_id !== requested.request_id || last.webhook_id !== id || last.revision !== requested.revision || !last.event_id || requested.event_id && requested.event_id !== last.event_id)) { record.blocked = true; endpointResult(id,'未能核对当次测试；可能已送达，请先确认，勿重复测试。','warning'); return; }
      record.blocked = data.cooldown_seconds > 0 || ['sending','unknown'].includes(last?.status);
      if (!last) endpointResult(id,'尚无测试记录；服务重启会清空记录，不代表配置丢失。');
      else {
        const http = Number.isInteger(last.http_status) && last.http_status >= 100 && last.http_status <= 599 ? `（HTTP ${last.http_status}）` : '';
        const text = last.status === 'accepted' ? `通知服务已接受HTTP请求，电话是否拨通请自行确认。${http}` : last.status === 'rejected' ? `通知服务拒绝了测试请求${http}。` : last.status === 'unknown' ? '可能已送达，请先确认，勿重复测试。' : '正在发送，请勿重复操作。';
        endpointResult(id,`${last.revision !== revision ? '针对旧配置，不代表当前地址。' : ''}${text} 事件 ID：${last.event_id || '尚未返回'}；开始：${displayTime(last.started_at)}；完成：${displayTime(last.finished_at)}。${data.cooldown_seconds ? `测试冷却剩余 ${data.cooldown_seconds} 秒（上次读取值）；稍后刷新。` : ''}`,'warning');
      }
    } catch (error) {
      if (epoch !== state.epoch || revision !== state.revision) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。','error'); return; }
      record.blocked = true; endpointResult(id,state.conflict ? '配置已变化，请重新载入；勿重复测试。' : attempt || record.attempt ? '未能核对当次测试；可能已送达，请先确认，勿重复测试。' : '测试状态读取失败；请刷新状态，不会自动重发。','warning');
    } finally { if (epoch === state.epoch) { record.busy = false; endpointState(); updateFormState(); } }
  }
  async function testEndpoint(id) {
    endpointState();
    const card = endpointCards().find(card => card.dataset.endpointId === id);
    if (!card || card.querySelector('[data-test-endpoint]').disabled || state.endpointTests.get(id)?.busy) return;
    // Read current saved status before confirmation, then recheck every guard.
    const preflightEpoch = state.epoch, preflightRevision = state.revision;
    await refreshEndpoint(id); endpointState();
    if (preflightEpoch !== state.epoch || preflightRevision !== state.revision) return;
    if (!state.authenticated || card.querySelector('[data-test-endpoint]').disabled || state.dirty || hasIndependentDrafts()) return;
    if (!window.confirm('将向此已保存通知目标发送一次真实请求，即使演练也可能触发电话/费用。是否继续？')) return;
    const epoch = state.epoch;
    const attempt = { revision: state.revision, request_id: window.crypto.randomUUID(), webhook_id: id, event_id: null };
    const record = state.endpointTests.get(id) || {}; record.attempt = attempt; record.blocked = true; state.endpointTests.set(id,record);
    state.webhookTesting = true; endpointState(); updateFormState();
    endpointResult(id,'正在发送测试，请勿重复操作。');
    try {
      const result = await api('/api/webhook/test',{ method: 'POST', body: { revision: attempt.revision, confirm: true, request_id: attempt.request_id, webhook_id: id } });
      if (epoch !== state.epoch) return;
      attempt.event_id = result.event_id || null;
      await refreshEndpoint(id,attempt);
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。','error'); return; }
      if (error.status === 409) { state.conflict = true; endpointResult(id,'配置已变化，请重新载入；勿重复测试。','warning'); }
      else { endpointResult(id,'测试结果未知：可能已送达，请先确认，勿重复测试。','warning'); await refreshEndpoint(id,attempt); }
    } finally { if (epoch === state.epoch) { state.webhookTesting = false; updateFormState(); endpointState(); } }
  }

  function renderDraftSymbols() {
    for (const market of markets) {
      const list = $(`#${market}-draft-symbols`);
      if (!list) continue;
      const fragment = document.createDocumentFragment();
      for (const symbol of symbols(market)) {
        const saved = state.baseline?.markets[market].symbols.includes(symbol);
        if (saved) continue;
        const item = textNode('span', '', 'symbol-chip');
        item.append(textNode('span', `${symbol} · 待添加`));
        const remove = textNode('button', '×', 'symbol-remove');
        remove.type = 'button';
        remove.dataset.removeSymbol = symbol;
        remove.setAttribute('aria-label', `从草稿移除 ${symbol}`);
        item.append(remove);
        fragment.append(item);
      }
      list.replaceChildren(fragment);
    }
  }

  function showConnectionEditor(selector, open) {
    const button = $(selector);
    document.getElementById(button.getAttribute('aria-controls')).hidden = !open;
    button.setAttribute('aria-expanded', String(open));
  }

  function showRuntimeEditor(open) {
    showConnectionEditor('#runtime-toggle', open);
  }

  function renderSavedRuntime() {
    const summary = $('#runtime-saved-summary');
    const saved = state.baseline;
    const text = saved ? `已保存：${saved.dry_run ? '安全演练' : '正式通知'} · 轮询 ${readableDuration(saved.poll_interval)}` : '保存状态未知';
    if (summary.textContent !== text) summary.textContent = text;
    summary.classList.toggle('warning', saved?.dry_run === false);
  }

  function updateView() {
    document.querySelectorAll('[data-tab]').forEach(button => button.setAttribute('aria-selected', String(state.tab === button.dataset.tab)));
    for (const tab of ['monitor', 'strategies', 'connections', 'extreme', 'equation']) $(`#${tab}-panel`).hidden = state.tab !== tab;
    document.querySelectorAll('[data-market-switch]').forEach(button => button.setAttribute('aria-pressed', String(state.market === button.dataset.marketSwitch)));
    $('#market-switch').hidden = state.tab === 'connections' || state.tab === 'extreme' || state.tab === 'equation' || (state.modern && state.tab === 'strategies');
    if ($('#named-webhooks')) $('#named-webhooks').hidden = !state.modern || state.tab !== 'connections';
    for (const market of markets) $(`#${market}-section`).hidden = state.modern || state.tab !== 'strategies' || state.market !== market;
    if ($('#templates-section')) $('#templates-section').hidden = !state.modern || state.tab !== 'strategies';
    for (const market of markets) $(`#${market}-watchlist`).hidden = state.market !== market;
    $('#runtime-control').hidden = state.tab !== 'connections';
    if (state.tab !== 'connections') {
      showRuntimeEditor(false);
      showConnectionEditor('#binance-catalog-toggle', false);
    }
    $('#credentials-section').hidden = state.modern || state.tab !== 'connections';
    $('#equity-source-badge').hidden = state.tab === 'connections' || state.tab === 'strategies' || state.tab === 'extreme' || state.tab === 'equation' || state.market !== 'alpaca' || !state.baseline;
    $('#market-source-hint').hidden = state.tab === 'connections' || state.tab === 'strategies' || state.tab === 'extreme' || state.tab === 'equation';
    $('#market-source-hint').textContent = state.market === 'binance' ? '数字货币：币安现货成交行情，与股票/ETF USDT 永续合约不同。' : equityStocks() ? '美股：币安股票公开流，USD 买卖报价中间价（非最新成交价）；非永续、非 bStocks 代币。无需券商凭据。' : equityFutures() ? '股票/ETF：币安 USDT 永续合约实际成交价，非美股现货；可能全天交易，与现货有价差。' : '美股：Alpaca 数据凭据用于警报；无凭据时公开参考可能延迟，不用于警报。';
    $('#stock-history-note').hidden = !equityStocks() || state.market !== 'alpaca' || state.tab === 'connections' || state.tab === 'strategies' || state.tab === 'extreme' || state.tab === 'equation';
    if ($('.save-bar')) $('.save-bar').hidden = state.tab === 'extreme' || state.tab === 'equation' || (!state.dirty && !hasIndependentDrafts(false) && !state.saving && !state.conflict);
    $('.page-heading h1').textContent = { monitor: '自选观察', strategies: state.modern ? '警报模板' : '警报策略', connections: '连接设置', extreme: '极端监控', equation: '方程式异动' }[state.tab] || '自选观察';
    $('.page-heading .muted').textContent = { monitor: '添加或移除观察即时保存；逐标的警报与通知目标独立保存。', strategies: '把常用条件存为模板，再应用到具体标的。', connections: '通知目标与运行方式集中管理，凭据只写入、不回显。', extreme: '币安数字货币与美股独立监控，静音不影响后台扫描。', equation: '独立事件源，只读展示；不发送通知，不修改已有监控。' }[state.tab];
    $('#settings-form').classList.toggle('extreme-view', state.tab === 'extreme');
    for (const selector of ['#settings-form', '#runtime-diagnostics', '#results-section', '#alert-history-section']) $(selector).hidden = state.tab === 'equation';
    syncEquationVisibility();
    renderWatchTable();
    if (state.tab === 'strategies') renderTemplates();
    if (state.tab === 'extreme') {
      renderExtremeView();
      if (stockDirectoryVisible()) refreshStockExtremeDirectory();
    } else {
      window.clearTimeout(stockRankExpiryTimer);
      syncSpotDirectoryVisibility();
      closeExtremeEditors();
    }
    if (state.tab === 'connections' && !state.binanceCatalogAttempted) refreshBinanceCatalog();
  }

  const binanceCatalogAPI = '/api/binance-stocks-catalog';

  const catalogWriteErrors = {
    400: '目录配置请求无效，请检查填写内容。',
    403: '无权修改目录配置，请重新登录后再试。',
    424: '未能验证币安美股目录；请检查 Key、读取权限和网络。原配置未变更。',
    429: '目录验证请求受限，请稍后重试。',
  };

  function resetBinanceCatalogEditor() {
    state.binanceCatalog = null;
    state.binanceCatalogRevision = '';
    state.binanceCatalogKnownMissing = false;
    state.binanceCatalogAwaitingClear = false;
    state.binanceCatalogEpoch = 0;
    state.binanceCatalogBusy = state.binanceCatalogSaving = state.binanceCatalogAttempted = false;
    if ($('#binance-catalog-key')) $('#binance-catalog-key').value = '';
  }

  function invalidateBinanceCatalog() {
    state.binanceCatalog = null;
    return ++state.binanceCatalogEpoch;
  }

  function confirmBinanceCatalog(data) {
    const previousRevision = state.binanceCatalogRevision;
    state.binanceCatalog = data;
    state.binanceCatalogRevision = data.revision;
    state.binanceCatalogKnownMissing = !data.configured;
    if (previousRevision === data.revision || (!previousRevision && data.configured)) return;
    state.binanceCatalogAwaitingClear = !data.configured;
    // The credential has an independent revision. A status or paginated list
    // started before confirming a change (or an initially missing key) must
    // not republish old quotes as current.
    markStockRankLastRead();
    if (!state.statusBusy && !document.hidden) {
      window.clearTimeout(state.statusTimer);
      state.statusTimer = window.setTimeout(refreshStatus, 0);
    }
  }

  function readBinanceCatalog(data, includePreview = false) {
    if (!data || typeof data.revision !== 'string' || !data.revision || typeof data.configured !== 'boolean' ||
        (data.configured && (!Number.isSafeInteger(data.symbol_count) || data.symbol_count < 1 || typeof data.checked_at !== 'string' || !Number.isFinite(Date.parse(data.checked_at))))) {
      throw new Error('目录配置状态无法确认，请重新读取。');
    }
    const mask = data.api_key_preview;
    const preview = includePreview && data.configured && typeof mask === 'string' && mask.length === 9 && /^[A-Za-z0-9]{4}⋯[A-Za-z0-9]{4}$/.test(mask) ? mask : '';
    return { revision: data.revision, configured: data.configured, symbol_count: data.symbol_count, checked_at: data.checked_at, api_key_preview: preview };
  }

  function renderBinanceCatalog() {
    const input = $('#binance-catalog-key');
    if (!input) return;
    const saved = state.binanceCatalog;
    const unavailable = !saved || state.binanceCatalogBusy || state.loggingOut || state.loading;
    input.disabled = unavailable;
    $('#binance-catalog-save').disabled = unavailable || !input.value;
    $('#binance-catalog-refresh').disabled = Boolean(state.binanceCatalogBusy || state.loggingOut);
    $('#binance-catalog-clear').hidden = !saved?.configured;
    $('#binance-catalog-clear').disabled = unavailable || !saved?.configured || Boolean(input.value);
    const badge = $('#binance-catalog-badge');
    badge.textContent = saved?.configured ? `已配置 · ${saved.symbol_count} 个标的` : saved ? '未配置' : '保存状态未知';
    badge.title = saved?.configured ? `上次验证：${displayTime(saved.checked_at)}` : '';
    const preview = $('#binance-catalog-key-preview');
    preview.textContent = saved?.api_key_preview || '';
    preview.parentElement.hidden = !preview.textContent;
    $('#binance-catalog-draft').hidden = !input.value;
    input.placeholder = saved?.configured ? '已保存；填写新 Key 则替换' : '填写币安 API Key';
  }

  async function refreshBinanceCatalog() {
    if (!state.authenticated || state.loggingOut || state.binanceCatalogBusy) return;
    const epoch = state.epoch, notice = $('#binance-catalog-message');
    // Serialize credential reads and writes; a status outage also fences a pending GET.
    const catalogEpoch = invalidateBinanceCatalog();
    state.binanceCatalogBusy = true;
    state.binanceCatalogAttempted = true;
    renderBinanceCatalog();
    renderExtremeSettings();
    message(notice, '正在读取保存状态…');
    try {
      const data = readBinanceCatalog(await api(binanceCatalogAPI), true);
      if (epoch !== state.epoch || state.loggingOut || catalogEpoch !== state.binanceCatalogEpoch) return;
      confirmBinanceCatalog(data);
      message(notice, data.configured ? `上次目录验证：${displayTime(data.checked_at)}。` : '尚未配置币安美股目录 Key。');
    } catch (error) {
      if (epoch !== state.epoch || state.loggingOut) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      if (catalogEpoch !== state.binanceCatalogEpoch) return;
      const text = error.status === 403 ? '无权读取目录配置，请重新登录后再试。'
        : error.status === 429 ? '目录读取请求受限，请稍后重试。'
        : error.status >= 500 ? '无法读取币安美股目录配置，请检查服务端状态后重试。'
        : '目录配置状态无法确认，请重新读取。';
      message(notice, text, 'error');
    } finally {
      if (epoch === state.epoch) {
        state.binanceCatalogBusy = false;
        if (catalogEpoch !== state.binanceCatalogEpoch) message(notice, '目录保存状态待重新读取。', 'warning');
        renderBinanceCatalog(); renderExtremeSettings();
      }
    }
  }

  async function saveBinanceCatalog(clear) {
    if (!state.authenticated || state.loggingOut || state.loading || state.binanceCatalogBusy || !state.binanceCatalog) return;
    const input = $('#binance-catalog-key'), notice = $('#binance-catalog-message');
    if (clear) {
      if (!state.binanceCatalog.configured || input.value || !window.confirm('清除已保存的币安美股目录 Key？')) return;
    } else if (!/^[A-Za-z0-9]{64}$/.test(input.value)) {
      message(notice, '请输入完整的 64 位币安 API Key，不要添加空格。', 'error');
      return;
    }
    const epoch = state.epoch;
    const previous = state.binanceCatalog;
    const body = { revision: previous.revision, ...(clear ? { clear: true } : { api_key: input.value }) };
    invalidateBinanceCatalog();
    state.binanceCatalogBusy = true;
    state.binanceCatalogSaving = true;
    updateFormState();
    message(notice, clear ? '正在清除…' : '正在向币安验证股票目录…');
    let accepted = false;
    try {
      const result = await api(binanceCatalogAPI, { method: 'POST', body });
      if (epoch !== state.epoch) return;
      accepted = true;
      input.value = '';
      const written = readBinanceCatalog(result);
      const verified = readBinanceCatalog(await api(binanceCatalogAPI), true);
      if (epoch !== state.epoch) return;
      if (verified.revision === body.revision || written.revision !== verified.revision || verified.configured !== !clear ||
          written.configured !== verified.configured || written.symbol_count !== verified.symbol_count || written.checked_at !== verified.checked_at) {
        throw new Error('保存后的目录配置与读回状态不一致。');
      }
      confirmBinanceCatalog(verified);
      message(notice, clear ? '已清除目录 Key。' : `验证并保存成功：币安目录包含 ${verified.symbol_count} 个标的。`, 'success');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      if (accepted || !Object.hasOwn(catalogWriteErrors, error.status)) {
        input.value = '';
        message(notice, '结果未确认，请先读取保存状态，再决定是否重新操作。', 'warning');
      } else {
        // These responses reject the write before changing the saved credential.
        state.binanceCatalog = previous;
        message(notice, catalogWriteErrors[error.status], 'error');
      }
    } finally {
      if (epoch === state.epoch) { state.binanceCatalogBusy = false; state.binanceCatalogSaving = false; updateFormState(); }
    }
  }

  // Separately collected, display-only events. No settings or notification writes.
  const equationChannels = { all: '全部', pricechange: '短时价格异动', major: '数字货币重大行情', tfmoves: '美股重大行情' };
  const equationLabel = (labels, key, fallback) => typeof key === 'string' && Object.hasOwn(labels, key) ? labels[key] : fallback;
  const equationPercentFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2, useGrouping: false });
  const equation = {
    channel: 'all', generation: 0, active: false, timer: null, controller: null,
    busy: false, current: false, error: false, doc: null, shownChannel: 'all', shownIndex: 0,
    index: 0, pages: [{ before: '', doc: null }]
  };
  const equationVisible = () => state.authenticated && !state.loggingOut && state.tab === 'equation' && !document.hidden;

  function invalidateEquation() {
    equation.generation += 1;
    window.clearTimeout(equation.timer);
    equation.timer = null;
    equation.controller?.abort();
    equation.controller = null;
    equation.busy = false;
    equation.current = false;
    equation.active = false;
    renderEquation();
  }

  function resetEquation() {
    invalidateEquation();
    equation.channel = 'all'; equation.doc = null; equation.error = false;
    equation.shownChannel = 'all'; equation.shownIndex = equation.index = 0;
    equation.pages = [{ before: '', doc: null }];
  }

  function syncEquationVisibility() {
    if (!equationVisible()) {
      if (equation.active || equation.busy || equation.current) invalidateEquation();
      return;
    }
    if (!equation.active) {
      equation.active = true;
      // Cached older pages are a fixed browsing snapshot, not a moving live page.
      if (equation.index > 0 && equation.pages[equation.index]?.doc) {
        equation.current = true;
        renderEquation();
      } else loadEquation();
    }
  }

  function mountEquation() {
    $('#equation-filter').addEventListener('click', event => {
      const button = event.target.closest('[data-equation-channel]');
      if (!button || !equationVisible() || button.dataset.equationChannel === equation.channel) return;
      invalidateEquation();
      equation.channel = button.dataset.equationChannel;
      equation.index = 0; equation.pages = [{ before: '', doc: null }];
      equation.error = false; equation.active = true;
      loadEquation();
    });
    $('#equation-retry').addEventListener('click', () => loadEquation());
    $('#equation-prev').addEventListener('click', () => equationPage(equation.index - 1));
    $('#equation-next').addEventListener('click', () => {
      if (!equation.current || !equation.doc?.has_more) return;
      const next = equation.doc.next_cursor;
      if (!next || equation.pages.slice(0, equation.index + 1).some(page => page.before === next)) return;
      equation.pages[equation.index + 1] = { before: next, doc: equation.pages[equation.index + 1]?.before === next ? equation.pages[equation.index + 1].doc : null };
      equationPage(equation.index + 1);
    });
    renderEquation();
  }

  function equationPage(index) {
    if (!equationVisible() || equation.busy || index < 0 || !equation.pages[index]) return;
    invalidateEquation();
    equation.index = index; equation.active = true; equation.error = false;
    const cached = equation.pages[index].doc;
    if (cached) {
      equation.doc = cached; equation.current = true;
      equation.shownIndex = index; equation.shownChannel = equation.channel;
      renderEquation(); scheduleEquation();
    } else loadEquation();
  }

  function scheduleEquation() {
    window.clearTimeout(equation.timer);
    if (equationVisible() && equation.index === 0) equation.timer = window.setTimeout(loadEquation, 5000);
  }

  function validEquationSnapshot(doc) {
    return doc && doc.source === 'equationnews' && doc.display_only === true && doc.notifications_enabled === false &&
      doc.status && ['starting', 'ok', 'degraded', 'unavailable'].includes(doc.status.state) && Array.isArray(doc.status.channels) &&
      Array.isArray(doc.items) && doc.items.length <= 50 && doc.items.every(item => item && Number.isSafeInteger(item.no) && item.no > 0 &&
        Object.hasOwn(equationChannels, item.channel) && item.channel !== 'all' && typeof item.text === 'string' &&
        (item.data == null || typeof item.data === 'object' && !Array.isArray(item.data))) &&
      typeof doc.has_more === 'boolean' && typeof doc.next_cursor === 'string' && doc.next_cursor.length <= 512 &&
      (!doc.has_more || /^[\x21-\x7e]+$/.test(doc.next_cursor));
  }

  async function loadEquation() {
    if (!equationVisible() || equation.busy) return;
    window.clearTimeout(equation.timer);
    const generation = ++equation.generation, epoch = state.epoch, channel = equation.channel, index = equation.index;
    const controller = new AbortController();
    equation.controller = controller; equation.busy = true; equation.current = false; equation.error = false; equation.active = true;
    renderEquation();
    const params = new URLSearchParams({ channel, limit: '20' });
    const before = equation.pages[index].before;
    if (before) params.set('before', before);
    const eligible = () => generation === equation.generation && epoch === state.epoch && equationVisible();
    try {
      const doc = await api(`/api/equation-events?${params}`, { controller });
      if (!eligible()) return;
      if (!validEquationSnapshot(doc)) throw new Error('invalid equation snapshot');
      if (channel !== 'all' && doc.items.some(item => ![item.channel, ...(Array.isArray(item.channels) ? item.channels : [])].includes(channel))) throw new Error('invalid equation scope');
      if (doc.has_more && equation.pages.slice(0, index + 1).some(page => page.before === doc.next_cursor)) throw new Error('repeated equation cursor');
      equation.doc = doc; equation.shownChannel = channel; equation.shownIndex = index;
      equation.pages[index].doc = doc;
      // Newest-page refresh establishes a new page boundary; older cached pages cannot be mixed in.
      if (index === 0) equation.pages.length = 1;
      equation.current = true;
    } catch (error) {
      if (!eligible()) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      equation.error = true;
    } finally {
      if (eligible()) {
        equation.busy = false; equation.controller = null;
        renderEquation(); scheduleEquation();
      }
    }
  }

  function equationTimeLine(label, value) {
    const line = textNode('p', `${label}：`, 'field-hint');
    const time = sourceTime(value);
    if (time.tagName === 'TIME') {
      // Preserve exact source fractional seconds while wrapping on semantic groups.
      const [date, clock, zone] = time.textContent.split(' ');
      const [clockText, fraction = ''] = clock.split('.');
      time.replaceChildren(textNode('span', date, 'equation-time-part'), ' ', textNode('span', clockText, 'equation-time-part'));
      if (fraction) time.append(document.createElement('wbr'), textNode('span', `.${fraction}`, 'equation-time-part'));
      time.append(' ', textNode('span', zone, 'equation-time-part'));
    }
    line.append(time);
    return line;
  }

  function equationStoryURL(item) {
    if (typeof item.url !== 'string' || item.url !== `https://eqn.news/monitor/${item.no}`) return null;
    // Exact story path excludes credentials, redirects, ports, query and fragments.
    return item.url;
  }

  function equationCard(item) {
    const card = textNode('article', '', 'equation-event');
    card.dataset.eventNo = String(item.no);
    const data = item.data;
    const heading = textNode('h3', typeof data?.symbol === 'string' && data.symbol ? data.symbol : `事件 #${item.no}`);
    const meta = textNode('div', '', 'equation-meta');
    const market = equationLabel({ perp: '合约', spot: '现货', stock: '美股现货', stocks: '美股现货' }, data?.market, '市场未知');
    const exchange = equationLabel({ binance: '币安', nasdaq: '纳斯达克', nyse: '纽交所' }, data?.exchange, typeof data?.exchange === 'string' && data.exchange ? data.exchange : '交易所未知');
    const channels = [...new Set([item.channel, ...(Array.isArray(item.channels) ? item.channels : [])])].map(key => equationLabel(equationChannels, key, '')).filter(Boolean);
    for (const value of [channels.join(' / '), `${exchange} · ${market}`, item.source || '来源未标识', item.historical ? '历史基线' : '']) {
      if (value) meta.append(textNode('span', value, 'badge'));
    }
    card.append(heading, meta);
    if (data) {
      const metrics = textNode('div', '', 'equation-metrics');
      const number = value => typeof value === 'number' && Number.isFinite(value);
      if (number(data.price) && data.price > 0) metrics.append(textNode('p', `事件价格：${data.price}`));
      if (number(data.reference_price) && data.reference_price > 0) metrics.append(textNode('p', `${data.rule === 'day' ? '昨收参考价' : '参考价格'}：${data.reference_price}`));
      let basis = data.rule === 'day' ? '较昨收' : number(data.window) && data.window > 0 ? `窗口 ${readableDuration(`${data.window}s`)}` : '基准未知';
      if (number(data.pct)) {
        const percent = textNode('p', `${basis}：${data.pct > 0 ? '+' : ''}${equationPercentFormat.format(data.pct)}%`, data.pct > 0 ? 'positive' : data.pct < 0 ? 'negative' : '');
        // Round presentation only; keep the exact source value available on hover.
        percent.title = `来源原始涨跌幅：${data.pct}%`;
        metrics.append(percent);
      } else metrics.append(textNode('p', `${basis} · 涨跌幅未知`, 'field-hint'));
      metrics.append(textNode('p', `时段：${equationLabel({ reg: '盘中', regular: '盘中', pre: '盘前', post: '盘后', overnight: '隔夜', PRE: '盘前', O: '盘中', POST: '盘后', ON: '隔夜' }, data.session, '未知')}`, 'field-hint'));
      card.append(metrics);
    }
    if (!data || item.detail_state !== 'ready') card.append(textNode('p', `原文可读 · 结构化信息${item.detail_state === 'pending' ? '待补充' : '暂不可用'}`, 'field-hint'));
    card.append(textNode('p', item.text || '暂无原文', 'equation-text'));
    card.append(equationTimeLine('发布时间', item.published_at), equationTimeLine('接收时间', item.received_at));
    const url = equationStoryURL(item);
    if (url) {
      const link = textNode('a', '查看来源原文 ↗');
      link.href = url; link.target = '_blank'; link.rel = 'noopener noreferrer';
      card.append(link);
    }
    return card;
  }

  function renderEquation() {
    if (!$('#equation-panel')) return;
    document.querySelectorAll('[data-equation-channel]').forEach(button => {
      button.textContent = equationLabel(equationChannels, button.dataset.equationChannel, '频道未知');
      button.setAttribute('aria-pressed', String(button.dataset.equationChannel === equation.channel));
    });
    const doc = equation.doc;
    const current = equation.current;
    const retained = doc ? '保留上次读取（非当前状态）' : '尚无成功读取的数据';
    message($('#equation-message'), equation.error ? `读取失败，${retained}。可重试；页面重试仅读取本地事件，不触发上游采集。` : equation.busy ? `正在读取…${doc ? ` ${retained}。` : ''}` : !current && doc ? `${retained}。` : '', equation.error || !current && doc ? 'warning' : '');
    const health = $('#equation-health'); health.replaceChildren();
    if (doc) {
      const status = doc.status;
      health.append(textNode('p', `${current ? equation.shownIndex > 0 ? '分页快照 · 非当前采集状态' : '已读取' : '上次读取 · 非当前'} · 来源：方程式新闻 · ${({ starting: '采集启动中', ok: '采集正常', degraded: '采集降级', unavailable: '采集不可用' })[status.state]}`));
      health.append(equationTimeLine('上次成功采集', status.last_success), equationTimeLine('退避至', status.retry_at));
      const channels = textNode('div', '', 'equation-channel-health');
      for (const key of ['pricechange', 'major', 'tfmoves']) {
        const source = status.channels.find(row => row?.key === key);
        const line = textNode('div', '', 'equation-channel-status');
        line.append(textNode('strong', equationChannels[key]));
        line.append(textNode('span', source ? source.gap_pending === true ? '补漏中 · 历史可能不完整' : source.gap_pending === false ? '无待补漏记录（不保证无缺失）' : '补漏状态未知' : '状态未知', 'field-hint'));
        if (source) {
          line.append(equationTimeLine('频道上次成功', source.last_success), equationTimeLine('最近事件发布', source.last_event));
          if (source.error) line.append(textNode('p', '采集暂遇异常，等待后台重试', 'notice warning'));
        }
        channels.append(line);
      }
      health.append(channels);
    } else health.append(textNode('p', '来源：方程式新闻 · 采集状态未知', 'field-hint'));
    const list = $('#equation-list'); list.replaceChildren();
    if (doc) for (const item of doc.items) list.append(equationCard(item));
    $('#equation-empty').hidden = !doc || doc.items.length !== 0;
    $('#equation-empty').textContent = current ? '当前筛选暂无已收录事件。未收到事件不代表市场没有异动。' : '上次读取为空；当前结果尚未确认。';
    $('#equation-page').textContent = doc ? `${!current ? '上次读取 · ' : ''}${equationChannels[equation.shownChannel]} · 第 ${equation.shownIndex + 1} 页${equation.index > 0 ? ' · 历史分页暂停自动刷新' : ''}` : '尚未读取分页';
    $('#equation-retry').disabled = equation.busy;
    $('#equation-retry').textContent = equation.busy ? '正在读取…' : equation.error ? '重试读取' : '刷新事件';
    $('#equation-prev').disabled = equation.busy || equation.index === 0;
    $('#equation-next').disabled = equation.busy || !current || !doc?.has_more;
    $('#equation-list').setAttribute('aria-busy', String(equation.busy));
  }

  function message(element, text, kind = '') {
    element.textContent = text;
    element.className = `notice ${kind}`.trim();
    element.hidden = !text;
  }

  async function api(path, { method = 'GET', body, controller = new AbortController() } = {}) {
    const headers = { Accept: 'application/json' };
    if (method === 'GET' && path === '/api/status') headers['X-Market-Watch-View'] = 'panel';
    if (method !== 'GET') {
      headers['Content-Type'] = 'application/json';
      if (state.csrf) headers['X-CSRF-Token'] = state.csrf;
    }
    const timeout = window.setTimeout(() => controller.abort(), 15000);
    try {
      const response = await fetch(path, {
        method, headers, credentials: 'same-origin', cache: 'no-store',
        signal: controller.signal, ...(body === undefined ? {} : { body: JSON.stringify(body) })
      });
      let data;
      try { data = await response.json(); } catch { data = {}; }
      if (!response.ok) {
        const error = new Error(typeof data.error === 'string' ? data.error : `请求失败（${response.status}），请稍后重试。`);
        error.status = response.status;
        throw error;
      }
      return data;
    } catch (error) {
      if (error.status) throw error;
      throw new Error(error.name === 'AbortError' ? '请求超时，请检查网络后重试。' : '无法连接服务器，请检查网络后重试。');
    } finally { window.clearTimeout(timeout); }
  }

  function showLogin(text = '', kind = '') {
    resetEquation();
    invalidateDiagnostics();
    state.csrf = '';
    state.authenticated = false;
    state.epoch += 1;
    window.clearTimeout(state.statusTimer);
    window.clearTimeout(stockRankExpiryTimer);
    state.statusBusy = false;
    state.webhookStatus = null;
    state.webhookStatusBusy = false;
    state.webhookStatusError = '';
    state.webhookTesting = false;
    state.webhookAttempt = null;
    state.webhookNotice = '';
    state.loading = false;
    state.saving = false;
    state.watchSaving = false;
    state.baseline = null;
    state.modern = false; state.alertEditor = null; state.alertDrafts.clear(); state.symbolAppliedTemplate.clear(); state.templateDrafts = []; state.templateEditor = null; state.templateDirty = false; state.endpointDirty = false; state.endpointTests.clear(); state.historyFilter = 'all'; state.recentEvents = [];
    state.extremeMarket = state.extremeCrypto = 'binance'; state.extremeWindow = {}; state.extremeStatus = state.stockExtremeStatus = null;
    state.stockRankNeedsRefresh = true;
    state.stockWatchDisplay = null;
    state.stockWatchDisplayCurrent = false;
    state.extremeEdits = {}; state.extremeNotices = {}; state.extremeSaving = null;
    resetStockDirectory();
    resetSpotDirectory();
    resetBinanceCatalogEditor();
    state.templateEdits.clear(); state.templateEditorInitial = '';
    state.revision = '';
    state.dirty = false;
    state.conflict = false;
    $('#app-view').hidden = true;
    $('#runtime-control').hidden = true;
    renderSavedRuntime();
    $('#runtime-toggle').inert = false;
    $('#runtime-toggle').setAttribute('aria-expanded', 'false');
    $('#login-view').hidden = false;
    $('#configuration-slot').replaceChildren();
    $('#password').value = '';
    $('#login-fields').disabled = false;
    $('#login-button').textContent = '登录';
    message($('#login-message'), text, kind);
  }

  async function loadAuthenticated(csrf) {
    resetEquation();
    invalidateDiagnostics();
    if (typeof csrf !== 'string' || !csrf) throw new Error('服务器未返回安全令牌，请重新登录。');
    state.csrf = csrf;
    state.authenticated = true;
    state.epoch += 1;
    window.clearTimeout(state.statusTimer);
    state.statusBusy = false;
    state.stockRankNeedsRefresh = true;
    state.stockWatchDisplay = null;
    state.stockWatchDisplayCurrent = false;
    resetStockDirectory();
    resetSpotDirectory();
    resetBinanceCatalogEditor();
    $('#password').value = '';
    $('#login-view').hidden = true;
    $('#app-view').hidden = false;
    $('#connection-badge').textContent = '已登录';
    $('#retry-settings').hidden = true;
    message($('#page-message'), '');
    mountConfiguration();
    await reloadSettings(false);
    if (state.authenticated) await refreshStatus();
  }

  async function restoreSession() {
    $('#login-fields').disabled = true;
    $('#session-retry').hidden = true;
    message($('#login-message'), '正在检查登录状态…');
    try {
      const data = await api('/api/session');
      await loadAuthenticated(data.csrf);
    } catch (error) {
      showLogin(error.status === 401 ? '' : error.message, error.status === 401 ? '' : 'error');
      $('#session-retry').hidden = error.status === 401;
    }
  }

  $('#login-form').addEventListener('submit', async event => {
    event.preventDefault();
    if (!$('#login-form').reportValidity()) return;
    $('#login-fields').disabled = true;
    $('#login-button').textContent = '正在登录…';
    message($('#login-message'), '');
    try {
      const data = await api('/api/login', { method: 'POST', body: { username: $('#username').value.trim(), password: $('#password').value } });
      $('#password').value = '';
      await loadAuthenticated(data.csrf);
    } catch (error) {
      $('#password').value = '';
      showLogin(error.message, 'error');
      $('#password').focus();
    } finally { $('#login-fields').disabled = false; }
  });

  $('#logout-button').addEventListener('click', async () => {
    if (state.saving || state.watchSaving || state.extremeSaving || state.binanceCatalogSaving || state.loggingOut) return;
    if ((state.dirty || hasIndependentDrafts()) && !window.confirm('退出登录将放弃所有未保存的更改，包括新填写的凭据。继续退出吗？')) return;
    state.loggingOut = true;
    invalidateEquation();
    invalidateSpotDirectory();
    window.clearTimeout(state.statusTimer);
    updateFormState();
    const epoch = state.epoch;
    try {
      await api('/api/logout', { method: 'POST', body: {} });
      let invalidated = false;
      try { await api('/api/session'); } catch (error) {
        if (error.status === 401) invalidated = true;
        else throw error;
      }
      if (epoch !== state.epoch) return;
      if (!invalidated) throw new Error('服务器仍返回有效会话，未能确认退出。');
      showLogin('已退出登录。');
      $('#username').focus();
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) showLogin('登录已过期，请重新登录。');
      else message($('#page-message'), `${error.message} 尚未确认退出，请重试。`, 'error');
    } finally {
      state.loggingOut = false;
      $('#logout-button').disabled = false;
      if (state.authenticated) { updateFormState(); refreshStatus(); syncEquationVisibility(); }
    }
  });
  window.addEventListener('beforeunload', event => {
    if (!state.dirty && !hasIndependentDrafts() && !state.saving && !state.watchSaving && !state.extremeSaving && !state.binanceCatalogSaving) return;
    event.preventDefault();
    event.returnValue = '';
  });
  document.addEventListener('visibilitychange', () => {
    invalidateEquation();
    syncEquationVisibility();
    invalidateDiagnostics();
    window.clearTimeout(state.statusTimer);
    markStockRankLastRead();
    if (document.hidden) invalidateSpotDirectory();
    else if (state.authenticated) refreshStatus();
  });
  window.addEventListener('pagehide', () => {
    invalidateEquation();
    invalidateDiagnostics();
    window.clearTimeout(state.statusTimer);
    markStockRankLastRead();
    invalidateSpotDirectory();
    $('#password').value = '';
    if ($('#binance-catalog-key')) $('#binance-catalog-key').value = '';
  });
  window.addEventListener('pageshow', event => {
    if (event.persisted) restoreSession();
  });
  $('#retry-settings').addEventListener('click', () => reloadSettings(false));
  $('#runtime-toggle').addEventListener('click', () => {
    if (state.tab !== 'connections' || !$('#runtime-section')) return;
    const open = $('#runtime-section').hidden;
    showRuntimeEditor(open);
    if (open) $('#dry-run').focus();
  });
  $('#session-retry').addEventListener('click', restoreSession);
  restoreSession();
})();
