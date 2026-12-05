package tracker

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The model per stage: routing: stages: runs the plan (the statuses before
// build_from) on plan_model and the build (build_from on) on build_model,
// and makes build_from a fresh status, so the cheaper model meets the work
// in a new session briefed with paths. internal/routing.ModelFor picks the
// model; docs/agent-dispatch.md, "The model per stage".
const (
	StagePlan  = "plan"
	StageBuild = "build"
)

// DefaultStageTypes are the types the stages cover when types: is unset:
// the ones that build code from a design.
var DefaultStageTypes = []string{"feature", "bugfix", "tweak"}

// BuildPlanSection is the heading under ## Design the plan gate reads.
const BuildPlanSection = "Build plan"

// StageModels is a workflow file's routing: stages: block.
type StageModels struct {
	// PlanModel is the plan's model: a name, or "" / ModelDefault for the
	// project's own.
	PlanModel string `yaml:"plan_model,omitempty" desc:"Model for the statuses before build_from: a name, or unset / default for the project's own"`
	// BuildModel is the build's model; "" turns the stages off.
	BuildModel string `yaml:"build_model,omitempty" desc:"Model from build_from on; unset turns the stages off"`
	// BuildFrom is the first build status; "" turns the stages off.
	BuildFrom string `yaml:"build_from,omitempty" desc:"First build status, entered as a fresh session; unset turns the stages off"`
	// Types are the types of work covered; empty means DefaultStageTypes.
	Types []string `yaml:"types,omitempty" desc:"Types of work the stages cover (default feature, bugfix, tweak)"`
	// Agent is the CLI the model names are for; "" is the routing default.
	Agent string `yaml:"agent,omitempty" desc:"Agent CLI the model names are for; unset is the routing default"`
}

// On reports whether both build_model and build_from are set.
func (s *StageModels) On() bool {
	return s != nil && strings.TrimSpace(s.BuildModel) != "" && strings.TrimSpace(s.BuildFrom) != ""
}

// TypeList is types:, or DefaultStageTypes.
func (s *StageModels) TypeList() []string {
	if s == nil || len(s.Types) == 0 {
		return DefaultStageTypes
	}
	return s.Types
}

// Covers reports whether issues of type typ walk the stages. A workflow
// with no types (typ "" in a file without types:) is covered as a whole.
func (s *StageModels) Covers(typ string, hasTypes bool) bool {
	if !s.On() {
		return false
	}
	if !hasTypes {
		return true
	}
	return slices.ContainsFunc(s.TypeList(), func(t string) bool { return strings.EqualFold(strings.TrimSpace(t), strings.TrimSpace(typ)) })
}

// AgentFor is the CLI the stage models are for under cfg.
func (s *StageModels) AgentFor(cfg *RoutingConfig) string {
	if s != nil && strings.TrimSpace(s.Agent) != "" {
		return strings.TrimSpace(s.Agent)
	}
	return cfg.DefaultAgentName()
}

// StageModelsOn is the workflow's stages block when it is on, else nil.
func (w *WorkflowConfig) StageModelsOn() *StageModels {
	if w == nil || w.Routing == nil || !w.Routing.Stages.On() {
		return nil
	}
	return w.Routing.Stages
}

// coversActive reports whether the stages cover the type this workflow is
// scoped to (ForType's ActiveType); a file without types is covered whole,
// an unscoped file with types is not (no issue's flow).
func (w *WorkflowConfig) coversActive() bool {
	st := w.StageModelsOn()
	if st == nil {
		return false
	}
	if !w.HasTypes() {
		return true
	}
	return w.ActiveType != "" && st.Covers(w.ActiveType, true)
}

// buildIndex is build_from's place in the flow, -1 when absent.
func (w *WorkflowConfig) buildIndex() int {
	st := w.StageModelsOn()
	if st == nil {
		return -1
	}
	for i, s := range w.Statuses {
		if statusFold(s.Name) == statusFold(st.BuildFrom) {
			return i
		}
	}
	return -1
}

// StageAt is the stage of status in a workflow scoped to one issue
// (ForIssue): "" when the stages are off or don't cover its type, or when
// its flow lacks build_from; StageBuild for build_from, every status after
// it and a queue status whose start moves into the build; StagePlan
// otherwise.
func (w *WorkflowConfig) StageAt(status string) string {
	if !w.coversActive() {
		return ""
	}
	return w.stageOf(status)
}

// StageShown is StageAt without the type: what process workflow marks on
// a file's statuses (each covered type walks them so).
func (w *WorkflowConfig) StageShown(status string) string {
	if w.StageModelsOn() == nil {
		return ""
	}
	return w.stageOf(status)
}

func (w *WorkflowConfig) stageOf(status string) string {
	b := w.buildIndex()
	if b < 0 {
		return ""
	}
	i := w.GetStatusIndex(status)
	if i < 0 {
		for j, s := range w.Statuses {
			if statusFold(s.Name) == statusFold(status) {
				i = j
			}
		}
	}
	if i < 0 {
		return ""
	}
	if i >= b {
		return StageBuild
	}
	if w.IsHandoffStatus(status) {
		if to := w.StartTarget(status); to != "" && w.GetStatusIndex(to) >= b {
			return StageBuild
		}
	}
	return StagePlan
}

// IsBuildHandover reports whether status is build_from for an issue the
// stages cover: entered, it starts a fresh session (SessionFor).
func (w *WorkflowConfig) IsBuildHandover(status string) bool {
	b := w.buildIndex()
	return b >= 0 && w.coversActive() && statusFold(w.Statuses[b].Name) == statusFold(status)
}

// BuildHandoverOnly reports whether status is fresh only because it is the
// stages' build_from (not session: fresh of its own).
func (w *WorkflowConfig) BuildHandoverOnly(status string) bool {
	if !w.IsBuildHandover(status) {
		return false
	}
	s := w.GetStatus(status)
	return s == nil || strings.TrimSpace(s.Session) != SessionFresh
}

// OnBuildModel reports whether issue's worker's newest launch ran on the
// build model (the stats sidecar's dispatch model): its session already is
// the build's, so entering build_from needs no new one.
func (w *WorkflowConfig) OnBuildModel(issue *Issue) bool {
	st := w.StageModelsOn()
	if st == nil || issue == nil {
		return false
	}
	store, err := StatsOf(issue.FilePath)
	if err != nil {
		return false
	}
	session := AgentSessionName(issue.Slug)
	for i := len(store.Dispatches) - 1; i >= 0; i-- {
		if d := store.Dispatches[i]; d.Session == session {
			return strings.TrimSpace(d.Model) == st.StageModelFor(StageBuild)
		}
	}
	return false
}

// StageModelFor is the model the stage names for stage, "" for the
// project's own.
func (s *StageModels) StageModelFor(stage string) string {
	if s == nil {
		return ""
	}
	m := strings.TrimSpace(s.PlanModel)
	if stage == StageBuild {
		m = strings.TrimSpace(s.BuildModel)
	}
	if strings.EqualFold(m, ModelDefault) {
		return ""
	}
	return m
}

// questionPrefix starts a worker's question: comment; the red-round cap
// question (redrounds.QuestionPrefix) starts with it too.
const questionPrefix = "question:"

// BuildEscalation is why the next start of a build stage goes back to the
// plan model: the newest question: comment posted after the newest
// dispatch: line ("" when none). The dispatch that answers it writes its
// own dispatch: line, so the start after it is back on the build model.
func BuildEscalation(comments []Comment) string {
	for i := len(comments) - 1; i >= 0; i-- {
		text := strings.TrimSpace(comments[i].Text)
		if _, _, ok := parseDispatchComment(text); ok {
			return ""
		}
		if strings.HasPrefix(strings.ToLower(text), questionPrefix) {
			if strings.HasPrefix(text, "question: red rounds: ") {
				return "red-round cap question since the last dispatch"
			}
			return "question: since the last dispatch"
		}
	}
	return ""
}

var (
	buildPlanFiles = regexp.MustCompile("(?i)^\\s*(?:[-*]\\s*)?files:.*`[^`]*[./][^`]*`")
	buildPlanTest  = regexp.MustCompile("`[^`]+`|(?i)\\b(manual|after install)\\b")
)

// BuildPlanMissing is what the plan gate refuses on: leaving a design
// status of wf (scoped to issue, ForIssue) for a later status, with the
// stages on for its type, needs a ### Build plan under ## Design with a
// Files: line naming a path in backticks and a line for every acceptance
// criterion naming its test in backticks (or manual: / after install:).
// "" when nothing is missing or the gate doesn't apply.
func (w *WorkflowConfig) BuildPlanMissing(issue *Issue, from, to string) string {
	if issue == nil || !w.BuildPlanGate(from, to) {
		return ""
	}
	design, _ := SectionText(issue.BodyRaw, "Design")
	plan, ok := SectionText(design, "### "+BuildPlanSection)
	if !ok {
		return fmt.Sprintf("the build runs on %s and gets a plan, not an idea: add ### %s under ## Design (%s)", w.StageModelsOn().BuildModel, BuildPlanSection, BuildPlanFormat)
	}
	var problems []string
	lines := strings.Split(plan, "\n")
	if !slices.ContainsFunc(lines, buildPlanFiles.MatchString) {
		problems = append(problems, "no Files: line naming a path in backticks")
	}
	var missing []string
	for _, c := range Criteria(issue.BodyRaw) {
		if c.ID == "" {
			continue
		}
		idRe := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(c.ID) + `\b`)
		if !slices.ContainsFunc(lines, func(l string) bool {
			if loc := idRe.FindStringIndex(l); loc != nil {
				return buildPlanTest.MatchString(l[loc[1]:])
			}
			return false
		}) {
			missing = append(missing, c.ID)
		}
	}
	if len(missing) > 0 {
		problems = append(problems, "no test named for "+strings.Join(missing, ", "))
	}
	if len(problems) == 0 {
		return ""
	}
	return fmt.Sprintf("### %s under ## Design: %s (%s)", BuildPlanSection, strings.Join(problems, "; "), BuildPlanFormat)
}

