  function safeSettings(data) {
    if (data && !['binance_futures', 'binance_stocks'].includes(data.equity_source)) throw new Error('服务器返回的美股行情来源无效，请重新载入。');
    if (data && (!Array.isArray(data.alerts) || !Array.isArray(data.webhooks) || !Array.isArray(data.templates))) throw new Error('服务器返回的警报、模板或通知渠道格式不完整，请重新载入。');
    if (!data || typeof data.revision !== 'string' || !data.revision || typeof data.poll_interval !== 'string' || typeof data.dry_run !== 'boolean' || Object.hasOwn(data, 'rules') || !data.markets || markets.some(market => {
      const group = data.markets[market];
      return !group || Object.hasOwn(group, 'strategies') || !Array.isArray(group.symbols) || group.symbols.some(symbol => typeof symbol !== 'string');
    })) {
      throw new Error('服务器返回的配置格式不完整，请重新载入。');
    }
    return {
      revision: data.revision, poll_interval: data.poll_interval, dry_run: data.dry_run,
      equity_source: data.equity_source,
      markets: Object.fromEntries(markets.map(market => [market, {
        symbols: [...new Set(data.markets[market].symbols)]
      }])),
      default_webhook_id: data.default_webhook_id ?? '',
      telegram: safeTelegram(data.telegram),
      alerts: data.alerts.map(alert => {
        if (!alert || !markets.includes(alert.market) || typeof alert.symbol !== 'string' || !Array.isArray(alert.strategies)) throw new Error('警报格式不完整');
        return {
          market: alert.market, symbol: alert.symbol,
          strategies: alert.strategies.map(strategy => safeCondition(strategy))
        };
      }),
      webhooks: data.webhooks.map(target => {
        if (!target || typeof target.id !== 'string' || !target.id || typeof target.name !== 'string' || typeof target.configured !== 'boolean' || typeof target.headers_configured !== 'boolean') throw new Error('通知目标格式不完整');
        return { id: target.id, name: target.name, configured: target.configured, headers_configured: target.headers_configured };
      }),
      templates: data.templates.map(tpl => {
        if (!tpl || typeof tpl.id !== 'string' || !tpl.id || typeof tpl.name !== 'string' || !Array.isArray(tpl.strategies)) throw new Error('模板格式不完整');
        return {
          id: tpl.id,
          name: tpl.name,
          strategies: tpl.strategies.map(strategy => safeCondition(strategy, true))
        };
      })
    };
  }

  function sameTemplates(expected, actual) {
    if (!Array.isArray(expected) || !Array.isArray(actual) || expected.length !== actual.length) return false;
    return expected.every((t, idx) => {
      const o = actual[idx];
      return o && t.id === o.id && t.name === o.name && sameConditions(t.strategies, o.strategies);
    });
  }

  function sameSavedSettings(expected, actual) {
    if (JSON.stringify(expected.telegram) !== JSON.stringify(actual.telegram)) return false;
    if (expected.equity_source !== actual.equity_source) return false;
    if ((expected.default_webhook_id ?? '') !== (actual.default_webhook_id ?? '')) return false;
    if (!sameDuration(expected.poll_interval, actual.poll_interval) || expected.dry_run !== actual.dry_run) return false;
    return markets.every(market => JSON.stringify(expected.markets[market].symbols) === JSON.stringify(actual.markets[market].symbols));
  }

  function sameAlerts(expected, actual, bySymbol) {
    if (expected.length !== actual.length) return false;
    const index = bySymbol && new Map(actual.map(alert => [alertKey(alert.market, alert.symbol), alert]));
    if (index && index.size !== actual.length) return false;
    return expected.every((alert, i) => {
      const other = index ? index.get(alertKey(alert.market, alert.symbol)) : actual[i];
      return other && alert.market === other.market && alert.symbol === other.symbol &&
        sameConditions(alert.strategies, other.strategies);
    });
  }

  function acceptSettings(settings, invalidate) {
    state.baseline = settings;
    if (invalidate) invalidateRuntimeStatus();
    $('#revision-label').textContent = `版本 ${settings.revision}`;
  }

  function verifySettings(expected, actual, revision, bySymbol) {
    if (actual.revision !== revision) throw new Error('保存后配置版本又发生变化。请重新载入最新配置后检查。');
    if (!sameSavedSettings(expected, actual)) throw new Error('保存后读回的自选或运行设置与提交内容不一致，未能核对保存结果。');
    if (!sameTemplates(expected.templates, actual.templates) || !sameAlerts(expected.alerts, actual.alerts, bySymbol) ||
        JSON.stringify(expected.webhooks) !== JSON.stringify(actual.webhooks)) throw new Error('其他警报或通知目标读回不一致。');
  }

  function saveFailure() {
    return state.conflict ? '保存结果未能核对或配置冲突；草稿仍保留，请重新载入确认，暂不重复提交。' :
      '未保存：请检查参数、通知目标或引用关系；草稿仍保留。';
  }

  // Payloads can contain secrets. Only public changes belong in the expected readback.
  async function saveVerified({
    path, payload, changes, notice, scope = 'editor', bySymbol = false,
    progress = '正在保存并读回核对…', onAccepted, saved, failure = saveFailure
  }) {
    if (scope !== 'runtime' && alertMutationBlocked()) return;
    const epoch = state.epoch;
    const expected = { ...state.baseline, ...changes };
    state.pending = scope;
    updateFormState();
    if (scope === 'editor') $('#alert-fields').disabled = true;
    message(notice, progress);
    let accepted = false;
    try {
      const result = await api(path, { method: 'POST', body: { revision: state.revision, ...payload } });
      if (epoch !== state.epoch) return;
      accepted = true;
      onAccepted?.();
      if (typeof result.revision !== 'string' || !result.revision) throw new Error('服务器未返回配置版本。');
      const data = await api('/api/settings');
      if (epoch !== state.epoch) return;
      const verified = safeSettings(data);
      verifySettings(expected, verified, result.revision, bySymbol);
      acceptSettings(verified, true);
      const text = saved(result);
      message(notice, text ?? '保存成功 · 已读回核对。', 'success');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) {
        showLogin(scope === 'editor' ? '登录已过期，请重新登录。' : '登录已过期，请重新登录。未保存更改已清除。', 'error');
        return;
      }
      if (accepted || !error.status || error.status >= 500 || error.status === 409) state.conflict = true;
      message(notice, failure(error, accepted), 'error');
    } finally {
      if (epoch === state.epoch) {
        state.pending = '';
        if (scope === 'editor') $('#alert-fields').disabled = false;
        updateFormState();
      }
    }
  }
