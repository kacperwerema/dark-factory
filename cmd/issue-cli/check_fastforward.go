package main

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// checkTickGuard is what a tick by id, section or text passes before it
// lands: the owner's boxes stay the owner's (ownerTickGuard), and the
// fast-forward box waits for main to contain the branch
// (fastForwardTickGuard).
func checkTickGuard(ctx *Context, issue *tracker.Issue) func(before, after string) error {
	owner := ownerTickGuard(ctx, issue)
	ff := fastForwardTickGuard(ctx, issue)
	return func(before, after string) error {
		if err := owner(before, after); err != nil {
			return err
		}
		return ff(before, after)
	}
}

// fastForwardTickGuard refuses ticking the Shipping box that says main was
// fast-forwarded while main doesn't contain the issue branch's head: a box
// ticked before `merge --ff-only` worked said something untrue. Contained,
// not equal: main may move on before the tick. The branch and main are the
// ones `issue-cli ship` uses; when either can't be found, the tick goes
// through.
func fastForwardTickGuard(ctx *Context, issue *tracker.Issue) func(before, after string) error {
	return func(before, after string) error {
		if countFastForwardTicks(after) <= countFastForwardTicks(before) {
			return nil
		}
		root := projectRoot(ctx.Project)
		branch := checks.IssueBranch(root, issue).Name
		head := tracker.BranchHead(root, branch)
		main := shipsInto(root, issue)
		mainHead := tracker.BranchHead(root, main)
		if branch == "" || head == "" || mainHead == "" ||
			exec.Command("git", "-C", root, "merge-base", "--is-ancestor", head, mainHead).Run() == nil {
			return nil
		}
		return ownerTickRefusal{&exitCodeError{Code: 1, Msg: fmt.Sprintf(
			"✗ not ticked: the fast-forward box says main was fast-forwarded, but %s is at %s and %s is at %s, which %s doesn't contain. Nothing changed.\n\n"+
				"Land it first, then tick it:\n  %s",
			main, gitdir.ShortSHA(mainHead), branch, gitdir.ShortSHA(head), main,
			tracker.InjectProject(ctx.Project, "issue-cli ship "+shell.Quote(issue.Slug)))}}
	}
}

// shipsInto is the branch the issue ships into: the base its dispatch
// recorded, else the repository's main branch; "" when neither is known.
func shipsInto(root string, issue *tracker.Issue) string {
	if d, ok := dispatchBase(issue); ok && d.BaseBranch != "" {
		return d.BaseBranch
	}
	if name, _, err := tracker.MainHead(root); err == nil {
		return name
	}
	return ""
}

// isFastForwardBox reports whether a checkbox's text is the shipping step
// that says main was fast-forwarded ("Local main fast-forwarded to the
// branch (…merge --ff-only…)").
func isFastForwardBox(label string) bool {
	l := strings.ToLower(label)
	return strings.Contains(l, "main") && strings.Contains(l, "fast-forwarded")
}

// countFastForwardTicks is the number of ticked fast-forward boxes in body.
func countFastForwardTicks(body string) int {
	n := 0
	for _, it := range tracker.ListCheckboxes(body) {
		if it.Checked && isFastForwardBox(it.Label()) {
			n++
		}
	}
	return n
}
