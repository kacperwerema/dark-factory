package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// commitCheckScript adds scripts/checks/<name>.sh for cli/sample on the
// branch in tree.
func commitCheckScript(t *testing.T, tree, name string) {
	t.Helper()
	dir := filepath.Join(tree, "scripts", "checks")
	os.MkdirAll(dir, 0o755)
	// not a stand-in: a guided check script ship only looks at, never runs
	os.WriteFile(filepath.Join(dir, name+".sh"), []byte("#!/usr/bin/env bash\n# issue: cli/sample\necho ok\n"), 0o755)
	git(t, tree, "add", "scripts/checks")
	git(t, tree, "commit", "-q", "-m", "test(checks): guided check")
}

// A guided check script still on the branch is refused before the merge
// and the check, naming the file and the commit that drops it: one landed
// on main six times in a day and each needed a drop commit and a second
// ship. Once dropped, the branch lands.
func TestShipRefusesWhileTheBranchHoldsACheckScript(t *testing.T) {
	proj, _, root, tree := shipFixture(t)
	commitCheckScript(t, tree, "sample-check")
	mainBefore, headBefore := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD")
	ctx, stdout, _ := newTestContext(proj, false)
	err := runShip(ctx, []string{"--check", "touch ran"})
	var code *exitCodeError
	if !errors.As(err, &code) || code.Code != 1 {
		t.Fatalf("err = %v, want exit code 1\n%s", err, stdout)
	}
	out := stdout.String()
	for _, want := range []string{"scripts/checks/sample-check.sh", `git rm -q -r scripts/checks`, `chore(checks): drop the guided check script before the merge`, "--keep-checks"} {
		assertContains(t, out, want)
	}
	if got := lastLine(out); got != "ship: NOT LANDED (guided check script on the branch: scripts/checks/sample-check.sh)" {
		t.Errorf("last line %q", got)
	}
	if gitLine(t, root, "rev-parse", "main") != mainBefore || gitLine(t, tree, "rev-parse", "HEAD") != headBefore {
		t.Error("a refused ship merged or moved main")
	}
	if _, err := os.Stat(filepath.Join(tree, "ran")); err == nil {
		t.Error("a refused ship ran the check")
	}

	git(t, tree, "rm", "-q", "-r", "scripts/checks")
	git(t, tree, "commit", "-q", "-m", "chore(checks): drop the guided check script before the merge")
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("ship after the drop: %v\n%s%s", err, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, "scripts", "checks", "sample-check.sh")); err == nil {
		t.Error("the dropped script reached main")
	}
}

// --keep-checks lands a branch whose check script is meant for main.
func TestShipKeepChecksLandsTheScript(t *testing.T) {
	proj, _, root, tree := shipFixture(t)
	commitCheckScript(t, tree, "sample-check")
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--keep-checks", "--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("ship --keep-checks: %v\n%s%s", err, stdout, stderr)
	}
	if got, head := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD"); got != head {
		t.Fatalf("main at %s, branch at %s", got, head)
	}
}

// --dry-run says ship would refuse a branch holding a check script.
func TestShipDryRunNamesTheCheckScript(t *testing.T) {
	proj, _, _, tree := shipFixture(t)
	commitCheckScript(t, tree, "sample-check")
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--dry-run"}); err != nil {
		t.Fatalf("ship --dry-run: %v", err)
	}
	assertContains(t, stdout.String(), "ship would refuse (guided check script on the branch: scripts/checks/sample-check.sh)")
}

// A repeat ship (a branch that landed, then took another commit) finds the
// changelog line its first landing put on main, instead of refusing for a
// line the merge base already holds.
func TestRepeatShipFindsTheChangelogEntryOnMain(t *testing.T) {
	proj, issuePath, root, tree := shipChangelogFixture(t)
	base := gitLine(t, tree, "rev-parse", "HEAD~1")
	if err := tracker.SaveStats(issuePath, tracker.StatsStore{Dispatches: []tracker.Dispatch{
		{At: time.Now(), Session: "agent-cli-sample", Agent: "claude", BaseBranch: "main", BaseSHA: base},
	}}); err != nil {
		t.Fatal(err)
	}
	cl := filepath.Join(tree, "CHANGELOG.md")
	text := strings.Replace(string(mustRead(t, cl)), "## Unreleased\n\n", "## Unreleased\n\n- the feature\n", 1)
	os.WriteFile(cl, []byte(text), 0o644)
	git(t, tree, "commit", "-q", "-am", "docs(changelog): the feature")
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("first ship: %v\n%s%s", err, stdout, stderr)
	}

	os.WriteFile(filepath.Join(tree, "feature.txt"), []byte("f2\n"), 0o644)
	git(t, tree, "commit", "-q", "-am", "fix: the feature, again")
	ctx, stdout, stderr = newTestContext(proj, false)
	if err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("repeat ship: %v\n%s%s", err, stdout, stderr)
	}
	assertContains(t, stdout.String(), "ship: the branch's changelog line is already on main (CHANGELOG.md): - the feature")
	if got, head := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD"); got != head {
		t.Fatalf("main at %s, branch at %s", got, head)
	}
}

// Without its own line anywhere since the dispatch base, a repeat-looking
// branch is still refused: main's other entries don't count.
func TestShipStillRefusesWhenOnlyOtherEntriesAreOnMain(t *testing.T) {
	proj, issuePath, root, tree := shipChangelogFixture(t)
	base := gitLine(t, tree, "rev-parse", "HEAD~1")
	if err := tracker.SaveStats(issuePath, tracker.StatsStore{Dispatches: []tracker.Dispatch{
		{At: time.Now(), Session: "agent-cli-sample", Agent: "claude", BaseBranch: "main", BaseSHA: base},
	}}); err != nil {
		t.Fatal(err)
	}
	cl := filepath.Join(root, "CHANGELOG.md")
	text := strings.Replace(string(mustRead(t, cl)), "## Unreleased\n\n", "## Unreleased\n\n- someone else's\n", 1)
	os.WriteFile(cl, []byte(text), 0o644)
	git(t, root, "commit", "-q", "-am", "docs(changelog): another issue")
	git(t, tree, "merge", "-q", "-m", "chore(merge): main into cli/sample", "main")
	ctx, stdout, _ := newTestContext(proj, false)
	err := runShip(ctx, []string{"--check", "touch ran"})
	var code *exitCodeError
	if !errors.As(err, &code) || code.Code != 1 {
		t.Fatalf("err = %v, want exit code 1\n%s", err, stdout)
	}
}
