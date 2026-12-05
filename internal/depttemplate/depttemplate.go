// Package depttemplate is the library of department templates bundled in
// cmd/issue-cli/templates/departments: a department's workflow file, role
// prompt and goals skeleton, installed into a project by `issue-cli
// department add` (Plan, Apply) and taken out again by `department remove`
// (RemoveEntry). The viewer's Updates tab offers the templates a project
// hasn't installed. See docs/departments.md#templates.
package depttemplate

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
	"github.com/kacperwerema/dark-factory/internal/jobs"
	"github.com/kacperwerema/dark-factory/internal/partner"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
	"gopkg.in/yaml.v3"
)

const templatesDir = "departments"

// Template is one bundled department template: departments/<key>/
// department.yaml and its role.md.
type Template struct {
	// Key is the template's folder name: what `department add` takes.
	Key         string         `yaml:"-" json:"key"`
	Name        string         `yaml:"name" json:"name"`
	Description string         `yaml:"description" json:"description"`
	Color       string         `yaml:"color" json:"color,omitempty"`
	Role        string         `yaml:"role" json:"role,omitempty"`
	Mission     string         `yaml:"mission" json:"mission,omitempty"`
	Systems     []string       `yaml:"systems" json:"systems,omitempty"`
	Workflow    string         `yaml:"workflow" json:"workflow"`
	Goals       []tracker.Goal `yaml:"goals" json:"-"`
	// Jobs are the department's recurring jobs, off until the owner turns
	// a standing start on. Each brief: is a file in the template's folder
	// (jobs/<id>.md), installed as departments/<key>/jobs/<id>.md.
	Jobs []tracker.Job `yaml:"jobs" json:"jobs,omitempty"`
	// Group marks a group template: it installs the group, then each of
	// Children (template keys) under it with parent: <group>. A group may
	// have no workflow: (its own issues then run on Product's); GTM's runs
	// the planning workflow (its weekly plan).
	Group    bool     `yaml:"group" json:"group,omitempty"`
	Children []string `yaml:"children" json:"children,omitempty"`
	// Optional are a group's departments that can join it later (template
	// keys): not installed with the group, named after its add, and a
	// department added beside the group without --parent hears it can go
	// under it.
	Optional []string `yaml:"optional" json:"optional,omitempty"`
	// Connections are the handoffs the department usually has, by box key
	// (the template's own department is its name's key): printed by
	// department add for the owner to declare under connections: in
	// projects.yaml, never written there (declaring any requests: makes
	// routing refuse every route not declared).
	Connections *tracker.Connections `yaml:"connections" json:"connections,omitempty"`
	// Partner is the outside program the department drives (Video's
	// OpenMontage): installed by the user, never by the engine. The entry
	// records its name, adapter, path and pinned commit only.
	Partner *TemplatePartner `yaml:"partner" json:"partner,omitempty"`
	// Connectors are the department's outside tools, config only: secrets
	// are references, every value the owner's. {{path}} in a command or
	// check is the partner's checkout.
	Connectors []tracker.Connector `yaml:"connectors" json:"connectors,omitempty"`
	// ConnectorExamples is a file in the template's folder holding a
	// connectors: list the department can use but doesn't get: department
	// add writes it into the entry commented out, for the owner to
	// uncomment (Marketing's openseo rankings source). Nothing in it runs or
	// costs anything until then.
	ConnectorExamples string `yaml:"connector_examples" json:"-"`
	// Install is a file in the template's folder: the steps department add
	// prints (and never runs) to install the partner, with {{path}},
	// {{commit}} and {{repo}} filled in.
	Install string `yaml:"install" json:"-"`
	// PartnerSlots are the partners catalog's slots this department fills
	// (analytics, email, …): department add names the catalog's rows for
	// them, and installs none (partner.Catalog, issue-cli department
	// partners).
	PartnerSlots []string `yaml:"partner_slots" json:"partner_slots,omitempty"`
	// Files are starter files in the template's folder the owner edits
	// (Marketing's subreddits.md), each installed as
	// departments/<key>/<file> like role.md, never overwriting one: a plain
	// file name, not role.md and not under jobs/.
	Files []string `yaml:"files" json:"files,omitempty"`
	// FileTexts are the Files' contents, by file name.
	FileTexts map[string][]byte `yaml:"-" json:"-"`
	// RolePrompt is role.md's content.
	RolePrompt []byte `yaml:"-" json:"-"`
	// ExamplesText is the connector_examples: file's content.
	ExamplesText []byte `yaml:"-" json:"-"`
	// JobBriefs are the jobs' brief files' content, by job id.
	JobBriefs map[string][]byte `yaml:"-" json:"-"`
	// InstallText is the Install file's content.
	InstallText []byte `yaml:"-" json:"-"`
}

