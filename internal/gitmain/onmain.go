package gitmain

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kacperwerema/dark-factory/internal/gitdir"
)

// Work is where an issue's work branch stands against the main branch.
type Work int

const (
	// WorkNone: no head to judge (no work branch).
	WorkNone Work = iota
	// WorkEmpty: the head is the dispatch base: the branch has no commits
	// of its own, so main containing it says nothing about the issue.
	WorkEmpty
	// WorkAhead: the main branch doesn't contain the head yet.
	WorkAhead
	// WorkOnMain: the branch has commits past its base and main contains
	// its head.
	WorkOnMain
)

// WorkAt is the one rule for "is this issue's work on main", shared by the
// queue's --merged blockers, its done marking, the worktree prune and the
// lead tick (TestOneBranchOnMainPredicate): head is the branch's head (or
// a head recorded earlier), base its dispatch base ("" when unknown: only
// containment counts) and contains whether the main branch holds a commit
// (Contains, or a set the caller read in one git call). contains is asked
// only once the head is past its base.
func WorkAt(head, base string, contains func(sha string) bool) Work {
	head = strings.TrimSpace(head)
	if head == "" {
		return WorkNone
	}
	if SameCommit(head, base) {
		return WorkEmpty
	}
	if !contains(head) {
		return WorkAhead
	}
	return WorkOnMain
}

// OnMain is WorkAt(...) == WorkOnMain.
func OnMain(head, base string, contains func(sha string) bool) bool {
	return WorkAt(head, base, contains) == WorkOnMain
}

// SameCommit reports whether two SHAs name one commit: a short SHA (stats
// may hold one) matches the full one it starts, case aside. "" matches
// nothing.
func SameCommit(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	return len(a) >= 7 && strings.HasPrefix(b, a) || a == b
}

// Contains is a contains for WorkAt: whether refs/heads/<branch> in the
// repository at root holds sha (git merge-base --is-ancestor).
func Contains(root, branch string) func(sha string) bool {
	return func(sha string) bool {
		_, err := Git(root, "merge-base", "--is-ancestor", sha, "refs/heads/"+branch)
		return err == nil
	}
}

// ContainsAll is Contains for many commits: the branch's commits are read
// once, in one git call, when the first is asked about. A short SHA, which
// a set of full ones can't answer, is asked of git by itself.
func ContainsAll(root, branch string) func(sha string) bool {
	commits := sync.OnceValue(func() map[string]bool {
		set := map[string]bool{}
		out, err := Git(root, "rev-list", "refs/heads/"+branch)
		if err != nil {
			return set
		}
		for _, sha := range strings.Fields(out) {
			set[sha] = true
		}
		return set
	})
	one := Contains(root, branch)
	return func(sha string) bool {
		sha = strings.ToLower(strings.TrimSpace(sha))
		if len(sha) != 40 && len(sha) != 64 {
			return one(sha)
		}
		return commits()[sha]
	}
}

// Heads is every branch under prefix ("work/") with its head commit, by the
// name after the prefix, in one git call; empty when git can't say.
func Heads(root, prefix string) map[string]string {
	heads := map[string]string{}
	ref := "refs/heads/" + prefix
	out, err := Git(root, "for-each-ref", "--format=%(objectname) %(refname)", ref)
	if err != nil {
		return heads
	}
	for _, line := range strings.Split(out, "\n") {
		sha, name, _ := strings.Cut(line, " ")
		if name, ok := strings.CutPrefix(name, ref); ok {
			heads[name] = sha
		}
	}
	return heads
}

// CutFrom is the commit branch was created at: the new sha of the first
// entry in its reflog file when that entry's old sha is all zeros (the
// creation). Read from the file, with no git call, so a queue's blockers
// add no child processes. "" when the reflog is gone or no longer starts
// at the creation (expired, or the branch was deleted and the log lost).
func CutFrom(root, branch string) string {
	common := gitdir.Common(root)
	if common == "" || branch == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(common, "logs", "refs", "heads", filepath.FromSlash(branch)))
	if err != nil {
		return ""
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadString('\n')
	if err != nil && line == "" {
		return ""
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || strings.Trim(fields[0], "0") != "" {
		return ""
	}
	return fields[1]
}
