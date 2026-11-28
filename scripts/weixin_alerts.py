#!/usr/bin/env python3
"""Independent, read-only market events consumer. No Go/Webhook state is modified."""
import sqlite3
import json
import subprocess
import re
import math
import fcntl
import os
from contextlib import contextmanager
from datetime import datetime, timezone, timedelta
from decimal import Decimal
from pathlib import Path


@contextmanager
def connection(path, **kwargs):
    db = sqlite3.connect(path, **kwargs)
    db.row_factory = sqlite3.Row
    try:
        with db:
            yield db
    finally:
        db.close()


def number(value):
    return format(Decimal(str(value)), 'f').rstrip('0').rstrip('.') if '.' in format(Decimal(str(value)), 'f') else str(value)


def timestamp(value):
    return datetime.fromisoformat(value.replace('Z', '+00:00'))


def format_event(e):
    market = {'binance': '币安现货', 'binance_futures': '币安合约', 'futures': '币安合约',
              'binance_stocks': '币安美股'}.get(e['market'], '美股')
    if e['market'] in ('binance', 'binance_futures', 'futures'):
        currencies = ('FDUSD', 'USDT', 'USDC', 'TUSD', 'BUSD', 'BTC', 'ETH', 'BNB', 'EUR', 'USD', 'TRY', 'BRL', 'AUD', 'GBP', 'JPY', 'DAI')
        currency = next((q for q in currencies if e['symbol'].endswith(q) and len(e['symbol']) > len(q)), 'USDT')
        price_kind = ''
    else:
        currency = 'USDT' if e['feed'] == 'binance-equity-perp-last' else 'USD'
        price_kind = ('（midpoint 中间价）' if 'midpoint' in e['feed'] else
                      '（永续合约最新成交价，非股票现货）' if e['feed'] == 'binance-equity-perp-last' else '（来源价格）')
    window = ''.join(number(Decimal(value)) + {'h': '小时', 'm': '分钟', 's': '秒'}[unit]
                     for value, unit in re.findall(r'(\d+(?:\.\d+)?)([hms])', e['window']) if Decimal(value))
    actual_direction = '上涨' if e['change_percent'] > 0 else '下跌'
    local = timestamp(e['created_at']).astimezone(timezone(timedelta(hours=8))).strftime('%Y-%m-%d %H:%M:%S')
    quote = timestamp(e['quote_time']).astimezone(timezone(timedelta(hours=8))).strftime('%Y-%m-%d %H:%M:%S')
    anchor = timestamp(e['anchor_time']).astimezone(timezone(timedelta(hours=8))).strftime('%Y-%m-%d %H:%M:%S')
    basis = ('交易所滚动24小时统计' if e['market'] in ('binance', 'binance_futures')
             and e['rule_id'] == f"extreme-{e['market']}-{e['symbol']}-24h"
             and not e.get('webhook_id') and e['window'] == '24h0m0s'
             else f'滚动窗口 {window}')
    return (f"行情警报\n监控对象：{market} {e['symbol']}\n"
            f"触发原因：{basis}，实际{actual_direction} {number(abs(e['change_percent']))}%，达到>={number(e['threshold_percent'])}%\n"
            f"触发时间：{local} UTC+8\n当前价{price_kind}：{number(e['price'])} {currency}\n"
            f"参考价{price_kind}：{number(e['anchor_price'])} {currency}\n参考时间：{anchor} UTC+8\n行情时间：{quote} UTC+8\nevent_id：{e['event_id']}")


