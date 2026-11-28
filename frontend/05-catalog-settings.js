  const binanceCatalogAPI = '/api/binance-stocks-catalog';

  const catalogWriteErrors = {
    400: '目录配置请求无效，请检查填写内容。',
    403: '无权修改目录配置，请重新登录后再试。',
    424: '未能验证币安美股目录；请检查 Key、读取权限和网络。原配置未变更。',
    429: '目录验证请求受限，请稍后重试。',
  };

  function resetBinanceCatalogEditor() {
    state.binanceCatalog = null;
    state.binanceCatalogRevision = '';
    state.binanceCatalogKnownMissing = false;
    state.binanceCatalogAwaitingClear = false;
    state.binanceCatalogEpoch = 0;
    state.binanceCatalogBusy = state.binanceCatalogSaving = state.binanceCatalogAttempted = false;
    if ($('#binance-catalog-key')) $('#binance-catalog-key').value = '';
  }

  function invalidateBinanceCatalog() {
    state.binanceCatalog = null;
    return ++state.binanceCatalogEpoch;
  }

  function confirmBinanceCatalog(data) {
    const previousRevision = state.binanceCatalogRevision;
    state.binanceCatalog = data;
    state.binanceCatalogRevision = data.revision;
    state.binanceCatalogKnownMissing = !data.configured;
    if (previousRevision === data.revision || (!previousRevision && data.configured)) return;
    state.binanceCatalogAwaitingClear = !data.configured;
    // The credential has an independent revision. A status or paginated list
    // started before confirming a change (or an initially missing key) must
    // not republish old quotes as current.
    markStockRankLastRead();
    if (!state.statusBusy && !document.hidden) {
      window.clearTimeout(state.statusTimer);
      state.statusTimer = window.setTimeout(refreshStatus, 0);
    }
  }

  function readBinanceCatalog(data, includePreview = false) {
    if (!data || typeof data.revision !== 'string' || !data.revision || typeof data.configured !== 'boolean' ||
        (data.configured && (!Number.isSafeInteger(data.symbol_count) || data.symbol_count < 1 || typeof data.checked_at !== 'string' || !Number.isFinite(Date.parse(data.checked_at))))) {
      throw new Error('目录配置状态无法确认，请重新读取。');
    }
    const mask = data.api_key_preview;
    const preview = includePreview && data.configured && typeof mask === 'string' && mask.length === 9 && /^[A-Za-z0-9]{4}⋯[A-Za-z0-9]{4}$/.test(mask) ? mask : '';
    return { revision: data.revision, configured: data.configured, symbol_count: data.symbol_count, checked_at: data.checked_at, api_key_preview: preview };
  }

  function renderBinanceCatalog() {
    const input = $('#binance-catalog-key');
    if (!input) return;
    const saved = state.binanceCatalog;
    const unavailable = !saved || state.binanceCatalogBusy || state.loggingOut || state.loading;
    input.disabled = unavailable;
    $('#binance-catalog-save').disabled = unavailable || !input.value;
    $('#binance-catalog-refresh').disabled = Boolean(state.binanceCatalogBusy || state.loggingOut);
    $('#binance-catalog-clear').hidden = !saved?.configured;
    $('#binance-catalog-clear').disabled = unavailable || !saved?.configured || Boolean(input.value);
    const badge = $('#binance-catalog-badge');
    badge.textContent = saved?.configured ? `已配置 · ${saved.symbol_count} 个标的` : saved ? '未配置' : '保存状态未知';
    badge.title = saved?.configured ? `上次验证：${displayTime(saved.checked_at)}` : '';
    const preview = $('#binance-catalog-key-preview');
    preview.textContent = saved?.api_key_preview || '';
    preview.parentElement.hidden = !preview.textContent;
    $('#binance-catalog-draft').hidden = !input.value;
    input.placeholder = saved?.configured ? '已保存；填写新 Key 则替换' : '填写币安 API Key';
  }

  async function refreshBinanceCatalog() {
    if (!state.authenticated || state.loggingOut || state.binanceCatalogBusy) return;
    const epoch = state.epoch, notice = $('#binance-catalog-message');
    // Serialize credential reads and writes; a status outage also fences a pending GET.
    const catalogEpoch = invalidateBinanceCatalog();
    state.binanceCatalogBusy = true;
    state.binanceCatalogAttempted = true;
    renderBinanceCatalog();
    renderExtremeSettings();
    message(notice, '正在读取保存状态…');
    try {
      const data = readBinanceCatalog(await api(binanceCatalogAPI), true);
      if (epoch !== state.epoch || state.loggingOut || catalogEpoch !== state.binanceCatalogEpoch) return;
      confirmBinanceCatalog(data);
      message(notice, data.configured ? `上次目录验证：${displayTime(data.checked_at)}。` : '尚未配置币安美股目录 Key。');
    } catch (error) {
      if (epoch !== state.epoch || state.loggingOut) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      if (catalogEpoch !== state.binanceCatalogEpoch) return;
      const text = error.status === 403 ? '无权读取目录配置，请重新登录后再试。'
        : error.status === 429 ? '目录读取请求受限，请稍后重试。'
        : error.status >= 500 ? '无法读取币安美股目录配置，请检查服务端状态后重试。'
        : '目录配置状态无法确认，请重新读取。';
      message(notice, text, 'error');
    } finally {
      if (epoch === state.epoch) {
        state.binanceCatalogBusy = false;
        if (catalogEpoch !== state.binanceCatalogEpoch) message(notice, '目录保存状态待重新读取。', 'warning');
        renderBinanceCatalog(); renderExtremeSettings();
      }
    }
  }

  async function saveBinanceCatalog(clear) {
    if (!state.authenticated || state.loggingOut || state.loading || state.binanceCatalogBusy || !state.binanceCatalog) return;
    const input = $('#binance-catalog-key'), notice = $('#binance-catalog-message');
    if (clear) {
      if (!state.binanceCatalog.configured || input.value || !window.confirm('清除已保存的币安美股目录 Key？')) return;
    } else if (!/^[A-Za-z0-9]{64}$/.test(input.value)) {
      message(notice, '请输入完整的 64 位币安 API Key，不要添加空格。', 'error');
      return;
    }
    const epoch = state.epoch;
    const previous = state.binanceCatalog;
    const body = { revision: previous.revision, ...(clear ? { clear: true } : { api_key: input.value }) };
    invalidateBinanceCatalog();
    state.binanceCatalogBusy = true;
    state.binanceCatalogSaving = true;
    updateFormState();
    message(notice, clear ? '正在清除…' : '正在向币安验证股票目录…');
    let accepted = false;
    try {
      const result = await api(binanceCatalogAPI, { method: 'POST', body });
      if (epoch !== state.epoch) return;
      accepted = true;
      input.value = '';
      const written = readBinanceCatalog(result);
      const verified = readBinanceCatalog(await api(binanceCatalogAPI), true);
      if (epoch !== state.epoch) return;
      if (verified.revision === body.revision || written.revision !== verified.revision || verified.configured !== !clear ||
          written.configured !== verified.configured || written.symbol_count !== verified.symbol_count || written.checked_at !== verified.checked_at) {
        throw new Error('保存后的目录配置与读回状态不一致。');
      }
      confirmBinanceCatalog(verified);
      message(notice, clear ? '已清除目录 Key。' : `验证并保存成功：币安目录包含 ${verified.symbol_count} 个标的。`, 'success');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      if (accepted || !Object.hasOwn(catalogWriteErrors, error.status)) {
        input.value = '';
        message(notice, '结果未确认，请先读取保存状态，再决定是否重新操作。', 'warning');
      } else {
        // These responses reject the write before changing the saved credential.
        state.binanceCatalog = previous;
        message(notice, catalogWriteErrors[error.status], 'error');
      }
    } finally {
      if (epoch === state.epoch) { state.binanceCatalogBusy = false; state.binanceCatalogSaving = false; updateFormState(); }
    }
  }

