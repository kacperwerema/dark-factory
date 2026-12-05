package tracker

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
	"gopkg.in/yaml.v3"
)

type WorkflowStatus struct {
	Name        string `yaml:"name" desc:"Status identifier (e.g. \"in progress\")"`
	Description string `yaml:"description" desc:"Short one-line description shown in lists and board columns"`
	Prompt      string `yaml:"prompt,omitempty" desc:"Agent guidance injected when entering this status"`
	// PromptAppend adds lines after the prompt in force. In a types: or
	// systems: overlay it keeps the base or type prompt instead of
	// replacing it; Merge collects every layer's append, StatusPrompt joins.
	PromptAppend string   `yaml:"prompt_append,omitempty" desc:"Lines added after the status prompt in force; in a types:/systems: overlay it adds to the base or type prompt instead of replacing it"`
	Template     string   `yaml:"template" desc:"Legacy body template appended on entry (prefer transitions[].actions[] append_section)" deprecated:"use an append_section action on the transition into this status"`
	Validation   []string `yaml:"validation" desc:"Legacy shorthand for validation rules (prefer transitions[].actions[] validate)" deprecated:"use validate actions on the transition into this status"`
	SideEffects  []string `yaml:"side_effects" desc:"Legacy shorthand for side effects (prefer transitions[].actions[] set_fields)" deprecated:"use set_fields actions on the transition into this status"`
	// Optional marks the status as skippable on forward transitions. A transition
	// from A to C is valid if every status strictly between them is Optional.
	Optional bool `yaml:"optional,omitempty" desc:"Skippable on forward transitions; surfaced with a CTA in the viewer"`
	// Global marks the status as an escape hatch: transitions FROM it to any
	// other status are allowed, regardless of the linear lifecycle. Useful for
	// parked states (deferred, blocked, on-hold) that should return to the
	// lifecycle at any point without needing explicit edges for every target.
	Global bool `yaml:"global,omitempty" desc:"Transitions from this status to any status are allowed (no lifecycle constraint)"`
	// Role is what code needs to know about this status, so that its name
	// is free to change; see status_role.go.
	Role string `yaml:"role,omitempty" desc:"What this status means to the engine, so its name can change: design, queue, work, verify or owner-test; at most one status each; unset, the old names (in design, backlog, in progress, testing, human-testing) hold them"`
	// Session is how a worker meets this status: continue (unset) keeps
	// the session it has; fresh starts a new one on the stage briefing
	// (stage_session.go, stage_briefing.go).
	Session string `yaml:"session,omitempty" desc:"How the worker meets this status: continue (default) keeps its session; fresh ends it and the lead's dispatch --fresh starts a new one in the same worktree on a briefing of paths only, trimmed to the stage"`
	// BriefingBudget caps a fresh stage's briefing, in estimated tokens.
	BriefingBudget int `yaml:"briefing_budget,omitempty" desc:"For session: fresh, the stage briefing's cap in estimated tokens (default 3000); over it, parts fold to the command that prints them"`
}

type WorkflowAction struct {
	Type   string `yaml:"type" desc:"Action type (see 'Action types' below)"`
	Rule   string `yaml:"rule,omitempty" desc:"Rule spec for type=validate (see 'Validation rules' below)"`
	Status string `yaml:"status,omitempty" desc:"Status for type=require_human_approval"`
	// OwnerOnly marks an approval YOLO never passes: the step spends money
	// or publishes outside the machine (docs/Workflow/yolo.md).
	OwnerOnly bool   `yaml:"owner_only,omitempty" desc:"For type=require_human_approval: the owner's gate even in YOLO (spends money or publishes outside the machine)"`
	Title     string `yaml:"title,omitempty" desc:"Section title for type=append_section"`
	Body      string `yaml:"body,omitempty" desc:"Section body for type=append_section"`
	Prompt    string `yaml:"prompt,omitempty" desc:"Prompt text for type=inject_prompt"`
	Field     string `yaml:"field,omitempty" desc:"Field name for type=set_fields, frontmatter validators, and has_label"`
	Value     string `yaml:"value,omitempty" desc:"Field value for type=set_fields (empty string clears)"`

	// Structured-validator parameters. Used when Rule is one of the new
	// rule names (field_in, field_matches, has_section, …); see
	// workflow_validators.go for the full catalog.
	Values         []string `yaml:"values,omitempty" desc:"Allowed values for field_in"`
	Pattern        string   `yaml:"pattern,omitempty" desc:"Regex (Go RE2) for field_matches"`
	Section        string   `yaml:"section,omitempty" desc:"Section title for has_section / section_min_length / section_min_links / section_max_length"`
	Min            int      `yaml:"min,omitempty" desc:"Lower bound for section_min_length (chars) and section_min_links (links)"`
	Max            int      `yaml:"max,omitempty" desc:"Upper length bound for section_max_length"`
	Command        string   `yaml:"command,omitempty" desc:"Shell command for command_succeeds (templated with {{slug}}/{{number}}/{{repo}}/{{system}})"`
	Path           string   `yaml:"path,omitempty" desc:"File path for file_exists, relative to the project root, or to the issues folder when it starts with <issues>/ (templated with {{slug}}/{{number}}/{{repo}}/{{system}}/{{department}})"`
	TimeoutSeconds int      `yaml:"timeout_seconds,omitempty" desc:"Per-action timeout for command_succeeds (default 10)"`
	RefKey         string   `yaml:"ref_key,omitempty" desc:"Frontmatter key holding the linked issue slug for linked_issue_in_status"`
	LinkedStatus   string   `yaml:"linked_status,omitempty" desc:"Required status of the linked issue for linked_issue_in_status"`
	Paths          []string `yaml:"paths,omitempty" desc:"Globs for handoff_answered: the rule holds only when the work branch's own changes match one (none: it always holds)"`
	Hint           string   `yaml:"hint,omitempty" desc:"Custom failure hint; templated with {{slug}}/{{number}}/{{repo}}/{{system}}"`
}

