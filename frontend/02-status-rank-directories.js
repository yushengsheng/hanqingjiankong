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

