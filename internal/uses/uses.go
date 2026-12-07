// Package uses finds where a repository names a route or a data-testid: its
// playtest sessions, tests, templates, scripts, shell scripts, code and docs.
// It reads text, line by line, so a name in a comment or an http check counts
// too, and it writes nothing (issue-cli uses).
package uses

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/testids"
)

// The groups a file falls in, in the order they print.
const (
	Sessions  = "Sessions"
	Scenarios = "Scenarios"
	Tests     = "Tests"
	Templates = "Templates"
	Scripts   = "Scripts and styles"
	Shell     = "Shell scripts"
	Code      = "Code"
	Docs      = "Docs"
)

// Groups lists every group in print order.
var Groups = []string{Sessions, Scenarios, Tests, Templates, Scripts, Shell, Code, Docs}

// Kinds of a name.
const (
	Route  = "route"
	TestID = "test id"
)

// maxFile is the largest file read: a bigger one is data, not source.
const maxFile = 1 << 20

// lstat and readFile are how Scan reads a file, once each (a test counts).
var (
	lstat    = os.Lstat
	readFile = os.ReadFile
)

// Name is one route or test id to look for.
type Name struct {
	Text string
	Kind string
	// Below asks for everything under the name too (a trailing / or .).
	Below bool
	segs  []string
	query []string
}

// Parse reads one argument: a route starts with / or ?, a test id has a dot.
func Parse(arg string) (Name, error) {
	n := Name{Text: arg}
	if strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, "?") {
		n.Kind = Route
		text, _, _ := strings.Cut(normalise(arg), "#")
		p, q, _ := strings.Cut(text, "?")
		n.query = splitQuery(q)
		n.segs = routeSegs(p)
		n.Below = len(n.segs) > 0 && strings.HasSuffix(p, "/")
		if len(n.segs) == 0 && len(n.query) == 0 {
			return n, fmt.Errorf("%q is no page: name a path under it (/status, /hall/) or a query (?classic=1)", arg)
		}
		return n, nil
	}
	n.Kind = TestID
	id, below := strings.CutSuffix(arg, ".")
	n.Below = below
	n.segs = strings.Split(id, ".")
	if len(n.segs) < 2 && !below || !idRe.MatchString(id) {
		return n, fmt.Errorf("%q is neither a route nor a test id: a route starts with / or ? (/status), a test id has a dot (issues.count)", arg)
	}
	return n, nil
}

var idRe = regexp.MustCompile(`^[a-z*][a-z0-9_]*(\.[a-z0-9_*#-]+)*$`)

// Hit is one line that names the name.
type Hit struct {
	File string `json:"file"`
	Line int    `json:"line"`
	// In is the session step or the Go function the line is in, "" outside.
	In   string `json:"in,omitempty"`
	Text string `json:"text"`
	// Start marks a literal that only starts the name ("page.row." + id).
	Start bool `json:"start,omitempty"`
}

// Group is the hits of one kind of file.
type Group struct {
	Group string `json:"group"`
	Hits  []Hit  `json:"hits"`
}

// Result is where one name is used.
type Result struct {
	Name   string  `json:"name"`
	Kind   string  `json:"kind"`
	Files  int     `json:"files"` // files read
	Groups []Group `json:"groups"`
	// BelowLines counts the lines that name only something under the name.
	BelowLines int `json:"below"`
}

// Total is the number of hits in every group.
func (r Result) Total() int {
	n := 0
	for _, g := range r.Groups {
		n += len(g.Hits)
	}
	return n
}

// GroupOf is the group a file (a slash path from the root) is read in, ""
// for one that isn't read.
func GroupOf(file string) string {
	ext := path.Ext(file)
	switch {
	case strings.Contains("/"+file, "/node_modules/") || strings.Contains("/"+file, "/vendor/"):
		return ""
	case strings.HasPrefix(file, "playtest/sessions/") && (ext == ".yaml" || ext == ".yml"):
		return Sessions
	case strings.HasPrefix(file, "playtest/scenarios/"):
		switch ext {
		case ".yaml", ".yml", ".html", ".js", ".md", ".sh":
			return Scenarios
		}
		return ""
	case strings.HasSuffix(file, "_test.go"):
		return Tests
	case ext == ".html":
		return Templates
	case ext == ".js" || ext == ".css":
		return Scripts
	case ext == ".sh":
		return Shell
	case ext == ".go":
		return Code
	case ext == ".md" && (strings.HasPrefix(file, "docs/") || !strings.Contains(file, "/")):
		return Docs
	}
	return ""
}