// CustomAction is a one-shot agent button rendered on the issue detail view,
// below the built-in Claude/Codex dispatch buttons. Unlike a transition it does
// not validate or mutate the issue: it just opens a tmux agent session briefed
// with Prompt. Use it for lightweight coordination tasks (e.g. "defer to team")
// that hand the issue to an agent with a fixed instruction.
type CustomAction struct {
	ID     string `yaml:"id" desc:"Stable identifier used in the action URL and tmux session name (e.g. \"defer-to-team\")"`
	Label  string `yaml:"label" desc:"Button text shown on the detail view"`
	Prompt string `yaml:"prompt" desc:"Prompt sent to the agent; templated with {{slug}}/{{title}}/{{status}}/{{system}}/{{priority}}/{{number}}"`
	Agent  string `yaml:"agent,omitempty" desc:"Agent to launch: claude (default) or codex"`
}

type WorkflowField struct {
	Name     string `yaml:"name" json:"name" desc:"Field identifier (also frontmatter key when target=frontmatter)"`
	Prompt   string `yaml:"prompt" json:"prompt" desc:"Human-readable prompt shown in the UI when collecting the answer"`
	Target   string `yaml:"target,omitempty" json:"target,omitempty" desc:"frontmatter (default) or section:<Title> to append under that body section"`
	Required bool   `yaml:"required,omitempty" json:"required,omitempty" desc:"Block the transition when the answer is empty"`
	Type     string `yaml:"type,omitempty" json:"type,omitempty" desc:"text (default) or multiline — hint for the UI control"`
}

type WorkflowTransition struct {
	From    string           `yaml:"from" desc:"Source status, or \"*\" to match any source (fallback when no exact edge is defined)"`
	To      string           `yaml:"to" desc:"Target status"`
	Actions []WorkflowAction `yaml:"actions" desc:"Ordered actions run during the transition"`
	Fields  []WorkflowField  `yaml:"fields,omitempty" desc:"Prompts collected from the UI before the transition commits"`
	// CTALabel overrides the default "Divert to <status>" label on the detail-view
	// CTA button that reveals the approval widget for optional-target transitions.
	// Only meaningful when the target status is Optional and the transition has a
	// require_human_approval action.
	CTALabel string `yaml:"cta_label,omitempty" desc:"Override label for the optional-target approval CTA button"`
	// Replace makes an overlay edge (types.<t>.transitions or
	// systems.<s>.transitions) overwrite the base edge's actions and fields
	// instead of appending to them. Lets a type drop a base gate.
	Replace bool `yaml:"replace,omitempty" desc:"In a type or system overlay: replace the base edge's actions and fields instead of appending"`
}

type WorkflowOverlay struct {
	Statuses    []WorkflowStatus     `yaml:"statuses" desc:"Status overrides merged over the base workflow for this system"`
	Transitions []WorkflowTransition `yaml:"transitions" desc:"Transition overrides merged over the base workflow for this system"`
}

// WorkflowType is one type of work (feature, tweak, bugfix, epic, …). It is an
// overlay like WorkflowOverlay, plus Path: the ordered subset of base statuses
// an issue of this type walks. See docs/Workflow/types.md.
type WorkflowType struct {
	Description string               `yaml:"description,omitempty" desc:"One-line description shown in process output, the create form and the type badge"`
	Path        []string             `yaml:"path,omitempty" desc:"Base statuses this type walks (base order kept); omitted = every base status"`
	Statuses    []WorkflowStatus     `yaml:"statuses" desc:"Status overrides merged over the base workflow for this type"`
	Transitions []WorkflowTransition `yaml:"transitions" desc:"Transition overrides merged over the base workflow for this type (replace: true overwrites the base edge)"`
}

type WorkflowBoardConfig struct {
	CardFields []string `yaml:"card_fields" desc:"Frontmatter fields shown on the hall's crates (default: [system, labels])"`
	Columns    []string `yaml:"columns" desc:"Not read: the hall draws every status in statuses: order (kept so a file that sets it loads)"`
}

// ScoringPriority maps priority values (low/medium/high/critical) to weight in points.
type ScoringPriority map[string]float64

// ScoringLabels maps label names to weight in points; unlisted labels contribute 0.
type ScoringLabels map[string]float64

// ScoringDueDate governs the urgency contribution from the `due` frontmatter field.
// Formula: min(overdue_cap, max(0, 30 - days_until_due) * urgency_weight).
type ScoringDueDate struct {
	UrgencyWeight float64 `yaml:"urgency_weight,omitempty" desc:"Points per day under the 30-day horizon"`
	OverdueCap    float64 `yaml:"overdue_cap,omitempty" desc:"Maximum points the due-date term can contribute"`
}

// ScoringAge governs the staleness contribution from the `created` frontmatter field.
type ScoringAge struct {
	StalenessWeight float64 `yaml:"staleness_weight,omitempty" desc:"Points per day since created"`
}

