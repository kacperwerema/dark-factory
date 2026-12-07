package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/checks"
)

// shipCheckScriptsRefusal is why ship refuses the branch in worktree
// before it merges main: the branch adds or changes files under
// scripts/checks/ since its merge base with main. Guided check scripts stay
// on the issue branch and never reach main; one that did needed a drop
// commit on main and a second ship. lines is the message, reason the
// verdict's; both are empty when the branch holds none (or git can't tell).
func shipCheckScriptsRefusal(worktree, main string) (lines []string, reason string) {
	// A local git diff of one folder: seconds at most.
	run, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(run, "git", "-C", worktree, "diff", "--name-only", "--diff-filter=AMR", main+"...HEAD", "--", checks.Dir).Output()
	if err != nil {
		return nil, ""
	}
	var files []string
	for _, f := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if f = strings.TrimSpace(f); f != "" {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return nil, ""
	}
	lines = []string{
		fmt.Sprintf("ship: the branch still holds %s: guided check scripts stay on the issue branch and never reach main.", strings.Join(files, ", ")),
		fmt.Sprintf("  Drop them in their own commit (git rm -q -r %s && git commit -m \"chore(checks): drop the guided check script before the merge\") and run ship again;", checks.Dir),
		"  check-script still finds a dropped script in the branch's history. A script meant for main ships with --keep-checks.",
	}
	return lines, "guided check script on the branch: " + strings.Join(files, ", ")
}

// changelogLineOnMain is the note ship prints instead of refusing a branch
// that adds no changelog line since its merge base because an earlier ship
// already landed its line: one of the branch's own commits since its
// dispatch base (its first-parent line, so not main's merged-in commits)
// added a line under ## Unreleased of path, and main's path still has it.
// "" when there is no dispatch base or no such line.
func changelogLineOnMain(gitOut func(...string) (string, bool), dispatchBase, main, path string) string {
	if dispatchBase == "" {
		return ""
	}
	if _, ok := gitOut("merge-base", "--is-ancestor", dispatchBase, "HEAD"); !ok {
		return ""
	}
	revs, ok := gitOut("log", "--first-parent", "--no-merges", "--format=%H", dispatchBase+"..HEAD", "--", path)
	if !ok {
		return ""
	}
	onMain, _ := gitOut("show", main+":"+path)
	have := map[string]bool{}
	for _, l := range strings.Split(onMain, "\n") {
		have[l] = true
	}
	for _, rev := range strings.Fields(revs) {
		before, _ := gitOut("show", rev+"^:"+path)
		after, _ := gitOut("show", rev+":"+path)
		for _, l := range unreleasedLinesAdded(before, after) {
			if have[l] {
				return fmt.Sprintf("ship: the branch's changelog line is already on main (%s): %s", path, strings.TrimSpace(l))
			}
		}
	}
	return ""
}
