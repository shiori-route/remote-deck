# Architecture baseline

Status: first-milestone implementation exists; review/test status lives in `progress.md`.

## Components and directories

One Linux Go process owns an HTTP API and one sequential worker. SQLite is the
durable queue, not a second in-memory queue. The worker polls for queued jobs;
submission does not depend on a notification being delivered.

```text
cmd/remotedeck/       configuration, startup, signals, HTTP/TLS lifecycle
internal/service/    private storage, instance lock, server/worker lifecycle
internal/job/        job model and state invariants
internal/store/      SQLite schema and transactional operations
internal/task/       capability-scoped task catalog and parameter validation
internal/benchmark/  bounded atomic result checkpoints, safe result reads
internal/runner/     process groups, optional task cgroups/sandbox, bounded logs
internal/worker/     durable claim → execute → complete loop
internal/api/        versioned HTTP handlers
internal/auth/       private operator token lifecycle and bearer verification
internal/webui/      embedded static console and response security headers
web/                Svelte/TypeScript source, lockfile, build and browser tests
deploy/systemd/      service-level lifecycle and deployment hardening
docs/                contracts, decisions, risks, progress and reviews
```

Use `net/http`, `database/sql`, `os/exec` and `log/slog`. A SQLite driver is the
only runtime library dependency (`mattn/go-sqlite3`, approved). Avoid a
generic repository layer. Worker and API use concrete, small storage operations.

## State and delivery semantics

Allowed first-milestone transitions: `queued → running`, then
`running → succeeded | failed | cancelled | timed_out`.
`cancelled` represents shutdown cancellation initially; no public cancel endpoint.
Terminal states cannot be updated or automatically requeued. Each transition and
the matching job update commit in one transaction. `attempt` starts at 0 and
becomes 1 on claim. Retries will require a separate design.

Submission is durable only after the transaction commits. An HTTP disconnect
after commit can leave the caller unsure whether submission succeeded. There is
no idempotency key yet; resubmitting creates a new job.

The claim is persisted before starting a process. A crash between claim and spawn
can therefore produce a failed job that never ran. A crash after spawn can leave
unknown external effects. Startup marks leftover `running` jobs `failed` with an
interruption explanation, never relaunching them. Queued jobs remain eligible.
This is at most one launch attempt per job in normal single-service operation,
not exactly-once execution or guaranteed completion.

Hold a Linux advisory lock on the data directory for the entire service lifetime
to reject a second instance. Do not use saved PIDs as evidence of process ownership.
Manual foreground execution can leave descendants running after a hard crash.
The systemd unit places service/worker/children in one cgroup, gives the main
process SIGTERM first, and kills remaining group members on main exit or stop
timeout. Real tests cover graceful stop, SIGKILL of the main process with automatic
restart, and a main process ignoring SIGTERM. The new instance verifies old test
descendants are gone before opening storage and processing the queued job.

This is service-level ownership, not a per-task sandbox. A child that creates a
new session stays in the service cgroup but, in default mode, can survive an
individual job process-group cleanup while the service remains alive. Optional
`-task-cgroups` adds a dedicated child cgroup for each job using atomic process
placement. Completion kills all remaining descendants, confirms population zero
and removes the group before returning a result. Cleanup/placement failure stops
the worker after persisting failure; later queued jobs remain untouched.

Under the data-directory lock, startup reclaims known stale job groups before
opening SQLite/reconciling job rows. Unexpected subtrees or cleanup failures stop
startup. No database schema or public task API change is needed. General commands
still require provider-specific input, executable and workspace policies. Cgroups
provide lifecycle ownership; optional Bubblewrap namespaces add offline access
isolation as described below. Default mode exposes fixed `uname`; sandbox mode
adds the fixed SHA-256 benchmark. Long-running fault fixtures exist only in tests.

## Optional offline task sandbox

`-task-sandbox -workspace-dir <private-root>` requires `-task-cgroups`.
Startup validates mount sources, initializes cgroups and runs a real sandboxed
`true` probe before creating credentials, opening SQLite or listening. Failure
refuses startup; no fallback to host execution is available.

Each job gets a new exclusive directory mounted through a directory descriptor
at `/work`. The parent captures logs through pipes into the private data root.
Only fixed trusted Debian runtime directories are mounted read-only. Bubblewrap
creates required user, mount, PID, network, IPC, UTS and cgroup namespaces, drops
capabilities, disables nested user namespaces, clears the environment and hides
host service files and communication sockets. Cgroups still own the complete
Bubblewrap/task tree and supervise timeout, cancellation and cleanup.

Workspace contents remain on disk after completion; no public artifact endpoint,
retention or disk quota is added. The service and tasks retain the same host UID;
namespace access isolation is the approved initial boundary, not distinct host
accounts or protection from another unsandboxed same-UID process. See security
for runtime trust assumptions and deployment for tested prerequisites.

## Initial schema contract

