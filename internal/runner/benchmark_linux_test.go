package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"remotedeck/internal/benchmark"
	"remotedeck/internal/job"
	"remotedeck/internal/task"
)

func TestBenchmarkRejectsUnsandboxedExecution(t *testing.T) {
	spec, err := (task.Catalog{Benchmarks: true}).Resolve("sha256-benchmark", []byte(`{"size_mib":1,"repeat":1,"timeout_seconds":1}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []Runner{{Directory: t.TempDir()}, {Directory: t.TempDir(), Sandbox: &Sandbox{}}} {
		if result := r.Run(context.Background(), job.NewID(), spec); result.State != job.Failed || result.ExitCode != nil {
			t.Fatalf("ran outside sandbox: %+v", result)
		}
		files, err := os.ReadDir(r.Directory)
		if err != nil || len(files) != 0 {
			t.Fatal("rejected benchmark created files")
		}
	}
}

// Exercise orchestration failures without requiring a delegated cgroup. The
// public Runner.Run boundary and real sandbox path are tested separately.
func TestBenchmarkFailureCheckpoints(t *testing.T) {
	for _, mode := range []string{"fail", "sleep", "cancel", "persistence"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			id := job.NewID()
			f, err := os.OpenFile(filepath.Join(dir, id+".log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			spec := helper(t, "fail")
			if mode == "sleep" {
				spec = helper(t, "sleep")
			}
			spec.Timeout = time.Second
			spec.Benchmark = &task.Benchmark{SizeMiB: 1, Repeat: 3, TimeoutSeconds: 1}
			if mode == "persistence" {
				if err := os.Mkdir(filepath.Join(dir, id+".benchmark.json.tmp"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			out := &limitedWriter{dst: f, remaining: MaxLogBytes}
			result, report := (Runner{Directory: dir}).runBenchmark(ctx, id, spec, out, f)
			if mode == "persistence" {
				if result.FatalError == nil || out.remaining != MaxLogBytes {
					t.Fatalf("ran despite checkpoint failure: %+v", result)
				}
				return
			}
			if mode == "cancel" {
				if result.State != job.Cancelled || len(report.Runs) != 0 {
					t.Fatalf("cancelled: %+v %+v", result, report)
				}
				return
			}
			want := job.Failed
			if mode == "sleep" {
				want = job.TimedOut
			}
			if result.State != want || result.FatalError != nil || len(report.Runs) != 1 {
				t.Fatalf("failure lost or repeated: %+v %+v", result, report)
			}
			if mode == "fail" && (result.ExitCode == nil || *result.ExitCode != 7) {
				t.Fatalf("exit code %+v", result)
			}
			saved, err := benchmark.Read(dir, id)
			if err != nil || len(saved.Runs) != 1 || saved.Runs[0].State != want || saved.Runs[0].CompletedAt == nil || saved.Runs[0].ElapsedNS <= 0 {
				t.Fatalf("checkpoint: %+v %v", saved, err)
			}
		})
	}
}

func TestBenchmarkSharesTotalDeadlineAcrossTrials(t *testing.T) {
	dir := t.TempDir()
	id := job.NewID()
	f, err := os.OpenFile(filepath.Join(dir, id+".log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Each trial is shorter than the budget; all ten together exceed it. Using
	// sleep avoids the race runtime's helper-process exit delay changing the test.
	spec := task.Spec{Executable: "/usr/bin/sleep", Args: []string{"0.3"}, Timeout: 2 * time.Second, Benchmark: &task.Benchmark{SizeMiB: 1, Repeat: 10, TimeoutSeconds: 2}}
	started := time.Now()
	result, report := (Runner{Directory: dir}).runBenchmark(context.Background(), id, spec, &limitedWriter{dst: f, remaining: MaxLogBytes}, f)
	if result.State != job.TimedOut || result.FatalError != nil || len(report.Runs) < 2 || len(report.Runs) >= 10 || report.Runs[0].State != job.Succeeded {
		t.Fatalf("deadline reset per trial: %+v %+v", result, report)
	}
	if elapsed := time.Since(started); elapsed > 4*time.Second {
		t.Fatalf("total deadline exceeded: %s", elapsed)
	}
}
