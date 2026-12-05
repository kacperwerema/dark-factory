package main

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

// plannedFiles are the repository paths an issue body names
// (tracker.PlannedFiles).
func plannedFiles(root, body string) []string { return tracker.PlannedFiles(root, body) }

// pathSuffix is what follows the path in file.go#Symbol, file.go:12,
// file.go:12:3 and file.go:12-40.
var pathSuffix = regexp.MustCompile(`(#.*|(:\d+(-\d+)?)+:?)$`)

// repoPaths are the files of --files as repository paths, as git prints
// them: no ./, :line or #Symbol, and an absolute path made relative to the
// first of roots that holds it.
func repoPaths(files, roots []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range files {
		f = pathSuffix.ReplaceAllString(f, "")
		if filepath.IsAbs(f) {
			for _, r := range roots {
				if rel, ok := pathUnder(r, f); ok {
					f = rel
					break
				}
			}
		}
		if f = path.Clean(filepath.ToSlash(f)); !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// pathUnder is the absolute path f relative to root, symlinks read on both
// sides (macOS: /tmp is /private/tmp).
func pathUnder(root, f string) (string, bool) {
	for _, pair := range [][2]string{{root, f}, {realPath(root), realPath(f)}} {
		if rel, err := filepath.Rel(pair[0], pair[1]); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return rel, true
		}
	}
	return "", false
}

// realPath is p with the symlinks of its folder read; p itself may not
// exist yet.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	if d, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(d, filepath.Base(p))
	}
	return p
}

// notInCheckout are the files none of roots has, and which no folder there
// would hold as a new file: a bare or misspelled name, which matches
// nothing. A name without a folder is one unless the file exists.
func notInCheckout(files, roots []string) []string {
	var out []string
	for _, f := range files {
		known := false
		for _, r := range roots {
			full := filepath.Join(r, filepath.FromSlash(f))
			if _, err := os.Stat(full); err == nil {
				known = true
			} else if fi, err := os.Stat(filepath.Dir(full)); strings.Contains(f, "/") && err == nil && fi.IsDir() {
				known = true
			}
		}
		if !known {
			out = append(out, f)
		}
	}
	return out
}

// affectedRoots are the checkouts a --files path may be from: the working
// directory's (a worktree) when it is one of dir's, else dir only.
func affectedRoots(dir string) []string {
	top, err := catalogGit("", "rev-parse", "--show-toplevel")
	if err != nil || top == dir {
		return []string{dir}
	}
	common := func(d string) string {
		out, _ := catalogGit(d, "rev-parse", "--path-format=absolute", "--git-common-dir")
		return out
	}
	if c := common(dir); c == "" || c != common(top) {
		return []string{dir}
	}
	return []string{top, dir}
}

// catalogImpact is what catalog-check will ask for once files change.
type catalogImpact struct {
	entries   []workflowupgrade.PlannedEntry
	templates []string
	files     []string
	planned   []string // the paths the issue names
	unknown   []string // notInCheckout
	slug      string
}

// affectedCatalog is the catalog impact of files at root. ok is false when
// root has no catalog (another project than dark-factory), which prints
// nothing.
func affectedCatalog(root string, files []string) (imp catalogImpact, ok bool) {
	if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(workflowupgrade.CatalogPath))); err != nil || !fi.IsDir() {
		return imp, false
	}
	cat, err := workflowupgrade.RepoCatalog(repoAt(root))
	if err != nil {
		return imp, false
	}
	return catalogImpact{
		entries:   workflowupgrade.PlannedEntries(cat, files),
		templates: workflowupgrade.PlannedTemplates(files),
		files:     files,
	}, true
}

// printAffectedCatalog prints the catalog impact: each entry with the
// files and sources: that match, then the lines to write, the same ones
// catalog-check's fix prints, so a design can name them before the build.
func printAffectedCatalog(w io.Writer, imp catalogImpact) {
	fmt.Fprintln(w)
	if len(imp.planned) > 0 {
		fmt.Fprintf(w, "Planned files named in the issue: %s\n", strings.Join(imp.planned, ", "))
	}
	if len(imp.unknown) > 0 {
		fmt.Fprintf(w, "Not in the checkout: %s (give the path from the repository root; these match nothing)\n", strings.Join(imp.unknown, ", "))
	}
	defer printCatalogLimits(w, imp)
	if len(imp.entries) == 0 && len(imp.templates) == 0 {
		these, them := "this file", "it"
		if n := len(imp.files); n != 1 {
			these, them = fmt.Sprintf("these %d files", n), "them"
		}
		fmt.Fprintf(w, "Catalog impact: none — no entry's sources: match %s; a commit that changes only %s needs no Catalog: line\n", these, them)
		return
	}
	for _, name := range imp.templates {
		fmt.Fprintf(w, "Catalog impact: template %s: its stamp needs a bump once it changes (other than its features: record)\n", name)
	}
	if len(imp.entries) == 0 {
		return
	}
	entries := imp.entries
	fmt.Fprintf(w, "Catalog impact: %d entries turn red in catalog-check once these files change\n", len(entries))
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.ID)
		var parts []string
		for _, m := range e.Matches {
			if m.Source == m.File {
				parts = append(parts, m.File)
				continue
			}
			parts = append(parts, fmt.Sprintf("%s (matches %s)", m.File, m.Source))
		}
		note := ""
		if e.Narrow {
			note = " — only if that symbol's code changes"
			if len(e.Matches) > 1 {
				note = " — only if one of those symbols' code changes"
			}
		}
		fmt.Fprintf(w, "  %s %s: %s%s\n", e.ID, e.Version, strings.Join(parts, ", "), note)
	}
	list := strings.Join(ids, ",")
	fmt.Fprintln(w, "Write in the design's Catalog box, and on the commit:")
	fmt.Fprintf(w, "  what projects adopt changes:  issue-cli workflow catalog-bump %s   (then Catalog: %s on the commit names it; a bumped entry needs no line)\n", list, list)
	fmt.Fprintf(w, "  a refactor or fix:            Catalog: n/a %s <why>   (or record it now: issue-cli workflow catalog-na %s <why>)\n", list, list)
}

// printCatalogLimits says what the impact holds for: the listed files, and
// not a new workflow.yaml key, which catalog-check reads from the code.
func printCatalogLimits(w io.Writer, imp catalogImpact) {
	if imp.slug == "" {
		fmt.Fprintln(w, "It holds for the listed files only: any change to a listed file counts, the text a command prints included. Once the design or the branch names its files: issue-cli affected <slug>")
	}
	for _, f := range imp.files {
		if path.Dir(f) == "internal/tracker" && path.Ext(f) == ".go" && !workflowupgrade.Exempt(f) {
			fmt.Fprintln(w, "Not seen here: a new workflow.yaml key no entry covers (internal/tracker); catalog-check names it")
			return
		}
	}
}
