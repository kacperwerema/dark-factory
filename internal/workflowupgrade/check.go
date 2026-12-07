package workflowupgrade

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Paths of the files catalog-check reads, relative to the repository root.
const (
	TemplatesPath = "cmd/issue-cli/templates/workflow"
	ChangelogPath = "cmd/issue-cli/CHANGELOG.md"
)

// PromptSource is the sources: value of a feature that is prompt text only
// (a template or snippet convention): catalog-check doesn't watch it, the
// documentation box does.
const PromptSource = "@prompt"

// Branch is what catalog-check knows about a work branch: the files it
// changes since the merge-base, their content on each side, and the
// `Catalog: n/a <id>[,<id>] <why>` lines on its own commits.
type Branch struct {
	Changed []string
	// Base and Head return a file's content; ok is false when it doesn't
	// exist on that side.
	Base, Head func(path string) (data []byte, ok bool)
	// HeadDir lists the file names in a folder at the head (the catalog's
	// entry files, the bundled templates).
	HeadDir func(dir string) []string
	// HeadFiles lists every file of the head (tracked and new): the sources
	// check. nil skips it.
	HeadFiles func() []string
	Trailers  []Trailer
}

// Trailer is the value of one Catalog: line and the commit it is on.
type Trailer struct {
	Commit string `json:"commit"`
	Value  string `json:"value"`
}

// TrailerForm is the one form of Catalog: line catalog-check reads.
const TrailerForm = "Catalog: n/a <id>[,<id>...] <why>"

// BadTrailer is a Catalog: line that marks nothing: it isn't an n/a, names
// no entry id, or names an entry the catalog doesn't have.
type BadTrailer struct {
	Trailer
	Problem string `json:"problem"`
}

// CheckEntry is one catalog entry whose sources the branch changes.
type CheckEntry struct {
	ID      string   `json:"id"`
	Version string   `json:"version"`
	Files   []string `json:"files"`
	// Matches says, for each file in Files, which of the entry's sources:
	// it matched, so an unrelated match is visible.
	Matches []SourceMatch `json:"matches"`
	// Feature is true when a match is a narrow one (a file.go#Symbol
	// source or a bundled template's detect: region): the entry's own code
	// changed, so the change looks like one projects adopt (a bump) rather
	// than a refactor (an n/a).
	Feature bool `json:"feature,omitempty"`
	// State is "bumped" (the branch sets a version newer than the last
	// release), "ahead" (an earlier change bumped it: the base has that
	// version already), "n/a" (a Catalog: n/a trailer names it) or "stale".
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
}

// SourceMatch is one changed file and the sources: pattern it matched.
type SourceMatch struct {
	File   string `json:"file"`
	Source string `json:"source"`
}

// CheckTemplate is a bundled template the branch changes.
type CheckTemplate struct {
	Name  string `json:"name"`
	Stamp string `json:"stamp"`
	State string `json:"state"` // "bumped" or "stale"
}

// CheckReport is the result of CheckBranch.
type CheckReport struct {
	LastRelease string          `json:"last_release"`
	NextRelease string          `json:"next_release"`
	Entries     []CheckEntry    `json:"entries"`
	Templates   []CheckTemplate `json:"templates"`
	BadTrailers []BadTrailer    `json:"bad_trailers"`
	// Problems are the catalog's own mistakes at the head, each with its
	// fix: CatalogProblems, a workflow.yaml key no entry detects or teaches
	// (KeyProblems), and a bundled template whose features: record isn't
	// what a scan records (RecordDrift).
	Problems []string `json:"problems"`
}

// OK reports whether every touched entry and template is past the last
// release (bumped here or before) or marked n/a, and every Catalog: line is one catalog-check reads.
func (r *CheckReport) OK() bool {
	if len(r.BadTrailers) > 0 || len(r.Problems) > 0 {
		return false
	}
	for _, e := range r.Entries {
		if e.State == "stale" {
			return false
		}
	}
	for _, t := range r.Templates {
		if t.State == "stale" {
			return false
		}
	}
	return true
}

var releaseHeading = regexp.MustCompile(`(?m)^## (v\d+\.\d+\.\d+)\b`)

// LastRelease is the newest `## vX.Y.Z` heading in a changelog.
func LastRelease(changelog []byte) (string, bool) {
	m := releaseHeading.FindSubmatch(changelog)
	if m == nil {
		return "", false
	}
	return string(m[1]), true
}

// NextRelease is the release after last: its minor version bumped.
func NextRelease(last string) string {
	v := ParseVersion(last)
	if v == nil {
		return ""
	}
	return fmt.Sprintf("v%d.%d.0", v[0], v[1]+1)
}

