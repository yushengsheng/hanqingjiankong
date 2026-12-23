'use strict';
// Explicit local benchmark, not a timing-sensitive regression test.
const path = require('node:path');
const { boot, until } = require('./render-performance-fixture.cjs');
const stats = values => { const sorted = [...values].sort((a,b) => a-b); return { samplesMs: values, medianMs: sorted[Math.floor(sorted.length / 2)], p95Ms: sorted[Math.ceil(sorted.length * .95)-1] }; };

function sample(prepare) {
  const values = [];
  for (let n = 0; n < 23; n++) {
    const apply = prepare(n);
    const start = performance.now();
    apply();
    if (n >= 2) values.push(performance.now() - start);
  }
  return stats(values);
}

async function liveUpdates(page) {
  const { $, w, fixture } = page;
  const poll = count => sample(n => {
    const next = structuredClone(fixture.status);
    for (const row of next.watch_quotes.slice(0, count)) row.price += n + 1;
    for (const row of next.last_results.slice(0, count * 5)) row.price += n + 1;
    return () => w.__renderBench.renderStatus(next, true);
  });
  const polls = { unchanged: poll(0), oneChanged: poll(1), allChanged: poll(100) };
  if (!$('#tab-black-friday')) return { polls };
  const items = Array.from({ length: 240 }, (_, i) => ({
    brand: 'Vendor ' + i % 75, cat: i % 5 ? 'AI 编程' : '开发工具', name: 'Plan ' + i, price: '$49',
    spec: '年付', orig: '$99', code: i % 3 ? '' : 'SAMPLE', url: 'https://deals.fixture.test/' + i
  }));
  const fetch = w.fetch;
  w.fetch = async (url, options) => url === '/api/black-friday'
    ? { ok: true, json: async () => ({ items }) } : fetch(url, options);
  $('#tab-black-friday').click();
  const grid = $('#deals-grid'), search = $('#deals-search');
  await until(() => grid.childElementCount === items.length, 'synthetic deals');
  const dealsSearch = sample(n => {
    search.value = n % 2 ? 'AI' : 'A';
    return () => search.dispatchEvent(new w.Event('input', { bubbles: true }));
  });
  return { polls, dealsSearch };
}
(async () => {
  const directory = process.env.MW_PERF_ASSETS && path.resolve(process.env.MW_PERF_ASSETS);
  const page = await boot({ directory, count: 100, conditions: 5 });
  try {
    const { displayNumber, renderStatus } = page.w.__renderBench;
    const values = Array.from({ length: 2000 }, (_, i) => (i % 2 ? -1 : 1) * (1234567.0123456789 + i / 7));
    values.push(0, -0, Number.MIN_VALUE, Number.MAX_VALUE, 1e-10, 1e21, NaN, Infinity);
    const format = [], render = [];
    for (let round = 0; round < 7; round++) {
      let start = performance.now();
      for (let n = 0; n < 5; n++) for (const value of values) displayNumber(value);
      format.push(performance.now() - start);
      start = performance.now();
      renderStatus(page.fixture.status, true);
      render.push(performance.now() - start);
    }
    const updates = await liveUpdates(page);
    page.check();
    console.log(JSON.stringify({ runtime: process.version, environment: 'Node/jsdom synthetic DOM; not browser or production latency', repeats: 7,
      fixture: { symbols: 100, conditions: 500, events: 50, detailsOpen: page.$('#result-details').open, historyOpen: page.$('#alert-history-details').open },
      formatOperationsPerSample: values.length * 5, format: stats(format), statusRender: stats(render), updates,
      finalResultNodes: page.$('#result-list').querySelectorAll('*').length, finalHistoryNodes: page.$('#alert-history-list').querySelectorAll('*').length }, null, 2));
  } finally { await page.close(); }
})().catch(error => { console.error(error.stack); process.exitCode = 1; });
