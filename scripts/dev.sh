#!/usr/bin/env bash
set -euo pipefail

project_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$project_root"
mode="${1:-run}"
python="${PYTHON:-python3}"
binary="$project_root/bin/market-watch-dev"
local_data="$project_root/data/local"
pid_file="$local_data/dev.pid"
auth_file="$local_data/panel-auth.json"
cert_file="$local_data/panel-cert.pem"
key_file="$local_data/panel-key.pem"
state_file="$local_data/panel-state.json"
setup_file="$local_data/panel-setup.json"

fail() { printf '%s\n' "$1" >&2; exit 1; }

open_setup() {
  command -v "$python" >/dev/null || fail "需要 Python 3。"
  command -v open >/dev/null || fail "当前系统不支持自动打开设置网页。"
  "$python" - "$auth_file" "$setup_file" "$cert_file" <<'PY'
import json
import os
from pathlib import Path
import re
import ssl
import stat
import subprocess
import sys
import time
import urllib.request

auth, setup, cert = map(Path, sys.argv[1:])
if auth.exists():
    print("账户已设置，请在网页使用你保存的账号密码登录。")
    raise SystemExit(0)
try:
    with os.fdopen(os.open(setup, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)) as source:
        mode = os.fstat(source.fileno())
        if not stat.S_ISREG(mode.st_mode) or stat.S_IMODE(mode.st_mode) != 0o600:
            raise ValueError()
        token = json.loads(source.read(4097))
    if set(token) != {"version", "token"} or token["version"] != 1 or not re.fullmatch(r"[a-f0-9]{64}", token["token"]):
        raise ValueError()
    context = ssl.create_default_context(cafile=str(cert))
except Exception:
    raise SystemExit("首次设置尚未就绪，请先运行 make dev。")
deadline = time.monotonic() + 10
while time.monotonic() < deadline:
    try:
        with urllib.request.urlopen("https://127.0.0.1:18724/api/setup", context=context, timeout=0.5) as response:
            status = json.load(response)
        if status.get("enabled") is False:
            print("账户已设置，请在网页使用你保存的账号密码登录。")
            raise SystemExit(0)
        if status.get("enabled") is True:
            break
    except Exception:
        pass
    time.sleep(0.2)
else:
    raise SystemExit("设置网页暂未就绪，请确认服务运行后执行 make dev-setup。")
try:
    subprocess.run(["open", "https://127.0.0.1:18724/#setup=" + token["token"]],
                   check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
except Exception:
    raise SystemExit("无法打开设置网页，请稍后执行 make dev-setup。")
print("已在本机浏览器打开首次账户设置网页。")
PY
}

recorded_instance() {
  [[ ! -L "$pid_file" ]] || fail "本地进程记录无效，已停止操作。"
  [[ -e "$pid_file" ]] || return 1
  [[ -f "$pid_file" ]] || fail "本地进程记录无效，已停止操作。"
  recorded_pid=""
  IFS= read -r recorded_pid < "$pid_file" || true
  [[ "$recorded_pid" =~ ^[1-9][0-9]*$ && "$recorded_pid" != 1 ]] || fail "本地进程记录无效，已停止操作。"
  recorded_executable="$(ps -p "$recorded_pid" -o comm= 2>/dev/null || true)"
  if [[ -z "$recorded_executable" ]]; then
    rm -f "$pid_file"
    return 1
  fi
  [[ "$recorded_executable" == "$binary" ]] || fail "记录的进程不属于本项目开发程序，已拒绝操作。"
}

case "$mode" in
  setup)
    open_setup
    exit 0
    ;;
  stop)
    if ! recorded_instance; then
      printf '%s\n' "没有记录中的本地开发实例在运行。"
      exit 0
    fi
    kill -TERM "$recorded_pid" 2>/dev/null || fail "无法停止本地开发实例。"
    for ((attempt = 0; attempt < 80; attempt++)); do
      current_executable="$(ps -p "$recorded_pid" -o comm= 2>/dev/null || true)"
      if [[ "$current_executable" != "$binary" ]]; then
        rm -f "$pid_file"
        printf '%s\n' "本地开发实例已停止。"
        exit 0
      fi
      sleep 0.25
    done
    fail "已发送停止请求，服务尚未退出；请稍后重试。"
    ;;
  run|build) ;;
  *) fail "用法：bash scripts/dev.sh [run|build|stop|setup]" ;;
esac

