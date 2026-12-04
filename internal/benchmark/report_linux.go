// Package benchmark stores bounded, service-authored execution evidence.
package benchmark

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"remotedeck/internal/job"
)

const MaxReportBytes = 64 << 10

type Run struct {
	Index       int        `json:"index"`
	ExecutionID string     `json:"execution_id"`
	StartedAt   time.Time  `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	ElapsedNS   int64      `json:"elapsed_ns"`
	State       job.State  `json:"state"`
	ExitCode    *int       `json:"exit_code"`
	Error       string     `json:"error,omitempty"`
	LogStart    int64      `json:"log_start"`
	LogEnd      int64      `json:"log_end"`
}

type Report struct {
	Version        int       `json:"version"`
	JobID          string    `json:"job_id"`
	Executable     string    `json:"executable"`
	Args           []string  `json:"args"`
	Environment    []string  `json:"environment"`
	Input          string    `json:"input"`
	InputBytes     int64     `json:"input_bytes"`
	RequestedRuns  int       `json:"requested_runs"`
	TimeoutSeconds int       `json:"timeout_seconds"`
	TimingScope    string    `json:"timing_scope"`
	State          job.State `json:"state"`
	Complete       bool      `json:"complete"`
	Runs           []Run     `json:"runs"`
}

// Save atomically replaces a checkpoint. Data lives outside all task mounts.
// A leftover .tmp after a crash is never reused or recursively removed.
func Save(directory string, report *Report) error {
	if report == nil || !job.ValidID(report.JobID) || report.Version != 1 {
		return errors.New("invalid benchmark report")
	}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	if len(data) > MaxReportBytes {
		return errors.New("benchmark report exceeds size limit")
	}
	path := filepath.Join(directory, report.JobID+".benchmark.json")
	f, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return err
	}
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func Read(directory, id string) (*Report, error) {
	if !job.ValidID(id) {
		return nil, errors.New("invalid report ID")
	}
	f, err := os.OpenFile(filepath.Join(directory, id+".benchmark.json"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || info.Size() > MaxReportBytes {
		return nil, errors.New("invalid benchmark report file")
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxReportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxReportBytes {
		return nil, errors.New("benchmark report exceeds size limit")
	}
	var report Report
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&report); err != nil {
		return nil, err
	}
	if d.Decode(new(any)) != io.EOF || report.Version != 1 || report.JobID != id {
		return nil, errors.New("invalid benchmark report identity or encoding")
	}
	return &report, nil
}