// TemplatePartner is a template's partner: block: tracker.Partner's
// fields, plus where the user clones it from.
type TemplatePartner struct {
	Name    string `yaml:"name" json:"name"`
	Adapter string `yaml:"adapter" json:"adapter"`
	// Path is the default checkout path; department add --partner-path
	// picks another.
	Path   string `yaml:"path" json:"path"`
	Commit string `yaml:"commit" json:"commit"`
	// Repo is the clone URL the install steps name; not recorded.
	Repo string `yaml:"repo" json:"repo,omitempty"`
}

// List is every bundled template, by key: departments, then groups.
func List() []*Template {
	entries, err := fs.ReadDir(templates.FS, templatesDir)
	if err != nil {
		return nil
	}
	var out []*Template
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if t, err := Load(e.Name()); err == nil {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return !out[i].Group
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// Keys are the bundled templates' keys.
func Keys() []string {
	var out []string
	for _, t := range List() {
		out = append(out, t.Key)
	}
	return out
}

// Load reads template key. Its department.yaml is decoded strictly: a key
// the loader doesn't know is an error (connectors: come with
// factory/department-connectors). Every job must parse and have its brief.
func Load(key string) (*Template, error) {
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" || strings.ContainsAny(key, "/\\.") {
		return nil, fmt.Errorf("no department template %q", key)
	}
	raw, err := fs.ReadFile(templates.FS, path.Join(templatesDir, key, "department.yaml"))
	if err != nil {
		return nil, fmt.Errorf("no department template %q", key)
	}
	t := &Template{Key: key}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(t); err != nil {
		return nil, fmt.Errorf("department template %s: %w", key, err)
	}
	if strings.TrimSpace(t.Name) == "" {
		return nil, fmt.Errorf("department template %s: no name", key)
	}
	// A group may have no workflow file: its own issues run on Product's.
	if !t.Group || t.Workflow != "" {
		if _, err := workflowupgrade.ReadTemplate(t.Workflow); err != nil {
			return nil, fmt.Errorf("department template %s: workflow %q is not a bundled workflow template", key, t.Workflow)
		}
	}
	if len(t.Children) > 0 && !t.Group {
		return nil, fmt.Errorf("department template %s: children: needs group: true", key)
	}
	for _, c := range t.Children {
		ct, err := Load(c)
		switch {
		case err != nil:
			return nil, fmt.Errorf("department template %s: child %s: %w", key, c, err)
		case ct.Group:
			return nil, fmt.Errorf("department template %s: child %s is a group: groups are one level", key, c)
		}
	}
	if len(t.Optional) > 0 && !t.Group {
		return nil, fmt.Errorf("department template %s: optional: needs group: true", key)
	}
	for _, c := range t.Optional {
		if slices.Contains(t.Children, c) {
			return nil, fmt.Errorf("department template %s: %s is in both children: and optional:", key, c)
		}
		ct, err := Load(c)
		switch {
		case err != nil:
			return nil, fmt.Errorf("department template %s: optional %s: %w", key, c, err)
		case ct.Group:
			return nil, fmt.Errorf("department template %s: optional %s is a group: groups are one level", key, c)
		}
	}
	if err := t.checkConnections(); err != nil {
		return nil, err
	}
	if err := checkPartnerSlots(key, t.PartnerSlots); err != nil {
		return nil, err
	}
	if t.RolePrompt, err = fs.ReadFile(templates.FS, path.Join(templatesDir, key, "role.md")); err != nil {
		return nil, fmt.Errorf("department template %s: no role.md", key)
	}
	if err := t.loadPartner(); err != nil {
		return nil, err
	}
	if err := t.loadExamples(); err != nil {
		return nil, err
	}
	if err := t.loadFiles(); err != nil {
		return nil, err
	}
	t.JobBriefs = map[string][]byte{}
	for _, j := range t.Jobs {
		if _, err := jobs.Parse(j); err != nil {
			return nil, fmt.Errorf("department template %s: job %s: %w", key, j.ID, err)
		}
		brief, err := fs.ReadFile(templates.FS, path.Join(templatesDir, key, j.Brief))
		if err != nil || strings.TrimSpace(j.ID) == "" {
			return nil, fmt.Errorf("department template %s: job %q: no brief %s", key, j.ID, j.Brief)
		}
		t.JobBriefs[j.ID] = brief
	}
	return t, nil
}

// fileNameRe is what a template's files: entry may be: one plain file name.
var fileNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// loadFiles reads the files: entries, each a plain file name in the
// template's folder, once, never role.md.
func (t *Template) loadFiles() error {
	t.FileTexts = map[string][]byte{}
	for _, f := range t.Files {
		switch {
		case !fileNameRe.MatchString(f) || strings.Contains(f, ".."):
			return fmt.Errorf("department template %s: files: %q is not a plain file name in the template's folder", t.Key, f)
		case f == "role.md":
			return fmt.Errorf("department template %s: files: role.md is installed already", t.Key)
		case t.FileTexts[f] != nil:
			return fmt.Errorf("department template %s: files: %s twice", t.Key, f)
		}
		data, err := fs.ReadFile(templates.FS, path.Join(templatesDir, t.Key, f))
		if err != nil {
			return fmt.Errorf("department template %s: files: no %s in the template's folder", t.Key, f)
		}
		t.FileTexts[f] = data
	}
	return nil
}

// checkPartnerSlots: each slot is one of the partners catalog's, once.
func checkPartnerSlots(key string, slots []string) error {
	for i, s := range slots {
		if !slices.Contains(partner.Slots, s) {
			return fmt.Errorf("department template %s: partner_slots: %q is not a slot of the partners catalog (%s)", key, s, strings.Join(partner.Slots, ", "))
		}
		if slices.Contains(slots[:i], s) {
			return fmt.Errorf("department template %s: partner_slots: %s twice", key, s)
		}
	}
	return nil
}

// checkConnections: every route has both ends, by box key, and one of them
// is the template's own department; via: is for requests only.
func (t *Template) checkConnections() error {
	if t.Connections == nil {
		return nil
	}
	own := tracker.DepartmentKey(t.Name)
	check := func(kind string, rs []tracker.Route) error {
		for _, r := range rs {
			from, to := strings.TrimSpace(r.From), strings.TrimSpace(r.To)
			switch {
			case from == "" || to == "" || from == to:
				return fmt.Errorf("department template %s: connections %s: a route needs from: and to:, two boxes", t.Key, kind)
			case from != own && to != own:
				return fmt.Errorf("department template %s: connections %s: %s → %s doesn't touch %s", t.Key, kind, from, to, own)
			case kind == "feeds" && strings.TrimSpace(r.Via) != "":
				return fmt.Errorf("department template %s: connections feeds: via: is for requests only", t.Key)
			}
		}
		return nil
	}
	if err := check("requests", t.Connections.Requests); err != nil {
		return err
	}
	return check("feeds", t.Connections.Feeds)
}

// loadExamples reads the connector_examples: file and checks it is a
// connectors: list of named connectors of a known kind. It is decoded
// loosely: the example may name a field newer than this build.
func (t *Template) loadExamples() error {
	if t.ConnectorExamples == "" {
		return nil
	}
	if len(t.Goals) == 0 && len(t.Jobs) == 0 && t.Partner == nil && len(t.Connectors) == 0 {
		return fmt.Errorf("department template %s: connector_examples: is written before the entry's goals:, jobs:, partner: or connectors:, and it has none", t.Key)
	}
	raw, err := fs.ReadFile(templates.FS, path.Join(templatesDir, t.Key, t.ConnectorExamples))
	if err != nil {
		return fmt.Errorf("department template %s: no connector_examples file %s", t.Key, t.ConnectorExamples)
	}
	var ex struct {
		Connectors []tracker.Connector `yaml:"connectors"`
	}
	if err := yaml.Unmarshal(raw, &ex); err != nil {
		return fmt.Errorf("department template %s: connector_examples %s: %w", t.Key, t.ConnectorExamples, err)
	}
	if len(ex.Connectors) == 0 {
		return fmt.Errorf("department template %s: connector_examples %s has no connectors:", t.Key, t.ConnectorExamples)
	}
	for _, c := range ex.Connectors {
		if !tracker.ConnectorNameRe.MatchString(c.Name) || !slices.Contains(tracker.ConnectorKinds, c.Kind) {
			return fmt.Errorf("department template %s: connector_examples %s: connector %q needs a name and kind %s", t.Key, t.ConnectorExamples, c.Name, strings.Join(tracker.ConnectorKinds, ", "))
		}
		if slices.ContainsFunc(t.Connectors, func(o tracker.Connector) bool { return o.Name == c.Name }) {
			return fmt.Errorf("department template %s: connector_examples %s: %s is also in connectors:", t.Key, t.ConnectorExamples, c.Name)
		}
	}
	t.ExamplesText = raw
	return nil
}

// loadPartner checks the partner:, connectors: and install: a template
// carries, and reads the install file.
func (t *Template) loadPartner() error {
	if pt := t.Partner; pt != nil {
		if _, err := partner.For(tracker.Partner{Name: pt.Name, Adapter: pt.Adapter}); err != nil {
			return fmt.Errorf("department template %s: %w", t.Key, err)
		}
		if strings.TrimSpace(pt.Path) == "" || strings.TrimSpace(pt.Commit) == "" {
			return fmt.Errorf("department template %s: partner: needs a default path: and a pinned commit:", t.Key)
		}
	}
	for _, c := range t.Connectors {
		if !tracker.ConnectorNameRe.MatchString(c.Name) {
			return fmt.Errorf("department template %s: connector name %q", t.Key, c.Name)
		}
		if !slices.Contains(tracker.ConnectorKinds, c.Kind) {
			return fmt.Errorf("department template %s: connector %s: kind %q (one of %s)", t.Key, c.Name, c.Kind, strings.Join(tracker.ConnectorKinds, ", "))
		}
		if t.Partner == nil && (strings.Contains(c.Command, "{{path}}") || strings.Contains(c.Check, "{{path}}")) {
			return fmt.Errorf("department template %s: connector %s names {{path}} but the template has no partner:", t.Key, c.Name)
		}
	}
	if t.Install == "" {
		return nil
	}
	if t.Partner == nil {
		return fmt.Errorf("department template %s: install: is the partner's steps, and there is no partner:", t.Key)
	}
	raw, err := fs.ReadFile(templates.FS, path.Join(templatesDir, t.Key, t.Install))
	if err != nil {
		return fmt.Errorf("department template %s: no install file %s", t.Key, t.Install)
	}
	t.InstallText = raw
	return nil
}

// InstalledAs is proj's department installed from t, nil when there is
// none: one by t's name (any case), or one whose workflow file is stamped
// with t's workflow (installed under another name, which --name allowed
// before a template installed once).
func (t *Template) InstalledAs(proj *tracker.Project) *tracker.Department {
	if d := proj.DepartmentByKey(t.Name); d != nil {
		return d
	}
	// A group is found by its name only: another group may run the same
	// workflow template (planning).
	if t.Workflow == "" || t.Group {
		return nil
	}
	for i := range proj.Departments {
		d := &proj.Departments[i]
		if d.Workflow == "" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(proj.Root(), filepath.FromSlash(d.Workflow)))
		if err != nil {
			continue
		}
		if name, _, ok := workflowupgrade.ParseStamp(workflowupgrade.ReadStamp(raw)); ok && name == t.Workflow {
			return d
		}
	}
	return nil
}

