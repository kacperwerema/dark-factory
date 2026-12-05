package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/gitmain"
	"github.com/kacperwerema/dark-factory/internal/privacy"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The guards' live check after the install: the commit-msg hook, the
// pre-push guard and the leak scan they run are the installed issue-cli,
// so a change to one is live only once the lead installs main, and no
// worker can run it before landing. The queue sweep of 2026-11-21 (C6)
// found such checks left as prose nobody ran. Once the installed build
// holds a commit that changed a guard, the tick says it, once per commit,
// with the check to run and the tests: comment to post: the lead's
// after-install task, there without anyone writing it down.
//
// A fix is one fix under each SHA it has: a release branch carries a
// cherry-picked copy of main's commit (git cherry-pick -x writes the
// "(cherry picked from commit <sha>)" line; the copy's patch-id often
// differs, main's context having moved). The line's key is the SHA the
// copy was picked from, and a tests: after install of <version> comment on
// the commit's issue settles it when that version holds the fix under any
// of its SHAs or its patch: on 2026-11-23 installing main named again three
// commit-msg fixes the lead had just checked on the release candidate.

// guardWindow is how far back the tick looks for guard commits in the
// installed build: a commit older than that was installed and said long
// ago, or before this line existed.
const guardWindow = 14 * 24 * time.Hour

// guardMax is how many guard commits one tick names.
const guardMax = 5

// afterInstallGuard is one guard: the files whose change it carries, and
// its live check.
type afterInstallGuard struct {
	Name  string
	Paths []string
	Check string
}

// afterInstallGuards are the guards the installed issue-cli runs.
var afterInstallGuards = []afterInstallGuard{
	{"commit-msg", []string{"cmd/issue-cli/cmd_commit_msg.go"},
		"in a scratch clone with the hook (issue-cli workflow commit-msg --install), git commit --allow-empty -F <a message the change refuses> must refuse it, and one it allows must pass"},
	{"pre-push", []string{"cmd/issue-cli/cmd_privacy.go", "internal/privacy/hook.go", "internal/privacy/secrets.go"},
		"issue-cli privacy check shows the pre-push guard green; a push of a commit the change refuses to a scratch remote (git init --bare) must be refused"},
	{"leak-check", []string{"internal/privacy/leaks.go", "internal/privacy/staged.go"},
		"issue-cli workflow commit-msg <a message file holding a line make leak-check refuses> must warn about it"},
}

// guardCommit is one commit in the installed build that changed a guard.
type guardCommit struct {
	SHA     string
	Subject string
	// Refs is the issue slug its Refs: trailer names; "" without one.
	Refs string
	// Origin is the SHA its "(cherry picked from commit …)" line names; ""
	// for a commit that is no copy.
	Origin string
	Guards []string
}

// cherryPickedFrom is git cherry-pick -x's line.
var cherryPickedFrom = regexp.MustCompile(`\(cherry picked from commit ([0-9a-f]{7,40})\)`)

// key is the fix's identity: the commit it was picked from, else its own.
func (c guardCommit) key() string {
	if c.Origin != "" {
		return c.Origin
	}
	return c.SHA
}

// tickGitLimit bounds a git log the lead tick runs over the history: a
// hung git (a lock, a stuck filesystem) costs the tick this long, and the
// line it feeds is left out.
const tickGitLimit = 30 * time.Second

// tickGitOutput is git args' stdout, killed after tickGitLimit.
func tickGitOutput(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tickGitLimit)
	defer cancel()
	return exec.CommandContext(ctx, "git", args...).Output()
}

// guardCommits lists the commits in version (the installed build) since
// since that touch a guard's files, newest first. A var so tests don't
// need the history.
var guardCommits = func(root, version string, since time.Time) []guardCommit {
	rev := strings.TrimSuffix(strings.TrimSpace(version), "-dirty")
	if rev == "" {
		return nil
	}
	var out []guardCommit
	at := map[string]int{}
	for _, g := range afterInstallGuards {
		args := append([]string{"-C", root, "log", "--no-merges", "--since=" + since.Format(time.RFC3339),
			"--format=%H%x1f%s%x1f%(trailers:key=Refs,valueonly,separator=%x2c)%x1f%b%x1e", rev + "^{commit}", "--"}, g.Paths...)
		raw, err := tickGitOutput(args...)
		if err != nil {
			return nil
		}
		for _, rec := range strings.Split(string(raw), "\x1e") {
			f := strings.Split(strings.TrimSpace(rec), "\x1f")
			if len(f) < 2 || f[0] == "" {
				continue
			}
			if i, ok := at[f[0]]; ok {
				out[i].Guards = append(out[i].Guards, g.Name)
				continue
			}
			c := guardCommit{SHA: f[0], Subject: f[1], Guards: []string{g.Name}}
			if len(f) > 2 {
				c.Refs = strings.TrimSpace(strings.Split(f[2], ",")[0])
			}
			if len(f) > 3 {
				if m := cherryPickedFrom.FindAllStringSubmatch(f[3], -1); len(m) > 0 {
					c.Origin = m[len(m)-1][1]
				}
			}
			at[c.SHA] = len(out)
			out = append(out, c)
		}
	}
	return out
}

