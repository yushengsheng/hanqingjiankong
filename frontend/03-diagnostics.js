  function mountDiagnostics() {
    $('#refresh-diagnostics').addEventListener('click', refreshDiagnostics);
    $('#runtime-diagnostics').addEventListener('toggle', ({ currentTarget }) => {
      if (!currentTarget.isConnected) return;
      if (currentTarget.open) refreshDiagnostics();
      else invalidateDiagnostics();
    });
  }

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

  function renderDiagnostics(data) {
    $('#diagnostics-values').replaceChildren();
    let incomplete = !parseSourceTime(data?.checked_at);
    const statuses = { pending: '待发送', accepted: '已接收', failed: '失败', expired: '已过期', cancelled: '已取消' };
    const count = value => diagnosticCount(value) ? String(value) : (incomplete = true, '未知');
    for (const channel of ['telegram', 'webhook']) {
      const snapshot = data?.[channel];
      const add = diagnosticCard(channel, channel === 'telegram' ? 'Telegram 队列' : 'Webhook 队列');
      if (snapshot?.available !== true) {
        incomplete = true;
        add('available', '存储读取', '不可用 · 状态未知');
        continue;
      }
      const fields = channel === 'telegram'
        ? { ...statuses, retryable: '待重试', sending: '发送中', unknown: '结果未知' }
        : statuses;
      for (const [status, label] of Object.entries(fields)) add(status, label, count(snapshot.counts?.[status]));
      add('health', '队列提示', typeof snapshot.needs_attention === 'boolean'
        ? snapshot.needs_attention ? '需关注' : '暂无异常' : (incomplete = true, '未知'));
      if (channel === 'webhook') {
        for (const [field, label] of [['database_bytes', '共享数据库'], ['wal_bytes', 'WAL 大小']]) {
          const value = count(snapshot[field]);
          add(field, label, value === '未知' ? value : `${value} B`);
        }
      }
    }
    $('#diagnostics-values').append(textNode('p', '仅统计当前保留的记录。Telegram 发送结果未知时不会自动重发。', 'field-hint'));
    message($('#diagnostics-message'), incomplete ? '诊断数据不完整，部分状态未知。' : '队列已读取。服务接收消息后，请在目标设备上确认送达。', incomplete ? 'warning' : '');
  }
