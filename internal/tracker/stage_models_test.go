package tracker

import (
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const stagesWorkflow = `statuses:
  - name: "idea"
  - name: "in design"
  - name: "backlog"
  - name: "in progress"
  - name: "testing"
  - name: "done"
default_type: feature
types:
  feature: {}
  docs: {}
routing:
  stages:
    build_model: claude-sonnet-5-5
    build_from: in progress
`

func stagesWF(t *testing.T, raw string) *WorkflowConfig {
	t.Helper()
	var wf WorkflowConfig
	if err := yaml.Unmarshal([]byte(raw), &wf); err != nil {
		t.Fatal(err)
	}
	return &wf
}

// The stages split a covered type's flow at build_from: the queue whose
// start moves into the build is a build start, and build_from is fresh.
func TestStageAtSplitsTheFlow(t *testing.T) {
	wf := stagesWF(t, stagesWorkflow)
	feat := wf.ForType("feature")
	for status, want := range map[string]string{"idea": StagePlan, "in design": StagePlan, "backlog": StageBuild, "in progress": StageBuild, "testing": StageBuild, "done": StageBuild} {
		if got := feat.StageAt(status); got != want {
			t.Errorf("feature at %s: %q, want %q", status, got, want)
		}
	}
	if !feat.IsFreshStatus("in progress") || feat.IsFreshStatus("testing") || !feat.BuildHandoverOnly("in progress") {
		t.Errorf("feature: in progress fresh %v, testing fresh %v", feat.IsFreshStatus("in progress"), feat.IsFreshStatus("testing"))
	}
	// docs is not covered: one model, no hand-over.
	docs := wf.ForType("docs")
	if docs.StageAt("in progress") != "" || docs.IsFreshStatus("in progress") {
		t.Errorf("docs is covered: stage %q", docs.StageAt("in progress"))
	}
	// The unscoped file covers no issue, but process workflow shows it.
	if wf.StageAt("in progress") != "" || wf.StageShown("in progress") != StageBuild {
		t.Errorf("unscoped: StageAt %q StageShown %q", wf.StageAt("in progress"), wf.StageShown("in progress"))
	}
	// Half-set is off.
	off := stagesWF(t, strings.Replace(stagesWorkflow, "    build_model: claude-sonnet-5-5\n", "", 1)).ForType("feature")
	if off.StageAt("in progress") != "" || off.IsFreshStatus("in progress") {
		t.Error("stages without build_model are on")
	}
}

func TestStageModelFor(t *testing.T) {
	st := &StageModels{PlanModel: "default", BuildModel: "claude-sonnet-5-5", BuildFrom: "in progress"}
	if st.StageModelFor(StagePlan) != "" || st.StageModelFor(StageBuild) != "claude-sonnet-5-5" {
		t.Fatalf("plan %q build %q", st.StageModelFor(StagePlan), st.StageModelFor(StageBuild))
	}
	st.PlanModel = "claude-opus-5-5"
	if st.StageModelFor(StagePlan) != "claude-opus-5-5" {
		t.Fatal(st.StageModelFor(StagePlan))
	}
	if got := st.TypeList(); strings.Join(got, ",") != "feature,bugfix,tweak" {
		t.Fatalf("default types %v", got)
	}
}

func planIssue(design string) *Issue {
	body := "## Acceptance Criteria\n- [ ] AC one (test)\n- [ ] AC two (test)\n\n## Design\n- [x] Approach documented\n" + design + "\n"
	return &Issue{Slug: "x", Status: "in design", BodyRaw: body}
}

// Leaving the design for the build needs a Files: line and a test per
// criterion; a plan stage move (idea → in design) and an uncovered type
// don't.
func TestBuildPlanMissing(t *testing.T) {
	feat := stagesWF(t, stagesWorkflow).ForType("feature")
	cases := []struct {
		name, design, want string
	}{
		{"no plan", "", "add ### Build plan under ## Design"},
		{"no files", "### Build plan\n- AC1 → `TestOne`\n- AC2 → `TestTwo`", "no Files: line"},
		{"a criterion without a test", "### Build plan\nFiles: `a/b.go`\n- AC1 → `TestOne`\n- AC2 → later", "no test named for AC2"},
		{"complete", "### Build plan\nFiles: `a/b.go`, `c.go`\n- AC1 → `TestOne` (a/b_test.go)\n- AC2 → manual: a look at the page", ""},
		{"after install", "### Build plan\nFiles: `a/b.go`\n- AC1 → `TestOne`\n- AC2 → after install: issue-cli stats --by-model", ""},
	}
	for _, c := range cases {
		got := feat.BuildPlanMissing(planIssue(c.design), "in design", "backlog")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := feat.BuildPlanMissing(planIssue(""), "in design", "in progress"); got == "" {
		t.Error("the design shortcut into the build skipped the gate")
	}
	if got := feat.BuildPlanMissing(&Issue{Status: "idea"}, "idea", "in design"); got != "" {
		t.Errorf("idea → in design: %q", got)
	}
	if got := stagesWF(t, stagesWorkflow).ForType("docs").BuildPlanMissing(planIssue(""), "in design", "backlog"); got != "" {
		t.Errorf("docs: %q", got)
	}
}

func TestBuildEscalation(t *testing.T) {
	dispatch := Comment{Text: DispatchComment("go", "lead chat", "2026-11-28")}
	q := Comment{Text: "question: which file holds the parser?"}
	cap := Comment{Text: "question: red rounds: gate:x is red 4 of 4"}
	cases := []struct {
		name     string
		comments []Comment
		want     string
	}{
		{"none", []Comment{dispatch}, ""},
		{"a question since the dispatch", []Comment{dispatch, q}, "question: since the last dispatch"},
		{"the cap question", []Comment{dispatch, cap}, "red-round cap question since the last dispatch"},
		{"answered by the next dispatch", []Comment{dispatch, q, dispatch}, ""},
		{"progress is no question", []Comment{dispatch, {Text: "progress: halfway"}}, ""},
	}
	for _, c := range cases {
		if got := BuildEscalation(c.comments); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestStagesProblems(t *testing.T) {
	cases := map[string]string{
		"    build_model: claude-sonnet-5-5\n    build_from: in progress\n":                     "",
		"    build_model: claude-sonnet-5-5\n":                                                  "names only one of build_model and build_from",
		"    build_model: claude-sonnet-5-5\n    build_from: reviewing\n":                       `build_from "reviewing" is no status of this file`,
		"    build_model: claude-sonnet-5-5\n    build_from: in design\n":                       "is the design status",
		"    build_model: claude-sonnet-5-5\n    build_from: in progress\n    types: [chore]\n": `types: "chore" is no type of this file`,
	}
	for block, want := range cases {
		raw := strings.SplitAfter(stagesWorkflow, "  stages:\n")[0] + block
		got := strings.Join(stagesWF(t, raw).StagesProblems(), "\n")
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q", block, got, want)
		}
	}
}

// An issue the stages ran splits by stage model: each red round counts for
// the model that ran then, and a return to the plan model joins its part.
func TestStageParts(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }
	s := AgentSessionName("x")
	store := StatsStore{
		Dispatches: []Dispatch{
			{At: at(0), Session: s, Model: "claude-opus-5-5", Stage: StagePlan},
			{At: at(2), Session: s, Model: "claude-sonnet-5-5", Stage: StageBuild},
			{At: at(4), Session: s, Model: "claude-opus-5-5", Stage: StagePlan},
			{At: at(5), Session: s, Model: "claude-sonnet-5-5", Stage: StageBuild},
			{At: at(1), Session: "postmortem-x", Model: "other"},
		},
		Rounds: []RoundResult{
			{Check: "gate:a", Red: true, At: at(1), Head: "h1"},
			{Check: "gate:a", Red: true, At: at(3), Head: "h2"},
			{Check: "gate:a", Red: true, At: at(3), Head: "h2"}, // a retry: same round
			{Check: "ci:b", Red: true, At: at(6), Head: "h3"},
			{Check: "ci:b", Red: false, At: at(7), Head: "h4"},
		},
	}
	parts := StageParts(store, "x")
	if len(parts) != 2 {
		t.Fatalf("parts %+v", parts)
	}
	if p := parts[0]; p.Model != "claude-opus-5-5" || p.Stage != StagePlan || p.RedRounds != 1 || len(p.Spans) != 2 {
		t.Errorf("plan part %+v", p)
	}
	if p := parts[1]; p.Model != "claude-sonnet-5-5" || p.Stage != StageBuild || p.RedRounds != 2 || len(p.Spans) != 2 {
		t.Errorf("build part %+v", p)
	}
	if !parts[0].Spans[1].Contains(at(4)) || parts[0].Spans[1].Contains(at(5)) || !parts[1].Spans[1].Contains(at(9)) {
		t.Errorf("spans %+v %+v", parts[0].Spans, parts[1].Spans)
	}
	// Without a stage on any launch the issue keeps one model.
	store.Dispatches = []Dispatch{{At: at(0), Session: s, Model: "a"}, {At: at(1), Session: s, Model: "b"}}
	if got := StageParts(store, "x"); got != nil {
		t.Errorf("unstaged: %+v", got)
	}
}
