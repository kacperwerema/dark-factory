package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// TestProveAfterShipValueWaitsOnTheLead: prove --value "after ship: …"
// says to stop, passes the criteria_proven gate and leaves the box open;
// the lead's "tests: after ship: AC1 pass" comment ticks it on the next prove.
func TestProveAfterShipValueWaitsOnTheLead(t *testing.T) {
	proj, issuePath, _ := makeProofFixture(t, "2026-10-23")
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runProve(ctx, []string{"cli/sample", "AC1", "--value", "after ship: the next release names it"}); err != nil {
		t.Fatal(err)
	}
	out := stdout.String()
	assertContains(t, out, "AC1 is checked by the lead after ship: after ship: the next release names it")
	assertContains(t, out, "no --na")
	assertContains(t, out, `box stays open: after ship: the box ticks on the lead's comment "tests: after ship: AC1 pass"`)

	ctx, _, _ = newTestContext(proj, false)
	if err := runProve(ctx, []string{"cli/sample", "AC2", "--value", "glows at 2px"}); err != nil {
		t.Fatal(err)
	}
	ctx, _, _ = newTestContext(proj, false)
	if err := runTransition(ctx, []string{"cli/sample", "--to", "human-testing"}); err != nil {
		t.Fatalf("the gate held on an after-ship value: %v", err)
	}
	assertContains(t, readFile(t, issuePath), "- [ ] The count shows on the card")

	if err := tracker.AddComment(issuePath, 0, "tests: after ship: AC1 pass", "cli"); err != nil {
		t.Fatal(err)
	}
	ctx, stdout, _ = newTestContext(proj, false)
	if err := runProve(ctx, []string{"cli/sample"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), "✓ Ticked AC1 (proven)")
	assertContains(t, readFile(t, issuePath), "- [x] The count shows on the card")
}

// check refusing a criterion names the after-ship form, the slot a worker
// reached for --na to fill.
func TestCheckRefusalOfACriterionNamesAfterShip(t *testing.T) {
	proj, _, _ := makeProofFixture(t, "2026-10-23")
	ctx, _, _ := newTestContext(proj, false)
	err := runCheck(ctx, []string{"cli/sample", "AC1", "--na", "only the lead can check it after the release"})
	if err == nil || !strings.Contains(err.Error(), `issue-cli prove cli/sample <AC-id> --value "after ship: `) {
		t.Fatalf("check --na of a criterion: %v, want the after-ship form", err)
	}
}

// The lead's tick says a landed issue's open after-ship check once, with
// the comment to post; an issue not yet closed gets no line, and none once
// the lead's verdict is on it.
func TestLeadTickSaysAnAfterShipCheckOnce(t *testing.T) {
	proj, _, _ := tickProject(t)
	stubStart(t)
	body := func(status string) string {
		return "---\ntitle: \"rel\"\nstatus: \"" + status + "\"\n---\n\n## Acceptance Criteria\n- [ ] The release picks it (after ship: the next release names it)\n"
	}
	path := filepath.Join(proj.IssueDir, "rel.md")
	if err := os.WriteFile(path, []byte(body("in progress")), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := tick(t, proj); strings.Contains(out, "after ship:") {
		t.Fatalf("not landed, yet the tick says it:\n%s", out)
	}
	if err := os.WriteFile(path, []byte(body("done")), 0o644); err != nil {
		t.Fatal(err)
	}
	out := tick(t, proj)
	want := `⚠ after ship: rel AC1: The release picks it (after ship: the next release names it) → issue-cli --project proj comment rel --text "tests: after ship: AC1 pass|fail: <what you saw>", then issue-cli --project proj prove rel`
	if !strings.Contains(out, want) {
		t.Fatalf("tick:\n%s\nwant %q", out, want)
	}
	if out := tick(t, proj); strings.Contains(out, "after ship:") {
		t.Fatalf("said twice:\n%s", out)
	}
	if err := tracker.AddComment(path, 0, "tests: after ship: AC1 pass", "lead"); err != nil {
		t.Fatal(err)
	}
	if got := afterShipWaits(proj, Identity{}, mustLoad(t, proj)); len(got) != 0 {
		t.Fatalf("after the lead's pass: %+v", got)
	}
}

func mustLoad(t *testing.T, proj *tracker.Project) []*tracker.Issue {
	t.Helper()
	issues, err := proj.LoadIssues()
	if err != nil {
		t.Fatal(err)
	}
	return issues
}
