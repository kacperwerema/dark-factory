package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiffIgnoresPathsAndTimes(t *testing.T) {
	a := &Results{Session: "s", Started: "t1", Build: "b1", Steps: []*StepResult{{ID: "TP1", Status: StatusPass,
		Viewports: []*ViewportResult{{Viewport: "1440x900", Status: StatusPass, Screenshot: "/a.png", Log: "/a.log"}}}}}
	b := &Results{Session: "s", Started: "t2", Build: "b2", Steps: []*StepResult{{ID: "TP1", Status: StatusPass,
		Viewports: []*ViewportResult{{Viewport: "1440x900", Status: StatusPass, Screenshot: "/b.png", Log: "/b.log"}}}}}
	if d := Diff(a, b); d != "" {
		t.Errorf("runs that only differ in paths and times differ:\n%s", d)
	}
	a.Steps[0].DurationMS, b.Steps[0].DurationMS = 1200, 1350
	if d := Diff(a, b); d != "" {
		t.Errorf("runs that only differ in step times differ:\n%s", d)
	}
	a.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "http /x.json", Pass: true, Actual: `200 {"listed_at":"2026-10-21T12:47:43Z","start_time":"2026-10-21 12:47:43"} in /tmp/pt-1844542027/proj`}}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "http /x.json", Pass: true, Actual: `200 {"listed_at":"2026-10-21T12:47:58Z","start_time":"2026-10-21 12:47:58"} in /tmp/pt-3864846610/proj`}}
	if d := Diff(a, b); d != "" {
		t.Errorf("runs that only differ in timestamps and the scenario dir inside a check's actual differ:\n%s", d)
	}
	a.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "http /status.md", Pass: true, Actual: `200 # Atlas status, 2026-10-22 13:39`}}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "http /status.md", Pass: true, Actual: `200 # Atlas status, 2026-10-22 13:40`}}
	if d := Diff(a, b); d != "" {
		t.Errorf("runs a minute apart differ in a minute-only stamp:\n%s", d)
	}
	a.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "http /x.json", Pass: true, Actual: `200 {"dir":"/tmp/pt-1/tmux","next":"abc…`}}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "http /x.json", Pass: true, Actual: `200 {"dir":"/tmp/pt-3864846610/tmux","ne…`}}
	if d := Diff(a, b); d != "" {
		t.Errorf("one body cut at different points after masking differs:\n%s", d)
	}
	a.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli deploy", Pass: true, Actual: `record: /tmp/pt-1/proj/issues/.deploys/20261116-111253.json`}}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli deploy", Pass: true, Actual: `record: /tmp/pt-2/proj/issues/.deploys/20261116-111256-2.json`}}
	if d := Diff(a, b); d != "" {
		t.Errorf("runs that only differ in a compact start stamp differ:\n%s", d)
	}
	a.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli dispatch", Pass: true, Actual: `A human approves at: http://127.0.0.1:36755/p/crew/issue/x`}}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli dispatch", Pass: true, Actual: `A human approves at: http://127.0.0.1:45875/p/crew/issue/x`}}
	if d := Diff(a, b); d != "" {
		t.Errorf("runs that only differ in the board's port differ:\n%s", d)
	}
	a.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "text_contains status.ci.line", Pass: true, Actual: `main green at bb47fba (3s ago)`}}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "text_contains status.ci.line", Pass: true, Actual: `main green at bb47fba (0s ago)`}}
	if d := Diff(a, b); d != "" {
		t.Errorf("runs that only differ in a relative age differ:\n%s", d)
	}
	a.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli memory add", Pass: true, Actual: `exit 0: m-4b022c · convention · project`}}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli memory add", Pass: true, Actual: `exit 0: m-f47df9 · convention · project`}}
	if d := Diff(a, b); d != "" {
		t.Errorf("runs that only differ in a new memory's random id differ:\n%s", d)
	}
	// "exit 0: {" makes YAML quote the value, so the cut ends in …'
	a.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli status --json", Pass: true, Actual: `exit 0: {"as_of":"2026-10-23T15:41:12.1+02:00","slug":"ui/child"…`}}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli status --json", Pass: true, Actual: `exit 0: {"as_of":"2026-10-23T15:41:12.123+02:00","slug":"ui/chi…`}}
	if d := Diff(a, b); d != "" {
		t.Errorf("one quoted body cut at different points after masking differs:\n%s", d)
	}
	// A newline makes YAML double-quote the value.
	a.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli show", Pass: true, Actual: "exit 0: == Child ==\nTimeline: http://127.0.0.1:36755/p/crew\nBrief: none. The Issue ta…"}}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "cli show", Pass: true, Actual: "exit 0: == Child ==\nTimeline: http://127.0.0.1:45875/p/crew\nBrief: none. The Issue …"}}
	if d := Diff(a, b); d != "" {
		t.Errorf("one double-quoted body cut at different points after masking differs:\n%s", d)
	}
	b.Steps[0].Viewports[0].Checks = []CheckResult{{Check: "visible x", Pass: false, Actual: "hidden"}}
	if d := Diff(a, b); !strings.Contains(d, "run 2:") {
		t.Errorf("a different check result was not reported: %q", d)
	}
}

