#!/usr/bin/env python3
"""Root-only Debian/Ubuntu installer; no source builds, Docker, or unverified archives.

Tests import Manager(root=temporary_directory, runner=callable). The public CLI has
no root-prefix, URL, runner, certificate, or checksum bypass switches.
"""
import argparse
from contextlib import contextmanager
import fcntl
import gzip
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import platform
import re
import resource
import shutil
import socket
import ssl
import stat
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

REPO = 'yushengsheng/hanqingjiankong'
TAG_RE = re.compile(r'v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\Z')
UNIT = 'market-watch-installer.service'
RENEW_SERVICE = 'market-watch-installer-renew.service'
RENEW_TIMER = 'market-watch-installer-renew.timer'
OWNER = 'market-watch-installer-v1'
BASE = '/opt/market-watch'
ETC = '/etc/market-watch'
VAR = '/var/lib/market-watch'
PROXY = '/etc/nginx/conf.d/market-watch-installer.conf'
ACME_PROXY = '/etc/nginx/conf.d/market-watch-installer-acme.conf'
CERTBOT = BASE + '/certbot/bin/certbot'
CERT_CONFIG = ETC + '/letsencrypt'
MAX_ARCHIVE = 100 * 1024 * 1024
MAX_CONTENT = 200 * 1024 * 1024
PAYLOAD = frozenset(('bin/market-watch', 'config.default.yaml',
    'deploy/market-watch-installer.service', 'deploy/nginx.conf.template',
    'deploy/acme.conf.template', 'deploy/market-watch-installer-renew.service',
    'deploy/market-watch-installer-renew.timer'))
MANIFEST = 'release.json'
MARKER_KEYS = frozenset(('schema', 'owner', 'repo', 'id', 'host', 'public_port',
    'internal_port', 'version', 'binary_sha256', 'certificate', 'status'))


class InstallError(RuntimeError):
    pass


def require(condition, message):
    if not condition:
        raise InstallError(message)


def validate_version(value):
    require(isinstance(value, str) and TAG_RE.fullmatch(value), '只接受 vMAJOR.MINOR.PATCH 正式版本标签')
    return value


def validate_port(value):
    require(re.fullmatch(r'[0-9]{1,5}', str(value)) is not None, '端口必须是1至65535的整数')
    port = int(value)
    require(1 <= port <= 65535, '端口必须是1至65535的整数')
    return port


def validate_host(value):
    require(isinstance(value, str) and len(value) <= 253, '无效的 --host')
    try:
        address = ipaddress.ip_address(value)
    except ValueError:
        require(re.fullmatch(r'[0-9.]+', value) is None, '无效的IPv4地址')
        require('.' in value and all(re.fullmatch(r'[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?', x) for x in value.split('.')),
                '--host 只能是公网IPv4或完整域名')
    else:
        require(address.version == 4 and address.is_global, '--host IP必须是公网IPv4')
    return value


def digest(path):
    h = hashlib.sha256()
    with Path(path).open('rb') as src:
        for block in iter(lambda: src.read(1024 * 1024), b''):
            h.update(block)
    return h.hexdigest()


def verify_checksums(path, checksums, asset):
    matches = []
    for line in checksums.splitlines():
        match = re.fullmatch(r'([0-9a-f]{64}) [ *]([A-Za-z0-9_.-]+)', line)
        if match is None:
            raise InstallError('SHA256SUMS格式无效')
        if match[2] == asset:
            matches.append(match[1])
    require(len(matches) == 1, 'SHA256SUMS缺少或重复目标包；拒绝未校验包')
    require(digest(path) == matches[0], '发行包SHA256校验失败；未运行或解包')


def extract_release(archive, target, version, arch):
    """Read only bounded regular allowlisted files; never tar.extract/all."""
    validate_version(version)
    require(arch in ('amd64', 'arm64'), '不支持的架构')
    require(Path(archive).stat().st_size <= MAX_ARCHIVE, '压缩包过大')
    target = Path(target)
    require(not os.path.lexists(target), '候选目录已存在')
    # Never expose unchecked members or make a binary executable before all
    # hashes pass. Keeping staging on the same filesystem avoids a second copy.
    with tempfile.TemporaryDirectory(dir=target.parent) as temp:
        stage = Path(temp)
        manifest = read_release(archive, stage, version, arch)
        target.mkdir(mode=0o755)
        for item in stage.iterdir():
            item.rename(target / item.name)
    for name in PAYLOAD | {MANIFEST}:
        (target / name).chmod(0o555 if name == 'bin/market-watch' else 0o444)
    for folder in target.rglob('*'):
        if folder.is_dir():
            folder.chmod(0o555)
    target.chmod(0o555)
    return manifest


def read_release(archive, stage, version, arch):
    files = {}
    total = 0
    try:
        # Parse headers directly: tarfile iteration otherwise consumes arbitrary
        # GNU/PAX extension records before exposing a member to our checks.
        # Stream + cumulative bounds apply even to compressed header bombs.
        with gzip.GzipFile(filename=archive, mode='rb') as tar:
            while True:
                header = tar.read(512)
                require(len(header) == 512, '压缩包tar头截断')
                if header == b'\0' * 512:
                    tail = tar.read(64 * 1024 + 1)
                    require(len(tail) <= 64 * 1024 and not tail.strip(b'\0'), '压缩包结尾无效或超限')
                    break
                info = tarfile.TarInfo.frombuf(header, 'utf-8', 'strict')
                require(len(files) < len(PAYLOAD) + 1, '压缩包成员过多')
                require(info.name in PAYLOAD | {MANIFEST} and info.name not in files, '压缩包含未知、重复或越界路径')
                require(info.isfile() and not info.issparse() and not info.pax_headers, '压缩包禁止链接/特殊文件/PAX')
                limit = MAX_CONTENT if info.name == 'bin/market-watch' else 64 * 1024
                total += info.size
                require(0 < info.size <= limit and total <= MAX_CONTENT, '压缩包解压大小超限')
                path = stage / info.name
                path.parent.mkdir(parents=True, exist_ok=True)
                remaining = info.size
                checksum = hashlib.sha256()
                with path.open('xb') as out:
                    while remaining:
                        chunk = tar.read(min(remaining, 256 * 1024))
                        require(chunk, '压缩包截断')
                        out.write(chunk)
                        checksum.update(chunk)
                        remaining -= len(chunk)
                files[info.name] = checksum.hexdigest()
                padding = (-info.size) % 512
                require(tar.read(padding) == b'\0' * padding, '压缩包成员填充无效')
    except (tarfile.TarError, OSError, EOFError, UnicodeError) as exc:
        raise InstallError('发行包不可读取') from exc
    require(set(files) == PAYLOAD | {MANIFEST}, '发行包文件不完整')
    try:
        manifest = json.loads((stage / MANIFEST).read_bytes())
    except (OSError, ValueError, UnicodeError) as exc:
        raise InstallError('发行清单无效') from exc
    require(isinstance(manifest, dict) and set(manifest) == {'schema', 'version', 'os', 'arch', 'files'} and manifest['schema'] == 1
            and manifest['version'] == version and manifest['os'] == 'linux' and manifest['arch'] == arch,
            '发行清单版本/架构无效')
    require(isinstance(manifest['files'], dict) and set(manifest['files']) == PAYLOAD, '发行清单文件白名单不符')
    for name in PAYLOAD:
        require(files[name] == manifest['files'][name], '包内文件hash不符')
    return manifest


