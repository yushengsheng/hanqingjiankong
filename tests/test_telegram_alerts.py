"""Exercise Telegram acknowledgments and the real local event queue without sending alerts."""
import http.client
import json
import sys
import threading
import unittest
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch

import test_weixin_alerts as fixtures

test_db = fixtures.test_db

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'scripts'))
TOKEN = '123456789:' + 'a' * 35
CHAT = 700001


class TelegramFixture(unittest.TestCase):
    def setUp(self):
        fixture = fixtures.SidecarTests()
        self.addCleanup(fixture.doCleanups)
        fixture.setUp()
        self.fixture = fixture
        self.requests = []
        self.reply = (200, {'ok': True, 'result': {'message_id': 81, 'chat': {'id': CHAT, 'type': 'private'}}})
        owner = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
                owner.requests.append((self.path, body))
                code, response = owner.reply
                self.send_response(code)
                if code == 302:
                    self.send_header('Location', '/elsewhere')
                self.end_headers()
                self.wfile.write(json.dumps(response).encode())

            def log_message(self, format, *args):
                pass

        server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(thread.join, 2)
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        from telegram_alerts import TelegramBot, TelegramQueue
        self.bot = TelegramBot(TOKEN, CHAT, connect=lambda: http.client.HTTPConnection('127.0.0.1', server.server_port, timeout=2))
        self.state = fixture.root / 'telegram' / 'state.db'
        self.queue = TelegramQueue(str(fixture.source), str(self.state), self.bot)

    def rows(self):
        with test_db(self.state) as d:
            return {r[0]: tuple(r[1:]) for r in d.execute('SELECT event_id,status,attempts,next_attempt FROM outbox')}


