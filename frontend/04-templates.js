  function mountTemplates() {
    $('#manage-templates').addEventListener('click', openTemplateManager);
    $('#close-template-manager').addEventListener('click', closeTemplateManager);
    $('#add-template-button')?.addEventListener('click', () => openTemplateDialog(null));
    $('#close-template-dialog')?.addEventListener('click', closeTemplateDialog);
    $('#add-template-condition')?.addEventListener('click', () => addCondition('template', null, true));
    $('#confirm-template-btn')?.addEventListener('click', confirmTemplateEdit);
    $('#template-name-input')?.addEventListener('input', updateFormState);
    $('#template-list')?.addEventListener('click', event => {
      const editBtn = event.target.closest('[data-edit-template]');
      if (editBtn) { openTemplateDialog(editBtn.dataset.editTemplate); return; }
      const delBtn = event.target.closest('[data-remove-template]');
      if (delBtn) { removeTemplate(delBtn.dataset.removeTemplate); return; }
    });
  }

  function openTemplateManager() {
    if (alertMutationBlocked()) return;
    renderTemplates();
    message($('#templates-message'), '');
    $('#strategies-panel').hidden = false;
    rememberView();
    syncDrawers();
    $('#close-template-manager').focus();
  }

  function closeTemplateManager() {
    if (state.sectionBusy) return;
    $('#strategies-panel').hidden = true;
    rememberView();
    syncDrawers();
    $(state.alertEditor ? '#manage-templates' : '#tab-strategies')?.focus({ preventScroll: true });
  }

  const newTemplateId = () => `tpl_${window.crypto.randomUUID().replace(/-/g, '').slice(0, 16)}`;

  function renderTemplates() {
    const list = $('#template-list');
    if (!list) return;
    list.replaceChildren();
    const templates = availableTemplates();
    $('#template-count').textContent = templates.length;
    if ($('#templates-empty')) $('#templates-empty').hidden = templates.length > 0;
    for (const tpl of templates) {
      const card = textNode('article', '', 'template-card template-columns');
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
          const line = textNode('div', '', 'template-condition-pill');
          line.append(textNode('span', readableDuration(s.window)),
            textNode('span', `${dirText} ≥ ${s.threshold_percent}%`, s.direction === 'up' ? 'positive' : s.direction === 'down' ? 'negative' : ''),
            textNode('span', target ? target.name : '套用时选择', 'muted'));
          body.append(line);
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
    return state.baseline?.templates || [];
  }

  function openTemplateDialog(templateId = null) {
    if (alertMutationBlocked()) return;
    state.templateEditor = templateId;
    const tpl = templateId ? availableTemplates().find(t => t.id === templateId) : null;
    const edit = state.templateEdits.get(templateId || '__new__');
    $('#template-dialog-title').textContent = tpl ? '编辑警报模板' : '新增警报模板';
    $('#template-name-input').value = edit ? edit.name : tpl ? tpl.name : '';
    $('#template-conditions').replaceChildren();
    if (edit) {
      $('#template-conditions').append(...edit.nodes);
    } else if (tpl && tpl.strategies.length > 0) {
      tpl.strategies.forEach((strat) => addCondition('template', strat, false));
    } else {
      addCondition('template', null, true);
    }
    syncConditionState();
    $('#template-dialog').hidden = false;
    state.templateEditorInitial = edit ? edit.initial : templateEditorFingerprint();
    syncDrawers();
    message($('#template-message'), '');
    $('#template-name-input').focus();
  }

  function templateEditorFingerprint() {
    return JSON.stringify([$('#template-name-input').value, [...$('#template-conditions').querySelectorAll('input,select,textarea')].map(input => [input.dataset.field || input.id, input.value])]);
  }

  function closeTemplateDialog(force = false) {
    if (force !== true && state.sectionBusy) return;
    if (force !== true && !$('#template-dialog').hidden) {
      state.templateEdits.set(state.templateEditor || '__new__', { name: $('#template-name-input').value, nodes: [...$('#template-conditions').children], initial: state.templateEditorInitial, dirty: templateEditorFingerprint() !== state.templateEditorInitial });
    }
    $('#template-dialog').hidden = true;
    syncDrawers();
    $('#close-template-manager').focus({ preventScroll: true });
    state.templateEditor = null;
    updateFormState();
  }

  function confirmTemplateEdit() {
    if (alertMutationBlocked()) return;
    const name = $('#template-name-input').value.trim();
    if (!name || name.length > 80) {
      message($('#template-message'), '模板名称须填写 1–80 个字符。', 'error');
      $('#template-name-input').focus();
      return;
    }
    const strategies = readConditions('template');
    const channelsValid = strategies.every(rule => !rule.webhook_id ||
      state.baseline.webhooks.some(target => target.id === rule.webhook_id && target.configured));
    if (!strategies.length || !validConditions(strategies) || !channelsValid) {
      message($('#template-message'), '请检查条件参数：窗口 1m–30d、正百分比，并选择已配置的通知目标（或留空）。', 'error');
      return;
    }
    const id = state.templateEditor || newTemplateId();
    const newTpl = { id, name, strategies };
    const templates = availableTemplates();
    if (!state.templateEditor && templates.length >= 30) {
      message($('#template-message'), '最多支持 30 个模板。', 'error');
      return;
    }
    const payload = state.templateEditor ? templates.map(t => t.id === id ? newTpl : t) : [...templates, newTpl];
    saveTemplates(payload, $('#template-message'), () => {
      state.templateEdits.delete(state.templateEditor || '__new__');
      closeTemplateDialog(true);
      message($('#templates-message'), `模板「${name}」已保存。`, 'success');
    });
  }

  function removeTemplate(templateId) {
    if (alertMutationBlocked()) return;
    const tpl = availableTemplates().find(t => t.id === templateId);
    if (!tpl || !window.confirm(`确认删除警报模板「${tpl.name}」？已应用此模板的标的不受影响。`)) return;
    saveTemplates(availableTemplates().filter(t => t.id !== templateId), $('#templates-message'), () => state.templateEdits.delete(templateId));
  }

  function saveTemplates(payload, notice, done) {
    return saveVerified({
      path: '/api/alert-templates', payload: { templates: payload }, changes: { templates: payload }, notice,
      saved() {
        renderTemplates();
        if (state.alertEditor) fillTemplatePicker();
        done();
      }
    });
  }
