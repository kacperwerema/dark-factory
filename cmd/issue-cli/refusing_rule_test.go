package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/clilog"
	"github.com/kacperwerema/dark-factory/internal/telemetry"
)

// refusingRuleFixture is newCallLogFixture with a box gate before the
// approval: in design → backlog needs every ## Design box ticked.
func refusingRuleFixture(t *testing.T) callLogFixture {
	t.Helper()
	f := newCallLogFixture(t, "in design", "agent-sample", "backlog")
	mustWrite(t, filepath.Join(f.root, "workflow.yaml"), strings.TrimSpace(`
statuses:
  - name: "in design"
  - name: "backlog"
  - name: "in progress"
transitions:
  - from: "in design"
    to: "backlog"
    actions:
      - type: validate
        rule: "section_checkboxes_checked: Design"
  - from: "backlog"
    to: "in progress"
    actions:
      - type: require_human_approval
        status: "in progress"
`)+"\n")
	mustWrite(t, f.issuePath, "---\ntitle: \"sample\"\nstatus: \"in design\"\nsystem: \"CLI\"\nassignee: \"agent-sample\"\n---\n\n## Design\n\n- [ ] Approach documented\n")
	return f
}

func TestClilogRecordsTheRefusingRule(t *testing.T) {
	f := refusingRuleFixture(t)
	shared := clilog.ProjectPath(f.root)

	if _, err := runLogged(t, "--project", "demo", "transition", "cli/sample", "--to", "backlog", "--dry-run"); err == nil {
		t.Fatal("dry run with an open box exited 0")
	}
	// A dry run is read-only: its record goes wherever the caller logs, and
	// names no rule, since nothing was refused.
	for _, p := range []string{shared, clilog.GlobalPath()} {
		for _, r := range readRecords(t, p) {
			if r.Rule != "" {
				t.Fatalf("dry run logged rule %q in %s", r.Rule, p)
			}
		}
	}
	if _, err := runLogged(t, "--project", "demo", "transition", "cli/sample", "--to", "backlog"); err == nil {
		t.Fatal("transition with an open Design box succeeded")
	}
	if !strings.Contains(readFile(t, f.issuePath), `status: "in design"`) {
		t.Fatalf("refused transition moved the issue:\n%s", readFile(t, f.issuePath))
	}
	if _, err := runLogged(t, "--project", "demo", "check", "cli/sample", "D1"); err != nil {
		t.Fatalf("check: %v", err)
	}
	if _, err := runLogged(t, "--project", "demo", "transition", "cli/sample", "--to", "backlog"); err != nil {
		t.Fatalf("transition after the tick: %v", err)
	}
	if _, err := runLogged(t, "--project", "demo", "transition", "cli/sample", "--to", "in progress"); err == nil {
		t.Fatal("transition without approval succeeded")
	}

	recs := readRecords(t, shared)
	if len(recs) != 4 {
		t.Fatalf("%d records, want 4: %+v", len(recs), recs)
	}
	want := []string{"section_checkboxes_checked: Design", "", "", "require_human_approval"}
	for i, r := range recs {
		if r.Rule != want[i] {
			t.Errorf("record %d (%s, exit %d): rule %q, want %q", i, strings.Join(r.Args, " "), *r.Exit, r.Rule, want[i])
		}
	}
	line, err := os.ReadFile(shared)
	if err != nil || !strings.Contains(string(line), `"rule":"section_checkboxes_checked: Design"`) {
		t.Fatalf("clilog line lacks the rule field (%v):\n%s", err, line)
	}
}

