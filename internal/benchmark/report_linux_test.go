package benchmark

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"remotedeck/internal/job"
)

func TestCheckpointsAndUnsafeFiles(t *testing.T) {
	dir := t.TempDir()
	r := &Report{Version: 1, JobID: job.NewID(), State: job.Running}
	if err := Save(dir, r); err != nil {
		t.Fatal(err)
	}
	r.State, r.Complete = job.Succeeded, true
	if err := Save(dir, r); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir, r.JobID)
	if err != nil || !got.Complete || got.State != job.Succeeded {
		t.Fatalf("checkpoint: %+v %v", got, err)
	}
	path := filepath.Join(dir, r.JobID+".benchmark.json")
	if err := os.WriteFile(path+".tmp", []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	r.State = job.Failed
	if err := Save(dir, r); err == nil {
		t.Fatal("overwrote interrupted temporary file")
	}
	got, err = Read(dir, r.JobID)
	if err != nil || got.State != job.Succeeded {
		t.Fatal("failed checkpoint damaged prior report")
	}
	for _, kind := range []string{"symlink", "fifo", "directory", "hardlink", "public", "large", "mismatch", "trailing"} {
		t.Run(kind, func(t *testing.T) {
			id := job.NewID()
			p := filepath.Join(dir, id+".benchmark.json")
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(path, p)
			case "fifo":
				err = syscall.Mkfifo(p, 0600)
			case "directory":
				err = os.Mkdir(p, 0700)
			case "hardlink":
				err = os.Link(path, p)
			case "public":
				err = os.WriteFile(p, []byte(`{}`), 0644)
			case "large":
				err = os.WriteFile(p, []byte(strings.Repeat("x", MaxReportBytes+1)), 0600)
			case "mismatch":
				err = os.WriteFile(p, []byte(`{"version":1,"job_id":"wrong"}`), 0600)
			case "trailing":
				err = os.WriteFile(p, []byte(`{"version":1,"job_id":"`+id+`"} {}`), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Read(dir, id); err == nil {
				t.Fatalf("accepted %s", kind)
			}
		})
	}
	if _, err := Read(dir, "../escape"); err == nil {
		t.Fatal("accepted traversal")
	}
}
