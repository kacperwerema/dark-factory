package proof

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// An after-ship value or a "(after ship: …)" criterion passes the gate but
// holds its box until the lead's "tests: after ship: <AC> pass"; "fail"
// fails the link; an after-install value next to it keeps its own verdict.
func TestAfterShipValueHoldsUntilTheLeadsVerdict(t *testing.T) {
	report := func() Report {
		return Report{Criteria: []Criterion{
			{ID: "AC1", Text: "The release picks it", Links: []CheckedLink{{Link: Link{Kind: tracker.ProofValue, Ref: "after ship: the next release names it"}}}},
			{ID: "AC2", Text: "A real clean keeps it (after ship: issue-cli clean on the live board)"},
			{ID: "AC3", Text: "Install", Links: []CheckedLink{{Link: Link{Kind: tracker.ProofValue, Ref: "after install: issue-cli lead tick"}}}},
		}}
	}
	r := report()
	r.markHolds(nil)
	c := criterion(t, r, "AC1")
	if !c.Proven() || c.Tickable() || c.Hold != `after ship: the box ticks on the lead's comment "tests: after ship: AC1 pass"` {
		t.Errorf("AC1 proven=%v tickable=%v hold=%q", c.Proven(), c.Tickable(), c.Hold)
	}
	if c := criterion(t, r, "AC2"); c.Proven() || !strings.Contains(c.Hold, "tests: after ship: AC2 pass") {
		t.Errorf("AC2 (marker, no link) proven=%v hold=%q", c.Proven(), c.Hold)
	}

	day := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	r = report()
	r.markHolds([]tracker.Comment{
		holdComment(1, day, "tests: after ship: AC1 fail: the release missed it"),
		holdComment(2, day.Add(time.Hour), "tests: after ship: AC3 pass"),
	})
	if c := criterion(t, r, "AC1"); c.Proven() || !strings.Contains(c.Links[0].Check.State, "failed after ship") || c.Links[0].Check.Fix == "" {
		t.Errorf("AC1 after fail = %+v", c)
	}
	if c := criterion(t, r, "AC3"); c.Tickable() || !strings.Contains(c.Hold, "after install of <version>") {
		t.Errorf("AC3: an after-ship comment must not pass an after-install value: tickable=%v hold=%q", c.Tickable(), c.Hold)
	}

	r = report()
	r.markHolds([]tracker.Comment{
		holdComment(1, day, "tests: after ship: AC1 fail"),
		holdComment(2, day.Add(time.Hour), "tests: after ship: AC1, AC2 pass"),
	})
	for _, id := range []string{"AC1", "AC2"} {
		if c := criterion(t, r, id); c.Hold != "" {
			t.Errorf("%s hold=%q after the lead's pass", id, c.Hold)
		}
	}
	if c := criterion(t, r, "AC1"); !c.Tickable() || !strings.Contains(c.Links[0].Check.State, "passed after ship") {
		t.Errorf("AC1 after pass = %+v", c)
	}
}

// IssueAfterShipWaits lists a closed issue's open after-ship checks with no
// verdict yet: none before the issue is closed, none once the lead passed
// or failed it, none for a ticked box.
func TestIssueAfterShipWaitsOnlyForLandedIssues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ship.md")
	body := "---\ntitle: ship\nstatus: done\n---\n\n## Acceptance Criteria\n- [ ] AC1 The release picks it\n- [ ] AC2 A real clean keeps it (after ship: issue-cli clean)\n- [x] AC3 Done (after ship: x)\n- [ ] AC4 Plain\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	store := tracker.DataStore{Proofs: map[string][]tracker.ProofLink{
		"AC1": {{Kind: tracker.ProofValue, Ref: "after ship: the next release names it"}},
		"AC4": {{Kind: tracker.ProofValue, Ref: "690 vs 380"}},
	}}
	if err := tracker.SaveData(path, store); err != nil {
		t.Fatal(err)
	}
	issue, err := tracker.ParseIssue(path, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	issue.FilePath = path
	open := func(*tracker.Issue) bool { return false }
	done := func(*tracker.Issue) bool { return true }
	if got := IssueAfterShipWaits(issue, open); len(got) != 0 {
		t.Fatalf("not landed: %+v", got)
	}
	got := IssueAfterShipWaits(issue, done)
	if len(got) != 2 || got[0].ID != "AC1" || got[0].Command != "the next release names it" || got[1].ID != "AC2" {
		t.Fatalf("landed: %+v, want AC1 (its value) and AC2 (its text)", got)
	}
	if err := tracker.AddComment(path, 0, "tests: after ship: AC1 pass", "lead"); err != nil {
		t.Fatal(err)
	}
	if err := tracker.AddComment(path, 0, "tests: after ship: AC2 window", "lead"); err != nil {
		t.Fatal(err)
	}
	if got := IssueAfterShipWaits(issue, done); len(got) != 1 || got[0].ID != "AC2" {
		t.Fatalf("after AC1 pass, AC2 named with no verdict: %+v, want AC2 only", got)
	}
}

// A criterion that quotes the mark in backticks is about the mark, not held
// by it: the post-ship proof's own AC1 was held open by its quoted
// `(after ship: …)`. A mark outside the code span still holds.
func TestAfterShipMarkInsideBackticksHoldsNothing(t *testing.T) {
	quoted := "`issue-cli prove <slug> AC<n> --value \"after ship: <check>\"` (or a criterion whose text names `(after ship: …)`) passes the criteria_proven gate"
	cases := []struct {
		text string
		want bool
	}{
		{quoted, false},
		{"names ``(after ship: x)`` in a double span", false},
		{"A real clean keeps it (after ship: issue-cli clean)", true},
		{"Quotes `x` and keeps it (after ship: `issue-cli clean` on the live board)", true},
		{"An unclosed ` before (after ship: y)", true},
	}
	for _, c := range cases {
		if got := IsAfterShipCriterion(c.text, nil); got != c.want {
			t.Errorf("IsAfterShipCriterion(%q) = %v, want %v", c.text, got, c.want)
		}
	}
	r := Report{Criteria: []Criterion{{ID: "AC1", Text: quoted}}}
	r.markHolds(nil)
	if c := criterion(t, r, "AC1"); c.Hold != "" {
		t.Errorf("AC1 quoting the mark: hold=%q, want none", c.Hold)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "quoted.md")
	body := "---\ntitle: quoted\nstatus: done\n---\n\n## Acceptance Criteria\n- [ ] AC1 " + quoted + "\n- [ ] AC2 Kept (after ship: issue-cli clean)\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	issue, err := tracker.ParseIssue(path, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	issue.FilePath = path
	if got := IssueAfterShipWaits(issue, func(*tracker.Issue) bool { return true }); len(got) != 1 || got[0].ID != "AC2" {
		t.Fatalf("waits = %+v, want AC2 only", got)
	}
}
