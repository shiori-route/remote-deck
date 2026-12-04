# Development progress

Current status: the local HTTP vertical slice, operator bearer authentication,
browser sessions/CSRF, responsive Svelte console and optional direct HTTPS are
implemented and tested.
The original slice passed independent reviews; later authentication/UI steps
received self-review. HTTPS is tested locally; real DNS/VPN/firewall/certificate
provisioning and external-device acceptance remain deployment work. Step 7a adds
service-level systemd cleanup. Step 7b adds optional per-job cgroup lifecycle
ownership. Step 7c adds optional offline namespace access isolation (same host
UID); step 7d adds fixed SHA-256 benchmark execution and checkpoints, and step 7e
adds browser submission and result views. Full deployment acceptance remains
pending; distinct host identities, MP-SPDZ and Codex integration are not implemented.

## Repository baseline

- Commit: `75fb437` (Initial commit).
- Tracked files: `.gitignore`, `LICENSE`; local `AGENTS.md` supplies development rules.
- Debian 13 / x86-64; GCC available; no Go toolchain initially on PATH.
- No pre-existing application, tests or user edits.

## Step 1 — Design baseline (accepted)

- Scope: README, architecture/schema, API, security, deployment, decisions, roadmap.
- Acceptance: internally consistent first vertical slice; explicit risks and
  delivery semantics; planned functionality distinguished from implemented work.
- Validation: all 8 Markdown documents passed local-link and trailing-whitespace
  checks; Go 1.27.4 downloaded to `/tmp/remotedeck-toolchain`, archive SHA-256
  checked against the official download manifest, executable verified. No Go
  tests run: this step contains no application code.
- Review verdict: PASS after independent review and re-review. Report:
  [step 1 review](reviews/step-01-design.md).
- Important resolution: made tested systemd/cgroup supervision a prerequisite
  for general benchmark/Codex providers, fixing the original roadmap ordering.
- Commit: `ace0150` — `docs: establish reviewed MVP architecture and API contracts`.
- At acceptance, executable behavior was unimplemented and driver approval pending.
- Follow-up bookkeeping commit: `e8f0913` records the design commit hash.

## Step 2 — Persistent queue (accepted)

- Scope: `go.mod`, `go.sum`, `internal/job`, `internal/store`, synchronized docs.
- SQLite driver approved by user on 2026-11-18; pinned to v1.14.53.
- Acceptance: transactional submit/claim/finish with events; FIFO claims;
  concurrent callers and queue cap; rollback on event failures; restart
  reconciliation without retry; persistence across reopen; migration version guard.
- Tests: `go test ./...`, `go test -race ./...`, `go vet ./...` PASS with
  Go 1.27.4/CGO on Debian. Local documentation links and diff checks PASS.
- Review: independent PASS against `e8f0913`; [report](reviews/step-02-store.md).
- Initial test failure: SQLite strings could not scan directly into RawMessage;
  fixed by scanning a string and converting explicitly; all checks rerun.
- Commit: `067f7b9` — transactional SQLite job queue and lifecycle.
- Known limitations: storage requires a private parent directory and external
  instance ownership; service startup will enforce these in step 5. No runnable
  server exists yet. Reconciliation does not prove old processes have stopped.
- Next step: bounded process execution after acceptance.

## Step 3 — Bounded process execution (accepted)

- Scope: `internal/task`, `internal/runner`; fixed system-info task, explicit
  argv/environment, process group cleanup, deadlines, bounded raw logs.
- Acceptance: real success/nonzero/start failure; byte-preserving combined output;
  4 MiB cap; environment isolation; timeout/cancellation/descendant cleanup;
  unsafe IDs/symlink logs rejected; storage failures retained while draining.
- Tests: full `go test ./...`, `go test -race ./...`, `go vet ./...` PASS.
- Review: independent PASS after fix/re-review against `067f7b9`;
  [report](reviews/step-03-runner.md). Pre-cancelled jobs now persist an empty log
  without launching a process; new regression test passed independently uncached.