def download_host(url, redirect):
    # Feed exactly one quoted URL to curl's stdin. Signed asset URLs stay out of argv and logs.
    require(0 < len(url) <= 8192 and all('!' <= c <= '~' and c not in '"\\' for c in url), '下载地址无效')
    try:
        parsed = urllib.parse.urlsplit(url)
    except ValueError:
        raise InstallError('下载地址无效') from None
    hosts = (('github.com', 'release-assets.githubusercontent.com', 'objects.githubusercontent.com')
             if redirect else ('github.com', 'api.github.com', 'api.ipify.org'))
    require(parsed.scheme == 'https' and parsed.hostname in hosts
            and parsed.netloc.lower() in (parsed.hostname, parsed.hostname + ':443'), '禁止自定义下载源')
    if parsed.hostname == 'github.com':
        require(parsed.path.startswith('/' + REPO + '/releases/download/')
                and '..' not in urllib.parse.unquote(parsed.path).split('/'), '禁止跳转其他GitHub仓库')
    return parsed.hostname


def curl_download(url, path, limit, host):
    # Older curl versions check --max-filesize only when Content-Length is known.
    def limit_file():
        resource.setrlimit(resource.RLIMIT_FSIZE, (limit, limit))

    accept = 'application/json' if host == 'api.github.com' else '*/*'
    timeout = 30 if host == 'api.ipify.org' else 120
    for hop in range(6):
        if hop:
            download_host(url, redirect=True)
            os.truncate(path, 0)
        result = subprocess.run([
            'curl', '-q', '--silent', '--fail', '--globoff', '--proxy', '', '--noproxy', '*',
            '--proto', '=https', '--tlsv1.2', '--connect-timeout', '15', '--max-time', str(timeout),
            '--user-agent', 'market-watch-installer/0.10.2', '--header', 'Accept: ' + accept,
            '--max-filesize', str(limit), '--output', path, '--write-out', '%{http_code}\n%{redirect_url}',
            '--config', '-'], input=f'url = "{url}"\n'.encode('ascii'), stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL, env={'PATH': '/usr/bin:/bin', 'LC_ALL': 'C'},
            preexec_fn=limit_file, timeout=timeout + 10)
        if result.returncode in (7, 18, 28, 52, 55, 56, 92):
            raise ConnectionError('下载连接中断')
        require(result.returncode != 63 and os.path.getsize(path) <= limit, '下载内容超过大小限制')
        status, _, location = result.stdout.partition(b'\n')
        if result.returncode:
            code = status.decode('ascii') if re.fullmatch(rb'[0-9]{3}', status) else '---'
            raise InstallError(f'HTTPS下载失败（curl {result.returncode}，HTTP {code}）')
        if status == b'200':
            return
        require(host != 'api.ipify.org' and status in (b'301', b'302', b'303', b'307', b'308')
                and location.isascii(), '下载响应状态无效')
        url = location.decode('ascii')
    raise InstallError('下载重定向次数过多')


def download(url, target, limit, *, expected_size=None):
    host = download_host(url, redirect=False)
    if expected_size is not None:
        require(type(expected_size) is int and 0 < expected_size <= limit, '发行文件大小无效')
    attempts = 1 if host == 'api.ipify.org' else 3
    for attempt in range(attempts):
        try:
            with tempfile.NamedTemporaryFile(dir=Path(target).parent) as out:
                curl_download(url, out.name, limit, host)
                size = os.fstat(out.fileno()).st_size
                if expected_size is not None:
                    if size < expected_size:
                        raise ConnectionError('下载内容不完整')
                    require(size == expected_size, '响应长度与发行文件大小不符')
                os.link(out.name, target)  # Publish only complete downloads, never overwrite.
                return
        except (ConnectionError, subprocess.TimeoutExpired) as exc:
            if attempt + 1 == attempts:
                raise InstallError('HTTPS下载失败：' + url.split('?')[0]) from exc
            time.sleep(2 ** attempt)
        except (OSError, subprocess.SubprocessError) as exc:
            raise InstallError('无法下载或保存发行文件') from exc


def fetch_release(directory, arch, version=None):
    require(arch in ('amd64', 'arm64'), '不支持的架构')
    if version:
        validate_version(version)
    api = f'https://api.github.com/repos/{REPO}/releases/' + ('tags/' + version if version else 'latest')
    metadata = Path(directory) / 'github-release.json'
    download(api, metadata, 1024 * 1024)
    try:
        release = json.loads(metadata.read_text())
        tag = validate_version(release.get('tag_name'))
        require(not release.get('draft') and not release.get('prerelease') and (not version or version == tag), '拒绝草稿/预发布/标签不符')
        require(release.get('html_url') == f'https://github.com/{REPO}/releases/tag/{tag}', '发布所属仓库不符')
        asset = f'market-watch-{tag}-linux-{arch}.tar.gz'
        urls = {}
        for item in release['assets']:
            name = item.get('name')
            if name in (asset, 'SHA256SUMS'):
                expected = f'https://github.com/{REPO}/releases/download/{tag}/{name}'
                require(name not in urls and item.get('browser_download_url') == expected, '资产URL不属于固定仓库/标签')
                urls[name] = (expected, item.get('size'))
        require(set(urls) == {asset, 'SHA256SUMS'}, '发布缺少发行包或SHA256SUMS')
    except (KeyError, ValueError, TypeError, AttributeError) as exc:
        raise InstallError('GitHub发行元数据无效') from exc
    checksum = Path(directory) / 'SHA256SUMS'
    archive = Path(directory) / asset
    for path, limit in ((checksum, 64 * 1024), (archive, MAX_ARCHIVE)):
        url, size = urls[path.name]
        download(url, path, limit, expected_size=size)
    verify_checksums(archive, checksum.read_text(), asset)
    candidate = Path(directory) / 'candidate'
    manifest = extract_release(archive, candidate, tag, arch)
    return tag, candidate, manifest


