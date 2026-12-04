// Package task is the server-side executable allowlist.
package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"
)

type Spec struct {
	Executable string
	Args       []string
	Timeout    time.Duration
	Benchmark  *Benchmark
}

// Benchmark describes the fixed zero-stream SHA-256 workload, not client argv.
type Benchmark struct {
	SizeMiB        int `json:"size_mib"`
	Repeat         int `json:"repeat"`
	TimeoutSeconds int `json:"timeout_seconds"`
}

type Catalog struct{ Benchmarks bool }

type Parameter struct {
	Name string `json:"name"`
	Min  int    `json:"min"`
	Max  int    `json:"max"`
}

type Type struct {
	Name           string      `json:"name"`
	Description    string      `json:"description"`
	TimeoutSeconds int         `json:"timeout_seconds"`
	Parameters     []Parameter `json:"parameters,omitempty"`
}

func Types() []Type { return (Catalog{}).Types() }

func (c Catalog) Types() []Type {
	types := []Type{{Name: "system-info", Description: "Linux kernel and host information", TimeoutSeconds: 10}}
	if c.Benchmarks {
		types = append(types, Type{Name: "sha256-benchmark", Description: "SHA-256 zero-stream end-to-end benchmark; all integer parameters required", TimeoutSeconds: 60,
			Parameters: []Parameter{{"size_mib", 1, 64}, {"repeat", 1, 10}, {"timeout_seconds", 1, 60}}})
	}
	return types
}

func Resolve(name string, params json.RawMessage) (Spec, error) {
	return (Catalog{}).Resolve(name, params)
}

func (c Catalog) Resolve(name string, params json.RawMessage) (Spec, error) {
	if name == "sha256-benchmark" && c.Benchmarks {
		plan, err := benchmarkParameters(params)
		if err != nil {
			return Spec{}, err
		}
		return Spec{Executable: "/usr/bin/sha256sum", Timeout: time.Duration(plan.TimeoutSeconds) * time.Second, Benchmark: &plan}, nil
	}
	var obj map[string]json.RawMessage
	if name != "system-info" || json.Unmarshal(params, &obj) != nil || obj == nil || len(obj) != 0 {
		return Spec{}, errors.New("unsupported task or invalid parameters; see task-types")
	}
	return Spec{Executable: "/usr/bin/uname", Args: []string{"-a"}, Timeout: 10 * time.Second}, nil
}

func benchmarkParameters(raw json.RawMessage) (Benchmark, error) {
	invalid := errors.New("expected integer size_mib (1–64), repeat (1–10), timeout_seconds (1–60), with no extra or duplicate fields")
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return Benchmark{}, invalid
	}
	values := map[string]int{}
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return Benchmark{}, invalid
		}
		name, ok := tok.(string)
		if !ok || (name != "size_mib" && name != "repeat" && name != "timeout_seconds") {
			return Benchmark{}, invalid
		}
		if _, exists := values[name]; exists {
			return Benchmark{}, invalid
		}
		var value int
		if err := d.Decode(&value); err != nil {
			return Benchmark{}, invalid
		}
		values[name] = value
	}
	if _, err := d.Token(); err != nil {
		return Benchmark{}, invalid
	}
	if _, err := d.Token(); err != io.EOF {
		return Benchmark{}, invalid
	}
	p := Benchmark{values["size_mib"], values["repeat"], values["timeout_seconds"]}
	if !p.Valid() {
		return Benchmark{}, invalid
	}
	return p, nil
}

func (b Benchmark) Valid() bool {
	return b.SizeMiB >= 1 && b.SizeMiB <= 64 && b.Repeat >= 1 && b.Repeat <= 10 && b.TimeoutSeconds >= 1 && b.TimeoutSeconds <= 60
}