- Self-review also added parent-directory fsync for new log durability.
- Commit: `2291961` — allowlisted execution and bounded persistent logs.
- Risk: process groups do not contain descendants that deliberately escape;
  abrupt service death is still outside the containment guarantee.
- Next step: integrate the sequential worker after acceptance.

## Step 4 — Sequential worker (accepted)

- Scope: `internal/worker`, progress and review documentation.
- Acceptance: FIFO serial execution, real uname output after queue reopen,
  shutdown outcome persistence with queued work retained, unsupported provider
  rejection, stop immediately on result persistence failure.
- Checks: full ordinary/race/vet suite PASS with Go 1.27.4/CGO on Debian.
- Review: independent PASS against `2291961`; [report](reviews/step-04-worker.md).
- Commit: `6367a49` — durable queue connected to sequential worker.
- Known limits: no HTTP service yet; restart tests cover queued metadata, not
  hard-crash containment. A failed/removed provider may have no execution log.
- Next step: HTTP API, safe service startup, smoke test and CI.

## Step 5a — HTTP handlers (accepted)

- Step 5 split into handlers and service composition to keep reviews focused.
- Scope: `internal/api`, API/security/progress documentation.
- Acceptance: strict submission, query pagination, fixed task list, bounded raw
  logs with resume offsets, consistent errors, path/browser protections,
  concurrent submissions and real execution through the HTTP handler.
- Full ordinary tests, race and vet PASS. A test-only unused import was fixed
  before the suite passed; no runtime behavior was changed for that correction.
- Review: independent PASS against `6367a49`; [report](reviews/step-05a-api.md).
- Commit: `906a6e9` — strict job API and resumable log reads.
- Known limits: no standalone server yet; no authentication, UI or SSE.
- Next step: safe service composition, CLI, CI and actual HTTP smoke/restart test.

## Step 5b — Runnable local service (accepted)

- Scope: `cmd/remotedeck`, `internal/service`, CI, gitignore and synchronized docs.
- Acceptance: loopback-only non-root startup; private storage; exclusive instance
  lock; shutdown joins server/worker; worker failures stop service; persisted
  results/logs remain readable after restart; interrupted rows are not retried.
- Full `go test ./...`, `go test -race ./...`, `go vet ./...` PASS on Debian 13,
  Go 1.27.4/CGO. Added worker-failure service test also passes ordinary/race/vet.
- Test harness corrections: temporary service directories explicitly chmod 0700;
  crash helper arguments follow `--` so Go's test flags do not reject them.
- Built actual binary and ran HTTP smoke test: submit system-info, succeed with
  exit 0, retrieve 112 bytes of output, reject a concurrent second instance,
  stop via SIGTERM, restart and read unchanged status/logs. PASS.
- SIGKILL helper test: running row becomes failed with unknown outcome, queued
  row retained, instance lock released. PASS; no task descendant was launched.
- CI configured for Go 1.25.x and 1.27.x; GitHub-hosted runs not executed here.
- Review: independent PASS against `906a6e9`; [report](reviews/step-05b-service.md).
- Commit: `6f97719` — loopback service with safe lifecycle and CI.
- M1 (Medium) fixed: crash-test readiness now requires a complete valid job ID,
  avoiding a race between ready-file creation and writing. Targeted race test
  repeated 5 times PASS; reviewer service tests uncached PASS.
- Known limits: no auth/UI/SSE/retries/artifacts or general commands; total history
  retention unbounded; no hard-crash or escaped-descendant containment guarantee.
- Next planned milestone after acceptance: authentication design and usable client.

## Final progress bookkeeping

- Scope: record the actual accepted service commit above after Git assigned it.
- Review: self-review PASS; commit subject/hash checked against Git and the
  one-file diff checked for whitespace. No code changes or new risks.
- Validation: documentation links checked; application checks were completed in
  step 5b and are not rerun for this documentation-only edit.

## Step 6a — Mandatory local API authentication

