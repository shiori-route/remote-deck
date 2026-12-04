# Step 7d independent review — Fixed sandboxed benchmark

- Baseline: `4f4616a`; final review date: 2026-12-05.
- Reviewer: separate review agent, independent of the implementation agent.
- Scope: sandbox-only SHA-256 benchmark catalog, strict bounded parameters,
  serial trials with one total deadline, durable execution evidence and an
  authenticated results endpoint, plus task-title compatibility in the existing
  console. No database schema or dependency changes; no benchmark submission
  form or structured results view.
- Final verdict: **PASS**. No independent review findings or required fixes.
  One implementation self-review Medium issue was fixed and independently
  re-reviewed before completion, as recorded below.

## Files and behavior reviewed

- `internal/task/task.go` and `task_test.go`.
- `internal/benchmark/report_linux.go` and `report_linux_test.go`.
- `internal/runner/runner_linux.go`, `benchmark_linux.go` and
  `benchmark_linux_test.go`.
- `internal/api/api.go` and `benchmark_test.go`.
- `internal/worker/worker.go` and `worker_test.go`.
- `internal/service/service_linux.go`, `sandbox_linux_test.go` and
  `systemd_linux_test.go`.
- `web/src/App.svelte` and `web/tests/console.spec.ts`, with surrounding UI
  refresh/rendering code and existing Playwright project configuration.
- `README.md` and `docs/api.md`, `architecture.md`, `decisions.md`,
  `deployment.md`, `progress.md`, `roadmap.md` and `security.md`.
- Relevant existing sandbox, cgroup, process, log, authentication and storage
  interfaces and tests.

The review covered the complete diff, including untracked files. API submission
and worker recovery share the capability catalog, and the runner independently
rejects benchmark plans without sandbox/cgroup capabilities. Disabling the
catalog fails queued benchmark definitions without executing them, while
historical results remain readable.

The registered provider fixes the executable and argv; clients supply only
strictly validated integer input size, repetition count and total timeout.
Input generation uses bounded memory. Each trial receives a fresh execution ID,
workspace and cgroup. The deadline context is created outside the repetition
loop and inherited by every execution. Failure, cancellation, output failure or
supervisory failure stops subsequent trials.

The review checked pre/post-trial checkpoints, raw-log byte ranges, log sync
before completed checkpoints, atomic private report replacement and directory
sync, and final report publication before SQLite completion. Failed persistence
or supervision does not manufacture a complete report. Interrupted evidence is
preserved, with SQLite state returned separately as authoritative. Results use
fixed validated filenames, authenticated access, bounded reads, nofollow and
regular-file ownership/mode/link checks; task workspace output is not traversed.

## Checks executed by the reviewer

- Uncached `go test -race ./internal/benchmark ./internal/task ./internal/runner
  ./internal/api ./internal/worker -count=1`: PASS. Runner package: 6.620s.
- `go vet ./internal/benchmark ./internal/task ./internal/runner ./internal/api
  ./internal/worker`: PASS.
- After the final test-only addition, uncached
  `go test -race ./internal/runner -run
  '^TestBenchmarkSharesTotalDeadlineAcrossTrials$' -count=1`: PASS (3.011s).
- `git diff --check`: PASS.

The additional deadline test was independently re-reviewed. Its internal sleep
fixture completes individual trials within the budget but cannot complete all
ten within the shared budget. Assertions require an earlier successful trial,
multiple attempts, a timed-out overall result and fewer than ten trials, so
resetting the deadline for each trial would fail the test. This fixture does not
add a publicly registered executable or bypass the production capability gate.

The reviewer did not operate real systemd services or independently repeat full
repository tests, frontend/browser checks or the binary build.

## Additional evidence supplied by the implementation agent

- Full `go test ./...`, `go test -race ./...`, `go vet ./...` and binary build:
  PASS with Go 1.27.4. The implementation agent also reported a later full ordinary
  suite PASS; the final deadline-test addition received the separate reviewer
  race run recorded above.
- A race-instrumented test binary in temporary actual-manager services passed
  `TestSandboxLifecycle` in 5.73s, including the real three-trial HTTP benchmark,
  digest/raw-log range verification, results retrieval and service reopen
  subtest (0.17s).
- `TestSystemdLifecycle` passed in 32.71s, including benchmark crash/restart
  (3.48s) and all prior lifecycle cases. The benchmark crash fixture substitutes
  a test-only long-running Python process to exercise checkpoint preservation,
  descendant cleanup and restart behavior. Production continues to use the
  fixed SHA-256 executable.
- After the task-title compatibility fix, Svelte check passed with zero errors
  and warnings; Vite build and the Go binary build embedding the updated assets
  passed. Tests for `internal/webui` and `internal/service` also passed.
- The full existing Playwright suite passed all four projects in 17.0s:
  HTTP desktop (4.3s), HTTPS desktop (2.7s), HTTPS mobile (3.1s) and HTTP mobile
  (4.4s), including the added history/detail task-title assertions. Initial
  launch attempts encountered missing browsers in the default and an older
  temporary cache; the successful run used an existing complete browser cache.
  No browser or dependency download/installation was required.
- Existing MP-SPDZ research directories were inspected read-only, without
  execution or modification. No new package installation or production
  deployment was performed.

Actual-manager tests are opt-in and skipped by ordinary suites. Their durations
are test execution evidence, not benchmark performance results.

## Findings and required fixes

No independent review findings or required fixes remain. The final deadline
test-only addition preserves the PASS verdict.

The implementation agent's final self-check found a **Medium** compatibility
issue: history and detail titles were hard-coded to system-info, so a benchmark
submitted through the new API would be mislabeled in the existing console.
The fix adds `taskName` in `web/src/App.svelte:29` and applies it to the history
title at line 174 and detail title at line 184. Known types receive their proper
labels; unknown types remain literal Svelte-escaped text. Submission behavior
and log handling are unchanged.

Independent re-review covered both rendering sites and the display-only fixture
in `web/tests/console.spec.ts:131`. The fixture replaces task types in history
and detail responses and asserts both visible labels. It does not claim to
execute a benchmark through the browser; the real workload remains covered by
the separate Go integration evidence. No existing assertions were weakened.

## Remaining limits

- This is an end-to-end smoke workload. Timings include workspace/sandbox/process
  startup, stdin delivery and descendant cleanup, and exclude checkpoint fsync.
  No pure hashing or MP-SPDZ throughput claim follows from these tests.
- The execution deadline is shared across trials; cleanup and synchronous
  filesystem operations still have to finish. It is not a hard upper bound on
  response time under kernel or storage stalls.
- JSON checkpoints and SQLite transitions are separate commits. Consumers must
  use `job_state` and retain uncertainty after a crash rather than infer job
  success from a checkpoint alone. No automatic retry or trial resumption exists.
- Serial execution provides exclusivity only within this service instance.
  Host-wide reservations, CPU pinning, warm-up, tool-version inventory, resource
  quotas and retention remain unimplemented.
- Same-host-UID sandbox limitations, trusted runtime contents and full privileged
  deployment acceptance remain as documented in step 7c. Report readers assume
  the private service data root remains trusted.
- Browser benchmark submission/results, arbitrary artifact retrieval, MP-SPDZ
  process/network/input policies and Codex credentials remain separate work.
  Existing frontend audit limitations were unchanged and not re-audited.