// EmptyReport is the report of a branch that touches nothing: every list
// empty, not nil, so its JSON is the one a full check prints.
func EmptyReport(lastRelease string) *CheckReport {
	return &CheckReport{LastRelease: lastRelease, NextRelease: NextRelease(lastRelease), Entries: []CheckEntry{}, Templates: []CheckTemplate{}, BadTrailers: []BadTrailer{}, Problems: []string{}}
}

// CheckBranch asks for a version bump on every catalog entry whose sources
// the branch changes, and a stamp bump on every bundled template it changes.
// The catalog and templates are read from the branch head, so the check
// sees the bumps the branch itself makes.
func CheckBranch(b Branch, lastRelease string) (*CheckReport, error) {
	rep := EmptyReport(lastRelease)
	entries, err := RepoCatalog(Repo{Read: b.Head, Dir: b.HeadDir})
	if err != nil {
		return nil, err
	}
	versions := map[string]string{}
	for _, e := range entries {
		versions[e.ID] = e.Version
	}
	na, bad := naTrailers(b.Trailers, TrailerCatalog{Versions: versions, LastRelease: lastRelease})
	rep.BadTrailers = append(rep.BadTrailers, bad...)
	newer := func(v string) bool { return CompareVersions(v, lastRelease) > 0 }
	c := &checker{b: b, consts: map[string]map[string]string{}}

	for _, e := range entries {
		var files []string
		var matches []SourceMatch
		feature := false
		for _, f := range b.Changed {
			if Exempt(f) {
				continue
			}
			if src, narrow, ok := c.sourceChanged(e, f); ok {
				files = append(files, f)
				matches = append(matches, SourceMatch{File: f, Source: src})
				feature = feature || narrow
			}
		}
		if len(files) == 0 {
			continue
		}
		ce := CheckEntry{ID: e.ID, Version: e.Version, Files: files, Matches: matches, Feature: feature, State: "stale"}
		switch why, marked := na[e.ID]; {
		case newer(e.Version) && baseVersion(b, e.ID) == e.Version:
			ce.State = "ahead"
		case newer(e.Version):
			ce.State = "bumped"
		case marked:
			ce.State, ce.Why = "n/a", why
		}
		rep.Entries = append(rep.Entries, ce)
	}

	for _, f := range b.Changed {
		if path.Dir(f) != TemplatesPath || path.Ext(f) != ".yaml" {
			continue
		}
		data, ok := b.Head(f)
		if !ok {
			continue
		}
		if old, ok := b.Base(f); ok && bytes.Equal(withoutRecord(old), withoutRecord(data)) {
			continue // only its features: record moved: scan's output, nothing to adopt
		}
		name := strings.TrimSuffix(path.Base(f), ".yaml")
		ct := CheckTemplate{Name: name, Stamp: ReadStamp(data), State: "stale"}
		if n, v, ok := ParseStamp(ct.Stamp); ok && n == name && newer(v) {
			ct.State = "bumped"
		}
		rep.Templates = append(rep.Templates, ct)
	}

	var files []string
	if b.HeadFiles != nil {
		files = b.HeadFiles()
	}
	rep.Problems = append(rep.Problems, CatalogProblems(entries, files, b.Head)...)
	keys, err := KeyProblems(entries, trackerSources(b))
	if err != nil {
		return nil, err
	}
	rep.Problems = append(rep.Problems, keys...)
	if b.HeadDir != nil {
		for _, f := range b.HeadDir(TemplatesPath) {
			if path.Ext(f) != ".yaml" {
				continue
			}
			data, ok := b.Head(TemplatesPath + "/" + f)
			if !ok {
				continue
			}
			drift, err := RecordDrift(entries, f, data)
			if err != nil {
				return nil, err
			}
			if drift != "" {
				rep.Problems = append(rep.Problems, fmt.Sprintf("%s/%s\nFix: issue-cli workflow scan --template %s", TemplatesPath, drift, strings.TrimSuffix(f, ".yaml")))
			}
		}
	}
	return rep, nil
}

// baseVersion is the version: entry id has on the branch's base, "" when
// the base has no such entry.
func baseVersion(b Branch, id string) string {
	data, ok := b.Base(CatalogPath + "/" + id + ".yaml")
	if !ok {
		return ""
	}
	var e Entry
	if decodeYAML(data, &e, false) != nil {
		return ""
	}
	return e.Version
}

