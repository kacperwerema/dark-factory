package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

const boardDataWorkflow = `
statuses:
  - name: idea
  - name: in progress
  - name: testing
  - name: shipping
  - name: done
transitions:
  - from: "in progress"
    to: "testing"
    actions:
      - type: "append_section"
        title: "Testing"
        body: |
          - [ ] Relevant tests for changed code passing
          - [ ] Known unrelated failures documented if full suite is red
          - [ ] Test results logged as comment
          - [ ] ` + "`make ux-test ISSUE=<slug> REPEAT=2`" + ` passed
  - from: "testing"
    to: "shipping"
    actions:
      - type: "append_section"
        title: "Shipping"
        body: |
          - [ ] Changes committed with a message referencing the issue
          - [ ] ` + "`CHANGELOG.md`" + ` entry added under ` + "`## Unreleased`" + `
          - [ ] Local main merged into the branch and make validate green after the merge
          - [ ] Local main fast-forwarded to the branch
  - from: "shipping"
    to: "done"
    actions:
      - type: "validate"
        rule: "section_checkboxes_checked: Shipping"
default_type: feature
types:
  feature:
    description: "full path"
  tweak:
    description: "small"
`

// boardDataFixture is a project whose issue solo, of type kind at in
// progress, has a worktree on work/solo cut from main.
func boardDataFixture(t *testing.T, kind string) (ctx *Context, path, tree string, out interface{ String() string }) {
	t.Helper()
	issue := strings.Replace(depIssue("solo", "in progress", ""), "status:", "type: \""+kind+"\"\nstatus:", 1)
	proj, g := shipProject(t, map[string]string{"solo": issue})
	if err := os.WriteFile(proj.WorkflowFile, []byte(boardDataWorkflow), 0o644); err != nil {
		t.Fatal(err)
	}
	g("add", "workflow.yaml")
	g("commit", "-q", "-m", "workflow")
	tree = filepath.Join(proj.WorkDir, ".worktrees", "solo")
	g("worktree", "add", "-q", "-b", "work/solo", tree)
	asWorkerOn(t, "solo")
	writeDispatches(t, proj, "solo", tracker.Dispatch{BaseBranch: "main", BaseSHA: g("rev-parse", "main")})
	ctx, o, _ := newTestContext(proj, false)
	return ctx, filepath.Join(proj.IssueDir, "solo.md"), tree, o
}

func moveTo(t *testing.T, ctx *Context, to string) {
	t.Helper()
	if err := runTransition(ctx, []string{"solo", "--to", to}); err != nil {
		t.Fatalf("move to %s: %v", to, err)
	}
}

func commitFile(t *testing.T, tree, file string) {
	t.Helper()
	p := filepath.Join(tree, file)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, tree, "add", "-A")
	git(t, tree, "commit", "-q", "-m", "feat: "+file)
}

// AC1: a tweak whose branch changes no file gets its code-only boxes
// ticked N/A by the moves; every other box stays open. An empty commit on
// the branch changes nothing.
func TestBoardDataTweakCodeOnlyBoxesTicked(t *testing.T) {
	const na = " (N/A: board data only, no file changed)\n"
	ctx, path, tree, out := boardDataFixture(t, "tweak")
	moveTo(t, ctx, "testing")
	body := readFile(t, path)
	for _, want := range []string{
		"- [x] Relevant tests for changed code passing" + na,
		"- [x] Known unrelated failures documented if full suite is red" + na,
		"- [ ] Test results logged as comment\n",
		"- [x] `make ux-test ISSUE=<slug> REPEAT=2` passed" + na,
	} {
		assertContains(t, body, want)
	}
	assertContains(t, out.String(), "The branch changes no file: ticked T1, T2, T4")
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "chore(board): data")
	moveTo(t, ctx, "shipping")
	body = readFile(t, path)
	for _, want := range []string{
		"- [ ] Changes committed with a message referencing the issue\n",
		"- [x] `CHANGELOG.md` entry added under `## Unreleased`" + na,
		"- [ ] Local main merged into the branch and make validate green after the merge\n",
		"- [ ] Local main fast-forwarded to the branch\n",
	} {
		assertContains(t, body, want)
	}
}