- Commit: `b55c7cf`.
- Baseline: `43152c2`; continued in the existing `dev` worktree after the workspace
  root moved to its parent. Earlier AGENTS.md instructions were revoked by the
  user; this step uses self-review, not an independent agent review.
- Scope: `internal/auth`, API/service integration and tests, synchronized docs.
- First startup generates a 256-bit token in `auth.token` (0600), persists it,
  and reuses it across restarts. Unsafe/malformed existing token files fail closed.
- All routes require one bearer header, including read-only endpoints and logs.
  Missing/invalid/duplicate credentials return 401 before application body/storage
  access. Zero-value verifier denies access. Existing Host/Origin guards remain.
- Runtime verifier keeps a digest; credential comparison is constant-time.
  No new dependencies or schema migration. Existing clients must add the header.
- Validation: full `go test ./...`, `go test -race ./...`, `go vet ./...` PASS
  with Go 1.27.4 on Debian. Auth/API/service tests cover invalid headers, unsafe
  files, stable tokens, rotation, startup failure cleanup and authorized execution.
- Real binary smoke PASS: upgraded a temporary data directory created by the
  pre-auth binary, preserved its existing job/log, rejected anonymous requests and
  wrong credentials, confirmed unauthorized submission had no effect, exercised
  README's stdin-header curl helper, restarted with the same token, rotated the
  token offline and rejected the old credential. Secrets absent from captured
  service/task logs in that scenario. No service left running.
- Self-review: PASS; [report](reviews/step-06a-auth.md). Token permission regression
  setup explicitly chmods the unsafe fixture so it works under restrictive umasks.
- Known limits: one full-authority token, no expiry/online revocation/user roles,
  no browser session or TLS, same-OS-user processes remain trusted. Tasks still
  share the service identity/data directory; future providers need isolation design.
- Next step: browser-session and CSRF design, then a usable client; keep loopback
  binding until protected remote access is designed and tested.

## Step 6b — Local browser sessions and Svelte console

- Baseline: `b55c7cf`; scope: bounded session store, session API and CSRF guards,
  embedded static serving, Svelte/TypeScript UI, browser tests, CI and docs.
- Browser login uses the operator token once, then an HttpOnly/SameSite cookie.
  Sessions expire after 8 hours, cap at 64, rotate on reauthentication, revoke on
  logout and all disappear on restart. Cookie writes require exact Origin/CSRF.
- UI: login/logout, system-info submission, paginated history, selected-job
  details, 1.5-second polling and incremental UTF-8 log reads with a display cap.
  No operator credential goes into localStorage/sessionStorage. CLI bearer stays
  supported. No network listener or runtime Node/Vite server was introduced.
- Validation: npm ci, npm run check (0 errors/warnings), npm run build and npm ls
  passed; full Go ordinary/race/vet suites and binary build passed on Debian.
- Chromium E2E: desktop (1365px) and narrow-screen (390px) PASS. Tests cover login
  failure/success, real uname output, reload session recovery, CSRF/origin refusal,
  21-job forward/backward pagination, literal HTML log display, split UTF-8
  boundaries, bounded output, logout replay
  refusal, no browser credential storage and no horizontal overflow. Screenshots
  inspected at `/tmp/remotedeck-desktop.png` and `/tmp/remotedeck-mobile.png`.
- Real service restart test now confirms browser cookies are revoked while bearer
  access and persisted job/log data remain available.
- Self-review: PASS for implementation; [report](reviews/step-06b-console.md).
  Initial Svelte reactivity/accessibility warnings fixed; TypeScript pinned to a
  compatible version; stale polling 401 cannot clear a newer login generation.
  Pagination controls stay disabled during refresh to prevent stale-cursor clicks.
- Dependency audit is NOT clean: six high build-tool entries inherit the unpatched
  picomatch advisory. Restricted to trusted build patterns here; details and
  limitations recorded in security.md. No findings were hidden or suppressed.
- CI now builds frontend assets before Go checks and runs browser tests on Go
  1.27.x. Remote GitHub Actions has not been executed in this session.
