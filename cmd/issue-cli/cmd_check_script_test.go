package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/standin"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// makeCheckScriptFixture is a project without worktrees (scripts run from
// its folder) and one issue at human-testing with Manual boxes.
func makeCheckScriptFixture(t *testing.T, workflow string) (*tracker.Project, string) {
	t.Helper()
	dir := t.TempDir()
	issues := filepath.Join(dir, "issues", "CLI")
	if err := os.MkdirAll(issues, 0o755); err != nil {
		t.Fatal(err)
	}
	if workflow == "" {
		workflow = "statuses:\n  - name: \"testing\"\n  - name: \"human-testing\"\n"
	}
	wfPath := filepath.Join(dir, "workflow.yaml")
	os.WriteFile(wfPath, []byte(workflow), 0o644)
	body := `---
title: "lead tab"
status: "human-testing"
system: "CLI"
---

## Test Plan

### Automated
- [x] Tests pass

### Manual
- [x] Sandbox prepared
- [ ] The tab opens detached
- [ ] Spawning twice adds nothing

## Human Testing
- [ ] Owner checked it
`
	os.WriteFile(filepath.Join(issues, "lead-tab.md"), []byte(body), 0o644)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	return &tracker.Project{Name: "t", Slug: "t", IssueDir: filepath.Join(dir, "issues"), WorkflowFile: wfPath, WorkDir: dir}, dir
}

const checkSlug = "cli/lead-tab"

func TestCheckScriptLibPrintsTheLibrary(t *testing.T) {
	ctx, out, _ := newTestContext(nil, false)
	if err := runCheckScript(ctx, []string{"--lib"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != string(checks.Lib) {
		t.Fatal("--lib doesn't print the embedded library")
	}
}

func TestCheckScriptNeedsASlug(t *testing.T) {
	ctx, _, _ := newTestContext(nil, false)
	err := runCheckScript(ctx, nil)
	var ue *usageError
	if !errors.As(err, &ue) || !strings.Contains(err.Error(), "check-script --lib") {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckScriptNoScriptsSaysHowToStartOne(t *testing.T) {
	proj, _ := makeCheckScriptFixture(t, "")
	ctx, _, _ := newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug})
	var ce *exitCodeError
	if !errors.As(err, &ce) || ce.Code != 1 {
		t.Fatalf("err = %v, want exit 1", err)
	}
	assertContains(t, ce.Msg, "no check scripts for cli/lead-tab")
	assertContains(t, ce.Msg, "issue-cli check-script cli/lead-tab --new <name>")
}

// An issue whose Manual boxes are all ticked or N/A'd owes no script:
// check-script --yes has nothing to run and exits 0, which telemetry logs
// with no error class. A named script that isn't there still exits 1.
func TestCheckScriptWithNoScriptOwedExitsZero(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	path := filepath.Join(dir, "issues", "CLI", "lead-tab.md")
	data, _ := os.ReadFile(path)
	body := strings.ReplaceAll(string(data), "- [ ] The tab opens detached", "- [x] The tab opens detached (N/A: cli flow covered by TestX)")
	body = strings.ReplaceAll(body, "- [ ] Spawning twice adds nothing", "- [x] Spawning twice adds nothing (N/A: cli flow covered by TestX)")
	os.WriteFile(path, []byte(body), 0o644)

	ctx, out, _ := newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug, "--yes"})
	if err != nil {
		t.Fatalf("--yes with no script owed: %v, want exit 0 (a nil error logs no err_class)", err)
	}
	assertContains(t, out.String(), "✓ No check scripts for cli/lead-tab, and none owed: no Manual box in its Test Plan is open. Nothing to run.")

	err = runCheckScript(ctx, []string{checkSlug, "missing"})
	var ce *exitCodeError
	if !errors.As(err, &ce) || ce.Code != 1 {
		t.Fatalf("named missing script: err = %v, want exit 1", err)
	}
	assertContains(t, ce.Msg, "no check script missing for cli/lead-tab")
}

