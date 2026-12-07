package main

import (
	"os"
	"strings"
	"testing"
)

// TestReplaceRefusesABodyWithASectionLevelHeading: a "## Heading" line in the
// body of replace --section Design would end ## Design there and leave a new
// top-level section after it, which no command could take back. replace
// refuses it, names the line and the ### form, and writes nothing. A deeper
// heading, or one inside fenced code, is part of the section and still goes.
// (Report: brand-foundation on fundacja-oko, stray sections after ## Brand.)
func TestReplaceRefusesABodyWithASectionLevelHeading(t *testing.T) {
	for _, c := range []struct{ name, body, line string }{
		{"a ## heading", "Intro.\n\n## Voice\nWarm.", "## Voice"},
		{"a # heading", "Intro.\n\n# Voice\nWarm.", "# Voice"},
		{"from --body-file", "Intro.\n\n## Voice\nWarm.\n\n## Tone\nCalm.", "## Voice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			proj, slug, issuePath := makeSimpleProject(t, "in progress")
			ctx, _, _ := newTestContext(proj, false)
			before, _ := os.ReadFile(issuePath)
			args := []string{slug, "--section", "Design", "--body", c.body}
			if c.name == "from --body-file" {
				path := t.TempDir() + "/body.md"
				if err := os.WriteFile(path, []byte(c.body), 0o644); err != nil {
					t.Fatal(err)
				}
				args = []string{slug, "--section", "Design", "--body-file", path}
			}
			err := runReplace(ctx, args)
			if err == nil {
				data, _ := os.ReadFile(issuePath)
				t.Fatalf("replace took a body with %q; file now:\n%s", c.line, data)
			}
			assertContains(t, err.Error(), c.line)
			assertContains(t, err.Error(), "→  ### Voice")
			assertContains(t, err.Error(), "nothing changed")
			after, _ := os.ReadFile(issuePath)
			if string(after) != string(before) {
				t.Errorf("a refused replace changed the file:\n%s", after)
			}
		})
	}

	t.Run("deeper and fenced headings stay", func(t *testing.T) {
		proj, slug, issuePath := makeSimpleProject(t, "in progress")
		ctx, _, _ := newTestContext(proj, false)
		body := "- [ ] first task\n- [ ] second task\n\n### Voice\nWarm.\n\n```\n## an example\n```"
		if err := runReplace(ctx, []string{slug, "--section", "Design", "--body", body}); err != nil {
			t.Fatalf("replace with ### and fenced ## lines: %v", err)
		}
		data, _ := os.ReadFile(issuePath)
		assertContains(t, string(data), "## Design\n"+body+"\n")
	})
}

// TestReplaceDeleteSection: replace --section X --delete-section takes the
// section out, heading and all, and names what went; the other sections stay.
// A missing section is refused, and so is --delete-section with a body.
func TestReplaceDeleteSection(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runAppend(ctx, []string{slug, "--section", "Voice", "--body", "Warm.\n\nCalm."}); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if err := runReplace(ctx, []string{slug, "--section", "Voice", "--delete-section"}); err != nil {
		t.Fatalf("delete-section: %v", err)
	}
	data, _ := os.ReadFile(issuePath)
	if strings.Contains(string(data), "## Voice") || strings.Contains(string(data), "Warm.") {
		t.Errorf("the section is still there:\n%s", data)
	}
	assertContains(t, string(data), "## Design\n- [ ] first task")
	assertContains(t, string(data), "## Test Plan")
	assertContains(t, stdout.String(), `✓ Deleted section "Voice"`)
	assertContains(t, stdout.String(), "2 lines of text")

	if err := runReplace(ctx, []string{slug, "--section", "Voice", "--delete-section"}); err == nil {
		t.Error("deleting a missing section was not refused")
	}
	err := runReplace(ctx, []string{slug, "--section", "Design", "--delete-section", "--body", "x"})
	if err == nil {
		t.Fatal("--delete-section with --body was not refused")
	}
	assertContains(t, err.Error(), "--delete-section")
	data, _ = os.ReadFile(issuePath)
	assertContains(t, string(data), "## Design\n- [ ] first task")
}

// TestAppendSectionRefusesABodyWithASectionLevelHeading: append --section
// Design with a "## Voice" line mid-body makes the same stray section, so it
// is refused the same way (D-4); the leading "## Design" append drops still
// goes, and so does a ### heading.
func TestAppendSectionRefusesABodyWithASectionLevelHeading(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	ctx, _, _ := newTestContext(proj, false)
	before, _ := os.ReadFile(issuePath)
	err := runAppend(ctx, []string{slug, "--section", "Design", "--body", "More.\n\n## Voice\nWarm."})
	if err == nil {
		data, _ := os.ReadFile(issuePath)
		t.Fatalf("append took a ## line under ## Design; file now:\n%s", data)
	}
	assertContains(t, err.Error(), "line 3: ## Voice  →  ### Voice")
	if after, _ := os.ReadFile(issuePath); string(after) != string(before) {
		t.Errorf("a refused append changed the file:\n%s", after)
	}
	if err := runAppend(ctx, []string{slug, "--section", "Design", "--body", "## Design\nMore.\n\n### Voice\nWarm."}); err != nil {
		t.Fatalf("append with its own leading heading and a ### line: %v", err)
	}
	data, _ := os.ReadFile(issuePath)
	assertContains(t, string(data), "### Voice\nWarm.")
}
