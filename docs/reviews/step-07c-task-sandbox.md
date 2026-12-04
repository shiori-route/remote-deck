# Step 7c independent review — Offline Bubblewrap access isolation

- Baseline: `0b0e650`; final review date: 2026-12-04.
- Reviewer: separate review agent, independent of the implementation agent.
- Scope: the approved optional Bubblewrap dependency and same-host-UID namespace
  access isolation, with mandatory task cgroups and fresh private workspaces.
- Final verdict: **PASS**. The sole Medium finding is resolved; no remaining
  Critical, High or Medium findings and no required fixes remain.

## Files and behavior reviewed

- `internal/runner/sandbox_linux.go`, `sandbox_linux_test.go` and `runner_linux.go`.
- `internal/service/service_linux.go`, `sandbox_linux_test.go`,
  `systemd_linux_test.go` and `task_cgroup_linux_test.go`.
- `cmd/remotedeck/main.go` and `deploy/systemd/task-sandbox.conf`, including its
  interaction with the existing base service and task-cgroup drop-in.
- README and `docs/api.md`, `architecture.md`, `decisions.md`, `deployment.md`,
  `progress.md`, `roadmap.md` and `security.md`.
- Relevant existing cgroup, worker, task registry, storage startup and service
  shutdown code.

The review covered the complete diff, including untracked new files. It checked
bidirectional path overlap validation, canonical runtime/workspace paths, trusted
runtime assumptions, exclusive workspace creation, the pinned workspace descriptor,
mount and environment policy, namespace requirements, absence of permissive
fallback, startup ordering, cgroup ownership of the Bubblewrap/process tree,
timeout/cancellation/crash cleanup and failure-path assertions.

The profile mounts only the selected public runtime trees read-only and the
current workspace as persistent writable host storage. Task logs use pipes;
the profile supplies no host data-directory descriptor. Workspace outputs remain
on disk and are explicitly untrusted. The task registry still exposes only uname;
no general command or network-enabled Codex profile was added.

## Checks executed by the reviewer

- `go test -race ./internal/runner ./internal/service ./internal/worker`: PASS
  using cached results for those unchanged inputs at the time of the invocation.
- `go vet ./internal/runner ./internal/service ./internal/worker`: PASS.
- After the finding was fixed, uncached `TestSandboxConfig` with `-race -count=1`:
  PASS (1.008s).
- Uncached runner `TestSandboxMountValidation` and `TestSandboxProfile` with
  `-race -count=1`: PASS (1.010s).
- Uncached `TestTaskCgroupUnitSyntax`, verifying the base unit with both cgroup
  and sandbox drop-ins: PASS (0.04s).
- `git diff --check`: PASS.

The reviewer did not operate real systemd services or independently repeat the
implementation agent's full repository checks or mutation experiment.

## Additional evidence supplied by the implementation agent

- Full `go test ./...`, `go test -race ./...`, `go vet ./...` and binary build:
  PASS with Go 1.27.4.
- Actual-manager tests used a race-instrumented service test binary and temporary
  non-root user services with delegated cgroups. `TestSandboxLifecycle` passed in
  5.47s; `TestSystemdLifecycle` passed in 28.55s, including sandbox crash/restart
  in 3.54s and all prior lifecycle scenarios; `TestTaskCgroupLifecycle` passed
  in 6.16s.
- The sandbox cases exercise credential paths and symlinks, proc-root access,
  environment and descriptor filtering, runtime mount read-only flags, network
  and PID isolation, capabilities, nested-userns refusal, workspace persistence
  and separation, successful/nonzero exit, timeout, cancellation, descendant
  death, cgroup removal and refusal of a host-only executable.
- The startup failure case uses `SystemCallFilter=~unshare` and asserts a sandbox
  startup probe error before credentials or SQLite exist. An earlier
  RestrictNamespaces experiment was replaced because it stopped at the preceding
  cgroup clone3 probe and did not establish the intended sandbox failure path.
- To validate M1's fix, the implementation agent used a temporary Go build overlay
  removing the two new configuration guards, without modifying repository source.
  The corrected test failed as expected. This expected mutation failure is evidence
  that the test detects guard removal, not a failure of the accepted implementation.
- No privileged production service, account or public deployment was installed.
  Ordinary suites explicitly skip the separately executed actual-manager tests.

## Finding and resolution

**M1 — Medium, resolved: invalid listener configuration masked missing sandbox guards.**

The initial `TestSandboxConfig` in `internal/service/sandbox_linux_test.go:20`
left Address empty for every case. Even if both new sandbox configuration guards
were removed, transport validation would still reject the empty address before
storage initialization. The test would therefore pass without verifying the
required sandbox/workspace configuration checks.

Required fix: use an otherwise valid address and assert the intended configuration
error, while preserving the assertion that rejected configuration creates no data
directory. The final test sets `127.0.0.1:0` at line 25, checks the exact sandbox
or workspace error at lines 32 and 36, and retains the storage check at line 39.
Independent uncached race testing passed after the fix. The implementation agent's
guard-removal mutation failed as expected. Re-review confirmed no production
guard, timeout, cleanup requirement or success assertion was weakened.

No further implementation or testing defects requiring changes were identified.

## Remaining limits

- This is namespace access isolation with the same host UID, as explicitly
  approved. It does not create separate host task accounts or protect against
  other unsandboxed processes of the service account.
- Bubblewrap and visible runtime trees are administrator-maintained trusted public
  inputs. Top-level permissions and configured-path overlap checks do not audit
  all descendant ownership, ACLs, hard-link aliases, sockets or nested mounts.
- Kernel vulnerabilities, resource exhaustion, disk/memory/CPU quotas and
  workspace retention are outside this step. Workspace files can contain hostile
  symlinks and must not be blindly traversed by future artifact/provider code.
- Temporary user services do not establish full privileged system-unit deployment
  acceptance. Account provisioning, filesystem hardening and real deployment
  paths still require acceptance on the target host.
- Codex networking, provider credentials and shared Git metadata require a
  separately reviewed profile. General-purpose task capabilities remain disabled.
  Existing frontend build-tool audit limitations were unchanged and not re-audited.
