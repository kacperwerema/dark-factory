package tracker

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Project struct {
	// board is the load a request shares (ShareBoardLoad); nil reads the
	// board on every LoadIssues.
	board *boardMemo

	Name string `yaml:"name"`
	Slug string `yaml:"slug"`
	// Kind is a few words on what the project is ("aplikacja PWA", "gra
	// mobilna"), shown on the project's lot on the map (L0). Optional.
	Kind string `yaml:"kind"`
	// Color is the project's colour on the map (#RRGGBB). Optional: without
	// it the map gives each project the next colour of its palette.
	Color string `yaml:"color"`
	// Description is a sentence on what the project is for, shown on its
	// lot while it is still a building site (no issues yet). Optional.
	Description string `yaml:"description"`
	// Departments are the project's departments besides the two every
	// project has (HQ with the CEO, and Product, the software factory).
	// Optional: without them the board shows only HQ and Product.
	Departments []Department `yaml:"departments"`
	// Company is HQ's mission, role prompt and business goals; optional.
	Company *Company `yaml:"company"`
	// Connections are the declared routes between boxes: who may ask whom
	// and whose outputs feed whom (internal/connections); optional.
	Connections *Connections `yaml:"connections"`
	// Product is the departments: entry named Product, taken out of
	// Departments on load: it gives Product a mission, prompt and goals but
	// Product still owns every issue no other department claims.
	Product      *Department `yaml:"-"`
	IssueDir     string      `yaml:"issues"`
	DocsDir      string      `yaml:"docs"`
	WorkflowFile string      `yaml:"workflow"`
	Version      string      `yaml:"version"`
	WorkDir      string      `yaml:"workdir"`
	I3Workspace  string      `yaml:"i3_workspace"`
	Terminal     string      `yaml:"terminal"`
	// TmuxSession, when set, runs dispatched agents (and nvim edits) as
	// windows inside this one shared tmux session instead of one session per
	// agent. A terminal is only opened when nobody is attached to it yet.
	TmuxSession string `yaml:"tmux_session"`
	// LeadTerminal decides what opens when the project lead starts or is
	// opened; workers keep Terminal. Unset or "none" is headless,
	// "tmux-window" adds a tab to LeadWindowSession, anything else is a
	// shell command like Terminal.
	LeadTerminal string `yaml:"lead_terminal"`
	// LeadWindowSession is the tmux session (usually the human's own) that
	// lead_terminal: tmux-window adds the lead's tab to.
	LeadWindowSession string `yaml:"lead_window_session"`
	// LeadWindow pins that tab to a window index; nil takes the next free one.
	LeadWindow *int   `yaml:"lead_window"`
	Repo       string `yaml:"repo"`
	// StartWeight is the project's share of the machine's start gap
	// against other waiting projects (internal/autostart share.go): 3 and
	// 1 give 3 of every 4 starts and 1. The owner's; unset or < 1 is 1.
	StartWeight int `yaml:"start_weight"`
	// TestThreads is each worker's test-thread budget (vitest's pool, go
	// test -p; internal/testbudget). Unset or < 1: the cores divided by the
	// live-worker cap (at least 4), never below 2.
	TestThreads int `yaml:"test_threads"`
	// SupportsGitHub enables GitHub integration for this project: the /github
	// sync tab and auto-closing the remote issue when an issue is marked done.
	// Defaults to false — the GitHub tab is hidden and auto-close is skipped.
	SupportsGitHub bool `yaml:"supports_github"`
	// CleanOff leaves this project's health snapshots, worktrees and
	// playtest runs out of the nightly clean (issue-cli clean); the
	// machine-wide parts still run.
	CleanOff bool `yaml:"clean_off"`
	// OutputApproval is who approves the project's shelf outputs: "owner"
	// (unset) or "lead", whose review is then the approval and whose
	// outputs in review don't wait on the owner. A department's own
	// output_approval wins (internal/outputs LeadApproves).
	OutputApproval string `yaml:"output_approval"`
	// ImportStatus is the status assigned to issues imported from GitHub.
	// Empty falls back to the workflow's first status (e.g. "idea").
	ImportStatus string `yaml:"import_status"`
	// AgentModels maps an agent type ("claude", "codex") to the model passed
	// via --model when dispatching. Only used when AgentModelSource is "project".
	AgentModels map[string]string `yaml:"agent_models"`
	// AgentModelSource decides where the model comes from: "project" enforces
	// AgentModels; "global" (the default) passes no --model so the agent uses
	// its own global settings.
	AgentModelSource string `yaml:"agent_model_source"`
	// Telemetry opts this project out of issue-cli usage telemetry when set
	// to false. Nil (unset) means enabled.
	Telemetry *bool `yaml:"telemetry"`

	// TrackerGitDir is the git folder of the project's private tracker repo
	// (privacy.work_files: tracker). Empty means the default,
	// <checkout's parent>/.trackers/<slug>.git.
	TrackerGitDir string `yaml:"tracker_git_dir"`

	// ViewerURL is projects.yaml's top-level viewer_url, copied onto every
	// project; ConfigPath is the absolute path of the projects.yaml it came
	// from. Neither is a per-project key. See viewerstate.BaseURL.
	ViewerURL  string `yaml:"-"`
	ConfigPath string `yaml:"-"`
}

