package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/proof"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

const catalogCheckUsage = `Usage:
  issue-cli workflow catalog-check [--base main]   # in the dark-factory repo; make validate runs it

For issue-cli developers: when a work branch changes the code behind a
catalog feature (its sources: in cmd/issue-cli/templates/workflow-features/<id>.yaml)
or a bundled template (other than its features: record), the entry's version: (or the template's stamp) must
be newer than the last release in cmd/issue-cli/CHANGELOG.md, so projects
that have the feature get an update proposal. When nothing a project adopts
changed (a refactor, a fix), mark it on a branch commit instead:
  Catalog: n/a <id>[,<id>...] <why>
The line counts in any paragraph of the message, merge commits included,
and only once it is committed: a line in a message you haven't committed
yet reads as missing here. Before the commit, record it with
issue-cli workflow catalog-na <id>[,<id>...] <why>: it counts while the
change is uncommitted, and the commit-msg hook writes it into the commit.
An entry the branch bumps, or one already past the last release on the
base (✓ already at the next release), needs no line; Catalog: <id> naming it is read
too, and fails when the entry isn't bumped. One without an entry id, or naming an entry the catalog lacks, fails the
check. Files the branch has only because it merged main aren't asked about.
On a release/vX.Y branch only the commits after its newest vX.Y.Z or
vX.Y.Z-rc.N tag are read: the tagged ones are published and were checked.
It also checks the catalog itself at the head, each failure with its fix:
every entry's category and sources (a bare folder wants <folder>/**,
@prompt stands alone), and every bundled template's features: record in
catalog order (by category, then id; issue-cli workflow scan --template
<name> rewrites it).
Run it while the work is in progress: it checks uncommitted changes too.`

// runCatalogCheck compares the branch with its merge-base and fails when a
// touched catalog entry or template wasn't bumped (or marked n/a).
func runCatalogCheck(ctx *Context, args []string) error {
	fs := newFlagSet("workflow catalog-check", ctx)
	base := fs.String("base", "main", "branch the work branch merges into")
	if err := parseFlags(ctx, fs, args); err != nil {
		return err
	}
	root, err := catalogGit("", "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("catalog-check runs inside a git checkout of issue-viewer: %w", err)
	}
	if fi, err := os.Stat(filepath.Join(root, workflowupgrade.CatalogPath)); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s not found: catalog-check runs in the dark-factory repository\n\n%s", workflowupgrade.CatalogPath, catalogCheckUsage)
	}
	mergeBase, err := catalogGit(root, "merge-base", *base, "HEAD")
	if err != nil {
		fmt.Fprintf(ctx.Stdout, "catalog-check skipped: no merge-base with %s\n", *base)
		return nil
	}
	// The checked-out branch decides, not HEAD == merge-base: a work branch
	// with no commits yet still has its uncommitted changes checked.
	branch, _ := catalogGit(root, "symbolic-ref", "--short", "-q", "HEAD")
	head, _ := catalogGit(root, "rev-parse", "HEAD")
	if branch == *base || (branch == "" && head == mergeBase) {
		fmt.Fprintf(ctx.Stdout, "catalog-check skipped: not a work branch (HEAD is %s)\n", *base)
		return nil
	}
	from := mergeBase
	if tag, sha := catalogReleaseTag(root, branch); tag != "" {
		fmt.Fprintf(ctx.Stdout, "catalog-check on %s: reading the commits since %s\n", branch, tag)
		from = sha
	}

	changed, err := catalogChangedFiles(root, from)
	if err != nil {
		return err
	}
	changed = catalogOwnChanges(root, *base, changed)
	trailers, err := catalogTrailers(root, from)
	if err != nil {
		return err
	}
	recorded, counted := catalogRecordedTrailer(root)
	if counted {
		trailers = append(trailers, recorded)
	}
	changelog, err := os.ReadFile(filepath.Join(root, workflowupgrade.ChangelogPath))
	if err != nil {
		return err
	}
	last, ok := workflowupgrade.LastRelease(changelog)
	if !ok {
		return fmt.Errorf("no `## vX.Y.Z` release heading in %s", workflowupgrade.ChangelogPath)
	}
	var rep *workflowupgrade.CheckReport
	if len(changed) == 0 && len(trailers) == 0 && recorded.Value == "" {
		// Nothing of the branch's own and no Catalog: line to read: no entry
		// or template can be touched, so the catalog isn't parsed. The head's
		// catalog is the base's here, checked when that was a branch.
		rep = workflowupgrade.EmptyReport(last)
	} else {
		rep, err = catalogCheckBranch(root, from, changed, trailers, last)
	}
	if err != nil {
		return err
	}
	if ctx.JSONOutput {
		if err := writeJSON(ctx.Stdout, rep); err != nil {
			return err
		}
	} else {
		printCatalogCheck(ctx.Stdout, rep)
		printCatalogRecorded(ctx.Stdout, recorded, counted)
	}
	if !rep.OK() {
		ctx.red = catalogRedNames(rep)
		return fmt.Errorf("catalog-check: bump the entries above or mark them n/a (%s, which counts once committed, or before with issue-cli workflow catalog-na), and fix each catalog problem as it says", workflowupgrade.TrailerForm)
	}
	return nil
}

