#!/usr/bin/env python3
"""Concatenate the fixed frontend source list without altering a single byte.

SOURCE: frontend/README.md. Edit those fragments, never assets/app.js directly.
Only Python's standard library is required; no runtime loader or bundler.
"""
import argparse
import gzip
import io
from pathlib import Path
import sys
import zlib

ROOT = Path(__file__).resolve().parents[1]
SOURCES = (
    "frontend/01-settings-core.js",
    "frontend/01-inputs.js",
    "frontend/01-strategies.js",
    "frontend/01-settings-write.js",
    "frontend/02-status.js",
    "frontend/03-diagnostics.js",
    "frontend/04-configuration-workbench.js",
    "frontend/04-external-links.js",
    "frontend/04-watchlist.js",
    "frontend/04-conditions.js",
    "frontend/04-templates.js",
    "frontend/04-webhooks.js",
    "frontend/04-alert-drawers.js",
    "frontend/04-telegram.js",
    "frontend/05-equity-board.js",
    "frontend/05-market-board.js",
    "frontend/05-alert-center.js",
    "frontend/05-black-friday.js",
    "frontend/06-session-bootstrap.js",
)
OUTPUT = "internal/webpanel/assets/app.js"


def compressed_asset(source, data, check):
    target = source.with_suffix(source.suffix + ".gz")
    # Reuse valid files even if the local zlib would encode them differently.
    try:
        with gzip.open(target, "rb") as stream:
            if stream.read(len(data) + 1) == data:
                return True
    except (OSError, EOFError, zlib.error):
        pass
    if check:
        return False
    buf = io.BytesIO()
    with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, compresslevel=9) as stream:
        stream.write(data)
    target.write_bytes(buf.getvalue())
    return True


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="verify the bundle without writing it")
    args = parser.parse_args()
    try:
        expected = b"".join((ROOT / name).read_bytes() for name in SOURCES)
        target = ROOT / OUTPUT
        if args.check:
            if not target.is_file() or target.read_bytes() != expected:
                print(f"{OUTPUT} is out of date; run python3 scripts/build_frontend.py", file=sys.stderr)
                return 1
        else:
            target.write_bytes(expected)
        for name in (target.name, "app.css", "index.html"):
            source = target.with_name(name)
            if not compressed_asset(source, source.read_bytes(), args.check):
                print(f"{name}.gz is out of date; run python3 scripts/build_frontend.py", file=sys.stderr)
                return 1
        action = "Verified" if args.check else "Built"
        print(f"{action} {OUTPUT} ({len(expected)} bytes) and embedded gzip assets")
        return 0
    except OSError as error:
        print(f"Frontend build failed: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
