# Deployment

The foreground service targets Debian Linux, a dedicated non-root account and
local disk. Default HTTP is local-only. Explicit direct HTTPS supports a single
operator over a private network/VPN; see the configuration below.
Do not use network filesystems for the
SQLite/data directory or share it across hosts.

Build with Go 1.25+, GCC and Node.js 24/npm. Build frontend assets first:

```sh
npm --prefix web ci
npm --prefix web run check
npm --prefix web run build
go build -o ./bin/remotedeck ./cmd/remotedeck
```

The generated internal/webui/dist directory is ignored by Git but required by
Go embed, including for tests. The binary embeds those assets and needs no Node
runtime or external files to serve the UI. Run:

```sh
./bin/remotedeck -addr 127.0.0.1:8080 -data-dir ./data
```

The service rejects root execution, non-loopback HTTP addresses, symlink data paths,
directories not owned by the service user or not mode 0700, and unsafe existing
database/lock files. A missing directory is created with mode 0700. It holds a
Linux flock until workers and storage are closed. A second instance using that
directory fails startup. Do not delete or replace the lock file while running.

Startup loads or creates `auth.token` after taking the instance lock and before
opening SQLite. TLS configuration is validated before touching storage. The
service then migrates SQLite, opens the configured listener and
reconciles interrupted jobs before serving HTTP or starting the worker. Log
files, SQLite and its WAL/SHM sidecars are private to the service user.

Open the printed loopback address in a browser and log in with the private token.
Browser sessions expire after 8 hours and disappear on restart. CLI requests use
`Authorization: Bearer <token>`. Use the stdin-header
curl example in README; do not put credentials in URLs, shell history, command-line
arguments or logs. The token is not printed at startup. Existing data directories
without a token get a new one automatically; database contents are unchanged.

The token persists across restarts. For rotation, stop the service, replace
`auth.token` with a fresh cryptographically generated 64-character lowercase hex
token (optional final LF), owned by the same user with mode 0600, then restart.
Alternatively, securely archive the old token outside the data directory while
stopped, leaving the path absent so startup generates a new one. Old operator
credentials cease working after restart, which also revokes browser sessions.
Browser logout revokes one session online; operator rotation remains offline,
with no automatic operator-token expiry.
If token creation is interrupted or the file is malformed, startup fails rather
than overwriting it; repair/rotate it while stopped. Restore mode 0600 if only
permissions were changed. Backups contain the raw credential and need protection.

SIGINT/SIGTERM shutdown: stop taking HTTP requests, cancel active execution and its
process group, persist its outcome, join the worker and close the database before
releasing the instance lock. Queue entries remain persisted for the next start.
HTTP reads/writes and header/idle waits have bounded timeouts. If a worker fails
to claim or persist an outcome, the entire service shuts down with a nonzero exit.

Backups require stopping the service and copying the whole data directory,
including SQLite WAL sidecars and logs. Restoring a running-job row does not mean
its original process exists or is safe to rerun.

A systemd unit and service-level fault tests are provided below. Managed
VPN/certificate provisioning remains external. Foreground execution alone still
has no hard-crash descendant-cleanup guarantee.

Local validation includes real HTTP traffic across a graceful restart and a
SIGKILL helper test for startup database reconciliation and lock release. That
helper intentionally launches no job child; it does not validate crash cleanup
of descendants. Separate opt-in systemd tests now exercise actual long-running
fixtures and escaped process groups as described below. Default mode retains
fixed uname; the sandbox profile also enables the fixed SHA-256 benchmark.

## Direct HTTPS access

Use a dedicated hostname and a certificate whose SAN covers that hostname (or an
IP SAN for an IP origin). The browser and CLI must trust its issuer. Provision a
complete PEM certificate chain and unencrypted PEM private key separately; the
service does not obtain or renew certificates. Keep the key outside the data/task
directory, owned by the service account, mode 0600, with one link and no symlink.
Parent directories must be controlled by trusted administrators. Shared service
identity remains a trust boundary even when files live in separate directories.

Example (replace the private address, hostname and paths with your deployment):