// ScoringFormula holds the per-component weights used by score computation.
type ScoringFormula struct {
	Priority ScoringPriority `yaml:"priority,omitempty" desc:"Priority → points map (e.g. critical: 40, high: 20)"`
	DueDate  ScoringDueDate  `yaml:"due_date,omitempty" desc:"Due-date urgency weights and cap"`
	Age      ScoringAge      `yaml:"age,omitempty" desc:"Staleness weight from created date"`
	Labels   ScoringLabels   `yaml:"labels,omitempty" desc:"Label → points map (summed across issue labels)"`
}

// ScoringConfig controls the ticket scoring system. When Enabled is false (or
// the block is absent) no score is computed or displayed.
type ScoringConfig struct {
	Enabled     bool           `yaml:"enabled,omitempty" desc:"Opt-in: compute and render scores only when true"`
	Formula     ScoringFormula `yaml:"formula,omitempty" desc:"Per-component weights"`
	DefaultSort string         `yaml:"default_sort,omitempty" desc:"Initial sort on list/board: score_desc, created_desc, updated_desc"`
}

// LeadsConfig is the `leads:` block of workflow.yaml: what the project adds
// to the built-in brief the project lead is spawned with.
type LeadsConfig struct {
	// ProjectAddendum is added after the brief; the default stays one source.
	ProjectAddendum string `yaml:"project_addendum,omitempty" desc:"What this project adds to the project lead's built-in brief"`
	// GreenBranchMinutes is how long a branch at its issue's merge status
	// may wait unmerged before the lead tick names it; 0 is
	// DefaultGreenBranchMinutes.
	GreenBranchMinutes int `yaml:"green_branch_minutes,omitempty" desc:"Minutes a branch at its issue's merge status (shipping) may wait unmerged before the lead tick names it (default 30)"`
	// IdleMinutes is how long the project may start nothing while it has
	// room before the lead tick says so, again each such stretch; 0 is
	// DefaultIdleMinutes, a negative value turns the check off.
	IdleMinutes int `yaml:"idle_minutes,omitempty" desc:"Minutes the project may start nothing while it has room (the queue is empty, everything is held, or idle sessions hold the slots) before the lead tick wakes the lead, again each such stretch (default 60; negative turns it off)"`
	// RotateContextTokens is the lead's context, in tokens of its last
	// turn, above which the lead tick says to rotate; 0 is
	// DefaultRotateContextTokens, a negative value turns the line off.
	RotateContextTokens int64 `yaml:"rotate_context_tokens,omitempty" desc:"Tokens of context in a lead's last turn (its transcript's usage) above which the lead tick says lead context <n>k: rotate, once each time the lead crosses it (default 150000; negative turns it off)"`
	// Tools are Claude Code tools a lean lead keeps that it otherwise
	// starts without: one of LeadToolsOff.
	Tools []string `yaml:"tools,omitempty" desc:"Claude Code tools this project's leads keep that they otherwise start without (Artifact, Workflow, SendFeedback, ReportFindings)"`
	// Setup is "lean" (the default) or "full": the owner's whole Claude
	// Code setup, as a lead had before.
	Setup string `yaml:"setup,omitempty" desc:"lean (default): leads start without the skill list and the Artifact, Workflow, SendFeedback and ReportFindings tools; full: the owner's whole Claude Code setup"`
	// Project replaces the built-in brief, which then drifts; lint warns.
	Project string `yaml:"project,omitempty" desc:"Replaces the project lead's built-in brief; lint warns, use project_addendum"`
	// Epic is obsolete: still parsed so old configs load, ignored, and
	// reported by Lint.
	Epic string `yaml:"epic,omitempty" desc:"Obsolete and ignored (one lead per project); lint warns when set"`
}

// DefaultGreenBranchMinutes is leads.green_branch_minutes when unset.
const DefaultGreenBranchMinutes = 30

// GreenBranchWait is leads.green_branch_minutes as a duration, the
// default when unset or not positive.
func (l LeadsConfig) GreenBranchWait() time.Duration {
	if l.GreenBranchMinutes > 0 {
		return time.Duration(l.GreenBranchMinutes) * time.Minute
	}
	return DefaultGreenBranchMinutes * time.Minute
}

// DefaultRotateContextTokens is leads.rotate_context_tokens when unset:
// report o-20261127-9576 measured leads at a 142k median context, each
// wake re-reading all of it.
const DefaultRotateContextTokens = 150_000

// RotateContext is leads.rotate_context_tokens: the default when unset, 0
// (off) when negative.
func (l LeadsConfig) RotateContext() int64 {
	switch {
	case l.RotateContextTokens < 0:
		return 0
	case l.RotateContextTokens > 0:
		return l.RotateContextTokens
	}
	return DefaultRotateContextTokens
}

// DefaultIdleMinutes is leads.idle_minutes when unset: the factory runs
// 24/7, so an hour with room and no start is news.
const DefaultIdleMinutes = 60

// IdleWait is leads.idle_minutes as a duration: the default when unset, 0
// (off) when negative.
func (l LeadsConfig) IdleWait() time.Duration {
	switch {
	case l.IdleMinutes < 0:
		return 0
	case l.IdleMinutes > 0:
		return time.Duration(l.IdleMinutes) * time.Minute
	}
	return DefaultIdleMinutes * time.Minute
}

// FeatureRecord is the per-project feature state next to the template stamp.
// Installed entries are "<id>@<version>"; declined entries are bare ids.
type FeatureRecord struct {
	Installed []string `yaml:"installed,omitempty" desc:"Installed catalog features as <id>@<version> (e.g. types-of-work@v0.36.0)"`
	Declined  []string `yaml:"declined,omitempty" desc:"Catalog feature ids the human declined; upgrade stops proposing them"`
}