// catalogCheckBranch runs the full check: the catalog parsed at the head,
// each changed file against every entry's sources, and the catalog's own
// problems.
func catalogCheckBranch(root, from string, changed []string, trailers []workflowupgrade.Trailer, last string) (*workflowupgrade.CheckReport, error) {
	return workflowupgrade.CheckBranch(workflowupgrade.Branch{
		Changed: changed,
		Base:    catalogBaseReader(root, from),
		Head:    repoAt(root).Read,
		HeadDir: repoAt(root).Dir,
		HeadFiles: func() []string {
			out, err := catalogGit(root, "ls-files", "--cached", "--others", "--exclude-standard")
			if err != nil {
				return nil
			}
			return strings.Split(out, "\n")
		},
		Trailers: trailers,
	}, last)
}

// catalogRedNames is what a red check names, for the clilog: each stale
// entry's id and template/<name> for each stale bundled template.
func catalogRedNames(rep *workflowupgrade.CheckReport) []string {
	var out []string
	for _, e := range rep.Entries {
		if e.State == "stale" {
			out = append(out, e.ID)
		}
	}
	for _, t := range rep.Templates {
		if t.State == "stale" {
			out = append(out, "template/"+t.Name)
		}
	}
	return out
}

var releaseBranch = regexp.MustCompile(`^release/(v\d+\.\d+)$`)

// catalogReleaseTag is the newest vX.Y.Z or vX.Y.Z-rc.N tag reachable from
// HEAD on a release/vX.Y branch, and its commit: the commits up to it were
// checked when they were tagged and are published, so they can't be
// reworded. Empty off a release branch or before its line has a tag.
func catalogReleaseTag(root, branch string) (tag, sha string) {
	m := releaseBranch.FindStringSubmatch(branch)
	if m == nil {
		return "", ""
	}
	line := regexp.MustCompile(`^` + regexp.QuoteMeta(m[1]) + `\.\d+(-rc\.\d+)?$`)
	out, err := catalogGit(root, "tag", "--merged", "HEAD", "--list", m[1]+".*")
	if err != nil {
		return "", ""
	}
	best := -1
	for _, t := range strings.Split(out, "\n") {
		if t = strings.TrimSpace(t); !line.MatchString(t) {
			continue
		}
		n, err := catalogGit(root, "rev-list", "--count", t+"..HEAD")
		if err != nil {
			continue
		}
		c, err := strconv.Atoi(n)
		if err != nil || (best >= 0 && c >= best) {
			continue
		}
		if s, err := catalogGit(root, "rev-list", "-n", "1", t); err == nil {
			tag, sha, best = t, s, c
		}
	}
	return tag, sha
}

// catalogTrailers reads the Catalog: lines of the branch's commits since
// mergeBase from their whole message, merge commits included.
func catalogTrailers(root, mergeBase string) ([]workflowupgrade.Trailer, error) {
	out, err := catalogGit(root, "log", "--format=%x1e%h%x1f%B", mergeBase+"..HEAD")
	if err != nil {
		return nil, err
	}
	var trailers []workflowupgrade.Trailer
	for _, rec := range strings.Split(out, "\x1e") {
		sha, msg, ok := strings.Cut(rec, "\x1f")
		if !ok {
			continue
		}
		for _, v := range proof.MessageLines(msg, "Catalog") {
			trailers = append(trailers, workflowupgrade.Trailer{Commit: strings.TrimSpace(sha), Value: v})
		}
	}
	return trailers, nil
}

// recordedCommit is the Commit of the Catalog: n/a line catalog-na
// recorded for the next commit.
const recordedCommit = "the next commit"

