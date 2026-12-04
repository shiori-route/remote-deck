package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"remotedeck/internal/job"
	"remotedeck/internal/task"
)

func TestSandboxMountValidation(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "data")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(data, link); err != nil {
		t.Fatal(err)
	}
	for _, work := range []string{"", data, filepath.Join(data, "work"), base, link, "/usr/bin/work", "/usr/lib/work", "/usr"} {
		t.Run(work, func(t *testing.T) {
			if _, err := OpenSandbox(work, data); err == nil {
				t.Fatal("accepted unsafe workspace")
			}
		})
	}
	work := filepath.Join(base, "work")
	if _, err := OpenSandbox(work, "/usr/bin/true"); err == nil {
		t.Fatal("accepted secret in visible runtime")
	}
	s, err := OpenSandbox(work, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(work, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSandbox(work, data); err == nil {
		t.Fatal("accepted public workspace")
	}
	if err := os.Chmod(work, 0700); err != nil {
		t.Fatal(err)
	}
	spec := task.Spec{Executable: "/usr/bin/true", Timeout: time.Second}
	if _, _, err := s.command("../escape", spec); err == nil {
		t.Fatal("accepted traversal")
	}
	id := job.NewID()
	_, fd, err := s.command(id, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := fd.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.command(id, spec); err == nil {
		t.Fatal("reused existing job directory")
	}
	id = job.NewID()
	if err := os.Symlink(data, filepath.Join(work, id)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.command(id, spec); err == nil {
		t.Fatal("followed existing job symlink")
	}
	r := Runner{Directory: data, Sandbox: s}
	if err := r.ProbeSandbox(); err == nil {
		t.Fatal("probe allowed missing cgroup supervision")
	}
	result := r.Run(context.Background(), job.NewID(), spec)
	if result.FatalError == nil || result.State != job.Failed {
		t.Fatalf("sandbox fell back without cgroups: %+v", result)
	}
}

func TestSandboxProfile(t *testing.T) {
	s := &Sandbox{workspace: t.TempDir(), runtime: []string{"/usr/bin", "/usr/lib"}}
	cmd, fd, err := s.command(job.NewID(), task.Spec{Executable: "/usr/bin/uname", Args: []string{"-a"}})
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()
	args := strings.Join(cmd.Args, " ")
	for _, required := range []string{"--unshare-user", "--unshare-pid", "--unshare-net", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup", "--disable-userns", "--assert-userns-disabled", "--new-session", "--die-with-parent", "--clearenv", "--cap-drop ALL", "--bind-fd 3 /work", "-- /usr/bin/uname -a"} {
		if !strings.Contains(args, required) {
			t.Fatalf("missing required policy: %s", required)
		}
	}
	for _, forbidden := range []string{"-try", "--share-net", "--not-a-security-boundary", "--ro-bind / ", "--bind /", "--sync-fd"} {
		if strings.Contains(args, forbidden) {
			t.Fatalf("unsafe policy: %s", forbidden)
		}
	}
}
