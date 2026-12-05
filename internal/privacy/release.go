package privacy

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/milestone"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Private development, public releases (privacy.code: snapshots): origin is
// a private dev repo with every branch and tag; the public repo is the
// remote `public` and gets ONE commit per release, the release branch tip's
// tree with the subject vX.Y.Z and the release's changelog section as the
// body, built with git commit-tree so no dev commit, message or branch name
// travels with it. A release is cut first as
// release/vX.Y with rc tags on it, soaks there (fixes are cherry-picked from
// main), and is published from that branch.

// publicBaseKey is the git config key holding the public branch's tip when
// release setup ran: the old history the first snapshot goes on top of.
const publicBaseKey = "issue-cli.publicbase"

var snapshotSubjectRe = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// IsSnapshot reports whether sha is a release snapshot commit: the subject
// is exactly vX.Y.Z and it has at most one parent.
func IsSnapshot(root, sha string) bool {
	out, err := git(root, "log", "-1", "--format=%P%x00%B", sha)
	if err != nil {
		return false
	}
	parents, msg, _ := strings.Cut(out, "\x00")
	if len(strings.Fields(parents)) > 1 {
		return false
	}
	subject, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	return snapshotSubjectRe.MatchString(strings.TrimSpace(subject))
}

// SetupResult says what Setup did.
type SetupResult struct {
	RenamedOrigin bool     // origin became the public remote
	Base          string   // the public branch's tip, recorded as the base
	Pushed        []string // what went to the dev remote: "branches", "tags"
	SkippedRC     int      // candidate tags kept local
}

// Setup makes devURL the origin and the old origin the public remote (tags
// never fetched from it), pushes every branch and every non-candidate tag to
// the dev repo, and records the public branch's tip as the base the first
// snapshot goes on. It never pushes anything to the public remote.
func Setup(root, devURL string, cfg *tracker.PrivacyConfig) (SetupResult, error) {
	var res SetupResult
	remote := cfg.Remote()
	origin, _ := git(root, "remote", "get-url", "origin")
	public, _ := git(root, "remote", "get-url", remote)
	switch {
	case public == "" && origin == "":
		return res, fmt.Errorf("no origin and no %s remote: add the public repo first (git remote add %s <url>)", remote, remote)
	case public == "" && origin == devURL:
		return res, fmt.Errorf("origin is already the dev repo %s and there is no %s remote: add the public repo (git remote add %s <url>)", devURL, remote, remote)
	case public == "":
		if _, err := git(root, "remote", "rename", "origin", remote); err != nil {
			return res, err
		}
		res.RenamedOrigin = true
		origin = ""
	}
	if origin == "" {
		if _, err := git(root, "remote", "add", "origin", devURL); err != nil {
			return res, err
		}
	} else if origin != devURL {
		return res, fmt.Errorf("origin is %s, not the dev repo %s: fix it with git remote set-url origin <url>", origin, devURL)
	}
	if _, err := git(root, "config", "remote."+remote+".tagOpt", "--no-tags"); err != nil {
		return res, err
	}
	branch := cfg.Branch()
	if _, err := git(root, "fetch", "-q", "--no-tags", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch); err == nil {
		res.Base, _ = git(root, "rev-parse", "refs/remotes/"+remote+"/"+branch)
		if res.Base != "" {
			if _, err := git(root, "config", publicBaseKey, res.Base); err != nil {
				return res, err
			}
		}
	}
	if _, err := git(root, "push", "-q", "origin", "--all"); err != nil {
		return res, fmt.Errorf("pushing the branches to the dev repo: %w", err)
	}
	res.Pushed = append(res.Pushed, "branches")
	tags, _ := git(root, "tag", "-l")
	var refs []string
	for _, t := range lines(tags) {
		if milestone.IsPreRelease(t) {
			res.SkippedRC++
			continue
		}
		refs = append(refs, "refs/tags/"+t)
	}
	if len(refs) > 0 {
		if _, err := git(root, append([]string{"push", "-q", "origin"}, refs...)...); err != nil {
			return res, fmt.Errorf("pushing the tags to the dev repo: %w", err)
		}
		res.Pushed = append(res.Pushed, "tags")
	}
	return res, nil
}

// CutResult says what Cut did.
type CutResult struct {
	Branch   string
	Worktree string
	Created  bool   // the branch is new
	Tag      string // the candidate tag
	Pushed   bool   // the branch went to origin
}