// catalogRecordedTrailer is the line catalog-na recorded at root, and
// whether it counts: only while the working tree has uncommitted changes
// (the commit-msg hook writes it into the commit that takes them). With
// everything committed it would vouch for a commit that never got it.
func catalogRecordedTrailer(root string) (workflowupgrade.Trailer, bool) {
	v := catalogRecordedNA(root)
	if v == "" {
		return workflowupgrade.Trailer{}, false
	}
	t := workflowupgrade.Trailer{Commit: recordedCommit, Value: v}
	status, err := catalogGit(root, "status", "--porcelain")
	return t, err == nil && status != ""
}

// printCatalogRecorded says where a line catalog-na recorded stands.
func printCatalogRecorded(w io.Writer, t workflowupgrade.Trailer, counted bool) {
	switch {
	case t.Value == "":
	case counted:
		fmt.Fprintf(w, "note: Catalog: %s is recorded for the next commit (catalog-na): it counts while this change is uncommitted, and the commit-msg hook writes it into the commit\n", t.Value)
	default:
		fmt.Fprintf(w, "✗ Catalog: %s was recorded with catalog-na but no commit got it, and everything is committed: it counts for nothing. Paste it into a commit message (git commit --amend when the last commit is yours), then issue-cli workflow catalog-na --clear\n", t.Value)
	}
}

// catalogBaseReader reads a file at rev, each path once: every entry whose
// sources match a changed file asks for its base content.
func catalogBaseReader(root, rev string) func(string) ([]byte, bool) {
	type got struct {
		data []byte
		ok   bool
	}
	seen := map[string]got{}
	return func(p string) ([]byte, bool) {
		if g, ok := seen[p]; ok {
			return g.data, g.ok
		}
		out, err := exec.Command("git", "-C", root, "show", rev+":"+p).Output()
		seen[p] = got{out, err == nil}
		return out, err == nil
	}
}

// catalogOwnChanges drops the changed files whose content in the working
// tree is the base branch's: the branch has them from a merge of it (one
// in progress too), not from its own work. One git ls-tree gives every
// file's blob id on base; a file whose bytes hash to it is base's.
func catalogOwnChanges(root, base string, changed []string) []string {
	if len(changed) == 0 {
		return nil
	}
	onBase, ok := catalogBlobIDs(root, base, changed)
	var own []string
	for _, f := range changed {
		here, herr := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		id, there := onBase[f]
		switch {
		case !ok:
			// No blob ids to compare with (another object format, or ls-tree
			// failed): read the file on base.
			data, err := exec.Command("git", "-C", root, "show", base+":"+f).Output()
			if (err != nil && herr != nil) || (err == nil && herr == nil && bytes.Equal(data, here)) {
				continue
			}
		case !there && herr != nil:
			continue // gone here and not on base
		case there && herr == nil && gitBlobID(here) == id:
			continue
		}
		own = append(own, f)
	}
	return own
}

// catalogBlobIDs is the blob id of each of files on rev (a file rev lacks
// is left out); ok is false when they can't be compared with gitBlobID.
func catalogBlobIDs(root, rev string, files []string) (map[string]string, bool) {
	cmd := exec.Command("git", append([]string{"-C", root, "ls-tree", "-z", "--full-tree", rev, "--"}, files...)...)
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	ids := map[string]string{}
	for _, rec := range strings.Split(string(out), "\x00") {
		meta, name, found := strings.Cut(rec, "\t")
		if !found {
			continue
		}
		f := strings.Fields(meta) // <mode> <type> <id>
		if len(f) != 3 || f[1] != "blob" {
			continue
		}
		if len(f[2]) != sha1.Size*2 {
			return nil, false
		}
		ids[name] = f[2]
	}
	return ids, true
}

