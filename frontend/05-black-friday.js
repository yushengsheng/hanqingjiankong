  let blackFriday = null;

  function syncBlackFriday(available = true) {
    if (!blackFriday) return;
    if (available && state.authenticated && state.tab === 'black-friday' && !document.hidden) blackFriday.start();
    else blackFriday.stop();
    if (!state.authenticated) blackFriday = null;
  }

  function dealDeadline(item) {
    if (item.expiresAt) return Date.parse(item.expiresAt);
    // Date-only offers are valid through the last day in Beijing.
    return item.expires ? Date.parse(item.expires + 'T00:00:00+08:00') + 86400000 : Infinity;
  }

  function fridayCountdown(now) {
    const day = 86400000;
    const today = Math.floor((now + 8 * 3600000) / day);
    // The Friday following November's fourth Thursday, then Cyber Monday.
    const friday = year => {
      const first = Date.UTC(year, 10, 1);
      return first / day + 22 + (11 - new Date(first).getUTCDay()) % 7;
    };
    const year = new Date(today * day).getUTCFullYear();
    let days = friday(year) - today;
    if (days < -3) days = friday(year + 1) - today;
    if (days === 0) return '今天是黑色星期五';
    if (days === -3) return '今天是网络星期一';
    return days > 0 ? '距黑五还有 ' + days + ' 天' : '距网络星期一还有 ' + (days + 3) + ' 天';
  }

  function dealClosingSoon(item, now) {
    const remaining = dealDeadline(item) - now;
    return remaining > 0 && remaining <= 72 * 3600000;
  }

  function dealCard(item, soon) {
    const card = textNode('article', '', 'deal-card');
    const header = textNode('div', '', 'deal-header');
    header.append(textNode('span', item.cat, 'deal-category'));
    if (item.kind) header.append(textNode('span', item.kind, item.kind === '待核实' ? 'deal-warning' : 'muted'));
    const title = item.brand && !item.name.toLowerCase().includes(item.brand.toLowerCase()) ? item.brand + ' ' + item.name : item.name;
    card.append(header, textNode('h3', title));
    if (item.spec) card.append(textNode('p', item.spec, 'muted'));
    const offer = textNode('div', '', 'deal-offer');
    offer.append(textNode('strong', item.price || '查看活动详情'));
    if (item.orig && item.orig !== item.price) offer.append(textNode('s', item.orig, 'muted'));
    card.append(offer);
    if (item.note) card.append(textNode('p', item.note, 'deal-note'));
    if (item.code) {
      const coupon = textNode('div', '', 'deal-code');
      const copy = textNode('button', '复制优惠码');
      copy.type = 'button';
      copy.setAttribute('aria-live', 'polite');
      copy.addEventListener('click', async () => {
        try {
          await navigator.clipboard.writeText(item.code);
          copy.textContent = '已复制';
        } catch {
          copy.textContent = '请手动复制';
        }
      });
      coupon.append(textNode('code', item.code), copy);
      card.append(coupon);
    }
    const meta = textNode('div', '', 'deal-meta');
    if (item.region) meta.append(textNode('span', item.region));
    const expiry = item.expiresAt ? displayTime(item.expiresAt).slice(0, 16) + ' 北京时间' : item.expires;
    if (item.ends || expiry) meta.append(textNode('span', item.ends && item.ends !== item.expires ? item.ends : expiry + ' 截止', soon ? 'deal-warning' : ''));
    if (meta.childElementCount) card.append(meta);
    const footer = textNode('div', '', 'deal-footer');
    const source = [...new Set([item.source, item.src !== '厂商官网' && item.src, item.verified && item.verified + ' 核实'].filter(Boolean))];
    footer.append(textNode('span', source.join(' · ')));
    if (validLinkURL(item.url) && /^https:\/\//i.test(item.url)) {
      const link = textNode('a', '查看活动 ↗');
      link.href = item.url;
      link.rel = 'external noopener noreferrer';
      link.target = '_blank';
      link.setAttribute('aria-label', '查看活动 ' + title + '（新窗口）');
      footer.append(link);
    }
    card.append(footer);
    return card;
  }

  function mountBlackFriday() {
    blackFriday?.stop();
    const categories = $('#deals-categories'), search = $('#deals-search'), brand = $('#deals-brand');
    const reset = $('#deals-reset'), empty = $('#deals-empty'), grid = $('#deals-grid');
    const sources = $('#deals-sources'), retry = $('#deals-retry'), notice = $('#deals-message');
    const filters = [...document.querySelectorAll('[data-deals-filter]')];
    const isAI = item => /^AI(?:\s|$)/i.test(item.cat);
    const inCategory = item => !category || (category === 'AI' ? isAI(item) : item.cat === category);
    const pressed = button => button.getAttribute('aria-pressed') === 'true';
    let items = [], category = '', loaded = false;
    let timer, generation = 0, active = false, loading = false;
    // Use the panel's HTTP clock if available, including while a later refresh fails.
    let clockOffset = 0;
    const now = () => Date.now() + clockOffset;
    const cards = new Map();

    function render() {
      const time = now();
      const query = search.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
      const flags = filters.filter(pressed).map(button => button.dataset.dealsFilter);
      const selected = brand.value;
      const matches = items.filter(item => {
        if (!inCategory(item) || (selected && item.brand !== selected)) return false;
        if (flags.includes('limited') && item.kind !== '限时优惠') return false;
        if (flags.includes('official') && !item.official) return false;
        if (flags.includes('code') && !item.code || flags.includes('soon') && !dealClosingSoon(item, time)) return false;
        if (!query.length) return true;
        const keywords = [item.brand, item.name, item.cat, item.kind, item.spec, item.price, item.region, item.code, item.note, item.source].join(' ').toLowerCase();
        return query.every(term => keywords.includes(term));
      });
      reset.hidden = !category && !selected && !query.length && !flags.length;
      $('#deals-matches').textContent = loaded ? '显示 ' + matches.length + ' 条' : '';
      // Filtering preserves source order. Only keep cards that remain attached in this snapshot.
      const visible = new Set(matches);
      for (const [item, cached] of cards) {
        if (visible.has(item) && cached.soon === dealClosingSoon(item, time)) continue;
        cached.card.remove();
        cards.delete(item);
      }
      let cursor = grid.firstElementChild;
      for (const item of matches) {
        if (cards.has(item)) {
          cursor = cursor.nextElementSibling;
          continue;
        }
        const soon = dealClosingSoon(item, time);
        const card = dealCard(item, soon);
        cards.set(item, { card, soon });
        grid.insertBefore(card, cursor);
      }
      empty.hidden = !loaded || matches.length > 0;
      empty.textContent = items.length ? '没有符合条件的优惠，请调整筛选。' : '暂无可展示的优惠。';
    }

    function chooseCategory(value, preferredBrand = '') {
      category = value;
      for (const button of categories.children) button.setAttribute('aria-pressed', String(button.dataset.category === value));
      const brands = [...new Set(items.filter(inCategory).map(item => item.brand).filter(Boolean))].sort((a, b) => a.localeCompare(b, 'zh-CN'));
      brand.replaceChildren(new Option('全部厂商', ''), ...brands.map(label => new Option(label, label)));
      if (brands.includes(preferredBrand)) brand.value = preferredBrand;
      render();
    }

    function displayCatalog() {
      const ai = items.filter(isAI);
      const aiBrands = new Set(ai.map(item => item.brand).filter(Boolean)).size;
      $('#deals-total').textContent = loaded ? items.length + ' 条优惠' + (aiBrands ? ' · ' + aiBrands + ' 家 AI 厂商' : '') : '正在收集优惠…';
      const counts = new Map([['', items.length]]);
      if (ai.length) counts.set('AI', ai.length);
      for (const item of [...ai, ...items.filter(item => !isAI(item))]) {
        if (item.cat && item.cat !== 'AI') counts.set(item.cat, (counts.get(item.cat) || 0) + 1);
      }
      categories.replaceChildren(...Array.from(counts, ([key, count]) => {
        const button = textNode('button', key === 'AI' ? '全部 AI' : key || '全部');
        button.type = 'button';
        button.dataset.category = key;
        button.append(textNode('span', count));
        return button;
      }));
      chooseCategory(counts.has(category) ? category : '', brand.value);
    }

    function expireOffers() {
      const time = now();
      $('#deals-countdown').textContent = fridayCountdown(time);
      const current = items.filter(item => dealDeadline(item) > time);
      if (current.length === items.length) return;
      items = current;
      displayCatalog();
    }

    function display(snapshot) {
      const rank = item => (item.kind === '待核实' ? 2 : 0) + (isAI(item) ? 0 : 1);
      const time = now();
      $('#deals-countdown').textContent = fridayCountdown(time);
      const current = snapshot.items.filter(item => dealDeadline(item) > time).sort((a, b) => rank(a) - rank(b));
      if (!sameFlatRows(current, items)) items = current;
      const warming = !items.length && (snapshot.refreshing || !snapshot.checked);
      loaded = !warming;
      displayCatalog();
      const updated = parseSourceTime(snapshot.updated) ? '更新于 ' + displayTime(snapshot.updated).slice(0, 16) : '等待首次更新';
      $('#deals-updated').textContent = '每日监测一次 · ' + updated;
      const providers = snapshot.sources || [];
      sources.hidden = !providers.length;
      sources.querySelector('summary').textContent = '数据来源 ' + providers.filter(s => s.ok).length + '/' + providers.length;
      const checks = providers.map(s => textNode('li', s.name + (s.ok ? ' · ' + s.count + ' 条' : ' · 未更新'), s.ok ? '' : 'deal-warning'));
      if (parseSourceTime(snapshot.checked)) checks.unshift(textNode('li', '最近检查 ' + displayTime(snapshot.checked).slice(0, 16)));
      sources.querySelector('ul').replaceChildren(...checks);
      if (warming || snapshot.refreshing) message(notice, '正在更新优惠，完成后自动显示最新结果。');
      else if (snapshot.stale || providers.some(s => !s.ok)) message(notice, '部分来源未更新，保留的历史报价请到活动页核实。', 'warning');
      else message(notice, '');

      return warming || snapshot.refreshing;
    }

    async function read() {
      if (!active || loading) return;
      const current = generation;
      window.clearTimeout(timer);
      loading = true;
      retry.hidden = true;
      let delay = 3600000;
      try {
        expireOffers();
        const data = await api('/api/black-friday', { onHeaders(headers) {
          const time = Date.parse(headers?.get?.('Date'));
          if (current === generation && Number.isFinite(time)) clockOffset = time - Date.now();
        } });
        if (current !== generation) return;
        if (!Array.isArray(data?.items)) throw new Error('优惠数据格式有误。');
        if (display(data)) delay = 15000;
      } catch (error) {
        if (current !== generation) return;
        if (error.status === 401) return showLogin('登录已过期，请重新登录。', 'error');
        expireOffers();
        if (!loaded) $('#deals-total').textContent = '暂时无法读取优惠';
        message(notice, error.message + (items.length ? ' 当前保留上次读取的优惠。' : ''), 'error');
        retry.hidden = false;
      } finally {
        if (current === generation) {
          loading = false;
          const time = now();
          for (const item of items) delay = Math.min(delay, Math.max(1000, dealDeadline(item) - time + 1));
          // These reads only consult the panel's local snapshot, never the providers.
          timer = window.setTimeout(read, delay);
        }
      }
    }

    categories.addEventListener('click', event => {
      const button = event.target.closest('button');
      if (button && !pressed(button)) chooseCategory(button.dataset.category);
    });
    search.addEventListener('input', render);
    brand.addEventListener('change', render);
    for (const button of filters) button.addEventListener('click', () => {
      button.setAttribute('aria-pressed', String(!pressed(button)));
      render();
    });
    reset.addEventListener('click', () => {
      search.value = '';
      for (const button of filters) button.setAttribute('aria-pressed', 'false');
      chooseCategory('');
      search.focus();
    });
    retry.addEventListener('click', read);
    $('#refresh-status').addEventListener('click', read);
    blackFriday = {
      start() {
        if (active) return;
        active = true;
        read();
      },
      stop() {
        if (!active) return;
        active = loading = false;
        generation++;
        window.clearTimeout(timer);
      }
    };
  }
