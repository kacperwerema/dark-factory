package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// epicBoxWorkflow is epicWorkflow with the epic edge's box rule, as this
// repo's workflow.yaml has it.
var epicBoxWorkflow = strings.TrimRight(epicWorkflow, "\n") + `
          - type: validate
            rule: "all_checkboxes_checked: except owner"
`

const epicBody = `
## Acceptance Criteria
- [x] The first thing works
- [ ] The second thing works
- [ ] The owner agrees the set is right (owner)

## Human Testing
- [ ] Looked at by the owner
`

func epicFile(title, status, typ, body string) string {
	return "---\ntitle: \"" + title + "\"\nstatus: \"" + status + "\"\ntype: \"" + typ + "\"\n---\n" + body
}

// openOwnerBoxes is epicBody with every box that isn't the owner's ticked.
var openOwnerBoxes = strings.Replace(epicBody, "- [ ] The second", "- [x] The second", 1)

// An open non-owner box holds in progress → done: each is named, the owner's
// aren't, and the fix says what to do without suggesting a way round.
func TestEpicCloseRefusesOpenNonOwnerBoxes(t *testing.T) {
	asLead(t)
	proj := typedProject(t, epicBoxWorkflow, map[string]string{
		"big":  epicFile("big", "in progress", "epic", epicBody),
		"kid":  childFile("kid", "done", "big"),
		"none": epicFile("none", "in progress", "epic", "\nNo boxes.\n"),
	})
	ctx, _, _ := newTestContext(proj, false)
	err := runTransition(ctx, []string{"big", "--to", "done"})
	if err == nil {
		t.Fatal("an epic with an open box closed")
	}
	for _, want := range []string{
		"1 open box isn't the owner's",
		"AC2  The second thing works",
		"check big AC2",
		"check-edit big <id>",
		`check big <id> --na "<reason>"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal lacks %q:\n%v", want, err)
		}
	}
	for _, not := range []string{"AC1", "AC3", "HT1", "check-remove", "(owner)"} {
		if strings.Contains(err.Error(), not) {
			t.Errorf("refusal names %q:\n%v", not, err)
		}
	}
	if got := readIssue(t, proj, "big"); got.Status != "in progress" {
		t.Errorf("status = %q after the refusal", got.Status)
	}

	// The box ticked in the same call: it closes. An epic with no boxes does too.
	for _, args := range [][]string{{"big", "--to", "done", "--check", "AC2"}, {"none", "--to", "done"}} {
		ctx, out, _ := newTestContext(proj, false)
		if err := runTransition(ctx, args); err != nil {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
		if got := readIssue(t, proj, args[0]); got.Status != "done" {
			t.Errorf("%v: status = %q, want done", args, got.Status)
		}
	}
}

// Only the owner's boxes open: the epic closes, they stay unticked, and under
// YOLO each goes to the after-the-fact queue.
func TestEpicClosesWithOnlyOwnerBoxesOpen(t *testing.T) {
	asLead(t)
	proj := typedProject(t, epicBoxWorkflow, map[string]string{
		"big": epicFile("big", "in progress", "epic", openOwnerBoxes),
		"kid": childFile("kid", "done", "big"),
	})
	yoloOnFor(t, proj)
	ctx, out, _ := newTestContext(proj, false)
	if err := runTransition(ctx, []string{"big", "--to", "done"}); err != nil {
		t.Fatalf("only owner boxes open: %v\n%s", err, out)
	}
	issue := readIssue(t, proj, "big")
	if issue.Status != "done" {
		t.Errorf("status = %q, want done", issue.Status)
	}
	raw := readFile(t, filepath.Join(proj.IssueDir, "big.md"))
	for _, want := range []string{"- [ ] The owner agrees the set is right (owner)", "- [ ] Looked at by the owner", "yolo-owner-check: AC3", "yolo-owner-check: HT1"} {
		if !strings.Contains(raw, want) {
			t.Errorf("file lacks %q:\n%s", want, raw)
		}
	}
}

// The one-step close of a feature-typed parent: an open non-owner box refuses
// it before anything is written, and --check in the same call counts.
func TestOneStepCloseTakesTheBoxRule(t *testing.T) {
	asLead(t)
	proj := typedProject(t, epicBoxWorkflow, map[string]string{
		"big": epicFile("big", "backlog", "feature", epicBody),
		"kid": childFile("kid", "done", "big"),
	})
	path := filepath.Join(proj.IssueDir, "big.md")
	before := readFile(t, path)
	for _, args := range [][]string{
		{"big", "--to", "done"},
		{"big", "--to", "done", "--dry-run"},
		{"big", "--to", "done", "--check", "AC1"},
		{"big", "--to", "done", "--check", "AC9"},
	} {
		ctx, out, _ := newTestContext(proj, false)
		err := runTransition(ctx, args)
		if err == nil {
			t.Fatalf("%v: closed with AC2 open\n%s", args, out)
		}
		if args[len(args)-1] != "AC9" && (!strings.Contains(err.Error(), "AC2  The second thing works") || !strings.Contains(err.Error(), "Nothing was changed")) {
			t.Errorf("%v: err = %v", args, err)
		}
		if got := readFile(t, path); got != before {
			t.Fatalf("%v: a refusal changed the file:\n%s", args, got)
		}
	}
	ctx, out, _ := newTestContext(proj, false)
	if err := runTransition(ctx, []string{"big", "--to", "done", "--check", "AC2"}); err != nil {
		t.Fatalf("--check AC2: %v\n%s", err, out)
	}
	if got := readIssue(t, proj, "big"); got.Status != "done" || got.Type != "epic" {
		t.Errorf("after --check: status=%q type=%q, want done, epic", got.Status, got.Type)
	}
	if !strings.Contains(readFile(t, path), "- [x] The second thing works") {
		t.Error("AC2 isn't ticked")
	}
}

// The fix and the one-call line of "except owner" never name an owner box.
func TestExceptOwnerFixNamesNoOwnerBox(t *testing.T) {
	const rule = "all_checkboxes_checked: except owner"
	fixes := checkboxFixes("big", epicBody, rule)
	if len(fixes) != 1 || fixes[0] != "issue-cli check big AC2" {
		t.Errorf("fixes = %q", fixes)
	}
	if ids := openCheckboxIDs(epicBody, rule); strings.Join(ids, " ") != "AC2" {
		t.Errorf("ids = %q", ids)
	}
	if ids := openCheckboxIDs(epicBody, "all_checkboxes_checked"); strings.Join(ids, " ") != "AC2 AC3 HT1" {
		t.Errorf("without the argument: ids = %q", ids)
	}

	asLead(t)
	proj := typedProject(t, epicBoxWorkflow, map[string]string{
		"big": epicFile("big", "in progress", "epic", epicBody),
		"kid": childFile("kid", "done", "big"),
	})
	ctx, out, _ := newTestContext(proj, false)
	if err := runTransition(ctx, []string{"big", "--to", "done", "--dry-run"}); err == nil {
		t.Fatalf("dry run ready:\n%s", out)
	}
	if !strings.Contains(out.String(), "transition big --to done --check AC2\n") {
		t.Errorf("no one-call line with AC2 alone:\n%s", out)
	}
}

// This repo's epic type has the rule, after children_closed and before the
// approval.
func TestEpicEdgeHasTheBoxRule(t *testing.T) {
	if _, err := os.Stat("../../workflow.yaml"); err != nil {
		t.Fatal(err)
	}
	wf, err := tracker.LoadWorkflow("../../workflow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	tr := wf.ForType("epic").ResolveTransition("in progress", "done")
	if tr == nil {
		t.Fatal("no in progress → done on the epic type")
	}
	var got []string
	for _, a := range tr.Actions {
		got = append(got, a.Type+" "+a.Rule)
	}
	want := "validate children_closed|validate all_checkboxes_checked: except owner|require_human_approval "
	if strings.Join(got, "|") != want {
		t.Errorf("epic edge = %q", got)
	}
}
