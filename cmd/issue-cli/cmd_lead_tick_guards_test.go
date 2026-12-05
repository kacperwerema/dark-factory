package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func guardTickLines(out string) []string {
	var got []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "after install: the installed issue-cli holds") {
			got = append(got, line)
		}
	}
	return got
}

// A commit in the installed build that changed a guard (commit-msg,
// pre-push, leak-check) leaves the lead its after-install task on its
// own: the tick names the commit, the guards, each guard's live check and
// the tests: comment to post on the issue its Refs: names, once; a commit
// touching no guard file and one the build doesn't hold say nothing.
func TestLeadTickLeavesTheLeadAnAfterInstallTaskForAGuardChange(t *testing.T) {
	behind, fixes := 0, []string(nil)
	proj := installLagProject(t, &behind, &fixes)
	stubStart(t)
	root := filepath.Dir(proj.IssueDir)
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("cmd/issue-cli/other.go", "package main\n")
	queueGit(t, root, "add", "-A")
	queueGit(t, root, "commit", "-q", "-m", "feat(cli): not a guard")
	write("cmd/issue-cli/cmd_commit_msg.go", "package main\n")
	write("internal/privacy/leaks.go", "package privacy\n")
	queueGit(t, root, "add", "-A")
	queueGit(t, root, "commit", "-q", "-m", "feat(guard): the hook refuses more\n\nRefs: workflow/the-guard-issue")
	installed := strings.TrimSpace(queueGit(t, root, "rev-parse", "HEAD"))
	write("internal/privacy/hook.go", "package privacy\n")
	queueGit(t, root, "add", "-A")
	queueGit(t, root, "commit", "-q", "-m", "fix(guard): not installed yet")
	tracker.BuildVersion = installed

	now := time.Now()
	out, err := leadCmd(t, proj, now, "tick")
	if err != nil {
		t.Fatalf("tick: %v\n%s", err, out)
	}
	got := guardTickLines(out)
	if len(got) != 1 {
		t.Fatalf("want one after-install line for the installed guard commit:\n%s", out)
	}
	line := got[0]
	for _, want := range []string{installed[:8], "(feat(guard): the hook refuses more)", "the commit-msg, leak-check guard",
		"commit-msg: in a scratch clone", "leak-check: issue-cli workflow commit-msg",
		`issue-cli comment workflow/the-guard-issue --text "tests: after install of ` + installed + `: commit-msg, leak-check pass|fail: …"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("line lacks %q:\n%s", want, line)
		}
	}
	if strings.Contains(out, "not installed yet") || strings.Contains(out, "not a guard") {
		t.Fatalf("a commit the build lacks or one touching no guard was named:\n%s", out)
	}

	out, _ = leadCmd(t, proj, now.Add(time.Minute), "tick")
	if got := guardTickLines(out); len(got) != 0 {
		t.Fatalf("second tick repeated the task:\n%s", out)
	}
}

// A guard fix lands on main, a release branch carries its cherry-picked
// copy (git cherry-pick -x: a "(cherry picked from commit …)" line, and
// often another patch-id once the context moved), and the lead checks it
// after installing the release candidate. Installing main afterwards must
// not ask for that check again: a tests: after install of <version>:
// comment on the fix's issue, whose version holds the same fix under
// either SHA, settles it. A build holding only the copy, with no such
// comment, still asks, once (2026-11-23: three commit-msg fixes re-flagged).
func TestLeadTickAfterInstallSettledUnderACherryPickedCopy(t *testing.T) {
	behind, fixes := 0, []string(nil)
	proj := installLagProject(t, &behind, &fixes)
	stubStart(t)
	root := filepath.Dir(proj.IssueDir)
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("cmd/issue-cli/cmd_commit_msg.go", "package main\n\n// one\n")
	queueGit(t, root, "add", "-A")
	queueGit(t, root, "commit", "-q", "-m", "chore: the hook file")
	base := queueGit(t, root, "rev-parse", "HEAD")
	// main moves the context on, so the copy's patch-id differs.
	write("cmd/issue-cli/cmd_commit_msg.go", "package main\n\n// one\n// main only\n")
	queueGit(t, root, "commit", "-q", "-am", "chore: main moves on")
	write("cmd/issue-cli/cmd_commit_msg.go", "package main\n\n// one\n// main only\n// the fix\n")
	queueGit(t, root, "commit", "-q", "-am", "fix(guard): the hook refuses more\n\nRefs: guard-fix")
	fix := queueGit(t, root, "rev-parse", "HEAD")
	queueGit(t, root, "checkout", "-q", "-b", "release/v9", base)
	write("cmd/issue-cli/cmd_commit_msg.go", "package main\n\n// one\n// the fix\n")
	queueGit(t, root, "commit", "-q", "-am", "fix(guard): the hook refuses more\n\nRefs: guard-fix\n(cherry picked from commit "+fix+")")
	queueGit(t, root, "tag", "v9.0.0-rc.2")
	copySHA := queueGit(t, root, "rev-parse", "HEAD")
	queueGit(t, root, "checkout", "-q", "main")
	writeIssue(t, proj, "guard-fix", "done")
	issuePath := filepath.Join(proj.IssueDir, "guard-fix.md")
	now := time.Now()
	fixLines := func(out string) []string {
		var got []string
		for _, l := range guardTickLines(out) {
			if strings.Contains(l, "the hook refuses more") {
				got = append(got, l)
			}
		}
		return got
	}

	// The release candidate holds only the copy, and nobody has checked
	// it yet: the line is said, once.
	tracker.BuildVersion = "v9.0.0-rc.2"
	out, err := leadCmd(t, proj, now, "tick")
	if err != nil {
		t.Fatalf("tick: %v\n%s", err, out)
	}
	if got := fixLines(out); len(got) != 1 || !strings.Contains(got[0], copySHA[:8]) || !strings.Contains(got[0], "issue-cli comment guard-fix") {
		t.Fatalf("want one after-install line for the copy %s:\n%s", copySHA[:8], out)
	}
	out, _ = leadCmd(t, proj, now.Add(time.Minute), "tick")
	if got := fixLines(out); len(got) != 0 {
		t.Fatalf("second tick repeated the task:\n%s", out)
	}

	// The lead runs the check on the candidate and posts it.
	if err := tracker.AddComment(issuePath, 0, "tests: after install of v9.0.0-rc.2: commit-msg pass: refused and allowed as it should", "cli"); err != nil {
		t.Fatal(err)
	}
	// Main is installed, with the original: no line, and none from a
	// fresh tick state either (a new lead, the state file gone).
	tracker.BuildVersion = queueGit(t, root, "describe", "--always", "main")
	for i, at := range []time.Time{now.Add(2 * time.Minute), now.Add(3 * time.Minute)} {
		if i == 1 {
			os.Remove(leadTickPath(proj))
		}
		out, _ = leadCmd(t, proj, at, "tick")
		if got := fixLines(out); len(got) != 0 {
			t.Fatalf("tick %d after installing main asked again for %s, checked under its copy:\n%s", i, fix[:8], out)
		}
	}
}
