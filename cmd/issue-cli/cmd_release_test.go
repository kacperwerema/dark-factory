package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/privacy"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

const snapshotsBlock = "privacy:\n  code: snapshots\n  decided: \"2026-10-24, owner: \\\"private dev\\\"\"\n"

// releaseViewer serves release.json with body.
func releaseViewer(t *testing.T, body string) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/release.json") {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestReleaseCutRefusesUnlessTheCardSaysReady(t *testing.T) {
	proj, _, _ := makePrivacyFixture(t, snapshotsBlock)
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.54","cut":"v0.54.0","rc":true,"checks":[{"key":"issues","text":"Every 0.54 issue done","detail":"","ok":false},{"key":"ci","text":"Local CI green","detail":"main red since abc","ok":false}]}}`)
	ctx, _, _ := newTestContext(proj, false)
	err := runRelease(ctx, []string{"cut", "v0.54.0"})
	if err == nil || !strings.Contains(err.Error(), "does not say ready to cut v0.54.0") || !strings.Contains(err.Error(), "✗ Local CI green: main red since abc") {
		t.Errorf("err = %v", err)
	}
	ctx, _, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"cut", "v0.55.0"}); err == nil || !strings.Contains(err.Error(), "the milestone to cut is v0.54.0") {
		t.Errorf("wrong version = %v", err)
	}
}

func TestReleaseCutTagsTheCandidateOnTheBranch(t *testing.T) {
	proj, root, _ := makePrivacyFixture(t, "")
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.54","cut":"v0.54.0","rc":true,"ready":false,"cut_next":"v0.54.0-rc.1","checks":[]}}`)
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"cut", "0.54.0"}); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(root, ".worktrees", "release-v0.54")
	assertContains(t, stdout.String(), "✓ Created release/v0.54 from main, worktree "+wt)
	assertContains(t, stdout.String(), "✓ Tagged v0.54.0-rc.1 on release/v0.54 (local; never push a candidate tag)")
	if strings.Contains(stdout.String(), "Pushed") {
		t.Error("without code: snapshots the branch must not be pushed")
	}
	if got := gitOut(t, root, "rev-parse", "v0.54.0-rc.1^{commit}"); got != gitOut(t, root, "rev-parse", "release/v0.54") {
		t.Error("the candidate is not on the branch tip")
	}

	// pick finds the only release worktree by itself.
	gitIn(t, root, "checkout", "-q", "-b", "work/ui/a")
	os.WriteFile(filepath.Join(root, "fix.go"), []byte("package main\n"), 0o644)
	gitIn(t, root, "add", "fix.go")
	gitIn(t, root, "commit", "-q", "-m", "fix")
	gitIn(t, root, "checkout", "-q", "main")
	ctx, stdout, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"pick", "ui/a"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), "✓ Picked 1 commit onto release/v0.54")
}

// Before release setup origin is still the public repo: cut refuses, says
// why and how to switch, and pushes nothing. After setup it pushes the branch
// to origin, now the dev repo.
func TestReleaseCutPushesOnlyAfterTheSwitch(t *testing.T) {
	proj, root, _ := makePrivacyFixture(t, snapshotsBlock)
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.54","cut":"v0.54.0","rc":true,"ready":false,"cut_next":"v0.54.0-rc.1","checks":[]}}`)
	base := filepath.Dir(root)
	public, dev := filepath.Join(base, "public.git"), filepath.Join(base, "dev.git")
	gitIn(t, base, "init", "-q", "--bare", "-b", "main", public)
	gitIn(t, base, "init", "-q", "--bare", "-b", "main", dev)
	gitIn(t, root, "remote", "add", "origin", public)
	gitIn(t, root, "push", "-q", "origin", "main")
	before := gitOut(t, root, "ls-remote", public)

	ctx, stdout, _ := newTestContext(proj, false)
	err := runRelease(ctx, []string{"cut", "v0.54.0"})
	if err == nil {
		t.Fatal("cut before the switch succeeded")
	}
	assertContains(t, err.Error(), "not cutting v0.54.0: privacy.code is snapshots, but there is no public remote, so origin ("+public+") may still be the public repo and nothing is pushed to it")
	assertContains(t, err.Error(), "issue-cli release setup --dev <private dev repo url>")
	if after := gitOut(t, root, "ls-remote", public); after != before {
		t.Errorf("origin (public) got refs: %q -> %q", before, after)
	}
	if gitOut(t, root, "branch", "--list", "release/*") != "" || gitOut(t, root, "tag", "-l") != "" {
		t.Error("the refused cut left a branch or tag")
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q", stdout.String())
	}

	if _, err := privacy.Setup(root, dev, &tracker.PrivacyConfig{Code: "snapshots"}); err != nil {
		t.Fatal(err)
	}
	ctx, stdout, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"cut", "v0.54.0"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), "✓ Pushed release/v0.54 to origin (the dev repo)")
	assertContains(t, gitOut(t, root, "ls-remote", dev), "refs/heads/release/v0.54")
	if after := gitOut(t, root, "ls-remote", public); after != before {
		t.Errorf("public got refs after the switch: %q -> %q", before, after)
	}
}

