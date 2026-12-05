package depttemplate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
	"github.com/kacperwerema/dark-factory/internal/gitfile"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

// Updating an installed department to the template's newer text
// (`issue-cli department update`, the Updates page's "Department templates
// with new text"). A file, or a role / mission / goal name in projects.yaml,
// is replaced only when it still holds a text an earlier release bundled,
// byte for byte: the owner never edited it. Anything else is the owner's
// and is kept. The workflow file counts too (template path "workflow"):
// one never edited or upgraded is still a bundled text, so it takes the
// new one whole; one `workflow upgrade` or the owner changed is kept.

// earlier is what earlier releases bundled for one template: each file's
// sha256 by its path in the template folder ("workflow" for the workflow
// file), and the projects.yaml values. Whenever a template's text changes,
// add the old text's hash here and the old file under
// testdata/earlier/<key>/<path>.<n> (TestEarlierHashesAreBacked checks each
// hash has its file and none is today's text).
type earlier struct {
	Files         map[string][]string
	Role, Mission []string
	GoalNames     map[string][]string
}

var earlierTexts = map[string]earlier{
	"marketing": {
		Files: map[string][]string{
			"role.md": {
				"5d566b734815afb8e62f4855cf1d84b7c3a3926e15f42539b3235e48d1231a70",
				"907d58571442e47138c82723d4b6bdb61d3e53397b6b51f071bf9ffb31a391bd",
				"348cd5805be38a4b9a1bc6440a125354d89ad129560803f80f2f19631aa7cc44",
				// Before keywords.md and the keyword-research type.
				"4ef43daa736fa59d2950ae6f049a77e543402e482ebdf8f6b62f911b7ab074bb",
				// Before the seo-baseline type.
				"8e2b11d11db640c9f2b81919fe20bea06169c46a5571b7cf985e0ecfbc1695e0",
				// Before competitors.md and the competitor-scan type.
				"d6dc0c112dc11b462a4da0c81d68d431f46270c877056ab8781a35740f2e7391",
				// Before the page rules (title length, charset).
				"ead2418f30300bbb79c7314e57abd69891d31e310ad475941f905f094225e15c",
			},
			"jobs/weekly-seo-pass.md": {
				"ceebb064382c0d1ce29bbf644c9e0abd0c384a5f5697119fb949f498dd192524",
				"a7c01c3b318fa469d416e382c43f9f9fa944b7fa059da1c5eb3e2326130ea15c",
				"b69458ba3738b42a9fb48f597ce4254ff1c1c15f6699961f3795381d22e6dd04",
				"c4d8b20e5d9cc91f948cdb95baa95f3de12de39730d39257aba3888f1b04bd0c",
				// Before the measure step read the openseo connector.
				"6bb7607d955440311d342db35eaadaa6613aff5fe48af9a44be6158988373622",
				// Before the brief read competitors.md.
				"33c575af72ad8462c27931e3d74f5e08f4a83cbc12bd6413b275a747b660424d",
				// Before the pass ran page-check on each sitemap.
				"26bb3ef021ca6bb499c522a5105ab24cd7a7948c5bff8bfa9fa2b1623d4d2a58",
			},
			// No workflow text: the report type is a catalog feature, not
			// wording, and so were v0.61's gates (section_min_links,
			// outputs_approved). A marketing.yaml from before them gets those
			// from workflow upgrade (report-type, brand-foundation), not from
			// department update (TestMarketingBeforeReportTypeIsUpgradesToOffer).
		},
		Role:      []string{"SEO and content for the client sites"},
		Mission:   []string{"Every client site refreshed every week"},
		GoalNames: map[string][]string{"pages": {"Client pages refreshed"}},
	},
	"sales-b2c": {
		Files: map[string][]string{
			// Before the job's metrics file moved to
			// <issues>/.goals/sales/weekly-funnel.json (issue-cli goal write).
			// Then before Money named the payments kit's connectors.
			"role.md":               {"c7cec5416443db736d974ba1f5135360dc2989eb41114e8fbeefa90588285d66", "17dc2ef5d951ead9575790ed63d6eeb4254c8e5f21b9a39cec42df712309bf3a"},
			"jobs/weekly-funnel.md": {"3afe86366058a6fcbe9db7d37e3cd038178ed0baf58ea610bd0fa945c06908b3"},
			// No workflow text: its funnel-review gate path changed, which
			// is not wording; edit an earlier one's path by hand (docs).
		},
	},
	"legal": {
		Files: map[string][]string{
			// Before the shared heavy-tools line (departments/_shared).
			"role.md":           {"a9eb1385eac394fa006675f46f7703d9c6ed0f4ba0d06e7927d9b87e260a3615"},
			"jobs/law-watch.md": {"aa50b600c6271e95dac81154893b1979e0601e1a5dabe4001deb0315a55fb591"},
			"workflow":          {"c11a25f9516f4a83e89c62c210d5cd2ae614904422153d66fb6b38c86f674b2a"},
		},
	},
	"video": {
		Files: map[string][]string{
			// Before the shared heavy-tools line (departments/_shared).
			"role.md": {
				"b2e18d1eb95f8bb78b1abcd6bfe358be2f2a7feef99653e049e9f6ffdfedb73e",
				// Before the reel type.
				"5781a3e0041459174ee88e6c0b1981aeca99931d555502a4c5628dec0e7929b2",
				// Before the reel rules.
				"0e79caef8c29205a9bad5fcef124b34aef16e6612d433e3f29fb51171d5bef2c",
			},
			// No workflow from before the reel type: it (a status, types:) is
			// more than wording, so workflow upgrade offers it (catalog
			// reel-type).
			"workflow": {
				// Before render named voice.pronunciation in brand.yaml
				// instead of reels/pronunciation.md.
				"86093c0390ec4b383c5e8946dd3fa85d15431eebbb2eeac02ed9ceec10da5d15",
			},
		},
	},
	"gtm": {
		Files: map[string][]string{
			"role.md":             {"bb5f53b77a435b61c391c63e41a7dc7b80971cebdc0c659c9c2279719987c5a3"},
			"jobs/weekly-plan.md": {"78566c709d40ee47dfab40337ea00f78507581dc9c5da7dd5de33ecc38f404f1"},
			// v0.59: features: installed in the catalog's old order.
			"workflow": {"cc108ff992c76240154361e3be9af70b3e248bd2aa7866cd4de7cf2391924d53"},
		},
		Role:      []string{"Brings in the next clients: marketing and sales under one lead"},
		Mission:   []string{"A steady pipeline of new clients"},
		GoalNames: map[string][]string{"pipeline": {"New client conversations"}},
	},
}

