package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"remotedeck/internal/benchmark"
	"remotedeck/internal/job"
	"remotedeck/internal/task"
)

const benchmarkSubmission = `{"task_type":"sha256-benchmark","parameters":{"size_mib":1,"repeat":3,"timeout_seconds":10}}`

func TestBenchmarkAPIAvailabilityAndResults(t *testing.T) {
	h := testHandler(t)
	if w := request(h, "POST", "/api/v1/jobs", benchmarkSubmission); w.Code != 400 {
		t.Fatalf("unsandboxed submission: %d", w.Code)
	}
	if w := request(h, "GET", "/api/v1/task-types", ""); strings.Contains(w.Body.String(), "sha256-benchmark") {
		t.Fatal("advertised disabled benchmark")
	}
	h.Tasks = task.Catalog{Benchmarks: true}
	w := request(h, "POST", "/api/v1/jobs", benchmarkSubmission)
	if w.Code != 201 {
		t.Fatalf("submission: %d %s", w.Code, w.Body)
	}
	j := responseJob(t, w)
	path := "/api/v1/jobs/" + j.ID + "/results"
	if w := request(h, "GET", path, ""); w.Code != 409 {
		t.Fatalf("pending results: %d", w.Code)
	}
	if w := request(h, "GET", path+"?file=/etc/passwd", ""); w.Code != 400 {
		t.Fatal("accepted results query")
	}
	if w := request(h, "POST", path, "{}"); w.Code != 405 {
		t.Fatal("accepted results write")
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1"+path, nil)
	unauthorized := httptest.NewRecorder()
	h.ServeHTTP(unauthorized, r)
	if unauthorized.Code != 401 {
		t.Fatalf("unauthorized results: %d", unauthorized.Code)
	}
	report := &benchmark.Report{Version: 1, JobID: j.ID, State: job.Running, Complete: false, Runs: []benchmark.Run{{Index: 1, State: job.Running}}}
	if err := benchmark.Save(h.LogDirectory, report); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Store.Claim(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := h.Store.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The default catalog after a configuration change must still read history.
	h.Tasks = task.Catalog{}
	w = request(h, "GET", path, "")
	var response struct {
		Data  benchmark.Report `json:"data"`
		State job.State        `json:"job_state"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || response.State != job.Failed || response.Data.Complete || response.Data.Runs[0].State != job.Running {
		t.Fatalf("invented crash result: %s %v", w.Body, err)
	}
	if err := os.Remove(filepath.Join(h.LogDirectory, j.ID+".benchmark.json")); err != nil {
		t.Fatal(err)
	}
	if w := request(h, "GET", path, ""); w.Code != 404 {
		t.Fatalf("missing terminal report: %d", w.Code)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(h.LogDirectory, j.ID+".benchmark.json")); err != nil {
		t.Fatal(err)
	}
	if w := request(h, "GET", path, ""); w.Code != 500 || strings.Contains(w.Body.String(), "root:") {
		t.Fatalf("unsafe results read: %d %s", w.Code, w.Body)
	}
}
