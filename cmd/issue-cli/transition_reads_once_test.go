package main

import (
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/memory"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// One transition reads every trace once for the memories' scores (it read
// them once per store, twice) and diffs the branch once however many of its
// steps ask for the branch's changes (decisions_respected, the footprint,
// the work tags); the head comes from the ref snapshot, not a rev-parse.
func TestTransitionReadsTracesAndBranchOnce(t *testing.T) {
	proj := makeRespectedProject(t, "Follows rules#D-1: we only append.")
	base := respectedGit(t, proj.WorkDir, "rev-parse", "main")
	count, stop := tracker.CountGitCalls()
	defer stop()
	reads := memory.OutcomeReads()
	if _, _, err := runYOLOTransition(t, proj, time.Now(), "work", "--to", "human-testing"); err != nil {
		t.Fatalf("transition: %v", err)
	}
	if n := memory.OutcomeReads() - reads; n > 1 {
		t.Errorf("the transition read every trace %d times, want at most 1", n)
	}
	if n := count("diff --name-only --no-renames " + base); n != 1 {
		t.Errorf("the branch was diffed %d times, want 1", n)
	}
	if n := count("rev-parse --verify --quiet refs/heads/work/"); n != 0 {
		t.Errorf("rev-parse of the work branch ran %d times, want 0 (the ref snapshot has it)", n)
	}
}
