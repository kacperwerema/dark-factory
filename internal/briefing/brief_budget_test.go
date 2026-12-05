package briefing

import (
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/spend"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// briefSectionsBefore are three worker-brief sections' tokens (spend
// --context's split, chars/2.7) on budgetFixture before they were cut to a
// pointer where a note repeated itself
// (factory/trim-three-worker-brief-sections-to-75-of-their-tokens-measured-first-keeping-every-rule-a-test-names).
var briefSectionsBefore = map[string]int64{
	"how_to_work":           920,
	"worktree":              547,
	"shell_on_this_machine": 790,
}

// budgetFixture renders the brief a dispatch sends this repo's worker: zsh on
// macOS with rtk, make validate, a worktree, YOLO on, an 80-char slug.
func budgetFixture(t *testing.T) string {
	t.Helper()
	oldShell, oldYOLO := tracker.DetectShell, tracker.YOLOOn
	t.Cleanup(func() { tracker.DetectShell, tracker.YOLOOn = oldShell, oldYOLO })
	tracker.DetectShell = func() tracker.ShellFacts { return tracker.ShellFacts{Shell: "zsh", BSD: true, RTK: true} }
	tracker.YOLOOn = func(string, string) bool { return true }
	work := t.TempDir()
	proj := &tracker.Project{Slug: "dark-factory", WorkDir: work, IssueDir: "/home/someone/repo/issues"}
	on := true
	wf := &tracker.WorkflowConfig{Worktree: &on, CI: &tracker.CIConfig{Run: []tracker.CICommand{{Cmd: "make validate"}}}}
	issue := &tracker.Issue{Slug: "factory/" + strings.Repeat("x", 72), Title: "T", Status: "in progress", System: "Factory", BodyRaw: "Body."}
	return BuildDispatchPrompt(proj, issue, wf, work, nil).Prompt
}

// TestWorkerBriefSectionsStayUnderTheirBudget: How to work, Worktree and
// Shell on this machine each take under 75% of the tokens they took before.
func TestWorkerBriefSectionsStayUnderTheirBudget(t *testing.T) {
	_, secs := spend.SplitBriefText(budgetFixture(t))
	got := map[string]int64{}
	for _, s := range secs {
		got[s.Name] += s.Tokens
	}
	for name, before := range briefSectionsBefore {
		n, ok := got[name]
		if !ok {
			t.Errorf("the brief has no %q section: %v", name, secs)
			continue
		}
		t.Logf("%s: %d tokens, %d before", name, n, before)
		if n*4 >= before*3 {
			t.Errorf("%s is %d tokens, want under 75%% of %d (%d)", name, n, before, before*3/4)
		}
	}
}