// Installed reports whether proj has a department installed from t.
func (t *Template) Installed(proj *tracker.Project) bool {
	return t.InstalledAs(proj) != nil
}

// InstalledError is NewPlan's refusal of a template proj already has: a
// template installs once, under its own name.
type InstalledError struct {
	Template *Template
	Dept     *tracker.Department
	Project  *tracker.Project
}

func (e *InstalledError) Error() string {
	as := ""
	if !strings.EqualFold(e.Dept.Name, e.Template.Name) {
		as = " as " + e.Dept.Name
	}
	return fmt.Sprintf("%s is already a department of %s%s (%s): a template installs once. To add it again, remove it first: %s",
		e.Template.Name, e.Project.Name, as, e.Project.ConfigPath,
		tracker.InjectProject(e.Project, "issue-cli department remove "+tracker.DepartmentKey(e.Dept.Name)))
}

// entry is a departments: item as projects.yaml spells it.
type entry struct {
	Name     string      `yaml:"name"`
	Parent   string      `yaml:"parent,omitempty"`
	Color    string      `yaml:"color,omitempty"`
	Role     string      `yaml:"role,omitempty"`
	Mission  string      `yaml:"mission,omitempty"`
	Systems  []string    `yaml:"systems,flow,omitempty"`
	Prompt   string      `yaml:"prompt,omitempty"`
	Workflow string      `yaml:"workflow,omitempty"`
	Goals    []entryGoal `yaml:"goals,omitempty"`
	Jobs     []entryJob  `yaml:"jobs,omitempty"`
	// Partner and Connectors come last: the outside program and tools.
	Partner    *entryPartner    `yaml:"partner,omitempty"`
	Connectors []entryConnector `yaml:"connectors,omitempty"`
}

