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