- Remaining limits: HTTP-only loopback cookies require trusted local services
  (cookies are not port-isolated), no remote access, no roles, SSE, cancellation
  UI or general task providers. Go build/test requires generated frontend assets.
- Next step: design protected HTTPS remote access before enabling network clients.

## Step 6c — Explicit direct HTTPS access

- Commit: `05f037b`.

- Baseline: `ee28ceb`; completed 2026-11-21 with implementation-agent self-review.
- Added origin/cert/key CLI options and direct Go TLS (minimum 1.2). Default HTTP
  remains 127.0.0.1-only; non-loopback IPv4 requires all TLS settings. Config,
  certificate hostname/dates/server EKU and private-key safety are checked before
  storage initialization or listening. No dependency or schema change.
- Requests must match configured origin/Host and actual TLS transport. Forwarded
  headers grant no trust. HTTPS uses a separate __Host- Secure/HttpOnly/Strict
  session cookie with Path=/; CSRF, expiry, logout and CLI bearer behavior remain.
- Login attempts have a fixed-memory global 10-burst, 1/second bucket. This does
  not protect TLS handshakes, prevent network DoS or provide multi-user identity.
- UI displays HTTPS connection mode. Deployment docs cover trusted certificates,
  dedicated hostname, private-network/VPN ingress, key permissions, rotation and
  the absence of proxy termination/automatic renewal.
- Validation: Go ordinary/race/vet checks PASS on Go 1.27.4; frontend type checking
  (zero errors/warnings), asset build and binary build PASS. Four Chromium E2E
  projects PASS: HTTP/HTTPS at desktop/mobile sizes, each exercising login,
  cookies, CSRF, submission, persisted output, pagination, logs and logout.
- Real TLS integration uses a trusted test CA without bypassing verification and
  exercises login/CSRF/task/log/logout/bearer. Unknown CA, TLS 1.0/1.1, wrong Host,
  spoofed forwarded headers, cross-origin and plaintext are refused. Invalid TLS
  startup settings leave storage untouched. Login bucket refill/exhaustion tested.
- Browser self-signed fixture bypass is restricted to test projects; it is not a
  deployment recommendation. HTTPS mobile screenshot inspected. No actual remote
  DNS/VPN/firewall, production certificate or external-device test was performed.
- Self-review: PASS; [report](reviews/step-06c-https.md). No service left running,
  no ports exposed, no push/deployment. Earlier build-tool audit limitation remains
  recorded; dependencies were not changed or re-audited in this step.
- Next: systemd/cgroup supervision and crash cleanup tests before general providers.

## Step 7a — Service-level systemd supervision

- Commit: `9fda2ee`.

- Baseline: `05f037b`; implemented 2026-11-29, final validation 2026-11-30.
- Scope: shipped system unit, private executor wiring for test fixtures, opt-in
  actual-manager fault tests, syntax verification and synchronized deployment docs.
  No API/provider/schema/dependency changes. Fixed uname remains the only task.
- Mixed kill mode, 15-second stop limit, failure restart after 2 seconds and
  bounded start rate. Dedicated account/state directory and system hardening are
  provided as an installable example; no privileged installation was performed.
- Tests submit real API jobs and run the actual worker/runner with a test-only
  long-running process tree. A setsid leaf escapes the process group but stays in
  the unit cgroup. Scenarios cover graceful stop, main SIGKILL with automatic
  restart, and ignored SIGTERM forcing systemd's stop timeout.
- Final real-manager run PASS on Debian/systemd 257.13/cgroup v2 (19.19s):
  graceful 1.22s, crash/restart 2.50s, forced stop 15.46s. Confirmed descendant
  death and empty/deleted cgroup, cancelled vs uncertain-failed outcomes, no crash
  retry, lock release and queued-job survival/execution. Unit syntax PASS.
- Full `go test ./...`, `go test -race ./...`, `go vet ./...` and binary build
  PASS with Go 1.27.4. Real-manager tests are opt-in and were run separately;
  ordinary suites explicitly skip them. Frontend/dependencies unchanged.