def system_runner(args):
    result = subprocess.run([str(x) for x in args], stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
        env={'PATH': '/usr/sbin:/usr/bin:/sbin:/bin', 'HOME': '/root', 'LANG': 'C.UTF-8',
             'DEBIAN_FRONTEND': 'noninteractive', 'NEEDRESTART_MODE': 'l'}, timeout=600)
    if result.returncode:
        # Never include arbitrary program output (setup secrets may appear there).
        raise InstallError('命令失败：' + str(args[0]) + (' ' + str(args[1]) if len(args) > 1 else ''))
    return result.stdout


def atomic_write(path, content, mode=0o600):
    path = Path(path)
    require(not path.is_symlink(), '拒绝覆盖符号链接：' + str(path))
    fd, temp = tempfile.mkstemp(prefix='.' + path.name, dir=path.parent)
    try:
        with os.fdopen(fd, 'wb') as out:
            out.write(content.encode() if isinstance(content, str) else content)
            out.flush()
            os.fsync(out.fileno())
        os.chmod(temp, mode)
        os.replace(temp, path)
    finally:
        if os.path.exists(temp):
            os.unlink(temp)


class Manager:
    def __init__(self, root=Path('/'), runner=None):
        self.root = Path(root).absolute()
        require(self.root == Path('/') or runner is not None, '隔离root必须注入runner；CLI不提供root覆盖')
        self.runner = runner or system_runner

    def p(self, path):
        require(path.startswith('/'), '需要绝对项目路径')
        return self.root / path.lstrip('/')

    def run(self, *args):
        return self.runner([str(x) for x in args])

    def safe(self, path, *, directory=False):
        path = Path(path)
        require(path.is_relative_to(self.root), '越出安装root')
        current = path
        while current != self.root:
            require(not current.is_symlink(), '项目路径含符号链接：' + str(current))
            if current.exists():
                st = current.stat()
                require(st.st_uid == (0 if self.root == Path('/') else os.geteuid()) and not st.st_mode & 0o022,
                        '项目控制目录/文件非root拥有或可被其他用户修改：' + str(current))
            current = current.parent
        if directory:
            require(path.is_dir(), '项目目录不存在：' + str(path))

    def read_marker(self):
        marker_path = self.p(ETC + '/install.json')
        self.safe(marker_path)
        try:
            st = marker_path.stat()
            require(stat.S_ISREG(st.st_mode), '安装标记不是普通文件，已拒绝操作')
            require(st.st_size < 16384, '安装标记文件过大，已拒绝操作')
            require(stat.S_IMODE(st.st_mode) == 0o600, '安装标记权限异常，应为 600。请先核实文件归属')
            marker = json.loads(marker_path.read_text())
            require(set(marker) == MARKER_KEYS and type(marker['schema']) is int and marker['schema'] == 1
                    and marker['owner'] == OWNER and marker['repo'] == REPO, '不是本安装器的安装标记')
            require(str(uuid.UUID(marker['id'])) == marker['id'], '安装身份无效')
            validate_host(marker['host'])
            validate_version(marker['version'])
            require(type(marker['public_port']) is int and type(marker['internal_port']) is int, '标记端口类型无效')
            validate_port(marker['public_port'])
            validate_port(marker['internal_port'])
            require(marker['public_port'] != marker['internal_port'] and marker['status'] in ('installed', 'uninstalled'), '标记状态/端口无效')
            require(re.fullmatch('[0-9a-f]{64}', marker['binary_sha256']), '标记hash无效')
            cert = marker['certificate']
            require(set(cert) == {'fullchain', 'key', 'managed'} and type(cert['managed']) is bool, '证书标记无效')
            for key, suffix in (('fullchain', '/fullchain.pem'), ('key', '/privkey.pem')):
                value = cert[key]
                require(isinstance(value, str) and value.endswith(suffix) and '\n' not in value and '"' not in value
                        and re.fullmatch(r'/[A-Za-z0-9_./-]+', value) and '..' not in value.split('/'), '证书路径无效')
                roots = (CERT_CONFIG + '/live/',) if cert['managed'] else ('/etc/letsencrypt/live/', '/etc/linux-server-manager/letsencrypt/live/')
                require(any(value.startswith(prefix) for prefix in roots), '证书路径不属于允许的lineage')
            return marker
        except FileNotFoundError as exc:
            raise InstallError('未找到一键安装记录（/etc/market-watch/install.json）。源码或手动部署请按原方式管理。'
                               '若曾使用 install.sh，请核对备份，勿手工创建标记。') from exc
        except (OSError, ValueError, KeyError, TypeError, AttributeError) as exc:
            raise InstallError('安装标记损坏；拒绝猜测或删除目录') from exc

    def installed_marker(self):
        marker = self.read_marker()
        require(marker['status'] == 'installed', '已卸载，保留的配置和数据需人工核对后恢复，不会自动覆盖')
        self.verify_layout(marker)
        return marker

    def write_marker(self, marker):
        atomic_write(self.p(ETC + '/install.json'), json.dumps(marker, indent=2) + '\n')

    def verify_layout(self, marker):
        for path in (BASE, BASE + '/releases', ETC):
            self.safe(self.p(path), directory=True)
        require({p.name for p in self.p(ETC).iterdir()} <= {'install.json', 'config.yaml', 'letsencrypt'}, '配置目录有未知内容；拒绝接管')
        self.safe(self.p(ETC + '/config.yaml'))
        # Only the data subdirectory is owned by the service account. Root owns
        # the parent containing ACME webroot/work/logs and the deletion boundary.
        data = self.p(VAR)
        self.safe(data, directory=True)
        data_identity = self.p(VAR + '/.installer-id')
        self.safe(data_identity)
        require(data_identity.is_file() and data_identity.read_text().strip() == marker['id'], '数据目录安装身份不符')
        require({p.name for p in data.iterdir()} <= {'data', '.installer-id', 'acme', 'certbot-work', 'certbot-logs'}, '数据根目录存在未知内容')
        require(self.p(VAR + '/data').is_dir() and not self.p(VAR + '/data').is_symlink(), '应用数据目录缺少或为链接')
        identity = self.p(BASE + '/.installer-id')
        self.safe(identity)
        require(identity.read_text().strip() == marker['id'], '代码目录安装身份不符')
        allowed = {'releases', 'current', '.installer-id', 'certbot', 'install_manager.py'}
        require({p.name for p in self.p(BASE).iterdir()} <= allowed, '代码目录有未知文件；拒绝递归删除或升级')
        for path in self.p(BASE + '/releases').iterdir():
            validate_version(path.name)
            self.safe(path, directory=True)
            require({str(p.relative_to(path)) for p in path.rglob('*') if not p.is_dir()} == PAYLOAD | {MANIFEST}, '已安装release有未知/缺失文件')
            require({str(p.relative_to(path)) for p in path.rglob('*') if p.is_dir()} == {'bin', 'deploy'}, '已安装release有未知目录')
            for entry in path.rglob('*'):
                self.safe(entry)
        for name in ('install_manager.py', 'certbot'):
            if self.p(BASE + '/' + name).exists():
                self.safe(self.p(BASE + '/' + name))
        for name in ('panel-auth.json', 'panel-setup.json', 'panel-state.json'):
            require(not self.p(VAR + '/data/' + name).is_symlink(), '拒绝链接的应用状态文件')
        if marker['status'] == 'installed':
            current = self.p(BASE + '/current')
            expected = self.p(BASE + '/releases/' + marker['version'])
            require(current.is_symlink() and os.readlink(current) == 'releases/' + marker['version'], 'current目标与标记不符')
            self.safe(expected, directory=True)
            binary = expected / 'bin/market-watch'
            self.safe(binary)
            require(digest(binary) == marker['binary_sha256'], '已安装二进制hash不符；拒绝操作')
        self.check_owned_configs(marker)

    def check_owned_configs(self, marker):
        for name in (UNIT, RENEW_SERVICE, RENEW_TIMER):
            path = self.p('/etc/systemd/system/' + name)
            if path.exists() or path.is_symlink():
                self.safe(path)
                require(path.read_text().startswith('# ' + OWNER + ':' + marker['id'] + '\n'), '拒绝修改非本项目unit：' + name)
        for name in (PROXY, ACME_PROXY):
            path = self.p(name)
            if path.exists() or path.is_symlink():
                self.safe(path)
                require(path.read_text().startswith('# ' + OWNER + ':' + marker['id'] + '\n'), '拒绝修改非本项目Nginx配置')

    def select_backend(self, public_port):
        # Kernel chooses a free loopback port, not public_port + 1 (65535 works).
        for _ in range(20):
            with socket.socket() as listener:
                listener.bind(('127.0.0.1', 0))
                port = listener.getsockname()[1]
            if port != public_port:
                return port
        raise InstallError('未找到可用内部端口')

    def ensure_public_port(self, port):
        with socket.socket() as listener:
            try:
                listener.bind(('0.0.0.0', port))
            except OSError as exc:
                raise InstallError('公网端口已占用；请选择其他PORT') from exc

    def discover_host(self):
        with tempfile.TemporaryDirectory(prefix='mw-ip-', dir=self.p('/var/tmp')) as directory:
            path = Path(directory) / 'ip'
            try:
                download('https://api.ipify.org', path, 64)
                host = path.read_text().strip()
                require(ipaddress.ip_address(host).version == 4, '未探测到IPv4')
                return validate_host(host)
            except (InstallError, ValueError, OSError):
                raise InstallError('公网IPv4探测失败；请用 --host 公网IPv4或域名 重新安装') from None

    def ensure_account(self):
        try:
            self.run('id', '-u', 'marketwatch')
        except InstallError:
            self.run('useradd', '--system', '--user-group', '--home-dir', VAR, '--no-create-home', '--shell', '/usr/sbin/nologin', 'marketwatch')
        else:
            record = self.run('getent', 'passwd', 'marketwatch').strip().split(':')
            require(len(record) == 7 and record[5] == VAR and record[6] in ('/usr/sbin/nologin', '/sbin/nologin'), '现有marketwatch账户归属不明；拒绝复用')
        self.run('chown', 'marketwatch:marketwatch', self.p(VAR + '/data'))

    def validate_candidate(self, candidate, version, config, *, check_panel=False):
        binary = Path(candidate) / 'bin/market-watch'
        # Archive and per-file hashes have already passed. Run unprivileged.
        output = self.run('runuser', '-u', 'marketwatch', '--', binary, '--version').strip()
        require(output == version, '二进制--version与发行标签不符')
        check = ['--config', config, '--check']
        if check_panel:
            # Match the service even on first use: a missing state file falls back to YAML.
            check.extend(['--state-file', self.p(VAR + '/data/panel-state.json')])
        self.run('runuser', '-u', 'marketwatch', '--', binary, *check)

    def certificate_usable(self, fullchain, key, host):
        # Certbot live symlinks are expected; do not print or read private key contents.
        try:
            for path in (fullchain, key):
                self.safe(path.parent, directory=True)
                resolved = path.resolve(strict=True)
                self.safe(resolved.parent, directory=True)
                require(resolved.is_file() and resolved.stat().st_uid == (0 if self.root == Path('/') else os.geteuid()) and not resolved.stat().st_mode & 0o022, '证书归属不安全')
            self.run('openssl', 'x509', '-in', fullchain, '-noout', '-checkend', '86400')
            san = self.run('openssl', 'x509', '-in', fullchain, '-noout', '-ext', 'subjectAltName')
            require('Subject Alternative Name' in san, '证书缺少SAN')
            try:
                ipaddress.ip_address(host)
                require(re.search(r'IP Address:' + re.escape(host) + r'(?:\s|,|$)', san), 'IP SAN不匹配')
                check = '-verify_ip'
            except ValueError:
                names = re.findall(r'DNS:([^,\s]+)', san)
                hostname = host.lower()
                require(any(name.lower() == hostname or
                            name.startswith('*.') and hostname.count('.') == name.count('.') and
                            hostname.endswith(name[1:].lower()) for name in names), 'DNS SAN不匹配（不接受CN回退）')
                check = '-verify_hostname'
            self.run('openssl', 'verify', check, host, '-CApath', '/etc/ssl/certs', '-untrusted', fullchain, fullchain)
            self.run('openssl', 'pkey', '-in', key, '-check', '-noout')
            # Public key comparison, never private-key output.
            a = self.run('openssl', 'x509', '-in', fullchain, '-pubkey', '-noout')
            b = self.run('openssl', 'pkey', '-in', key, '-pubout')
            require(a.strip() == b.strip(), '证书私钥不匹配')
            return True
        except (InstallError, OSError):
            return False

    def find_certificate(self, host):
        for base in ('/etc/letsencrypt/live', '/etc/linux-server-manager/letsencrypt/live'):
            for fullchain in sorted(self.p(base).glob('*/fullchain.pem')):
                key = fullchain.parent / 'privkey.pem'
                if self.certificate_usable(fullchain, key, host):
                    return {'fullchain': '/' + str(fullchain.relative_to(self.root)), 'key': '/' + str(key.relative_to(self.root)), 'managed': False}
        return None

    def render(self, candidate, template, values):
        text = (Path(candidate) / 'deploy' / template).read_text()
        for key, value in values.items():
            text = text.replace('@' + key + '@', str(value))
        require(re.search(r'@[A-Z_]+@', text) is None, '模板包含未填字段')
        return text

    def tagged_write(self, path, content, identity, mode=0o644):
        path = self.p(path)
        self.safe(path.parent, directory=True)
        require(not path.exists() and not path.is_symlink(), '项目配置路径已有内容；拒绝覆盖：' + str(path))
        atomic_write(path, '# ' + OWNER + ':' + identity + '\n' + content, mode)

    def nginx_apply(self):
        self.run('nginx', '-t')
        try:
            self.run('systemctl', 'is-active', '--quiet', 'nginx.service')
        except InstallError:
            self.run('systemctl', 'start', 'nginx.service')
        else:
            self.run('systemctl', 'reload', 'nginx.service')

    def check_http80(self):
        # A free bind is sufficient; only occupied ports need owner inspection.
        try:
            with socket.socket() as listener:
                listener.bind(('0.0.0.0', 80))
            return
        except OSError:
            pass
        output = self.run('ss', '-H', '-ltnp', 'sport = :80')
        for line in output.splitlines():
            require('"nginx"' in line and 'users:' in line, 'HTTP80被非Nginx进程占用；拒绝kill或替换')

    def ensure_dependencies(self):
        missing = []
        for name in ('nginx', 'python3-venv', 'openssl', 'iproute2', 'ca-certificates'):
            try:
                status = self.run('dpkg-query', '-W', '-f=${Status}', name).strip()
                require(status == 'install ok installed', 'package missing')
            except InstallError:
                missing.append(name)
        if missing:
            print('将安装缺少的系统依赖：' + ', '.join(missing) + '；卸载不会移除共享软件包。')
            self.run('apt-get', 'update')
            # Do not request/upgrade an already-installed nginx package. Package
            # maintainer effects for new dependencies are not transactional.
            self.run('apt-get', 'install', '-y', '--no-install-recommends', *missing)

    def release_matches(self, candidate, version, manifest):
        require(manifest.get('version') == version and manifest.get('schema') == 1 and
                manifest.get('os') == 'linux' and manifest.get('arch') in ('amd64', 'arm64') and
                isinstance(manifest.get('files'), dict) and set(manifest['files']) == PAYLOAD,
                '候选manifest无效')
        for name in PAYLOAD:
            path = Path(candidate) / name
            require(path.is_file() and not path.is_symlink() and digest(path) == manifest['files'][name], '候选文件hash不符：' + name)

    def prepare_tls(self, candidate, marker):
        cert = self.find_certificate(marker['host'])
        if cert:
            print('复用已有可信证书；原续期管理器必须在更新后reload nginx；本安装器不覆盖其hook或lineage。')
            marker['certificate'] = cert
            return
        self.check_http80()
        # Dedicated venv and certbot state: never mutate a shared lineage/client.
        require(marker['public_port'] != 80, '新证书需要HTTP80验证；HTTPS PORT请选择非80端口')
        nginx = self.run('nginx', '-T')
        require(not re.search(r'\bserver_name\s+[^;]*\b' + re.escape(marker['host']) + r'(?:\s|;)', nginx),
                '已有同host的Nginx server_name；请先配置可复用可信证书，拒绝覆盖其ACME路由')
        self.run('python3', '-m', 'venv', self.p(BASE + '/certbot'))
        self.run(self.p(BASE + '/certbot/bin/python'), '-m', 'pip', '--isolated', 'install', '--index-url', 'https://pypi.org/simple', 'certbot==5.10.0')
        webroot = self.p(VAR + '/acme')
        webroot.mkdir(mode=0o755)
        values = {'HOST': marker['host'], 'WEBROOT': VAR + '/acme'}
        self.tagged_write(ACME_PROXY, self.render(candidate, 'acme.conf.template', values), marker['id'])
        self.nginx_apply()
        args = [self.p(CERTBOT), 'certonly', '--webroot', '-w', webroot,
            '--config-dir', self.p(CERT_CONFIG), '--work-dir', self.p(VAR + '/certbot-work'),
            '--logs-dir', self.p(VAR + '/certbot-logs'), '--cert-name', 'market-watch-installer',
            '--preferred-profile', 'shortlived', '--non-interactive', '--agree-tos', '--register-unsafely-without-email']
        try:
            ipaddress.ip_address(marker['host'])
            args += ['--ip-address', marker['host']]
        except ValueError:
            args += ['-d', marker['host']]
        self.run(*args)
        fullchain = CERT_CONFIG + '/live/market-watch-installer/fullchain.pem'
        key = CERT_CONFIG + '/live/market-watch-installer/privkey.pem'
        require(self.certificate_usable(self.p(fullchain), self.p(key), marker['host']), '新证书未通过CA信任/SAN/密钥检查')
        marker['certificate'] = {'fullchain': fullchain, 'key': key, 'managed': True}

    def switch(self, version):
        current = self.p(BASE + '/current')
        temporary = self.p(BASE + '/.current-new')
        require(not temporary.exists() and not temporary.is_symlink(), '存在未清理切换文件')
        temporary.symlink_to('releases/' + validate_version(version))
        os.replace(temporary, current)

    def health(self, marker):
        self.run('systemctl', 'is-active', '--quiet', UNIT)
        if self.root != Path('/'):
            self.run('installer-health', str(marker['internal_port']))
            return
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPHandler())
        last = None
        for _ in range(30):
            try:
                # Login page must be served, never send setup token in a request/log.
                request = urllib.request.Request(f'http://127.0.0.1:{marker["internal_port"]}/',
                    headers={'X-Forwarded-Proto': 'https', 'X-Real-IP': '127.0.0.1'})
                with opener.open(request, timeout=2) as response:
                    require(response.status == 200 and b'<!doctype html' in response.read(256 * 1024).lower(), '本机面板健康检查失败')
                # Verify the actual newly configured listener, trust chain, SAN,
                # and reverse proxy over loopback without sending credentials.
                with socket.create_connection(('127.0.0.1', marker['public_port']), timeout=3) as raw:
                    with ssl.create_default_context().wrap_socket(raw, server_hostname=marker['host']) as tls:
                        tls.sendall((f'GET / HTTP/1.1\r\nHost: {marker["host"]}:{marker["public_port"]}\r\nConnection: close\r\n\r\n').encode())
                        status = tls.recv(4096).split(b'\r\n', 1)[0]
                        require(re.fullmatch(rb'HTTP/1\.[01] 200(?: .*)?', status), 'Nginx可信HTTPS代理健康检查失败')
                return
            except (OSError, urllib.error.URLError, InstallError) as exc:
                last = exc
                time.sleep(1)
        raise InstallError('新服务健康检查失败') from last

    def move_candidate(self, candidate, version):
        destination = self.p(BASE + '/releases/' + version)
        require(not destination.exists() and not destination.is_symlink(), '版本目录已存在；拒绝覆盖')
        # /var/tmp and /opt can be different filesystems.
        shutil.copytree(candidate, destination, copy_function=shutil.copy2)
        return destination

    def check_new_install(self):
        if self.p(ETC).exists():
            self.installed_marker()
            raise InstallError('已有一键安装，请使用 update.sh，不覆盖端口或认证')
        for name in (BASE, ETC, VAR, PROXY, ACME_PROXY, '/etc/systemd/system/' + UNIT,
                     '/etc/systemd/system/' + RENEW_SERVICE, '/etc/systemd/system/' + RENEW_TIMER):
            self.safe(self.p(name))
            require(not self.p(name).exists(), '项目路径已有未知内容；拒绝接管：' + name)

    def install(self, candidate, version, manifest, public_port, host=None):
        self.check_new_install()
        host = validate_host(host) if host else self.discover_host()
        public_port = validate_port(public_port)
        self.release_matches(candidate, version, manifest)
        self.ensure_public_port(public_port)
        marker = {'schema': 1, 'owner': OWNER, 'repo': REPO, 'id': str(uuid.uuid4()),
            'host': host, 'public_port': public_port, 'internal_port': self.select_backend(public_port),
            'version': validate_version(version), 'binary_sha256': manifest['files']['bin/market-watch'],
            'certificate': None, 'status': 'installed'}

        # System package installs have host-wide package-manager effects. Announce explicitly.
        # Only prepare_tls's new-issuance branch needs HTTP80; certificate reuse
        # must not reject an unrelated service on that port.
        self.ensure_dependencies()
        for name in (BASE, ETC, VAR):
            self.p(name).mkdir(mode=0o700 if name == ETC else 0o755)
        self.p(BASE + '/releases').mkdir(mode=0o755)
        self.p(VAR + '/data').mkdir(mode=0o700)
        atomic_write(self.p(BASE + '/.installer-id'), marker['id'] + '\n')
        atomic_write(self.p(VAR + '/.installer-id'), marker['id'] + '\n')
        # The account can traverse /etc/market-watch and read config, but cannot modify it.
        self.p(ETC).chmod(0o750)
        self.ensure_account()
        self.run('chown', 'root:marketwatch', self.p(ETC))
        config = self.p(ETC + '/config.yaml')
        atomic_write(config, (Path(candidate) / 'config.default.yaml').read_bytes(), 0o640)
        self.run('chown', 'root:marketwatch', config)
        installed = self.move_candidate(candidate, version)
        activated = False
        try:
            self.validate_candidate(installed, version, config)
            self.prepare_tls(installed, marker)
            # Only a new installation may create setup state.
            self.run('runuser', '-u', 'marketwatch', '--', installed / 'bin/market-watch', '--init-setup',
                '--auth-file', self.p(VAR + '/data/panel-auth.json'), '--setup-file', self.p(VAR + '/data/panel-setup.json'))
            values = {'HOST': host, 'PUBLIC_PORT': public_port, 'INTERNAL_PORT': marker['internal_port'],
                'CERT': marker['certificate']['fullchain'], 'KEY': marker['certificate']['key']}
            self.tagged_write(PROXY, self.render(installed, 'nginx.conf.template', values), marker['id'])
            self.tagged_write('/etc/systemd/system/' + UNIT, self.render(installed, UNIT, values), marker['id'])
            if marker['certificate']['managed']:
                for name in (RENEW_SERVICE, RENEW_TIMER):
                    self.tagged_write('/etc/systemd/system/' + name, self.render(installed, name, values), marker['id'])
            self.nginx_apply()
            self.switch(version)
            self.run('systemctl', 'daemon-reload')
            activated = True
            self.run('systemctl', 'enable', '--now', UNIT)
            self.health(marker)
            if marker['certificate']['managed']:
                self.run('systemctl', 'enable', '--now', RENEW_TIMER)
            self.write_marker(marker)
        except Exception:
            self.rollback_install(marker, activated)
            raise
        self.show_setup(marker)
        return marker

    def rollback_install(self, marker, activated):
        if activated:
            self.run('systemctl', 'disable', '--now', UNIT)
        for name in (UNIT, RENEW_SERVICE, RENEW_TIMER):
            path = self.p('/etc/systemd/system/' + name)
            if path.exists() and path.read_text().startswith('# ' + OWNER + ':' + marker['id'] + '\n'):
                if name == RENEW_TIMER:
                    self.run('systemctl', 'disable', '--now', RENEW_TIMER)
                path.unlink()
        changed = False
        for name in (PROXY, ACME_PROXY):
            path = self.p(name)
            if path.exists() and path.read_text().startswith('# ' + OWNER + ':' + marker['id'] + '\n'):
                path.unlink()
                changed = True
        if changed:
            self.run('nginx', '-t')
            try:
                self.run('systemctl', 'is-active', '--quiet', 'nginx.service')
            except InstallError:
                pass
            else:
                self.run('systemctl', 'reload', 'nginx.service')
        self.run('systemctl', 'daemon-reload')
        # Fail closed, preserve diagnostics/data and refuse to overwrite on retry.
        print('安装失败：项目unit/proxy已回滚；保留项目文件以便诊断，未回滚apt软件包或删除任何证书。', file=sys.stderr)

    def show_setup(self, marker):
        print(f'已安装 {marker["version"]}：https://{marker["host"]}:{marker["public_port"]}/')
        setup = self.p(VAR + '/data/panel-setup.json')
        if self.p(VAR + '/data/panel-auth.json').exists():
            return
        require(setup.is_file() and not setup.is_symlink() and stat.S_IMODE(setup.stat().st_mode) == 0o600, 'setup文件缺少或权限不为600')
        data = json.loads(setup.read_text())
        token = data.get('token')
        require(isinstance(token, str) and re.fullmatch(r'[A-Za-z0-9_-]{32,256}', token), 'setup token格式不符')
        # /dev/tty only: never stdout/journal/manifest. A noninteractive automation
        # caller can later invoke `install_manager.py setup-url` from a terminal.
        try:
            with open('/dev/tty', 'w') as tty:
                tty.write(f'一次性设置密码链接（请勿分享）：https://{marker["host"]}:{marker["public_port"]}/#setup={token}\n')
        except OSError:
            print('无控制终端，未输出token；请在终端运行 sudo python3 /opt/market-watch/install_manager.py setup-url。')

    def snapshot(self, marker):
        directory = self.p('/var/backups/market-watch')
        self.safe(directory)
        directory.mkdir(parents=True, mode=0o700, exist_ok=True)
        directory.chmod(0o700)
        backup = directory / (time.strftime('%Y%m%dT%H%M%SZ', time.gmtime()) + '-' + uuid.uuid4().hex[:8])
        backup.mkdir(mode=0o700)
        # Called only after stopping the target; all SQLite WAL/SHM files included.
        shutil.copytree(self.p(VAR), backup / 'var-lib', symlinks=True)
        shutil.copytree(self.p(ETC), backup / 'etc', symlinks=True)
        self.restore_ownership(self.p(VAR), backup / 'var-lib')
        self.restore_ownership(self.p(ETC), backup / 'etc')
        atomic_write(backup / 'backup.json', json.dumps({'schema': 1, 'installation_id': marker['id'], 'version': marker['version'], 'stopped_unit': UNIT}) + '\n')
        return backup

    def upgrade(self, candidate, version, manifest):
        marker = self.installed_marker()
        validate_version(version)
        if version == marker['version']:
            print('已是 ' + version + '；端口/认证/数据未改变')
            return marker
        target = tuple(map(int, version[1:].split('.')))
        require(target > tuple(map(int, marker['version'][1:].split('.'))), 'update拒绝降级')
        self.release_matches(candidate, version, manifest)
        config = self.p(ETC + '/config.yaml')
        self.safe(config)
        old_config = config.read_bytes()
        destination = self.move_candidate(candidate, version)
        # Validate on the installation filesystem (the download directory may be noexec).
        # move_candidate refuses existing paths, so only this new copy can be removed.
        try:
            self.validate_candidate(destination, version, config, check_panel=target >= (0, 10, 0))
        except BaseException:
            shutil.rmtree(destination)
            raise
        auth = self.p(VAR + '/data/panel-auth.json')
        next_marker = dict(marker, version=version, binary_sha256=manifest['files']['bin/market-watch'])
        try:
            self.run('systemctl', 'stop', UNIT)
        except Exception as exc:
            raise InstallError('升级中止，无法确认服务已停止，未切换版本，请人工核对') from exc

        backup = None
        start_attempted = False
        stage = '停机备份'
        try:
            auth_bytes = auth.read_bytes() if auth.exists() else None
            backup = self.snapshot(marker)
            stage = '切换版本'
            self.switch(version)
            # The marker identifies the selected binary even if its startup fails.
            stage = '写入安装标记'
            self.write_marker(next_marker)
            stage = '启动新版本'
            start_attempted = True
            self.run('systemctl', 'start', UNIT)
            stage = '健康检查'
            self.health(next_marker)
            stage = '核对配置和认证文件'
            require(not config.is_symlink() and config.read_bytes() == old_config, '升级期间配置发生变化')
            require(not auth.is_symlink() and (auth.read_bytes() if auth.exists() else None) == auth_bytes,
                    '升级期间认证发生变化')
        except (Exception, KeyboardInterrupt) as exc:
            # A candidate may have sent notifications. Never rewind live files
            # or run a different binary against data it may already have changed.
            if start_attempted:
                try:
                    self.run('systemctl', 'stop', UNIT)
                except Exception as stop_error:
                    raise InstallError(f'升级失败（{stage}），无法确认服务已停止，请立即人工停止并核对') from stop_error
            note = f'停机备份仅供核对：{backup}' if backup else '未完成停机备份'
            raise InstallError(f'升级失败（{stage}），服务已停止，请人工核对当前版本和数据。{note}') from exc
        print(f'已升级至 {version}；端口/认证/config保留，完整停机备份：{backup}')
        return next_marker

    def restore_ownership(self, source, target):
        for path in [Path(source), *Path(source).rglob('*')]:
            st = path.lstat()
            destination = Path(target) / path.relative_to(source)
            os.chown(destination, st.st_uid, st.st_gid, follow_symlinks=False)

    def uninstall(self, purge=False, confirmation=None):
        marker = self.read_marker()
        if marker['status'] == 'uninstalled':
            print('已卸载；保留数据不会被隐式删除')
            require(not purge, '请按备份恢复说明人工核对保留数据；不对已卸载目录执行递归purge')
            return
        self.verify_layout(marker)
        if purge:
            if confirmation is None:
                try:
                    with open('/dev/tty', 'r+') as tty:
                        tty.write('不可恢复：删除本安装数据和/etc配置。输入 PURGE ' + marker['id'] + ' 确认：')
                        tty.flush()
                        confirmation = tty.readline().strip()
                except OSError as exc:
                    raise InstallError('--purge必须从/dev/tty确认；不接受管道/stdin') from exc
            require(confirmation == 'PURGE ' + marker['id'], '未确认purge；未停止服务')
        self.run('systemctl', 'disable', '--now', UNIT)
        try:
            backup = self.snapshot(marker)
        except Exception:
            self.run('systemctl', 'enable', '--now', UNIT)
            self.health(marker)
            raise
        for name in (RENEW_TIMER, RENEW_SERVICE):
            if self.p('/etc/systemd/system/' + name).exists():
                self.run('systemctl', 'disable', '--now', name)
        for name in (UNIT, RENEW_SERVICE, RENEW_TIMER):
            self.p('/etc/systemd/system/' + name).unlink(missing_ok=True)
        changed = False
        for name in (PROXY, ACME_PROXY):
            if self.p(name).exists():
                self.p(name).unlink()
                changed = True
        if changed:
            self.run('nginx', '-t')
            try:
                self.run('systemctl', 'is-active', '--quiet', 'nginx.service')
            except InstallError:
                pass
            else:
                self.run('systemctl', 'reload', 'nginx.service')
        self.run('systemctl', 'daemon-reload')
        shutil.rmtree(self.p(BASE))
        if purge:
            shutil.rmtree(self.p(VAR))
            # A dedicated managed certificate may be retained in backup, never remove shared lineages.
            shutil.rmtree(self.p(ETC))
        else:
            marker['status'] = 'uninstalled'
            self.write_marker(marker)
        print('已卸载项目服务/代理/代码；' + ('专属数据已清除' if purge else '保留/var/lib/market-watch与/etc/market-watch') + f'。完整备份：{backup}；共享nginx/python/证书未移除。')


