package task

import (
	"testing"
	"time"
)

func TestAllowlist(t *testing.T) {
	for _, tc := range []struct{ name, params string }{{"sh", "{}"}, {"system-info", `{"args":["/etc/passwd"]}`}, {"system-info", "null"}, {"system-info", "[]"}, {"system-info", ""}} {
		if _, err := Resolve(tc.name, []byte(tc.params)); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	s, err := Resolve("system-info", []byte(" {} "))
	if err != nil || s.Executable != "/usr/bin/uname" || len(s.Args) != 1 || s.Args[0] != "-a" {
		t.Fatalf("wrong command %+v %v", s, err)
	}
}

func TestBenchmarkValidationAndAvailability(t *testing.T) {
	valid := []byte(`{"size_mib":1,"repeat":3,"timeout_seconds":10}`)
	if _, err := Resolve("sha256-benchmark", valid); err == nil {
		t.Fatal("enabled benchmark without sandbox catalog")
	}
	c := Catalog{Benchmarks: true}
	s, err := c.Resolve("sha256-benchmark", valid)
	if err != nil || s.Executable != "/usr/bin/sha256sum" || len(s.Args) != 0 || s.Timeout != 10*time.Second || s.Benchmark == nil || s.Benchmark.Repeat != 3 {
		t.Fatalf("wrong plan: %+v %v", s, err)
	}
	for _, input := range []string{
		`null`, `[]`, `{}`, `{"size_mib":1,"repeat":1}`, `{"size_mib":0,"repeat":1,"timeout_seconds":1}`,
		`{"size_mib":65,"repeat":1,"timeout_seconds":1}`, `{"size_mib":1,"repeat":11,"timeout_seconds":1}`,
		`{"size_mib":1,"repeat":0,"timeout_seconds":1}`, `{"size_mib":1,"repeat":1,"timeout_seconds":61}`,
		`{"size_mib":1,"repeat":1,"timeout_seconds":null}`, `{"size_mib":"1","repeat":1,"timeout_seconds":1}`,
		`{"size_mib":1.5,"repeat":1,"timeout_seconds":1}`, `{"size_mib":1,"size_mib":2,"repeat":1,"timeout_seconds":1}`,
		`{"size_mib":1,"repeat":1,"timeout_seconds":1,"executable":"/bin/sh"}`,
		`{"size_mib":1,"repeat":1,"timeout_seconds":1} {}`, `{"size_mib":999999999999999999999,"repeat":1,"timeout_seconds":1}`,
	} {
		if _, err := c.Resolve("sha256-benchmark", []byte(input)); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
	if len(Types()) != 1 || len(c.Types()) != 2 {
		t.Fatal("incorrect task visibility")
	}
}
