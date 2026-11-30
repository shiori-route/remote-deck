package runner

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"remotedeck/internal/job"
)

const cgroupCleanupTimeout = 2 * time.Second

// Cgroups owns a subtree of this process's delegated cgroup v2. The caller must
// hold the data-directory lock across OpenCgroups and all execution. Tasks still
// share the service UID: this is lifecycle management, not a security sandbox.
type Cgroups struct{ path string }
type taskCgroup struct {
	path      string
	directory *os.File
}

func OpenCgroups(dataDirectory string) (*Cgroups, error) {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil, err
	}
	parent, err := unifiedCgroupPath(string(data))
	if err != nil {
		return nil, err
	}
	var fs syscall.Statfs_t
	if err = syscall.Statfs(parent, &fs); err != nil {
		return nil, err
	}
	if fs.Type != 0x63677270 {
		return nil, errors.New("task cgroups require a cgroup v2 filesystem")
	}
	digest := sha256.Sum256([]byte(dataDirectory))
	root := filepath.Join(parent, "remotedeck-"+hex.EncodeToString(digest[:]))
	if err = os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("create task cgroup root (systemd delegation required): %w", err)
	}
	c := &Cgroups{path: root}
	if err = c.reconcile(); err != nil {
		return nil, err
	}
	// Probe atomic placement before opening SQLite or accepting submissions. Never
	// silently fall back to launch-then-move or to process groups when requested.
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	scope, err := c.create(hex.EncodeToString(nonce[:]))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/true")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(scope.directory.Fd())}
	runErr := cmd.Run()
	cleanupErr := scope.cleanup()
	if err = errors.Join(runErr, cleanupErr); err != nil {
		return nil, fmt.Errorf("probe atomic task cgroup placement: %w", err)
	}
	return c, nil
}

func unifiedCgroupPath(data string) (string, error) {
	for _, line := range strings.Split(data, "\n") {
		if !strings.HasPrefix(line, "0::") {
			continue
		}
		name := strings.TrimPrefix(line, "0::")
		if name == "/" || !filepath.IsAbs(name) || filepath.Clean(name) != name {
			return "", errors.New("task cgroups require a non-root unified cgroup with a canonical path")
		}
		return filepath.Join("/sys/fs/cgroup", name), nil
	}
	return "", errors.New("unified cgroup v2 membership unavailable")
}

func (c *Cgroups) reconcile() (err error) {
	members, err := os.ReadFile(filepath.Join(c.path, "cgroup.procs"))
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(members)) != "" {
		return errors.New("task cgroup root unexpectedly contains processes")
	}
	directory, err := os.Open(c.path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	var stale []string
	for {
		entries, readErr := directory.ReadDir(16)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			if !strings.HasPrefix(entry.Name(), "job-") || !job.ValidID(strings.TrimPrefix(entry.Name(), "job-")) {
				return errors.New("unexpected task cgroup directory; refusing cleanup")
			}
			if len(stale) == 8 {
				return errors.New("too many stale task cgroups; refusing automatic cleanup")
			}
			stale = append(stale, entry.Name())
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	// Validate every name before killing any stale task; database reconciliation
	// must not happen until all old task descendants are confirmed gone.
	for _, name := range stale {
		scope, err := openTaskCgroup(filepath.Join(c.path, name))
		if err != nil {
			return err
		}
		if err = scope.cleanup(); err != nil {
			return fmt.Errorf("reconcile task cgroup: %w", err)
		}
	}
	return nil
}

func (c *Cgroups) create(id string) (*taskCgroup, error) {
	if !job.ValidID(id) {
		return nil, errors.New("invalid task cgroup ID")
	}
	path := filepath.Join(c.path, "job-"+id)
	if err := os.Mkdir(path, 0700); err != nil {
		return nil, err
	}
	scope, err := openTaskCgroup(path)
	if err != nil {
		return nil, errors.Join(err, os.Remove(path))
	}
	return scope, nil
}
func openTaskCgroup(path string) (*taskCgroup, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return &taskCgroup{path: path, directory: os.NewFile(uintptr(fd), path)}, nil
}
func (c *taskCgroup) kill() error {
	return os.WriteFile(filepath.Join(c.path, "cgroup.kill"), []byte("1"), 0)
}
func (c *taskCgroup) cleanup() (err error) {
	defer func() { err = errors.Join(err, c.directory.Close()) }()
	if err = c.kill(); err != nil {
		return err
	}
	deadline := time.Now().Add(cgroupCleanupTimeout)
	for {
		events, e := os.ReadFile(filepath.Join(c.path, "cgroup.events"))
		if e != nil {
			return e
		}
		if strings.Contains(string(events), "populated 0\n") {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("task cgroup did not empty before cleanup deadline")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// No recursive deletion: unexpected nested groups fail closed. cgroup.kill
	// already covered their processes, but the service must not guess ownership.
	return os.Remove(c.path)
}
