package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"remotedeck/internal/job"
)

func TestUnifiedCgroupPaths(t *testing.T) {
	for _, bad := range []string{"", "2:cpu:/a", "0::/", "0::relative", "0::/a/../b", "0::/a//b"} {
		if _, err := unifiedCgroupPath(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	got, err := unifiedCgroupPath("0::/user.slice/example.service\n")
	if err != nil || got != "/sys/fs/cgroup/user.slice/example.service" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestCgroupFailuresStopExecution(t *testing.T) {
	dir := t.TempDir()
	// A missing delegated root must never fall back to unsupervised execution.
	r := Runner{Directory: dir, Cgroups: &Cgroups{path: filepath.Join(dir, "missing")}}
	result := r.Run(context.Background(), strings.Repeat("a", 32), helper(t, "success"))
	if result.State != job.Failed || result.FatalError == nil {
		t.Fatalf("did not fail closed: %+v", result)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cgroup.procs"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "foreign"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := (&Cgroups{path: root}).reconcile(); err == nil {
		t.Fatal("accepted foreign subtree")
	}
}

func TestStaleGroupLimitBeforeAnyKill(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cgroup.procs"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var groups []string
	for i := 0; i < 9; i++ {
		path := filepath.Join(root, fmt.Sprintf("job-%032x", i))
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		groups = append(groups, path)
	}
	if err := (&Cgroups{path: root}).reconcile(); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("missing stale group limit: %v", err)
	}
	for _, path := range groups {
		if _, err := os.Stat(filepath.Join(path, "cgroup.kill")); !os.IsNotExist(err) {
			t.Fatal("attempted cleanup before validating all groups")
		}
	}
}
