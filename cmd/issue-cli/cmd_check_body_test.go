package main

import (
	"strings"
	"testing"
)

// check ticks boxes and takes no note: --body (or --body-file) is refused
// before anything is written, with the append call that writes the note and
// the check call that ticks the boxes, filled in from the call.
func TestCheckRefusesABodyNoteAndNamesAppend(t *testing.T) {
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"cli/sample", "D1", "D2", "--body", "it's done"},
			[]string{`issue-cli --project test append cli/sample --section "<section>" --body 'it'\''s done'`, "issue-cli --project test check cli/sample D1 D2"}},
		{[]string{"cli/sample", "--body=a note", "D1", "--section", "Design"},
			[]string{`issue-cli --project test append cli/sample --section Design --body 'a note'`, "issue-cli --project test check cli/sample D1"}},
		{[]string{"cli/sample", "D1", "--body-file", "note.md"},
			[]string{`issue-cli --project test append cli/sample --section "<section>" --body-file note.md`, "issue-cli --project test check cli/sample D1"}},
	}
	for _, c := range cases {
		proj, _, path := makeSimpleProject(t, "in progress")
		before := readFile(t, path)
		ctx, _, _ := newTestContext(proj, false)
		err := runCheck(ctx, c.args)
		if err == nil {
			t.Fatalf("check %v: want a refusal, got none", c.args)
		}
		msg := err.Error()
		assertContains(t, msg, "check takes no note")
		assertContains(t, msg, "nothing was ticked")
		for _, w := range c.want {
			assertContains(t, msg, w)
		}
		if strings.Contains(msg, "unknown flag") {
			t.Errorf("check %v: the refusal should name append, not read as an unknown flag:\n%s", c.args, msg)
		}
		if got := readFile(t, path); got != before {
			t.Errorf("check %v changed the issue:\n%s", c.args, got)
		}
	}
}

// A --body after "--" is box text, not the flag: it is matched as a query.
func TestCheckBodyAfterDashDashIsText(t *testing.T) {
	proj, _, _ := makeSimpleProject(t, "in progress")
	ctx, _, _ := newTestContext(proj, false)
	err := runCheck(ctx, []string{"cli/sample", "--", "--body"})
	if err == nil || strings.Contains(err.Error(), "check takes no note") {
		t.Fatalf("check -- --body: want the no-match error, got %v", err)
	}
}

// check --section on a section the issue doesn't have says so, and that
// append --section creates it, for each way --section scopes a tick.
func TestCheckOnAMissingSectionSaysAppendCreatesIt(t *testing.T) {
	for _, args := range [][]string{
		{"cli/sample", "--section", "Notes", "--all"},
		{"cli/sample", "--section", "Notes", "--index", "1"},
		{"cli/sample", "--section", "Notes", "first task"},
	} {
		proj, _, path := makeSimpleProject(t, "in progress")
		before := readFile(t, path)
		ctx, _, _ := newTestContext(proj, false)
		err := runCheck(ctx, args)
		if err == nil {
			t.Fatalf("check %v: want a refusal", args)
		}
		msg := err.Error()
		assertContains(t, msg, `cli/sample has no "## Notes" section`)
		assertContains(t, msg, `append creates it`)
		assertContains(t, msg, `issue-cli --project test append cli/sample --section Notes --body '- [ ] ...'`)
		assertContains(t, msg, "Sections: Design, Test Plan")
		if got := readFile(t, path); got != before {
			t.Errorf("check %v changed the issue", args)
		}
	}
	// A section that exists but has no boxes keeps its own answer.
	proj, _, _ := makeSimpleProject(t, "in progress")
	ctx, _, _ := newTestContext(proj, false)
	if err := runCheck(ctx, []string{"cli/sample", "--section", "Test Plan", "--all"}); err == nil || strings.Contains(err.Error(), "append creates it") {
		t.Fatalf("check --section \"Test Plan\" --all: want the no-boxes error, got %v", err)
	}
}