- Medium review finding resolved: the existing HTTP restart test intermittently
  timed out during Shutdown. Tests now own their HTTP transport and close idle
  connections before planned shutdown; production deadlines and success assertions
  are unchanged. Implementer target race test x10 PASS; reviewer x5 PASS.
  A specific StateNew connection was not captured, so no unique root-cause claim.
- Full system-unit account/filesystem namespace deployment remains untested;
  transient user tests use the shipped kill/restart settings only. Foreground
  execution still lacks this guarantee, and per-job descendant cleanup/credential
  isolation are not solved. No production services/users/ports were changed.
- Independent review and re-review: PASS; [report](reviews/step-07a-systemd.md).
  No remaining Critical/High/Medium findings. The prior build-tool audit risk is
  unchanged and was not re-audited or represented as fixed.
- Next: per-job cgroup ownership and credential isolation before general providers.

## Step 7b — Optional per-task cgroup lifecycle

- Commit: `0b0e650`.

- Baseline: `9fda2ee`; implementation date 2026-11-30.
- Scope: optional delegated cgroup v2 runner, startup probe/reconciliation,
  fail-closed worker handling, CLI flag, optional systemd delegation drop-in,
  meaningful unit/real-manager tests and synchronized docs. No new dependency,
  provider, language, public API endpoint or database migration.
- Atomic placement at spawn prevents a launch-then-move race. Completion requires
  killing descendants, confirming zero population and removing the task cgroup.
  Placement/cleanup failure stops subsequent claims after persisting failure.
- Default process-group mode and default system unit are retained. The optional
  delegation drop-in preserves ExecStart; operators must explicitly append the
  task-cgroups flag while retaining their address/TLS/data settings.
- Real delegated tests passed successful/nonzero exit, timeout, cancellation,
  subsequent execution, stale startup cleanup and foreign/nested-group refusal.
  A real cleanup failure leaves the next job queued and blocks unsafe startup.
  Final race-instrumented manager tests PASS: service scenarios 24.38s (including
  task-cgroup crash/restart 3.37s); task scenarios 6.18s. This also regressed all
  previous graceful/crash/stop-timeout service cases with the updated fixtures.
- Full `go test ./...`, `go test -race ./...`, `go vet ./...` and binary build
  PASS on Go 1.27.4. Final combined drop-in syntax, formatting, diff and local
  documentation-link checks PASS. Frontend/dependencies unchanged.
- Self-review bounded stale-group enumeration to batches of 16 with at most eight
  names retained; a nine-group regression confirms refusal before any kill.
- Independent review found one Low documentation issue: startup's true probe
  checks the cgroup.kill interface, not live descendant killing. Wording corrected;
  actual descendant cleanup is established by the opt-in fault tests.
- Credential isolation is not implemented: service and tasks still share UID,
  working directory and accessible private files. Trusted fixed uname remains
  the only provider; no general benchmark/Codex integration is enabled.
- No privileged system-unit installation or production exposure performed.
- Independent review/re-review: PASS; [report](reviews/step-07b-task-cgroups.md).
  No remaining blocking findings. Ordinary suites explicitly skip manager tests;
  these were executed separately using a race-instrumented test binary. Existing
  build-tool audit limitations were not changed or re-audited.
- Next: separate task identities and restricted workspaces/credential access.

## Step 7c — Optional offline Bubblewrap access isolation

- Commit: `4f4616a`.

- Baseline: `0b0e650`; implementation date 2026-12-04.
- Scope: approved optional Bubblewrap OS dependency, explicit sandbox/workspace
  configuration, required task cgroups, a real startup probe, mandatory rootless
  namespaces, read-only runtime mounts and fresh per-job workspaces. No new Go
  library, provider, public API or database schema. Existing uname remains the
  only production task. Bubblewrap 0.12.0 was already installed on this host.
- Same host UID is retained by explicit user agreement; distinct task accounts and
  privileged execution broker are deferred. No network or host home/bus/cgroup
  access is provided to tasks. Runtime trees are trusted public administrator
  inputs; no kernel-hardening/resource-quota claim. Workspaces have no retention.
