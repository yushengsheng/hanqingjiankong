import hashlib
import importlib.util
import io
import http.client
import json
from contextlib import closing
import sqlite3
from unittest.mock import MagicMock
from pathlib import Path
import tarfile
import tempfile
import unittest
from typing import Callable, Optional
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location('installer', Path(__file__).parents[1] / 'scripts/install_manager.py')
assert SPEC is not None and SPEC.loader is not None
m = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(m)


class InstallerSafetyTests(unittest.TestCase):
    def test_production_health_sends_both_trusted_proxy_headers(self):
        # Parse actual HTTP response bytes, with the backend proxyClient contract:
        # XFP without a valid X-Real-IP is a 400, never a healthy login page.
        requests = []
        def open_response(request, timeout):
            requests.append(request)
            valid = (request.get_header('X-forwarded-proto') == 'https'
                     and request.get_header('X-real-ip') == '127.0.0.1')
            wire = (b'HTTP/1.1 200 OK\r\n\r\n<!doctype html><title>Login</title>' if valid
                    else b'HTTP/1.1 400 Bad Request\r\n\r\nHTTPS required')
            sock = MagicMock()
            sock.makefile.return_value = io.BytesIO(wire)
            response = http.client.HTTPResponse(sock)
            response.begin()
            if response.status != 200:
                response.close()
                error = m.urllib.error.HTTPError(request.full_url, 400, 'Bad Request', {}, io.BytesIO())
                error.close()
                raise error
            return response
        opener = MagicMock()
        opener.open.side_effect = open_response
        tls_context = MagicMock()
        tls = tls_context.wrap_socket.return_value.__enter__.return_value
        tls.recv.return_value = b'HTTP/1.1 200 OK\r\n'
        manager = m.Manager(runner=lambda args: '')
        marker = {'host': 'example.com', 'internal_port': 38219, 'public_port': 65535}
        with patch.object(m.urllib.request, 'build_opener', return_value=opener), \
                patch.object(m.socket, 'create_connection'), \
                patch.object(m.ssl, 'create_default_context', return_value=tls_context), \
                patch.object(m.time, 'sleep'):
            manager.health(marker)
        self.assertEqual(len(requests), 1)
        self.assertEqual(requests[0].full_url, 'http://127.0.0.1:38219/')
        self.assertIsNone(requests[0].get_header('Authorization'))
        tls.sendall.assert_called_once_with(
            b'GET / HTTP/1.1\r\nHost: example.com:65535\r\nConnection: close\r\n\r\n')

    def test_archive_pax_extension_and_declared_bomb_fail_before_writes(self):
        import gzip
        with tempfile.TemporaryDirectory() as directory:
            archive = Path(directory) / 'bad.tgz'
            for kind, size in ((tarfile.XHDTYPE, m.MAX_CONTENT * 10), (tarfile.REGTYPE, m.MAX_CONTENT + 1)):
                info = tarfile.TarInfo('bin/market-watch')
                info.type, info.size = kind, size
                archive.write_bytes(gzip.compress(info.tobuf(format=tarfile.USTAR_FORMAT)))
                target = Path(directory) / 'out'
                with self.subTest(kind=kind), self.assertRaises(m.InstallError):
                    m.extract_release(archive, target, 'v0.9.0', 'amd64')
                self.assertFalse(target.exists())

    def test_fetch_release_network_failure_does_not_execute_commands(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(m, 'download', side_effect=m.InstallError('offline')) as mocked:
            with self.assertRaises(m.InstallError):
                m.fetch_release(directory, 'amd64')
            self.assertEqual(mocked.call_args.args[0], 'https://api.github.com/repos/' + m.REPO + '/releases/latest')

    @staticmethod
    def curl_responses(*replies):
        pending = iter(replies)

        def run(args, **kwargs):
            code, body, status = next(pending)
            Path(args[args.index('--output') + 1]).write_bytes(body)
            return m.subprocess.CompletedProcess(args, code, stdout=status)

        return patch.object(m.subprocess, 'run', side_effect=run)

    def test_release_transport_restarts_partial_files_without_retrying_checksum_failure(self):
        tag = 'v0.10.0'
        base = f'https://github.com/{m.REPO}/releases/'
        asset = f'market-watch-{tag}-linux-amd64.tar.gz'
        sums = ('0' * 64 + '  ' + asset + '\n').encode()
        metadata = json.dumps({'tag_name': tag, 'html_url': base + 'tag/' + tag,
            'assets': [{'name': name, 'size': size, 'browser_download_url': base + 'download/' + tag + '/' + name}
                       for name, size in [('SHA256SUMS', len(sums)), (asset, 6)]]}).encode()
        replies = [
            (18, metadata[:8], b'200\n'), (0, metadata, b'200\n'),
            (52, b'', b'000\n'), (0, sums, b'200\n'),
            (0, b'cut', b'200\n'), (0, b'actual', b'200\n'),
        ]
        with tempfile.TemporaryDirectory() as directory, patch.object(m.time, 'sleep') as sleep, \
                self.curl_responses(*replies) as fetch, patch.object(m, 'extract_release') as extract:
            with self.assertRaisesRegex(m.InstallError, 'SHA256校验失败'):
                m.fetch_release(directory, 'amd64')
            self.assertEqual(fetch.call_count, 6)
            self.assertEqual([c.args[0] for c in sleep.call_args_list], [1, 1, 1])
            self.assertEqual((Path(directory) / asset).read_bytes(), b'actual')
            extract.assert_not_called()

    def test_retries_are_bounded_and_only_for_transient_release_requests(self):
        url = 'https://api.github.com/repos/' + m.REPO + '/releases/latest'
        for address, code, status, count in [
            (url, 28, b'000\n', 3),
            (url, 60, b'000\n', 1),
            (url, 0, b'403\n', 1),
            (url, 18, b'200\n', 3),
            (url, 56, b'000\n', 3),
            (url, 92, b'200\n', 3),
            ('https://api.ipify.org', 56, b'000\n', 1),
        ]:
            with self.subTest(address=address, code=code), tempfile.TemporaryDirectory() as directory, \
                    patch.object(m.time, 'sleep') as sleep, self.curl_responses(*([(code, b'', status)] * count)) as fetch:
                with self.assertRaises(m.InstallError):
                    m.download(address, Path(directory) / 'target', 16)
                self.assertEqual(fetch.call_count, count)
                self.assertEqual([c.args[0] for c in sleep.call_args_list], [1, 2][:count - 1])
                self.assertEqual(list(Path(directory).iterdir()), [])

    def test_download_rejects_oversize_and_preserves_existing_files(self):
        url = 'https://api.github.com/repos/' + m.REPO + '/releases/latest'
        with tempfile.TemporaryDirectory() as directory, patch.object(m.time, 'sleep') as sleep, \
                self.curl_responses((63, b'', b'200\n'), (0, b'oversize', b'200\n'), (0, b'ok', b'200\n')):
            dst = Path(directory) / 'target'
            dst.write_bytes(b'original')
            for _ in range(2):
                with self.assertRaisesRegex(m.InstallError, '大小限制'):
                    m.download(url, dst, 3)
            with self.assertRaises(m.InstallError):
                m.download(url, dst, 3)
            sleep.assert_not_called()
            self.assertEqual(dst.read_bytes(), b'original')
            self.assertEqual(list(Path(directory).iterdir()), [dst])

    def test_asset_redirect_is_checked_before_following_and_kept_out_of_argv(self):
        url = f'https://github.com/{m.REPO}/releases/download/v0.10.0/SHA256SUMS'
        location = b'https://release-assets.githubusercontent.com/example?part=1&test=2'
        with tempfile.TemporaryDirectory() as directory, \
                self.curl_responses((0, b'go', b'302\n' + location), (0, b'ok', b'200\n')) as fetch:
            dst = Path(directory) / 'target'
            m.download(url, dst, 64, expected_size=2)
            self.assertEqual(dst.read_bytes(), b'ok')
            self.assertEqual(fetch.call_count, 2)
            for call, address in zip(fetch.call_args_list, (url.encode(), location)):
                args = call.args[0]
                self.assertEqual(args[1], '-q')
                self.assertIn('--globoff', args)
                self.assertEqual(args[args.index('--proto') + 1], '=https')
                self.assertEqual(args[args.index('--max-filesize') + 1], '64')
                self.assertEqual(args[args.index('--noproxy') + 1], '*')
                self.assertNotIn('-L', args)
                self.assertNotIn('--location', args)
                self.assertNotIn(address.decode(), ' '.join(map(str, args)))
                self.assertIn(address, call.kwargs['input'])

    def test_bad_redirect_stops_before_next_request(self):
        url = f'https://github.com/{m.REPO}/releases/download/v0.10.0/SHA256SUMS'
        for location in [
            b'http://release-assets.githubusercontent.com/example',
            b'https://release-assets.githubusercontent.com.example.org/file',
            b'https://github.com/elsewhere/repo/releases/download/v0.10.0/file',
            f'https://github.com/{m.REPO}/releases/download/%2e%2e/file'.encode(),
            b'https://release-assets.githubusercontent.com:8080/file',
            b'https://example.org@release-assets.githubusercontent.com/file',
            b'https://release-assets.githubusercontent.com/file"\nlocation',
        ]:
            with self.subTest(location=location), tempfile.TemporaryDirectory() as directory, \
                    self.curl_responses((0, b'', b'302\n' + location)) as fetch:
                with self.assertRaises(m.InstallError):
                    m.download(url, Path(directory) / 'target', 64)
                self.assertEqual(fetch.call_count, 1)
                self.assertEqual(list(Path(directory).iterdir()), [])

    def test_redirect_limit_and_no_redirect_for_address_discovery(self):
        github = f'https://github.com/{m.REPO}/releases/download/v0.10.0/SHA256SUMS'
        redirect = (0, b'', b'302\nhttps://release-assets.githubusercontent.com/example')
        for url, count in [(github, 6), ('https://api.ipify.org', 1)]:
            with self.subTest(url=url), tempfile.TemporaryDirectory() as directory, \
                    self.curl_responses(*([redirect] * count)) as fetch:
                with self.assertRaises(m.InstallError):
                    m.download(url, Path(directory) / 'target', 64)
                self.assertEqual(fetch.call_count, count)
                self.assertEqual(list(Path(directory).iterdir()), [])

    def test_latest_rejects_unknown_repo_and_non_semver_before_asset_download(self):
        for tag, repo in (('v0.9.0;id', m.REPO), ('v0.9.0-rc1', m.REPO), ('v0.9.0', 'attacker/repo')):
            with self.subTest(tag=tag, repo=repo), tempfile.TemporaryDirectory() as directory:
                def download(url, target, limit):
                    Path(target).write_text(json.dumps({'tag_name': tag, 'html_url': 'https://github.com/' + repo + '/releases/tag/' + tag, 'assets': []}))
                with patch.object(m, 'download', side_effect=download) as mocked, self.assertRaises(m.InstallError):
                    m.fetch_release(directory, 'amd64')
                self.assertEqual(mocked.call_count, 1)

    def test_port_bounds_do_not_derive_backend(self):
        self.assertEqual(m.validate_port('65535'), 65535)
        for port in ('0', '-1', '65536', '1;id', '1.0', ' 80'):
            with self.subTest(port=port), self.assertRaises(m.InstallError):
                m.validate_port(port)

    def test_host_rejects_private_ip_and_shell_text(self):
        for host in ('127.0.0.1', '10.0.0.1', '::1', '999.999.999.999', '-bad.example', 'a b', 'a;id', '../host', 'https://example.com'):
            with self.subTest(host=host), self.assertRaises(m.InstallError):
                m.validate_host(host)
        self.assertEqual(m.validate_host('example.com'), 'example.com')
        self.assertEqual(m.validate_host('1.1.1.1'), '1.1.1.1')

    def test_checksum_required_before_any_extraction(self):
        with tempfile.TemporaryDirectory() as d:
            archive = Path(d) / 'asset.tar.gz'
            archive.write_bytes(b'actual')
            for checksum in ('', '0' * 64 + '  asset.tar.gz\n', hashlib.sha256(b'actual').hexdigest() + '  other.tar.gz\n'):
                with self.subTest(checksum=checksum), self.assertRaises(m.InstallError):
                    m.verify_checksums(archive, checksum, archive.name)

    def test_tar_traversal_and_symlink_rejected_without_writes(self):
        with tempfile.TemporaryDirectory() as d:
            for name, kind in (('../escape', tarfile.REGTYPE), ('/absolute', tarfile.REGTYPE), ('bin/market-watch', tarfile.SYMTYPE), ('extra', tarfile.REGTYPE)):
                archive = Path(d) / 'bad.tgz'
                with tarfile.open(archive, 'w:gz') as tar:
                    info = tarfile.TarInfo(name)
                    info.type = kind
                    info.linkname = '/etc/passwd' if kind == tarfile.SYMTYPE else ''
                    info.size = 1 if kind == tarfile.REGTYPE else 0
                    tar.addfile(info, io.BytesIO(b'x') if info.size else None)
                target = Path(d) / 'out'
                with self.subTest(name=name), self.assertRaises(m.InstallError):
                    m.extract_release(archive, target, 'v0.9.0', 'amd64')
                self.assertFalse(target.exists())

    def test_streamed_members_verified_before_publication(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            source, archive, target = root / 'input', root / 'asset.tgz', root / 'candidate'
            manifest = candidate_at(source, 'v0.9.0')
            binary = source / 'bin/market-watch'
            binary.chmod(0o600)
            binary.write_bytes(bytes(1024 * 1024 + 3))

            def pack():
                with tarfile.open(archive, 'w:gz', format=tarfile.USTAR_FORMAT) as tar:
                    for name in sorted(m.PAYLOAD | {m.MANIFEST}):
                        tar.add(source / name, arcname=name)

            pack()
            with self.assertRaisesRegex(m.InstallError, 'hash'):
                m.extract_release(archive, target, 'v0.9.0', 'amd64')
            self.assertEqual(set(root.iterdir()), {source, archive})

            manifest['files']['bin/market-watch'] = m.digest(binary)
            (source / m.MANIFEST).write_text(json.dumps(manifest))
            pack()
            read = m.gzip.GzipFile.read

            def bounded_read(stream, size=-1):
                self.assertGreaterEqual(size, 0)
                self.assertLessEqual(size, 256 * 1024)
                return read(stream, size)

            with patch.object(m.gzip.GzipFile, 'read', bounded_read):
                self.assertEqual(m.extract_release(archive, target, 'v0.9.0', 'amd64'), manifest)
            for name in m.PAYLOAD | {m.MANIFEST}:
                self.assertEqual(m.digest(target / name), m.digest(source / name))
                self.assertEqual((target / name).stat().st_mode & 0o777, 0o555 if name == 'bin/market-watch' else 0o444)
            with self.assertRaises(m.InstallError):
                m.extract_release(archive, target, 'v0.9.0', 'amd64')

    def test_unknown_or_symlink_marker_refused(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            marker = root / 'etc/market-watch/install.json'
            marker.parent.mkdir(parents=True)
            manager = m.Manager(root, runner=lambda args: '')
            marker.write_text('{}')
            with self.assertRaises(m.InstallError):
                manager.read_marker()
            marker.unlink()
            other = root / 'other'
            other.write_text('{}')
            marker.symlink_to(other)
            with self.assertRaises(m.InstallError):
                manager.read_marker()


class FakeRunner:
    """Records commands; no system commands run. Failure only on explicit injection."""
    def __init__(self):
        self.calls = []
        self.version = 'v0.9.1'
        self.fail_health = 0
        self.fail_check = False
        self.mutate_on_start: Optional[Callable[[], None]] = None

    def __call__(self, args):
        self.calls.append(list(args))
        if '--version' in args:
            return self.version + '\n'
        if '--check' in args and self.fail_check:
            raise m.InstallError('injected candidate validation failure')
        if args[0] == 'installer-health' and self.fail_health:
            self.fail_health -= 1
            raise m.InstallError('injected health failure')
        if args[:2] == ['systemctl', 'start'] and self.mutate_on_start:
            mutate, self.mutate_on_start = self.mutate_on_start, None
            mutate()
        return ''


def candidate_at(path, version):
    path.mkdir()
    for name in m.PAYLOAD:
        output = path / name
        output.parent.mkdir(parents=True, exist_ok=True)
        if name == 'bin/market-watch':
            output.write_bytes(b'fixture binary ' + version.encode())
        elif name == 'config.default.yaml':
            output.write_text('dry_run: true\n')
        else:
            output.write_bytes((Path(__file__).parents[1] / name).read_bytes())
        output.chmod(0o555 if name == 'bin/market-watch' else 0o444)
    manifest = {'schema': 1, 'version': version, 'os': 'linux', 'arch': 'amd64',
                'files': {name: m.digest(path / name) for name in m.PAYLOAD}}
    (path / m.MANIFEST).write_text(json.dumps(manifest))
    return manifest


class InstallerLifecycleTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.runner = FakeRunner()
        self.manager = m.Manager(self.root, self.runner)
        for name in (m.BASE + '/releases', m.ETC, m.VAR + '/data', '/etc/systemd/system', '/etc/nginx/conf.d', '/var/backups'):
            self.manager.p(name).mkdir(parents=True, exist_ok=True)
        old = self.manager.p(m.BASE + '/releases/v0.9.0')
        old_manifest = candidate_at(old, 'v0.9.0')
        self.marker = {'schema': 1, 'owner': m.OWNER, 'repo': m.REPO,
            'id': 'b360fc07-0e7f-4406-a117-34c1db746e1b', 'host': '1.1.1.1', 'public_port': 65535,
            'internal_port': 38219, 'version': 'v0.9.0', 'binary_sha256': old_manifest['files']['bin/market-watch'],
            'certificate': {'fullchain': '/etc/letsencrypt/live/existing/fullchain.pem',
                'key': '/etc/letsencrypt/live/existing/privkey.pem', 'managed': False}, 'status': 'installed'}
        self.manager.write_marker(self.marker)
        self.manager.p(m.BASE + '/.installer-id').write_text(self.marker['id'] + '\n')
        self.manager.p(m.VAR + '/.installer-id').write_text(self.marker['id'] + '\n')
        self.manager.p(m.BASE + '/current').symlink_to('releases/v0.9.0')
        self.config = self.manager.p(m.ETC + '/config.yaml')
        self.config.write_bytes(b'# original bytes\ndry_run: true\n')
        self.config.chmod(0o640)
        self.auth = self.manager.p(m.VAR + '/data/panel-auth.json')
        self.auth.write_bytes(b'original salted password hash bytes')
        self.auth.chmod(0o600)
        self.database = self.manager.p(m.VAR + '/data/market-watch.db')
        self.database.write_bytes(b'original sqlite bytes')
        self.manager.p(m.VAR + '/data/market-watch.db-wal').write_bytes(b'original wal bytes')
        for name in (m.PROXY, '/etc/systemd/system/' + m.UNIT):
            self.manager.p(name).write_text('# ' + m.OWNER + ':' + self.marker['id'] + '\nfixture\n')
        self.candidate = self.root / 'candidate'
        self.manifest = candidate_at(self.candidate, 'v0.9.1')
        for path in self.root.rglob('*'):
            if not path.is_symlink():
                if path.is_dir():
                    path.chmod(0o755)
                else:
                    path.chmod(path.stat().st_mode & ~0o022)

    def test_missing_marker_never_suggests_unsafe_adoption_or_runs_commands(self):
        path = self.manager.p(m.ETC + '/install.json')
        path.unlink()
        for args in (['install', '8443'], ['upgrade'], ['uninstall'], ['setup-url']):
            with self.subTest(args=args), patch.object(m, 'preflight', return_value='amd64'), \
                    patch.object(m, 'installation_lock'), patch.object(m.os, 'umask'), \
                    patch.object(m, 'Manager', return_value=self.manager), patch.object(m, 'fetch_release') as fetch, \
                    patch.object(m.sys, 'stderr', new_callable=io.StringIO) as output:
                self.assertEqual(m.main(args), 1)
                fetch.assert_not_called()
                self.assertIn('未找到一键安装记录', output.getvalue())
                self.assertIn('源码或手动部署', output.getvalue())
                self.assertNotIn('权限', output.getvalue())
                self.assertFalse(path.exists())
        self.assertEqual(self.runner.calls, [])

    def test_marker_errors_distinguish_mode_size_type_and_retained_data(self):
        path = self.manager.p(m.ETC + '/install.json')
        path.chmod(0o644)
        with self.assertRaisesRegex(m.InstallError, '权限.*600'):
            self.manager.uninstall()
        self.assertEqual(path.stat().st_mode & 0o777, 0o644)
        path.chmod(0o600)
        path.write_bytes(b'x' * 16384)
        with self.assertRaisesRegex(m.InstallError, '文件过大'):
            self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        path.unlink()
        path.mkdir()
        with self.assertRaisesRegex(m.InstallError, '不是普通文件'):
            self.manager.read_marker()
        path.rmdir()
        self.manager.write_marker(dict(self.marker, status='uninstalled'))
        with self.assertRaisesRegex(m.InstallError, '已卸载'), patch.object(self.manager, 'verify_layout', side_effect=AssertionError):
            self.manager.check_new_install()
        self.assertEqual(self.runner.calls, [])

    def test_successful_upgrade_keeps_ports_auth_config_and_backs_up_wal(self):
        config, auth = self.config.read_bytes(), self.auth.read_bytes()
        result = self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assertEqual(result['public_port'], 65535)
        self.assertEqual(result['internal_port'], 38219)
        self.assertEqual(result['host'], '1.1.1.1')
        self.assertEqual(self.config.read_bytes(), config)
        self.assertEqual(self.auth.read_bytes(), auth)
        self.assertEqual(self.manager.p(m.BASE + '/current').readlink(), Path('releases/v0.9.1'))
        self.assertEqual(self.manager.read_marker(), result)
        self.assertFalse(any(call[0] == 'chown' for call in self.runner.calls))
        backups = list(self.manager.p('/var/backups/market-watch').iterdir())
        self.assertEqual(len(backups), 1)
        self.assertEqual((backups[0] / 'var-lib/data/market-watch.db-wal').read_bytes(), b'original wal bytes')
        self.assertFalse(any('--init-setup' in call for call in self.runner.calls))
        stop = self.runner.calls.index(['systemctl', 'stop', m.UNIT])
        check = next(i for i, call in enumerate(self.runner.calls) if '--check' in call)
        self.assertLess(check, stop)
        self.assertNotIn('--state-file', self.runner.calls[check])

    def test_upgrade_checks_panel_state_before_stop_and_allows_retry(self):
        version = self.runner.version = 'v0.10.0'
        candidate = self.root / 'new'
        manifest = candidate_at(candidate, version)
        state = self.manager.p(m.VAR + '/data/panel-state.json')
        state.write_bytes(b'fixture state')
        self.runner.fail_check = True
        with self.assertRaises(m.InstallError):
            self.manager.upgrade(candidate, version, manifest)
        self.assertFalse(self.manager.p(m.BASE + '/releases/' + version).exists())
        self.assertFalse(any(call[0] == 'systemctl' for call in self.runner.calls))
        self.assertEqual(self.manager.read_marker(), self.marker)
        self.assertEqual(self.manager.p(m.BASE + '/current').readlink(), Path('releases/v0.9.0'))
        self.assertEqual(state.read_bytes(), b'fixture state')

        # The same check is required when the panel has not saved any state.
        state.unlink()
        self.runner.fail_check = False
        self.manager.upgrade(candidate, version, manifest)
        stop = self.runner.calls.index(['systemctl', 'stop', m.UNIT])
        checks = [call for call in self.runner.calls[:stop] if '--check' in call]
        self.assertEqual(len(checks), 2)
        for call in checks:
            self.assertEqual(call[-5:], ['--config', str(self.config), '--check', '--state-file', str(state)])

    def test_upgrade_preserves_existing_candidate_directory(self):
        existing = self.manager.p(m.BASE + '/releases/v0.9.1')
        candidate_at(existing, 'v0.9.1')
        binary = existing / 'bin/market-watch'
        before = binary.read_bytes()
        with self.assertRaisesRegex(m.InstallError, '版本目录已存在'):
            self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assertEqual(binary.read_bytes(), before)
        self.assertEqual(self.runner.calls, [])

    def test_candidate_failure_never_stops_existing_service(self):
        self.runner.fail_check = True
        with self.assertRaises(m.InstallError):
            self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assertFalse(any(call[:2] == ['systemctl', 'stop'] for call in self.runner.calls))
        self.assertEqual(self.manager.p(m.BASE + '/current').readlink(), Path('releases/v0.9.0'))
        self.assertFalse(self.manager.p(m.BASE + '/releases/v0.9.1').exists())

    def test_checksum_failure_never_stops_existing_service(self):
        self.manifest['files']['bin/market-watch'] = '0' * 64
        with self.assertRaises(m.InstallError):
            self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assertEqual(self.runner.calls, [])

    def assert_failed_candidate_stopped(self, version='v0.9.1'):
        self.assertEqual(self.manager.p(m.BASE + '/current').readlink(), Path('releases') / version)
        marker = self.manager.read_marker()
        self.assertEqual(marker['version'], version)
        self.manager.verify_layout(marker)
        self.assertEqual(self.runner.calls[-1], ['systemctl', 'stop', m.UNIT])
        self.assertEqual([call[1] for call in self.runner.calls if call[0] == 'systemctl'
                          and call[1] in ('start', 'restart', 'stop')][-3:], ['stop', 'start', 'stop'])

    def test_health_failure_stops_candidate_and_keeps_live_files(self):
        config, auth = self.config.read_bytes(), self.auth.read_bytes()
        other = self.manager.p(m.VAR + '/data/candidate-progress.tmp')
        self.runner.fail_health = 1
        def mutate():
            self.database.write_bytes(b'candidate migrated db')
            self.manager.p(m.VAR + '/data/market-watch.db-wal').write_bytes(b'candidate wal bytes')
            other.write_bytes(b'candidate progress must survive')
            self.auth.write_bytes(b'candidate changed auth')
            self.config.write_bytes(b'candidate changed config')
        self.runner.mutate_on_start = mutate
        with self.assertRaises(m.InstallError):
            self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assertEqual(self.database.read_bytes(), b'candidate migrated db')
        self.assertEqual(self.manager.p(m.VAR + '/data/market-watch.db-wal').read_bytes(), b'candidate wal bytes')
        self.assertEqual(other.read_bytes(), b'candidate progress must survive')
        self.assertEqual(self.auth.read_bytes(), b'candidate changed auth')
        self.assertEqual(self.config.read_bytes(), b'candidate changed config')
        self.assert_failed_candidate_stopped()
        self.assertEqual(self.runner.calls.count(['systemctl', 'start', m.UNIT]), 1)
        backups = list(self.manager.p('/var/backups/market-watch').iterdir())
        self.assertEqual(len(backups), 1)
        self.assertEqual((backups[0] / 'var-lib/data/market-watch.db').read_bytes(), b'original sqlite bytes')
        self.assertEqual((backups[0] / 'var-lib/data/panel-auth.json').read_bytes(), auth)
        self.assertEqual((backups[0] / 'etc/config.yaml').read_bytes(), config)
        self.assertEqual(list(self.manager.p('/var/lib').glob('market-watch.failed-*')), [])

    def test_failed_upgrade_never_replays_candidate_accepted_outbox(self):
        self.database.unlink()
        self.manager.p(m.VAR + '/data/market-watch.db-wal').unlink()
        with closing(sqlite3.connect(self.database)) as db, db:
            db.executescript('''
                CREATE TABLE outbox(id TEXT PRIMARY KEY, payload TEXT NOT NULL,
                    status TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0,
                    next_at INTEGER NOT NULL, expires INTEGER NOT NULL,
                    last_error TEXT NOT NULL DEFAULT '');
                INSERT INTO outbox(id,payload,status,next_at,expires)
                    VALUES('notification-1','{}','pending',0,2000);
            ''')
        self.runner.fail_health = 1
        def accept():
            with closing(sqlite3.connect(self.database)) as db, db:
                db.execute("UPDATE outbox SET status='accepted',attempts=1")
        self.runner.mutate_on_start = accept
        with self.assertRaises(m.InstallError):
            self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        with closing(sqlite3.connect(self.database)) as db:
            self.assertEqual(db.execute('SELECT status,attempts FROM outbox').fetchall(), [('accepted', 1)])
            # Same eligibility predicate as Store.Due, with a fixed clock.
            self.assertEqual(db.execute("SELECT id FROM outbox WHERE status='pending' AND next_at<=? AND expires>?",
                                        (1000, 1000)).fetchall(), [])
        self.assert_failed_candidate_stopped()
        backups = list(self.manager.p('/var/backups/market-watch').iterdir())
        self.assertEqual(len(backups), 1)
        with closing(sqlite3.connect(backups[0] / 'var-lib/data/market-watch.db')) as db:
            self.assertEqual(db.execute('SELECT status,attempts FROM outbox').fetchall(), [('pending', 0)])

    def test_start_failure_stops_candidate_without_starting_another_version(self):
        def fail_start():
            raise m.InstallError('injected start failure')
        self.runner.mutate_on_start = fail_start
        with self.assertRaisesRegex(m.InstallError, '启动新版本.*服务已停止'):
            self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assert_failed_candidate_stopped()
        self.assertEqual(self.runner.calls.count(['systemctl', 'start', m.UNIT]), 1)

    def test_failed_stop_after_health_error_requires_manual_intervention(self):
        self.runner.fail_health = 1
        def fail_final_stop(args):
            if args == ['systemctl', 'stop', m.UNIT] and args in self.runner.calls:
                raise m.InstallError('injected stop failure')
            return self.runner(args)
        self.manager.runner = fail_final_stop
        with self.assertRaisesRegex(m.InstallError, '无法确认服务已停止'):
            self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assertEqual(self.runner.calls.count(['systemctl', 'start', m.UNIT]), 1)
        self.assertEqual(self.manager.read_marker()['version'], 'v0.9.1')

    def test_initial_stop_failure_prevents_backup_switch_and_start(self):
        def fail_stop(args):
            if args == ['systemctl', 'stop', m.UNIT]:
                raise m.InstallError('injected stop failure')
            return self.runner(args)
        self.manager.runner = fail_stop
        with patch.object(self.manager, 'snapshot') as snapshot:
            with self.assertRaisesRegex(m.InstallError, '无法确认服务已停止.*未切换版本'):
                self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
            snapshot.assert_not_called()
        self.manager.verify_layout(self.marker)
        self.assertEqual(self.manager.read_marker(), self.marker)
        self.assertNotIn(['systemctl', 'start', m.UNIT], self.runner.calls)

    def test_failed_switch_never_starts_service(self):
        with patch.object(self.manager, 'switch', side_effect=OSError('switch failed')):
            with self.assertRaisesRegex(m.InstallError, '切换版本.*服务已停止'):
                self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assertEqual(self.manager.p(m.BASE + '/current').readlink(), Path('releases/v0.9.0'))
        self.assertEqual(self.manager.read_marker(), self.marker)
        self.assertNotIn(['systemctl', 'start', m.UNIT], self.runner.calls)

    def test_marker_failure_after_switch_keeps_service_stopped(self):
        with patch.object(self.manager, 'write_marker', side_effect=OSError('read-only')):
            with self.assertRaisesRegex(m.InstallError, '安装标记.*服务已停止'):
                self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assertEqual(self.manager.p(m.BASE + '/current').readlink(), Path('releases/v0.9.1'))
        self.assertNotIn(['systemctl', 'start', m.UNIT], self.runner.calls)
        with self.assertRaises(m.InstallError):
            self.manager.verify_layout(self.manager.read_marker())

    def test_upgrade_rejects_auth_or_config_reset_even_when_candidate_is_healthy(self):
        for target in (self.auth, self.config):
            with self.subTest(target=target.name):
                # Use a fresh candidate version for each attempt; failed releases
                # are deliberately retained and may not be overwritten.
                if target == self.config:
                    candidate = self.root / 'candidate-next'
                    manifest = candidate_at(candidate, 'v0.9.2')
                    self.runner.version = 'v0.9.2'
                    version = 'v0.9.2'
                else:
                    candidate, manifest, version = self.candidate, self.manifest, 'v0.9.1'
                self.runner.mutate_on_start = lambda: target.write_bytes(b'candidate reset')
                with self.assertRaises(m.InstallError):
                    self.manager.upgrade(candidate, version, manifest)
                self.assertEqual(target.read_bytes(), b'candidate reset')
                self.assert_failed_candidate_stopped(version)
                self.assertFalse(any('--init-setup' in call for call in self.runner.calls))

    def test_uninstall_keeps_data_config_and_unrelated_service(self):
        unrelated = self.manager.p('/etc/systemd/system/market-watch.service')
        unrelated.write_text('unrelated user service\n')
        self.manager.uninstall()
        self.assertTrue(self.auth.exists())
        self.assertTrue(self.config.exists())
        self.assertFalse(self.manager.p(m.BASE).exists())
        self.assertEqual(unrelated.read_text(), 'unrelated user service\n')
        self.assertEqual(self.manager.read_marker()['status'], 'uninstalled')
        self.assertFalse(any('market-watch.service' in call for call in self.runner.calls))
        self.assertFalse(any(call[:2] == ['systemctl', 'restart'] for call in self.runner.calls))

    def test_purge_requires_exact_confirmation_before_stopping(self):
        with self.assertRaises(m.InstallError):
            self.manager.uninstall(purge=True, confirmation='yes')
        self.assertEqual(self.runner.calls, [])
        self.manager.uninstall(purge=True, confirmation='PURGE ' + self.marker['id'])
        self.assertFalse(self.manager.p(m.VAR).exists())
        self.assertFalse(self.manager.p(m.ETC).exists())
        self.assertTrue(self.manager.p('/var/backups/market-watch').exists())

    def test_unknown_code_file_prevents_recursive_uninstall(self):
        self.manager.p(m.BASE + '/unrelated').write_text('keep')
        with self.assertRaises(m.InstallError):
            self.manager.uninstall()
        self.assertEqual(self.runner.calls, [])
        self.assertTrue(self.auth.exists())

    def test_data_identity_mismatch_refuses_stop(self):
        identity = self.manager.p(m.VAR + '/.installer-id')
        identity.write_text('another-installation')
        identity.chmod(0o600)
        with self.assertRaises(m.InstallError):
            self.manager.uninstall()
        self.assertEqual(self.runner.calls, [])

    def test_first_install_reuses_tls_and_only_initializes_setup_once(self):
        fresh = self.root / 'fresh-root'
        fresh.mkdir()
        for name in ('opt', 'etc/nginx/conf.d', 'etc/systemd/system', 'var/lib', 'var/tmp'):
            (fresh / name).mkdir(parents=True, exist_ok=True, mode=0o755)
        for path in fresh.rglob('*'):
            if path.is_dir():
                path.chmod(0o755)
        commands = []
        def runner(args):
            commands.append(args)
            if args[0] == 'id':
                raise m.InstallError('new account')
            if '--version' in args:
                return 'v0.9.1\n'
            if '--init-setup' in args:
                setup = Path(args[args.index('--setup-file') + 1])
                setup.write_text(json.dumps({'version': 1, 'token': 'a' * 64}))
                setup.chmod(0o600)
            return ''
        manager = m.Manager(fresh, runner)
        cert = self.marker['certificate']
        with patch.object(manager, 'find_certificate', return_value=cert), patch.object(manager, 'check_http80') as check_http80, patch.object(manager, 'ensure_public_port'), patch.object(manager, 'show_setup'):
            result = manager.install(self.candidate, 'v0.9.1', self.manifest, 65535, '1.1.1.1')
            check_http80.assert_not_called()
            self.assertEqual(manager.read_marker(), result)
            self.assertFalse(manager.p(m.VAR + '/data/panel-auth.json').exists())
            self.assertEqual(sum('--init-setup' in args for args in commands), 1)
            self.assertEqual(result['public_port'], 65535)
            self.assertNotEqual(result['internal_port'], 65535)
            self.assertFalse(any('certonly' in args or 'venv' in args for args in commands))
            before = len(commands)
            with self.assertRaises(m.InstallError):
                manager.install(self.candidate, 'v0.9.1', self.manifest, 18723, '1.1.1.1')
            self.assertEqual(len(commands), before)
            self.assertEqual(manager.read_marker()['public_port'], 65535)

    def test_acme_failure_removes_only_project_configs_never_restarts_nginx(self):
        candidate = self.candidate
        # Call prepare_tls/rollback in the existing isolated filesystem without
        # contacting a CA or touching host services.
        def failed_run(args):
            self.runner.calls.append(args)
            if 'certonly' in args:
                raise m.InstallError('ACME unavailable')
            return ''
        self.manager.runner = failed_run
        self.manager.p(m.PROXY).unlink()
        self.manager.p('/etc/systemd/system/' + m.UNIT).unlink()
        unrelated = self.manager.p('/etc/nginx/conf.d/other.conf')
        unrelated.write_text('# do not touch\n')
        marker = dict(self.marker, public_port=18723)
        with patch.object(self.manager, 'find_certificate', return_value=None), patch.object(self.manager, 'check_http80') as check_http80:
            with self.assertRaises(m.InstallError):
                self.manager.prepare_tls(candidate, marker)
        check_http80.assert_called_once_with()
        self.assertTrue(self.manager.p(m.ACME_PROXY).exists())
        self.manager.rollback_install(marker, False)
        self.assertFalse(self.manager.p(m.ACME_PROXY).exists())
        self.assertEqual(unrelated.read_text(), '# do not touch\n')
        self.assertFalse(any(args[:2] == ['systemctl', 'restart'] for args in self.runner.calls))
        cert_command = next(args for args in self.runner.calls if 'certonly' in args)
        self.assertIn('--ip-address', cert_command)
        self.assertIn('shortlived', cert_command)

    def test_dependencies_do_not_upgrade_installed_nginx(self):
        commands = []
        def runner(args):
            commands.append(args)
            if args[0] == 'dpkg-query':
                return '' if args[-1] == 'python3-venv' else 'install ok installed'
            return ''
        self.manager.runner = runner
        self.manager.ensure_dependencies()
        install = next(args for args in commands if args[:2] == ['apt-get', 'install'])
        self.assertEqual(install[-1], 'python3-venv')
        self.assertNotIn('nginx', install)

    def test_backup_failure_leaves_target_stopped_without_changing_current(self):
        with patch.object(self.manager, 'snapshot', side_effect=OSError('disk full')):
            with self.assertRaisesRegex(m.InstallError, '停机备份.*服务已停止'):
                self.manager.upgrade(self.candidate, 'v0.9.1', self.manifest)
        self.assertEqual(self.manager.p(m.BASE + '/current').readlink(), Path('releases/v0.9.0'))
        self.assertEqual(self.runner.calls[-1], ['systemctl', 'stop', m.UNIT])
        self.assertNotIn(['systemctl', 'start', m.UNIT], self.runner.calls)
        self.assertEqual(self.database.read_bytes(), b'original sqlite bytes')

    def test_symlink_proxy_refused_without_stopping(self):
        proxy = self.manager.p(m.PROXY)
        proxy.unlink()
        other = self.root / 'other'
        other.write_text('unrelated')
        proxy.symlink_to(other)
        with self.assertRaises(m.InstallError):
            self.manager.uninstall()
        self.assertEqual(self.runner.calls, [])
        self.assertEqual(other.read_text(), 'unrelated')

    def test_backend_65535_is_available_and_persisted_not_plus_one(self):
        backend = self.manager.select_backend(65535)
        self.assertGreater(backend, 0)
        self.assertLess(backend, 65535)


if __name__ == '__main__':
    unittest.main()
