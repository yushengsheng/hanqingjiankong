"""Independent-review regressions: scratch SQLite and send stubs/fake CLI only."""
import importlib.util
import sqlite3
import threading
import time
import unittest
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone
from pathlib import Path


# Compose the existing real-SQLite fixture rather than inheriting its test methods:
# discovery must execute each existing test once, not duplicate the entire suite.
spec = importlib.util.spec_from_file_location(
    'weixin_review_fixture', Path(__file__).with_name('test_weixin_alerts.py'))
assert spec is not None and spec.loader is not None
fixture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixture)


class ReviewRegressions(unittest.TestCase):
    def setUp(self):
        self.case = fixture.SidecarTests()
        self.addCleanup(self.case.doCleanups)
        self.case.setUp()
        self.app = self.case.app

    def _block_sending_write(self, *, revoke=False):
        """Hold a real state-DB writer lock across cancellation/TTL changes."""
        original_connect = self.app.connect
        armed = True
        errors = []
        threads = []

        @contextmanager
        def connect():
            with original_connect() as db:
                class Proxy:
                    def execute(proxy, sql, parameters=()):
                        nonlocal armed
                        if armed and "SET status='sending'" in sql:
                            armed = False
                            ready = threading.Event()

                            def blocker():
                                try:
                                    with fixture.test_db(self.case.state) as writer:
                                        writer.execute('BEGIN IMMEDIATE')
                                        if revoke:
                                            self.case.cancel('delayed-event')
                                        ready.set()
                                        time.sleep(0.7)
                                except BaseException as exc:
                                    errors.append(repr(exc))
                                    ready.set()

                            thread = threading.Thread(target=blocker)
                            threads.append(thread)
                            thread.start()
                            self.assertTrue(ready.wait(2), 'blocker never acquired state lock')
                        return db.execute(sql, parameters)

                    def __getattr__(proxy, name):
                        return getattr(db, name)

                yield Proxy()

        def join_threads():
            for thread in threads:
                thread.join(3)
                self.assertFalse(thread.is_alive(), 'state-lock fixture thread leaked')
            self.assertFalse(armed, 'test must exercise the blocked sending write')

        self.addCleanup(join_threads)
        self.app.connect = connect
        return errors

    def test_expiry_rechecked_after_blocked_sending_commit_before_cli(self):
        self.app.initialize()
        deadline = datetime.now(timezone.utc) + timedelta(seconds=0.4)
        self.case.insert(self.case.event('delayed-event', expires_at=deadline.isoformat()))
        errors = self._block_sending_write()
        attempted = []
        self.app.send = lambda body: (
            attempted.append(datetime.now(timezone.utc).timestamp())
            or ('accepted', 'fake_acceptance'))
        self.app.once()
        self.assertEqual(errors, [])
        self.assertEqual(attempted, [], 'send started after expiry while state write was blocked')
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason'], row['next_attempt']),
                         ('expired', 'ttl_expired', 0))

    def test_cancel_rechecked_after_blocked_sending_commit_before_cli(self):
        self.app.initialize()
        self.case.cancel()
        self.case.insert(self.case.event('delayed-event'))
        errors = self._block_sending_write(revoke=True)
        attempted = []
        self.app.send = lambda body: (
            attempted.append(body) or ('accepted', 'fake_acceptance'))
        self.app.once()
        self.assertEqual(errors, [])
        self.assertEqual(attempted, [], 'cancellation committed before blocked sending write finished')
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason'], row['next_attempt']),
                         ('cancelled', 'configuration_changed', 0))

    def test_in_limit_ten_thousand_level_json_does_not_pin_cursor(self):
        self.app.initialize()
        payload = '[' * 10000 + '0' + ']' * 10000
        self.assertLess(len(payload), 65536)
        with fixture.test_db(self.case.source) as db:
            db.execute('INSERT INTO events VALUES(?,?,?,?)', ('nested-large', payload, 0, 0))
        self.case.insert(self.case.event('after-nested-large'))
        self.app.once()
        self.assertEqual([r['status'] for r in self.case.records()], ['invalid', 'accepted'])
        self.assertEqual(self.app.status()['cursor'], 2)
        self.assertEqual(len(self.case.sent()), 1)

    def test_new_cancellation_table_during_batch_is_seen_before_next_send(self):
        self.app.initialize()
        self.case.insert(self.case.event('first'))
        self.case.insert(self.case.event('second'))
        attempted = []

        def send(body):
            attempted.append(body)
            if len(attempted) == 1:
                self.case.cancel('second')
            return 'accepted', 'fake_acceptance'

        self.app.send = send
        self.app.once()
        rows = {row['event_id']: row for row in self.case.records()}
        self.assertEqual(rows['first']['status'], 'accepted')
        self.assertEqual(rows['second']['status'], 'cancelled',
                         'table existence must not be cached false for the entire tick')
        self.assertEqual(len(attempted), 1)

    def test_deep_json_ack_is_unknown_without_retry(self):
        self.app.initialize()
        self.case.insert(self.case.event('deep-ack'))
        original = self.case.cli.read_text()
        self.case.cli.write_text(original[:original.rfind('print(json.dumps')] +
                                 "print('[' * 10000 + '0' + ']' * 10000)\n")
        self.assertTrue(self.app.once())
        row = self.case.records()[0]
        self.assertEqual((row['status'], row['reason'], row['attempts']),
                         ('unknown', 'invalid_ack', 1))
        self.assertFalse(self.app.once())
        self.assertEqual(self.case.records()[0]['attempts'], 1)
        self.assertEqual(len(self.case.sent()), 1, 'ambiguous ACK must never be retried')

    def test_new_malformed_cancellation_table_fails_closed_mid_batch(self):
        self.app.initialize()
        self.case.insert(self.case.event('first'))
        self.case.insert(self.case.event('second'))
        attempted = []

        def send(body):
            attempted.append(body)
            with fixture.test_db(self.case.source) as db:
                db.execute('CREATE TABLE notification_cancellations(wrong_column TEXT)')
            return 'accepted', 'fake_acceptance'

        self.app.send = send
        with self.assertRaises(sqlite3.OperationalError):
            self.app.once()
        self.assertEqual(len(attempted), 1, 'bad cancellation schema must not fall back to sending')
        self.assertNotEqual(self.case.records()[1]['status'], 'accepted')
        # Existing conservative interrupted-sending recovery must not retry it.
        self.assertTrue(self.app.once())
        self.assertEqual(self.case.records()[1]['status'], 'unknown')
        self.assertEqual(len(attempted), 1)

    def test_final_source_check_follows_durable_sending_without_another_state_write(self):
        self.app.initialize()
        self.case.insert(self.case.event('final-check-order'))
        original_source_connect = self.app.source_connect
        original_connect = self.app.connect
        final_checked = False
        sent = False

        @contextmanager
        def source_connect():
            nonlocal final_checked
            with original_source_connect() as source:
                with fixture.test_db(self.case.state) as db:
                    row = db.execute('SELECT status FROM outbox').fetchone()
                if row and row[0] == 'sending':
                    # This independent connection sees only committed state.
                    with self.assertRaises(sqlite3.OperationalError):
                        source.execute('CREATE TABLE forbidden_write(id INTEGER)')
                    final_checked = True
                yield source

        @contextmanager
        def connect():
            self.assertFalse(final_checked and not sent,
                             'state access after final source check may block before send')
            with original_connect() as db:
                yield db

        def send(body):
            nonlocal sent
            self.assertTrue(final_checked, 'fresh read-only source check must see durable sending')
            sent = True
            return 'accepted', 'fake_acceptance'

        self.app.source_connect = source_connect
        self.app.connect = connect
        self.app.send = send
        before = self.case.source.read_bytes()
        self.app.once()
        self.assertTrue(sent)
        self.assertEqual(self.case.source.read_bytes(), before)
        self.assertEqual(self.case.records()[0]['status'], 'accepted')


if __name__ == '__main__':
    unittest.main()