type WorkflowConfig struct {
	// Template stamps the bundled template this file came from, as
	// <name>@<issue-cli release> ("custom" opts out). `issue-cli workflow
	// upgrade` compares it with the bundled template. Declared here so the
	// a marshal round-trip keeps it.
	Template string `yaml:"template,omitempty" desc:"Bundled template stamp <name>@<release> (e.g. development@v0.36.0), or custom; read by issue-cli workflow upgrade"`
	// Features records which catalog features this file has installed or
	// declined. Written by `issue-cli workflow scan`, read by `workflow
	// upgrade`; the engine itself never acts on it.
	Features    FeatureRecord              `yaml:"features,omitempty" desc:"Feature record: installed <id>@<version> and declined <id> lists; written by issue-cli workflow scan, read by issue-cli workflow upgrade"`
	Statuses    []WorkflowStatus           `yaml:"statuses" desc:"Status lifecycle definitions"`
	Transitions []WorkflowTransition       `yaml:"transitions" desc:"Transition rules between statuses"`
	Systems     map[string]WorkflowOverlay `yaml:"systems" desc:"Per-system overrides keyed by system name"`
	// Types are per-type-of-work overlays; an issue's `type:` frontmatter picks
	// one. Resolution is base → type → system (ForIssue).
	Types       map[string]WorkflowType `yaml:"types,omitempty" desc:"Per-type workflows keyed by type name (feature, tweak, …); an issue's type: picks its path"`
	DefaultType string                  `yaml:"default_type,omitempty" desc:"Type for issues with no (or an unknown) type: value; required when types: is set"`
	// IssueActions are custom one-shot agent buttons shown on the issue detail
	// view. Resolve them via IssueActionList, never the raw field, so the legacy
	// Actions alias is included.
	IssueActions []CustomAction `yaml:"issue_actions,omitempty" desc:"Custom one-shot agent buttons shown on the issue detail view; prompts template with {{slug}}/{{title}}/{{status}}/{{system}}/{{priority}}/{{number}}"`
	// Actions is the deprecated original name for IssueActions, kept so existing
	// workflow.yaml files keep working. New configs should use issue_actions.
	// Both are merged by IssueActionList (issue_actions take precedence on id clash).
	Actions []CustomAction `yaml:"actions,omitempty" desc:"Deprecated alias for issue_actions; kept for backward compatibility" deprecated:"rename it to issue_actions"`
	// ProjectActions are custom one-shot agent buttons shown on the project-level
	// views (list, board, graph). Unlike issue actions they are not bound to a
	// single issue, so their prompts template against project context ({{project}}) only.
	ProjectActions []CustomAction `yaml:"project_actions,omitempty" desc:"Custom one-shot agent buttons shown in HQ's room on the company floor and in the classic sidebar; prompts template with {{project}}"`
	// Leads holds the brief the project lead is spawned with (`issue-cli
	// lead spawn`). An empty prompt falls back to the built-in default.
	Leads   LeadsConfig         `yaml:"leads,omitempty" desc:"Project lead brief: project_addendum adds to the built-in one; the prompts template with {{project}}/{{lead}}"`
	Board   WorkflowBoardConfig `yaml:"board" desc:"Hall crate configuration"`
	Scoring ScoringConfig       `yaml:"scoring,omitempty" desc:"Ticket scoring policy (opt-in)"`
	// Workbench points the workbench views at the project's own files. It is
	// project-wide: system overlays cannot override it.
	Workbench WorkbenchConfig `yaml:"workbench,omitempty" desc:"Optional workbench views config: systems, metric sources, tuning files, balance (paths relative to the project root)"`
	// CI is the local CI that re-checks the integration branch after every
	// move. Project-wide like Workbench; nil means CI is off.
	// MaxRedRounds is how many fix rounds a check may stay red before it
	// becomes a question for the owner (internal/redrounds); RedRoundCap
	// gives the default when unset. Project-wide like CI.
	MaxRedRounds int       `yaml:"max_red_rounds,omitempty" desc:"Fix rounds a check ({{red-rounds-what-counts}}) may stay red before it becomes a question for the owner and is not re-run; {{default-max-red-rounds}} when unset (issue-cli rounds <slug>)"`
	CI           *CIConfig `yaml:"ci,omitempty" desc:"Optional local CI: commands run on the integration branch after every move, results in .ci/ (see docs/workflow.md, Local CI)"`
	// Deploy is the project's own deploy, walked in order by issue-cli
	// deploy (docs/workflow.md, Deploy). Project-wide like CI.
	Deploy []DeployStep `yaml:"deploy,omitempty" desc:"Optional deploy steps issue-cli deploy runs in order, stopping at the first red one: name, run, needs (main-green, no-live-workers, owner-ok), probe, timeout; records under the issues dir's .deploys/ (see docs/workflow.md, Deploy)"`
	// Health tunes the project health snapshots. Project-wide like CI; nil
	// means snapshots with the defaults.
	Health *HealthConfig `yaml:"health,omitempty" desc:"Optional health snapshot settings: big-file limit, test and exclude globs (see docs/workbench-files.md, Health snapshots)"`
	// Privacy records the owner's choice of where work files live and
	// whether development is private (docs/workflow.md, Private work and
	// code). Project-wide like CI; nil means not decided.
	Privacy *PrivacyConfig `yaml:"privacy,omitempty" desc:"Optional privacy choice: work_files (tracker | in_repo), code (snapshots | public), the owner's words in decided (see docs/workflow.md, Private work and code)"`
	// Playtest says who runs the project's playtest sessions: "owner" (the
	// default) or "agents" (agents keep ux-test, the owner gets no playtest
	// to run) or "off". Read it through PlaytestForOwner.
	Playtest string `yaml:"playtest,omitempty" desc:"Who runs playtest sessions: owner (default; agents run ux-test, the owner runs make playtest), agents (agents only: no playtest action for the owner) or off"`
	// PlaytestCommand and PlaytestReport are what ▶ Run playtest and Tick
	// passed boxes run, from the issue's checkout, in tmux window
	// playtest-<slug>; {slug} is the issue's slug. Empty means this repo's
	// make targets (PlaytestCommandFor, PlaytestReportFor).
	PlaytestCommand string `yaml:"playtest_command,omitempty" desc:"Command ▶ Run playtest runs for an issue (default: make playtest ISSUE={slug}); {slug} is the issue's slug"`
	PlaytestReport  string `yaml:"playtest_report,omitempty" desc:"Command Tick passed boxes runs after a playtest (default: make playtest-report ISSUE={slug} APPLY=1); {slug} is the issue's slug"`
	// Evals say how the factory benchmark scores a run of this file's types
	// (docs/benchmark.md, Evals). Per file; overlays don't change them.
	Evals []WorkflowEval `yaml:"evals,omitempty" desc:"Benchmark evals: per type, how a run is scored (tests or output), rubric, assertions, checks and pass bar (see docs/benchmark.md, Evals)"`

	// Routing picks the agent CLI (claude, codex) for each start and the
	// fallback order when one subscription is resting (internal/routing).
	Routing *RoutingConfig `yaml:"routing,omitempty" desc:"Agent routing: default, fallback order and rules (type, label, status, department, lead → agent) picking claude or codex per start (see docs/agent-dispatch.md, Routing)"`

	// Postmortem starts a fresh agent that writes the post-mortem when an
	// issue reaches its status (docs/workflow.md, Post-mortem). nil means none.
	Postmortem *PostmortemConfig `yaml:"postmortem,omitempty" desc:"Post-mortem at close: at (status, default the last), start (auto | ask), agent (see docs/workflow.md, Post-mortem)"`

	// Rules are what this project adds to the machine's rules.md
	// (docs/workflow.md, Rules). Project-wide: a department's file takes
	// them from Product's.
	Rules []ProjectRule `yaml:"rules,omitempty" desc:"This project's standing rules, added to the machine's rules.md in every briefing: text, optional id, narrows: a machine rule's key (see docs/workflow.md, Rules)"`

	// Workers is what an issue's Claude Code worker starts with: the lean
	// setup (only named MCP servers, plugins and skills) or the owner's
	// full one (docs/agent-dispatch.md "Worker setup"). nil means lean.
	Workers *WorkersConfig `yaml:"workers,omitempty" desc:"What a Claude Code worker starts with: setup (lean default | full), mcp (servers from the owner's config by issue system/type/label), plugins and skills kept on (see docs/agent-dispatch.md, Worker setup)"`

	// Memory configures the agents' shared memory: an optional local
	// embedder for search (docs/memory.md). nil means BM25 only.
	Memory *MemoryConfig `yaml:"memory,omitempty" desc:"Shared memory settings: an optional local embedder for search (see docs/memory.md, Semantic search)"`

	// Decisions tunes the decision ledger's block in start, show and the
	// briefings (docs/workflow.md#decision-ledger).
	Decisions *DecisionsConfig `yaml:"decisions,omitempty" desc:"Decision ledger settings: brief_cap, the decisions-in-force block's line cap (see docs/workflow.md, Decision ledger)"`

	// Critique is how issue-cli critique starts the fresh critic the
	// critique gate reads (docs/Workflow/critique.md).
	Critique *CritiqueConfig `yaml:"critique,omitempty" desc:"Fresh critic settings: agent, command, timeout for issue-cli critique, read by the critique gate (see docs/Workflow/critique.md)"`

	// AllowShell opts in to the command_succeeds validator. When false, any
	// transition with a command_succeeds rule fails at validate time.
	AllowShell bool `yaml:"allow_shell,omitempty" desc:"Permit command_succeeds validators to run shell commands (default false)"`

	// Worktree controls whether the dispatch handler creates a git worktree
	// for each issue before starting the agent session. Defaults to false when
	// absent — projects opt in by setting worktree:true. Off-by-default keeps
	// behaviour unchanged for projects that haven't reviewed the new feature.
	Worktree *bool `yaml:"worktree,omitempty" desc:"Create a per-issue git worktree on dispatch (default false; opt in with worktree:true)"`

	// WorktreeSetup is an optional shell command run inside the freshly
	// created worktree (e.g. "make" or "./scripts/bootstrap.sh"). It runs once
	// on creation only — never on reuse — and a non-zero exit aborts dispatch
	// so a half-built tree never starts an agent.
	WorktreeSetup string `yaml:"worktree_setup,omitempty" desc:"Shell command run inside a newly created worktree (e.g. 'make'). Runs on creation only; failure aborts dispatch."`

	// WorktreeDeps is how a new worktree gets its dependencies: "shared"
	// (the default, also "") links each node_modules the main checkout has
	// while the worktree's lock file is the same as the main checkout's
	// (agentrun.ShareDeps); "own" links nothing, so worktree_setup or the
	// worker installs.
	WorktreeDeps string `yaml:"worktree_deps,omitempty" desc:"shared (default): link the main checkout's node_modules into a new worktree while its lock file is the same; own: no links, a new worktree gets its own copy (a clone) of the main checkout's node_modules instead, unless worktree_setup installs them"`

	// WorktreeSparseExclude lists path patterns to keep OUT of the worktree
	// via git sparse-checkout. Agents dispatched into the worktree get
	// confused when the issues/ tree is materialized there — the worktree
	// branch carries old issue snapshots and the agent's task file appears
	// alongside dozens of unrelated ones. issue-cli targets the primary
	// checkout via --project, so excluding issues/ here doesn't break it.
	// A nil pointer means "use the default" (issues/); an empty list means
	// "no exclusions, full checkout".
	WorktreeSparseExclude *[]string `yaml:"worktree_sparse_exclude,omitempty" desc:"Paths to exclude from the worktree via sparse-checkout (default ['issues/'] when worktree is enabled). Set to [] to disable."`

	// Runtime-only fields, populated by callers (server, CLI) after load.
	// LookupIssue resolves another issue by slug for linked_issue_in_status;
	// IssuesRoot is the working directory used by command_succeeds.
	LookupIssue func(slug string) *Issue `yaml:"-" json:"-"`
	// ChildrenOf lists an epic's children for children_closed; set like
	// LookupIssue by attachRuntime.
	ChildrenOf func(slug string) []*Issue `yaml:"-" json:"-"`
	// ClosedIssue answers children_closed by the child's own workflow (a
	// child in another department closes where its file ends); set like
	// LookupIssue by attachRuntime, IsClosedStatus over this config without it.
	ClosedIssue func(*Issue) bool `yaml:"-" json:"-"`
	IssuesRoot  string            `yaml:"-" json:"-"`
	// ProjectRoot is the project's folder (Project.Root), what file_exists
	// paths are relative to.
	ProjectRoot string `yaml:"-" json:"-"`
	// RepoRoot is the project's checkout (Project.TelemetryRoot), where a
	// transition looks up the work/<slug> branch head and the merge sha.
	RepoRoot string `yaml:"-" json:"-"`
	// DeferOwnerProof is set by issue-cli while YOLO is on: criteria_proven
	// lets the criteria only the owner can prove wait for them after the
	// fact instead of blocking (internal/proof YOLOGateError).
	DeferOwnerProof bool `yaml:"-" json:"-"`
	// KeepOwnAssignee is set by issue-cli when the issue's own worker runs
	// the transition: a set_fields action clearing the assignee on a forward
	// move leaves it, so the worker who continues straight on still holds the
	// issue. A backward move (the issue handed back) still clears it.
	KeepOwnAssignee bool `yaml:"-" json:"-"`
	// ClaimAs is set by issue-cli, next to KeepOwnAssignee, to the name the
	// issue's own worker claims it under: a move whose gate needs an assignee
	// claims an unclaimed issue as it moves, as start would (claimFor). Empty
	// for everyone else, who is refused.
	ClaimAs string `yaml:"-" json:"-"`
	// CheckHold and CheckDone are set by issue-cli to count red rounds
	// (internal/redrounds): ValidateTransition asks CheckHold before it runs
	// a check validation (CheckKey) and refuses with its error, without
	// running the check; CheckDone hears each check's result. Nil elsewhere.
	CheckHold func(key string) error      `yaml:"-" json:"-"`
	CheckDone func(key string, err error) `yaml:"-" json:"-"`
	// DecisionsInForce builds the project's decision index and the
	// InForce options for decisions_cited and citations_current; set by
	// attachRuntime, called at most once per config and only when one of
	// those rules runs.
	DecisionsInForce func() (*DecisionIndex, InForceOptions) `yaml:"-" json:"-"`
	// DeferDecisionHolds is set by issue-cli while YOLO is on: the ledger
	// rules record their holds (DecisionHolds) instead of failing, and the
	// transition posts each as a yolo-hold: comment.
	DeferDecisionHolds bool             `yaml:"-" json:"-"`
	decisionState      *decisionRuntime `yaml:"-" json:"-"`
	// SkipCommandRules makes command_succeeds pass without running its
	// command: a preview that only asks what else is open (issue-cli's
	// one-call line) must not run a gate command again or count its round.
	SkipCommandRules bool `yaml:"-" json:"-"`

	// Set by ForType/ForIssue on a scoped config. ActiveType is the resolved
	// type ("" when the project has no types); typePath is the set of statuses
	// kept by the type's path (nil when the type has no path), so a later
	// system overlay can't re-add statuses or edges off the path.
	ActiveType string          `yaml:"-" json:"-"`
	typePath   map[string]bool `yaml:"-" json:"-"`
	// OffPathStatus is the issue's current status when it is not on its type's
	// path and ForIssue kept it as a global exit.
	OffPathStatus string `yaml:"-" json:"-"`

	// Set by Project.WorkflowFor on a department's own file: the
	// department's name and the file's path ("" for Product's workflow).
	// LoadErr is why the department's file didn't load: such a config has
	// no statuses (LoadWorkflowForIssue).
	Department string `yaml:"-" json:"-"`
	File       string `yaml:"-" json:"-"`
	LoadErr    error  `yaml:"-" json:"-"`
}

