package privacy

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/milestone"
)

// Pick: cherry-picking done issues' commits from main onto a release
// branch, keeping the branch's changelog to its own ## Unreleased lines.

// PickOptions are Pick's settings; the zero value is main and CHANGELOG.md.
type PickOptions struct {
	Main      string // the branch done issues landed on (default main)
	Changelog string // the changelog, relative to the root (default CHANGELOG.md)
	// Out, when set, gets each slug's commits (sha and subject) before
	// anything is picked.
	Out io.Writer
}

// PickResult is the commits Pick applied and what it checked after.
type PickResult struct {
	Picked  []string // short shas, in order
	Already []string // items whose commits the branch already has
	// Skipped is publish's changelog moves (short shas) left out: on main
	// they put released lines under a released heading, which the release
	// branch already has (isChangelogMove).
	Skipped []string
	// Changelog is set when a pick's changelog was rewritten to the
	// branch's changelog plus the picked commit's own new lines, where
	// git's merge of it (a conflict, or a union merge) had more.
	Changelog bool
	// Built is set when go build and go vet ran in the release worktree (it
	// has a go.mod); BuildFailed is their output when they failed.
	Built       bool
	BuildFailed string
	// NoChangelog is set when commits were picked, none of them added a
	// changelog line, and the branch still has nothing under ## Unreleased
	// (opts.Changelog only): a patch cut on it would refuse
	// (PatchChangelogMissing) unless the owner writes its heading by hand.
	NoChangelog bool
	// CheckScripts is the guided check scripts (checks.Dir) a picked
	// commit added that main's tip lacks: a mixed commit's script whose
	// drop is check-only, so never picked. Each is removed in the pick's
	// own commit, whose message names it (dropStrayChecks).
	CheckScripts []string
}

// BuildHint is what to do when the branch no longer builds after a pick.
func (r PickResult) BuildHint() string {
	return "a picked commit needs one that is not on the release branch: find it on main (git log main -- <file named above>) and pick it too (issue-cli release pick <sha>), or drop the pick (git reset --hard on the release branch)"
}

// Pick cherry-picks onto the release branch, in its worktree, each item's
// commits the branch lacks: for an issue slug its commits (UnpickedIssues:
// the commits on main whose Refs: trailer names it, else work/<slug>'s),
// else the item as a commit. Commits apply one by one; a conflict
// puts the branch back where it was and names the commit and files, except
// one only in the changelog. A commit that touches the changelog leaves
// the branch's changelog as it was plus the commit's new lines at the top
// of ## Unreleased (conflict or not: the changelog may merge with
// merge=union), and after each pick checkPickedChangelog must pass or the
// branch goes back where it was. With a go.mod in the worktree, go build and go
// vet run after the pick (PickResult.BuildFailed).
func Pick(root, cut string, items []string, opts PickOptions) (PickResult, error) {
	var res PickResult
	p := &picker{
		root:       root,
		cut:        cut,
		branch:     milestone.ReleaseBranch(cut),
		wt:         filepath.Join(root, ".worktrees", milestone.ReleaseWorktreeName(cut)),
		mainBranch: valueOr(opts.Main, "main"),
		changelog:  valueOr(opts.Changelog, "CHANGELOG.md"),
		res:        &res,
	}
	if b, err := git(p.wt, "rev-parse", "--abbrev-ref", "HEAD"); err != nil || b != p.branch {
		return res, fmt.Errorf("no release worktree on %s at %s: cut the release first (issue-cli release cut %s)", p.branch, p.wt, cut)
	}
	if st, _ := git(p.wt, "status", "--porcelain", "--untracked-files=no"); st != "" {
		return res, fmt.Errorf("%s has uncommitted changes: commit or discard them first", p.wt)
	}
	shas, err := p.commitsToPick(items, opts.Out)
	if err != nil || len(shas) == 0 {
		return res, err
	}
	if p.start, err = git(p.wt, "rev-parse", "HEAD"); err != nil {
		return res, err
	}
	for _, sha := range shas {
		if err := p.pick(sha); err != nil {
			return PickResult{Already: res.Already}, err
		}
	}
	if len(res.Picked) > 0 && unreleasedEmpty(root, p.branch, opts.Changelog) {
		res.NoChangelog = true
	}
	res.Built, res.BuildFailed = CheckBuild(root, cut)
	return res, nil
}

// picker is one Pick run: where it picks, from where, and what it did.
type picker struct {
	root, cut, branch, wt, mainBranch, changelog string
	start                                        string // the branch's HEAD before the first pick
	res                                          *PickResult
}

