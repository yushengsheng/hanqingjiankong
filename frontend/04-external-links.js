  let editingLink = -1;

  function syncLinkArrows() {
    const strip = $('#nav-link-strip'), menu = $('#custom-nav-links');
    if (!strip) return;
    const prev = $('#prev-links'), next = $('#next-links');
    prev.hidden = next.hidden = !strip.clientWidth || menu.scrollWidth <= strip.clientWidth + 1;
    prev.disabled = menu.scrollLeft < 1;
    next.disabled = menu.scrollLeft + menu.clientWidth >= menu.scrollWidth - 1;
  }

  if (window.ResizeObserver) new ResizeObserver(syncLinkArrows).observe($('#navigation-slot'));

  function linkDraftDirty() {
    if (!state.externalLinks) return false;
    const saved = state.externalLinks.items[editingLink];
    return $('#link-name').value !== (saved?.name ?? '') || $('#link-url').value !== (saved?.url ?? '');
  }

  function validLinkURL(value) {
    if (typeof value !== 'string' || !/^https?:\/\/[^/]/i.test(value) || /[\s\\]/.test(value)) return false;
    try {
      const url = new URL(value);
      return url.hostname && !url.username && !url.password;
    } catch { return false; }
  }

  function setLinkEditor(index = -1) {
    editingLink = index;
    const item = state.externalLinks?.items[index];
    $('#link-name').value = item?.name ?? '';
    $('#link-url').value = item?.url ?? '';
    $('#save-link').textContent = item ? '保存修改' : '添加链接';
    $('#cancel-link').hidden = !item;
    message($('#link-message'), '');
  }

  function linkDetails(container, anchor) {
    const url = document.createElement('span');
    url.className = 'field-hint';
    url.textContent = anchor.href;
    container.replaceChildren(anchor, url);
  }

  function applyExternalLinks(data) {
    const valid = data?.revision && Array.isArray(data.items) && data.items.every(item => item?.name && validLinkURL(item.url));
    state.externalLinks = valid ? data : null;
    setLinkEditor();
    const menu = $('#custom-nav-links'), list = $('#custom-link-list');
    menu.replaceChildren();
    list.replaceChildren();
    if (!valid) {
      message($('#link-message'), '外部链接读取失败，请刷新页面后重试。', 'error');
      return;
    }
    data.items.forEach(({ name, url }, index) => {
      const anchor = $('.section-nav > a').cloneNode(true);
      anchor.querySelector('span').textContent = name;
      anchor.title = name;
      anchor.href = url;
      menu.append(anchor);
      const row = $('#link-row-template').content.firstElementChild.cloneNode(true);
      linkDetails(row.firstElementChild, anchor.cloneNode(true));
      row.querySelector('[data-edit-link]').addEventListener('click', () => editLink(index));
      row.querySelector('[data-delete-link]').addEventListener('click', () => {
        if (linkDraftDirty() && editingLink !== index) {
          message($('#link-message'), '请先保存或取消正在编辑的链接。', 'error');
          return;
        }
        if (window.confirm(`确定删除「${name}」吗？`)) saveExternalLinks(data.items.filter((_, i) => i !== index), '已删除链接。');
      });
      list.append(row);
    });
    syncLinkArrows();
  }

  function editLink(index) {
    if (index !== editingLink) {
      if (linkDraftDirty() && !window.confirm('放弃当前链接的未保存更改？')) return;
      setLinkEditor(index);
    }
    $('#link-name').focus();
  }

  async function saveExternalLinks(items, success) {
    if ($('#link-fields').disabled) return;
    const adding = items.length > state.externalLinks.items.length;
    const epoch = state.epoch;
    state.pending = 'links';
    updateFormState();
    message($('#link-message'), '正在保存…');
    try {
      const data = await api('/api/external-links', { method: 'POST', body: { revision: state.externalLinks.revision, items } });
      if (state.epoch !== epoch) return;
      applyExternalLinks(data);
      if (state.externalLinks) {
        message($('#link-message'), success, 'success');
        const menu = $('#custom-nav-links');
        if (adding) menu.scrollLeft = menu.scrollWidth;
      }
    } catch (error) {
      if (state.epoch !== epoch) return;
      if (error.status === 401) showLogin('登录已过期，请重新登录。', 'error');
      else message($('#link-message'), error.message, 'error');
    } finally {
      if (state.epoch === epoch) {
        state.pending = '';
        updateFormState();
      }
    }
  }

  function mountExternalLinks(navigate) {
    const menu = $('#custom-nav-links');
    menu.addEventListener('scroll', syncLinkArrows);
    $('#prev-links').addEventListener('click', () => { menu.scrollLeft -= menu.clientWidth; });
    $('#next-links').addEventListener('click', () => { menu.scrollLeft += menu.clientWidth; });
    linkDetails($('#built-in-link'), $('.section-nav > a').cloneNode(true));
    $('#add-nav-link').addEventListener('click', () => {
      navigate('links');
      editLink(-1);
    });
    $('#link-form').addEventListener('input', () => {
      $('#cancel-link').hidden = editingLink < 0 && !linkDraftDirty();
      message($('#link-message'), '');
    });
    $('#cancel-link').addEventListener('click', () => {
      setLinkEditor();
      $('#link-name').focus();
    });
    $('#link-form').addEventListener('submit', event => {
      event.preventDefault();
      if ($('#link-fields').disabled) return;
      const name = $('#link-name').value.trim(), url = $('#link-url').value.trim();
      if (!name || !validLinkURL(url)) {
        message($('#link-message'), !name ? '请输入链接名称。' : '请输入完整的 http:// 或 https:// 网址，不能包含登录信息。', 'error');
        $(name ? '#link-url' : '#link-name').focus();
        return;
      }
      const items = state.externalLinks.items.slice();
      items[editingLink < 0 ? items.length : editingLink] = { name, url };
      saveExternalLinks(items, editingLink < 0 ? '已添加到菜单。' : '已保存修改。');
    });
  }