// leadTickGuards says each guard commit the installed build holds, once,
// unless a tests: after install comment on its issue already settles it.
func leadTickGuards(ctx *Context, t *leadTicker, issues []*tracker.Issue) {
	for _, line := range guardLines(ctx.Project, issues, t.now) {
		_, now := t.seen[line.key]
		_, before := t.prev.Said[line.key]
		if !now && !before && line.settled() {
			// Checked already: kept as said, so the comments are read once.
			t.seen[line.key] = t.now
			continue
		}
		t.say(line.key, line.text)
	}
}

type guardLine struct {
	key, text string
	// settled reports whether the commit's issue has a tests: after
	// install comment on a version holding it; only asked for a line not
	// said yet.
	settled func() bool
}

// guardLines are the tick's lines, nil off the engine's repository.
func guardLines(proj *tracker.Project, issues []*tracker.Issue, now time.Time) []guardLine {
	root := gitmain.Root(projectRoot(proj))
	if root == "" {
		return nil
	}
	if fi, err := os.Stat(filepath.Join(root, "cmd", "issue-cli")); err != nil || !fi.IsDir() {
		return nil
	}
	commits := guardCommits(root, tracker.BuildVersion, now.Add(-guardWindow))
	if len(commits) > guardMax {
		commits = commits[:guardMax]
	}
	checks := map[string]string{}
	for _, g := range afterInstallGuards {
		checks[g.Name] = g.Check
	}
	var out []guardLine
	for _, c := range commits {
		short := c.SHA
		if len(short) > 8 {
			short = short[:8]
		}
		var how []string
		for _, g := range c.Guards {
			how = append(how, g+": "+checks[g])
		}
		post := "post tests: after install of " + tracker.BuildVersion + ": <guard> pass|fail: … on its issue"
		if c.Refs != "" {
			post = fmt.Sprintf("issue-cli comment %s --text \"tests: after install of %s: %s pass|fail: …\"", c.Refs, tracker.BuildVersion, strings.Join(c.Guards, ", "))
		}
		out = append(out, guardLine{
			key:     "guard-after-install:" + c.key(),
			settled: func() bool { return guardChecked(root, c, refsComments(issues, c.Refs)) },
			text: fmt.Sprintf("after install: the installed issue-cli holds %s (%s), a change to the %s guard, live only now: run its check: %s; then %s (a failure is a bugfix issue)",
				short, c.Subject, strings.Join(c.Guards, ", "), strings.Join(how, "; "), post),
		})
	}
	return out
}

// afterInstallComment is a tests: comment of an after-install check: its
// first word after "of" is the installed version (a tag, a describe or a
// SHA), "(holds …)" and the results after it.
var afterInstallComment = regexp.MustCompile(`(?i)^\s*tests:\s*after install of\s+(\S+)`)

// refsComments are the comments of the issue slug names; nil without one.
func refsComments(issues []*tracker.Issue, slug string) []tracker.Comment {
	if slug == "" {
		return nil
	}
	for _, is := range issues {
		if is.Slug == slug {
			return is.Comments()
		}
	}
	return nil
}

// guardChecked reports whether a comment says an after-install check ran
// on a version that holds c: the commit, the one it was picked from, a copy
// picked from either, or a commit with its patch.
func guardChecked(root string, c guardCommit, comments []tracker.Comment) bool {
	seen := map[string]bool{}
	for _, cm := range comments {
		m := afterInstallComment.FindStringSubmatch(cm.Text)
		if m == nil {
			continue
		}
		rev := strings.TrimSuffix(strings.TrimRight(m[1], ":,;."), "-dirty")
		if rev == "" || seen[rev] {
			continue
		}
		seen[rev] = true
		if versionHolds(root, rev, c) {
			return true
		}
	}
	return false
}

// versionHolds reports whether rev holds c under any of its identities
// (privacy.Lacked): the commit, or the one it was picked from.
func versionHolds(root, rev string, c guardCommit) bool {
	commit := func(rev string) string {
		sha, err := gitmain.Git(root, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
		if err != nil {
			return ""
		}
		return sha
	}
	at := commit(rev)
	if at == "" {
		return false
	}
	for _, id := range []string{c.SHA, c.Origin} {
		if id == "" {
			continue
		}
		sha := commit(id)
		if sha == "" {
			continue
		}
		if lacked, err := privacy.Lacked(root, at, sha, []string{sha}); err == nil && len(lacked) == 0 {
			return true
		}
	}
	return false
}