// TelemetryEnabled reports whether issue-cli usage telemetry is on for this
// project (the ISSUE_CLI_TELEMETRY env opt-out is checked separately).
func (p *Project) TelemetryEnabled() bool {
	return p == nil || p.Telemetry == nil || *p.Telemetry
}

// TelemetryRoot is the directory whose .agent-logs/ holds this project's
// telemetry file: WorkDir when configured, otherwise the parent of the issues
// directory (the project root in the usual layout). Returns "" when neither
// can be determined.
func (p *Project) TelemetryRoot() string {
	if p == nil {
		return ""
	}
	if p.WorkDir != "" {
		return p.WorkDir
	}
	if p.IssueDir == "" {
		return ""
	}
	abs, err := filepath.Abs(p.IssueDir)
	if err != nil {
		return ""
	}
	return filepath.Dir(abs)
}

// AgentModel returns the model to enforce for agentType, or "" when the agent
// should fall back to its own global settings.
func (p *Project) AgentModel(agentType string) string {
	if p == nil || p.AgentModelSource != "project" {
		return ""
	}
	return strings.TrimSpace(p.AgentModels[agentType])
}

// LoadWorkflow loads the project's workflow config.
// An explicit project workflow file is the source of truth. If no project workflow
// file exists, it falls back to a local workflow.yaml, and finally to the built-in
// default workflow.
func (p *Project) LoadWorkflow() *WorkflowConfig {
	wf := p.loadWorkflowRaw()
	p.attachRuntime(wf)
	return wf
}

func (p *Project) loadWorkflowRaw() *WorkflowConfig {
	if p.WorkflowFile != "" {
		if custom, err := LoadWorkflow(p.WorkflowFile); err == nil && custom != nil {
			return custom
		}
	}
	if custom, err := LoadWorkflow("workflow.yaml"); err == nil && custom != nil {
		return custom
	}
	return DefaultWorkflow()
}

// WorkflowPath is the file LoadWorkflow reads, made absolute: the
// project's workflow: file, else a local workflow.yaml; "" when it runs on
// the built-in default.
func (p *Project) WorkflowPath() string {
	for _, f := range []string{p.WorkflowFile, "workflow.yaml"} {
		if f == "" {
			continue
		}
		if custom, err := LoadWorkflow(f); err == nil && custom != nil {
			if abs, err := filepath.Abs(f); err == nil {
				return abs
			}
			return f
		}
	}
	return ""
}

