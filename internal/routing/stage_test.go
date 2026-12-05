package routing

import (
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func stagesCfg() *tracker.RoutingConfig {
	return &tracker.RoutingConfig{Stages: &tracker.StageModels{PlanModel: "claude-opus-5-5", BuildModel: "claude-sonnet-5-5", BuildFrom: "in progress"}}
}

// The plan runs on plan_model and the build on build_model, the why naming
// the stage; codex, leads and uncovered subjects get nothing from them, and
// a rule's own model: wins.
func TestModelForStages(t *testing.T) {
	cfg := stagesCfg()
	cases := []struct {
		name         string
		s            Subject
		agent        string
		want, wantWh string
	}{
		{"plan stage", Subject{Type: "feature", Stage: tracker.StagePlan, BuildFrom: "in progress"}, "claude", "claude-opus-5-5", "plan stage"},
		{"build stage", Subject{Type: "feature", Stage: tracker.StageBuild, BuildFrom: "in progress"}, "claude", "claude-sonnet-5-5", "build stage (from in progress)"},
		{"codex gets no Claude model", Subject{Type: "feature", Stage: tracker.StageBuild}, "codex", "", ""},
		{"a lead", Subject{Lead: true, Stage: tracker.StageBuild}, "claude", "", ""},
		{"uncovered docs keep their default", Subject{Type: "docs"}, "claude", "claude-sonnet-5-5", "default for docs"},
	}
	for _, c := range cases {
		m, why := ModelFor(cfg, c.s, c.agent)
		if m != c.want || why != c.wantWh {
			t.Errorf("%s: %q (%q), want %q (%q)", c.name, m, why, c.want, c.wantWh)
		}
	}
	cfg.Rules = []tracker.RoutingRule{{Type: "feature", Agent: "claude", Model: "claude-haiku-5-5"}}
	if m, _ := ModelFor(cfg, Subject{Type: "feature", Stage: tracker.StageBuild}, "claude"); m != "claude-haiku-5-5" {
		t.Errorf("a rule's model lost to the stages: %q", m)
	}
	// plan_model: default is the project's own.
	cfg = stagesCfg()
	cfg.Stages.PlanModel = "default"
	if m, why := ModelFor(cfg, Subject{Type: "feature", Stage: tracker.StagePlan}, "claude"); m != "" || why != "plan stage" {
		t.Errorf("plan_model default: %q (%q)", m, why)
	}
	c := Pick(stagesCfg(), Subject{Type: "feature", Stage: tracker.StageBuild, BuildFrom: "in progress"}, "", &State{}, now)
	if c.Model != "claude-sonnet-5-5" || c.Stage != tracker.StageBuild {
		t.Errorf("Pick: %+v", c)
	}
}

// A question in the build sends the next start back to the plan model.
func TestModelForEscalatesAfterQuestion(t *testing.T) {
	s := Subject{Type: "feature", Stage: tracker.StageBuild, BuildFrom: "in progress", Escalated: "question: since the last dispatch"}
	m, why := ModelFor(stagesCfg(), s, "claude")
	if m != "claude-opus-5-5" || why != "plan model: question: since the last dispatch" {
		t.Fatalf("%q (%q)", m, why)
	}
	c := Pick(stagesCfg(), s, "", &State{}, now)
	if c.Stage != tracker.StageBuild {
		t.Fatalf("the escalated start is still the build's: %+v", c)
	}
}
