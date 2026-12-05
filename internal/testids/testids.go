// Package testids is the list of data-testid ids the board's templates and
// static scripts carry, one file per page (sidebar.go, hall.go, status.go, ...), each
// appending its ids to IDs in init so parallel branches touch different
// files. Playtest sessions (playtest/sessions/*.yaml) point at these ids;
// `make playtest-check` rejects a session target that matches no entry, and
// TestTemplateTestIDs rejects a template id that is not listed (or an entry
// no template uses).
//
// Ids are `page.area.element`, lower snake case, dots between levels. In an
// entry, `*` is any one segment (a status, a slug) and `#` is an index.
package testids

import (
	"regexp"
	"slices"
	"strings"
)

// IDs lists every test id and pattern. Each page's file appends its own;
// put a new id in the file of the page it is on, or start a file for a new
// page.
var IDs []string

// FixtureIDs lists the ids that playtest scenario pages carry: project
// pages (playtest/scenarios/*/root/**/*.html) whose scripts a session
// checks by opening the raw page. TestTemplateTestIDs checks them against
// those files instead of the templates.
var FixtureIDs = []string{
	"fixture.page.title",
	"fixture.page.script_ran",
	"fixture.page.post_result",
	"fixture.page.status_open",
}

// Segment turns a free-form value (a status, a slug) into one id segment:
// lower case, with spaces and dots replaced by `_`. Templates call it as
// `tid`.
func Segment(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.NewReplacer(" ", "_", ".", "_").Replace(s)
}

