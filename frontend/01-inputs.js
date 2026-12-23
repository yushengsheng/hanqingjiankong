  const symbols = market => {
    const raw = $(`#${market}-symbols`).value;
    const saved = state.baseline?.markets[market].symbols;
    return saved && raw === saved.join('\n') ? [...saved] : [...new Set(symbolTokens(raw, market))];
  };
  const narrowASCII = value => String(value).replace(/[！-～]/g, character => String.fromCharCode(character.charCodeAt(0) - 0xfee0)).replace(/\u3000/g, ' ');
  function canonicalSymbol(value, market, futures = equityFutures(), stocks = equityStocks()) {
    const text = narrowASCII(value).replace(/[a-z]/g, character => character.toUpperCase()).replace(/\s/gu, '');
    // A saved ticker can also be a valid alias for another instrument.
    if (state.baseline?.markets[market].symbols.includes(text)) return text;
    if (market === 'alpaca' && futures) return text.replace(/[/\-]/g, '').replace(/^(.+)USDT$/, '$1');
    if (market === 'alpaca' && stocks) return text.replace(/^(.+)\/USDT$/, '$1');
    return market === 'binance' ? text.replace(/[/_-]/g, '') : text;
  }
  const quoteSymbols = ['FDUSD', 'USDT', 'USDC', 'BUSD', 'TUSD', 'USDP', 'DAI', 'USD', 'BTC', 'ETH', 'BNB', 'EUR', 'TRY'];
  function symbolTokens(value, market) {
    return narrowASCII(value).split(/[,，;；\r\n]+/u).flatMap(group => {
      const futures = market === 'alpaca' && equityFutures();
      const joined = market === 'binance' || futures ? group.replace(/\s*([/_-])\s*/gu, '$1') : group.replace(equityStocks() && market === 'alpaca' ? /\s*([./-])\s*/gu : /\s*([.-])\s*/gu, '$1');
      const parts = joined.trim().split(/\s+/u).filter(Boolean);
      const tokens = [];
      for (let index = 0; index < parts.length; index++) {
        let token = canonicalSymbol(parts[index], market, false);
        const next = canonicalSymbol(parts[index + 1] || '', market, false);
        const complete = quoteSymbols.some(quote => token.length > quote.length && token.endsWith(quote));
        if (market === 'binance' && !complete && quoteSymbols.includes(next)) { token += next; index++; }
        if (futures && !token.endsWith('USDT') && next === 'USDT') { token += next; index++; }
        tokens.push(canonicalSymbol(token, market));
      }
      return tokens;
    });
  }

  const durationUnits = {
    nanoseconds: 'ns', nanosecond: 'ns', '纳秒': 'ns', ns: 'ns',
    microseconds: 'us', microsecond: 'us', '微秒': 'us', us: 'us', 'µs': 'µs', 'μs': 'μs',
    milliseconds: 'ms', millisecond: 'ms', '毫秒': 'ms', ms: 'ms',
    seconds: 's', second: 's', secs: 's', sec: 's', '秒': 's', s: 's',
    minutes: 'm', minute: 'm', mins: 'm', min: 'm', '分钟': 'm', '分': 'm', m: 'm',
    hours: 'h', hour: 'h', hrs: 'h', hr: 'h', '小时': 'h', '时': 'h', h: 'h',
    days: 'd', day: 'd', '天': 'd', d: 'd'
  };
  const durationPattern = new RegExp(`((?:\\d+(?:\\.\\d*)?|\\.\\d+))(${Object.keys(durationUnits).sort((a, b) => b.length - a.length).join('|')})`, 'g');
  function canonicalDuration(value) {
    const text = narrowASCII(value).toLowerCase().replace(/\s/gu, '').replace(/^\+/, '');
    if (text === '0') return '0';
    let end = 0;
    const components = [];
    for (const match of text.matchAll(durationPattern)) {
      if (match.index !== end) return null;
      components.push(match[1] + durationUnits[match[2]]);
      end = match.index + match[0].length;
    }
    if (!end || end !== text.length || (components.length > 1 && components.some(component => component.endsWith('d')))) return null;
    return components.join('');
  }

  function seconds(value) {
    const text = canonicalDuration(value) || '';
    if (text === '0') return 0;
    if (/^(?:\d+(?:\.\d*)?|\.\d+)d$/.test(text)) return Number(text.slice(0, -1)) * 86400;
    const units = { ns: 1e-9, us: 1e-6, 'µs': 1e-6, 'μs': 1e-6, ms: 1e-3, s: 1, m: 60, h: 3600 };
    const pattern = /((?:\d+(?:\.\d*)?|\.\d+))(ns|us|µs|μs|ms|s|m|h)/g;
    let end = 0;
    let total = 0;
    for (const match of text.matchAll(pattern)) {
      if (match.index !== end) return NaN;
      total += Number(match[1]) * units[match[2]];
      end = match.index + match[0].length;
    }
    return end === text.length && end > 0 && Number.isFinite(total) ? total : NaN;
  }

  function numericText(value, percent = false) {
    let text = narrowASCII(value).replace(/\s/gu, '');
    if (percent && text.endsWith('%')) text = text.slice(0, -1);
    if (!/^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?$/.test(text) || !Number.isFinite(Number(text))) return null;
    return text;
  }

  // Expand only the decimal point, never the amount through Number: that
  // would round long coefficients before Go's nanosecond conversion.
  function durationAmount(value) {
    if (value.length > 512) return null;
    const text = numericText(value);
    if (text === null || text.startsWith('-')) return null;
    const [coefficient, exponent = '0'] = text.replace(/^\+/, '').toLowerCase().split('e');
    const shift = Number(exponent);
    if (Math.abs(shift) > 512) return null;
    const [whole, fraction = ''] = coefficient.split('.');
    const digits = whole + fraction;
    const point = whole.length + shift;
    let decimal = point <= 0 ? `0.${'0'.repeat(-point)}${digits}`
      : point >= digits.length ? digits + '0'.repeat(point - digits.length)
      : `${digits.slice(0, point)}.${digits.slice(point)}`;
    decimal = decimal.replace(/^0+(?=\d)/, '');
    return decimal.length <= 512 ? decimal : null;
  }

  function durationNanos(value) {
    const text = canonicalDuration(value) || '';
    const limit = 1n << 63n;
    if (text === '0') return 0n;
    if (/^(?:\d+(?:\.\d*)?|\.\d+)d$/.test(text)) {
      // Standalone days use float64 multiplication in config.duration.UnmarshalYAML.
      const nanos = Number(text.slice(0, -1)) * 86400000000000;
      return Number.isFinite(nanos) && nanos < Number(limit) ? BigInt(Math.trunc(nanos)) : null;
    }
    const units = { ns: 1n, us: 1000n, 'µs': 1000n, 'μs': 1000n, ms: 1000000n, s: 1000000000n, m: 60000000000n, h: 3600000000000n };
    const pattern = /((?:\d+(?:\.\d*)?|\.\d+))(ns|us|µs|μs|ms|s|m|h)/g;
    let end = 0;
    let total = 0n;
    for (const match of text.matchAll(pattern)) {
      if (match.index !== end) return null;
      const [whole, digits = ''] = match[1].split('.');
      const unit = units[match[2]];
      let nanos = BigInt(whole || '0') * unit;
      // Match Go's leadingFraction precision and truncate each component, not the sum.
      let fraction = 0n;
      let scale = 1;
      for (const digit of digits) {
        const next = fraction * 10n + BigInt(digit);
        if (next > limit) break;
        fraction = next;
        scale *= 10;
      }
      if (fraction > 0n) nanos += BigInt(Math.trunc(Number(fraction) * (Number(unit) / scale)));
      total += nanos;
      if (total >= limit) return null;
      end = match.index + match[0].length;
    }
    return end === text.length && end > 0 ? total : null;
  }

  function sameDuration(expected, actual) {
    const nanos = durationNanos(expected);
    return nanos !== null && nanos === durationNanos(actual);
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
      const times = ['1m', '5m', '15m', '1h', '4h'];
      for (const value of times) {
        const button = textNode('button', value, 'preset-button'); button.type = 'button'; button.dataset.windowPreset = value;
        button.addEventListener('click', () => {
          raw.value = value;
          container.hidden = Boolean(raw.closest('.modal-panel'));
          sync();
          updateFormState();
          const card = raw.closest('.strategy-card');
          if (card) syncConditionSummary(card);
        });
        presets.append(button);
      }
      const custom = textNode('button', '自定义', 'preset-button');
      custom.type = 'button';
      custom.dataset.customWindow = '';
      custom.addEventListener('click', () => {
        container.hidden = false;
        custom.setAttribute('aria-pressed', 'true');
        for (const el of presets.querySelectorAll('[data-window-preset]')) el.setAttribute('aria-pressed', 'false');
        (amount.hidden ? raw : amount).focus();
      });
      presets.append(custom);
      container.before(presets);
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
