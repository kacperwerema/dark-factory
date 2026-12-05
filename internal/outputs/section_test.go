package outputs

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func addDoc(t *testing.T, p *tracker.Project, name, body string) *Output {
	t.Helper()
	src := filepath.Join(t.TempDir(), name)
	writeFile(t, src, body)
	o, err := Add(p, AddInput{Department: "marketing", Title: name, Kind: "report", File: src}, now)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestAppendSectionKeepsEarlierBytes(t *testing.T) {
	for name, c := range map[string]struct{ old, want string }{
		"ends in a newline":    {"# R\n\ntext\n", "# R\n\ntext\n\n## Follow-ups\n\n- one\n"},
		"no newline":           {"# R\n\ntext", "# R\n\ntext\n\n## Follow-ups\n\n- one\n"},
		"blank line, spaces":   {"# R  \n\n\ttext  \n\n", "# R  \n\n\ttext  \n\n## Follow-ups\n\n- one\n"},
		"CRLF":                 {"# R\r\n\r\ntext\r\n", "# R\r\n\r\ntext\r\n\n## Follow-ups\n\n- one\n"},
		"heading in a fence":   {"# R\n\n```\n## Follow-ups\n```\n", "# R\n\n```\n## Follow-ups\n```\n\n## Follow-ups\n\n- one\n"},
		"frontmatter comment":  {"---\n# follow-ups\na: b\n---\n# R\n", "---\n# follow-ups\na: b\n---\n# R\n\n## Follow-ups\n\n- one\n"},
		"a longer heading":     {"## Follow-ups, filed\n", "## Follow-ups, filed\n\n## Follow-ups\n\n- one\n"},
		"no heading, no bytes": {"", "## Follow-ups\n\n- one\n"},
	} {
		t.Run(name, func(t *testing.T) {
			p := project(t)
			o := addDoc(t, p, "report.md", c.old)
			if _, err := Review(p, o.ID, StateApproved, "ok", "on the shelf", "owner", now); err != nil {
				t.Fatal(err)
			}
			v2, err := AppendSection(p, o.ID, "Follow-ups", "- one\n", "adds follow-ups", "agent-x", now.Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if v2.Version() != 2 || v2.State != StateReview || v2.Versions[1].Note != "adds follow-ups" || v2.Versions[1].By != "agent-x" {
				t.Errorf("v2 = %+v", v2)
			}
			if want := "marketing/" + o.ID + "-v2-report.md"; v2.File != want {
				t.Errorf("v2 file = %q, want %q", v2.File, want)
			}
			got, _ := os.ReadFile(LocalPath(p, v2))
			if !bytes.HasPrefix(got, []byte(c.old)) || string(got) != c.want {
				t.Errorf("v2 = %q, want %q", got, c.want)
			}
			if old, _ := os.ReadFile(LocalPath(p, o)); string(old) != c.old {
				t.Errorf("v1 changed: %q", old)
			}
		})
	}
}

// A third version starts from the second, keeps its name, and a sub-section
// with its own # run keeps its level.
func TestAppendSectionBuildsOnTheNewestVersion(t *testing.T) {
	p := project(t)
	o := addDoc(t, p, "report.md", "# R\n")
	if _, err := AppendSection(p, o.ID, "A", "one\n\n### Sources\n\n- x", "", "agent", now); err != nil {
		t.Fatal(err)
	}
	v3, err := AppendSection(p, o.ID, "### B ###", "two", "", "agent", now)
	if err != nil {
		t.Fatal(err)
	}
	if want := "marketing/" + o.ID + "-v3-report.md"; v3.File != want {
		t.Errorf("v3 file = %q, want %q", v3.File, want)
	}
	got, _ := os.ReadFile(LocalPath(p, v3))
	if want := "# R\n\n## A\n\none\n\n### Sources\n\n- x\n\n### B ###\n\ntwo\n"; string(got) != want {
		t.Errorf("v3 = %q, want %q", got, want)
	}
}

func TestAppendSectionRefusals(t *testing.T) {
	const doc = "# R\n\n## Follow-ups\n\nx\n\nSet  Text\n---\n"
	for name, c := range map[string]struct{ old, heading, body, want string }{
		"same heading":       {doc, "Follow-ups", "y", "already has the heading"},
		"case and spacing":   {doc, "  FOLLOW-UPS ", "y", "already has the heading"},
		"another level":      {doc, "### Follow-ups", "y", "already has the heading"},
		"the title":          {doc, "R", "y", "already has the heading"},
		"underlined heading": {doc, "Set Text", "y", "already has the heading"},
		"no text":            {doc, "New", " \n", "no text"},
		"empty heading":      {doc, "##", "y", "not a heading"},
		"two lines":          {doc, "A\nB", "y", "not a heading"},
		"seven hashes":       {doc, "####### A", "y", "not a heading"},
		"heading repeated":   {doc, "New", "## New\n\ny", "its own level or above"},
		"second section":     {doc, "New", "y\n\n## More\n\nz", "its own level or above"},
		"open code block":    {"# R\n\n```\ncode\n", "New", "y", "would not show"},
		"open comment":       {"# R\n\n<!-- todo\n", "New", "y", "would not show"},
	} {
		t.Run(name, func(t *testing.T) {
			p := project(t)
			o := addDoc(t, p, "report.md", c.old)
			if _, err := AppendSection(p, o.ID, c.heading, c.body, "", "agent", now); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
			list, _ := Load(p)
			if list[0].Version() != 1 {
				t.Errorf("a refused append made v%d", list[0].Version())
			}
		})
	}

	p := project(t)
	text := addDoc(t, p, "notes.txt", "x\n")
	link, _ := Add(p, AddInput{Department: "marketing", Title: "Link", Kind: "page", URL: "https://acme.example"}, now)
	gone := addDoc(t, p, "gone.md", "# G\n")
	if err := os.Remove(LocalPath(p, gone)); err != nil {
		t.Fatal(err)
	}
	out := addDoc(t, p, "out.md", "# O\n")
	if _, err := Review(p, out.ID, StateApproved, "ok", "on the shelf", "owner", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(p, out.ID, "", "agent", now); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		text.ID: "not markdown", link.ID: "not a file", gone.ID: "reading the newest version", out.ID: "is published", "o-none": "no output",
	} {
		if _, err := AppendSection(p, id, "New", "y", "", "agent", now); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", id, err, want)
		}
	}
}