Store timestamps as UTC RFC3339Nano strings; ordering uses a monotonic SQLite row
sequence instead of timestamp text. IDs are 128-bit random lowercase hex strings.

`jobs`:

| Column | Type / invariant |
| --- | --- |
| sequence | INTEGER PRIMARY KEY AUTOINCREMENT; FIFO and pagination cursor |
| id | TEXT UNIQUE NOT NULL |
| task_type | TEXT NOT NULL; validated provider name |
| parameters | TEXT NOT NULL; canonical JSON object |
| state | TEXT NOT NULL; checked lifecycle enum |
| created_at | TEXT NOT NULL |
| started_at, completed_at | nullable TEXT; constrained by state |
| attempt | INTEGER NOT NULL; 0 queued, 1 after claim |
| exit_code | nullable INTEGER; unavailable for unstarted or interrupted jobs |
| error | TEXT NOT NULL; empty until an error occurs |
| timeout_seconds | INTEGER NOT NULL CHECK > 0; provider-owned |
| log_name | TEXT NOT NULL; derived from job ID, never client-supplied |

`job_events`: integer primary key, job ID foreign key, nullable previous state,
new state, timestamp, explanation. Insert an initial queued event on submission.
Indexes: `jobs(state, sequence)` for FIFO claims and `job_events(job_id, id)`.
Use versioned transactional schema migrations (`PRAGMA user_version`), foreign
keys, WAL, FULL synchronous mode and a bounded busy timeout. Initially one SQL
connection serializes short transactions. Atomically claim the oldest queued job
and insert its event. Status updates use an expected-state predicate.

## Logs and bounds

Use one combined stdout/stderr file per job under a private data directory.
Preserve raw bytes; ordering between the two streams is unspecified. Logs are
persisted independently of HTTP clients. Enforce a 4 MiB per-job cap, drain and
discard excess bytes, and fail the job explicitly if its output was truncated.
Sync and close the file before publishing the terminal state; persistence errors
must prevent a successful result. A crash can lose the last buffered/filesystem
output; there is no transaction spanning SQLite and the log file.

Read logs in bounded byte chunks (up to 64 KiB) with an offset. Byte offsets may
split UTF-8; clients must decode incrementally. Missing logs before worker start
are empty; missing logs after completion indicate a storage error.

Bound request bodies, history pages, HTTP timeouts, active execution and queued
jobs (100 queued initially). Disk usage still grows with retained history;
retention and quotas are subsequent work. Stop execution on terminal persistence
failure instead of proceeding with unrecorded outcomes.

## Benchmark execution evidence

The service creates one task catalog for both API submission and worker recovery.
Only a successfully initialized sandbox enables sha256-benchmark. The runner also
rejects benchmark plans without a sandbox and task cgroups. Disabling sandbox
mode on restart cannot cause queued benchmarks to run on the host.

A benchmark expands into 1–10 serial trials within one persisted job and one total
deadline. Each trial gets a random execution ID, its own cgroup and fresh sandbox
workspace. The parent supplies a bounded zero stream on stdin and captures raw
output in the existing bounded log. These are measured repetitions, not retries.
Failed trials are retained and stop later trials. Serial execution excludes other
RemoteDeck jobs in the same instance, not unrelated host workloads.

Service-authored versioned JSON checkpoints live at `<data>/<job-id>.benchmark.json`.
Write a private exclusive temporary file, fsync, rename and fsync the directory.
Before publishing a completed trial checkpoint, fsync the raw log. Checkpoints
contain exact command/input/environment, trial times/status/exit codes and raw-log
byte ranges; task-generated files are never traversed to collect these results.
Reports are bounded, authenticated and read with nofollow/nonblocking regular-file
checks. No SQLite migration or public arbitrary-file download is needed.

SQLite remains the authoritative lifecycle store. Result checkpoints and job
transitions cannot commit atomically: an interrupted job may have partial or
complete execution evidence. Recovery does not rewrite or resume trials. A hard
crash during a checkpoint leaves the last committed snapshot plus possibly an
unexposed .tmp file. Retention, artifact metadata and explicit retries are later
steps; no completed benchmark is invented from an interrupted checkpoint.

## Browser task submission and results

The existing embedded Svelte client now separates the supported task form and
benchmark evidence view. The API catalog controls availability; the client
understands system-info and the version-1 SHA-256 parameter schema. It does not
invent a fallback task when catalog loading fails or construct arbitrary command
forms from unknown task definitions. No backend API or schema changes are needed.

The client polls job details, benchmark evidence and log offsets with bounded
per-refresh work. Selection/session generation checks apply to evidence responses
and errors as well as logs. Report structure and job identity are checked before
rendering; malformed evidence cannot be displayed as a successful measurement.
Job state stays authoritative, including when a completed checkpoint precedes a
failed crash-reconciled job. Requests that fail retain an explicitly stale prior
snapshot and retry on the usual polling interval. Auth loss clears client data.