// Update item states.
const (
	UpdateCurrent = "current" // already the template's text
	UpdateOld     = "old"     // an earlier template's text, untouched: Apply replaces it
	UpdateEdited  = "edited"  // the owner's own text: kept
	// UpdateMissing is a files: starter the template gained after the
	// install: Apply writes it, never over a file that is there by then.
	UpdateMissing = "missing"
)

// UpdateItem is one file or projects.yaml value of an installed department.
type UpdateItem struct {
	// What is the file's path (relative to the project root) or the field:
	// "role", "mission", "goal <id> name".
	What  string `json:"what"`
	State string `json:"state"`
	// File is set for a file; Have and Want are a field's values.
	File bool   `json:"file,omitempty"`
	Have string `json:"have,omitempty"`
	Want string `json:"want,omitempty"`
	abs  string
	tmpl string // the file's path in the template folder
	data []byte
	keys []string
}

// Update is what bringing department Name up to its template's text does.
type Update struct {
	Template *Template    `json:"template"`
	Name     string       `json:"name"`
	Key      string       `json:"key"`
	Config   string       `json:"config"`
	Items    []UpdateItem `json:"items"`
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// file is the template's current text of rel (role.md, jobs/<id>.md, or
// "workflow": its bundled workflow template).
func (t *Template) file(rel string) ([]byte, error) {
	if rel == "workflow" {
		if t.Workflow == "" {
			return nil, fmt.Errorf("template %s has no workflow", t.Key)
		}
		return workflowupgrade.ReadTemplate(t.Workflow)
	}
	return fs.ReadFile(templates.FS, path.Join(templatesDir, t.Key, rel))
}

// goal is the template's goal id, nil when it has none.
func (t *Template) goal(id string) *tracker.Goal {
	for i := range t.Goals {
		if strings.EqualFold(t.Goals[i].ID, id) {
			return &t.Goals[i]
		}
	}
	return nil
}

// NewUpdate compares proj's department installed from t with t's text.
func NewUpdate(proj *tracker.Project, t *Template) (*Update, error) {
	d := t.InstalledAs(proj)
	if d == nil {
		return nil, fmt.Errorf("%s has no department from the %s template (issue-cli department add %s)", proj.Name, t.Key, t.Key)
	}
	e := earlierTexts[t.Key]
	u := &Update{Template: t, Name: d.Name, Key: tracker.DepartmentKey(d.Name), Config: proj.ConfigPath}
	addFile := func(rel, tmplRel string) {
		if rel == "" || strings.HasPrefix(rel, "builtin:") {
			return
		}
		abs := rel
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(proj.Root(), filepath.FromSlash(rel))
		}
		have, err := os.ReadFile(abs)
		if err != nil {
			return
		}
		want, err := t.file(tmplRel)
		if err != nil {
			return
		}
		it := UpdateItem{What: rel, File: true, abs: abs, tmpl: tmplRel, data: want, State: UpdateEdited}
		switch {
		case string(have) == string(want):
			it.State = UpdateCurrent
		case slices.Contains(e.Files[tmplRel], sha(have)):
			it.State = UpdateOld
		}
		u.Items = append(u.Items, it)
	}
	addField := func(what, have, want string, old []string, keys ...string) {
		if strings.TrimSpace(have) == "" || want == "" {
			return
		}
		it := UpdateItem{What: what, Have: have, Want: want, keys: keys, State: UpdateEdited}
		switch {
		case have == want:
			it.State = UpdateCurrent
		case slices.Contains(old, have):
			it.State = UpdateOld
		}
		u.Items = append(u.Items, it)
	}
	addFile(d.Prompt, "role.md")
	if t.Workflow != "" {
		addFile(d.Workflow, "workflow")
	}
	for _, j := range t.Jobs {
		for _, dj := range d.Jobs {
			if strings.EqualFold(dj.ID, j.ID) {
				addFile(dj.Brief, j.Brief)
			}
		}
	}
	// A files: starter is the owner's once written, so one that is there is
	// never compared; one the install lacks (the template gained it later,
	// Video's social.env.example) is written by Apply.
	for _, f := range t.Files {
		rel := "departments/" + u.Key + "/" + f
		abs := filepath.Join(proj.Root(), filepath.FromSlash(rel))
		if _, err := os.Lstat(abs); err == nil || !os.IsNotExist(err) {
			continue
		}
		u.Items = append(u.Items, UpdateItem{What: rel, File: true, abs: abs, tmpl: f, data: t.FileTexts[f], State: UpdateMissing})
	}
	addField("role", d.Role, t.Role, e.Role, "role")
	addField("mission", d.Mission, t.Mission, e.Mission, "mission")
	for _, g := range t.Goals {
		for _, dg := range d.Goals {
			if strings.EqualFold(dg.ID, g.ID) {
				addField("goal "+g.ID+" name", dg.Name, g.Name, e.GoalNames[g.ID], "goals", dg.ID, "name")
			}
		}
	}
	return u, nil
}