// commitsToPick is the commits of items the branch lacks, in order: an
// issue slug's commits (printed to out when set), else the item as a
// commit. An item the branch already has goes in res.Already.
func (p *picker) commitsToPick(items []string, out io.Writer) ([]string, error) {
	issues, err := UnpickedIssues(p.root, p.branch, p.mainBranch, items)
	if err != nil {
		return nil, err
	}
	var shas []string
	for _, item := range items {
		if mine, ok := issues[item]; ok {
			if len(mine) == 0 {
				p.res.Already = append(p.res.Already, item)
				continue
			}
			if out != nil {
				fmt.Fprintf(out, "%s: %d %s to pick\n", item, len(mine), map[bool]string{true: "commit", false: "commits"}[len(mine) == 1])
				for _, s := range mine {
					subj, _ := git(p.root, "log", "-1", "--format=%s", s)
					fmt.Fprintf(out, "  %s %s\n", gitdir.ShortSHA(s), subj)
				}
			}
			if err := refuseForeign(p.root, p.mainBranch, item, mine); err != nil {
				return nil, err
			}
			shas = append(shas, mine...)
			continue
		}
		sha, err := git(p.root, "rev-parse", "-q", "--verify", item+"^{commit}")
		if err != nil {
			return nil, fmt.Errorf("%s is not a commit, has no work/%s branch, and no commit on %s has the trailer Refs: %s", item, item, p.mainBranch, item)
		}
		if _, err := git(p.root, "merge-base", "--is-ancestor", sha, p.branch); err == nil {
			p.res.Already = append(p.res.Already, item)
			continue
		}
		shas = append(shas, sha)
	}
	return shas, nil
}

// done records sha's pick (empty: its lines were all on the branch
// already, so nothing was committed) and checks the changelog; a red
// check puts the branch back at start.
func (p *picker) done(sha string, empty bool) error {
	if !empty {
		left, emptied, err := dropStrayChecks(p.wt, p.mainBranch)
		if err != nil {
			git(p.wt, "reset", "-q", "--hard", p.start)
			return fmt.Errorf("after picking %s, leaving out its guided check scripts failed: %v: nothing picked, %s is as it was", gitdir.ShortSHA(sha), err, p.branch)
		}
		p.res.CheckScripts = append(p.res.CheckScripts, left...)
		if emptied {
			// A commit of check scripts only, picked by sha: nothing
			// of it ships.
			return nil
		}
	}
	if empty {
		p.res.Already = append(p.res.Already, gitdir.ShortSHA(sha))
	} else {
		p.res.Picked = append(p.res.Picked, gitdir.ShortSHA(sha))
	}
	if err := checkPickedChangelog(p.root, p.wt, p.changelog, p.cut, p.start); err != nil {
		git(p.wt, "reset", "-q", "--hard", p.start)
		return fmt.Errorf("after picking %s, %v: nothing picked, %s is as it was", gitdir.ShortSHA(sha), err, p.branch)
	}
	return nil
}

// pick cherry-picks sha onto the branch, skipping publish's changelog
// moves. The changelog may merge with merge=union (.gitattributes), so
// git's own result for it is never trusted: a pick that touches it gets
// the branch's changelog plus the commit's new lines in the top
// ## Unreleased (pickedChangelog), conflict or not.
func (p *picker) pick(sha string) error {
	if isChangelogMove(p.root, sha, p.changelog) {
		p.res.Skipped = append(p.res.Skipped, gitdir.ShortSHA(sha))
		return nil
	}
	ours, oursErr := git(p.wt, "show", "HEAD:"+p.changelog)
	want, rewrite := "", false
	if oursErr == nil && touches(p.root, sha, p.changelog) {
		want, rewrite = pickedChangelog(ours+"\n", addedEntries(p.root, sha, p.changelog))
	}
	if _, err := git(p.wt, "-c", "commit.gpgsign=false", "cherry-pick", "-x", sha); err != nil {
		return p.stopped(sha, err, want, rewrite)
	}
	empty := false
	if rewrite {
		now, _ := git(p.wt, "show", "HEAD:"+p.changelog)
		if now+"\n" != want {
			var serr error
			if empty, serr = settleChangelog(p.wt, p.changelog, want, false); serr != nil {
				git(p.wt, "reset", "-q", "--hard", p.start)
				return fmt.Errorf("after picking %s, writing %s failed: %v: nothing picked, %s is as it was", gitdir.ShortSHA(sha), p.changelog, serr, p.branch)
			}
			p.res.Changelog = true
		}
	}
	return p.done(sha, empty)
}

