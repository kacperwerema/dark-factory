package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/testids"
)

// repoDir is the repo root as seen from this package's tests.
func repoDir(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// TestRepoSessionsValid is `make playtest-check` without the issue lookup:
// every committed session must validate.
func TestRepoSessionsValid(t *testing.T) {
	repo := repoDir(t)
	all, errs := LoadSessions(filepath.Join(repo, "playtest", "sessions"))
	if len(all) == 0 {
		t.Fatal("no sessions found in playtest/sessions")
	}
	v := &Validator{ScenarioDir: filepath.Join(repo, "playtest", "scenarios")}
	for _, s := range all {
		errs = append(errs, v.Validate(s)...)
	}
	for _, e := range errs {
		t.Error(e)
	}
}

func writeSession(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestValidateCatchesMistakes(t *testing.T) {
	p := writeSession(t, `session: bad
issue: some/issue
scenario: basic
session_checks:
  viewports: [1440x900, tiny]
  layout: [no_clipping, no_wobble]
steps:
  - id: TP1
    title: unknown things
    setup:
      - open: /p/{project}/
      - teleport: somewhere
    checks:
      - visible: issues.shelv.backlog
      - glows: issues.page
  - id: TP1
    title: duplicate id, and checks nothing
  - id: not-an-id
    title: bad id
    checks:
      - count: { pattern: issues.crate.* }
  - id: TP3
    title: judgement without do
    from: TP9
    expect: looks right
`)
	s, errs := LoadSession(p)
	if len(errs) > 0 {
		t.Fatalf("parse errors: %v", errs)
	}
	v := &Validator{ScenarioDir: filepath.Join(repoDir(t), "playtest", "scenarios")}
	errs = v.Validate(s)
	var all []string
	for _, e := range errs {
		all = append(all, e.Error())
	}
	text := strings.Join(all, "\n")
	for _, want := range []string{
		`viewport "tiny"`,
		`unknown rule "no_wobble"`,
		`bad.yaml:12: unknown action "teleport"`,
		`unknown target "issues.shelv.backlog"`,
		`did you mean "issues.shelf.*"`,
		`unknown check "glows"`,
		`duplicate step id "TP1"`,
		`step TP1 checks nothing`,
		`step id "not-an-id" is not a checkbox id`,
		`count: want {pattern, within?, equals|min|max}`,
		`judgement step TP3 needs do:`,
		`from: "TP9" must name an earlier step`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing error %q in:\n%s", want, text)
		}
	}
}

func TestValidateStepIDsAgainstIssue(t *testing.T) {
	p := writeSession(t, `session: bad
issue: some/issue
scenario: basic
steps:
  - id: TP2
    title: real box
    checks: [{ visible: issues.page }]
  - id: TP7
    title: not in the issue
    checks: [{ visible: issues.page }]
`)
	s, _ := LoadSession(p)
	v := &Validator{
		ScenarioDir: filepath.Join(repoDir(t), "playtest", "scenarios"),
		Checklist:   func(string) (map[string]string, bool) { return map[string]string{"TP2": "Test Plan"}, true },
	}
	errs := v.Validate(s)
	if len(errs) != 1 {
		t.Fatalf("want 1 error, got %v", errs)
	}
	if !strings.Contains(errs[0].Error(), `step id "TP7" is not a checkbox in some/issue`) {
		t.Errorf("got %v", errs[1])
	}

	v.Checklist = nil
	if errs := v.Validate(s); len(errs) != 0 {
		t.Errorf("with no board read the step ids are checked for shape only, got %v", errs)
	}
}

// TestEverySessionNamesAnExistingIssue: with the board read, a session whose
// issue: is not on it fails and names the board's nearest slug; one
// repointed to a live issue with its old slug in issue_was: passes, its step
// ids (the old issue's boxes) checked for shape only. make playtest-check
// runs this over every session against the live board.
func TestEverySessionNamesAnExistingIssue(t *testing.T) {
	const steps = `scenario: basic
steps:
  - id: TP7
    title: a box of the issue the session was written for
    checks: [{ visible: issues.page }]
`
	board := map[string]map[string]string{"ui/the-evidence-tab-says-what-is-proven": {"AC1": "Acceptance criteria"}, "cli/other": {}}
	v := &Validator{
		ScenarioDir: filepath.Join(repoDir(t), "playtest", "scenarios"),
		Checklist: func(slug string) (map[string]string, bool) {
			ids, ok := board[slug]
			return ids, ok
		},
		Nearest: func(slug string) string {
			return nearestSlug(slug, []string{"cli/other", "ui/the-evidence-tab-says-what-is-proven"})
		},
	}
	dead, _ := LoadSession(writeSession(t, "session: bad\nissue: ui/evidence-tab-proof-shots-and-criteria\n"+steps))
	errs := v.Validate(dead)
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), `issue "ui/evidence-tab-proof-shots-and-criteria" is not on the board (nearest: ui/the-evidence-tab-says-what-is-proven)`) {
		t.Fatalf("a dead issue: want one error naming the nearest slug, got %v", errs)
	}
	repointed, _ := LoadSession(writeSession(t, "session: bad\nissue: ui/the-evidence-tab-says-what-is-proven\nissue_was: ui/evidence-tab-proof-shots-and-criteria\n"+steps))
	if errs := v.Validate(repointed); len(errs) != 0 {
		t.Errorf("repointed with issue_was: want no error, got %v", errs)
	}
	live, _ := LoadSession(writeSession(t, "session: bad\nissue: ui/the-evidence-tab-says-what-is-proven\n"+steps))
	if errs := v.Validate(live); len(errs) != 1 || !strings.Contains(errs[0].Error(), `step id "TP7" is not a checkbox`) {
		t.Errorf("without issue_was: the step ids are still the issue's boxes, got %v", errs)
	}
	if got := nearestSlug("api/nothing-alike", []string{"cli/other"}); got != "" {
		t.Errorf("no shared word: want no hint, got %q", got)
	}
}

