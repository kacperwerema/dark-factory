package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

const stagesWorkflowYAML = `statuses:
  - name: "idea"
  - name: "in design"
  - name: "backlog"
  - name: "in progress"
  - name: "testing"
  - name: "done"
routing:
  stages:
    plan_model: claude-opus-5-5
    build_model: claude-sonnet-5-5
    build_from: in progress
`

const stagesPlan = "### Build plan\nFiles: `internal/x.go`\n- AC1 → `TestX` (internal/x_test.go)\n"

// stagesProject is makeAutostartProject on a workflow with routing:
// stages:, high at status with one criterion and design (the Design
// section's extra text), dispatched on its words and its worker live.
func stagesProject(t *testing.T, status, design string) *tracker.Project {
	t.Helper()
	proj := makeAutostartProject(t)
	mustWrite(t, proj.WorkflowFile, stagesWorkflowYAML)
	path := filepath.Join(proj.IssueDir, "high.md")
	mustWrite(t, path, "---\ntitle: \"High\"\nstatus: \""+status+"\"\npriority: \"high\"\n---\n\nBody of High.\n\n## Acceptance Criteria\n- [ ] AC1 It works (test)\n\n## Design\n- [x] Approach documented\n"+design+"\n")
	if err := tracker.AddCommentBy(path, 0, tracker.DispatchComment("start high", "CEO chat", "2026-11-28"), "cli", "lead-proj"); err != nil {
		t.Fatal(err)
	}
	stubPanes(t, map[string]string{"agent-high": "⏺ Done.\n"})
	live := map[string]bool{"agent-high": true}
	origHas, origClose := agentrun.HasSession, agentrun.CloseSession
	agentrun.HasSession = func(target string) bool {
		return live[strings.TrimSuffix(strings.TrimPrefix(target, "="), ":")]
	}
	agentrun.CloseSession = func(_ *tracker.Project, name string) error {
		live[name] = false
		return nil
	}
	t.Cleanup(func() { agentrun.HasSession, agentrun.CloseSession = origHas, origClose })
	return proj
}

// Leaving the design for the build is refused until the plan names its
// files and a test per criterion; then it moves.
func TestStages_TransitionRefusesWithoutBuildPlan(t *testing.T) {
	proj := stagesProject(t, "in design", "")
	ctx, stdout, _ := newTestContext(proj, false)
	err := runTransition(ctx, []string{"high", "--to", "backlog"})
	if err == nil || !strings.Contains(err.Error(), "add ### Build plan under ## Design") || !strings.Contains(err.Error(), "claude-sonnet-5-5") {
		t.Fatalf("no plan: %v\n%s", err, stdout)
	}
	mustWrite(t, filepath.Join(proj.IssueDir, "high.md"), strings.Replace(highComments(t, proj), "- [x] Approach documented\n", "- [x] Approach documented\n### Build plan\n- AC1 → `TestX`\n", 1))
	err = runTransition(ctx, []string{"high", "--to", "backlog"})
	if err == nil || !strings.Contains(err.Error(), "no Files: line") {
		t.Fatalf("no files: %v", err)
	}
	mustWrite(t, filepath.Join(proj.IssueDir, "high.md"), strings.Replace(highComments(t, proj), "### Build plan\n", "### Build plan\nFiles: `internal/x.go`\n", 1))
	ctx, stdout, _ = newTestContext(proj, false)
	if err := runTransition(ctx, []string{"high", "--to", "backlog"}); err != nil {
		t.Fatalf("with the plan: %v\n%s", err, stdout)
	}
}