var defaultBoardCardFields = []string{"system", "labels"}

// WorktreeEnabled reports whether the dispatch handler should create a
// per-issue git worktree. Default is false when the field is absent so
// projects that haven't reviewed the feature keep their existing dispatch
// behaviour; projects opt in with worktree:true.
func (w *WorkflowConfig) WorktreeEnabled() bool {
	if w == nil || w.Worktree == nil {
		return false
	}
	return *w.Worktree
}

// PlaytestForOwner reports whether the owner runs playtest sessions: the
// Waiting on you item, the station's playtest step and the card marker.
// True unless playtest: is agents or off.
func (w *WorkflowConfig) PlaytestForOwner() bool {
	if w == nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(w.Playtest)) {
	case "agents", "off":
		return false
	}
	return true
}

// WorktreeSetupCmd returns the trimmed setup command, or "" when none is
// configured. Empty string means skip — the caller never invokes a shell.
func (w *WorkflowConfig) WorktreeSetupCmd() string {
	if w == nil {
		return ""
	}
	return strings.TrimSpace(w.WorktreeSetup)
}

// WorktreeDepsShared reports whether new worktrees link the main
// checkout's node_modules (worktree_deps: shared, the default).
func (w *WorkflowConfig) WorktreeDepsShared() bool {
	if w == nil {
		return true
	}
	return strings.ToLower(strings.TrimSpace(w.WorktreeDeps)) != "own"
}

