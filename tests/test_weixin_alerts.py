"""Real SQLite / subprocess tests; fake Hermes emits controlled acknowledgements only."""
import importlib.util
import json
import os
from pathlib import Path
import sqlite3
import stat
import sys
import tempfile
import unittest
from contextlib import contextmanager
from datetime import datetime, timezone, timedelta


@contextmanager
def test_db(path):
    db = sqlite3.connect(path)
    try:
        with db:
            yield db
    finally:
        db.close()

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / 'scripts/weixin_alerts.py'


class SidecarTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.source = self.root / 'source.db'
        self.state = self.root / 'private' / 'state.db'
        self.target = 'weixin:test-user@im.wechat'
        self.cli = self.root / 'hermes'
        self.log = self.root / 'sends.jsonl'
        self.cli.write_text('#!/usr/bin/env python3\nimport sys,json\nfrom pathlib import Path\np=Path(' + repr(str(self.log)) + ')\nwith p.open("a") as f: f.write(json.dumps({"args":sys.argv[1:],"body":sys.stdin.read()},ensure_ascii=False)+"\\n")\nprint(json.dumps({"success":True,"platform":"weixin","chat_id":"test-user@im.wechat","message_id":"ack-test"}))\n')
        self.cli.chmod(0o700)
        with test_db(self.source) as db:
            db.execute('CREATE TABLE events(id TEXT PRIMARY KEY,payload TEXT NOT NULL,created INTEGER NOT NULL,dry_run INTEGER NOT NULL)')
        spec = importlib.util.spec_from_file_location('weixin_alerts', SCRIPT)
        self.assertTrue(SCRIPT.exists(), 'sidecar implementation is missing')
        assert spec is not None and spec.loader is not None
        self.mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.mod)
        self.app = self.mod.Sidecar(str(self.source), str(self.state), self.target, str(self.cli), timeout=0.5)

    def event(self, eid='evt-1', **updates):
        now = datetime.now(timezone.utc)
        payload = dict(event_id=eid,rule_id='rule-1',market='binance',symbol='BTCUSDT',feed='spot',direction='up',window='1h0m0s',threshold_percent=1.5,change_percent=1.678901234,price=0.000012345678,anchor_price=0.00001214,anchor_time=(now-timedelta(hours=1)).isoformat(),quote_time=(now-timedelta(seconds=5)).isoformat(),created_at=now.isoformat(),expires_at=(now+timedelta(minutes=20)).isoformat())
        payload.update(updates)
        return payload

    def insert(self, payload, dry_run=0, eid=None):
        with test_db(self.source) as db:
            db.execute('INSERT INTO events VALUES(?,?,?,?)', (eid or payload['event_id'], json.dumps(payload), 0, dry_run))

    def records(self):
        with test_db(self.state) as db:
            db.row_factory = sqlite3.Row
            return [dict(x) for x in db.execute('SELECT * FROM outbox ORDER BY source_rowid')]

    def sent(self):
        return [json.loads(x) for x in self.log.read_text().splitlines()] if self.log.exists() else []

    def test_new_live_event_delivers_chinese_details_without_webhook_data(self):
        self.app.initialize()
        e = self.event(webhook_id='secret-route', message='https://secret.invalid/token')
        self.insert(e)
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'accepted')
        sent = self.sent()
        self.assertEqual(len(sent), 1)
        self.assertEqual(sent[0]['args'], ['send', '--json', '--to', self.target, '--file', '-'])
        text = sent[0]['body']
        for part in ['行情警报', '币安现货', 'BTCUSDT', '滚动窗口', '1小时', '上涨', '1.678901234%', '>=1.5%', '当前价', '0.000012345678', 'USDT', '参考价', 'UTC+8', 'evt-1']:
            self.assertIn(part, text)
        expected = datetime.fromisoformat(e['created_at']).astimezone(timezone(timedelta(hours=8))).strftime('%Y-%m-%d %H:%M:%S')
        self.assertIn('触发时间：' + expected, text)
        self.assertNotIn('secret', text)
        self.app.once()
        self.assertEqual(len(self.sent()), 1)

    def test_binance_futures_event_delivers_contract_label(self):
        self.app.initialize()
        e = self.event('evt-fut-1', market='binance_futures', symbol='DOGEUSDT', feed='futures', window='5m0s', threshold_percent=10.0, change_percent=12.5, price=0.155, anchor_price=0.137)
        self.insert(e)
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'accepted')
        sent = self.sent()
        self.assertEqual(len(sent), 1)
        text = sent[0]['body']
        for part in ['行情警报', '币安合约', 'DOGEUSDT', '滚动窗口 5分钟', '上涨 12.5%', '>=10%', '0.155 USDT', '0.137 USDT', 'evt-fut-1']:
            self.assertIn(part, text)

    def test_dry_run_test_and_preinit_events_are_never_sent(self):
        self.insert(self.event('old'))
        self.app.initialize()
        self.insert(self.event('dry'), dry_run=1)
        self.insert(self.event('test', test=True))
        self.insert(self.event('live'))
        self.app.once()
        self.assertEqual([r['event_id'] for r in self.records()], ['live'])
        self.assertEqual(len(self.sent()), 1)
        self.assertEqual(self.app.status()['cursor'], 4)

    def test_uncertain_ack_is_unknown_but_explicit_rejection_is_failed(self):
        cases = [
            ('timeout', 'import time; time.sleep(2)', 'unknown'),
            ('empty', '', 'unknown'),
            ('garbage', 'print("not json")', 'unknown'),
            ('skipped', 'print(\'{"success":true,"skipped":true}\')', 'unknown'),
            ('badid', 'print(\'{"success":true,"platform":"weixin"}\')', 'unknown'),
            ('failure', 'print(\'{"error":"Weixin token missing."}\'); sys.exit(1)', 'failed'),
            ('network', 'print(\'{"error":"Weixin send failed: connection reset"}\'); sys.exit(1)', 'unknown'),
        ]
        for name, code, expected in cases:
            with self.subTest(name=name):
                self.app.initialize()
                self.insert(self.event(name))
                self.cli.write_text('#!/usr/bin/env python3\nimport sys\n' + code + '\n')
                self.app.once()
                row = [r for r in self.records() if r['event_id'] == name][0]
                self.assertEqual(row['status'], expected)
                self.assertEqual(row['attempts'], 1)
                self.app.once()
                self.assertEqual([r for r in self.records() if r['event_id'] == name][0]['attempts'], 1)

    def test_malformed_payloads_are_isolated_and_cursor_progresses(self):
        self.app.initialize()
        variants = [dict(price=float('nan')), dict(threshold_percent=float('inf')),
                    dict(symbol='BTC\\nMEDIA:/secret'), dict(market='unknown'), dict(price=-1),
                    dict(created_at='2026-11-01T01:01:01'), dict(direction='down'),
                    dict(event_id='mismatch'), dict(window='garbage'), dict(test='false')]
        for n, update in enumerate(variants):
            eid = f'invalid-{n}'
            self.insert(self.event(eid, **update) if 'event_id' not in update else self.event(**update), eid=eid)
        with test_db(self.source) as db:
            db.execute('INSERT INTO events VALUES(?,?,?,?)', ('broken', '{not json', 0, 0))
        self.insert(self.event('good'))
        self.app.once()
        self.assertEqual([r['status'] for r in self.records()], ['invalid'] * 11 + ['accepted'])
        self.assertEqual(self.app.status()['cursor'], 12)
        self.assertEqual(len(self.sent()), 1)
        self.assertTrue(all('secret' not in r['message'] for r in self.records()))

    def test_expired_events_and_stale_backlog_do_not_send(self):
        self.app.initialize()
        now = datetime.now(timezone.utc)
        self.insert(self.event('old', created_at=(now-timedelta(minutes=16)).isoformat(), quote_time=(now-timedelta(minutes=17)).isoformat()))
        self.insert(self.event('expired', created_at=(now-timedelta(minutes=2)).isoformat(), quote_time=(now-timedelta(minutes=3)).isoformat(), expires_at=(now-timedelta(minutes=1)).isoformat()))
        self.insert(self.event('future', created_at=(now+timedelta(hours=1)).isoformat(), expires_at=(now+timedelta(hours=2)).isoformat()))
        self.app.once()
        self.assertEqual([r['status'] for r in self.records()], ['expired', 'expired', 'invalid'])
        self.assertEqual(self.sent(), [])

    def test_restart_concurrent_ticks_and_crashed_sending_never_duplicate(self):
        import subprocess
        self.app.initialize()
        self.insert(self.event())
        code = ('import runpy; m=runpy.run_path(' + repr(str(SCRIPT)) + '); '
                'm["Sidecar"](' + ','.join(repr(str(x)) for x in (self.source, self.state, self.target, self.cli)) + ',timeout=2).once()')
        original = self.cli.read_text()
        self.cli.write_text(original.replace('import sys,json', 'import sys,json,time; time.sleep(0.2)'))
        workers = [subprocess.Popen([sys.executable, '-c', code], stdout=subprocess.PIPE, stderr=subprocess.PIPE) for _ in range(2)]
        results = [p.communicate(timeout=5) for p in workers]
        self.assertEqual([p.returncode for p in workers], [0, 0], results)
        self.assertEqual(len(self.sent()), 1)
        self.mod.Sidecar(str(self.source), str(self.state), self.target, str(self.cli)).once()
        self.assertEqual(len(self.sent()), 1)
        self.insert(self.event('crash'))
        self.cli.write_text('#!/usr/bin/env python3\nimport os,signal,sqlite3\ndb=sqlite3.connect(' + repr(str(self.state)) + ')\nassert db.execute("SELECT status FROM outbox WHERE event_id=\\\'crash\\\'").fetchone()[0]=="sending"\nos.kill(os.getppid(),signal.SIGKILL)\n')
        crashed = subprocess.run([sys.executable, '-c', code], capture_output=True, timeout=5)
        self.assertEqual(crashed.returncode, -9)
        self.cli.write_text(original)
        self.app.once()
        self.assertEqual(self.records()[-1]['status'], 'unknown')
        self.assertEqual(len(self.sent()), 1)

    def test_state_permissions_readonly_source_and_webhook_independence(self):
        with test_db(self.source) as db:
            db.execute('CREATE TABLE outbox(id TEXT PRIMARY KEY,status TEXT)')
            db.execute("INSERT INTO outbox VALUES('existing','pending')")
        self.app.initialize()
        self.insert(self.event())
        before = self.source.read_bytes()
        self.source.chmod(0o400)
        with self.app.source_connect() as db:
            with self.assertRaises(sqlite3.OperationalError):
                db.execute("DELETE FROM events")
        self.app.once()
        self.assertEqual(self.source.read_bytes(), before)
        self.assertEqual(stat.S_IMODE(self.state.parent.stat().st_mode), 0o700)
        self.assertEqual(stat.S_IMODE(self.state.stat().st_mode), 0o600)
        with test_db(self.source) as db:
            self.assertEqual(db.execute('SELECT * FROM outbox').fetchall(), [('existing', 'pending')])

    def test_cli_explicit_init_silent_tick_status_and_separate_test_message(self):
        import subprocess
        args = [sys.executable, str(SCRIPT), '--source-db', str(self.source), '--state-db', str(self.state), '--target', self.target, '--hermes-bin', str(self.cli)]
        uninit = subprocess.run(args + ['--once'], capture_output=True, text=True)
        self.assertNotEqual(uninit.returncode, 0)
        self.insert(self.event('old'))
        init = subprocess.run(args + ['--init'], capture_output=True, text=True)
        self.assertEqual(init.returncode, 0, init.stderr)
        self.assertEqual(json.loads(init.stdout)['cursor'], 1)
        quiet = subprocess.run(args + ['--once'], capture_output=True, text=True)
        self.assertEqual((quiet.returncode, quiet.stdout, quiet.stderr), (0, '', ''))
        self.insert(self.event('new'))
        result = subprocess.run(args + ['--once'], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        status = subprocess.run(args + ['--status'], capture_output=True, text=True)
        self.assertEqual(json.loads(status.stdout)['counts']['accepted'], 1)
        test = subprocess.run(args + ['--test-message'], capture_output=True, text=True)
        self.assertEqual(test.returncode, 0, test.stderr)
        self.assertEqual(json.loads(test.stdout)['status'], 'accepted')
        self.assertIn('【行情通知联调测试】', self.sent()[-1]['body'])
        self.assertIn('不是市场触发', self.sent()[-1]['body'])
        with test_db(self.source) as db:
            self.assertEqual(db.execute('SELECT count(*) FROM events').fetchone()[0], 2)
        self.assertEqual(len(self.records()), 1)

    def test_unsafe_paths_and_nonexact_targets_fail_before_any_write(self):
        for source, state, target, binary in [
            ('relative.db', str(self.state), self.target, str(self.cli)),
            (str(self.source), 'relative.db', self.target, str(self.cli)),
            (str(self.source), str(self.state), self.target, 'hermes'),
            (str(self.source), str(self.source), self.target, str(self.cli)),
            (str(self.source), str(self.state), 'weixin', str(self.cli)),
            (str(self.source), str(self.state), ' ' + self.target, str(self.cli)),
        ]:
            before = self.source.read_bytes()
            with self.subTest(source=source, target=target, state=state):
                with self.assertRaises(ValueError):
                    self.mod.Sidecar(source, state, target, binary)
                self.assertEqual(self.source.read_bytes(), before)

    def test_stock_midpoint_and_window_components_are_not_truncated(self):
        self.app.initialize()
        self.insert(self.event('stock', market='alpaca', symbol='AAPL', feed='binance-stock-midpoint', direction='down', change_percent=-2.125, window='10m0s', price=190.125, anchor_price=194.25))
        self.app.once()
        text = self.sent()[0]['body']
        for token in ['美股 AAPL', '10分钟', '下跌 2.125%', '190.125 USD', 'midpoint 中间价']:
            self.assertIn(token, text)

    def test_consumption_is_bounded_and_enqueue_cursor_commit_is_atomic(self):
        self.app.initialize()
        for n in range(105):
            self.insert(self.event(f'evt-{n}'))
        with test_db(self.state) as db:
            db.execute("CREATE TRIGGER fail_cursor BEFORE UPDATE ON meta BEGIN SELECT RAISE(ABORT,'fault'); END")
        with self.assertRaises(sqlite3.Error):
            self.app.once()
        self.assertEqual(self.app.status()['cursor'], 0)
        self.assertEqual(self.records(), [])
        with test_db(self.state) as db:
            db.execute('DROP TRIGGER fail_cursor')
        self.app.once()
        self.assertEqual(self.app.status()['cursor'], 100)
        self.assertEqual(len(self.records()), 100)
        self.assertEqual(len(self.sent()), 10)
        self.app.initialize()
        self.assertEqual(self.app.status()['cursor'], 100)
        self.app.once()
        self.assertEqual(self.app.status()['cursor'], 105)
        self.assertEqual(len(self.sent()), 20)
        with test_db(self.state) as db:
            db.execute("UPDATE meta SET value='0' WHERE key='cursor'")
        self.app.once()
        self.assertEqual(len(self.records()), 105)
        self.assertEqual(len({r['event_id'] for r in self.records()}), 105)
        self.assertEqual(len(self.sent()), 30)

    def test_payload_cannot_request_hermes_media_attachment(self):
        self.app.initialize()
        self.insert(self.event('MEDIA:secretfile'))
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'invalid')
        self.assertEqual(self.sent(), [])

    def test_currency_and_stock_feed_labels_match_actual_quote_type(self):
        self.app.initialize()
        self.insert(self.event('usdc', symbol='BTCUSDC'))
        self.insert(self.event('perp', market='alpaca', symbol='AAPL', feed='binance-equity-perp-last'))
        self.app.once()
        self.assertIn('0.000012345678 USDC', self.sent()[0]['body'])
        self.assertNotIn('midpoint', self.sent()[1]['body'])
        self.assertIn('永续合约最新成交价', self.sent()[1]['body'])
        self.assertIn('0.000012345678 USDT', self.sent()[1]['body'])

    def test_state_refuses_switching_source_or_target(self):
        self.app.initialize()
        for source, target in [(self.source, 'weixin:other-user@im.wechat'), (self.root / 'other.db', self.target)]:
            with self.subTest(source=source, target=target):
                with self.assertRaises(ValueError):
                    self.mod.Sidecar(str(source), str(self.state), target, str(self.cli))

    def test_backend_threshold_epsilon_and_small_future_quote_are_preserved(self):
        self.app.initialize()
        now = datetime.now(timezone.utc)
        self.insert(self.event('boundary', threshold_percent=5, change_percent=4.999999999999999,
                               quote_time=(now + timedelta(seconds=2)).isoformat(), created_at=now.isoformat()))
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'accepted')
        self.assertEqual(len(self.sent()), 1)

    def test_new_delivery_failure_is_visible_to_the_service_without_retries(self):
        import subprocess
        self.app.initialize()
        self.insert(self.event('unknown'))
        self.cli.write_text('#!/usr/bin/env python3\nprint("not json")\n')
        args = [sys.executable, str(SCRIPT), '--source-db', str(self.source), '--state-db', str(self.state),
                '--target', self.target, '--hermes-bin', str(self.cli), '--once']
        failed = subprocess.run(args, capture_output=True, text=True)
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn('delivery requires attention', failed.stderr)
        self.assertNotIn('not json', failed.stderr)
        quiet = subprocess.run(args, capture_output=True, text=True)
        self.assertEqual((quiet.returncode, quiet.stdout, quiet.stderr), (0, '', ''))
        self.assertEqual(self.records()[0]['attempts'], 1)

    def test_session_rejection_waits_then_retries_as_delayed_once_after_recovery(self):
        self.app.initialize()
        self.insert(self.event('session-lost'))
        working_cli = self.cli.read_text()
        self.cli.write_text(working_cli[:working_cli.rfind('print(json.dumps')] +
                            'print(json.dumps({"error":"Weixin send failed: iLink sendmessage session not ready: ret=-2 errcode=None errmsg=prepare failed — the user must send the bot a message first (or re-pair)"}))\nsys.exit(1)\n')
        self.assertTrue(self.app.once())
        first = self.records()[0]
        self.assertEqual(first['status'], 'waiting_session')
        self.assertEqual(first['reason'], 'session_not_ready')
        self.assertEqual(first['attempts'], 1)
        self.assertGreater(first['next_attempt'], datetime.now(timezone.utc).timestamp())
        self.app.once()
        self.assertEqual(len(self.sent()), 1, 'no busy retry before backoff')
        with test_db(self.state) as db:
            db.execute("UPDATE outbox SET next_attempt=0 WHERE event_id='session-lost'")
        self.cli.write_text(working_cli)
        restarted = self.mod.Sidecar(str(self.source), str(self.state), self.target, str(self.cli))
        restarted.once()
        self.assertEqual(self.records()[0]['status'], 'accepted')
        self.assertEqual(self.records()[0]['attempts'], 2)
        self.assertIn('延迟补发', self.sent()[-1]['body'])
        restarted.once()
        self.assertEqual(len(self.sent()), 2, 'rejection plus exactly one accepted send')

    def test_waiting_session_survives_expiry_and_backoff_until_recovery(self):
        self.app.initialize()
        working_cli = self.cli.read_text()
        self.cli.write_text(working_cli[:working_cli.rfind('print(json.dumps')] +
                            'print(json.dumps({"error":"iLink sendmessage session not ready: prepare failed"}))\nsys.exit(1)\n')
        for eid in ('due', 'backoff'):
            self.insert(self.event(eid))
        self.app.once()
        self.assertEqual([r['status'] for r in self.records()], ['waiting_session'] * 2)
        with test_db(self.state) as db:
            db.execute("UPDATE outbox SET expires=1,next_attempt=0 WHERE event_id='due'")
            db.execute("UPDATE outbox SET expires=1,next_attempt=? WHERE event_id='backoff'",
                       (datetime.now(timezone.utc).timestamp() + 300,))
        self.cli.write_text(working_cli)
        self.app.once()
        self.assertEqual([r['status'] for r in self.records()], ['accepted', 'waiting_session'])
        self.assertEqual([r['session_deferred'] for r in self.records()], [1, 1])
        self.assertEqual([r['attempts'] for r in self.records()], [2, 1])
        self.assertGreater(self.records()[1]['next_attempt'], datetime.now(timezone.utc).timestamp())
        with test_db(self.state) as db:
            db.execute("UPDATE outbox SET next_attempt=0 WHERE event_id='backoff'")
        restarted = self.mod.Sidecar(str(self.source), str(self.state), self.target, str(self.cli))
        restarted.once()
        self.assertEqual([r['status'] for r in self.records()], ['accepted'] * 2)
        self.assertEqual([r['attempts'] for r in self.records()], [2, 2])
        self.assertEqual(len(self.sent()), 4, 'two rejected attempts and one supplement per event')
        self.assertTrue(all('历史触发记录' in r['body'] for r in self.sent()[2:]))
        restarted.once()
        self.assertEqual(len(self.sent()), 4, 'accepted supplements never repeat')

    def cancel(self, *event_ids):
        # Simulate only the producer's protocol; sidecar never writes this source table.
        with test_db(self.source) as db:
            db.execute('CREATE TABLE IF NOT EXISTS notification_cancellations('
                       'event_id TEXT PRIMARY KEY, reason TEXT NOT NULL)')
            db.executemany('INSERT OR IGNORE INTO notification_cancellations VALUES(?,?)',
                           [(eid, 'extreme_muted') for eid in event_ids])

    def test_extreme_mute_cancels_old_waiting_queue_but_ordinary_continues(self):
        self.app.initialize()
        self.insert(self.event('extreme-old', rule_id='extreme-5m', market='binance_futures'))
        working_cli = self.cli.read_text()
        self.cli.write_text(working_cli[:working_cli.rfind('print(json.dumps')] +
                            'print(json.dumps({"error":"iLink sendmessage session not ready: prepare failed"}))\nsys.exit(1)\n')
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'waiting_session')
        self.cancel('extreme-old')
        self.insert(self.event('ordinary'))
        self.cli.write_text(working_cli)
        self.app.once()
        rows = {r['event_id']: r for r in self.records()}
        self.assertEqual((rows['extreme-old']['status'], rows['extreme-old']['reason']),
                         ('cancelled', 'configuration_changed'))
        self.assertEqual(rows['extreme-old']['attempts'], 1)
        self.assertEqual(rows['ordinary']['status'], 'accepted')
        with test_db(self.state) as db:
            db.execute('UPDATE outbox SET next_attempt=0')
        self.mod.Sidecar(str(self.source), str(self.state), self.target, str(self.cli)).once()
        self.assertEqual(len(self.sent()), 2, 'cancelled terminal never replays on restart')
        with test_db(self.source) as db:
            self.assertEqual(db.execute('SELECT count(*) FROM events').fetchone()[0], 2)
            self.assertEqual(db.execute('SELECT reason FROM notification_cancellations').fetchone()[0],
                             'extreme_muted')

    def test_cancellation_before_consumption_skips_payload_validation(self):
        self.app.initialize()
        self.cancel('revoked-before-consume')
        with test_db(self.source) as db:
            db.execute('INSERT INTO events VALUES(?,?,?,?)',
                       ('revoked-before-consume', '{invalid JSON', 0, 0))
        self.insert(self.event('ordinary-kept'))
        before = self.source.read_bytes()
        self.app.once()
        rows = self.records()
        self.assertEqual((rows[0]['status'], rows[0]['reason'], rows[0]['attempts']),
                         ('cancelled', 'configuration_changed', 0))
        self.assertEqual(rows[1]['status'], 'accepted')
        self.assertEqual(self.app.status()['cursor'], 2)
        self.assertEqual(len(self.sent()), 1)
        self.assertEqual(self.source.read_bytes(), before)

    def test_send_batch_rechecks_rule_cancellation_before_each_attempt(self):
        self.app.initialize()
        self.cancel()  # New source schema available before this tick starts.
        self.insert(self.event('first'))
        self.insert(self.event('rule-revoked'))
        working_cli = self.cli.read_text()
        marker = 'print(json.dumps({"success":True'
        producer = ('import sqlite3\n'
                    'db=sqlite3.connect(' + repr(str(self.source)) + ')\n'
                    'db.execute("INSERT OR IGNORE INTO notification_cancellations VALUES(?,?)",'
                    '("rule-revoked","rule_removed"))\ndb.commit()\ndb.close()\n')
        self.cli.write_text(working_cli.replace(marker, producer + marker))
        self.app.once()
        self.assertEqual([r['status'] for r in self.records()], ['accepted', 'cancelled'])
        self.assertEqual([r['attempts'] for r in self.records()], [1, 0])
        self.assertEqual(len(self.sent()), 1)

    def test_send_batch_rechecks_ttl_after_previous_cli_returns(self):
        self.app.initialize()
        self.insert(self.event('slow-first'))
        self.insert(self.event('expires-during-first', expires_at=(
            datetime.now(timezone.utc) + timedelta(seconds=0.25)).isoformat()))
        original = self.cli.read_text()
        self.cli.write_text(original.replace('import sys,json', 'import sys,json,time; time.sleep(0.35)'))
        self.app.once()
        self.assertEqual([r['status'] for r in self.records()], ['accepted', 'expired'])
        self.assertEqual(len(self.sent()), 1)

    def test_terminal_retention_is_bounded_without_forgetting_cursor_or_unknown(self):
        self.app.initialize()
        self.insert(self.event('delivered'))
        self.insert(self.event('cancelled-event'))
        self.cancel('cancelled-event')
        self.app.once()
        now = datetime.now(timezone.utc).timestamp()
        with test_db(self.state) as db:
            columns = {r[1] for r in db.execute('PRAGMA table_info(outbox)')}
            self.assertIn('terminal_at', columns, 'terminal retention needs a durable completion clock')
            self.assertTrue(all(now - 5 <= r['terminal_at'] <= now for r in self.records()))
            db.execute("UPDATE outbox SET terminal_at=?", (now - 31 * 86400,))
            for n, status in enumerate(('failed', 'invalid', 'expired', 'accepted', 'cancelled',
                                         'unknown', 'sending'), 3):
                db.execute('INSERT INTO outbox(event_id,source_rowid,status,terminal_at) VALUES(?,?,?,?)',
                           (status, n, status, now - 31 * 86400))
            db.execute("UPDATE meta SET value='9' WHERE key='cursor'")
            db.execute("INSERT INTO outbox(event_id,source_rowid,status,terminal_at) "
                       "VALUES('young',1,'accepted',?)", (now - 29 * 86400,))
            db.execute("INSERT INTO outbox(event_id,source_rowid,status,terminal_at) "
                       "VALUES('beyond-cursor',10,'accepted',?)", (now - 31 * 86400,))
        self.app.once()
        rows = {r['event_id']: r for r in self.records()}
        self.assertEqual(set(rows), {'unknown', 'sending', 'young', 'beyond-cursor'})
        self.assertEqual(rows['sending']['status'], 'unknown')
        self.assertEqual(rows['sending']['reason'], 'interrupted_sending')
        self.assertEqual(self.app.status()['cursor'], 9)
        self.mod.Sidecar(str(self.source), str(self.state), self.target, str(self.cli)).once()
        self.assertEqual(len(self.sent()), 1, 'purged terminal source events stay behind durable cursor')

    def test_queue_and_retention_queries_have_covering_leading_indexes(self):
        with test_db(self.state) as db:
            indexed = set()
            for index in db.execute('PRAGMA index_list(outbox)').fetchall():
                indexed.add(tuple(r[2] for r in db.execute('PRAGMA index_info(' + index[1] + ')')))
            self.assertIn(('status', 'source_rowid'), indexed)
            self.assertIn(('status', 'next_attempt', 'source_rowid'), indexed)
            self.assertIn(('status', 'terminal_at', 'source_rowid'), indexed)
            for query in (
                "SELECT event_id FROM outbox WHERE status='pending' ORDER BY source_rowid LIMIT 10",
                "SELECT event_id FROM outbox WHERE status='waiting_session' AND next_attempt<=1",
                "DELETE FROM outbox WHERE status='accepted' AND terminal_at<1 AND source_rowid<=1",
            ):
                plan = ' '.join(r[3] for r in db.execute('EXPLAIN QUERY PLAN ' + query))
                self.assertIn('USING INDEX', plan)
                self.assertNotIn('SCAN outbox', plan)

    def test_invalid_cli_utf8_is_unknown_without_an_exception_or_retry(self):
        self.app.initialize()
        self.insert(self.event('bad-encoding'))
        self.cli.write_text('#!/usr/bin/env python3\nimport sys\nsys.stdout.buffer.write(b"\\xff")\n')
        self.app.once()
        row = self.records()[0]
        self.assertEqual((row['status'], row['reason']), ('unknown', 'invalid_ack'))
        self.assertEqual(row['attempts'], 1)
        self.app.once()
        self.assertEqual(self.records()[0]['attempts'], 1)

    def test_constructor_closes_state_fd_if_permission_setup_fails(self):
        from unittest.mock import patch
        opened = []
        real_open = self.mod.os.open

        def track_open(*args, **kwargs):
            fd = real_open(*args, **kwargs)
            opened.append(fd)
            return fd

        with patch.object(self.mod.os, 'open', side_effect=track_open), \
                patch.object(self.mod.os, 'fchmod', side_effect=PermissionError('permission denied')):
            with self.assertRaises(PermissionError):
                self.mod.Sidecar(str(self.source), str(self.state), self.target, str(self.cli))
        self.assertEqual(len(opened), 1)
        try:
            with self.assertRaises(OSError):
                os.fstat(opened[0])
        finally:
            # Test also cleans the original implementation's demonstrated leaked FD.
            try:
                os.close(opened[0])
            except OSError:
                pass

    def test_deeply_nested_json_is_quarantined_without_poisoning_next_event(self):
        self.app.initialize()
        with test_db(self.source) as db:
            db.execute('INSERT INTO events VALUES(?,?,?,?)',
                       ('nested', '[' * 2000 + '0' + ']' * 2000, 0, 0))
        self.insert(self.event('after-nested'))
        self.app.once()
        self.assertEqual([r['status'] for r in self.records()], ['invalid', 'accepted'])
        self.assertEqual(self.app.status()['cursor'], 2)
        self.assertEqual(len(self.sent()), 1)

    def test_cancellation_schema_failure_is_fail_closed_with_cursor_rollback(self):
        self.app.initialize()
        with test_db(self.source) as db:
            db.execute('CREATE TABLE notification_cancellations(wrong_column TEXT)')
        self.insert(self.event('not-safe-to-send'))
        with self.assertRaises(sqlite3.OperationalError):
            self.app.once()
        self.assertEqual(self.app.status()['cursor'], 0)
        self.assertEqual(self.records(), [])
        self.assertEqual(self.sent(), [])
        with test_db(self.source) as db:
            db.execute('DROP TABLE notification_cancellations')
        self.cancel('not-safe-to-send')
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'cancelled')
        self.assertEqual(self.sent(), [])

    def test_connections_and_lock_close_after_database_errors(self):
        self.app.initialize()
        before = len(list(Path('/proc/self/fd').iterdir()))
        retained = []
        for path in (self.source, self.state):
            for _ in range(10):
                with self.assertRaises(sqlite3.Error):
                    with self.mod.connection(str(path)) as db:
                        retained.append(db)
                        db.execute('SELECT * FROM deliberately_missing_table')
        for db in retained:
            with self.assertRaises(sqlite3.ProgrammingError):
                db.execute('SELECT 1')
        with self.assertRaises(RuntimeError):
            with self.app.locked():
                raise RuntimeError('fixture')
        with self.app.locked():
            pass
        self.assertEqual(len(list(Path('/proc/self/fd').iterdir())), before)

    def test_expiry_is_exactly_minimum_of_event_deadline_and_fifteen_minutes(self):
        self.app.initialize()
        for eid, minutes in (('long', 20), ('short', 2)):
            e = self.event(eid)
            e['expires_at'] = (datetime.fromisoformat(e['created_at']) + timedelta(minutes=minutes)).isoformat()
            self.insert(e)
        self.app.once()
        for row in self.records():
            with test_db(self.source) as db:
                e = json.loads(db.execute('SELECT payload FROM events WHERE id=?',
                                          (row['event_id'],)).fetchone()[0])
            expected = min(datetime.fromisoformat(e['expires_at']).timestamp(),
                           datetime.fromisoformat(e['created_at']).timestamp() + 900)
            self.assertEqual(row['expires'], expected)

    def test_session_prepare_rejection_crossing_deadline_is_retained_for_recovery(self):
        self.app.initialize()
        self.insert(self.event('rejection-crosses-deadline', expires_at=(
            datetime.now(timezone.utc) + timedelta(seconds=0.25)).isoformat()))
        working_cli = self.cli.read_text()
        rejected = working_cli[:working_cli.rfind('print(json.dumps')] + (
            'import time\ntime.sleep(0.35)\n'
            'print(json.dumps({"error":"iLink sendmessage session not ready: prepare failed"}))\n'
            'sys.exit(1)\n')
        self.cli.write_text(rejected)
        self.app.once()
        row = self.records()[0]
        self.assertEqual((row['status'], row['reason'], row['session_deferred']),
                         ('waiting_session', 'session_not_ready', 1))
        self.assertGreater(row['next_attempt'], datetime.now(timezone.utc).timestamp())
        self.assertEqual(row['attempts'], 1)
        with test_db(self.state) as db:
            db.execute('UPDATE outbox SET next_attempt=0')
        self.cli.write_text(working_cli)
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'accepted')
        self.assertEqual(self.records()[0]['attempts'], 2)
        self.assertIn('历史触发记录', self.sent()[-1]['body'])
        self.app.once()
        self.assertEqual(len(self.sent()), 2)

    def test_legacy_source_without_cancellation_table_is_readonly_and_delivers(self):
        self.app.initialize()
        self.insert(self.event('legacy-source'))
        before = self.source.read_bytes()
        with self.app.source_connect() as db:
            self.assertIsNone(db.execute("SELECT 1 FROM sqlite_master "
                                        "WHERE name='notification_cancellations'").fetchone())
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'accepted')
        self.assertEqual(self.source.read_bytes(), before)
        self.mod.Sidecar(str(self.source), str(self.state), self.target, str(self.cli)).once()
        self.assertEqual(len(self.sent()), 1)

    def test_cancellation_added_while_session_attempt_is_inflight_prevents_retries(self):
        self.app.initialize()
        self.cancel()
        self.insert(self.event('inflight-rejected'))
        working_cli = self.cli.read_text()
        rejected = working_cli[:working_cli.rfind('print(json.dumps')] + (
            'import sqlite3\ndb=sqlite3.connect(' + repr(str(self.source)) + ')\n'
            'db.execute("INSERT INTO notification_cancellations VALUES(?,?)",'
            '("inflight-rejected","dry_run"))\ndb.commit()\ndb.close()\n'
            'print(json.dumps({"error":"iLink sendmessage session not ready: prepare failed"}))\n'
            'sys.exit(1)\n')
        self.cli.write_text(rejected)
        self.app.once()
        with test_db(self.state) as db:
            db.execute('UPDATE outbox SET next_attempt=0')
        self.cli.write_text(working_cli)
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'cancelled')
        self.assertEqual(self.records()[0]['attempts'], 1)
        self.assertEqual(len(self.sent()), 1)

    def test_cli_not_started_is_failed_not_unknown(self):
        self.app.initialize()
        self.insert(self.event('no-cli'))
        self.cli.unlink()
        self.app.once()
        row = self.records()[0]
        self.assertEqual((row['status'], row['reason'], row['attempts']),
                         ('failed', 'cli_not_started', 1))
        self.app.once()
        self.assertEqual(self.records()[0]['attempts'], 1)

    def test_contradictory_or_misrouted_session_ack_is_unknown_never_retryable(self):
        self.app.initialize()
        for name, extras in (
            ('claims-success', {'success': True}),
            ('claims-id', {'message_id': 'possibly-sent'}),
            ('other-chat', {'chat_id': 'someone-else@im.wechat'}),
            ('other-platform', {'platform': 'telegram'}),
        ):
            with self.subTest(name=name):
                ack = {'error': 'iLink sendmessage session not ready: prepare failed', **extras}
                self.cli.write_text('#!/usr/bin/env python3\nimport sys,json\nprint(json.dumps(' +
                                    repr(ack) + '))\nsys.exit(1)\n')
                self.insert(self.event(name))
                self.app.once()
                row = self.records()[-1]
                self.assertEqual(row['status'], 'unknown')
                with test_db(self.state) as db:
                    db.execute('UPDATE outbox SET next_attempt=0')
                self.app.once()
                self.assertEqual(self.records()[-1]['attempts'], 1)

    def test_session_retry_becoming_uncertain_is_never_replayed(self):
        self.app.initialize()
        self.insert(self.event('session-then-timeout'))
        self.cli.write_text('#!/usr/bin/env python3\nimport json,sys\nprint(json.dumps({"error":"Weixin send failed: iLink sendmessage session not ready: ret=-2 errcode=None errmsg=prepare failed"}))\nsys.exit(1)\n')
        self.app.once()
        with test_db(self.state) as db:
            db.execute('UPDATE outbox SET next_attempt=0')
        self.cli.write_text('#!/usr/bin/env python3\nimport time\ntime.sleep(2)\n')
        self.app.once()
        self.assertEqual(self.records()[0]['status'], 'unknown')
        self.assertEqual(self.records()[0]['attempts'], 2)
        self.app.once()
        self.assertEqual(self.records()[0]['attempts'], 2)

    def test_existing_state_schema_migrates_without_replaying_old_records(self):
        self.app.initialize()
        self.insert(self.event('already-delivered'))
        self.app.once()
        with test_db(self.state) as db:
            db.execute('DROP INDEX outbox_status_retry')
            db.execute('ALTER TABLE outbox DROP COLUMN next_attempt')
            db.execute('DROP INDEX outbox_status_terminal')
            db.execute('ALTER TABLE outbox DROP COLUMN terminal_at')
        restarted = self.mod.Sidecar(str(self.source), str(self.state), self.target, str(self.cli))
        restarted.once()
        self.assertEqual(restarted.status()['cursor'], 1)
        self.assertEqual(self.records()[0]['status'], 'accepted')
        self.assertEqual(self.records()[0]['next_attempt'], 0)
        self.assertGreater(self.records()[0]['terminal_at'], datetime.now(timezone.utc).timestamp() - 5)
        self.assertEqual(len(self.sent()), 1)

    def test_sender_uses_one_compact_attempt_without_adapter_network_retries(self):
        self.app.initialize()
        self.insert(self.event('compact'))
        original = self.cli.read_text()
        self.cli.write_text(original.replace('import sys,json', 'import sys,json,os').replace(
            '"body":sys.stdin.read()',
            '"body":sys.stdin.read(),"retry_env":os.environ.get("WEIXIN_SEND_CHUNK_RETRIES"),"split_env":os.environ.get("WEIXIN_SPLIT_MULTILINE_MESSAGES")'))
        self.app.once()
        self.assertEqual(self.sent()[0]['retry_env'], '0')
        self.assertEqual(self.sent()[0]['split_env'], 'false')
        self.assertLess(len(self.sent()[0]['body']), 1800)
        self.assertTrue(self.sent()[0]['body'].startswith('```text\n'))
        self.assertTrue(self.sent()[0]['body'].endswith('\n```'))
        status, reason = self.app.send('X' * 1501)
        self.assertEqual((status, reason), ('failed', 'message_too_long'))
        self.assertEqual(len(self.sent()), 1, 'oversized messages never reach a partial-send lane')

    def test_init_snapshots_existing_rows_without_delivery(self):
        self.insert(self.event('old'))
        self.app.initialize()
        self.assertEqual(self.app.status()['cursor'], 1)
        self.assertEqual(self.records(), [])
        self.assertEqual(self.sent(), [])
        self.app.initialize()  # Never reset the cursor on reinitialization.
        self.assertEqual(self.app.status()['cursor'], 1)


if __name__ == '__main__':
    unittest.main()
