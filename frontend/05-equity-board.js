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