class TelegramTests(TelegramFixture):
    def test_live_event_uses_only_paired_chat_without_replay_or_webhook_data(self):
        self.fixture.insert(self.fixture.event('before-pairing'))
        self.queue.initialize()
        self.fixture.insert(self.fixture.event('test', test=True))
        self.fixture.insert(self.fixture.event('dry'), dry_run=1)
        self.fixture.insert(self.fixture.event('trigger', webhook_id='private-webhook'))
        self.queue.once()
        self.queue.once()
        self.assertEqual(self.rows(), {'trigger': ('accepted', 1, 0)})
        self.assertEqual(len(self.requests), 1)
        path, body = self.requests[0]
        self.assertEqual(path, '/bot' + TOKEN + '/sendMessage')
        self.assertEqual(body['chat_id'], CHAT)
        self.assertNotIn('parse_mode', body)
        self.assertIn('BTCUSDT', body['text'])
        self.assertIn('触发时间', body['text'])
        self.assertIn('trigger', body['text'])
        self.assertNotIn('private-webhook', body['text'])


    def test_stock_extreme_routes_once_and_rejects_wrong_route(self):
        self.queue.initialize()
        e = dict(self.fixture.event('stock'), market='binance_stocks', symbol='BRK/B',
                 feed='binance-stock-price', rule_id='extreme-binance_stocks-BRK/B-5m', window='5m0s')
        self.fixture.insert(e)
        self.fixture.insert(dict(e, event_id='wrong-feed', feed='binance-equity-perp-last'))
        self.fixture.insert(dict(e, event_id='wrong-rule', rule_id='unrelated'))
        self.fixture.insert(dict(e, event_id='wrong-route', webhook_id='not-telegram-only'))
        self.queue.once()
        self.queue.once()
        self.assertEqual(len(self.requests), 1)
        self.assertEqual(self.rows()['stock'][:2], ('accepted', 1))
        body = self.requests[0][1]
        self.assertEqual(body['chat_id'], CHAT)
        self.assertIn('币安美股 BRK/B', body['text'])
        self.assertIn(' USD', body['text'])
        self.assertIn('行情时间', body['text'])

    def test_telegram_throttle_retries_once_due_and_within_event_ttl(self):
        self.queue.initialize()
        self.fixture.insert(self.fixture.event('retry'))
        self.reply = (429, {'ok': False, 'error_code': 429, 'parameters': {'retry_after': 37}})
        before = datetime.now(timezone.utc).timestamp()
        self.queue.once()
        status, attempts, due = self.rows()['retry']
        self.assertEqual((status, attempts), ('retryable', 1))
        self.assertGreaterEqual(due, before + 37)
        self.queue.once()
        self.assertEqual(len(self.requests), 1)
        self.reply = (200, {'ok': True, 'result': {'message_id': 82, 'chat': {'id': CHAT, 'type': 'private'}}})
        with test_db(self.state) as d:
            d.execute("UPDATE outbox SET next_attempt=0 WHERE event_id='retry'")
            d.execute("UPDATE meta SET value='0' WHERE key='telegram.blocked_until'")
        self.queue.once()
        self.assertEqual(self.rows()['retry'], ('accepted', 2, 0))

    def test_rejected_request_redirect_or_ambiguous_ack_are_not_replayed(self):
        self.queue.initialize()
        cases = (
            ('redirect', 302, {}, 'unknown'),
            ('provider-crash', 502, {'ok': False}, 'unknown'),
            ('wrong-chat', 200, {'ok': True, 'result': {'chat': {'id': CHAT + 1}, 'message_id': 31}}, 'unknown'),
            ('blocked', 403, {'ok': False, 'error_code': 403}, 'failed'),
        )
        for ident, http, data, expected in cases:
            self.reply = (http, data)
            self.fixture.insert(self.fixture.event(ident))
            self.queue.once()
            self.assertEqual(self.rows()[ident], (expected, 1, 0))
        self.queue.once()
        self.assertEqual(len(self.requests), len(cases))

    def test_certainty_before_transmission_allows_retry(self):
        with patch.object(self.bot, 'connect', side_effect=OSError('no connection')):
            self.assertEqual(self.bot.delivery('fixture'), ('retryable', 'connect_failed', None))

    def run_with_connect_hook(self, event_id, after_connect):
        conn = self.bot.connect()
        connect = conn.connect

        def connect_then_change():
            connect()
            self.assertEqual(self.rows()[event_id][:2], ('sending', 1))
            after_connect()

        with patch.object(self.bot, 'connect', return_value=conn), patch.object(conn, 'connect', side_effect=connect_then_change):
            attention = self.queue.once()
        self.assertIsNone(conn.sock)
        return attention

    def test_cancellation_table_created_during_connect_blocks_post(self):
        event_id = 'cancel-during-connect'
        self.queue.initialize()
        self.fixture.insert(self.fixture.event(event_id))

        self.assertFalse(self.run_with_connect_hook(event_id, lambda: self.fixture.cancel(event_id)))

        self.assertEqual(self.requests, [])
        self.assertEqual(self.rows()[event_id], ('cancelled', 1, 0))

    def test_ttl_elapsed_during_connect_blocks_post(self):
        event_id = 'expired-during-connect'
        self.queue.initialize()
        event = self.fixture.event(event_id)
        now = datetime.fromisoformat(event['created_at'])
        expiration = now + timedelta(seconds=10)
        self.fixture.insert(dict(event, expires_at=expiration.isoformat()))

        class Clock(datetime):
            @classmethod
            def now(cls, tz=None):
                return now.astimezone(tz)

        def expire():
            nonlocal now
            now = expiration

        with patch('weixin_alerts.datetime', Clock):
            self.assertFalse(self.run_with_connect_hook(event_id, expire))

        self.assertEqual(self.requests, [])
        self.assertEqual(self.rows()[event_id], ('expired', 1, 0))

    def test_cancellation_read_error_during_connect_blocks_post_without_retry(self):
        event_id = 'bad-schema-during-connect'
        self.queue.initialize()
        self.fixture.insert(self.fixture.event(event_id))

        def break_cancellation_schema():
            with test_db(self.fixture.source) as d:
                d.execute('CREATE TABLE notification_cancellations(event_id TEXT PRIMARY KEY)')

        attention = self.run_with_connect_hook(event_id, break_cancellation_schema)
        self.assertEqual(self.requests, [])
        self.assertTrue(attention)
        self.assertEqual(self.rows()[event_id], ('failed', 1, 0))
        with test_db(self.state) as d:
            reason = d.execute('SELECT reason FROM outbox WHERE event_id=?', (event_id,)).fetchone()[0]
        self.assertEqual(reason, 'source_check_failed')

        with test_db(self.fixture.source) as d:
            d.execute('ALTER TABLE notification_cancellations ADD COLUMN reason TEXT')
        self.queue.once()
        self.assertEqual(self.requests, [])
        self.assertEqual(self.rows()[event_id], ('failed', 1, 0))

    def test_retry_stops_on_expiry_and_source_cancellation(self):
        self.queue.initialize()
        self.reply = (429, {'ok': False, 'error_code': 429})
        for name in ('expired', 'cancelled'):
            self.fixture.insert(self.fixture.event(name))
        self.queue.once()
        with test_db(self.state) as d:
            d.execute("UPDATE outbox SET expires=0 WHERE event_id='expired'")
        with test_db(self.fixture.source) as d:
            d.execute('CREATE TABLE notification_cancellations(event_id TEXT PRIMARY KEY,reason TEXT)')
            d.execute("INSERT INTO notification_cancellations VALUES('cancelled','policy_change')")
        self.queue.once()
        self.assertEqual(self.rows()['expired'][:2], ('expired', 1))
        self.assertEqual(self.rows()['cancelled'][:2], ('cancelled', 0))
        self.assertEqual(len(self.requests), 1, '429 stopped the batch before this cancellation')
