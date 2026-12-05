package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStartComparesAHeldBranchWithMain: a work branch with commits of its
// own, held while main moved on (workflow/shipping-when-main-moves… sat 17
// days at its experiment gate), is told at start to compare it with main
// before more work, then merge; a fresh branch is only told to merge.
func TestStartComparesAHeldBranchWithMain(t *testing.T) {
	proj, g := shipProject(t, map[string]string{
		"alpha": depIssue("alpha", "in progress", ""),
		"fresh": depIssue("fresh", "in progress", ""),
	})
	commit := func(file, date string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(proj.WorkDir, file), []byte(file), 0o644); err != nil {
			t.Fatal(err)
		}
		g("add", file)
		t.Setenv("GIT_COMMITTER_DATE", date)
		t.Setenv("GIT_AUTHOR_DATE", date)
		g("commit", "-q", "-m", file)
	}
	g("branch", "work/fresh")
	g("checkout", "-q", "-b", "work/alpha")
	commit("alpha.txt", "2026-11-08T03:00:00Z")
	g("checkout", "-q", "main")
	commit("m1.txt", "2026-11-20T03:00:00Z")
	commit("m2.txt", "2026-11-24T03:00:00Z")

	ctx, out, _ := newTestContext(proj, false)
	if err := runStart(ctx, []string{"alpha"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"== Open branches ==\n",
		"Your branch is 2 commits behind main and has 1 commit main lacks, the last on 2026-11-08. Compare it with main before more work",
		"issue-cli --project test affected alpha, git diff --stat main...work/alpha, git log --oneline work/alpha..main\n",
		`Then merge main before editing anything: git merge main -m "chore(merge): main into alpha"`,
	} {
		assertContains(t, out.String(), want)
	}

	ctx, out, _ = newTestContext(proj, false)
	if err := runStart(ctx, []string{"fresh"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), `Your branch is 2 commits behind main. Merge it before editing anything: git merge main -m "chore(merge): main into fresh"`)
	if strings.Contains(out.String(), "Compare it with main") {
		t.Errorf("a branch with nothing of its own was told to compare:\n%s", out)
	}
}
