package privacy

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/gitdir"
)

// Cherry sets: which main commits a release branch already has, which
// issues' commits are still unpicked, refs by slug and foreign commits.

// cherryNew is the commits of ref, oldest first, that branch has no
// equivalent of: git cherry's + lines, less those a commit on branch names
// in its "(cherry picked from commit <sha>)" line. A pick rewrites the
// changelog hunk (the branch keeps only its own ## Unreleased lines), so its
// patch id differs and git cherry alone counts it as missing.
func cherryNew(root, branch, ref string) ([]string, error) {
	out, err := git(root, "cherry", branch, ref)
	if err != nil {
		return nil, err
	}
	var mine []string
	for _, l := range lines(out) {
		if sha, ok := strings.CutPrefix(l, "+ "); ok {
			mine = append(mine, sha)
		}
	}
	if len(mine) == 0 {
		return mine, nil
	}
	picked, err := PickedFrom(root, branch)
	if err != nil {
		return nil, err
	}
	kept := mine[:0]
	for _, sha := range mine {
		if !picked[sha] {
			kept = append(kept, sha)
		}
	}
	return kept, nil
}

// Unpicked is the commits of ref, oldest first, that the release branch has
// neither by patch nor by a cherry-pick -x line naming them.
func Unpicked(root, branch, ref string) ([]string, error) {
	return cherryNew(root, branch, ref)
}

// pickedFromRe is the line git cherry-pick -x writes.
var pickedFromRe = regexp.MustCompile(`(?m)^\(cherry picked from commit ([0-9a-f]{40})\)\s*$`)

// PickedFrom is the full commit ids that branch's commits name in a
// "(cherry picked from commit <sha>)" line: what release pick put there.
func PickedFrom(root, branch string) (map[string]bool, error) {
	out, err := git(root, "log", "-E", "--grep=^\\(cherry picked from commit [0-9a-f]{40}\\)", "--format=%B%x00", branch)
	if err != nil {
		return nil, err
	}
	picked := map[string]bool{}
	for _, m := range pickedFromRe.FindAllStringSubmatch(out, -1) {
		picked[m[1]] = true
	}
	return picked, nil
}

// UnpickedIssues is, for each slug that names an issue, its commits that
// branch lacks (cherryNew), oldest first. Once it landed, an issue's
// commits are the non-merge commits on mainBranch whose message has a
// Refs: line naming exactly the slug, in any paragraph (agents put it
// before Co-Authored-By, where git's %(trailers) never looks). Before, they
// are the non-merge commits of mainBranch..work/<slug>: the other issues'
// commits a main merge put on work/<slug> are on mainBranch, so they never
// count. Commits that change only guided check
// scripts (checks.Dir: the script and its drop before the merge) are left
// out. A slug with neither is left out; one with nothing to pick maps to
// an empty list.
func UnpickedIssues(root, branch, mainBranch string, slugs []string) (map[string][]string, error) {
	byRefs, err := refsBySlug(root, mainBranch)
	if err != nil {
		return nil, err
	}
	var lacking map[string]bool
	res := map[string][]string{}
	for _, slug := range slugs {
		refs, from := byRefs[slug], mainBranch
		if len(refs) == 0 {
			ref := "work/" + slug
			if _, err := git(root, "rev-parse", "-q", "--verify", "refs/heads/"+ref); err != nil {
				continue
			}
			out, err := git(root, "rev-list", "--reverse", "--no-merges", mainBranch+".."+ref)
			if err != nil {
				return nil, err
			}
			refs, from = lines(out), ref
		}
		var have map[string]bool
		if from == mainBranch {
			if lacking == nil {
				if lacking, err = cherrySet(root, branch, mainBranch); err != nil {
					return nil, err
				}
			}
			have = lacking
		} else if have, err = cherrySet(root, branch, from); err != nil {
			return nil, err
		}
		mine := []string{}
		for _, s := range refs {
			if have[s] && !onlyCheckScripts(root, s) {
				mine = append(mine, s)
			}
		}
		res[slug] = mine
	}
	return res, nil
}

// cherrySet is cherryNew as a set.
func cherrySet(root, branch, ref string) (map[string]bool, error) {
	shas, err := cherryNew(root, branch, ref)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, s := range shas {
		set[s] = true
	}
	return set, nil
}

// refsBySlug is, by the values of their Refs: lines (any paragraph), the
// non-merge commits in rev (a branch or a range), oldest first.
func refsBySlug(root, rev string) (map[string][]string, error) {
	out, err := git(root, "log", "-z", "--reverse", "--no-merges", "--format=%H%n%B", rev)
	if err != nil {
		return nil, err
	}
	res := map[string][]string{}
	for _, rec := range strings.Split(out, "\x00") {
		sha, msg, _ := strings.Cut(strings.TrimSpace(rec), "\n")
		if sha == "" {
			continue
		}
		seen := map[string]bool{}
		for _, v := range refsLines(msg) {
			if !seen[v] {
				seen[v] = true
				res[v] = append(res[v], sha)
			}
		}
	}
	return res, nil
}

