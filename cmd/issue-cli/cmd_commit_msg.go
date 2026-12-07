package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/privacy"
	"github.com/kacperwerema/dark-factory/internal/proof"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

const commitMsgUsage = `Usage:
  issue-cli workflow commit-msg <message-file>   # git's commit-msg hook runs it
  issue-cli workflow commit-msg --install        # write the hook (make hooks)

Checks every Catalog: and Proves: line of a commit message with the parsers
catalog-check and the proof check use, before the commit exists, and refuses
it with the fix when a line marks or links nothing:
  Catalog: n/a <id>[,<id>...] <why>     an entry id right after n/a, no colon
                                        after it, an id the catalog has
  Catalog: <id>[,<id>...] [<why>]       entries this change bumps: each one's
                                        version: in the working tree newer
                                        than the changelog's last release
  Proves: AC1[, AC2] [TestName ...]     test names only: no <slug>#AC1, no
                                        package path, no playtest step (steps
                                        prove through proves: in their session)
A Catalog: n/a line recorded with issue-cli workflow catalog-na goes into
an accepted message, and the record is dropped; the hook script adds it
itself when the issue-cli it runs is older than catalog-na. The lines the
hook adds (Catalog:, Refs:) go at the top of the trailer block, above
Co-Authored-By, and never into a message that holds them already, in any
paragraph (an --amend, a pasted line).
It refuses a commit whose staged lines hold a key, or that adds or changes
an env file (.env, .env.*; .env.example passes): file:line and the kind,
never the value (docs/departments.md#secrets).
In a dark-factory checkout it also warns, never refuses, when a staged line
or the message holds what make leak-check refuses (a name from the
private-names list, a real home or scratchpad path): file:line and the
stand-in to use.
On a work/<slug> branch whose workflow runs commits_reference_issue, an
accepted message gets a note with the Refs: <slug> line until one commit on
the branch references the issue. In a session dispatched for that issue
(ISSUE_VIEWER_ISSUE_SLUG) the hook adds the line to the message itself
instead, and says so, on every commit without one, not only the first:
release pick <slug> finds an issue's commits by it. A merge commit is left
as it is.
In a checkout with make guard-check (scripts/guard-check.sh), a branch's
first commit that touches cmd/ or internal/ gets a note to run it now,
and a commit gets a note for each file a guard test wants changed with
a staged one: a department template file and its pin in
internal/depttemplate/testdata/current.sha256, a docs/patterns/playtest
guide and its generated copy (go generate ./cmd/issue-cli/...), a
workflow template's stamp and a catalog entry at that version.
--install writes the repository's commit-msg hook (core.hooksPath, else the
common .git/hooks every worktree shares); an existing hook is kept as
commit-msg.local and runs first.`

// commitMsgMarker tells our commit-msg hook from someone else's.
const commitMsgMarker = "# issue-cli commit-msg check"

// commitMsgAddsNA is in a hook that adds a recorded Catalog: n/a line
// itself when the issue-cli it runs didn't (one older than catalog-na):
// catalog-na checks for it before promising the next commit gets the line.
const commitMsgAddsNA = "add_recorded_na"