func TestReleasePublishRefusals(t *testing.T) {
	proj, _, _ := makePrivacyFixture(t, "")
	ctx, _, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"publish", "v0.54.0"}); err == nil || !strings.Contains(err.Error(), "publishes by pushing main") {
		t.Errorf("without snapshots = %v", err)
	}
	if err := runRelease(ctx, []string{"setup", "--dev", "/x"}); err == nil || !strings.Contains(err.Error(), "the owner has not chosen private development") {
		t.Errorf("setup without snapshots = %v", err)
	}

	proj, _, _ = makePrivacyFixture(t, snapshotsBlock)
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.54","cut":"v0.54.0","rc":true,"soaking":false,"candidate":"v0.54.0-rc.1","checks":[{"key":"soaked","text":"Nothing picked onto release/v0.54 after v0.54.0-rc.1","detail":"1 commit since","ok":false}]}}`)
	ctx, _, _ = newTestContext(proj, false)
	err := runRelease(ctx, []string{"publish", "v0.54.0"})
	if err == nil || !strings.Contains(err.Error(), "does not say a v0.54.0 candidate is soaking") || !strings.Contains(err.Error(), "1 commit since") {
		t.Errorf("not soaking = %v", err)
	}
	ctx, _, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"setup"}); err == nil || !strings.Contains(err.Error(), "needs --dev <url>") {
		t.Errorf("setup without --dev = %v", err)
	}
}

func TestReleasePublishDryRunShowsThePublicCommit(t *testing.T) {
	proj, root, _ := makePrivacyFixture(t, snapshotsBlock+"workbench:\n  changelog: CHANGELOG.md\n")
	os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte("# Changelog\n\n## Unreleased\n\n- feature A\n"), 0o644)
	gitIn(t, root, "add", "CHANGELOG.md")
	gitIn(t, root, "commit", "-q", "-m", "docs: changelog")
	public := filepath.Join(filepath.Dir(root), "public.git")
	gitIn(t, filepath.Dir(root), "init", "-q", "--bare", "-b", "main", public)
	gitIn(t, root, "remote", "add", "public", public)
	gitIn(t, root, "push", "-q", "public", "main")
	gitIn(t, root, "config", "issue-cli.publicbase", gitOut(t, root, "rev-parse", "main"))
	cut, err := privacy.Cut(root, "v0.54.0", "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	prev, _ := os.Getwd()
	if err := os.Chdir(cut.Worktree); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.54","cut":"v0.54.0","rc":true,"soaking":false,"candidate":"v0.54.0-rc.1","checks":[{"key":"ci","text":"Local CI not red on main","ok":true},{"key":"validated","text":"Candidate v0.54.0-rc.1 validated in the release worktree","detail":"not validated: issue-cli release check v0.54.0","ok":false},{"key":"soaked","text":"Soaked a day","detail":"2h so far","ok":false}]}}`)
	before := gitOut(t, root, "ls-remote", public)

	ctx, stdout, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"publish", "v0.54.0", "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	out := stdout.String()
	assertContains(t, out, "Dry run: nothing was committed, tagged or pushed.")
	assertContains(t, out, "the old history recorded at setup: v0.54.0 goes on top of it")
	assertContains(t, out, "  | v0.54.0\n  | \n  | - feature A\n")
	assertContains(t, out, "CHANGELOG.md's ## Unreleased renamed to ## v0.54.0")
	assertContains(t, out, "The checks it reads (Waiting for release):\n  ✓ Local CI not red on main\n  ✗ Candidate v0.54.0-rc.1 validated in the release worktree: not validated: issue-cli release check v0.54.0\n")
	assertContains(t, out, "The real run would refuse now:")
	assertContains(t, out, "2h so far")
	if after := gitOut(t, root, "ls-remote", public); after != before {
		t.Errorf("public moved: %q -> %q", before, after)
	}
	if gitOut(t, root, "tag", "-l", "v0.54.0") != "" {
		t.Error("the dry run tagged v0.54.0")
	}

	// The real run refuses on the card, and points at the dry run.
	ctx, _, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"publish", "v0.54.0"}); err == nil || !strings.Contains(err.Error(), "See what it would publish: issue-cli --project test release publish v0.54.0 --dry-run") {
		t.Errorf("real publish = %v", err)
	}
}

