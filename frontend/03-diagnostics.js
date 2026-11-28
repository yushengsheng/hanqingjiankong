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