// attachRuntime populates IssuesRoot and a LookupIssue resolver so the
// linked_issue_in_status and command_succeeds validators have what they need
// without every caller wiring it themselves.
func (p *Project) attachRuntime(wf *WorkflowConfig) {
	if wf == nil || p == nil {
		return
	}
	wf.IssuesRoot = p.IssueDir
	wf.ProjectRoot = p.Root()
	wf.RepoRoot = p.TelemetryRoot()
	if wf.LookupIssue == nil && p.IssueDir != "" {
		wf.LookupIssue = func(slug string) *Issue {
			issues, err := p.LoadIssues()
			if err != nil {
				return nil
			}
			for _, issue := range issues {
				if issue.Slug == slug {
					return issue
				}
			}
			return nil
		}
	}
	if wf.ChildrenOf == nil && p.IssueDir != "" {
		wf.ChildrenOf = func(slug string) []*Issue {
			issues, err := p.LoadIssues()
			if err != nil {
				return nil
			}
			return EpicChildren(issues, slug)
		}
	}
	if wf.ClosedIssue == nil {
		wf.ClosedIssue = p.IssueClosed
	}
	if wf.DecisionsInForce == nil && p.IssueDir != "" {
		wf.DecisionsInForce = func() (*DecisionIndex, InForceOptions) {
			opts := ProjectInForceOptions(p, time.Now())
			issues, err := p.LoadIssues()
			if err != nil {
				return nil, opts
			}
			return BuildDecisionIndex(issues, nil), opts
		}
	}
}

func (p *Project) LoadWorkflowForSystem(system string) *WorkflowConfig {
	return p.LoadWorkflow().ForSystem(system)
}

// LoadWorkflowForIssue is the workflow issue walks (WorkflowForIssue). When
// its department's file doesn't load it is a config with no statuses and
// LoadErr set, so nothing moves and callers that check LoadErr can say why.
func (p *Project) LoadWorkflowForIssue(issue *Issue) *WorkflowConfig {
	wf, err := p.WorkflowForIssue(issue)
	if err != nil {
		return p.brokenWorkflow(p.DepartmentOf(issue), err)
	}
	return wf
}

// ProjectsConfig is projects.yaml. The top-level keys are machine-wide
// defaults: each fills in the project setting of the same kind wherever a
// project leaves it unset.
type ProjectsConfig struct {
	// Terminal is the terminal: every project without its own gets.
	Terminal string `yaml:"terminal"`
	// LeadTerminal and LeadWindowSession are the lead_terminal: and
	// lead_window_session: every project without its own gets.
	LeadTerminal      string `yaml:"lead_terminal"`
	LeadWindowSession string `yaml:"lead_window_session"`
	// TmuxSessionPerProject gives every project without its own tmux_session
	// one named after its slug, so each project's lead and workers are
	// windows of one session.
	TmuxSessionPerProject bool `yaml:"tmux_session_per_project"`
	// EngineProject is the slug of the project issue-cli bug reports go to
	// (report-bug). Unset, the project with the engine's repo is used.
	EngineProject string `yaml:"engine_project"`
	// ViewerURL is the address the viewer is reached at, used for every
	// link the viewer and issue-cli print (approval hints, Timeline, ...)
	// and for the calls issue-cli makes to it. Unset, issue-cli uses the
	// running viewer's own address (viewer.json), then http://localhost:8080.
	ViewerURL string `yaml:"viewer_url"`
	// AllowedHosts are the Host names the viewer answers to besides
	// loopback (localhost, 127.0.0.1, [::1], *.localhost): a LAN or VPN
	// name it is reached by. Any other Host gets 421 (DNS rebinding).
	AllowedHosts []string `yaml:"allowed_hosts"`
	// Identity is the identity check a public request must pass: a Host
	// that isn't loopback, or a request through a proxy or tunnel. Unset,
	// the viewer refuses every public request (docs/API/security.md).
	Identity *IdentityConfig `yaml:"identity"`
	// TelemetryData is the path to a telemetry collector's data
	// (cmd/telemetry-collector's batches.jsonl or its -data dir), which
	// the viewer's /telemetry page reads. Relative to the config's folder;
	// optional, set by hand, never written.
	TelemetryData string `yaml:"telemetry_data"`
	// GitHubTokenCommand is a shell command that prints a GitHub token;
	// the viewer runs it before gh closes an issue that moved to done and
	// hands gh its output as GH_TOKEN. Unset (the default), gh uses its own
	// login (gh auth login).
	GitHubTokenCommand string `yaml:"github_token_command"`
	// Clean is the nightly clean's settings (issue-cli clean, CleanConfig);
	// nil runs it with the defaults.
	Clean    *CleanConfig `yaml:"clean"`
	Projects []Project    `yaml:"projects"`
}