const commitMsgScript = `#!/bin/sh
` + commitMsgMarker + ` (issue-cli workflow commit-msg --install, or make hooks)
here=$(dirname "$0")
# A Catalog: n/a line issue-cli workflow catalog-na recorded, and the
# issue-cli below didn't add (one older than catalog-na, or none on PATH),
# goes into the message here, and the record is dropped.
` + commitMsgAddsNA + `() {
	na=$(git rev-parse --git-path ` + catalogNAFile + ` 2>/dev/null) || return 0
	[ -s "$na" ] || return 0
	v=$(sed -n '1p' "$na")
	[ -n "$v" ] || return 0
	# Not again when the message holds it (an --amend, a pasted line), in
	# any paragraph; else at the top of the trailer block, above
	# Co-Authored-By.
	if grep -qixF "Catalog: $v" "$1"; then
		rm -f "$na"
		return 0
	fi
	git interpret-trailers --in-place --where start --if-exists addIfDifferent --trailer "Catalog: $v" "$1" || return 0
	rm -f "$na"
	echo "note: added Catalog: $v to the message (recorded with issue-cli workflow catalog-na; the issue-cli on PATH didn't add it: make install)" >&2
}
if [ -x "$here/commit-msg.local" ]; then
	"$here/commit-msg.local" "$@" || exit $?
fi
if ! command -v issue-cli >/dev/null 2>&1; then
	echo "commit-msg: issue-cli is not on PATH: Catalog: and Proves: lines not checked" >&2
	` + commitMsgAddsNA + ` "$1"
	exit 0
fi
out=$(issue-cli workflow commit-msg "$1" 2>&1)
code=$?
case "$out" in
*"unknown workflow subcommand"*)
	echo "commit-msg: the installed issue-cli is older than this check (make install): Catalog: and Proves: lines not checked" >&2
	` + commitMsgAddsNA + ` "$1"
	exit 0 ;;
esac
[ -n "$out" ] && printf '%s\n' "$out" >&2
[ "$code" -eq 0 ] && ` + commitMsgAddsNA + ` "$1"
exit $code
`