// checkScriptReportWorkflow uses guided checks at testing; its report type
// skips testing, so a report runs none.
const checkScriptReportWorkflow = `statuses:
  - name: "idea"
  - name: "testing"
    prompt: "Before handing over: issue-cli check-script <slug> --yes"
  - name: "human-testing"
  - name: "done"
types:
  report:
    path: [idea, human-testing, done]
`

func TestCheckScriptOnAReportSaysNoneNeeded(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, checkScriptReportWorkflow)
	path := filepath.Join(dir, "issues", "CLI", "lead-tab.md")
	data, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(data), "system: \"CLI\"\n", "system: \"CLI\"\ntype: \"report\"\n", 1)), 0o644)

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("--yes on a report: %v", err)
	}
	assertContains(t, out.String(), "✓ No check scripts needed for cli/lead-tab: its type report (idea → human-testing → done) has no status that runs guided checks. Nothing to run.")
	if strings.Contains(out.String(), "--new") {
		t.Fatalf("a report is told how to write a script:\n%s", out)
	}

	ctx, _, _ = newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug, "--list"})
	var ce *exitCodeError
	if !errors.As(err, &ce) || ce.Code != 1 {
		t.Fatalf("--list: err = %v, want exit 1 (none listed)", err)
	}
	assertContains(t, ce.Msg, "no check scripts for cli/lead-tab: none needed, its type report")
}

// An issue whose path runs guided checks still hears how to start one.
func TestCheckScriptOnAPathWithChecksStillSaysHowToStartOne(t *testing.T) {
	proj, _ := makeCheckScriptFixture(t, checkScriptReportWorkflow)
	ctx, _, _ := newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug, "--yes"})
	var ce *exitCodeError
	if !errors.As(err, &ce) || ce.Code != 1 {
		t.Fatalf("err = %v, want exit 1", err)
	}
	assertContains(t, ce.Msg, "issue-cli check-script cli/lead-tab --new <name>")
}

func TestCheckScriptNewWritesOneStepPerUntickedManualBox(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--new", "lead-tab"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "scripts", "checks", "lead-tab.sh")
	assertContains(t, out.String(), "✓ Wrote "+path)
	assertContains(t, out.String(), "check-script cli/lead-tab --yes")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	assertContains(t, s, "# issue: cli/lead-tab\n")
	assertContains(t, s, "step TP3 'The tab opens detached' --box TP3")
	assertContains(t, s, "step TP4 'Spawning twice adds nothing' --box TP4")
	assertNotContains(t, s, "Sandbox prepared")
	assertNotContains(t, s, "Owner checked it")

	// A second --new with the same name refuses to overwrite.
	ctx, _, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--new", "lead-tab"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second --new: %v", err)
	}
	ctx, _, _ = newTestContext(proj, false)
	var ue *usageError
	if err := runCheckScript(ctx, []string{checkSlug, "--new", "Lead Tab"}); !errors.As(err, &ue) {
		t.Fatalf("bad name: %v", err)
	}
}

func writeCheckScript(t *testing.T, dir, name, slug, body string) {
	t.Helper()
	path := filepath.Join(dir, "scripts", "checks", name+".sh")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("#!/usr/bin/env bash\n# issue: "+slug+"\nsource \"${CHECKS_LIB:?}\"\n"+body), 0o644)
}

func TestCheckScriptListAndJSON(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	writeCheckScript(t, dir, "lead-tab", checkSlug, "summary\n")
	writeCheckScript(t, dir, "elsewhere", "cli/other", "summary\n")
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "lead-tab  "+filepath.Join(dir, "scripts", "checks", "lead-tab.sh")+"  (no owner run yet)")
	assertNotContains(t, out.String(), "elsewhere")

	ctx, out, _ = newTestContext(proj, true)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), `"name": "lead-tab"`)
	assertContains(t, out.String(), `"owner_run": false`)
}