// IdentityConfig is projects.yaml's identity: block. Cloudflare Access sits
// in front of the public name; the viewer verifies the token it adds and
// answers only the owners.
type IdentityConfig struct {
	CloudflareAccess struct {
		// TeamDomain is <team>.cloudflareaccess.com, the token's issuer.
		TeamDomain string `yaml:"team_domain"`
		// Audience is the Access application's AUD tag.
		Audience string `yaml:"audience"`
		// CertsURL overrides https://<team_domain>/cdn-cgi/access/certs
		// (tests point it at a local server).
		CertsURL string `yaml:"certs_url"`
	} `yaml:"cloudflare_access"`
	// Owners are the emails allowed through; everyone else gets 403.
	Owners []string `yaml:"owners"`
}

func LoadProjects(configPath string) ([]Project, error) {
	cfg, err := LoadProjectsConfig(configPath)
	if err != nil {
		return nil, err
	}
	return cfg.Projects, nil
}

// LoadProjectsConfig reads projects.yaml with its machine-wide keys.
func LoadProjectsConfig(configPath string) (*ProjectsConfig, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("reading config %s: %w", configPath, err)
	}

	var cfg ProjectsConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing config %s: %w", configPath, err)
	}

	viewerURL, err := normalizeViewerURL(cfg.ViewerURL)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", configPath, err)
	}
	cfg.ViewerURL = viewerURL
	absConfig := configPath
	if abs, err := filepath.Abs(configPath); err == nil {
		absConfig = abs
	}
	if td := strings.TrimSpace(cfg.TelemetryData); td != "" && !filepath.IsAbs(td) {
		cfg.TelemetryData = filepath.Join(filepath.Dir(absConfig), td)
	}

	for i := range cfg.Projects {
		p := &cfg.Projects[i]
		p.ViewerURL, p.ConfigPath = cfg.ViewerURL, absConfig
		if p.Slug == "" {
			p.Slug = Slugify(p.Name)
		}
		p.takeProduct()
		if strings.TrimSpace(p.Terminal) == "" {
			p.Terminal = cfg.Terminal
		}
		if strings.TrimSpace(p.LeadTerminal) == "" {
			p.LeadTerminal = cfg.LeadTerminal
		}
		if strings.TrimSpace(p.LeadWindowSession) == "" {
			p.LeadWindowSession = cfg.LeadWindowSession
		}
		if cfg.TmuxSessionPerProject && strings.TrimSpace(p.TmuxSession) == "" {
			p.TmuxSession = sessionSafe(p.Slug)
		}
		switch p.AgentModelSource {
		case "", "global", "project":
		default:
			return nil, fmt.Errorf("project %q: agent_model_source must be \"project\" or \"global\", got %q", p.Name, p.AgentModelSource)
		}
	}

	return &cfg, nil
}

// normalizeViewerURL checks viewer_url is an http(s) URL with a host and
// trims its trailing slash; a path (a reverse-proxy prefix) is kept.
func normalizeViewerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("viewer_url must be an http:// or https:// URL with a host, got %q", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}