// gitBlobID is the id git gives a blob of data in a SHA-1 repository.
func gitBlobID(data []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// printCatalogCheck prints one line per touched entry, template and bad
// trailer first, then what to do about each stale one, and ends with a
// count, so the head and the tail of the output both say what failed.
func printCatalogCheck(w io.Writer, rep *workflowupgrade.CheckReport) {
	if len(rep.Entries) == 0 && len(rep.Templates) == 0 && len(rep.BadTrailers) == 0 && len(rep.Problems) == 0 {
		fmt.Fprintln(w, "catalog-check ok: this branch changes no catalog feature's sources and no bundled template")
		return
	}
	staleEntries, staleTemplates := 0, 0
	for _, e := range rep.Entries {
		switch e.State {
		case "bumped":
			fmt.Fprintf(w, "✓ catalog %s: bumped to %s (newer than %s)\n", e.ID, e.Version, rep.LastRelease)
		case "ahead":
			fmt.Fprintf(w, "✓ catalog %s: already at the next release (%s, newer than %s; this branch doesn't bump it)\n", e.ID, e.Version, rep.LastRelease)
		case "n/a":
			fmt.Fprintf(w, "✓ catalog %s: marked n/a: %s\n", e.ID, e.Why)
		default:
			staleEntries++
			fmt.Fprintf(w, "✗ catalog %s: needs a bump or an n/a (changes %s)\n", e.ID, catalogMatches(e))
		}
	}
	for _, t := range rep.Templates {
		if t.State == "bumped" {
			fmt.Fprintf(w, "✓ template %s: stamped %s\n", t.Name, t.Stamp)
			continue
		}
		staleTemplates++
		fmt.Fprintf(w, "✗ template %s: needs a stamp bump (stamp %s)\n", t.Name, t.Stamp)
	}
	for _, b := range rep.BadTrailers {
		fmt.Fprintf(w, "✗ trailer on %s: \"Catalog: %s\": %s\n", b.Commit, b.Value, b.Problem)
	}
	for _, p := range rep.Problems {
		first, rest, _ := strings.Cut(p, "\n")
		fmt.Fprintf(w, "✗ catalog: %s\n", first)
		for _, l := range strings.Split(rest, "\n") {
			if l != "" {
				fmt.Fprintf(w, "    %s\n", l)
			}
		}
	}
	if staleEntries+staleTemplates+len(rep.BadTrailers)+len(rep.Problems) == 0 {
		fmt.Fprintf(w, "catalog-check ok: %d entries and %d templates touched, all bumped, already at the next release or marked n/a\n", len(rep.Entries), len(rep.Templates))
		return
	}

	fmt.Fprintln(w)
	for _, e := range rep.Entries {
		if e.State != "stale" {
			continue
		}
		fmt.Fprintf(w, "✗ catalog: this branch changes %s\n", catalogMatches(e))
		fmt.Fprintf(w, "    entry %s is %s; the next release is %s (last: %s in %s)\n", e.ID, e.Version, rep.NextRelease, rep.LastRelease, workflowupgrade.ChangelogPath)
		if e.Feature {
			fmt.Fprintln(w, "    looks like a feature change: the entry's own code (a symbol or detect: region it names) changed")
		}
		fmt.Fprintf(w, "    → if what projects adopt changed: issue-cli workflow catalog-bump %s (sets version: %s and the bundled template stamps with it), then update its what/snippet\n", e.ID, rep.NextRelease)
		fmt.Fprintf(w, "    → if not (refactor, fix): its id goes in the one n/a line at the end\n")
	}
	for _, t := range rep.Templates {
		if t.State == "bumped" {
			continue
		}
		fmt.Fprintf(w, "✗ template: this branch changes %s/%s.yaml (stamp %s)\n", workflowupgrade.TemplatesPath, t.Name, t.Stamp)
		fmt.Fprintf(w, "    → bump it to template: %s@%s, then run issue-cli workflow scan --template %s so its features: record matches (catalog-bump <id> does both for an entry it applies to)\n", t.Name, rep.NextRelease, t.Name)
	}
	if len(rep.BadTrailers) > 0 {
		var ids []string
		for _, e := range rep.Entries {
			ids = append(ids, e.ID)
		}
		fmt.Fprintf(w, "✗ %d Catalog: line(s) mark nothing\n", len(rep.BadTrailers))
		fmt.Fprintf(w, "    → the form is  %s  (any paragraph of the message; several ids comma-separated)\n", workflowupgrade.TrailerForm)
		if len(ids) > 0 {
			fmt.Fprintf(w, "    → the entries this branch touches: %s\n", strings.Join(ids, ", "))
		}
		fmt.Fprintln(w, "    → reword the commit (git commit --amend when it is the last one), or drop the line")
	}
	fmt.Fprintf(w, "\ncatalog-check failed: %d of %d entries and %d of %d templates need a bump or an n/a; %d Catalog: lines mark nothing; %d catalog problems\n", staleEntries, len(rep.Entries), staleTemplates, len(rep.Templates), len(rep.BadTrailers), len(rep.Problems))
	printCatalogFix(w, rep)
}

// catalogMatches is an entry's changed files, each with the sources:
// pattern it matched, so a match that has nothing to do with the work
// shows as such.
func catalogMatches(e workflowupgrade.CheckEntry) string {
	if len(e.Matches) == 0 {
		return strings.Join(e.Files, ", ")
	}
	parts := make([]string, 0, len(e.Matches))
	for _, m := range e.Matches {
		if m.Source == "" || m.Source == m.File {
			parts = append(parts, m.File)
			continue
		}
		parts = append(parts, fmt.Sprintf("%s (matches %s)", m.File, m.Source))
	}
	return strings.Join(parts, ", ")
}

// staleEntryIDs splits the red entries into those that look like a feature
// change (Feature: a bump) and the rest (an n/a), each in catalog order.
func staleEntryIDs(rep *workflowupgrade.CheckReport) (bump, na []string) {
	for _, e := range rep.Entries {
		if e.State != "stale" {
			continue
		}
		if e.Feature {
			bump = append(bump, e.ID)
		} else {
			na = append(na, e.ID)
		}
	}
	return bump, na
}

// printCatalogFix ends a red check with what to paste: one catalog-bump
// for the entries that look like a feature change and one Catalog: n/a
// line naming every other red entry, so one commit turns them all green
// instead of one entry per run.
func printCatalogFix(w io.Writer, rep *workflowupgrade.CheckReport) {
	bump, na := staleEntryIDs(rep)
	if len(bump)+len(na) == 0 {
		return
	}
	fmt.Fprintln(w)
	if len(bump) > 0 {
		fmt.Fprintf(w, "→ looks like a feature change: issue-cli workflow catalog-bump %s   (then update its what/snippet; a bumped entry needs no Catalog: line)\n", strings.Join(bump, ","))
	}
	switch {
	case len(na) > 0 && len(bump) > 0:
		fmt.Fprintln(w, "→ for the rest, paste this one line into a commit message, or record it now (issue-cli workflow catalog-na <ids> <why>: the hook adds it to your next commit; add a bumped id to it instead if that change is a refactor too):")
	case len(na) > 0:
		fmt.Fprintln(w, "→ if none of them changed what projects adopt (refactor, fix), paste this one line into a commit message, or record it now (issue-cli workflow catalog-na <ids> <why>: it counts at once, and the hook adds it to your next commit):")
	default:
		fmt.Fprintln(w, "→ if it is a refactor or fix after all, paste this line into a commit message instead, or record it with issue-cli workflow catalog-na <ids> <why>:")
		na = bump
	}
	fmt.Fprintf(w, "    Catalog: n/a %s <why>\n", strings.Join(na, ","))
}

// catalogChangedFiles lists the files changed since mergeBase, in commits and
// in the working tree, untracked files included. A file moved with its
// content unchanged (a 100%-similarity rename) is left out on both sides:
// a pure rename changes nothing a project adopts and needs no trailer. A
// bundled template stays in, its name being its file name.
func catalogChangedFiles(root, mergeBase string) ([]string, error) {
	diff, err := catalogGit(root, "diff", "--name-only", mergeBase)
	if err != nil {
		return nil, err
	}
	untracked, err := catalogGit(root, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	renamed, err := catalogPureRenames(root, mergeBase)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(diff+"\n"+untracked, "\n") {
		if f = strings.TrimSpace(f); f != "" && !renamed[f] {
			files = append(files, f)
		}
	}
	return files, nil
}

// catalogPureRenames is both paths of every file the diff since mergeBase
// moves with its content unchanged (git diff -M100%), bundled templates
// left out.
func catalogPureRenames(root, mergeBase string) (map[string]bool, error) {
	out, err := catalogGit(root, "diff", "--name-status", "-M100%", "--diff-filter=R", mergeBase)
	if err != nil {
		return nil, err
	}
	renamed := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 3 || f[0] != "R100" {
			continue
		}
		if path.Dir(f[1]) == workflowupgrade.TemplatesPath || path.Dir(f[2]) == workflowupgrade.TemplatesPath {
			continue
		}
		renamed[f[1]], renamed[f[2]] = true, true
	}
	return renamed, nil
}

func catalogGit(dir string, args ...string) (string, error) {
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	var stderr bytes.Buffer
	cmd := exec.Command("git", args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}