// Pending counts the items Apply replaces or adds.
func (u *Update) Pending() int { return u.count(UpdateOld) + u.count(UpdateMissing) }

// Missing counts the files: starters Apply adds.
func (u *Update) Missing() int { return u.count(UpdateMissing) }

// Edited counts the owner's own texts Apply keeps.
func (u *Update) Edited() int { return u.count(UpdateEdited) }

func (u *Update) count(state string) int {
	n := 0
	for _, it := range u.Items {
		if it.State == state {
			n++
		}
	}
	return n
}

// Apply replaces every old item with the template's text: files first
// (each read again: one edited since the plan is kept), then the
// projects.yaml values, each spliced in as text so comments stay. A missing
// files: starter is written only while it is still missing.
func (u *Update) Apply(proj *tracker.Project) error {
	e := earlierTexts[u.Template.Key]
	for _, it := range u.Items {
		if it.State == UpdateMissing {
			if err := writeNew(it.abs, it.data); err != nil {
				return fmt.Errorf("adding %s: %w (files written before it stay written; run the update again to finish)", it.What, err)
			}
		}
	}
	for _, it := range u.Items {
		if it.State != UpdateOld || !it.File {
			continue
		}
		have, err := os.ReadFile(it.abs)
		if err != nil {
			return err
		}
		if !slices.Contains(e.Files[it.tmpl], sha(have)) {
			return fmt.Errorf("%s changed since it was read: left as it is (files replaced before it stay replaced); run the update again to finish", it.What)
		}
		perm := os.FileMode(0o644)
		if info, err := os.Stat(it.abs); err == nil {
			perm = info.Mode().Perm()
		}
		if err := gitfile.WriteAtomic(it.abs, it.data, perm); err != nil {
			return fmt.Errorf("writing %s: %w (files replaced before it stay replaced; run the update again to finish)", it.What, err)
		}
	}
	for _, it := range u.Items {
		if it.State != UpdateOld || it.File {
			continue
		}
		if err := SetField(u.Config, proj.Slug, u.Name, it.keys, it.Have, it.Want); err != nil {
			return fmt.Errorf("%s: %w (what was replaced before it stays replaced; run the update again to finish)", it.What, err)
		}
	}
	return nil
}

