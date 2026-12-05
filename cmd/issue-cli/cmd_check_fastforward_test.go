package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// AC1: this repo's shipping prompt (the workflow that fast-forwards local
// main) names the clean re-merge rule, the focused-tests command and the
// full validate on the landed tree, as issue-cli ship runs them.
func TestShippingPromptCleanReMergeRule(t *testing.T) {
	wf, err := tracker.LoadWorkflow(repoWorkflowPath)
	if err != nil {
		t.Fatal(err)
	}
	prompt := ""
	for _, s := range wf.Statuses {
		if s.Name == "shipping" {
			prompt = s.Prompt
		}
	}
	if prompt == "" {
		t.Fatal("workflow.yaml has no shipping prompt")
	}
	for _, w := range []string{
		"If it refuses because main moved, merge main again",
		"When that re-merge is clean (no conflicts), `go build ./... && go vet ./...` and `go test` of the packages your branch touches (`ship`'s re-check) are enough",
		"then run the full `make validate` on the landed tree",
		"After a conflict, run the full `make validate` again",
		"check refuses it while main doesn't contain your branch head",
	} {
		assertContains(t, prompt, w)
	}
}

// AC2: ticking the fast-forward box while main doesn't contain the
// branch head is refused, naming both heads; after the fast-forward it
// ticks. A box ticked by --all is held the same way.
func TestCheckFastForwardBoxWaitsForMain(t *testing.T) {
	body := "## Shipping\n\n- [ ] Local `main` merged into the branch and `make validate` green after the merge\n" +
		"- [ ] Local main fast-forwarded to the branch (`git -C <main checkout> merge --ff-only <branch>`; no push, no pull request)\n"
	proj, g := shipProject(t, map[string]string{"ship": "---\ntitle: \"Ship\"\nstatus: \"shipping\"\n---\n\n" + body})
	g("checkout", "-q", "-b", "work/ship")
	if err := os.WriteFile(filepath.Join(proj.WorkDir, "x.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g("add", "x.go")
	g("commit", "-q", "-m", "feat: x")
	branchHead := g("rev-parse", "HEAD")
	g("checkout", "-q", "main")
	mainHead := g("rev-parse", "HEAD")

	for _, args := range [][]string{{"ship", "S2"}, {"ship", "--section", "Shipping", "--all"}, {"ship", "fast-forwarded"}} {
		ctx, _, _ := newTestContext(proj, false)
		err := runCheck(ctx, args)
		if err == nil {
			t.Fatalf("check %v ticked the fast-forward box before main had the branch", args)
		}
		for _, w := range []string{"✗ not ticked", "main is at " + mainHead[:7], "work/ship is at " + branchHead[:7], "issue-cli", "ship ship"} {
			assertContains(t, err.Error(), w)
		}
		if n := countFastForwardTicks(loadLeadIssue(t, proj, "ship").BodyRaw); n != 0 {
			t.Fatalf("check %v: the box was written ticked", args)
		}
	}

	// transition --check and its dry run ask the same guard.
	issue := loadLeadIssue(t, proj, "ship")
	ctx0, _, _ := newTestContext(proj, false)
	if err := tickForTransition(ctx0, issue, []string{"S1", "S2"}); err == nil {
		t.Fatal("transition --check ticked the fast-forward box before main had the branch")
	} else {
		assertContains(t, err.Error(), "✗ not ticked")
		assertContains(t, err.Error(), "Nothing was moved")
	}
	if _, err := probeTicked(ctx0, issue, []string{"S1", "S2"}); err == nil {
		t.Fatal("transition --dry-run --check would tick the fast-forward box before main had the branch")
	}

	// S1 alone is not the fast-forward box: it ticks.
	ctx, _, _ := newTestContext(proj, false)
	if err := runCheck(ctx, []string{"ship", "S1"}); err != nil {
		t.Fatalf("S1: %v", err)
	}

	g("merge", "-q", "--ff-only", "work/ship")
	// main moved past the branch head after the fast-forward: still landed.
	if err := os.WriteFile(filepath.Join(proj.WorkDir, "y.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g("add", "y.go")
	g("commit", "-q", "-m", "feat: y")
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheck(ctx, []string{"ship", "S2"}); err != nil {
		t.Fatalf("after the fast-forward: %v", err)
	}
	assertContains(t, out.String(), "✓ Checked: S2")
}

// Without a work branch (or a repository) there is nothing to compare:
// the box ticks.
func TestCheckFastForwardBoxWithoutBranch(t *testing.T) {
	proj, _ := shipProject(t, map[string]string{"ship": "---\ntitle: \"Ship\"\nstatus: \"shipping\"\n---\n\n## Shipping\n\n- [ ] Local main fast-forwarded to the branch\n"})
	ctx, _, _ := newTestContext(proj, false)
	if err := runCheck(ctx, []string{"ship", "S1"}); err != nil {
		t.Fatal(err)
	}
}

func TestIsFastForwardBox(t *testing.T) {
	for label, want := range map[string]bool{
		"Local main fast-forwarded to the branch (`git -C <main checkout> merge --ff-only <branch>`; no push, no pull request)": true,
		"Local `main` merged into the branch and `make validate` green after the merge":                                         false,
		"Commit pushed to the remote": false,
	} {
		if got := isFastForwardBox(label); got != want {
			t.Errorf("IsFastForwardBox(%q) = %v", label, got)
		}
	}
}
