package main

import (
	"errors"
	"strings"
	"testing"
)

// A branch that rightly has no changelog entry lands with --no-changelog,
// and ship then ticks the Shipping changelog box N/A itself: before, S2 was
// left open with no N/A form, so transition --to done refused it.
func TestShipNoChangelogTicksTheChangelogBoxNA(t *testing.T) {
	proj, issuePath, _, _ := shipChangelogFixture(t)
	ctx, stdout, stderr := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--no-changelog", "--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("ship --no-changelog: %v\n%s%s", err, stdout, stderr)
	}
	body := readFile(t, issuePath)
	assertContains(t, body, "- [x] `CHANGELOG.md` entry added under `## Unreleased` (N/A: "+naNoChangelog+")\n")
	assertContains(t, body, "- [ ] Local main fast-forwarded\n")
	assertContains(t, stdout.String(), "ticked S2 with N/A: "+naNoChangelog)
}

// A ship --no-changelog that doesn't land ticks nothing.
func TestShipNoChangelogRedTicksNothing(t *testing.T) {
	proj, issuePath, _, _ := shipChangelogFixture(t)
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runShip(ctx, []string{"--no-changelog", "--check", "echo 'validate: FAIL (test)'; exit 1"}); err == nil {
		t.Fatalf("a red check landed:\n%s", stdout)
	}
	assertContains(t, readFile(t, issuePath), "- [ ] `CHANGELOG.md` entry added under `## Unreleased`\n")
}

// check --na ticks the Shipping changelog box with its reason, and ship
// then needs no --no-changelog: the box already says no entry is due.
// Other Shipping boxes still have no N/A form.
func TestCheckNAOnTheShippingChangelogBox(t *testing.T) {
	asWorker(t)
	proj, issuePath, root, tree := shipChangelogFixture(t)
	ctx, stdout, stderr := newTestContext(proj, false)
	before := readFile(t, issuePath)
	naRefused(t, runCheck(ctx, []string{"cli/sample", "S3", "--na", "nothing to fast forward"}), issuePath, before, "shipping steps have no N/A form")
	if err := runCheck(ctx, []string{"cli/sample", "S2", "--na", "test-only change, nothing user-visible"}); err != nil {
		t.Fatalf("check S2 --na: %v\n%s%s", err, stdout, stderr)
	}
	assertContains(t, readFile(t, issuePath), "- [x] `CHANGELOG.md` entry added under `## Unreleased` (N/A: test-only change, nothing user-visible)\n")

	ctx, stdout, stderr = newTestContext(proj, false)
	if err := runShip(ctx, []string{"--check", "echo 'validate: PASS'"}); err != nil {
		t.Fatalf("ship after S2 --na: %v\n%s%s", err, stdout, stderr)
	}
	if got, head := gitLine(t, root, "rev-parse", "main"), gitLine(t, tree, "rev-parse", "HEAD"); got != head {
		t.Fatalf("main at %s, branch at %s", got, head)
	}
}

// A changelog box N/A reason still has to pass the N/A rules.
func TestCheckNAChangelogBoxShortReasonRefused(t *testing.T) {
	asWorker(t)
	proj, issuePath, _, _ := shipChangelogFixture(t)
	ctx, _, _ := newTestContext(proj, false)
	before := readFile(t, issuePath)
	err := runCheck(ctx, []string{"cli/sample", "S2", "--na", "none"})
	var code *exitCodeError
	if !errors.As(err, &code) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if !strings.Contains(err.Error(), "too short") {
		t.Errorf("refusal %q, want the reason's length", err)
	}
	if got := readFile(t, issuePath); got != before {
		t.Errorf("a refused --na changed the issue")
	}
}

// A worker hears about the changelog box while building, not first when
// ship refuses: every path that commits code names the box and the way out
// for work with nothing to log, and each Shipping changelog box says it too,
// still naming the changelog ship checks.
func TestChangelogBoxIsNamedInProgressWithNoChangelog(t *testing.T) {
	wf := engineWorkflow(t)
	for _, typ := range []string{"feature", "tweak", "bugfix"} {
		prompt := wf.ForType(typ).StatusPrompt("in progress")
		for _, want := range []string{"`## Unreleased`", "`issue-cli ship --no-changelog`", "Docs-only or memory-only"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s in progress prompt lacks %q", typ, want)
			}
		}
	}
	boxes := 0
	for _, typ := range []string{"feature", "tweak", "bugfix", "docs"} {
		cfg := wf.ForType(typ)
		for _, tr := range cfg.Transitions {
			for _, a := range tr.Actions {
				if a.Type != "append_section" || a.Title != "Shipping" {
					continue
				}
				box, ok := shipChangelogBox("## Shipping\n" + a.Body)
				if !ok {
					continue
				}
				boxes++
				if !strings.Contains(box.Text, "`issue-cli ship --no-changelog`") {
					t.Errorf("%s: changelog box doesn't name ship --no-changelog: %s", typ, box.Text)
				}
				if m := changelogPathInBox.FindStringSubmatch(box.Text); m == nil || m[1] != "cmd/issue-cli/CHANGELOG.md" {
					t.Errorf("%s: changelog box names %v, want cmd/issue-cli/CHANGELOG.md: %s", typ, m, box.Text)
				}
			}
		}
	}
	if boxes == 0 {
		t.Fatal("no Shipping changelog box found in workflow.yaml")
	}
}