// Department is one of a project's departments besides HQ and Product: a
// building on the map and a room in the company. Its work is the issues
// with department: <name> in their frontmatter, or in one of its systems.
type Department struct {
	Name string `yaml:"name"`
	// Color is the department's colour (#RRGGBB); optional.
	Color string `yaml:"color"`
	// Role is a sentence on what the department does; optional.
	Role string `yaml:"role"`
	// Systems are the issue systems whose issues belong to the department.
	Systems []string `yaml:"systems"`
	// Mission is what the department is for, in a sentence; optional.
	Mission string `yaml:"mission"`
	// Prompt is the markdown file (relative to the project root) a lead or
	// agent of the department starts with; optional.
	Prompt string `yaml:"prompt"`
	// Goals are the department's goals / KPIs (internal/goals reads them).
	Goals []Goal `yaml:"goals"`
	// Workflow is the department's own workflow file, relative to the
	// project root (WorkflowFor); unset, it runs on Product's workflow.
	Workflow string `yaml:"workflow"`
	// Connectors are the outside tools only this department's agents may
	// use (connector.go, docs/departments.md#connectors).
	Connectors []Connector `yaml:"connectors"`
	// Partner is the outside program the department hands its work to,
	// read through an adapter (partner.go, docs/departments.md#partners).
	Partner *Partner `yaml:"partner"`
	// Jobs are the department's recurring jobs (internal/jobs reads them).
	Jobs []Job `yaml:"jobs"`
	// Parent is the group (another department's name or key) this
	// department sits under; "" reports straight to HQ. One level only
	// (department_group.go).
	Parent string `yaml:"parent"`
	// Budget is what the department may spend, shown as "x of y" and never
	// enforced (budget.go, docs/departments.md#spend-and-budgets).
	Budget *Budget `yaml:"budget"`
	// Publish is how each channel's finished work goes out: channel →
	// connector (a name in this department or <dept>/<name>). A connector
	// with publish: is the direct route, a per_run: tool: postiz one the
	// Postiz route (internal/directpost, docs/reels.md#direct-publishing).
	Publish map[string]string `yaml:"publish"`
	// Release paces the department's queued outputs: how many go live a
	// day and a week, and when (internal/outputs schedule.go,
	// docs/departments.md#publishing-queue). Unset, outputs publish at once.
	Release *ReleaseSchedule `yaml:"release"`
	// OutputApproval is the department's own output_approval ("owner" or
	// "lead"); unset, it takes the project's.
	OutputApproval string `yaml:"output_approval"`
}

// ReleaseSchedule is a department's release: block, as written; parse it
// with outputs.ParseSchedule.
type ReleaseSchedule struct {
	// PerDay is a day's count: "2", or a range "1-2" drawn per day.
	PerDay string `yaml:"per_day" json:"per_day"`
	// PerWeek caps an ISO week (Monday to Sunday, local time); 0 no cap.
	PerWeek int `yaml:"per_week" json:"per_week,omitempty"`
	// At is the local release time, HH:MM (default 09:00).
	At string `yaml:"at" json:"at,omitempty"`
	// Days are the weekdays that release (mon..sun); empty every day.
	Days []string `yaml:"days" json:"days,omitempty"`
	// Kinds are the output kinds the schedule paces; empty: post. A
	// report or a refreshed page publishes at once.
	Kinds []string `yaml:"kinds" json:"kinds,omitempty"`
	// Budgets are separate limits per kind (or group of kinds), each
	// drawn and capped on its own: a post a day and 1-2 pages a day. Set,
	// PerDay, PerWeek and Kinds above stay empty; At and Days are shared.
	Budgets []ReleaseBudget `yaml:"budgets" json:"budgets,omitempty"`
}

// ReleaseBudget is one entry of release: budgets: the kinds it paces and
// their own day count and week cap.
type ReleaseBudget struct {
	Kinds   []string `yaml:"kinds" json:"kinds"`
	PerDay  string   `yaml:"per_day" json:"per_day"`
	PerWeek int      `yaml:"per_week" json:"per_week,omitempty"`
}

// Job is one recurring job of a department: a schedule and the brief each
// run starts from. See docs/departments.md, "Recurring jobs".
type Job struct {
	ID   string `yaml:"id" json:"id"`
	Name string `yaml:"name" json:"name,omitempty"`
	// Every is day, week or month.
	Every string `yaml:"every" json:"every"`
	// On is the weekday (mon..sun) of a weekly job, the day (1..28 or last)
	// of a monthly one; unused for a daily job.
	On string `yaml:"on" json:"on,omitempty"`
	// At is the local time (HH:MM) the run is due; default 00:00.
	At string `yaml:"at" json:"at,omitempty"`
	// Brief is the markdown file (relative to the project root) a run's
	// issue starts with.
	Brief string `yaml:"brief" json:"brief"`
	// Priority is the run issue's priority; optional.
	Priority string `yaml:"priority" json:"priority,omitempty"`
	// Type is the type of work (the department workflow's types:) a run is
	// created with; optional, default_type when empty.
	Type string `yaml:"type" json:"type,omitempty"`
	// Overlap lets a new run start while the last one is still open.
	Overlap bool `yaml:"overlap" json:"overlap,omitempty"`
	// Since (YYYY-MM-DD) is the job's first day: a period due before it is
	// never due nor missed. Moving it forward skips the periods before.
	Since string `yaml:"since" json:"since,omitempty"`
}

