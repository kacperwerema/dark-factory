package main

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// changelogPathInBox is a backticked path naming a changelog in a box's
// text ("`cmd/issue-cli/CHANGELOG.md` entry added …").
var changelogPathInBox = regexp.MustCompile("`([^`\\s]*(?i:changelog)[^`\\s]*)`")

// shipChangelogBox is the issue's Shipping box asking for a changelog
// entry; ok is false when its Shipping list has none.
func shipChangelogBox(body string) (tracker.CheckboxItem, bool) {
	for _, it := range tracker.ListCheckboxes(body) {
		if strings.EqualFold(it.Section, "Shipping") && strings.Contains(strings.ToLower(it.Text), "changelog") {
			return it, true
		}
	}
	return tracker.CheckboxItem{}, false
}

// shipChangelogRefusal is why ship refuses the branch in worktree before
// it merges main: the issue's Shipping list has a changelog box and the
// branch adds no line under ## Unreleased of that changelog since its merge
// base with main. The changelog is the path the box names, else the
// project's workbench.changelog. lines is the message, reason the verdict's;
// both are empty when ship goes on (no box, no merge base, nothing to land),
// except a repeat ship's note (changelogLineOnMain): lines, reason "".
func shipChangelogRefusal(issue *tracker.Issue, worktree, main, fallback string) (lines []string, reason string) {
	box, ok := shipChangelogBox(issue.BodyRaw)
	if !ok {
		return nil, ""
	}
	path := fallback
	if m := changelogPathInBox.FindStringSubmatch(box.Text); m != nil {
		path = m[1]
	}
	if path == "" {
		return nil, ""
	}
	gitOut := func(args ...string) (string, bool) {
		cmd := exec.Command("git", append([]string{"-C", worktree}, args...)...)
		out, err := cmd.Output()
		return string(out), err == nil
	}
	base, ok := gitOut("merge-base", main, "HEAD")
	if !ok {
		return nil, ""
	}
	base = strings.TrimSpace(base)
	if head, _ := gitOut("rev-parse", "HEAD"); strings.TrimSpace(head) == base {
		return nil, "" // already on main: nothing to land
	}
	before, _ := gitOut("show", base+":"+path)
	after, _ := gitOut("show", "HEAD:"+path)
	if len(unreleasedLinesAdded(before, after)) > 0 {
		return nil, ""
	}
	// A repeat ship: the first landing took the line to main, so the merge
	// base holds it. A note, not a refusal (reason stays "").
	if note := changelogLineOnMain(gitOut, issueDispatchBase(issue), main, path); note != "" {
		return []string{note}, ""
	}
	id := box.ID
	if id == "" {
		id = fmt.Sprintf("Shipping #%d", box.Index)
	}
	lines = []string{
		fmt.Sprintf("ship: Shipping box %s (%s) is not met: the branch adds no line under ## Unreleased in %s since its cut from main (%s).", id, box.Text, path, gitdir.ShortSHA(base)),
		fmt.Sprintf("  Add the entry under ## Unreleased, commit it (git commit -m \"docs(changelog): <what changed>\" -- %s) and run ship again;", path),
		"  an issue that rightly has no entry ships with --no-changelog.",
	}
	return lines, "no changelog line under ## Unreleased in " + path
}

// unreleasedLinesAdded is head's non-blank lines under its ## Unreleased
// heading that base does not have anywhere: the entries a branch added.
// A line under a version heading, or prose above the first heading, is not
// counted, nor is an entry that only moved (a release renamed Unreleased).
func unreleasedLinesAdded(base, head string) []string {
	have := map[string]int{}
	for _, l := range strings.Split(base, "\n") {
		have[l]++
	}
	var added []string
	in := false
	for _, l := range strings.Split(head, "\n") {
		if strings.HasPrefix(l, "## ") {
			in = strings.TrimSpace(l[3:]) == "Unreleased"
			continue
		}
		if !in || strings.TrimSpace(l) == "" {
			continue
		}
		if have[l] > 0 {
			have[l]--
			continue
		}
		added = append(added, l)
	}
	return added
}

// naNoChangelog is the N/A ship --no-changelog writes into the Shipping
// changelog box once the branch has landed without an entry.
const naNoChangelog = "no changelog entry, shipped with --no-changelog"

// isShipChangelogBox reports whether it is the issue's Shipping changelog
// box: the one Shipping box that takes an N/A with a reason, as a branch
// can rightly have no entry (a test-only or internal change).
func isShipChangelogBox(body string, it tracker.CheckboxItem) bool {
	box, ok := shipChangelogBox(body)
	return ok && box.Line == it.Line && !tracker.IsOwnerMarked(it.Label())
}

// changelogBoxNA reports whether the issue's changelog box is ticked with
// an N/A other than the board-data one (which boardDataChangelog checks
// against the branch): it already says no entry is due.
func changelogBoxNA(issue *tracker.Issue) bool {
	box, ok := shipChangelogBox(issue.BodyRaw)
	if !ok || !box.Checked {
		return false
	}
	reason, ok := tracker.NAClaim(box.Text)
	return ok && !tracker.IsNABoardDataOnly(reason)
}

// tickNoChangelogBox ticks the open changelog box of an issue that landed
// with --no-changelog, and returns the line saying so ("" when there was
// none to tick).
func tickNoChangelogBox(ctx *Context, issue *tracker.Issue) string {
	var ticked tracker.CheckboxItem
	_, _, err := tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		box, ok := shipChangelogBox(body)
		if !ok || box.Checked || box.ID == "" || tracker.IsOwnerMarked(box.Label()) {
			return body, false, nil
		}
		next, edited, err := tracker.EditCheckboxText(body, box.ID, tracker.WithNA(box.Label(), naNoChangelog))
		if err != nil {
			return body, false, err
		}
		ticked = edited
		return tracker.CheckLines(next, []int{edited.Line}), true, nil
	})
	if err != nil || ticked.ID == "" {
		return ""
	}
	return fmt.Sprintf("ship --no-changelog: ticked %s with N/A: %s", ticked.ID, naNoChangelog)
}

// shipChangelogMoveNote is the line the move into shipping prints when
// ship would refuse the branch for its changelog: the box is open, no
// N/A says none is due, and the branch adds no line under ## Unreleased
// yet. "" otherwise, or when the branch's worktree isn't found.
func shipChangelogMoveNote(ctx *Context, issue *tracker.Issue) string {
	if boardDataChangelog(ctx, issue) || changelogBoxNA(issue) {
		return ""
	}
	o, err := shipOptions(ctx, issue)
	if err != nil {
		return ""
	}
	fallback := ""
	if wf := ctx.Project.LoadWorkflow(); wf != nil {
		fallback = wf.Workbench.Changelog
	}
	_, reason := shipChangelogRefusal(issue, o.Worktree, o.Main, fallback)
	path, ok := strings.CutPrefix(reason, "no changelog line under ## Unreleased in ")
	if !ok {
		return ""
	}
	return fmt.Sprintf("Changelog: the branch adds no line under ## Unreleased in %s yet, and issue-cli ship refuses it without one. Add the entry and commit it (git commit -m \"docs(changelog): <what changed>\" -- %s); an issue that rightly has none ships with --no-changelog", path, path)
}
