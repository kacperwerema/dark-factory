package privacy

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/milestone"
)

// Changelog handling for picks and publish: ## Unreleased entries, the
// picked changelog, its check, and moving released lines on main.

// releasedHeadingRe is a changelog's version heading ("## v0.60.0 — …").
var releasedHeadingRe = regexp.MustCompile(`(?m)^##[ \t]+\[?v?[0-9][^\n]*$`)

// isChangelogMove is whether sha is publish's changelog move on main
// (moveReleasedLines, "vX is published"), or one like it: it changes only
// the changelog, adds no ## Unreleased line, and opens a version heading
// its parent lacked. On a release branch that heading is already there
// (publish renamed ## Unreleased to it), so picking the move duplicates
// the heading and leaves no ## Unreleased for the patch.
func isChangelogMove(dir, sha, changelog string) bool {
	files, err := git(dir, "diff-tree", "--no-commit-id", "--name-only", "-r", "--root", sha)
	if err != nil || strings.TrimSpace(files) != changelog {
		return false
	}
	if len(addedEntries(dir, sha, changelog)) > 0 {
		return false
	}
	after, err := git(dir, "show", sha+":"+changelog)
	if err != nil {
		return false
	}
	before, _ := git(dir, "show", sha+"^:"+changelog)
	had := map[string]bool{}
	for _, h := range releasedHeadingRe.FindAllString(before, -1) {
		had[strings.TrimSpace(h)] = true
	}
	for _, h := range releasedHeadingRe.FindAllString(after, -1) {
		if !had[strings.TrimSpace(h)] {
			return true
		}
	}
	return false
}

