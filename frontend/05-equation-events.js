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

