package tracker

import (
	"strings"
	"testing"
)

// workers: rotate_context is off unless set; pilot reaches only issues
// labelled context-rotate; the bound defaults to 150k and a bound under
// 50k keeps it off and is a lint finding.
func TestWorkerRotateContext(t *testing.T) {
	pilot := &Issue{Slug: "a", Labels: []string{"Context-Rotate"}}
	plain := &Issue{Slug: "b"}
	for _, c := range []struct {
		name         string
		w            *WorkersConfig
		pilot, plain int64
		problem      string
	}{
		{"no workers:", nil, 0, 0, ""},
		{"unset", &WorkersConfig{}, 0, 0, ""},
		{"off", &WorkersConfig{RotateContext: "off", RotateContextTokens: 90_000}, 0, 0, ""},
		{"pilot", &WorkersConfig{RotateContext: "pilot"}, 150_000, 0, ""},
		{"all", &WorkersConfig{RotateContext: "all", RotateContextTokens: 120_000}, 120_000, 120_000, ""},
		{"too small", &WorkersConfig{RotateContext: "all", RotateContextTokens: 20_000}, 0, 0, "rotate_context_tokens: 20000 is under 50000"},
		{"unknown", &WorkersConfig{RotateContext: "yes"}, 0, 0, `rotate_context: "yes" is none of off, pilot, all`},
	} {
		wf := &WorkflowConfig{Workers: c.w}
		if got := wf.WorkerRotateContext(pilot); got != c.pilot {
			t.Errorf("%s: pilot issue = %d, want %d", c.name, got, c.pilot)
		}
		if got := wf.WorkerRotateContext(plain); got != c.plain {
			t.Errorf("%s: plain issue = %d, want %d", c.name, got, c.plain)
		}
		problems := strings.Join(wf.WorkersProblems(), "\n")
		if (c.problem == "") != (problems == "") || !strings.Contains(problems, c.problem) {
			t.Errorf("%s: problems %q, want %q", c.name, problems, c.problem)
		}
	}
	if (*WorkflowConfig)(nil).WorkerRotateContext(pilot) != 0 {
		t.Error("nil workflow rotates")
	}
}
