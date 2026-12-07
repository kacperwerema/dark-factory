package tracker

import (
	"reflect"
	"testing"
)

// A transition asks for the branch's changes up to three times (the
// decisions_respected rule, the footprint line, the work tags): the head
// and main come from the ref snapshot and merge-base and diff are keyed by
// sha, so a second ask on the same commits runs no git, and a new commit on
// the branch is still seen.
func TestBranchChangesRunsGitOnceForTheSameCommits(t *testing.T) {
	r := newRespectedRepo(t)
	base := r.branch("orchard/child")
	r.write("internal/store/db.go", "package store\n// rewritten\n")
	r.commit("feat: rewrite the store")
	r.git("checkout", "-q", "main")
	r.write("README.md", "main moved\n")
	r.commit("docs: main moves on")
	b := newRespectedBoard(t, r.dir, "Nothing cited.", base)

	calls := countGitCalls(t)
	first, err := BranchChanges(r.dir, b.issue)
	if err != nil || first.Warn != "" {
		t.Fatalf("first: %+v %v", first, err)
	}
	if want := []string{"internal/store/db.go"}; !reflect.DeepEqual(first.Files, want) {
		t.Fatalf("files %v, want %v", first.Files, want)
	}
	if n := calls("rev-parse"); n != 0 {
		t.Fatalf("%d rev-parse runs: the head comes from the ref snapshot", n)
	}
	runs := calls("")
	for i := 0; i < 2; i++ {
		again, err := BranchChanges(r.dir, b.issue)
		if err != nil || !reflect.DeepEqual(again, first) {
			t.Fatalf("ask %d: %+v %v, want %+v", i+2, again, err, first)
		}
	}
	if n := calls("") - runs; n != 0 {
		t.Fatalf("asking again on the same commits ran git %d times, want 0", n)
	}
	if n := calls("diff"); n != 1 {
		t.Fatalf("diff ran %d times over three asks, want 1", n)
	}

	r.git("checkout", "-q", "work/orchard/child")
	r.write("web/page.html", "<p>new\n")
	r.commit("feat: page")
	r.git("checkout", "-q", "main")
	later, err := BranchChanges(r.dir, b.issue)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"internal/store/db.go", "web/page.html"}; !reflect.DeepEqual(later.Files, want) {
		t.Fatalf("after a new commit: %v, want %v", later.Files, want)
	}
}
