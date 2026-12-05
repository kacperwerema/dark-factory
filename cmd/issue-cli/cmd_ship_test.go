package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// shipFixture is cli/sample's project in a git repository whose main
// checkout is on main, with the issue's worktree on work/cli/sample one
// commit ahead and main one commit ahead of the cut.
func shipFixture(t *testing.T) (proj *tracker.Project, issuePath, root, tree string) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
	} {
		t.Setenv(k, v)
	}
	proj, issuePath = makeGateFixture(t, "in progress", "", true)
	root = filepath.Dir(proj.IssueDir)
	os.WriteFile(filepath.Join(root, ".gitignore"), []byte("issues/\n.worktrees/\nworkflow.yaml\n"), 0o644)
	git(t, root, "init", "-q", "-b", "main")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "init")
	tree = filepath.Join(root, ".worktrees", "cli", "sample")
	git(t, root, "worktree", "add", "-q", "-b", "work/cli/sample", tree)
	os.WriteFile(filepath.Join(tree, "feature.txt"), []byte("f\n"), 0o644)
	git(t, tree, "add", "feature.txt")
	git(t, tree, "commit", "-q", "-m", "feat: the feature")
	os.WriteFile(filepath.Join(root, "other.txt"), []byte("o\n"), 0o644)
	git(t, root, "add", "other.txt")
	git(t, root, "commit", "-q", "-m", "feat: another branch landed")
	withCwd(t, tree)
	t.Setenv(tracker.OwnSlugEnv, "cli/sample")
	return proj, issuePath, root, tree
}

// gitLine is git's output with the trailing newline dropped.
func gitLine(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return strings.TrimSpace(git(t, dir, args...))
}

// AC1: ship merges main, runs the check, fast-forwards main, posts the
// shas on the issue and ends with the LANDED line.
func TestShipCommandLandsTheIssueBranch(t *testing.T) {
	proj, issuePath, root, tree := shipFixture(t)
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("ship: %v\n%s%s", err, stdout, stderr)
	}
	head := gitLine(t, tree, "rev-parse", "HEAD")
	if got := gitLine(t, root, "rev-parse", "main"); got != head {
		t.Fatalf("main at %s, branch at %s", got, head)
	}
	if subj := gitLine(t, tree, "log", "-1", "--format=%s"); subj != "chore(merge): main into cli/sample" {
		t.Errorf("merge subject %q", subj)
	}
	if got := lastLine(stdout.String()); !shipTimes.MatchString(strings.TrimPrefix(got, "ship: LANDED "+head[:7]+" ")) {
		t.Errorf("last line %q, want ship: LANDED %s [<seconds per phase>]", got, head[:7])
	}
	body := mustRead(t, issuePath)
	if !strings.Contains(string(body), "progress: ship: check PASS at "+head[:7]) {
		t.Errorf("no progress comment naming the check's sha:\n%s", body)
	}
}

// ship's first line says it runs the full check and takes minutes, with
// the hint to give it a long timeout or run it in the background: a run
// under a shell tool's 2-minute default timeout was lost (one took 120 s).
func TestShipFirstLineSaysItTakesMinutes(t *testing.T) {
	proj, _, _, _ := shipFixture(t)
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("ship: %v\n%s%s", err, stdout, stderr)
	}
	first, _, _ := strings.Cut(stdout.String(), "\n")
	for _, want := range []string{"runs the full check (echo 'validate: PASS')", "takes minutes", "long timeout", "in the background"} {
		if !strings.Contains(first, want) {
			t.Errorf("first line %q, want it to contain %q", first, want)
		}
	}
}

