package runner

import (
	"context"
	"errors"
	"os"
	"time"

	"remotedeck/internal/benchmark"
	"remotedeck/internal/job"
	"remotedeck/internal/task"
)

// Zero input is generated in the parent's bounded stdin-copy buffer, never a
// size-dependent allocation or a host file mounted into the task.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func (r Runner) runBenchmark(parent context.Context, id string, spec task.Spec, output *limitedWriter, logFile *os.File) (Result, *benchmark.Report) {
	plan := spec.Benchmark
	report := &benchmark.Report{Version: 1, JobID: id, Executable: spec.Executable, Args: append([]string{}, spec.Args...),
		Environment: []string{"PATH=/usr/bin:/bin", "LANG=C", "HOME=/work"}, Input: "zero bytes on stdin", InputBytes: int64(plan.SizeMiB) << 20,
		RequestedRuns: plan.Repeat, TimeoutSeconds: plan.TimeoutSeconds, TimingScope: "wall clock including workspace/sandbox/process startup, stdin delivery and descendant cleanup; excludes report checkpoint fsync",
		State: job.Running, Runs: []benchmark.Run{}}
	ctx, cancel := context.WithTimeout(parent, spec.Timeout)
	defer cancel()
	result := Result{State: job.Succeeded}
	for i := 1; i <= plan.Repeat; i++ {
		if ctx.Err() != nil {
			result = benchmarkCancellation(ctx.Err())
			break
		}
		run := benchmark.Run{Index: i, ExecutionID: job.NewID(), StartedAt: time.Now().UTC(), State: job.Running, LogStart: int64(MaxLogBytes - output.remaining), LogEnd: int64(MaxLogBytes - output.remaining)}
		report.Runs = append(report.Runs, run)
		if err := benchmark.Save(r.Directory, report); err != nil {
			return benchmarkStorageFailure(err), report
		}
		started := time.Now()
		run.StartedAt = started.UTC()
		result = r.execute(ctx, run.ExecutionID, spec, output)
		completed := time.Now().UTC()
		run.ElapsedNS = time.Since(started).Nanoseconds()
		run.CompletedAt, run.State, run.ExitCode, run.Error = &completed, result.State, result.ExitCode, result.Error
		run.LogEnd = int64(MaxLogBytes - output.remaining)
		report.Runs[len(report.Runs)-1] = run
		// A completed checkpoint must never refer to log bytes that were not
		// flushed. On a crash the last in-progress checkpoint remains explicit.
		if err := logFile.Sync(); err != nil {
			return benchmarkStorageFailure(errors.Join(result.FatalError, err)), report
		}
		if err := benchmark.Save(r.Directory, report); err != nil {
			return benchmarkStorageFailure(errors.Join(result.FatalError, err)), report
		}
		if result.State != job.Succeeded || result.FatalError != nil || output.err != nil || output.truncated {
			break
		}
	}
	return result, report
}

func benchmarkCancellation(err error) Result {
	if errors.Is(err, context.DeadlineExceeded) {
		return Result{State: job.TimedOut, Error: "benchmark total deadline exceeded"}
	}
	return Result{State: job.Cancelled, Error: "service shutting down"}
}

func benchmarkStorageFailure(err error) Result {
	return Result{State: job.Failed, Error: "benchmark result persistence failed", FatalError: err}
}
