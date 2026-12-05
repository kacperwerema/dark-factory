package routing

import (
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// withStage fills s's stage fields from wf, the workflow scoped to issue
// (ForIssue): the stage of its status and, in the build, why the next start
// goes back to the plan model.
func withStage(s *Subject, wf *tracker.WorkflowConfig, issue *tracker.Issue) {
	st := wf.StageModelsOn()
	if st == nil {
		return
	}
	s.Stage = wf.StageAt(issue.Status)
	s.BuildFrom = strings.TrimSpace(st.BuildFrom)
	if s.Stage == tracker.StageBuild {
		s.Escalated = tracker.BuildEscalation(issue.Comments())
	}
}

// stageModel is the model routing: stages: gives a worker start of s on
// agent, and why; ok is false when the stages say nothing for it (off, not
// its stage's agent, a lead, a type they don't cover). "" is the project's
// own model.
func stageModel(cfg *tracker.RoutingConfig, s Subject, agent string) (model, why string, ok bool) {
	if cfg == nil || !cfg.Stages.On() || s.Lead || s.Stage == "" {
		return "", "", false
	}
	st := cfg.Stages
	if !strings.EqualFold(st.AgentFor(cfg), agent) {
		return "", "", false
	}
	switch {
	case s.Stage == tracker.StageBuild && s.Escalated != "":
		return st.StageModelFor(tracker.StagePlan), "plan model: " + s.Escalated, true
	case s.Stage == tracker.StageBuild:
		return st.StageModelFor(tracker.StageBuild), "build stage (from " + s.BuildFrom + ")", true
	default:
		return st.StageModelFor(tracker.StagePlan), "plan stage", true
	}
}