```sh
./bin/remotedeck \
  -addr 192.168.1.10:8443 \
  -origin https://deck.example.com:8443 \
  -tls-cert /srv/remotedeck-tls/fullchain.pem \
  -tls-key /srv/remotedeck-tls/key.pem \
  -data-dir /srv/remotedeck/data
```

All three TLS options are required together. `-origin` is the exact URL origin:
lowercase hostname, optional non-default port, no trailing slash, credentials,
query or fragment. Omit `:443` for HTTPS's default port. The certificate must be
currently valid and cover the origin host. Bad options/key/certificate fail
before storage migration, job reconciliation or listener startup. The configured
origin may differ from the bind IP/port for private routing or TCP passthrough,
but HTTP Host and actual TLS must match it exactly. Neither forwarded headers
nor a TLS-terminating proxy are trusted. The listener supports IPv4 only.

Resolve the hostname to the server's private/VPN address on client devices.
Restrict ingress with the host/network firewall to intended clients; this step
does not install a VPN, modify DNS/firewalls or expose a port. Use the printed
`origin` URL on desktop or phone, verify a trusted connection, then enter the
operator token obtained through a trusted channel. Do not bypass certificate
warnings or use `curl -k`; private CAs can be supplied to curl via `--cacert`.
The existing stdin-header helper works with the HTTPS API URL.

The service uses TLS 1.2 or newer and opens no plaintext redirect listener.
HTTPS cookies are Secure/HttpOnly/SameSite=Strict with `__Host-` prefix, Path=/,
and no Domain. Use a dedicated host with no untrusted services on other ports:
cookies still have no port isolation. HTTP and HTTPS use different cookie names.
Do not change this dedicated host back to HTTP while HTTPS sessions are active.

Certificate/key contents are loaded once at startup. Renew before expiry and
restart to load the replacement, which revokes browser sessions and reconciles
interrupted jobs. Chain trust is verified by clients, not by the server's startup
check. No automated ACME, hot reload, HSTS policy, multi-user identity or public
Internet hardening is claimed. Login throttling is global (10 burst, 1/second);
a hostile caller can temporarily consume it, so network access controls matter.
Existing sessions and bearer API calls do not use that login bucket.

Validation uses real TLS sockets with a test CA and strict client certificate
verification, plus browser HTTP/HTTPS desktop/mobile flows. Browser fixtures use
an isolated self-signed certificate and allow it only in test contexts; Go tests
separately prove unknown issuers and obsolete TLS are rejected. No real external
client, DNS, VPN or production certificate was exercised in this milestone.

## systemd service

The supplied [unit](../deploy/systemd/remotedeck.service) is for a system manager
on Debian with cgroup v2 and a dedicated `remotedeck` account. It starts loopback
HTTP by default. Installing it is an administrator action; the development tests
do not install/enable this service or modify host users, firewall or DNS.

Build the binary as above. On the deployment host, create the dedicated account
if absent, then install the reviewed binary and unit:

```sh
sudo useradd --system --user-group --home-dir /var/lib/remotedeck \
  --no-create-home --shell /usr/sbin/nologin remotedeck
sudo install -o root -g root -m 0755 ./bin/remotedeck /usr/local/bin/remotedeck
sudo install -o root -g root -m 0644 deploy/systemd/remotedeck.service \
  /etc/systemd/system/remotedeck.service
sudo systemd-analyze verify /etc/systemd/system/remotedeck.service
sudo systemctl daemon-reload
sudo systemctl enable --now remotedeck.service
sudo systemctl status remotedeck.service
sudo journalctl -u remotedeck.service
```

`StateDirectory=remotedeck` creates `/var/lib/remotedeck` with mode 0700 and the
service account as owner; this is the database/log/token location. The umask is
0077. The root-owned executable and unit must not be writable by task processes.
This is a fresh deployment: it does not migrate an existing `./data` directory.
Stop and back up an existing deployment before separately planning data ownership
changes. Never run two copies against the same data directory.

The unit gives the main Go process SIGTERM so it can cancel execution and persist
an outcome. `KillMode=mixed` then kills any remaining cgroup members after the
main process exits, or after the 15-second stop timeout. This includes descendants
that call setsid; it does not depend on their process-group ID. `Restart=on-failure`
restarts after 2 seconds, with at most 5 starts per 60 seconds. Explicit `systemctl
stop` does not restart. After a start-limit failure, investigate logs and repair
the cause before using `systemctl reset-failed remotedeck` and starting it again.
`Type=exec` confirms executable startup, not HTTP readiness: check the structured
`service listening` log and an authenticated API request for application readiness.

