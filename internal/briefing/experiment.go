package briefing

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/experiment"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/yolo"
)

// experimentTitlePrefix starts the title of an experiment filed as a chore
// ("Experiment: continue against fresh per stage on the golden set"), which
// may not carry the experiment label.
const experimentTitlePrefix = "experiment:"

// IsExperimentIssue reports whether issue is an experiment: labelled
// experiment, or titled "Experiment: …".
func IsExperimentIssue(issue *tracker.Issue) bool {
	if issue == nil {
		return false
	}
	return experiment.Is(issue.Labels) || strings.HasPrefix(strings.ToLower(strings.TrimSpace(issue.Title)), experimentTitlePrefix)
}

// ExperimentPreconditionStop is what a worker does when an experiment's
// precondition fails: one question, then stop, before any code is read.
// Retro sweep o-20261126-bc1d cause 4: a worker read the harness first and
// only then found the golden set empty.
const ExperimentPreconditionStop = "If it shows no benchmark (\"No benchmark yet\") or no golden tasks, the experiment can't run: post one `question:` comment (the owner picks the golden tasks: `issue-cli bench candidates`, then `issue-cli bench task add <name> <slug>`) and stop. Don't read code, the harness or the benchmark first."

// ExperimentPromptSection is the briefing section of an experiment: its
// precondition (the benchmark has a golden set), checked before anything
// else, and the status the owner reviews it at. "" for any other issue.
func ExperimentPromptSection(issue *tracker.Issue, wf *tracker.WorkflowConfig) string {
	if !IsExperimentIssue(issue) {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Experiment: precondition and review\n\n")
	b.WriteString("This issue is an experiment: it runs on the benchmark's golden set. Check that first, before reading any code: `issue-cli bench` must show a benchmark with golden tasks.\n")
	b.WriteString(ExperimentPreconditionStop + "\n")
	b.WriteString(ExperimentReviewLine(issue, wf) + "\n")
	return b.String()
}

// ExperimentReviewLine names the status the owner reviews the experiment at:
// the target of the last approval gate on its type's path
// (yolo.AdoptionGate), which waits for the owner even under YOLO; on a path
// without one (a chore: idea, in progress, done) its last status, reviewed
// from the worker's progress: and question: comments.
func ExperimentReviewLine(issue *tracker.Issue, wf *tracker.WorkflowConfig) string {
	if wf != nil && wf.ActiveType == "" && issue != nil && issue.Type != "" {
		wf = wf.ForType(issue.Type)
	}
	if from, to, ok := yolo.AdoptionGate(wf); ok {
		return fmt.Sprintf("The owner reviews it at %s: the gate %s → %s waits for the owner's approval, even under YOLO. Adopting a variant is the owner's word, never yours.", to, from, to)
	}
	last := "done"
	if wf != nil {
		for _, s := range wf.GetStatusOrder() {
			if st := wf.GetStatus(s); st != nil && !st.Optional {
				last = s
			}
		}
	}
	return fmt.Sprintf("The owner reviews it at %s: its path has no approval gate, so the owner reviews your progress: and question: comments once it gets there. Adopting a variant is the owner's word, never yours.", last)
}
