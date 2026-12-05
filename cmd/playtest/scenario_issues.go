package main

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/kacperwerema/dark-factory/internal/testids"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// scenarioIssues are the issues a scenario's board starts with.
type scenarioIssues struct {
	project string
	slugs   map[string]bool
	// folders are the slugs' folders (ui, shop), which no made issue is.
	folders map[string]bool
	// byFile maps a tracker file's path (ui/gated) to its issue's slug: the
	// slug comes from the title, not the file name.
	byFile map[string]string
}

// readScenarioIssues reads the issues the stager gives scenario name: its
// tracker, generate:, and an issues/ folder in root: or a main commit.
func readScenarioIssues(scenarioDir, name string) (*scenarioIssues, error) {
	src := filepath.Join(scenarioDir, name)
	spec, err := LoadScenarioSpec(src)
	if err != nil {
		return nil, err
	}
	si := &scenarioIssues{project: spec.Project.Slug, slugs: map[string]bool{}, folders: map[string]bool{}, byFile: map[string]string{}}
	dirs := []string{filepath.Join(src, spec.Issues)}
	if spec.Root != "" {
		dirs = append(dirs, filepath.Join(src, spec.Root, "issues"))
	}
	for _, c := range spec.Commits {
		dirs = append(dirs, filepath.Join(src, c.Files, "issues"))
	}
	for _, dir := range dirs {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		issues, err := tracker.LoadIssues(dir)
		if err != nil {
			return nil, err
		}
		for _, i := range issues {
			si.add(i.Slug)
			if rel, err := filepath.Rel(dir, i.FilePath); err == nil {
				si.byFile[strings.ToLower(strings.TrimSuffix(filepath.ToSlash(rel), ".md"))] = i.Slug
			}
		}
	}
	for _, g := range spec.Generate {
		if g.Kind == "retro" {
			continue
		}
		for n := 1; n <= g.Count; n++ {
			si.add(path.Join(strings.ToLower(filepath.ToSlash(g.Dir)), tracker.Slugify(fmt.Sprintf(g.Title, n))))
		}
	}
	return si, nil
}

func (si *scenarioIssues) add(slug string) {
	si.slugs[slug] = true
	for d := path.Dir(slug); d != "."; d = path.Dir(d) {
		si.folders[d] = true
	}
}

// issueAt is what follows /issue/ in an address on the scenario's project,
// ok=false for any other address.
func (si *scenarioIssues) issueAt(addr string) (string, bool) {
	addr, _, _ = strings.Cut(addr, "#")
	addr, _, _ = strings.Cut(addr, "?")
	for _, p := range []string{"{project}", si.project} {
		if rest, ok := strings.CutPrefix(addr, "/p/"+p+"/issue/"); ok {
			if u, err := url.PathUnescape(rest); err == nil {
				rest = u
			}
			rest = strings.Trim(rest, "/")
			return rest, rest != "" && !strings.Contains(rest, "{")
		}
	}
	return "", false
}

// names reports whether at (an issue's slug, or an address under one:
// ui/gated/comments) is an issue of the scenario or one the session makes.
func (si *scenarioIssues) names(at string, made map[string]bool) bool {
	for p := at; p != "."; p = path.Dir(p) {
		if si.slugs[p] || (!si.folders[p] && made[path.Base(p)]) {
			return true
		}
	}
	return false
}

// hint says which issue at may have meant.
func (si *scenarioIssues) hint(at string) string {
	for p := at; p != "."; p = path.Dir(p) {
		if slug, ok := si.byFile[strings.ToLower(p)]; ok {
			return fmt.Sprintf("; its file is %s.md but the slug comes from the title: %s", p, slug)
		}
	}
	var slugs []string
	for s := range si.slugs {
		slugs = append(slugs, s)
	}
	if s := testids.NewSet(slugs).Suggest(at); s != "" {
		return fmt.Sprintf("; did you mean %s?", s)
	}
	return ""
}

