package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testPlanWorkflow = `
statuses:
  - name: idea
  - name: in progress
  - name: done
transitions:
  - from: idea
    to: in progress
    actions:
      - type: append_section
        title: Test Plan
        body: |
          ### Automated
          - [ ] Automated verification recorded

          ### Manual
          - [ ] Manual check listed
`

// TestReplaceKeepsTheTestPlansTemplateBoxes: a new ## Test Plan that drops a
// box the workflow put there, or gives it another id, is refused with the ids
// and writes nothing; one that keeps them (ticked, with an N/A, with boxes
// after them) is written, and a box check-edit reworded may go.
func TestReplaceKeepsTheTestPlansTemplateBoxes(t *testing.T) {
	const (
		plan = "### Automated\n- [ ] Automated verification recorded\n\n### Manual\n- [ ] Manual check listed\n"
		auto = "- [ ] Automated verification recorded"
	)
	for _, c := range []struct {
		name, section, body string
		refused             []string
	}{
		{"kept with prose", "Test Plan", "### Automated\nTestX.\n- [x] Automated verification recorded\n\n### Manual\n- [ ] Manual check listed", nil},
		{"kept with an N/A", "Test Plan", "### Automated\n" + auto + "\n### Manual\n- [x] Manual check listed — N/A: no page changes", nil},
		{"a box after them", "Test Plan", plan + "- [ ] go test ./...", nil},
		{"all dropped", "Test Plan", "### Automated\n- TestX\n### Manual\n- none", []string{"TP1 TP2", "TP1 (dropped) Automated verification recorded", "TP2 (dropped) Manual check listed", "check-edit", "check-remove"}},
		{"one dropped", "## test plan", "### Automated\n" + auto + "\n### Manual\n- none", []string{"the id from TP2,", "TP2 (dropped)"}},
		{"a box between", "Test Plan", "### Automated\n" + auto + "\n- [ ] go test\n### Manual\n- [ ] Manual check listed", []string{"the id from TP2,", "TP2 (would become TP3)"}},
		{"reordered", "Test Plan", "### Manual\n- [ ] Manual check listed\n### Automated\n" + auto, []string{"TP1 (would become TP2)", "TP2 (would become TP1)"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			proj := typedProject(t, testPlanWorkflow, map[string]string{"a": issueFile("a", "in progress", "") + "\n## Test Plan\n" + plan})
			file := filepath.Join(proj.IssueDir, "a.md")
			before := readIssueFile(t, file)
			ctx, out, _ := testContext(proj)
			err := runReplace(ctx, []string{"a", "--section", c.section, "--body", c.body})
			if len(c.refused) == 0 {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				assertContains(t, out.String(), "✓ Replaced section")
				return
			}
			if err == nil {
				t.Fatalf("written:\n%s", out)
			}
			for _, want := range c.refused {
				assertContains(t, err.Error(), want)
			}
			if readIssueFile(t, file) != before {
				t.Error("a refused replace changed the file")
			}
		})
	}

	t.Run("reworded boxes and other sections", func(t *testing.T) {
		proj := typedProject(t, testPlanWorkflow, map[string]string{"a": issueFile("a", "in progress", "") + "\n## Design\n- [ ] Manual check listed\n\n## Test Plan\n" + plan})
		ctx, _, _ := testContext(proj)
		if err := runReplace(ctx, []string{"a", "--section", "Design", "--body", "prose"}); err != nil {
			t.Errorf("another section: %v", err)
		}
		if err := runCheckEdit(ctx, []string{"a", "TP2", "--text", "Look at the list"}); err != nil {
			t.Fatal(err)
		}
		if err := runReplace(ctx, []string{"a", "--section", "Test Plan", "--body", "### Automated\n" + auto + "\n### Manual\n- none"}); err != nil {
			t.Errorf("a reworded box is not the template's: %v", err)
		}
	})

	t.Run("drop-copies", func(t *testing.T) {
		proj := typedProject(t, testPlanWorkflow, map[string]string{"a": issueFile("a", "in progress", "") + "\n## Test Plan\n" + plan + "\n## Test Plan\n" + plan})
		for _, body := range [][]string{nil, {"--body", plan}} {
			ctx, _, _ := testContext(proj)
			file := filepath.Join(proj.IssueDir, "a.md")
			saved := readIssueFile(t, file)
			if err := runReplace(ctx, append([]string{"a", "--section", "Test Plan", "--drop-copies"}, body...)); err != nil {
				t.Errorf("--drop-copies %q: %v", body, err)
			}
			if n := strings.Count(readIssueFile(t, file), "## Test Plan"); n != 1 {
				t.Errorf("--drop-copies %q left %d copies", body, n)
			}
			if err := os.WriteFile(file, []byte(saved), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	})
}
