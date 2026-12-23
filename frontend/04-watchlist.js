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
