package tracker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kacperwerema/dark-factory/internal/gitdir"
)

// WorktreeEntry is one entry of `git worktree list --porcelain`: its folder,
// HEAD, the branch checked out there (refs/heads/ dropped, "" when
// detached) and whether git marks it prunable.
type WorktreeEntry struct {
	Path, Head, Branch string
	Prunable           bool
}

// worktreeCache keeps each repository's worktree listing, keyed by its
// common git dir, until the fingerprint of its worktree records changes.
// Every reader in the process shares it (checks.Worktrees, the proof's
// branch lookup, OpenBranches): `issue-cli context` asked git twice before.
var worktreeCache = struct {
	sync.Mutex
	m map[string]cachedWorktrees
}{m: map[string]cachedWorktrees{}}

type cachedWorktrees struct {
	fp    string
	trees []WorktreeEntry
}

// WorktreeList lists the worktrees of the repository at root, the main
// checkout first. One `git worktree list` per change to the repository's
// worktrees: adding, removing, moving one or switching its branch. Only git
// failing is an error (ErrNoGit, ErrGitTimeout).
func WorktreeList(root string) ([]WorktreeEntry, error) {
	common := ""
	if root != "" {
		common = gitdir.Common(root)
	}
	fp := ""
	if common != "" {
		fp = worktreesFingerprint(common)
		worktreeCache.Lock()
		c, ok := worktreeCache.m[common]
		worktreeCache.Unlock()
		if ok && c.fp == fp {
			return append([]WorktreeEntry(nil), c.trees...), nil
		}
	}
	text, err := runGit(root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	trees := parseWorktreeList(text)
	if common != "" {
		worktreeCache.Lock()
		worktreeCache.m[common] = cachedWorktrees{fp: fp, trees: trees}
		worktreeCache.Unlock()
	}
	return append([]WorktreeEntry(nil), trees...), nil
}

func parseWorktreeList(text string) []WorktreeEntry {
	var out []WorktreeEntry
	var cur *WorktreeEntry
	for _, line := range strings.Split(text, "\n") {
		key, val, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "worktree":
			out = append(out, WorktreeEntry{Path: val})
			cur = &out[len(out)-1]
		case "HEAD":
			if cur != nil {
				cur.Head = val
			}
		case "branch":
			if cur != nil {
				cur.Branch = strings.TrimPrefix(val, "refs/heads/")
			}
		case "prunable":
			if cur != nil {
				cur.Prunable = true
			}
		}
	}
	return out
}

// worktreesFingerprint changes whenever the listing could: the main
// checkout's HEAD, the worktrees/ folder (one added or pruned) and each
// linked worktree's HEAD (its branch) and gitdir (its folder), by size and
// modification time. Stats only: far cheaper than the git call it saves.
func worktreesFingerprint(common string) string {
	var b strings.Builder
	stamp := func(p string) {
		if fi, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%s %d %d;", p, fi.Size(), fi.ModTime().UnixNano())
		} else {
			fmt.Fprintf(&b, "%s -;", p)
		}
	}
	stamp(filepath.Join(common, "HEAD"))
	dir := filepath.Join(common, "worktrees")
	stamp(dir)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		stamp(filepath.Join(dir, e.Name(), "HEAD"))
		stamp(filepath.Join(dir, e.Name(), "gitdir"))
	}
	return b.String()
}
