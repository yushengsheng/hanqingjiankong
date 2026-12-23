  // Keep wire fields, input conversion and readback comparisons in step.
  const strategySchema = {
    id: 'text', window: 'duration', direction: 'text', threshold_percent: 'number',
    cooldown: 'duration', reset_ratio: 'number', anchor_tolerance: 'duration', max_price_age: 'duration'
  };
  const strategyFields = Object.keys(strategySchema);
  const conditionFields = strategyFields.filter(name => name !== 'id');
  const durationFields = strategyFields.filter(name => strategySchema[name] === 'duration');

  function templateCondition(strategy) {
    const condition = {};
    for (const name of strategyFields) condition[name] = strategy[name];
    condition.webhook_id = strategy.webhook_id;
    return condition;
  }

  function safeCondition(strategy, template = false) {
    if (!strategy || typeof strategy.webhook_id !== 'string' || strategyFields.some(name =>
      strategySchema[name] === 'number' ? !Number.isFinite(strategy[name]) : typeof strategy[name] !== 'string'
    )) throw new Error(template ? '模板条件格式不完整' : '警报条件格式不完整');
    const condition = templateCondition(strategy);
    if (!template && strategy.paused !== undefined) {
      if (typeof strategy.paused !== 'boolean') throw new Error('警报启用状态不完整');
      if (strategy.paused) condition.paused = true;
    }
    return condition;
  }

  function validConditions(strategies) {
    if (new Set(strategies.map(rule => rule.id)).size !== strategies.length) return false;
    return strategies.every(rule => {
      const windowSeconds = seconds(rule.window);
      return /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(rule.id) && ['up', 'down', 'both'].includes(rule.direction) &&
        Number.isFinite(rule.threshold_percent) && rule.threshold_percent > 0 &&
        rule.reset_ratio > 0 && rule.reset_ratio < 1 &&
        windowSeconds >= 60 && windowSeconds <= 2592000 &&
        seconds(rule.cooldown) >= 0 && seconds(rule.anchor_tolerance) > 0 && seconds(rule.max_price_age) > 0;
    });
  }

  // Applying a template assigns alert-specific IDs and preserves each alert's pause state.
  function sameConditions(expected, actual, { matchTemplate = false } = {}) {
    return expected.length === actual.length && expected.every((rule, i) => {
      const other = actual[i];
      if (!other || rule.webhook_id !== other.webhook_id) return false;
      if (!matchTemplate && (rule.id !== other.id || Boolean(rule.paused) !== Boolean(other.paused))) return false;
      return conditionFields.every(name => strategySchema[name] === 'duration'
        ? sameDuration(rule[name], other[name]) : rule[name] === other[name]);
    });
  }

  function nextAlertId(strategies) {
    let index = 1;
    while (strategies.some(item => item.id === 's' + index)) index++;
    return 's' + index;
  }

  const alertKey = (market, symbol) => `${market}:${symbol}`;

  function alertGroup({ market, symbol }) {
    return state.baseline.alerts.find(alert => alert.market === market && alert.symbol === symbol)
      || { market, symbol, strategies: [] };
  }
