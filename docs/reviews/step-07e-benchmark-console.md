# Step 7e independent review — Benchmark console

- Baseline: `bfaeaca`; review date: 2026-12-05.
- Reviewer: separate review agent, independent of the implementation agent.
- Scope: capability-aware forms and structured benchmark evidence in the existing
  Svelte console, browser fixtures, opt-in actual-service browser acceptance,
  documentation and screenshots. No Go production code, API, schema, dependency
  or sandbox-permission changes.
- Final verdict: **PASS**. M1 is resolved and re-reviewed; final validation
  includes the actual-manager cleanup postcondition. No required fixes remain.

## Files and behavior reviewed

- `web/src/App.svelte`, `TaskForm.svelte`, `BenchmarkResults.svelte`, `tasks.ts`
  and `app.css`.
- `web/tests/console.spec.ts` and `benchmark-fixture.ts`, with the existing
  Playwright configuration, frontend build configuration and backend contracts.
- `README.md`, `docs/api.md`, `architecture.md`, `decisions.md`, `deployment.md`,
  `progress.md`, `roadmap.md` and `security.md`.
- `docs/screenshots/benchmark-desktop.png` and `benchmark-mobile.png`.

The complete diff and untracked files were reviewed. The catalog gates only two
known forms; failed catalog reads do not guess a fallback. Native number-input
constraints and JavaScript checks use advertised bounds, while backend validation
remains authoritative. No executable, mount, path or environment controls were
introduced.

Result handling distinguishes pending, unavailable, invalid/error, retained stale
evidence and terminal incomplete checkpoints. Job state remains distinct from
measurement completeness. Schema/version, job identity, field types, trial counts
and numeric ranges are checked before rendering. Generation checks reject late
selection responses and errors; session reset clears result data. Existing text
escaping, cookie/CSRF handling and CSP are preserved. Form labels, table headers,
status/error announcements and narrow-screen layout were inspected.

## Checks executed by the reviewer

- `npm --prefix web run check`: PASS, zero errors and warnings.
- Strict standalone TypeScript checking of both browser test files and `tasks.ts`:
  PASS, including after the final cleanup-postcondition change. The successful
  command ran from `web` with `--ignoreConfig --types node`; initial invocations
  lacked that standalone configuration and were corrected, without source or
  dependency changes.
- Four desktop browser tests with sandbox opt-in explicitly disabled: PASS
  (12.5s). They cover form validation/evidence, pending/missing/corrupt/interrupted
  results and 401 reset, late responses, and catalog failure/retry. This run used
  the implementation agent's rebuilt binary and the existing browser cache,
  before the subsequent fixture-cleanup changes.
- After the final cleanup-postcondition change, the ordinary desktop
  login/submission/log/resume/CSRF/logout test was independently rerun with
  sandbox opt-in disabled: PASS (3.6s), including normal child-process cleanup.
- Both committed screenshot candidates were independently inspected with
  `view_image`; their layouts are readable without visible horizontal overflow,
  and no authentication token is displayed.
- `git diff --check`: PASS.

The reviewer did not operate systemd services, execute the opt-in browser tests,
repeat full Go suites or rebuild the frontend/binary.

## Additional evidence supplied by the implementation agent

- Frontend check and build, rebuilt Go binary, standalone fixture TypeScript
  check, full Go ordinary/race tests and vet: PASS. Targeted webui/service tests
  also passed after the final asset build.
- Default browser suite: 20 PASS and four opt-in skips across HTTP/HTTPS desktop
  and mobile viewports (1.1m). Fixtures exercise uncommon UI states; they are not
  represented as real benchmark execution.
- Separate actual delegated-service browser run: all four projects PASS (9.8s),
  submitting three real SHA-256 trials through the form and reading records/logs
  again after browser reload.
- After the initial M1 cleanup fix, all four actual-service projects passed again
  (9.8s), including killing the systemd-run client while its service remained
  active. The final rerun including the independent cleanup postcondition passed
  all four projects in 9.6s with exit code 0. Each case confirmed the unit was
  active after the client received SIGKILL, then inactive or unknown after the
  cleanup hook. These actual-manager runs were executed by the implementation
  agent, not the reviewer.
- An initial browser regression exposed a dropdown SVG data URL blocked by the
  existing `img-src 'self'` policy. The implementation agent replaced it with a
  pure CSS chevron. Neither CSP nor console-error assertions were relaxed; the
  full browser rerun passed. Independent source review confirms that resolution.

All browser durations above are test timings, not controlled benchmark results.

## Finding and resolution

**M1 — Medium, resolved: temporary service cleanup depended on client liveness.**

The original `web/tests/console.spec.ts:66–72` placed the systemd unit stop inside
the systemd-run client's liveness condition. A client that exited before its
owned unit could leave that service running until RuntimeMaxSec. Checking only
exitCode also failed to distinguish a client already terminated by signal,
potentially waiting for an exit event that had already occurred.

The revised hook at `web/tests/console.spec.ts:66` always stops a named unit.
Its client-liveness check uses pid, exitCode and signalCode, and registers an exit
wait before stopping a live client. Stop failures propagate except for a normal
nonzero exit identifying the exact owned unit as not loaded under `LC_ALL=C`.

The real-browser regression at `web/tests/console.spec.ts:304` kills the owned
systemd-run client, awaits its exit, checks SIGKILL and verifies the unit remains
active. Re-review requested a further independent cleanup postcondition: merely
establishing that precondition would not catch a future skipped stop. The hook
now checks `systemctl is-active` outside the client-liveness condition and
requires an inactive or unknown unit, with command failures/signals rejected.
This makes resource cleanup observable rather than relying on the stop call's
presence. Source re-review and strict TypeScript checking passed. The final
actual-manager four-project regression passed with this postcondition; the
reviewer's ordinary desktop regression also passed with the final hook.

No other independent findings were identified.

## Remaining limits

- Desktop/mobile projects are Chromium viewport tests, not physical-phone,
  Safari/WebKit or remote-device acceptance. Screenshots show temporary HTTPS
  test services and UI behavior, not production deployment or comparative
  performance evidence.
- Polling remains the existing 1.5-second design. Selection generations discard
  stale replies but do not abort in-flight requests. The backend remains the
  authority for authentication, parameter constraints and execution capabilities.
- Evidence can remain incomplete after a crash; the UI does not infer success,
  resume trials or claim that unconfirmed processes are still running.
- Existing same-host-UID sandbox, trusted runtime, resource/retention and
  deployment limits remain unchanged. MP-SPDZ, Codex, SSE, cancellation/retry
  controls and arbitrary artifact retrieval are outside this step.
- No dependency was added or upgraded. Existing frontend dependency-audit
  limitations remain documented and were not re-audited here.
