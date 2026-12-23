'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM } = require('jsdom');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
function documentForTest() {
  const dom = new JSDOM(fs.readFileSync(path.join(assets, 'index.html'), 'utf8'));
  dom.window.document.querySelector('#configuration-slot').append(dom.window.document.querySelector('#configuration-template').content.cloneNode(true));
  return dom;
}
test('the workspace menu links every destination to one accessible page', () => {
  const dom = documentForTest(), d = dom.window.document;
  try {
    const top = [...d.querySelectorAll('nav.section-nav button:is([data-tab], [data-section])')];
    assert.deepEqual(top.map(button => button.id), ['tab-monitor', 'nav-alerts', 'nav-settings', 'tab-black-friday']);
    assert.equal(d.querySelector('#add-nav-link').getAttribute('aria-controls'), 'links-panel');
    const deals = d.querySelector('#nav-settings + hr + #tab-black-friday');
    assert.equal(deals.textContent.trim(), '黑色星期五');
    const news = deals.nextElementSibling;
    assert.equal(news.textContent.trim(), '方程式新闻');
    assert.equal(news.href, 'https://eqn.news/');
    assert.equal(news.target, '');
    const alerts = [...d.querySelectorAll('#alert-tabs button:not([hidden])')];
    const settings = [...d.querySelectorAll('#settings-tabs button:not([hidden])')];
    assert.deepEqual(alerts.map(button => button.dataset.tab), ['alerts', 'history']);
    assert.deepEqual(settings.map(button => button.dataset.tab), ['connections', 'runtime', 'links', 'status']);
    const destinations = [...top, ...alerts, ...settings];
    assert.equal(new Set(destinations.map(button => button.getAttribute('aria-controls'))).size, destinations.length);
    for (const button of destinations) {
      assert.equal(button.id, button.dataset.tab ? 'tab-' + button.dataset.tab : 'nav-' + button.dataset.section);
      assert.ok(button.textContent.trim());
      const panel = d.getElementById(button.getAttribute('aria-controls'));
      assert.ok(panel, 'menu entry must control a page: ' + button.id);
    }
    assert.ok(d.querySelector('#alerts-panel #tab-strategies'));
    assert.ok(d.querySelector('#strategies-panel[role="dialog"] #close-template-manager'));
    assert.ok(d.querySelector('#results-section #runtime-diagnostics > summary'));
    const toggle = d.querySelector('#menu-toggle');
    assert.ok(d.getElementById(toggle.getAttribute('aria-controls')));
    assert.equal(toggle.getAttribute('aria-expanded'), 'false');
    assert.equal(d.querySelectorAll('[style], [onclick]').length, 0);
  } finally { dom.window.close(); }
});
