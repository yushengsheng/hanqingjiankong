'use strict';
// Synthetic GET-only data. Never reads production notification storage.
const checkedAt = '2026-11-19T16:00:00.123456789Z';
const diagnosticsFixture = () => ({
  version: 'v0.8.11', checked_at: checkedAt,
  telegram: {
    available: true,
    counts: { pending: 2, retryable: 3, sending: 1, unknown: 5, failed: 6, expired: 8, accepted: 9, cancelled: 10 },
    needs_attention: true,
  },
  webhook: { available: true, counts: { pending: 11, accepted: 39, failed: 1, expired: 2, cancelled: 3 }, needs_attention: true, database_bytes: 60858368, wal_bytes: 4140632 },
});
module.exports = { checkedAt, diagnosticsFixture };
