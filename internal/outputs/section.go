package outputs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// AppendSection records a new version of a markdown file or --path output: the newest
// version's bytes as they are, then a section titled heading with body. A
// heading the document already has is refused (replacing a section is
// Revise's, with the whole file), as is everything Revise refuses.
func AppendSection(p *tracker.Project, id, heading, body, note, by string, now time.Time, opts ...ReviseOptions) (*Output, error) {
	var opt ReviseOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	list, _ := Load(p)
	o, err := Find(list, id)
	if err != nil {
		return nil, err
	}
	if err := checkRevisable(p, o, opt); err != nil {
		return nil, err
	}
	if !o.IsMarkdown() {
		return nil, fmt.Errorf("output %s is not markdown (%s): a section can't be appended; pass the new version with --file", o.ID, filepath.Base(o.Where()))
	}
	old, err := os.ReadFile(LocalPath(p, o))
	if err != nil {
		return nil, fmt.Errorf("reading the newest version of %s: %w", o.ID, err)
	}
	next, err := withSection(old, heading, body)
	if err != nil {
		return nil, fmt.Errorf("output %s v%d: %w", o.ID, o.Version(), err)
	}
	dir, err := os.MkdirTemp("", "issue-cli-output-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, plainName(o))
	if err := os.WriteFile(src, next, 0o600); err != nil {
		return nil, err
	}
	return revise(p, o, src, note, by, now, opt)
}

// plainName is the newest version's file name without the id (and version)
// prefix copyFile gave it.
func plainName(o *Output) string {
	if o.File == "" { // a --path output's first revise
		return filepath.Base(filepath.FromSlash(o.Path))
	}
	name := filepath.Base(filepath.FromSlash(o.File))
	if v := o.Version(); v > 1 {
		if rest, ok := strings.CutPrefix(name, fmt.Sprintf("%s-v%d-", o.ID, v)); ok {
			return rest
		}
	}
	return strings.TrimPrefix(name, o.ID+"-")
}

// docHeading is a heading as the reader sees it: its level and its text with
// case and white space folded.
type docHeading struct {
	level int
	key   string
}

// docHeadings are the headings of a markdown document, in order, by the
// reader's own parser: a "#" line in a code block or frontmatter is none.
func docHeadings(src []byte) []docHeading {
	if _, body, ok := splitFrontmatter(src); ok {
		src = body
	}
	var out []docHeading
	_ = ast.Walk(markdown().Parser().Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if h, ok := n.(*ast.Heading); ok && entering {
			out = append(out, docHeading{h.Level, strings.ToLower(FoldSpace(string(h.Text(src))))}) //nolint:staticcheck // the heading's plain text
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return out
}

// withSection is old, unchanged, followed by the section.
func withSection(old []byte, heading, body string) ([]byte, error) {
	line, body := strings.TrimSpace(heading), strings.Trim(body, "\r\n")
	if !strings.HasPrefix(line, "#") {
		line = "## " + line
	}
	named := docHeadings([]byte(line))
	if strings.ContainsAny(line, "\r\n") || len(named) != 1 || named[0].key == "" {
		return nil, fmt.Errorf("%q is not a heading: give one line, \"Follow-ups\" or \"### Follow-ups\"", heading)
	}
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("the section has no text")
	}
	had := docHeadings(old)
	for _, h := range had {
		if h.key == named[0].key {
			return nil, fmt.Errorf("it already has the heading %q: appending would make it twice. Take another heading, or change that section in the whole file (output show --text prints it) and pass it with --file", strings.TrimLeft(line, "# "))
		}
	}
	inBody := docHeadings([]byte(body))
	for _, h := range inBody {
		if h.level <= named[0].level {
			return nil, fmt.Errorf("the section's text has a heading of its own level or above (%q): leave the section's heading out of the text, and append one section per call", h.key)
		}
	}
	next := append(slices.Clone(old), gap(old)...)
	next = append(next, line+"\n\n"+body+"\n"...)
	// An open code block or HTML comment at the end of old would swallow
	// the section.
	if want := append(append(had, named[0]), inBody...); !slices.Equal(docHeadings(next), want) {
		return nil, errors.New("the section would not show as one at its end (an open code block or HTML comment there?): pass the whole new version with --file")
	}
	return next, nil
}

// gap is what is missing between old's end and a heading after a blank line.
func gap(old []byte) string {
	s := strings.ReplaceAll(string(old), "\r\n", "\n")
	switch {
	case strings.TrimSpace(s) == "" || strings.HasSuffix(s, "\n\n"):
		return ""
	case strings.HasSuffix(s, "\n"):
		return "\n"
	}
	return "\n\n"
}