// Entering build_from with the worker live marks a fresh session; the
// lead's dispatch --fresh starts it on build_model, the launch line naming
// the model and the stage.
func TestStages_DispatchFreshBuildStageModel(t *testing.T) {
	proj := stagesProject(t, "in design", stagesPlan)
	spec := captureStart(t, "dispatched")
	// The design shortcut straight into the build: gate, then the mark.
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runTransition(ctx, []string{"high", "--to", "backlog"}); err != nil {
		t.Fatal(err)
	}
	ctx, stdout, _ = newTestContext(proj, false)
	if err := runTransition(ctx, []string{"high", "--to", "in progress"}); err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	assertContains(t, stdout.String(), "in progress starts a fresh session")
	assertContains(t, highComments(t, proj), "stage: fresh session at in progress")

	ctx, _, _ = newTestContext(proj, false)
	if err := runDispatch(ctx, []string{"high", "--fresh"}); err != nil {
		t.Fatal(err)
	}
	if spec.Route == nil || spec.Route.Model != "claude-sonnet-5-5" || spec.Route.Stage != tracker.StageBuild {
		t.Fatalf("fresh dispatch route %+v", spec.Route)
	}
	if line := agentrun.RouteStep(*spec.Route).Name; line != "Agent: claude · claude-sonnet-5-5 (default → claude; build stage (from in progress))" {
		t.Fatalf("launch line %q", line)
	}
}

// A worker a dispatch at the queue started on the build model runs start
// itself: it is the build's session already, so no stage: mark stops it.
func TestStages_StartFromTheQueueOnTheBuildModelMarksNothing(t *testing.T) {
	for _, model := range []string{"claude-sonnet-5-5", "claude-opus-5-5"} {
		proj := stagesProject(t, "backlog", stagesPlan)
		path := filepath.Join(proj.IssueDir, "high.md")
		if err := tracker.RecordDispatch(path, tracker.Dispatch{At: time.Now(), Session: "agent-high", Agent: "claude", Model: model, Stage: tracker.StageBuild}); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGENT_NAME", "agent-high")
		ctx, stdout, _ := newTestContext(proj, false)
		if err := runStart(ctx, []string{"high"}); err != nil {
			t.Fatalf("%v\n%s", err, stdout)
		}
		marked := strings.Contains(highComments(t, proj), "stage: fresh session at in progress")
		if want := model != "claude-sonnet-5-5"; marked != want {
			t.Errorf("start on %s: marked %v, want %v\n%s", model, marked, want, stdout)
		}
	}
}

// A question: in the build (the red-round cap question too) sends the next
// dispatch to plan_model; its dispatch: line answers it, so the one after
// is back on build_model.
func TestStages_RedRoundCapQuestionEscalates(t *testing.T) {
	for _, q := range []string{"question: red rounds: gate:x is red 4 of 4", "question: which parser?"} {
		proj := stagesProject(t, "testing", stagesPlan)
		spec := captureStart(t, "dispatched")
		if err := tracker.AddCommentBy(filepath.Join(proj.IssueDir, "high.md"), 0, q, "cli", "agent-high"); err != nil {
			t.Fatal(err)
		}
		ctx, _, _ := newTestContext(proj, false)
		if err := runDispatch(ctx, []string{"high", "--quote", "go on"}); err != nil {
			t.Fatal(err)
		}
		if spec.Route == nil || spec.Route.Model != "claude-opus-5-5" || !strings.HasPrefix(spec.Route.ModelWhy, "plan model: ") {
			t.Fatalf("%s: route %+v", q, spec.Route)
		}
		if err := tracker.AddCommentBy(filepath.Join(proj.IssueDir, "high.md"), 0, tracker.DispatchComment("go on", "CEO chat", "2026-11-28"), "cli", "lead-proj"); err != nil {
			t.Fatal(err)
		}
		if err := runDispatch(ctx, []string{"high", "--quote", "again"}); err != nil {
			t.Fatal(err)
		}
		if spec.Route.Model != "claude-sonnet-5-5" {
			t.Fatalf("%s: after the answer %+v", q, spec.Route)
		}
	}
}

func TestStages_ProcessWorkflowMarksTheStages(t *testing.T) {
	proj := stagesProject(t, "in design", "")
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runProcess(ctx, []string{"workflow"}); err != nil {
		t.Fatal(err)
	}
	out := stdout.String()
	assertContains(t, out, "[plan: claude-opus-5-5]")
	assertContains(t, out, "[build: claude-sonnet-5-5]")
	assertContains(t, out, "routing stages: feature, bugfix, tweak issues plan on claude-opus-5-5 and build from in progress on claude-sonnet-5-5")
	if _, err := os.Stat(proj.WorkflowFile); err != nil {
		t.Fatal(err)
	}
}
