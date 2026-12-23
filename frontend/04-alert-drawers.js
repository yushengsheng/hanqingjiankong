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
