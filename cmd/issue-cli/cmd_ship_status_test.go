package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// shipStatusWorkflow has two types that land from shipping: bugfix, whose
// path has the human-testing gate, and docs, which goes straight there from
// in progress; a chore has no branch to ship.
const shipStatusWorkflow = `
statuses:
  - name: "idea"
  - name: "in progress"
  - name: "testing"
  - name: "human-testing"
  - name: "shipping"
    prompt: "Land your branch: issue-cli ship."
  - name: "done"
  - name: "parked"
    optional: true
    global: true
transitions:
  - from: "idea"
    to: "in progress"
    actions:
      - type: require_human_approval
        status: "in progress"
types:
  bugfix:
    path: [idea, in progress, testing, human-testing, shipping, done, parked]
  docs:
    path: [idea, in progress, shipping, done, parked]
  chore:
    path: [idea, in progress, done, parked]
    statuses:
      - name: "in progress"
        prompt: "There is no branch to ship."
`

// shipStatusFixture is shipFixture with shipStatusWorkflow and the issue of
// type typ at status.
func shipStatusFixture(t *testing.T, typ, status string) (proj *tracker.Project, root, tree string) {
	t.Helper()
	proj, issuePath, root, tree := shipFixture(t)
	os.WriteFile(filepath.Join(root, "workflow.yaml"), []byte(strings.TrimSpace(shipStatusWorkflow)), 0o644)
	text := strings.Replace(string(mustRead(t, issuePath)), `status: "in progress"`, "status: \""+status+"\"\ntype: \""+typ+"\"", 1)
	os.WriteFile(issuePath, []byte(text), 0o644)
	return proj, root, tree
}

// ship refuses before any merge or check while the issue is not at the
// status its type lands from, naming that status and the transition to make.
func TestShipRefusesAnIssueNotAtItsLandingStatus(t *testing.T) {
	for _, tc := range []struct{ typ, status, next string }{
		{"bugfix", "idea", "in progress"},
		{"bugfix", "in progress", "testing"},
		{"bugfix", "human-testing", "shipping"},
		{"docs", "idea", "in progress"},
		{"docs", "in progress", "shipping"},
		// Past its landing status or parked: no forward transition leads there.
		{"bugfix", "done", ""},
		{"bugfix", "parked", ""},
	} {
		t.Run(tc.typ+" at "+tc.status, func(t *testing.T) {
			proj, root, tree := shipStatusFixture(t, tc.typ, tc.status)
			mainBefore, headBefore := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD")
			ctx, stdout, _ := newTestContext(proj, false)
			err := runShip(ctx, []string{"--check", "touch ran"})
			var code *exitCodeError
			if !errors.As(err, &code) || code.Code != 1 {
				t.Fatalf("err = %v, want exit code 1\n%s", err, stdout)
			}
			out := stdout.String()
			if tc.next != "" {
				assertContains(t, out, " transition cli/sample --to "+shell.Quote(tc.next))
				assertContains(t, out, "still waits")
			} else if strings.Contains(out, " transition cli/sample") {
				t.Errorf("names a transition that doesn't lead there:\n%s", out)
			}
			if got, want := lastLine(out), "ship: NOT LANDED (issue at "+tc.status+", it ships from shipping)"; got != want {
				t.Errorf("last line %q, want %q", got, want)
			}
			if gitLine(t, root, "rev-parse", "main") != mainBefore || gitLine(t, tree, "rev-parse", "HEAD") != headBefore {
				t.Error("a refused ship merged or moved main")
			}
			if _, err := os.Stat(filepath.Join(tree, "ran")); err == nil {
				t.Error("a refused ship ran the check")
			}
			// --dry-run says the same.
			ctx, stdout, _ = newTestContext(proj, false)
			if err := runShip(ctx, []string{"--dry-run", "--check", "touch ran"}); err != nil {
				t.Fatalf("ship --dry-run: %v", err)
			}
			assertContains(t, stdout.String(), "ship would refuse (issue at "+tc.status+", it ships from shipping)")
			if tc.next != "" {
				assertContains(t, stdout.String(), " transition cli/sample --to "+shell.Quote(tc.next))
			}
		})
	}
}

// At its landing status, and on a path that has none, the branch lands.
func TestShipLandsAtTheLandingStatusOrWithoutOne(t *testing.T) {
	for _, tc := range []struct{ typ, status string }{
		{"bugfix", "shipping"},
		{"docs", "shipping"},
		{"chore", "in progress"},
		{"chore", "idea"},
	} {
		t.Run(tc.typ+" at "+tc.status, func(t *testing.T) {
			proj, root, tree := shipStatusFixture(t, tc.typ, tc.status)
			ctx, stdout, stderr := newTestContext(proj, false)
			if err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"}); err != nil {
				t.Fatalf("ship: %v\n%s%s", err, stdout, stderr)
			}
			if got, head := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD"); got != head {
				t.Fatalf("main at %s, branch at %s", got, head)
			}
		})
	}
}

// --by-hand lands at another status for the lead, its why in the progress:
// comment; a worker and an empty why are refused with main untouched.
func TestShipByHand(t *testing.T) {
	asLead := func(t *testing.T) {
		t.Helper()
		t.Setenv(tracker.OwnSlugEnv, "")
		t.Setenv("ISSUE_VIEWER_LEAD_SCOPE", tracker.LeadScopeProject)
	}
	refused := func(t *testing.T, why, want string) {
		t.Helper()
		proj, root, _ := shipStatusFixture(t, "bugfix", "idea")
		if want != "workers don't land by hand" {
			asLead(t)
		}
		before := gitLine(t, root, "rev-parse", "main")
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			ctx, _, _ := newTestContext(proj, false)
			err := runShip(ctx, append([]string{"cli/sample", "--check", "true", "--by-hand", why}, extra...))
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%v: err = %v, want %q", extra, err, want)
			}
		}
		if gitLine(t, root, "rev-parse", "main") != before {
			t.Error("a refused --by-hand moved main")
		}
	}
	t.Run("worker", func(t *testing.T) { refused(t, "in a hurry", "workers don't land by hand") })
	t.Run("no why", func(t *testing.T) { refused(t, " ", "--by-hand needs a reason") })
	t.Run("lead", func(t *testing.T) {
		proj, root, tree := shipStatusFixture(t, "bugfix", "idea")
		asLead(t)
		ctx, stdout, stderr := newTestContext(proj, false)
		if err := runShip(ctx, []string{"cli/sample", "--check", "true", "--by-hand", "main is red"}); err != nil {
			t.Fatalf("ship --by-hand: %v\n%s%s", err, stdout, stderr)
		}
		if got, head := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD"); got != head {
			t.Fatalf("main at %s, branch at %s", got, head)
		}
		body := mustRead(t, filepath.Join(proj.IssueDir, "CLI", "sample.md"))
		assertContains(t, string(body), "landed by hand at idea: main is red")
	})
}