// stopped settles a cherry-pick of sha that stopped with err: a pick that
// is now empty is skipped, a conflict only in the changelog is rewritten
// to want; anything else puts the branch back at start and names the
// commit and files.
func (p *picker) stopped(sha string, err error, want string, rewrite bool) error {
	out, _ := git(p.wt, "diff", "--name-only", "--diff-filter=U")
	conflicted := lines(out)
	if len(conflicted) == 0 && fileExistsAt(gitPath(p.wt, "CHERRY_PICK_HEAD")) {
		// Git stops on a pick that is now empty: all it does is
		// on the branch already.
		if _, derr := git(p.wt, "diff", "--cached", "--quiet", "HEAD"); derr == nil {
			if _, serr := git(p.wt, "cherry-pick", "--skip"); serr == nil {
				return p.done(sha, true)
			}
		}
	}
	if len(conflicted) == 1 && conflicted[0] == p.changelog && rewrite {
		if empty, rerr := settleChangelog(p.wt, p.changelog, want, true); rerr == nil {
			p.res.Changelog = true
			return p.done(sha, empty)
		}
	}
	git(p.wt, "cherry-pick", "--abort")
	git(p.wt, "reset", "-q", "--hard", p.start)
	subj, _ := git(p.root, "log", "-1", "--format=%s", sha)
	why := "in " + strings.Join(conflicted, ", ")
	if len(conflicted) == 0 {
		why = "(" + err.Error() + ")"
	}
	return fmt.Errorf("%s %q conflicts with %s %s: nothing picked, %s is as it was. Pick the commits it builds on first, or apply it by hand in %s", gitdir.ShortSHA(sha), subj, p.branch, why, p.branch, p.wt)
}

// dropStrayChecks removes from the pick at HEAD of wt the guided check
// scripts (checks.Dir) it added or changed that mainBranch's tip lacks,
// amending the pick with a line naming them. A guided check script rides
// a mixed commit (one that also changes code) while its drop, a commit of
// check scripts only, is never picked: without this the script reaches
// the release branch and stays. emptied is set when the pick held nothing
// else: it is undone (HEAD back to its parent).
func dropStrayChecks(wt, mainBranch string) (left []string, emptied bool, err error) {
	out, err := git(wt, "diff-tree", "--no-commit-id", "--name-only", "-r", "--diff-filter=AM", "HEAD", "--", checks.Dir)
	if err != nil {
		return nil, false, err
	}
	for _, f := range lines(out) {
		if _, err := git(wt, "cat-file", "-e", mainBranch+":"+f); err != nil {
			left = append(left, f)
		}
	}
	if len(left) == 0 {
		return nil, false, nil
	}
	if _, err := git(wt, append([]string{"rm", "-q", "--"}, left...)...); err != nil {
		return nil, false, err
	}
	if _, err := git(wt, "diff", "--cached", "--quiet", "HEAD~1"); err == nil {
		_, err := git(wt, "reset", "-q", "--hard", "HEAD~1")
		return left, true, err
	}
	msg, err := git(wt, "log", "-1", "--format=%B", "HEAD")
	if err != nil {
		return nil, false, err
	}
	msg = strings.TrimRight(msg, "\n") + "\n\nLeft out guided check scripts " + mainBranch + " no longer has (release pick): " + strings.Join(left, ", ") + "\n"
	if _, err := git(wt, "-c", "commit.gpgsign=false", "commit", "-q", "--amend", "--no-verify", "-m", msg); err != nil {
		return nil, false, err
	}
	return left, false, nil
}

// StrayChecks is the guided check scripts (checks.Dir) branch has that
// mainBranch's tip lacks: they came with a mixed commit before release
// pick left them out, and fail the candidate's checks. Sorted.
func StrayChecks(root, branch, mainBranch string) ([]string, error) {
	on, err := git(root, "ls-tree", "-r", "--name-only", branch, "--", checks.Dir)
	if err != nil {
		return nil, err
	}
	have, err := git(root, "ls-tree", "-r", "--name-only", mainBranch, "--", checks.Dir)
	if err != nil {
		return nil, err
	}
	onMain := map[string]bool{}
	for _, f := range lines(have) {
		onMain[f] = true
	}
	var res []string
	for _, f := range lines(on) {
		if !onMain[f] {
			res = append(res, f)
		}
	}
	return res, nil
}
