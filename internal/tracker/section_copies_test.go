package tracker

import (
	"reflect"
	"strings"
	"testing"
)

// A body that opens with its own heading twice writes it once
// (cli/append-without-section-of-a-body-that-starts-with-clarify-on-an-issue).
func TestAppendCollapsesARepeatedOpeningHeading(t *testing.T) {
	const base = "## Design\nP"
	const want = "## Design\nP\n## Clarify\n\n### Q1. x\n"
	for name, text := range map[string]string{
		"once":              "## Clarify\n\n### Q1. x",
		"twice":             "## Clarify\n## Clarify\n\n### Q1. x",
		"blank lines apart": "## Clarify\n\n\n## Clarify\n\n### Q1. x",
		"three, other case": "## clarify\n## CLARIFY\n## Clarify\n\n### Q1. x",
	} {
		t.Run(name, func(t *testing.T) {
			got, changed, err := AppendIssueBody(base, text)
			if err != nil || !changed || got != want {
				t.Fatalf("AppendIssueBody = %q, %v, %v; want %q", got, changed, err, want)
			}
			// Into the section it made, the block merges as a single one does.
			got, _, err = AppendIssueBody("## Clarify\nQ0\n", strings.ReplaceAll(text, "Q1. x", "Q2. y"))
			if want := "## Clarify\nQ0\n\n### Q2. y\n"; err != nil || got != want {
				t.Fatalf("into an existing section = %q, %v; want %q", got, err, want)
			}
			got, _, err = AppendIssueBodyToSection(base, "Clarify", text, false)
			if n := strings.Count(strings.ToLower(got), "## clarify\n"); err != nil || n != 1 {
				t.Fatalf("--section: %d headings, %v in\n%s", n, err, got)
			}
		})
	}
	// A different level or a heading with text under it is no repeat.
	for _, text := range []string{"## Clarify\n### Clarify\n- a", "## Clarify\nintro\n\n## Clarify\n- a", "```\n## Clarify\n## Clarify\n```"} {
		got, _, err := AppendIssueBody(base, text)
		if err != nil || got != base+"\n"+text+"\n" {
			t.Fatalf("AppendIssueBody(%q) = %q, %v", text, got, err)
		}
	}
}

func TestDropSectionCopies(t *testing.T) {
	cases := []struct {
		name, body, section string
		text                *string
		want                string
		dropped             []string
	}{
		{
			name:    "the first copy keeps its text",
			body:    "## Design\nP\n\n## Clarify\n### Q1\nassumed\n\n## Clarify\n\n### Q1\nopen\n\n## Decisions\nD\n",
			section: "Clarify",
			want:    "## Design\nP\n\n## Clarify\n### Q1\nassumed\n\n## Decisions\nD\n",
			dropped: []string{"## Clarify (line 8, 2 lines of text)"},
		},
		{
			name:    "an empty first copy and a new body",
			body:    "## Clarify\n## Clarify\n\n### Q1\nopen\n",
			section: "## Clarify",
			text:    ptr("### Q1\nnew"),
			want:    "## Clarify\n### Q1\nnew\n",
			dropped: []string{"## Clarify (line 2, 2 lines of text)"},
		},
		{
			name:    "a deeper heading of the name is no copy",
			body:    "## Design\n### Clarify\nsee below\n\n## Clarify\nA\n\n## Clarify\nB\n",
			section: "Clarify",
			want:    "## Design\n### Clarify\nsee below\n\n## Clarify\nA\n",
			dropped: []string{"## Clarify (line 8, 1 line of text)"},
		},
		{
			name:    "the same subheading in another section stays",
			body:    "## A\n### Risks\n1\n\n### Risks\n2\n\n## B\n### Risks\n3\n",
			section: "### Risks",
			want:    "## A\n### Risks\n1\n\n## B\n### Risks\n3\n",
			dropped: []string{"### Risks (line 5, 1 line of text)"},
		},
		{
			name:    "the parent that holds it twice, not the first that holds it",
			body:    "## A\n### Risks\n1\n\n## B\n### Risks\n2\n\n### Risks\n3\n",
			section: "### Risks",
			want:    "## A\n### Risks\n1\n\n## B\n### Risks\n2\n",
			dropped: []string{"### Risks (line 9, 1 line of text)"},
		},
		{
			name:    "a heading in fenced code is no copy",
			body:    "## A\n1\n\n```\n## A\n```\n\n## A\n2\n",
			section: "A",
			want:    "## A\n1\n\n```\n## A\n```\n",
			dropped: []string{"## A (line 8, 1 line of text)"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, dropped, err := DropSectionCopies(tc.body, tc.section, tc.text)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("body\n%q, want\n%q", got, tc.want)
			}
			if !reflect.DeepEqual(dropped, tc.dropped) {
				t.Errorf("dropped %q, want %q", dropped, tc.dropped)
			}
		})
	}
}

func TestDropSectionCopiesRefuses(t *testing.T) {
	for _, tc := range []struct{ name, body, section, want string }{
		{"no section", "## A\n1\n", "B", "no section matching"},
		{"one section", "## A\n1\n", "A", "no second copy"},
		{"only under different parents", "## A\n### R\n1\n\n## B\n### R\n2\n", "R", "no second copy"},
		{"only a deeper one", "## A\n### B\n1\n\n## B\n2\n", "B", "no second copy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := DropSectionCopies(tc.body, tc.section, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) || got != tc.body {
				t.Fatalf("DropSectionCopies = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// The refusals name the call that keeps one copy, only when there is a copy
// to drop.
func TestMultipleSectionRefusalsNameDropCopies(t *testing.T) {
	const twice = "## A\n1\n\n## A\n2\n"
	const apart = "## A\n### R\n1\n\n## B\n### R\n2\n"
	for _, tc := range []struct {
		body, section string
		want          bool
	}{{twice, "A", true}, {apart, "R", false}} {
		_, _, appendErr := AppendIssueBodyToSection(tc.body, tc.section, "x", false)
		_, _, replaceErr := ReplaceIssueBodySection(tc.body, tc.section, "x", false)
		_, _, lineErr := ReplaceSectionLine(tc.body, tc.section, 1, 1, nil, "x")
		for i, err := range []error{appendErr, replaceErr, lineErr} {
			if err == nil || strings.Contains(err.Error(), "--drop-copies") != tc.want {
				t.Errorf("%s, call %d: err = %v, --drop-copies wanted: %v", tc.section, i, err, tc.want)
			}
		}
	}
	_, _, err := AppendIssueBody(twice, "## A\n- x")
	if err == nil || !strings.Contains(err.Error(), "--drop-copies") {
		t.Errorf("append without --section: %v", err)
	}
}

func ptr(s string) *string { return &s }
