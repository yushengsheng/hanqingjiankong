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