func TestValidateProvesNamesCriteria(t *testing.T) {
	p := writeSession(t, `session: bad
issue: some/issue
scenario: basic
steps:
  - id: TP2
    title: real box
    proves: [AC1, TP2, AC5, "first one"]
    checks: [{ visible: issues.page }]
`)
	s, _ := LoadSession(p)
	if strings.Join(s.Steps[0].Proves, ",") != "AC1,TP2,AC5,first one" {
		t.Fatalf("proves = %v", s.Steps[0].Proves)
	}
	v := &Validator{
		ScenarioDir: filepath.Join(repoDir(t), "playtest", "scenarios"),
		Checklist: func(string) (map[string]string, bool) {
			return map[string]string{"TP2": "Test Plan", "AC1": "Acceptance Criteria"}, true
		},
	}
	var text []string
	for _, e := range v.Validate(s) {
		text = append(text, e.Error())
	}
	all := strings.Join(text, "\n")
	for _, want := range []string{
		`step TP2 proves "TP2", which is not an acceptance criterion of some/issue`,
		`step TP2 proves "AC5", which is not an acceptance criterion of some/issue`,
		`step TP2 proves "first one", which is not a criterion id`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	if len(text) != 3 {
		t.Errorf("want 3 errors (AC1 is fine), got:\n%s", all)
	}
}

func TestWaitForCheck(t *testing.T) {
	p := writeSession(t, `session: bad
issue: x/y
scenario: basic
steps:
  - id: A1
    title: waits
    act:
      - wait_for: issues.page
      - wait_for: { hidden: issues.create, ms: 8000 }
      - wait_for: { url: { contains: status=backlog } }
    checks: [{ visible: issues.page }]
`)
	s, errs := LoadSession(p)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	acts := s.Steps[0].act
	c, ms, err := waitForCheck(acts[0])
	if err != nil || c.Kind != "visible" || c.Arg["target"] != "issues.page" || ms != 5000 {
		t.Errorf("shorthand: %v %v %v", c, ms, err)
	}
	c, ms, err = waitForCheck(acts[1])
	if err != nil || c.Kind != "hidden" || ms != 8000 {
		t.Errorf("map form: %v %v %v", c, ms, err)
	}
	c, _, err = waitForCheck(acts[2])
	if err != nil || c.Kind != "url" || c.Arg["contains"] != "status=backlog" {
		t.Errorf("url form: %v %v", c, err)
	}
}

func TestChainReplaysFromAncestors(t *testing.T) {
	p := writeSession(t, `session: bad
issue: x/y
scenario: basic
steps:
  - id: A1
    title: first
    setup: [{ open: /a }]
    act: [{ click: issues.page }]
    checks: [{ visible: issues.page }]
  - id: A2
    title: second
    from: A1
    setup: [{ open: /b }]
    checks: [{ visible: issues.page }]
`)
	s, _ := LoadSession(p)
	var kinds []string
	for _, a := range chain(s, s.Steps[1]) {
		kinds = append(kinds, a.Kind+" "+argString(a.Arg))
	}
	want := "open /a|click issues.page|open /b"
	if got := strings.Join(kinds, "|"); got != want {
		t.Errorf("chain = %q, want %q", got, want)
	}
}

// TestValidateShapeChecks: beside/below/css/size and styles_applied in
// their good forms pass; each bad form names the form it wants.
func TestValidateShapeChecks(t *testing.T) {
	good := writeSession(t, `session: bad
issue: x/y
scenario: basic
session_checks:
  layout: [no_overlap, styles_applied]
steps:
  - id: A1
    title: shapes
    act:
      - wait_for: { beside: [issues.page, issues.shelf.backlog] }
    checks:
      - beside: [issues.shelf.backlog, issues.shelf.done]
      - beside: { a: issues.shelf.backlog, b: issues.shelf.done, gap_max: 24 }
      - below: [issues.page, issues.shelf.backlog]
      - css: { target: issues.shelf.backlog, property: display, equals: flex }
      - css: { target: issues.shelf.backlog, property: display, in: [flex, grid] }
      - css: { target: issues.shelf.backlog, property: display, not: none }
      - size: { target: issues.shelf.backlog, min_width: 200, max_width: 400.5 }
      - size: { target: issues.shelf.backlog, min_height: 1 }
`)
	s, errs := LoadSession(good)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	v := &Validator{ScenarioDir: filepath.Join(repoDir(t), "playtest", "scenarios")}
	if errs := v.Validate(s); len(errs) != 0 {
		t.Errorf("good shapes: %v", errs)
	}
	if got := s.Steps[0].checks[0].Label(); got != "beside [issues.shelf.backlog, issues.shelf.done]" {
		t.Errorf("label = %q", got)
	}

	bad := writeSession(t, `session: bad
issue: x/y
scenario: basic
steps:
  - id: A1
    title: shapes
    checks:
      - beside: [issues.page]
      - below: { a: issues.page }
      - beside: [issues.page, issues.shelv.backlog]
      - below: { a: issues.page, b: issues.shelf.backlog, gap_max: 3 }
      - beside: { a: issues.page, b: issues.shelf.backlog, gap_max: wide }
      - css: { target: issues.page, property: display }
      - css: { target: issues.page, property: display, equals: flex, not: none }
      - css: { target: issues.page, equals: flex }
      - css: { target: issues.page, property: display, in: flex }
      - size: { target: issues.page }
      - size: { target: issues.page, min_width: wide }
      - size: { target: issues.page, min_height: 50, max_height: 10 }
`)
	s, errs = LoadSession(bad)
	var all []string
	for _, e := range errs {
		all = append(all, e.Error())
	}
	for _, e := range v.Validate(s) {
		all = append(all, e.Error())
	}
	text := strings.Join(all, "\n")
	for _, want := range []string{
		`bad.yaml:8: beside: want two target ids, [a, b]`,
		`bad.yaml:9: below: want [a, b] or {a, b}`,
		`bad.yaml:10: unknown target "issues.shelv.backlog"`,
		`bad.yaml:11: below: want gap_max: a number of px (beside only)`,
		`bad.yaml:12: beside: want gap_max: a number of px (beside only)`,
		`bad.yaml:13: css: want {target, property, equals | in: [..] | not}`,
		`bad.yaml:14: css: want {target, property, equals | in: [..] | not}`,
		`bad.yaml:15: css: want {target, property, equals | in: [..] | not}`,
		`bad.yaml:16: css: want in: a list of values`,
		`bad.yaml:17: size: want {target, min_width?, max_width?, min_height?, max_height?, max_top?} with at least one bound`,
		`bad.yaml:18: size: want min_width: a number of CSS px`,
		`bad.yaml:19: size: min_height 50 is above max_height 10`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing error %q in:\n%s", want, text)
		}
	}
}

