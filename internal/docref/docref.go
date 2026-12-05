// Package docref gives the compact form of a docs page: its outline (each
// heading with its first sentence) or one section, so an agent reads the
// part it needs instead of a 100-200 KB page. It is computed from the docs
// on each call, so there is no copy to keep in step (issue-cli ref).
package docref

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Top are the pages dispatched workers read most, measured from their
// transcripts over the 7 days to 2026-11-15 (by sessions that read them):
// issue-cli ref lists them first. ref --measure measures again.
var Top = []string{
	"CLI/overview.md",
	"departments.md",
	"agent-dispatch.md",
	"workflow.md",
	"Workflow/proof.md",
	"workbench-files.md",
	"UI/workshop-board.md",
	"code-structure.md",
	"patterns/lead-session.md",
	"UI/overview.md",
}

// Page is one docs page.
type Page struct {
	Rel   string // path under the docs dir, slash-separated
	Path  string
	Title string
	Lines []string
}

// Key is the short name ref takes for a page: its file name without .md,
// lowercased; an overview or README page takes its folder's name.
func Key(rel string) string {
	rel = filepath.ToSlash(rel)
	base := strings.TrimSuffix(filepath.Base(rel), ".md")
	if l := strings.ToLower(base); (l == "overview" || l == "readme") && filepath.Dir(rel) != "." {
		base = filepath.Base(filepath.Dir(rel))
	}
	return strings.ToLower(base)
}

// Pages are the markdown pages under dir.
func Pages(dir string) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") && p != dir {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".md") {
			if rel, err := filepath.Rel(dir, p); err == nil {
				out = append(out, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// Resolve finds the page topic names: a key, a path under dir (with or
// without docs/ and .md), or words of its title. On no match the error
// lists the near ones.
func Resolve(dir, topic string) (*Page, error) {
	t := strings.TrimSpace(topic)
	t = strings.TrimPrefix(filepath.ToSlash(t), "docs/")
	pages := Pages(dir)
	try := func(rel string) (*Page, error) { return Load(dir, rel) }
	for _, rel := range pages {
		if strings.EqualFold(rel, t) || strings.EqualFold(strings.TrimSuffix(rel, ".md"), t) {
			return try(rel)
		}
	}
	low := strings.ToLower(t)
	var keyed []string
	for _, rel := range pages {
		if Key(rel) == low {
			keyed = append(keyed, rel)
		}
	}
	if len(keyed) > 0 {
		// The top page wins a shared key (cli: CLI/overview.md).
		sort.SliceStable(keyed, func(i, j int) bool { return rank(keyed[i]) < rank(keyed[j]) })
		return try(keyed[0])
	}
	var near []string
	for _, rel := range pages {
		p, err := Load(dir, rel)
		if err != nil {
			continue
		}
		if strings.Contains(strings.ToLower(p.Title), low) || strings.Contains(strings.ToLower(rel), low) {
			near = append(near, rel)
		}
	}
	if len(near) == 1 {
		return try(near[0])
	}
	if len(near) > 1 {
		return nil, fmt.Errorf("%q names %d pages: %s", topic, len(near), strings.Join(near, ", "))
	}
	return nil, fmt.Errorf("no docs page %q in %s (issue-cli ref lists them)", topic, dir)
}

func rank(rel string) int {
	for i, t := range Top {
		if t == rel {
			return i
		}
	}
	return len(Top)
}

// Load reads the page at rel under dir.
func Load(dir, rel string) (*Page, error) {
	p := filepath.Join(dir, filepath.FromSlash(rel))
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	page := &Page{Rel: rel, Path: p, Lines: strings.Split(strings.TrimRight(string(data), "\n"), "\n")}
	page.Title = frontTitle(page.Lines)
	if page.Title == "" {
		page.Title = strings.TrimSuffix(filepath.Base(rel), ".md")
	}
	return page, nil
}

func frontTitle(lines []string) string {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		for _, l := range lines {
			if h, ok := strings.CutPrefix(l, "# "); ok {
				return strings.TrimSpace(h)
			}
		}
		return ""
	}
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "---" {
			break
		}
		if v, ok := strings.CutPrefix(l, "title:"); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// Heading is one heading of a page with where its section runs.
type Heading struct {
	Level      int
	Text       string
	Line, End  int // 0-based first line, and the line after the section
	FirstWords string
}

var headingRe = regexp.MustCompile(`^(#{2,4})\s+(.+?)\s*#*\s*$`)

// Headings are the page's ## to #### headings, outside code fences, each
// with its section's end and its first sentence.
func (p *Page) Headings() []Heading {
	var hs []Heading
	fence := false
	start := bodyStart(p.Lines)
	for i := start; i < len(p.Lines); i++ {
		l := p.Lines[i]
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		if m := headingRe.FindStringSubmatch(l); m != nil {
			hs = append(hs, Heading{Level: len(m[1]), Text: m[2], Line: i})
		}
	}
	for i := range hs {
		hs[i].End = len(p.Lines)
		for j := i + 1; j < len(hs); j++ {
			if hs[j].Level <= hs[i].Level {
				hs[i].End = hs[j].Line
				break
			}
		}
		next := len(p.Lines)
		if i+1 < len(hs) {
			next = hs[i+1].Line
		}
		hs[i].FirstWords = firstSentence(p.Lines[hs[i].Line+1 : next])
	}
	return hs
}

func bodyStart(lines []string) int {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return 0
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return i + 1
		}
	}
	return 0
}

