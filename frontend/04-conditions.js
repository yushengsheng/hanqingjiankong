  function mountConditions() {
    for (const list of [$('#alert-conditions'), $('#template-conditions')]) {
      const changed = event => {
        const card = event.target.closest('.strategy-card');
        if (card) syncConditionSummary(card);
        updateFormState();
      };
      list.addEventListener('input', changed);
      list.addEventListener('change', changed);
      list.addEventListener('click', event => {
        const action = event.target.closest('[data-action]');
        const card = action?.closest('.strategy-card');
        if (!card || state.sectionBusy) return;
        if (action.dataset.action === 'toggle-edit') {
          const editor = card.querySelector('[data-role="strategy-editor"]');
          editor.hidden = !editor.hidden;
          action.textContent = editor.hidden ? '设置' : '收起';
          action.setAttribute('aria-expanded', String(!editor.hidden));
          syncConditionSummary(card);
        } else if (action.dataset.action === 'remove-strategy') {
          card.remove();
          renumberConditions(list);
          if (list.id === 'alert-conditions' && state.alertEditor?.current === card) {
            state.alertEditor.current = list.querySelector('.condition-card');
            if (state.alertEditor.current) syncQuickChoice(state.alertEditor.current);
          }
          updateFormState();
        }
      });
    }
  }

  function readStrategy(card) {
    const strategy = {};
    for (const name of strategyFields) {
      const value = card.querySelector(`[data-field="${name}"]`).value;
      if (strategySchema[name] === 'number') {
        const numeric = numericText(value, name === 'threshold_percent');
        strategy[name] = numeric === null ? NaN : Number(numeric);
      } else {
        strategy[name] = strategySchema[name] === 'duration' ? canonicalDuration(value) ?? value : value;
      }
    }
    return strategy;
  }

  function readConditions(kind) {
    return [...$(`#${kind}-conditions`).querySelectorAll('.strategy-card')].map(card => ({
      ...readStrategy(card), webhook_id: card.querySelector('[data-field="webhook_id"]').value,
      ...(kind === 'alert' && card.dataset.paused && { paused: true })
    }));
  }

  function createConditionCard(strategy) {
    const card = $('#strategy-template').content.firstElementChild.cloneNode(true);
    const serial = ++state.strategySerial;
    for (const name of strategyFields) {
      const input = card.querySelector(`[data-field="${name}"]`);
      input.value = strategy[name] ?? '';
      input.id = `strategy-${serial}-${name}`;
      const field = input.closest('.field');
      field.querySelector('label').htmlFor = input.id;
      const hint = field.querySelector('.field-hint');
      if (hint) { hint.id = `${input.id}-hint`; input.setAttribute('aria-describedby', hint.id); }
    }
    for (const name of durationFields) enhanceDuration(card.querySelector(`[data-field="${name}"]`), name);
    return card;
  }

  function configureDirections(card) {
    const select = card.querySelector('[data-field="direction"]');
    const group = textNode('div', '', 'direction-options');
    group.setAttribute('role', 'group');
    group.setAttribute('aria-label', '触发方向');
    for (const [value, label] of [['up','上涨'], ['down','下跌'], ['both','双向']]) {
      const button = textNode('button', label, 'preset-button');
      button.type = 'button';
      button.dataset.direction = value;
      button.addEventListener('click', () => {
        select.value = value;
        select.dispatchEvent(new Event('change', { bubbles: true }));
      });
      group.append(button);
    }
    select.hidden = true;
    select.after(group);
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
    const custom = !card.querySelector('.duration-editor').hidden;
    card.querySelector('[data-custom-window]')?.setAttribute('aria-pressed', String(custom));
    for (const preset of card.querySelectorAll('[data-window-preset]')) {
      preset.setAttribute('aria-pressed', String(!custom && sameDuration(rawWindow, preset.dataset.windowPreset)));
    }
    const dir = dirSelect?.value || 'both';
    for (const b of card.querySelectorAll('[data-direction]')) b.setAttribute('aria-pressed', String(dir === b.dataset.direction));
    if (card === state.alertEditor?.current) syncQuickChoice(card);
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
      pillMove.classList.toggle('positive', dir === 'up');
      pillMove.classList.toggle('negative', dir === 'down');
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
    for (const kind of ['alert', 'template']) {
      const count = $(`#${kind}-conditions`).querySelectorAll('.strategy-card').length;
      $(`#${kind}-conditions-empty`).hidden = count > 0;
      const add = $(`#add-${kind}-condition`);
      add.disabled = count >= 10;
      add.textContent = add.disabled ? '＋ 添加条件（已达 10 条上限）' : '＋ 添加条件';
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

  function addCondition(kind, strategy, startExpanded) {
    const template = kind === 'template';
    const container = $(`#${kind}-conditions`);
    const cards = [...container.querySelectorAll('.strategy-card')];
    if (cards.length >= 10) return;
    const values = strategy || { id: nextAlertId(cards.map(readStrategy)), window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: '' };
    const card = createConditionCard(values);
    card.classList.add('condition-card');
    container.append(card);
    configureDirections(card);
    card.querySelector('.duration-editor').hidden = [...card.querySelectorAll('[data-window-preset]')].some(b => sameDuration(values.window, b.dataset.windowPreset));
    if (!template && values.paused) {
      card.dataset.paused = 'true';
      card.querySelector('.strategy-heading-title-row').append(textNode('span', '已暂停', 'badge'));
    }
    if (!template && startExpanded) state.alertEditor.current = card;
    card.querySelector('[data-role="strategy-title"]').textContent = `条件 ${cards.length + 1}`;

    const select = document.createElement('select');
    select.dataset.field = 'webhook_id';
    select.id = `${kind}-target-${++state.strategySerial}`;
    const label = textNode('label', template ? '通知渠道（可选）' : '通知渠道');
    label.htmlFor = select.id;
    fillChannelOptions(select, values.webhook_id || (template ? '' : defaultChannel()), template ? '套用时选择默认渠道' : '选择通知渠道');
    const field = textNode('div', '', 'field'); field.append(label, select);
    const targetSlot = card.querySelector('[data-role="target-slot"]');
    if (targetSlot) targetSlot.append(field); else card.append(field);

    const toggleBtn = card.querySelector('[data-action="toggle-edit"]');
    const editor = card.querySelector('[data-role="strategy-editor"]');
    if (toggleBtn) toggleBtn.hidden = false;
    toggleBtn.setAttribute('aria-expanded', String(startExpanded));
    if (editor) {
      editor.hidden = !startExpanded;
      if (toggleBtn) toggleBtn.textContent = startExpanded ? '收起' : '设置';
    }

    syncConditionSummary(card);
    syncConditionState();
    if (startExpanded && !card.closest('[hidden]')) card.scrollIntoView?.({ block: 'nearest' });
  }