def preflight():
    require(os.geteuid() == 0, '请使用root或sudo')
    require(sys.version_info >= (3, 9), '需要Python3.9或更新版本')
    for name in ('LD_PRELOAD', 'LD_LIBRARY_PATH', 'PYTHONPATH', 'PYTHONHOME', 'BASH_ENV', 'ENV',
                 'SSL_CERT_FILE', 'SSL_CERT_DIR', 'CURL_CA_BUNDLE', 'REQUESTS_CA_BUNDLE'):
        require(not os.environ.get(name), '拒绝危险环境覆盖：' + name)
    release = Path('/etc/os-release').read_text()
    require(re.search(r'^ID=(?:"?)(debian|ubuntu)(?:"?)$', release, re.M), '仅支持Debian/Ubuntu systemd')
    require(Path('/run/systemd/system').is_dir(), '仅支持以systemd启动的Debian/Ubuntu')
    machine = platform.machine()
    require(machine in ('x86_64', 'aarch64'), '仅支持linux amd64/arm64')
    return {'x86_64': 'amd64', 'aarch64': 'arm64'}[machine]


@contextmanager
def installation_lock():
    path = Path('/run/lock/market-watch-installer.lock')
    flags = os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW
    fd = os.open(path, flags, 0o600)
    try:
        st = os.fstat(fd)
        require(stat.S_ISREG(st.st_mode) and st.st_uid == 0 and not st.st_mode & 0o077, '不安全的安装锁')
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            raise InstallError('另一个安装/升级/卸载正在运行') from exc
        yield
    finally:
        os.close(fd)


