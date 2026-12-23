  function safeTelegram(data) {
    if (data === undefined) return;
    if (!data || typeof data.configured !== 'boolean' || typeof data.enabled !== 'boolean' ||
        typeof data.sync_all !== 'boolean' || (data.enabled && !data.configured)) {
      throw new Error('Telegram 配置状态不完整，请重新载入。');
    }
    return { configured: data.configured, enabled: data.enabled, sync_all: data.sync_all };
  }

  function mountTelegram() {
    $('#save-telegram').addEventListener('click', () => saveTelegram(false));
    $('#clear-telegram').addEventListener('click', () => saveTelegram(true));
    $('#test-telegram').addEventListener('click', testTelegram);
    $('#telegram-section').addEventListener('input', () => message($('#telegram-message'), ''));
    $('#telegram-section').addEventListener('keydown', event => {
      if (event.key === 'Enter' && event.target.type === 'password') {
        event.preventDefault();
        if (!event.isComposing) (event.target.id === 'telegram-token' ? $('#telegram-chat-id') : $('#save-telegram')).focus();
      }
    });
  }

  function clearTelegramInputs() {
    if ($('#telegram-section')) $('#telegram-token').value = $('#telegram-chat-id').value = '';
  }

  function applyTelegram(saved) {
    clearTelegramInputs();
    $('#telegram-section').hidden = !saved;
    if (!saved) return;
    $('#telegram-enabled').checked = saved.enabled;
    $('#telegram-sync-all').checked = saved.sync_all;
    $('#telegram-token').placeholder = saved.configured ? '已保存，留空保留' : '输入机器人令牌';
    $('#telegram-chat-id').placeholder = saved.configured ? '已保存，留空保留' : '输入数字会话 ID';
    $('#clear-telegram').hidden = !saved.configured;
    message($('#telegram-message'), '');
  }

  function telegramDirty() {
    const saved = state.baseline?.telegram;
    return Boolean(saved && ($('#telegram-token').value || $('#telegram-chat-id').value ||
      saved.enabled !== $('#telegram-enabled').checked || saved.sync_all !== $('#telegram-sync-all').checked));
  }

  function updateTelegramState() {
    const saved = state.baseline?.telegram;
    if (!saved) return;
    const blocked = alertMutationBlocked(), dirty = telegramDirty();
    const active = saved.enabled && saved.sync_all;
    const status = $('#telegram-status'), test = $('#test-telegram');
    status.textContent = dirty ? '未保存' : !saved.configured ? '未配置' : !saved.enabled ? '已关闭' :
      !saved.sync_all ? '未同步' : state.baseline.dry_run ? '演练中 · 不推送' : '同步中';
    status.className = dirty ? 'badge warning' : active && !state.baseline.dry_run ? 'badge success' : 'badge';
    $('#telegram-enabled').disabled = $('#telegram-token').disabled = $('#telegram-chat-id').disabled = blocked;
    $('#telegram-sync-all').disabled = blocked || !$('#telegram-enabled').checked;
    $('#save-telegram').disabled = blocked || !dirty;
    $('#clear-telegram').disabled = blocked || !saved.configured;
    test.disabled = blocked || !saved.configured || dirty || Boolean(test.dataset.cooldown);
    test.textContent = test.dataset.cooldown ? '测试冷却中' : '发送测试';
  }

  function saveTelegram(clear) {
    const baseline = state.baseline, saved = baseline?.telegram;
    if (!saved || alertMutationBlocked()) return;
    const notice = $('#telegram-message');
    const enabled = !clear && $('#telegram-enabled').checked;
    const sync_all = clear || $('#telegram-sync-all').checked;
    const payload = { enabled, sync_all };
    if (clear) {
      if (!saved.configured || !window.confirm('确认停用 Telegram 并清除已保存的 Bot Token 和 Chat ID？未保存的 Telegram 修改也将丢弃。')) return;
      payload.clear = true;
    } else {
      if (!telegramDirty()) return;
      const token = $('#telegram-token').value.trim(), chat = $('#telegram-chat-id').value.trim();
      if ((!saved.configured || token) && !/^[1-9]\d{4,19}:[A-Za-z0-9_-]{30,80}$/.test(token)) {
        message(notice, '请输入完整的 Bot Token。', 'error');
        return $('#telegram-token').focus();
      }
      if ((!saved.configured || chat) && (!/^-?[1-9]\d{0,15}$/.test(chat) || Math.abs(Number(chat)) >= 2 ** 52)) {
        message(notice, '请输入有效的数字 Chat ID，群组 ID 以负号开头。', 'error');
        return $('#telegram-chat-id').focus();
      }
      if (enabled && sync_all && !baseline.dry_run &&
          !window.confirm('保存后，所有正式警报都会同步到此 Telegram 会话。确认继续？')) return;
      if (token) payload.bot_token = token;
      if (chat) payload.chat_id = chat;
    }
    return saveVerified({
      path: '/api/telegram', payload, notice, changes: { telegram: { configured: !clear, enabled, sync_all } },
      onAccepted: clearTelegramInputs,
      saved() { applyTelegram(state.baseline.telegram); },
      failure(error) {
        if (state.conflict) {
          clearTelegramInputs();
          return '无法核对 Telegram 配置，输入的凭据已清空。请重新载入后确认。';
        }
        return error.status === 429 ? '测试正在进行，请稍后再保存。' : '未保存，请检查 Bot Token 和 Chat ID。';
      }
    });
  }

  async function testTelegram() {
    const button = $('#test-telegram'), notice = $('#telegram-message');
    updateTelegramState();
    if (!state.baseline?.telegram?.configured || button.disabled) return;
    if (!window.confirm('将向已保存的 Telegram 会话发送一条真实测试消息，即使正在演练或已关闭同步。不会调用 Webhook。确认发送？')) return;
    const epoch = state.epoch;
    state.pending = 'telegram-test';
    updateFormState();
    message(notice, '正在发送测试，请勿重复操作。');
    let result = 'unknown';
    try {
      const data = await api('/api/telegram/test', { method: 'POST', body: { revision: state.revision, confirm: true } });
      result = data?.status;
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) return showLogin('登录已过期，请重新登录。', 'error');
      if (error.status === 409) state.conflict = true;
      if (error.status === 429) result = 'rate_limited';
    }
    if (epoch !== state.epoch) return;
    if (state.conflict) message(notice, '配置已变化，请重新载入后再测试。', 'warning');
    else {
      if (result === 'accepted') message(notice, 'Telegram 已接收测试消息，请到目标会话确认。', 'success');
      else if (result === 'failed') message(notice, '测试失败，请检查机器人令牌、会话 ID 和发送权限。', 'error');
      else if (result === 'rate_limited') message(notice, '发送频率受限，请稍后再试。', 'warning');
      else message(notice, '测试结果未知，消息可能已送达。请先检查目标会话，避免重复发送。', 'warning');
      button.dataset.cooldown = 'true';
      window.setTimeout(() => {
        delete button.dataset.cooldown;
        if (button.isConnected) updateTelegramState();
      }, 30000);
    }
    state.pending = '';
    updateFormState();
  }