def validate_event(e, event_id, *, allow_stock_extreme=False):
    if not isinstance(e, dict) or e.get('event_id') != event_id:
        raise ValueError('invalid_event')
    stock = e.get('market') == 'binance_stocks'
    for key in ('event_id', 'feed') if stock else ('event_id', 'rule_id', 'feed'):
        if not isinstance(e.get(key), str) or not re.fullmatch(r'[A-Za-z0-9_.-]{1,160}', e[key]):
            raise ValueError('invalid_identifier')
    if stock:
        windows = {'5m0s': '5m', '1h0m0s': '1h', '4h0m0s': '4h', '24h0m0s': '24h'}
        window, sym = e.get('window'), e.get('symbol')
        if (not allow_stock_extreme or not isinstance(window, str) or window not in windows
                or not isinstance(sym, str) or not re.fullmatch(r'[A-Z0-9][A-Z0-9._/-]{0,23}', sym)
                or e.get('feed') != 'binance-stock-price' or e.get('webhook_id', '') != ''
                or e.get('rule_id') != f'extreme-binance_stocks-{sym}-{windows[window]}'):
            raise ValueError('invalid_stock_extreme')
    elif e.get('market') not in ('binance', 'alpaca', 'binance_futures', 'futures') or not isinstance(e.get('symbol'), str) or not re.fullmatch(r'[A-Z0-9][A-Z0-9._/-]{0,39}', e['symbol']):
        raise ValueError('invalid_market_symbol')
    if 'test' in e and not isinstance(e['test'], bool):
        raise ValueError('invalid_test')
    if not isinstance(e.get('window'), str) or not re.fullmatch(r'(?:(?:\d+(?:\.\d+)?)h)?(?:(?:\d+(?:\.\d+)?)m)?(?:(?:\d+(?:\.\d+)?)s)?', e['window']) or not any(c in '123456789' for c in e['window']):
        raise ValueError('invalid_window')
    for key in ('threshold_percent', 'change_percent', 'price', 'anchor_price'):
        value = e.get(key)
        if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value) or abs(value) > 1e30:
            raise ValueError('invalid_number')
        if key != 'change_percent' and value <= 0:
            raise ValueError('invalid_number')
    if (e.get('direction') not in ('up', 'down') or e['change_percent'] == 0
            or (e['change_percent'] > 0) != (e['direction'] == 'up')
            or abs(e['change_percent']) + 1e-10 < e['threshold_percent']):
        raise ValueError('invalid_trigger')
    for key in ('anchor_time', 'quote_time', 'created_at', 'expires_at'):
        if not isinstance(e.get(key), str) or timestamp(e[key]).tzinfo is None or timestamp(e[key]).year < 2000:
            raise ValueError('invalid_time')
    if timestamp(e['anchor_time']) > timestamp(e['quote_time']) or timestamp(e['quote_time']) > timestamp(e['created_at']) + timedelta(seconds=5) or timestamp(e['expires_at']) <= timestamp(e['created_at']):
        raise ValueError('invalid_time_order')