// wellFormed: page.area.element, lower snake case, `*` or `#` for a
// dynamic segment.
var wellFormed = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.([a-z][a-z0-9_]*|\*|#))+$`)

// WellFormed reports whether an entry of IDs has the id shape: lower snake
// case segments joined by dots, `*` or `#` only as a whole segment.
func WellFormed(id string) bool { return wellFormed.MatchString(id) }

// PartialWildcard returns the first segment of id that holds `*` or `#`
// beside other characters (`status-*`), or "". A wildcard is one whole
// segment, so such a segment is a literal that matches nothing.
func PartialWildcard(id string) string {
	for _, seg := range strings.Split(id, ".") {
		if seg != "*" && seg != "#" && strings.ContainsAny(seg, "*#") {
			return seg
		}
	}
	return ""
}

// Entries returns the listed entries id is compatible with.
func Entries(id string) []string {
	var out []string
	for _, e := range allIDs() {
		if Compatible(e, id) {
			out = append(out, e)
		}
	}
	return out
}

// segRe matches one concrete segment.
var segRe = `[^.]+`

// Regexp compiles an id or pattern (`*` any one segment, `#` digits) into an
// anchored regexp that matches concrete ids.
func Regexp(pattern string) *regexp.Regexp {
	parts := strings.Split(pattern, ".")
	for i, p := range parts {
		switch p {
		case "*":
			parts[i] = segRe
		case "#":
			parts[i] = `[0-9]+`
		default:
			parts[i] = regexp.QuoteMeta(p)
		}
	}
	return regexp.MustCompile(`^` + strings.Join(parts, `\.`) + `$`)
}

// Compatible reports whether two ids or patterns can name the same element:
// same segment count, and each segment pair is equal or one side is a
// wildcard (`*` matches anything, `#` matches digits or a wildcard).
func Compatible(a, b string) bool {
	return segsCompatible(strings.Split(a, "."), strings.Split(b, "."))
}

func segsCompatible(as, bs []string) bool {
	if len(as) != len(bs) {
		return false
	}
	for i := range as {
		if !segCompatible(as[i], bs[i]) {
			return false
		}
	}
	return true
}

func segCompatible(x, y string) bool {
	if x == y || x == "*" || y == "*" {
		return true
	}
	if x == "#" {
		return y == "#" || isDigits(y)
	}
	if y == "#" {
		return isDigits(x)
	}
	return false
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func allIDs() []string {
	return append(append(append([]string(nil), IDs...), FixtureIDs...), StubIDs...)
}

// StubIDs lists the ids the playtest runner's stubs draw in a page
// (cmd/playtest/assets/stubs): a stub's stand-in for what a headless
// browser has no screen for. TestStubTestIDs checks them against those
// files.
var StubIDs = []string{
	"playtest.keyboard",
	"playtest.lead_posts",
}

// idIndex answers Known without a walk over every entry: lint asks it for
// each target of each playtest session on every /health. Entries are split
// once and kept by segment count, as only ids of one length can match.
type idIndex struct {
	exact map[string]bool
	all   map[int][][]string
	// wild is the entries with a `*` or `#` segment: the only ones a
	// concrete id can match without being equal to them.
	wild map[int][][]string
}

// newIndex indexes a list of entries.
func newIndex(ids []string) *idIndex {
	x := &idIndex{exact: map[string]bool{}, all: map[int][][]string{}, wild: map[int][][]string{}}
	for _, e := range ids {
		x.exact[e] = true
		segs := strings.Split(e, ".")
		x.all[len(segs)] = append(x.all[len(segs)], segs)
		if slices.Contains(segs, "*") || slices.Contains(segs, "#") {
			x.wild[len(segs)] = append(x.wild[len(segs)], segs)
		}
	}
	return x
}

// Known reports whether id (concrete or a pattern) matches an entry in IDs.
// The list is the one built into this binary: Builtin.
func Known(id string) bool { return Builtin().Known(id) }

// Known reports whether id (concrete or a pattern) matches an entry of s.
func (s *Set) Known(id string) bool {
	x := s.idx
	if x.exact[id] {
		return true
	}
	pool := x.wild
	if strings.ContainsAny(id, "*#") {
		pool = x.all // a pattern can match an exact entry it doesn't equal
	}
	segs := strings.Split(id, ".")
	for _, e := range pool[len(segs)] {
		if segsCompatible(e, segs) {
			return true
		}
	}
	return false
}

// Suggest returns the listed entry closest to id (by edit distance), for
// "did you mean" hints. An entry's wildcard segments take id's segment at
// the same place, so `issues.shelv.backlog` is close to `issues.shelf.*`.
// Returns "" when nothing is reasonably close.
func Suggest(id string) string { return Builtin().Suggest(id) }

// Suggest is the entry of s closest to id, as the package's Suggest.
func (s *Set) Suggest(id string) string {
	best, bestD := "", len(id)/2+2
	idSegs := strings.Split(id, ".")
	for _, e := range s.ids {
		filled := e
		if segs := strings.Split(e, "."); len(segs) == len(idSegs) {
			for i, s := range segs {
				if s == "*" || s == "#" {
					segs[i] = idSegs[i]
				}
			}
			filled = strings.Join(segs, ".")
		}
		if d := distance(id, filled); d < bestD {
			best, bestD = e, d
		}
	}
	return best
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// templateAttrRe finds data-testid="…" attributes; JS assignments of the
// form `.dataset.testid = '…'` are found by datasetRe.
var (
	templateAttrRe = regexp.MustCompile(`data-testid="([^"]*)"`)
	datasetRe      = regexp.MustCompile(`dataset\.testid\s*=\s*'([^']*)'(\s*\+)?`)
	goActionRe     = regexp.MustCompile(`\{\{[^}]*\}\}`)
	jsConcatRe     = regexp.MustCompile(`'\s*\+[^+]*\+\s*'`)
	// scriptAttrRe finds an id a script sets as an attribute, by call or in
	// an attribute map: setAttribute('data-testid', 'x'), 'data-testid': 'x'.
	scriptAttrRe = regexp.MustCompile(`['"]data-testid['"]\s*[,:]\s*['"]([^'"]+)['"](\s*\+)?`)
	// selectorRe is a [data-testid="x"] selector: it finds an element, it
	// draws none.
	selectorRe = regexp.MustCompile(`\[data-testid[^\]]*\]`)
)

// ScanScript returns the ids a static script draws, dynamic parts as `*`;
// an id it only looks up in a selector is not one.
func ScanScript(src string) []string {
	src = selectorRe.ReplaceAllString(src, "")
	out := ScanTemplate(src)
	for _, m := range scriptAttrRe.FindAllStringSubmatch(src, -1) {
		id := m[1]
		if m[2] != "" {
			id += "*"
		}
		out = append(out, id)
	}
	return out
}

// ScanTemplate returns the ids a template source declares, with every
// dynamic part (a Go template action, a JS string concatenation) turned
// into `*`.
func ScanTemplate(src string) []string {
	var out []string
	for _, m := range templateAttrRe.FindAllStringSubmatch(src, -1) {
		id := goActionRe.ReplaceAllString(m[1], "*")
		id = jsConcatRe.ReplaceAllString(id, "*")
		out = append(out, id)
	}
	for _, m := range datasetRe.FindAllStringSubmatch(src, -1) {
		id := m[1]
		if m[2] != "" {
			id += "*"
		}
		out = append(out, id)
	}
	return out
}