def main(argv=None):
    parser = argparse.ArgumentParser(description='Debian/Ubuntu systemd amd64/arm64 installer')
    parser.add_argument('action', choices=('install', 'upgrade', 'uninstall', 'setup-url'))
    parser.add_argument('port', nargs='?')
    parser.add_argument('--host')
    parser.add_argument('--version')
    parser.add_argument('--purge', action='store_true')
    args = parser.parse_args(argv)
    try:
        arch = preflight()
        os.umask(0o022)
        require(not args.port or args.action == 'install', '只有install接受PORT')
        require(not args.host or args.action == 'install', '升级/卸载从安装身份读取host')
        require(not args.version or args.action in ('install', 'upgrade'), '--version只用于安装/升级')
        require(not args.purge or args.action == 'uninstall', '--purge只用于卸载')
        if args.action == 'install':
            require(args.port is not None, '用法：install PORT [--host HOST]')
            validate_port(args.port)
            if args.host:
                validate_host(args.host)
        with installation_lock():
            manager = Manager()
            if args.action == 'uninstall':
                manager.uninstall(args.purge)
            elif args.action == 'setup-url':
                manager.show_setup(manager.installed_marker())
            else:
                # Reject unknown layout before making network requests.
                if args.action == 'upgrade':
                    manager.installed_marker()
                else:
                    manager.check_new_install()
                with tempfile.TemporaryDirectory(prefix='market-watch-release-', dir='/var/tmp') as directory:
                    os.chmod(directory, 0o755)  # Unprivileged binary validation needs traversal.
                    version, candidate, manifest = fetch_release(directory, arch, args.version)
                    if args.action == 'install':
                        manager.install(candidate, version, manifest, args.port, args.host)
                        # Pin the installed management helper for setup-url, not a network dependency.
                        atomic_write(manager.p(BASE + '/install_manager.py'), Path(__file__).read_bytes(), 0o500)
                    else:
                        manager.upgrade(candidate, version, manifest)
        return 0
    except (InstallError, OSError, ValueError) as exc:
        print('错误：' + str(exc), file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
