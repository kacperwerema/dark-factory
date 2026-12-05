package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/standin"
)

// issueWorktree puts a git worktree on work/<slug> under dir, named freely:
// the workflow declares no worktrees, the workers make one anyway.
func issueWorktree(t *testing.T, dir, slug string) string {
	t.Helper()
	return worktreeOn(t, dir, "work/"+slug)
}

// worktreeOn puts a git worktree on branch under dir.
func worktreeOn(t *testing.T, dir, branch string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init")
	wt := filepath.Join(dir, ".worktrees", "own-name")
	git("worktree", "add", "-q", "-b", branch, wt)
	resolved, err := filepath.EvalSymlinks(wt)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func TestCheckScriptUsesTheIssueBranchWorktreeWhenTheWorkflowHasNone(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	wt := issueWorktree(t, dir, checkSlug)

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--new", "lead-tab"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "✓ Wrote "+filepath.Join(wt, "scripts", "checks", "lead-tab.sh"))
	if pathExists(filepath.Join(dir, "scripts", "checks", "lead-tab.sh")) {
		t.Fatal("--new wrote into the main checkout")
	}

	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatalf("--list: %v", err)
	}
	assertContains(t, out.String(), "lead-tab  "+filepath.Join(wt, "scripts", "checks", "lead-tab.sh"))
}

// A merged work/<slug> keeps its worktree, with the code and scripts it had
// when it branched: the checks run from the project folder (main) instead.
func TestCheckScriptRunsAMergedBranchFromTheProjectFolder(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	wt := issueWorktree(t, dir, checkSlug)
	git := func(in string, args ...string) {
		cmd := exec.Command("git", append([]string{"-C", in, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	old := filepath.Join(wt, "scripts", "checks", "lead-tab.sh")
	os.MkdirAll(filepath.Dir(old), 0o755)
	os.WriteFile(old, []byte(checks.Skeleton(checkSlug, "lead-tab", nil)), 0o644)
	git(wt, "add", "scripts")
	git(wt, "commit", "-q", "-m", "check script")
	git(dir, "merge", "-q", "--ff-only", "work/"+checkSlug)
	// main moves on and fixes the script; the worktree keeps the old copy.
	os.WriteFile(filepath.Join(dir, "scripts", "checks", "lead-tab.sh"), []byte(checks.Skeleton(checkSlug, "lead-tab", nil)+"# fixed\n"), 0o644)
	git(dir, "commit", "-q", "-am", "fix the script")

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatalf("--list: %v", err)
	}
	assertContains(t, out.String(), "lead-tab  "+filepath.Join(dir, "scripts", "checks", "lead-tab.sh"))
	assertContains(t, out.String(), "work/"+checkSlug+" is merged into main")

	// --new still writes into the issue's worktree.
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--new", "second"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "✓ Wrote "+filepath.Join(wt, "scripts", "checks", "second.sh"))

	// Uncommitted work there: the worktree is in use again.
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatalf("--list: %v", err)
	}
	assertContains(t, out.String(), "lead-tab  "+old)
}

// The shipping step removes the scripts in a last commit before the merge:
// after it, check-script runs them from history, from the project folder.
func TestCheckScriptRunsAScriptTheMergeRemovedFromHistory(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	proj, dir := makeCheckScriptFixture(t, "")
	wt := issueWorktree(t, dir, checkSlug)
	git := func(in string, args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", in, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	writeCheckScript(t, wt, "lead-tab", checkSlug, `
echo "RAN from=$CHECKS_ROOT name=$CHECKS_NAME"
step TP3 "passes"
expect true fine
summary
`)
	writeCheckScript(t, wt, "other-issue", "cli/other", "echo OTHER\n")
	git(wt, "add", "scripts")
	git(wt, "commit", "-q", "-m", "check scripts")
	git(wt, "rm", "-q", "-r", "scripts")
	git(wt, "commit", "-q", "-m", "drop the check scripts before the merge")
	removedIn := git(wt, "rev-parse", "--short=7", "HEAD")
	// main moved meanwhile: a merge commit, which git log -- <path> would
	// simplify away (main never had the file) without --full-history.
	git(dir, "commit", "-q", "--allow-empty", "-m", "main moves on")
	git(dir, "merge", "-q", "--no-ff", "-m", "merge", "work/"+checkSlug)

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatalf("--list: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "lead-tab  scripts/checks/lead-tab.sh  (no owner run yet; from history: removed in "+removedIn+" before the merge)")
	assertNotContains(t, out.String(), "other-issue")

	ctx, out, _ = newTestContext(proj, true)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), `"from": "`+removedIn)

	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "scripts/checks/lead-tab.sh from history (removed in "+removedIn+" before the merge): running it from "+dir)
	assertContains(t, out.String(), "RAN from="+dir+" name=lead-tab")
	assertContains(t, out.String(), "✓ TP3 pass")
	if !pathExists(filepath.Join(dir, ".agent-logs", "checks", "lead-tab")) {
		t.Fatal("the run record isn't in the project folder")
	}

	// With the branch gone, only main's history holds it.
	git(dir, "worktree", "remove", "--force", wt)
	git(dir, "branch", "-q", "-D", "work/"+checkSlug)
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatalf("--list without the branch: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "from history: removed in "+removedIn)

	// A script back on disk wins over history.
	writeCheckScript(t, dir, "lead-tab", checkSlug, "summary\n")
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatal(err)
	}
	assertNotContains(t, out.String(), "from history")
}

// With the issue's worktree gone too, history is read from the project folder.
func TestCheckScriptFromHistoryWithoutItsWorktree(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "worktree: true\nstatuses:\n  - name: \"human-testing\"\n")
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	writeCheckScript(t, dir, "lead-tab", checkSlug, "summary\n")
	git("add", "scripts")
	git("commit", "-q", "-m", "check script")
	git("rm", "-q", "-r", "scripts")
	git("commit", "-q", "-m", "drop it")

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatalf("--list: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "lead-tab  scripts/checks/lead-tab.sh")
}

// A system with a space ("Level Design") gives a slug with a space: it has no
// work/<slug> branch, so the worker's worktree is the one it runs from.
func TestCheckScriptFindsScriptsForASlugWithASpace(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	level := filepath.Join(dir, "issues", "Level Design")
	os.MkdirAll(level, 0o755)
	os.WriteFile(filepath.Join(level, "rock-sentinel.md"), []byte("---\ntitle: \"rock sentinel\"\nstatus: \"human-testing\"\nsystem: \"Level Design\"\n---\n"), 0o644)
	const slug = "level design/rock-sentinel"
	wt := worktreeOn(t, dir, "art/rock-sentinel")
	script := filepath.Join(wt, "scripts", "checks", "probe.sh")

	old := workingDir
	t.Cleanup(func() { workingDir = old })
	os.MkdirAll(filepath.Join(wt, "scripts"), 0o755)
	workingDir = func() (string, error) { return filepath.Join(wt, "scripts"), nil }
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{slug, "--new", "probe"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "✓ Wrote "+script)
	assertContains(t, out.String(), "issue-cli check-script 'level design/rock-sentinel' --yes")
	if pathExists(filepath.Join(dir, "scripts", "checks", "probe.sh")) {
		t.Fatal("--new wrote into the main checkout")
	}
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{slug, "--list"}); err != nil {
		t.Fatalf("--list: %v", err)
	}
	assertContains(t, out.String(), "probe  "+script)

	// From the main checkout, a script there is found too.
	workingDir = func() (string, error) { return dir, nil }
	os.MkdirAll(filepath.Join(dir, "scripts", "checks"), 0o755)
	os.WriteFile(filepath.Join(dir, "scripts", "checks", "main.sh"), []byte(checks.Skeleton(slug, "main", nil)), 0o644)
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{slug, "--list"}); err != nil {
		t.Fatalf("--list from the main checkout: %v", err)
	}
	assertContains(t, out.String(), "main  ")
}