// writeNew writes data to a file that must not exist yet (O_EXCL): one
// that appeared since it was looked for is never overwritten.
func writeNew(abs string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	fh, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, werr := fh.Write(data)
	if cerr := fh.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// SideFile is a file SideFiles wrote, or kept because one with other text
// was already there.
type SideFile struct {
	Path string `json:"path"`
	Kept bool   `json:"kept,omitempty"`
}

// SidePath is the comparison copy SideFiles writes for p (role.md →
// role.template.md): lint's untracked check leaves exactly those out.
func SidePath(p string) string {
	ext := path.Ext(p)
	return strings.TrimSuffix(p, ext) + ".template" + ext
}

// SideFiles writes the template's text next to each file the owner edited
// (role.md → role.template.md), to compare by hand. A side file already
// there with other text is never overwritten: it is reported as kept.
// Paths are relative to the project root.
func (u *Update) SideFiles() ([]SideFile, error) {
	var out []SideFile
	for _, it := range u.Items {
		if it.State != UpdateEdited || !it.File {
			continue
		}
		side := SidePath(it.abs)
		sf := SideFile{Path: SidePath(it.What)}
		if have, err := os.ReadFile(side); err == nil {
			sf.Kept = string(have) != string(it.data)
			out = append(out, sf)
			continue
		}
		if err := gitfile.WriteAtomic(side, it.data, 0o644); err != nil {
			return out, err
		}
		out = append(out, sf)
	}
	return out, nil
}

// Updates are proj's installed departments whose template has newer text
// for a file or value the owner never edited.
func Updates(proj *tracker.Project) []*Update {
	var out []*Update
	for _, t := range List() {
		if !t.Installed(proj) {
			continue
		}
		if u, err := NewUpdate(proj, t); err == nil && u.Pending() > 0 {
			out = append(out, u)
		}
	}
	return out
}