func TestTelemetryReportListsTopRefusingRules(t *testing.T) {
	isolateTelemetryEnv(t)
	cfg, workDir := telemetryFixture(t, "")
	path := clilog.ProjectPath(workDir)
	now := time.Now()
	one, zero := 1, 0
	rec := func(age time.Duration, project, rule string, exit *int) clilog.Record {
		return clilog.Record{TS: now.Add(-age).UTC().Format(time.RFC3339), Args: []string{"--project", project, "transition", "x", "--to", "y"}, Exit: exit, Rule: rule}
	}
	for _, r := range []clilog.Record{
		rec(time.Hour, "alpha", "section_checkboxes_checked: Design", &one),
		rec(2*time.Hour, "alpha", "section_checkboxes_checked: Design", &one),
		rec(3*time.Hour, "alpha", "has_comment_prefix: tests:", &one),
		rec(4*time.Hour, "alpha", "ship/changelog", &one),
		rec(5*time.Hour, "alpha", "ship/changelog", &one),
		rec(6*time.Hour, "alpha", "ship/changelog", &one),
		rec(20*24*time.Hour, "alpha", "has_test_plan", &one), // outside the 7 days
		rec(time.Hour, "fixture", "has_test_plan", &one),     // a test run's fixture project
		rec(time.Hour, "alpha", "has_assignee", &zero),       // exit 0: not a refusal
		rec(time.Hour, "alpha", "", &one),                    // no rule
	} {
		if err := clilog.Append(path, r); err != nil {
			t.Fatal(err)
		}
	}
	g := []string{"--config", cfg, "--project", "alpha"}

	out, err := invoke(t, append(g, "telemetry", "report")...)
	if err != nil {
		t.Fatal(err)
	}
	sec := out[strings.Index(out, "== Top refusing rules (last 7 days) =="):]
	sec = sec[:strings.Index(sec, "\n\n")]
	lines := strings.Split(sec, "\n")[1:]
	wantOrder := []string{"ship/changelog", "section_checkboxes_checked: Design", "has_comment_prefix: tests:"}
	if len(lines) != len(wantOrder) {
		t.Fatalf("section rows %q, want %d:\n%s", lines, len(wantOrder), out)
	}
	for i, w := range wantOrder {
		if !strings.Contains(lines[i], w) {
			t.Errorf("row %d %q, want %q", i, lines[i], w)
		}
	}
	if !strings.Contains(lines[0], "3 refused") {
		t.Errorf("row 0 %q lacks its count", lines[0])
	}

	out, err = invoke(t, append(g, "--json", "telemetry", "report", "--top", "2")...)
	if err != nil {
		t.Fatal(err)
	}
	var r telemetry.Report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if len(r.RefusingRules) != 2 || r.RefusingRules[0] != (telemetry.RuleCount{Rule: "ship/changelog", Count: 3}) {
		t.Fatalf("refusing_rules %+v", r.RefusingRules)
	}

	out, err = invoke(t, append(g, "stats")...)
	if err != nil || !strings.Contains(out, "== Top refusing rules (last 7 days) ==") || !strings.Contains(out, "ship/changelog") {
		t.Fatalf("stats lacks the refusing rules (%v):\n%s", err, out)
	}
	out, err = invoke(t, append(g, "--json", "stats")...)
	if err != nil || !strings.Contains(out, `"refusing_rules"`) {
		t.Fatalf("stats --json lacks refusing_rules (%v):\n%s", err, out)
	}
}

// A command's own refusal logs its fixed id: check --na on a box id the
// issue doesn't have is check/na.
func TestClilogRecordsACommandsOwnRefusal(t *testing.T) {
	f := refusingRuleFixture(t)
	if _, err := runLogged(t, "--project", "demo", "check", "cli/sample", "Z9", "--na", "no page changes"); err == nil {
		t.Fatal("check --na on an unknown id succeeded")
	}
	recs := readRecords(t, clilog.ProjectPath(f.root))
	if len(recs) != 1 || recs[0].Rule != "check/na" {
		t.Fatalf("records %+v, want one with rule check/na", recs)
	}
}

func TestTelemetryReportSplitsTransitionsByDestinationStatus(t *testing.T) {
	isolateTelemetryEnv(t)
	cfg, workDir := telemetryFixture(t, "")
	path := clilog.ProjectPath(workDir)
	now := time.Now()
	zero, one := 0, 1
	rec := func(age time.Duration, to string, exit *int, dur int64) clilog.Record {
		return clilog.Record{TS: now.Add(-age).UTC().Format(time.RFC3339), Args: []string{"--project", "alpha", "transition", "x", "--to", to}, Exit: exit, DurMS: &dur}
	}
	for _, r := range []clilog.Record{
		rec(time.Hour, "shipping", &zero, 4000),
		rec(time.Hour, "shipping", &one, 6000),
		rec(time.Hour, "shipping", &zero, 5000),
		rec(time.Hour, "testing", &zero, 800),
		rec(40*24*time.Hour, "done", &zero, 100), // outside the 30-day default
	} {
		if err := clilog.Append(path, r); err != nil {
			t.Fatal(err)
		}
	}
	g := []string{"--config", cfg, "--project", "alpha"}
	out, err := invoke(t, append(g, "telemetry", "report")...)
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(out, "== Transition by destination status ==")
	if i < 0 {
		t.Fatalf("no transition section:\n%s", out)
	}
	sec := out[i:]
	sec = sec[:strings.Index(sec, "\n\n")]
	lines := strings.Split(sec, "\n")[1:]
	if len(lines) != 2 || !strings.Contains(lines[0], "shipping") || !strings.Contains(lines[0], "3 calls") ||
		!strings.Contains(lines[0], "1 refused") || !strings.Contains(lines[0], "p50 5000ms") || !strings.Contains(lines[0], "max 6000ms") ||
		!strings.Contains(lines[1], "testing") {
		t.Fatalf("section rows %q:\n%s", lines, out)
	}

	out, err = invoke(t, append(g, "--json", "telemetry", "report", "--since", "all")...)
	if err != nil {
		t.Fatal(err)
	}
	var r telemetry.Report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if len(r.TransitionsByStatus) != 3 || r.TransitionsByStatus[0] != (telemetry.TransitionStat{To: "shipping", Calls: 3, Refused: 1, P50MS: 5000, MaxMS: 6000}) {
		t.Fatalf("transitions_by_status %+v", r.TransitionsByStatus)
	}
}
