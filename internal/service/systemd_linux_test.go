package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"remotedeck/internal/auth"
	"remotedeck/internal/benchmark"
	"remotedeck/internal/job"
	"remotedeck/internal/runner"
	"remotedeck/internal/task"
)

// This test deliberately controls only uniquely named, temporary user services.
// Opt-in is required because a real user manager and cgroup v2 are necessary.
func TestSystemdLifecycle(t *testing.T) {
	if os.Getenv("REMOTEDECK_SYSTEMD_TEST") != "1" {
		t.Skip("set REMOTEDECK_SYSTEMD_TEST=1 on a host with a user systemd manager and cgroup v2")
	}
	if _, err := os.Stat("/sys/fs/cgroup/cgroup.controllers"); err != nil {
		t.Fatal("cgroup v2 required:", err)
	}
	systemdCommand(t, "systemctl", "--user", "show", "default.target", "--property=ActiveState")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	properties := lifecycleProperties(t)
	for _, scenario := range []string{"graceful", "crash", "stop-timeout", "task-cgroup-crash", "sandbox-crash", "benchmark-crash"} {
		t.Run(scenario, func(t *testing.T) {
			dir := privateDir(t)
			var nonce [8]byte
			if _, err := rand.Read(nonce[:]); err != nil {
				t.Fatal(err)
			}
			unit := "remotedeck-test-" + hex.EncodeToString(nonce[:]) + ".service"
			t.Cleanup(func() {
				// stop cancels any scheduled automatic restart and joins cgroup cleanup.
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if output, err := exec.CommandContext(ctx, "systemctl", "--user", "stop", unit).CombinedOutput(); err != nil && !strings.Contains(string(output), "not loaded") {
					t.Errorf("cleanup %s: %v %s", unit, err, output)
				}
			})
			args := []string{"--user", "--quiet", "--collect", "--unit=" + unit}
			for _, property := range properties {
				args = append(args, "--property="+property)
			}
			if scenario == "task-cgroup-crash" || scenario == "sandbox-crash" || scenario == "benchmark-crash" {
				for _, property := range taskCgroupProperties(t) {
					args = append(args, "--property="+property)
				}
			}
			args = append(args, exe, "-test.run=^TestSystemdFixture$", "--", "--systemd-fixture", "service", dir, scenario)
			systemdCommand(t, "systemd-run", args...)
			var ready fixtureReady
			awaitFixture(t, 10*time.Second, func() bool { return readFixture(filepath.Join(dir, "service-ready.json"), &ready) == nil })
			token, err := os.ReadFile(filepath.Join(dir, "data", auth.TokenFile))
			if err != nil {
				t.Fatal(err)
			}
			transport := http.DefaultTransport.(*http.Transport).Clone()
			t.Cleanup(transport.CloseIdleConnections)
			client := &http.Client{Timeout: 2 * time.Second, Transport: bearerTransport{token: strings.TrimSpace(string(token)), base: transport}}
			// The real API/worker executes a test-only long-running provider fixture.
			submissions := 0
			submit := func() job.Job {
				t.Helper()
				submissions++
				bodyJSON := `{"task_type":"system-info","parameters":{}}`
				if scenario == "benchmark-crash" && submissions == 1 {
					bodyJSON = `{"task_type":"sha256-benchmark","parameters":{"size_mib":1,"repeat":3,"timeout_seconds":60}}`
				}
				response, err := client.Post("http://"+ready.Address+"/api/v1/jobs", "application/json", strings.NewReader(bodyJSON))
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				var body struct {
					Data job.Job `json:"data"`
				}
				if err := json.NewDecoder(response.Body).Decode(&body); err != nil || response.StatusCode != 201 {
					t.Fatalf("submit: %d %v", response.StatusCode, err)
				}
				return body.Data
			}
			first := submit()
			var tree fixtureTree
			awaitFixture(t, 10*time.Second, func() bool { return readFixture(filepath.Join(dir, "tree-ready.json"), &tree) == nil })
			second := submit()
			main := ready.Main
			// Prove the fixture actually escaped its parent's process group while staying
			// in the service cgroup. Otherwise a process-group test could falsely pass.
			if tree.Task.PID == tree.Leaf.PID || tree.Task.Group == tree.Leaf.Group || tree.Leaf.Group != tree.Leaf.PID {
				t.Fatal("fixture did not create an independent session")
			}
			cg := strings.TrimSpace(systemdCommand(t, "systemctl", "--user", "show", unit, "--property=ControlGroup", "--value"))
			tasksInGroup := tree.Task.Cgroup == cg && tree.Leaf.Cgroup == cg
			if scenario == "task-cgroup-crash" || scenario == "sandbox-crash" || scenario == "benchmark-crash" {
				executionID := first.ID
				if scenario == "benchmark-crash" {
					report, err := benchmark.Read(filepath.Join(dir, "data"), first.ID)
					if err != nil || len(report.Runs) != 1 {
						t.Fatalf("missing pre-crash checkpoint: %+v %v", report, err)
					}
					executionID = report.Runs[0].ExecutionID
				}
				tasksInGroup = tree.Task.Cgroup == tree.Leaf.Cgroup && strings.HasPrefix(tree.Task.Cgroup, cg+"/remotedeck-") && strings.HasSuffix(tree.Task.Cgroup, "/job-"+executionID)
			}
			if cg == "" || main.Cgroup != cg || !tasksInGroup {
				t.Fatalf("fixture not in unit cgroup %q", cg)
			}
			for _, p := range []processIdentity{main, tree.Task, tree.Leaf} {
				if !p.running() {
					t.Fatal("fixture died before injection")
				}
			}
			transport.CloseIdleConnections()
			if strings.Contains(scenario, "crash") {
				systemdCommand(t, "systemctl", "--user", "kill", "--kill-whom=main", "--signal=SIGKILL", unit)
				// The restarted helper checks old descendants before opening SQLite or
				// allowing reconciliation/queued work, then publishes its new readiness.
				awaitFixture(t, 15*time.Second, func() bool {
					var next fixtureReady
					if readFixture(filepath.Join(dir, "service-ready.json"), &next) != nil || next.Main.Start == main.Start && next.Main.PID == main.PID {
						return false
					}
					ready = next
					return true
				})
				for _, p := range []processIdentity{main, tree.Task, tree.Leaf} {
					if p.running() {
						t.Fatal("old process survived automatic restart")
					}
				}
				var recovered job.Job
				awaitFixture(t, 5*time.Second, func() bool {
					response, err := client.Get("http://" + ready.Address + "/api/v1/jobs/" + second.ID)
					if err != nil {
						return false
					}
					defer response.Body.Close()
					var body struct {
						Data job.Job `json:"data"`
					}
					if json.NewDecoder(response.Body).Decode(&body) != nil {
						return false
					}
					recovered = body.Data
					return recovered.State.Terminal()
				})
				if recovered.State != job.Succeeded {
					t.Fatalf("queued job lost on restart: %+v", recovered)
				}
				transport.CloseIdleConnections()
				systemdCommand(t, "systemctl", "--user", "stop", unit)
			} else {
				systemdCommand(t, "systemctl", "--user", "stop", unit)
			}
			awaitFixture(t, 5*time.Second, func() bool { return !main.running() && !tree.Task.running() && !tree.Leaf.running() })
			awaitFixture(t, 5*time.Second, func() bool {
				events, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", cg, "cgroup.events"))
				return os.IsNotExist(err) || err == nil && strings.Contains(string(events), "populated 0\n")
			})
			// The unit is stopped before Open: cleanup and storage reconciliation are
			// verified separately rather than inferring process death from a job row.
			s := openService(t, filepath.Join(dir, "data"))
			defer s.Close()
			saved, err := s.db.Get(context.Background(), first.ID)
			if err != nil {
				t.Fatal(err)
			}
			expected := job.Failed
			if scenario == "graceful" {
				expected = job.Cancelled
			}
			if saved.State != expected {
				t.Fatalf("first job state %s want %s", saved.State, expected)
			}
			if scenario == "benchmark-crash" {
				report, err := benchmark.Read(filepath.Join(dir, "data"), first.ID)
				if err != nil || report.Complete || report.State != job.Running || len(report.Runs) != 1 || report.Runs[0].State != job.Running || report.Runs[0].CompletedAt != nil {
					t.Fatalf("fabricated post-crash result: %+v %v", report, err)
				}
			}
			if scenario != "graceful" && (saved.ExitCode != nil || !strings.Contains(saved.Error, "unknown")) {
				t.Fatalf("crash outcome misrepresented: %+v", saved)
			}
			queued, err := s.db.Get(context.Background(), second.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(scenario, "crash") && queued.State != job.Queued {
				t.Fatalf("stopped queue changed: %s", queued.State)
			}
		})
	}
}

// Read the actual shipped lifecycle policy, so tests cannot drift to a different
// kill/restart mode. Account, filesystem sandbox and network setup are not tested
// by a user service and are explicitly left to deployment acceptance.
func lifecycleProperties(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("../../deploy/systemd/remotedeck.service")
	if err != nil {
		t.Fatal(err)
	}
	wanted := map[string]bool{"Type": true, "ExitType": true, "KillMode": true, "KillSignal": true, "SendSIGKILL": true, "TimeoutStopSec": true, "Restart": true, "RestartSec": true, "StartLimitIntervalSec": true, "StartLimitBurst": true}
	var properties []string
	for _, line := range strings.Split(string(data), "\n") {
		key, _, ok := strings.Cut(line, "=")
		if ok && wanted[key] {
			properties = append(properties, line)
			delete(wanted, key)
		}
	}
	if len(wanted) != 0 {
		t.Fatalf("missing lifecycle settings: %v", wanted)
	}
	return properties
}

func systemdCommand(t *testing.T, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v %s", name, err, output)
	}
	return string(output)
}
func awaitFixture(t *testing.T, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("systemd fixture condition timed out")
}

