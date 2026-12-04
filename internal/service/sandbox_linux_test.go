package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"remotedeck/internal/auth"
	"remotedeck/internal/benchmark"
	"remotedeck/internal/job"
	"remotedeck/internal/runner"
	"remotedeck/internal/task"
)

func TestSandboxConfig(t *testing.T) {
	for _, cfg := range []Config{
		{TaskSandbox: true}, {TaskSandbox: true, TaskCgroups: true},
		{TaskSandbox: true, WorkspaceDirectory: "work"}, {WorkspaceDirectory: "work"},
	} {
		cfg.Address = "127.0.0.1:0"
		cfg.DataDirectory = filepath.Join(t.TempDir(), "data")
		s, err := Open(cfg, testLogger())
		if err == nil {
			s.Close()
			t.Fatal("accepted incomplete sandbox config")
		}
		want := "workspace directory requires -task-sandbox"
		if cfg.TaskSandbox {
			want = "task sandbox requires -task-cgroups and -workspace-dir"
		}
		if err.Error() != want {
			t.Fatalf("unexpected rejection: %v; want %s", err, want)
		}
		if _, err := os.Stat(cfg.DataDirectory); !os.IsNotExist(err) {
			t.Fatal("invalid config changed storage")
		}
	}
}

func TestSandboxLifecycle(t *testing.T) {
	if os.Getenv("REMOTEDECK_SYSTEMD_TEST") != "1" {
		t.Skip("requires opt-in user systemd, delegated cgroups, Bubblewrap and Python 3")
	}
	for _, mode := range []string{"isolation", "deny-unshare"} {
		t.Run(mode, func(t *testing.T) { runSandboxFixture(t, mode) })
	}
}

func runSandboxFixture(t *testing.T, mode string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	unit := fmt.Sprintf("remotedeck-sandbox-test-%d-%d.service", os.Getpid(), time.Now().UnixNano())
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
	args := []string{"--user", "--quiet", "--wait", "--pipe", "--collect", "--unit=" + unit,
		"--property=KillMode=mixed", "--property=TimeoutStopSec=5s", "--property=RuntimeMaxSec=45s", "--property=NoNewPrivileges=yes"}
	for _, property := range taskCgroupProperties(t) {
		args = append(args, "--property="+property)
	}
	if mode == "deny-unshare" {
		args = append(args, "--property=SystemCallFilter=~unshare")
	}
	args = append(args, exe, "-test.run=^TestSandboxFixture$", "-test.v", "--", "--sandbox-fixture", privateDir(t), mode)
	output, err := exec.CommandContext(ctx, "systemd-run", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("sandbox fixture: %v\n%s", err, output)
	}
	t.Log(string(output))
}