// refsLines is the values of the Refs: lines in a commit message's body
// (the subject left out), in any paragraph.
func refsLines(msg string) []string {
	var out []string
	ls := strings.Split(msg, "\n")
	for _, l := range ls[min(1, len(ls)):] {
		k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
		if ok && strings.EqualFold(k, "Refs") {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

// onlyCheckScripts is whether sha changes nothing outside checks.Dir: a
// guided check script, or its drop before the merge.
func onlyCheckScripts(root, sha string) bool {
	files, err := git(root, "diff-tree", "--no-commit-id", "--name-only", "-r", "--root", sha)
	if err != nil || strings.TrimSpace(files) == "" {
		return false
	}
	for _, f := range lines(files) {
		if !strings.HasPrefix(f, checks.Dir+"/") {
			return false
		}
	}
	return true
}

// foreignCommits is those of shas that are not slug's own: a merge, a
// commit with no Refs: line naming slug, or (no Refs: line, but on
// work/<slug>) one mainBranch has: a main merge brought it.
func foreignCommits(root, mainBranch, slug string, shas []string) []string {
	var extras []string
	for _, s := range shas {
		msg, err := git(root, "log", "-1", "--format=%B", s)
		parents, perr := git(root, "rev-list", "--parents", "-n", "1", s)
		mine := err == nil && perr == nil && len(strings.Fields(parents)) == 2
		if mine && !slices.Contains(refsLines(msg), slug) {
			_, onMain := git(root, "merge-base", "--is-ancestor", s, mainBranch)
			_, onWork := git(root, "merge-base", "--is-ancestor", s, "refs/heads/work/"+slug)
			mine = onMain != nil && onWork == nil
		}
		if !mine {
			extras = append(extras, s)
		}
	}
	return extras
}

// refuseForeign is the error when shas, picked for slug, hold commits that
// are not slug's own (foreignCommits), naming each with its subject.
func refuseForeign(root, mainBranch, slug string, shas []string) error {
	extras := foreignCommits(root, mainBranch, slug, shas)
	if len(extras) == 0 {
		return nil
	}
	var named []string
	for _, s := range extras {
		subj, _ := git(root, "log", "-1", "--format=%s", s)
		named = append(named, fmt.Sprintf("  %s %s", gitdir.ShortSHA(s), subj))
	}
	return fmt.Errorf("%d of the %d commits found for %s are not its own (a merge, or a commit on %s without a Refs: %s line): nothing picked.\n%s\nPick its own commits by sha (issue-cli release pick <sha>...)", len(extras), len(shas), slug, mainBranch, slug, strings.Join(named, "\n"))
}

// LackedFix is the commits of slug's landed fix that rev (a build's commit)
// lacks, oldest first (none when main has no such commit): its commits on
// mainBranch by Refs: line (refsBySlug) that change what a build compiles in
// (changesBuild), less those rev has (Lacked). Unlike UnpickedIssues it never
// reads work/<slug>: a commit that has not landed fixes nothing yet.
func LackedFix(root, rev, mainBranch, slug string) ([]string, error) {
	refs, err := refsBySlug(root, mainBranch)
	if err != nil {
		return nil, err
	}
	var fix []string
	for _, sha := range refs[slug] {
		if changesBuild(root, sha) {
			fix = append(fix, sha)
		}
	}
	if len(fix) == 0 {
		return nil, nil
	}
	return Lacked(root, rev, mainBranch, fix)
}

// Lacked is those of shas, full ids of commits of ref, that rev (a build's
// commit) lacks: has neither by SHA, by patch nor by a cherry-pick -x line
// (cherryNew). A merge has no patch, so rev has it by SHA or -x line only. It
// is the one answer to whether a build holds a fix.
func Lacked(root, rev, ref string, shas []string) ([]string, error) {
	lacks, err := cherrySet(root, rev, ref)
	if err != nil {
		return nil, err
	}
	// git cherry leaves merges out.
	out, err := git(root, "rev-list", "--merges", rev+".."+ref)
	if err != nil {
		return nil, err
	}
	var picked map[string]bool
	for _, m := range lines(out) {
		if !slices.Contains(shas, m) {
			continue
		}
		if picked == nil {
			if picked, err = PickedFrom(root, rev); err != nil {
				return nil, err
			}
		}
		lacks[m] = !picked[m]
	}
	var lacked []string
	for _, sha := range shas {
		if lacks[sha] {
			lacked = append(lacked, sha)
		}
	}
	return lacked, nil
}

// changesBuild is whether sha changes what the engine's binaries are built
// from: a file under cmd/ or internal/ (code or an embedded one) or the
// module files, other than tests, testdata and the changelog.
func changesBuild(root, sha string) bool {
	files, err := git(root, "diff-tree", "--no-commit-id", "--name-only", "-r", "--root", sha)
	if err != nil {
		return false
	}
	for _, f := range lines(files) {
		switch {
		case f == "go.mod" || f == "go.sum":
			return true
		case !strings.HasPrefix(f, "cmd/") && !strings.HasPrefix(f, "internal/"):
		case strings.HasSuffix(f, "_test.go"), strings.Contains(f, "/testdata/"), strings.HasSuffix(f, "/CHANGELOG.md"):
		default:
			return true
		}
	}
	return false
}