For HTTPS, first provision the certificate/key as described above, then use
`sudo systemctl edit remotedeck` to override ExecStart (example values only):

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/remotedeck -addr 192.168.1.10:8443 -origin https://deck.example.com:8443 -tls-cert /etc/remotedeck-tls/fullchain.pem -tls-key /etc/remotedeck-tls/key.pem -data-dir /var/lib/remotedeck
```

Keep TLS material outside home directories and private temporary directories:
`ProtectHome` and `PrivateTmp` intentionally hide those locations. The key must
still be service-owned, mode 0600, regular and non-symlinked. After checking the
drop-in and certificate permissions, restart the service to load them. Do not put
tokens in environment variables or ExecStart; retrieve `auth.token` through a
trusted administrative channel. Restart revokes browser sessions.

Hardening includes NoNewPrivileges, empty capabilities, a read-only system with
the managed state directory writable, private devices/tmp, protected home/cgroup/
kernel paths and TasksMax=128. These settings suit the fixed uname provider; new
providers need their own access/resource review. No writable cgroup delegation
or per-job unit is configured by default. A job that escapes its process group
can remain until the whole service stops in that mode. The optional task-cgroup
mode below closes that lifecycle gap; optional Bubblewrap isolation further
restricts task access to credentials.

### Fault-test evidence and limits

Run the opt-in test as a normal user with an active user manager and cgroup v2:

```sh
REMOTEDECK_SYSTEMD_TEST=1 go test ./internal/service \
  -run '^TestSystemdLifecycle$' -count=1 -v -timeout=120s
```

The test creates uniquely named `remotedeck-test-*` transient user services from
the shipped lifecycle settings, uses private temporary data, and stops its own
units on cleanup. It submits via the real API/worker, substituting a test-only
executor that invokes the real runner with a long-lived child and a setsid
leaf. It checks PID/start-time identities, actual cgroup membership and final
cgroup emptiness. The crash case verifies old descendants have stopped before the
new helper opens SQLite, then checks the interrupted job failed without a retry
and the queued job executes. Normal stop records cancellation; ignored SIGTERM
hits the stop timeout and is reconciled as an uncertain failure.

These cases passed on Debian/systemd 257.13/cgroup v2. They establish lifecycle
behavior for processes staying in the service cgroup, not malicious sandbox
containment or recovery of external side effects. The full system unit's account,
filesystem namespaces and installation were not exercised; only unit syntax and
the lifecycle policy were verified. Opt-in tests skip in ordinary CI unless an
appropriate manager is explicitly provided. Identity separation, power-loss tests
and real deployment acceptance remain future work. Task-cgroup tests below extend
the service-level evidence.

References: [systemd kill policy](https://www.freedesktop.org/software/systemd/man/latest/systemd.kill.html),
[service lifecycle](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html),
[execution environment](https://www.freedesktop.org/software/systemd/man/latest/systemd.exec.html).

## Optional per-task cgroups

Use `-task-cgroups` only inside a dedicated systemd service with a delegated
cgroup v2 subtree. Startup tests writable cgroups, atomic process placement and
the cgroup.kill interface with `/usr/bin/true`; unsupported kernel/permissions
fail before SQLite opens. The API does not expose this option to callers.
No resource controllers are enabled by the application. Existing service-level
TasksMax still covers the subtree; this is not a per-job resource quota.

The [optional drop-in](../deploy/systemd/task-cgroups.conf) sets `Delegate=yes`
and `ProtectControlGroups=no`. It deliberately does not replace ExecStart, so it
cannot erase an existing HTTPS configuration. Installation needs administrator
review and is not performed by development tests:

```sh
sudo install -d -m 0755 /etc/systemd/system/remotedeck.service.d
sudo install -o root -g root -m 0644 deploy/systemd/task-cgroups.conf \
  /etc/systemd/system/remotedeck.service.d/task-cgroups.conf
