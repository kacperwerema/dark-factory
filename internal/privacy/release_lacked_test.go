package privacy

import (
	"slices"
	"testing"
)

// Lacked answers for a build (here the release branch) which of a ref's
// commits it lacks: report-bug and the lead tick both ask it. The build has
// a commit by SHA, by patch (picked without -x) or by an -x line whose patch
// differs, and a merge, which git cherry never lists, by SHA or -x line only.
func TestLackedByShaPatchPickLineAndMerge(t *testing.T) {
	t.Parallel()
	r, wt := pickRepo(t)
	base := run(t, r.root, "git", "rev-parse", "main")
	byPatch := r.commitMain(t, "patch.go", "package main // patch\n", "", "fix: by patch")
	byLine := r.commitMain(t, "line.go", "package main // main's line\n", "", "fix: by line")
	missing := r.commitMain(t, "missing.go", "package main // missing\n", "", "fix: missing")
	run(t, r.root, "git", "checkout", "-q", "-b", "side", base)
	r.commitMain(t, "side.go", "package main // side\n", "", "feat: side")
	run(t, r.root, "git", "checkout", "-q", "main")
	run(t, r.root, "git", "merge", "-q", "--no-ff", "side", "-m", "chore(merge): side")
	merge := run(t, r.root, "git", "rev-parse", "HEAD")
	all := []string{base, byPatch, byLine, missing, merge}

	run(t, wt, "git", "cherry-pick", byPatch)
	commitPick := func(file, text, of string) {
		write(t, wt+"/"+file, text)
		run(t, wt, "git", "add", ".")
		run(t, wt, "git", "commit", "-q", "-m", "fix: "+file+"\n\n(cherry picked from commit "+of+")")
	}
	commitPick("line.go", "package main // the branch's line\n", byLine)

	lacked := func(rev string) []string {
		t.Helper()
		got, err := Lacked(r.root, rev, "main", all)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got, want := lacked("release/v0.54"), []string{missing, merge}; !slices.Equal(got, want) {
		t.Fatalf("the branch lacks %v, want %v", got, want)
	}
	commitPick("side.go", "package main // side, reworked\n", merge)
	if got, want := lacked("release/v0.54"), []string{missing}; !slices.Equal(got, want) {
		t.Fatalf("with the merge picked the branch lacks %v, want %v", got, want)
	}
	if got := lacked("main"); len(got) != 0 {
		t.Fatalf("main lacks its own %v", got)
	}
}
