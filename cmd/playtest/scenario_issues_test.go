package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeScenario writes a scenario whose tracker file UI/gated.md has a title
// that gives another slug, plus one generated issue.
func writeScenario(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for p, text := range map[string]string{
		"demo/scenario.yaml":       "project: {slug: shop}\ngenerate:\n  - {count: 2, dir: Core, title: Row %d, status: idea}\n",
		"demo/tracker/UI/gated.md": "---\ntitle: Gated approval\nstatus: idea\n---\n\nx\n",
	} {
		p = filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func validateIn(t *testing.T, scenarios, steps string) string {
	t.Helper()
	s, errs := LoadSession(writeSession(t, "session: bad\nissue: some/issue\nscenario: demo\nsteps:\n"+steps))
	if s == nil {
		t.Fatal(errs)
	}
	errs = append(errs, (&Validator{ScenarioDir: scenarios}).Validate(s)...)
	var all []string
	for _, e := range errs {
		all = append(all, e.Error())
	}
	return strings.Join(all, "\n")
}

// A path to an issue the scenario's board doesn't have is an error on its
// line, with the slug it should have been.
func TestValidateIssuePathTheScenarioLacks(t *testing.T) {
	dir := writeScenario(t)
	text := validateIn(t, dir, `  - id: TP1
    title: wrong slugs
    setup:
      - open: /p/{project}/issue/ui/gated
    act:
      - post: { path: "/p/shop/issue/ui/gated-aproval/comments", json: { text: x } }
      - wait_for: { http: { path: "/p/{project}/issue/core/row-3?tab=x", status: 200 } }
    checks:
      - http: { path: "/p/{project}/issue/zzz", status: 200 }
`)
	for _, want := range []string{
		`bad.yaml:8: issue path "/p/{project}/issue/ui/gated": scenario "demo" has no issue ui/gated; its file is ui/gated.md but the slug comes from the title: ui/gated-approval`,
		`bad.yaml:10: issue path "/p/shop/issue/ui/gated-aproval/comments"`,
		`did you mean ui/gated-approval?`,
		`bad.yaml:11: issue path "/p/{project}/issue/core/row-3?tab=x": scenario "demo" has no issue core/row-3`,
		`bad.yaml:13: issue path "/p/{project}/issue/zzz"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if n := strings.Count(text, "issue path"); n != 4 {
		t.Errorf("want 4 issue path errors, got %d:\n%s", n, text)
	}
}

// What the check must let pass: the board's slugs and addresses under them,
// an issue the session makes, an address it expects to be refused, and
// another project's.
func TestValidateIssuePathAllows(t *testing.T) {
	dir := writeScenario(t)
	if text := validateIn(t, dir, `  - id: TP1
    title: fine
    setup:
      - open: /p/{project}/issue/ui/gated-approval#top
      - open: /p/shop/issue/core/row-2
      - open: /p/other/issue/ui/nothing
    act:
      - post: { path: "/p/{project}/issue/ui/gated-approval/comments", json: { text: x } }
      - type: { target: issues.create.title, text: "Print labels" }
      - open: /p/{project}/issue/print-labels
      - cli: [create, --title, "Made by cli", --system, UI]
      - open: /p/{project}/issue/ui/made-by-cli
      - write: { path: issues/UI/w.md, text: "---\ntitle: Written one\nstatus: idea\n---\n" }
      - open: /p/{project}/issue/ui/written-one
    checks:
      - http: { path: "/p/{project}/issue/ui/gone", status: 404 }
`); text != "" {
		t.Errorf("want no errors, got:\n%s", text)
	}
	// A made issue named like a folder doesn't open the whole folder.
	if text := validateIn(t, dir, `  - id: TP1
    title: folder
    act:
      - type: { target: issues.create.title, text: "UI" }
      - open: /p/{project}/issue/ui/nothing
    checks: [{ visible: issues.page }]
`); !strings.Contains(text, "no issue ui/nothing") {
		t.Errorf("want ui/nothing refused, got:\n%s", text)
	}
}