sudo systemctl edit remotedeck.service
```

In the editor, reset and restate the existing ExecStart with `-task-cgroups`
appended. Preserve the deployment's address, data directory and TLS arguments.
For the default loopback deployment only:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/remotedeck -addr 127.0.0.1:8080 -data-dir /var/lib/remotedeck -task-cgroups
```

After reviewing the complete effective configuration, run daemon-reload and
restart, then check the service log and an authenticated request. Keep the data
directory unchanged so startup can identify its existing task subtree. Do not
move processes or remove cgroups manually while the service is active. This
configuration has been exercised via temporary delegated user services, not a
privileged system-unit installation. Administrator-owned configuration and the
existing service account remain part of deployment acceptance.

Each task is born in `remotedeck-<data-directory-digest>/job-<id>` beneath the
service cgroup. On completion, failure, timeout or cancellation, descendants are
killed and the group must empty and be removed before another queued task starts.
A placement or cleanup failure marks the task failed and shuts down the worker
and service. Startup cleans known stale job groups before reconciling database
rows. Unexpected nested/foreign groups or cleanup failures keep startup closed;
inspect and repair them while stopped, or let the service manager remove the
entire old unit cgroup. Do not disable task-cgroup mode merely to bypass a failure
while old tasks might still be alive.

This does not isolate credentials. Task processes still run as the service UID;
only trusted fixed tasks remain enabled. The offline sandbox below adds
restricted workspaces and namespace access isolation; provider-specific policies
are still required before additional benchmark/Codex providers. Neither default
mode nor this option permits arbitrary shell commands through the API.

Validation commands:

```sh
REMOTEDECK_SYSTEMD_TEST=1 go test ./internal/service \
  -run '^TestTaskCgroupLifecycle$' -count=1 -v -timeout=90s
REMOTEDECK_SYSTEMD_TEST=1 go test ./internal/service \
  -run '^TestSystemdLifecycle$/^task-cgroup-crash$' -count=1 -v -timeout=60s
```

The first test runs real API/worker/runner paths within a temporary delegated
user service: successful/nonzero exit, timeout, cancellation, subsequent job
execution, stale startup cleanup and foreign/nested-group refusal. A real nested
cgroup forces cleanup failure and proves the next queued job is not claimed.
The second verifies whole-service crash/restart with tasks in nested cgroups,
including cleanup before the replacement service opens its database. These are
explicit opt-in tests; ordinary test runs report them skipped.

## Offline task sandbox

Bubblewrap is an optional OS runtime dependency, explicitly approved for this
profile. This host already provides `/usr/bin/bwrap` 0.12.0; no package was
installed by development work. On another Debian host, an administrator must
install the `bubblewrap` package and permit unprivileged user namespaces.
The actual startup probe determines compatibility; unsupported options or denied
namespaces fail closed. Do not use a setuid workaround or remove isolation flags.
Python 3 is needed only for the opt-in fault tests. Production tasks use uname
and sha256sum from Debian coreutils, already present on this development host.

First configure the task-cgroup drop-in above. Then install
[task-sandbox.conf](../deploy/systemd/task-sandbox.conf) alongside it; its extra
StateDirectory creates `/var/lib/remotedeck-workspaces` with the existing private
mode and ownership and makes it writable under ProtectSystem=strict. Preserve
NoNewPrivileges and the empty capability sets. Do not add a RestrictNamespaces
policy that blocks the required namespaces.

For the default loopback deployment, the reviewed ExecStart override becomes:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/remotedeck -addr 127.0.0.1:8080 -data-dir /var/lib/remotedeck -task-cgroups -task-sandbox -workspace-dir /var/lib/remotedeck-workspaces
```

For HTTPS, retain the existing address, origin and TLS flags in that command.
Keep the data path unchanged and place TLS files outside workspace/runtime trees.
The workspace and data roots must be disjoint, canonical and owned mode 0700.
Runtime trees `/usr/bin`, `/usr/lib` and optional `/usr/lib64` must contain only
trusted public runtime content; do not place secrets or host sockets there.
Only the current job directory is mounted at `/work`. Results remain at
`<workspace-root>/<job-id>` and need disk monitoring; there is no cleanup policy
or artifact-download API yet. Never automatically follow task-created symlinks.

A missing Bubblewrap binary, unsupported namespace/flag or failed cgroup probe
refuses startup before authentication/database initialization and listening.
At task launch, failures produce failed jobs and never run the executable outside
the sandbox. A supervision/preparation failure stops the queue. Inspect the
bounded startup diagnostic or task log; do not disable the profile to bypass an
isolation error. The offline profile intentionally cannot contact package
registries, Codex services, host TCP listeners or host Unix sockets.

Validation (run from the repository on a host with a user systemd manager):

```sh
REMOTEDECK_SYSTEMD_TEST=1 go test -race ./internal/service \
  -run '^TestSandboxLifecycle$' -count=1 -v -timeout=90s
