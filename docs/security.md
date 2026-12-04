# Security model

Status: operator bearer authentication, browser sessions and optional direct TLS.
See progress for implementation and test evidence.

The service trusts its OS identity and anyone possessing its operator token.
Other callers must authenticate. HTTP binds only to `127.0.0.1`. Non-loopback
IPv4 requires explicit HTTPS origin, certificate and private key. The intended
remote scope is one operator on a private network/VPN with restricted ingress.
Exact origin/transport/Host checks, cross-origin/Fetch Metadata rejection and strict JSON POSTs are additional
barriers in addition to bearer authentication.

## Operator token

Startup, while holding the instance lock, creates `auth.token` if absent using
32 cryptographically random bytes encoded as lowercase hex. The file is created
exclusively with mode 0600; file and directory are synced before startup proceeds.
An existing token must be a regular file owned by the service user with mode 0600,
one hard link, and exactly 64 hex characters (optional final LF). Symlinks, FIFOs,
directories, oversized/malformed contents and unsafe permissions fail startup.
Failed or partial creation is not silently overwritten on the next start.

Bearer requests are checked before application body/job/log access. The verifier
retains a SHA-256 digest and compares fixed-size digests
with `crypto/subtle.ConstantTimeCompare`. Credentials are never intentionally
logged or returned by the API. URL/body/operator-token cookies are not credential
sources; browser cookies instead hold a separate, revocable session identifier.
The bearer header format follows [RFC 6750 section 2.1](https://www.rfc-editor.org/rfc/rfc6750#section-2.1);
this local credential is not an OAuth server or a claim of full OAuth compliance.

The token has full API authority, no automatic expiry and no individual user
attribution or roles. It is loaded once at startup; changing the file does not
revoke a running service's in-memory credential. See deployment for rotation.
The raw credential is stored locally and travels over loopback HTTP or direct
TLS. Network HTTP and TLS-terminating proxies are not supported. Unsandboxed
processes running as the service OS user remain trusted. Optional task namespaces
restrict access from sandboxed tasks as described below.

## Browser sessions and CSRF

Login requires the bearer header and exact configured Origin. It issues separate
random 256-bit session and CSRF tokens; only a hash of the session ID is used as
the map key. The bounded map permits 64 sessions, each with an absolute 8-hour
expiry. Logout deletes the entry; reauthentication rotates it; restart revokes all.
No browser sessions are persisted in SQLite.

Cookies are HttpOnly, SameSite=Strict and host-only. Loopback HTTP uses
`remotedeck_session` scoped to /api/v1 without Secure. HTTPS uses
`__Host-remotedeck_session`, Secure and Path=/; this prefix blocks insecure or
subdomain-set cookies with that name in conforming browsers. Only the cookie name
for the actual transport is accepted, including for logout. Cookie writes
require exact Origin plus a matching CSRF header. Session-info GET restores the
CSRF token on reload. Operator tokens are cleared after login attempts and never
saved in localStorage/sessionStorage. Invalid explicit bearer headers cannot fall
back to cookies. Job data and log output are rendered as text, never HTML.

Host validation includes the configured origin port; cross-origin and same-site requests
are rejected. The console has restrictive CSP, frame-ancestors 'none', no-referrer,
nosniff and no-store. No third-party assets/scripts load. The CSRF approach follows
[OWASP's synchronizer-token guidance](https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html).

Cookies are not isolated by TCP port. Another untrusted service on 127.0.0.1 can
receive host cookies if a browser visits a matching path there; Origin/CSRF checks
do not fix that browser limitation. This local console assumes trusted loopback
services. HTTPS also requires a dedicated host without untrusted sibling-port
services. Login has a process-wide 10-attempt burst and one-attempt/second refill,
returning 429 on exhaustion. Its fixed memory avoids attacker-driven IP maps; it
also allows a hostile client to delay other logins. It does not rate-limit TLS
handshakes or existing authenticated API use and is not Internet DoS protection.
Multi-user identity is not implemented. Logout does not roll back requests
that were already authorized and in flight.

Default mode exposes `/usr/bin/uname -a`; sandbox mode also exposes the fixed
SHA-256 benchmark. Use absolute executable paths,
explicit arguments and `os/exec`, never a shell. Use a minimal environment
(`PATH=/usr/bin:/bin`, `LANG=C`) instead of inheriting credentials. The service
controls the working directory. A later provider must validate all parameters
and restrict repositories and paths before it is registered.
Without `-task-sandbox`, tasks run as the service identity and use the data directory as cwd;
the fixed uname command does not read the token, but arbitrary future providers
must not assume that credentials are isolated merely because the environment is
minimal. The optional offline profile below adds filesystem access isolation.

Use a private owned data directory (0700) and log/lock/database files accessible
only to the service account. Reject unsafe existing directory permissions and
symlink data roots. IDs must be exactly 32 lowercase hexadecimal characters;
derive log names internally. Filesystem protection assumes other processes with
the same OS identity are trusted. Run under a dedicated non-root account.

Limits: one executing job, 100 queued jobs, 16 KiB submission body, 4 MiB logs per
job, 64 KiB log reads, bounded pagination and HTTP timeouts. Total history size is
not capped; operators must monitor disk space until retention is implemented.

Process groups support timeouts and graceful service shutdown but are not a
sandbox: descendants can escape groups. Manual foreground hard crashes can leave
children running. Under the shipped systemd unit, mixed kill mode removes remaining
service-cgroup processes on main exit or stop timeout, including setsid children.
Opt-in tests prove graceful stop, crash/restart and forced-stop behavior with
process identities and cgroup emptiness checked independently of database rows.

The system unit uses a dedicated account, non-writable cgroup hierarchy, no
privilege escalation, a restricted filesystem and a task-count cap. Its full
privileged deployment/hardening was syntax-checked, not installed or exercised in
this session; lifecycle tests run as temporary user services with the same shipped
kill/restart policy. Same-UID access, cgroup escape through another trusted manager,
and per-job cleanup in default process-group mode remain outside that guarantee.
Optional task cgroups add per-job cleanup as described below. General-purpose
commands/Codex remain gated on provider-specific validation, workspace and
credential/network policies; this offline profile does not enable them.
Never treat startup database reconciliation as proof of process termination.

Direct TLS is implemented; proxy termination, multi-user authorization and
managed secrets/certificate provisioning are not implemented.
Log reads require the same credentials as task results.
Errors returned to clients omit host paths, SQL details and environment values.

## Optional task cgroups

`-task-cgroups` requires delegated, writable cgroup v2. A startup probe verifies
atomic CLONE_INTO_CGROUP placement and cgroup.kill; no launch-then-move or silent
process-group fallback is permitted. The service owns a subtree under its current
cgroup, named from a SHA-256 digest of its canonical data-directory path; the
existing data lock protects that subtree from another same-directory instance.
Only valid job-ID group names are reclaimed on startup, before SQLite opens.
Unexpected directories, more than eight stale groups or failed cleanup stop
startup rather than guessing ownership.

On task exit, timeout or cancellation, cgroup.kill removes all remaining processes
in the job subtree, including setsid descendants. Cleanup waits up to two seconds
for zero population and removes the task group before publishing completion.
Unexpected nested groups are not recursively removed: the job fails and the
worker stops. The outer systemd unit remains the crash/final-stop safety net.
Kernel-stuck processes can still prevent process reaping; these tests do not
establish a bound for uninterruptible kernel I/O or machine failure.

Delegation makes cgroup management writable by the service UID. Without the
optional sandbox, tasks still share that UID, the data-directory working
directory and access to tokens/database/TLS material available to the account. Malicious same-UID tasks can migrate cgroups,
read credentials or interfere with the supervisor. This mode is for trusted
approved executables, not security containment. No per-job CPU/memory/pids limits
or separate host identities are added by task-cgroup mode. The optional drop-in
deliberately changes ProtectControlGroups to no; the default unit remains unchanged.

References: [kernel cgroup v2 interface](https://docs.kernel.org/admin-guide/cgroup-v2.html),
[systemd delegation](https://www.freedesktop.org/software/systemd/man/latest/systemd.resource-control.html).

## Offline Bubblewrap access isolation

The optional `-task-sandbox` profile requires per-task cgroups. All required
namespaces and options must succeed; startup probes the exact profile and each
job launches only through `/usr/bin/bwrap`. There is no permissive fallback.
The default foreground and cgroup-only modes retain their earlier trust model.

The task sees read-only `/usr/bin`, `/usr/lib` and `/usr/lib64` when present,
merged-/usr symlinks, private `/proc`, `/dev`, `/tmp`, and only its fresh workspace
at `/work`. Data/database/log/token paths, TLS files, home directories, `/etc`,
`/usr/local`, `/run` sockets and `/sys` cgroup controls are not mounted. Network
isolation also removes access to host loopback and abstract Unix sockets.
Required user/PID/network/IPC/UTS/cgroup namespaces, a new mount namespace/session,
no capabilities, no-new-privileges and disabled nested user namespaces prevent
ordinary access through host process paths, setuid programs or cgroup migration.
Only PATH, LANG and HOME are supplied. Host file descriptors are closed on exec;
Bubblewrap consumes the one workspace descriptor before the task starts. Logs
use pipes rather than handing tasks open data-directory files.

Runtime trees and Bubblewrap are administrator-maintained trusted inputs. They
must contain only public runtime content: no secrets, writable service-owned
files, host sockets or sensitive nested mounts. Top-level runtime permissions
are checked, but the application does not audit all descendants, ACLs, hard-link
aliases or administrator mount changes. Workspace roots must not overlap a
configured data/TLS path or a visible runtime tree; data/TLS paths must also be
outside visible runtime trees. Workspace roots must be canonical, service-owned
mode 0700. The service account and other
unsandboxed processes of that account remain trusted. Tasks cannot choose mounts.

`/work` is the only writable persistent host mount; private temporary filesystems
are also writable. Existing workspaces are never reused for a new launch. Task
outputs are untrusted, can include symlinks and must not be blindly traversed by
future artifact/repository code. There is no disk/memory/CPU quota or retention
policy. Namespace isolation is not protection against kernel vulnerabilities or
resource exhaustion and is not a separate host UID. The shared-host-UID design
was explicitly approved; a privileged broker and distinct task accounts are deferred.

Real-manager tests exercise credential paths/symlinks/proc roots, inherited
secrets/FDs, read-only runtime mounts, isolated network/PID view, capabilities,
nested-userns denial, workspace persistence/separation, process-tree cleanup,
startup refusal when unshare is prohibited, and main-process crash/restart.
Temporary user services do not establish full privileged system-unit deployment
acceptance. The registry exposes fixed uname and, only with the sandbox enabled,
the fixed SHA-256 benchmark.
Codex needs a separately reviewed network/credential profile and Git worktree
handling; mounting a whole home/CODEX_HOME or sharing host networking is not an
approved extension of this profile.

## TLS boundary

Go terminates TLS directly, with minimum TLS 1.2 and standard-library cipher
selection. Startup verifies key pairing, leaf hostname, validity dates and server
EKU. Private keys must be owned, regular, mode 0600, single-linked and at most
1 MiB; symlink keys are refused. Operators protect parent directories and renew
certificates before expiry. Startup does not establish client CA trust or validate
all intermediate policies; clients perform full chain verification.

Host and scheme are checked against the exact configured origin. Scheme comes
from the actual Go TLS connection; Forwarded/X-Forwarded-* never grant trust.
Plaintext on the TLS port cannot reach application routes. No redirect listener,
ACME service or automatic certificate reload is added. Changing files requires a
restart. Restrict network reachability and use a client-trusted certificate as
specified in [deployment](deployment.md#direct-https-access).

References: [Go TLS configuration](https://pkg.go.dev/crypto/tls#Config),
[MDN cookie attributes and prefixes](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Set-Cookie).

## Frontend build dependency audit

Svelte/Vite/TypeScript are pinned in web/package-lock.json; Node runs only during
build/check/browser tests. The Go service embeds static output and does not run
Vite or accept user-supplied glob patterns. On 2026-11-18, npm audit reported six
high entries inherited from picomatch <=4.0.7, with no patched release. The issue
is ReDoS on attacker-chosen extglobs; see
[GHSA-fc5q-39xc-vjpf](https://github.com/advisories/GHSA-fc5q-39xc-vjpf).
This remains an acknowledged build-tool risk: build only trusted source/config,
do not expose a Vite dev server, and update when a compatible fix is released.
Findings are not suppressed and the full audit is not reported as passing.

## Benchmark boundary

sha256-benchmark accepts only bounded integers for zero-input size, trial count
and total timeout. It launches fixed `/usr/bin/sha256sum` with no client arguments,
paths, environment or shell. It requires the same sandbox and cgroup profile as
above, including a runner-level rejection if invoked without those capabilities.
Input streaming uses bounded memory and total generated input is at most 640 MiB
per job. Existing concurrency, queue and log limits remain in force. This is not
a host CPU/memory/disk quota or protection against a trusted operator filling
history with repeated requests.

Results are authored by the parent and stored in the private data root, not read
from task workspaces. Result reads validate job IDs and fixed filenames, use
O_NOFOLLOW/O_NONBLOCK, and require service-owned, single-linked, regular mode-0600
files no larger than 64 KiB. Both the job and result endpoints require ordinary
operator/session authentication. No raw task-controlled path is opened. Generic
errors omit internal filesystem details. Incomplete results remain incomplete
after restart; the SQLite state is authoritative for job outcome.

## Browser benchmark controls

The console obtains task availability after authentication and offers only known
forms advertised by that server. Parameter bounds are taken from the catalog;
client validation is a usability check, not authorization. Existing server-side
allowlists, sandbox requirements and strict numeric validation remain the boundary.
The form sends no client executable, path, environment or mount settings.

Results are validated for schema version, job identity, bounded trial counts,
field types, times and log ranges before rendering. Error strings, execution
configuration and identifiers remain escaped Svelte text. No raw HTML or external
assets are introduced and the existing CSP stays intact. Expired sessions clear
results; selection generation checks discard delayed data/errors belonging to a
previous task. Tests include malformed records and HTML-like error messages.
