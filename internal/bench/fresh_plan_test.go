package bench

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// gatedFreshWorkflow has three session: fresh statuses: in progress (the
// harness restarts there), publish (behind an owner_only gate, never
// entered in a sandbox) and done (the last status).
const gatedFreshWorkflow = `statuses:
  - name: backlog
  - name: in progress
    session: fresh
  - name: publish
    session: fresh
  - name: done
    session: fresh
transitions:
  - from: in progress
    to: publish
    actions:
      - type: require_human_approval
        status: publish
        owner_only: true
`

func loadTestWorkflow(t *testing.T, body string) *tracker.WorkflowConfig {
	t.Helper()
	path := filepath.Join(t.TempDir(), "workflow.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	wf, err := tracker.LoadWorkflow(path)
	if err != nil {
		t.Fatal(err)
	}
	return wf
}

func TestFreshPlanNamesTheStatusesTheHarnessCannotRestart(t *testing.T) {
	plan := FreshPlan(loadTestWorkflow(t, gatedFreshWorkflow))
	var names []string
	for _, f := range plan {
		names = append(names, f.Status)
		if f.Why == "" {
			t.Errorf("%s: no why", f.Status)
		}
	}
	if !slices.Equal(names, []string{"in progress", "publish", "done"}) {
		t.Fatalf("plan = %+v", plan)
	}
	if !plan[0].Restarts {
		t.Errorf("in progress: %+v", plan[0])
	}
	if got := Unrestartable(plan); !slices.Equal(got, []string{"publish", "done"}) {
		t.Errorf("unrestartable = %v", got)
	}
}

func TestFreshPlanRestartsBehindAnOrdinaryGate(t *testing.T) {
	// The same edge without owner_only: YOLO passes it in the sandbox.
	wf := loadTestWorkflow(t, freshWorkflow+`transitions:
  - from: in progress
    to: testing
    actions:
      - type: require_human_approval
        status: testing
`)
	plan := FreshPlan(wf)
	if len(plan) != 1 || plan[0].Status != "testing" || !plan[0].Restarts {
		t.Errorf("plan = %+v", plan)
	}
	if FreshPlan(loadTestWorkflow(t, fixtureWorkflow)) != nil {
		t.Error("a workflow with no fresh status has a plan")
	}
}

// typedFreshWorkflow gates publish only in the release type's overlay;
// tweak's path never enters publish; feature walks the base as it is.
const typedFreshWorkflow = `statuses:
  - name: backlog
  - name: in progress
  - name: publish
    session: fresh
  - name: done
transitions:
  - from: in progress
    to: publish
    actions:
      - type: require_human_approval
        status: publish
types:
  feature:
    description: full path
  release:
    description: owner publishes
    transitions:
      - from: in progress
        to: publish
        replace: true
        actions:
          - type: require_human_approval
            status: publish
            owner_only: true
  tweak:
    description: no publish
    path: [backlog, in progress, done]
`

// AC1: the plan reads owner_only (and the path) from the type's overlay.
func TestFreshPlanReadsTheTypeOverlay(t *testing.T) {
	wf := loadTestWorkflow(t, typedFreshWorkflow)
	if plan := FreshPlanFor(wf, "feature"); len(plan) != 1 || !plan[0].Restarts {
		t.Errorf("feature: %+v", plan)
	}
	if plan := FreshPlanFor(wf, "release"); len(plan) != 1 || plan[0].Restarts {
		t.Errorf("release: publish is gated owner_only by the overlay: %+v", plan)
	}
	if plan := FreshPlanFor(wf, "tweak"); len(plan) != 0 {
		t.Errorf("tweak never enters publish: %+v", plan)
	}
	if got := PlanTypes(wf, []string{"tweak", "", "release", "tweak", "nope"}); !slices.Equal(got, []string{"", "release", "tweak"}) {
		t.Errorf("plan types = %v", got)
	}
}

// AC2: a workflow without types plans as before, whatever the task type.
func TestFreshPlanForWithoutTypesIsTheBasePlan(t *testing.T) {
	wf := loadTestWorkflow(t, gatedFreshWorkflow)
	if got, want := FreshPlanFor(wf, "bugfix"), FreshPlan(wf); !slices.Equal(got, want) {
		t.Errorf("FreshPlanFor = %+v, want %+v", got, want)
	}
	if got := PlanTypes(wf, []string{"bugfix", ""}); !slices.Equal(got, []string{""}) {
		t.Errorf("plan types = %v", got)
	}
}

// The run loop reads the issue's type overlay too, so a run and a dry run
// agree: a release issue at publish is not restarted.
func TestIssueRestartableReadsTheTypeOverlay(t *testing.T) {
	wf := loadTestWorkflow(t, typedFreshWorkflow)
	if !issueRestartable(wf, &tracker.Issue{Type: "feature", Status: "publish"}, "publish") {
		t.Error("feature: publish restarts")
	}
	if issueRestartable(wf, &tracker.Issue{Type: "release", Status: "publish"}, "publish") {
		t.Error("release: publish is gated owner_only by the overlay")
	}
	if issueRestartable(nil, &tracker.Issue{Type: "feature"}, "publish") {
		t.Error("no workflow restarts")
	}
}
