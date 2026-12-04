// Package runner executes approved tasks and persists bounded combined output.
// It requires a private service-owned directory; process groups are not a sandbox.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"remotedeck/internal/benchmark"
	"remotedeck/internal/job"
	"remotedeck/internal/task"
)

const MaxLogBytes = 4 << 20

type Result struct {
	State      job.State
	ExitCode   *int
	Error      string
	FatalError error // Supervisory failure: persist a failed outcome and stop the worker.
}
type Runner struct {
	Directory string
	Cgroups   *Cgroups
	Sandbox   *Sandbox
}

// Run only accepts server-resolved specs. Unsandboxed jobs use Directory as cwd.
func (r Runner) Run(ctx context.Context, id string, spec task.Spec) Result {
	if !job.ValidID(id) || !filepath.IsAbs(spec.Executable) || spec.Timeout <= 0 {
		return failure("invalid execution specification")
	}
	if spec.Benchmark != nil && (!spec.Benchmark.Valid() || spec.Timeout != time.Duration(spec.Benchmark.TimeoutSeconds)*time.Second || r.Sandbox == nil || r.Cgroups == nil) {
		return failure("benchmark requires valid parameters and sandboxed task cgroups")
	}
	f, err := os.OpenFile(filepath.Join(r.Directory, id+".log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return failure("cannot create task log")
	}
	output := &limitedWriter{dst: f, remaining: MaxLogBytes}
	var result Result
	var report *benchmark.Report
	if spec.Benchmark != nil {
		result, report = r.runBenchmark(ctx, id, spec, output, f)
	} else {
		result = r.execute(ctx, id, spec, output)
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	// A durable new file also requires persisting its directory entry.
	dirErr := syncDirectory(r.Directory)
	if output.err != nil || syncErr != nil || closeErr != nil || dirErr != nil {
		result.State = job.Failed
		result.Error = "task log persistence failed"
	} else if output.truncated {
		result.State = job.Failed
		result.Error = "task output exceeded 4 MiB; log truncated"
	}
	if report != nil && result.FatalError == nil {
		report.Complete, report.State = true, result.State
		if err := benchmark.Save(r.Directory, report); err != nil {
			return benchmarkStorageFailure(err)
		}
	}
	return result
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (r Runner) execute(parent context.Context, id string, spec task.Spec, output io.Writer) Result {
	if parent.Err() != nil {
		return benchmarkCancellation(parent.Err())
	}
	ctx, cancel := context.WithTimeout(parent, spec.Timeout)
	defer cancel()
	cmd := exec.Command(spec.Executable, spec.Args...)
	cmd.Dir = r.Directory
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	if r.Sandbox != nil {
		if r.Cgroups == nil {
			return supervisionFailure(errors.New("task sandbox requires task cgroups"))
		}
		var workspace *os.File
		var err error
		cmd, workspace, err = r.Sandbox.command(id, spec)
		if err != nil {
			return supervisionFailure(fmt.Errorf("prepare sandbox: %w", err))
		}
		defer workspace.Close()
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if spec.Benchmark != nil {
		cmd.Stdin = io.LimitReader(zeroReader{}, int64(spec.Benchmark.SizeMiB)<<20)
	}
	var scope *taskCgroup
	if r.Cgroups != nil {
		var err error
		scope, err = r.Cgroups.create(id)
		if err != nil {
			return supervisionFailure(err)
		}
		cmd.SysProcAttr.UseCgroupFD = true
		cmd.SysProcAttr.CgroupFD = int(scope.directory.Fd())
	}
	cmd.Stdout = output
	cmd.Stderr = output         // same comparable writer: os/exec uses one copy goroutine
	cmd.WaitDelay = time.Second // bound escaped descendants holding an output pipe
	if err := cmd.Start(); err != nil {
		if scope != nil {
			cleanupErr := scope.cleanup()
			return supervisionFailure(errors.Join(err, cleanupErr))
		}
		return failure("task process could not start")
	}
	// Observe exit without reaping: the leader reserves its PID until group
	// cleanup finishes, so a reused PID cannot cause us to signal another job.
	exited := make(chan error, 1)
	go func() { exited <- waitWithoutReaping(cmd.Process.Pid) }()
	var observeErr error
	var reason error
	select {
	case observeErr = <-exited:
	case <-ctx.Done():
		reason = ctx.Err()
		kill := func() error {
			if scope != nil {
				return scope.kill()
			}
			return killGroup(cmd.Process.Pid)
		}
		if err := kill(); err != nil {
			_ = cmd.Process.Kill()
			observeErr = err
		}
		observeErr = errors.Join(observeErr, <-exited)
	}
	var cleanupErr error
	if scope != nil {
		cleanupErr = scope.cleanup()
	} else {
		cleanupErr = killGroup(cmd.Process.Pid)
	}
	waitErr := cmd.Wait()
	result := Result{State: job.Succeeded}
	if cmd.ProcessState != nil {
		code := cmd.ProcessState.ExitCode()
		result.ExitCode = &code
	}
	switch {
	case observeErr != nil || cleanupErr != nil:
		result.State = job.Failed
		result.Error = "process group cleanup failed"
	case errors.Is(reason, context.DeadlineExceeded):
		result.State = job.TimedOut
		result.Error = "task deadline exceeded"
	case reason != nil:
		result.State = job.Cancelled
		result.Error = "service shutting down"
	case waitErr != nil:
		result.State = job.Failed
		result.Error = "task process failed"
	}
	if scope != nil && cleanupErr != nil {
		result.FatalError = cleanupErr
		result.Error = "task cgroup cleanup failed"
	}
	return result
}

func supervisionFailure(err error) Result {
	return Result{State: job.Failed, Error: "task cgroup supervision failed", FatalError: err}
}

func killGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// Linux waitid(WNOWAIT) leaves the exited leader waitable for exec.Cmd.Wait.
func waitWithoutReaping(pid int) error {
	var info [128]byte // Linux siginfo_t; contents are not needed.
	for {
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, 1, uintptr(pid), uintptr(unsafe.Pointer(&info[0])), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return errno
		}
		return nil
	}
}

type limitedWriter struct {
	dst       io.Writer
	remaining int
	truncated bool
	err       error
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > w.remaining {
		p = p[:w.remaining]
		w.truncated = true
	}
	if w.err == nil && len(p) > 0 {
		written, err := w.dst.Write(p)
		w.remaining -= written
		w.err = err
		if written != len(p) && err == nil {
			w.err = io.ErrShortWrite
		}
	}
	// Continue draining after the cap or a storage failure; never let output
	// pressure leave the child blocked or grow memory without bound.
	return n, nil
}
func failure(message string) Result { return Result{State: job.Failed, Error: message} }
