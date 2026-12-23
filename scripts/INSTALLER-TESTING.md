# Installer isolation and recovery notes

## Supported target

Debian/Ubuntu, systemd PID 1, Linux amd64 or arm64, Python >=3.9, root/sudo, curl.
No user services, firewall, SSH, Docker, npm or Go are changed/installed.
Install dependencies may run distro package maintainer scripts; existing Nginx
configuration is never replaced and the installer itself never restarts Nginx.

Root entry points download the entire **v0.10.2-tagged** manager before invoking
Python in isolated mode. If that tag is not public yet, they fail before changes.
The fixed repository is `yushengsheng/hanqingjiankong`; archive and checksum URLs
come only from a validated latest/tag GitHub release in that repository.
`--version v0.10.2` chooses a fixed release; otherwise latest must be stable semver.
The manager has no environment-based URL/root/runner/checksum override.
It calls system curl once per HTTPS hop and checks each destination before
connecting. A file size limit also applies to responses without Content-Length.
Only interrupted GitHub transfers are retried, up to three attempts in total.

## Local tests and real binaries

```
python3 -m unittest discover -s tests -p test_install_manager.py
python3 -O -m unittest discover -s tests -p test_install_manager.py
bash -n install.sh update.sh uninstall.sh
python3 scripts/package_release.py --version v0.10.2 --go /absolute/path/to/go --output /new/output/directory
```

The unittest lifecycle fixtures are synthetic and run **no** system commands.
Tests cover archive and checksum failures, port 65535, root identity checks,
unknown files, preservation of auth and configuration, stopped SQLite backups
including WAL, upgrade failures, keep-data uninstall and explicit purge.
A SQLite fixture records one accepted delivery during candidate startup and
then fails the health check. The live row must retain its accepted status and
attempt count of one. The pending row remains only in the stopped backup.
The tests also verify that a failed startup leaves the selected release in
place, that no other version starts, and that unexpected changes to auth or
configuration stop the service even after a successful health check.

The production-root health branch is exercised offline using parsed HTTP response
bytes: the backend requires both `X-Forwarded-Proto: https` and
`X-Real-IP: 127.0.0.1`; a missing identity header receives a 400 fixture, not a
fabricated healthy response. TLS sockets are mocked: this is contract regression
coverage, not a live backend, certificate or Nginx deployment test. Certificate reuse
must never call the HTTP80 probe; the issuance path must still call it.
Package verification uses real Go builds, embedded frontend freshness checks,
native `--version`/`--check`, ELF machine checks for both architectures, and the
same bounded archive extractor used by the installer. Cross-built arm64 is not
reported as runtime-tested on amd64.

## Parent namespace/chroot harness interface

Import `scripts/install_manager.py` using importlib. The injection point is
`Manager(root=Path('/isolated/prefix'), runner=callable)`; runner receives a list
of command arguments, returns stdout as text, and raises `InstallError` on a
nonzero result. Filesystem paths in command arguments point into root. Fixed
systemd unit names and users are unchanged. With a non-`/` root, `health` invokes
`runner(['installer-health', str(internal_port)])` after `systemctl is-active`.
An integrating runner must implement that with a real loopback HTTP probe in its
network namespace, not a fabricated response. `FakeRunner` in the tests is only
for deterministic state-machine tests, not deployment evidence.

For stronger testing, enter a fresh mount/network/PID namespace and chroot with
systemd installed, then import `Manager()` with root `/`; **only the namespace's**
root may be modified. Offline entry: `verify_checksums(archive, checksum_text,
archive.name)`, then `extract_release(archive, absent_candidate_path, version,
arch)`, then `manager.install(candidate, version, manifest, PORT, HOST)` or
`manager.upgrade(candidate, version, manifest)`. The public CLI intentionally has
no offline/bypass flags. Prefer preprovisioned test CA+cert lineage and a test CA
in that chroot trust store for deterministic TLS tests; never default production
to a self-signed certificate. Network-isolated certificate issuance should fail
and remove project ACME/proxy configs, not attempt to kill/replace port owners.
No `systemctl`, apt, ACME, Nginx reload or production installation was authorized
on the host outside an isolated namespace.

## Persistent layout and backups
The production health check verifies both the loopback HTTP application and the
actual Nginx HTTPS listener over loopback using ordinary CA/SAN validation. This
does not prove remote reachability through a user's firewall or cloud network.

