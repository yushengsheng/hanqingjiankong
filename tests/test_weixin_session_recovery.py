"""Session recovery uses real SQLite, durable restarts and offline Hermes CLI."""
import importlib.util
import json
import sqlite3
import unittest
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone
from pathlib import Path


spec = importlib.util.spec_from_file_location(
    'session_recovery_fixture', Path(__file__).with_name('test_weixin_alerts.py'))
assert spec is not None and spec.loader is not None
fixture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixture)


class SessionRecoveryTests(unittest.TestCase):
    def setUp(self):
        self.case = fixture.SidecarTests()
        self.addCleanup(self.case.doCleanups)
        self.case.setUp()
        self.app = self.case.app
        self.working_cli = self.case.cli.read_text()
        self.app.initialize()

    def reject_session(self):
        self.case.cli.write_text(self.working_cli[:self.working_cli.rfind('print(json.dumps')] +
                                 'print(json.dumps({"error":"iLink sendmessage session not ready: prepare failed"}))\n'
                                 'sys.exit(1)\n')

    def defer(self, *event_ids):
        self.reject_session()
        for event_id in event_ids:
            self.case.insert(self.case.event(event_id))
        self.app.once()
        self.assertEqual([row['status'] for row in self.case.records()],
                         ['waiting_session'] * len(event_ids))

    def due(self, *, expired=True):
        with fixture.test_db(self.case.state) as db:
            db.execute('UPDATE outbox SET next_attempt=0' + (',expires=1' if expired else ''))

    def restart(self):
        return self.case.mod.Sidecar(str(self.case.source), str(self.case.state),
                                    self.case.target, str(self.case.cli))

    def test_only_explicit_prepare_rejection_sets_durable_session_deferred(self):
        self.defer('deferred')
        row = self.case.records()[0]
        self.assertEqual(row.get('session_deferred'), 1,
                         'explicit prepare rejection must durably authorize historical retry')
        self.case.cli.write_text(self.working_cli)
        self.case.insert(self.case.event('fresh'))
        self.app.once()
        self.assertEqual(self.case.records()[1]['session_deferred'], 0)
        self.assertEqual({s: n for s, n in self.restart().status()['counts'].items() if n},
                         {'accepted': 1, 'waiting_session': 1})

    def test_deferred_missing_source_is_cancelled_without_historical_send(self):
        self.defer('retention-deleted')
        self.due()
        with fixture.test_db(self.case.source) as db:
            db.execute('DELETE FROM events')
        self.case.cli.write_text(self.working_cli)
        self.restart().once()
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason'], row['next_attempt']),
                         ('cancelled', 'source_event_missing', 0))
        self.assertEqual(len(self.case.sent()), 1,
                         '90-day source retention must not leave an unverifiable replay')
        self.restart().once()
        self.assertEqual(len(self.case.sent()), 1)

    def test_deferred_revalidates_source_dry_run_before_recovery(self):
        self.defer('now-dry-run')
        self.due()
        with fixture.test_db(self.case.source) as db:
            db.execute('UPDATE events SET dry_run=1')
        self.case.cli.write_text(self.working_cli)
        self.app.once()
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason'], row['next_attempt']),
                         ('cancelled', 'source_event_ineligible', 0))
        self.assertEqual(len(self.case.sent()), 1)

    def test_deferred_revalidates_source_test_flag_before_recovery(self):
        self.defer('now-test')
        self.due()
        with fixture.test_db(self.case.source) as db:
            payload = json.loads(db.execute('SELECT payload FROM events').fetchone()[0])
            payload['test'] = True
            db.execute('UPDATE events SET payload=?', (json.dumps(payload),))
        self.case.cli.write_text(self.working_cli)
        self.app.once()
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason'], row['next_attempt']),
                         ('cancelled', 'source_event_ineligible', 0))
        self.assertEqual(len(self.case.sent()), 1)

    def test_legacy_schema_migrates_only_proven_waiting_not_old_expired_or_unknown(self):
        self.defer('legacy-waiting')
        with fixture.test_db(self.case.state) as db:
            db.execute('ALTER TABLE outbox DROP COLUMN session_deferred')
            db.execute('UPDATE outbox SET expires=1,next_attempt=0')
            for n, status in enumerate(('expired', 'unknown', 'failed', 'sending', 'accepted'), 2):
                db.execute('INSERT INTO outbox(event_id,source_rowid,status,reason,expires,attempts) '
                           'VALUES(?,?,?,?,1,1)', (f'old-{status}', n, status, 'session_not_ready'))
        restarted = self.restart()
        rows = self.case.records()
        self.assertEqual(rows[0].get('session_deferred'), 1,
                         'legacy waiting_session/session_not_ready is deterministic evidence')
        self.assertEqual([r['session_deferred'] for r in rows[1:]], [0] * 5)
        self.case.cli.write_text(self.working_cli)
        restarted.once()
        rows = self.case.records()
        self.assertEqual([r['status'] for r in rows],
                         ['accepted', 'expired', 'unknown', 'failed', 'unknown', 'accepted'])
        self.assertEqual([r['attempts'] for r in rows], [2, 1, 1, 1, 1, 1])
        self.assertEqual(len(self.case.sent()), 2)
        self.restart().once()
        self.assertEqual(len(self.case.sent()), 2)

    def test_cancellation_table_discovered_again_for_not_due_deferred_queue(self):
        self.defer('revoked-between-phases')
        original_source_connect = self.app.source_connect
        opened = 0

        @contextmanager
        def source_connect():
            nonlocal opened
            opened += 1
            if opened == 2:
                self.case.cancel('revoked-between-phases')
            with original_source_connect() as source:
                yield source

        self.app.source_connect = source_connect
        self.app.once()
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason'], row['attempts']),
                         ('cancelled', 'configuration_changed', 1))
        self.assertEqual(len(self.case.sent()), 1, 'cancellation must not wait for next_attempt')

    def test_fresh_pending_is_not_starved_by_due_recovery_backlog(self):
        self.defer(*(f'deferred-{n}' for n in range(10)))
        for n in range(10, 12):
            self.case.insert(self.case.event(f'deferred-{n}'))
        self.app.once()
        self.assertEqual([r['status'] for r in self.case.records()], ['waiting_session'] * 12)
        self.due()
        self.case.insert(self.case.event('fresh-priority'))
        self.case.cli.write_text(self.working_cli)
        self.app.once()
        rows = {r['event_id']: r for r in self.case.records()}
        self.assertEqual(rows['fresh-priority']['status'], 'accepted',
                         'historical backlog must not consume every fresh delivery slot')
        self.assertEqual(sum(r['status'] == 'accepted' for r in rows.values()), 10)
        self.assertEqual(len(self.case.sent()), 22, 'each tick performs at most ten CLI requests')
        self.restart().once()
        self.assertEqual([r['status'] for r in self.case.records()], ['accepted'] * 13)
        self.assertEqual(len(self.case.sent()), 25)

    def test_multiple_waiting_rejections_cross_ttl_with_bounded_backoff_then_recover(self):
        self.defer('repeat-wait')
        for attempt in range(2, 10):
            self.due()
            started = datetime.now(timezone.utc).timestamp()
            self.restart().once()
            finished = datetime.now(timezone.utc).timestamp()
            row = self.case.records()[0]
            self.assertEqual((row['status'], row['session_deferred'], row['attempts']),
                             ('waiting_session', 1, attempt))
            delay = min(300, 15 * (2 ** min(attempt - 1, 5)))
            self.assertGreaterEqual(row['next_attempt'], started + delay)
            self.assertLessEqual(row['next_attempt'], finished + delay)
            self.restart().once()
            self.assertEqual(len(self.case.sent()), attempt, 'no busy retry during backoff')
        self.due()
        self.case.cli.write_text(self.working_cli)
        self.restart().once()
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['attempts']), ('accepted', 10))
        body = self.case.sent()[-1]['body']
        self.assertIn('历史触发记录，非当前行情', body)
        with fixture.test_db(self.case.source) as db:
            original = json.loads(db.execute('SELECT payload FROM events').fetchone()[0])
        trigger = datetime.fromisoformat(original['created_at']).astimezone(
            timezone(timedelta(hours=8))).strftime('%Y-%m-%d %H:%M:%S')
        self.assertIn('触发时间：' + trigger + ' UTC+8', body)
        self.restart().once()
        self.assertEqual(len(self.case.sent()), 10)

    def test_deferred_cancellation_precedes_expiry_missing_source_and_backoff(self):
        self.defer('cancel-before-due')
        with fixture.test_db(self.case.state) as db:
            db.execute('UPDATE outbox SET expires=1,next_attempt=?',
                       (datetime.now(timezone.utc).timestamp() + 300,))
        with fixture.test_db(self.case.source) as db:
            db.execute('DELETE FROM events')
        self.case.cancel('cancel-before-due')
        self.case.cli.write_text(self.working_cli)
        self.restart().once()
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason'], row['attempts'], row['next_attempt']),
                         ('cancelled', 'configuration_changed', 1, 0))
        self.assertEqual(len(self.case.sent()), 1)

    def test_deferred_final_source_check_follows_durable_sending_commit(self):
        self.defer('deleted-during-sending')
        self.due()
        self.case.cli.write_text(self.working_cli)
        original_connect = self.app.connect
        deleted = False

        @contextmanager
        def connect():
            nonlocal deleted
            with original_connect() as db:
                yield db
            # Simulate source retention committed while the state commit blocked.
            with fixture.test_db(self.case.state) as db:
                row = db.execute('SELECT status FROM outbox').fetchone()
            if row and row[0] == 'sending' and not deleted:
                deleted = True
                with fixture.test_db(self.case.source) as db:
                    db.execute('DELETE FROM events')

        self.app.connect = connect
        self.app.once()
        self.assertTrue(deleted, 'fixture must mutate after a committed sending record')
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason']), ('cancelled', 'source_event_missing'))
        self.assertEqual(len(self.case.sent()), 1)

    def test_deferred_unknown_failed_and_crashed_sending_never_retry_after_restart(self):
        self.defer('becomes-unknown', 'becomes-failed', 'crashed-sending')
        self.due()
        with fixture.test_db(self.case.state) as db:
            db.execute("UPDATE outbox SET status='sending' WHERE event_id='crashed-sending'")
        original = self.working_cli[:self.working_cli.rfind('print(json.dumps')]
        # Retain the real child logging, then generate one ambiguous and one
        # deterministic rejection. These are never retryable, even if deferred.
        self.case.cli.write_text(original +
                                 'if len(p.read_text().splitlines()) == 4:\n'
                                 '    print("not json")\n'
                                 'else:\n'
                                 '    print(json.dumps({"error":"Weixin token missing."}))\n'
                                 '    sys.exit(1)\n')
        self.restart().once()
        rows = self.case.records()
        self.assertEqual([r['status'] for r in rows], ['unknown', 'failed', 'unknown'])
        self.assertEqual([r['attempts'] for r in rows], [2, 2, 1])
        self.assertEqual([r['session_deferred'] for r in rows], [1, 1, 1])
        self.case.cli.write_text(self.working_cli)
        self.due()
        self.restart().once()
        self.assertEqual(len(self.case.sent()), 5)
        self.assertEqual([r['attempts'] for r in self.case.records()], [2, 2, 1])

    def test_deferred_invalid_source_payloads_fail_closed(self):
        self.defer('bad-json', 'deep-json', 'test-type', 'different-id')
        self.due()
        with fixture.test_db(self.case.source) as db:
            db.execute('UPDATE events SET payload=? WHERE id=?', ('{broken', 'bad-json'))
            db.execute('UPDATE events SET payload=? WHERE id=?',
                       ('[' * 10000 + '0' + ']' * 10000, 'deep-json'))
            for event_id, updates in (('test-type', {'test': 'false'}),
                                      ('different-id', {'event_id': 'changed'})):
                payload = json.loads(db.execute('SELECT payload FROM events WHERE id=?',
                                                (event_id,)).fetchone()[0])
                payload.update(updates)
                db.execute('UPDATE events SET payload=? WHERE id=?', (json.dumps(payload), event_id))
        self.case.cli.write_text(self.working_cli)
        self.restart().once()
        self.assertEqual([(r['status'], r['reason']) for r in self.case.records()],
                         [('cancelled', 'source_event_ineligible')] * 4)
        self.assertEqual(len(self.case.sent()), 4)

    def test_deferred_bad_cancellation_schema_wins_over_missing_source(self):
        self.defer('bad-cancel-schema')
        self.due()
        with fixture.test_db(self.case.source) as db:
            db.execute('DELETE FROM events')
            db.execute('CREATE TABLE notification_cancellations(wrong_column TEXT)')
        self.case.cli.write_text(self.working_cli)
        with self.assertRaises(sqlite3.OperationalError):
            self.restart().once()
        self.assertEqual(self.case.records()[0]['status'], 'waiting_session')
        self.assertEqual(len(self.case.sent()), 1)

    def test_fresh_unattempted_pending_still_expires_without_deferred_authority(self):
        for n in range(11):
            self.case.insert(self.case.event(f'fresh-{n}'))
        self.app.once()
        self.assertEqual(self.case.records()[-1]['status'], 'pending')
        with fixture.test_db(self.case.state) as db:
            db.execute("UPDATE outbox SET expires=1 WHERE status='pending'")
        self.restart().once()
        row = self.case.records()[-1]
        self.assertEqual((row['status'], row['session_deferred'], row['attempts']), ('expired', 0, 0))
        self.assertEqual(len(self.case.sent()), 10)

    def test_ambiguous_failed_or_misrouted_ack_never_grants_deferred_authority(self):
        for n, (ack, returncode, expected) in enumerate((
            ({'error': 'iLink sendmessage session not ready: prepare failed', 'success': True}, 1, 'unknown'),
            ({'error': 'iLink sendmessage session not ready: prepare failed', 'message_id': 'maybe-sent'}, 1, 'unknown'),
            ({'error': 'iLink sendmessage session not ready: prepare failed', 'chat_id': 'wrong@im.wechat'}, 1, 'unknown'),
            ({'error': 'iLink sendmessage session not ready: prepare failed'}, 0, 'unknown'),
            ({'error': 'iLink sendmessage error: rejected'}, 1, 'failed'),
            ({'error': 'Weixin send failed: connection reset'}, 1, 'unknown'),
        )):
            self.case.cli.write_text('#!/usr/bin/env python3\nimport json,sys\nprint(json.dumps(' +
                                     repr(ack) + '))\nsys.exit(' + str(returncode) + ')\n')
            self.case.insert(self.case.event(f'not-deferred-{n}'))
            self.app.once()
            row = self.case.records()[-1]
            self.assertEqual((row['status'], row['session_deferred']), (expected, 0))
        self.due()
        self.case.cli.write_text(self.working_cli)
        self.restart().once()
        self.assertEqual([r['attempts'] for r in self.case.records()], [1] * 6)
        self.assertEqual(self.case.sent(), [])

    def test_both_full_lanes_share_ten_slots_without_starving_recovery(self):
        self.defer(*(f'waiting-{n}' for n in range(10)))
        self.due()
        for n in range(10):
            self.case.insert(self.case.event(f'fresh-{n}'))
        self.case.cli.write_text(self.working_cli)
        before = self.case.source.read_bytes()
        self.app.once()
        rows = self.case.records()
        self.assertEqual([r['status'] for r in rows[:10]].count('accepted'), 5)
        self.assertEqual([r['status'] for r in rows[10:]].count('accepted'), 5)
        self.assertEqual(len(self.case.sent()), 20)
        self.assertEqual(self.case.source.read_bytes(), before)
        self.restart().once()
        self.assertEqual([r['status'] for r in self.case.records()], ['accepted'] * 20)
        self.assertEqual(len(self.case.sent()), 30)

    def test_real_deferred_subprocess_crash_becomes_unknown_never_replayed(self):
        import subprocess
        import sys
        self.defer('crash-deferred')
        self.due()
        self.case.cli.write_text(
            '#!/usr/bin/env python3\nimport os,signal,sqlite3\n'
            'db=sqlite3.connect(' + repr(str(self.case.state)) + ')\n'
            'row=db.execute("SELECT status,session_deferred,attempts FROM outbox").fetchone()\n'
            'db.close()\nassert row == ("sending",1,2), row\n'
            'os.kill(os.getppid(),signal.SIGKILL)\n')
        code = ('import runpy; m=runpy.run_path(' + repr(str(fixture.SCRIPT)) + '); '
                'm["Sidecar"](' + ','.join(repr(str(x)) for x in
                (self.case.source, self.case.state, self.case.target, self.case.cli)) + ').once()')
        result = subprocess.run([sys.executable, '-W', 'error::ResourceWarning', '-c', code],
                                capture_output=True, timeout=5)
        self.assertEqual(result.returncode, -9, result.stderr)
        self.case.cli.write_text(self.working_cli)
        self.assertTrue(self.restart().once())
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason'], row['attempts'], row['session_deferred']),
                         ('unknown', 'interrupted_sending', 2, 1))
        self.due()
        self.restart().once()
        self.assertEqual(len(self.case.sent()), 1, 'no replay after an ambiguous deferred attempt')

    def test_new_cancellation_table_precedes_fresh_final_ttl_check(self):
        self.case.insert(self.case.event('first-before-cancel'))
        self.case.insert(self.case.event('revoked-and-expired', expires_at=(
            datetime.now(timezone.utc) + timedelta(seconds=0.25)).isoformat()))
        original = self.working_cli[:self.working_cli.rfind('print(json.dumps')]
        self.case.cli.write_text(original +
                                 'import sqlite3,time\n'
                                 'db=sqlite3.connect(' + repr(str(self.case.source)) + ')\n'
                                 'db.execute("CREATE TABLE notification_cancellations(event_id TEXT PRIMARY KEY,reason TEXT NOT NULL)")\n'
                                 'db.execute("INSERT INTO notification_cancellations VALUES(?,?)",'
                                 '("revoked-and-expired","rule_removed"))\n'
                                 'db.commit()\ndb.close()\ntime.sleep(0.35)\n' +
                                 self.working_cli[self.working_cli.rfind('print(json.dumps'):])
        self.app.once()
        row = self.case.records()[1]
        self.assertEqual((row['status'], row['reason'], row['attempts']),
                         ('cancelled', 'configuration_changed', 0))
        self.assertEqual(len(self.case.sent()), 1)

    def test_legacy_deferred_migration_rolls_back_schema_when_backfill_fails(self):
        self.defer('migration-interrupted')
        self.due()
        with fixture.test_db(self.case.state) as db:
            db.execute('ALTER TABLE outbox DROP COLUMN session_deferred')
            db.execute("CREATE TRIGGER block_migration BEFORE UPDATE ON outbox "
                       "BEGIN SELECT RAISE(ABORT,'migration fixture'); END")
        with self.assertRaises(sqlite3.Error):
            self.restart()
        with fixture.test_db(self.case.state) as db:
            db.execute('DROP TRIGGER block_migration')
        restarted = self.restart()
        self.assertEqual(self.case.records()[0].get('session_deferred'), 1,
                         'interrupted migration must not permanently lose retry evidence')
        self.case.cli.write_text(self.working_cli)
        restarted.once()
        self.assertEqual(self.case.records()[0]['status'], 'accepted')
        self.assertEqual(len(self.case.sent()), 2)

    def test_deferred_cancellation_schema_missing_reason_fails_closed(self):
        self.defer('incomplete-cancel-schema')
        self.due()
        with fixture.test_db(self.case.source) as db:
            db.execute('CREATE TABLE notification_cancellations(event_id TEXT PRIMARY KEY)')
        self.case.cli.write_text(self.working_cli)
        with self.assertRaises(sqlite3.OperationalError):
            self.restart().once()
        self.assertEqual(self.case.records()[0]['status'], 'waiting_session')
        self.assertEqual(len(self.case.sent()), 1)


if __name__ == '__main__':
    unittest.main()