func runCommitMsg(ctx *Context, args []string) error {
	fs := newFlagSet("workflow commit-msg", ctx)
	install := fs.Bool("install", false, "write the repository's commit-msg hook")
	if err := parseFlagsArgs(ctx, fs, args, func(fs *flag.FlagSet) error {
		if *install {
			return nil
		}
		return exactArgs(1, &usageError{msg: fmt.Sprintf("commit-msg takes the message file git passes\n\n%s", commitMsgUsage)})(fs)
	}); err != nil {
		return err
	}
	root, rootErr := catalogGit("", "rev-parse", "--show-toplevel")
	if *install {
		if rootErr != nil {
			return fmt.Errorf("commit-msg --install runs inside a git checkout: %w", rootErr)
		}
		path, kept, err := installCommitMsgHook(root)
		if err != nil {
			return err
		}
		fmt.Fprintf(ctx.Stdout, "✓ commit-msg check installed: %s\n", path)
		if kept {
			fmt.Fprintln(ctx.Stdout, "✓ The existing commit-msg hook is kept as commit-msg.local and runs first")
		}
		return nil
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	// Outside a dark-factory checkout the ids aren't checked; the forms are.
	var cat workflowupgrade.TrailerCatalog
	if rootErr == nil {
		cat = commitMsgCatalog(root)
	}
	msg := string(data)
	slug, noCriteria := "<slug>", false
	var prefixes []string // the issue's criteria id prefixes (AC when unknown)
	var issue *tracker.Issue
	var proj *tracker.Project
	branch := ""
	if rootErr == nil {
		if issue, proj, branch = commitMsgIssue(ctx, root); issue != nil {
			criteria := tracker.Criteria(issue.BodyRaw)
			slug, noCriteria = issue.Slug, len(criteria) == 0
			prefixes = proof.CriteriaPrefixes(criteria)
		}
	}
	if rootErr == nil {
		if refusal := stagedSecrets(root); refusal != "" {
			fmt.Fprintln(ctx.Stderr, refusal)
			return &exitCodeError{Code: 1}
		}
	}
	if cat.Versions != nil {
		warnStagedLeaks(ctx.Stderr, root, msg)
	}
	problems := commitMsgProblems(msg, cat, noCriteria, slug, prefixes...)
	if len(problems) == 0 {
		if rootErr == nil {
			if v := addRecordedNA(root, fs.Arg(0)); v != "" {
				fmt.Fprintf(ctx.Stderr, "note: added Catalog: %s to the message (recorded with issue-cli workflow catalog-na)\n", v)
			}
		}
		for _, n := range CommitMsgNotes(msg, slug, noCriteria, prefixes...) {
			fmt.Fprintf(ctx.Stderr, "note: %s\n", n)
		}
		if rootErr == nil {
			if n := guardCheckHint(root); n != "" {
				fmt.Fprintf(ctx.Stderr, "note: %s\n", n)
			}
			for _, n := range guardLimitNotes(root) {
				fmt.Fprintf(ctx.Stderr, "note: %s\n", n)
			}
			for _, n := range guardPairNotes(root) {
				fmt.Fprintf(ctx.Stderr, "note: %s\n", n)
			}
		}
		switch {
		case issue == nil:
		case needsRefsLine(root, proj, issue, msg):
			if addRefsLine(root, fs.Arg(0), issue.Slug) {
				fmt.Fprintf(ctx.Stderr, "note: added %s: %s to the message: no commit on %s referenced the issue yet, and the ship's commits_reference_issue wants one\n", proof.RefsKey, issue.Slug, branch)
			} else {
				fmt.Fprintf(ctx.Stderr, "note: %s\n", refsHint(branch, issue.Slug))
			}
		case !hasRefsLine(msg, issue.Slug) && addRefsLine(root, fs.Arg(0), issue.Slug):
			fmt.Fprintf(ctx.Stderr, "note: added %s: %s to the message: release pick %s finds the issue's commits by that line\n", proof.RefsKey, issue.Slug, issue.Slug)
		}
		return nil
	}
	printCommitMsgProblems(ctx.Stderr, problems)
	return &exitCodeError{Code: 1}
}

// commitMsgCatalog is the catalog as the working tree has it, the
// version a catalog-bump just wrote included, and the changelog's last
// release: a bare Catalog: <id> line is read against them. Versions is
// nil outside a dark-factory checkout; LastRelease is "" when the
// changelog has none, and then a bare id isn't asked to be bumped.
func commitMsgCatalog(root string) workflowupgrade.TrailerCatalog {
	versions, err := workflowupgrade.EntryVersions(repoAt(root))
	if err != nil {
		return workflowupgrade.TrailerCatalog{}
	}
	cat := workflowupgrade.TrailerCatalog{Versions: versions}
	if data, err := os.ReadFile(filepath.Join(root, workflowupgrade.ChangelogPath)); err == nil {
		cat.LastRelease, _ = workflowupgrade.LastRelease(data)
	}
	return cat
}

// stagedSecrets is the refusal for a key or an env file in the commit
// being made (privacy.ScanStagedSecrets), "" when there is none. It runs in
// every checkout with the hook: a commit is cheap to redo, a pushed key is
// not. A merge in progress (the other side's lines) and a git failure stay
// quiet; the pre-push guard still reads every pushed commit.
func stagedSecrets(root string) string {
	if privacy.Merging(root) {
		return ""
	}
	leaks, err := privacy.ScanStagedSecrets(root)
	if err != nil {
		return ""
	}
	if r := privacy.SecretRefusal("✗ commit refused", leaks); r != "" {
		return r + "\nYour message is in .git/COMMIT_EDITMSG."
	}
	return ""
}

// warnStagedLeaks prints what make leak-check would refuse in the lines
// this commit adds and in its message, with the stand-in to use. It only
// warns: the commit goes through whatever it finds, and a git failure or a
// merge in progress (the other side's lines) stays quiet. It runs in a
// dark-factory checkout only (the caller has its catalog), where the leak
// scan runs: a private project's own repo names itself all the time.
func warnStagedLeaks(w io.Writer, root, msg string) {
	if privacy.Merging(root) {
		return
	}
	names, _ := privacy.PrivateNames()
	leaks, err := privacy.ScanStaged(root, names)
	if err != nil {
		return
	}
	leaks = append(leaks, privacy.ScanMessage(msg, "commit message", names)...)
	if warn := privacy.LeakWarning(leaks); warn != "" {
		fmt.Fprintln(w, warn)
	}
}

// needsRefsLine reports whether the ship would still want a commit that
// references the issue: the workflow runs commits_reference_issue, msg
// doesn't reference it, and no commit on the branch does. The rule's own
// reading (proof.Reference) decides. A git failure stays quiet: this is a
// hint, and the rule still runs at the ship.
func needsRefsLine(root string, proj *tracker.Project, issue *tracker.Issue, msg string) bool {
	if !proj.LoadWorkflowForIssue(issue).RequiresCommitReference() {
		return false
	}
	if proof.MessageReferences(stripCommitComments(msg), issue.Slug) {
		return false
	}
	sha, _, err := proof.Reference(root, issue)
	return err == nil && sha == ""
}

// hasRefsLine reports whether msg (git's comment lines left out) has a
// Refs: line naming slug, in any paragraph: what release pick <slug> reads
// (privacy.UnpickedIssues). A subject naming the slug is enough for the
// ship's rule, not for the pick.
func hasRefsLine(msg, slug string) bool {
	for _, v := range proof.MessageLines(stripCommitComments(msg), proof.RefsKey) {
		if strings.TrimSpace(v) == slug {
			return true
		}
	}
	return false
}

// addRefsLine writes the Refs: <slug> trailer into the message file
// itself when the session was dispatched for this very issue
// (ISSUE_VIEWER_ISSUE_SLUG) and no merge is under way: the worker then
// never amends a commit whose sha a tests: comment may already name.
// addTrailerLine places it: at the top of the trailer block, above
// Co-Authored-By, comment lines and the scissors line. Any failure reports
// false, and the caller falls back to the note: the commit is never blocked.
func addRefsLine(root, file, slug string) bool {
	session := strings.TrimSpace(os.Getenv("ISSUE_VIEWER_ISSUE_SLUG"))
	if session == "" || !strings.EqualFold(session, slug) {
		return false
	}
	if _, err := catalogGit(root, "rev-parse", "-q", "--verify", "MERGE_HEAD"); err == nil {
		return false
	}
	added, err := addTrailerLine(root, file, proof.RefsKey, slug)
	return err == nil && added
}

// guardCheckHint names make guard-check on a branch's first commit that
// touches cmd/ or internal/, in a checkout that has the step
// (scripts/guard-check.sh): the guard tests teach their rules in seconds
// there, not first at make validate. Nothing on main itself, a detached
// HEAD, a merge, a branch with no main to count from, or a branch whose
// earlier commits already touched that code.
func guardCheckHint(root string) string {
	if _, err := os.Stat(filepath.Join(root, "scripts", "guard-check.sh")); err != nil {
		return ""
	}
	branch, err := catalogGit(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || branch == "HEAD" || branch == "main" || branch == "master" {
		return ""
	}
	if _, err := catalogGit(root, "rev-parse", "-q", "--verify", "MERGE_HEAD"); err == nil {
		return ""
	}
	if staged, err := catalogGit(root, "diff", "--cached", "--name-only", "--", "cmd", "internal"); err != nil || staged == "" {
		return ""
	}
	base := ""
	for _, ref := range []string{"main", "origin/main"} {
		if _, err := catalogGit(root, "rev-parse", "-q", "--verify", ref+"^{commit}"); err == nil {
			base = ref
			break
		}
	}
	if base == "" {
		return ""
	}
	if earlier, err := catalogGit(root, "rev-list", "-1", base+"..HEAD", "--", "cmd", "internal"); err != nil || earlier != "" {
		return ""
	}
	return "the first commit on " + branch + " that touches cmd/ or internal/: run `make guard-check` now (the guard tests alone, about 10 s; each failure names its rule and its docs/testing.md line), not first at make validate"
}

// refsHint gives the line to add. Amending is safe here: the commit was
// made a moment ago, so no Proves: link pins its sha yet.
func refsHint(branch, slug string) string {
	return fmt.Sprintf("no commit on %s references the issue yet. Add this line to the message (git commit --amend now, or your next commit) and the ship needs no empty commit:\n    %s: %s", branch, proof.RefsKey, slug)
}

// commitMsgIssue is the issue whose branch is checked out at root, its
// project and the branch; nil when no configured project has an issue on
// it. The branch is the issue's when it is work/<slug>, else (a project
// without worktree: true lets workers branch as they like) when it is the
// one issue's branch: field, the one issue whose slug it ends in
// (checks.BranchNamesSlug), or the one slug root's HANDOFF.md names.
func commitMsgIssue(ctx *Context, root string) (*tracker.Issue, *tracker.Project, string) {
	branch, err := catalogGit(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || branch == "" || branch == "HEAD" {
		return nil, nil, ""
	}
	if main, err := tracker.MainBranch(root); err == nil && main == branch {
		return nil, nil, ""
	}
	projects := ctx.AllProjects
	if ctx.Project != nil {
		projects = append([]tracker.Project{*ctx.Project}, projects...)
	}
	type loaded struct {
		p      *tracker.Project
		issues []*tracker.Issue
	}
	var all []loaded
	seen := map[string]bool{}
	for i := range projects {
		p := &projects[i]
		if p.IssueDir == "" || seen[p.IssueDir] {
			continue
		}
		seen[p.IssueDir] = true
		issues, err := tracker.LoadIssues(p.IssueDir)
		if err != nil {
			continue
		}
		all = append(all, loaded{p, issues})
	}
	if slug, ok := strings.CutPrefix(branch, "work/"); ok && slug != "" {
		for _, l := range all {
			if issue := tracker.FindIssue(l.issues, slug); issue != nil {
				return issue, l.p, branch
			}
		}
	}
	// One rule at a time, each over every project: a match counts only
	// when it is the only one.
	rules := []func(*tracker.Issue) bool{
		func(i *tracker.Issue) bool { return i.Field(checks.BranchField) == branch },
		func(i *tracker.Issue) bool { return checks.BranchNamesSlug(branch, i.Slug) },
	}
	for _, match := range rules {
		var hit *tracker.Issue
		var hitProj *tracker.Project
		n := 0
		for _, l := range all {
			for _, issue := range l.issues {
				if match(issue) {
					hit, hitProj = issue, l.p
					n++
				}
			}
		}
		if n == 1 {
			return hit, hitProj, branch
		}
		if n > 1 {
			return nil, nil, ""
		}
	}
	var slugs []string
	for _, l := range all {
		for _, issue := range l.issues {
			slugs = append(slugs, issue.Slug)
		}
	}
	if slug := checks.HandoffSlug(root, slugs); slug != "" {
		for _, l := range all {
			if issue := tracker.FindIssue(l.issues, slug); issue != nil {
				return issue, l.p, branch
			}
		}
	}
	return nil, nil, ""
}

// CommitMsgNotes is what an accepted message's Proves: lines still leave
// to do: a criterion linked to a test stays unproven until prove --run
// posts the tests: report; on an issue with no acceptance criteria
// (noCriteria) the line isn't needed at all. prefixes are the issue's
// criteria id prefixes (proof.CriteriaPrefixes; AC when none is given).
func CommitMsgNotes(msg, slug string, noCriteria bool, prefixes ...string) []string {
	lines := proof.MessageLines(stripCommitComments(msg), "Proves")
	if len(lines) == 0 {
		return nil
	}
	if noCriteria {
		return []string{strings.TrimPrefix(noProvesNeeded(slug), "note: ")}
	}
	var out []string
	for _, v := range lines {
		ids, tests := proof.ProvesParts(v, prefixes...)
		if len(tests) == 0 {
			continue // Proves: AC1 alone: the commit is the proof
		}
		runs := strings.Join(tests, ", ")
		if title, ok := proof.UnquotedTitle(v, prefixes...); ok && len(ids) > 0 {
			// Collect reads it whole when a test file has the title.
			runs = strconv.Quote(title)
			out = append(out, fmt.Sprintf("Proves: %s reads as the one test %s when a test file has that title, else as %d one-word tests: quote it to be sure (Proves: %s %s)", v, runs, len(tests), strings.Join(ids, ", "), runs))
		}
		for _, id := range ids {
			out = append(out, fmt.Sprintf("%s stays unproven until `issue-cli prove %s --run` runs %s and posts a tests: comment", id, slug, runs))
		}
	}
	return out
}

// noProvesNeeded says a Proves: line has nothing to link on an issue with
// no ## Acceptance criteria.
func noProvesNeeded(slug string) string {
	return fmt.Sprintf("note: %s has no ## Acceptance criteria: no Proves: line is needed here (drop it; box ids such as B1, I1 or TP1 are ticked with issue-cli check %s <id>)", slug, slug)
}

// CommitMsgProblems lists every Catalog: and Proves: line of msg (a commit
// message as git hands it to the hook) that marks or links nothing, each
// as `<the line>: <what is wrong and the fix>`.
func CommitMsgProblems(msg string, cat workflowupgrade.TrailerCatalog) []string {
	return commitMsgProblems(msg, cat, false, "")
}

// commitMsgProblems is CommitMsgProblems for the issue slug. On an issue
// with no acceptance criteria (noCriteria) a refused Proves: line's only
// problem is that it exists: its one fix is noProvesNeeded, and the
// per-word hints (a step id's proves: [AC1] on step ...) would name
// criteria and steps the issue doesn't have.
func commitMsgProblems(msg string, cat workflowupgrade.TrailerCatalog, noCriteria bool, slug string, prefixes ...string) []string {
	msg = stripCommitComments(msg)
	var out []string
	var trailers []workflowupgrade.Trailer
	for _, v := range proof.MessageLines(msg, "Catalog") {
		trailers = append(trailers, workflowupgrade.Trailer{Value: v})
	}
	for _, b := range workflowupgrade.CheckTrailers(trailers, cat) {
		out = append(out, fmt.Sprintf("Catalog: %s\n    → %s", b.Value, b.Problem))
	}
	for _, v := range proof.MessageLines(msg, "Proves") {
		problems := proof.CheckProves(v, prefixes...)
		if noCriteria && len(problems) > 0 {
			out = append(out, fmt.Sprintf("Proves: %s\n    → %s", v, strings.TrimPrefix(noProvesNeeded(slug), "note: ")))
			continue
		}
		for _, p := range problems {
			out = append(out, fmt.Sprintf("Proves: %s\n    → %s", v, p))
		}
	}
	return out
}

// stripCommitComments drops what git strips from the message after the
// hook: lines starting with # and everything below the scissors line.
func stripCommitComments(msg string) string {
	var keep []string
	for _, l := range strings.Split(msg, "\n") {
		if strings.HasPrefix(l, "# ") && strings.Contains(l, ">8") {
			break
		}
		if strings.HasPrefix(l, "#") {
			continue
		}
		keep = append(keep, l)
	}
	return strings.Join(keep, "\n")
}

func printCommitMsgProblems(w io.Writer, problems []string) {
	fmt.Fprintf(w, "✗ commit refused: %d Catalog:/Proves: line(s) would mark or link nothing\n", len(problems))
	for _, p := range problems {
		fmt.Fprintf(w, "✗ %s\n", p)
	}
	fmt.Fprintln(w, "Fix the message and commit again (your message is in .git/COMMIT_EDITMSG). Forms: issue-cli help workflow, commit-msg.")
}

// installCommitMsgHook writes the check as root's commit-msg hook, keeping
// a hook that isn't ours as commit-msg.local.
func installCommitMsgHook(root string) (path string, kept bool, err error) {
	dir, err := privacy.HooksDir(root)
	if err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false, err
	}
	path = filepath.Join(dir, "commit-msg")
	if data, rerr := os.ReadFile(path); rerr == nil && !strings.Contains(string(data), commitMsgMarker) {
		local := filepath.Join(dir, "commit-msg.local")
		if _, serr := os.Stat(local); serr == nil {
			return "", false, fmt.Errorf("%s exists and is not the commit-msg check, and %s is taken too: merge them by hand", path, local)
		}
		if err := os.Rename(path, local); err != nil {
			return "", false, err
		}
		kept = true
	} else if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		return "", false, rerr
	}
	return path, kept, os.WriteFile(path, []byte(commitMsgScript), 0o755)
}