* `/opt/market-watch/releases/<semver>`: root-owned read-only code and manifest.
* `/opt/market-watch/current`: relative symlink to exactly the marker version.
* `/etc/market-watch/install.json`: mode 0600 root installation identity/host/
  public port/internal port/version/binary hash/certificate paths; no setup token.
* `/etc/market-watch/config.yaml`: root:marketwatch 0640 base config, dry-run,
  empty watchlist and empty alerts. Application-managed state/auth/setup/SQLite
  live in `/var/lib/market-watch/data` (marketwatch-owned, mode 0700).
* `/var/lib/market-watch` itself and its `.installer-id`: root-owned boundaries.
* `/var/backups/market-watch/<UTC timestamp>-<random>/`: root-only complete
  `var-lib/`, `etc/` and token-free `backup.json`. Copy occurs after stopping only
  `market-watch-installer.service`; WAL/SHM and exact config/auth bytes included.
  Symlinks are copied as links, never followed. Backups preserve original file
  ownership; the enclosing directory is mode 0700. Backups contain secrets and
  need the same protection as live data. There is no automatic backup pruning.

Upgrade checks downloads, hashes, version and configuration before stopping the
service. A validation failure leaves the running service untouched. Once stopped,
the installer takes a full backup, switches `current`, records the selected
version and binary hash in the installation marker, then starts and checks the
new service. The marker identifies the selected files. It does not certify
service health.

Any failure during backup, switching or marker update leaves the service
stopped. A failed start, health check or auth/config comparison causes an
explicit stop. If the stop command fails, the installer reports that it cannot
confirm shutdown and requests immediate operator intervention. Check the
service state before retrying.

The installer never switches back to an earlier release or restarts it. It
leaves live configuration, credentials, databases and WAL files untouched on
failure. Review the selected version and marker, compare live files with the
protected backup and investigate the failure before restarting. If the marker
write failed, resolve the mismatch with `current` before further management
operations. Existing release directories cannot be overwritten. Keep the
selected release in place.

Review delivery records before any manual recovery. Restoring an earlier pending
snapshot could resend an alert that the new service already delivered.

Default uninstall removes only owned units, owned Nginx snippets and known code,
preserving `/var/lib/market-watch`, `/etc/market-watch` and stopped backups.
`--purge` additionally deletes dedicated live data/config only after exact
`PURGE <installation-id>` confirmation read from `/dev/tty`; backups remain.
Shared Nginx, Python, system packages, accounts, and shared certificate lineages
are not removed. Reinstall into retained data is intentionally refused: restore
manually after checking identities, do not silently reset credentials.

An unsuccessful first install removes project proxy/unit configs, but retains
code/config/data and package-manager effects for diagnosis; do not blindly run
install again or remove unknown directories. It never claims that apt/ACME
account creation can be transactionally undone.

## TLS and first password

Existing matching certificates are reused only after public SAN, expiry,
OpenSSL CA trust and key-pair checks. Certificate reuse does not probe, bind or
reserve HTTP80; an unrelated listener there is not an installation blocker (unless
HTTP80 itself was selected as the public HTTPS port). Existing renewal ownership
is not modified; its owner must reload Nginx after renewal. Otherwise only a
project-owned HTTP server_name/challenge location is created; a conflicting
server_name refuses automatic routing changes. Only this new-issuance path checks
HTTP80, which must be reachable and not owned by a non-Nginx process. HTTPS port
80 requires a preexisting usable certificate because a new ACME challenge needs
HTTP80. Automatic public-IP detection uses api.ipify.org;
if it fails the only retry instruction is `--host`.

Dedicated Certbot 5.10.0 venv and dedicated config/work/log directories are used
for new certificates. The renewal timer checks four times daily and reloads
Nginx after renewal; no shared lineage/hook is overwritten. Issuance, trust and
renewal remain network/CA dependent; synthetic tests are not issuance evidence.

A new installation initializes the setup link with `--init-setup`.
The one-time `https://HOST:PORT/#setup=TOKEN` link is written only to `/dev/tty`,
not stdout/logs/manifest. If no terminal exists, retrieve it from a terminal with
`sudo python3 /opt/market-watch/install_manager.py setup-url`. Upgrade never
calls setup initialization. No alert-consumer timer is installed: without a
configured notification destination, notification delivery is not available.