// unreleasedEntries is the non-blank lines of text's ## Unreleased section
// (the heading left out).
func unreleasedEntries(text string) []string {
	s, e, ok := section(text, func(h string) bool { return unreleasedRe.MatchString(h) })
	if !ok {
		return nil
	}
	var out []string
	for _, l := range strings.Split(text[s:e], "\n")[1:] {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// addedEntries is the ## Unreleased lines sha added to changelog, in its
// order.
func addedEntries(dir, sha, changelog string) []string {
	after, _ := git(dir, "show", sha+":"+changelog)
	before, _ := git(dir, "show", sha+"^:"+changelog)
	had := map[string]int{}
	for _, l := range unreleasedEntries(before) {
		had[l]++
	}
	var out []string
	for _, l := range unreleasedEntries(after) {
		if had[l] > 0 {
			had[l]--
			continue
		}
		out = append(out, l)
	}
	return out
}

// gitPath is the path of name in dir's git dir (a worktree has its own).
func gitPath(dir, name string) string {
	p, err := git(dir, "rev-parse", "--git-path", name)
	if err != nil {
		return filepath.Join(dir, ".git", name)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p
}

// touches is whether sha changes file.
func touches(dir, sha, file string) bool {
	out, err := git(dir, "diff-tree", "--no-commit-id", "--name-only", "-r", "--root", sha, "--", file)
	return err == nil && strings.TrimSpace(out) != ""
}

// pickedChangelog is the branch's changelog text with the picked commit's
// new ## Unreleased lines put at the top of its ## Unreleased (opened on
// top when there is none), leaving out every line the changelog already
// has anywhere. ok is false when text has no ## heading to place them by.
func pickedChangelog(text string, entries []string) (string, bool) {
	have := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var fresh []string
	for _, e := range entries {
		if k := strings.TrimSpace(e); !have[k] {
			have[k] = true
			fresh = append(fresh, e)
		}
	}
	if len(fresh) == 0 {
		return text, true
	}
	// Only the top ## Unreleased takes lines: one under a released heading
	// (a stray a union merge left) does not count, so open one on top.
	heads := regexp.MustCompile(`(?m)^## .*$`).FindStringIndex(text)
	if heads != nil && !unreleasedRe.MatchString(text[heads[0]:heads[1]]) {
		return text[:heads[0]] + "## Unreleased\n\n" + strings.Join(fresh, "\n") + "\n\n" + text[heads[0]:], true
	}
	return insertUnreleased(text, fresh)
}

// settleChangelog writes want as the changelog of the pick just made (or,
// with inProgress, the cherry-pick stopped on a conflict) and commits it,
// keeping the pick's message. empty is set when the pick changes nothing
// after that (its lines were all there and it touched nothing else): it
// is dropped and the branch stays where it was.
func settleChangelog(wt, changelog, want string, inProgress bool) (empty bool, err error) {
	if err := os.WriteFile(filepath.Join(wt, changelog), []byte(want), 0o644); err != nil {
		return false, err
	}
	if _, err := git(wt, "add", "--", changelog); err != nil {
		return false, err
	}
	if inProgress {
		if _, err := git(wt, "diff", "--cached", "--quiet", "HEAD"); err == nil {
			_, err := git(wt, "cherry-pick", "--skip")
			return true, err
		}
		_, err := git(wt, "-c", "commit.gpgsign=false", "-c", "core.editor=true", "cherry-pick", "--continue")
		return false, err
	}
	if _, err := git(wt, "diff", "--cached", "--quiet", "HEAD^"); err == nil {
		_, err := git(wt, "reset", "-q", "--hard", "HEAD^")
		return true, err
	}
	_, err = git(wt, "-c", "commit.gpgsign=false", "commit", "-q", "--amend", "--no-edit")
	return false, err
}

// checkPickedChangelog checks the release worktree's changelog after a
// pick: at most one ## Unreleased and, if there, the first ## heading;
// each of the branch's own releases (cut's vX.Y.*) the same as at its
// tag, every other released section as at start (the tip before the
// pick: older sections were edited on main after their tags). The error
// names the lines that differ.
func checkPickedChangelog(root, wt, changelog, cut, start string) error {
	own := strings.TrimPrefix(milestone.ReleaseBranch(cut), "release/") + "." // "v0.62."
	data, err := os.ReadFile(filepath.Join(wt, changelog))
	if err != nil {
		return nil
	}
	text := string(data)
	var probs []string
	heads := regexp.MustCompile(`(?m)^## .*$`).FindAllStringIndex(text, -1)
	unrel := unreleasedRe.FindAllStringIndex(text, -1)
	if len(unrel) > 1 {
		probs = append(probs, fmt.Sprintf("%d ## Unreleased headings (lines %s)", len(unrel), lineNumbers(text, unrel)))
	}
	if len(unrel) > 0 && len(heads) > 0 && unrel[0][0] != heads[0][0] {
		probs = append(probs, fmt.Sprintf("## Unreleased at line %s is not the first ## heading (%s)", lineNumbers(text, unrel[:1]), strings.TrimSpace(text[heads[0][0]:heads[0][1]])))
	}
	before, _ := git(wt, "show", start+":"+changelog)
	for _, h := range releasedHeadingRe.FindAllString(text, -1) {
		h = strings.TrimSpace(h)
		version := strings.Trim(strings.Fields(strings.TrimPrefix(h, "##"))[0], "[]")
		ref := before
		if !strings.HasPrefix(version, "v") {
			version = "v" + version
		}
		if strings.HasPrefix(version, own) {
			if tagged, err := git(root, "show", version+":"+changelog); err == nil && strings.Contains(tagged, h) {
				ref = tagged
			}
		}
		is := func(x string) bool { return strings.TrimSpace(x) == h }
		ws, we, wok := section(ref, is)
		gs, ge, _ := section(text, is)
		if !wok {
			continue
		}
		if d := lineDiff(strings.TrimSpace(ref[ws:we]), strings.TrimSpace(text[gs:ge])); d != "" {
			probs = append(probs, fmt.Sprintf("%s changed from its release: %s", h, d))
		}
	}
	if len(probs) == 0 {
		return nil
	}
	return fmt.Errorf("the %s check failed: %s", changelog, strings.Join(probs, "; "))
}

// lineNumbers is the 1-based line numbers of locs in text, comma-separated.
func lineNumbers(text string, locs [][]int) string {
	var ns []string
	for _, l := range locs {
		ns = append(ns, fmt.Sprint(strings.Count(text[:l[0]], "\n")+1))
	}
	return strings.Join(ns, ", ")
}

// lineDiff names the lines got adds to want and those it drops ("" when
// they have the same lines in the same order), each cut to 80 characters.
func lineDiff(want, got string) string {
	if want == got {
		return ""
	}
	count := func(s string) map[string]int {
		m := map[string]int{}
		for _, l := range strings.Split(s, "\n") {
			m[l]++
		}
		return m
	}
	w, g := count(want), count(got)
	var added, dropped []string
	for _, l := range strings.Split(got, "\n") {
		if w[l] > 0 {
			w[l]--
		} else if strings.TrimSpace(l) != "" {
			added = append(added, quoteLine(l))
		}
	}
	for _, l := range strings.Split(want, "\n") {
		if g[l] > 0 {
			g[l]--
		} else if strings.TrimSpace(l) != "" {
			dropped = append(dropped, quoteLine(l))
		}
	}
	var parts []string
	if len(added) > 0 {
		parts = append(parts, "added "+strings.Join(added, ", "))
	}
	if len(dropped) > 0 {
		parts = append(parts, "dropped "+strings.Join(dropped, ", "))
	}
	if len(parts) == 0 {
		return "the same lines in another order"
	}
	return strings.Join(parts, "; ")
}

func quoteLine(l string) string {
	if r := []rune(l); len(r) > 80 {
		l = string(r[:80]) + "…"
	}
	return fmt.Sprintf("%q", l)
}

// insertUnreleased puts entries at the top of text's ## Unreleased
// section, after the heading's blank line; without that heading it opens
// one above the first ## heading. ok is false with no ## heading at all.
func insertUnreleased(text string, entries []string) (string, bool) {
	loc := unreleasedRe.FindStringIndex(text)
	if loc == nil {
		// A branch that was published has no ## Unreleased: open one above
		// the newest release's heading.
		at := regexp.MustCompile(`(?m)^## `).FindStringIndex(text)
		if at == nil {
			return text, false
		}
		if len(entries) == 0 {
			return text, true
		}
		return text[:at[0]] + "## Unreleased\n\n" + strings.Join(entries, "\n") + "\n\n" + text[at[0]:], true
	}
	if len(entries) == 0 {
		return text, true
	}
	pos := loc[1]
	for pos < len(text) && (text[pos] == '\n' || text[pos] == '\r') {
		pos++
	}
	add := strings.Join(entries, "\n") + "\n"
	if pos >= len(text) || strings.HasPrefix(text[pos:], "## ") {
		add += "\n"
	}
	return text[:loc[1]] + "\n\n" + add + text[pos:], true
}

var unreleasedRe = regexp.MustCompile(`(?mi)^##[ \t]+\[?unreleased\]?[ \t]*$`)

// renameUnreleased replaces the ## Unreleased heading with heading; ok is
// false without one.
func renameUnreleased(text, heading string) (string, bool) {
	loc := unreleasedRe.FindStringIndex(text)
	if loc == nil {
		return text, false
	}
	return text[:loc[0]] + heading + text[loc[1]:], true
}

// section is the lines of the "## <prefix>…" section of text (the heading
// included), and where it starts and ends.
func section(text string, match func(heading string) bool) (start, end int, ok bool) {
	ls := strings.SplitAfter(text, "\n")
	pos := 0
	start = -1
	for _, l := range ls {
		if strings.HasPrefix(l, "## ") {
			if start >= 0 {
				return start, pos, true
			}
			if match(strings.TrimSpace(l)) {
				start = pos
			}
		}
		pos += len(l)
	}
	if start >= 0 {
		return start, len(text), true
	}
	return 0, 0, false
}

// moveReleasedLines puts the branch's "## <cut> — date" section into main's
// changelog below ## Unreleased, and drops its lines from main's Unreleased
// (entries landed after the cut stay). It commits only the changelog.
func moveReleasedLines(root, worktree, changelog, cut string) (bool, error) {
	branchText, err := os.ReadFile(filepath.Join(worktree, changelog))
	if err != nil {
		return false, err
	}
	bs, be, ok := section(string(branchText), func(h string) bool { return strings.HasPrefix(h, "## "+cut+" ") || h == "## "+cut })
	if !ok {
		return false, nil
	}
	released := string(branchText[bs:be])
	mainPath := filepath.Join(root, changelog)
	mainData, err := os.ReadFile(mainPath)
	if err != nil {
		return false, err
	}
	mainText := string(mainData)
	if _, _, has := section(mainText, func(h string) bool { return strings.HasPrefix(h, "## "+cut+" ") }); has {
		return false, nil
	}
	us, ue, ok := section(mainText, func(h string) bool { return unreleasedRe.MatchString(h) })
	if !ok {
		return false, nil
	}
	drop := map[string]bool{}
	for _, l := range strings.Split(released, "\n")[1:] {
		if strings.TrimSpace(l) != "" {
			drop[l] = true
		}
	}
	var kept []string
	for _, l := range strings.Split(strings.TrimRight(mainText[us:ue], "\n"), "\n") {
		if !drop[l] {
			kept = append(kept, l)
		}
	}
	unreleased := strings.TrimRight(strings.Join(kept, "\n"), "\n") + "\n\n"
	newText := mainText[:us] + unreleased + strings.TrimRight(released, "\n") + "\n\n" + strings.TrimLeft(mainText[ue:], "\n")
	if err := os.WriteFile(mainPath, []byte(newText), 0o644); err != nil {
		return false, err
	}
	if _, err := git(root, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "docs(changelog): "+cut+" is published", "--", changelog); err != nil {
		return false, err
	}
	return true, nil
}

// PatchChangelogMissing is the one-line refusal for cutting patch cut when
// branch's changelog has no ## <cut> heading and nothing under ## Unreleased:
// publish would refuse that candidate (the Waiting for release card's patch
// changelog check), so a cut and its release check would be wasted. Empty
// when the changelog is unset, missing on the branch, or has either.
func PatchChangelogMissing(root, branch, changelog, cut string) string {
	text, ok := branchChangelog(root, branch, changelog)
	if !ok || len(unreleasedEntries(text)) > 0 {
		return ""
	}
	if regexp.MustCompile(`(?m)^##[ \t]+` + regexp.QuoteMeta(cut) + `([ \t]|$)`).MatchString(text) {
		return ""
	}
	return fmt.Sprintf("%s has no ## %s heading and nothing under ## Unreleased in %s, so publish would refuse it: pick a commit with its changelog line (issue-cli release pick <sha>), or add the line on main and pick that commit", branch, cut, changelog)
}

// unreleasedEmpty is whether branch's changelog exists and has nothing
// under ## Unreleased (or no ## Unreleased at all, as after a publish).
func unreleasedEmpty(root, branch, changelog string) bool {
	text, ok := branchChangelog(root, branch, changelog)
	return ok && len(unreleasedEntries(text)) == 0
}

// branchChangelog is changelog's text on branch; ok is false when the
// changelog is unset or not on the branch.
func branchChangelog(root, branch, changelog string) (string, bool) {
	if changelog == "" {
		return "", false
	}
	text, err := git(root, "show", branch+":"+changelog)
	if err != nil {
		return "", false
	}
	return text + "\n", true
}