// withoutRecord is a workflow file with its features: record emptied, to
// tell a change of the record alone from one to the workflow.
func withoutRecord(data []byte) []byte {
	if _, ok := ReadRecord(data); !ok {
		return data
	}
	out, err := WriteRecord(data, tracker.FeatureRecord{})
	if err != nil {
		return data
	}
	return out
}

var naTrailer = regexp.MustCompile(`(?i)^n/a(?:\s+([^\s,]+(?:\s*,\s*[^\s,]+)*)(?:\s+(.*))?)?$`)

var naColon = regexp.MustCompile(`(?i)^n/a\s*:`)

// bumpTrailer is the bare form, `Catalog: <id>[,<id>...] [<why>]`: it names
// entries the change bumps.
var bumpTrailer = regexp.MustCompile(`^([^\s,]+(?:\s*,\s*[^\s,]+)*)(?:\s+(.*))?$`)

// BumpForm is the other form catalog-check reads: entries this change
// bumps, named for the reader. It marks nothing the bump doesn't.
const BumpForm = "Catalog: <id>[,<id>...] [<why>]"

// TrailerCatalog is what reading a Catalog: line needs of the catalog:
// each entry's version by id and the last release. Versions nil skips
// the question whether an id is an entry; LastRelease "" skips whether a
// bare id's entry is bumped.
type TrailerCatalog struct {
	Versions    map[string]string
	LastRelease string
}

// CheckTrailers returns the Catalog: values that mark nothing, with why:
// the same reading catalog-check does, for a message before it is
// committed (issue-cli workflow commit-msg).
func CheckTrailers(values []Trailer, cat TrailerCatalog) []BadTrailer {
	_, bad := naTrailers(values, cat)
	return bad
}

// EntryVersions is each entry's version: by id in the catalog of the
// checkout repo reads (the split catalog included).
func EntryVersions(repo Repo) (map[string]string, error) {
	entries, err := RepoCatalog(repo)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range entries {
		out[e.ID] = e.Version
	}
	return out, nil
}

// naTrailers parses `Catalog: n/a <id>[,<id>...] <why>` values into id → why,
// and returns the values that mark nothing as bad. A bare
// `Catalog: <id>[,<id>...] [<why>]` marks nothing of its own: it is
// accepted when each id is an entry bumped past the last release, and bad
// otherwise, with the catalog-bump that makes it true.
func naTrailers(values []Trailer, cat TrailerCatalog) (map[string]string, []BadTrailer) {
	out := map[string]string{}
	var bad []BadTrailer
	for _, t := range values {
		t.Value = strings.TrimSpace(t.Value)
		if t.Value == "" {
			continue
		}
		m := naTrailer.FindStringSubmatch(t.Value)
		switch {
		case m == nil && naColon.MatchString(t.Value):
			bad = append(bad, BadTrailer{t, "a colon after n/a: write " + TrailerForm + ", no colon"})
			continue
		case m == nil:
			if problem := cat.bumpProblem(t.Value); problem != "" {
				bad = append(bad, BadTrailer{t, problem})
			}
			continue
		case m[1] == "":
			bad = append(bad, BadTrailer{t, "names no entry: when the change touches no catalog entry leave the Catalog: line out; otherwise the entry id comes right after n/a (" + TrailerForm + ")"})
			continue
		}
		ids, unknown, colon := cat.splitIDs(m[1])
		if len(colon) > 0 {
			bad = append(bad, BadTrailer{t, fmt.Sprintf("a colon after the entry id %q: write \"Catalog: n/a %s <why>\", no colon (with it the line marks nothing)", colon[0], strings.Join(colon, ","))})
			continue
		}
		if len(unknown) > 0 {
			bad = append(bad, BadTrailer{t, "no catalog entry " + strings.Join(unknown, ", ") + " (the entry id comes right after n/a)"})
			continue
		}
		for _, id := range ids {
			out[id] = strings.TrimSpace(m[2])
		}
	}
	return out, bad
}

// splitIDs splits a comma list of entry ids into the known ones, the
// unknown ones (quoted) and those written with a colon after them.
func (cat TrailerCatalog) splitIDs(list string) (ids, unknown, colon []string) {
	for _, id := range strings.Split(list, ",") {
		id = strings.TrimSpace(id)
		if bare := strings.TrimRight(id, ":"); bare != id && bare != "" {
			colon = append(colon, bare)
			continue
		}
		if _, ok := cat.Versions[id]; cat.Versions == nil || ok {
			ids = append(ids, id)
		} else {
			unknown = append(unknown, fmt.Sprintf("%q", id))
		}
	}
	return ids, unknown, colon
}