// Cut tags the next release candidate of cut on its release branch,
// creating the branch from from (dev main) and its worktree when they are
// missing. Under code: snapshots it sends the branch to origin (the dev
// repo), and refuses before doing anything while setup hasn't run: origin
// may still be the public repo (NotSwitched).
func Cut(root, cut, from string, cfg *tracker.PrivacyConfig) (CutResult, error) {
	res := CutResult{Branch: milestone.ReleaseBranch(cut), Worktree: filepath.Join(root, ".worktrees", milestone.ReleaseWorktreeName(cut))}
	push := cfg.Snapshots()
	if err := NotSwitched(root, cfg); err != nil {
		return res, fmt.Errorf("not cutting %s: %w", cut, err)
	}
	if _, err := git(root, "rev-parse", "-q", "--verify", "refs/heads/"+res.Branch); err != nil {
		if milestone.IsPatch(cut) {
			return res, fmt.Errorf("%s is a patch release: it goes on %s, which does not exist. Cut %s.0 first", cut, res.Branch, strings.TrimPrefix(res.Branch, "release/"))
		}
		if _, err := git(root, "branch", res.Branch, from); err != nil {
			return res, err
		}
		res.Created = true
	}
	if _, err := os.Stat(res.Worktree); err != nil {
		if _, err := git(root, "worktree", "add", "-q", res.Worktree, res.Branch); err != nil {
			return res, err
		}
	} else if b, _ := git(res.Worktree, "rev-parse", "--abbrev-ref", "HEAD"); b != res.Branch {
		return res, fmt.Errorf("%s is on %s, not %s: switch it back first", res.Worktree, b, res.Branch)
	}
	tags, _ := git(root, "tag", "-l", cut+"-rc.*")
	rc, have := milestone.NewestRC(lines(tags), cut)
	n := 1
	if have {
		tagSha, _ := git(root, "rev-parse", rc.Tag+"^{commit}")
		tip, _ := git(root, "rev-parse", res.Branch)
		if tagSha == tip {
			return res, fmt.Errorf("%s already tags %s's tip: pick a fix first (issue-cli release pick <slug>), or soak %s", rc.Tag, res.Branch, rc.Tag)
		}
		n = rc.N + 1
	}
	res.Tag = milestone.RCTag(cut, n)
	if _, err := git(root, "tag", "-a", res.Tag, "-m", res.Tag, res.Branch); err != nil {
		return res, err
	}
	if push {
		if _, err := git(root, "push", "-q", "origin", "refs/heads/"+res.Branch); err != nil {
			return res, fmt.Errorf("%s is tagged; pushing %s to origin failed: %w", res.Tag, res.Branch, err)
		}
		res.Pushed = true
	}
	return res, nil
}

// NotSwitched is the error while privacy.code is snapshots but release
// setup hasn't run (no public remote): origin may still be the public repo,
// so nothing may be pushed to it. The CodeBadge calls this "Not switched".
func NotSwitched(root string, cfg *tracker.PrivacyConfig) error {
	if !cfg.Snapshots() {
		return nil
	}
	remote := cfg.Remote()
	if url, _ := git(root, "remote", "get-url", remote); url != "" {
		return nil
	}
	origin, _ := git(root, "remote", "get-url", "origin")
	return fmt.Errorf("privacy.code is snapshots, but there is no %s remote, so origin (%s) may still be the public repo and nothing is pushed to it. Switch first: issue-cli release setup --dev <private dev repo url>", remote, valueOr(origin, "none"))
}

// ParseVersion checks a release argument: "v0.54.0" (the v is added when
// missing).
func ParseVersion(v string) (string, error) {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if !snapshotSubjectRe.MatchString(v) {
		return "", fmt.Errorf("%q is not a release version like v0.54.0", v)
	}
	return v, nil
}

// unquote reads a decision's quote ("…" with escapes).
func unquote(q string) string {
	if s, err := strconv.Unquote(q); err == nil {
		return s
	}
	return strings.Trim(q, `"`)
}

// NewestPublished is the highest published release tag in root's repo
// ("v0.63.0"), "" for none or when git fails.
func NewestPublished(root string) string {
	out, err := git(root, "tag", "-l", "v*")
	if err != nil {
		return ""
	}
	return milestone.NewestPublished(strings.Fields(out))
}

func valueOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
