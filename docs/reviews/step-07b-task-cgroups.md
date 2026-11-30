# Step 7b independent review — Optional per-task cgroups

- Baseline: `9fda2ee`; final review date: 2026-11-30.
- Reviewer: separate review agent, independent of the implementation agent.
- Scope: optional per-task lifecycle ownership, startup recovery and fail-closed
  queue handling. This step does not implement task identity or credential isolation.
- Final verdict: **PASS**. No remaining Critical, High or Medium findings; the
  sole Low documentation finding is resolved. No required fixes remain.

## Files and behavior reviewed

- `internal/runner/cgroup_linux.go`, `cgroup_linux_test.go` and `runner_linux.go`.
- `internal/service/service_linux.go`, `systemd_linux_test.go` and
  `task_cgroup_linux_test.go`.
- `internal/worker/worker.go` and `worker_test.go`.
- `cmd/remotedeck/main.go` and `deploy/systemd/task-cgroups.conf`, including its
  interaction with the existing base unit.
- README and `docs/api.md`, `architecture.md`, `decisions.md`, `deployment.md`,
  `progress.md`, `roadmap.md` and `security.md`.

The review covered the complete diff, including new files and relevant existing
runner, worker and service lifecycle code. It checked atomic UseCgroupFD placement,
directory descriptor cleanup, cgroup.kill and population checks, group removal,
startup ownership and residual-group handling, fatal error propagation, durable
failure before stopping claims, default-mode compatibility and test assertions.

The final enumeration change reads batches of 16 entries and retains at most eight
stale names. It validates names/count before any kill, avoiding the earlier full
directory allocation. The regression verifies that nine groups cause rejection
without cleanup. The optional drop-in grants delegation without replacing ExecStart;
operators retain their existing address, data directory and HTTPS configuration.

## Checks executed by the reviewer

- `go test -race ./internal/runner ./internal/worker ./internal/service`: PASS.
  Runner/worker results in that invocation were cached; service ran in 1.434s.
- Uncached runner race tests for unified paths, fail-closed execution and the
  nine-stale-group limit: PASS (`-count=1`, 1.007s).
- Uncached worker race regression proving supervision failure is persisted before
  the queue stops: PASS (`-count=1`, 1.016s).
- Uncached `TestTaskCgroupUnitSyntax`, checking the final two-property drop-in
  together with the base unit: PASS (0.04s).
- `go vet ./internal/runner ./internal/worker ./internal/service`: PASS.
- `git diff --check`: PASS.

The reviewer did not operate real systemd services or independently rerun the
full repository suites. Final documentation was checked against the supplied
execution results and the implementation's actual scope.

## Additional evidence supplied by the implementation agent

- Full `go test ./...`, `go test -race ./...`, `go vet ./...` and binary build:
  PASS with Go 1.27.4.
- The final service test binary was built with `go test -race -c` and run against
  real systemd with cgroup v2. Tests used the final batched enumeration and
  delegation configuration.
- `TestSystemdLifecycle`: PASS in 24.38s, including graceful stop 2.23s, main
  crash/restart 3.34s, stop timeout 15.43s and task-cgroup crash/restart 3.37s.
  This regressed the existing service cases after the fixture wiring changed.
- `TestTaskCgroupLifecycle`: PASS in 6.18s. Its five fixture cases passed in 5.09s
  total: successful exit 1.25s, nonzero exit 0.22s, timeout 2.22s, cancellation
  0.22s and cleanup failure 1.19s.
- These actual-manager tests cover escaped process-group descendants, subsequent
  queue execution, startup stale cleanup, rejection of unexpected groups and a
  real nested-group removal failure that leaves the next job queued. The crash
  case verifies old descendants are gone before replacement-service database use.
- Real-manager tests are opt-in and skipped by ordinary test suites. No privileged
  system-unit installation or production exposure was performed.

## Finding and resolution

**L1 — Low, resolved: startup probe claim exceeded what the probe exercises.**

At `docs/deployment.md:235` and `:236`, the original wording said startup tested
recursive process killing with `/usr/bin/true`. That process exits before the
probe writes cgroup.kill; startup verifies interface availability and permissions,
not killing a live descendant tree. The wording now correctly identifies the
cgroup.kill interface probe. Actual descendant cleanup evidence remains attributed
to the opt-in integration tests. Re-review confirmed this correction and the
matching explanation in `docs/progress.md`.

No implementation defects requiring changes were identified in this review.

## Remaining limits

- Tasks still share the service UID, working directory and accessible private
  files. A malicious same-UID task can read credentials or interfere with/migrate
  cgroups. This is lifecycle ownership for trusted approved executables, not a
  security sandbox; general benchmark/Codex providers remain disabled.
- Full system-unit account/filesystem hardening and privileged deployment were
  not exercised. Temporary delegated user services validate the lifecycle paths;
  deployment acceptance is still separate work.
- Kernel-stuck processes can prevent reaping. No bound is established for
  uninterruptible kernel I/O, machine failure or recovery of external side effects.
- No per-job resource quotas or new public cancellation API were introduced.
  Existing frontend build-tool audit limitations were unchanged and not re-audited.