// AC3: a refused fast-forward ends with NOT LANDED on the last stdout line
// and exit code 1; main stays where it was.
func TestShipCommandRefusedFastForwardExitsOne(t *testing.T) {
	proj, issuePath, root, _ := shipFixture(t)
	// An uncommitted feature.txt in the main checkout blocks the fast-forward.
	os.WriteFile(filepath.Join(root, "feature.txt"), []byte("dirty\n"), 0o644)
	git(t, root, "add", "feature.txt")
	before := gitLine(t, root, "rev-parse", "main")
	issueBefore := mustRead(t, issuePath)
	ctx, stdout, _ := newTestContext(proj, false)
	err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"})
	var code *exitCodeError
	if !errors.As(err, &code) || code.Code != 1 {
		t.Fatalf("err = %v, want exit code 1", err)
	}
	if got := lastLine(stdout.String()); !strings.HasPrefix(got, "ship: NOT LANDED (ff refused: ") {
		t.Errorf("last line %q", got)
	}
	if got := gitLine(t, root, "rev-parse", "main"); got != before {
		t.Error("main moved")
	}
	if got := mustRead(t, issuePath); string(got) != string(issueBefore) {
		t.Error("a refused ship changed the issue")
	}
}

// AC4: --dry-run prints the plan and changes nothing.
func TestShipCommandDryRunChangesNothing(t *testing.T) {
	proj, _, root, tree := shipFixture(t)
	mainBefore, headBefore := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD")
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--dry-run", "--check", "touch ran"}); err != nil {
		t.Fatalf("ship --dry-run: %v", err)
	}
	for _, want := range []string{"(dry run, nothing runs)", `merge main into work/cli/sample: "chore(merge): main into cli/sample"`, "check: touch ran"} {
		assertContains(t, stdout.String(), want)
	}
	if gitLine(t, root, "rev-parse", "main") != mainBefore || gitLine(t, tree, "rev-parse", "HEAD") != headBefore {
		t.Error("the dry run moved a branch")
	}
	if _, err := os.Stat(filepath.Join(tree, "ran")); err == nil {
		t.Error("the dry run ran the check")
	}
}

// shipChangelogFixture is shipFixture whose issue has a Shipping list with
// a changelog box, and whose main has CHANGELOG.md with an empty
// ## Unreleased at the branch's cut.
func shipChangelogFixture(t *testing.T) (proj *tracker.Project, issuePath, root, tree string) {
	t.Helper()
	proj, issuePath, root, tree = shipFixture(t)
	git(t, tree, "reset", "-q", "--hard", "HEAD~1")
	git(t, root, "reset", "-q", "--hard", "HEAD~1")
	os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte("# Changelog\n\nEntries go under ## Unreleased.\n\n## Unreleased\n\n## v0.1.0\n\n- the first release\n"), 0o644)
	git(t, root, "add", "CHANGELOG.md")
	git(t, root, "commit", "-q", "-m", "docs(changelog): start it")
	git(t, tree, "merge", "-q", "--ff-only", "main")
	os.WriteFile(filepath.Join(tree, "feature.txt"), []byte("f\n"), 0o644)
	git(t, tree, "add", "feature.txt")
	git(t, tree, "commit", "-q", "-m", "feat: the feature")
	os.WriteFile(filepath.Join(root, "other.txt"), []byte("o\n"), 0o644)
	git(t, root, "add", "other.txt")
	git(t, root, "commit", "-q", "-m", "feat: another branch landed")
	f, err := os.OpenFile(issuePath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("\n## Shipping\n\n- [ ] Changes committed\n- [ ] `CHANGELOG.md` entry added under `## Unreleased`\n- [ ] Local main fast-forwarded\n")
	f.Close()
	return proj, issuePath, root, tree
}

// AC1: a branch that adds no line under ## Unreleased is refused before
// the merge and the check, naming the Shipping changelog box.
func TestShipRefusesBranchWithoutChangelogLine(t *testing.T) {
	proj, _, root, tree := shipChangelogFixture(t)
	mainBefore, headBefore := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD")
	ctx, stdout, _ := newTestContext(proj, false)
	err := runShip(ctx, []string{"--check", "touch ran"})
	var code *exitCodeError
	if !errors.As(err, &code) || code.Code != 1 {
		t.Fatalf("err = %v, want exit code 1\n%s", err, stdout)
	}
	out := stdout.String()
	for _, want := range []string{"S2 (", "`CHANGELOG.md` entry added", `docs(changelog): `, "--no-changelog"} {
		assertContains(t, out, want)
	}
	if got := lastLine(out); got != "ship: NOT LANDED (no changelog line under ## Unreleased in CHANGELOG.md)" {
		t.Errorf("last line %q", got)
	}
	if gitLine(t, root, "rev-parse", "main") != mainBefore || gitLine(t, tree, "rev-parse", "HEAD") != headBefore {
		t.Error("a refused ship merged or moved main")
	}
	if _, err := os.Stat(filepath.Join(tree, "ran")); err == nil {
		t.Error("a refused ship ran the check")
	}
}

