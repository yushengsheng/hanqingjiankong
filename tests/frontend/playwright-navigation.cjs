'use strict';
const assert = require('node:assert/strict');

const sections = ['monitor', 'alerts', 'history', 'strategies', 'connections', 'runtime', 'links', 'status', 'diagnostics', 'black-friday'];
async function activate(locator, action) {
  if (action === 'keyboard') await locator.press('Enter');
  else if (action === 'touch') await locator.tap();
  else await locator.click();
}

async function openMenu(page, action = 'click') {
  const toggle = page.locator('#menu-toggle');
  const nav = page.locator('nav.section-nav');
  assert.ok(await toggle.isVisible());
  assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
  assert.ok(await nav.isHidden());
  await activate(toggle, action);
  assert.equal(await toggle.getAttribute('aria-expanded'), 'true');
  await nav.waitFor();
}

async function navigate(page, name, action = 'click') {
  const closeManager = page.locator('#close-template-manager');
  if (await closeManager.isVisible()) await activate(closeManager, action);
  await openMenu(page, action);
  const view = name === 'strategies' ? 'alerts' : name === 'diagnostics' ? 'status' : name;
  const direct = view === 'monitor' || view === 'black-friday';
  const top = page.locator(direct ? '#tab-' + view : ['alerts', 'history'].includes(view) ? '#nav-alerts' : '#nav-settings');
  await activate(top, action);
  const button = page.locator('#tab-' + view);
  if (!direct) {
    await button.waitFor();
    if (await button.getAttribute('aria-current') !== 'page') await activate(button, action);
  }
  assert.equal(await top.getAttribute('aria-current'), 'page');
  assert.equal(await button.getAttribute('aria-current'), 'page');
  assert.equal(await page.locator('nav.section-nav [aria-current="page"]').count(), 1);
  const target = await button.getAttribute('aria-controls');
  assert.ok(target && await page.locator('#' + target).isVisible(), 'navigation must reveal the linked section: ' + name);
  assert.equal(await page.locator('#menu-toggle').getAttribute('aria-expanded'), 'false');
  assert.ok(await page.locator('nav.section-nav').isHidden());
  assert.ok(await page.locator('#refresh-status').isVisible(), 'status refresh must be available on every page');
  if (name === 'strategies') {
    await activate(page.locator('#tab-strategies'), action);
    await page.locator('#strategies-panel').waitFor();
    assert.ok(await closeManager.isVisible());
  }
  if (name === 'diagnostics') {
    await activate(page.locator('#runtime-diagnostics:not([open]) > summary'), action);
    await page.locator('#runtime-diagnostics[open]').waitFor();
  }
}

module.exports = { sections, openMenu, navigate };