- Full `go test ./...`, `go test -race ./...`, `go vet ./...` and binary build
  PASS on Go 1.27.4. Ordinary suites explicitly skip actual-manager tests.
- Real race-instrumented manager tests PASS: sandbox 5.47s (including syscall-denied
  startup refusal), service lifecycle 28.55s (sandbox crash/restart 3.54s plus all
  earlier cases), existing task-cgroup lifecycle 6.16s. Tested credential
  path/symlink/proc-root denial, environment/FD filtering, readonly runtime,
  network/PID isolation, capabilities, nested-userns denial, workspace persistence
  and separation, successful/nonzero exit, timeout, cancellation, descendant
  death, cgroup removal and host-only executable refusal. Crash test verifies
  uncertain failure and queued-job recovery after old descendants are gone.
- Initial failure-injection attempt using RestrictNamespaces blocked clone3 during
  the earlier cgroup probe. Replaced it with SystemCallFilter=~unshare so the test
  specifically reaches and verifies sandbox startup failure before auth/SQLite.
- Temporary user services were used; no production service, account or public
  deployment was installed. Full privileged system-unit deployment acceptance,
  per-job quotas and Codex credential/network/worktree policy remain incomplete.
  Frontend dependencies were unchanged; earlier build-tool audit limits remain.
- Independent review/re-review: PASS; [report](reviews/step-07c-task-sandbox.md).
  One Medium test finding resolved: an empty listener address could mask missing
  sandbox configuration guards. Tests now use a valid address and assert exact
  sandbox errors plus unchanged storage. Independent uncached target race tests
  PASS; an implementer-only Go overlay deleting the guards produced the expected
  FAIL, confirming regression sensitivity without modifying production files.
- Independent runner mount/profile race tests and combined drop-in syntax PASS.
  No remaining Critical/High/Medium findings. Formatting, diff and local links
  checked. The final commit contains this entry and its review report.
- Next: define and implement one approved offline benchmark provider with validated
  inputs/workspace and raw/structured results, before broadening task capabilities.

## Step 7d — Fixed sandboxed benchmark and execution evidence

- Commit: `bfaeaca`.

- Baseline: `4f4616a`; review date: 2026-12-05. Scope: capability-scoped catalog,
  strict benchmark parameters,
  repeated sandboxed SHA-256 execution, bounded atomic JSON checkpoints and an
  authenticated results route. No schema or new dependency changes. The frontend
  has only task-label compatibility fixes; no benchmark submission/results form.
- Default mode keeps system-info only. Sandbox mode advertises sha256-benchmark;
  API and worker share that catalog and the runner independently requires sandbox
  and task cgroups. No executable/path/environment parameters are accepted.
- Each trial has a distinct workspace/cgroup and exact raw-log byte range.
  Logs are synced before completed checkpoints; final report precedes SQLite
  completion. Incomplete checkpoints are preserved after crashes, never promoted
  to fabricated successful measurements. Stop on first failure; no automatic retry.
- Full ordinary and race tests, vet and binary build PASS on Go 1.27.4. Real
  race-instrumented manager tests PASS: sandbox lifecycle 5.73s including real
  three-trial HTTP benchmark/result/log/reopen test (0.17s); service lifecycle
  32.71s including benchmark crash/restart (3.48s) and all prior service scenarios.
  These are test durations, not benchmark performance measurements.
- Tests cover strict input/capability gates, disabled-catalog recovery, failed and
  timed-out trial evidence, cancellation, checkpoint failure, unsafe report files,
  unauthenticated result reads, partial/crashed result semantics and digest/range
  consistency. Ordinary suites skip real-manager tests; these ran separately.
- Measurements include sandbox/process startup, stdin delivery and cleanup. No
  pure algorithm/MP-SPDZ performance claim, host-wide exclusivity, CPU pinning,
  runtime version inventory, retention or resource quotas are implemented.
