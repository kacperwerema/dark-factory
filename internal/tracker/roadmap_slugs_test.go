package tracker

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/liveboard"
)

// roadmapSlugRe is a backticked issue name in docs/roadmap.md:
// <system>/<words-with-dashes>, with an optional #D-n decision after it.
// Branch names such as origin/claude/… or release/v0.N don't match.
var roadmapSlugRe = regexp.MustCompile("`([a-z]+/[a-z0-9]+(?:-[a-z0-9]+){2,})(?:#D-[0-9]+)?`")

// roadmapGap lists the slugs docs/roadmap.md named on 2026-11-29 that are
// on no issue: epics and ideas parked, merged or renamed since the page
// was written. The Epics table's rewrite waits on the owner's review of
// planning report o-20261104-d528. Don't add to the list: fix the name, or
// drop it from the page. Remove a slug once it resolves or the page stops
// naming it (the test says which).
var roadmapGap = []string{
	"api/server-hardening-safe-correct-and-fast-core",
	"cli/adoption-make-ai-workflow-engine-easy-to-set-up-start-and-use",
	"cli/agent-process-safety-prompt-off-the-command-line-clean-stop-env-allowlist",
	"cli/prune-worktrees-of-merged-branches",
	"ui/ability-to-define-jobs-to-run-with-agent-skills-prompts-that-we-can-run-from-the-web",
	"ui/decision-ledger-epic-decision-records-filtered-jit-prompts-audit-gates-and-challenges",
	"ui/issue-page-tabs-issue-timeline-evidence",
	"ui/lean-surface-one-lead-one-landing-page-no-leftovers",
	"ui/project-status-pages-custom-html-status-and-static-pages-in-the-viewer",
	"ui/show-docs-from-an-issues-worktree-branch-in-the-viewer",
	"ui/workbench-retire-old-list-landing-and-legacy-views",
	"workflow/close-an-issue-as-delivered-by-another-issue",
	"workflow/code-health-ci-consolidated-helpers-modern-go",
	"workflow/feature-store-epic-installable-workflow-features-catalog-and-project-scan",
	"workflow/gate-correctness-checks-an-agent-cannot-satisfy-by-accident",
	"workflow/harness-checks-the-work-ideas-from-rigone",
	"workflow/lessons-from-retros-kept-only-when-the-human-keeps-them",
	"workflow/project-health-trends-that-tell-the-owner-when-the-project-gets-slower",
	"workflow/types-of-work-slice-2-per-type-stats-init-template-with-types-an-epic-type",
}

// roadmapSlugProblems is what is wrong with the issue names page holds:
// a name on no board issue and not on gap, and a gap entry that resolves
// or that page no longer names.
func roadmapSlugProblems(page string, onBoard map[string]bool, gap []string) []string {
	named := map[string]bool{}
	for _, m := range roadmapSlugRe.FindAllStringSubmatch(page, -1) {
		named[m[1]] = true
	}
	gapped := map[string]bool{}
	for _, s := range gap {
		gapped[s] = true
	}
	var out []string
	for s := range named {
		if !onBoard[s] && !gapped[s] {
			out = append(out, "docs/roadmap.md names "+s+", which is no issue on the board: fix the name or drop it from the page")
		}
	}
	for _, s := range gap {
		switch {
		case onBoard[s]:
			out = append(out, s+" now resolves to an issue: remove it from the list (roadmapGap)")
		case !named[s]:
			out = append(out, "docs/roadmap.md no longer names "+s+": remove it from the list (roadmapGap)")
		}
	}
	sort.Strings(out)
	return out
}

// Every issue slug docs/roadmap.md names is an issue on the board, but for
// the dead ones on roadmapGap, which shrinks and never grows.
func TestRoadmapSlugsResolve(t *testing.T) {
	t.Run("rules", func(t *testing.T) {
		page := "Epics: `ui/alive-issue-name-here`, `cli/parked-epic-name-here#D-2`, `release/v0.N`, `origin/claude/some-branch-name`.\n"
		board := map[string]bool{"ui/alive-issue-name-here": true}
		gap := []string{"cli/parked-epic-name-here"}
		if got := roadmapSlugProblems(page, board, gap); len(got) != 0 {
			t.Errorf("live and gap-listed names: problems = %q, want none", got)
		}
		dead := page + "And `workflow/a-new-dead-name`.\n"
		if got := roadmapSlugProblems(dead, board, gap); len(got) != 1 || !strings.Contains(got[0], "names workflow/a-new-dead-name, which is no issue") {
			t.Errorf("a dead name outside the list: problems = %q, want it named", got)
		}
		board["cli/parked-epic-name-here"] = true
		if got := roadmapSlugProblems(page, board, gap); len(got) != 1 || !strings.Contains(got[0], "cli/parked-epic-name-here now resolves to an issue: remove it from the list") {
			t.Errorf("a gap-listed name that resolves: problems = %q, want remove it from the list", got)
		}
		delete(board, "cli/parked-epic-name-here")
		gone := strings.Replace(page, "`cli/parked-epic-name-here#D-2`, ", "", 1)
		if got := roadmapSlugProblems(gone, board, gap); len(got) != 1 || !strings.Contains(got[0], "no longer names cli/parked-epic-name-here: remove it from the list") {
			t.Errorf("a gap-listed name the page dropped: problems = %q, want remove it from the list", got)
		}
	})

	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "roadmap.md"))
	if err != nil {
		t.Fatal(err)
	}
	issues, err := LoadIssues(liveboard.Dir(t))
	if err != nil {
		t.Fatal(err)
	}
	onBoard := map[string]bool{}
	for _, is := range issues {
		onBoard[is.Slug] = true
	}
	for _, p := range roadmapSlugProblems(string(raw), onBoard, roadmapGap) {
		t.Error(p)
	}
}
