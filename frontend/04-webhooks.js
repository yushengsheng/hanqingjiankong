  function mountWebhooks() {
    $('#add-endpoint').addEventListener('click', () => { if (!state.sectionBusy && endpointCards().length < 20) { addEndpointCard({ id: window.crypto.randomUUID(), name: '', configured: false }, true); endpointState(); } });
    $('#save-endpoints').addEventListener('click', saveEndpoints);
    $('#configuration-slot').addEventListener('click', event => {
      const more = event.target.closest('.endpoint-more');
      for (const menu of document.querySelectorAll('.endpoint-menu[open]')) {
        if (!menu.contains(more)) menu.open = false;
      }
    });
    $('#endpoint-list').addEventListener('keydown', event => {
      const menu = event.target.closest('.endpoint-menu[open]');
      if (menu && event.key === 'Escape') {
        menu.open = false;
        menu.querySelector('summary').focus();
      }
    });
  }

  function fillChannelOptions(select, value, placeholder) {
    select.replaceChildren(new Option(placeholder, ''));
    for (const target of state.baseline.webhooks) {
      const opt = new Option(target.name + (target.configured ? '' : '（未配置地址）'), target.id);
      opt.disabled = !target.configured;
      select.add(opt);
    }
    select.value = value || '';
    if (select.selectedIndex === -1) select.value = '';
  }

  function defaultChannel() {
    const configured = state.baseline.webhooks.filter(w => w.configured);
    return state.baseline.default_webhook_id || (configured.length === 1 ? configured[0].id : '');
  }

  function endpointCards() { return [...$('#endpoint-list').querySelectorAll('.endpoint-card')]; }
  function readChannel(card, id) {
    const value = name => card.querySelector(`[data-endpoint-field="${name}"]`).value;
    return { id, name: value('name'), url: value('url'), headers: value('headers') };
  }
  function endpointDraft() {
    return endpointCards().map(card => readChannel(card, card.dataset.endpointId));
  }
  function endpointState() {
    if (!state.baseline || !$('#endpoint-list')) return;
    const draft = endpointDraft();
    $('#no-endpoints').hidden = draft.length > 0;
    $('#endpoint-count').textContent = draft.length;
    const saved = state.baseline.webhooks.map(target => ({ id: target.id, name: target.name, url: '', headers: '' }));
    state.endpointDirty = JSON.stringify(draft) !== JSON.stringify(saved);
    const openEditors = $('#endpoint-list').querySelectorAll('.endpoint-card-editor:not([hidden])').length;
    $('#save-endpoints').hidden = !state.endpointDirty || openEditors > 0;
    $('#save-endpoints').disabled = !state.endpointDirty || state.pending || state.conflict || state.webhookTesting;
    $('#add-endpoint').disabled = draft.length >= 20 || state.pending || state.conflict;
    for (const card of endpointCards()) {
      const target = state.baseline.webhooks.find(item => item.id === card.dataset.endpointId);
      const record = state.endpointTests.get(card.dataset.endpointId);
      const save = card.querySelector('[data-channel-save]');
      save.disabled = $('#save-endpoints').disabled;
      save.textContent = openEditors > 1 ? '保存全部更改' : '保存渠道';
      card.querySelector('[data-remove-endpoint]').disabled = Boolean(target && state.endpointDirty);
      card.querySelector('[data-test-endpoint]').disabled = !target?.configured || state.endpointDirty || state.dirty || hasIndependentDrafts() || state.pending || state.loading || state.conflict || state.webhookTesting || record?.busy === true || record?.blocked === true;
      for (const control of card.querySelectorAll('input,textarea,[data-channel-cancel]')) control.disabled = state.pending || state.webhookTesting;
    }
  }
  function addChannelFields(editor, target) {
    for (const [name, label, tag] of [['name', '渠道名称', 'input'], ['url', '替换 HTTPS 地址（留空保留）', 'input'], ['headers', target.configured ? '替换认证请求头 JSON（留空保留）' : '请求头 JSON（可选）', 'textarea']]) {
      const field = textNode('div', '', 'field'); const input = document.createElement(tag);
      input.dataset.endpointField = name; input.id = `endpoint-${++state.strategySerial}-${name}`;
      input.autocomplete = 'off'; input.spellcheck = false;
      if (tag === 'input') input.type = name === 'url' ? 'password' : 'text';
      input.value = name === 'name' ? target.name : '';
      if (name === 'url') input.placeholder = target.configured ? '已保存；留空不变，填写则替换' : '粘贴 HTTPS Webhook 地址';
      const caption = textNode('label', name === 'url' && !target.configured ? 'Webhook 地址（HTTPS）' : label); caption.htmlFor = input.id; field.append(caption, input);
      if (name === 'headers') { const details = document.createElement('details'); details.append(textNode('summary', '高级设置 · 认证请求头'), field); editor.append(details); } else editor.append(field);
    }
  }

  function addEndpointCard(target, isNew = false) {
    const card = textNode('article', '', 'endpoint-card'); card.dataset.endpointId = target.id;

    const summary = textNode('div', '', 'endpoint-card-summary endpoint-columns');
    const header = textNode('div', '', 'endpoint-card-header');
    const title = textNode('div', '', 'endpoint-card-title');
    const nameText = textNode('span', target.name || '新渠道', 'endpoint-name-text');
    title.append(nameText);
    const saved = textNode('span', target.configured ? '已配置' : '未配置', `badge ${target.configured ? 'success' : ''}`);
    saved.dataset.endpointSaved = '';
    header.append(title, saved);

    const meta = textNode('div', '', 'endpoint-card-meta');
    meta.append(textNode('span', 'HTTPS Webhook', 'endpoint-meta-item endpoint-technical'));
    meta.append(textNode('span', target.configured ? '安全地址已保存（不回显）' : '待配置有效 HTTPS URL', 'endpoint-meta-item endpoint-technical endpoint-address-state'));
    meta.append(textNode('span', target.headers_configured ? '包含认证请求头' : '默认请求头', 'endpoint-meta-item endpoint-auth-state endpoint-technical'));
    meta.append(textNode('span', '0 个条件', 'endpoint-meta-item endpoint-alert-count'));

    const menu = document.createElement('details');
    menu.className = 'endpoint-menu';
    const more = textNode('summary', '⋯', 'endpoint-more');
    more.setAttribute('aria-label', `${target.name || '新渠道'}的操作`);
    const controls = textNode('div', '', 'endpoint-card-actions');
    menu.append(more, controls);
    menu.addEventListener('toggle', () => {
      if (menu.open) menu.classList.toggle('above', more.getBoundingClientRect().bottom + 188 > window.innerHeight && more.getBoundingClientRect().top > 188);
    });
    const editToggle = textNode('button', '修改', 'button secondary'); editToggle.type = 'button'; editToggle.dataset.editEndpoint = target.id;
    const test = textNode('button', '发送一次测试', 'button secondary'); test.type = 'button'; test.dataset.testEndpoint = target.id;
    const refresh = textNode('button', '刷新测试状态', 'button secondary'); refresh.type = 'button'; refresh.dataset.refreshEndpoint = target.id;
    const remove = textNode('button', '删除渠道', 'button quiet danger-text'); remove.type = 'button'; remove.dataset.removeEndpoint = target.id;
    controls.append(editToggle, test, refresh, remove);

    const result = textNode('p', '尚无测试状态；测试可能触发电话或费用。', 'notice'); result.dataset.endpointResult = ''; result.setAttribute('role', 'status'); result.setAttribute('aria-live', 'polite');
    result.hidden = true;
    summary.append(header, meta, menu, result);
    card.append(summary);

    const editor = textNode('div', '', 'endpoint-card-editor');
    editor.hidden = !isNew && target.configured;
    editToggle.textContent = editor.hidden ? '编辑' : '收起';
    editToggle.setAttribute('aria-expanded', String(!editor.hidden));

    addChannelFields(editor, target);
    const closeRow = textNode('div', '', 'runtime-line');
    const cancel = textNode('button', '取消', 'button quiet');
    cancel.type = 'button';
    cancel.dataset.channelCancel = '';
    cancel.addEventListener('click', () => {
      if (isNew) card.remove();
      else {
        editor.hidden = true;
        for (const field of editor.querySelectorAll('[data-endpoint-field]')) field.value = field.dataset.endpointField === 'name' ? target.name : '';
        nameText.textContent = target.name;
        editToggle.textContent = '编辑';
        editToggle.setAttribute('aria-expanded', 'false');
      }
      endpointState();
      updateFormState();
      (isNew ? $('#add-endpoint') : more).focus();
    });
    const doneBtn = textNode('button', '保存更改', 'button primary');
    doneBtn.type = 'button';
    doneBtn.dataset.channelSave = '';
    doneBtn.addEventListener('click', saveEndpoints);
    closeRow.append(cancel, doneBtn);
    editor.append(closeRow);
    card.append(editor);

    editToggle.addEventListener('click', () => {
      editor.hidden = !editor.hidden;
      editToggle.textContent = editor.hidden ? '编辑' : '收起';
      editToggle.setAttribute('aria-expanded', String(!editor.hidden));
      if (!editor.hidden) card.querySelector('[data-endpoint-field="name"]').focus();
      endpointState();
    });
    card.addEventListener('input', () => {
      endpointState(); updateFormState();
      nameText.textContent = card.querySelector('[data-endpoint-field="name"]').value.trim() || '新渠道';
    });
    test.addEventListener('click', () => testEndpoint(target.id));
    refresh.addEventListener('click', () => refreshEndpoint(target.id));
    remove.addEventListener('click', () => {
      if (state.sectionBusy || state.webhookTesting) return;
      if (isNew) return cancel.click();
      if (state.endpointDirty || alertMutationBlocked()) return;
      if ([...state.baseline.alerts, ...availableTemplates()].some(item => item.strategies.some(strategy => strategy.webhook_id === target.id))) {
        message($('#endpoints-message'), '此渠道仍被警报或模板使用，请先更换对应的通知渠道。', 'error');
        return;
      }
      const extra = state.baseline.default_webhook_id === target.id ? '默认渠道也会清空。' : '';
      if (!window.confirm(`删除通知渠道「${target.name}」及其认证信息？${extra}`)) return;
      const payload = channelPayload(endpointDraft().filter(d => d.id !== target.id), $('#endpoints-message'));
      if (payload) persistChannels(payload, $('#endpoints-message'));
    });
    $('#endpoint-list').append(card);
    if (isNew) card.querySelector('input').focus();
    return card;
  }
  function renderEndpoints() {
    $('#endpoint-list').replaceChildren(); state.endpointDirty = false; state.endpointTests.clear();
    state.baseline.webhooks.forEach(target => addEndpointCard(target)); endpointState();
  }
  function endpointResult(id, text, kind = '') {
    const card = endpointCards().find(card => card.dataset.endpointId === id);
    if (card) message(card.querySelector('[data-endpoint-result]'),text,kind);
  }
  function saveEndpoints() {
    endpointState();
    if ($('#save-endpoints').disabled) return;
    const notice = $('#endpoints-message');
    const payload = channelPayload(endpointDraft(), notice);
    if (payload) return persistChannels(payload, notice);
  }

  function channelPayload(drafts, notice) {
    const baseline = state.baseline;
    const payload = [];
    for (const draft of drafts) {
      const name = draft.name.trim();
      if (!name || name.length > 80) { message(notice,'每个通知渠道须填写 1–80 字的名称。','error'); return; }
      const target = { id: draft.id, name };
      if (draft.url) {
        let url; try { url = new URL(draft.url); } catch {}
        if (!url || url.protocol !== 'https:' || !url.hostname || url.username || url.password || url.hash) { message(notice,'通知地址必须为 HTTPS，且不能包含用户信息或片段。','error'); return; }
        target.url = draft.url;
      } else if (!baseline.webhooks.some(item => item.id === draft.id)) { message(notice,'新通知渠道必须填写 HTTPS 地址。','error'); return; }
      if (draft.headers.trim()) {
        let headers; try { headers = JSON.parse(draft.headers); } catch {}
        if (!headers || Array.isArray(headers) || typeof headers !== 'object' || Object.entries(headers).some(([key,value]) => !/^[!#$%&'*+.^_`|~A-Za-z0-9-]+$/.test(key) || typeof value !== 'string' || /[\r\n]/.test(value))) { message(notice,'请求头须为合法名称与字符串值的 JSON 对象，不允许换行。','error'); return; }
        target.headers = headers;
      }
      payload.push(target);
    }
    return payload;
  }

  function persistChannels(payload, notice, done) {
    const baseline = state.baseline;
    const currentDefault = $('#default-channel').value;
    const default_webhook_id = payload.some(item => item.id === baseline.default_webhook_id) ? baseline.default_webhook_id : '';
    const webhooks = payload.map(target => {
      const saved = baseline.webhooks.find(item => item.id === target.id);
      return {
        id: target.id, name: target.name, configured: Boolean(target.url || saved?.configured),
        headers_configured: Boolean(target.headers || saved?.headers_configured)
      };
    });
    return saveVerified({
      path: '/api/webhooks', payload: { webhooks: payload }, changes: { default_webhook_id, webhooks }, notice,
      onAccepted() {
        for (const field of document.querySelectorAll('[data-endpoint-field="url"],[data-endpoint-field="headers"]')) field.value = '';
      },
      saved() {
        fillChannelOptions($('#default-channel'), currentDefault, '自动选择唯一可用渠道');
        renderEndpoints();
        updateView();
        done?.();
      }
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

  function renderEndpointCounts() {
    const counts = new Map();
    for (const alert of state.baseline.alerts) {
      for (const rule of alert.strategies) counts.set(rule.webhook_id, (counts.get(rule.webhook_id) || 0) + 1);
    }
    for (const card of endpointCards()) {
      card.querySelector('.endpoint-alert-count').textContent = (counts.get(card.dataset.endpointId) || 0) + ' 条警报';
    }
  }
