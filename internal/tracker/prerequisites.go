package tracker

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker/validations"
)

// MissingPrerequisite is a file a gate on the issue's way still checks
// (file_exists) that another type of work writes and that isn't written
// yet: the brand foundation's brand.md before a competitor scan.
type MissingPrerequisite struct {
	Path     string // relative to the project root, or <issues>/…
	From, To string // the edge that checks it
	Writer   string // the type whose work writes it
	Hint     string // the gate's hint, {{department}} filled; "" when it has other placeholders
}

// MissingPrerequisites lists the files the issue's remaining edges (from
// its status on) check with file_exists that another type writes and that
// are missing or empty. A type writes a file when its own edge into its
// last status checks it (foundation's publish → done for brand.md); when no
// type ends on a file, the types whose own edges check it write it. A file
// the issue's own type writes, one no type writes, and a path naming the
// issue ({{slug}}, …) never count: the worker may be the one to write it
// (cli/dispatch-does-not-check-state-…#D-2). Each path once, in edge order.
func MissingPrerequisites(p *Project, issue *Issue) []MissingPrerequisite {
	if p == nil || issue == nil {
		return nil
	}
	dept := p.DepartmentOf(issue)
	base, err := p.WorkflowFor(dept)
	if err != nil || !base.HasTypes() {
		return nil
	}
	scoped := base.ForIssue(issue)
	mine := scoped.ActiveType
	at := scoped.GetStatusIndex(issue.Status)
	if at < 0 {
		return nil
	}
	key := DepartmentKey(dept)
	fill := func(raw string) (string, bool) {
		s := strings.TrimSpace(raw)
		if strings.Contains(s, "{{department}}") {
			if key == "" {
				return "", false
			}
			s = strings.ReplaceAll(s, "{{department}}", key)
		}
		return s, s != "" && !strings.Contains(s, "{{")
	}
	writers := fileWriters(base, fill)
	var out []MissingPrerequisite
	seen := map[string]bool{}
	for _, tr := range scoped.Transitions {
		if from := scoped.GetStatusIndex(tr.From); from < at || scoped.GetStatusIndex(tr.To) <= from {
			continue
		}
		for _, a := range tr.Actions {
			if a.Type != "validate" || a.Rule != "file_exists" {
				continue
			}
			rel, ok := fill(a.Path)
			if !ok || seen[rel] {
				continue
			}
			seen[rel] = true
			w := writers[rel]
			if len(w) == 0 || w[mine] || !p.fileMissing(rel) {
				continue
			}
			hint, _ := fill(a.Hint)
			out = append(out, MissingPrerequisite{Path: rel, From: tr.From, To: tr.To, Writer: firstWriter(base, w), Hint: hint})
		}
	}
	return out
}

// fileWriters maps each file_exists path a type's own edges check to the
// types that write it (see MissingPrerequisites).
func fileWriters(base *WorkflowConfig, fill func(string) (string, bool)) map[string]map[string]bool {
	ending := map[string]map[string]bool{}
	checking := map[string]map[string]bool{}
	add := func(m map[string]map[string]bool, rel, typ string) {
		if m[rel] == nil {
			m[rel] = map[string]bool{}
		}
		m[rel][typ] = true
	}
	for _, name := range base.TypeNames() {
		last := base.ForType(name)
		for _, tr := range base.Types[name].Transitions {
			for _, a := range tr.Actions {
				if a.Type != "validate" || a.Rule != "file_exists" {
					continue
				}
				rel, ok := fill(a.Path)
				if !ok {
					continue
				}
				add(checking, rel, name)
				if last.IsLastStatus(tr.To) {
					add(ending, rel, name)
				}
			}
		}
	}
	for rel, types := range checking {
		if ending[rel] == nil {
			ending[rel] = types
		}
	}
	return ending
}

// firstWriter is the first of types in the workflow's type order.
func firstWriter(base *WorkflowConfig, types map[string]bool) string {
	for _, name := range base.TypeNames() {
		if types[name] {
			return name
		}
	}
	return ""
}

// fileMissing reports whether rel (project-root relative, or <issues>/…)
// is missing, not a regular file, or empty: what file_exists refuses.
func (p *Project) fileMissing(rel string) bool {
	abs := filepath.Join(p.Root(), filepath.FromSlash(rel))
	if rest, ok := strings.CutPrefix(rel, validations.IssuesPrefix); ok {
		abs = filepath.Join(p.IssueDir, filepath.FromSlash(rest))
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	data, err := os.ReadFile(abs)
	return err != nil || strings.TrimSpace(string(data)) == ""
}