// entryPartner is what the entry records of a partner: never more than
// its name, adapter, the path the user chose and the pinned commit.
type entryPartner struct {
	Name    string `yaml:"name,omitempty"`
	Adapter string `yaml:"adapter"`
	Path    string `yaml:"path"`
	Commit  string `yaml:"commit,omitempty"`
}

type entryConnector struct {
	Name     string            `yaml:"name"`
	Kind     string            `yaml:"kind"`
	Command  string            `yaml:"command,omitempty"`
	Args     []string          `yaml:"args,omitempty"`
	URL      string            `yaml:"url,omitempty"`
	Headers  map[string]string `yaml:"headers,omitempty"`
	Secrets  map[string]string `yaml:"secrets,omitempty"`
	Optional []string          `yaml:"optional,flow,omitempty"`
	Check    string            `yaml:"check,omitempty"`
	Sends    bool              `yaml:"sends,omitempty"`
	Spend    *entrySpend       `yaml:"spend,omitempty"`
	Note     string            `yaml:"note,omitempty"`
}

// entrySpend is a metered connector's spend: block. A template carries no
// cap: (the owner's number), so it isn't written until there is one.
type entrySpend struct {
	Meter  string   `yaml:"meter"`
	Field  string   `yaml:"field,omitempty"`
	Unit   string   `yaml:"unit,omitempty"`
	Cap    float64  `yaml:"cap,omitempty"`
	Free   []string `yaml:"free,flow,omitempty"`
	Refuse []string `yaml:"refuse,flow,omitempty"`
}