// BuildPlanGate reports whether moving from → to leaves a design status
// of a covered issue's flow for a later one: the plan gate's transitions.
func (w *WorkflowConfig) BuildPlanGate(from, to string) bool {
	if !w.coversActive() || w.RoleOf(from) != StatusRoleDesign {
		return false
	}
	fi, ti := w.GetStatusIndex(from), w.GetStatusIndex(to)
	return fi >= 0 && ti > fi && w.RoleOf(to) != StatusRoleDesign && w.StageAt(to) != ""
}

// BuildPlanRequirement is the plan gate's line in a transition's Requires.
func (w *WorkflowConfig) BuildPlanRequirement() string {
	return fmt.Sprintf("Validate ## Design has ### %s: a Files: line and a test per acceptance criterion (routing: stages: the build runs on %s)", BuildPlanSection, w.StageModelsOn().BuildModel)
}

// BuildPlanFormat is the plan's shape, as the refusal prints it.
const BuildPlanFormat = "a line Files: `path`, `path`; then one per criterion: - AC1 → `TestName` (file), or - AC6 → manual: <why> / after install: <check>"

// StagesProblems is the routing lint's part on routing: stages:: half-set, a build_from
// the flow lacks or that is a design status, a type the file doesn't define.
func (w *WorkflowConfig) StagesProblems() []string {
	if w == nil || w.Routing == nil || w.Routing.Stages == nil {
		return nil
	}
	st := w.Routing.Stages
	var out []string
	bm, bf := strings.TrimSpace(st.BuildModel), strings.TrimSpace(st.BuildFrom)
	if (bm == "") != (bf == "") {
		return append(out, "routing stages: names only one of build_model and build_from, so the stages are off: set both, or remove stages:")
	}
	if !st.On() {
		return out
	}
	s := w.GetStatus(bf)
	if s == nil {
		for i := range w.Statuses {
			if statusFold(w.Statuses[i].Name) == statusFold(bf) {
				s = &w.Statuses[i]
			}
		}
	}
	switch {
	case s == nil:
		out = append(out, fmt.Sprintf("routing stages: build_from %q is no status of this file, so no issue enters the build", bf))
	case w.RoleOf(s.Name) == StatusRoleDesign:
		out = append(out, fmt.Sprintf("routing stages: build_from %q is the design status: the plan would run on the build model (name the first status after the queue, e.g. in progress)", bf))
	}
	if w.HasTypes() {
		for _, t := range st.Types {
			if _, ok := w.Types[strings.TrimSpace(t)]; !ok {
				out = append(out, fmt.Sprintf("routing stages: types: %q is no type of this file (%s)", t, strings.Join(w.TypeNames(), ", ")))
			}
		}
		if s != nil {
			for _, t := range st.TypeList() {
				if _, ok := w.Types[t]; ok && w.ForType(t).buildIndex() < 0 {
					out = append(out, fmt.Sprintf("routing stages: type %s's flow has no %q: its issues stay on one model", t, bf))
				}
			}
		}
	}
	return out
}
