"""Send market alerts directly to a pinned private Telegram chat, without an LLM."""
import argparse
import http.client
import json
import os
import re
import sqlite3
import stat
import sys
from pathlib import Path
from time import time, sleep
from typing import Callable

from weixin_alerts import AlertQueue

TOKEN_PATTERN = r'([1-9][0-9]{4,19}):[A-Za-z0-9_-]{30,80}'
MAX_RESPONSE = 64 * 1024
SEND_INTERVAL = 1.05  # Private-chat pacing; never sleep through a provider backoff.


def private_text(path):
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), encoding='utf-8') as f:
        info = os.fstat(f.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
            raise ValueError('insecure_credential_file')
        text = f.read(1025)
        if len(text) > 1024:
            raise ValueError('oversize_credential_file')
        return text.strip()


class TelegramBot:
    def __init__(self, token, chat, *, connect: Callable[[], http.client.HTTPConnection] | None = None):
        match = re.fullmatch(TOKEN_PATTERN, token)
        if not match or type(chat) is not int or not 0 < chat < 2**52:
            raise ValueError('invalid_telegram_identity')
        self._token = token
        self.bot_id = int(match[1])
        self.chat = chat
        self.connect = connect or (lambda: http.client.HTTPSConnection('api.telegram.org', timeout=8))

    def delivery(self, text, *, preflight=None):
        if not 0 < len(text) <= 4096:
            return 'failed', 'invalid_message_size', None
        body = json.dumps({'chat_id': self.chat, 'text': text, 'link_preview_options': {'is_disabled': True}})
        conn = None
        try:
            # A failed TLS/connect handshake precedes any request. Errors after
            # request() starts can hide acceptance, so never retry those blindly.
            try:
                conn = self.connect()
                conn.connect()
            except (OSError, http.client.HTTPException):
                return 'retryable', 'connect_failed', None
            # DNS/TCP/TLS may have blocked long enough for policy or TTL to
            # change. Check the live source with no intervening state write.
            if preflight is not None:
                blocked = preflight()
                if blocked is not None:
                    return (*blocked, None)
            conn.request('POST', '/bot' + self._token + '/sendMessage', body, {'Content-Type': 'application/json'})
            with conn.getresponse() as res:
                status = res.status
                raw = res.read(MAX_RESPONSE + 1)
            if len(raw) > MAX_RESPONSE:
                return 'unknown', 'oversize_response', None
            ack = json.loads(raw)
        except (OSError, http.client.HTTPException, ValueError, RecursionError):
            return 'unknown', 'ambiguous_transport', None
        finally:
            if conn is not None:
                conn.close()
        if not isinstance(ack, dict):
            return 'unknown', 'invalid_ack', None
        result = ack.get('result')
        if status == 200 and ack.get('ok') is True and isinstance(result, dict):
            ident, chat = result.get('message_id'), result.get('chat')
            if type(ident) is int and ident > 0 and isinstance(chat, dict) and chat.get('id') == self.chat and chat.get('type') == 'private':
                return 'accepted', 'telegram_accepted_not_read', None
        if ack.get('ok') is False and ack.get('error_code') == status:
            if status == 429:
                p = ack.get('parameters')
                retry = p.get('retry_after') if isinstance(p, dict) else None
                return 'retryable', 'rate_limited', retry if type(retry) is int and retry > 0 else None
            if status in (400, 401, 403, 404):
                return 'failed', f'telegram_rejected_{status}', None
        return 'unknown', 'unconfirmed_ack', None


class TelegramQueue(AlertQueue):
    allow_stock_extreme = True

    def __init__(self, source, state, bot):
        self.bot = bot
        super().__init__(source, state, f'telegram:{bot.bot_id}:{bot.chat}')
        # Older senders persisted only per-event throttling. Seed the target
        # clock once under the same advisory lock as polling; never reinterpret
        # unknown/failed/connect errors as permission to send or to defer.
        with self.locked(), self.connect() as db:
            legacy = db.execute("SELECT max(next_attempt) FROM outbox "
                                "WHERE status='retryable' AND reason='rate_limited'").fetchone()[0]
            db.execute("INSERT OR IGNORE INTO meta VALUES('telegram.blocked_until',?)", (str(legacy or 0),))

    def _attempt_queued(self, row, body, attempts):
        with self.connect() as db:
            next_send = db.execute("SELECT value FROM meta WHERE key='telegram.next_send_at'").fetchone()
        if next_send is not None:
            sleep(min(SEND_INTERVAL, max(0, float(next_send[0]) - time())))

        def preflight():
            try:
                return self._delivery_blocker(row)
            except (OSError, sqlite3.Error):
                # No POST has started. Fail this event without retrying or
                # storing details from the source read error.
                return 'failed', 'source_check_failed'

        return self.attempt(body, attempts, preflight=preflight)

    def _delivery_paused(self, db):
        return self._target_paused_until(db) > time()

    def _target_paused_until(self, db):
        row = db.execute("SELECT value FROM meta WHERE key='telegram.blocked_until'").fetchone()
        return float(row[0]) if row else 0

    def _record_delivery(self, db, status, reason, retry_at):
        db.execute("INSERT INTO meta VALUES('telegram.next_send_at',?) "
                   "ON CONFLICT(key) DO UPDATE SET value=excluded.value", (str(time() + SEND_INTERVAL),))
        if status == 'retryable' and reason == 'rate_limited':
            db.execute("INSERT INTO meta VALUES('telegram.blocked_until',?) "
                       "ON CONFLICT(key) DO UPDATE SET value=excluded.value", (str(retry_at),))
            return True
        return False

    def attempt(self, body, attempts, *, preflight=None):
        status, reason, retry = self.bot.delivery(body, preflight=preflight)
        due = time() + max(retry or 0, min(300, 15 * 2 ** min(attempts - 1, 5))) if status == 'retryable' else 0
        return status, reason, due


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--source-db', required=True)
    p.add_argument('--state-db', required=True)
    credentials = os.environ.get('CREDENTIALS_DIRECTORY')
    p.add_argument('--credentials-dir', required=not credentials, type=Path, default=credentials)
    p.add_argument('action', choices=('init', 'once', 'status', 'test'))
    a = p.parse_args()
    try:
        token = private_text(a.credentials_dir / 'bot-token')
        chat_text = private_text(a.credentials_dir / 'chat-id')
        if not re.fullmatch(r'[1-9][0-9]{0,15}', chat_text):
            raise ValueError('invalid_telegram_chat')
        bot = TelegramBot(token, int(chat_text))
        queue = TelegramQueue(a.source_db, a.state_db, bot)
        if a.action == 'init':
            with queue.locked():
                queue.initialize()
        elif a.action == 'once':
            if queue.once():
                print('Market Watch Telegram: check independent delivery queue.', file=sys.stderr)
                return 1
        elif a.action == 'test':
            with queue.locked():
                status, reason, _ = bot.delivery('【行情监控｜Telegram 联通测试】\n这是一条测试消息，不是行情警报，不会触发 Webhook。')
            print(json.dumps({'status': status, 'reason': reason}))
            return 0 if status == 'accepted' else 1
        print(json.dumps(queue.status()))
        return 0
    except (OSError, ValueError, sqlite3.Error) as exc:
        print('Market Watch Telegram: ' + type(exc).__name__, file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