func TestCheckScriptRunsInAMachineRunFromThePipe(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	proj, dir := makeCheckScriptFixture(t, "")
	writeCheckScript(t, dir, "lead-tab", checkSlug, `
echo "ENV slug=$CHECKS_SLUG project=$CHECKS_PROJECT root=$CHECKS_ROOT name=$CHECKS_NAME"
step TP3 "passes"
expect true fine
summary
`)
	writeCheckScript(t, dir, "broken", checkSlug, "step TP4 fails\nexpect false nope\nsummary\n")

	ctx, out, _ := newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug, "lead-tab"})
	if err != nil {
		t.Fatalf("one passing script: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "ENV slug=cli/lead-tab project=t root="+dir+" name=lead-tab")
	assertContains(t, out.String(), "Machine run")
	assertNotContains(t, out.String(), "broken")

	ctx, out, _ = newTestContext(proj, false)
	err = runCheckScript(ctx, []string{checkSlug, "--yes"})
	var ce *exitCodeError
	if !errors.As(err, &ce) || ce.Code != 1 || ce.Msg != "check script failed: broken" {
		t.Fatalf("err = %v\n%s", err, out)
	}
	assertContains(t, out.String(), "✓ TP3 pass")
	assertContains(t, out.String(), "✗ TP4 fail: nope")

	ctx, _, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "nope"}); !errors.As(err, &ce) || !strings.Contains(ce.Msg, "no check script nope") {
		t.Fatalf("unknown name: %v", err)
	}
}

func TestCheckScriptWithoutItsWorktree(t *testing.T) {
	proj, _ := makeCheckScriptFixture(t, "worktree: true\nstatuses:\n  - name: \"human-testing\"\n")
	ctx, _, _ := newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug})
	if err == nil || !strings.Contains(err.Error(), "no worktree for cli/lead-tab") || !strings.Contains(err.Error(), "git worktree add") {
		t.Fatalf("err = %v", err)
	}
	// --list still answers (exit 1), so the mod's probe never hangs.
	ctx, _, _ = newTestContext(proj, false)
	var ce *exitCodeError
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); !errors.As(err, &ce) || ce.Code != 1 {
		t.Fatalf("--list without a worktree: %v", err)
	}
}

func TestManualBoxesStopAtTheNextHeading(t *testing.T) {
	body := "## Test Plan\n\n### Manual\n- [ ] one\n\n### Notes\n- [ ] not manual\n\n## Other\n- [ ] no\n"
	got := manualBoxes(body)
	if len(got) != 1 || got[0].Text != "one" {
		t.Fatalf("manualBoxes = %+v", got)
	}
}

func TestCheckScriptHintAtTestingAndHumanTesting(t *testing.T) {
	wf := "statuses:\n  - name: \"testing\"\n    prompt: \"Pass issue-cli check-script <slug> --yes.\"\n  - name: \"human-testing\"\n"
	proj, dir := makeCheckScriptFixture(t, wf)
	ctx, _, _ := newTestContext(proj, false)
	issue, _, err := findIssueOrErr(ctx, checkSlug)
	if err != nil {
		t.Fatal(err)
	}
	hint := func(status string) string {
		var b strings.Builder
		i := *issue
		i.Status = status
		printCheckScriptHint(&b, proj, proj.LoadWorkflowForIssue(&i), &i)
		return b.String()
	}
	assertContains(t, hint("human-testing"), "None yet.")
	assertContains(t, hint("human-testing"), "issue-cli check-script cli/lead-tab --new <name>")
	if got := hint("in progress"); got != "" {
		t.Fatalf("in progress: %q", got)
	}

	writeCheckScript(t, dir, "lead-tab", checkSlug, "summary\n")
	got := hint("testing")
	assertContains(t, got, "Scripts: lead-tab")
	assertContains(t, got, "issue-cli check-script cli/lead-tab --yes")
	assertNotContains(t, hint("human-testing"), "--yes")

	// A workflow without the feature says nothing.
	plain, _ := makeCheckScriptFixture(t, "")
	var b strings.Builder
	printCheckScriptHint(&b, plain, plain.LoadWorkflowForIssue(issue), issue)
	if b.Len() != 0 {
		t.Fatalf("without the feature: %q", b.String())
	}
}