class AlertQueue:
    allow_stock_extreme = False

    def __init__(self, source_db, state_db, target):
        if not all(Path(p).is_absolute() for p in (source_db, state_db)):
            raise ValueError('absolute_paths_required')
        if Path(source_db).resolve() == Path(state_db).resolve() or (Path(source_db).exists() and Path(state_db).exists() and os.path.samefile(source_db, state_db)):
            raise ValueError('state_must_be_independent')
        self.source = Path(source_db)
        self.state = Path(state_db)
        self.target = target
        self.state.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        self.state.parent.chmod(0o700)
        fd = os.open(self.state, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
        try:
            os.fchmod(fd, 0o600)
        finally:
            os.close(fd)
        with self.connect() as db:
            db.executescript('''
                CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);
                CREATE TABLE IF NOT EXISTS outbox(
                    event_id TEXT PRIMARY KEY, source_rowid INTEGER NOT NULL,
                    status TEXT NOT NULL, message TEXT NOT NULL DEFAULT '',
                    expires REAL NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT '',
                    attempts INTEGER NOT NULL DEFAULT 0);
            ''')
            # ALTER TABLE and evidence backfill must commit atomically. SQLite
            # legacy transaction mode does not implicitly BEGIN for DDL.
            db.execute('BEGIN IMMEDIATE')
            columns = {row[1] for row in db.execute('PRAGMA table_info(outbox)')}
            if 'next_attempt' not in columns:
                db.execute('ALTER TABLE outbox ADD COLUMN next_attempt REAL NOT NULL DEFAULT 0')
            if 'terminal_at' not in columns:
                db.execute('ALTER TABLE outbox ADD COLUMN terminal_at REAL NOT NULL DEFAULT 0')
            if 'created_at' not in columns:
                # Zero means legacy age unavailable, not a fabricated enqueue time.
                db.execute('ALTER TABLE outbox ADD COLUMN created_at REAL NOT NULL DEFAULT 0')
            if 'session_deferred' not in columns:
                db.execute('ALTER TABLE outbox ADD COLUMN session_deferred INTEGER NOT NULL DEFAULT 0')
                # Only legacy deterministic prepare rejections are evidence of
                # a safe retry. Never resurrect expired or ambiguous records.
                db.execute("UPDATE outbox SET session_deferred=1 WHERE status='waiting_session' "
                           "AND reason='session_not_ready' AND attempts>0")
            db.execute('CREATE INDEX IF NOT EXISTS outbox_status_rowid ON outbox(status,source_rowid)')
            db.execute('CREATE INDEX IF NOT EXISTS outbox_status_retry ON outbox(status,next_attempt,source_rowid)')
            db.execute('CREATE INDEX IF NOT EXISTS outbox_status_terminal ON outbox(status,terminal_at,source_rowid)')
            for key, value in (('source', str(self.source.resolve())), ('target', self.target)):
                db.execute('INSERT OR IGNORE INTO meta VALUES(?,?)', (key, value))
                if db.execute('SELECT value FROM meta WHERE key=?', (key,)).fetchone()[0] != value:
                    raise ValueError('state_binding_mismatch')

    def attempt(self, body, attempts):
        raise NotImplementedError

    def _attempt_queued(self, row, body, attempts):
        return self.attempt(body, attempts)

    def _delivery_paused(self, db) -> bool:
        return False

    def _target_paused_until(self, db) -> float:
        return 0

    def _record_delivery(self, db, status, reason, retry_at) -> bool:
        return False

    def connect(self):
        return connection(self.state)

    def source_connect(self):
        return connection(self.source.as_uri() + '?mode=ro', uri=True)

    def initialize(self):
        with self.source_connect() as source, self.connect() as db:
            maximum = source.execute('SELECT COALESCE(MAX(rowid),0) FROM events').fetchone()[0]
            db.execute("INSERT OR IGNORE INTO meta VALUES('cursor',?)", (str(maximum),))

    @contextmanager
    def locked(self):
        fd = os.open(str(self.state) + '.lock', os.O_CREAT | os.O_RDWR, 0o600)
        try:
            fcntl.flock(fd, fcntl.LOCK_EX)
            yield
        finally:
            os.close(fd)

    def once(self):
        with self.locked():
            with self.connect() as db:
                db.execute("INSERT INTO meta VALUES('last_poll',?) ON CONFLICT(key) DO UPDATE "
                           "SET value=excluded.value", (str(datetime.now(timezone.utc).timestamp()),))
                interrupted = db.execute("UPDATE outbox SET status='unknown',reason='interrupted_sending' WHERE status='sending'").rowcount
            attention = self._tick()
            with self.connect() as db:
                self.purge_terminal(db)
            return attention or bool(interrupted)

    @staticmethod
    def purge_terminal(db):
        now = datetime.now(timezone.utc).timestamp()
        # Legacy records start their retention clock now, never at event expiry.
        terminal = "('accepted','failed','invalid','expired','cancelled')"
        db.execute(f'UPDATE outbox SET terminal_at=? WHERE status IN {terminal} AND terminal_at=0',
                   (now,))
        cursor = db.execute("SELECT value FROM meta WHERE key='cursor'").fetchone()
        if cursor is not None:
            # Preserve unresolved failures after the bounded detail retention.
            # These are diagnostic counters only, never authority to resend.
            for status in ('failed', 'invalid'):
                count = db.execute('SELECT count(*) FROM outbox WHERE status=? AND terminal_at>0 '
                                   'AND terminal_at<? AND source_rowid<=?',
                                   (status, now - 30 * 86400, int(cursor[0]))).fetchone()[0]
                if count:
                    db.execute('INSERT INTO meta VALUES(?,?) ON CONFLICT(key) DO UPDATE '
                               'SET value=CAST(value AS INTEGER)+CAST(excluded.value AS INTEGER)',
                               ('health.archived_' + status, str(count)))
            db.execute(f'DELETE FROM outbox WHERE status IN {terminal} AND terminal_at>0 '
                       'AND terminal_at<? AND source_rowid<=?', (now - 30 * 86400, int(cursor[0])))

    @staticmethod
    def is_cancelled(source, enabled, event_id):
        return enabled and source.execute(
            # Read both required protocol columns so partial schemas cannot
            # silently masquerade as an empty, valid cancellation table.
            'SELECT reason FROM notification_cancellations WHERE event_id=?', (event_id,)
        ).fetchone() is not None

    def cancel_waiting(self, source, db, enabled):
        if not enabled:
            return
        after = -1
        while True:
            rows = db.execute("SELECT source_rowid,event_id FROM outbox "
                              "WHERE status IN ('pending','waiting_session','retryable') AND source_rowid>? "
                              "ORDER BY source_rowid LIMIT 100", (after,)).fetchall()
            if not rows:
                return
            for row in rows:
                if self.is_cancelled(source, enabled, row['event_id']):
                    db.execute("UPDATE outbox SET status='cancelled',reason='configuration_changed',"
                               "next_attempt=0 WHERE event_id=?", (row['event_id'],))
            after = rows[-1]['source_rowid']

    def _delivery_blocker(self, row):
        delayed = row['session_deferred'] == 1
        with self.source_connect() as source:
            # A legacy source may gain the cancellation table mid-attempt.
            # Existing but malformed tables must raise, never bypass checks.
            has_cancellations = source.execute(
                "SELECT 1 FROM sqlite_master WHERE type='table' AND name='notification_cancellations'"
            ).fetchone() is not None
            if self.is_cancelled(source, has_cancellations, row['event_id']):
                return 'cancelled', 'configuration_changed'
            if delayed:
                current = source.execute('SELECT payload,dry_run FROM events WHERE id=?', (row['event_id'],)).fetchone()
                if current is None:
                    return 'cancelled', 'source_event_missing'
                if current['dry_run'] != 0:
                    return 'cancelled', 'source_event_ineligible'
                try:
                    if len(current['payload']) > 65536:
                        raise ValueError('oversize_payload')
                    current_event = json.loads(current['payload'])
                    validate_event(current_event, row['event_id'], allow_stock_extreme=self.allow_stock_extreme)
                    if current_event.get('test') is True:
                        raise ValueError('test_event')
                except (ValueError, TypeError, KeyError, OverflowError, RecursionError):
                    return 'cancelled', 'source_event_ineligible'
        if not delayed and row['expires'] <= datetime.now(timezone.utc).timestamp():
            return 'expired', 'ttl_expired'
        return None

    def _tick(self):
        attention = False
        with self.source_connect() as source, self.connect() as db:
            has_cancellations = source.execute(
                "SELECT 1 FROM sqlite_master WHERE type='table' AND name='notification_cancellations'"
            ).fetchone() is not None
            cursor_row = db.execute("SELECT value FROM meta WHERE key='cursor'").fetchone()
            if cursor_row is None:
                raise ValueError('initialization_required')
            cursor = int(cursor_row[0])
            for row in source.execute('SELECT rowid,id,payload,dry_run FROM events WHERE rowid>? ORDER BY rowid LIMIT 100', (cursor,)):
                try:
                    if row['dry_run'] != 0:
                        continue
                    if self.is_cancelled(source, has_cancellations, row['id']):
                        db.execute("INSERT OR IGNORE INTO outbox(event_id,source_rowid,status,reason) "
                                   "VALUES(?,?,'cancelled','configuration_changed')",
                                   (row['id'], row['rowid']))
                        continue
                    if len(row['payload']) > 65536:
                        raise ValueError('oversize_payload')
                    e = json.loads(row['payload'])
                    if isinstance(e, dict) and e.get('test') is True:
                        continue
                    validate_event(e, row['id'], allow_stock_extreme=self.allow_stock_extreme)
                    created = timestamp(e['created_at']).timestamp()
                    if created > datetime.now(timezone.utc).timestamp() + 60:
                        raise ValueError('future_event')
                    expires = min(timestamp(e['expires_at']).timestamp(), created + 900)
                    db.execute('INSERT OR IGNORE INTO outbox(event_id,source_rowid,status,message,expires,created_at) VALUES(?,?,?,?,?,?)', (row['id'], row['rowid'], 'pending', format_event(e), expires, created))
                except (ValueError, TypeError, KeyError, OverflowError, RecursionError):
                    inserted = db.execute("INSERT OR IGNORE INTO outbox(event_id,source_rowid,status,reason) VALUES(?,?,'invalid','invalid_payload')", (row['id'], row['rowid'])).rowcount
                    attention = attention or bool(inserted)
                finally:
                    db.execute("UPDATE meta SET value=? WHERE key='cursor'", (str(row['rowid']),))
        with self.source_connect() as source, self.connect() as db:
            has_cancellations = source.execute(
                "SELECT 1 FROM sqlite_master WHERE type='table' AND name='notification_cancellations'"
            ).fetchone() is not None
            self.cancel_waiting(source, db, has_cancellations)
            db.execute("UPDATE outbox SET status='expired',reason='ttl_expired',next_attempt=0 "
                       "WHERE status IN ('pending','waiting_session','retryable') AND session_deferred=0 AND expires<=?",
                       (datetime.now(timezone.utc).timestamp(),))
            pending = db.execute("SELECT * FROM outbox WHERE status='pending' ORDER BY source_rowid LIMIT 10").fetchall()
            waiting = db.execute("SELECT * FROM outbox WHERE status IN ('waiting_session','retryable') AND next_attempt<=? "
                                 "ORDER BY source_rowid LIMIT 10", (datetime.now(timezone.utc).timestamp(),)).fetchall()
            # Reserve up to half the batch for each lane, borrowing unused slots.
            # Recovery must neither starve fresh alerts nor itself wait forever.
            rows = pending[:max(5, 10 - len(waiting))] + waiting[:max(5, 10 - len(pending))]
        for row in rows:
            with self.connect() as db:
                if self._delivery_paused(db):
                    break
            delayed = row['session_deferred'] == 1
            with self.source_connect() as source, self.connect() as db:
                if self.is_cancelled(source, has_cancellations, row['event_id']):
                    db.execute("UPDATE outbox SET status='cancelled',reason='configuration_changed',"
                               "next_attempt=0 WHERE event_id=?", (row['event_id'],))
                    continue
                if not delayed and row['expires'] <= datetime.now(timezone.utc).timestamp():
                    # A newly created cancellation table still takes priority
                    # over expiry, even when no CLI attempt will be made.
                    has_current_cancellations = source.execute(
                        "SELECT 1 FROM sqlite_master WHERE type='table' AND name='notification_cancellations'"
                    ).fetchone() is not None
                    cancelled = self.is_cancelled(source, has_current_cancellations, row['event_id'])
                    db.execute("UPDATE outbox SET status=?,reason=?,next_attempt=0 WHERE event_id=?",
                               ('cancelled' if cancelled else 'expired',
                                'configuration_changed' if cancelled else 'ttl_expired', row['event_id']))
                    continue
                db.execute("UPDATE outbox SET status='sending',attempts=attempts+1 WHERE event_id=?", (row['event_id'],))
            body = ('【延迟补发｜此前微信会话失效，本次为历史触发记录，非当前行情】\n' if delayed else '') + row['message']
            # The sending commit can block on another state-DB writer. Reopen
            # the read-only source after it is durable, before the transport.
            blocked = self._delivery_blocker(row)
            if blocked is not None:
                with self.connect() as db:
                    db.execute('UPDATE outbox SET status=?,reason=?,next_attempt=0 WHERE event_id=?',
                               (*blocked, row['event_id']))
                continue
            # No state write between the check and the attempt. The source DB
            # and external delivery cannot share an atomic transaction.
            status, reason, retry_at = self._attempt_queued(row, body, row['attempts'] + 1)
            attention = attention or status not in ('accepted', 'cancelled', 'expired')
            with self.connect() as db:
                stop_batch = self._record_delivery(db, status, reason, retry_at)
                db.execute('UPDATE outbox SET status=?,reason=?,next_attempt=?,session_deferred=? WHERE event_id=?',
                           (status, reason, retry_at,
                            1 if status == 'waiting_session' and reason == 'session_not_ready' else row['session_deferred'],
                            row['event_id']))
            if stop_batch:
                break
        return attention

    def status(self):
        with self.connect() as db:
            db.execute('BEGIN')  # All diagnostics describe one read snapshot.
            row = db.execute("SELECT value FROM meta WHERE key='cursor'").fetchone()
            counts = dict.fromkeys(('pending', 'retryable', 'unknown', 'failed', 'invalid',
                                    'expired', 'accepted', 'cancelled', 'sending', 'waiting_session'), 0)
            counts.update({r[0]: r[1] for r in db.execute('SELECT status,count(*) FROM outbox GROUP BY status')})
            unresolved = {s: counts.get(s, 0) for s in ('unknown', 'failed', 'invalid')}
            for status in ('failed', 'invalid'):
                archived = db.execute('SELECT value FROM meta WHERE key=?',
                                      ('health.archived_' + status,)).fetchone()
                unresolved[status] += int(archived[0]) if archived else 0
            oldest = db.execute("SELECT min(created_at),sum(CASE WHEN created_at<=0 THEN 1 ELSE 0 END) "
                                "FROM outbox WHERE status IN ('pending','retryable','waiting_session')").fetchone()
            poll = db.execute("SELECT value FROM meta WHERE key='last_poll'").fetchone()
            now = datetime.now(timezone.utc).timestamp()
            paused = self._target_paused_until(db)
            return {'cursor': int(row[0]) if row else None, 'counts': counts,
                    'oldest_pending_age_seconds': max(0, now - oldest[0]) if oldest[0] and not oldest[1] else None,
                    'pending_age_unavailable_count': oldest[1] or 0,
                    'expired_count': counts['expired'], 'last_poll': float(poll[0]) if poll else None,
                    'target_paused_until': paused or None, 'target_paused': paused > now,
                    'health': {'needs_attention': any(unresolved.values()), 'unresolved_counts': unresolved}}


class Sidecar(AlertQueue):
    def __init__(self, source_db, state_db, target, hermes_bin, timeout=15):
        if not Path(hermes_bin).is_absolute():
            raise ValueError('absolute_paths_required')
        if not re.fullmatch(r'weixin:[A-Za-z0-9_-]+@im\.wechat', target):
            raise ValueError('exact_weixin_target_required')
        self.hermes = hermes_bin
        self.timeout = timeout
        super().__init__(source_db, state_db, target)

    def attempt(self, body, attempts):
        status, reason = self.send(body)
        now = datetime.now(timezone.utc).timestamp()
        retry_at = now + min(300, 15 * (2 ** min(attempts - 1, 5))) if status == 'waiting_session' else 0
        return status, reason, retry_at

    def send(self, message):
        if len(message) > 1500 or '```' in message:
            return 'failed', 'message_too_long'
        # A fenced text block stays one delivery unit even if a user's profile
        # explicitly enables legacy per-line splitting (profile settings win env).
        message = '```text\n' + message + '\n```'
        # Only this short-text CLI child is affected; keep bot/profile config untouched.
        # Disable hidden transport retries and legacy line splitting so a prepare
        # rejection cannot follow an earlier accepted chunk or ambiguous send.
        child_env = {**os.environ, 'WEIXIN_SEND_CHUNK_RETRIES': '0', 'WEIXIN_SPLIT_MULTILINE_MESSAGES': 'false'}
        try:
            result = subprocess.run([self.hermes, 'send', '--json', '--to', self.target, '--file', '-'], input=message, text=True, encoding='utf-8', capture_output=True, timeout=self.timeout, env=child_env)
        except subprocess.TimeoutExpired:
            return 'unknown', 'cli_timeout'
        except UnicodeError:
            return 'unknown', 'invalid_ack'
        except OSError:
            return 'failed', 'cli_not_started'
        try:
            ack = json.loads(result.stdout)
        except (ValueError, TypeError, RecursionError):
            return 'unknown', 'invalid_ack'
        if not isinstance(ack, dict):
            return 'unknown', 'invalid_ack'
        if (result.returncode == 0 and ack.get('success') is True and not ack.get('skipped')
                and not ack.get('error') and ack.get('platform') == 'weixin'
                and isinstance(ack.get('message_id'), str) and ack['message_id']
                and ack.get('chat_id', self.target[7:]) == self.target[7:]):
            return 'accepted', 'backend_accepted_not_read'
        error = ack.get('error', '')
        if (ack.get('success') or ack.get('message_id')
                or ack.get('platform', 'weixin') != 'weixin'
                or ack.get('chat_id', self.target[7:]) != self.target[7:]):
            return 'unknown', 'unconfirmed_ack'
        # Only deterministic pre-send failures / explicit iLink rejection are known failures.
        # Generic network errors can occur after delivery: never retry those automatically.
        if result.returncode != 0 and isinstance(error, str) and 'iLink sendmessage session not ready:' in error:
            # A deterministic prepare rejection cannot have delivered this short text.
            # Unlike network ambiguity, it may be retried after the peer renews the session.
            return 'waiting_session', 'session_not_ready'
        known = ('Weixin token missing.', 'Weixin account ID missing.', 'Weixin requirements not met.',
                 'Weixin adapter not available.', 'iLink sendmessage error:')
        if result.returncode != 0 and isinstance(error, str) and any(s in error for s in known):
            return 'failed', 'backend_rejected'
        return 'unknown', 'unconfirmed_ack'

def main(argv=None):
    import argparse
    import sys
    parser = argparse.ArgumentParser(description=__doc__)
    for flag in ('source-db', 'state-db', 'target', 'hermes-bin'):
        parser.add_argument('--' + flag, required=True)
    actions = parser.add_mutually_exclusive_group(required=True)
    for flag in ('init', 'once', 'status', 'test-message'):
        actions.add_argument('--' + flag, action='store_true')
    args = parser.parse_args(argv)
    try:
        app = Sidecar(args.source_db, args.state_db, args.target, args.hermes_bin)
        if args.init:
            app.initialize()
            print(json.dumps(app.status()))
        elif args.status:
            print(json.dumps(app.status()))
        elif args.test_message:
            with app.locked():
                status, reason = app.send('【行情通知联调测试】\n这是一条通知链路联调测试，不是市场触发，不代表真实价格变化。')
            print(json.dumps({'status': status, 'reason': reason}, ensure_ascii=False))
            return 0 if status == 'accepted' else 1
        else:
            if app.once():
                print('weixin_alerts: delivery requires attention; inspect --status (no automatic retry)', file=sys.stderr)
                return 1
        return 0
    except (ValueError, OSError, sqlite3.Error):
        # Never echo payloads, target IDs, CLI output or credential-bearing exceptions.
        print('weixin_alerts: operation failed; check paths, initialization and local state', file=sys.stderr)
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
