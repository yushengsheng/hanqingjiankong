#!/bin/bash
# Debian/Ubuntu + systemd, linux amd64/arm64 only. Downloads fully before execution.
set -euo pipefail
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
if [ "$(id -u)" != 0 ]; then printf '%s\n' '请使用 sudo bash（需要root）' >&2; exit 1; fi
for name in LD_PRELOAD LD_LIBRARY_PATH PYTHONPATH PYTHONHOME BASH_ENV ENV SSL_CERT_FILE SSL_CERT_DIR CURL_CA_BUNDLE REQUESTS_CA_BUNDLE; do
    if [ -n "${!name-}" ]; then printf '拒绝危险环境覆盖：%s\n' "$name" >&2; exit 1; fi
done
command -v python3 >/dev/null || { printf '%s\n' '请先安装python3' >&2; exit 1; }
tmp=$(mktemp /var/tmp/market-watch-manager.XXXXXXXX.py)
trap 'rm -f -- "$tmp"' EXIT HUP INT TERM
curl -q --proxy '' --noproxy '*' --fail --silent --show-error --proto '=https' --tlsv1.2 --connect-timeout 15 --max-time 120 --max-filesize 262144 --output "$tmp" 'https://raw.githubusercontent.com/yushengsheng/hanqingjiankong/v0.10.2/scripts/install_manager.py'
[ -s "$tmp" ] || { printf '%s\n' '下载为空；未执行任何安装命令' >&2; exit 1; }
chmod 600 "$tmp"
python3 -I "$tmp" install "$@"
