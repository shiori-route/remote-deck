package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"remotedeck/internal/auth"
	"remotedeck/internal/job"
	"remotedeck/internal/runner"
	"remotedeck/internal/store"
	"remotedeck/internal/task"
)

func TestTaskCgroupLifecycle(t *testing.T) {
	if os.Getenv("REMOTEDECK_SYSTEMD_TEST") != "1" {
		t.Skip("requires opt-in delegated user systemd service")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := privateDir(t)
	unit := fmt.Sprintf("remotedeck-task-test-%d-%d.service", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		output, err := exec.CommandContext(ctx, "systemctl", "--user", "stop", unit).CombinedOutput()
		if err != nil && !strings.Contains(string(output), "not loaded") {
			t.Errorf("cleanup: %v %s", err, output)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	args := []string{"--user", "--quiet", "--wait", "--pipe", "--collect", "--unit=" + unit, "--property=KillMode=mixed", "--property=TimeoutStopSec=5s", "--property=RuntimeMaxSec=45s"}
	for _, property := range taskCgroupProperties(t) {
		args = append(args, "--property="+property)
	}
	args = append(args, exe, "-test.run=^TestTaskCgroupFixture$", "-test.v", "--", "--task-cgroup-fixture", dir)
	output, err := exec.CommandContext(ctx, "systemd-run", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("delegated task test: %v\n%s", err, output)
	}
	t.Log(string(output))
}

type taskCgroupExecutor struct {
	real            runner.Runner
	exe, base, mode string
	calls           int
}

func (e *taskCgroupExecutor) Run(ctx context.Context, id string, spec task.Spec) runner.Result {
	e.calls++
	if e.calls != 1 {
		return e.real.Run(ctx, id, spec)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var waiter chan struct{}
	if e.mode == "cancel" {
		waiter = make(chan struct{})
		go func() {
			defer close(waiter)
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if _, err := os.Stat(filepath.Join(e.base, "tree-ready.json")); err == nil {
						cancel()
						return
					}
				}
			}
		}()
		defer func() { cancel(); <-waiter }()
	}
	return e.real.Run(ctx, id, task.Spec{Executable: e.exe, Args: []string{"-test.run=^TestTaskCgroupProcess$", "--", "--task-cgroup-process", e.base, e.mode}, Timeout: 2 * time.Second})
}

func TestTaskCgroupFixture(t *testing.T) {
	var dir string
	for i, arg := range os.Args {
		if arg == "--task-cgroup-fixture" && i+1 < len(os.Args) {
			dir = os.Args[i+1]
		}
	}
	if dir == "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"exit", "fail", "timeout", "cancel", "cleanup-fail"} {
		t.Run(mode, func(t *testing.T) {
			base := filepath.Join(dir, mode)
			if err := os.Mkdir(base, 0700); err != nil {
				t.Fatal(err)
			}
			config := Config{Address: "127.0.0.1:0", DataDirectory: filepath.Join(base, "data"), TaskCgroups: true}
			s, err := Open(config, testLogger())
			if err != nil {
				t.Fatal(err)
			}
			actual := s.executor.(runner.Runner)
			s.executor = &taskCgroupExecutor{real: actual, exe: exe, base: base, mode: mode}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- s.Run(ctx) }()
			stopped := false
			defer func() {
				if !stopped {
					cancel()
					if err := <-done; err != nil {
						t.Error(err)
					}
				}
			}()
			token, err := os.ReadFile(filepath.Join(config.DataDirectory, auth.TokenFile))
			if err != nil {
				t.Fatal(err)
			}
			transport := http.DefaultTransport.(*http.Transport).Clone()
			defer transport.CloseIdleConnections()
			client := &http.Client{Timeout: 2 * time.Second, Transport: bearerTransport{token: strings.TrimSpace(string(token)), base: transport}}
			submit := func() job.Job {
				response, err := client.Post("http://"+s.Address()+"/api/v1/jobs", "application/json", strings.NewReader(`{"task_type":"system-info","parameters":{}}`))
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				var body struct {
					Data job.Job `json:"data"`
				}
				if err := json.NewDecoder(response.Body).Decode(&body); err != nil || response.StatusCode != 201 {
					t.Fatalf("submission %d %v", response.StatusCode, err)
				}
				return body.Data
			}
			finish := func(id string) job.Job {
				var saved job.Job
				awaitFixture(t, 6*time.Second, func() bool {
					var err error
					saved, err = s.db.Get(context.Background(), id)
					return err == nil && saved.State.Terminal()
				})
				return saved
			}
			submitted := submit()
			if mode == "cleanup-fail" {
				awaitFixture(t, time.Second, func() bool {
					var tree fixtureTree
					return readFixture(filepath.Join(base, "tree-ready.json"), &tree) == nil
				})
				pending := submit()
				if err := os.WriteFile(filepath.Join(base, "release"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				select {
				case err := <-done:
					stopped = true
					if err == nil || !strings.Contains(err.Error(), "supervision failed") {
						t.Fatalf("missing supervisory shutdown: %v", err)
					}
				case <-time.After(6 * time.Second):
					t.Fatal("worker did not stop after cleanup failure")
				}
				db, err := store.Open(filepath.Join(config.DataDirectory, "jobs.db"))
				if err != nil {
					t.Fatal(err)
				}
				first, e1 := db.Get(context.Background(), submitted.ID)
				second, e2 := db.Get(context.Background(), pending.ID)
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				if e1 != nil || e2 != nil || first.State != job.Failed || second.State != job.Queued {
					t.Fatalf("unsafe cleanup failure outcomes: %+v %+v %v %v", first, second, e1, e2)
				}
				var tree fixtureTree
				if err := readFixture(filepath.Join(base, "tree-ready.json"), &tree); err != nil {
					t.Fatal(err)
				}
				if tree.Task.running() || tree.Leaf.running() {
					t.Fatal("failed cleanup left processes running")
				}
				if rejected, err := Open(config, testLogger()); err == nil {
					rejected.Close()
					t.Fatal("startup accepted unremoved nested cgroup")
				}
				if err := os.Remove(filepath.Join("/sys/fs/cgroup", tree.Task.Cgroup, "nested")); err != nil {
					t.Fatal(err)
				}
				restored, err := Open(config, testLogger())
				if err != nil {
					t.Fatal(err)
				}
				if err := restored.Close(); err != nil {
					t.Fatal(err)
				}
				return
			}
			first := finish(submitted.ID)
			expected := map[string]job.State{"exit": job.Succeeded, "fail": job.Failed, "timeout": job.TimedOut, "cancel": job.Cancelled}[mode]
			if first.State != expected {
				t.Fatalf("state %+v want %s", first, expected)
			}
			if mode == "fail" && (first.ExitCode == nil || *first.ExitCode != 7) {
				t.Fatal("lost exit code")
			}
			var tree fixtureTree
			if err := readFixture(filepath.Join(base, "tree-ready.json"), &tree); err != nil {
				t.Fatal(err)
			}
			if tree.Task.Group == tree.Leaf.Group || tree.Task.Cgroup != tree.Leaf.Cgroup || !strings.HasSuffix(tree.Task.Cgroup, "/job-"+first.ID) {
				t.Fatal("task was not placed atomically in dedicated cgroup with escaped leaf")
			}
			if tree.Task.running() || tree.Leaf.running() {
				t.Fatal("descendant survived terminal outcome")
			}
			scopePath := filepath.Join("/sys/fs/cgroup", tree.Task.Cgroup)
			if _, err := os.Stat(scopePath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("task cgroup not removed")
			}
			if next := finish(submit().ID); next.State != job.Succeeded {
				t.Fatalf("next job could not execute: %+v", next)
			}
			transport.CloseIdleConnections()
			cancel()
			runErr := <-done
			stopped = true
			if runErr != nil {
				t.Fatal(runErr)
			}
			if mode == "exit" {
				testStaleTaskCgroup(t, config, filepath.Dir(scopePath))
			}
		})
	}
}

func testStaleTaskCgroup(t *testing.T, config Config, root string) {
	path := filepath.Join(root, "job-"+strings.Repeat("f", 32))
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	fd, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()
	child := exec.Command("/usr/bin/sleep", "60")
	child.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(fd.Fd()), Setsid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	identity, err := identifyProcess(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	// Unexpected subtrees must be diagnosed without killing even a known stale job.
	foreign := filepath.Join(root, "foreign")
	if err := os.Mkdir(foreign, 0700); err != nil {
		t.Fatal(err)
	}
	if bad, err := Open(config, testLogger()); err == nil {
		bad.Close()
		t.Fatal("accepted unexpected subtree")
	}
	if !identity.running() {
		t.Fatal("killed stale job before validating all subtree names")
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	recovered, err := Open(config, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	if identity.running() {
		t.Fatal("stale descendant survived startup reconciliation")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("stale cgroup remained")
	}
}

func TestTaskCgroupProcess(t *testing.T) {
	var dir, mode string
	for i, arg := range os.Args {
		if arg == "--task-cgroup-process" && i+2 < len(os.Args) {
			dir, mode = os.Args[i+1], os.Args[i+2]
		}
	}
	if dir == "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	self, err := identifyProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	leaf := exec.Command(exe, "-test.run=^TestSystemdFixture$", "--", "--systemd-fixture", "leaf", dir, "")
	leaf.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	leaf.Stdout = os.Stdout
	leaf.Stderr = os.Stderr
	if err := leaf.Start(); err != nil {
		t.Fatal(err)
	}
	var identity processIdentity
	awaitFixture(t, time.Second, func() bool { return readFixture(filepath.Join(dir, "leaf-ready.json"), &identity) == nil })
	if err := writeFixture(filepath.Join(dir, "tree-ready.json"), fixtureTree{Task: self, Leaf: identity}); err != nil {
		t.Fatal(err)
	}
	switch mode {
	case "cleanup-fail":
		awaitFixture(t, time.Second, func() bool { _, err := os.Stat(filepath.Join(dir, "release")); return err == nil })
		if err := os.Mkdir(filepath.Join("/sys/fs/cgroup", self.Cgroup, "nested"), 0700); err != nil {
			t.Fatal(err)
		}
		return
	case "exit":
		return
	case "fail":
		os.Exit(7)
	default:
		for {
			time.Sleep(time.Hour)
		}
	}
}

func taskCgroupProperties(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("../../deploy/systemd/task-cgroups.conf")
	if err != nil {
		t.Fatal(err)
	}
	properties := []string{}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "Delegate=") || strings.HasPrefix(line, "ProtectControlGroups=") {
			properties = append(properties, line)
		}
	}
	if len(properties) != 2 {
		t.Fatal("invalid task cgroup delegation profile")
	}
	return properties
}

func TestTaskCgroupUnitSyntax(t *testing.T) {
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("systemd-analyze unavailable")
	}
	root := t.TempDir()
	unit, err := os.ReadFile("../../deploy/systemd/remotedeck.service")
	if err != nil {
		t.Fatal(err)
	}
	dropin, err := os.ReadFile("../../deploy/systemd/task-cgroups.conf")
	if err != nil {
		t.Fatal(err)
	}
	sandbox, err := os.ReadFile("../../deploy/systemd/task-sandbox.conf")
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "remotedeck.service.d")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{filepath.Join(root, "remotedeck.service"): unit, filepath.Join(directory, "task-cgroups.conf"): dropin, filepath.Join(directory, "task-sandbox.conf"): sandbox} {
		if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "/usr/local/bin/remotedeck", "/usr/bin/true")), 0600); err != nil {
			t.Fatal(err)
		}
	}
	systemdCommand(t, "systemd-analyze", "verify", "--man=no", filepath.Join(root, "remotedeck.service"))
}
