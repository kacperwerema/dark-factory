package checks

import "github.com/kacperwerema/dark-factory/internal/tracker"

// worktree is one entry of `git worktree list --porcelain`: its folder and
// the branch checked out there (refs/heads/ dropped), "" when detached.
type worktree struct {
	Path, Branch string
}

// Worktrees maps each branch checked out in a worktree of the repository at
// root (refs/heads/ dropped, so work/<slug>) to that worktree's folder. One
// `git worktree list` per change to the repository's worktrees, shared with
// every other reader in the process (tracker.WorktreeList).
func Worktrees(root string) map[string]string {
	m := map[string]string{}
	for _, w := range worktreeList(root) {
		if w.Branch != "" {
			m[w.Branch] = w.Path
		}
	}
	return m
}

// worktreeList is tracker.WorktreeList's folders and branches; nil when git
// fails or root is not in a repository.
func worktreeList(root string) []worktree {
	if root == "" {
		return nil
	}
	list, err := tracker.WorktreeList(root)
	if err != nil {
		return nil
	}
	trees := make([]worktree, 0, len(list))
	for _, w := range list {
		trees = append(trees, worktree{Path: w.Path, Branch: w.Branch})
	}
	return trees
}
