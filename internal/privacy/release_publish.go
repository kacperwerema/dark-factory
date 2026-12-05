package privacy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/milestone"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Publish: the public snapshot commit for a release and the changelog
// move on main.

// PublishInput is what Publish needs.
type PublishInput struct {
	Root      string // the main checkout
	Worktree  string // where publish runs: must be on the release branch
	Cut       string // "v0.54.0"
	Cfg       *tracker.PrivacyConfig
	Changelog string // the changelog's path relative to the root, "" for none
	First     bool   // accept a public tip that isn't a snapshot (the old history)
	DryRun    bool   // run the checks and say what would go public; write and push nothing
	// PrivateNames is the owner's private-names list (PrivateNames()): a
	// tree naming one is refused, as is one with a user home path.
	PrivateNames []string
	Now          time.Time
}

// PublishResult says what Publish did.
type PublishResult struct {
	Snapshot   string // the public commit
	Parent     string // the public tip it went on ("" for the first commit of an empty repo)
	MainMoved  bool   // main's changelog got the version section
	MainBranch string
	Signed     bool // the snapshot was signed with user.signingkey

	// Filled on every run, and all a dry run gives.
	Message  string // the snapshot's message
	IsBase   bool   // Parent is the old history recorded at setup, not a snapshot
	DiffStat string // git diff --stat from Parent to the snapshot's tree
}

// Publish pushes the release branch tip as one snapshot commit to the
// public branch, then tags the release on the dev branch and pushes both to
// origin. See the package comment on release.go.
func Publish(in PublishInput) (PublishResult, error) {
	var res PublishResult
	branch := milestone.ReleaseBranch(in.Cut)
	if err := publishPreflight(in, branch); err != nil {
		return res, err
	}
	remote, pubBranch := in.Cfg.Remote(), in.Cfg.Branch()
	tracking := "refs/remotes/" + remote + "/" + pubBranch
	var err error
	if res.Parent, res.IsBase, err = publicParent(in, remote, pubBranch, tracking); err != nil {
		return res, err
	}
	var renamed bool
	if res.Message, renamed, err = publishChangelogHeading(in); err != nil {
		return res, err
	}
	tree, err := git(in.Worktree, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return res, err
	}
	if in.DryRun {
		res.DiffStat = publishDiffStat(in, res.Parent, tree, renamed)
		return res, nil
	}
	if res.Snapshot, res.Signed, err = commitSnapshot(in, tree, res.Parent, res.Message); err != nil {
		return res, err
	}
	if _, err := git(in.Root, "push", "-q", remote, res.Snapshot+":refs/heads/"+pubBranch); err != nil {
		return res, fmt.Errorf("pushing the snapshot %s to %s: %w", gitdir.ShortSHA(res.Snapshot), remote, err)
	}
	git(in.Root, "update-ref", tracking, res.Snapshot)

	if _, err := git(in.Root, "tag", "-a", in.Cut, "-m", in.Cut, branch); err != nil {
		return res, fmt.Errorf("%s is public; tagging the dev branch failed: %w", in.Cut, err)
	}
	if _, err := git(in.Root, "push", "-q", "origin", "refs/heads/"+branch, "refs/tags/"+in.Cut); err != nil {
		return res, fmt.Errorf("%s is public and tagged; pushing %s and the tag to origin failed: %w", in.Cut, branch, err)
	}

	res.MainBranch, _ = git(in.Root, "rev-parse", "--abbrev-ref", "HEAD")
	if in.Changelog != "" {
		moved, err := moveReleasedLines(in.Root, in.Worktree, in.Changelog, in.Cut)
		if err != nil {
			return res, fmt.Errorf("%s is published; moving its changelog section on %s: %w", in.Cut, res.MainBranch, err)
		}
		res.MainMoved = moved
	}
	return res, nil
}

// publishPreflight is Publish's refusals before anything is fetched: the
// project publishes by snapshots, the worktree is a clean checkout of
// branch, the cut is not tagged yet, the public remote is set, and the
// tree holds no work files, private names, upstream name or secrets.
func publishPreflight(in PublishInput, branch string) error {
	if !in.Cfg.Snapshots() {
		return fmt.Errorf("privacy.code is not snapshots: this project publishes by pushing main (docs/roadmap.md, Cutting a release)")
	}
	want := filepath.Join(in.Root, ".worktrees", milestone.ReleaseWorktreeName(in.Cut))
	if b, _ := git(in.Worktree, "rev-parse", "--abbrev-ref", "HEAD"); b != branch {
		return fmt.Errorf("publish runs on %s, in its worktree: cd %s (HEAD here is %s)", branch, want, valueOr(b, "no branch"))
	}
	if st, _ := git(in.Worktree, "status", "--porcelain", "--untracked-files=no"); st != "" {
		return fmt.Errorf("%s has uncommitted changes: commit or discard them first", in.Worktree)
	}
	if _, err := git(in.Root, "rev-parse", "-q", "--verify", "refs/tags/"+in.Cut); err == nil {
		return fmt.Errorf("%s is already tagged in the dev repo: it was published (or tag it by hand only if you know why)", in.Cut)
	}
	remote := in.Cfg.Remote()
	if url, _ := git(in.Root, "remote", "get-url", remote); url == "" {
		return fmt.Errorf("no %s remote: issue-cli release setup --dev <url> first", remote)
	}
	paths := in.Cfg.Paths()
	if out, _ := git(in.Worktree, append([]string{"ls-tree", "-r", "--name-only", "HEAD", "--"}, paths...)...); out != "" {
		return fmt.Errorf("work files are in %s's tree (%s): they would go public. Untrack them on main (git rm -r --cached), pick that commit, cut a new rc", branch, firstFew(lines(out), 3))
	}
	leaks, err := ScanLeaks(in.Worktree, "HEAD", in.PrivateNames)
	if err != nil {
		return err
	}
	// The upstream author's name, outside LICENSE.md (D-4): refused even
	// with no private-names list on this machine.
	upstream, err := ScanUpstreamName(in.Worktree, "HEAD")
	if err != nil {
		return err
	}
	leaks = append(leaks, upstream...)
	if len(leaks) > 0 {
		return leakError(branch, leaks)
	}
	// Keys and env files: the pre-push guard's secret scan over the tree
	// that goes public, so the dry run says what the push would refuse.
	secrets, err := ScanSecrets(in.Worktree, "HEAD")
	if err != nil {
		return err
	}
	if len(secrets) > 0 {
		return fmt.Errorf("%s Then pick the fix from main and cut a new rc", SecretRefusal(branch+"'s tree", secrets))
	}
	return nil
}