type processIdentity struct {
	PID, Group    int
	Start, Cgroup string
}
type fixtureReady struct {
	Address string
	Main    processIdentity
}
type fixtureTree struct{ Task, Leaf processIdentity }

func identifyProcess(pid int) (processIdentity, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return processIdentity{}, err
	}
	fields := strings.Fields(string(data)[strings.LastIndex(string(data), ")")+1:])
	if len(fields) < 20 {
		return processIdentity{}, fmt.Errorf("short proc stat")
	}
	group, err := strconv.Atoi(fields[2])
	if err != nil {
		return processIdentity{}, err
	}
	cg, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return processIdentity{}, err
	}
	var path string
	for _, line := range strings.Split(string(cg), "\n") {
		if strings.HasPrefix(line, "0::") {
			path = strings.TrimPrefix(line, "0::")
		}
	}
	return processIdentity{PID: pid, Group: group, Start: fields[19], Cgroup: path}, nil
}
func (p processIdentity) running() bool {
	current, err := identifyProcess(p.PID)
	if err != nil || current.Start != p.Start {
		return false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", p.PID))
	if err != nil {
		return false
	}
	fields := strings.Fields(string(data)[strings.LastIndex(string(data), ")")+1:])
	return len(fields) > 0 && fields[0] != "Z" && fields[0] != "X"
}
func writeFixture(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
func readFixture(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

type fixtureExecutor struct {
	base, exe string
	real      runner.Runner
}

func (e fixtureExecutor) Run(ctx context.Context, id string, _ task.Spec) runner.Result {
	return e.real.Run(ctx, id, task.Spec{Executable: e.exe, Args: []string{"-test.run=^TestSystemdFixture$", "--", "--systemd-fixture", "task", e.base, ""}, Timeout: 5 * time.Minute})
}

func TestSystemdFixture(t *testing.T) {
	var role, dir, scenario string
	for i, arg := range os.Args {
		if arg == "--systemd-fixture" && i+3 < len(os.Args) {
			role, dir, scenario = os.Args[i+1], os.Args[i+2], os.Args[i+3]
			break
		}
	}
	if role == "" {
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
	switch role {
	case "service":
		var old fixtureTree
		restarting := readFixture(filepath.Join(dir, "tree-ready.json"), &old) == nil
		if restarting && (old.Task.running() || old.Leaf.running()) {
			t.Fatal("old descendants still executing before restart")
		}
		cfg := Config{Address: "127.0.0.1:0", DataDirectory: filepath.Join(dir, "data"), TaskCgroups: scenario == "task-cgroup-crash" || scenario == "sandbox-crash" || scenario == "benchmark-crash"}
		if scenario == "sandbox-crash" || scenario == "benchmark-crash" {
			cfg.TaskSandbox = true
			cfg.WorkspaceDirectory = filepath.Join(dir, "work")
		}
		s, err := Open(cfg, testLogger())
		if err != nil {
			t.Fatal(err)
		}
		if !restarting {
			if scenario == "sandbox-crash" || scenario == "benchmark-crash" {
				s.executor = sandboxCrashExecutor{real: s.executor.(runner.Runner), base: dir, group: self.Cgroup, benchmark: scenario == "benchmark-crash"}
			} else {
				s.executor = fixtureExecutor{real: s.executor.(runner.Runner), base: dir, exe: exe}
			}
		}
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		if scenario == "stop-timeout" {
			stop()
			signal.Ignore(syscall.SIGTERM)
			ctx = context.Background()
		}
		if err := writeFixture(filepath.Join(dir, "service-ready.json"), fixtureReady{Address: s.Address(), Main: self}); err != nil {
			t.Fatal(err)
		}
		if err := s.Run(ctx); err != nil {
			t.Fatal(err)
		}
	case "task":
		signal.Ignore(syscall.SIGTERM)
		child := exec.Command(exe, "-test.run=^TestSystemdFixture$", "--", "--systemd-fixture", "leaf", dir, "")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		var leaf processIdentity
		awaitFixture(t, 5*time.Second, func() bool { return readFixture(filepath.Join(dir, "leaf-ready.json"), &leaf) == nil })
		if err := writeFixture(filepath.Join(dir, "tree-ready.json"), fixtureTree{Task: self, Leaf: leaf}); err != nil {
			t.Fatal(err)
		}
		for {
			time.Sleep(time.Hour)
		}
	case "leaf":
		signal.Ignore(syscall.SIGTERM)
		if err := writeFixture(filepath.Join(dir, "leaf-ready.json"), self); err != nil {
			t.Fatal(err)
		}
		for {
			time.Sleep(time.Hour)
		}
	default:
		t.Fatal("invalid fixture role")
	}
}

func TestSystemdUnitSyntax(t *testing.T) {
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("systemd-analyze unavailable")
	}
	data, err := os.ReadFile("../../deploy/systemd/remotedeck.service")
	if err != nil {
		t.Fatal(err)
	}
	// Only the install destination is substituted; verification must not require
	// installing the service or writing anything under /etc or /usr/local.
	unit := strings.Replace(string(data), "/usr/local/bin/remotedeck", "/usr/bin/true", 1)
	path := filepath.Join(t.TempDir(), "remotedeck.service")
	if err := os.WriteFile(path, []byte(unit), 0600); err != nil {
		t.Fatal(err)
	}
	systemdCommand(t, "systemd-analyze", "verify", "--man=no", path)
}