// WorktreeSparseExcludes returns the path patterns to exclude from the
// worktree via sparse-checkout. Nil config field falls back to ["issues/"]
// — the common case for this project, where agents shouldn't see the issue
// tracker's own data inside their isolated worktree. An explicit empty list
// disables sparse-checkout entirely. Returned slice is trimmed of blank
// entries so callers can pass it straight to git without further cleanup.
func (w *WorkflowConfig) WorktreeSparseExcludes() []string {
	if w == nil {
		return []string{"issues/"}
	}
	if w.WorktreeSparseExclude == nil {
		return []string{"issues/"}
	}
	out := make([]string, 0, len(*w.WorktreeSparseExclude))
	for _, p := range *w.WorktreeSparseExclude {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (w *WorkflowConfig) GetBoardCardFields() []string {
	if len(w.Board.CardFields) > 0 {
		return w.Board.CardFields
	}
	if w.HasTypes() {
		return append(append([]string(nil), defaultBoardCardFields...), "type")
	}
	return defaultBoardCardFields
}

func stringPtr(s string) *string {
	v := s
	return &v
}

// LoadWorkflow parses the file once for each (path, size, mtime): a page asks
// many times and the file barely changes. The config is the caller's own
// (Clone; attachRuntime and overlays write to it).
func LoadWorkflow(path string) (*WorkflowConfig, error) {
	key := workflowCacheKey(path)
	info, statErr := os.Stat(path)
	if statErr == nil {
		if c, ok := workflowCache.Load(key); ok && c.(cachedWorkflow).stamp.same(stampOf(info)) {
			return c.(cachedWorkflow).config.Clone(), nil
		}
	}

	readAt := time.Now()
	data, err := os.ReadFile(path)
	if err != nil {
		workflowCache.Delete(key)
		return nil, fmt.Errorf("reading workflow %s: %w", path, err)
	}

	loadCounts.workflowParses.Add(1)
	var cfg WorkflowConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		workflowCache.Delete(key)
		return nil, fmt.Errorf("parsing workflow %s: %w", path, err)
	}

	if statErr == nil && stampOf(info).settled(readAt) {
		workflowCache.Store(key, cachedWorkflow{stamp: stampOf(info), config: cfg.Clone()})
	}
	return &cfg, nil
}

// defaultWorkflowPath is the bundled template a project without a
// workflow.yaml runs on.
const defaultWorkflowPath = "workflow/development.yaml"

// bundledDefault parses the template once. It is embedded and a test parses
// it, so a failure here is a broken build, not bad input.
var bundledDefault = sync.OnceValue(func() *WorkflowConfig {
	data, err := templates.FS.ReadFile(defaultWorkflowPath)
	if err != nil {
		panic(fmt.Sprintf("bundled workflow: %v", err))
	}
	var cfg WorkflowConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		panic(fmt.Sprintf("bundled workflow %s: %v", defaultWorkflowPath, err))
	}
	return &cfg
})