// The card's main commits without a Refs: line (release pick <slug> never
// finds them) show in the dry run with each one's pick command.
func TestReleasePublishDryRunListsMainCommitsWithoutRefs(t *testing.T) {
	proj, root, _ := makePrivacyFixture(t, snapshotsBlock+"workbench:\n  changelog: CHANGELOG.md\n")
	os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte("# Changelog\n\n## Unreleased\n\n- feature A\n"), 0o644)
	gitIn(t, root, "add", "CHANGELOG.md")
	gitIn(t, root, "commit", "-q", "-m", "docs: changelog")
	public := filepath.Join(filepath.Dir(root), "public.git")
	gitIn(t, filepath.Dir(root), "init", "-q", "--bare", "-b", "main", public)
	gitIn(t, root, "remote", "add", "public", public)
	gitIn(t, root, "push", "-q", "public", "main")
	gitIn(t, root, "config", "issue-cli.publicbase", gitOut(t, root, "rev-parse", "main"))
	cut, err := privacy.Cut(root, "v0.54.0", "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	// On main after the cut: a .go fix without Refs:, and the changelog.
	os.WriteFile(filepath.Join(root, "fix.go"), []byte("package main\n"), 0o644)
	gitIn(t, root, "add", "fix.go")
	gitIn(t, root, "commit", "-q", "-m", "fix(cli): a follow-up commit")
	fix := gitOut(t, root, "rev-parse", "HEAD")
	os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte("# Changelog\n\n## Unreleased\n\n- fixed\n- feature A\n"), 0o644)
	gitIn(t, root, "commit", "-q", "-am", "docs(changelog): fixed")
	noRefs, err := privacy.NoRefs(root, "release/v0.54", "main", "CHANGELOG.md")
	if err != nil || len(noRefs) != 1 || noRefs[0].SHA != fix {
		t.Fatalf("NoRefs = %+v, %v; want only %s", noRefs, err, fix)
	}
	card, _ := json.Marshal(map[string]any{"milestone": map[string]any{"version": "0.54", "cut": "v0.54.0", "rc": true, "candidate": "v0.54.0-rc.1", "no_refs": noRefs, "checks": []any{}}})
	proj.ViewerURL = releaseViewer(t, string(card))
	prev, _ := os.Getwd()
	if err := os.Chdir(cut.Worktree); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })

	ctx, stdout, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"publish", "v0.54.0", "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	short := fix[:7]
	assertContains(t, stdout.String(), "On main, not on release/v0.54, with no Refs: line (release pick <slug> never finds them; pick one by sha if the release needs it):\n  "+short+" fix(cli): a follow-up commit\n    issue-cli release pick "+short+"\n")
	if strings.Contains(stdout.String(), "docs(changelog): fixed") {
		t.Errorf("the changelog-only commit is listed:\n%s", stdout)
	}
}

// A guided check script on the release branch that main lacks (a pick
// brought it with a mixed commit) shows in the dry run by file name, read
// from git, not only from the card.
func TestReleasePublishDryRunListsStrayCheckScripts(t *testing.T) {
	proj, root, _ := makePrivacyFixture(t, snapshotsBlock+"workbench:\n  changelog: CHANGELOG.md\n")
	os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte("# Changelog\n\n## Unreleased\n\n- feature A\n"), 0o644)
	gitIn(t, root, "add", "CHANGELOG.md")
	gitIn(t, root, "commit", "-q", "-m", "docs: changelog")
	public := filepath.Join(filepath.Dir(root), "public.git")
	gitIn(t, filepath.Dir(root), "init", "-q", "--bare", "-b", "main", public)
	gitIn(t, root, "remote", "add", "public", public)
	gitIn(t, root, "push", "-q", "public", "main")
	gitIn(t, root, "config", "issue-cli.publicbase", gitOut(t, root, "rev-parse", "main"))
	cut, err := privacy.Cut(root, "v0.54.0", "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(cut.Worktree, "scripts", "checks"), 0o755)
	os.WriteFile(filepath.Join(cut.Worktree, "scripts", "checks", "direct-publishing.sh"), []byte("echo check\n"), 0o644)
	gitIn(t, cut.Worktree, "add", "scripts")
	gitIn(t, cut.Worktree, "commit", "-q", "-m", "fix: a mixed pick")
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.54","cut":"v0.54.0","rc":true,"candidate":"v0.54.0-rc.1","checks":[]}}`)
	prev, _ := os.Getwd()
	if err := os.Chdir(cut.Worktree); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })

	ctx, stdout, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"publish", "v0.54.0", "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), "Guided check scripts on release/v0.54 that main no longer has")
	assertContains(t, stdout.String(), "\n  scripts/checks/direct-publishing.sh\n")
}