// AC2: a branch with the line ships as before.
func TestShipLandsBranchWithChangelogLine(t *testing.T) {
	proj, _, root, tree := shipChangelogFixture(t)
	cl := filepath.Join(tree, "CHANGELOG.md")
	text := strings.Replace(string(mustRead(t, cl)), "## Unreleased\n\n", "## Unreleased\n\n- the feature\n", 1)
	os.WriteFile(cl, []byte(text), 0o644)
	git(t, tree, "commit", "-q", "-am", "docs(changelog): the feature")
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("ship: %v\n%s%s", err, stdout, stderr)
	}
	if got, head := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD"); got != head {
		t.Fatalf("main at %s, branch at %s", got, head)
	}
}

// AC2: --no-changelog skips the check for an issue that rightly has none.
func TestShipNoChangelogFlagSkipsTheCheck(t *testing.T) {
	proj, _, root, tree := shipChangelogFixture(t)
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--no-changelog", "--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("ship --no-changelog: %v\n%s%s", err, stdout, stderr)
	}
	if got, head := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD"); got != head {
		t.Fatalf("main at %s, branch at %s", got, head)
	}
}

func TestUnreleasedLinesAdded(t *testing.T) {
	base := "# C\n\nprose about ## Unreleased\n\n## Unreleased\n\n- old\n\n## v1\n\n- released\n"
	for _, tc := range []struct {
		head string
		want int
	}{
		{base, 0},
		{strings.Replace(base, "- old\n", "- new\n- old\n", 1), 1},
		{strings.Replace(base, "- released\n", "- released\n- misplaced\n", 1), 0},
		{"# C\n\n## Unreleased\n\n- new\n\n## v2\n\n- old\n\n## v1\n\n- released\n", 1},
		{"# C\n\n## Unreleased\n\n## v2\n\n- old\n- released\n", 0},
	} {
		if got := len(unreleasedLinesAdded(base, tc.head)); got != tc.want {
			t.Errorf("unreleasedLinesAdded(head %q) = %d lines, want %d", tc.head, got, tc.want)
		}
	}
}

// AC2: a make validate the worker ran on this commit stands in for ship's
// check, and the progress comment names that run and its time.
func TestShipCommandNamesMakeValidatesRecord(t *testing.T) {
	proj, issuePath, root, tree := shipFixture(t)
	os.WriteFile(filepath.Join(tree, "Makefile"), []byte("validate:\n\t@echo 'validate: FAIL (ran)'; exit 1\n"), 0o644)
	git(t, tree, "add", "Makefile")
	git(t, tree, "commit", "-q", "-m", "build: validate")
	git(t, tree, "merge", "-q", "--no-edit", "main")
	head := gitLine(t, tree, "rev-parse", "HEAD")
	rec := gitLine(t, tree, "rev-parse", "--path-format=absolute", "--git-path", "ship/validated")
	os.MkdirAll(filepath.Dir(rec), 0o755)
	os.WriteFile(rec, []byte(head+" 2026-11-25T01:02:03Z 173s\n"), 0o644)
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--check", "make validate"}); err != nil {
		t.Fatalf("ship: %v\n%s%s", err, stdout, stderr)
	}
	if got := gitLine(t, root, "rev-parse", "main"); got != head {
		t.Fatalf("main at %s, branch at %s", got, head)
	}
	assertContains(t, stdout.String(), "check skipped: make validate passed at "+head[:7]+" at 2026-11-25T01:02:03Z (173s, ")
	assertContains(t, string(mustRead(t, issuePath)), "progress: ship: check PASS at "+head[:7]+" (make validate's own run at 2026-11-25T01:02:03Z, 173s)")
}
