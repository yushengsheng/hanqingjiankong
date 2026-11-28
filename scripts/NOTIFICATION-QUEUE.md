# Notification queue diagnostics (v0.8.11)

The Telegram sender and retired Weixin implementation share `AlertQueue`, but only
Telegram implements target pausing and short pacing. Neither implementation changes
the event/Webhook source database. Do not enable Weixin to diagnose Telegram.

## Sending policy

- A structured Telegram `429` persists `telegram.blocked_until` in the independent,
  source/bot/chat-bound state database **in the same transaction** as the retryable
  event result. It unconditionally stops the current batch, even if database I/O
  takes longer than the backoff. All later polls/restarts honor that deadline.
- Positive integer `retry_after` is not truncated to one day. Without a valid
  positive integer, existing exponential fallback is used (15–300 seconds).
- Pending events still enter the queue during a target pause. Source cancellations
  and the live TTL still apply: `min(expires_at, created_at + 900 seconds)`.
- Sending is spaced by a short maximum wait of 1.05 seconds per attempted event,
  including across restart. Provider backoff is never implemented as a long sleep.
  The final source cancellation/TTL check still occurs after connection, before POST.
- Unknown/failed/invalid entries never acquire retry eligibility. Crash-interrupted
  `sending` becomes `unknown`. A positive platform acknowledgment means accepted,
  not read or device receipt. State-result commit failure remains ambiguous and
  cannot justify retrying the interrupted event.
- The explicit `test` CLI action is unchanged: it is a manually authorized direct
  connectivity test, not a queue event. Do not invoke it from diagnostics.

## Health versus timer exit status

`once()` reports newly quarantined invalid input, recovered interrupted sending,
and failures from attempts in the current poll. An idle later poll is allowed to
succeed; a historical unknown does not make every timer run fail forever.

`status().health.needs_attention` is separate and sticky while unresolved
unknown/failed/invalid evidence exists. At the existing 30-day detail retention
boundary, failed/invalid rows are replaced by aggregate archived counters in the
same transaction as deletion. Unknown rows remain retained. No acknowledgment,
automatic clearing, or historical replay mechanism is introduced. Failures already
purged before this upgrade cannot be reconstructed.

## Safe status

`counts` includes zero-valued standard states. `expired_count` counts retained
expired rows, not lifetime expirations. `oldest_pending_age_seconds` measures event
age across pending/retryable/waiting_session rows, not time since last retry.
Legacy rows lack a trustworthy creation timestamp: age is `null`, with
`pending_age_unavailable_count` identifying the gap.

`last_poll` is the last poll **start**, not successful completion. Missing/stale
polls need a separate liveness warning. `target_paused_until` is a Unix UTC deadline;
`target_paused` compares it with now. Status exposes no identity, message text,
source path, token, key, or arbitrary provider response.

The machine-readable integration contract is `../notify-contract.json` relative
to this release's source root. Go diagnostics must read the state DB directly using
SQLite read-only mode and one read snapshot, tolerate old schema/absent metadata,
and never invoke the credential-loading Telegram CLI or migrate production state.
An unavailable DB is unavailable, not a healthy empty queue.

## Isolated verification

```sh
python3 -W error::ResourceWarning -m unittest discover -s tests -p 'test_*.py' -v
```

Tests use disposable SQLite, synthetic credentials, loopback HTTP, and fake Hermes
subprocesses. Coverage includes restart/concurrent pollers, 429 >86400, exact pause
boundaries, cancellation/TTL during pauses and pacing, atomic rollback via SQLite
abort triggers, retention counters, legacy schema/metadata, and no replay of
ambiguous/permanent results. No production database or actual chat target is used.

Recorded release-copy verification: **93 tests passed** (35.024 seconds), including
14 new queue-health regressions; `git diff --check` passed. Behavioral RED was
observed before implementing target-wide 429, sticky health, safe statistics,
short pacing, legacy throttle seeding, new-invalid attention, and unconditional
429 batch termination. Other boundary cases are additional passing coverage.