// A patch release (v0.54.1) is cut on the existing release/v0.54 without
// the milestone check, and publish reads the card's patch row.
func TestReleaseCutAndPublishAPatch(t *testing.T) {
	proj, root, _ := makePrivacyFixture(t, "")
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.54","cut":"v0.54.0","rc":true,"ready":false,"cut_next":"v0.54.0-rc.1","checks":[]}}`)
	ctx, _, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"cut", "v0.54.1"}); err == nil || !strings.Contains(err.Error(), "Cut v0.54.0 first") {
		t.Errorf("a patch before its release = %v", err)
	}
	ctx, _, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"cut", "v0.54.0"}); err != nil {
		t.Fatal(err)
	}
	// The card now names v0.55 as the milestone: the patch cut ignores it.
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.55","cut":"v0.55.0","rc":true,"checks":[]}}`)
	os.WriteFile(filepath.Join(root, "fix.go"), []byte("package main // fix\n"), 0o644)
	gitIn(t, root, "add", "fix.go")
	gitIn(t, root, "commit", "-q", "-m", "fix: P\n\nRefs: ui/p")
	ctx, _, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"pick", "ui/p"}); err != nil {
		t.Fatal(err)
	}
	// Publish's changelog move on main ("v0.54.0 is published") is skipped
	// by name: the branch already has that heading.
	os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte("# Changelog\n\n## Unreleased\n\n- fix P\n"), 0o644)
	gitIn(t, root, "add", "CHANGELOG.md")
	gitIn(t, root, "commit", "-q", "-m", "docs(changelog): fix P")
	os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte("# Changelog\n\n## Unreleased\n\n## v0.54.0 — 2026-11-02\n\n- fix P\n"), 0o644)
	gitIn(t, root, "commit", "-q", "-am", "docs(changelog): v0.54.0 is published")
	moved := gitOut(t, root, "rev-parse", "--short=7", "HEAD")
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"pick", moved}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), "✓ Skipped publish's changelog move on main ("+moved+"): release/v0.54 already has that version heading\nNothing to pick.")
	ctx, stdout, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"cut", "v0.54.1"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), "✓ Tagged v0.54.1-rc.1 on release/v0.54 (a patch release on the existing branch")
	if got := gitOut(t, root, "rev-parse", "v0.54.1-rc.1^{commit}"); got != gitOut(t, root, "rev-parse", "release/v0.54") {
		t.Error("the patch candidate is not on the branch tip")
	}

	proj, _, _ = makePrivacyFixture(t, snapshotsBlock)
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.55","cut":"v0.55.0","rc":true,"checks":[]}}`)
	ctx, _, _ = newTestContext(proj, false)
	err := runRelease(ctx, []string{"publish", "v0.54.1"})
	if err == nil || !strings.Contains(err.Error(), "does not say a v0.54.1 candidate is soaking") || !strings.Contains(err.Error(), "no candidate of it on the card") {
		t.Errorf("no patch on the card = %v", err)
	}
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.55","cut":"v0.55.0","rc":true,"checks":[]},"patch":{"version":"0.54.1","cut":"v0.54.1","rc":true,"ready":true,"soaking":true,"candidate":"v0.54.1-rc.1","branch":"release/v0.54","checks":[]}}`)
	ctx, _, _ = newTestContext(proj, false)
	err = runRelease(ctx, []string{"publish", "v0.54.1"})
	if err == nil || strings.Contains(err.Error(), "does not say") || !strings.Contains(err.Error(), "publish runs on release/v0.54") {
		t.Errorf("a soaking patch = %v, want past the card to the worktree check", err)
	}
}