// Scan looks for each name in files (slash paths from root), one Result per
// name in their order. A file that can't be read is an error: a list that
// silently misses one would read as "nobody uses it".
func Scan(root string, files []string, names []Name) ([]Result, error) {
	out := make([]Result, len(names))
	hits := make([]map[string][]Hit, len(names))
	for i, n := range names {
		out[i] = Result{Name: n.Text, Kind: n.Kind}
		hits[i] = map[string][]Hit{}
	}
	keys := newKeySet(names)
	seen := map[string]bool{}
	for _, f := range files {
		group := GroupOf(f)
		if group == "" || seen[f] {
			continue
		}
		seen[f] = true
		full := filepath.Join(root, filepath.FromSlash(f))
		info, err := lstat(full)
		if os.IsNotExist(err) {
			continue // tracked, deleted in the checkout
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > maxFile {
			continue
		}
		src, err := readFile(full)
		if err != nil {
			return nil, err
		}
		if bytes.IndexByte(src, 0) >= 0 {
			continue
		}
		for i := range out {
			out[i].Files++
		}
		in := ""
		lines := strings.Split(string(src), "\n")
		norm, loops := normalise, map[int][]routeToken{}
		if path.Ext(f) == ".sh" {
			norm, loops = shellNormalise, loopRoutes(lines)
		}
		for ln, line := range lines {
			in = within(group, in, line)
			if !keys.any(line) {
				continue
			}
			text := norm(line)
			var routes []routeToken
			var ids []idToken
			for i, n := range names {
				var m match
				if n.Kind == Route {
					if routes == nil {
						routes = append([]routeToken{}, routeTokens(text, path.Ext(f) == ".go")...)
						routes = append(routes, loops[ln]...)
					}
					m = n.matchRoutes(routes)
				} else {
					if ids == nil {
						ids = append([]idToken{}, idTokens(text)...)
					}
					m = n.matchIDs(ids)
				}
				switch m {
				case below:
					out[i].BelowLines++
				case exact, start:
					hits[i][group] = append(hits[i][group], Hit{File: f, Line: ln + 1, In: in, Text: strings.TrimSpace(line), Start: m == start})
				}
			}
		}
	}
	for i := range out {
		for _, g := range Groups {
			if h := hits[i][g]; len(h) > 0 || g == Sessions || g == Tests {
				if h == nil {
					h = []Hit{}
				}
				out[i].Groups = append(out[i].Groups, Group{Group: g, Hits: h})
			}
		}
	}
	return out, nil
}

var (
	stepRe = regexp.MustCompile(`^\s*-\s+id:\s*["']?([^\s"'#]+)`)
	funcRe = regexp.MustCompile(`^func (?:\([^)]*\) )?(\w+)`)
)

// within is the session step or the Go function line is in, given the one
// the line before was in.
func within(group, in, line string) string {
	switch group {
	case Sessions:
		if !strings.Contains(line, "id:") {
			return in
		}
		if m := stepRe.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	case Tests, Code:
		if strings.HasPrefix(line, "func ") {
			if m := funcRe.FindStringSubmatch(line); m != nil {
				return m[1]
			}
		}
		// The line after a func's closing brace starts a new declaration.
		if line != "" && strings.ContainsAny(line[:1], "cvt/") {
			return ""
		}
	}
	return in
}

// hole stands for a part of a name that is built when the code runs.
const hole = "\x01"

// guarded is a regexp with the text every match of it holds: a line
// without that text is left alone, and most lines lack it.
type guarded struct {
	re    *regexp.Regexp
	needs string
}

func (g guarded) replace(line, with string) string {
	if !strings.Contains(line, g.needs) {
		return line
	}
	return g.re.ReplaceAllString(line, with)
}

var (
	holeRes = []guarded{
		{regexp.MustCompile(`\{\{[^}]*\}\}`), "{{"},                 // Go template action
		{regexp.MustCompile(`\$?\{[^{}\s]*\}`), "{"},                // {project}, ${slug}
		{regexp.MustCompile(`"\s*\+[^+"'` + "`" + `]*\+\s*"`), "+"}, // "a" + x + "b"
		{regexp.MustCompile(`'\s*\+[^+"'` + "`" + `]*\+\s*'`), "+"}, // 'a' + x + 'b'
		{regexp.MustCompile(`%[+#]?[sdvq]`), "%"},                   // a Sprintf verb
	}
	angleRe = regexp.MustCompile(`([/.])<[a-z][a-z0-9 _-]*>`) // /p/<project>/x in prose
)

// hostRe is a URL's scheme and host: the path after it is the route.
var hostRe = regexp.MustCompile(`https?://[^/\s"'<>` + "`" + `]*`)

func normalise(line string) string {
	line = guarded{hostRe, "://"}.replace(line, "")
	for _, g := range holeRes {
		line = g.replace(line, hole)
	}
	line = guarded{angleRe, "<"}.replace(line, "${1}"+hole)
	return strings.ReplaceAll(line, "&amp;", "&")
}

// shellHoleRes are the parts a shell builds, read before normalise: its host
// pattern would eat the end of ${base:-http://host}.
var shellHoleRes = []guarded{
	{regexp.MustCompile(`\$\([^()]*\)`), "$("},         // $(cmd)
	{regexp.MustCompile(`\$\{[^{}]*\}`), "${"},         // ${base}, ${base:-x}
	{regexp.MustCompile(`\$(?:[A-Za-z_]\w*|\d)`), "$"}, // $base, $1
}

func shellNormalise(line string) string {
	for _, g := range shellHoleRes {
		line = g.replace(line, hole)
	}
	return normalise(line)
}

type match int

const (
	none match = iota
	below
	start
	exact
)

// keySet is the literal text of every name, built once per scan: most
// lines name nothing, and the regexps are the cost of a scan. A sweep names
// a hundred or more, so a line is read once for all of them, not once each.
type keySet struct {
	all bool // a wildcard: every line may name it
	// few is every key while there are no more than fewKeys: a
	// strings.Contains each beats a pass of Go over every byte.
	few []string
	// indexed is a set of more: short holds the one-byte keys; pairs the
	// longer ones by their first two bytes, and has marks the pairs it
	// holds (a map lookup per byte would cost more than the scan it saves).
	indexed bool
	short   [256]bool
	has     [1 << 16 / 64]uint64
	pairs   map[uint16][]string
}

// fewKeys is the most keys a line is searched for one by one.
const fewKeys = 8

func newKeySet(names []Name) *keySet {
	ks := &keySet{pairs: map[uint16][]string{}}
	seen := map[string]bool{}
	for _, n := range names {
		k := n.key()
		switch {
		case k == "":
			ks.all = true
		case seen[k]:
		default:
			ks.few = append(ks.few, k)
		}
		seen[k] = true
	}
	if len(ks.few) > fewKeys {
		for _, k := range ks.few {
			ks.index(k)
		}
		ks.few, ks.indexed = nil, true
	}
	return ks
}

// index files k under its first byte or two.
func (ks *keySet) index(k string) {
	switch {
	case len(k) == 1:
		ks.short[k[0]] = true
	default:
		p := uint16(k[0])<<8 | uint16(k[1])
		ks.has[p/64] |= 1 << (p % 64)
		ks.pairs[p] = append(ks.pairs[p], k)
	}
}

// any is whether line holds one of the keys.
func (ks *keySet) any(line string) bool {
	if ks.all {
		return true
	}
	if !ks.indexed {
		for _, k := range ks.few {
			if strings.Contains(line, k) {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(line); i++ {
		if ks.short[line[i]] {
			return true
		}
		if i+1 == len(line) {
			continue
		}
		p := uint16(line[i])<<8 | uint16(line[i+1])
		if ks.has[p/64]&(1<<(p%64)) == 0 {
			continue
		}
		for _, k := range ks.pairs[p] {
			if strings.HasPrefix(line[i:], k) {
				return true
			}
		}
	}
	return false
}

// key is the literal text every line that names n holds: its first segment,
// or a lone query's key; "" for a wildcard.
func (n Name) key() string {
	if len(n.segs) > 0 {
		if strings.ContainsAny(n.segs[0], "*"+hole) {
			return ""
		}
		return n.segs[0]
	}
	k, _, _ := strings.Cut(n.query[0], "=")
	return k
}

// --- routes ---

type routeToken struct {
	segs  []string
	query []string
	// open is a path the code adds to: it ends in / and a + follows.
	open bool
}

var (
	// pathRe takes the word before the first slash too, so a file path
	// (docs/status) is seen as one and left out.
	pathRe = regexp.MustCompile(`([\w.:@~\x01-]*)((?:/[\w.~@%*\x01-]*)+)(\?[^\s"'<>` + "`" + `)]*)?`)
	bareRe = regexp.MustCompile(`(?:^|["'(= ` + "`" + `\x01])(\?[\w-]+=[^\s"'<>` + "`" + `)]*)`)
	addsRe = regexp.MustCompile(`^["'` + "`" + `]\s*\+`)
	restRe = regexp.MustCompile(`(?:\brest\s*==\s*|\b(?:HasPrefix|TrimPrefix|CutPrefix)\(rest,\s*)"([^"]+)"`)
)

func routeTokens(line string, goFile bool) []routeToken {
	var out []routeToken
	var paths [][]int
	if strings.Contains(line, "/") {
		paths = pathRe.FindAllStringSubmatchIndex(line, -1)
	}
	for _, m := range paths {
		lead, p := line[m[2]:m[3]], line[m[4]:m[5]]
		switch {
		case lead != "" && !strings.HasSuffix(lead, hole) && !strings.HasSuffix(lead, ":"):
			continue // a file path
		case m[2] > 0 && line[m[2]-1] == '<':
			continue // a closing tag
		}
		tok := routeToken{}
		if m[6] >= 0 {
			tok.query = splitQuery(line[m[6]+1 : m[7]])
		} else {
			tok.open = strings.HasSuffix(p, "/") && addsRe.MatchString(line[m[1]:])
			p = strings.TrimRight(p, ".")
		}
		tok.segs = routeSegs(p)
		out = append(out, tok)
	}
	if strings.Contains(line, "?") {
		for _, m := range bareRe.FindAllStringSubmatch(line, -1) {
			out = append(out, routeToken{query: splitQuery(m[1][1:])})
		}
	}
	if goFile && strings.Contains(line, "rest") { // the viewer's own route table: rest is the path after /p/<project>/
		for _, m := range restRe.FindAllStringSubmatch(line, -1) {
			out = append(out, routeToken{segs: routeSegs("/" + m[1]), open: strings.HasSuffix(m[1], "/")})
		}
	}
	return out
}

var (
	loopUseRe = regexp.MustCompile(`/p/[^/\s]+/\$\{?(\w+)`)
	forRe     = regexp.MustCompile(`\bfor\s+(\w+)\s+in\s(.*)`)
)

// loopRoutes is the routes a shell script's for loops go through, by line
// index: the list of a loop whose variable is the page in a request
// (for r in lead.json issue/a/approve; … "$base/p/x/$r"). They have no
// leading slash, so routeTokens can't tell them from other words.
func loopRoutes(lines []string) map[int][]routeToken {
	out := map[int][]routeToken{}
	asked := map[string]bool{}
	for _, line := range lines {
		for _, m := range loopUseRe.FindAllStringSubmatch(line, -1) {
			asked[m[1]] = true
		}
	}
	if len(asked) == 0 {
		return out
	}
	listing := false
	for i, line := range lines {
		list := line
		if !listing {
			m := forRe.FindStringSubmatch(line)
			if m == nil || !asked[m[1]] {
				continue
			}
			list = m[2]
		}
		list, _, ended := strings.Cut(list, ";")
		list = strings.TrimRight(list, " \t")
		listing = !ended && strings.HasSuffix(list, `\`)
		for _, word := range strings.Fields(strings.TrimSuffix(list, `\`)) {
			p, q, _ := strings.Cut(shellNormalise(strings.Trim(word, `"'`)), "?")
			out[i] = append(out[i], routeToken{segs: routeSegs("/" + p), query: splitQuery(q)})
		}
	}
	return out
}

// routeSegs is a path's segments without the project's /p/<slug>.
func routeSegs(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	segs := strings.Split(p, "/")
	if segs[0] == "p" && len(segs) > 1 {
		segs = segs[2:]
	}
	return segs
}

func splitQuery(q string) []string {
	q, _, _ = strings.Cut(q, "#")
	return strings.FieldsFunc(q, func(r rune) bool { return r == '&' })
}

func (n Name) matchRoutes(toks []routeToken) match {
	best := none
	for _, t := range toks {
		if m := n.matchRoute(t); m > best {
			best = m
		}
	}
	return best
}

func (n Name) matchRoute(t routeToken) match {
	for _, want := range n.query {
		found := false
		for _, q := range t.query {
			found = found || segMatch(want, q)
		}
		if !found {
			return none
		}
	}
	if len(n.segs) == 0 { // a query alone, on any path
		return exact
	}
	return n.matchSegs(t.segs, t.open, segMatch)
}

// matchSegs compares the name with one written name. A first segment that
// is all hole could be any name, so it counts for none.
func (n Name) matchSegs(segs []string, open bool, same func(a, b string) bool) match {
	if len(segs) == 0 || segs[0] == hole {
		return none
	}
	for i := 0; i < len(segs) && i < len(n.segs); i++ {
		if !same(n.segs[i], segs[i]) {
			return none
		}
	}
	switch {
	case len(segs) == len(n.segs):
		return exact
	case len(segs) < len(n.segs) && open:
		return start
	case len(segs) > len(n.segs) && n.Below:
		return exact
	case len(segs) > len(n.segs):
		return below
	}
	return none
}

// segMatch compares a wanted segment (* is any) with a written one, whose
// holes stand for any text.
func segMatch(want, got string) bool {
	if want == got || want == "*" || want == hole {
		return true
	}
	if !strings.Contains(got, hole) {
		return false
	}
	parts := strings.Split(got, hole)
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	re, err := regexp.Compile("^" + strings.Join(parts, ".*") + "$")
	return err == nil && re.MatchString(want)
}

// --- test ids ---

type idToken struct {
	segs []string
	open bool
}

var idTokenRe = regexp.MustCompile(`[a-z][a-z0-9_\x01-]*(?:\.[a-z0-9_*#\x01-]+)*\.?`)

func idTokens(line string) []idToken {
	var out []idToken
	if !strings.Contains(line, ".") { // every id has a dot
		return nil
	}
	for _, m := range idTokenRe.FindAllStringIndex(line, -1) {
		text := line[m[0]:m[1]]
		if m[0] > 0 && wordByte(line[m[0]-1]) || m[1] < len(line) && wordByte(line[m[1]]) || !strings.Contains(text, ".") {
			continue
		}
		tok := idToken{}
		if strings.HasSuffix(text, ".") {
			text = text[:len(text)-1]
			// A quote after one word and a dot also ends a sentence.
			tok.open = addsRe.MatchString(line[m[1]:]) ||
				strings.Contains(text, ".") && m[1] < len(line) && strings.ContainsRune("\"'`", rune(line[m[1]]))
		}
		tok.segs = strings.Split(text, ".")
		for i, s := range tok.segs {
			if i > 0 && strings.Contains(s, hole) {
				tok.segs[i] = "*"
			}
		}
		if len(tok.segs) < 2 && !tok.open {
			continue
		}
		out = append(out, tok)
	}
	return out
}

func wordByte(b byte) bool {
	return b == '_' || b == '.' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func (n Name) matchIDs(toks []idToken) match {
	best := none
	for _, t := range toks {
		if m := n.matchSegs(t.segs, t.open, testids.Compatible); m > best {
			best = m
		}
	}
	return best
}
