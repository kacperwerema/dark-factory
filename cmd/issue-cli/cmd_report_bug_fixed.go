package main

import (
	"strings"

	"github.com/kacperwerema/dark-factory/internal/clibug"
	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/gitmain"
	"github.com/kacperwerema/dark-factory/internal/privacy"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// closedFix is the fix a report's build predates: the closed issue the
// report matches, the closing issue whose commits fix it and the ones of
// them the build lacks.
type closedFix struct {
	matched *tracker.Issue
	by      string
	lacked  []clibug.Commit
	branch  string
}

// predatedFix looks through the closed issues a report's title matches for
// one whose fix the report's build lacks, the last of matches first; nil when the build holds the fix of each, or that can't be
// told (a build or fix git doesn't know). Git failures are silent: the
// report files as a new issue.
func (b *boardSender) predatedFix(r clibug.Report, issues, matches []*tracker.Issue) *closedFix {
	ref := clibug.BuildRef(r.Version)
	root := b.engine.Root()
	if ref == "" || root == "" || len(matches) == 0 {
		return nil
	}
	build, err := gitmain.Git(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil || build == "" {
		return nil
	}
	branch := b.mainBranch()
	if strings.HasPrefix(branch, "-") {
		return nil
	}
	for i := len(matches) - 1; i >= 0; i-- {
		by := b.closingIssue(issues, matches[i])
		if by == nil {
			continue
		}
		lacked, err := privacy.LackedFix(root, build, branch, by.Slug)
		if err != nil || len(lacked) == 0 {
			continue
		}
		fix := &closedFix{matched: matches[i], by: by.Slug, branch: branch}
		for _, sha := range lacked {
			subject, _ := gitmain.Git(root, "log", "-1", "--format=%s", sha)
			fix.lacked = append(fix.lacked, clibug.Commit{SHA: gitdir.ShortSHA(sha), Subject: subject})
		}
		return fix
	}
	return nil
}

// closingIssue is the issue whose change closed issue: itself, or the closed
// one its duplicate_of:/fixed_by: links (issue-cli close) end at. nil when a
// link names no issue, an open one, or comes round to itself.
func (b *boardSender) closingIssue(issues []*tracker.Issue, issue *tracker.Issue) *tracker.Issue {
	closed := tracker.ClosedIssueFunc(b.engine)
	seen := map[string]bool{}
	for {
		if seen[issue.Slug] || !closed(issue) {
			return nil
		}
		seen[issue.Slug] = true
		next := ""
		for _, f := range issue.ExtraFields {
			if (f.Key == "duplicate_of" || f.Key == "fixed_by") && strings.TrimSpace(f.Value) != "" {
				next = strings.TrimSpace(f.Value)
			}
		}
		if next == "" {
			return issue
		}
		if issue = tracker.FindIssue(issues, next); issue == nil {
			return nil
		}
	}
}

// commentFixed adds r to the closed issue whose fix its build lacks. It
// leaves the issue's status, version and labels alone: nothing is open.
func (b *boardSender) commentFixed(fix *closedFix, r clibug.Report) (clibug.Result, error) {
	issue := fix.matched
	text := "report: " + r.Text + "\n\n" + r.Context() + "\n" + clibug.FixedBlock(r.Version, fix.branch, fix.by, fix.lacked)
	if err := tracker.AddComment(issue.FilePath, 0, strings.TrimSpace(text), "issue-cli"); err != nil {
		return clibug.Result{}, err
	}
	return clibug.Result{Kind: "commented", Project: b.engine.Slug, Slug: issue.Slug, File: issue.FilePath,
		Reports: reportCount(issue.FilePath), Matched: "fixed", FixedBy: fix.by, Fix: fix.lacked, Build: r.Version, Branch: fix.branch}, nil
}

// reportCount is how many reports the issue holds: its body's and its
// report: comments.
func reportCount(file string) int {
	comments, _ := tracker.LoadComments(file)
	n := 1
	for _, c := range comments {
		if strings.HasPrefix(c.Text, "report:") {
			n++
		}
	}
	return n
}