if [[ "$mode" == run ]] && recorded_instance; then
  fail "本地开发实例已在运行；请先运行 make dev-stop。"
fi

if [[ -x "$project_root/bin/.toolchains/go/bin/go" ]]; then
  export PATH="$project_root/bin/.toolchains/go/bin:$PATH"
fi
command -v go >/dev/null || fail "需要 Go 1.27 或更新版本，请先准备开发工具链。"
command -v "$python" >/dev/null || fail "需要 Python 3。"
export GOPATH="$project_root/bin/cache/go"
export GOCACHE="$project_root/bin/cache/go-build"
export GOTOOLCHAIN=local
mkdir -p "$project_root/bin"
"$python" scripts/build_frontend.py
CGO_ENABLED=0 go build -buildvcs=false -gcflags='all=-N -l' \
  -ldflags='-X marketwatch/internal/app.Version=v0.10.2-dev' \
  -o "$binary" ./cmd/market-watch
[[ "$mode" == build ]] && exit 0

if [[ ! -e config.local.yaml && ! -L config.local.yaml ]]; then
  "$python" - <<'PY'
import os
from pathlib import Path
import re

text = Path("config.example.yaml").read_text(encoding="utf-8")
text, count = re.subn(r"(?m)^database:[^\n]*", "database: ./data/local/market-watch.db", text)
if count != 1:
    raise SystemExit("示例配置缺少唯一的 database 字段，未创建本地配置。")
with os.fdopen(os.open("config.local.yaml", os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600),
               "w", encoding="utf-8") as target:
    target.write(text)
PY
fi
"$binary" --config config.local.yaml --check
mkdir -p "$local_data"
chmod 700 "$local_data"
existing=0
for file in "$cert_file" "$key_file"; do
  if [[ -e "$file" || -L "$file" ]]; then
    existing=$((existing + 1))
  fi
done
if [[ "$existing" == 0 ]]; then
  for file in "$auth_file" "$setup_file"; do
    [[ ! -e "$file" && ! -L "$file" ]] || fail "本地证书文件缺失，已停止；请恢复已有证书后重试。"
  done
  command -v openssl >/dev/null || fail "首次启动需要系统 OpenSSL 生成本机证书。"
  "$python" - "$local_data" <<'PY'
import os
from pathlib import Path
import subprocess
import sys
import tempfile

local_data = Path(sys.argv[1])
try:
    with tempfile.TemporaryDirectory(prefix=".tls-", dir=local_data) as directory:
        directory = Path(directory)
        config = directory / "openssl.cnf"
        config.write_text("""[req]
distinguished_name = dn
x509_extensions = extensions
prompt = no
[dn]
CN = localhost
[extensions]
basicConstraints = critical,CA:FALSE
keyUsage = critical,digitalSignature
extendedKeyUsage = serverAuth
subjectAltName = DNS:localhost,IP:127.0.0.1,IP:::1
""", encoding="utf-8")
        key, cert = directory / "key.pem", directory / "cert.pem"
        subprocess.run(["openssl", "req", "-x509", "-newkey", "ec",
                        "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "365",
                        "-config", str(config), "-keyout", str(key), "-out", str(cert)],
                       check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for source, name in [(key, "panel-key.pem"), (cert, "panel-cert.pem")]:
            source.chmod(0o600)
            os.link(source, local_data / name)
except Exception:
    raise SystemExit("本地证书初始化未完成，请检查本机 OpenSSL 和开发目录后重试。")
PY
elif [[ "$existing" != 2 ]]; then
  fail "本地证书文件不完整，已停止；请检查并恢复已有证书后重试。"
fi
if [[ ! -e "$auth_file" && ! -L "$auth_file" ]]; then
  if [[ ! -e "$setup_file" && ! -L "$setup_file" ]]; then
    "$binary" --init-setup --auth-file "$auth_file" --setup-file "$setup_file" >/dev/null
  fi
  open_setup &
fi
printf '%s\n' "本地面板：https://127.0.0.1:18724" "首次启动在网页设置账户；如需重开设置页，执行 make dev-setup。Ctrl+C 停止服务。"
(umask 077; printf '%s\n' "$$" > "$pid_file")
chmod 600 "$pid_file"
exec "$binary" --config config.local.yaml --listen 127.0.0.1:18724 \
  --auth-file "$auth_file" --state-file "$state_file" \
  --setup-file "$setup_file" \
  --tls-cert "$cert_file" --tls-key "$key_file"
