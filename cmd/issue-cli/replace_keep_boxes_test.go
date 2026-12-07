package main

import (
	"os"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// TestReplaceKeepsTheBoxesOfAProseOnlyBody: a new body with no box of its
// own is prose for a checklist section, so the old section's boxes stay after
// it with their ticks, N/A reasons, indented lines and ids, and the output
// names them. A box only quoted in fenced code is not a box of the body.
// (Post-ship-proof post-mortem A4: replace --section Idea lost the Idea boxes.)
func TestReplaceKeepsTheBoxesOfAProseOnlyBody(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"plain prose", "Just prose now."},
		{"a fenced example box", "Just prose now.\n\n```\n- [ ] an example, not a box\n```"},
	} {
		t.Run(c.name, func(t *testing.T) {
			proj, slug, issuePath := makeSimpleProject(t, "in progress")
			ctx, stdout, _ := newTestContext(proj, false)
			if err := runCheck(ctx, []string{slug, "D2"}); err != nil {
				t.Fatal(err)
			}
			if err := runReplace(ctx, []string{slug, "--section", "Design", "--body", "- [ ] first task\n  - why: it matters\n- [x] second task\n- [ ] third task — N/A: none"}); err != nil {
				t.Fatal(err)
			}
			if err := runCheckRemove(ctx, []string{slug, "D1"}); err != nil {
				t.Fatal(err)
			}
			stdout.Reset()
			if err := runReplace(ctx, []string{slug, "--section", "Design", "--body", c.body}); err != nil {
				t.Fatalf("replace with a prose-only body: %v", err)
			}
			out := stdout.String()
			if strings.Contains(out, "⚠ the new body drops") {
				t.Errorf("a prose-only body still dropped boxes:\n%s", out)
			}
			assertContains(t, out, "kept the 2 boxes the old section had (the body has none of its own): D2 D3")
			assertContains(t, out, "issue-cli check-remove "+slug+" <id>")
			data, _ := os.ReadFile(issuePath)
			assertContains(t, string(data), "## Design\n"+c.body+"\n\n")
			var got []string
			for _, it := range tracker.ListCheckboxes(string(data)) {
				if it.Section == "Design" {
					tick := " "
					if it.Checked {
						tick = "x"
					}
					got = append(got, it.ID+" ["+tick+"] "+it.Text)
				}
			}
			want := []string{"D2 [x] second task", "D3 [ ] third task — N/A: none"}
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("Design boxes after the replace:\n%s\nwant:\n%s\nfile:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), data)
			}
		})
	}
}

// TestReplaceKeepsAnIndentedLineUnderAKeptBox: the lines indented under a box
// go with it.
func TestReplaceKeepsAnIndentedLineUnderAKeptBox(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	ctx, _, _ := newTestContext(proj, false)
	if err := runReplace(ctx, []string{slug, "--section", "Design", "--body", "- [ ] first task\n  - why: it matters\n- [ ] second task"}); err != nil {
		t.Fatal(err)
	}
	if err := runReplace(ctx, []string{slug, "--section", "Design", "--body", "Prose."}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(issuePath)
	assertContains(t, string(data), "## Design\nProse.\n\n- [ ] first task\n  - why: it matters\n- [ ] second task\n")
}

// TestReplaceKeepsBoxesAboveTheBodysSubheadings: kept boxes go above the new
// body's first ### heading, so they stay in the section's top part.
func TestReplaceKeepsBoxesAboveTheBodysSubheadings(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	ctx, _, _ := newTestContext(proj, false)
	if err := runReplace(ctx, []string{slug, "--section", "Design", "--body", "Intro.\n\n### Risks\n- none"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(issuePath)
	assertContains(t, string(data), "## Design\nIntro.\n\n- [ ] first task\n- [ ] second task\n\n### Risks\n- none\n")
}

// TestReplaceRefusesAProseOnlyBodyOverBoxesUnderSubheadings: boxes under a
// ### heading have no place a replace can tell, so a body with no box is
// refused, naming the boxes and the commands that work, and nothing changes.
func TestReplaceRefusesAProseOnlyBodyOverBoxesUnderSubheadings(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	ctx, _, _ := newTestContext(proj, false)
	if err := runReplace(ctx, []string{slug, "--section", "Design", "--body", "### Risks\n- [ ] risk listed\n\n### Plan\n- [x] plan written"}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(issuePath)
	err := runReplace(ctx, []string{slug, "--section", "Design", "--body", "### Risks\nnone\n\n### Plan\nsee above"})
	if err == nil {
		t.Fatal("a prose-only body over boxes under ### headings: want a refusal")
	}
	for _, want := range []string{
		"the new body has no box of its own, and the old ## Design has boxes under its ### headings",
		"nothing changed",
		"- [ ] risk listed\n- [x] plan written",
		"issue-cli append " + slug + " --section Design --body '<text>'",
		"issue-cli check-remove " + slug + " <id>",
	} {
		assertContains(t, err.Error(), want)
	}
	after, _ := os.ReadFile(issuePath)
	if string(after) != string(before) {
		t.Errorf("a refused replace changed the file:\n%s", after)
	}
}
