package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openBoxesWorkflow is shipStatusWorkflow with a Shipping gate before done.
const openBoxesWorkflow = `
statuses:
  - name: "idea"
  - name: "in progress"
  - name: "shipping"
    prompt: "Land your branch: issue-cli ship."
  - name: "done"
transitions:
  - from: "shipping"
    to: "done"
    actions:
      - type: "validate"
        rule: "section_checkboxes_checked: Shipping"
types:
  docs:
    path: [idea, in progress, shipping, done]
`

// openBoxesFixture is shipFixture at shipping with a Shipping list, box S1
// already ticked.
func openBoxesFixture(t *testing.T) (issuePath string, run func(args ...string) (string, error)) {
	t.Helper()
	proj, issuePath, root, _ := shipFixture(t)
	os.WriteFile(filepath.Join(root, "workflow.yaml"), []byte(strings.TrimSpace(openBoxesWorkflow)), 0o644)
	text := strings.Replace(string(mustRead(t, issuePath)), `status: "in progress"`, "status: \"shipping\"\ntype: \"docs\"", 1)
	text += "\n## Shipping\n\n- [x] Changes committed\n- [ ] Local main merged\n- [ ] Local main fast-forwarded\n"
	os.WriteFile(issuePath, []byte(text), 0o644)
	return issuePath, func(args ...string) (string, error) {
		ctx, stdout, _ := newTestContext(proj, false)
		err := runShip(ctx, args)
		return stdout.String(), err
	}
}

// After a landing, ship names each open box with its id and the transition
// that ticks them, just before the verdict, and ticks nothing.
func TestShipNamesTheOpenBoxesAfterALanding(t *testing.T) {
	issuePath, run := openBoxesFixture(t)
	out, err := run("--check", "echo 'validate: PASS'")
	if err != nil {
		t.Fatalf("ship: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if n := len(lines); n < 4 || !strings.HasPrefix(lines[n-1], "ship: LANDED ") {
		t.Fatalf("last line isn't the verdict:\n%s", out)
	}
	next := lines[len(lines)-2]
	if !strings.Contains(next, " transition cli/sample --to done --check S2 S3") || !strings.HasPrefix(next, "The issue is still at shipping; next: issue-cli ") {
		t.Errorf("line before the verdict: %q", next)
	}
	for _, want := range []string{"Open boxes before shipping → done", "S2 [ ] Local main merged", "S3 [ ] Local main fast-forwarded"} {
		assertContains(t, out, want)
	}
	assertNotContains(t, out, "S1 [ ]")
	assertNotContains(t, out, "<the Shipping boxes>")
	body := string(mustRead(t, issuePath))
	assertContains(t, body, "- [ ] Local main merged")
	assertContains(t, body, "- [ ] Local main fast-forwarded")
}

// With every box ticked the transition alone is the last line before the
// verdict.
func TestShipWithNoOpenBoxNamesTheTransition(t *testing.T) {
	issuePath, run := openBoxesFixture(t)
	text := strings.ReplaceAll(string(mustRead(t, issuePath)), "- [ ]", "- [x]")
	os.WriteFile(issuePath, []byte(text), 0o644)
	out, err := run("--check", "echo 'validate: PASS'")
	if err != nil {
		t.Fatalf("ship: %v\n%s", err, out)
	}
	assertNotContains(t, out, "Open boxes before")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if next := lines[len(lines)-2]; !strings.HasSuffix(next, " transition cli/sample --to done") {
		t.Errorf("line before the verdict: %q", next)
	}
}

// A red check after the landing says fix forward before the boxes.
func TestShipOpenBoxesSayFixForwardOnARedLanding(t *testing.T) {
	proj, _, _, _ := shipFixture(t)
	for _, red := range []bool{true, false} {
		ctx, stdout, _ := newTestContext(proj, false)
		printOpenBoxesAfterShip(ctx, stdout, "cli/sample", red)
		if got := strings.HasPrefix(stdout.String(), "The check after landing is red: fix forward first"); got != red {
			t.Errorf("red %v:\n%s", red, stdout)
		}
	}
}

// A ship that doesn't land names no box.
func TestShipNamesNoBoxesWhenItDoesNotLand(t *testing.T) {
	_, run := openBoxesFixture(t)
	out, err := run("--check", "false")
	var code *exitCodeError
	if !errors.As(err, &code) || code.Code != 1 {
		t.Fatalf("err = %v, want exit code 1\n%s", err, out)
	}
	assertNotContains(t, out, "Open boxes before")
	assertNotContains(t, out, "The issue is still at")
}

// A report issue's report: comment ends with the open Research boxes and the
// transition, in the last two lines (sweeps read it through tail -2); other
// comments, and comments on other types, end as before.
func TestReportCommentNamesTheOpenBoxes(t *testing.T) {
	proj, slug, issuePath := reportProject(t)
	now := time.Now()
	yoloOn(t, proj, now, time.Hour)
	if _, _, err := runYOLOTransition(t, proj, now, slug, "--to", "in progress"); err != nil {
		t.Fatalf("idea → in progress: %v", err)
	}
	ctx, out, _ := newTestContext(proj, false)
	if err := runComment(ctx, []string{slug, "--text", "progress: reading"}); err != nil {
		t.Fatal(err)
	}
	assertNotContains(t, out.String(), "open boxes before")

	ctx, out, _ = newTestContext(proj, false)
	if err := runComment(ctx, []string{slug, "--text", "report: x, 1 causes, 0 proposals"}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 2 {
		t.Fatalf("output: %q", out.String())
	}
	tail := lines[len(lines)-2:]
	if !strings.Contains(tail[0], "still at in progress; open boxes before human-testing: R1 R2") {
		t.Errorf("second last line: %q", tail[0])
	}
	if !strings.HasPrefix(tail[1], "Next: issue-cli ") || !strings.Contains(tail[1], " transition "+slug+" --to human-testing --check R1 R2") {
		t.Errorf("last line: %q", tail[1])
	}
	if body := readFile(t, issuePath); strings.Contains(body, "- [x] ") {
		t.Errorf("a box was ticked:\n%s", body)
	}

	// The boxes ticked: the comment ends as before.
	tickSection(t, proj, slug, issuePath, "Research")
	ctx, out, _ = newTestContext(proj, false)
	if err := runComment(ctx, []string{slug, "--text", "report: again"}); err != nil {
		t.Fatal(err)
	}
	assertNotContains(t, out.String(), "open boxes before")
}
