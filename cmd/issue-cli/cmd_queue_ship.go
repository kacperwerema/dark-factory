package main

import (
	"fmt"
	"io"
	"strconv"
	"sync"

	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/gitmain"
	"github.com/kacperwerema/dark-factory/internal/queue"
	"github.com/kacperwerema/dark-factory/internal/recent"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// workRefs is one read of a repository's main branch and work branches,
// which answers every queue item: a read per item was three git calls for
// each done item with no SHA, 90 of queue's 98 child processes on the live
// board. Each part is read when first asked for.
type workRefs struct {
	root     func() string          // the main checkout
	branch   func() (string, error) // its main branch (gitmain.Branch)
	tips     func() map[string]string
	contains func(sha string) bool // whether the main branch holds sha
}

func readWorkRefs(root, configured string) *workRefs {
	r := &workRefs{root: sync.OnceValue(func() string { return gitmain.Root(root) })}
	r.branch = sync.OnceValues(func() (string, error) { return gitmain.Branch(r.root(), configured) })
	r.tips = sync.OnceValue(func() map[string]string { return gitmain.Heads(r.root(), "work/") })
	contains := sync.OnceValue(func() func(string) bool {
		branch, err := r.branch()
		if err != nil {
			return func(string) bool { return false }
		}
		return gitmain.ContainsAll(r.root(), branch)
	})
	r.contains = func(sha string) bool { return contains()(sha) }
	return r
}

var keptWorkRefs recent.Readings[[2]string, *workRefs]

// queueWorkRefs is proj's workRefs: while readings are kept
// (agentrun.KeepReadings) one read serves the whole command.
func queueWorkRefs(proj *tracker.Project) *workRefs {
	root, configured := projectRoot(proj), queueCIBranch(proj)
	return keptWorkRefs.Get([2]string{root, configured}, func() *workRefs { return readWorkRefs(root, configured) })
}

// queueShipSHA is the commit an issue shipped as: the tip of work/<slug>
// when the project's main branch (ci.branch, else the main checkout's
// branch: gitmain.Branch) contains it. A tip not on it ships nothing yet:
// no SHA and the note queue.NotOnMain, never main's head, which has
// nothing to do with the issue. With no work branch at all (work done on
// main) it is main's head; "" when the main branch isn't known.
func queueShipSHA(root, slug, configured, base string) (sha, note string) {
	refs := readWorkRefs(root, configured)
	tip, where := queueBranchSHA(refs, slug, base)
	switch where {
	case branchOnMain:
		return tip, ""
	case branchNotOnMain:
		return "", queue.NotOnMain
	case branchNone:
		if branch, err := refs.branch(); err == nil {
			head, _ := gitmain.Head(refs.root(), branch)
			return head, ""
		}
	}
	return "", ""
}

// Where work/<slug>'s tip stands against the project's main branch.
const (
	branchUnknown   = iota // no repo, or the main branch isn't known
	branchNone             // no work/<slug> branch
	branchOnMain           // main contains the tip
	branchNotOnMain        // the tip is ahead of main
	branchEmpty            // the tip is the dispatch base: nothing of its own
)

// queueBranchSHA is work/<slug>'s tip and where it stands (gitmain.WorkAt
// against base, the issue's dispatch base): the commit the issue shipped
// as once the main branch contains it. A branch still at its base shipped
// nothing, wherever main is.
func queueBranchSHA(refs *workRefs, slug, base string) (string, int) {
	if _, err := refs.branch(); err != nil {
		return "", branchUnknown
	}
	tip := refs.tips()[slug]
	if tip == "" {
		return "", branchNone
	}
	switch gitmain.WorkAt(tip, base, refs.contains) {
	case gitmain.WorkEmpty:
		return tip, branchEmpty
	case gitmain.WorkOnMain:
		return tip, branchOnMain
	}
	return tip, branchNotOnMain
}

// queueCIBranch is the workflow's ci.branch, "" when unset.
func queueCIBranch(proj *tracker.Project) string {
	if wf := proj.LoadWorkflow(); wf != nil && wf.CI != nil {
		return wf.CI.Branch
	}
	return ""
}

// queueFillSHAs gives each done item with no SHA (marked not on main, or
// done by reconcile) its work branch's tip once the main branch contains
// it, and drops the not-on-main note. An item with no work branch keeps
// no SHA: main's head says nothing about it. Returns the numbers filled.
func queueFillSHAs(proj *tracker.Project, issues []*tracker.Issue, q *queue.Queue) []int {
	var ids []int
	var refs *workRefs
	for i := range q.Items {
		it := &q.Items[i]
		if it.State != queue.Done || it.Slug == "" || it.DoneSHA != "" || (it.Note != "" && it.Note != queue.NotOnMain) {
			continue
		}
		if refs == nil {
			refs = queueWorkRefs(proj)
		}
		tip, where := queueBranchSHA(refs, it.Slug, queueBaseOf(issues, it.Slug))
		if where == branchUnknown {
			return ids
		}
		if where != branchOnMain {
			continue
		}
		it.DoneSHA, it.Note = tip, ""
		ids = append(ids, it.ID)
	}
	return ids
}

// queueMarkShipped marks the issue's queue items done with its SHA when it
// reaches its workflow's last status. Quiet when it isn't queued.
func queueMarkShipped(ctx *Context, w io.Writer, wf *tracker.WorkflowConfig, slug, to string) {
	if !wf.IsLastStatus(to) || !queue.Exists(ctx.Project.IssueDir) {
		return
	}
	q, err := queue.Load(ctx.Project.IssueDir)
	if err != nil || !q.HasActive(slug) {
		return
	}
	configured := ""
	if wf.CI != nil {
		configured = wf.CI.Branch
	}
	issues, _ := tracker.LoadIssues(ctx.Project.IssueDir)
	sha, note := queueShipSHA(projectRoot(ctx.Project), slug, configured, queueBaseOf(issues, slug))
	var ids []int
	err = queue.Update(ctx.Project.IssueDir, func(q *queue.Queue) error {
		ids = q.MarkDone(slug, sha, ctx.now())
		for _, id := range ids {
			if note != "" {
				q.Find(strconv.Itoa(id)).Note = note
			}
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(ctx.Stderr, "warning: marking the queue item done: %v\n", err)
		return
	}
	for _, id := range ids {
		if note != "" {
			fmt.Fprintf(w, "✓ Queue item %d marked done (%s): work/%s isn't on the main branch, so it has no SHA\n", id, note, slug)
			continue
		}
		fmt.Fprintf(w, "✓ Queue item %d marked done at %s\n", id, valueOr(gitdir.ShortSHA(sha), "(no sha)"))
	}
}