// DefaultWorkflow is the bundled development template: what a project with
// no workflow.yaml runs on, and the same file `workflow init` copies. The
// config is the caller's own.
func DefaultWorkflow() *WorkflowConfig {
	return bundledDefault().Clone()
}

func (w *WorkflowConfig) RequiredHumanApproval(fromStatus, toStatus string) string {
	for _, action := range w.transitionActions(fromStatus, toStatus) {
		if action.Type != "require_human_approval" {
			continue
		}
		status := strings.TrimSpace(action.Status)
		if status == "" {
			return toStatus
		}
		return status
	}
	return ""
}

// OwnerOnlyGate reports whether the from → to approval is marked
// owner_only: YOLO never passes it.
func (w *WorkflowConfig) OwnerOnlyGate(fromStatus, toStatus string) bool {
	for _, action := range w.transitionActions(fromStatus, toStatus) {
		if action.Type == "require_human_approval" {
			return action.OwnerOnly
		}
	}
	return false
}

func (w *WorkflowConfig) GetStatusOrder() []string {
	order := make([]string, len(w.Statuses))
	for i, s := range w.Statuses {
		order[i] = s.Name
	}
	return order
}

func (w *WorkflowConfig) GetStatusDescriptions() map[string]string {
	descs := make(map[string]string, len(w.Statuses))
	for _, s := range w.Statuses {
		descs[s.Name] = s.Description
	}
	return descs
}

func (w *WorkflowConfig) GetStatusIndex(status string) int {
	for i, s := range w.Statuses {
		if s.Name == status {
			return i
		}
	}
	return -1
}

func (w *WorkflowConfig) GetStatus(name string) *WorkflowStatus {
	for i := range w.Statuses {
		if w.Statuses[i].Name == name {
			return &w.Statuses[i]
		}
	}
	return nil
}