- Existing MP-SPDZ project read-only inspection showed mutable build/Player-Data
  and multi-party execution requirements; no research repository was modified or
  executed. No production deployment or new package installation was performed.
  Existing frontend audit limits are unchanged and were not re-audited.
- Independent review/re-review: PASS; [report](reviews/step-07d-benchmark.md).
  No unresolved findings requiring fixes. Reviewer ran uncached race checks for benchmark/task/runner/API/
  worker packages, vet and diff checks; real-manager results are implementer evidence.
- Added a focused total-deadline regression: multiple individually short trials
  collectively exceed the budget, proving it is not reset per trial. Target race
  tests PASS. Formatting and local documentation links checked before commit.
- Implementer self-review found a Medium integration issue: the old history/detail
  UI labeled every task as system-info. Both labels now use the actual task type.
  Independent re-review passed; a display-only browser fixture checks both labels
  separately from the real backend benchmark integration evidence.
- Next: browser benchmark submission and structured result display, then a
  separately designed MP-SPDZ input/workspace/network policy.
- Final frontend validation: svelte-check zero errors/warnings, asset build and
  rebuilt embedded binary PASS. All four HTTP/HTTPS desktop/mobile browser projects
  PASS (17.0s), including the task-name regression and existing login/log/CSRF flows.
  Initial browser launches failed because the default and old caches lacked the
  executable; rerun used the existing complete cache without installing packages.
  Targeted webui/service Go tests passed with the rebuilt assets.

## Step 7e — Browser benchmark submission and trial evidence

- Implementation date: 2026-12-05.

- Baseline: `bfaeaca`. Scope: catalog-gated task forms, bounded integer parameter
  controls, structured trial evidence beside raw logs, partial/error/crash states,
  schema/identity validation and stale-response rejection. No new dependencies,
  backend endpoint, database migration or change to sandbox permissions.
- New TaskForm and BenchmarkResults components retain the existing Svelte console
  and embedded Go deployment. Default mode offers system-info only. Failed catalog
  reads do not enable a guessed task; supported server bounds drive the form.
- Results distinguish 409 pending, 404 unavailable, malformed/error responses and
  preserved stale snapshots. Terminal jobs with running checkpoints show unconfirmed
  records; completed execution evidence does not override a failed job. Session
  expiry clears client data. Unknown HTML-like strings remain escaped text.
- Frontend type checking (zero errors/warnings), build and rebuilt Go binary PASS.
  Strict standalone TypeScript checking of browser fixtures PASS. Full Go ordinary,
  race and vet checks PASS; webui/service tests rerun after final asset build PASS.
- Default browser suite: 20 PASS, four opt-in tests skipped, across HTTP/HTTPS
  desktop/mobile (1.1m). Separate actual delegated-service browser run: all four
  projects PASS (9.8s), submitting three real trials and rereading after reload.
  Fixture tests and actual workload evidence are explicitly distinguished.
- Desktop/mobile screenshots visually inspected with no horizontal overflow; two
  actual-service captures retained as intentional README documentation assets.
  They are UI evidence, not controlled performance comparisons.
- Initial regression caught an inline SVG data URL blocked by the existing CSP.
  Replaced the dropdown decoration with pure CSS; CSP and error assertions remain
  unchanged. Full browser rerun passed after the fix.
- Independent review/re-review: PASS; [report](reviews/step-07e-benchmark-console.md).
  One Medium finding resolved: temporary systemd service cleanup depended on
  client liveness. Cleanup now always stops the owned unit; the regression kills
  the client while the unit remains active and independently verifies the unit
  is inactive or unloaded afterward. Final real-manager browser rerun: four PASS
  (9.6s). Reviewer independently reran ordinary desktop browser cleanup: PASS
  (3.6s), plus strict TypeScript and diff checks. No unresolved blocking findings.
  The final commit contains this entry and the review report.
- Next: design the MP-SPDZ execution/input/workspace/network profile with a concrete
  approved experiment; full target-system deployment acceptance also remains open.
