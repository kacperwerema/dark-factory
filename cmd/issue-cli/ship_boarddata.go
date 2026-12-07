package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// boardDataType is the type of work whose code-only boxes are marked N/A
// when its branch changes no file.
const boardDataType = "tweak"

// branchFiles is the files the issue's branch changes against main outside
// the issues tree, committed or not. known is false when git can't say: no
// branch or worktree, or a head already in main past its recorded base
// (landed, or fast-forwarded to main), where the branch's own changes can't
// be told from main's. Callers then neither tick nor refuse.
func branchFiles(ctx *Context, issue *tracker.Issue) (files []string, known bool) {
	root := projectRoot(ctx.Project)
	b := checks.IssueBranch(root, issue)
	if !b.Found() || b.Worktree == "" {
		return nil, false
	}
	git := func(args ...string) (string, bool) {
		out, err := exec.Command("git", append([]string{"-C", b.Worktree}, args...)...).Output()
		return string(out), err == nil
	}
	main, base := "", ""
	if d, ok := dispatchBase(issue); ok {
		main, base = d.BaseBranch, d.BaseSHA
	}
	if main == "" {
		name, _, err := tracker.MainHead(root)
		if err != nil {
			return nil, false
		}
		main = name
	}
	head, ok := git("rev-parse", "HEAD")
	if !ok {
		return nil, false
	}
	head = strings.TrimSpace(head)
	// Named by sha, merge-base and diff are answered from the git cache
	// (tracker.GitCached) when this branch's commits were asked before: a
	// transition asks before the move and again after it.
	cached := func(args ...string) (string, bool) {
		out, err := tracker.GitCached(b.Worktree, args...)
		return out, err == nil
	}
	var mergeBase string
	if mainSHA := tracker.BranchHead(root, main); mainSHA != "" {
		mergeBase, ok = cached("merge-base", mainSHA, head)
	} else {
		mergeBase, ok = git("merge-base", main, "HEAD")
	}
	if !ok {
		return nil, false
	}
	mergeBase = strings.TrimSpace(mergeBase)
	if head == mergeBase && head != base {
		return nil, false
	}
	diff, ok := cached("diff", "--name-only", "--no-renames", "-z", mergeBase, head)
	if !ok {
		return nil, false
	}
	status, ok := git("status", "--porcelain=v1", "--no-renames", "--untracked-files=all", "-z")
	if !ok {
		return nil, false
	}
	issues, err := filepath.Rel(root, ctx.Project.IssueDir)
	if err != nil {
		return nil, false
	}
	issues = filepath.ToSlash(issues) + "/"
	seen := map[string]bool{}
	add := func(f string) {
		if f != "" && !strings.HasPrefix(f, issues) && !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	for _, f := range strings.Split(diff, "\x00") {
		add(f)
	}
	for _, l := range strings.Split(status, "\x00") {
		if len(l) > 3 {
			add(l[3:])
		}
	}
	sort.Strings(files)
	return files, true
}

// boardDataOnly reports whether the issue is a tweak whose branch is known
// to change no file.
func boardDataOnly(ctx *Context, issue *tracker.Issue) bool {
	if issue.Type != boardDataType {
		return false
	}
	files, known := branchFiles(ctx, issue)
	return known && len(files) == 0
}

// tickBoardData ticks the code-only boxes of a board-data-only tweak that
// the move just appended, and returns the side-effect line ("" when
// nothing was ticked).
func tickBoardData(ctx *Context, issue *tracker.Issue) string {
	if !boardDataOnly(ctx, issue) {
		return ""
	}
	var ticked []tracker.CheckboxItem
	_, _, err := tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		next, t := tracker.TickBoardDataBoxes(body)
		ticked = t
		return next, len(t) > 0, nil
	})
	if err != nil || len(ticked) == 0 {
		return ""
	}
	return fmt.Sprintf("The branch changes no file: ticked %s with N/A: %s", tracker.TickedIDs(ticked), tracker.NABoardDataOnly)
}

// boardDataRefusal is why a move or a ship is refused: boxes say the branch
// changes no file, and it does now. "" when they hold.
func boardDataRefusal(ctx *Context, issue *tracker.Issue) string {
	claims := tracker.BoardDataClaims(issue.BodyRaw)
	if len(claims) == 0 {
		return ""
	}
	files, known := branchFiles(ctx, issue)
	if !known || len(files) == 0 {
		return ""
	}
	ids := tracker.TickedIDs(claims)
	return fmt.Sprintf("%s say N/A: %s, but the branch changes %s: untick them, then do each one: %s",
		ids, tracker.NABoardDataOnly, firstFiles(files),
		tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli uncheck %s %s", issue.Slug, strings.ReplaceAll(ids, ",", ""))))
}

// firstFiles names up to three files and counts the rest.
func firstFiles(files []string) string {
	if len(files) <= 3 {
		return strings.Join(files, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(files[:3], ", "), len(files)-3)
}

// boardDataChangelog reports whether the issue's changelog box is ticked
// with the board-data N/A and the branch still changes no file.
func boardDataChangelog(ctx *Context, issue *tracker.Issue) bool {
	box, ok := shipChangelogBox(issue.BodyRaw)
	if !ok || !box.Checked || !boardDataOnly(ctx, issue) {
		return false
	}
	reason, ok := tracker.NAClaim(box.Text)
	return ok && tracker.IsNABoardDataOnly(reason)
}
