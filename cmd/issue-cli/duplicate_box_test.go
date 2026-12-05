package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// designWithTemplateBox is the sample issue with its Design opening on the
// default workflow's "Approach documented" box, as the backlog transition
// writes it.
func designWithTemplateBox(t *testing.T) (ctx *Context, stdout, stderr *bytes.Buffer, slug, issuePath string) {
	t.Helper()
	asOwner(t)
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	data := strings.Replace(readFile(t, issuePath), "- [ ] first task", "- [ ] Approach documented", 1)
	if err := os.WriteFile(issuePath, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	c, out, errOut := newTestContext(proj, false)
	return c, out, errOut, slug, issuePath
}

// The failure in retro sweep o-20261126-cd35: a Design body appended by
// hand repeated the template's box line, so the issue had the box twice,
// and check-remove on the copy was refused as "the workflow's" box, with
// no word that it was a copy. Removing the copy leaves the gate its box.
func TestCheckRemoveTakesTheCopyOfATemplateBox(t *testing.T) {
	ctx, stdout, _, slug, issuePath := designWithTemplateBox(t)
	data := readFile(t, issuePath)
	data = strings.Replace(data, "- [ ] second task\n", "- [ ] second task\n- [ ] Approach documented\n", 1)
	if err := os.WriteFile(issuePath, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runCheckRemove(ctx, []string{slug, "D3"}); err != nil {
		t.Fatalf("check-remove on the copy: %v", err)
	}
	assertContains(t, stdout.String(), "✓ Removed: D3 [Design #3] Approach documented\n  It was a copy of D1, which stays.\n")
	assertContains(t, readFile(t, issuePath), "## Design\n- [ ] Approach documented\n- [ ] second task\n<!-- removed D3: Approach documented -->\n")
}

// Both copies at once would take the gate's box away: refused, naming the
// copies and the call that removes just the copy.
func TestCheckRemoveRefusesEveryCopyOfAGateBox(t *testing.T) {
	ctx, _, _, slug, issuePath := designWithTemplateBox(t)
	data := strings.Replace(readFile(t, issuePath), "- [ ] second task\n", "- [ ] second task\n- [ ]  Approach documented\n", 1)
	if err := os.WriteFile(issuePath, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runCheckRemove(ctx, []string{slug, "D1", "D3"})
	if err == nil {
		t.Fatal("removing every copy of a gate box: want a refusal")
	}
	assertContains(t, err.Error(), "D1 and D3 are the same box twice")
	assertContains(t, err.Error(), "issue-cli check-remove cli/sample D3")
	if readFile(t, issuePath) != data {
		t.Error("a refused check-remove changed the file")
	}
}

// An author's box present twice: the named copy goes, and the output says
// the other one stays.
func TestCheckRemoveNamesTheOtherCopyOfAnAuthorsBox(t *testing.T) {
	asOwner(t)
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	data := strings.Replace(readFile(t, issuePath), "- [ ] second task\n", "- [ ] second task\n- [x] first task\n", 1)
	if err := os.WriteFile(issuePath, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runCheckRemove(ctx, []string{slug, "D3"}); err != nil {
		t.Fatalf("check-remove: %v", err)
	}
	assertContains(t, stdout.String(), "✓ Removed: D3 [Design #3] first task\n  It was a copy of D1, which stays.\n")
}

func TestAppendSkipsABoxTheSectionAlreadyHas(t *testing.T) {
	ctx, stdout, _, slug, issuePath := designWithTemplateBox(t)
	body := "- [ ] Approach documented\n- [x]  second task\n- [ ] Dependencies identified: none open\n\n### Approach\nA loop."
	if err := runAppend(ctx, []string{slug, "--section", "Design", "--body", body}); err != nil {
		t.Fatalf("append: %v", err)
	}
	got := readFile(t, issuePath)
	if n := strings.Count(got, "Approach documented"); n != 1 {
		t.Errorf("Approach documented %d times:\n%s", n, got)
	}
	if n := strings.Count(got, "second task"); n != 1 {
		t.Errorf("second task %d times:\n%s", n, got)
	}
	assertContains(t, got, "- [ ] Dependencies identified: none open\n\n### Approach\nA loop.")
	assertContains(t, stdout.String(), "Skipped 2 box lines Design already has: D1 Approach documented, D2 second task (tick them with issue-cli check "+slug+" D1 D2)")

	// Auto-routed by the body's heading, the same rule holds.
	stdout.Reset()
	if err := runAppend(ctx, []string{slug, "--body", "## Design\n- [ ] Approach documented\nmore text"}); err != nil {
		t.Fatalf("auto-routed append: %v", err)
	}
	got = readFile(t, issuePath)
	if n := strings.Count(got, "Approach documented"); n != 1 {
		t.Errorf("auto-routed: Approach documented %d times:\n%s", n, got)
	}
	assertContains(t, got, "more text")
	assertContains(t, stdout.String(), "Skipped 1 box line Design already has: D1 Approach documented")

	// A body of nothing but repeated boxes writes nothing.
	stdout.Reset()
	before := readFile(t, issuePath)
	if err := runAppend(ctx, []string{slug, "--section", "Design", "--body", "- [ ] Approach documented"}); err != nil {
		t.Fatalf("append of only a repeat: %v", err)
	}
	if readFile(t, issuePath) != before {
		t.Error("an append of only repeated boxes changed the file")
	}
	assertContains(t, stdout.String(), "Nothing appended to "+slug+": Design already has every box in the body.")

	// A box inside a fenced block is an example, not a box.
	if err := runAppend(ctx, []string{slug, "--section", "Design", "--body", "```\n- [ ] Approach documented\n```"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, readFile(t, issuePath), "```\n- [ ] Approach documented\n```")
}