// bumpProblem is what is wrong with a bare Catalog: value, "" when every
// id it names is an entry bumped past the last release.
func (cat TrailerCatalog) bumpProblem(value string) string {
	forms := "a Catalog: line is " + TrailerForm + ", or " + BumpForm + " for entries this change bumps"
	m := bumpTrailer.FindStringSubmatch(value)
	if m == nil {
		return forms
	}
	ids, unknown, colon := cat.splitIDs(m[1])
	switch {
	case len(colon) > 0:
		return fmt.Sprintf("a colon after the entry id %q: %s, no colon", colon[0], forms)
	case len(unknown) > 0:
		return "no catalog entry " + strings.Join(unknown, ", ") + ": " + forms
	}
	if cat.LastRelease == "" || cat.Versions == nil {
		return ""
	}
	var stale, at []string
	for _, id := range ids {
		if CompareVersions(cat.Versions[id], cat.LastRelease) <= 0 {
			stale = append(stale, id)
			at = append(at, id+" is at "+cat.Versions[id])
		}
	}
	if len(stale) == 0 {
		return ""
	}
	list := strings.Join(stale, ",")
	return fmt.Sprintf("names %s as bumped, but %s, not newer than the last release %s: run issue-cli workflow catalog-bump %s; or, when nothing projects adopt changed, write Catalog: n/a %s <why>",
		list, strings.Join(at, ", "), cat.LastRelease, list, list)
}

// checker holds what one CheckBranch run reads more than once.
type checker struct {
	b      Branch
	consts map[string]map[string]string // package folder → string consts
}

// sourceChanged reports whether the changed file f is one of the entry's
// sources and the change is the entry's own (attribute.go): for a
// `file.go#Symbol` source the symbol's code (narrowed to the entry's rule
// cases) differs; for a bundled template the parts its detect: sees
// differ; for a TextSources file more than its text changed. source is
// the sources: value that matched; narrow says it was a symbol or a
// template's detect: region, not a whole file or folder.
func (c *checker) sourceChanged(e Entry, f string) (source string, narrow, ok bool) {
	b := c.b
	for _, s := range e.Sources {
		if s == PromptSource {
			continue
		}
		glob, sym, hasSym := strings.Cut(s, "#")
		if !MatchSource(glob, f) {
			continue
		}
		before, _ := b.Base(f)
		after, _ := b.Head(f)
		switch {
		case hasSym:
			rules := ruleNames(e)
			consts := map[string]string{}
			if len(rules) > 0 {
				consts = c.packageConsts(path.Dir(f))
			}
			if ruleSymbolSource(before, sym, rules, consts) != ruleSymbolSource(after, sym, rules, consts) {
				return s, true, true
			}
		case isTemplate(f):
			was, okB := detectRegion(before, e.Detect)
			is, okA := detectRegion(after, e.Detect)
			if !okB || !okA || was != is {
				return s, len(e.Detect) > 0 && okB && okA, true
			}
		case TextSource(f) && textOnlyChange(before, after):
		default:
			return s, false, true
		}
	}
	return "", false, false
}

// MatchSource reports whether the repo-relative slash path p matches a
// sources: glob. A `**` segment matches any number of segments; other
// segments use path.Match. Globs are anchored at the repository root.
func MatchSource(glob, p string) bool {
	return matchSegments(strings.Split(strings.Trim(glob, "/"), "/"), strings.Split(p, "/"))
}

func matchSegments(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for i := 0; i <= len(segs); i++ {
				if matchSegments(pat[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], segs[0]); !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

// symbolSource is the code of the top-level Go declarations named sym (a
// func or method name, a type, a const or a var), doc comments left out.
// "" when the file doesn't parse or has no such symbol.
func symbolSource(src []byte, sym string) string {
	decls := SymbolDecls(src, sym)
	var b strings.Builder
	for _, d := range decls {
		b.WriteString(d)
		b.WriteByte('\n')
	}
	return b.String()
}

// SymbolDecls returns the source of each top-level declaration named sym.
func SymbolDecls(src []byte, sym string) []string {
	if len(src) == 0 {
		return nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	text := func(n ast.Node) string {
		return string(bytes.TrimSpace(src[fset.Position(n.Pos()).Offset:fset.Position(n.End()).Offset]))
	}
	var out []string
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name.Name == sym {
				out = append(out, text(d))
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name.Name == sym {
						out = append(out, text(s))
					}
				case *ast.ValueSpec:
					for _, n := range s.Names {
						if n.Name == sym {
							out = append(out, text(s))
						}
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}