// AC2: a tweak that changes a file, committed or not, keeps every box, and
// so do another type and a branch git can't tell apart from main.
func TestCodeTweakKeepsEveryBox(t *testing.T) {
	untracked := func(t *testing.T, tree string) {
		if err := os.WriteFile(filepath.Join(tree, "new.go"), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		kind string
		edit func(*testing.T, string)
	}{
		"code":        {"tweak", func(t *testing.T, tree string) { commitFile(t, tree, "internal/x/x.go") }},
		"workflow":    {"tweak", func(t *testing.T, tree string) { commitFile(t, tree, "scripts/x.sh") }},
		"uncommitted": {"tweak", untracked},
		"feature":     {"feature", func(*testing.T, string) {}},
		"landed": {"tweak", func(t *testing.T, tree string) {
			commitFile(t, tree, "cmd/x.go")
			git(t, filepath.Dir(filepath.Dir(tree)), "merge", "-q", "--ff-only", "work/solo")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, path, tree, _ := boardDataFixture(t, tc.kind)
			tc.edit(t, tree)
			moveTo(t, ctx, "testing")
			moveTo(t, ctx, "shipping")
			if body := readFile(t, path); strings.Contains(body, "- [x]") || strings.Contains(body, "N/A") {
				t.Errorf("boxes were ticked:\n%s", body)
			}
		})
	}
}

// AC2: code added after the boxes were marked refuses the next move and
// the ship, naming the boxes and the uncheck; unticked, both hold again.
func TestBoardDataBoxesRefusedOnceCodeChanges(t *testing.T) {
	ctx, path, tree, out := boardDataFixture(t, "tweak")
	moveTo(t, ctx, "testing")
	commitFile(t, tree, "cmd/x.go")
	before := readFile(t, path)
	err := runTransition(ctx, []string{"solo", "--to", "shipping"})
	if err == nil || !strings.Contains(err.Error(), "T1, T2, T4 say N/A") || !strings.Contains(err.Error(), "cmd/x.go") ||
		!strings.Contains(err.Error(), "uncheck solo T1 T2 T4") {
		t.Fatalf("err = %v", err)
	}
	if readFile(t, path) != before {
		t.Error("a refused move changed the issue")
	}
	var code *exitCodeError
	if err := runShip(ctx, []string{"--no-changelog", "--check", "touch ran"}); !errors.As(err, &code) || code.Code != 1 {
		t.Fatalf("ship err = %v", err)
	}
	if got := lastLine(out.String()); got != "ship: NOT LANDED (N/A boxes no longer hold)" {
		t.Errorf("last line %q", got)
	}
	if err := runUncheck(ctx, []string{"solo", "T1", "T2", "T4"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readFile(t, path), "N/A") {
		t.Error("uncheck left the N/A")
	}
	moveTo(t, ctx, "shipping")
}

// The changelog box marked N/A ships with no flag; the form by hand is
// refused on a branch that changes a file and on a box that isn't code-only.
func TestBoardDataShipAndHandForm(t *testing.T) {
	ctx, path, tree, out := boardDataFixture(t, "tweak")
	moveTo(t, ctx, "testing")
	moveTo(t, ctx, "shipping")
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "chore(board): data")
	data := readFile(t, path)
	naRefused(t, runCheck(ctx, []string{"solo", "S1", "--na", tracker.NABoardDataOnly}), path, data, "code-only boxes")
	if err := runShip(ctx, []string{"--check", "true"}); err != nil {
		t.Fatalf("ship: %v\n%s", err, out)
	}

	ctx, path, tree, _ = boardDataFixture(t, "tweak")
	commitFile(t, tree, "cmd/x.go")
	moveTo(t, ctx, "testing")
	moveTo(t, ctx, "shipping")
	data = readFile(t, path)
	naRefused(t, runCheck(ctx, []string{"solo", "S2", "--na", tracker.NABoardDataOnly}), path, data, "code-only boxes")
	naRefused(t, runCheck(ctx, []string{"solo", "T1", "--na", tracker.NABoardDataOnly}), path, data, "code-only boxes")
}