// IssueActionList returns the issue-level custom actions, merging the canonical
// IssueActions with the deprecated Actions alias. issue_actions take precedence:
// a legacy action is included only when its id is not already defined. Callers
// should use this rather than reading either field directly so both spellings
// keep working.
func (w *WorkflowConfig) IssueActionList() []CustomAction {
	if w == nil {
		return nil
	}
	if len(w.Actions) == 0 {
		return w.IssueActions
	}
	if len(w.IssueActions) == 0 {
		return w.Actions
	}
	seen := make(map[string]bool, len(w.IssueActions))
	out := make([]CustomAction, 0, len(w.IssueActions)+len(w.Actions))
	for _, a := range w.IssueActions {
		seen[a.ID] = true
		out = append(out, a)
	}
	for _, a := range w.Actions {
		if !seen[a.ID] {
			out = append(out, a)
		}
	}
	return out
}

// GetAction returns the issue custom action with the given id, or nil. Used by
// the detail-view action handler to resolve a button click to its prompt. It
// resolves against IssueActionList so both issue_actions and the legacy actions
// alias are honored.
func (w *WorkflowConfig) GetAction(id string) *CustomAction {
	if w == nil {
		return nil
	}
	actions := w.IssueActionList()
	for i := range actions {
		if actions[i].ID == id {
			return &actions[i]
		}
	}
	return nil
}

// GetProjectAction returns the project-level custom action with the given id,
// or nil. Used by the project-view action handler to resolve a button click to
// its prompt.
func (w *WorkflowConfig) GetProjectAction(id string) *CustomAction {
	if w == nil {
		return nil
	}
	for i := range w.ProjectActions {
		if w.ProjectActions[i].ID == id {
			return &w.ProjectActions[i]
		}
	}
	return nil
}

// GetTransition returns the transition with an exact (from, to) match or nil.
// Use ResolveTransition when callers should accept wildcard (from: "*") fallbacks;
// Merge and other structural operations must use GetTransition to avoid
// accidentally mutating a global rule when a specific edge was intended.
func (w *WorkflowConfig) GetTransition(from, to string) *WorkflowTransition {
	for i := range w.Transitions {
		t := &w.Transitions[i]
		if t.From == from && t.To == to {
			return t
		}
	}
	return nil
}

// ResolveTransition returns the transition that governs (from, to): an exact
// (from, to) match if one exists, otherwise the wildcard (from: "*", to)
// fallback. Exact edges win over wildcards, so a specific rule can override a
// global one for a particular source status.
func (w *WorkflowConfig) ResolveTransition(from, to string) *WorkflowTransition {
	if t := w.GetTransition(from, to); t != nil {
		return t
	}
	for i := range w.Transitions {
		t := &w.Transitions[i]
		if t.From == "*" && t.To == to {
			return t
		}
	}
	return nil
}

func (w *WorkflowConfig) TemplateForStatus(name string) string {
	s := w.GetStatus(name)
	if s == nil {
		return ""
	}
	return strings.TrimRight(s.Template, "\n")
}

func (w *WorkflowConfig) StatusPrompt(name string) string {
	s := w.GetStatus(name)
	if s == nil {
		return ""
	}
	return joinPrompt(s.Prompt, s.PromptAppend)
}

// joinPrompt is a prompt and the lines appended to it, each trimmed, one
// newline between; either may be empty.
func joinPrompt(prompt, appended string) string {
	prompt, appended = strings.TrimSpace(prompt), strings.TrimSpace(appended)
	switch {
	case prompt == "":
		return appended
	case appended == "":
		return prompt
	}
	return prompt + "\n" + appended
}

func (w *WorkflowConfig) TransitionPrompts(from, to string) []string {
	var prompts []string
	for _, action := range w.transitionActions(from, to) {
		if action.Type == "inject_prompt" && strings.TrimSpace(action.Prompt) != "" {
			prompts = append(prompts, strings.TrimSpace(action.Prompt))
		}
	}
	return prompts
}

func (w *WorkflowConfig) EntryPrompts(from, to string) []string {
	var prompts []string
	if statusPrompt := w.StatusPrompt(to); statusPrompt != "" {
		prompts = append(prompts, statusPrompt)
	}
	prompts = append(prompts, w.TransitionPrompts(from, to)...)
	return prompts
}

// AppendTemplate appends the status template to the body if not already present.
// Returns the new body and whether anything was appended.
func (w *WorkflowConfig) AppendTemplate(body, status string) (string, bool) {
	body, _, appended := w.appendTemplate(body, status)
	return body, appended
}

// appendTemplate is AppendTemplate plus what it did to the template's
// section. A template that opens with a heading is a gate section
// (appendGateSection): only that exact heading counts as present, and a
// present section gets the boxes it lacks. sec.Title is "" for a template
// without a leading heading.
func (w *WorkflowConfig) appendTemplate(body, status string) (string, SectionAppend, bool) {
	tmpl := w.TemplateForStatus(status)
	if tmpl == "" {
		return body, SectionAppend{}, false
	}

	parts := strings.SplitN(tmpl, "\n", 2)
	if _, _, ok := parseHeadingLine(parts[0]); ok && len(parts) == 2 {
		newBody, sec := appendGateSection(body, parts[0], parts[1])
		return newBody, sec, sec.Changed()
	}

	// Duplicate guard: check if the first line already exists
	if strings.Contains(body, parts[0]) {
		return body, SectionAppend{}, false
	}

	body = strings.TrimRight(body, "\n")
	if body != "" {
		body += "\n\n"
	}
	body += tmpl + "\n"
	return body, SectionAppend{}, true
}