func TestCheckScriptLibNeedsNoProject(t *testing.T) {
	var out, errw strings.Builder
	cfg := filepath.Join(t.TempDir(), "projects.yaml")
	os.WriteFile(cfg, []byte("projects:\n  - {name: a, slug: a, issues: /nonexistent/a}\n  - {name: b, slug: b, issues: /nonexistent/b}\n"), 0o644)
	if err := runTraced([]string{"--config", cfg, "check-script", "--lib"}, strings.NewReader(""), &out, &errw, &invocation{}); err != nil {
		t.Fatalf("--lib with an ambiguous project: %v %s", err, errw.String())
	}
	if out.String() != string(checks.Lib) {
		t.Fatal("--lib didn't print the library")
	}
}

func TestCheckScriptRunsWithBashFromCandidates(t *testing.T) {
	bash, err := checks.FindBash()
	if err != nil {
		t.Skip("no bash:", err)
	}
	proj, dir := makeCheckScriptFixture(t, "")
	writeCheckScript(t, dir, "lead-tab", checkSlug, "echo \"BASH=$BASH_VERSION\"\nstep TP3 ok\nexpect true fine\nsummary\n")
	// A PATH whose bash is too old (or missing) doesn't stop the run.
	t.Setenv("PATH", t.TempDir()+string(os.PathListSeparator)+"/usr/bin:/bin")
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("run: %v\n%s (bash %s)", err, out, bash)
	}
	assertNotContains(t, out.String(), "BASH=3.")
}

func TestHumanTestingWaitsForAPassingMachineRun(t *testing.T) {
	wf := "statuses:\n  - name: \"testing\"\n    prompt: \"Pass issue-cli check-script <slug> --yes.\"\n  - name: \"human-testing\"\n"
	proj, dir := makeCheckScriptFixture(t, wf)
	ctx, _, _ := newTestContext(proj, false)
	issue, _, err := findIssueOrErr(ctx, checkSlug)
	if err != nil {
		t.Fatal(err)
	}
	wfc := proj.LoadWorkflowForIssue(issue)
	gate := func(to string) *transitionProblem { return checkScriptGate(proj, wfc, issue, to) }

	if p := gate("human-testing"); p != nil {
		t.Fatalf("no scripts: %+v", p)
	}
	writeCheckScript(t, dir, "lead-tab", checkSlug, "summary\n")
	p := gate("human-testing")
	if p == nil || !strings.Contains(p.Message, "lead-tab: no machine run") || len(p.Fix) == 0 || !strings.Contains(p.Fix[0], "check-script cli/lead-tab --yes") {
		t.Fatalf("never run: %+v", p)
	}
	if p := gate("testing"); p != nil {
		t.Fatalf("another target: %+v", p)
	}
	rec := filepath.Join(dir, checks.RecordDir, "lead-tab")
	os.MkdirAll(rec, 0o755)
	os.WriteFile(filepath.Join(rec, "20261030T100000Z-machine.txt"), []byte("step TP3 fail boxes=TP3 note=nope\n"), 0o644)
	if p := gate("human-testing"); p == nil || !strings.Contains(p.Message, "lead-tab: the last machine run failed") {
		t.Fatalf("failed run: %+v", p)
	}
	os.WriteFile(filepath.Join(rec, "20261030T110000Z-machine.txt"), []byte("step TP3 pass boxes=TP3\n"), 0o644)
	if p := gate("human-testing"); p != nil {
		t.Fatalf("passed run: %+v", p)
	}

	// Without the feature there is no gate.
	plain, pdir := makeCheckScriptFixture(t, "")
	writeCheckScript(t, pdir, "lead-tab", checkSlug, "summary\n")
	if p := checkScriptGate(plain, plain.LoadWorkflowForIssue(issue), issue, "human-testing"); p != nil {
		t.Fatalf("without the feature: %+v", p)
	}
}