// sentenceMax caps an outline line's sentence.
const sentenceMax = 160

// firstSentence is the first sentence of the first prose paragraph in
// lines (not a table, code, image or list), cut at sentenceMax.
func firstSentence(lines []string) string {
	fence := false
	var para []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		if t == "" {
			if len(para) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(t, "|") || strings.HasPrefix(t, "![") || strings.HasPrefix(t, "<") {
			if len(para) > 0 {
				break
			}
			continue
		}
		t = strings.TrimLeft(t, "-*0123456789. ")
		para = append(para, t)
	}
	s := strings.Join(para, " ")
	if i := sentenceEnd(s); i > 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > sentenceMax {
		s = string(r[:sentenceMax-1]) + "…"
	}
	return s
}

// sentenceEnd is the index just after the first ". " (or the end).
func sentenceEnd(s string) int {
	for i := 0; i+1 < len(s); i++ {
		if (s[i] == '.' || s[i] == ':') && s[i+1] == ' ' && i > 20 {
			return i + 1
		}
	}
	return len(s)
}

// Outline is the page's compact form: its title and size, then each
// heading (indented by level) with its first sentence and line.
func (p *Page) Outline(sectionCmd string) string {
	var b strings.Builder
	size := 0
	for _, l := range p.Lines {
		size += len(l) + 1
	}
	fmt.Fprintf(&b, "%s (docs/%s, %d lines, %d KB)\n", p.Title, p.Rel, len(p.Lines), (size+1023)/1024)
	if s := firstSentence(p.Lines[bodyStart(p.Lines):min(len(p.Lines), firstHeadingLine(p))]); s != "" {
		fmt.Fprintf(&b, "%s\n", s)
	}
	b.WriteString("\n")
	for _, h := range p.Headings() {
		indent := strings.Repeat("  ", h.Level-2)
		line := fmt.Sprintf("%s%s %s  [L%d]", indent, strings.Repeat("#", h.Level), h.Text, h.Line+1)
		if h.FirstWords != "" {
			line += " — " + h.FirstWords
		}
		b.WriteString(line + "\n")
	}
	if sectionCmd != "" {
		fmt.Fprintf(&b, "\nOne section in full: %s\n", sectionCmd)
	}
	return b.String()
}

func firstHeadingLine(p *Page) int {
	if hs := p.Headings(); len(hs) > 0 {
		return hs[0].Line
	}
	return len(p.Lines)
}

// Anchor is the section a link's #anchor names, in full. The id a docs page
// gives a heading and the one GitHub gives it differ only in the marks they
// keep, so letters and digits decide; "-1" after a heading's id is its second
// copy. The leading # may be left out.
func (p *Page) Anchor(anchor string) (string, error) {
	anchor = strings.TrimPrefix(anchor, "#")
	base, nth := anchor, 0
	if i := strings.LastIndex(anchor, "-"); i > 0 {
		if n, err := strconv.Atoi(anchor[i+1:]); err == nil && n > 0 {
			base, nth = anchor[:i], n
		}
	}
	hs := p.Headings()
	// A heading that ends in a number itself comes before the copy reading.
	for _, try := range []struct {
		id  string
		nth int
	}{{anchor, 0}, {base, nth}} {
		want, seen := anchorKey(try.id), 0
		for _, h := range hs {
			if want == "" || anchorKey(h.Text) != want {
				continue
			}
			if seen == try.nth {
				return p.text(h), nil
			}
			seen++
		}
	}
	return "", fmt.Errorf("no heading in docs/%s has the anchor %q; its sections: %s", p.Rel, "#"+anchor, p.topSections(hs))
}

// anchorKey is s's ASCII letters and digits, lowercased: what a heading and
// its anchor share.
func anchorKey(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		}
		return -1
	}, s)
}

// topSections names the page's ## headings.
func (p *Page) topSections(hs []Heading) string {
	var names []string
	for _, h := range hs {
		if h.Level == 2 {
			names = append(names, h.Text)
		}
	}
	return strings.Join(names, " · ")
}

// text is a heading's section with its line range.
func (p *Page) text(h Heading) string {
	return fmt.Sprintf("docs/%s lines %d-%d:\n\n%s\n", p.Rel, h.Line+1, h.End, strings.Join(p.Lines[h.Line:h.End], "\n"))
}

// Section is the section whose heading holds every word (case-insensitive),
// in full; the first such heading wins, an exact match first, then, for a
// single word, the heading whose anchor it is (ui-checks: "UI checks"),
// then the heading that holds every word's stem (sessions: "session").
// When no heading holds them, the section whose own text (up to its next
// heading) holds the words as a phrase most often wins: a rule written in a
// paragraph ("git in tests") is found under the heading it sits in.
func (p *Page) Section(words []string) (string, error) {
	out, err := p.HeadingSection(words)
	if err == nil {
		return out, nil
	}
	if out, ok := p.bodySection(words); ok {
		return out, nil
	}
	return "", err
}