// A script from history that calls a probe beside it: the files under
// scripts/checks/ named after it, removed in the same commit, come back beside
// it, and $CHECKS_DIR names the folder they sit in (in a checkout too).
func TestCheckScriptFromHistoryRestoresItsProbe(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	proj, dir := makeCheckScriptFixture(t, "")
	wt := issueWorktree(t, dir, checkSlug)
	git := func(in string, args ...string) {
		cmd := exec.Command("git", append([]string{"-C", in, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	writeCheckScript(t, wt, "lead-tab", checkSlug, `
echo "DIR=$CHECKS_DIR"
step TP3 "the probe answers"
run "$CHECKS_DIR/lead-tab-probe.sh"
expect '[ $code = 0 ] && [ "$out" = probe-ok ]' "the probe ran"
step TP4 "its fixture is there"
run cat "$CHECKS_DIR/lead-tab/fixture.txt"
expect '[ "$out" = fixture-ok ]' "the fixture came back"
summary
`)
	checksDir := filepath.Join(wt, "scripts", "checks")
	standin.Write(t, filepath.Join(checksDir, "lead-tab-probe.sh"), "echo probe-ok\n")
	os.MkdirAll(filepath.Join(checksDir, "lead-tab"), 0o755)
	os.WriteFile(filepath.Join(checksDir, "lead-tab", "fixture.txt"), []byte("fixture-ok\n"), 0o644)
	standin.Write(t, filepath.Join(checksDir, "other-probe.sh"), "echo other\n")
	git(wt, "add", "scripts")
	git(wt, "commit", "-q", "-m", "check scripts")

	// In the worktree, $CHECKS_DIR is its scripts/checks.
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("run in the worktree: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "DIR="+checksDir)
	assertContains(t, out.String(), "✓ TP3 pass")

	git(wt, "rm", "-q", "-r", "scripts")
	git(wt, "commit", "-q", "-m", "drop the check scripts before the merge")
	git(dir, "merge", "-q", "--no-ff", "-m", "merge", "work/"+checkSlug)

	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--yes"}); err != nil {
		t.Fatalf("run from history: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "✓ TP3 pass")
	assertContains(t, out.String(), "✓ TP4 pass")
	assertNotContains(t, out.String(), "DIR="+checksDir)
}

// A project whose workers branch as <system>/<short> in .worktrees/<short>, with a
// workflow declaring no worktrees: check-script found neither work/<slug> nor
// a worktree around the current folder, and said there were no scripts. The
// one worktree whose script names the issue is where they run.
func TestCheckScriptFindsTheWorktreeWhoseScriptNamesTheIssue(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	wt := worktreeOn(t, dir, "gameplay/lead-tab")
	writeCheckScript(t, wt, "lead-tab", checkSlug, "summary\n")

	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatalf("--list: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "lead-tab  "+filepath.Join(wt, "scripts", "checks", "lead-tab.sh"))

	// A script for the issue in the main checkout (merged, or a project
	// working without worktrees) is where its checks are, as before.
	writeCheckScript(t, dir, "lead-tab", checkSlug, "summary\n")
	ctx, out, _ = newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--list"}); err != nil {
		t.Fatalf("--list with main's copy: %v", err)
	}
	assertContains(t, out.String(), "lead-tab  "+filepath.Join(dir, "scripts", "checks", "lead-tab.sh"))
}

// Two worktrees with a script for the same issue: check-script picks neither
// and names both.
func TestCheckScriptNamesEveryWorktreeWhenSeveralHoldTheIssuesScripts(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	one := worktreeOn(t, dir, "gameplay/lead-tab")
	two := filepath.Join(dir, ".worktrees", "second")
	cmd := exec.Command("git", "-C", dir, "worktree", "add", "-q", "-b", "gameplay/lead-tab-2", two)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	two, _ = filepath.EvalSymlinks(two)
	writeCheckScript(t, one, "lead-tab", checkSlug, "summary\n")
	writeCheckScript(t, two, "lead-tab", checkSlug, "summary\n# changed\n")

	ctx, _, _ := newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug, "--list"})
	if err == nil {
		t.Fatal("--list picked one of two worktrees")
	}
	assertContains(t, err.Error(), one)
	assertContains(t, err.Error(), two)
	assertContains(t, err.Error(), "from inside")
}

// A project's workers may branch as they like: --new writes into the worktree
// whose HANDOFF.md names the issue, before any script there could say so.
func TestCheckScriptNewFindsTheWorktreeByItsHandoff(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	wt := worktreeOn(t, dir, "work/short-name")
	if err := os.WriteFile(filepath.Join(wt, "HANDOFF.md"), []byte("# HANDOFF: "+checkSlug+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	ctx, out, _ := newTestContext(proj, false)
	if err := runCheckScript(ctx, []string{checkSlug, "--new", "lead-tab"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "✓ Wrote "+filepath.Join(wt, "scripts", "checks", "lead-tab.sh"))
}

// With no branch found, the refusal says what the lookup tried and the two
// fixes, rename the branch or name it in the branch: field.
func TestCheckScriptNoScriptsNamesTheBranchItLookedFor(t *testing.T) {
	proj, dir := makeCheckScriptFixture(t, "")
	worktreeOn(t, dir, "work/unrelated")
	t.Chdir(dir)
	ctx, _, _ := newTestContext(proj, false)
	err := runCheckScript(ctx, []string{checkSlug})
	var ce *exitCodeError
	if !errors.As(err, &ce) || ce.Code != 1 {
		t.Fatalf("err = %v, want exit 1", err)
	}
	for _, want := range []string{
		"no check scripts for cli/lead-tab",
		"no branch for cli/lead-tab: looked for a branch: field (unset), work/cli/lead-tab (no such branch)",
		"git branch -m <your-branch> work/cli/lead-tab, or issue-cli set-meta cli/lead-tab --key branch --value <your-branch>",
	} {
		assertContains(t, ce.Msg, want)
	}
}
