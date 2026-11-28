#!/usr/bin/env python3
"""Build fixed allowlisted Linux release assets (build host only; never installer).

Example: python3 scripts/package_release.py --version v0.9.0 --go /path/to/go --output /path/to/releases
"""
import argparse
import gzip
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import struct
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('install_manager', ROOT / 'scripts/install_manager.py')
assert spec is not None and spec.loader is not None
manager = importlib.util.module_from_spec(spec)
spec.loader.exec_module(manager)


def command(args, env=None):
    subprocess.run([str(x) for x in args], cwd=ROOT, env=env, check=True)


def package(version, architecture, binary, destination):
    data = {'bin/market-watch': Path(binary).read_bytes(),
            'config.default.yaml': (ROOT / 'deploy/config.default.yaml').read_bytes()}
    for name in manager.PAYLOAD - set(data):
        data[name] = (ROOT / name).read_bytes()
    # This is an allowlist, not `tar repository`; secrets/configs/data/git cannot enter.
    manifest = {'schema': 1, 'version': version, 'os': 'linux', 'arch': architecture,
                'files': {name: hashlib.sha256(value).hexdigest() for name, value in sorted(data.items())}}
    data['release.json'] = (json.dumps(manifest, sort_keys=True, indent=2) + '\n').encode()
    output = Path(destination) / f'market-watch-{version}-linux-{architecture}.tar.gz'
    with output.open('xb') as raw, gzip.GzipFile(filename='', mode='wb', fileobj=raw, mtime=0) as zipped, tarfile.open(fileobj=zipped, mode='w', format=tarfile.USTAR_FORMAT) as tar:
        for name, content in sorted(data.items()):
            info = tarfile.TarInfo(name)
            info.size = len(content)
            info.mode = 0o555 if name == 'bin/market-watch' else 0o444
            info.mtime = 0
            info.uid = info.gid = 0
            info.uname = info.gname = 'root'
            tar.addfile(info, io.BytesIO(content))
    # Exercise the exact installer bounded parser on the real packaged artifact.
    with tempfile.TemporaryDirectory(prefix='market-watch-package-check-') as directory:
        manager.extract_release(output, Path(directory) / 'candidate', version, architecture)
    return output


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--version', required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--go', default=shutil.which('go'))
    parser.add_argument('--arch', action='append', choices=('amd64', 'arm64'), help='Default: both required release architectures')
    args = parser.parse_args()
    manager.validate_version(args.version)
    if not args.go or not Path(args.go).is_file():
        parser.error('build host requires an explicit installed Go compiler (--go); installer never compiles')
    command([sys.executable, ROOT / 'scripts/build_frontend.py', '--check'])
    args.output.mkdir(parents=True, exist_ok=True)
    architectures = sorted(set(args.arch or ('amd64', 'arm64')))
    names = [f'market-watch-{args.version}-linux-{arch}.tar.gz' for arch in architectures] + ['SHA256SUMS']
    if any((args.output / name).exists() for name in names):
        raise RuntimeError('release assets already exist; choose a clean output directory')
    artifacts = []
    with tempfile.TemporaryDirectory(prefix='market-watch-build-') as directory:
        staged = Path(directory) / 'assets'
        staged.mkdir()
        for arch in architectures:
            binary = Path(directory) / ('market-watch-' + arch)
            env = dict(os.environ, CGO_ENABLED='0', GOOS='linux', GOARCH=arch)
            command([args.go, 'build', '-trimpath', '-buildvcs=false',
                     '-ldflags=-s -w -X marketwatch/internal/app.Version=' + args.version,
                     '-o', binary, './cmd/market-watch'], env)
            header = binary.read_bytes()[:20]
            if header[:6] != b'\x7fELF\x02\x01' or struct.unpack('<H', header[18:20])[0] != {'amd64': 62, 'arm64': 183}[arch]:
                raise RuntimeError('compiled ELF architecture mismatch')
            if arch == 'amd64' and os.uname().machine == 'x86_64' or arch == 'arm64' and os.uname().machine == 'aarch64':
                reported = subprocess.check_output([binary, '--version'], text=True).strip()
                if reported != args.version:
                    raise RuntimeError('binary version mismatch')
                command([binary, '--config', ROOT / 'deploy/config.default.yaml', '--check'])
            artifacts.append(package(args.version, arch, binary, staged))
        sums = staged / 'SHA256SUMS'
        sums.write_text(''.join(manager.digest(path) + '  ' + path.name + '\n' for path in artifacts))
        for artifact in artifacts:
            manager.verify_checksums(artifact, sums.read_text(), artifact.name)
        # Nothing is published to output until every architecture has passed.
        for source in [*artifacts, sums]:
            target = args.output / source.name
            with target.open('xb') as out, source.open('rb') as incoming:
                shutil.copyfileobj(incoming, out)
            print(target)


if __name__ == '__main__':
    main()
