package proof

import (
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func holdComment(id int, at time.Time, text string) tracker.Comment {
	return tracker.Comment{ID: id, Date: at.Format(time.RFC3339), Text: text}
}

func afterInstallReport4() Report {
	return Report{Criteria: []Criterion{
		{ID: "AC1", Text: "The lead sees the line (after install: issue-cli lead tick)"},
		{ID: "AC2", Text: "A value", Links: []CheckedLink{{Link: Link{Kind: tracker.ProofValue, Ref: "after install: issue-cli check-script x --yes"}}}},
		{ID: "AC3", Text: "Plain value", Links: []CheckedLink{{Link: Link{Kind: tracker.ProofValue, Ref: "690 vs 380"}, Check: Check{OK: true, State: "reported"}}}},
		{ID: "AC4", Text: "Window (after install: count over 7 days)", Links: []CheckedLink{{Link: Link{Kind: tracker.ProofValue, Ref: "After install: count"}}}},
	}}
}

// An after-install value passes the gate (Proven) but holds its box open
// until the lead's comment passes it; a plain value ticks as before.
func TestAfterInstallValueHoldsTheBoxOpen(t *testing.T) {
	r := afterInstallReport4()
	r.markHolds(nil)
	for _, id := range []string{"AC2", "AC4"} {
		c := criterion(t, r, id)
		if !c.Proven() {
			t.Errorf("%s not proven: the gate must still list it as reported", id)
		}
		if c.Tickable() || !strings.Contains(c.Hold, "tests: after install of <version>: "+id+" pass") {
			t.Errorf("%s tickable=%v hold=%q, want held with the comment to post", id, c.Tickable(), c.Hold)
		}
	}
	if c := criterion(t, r, "AC3"); !c.Tickable() || c.Hold != "" {
		t.Errorf("AC3 plain value: tickable=%v hold=%q, want tickable", c.Tickable(), c.Hold)
	}
	// AC1 names its check in its text but has no link: unproven, and held.
	if c := criterion(t, r, "AC1"); c.Proven() || c.Hold == "" {
		t.Errorf("AC1: proven=%v hold=%q", c.Proven(), c.Hold)
	}
}

// The lead's comments: a named id with no verdict is T0 and keeps the box
// open; "pass" ticks it; "fail" fails the link; ids before one verdict share
// it; the newest comment wins and T0 stays the first.
func TestAfterInstallVerdictFromTheLeadsComment(t *testing.T) {
	day := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	r := afterInstallReport4()
	r.markHolds([]tracker.Comment{
		holdComment(1, day, "tests: after install of v0.66.0: AC4 window open, T1 2026-12-03"),
		holdComment(2, day.Add(time.Hour), "tests: after install of v0.66.0: AC1, AC2 pass"),
		holdComment(3, day.Add(2*time.Hour), "progress: AC2 fail is not a verdict"),
	})
	for _, id := range []string{"AC1", "AC2"} {
		if c := criterion(t, r, id); c.Hold != "" {
			t.Errorf("%s hold=%q after the lead's pass", id, c.Hold)
		}
	}
	if c := criterion(t, r, "AC2"); !c.Tickable() || !strings.Contains(c.Links[0].Check.State, "passed after install of v0.66.0") {
		t.Errorf("AC2 = %+v, want tickable, passed after install", c)
	}
	c := criterion(t, r, "AC4")
	if c.Tickable() || !strings.Contains(c.Hold, "window open since 2026-11-26, T0") || !strings.Contains(c.Links[0].Check.State, "T0 2026-11-26") {
		t.Errorf("AC4 = %+v, want held with T0 2026-11-26", c)
	}

	r = afterInstallReport4()
	r.markHolds([]tracker.Comment{
		holdComment(1, day, "tests: after install of v0.66.0: AC4 window open"),
		holdComment(2, day.Add(7*24*time.Hour), "tests: after install of v0.66.1: AC4 fail: 3 vs 5, AC2 passed"),
	})
	c = criterion(t, r, "AC4")
	if c.Proven() || !strings.Contains(c.Links[0].Check.State, "failed after install of v0.66.1") || c.Links[0].Check.Fix == "" {
		t.Errorf("AC4 after fail = %+v, want an unproven link with a fix", c)
	}
	if c := criterion(t, r, "AC2"); !c.Tickable() {
		t.Errorf("AC2 after \"AC2 passed\" = %+v, want tickable", c)
	}
}

// A criterion its playtest steps claim ticks only when every one of them
// passed, whatever else proves it; a stale step holds nothing.
func TestStepsThatClaimACriterionMustAllPassToTick(t *testing.T) {
	step := func(ref string, ok bool, state string) CheckedLink {
		return CheckedLink{Link: Link{Kind: tracker.ProofStep, Ref: ref, Source: SourcePlaytest, From: "s"}, Check: Check{OK: ok, State: state}}
	}
	r := Report{Criteria: []Criterion{
		{ID: "AC1", Links: []CheckedLink{step("TP3", true, "passed"), step("TP6", false, "not run")}},
		{ID: "AC2", Links: []CheckedLink{step("TP3", true, "passed"), step("TP4", true, "passed")}},
		{ID: "AC3", Links: []CheckedLink{{Link: Link{Kind: tracker.ProofTest, Ref: "TestX"}, Check: Check{OK: true}}, step("TP5", false, "failed")}},
		{ID: "AC4", Links: []CheckedLink{step("TP3", true, "passed"), {Link: Link{Kind: tracker.ProofStep, Ref: "TP9", Stale: true}, Check: Check{State: "stale"}}}},
	}}
	r.markHolds(nil)
	if c := criterion(t, r, "AC1"); !c.Proven() || c.Tickable() || c.Hold != "1 of 2 steps that claim AC1 passed; it ticks when TP6 (not run) passes too" {
		t.Errorf("AC1 = proven %v tickable %v hold %q", c.Proven(), c.Tickable(), c.Hold)
	}
	if c := criterion(t, r, "AC3"); c.Tickable() || !strings.Contains(c.Hold, "TP5 (failed)") {
		t.Errorf("AC3 = tickable %v hold %q, want held by TP5", c.Tickable(), c.Hold)
	}
	for _, id := range []string{"AC2", "AC4"} {
		if c := criterion(t, r, id); !c.Tickable() {
			t.Errorf("%s hold %q, want tickable", id, c.Hold)
		}
	}
}
