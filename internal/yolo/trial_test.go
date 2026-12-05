package yolo

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// repoWorkflow is this repo's workflow.yaml scoped to typ.
func repoWorkflow(t *testing.T, typ string) *tracker.WorkflowConfig {
	t.Helper()
	wf, err := tracker.LoadWorkflow(filepath.Join("..", "..", "workflow.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return wf.ForType(typ)
}

// The gate that adopts a trial, per type of this repo's workflow: the last
// approval from the work status on (D-1 of
// workflow/a-trial-titled-try-waits-for-the-owner-at-its-adoption-gate-only-and-yolo-passes-the-gates-before-it).
func TestAdoptionGateOnTheRepoWorkflow(t *testing.T) {
	for typ, want := range map[string]string{
		"feature": "human-testing → documentation",
		"bugfix":  "human-testing → documentation",
		"tweak":   "testing → shipping",
		"docs":    "in progress → shipping",
		"report":  "human-testing → done",
		"epic":    "in progress → done",
		"chore":   "",
	} {
		from, to, ok := AdoptionGate(repoWorkflow(t, typ))
		got := ""
		if ok {
			got = from + " → " + to
		}
		if got != want {
			t.Errorf("%s: adoption gate %q, want %q", typ, got, want)
		}
	}
}

// A trial holds at its adoption gate only; an experiment, with or without
// trial beside it, at every gate; a plain issue at none.
func TestOwnerReasonTrialAndExperiment(t *testing.T) {
	wf := repoWorkflow(t, "feature")
	issue := func(labels ...string) *tracker.Issue { return &tracker.Issue{Labels: labels} }
	gates := [][2]string{{"in design", "backlog"}, {"backlog", "in progress"}, {"human-testing", "documentation"}}
	for _, g := range gates {
		adopt := g[0] == "human-testing"
		if got := Eligible(wf, issue("Trial"), g[0], g[1]); got == adopt {
			t.Errorf("trial %s → %s: Eligible %v", g[0], g[1], got)
		}
		if adopt && OwnerReason(wf, issue("trial"), g[0], g[1]) != TrialNote {
			t.Errorf("trial's adoption gate says %q", OwnerReason(wf, issue("trial"), g[0], g[1]))
		}
		for _, labels := range [][]string{{"experiment"}, {"trial", "experiment"}} {
			if Eligible(wf, issue(labels...), g[0], g[1]) || OwnerReason(wf, issue(labels...), g[0], g[1]) != ExperimentNote {
				t.Errorf("%v %s → %s passes or says another reason", labels, g[0], g[1])
			}
		}
		if !Eligible(wf, issue(), g[0], g[1]) {
			t.Errorf("plain issue %s → %s held", g[0], g[1])
		}
	}
	for _, want := range []string{"Stop here", "question: comment", "adopt or drop"} {
		if !strings.Contains(TrialNote, want) {
			t.Errorf("TrialNote lacks %q: %s", want, TrialNote)
		}
	}
}
