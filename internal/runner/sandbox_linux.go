package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"remotedeck/internal/job"
	"remotedeck/internal/task"
)

// Sandbox is an offline, rootless Bubblewrap profile for Debian's merged-/usr
// layout. It isolates access, not host UID or kernel/resource consumption.
// Runtime directories and the host service account must remain trusted.
type Sandbox struct {
	workspace string
	runtime   []string
}

// OpenSandbox validates mount sources before creating a workspace root. Protected
// paths include the data directory and any configured TLS files. No host home,
// /etc, /run, /sys or /usr/local tree is mounted into tasks.
func OpenSandbox(workspace string, protected ...string) (*Sandbox, error) {
	if workspace == "" {
		return nil, errors.New("task sandbox requires a workspace directory")
	}
	work, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}
	s := &Sandbox{workspace: work, runtime: []string{"/usr/bin", "/usr/lib"}}
	if _, err := os.Stat("/usr/lib64"); err == nil {
		s.runtime = append(s.runtime, "/usr/lib64")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, path := range s.runtime {
		real, err := filepath.EvalSymlinks(path)
		if err != nil || real != path {
			return nil, fmt.Errorf("sandbox requires canonical runtime directory %s", path)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) {
			return nil, fmt.Errorf("sandbox runtime must not be writable by the service user: %s", path)
		}
		if pathsOverlap(work, path) {
			return nil, errors.New("workspace overlaps sandbox runtime")
		}
	}
	for _, path := range protected {
		if path == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("resolve protected path: %w", err)
		}
		real, err = filepath.Abs(real)
		if err != nil {
			return nil, err
		}
		if pathsOverlap(work, real) {
			return nil, errors.New("workspace overlaps protected service path")
		}
		for _, runtime := range s.runtime {
			if pathsOverlap(runtime, real) {
				return nil, errors.New("protected service path overlaps sandbox runtime")
			}
		}
	}
	if err := os.MkdirAll(work, 0700); err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(work)
	if err != nil || real != work {
		return nil, errors.New("workspace directory cannot contain symlinks")
	}
	info, err := os.Stat(work)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, errors.New("workspace must be owned by the service user with mode 0700")
	}
	return s, nil
}

func pathsOverlap(a, b string) bool {
	contains := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
	}
	return contains(a, b) || contains(b, a)
}

func (s *Sandbox) command(id string, spec task.Spec) (*exec.Cmd, *os.File, error) {
	if !job.ValidID(id) {
		return nil, nil, errors.New("invalid workspace ID")
	}
	// Never reuse an old workspace, even after an unsuccessful launch. Jobs have
	// one launch attempt; retries will need a new identity and explicit policy.
	path := filepath.Join(s.workspace, id)
	if err := os.Mkdir(path, 0700); err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	args := []string{
		"--unshare-user", "--unshare-pid", "--unshare-net", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup",
		"--disable-userns", "--assert-userns-disabled", "--new-session", "--die-with-parent", "--cap-drop", "ALL", "--clearenv",
	}
	for _, path := range s.runtime {
		args = append(args, "--ro-bind", path, path)
	}
	args = append(args, "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib")
	if len(s.runtime) == 3 {
		args = append(args, "--symlink", "usr/lib64", "/lib64")
	}
	args = append(args,
		"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp",
		"--bind-fd", "3", "/work", "--chdir", "/work",
		"--setenv", "PATH", "/usr/bin:/bin", "--setenv", "LANG", "C", "--setenv", "HOME", "/work",
		"--", spec.Executable)
	args = append(args, spec.Args...)
	cmd := exec.Command("/usr/bin/bwrap", args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	// Only the fresh workspace descriptor crosses exec. Bubblewrap consumes and
	// closes it before executing the task; logs use pipes, not data-directory FDs.
	cmd.ExtraFiles = []*os.File{f}
	return cmd, f, nil
}

// ProbeSandbox must run under the data lock after cgroup reconciliation and
// before accepting work. It exercises the exact required profile and placement;
// unsupported namespaces/options or missing bwrap never fall back to host exec.
func (r Runner) ProbeSandbox() error {
	if r.Sandbox == nil || r.Cgroups == nil {
		return errors.New("task sandbox requires task cgroups")
	}
	id := job.NewID()
	var diagnostic bytes.Buffer
	output := &limitedWriter{dst: &diagnostic, remaining: 4096}
	result := r.execute(context.Background(), id, task.Spec{Executable: "/usr/bin/true", Timeout: 5 * time.Second}, output)
	// The trusted probe creates no files. Do not recursively delete task data.
	removeErr := os.Remove(filepath.Join(r.Sandbox.workspace, id))
	if result.State != job.Succeeded {
		return errors.Join(fmt.Errorf("sandbox startup probe failed: %s (%s)", result.Error, strings.TrimSpace(diagnostic.String())), result.FatalError, removeErr)
	}
	return removeErr
}
