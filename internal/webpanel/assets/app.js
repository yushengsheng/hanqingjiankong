'use strict';
// GENERATED: edit frontend/*.js in the fixed scripts/build_frontend.py source list.
// See frontend/README.md; regenerate with python3 scripts/build_frontend.py.
(() => {
  const $ = selector => /^#[a-z][\w-]*$/i.test(selector)
    ? document.getElementById(selector.slice(1)) : document.querySelector(selector);
  const state = {
    csrf: '', authenticated: false, epoch: 0, baseline: null, alertEditor: null, alertDrafts: new Map(), templateEditor: null, endpointDirty: false, endpointTests: new Map(),
    get revision() { return this.baseline?.revision ?? ''; },
    pending: '', externalLinks: null,
    get savingRuntime() { return this.pending === 'runtime'; },
    get sectionBusy() { return Boolean(this.pending && !this.savingRuntime); },
    dirty: false, loading: false, conflict: false, strategySerial: 0,
    webhookTesting: false,
    statusTimer: null, statusBusy: false, loggingOut: false, tab: 'monitor', market: 'binance', lastStatus: null, statusGeneration: 0, statusCurrent: false, statusOffline: false, sort: '', sortDirection: 1,
    historyFilter: 'all', recentEvents: [], templateEdits: new Map(), templateEditorInitial: '',
  };
  const markets = ['binance', 'alpaca'];
  const marketLabels = { binance: '数字货币', alpaca: '美股', binance_futures: '币安合约' };
  const equityFutures = () => state.baseline?.equity_source === 'binance_futures';
  const equityStocks = () => state.baseline?.equity_source === 'binance_stocks';

  const alertMutationBlocked = () => !state.baseline || state.pending || state.loading || state.loggingOut || state.conflict || state.webhookTesting;

  function mountSettingsForm() {
    $('#settings-form').addEventListener('submit', saveSettings);
    $('#settings-form').addEventListener('input', event => {
      if (event.target.id === 'watch-search') return;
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
    $('#reload-button').addEventListener('click', () => reloadSettings());
    $('#conflict-reload').addEventListener('click', () => reloadSettings());
  }

  function basePayload() {
    return {
      poll_interval: canonicalDuration($('#poll-interval').value) ?? $('#poll-interval').value,
      dry_run: $('#dry-run').checked,
      default_webhook_id: $('#default-channel').value,
      markets: Object.fromEntries(markets.map(market => [market, { symbols: symbols(market) }]))
    };
  }

  function hasIndependentDrafts() {
    if ([...state.templateEdits.values()].some(edit => edit.dirty) || ($('#template-dialog') && !$('#template-dialog').hidden && templateEditorFingerprint() !== state.templateEditorInitial)) return true;
    if (!state.baseline) return false;
    if (state.endpointDirty || telegramDirty()) return true;
    for (const [key, strategies] of state.alertDrafts) {
      const saved = state.baseline.alerts.find(alert => alertKey(alert.market, alert.symbol) === key)?.strategies || [];
      if (!sameConditions(strategies, saved)) return true;
    }
    if (state.alertEditor) {
      if ($('#save-as-template').checked || !$('#inline-channel').hidden) return true;
      const { market, symbol, example } = state.alertEditor;
      const strategies = readConditions('alert');
      if (example && example === JSON.stringify(strategies)) return false;
      const saved = alertGroup({ market, symbol }).strategies;
      if (!sameConditions(strategies, saved)) return true;
    }
    return false;
  }

  function hasUnsavedChanges() {
    return state.dirty || hasIndependentDrafts() || linkDraftDirty();
  }

  function updateFormState() {
    if (!$('#settings-form')) return;
    const baseline = state.baseline;
    const payload = basePayload();
    const baselinePayload = baseline ? { poll_interval: baseline.poll_interval, dry_run: baseline.dry_run, default_webhook_id: baseline.default_webhook_id, markets: baseline.markets } : null;
    state.dirty = Boolean(baseline && JSON.stringify(payload) !== JSON.stringify(baselinePayload));
    $('#save-button').disabled = !baseline || !state.dirty || state.pending || state.loggingOut || state.loading || state.conflict;
    $('#save-button').textContent = state.savingRuntime ? '正在保存…' : '保存配置';
    $('#save-button').hidden = !state.dirty && !state.savingRuntime;
    $('#settings-fields').disabled = !baseline || state.pending || state.loggingOut || state.loading;
    $('#reload-button').disabled = state.pending || state.loggingOut || state.loading;
    $('#link-fields').disabled = !state.externalLinks || $('#settings-fields').disabled;
    endpointState();
    const drafts = hasIndependentDrafts();
    $('#reload-button').textContent = state.dirty || drafts ? '放弃更改' : '重新载入';
    $('#conflict-reload').disabled = state.pending || state.loggingOut || state.loading;
    $('#conflict-reload').hidden = !state.conflict;
    $('#logout-button').disabled = state.pending || state.loggingOut;
    $('#dirty-label').textContent = state.savingRuntime ? '正在保存，请稍候' : state.conflict ? '配置需要重新载入' : state.dirty ? '有未保存的更改' : baseline ? '配置已同步' : '配置尚未载入';
    $('#mode-warning').hidden = !baseline || $('#dry-run').checked;
    $('.save-bar').hidden = (!state.dirty && !drafts && !state.savingRuntime && !state.conflict);
    for (const market of markets) {
      $(`#${market}-symbol-count`).textContent = String(payload.markets[market].symbols.length);
      $(`#${market}-add-button`).disabled = state.pending || state.loading || state.conflict || state.webhookTesting;
    }
    renderDraftSymbols(payload.markets);
    renderWatchTable();
    updateTelegramState();
    renderSavedRuntime();
    if (state.tab === 'alerts') renderAlertCenter();
    $('#template-fields').disabled = $('#confirm-template-btn').disabled = alertMutationBlocked();
    $('#save-symbol-alerts').disabled = alertMutationBlocked() || !$('#inline-channel').hidden;
    if (!state.dirty && !state.conflict && drafts) $('#dirty-label').textContent = '有独立草稿，请在对应编辑器保存';
    $('#add-template-button').disabled = state.pending || state.loading || state.loggingOut || state.conflict;
  }

  function applySettings(data) {
    const settings = safeSettings(data);
    // Cached evaluations belong to the previous saved rules, even if their windows match.
    acceptSettings(settings, state.revision && state.revision !== settings.revision);
    applyTelegram(settings.telegram);
    applyExternalLinks(data.external_links);
    state.alertDrafts.clear();
    state.alertEditor = null;
    $('#alert-dialog').hidden = true;
    $('#strategies-panel').hidden = true;
    $('#inline-channel-fields').replaceChildren();
    syncDrawers();
    if ($('#template-dialog')) $('#template-dialog').hidden = true;
    $('#app-view .topbar').inert = false;
    $('.status-tools').inert = false;
    $('#settings-form').inert = false;
    $('.section-nav').inert = false;
    $('#market-switch').inert = false;
    state.templateEdits.clear(); state.templateEditor = null; state.templateEditorInitial = '';
    renderEndpoints();
    renderTemplates();
    fillChannelOptions($('#default-channel'), settings.default_webhook_id, '自动选择唯一可用渠道');
    marketLabels.alpaca = equityStocks() ? '币安美股（股票）' : '币安美股永续';
    $('[data-market-switch="alpaca"]').textContent = marketLabels.alpaca;
    $('#equity-source-badge').textContent = equityStocks() ? '币安 · 股票 · USD' : '币安 · USDT 股票/ETF永续';
    $('#alpaca-add-symbol').placeholder = equityFutures() ? 'QQQ / AAPL；QQQUSDT 同义' : '完整代码，如 QQQ、AAPL';
    const stockHint = equityStocks() ? '股票代码如 QQQ、AAPL；支持显式 QQQ/USDT 输入为 QQQ，不自动剥除普通代码的 USDT 后缀。保留点与短横线，大小写及全角同义；逗号、分号、空白或换行分隔，重复合并。' : 'QQQ、qqq、QQQUSDT、QQQ/USDT、QQQ USDT、QQQ-USDT 及全角同义，保存为 QQQ。仅观察币安实际支持的股票/ETF USDT 永续合约，不是美股现货。';
    $('#alpaca-symbols-hint').textContent = stockHint;
    $('#alpaca-watchlist .quick-add .field-hint').textContent = stockHint;
    $('#alpaca-watchlist .batch-tools .field-hint').textContent = stockHint;
    updateView();
    state.conflict = false;
    fillRuntimeSettings(settings);
    updateFormState();
  }

  function fillRuntimeSettings(settings) {
    const interval = $('#poll-interval');
    interval.value = settings.poll_interval;
    interval.parentElement.querySelector('.duration-editor')?.remove();
    enhanceDuration(interval, 'poll_interval');
    $('#dry-run').checked = settings.dry_run;
    for (const market of markets) $(`#${market}-symbols`).value = settings.markets[market].symbols.join('\n');
  }

  function renderSavedRuntime() {
    const summary = $('#runtime-saved-summary');
    const saved = state.baseline;
    const text = saved ? `已保存：${saved.dry_run ? '安全演练' : '正式通知'} · 轮询 ${readableDuration(saved.poll_interval)}` : '保存状态未知';
    if (summary.textContent !== text) summary.textContent = text;
    summary.classList.toggle('warning', saved?.dry_run === false);
  }

  function rejectInput(input, text) {
    if (input) {
      if (input.closest('.watchlist-panel')) {
        state.tab = 'monitor';
        state.market = input.id.startsWith('alpaca-') ? 'alpaca' : 'binance';
        board.scope = 'watch';
        showWatchTools(true);
      }
      else state.tab = input.closest('#runtime-section') ? 'runtime' : 'connections';
      updateView();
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
    for (const market of markets) {
      if (symbols(market).length > 100) return rejectInput($(`#${market}-symbols`), `${marketLabels[market]}关注列表最多 100 个标的。`);
      for (const symbol of symbols(market)) {
        if (!/^[A-Z0-9][A-Z0-9.-]{0,31}$/.test(symbol)) return rejectInput($(`#${market}-symbols`), `${marketLabels[market]}标的规范化后须为 1–32 位英文或数字，可含点和短横线；请检查非法字符。`);
      }
    }
    return true;
  }

  async function reloadSettings(ask = true) {
    if (state.pending || state.loggingOut || state.loading) return;
    if (ask && hasUnsavedChanges() && !window.confirm('重新载入会放弃所有未保存更改，包括新填写的凭据。继续吗？')) return;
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
  }

  async function saveSettings(event) {
    event.preventDefault();
    if (!state.baseline || !state.dirty || state.pending || state.loading || state.loggingOut || state.conflict) return;
    for (const input of document.querySelectorAll('#settings-form input, #settings-form textarea, #settings-form select')) { input.setCustomValidity(''); input.removeAttribute('aria-invalid'); }
    if (!validateForm()) return;
    const payload = basePayload();
    const telegram = state.baseline.telegram;
    const reminder = telegram?.enabled && telegram.sync_all ? '正式警报也会同步到 Telegram。' : '';
    if (!payload.dry_run && !window.confirm('即将保存正式通知配置。达到阈值时可能发送 Webhook 并触发电话。' + reminder + '修改规则也可能立即重新触发。确认继续？')) return;
    return saveVerified({
      path: '/api/settings', payload, changes: payload, scope: 'runtime', notice: $('#save-message'),
      progress: '正在保存并核对服务器配置…',
      saved(result) {
        fillRuntimeSettings(state.baseline);
        message($('#page-message'), '运行设置保存成功 · 已读回核对。', 'success');
        return typeof result.message === 'string' ? result.message : '配置已保存。';
      },
      failure(error, accepted) {
        if (error.status === 409) return `${error.message} 本地更改仍保留；请重新载入最新配置，避免覆盖他人修改。`;
        if (!state.conflict) return error.message;
        const outcome = accepted ? '服务器已接受保存，但未能核对最新配置。' : '尚不能确认服务器是否已保存。';
        return `${error.message} ${outcome}请重新载入确认，暂不重复提交。`;
      }
    });
  }
  const symbols = market => {
    const raw = $(`#${market}-symbols`).value;
    const saved = state.baseline?.markets[market].symbols;
    return saved && raw === saved.join('\n') ? [...saved] : [...new Set(symbolTokens(raw, market))];
  };
  const narrowASCII = value => String(value).replace(/[！-～]/g, character => String.fromCharCode(character.charCodeAt(0) - 0xfee0)).replace(/\u3000/g, ' ');
  function canonicalSymbol(value, market, futures = equityFutures(), stocks = equityStocks()) {
    const text = narrowASCII(value).replace(/[a-z]/g, character => character.toUpperCase()).replace(/\s/gu, '');
    // A saved ticker can also be a valid alias for another instrument.
    if (state.baseline?.markets[market].symbols.includes(text)) return text;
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
      const times = ['1m', '5m', '15m', '1h', '4h'];
      for (const value of times) {
        const button = textNode('button', value, 'preset-button'); button.type = 'button'; button.dataset.windowPreset = value;
        button.addEventListener('click', () => {
          raw.value = value;
          container.hidden = Boolean(raw.closest('.modal-panel'));
          sync();
          updateFormState();
          const card = raw.closest('.strategy-card');
          if (card) syncConditionSummary(card);
        });
        presets.append(button);
      }
      const custom = textNode('button', '自定义', 'preset-button');
      custom.type = 'button';
      custom.dataset.customWindow = '';
      custom.addEventListener('click', () => {
        container.hidden = false;
        custom.setAttribute('aria-pressed', 'true');
        for (const el of presets.querySelectorAll('[data-window-preset]')) el.setAttribute('aria-pressed', 'false');
        (amount.hidden ? raw : amount).focus();
      });
      presets.append(custom);
      container.before(presets);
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
  // Keep wire fields, input conversion and readback comparisons in step.
  const strategySchema = {
    id: 'text', window: 'duration', direction: 'text', threshold_percent: 'number',
    cooldown: 'duration', reset_ratio: 'number', anchor_tolerance: 'duration', max_price_age: 'duration'
  };
  const strategyFields = Object.keys(strategySchema);
  const conditionFields = strategyFields.filter(name => name !== 'id');
  const durationFields = strategyFields.filter(name => strategySchema[name] === 'duration');

  function templateCondition(strategy) {
    const condition = {};
    for (const name of strategyFields) condition[name] = strategy[name];
    condition.webhook_id = strategy.webhook_id;
    return condition;
  }

  function safeCondition(strategy, template = false) {
    if (!strategy || typeof strategy.webhook_id !== 'string' || strategyFields.some(name =>
      strategySchema[name] === 'number' ? !Number.isFinite(strategy[name]) : typeof strategy[name] !== 'string'
    )) throw new Error(template ? '模板条件格式不完整' : '警报条件格式不完整');
    const condition = templateCondition(strategy);
    if (!template && strategy.paused !== undefined) {
      if (typeof strategy.paused !== 'boolean') throw new Error('警报启用状态不完整');
      if (strategy.paused) condition.paused = true;
    }
    return condition;
  }

  function validConditions(strategies) {
    if (new Set(strategies.map(rule => rule.id)).size !== strategies.length) return false;
    return strategies.every(rule => {
      const windowSeconds = seconds(rule.window);
      return /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(rule.id) && ['up', 'down', 'both'].includes(rule.direction) &&
        Number.isFinite(rule.threshold_percent) && rule.threshold_percent > 0 &&
        rule.reset_ratio > 0 && rule.reset_ratio < 1 &&
        windowSeconds >= 60 && windowSeconds <= 2592000 &&
        seconds(rule.cooldown) >= 0 && seconds(rule.anchor_tolerance) > 0 && seconds(rule.max_price_age) > 0;
    });
  }

  // Applying a template assigns alert-specific IDs and preserves each alert's pause state.
  function sameConditions(expected, actual, { matchTemplate = false } = {}) {
    return expected.length === actual.length && expected.every((rule, i) => {
      const other = actual[i];
      if (!other || rule.webhook_id !== other.webhook_id) return false;
      if (!matchTemplate && (rule.id !== other.id || Boolean(rule.paused) !== Boolean(other.paused))) return false;
      return conditionFields.every(name => strategySchema[name] === 'duration'
        ? sameDuration(rule[name], other[name]) : rule[name] === other[name]);
    });
  }

  function nextAlertId(strategies) {
    let index = 1;
    while (strategies.some(item => item.id === 's' + index)) index++;
    return 's' + index;
  }

  const alertKey = (market, symbol) => `${market}:${symbol}`;

  function alertGroup({ market, symbol }) {
    return state.baseline.alerts.find(alert => alert.market === market && alert.symbol === symbol)
      || { market, symbol, strategies: [] };
  }
  function safeSettings(data) {
    if (data && !['binance_futures', 'binance_stocks'].includes(data.equity_source)) throw new Error('服务器返回的美股行情来源无效，请重新载入。');
    if (data && (!Array.isArray(data.alerts) || !Array.isArray(data.webhooks) || !Array.isArray(data.templates))) throw new Error('服务器返回的警报、模板或通知渠道格式不完整，请重新载入。');
    if (!data || typeof data.revision !== 'string' || !data.revision || typeof data.poll_interval !== 'string' || typeof data.dry_run !== 'boolean' || Object.hasOwn(data, 'rules') || !data.markets || markets.some(market => {
      const group = data.markets[market];
      return !group || Object.hasOwn(group, 'strategies') || !Array.isArray(group.symbols) || group.symbols.some(symbol => typeof symbol !== 'string');
    })) {
      throw new Error('服务器返回的配置格式不完整，请重新载入。');
    }
    return {
      revision: data.revision, poll_interval: data.poll_interval, dry_run: data.dry_run,
      equity_source: data.equity_source,
      markets: Object.fromEntries(markets.map(market => [market, {
        symbols: [...new Set(data.markets[market].symbols)]
      }])),
      default_webhook_id: data.default_webhook_id ?? '',
      telegram: safeTelegram(data.telegram),
      alerts: data.alerts.map(alert => {
        if (!alert || !markets.includes(alert.market) || typeof alert.symbol !== 'string' || !Array.isArray(alert.strategies)) throw new Error('警报格式不完整');
        return {
          market: alert.market, symbol: alert.symbol,
          strategies: alert.strategies.map(strategy => safeCondition(strategy))
        };
      }),
      webhooks: data.webhooks.map(target => {
        if (!target || typeof target.id !== 'string' || !target.id || typeof target.name !== 'string' || typeof target.configured !== 'boolean' || typeof target.headers_configured !== 'boolean') throw new Error('通知目标格式不完整');
        return { id: target.id, name: target.name, configured: target.configured, headers_configured: target.headers_configured };
      }),
      templates: data.templates.map(tpl => {
        if (!tpl || typeof tpl.id !== 'string' || !tpl.id || typeof tpl.name !== 'string' || !Array.isArray(tpl.strategies)) throw new Error('模板格式不完整');
        return {
          id: tpl.id,
          name: tpl.name,
          strategies: tpl.strategies.map(strategy => safeCondition(strategy, true))
        };
      })
    };
  }

  function sameTemplates(expected, actual) {
    if (!Array.isArray(expected) || !Array.isArray(actual) || expected.length !== actual.length) return false;
    return expected.every((t, idx) => {
      const o = actual[idx];
      return o && t.id === o.id && t.name === o.name && sameConditions(t.strategies, o.strategies);
    });
  }

  function sameSavedSettings(expected, actual) {
    if (JSON.stringify(expected.telegram) !== JSON.stringify(actual.telegram)) return false;
    if (expected.equity_source !== actual.equity_source) return false;
    if ((expected.default_webhook_id ?? '') !== (actual.default_webhook_id ?? '')) return false;
    if (!sameDuration(expected.poll_interval, actual.poll_interval) || expected.dry_run !== actual.dry_run) return false;
    return markets.every(market => JSON.stringify(expected.markets[market].symbols) === JSON.stringify(actual.markets[market].symbols));
  }

  function sameAlerts(expected, actual, bySymbol) {
    if (expected.length !== actual.length) return false;
    const index = bySymbol && new Map(actual.map(alert => [alertKey(alert.market, alert.symbol), alert]));
    if (index && index.size !== actual.length) return false;
    return expected.every((alert, i) => {
      const other = index ? index.get(alertKey(alert.market, alert.symbol)) : actual[i];
      return other && alert.market === other.market && alert.symbol === other.symbol &&
        sameConditions(alert.strategies, other.strategies);
    });
  }

  function acceptSettings(settings, invalidate) {
    state.baseline = settings;
    if (invalidate) invalidateRuntimeStatus();
    $('#revision-label').textContent = `版本 ${settings.revision}`;
  }

  function verifySettings(expected, actual, revision, bySymbol) {
    if (actual.revision !== revision) throw new Error('保存后配置版本又发生变化。请重新载入最新配置后检查。');
    if (!sameSavedSettings(expected, actual)) throw new Error('保存后读回的自选或运行设置与提交内容不一致，未能核对保存结果。');
    if (!sameTemplates(expected.templates, actual.templates) || !sameAlerts(expected.alerts, actual.alerts, bySymbol) ||
        JSON.stringify(expected.webhooks) !== JSON.stringify(actual.webhooks)) throw new Error('其他警报或通知目标读回不一致。');
  }

  function saveFailure() {
    return state.conflict ? '保存结果未能核对或配置冲突；草稿仍保留，请重新载入确认，暂不重复提交。' :
      '未保存：请检查参数、通知目标或引用关系；草稿仍保留。';
  }

  // Payloads can contain secrets. Only public changes belong in the expected readback.
  async function saveVerified({
    path, payload, changes, notice, scope = 'editor', bySymbol = false,
    progress = '正在保存并读回核对…', onAccepted, saved, failure = saveFailure
  }) {
    if (scope !== 'runtime' && alertMutationBlocked()) return;
    const epoch = state.epoch;
    const expected = { ...state.baseline, ...changes };
    state.pending = scope;
    updateFormState();
    if (scope === 'editor') $('#alert-fields').disabled = true;
    message(notice, progress);
    let accepted = false;
    try {
      const result = await api(path, { method: 'POST', body: { revision: state.revision, ...payload } });
      if (epoch !== state.epoch) return;
      accepted = true;
      onAccepted?.();
      if (typeof result.revision !== 'string' || !result.revision) throw new Error('服务器未返回配置版本。');
      const data = await api('/api/settings');
      if (epoch !== state.epoch) return;
      const verified = safeSettings(data);
      verifySettings(expected, verified, result.revision, bySymbol);
      acceptSettings(verified, true);
      const text = saved(result);
      message(notice, text ?? '保存成功 · 已读回核对。', 'success');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) {
        showLogin(scope === 'editor' ? '登录已过期，请重新登录。' : '登录已过期，请重新登录。未保存更改已清除。', 'error');
        return;
      }
      if (accepted || !error.status || error.status >= 500 || error.status === 409) state.conflict = true;
      message(notice, failure(error, accepted), 'error');
    } finally {
      if (epoch === state.epoch) {
        state.pending = '';
        if (scope === 'editor') $('#alert-fields').disabled = false;
        updateFormState();
      }
    }
  }
  function mountStatusDetails() {
    // A reload can start before the browser dispatches the deferred details toggle event.
    const disclosureChanges = new MutationObserver(([change]) => {
      if (change.target.isConnected) rememberView();
    });
    for (const panel of [$('#result-details'), $('#runtime-diagnostics'), $('#alert-history-details')]) {
      disclosureChanges.observe(panel, { attributeFilter: ['open'] });
    }
    const resultDetails = $('#result-details');
    resultDetails.addEventListener('toggle', () => {
      if (!resultDetails.isConnected) return;
      if (resultDetails.open) renderResultDetails();
      else resultDetails.querySelector('#result-list').replaceChildren();
    });
    $('#alert-history-filter')?.addEventListener('click', event => {
      const btn = event.target.closest('[data-history-filter]');
      if (btn) {
        state.historyFilter = btn.dataset.historyFilter;
        rememberView();
        renderAlertHistory();
      }
    });
    const historyDetails = $('#alert-history-details');
    const historyToggleHint = $('#alert-history-toggle-hint');
    if (historyDetails && historyToggleHint) {
      const updateHint = () => {
        historyToggleHint.textContent = historyDetails.open ? '点击收起' : '点击展开';
      };
      historyDetails.addEventListener('toggle', () => {
        if (!historyDetails.isConnected) return;
        updateHint();
        if (historyDetails.open) renderAlertHistory();
        else $('#alert-history-list').replaceChildren();
      });
      historyDetails.querySelector('summary')?.addEventListener('click', () => {
        setTimeout(updateHint, 0);
      });
    }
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

  const numberFormatter = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 10 });
  function displayNumber(value, suffix = '') {
    return typeof value === 'number' && Number.isFinite(value) ? `${numberFormatter.format(value)}${suffix}` : '—';
  }
  const stockQuote = quote => quote?.feed === 'binance-stock-midpoint';
  const quoteCurrency = quote => stockQuote(quote) ? ' USD' : quote?.feed === 'binance-equity-perp-last' ? ' USDT' : '';
  const stockAmount = value => typeof value === 'number' && Number.isFinite(value) && value > 0 ? displayNumber(value, ' USD') : '—';
  const stockPhase = quote => ({ ON: '隔夜', PRE: '盘前', O: '盘中', POST: '盘后', C: '休市' })[quote?.phase] || '未知';
  const stockWarmup = result => result?.status === 'warming_up' && (stockQuote(result) || result?.market === 'alpaca' && equityStocks()) ? `积累股票历史（需 ${readableDuration(result.window) || '对应窗口'}）` : '';

  function evaluatedPrices(result) {
    return ['observed', 'triggered', 'evaluation_error'].includes(result.status) &&
      Number.isFinite(result.price) && result.price > 0 && Number.isFinite(result.anchor_price) && result.anchor_price > 0;
  }

  function resultChange(result) {
    if (!result) return undefined;
    const evaluated = evaluatedPrices(result);
    if (!evaluated && (stockQuote(result) || result.market === 'alpaca' && equityStocks())) return undefined;
    if (Number.isFinite(result.change_percent)) return result.change_percent;
    // Zero is omitted from JSON. An overflow also has no percentage and must not look flat.
    if (evaluated && result.price === result.anchor_price) return 0;
  }

  function resultHeading(result) {
    if (typeof result.symbol !== 'string' || !result.symbol) return textNode('h3', '未知标的');
    const windowSize = typeof result.window === 'string' ? seconds(result.window) : NaN;
    let windowLabel = typeof result.window === 'string' ? result.window : '';
    for (const [unit, label] of [[86400, '天'], [3600, '小时'], [60, '分钟'], [1, '秒']]) {
      if (windowSize > 0 && windowSize % unit === 0) { windowLabel = `${windowSize / unit} ${label}`; break; }
    }
    const name = textNode('h3', [result.symbol, windowLabel].filter(Boolean).join(' · '));
    if (marketLabels[result.market]) name.append(textNode('span', ' · ' + marketLabels[result.market]));
    return name;
  }

  const wideSpreadLabel = '价差过宽 · 暂停警报';
  const spreadRecoveryLabel = '价差已回落 · 等待下一轮评估';

  // Poll responses are flat, read-only records. Released rows take their comparison data with them.
  function sameFlatRecord(a, b) {
    if (a === b) return true;
    if (!a || !b) return false;
    const fields = Object.keys(a);
    return fields.length === Object.keys(b).length && fields.every(key => Object.is(a[key], b[key]));
  }

  function sameFlatRows(a, b) {
    return a === b || (a && b && a.length === b.length && a.every((row, i) => sameFlatRecord(row, b[i])));
  }

  const reportRecords = new WeakMap();
  function renderReportRows(list, records, render, ageOf) {
    const rows = [...list.children];
    const expanded = new Set(rows.filter(row => row.open).map(row => row.dataset.rowKey));
    const focused = list.contains(document.activeElement) ? document.activeElement.closest('details')?.dataset.rowKey : null;
    const revision = state.revision;
    const added = document.createDocumentFragment();
    let index = 0, nextFocus;
    for (const record of records) {
      if (!record || typeof record !== 'object') continue;
      const row = rows[index++];
      const previous = reportRecords.get(row);
      const age = ageOf?.(record);
      if (previous && previous.revision === revision && previous.age === age && sameFlatRecord(record, previous.record)) continue;
      const view = { record, revision, age };
      const card = render(view, previous?.revision === revision ? previous : null);
      reportRecords.set(card, view);
      if (card === row) continue;
      if (expanded.has(card.dataset.rowKey)) card.open = true;
      if (focused === card.dataset.rowKey) nextFocus = card.querySelector('summary');
      if (row) row.replaceWith(card);
      else added.append(card);
    }
    while (index < rows.length) rows[index++].remove();
    if (added.childElementCount) list.append(added);
    nextFocus?.focus({ preventScroll: true });
  }

  function renderResultDetails(data = state.lastStatus) {
    if (!data || state.tab !== 'status' || !$('#result-details')?.open) return;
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
    // Many conditions in a round share the same quote or reference time.
    const times = new Map();
    function stamp(value) {
      const seen = times.get(value);
      if (seen) return seen.cloneNode(true);
      const node = sourceTime(value);
      times.set(value, node);
      return node;
    }
    function build(result, key) {
      const card = textNode('details', '', 'result-card report-row');
      card.dataset.rowKey = key;
      const heading = textNode('summary', '', 'result-card-heading result-columns');
      const warmup = stockWarmup(result);
      const [label, kind] = warmup ? [warmup, 'neutral'] : labels[result.status] || [`未知状态（${String(result.status || '未返回')}）`, 'neutral'];
      const price = textNode('span', '', 'numeric current-price');
      const anchor = textNode('span', '', 'numeric anchor-price');
      const delta = document.createElement('span');
      heading.append(resultHeading(result), price, anchor, delta, textNode('span', label, `badge ${kind}`));
      const list = document.createElement('dl');
      list.className = 'result-values';
      function field(name) {
        const pair = document.createElement('div');
        const value = document.createElement('dd');
        pair.append(textNode('dt', name), value);
        list.append(pair);
        return value;
      }
      const stock = stockQuote(result);
      const fields = {
        card, price, anchor, delta,
        current: field(stock ? '买卖报价中间价' : '当前价格'), reference: field('参考价格'), change: field('窗口涨跌幅'),
        quoteTime: field(stock ? '报价时间' : '成交时间'), anchorTime: field('参考时间')
      };
      field('数据源').textContent = typeof result.feed === 'string' ? result.feed : '—';
      if (stock) Object.assign(fields, { bid: field('买价'), ask: field('卖价'), phase: field('市场阶段'), trading: field('交易状态') });
      card.append(heading, list);
      if (typeof result.detail === 'string' && result.detail) card.append(textNode('p', details[result.detail] || result.detail, 'result-detail'));
      if (typeof result.event_id === 'string' && result.event_id) card.append(textNode('p', `事件 ID：${result.event_id}（不代表已送达）`, 'field-hint mono'));
      return fields;
    }

    renderReportRows($('#result-list'), data.last_results || [], (view, previous) => {
      const result = view.record;
      const key = JSON.stringify([result.market, result.symbol, result.rule_id, result.window, result.strategy_id]);
      let old = previous?.record;
      // Quote updates do not invalidate the title, disclosure state or status messages.
      if (old && (previous.fields.card.dataset.rowKey !== key || old.feed !== result.feed ||
          old.status !== result.status || old.detail !== result.detail || old.event_id !== result.event_id)) old = null;
      const fields = old ? previous.fields : build(result, key);
      view.fields = fields;
      const amount = value => stockQuote(result) ? stockAmount(value) : displayNumber(value, quoteCurrency(result));
      if (!old || !Object.is(old.price, result.price)) fields.price.textContent = fields.current.textContent = amount(result.price);
      if (!old || !Object.is(old.anchor_price, result.anchor_price)) fields.anchor.textContent = fields.reference.textContent = amount(result.anchor_price);
      const change = resultChange(result);
      if (!old || !Object.is(resultChange(old), change)) {
        setMove(fields.delta, change);
        fields.delta.classList.add('numeric');
        fields.change.textContent = displayNumber(change, '%');
      }
      if (!old || old.quote_time !== result.quote_time) fields.quoteTime.replaceChildren(stamp(result.quote_time));
      if (!old || old.anchor_time !== result.anchor_time) fields.anchorTime.replaceChildren(stamp(result.anchor_time));
      if (stockQuote(result)) {
        if (!old || old.bid !== result.bid) fields.bid.textContent = stockAmount(result.bid);
        if (!old || old.ask !== result.ask) fields.ask.textContent = stockAmount(result.ask);
        if (!old || old.phase !== result.phase) fields.phase.textContent = stockPhase(result);
        if (!old || old.trading_status !== result.trading_status) fields.trading.textContent = typeof result.trading_status === 'string' && result.trading_status ? result.trading_status : '未知';
      }
      return fields.card;
    });
    $('#results-empty').hidden = $('#result-list').children.length > 0;
    $('#results-empty').textContent = '服务器尚无监控结果。请等待监控完成第一轮采集。';
  }

  function renderStatus(data, current) {
    if (!data || typeof data.running !== 'boolean' || typeof data.dry_run !== 'boolean' || (data.last_results != null && !Array.isArray(data.last_results)) || (data.watch_quotes != null && !Array.isArray(data.watch_quotes))) throw new Error('服务器返回的运行状态格式不完整。');
    const previous = current && state.statusCurrent ? state.lastStatus : null;
    state.lastStatus = data;
    state.statusCurrent = current;
    $('#result-count').textContent = data.last_results?.length || 0;
    $('#running-badge').classList.toggle('success', data.running);
    $('#running-badge').textContent = data.running ? '监控运行中' : '监控未运行';
    $('#actual-mode').textContent = data.dry_run ? '实际：安全演练' : '实际：正式通知';
    $('#actual-mode').className = `badge ${data.dry_run ? '' : 'warning'}`.trim();
    $('#last-tick').replaceChildren('最近采集：', sourceTime(data.last_tick));
    renderResultDetails(data);
    $('#status-updated').replaceChildren('状态读取于 ', sourceTime(new Date().toISOString()), '；页面可见时每 5 秒更新，不刷新正在编辑的配置。');
    renderAlertHistory(data.recent_events || []);
    renderWatchTable(previous);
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
    if (countEl) countEl.textContent = `最近 ${allEvents.length} 条记录`;
    if (state.tab !== 'history') return;
    const filter = state.historyFilter || 'all';
    const isCrypto = event => ['binance', 'binance_futures'].includes(event.market);
    const isEquity = event => ['alpaca', 'binance_stocks'].includes(event.market);
    const filtered = filter === 'all' ? allEvents : allEvents.filter(filter === 'binance' ? isCrypto : isEquity);

    const binanceCount = allEvents.filter(isCrypto).length;
    const alpacaCount = allEvents.filter(isEquity).length;
    const labels = { all: `全部 (${allEvents.length})`, binance: `数字货币 (${binanceCount})`, alpaca: `美股 (${alpacaCount})` };
    $('#alert-history-filter').querySelectorAll('[data-history-filter]').forEach(btn => {
      btn.textContent = labels[btn.dataset.historyFilter];
      btn.classList.toggle('active', btn.dataset.historyFilter === filter);
      btn.setAttribute('aria-pressed', String(btn.dataset.historyFilter === filter));
    });

    if (!$('#alert-history-details')?.open) return;

    if (filtered.length === 0) {
      listEl.replaceChildren();
      emptyEl.hidden = false;
      emptyEl.replaceChildren(
        textNode('strong', allEvents.length ? '当前市场暂无触发记录' : '暂无警报记录'),
        textNode('span', allEvents.length ? '选择其他市场查看已触发的警报。' : '在行情表点击铃铛设置警报，达到阈值后，记录会显示在这里。')
      );
      return;
    }

    emptyEl.hidden = true;
    const states = { not_queued: '未入队', pending: '待发送', accepted: '已接受', failed: '发送失败', cancelled: '已取消', expired: '已过期' };
    renderReportRows(listEl, filtered, ({ record: e, age: ago }) => {
      const card = document.createElement('details');
      card.dataset.rowKey = e.event_id || JSON.stringify([e.market, e.symbol, e.created_at, e.window]);
      const isDown = e.direction === 'down' || (typeof e.change_percent === 'number' && e.change_percent < 0);
      card.className = `history-card report-row ${isDown ? 'direction-down' : 'direction-up'}`;

      const currency = eventCurrency(e);
      const marketName = e.market === 'binance_stocks' ? '币安美股' : marketLabels[e.market] || '美股';
      const targetObj = (state.baseline?.webhooks || []).find(w => w.id === e.webhook_id);
      const targetName = targetObj ? targetObj.name : '';

      const header = textNode('summary', '', 'history-card-header history-columns');
      const identity = textNode('span', '', 'history-title-group');
      if (isCrypto(e) && typeof e.symbol === 'string' && e.symbol.endsWith(currency)) {
        identity.append(coinMark(e.symbol.slice(0, -currency.length)));
      }
      identity.append(textNode('strong', e.symbol, 'history-symbol'), textNode('span', marketName, 'muted'));

      const changeNum = Number.isFinite(e.change_percent) ? Math.abs(e.change_percent).toFixed(2) : null;
      const changeStr = changeNum ? `${isDown ? '下跌' : '上涨'} ${changeNum}%` : '—';
      const move = textNode('span', changeStr, `numeric pill-move ${changeNum ? (isDown ? 'negative' : 'positive') : ''}`);
      const price = textNode('span', displayNumber(e.price), 'numeric current-price');
      price.title = displayNumber(e.price, ' ' + currency);
      const limit = Number.isFinite(e.threshold_percent) ? `≥ ${e.threshold_percent}%` : '—';
      const delivery = textNode('span', e.test ? '安全演练' : states[e.webhook_status] || '状态未知', 'delivery');
      if (!e.test && e.webhook_status === 'failed') delivery.classList.add('negative');
      if (!e.test && e.webhook_status === 'accepted') delivery.classList.add('positive');
      const timeGroup = textNode('span', '', 'history-time-group');
      const time = sourceTime(e.created_at, 'history-time');
      if (time.matches('time')) {
        time.title = time.textContent;
        time.replaceChildren(time.title.slice(0, 19), textNode('span', time.title.slice(19), 'sr-only'));
      }
      timeGroup.append(time);
      if (ago) timeGroup.append(textNode('span', `(${ago})`, 'sr-only'));
      header.append(identity, price, move, textNode('span', formatWindowSummary(e.window) || '—', 'history-window'),
        textNode('span', limit, 'numeric history-limit'), delivery, timeGroup);
      card.append(header);
      const body = textNode('div', '', 'history-card-body');

      // Reason
      const reasonRow = textNode('div', '', 'history-reason');
      const reasonLabel = textNode('strong', '触发原因：');
      const reasonText = textNode('span', `滚动窗口 ${formatWindowSummary(e.window) || '—'}，实际${changeStr}，达到 ${limit}`);
      reasonRow.append(reasonLabel, reasonText);
      body.append(reasonRow);
      const webhook = e.webhook_status === 'accepted' ? 'HTTP 请求已接受（不代表最终送达）' : states[e.webhook_status] || '投递状态未知';
      body.append(textNode('p', `${e.test ? '安全演练触发' : '正式模式触发'} · Webhook${targetName ? ' · ' + targetName : ''}：${webhook}。触发记录不代表 Telegram 或电话已送达；此处无 Telegram 送达证明。`, 'field-hint'));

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
      metaRow.append(textNode('span', '触发时间：' + time.textContent, 'muted'));
      metaRow.append(textNode('span', `事件 ID：${e.event_id || '—'}`, 'muted mono'));
      if (e.feed) {
        metaRow.append(textNode('span', `数据源：${e.feed}`, 'muted'));
      }
      body.append(metaRow);

      card.append(body);
      return card;
    }, e => timeAgo(e.created_at));
  }

  // A request that crossed a visibility or configuration change cannot
  // establish that the currently displayed stock quote is fresh.
  function markStatusLastRead() {
    state.statusGeneration += 1;
    state.statusCurrent = false;
    renderWatchTable();
  }

  function invalidateRuntimeStatus() {
    state.lastStatus = null;
    markStatusLastRead();
  }

  async function refreshStatus() {
    if (!state.authenticated || state.statusBusy || state.loggingOut || !$('#status-message')) return;
    const epoch = state.epoch;
    const revision = state.revision;
    const statusGeneration = state.statusGeneration;
    const startedVisible = !document.hidden;
    state.statusBusy = true;
    $('#refresh-status').disabled = true;
    window.clearTimeout(state.statusTimer);
    try {
      const data = await api('/api/status');
      if (epoch !== state.epoch || revision !== state.revision) return;
      state.statusOffline = false;
      renderStatus(data, startedVisible && !document.hidden && statusGeneration === state.statusGeneration);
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
      state.statusCurrent = false;
      renderWatchTable();
    } finally {
      if (epoch === state.epoch) {
        state.statusBusy = false;
        if ($('#refresh-status')) $('#refresh-status').disabled = false;
        if (state.authenticated && !document.hidden) {
          // A resume may have found this request busy. Replace it once; a failure
          // in the current generation falls back to the normal polling interval.
          const missedResume = !startedVisible || statusGeneration !== state.statusGeneration;
          state.statusTimer = window.setTimeout(refreshStatus, missedResume ? 0 : 5000);
        }
      }
    }
  }
  function mountDiagnostics() {
    $('#refresh-diagnostics').addEventListener('click', refreshDiagnostics);
    $('#runtime-diagnostics').addEventListener('toggle', ({ currentTarget }) => {
      if (!currentTarget.isConnected) return;
      if (currentTarget.open) refreshDiagnostics();
      else invalidateDiagnostics();
    });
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

  function renderDiagnostics(data) {
    $('#diagnostics-values').replaceChildren();
    let incomplete = !parseSourceTime(data?.checked_at);
    const statuses = { pending: '待发送', accepted: '已接收', failed: '失败', expired: '已过期', cancelled: '已取消' };
    const count = value => diagnosticCount(value) ? String(value) : (incomplete = true, '未知');
    for (const channel of ['telegram', 'webhook']) {
      const snapshot = data?.[channel];
      const add = diagnosticCard(channel, channel === 'telegram' ? 'Telegram 队列' : 'Webhook 队列');
      if (snapshot?.available !== true) {
        incomplete = true;
        add('available', '存储读取', '不可用 · 状态未知');
        continue;
      }
      const fields = channel === 'telegram'
        ? { ...statuses, retryable: '待重试', sending: '发送中', unknown: '结果未知' }
        : statuses;
      for (const [status, label] of Object.entries(fields)) add(status, label, count(snapshot.counts?.[status]));
      add('health', '队列提示', typeof snapshot.needs_attention === 'boolean'
        ? snapshot.needs_attention ? '需关注' : '暂无异常' : (incomplete = true, '未知'));
      if (channel === 'webhook') {
        for (const [field, label] of [['database_bytes', '共享数据库'], ['wal_bytes', 'WAL 大小']]) {
          const value = count(snapshot[field]);
          add(field, label, value === '未知' ? value : `${value} B`);
        }
      }
    }
    $('#diagnostics-values').append(textNode('p', '仅统计当前保留的记录。Telegram 发送结果未知时不会自动重发。', 'field-hint'));
    message($('#diagnostics-message'), incomplete ? '诊断数据不完整，部分状态未知。' : '队列已读取。服务接收消息后，请在目标设备上确认送达。', incomplete ? 'warning' : '');
  }
  // Keep only navigation choices on this history entry. Data and form values come from fresh reads.
  function restoreView() {
    const view = window.history.state || {};
    const tabs = document.querySelectorAll('[data-tab]');
    state.tab = [...tabs].some(button => button.dataset.tab === view.tab) ? view.tab : 'monitor';
    state.market = 'binance';
    if (markets.includes(view.market) && (view.scope === 'watch' || view.scope === 'alerts' || (view.market === 'binance' && view.scope === 'all'))) {
      state.market = view.market;
      board.scope = view.scope;
      board.details = view.details === true && view.scope !== 'all';
      if (Number.isSafeInteger(view.page) && view.page > 0) board.page = view.page;
    }
    state.historyFilter = markets.includes(view.historyFilter) ? view.historyFilter : 'all';
    $('#alert-history-details').open = state.tab === 'history' && view.collapsed !== true;
    $('#result-details').open = state.tab === 'status' && view.results === true;
    $('#runtime-diagnostics').open = state.tab === 'status' && view.diagnostics === true;
  }

  function rememberView() {
    const view = { tab: state.tab, market: state.market, scope: board.scope };
    if (board.page) view.page = board.page;
    if (board.details) view.details = true;
    if (state.tab === 'alerts' && !$('#strategies-panel').hidden && !state.alertEditor) view.templates = true;
    if (state.tab === 'history') {
      if (state.historyFilter !== 'all') view.historyFilter = state.historyFilter;
      if (!$('#alert-history-details').open) view.collapsed = true;
    }
    if (state.tab === 'status') {
      if ($('#result-details').open) view.results = true;
      if ($('#runtime-diagnostics').open) view.diagnostics = true;
    }
    const current = window.history.state;
    const keys = Object.keys(view);
    if (current && Object.keys(current).length === keys.length && keys.every(key => current[key] === view[key])) return;
    window.history.replaceState(view, '');
  }

  function mountConfiguration() {
    $('.market-actions').replaceChildren();
    $('#configuration-slot').replaceChildren($('#configuration-template').content.cloneNode(true));
    document.querySelectorAll('.page-heading .subnav').forEach(el => el.remove());
    $('.page-heading').append($('#alert-tabs'), $('#settings-tabs'));
    $('#navigation-slot').replaceChildren($('#configuration-slot .section-nav'));
    $('#status-slot').replaceChildren($('#configuration-slot .status-tools'));
    state.baseline = null;
    state.dirty = false;
    state.conflict = false;
    mountDiagnostics();
    mountBoard(navigate);
    restoreView();
    mountAlertCenter();
    mountDrawers();
    invalidateRuntimeStatus();
    state.statusOffline = false;
    mountWatchlist();
    $('#connections-panel').append($('#named-webhooks'), $('#telegram-section'));
    $('.market-actions').prepend($('#market-switch'));
    mountTelegram();
    mountWebhooks();
    mountExternalLinks(navigate);
    mountBlackFriday();
    mountTemplates();
    mountConditions();
    mountStatusDetails();
    mountSettingsForm();

    function navigate(page) {
      state.tab = page;
      if ($('#page-message').classList.contains('success')) message($('#page-message'), '');
      closeNavigation();
      if (state.tab === 'history') $('#alert-history-details').open = true;
      updateView();
      $('.page-heading h1').focus({ preventScroll: true });
      if (window.scrollY) window.scrollTo(0, 0);
    }
    $('#nav-alerts').addEventListener('click', () => navigate('alerts'));
    $('#nav-settings').addEventListener('click', () => navigate('connections'));
    for (const tab of document.querySelectorAll('[data-tab]')) tab.addEventListener('click', () => navigate(tab.dataset.tab));
    document.querySelectorAll('[data-market-switch]').forEach(button => button.addEventListener('click', () => {
      if (state.market === button.dataset.marketSwitch) return;
      state.market = button.dataset.marketSwitch;
      board.scope = state.market === 'binance' ? 'all' : 'watch';
      board.page = 0;
      board.details = false;
      state.sort = '';
      $('#watch-search').value = '';
      showWatchTools(false);
      updateView();
    }));
    updateView();
    $('#refresh-status').addEventListener('click', () => { syncBoard(true); refreshStatus(); });
    updateFormState();
  }

  function updateView() {
    const active = $(`[data-tab="${state.tab}"]`);
    const inAlerts = Boolean(active.closest('#alert-tabs'));
    const inSettings = Boolean(active.closest('#settings-tabs'));
    $('#alert-tabs').hidden = !inAlerts;
    $('#settings-tabs').hidden = !inSettings;
    const main = inAlerts ? $('#nav-alerts') : inSettings ? $('#nav-settings') : active;
    for (const button of document.querySelectorAll('[data-tab], [data-section]')) {
      if (button === active || button === main) button.setAttribute('aria-current', 'page');
      else button.removeAttribute('aria-current');
      if (button.dataset.tab) document.getElementById(button.getAttribute('aria-controls')).hidden = button !== active;
    }
    if (state.tab !== 'history') $('#alert-history-details').open = false;
    if (state.tab !== 'status') $('#result-details').open = false;
    if (state.tab !== 'status' && $('#runtime-diagnostics').open) {
      $('#runtime-diagnostics').open = false;
      invalidateDiagnostics();
    }
    const picker = $('#market-switch');
    picker.querySelectorAll('[data-market-switch]').forEach(button => {
      button.setAttribute('aria-pressed', String(state.market === button.dataset.marketSwitch));
    });
    picker.hidden = state.tab !== 'monitor';
    for (const market of markets) $(`#${market}-watchlist`).hidden = state.market !== market;
    $('#equity-source-badge').hidden = state.tab !== 'monitor' || state.market !== 'alpaca' || !state.baseline;
    $('#market-source-hint').hidden = state.tab !== 'monitor';
    if (state.market === 'alpaca') $('#market-source-hint').textContent = equityStocks() ? '实时监控使用币安股票公开流的买卖报价中间价，非永续、非 bStocks 代币。收盘和分时仅供查看。' : '股票/ETF：币安 USDT 永续合约实际成交价，非美股现货；可能全天交易，与现货有价差。';
    $('#stock-history-note').hidden = !equityStocks() || state.market !== 'alpaca' || state.tab !== 'monitor';
    if ($('.save-bar')) $('.save-bar').hidden = (!state.dirty && !hasIndependentDrafts() && !state.savingRuntime && !state.conflict);
    $('.page-heading h1').textContent = main.textContent;
    syncBlackFriday();
    $('#watch-messages').dataset.market = state.market;
    renderWatchTable();
    if (state.tab === 'history') renderAlertHistory();
    if (state.tab === 'status') renderResultDetails();
    if (state.tab === 'alerts') renderAlertCenter();
    if (state.tab === 'connections' && state.baseline) renderEndpointCounts();
    rememberView();
  }
  let editingLink = -1;

  function linkDraftDirty() {
    if (!state.externalLinks) return false;
    const saved = state.externalLinks.items[editingLink];
    return $('#link-name').value !== (saved?.name ?? '') || $('#link-url').value !== (saved?.url ?? '');
  }

  function validLinkURL(value) {
    if (typeof value !== 'string' || !/^https?:\/\/[^/]/i.test(value) || /[\s\\]/.test(value)) return false;
    try {
      const url = new URL(value);
      return url.hostname && !url.username && !url.password;
    } catch { return false; }
  }

  function setLinkEditor(index = -1) {
    editingLink = index;
    const item = state.externalLinks?.items[index];
    $('#link-name').value = item?.name ?? '';
    $('#link-url').value = item?.url ?? '';
    $('#save-link').textContent = item ? '保存修改' : '添加链接';
    $('#cancel-link').hidden = !item;
    message($('#link-message'), '');
  }

  function linkDetails(container, anchor) {
    const url = document.createElement('span');
    url.className = 'field-hint';
    url.textContent = anchor.href;
    container.replaceChildren(anchor, url);
  }

  function applyExternalLinks(data) {
    const valid = data?.revision && Array.isArray(data.items) && data.items.every(item => item?.name && validLinkURL(item.url));
    state.externalLinks = valid ? data : null;
    setLinkEditor();
    const menu = $('#custom-nav-links'), list = $('#custom-link-list');
    menu.replaceChildren();
    list.replaceChildren();
    if (!valid) {
      message($('#link-message'), '外部链接读取失败，请刷新页面后重试。', 'error');
      return;
    }
    data.items.forEach(({ name, url }, index) => {
      const anchor = $('.section-nav > a').cloneNode(true);
      anchor.querySelector('span').textContent = name;
      anchor.title = name;
      anchor.href = url;
      menu.append(anchor);
      const row = $('#link-row-template').content.firstElementChild.cloneNode(true);
      linkDetails(row.firstElementChild, anchor.cloneNode(true));
      row.querySelector('[data-edit-link]').addEventListener('click', () => editLink(index));
      row.querySelector('[data-delete-link]').addEventListener('click', () => {
        if (linkDraftDirty() && editingLink !== index) {
          message($('#link-message'), '请先保存或取消正在编辑的链接。', 'error');
          return;
        }
        if (window.confirm(`确定删除「${name}」吗？`)) saveExternalLinks(data.items.filter((_, i) => i !== index), '已删除链接。');
      });
      list.append(row);
    });
  }

  function editLink(index) {
    if (index !== editingLink) {
      if (linkDraftDirty() && !window.confirm('放弃当前链接的未保存更改？')) return;
      setLinkEditor(index);
    }
    $('#link-name').focus();
  }

  async function saveExternalLinks(items, success) {
    if ($('#link-fields').disabled) return;
    const epoch = state.epoch;
    state.pending = 'links';
    updateFormState();
    message($('#link-message'), '正在保存…');
    try {
      const data = await api('/api/external-links', { method: 'POST', body: { revision: state.externalLinks.revision, items } });
      if (state.epoch !== epoch) return;
      applyExternalLinks(data);
      if (state.externalLinks) message($('#link-message'), success, 'success');
    } catch (error) {
      if (state.epoch !== epoch) return;
      if (error.status === 401) showLogin('登录已过期，请重新登录。', 'error');
      else message($('#link-message'), error.message, 'error');
    } finally {
      if (state.epoch === epoch) {
        state.pending = '';
        updateFormState();
      }
    }
  }

  function mountExternalLinks(navigate) {
    linkDetails($('#built-in-link'), $('.section-nav > a').cloneNode(true));
    $('#add-nav-link').addEventListener('click', () => {
      navigate('links');
      editLink(-1);
    });
    $('#link-form').addEventListener('input', () => {
      $('#cancel-link').hidden = editingLink < 0 && !linkDraftDirty();
      message($('#link-message'), '');
    });
    $('#cancel-link').addEventListener('click', () => {
      setLinkEditor();
      $('#link-name').focus();
    });
    $('#link-form').addEventListener('submit', event => {
      event.preventDefault();
      if ($('#link-fields').disabled) return;
      const name = $('#link-name').value.trim(), url = $('#link-url').value.trim();
      if (!name || !validLinkURL(url)) {
        message($('#link-message'), !name ? '请输入链接名称。' : '请输入完整的 http:// 或 https:// 网址，不能包含登录信息。', 'error');
        $(name ? '#link-url' : '#link-name').focus();
        return;
      }
      const items = state.externalLinks.items.slice();
      items[editingLink < 0 ? items.length : editingLink] = { name, url };
      saveExternalLinks(items, editingLink < 0 ? '已添加到菜单。' : '已保存修改。');
    });
  }
  function mountWatchlist() {
    for (const market of markets) {
      const panel = $('#' + market + '-watchlist');
      const raw = panel.querySelector('.field');
      const tools = $('#watchlist-tools-template').content.firstElementChild.cloneNode(true);
      tools.querySelectorAll('[data-control]').forEach(element => { element.id = `${market}-${element.dataset.control}`; });
      tools.querySelectorAll('[data-label]').forEach(label => { label.htmlFor = `${market}-${label.dataset.label}`; });
      tools.querySelector('[data-control="raw-slot"]').append(raw);
      panel.prepend(tools);
      $('#watch-messages').append(tools.querySelector('[data-control="symbol-message"]'));
      $(`#${market}-add-symbol`).placeholder = market === 'alpaca' ? '完整代码，如 QQQ、AAPL' : '完整代码，如 BTCUSDT';
      $(`#${market}-add-button`).textContent = '添加观察';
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
    $('#watch-table').addEventListener('click', event => {
      const sort = event.target.closest('[data-sort]');
      if (sort) {
        state.sortDirection = state.sort === sort.dataset.sort ? -state.sortDirection : 1;
        state.sort = sort.dataset.sort;
        board.page = 0;
        renderWatchTable();
        return;
      }
      if (event.target.closest('.quote-warning')) {
        $('#watch-view').click();
        $('#watch-view').focus();
        return;
      }
      const alertButton = event.target.closest('[data-alert-symbol]');
      if (alertButton) { openAlertDialog(state.market, alertButton.dataset.alertSymbol); return; }
      const button = event.target.closest('[data-remove-symbol]');
      if (!button) return;
      saveWatchlist(state.market, state.baseline.markets[state.market].symbols.filter(symbol => symbol !== button.dataset.removeSymbol));
    });
  }

  function aggregateWindow(matching) {
    const valid = matching.filter(result => evaluatedPrices(result) && resultChange(result) !== undefined);
    const first = valid[0];
    const conflict = valid.some(result => result.anchor_price !== first.anchor_price || (result.anchor_time || '') !== (first.anchor_time || '') || result.price !== first.price || resultChange(result) !== resultChange(first));
    return { results: matching, conflict, change: conflict ? undefined : resultChange(first) };
  }

  const watchPercent = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 });

  // Index only this render. Edits, a new session or a market change never reuse an old snapshot.
  function watchSnapshot(market, matching) {
    const durations = new Map();
    const keyFor = value => {
      if (!durations.has(value)) durations.set(value, durationNanos(value));
      return durations.get(value);
    };
    const windows = new Map();
    const alerts = new Map();
    const register = strategies => {
      const keys = new Set();
      for (const { window } of strategies) {
        const key = keyFor(window);
        if (key !== null && !windows.has(key)) windows.set(key, readableDuration(window));
        keys.add(key);
      }
      return keys;
    };
    for (const alert of state.baseline?.alerts || []) {
      if (alert.market !== market) continue;
      if (!alert.strategies.length) continue;
      const active = alert.strategies.filter(strategy => !strategy.paused);
      const keys = register(active);
      if (!alerts.has(alert.symbol)) alerts.set(alert.symbol, { keys, active });
    }

    const rows = new Map();
    for (const symbol of matching) {
      rows.set(symbol, { ...alerts.get(symbol), results: [], byWindow: new Map() });
    }
    for (const quote of state.lastStatus?.watch_quotes || []) {
      const row = quote?.market === market && rows.get(quote.symbol);
      if (row && !row.quote) row.quote = quote;
    }
    for (const result of state.lastStatus?.last_results || []) {
      const row = result?.market === market && rows.get(result.symbol);
      if (!row || !row.keys) continue;
      const key = keyFor(result.window);
      if (key === null || !row.keys.has(key)) continue;
      row.results.push(result);
      if (!row.byWindow.has(key)) row.byWindow.set(key, []);
      row.byWindow.get(key).push(result);
    }
    const keys = [...windows.keys()];
    for (const row of rows.values()) {
      const { results, quote, byWindow } = row;
      const recovering = quote?.status === 'watching' && stockQuote(quote) && results.some(r => r.status === 'wide_spread' && Date.parse(quote.quote_time) >= Date.parse(r.quote_time));
      row.spreadStatus = quote?.status === 'wide_spread' ? wideSpreadLabel : recovering ? spreadRecoveryLabel : '';
      row.windows = keys.map(key => aggregateWindow(byWindow.get(key) || []));
      row.pendingWindow = byWindow.size < (row.keys?.size || 0);
    }
    return { rows, windows: [...windows.values()] };
  }

  function fillWatchPrice(cell, { price, quote }, item, open) {
    const crypto = !item.equity;
    const valid = Number.isFinite(price?.price) && price.price > 0;
    const closing = item.lastKnown && item.history.basis === 'close';
    const amount = textNode('span', closing ? item.lastKnown.toFixed(2) : displayNumber(item.lastKnown ?? (valid ? price.price : undefined)), 'quote-price');
    if (valid && !item.lastKnown && quoteCurrency(price)) amount.append(textNode('span', quoteCurrency(price), 'sr-only'));
    cell.replaceChildren(amount);
    if (!crypto) appendEquityNotice(cell, item, valid);
    const stampTime = item.lastKnown ? item.history.updated_at : price?.quote_time;
    const time = !closing && !missingTime(stampTime) ? sourceTime(stampTime) : null;
    let stamp;
    if (time) {
      stamp = time.cloneNode(true);
      stamp.className = 'quote-stamp';
      if (stamp.matches('time')) stamp.title = stamp.textContent;
      stamp.prepend(item.lastKnown ? '历史参考 ' : price?.feed === 'binance-equity-perp-last' ? '成交 ' : '报价 ');
      // Keep the full source time accessible when the visual clock is collapsed.
      if (quote || !crypto) stamp.classList.add('sr-only');
      cell.append(stamp);
    }
    if (item.lastKnown || quote || stockQuote(price) || price?.feed === 'binance-equity-perp-last') {
      const details = textNode('details', '', 'quote-details');
      details.open = open;
      const clock = crypto && stamp?.matches('time') ? stamp.title.slice(11, 19) : '';
      details.append(textNode('summary', clock ? '报价 ' + clock : '报价详情'));
      const when = textNode('small', item.lastKnown ? '历史参考时间：' : price.feed === 'binance-equity-perp-last' ? '成交时间：' : '报价时间：', 'quote-time');
      if (item.lastKnown && item.history.basis) when.textContent = equityAsOf(item.history);
      else when.append(time || sourceTime(stampTime));
      details.append(when);
      if (!crypto) appendEquityDetails(details, price, item);
      cell.append(details);
    }
    cell.title = item.lastKnown && item.history.basis ? item.history.venue + ' · ' + equityAsOf(item.history) + ' · 不参与警报' :
      stamp?.textContent || (valid ? '监控报价' : '暂无监控报价');
    cell.dataset.column = 'price';
  }

  function renderWatchHead(table, columns, windows) {
    const head = document.createElement('tr');
    marketHead(head, columns, true);
    const monitorColumns = windows.map((window, index) => [window, `change:${index}`]);
    monitorColumns.push(['状态', 'status']);
    for (const [title, key] of monitorColumns) {
      const cell = textNode('th', '');
      cell.scope = 'col';
      cell.dataset.column = key.startsWith('change:') ? 'change' : 'status';
      const button = textNode('button', title, 'sort-button');
      button.type = 'button';
      button.dataset.sort = key;
      cell.append(button);
      cell.setAttribute('aria-sort', state.sort === key ? state.sortDirection === 1 ? 'ascending' : 'descending' : 'none');
      head.insertBefore(cell, head.lastChild);
    }
    table.tHead.replaceChildren(head);
  }

  const watchResultLabels = { observed: '已观察', triggered: '达到阈值 ≠ 已送达', unavailable: '休市或数据不可用', stale: '行情过期或无效', warming_up: '等待历史参考价', invalid_reference: '历史参考价无效', storage_error: '数据存储异常', evaluation_error: '规则评估异常', market_closed: '市场休市 · 不可评估', market_halted: '市场停牌或暂停 · 不可评估', disconnected: '行情连接已断开 · 不可评估', wide_spread: wideSpreadLabel };
  const watchQuoteLabels = { watching: '正在观察', stale: '行情过期或无效', unavailable: '行情暂不可用', market_closed: '市场休市 · 不可评估', market_halted: '市场停牌或暂停 · 不可评估', disconnected: '行情连接已断开 · 不可评估', wide_spread: wideSpreadLabel };

  function updateWatchMonitoring(symbol, cells, windows, snapshot) {
    const { results, quote, spreadStatus, windows: aggregates, keys, pendingWindow } = snapshot;
    for (const [index, window] of windows.entries()) {
      const aggregate = aggregates[index];
      const change = spreadStatus ? undefined : aggregate.change;
      const changeText = !spreadStatus && aggregate.conflict ? '多参考' : typeof change !== 'number' ? '—' : change !== 0 && Math.abs(change) < 0.01 ? `${change > 0 ? '+' : '-'}<0.01%` : `${change > 0 ? '+' : ''}${watchPercent.format(change)}%`;
      const cell = cells.changes[index];
      if (cell.textContent !== changeText) cell.textContent = changeText;
      cell.className = `numeric ${change > 0 ? 'positive' : change < 0 ? 'negative' : ''}`;
      cell.title = spreadStatus || `${window}：${aggregate.conflict ? '参考不一致；' : ''}${aggregate.results.map(result => stockWarmup(result) || watchResultLabels[result.status] || result.status).join(' / ') || '待采集'}`;
    }
    const statuses = spreadStatus ? [] : results.map(result => stockWarmup(result) || watchResultLabels[result.status] || `未知状态（${result.status || '未返回'}）`);
    if (quote) {
      statuses.unshift(spreadStatus || watchQuoteLabels[quote.status] || '观察状态未知');
    }
    if (keys && !keys.size) statuses.push('警报已暂停');
    else if (!keys) statuses.push('仅观察 · 未配置警报');
    if (!spreadStatus && aggregates.some(aggregate => aggregate.conflict)) statuses.push('参考不一致');
    if (pendingWindow) statuses.push('部分窗口待采集');
    const uniqueStatuses = [...new Set(statuses)];
    const statusText = uniqueStatuses.join(' / ') || '待采集';
    const statusCell = cells.status;
    statusCell.className = `row-status${state.statusOffline || quote && quote.status !== 'watching' || aggregates.some(aggregate => aggregate.conflict) || results.some(result => !['observed', 'warming_up'].includes(result.status)) ? ' degraded' : ''}`;
    const historyWindows = spreadStatus ? [] : results.filter(result => result.status === 'warming_up').map(result => result.window).filter((window, index, list) => list.findIndex(other => sameDuration(window, other)) === index);
    const history = historyWindows.length ? `积累历史：${historyWindows.map(window => readableDuration(window).replace(/\s/g, '')).join('、')}` : '';
    const visibleStatuses = uniqueStatuses.filter(text => !['正在观察', '已观察', '等待历史参考价'].includes(text) && !text.startsWith('积累股票历史（需 '));
    const priority = text => {
      if (text.includes('连接已断开')) return 0;
      if (text.includes('停牌或暂停')) return 1;
      if (text.includes('市场休市')) return 2;
      if (text.includes('未知')) return 3;
      if (text.includes('过期') || text.includes('不可用') || text === spreadStatus) return 4;
      if (text.includes('异常') || text.includes('无效')) return 5;
      if (text.includes('达到阈值')) return 6;
      if (text.includes('参考不一致')) return 7;
      return 8;
    };
    visibleStatuses.sort((left, right) => priority(left) - priority(right));
    const compact = [...visibleStatuses, ...(history ? [history] : [])];
    if (!compact.length) compact.push(statuses.includes('已观察') ? '已观察' : quote?.status === 'watching' ? '正在观察' : statusText);
    statusCell.replaceChildren(textNode('span', `${state.statusOffline ? '离线 · 上次：' : ''}${compact[0]}`, 'status-primary'));
    statusCell.append(textNode('span', compact.slice(1).join(' / '), 'status-secondary'));
    statusCell.append(textNode('span', state.statusOffline ? `离线 · 上次：${statusText}` : statusText, 'sr-only'));
    if (cells.state) cells.state.title = statusText;

    if (!board.details && statusCell.classList.contains('degraded')) {
      if (!cells.warning) {
        cells.warning = textNode('button', '', 'quote-warning');
        cells.warning.type = 'button';
        cells.warning.append(boardIcon('M12 7v6m0 3v1M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20', 14));
        cells.asset.querySelector('.coin-title').append(cells.warning);
      }
      cells.warning.title = statusText + ' · 查看监控详情';
      cells.warning.setAttribute('aria-label', symbol + ' ' + cells.warning.title);
    } else if (cells.warning) {
      cells.warning.remove();
      cells.warning = null;
    }
  }

  // Only current DOM rows retain their displayed inputs. Rebuild on navigation, edits or a new session.
  const spotRows = new WeakMap();

  function renderWatchTable(previous) {
    const table = $('#watch-table');
    if (!table || !board) return;
    if (previous) {
      if (state.tab !== 'monitor') return;
      refreshMarketData();
      if (listing()) { finishMarketPage(); return; }
    } else {
      refreshBoardView();
      if (state.tab !== 'monitor' || listing()) return;
    }
    // Only a consecutive live spot poll can take this path. Stock freshness changes with the clock.
    if (previous && coinMarket() && sameFlatRows(previous.watch_quotes, state.lastStatus.watch_quotes) &&
        sameFlatRows(previous.last_results, state.lastStatus.last_results)) {
      finishMarketPage();
      return;
    }
    const focused = document.activeElement;
    const focusSort = focused.closest('#watch-table') ? focused.dataset.sort : undefined;
    const focusRemove = focused.closest('#watch-table') ? focused.dataset.removeSymbol : undefined;
    const focusAction = focused.closest('#watch-table') && focused.dataset.alertSymbol !== undefined ? 'alertSymbol' : undefined;
    const focusSymbol = focusAction ? focused.dataset[focusAction] : undefined;
    const market = state.market;
    const crypto = market === 'binance';
    const columns = crypto ? boardColumns : equityStocks() ? stockColumns : perpetualColumns;
    table.classList.toggle('monitoring', board.details);
    table.caption.hidden = !board.details;
    const sameMarket = table.dataset.market === market;
    const openQuotes = new Set(sameMarket ? [...table.querySelectorAll('.quote-details[open]')].map(details => details.closest('tr').dataset.symbol) : []);
    const focusCell = sameMarket && focused.matches('.quote-details > summary, .quote-warning') ? focused.closest('tr')?.dataset.symbol : undefined;
    table.dataset.market = market;
    const saved = state.baseline?.markets[market] || { symbols: [] };
    const search = $('#watch-search').value.trim().toUpperCase();
    const query = canonicalSymbol(search, market);
    const alerted = board?.scope === 'alerts' ? new Set(state.baseline?.alerts?.filter(a => a.market === market && a.strategies.length).map(a => a.symbol)) : null;
    const matching = saved.symbols.filter(symbol => (!alerted || alerted.has(symbol)) &&
      (!query || symbol.includes(query) || (crypto ? board.meta.get(symbol)?.name : equityNames.get(symbol))?.toUpperCase().includes(search)));
    table.closest('.table-scroll').hidden = saved.symbols.length === 0 || (!matching.length && Boolean(alerted));
    const start = startMarketPage(matching.length);
    const page = () => matching.slice(start, start + pageSize);
    // Sorting needs the whole list. Otherwise aggregate only the symbols that will be drawn.
    const { rows, windows } = watchSnapshot(market, state.sort ? matching : page());
    const draft = symbols(market);
    const draftSymbols = new Set(draft);
    for (const [symbol, row] of rows) {
      row.price = row.quote || row.results.find(r => Number.isFinite(r.price) && r.price > 0);
      row.item = crypto ? coinInfo(board.tickers.get(symbol) || { symbol }) : equityInfo(symbol, row);
    }
    const sortValue = symbol => {
      const { results, quote, spreadStatus, windows: aggregates, price, item } = rows.get(symbol);
      if (state.sort === 'symbol') return symbol;
      if (state.sort === 'status') return spreadStatus || watchQuoteLabels[quote?.status] || results.map(result => watchResultLabels[result.status] || result.status).join(' / ') || '待采集';
      if (state.sort === 'price') return item.lastKnown ?? (Number.isFinite(price?.price) && price.price > 0 ? price.price : undefined);
      if (state.sort.startsWith('change:')) return spreadStatus ? undefined : aggregates[Number(state.sort.split(':')[1])]?.change;
      const value = item[state.sort];
      return typeof value === 'string' || Number.isFinite(value) ? value : undefined;
    };
    if (state.sort) matching.sort((left, right) => {
      const a = sortValue(left), b = sortValue(right);
      if (a === undefined || b === undefined) return a === b ? 0 : a === undefined ? 1 : -1;
      return (typeof a === 'number' ? a - b : String(a).localeCompare(String(b))) * state.sortDirection;
    });
    const visible = page();
    const body = table.tBodies[0];
    const liveSpot = previous && crypto && body.rows.length === visible.length &&
      visible.every((symbol, index) => body.rows[index].dataset.symbol === symbol && spotRows.has(body.rows[index]));
    const fragment = liveSpot ? null : document.createDocumentFragment();
    if (!liveSpot) renderWatchHead(table, columns, windows);
    for (const [offset, symbol] of visible.entries()) {
      const snapshot = rows.get(symbol);
      const { results, quote, keys, item } = snapshot;
      const row = liveSpot ? body.rows[offset] : document.createElement('tr');
      const seen = spotRows.get(row);
      const cells = seen ? seen.cells : marketRow(row, columns, item, start + offset + 1, snapshot);
      if (!seen) {
        const { asset, actions: action } = cells;
        row.dataset.symbol = symbol;
        const pending = !draftSymbols.has(symbol);
        if (pending) asset.querySelector('.coin-title').append(textNode('span', '待移除', 'watch-pending'));
        const { star } = marketActions(action, symbol, true, Boolean(keys), true);
        star.disabled ||= pending;
        cells.changes = windows.map(window => {
          const cell = row.insertBefore(document.createElement('td'), action);
          cell.dataset.column = 'change';
          cell.dataset.label = `${window}涨跌幅`;
          return cell;
        });
        cells.status = row.insertBefore(document.createElement('td'), action);
        cells.status.dataset.column = 'status';
        cells.status.dataset.label = '状态';
        fragment.append(row);
      }
      if (crypto) {
        if (seen) registerCoinHistory(symbol, cells);
        if (seen && sameFlatRecord(seen.quote, quote) && sameFlatRows(seen.results, results)) continue;
        spotRows.set(row, { cells, quote, results, price: snapshot.price });
      }
      if (!seen || Boolean(quote) !== Boolean(seen.quote) || !sameFlatRecord(seen.price, snapshot.price)) {
        fillWatchPrice(cells.price, snapshot, item, openQuotes.has(symbol));
      }
      updateWatchMonitoring(symbol, cells, windows, snapshot);
    }
    if (fragment) body.replaceChildren(fragment);
    finishMarketPage();
    $('#watch-empty').hidden = matching.length > 0;
    $('#watch-empty').textContent = query ? '没有匹配的已保存自选。' : alerted ? '当前市场还没有警报。点击行情行内的铃铛即可设置。' :
      market === 'alpaca' ? '还没有美股自选。输入股票或 ETF 代码，开始监控。' : '还没有自选。点击星标或添加自选，开始监控。';
    const changed = JSON.stringify(draft) !== JSON.stringify(saved.symbols);
    message($('#watch-draft-note'), changed ? '自选草稿已更改；表中仍为服务器已保存列表。保存后应用，未保存的新代码不显示行情。' : '', 'warning');
    if (focused === document.activeElement) return;
    if (focusCell !== undefined) {
      const selector = focused.matches('.quote-warning') ? '.quote-warning' : '.quote-details > summary';
      [...table.querySelectorAll('tbody tr[data-symbol]')].find(row => row.dataset.symbol === focusCell)?.querySelector(selector)?.focus({ preventScroll: true });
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
    if (alertMutationBlocked()) return;
    const notice = $(`#${market}-symbol-message`);
    if (JSON.stringify(symbols(market)) !== JSON.stringify(state.baseline.markets[market].symbols)) {
      message(notice, '此市场完整列表有未保存草稿；请先保存或放弃列表编辑，再即时添加或移除。其他警报和通知渠道草稿不受影响。', 'warning');
      return;
    }
    const baseline = state.baseline;
    const keep = alert => alert.market !== market || wanted.includes(alert.symbol);
    return saveVerified({
      path: '/api/watchlist', payload: { market, symbols: wanted }, notice, scope: 'watchlist',
      changes: {
        markets: { ...baseline.markets, [market]: { symbols: wanted } },
        alerts: baseline.alerts.filter(keep)
      },
      progress: '正在保存观察列表并读回核对…',
      saved() {
        $(`#${market}-symbols`).value = state.baseline.markets[market].symbols.join('\n');
        if (input) input.value = '';
        for (const alert of baseline.alerts) {
          if (!keep(alert)) state.alertDrafts.delete(alertKey(market, alert.symbol));
        }
        if (input && state.tab === 'monitor' && market === state.market) {
          board.scope = 'watch';
          board.page = Math.floor((wanted.length - 1) / pageSize);
          $('#watch-search').value = '';
          showWatchTools(false);
        }
        window.setTimeout(() => { if (notice.classList.contains('success')) notice.hidden = true; }, 2400);
        return '自选已保存并核对。';
      },
      failure(error) {
        if (error.status === 409) return '配置已变化；本地草稿仍保留，请重新载入后检查，不会自动覆盖。';
        return state.conflict ? '观察保存结果未能核对；请重新载入确认，暂不重复提交。本地草稿仍保留。' :
          '观察列表未保存，请检查代码、数量或访问权限；输入与草稿仍保留。';
      }
    });
  }

  function renderDraftSymbols(drafts) {
    for (const market of markets) {
      const list = $(`#${market}-draft-symbols`);
      if (!list) continue;
      const fragment = document.createDocumentFragment();
      const saved = new Set(state.baseline?.markets[market].symbols);
      for (const symbol of drafts[market].symbols) {
        if (saved.has(symbol)) continue;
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
  function mountConditions() {
    for (const list of [$('#alert-conditions'), $('#template-conditions')]) {
      const changed = event => {
        const card = event.target.closest('.strategy-card');
        if (card) syncConditionSummary(card);
        updateFormState();
      };
      list.addEventListener('input', changed);
      list.addEventListener('change', changed);
      list.addEventListener('click', event => {
        const action = event.target.closest('[data-action]');
        const card = action?.closest('.strategy-card');
        if (!card || state.sectionBusy) return;
        if (action.dataset.action === 'toggle-edit') {
          const editor = card.querySelector('[data-role="strategy-editor"]');
          editor.hidden = !editor.hidden;
          action.textContent = editor.hidden ? '设置' : '收起';
          action.setAttribute('aria-expanded', String(!editor.hidden));
          syncConditionSummary(card);
        } else if (action.dataset.action === 'remove-strategy') {
          card.remove();
          renumberConditions(list);
          if (list.id === 'alert-conditions' && state.alertEditor?.current === card) {
            state.alertEditor.current = list.querySelector('.condition-card');
            if (state.alertEditor.current) syncQuickChoice(state.alertEditor.current);
          }
          updateFormState();
        }
      });
    }
  }

  function readStrategy(card) {
    const strategy = {};
    for (const name of strategyFields) {
      const value = card.querySelector(`[data-field="${name}"]`).value;
      if (strategySchema[name] === 'number') {
        const numeric = numericText(value, name === 'threshold_percent');
        strategy[name] = numeric === null ? NaN : Number(numeric);
      } else {
        strategy[name] = strategySchema[name] === 'duration' ? canonicalDuration(value) ?? value : value;
      }
    }
    return strategy;
  }

  function readConditions(kind) {
    return [...$(`#${kind}-conditions`).querySelectorAll('.strategy-card')].map(card => ({
      ...readStrategy(card), webhook_id: card.querySelector('[data-field="webhook_id"]').value,
      ...(kind === 'alert' && card.dataset.paused && { paused: true })
    }));
  }

  function createConditionCard(strategy) {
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
    for (const name of durationFields) enhanceDuration(card.querySelector(`[data-field="${name}"]`), name);
    return card;
  }

  function configureDirections(card) {
    const select = card.querySelector('[data-field="direction"]');
    const group = textNode('div', '', 'direction-options');
    group.setAttribute('role', 'group');
    group.setAttribute('aria-label', '触发方向');
    for (const [value, label] of [['up','上涨'], ['down','下跌'], ['both','双向']]) {
      const button = textNode('button', label, 'preset-button');
      button.type = 'button';
      button.dataset.direction = value;
      button.addEventListener('click', () => {
        select.value = value;
        select.dispatchEvent(new Event('change', { bubbles: true }));
      });
      group.append(button);
    }
    select.hidden = true;
    select.after(group);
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
    const custom = !card.querySelector('.duration-editor').hidden;
    card.querySelector('[data-custom-window]')?.setAttribute('aria-pressed', String(custom));
    for (const preset of card.querySelectorAll('[data-window-preset]')) {
      preset.setAttribute('aria-pressed', String(!custom && sameDuration(rawWindow, preset.dataset.windowPreset)));
    }
    const dir = dirSelect?.value || 'both';
    for (const b of card.querySelectorAll('[data-direction]')) b.setAttribute('aria-pressed', String(dir === b.dataset.direction));
    if (card === state.alertEditor?.current) syncQuickChoice(card);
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
      pillMove.classList.toggle('positive', dir === 'up');
      pillMove.classList.toggle('negative', dir === 'down');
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
    for (const kind of ['alert', 'template']) {
      const count = $(`#${kind}-conditions`).querySelectorAll('.strategy-card').length;
      $(`#${kind}-conditions-empty`).hidden = count > 0;
      const add = $(`#add-${kind}-condition`);
      add.disabled = count >= 10;
      add.textContent = add.disabled ? '＋ 添加条件（已达 10 条上限）' : '＋ 添加条件';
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

  function addCondition(kind, strategy, startExpanded) {
    const template = kind === 'template';
    const container = $(`#${kind}-conditions`);
    const cards = [...container.querySelectorAll('.strategy-card')];
    if (cards.length >= 10) return;
    const values = strategy || { id: nextAlertId(cards.map(readStrategy)), window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: '' };
    const card = createConditionCard(values);
    card.classList.add('condition-card');
    container.append(card);
    configureDirections(card);
    card.querySelector('.duration-editor').hidden = [...card.querySelectorAll('[data-window-preset]')].some(b => sameDuration(values.window, b.dataset.windowPreset));
    if (!template && values.paused) {
      card.dataset.paused = 'true';
      card.querySelector('.strategy-heading-title-row').append(textNode('span', '已暂停', 'badge'));
    }
    if (!template && startExpanded) state.alertEditor.current = card;
    card.querySelector('[data-role="strategy-title"]').textContent = `条件 ${cards.length + 1}`;

    const select = document.createElement('select');
    select.dataset.field = 'webhook_id';
    select.id = `${kind}-target-${++state.strategySerial}`;
    const label = textNode('label', template ? '通知渠道（可选）' : '通知渠道');
    label.htmlFor = select.id;
    fillChannelOptions(select, values.webhook_id || (template ? '' : defaultChannel()), template ? '套用时选择默认渠道' : '选择通知渠道');
    const field = textNode('div', '', 'field'); field.append(label, select);
    const targetSlot = card.querySelector('[data-role="target-slot"]');
    if (targetSlot) targetSlot.append(field); else card.append(field);

    const toggleBtn = card.querySelector('[data-action="toggle-edit"]');
    const editor = card.querySelector('[data-role="strategy-editor"]');
    if (toggleBtn) toggleBtn.hidden = false;
    toggleBtn.setAttribute('aria-expanded', String(startExpanded));
    if (editor) {
      editor.hidden = !startExpanded;
      if (toggleBtn) toggleBtn.textContent = startExpanded ? '收起' : '设置';
    }

    syncConditionSummary(card);
    syncConditionState();
    if (startExpanded && !card.closest('[hidden]')) card.scrollIntoView?.({ block: 'nearest' });
  }
  function mountTemplates() {
    $('#manage-templates').addEventListener('click', openTemplateManager);
    $('#close-template-manager').addEventListener('click', closeTemplateManager);
    $('#add-template-button')?.addEventListener('click', () => openTemplateDialog(null));
    $('#close-template-dialog')?.addEventListener('click', closeTemplateDialog);
    $('#add-template-condition')?.addEventListener('click', () => addCondition('template', null, true));
    $('#confirm-template-btn')?.addEventListener('click', confirmTemplateEdit);
    $('#template-name-input')?.addEventListener('input', updateFormState);
    $('#template-list')?.addEventListener('click', event => {
      const editBtn = event.target.closest('[data-edit-template]');
      if (editBtn) { openTemplateDialog(editBtn.dataset.editTemplate); return; }
      const delBtn = event.target.closest('[data-remove-template]');
      if (delBtn) { removeTemplate(delBtn.dataset.removeTemplate); return; }
    });
  }

  function openTemplateManager() {
    if (alertMutationBlocked()) return;
    renderTemplates();
    message($('#templates-message'), '');
    $('#strategies-panel').hidden = false;
    rememberView();
    syncDrawers();
    $('#close-template-manager').focus();
  }

  function closeTemplateManager() {
    if (state.sectionBusy) return;
    $('#strategies-panel').hidden = true;
    rememberView();
    syncDrawers();
    $(state.alertEditor ? '#manage-templates' : '#tab-strategies')?.focus({ preventScroll: true });
  }

  const newTemplateId = () => `tpl_${window.crypto.randomUUID().replace(/-/g, '').slice(0, 16)}`;

  function renderTemplates() {
    const list = $('#template-list');
    if (!list) return;
    list.replaceChildren();
    const templates = availableTemplates();
    $('#template-count').textContent = templates.length;
    if ($('#templates-empty')) $('#templates-empty').hidden = templates.length > 0;
    for (const tpl of templates) {
      const card = textNode('article', '', 'template-card template-columns');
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
          const line = textNode('div', '', 'template-condition-pill');
          line.append(textNode('span', readableDuration(s.window)),
            textNode('span', `${dirText} ≥ ${s.threshold_percent}%`, s.direction === 'up' ? 'positive' : s.direction === 'down' ? 'negative' : ''),
            textNode('span', target ? target.name : '套用时选择', 'muted'));
          body.append(line);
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
    return state.baseline?.templates || [];
  }

  function openTemplateDialog(templateId = null) {
    if (alertMutationBlocked()) return;
    state.templateEditor = templateId;
    const tpl = templateId ? availableTemplates().find(t => t.id === templateId) : null;
    const edit = state.templateEdits.get(templateId || '__new__');
    $('#template-dialog-title').textContent = tpl ? '编辑警报模板' : '新增警报模板';
    $('#template-name-input').value = edit ? edit.name : tpl ? tpl.name : '';
    $('#template-conditions').replaceChildren();
    if (edit) {
      $('#template-conditions').append(...edit.nodes);
    } else if (tpl && tpl.strategies.length > 0) {
      tpl.strategies.forEach((strat) => addCondition('template', strat, false));
    } else {
      addCondition('template', null, true);
    }
    syncConditionState();
    $('#template-dialog').hidden = false;
    state.templateEditorInitial = edit ? edit.initial : templateEditorFingerprint();
    syncDrawers();
    message($('#template-message'), '');
    $('#template-name-input').focus();
  }

  function templateEditorFingerprint() {
    return JSON.stringify([$('#template-name-input').value, [...$('#template-conditions').querySelectorAll('input,select,textarea')].map(input => [input.dataset.field || input.id, input.value])]);
  }

  function closeTemplateDialog(force = false) {
    if (force !== true && state.sectionBusy) return;
    if (force !== true && !$('#template-dialog').hidden) {
      state.templateEdits.set(state.templateEditor || '__new__', { name: $('#template-name-input').value, nodes: [...$('#template-conditions').children], initial: state.templateEditorInitial, dirty: templateEditorFingerprint() !== state.templateEditorInitial });
    }
    $('#template-dialog').hidden = true;
    syncDrawers();
    $('#close-template-manager').focus({ preventScroll: true });
    state.templateEditor = null;
    updateFormState();
  }

  function confirmTemplateEdit() {
    if (alertMutationBlocked()) return;
    const name = $('#template-name-input').value.trim();
    if (!name || name.length > 80) {
      message($('#template-message'), '模板名称须填写 1–80 个字符。', 'error');
      $('#template-name-input').focus();
      return;
    }
    const strategies = readConditions('template');
    const channelsValid = strategies.every(rule => !rule.webhook_id ||
      state.baseline.webhooks.some(target => target.id === rule.webhook_id && target.configured));
    if (!strategies.length || !validConditions(strategies) || !channelsValid) {
      message($('#template-message'), '请检查条件参数：窗口 1m–30d、正百分比，并选择已配置的通知目标（或留空）。', 'error');
      return;
    }
    const id = state.templateEditor || newTemplateId();
    const newTpl = { id, name, strategies };
    const templates = availableTemplates();
    if (!state.templateEditor && templates.length >= 30) {
      message($('#template-message'), '最多支持 30 个模板。', 'error');
      return;
    }
    const payload = state.templateEditor ? templates.map(t => t.id === id ? newTpl : t) : [...templates, newTpl];
    saveTemplates(payload, $('#template-message'), () => {
      state.templateEdits.delete(state.templateEditor || '__new__');
      closeTemplateDialog(true);
      message($('#templates-message'), `模板「${name}」已保存。`, 'success');
    });
  }

  function removeTemplate(templateId) {
    if (alertMutationBlocked()) return;
    const tpl = availableTemplates().find(t => t.id === templateId);
    if (!tpl || !window.confirm(`确认删除警报模板「${tpl.name}」？已应用此模板的标的不受影响。`)) return;
    saveTemplates(availableTemplates().filter(t => t.id !== templateId), $('#templates-message'), () => state.templateEdits.delete(templateId));
  }

  function saveTemplates(payload, notice, done) {
    return saveVerified({
      path: '/api/alert-templates', payload: { templates: payload }, changes: { templates: payload }, notice,
      saved() {
        renderTemplates();
        if (state.alertEditor) fillTemplatePicker();
        done();
      }
    });
  }
  function mountWebhooks() {
    $('#add-endpoint').addEventListener('click', () => { if (!state.sectionBusy && endpointCards().length < 20) { addEndpointCard({ id: window.crypto.randomUUID(), name: '', configured: false }, true); endpointState(); } });
    $('#save-endpoints').addEventListener('click', saveEndpoints);
    $('#configuration-slot').addEventListener('click', event => {
      const more = event.target.closest('.endpoint-more');
      for (const menu of document.querySelectorAll('.endpoint-menu[open]')) {
        if (!menu.contains(more)) menu.open = false;
      }
    });
    $('#endpoint-list').addEventListener('keydown', event => {
      const menu = event.target.closest('.endpoint-menu[open]');
      if (menu && event.key === 'Escape') {
        menu.open = false;
        menu.querySelector('summary').focus();
      }
    });
  }

  function fillChannelOptions(select, value, placeholder) {
    select.replaceChildren(new Option(placeholder, ''));
    for (const target of state.baseline.webhooks) {
      const opt = new Option(target.name + (target.configured ? '' : '（未配置地址）'), target.id);
      opt.disabled = !target.configured;
      select.add(opt);
    }
    select.value = value || '';
    if (select.selectedIndex === -1) select.value = '';
  }

  function defaultChannel() {
    const configured = state.baseline.webhooks.filter(w => w.configured);
    return state.baseline.default_webhook_id || (configured.length === 1 ? configured[0].id : '');
  }

  function endpointCards() { return [...$('#endpoint-list').querySelectorAll('.endpoint-card')]; }
  function readChannel(card, id) {
    const value = name => card.querySelector(`[data-endpoint-field="${name}"]`).value;
    return { id, name: value('name'), url: value('url'), headers: value('headers') };
  }
  function endpointDraft() {
    return endpointCards().map(card => readChannel(card, card.dataset.endpointId));
  }
  function endpointState() {
    if (!state.baseline || !$('#endpoint-list')) return;
    const draft = endpointDraft();
    $('#no-endpoints').hidden = draft.length > 0;
    $('#endpoint-count').textContent = draft.length;
    const saved = state.baseline.webhooks.map(target => ({ id: target.id, name: target.name, url: '', headers: '' }));
    state.endpointDirty = JSON.stringify(draft) !== JSON.stringify(saved);
    const openEditors = $('#endpoint-list').querySelectorAll('.endpoint-card-editor:not([hidden])').length;
    $('#save-endpoints').hidden = !state.endpointDirty || openEditors > 0;
    $('#save-endpoints').disabled = !state.endpointDirty || state.pending || state.conflict || state.webhookTesting;
    $('#add-endpoint').disabled = draft.length >= 20 || state.pending || state.conflict;
    for (const card of endpointCards()) {
      const target = state.baseline.webhooks.find(item => item.id === card.dataset.endpointId);
      const record = state.endpointTests.get(card.dataset.endpointId);
      const save = card.querySelector('[data-channel-save]');
      save.disabled = $('#save-endpoints').disabled;
      save.textContent = openEditors > 1 ? '保存全部更改' : '保存渠道';
      card.querySelector('[data-remove-endpoint]').disabled = Boolean(target && state.endpointDirty);
      card.querySelector('[data-test-endpoint]').disabled = !target?.configured || state.endpointDirty || state.dirty || hasIndependentDrafts() || state.pending || state.loading || state.conflict || state.webhookTesting || record?.busy === true || record?.blocked === true;
      for (const control of card.querySelectorAll('input,textarea,[data-channel-cancel]')) control.disabled = state.pending || state.webhookTesting;
    }
  }
  function addChannelFields(editor, target) {
    for (const [name, label, tag] of [['name', '渠道名称', 'input'], ['url', '替换 HTTPS 地址（留空保留）', 'input'], ['headers', target.configured ? '替换认证请求头 JSON（留空保留）' : '请求头 JSON（可选）', 'textarea']]) {
      const field = textNode('div', '', 'field'); const input = document.createElement(tag);
      input.dataset.endpointField = name; input.id = `endpoint-${++state.strategySerial}-${name}`;
      input.autocomplete = 'off'; input.spellcheck = false;
      if (tag === 'input') input.type = name === 'url' ? 'password' : 'text';
      input.value = name === 'name' ? target.name : '';
      if (name === 'url') input.placeholder = target.configured ? '已保存；留空不变，填写则替换' : '粘贴 HTTPS Webhook 地址';
      const caption = textNode('label', name === 'url' && !target.configured ? 'Webhook 地址（HTTPS）' : label); caption.htmlFor = input.id; field.append(caption, input);
      if (name === 'headers') { const details = document.createElement('details'); details.append(textNode('summary', '高级设置 · 认证请求头'), field); editor.append(details); } else editor.append(field);
    }
  }

  function addEndpointCard(target, isNew = false) {
    const card = textNode('article', '', 'endpoint-card'); card.dataset.endpointId = target.id;

    const summary = textNode('div', '', 'endpoint-card-summary endpoint-columns');
    const header = textNode('div', '', 'endpoint-card-header');
    const title = textNode('div', '', 'endpoint-card-title');
    const nameText = textNode('span', target.name || '新渠道', 'endpoint-name-text');
    title.append(nameText);
    const saved = textNode('span', target.configured ? '已配置' : '未配置', `badge ${target.configured ? 'success' : ''}`);
    saved.dataset.endpointSaved = '';
    header.append(title, saved);

    const meta = textNode('div', '', 'endpoint-card-meta');
    meta.append(textNode('span', 'HTTPS Webhook', 'endpoint-meta-item endpoint-technical'));
    meta.append(textNode('span', target.configured ? '安全地址已保存（不回显）' : '待配置有效 HTTPS URL', 'endpoint-meta-item endpoint-technical endpoint-address-state'));
    meta.append(textNode('span', target.headers_configured ? '包含认证请求头' : '默认请求头', 'endpoint-meta-item endpoint-auth-state endpoint-technical'));
    meta.append(textNode('span', '0 个条件', 'endpoint-meta-item endpoint-alert-count'));

    const menu = document.createElement('details');
    menu.className = 'endpoint-menu';
    const more = textNode('summary', '⋯', 'endpoint-more');
    more.setAttribute('aria-label', `${target.name || '新渠道'}的操作`);
    const controls = textNode('div', '', 'endpoint-card-actions');
    menu.append(more, controls);
    menu.addEventListener('toggle', () => {
      if (menu.open) menu.classList.toggle('above', more.getBoundingClientRect().bottom + 188 > window.innerHeight && more.getBoundingClientRect().top > 188);
    });
    const editToggle = textNode('button', '修改', 'button secondary'); editToggle.type = 'button'; editToggle.dataset.editEndpoint = target.id;
    const test = textNode('button', '发送一次测试', 'button secondary'); test.type = 'button'; test.dataset.testEndpoint = target.id;
    const refresh = textNode('button', '刷新测试状态', 'button secondary'); refresh.type = 'button'; refresh.dataset.refreshEndpoint = target.id;
    const remove = textNode('button', '删除渠道', 'button quiet danger-text'); remove.type = 'button'; remove.dataset.removeEndpoint = target.id;
    controls.append(editToggle, test, refresh, remove);

    const result = textNode('p', '尚无测试状态；测试可能触发电话或费用。', 'notice'); result.dataset.endpointResult = ''; result.setAttribute('role', 'status'); result.setAttribute('aria-live', 'polite');
    result.hidden = true;
    summary.append(header, meta, menu, result);
    card.append(summary);

    const editor = textNode('div', '', 'endpoint-card-editor');
    editor.hidden = !isNew && target.configured;
    editToggle.textContent = editor.hidden ? '编辑' : '收起';
    editToggle.setAttribute('aria-expanded', String(!editor.hidden));

    addChannelFields(editor, target);
    const closeRow = textNode('div', '', 'runtime-line');
    const cancel = textNode('button', '取消', 'button quiet');
    cancel.type = 'button';
    cancel.dataset.channelCancel = '';
    cancel.addEventListener('click', () => {
      if (isNew) card.remove();
      else {
        editor.hidden = true;
        for (const field of editor.querySelectorAll('[data-endpoint-field]')) field.value = field.dataset.endpointField === 'name' ? target.name : '';
        nameText.textContent = target.name;
        editToggle.textContent = '编辑';
        editToggle.setAttribute('aria-expanded', 'false');
      }
      endpointState();
      updateFormState();
      (isNew ? $('#add-endpoint') : more).focus();
    });
    const doneBtn = textNode('button', '保存更改', 'button primary');
    doneBtn.type = 'button';
    doneBtn.dataset.channelSave = '';
    doneBtn.addEventListener('click', saveEndpoints);
    closeRow.append(cancel, doneBtn);
    editor.append(closeRow);
    card.append(editor);

    editToggle.addEventListener('click', () => {
      editor.hidden = !editor.hidden;
      editToggle.textContent = editor.hidden ? '编辑' : '收起';
      editToggle.setAttribute('aria-expanded', String(!editor.hidden));
      if (!editor.hidden) card.querySelector('[data-endpoint-field="name"]').focus();
      endpointState();
    });
    card.addEventListener('input', () => {
      endpointState(); updateFormState();
      nameText.textContent = card.querySelector('[data-endpoint-field="name"]').value.trim() || '新渠道';
    });
    test.addEventListener('click', () => testEndpoint(target.id));
    refresh.addEventListener('click', () => refreshEndpoint(target.id));
    remove.addEventListener('click', () => {
      if (state.sectionBusy || state.webhookTesting) return;
      if (isNew) return cancel.click();
      if (state.endpointDirty || alertMutationBlocked()) return;
      if ([...state.baseline.alerts, ...availableTemplates()].some(item => item.strategies.some(strategy => strategy.webhook_id === target.id))) {
        message($('#endpoints-message'), '此渠道仍被警报或模板使用，请先更换对应的通知渠道。', 'error');
        return;
      }
      const extra = state.baseline.default_webhook_id === target.id ? '默认渠道也会清空。' : '';
      if (!window.confirm(`删除通知渠道「${target.name}」及其认证信息？${extra}`)) return;
      const payload = channelPayload(endpointDraft().filter(d => d.id !== target.id), $('#endpoints-message'));
      if (payload) persistChannels(payload, $('#endpoints-message'));
    });
    $('#endpoint-list').append(card);
    if (isNew) card.querySelector('input').focus();
    return card;
  }
  function renderEndpoints() {
    $('#endpoint-list').replaceChildren(); state.endpointDirty = false; state.endpointTests.clear();
    state.baseline.webhooks.forEach(target => addEndpointCard(target)); endpointState();
  }
  function endpointResult(id, text, kind = '') {
    const card = endpointCards().find(card => card.dataset.endpointId === id);
    if (card) message(card.querySelector('[data-endpoint-result]'),text,kind);
  }
  function saveEndpoints() {
    endpointState();
    if ($('#save-endpoints').disabled) return;
    const notice = $('#endpoints-message');
    const payload = channelPayload(endpointDraft(), notice);
    if (payload) return persistChannels(payload, notice);
  }

  function channelPayload(drafts, notice) {
    const baseline = state.baseline;
    const payload = [];
    for (const draft of drafts) {
      const name = draft.name.trim();
      if (!name || name.length > 80) { message(notice,'每个通知渠道须填写 1–80 字的名称。','error'); return; }
      const target = { id: draft.id, name };
      if (draft.url) {
        let url; try { url = new URL(draft.url); } catch {}
        if (!url || url.protocol !== 'https:' || !url.hostname || url.username || url.password || url.hash) { message(notice,'通知地址必须为 HTTPS，且不能包含用户信息或片段。','error'); return; }
        target.url = draft.url;
      } else if (!baseline.webhooks.some(item => item.id === draft.id)) { message(notice,'新通知渠道必须填写 HTTPS 地址。','error'); return; }
      if (draft.headers.trim()) {
        let headers; try { headers = JSON.parse(draft.headers); } catch {}
        if (!headers || Array.isArray(headers) || typeof headers !== 'object' || Object.entries(headers).some(([key,value]) => !/^[!#$%&'*+.^_`|~A-Za-z0-9-]+$/.test(key) || typeof value !== 'string' || /[\r\n]/.test(value))) { message(notice,'请求头须为合法名称与字符串值的 JSON 对象，不允许换行。','error'); return; }
        target.headers = headers;
      }
      payload.push(target);
    }
    return payload;
  }

  function persistChannels(payload, notice, done) {
    const baseline = state.baseline;
    const currentDefault = $('#default-channel').value;
    const default_webhook_id = payload.some(item => item.id === baseline.default_webhook_id) ? baseline.default_webhook_id : '';
    const webhooks = payload.map(target => {
      const saved = baseline.webhooks.find(item => item.id === target.id);
      return {
        id: target.id, name: target.name, configured: Boolean(target.url || saved?.configured),
        headers_configured: Boolean(target.headers || saved?.headers_configured)
      };
    });
    return saveVerified({
      path: '/api/webhooks', payload: { webhooks: payload }, changes: { default_webhook_id, webhooks }, notice,
      onAccepted() {
        for (const field of document.querySelectorAll('[data-endpoint-field="url"],[data-endpoint-field="headers"]')) field.value = '';
      },
      saved() {
        fillChannelOptions($('#default-channel'), currentDefault, '自动选择唯一可用渠道');
        renderEndpoints();
        updateView();
        done?.();
      }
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

  function renderEndpointCounts() {
    const counts = new Map();
    for (const alert of state.baseline.alerts) {
      for (const rule of alert.strategies) counts.set(rule.webhook_id, (counts.get(rule.webhook_id) || 0) + 1);
    }
    for (const card of endpointCards()) {
      card.querySelector('.endpoint-alert-count').textContent = (counts.get(card.dataset.endpointId) || 0) + ' 条警报';
    }
  }
  function syncDrawers() {
    const dialogs = [...document.querySelectorAll('#configuration-slot > [role="dialog"]')];
    const top = dialogs.filter(el => !el.hidden).at(-1);
    for (const el of document.querySelectorAll('.topbar, .page-heading, #configuration-slot > *')) {
      el.inert = Boolean(top && el !== top);
    }
    $('.section-nav').inert = $('.status-tools').inert = Boolean(top);
  }

  function mountDrawers() {
    for (const [id, close] of [['alert-dialog', closeAlertDialog], ['strategies-panel', closeTemplateManager], ['template-dialog', closeTemplateDialog]]) {
      const panel = document.getElementById(id);
      panel.addEventListener('click', event => {
        if (event.target === panel) close();
      });
      panel.addEventListener('keydown', event => {
        if (event.key === 'Escape') { event.preventDefault(); close(); return; }
        if (event.key !== 'Tab') return;
        const controls = [...panel.querySelectorAll('button, input, select, textarea, summary')].filter(el => !el.matches(':disabled') && el.getClientRects().length);
        const next = event.shiftKey ? controls.at(-1) : controls[0];
        if (event.target === (event.shiftKey ? controls[0] : controls.at(-1))) {
          event.preventDefault();
          next?.focus();
        }
      });
    }
    $('#add-alert-condition').addEventListener('click', () => addCondition('alert', null, true));
    $('#save-symbol-alerts').addEventListener('click', saveSymbolAlerts);
    $('#clear-symbol-alerts')?.addEventListener('click', clearCurrentSymbolAlerts);
    $('#apply-template-btn')?.addEventListener('click', applySelectedTemplate);
    $('#apply-template-select')?.addEventListener('change', () => {
      if ($('#apply-template-select')?.value) applySelectedTemplate();
    });
    $('#close-alert-dialog').addEventListener('click', closeAlertDialog);
    $('#save-as-template').addEventListener('change', () => {
      $('#alert-template-field').hidden = !$('#save-as-template').checked;
      if ($('#save-as-template').checked) $('#alert-template-name').focus();
      updateFormState();
    });
    $('.quick-presets').addEventListener('click', event => {
      const quick = event.target.closest('[data-quick]')?.dataset.quick;
      if (!quick || !state.alertEditor || alertMutationBlocked()) return;
      const card = activeCondition();
      if (!card) return;
      if (card.querySelector('.strategy-editor').hidden) card.querySelector('[data-action="toggle-edit"]').click();
      if (quick !== 'custom') {
        const short = quick === 'short';
        card.querySelector(`[data-window-preset="${short ? '5m' : '1h'}"]`).click();
        card.querySelector('[data-field="threshold_percent"]').value = short ? '2' : '5';
        card.querySelector('[data-field="direction"]').value = 'both';
        syncConditionSummary(card);
        updateFormState();
      } else {
        for (const b of document.querySelectorAll('[data-quick]')) b.setAttribute('aria-pressed', String(b.dataset.quick === quick));
        card.querySelector('[data-field="threshold_percent"]').focus();
      }
      $('#apply-template-select').value = '';
    });
    $('#alert-conditions').addEventListener('focusin', event => {
      const card = event.target.closest('.condition-card');
      if (card && state.alertEditor) {
        state.alertEditor.current = card;
        syncQuickChoice(card);
      }
    });
    $('#choose-connection').addEventListener('click', () => {
      if (alertMutationBlocked()) return;
      if (state.endpointDirty) {
        message($('#alert-message'), '通知渠道还有未保存的更改，请先在设置中保存或放弃更改。', 'warning');
        return;
      }
      if ($('#inline-channel').hidden) {
        const fields = $('#inline-channel-fields');
        fields.replaceChildren();
        addChannelFields(fields, { name: '' });
        $('#inline-channel').hidden = false;
        $('#choose-connection').setAttribute('aria-expanded', 'true');
        $('#save-symbol-alerts').disabled = true;
        message($('#alert-message'), '');
      }
      $('#inline-channel-fields input').focus({ preventScroll: true });
      $('#inline-channel').scrollIntoView?.({ block: 'nearest' });
    });
    $('#cancel-inline-channel').addEventListener('click', () => {
      hideInlineChannel();
      $('#choose-connection').focus();
    });
    $('#save-inline-channel').addEventListener('click', saveInlineChannel);
  }

  function activeCondition() {
    if (state.alertEditor.current?.isConnected) return state.alertEditor.current;
    if (!$('#alert-conditions .condition-card')) addCondition('alert', null, true);
    return $('#alert-conditions .condition-card');
  }

  function syncQuickChoice(card) {
    const strategy = readStrategy(card);
    const preset = strategy.direction !== 'both' ? 'custom' :
      sameDuration(strategy.window, '5m') && strategy.threshold_percent === 2 ? 'short' :
      sameDuration(strategy.window, '1h') && strategy.threshold_percent === 5 ? 'large' : 'custom';
    for (const button of document.querySelectorAll('[data-quick]')) button.setAttribute('aria-pressed', String(button.dataset.quick === preset));
  }

  function fillTemplatePicker() {
    const select = $('#apply-template-select');
    select.replaceChildren(new Option('我的模板 · 选择后替换当前条件', ''));
    for (const tpl of availableTemplates().filter(item => item.strategies.length)) select.add(new Option(`${tpl.name} (${tpl.strategies.length}个条件)`, tpl.id));
    select.value = findMatchingTemplate(readConditions('alert'))?.id || '';
    $('#saved-template-picker').hidden = select.length < 2;
  }

  function hideInlineChannel() {
    $('#inline-channel-fields').replaceChildren();
    $('#inline-channel').hidden = true;
    $('#choose-connection').setAttribute('aria-expanded', 'false');
    $('#save-symbol-alerts').disabled = alertMutationBlocked();
  }

  async function saveInlineChannel() {
    if (alertMutationBlocked() || state.endpointDirty || $('#inline-channel').hidden) return;
    const id = window.crypto.randomUUID();
    const notice = $('#alert-message');
    const baseline = state.baseline;
    const payload = channelPayload([...endpointDraft(), readChannel($('#inline-channel-fields'), id)], notice);
    if (!payload) return;
    await persistChannels(payload, notice, () => {
      hideInlineChannel();
      const selected = activeCondition();
      for (const card of document.querySelectorAll('#alert-conditions .condition-card')) {
        const select = card.querySelector('[data-field="webhook_id"]');
        fillChannelOptions(select, card === selected || !select.value ? id : select.value, '选择通知渠道');
        syncConditionSummary(card);
      }
      $('#alert-target-guidance').hidden = true;
      $('#choose-connection').disabled = baseline.webhooks.length + 1 >= 20;
    });
  }

  function alertPrice(market, symbol) {
    const ticker = market === 'binance' && board.items.find(item => item.symbol === symbol);
    const quote = state.lastStatus?.watch_quotes?.find(item => item.market === market && item.symbol === symbol);
    const price = ticker?.price || quote?.price;
    if (!(price > 0)) return '等待报价';
    const label = ticker ? board.failed ? '上次报价' : '现价' : '参考报价';
    return `${label} ${displayNumber(price, market === 'binance' || equityFutures() ? ' USDT' : ' USD')}`;
  }

  function findMatchingTemplate(strategies) {
    if (!strategies || strategies.length === 0) return null;
    return availableTemplates().find(tpl => sameConditions(tpl.strategies, strategies, { matchTemplate: true })) || null;
  }

  function openAlertDialog(market, symbol, fromBoard = false, strategyId = '') {
    if (alertMutationBlocked()) return;
    const add = !state.baseline.markets[market]?.symbols.includes(symbol);
    if (add && !fromBoard) return;
    state.alertEditor = { market, symbol, add, trigger: document.activeElement };
    const saved = alertGroup({ market, symbol }).strategies;
    const existing = state.alertDrafts.get(alertKey(market, symbol)) || saved;
    $('#alert-conditions').replaceChildren();
    existing.forEach((rule, i) => addCondition('alert', rule, strategyId ? rule.id === strategyId : !i));
    if (!existing.length && !saved.length) {
      addCondition('alert', null, true);
      state.alertEditor.example = JSON.stringify(readConditions('alert'));
    }
    const title = market === 'binance' ? symbol.replace(/USDT$/, '/USDT') : symbol;
    $('#alert-dialog-title').replaceChildren(textNode('span', marketLabels[market], 'alert-market'), `${title} 警报`);
    $('#alert-scope').textContent = add ? '保存后加入自选' : saved.length ? '编辑标的警报' : '新建警报';
    $('#alert-price').textContent = alertPrice(market, symbol);
    $('#alert-mode').textContent = state.baseline.dry_run ? '安全演练' : '正式通知';
    $('#alert-mode').classList.toggle('danger-text', !state.baseline.dry_run);
    $('#save-symbol-alerts').textContent = '保存警报';
    $('#save-as-template').checked = false;
    $('#alert-template-field').hidden = true;
    $('#alert-template-name').value = '';
    $('#alert-target-guidance').hidden = state.baseline.webhooks.some(target => target.configured);
    $('#choose-connection').disabled = state.baseline.webhooks.length >= 20;
    $('#clear-symbol-alerts').hidden = !saved.length;
    hideInlineChannel();
    syncConditionState();
    fillTemplatePicker();
    $('#alert-dialog').hidden = false;
    syncDrawers();
    message($('#alert-message'), '');
    $('#close-alert-dialog').focus({ preventScroll: true });
    $('#alert-dialog .modal-body').scrollTop = 0;
    if (strategyId) state.alertEditor.current?.scrollIntoView?.({ block: 'nearest' });
  }

  function applySelectedTemplate() {
    const select = $('#apply-template-select');
    if (!select || !select.value) {
      message($('#alert-message'), '请先在下拉列表中选择一个警报模板。', 'warning');
      return;
    }
    const tpl = availableTemplates().find(t => t.id === select.value);
    if (!tpl?.strategies.length) return;
    const previous = readConditions('alert');
    if (previous.length > 1 && !window.confirm(`套用「${tpl.name}」会替换当前 ${previous.length} 个条件，保存警报后生效。继续吗？`)) {
      fillTemplatePicker();
      return;
    }
    $('#alert-conditions').replaceChildren();
    tpl.strategies.forEach((s, idx) => {
      const original = previous[idx];
      const webhook_id = s.webhook_id || original?.webhook_id || defaultChannel();
      addCondition('alert', { ...s, id: `s${idx + 1}`, webhook_id, paused: original?.paused }, idx === 0);
    });
    message($('#alert-message'), `已套用模板「${tpl.name}」。可以继续修改条件，保存后生效。`, 'success');
    select.value = tpl.id;
    syncConditionState();
    updateFormState();
  }

  async function clearCurrentSymbolAlerts() {
    if (!state.alertEditor || state.sectionBusy || state.conflict) return;
    const { market, symbol } = state.alertEditor;
    const saved = alertGroup({ market, symbol }).strategies;
    if (!saved.length) {
      closeAlertDialog();
      return;
    }
    if (!window.confirm(`确认清除「${symbol}」的全部警报？\n标的将保留在自选观察中。`)) return;
    return persistSymbolAlerts([]);
  }

  function closeAlertDialog(force = false) {
    const forced = force === true;
    if ((!forced && state.sectionBusy) || !state.alertEditor) return;
    const { market, symbol, trigger } = state.alertEditor;
    if (!forced) {
      if ((!$('#inline-channel').hidden || $('#save-as-template').checked) && !window.confirm('关闭将放弃未保存的渠道和模板信息。警报条件会保留为草稿。继续吗？')) return;
      const draft = readConditions('alert');
      const saved = alertGroup({ market, symbol }).strategies;
      const key = alertKey(market, symbol);
      if (state.alertEditor.example === JSON.stringify(draft) || sameConditions(draft, saved)) state.alertDrafts.delete(key);
      else state.alertDrafts.set(key, draft);
    }
    $('#alert-dialog').hidden = true;
    hideInlineChannel();
    syncDrawers();
    state.alertEditor = null;
    updateFormState();
    const restore = () => {
      if (!state.authenticated || state.alertEditor || !board) return;
      if (state.tab === 'alerts') {
        const row = [...$('#alerts-list').rows].find(row => row.dataset.symbol === symbol && row.dataset.market === market);
        (trigger?.isConnected && trigger !== document.body ? trigger : row?.querySelector('[data-alert-menu]') || $('#tab-alerts')).focus({ preventScroll: true });
        return;
      }
      const target = listing() ? board.rows.get(symbol)?.cells.actions.querySelector('[data-set-alert]') :
        [...$('#watch-table').querySelectorAll('[data-alert-symbol]')].find(button => button.dataset.alertSymbol === symbol);
      target?.focus({ preventScroll: true });
    };
    if (state.sectionBusy) queueMicrotask(restore);
    else restore();
  }
  async function saveSymbolAlerts() {
    if (!state.alertEditor || alertMutationBlocked() || !$('#inline-channel').hidden) return;
    const strategies = readConditions('alert');
    if (state.alertEditor.add && (!strategies.length || JSON.stringify(symbols(state.alertEditor.market)) !== JSON.stringify(state.baseline.markets[state.alertEditor.market].symbols))) {
      message($('#alert-message'), strategies.length ? '请先保存或放弃批量自选草稿。' : '请至少添加一个条件。', 'warning');
      return;
    }
    const missingChannel = strategies.findIndex(s => !state.baseline.webhooks.some(w => w.id === s.webhook_id && w.configured));
    if (missingChannel >= 0) {
      const card = $('#alert-conditions').children[missingChannel];
      if (card.querySelector('.strategy-editor').hidden) card.querySelector('[data-action="toggle-edit"]').click();
      if (!state.baseline.webhooks.some(w => w.configured)) $('#choose-connection').click();
      else {
        message($('#alert-message'), `请为条件 ${missingChannel + 1} 选择通知渠道。`, 'error');
        card.querySelector('[data-field="webhook_id"]').focus();
      }
      return;
    }
    if (!validConditions(strategies)) {
      message($('#alert-message'), '请检查条件参数。监控周期为 1 分钟至 30 天，涨跌幅须大于 0，策略 ID 不能重复。', 'error');
      return;
    }
    const { market, symbol } = state.alertEditor;
    if (!state.baseline.dry_run && strategies.length && !window.confirm('保存此标的正式警报可能触发通知或电话，确认继续？')) return;
    const baseline = state.baseline;
    if (!strategies.length) {
      if (state.baseline.alerts.some(a => a.market === market && a.symbol === symbol)) return clearCurrentSymbolAlerts();
      return message($('#alert-message'), '请至少添加一个条件。', 'warning');
    }
    let save_template;
    if ($('#save-as-template').checked) {
      const name = $('#alert-template-name').value.trim();
      if (!name || name.length > 80 || baseline.templates.length >= 30) {
        message($('#alert-message'), !name ? '请填写模板名称。' : '模板最多 30 个，名称不超过 80 字。', 'error');
        $('#alert-template-name').focus();
        return;
      }
      save_template = { id: newTemplateId(), name, strategies: strategies.map(templateCondition) };
    }
    return persistSymbolAlerts(strategies, save_template);
  }

  function persistSymbolAlerts(strategies, save_template) {
    const { market, symbol, add } = state.alertEditor;
    const baseline = state.baseline;
    const alerts = baseline.alerts.filter(alert => alert.market !== market || alert.symbol !== symbol);
    if (strategies.length) alerts.push({ market, symbol, strategies });
    const changes = { alerts };
    if (add) {
      changes.markets = { ...baseline.markets, [market]: { symbols: [...baseline.markets[market].symbols, symbol] } };
    }
    if (save_template) changes.templates = [...baseline.templates, save_template];
    return saveVerified({
      path: '/api/symbol-alerts', payload: { market, symbol, strategies, save_template, ...(add && { add_to_watchlist: true }) },
      changes, bySymbol: true, notice: $('#alert-message'),
      saved() {
        if (add) $(`#${market}-symbols`).value = state.baseline.markets[market].symbols.join('\n');
        state.alertDrafts.delete(alertKey(market, symbol));
        if (save_template) renderTemplates();
        closeAlertDialog(true);
        if (strategies.length) message($('#page-message'),
          `${symbol} 警报已保存${add ? '并加入自选' : ''}${save_template ? '，模板已创建' : ''}。`, 'success');
      }
    });
  }
  function safeTelegram(data) {
    if (data === undefined) return;
    if (!data || typeof data.configured !== 'boolean' || typeof data.enabled !== 'boolean' ||
        typeof data.sync_all !== 'boolean' || (data.enabled && !data.configured)) {
      throw new Error('Telegram 配置状态不完整，请重新载入。');
    }
    return { configured: data.configured, enabled: data.enabled, sync_all: data.sync_all };
  }

  function mountTelegram() {
    $('#save-telegram').addEventListener('click', () => saveTelegram(false));
    $('#clear-telegram').addEventListener('click', () => saveTelegram(true));
    $('#test-telegram').addEventListener('click', testTelegram);
    $('#telegram-section').addEventListener('input', () => message($('#telegram-message'), ''));
    $('#telegram-section').addEventListener('keydown', event => {
      if (event.key === 'Enter' && event.target.type === 'password') {
        event.preventDefault();
        if (!event.isComposing) (event.target.id === 'telegram-token' ? $('#telegram-chat-id') : $('#save-telegram')).focus();
      }
    });
  }

  function clearTelegramInputs() {
    if ($('#telegram-section')) $('#telegram-token').value = $('#telegram-chat-id').value = '';
  }

  function applyTelegram(saved) {
    clearTelegramInputs();
    $('#telegram-section').hidden = !saved;
    if (!saved) return;
    $('#telegram-enabled').checked = saved.enabled;
    $('#telegram-sync-all').checked = saved.sync_all;
    $('#telegram-token').placeholder = saved.configured ? '已保存，留空保留' : '输入机器人令牌';
    $('#telegram-chat-id').placeholder = saved.configured ? '已保存，留空保留' : '输入数字会话 ID';
    $('#clear-telegram').hidden = !saved.configured;
    message($('#telegram-message'), '');
  }

  function telegramDirty() {
    const saved = state.baseline?.telegram;
    return Boolean(saved && ($('#telegram-token').value || $('#telegram-chat-id').value ||
      saved.enabled !== $('#telegram-enabled').checked || saved.sync_all !== $('#telegram-sync-all').checked));
  }

  function updateTelegramState() {
    const saved = state.baseline?.telegram;
    if (!saved) return;
    const blocked = alertMutationBlocked(), dirty = telegramDirty();
    const active = saved.enabled && saved.sync_all;
    const status = $('#telegram-status'), test = $('#test-telegram');
    status.textContent = dirty ? '未保存' : !saved.configured ? '未配置' : !saved.enabled ? '已关闭' :
      !saved.sync_all ? '未同步' : state.baseline.dry_run ? '演练中 · 不推送' : '同步中';
    status.className = dirty ? 'badge warning' : active && !state.baseline.dry_run ? 'badge success' : 'badge';
    $('#telegram-enabled').disabled = $('#telegram-token').disabled = $('#telegram-chat-id').disabled = blocked;
    $('#telegram-sync-all').disabled = blocked || !$('#telegram-enabled').checked;
    $('#save-telegram').disabled = blocked || !dirty;
    $('#clear-telegram').disabled = blocked || !saved.configured;
    test.disabled = blocked || !saved.configured || dirty || Boolean(test.dataset.cooldown);
    test.textContent = test.dataset.cooldown ? '测试冷却中' : '发送测试';
  }

  function saveTelegram(clear) {
    const baseline = state.baseline, saved = baseline?.telegram;
    if (!saved || alertMutationBlocked()) return;
    const notice = $('#telegram-message');
    const enabled = !clear && $('#telegram-enabled').checked;
    const sync_all = clear || $('#telegram-sync-all').checked;
    const payload = { enabled, sync_all };
    if (clear) {
      if (!saved.configured || !window.confirm('确认停用 Telegram 并清除已保存的 Bot Token 和 Chat ID？未保存的 Telegram 修改也将丢弃。')) return;
      payload.clear = true;
    } else {
      if (!telegramDirty()) return;
      const token = $('#telegram-token').value.trim(), chat = $('#telegram-chat-id').value.trim();
      if ((!saved.configured || token) && !/^[1-9]\d{4,19}:[A-Za-z0-9_-]{30,80}$/.test(token)) {
        message(notice, '请输入完整的 Bot Token。', 'error');
        return $('#telegram-token').focus();
      }
      if ((!saved.configured || chat) && (!/^-?[1-9]\d{0,15}$/.test(chat) || Math.abs(Number(chat)) >= 2 ** 52)) {
        message(notice, '请输入有效的数字 Chat ID，群组 ID 以负号开头。', 'error');
        return $('#telegram-chat-id').focus();
      }
      if (enabled && sync_all && !baseline.dry_run &&
          !window.confirm('保存后，所有正式警报都会同步到此 Telegram 会话。确认继续？')) return;
      if (token) payload.bot_token = token;
      if (chat) payload.chat_id = chat;
    }
    return saveVerified({
      path: '/api/telegram', payload, notice, changes: { telegram: { configured: !clear, enabled, sync_all } },
      onAccepted: clearTelegramInputs,
      saved() { applyTelegram(state.baseline.telegram); },
      failure(error) {
        if (state.conflict) {
          clearTelegramInputs();
          return '无法核对 Telegram 配置，输入的凭据已清空。请重新载入后确认。';
        }
        return error.status === 429 ? '测试正在进行，请稍后再保存。' : '未保存，请检查 Bot Token 和 Chat ID。';
      }
    });
  }

  async function testTelegram() {
    const button = $('#test-telegram'), notice = $('#telegram-message');
    updateTelegramState();
    if (!state.baseline?.telegram?.configured || button.disabled) return;
    if (!window.confirm('将向已保存的 Telegram 会话发送一条真实测试消息，即使正在演练或已关闭同步。不会调用 Webhook。确认发送？')) return;
    const epoch = state.epoch;
    state.pending = 'telegram-test';
    updateFormState();
    message(notice, '正在发送测试，请勿重复操作。');
    let result = 'unknown';
    try {
      const data = await api('/api/telegram/test', { method: 'POST', body: { revision: state.revision, confirm: true } });
      result = data?.status;
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) return showLogin('登录已过期，请重新登录。', 'error');
      if (error.status === 409) state.conflict = true;
      if (error.status === 429) result = 'rate_limited';
    }
    if (epoch !== state.epoch) return;
    if (state.conflict) message(notice, '配置已变化，请重新载入后再测试。', 'warning');
    else {
      if (result === 'accepted') message(notice, 'Telegram 已接收测试消息，请到目标会话确认。', 'success');
      else if (result === 'failed') message(notice, '测试失败，请检查机器人令牌、会话 ID 和发送权限。', 'error');
      else if (result === 'rate_limited') message(notice, '发送频率受限，请稍后再试。', 'warning');
      else message(notice, '测试结果未知，消息可能已送达。请先检查目标会话，避免重复发送。', 'warning');
      button.dataset.cooldown = 'true';
      window.setTimeout(() => {
        delete button.dataset.cooldown;
        if (button.isConnected) updateTelegramState();
      }, 30000);
    }
    state.pending = '';
    updateFormState();
  }
  // Display labels only. Requests, alerts and edits retain the exact saved symbol.
  const equityPicks = ['AAPL', 'NVDA', 'TSLA', 'MSFT', 'GOOGL', 'AMZN', 'QQQ', 'SPY'];
  const equityNames = new Map([
    ['AAPL', 'Apple'], ['NVDA', 'NVIDIA'], ['TSLA', 'Tesla'], ['MSFT', 'Microsoft'],
    ['GOOGL', 'Alphabet'], ['GOOG', 'Alphabet'], ['AMZN', 'Amazon'], ['META', 'Meta'],
    ['AMD', 'AMD'], ['NFLX', 'Netflix'], ['AVGO', 'Broadcom'], ['INTC', 'Intel'],
    ['BRK.B', 'Berkshire Hathaway'], ['QQQ', 'Invesco QQQ ETF'], ['SPY', 'SPDR S&P 500 ETF'],
    ['IVV', 'iShares S&P 500 ETF'], ['VOO', 'Vanguard S&P 500 ETF'], ['DIA', 'SPDR Dow Jones ETF']
  ]);
  const stockPeriods = {
    hour: '与一小时前的价格比较',
    day: '与上一交易日收盘价比较',
    week: '与五个交易日前的收盘价比较'
  };
  const stockColumns = [
    ['rank', '#'], ['asset', '股票 / ETF'], ['price', '参考价（USD）'],
    ['hour', '1h'], ['day', '1日'], ['week', '5日'], ['trend', '5 日走势'],
    ['bid', '买价'], ['ask', '卖价'], ['spread', '买卖价差'], ['phase', '交易时段'],
    ['time', '报价时间'], ['state', '状态'], ['actions', '警报']
  ];
  const perpetualColumns = [
    ['rank', '#'], ['asset', '美股永续合约'], ['price', '最新价（USDT）'],
    ['hour', '1h'], ['day', '24h'], ['week', '7d'], ['trend', '7 日走势'],
    ['time', '成交时间'], ['windows', '监控窗口'], ['conditions', '生效条件'],
    ['state', '状态'], ['actions', '警报']
  ];

  function equityMark(symbol) {
    const mark = textNode('span', symbol[0], 'initial equity-mark');
    mark.setAttribute('aria-hidden', 'true');
    return mark;
  }

  function stockSpread(price) {
    if (!stockQuote(price) || !Number.isFinite(price.bid) || !Number.isFinite(price.ask) ||
        !Number.isFinite(price.price) || price.bid <= 0 || price.ask < price.bid || price.price <= 0) return;
    return (price.ask - price.bid) / price.price * 100;
  }

  function spreadText(spread, price) {
    if (!Number.isFinite(spread)) return '—';
    const rounded = spread.toFixed(2);
    if (spread > 0 && spread < .01) return '<0.01%';
    if (price.status === 'wide_spread' && +rounded <= price.spread_limit_percent) return `>${price.spread_limit_percent}%`;
    return rounded + '%';
  }

  const quoteStates = {
    market_closed: '休市', market_halted: '停牌', disconnected: '已断线', unavailable: '不可用',
    stale: '报价过期', wide_spread: '价差过宽', storage_error: '存储异常',
    evaluation_error: '评估异常', invalid_reference: '参考价无效', triggered: '达到阈值'
  };

  function equityInfo(symbol, row) {
    const { price, results, spreadStatus, keys } = row;
    const stock = equityStocks();
    const history = board.histories.get(chartKey(symbol))?.history;
    const valid = Number.isFinite(price?.price) && price.price > 0;
    const quoteTime = parseSourceTime(price?.quote_time)?.date.getTime();
    const now = Date.now();
    const fresh = state.statusCurrent && !state.statusOffline &&
      ['watching', 'observed', 'triggered', 'evaluation_error', 'wide_spread'].includes(price?.status) &&
      quoteTime <= now && (!stock || stockQuote(price) && price.phase !== 'C' && now - quoteTime <= 30_000);
    // A retained or missing bid/ask cannot supersede a dated close. Keep the
    // actual quote in the monitoring view, independently of the market table.
    const showMarket = stock && history?.basis && !fresh && !board.details;
    const lastKnown = !board.details && (!valid || showMarket) ? history?.prices.at(-1) : undefined;
    const time = lastKnown ? parseSourceTime(history.updated_at)?.date.getTime() : quoteTime;
    const reference = valid && !fresh;
    const live = fresh && valid && price?.phase === 'O' && price.status !== 'wide_spread' ? price : undefined;
    const issue = results.find(r => quoteStates[r.status]);
    let label = quoteStates[price?.status];
    if (state.statusOffline) label = '离线';
    else if (stock && price?.phase === 'C' && !label) label = '休市';
    else if (!label && spreadStatus === spreadRecoveryLabel) label = '等待评估';
    else if (!label && reference) label = '仅供参考';
    else if (!label && issue) label = quoteStates[issue.status];
    if (lastKnown && history.stale) label = '数据过期';
    else if (lastKnown && (!label || ['不可用', '仅供参考', '报价过期'].includes(label))) {
      label = ({ close: '最近收盘', delayed: '延迟行情', indicative: '收盘参考' })[history.basis] || '暂无实时价';
    }
    const warning = Boolean(label) && label !== '最近收盘';
    if (!label) label = !valid ? '待采集' : keys && !keys.size ? '警报暂停' :
      results.some(r => r.status === 'warming_up') ? '积累历史' : '观察中';
    const book = stockQuote(price) && !showMarket;
    return {
      equity: true, history, lastKnown, live, symbol, asset: symbol, name: equityNames.get(symbol), reference, time, warning, state: label,
      bid: book && Number.isFinite(price.bid) && price.bid > 0 ? price.bid : undefined,
      ask: book && Number.isFinite(price.ask) && price.ask > 0 ? price.ask : undefined,
      spread: book ? stockSpread(price) : undefined, phase: price?.phase ? stockPhase(price) : undefined,
      conditions: row.active?.length || 0
    };
  }

  function equityAsOf(history) {
    if (history.basis === 'close') return history.trade_date + ' 美东收盘';
    const prefix = history.basis === 'indicative' ? '快照接收于 ' : '截至 ';
    return prefix + displayTime(history.updated_at);
  }

  function fillEquityHistory(cells, { history, live }) {
    const stocks = equityStocks();
    const prices = history?.prices || [];
    const last = prices.at(-1);
    const move = base => base > 0 ? (last / base - 1) * 100 : undefined;
    const asOf = last ? equityAsOf(history) : '';
    const local = stocks && !history?.basis;
    const periods = local ? { hour: stockPeriods.hour, day: '相对当日首笔有效中间价', week: '相对近五日首笔有效中间价' } : stockPeriods;
    const bases = stocks ? [history?.hour_base, history?.day_base, history?.week_base] :
      [prices.at(-2), prices.at(-25), prices.at(-169)];
    // Regular US hours fall on the same UTC date as the New York session.
    const active = live && history?.trade_date && !history.stale;
    const next = active && history.basis === 'close' && new Date(live.quote_time).toISOString().slice(0, 10) > history.trade_date;
    for (const [index, key] of ['hour', 'day', 'week'].entries()) {
      const cell = cells[key];
      if (next && key === 'hour') {
        setMove(cell);
        cell.title = '暂无当日分时数据';
        continue;
      }
      if (active && key !== 'hour') {
        const base = next ? (key === 'day' ? last : history.next_week_base) : bases[index];
        setMove(cell, base > 0 ? (live.price / base - 1) * 100 : undefined);
        cell.title = base > 0 ? periods[key] + '，盘中使用最新有效中间价' : '暂无对应时段的有效历史';
        continue;
      }
      setMove(cell, move(bases[index]));
      cell.title = bases[index] ? (stocks ? periods[key] : '永续小时收盘价') + '，' + asOf : '暂无对应时段的有效历史';
    }
    const cell = cells.trend;
    if (prices.length < 2) {
      cell.removeAttribute('aria-label');
      cell.textContent = '—';
      cell.title = '暂无足够的历史报价';
      return;
    }
    const period = stocks ? `近 ${history.days} 个有报价交易日 · ${history.venue || '买卖中间价'}` : `近 ${prices.length - 1} 小时 · 永续收盘价`;
    drawTrend(cell, prices, period + '，' + asOf);
  }

  function fillEquityCells(cells, item, row) {
    const { price } = row;
    if (!board.details) fillEquityHistory(cells, item);
    if (cells.bid) {
      fillStockBook(cells, item, price);
    } else {
      const windows = [...new Set(row.active?.map(condition => readableDuration(condition.window).replace(/\s/g, '')))];
      cells.windows.textContent = windows.length ? windows.join(' / ') : '—';
      cells.windows.title = cells.windows.textContent;
      cells.conditions.textContent = item.conditions;
    }
    fillEquityStatus(cells, item, price);
  }

  function fillStockBook(cells, item, price) {
    cells.bid.textContent = displayNumber(item.bid);
    cells.ask.textContent = displayNumber(item.ask);
    cells.spread.textContent = spreadText(item.spread, price);
    cells.phase.textContent = item.phase || '—';
    cells.spread.classList.toggle('degraded', price?.status === 'wide_spread');
  }

  function updateEquityHistory(cells, snapshot) {
    const item = equityInfo(snapshot.item.symbol, snapshot);
    fillEquityHistory(cells, item);
    if (!item.lastKnown && !snapshot.item.lastKnown) return;
    const open = cells.price.querySelector('details')?.open;
    const focused = cells.price.contains(document.activeElement);
    fillWatchPrice(cells.price, snapshot, item, open);
    if (focused) cells.price.querySelector('summary')?.focus({ preventScroll: true });
    if (cells.bid) fillStockBook(cells, item, snapshot.price);
    fillEquityStatus(cells, item, snapshot.price);
  }

  function fillEquityStatus(cells, item, price) {
    if (item.lastKnown && item.history.basis === 'close') {
      const day = textNode('time', item.history.trade_date.slice(5) + ' 美东');
      day.dateTime = item.history.trade_date;
      day.title = equityAsOf(item.history) + ' · ' + item.history.venue;
      cells.time.replaceChildren(day);
    } else {
      const time = sourceTime(item.lastKnown ? item.history.updated_at : price?.quote_time);
      if (time.matches('time')) {
        time.title = item.lastKnown ? equityAsOf(item.history) : time.textContent;
        time.textContent = time.textContent.slice(5, 19);
      }
      cells.time.replaceChildren(time);
    }
    const label = textNode('span', item.state, 'quote-state');
    label.classList.toggle('degraded', item.warning);
    label.classList.toggle('watching', item.state === '观察中');
    cells.state.replaceChildren(label);
  }

  function appendEquityNotice(cell, item, valid) {
    if (item.lastKnown) {
      const h = item.history;
      const day = h.trade_date?.slice(5) || displayTime(h.updated_at).slice(5, 10);
      const basis = h.stale ? '已过期' : ({ close: '收盘', delayed: '延迟', indicative: '币安参考' })[h.basis] || '仅参考';
      const caption = h.basis === 'indicative' ? basis : day + ' · ' + basis;
      cell.append(textNode('small', caption, h.basis === 'close' ? 'quote-reference close' : 'quote-reference'));
      return;
    }
    if (item.warning) {
      const reason = item.reference && item.state !== '仅供参考' ? item.state + ' · 仅参考' : item.state;
      cell.append(textNode('small', reason, 'quote-reference'));
    }
    if (!valid || !equityStocks()) return;
    const origin = item.reference ? '历史原警报报价 · 买卖报价中间价 · 仅参考' : '原警报报价 · 买卖报价中间价';
    const offline = state.statusOffline || !state.statusCurrent ? ' · 上次读取 · 非实时' : '';
    cell.append(textNode('span', origin + offline, 'quote-provenance sr-only'));
  }

  function appendEquityDetails(details, price, item) {
    const line = (value, extra = '', second = '') => {
      const info = textNode('small', value, 'quote-time ' + extra);
      if (second) info.append(document.createElement('br'), second);
      details.append(info);
    };
    if (item.lastKnown) {
      const origin = ({ close: '常规时段收盘', delayed: '延迟分时', indicative: '收盘参考，交易日期未确认', midpoint: '历史买卖报价中间价' })[item.history.basis];
      line(origin ? item.history.venue + ' · ' + origin : equityStocks() ? '历史买卖报价中间价 · 仅参考' : '历史永续小时收盘价 · 仅参考');
      return;
    }
    if (price.feed === 'binance-equity-perp-last') {
      line('币安永续实际成交');
      line(price.feed, 'sr-only');
      return;
    }
    if (!stockQuote(price)) return;
    line(`买价：${stockAmount(price.bid)}`, 'stock-bbo', `卖价：${stockAmount(price.ask)}`);
    if (Number.isFinite(item.spread)) {
      const cap = price.spread_limit_percent;
      const limit = Number.isFinite(cap) ? `（警报上限 ${cap}%）` : '';
      line(`价差：${spreadText(item.spread, price)}${limit}`);
    }
    const raw = typeof price.trading_status === 'string' ? price.trading_status : '';
    const trading = raw === 'TRADING_RESUMED' ? '已恢复交易' : raw === 'SHORT_SALE_RESTRICTED' ? '限制卖空' : raw || '未知';
    line(`市场阶段：${stockPhase(price)}`, 'stock-session', `交易状态：${trading}`);
    line('买卖报价中间价');
    line(price.feed, 'sr-only');
    if (['market_closed', 'market_halted', 'disconnected', 'stale', 'unavailable'].includes(price.status)) line('保留报价 · 当前不可评估');
    if (price.status === 'wide_spread') line('仅展示，不参与警报或历史参考价');
  }
  // A market snapshot is for browsing only. The monitor evaluates its own quotes.
  const boardColumns = [
    ['rank', '#'], ['asset', '币种'], ['price', '价格'], ['hour', '1h'], ['change', '24h'],
    ['week', '7d'], ['cap', '市值'], ['volume', '24h 成交额'], ['supply', '流通量'],
    ['trend', '7 日走势'], ['actions', '警报']
  ];
  // Only documented issuance limits, for the display bar. Never infer a limit from circulating supply.
  const supplyLimits = new Map([
    ['BTCUSDT', 21e6],   // https://bitcoin.org/en/halving
    ['XRPUSDT', 100e9],  // https://learn.xrpl.org/faq/what-is-the-total-supply-of-xrp/
    ['ADAUSDT', 45e9],   // https://cardano.org/discover-cardano/
    ['BCHUSDT', 21e6],   // https://bitcoincash.org/en/about-bitcoin-cash/
    ['LTCUSDT', 84e6],   // https://litecoin.com/learning-center/what-makes-litecoin-different
    ['ZECUSDT', 21e6],   // https://z.cash/learn/what-are-the-economics-of-zcash/
    ['SUIUSDT', 10e9],   // https://www.sui.io/token-schedule
    ['AVAXUSDT', 720e6]  // https://support.avax.network/en/articles/6912428-tokenomics-faq
  ]);
  const pageSize = 20;
  const svgNS = 'http://www.w3.org/2000/svg';
  const coinMarket = () => board && state.baseline && state.market === 'binance' && state.tab === 'monitor';
  const listing = () => coinMarket() && board.scope === 'all';
  const marketColumns = () => coinMarket() && (listing() || !board.details);
  let board;

  function boardIcon(path, size = 16) {
    const svg = document.createElementNS(svgNS, 'svg');
    svg.setAttribute('width', size);
    svg.setAttribute('height', size);
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('aria-hidden', 'true');
    const shape = document.createElementNS(svgNS, 'path');
    shape.setAttribute('d', path);
    svg.append(shape);
    return svg;
  }

  function coinMark(asset) {
    const icon = document.getElementById('coin-' + asset);
    if (icon) {
      const svg = document.createElementNS(svgNS, 'svg');
      svg.setAttribute('viewBox', icon.getAttribute('viewBox'));
      svg.setAttribute('aria-hidden', 'true');
      const use = document.createElementNS(svgNS, 'use');
      use.setAttribute('href', '#coin-' + asset);
      svg.append(use);
      return svg;
    }
    return textNode('span', asset.slice(0, 1), 'initial');
  }

  function smallNumber(value, currency = '') {
    if (!Number.isFinite(value)) return '—';
    for (const [unit, suffix] of [[1e12, 'T'], [1e9, 'B'], [1e6, 'M'], [1e3, 'K']]) {
      if (value >= unit) return currency + (value / unit).toFixed(value >= 100 * unit ? 1 : 2).replace(/\.?0+$/, '') + suffix;
    }
    return currency + displayNumber(value);
  }

  function setMove(cell, change) {
    if (Number.isFinite(change) && Math.abs(change) < 0.005) change = 0;
    cell.textContent = Number.isFinite(change) ? (change > 0 ? '▲' : change < 0 ? '▼' : '') + Math.abs(change).toFixed(2) + '%' : '—';
    cell.className = change > 0 ? 'positive' : change < 0 ? 'negative' : '';
  }

  function plotHistory(cells, history) {
    const prices = history?.prices || [];
    const last = prices.at(-1);
    const change = n => prices.length > n ? (last / prices.at(-1 - n) - 1) * 100 : null;
    const complete = prices.length >= 169;
    setMove(cells.hour, change(1));
    setMove(cells.week, change(168));
    const cell = cells.trend;
    if (!complete) {
      cell.removeAttribute('aria-label');
      cell.title = '暂无完整 7 日小时行情';
      cell.textContent = '—';
      return;
    }
    drawTrend(cell, prices, '7 日走势 · 小时收盘价，截至 ' + displayTime(history.updated_at));
  }

  function drawTrend(cell, prices, title) {
    const min = Math.min(...prices), span = Math.max(...prices) - min;
    const graph = document.createElementNS(svgNS, 'svg');
    graph.setAttribute('viewBox', '0 0 86 28');
    graph.setAttribute('aria-hidden', 'true');
    const path = document.createElementNS(svgNS, 'path');
    path.setAttribute('d', prices.map((p, i) =>
      (i ? 'L' : 'M') + (1 + 84 * i / (prices.length - 1)).toFixed(1) + ' ' +
      (span ? 25 - 22 * (p - min) / span : 14).toFixed(1)).join(''));
    graph.append(path);
    const change = (prices.at(-1) / prices[0] - 1) * 100;
    cell.className = change >= .005 ? 'positive' : change <= -.005 ? 'negative' : '';
    cell.title = title;
    cell.setAttribute('aria-label', title);
    cell.replaceChildren(graph);
  }

  const chartKey = symbol => state.market === 'binance' ? symbol :
    `${state.baseline.equity_source}:${state.baseline.dry_run}:${symbol}`;

  // Only load the visible page. A late response must not touch another market or session.
  async function historyWorker(view) {
    while (view === board && state.tab === 'monitor' && view.queue.size && !document.hidden) {
      const symbol = view.queue.values().next().value;
      view.queue.delete(symbol);
      const key = chartKey(symbol);
      const source = state.market === 'alpaca' ? state.baseline.equity_source : '';
      const stocks = source === 'binance_stocks';
      view.busy.add(key);
      let history;
      try {
        const path = source ? '/api/equity-history' : '/api/market-history';
        const data = await api(path + '?symbol=' + encodeURIComponent(symbol));
        if (data.symbol === symbol && (data.source || '') === source && Array.isArray(data.prices) &&
            data.prices.length <= (stocks ? 241 : 169) && data.prices.every(n => Number.isFinite(n) && n > 0) &&
            (data.basis !== 'close' || /^\d{4}-\d{2}-\d{2}$/.test(data.trade_date)) &&
            (!source || !data.prices.length || parseSourceTime(data.updated_at))) history = data;
      } catch (error) {
        if (error.status === 401 && view === board) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      } finally {
        view.busy.delete(key);
      }
      if (view !== board || !window.document) return;
      view.histories.set(key, { history, until: Date.now() + (history && !stocks ? 600000 : 60000) });
      const target = view.rows.get(key);
      if (!target) continue;
      if (source) updateEquityHistory(target.cells, target.snapshot);
      else plotHistory(target.cells, history);
    }
  }

  function coinInfo(item) {
    const { symbol } = item;
    const meta = board.meta.get(symbol);
    const asset = board.tickers.has(symbol) ? symbol.slice(0, -4) : symbol.replace(/^([A-Z0-9]+)USDT$/, '$1');
    return { ...item, asset, name: meta?.name || '', supply: meta?.supply,
      max: supplyLimits.get(symbol), cap: item.price * meta?.supply };
  }

  function startMarketPage(total) {
    board.rows.clear();
    board.queue.clear();
    const pages = Math.max(1, Math.ceil(total / pageSize));
    // The initial empty render precedes the settings or spot snapshot needed to clamp a restored page.
    if (state.baseline && (!listing() || board.items.length)) board.page = Math.min(pages - 1, Math.max(0, board.page));
    if (state.tab === 'monitor') rememberView();
    const start = board.page * pageSize;
    $('#board-count').textContent = total ? (start + 1) + '–' + Math.min(start + pageSize, total) + ' / ' + total + (state.market === 'binance' ? ' 个币种' : ' 个标的') : '';
    $('.pager').hidden = pages <= 1;
    $('#page-number').textContent = (board.page + 1) + ' / ' + pages;
    $('#prev-page').disabled = board.page === 0;
    $('#next-page').disabled = board.page === pages - 1;
    return start;
  }

  function finishMarketPage() {
    if (document.hidden) return;
    const now = Date.now();
    for (const [key, row] of board.rows) {
      if (!(board.histories.get(key)?.until > now) && !board.busy.has(key)) board.queue.add(row.symbol);
    }
    const available = 3 - board.busy.size;
    for (let i = 0; i < available && board.queue.size; i++) historyWorker(board);
  }

  function marketHead(head, columns, watch = false) {
    for (const [key, label] of columns) {
      const th = textNode('th', '');
      th.scope = 'col';
      th.dataset.col = key;
      if (['asset', 'price', 'change', 'volume', 'cap', 'supply', 'bid', 'ask', 'spread', 'phase', 'time', 'conditions', 'state'].includes(key)) {
        const button = textNode('button', label);
        button.type = 'button';
        th.setAttribute('aria-sort', 'none');
        if (watch) {
          const sort = key === 'asset' ? 'symbol' : key;
          button.dataset.sort = sort;
          if (state.sort === sort) th.setAttribute('aria-sort', state.sortDirection > 0 ? 'ascending' : 'descending');
        } else button.addEventListener('click', () => {
          board.direction = board.sort === key || (!board.sort && th.getAttribute('aria-sort') !== 'none') ? -board.direction : key === 'asset' ? 1 : -1;
          board.sort = key; board.page = 0;
          renderWatchTable();
        });
        th.append(button);
      } else th.textContent = label;
      if (key === 'time') th.title = '北京时间';
      if (key === 'spread') th.title = '买卖价差占中间价的百分比';
      if (key === 'supply') th.title = '灰条表示流通量占已核实发行上限的比例';
      if (['hour', 'day', 'week'].includes(key)) {
        th.title = state.market === 'alpaca' && equityStocks() ? stockPeriods[key] : '按最近完整小时的收盘价计算';
      }
      head.append(th);
    }
  }

  function marketRow(row, columns, item, number, snapshot) {
    const { asset, symbol, name, equity } = item;
    const cells = {};
    for (const [key, label] of columns) {
      const cell = document.createElement(key === 'asset' ? 'th' : 'td');
      cell.dataset.col = key;
      cell.dataset.label = label;
      cells[key] = cell;
      row.append(cell);
    }
    cells.rank.textContent = number;
    const identity = cells.asset;
    identity.scope = 'row';
    identity.dataset.column = 'symbol';
    const title = textNode('div', '', 'coin-title');
    title.append(equity ? equityMark(asset) : coinMark(asset), textNode('strong', asset));
    const exchange = boardIcon('M12 1l6.4 6.4-2.5 2.5L12 6l-3.9 3.9-2.5-2.5ZM1 12l2.5-2.5L6 12l-2.5 2.5Zm8 0 3-3 3 3-3 3Zm9 0 2.5-2.5L23 12l-2.5 2.5ZM5.6 16.6l2.5-2.5L12 18l3.9-3.9 2.5 2.5L12 23Z');
    exchange.setAttribute('class', 'venue');
    const subtitle = name || (equity ? '' : asset === symbol ? '' : board.meta.has(symbol) ? asset : '/ USDT');
    title.append(exchange, textNode('span', subtitle, 'coin-name'));
    identity.title = symbol + (name ? ' · ' + name : '');
    identity.append(title);
    if (equity) {
      fillEquityCells(cells, item, snapshot);
      if (!board.details) board.rows.set(chartKey(symbol), { symbol, cells, snapshot });
    } else fillCoinCells(cells, item);
    return cells;
  }

  function fillCoinCells(cells, item) {
    const { asset, symbol, price, change, cap, volume, supply } = item;
    const { price: latest, change: day, cap: marketCap, volume: turnover, supply: circulating } = cells;
    // Watch prices come from the monitor, independent of the browsing snapshot.
    if (listing()) {
      latest.textContent = displayNumber(price);
      latest.title = latest.textContent + ' USDT';
      const previous = board.before.get(symbol);
      if (previous && previous !== price) latest.className = previous < price ? 'tick-up' : 'tick-down';
    }
    if (!marketColumns()) return;
    setMove(day, change);
    marketCap.textContent = smallNumber(cap, '$');
    marketCap.title = Number.isFinite(cap) ? '估算市值 · ' + displayNumber(cap) + ' USDT' : '缺少流通量';
    turnover.textContent = smallNumber(volume, '$');
    if (Number.isFinite(volume)) turnover.title = displayNumber(volume) + ' USDT';
    if (supply > 0) {
      circulating.append(smallNumber(supply), textNode('small', ' ' + asset));
      circulating.title = displayNumber(supply) + ' ' + asset;
      if (item.max >= supply) {
        const ratio = document.createElement('progress');
        ratio.max = item.max; ratio.value = supply;
        ratio.setAttribute('aria-label', '流通量占发行上限的比例');
        circulating.title += ' / ' + displayNumber(item.max) + ' · ' + (supply / item.max * 100).toFixed(2) + '%';
        circulating.append(ratio);
      }
    } else circulating.textContent = '—';
    const history = board.histories.get(symbol);
    plotHistory(cells, history?.history);
    registerCoinHistory(symbol, cells);
  }

  function registerCoinHistory(symbol, cells) {
    if (marketColumns() && board.tickers.has(symbol)) board.rows.set(symbol, { symbol, cells });
  }

  function marketActions(actions, symbol, watched, alarm, watch = false) {
    const star = textNode('button', '', 'row-icon star');
    star.type = 'button';
    star.dataset[watch ? 'removeSymbol' : 'favorite'] = symbol;
    star.title = (watched ? '移出自选 ' : '加入自选 ') + symbol;
    star.setAttribute('aria-label', star.title);
    star.setAttribute('aria-pressed', String(watched));
    star.append(boardIcon('M12 2l3 6.5 7 1-5 5 .95 7L12 18l-6 3.5 1-7-5-5 7-1Z'));
    star.disabled = alertMutationBlocked();
    const bell = textNode('button', '', 'row-icon bell');
    bell.type = 'button'; bell.dataset[watch ? 'alertSymbol' : 'setAlert'] = symbol;
    bell.title = (alarm ? '编辑警报 ' : '添加警报 ') + symbol;
    bell.setAttribute('aria-label', bell.title);
    bell.setAttribute('aria-pressed', String(alarm));
    bell.append(boardIcon('M18.5 9a6.5 6.5 0 1 0-13 0c0 6-2.5 6-2.5 8.5h18C21 15 18.5 15 18.5 9ZM10 21q2 2 4 0'));
    bell.disabled = star.disabled;
    if (watch) {
      bell.classList.add(alarm ? 'configured' : 'unconfigured');
      bell.append(textNode('span', alarm ? '编辑警报' : '添加警报', 'sr-only'));
    }
    actions.append(star, bell);
    return { star, bell };
  }

  function drawBoard() {
    if (!listing()) return;
    const needle = $('#watch-search').value.trim().toUpperCase();
    const saved = new Set(state.baseline.markets.binance.symbols);
    const alarms = new Set((state.baseline.alerts || []).filter(a => a.market === 'binance' && a.strategies.length).map(a => a.symbol));
    const hasCaps = board.items.some(i => board.meta.get(i.symbol)?.supply > 0);
    const sort = board.sort || (hasCaps ? 'cap' : 'volume');
    const dir = board.direction;
    // Tokenized equities are not stocks or native crypto assets.
    const data = board.items.filter(item => !/\bbStocks?\b/i.test(board.meta.get(item.symbol)?.name)).map(coinInfo).filter(i => !needle || i.symbol.includes(needle.replace('/', '')) || i.name.toUpperCase().includes(needle));
    data.sort((a, b) => {
      if (sort === 'asset') return dir * a.asset.localeCompare(b.asset);
      const valid = Number.isFinite(a[sort]), other = Number.isFinite(b[sort]);
      return valid && other ? dir * (a[sort] - b[sort]) : Number(other) - Number(valid);
    });
    for (const th of $('#market-table thead tr').cells) {
      if (th.hasAttribute('aria-sort')) th.setAttribute('aria-sort', th.dataset.col !== sort ? 'none' : dir < 0 ? 'descending' : 'ascending');
    }
    const start = startMarketPage(data.length);
    const fragment = document.createDocumentFragment();
    const active = document.activeElement;
    const focus = active.closest('#market-table tbody') && active.dataset;
    for (const [offset, item] of data.slice(start, start + pageSize).entries()) {
      const { symbol } = item;
      const row = document.createElement('tr');
      const { actions } = marketRow(row, boardColumns, item, start + offset + 1);
      if (/^[A-Z0-9][A-Z0-9.-]{0,31}$/.test(symbol)) {
        const { star, bell } = marketActions(actions, symbol, saved.has(symbol), alarms.has(symbol));
        if (focus?.favorite === symbol || focus?.setAlert === symbol) board.nextFocus = focus.favorite ? star : bell;
      } else actions.textContent = '仅查看';
      fragment.append(row);
    }
    $('#market-table tbody').replaceChildren(fragment);
    board.nextFocus?.focus({ preventScroll: true });
    board.nextFocus = null;
    const empty = $('#board-empty');
    empty.hidden = data.length > 0;
    empty.textContent = board.items.length ? '没有匹配的币种，请尝试其他代码或名称。' : board.failed ? '行情暂不可用，可切换至自选或稍后刷新。' : '正在读取币安现货行情…';
    finishMarketPage();
  }

  function syncBoard(force = false) {
    const view = board;
    if (!view || !marketColumns() || document.hidden || !state.authenticated) return;
    const now = Date.now();
    if (!view.loading && (force || now >= view.next)) {
      view.loading = true;
      api('/api/markets?market=binance').then(data => {
        if (view !== board) return;
        if (data.market !== 'binance' || !Array.isArray(data.items) || !data.items.length) throw new Error();
        view.before = new Map(view.items.map(i => [i.symbol, i.price]));
        view.items = data.items;
        view.tickers = new Map(data.items.map(item => [item.symbol, item]));
        view.updated = data.updated_at;
        view.failed = Boolean(data.stale);
      }).catch(error => {
        if (view !== board) return;
        if (error.status === 401) showLogin('登录已过期，请重新登录。', 'error');
        else view.failed = true;
      }).finally(() => {
        if (view !== board) return;
        view.next = Date.now() + (view.failed ? 15000 : 30000);
        view.loading = false;
        renderWatchTable();
      });
    }
    if (now >= view.nextMeta) {
      view.nextMeta = now + 600000;
      api('/api/market-meta').then(data => {
        if (view !== board) return;
        view.meta = new Map(data.items.map(item => [item.symbol, item]));
        view.metaStale = Boolean(data.stale);
        renderWatchTable();
      }).catch(error => {
        if (view !== board) return;
        if (error.status === 401) showLogin('登录已过期，请重新登录。', 'error');
        else { view.nextMeta = Date.now() + 60000; view.metaStale = true; renderWatchTable(); }
      });
    }
  }

  function refreshMarketData() {
    const updated = listing() ? board.updated : state.lastStatus?.last_tick;
    $('#update-clock').textContent = state.tab === 'monitor' && parseSourceTime(updated) ? '更新于 ' + displayTime(updated).slice(11, 19) : '';
    if (listing() || state.baseline?.markets[state.market].symbols.length) syncBoard();
  }

  function refreshBoardView() {
    if (!board || !$('#monitor-panel')) return;
    const main = state.tab === 'monitor';
    $('.market-actions').hidden = !main;
    const market = state.market;
    const saved = state.baseline?.markets[market].symbols || [];
    const alerts = state.baseline?.alerts?.filter(a => a.market === market && a.strategies.length) || [];
    const scope = board.scope;
    $('#board').hidden = !listing();
    $('#saved-quotes').hidden = listing();
    const watch = main && !listing();
    $('#watch-view').hidden = !watch || !saved.length;
    $('#watch-view').setAttribute('aria-pressed', String(board.details));
    $('#watch-view').title = board.details ? '返回行情列' : '查看报价时间、警报窗口和状态';
    $('.board-bottom').hidden = !main || (watch && !saved.length);
    const mode = $('#mode-indicator');
    mode.hidden = !state.baseline;
    mode.textContent = state.baseline?.dry_run ? '安全演练' : '正式通知';
    mode.classList.toggle('live', state.baseline?.dry_run === false);
    refreshMarketData();
    if (!main) {
      board.queue.clear();
      board.rows.clear();
      board.stamp = '';
      return;
    }
    $('[data-scope="all"]').hidden = market !== 'binance';
    for (const b of document.querySelectorAll('[data-scope]')) b.setAttribute('aria-pressed', String(b.dataset.scope === scope));
    $('#watch-total').textContent = saved.length;
    $('#alert-total').textContent = alerts.length;
    $('#watch-search').placeholder = '筛选代码或名称';
    if (coinMarket()) {
      const hint = listing() ? '币安现货 · USDT 计价，市值按流通量估算。' : '价格取自监控报价，USDT 计价。';
      $('#market-source-hint').textContent = marketColumns()
        ? hint + '1h、7d 和走势取自已收盘的小时行情。'
        : hint + '各窗口展示实际警报评估结果。';
    }
    const warning = marketColumns() && (listing() || saved.length) && (board.failed ? (board.items.length ? '币安行情更新失败，当前为上次快照。' : '币安现货暂时无法连接。') :
      board.metaStale ? '流通量与估算市值暂未更新。' : '');
    message($('#board-message'), warning || '', 'warning');
    if (listing()) {
      const stamp = [board.page, board.sort, board.direction, $('#watch-search').value, state.revision, alertMutationBlocked()].join(':');
      if (board.drawnItems !== board.items || board.drawnMeta !== board.meta || board.stamp !== stamp || board.drawnFailed !== board.failed) {
        Object.assign(board, { drawnItems: board.items, drawnMeta: board.meta, stamp, drawnFailed: board.failed });
        drawBoard();
      } else finishMarketPage();
    } else board.stamp = '';
    const picks = $('#stock-picks');
    picks.hidden = market !== 'alpaca' || saved.length > 0 || scope === 'alerts';
  }

  function showWatchTools(open) {
    $('#watchlists-slot').hidden = !open;
    $('#add-watch').setAttribute('aria-expanded', String(open));
    if (open) $('#' + state.market + '-add-symbol').focus();
  }

  function mountBoard(navigate) {
    board = {
      items: [], tickers: new Map(), before: new Map(), meta: new Map(), histories: new Map(), rows: new Map(), busy: new Set(), queue: new Set(),
      details: false, page: 0, sort: '', direction: -1, next: 0, nextMeta: 0, scope: 'all'
    };
    marketHead($('#market-table thead tr'), boardColumns);
    for (const button of document.querySelectorAll('[data-scope]')) {
      button.addEventListener('click', () => {
        if (button.dataset.scope === 'all' && board.details) {
          board.details = false;
          if (state.sort === 'status' || state.sort.startsWith('change:')) state.sort = '';
        }
        board.scope = button.dataset.scope;
        $('#watch-search').value = '';
        board.page = 0;
        $('#watch-table').parentElement.scrollLeft = 0;
        renderWatchTable();
      });
    }
    $('#watch-view').addEventListener('click', () => {
      board.details = !board.details;
      if (!['price', 'symbol'].includes(state.sort)) state.sort = '';
      $('#watch-table').parentElement.scrollLeft = 0;
      renderWatchTable();
    });
    for (const id of ['prev-page', 'next-page']) {
      $('#' + id).addEventListener('click', () => {
        board.page += id === 'next-page' ? 1 : -1;
        renderWatchTable();
        $('#monitor-panel').scrollIntoView({ block: 'start' });
      });
    }
    $('#mode-indicator').addEventListener('click', () => navigate('runtime'));
    $('#watch-search').addEventListener('input', () => { board.page = 0; renderWatchTable(); });
    $('#watch-search').addEventListener('keydown', event => { if (event.key === 'Enter') event.preventDefault(); });
    $('#add-watch').addEventListener('click', () => showWatchTools($('#watchlists-slot').hidden));
    const picks = $('#stock-picks');
    picks.append(textNode('span', '常用代码'));
    for (const ticker of equityPicks) {
      const option = textNode('button', ticker, 'button secondary');
      option.type = 'button';
      option.addEventListener('click', () => {
        showWatchTools(true);
        $('#alpaca-add-symbol').value = ticker;
      });
      picks.append(option);
    }
    $('#market-table').addEventListener('click', event => {
      const button = event.target.closest('button');
      if (!button || alertMutationBlocked()) return;
      const symbol = button.dataset.favorite;
      if (button.dataset.setAlert) openAlertDialog('binance', button.dataset.setAlert, true);
      if (!symbol) return;
      const saved = state.baseline.markets.binance.symbols;
      if (saved.includes(symbol)) {
        const active = state.baseline.alerts?.some(a => a.market === 'binance' && a.symbol === symbol && a.strategies.length);
        if (active && !window.confirm('移出自选会同时删除 ' + symbol + ' 的警报，确认移出？')) return;
        saveWatchlist('binance', saved.filter(s => s !== symbol));
      } else saveWatchlist('binance', [...saved, symbol]);
    });
  }
  function alertSelection() {
    const selected = [...document.querySelectorAll('[data-alert-select]:checked')];
    const total = $('#alerts-list').rows.length;
    $('#alerts-select-all').checked = total > 0 && selected.length === total;
    $('#alerts-select-all').indeterminate = selected.length > 0 && selected.length < total;
    $('#alerts-batch').hidden = !selected.length;
    $('#alerts-selected').textContent = '已选 ' + selected.length + ' 条';
    $('#alerts-apply').disabled = !$('#alerts-template').value;
    return selected.map(input => input.closest('tr').dataset);
  }

  function closeAlertMenu() {
    const menu = $('#alerts-menu');
    if (!menu || menu.hidden) return;
    menu.hidden = true;
    const button = menu.previousElementSibling;
    button.setAttribute('aria-expanded', 'false');
    return button;
  }

  function renderAlertCenter() {
    const panel = $('#alerts-panel');
    if (!panel || state.tab !== 'alerts' || !state.baseline) return;
    if (panel.dataset.revision === state.revision) return;
    panel.dataset.revision = state.revision;
    const saved = state.baseline;
    closeAlertMenu();
    panel.append($('#alerts-menu'));
    $('#alerts-copy').hidden = true;
    message($('#alerts-message'), '');
    const rows = document.createDocumentFragment();
    let total = 0, paused = 0;
    // The API appends an updated symbol. Keep it in watchlist order when toggling a rule.
    const order = new Map(markets.flatMap(market => saved.markets[market].symbols.map(symbol => alertKey(market, symbol))).map((key, index) => [key, index]));
    const rank = item => order.get(alertKey(item.market, item.symbol));
    for (const { market, symbol, strategies } of [...(saved.alerts || [])].sort((a, b) => rank(a) - rank(b))) {
      for (const rule of strategies) {
        total++;
        if (rule.paused) paused++;
        const row = document.createElement('tr');
        Object.assign(row.dataset, { market, symbol, strategyId: rule.id });
        const direction = { up: '上涨', down: '下跌', both: '双向' }[rule.direction];
        const trigger = direction + ' ≥ ' + rule.threshold_percent + '%';
        const period = formatWindowSummary(rule.window);
        const description = symbol + ' ' + period + ' ' + trigger;
        const select = document.createElement('input');
        select.type = 'checkbox';
        select.dataset.alertSelect = '';
        select.setAttribute('aria-label', '选择 ' + description);
        const label = document.createElement('label');
        label.append(select);
        row.insertCell().append(label);
        const name = textNode('th', '');
        name.scope = 'row';
        const identity = textNode('div', '', 'history-title-group');
        if (market === 'binance' && symbol.endsWith('USDT')) identity.append(coinMark(symbol.slice(0, -4)));
        identity.append(textNode('strong', symbol, 'history-symbol'), textNode('span', marketLabels[market], 'muted'));
        name.append(identity);
        row.append(name, textNode('td', period), textNode('td', trigger, rule.direction === 'up' ? 'positive' : rule.direction === 'down' ? 'negative' : ''));
        const channel = saved.webhooks.find(item => item.id === rule.webhook_id);
        row.insertCell().textContent = channel?.name || '未配置';
        const blocked = channel?.configured ? '' : '缺少通知渠道';
        const toggle = textNode('button', rule.paused ? '已暂停' : blocked ? '待配置' : '已启用');
        toggle.type = 'button';
        toggle.dataset.alertToggle = '';
        toggle.setAttribute('aria-pressed', String(!rule.paused));
        toggle.title = (rule.paused ? '恢复 ' : '暂停 ') + description;
        toggle.setAttribute('aria-label', toggle.title);
        const status = row.insertCell();
        status.append(toggle);
        if (blocked && !rule.paused) status.append(textNode('small', blocked, 'muted'));
        const menu = textNode('button', '⋯', 'row-icon');
        menu.type = 'button';
        menu.dataset.alertMenu = '';
        menu.setAttribute('aria-label', description + ' 更多操作');
        menu.setAttribute('aria-expanded', 'false');
        menu.setAttribute('aria-controls', 'alerts-menu');
        row.insertCell().append(menu);
        rows.append(row);
      }
    }
    $('#alerts-count').textContent = total;
    $('#alerts-summary').textContent = (paused ? '已暂停 ' + paused + ' 条 · ' : '') + (saved.dry_run ? '安全演练，触发时不发送通知' : '正式通知');
    $('#alerts-empty').hidden = total > 0;
    $('#alerts-table').hidden = !total;
    $('#alerts-list').replaceChildren(rows);
    const templates = (saved.templates || []).filter(item => item.strategies.length);
    const picker = $('#alerts-template');
    picker.replaceChildren(new Option(templates.length ? '选择模板' : '暂无可用模板', ''));
    for (const item of templates) picker.append(new Option(item.name + ' · ' + item.strategies.length + ' 个条件', item.id));
    picker.disabled = !templates.length;
    alertSelection();
  }

  function alertCenterError(text) {
    message($('#alerts-message'), text, 'warning');
    $('#alerts-message').scrollIntoView?.({ block: 'nearest' });
  }

  async function saveAlertBatch(changes, confirmText, mayNotify) {
    if (!changes.length || alertMutationBlocked()) return;
    const saved = state.baseline;
    const expected = new Map(saved.alerts.map(item => [alertKey(item.market, item.symbol), item]));
    const watch = { ...saved.markets };
    let add = false;
    for (const change of changes) {
      const { market, symbol, strategies } = change;
      const key = alertKey(market, symbol);
      const draft = state.alertDrafts.get(key);
      if (draft && !sameConditions(alertGroup(change).strategies, draft)) {
        return alertCenterError(symbol + ' 有未保存的警报，请先编辑保存或放弃更改。');
      }
      if (strategies.length > 10) return alertCenterError(symbol + ' 最多可以设置 10 条警报。');
      if (strategies.length) expected.set(key, change);
      else expected.delete(key);
      if (strategies.length && !watch[market].symbols.includes(symbol)) {
        if (watch[market].symbols.length >= 100) return alertCenterError('此市场自选已达 100 个，请先移除其他标的。');
        if (JSON.stringify(symbols(market)) !== JSON.stringify(saved.markets[market].symbols)) return alertCenterError('请先保存或放弃自选更改。');
        watch[market] = { ...watch[market], symbols: [...watch[market].symbols, symbol] };
        add = true;
      }
    }
    if ([...expected.values()].reduce((count, item) => count + item.strategies.length, 0) > 500) return alertCenterError('警报总数不能超过 500 条。');
    if (mayNotify && !saved.dry_run) confirmText += '\n正式通知已开启，保存后可能触发通知或电话。';
    if (confirmText && !window.confirm(confirmText.trim() + '\n确认继续？')) return;
    return saveVerified({
      path: '/api/alert-batch', payload: { alerts: changes, ...(add && { add_to_watchlist: true }) },
      changes: { markets: watch, alerts: [...expected.values()] }, bySymbol: true, notice: $('#alerts-message'),
      saved() {
        for (const market of markets) {
          if (watch[market] !== saved.markets[market]) $('#' + market + '-symbols').value = watch[market].symbols.join('\n');
        }
        for (const { market, symbol } of changes) state.alertDrafts.delete(alertKey(market, symbol));
        renderAlertCenter();
      }
    });
  }

  // Apply once per symbol. Keep all unselected conditions and any existing pause choices.
  function changeSelectedAlerts(selected, template = null) {
    const grouped = new Map();
    for (const entry of selected) {
      const key = alertKey(entry.market, entry.symbol);
      if (!grouped.has(key)) grouped.set(key, { alert: alertGroup(entry), ids: new Set() });
      grouped.get(key).ids.add(entry.strategyId);
    }
    const changes = [];
    for (const { alert, ids } of grouped.values()) {
      const strategies = alert.strategies.filter(item => !ids.has(item.id));
      if (template) {
        const chosen = alert.strategies.filter(item => ids.has(item.id));
        for (const [index, rule] of template.strategies.entries()) {
          const prior = chosen[index];
          const webhook_id = rule.webhook_id || (prior || chosen[0]).webhook_id || state.baseline.default_webhook_id;
          if (!state.baseline.webhooks.some(channel => channel.id === webhook_id && channel.configured)) return alertCenterError('请先在通知渠道中配置模板需要的地址。');
          const paused = prior ? !!prior.paused : chosen.some(item => item.paused);
          strategies.push({ ...rule, id: prior?.id || nextAlertId([...alert.strategies, ...strategies]), webhook_id, paused });
        }
      }
      changes.push({ ...alert, strategies });
    }
    const prompt = template
      ? '将为 ' + changes.length + ' 个标的各套用一次「' + template.name + '」，替换选中的 ' + selected.length + ' 条警报。未指定渠道的条件沿用原渠道。'
      : '将删除 ' + (selected.length === 1 ? selected[0].symbol + ' 的这条警报' : '选中的 ' + selected.length + ' 条警报') + '，标的仍保留在自选中。';
    saveAlertBatch(changes, prompt, !!template);
  }

  function mountAlertCenter() {
    const panel = $('#alerts-panel');
    const menu = $('#alerts-menu');
    const copy = $('#alerts-copy');
    const marketPicker = $('#alerts-copy-market');
    const input = $('#alerts-copy-symbol');
    $('#alerts-create').addEventListener('click', () => {
      $(state.market === 'binance' ? '[data-scope="all"]' : '[data-scope="watch"]').click();
      $('#tab-monitor').click();
    });
    $('#tab-strategies').addEventListener('click', () => openTemplateManager());
    $('#alerts-select-all').addEventListener('change', event => {
      panel.querySelectorAll('[data-alert-select]').forEach(item => { item.checked = event.target.checked; });
      alertSelection();
    });
    $('#alerts-list').addEventListener('change', alertSelection);
    $('#alerts-template').addEventListener('change', alertSelection);
    $('#alerts-apply').addEventListener('click', () => {
      const template = state.baseline.templates.find(item => item.id === $('#alerts-template').value);
      if (template) changeSelectedAlerts(alertSelection(), template);
    });
    $('#alerts-delete').addEventListener('click', () => changeSelectedAlerts(alertSelection()));
    function suggestTargets() {
      const market = marketPicker.value;
      input.value = '';
      input.placeholder = market === 'alpaca' ? '选择自选或输入美股代码' : '选择自选或输入完整交易对';
      const choices = state.baseline.markets[market].symbols.filter(symbol => market !== copy.dataset.market || symbol !== copy.dataset.symbol);
      $('#alerts-symbols').replaceChildren(...choices.map(symbol => new Option(symbol, symbol)));
      input.focus();
    }
    marketPicker.addEventListener('change', suggestTargets);
    $('#alerts-copy-cancel').addEventListener('click', () => { copy.hidden = true; message($('#alerts-message'), ''); });
    input.addEventListener('keydown', event => {
      if (event.key === 'Enter') { event.preventDefault(); $('#alerts-copy-confirm').click(); }
    });
    $('#alerts-copy-confirm').addEventListener('click', () => {
      const market = marketPicker.value;
      const symbol = canonicalSymbol(input.value, market);
      if (!/^[A-Z0-9][A-Z0-9.-]{0,31}$/.test(symbol)) return alertCenterError('请填写一个完整的目标代码。');
      if (market === copy.dataset.market && symbol === copy.dataset.symbol) return alertCenterError('请选择其他标的。');
      const source = alertGroup(copy.dataset).strategies.find(item => item.id === copy.dataset.strategyId);
      if (!source) return;
      const target = alertGroup({ market, symbol });
      const strategies = [...target.strategies, { ...source, id: nextAlertId(target.strategies) }];
      saveAlertBatch([{ market, symbol, strategies }], '', !source.paused);
    });
    panel.addEventListener('keydown', event => {
      if (event.key !== 'Escape') return;
      if (!menu.hidden) closeAlertMenu().focus();
      else if (!copy.hidden) $('#alerts-copy-cancel').click();
    });
    menu.addEventListener('focusout', event => {
      const next = event.relatedTarget;
      if (next && !menu.contains(next) && !next.hasAttribute?.('data-alert-menu')) closeAlertMenu();
    });
    panel.addEventListener('click', event => {
      const button = event.target.closest('[data-alert-toggle],[data-alert-menu],[data-alert-action]');
      if (!button || alertMutationBlocked()) return;
      const row = button.closest('tr');
      const { market, symbol, strategyId } = row.dataset;
      if (button.hasAttribute('data-alert-menu')) {
        if (closeAlertMenu() === button) return;
        button.parentNode.append(menu);
        menu.hidden = false;
        button.setAttribute('aria-expanded', 'true');
        menu.classList.toggle('above', button.getBoundingClientRect().bottom + menu.offsetHeight > window.innerHeight);
        menu.firstElementChild.focus({ preventScroll: true });
        return;
      }
      closeAlertMenu()?.focus({ preventScroll: true });
      if (button.hasAttribute('data-alert-toggle')) {
        const alert = alertGroup(row.dataset);
        const strategies = alert.strategies.map(item => item.id === strategyId ? { ...item, paused: !item.paused } : item);
        saveAlertBatch([{ market, symbol, strategies }], '', strategies.some(item => item.id === strategyId && !item.paused));
      } else if (button.dataset.alertAction === 'edit') {
        openAlertDialog(market, symbol, false, strategyId);
      } else if (button.dataset.alertAction === 'delete') {
        changeSelectedAlerts([row.dataset]);
      } else if (button.dataset.alertAction === 'copy') {
        copy.hidden = false;
        Object.assign(copy.dataset, row.dataset);
        $('#alerts-copy-title').textContent = '复制 ' + symbol + ' 警报到';
        marketPicker.value = market;
        message($('#alerts-message'), '');
        suggestTargets();
      }
    });
  }

  document.addEventListener('click', event => {
    if (!event.target.closest?.('#alerts-menu,[data-alert-menu]')) closeAlertMenu();
  });
  let blackFriday = null;

  function syncBlackFriday(available = true) {
    if (!blackFriday) return;
    if (available && state.authenticated && state.tab === 'black-friday' && !document.hidden) blackFriday.start();
    else blackFriday.stop();
    if (!state.authenticated) blackFriday = null;
  }

  function dealDeadline(item) {
    if (item.expiresAt) return Date.parse(item.expiresAt);
    // Date-only offers are valid through the last day in Beijing.
    return item.expires ? Date.parse(item.expires + 'T00:00:00+08:00') + 86400000 : Infinity;
  }

  function fridayCountdown(now) {
    const day = 86400000;
    const today = Math.floor((now + 8 * 3600000) / day);
    // The Friday following November's fourth Thursday, then Cyber Monday.
    const friday = year => {
      const first = Date.UTC(year, 10, 1);
      return first / day + 22 + (11 - new Date(first).getUTCDay()) % 7;
    };
    const year = new Date(today * day).getUTCFullYear();
    let days = friday(year) - today;
    if (days < -3) days = friday(year + 1) - today;
    if (days === 0) return '今天是黑色星期五';
    if (days === -3) return '今天是网络星期一';
    return days > 0 ? '距黑五还有 ' + days + ' 天' : '距网络星期一还有 ' + (days + 3) + ' 天';
  }

  function dealClosingSoon(item, now) {
    const remaining = dealDeadline(item) - now;
    return remaining > 0 && remaining <= 72 * 3600000;
  }

  function dealCard(item, soon) {
    const card = textNode('article', '', 'deal-card');
    const header = textNode('div', '', 'deal-header');
    header.append(textNode('span', item.cat, 'deal-category'));
    if (item.kind) header.append(textNode('span', item.kind, item.kind === '待核实' ? 'deal-warning' : 'muted'));
    const title = item.brand && !item.name.toLowerCase().includes(item.brand.toLowerCase()) ? item.brand + ' ' + item.name : item.name;
    card.append(header, textNode('h3', title));
    if (item.spec) card.append(textNode('p', item.spec, 'muted'));
    const offer = textNode('div', '', 'deal-offer');
    offer.append(textNode('strong', item.price || '查看活动详情'));
    if (item.orig && item.orig !== item.price) offer.append(textNode('s', item.orig, 'muted'));
    card.append(offer);
    if (item.note) card.append(textNode('p', item.note, 'deal-note'));
    if (item.code) {
      const coupon = textNode('div', '', 'deal-code');
      const copy = textNode('button', '复制优惠码');
      copy.type = 'button';
      copy.setAttribute('aria-live', 'polite');
      copy.addEventListener('click', async () => {
        try {
          await navigator.clipboard.writeText(item.code);
          copy.textContent = '已复制';
        } catch {
          copy.textContent = '请手动复制';
        }
      });
      coupon.append(textNode('code', item.code), copy);
      card.append(coupon);
    }
    const meta = textNode('div', '', 'deal-meta');
    if (item.region) meta.append(textNode('span', item.region));
    const expiry = item.expiresAt ? displayTime(item.expiresAt).slice(0, 16) + ' 北京时间' : item.expires;
    if (item.ends || expiry) meta.append(textNode('span', item.ends && item.ends !== item.expires ? item.ends : expiry + ' 截止', soon ? 'deal-warning' : ''));
    if (meta.childElementCount) card.append(meta);
    const footer = textNode('div', '', 'deal-footer');
    const source = [...new Set([item.source, item.src !== '厂商官网' && item.src, item.verified && item.verified + ' 核实'].filter(Boolean))];
    footer.append(textNode('span', source.join(' · ')));
    if (validLinkURL(item.url) && /^https:\/\//i.test(item.url)) {
      const link = textNode('a', '查看活动 ↗');
      link.href = item.url;
      link.rel = 'external noopener noreferrer';
      link.target = '_blank';
      link.setAttribute('aria-label', '查看活动 ' + title + '（新窗口）');
      footer.append(link);
    }
    card.append(footer);
    return card;
  }

  function mountBlackFriday() {
    blackFriday?.stop();
    const categories = $('#deals-categories'), search = $('#deals-search'), brand = $('#deals-brand');
    const reset = $('#deals-reset'), empty = $('#deals-empty'), grid = $('#deals-grid');
    const sources = $('#deals-sources'), retry = $('#deals-retry'), notice = $('#deals-message');
    const filters = [...document.querySelectorAll('[data-deals-filter]')];
    const isAI = item => /^AI(?:\s|$)/i.test(item.cat);
    const inCategory = item => !category || (category === 'AI' ? isAI(item) : item.cat === category);
    const pressed = button => button.getAttribute('aria-pressed') === 'true';
    let items = [], category = '', loaded = false;
    let timer, generation = 0, active = false, loading = false;
    // Use the panel's HTTP clock if available, including while a later refresh fails.
    let clockOffset = 0;
    const now = () => Date.now() + clockOffset;
    const cards = new Map();

    function render() {
      const time = now();
      const query = search.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
      const flags = filters.filter(pressed).map(button => button.dataset.dealsFilter);
      const selected = brand.value;
      const matches = items.filter(item => {
        if (!inCategory(item) || (selected && item.brand !== selected)) return false;
        if (flags.includes('limited') && item.kind !== '限时优惠') return false;
        if (flags.includes('official') && !item.official) return false;
        if (flags.includes('code') && !item.code || flags.includes('soon') && !dealClosingSoon(item, time)) return false;
        if (!query.length) return true;
        const keywords = [item.brand, item.name, item.cat, item.kind, item.spec, item.price, item.region, item.code, item.note, item.source].join(' ').toLowerCase();
        return query.every(term => keywords.includes(term));
      });
      reset.hidden = !category && !selected && !query.length && !flags.length;
      $('#deals-matches').textContent = loaded ? '显示 ' + matches.length + ' 条' : '';
      // Filtering preserves source order. Only keep cards that remain attached in this snapshot.
      const visible = new Set(matches);
      for (const [item, cached] of cards) {
        if (visible.has(item) && cached.soon === dealClosingSoon(item, time)) continue;
        cached.card.remove();
        cards.delete(item);
      }
      let cursor = grid.firstElementChild;
      for (const item of matches) {
        if (cards.has(item)) {
          cursor = cursor.nextElementSibling;
          continue;
        }
        const soon = dealClosingSoon(item, time);
        const card = dealCard(item, soon);
        cards.set(item, { card, soon });
        grid.insertBefore(card, cursor);
      }
      empty.hidden = !loaded || matches.length > 0;
      empty.textContent = items.length ? '没有符合条件的优惠，请调整筛选。' : '暂无可展示的优惠。';
    }

    function chooseCategory(value, preferredBrand = '') {
      category = value;
      for (const button of categories.children) button.setAttribute('aria-pressed', String(button.dataset.category === value));
      const brands = [...new Set(items.filter(inCategory).map(item => item.brand).filter(Boolean))].sort((a, b) => a.localeCompare(b, 'zh-CN'));
      brand.replaceChildren(new Option('全部厂商', ''), ...brands.map(label => new Option(label, label)));
      if (brands.includes(preferredBrand)) brand.value = preferredBrand;
      render();
    }

    function displayCatalog() {
      const ai = items.filter(isAI);
      const aiBrands = new Set(ai.map(item => item.brand).filter(Boolean)).size;
      $('#deals-total').textContent = loaded ? items.length + ' 条优惠' + (aiBrands ? ' · ' + aiBrands + ' 家 AI 厂商' : '') : '正在收集优惠…';
      const counts = new Map([['', items.length]]);
      if (ai.length) counts.set('AI', ai.length);
      for (const item of [...ai, ...items.filter(item => !isAI(item))]) {
        if (item.cat && item.cat !== 'AI') counts.set(item.cat, (counts.get(item.cat) || 0) + 1);
      }
      categories.replaceChildren(...Array.from(counts, ([key, count]) => {
        const button = textNode('button', key === 'AI' ? '全部 AI' : key || '全部');
        button.type = 'button';
        button.dataset.category = key;
        button.append(textNode('span', count));
        return button;
      }));
      chooseCategory(counts.has(category) ? category : '', brand.value);
    }

    function expireOffers() {
      const time = now();
      $('#deals-countdown').textContent = fridayCountdown(time);
      const current = items.filter(item => dealDeadline(item) > time);
      if (current.length === items.length) return;
      items = current;
      displayCatalog();
    }

    function display(snapshot) {
      const rank = item => (item.kind === '待核实' ? 2 : 0) + (isAI(item) ? 0 : 1);
      const time = now();
      $('#deals-countdown').textContent = fridayCountdown(time);
      const current = snapshot.items.filter(item => dealDeadline(item) > time).sort((a, b) => rank(a) - rank(b));
      if (!sameFlatRows(current, items)) items = current;
      const warming = !items.length && (snapshot.refreshing || !snapshot.checked);
      loaded = !warming;
      displayCatalog();
      const updated = parseSourceTime(snapshot.updated) ? '更新于 ' + displayTime(snapshot.updated).slice(0, 16) : '等待首次更新';
      $('#deals-updated').textContent = '每日监测一次 · ' + updated;
      const providers = snapshot.sources || [];
      sources.hidden = !providers.length;
      sources.querySelector('summary').textContent = '数据来源 ' + providers.filter(s => s.ok).length + '/' + providers.length;
      const checks = providers.map(s => textNode('li', s.name + (s.ok ? ' · ' + s.count + ' 条' : ' · 未更新'), s.ok ? '' : 'deal-warning'));
      if (parseSourceTime(snapshot.checked)) checks.unshift(textNode('li', '最近检查 ' + displayTime(snapshot.checked).slice(0, 16)));
      sources.querySelector('ul').replaceChildren(...checks);
      if (warming || snapshot.refreshing) message(notice, '正在更新优惠，完成后自动显示最新结果。');
      else if (snapshot.stale || providers.some(s => !s.ok)) message(notice, '部分来源未更新，保留的历史报价请到活动页核实。', 'warning');
      else message(notice, '');

      return warming || snapshot.refreshing;
    }

    async function read() {
      if (!active || loading) return;
      const current = generation;
      window.clearTimeout(timer);
      loading = true;
      retry.hidden = true;
      let delay = 3600000;
      try {
        expireOffers();
        const data = await api('/api/black-friday', { onHeaders(headers) {
          const time = Date.parse(headers?.get?.('Date'));
          if (current === generation && Number.isFinite(time)) clockOffset = time - Date.now();
        } });
        if (current !== generation) return;
        if (!Array.isArray(data?.items)) throw new Error('优惠数据格式有误。');
        if (display(data)) delay = 15000;
      } catch (error) {
        if (current !== generation) return;
        if (error.status === 401) return showLogin('登录已过期，请重新登录。', 'error');
        expireOffers();
        if (!loaded) $('#deals-total').textContent = '暂时无法读取优惠';
        message(notice, error.message + (items.length ? ' 当前保留上次读取的优惠。' : ''), 'error');
        retry.hidden = false;
      } finally {
        if (current === generation) {
          loading = false;
          const time = now();
          for (const item of items) delay = Math.min(delay, Math.max(1000, dealDeadline(item) - time + 1));
          // These reads only consult the panel's local snapshot, never the providers.
          timer = window.setTimeout(read, delay);
        }
      }
    }

    categories.addEventListener('click', event => {
      const button = event.target.closest('button');
      if (button && !pressed(button)) chooseCategory(button.dataset.category);
    });
    search.addEventListener('input', render);
    brand.addEventListener('change', render);
    for (const button of filters) button.addEventListener('click', () => {
      button.setAttribute('aria-pressed', String(!pressed(button)));
      render();
    });
    reset.addEventListener('click', () => {
      search.value = '';
      for (const button of filters) button.setAttribute('aria-pressed', 'false');
      chooseCategory('');
      search.focus();
    });
    retry.addEventListener('click', read);
    $('#refresh-status').addEventListener('click', read);
    blackFriday = {
      start() {
        if (active) return;
        active = true;
        read();
      },
      stop() {
        if (!active) return;
        active = loading = false;
        generation++;
        window.clearTimeout(timer);
      }
    };
  }
  function message(element, text, kind = '') {
    element.textContent = text;
    element.className = `notice ${kind}`.trim();
    element.hidden = !text;
  }

  async function api(path, { method = 'GET', body, onHeaders } = {}) {
    const controller = new AbortController();
    const headers = { Accept: 'application/json' };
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
      onHeaders?.(response.headers);
      return data;
    } catch (error) {
      if (error.status) throw error;
      throw new Error(error.name === 'AbortError' ? '请求超时，请检查网络后重试。' : '无法连接服务器，请检查网络后重试。');
    } finally { window.clearTimeout(timeout); }
  }

  // Session checks can overlap before either response establishes a new authenticated epoch.
  let sessionAttempt = 0;

  function showLogin(text = '', kind = '') {
    sessionAttempt++;
    if (window.history.state) window.history.replaceState(null, '');
    clearTelegramInputs();
    invalidateDiagnostics();
    state.csrf = '';
    state.authenticated = false;
    syncBlackFriday();
    state.epoch += 1;
    window.clearTimeout(state.statusTimer);
    state.statusBusy = false;
    state.webhookTesting = false;
    state.loading = false;
    state.pending = '';
    state.baseline = null;
    state.externalLinks = null;
    state.lastStatus = null;
    state.alertEditor = null; state.alertDrafts.clear(); state.templateEditor = null; state.endpointDirty = false; state.endpointTests.clear(); state.historyFilter = 'all'; state.recentEvents = [];
    state.templateEdits.clear(); state.templateEditorInitial = '';
    state.dirty = false;
    state.conflict = false;
    $('.page-heading').inert = $('#app-view .topbar').inert = false;
    $('#app-view').hidden = true;
    closeNavigation();
    $('#login-view').hidden = false;
    board = null;
    $('.market-actions').replaceChildren();
    document.querySelectorAll('.page-heading .subnav').forEach(el => el.remove());
    $('#navigation-slot').replaceChildren();
    $('#status-slot').replaceChildren();
    $('#configuration-slot').replaceChildren();
    $('#password').value = '';
    $('#login-fields').disabled = false;
    $('#login-button').textContent = '登录';
    message($('#login-message'), text, kind);
  }

  async function loadAuthenticated(csrf) {
    invalidateDiagnostics();
    if (typeof csrf !== 'string' || !csrf) throw new Error('服务器未返回安全令牌，请重新登录。');
    state.csrf = csrf;
    state.authenticated = true;
    state.epoch += 1;
    window.clearTimeout(state.statusTimer);
    state.statusBusy = false;
    state.lastStatus = null;
    state.recentEvents = [];
    $('#password').value = '';
    $('#login-view').hidden = true;
    $('#app-view').hidden = false;
    $('#retry-settings').hidden = true;
    message($('#page-message'), '');
    const restoreTemplates = window.history.state?.templates === true;
    const epoch = state.epoch;
    mountConfiguration();
    await reloadSettings(false);
    if (epoch !== state.epoch) return;
    if (restoreTemplates && state.tab === 'alerts') openTemplateManager();
    if (state.authenticated) await refreshStatus();
  }

  async function restoreSession() {
    const attempt = ++sessionAttempt;
    $('#login-fields').disabled = true;
    $('#session-retry').hidden = true;
    message($('#login-message'), '正在检查登录状态…');
    try {
      const data = await api('/api/session');
      if (attempt !== sessionAttempt) return;
      await loadAuthenticated(data.csrf);
    } catch (error) {
      if (attempt !== sessionAttempt) return;
      showLogin(error.status === 401 ? '' : error.message, error.status === 401 ? '' : 'error');
      $('#session-retry').hidden = error.status === 401;
    }
  }

  $('#login-form').addEventListener('submit', async event => {
    event.preventDefault();
    if (!$('#login-form').reportValidity()) return;
    const attempt = ++sessionAttempt;
    $('#login-fields').disabled = true;
    $('#login-button').textContent = '正在登录…';
    message($('#login-message'), '');
    try {
      const data = await api('/api/login', { method: 'POST', body: { username: $('#username').value, password: $('#password').value } });
      if (attempt !== sessionAttempt) return;
      $('#password').value = '';
      await loadAuthenticated(data.csrf);
    } catch (error) {
      if (attempt !== sessionAttempt) return;
      $('#password').value = '';
      showLogin(error.message, 'error');
      $('#password').focus();
    } finally { if (attempt === sessionAttempt) $('#login-fields').disabled = false; }
  });

  $('#logout-button').addEventListener('click', async () => {
    if (state.pending || state.loggingOut) return;
    if (hasUnsavedChanges() && !window.confirm('退出登录将放弃所有未保存的更改，包括新填写的凭据。继续退出吗？')) return;
    state.loggingOut = true;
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
      if (state.authenticated) { updateFormState(); refreshStatus(); }
    }
  });
  window.addEventListener('beforeunload', event => {
    if (!hasUnsavedChanges() && !state.pending) return;
    event.preventDefault();
    event.returnValue = '';
  });
  document.addEventListener('visibilitychange', () => {
    syncBlackFriday();
    invalidateDiagnostics();
    window.clearTimeout(state.statusTimer);
    markStatusLastRead();
    if (!document.hidden && state.authenticated) refreshStatus();
  });
  window.addEventListener('pagehide', () => {
    syncBlackFriday(false);
    clearTelegramInputs();
    invalidateDiagnostics();
    window.clearTimeout(state.statusTimer);
    markStatusLastRead();
    $('#password').value = '';
  });
  window.addEventListener('pageshow', event => {
    if (event.persisted) restoreSession();
  });
  $('#retry-settings').addEventListener('click', () => reloadSettings(false));
  const menuToggle = $('#menu-toggle');
  const navigationSlot = $('#navigation-slot');
  function inNavigation(target) {
    return menuToggle.contains(target) || navigationSlot.contains(target);
  }
  function closeNavigation() {
    menuToggle.setAttribute('aria-expanded', 'false');
  }
  menuToggle.addEventListener('click', () => {
    if (menuToggle.getAttribute('aria-expanded') === 'true') return closeNavigation();
    menuToggle.setAttribute('aria-expanded', 'true');
    navigationSlot.scrollTop = 0;
    const current = navigationSlot.querySelector('[aria-current]');
    current?.focus({ preventScroll: true });
    if (current && current.offsetTop + current.offsetHeight > navigationSlot.clientHeight) {
      navigationSlot.scrollTop = current.offsetTop;
    }
  });
  document.addEventListener('click', event => {
    if (menuToggle.getAttribute('aria-expanded') === 'true' &&
        (!inNavigation(event.target) || event.target.closest('a'))) closeNavigation();
  });
  $('.topbar').addEventListener('keydown', event => {
    if (event.key === 'Escape' && menuToggle.getAttribute('aria-expanded') === 'true') {
      closeNavigation();
      menuToggle.focus();
    }
  });
  $('.topbar').addEventListener('focusout', event => {
    if (event.relatedTarget && !inNavigation(event.relatedTarget)) closeNavigation();
  });
  document.addEventListener('keydown', event => {
    if (event.key !== '/' || event.ctrlKey || event.metaKey || event.altKey || event.target.closest('input,textarea,select,[contenteditable]') ||
        state.tab !== 'monitor' || !state.authenticated || state.alertEditor || $('#settings-form')?.inert) return;
    event.preventDefault();
    closeNavigation();
    $('#watch-search')?.focus();
  });
  $('#session-retry').addEventListener('click', restoreSession);
  restoreSession();
})();