// validateBody loads and validates one session body and returns every
// error as one text.
func validateBody(t *testing.T, body string) string {
	t.Helper()
	s, errs := LoadSession(writeSession(t, body))
	if s != nil {
		v := &Validator{ScenarioDir: filepath.Join(repoDir(t), "playtest", "scenarios")}
		errs = append(errs, v.Validate(s)...)
	}
	var all []string
	for _, e := range errs {
		all = append(all, e.Error())
	}
	return strings.Join(all, "\n")
}

const pitfallHead = `session: bad
issue: some/issue
scenario: basic
steps:
  - id: TP1
    title: a pitfall
`

// A `*` is one whole segment: `status-*` is a literal that matches nothing.
func TestValidateWildcardIsAWholeSegment(t *testing.T) {
	for _, id := range []string{"status-*", "issues.shelf.back*"} {
		text := validateBody(t, pitfallHead+"    checks:\n      - count: { pattern: "+id+", min: 1 }\n")
		if !strings.Contains(text, "match one whole segment") {
			t.Errorf("%s: want the whole-segment rule, got:\n%s", id, text)
		}
	}
	if text := validateBody(t, pitfallHead+"    checks:\n      - count: { pattern: issues.shelf.*, min: 1 }\n"); text != "" {
		t.Errorf("a whole-segment pattern should pass, got:\n%s", text)
	}
}

