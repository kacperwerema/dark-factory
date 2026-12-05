package main

import (
	"strings"
	"testing"
)

// epicWorkflow is a feature path with an epic type beside it, as the
// development template has: a feature at backlog can't jump to done.
const epicWorkflow = `
statuses:
  - name: idea
  - name: backlog
  - name: in progress
  - name: testing
  - name: shipping
  - name: done
  - name: parked
    optional: true
default_type: feature
types:
  feature:
    description: "Full path"
  epic:
    description: "Tracking only"
    path: [idea, in progress, done, parked]
    transitions:
      - from: in progress
        to: done
        actions:
          - type: validate
            rule: children_closed
            values: ["done", "parked"]
`

func childFile(title, status, parent string) string {
	return "---\ntitle: \"" + title + "\"\nstatus: \"" + status + "\"\ntype: \"feature\"\nparent: \"" + parent + "\"\n---\n\nbody\n"
}

func TestAParentFeatureWithEveryChildDoneClosesInOneStep(t *testing.T) {
	proj := typedProject(t, epicWorkflow, map[string]string{
		"ledger":  issueFile("ledger", "backlog", "feature"),
		"part-a":  childFile("part-a", "done", "ledger"),
		"part-b":  childFile("part-b", "done", "ledger"),
		"board":   issueFile("board", "backlog", "feature"),
		"piece-a": childFile("piece-a", "done", "board"),
		"piece-b": childFile("piece-b", "in progress", "board"),
		"plain":   issueFile("plain", "backlog", "feature"),
	})

	// A dry run says what it would do and writes nothing.
	ctx, out, _ := newTestContext(proj, false)
	if err := runTransition(ctx, []string{"ledger", "--to", "done", "--dry-run"}); err != nil {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if !strings.Contains(out.String(), `Dry run: would retype it feature → epic at "in progress"`) {
		t.Errorf("dry-run output:\n%s", out)
	}
	if got := readIssue(t, proj, "ledger"); got.Status != "backlog" || got.Type != "feature" {
		t.Errorf("ledger after the dry run: status=%q type=%q", got.Status, got.Type)
	}

	ctx, out, _ = newTestContext(proj, false)
	if err := runTransition(ctx, []string{"ledger", "--to", "done"}); err != nil {
		t.Fatalf("every child done: %v\n%s", err, out)
	}
	if got := readIssue(t, proj, "ledger"); got.Status != "done" || got.Type != "epic" {
		t.Errorf("ledger after the move: status=%q type=%q, want done, epic", got.Status, got.Type)
	}
	for _, want := range []string{
		"Epic: ledger is the parent of 2 issues, every one closed: part-a (done), part-b (done)",
		"✓ Type: feature → epic, status backlog → in progress",
		"in progress → done",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	// One child still open: refused, the child named, nothing changed.
	ctx, out, _ = newTestContext(proj, false)
	err := runTransition(ctx, []string{"board", "--to", "done"})
	if err == nil || !strings.Contains(err.Error(), "still open: piece-b (in progress)") || strings.Contains(err.Error(), "piece-a") {
		t.Errorf("one child open: err = %v", err)
	}
	if got := readIssue(t, proj, "board"); got.Status != "backlog" || got.Type != "feature" {
		t.Errorf("board after the refusal: status=%q type=%q, want backlog, feature", got.Status, got.Type)
	}
	if strings.Contains(out.String(), "✓") {
		t.Errorf("a refusal printed a move:\n%s", out)
	}

	// Not a parent: the feature path's own refusal, as before.
	ctx, _, _ = newTestContext(proj, false)
	err = runTransition(ctx, []string{"plain", "--to", "done"})
	if err == nil || !strings.Contains(err.Error(), `must go to "in progress" next`) {
		t.Errorf("plain feature backlog → done: err = %v", err)
	}
}

func TestSetTypeEpicWorksAtAnyStatusForAParent(t *testing.T) {
	proj := typedProject(t, epicWorkflow, map[string]string{
		"umbrella": issueFile("umbrella", "testing", "feature"),
		"kid":      childFile("kid", "in progress", "umbrella"),
		"lone":     issueFile("lone", "testing", "feature"),
	})

	ctx, out, _ := newTestContext(proj, false)
	if err := runSetType(ctx, []string{"umbrella", "epic"}); err != nil {
		t.Fatal(err)
	}
	if got := readIssue(t, proj, "umbrella"); got.Type != "epic" || got.Status != "in progress" {
		t.Errorf("umbrella after set-type: type=%q status=%q", got.Type, got.Status)
	}
	if !strings.Contains(out.String(), "✓ Status: testing → in progress") {
		t.Errorf("set-type output:\n%s", out)
	}

	// Not a parent: still the human's call past the first status.
	ctx, _, _ = newTestContext(proj, false)
	if err := runSetType(ctx, []string{"lone", "epic"}); err == nil || !strings.Contains(err.Error(), "the human's call") {
		t.Errorf("lone set-type epic err = %v", err)
	}
}
