package briefing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A stage briefing's How to work lists the files the brief names, read
// from the worktree.
func TestStageBriefingListsTheBriefsFiles(t *testing.T) {
	wt := t.TempDir()
	if err := os.MkdirAll(filepath.Join(wt, "internal/spend"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "internal/spend/nudge.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	in := stageInput{worktree: tracker.WorktreeSpec{Path: wt}, workDir: t.TempDir()}
	text := stageHowTo("factory/x", nil, true, tracker.NamedFilesLine(stageDir(in), "See internal/spend/nudge.go."))
	if !strings.Contains(text, tracker.ReadRule+"\nFiles the brief names: internal/spend/nudge.go.") {
		t.Errorf("How to work lacks the brief's files:\n%s", text)
	}
	in.worktree.Path = filepath.Join(wt, "not-yet")
	if stageDir(in) != in.workDir {
		t.Errorf("no worktree yet: want the work dir, got %s", stageDir(in))
	}
}
