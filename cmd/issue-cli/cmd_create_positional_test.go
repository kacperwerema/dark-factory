package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCreateTakesTitleAsPositional: create "X" --system CLI --type bugfix
// creates the issue titled X, as agents typed it 21 times after 11-21 and got
// a flag_parse refusal (cli/create-a-title-given-without-title-creates-…).
// Unquoted words and a positional beside --title are refused with the
// --title "…" form, and write nothing.
func TestCreateTakesTitleAsPositional(t *testing.T) {
	proj := newTestProject(t)

	ctx, _, _ := testContext(proj)
	if err := runCreate(ctx, []string{"Fix heat overflow", "--system", "CLI", "--body", "## Brief\\n\\nx"}); err != nil {
		t.Fatalf("positional title: %v", err)
	}
	got := readIssueFile(t, filepath.Join(proj.IssueDir, "CLI", "fix-heat-overflow.md"))
	if !strings.Contains(got, `title: "Fix heat overflow"`) {
		t.Fatalf("positional title not written:\n%s", got)
	}

	ctx, _, _ = testContext(proj)
	err := runCreate(ctx, []string{"Fix", "heat", "again", "--system", "CLI"})
	if err == nil || !strings.Contains(err.Error(), `--title "Fix heat again"`) {
		t.Fatalf("unquoted words: want a refusal naming --title \"Fix heat again\", got %v", err)
	}

	ctx, _, _ = testContext(proj)
	err = runCreate(ctx, []string{"Other", "--title", "Twice", "--system", "CLI"})
	if err == nil || !strings.Contains(err.Error(), "given twice") || !strings.Contains(err.Error(), `--title "Twice"`) {
		t.Fatalf("positional beside --title: want a refusal, got %v", err)
	}
	for _, f := range []string{"fix-heat-again.md", "twice.md", "other.md"} {
		if _, statErr := os.Stat(filepath.Join(proj.IssueDir, "CLI", f)); statErr == nil {
			t.Fatalf("refused create still wrote %s", f)
		}
	}
}