REMOTEDECK_SYSTEMD_TEST=1 go test -race ./internal/service \
  -run '^TestSystemdLifecycle$/^sandbox-crash$' -count=1 -v -timeout=60s
```

These use temporary non-root user units with delegated cgroups; the sandbox test
also uses NoNewPrivileges. The failure fixture prohibits `unshare` using systemd's
syscall filter. No privileged production unit was installed or exposed during
development. Full system-unit hardening, account provisioning, filesystem paths
and real remote-device acceptance remain deployment work. Tasks retain the same
host UID; this is namespace access isolation, not separate OS accounts.

## First benchmark

The sandbox profile automatically advertises `sha256-benchmark` through
`GET /api/v1/task-types`. `/usr/bin/sha256sum` must be available in the trusted
runtime tree; it is part of Debian coreutils, as is the existing uname task.
No new Go library or OS package was installed for this step. Submit the JSON in
[the benchmark API contract](api.md#benchmark-tasks-and-results) with the same
bearer/session authentication as other tasks, then read job logs and `/results`.
The browser task selector also offers SHA-256 基准 when the sandbox catalog is
available. Set input size, repeat count and total timeout; the details panel shows
saved trial records and raw logs. Default mode offers system-info only. Reloading
the page restores the session and history; select a job to read persisted results.

Each trial creates one workspace under the configured root, named by the result's
execution_id. Result checkpoints stay in the private data directory and are
included in its backup requirements. Do not manually overwrite or remove result
files while the service is running. No retention policy is implemented. The
benchmark measures wall-clock time including sandbox startup and stdin delivery;
other host activity affects measurements, and no production performance claim
is made from fault-test timing.

The sandbox lifecycle test now submits a real three-trial SHA-256 job through
HTTP, verifies each digest/log range and reopens the service to read the same
result. To exercise an interrupted benchmark checkpoint and process cleanup:

```sh
REMOTEDECK_SYSTEMD_TEST=1 go test -race ./internal/service \
  -run '^TestSystemdLifecycle$/^benchmark-crash$' -count=1 -v -timeout=60s
```

The crash fixture substitutes a test-only long-running process for the registered
hash executable; it verifies real API/worker/runner checkpoint ordering and
restart recovery, not MP-SPDZ performance. Existing MP-SPDZ research directories
were only inspected, never modified or run. Their multi-party networking and
writable program/data directories need a separately approved profile.

## Browser benchmark acceptance

Build frontend assets before the Go binary as usual. Default browser tests cover
catalog failures, integer form constraints, result availability/corruption/crash
states, literal error rendering, stale selection responses, session expiry and
HTTP/HTTPS desktop/mobile layouts. These state tests use explicit response fixtures;
they do not substitute for real workload execution.

For a real browser → API → sandbox → results check on a host with a delegated
user systemd manager, Bubblewrap and installed Playwright Chromium:

```sh
REMOTEDECK_BIN=/absolute/path/to/remotedeck REMOTEDECK_BROWSER_SANDBOX=1 \
  npm --prefix web run test:e2e -- --grep 'real sandbox benchmark'
```

The opt-in fixture creates uniquely named temporary non-root user services with
Delegate=yes, NoNewPrivileges and mixed kill mode, and stops them after testing.
It submits three actual SHA-256 trials using the form and checks records/raw output
again after a browser reload. It runs in all four HTTP/HTTPS desktop/mobile projects.
No production unit installation, public exposure or real mobile device is implied.
If Playwright browsers use a non-default cache, set PLAYWRIGHT_BROWSERS_PATH to its
existing location. Test TLS certificates are trusted only within the test context.
