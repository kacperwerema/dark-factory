package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/standin"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// gitShim puts a git on PATH that writes each call's arguments to a log and
// runs the real git, and returns a function that reads the calls so far,
// each as its subcommand and first argument ("worktree list", "log
// --first-parent"), the -C folder and --no-optional-locks dropped.
func gitShim(t *testing.T) func() []string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	t.Setenv("GIT_SHIM_LOG", log)
	t.Setenv("GIT_SHIM_REAL", real)
	standin.Write(t, filepath.Join(dir, "git"), "printf '%s\\n' \"$*\" >> \"$GIT_SHIM_LOG\"\nexec \"$GIT_SHIM_REAL\" \"$@\"\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		data, _ := os.ReadFile(log)
		var calls []string
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			f := strings.Fields(line)
			for len(f) > 0 && (f[0] == "-C" || f[0] == "--no-optional-locks") {
				if f[0] == "-C" && len(f) > 1 {
					f = f[1:]
				}
				f = f[1:]
			}
			if len(f) > 2 {
				f = f[:2]
			}
			if len(f) > 0 {
				calls = append(calls, strings.Join(f, " "))
			}
		}
		return calls
	}
}

// makeBranchedProofFixture is makeProofFixture with the issue's branch,
// work/cli/sample, one commit ahead of main and checked out in
// .worktrees/cli/sample, so the proof walks its commits. Each call is a new
// repository: the process's git caches, keyed by the repository, start cold.
func makeBranchedProofFixture(t *testing.T, created string) *tracker.Project {
	t.Helper()
	proj, _, _ := makeProofFixture(t, created)
	root := filepath.Dir(proj.IssueDir)
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	wt := filepath.Join(root, ".worktrees", "cli", "sample")
	git(root, "worktree", "add", "-q", "-b", "work/cli/sample", wt)
	if err := os.WriteFile(filepath.Join(wt, "count.go"), []byte("package count\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(wt, "add", "count.go")
	git(wt, "commit", "-q", "-m", "feat: count on the card\n\nProves: AC1 TestCount")
	return proj
}

// The git commands checklist and context run on an issue whose proof gate is
// on, its branch in a worktree with a Proves: commit, every cache cold (a
// new process on a new commit). checklist, 5:
//
//	worktree list, for-each-ref (the issue's branch and its head; one
//	lookup serves the owner boxes and the proof), merge-base --is-ancestor
//	(merged yet?), log --first-parent (the branch's commits), grep -z (the
//	Proves: line's test), the last three for the proof hint only
//
// context, 6: worktree list and for-each-ref, then the open-branch scan:
// for-each-ref --no-merged, merge-base, rev-list --count, diff. It walks no
// proof: its box listing reads the owner part alone (proof.CollectOwners).
// Before: checklist 5 here and context 10, context listing the worktrees
// twice and walking the proof for its owner boxes. A second call on the same
// commits reads merge-base and the log from the disk cache
// (TestGitCacheKeepsAShaLogAndSharesTheWorktreeList): 3 and 4 on the board.
func TestChecklistAndContextGitCallCount(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(*Context, []string) error
		max  int
	}{
		{"checklist", runChecklist, 5},
		{"context", runShow, 6},
	} {
		t.Run(c.name, func(t *testing.T) {
			proj := makeBranchedProofFixture(t, "2026-10-23")
			calls := gitShim(t)
			ctx, _, _ := newTestContext(proj, false)
			if err := c.run(ctx, []string{"cli/sample"}); err != nil {
				t.Fatal(err)
			}
			got := calls()
			if len(got) > c.max {
				t.Errorf("%s ran %d git commands, want at most %d: %q", c.name, len(got), c.max, got)
			}
			if n := countCalls(got, "worktree list"); n != 1 {
				t.Errorf("%s ran git worktree list %d times, want once: %q", c.name, n, got)
			}
			for _, once := range []string{"log --first-parent", "grep -z", "merge-base --is-ancestor"} {
				if n := countCalls(got, once); n > 1 {
					t.Errorf("%s ran git %s %d times, want at most once: %q", c.name, once, n, got)
				}
			}
		})
	}
}

func countCalls(calls []string, want string) int {
	n := 0
	for _, c := range calls {
		if c == want {
			n++
		}
	}
	return n
}

// checklist prints the same text as before the git calls were cut, proof
// hint included; with the proof gate off (an issue created before the
// gate's since: date) it runs none of the proof's git commands.
func TestChecklistGoldenAndNoGitWithoutTheProofGate(t *testing.T) {
	proj := makeBranchedProofFixture(t, "2026-10-23")
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runChecklist(ctx, []string{"cli/sample"}); err != nil {
		t.Fatal(err)
	}
	const golden = `== Checklist (0/2) ==
## Acceptance Criteria
  AC1 [ ] The count shows on the card
  AC2 [ ] The card glows (visual)
Tick done boxes by id, several at once: issue-cli check cli/sample <id> [<id>...]
Box text wrong? issue-cli check-edit cli/sample <id> --text "..." (untick: issue-cli uncheck cli/sample <id>; drop, other ids stay: issue-cli check-remove cli/sample <id>; add one: issue-cli check-add cli/sample --section "<name>" --text "...")
Acceptance criteria are ticked by their proof, not by hand: 0/2 proven. See each link and what is missing: issue-cli prove cli/sample --list
`
	if got := stdout.String(); got != golden {
		t.Errorf("checklist printed\n%s\nwant\n%s", got, golden)
	}

	off := makeBranchedProofFixture(t, "2026-09-01")
	calls := gitShim(t)
	ctx, stdout, _ = newTestContext(off, false)
	if err := runChecklist(ctx, []string{"cli/sample"}); err != nil {
		t.Fatal(err)
	}
	// The branch lookup stays (worktree list, for-each-ref): the owner
	// boxes read the playtest runs and guided checks in its worktree.
	got := calls()
	for _, proofCall := range []string{"log --first-parent", "grep -z", "merge-base --is-ancestor"} {
		if n := countCalls(got, proofCall); n != 0 {
			t.Errorf("checklist without the proof gate ran git %s: %q", proofCall, got)
		}
	}
	if len(got) > 2 {
		t.Errorf("checklist without the proof gate ran %d git commands, want at most 2: %q", len(got), got)
	}
	if strings.Contains(stdout.String(), "ticked by their proof") {
		t.Errorf("proof hint without the proof gate:\n%s", stdout.String())
	}
}
