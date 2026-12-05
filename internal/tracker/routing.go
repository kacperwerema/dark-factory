package tracker

import (
	"slices"
	"strings"
)

// DefaultAgent is the agent CLI a start uses when nothing names one: no
// routing: block, no rule and no --agent.
const DefaultAgent = "claude"

// DefaultStopAt is an agent's stop point when stop_at: doesn't name it: the
// percent of its weekly limit at which new starts stop using it.
const DefaultStopAt = 98

// RoutingConfig is a workflow file's routing: block: which of the owner's
// installed agent CLIs starts each worker, lead or job run, and which to
// try when that one's subscription is resting (internal/routing.Pick).
// No block means DefaultAgent with no fallback.
type RoutingConfig struct {
	// Default is the agent when no rule matches; "" means DefaultAgent.
	Default string `yaml:"default,omitempty" desc:"Agent CLI when no rule matches (default claude)"`
	// Fallback is the order to try when the picked agent is resting.
	Fallback []string `yaml:"fallback,omitempty" desc:"Agents to try, in order, when the picked one's subscription is resting"`
	// StopAt is the percent of each agent's weekly limit at which it rests.
	StopAt map[string]int `yaml:"stop_at,omitempty" desc:"Percent of an agent's weekly limit at which it rests like one at its limit, per agent (default 98, 100 is off); read from Product's workflow.yaml"`
	// Rules are tried in order; the first that matches picks the agent.
	Rules []RoutingRule `yaml:"rules,omitempty" desc:"First match wins: type, label, status, department, lead → agent, and model (a --model name, or default for the project's own; docs and report start on claude-sonnet-5-5 unless a rule says model: default)"`
	// Stages split a worker's walk into a plan on one model and a build on
	// another (stage_models.go); nil or half-set is off.
	Stages *StageModels `yaml:"stages,omitempty" desc:"Model per stage: plan_model (default: the project's own) for the statuses before build_from, build_model from build_from on, entered as a fresh session; types (default feature, bugfix, tweak) and agent (default the routing default) limit it; off unless build_model and build_from are set (see docs/agent-dispatch.md, The model per stage)"`
	// Codex is how a Codex start may run; nil leaves Codex's own defaults.
	Codex *CodexSandbox `yaml:"codex,omitempty" desc:"Codex's sandbox for a start: writable (issues, git) and approval (ask, auto-review, never); unset keeps Codex's own defaults (see docs/agent-dispatch.md, Codex's sandbox)"`
}

// The values of routing: codex:. Anything else adds nothing at launch and
// lint names it (internal/lint/routing.go).
const (
	CodexWritableIssues = "issues"
	CodexWritableGit    = "git"

	CodexApprovalAsk        = "ask"
	CodexApprovalAutoReview = "auto-review"
	CodexApprovalNever      = "never"
)

var (
	// CodexWritableValues are the folders writable: may name.
	CodexWritableValues = []string{CodexWritableIssues, CodexWritableGit}
	// CodexApprovalValues are the policies approval: may name.
	CodexApprovalValues = []string{CodexApprovalAsk, CodexApprovalAutoReview, CodexApprovalNever}
)

// CodexSandbox is a workflow file's routing: codex: block. It names folders
// and policies by word, never a path or a flag, so a workflow file can't
// reach Codex's bypass flag or open the network. The owner picks the values.
type CodexSandbox struct {
	Writable []string `yaml:"writable,omitempty" desc:"Extra folders a Codex start may write: issues (the project's issue dir), git (the git common dir and the worktree's own git dir)"`
	Approval string   `yaml:"approval,omitempty" desc:"Who answers Codex's approval requests: ask (a person, the default), auto-review (a reviewer agent), never (the action fails back to the agent)"`
}

// RoutingRule picks Agent for a start whose subject matches every key the
// rule names. A rule naming no key matches everything.
type RoutingRule struct {
	Type   string `yaml:"type,omitempty" desc:"Matches an issue of this type; unset matches any type"`
	Label  string `yaml:"label,omitempty" desc:"Matches an issue carrying this label; unset matches any labels"`
	Status string `yaml:"status,omitempty" desc:"Matches an issue at this status; unset matches any status"`
	// Department is a box key (DepartmentKey) or a department name.
	Department string `yaml:"department,omitempty" desc:"Matches work in this department, by box key or name; unset matches any department"`
	// Lead matches leads (true) or everything but leads (false).
	Lead  *bool  `yaml:"lead,omitempty" desc:"true matches leads only, false everything but leads; unset matches both"`
	Agent string `yaml:"agent" desc:"Agent CLI a start this rule matches runs (claude, codex)"`
	// Model is the model a start this rule matches runs on, passed as
	// --model to Agent: a name, or ModelDefault for the project's own model
	// (agent_models, else the CLI's). "" leaves the built-in default
	// (routing.DefaultModels) in force.
	Model string `yaml:"model,omitempty" desc:"Model a start this rule matches runs on, passed as --model: a name, or default for the project's own; unset keeps the built-in default"`
}

// ModelDefault on a rule's model: hands the start back to the project's own
// model, switching the built-in default off for what the rule matches.
const ModelDefault = "default"

// CatchAll reports whether the rule names no match key.
func (r RoutingRule) CatchAll() bool {
	return r.Type == "" && r.Label == "" && r.Status == "" && r.Department == "" && r.Lead == nil
}

// Describe is the rule's match in words: "type docs, label design".
func (r RoutingRule) Describe() string {
	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+" "+v)
		}
	}
	add("type", r.Type)
	add("label", r.Label)
	add("status", r.Status)
	add("department", r.Department)
	if r.Lead != nil {
		if *r.Lead {
			parts = append(parts, "leads")
		} else {
			parts = append(parts, "not leads")
		}
	}
	if len(parts) == 0 {
		return "every start"
	}
	return strings.Join(parts, ", ")
}

// DefaultAgentName is the block's default, or DefaultAgent.
func (c *RoutingConfig) DefaultAgentName() string {
	if c == nil || strings.TrimSpace(c.Default) == "" {
		return DefaultAgent
	}
	return strings.TrimSpace(c.Default)
}

// StopPoint is agent's stop_at:, or DefaultStopAt. A nil block has the default.
func (c *RoutingConfig) StopPoint(agent string) int {
	if c != nil {
		if p, ok := c.StopAt[agent]; ok {
			return p
		}
	}
	return DefaultStopAt
}

func cloneRouting(in *RoutingConfig) *RoutingConfig {
	if in == nil {
		return nil
	}
	out := *in
	if in.StopAt != nil {
		out.StopAt = make(map[string]int, len(in.StopAt))
		for a, p := range in.StopAt {
			out.StopAt[a] = p
		}
	}
	out.Fallback = append([]string(nil), in.Fallback...)
	out.Rules = make([]RoutingRule, len(in.Rules))
	for i, r := range in.Rules {
		if r.Lead != nil {
			v := *r.Lead
			r.Lead = &v
		}
		out.Rules[i] = r
	}
	if in.Stages != nil {
		st := *in.Stages
		st.Types = slices.Clone(in.Stages.Types)
		out.Stages = &st
	}
	if in.Codex != nil {
		c := *in.Codex
		c.Writable = slices.Clone(in.Codex.Writable)
		out.Codex = &c
	}
	return &out
}
