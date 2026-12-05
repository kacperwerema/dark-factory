package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// decision challenges on a log with no open challenge says so; with one it
// prints that one through writeChallenge, its propose: line only when set.
func TestDecisionChallengesEmptyAndOne(t *testing.T) {
	proj, _ := ledgerFixture(t)
	asOwner(t)
	out, err := decisionAt(proj, "challenges")
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, out, "No open challenges.")
	assertNotContains(t, out, "== Open challenges")

	asWorkerOn(t, "sim/creeps")
	if _, err := decisionAt(proj, "challenge", "sim/rules#D-1", "--why", "camps need their own rule"); err != nil {
		t.Fatal(err)
	}
	out, err = decisionAt(proj, "challenges")
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, out, "== Open challenges (1) ==\nsim/rules#D-1 · for sim/creeps · 2026-11-01\n    why: camps need their own rule\n")
	assertNotContains(t, out, "propose:")
}

// inForceList on an issue with no decision in reach is empty; with one
// decision of its own it is that one.
func TestInForceListEmptyAndOne(t *testing.T) {
	proj, _ := makeGateFixture(t, "in progress", "", true)
	ctx, _, _ := newTestContext(proj, false)
	ctx.Now = func() time.Time { return time.Date(2026, 11, 1, 9, 0, 0, 0, time.Local) }
	issue, list, err := inForceList(ctx, "cli/sample", "")
	if err != nil {
		t.Fatal(err)
	}
	if issue == nil || len(list) != 0 {
		t.Fatalf("no decisions: issue %v, list %+v", issue, list)
	}

	path := filepath.Join(proj.IssueDir, "CLI", "sample.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, append(data, []byte("\n## Decisions\n\n- **D-1** · 2026-10-01 · chat: Keep it short, \"yes\"\n")...), 0o644)
	_, list, err = inForceList(ctx, "cli/sample", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Entry.Ref != "cli/sample#D-1" {
		t.Fatalf("one decision: %+v", list)
	}
	if _, _, err := inForceList(ctx, "cli/nope", ""); err == nil {
		t.Error("an unknown slug: no error")
	}
}
