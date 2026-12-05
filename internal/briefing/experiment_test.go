package briefing

import (
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// An experiment's briefing names its precondition (the benchmark has a
// golden set) and the status the owner reviews it at; when the precondition
// fails the worker posts one question: and stops before reading code
// (retro sweep o-20261126-bc1d, cause 4).
func TestBuildDispatchPrompt_ExperimentPrecondition(t *testing.T) {
	wf := tracker.DefaultWorkflow()
	proj := &tracker.Project{Slug: "proj"}
	stop := "post one `question:` comment (the owner picks the golden tasks: `issue-cli --project proj bench candidates`, then `issue-cli --project proj bench task add <name> <slug>`) and stop. Don't read code, the harness or the benchmark first."
	check := "Check that first, before reading any code: `issue-cli --project proj bench` must show a benchmark with golden tasks."

	cases := []struct {
		name, title, typ string
		labels           []string
		review           string // "" when the briefing has no experiment section
	}{
		{name: "chore titled Experiment:", title: "Experiment: continue against fresh per stage", typ: "chore",
			review: "The owner reviews it at done: its path has no approval gate"},
		{name: "labelled experiment", title: "Docs written with the code", typ: "feature", labels: []string{"experiment"},
			review: "The owner reviews it at done: the gate "},
		{name: "plain chore", title: "Nightly flush", typ: "chore"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if wf.ForType(c.typ).ActiveType != c.typ {
				t.Fatalf("the bundled workflow has no %s type", c.typ)
			}
			issue := &tracker.Issue{Slug: "factory/exp", Title: c.title, Type: c.typ, Labels: c.labels, Status: "in progress", BodyRaw: "Run the golden set twice."}
			p := BuildDispatchPrompt(proj, issue, wf.ForType(c.typ), "/w", nil).Prompt
			if c.review == "" {
				if strings.Contains(p, "## Experiment") {
					t.Fatalf("a non-experiment got the experiment section:\n%s", p)
				}
				return
			}
			for _, want := range []string{"## Experiment: precondition and review", check, stop, c.review, "Adopting a variant is the owner's word"} {
				if !strings.Contains(p, want) {
					t.Errorf("briefing lacks %q:\n%s", want, p)
				}
			}
			// The check comes before the status guidance sends the worker into the code.
			if i, j := strings.Index(p, check), strings.Index(p, "## Your lead"); i < 0 || j < 0 || i > j {
				t.Errorf("the precondition check should come early in the briefing (at %d, lead at %d)", i, j)
			}
		})
	}
}

// The review status follows the issue's own type path: the target of its
// last approval gate, and the unscoped workflow is scoped by issue.Type.
func TestExperimentReviewLine(t *testing.T) {
	wf := tracker.DefaultWorkflow()
	from, to := "", ""
	order := wf.ForType("feature").GetStatusOrder()
	for j := len(order) - 1; j > 0 && to == ""; j-- {
		for i := j - 1; i >= 0; i-- {
			if wf.ForType("feature").RequiredHumanApproval(order[i], order[j]) != "" {
				from, to = order[i], order[j]
				break
			}
		}
	}
	if to == "" {
		t.Skip("the bundled feature path has no approval gate")
	}
	got := ExperimentReviewLine(&tracker.Issue{Type: "feature", Labels: []string{"experiment"}}, wf)
	if !strings.Contains(got, "The owner reviews it at "+to+": the gate "+from+" → "+to+" waits for the owner's approval, even under YOLO.") {
		t.Fatalf("review line = %q, want the gate %s → %s", got, from, to)
	}
	if got := ExperimentReviewLine(&tracker.Issue{Type: "chore", Title: "Experiment: x"}, wf); !strings.HasPrefix(got, "The owner reviews it at done:") {
		t.Fatalf("chore review line = %q", got)
	}
}

// A fresh stage's briefing carries the experiment section too.
func TestStageBriefing_Experiment(t *testing.T) {
	wf := freshWorkflow(t, "in progress", 0)
	proj, issue := stageIssue(t, "in progress")
	issue.Title = "Experiment: fresh against continue"
	p := BuildDispatchPrompt(proj, issue, wf, t.TempDir(), nil)
	if p.Stage == nil {
		t.Fatal("in progress is not a fresh stage in this workflow")
	}
	if !strings.Contains(p.Prompt, "## Experiment: precondition and review") || !strings.Contains(p.Prompt, "and stop. Don't read code, the harness or the benchmark first.") {
		t.Fatalf("stage briefing lacks the experiment section:\n%s", p.Prompt)
	}
}