func writeRun(t *testing.T, root, session, name string, r *Results) string {
	t.Helper()
	dir := filepath.Join(root, session, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := r.Write(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLatestRun(t *testing.T) {
	root := t.TempDir()
	writeRun(t, root, "s", "20260101-100000.000-auto", &Results{Session: "s", Mode: "auto", Build: "b1"})
	writeRun(t, root, "s", "20260102-100000.000-auto", &Results{Session: "s", Mode: "auto", Build: "b2"})
	writeRun(t, root, "s", "20260103-100000.000-judge", &Results{Session: "s", Mode: "judge", Build: "b2"})
	if dir, r := LatestRun(root, "s", "auto", ""); r == nil || !strings.HasSuffix(dir, "20260102-100000.000-auto") {
		t.Errorf("latest auto = %s", dir)
	}
	if _, r := LatestRun(root, "s", "auto", "b1"); r == nil || r.Build != "b1" {
		t.Errorf("latest auto of build b1 = %+v", r)
	}
	if _, r := LatestRun(root, "s", "auto", "b9"); r != nil {
		t.Errorf("no run of build b9 expected, got %+v", r)
	}
}

func TestBuildPlan(t *testing.T) {
	root := t.TempDir()
	p := writeSession(t, `session: plan
issue: x/y
scenario: basic
steps:
  - id: TP1
    title: machine pass
    checks: [{ visible: issues.page }]
  - id: TP2
    title: machine fail
    checks: [{ visible: issues.page }]
  - id: TP3
    title: judged pass, machine pass
    checks: [{ visible: issues.page }]
    do: look
    expect: fine
  - id: TP4
    title: judged fail
    do: look
    expect: fine
  - id: TP5
    title: judged pass but ux-test failed
    checks: [{ visible: issues.page }]
    do: look
    expect: fine
  - id: TP6
    title: never judged
    do: look
    expect: fine
`)
	s, errs := LoadSession(p)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	s.Name = "plan"
	fail := &ViewportResult{Viewport: "390x844", Status: StatusFail, Checks: []CheckResult{{Check: "visible issues.page", Line: 9, Actual: "hidden"}}}
	writeRun(t, root, "plan", "20260101-100000.000-auto", &Results{Session: "plan", Mode: "auto", Build: "b", Steps: []*StepResult{
		{ID: "TP1", Status: StatusPass},
		{ID: "TP2", Status: StatusFail, Viewports: []*ViewportResult{fail}},
		{ID: "TP3", Status: StatusPass},
		{ID: "TP4", Status: StatusPending},
		{ID: "TP5", Status: StatusFail, Viewports: []*ViewportResult{fail}},
		{ID: "TP6", Status: StatusPending},
	}})
	writeRun(t, root, "plan", "20260101-110000.000-judge", &Results{Session: "plan", Mode: "judge", Build: "b", Steps: []*StepResult{
		{ID: "TP3", Status: StatusPass, Judge: &JudgeResult{Status: StatusPass, Opinions: []Opinion{{Target: "issues.page", Note: "too small"}}}},
		{ID: "TP4", Status: StatusFail, Judge: &JudgeResult{Status: StatusFail, Note: "cards overlap"}},
		{ID: "TP5", Status: StatusPass, Judge: &JudgeResult{Status: StatusPass}},
		{ID: "TP6", Status: StatusPending},
	}})
	plan := BuildPlan([]*Session{s}, root)
	if got := strings.Join(plan.Tick, " "); got != "TP1 TP3" {
		t.Errorf("tick = %q, want TP1 TP3", got)
	}
	comments := strings.Join(plan.Comments, "\n")
	for _, want := range []string{
		"playtest: TP2 FAIL in ux-test (plan, b): 390x844: visible issues.page (line 9), actual \"hidden\"",
		"playtest: TP3 opinion on issues.page (plan): too small",
		"playtest: TP4 FAIL (owner, plan): cards overlap",
	} {
		if !strings.Contains(comments, want) {
			t.Errorf("missing comment %q in:\n%s", want, comments)
		}
	}
	missing := strings.Join(plan.Missing, "\n")
	for _, want := range []string{"TP5 (plan): the owner passed it, but its ux-test did not", "TP6 (plan): no verdict"} {
		if !strings.Contains(missing, want) {
			t.Errorf("missing %q in:\n%s", want, missing)
		}
	}
}

func TestOwnIssueFromFlagOrWorkBranch(t *testing.T) {
	if got := OwnIssue(t.TempDir(), "ui/flag"); got != "ui/flag" {
		t.Errorf("flag: %q", got)
	}
	if got := OwnIssue(t.TempDir(), ""); got != "" {
		t.Errorf("not a repo: %q", got)
	}
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("commit", "-q", "--allow-empty", "-m", "x")
	if got := OwnIssue(repo, ""); got != "" {
		t.Errorf("main: %q", got)
	}
	run("checkout", "-q", "-b", "work/ui/evidence-tab")
	if got := OwnIssue(repo, ""); got != "ui/evidence-tab" {
		t.Errorf("work branch: %q", got)
	}
}

// The owner's judgement steps are ticked in a call of their own: when
// issue-cli refuses them (an agent ran the report), the machine steps stay
// ticked and the comments are still posted.
func TestApplyPlanTicksJudgementStepsApart(t *testing.T) {
	p := &Plan{Tick: []string{"TP1", "TP3"}, OwnerTick: []string{"TP3"}, Comments: []string{"playtest: TP2 FAIL"}}
	var calls []string
	run := func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "check" && strings.Contains(strings.Join(args, " "), "TP3") {
			return errors.New("these boxes are the owner's")
		}
		return nil
	}
	var out, errw strings.Builder
	code := applyPlan(p, "x/y", p.Comments, run, nil, &out, &errw)
	want := "check x/y TP1|check x/y TP3|comment x/y --text playtest: TP2 FAIL"
	if got := strings.Join(calls, "|"); got != want {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	if code != 1 || !strings.Contains(errw.String(), "they stay for the owner") || !strings.Contains(out.String(), "✗ ticked 1, commented 1") {
		t.Fatalf("code %d\nout: %s\nerr: %s", code, out.String(), errw.String())
	}

	// The owner's own shell: both calls pass.
	calls = nil
	out.Reset()
	if code := applyPlan(p, "x/y", nil, func(args ...string) error { calls = append(calls, args[2]); return nil }, nil, &out, &errw); code != 0 || !strings.Contains(out.String(), "✓ ticked 2") {
		t.Fatalf("owner: code %d, out %s", code, out.String())
	}
}

// TestBuildIDSeesUntrackedContent: an edit to a file not yet added to git is
// a new build. The id hashed an untracked file's name only, so a worker who
// fixed a bug in a new template kept the build id, and the fixed step's fail
// and pass counted as flaky (evidence-files/TP2, evidence-stills/TP2,
// evidence-tab-phone/TP7 on 2026-11-24).
func TestBuildIDSeesUntrackedContent(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "maintenance.auto=false", "-c", "gc.auto=0",
			"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "a.txt")
	git("commit", "-q", "--no-verify", "-m", "init")
	clean := BuildID(repo)
	if strings.Contains(clean, "+") {
		t.Fatalf("clean tree: BuildID = %q, want no +hash", clean)
	}
	newFile := filepath.Join(repo, "new.html")
	if err := os.WriteFile(newFile, []byte("link.href = src\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := BuildID(repo)
	if before == clean {
		t.Fatalf("an untracked file left BuildID at %q", clean)
	}
	if err := os.WriteFile(newFile, []byte("if (link) link.href = src\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if after := BuildID(repo); after == before {
		t.Errorf("editing an untracked file left BuildID at %q: its content is part of the build", before)
	}
}

// TestSettleBuildMarksAnEditDuringTheBuild: the build id is read before go
// build runs, so a fix saved during the build reached the binaries under the
// old id, and the step's fail before it and pass after it counted as flaky
// (radio-comments/TP4 on 2026-11-17, both on 3806a43d). A tree that changed
// while building is build "unknown"; one that did not keeps its id, and no
// run reuses an unknown one.
func TestSettleBuildMarksAnEditDuringTheBuild(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "maintenance.auto=false", "-c", "gc.auto=0",
			"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	file := filepath.Join(repo, "scenario_run.go")
	if err := os.WriteFile(file, []byte("keep ISSUE_VIEWER_PROJECT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "scenario_run.go")
	git("commit", "-q", "--no-verify", "-m", "init")

	var out strings.Builder
	r := &Runner{Repo: repo, Build: BuildID(repo), Out: &out}
	still := r.Build
	r.settleBuild()
	if r.Build != still {
		t.Fatalf("an unchanged tree: build %q became %q", still, r.Build)
	}
	if err := os.WriteFile(file, []byte("drop ISSUE_VIEWER_PROJECT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.settleBuild()
	if r.Build != "unknown" {
		t.Errorf("a file edited while building: build = %q, want unknown", r.Build)
	}
	if !strings.Contains(out.String(), "changed while building") {
		t.Errorf("no note on the run's output: %q", out.String())
	}

	runs := t.TempDir()
	dir := filepath.Join(runs, "radio-comments", "20261117-073704.723-auto")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "results.yaml"), []byte("session: radio-comments\nmode: auto\nbuild: unknown\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if d, _ := LatestRun(runs, "radio-comments", "auto", "unknown"); d != "" {
		t.Errorf("LatestRun for build unknown = %s, want none: unknown names no code", d)
	}
	if d, _ := LatestRun(runs, "radio-comments", "auto", ""); d != dir {
		t.Errorf("LatestRun for any build = %q, want %s", d, dir)
	}
}
