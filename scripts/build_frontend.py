#!/usr/bin/env python3
"""Concatenate the fixed frontend source list without altering a single byte.

SOURCE: frontend/README.md. Edit those fragments, never assets/app.js directly.
Only Python's standard library is required; no runtime loader or bundler.
"""
import argparse
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[1]
SOURCES = (
    "frontend/01-settings-core.js",
    "frontend/02-status-rank-directories.js",
    "frontend/03-diagnostics.js",
    "frontend/04-configuration-workbench.js",
    "frontend/05-catalog-settings.js",
    "frontend/05-equation-events.js",
    "frontend/06-session-bootstrap.js",
)
OUTPUT = "internal/webpanel/assets/app.js"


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
            print(f"Verified {OUTPUT} ({len(expected)} bytes) matches its fixed source list")
            return 0
        target.write_bytes(expected)
        print(f"Built {OUTPUT} ({len(expected)} bytes) from {len(SOURCES)} fixed inputs")
        return 0
    except OSError as error:
        print(f"Frontend build failed: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
