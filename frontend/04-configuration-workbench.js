  function mountConfiguration() {
    window.clearTimeout(stockRankExpiryTimer);
    $('#configuration-slot').replaceChildren($('#configuration-template').content.cloneNode(true));
    state.baseline = null;
    state.dirty = false;
    state.conflict = false;
    $('#settings-form').addEventListener('submit', saveSettings);
    $('#extreme-form').addEventListener('submit', event => event.preventDefault());
    $('#refresh-diagnostics').addEventListener('click', refreshDiagnostics);
    $('#runtime-diagnostics').addEventListener('toggle', () => {
      if ($('#runtime-diagnostics').open) refreshDiagnostics();
      else invalidateDiagnostics();
    });
    state.tab = 'monitor';
    mountEquation();
    state.market = 'binance';
    invalidateRuntimeStatus();
    state.stockExtremeStatus = null;
    state.statusOffline = false;
    for (const market of markets) {
      const section = $(`#${market}-section`);
      $('#strategies-panel').append(section);
      const panel = section.querySelector('.watchlist-panel');
      panel.id = `${market}-watchlist`;
      const raw = panel.querySelector('.field');
      const tools = $('#watchlist-tools-template').content.firstElementChild.cloneNode(true);
      tools.querySelectorAll('[data-control]').forEach(element => { element.id = `${market}-${element.dataset.control}`; });
      tools.querySelectorAll('[data-label]').forEach(label => { label.htmlFor = `${market}-${label.dataset.label}`; });
      tools.querySelector('[data-control="raw-slot"]').append(raw);
      panel.prepend(tools);
      $(`#${market}-add-symbol`).placeholder = market === 'alpaca' ? '完整代码，如 QQQ、AAPL' : '完整代码，如 BTCUSDT';
      $(`#${market}-add-button`).textContent = '添加观察';
      $('#watchlists-slot').append(panel);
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
    $('#connections-panel').append($('#credentials-section'), $('#named-webhooks'));
    $('#binance-catalog-toggle').addEventListener('click', () => {
      const open = $('#binance-catalog-section').hidden;
      showConnectionEditor('#binance-catalog-toggle', open);
      if (open) ($('#binance-catalog-key:enabled') || $('#binance-catalog-refresh:enabled'))?.focus();
    });
    $('#binance-catalog-save').addEventListener('click', () => saveBinanceCatalog(false));
    $('#binance-catalog-clear').addEventListener('click', () => saveBinanceCatalog(true));
    $('#binance-catalog-refresh').addEventListener('click', refreshBinanceCatalog);
    $('#binance-catalog-key').addEventListener('keydown', event => {
      if (event.key === 'Enter') { event.preventDefault(); saveBinanceCatalog(false); }
    });
    $('#add-endpoint').addEventListener('click', () => { if (!state.watchSaving && endpointCards().length < 20) { addEndpointCard({ id: window.crypto.randomUUID(), name: '', configured: false }, true); endpointState(); } });
    $('#save-endpoints').addEventListener('click', saveEndpoints);
    $('#add-alert-condition').addEventListener('click', () => addAlertCondition(null, true));
    $('#save-symbol-alerts').addEventListener('click', saveSymbolAlerts);
    $('#clear-symbol-alerts')?.addEventListener('click', clearCurrentSymbolAlerts);
    $('#apply-template-btn')?.addEventListener('click', applySelectedTemplate);
    $('#apply-template-select')?.addEventListener('change', () => {
      if ($('#apply-template-select')?.value) applySelectedTemplate();
    });
    $('#add-template-button')?.addEventListener('click', () => openTemplateDialog(null));
    $('#save-templates-button')?.addEventListener('click', saveTemplates);
    $('#close-template-dialog')?.addEventListener('click', closeTemplateDialog);
    $('#add-template-condition')?.addEventListener('click', () => addTemplateCondition(null, true));
    $('#confirm-template-btn')?.addEventListener('click', confirmTemplateEdit);
    $('#template-name-input')?.addEventListener('input', updateFormState);
    $('#template-dialog')?.addEventListener('keydown', event => {
      if (event.key === 'Escape') { event.preventDefault(); closeTemplateDialog(); }
      if (event.key === 'Tab') {
        const controls = [...$('#template-dialog').querySelectorAll('button,input,select,textarea')].filter(element => !element.disabled && !element.hidden && !element.closest('details:not([open])'));
        const first = controls[0], last = controls[controls.length - 1];
        if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus(); }
        else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus(); }
      }
    });
    $('#template-dialog')?.addEventListener('click', event => {
      if (event.target === $('#template-dialog')) closeTemplateDialog();
    });
    $('#template-conditions')?.addEventListener('click', event => {
      const toggle = event.target.closest('[data-action="toggle-edit"]');
      if (toggle) {
        const card = toggle.closest('.strategy-card');
        const editor = card?.querySelector('[data-role="strategy-editor"]');
        if (editor) {
          editor.hidden = !editor.hidden;
          toggle.textContent = editor.hidden ? '设置' : '收起';
          syncConditionSummary(card);
        }
        return;
      }
      const collapse = event.target.closest('[data-action="collapse-edit"]');
      if (collapse) {
        const card = collapse.closest('.strategy-card');
        const editor = card?.querySelector('[data-role="strategy-editor"]');
        const toggleBtn = card?.querySelector('[data-action="toggle-edit"]');
        if (editor) {
          editor.hidden = true;
          if (toggleBtn) toggleBtn.textContent = '设置';
          syncConditionSummary(card);
        }
        return;
      }
      const remove = event.target.closest('[data-action="remove-strategy"]');
      if (remove && !state.watchSaving) {
        remove.closest('.strategy-card')?.remove();
        renumberConditions('#template-conditions');
        updateFormState();
      }
    });
    $('#template-conditions')?.addEventListener('input', event => {
      const card = event.target.closest('.strategy-card');
      if (card) syncConditionSummary(card);
      updateFormState();
    });
    $('#template-conditions')?.addEventListener('change', event => {
      const card = event.target.closest('.strategy-card');
      if (card) syncConditionSummary(card);
      updateFormState();
    });
    $('#template-list')?.addEventListener('click', event => {
      const editBtn = event.target.closest('[data-edit-template]');
      if (editBtn) { openTemplateDialog(editBtn.dataset.editTemplate); return; }
      const delBtn = event.target.closest('[data-remove-template]');
      if (delBtn) { removeTemplate(delBtn.dataset.removeTemplate); return; }
    });
    $('#close-alert-dialog').addEventListener('click', closeAlertDialog);
    $('#alert-dialog').addEventListener('keydown', event => {
      if (event.key === 'Escape') { event.preventDefault(); closeAlertDialog(); }
      if (event.key === 'Tab') {
        const controls = [...$('#alert-dialog').querySelectorAll('button,input,select,textarea')].filter(element => !element.disabled && !element.hidden && !element.closest('details:not([open])'));
        const first = controls[0], last = controls[controls.length - 1];
        if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus(); }
        else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus(); }
      }
    });
    $('#alert-dialog').addEventListener('click', event => {
      if (event.target === $('#alert-dialog')) closeAlertDialog();
    });
    $('#alert-conditions').addEventListener('input', event => {
      const card = event.target.closest('.strategy-card');
      if (card) syncConditionSummary(card);
      updateFormState();
    });
    $('#alert-conditions').addEventListener('change', event => {
      const card = event.target.closest('.strategy-card');
      if (card) syncConditionSummary(card);
      updateFormState();
    });
    $('#alert-conditions').addEventListener('click', event => {
      const toggle = event.target.closest('[data-action="toggle-edit"]');
      if (toggle) {
        const card = toggle.closest('.strategy-card');
        const editor = card?.querySelector('[data-role="strategy-editor"]');
        if (editor) {
          editor.hidden = !editor.hidden;
          toggle.textContent = editor.hidden ? '设置' : '收起';
          syncConditionSummary(card);
        }
        return;
      }
      const collapse = event.target.closest('[data-action="collapse-edit"]');
      if (collapse) {
        const card = collapse.closest('.strategy-card');
        const editor = card?.querySelector('[data-role="strategy-editor"]');
        const toggleBtn = card?.querySelector('[data-action="toggle-edit"]');
        if (editor) {
          editor.hidden = true;
          if (toggleBtn) toggleBtn.textContent = '设置';
          syncConditionSummary(card);
        }
        return;
      }
      const remove = event.target.closest('[data-action="remove-strategy"]');
      if (remove && !state.watchSaving) {
        remove.closest('.strategy-card')?.remove();
        renumberConditions('#alert-conditions');
        updateFormState();
      }
    });
    $('#monitor-panel').append($('#alert-history-section'), $('#results-section'));
    $('#alert-history-filter')?.addEventListener('click', event => {
      const btn = event.target.closest('[data-history-filter]');
      if (btn) {
        state.historyFilter = btn.dataset.historyFilter;
        renderAlertHistory();
      }
    });
    const historyDetails = $('#alert-history-details');
    const historyToggleHint = $('#alert-history-toggle-hint');
    if (historyDetails && historyToggleHint) {
      const updateHint = () => {
        historyToggleHint.textContent = historyDetails.open ? '点击收起' : '点击展开';
      };
      historyDetails.addEventListener('toggle', updateHint);
      historyDetails.querySelector('summary')?.addEventListener('click', () => {
        setTimeout(updateHint, 0);
      });
    }
    $('#extreme-window-filter')?.addEventListener('click', event => {
      const btn = event.target.closest('[data-extreme-window]');
      if (btn) {
        state.extremeWindow[state.extremeMarket] = btn.dataset.extremeWindow;
        renderExtremeView();
      }
    });
    $('#extreme-market-switch').addEventListener('click', event => {
      const btn = event.target.closest('[data-extreme-market]');
      if (!btn) return;
      if (state.extremeMarket !== btn.dataset.extremeMarket) closeExtremeEditors();
      state.extremeMarket = btn.dataset.extremeMarket;
      renderExtremeView();
      if (stockDirectoryVisible()) refreshStockExtremeDirectory();
    });
    $('#extreme-stock-search').addEventListener('input', event => changeStockDirectory(event.target.value.trim(), 0, true));
    $('#extreme-stock-search').addEventListener('keydown', event => {
      if (event.key !== 'Enter') return;
      event.preventDefault();
      changeStockDirectory(event.target.value.trim(), 0);
    });
    for (const [id, direction] of [['prev', -1], ['next', 1]]) {
      $(`#extreme-stock-${id}`).addEventListener('click', event => {
        if (!event.currentTarget.disabled) changeStockDirectory(stockDirectory.query, stockDirectory.offset + direction * stockDirectoryLimit);
      });
    }
    $('#extreme-crypto-filter').addEventListener('click', event => {
      const btn = event.target.closest('[data-extreme-crypto]');
      if (!btn) return;
      state.extremeCrypto = btn.dataset.extremeCrypto;
      renderExtremeView();
    });
    $('#extreme-spot-search').addEventListener('input', event => changeSpotDirectory(event.target.value.trim(), 0, true));
    $('#extreme-spot-search').addEventListener('keydown', event => {
      if (event.key !== 'Enter' || event.isComposing) return;
      event.preventDefault();
      changeSpotDirectory(event.target.value.trim(), 0);
    });
    for (const [id, direction] of [['prev', -1], ['next', 1]]) {
      $(`#extreme-spot-${id}`).addEventListener('click', event => {
        if (!event.currentTarget.disabled) changeSpotDirectory(spotDirectory.query, spotDirectory.page.offset + direction * spotDirectoryLimit);
      });
    }
    $('#extreme-toggle-control').addEventListener('click', event => {
      const btn = event.target.closest('[data-extreme-notify]');
      const market = state.extremeMarket;
      if (!btn || btn.disabled) return;
      (state.extremeEdits[market] ??= {}).notifications = btn.dataset.extremeNotify === 'true';
      if (!extremeSaving(market, 'notifications') && !state.conflict) setExtremeNotice(market, 'notifications', '');
      renderExtremeSettings();
      updateFormState();
    });
    for (const [section, info] of Object.entries(extremeSections)) {
      $(info.button).addEventListener('click', () => saveExtremeSettings(section));
      $(info.toggle).addEventListener('click', event => showExtremeEditor(event.currentTarget, event.currentTarget.getAttribute('aria-expanded') === 'false'));
    }
    $('#reload-extreme-btn').addEventListener('click', () => reloadSettings());
    $('.extreme-thresholds-grid').addEventListener('input', event => {
      const market = state.extremeMarket;
      if (event.target.disabled) return;
      (state.extremeEdits[market] ??= {}).thresholds = Object.fromEntries(extremeWindows.map(win => [win, $(`#extreme-thresh-${win}`).value]));
      if (!extremeSaving(market, 'thresholds') && !state.conflict) setExtremeNotice(market, 'thresholds', '');
      renderExtremeSettings();
    });
    document.querySelectorAll('[data-tab]').forEach(button => button.addEventListener('click', () => { state.tab = button.dataset.tab; updateView(); }));
    document.querySelectorAll('[data-market-switch]').forEach(button => button.addEventListener('click', () => { state.market = button.dataset.marketSwitch; updateView(); }));
    updateView();
    $('#settings-form').addEventListener('input', event => {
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
    for (const market of markets) {
      $(`#add-${market}-strategy`).addEventListener('click', () => {
        if (strategyCards(market).length >= 10) return;
        const ids = new Set(strategyCards(market).map(card => readStrategy(card).id));
        let serial = 1;
        while (ids.has(`s${serial}`)) serial += 1;
        const card = addStrategy(market, { id: `s${serial}`, window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m' }, true);
        updateFormState();
        card.querySelector('[data-duration-value="window"]').focus();
      });
      $(`#${market}-strategies`).addEventListener('click', event => {
        const button = event.target.closest('[data-action="remove-strategy"]');
        if (!button) return;
        const card = button.closest('.strategy-card');
        const id = readStrategy(card).id;
        if (!window.confirm(`移除${marketLabels[market]}策略「${id}」？所有本市场标的将不再应用此条件，保存后生效。`)) return;
        card.remove();
        updateFormState();
        $(`#add-${market}-strategy`).focus();
      });
    }
    $('#reload-button').addEventListener('click', () => reloadSettings());
    $('#conflict-reload').addEventListener('click', () => reloadSettings());
    $('#refresh-status').addEventListener('click', refreshStatus);
    $('#refresh-webhook-test').addEventListener('click', refreshWebhookStatus);
    $('#test-webhook').addEventListener('click', testWebhook);
    $('#watch-search').addEventListener('input', renderWatchTable);
    $('#watch-table').addEventListener('click', event => {
      const sort = event.target.closest('[data-sort]');
      if (sort) {
        state.sortDirection = state.sort === sort.dataset.sort ? -state.sortDirection : 1;
        state.sort = sort.dataset.sort;
        renderWatchTable();
        return;
      }
      const alertButton = event.target.closest('[data-alert-symbol]');
      if (alertButton) { openAlertDialog(state.market, alertButton.dataset.alertSymbol); return; }
      const button = event.target.closest('[data-remove-symbol]');
      if (!button) return;
      saveWatchlist(state.market, state.baseline.markets[state.market].symbols.filter(symbol => symbol !== button.dataset.removeSymbol));
    });
    updateFormState();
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
      for (const value of ['15m', '1h', '4h', '1d', '7d']) {
        const button = textNode('button', value, 'preset-button'); button.type = 'button'; button.dataset.windowPreset = value;
        button.addEventListener('click', () => {
          raw.value = value;
          sync();
          updateFormState();
          const card = raw.closest('.strategy-card');
          if (card) syncConditionSummary(card);
        });
        presets.append(button);
      }
      container.after(presets);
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

  function resultChange(result) {
    if (!result) return undefined;
    if ((stockQuote(result) || result.market === 'alpaca' && equityStocks()) && (!['observed', 'triggered', 'evaluation_error'].includes(result.status) || !(result.price > 0) || !(result.anchor_price > 0))) return undefined;
    if (typeof result.change_percent === 'number' && Number.isFinite(result.change_percent)) return result.change_percent;
    const positive = value => typeof value === 'number' && Number.isFinite(value) && value > 0;
    return positive(result.price) && positive(result.anchor_price) && ['observed', 'triggered', 'evaluation_error'].includes(result.status) ? 0 : undefined;
  }

  function aggregateWindow(results, window) {
    const matching = results.filter(result => sameDuration(window, result.window));
    const positive = value => typeof value === 'number' && Number.isFinite(value) && value > 0;
    const valid = matching.filter(result => ['observed', 'triggered', 'evaluation_error'].includes(result.status) && positive(result.price) && positive(result.anchor_price) && resultChange(result) !== undefined);
    const first = valid[0];
    const conflict = valid.some(result => result.anchor_price !== first.anchor_price || (result.anchor_time || '') !== (first.anchor_time || '') || result.price !== first.price || resultChange(result) !== resultChange(first));
    return { results: matching, conflict, change: conflict ? undefined : resultChange(first) };
  }

  // Directory references never replace the alert quote, aggregates or sort keys.
  function stockWatchReferences() {
    const items = state.stockWatchDisplay;
    const saved = state.baseline?.markets.alpaca.symbols || [];
    if (!equityStocks() || state.market !== 'alpaca' || !Array.isArray(items)) return new Map();
    const seen = new Set();
    // Exact identities only: reject ambiguous or out-of-watchlist payloads as a whole.
    for (const item of items) {
      if (!item || typeof item.symbol !== 'string' || !saved.includes(item.symbol) || seen.has(item.symbol)) return new Map();
      seen.add(item.symbol);
    }
    const validTime = value => {
      const source = parseSourceTime(value);
      const time = source?.date.getTime(), now = Date.now();
      // Date truncates sub-milliseconds; do not admit a lexically future source.
      return Number.isFinite(time) && (time < now || time === now && !/[1-9]/.test(source.fraction.slice(4)));
    };
    return new Map(items.filter(item => item.display_only === true &&
      (item.market === undefined || item.market === 'binance_stocks') &&
      ['fresh', 'snapshot', 'historical'].includes(item.state) && ['bid', 'price'].includes(item.price_kind) &&
      Number.isFinite(item.price) && item.price > 0 &&
      (item.state === 'snapshot' || !missingTime(item.queried_at)
        ? item.price_kind === 'bid' && item.state !== 'fresh' && missingTime(item.quote_time) && validTime(item.queried_at)
        : validTime(item.quote_time))).map(item => [item.symbol, item]));
  }

  function stockWatchReferenceLabel(item) {
    const snapshot = !missingTime(item.queried_at);
    const kind = snapshot ? (item.state === 'historical' ? '历史买一快照' : '买一快照')
      : item.state === 'historical' ? (item.price_kind === 'bid' ? '历史买一' : '历史原价')
      : item.price_kind === 'bid' ? '买一参考' : '原价参考';
    const cached = state.statusOffline || !state.stockWatchDisplayCurrent || state.binanceCatalogKnownMissing;
    return `${cached ? '上次读取 · 非实时 · ' : ''}${kind} · 仅展示 · 不用于警报`;
  }

  function renderWatchTable() {
    if (!$('#watch-table')) return;
    const focused = document.activeElement;
    const focusSort = focused.closest('#watch-table') ? focused.dataset.sort : undefined;
    const focusRemove = focused.closest('#watch-table') ? focused.dataset.removeSymbol : undefined;
    const focusAction = focused.closest('#watch-table') && focused.dataset.alertSymbol !== undefined ? 'alertSymbol' : undefined;
    const focusSymbol = focusAction ? focused.dataset[focusAction] : undefined;
    const market = state.market;
    const table = $('#watch-table');
    const sameMarket = table.dataset.market === market;
    const openQuotes = new Set(sameMarket ? [...table.querySelectorAll('tbody tr[data-symbol]')].filter(row => row.querySelector('.quote-details')?.open).map(row => row.dataset.symbol) : []);
    const focusQuote = sameMarket && focused.matches('.quote-details > summary') ? focused.closest('tr')?.dataset.symbol : undefined;
    table.dataset.market = market;
    const saved = state.baseline?.markets[market] || { symbols: [], strategies: [] };
    const alertsFor = symbol => state.baseline?.alerts?.find(alert => alert.market === market && alert.symbol === symbol)?.strategies || [];
    const windowStrategies = state.modern ? (state.baseline.alerts || []).filter(alert => alert.market === market).flatMap(alert => alert.strategies) : saved.strategies;
    const windows = windowStrategies.map(strategy => strategy.window).filter((window, index, list) => list.findIndex(other => sameDuration(window, other)) === index);
    const head = document.createElement('tr');
    const columns = [['标的', 'symbol'], [market === 'alpaca' && equityStocks() ? '参考价（USD）' : market === 'alpaca' && equityFutures() ? '最新价（USDT）' : '最新价', 'price'], ...windows.map((window, index) => [readableDuration(window), `change:${index}`]), ['状态', 'status'], ['操作', '']];
    for (const [title, key] of columns) {
      const cell = textNode('th', '');
      cell.scope = 'col';
      cell.dataset.column = key.startsWith('change:') ? 'change' : key || 'actions';
      if (key) {
        const button = textNode('button', `${title}${state.sort === key ? state.sortDirection === 1 ? ' ↑' : ' ↓' : ''}`, 'sort-button');
        button.type = 'button';
        button.dataset.sort = key;
        cell.append(button);
        cell.setAttribute('aria-sort', state.sort === key ? state.sortDirection === 1 ? 'ascending' : 'descending' : 'none');
      } else cell.textContent = title;
      head.append(cell);
    }
    $('#watch-table thead').replaceChildren(head);
    const fragment = document.createDocumentFragment();
    const labels = { credentials_required: '警报未启用 · 需要数据凭据', observed: '已观察', triggered: '达到阈值 ≠ 已送达', unavailable: '休市或数据不可用', stale: '行情过期或无效', warming_up: '等待历史参考价', invalid_reference: '历史参考价无效', storage_error: '数据存储异常', evaluation_error: '规则评估异常', market_closed: '市场休市 · 不可评估', market_halted: '市场停牌或暂停 · 不可评估', disconnected: '行情连接已断开 · 不可评估', wide_spread: wideSpreadLabel };
    const query = canonicalSymbol($('#watch-search').value, market);
    const matching = saved.symbols.filter(symbol => canonicalSymbol(symbol, market).includes(query));
    const symbolWindows = symbol => state.modern ? alertsFor(symbol).map(strategy => strategy.window) : windows;
    const resultsFor = symbol => (state.lastStatus?.last_results || []).filter(result => result && result.market === market && result.symbol === symbol && symbolWindows(symbol).some(window => sameDuration(window, result.window)));
    const quoteFor = symbol => (state.lastStatus?.watch_quotes || []).find(quote => quote && quote.market === market && quote.symbol === symbol);
    const stockReferences = stockWatchReferences();
    const quoteLabels = { watching: '正在观察', delayed: '公开参考 · 可能延迟/休市 · 不用于警报', stale: '行情过期或无效', unavailable: '行情暂不可用', market_closed: '市场休市 · 不可评估', market_halted: '市场停牌或暂停 · 不可评估', disconnected: '行情连接已断开 · 不可评估', credentials_required: '警报需要数据凭据', wide_spread: wideSpreadLabel };
    const rows = new Map(matching.map(symbol => {
      const results = resultsFor(symbol);
      const quote = quoteFor(symbol);
      const displayOnly = quote?.status === 'wide_spread';
      const recovering = quote?.status === 'watching' && stockQuote(quote) && results.some(r => r.status === 'wide_spread' && Date.parse(quote.quote_time) >= Date.parse(r.quote_time));
      const spreadStatus = displayOnly ? wideSpreadLabel : recovering ? spreadRecoveryLabel : '';
      return [symbol, { results, spreadStatus, windows: windows.map(window => aggregateWindow(results, window)) }];
    }));
    const sortValue = symbol => {
      const { results, spreadStatus, windows: aggregates } = rows.get(symbol);
      if (state.sort === 'symbol') return symbol;
      if (state.sort === 'status') return spreadStatus || quoteLabels[quoteFor(symbol)?.status] || results.map(result => labels[result.status] || result.status).join(' / ') || '待采集';
      if (state.sort === 'price') { const price = (quoteFor(symbol) || results.find(result => typeof result.price === 'number' && Number.isFinite(result.price) && result.price > 0))?.price; return typeof price === 'number' && Number.isFinite(price) && price > 0 ? price : undefined; }
      if (!spreadStatus && state.sort.startsWith('change:')) return aggregates[Number(state.sort.split(':')[1])]?.change;
      return undefined;
    };
    if (state.sort) matching.sort((left, right) => {
      const a = sortValue(left), b = sortValue(right);
      if (a === undefined || b === undefined) return a === b ? 0 : a === undefined ? 1 : -1;
      return (typeof a === 'number' ? a - b : String(a).localeCompare(String(b))) * state.sortDirection;
    });
    for (const symbol of matching) {
      const { results, spreadStatus, windows: aggregates } = rows.get(symbol);
      const row = document.createElement('tr');
      row.dataset.symbol = symbol;
      const pending = !symbols(market).includes(symbol);
      const symbolCell = textNode('th', `${symbol}${pending ? ' · 待移除' : ''}`);
      symbolCell.scope = 'row'; symbolCell.dataset.column = 'symbol'; symbolCell.dataset.label = '标的';
      row.append(symbolCell);
      const quote = quoteFor(symbol);
      const price = quote || results.find(result => typeof result.price === 'number' && Number.isFinite(result.price) && result.price > 0);
      const originalTime = parseSourceTime(price?.quote_time)?.date.getTime();
      const freshOriginal = stockQuote(price) && Number.isFinite(price.price) && price.price > 0 &&
        !state.statusOffline && !state.stockRankNeedsRefresh &&
        ['watching', 'observed', 'triggered', 'evaluation_error', 'wide_spread'].includes(price.status) &&
        originalTime <= Date.now() && Date.now() - originalTime <= stockRankMaxAge;
      const reference = !freshOriginal ? stockReferences.get(symbol) : null;
      const cell = textNode('td', '', 'numeric quote-cell');
      cell.append(textNode('span', reference ? stockAmount(reference.price) : price && typeof price.price === 'number' && Number.isFinite(price.price) && price.price > 0 ? displayNumber(price.price, quoteCurrency(price)) : '—', 'quote-price'));
      if (reference) cell.append(textNode('small', stockWatchReferenceLabel(reference), 'quote-time quote-provenance'));
      else if (market === 'alpaca' && equityStocks() && price?.price > 0) cell.append(textNode('small', `${freshOriginal ? '原警报报价 · 买卖报价中间价' : '历史原警报报价 · 买卖报价中间价 · 仅参考'}${state.statusOffline || state.stockRankNeedsRefresh ? ' · 上次读取 · 非实时' : ''}`, 'quote-time quote-provenance'));
      const stampTime = reference ? reference.queried_at || reference.quote_time : price?.quote_time;
      if (!missingTime(stampTime)) {
        const stamp = sourceTime(stampTime, 'quote-stamp');
        if (stamp.matches('time')) stamp.title = stamp.textContent;
        stamp.prepend(reference ? reference.queried_at ? '查询时间：' : reference.state === 'historical' ? '历史源时间：' : '源时间：' : '报价 ');
        cell.append(stamp);
      }
      if (reference || quote || stockQuote(price) || price?.feed === 'binance-equity-perp-last') {
        const details = textNode('details', '', 'quote-details');
        details.open = openQuotes.has(symbol);
        details.append(textNode('summary', '报价详情'));
        if (reference) {
          details.append(textNode('small', `展示参考价：${stockAmount(reference.price)} · ${stockWatchReferenceLabel(reference)}`, 'quote-time'));
          const when = textNode('small', reference.queried_at ? '展示价查询时间（非报价时间）：' : '展示价源时间：', 'quote-time');
          when.append(sourceTime(reference.queried_at || reference.quote_time));
          details.append(when, textNode('small', `展示市场阶段：${stockPhase(reference)}`, 'quote-time'));
          details.append(textNode('small', `原警报报价：${stockAmount(price?.price)} · 原观察状态：${quote?.status || price?.status || '未返回'}`, 'quote-time'));
        }
        if (quote || stockQuote(price)) {
          const when = textNode('small', '报价时间：', 'quote-time');
          when.append(sourceTime(price.quote_time));
          details.append(when);
        }
        if (price?.feed === 'binance-equity-perp-last') details.append(textNode('small', '币安永续实际成交 · binance-equity-perp-last', 'quote-time'));
        if (stockQuote(price)) {
          details.append(textNode('small', `买价：${stockAmount(price.bid)} · 卖价：${stockAmount(price.ask)}`, 'quote-time stock-bbo'));
          if (Number.isFinite(price.bid) && price.bid > 0 && Number.isFinite(price.ask) && price.ask >= price.bid && Number.isFinite(price.price) && price.price > 0) {
            const spread = (price.ask - price.bid) / price.price * 100;
            const cap = price.spread_limit_percent;
            const rounded = spread.toFixed(2);
            const measured = spread > 0 && spread < .01 ? '<0.01' : price.status === 'wide_spread' && +rounded <= cap ? `>${cap}` : rounded;
            const limit = Number.isFinite(cap) && cap > 0 ? `（警报上限 ${cap}%）` : '';
            details.append(textNode('small', `价差：${measured}%${limit}`, 'quote-time'));
          }
          details.append(textNode('small', `市场阶段：${stockPhase(price)} · 交易状态：${typeof price.trading_status === 'string' && price.trading_status ? price.trading_status : '未知'}`, 'quote-time stock-session'));
          details.append(textNode('small', '买卖报价中间价 · binance-stock-midpoint', 'quote-time'));
          if (['market_closed', 'market_halted', 'disconnected', 'stale', 'unavailable'].includes(price.status)) details.append(textNode('small', '保留报价 · 当前不可评估', 'quote-time'));
          if (price.status === 'wide_spread') details.append(textNode('small', '仅展示，不参与警报或历史参考价', 'quote-time'));
        }
        cell.append(details);
      }
      cell.dataset.column = 'price';
      cell.dataset.label = columns[1][0];
      row.append(cell);
      for (const [index, window] of windows.entries()) {
        const aggregate = aggregates[index];
        const change = spreadStatus ? undefined : aggregate.change;
        const changeText = !spreadStatus && aggregate.conflict ? '多参考' : typeof change !== 'number' ? '—' : change !== 0 && Math.abs(change) < 0.01 ? `${change > 0 ? '+' : '-'}<0.01%` : `${change > 0 ? '+' : ''}${change.toLocaleString('zh-CN', {maximumFractionDigits: 2})}%`;
        const cell = textNode('td', changeText, `numeric ${change > 0 ? 'positive' : change < 0 ? 'negative' : ''}`);
        cell.dataset.column = 'change';
        cell.dataset.label = `${readableDuration(window)}涨跌幅`;
        cell.title = spreadStatus || `${readableDuration(window)}：${aggregate.conflict ? '参考不一致；' : ''}${aggregate.results.map(result => stockWarmup(result) || labels[result.status] || result.status).join(' / ') || '待采集'}`;
        row.append(cell);
      }
      const statuses = spreadStatus ? [] : results.map(result => stockWarmup(result) || labels[result.status] || `未知状态（${result.status || '未返回'}）`);
      if (quote) {
        statuses.unshift(spreadStatus || quoteLabels[quote.status] || '观察状态未知');
        if (quote.feed === 'yahoo-public' && quote.status !== 'delayed') statuses.push(quoteLabels.delayed);
      }
      if (state.modern ? !alertsFor(symbol).length : !saved.strategies.length) statuses.push('仅观察 · 未配置警报');
      if (!spreadStatus && aggregates.some(aggregate => aggregate.conflict)) statuses.push('参考不一致');
      if (symbolWindows(symbol).some(window => !results.some(result => sameDuration(window, result.window)))) statuses.push('部分窗口待采集');
      const statusText = statuses.length ? [...new Set(statuses)].join(' / ') : saved.strategies.length ? '待采集' : '仅观察 · 未配置警报';
      const statusCell = textNode('td', '', `row-status${state.statusOffline || quote && !['watching', 'delayed'].includes(quote.status) || aggregates.some(aggregate => aggregate.conflict) || results.some(result => !['observed', 'warming_up'].includes(result.status)) ? ' degraded' : ''}`);
      const historyWindows = spreadStatus ? [] : results.filter(result => result.status === 'warming_up').map(result => result.window).filter((window, index, list) => list.findIndex(other => sameDuration(window, other)) === index);
      const history = historyWindows.length ? `积累历史：${historyWindows.map(window => readableDuration(window).replace(/\s/g, '')).join('、')}` : '';
      const visibleStatuses = [...new Set(statuses)].filter(text => !['正在观察', '已观察', '等待历史参考价'].includes(text) && !text.startsWith('积累股票历史（需 '));
      const priority = text => {
        if (text.includes('连接已断开')) return 0;
        if (text.includes('停牌或暂停')) return 1;
        if (text.includes('市场休市')) return 2;
        if (text.includes('未知')) return 3;
        if (text.includes('过期') || text.includes('不可用') || text === spreadStatus) return 4;
        if (text.includes('异常') || text.includes('无效') || text.includes('未启用') || text.includes('需要数据凭据')) return 5;
        if (text.includes('达到阈值')) return 6;
        if (text.includes('参考不一致')) return 7;
        return 8;
      };
      visibleStatuses.sort((left, right) => priority(left) - priority(right));
      const compact = [...visibleStatuses, ...(history ? [history] : [])];
      if (!compact.length) compact.push(statuses.includes('已观察') ? '已观察' : quote?.status === 'watching' ? '正在观察' : statusText);
      statusCell.append(textNode('span', `${state.statusOffline ? '离线 · 上次：' : ''}${compact[0]}`, 'status-primary'));
      statusCell.append(textNode('span', compact.slice(1).join(' / '), 'status-secondary'));
      statusCell.append(textNode('span', state.statusOffline ? `离线 · 上次：${statusText}` : statusText, 'sr-only'));
      statusCell.dataset.column = 'status'; statusCell.dataset.label = '状态'; row.append(statusCell);
      const action = document.createElement('td');
      action.dataset.column = 'actions'; action.dataset.label = '操作';
      const actionGroup = textNode('div', '', 'watch-actions');
      action.append(actionGroup);
      if (state.modern) {
        const configured = alertsFor(symbol).length > 0;
        const alert = textNode('button', configured ? '警报 · 已配置' : '警报 · 未配置', `button alert-action ${configured ? 'configured' : 'unconfigured'}`);
        alert.type = 'button'; alert.dataset.alertSymbol = symbol;
        alert.disabled = alertMutationBlocked();
        alert.title = configured ? '编辑此标的已保存警报' : '自定义设置：为此标的配置警报';
        actionGroup.append(alert);
      }
      const remove = textNode('button', pending ? '待移除' : '移除观察', 'button quiet danger-text');
      remove.type = 'button';
      remove.dataset.removeSymbol = symbol;
      remove.disabled = pending || state.watchSaving || state.extremeSaving || state.saving || state.loading || state.loggingOut || state.conflict;
      remove.setAttribute('aria-label', `移除观察 ${symbol}`);
      remove.title = `从自选列表中移除 ${symbol}`;
      actionGroup.append(remove);
      row.append(action);
      fragment.append(row);
    }
    $('#watch-table tbody').replaceChildren(fragment);
    $('#watch-empty').hidden = matching.length > 0;
    $('#watch-empty').textContent = saved.symbols.length ? '没有匹配的已保存自选。' : '此市场没有已保存自选。添加观察即可开始，无需警报或凭据。';
    const changed = JSON.stringify(symbols(market)) !== JSON.stringify(saved.symbols);
    message($('#watch-draft-note'), changed ? '自选草稿已更改；表中仍为服务器已保存列表。保存后应用，未保存的新代码不显示行情。' : '', 'warning');
    if (focusQuote !== undefined) {
      [...table.querySelectorAll('tbody tr[data-symbol]')].find(row => row.dataset.symbol === focusQuote)?.querySelector('.quote-details > summary')?.focus({ preventScroll: true });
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
    if (!state.baseline || state.watchSaving || state.extremeSaving || state.saving || state.loading || state.loggingOut || state.conflict || state.webhookTesting) return;
    const notice = $(`#${market}-symbol-message`);
    if (JSON.stringify(symbols(market)) !== JSON.stringify(state.baseline.markets[market].symbols)) {
      message(notice, '此市场完整列表有未保存草稿；请先保存或放弃列表编辑，再即时添加或移除。其他策略和凭据草稿不受影响。', 'warning');
      return;
    }
    const epoch = state.epoch;
    const expected = { ...state.baseline, markets: { ...state.baseline.markets, [market]: { ...state.baseline.markets[market], symbols: wanted } } };
    state.watchSaving = true;
    updateFormState();
    message(notice, '正在保存观察列表并读回核对…');
    let accepted = false;
    try {
      const result = await api('/api/watchlist', { method: 'POST', body: { revision: state.revision, market, symbols: wanted } });
      if (epoch !== state.epoch) return;
      accepted = true;
      if (typeof result.revision !== 'string' || !result.revision) throw new Error('missing revision');
      const verified = safeSettings(await api('/api/settings'));
      if (epoch !== state.epoch) return;
      const expectedAlerts = state.modern ? expected.alerts.filter(alert => alert.market !== market || wanted.includes(alert.symbol)) : [];
      if (verified.revision !== result.revision || !sameSavedSettings(expected, verified) || verified.webhook_configured !== expected.webhook_configured || verified.alpaca_configured !== expected.alpaca_configured || state.modern && (!sameAlerts(expectedAlerts,verified.alerts || []) || JSON.stringify(expected.webhooks) !== JSON.stringify(verified.webhooks))) throw new Error('readback mismatch');
      // Merge saved baseline only. Never remount editors or clear unrelated secrets.
      state.baseline = verified;
      state.revision = verified.revision;
      invalidateRuntimeStatus();
      $(`#${market}-symbols`).value = verified.markets[market].symbols.join('\n');
      $('#revision-label').textContent = `版本 ${verified.revision}`;
      if (input) input.value = '';
      if (state.modern) for (const alert of expected.alerts) { if (alert.market === market && !wanted.includes(alert.symbol)) state.alertDrafts.delete(alertKey(market,alert.symbol)); }
      message(notice, '观察列表已保存并核对；未保存的警报与连接草稿仍保留。', 'success');
      refreshWebhookStatus();
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。未保存更改已清除。', 'error'); return; }
      const uncertain = accepted || !error.status || error.status >= 500;
      if (error.status === 409 || uncertain) state.conflict = true;
      message(notice, error.status === 409 ? '配置已变化；本地草稿仍保留，请重新载入后检查，不会自动覆盖。' : uncertain ? '观察保存结果未能核对；请重新载入确认，暂不重复提交。本地草稿仍保留。' : '观察列表未保存，请检查代码、数量或访问权限；输入与草稿仍保留。', 'error');
    } finally {
      if (epoch === state.epoch) { state.watchSaving = false; updateFormState(); }
    }
  }

  function renderTemplates() {
    const list = $('#template-list');
    if (!list) return;
    list.replaceChildren();
    const templates = state.templateDrafts;
    if ($('#templates-empty')) $('#templates-empty').hidden = templates.length > 0;
    const saved = state.baseline?.templates || [];
    state.templateDirty = !sameTemplates(templates, saved);
    if ($('#save-templates-button')) {
      $('#save-templates-button').disabled = !state.templateDirty || state.watchSaving || state.extremeSaving || state.saving || state.conflict;
    }
    for (const tpl of templates) {
      const card = textNode('article', '', 'template-card');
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
          body.append(textNode('span', `${readableDuration(s.window)} ${dirText} ≥ ${s.threshold_percent}%${target ? ` · ${target.name}` : ''}`, 'template-condition-pill'));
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
    return state.templateDrafts;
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
    const dir = dirSelect?.value || 'both';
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
    const alertCards = $('#alert-conditions')?.querySelectorAll('.strategy-card') || [];
    const addAlertBtn = $('#add-alert-condition');
    const alertEmpty = $('#alert-conditions-empty');
    if (alertEmpty) alertEmpty.hidden = alertCards.length > 0;
    if (addAlertBtn) {
      addAlertBtn.disabled = alertCards.length >= 10;
      addAlertBtn.textContent = alertCards.length >= 10 ? '＋ 添加条件（已达 10 条上限）' : '＋ 添加条件';
    }

    const tplCards = $('#template-conditions')?.querySelectorAll('.strategy-card') || [];
    const addTplBtn = $('#add-template-condition');
    const tplEmpty = $('#template-conditions-empty');
    if (tplEmpty) tplEmpty.hidden = tplCards.length > 0;
    if (addTplBtn) {
      addTplBtn.disabled = tplCards.length >= 10;
      addTplBtn.textContent = tplCards.length >= 10 ? '＋ 添加条件（已达 10 条上限）' : '＋ 添加条件';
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

  function addTemplateCondition(strategy = null, startExpanded = false) {
    const cards = [...$('#template-conditions').querySelectorAll('.strategy-card')];
    if (cards.length >= 10) return;
    const ids = new Set(cards.map(readStrategy).map(item => item.id));
    let serial = 1; while (ids.has(`s${serial}`)) serial++;
    const values = strategy || { id: `s${serial}`, window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: '' };
    const card = addStrategy(null, values, !strategy);
    card.classList.add('condition-card');
    $('#template-conditions').append(card);
    card.querySelector('[data-role="strategy-title"]').textContent = `条件 ${cards.length + 1}`;

    const select = document.createElement('select'); select.dataset.field = 'webhook_id'; select.id = `template-target-${++state.strategySerial}`;
    const label = textNode('label', '默认通知目标（可选）'); label.htmlFor = select.id;
    const empty = textNode('option', '无默认目标（套用时手动选择）'); empty.value = ''; select.append(empty);
    for (const target of state.baseline?.webhooks || []) { const option = textNode('option', target.name + (target.configured ? '' : '（未配置地址）')); option.value = target.id; option.disabled = !target.configured; select.append(option); }
    select.value = values.webhook_id || '';
    const field = textNode('div', '', 'field'); field.append(label, select);
    const targetSlot = card.querySelector('[data-role="target-slot"]');
    if (targetSlot) targetSlot.append(field); else card.append(field);

    const toggleBtn = card.querySelector('[data-action="toggle-edit"]');
    const editor = card.querySelector('[data-role="strategy-editor"]');
    const editorFooter = card.querySelector('[data-role="editor-footer"]');
    if (toggleBtn) toggleBtn.hidden = false;
    if (editorFooter) editorFooter.hidden = false;
    if (editor) {
      editor.hidden = !startExpanded;
      if (toggleBtn) toggleBtn.textContent = startExpanded ? '收起' : '设置';
    }

    syncConditionSummary(card);
    syncConditionState();
    if (startExpanded) card.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' });
  }

  function readTemplateConditions() {
    return [...$('#template-conditions').querySelectorAll('.strategy-card')].map(card => ({ ...readStrategy(card), webhook_id: card.querySelector('[data-field="webhook_id"]')?.value || '' }));
  }

  function openTemplateDialog(templateId = null) {
    if (state.watchSaving || state.extremeSaving || state.saving) return;
    state.templateEditor = templateId;
    const tpl = templateId ? state.templateDrafts.find(t => t.id === templateId) : null;
    const edit = state.templateEdits.get(templateId || '__new__');
    $('#template-dialog-title').textContent = tpl ? '编辑警报模板' : '新增警报模板';
    $('#template-name-input').value = edit ? edit.name : tpl ? tpl.name : '';
    $('#template-conditions').replaceChildren();
    if (edit) {
      $('#template-conditions').append(...edit.nodes);
    } else if (tpl && tpl.strategies.length > 0) {
      tpl.strategies.forEach((strat) => addTemplateCondition(strat, false));
    } else {
      addTemplateCondition(null, true);
    }
    syncConditionState();
    $('#template-dialog').hidden = false;
    state.templateEditorInitial = edit ? edit.initial : templateEditorFingerprint();
    $('#runtime-toggle').inert = true;
    $('#app-view .topbar').inert = true; $('#settings-form').inert = true; $('.section-nav').inert = true;
    message($('#template-message'), '');
    $('#template-name-input').focus();
  }

  function templateEditorFingerprint() {
    return JSON.stringify([$('#template-name-input').value, [...$('#template-conditions').querySelectorAll('input,select,textarea')].map(input => [input.dataset.field || input.id, input.value])]);
  }

  function closeTemplateDialog(force = false) {
    if (force !== true && !$('#template-dialog').hidden) {
      state.templateEdits.set(state.templateEditor || '__new__', { name: $('#template-name-input').value, nodes: [...$('#template-conditions').children], initial: state.templateEditorInitial, dirty: templateEditorFingerprint() !== state.templateEditorInitial });
    }
    $('#template-dialog').hidden = true;
    $('#runtime-toggle').inert = false;
    $('#app-view .topbar').inert = false; $('#settings-form').inert = false; $('.section-nav').inert = false;
    state.templateEditor = null;
    updateFormState();
  }

  function confirmTemplateEdit() {
    const name = $('#template-name-input').value.trim();
    if (!name || name.length > 80) {
      message($('#template-message'), '模板名称须填写 1–80 个字符。', 'error');
      $('#template-name-input').focus();
      return;
    }
    const strategies = readTemplateConditions();
    const valid = strategies.every(strategy =>
      /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(strategy.id) &&
      ['up', 'down', 'both'].includes(strategy.direction) &&
      Number.isFinite(strategy.threshold_percent) && strategy.threshold_percent > 0 &&
      strategy.reset_ratio > 0 && strategy.reset_ratio < 1 &&
      seconds(strategy.window) >= 60 && seconds(strategy.window) <= 2592000 &&
      seconds(strategy.cooldown) >= 0 && seconds(strategy.anchor_tolerance) > 0 && seconds(strategy.max_price_age) > 0 &&
      (!strategy.webhook_id || state.baseline.webhooks.some(target => target.id === strategy.webhook_id && target.configured))
    );
    if (!valid || new Set(strategies.map(s => s.id)).size !== strategies.length) {
      message($('#template-message'), '请检查条件参数：窗口 1m–30d、正百分比，并选择已配置的通知目标（或留空）。', 'error');
      return;
    }
    const id = state.templateEditor || `tpl_${window.crypto.randomUUID().replace(/-/g, '').slice(0, 16)}`;
    const newTpl = { id, name, strategies };
    const existingIndex = state.templateDrafts.findIndex(t => t.id === id);
    if (existingIndex >= 0) {
      state.templateDrafts[existingIndex] = newTpl;
    } else {
      if (state.templateDrafts.length >= 30) {
        message($('#template-message'), '最多支持 30 个模板。', 'error');
        return;
      }
      state.templateDrafts.push(newTpl);
    }
    state.templateEdits.delete(state.templateEditor || '__new__');
    closeTemplateDialog(true);
    renderTemplates();
    updateFormState();
    message($('#templates-message'), `模板「${name}」已添加；可在标的警报直接套用，点击上方「保存模板变更」持久保存。`, 'info');
  }

  function removeTemplate(templateId) {
    if (state.watchSaving || state.extremeSaving || state.saving) return;
    const tpl = state.templateDrafts.find(t => t.id === templateId);
    if (!tpl) return;
    if (!window.confirm(`确认删除警报模板「${tpl.name}」？已应用此模板的标的不受影响。`)) return;
    state.templateDrafts = state.templateDrafts.filter(t => t.id !== templateId);
    state.templateEdits.delete(templateId);
    renderTemplates();
    updateFormState();
  }

  async function saveTemplates() {
    if ($('#save-templates-button').disabled || state.watchSaving || state.extremeSaving || state.saving) return;
    const baseline = state.baseline;
    const payload = state.templateDrafts;
    await independentSave('/api/alert-templates', { templates: payload }, verified =>
      sameSavedSettings(baseline, verified) && sameAlerts(baseline.alerts, verified.alerts || []) &&
      sameTemplates(payload, verified.templates || []),
      $('#templates-message'),
      () => {
        state.templateDrafts = (state.baseline.templates || []).map(t => ({ ...t, strategies: cloneAlertStrategies(t.strategies) }));
        renderTemplates();
      }
    );
  }

  function hasIndependentDrafts(includeExtreme = true) {
    if (includeExtreme && hasExtremeDrafts()) return true;
    if ($('#binance-catalog-key')?.value) return true;
    if ([...state.templateEdits.values()].some(edit => edit.dirty) || ($('#template-dialog') && !$('#template-dialog').hidden && templateEditorFingerprint() !== state.templateEditorInitial)) return true;
    if (!state.modern || !state.baseline) return false;
    if (state.endpointDirty) return true;
    if (state.templateDirty) return true;
    for (const [key, strategies] of state.alertDrafts) {
      const saved = state.baseline.alerts.find(alert => alertKey(alert.market,alert.symbol) === key)?.strategies || [];
      if (!sameAlerts([{ market: 'binance', symbol: 'draft', strategies }],[{ market: 'binance', symbol: 'draft', strategies: saved }])) return true;
    }
    if (state.alertEditor) {
      const { market, symbol } = state.alertEditor;
      const saved = state.baseline.alerts.find(alert => alert.market === market && alert.symbol === symbol)?.strategies || [];
      if (!sameAlerts([{ market, symbol, strategies: readAlertConditions() }],[{ market, symbol, strategies: saved }])) return true;
    }
    return false;
  }
  function readAlertConditions() {
    return [...$('#alert-conditions').querySelectorAll('.strategy-card')].map(card => ({ ...readStrategy(card), webhook_id: card.querySelector('[data-field="webhook_id"]').value }));
  }
  function addAlertCondition(strategy = null, startExpanded = false) {
    const cards = [...$('#alert-conditions').querySelectorAll('.strategy-card')];
    if (cards.length >= 10) return;
    const ids = new Set(cards.map(readStrategy).map(item => item.id));
    let serial = 1; while (ids.has(`s${serial}`)) serial++;
    const values = strategy || { id: `s${serial}`, window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: '' };
    const card = addStrategy(null, values, !strategy);
    card.classList.add('condition-card');
    $('#alert-conditions').append(card);
    card.querySelector('[data-role="strategy-title"]').textContent = `条件 ${cards.length + 1}`;

    const select = document.createElement('select'); select.dataset.field = 'webhook_id'; select.id = `alert-target-${++state.strategySerial}`;
    const label = textNode('label', '通知目标'); label.htmlFor = select.id;
    const empty = textNode('option', '请选择已保存通知目标'); empty.value = ''; select.append(empty);
    const configuredTargets = (state.baseline.webhooks || []).filter(target => target.configured);
    for (const target of state.baseline.webhooks || []) { const option = textNode('option', target.name + (target.configured ? '' : '（未配置地址）')); option.value = target.id; option.disabled = !target.configured; select.append(option); }
    select.value = values.webhook_id || (configuredTargets.length === 1 ? configuredTargets[0].id : '');
    const field = textNode('div', '', 'field'); field.append(label, select);
    const targetSlot = card.querySelector('[data-role="target-slot"]');
    if (targetSlot) targetSlot.append(field); else card.append(field);

    const toggleBtn = card.querySelector('[data-action="toggle-edit"]');
    const editor = card.querySelector('[data-role="strategy-editor"]');
    const editorFooter = card.querySelector('[data-role="editor-footer"]');
    if (toggleBtn) toggleBtn.hidden = false;
    if (editorFooter) editorFooter.hidden = false;
    if (editor) {
      editor.hidden = !startExpanded;
      if (toggleBtn) toggleBtn.textContent = startExpanded ? '收起' : '设置';
    }

    syncConditionSummary(card);
    syncConditionState();
    if (startExpanded) card.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' });
  }
  function findMatchingTemplate(strategies) {
    if (!strategies || strategies.length === 0) return null;
    return availableTemplates().find(tpl => {
      if (tpl.strategies.length !== strategies.length) return false;
      return tpl.strategies.every((s, i) => {
        const e = strategies[i];
        if (!e) return false;
        return sameDuration(s.window, e.window) &&
          s.direction === e.direction &&
          s.threshold_percent === e.threshold_percent &&
          sameDuration(s.cooldown, e.cooldown) &&
          s.reset_ratio === e.reset_ratio &&
          sameDuration(s.anchor_tolerance, e.anchor_tolerance) &&
          sameDuration(s.max_price_age, e.max_price_age) &&
          (s.webhook_id === e.webhook_id || (!s.webhook_id && !e.webhook_id));
      });
    }) || null;
  }

  function openAlertDialog(market, symbol) {
    if (alertMutationBlocked() || !state.baseline.markets[market]?.symbols.includes(symbol)) return;
    state.alertEditor = { market, symbol };
    const key = alertKey(market, symbol);
    const saved = state.baseline.alerts.find(alert => alert.market === market && alert.symbol === symbol)?.strategies || [];
    $('#alert-conditions').replaceChildren();
    const existing = state.alertDrafts.get(key) || saved;
    existing.forEach((strat) => addAlertCondition(strat, false));
    syncConditionState();
    $('#alert-dialog-title').textContent = `${marketLabels[market]} · ${symbol} 警报`;
    $('#alert-target-guidance').hidden = state.baseline.webhooks.some(target => target.configured);

    const select = $('#apply-template-select');
    if (select) {
      select.replaceChildren(textNode('option', '— 选择模板快速填充 —', ''));
      select.firstElementChild.value = '';
      for (const tpl of availableTemplates()) {
        const opt = textNode('option', `${tpl.name} (${tpl.strategies.length}个条件)`);
        opt.value = tpl.id;
        select.append(opt);
      }
      let storedTplId = state.symbolAppliedTemplate.get(key);
      if (!storedTplId) {
        try { storedTplId = localStorage.getItem('mw_applied_tpl_' + key); } catch {}
      }
      let matched = null;
      if (storedTplId) {
        const storedTpl = availableTemplates().find(t => t.id === storedTplId);
        if (storedTpl && findMatchingTemplate(existing)?.id === storedTpl.id) {
          matched = storedTpl;
        }
      }
      if (!matched) {
        matched = findMatchingTemplate(existing);
      }
      select.value = matched ? matched.id : '';
    }
    const clearBtn = $('#clear-symbol-alerts');
    if (clearBtn) clearBtn.hidden = saved.length === 0;

    $('#alert-dialog').hidden = false;
    $('#runtime-toggle').inert = true;
    $('#app-view .topbar').inert = true; $('#settings-form').inert = true; $('.section-nav').inert = true; $('#market-switch').inert = true;
    message($('#alert-message'), '');
    $('#close-alert-dialog').focus();
  }

  function applySelectedTemplate() {
    const select = $('#apply-template-select');
    if (!select || !select.value) {
      message($('#alert-message'), '请先在下拉列表中选择一个警报模板。', 'warning');
      return;
    }
    const tpl = availableTemplates().find(t => t.id === select.value);
    if (!tpl) return;
    const { market, symbol } = state.alertEditor;
    const key = alertKey(market, symbol);
    state.symbolAppliedTemplate.set(key, tpl.id);
    try { localStorage.setItem('mw_applied_tpl_' + key, tpl.id); } catch {}
    $('#alert-conditions').replaceChildren();
    const configuredTargets = (state.baseline?.webhooks || []).filter(w => w.configured);
    tpl.strategies.forEach((s, idx) => {
      const webhook_id = s.webhook_id || (configuredTargets.length === 1 ? configuredTargets[0].id : '');
      addAlertCondition({ ...s, id: `s${idx + 1}`, webhook_id }, false);
    });
    message($('#alert-message'), `已套用模板「${tpl.name}」；可点击小卡片「设置」微调指标，点击右下角保存生效。`, 'success');
    select.value = tpl.id;
    syncConditionState();
    updateFormState();
  }

  async function clearCurrentSymbolAlerts() {
    if (!state.alertEditor || state.watchSaving || state.conflict) return;
    const { market, symbol } = state.alertEditor;
    const saved = state.baseline.alerts.find(alert => alert.market === market && alert.symbol === symbol)?.strategies || [];
    if (!saved.length) {
      closeAlertDialog();
      return;
    }
    if (!window.confirm(`确认清除「${symbol}」的全部警报？\n标的将保留在自选观察中。`)) return;
    const baseline = state.baseline;
    const expected = baseline.alerts.filter(alert => alert.market !== market || alert.symbol !== symbol);
    const normalize = list => [...list].sort((a,b) => alertKey(a.market,a.symbol).localeCompare(alertKey(b.market,b.symbol)));
    await independentSave('/api/symbol-alerts', { market, symbol, strategies: [] }, verified =>
      sameSavedSettings(baseline, verified) && JSON.stringify(baseline.webhooks) === JSON.stringify(verified.webhooks) &&
      sameAlerts(normalize(expected), normalize(verified.alerts || [])),
      $('#alert-message'),
      () => {
        state.alertDrafts.delete(alertKey(market, symbol));
        state.symbolAppliedTemplate.delete(alertKey(market, symbol));
        try { localStorage.removeItem('mw_applied_tpl_' + alertKey(market, symbol)); } catch {}
        closeAlertDialog(true);
      }
    );
  }
  function closeAlertDialog(force = false) {
    const forced = force === true;
    if ((!forced && state.watchSaving) || !state.alertEditor) return;
    const { market, symbol } = state.alertEditor;
    if (!forced) state.alertDrafts.set(alertKey(market, symbol), readAlertConditions());
    $('#alert-dialog').hidden = true;
    $('#runtime-toggle').inert = false;
    $('#app-view .topbar').inert = false; $('#settings-form').inert = false; $('.section-nav').inert = false; $('#market-switch').inert = false;
    state.alertEditor = null;
    updateFormState();
    [...$('#watch-table').querySelectorAll('[data-alert-symbol]')].find(button => button.dataset.alertSymbol === symbol)?.focus();
  }
  function sameAlerts(expected, actual) {
    if (expected.length !== actual.length) return false;
    return expected.every((alert, index) => {
      const other = actual[index];
      return other && alert.market === other.market && alert.symbol === other.symbol && alert.strategies.length === other.strategies.length && alert.strategies.every((strategy, i) => [...strategyFields, 'webhook_id'].every(name => durationFields.has(name) ? sameDuration(strategy[name], other.strategies[i][name]) : strategy[name] === other.strategies[i][name]));
    });
  }
  function mergeVerified(verified) {
    state.baseline = verified; state.revision = verified.revision; invalidateRuntimeStatus();
    $('#revision-label').textContent = `版本 ${verified.revision}`;
    refreshWebhookStatus();
  }
  async function independentSave(path, payload, verify, notice, onSuccess) {
    if (state.saving || state.watchSaving || state.extremeSaving || state.loading || state.loggingOut || state.conflict || state.webhookTesting) return;
    const epoch = state.epoch;
    state.watchSaving = true; updateFormState(); $('#alert-fields').disabled = true;
    message(notice, '正在保存并读回核对…');
    let accepted = false;
    try {
      const result = await api(path, { method: 'POST', body: { revision: state.revision, ...payload } });
      if (epoch !== state.epoch) return;
      accepted = true;
      if (path === '/api/webhooks') for (const card of endpointCards()) { card.querySelector('[data-endpoint-field="url"]').value = ''; card.querySelector('[data-endpoint-field="headers"]').value = ''; }
      const verified = safeSettings(await api('/api/settings'));
      if (epoch !== state.epoch) return;
      if (!result.revision || verified.revision !== result.revision || !verify(verified)) throw new Error('readback mismatch');
      mergeVerified(verified); onSuccess?.();
      message(notice, path === '/api/symbol-alerts' && payload.market === 'alpaca' && payload.strategies.length && verified.equity_source === 'alpaca' && !verified.alpaca_configured ? '保存成功 · 已读回核对。警报未启用：需要 Alpaca 数据凭据；公开参考不用于报警。' : '保存成功 · 已读回核对。', 'success');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      if (accepted || !error.status || error.status >= 500 || error.status === 409) state.conflict = true;
      message(notice, state.conflict ? '保存结果未能核对或配置冲突；草稿仍保留，请重新载入确认，暂不重复提交。' : '未保存：请检查参数、通知目标或引用关系；草稿仍保留。', 'error');
    } finally { if (epoch === state.epoch) { state.watchSaving = false; $('#alert-fields').disabled = false; updateFormState(); } }
  }
  async function saveSymbolAlerts() {
    if (!state.alertEditor || state.watchSaving || state.conflict) return;
    const strategies = readAlertConditions();
    const valid = strategies.every(strategy => /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(strategy.id) && ['up','down','both'].includes(strategy.direction) && Number.isFinite(strategy.threshold_percent) && strategy.threshold_percent > 0 && strategy.reset_ratio > 0 && strategy.reset_ratio < 1 && seconds(strategy.window) >= 60 && seconds(strategy.window) <= 2592000 && seconds(strategy.cooldown) >= 0 && seconds(strategy.anchor_tolerance) > 0 && seconds(strategy.max_price_age) > 0 && state.baseline.webhooks.some(target => target.id === strategy.webhook_id && target.configured));
    if (!valid || new Set(strategies.map(strategy => strategy.id)).size !== strategies.length) { message($('#alert-message'), '请检查条件：窗口 1m–30d、正百分比、唯一 ID、有效时长，并选择已保存的通知目标。', 'error'); return; }
    const { market, symbol } = state.alertEditor;
    if (!state.baseline.dry_run && strategies.length && !window.confirm('保存此标的正式警报可能触发通知或电话，确认继续？')) return;
    const baseline = state.baseline;
    const expected = baseline.alerts.filter(alert => alert.market !== market || alert.symbol !== symbol);
    if (strategies.length) expected.push({ market, symbol, strategies });
    const normalize = list => [...list].sort((a,b) => alertKey(a.market,a.symbol).localeCompare(alertKey(b.market,b.symbol)));
    await independentSave('/api/symbol-alerts', { market, symbol, strategies }, verified => sameSavedSettings(baseline, verified) && JSON.stringify(baseline.webhooks) === JSON.stringify(verified.webhooks) && sameAlerts(normalize(expected), normalize(verified.alerts || [])), $('#alert-message'), () => state.alertDrafts.delete(alertKey(market,symbol)));
  }

  function endpointCards() { return [...$('#endpoint-list').querySelectorAll('.endpoint-card')]; }
  function endpointDraft() {
    return endpointCards().map(card => ({ id: card.dataset.endpointId, name: card.querySelector('[data-endpoint-field="name"]').value, url: card.querySelector('[data-endpoint-field="url"]').value, headers: card.querySelector('[data-endpoint-field="headers"]').value }));
  }
  function endpointState() {
    if (!state.modern || !$('#endpoint-list')) return;
    const draft = endpointDraft();
    const saved = state.baseline.webhooks.map(target => ({ id: target.id, name: target.name, url: '', headers: '' }));
    state.endpointDirty = JSON.stringify(draft) !== JSON.stringify(saved);
    $('#save-endpoints').disabled = !state.endpointDirty || state.watchSaving || state.extremeSaving || state.saving || state.conflict || state.webhookTesting;
    $('#add-endpoint').disabled = draft.length >= 20 || state.watchSaving || state.extremeSaving || state.saving || state.conflict;
    for (const card of endpointCards()) {
      const target = state.baseline.webhooks.find(item => item.id === card.dataset.endpointId);
      const record = state.endpointTests.get(card.dataset.endpointId);
      card.querySelector('[data-test-endpoint]').disabled = !target?.configured || state.endpointDirty || state.dirty || hasIndependentDrafts() || state.watchSaving || state.extremeSaving || state.saving || state.loading || state.conflict || state.webhookTesting || record?.busy === true || record?.blocked === true;
      for (const control of card.querySelectorAll('input,textarea,[data-remove-endpoint]')) control.disabled = state.watchSaving || state.extremeSaving || state.saving || state.webhookTesting;
    }
  }
  function addEndpointCard(target, isNew = false) {
    const card = textNode('article', '', 'endpoint-card'); card.dataset.endpointId = target.id;

    const summary = textNode('div', '', 'endpoint-card-summary');
    const header = textNode('div', '', 'endpoint-card-header');
    const title = textNode('div', '', 'endpoint-card-title');
    const nameText = textNode('span', target.name || '未命名连接', 'endpoint-name-text');
    title.append(nameText);
    const saved = textNode('span', target.configured ? '已配置' : '未配置', `badge ${target.configured ? 'success' : ''}`);
    saved.dataset.endpointSaved = '';
    header.append(title, saved);

    const meta = textNode('div', '', 'endpoint-card-meta');
    meta.append(textNode('span', 'HTTPS Webhook', 'endpoint-meta-item'));
    meta.append(textNode('span', target.configured ? '安全地址已保存（不回显）' : '待配置有效 HTTPS URL', 'endpoint-meta-item'));
    meta.append(textNode('span', target.headers_configured ? '包含认证请求头' : '默认请求头', 'endpoint-meta-item'));
    const refCount = (state.baseline?.alerts || []).flatMap(a => a.strategies).filter(s => s.webhook_id === target.id).length;
    meta.append(textNode('span', `关联 ${refCount} 个标的警报`, 'endpoint-meta-item'));

    const controls = textNode('div', '', 'endpoint-card-actions');
    const editToggle = textNode('button', '修改', 'button secondary'); editToggle.type = 'button'; editToggle.dataset.editEndpoint = target.id;
    const test = textNode('button', '发送一次测试', 'button secondary'); test.type = 'button'; test.dataset.testEndpoint = target.id;
    const refresh = textNode('button', '刷新测试状态', 'button secondary'); refresh.type = 'button'; refresh.dataset.refreshEndpoint = target.id;
    const remove = textNode('button', '删除目标', 'button quiet danger-text'); remove.type = 'button'; remove.dataset.removeEndpoint = target.id;
    controls.append(editToggle, test, refresh, remove);

    const result = textNode('p', '尚无测试状态；测试可能触发电话或费用。', 'notice'); result.dataset.endpointResult = ''; result.setAttribute('role', 'status'); result.setAttribute('aria-live', 'polite');
    summary.append(header, meta, controls, result);
    card.append(summary);

    const editor = textNode('div', '', 'endpoint-card-editor');
    if (!isNew && target.configured) editor.hidden = true;

    for (const [name, label, tag] of [['name', '通知目标名称', 'input'], ['url', '替换 HTTPS 地址（留空保留）', 'input'], ['headers', '替换认证请求头 JSON（留空保留）', 'textarea']]) {
      const field = textNode('div', '', 'field'); const input = document.createElement(tag);
      input.dataset.endpointField = name; input.id = `endpoint-${++state.strategySerial}-${name}`;
      input.autocomplete = 'off'; input.spellcheck = false;
      if (tag === 'input') input.type = name === 'url' ? 'password' : 'text';
      input.value = name === 'name' ? target.name : '';
      if (name === 'url') input.placeholder = target.configured ? '已保存；留空不变，填写则替换' : '新目标必须填写 HTTPS 地址';
      const caption = textNode('label', label); caption.htmlFor = input.id; field.append(caption, input);
      if (name === 'headers') { const details = document.createElement('details'); details.append(textNode('summary', '高级认证请求头'), field); editor.append(details); } else editor.append(field);
    }
    const closeRow = textNode('div', '', 'runtime-line');
    const doneBtn = textNode('button', '完成编辑', 'button secondary');
    doneBtn.type = 'button';
    doneBtn.addEventListener('click', () => {
      editor.hidden = true;
      editToggle.textContent = '修改';
      nameText.textContent = card.querySelector('[data-endpoint-field="name"]').value.trim() || '未命名连接';
    });
    closeRow.append(doneBtn);
    editor.append(closeRow);
    card.append(editor);

    editToggle.addEventListener('click', () => {
      editor.hidden = !editor.hidden;
      editToggle.textContent = editor.hidden ? '修改' : '收起';
      if (!editor.hidden) card.querySelector('[data-endpoint-field="name"]').focus();
    });
    card.addEventListener('input', () => {
      endpointState(); updateFormState();
      nameText.textContent = card.querySelector('[data-endpoint-field="name"]').value.trim() || '未命名连接';
    });
    test.addEventListener('click', () => testEndpoint(target.id));
    refresh.addEventListener('click', () => refreshEndpoint(target.id));
    remove.addEventListener('click', () => {
      if (state.watchSaving || state.webhookTesting) return;
      if (state.baseline.alerts.some(alert => alert.strategies.some(strategy => strategy.webhook_id === target.id))) { message($('#endpoints-message'), '此目标仍被警报引用，请先修改或删除对应警报。', 'error'); return; }
      if (!window.confirm('移除通知目标？保存后会删除该目标地址与认证。')) return;
      card.remove(); endpointState();
    });
    $('#endpoint-list').append(card); return card;
  }
  function renderEndpoints() {
    $('#endpoint-list').replaceChildren(); state.endpointDirty = false; state.endpointTests.clear();
    state.baseline.webhooks.forEach(addEndpointCard); endpointState();
  }
  function endpointResult(id, text, kind = '') {
    const card = endpointCards().find(card => card.dataset.endpointId === id);
    if (card) message(card.querySelector('[data-endpoint-result]'),text,kind);
  }
  async function saveEndpoints() {
    endpointState(); if ($('#save-endpoints').disabled) return;
    const baseline = state.baseline;
    const payload = [];
    for (const draft of endpointDraft()) {
      const name = draft.name.trim();
      if (!name || name.length > 80) { message($('#endpoints-message'),'每个通知目标须填写 1–80 字的名称。','error'); return; }
      const target = { id: draft.id, name };
      if (draft.url) {
        let url; try { url = new URL(draft.url); } catch {}
        if (!url || url.protocol !== 'https:' || !url.hostname || url.username || url.password || url.hash) { message($('#endpoints-message'),'通知地址必须为 HTTPS，且不能包含用户信息或片段。','error'); return; }
        target.url = draft.url;
      } else if (!baseline.webhooks.some(item => item.id === draft.id)) { message($('#endpoints-message'),'新通知目标必须填写 HTTPS 地址。','error'); return; }
      if (draft.headers.trim()) {
        let headers; try { headers = JSON.parse(draft.headers); } catch {}
        if (!headers || Array.isArray(headers) || typeof headers !== 'object' || Object.entries(headers).some(([key,value]) => !/^[!#$%&'*+.^_`|~A-Za-z0-9-]+$/.test(key) || typeof value !== 'string' || /[\r\n]/.test(value))) { message($('#endpoints-message'),'请求头须为合法名称与字符串值的 JSON 对象，不允许换行。','error'); return; }
        target.headers = headers;
      }
      payload.push(target);
    }
    const expected = payload.map(target => ({ id: target.id, name: target.name, configured: Boolean(target.url || baseline.webhooks.find(item => item.id === target.id)?.configured), headers_configured: target.headers ? true : Boolean(baseline.webhooks.find(item => item.id === target.id)?.headers_configured) }));
    await independentSave('/api/webhooks',{ webhooks: payload }, verified => sameSavedSettings(baseline,verified) && sameAlerts(baseline.alerts,verified.alerts || []) && JSON.stringify(expected) === JSON.stringify(verified.webhooks),$('#endpoints-message'),() => {
      for (const card of endpointCards()) {
        card.querySelector('[data-endpoint-field="url"]').value = '';
        card.querySelector('[data-endpoint-field="headers"]').value = '';
        const target = state.baseline.webhooks.find(item => item.id === card.dataset.endpointId);
        card.querySelector('[data-endpoint-saved]').textContent = target.configured ? '已配置 · 正常' : '未配置地址';
        card.querySelector('[data-endpoint-field="url"]').placeholder = '已保存；留空不变，填写则替换';
        const editor = card.querySelector('.endpoint-card-editor');
        if (editor) editor.hidden = true;
      }
      state.endpointTests.clear(); endpointState();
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

  function renderDraftSymbols() {
    for (const market of markets) {
      const list = $(`#${market}-draft-symbols`);
      if (!list) continue;
      const fragment = document.createDocumentFragment();
      for (const symbol of symbols(market)) {
        const saved = state.baseline?.markets[market].symbols.includes(symbol);
        if (saved) continue;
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

  function showConnectionEditor(selector, open) {
    const button = $(selector);
    document.getElementById(button.getAttribute('aria-controls')).hidden = !open;
    button.setAttribute('aria-expanded', String(open));
  }

  function showRuntimeEditor(open) {
    showConnectionEditor('#runtime-toggle', open);
  }

  function renderSavedRuntime() {
    const summary = $('#runtime-saved-summary');
    const saved = state.baseline;
    const text = saved ? `已保存：${saved.dry_run ? '安全演练' : '正式通知'} · 轮询 ${readableDuration(saved.poll_interval)}` : '保存状态未知';
    if (summary.textContent !== text) summary.textContent = text;
    summary.classList.toggle('warning', saved?.dry_run === false);
  }

  function updateView() {
    document.querySelectorAll('[data-tab]').forEach(button => button.setAttribute('aria-selected', String(state.tab === button.dataset.tab)));
    for (const tab of ['monitor', 'strategies', 'connections', 'extreme', 'equation']) $(`#${tab}-panel`).hidden = state.tab !== tab;
    document.querySelectorAll('[data-market-switch]').forEach(button => button.setAttribute('aria-pressed', String(state.market === button.dataset.marketSwitch)));
    $('#market-switch').hidden = state.tab === 'connections' || state.tab === 'extreme' || state.tab === 'equation' || (state.modern && state.tab === 'strategies');
    if ($('#named-webhooks')) $('#named-webhooks').hidden = !state.modern || state.tab !== 'connections';
    for (const market of markets) $(`#${market}-section`).hidden = state.modern || state.tab !== 'strategies' || state.market !== market;
    if ($('#templates-section')) $('#templates-section').hidden = !state.modern || state.tab !== 'strategies';
    for (const market of markets) $(`#${market}-watchlist`).hidden = state.market !== market;
    $('#runtime-control').hidden = state.tab !== 'connections';
    if (state.tab !== 'connections') {
      showRuntimeEditor(false);
      showConnectionEditor('#binance-catalog-toggle', false);
    }
    $('#credentials-section').hidden = state.modern || state.tab !== 'connections';
    $('#equity-source-badge').hidden = state.tab === 'connections' || state.tab === 'strategies' || state.tab === 'extreme' || state.tab === 'equation' || state.market !== 'alpaca' || !state.baseline;
    $('#market-source-hint').hidden = state.tab === 'connections' || state.tab === 'strategies' || state.tab === 'extreme' || state.tab === 'equation';
    $('#market-source-hint').textContent = state.market === 'binance' ? '数字货币：币安现货成交行情，与股票/ETF USDT 永续合约不同。' : equityStocks() ? '美股：币安股票公开流，USD 买卖报价中间价（非最新成交价）；非永续、非 bStocks 代币。无需券商凭据。' : equityFutures() ? '股票/ETF：币安 USDT 永续合约实际成交价，非美股现货；可能全天交易，与现货有价差。' : '美股：Alpaca 数据凭据用于警报；无凭据时公开参考可能延迟，不用于警报。';
    $('#stock-history-note').hidden = !equityStocks() || state.market !== 'alpaca' || state.tab === 'connections' || state.tab === 'strategies' || state.tab === 'extreme' || state.tab === 'equation';
    if ($('.save-bar')) $('.save-bar').hidden = state.tab === 'extreme' || state.tab === 'equation' || (!state.dirty && !hasIndependentDrafts(false) && !state.saving && !state.conflict);
    $('.page-heading h1').textContent = { monitor: '自选观察', strategies: state.modern ? '警报模板' : '警报策略', connections: '连接设置', extreme: '极端监控', equation: '方程式异动' }[state.tab] || '自选观察';
    $('.page-heading .muted').textContent = { monitor: '添加或移除观察即时保存；逐标的警报与通知目标独立保存。', strategies: '把常用条件存为模板，再应用到具体标的。', connections: '通知目标与运行方式集中管理，凭据只写入、不回显。', extreme: '币安数字货币与美股独立监控，静音不影响后台扫描。', equation: '独立事件源，只读展示；不发送通知，不修改已有监控。' }[state.tab];
    $('#settings-form').classList.toggle('extreme-view', state.tab === 'extreme');
    for (const selector of ['#settings-form', '#runtime-diagnostics', '#results-section', '#alert-history-section']) $(selector).hidden = state.tab === 'equation';
    syncEquationVisibility();
    renderWatchTable();
    if (state.tab === 'strategies') renderTemplates();
    if (state.tab === 'extreme') {
      renderExtremeView();
      if (stockDirectoryVisible()) refreshStockExtremeDirectory();
    } else {
      window.clearTimeout(stockRankExpiryTimer);
      syncSpotDirectoryVisibility();
      closeExtremeEditors();
    }
    if (state.tab === 'connections' && !state.binanceCatalogAttempted) refreshBinanceCatalog();
  }