// A passing machine run ticks nothing and says which boxes are the owner's:
// the steps left for their eyes, and HT1.
func TestCheckScriptYesNamesTheOwnersBoxes(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	proj, dir := makeCheckScriptFixture(t, "")
	writeCheckScript(t, dir, "lead-tab", checkSlug, `
step TP3 "opens"
expect true fine
step TP4 "twice"
ask "One tab?"
summary
`)
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	got := out.String()
	assertContains(t, got, "Machine run: 0 failed, 1 need the owner's eyes, 0 skipped. Left to the owner: TP4.")
	assertNotContains(t, got, "Nothing ticked")
	assertContains(t, got, "Machine run passed. Left to the owner on cli/lead-tab (never tick these yourself):")
	assertContains(t, got, `TP4  "Spawning twice adds nothing"  (guided check lead-tab step TP4: needs your eyes)`)
	assertContains(t, got, `HT1  "Owner checked it"  (Human Testing box)`)
	assertNotContains(t, got, `TP3  "The tab opens detached"`)
	body, _ := os.ReadFile(filepath.Join(proj.IssueDir, "CLI", "lead-tab.md"))
	assertNotContains(t, string(body), "[x] Owner checked it")
}

// --cli names the issue-cli a script checks: the script sees it as
// $ISSUE_CLI. Without it, a branch build at <worktree>/issue-cli is used,
// and with neither, this issue-cli.
func TestCheckScriptCLISetsISSUE_CLI(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	proj, dir := makeCheckScriptFixture(t, "")
	writeCheckScript(t, dir, "lead-tab", checkSlug, `
echo "ISSUE_CLI=$ISSUE_CLI"
step TP3 "passes"
expect true fine
summary
`)
	stub := filepath.Join(t.TempDir(), "issue-cli")
	standin.Write(t, stub, "echo stub\n")

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes", "--cli", stub}); err != nil {
		t.Fatalf("--cli: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "ISSUE_CLI="+stub+"\n")

	self, _ := os.Executable()
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("no --cli: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "ISSUE_CLI="+self+"\n")

	ctx, _, _ = newTestContext(proj, false)
	var ue *usageError
	if err := runCheckScript(ctx, []string{checkSlug, "--yes", "--cli", filepath.Join(dir, "missing")}); !errors.As(err, &ue) || !strings.Contains(ue.msg, "not an executable file") {
		t.Fatalf("missing --cli: %v", err)
	}
}

// The branch build the briefing tells a worker to make, ./issue-cli in the
// issue's worktree, is what its scripts check without --cli.
func TestCheckScriptUsesTheBranchBuildInTheWorktree(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	proj, dir := makeCheckScriptFixture(t, "")
	wt := issueWorktree(t, dir, checkSlug)
	writeCheckScript(t, wt, "lead-tab", checkSlug, "echo \"ISSUE_CLI=$ISSUE_CLI\"\nstep TP3 passes\nexpect true fine\nsummary\n")
	build := filepath.Join(wt, tracker.BranchBuild)
	// not a stand-in: a branch build whose mtime the test sets
	if err := os.WriteFile(build, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A build left in the project folder is no branch's: never picked.
	// not a stand-in: a branch build, only its place matters
	if err := os.WriteFile(filepath.Join(dir, tracker.BranchBuild), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	assertContains(t, out.String(), "Checking the branch build "+build)
	assertContains(t, out.String(), "ISSUE_CLI="+build+"\n")
}

// A machine run refuses a ./issue-cli older than the checkout's code: nothing
// runs, and the refusal names the change and the build command. --cli on the
// same file is refused too; a build elsewhere is the caller's choice. The run
// goes through once the build is newer.
func TestCheckScriptYesRefusesAStaleBranchBuild(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	orig := stdinIsTerminal
	t.Cleanup(func() { stdinIsTerminal = orig })
	stdinIsTerminal = func() bool { return false }

	proj, dir := makeCheckScriptFixture(t, "")
	wt := issueWorktree(t, dir, checkSlug)
	writeCheckScript(t, wt, "lead-tab", checkSlug, "echo SCRIPT-RAN\nstep TP3 passes\nexpect true fine\nsummary\n")
	build := filepath.Join(wt, tracker.BranchBuild)
	// not a stand-in: a branch build whose mtime the test sets
	if err := os.WriteFile(build, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	code := filepath.Join(wt, "cmd", "issue-cli", "main.go")
	if err := os.MkdirAll(filepath.Dir(code), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(code, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(code, future, future); err != nil {
		t.Fatal(err)
	}

	for name, args := range map[string][]string{
		"yes":       {checkSlug, "--yes"},
		"cli":       {checkSlug, "--yes", "--cli", build},
		"from pipe": {checkSlug},
	} {
		ctx, out, _ := newTestContext(proj, false)
		err := runCheckScript(ctx, args)
		var ec *exitCodeError
		if !errors.As(err, &ec) || ec.Code != 1 {
			t.Fatalf("%s: want exit 1, got %v\n%s", name, err, out)
		}
		assertContains(t, ec.Msg, build+" is older than the code")
		assertContains(t, ec.Msg, filepath.Join("cmd", "issue-cli", "main.go")+" changed")
		assertContains(t, ec.Msg, "go build -o ./issue-cli ./cmd/issue-cli")
		if strings.Contains(out.String(), "SCRIPT-RAN") {
			t.Fatalf("%s: the script ran on a stale build:\n%s", name, out)
		}
	}

	// The owner's run from a terminal asks them, on whatever build there is.
	stdinIsTerminal = func() bool { return true }
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug}); err != nil {
		t.Fatalf("owner's run: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "SCRIPT-RAN")
	stdinIsTerminal = func() bool { return false }

	// Another build, named: not refused, but older than the code, so its
	// record is a repro's (TestCheckScriptYesOnAnOlderCliBuildIsNotTheGatesMachineRun).
	other := filepath.Join(t.TempDir(), "issue-cli-old")
	standin.Write(t, other, "")
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes", "--cli", other}); err != nil {
		t.Fatalf("--cli elsewhere: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "SCRIPT-RAN")
	assertContains(t, out.String(), "kept as a repro")

	// Rebuilt: runs.
	later := future.Add(time.Minute)
	if err := os.Chtimes(build, later, later); err != nil {
		t.Fatal(err)
	}
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("rebuilt: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "SCRIPT-RAN")
}

// F6: a machine run that ends without writing its own record (here it drops
// the library's EXIT trap and exits 0) fails, and its failing record, not
// the older passing one, is what the human-testing gate reads.
func TestCheckScriptYesFailsARunThatWroteNoRecord(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	wf := "statuses:\n  - name: \"testing\"\n    prompt: \"Pass issue-cli check-script <slug> --yes.\"\n  - name: \"human-testing\"\n"
	proj, dir := makeCheckScriptFixture(t, wf)
	rec := filepath.Join(dir, checks.RecordDir, "lead-tab")
	os.MkdirAll(rec, 0o755)
	old := filepath.Join(rec, "20261030T100000Z-machine.txt")
	os.WriteFile(old, []byte("step TP3 pass boxes=TP3\nresult: pass\n"), 0o644)
	past := time.Now().Add(-time.Hour)
	os.Chtimes(old, past, past)
	writeCheckScript(t, dir, "lead-tab", checkSlug, `
step TP3 "passes"
expect true fine
builtin trap - EXIT
exit 0
`)
	ctx, out, errOut := newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug, "--yes"})
	if err == nil || !strings.Contains(err.Error(), "check script failed: lead-tab") {
		t.Fatalf("run: %v\n%s", err, out)
	}
	assertContains(t, errOut.String(), "lead-tab: the script wrote no run record (exit 0)")
	issue, _, ferr := findIssueOrErr(ctx, checkSlug)
	if ferr != nil {
		t.Fatal(ferr)
	}
	if p := checkScriptGate(proj, proj.LoadWorkflowForIssue(issue), issue, "human-testing"); p == nil || !strings.Contains(p.Message, "lead-tab: the last machine run failed") {
		t.Fatalf("gate: %+v", p)
	}
}

// An ask in a step whose --box names a box the machine checks prove hands
// that box to the owner. The machine run and the refusal of the box say how
// to give it back (drop the ask or move it to a step of its own, re-run),
// and the re-run without the ask does (fundacja-oko sweep o-20261205-473f
// cause 3).
func TestGuidedAskOwnerBoxSaysHowToGiveItBack(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	proj, dir := makeCheckScriptFixture(t, "")
	writeCheckScript(t, dir, "lead-tab", checkSlug, `
step S1 "opens" --box TP3
expect true "the tab opens"
ask "Does it look right?"
summary
`)
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	hint := "the ask in step S1 of guided check lead-tab leaves TP3 to the owner; if the machine checks prove TP3, drop the ask or move it to a step of its own with an owner box (such as --box HT1), then re-run issue-cli check-script cli/lead-tab --yes"
	assertContains(t, out.String(), `TP3  "The tab opens detached"  (guided check lead-tab step S1: needs your eyes)`+"\n    "+hint)

	asWorker(t)
	ctx, _, _ = newTestContext(proj, false)
	err := runCheck(ctx, []string{checkSlug, "TP3"})
	if err == nil {
		t.Fatal("a worker ticking a box a guided check left to the owner: want a refusal")
	}
	assertContains(t, err.Error(), "TP3 The tab opens detached (guided check lead-tab step S1: needs your eyes)\n    "+hint)

	// The way back: the ask in a step of its own on HT1, re-run, and TP3
	// is the worker's again.
	writeCheckScript(t, dir, "lead-tab", checkSlug, `
step S1 "opens" --box TP3
expect true "the tab opens"
step S2 "looks" --box HT1
ask "Does it look right?"
summary
`)
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("re-run: %v\n%s", err, out)
	}
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheck(ctx, []string{checkSlug, "TP3"}); err != nil {
		t.Fatalf("TP3 after the re-run without the ask: %v\n%s", err, out)
	}
}

// A run marked as a repro (--repro --cli <build without the fix>) writes a
// record the human-testing gate never reads, and its verdict is inverted:
// the script failing shows the bug, passing means it doesn't catch it
// (retro sweep o-20261206-13fc cause 5, D-2).
func TestCheckScriptReproRunIsNotTheGatesMachineRun(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	wf := "statuses:\n  - name: \"testing\"\n    prompt: \"Pass issue-cli check-script <slug> --yes.\"\n  - name: \"human-testing\"\n"
	proj, dir := makeCheckScriptFixture(t, wf)
	writeCheckScript(t, dir, "lead-tab", checkSlug, `
step TP3 "fixed"
expect '"$ISSUE_CLI"' "the fix is in"
summary
`)
	fixed := filepath.Join(t.TempDir(), "issue-cli")
	standin.Write(t, fixed, "exit 0\n")
	old := filepath.Join(t.TempDir(), "issue-cli-old")
	standin.Write(t, old, "exit 1\n")
	gate := func() *transitionProblem {
		t.Helper()
		ctx, _, _ := newTestContext(proj, false)
		issue, _, err := findIssueOrErr(ctx, checkSlug)
		if err != nil {
			t.Fatal(err)
		}
		return checkScriptGate(proj, proj.LoadWorkflowForIssue(issue), issue, "human-testing")
	}

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes", "--cli", fixed}); err != nil {
		t.Fatalf("machine run: %v\n%s", err, out)
	}
	if p := gate(); p != nil {
		t.Fatalf("after the passing run: %+v", p)
	}

	// The repro on the old build fails, as it should: exit 0, and the gate
	// still reads the passing machine run.
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--repro", "--cli", old}); err != nil {
		t.Fatalf("repro run: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "lead-tab: repro shown: the script fails on "+old)
	assertContains(t, out.String(), "the human-testing gate doesn't read it")
	assertNotContains(t, out.String(), "Machine run passed.")
	if p := gate(); p != nil {
		t.Fatalf("after the repro run: %+v", p)
	}
	repros, _ := filepath.Glob(filepath.Join(dir, checks.RecordDir, "lead-tab", "*-repro.txt"))
	if len(repros) != 1 {
		t.Fatalf("repro records: %v", repros)
	}

	// A repro that passes doesn't catch the bug: exit 1, and still not the
	// gate's record.
	ctx, out, _ = newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug, "--repro", "--cli", fixed})
	var ec *exitCodeError
	if !errors.As(err, &ec) || ec.Code != 1 {
		t.Fatalf("passing repro: want exit 1, got %v\n%s", err, out)
	}
	assertContains(t, ec.Msg, "lead-tab passed on "+fixed+": it doesn't catch the bug")
	if p := gate(); p != nil {
		t.Fatalf("after the passing repro: %+v", p)
	}

	// --repro without --cli would check the branch build, the fixed one.
	ctx, _, _ = newTestContext(proj, false)
	var ue *usageError
	if err := runCheckScript(ctx, []string{checkSlug, "--repro"}); !errors.As(err, &ue) || !strings.Contains(ue.msg, "--repro needs --cli <build without the fix>") {
		t.Fatalf("--repro without --cli: %v", err)
	}
}

// A machine run whose --cli build is older than the checkout's code (a
// deliberate red run on the build without the fix, retro sweep
// o-20261206-b186 proposal 3) is kept as a repro record: the human-testing
// gate still reads the branch build's passing run.
func TestCheckScriptYesOnAnOlderCliBuildIsNotTheGatesMachineRun(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	wf := "statuses:\n  - name: \"testing\"\n    prompt: \"Pass issue-cli check-script <slug> --yes.\"\n  - name: \"human-testing\"\n"
	proj, dir := makeCheckScriptFixture(t, wf)
	writeCheckScript(t, dir, "lead-tab", checkSlug, `
step TP3 "fixed"
expect '"$ISSUE_CLI"' "the fix is in"
summary
`)
	fixed := filepath.Join(t.TempDir(), "issue-cli")
	standin.Write(t, fixed, "exit 0\n")
	old := filepath.Join(t.TempDir(), "issue-cli-old")
	standin.Write(t, old, "exit 1\n")
	code := filepath.Join(dir, "cmd", "issue-cli", "main.go")
	if err := os.MkdirAll(filepath.Dir(code), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(code, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// the fix: code newer than the old build, older than the fixed one
	past, future := time.Now().Add(-2*time.Hour), time.Now().Add(time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(code, past.Add(time.Hour), past.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(fixed, future, future); err != nil {
		t.Fatal(err)
	}
	gate := func() *transitionProblem {
		t.Helper()
		ctx, _, _ := newTestContext(proj, false)
		issue, _, err := findIssueOrErr(ctx, checkSlug)
		if err != nil {
			t.Fatal(err)
		}
		return checkScriptGate(proj, proj.LoadWorkflowForIssue(issue), issue, "human-testing")
	}

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes", "--cli", fixed}); err != nil {
		t.Fatalf("machine run: %v\n%s", err, out)
	}
	if p := gate(); p != nil {
		t.Fatalf("after the passing run: %+v", p)
	}

	// The red run on the old build fails as a run, but its record is a
	// repro's: the gate still reads the passing run.
	ctx, out, _ = newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug, "--yes", "--cli", old})
	var ec *exitCodeError
	if !errors.As(err, &ec) || ec.Code != 1 {
		t.Fatalf("run on the old build: want exit 1, got %v\n%s", err, out)
	}
	assertContains(t, out.String(), old+" is older than the code it checks")
	assertContains(t, out.String(), "the human-testing gate doesn't read it")
	if p := gate(); p != nil {
		t.Fatalf("after the run on the old build: %+v", p)
	}
	repros, _ := filepath.Glob(filepath.Join(dir, checks.RecordDir, "lead-tab", "*-repro.txt"))
	if len(repros) != 1 {
		t.Fatalf("repro records: %v", repros)
	}

	// A failing run on a current build still counts.
	broken := filepath.Join(t.TempDir(), "issue-cli")
	standin.Write(t, broken, "exit 1\n")
	if err := os.Chtimes(broken, future, future); err != nil {
		t.Fatal(err)
	}
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes", "--cli", broken}); err == nil {
		t.Fatalf("failing run on the current build passed\n%s", out)
	}
	if p := gate(); p == nil || !strings.Contains(p.Message, "the last machine run failed") {
		t.Fatalf("after the failing run on the current build: %+v", p)
	}
}