// addressRef is one address a step opens, posts to or fetches. absent: the
// step expects the board to refuse it (a 4xx status).
type addressRef struct {
	addr   string
	line   int
	absent bool
}

// addresses lists the addresses st's actions and checks go to.
func addresses(st *Step) []addressRef {
	var out []addressRef
	fromMap := func(m map[string]any, line int) {
		if p, ok := m["path"].(string); ok {
			out = append(out, addressRef{p, line, strings.HasPrefix(fmt.Sprint(m["status"]), "4")})
		}
	}
	check := func(c Check) {
		if c.Kind == "http" {
			fromMap(c.Arg, c.Line)
		}
	}
	for _, a := range append(append([]Action{}, st.setup...), st.act...) {
		switch a.Kind {
		case "open":
			out = append(out, addressRef{addr: argString(a.Arg), line: a.Line})
		case "post":
			if m, ok := argMap(a.Arg); ok {
				fromMap(m, a.Line)
			}
		case "wait_for":
			if c, _, err := waitForCheck(a); err == nil {
				check(c)
			}
		case "check":
			for _, c := range checksFromNode(a.Arg, func(int, string, ...any) {}) {
				check(c)
			}
		}
	}
	for _, c := range st.checks {
		check(c)
	}
	return out
}

// madeIssues are the slugs (without a folder) of the issues s's steps may
// make: a typed, posted or CLI text as a title, or an issue file written.
func madeIssues(s *Session) map[string]bool {
	made := map[string]bool{}
	add := func(text string) {
		if slug := tracker.Slugify(text); slug != "" {
			made[slug] = true
		}
	}
	var scalars func(n *yaml.Node)
	scalars = func(n *yaml.Node) {
		if n == nil {
			return
		}
		if n.Kind == yaml.ScalarNode {
			add(n.Value)
		}
		for _, c := range n.Content {
			scalars(c)
		}
	}
	checks := func(cs []Check) {
		for _, c := range cs {
			if args, ok := c.Arg["args"].([]any); ok && c.Kind == "cli" {
				for _, a := range args {
					add(fmt.Sprint(a))
				}
			}
		}
	}
	for _, st := range s.Steps {
		for _, a := range append(append([]Action{}, st.setup...), st.act...) {
			switch a.Kind {
			case "cli":
				scalars(a.Arg)
			case "type":
				scalars(mapValue(a.Arg, "text"))
			case "post":
				scalars(mapValue(mapValue(a.Arg, "json"), "title"))
				scalars(mapValue(mapValue(a.Arg, "form"), "title"))
			case "write":
				m, _ := argMap(a.Arg)
				if p, _ := m["path"].(string); strings.HasPrefix(p, "issues/") {
					if i, err := tracker.ParseIssue(path.Base(p), []byte(fmt.Sprint(m["text"]))); err == nil && i.Slug != "" {
						made[i.Slug] = true
					}
				}
			case "check":
				checks(checksFromNode(a.Arg, func(int, string, ...any) {}))
			}
		}
		checks(st.checks)
	}
	return made
}

// issuePaths reports each address in s under an issue its scenario's board
// does not have.
func (v *Validator) issuePaths(s *Session, at errAt) {
	if v.issues == nil {
		v.issues = map[string]*scenarioIssues{}
	}
	si, ok := v.issues[s.Scenario]
	if !ok {
		var err error
		if si, err = readScenarioIssues(v.ScenarioDir, s.Scenario); err != nil {
			at(1, "scenario %q: %v", s.Scenario, err)
		}
		v.issues[s.Scenario] = si
	}
	if si == nil {
		return
	}
	made := madeIssues(s)
	for _, st := range s.Steps {
		for _, ref := range addresses(st) {
			slug, ok := si.issueAt(ref.addr)
			if !ok || ref.absent || si.names(slug, made) {
				continue
			}
			at(ref.line, "issue path %q: scenario %q has no issue %s%s", ref.addr, s.Scenario, slug, si.hint(slug))
		}
	}
}