// One version is supported: with v0.63.0 published, cut, pick and publish
// refuse v0.62.x and name the rule; a leftover release-v0.62 worktree does
// not make pick ask for --release.
func TestReleaseRefusesAVersionOlderThanTheNewestPublished(t *testing.T) {
	proj, root, _ := makePrivacyFixture(t, snapshotsBlock)
	gitIn(t, root, "tag", "v0.63.0")
	for _, args := range [][]string{
		{"cut", "v0.62.1"},
		{"cut", "v0.62.0"},
		{"pick", "--release", "v0.62.0", "ui/a"},
		{"publish", "v0.62.1"},
	} {
		ctx, stdout, _ := newTestContext(proj, false)
		err := runRelease(ctx, args)
		if err == nil {
			t.Fatalf("%v succeeded", args)
		}
		assertContains(t, err.Error(), "is older than v0.63.0, and one version is supported: the newest published release")
		if stdout.Len() != 0 {
			t.Errorf("%v printed %q", args, stdout.String())
		}
	}
	if tags := gitOut(t, root, "tag", "-l"); strings.TrimSpace(tags) != "v0.63.0" {
		t.Errorf("a refused call left tags: %q", tags)
	}

	wts := []string{filepath.Join(root, ".worktrees", "release-v0.62"), filepath.Join(root, ".worktrees", "release-v0.63")}
	if got := supportedWorktrees(root, wts); len(got) != 1 || got[0] != wts[1] {
		t.Errorf("supportedWorktrees = %v, want only release-v0.63", got)
	}
}

// A patch with nothing under ## Unreleased can never publish (the card's
// patch changelog check), so the cut refuses it before tagging and a pick
// that leaves ## Unreleased empty warns; a picked changelog line lets the
// cut through.
func TestReleasePatchCutRefusesWithNothingUnreleased(t *testing.T) {
	proj, root, _ := makePrivacyFixture(t, "workbench:\n  changelog: CHANGELOG.md\n")
	os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte("# Changelog\n\n## Unreleased\n\n- feature A\n"), 0o644)
	gitIn(t, root, "add", "CHANGELOG.md")
	gitIn(t, root, "commit", "-q", "-m", "docs(changelog): feature A")
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.54","cut":"v0.54.0","rc":true,"ready":false,"cut_next":"v0.54.0-rc.1","checks":[]}}`)
	ctx, _, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"cut", "v0.54.0"}); err != nil {
		t.Fatal(err)
	}
	// v0.54.0 is published: its heading replaces ## Unreleased on the branch.
	wt := filepath.Join(root, ".worktrees", "release-v0.54")
	os.WriteFile(filepath.Join(wt, "CHANGELOG.md"), []byte("# Changelog\n\n## v0.54.0 — 2026-11-20\n\n- feature A\n"), 0o644)
	gitIn(t, wt, "commit", "-q", "-am", "docs(changelog): v0.54.0")

	// A fix without its changelog line: the pick warns.
	os.WriteFile(filepath.Join(root, "fix.go"), []byte("package main // fix\n"), 0o644)
	gitIn(t, root, "add", "fix.go")
	gitIn(t, root, "commit", "-q", "-m", "fix: P\n\nRefs: ui/p")
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"pick", "ui/p"}); err != nil {
		t.Fatal(err)
	}
	warning := "warning: none of the picked commits adds a changelog line and release/v0.54 has nothing under ## Unreleased"
	assertContains(t, stdout.String(), warning)

	// The cut refuses in one line and tags nothing.
	ctx, stdout, _ = newTestContext(proj, false)
	err := runRelease(ctx, []string{"cut", "v0.54.1"})
	if err == nil {
		t.Fatal("cut v0.54.1 with nothing under ## Unreleased succeeded")
	}
	assertContains(t, err.Error(), "not cutting v0.54.1: release/v0.54 has no ## v0.54.1 heading and nothing under ## Unreleased in CHANGELOG.md")
	assertContains(t, err.Error(), "pick a commit with its changelog line")
	if strings.Contains(err.Error(), "\n") || stdout.Len() != 0 {
		t.Errorf("want one line, got err %q, stdout %q", err, stdout.String())
	}
	if tags := gitOut(t, root, "tag", "-l", "v0.54.1-rc.*"); tags != "" {
		t.Errorf("a refused cut tagged %q", tags)
	}

	// The changelog line added on main and picked: no warning, the cut tags.
	data, _ := os.ReadFile(filepath.Join(root, "CHANGELOG.md"))
	os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte(strings.Replace(string(data), "## Unreleased\n\n", "## Unreleased\n\n- fix P\n", 1)), 0o644)
	gitIn(t, root, "commit", "-q", "-am", "docs(changelog): fix P\n\nRefs: ui/q")
	ctx, stdout, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"pick", "ui/q"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), "warning:") {
		t.Errorf("a pick with its changelog line warned:\n%s", stdout.String())
	}
	ctx, stdout, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"cut", "v0.54.1"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), "✓ Tagged v0.54.1-rc.1 on release/v0.54")
}