// publicParent fetches the public branch into tracking and returns its tip,
// the snapshot's parent ("" for an empty repo). A tip that is not a
// snapshot is refused unless it is the old history recorded at setup or
// in.First is set; isBase says the parent is that old history.
func publicParent(in PublishInput, remote, pubBranch, tracking string) (parent string, isBase bool, err error) {
	if _, err := git(in.Root, "fetch", "-q", "--no-tags", remote, "+refs/heads/"+pubBranch+":"+tracking); err != nil && !strings.Contains(err.Error(), "couldn't find remote ref") {
		return "", false, fmt.Errorf("fetching %s/%s: %w", remote, pubBranch, err)
	}
	parent, _ = git(in.Root, "rev-parse", "-q", "--verify", tracking)
	if parent == "" || IsSnapshot(in.Root, parent) {
		return parent, false, nil
	}
	base, _ := git(in.Root, "config", publicBaseKey)
	if !in.First && parent != base {
		subj, _ := git(in.Root, "log", "-1", "--format=%s", parent)
		return parent, false, fmt.Errorf("%s/%s's tip %s (%q) is not a release snapshot: dev history reached the public repo. Clean it (docs/workflow.md, Private work and code), or pass --first if this is the old history the first snapshot goes on", remote, pubBranch, gitdir.ShortSHA(parent), subj)
	}
	return parent, true, nil
}

// publishChangelogHeading renames the changelog's ## Unreleased to the
// cut's heading on the branch, the only direct commit there (a dry run
// renames it in memory only), and returns the snapshot's message.
func publishChangelogHeading(in PublishInput) (msg string, renamed bool, err error) {
	msg = in.Cut
	if in.Changelog == "" {
		return msg, false, nil
	}
	path := filepath.Join(in.Worktree, in.Changelog)
	data, err := os.ReadFile(path)
	if err != nil {
		return msg, false, nil
	}
	text := string(data)
	heading := "## " + in.Cut + " — " + in.Now.Format("2006-01-02")
	_, _, written := section(text, func(h string) bool { return strings.HasPrefix(h, "## "+in.Cut+" ") || h == "## "+in.Cut })
	if t, ok := renameUnreleased(text, heading); ok && !written {
		text, renamed = t, true
		if !in.DryRun {
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				return msg, renamed, err
			}
			if _, err := git(in.Worktree, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "docs(changelog): "+in.Cut, "--", in.Changelog); err != nil {
				return msg, renamed, err
			}
		}
	}
	return snapshotMessage(in.Cut, text), renamed, nil
}

// publishDiffStat is a dry run's git diff --stat from parent (the empty
// tree for none) to tree, noting the changelog rename when there was one.
func publishDiffStat(in PublishInput, parent, tree string, renamed bool) string {
	from := parent
	if from == "" {
		from = emptyTree
	}
	stat, _ := git(in.Worktree, "diff", "--stat", "--summary", from, tree)
	if renamed {
		stat = strings.TrimSpace(stat + "\n(and " + in.Changelog + "'s ## Unreleased renamed to ## " + in.Cut + ")")
	}
	return stat
}

// commitSnapshot writes the public commit of tree on parent with msg.
// The public commit is signed with the owner's user.signingkey, so the
// public repo shows it Verified. commit-tree signs only with -S (it
// ignores commit.gpgsign). A key that fails to sign stops the publish:
// nothing unsigned goes public by accident.
func commitSnapshot(in PublishInput, tree, parent, msg string) (snapshot string, signed bool, err error) {
	args := []string{"commit-tree", tree, "-m", msg}
	if parent != "" {
		args = []string{"commit-tree", tree, "-p", parent, "-m", msg}
	}
	if key, _ := git(in.Root, "config", "user.signingkey"); key != "" {
		args = append([]string{"commit-tree", "-S" + key}, args[1:]...)
		signed = true
	}
	snapshot, err = git(in.Root, args...)
	if err != nil {
		if signed {
			return snapshot, signed, fmt.Errorf("signing the %s snapshot with user.signingkey failed, so nothing was published (unlock the key, or check gpg / gpg.format): %w", in.Cut, err)
		}
		return snapshot, signed, err
	}
	return snapshot, signed, nil
}

// emptyTree is git's empty tree: what a first publish to an empty public
// repo diffs from.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// snapshotMessage is the public commit's message: the version as the
// subject, then the changelog's section for it (its lines without the
// heading) as the body, so the public log reads as release notes.
func snapshotMessage(cut, changelog string) string {
	start, end, ok := section(changelog, func(h string) bool { return strings.HasPrefix(h, "## "+cut+" ") || h == "## "+cut })
	if !ok {
		return cut
	}
	_, body, _ := strings.Cut(changelog[start:end], "\n")
	if body = strings.TrimSpace(body); body == "" {
		return cut
	}
	return cut + "\n\n" + body + "\n"
}
