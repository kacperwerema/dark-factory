package depttemplate

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
	"gopkg.in/yaml.v3"
)

// File states in a plan.
const (
	FileWrite = "write" // missing: Apply writes it
	FileSame  = "same"  // already there with the template's content
	FileKeep  = "keep"  // already there and different: kept as it is
)

// FileAction is one file a plan writes or leaves alone.
type FileAction struct {
	// Path is relative to the project root, with forward slashes.
	Path  string `json:"path"`
	State string `json:"state"`
	abs   string
	data  []byte
}

// Plan is what installing a template into a project does.
type Plan struct {
	Template *Template    `json:"template"`
	Name     string       `json:"name"`
	Key      string       `json:"key"`
	Root     string       `json:"root"`
	Config   string       `json:"config"`
	Files    []FileAction `json:"files"`
	// Entry is the departments: item added to the project in projects.yaml.
	Entry string `json:"entry"`
	// Parent is the group the department goes under ("" when none).
	Parent string `json:"parent,omitempty"`
	// Children are a group's departments to install with it; Reparent the
	// ones already in projects.yaml with no parent:, which get parent:
	// <group>; Notes say what is left as it is.
	Children []*Plan  `json:"children,omitempty"`
	Reparent []string `json:"reparent,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	// PartnerPath is the partner's checkout path the entry records ("" for
	// a template without a partner); Install is the steps to install it
	// there, printed and never run.
	PartnerPath string `json:"partner_path,omitempty"`
	Install     string `json:"install,omitempty"`
	// Connections is the template's handoffs as projects.yaml spells them
	// under connections: ("" for none): printed for the owner to declare,
	// never written.
	Connections string `json:"connections,omitempty"`
	// Optional are the group's departments that can join it later and
	// aren't in the project yet: "Sales (issue-cli department add
	// sales-b2c --parent gtm)".
	Optional []OptionalChild `json:"optional,omitempty"`
	// Samples is what the entry keeps of the template's samples: "mission"
	// and "goals", for the owner to set (department update --mission/--goal).
	Samples []string `json:"samples,omitempty"`
}

// OptionalChild is a department that can join a group later.
type OptionalChild struct {
	Template string `json:"template"`
	Name     string `json:"name"`
}

// Options are NewPlanWith's choices.
type Options struct {
	// Parent is the group the department goes under ("" for none).
	Parent string
	// PartnerPath is where the user installs the template's partner (""
	// for the template's default).
	PartnerPath string
	// Mission and Goals are the project's own, for the template's
	// department (not a group's children): "" and nil keep the template's
	// samples, marked (SampleMarker). Given goals are the entry's goals,
	// in their order.
	Mission string
	Goals   []tracker.Goal
}

// NewPlan plans installing t into proj under t's own name. It refuses HQ,
// Product and a template proj already has (*InstalledError). A group
// template's plan carries its children's.
func NewPlan(proj *tracker.Project, t *Template) (*Plan, error) {
	return NewPlanUnder(proj, t, "")
}

// NewPlanUnder is NewPlan with the department under group parent (a
// department proj has, "" for none). A group may go under a group too,
// while its departments stay within tracker.MaxGroupDepth.
func NewPlanUnder(proj *tracker.Project, t *Template, parent string) (*Plan, error) {
	return NewPlanWith(proj, t, Options{Parent: parent})
}

// NewPlanWith is NewPlanUnder with the partner's path chosen too.
func NewPlanWith(proj *tracker.Project, t *Template, opts Options) (*Plan, error) {
	parent := opts.Parent
	if d := t.InstalledAs(proj); d != nil {
		return nil, &InstalledError{Template: t, Dept: d, Project: proj}
	}
	if parent = strings.TrimSpace(parent); parent != "" {
		g := proj.DepartmentByKey(parent)
		switch {
		case tracker.DepartmentKey(parent) == "hq" || tracker.DepartmentKey(parent) == strings.ToLower(tracker.ProductName):
			return nil, fmt.Errorf("%s is built in and never a group; groups: %s", parent, groupNames(proj))
		case g == nil:
			return nil, fmt.Errorf("no department %q to put it under; groups: %s", parent, groupNames(proj))
		}
		// Groups nest, at most tracker.MaxGroupDepth groups above a
		// department (factory/nested-groups-…#D-1).
		above, problem := proj.ParentChain(g.Name)
		if problem != "" {
			return nil, fmt.Errorf("%s's own parent: chain is broken (issue-cli health lint --check departments says why); fix it first", g.Name)
		}
		depth := len(above) + 1 // groups above the new department
		if t.Group {
			depth++ // its departments sit one deeper
		}
		if depth > tracker.MaxGroupDepth {
			where := "the department"
			if t.Group {
				where = t.Name + "'s departments"
			}
			return nil, fmt.Errorf("under %s, %s would sit %d groups deep: groups nest at most %d deep; put it under a group higher up (%s)", g.Name, where, depth, tracker.MaxGroupDepth, chainNames(g, above))
		}
		parent = tracker.DepartmentKey(g.Name)
	}
	if strings.ContainsAny(opts.Mission, "\n\r") {
		return nil, fmt.Errorf("--mission: one line of text")
	}
	seenGoal := map[string]bool{}
	for _, g := range opts.Goals {
		if seenGoal[strings.ToLower(g.ID)] {
			return nil, fmt.Errorf("--goal %s is given twice", g.ID)
		}
		seenGoal[strings.ToLower(g.ID)] = true
	}
	p, err := newPlan(proj, t, parent, opts.PartnerPath, strings.TrimSpace(opts.Mission), opts.Goals)
	if err != nil {
		return nil, err
	}
	if !t.Group {
		if parent == "" {
			p.Notes = append(p.Notes, groupsTaking(proj, t)...)
		}
		return p, nil
	}
	for _, c := range t.Optional {
		ct, err := Load(c)
		if err != nil {
			return nil, err
		}
		if !ct.Installed(proj) {
			p.Optional = append(p.Optional, OptionalChild{Template: ct.Key, Name: ct.Name})
		}
	}
	for _, c := range t.Children {
		ct, err := Load(c)
		if err != nil {
			return nil, err
		}
		if d := ct.InstalledAs(proj); d != nil {
			switch have := strings.TrimSpace(d.Parent); {
			case have == "":
				p.Reparent = append(p.Reparent, d.Name)
			case tracker.DepartmentKey(have) != p.Key:
				p.Notes = append(p.Notes, fmt.Sprintf("%s is already under %s: left there (change its parent: to move it)", d.Name, have))
			default:
				p.Notes = append(p.Notes, fmt.Sprintf("%s is already under %s", d.Name, p.Name))
			}
			continue
		}
		cp, err := newPlan(proj, ct, p.Key, "", "", nil)
		if err != nil {
			return nil, fmt.Errorf("child %s: %w", c, err)
		}
		p.Children = append(p.Children, cp)
	}
	return p, nil
}

// groupsTaking are notes for t added with no parent: each installed group
// whose template lists t as an optional child, and how to put it there.
func groupsTaking(proj *tracker.Project, t *Template) []string {
	var out []string
	for _, g := range List() {
		if !g.Group || !slices.Contains(g.Optional, t.Key) {
			continue
		}
		d := g.InstalledAs(proj)
		if d == nil {
			continue
		}
		key := tracker.DepartmentKey(d.Name)
		out = append(out, fmt.Sprintf("%s is a group here and takes %s: add --parent %s to put it under %s (%s)", d.Name, t.Name, key, d.Name,
			tracker.InjectProject(proj, "issue-cli department add "+t.Key+" --parent "+key)))
	}
	return out
}

// groupNames lists proj's groups for an error, "none yet" without one.
func groupNames(proj *tracker.Project) string {
	var out []string
	for _, g := range proj.Groups() {
		out = append(out, tracker.DepartmentKey(g.Name))
	}
	if len(out) == 0 {
		return "none yet (add one: issue-cli department add gtm)"
	}
	return strings.Join(out, ", ")
}

func newPlan(proj *tracker.Project, t *Template, parent, partnerPath, mission string, own []tracker.Goal) (*Plan, error) {
	name := t.Name
	key := tracker.DepartmentKey(name)
	switch {
	case key == "":
		return nil, fmt.Errorf("department name %q has no letters or digits", name)
	case key == "hq" || key == strings.ToLower(tracker.ProductName):
		return nil, fmt.Errorf("%s is built in: every project has HQ and Product (Product runs the development workflow). Give its mission, prompt and goals in projects.yaml (docs/departments.md)", name)
	}
	if proj.ConfigPath == "" {
		return nil, fmt.Errorf("this project has no projects.yaml entry to add the department to; run with --project <name> and a projects config")
	}
	p := &Plan{Template: t, Name: name, Key: key, Root: proj.Root(), Config: proj.ConfigPath, Parent: parent}
	workflowRel := "workflows/" + key + ".yaml"
	promptRel := "departments/" + key + "/role.md"
	files := []struct {
		rel  string
		data []byte
	}{{promptRel, t.RolePrompt}}
	if t.Workflow == "" {
		workflowRel = ""
	} else {
		wf, err := workflowupgrade.ReadTemplate(t.Workflow)
		if err != nil {
			return nil, err
		}
		files = append([]struct {
			rel  string
			data []byte
		}{{workflowRel, wf}}, files...)
	}
	for _, f := range t.Files {
		files = append(files, struct {
			rel  string
			data []byte
		}{"departments/" + key + "/" + f, t.FileTexts[f]})
	}
	briefs := map[string]string{}
	for _, j := range t.Jobs {
		briefs[j.ID] = "departments/" + key + "/jobs/" + j.ID + ".md"
		files = append(files, struct {
			rel  string
			data []byte
		}{briefs[j.ID], t.JobBriefs[j.ID]})
	}
	for _, f := range files {
		a := FileAction{Path: f.rel, abs: filepath.Join(p.Root, filepath.FromSlash(f.rel)), data: f.data, State: FileWrite}
		if have, err := os.ReadFile(a.abs); err == nil {
			a.State = FileKeep
			if bytes.Equal(have, f.data) {
				a.State = FileSame
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("reading %s: %w", a.abs, err)
		}
		p.Files = append(p.Files, a)
	}
	var pt *tracker.Partner
	if t.Partner != nil {
		if partnerPath = strings.TrimSpace(partnerPath); partnerPath == "" {
			partnerPath = t.Partner.Path
		}
		pt = &tracker.Partner{Name: t.Partner.Name, Adapter: t.Partner.Adapter, Path: partnerPath, Commit: t.Partner.Commit}
		p.PartnerPath = partnerPath
		p.Install = fillPartner(string(t.InstallText), t.Partner, pt.Dir(p.Root))
	} else if strings.TrimSpace(partnerPath) != "" {
		return nil, fmt.Errorf("template %s has no partner: --partner-path is only for a template with one", t.Key)
	}
	if mission == "" && t.Mission != "" {
		p.Samples = append(p.Samples, "mission")
	}
	if own == nil && len(t.Goals) > 0 {
		p.Samples = append(p.Samples, "goals")
	}
	entry, err := renderEntry(t, name, parent, workflowRel, promptRel, briefs, pt, p.Root, mission, own)
	if err != nil {
		return nil, err
	}
	p.Entry = entry
	if p.Connections, err = renderConnections(proj, t.Connections); err != nil {
		return nil, err
	}
	return p, nil
}

// route is a declared connection as projects.yaml spells it, one flow line.
type route struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
	Via  string `yaml:"via,omitempty"`
	What string `yaml:"what,omitempty"`
}

// renderConnections is the connections: block for the template's handoffs
// proj doesn't declare yet, "" when there are none left.
func renderConnections(proj *tracker.Project, c *tracker.Connections) (string, error) {
	if c == nil {
		return "", nil
	}
	declared := func(have []tracker.Route, r tracker.Route) bool {
		for _, h := range have {
			if tracker.DepartmentKey(h.From) == r.From && tracker.DepartmentKey(h.To) == r.To {
				return true
			}
		}
		return false
	}
	var have tracker.Connections
	if proj.Connections != nil {
		have = *proj.Connections
	}
	type block struct {
		Requests []route `yaml:"requests,omitempty"`
		Feeds    []route `yaml:"feeds,omitempty"`
	}
	var b block
	for _, r := range c.Requests {
		if !declared(have.Requests, r) {
			b.Requests = append(b.Requests, route{From: r.From, To: r.To, Via: r.Via, What: r.What})
		}
	}
	for _, r := range c.Feeds {
		if !declared(have.Feeds, r) {
			b.Feeds = append(b.Feeds, route{From: r.From, To: r.To, What: r.What})
		}
	}
	if len(b.Requests)+len(b.Feeds) == 0 {
		return "", nil
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(struct {
		Connections block `yaml:"connections"`
	}{b}); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return out.String(), nil
}

// Apply writes the plan's missing files, then adds the entry to the
// project in projects.yaml. A file that is already there is never touched.
func (p *Plan) Apply(proj *tracker.Project) error {
	for _, f := range p.Files {
		if f.State != FileWrite {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(f.abs), 0o755); err != nil {
			return fmt.Errorf("creating %s: %w", filepath.Dir(f.abs), err)
		}
		// O_EXCL: a file that appeared since the plan is still never
		// overwritten.
		fh, err := os.OpenFile(f.abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return fmt.Errorf("writing %s: %w", f.abs, err)
		}
		_, werr := fh.Write(f.data)
		if cerr := fh.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return fmt.Errorf("writing %s: %w", f.abs, werr)
		}
	}
	if err := AddEntry(p.Config, proj.Slug, p.Name, p.Entry); err != nil {
		return err
	}
	for _, c := range p.Children {
		if err := c.Apply(proj); err != nil {
			return fmt.Errorf("%s added, but its department %s: %w", p.Name, c.Name, err)
		}
	}
	for _, name := range p.Reparent {
		if err := SetParent(p.Config, proj.Slug, name, p.Key); err != nil {
			return fmt.Errorf("%s added, but moving %s under it: %w", p.Name, name, err)
		}
	}
	return nil
}