type entryJob struct {
	ID       string `yaml:"id"`
	Name     string `yaml:"name,omitempty"`
	Every    string `yaml:"every"`
	On       string `yaml:"on,omitempty"`
	At       string `yaml:"at,omitempty"`
	Brief    string `yaml:"brief"`
	Priority string `yaml:"priority,omitempty"`
	Type     string `yaml:"type,omitempty"`
	Overlap  bool   `yaml:"overlap,omitempty"`
}

type entryGoal struct {
	ID        string   `yaml:"id"`
	Name      string   `yaml:"name,omitempty"`
	Target    *float64 `yaml:"target,omitempty"`
	Unit      string   `yaml:"unit,omitempty"`
	Period    string   `yaml:"period,omitempty"`
	Direction string   `yaml:"direction,omitempty"`
	Source    string   `yaml:"source,omitempty"`
	RollsUp   string   `yaml:"rolls_up,omitempty"`
}

// renderEntry is the department's departments: item, starting "- name:",
// indented by two spaces per level. briefs are the jobs' installed brief
// paths, by job id.
// mission and own are the project's own mission and goals ("" and nil:
// the template's, marked as samples).
func renderEntry(t *Template, name, parent, workflow, prompt string, briefs map[string]string, pt *tracker.Partner, root, mission string, own []tracker.Goal) (string, error) {
	sampleMission, sampleGoals := mission == "", own == nil
	if sampleMission {
		mission = t.Mission
	}
	gs := own
	if sampleGoals {
		gs = t.Goals
	}
	e := entry{Name: name, Parent: parent, Color: t.Color, Role: t.Role, Mission: mission, Systems: t.Systems, Prompt: prompt, Workflow: workflow}
	for _, g := range gs {
		e.Goals = append(e.Goals, entryGoal{ID: g.ID, Name: g.Name, Target: g.Target, Unit: g.Unit, Period: g.Period, Direction: g.Direction, Source: g.Source, RollsUp: g.RollsUp})
	}
	for _, j := range t.Jobs {
		e.Jobs = append(e.Jobs, entryJob{ID: j.ID, Name: j.Name, Every: j.Every, On: j.On, At: j.At, Brief: briefs[j.ID], Priority: j.Priority, Type: j.Type, Overlap: j.Overlap})
	}
	dir := ""
	if pt != nil {
		e.Partner = &entryPartner{Name: pt.Name, Adapter: pt.Adapter, Path: pt.Path, Commit: pt.Commit}
		dir = pt.Dir(root)
	}
	for _, c := range t.Connectors {
		fill := func(s string) string { return strings.ReplaceAll(s, "{{path}}", dir) }
		ec := entryConnector{Name: c.Name, Kind: c.Kind, Command: fill(c.Command), URL: c.URL, Headers: c.Headers, Secrets: c.Secrets, Optional: c.Optional, Check: fill(c.Check), Sends: c.Sends, Note: c.Note}
		for _, a := range c.Args {
			ec.Args = append(ec.Args, fill(a))
		}
		if sp := c.Spend; sp != nil {
			ec.Spend = &entrySpend{Meter: sp.Meter, Field: sp.Field, Unit: sp.Unit, Cap: sp.Cap, Free: sp.Free, Refuse: sp.Refuse}
		}
		e.Connectors = append(e.Connectors, ec)
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode([]entry{e}); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return withExamples(markSamples(b.String(), sampleMission && mission != "", sampleGoals), t.ExamplesText), nil
}

// withExamples writes examples into the rendered entry, every line
// commented, right before its goals:, jobs:, partner: or connectors: key:
// inside the item, so adding another department after it or removing it
// (both by the item's last line) keeps the comments with the entry.
func withExamples(item string, examples []byte) string {
	if len(bytes.TrimSpace(examples)) == 0 {
		return item
	}
	var block strings.Builder
	for _, l := range strings.Split(strings.TrimRight(string(examples), "\n"), "\n") {
		if strings.TrimSpace(l) == "" {
			block.WriteString("  #\n")
			continue
		}
		block.WriteString("  # " + l + "\n")
	}
	lines := strings.SplitAfter(item, "\n")
	for i, l := range lines {
		for _, k := range []string{"goals:", "jobs:", "partner:", "connectors:"} {
			if strings.HasPrefix(l, "  "+k) {
				return strings.Join(lines[:i], "") + block.String() + strings.Join(lines[i:], "")
			}
		}
	}
	return item
}

// chainNames is group g and the groups above it, "Outbound → GTM".
func chainNames(g *tracker.Department, above []*tracker.Department) string {
	names := []string{g.Name}
	for _, a := range above {
		names = append(names, a.Name)
	}
	return strings.Join(names, " → ")
}

// fillPartner is an install file with {{path}} (the checkout, absolute),
// {{commit}} and {{repo}} filled in.
func fillPartner(text string, pt *TemplatePartner, dir string) string {
	return strings.NewReplacer("{{path}}", dir, "{{commit}}", pt.Commit, "{{repo}}", pt.Repo).Replace(text)
}
