package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestUpdateBodyKeepsLeadRules: update --body replaces the brief, but the
// lead's ## Lead rules section (appended before dispatch, read by the
// worker at start) is carried over when the new body leaves it out, and
// the output says so. A new body with its own ## Lead rules wins.
func TestUpdateBodyKeepsLeadRules(t *testing.T) {
	proj := newTestProject(t)
	path := filepath.Join(proj.IssueDir, "plain.md")

	ctx, _, _ := testContext(proj)
	if err := runAppend(ctx, []string{"plain", "--section", "Lead rules", "--body", "- Run only the unit tests."}); err != nil {
		t.Fatal(err)
	}

	ctx, out, _ := testContext(proj)
	if err := runUpdate(ctx, []string{"plain", "--body", "## Brief\n\nThe new brief."}); err != nil {
		t.Fatal(err)
	}
	got := readIssueFile(t, path)
	if !strings.Contains(got, "The new brief.") || strings.Contains(got, "Body.") {
		t.Fatalf("update --body didn't replace the brief:\n%s", got)
	}
	if !strings.Contains(got, "## Lead rules\n- Run only the unit tests.") {
		t.Fatalf("update --body dropped the lead's ## Lead rules:\n%s", got)
	}
	if strings.Index(got, "The new brief.") > strings.Index(got, "## Lead rules") {
		t.Fatalf("## Lead rules should follow the new body:\n%s", got)
	}
	assertContains(t, out.String(), "kept ## Lead rules")

	ctx, out, _ = testContext(proj)
	if err := runUpdate(ctx, []string{"plain", "--body", "## Brief\n\nThird.\n\n## Lead rules\n- Rewritten rule."}); err != nil {
		t.Fatal(err)
	}
	got = readIssueFile(t, path)
	if !strings.Contains(got, "- Rewritten rule.") || strings.Contains(got, "- Run only the unit tests.") || strings.Count(got, "## Lead rules") != 1 {
		t.Fatalf("a body with its own ## Lead rules should replace the old one:\n%s", got)
	}
	if strings.Contains(out.String(), "kept ## Lead rules") {
		t.Fatalf("nothing was carried over, yet the output says so:\n%s", out.String())
	}
}
