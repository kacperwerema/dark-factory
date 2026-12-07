package proof

import (
	"fmt"
	"os"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// RefsKey is the commit-message line that names the issue a commit belongs
// to when its subject doesn't: "Refs: <slug>".
const RefsKey = "Refs"

// Reference finds the work branch's own commit that references issue: its
// subject names the slug (chore(merge): main into <slug>) or a Refs: line
// does. The branch's commits are the ones the proof links read
// (branchCommits), so a commit merged in from main never counts. refName
// is the branch the walk read, "" when the issue has none.
func Reference(root string, issue *tracker.Issue) (sha, refName string, err error) {
	if root == "" {
		root, _ = os.Getwd()
	}
	stats, _ := tracker.LoadStats(issue.FilePath)
	found := FindIssueRef(root, issue, stats.Transitions)
	ref, refName := found.Ref, found.Name
	c := &checker{root: root, ref: ref, miss: found.Miss, slug: issue.Slug, issuesDir: issuesRoot(issue), statsPath: tracker.StatsSidecarPath(issue.FilePath)}
	commits, err := c.branchCommits(stats)
	if err != nil {
		return "", refName, err
	}
	for _, cm := range commits {
		if references(cm.subject, cm.refs, issue.Slug) {
			return cm.sha, refName, nil
		}
	}
	return "", refName, nil
}

// references is the one reading of a commit message: its subject or one of
// its Refs: lines names slug.
func references(subject string, refs []string, slug string) bool {
	if NamesSlug(subject, slug) {
		return true
	}
	for _, v := range refs {
		if NamesSlug(v, slug) {
			return true
		}
	}
	return false
}

// MessageReferences reports whether msg, a commit message not yet made,
// references slug the way Reference will read it once it is a commit.
func MessageReferences(msg, slug string) bool {
	msg = strings.TrimSpace(msg)
	subject, _, _ := strings.Cut(msg, "\n")
	return references(subject, MessageLines(msg, RefsKey), slug)
}

// ReferenceError is the commits_reference_issue check: nil when a commit
// references the issue, else what to commit. The fixes add a commit and
// never reword one, since Proves: trailers pin the shas they sit on.
func ReferenceError(root string, issue *tracker.Issue) error {
	if root == "" {
		root, _ = os.Getwd()
	}
	sha, refName, err := Reference(root, issue)
	if refName == "" {
		stats, _ := tracker.LoadStats(issue.FilePath)
		return fmt.Errorf("%s; no recorded branch head or merge sha either: can't find the commits that should reference the issue", FindIssueRef(root, issue, stats.Transitions).Miss)
	}
	if err != nil {
		return fmt.Errorf("git log on %s: %v", refName, err)
	}
	if sha != "" || noOwnCommit(root, issue) {
		return nil
	}
	return fmt.Errorf("no commit on %s references the issue: name the slug in a commit subject or add a %s: line. Add a commit, don't reword one (Proves: trailers pin their shas):\n\n"+
		"  git merge main -m \"chore(merge): main into %s\"   (when main has moved)\n"+
		"  git commit --allow-empty -m \"chore: reference the issue\" -m \"%s: %s\"",
		refName, RefsKey, issue.Slug, RefsKey, issue.Slug)
}

// noOwnCommit reports whether the issue's branch is still the commit its
// dispatch cut it from: a branch that only changed board data (issues or
// memory through issue-cli) lands nothing, so no commit of its has to
// name the issue. When main moved meanwhile, ship's merge of main is a
// commit and its subject names the slug; this covers the branch main
// never moved past. A branch with any commit of its own, or no recorded
// base, still needs the reference.
func noOwnCommit(root string, issue *tracker.Issue) bool {
	stats, err := tracker.LoadStats(issue.FilePath)
	if err != nil {
		return false
	}
	d, ok := tracker.DispatchBase(stats)
	if !ok || d.BaseSHA == "" || strings.HasPrefix(d.BaseSHA, "-") {
		return false
	}
	ref := FindIssueRef(root, issue, stats.Transitions).Ref
	if ref == "" {
		return false
	}
	head, err1 := tracker.GitCached(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	base, err2 := tracker.GitCached(root, "rev-parse", "--verify", "--quiet", d.BaseSHA+"^{commit}")
	return err1 == nil && err2 == nil && strings.TrimSpace(head) != "" && strings.TrimSpace(head) == strings.TrimSpace(base)
}

// NamesSlug reports whether text holds slug as a whole word: the slug
// "sys/foo" is in "main into sys/foo." but not in "sys/foo-bar".
func NamesSlug(text, slug string) bool {
	if slug == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(text[from:], slug)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(slug)
		if (start == 0 || !slugByte(text[start-1])) && (end == len(text) || !slugByte(text[end])) {
			return true
		}
		from = start + 1
	}
}

func slugByte(b byte) bool {
	return b == '-' || b == '_' || b == '/' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
