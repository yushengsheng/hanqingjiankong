"""Isolated notification durability/status regressions; HTTP is loopback only."""
import unittest
from time import time

from test_telegram_alerts import TelegramFixture, test_db


class QueueHealthTests(TelegramFixture):
    def test_target_throttle_stops_batch_and_survives_restart(self):
        from telegram_alerts import TelegramQueue
        self.queue.initialize()
        for name in ('first', 'second'):
            self.fixture.insert(self.fixture.event(name))
        self.reply = (429, {'ok': False, 'error_code': 429, 'parameters': {'retry_after': 172801}})
        self.assertTrue(self.queue.once())
        self.assertEqual(len(self.requests), 1, '429 must stop this target batch')
        self.assertEqual(self.rows()['second'], ('pending', 0, 0))
        with test_db(self.state) as db:
            paused = float(db.execute("SELECT value FROM meta WHERE key='telegram.blocked_until'").fetchone()[0])
        self.assertGreater(paused, time() + 172790)
        restarted = TelegramQueue(str(self.fixture.source), str(self.state), self.bot)
        self.fixture.insert(self.fixture.event('new'))
        self.assertFalse(restarted.once(), 'historical throttling does not fail every timer run')
        self.assertEqual(len(self.requests), 1)
        self.assertEqual(self.rows()['new'], ('pending', 0, 0))
    def test_health_is_sticky_across_idle_poll_and_retention_without_replay(self):
        from telegram_alerts import TelegramQueue
        self.queue.initialize()
        self.reply = (502, {})
        self.fixture.insert(self.fixture.event('uncertain'))
        self.assertTrue(self.queue.once())
        self.reply = (403, {'ok': False, 'error_code': 403})
        self.fixture.insert(self.fixture.event('failed'))
        self.assertTrue(self.queue.once())
        self.fixture.insert(self.fixture.event('invalid', price=-1))
        self.assertTrue(self.queue.once(), 'a newly quarantined invalid event is a current-poll failure')
        with test_db(self.state) as db:
            db.execute("UPDATE outbox SET terminal_at=? WHERE status IN ('failed','invalid')", (time() - 31 * 86400,))
        restarted = TelegramQueue(str(self.fixture.source), str(self.state), self.bot)
        self.assertFalse(restarted.once(), 'old issues must not fail an idle timer forever')
        health = restarted.status().get('health', {})
        self.assertEqual(health.get('unresolved_counts'), {'unknown': 1, 'failed': 1, 'invalid': 1})
        self.assertTrue(health['needs_attention'])
        self.assertEqual(len(self.requests), 2, 'neither unknown nor permanent rejection is retried')
        self.assertEqual(self.rows(), {'uncertain': ('unknown', 1, 0)})
        self.assertFalse(restarted.once())
        self.assertEqual(restarted.status()['health'], health)
    def test_safe_status_has_zero_counts_oldest_age_poll_and_pause(self):
        from unittest.mock import patch
        self.queue.initialize()
        self.fixture.insert(self.fixture.event('held', created_at='2026-11-27T00:00:00+00:00',
                                               quote_time='2026-11-26T23:59:55+00:00',
                                               anchor_time='2026-11-26T23:00:00+00:00',
                                               expires_at='2026-11-27T00:15:00+00:00'))
        from datetime import datetime, timezone
        now = datetime(2026, 11, 27, 0, 2, tzinfo=timezone.utc)
        class Clock(datetime):
            @classmethod
            def now(cls, tz=None):
                return now.astimezone(tz)
        with test_db(self.state) as db:
            db.execute("UPDATE meta SET value=? WHERE key='telegram.blocked_until'", (str(now.timestamp() + 100),))
        with patch('weixin_alerts.datetime', Clock), patch('telegram_alerts.time', return_value=now.timestamp()):
            self.queue.once()
            status = self.queue.status()
        self.assertEqual(status['counts'].get('retryable'), 0)
        self.assertEqual(status['counts']['pending'], 1)
        self.assertEqual(status.get('oldest_pending_age_seconds'), 120)
        self.assertEqual(status.get('last_poll'), now.timestamp())
        self.assertEqual(status.get('target_paused_until'), now.timestamp() + 100)
        self.assertTrue(status['target_paused'])
        self.assertEqual(status['expired_count'], 0)
        import json
        summary = json.dumps(status)
        for private in ('700001', 'held', 'BTCUSDT', 'bot-token', str(self.fixture.source)):
            self.assertNotIn(private, summary)
        self.assertEqual(self.requests, [])
    def test_sends_are_spaced_with_bounded_wait_and_final_ttl_check(self):
        from unittest.mock import patch
        from time import monotonic
        self.queue.initialize()
        for name in ('first-paced', 'second-paced'):
            self.fixture.insert(self.fixture.event(name))
        arrivals = []
        original = self.bot.delivery
        def observe(*args, **kwargs):
            arrivals.append(monotonic())
            return original(*args, **kwargs)
        with patch('telegram_alerts.SEND_INTERVAL', 0.07, create=True), patch.object(self.bot, 'delivery', side_effect=observe):
            self.queue.once()
        self.assertEqual(len(arrivals), 2)
        self.assertGreaterEqual(arrivals[1] - arrivals[0], 0.06)
        self.assertEqual(len(self.requests), 2)
    def test_legacy_rate_limit_metadata_is_preserved_on_upgrade(self):
        from telegram_alerts import TelegramQueue
        self.queue.initialize()
        with test_db(self.state) as db:
            db.execute("DELETE FROM meta WHERE key='telegram.blocked_until'")
            db.execute("INSERT INTO outbox(event_id,source_rowid,status,reason,next_attempt,attempts) "
                       "VALUES('legacy-rate',1,'retryable','rate_limited',?,1)", (time() + 200,))
            db.execute("INSERT INTO meta VALUES('custom.legacy','keep')")
        self.fixture.insert(self.fixture.event('fresh-after-upgrade'))
        reopened = TelegramQueue(str(self.fixture.source), str(self.state), self.bot)
        reopened.once()
        self.assertEqual(self.requests, [], 'legacy retry_after still pauses the whole target')
        self.assertTrue(reopened.status()['target_paused'])
        with test_db(self.state) as db:
            self.assertEqual(db.execute("SELECT value FROM meta WHERE key='custom.legacy'").fetchone()[0], 'keep')
    def test_429_stops_batch_even_if_pause_expires_during_state_commit(self):
        from unittest.mock import patch
        self.queue.initialize()
        for name in ('first-clock-jump', 'must-wait-next-poll'):
            self.fixture.insert(self.fixture.event(name))
        self.reply = (429, {'ok': False, 'error_code': 429, 'parameters': {'retry_after': 15}})
        now = time()
        original = self.queue._record_delivery
        def record(*args):
            nonlocal now
            result = original(*args)
            now += 30
            return result
        with patch('telegram_alerts.time', side_effect=lambda: now), patch.object(self.queue, '_record_delivery', side_effect=record):
            self.queue.once()
        self.assertEqual(len(self.requests), 1)
        self.assertEqual(self.rows()['must-wait-next-poll'], ('pending', 0, 0))

    def test_retry_after_boundaries_are_not_clamped_and_nonintegers_fall_back(self):
        for retry in (86401, 172801, True, -1, 0, '37', None):
            with self.subTest(retry=retry):
                self.reply = (429, {'ok': False, 'error_code': 429, 'parameters': {'retry_after': retry}})
                result = self.bot.delivery('isolated-loopback')
                expected = retry if type(retry) is int and retry > 0 else None
                self.assertEqual(result, ('retryable', 'rate_limited', expected))

    def test_pause_exact_deadline_and_ttl_during_pause_do_not_replay(self):
        from unittest.mock import patch
        self.queue.initialize()
        self.fixture.insert(self.fixture.event('due'))
        self.reply = (429, {'ok': False, 'error_code': 429, 'parameters': {'retry_after': 37}})
        with patch('telegram_alerts.time', return_value=float(int(time()))):
            self.queue.once()
        with test_db(self.state) as db:
            deadline = float(db.execute("SELECT value FROM meta WHERE key='telegram.blocked_until'").fetchone()[0])
        from datetime import datetime, timezone
        class Clock(datetime):
            @classmethod
            def now(cls, tz=None):
                return datetime.fromtimestamp(deadline, timezone.utc).astimezone(tz)
        self.fixture.insert(self.fixture.event('expired-while-paused'))
        self.queue.once()
        with test_db(self.state) as db:
            db.execute("UPDATE outbox SET expires=0 WHERE event_id='expired-while-paused'")
        with patch('telegram_alerts.time', return_value=deadline - 0.001):
            self.queue.once()
        self.assertEqual(len(self.requests), 1)
        self.assertEqual(self.rows()['expired-while-paused'], ('expired', 0, 0))
        self.reply = (200, {'ok': True, 'result': {'message_id': 84, 'chat': {'id': self.bot.chat, 'type': 'private'}}})
        with patch('telegram_alerts.time', return_value=deadline), patch('weixin_alerts.datetime', Clock):
            self.queue.once()
        self.assertEqual(self.rows()['due'], ('accepted', 2, 0))
        self.assertEqual(len(self.requests), 2)

    def test_unknown_legacy_age_is_not_invented_and_source_is_not_required_for_status(self):
        from telegram_alerts import TelegramQueue
        self.queue.initialize()
        with test_db(self.state) as db:
            db.execute("INSERT INTO outbox(event_id,source_rowid,status,expires) VALUES('legacy',1,'pending',?)", (time()+300,))
            db.execute('ALTER TABLE outbox DROP COLUMN created_at')
        reopened = TelegramQueue(str(self.fixture.source), str(self.state), self.bot)
        self.fixture.source.unlink()
        status = reopened.status()
        self.assertEqual(status['counts']['pending'], 1)
        self.assertIsNone(status['oldest_pending_age_seconds'])
        self.assertEqual(status['pending_age_unavailable_count'], 1)
        self.assertIsNone(status['last_poll'])
        self.assertEqual(self.requests, [])

    def test_429_state_result_and_target_pause_commit_atomically(self):
        import sqlite3
        self.queue.initialize()
        self.fixture.insert(self.fixture.event('commit-fault'))
        self.reply = (429, {'ok': False, 'error_code': 429, 'parameters': {'retry_after': 99}})
        with test_db(self.state) as db:
            db.execute("CREATE TRIGGER reject_result BEFORE UPDATE ON outbox WHEN NEW.status='retryable' "
                       "BEGIN SELECT RAISE(ABORT,'isolated failure'); END")
        with self.assertRaises(sqlite3.Error):
            self.queue.once()
        self.assertEqual(self.rows()['commit-fault'][:2], ('sending', 1))
        self.assertFalse(self.queue.status()['target_paused'])
        with test_db(self.state) as db:
            db.execute('DROP TRIGGER reject_result')
        self.assertTrue(self.queue.once())
        self.assertEqual(self.rows()['commit-fault'][:2], ('unknown', 1))
        self.assertEqual(len(self.requests), 1)

    def test_pacing_elapsed_ttl_still_blocks_post(self):
        from datetime import datetime, timezone, timedelta
        from unittest.mock import patch
        self.queue.initialize()
        event = self.fixture.event('ttl-during-pacing')
        now = datetime.fromisoformat(event['created_at'])
        expiration = now + timedelta(seconds=1)
        self.fixture.insert(dict(event, expires_at=expiration.isoformat()))
        class Clock(datetime):
            @classmethod
            def now(cls, tz=None):
                return now.astimezone(tz)
        def advance(_):
            nonlocal now
            now = expiration
        with test_db(self.state) as db:
            db.execute("INSERT INTO meta VALUES('telegram.next_send_at',?)", (str(now.timestamp()+0.5),))
        with patch('telegram_alerts.time', side_effect=lambda: now.timestamp()), patch('telegram_alerts.sleep', side_effect=advance), patch('weixin_alerts.datetime', Clock):
            self.assertFalse(self.queue.once())
        self.assertEqual(self.rows()['ttl-during-pacing'], ('expired', 1, 0))
        self.assertEqual(self.requests, [])

    def test_archive_counters_rollback_with_failed_detail_delete(self):
        import sqlite3
        self.queue.initialize()
        with test_db(self.state) as db:
            db.execute("INSERT INTO outbox(event_id,source_rowid,status,terminal_at) VALUES('retired',0,'failed',?)", (time()-31*86400,))
            db.execute("CREATE TRIGGER reject_delete BEFORE DELETE ON outbox BEGIN SELECT RAISE(ABORT,'isolated'); END")
        with self.assertRaises(sqlite3.Error):
            self.queue.once()
        self.assertEqual(self.queue.status()['health']['unresolved_counts']['failed'], 1)
        with test_db(self.state) as db:
            self.assertIsNone(db.execute("SELECT value FROM meta WHERE key='health.archived_failed'").fetchone())
            db.execute('DROP TRIGGER reject_delete')
        self.queue.once()
        self.queue.once()
        self.assertEqual(self.queue.status()['counts']['failed'], 0)
        self.assertEqual(self.queue.status()['health']['unresolved_counts']['failed'], 1)

    def test_target_pause_does_not_affect_other_bound_state_or_weixin(self):
        from telegram_alerts import TelegramQueue
        self.queue.initialize()
        self.fixture.app.initialize()
        other = TelegramQueue(str(self.fixture.source), str(self.state.parent / 'separate.db'), self.bot)
        other.initialize()
        self.fixture.insert(self.fixture.event('independent'))
        with test_db(self.state) as db:
            db.execute("UPDATE meta SET value=? WHERE key='telegram.blocked_until'", (str(time()+100),))
        self.queue.once()
        self.assertEqual(self.requests, [])
        self.assertFalse(other.once())
        self.assertEqual(len(self.requests), 1)
        # Even accidentally present Telegram metadata is inert in retired Weixin class.
        with test_db(self.fixture.state) as db:
            db.execute("INSERT INTO meta VALUES('telegram.blocked_until',?)", (str(time()+100),))
        self.fixture.app.once()
        self.assertEqual(len(self.fixture.sent()), 1)
        self.assertFalse(self.fixture.app.status()['target_paused'])

    def test_real_concurrent_telegram_pollers_do_not_send_during_durable_pause(self):
        import subprocess
        from pathlib import Path
        self.queue.initialize()
        for name in ('concurrent-first', 'concurrent-next'):
            self.fixture.insert(self.fixture.event(name))
        self.reply = (429, {'ok': False, 'error_code': 429, 'parameters': {'retry_after': 60}})
        # Each subprocess loads this release script and uses only the fixture receiver.
        scripts = str(Path(__file__).resolve().parents[1] / 'scripts')
        conn = self.bot.connect()
        host, port = conn.host, conn.port
        conn.close()
        code = (f'import sys,http.client; sys.path.insert(0,{scripts!r}); '
                'from telegram_alerts import TelegramBot,TelegramQueue; '
                f'b=TelegramBot({self.bot._token!r},{self.bot.chat!r},connect=lambda: http.client.HTTPConnection({host!r},{port!r},timeout=2)); '
                f'TelegramQueue({str(self.fixture.source)!r},{str(self.state)!r},b).once()')
        import sys
        workers = [subprocess.Popen([sys.executable, '-c', code], stdout=subprocess.PIPE, stderr=subprocess.PIPE) for _ in range(2)]
        results = [p.communicate(timeout=10) for p in workers]
        self.assertEqual([p.returncode for p in workers], [0, 0], results)
        self.assertEqual(len(self.requests), 1)
        self.assertEqual(self.rows()['concurrent-next'], ('pending', 0, 0))
        self.assertTrue(self.queue.status()['target_paused'])