func TestSandboxFixture(t *testing.T) {
	var base, mode string
	for i, arg := range os.Args {
		if arg == "--sandbox-fixture" && i+2 < len(os.Args) {
			base, mode = os.Args[i+1], os.Args[i+2]
		}
	}
	if base == "" {
		return
	}
	config := Config{Address: "127.0.0.1:0", DataDirectory: filepath.Join(base, "data"),
		WorkspaceDirectory: filepath.Join(base, "work"), TaskCgroups: true, TaskSandbox: true}
	s, err := Open(config, testLogger())
	if mode == "deny-unshare" {
		if err == nil {
			s.Close()
			t.Fatal("sandbox started with prohibited unshare syscall")
		}
		if !strings.Contains(err.Error(), "sandbox startup probe failed") {
			t.Fatal("failed before testing sandbox:", err)
		}
		for _, name := range []string{"auth.token", "jobs.db"} {
			if _, err := os.Stat(filepath.Join(config.DataDirectory, name)); !os.IsNotExist(err) {
				t.Fatal("failed sandbox initialized service storage")
			}
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := s.executor.(runner.Runner)
	t.Setenv("REMOTEDECK_TEST_SECRET", "fake-host-environment-secret")
	secret := filepath.Join(config.DataDirectory, "fake-secret")
	if err := os.WriteFile(secret, []byte("fake-private-data"), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	pidns, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Fatal(err)
	}
	firstID := job.NewID()
	spec := task.Spec{Executable: "/usr/bin/python3", Args: []string{"-c", sandboxAccessProbe, secret,
		strconv.Itoa(listener.Addr().(*net.TCPAddr).Port), pidns, strconv.Itoa(os.Getuid())}, Timeout: 5 * time.Second}
	result := r.Run(context.Background(), firstID, spec)
	checkSandboxResult(t, config.DataDirectory, firstID, result, job.Succeeded)
	output, err := os.ReadFile(filepath.Join(config.WorkspaceDirectory, firstID, "result"))
	if err != nil || string(output) != "isolated" {
		t.Fatalf("missing persistent workspace result: %q %v", output, err)
	}
	// A later job cannot access the previous workspace by host path or ../.
	secondID := job.NewID()
	spec.Args = []string{"-c", `import os,sys; assert not os.path.exists(sys.argv[1]); assert not os.path.exists('../'+sys.argv[2]); assert not os.path.exists('/work/result')`, filepath.Join(config.WorkspaceDirectory, firstID, "result"), firstID}
	checkSandboxResult(t, config.DataDirectory, secondID, r.Run(context.Background(), secondID, spec), job.Succeeded)
	for _, mode := range []string{"exit", "fail", "timeout", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			id := job.NewID()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			spec := task.Spec{Executable: "/usr/bin/python3", Args: []string{"-c", sandboxTreeProbe, mode}, Timeout: 3 * time.Second}
			done := make(chan runner.Result, 1)
			go func() { done <- r.Run(ctx, id, spec) }()
			work := filepath.Join(config.WorkspaceDirectory, id)
			awaitFixture(t, 2*time.Second, func() bool { _, err := os.Stat(filepath.Join(work, "ready")); return err == nil })
			// Observe host identities through the owned cgroup, not namespace PIDs.
			self, err := identifyProcess(os.Getpid())
			if err != nil {
				t.Fatal(err)
			}
			paths, err := filepath.Glob(filepath.Join("/sys/fs/cgroup", self.Cgroup, "remotedeck-*", "job-"+id))
			if err != nil || len(paths) != 1 {
				t.Fatalf("missing job cgroup: %v %v", paths, err)
			}
			procs, err := os.ReadFile(filepath.Join(paths[0], "cgroup.procs"))
			if err != nil {
				t.Fatal(err)
			}
			var identities []processIdentity
			for _, value := range strings.Fields(string(procs)) {
				pid, _ := strconv.Atoi(value)
				p, err := identifyProcess(pid)
				if err != nil {
					t.Fatal(err)
				}
				identities = append(identities, p)
			}
			if len(identities) < 3 {
				t.Fatalf("missing running process tree: %v", identities)
			}
			want := job.Succeeded
			switch mode {
			case "cancel":
				want = job.Cancelled
				cancel()
			case "timeout":
				want = job.TimedOut
			default:
				if mode == "fail" {
					want = job.Failed
				}
				if err := os.WriteFile(filepath.Join(work, "release"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case result := <-done:
				checkSandboxResult(t, config.DataDirectory, id, result, want)
			case <-time.After(6 * time.Second):
				t.Fatal("sandbox runner did not finish")
			}
			for _, p := range identities {
				if p.running() {
					t.Fatalf("descendant survived: %+v", p)
				}
			}
			if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
				t.Fatal("job cgroup not removed:", err)
			}
		})
	}
	// An executable outside the mounted runtime cannot run on the host as a fallback.
	id := job.NewID()
	spec = task.Spec{Executable: filepath.Join(base, "host-only"), Timeout: time.Second}
	if err := os.WriteFile(spec.Executable, []byte("#!/bin/sh\ntouch "+filepath.Join(base, "escaped")+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	checkSandboxResult(t, config.DataDirectory, id, r.Run(context.Background(), id, spec), job.Failed)
	if _, err := os.Stat(filepath.Join(base, "escaped")); !os.IsNotExist(err) {
		t.Fatal("task escaped sandbox")
	}
	t.Run("benchmark-api", func(t *testing.T) { testBenchmarkAPI(t, s, config) })
}

func testBenchmarkAPI(t *testing.T, s *Service, config Config) {
	t.Helper()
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
	response, err := client.Post("http://"+s.Address()+"/api/v1/jobs", "application/json", strings.NewReader(`{"task_type":"sha256-benchmark","parameters":{"size_mib":1,"repeat":3,"timeout_seconds":10}}`))
	if err != nil {
		t.Fatal(err)
	}
	var submitted struct {
		Data job.Job `json:"data"`
	}
	err = json.NewDecoder(response.Body).Decode(&submitted)
	response.Body.Close()
	if err != nil || response.StatusCode != 201 {
		t.Fatalf("submit: %d %v", response.StatusCode, err)
	}
	awaitFixture(t, 5*time.Second, func() bool {
		j, err := s.db.Get(context.Background(), submitted.Data.ID)
		return err == nil && j.State.Terminal()
	})
	path := "/api/v1/jobs/" + submitted.Data.ID
	check := func(service *Service) {
		response, err := client.Get("http://" + service.Address() + path + "/results")
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Data  benchmark.Report `json:"data"`
			State job.State        `json:"job_state"`
		}
		err = json.NewDecoder(response.Body).Decode(&result)
		response.Body.Close()
		if err != nil || response.StatusCode != 200 || result.State != job.Succeeded || !result.Data.Complete || result.Data.State != job.Succeeded || len(result.Data.Runs) != 3 {
			t.Fatalf("results: %+v %v", result, err)
		}
		response, err = client.Get("http://" + service.Address() + path + "/logs")
		if err != nil {
			t.Fatal(err)
		}
		log, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || response.StatusCode != 200 {
			t.Fatalf("logs: %d %v", response.StatusCode, err)
		}
		want := fmt.Sprintf("%x  -\n", sha256.Sum256(make([]byte, 1<<20)))
		var last int64
		seen := map[string]bool{}
		for i, run := range result.Data.Runs {
			if run.Index != i+1 || run.State != job.Succeeded || run.ExitCode == nil || *run.ExitCode != 0 || run.CompletedAt == nil || run.ElapsedNS <= 0 || run.LogStart != last || run.LogEnd > int64(len(log)) || run.LogEnd <= run.LogStart || seen[run.ExecutionID] {
				t.Fatalf("bad trial: %+v", run)
			}
			if string(log[run.LogStart:run.LogEnd]) != want {
				t.Fatalf("wrong digest/raw log: %q", log)
			}
			if info, err := os.Stat(filepath.Join(config.WorkspaceDirectory, run.ExecutionID)); err != nil || !info.IsDir() {
				t.Fatalf("missing trial workspace: %v", err)
			}
			last = run.LogEnd
			seen[run.ExecutionID] = true
		}
		if last != int64(len(log)) {
			t.Fatal("unaccounted raw log bytes")
		}
	}
	check(s)
	transport.CloseIdleConnections()
	cancel()
	err = <-done
	stopped = true
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(config, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() { done2 <- reopened.Run(ctx2) }()
	defer func() {
		transport.CloseIdleConnections()
		cancel2()
		if err := <-done2; err != nil {
			t.Error(err)
		}
	}()
	check(reopened)
}

func checkSandboxResult(t *testing.T, dir, id string, result runner.Result, want job.State) {
	t.Helper()
	if result.State != want || result.FatalError != nil {
		log, _ := os.ReadFile(filepath.Join(dir, id+".log"))
		t.Fatalf("result %+v want %s; log: %s", result, want, log)
	}
}

// Publish host process identities for the existing crash/restart harness. Task
// namespace PIDs cannot be used to signal or establish host process ownership.
type sandboxCrashExecutor struct {
	real        runner.Runner
	base, group string
	benchmark   bool
}

func (e sandboxCrashExecutor) Run(ctx context.Context, id string, _ task.Spec) runner.Result {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan runner.Result, 1)
	go func() {
		spec := task.Spec{Executable: "/usr/bin/python3", Args: []string{"-c", sandboxTreeProbe, "timeout"}, Timeout: time.Minute}
		if e.benchmark {
			spec.Benchmark = &task.Benchmark{SizeMiB: 1, Repeat: 3, TimeoutSeconds: 60}
		}
		done <- e.real.Run(ctx, id, spec)
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case result := <-done:
			return result
		case <-ctx.Done():
			return <-done
		case <-deadline.C:
			cancel()
			return <-done
		case <-ticker.C:
			executionID := id
			if e.benchmark {
				report, err := benchmark.Read(filepath.Join(e.base, "data"), id)
				if err != nil || len(report.Runs) != 1 {
					continue
				}
				executionID = report.Runs[0].ExecutionID
			}
			if _, err := os.Stat(filepath.Join(e.base, "work", executionID, "ready")); err != nil {
				continue
			}
			paths, _ := filepath.Glob(filepath.Join("/sys/fs/cgroup", e.group, "remotedeck-*", "job-"+executionID, "cgroup.procs"))
			if len(paths) != 1 {
				continue
			}
			procs, err := os.ReadFile(paths[0])
			if err != nil {
				continue
			}
			var tree fixtureTree
			for _, value := range strings.Fields(string(procs)) {
				pid, _ := strconv.Atoi(value)
				args, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
				if err != nil || !strings.HasPrefix(string(args), "/usr/bin/python3\x00") {
					continue
				}
				identity, err := identifyProcess(pid)
				if err != nil {
					continue
				}
				if strings.Contains(string(args), "while not os.path.exists") {
					tree.Task = identity
				} else {
					tree.Leaf = identity
				}
			}
			if tree.Task.PID == 0 || tree.Leaf.PID == 0 {
				continue
			}
			if err := writeFixture(filepath.Join(e.base, "tree-ready.json"), tree); err != nil {
				cancel()
			}
			return <-done
		}
	}
}

const sandboxAccessProbe = `
import os, socket, subprocess, sys
secret, port, host_pidns, host_uid = sys.argv[1:]
for path in (secret, '/proc/1/root'+secret, '/run', '/sys/fs/cgroup', '/etc', '/home', '/usr/local'):
    assert not os.path.exists(path), path
os.symlink(secret, '/work/secret-link')
try:
    open('/work/secret-link').read()
    raise AssertionError('credential readable through symlink')
except FileNotFoundError:
    pass
assert 'REMOTEDECK_TEST_SECRET' not in os.environ
assert os.readlink('/proc/self/ns/pid') != host_pidns
assert os.getuid() == int(host_uid) # Namespace access isolation, not a distinct host UID.
status = open('/proc/self/status').read()
assert 'NoNewPrivs:\t1' in status
assert 'CapEff:\t0000000000000000' in status
for fd in os.listdir('/proc/self/fd'):
    if int(fd) > 2:
        try:
            target = os.readlink('/proc/self/fd/'+fd)
        except FileNotFoundError:
            continue
        raise AssertionError('inherited descriptor: '+target)
assert os.statvfs('/usr/bin').f_flag & os.ST_RDONLY
assert os.statvfs('/usr/lib').f_flag & os.ST_RDONLY
sock = socket.socket()
sock.settimeout(.5)
assert sock.connect_ex(('127.0.0.1', int(port))) != 0
sock.close()
assert subprocess.run(['/usr/bin/unshare', '-Ur', '/usr/bin/true'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 0
open('/work/result', 'w').write('isolated')
print('credential, mounts, environment, PID, UID, capabilities, descriptors, network and nested-userns checks passed')
`

const sandboxTreeProbe = `
import os, subprocess, sys, time
subprocess.Popen(['/usr/bin/python3', '-c', "import time; open('/work/ready','w').close(); time.sleep(60)"], start_new_session=True)
while not os.path.exists('/work/release'):
    time.sleep(.01)
sys.exit(7 if sys.argv[1] == 'fail' else 0)
`
