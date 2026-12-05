package lint

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/gitmain"
)

// An amend that only rewords, or a rebase, gives a commit a new SHA and the
// same change. Where the landed commit's message doesn't name the issue,
// FixSHAs finds it by `git patch-id`.

// patchLogArgs print commits as git patch-id reads them: the same options
// for the stale commit and for main's, and no message (its text could look
// like a diff).
var patchLogArgs = []string{"log", "--format=commit %H", "-p", "--no-merges", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color"}

// patchLogLimit bounds reading main's commits with their diffs.
const patchLogLimit = 2 * time.Minute

// landedPatches are the commits on main with the change of the commit full,
// newest first; ok is false when that change has no usable patch-id.
func landedPatches(root, main, full string) (landed []string, ok bool, err error) {
	diff, err := gitmain.Git(root, append(append([]string{}, patchLogArgs...), "--no-walk", full)...)
	if err != nil {
		return nil, false, err
	}
	if !textPatch(diff) {
		return nil, false, nil
	}
	ids, err := patchIDs(root, diff)
	if err != nil {
		return nil, false, err
	}
	if len(ids) != 1 {
		return nil, false, nil
	}
	// A commit with this change touches its paths: only those are diffed.
	names, err := gitmain.Git(root, "diff-tree", "--root", "-r", "--no-commit-id", "--no-renames", "--name-only", "-z", full)
	if err != nil {
		return nil, false, err
	}
	args := append([]string{}, patchLogArgs...)
	args = append(args, "--full-history", "--full-diff", main, "--")
	for _, p := range strings.Split(names, "\x00") {
		if p != "" {
			args = append(args, ":(top,literal)"+p)
		}
	}
	log, err := gitmain.GitWithin(patchLogLimit, root, args...)
	if err != nil || log == "" {
		return nil, err == nil, err
	}
	onMain, err := patchIDs(root, log)
	if err != nil {
		return nil, false, err
	}
	for _, c := range onMain {
		if c.id == ids[0].id {
			landed = append(landed, c.sha)
		}
	}
	return landed, true, nil
}

// commitPatch is one commit's stable patch-id.
type commitPatch struct{ id, sha string }

// patchIDs is the patch-id of each commit in log (patchLogArgs' output), in
// its order; a commit without a change has none.
func patchIDs(root, log string) ([]commitPatch, error) {
	out, err := gitmain.GitInput(root, log+"\n", "patch-id", "--stable")
	if err != nil {
		return nil, err
	}
	var ids []commitPatch
	for _, line := range strings.Split(out, "\n") {
		if id, sha, ok := strings.Cut(line, " "); ok {
			ids = append(ids, commitPatch{id, sha})
		}
	}
	return ids, nil
}

// textPatch reports whether every file in diff has a text hunk. A binary,
// mode-only or empty file has none, and its patch-id can equal another
// change's of the same file.
func textPatch(diff string) bool {
	files, hunk := 0, true
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			if !hunk {
				return false
			}
			files++
			hunk = false
		case strings.HasPrefix(line, "@@ "):
			hunk = true
		}
	}
	return files > 0 && hunk
}

var slugWord = regexp.MustCompile(`[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)+`)

// otherOwner says why the landed commit found by patch may not be slug's
// own: its message names another issue on the board and not slug, or
// another done issue's ## Implementation names it or the stale commit (one
// of the two then quotes it as an example). "" when nothing says so.
func otherOwner(env *Env, scan *shaScan, slug string, st staleSHA, landed string) (string, error) {
	msg, err := gitmain.Git(scan.Root, "log", "--no-walk", "--format=%B", landed)
	if err != nil {
		return "", err
	}
	board := map[string]bool{}
	for _, issue := range env.Issues {
		board[issue.Slug] = true
	}
	var named []string
	for _, w := range slugWord.FindAllString(msg, -1) {
		if w == slug {
			named = nil
			break
		}
		if board[w] {
			named = append(named, w)
		}
	}
	if len(named) > 0 {
		return "its message names " + named[0], nil
	}
	var others []string
	for _, s := range append(append([]string{}, scan.Named[st.Full]...), scan.Named[landed]...) {
		if s != slug {
			others = append(others, s)
		}
	}
	if len(others) == 0 {
		return "", nil
	}
	sort.Strings(others)
	return fmt.Sprintf("the ## Implementation of %s names it too", others[0]), nil
}
