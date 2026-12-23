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
