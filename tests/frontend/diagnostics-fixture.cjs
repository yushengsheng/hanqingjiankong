'use strict';
// Synthetic GET-only data. Never reads production notification storage.
const checkedAt = '2026-11-19T16:00:00.123456789Z';
const diagnosticsFixture = () => ({
  version: 'v0.8.11', checked_at: checkedAt,
  telegram: {
    available: true,
    counts: { pending: 2, retryable: 3, waiting_session: 4, sending: 1, unknown: 5, failed: 6, invalid: 7, expired: 8, accepted: 9, cancelled: 10 },
    unresolved_counts: { unknown: 5, failed: 106, invalid: 207 }, needs_attention: true,
    cursor: 523, source_max_rowid: 530, unconsumed_rows: 7,
    oldest_pending_age_seconds: 125.5, pending_age_unavailable_count: 0,
    last_poll: '2026-11-19T15:58:29Z', target_paused_until: '2026-11-21T16:00:00Z', target_paused: true,
    database_bytes: 339968, wal_bytes: 0,
  },
  webhook: { available: true, counts: { pending: 11, accepted: 39, failed: 1, expired: 2, cancelled: 3 }, needs_attention: true, database_bytes: 60858368, wal_bytes: 4140632 },
});
module.exports = { checkedAt, diagnosticsFixture };
