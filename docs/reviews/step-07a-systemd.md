# Step 7a independent review — Service-level systemd supervision

- Baseline: `05f037b`; final review date: 2026-11-30.
- Reviewer: separate review agent, independent of the implementation agent.
- Scope: service-level cgroup ownership and lifecycle tests, not per-task
  containment or installation of a production system service.
- Final verdict: **PASS**. No remaining Critical, High or Medium findings.

## Files and surrounding code reviewed

- `deploy/systemd/remotedeck.service`.
- `internal/service/service_linux.go`, `service_linux_test.go` and
  `systemd_linux_test.go`.
- README and `docs/architecture.md`, `decisions.md`, `deployment.md`,
  `progress.md`, `roadmap.md` and `security.md`.
- Relevant existing runner, worker, startup/reconciliation and HTTP lifecycle
  code; Go 1.27.4 HTTP transport/shutdown implementation for the test failure.

The review covered the complete change against the baseline, including new files,
and re-reviewed the HTTP client cleanup fix. Final documentation matches the
reported validation and distinguishes user-unit lifecycle tests from full system
unit deployment acceptance.

## Tests executed by the reviewer

- Before the fix, `go test -race ./internal/service -run
  '^TestActualHTTPServiceAndRestart$' -count=5 -timeout=90s`: one shutdown timeout,
  four passes. The failure occurred at the pre-fix restart shutdown assertion,
  `internal/service/service_linux_test.go:238`.
- After the fix, the same targeted race command: all five passes (1.565s).
- `go test ./internal/service -run '^TestSystemdUnitSyntax$' -count=1 -v`: PASS.
- `go vet ./internal/service`: PASS.
- `git diff --check`: PASS.

The reviewer did not create or operate real systemd units and did not independently
rerun the full repository suites.

## Additional evidence supplied by the implementation agent

- Final `go test ./...`, `go test -race ./...`, `go vet ./...` and binary build:
  PASS with Go 1.27.4.
- Targeted HTTP restart race test after the fix: ten consecutive passes.
- Final real-manager test on 2026-11-30, Debian/systemd 257.13/cgroup v2:
  `TestSystemdLifecycle` PASS in 19.19s; graceful stop 1.22s, crash/automatic
  restart 2.50s, ignored SIGTERM/stop timeout 15.46s. Unit syntax PASS in 0.05s.
- That final run included the transport ownership fix and the assertion that the
  stopped cgroup is empty or deleted. It also checked actual cgroup membership,
  a setsid descendant, PID/start-time identities, persisted cancellation versus
  uncertain failure, instance-lock release and queued-job survival/execution.
- Real-manager tests are explicitly opt-in and are skipped by ordinary suites.
  No production service was installed and no host account was created.

## Finding and resolution

**M1 — Medium, resolved: intermittent HTTP restart test shutdown failure.**

The previous test used the shared default HTTP transport and stopped the service
without explicitly releasing its idle client connections. The reviewer reproduced
a five-second Shutdown timeout, causing the required race gate to fail even when
the task itself had completed. The relevant current fix locations are
`internal/service/service_linux_test.go:155`, `:209` and `:239`.

Required fix: give the test ownership of its transport, release idle connections
before planned shutdown, and retain the existing successful-shutdown assertions.
The implementation does this for both the original restart test and the new
systemd fixture client. Production timeouts and shutdown semantics are unchanged;
no cgroup, job-state or restart assertion was weakened. Targeted reviewer race
tests passed after the fix, and the implementation agent supplied passing full
checks and the final real-manager run. A specific StateNew connection was not
captured, so this report does not claim that as the uniquely established cause.

No further required fixes remain.

## Remaining limits

- The system account, filesystem namespace restrictions and complete privileged
  system-unit installation were not exercised. Syntax and the shipped lifecycle
  policy were validated; temporary user units supplied the actual crash evidence.
- Cleanup applies to processes remaining in the service cgroup. It does not
  establish malicious-process containment, prevent escape through another trusted
  manager, or recover external side effects.
- Per-task descendant cleanup while the service stays alive, credential/identity
  isolation and general benchmark/Codex providers remain gated on later work.
  Manual foreground execution still lacks systemd's service-level cleanup.
- Existing frontend build-tool audit limitations were not changed or re-audited.
  Hosted CI and real deployment acceptance are not claimed by this review.
