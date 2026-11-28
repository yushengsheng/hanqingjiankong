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
test('unified monitor keeps notification and threshold editors collapsed behind accessible settings buttons', () => {
  const dom = documentForTest(), d = dom.window.document;
  try {
    const details = d.querySelector('#extreme-threshold-details');
    assert.ok(details.hidden, 'threshold configuration needs progressive disclosure');
    assert.equal(details.querySelectorAll('.extreme-thresholds-grid input').length, 4);
    for (const [toggle, editor] of [['extreme-notifications-toggle', 'extreme-notifications-editor'], ['extreme-threshold-toggle', 'extreme-threshold-details']]) {
      const button = d.getElementById(toggle);
      assert.equal(button.tagName, 'BUTTON');
      assert.equal(button.getAttribute('aria-expanded'), 'false');
      assert.equal(button.getAttribute('aria-controls'), editor);
      assert.equal(d.getElementById(editor).hidden, true);
    }
    for (const id of ['extreme-status-badge', 'extreme-threshold-summary', 'reload-extreme-btn']) {
      assert.equal(d.getElementById(id).closest('#extreme-notifications-editor, #extreme-threshold-details'), null, id + ' remains available when collapsed');
    }
    const rankings = d.querySelector('#extreme-rankings-section');
    assert.ok(rankings.compareDocumentPosition(d.querySelector('#extreme-config-section')) & 4, 'rankings must precede low-frequency configuration in reading order');
    assert.equal(d.querySelector('.extreme-settings-link').getAttribute('href'), '#extreme-config-section');
  } finally { dom.window.close(); }
});
test('unified monitor separates compact live health from detailed source diagnostics', () => {
  const dom = documentForTest(), d = dom.window.document;
  try {
    const details = d.querySelector('#extreme-source-details');
    assert.ok(details); assert.equal(details.open, false);
    assert.ok(details.querySelector('#extreme-source-diagnostics'));
    assert.equal(d.querySelector('#extreme-data-health').closest('details'), null, 'warnings cannot be hidden in diagnostics');
    assert.equal(d.querySelector('#extreme-market-counts').closest('details'), null);
    assert.equal(d.querySelectorAll('[style], [onclick]').length, 0);
  } finally { dom.window.close(); }
});