// open belongs in act:; under checks: the message says where it goes.
func TestValidateOpenUnderChecksSaysAct(t *testing.T) {
	text := validateBody(t, pitfallHead+"    checks: [{open: /x}]\n")
	if !strings.Contains(text, `"open" is an action, not a check: move it to act:`) {
		t.Errorf("want the move-it-to-act message, got:\n%s", text)
	}
}

// A testid with a dash fails here, not only in make validate: both a
// session target and a listed entry it matches.
func TestValidateTestIDWithADash(t *testing.T) {
	text := validateBody(t, pitfallHead+"    checks:\n      - visible: a-b.c\n")
	if !strings.Contains(text, "lower snake case with dots") {
		t.Errorf("unlisted a-b.c: want the snake case rule, got:\n%s", text)
	}

	saved := testids.IDs
	testids.IDs = append(append([]string(nil), saved...), "a-b.c")
	defer func() { testids.IDs = saved }()
	text = validateBody(t, pitfallHead+"    checks:\n      - visible: a-b.c\n")
	if !strings.Contains(text, `entry "a-b.c", which is not lower snake case with dots`) || !strings.Contains(text, `"a_b.c"`) {
		t.Errorf("listed a-b.c: want the snake case rule naming a_b.c, got:\n%s", text)
	}
}

// expect: "Saved" on the card is a quoted scalar then junk; the error says
// to quote the whole line instead of "did not find expected key".
func TestValidateQuotedExpectLine(t *testing.T) {
	text := validateBody(t, pitfallHead+"    do: open it\n    expect: \"Saved\" shows on the card\n")
	if !strings.Contains(text, "bad.yaml:8: a value starting with a quote") || !strings.Contains(text, "quote the whole value") {
		t.Errorf("want the quote hint on line 8, got:\n%s", text)
	}
}

// A step's viewports: picks some of the session's; StepViewports runs only
// those, and a size the session doesn't have is refused.
func TestStepViewportsSubsetOfSession(t *testing.T) {
	head := "session: bad\nissue: some/issue\nscenario: basic\nsession_checks:\n  viewports: [1440x900, 390x844]\nsteps:\n  - id: TP1\n    title: desktop only\n"
	if text := validateBody(t, head+"    viewports: [1440x900]\n    do: look\n    expect: it looks right\n"); text != "" {
		t.Errorf("a session viewport should pass, got:\n%s", text)
	}
	text := validateBody(t, head+"    viewports: [1280x800]\n    do: look\n    expect: it looks right\n")
	if !strings.Contains(text, "viewport 1280x800 is not one of the session's") {
		t.Errorf("want the not-the-session's message, got:\n%s", text)
	}
	if text := validateBody(t, head+"    viewports: [wide]\n    do: look\n    expect: it looks right\n"); !strings.Contains(text, "want WIDTHxHEIGHT") {
		t.Errorf("want the viewport shape message, got:\n%s", text)
	}

	s, errs := LoadSession(writeSession(t, head+"    viewports: [1440x900]\n    do: look\n    expect: it looks right\n  - id: TP2\n    title: both\n    do: look\n    expect: it looks right\n"))
	if s == nil || len(errs) > 0 {
		t.Fatalf("load: %v", errs)
	}
	if got := s.StepViewports(s.Steps[0]); len(got) != 1 || got[0] != (Viewport{1440, 900}) {
		t.Errorf("TP1 viewports = %v, want [1440x900]", got)
	}
	if got := s.StepViewports(s.Steps[1]); len(got) != 2 {
		t.Errorf("TP2 viewports = %v, want the session's two", got)
	}
}