// bodySection is the section whose own lines hold the words as one phrase
// (case-insensitive, a hyphen as good as a space, not inside a longer word:
// "test cache" finds test-cache.txt) most often; the first wins a tie. The
// line before it says the words were found in its text, and the last line
// names the other sections that hold them.
func (p *Page) bodySection(words []string) (string, bool) {
	phrase := phraseKey(strings.Join(words, " "))
	if strings.TrimSpace(phrase) == "" {
		return "", false
	}
	hs := p.Headings()
	pick, best := -1, 0
	counts := make([]int, len(hs))
	for i, h := range hs {
		next := len(p.Lines)
		if i+1 < len(hs) {
			next = hs[i+1].Line
		}
		n := 0
		for _, l := range p.Lines[h.Line+1 : next] {
			n += phraseCount(phraseKey(l), phrase)
		}
		counts[i] = n
		if n > best {
			pick, best = i, n
		}
	}
	if pick < 0 {
		return "", false
	}
	h := hs[pick]
	times := "once"
	if best > 1 {
		times = fmt.Sprintf("%d times", best)
	}
	out := fmt.Sprintf("docs/%s lines %d-%d (no heading holds %q; this section's text does, %s):\n\n%s\n", p.Rel, h.Line+1, h.End, strings.Join(words, " "), times, strings.Join(p.Lines[h.Line:h.End], "\n"))
	var also []string
	for i, n := range counts {
		if n > 0 && i != pick {
			also = append(also, fmt.Sprintf("%s [L%d] (%d)", hs[i].Text, hs[i].Line+1, n))
		}
	}
	if len(also) > 0 {
		out += "\nAlso in: " + strings.Join(also, " · ") + "\n"
	}
	return out, true
}

// phraseKey is s lowercased with hyphens as spaces, so "stand-in" and
// "stand in" match.
func phraseKey(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "-", " ")
}

// phraseCount is how often phrase stands in s as words of its own: not
// with a letter or digit just before or after it ("git" is not in "digit").
func phraseCount(s, phrase string) int {
	n := 0
	for i := 0; ; {
		j := strings.Index(s[i:], phrase)
		if j < 0 {
			return n
		}
		start, end := i+j, i+j+len(phrase)
		if !wordByte(s, start-1) && !wordByte(s, end) {
			n++
		}
		i = start + 1
	}
}

func wordByte(s string, i int) bool {
	if i < 0 || i >= len(s) {
		return false
	}
	c := s[i]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// HeadingSection is Section by headings only: the section whose heading
// holds every word, or an error naming the page's sections.
func (p *Page) HeadingSection(words []string) (string, error) {
	want := strings.ToLower(strings.Join(words, " "))
	hs := p.Headings()
	pick := -1
	for i, h := range hs {
		if strings.EqualFold(h.Text, want) {
			pick = i
			break
		}
	}
	if pick < 0 && len(words) == 1 {
		if out, err := p.Anchor(words[0]); err == nil {
			return out, nil
		}
	}
	if pick < 0 {
		for i, h := range hs {
			text := strings.ToLower(h.Text)
			all := true
			for _, w := range words {
				if !strings.Contains(text, strings.ToLower(w)) {
					all = false
					break
				}
			}
			if all {
				pick = i
				break
			}
		}
	}
	if pick < 0 {
		pick = headingByStem(hs, words)
	}
	if pick < 0 {
		return "", fmt.Errorf("no heading in docs/%s holds %q; its sections: %s", p.Rel, strings.Join(words, " "), p.topSections(hs))
	}
	return p.text(hs[pick]), nil
}

// headingByStem is the first heading that holds every word's stem, or -1:
// a plural finds the singular heading ("fresh sessions": "Fresh session per
// stage"). It is tried after the words as given, so a heading that holds
// them as written still wins.
func headingByStem(hs []Heading, words []string) int {
	for i, h := range hs {
		text := strings.ToLower(h.Text)
		all := true
		for _, w := range words {
			if !strings.Contains(text, stem(w)) {
				all = false
				break
			}
		}
		if all {
			return i
		}
	}
	return -1
}

// stem is w lowercased without an English plural ending: "sessions" is
// "session", "entries" "entry", "processes" "process", "branches"
// "branch". A word of three letters or fewer, or one ending in "ss", "us"
// or "is", stays as it is.
func stem(w string) string {
	w = strings.ToLower(w)
	if len(w) <= 3 {
		return w
	}
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "sses"), strings.HasSuffix(w, "xes"),
		strings.HasSuffix(w, "ches"), strings.HasSuffix(w, "shes"):
		return w[:len(w)-2]
	case strings.HasSuffix(w, "ss"), strings.HasSuffix(w, "us"), strings.HasSuffix(w, "is"):
		return w
	case strings.HasSuffix(w, "s"):
		return w[:len(w)-1]
	}
	return w
}
