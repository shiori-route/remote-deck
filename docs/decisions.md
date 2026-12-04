# Decisions

## D001 — Single service and durable polling queue

Use one Go process and SQLite. A single sequential worker polls the database.
This keeps submission durable without introducing a broker or separate agent.
Polling adds a small scheduling delay; throughput is not the first priority.

## D002 — Native SQLite through database/sql

SQLite is required by the project. Approved driver: `github.com/mattn/go-sqlite3`
(user approved 2026-11-18; pinned in go.mod). It requires CGO and a C compiler at build time; the bundled
SQLite implementation avoids requiring a separately installed SQLite runtime.
Alternative: `modernc.org/sqlite` removes CGO but adds more Go dependencies.
Source: [driver documentation](https://github.com/mattn/go-sqlite3).

## D003 — Fixed task first

Start with `system-info` (`/usr/bin/uname -a`). It proves submission, execution,
status and log retrieval without exposing arbitrary commands. Task profiles,
parameter schemas and repository allowlists expand only with concrete providers.

## D004 — File logs and explicit uncertain outcomes

Keep combined stdout/stderr in bounded per-job files. This decouples output from
browser speed and keeps SQLite transactions small. Cross-stream ordering is
unspecified; logs and database outcomes cannot be atomically committed together.
Interrupted running jobs fail and are not retried automatically. Strong process
ownership with systemd/cgroups is required before unattended general workloads.

## D005 — Loopback-only milestone

The first milestone deferred authentication. Mandatory bearer authentication was
added in D006. D007 permits the same-origin console with sessions/CSRF; loopback
binding and rejection of other origins remain until remote TLS is designed.

## D006 — One local operator bearer token

Use a server-generated 256-bit token in a private `auth.token` file and require
it on every API route. Reuse it across restarts, reject unsafe/malformed files,
and compare fixed-size digests in constant time. No external dependency, database
migration, JWT, password database or user-management service is needed for one
operator. This changes previously anonymous API clients: they must send the header.

The token grants full authority and is revoked by offline rotation plus restart.
It is not a browser login/session solution or a multi-user authorization scheme.
Keep loopback binding. D007 subsequently adds browser sessions; HTTPS remains future work.

## D007 — Local browser sessions and an embedded Svelte console

Add in-memory opaque sessions, HttpOnly/SameSite cookies, absolute 8-hour expiry
and per-session CSRF tokens. The login uses the existing operator credential;
CLI bearer calls remain supported. Session count is bounded, restart revokes all
sessions, and no database migration is required. Keep exact origin/host guards.

Use Svelte/TypeScript and Vite to build static assets, then embed them in Go.
Node is a build/test dependency only. Generated output is ignored, so a fresh
checkout must build web assets before Go tests/build; CI does that explicitly.
The UI polls bounded existing API endpoints and uses incremental byte decoding.
General commands, SSE, user accounts and remote TLS remain separate steps.

The current HTTP loopback cookie is not Secure and cookies are not port-isolated.
This assumes trusted local services; it must not be generalized to a remote or
multi-user deployment without a dedicated HTTPS-origin design. An unpatched
picomatch issue in trusted-input build tooling is recorded in security.md.

## D008 — Explicit direct TLS for a single remote operator

Keep the default loopback HTTP workflow. Require origin, certificate and private
key together before enabling an IPv4 network listener. Terminate TLS in Go using
the standard library, minimum TLS 1.2; no runtime dependency or proxy trust chain.
Use exact configured origin/Host and actual connection scheme, ignoring forwarded
headers. Validate certificate hostname/dates/server usage and private key safety
before storage startup. Certificates are operator-provisioned and loaded once.

HTTPS uses a distinct __Host- prefixed Secure cookie, Path=/, while retaining
HttpOnly, SameSite, bounded sessions and CSRF. A global login bucket bounds burst
work without storing arbitrary client addresses. It can be exhausted by hostile
clients; private-network/VPN restrictions are still expected. There is one full-
authority operator token, not multi-user identity or Internet DoS resistance.

D008 supersedes D005–D007's temporary loopback-only restriction. No actual public
exposure, DNS/firewall/VPN changes, ACME, proxy termination or deployment daemon is
part of this step. Next implement systemd/cgroup ownership and crash tests before
adding general task providers.

## D009 — Service-level systemd cgroup ownership first

Ship a system service with a dedicated non-root account, state directory and
mixed kill mode. Go gets the initial stop signal to persist cancellation;
systemd removes remaining cgroup members on main exit or stop timeout before
restarting. Keep the existing in-process worker and process-group runner. No
new runtime library, systemd D-Bus client or externally selectable executable.

Validate the shipped lifecycle settings using temporary user units and the real
API/worker/runner with test-only long-running fixtures. Assert process-group
escape, shared cgroup membership, cleanup, automatic restart, persisted uncertain
failure and retained queued work. User units enable meaningful fault tests without
installing a privileged system service; they do not validate all system-unit
hardening settings. Documentation keeps that boundary explicit.

This is step 7a, not the entire general-provider acceptance gate. Whole-service
cleanup does not isolate tasks or kill a setsid descendant after an individual
job completes while the service stays up. Per-job ownership and credential
isolation remain required before benchmark/Codex integration.

## D010 — Optional atomic per-task cgroups

Use Go's existing SysProcAttr.UseCgroupFD with a delegated cgroup v2 directory,
then cgroup.kill plus a population check on every exit path. This keeps the
single-process worker architecture and adds no Go dependency or systemd D-Bus
client. Explicit opt-in preserves the default foreground workflow; requested
supervision cannot silently downgrade when capability or permissions are absent.

A data-path-derived private subtree and the existing data lock provide ownership
for startup cleanup. Reject unexpected directory names/nesting rather than
recursively deleting arbitrary hierarchy. If a task cannot be safely supervised,
persist failure and stop before the next claim. Keep systemd's service-level
cleanup for main-process crashes. Only trusted executables are supported: shared
UID/cgroup delegation is not credential isolation or a hostile-process sandbox.

This is step 7b. A separate task identity and protected workspace/credential
boundary remain the next gate before general-purpose task providers.

## D011 — Approved offline Bubblewrap namespace boundary

Use the approved optional Bubblewrap dependency and keep the single Go service.
Require task cgroups, rootless mandatory namespaces, minimal read-only Debian
runtime mounts and a fresh private per-job workspace. Deny network access and
host communication sockets; keep token/database/log/TLS paths outside all mounted
trees. Probe actual operation before accepting jobs and never fall back to host
execution. Existing default mode remains for trusted fixed tasks.

The user approved namespace access isolation with the same host UID as the initial
boundary. Distinct task accounts and a privileged broker are deferred, not claimed
as implemented. This avoids privileged control-plane code while preserving the
cgroup lifecycle guarantees. Kernel/resource attacks and other unsandboxed
same-UID processes are outside the boundary. Mounted runtime trees are trusted
public administrator inputs; future provider mounts require separate review.

Only system-info remains registered. This step does not authorize general shell
execution or a network-enabled Codex profile. A first benchmark integration can
build on the offline profile after defining its executable/workspace/input
allowlists and output contract. Codex networking, credentials and shared Git
metadata need their own design and acceptance tests.

## D012 — Fixed offline benchmark before configurable external providers

Keep the existing serial worker and add a capability-scoped task catalog shared
by API and worker. Only sandbox mode enables a fixed SHA-256 zero-stream workload
using Debian coreutils already used by the project. Bound input, repetitions and
total timeout. No arbitrary executable/argument configuration, new dependency,
shell, network exception or research-repository mount is introduced.

Store each trial's raw output in the existing job log and parent-authored result
checkpoints in the private data root. Sync trial logs before publishing completed
checkpoints. A small authenticated results endpoint returns bounded structured
evidence alongside the authoritative SQLite state. This avoids a database schema
change while explicitly documenting the non-atomic boundary between result files
and job transitions. Stop on the first failed trial; never silently discard it or
retry interrupted measurements. Artifact extraction and retention remain separate.

Use a simple end-to-end smoke workload first to test repeat orchestration and
measurement evidence. Elapsed time includes sandbox startup, stdin transfer and
cleanup, so it must not be presented as pure algorithm throughput. MP-SPDZ requires
its own process/network/input-directory policy; existing research data is untouched.
The browser submission form and result view remain a separate incremental step.

## D013 — Capability-aware browser forms and explicit partial results

Use the existing server catalog to gate two known forms, rather than hard-coding
benchmark availability or accepting arbitrary provider schemas in the browser.
Keep integer bounds and task validation authoritative on the server. Extract small
Svelte form/result components and share typed result validation with the client.
No additional frontend dependency, backend endpoint or state migration is needed.

Display trial evidence separately from job outcome. Explicit pending, missing,
error/stale and incomplete states preserve the non-atomic result/SQLite contract.
Do not turn a running checkpoint after a failed job into a live process indicator,
or call a task successful solely because its measurement report is complete.
Keep escaped rendering and generation-based rejection of late responses. Use
fixture tests for uncommon states and a separate opt-in real browser/systemd flow
for end-to-end acceptance; neither is represented as the other.