// Connections are projects.yaml's declared connections between boxes (hq,
// product, a department or group key). See docs/departments.md#connections.
type Connections struct {
	// Requests are who may ask whom; once any is declared, a request off
	// these routes is refused.
	Requests []Route `yaml:"requests"`
	// Feeds are whose outputs another box uses; never enforced, only drawn.
	Feeds []Route `yaml:"feeds"`
}

// Route is one declared connection from one box to another.
type Route struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
	// Via is the box that forwards a request (hq, or the asker's group);
	// "" is a straight line. Requests only.
	Via string `yaml:"via"`
	// What is a few words on what passes; optional.
	What string `yaml:"what"`
}

// Company is HQ: the business's mission, the CEO's role prompt and the
// business goals the departments' goals roll up into.
type Company struct {
	Mission string `yaml:"mission"`
	Prompt  string `yaml:"prompt"`
	Goals   []Goal `yaml:"goals"`
	// Connectors is read only for lint to warn about: HQ has none.
	Connectors []Connector `yaml:"connectors"`
	// Jobs are read only so lint can say HQ runs none: jobs belong to a
	// department.
	Jobs []Job `yaml:"jobs"`
	// Budget is the whole project's: everything rolling up into HQ. Shown
	// only, never enforced (budget.go).
	Budget *Budget `yaml:"budget"`
}

// Goal is one goal / KPI of HQ or a department. See docs/departments.md.
type Goal struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Target is the number to reach; nil shows the value without a bar.
	Target *float64 `yaml:"target"`
	// Unit is shown with the value (pct as %); free text otherwise.
	Unit string `yaml:"unit"`
	// Period is week, month, quarter or none (the default): the value shown
	// is the newest of the current period, an older one is stale.
	Period string `yaml:"period"`
	// Direction is up (the default: more is better) or down.
	Direction string `yaml:"direction"`
	// Source is manual (the default: issue-cli goal set) or
	// file:<path>#<metric id>, a JSON file in the metric run format.
	Source string `yaml:"source"`
	// RollsUp is the id of the HQ goal this goal counts towards.
	RollsUp string `yaml:"rolls_up"`
}

// ProductName is the name of the department every project has that holds
// today's software work.
const ProductName = "Product"

// takeProduct moves the departments: entry named Product to p.Product.
func (p *Project) takeProduct() {
	var rest []Department
	for i := range p.Departments {
		if strings.EqualFold(strings.TrimSpace(p.Departments[i].Name), ProductName) && p.Product == nil {
			d := p.Departments[i]
			p.Product = &d
			continue
		}
		rest = append(rest, p.Departments[i])
	}
	p.Departments = rest
}

// Root is the project's folder: workdir, else the issues folder's parent.
func (p *Project) Root() string {
	if p.WorkDir != "" {
		return p.WorkDir
	}
	if abs, err := filepath.Abs(p.IssueDir); err == nil {
		return filepath.Dir(abs)
	}
	return filepath.Dir(p.IssueDir)
}

// DepartmentOf is the name of the department an issue belongs to: its
// department: field, else the department that lists its system; "" is
// Product (every issue that belongs nowhere else).
func (p *Project) DepartmentOf(issue *Issue) string {
	if name := strings.TrimSpace(issue.Field("department")); name != "" {
		for _, d := range p.Departments {
			if strings.EqualFold(d.Name, name) {
				return d.Name
			}
		}
	}
	for _, d := range p.Departments {
		for _, sys := range d.Systems {
			if strings.EqualFold(strings.TrimSpace(sys), strings.TrimSpace(issue.System)) && issue.System != "" {
				return d.Name
			}
		}
	}
	return ""
}

// Weight is StartWeight, 1 when unset or below 1.
func (p *Project) Weight() int {
	if p == nil || p.StartWeight < 1 {
		return 1
	}
	return p.StartWeight
}
