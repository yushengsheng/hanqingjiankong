import importlib.util
import json
from pathlib import Path
import re
import shutil
import sys
import tarfile
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch


SPEC = importlib.util.spec_from_file_location('package_release', Path(__file__).parents[1] / 'scripts/package_release.py')
assert SPEC is not None and SPEC.loader is not None
release = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(release)


class PackageReleaseTests(unittest.TestCase):
    def test_entry_points_pin_the_application_release(self):
        root = release.ROOT
        source = (root / 'internal/app/app.go').read_text()
        tag = re.search(r'^var Version = "(v[0-9.]+)"$', source, re.MULTILINE).group(1)
        release.manager.validate_version(tag)
        url = f'https://raw.githubusercontent.com/{release.manager.REPO}/{tag}/scripts/install_manager.py'
        for name, action in [('install', 'install'), ('update', 'upgrade'), ('uninstall', 'uninstall')]:
            wrapper = (root / (name + '.sh')).read_text()
            self.assertIn(url, wrapper)
            self.assertIn(f'python3 -I "$tmp" {action} ', wrapper)
        self.assertIn('Version=' + tag + '-dev', (root / 'scripts/dev.sh').read_text())

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.output = Path(directory.name) / 'out'

    def build(self, truncated=False):
        checked = []

        def command(args, env=None):
            if '--config' in args:
                checked.append(args[0].name)
            if '-o' not in args:
                return
            binary = args[args.index('-o') + 1]
            arch = env['GOARCH']
            header = b'\x7fELF\x02\x01' + bytes(12)
            machine = {'amd64': 62, 'arm64': 183}[arch]
            if not truncated or arch != 'arm64':
                header += machine.to_bytes(2, 'little') + bytes(2 * 1024 * 1024)
            binary.write_bytes(header)

        argv = ['package_release', '--version', 'v0.9.1', '--go', sys.executable, '--output', str(self.output)]
        with patch.object(sys, 'argv', argv), patch.object(release, 'command', command), \
                patch.object(release.subprocess, 'check_output', return_value='v0.9.1') as version, patch('builtins.print'):
            release.main()
        return [call.args[0][0].name for call in version.call_args_list], checked

    def test_only_execute_linux_binaries_on_matching_linux_host(self):
        for system, machine, expected in (
                ('Darwin', 'x86_64', []),
                ('Darwin', 'arm64', []),
                ('Linux', 'x86_64', ['market-watch-amd64']),
                ('Linux', 'aarch64', ['market-watch-arm64'])):
            self.output = self.output.with_name(system + '-' + machine)
            host = SimpleNamespace(sysname=system, machine=machine)
            with self.subTest(host=host), patch.object(release.os, 'uname', return_value=host):
                self.assertEqual(self.build(), (expected, expected))

    def test_bounded_reads_and_reproducible_assets(self):
        original = Path.open
        first_read = {}

        def checked_open(path, mode='r', *args, **kwargs):
            stream = original(path, mode, *args, **kwargs)
            if mode == 'rb' and path.name in ('market-watch-amd64', 'market-watch-arm64'):
                read = stream.read

                def checked_read(size=-1):
                    self.assertGreater(size, 0)
                    self.assertLessEqual(size, 1024 * 1024)
                    first_read.setdefault(path.name, size)
                    return read(size)

                stream.read = checked_read
            return stream

        with patch.object(Path, 'open', checked_open):
            self.build()
        self.assertEqual(first_read, {'market-watch-amd64': 20, 'market-watch-arm64': 20})
        first = self.output
        self.output = first.with_name('repeat')
        self.build()
        self.assertEqual((first / 'SHA256SUMS').read_bytes(), (self.output / 'SHA256SUMS').read_bytes())
        for arch in ('amd64', 'arm64'):
            archive = first / f'market-watch-v0.9.1-linux-{arch}.tar.gz'
            self.assertEqual(archive.read_bytes(), (self.output / archive.name).read_bytes())
            with tarfile.open(archive) as tar:
                self.assertEqual(tar.getnames(), sorted(release.manager.PAYLOAD | {release.manager.MANIFEST}))
                manifest = json.load(tar.extractfile(release.manager.MANIFEST))
                self.assertEqual(manifest['arch'], arch)
                for entry in tar:
                    self.assertEqual((entry.uid, entry.gid, entry.mtime), (0, 0, 0))
                    self.assertEqual(entry.mode, 0o555 if entry.name == 'bin/market-watch' else 0o444)

    def test_truncated_second_architecture_publishes_nothing(self):
        with self.assertRaisesRegex(RuntimeError, 'ELF'):
            self.build(truncated=True)
        self.assertEqual(list(self.output.iterdir()), [])

    def test_source_change_after_hashing_rejected_before_publication(self):
        digest = release.manager.digest

        def changed(path):
            result = digest(path)
            if path.name == 'market-watch-amd64':
                path.write_bytes(b'changed')
            return result

        with patch.object(release.manager, 'digest', changed), self.assertRaises(release.manager.InstallError):
            self.build()
        self.assertEqual(list(self.output.iterdir()), [])

    def test_late_output_collision_preserves_existing_files(self):
        original = shutil.copyfileobj
        other = self.output / 'market-watch-v0.9.1-linux-arm64.tar.gz'

        def collide(source, target, *args, **kwargs):
            if Path(target.name).parent == self.output:
                other.write_bytes(b'existing')
            return original(source, target, *args, **kwargs)

        with patch.object(shutil, 'copyfileobj', collide), self.assertRaises(FileExistsError):
            self.build()
        self.assertEqual(list(self.output.iterdir()), [other])
        self.assertEqual(other.read_bytes(), b'existing')
