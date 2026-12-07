package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/guidesync"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

// The files a guard test keeps in step with another one, from the repo root.
const (
	deptTemplatesDir  = "cmd/issue-cli/templates/departments/"
	deptPinsFile      = "internal/depttemplate/testdata/current.sha256"
	playtestDocsDir   = "docs/patterns/playtest/"
	playtestGuidesDir = "cmd/issue-cli/guides/playtest/"
	workflowTemplates = "cmd/issue-cli/templates/workflow/"
)

// guardPairNotes names, on a commit of a branch, the files a guard test
// wants changed together with the ones staged, before make validate finds
// them: a department template file whose pin in current.sha256 doesn't
// match it (TestBundledFilesChangeOnlyWithTheirEarlierHash), a playtest
// guide under docs/ whose generated copy differs (TestPlaytestGuidesInSync),
// and a workflow template or catalog entry change after which a template's
// stamp and the catalog disagree
// (TestWorkflowFeatureCatalogMatchesBundledTemplates). Notes only; nothing
// in a checkout without scripts/guard-check.sh, on main, a detached HEAD or
// a merge.
func guardPairNotes(root string) []string {
	if !guardNotesApply(root) {
		return nil
	}
	staged, err := catalogGit(root, "diff", "--cached", "--name-only", "--diff-filter=AMR")
	if err != nil || staged == "" {
		return nil
	}
	files := strings.Split(staged, "\n")
	var notes []string
	notes = append(notes, deptPinNotes(root, files)...)
	notes = append(notes, playtestCopyNotes(root, files)...)
	notes = append(notes, stampEntryNotes(root, files)...)
	return notes
}

// guardNotesApply is where the commit-msg guard notes run: a checkout
// with make guard-check, on a branch, no merge under way.
func guardNotesApply(root string) bool {
	if _, err := os.Stat(filepath.Join(root, "scripts", "guard-check.sh")); err != nil {
		return false
	}
	branch, err := catalogGit(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || branch == "HEAD" || branch == "main" || branch == "master" {
		return false
	}
	_, err = catalogGit(root, "rev-parse", "-q", "--verify", "MERGE_HEAD")
	return err != nil
}

// deptPinNotes: each staged department template file pinned in the
// staged current.sha256 under another hash, and a role.md with no pin.
func deptPinNotes(root string, files []string) []string {
	var pins map[string]string
	var out []string
	for _, rel := range files {
		name, ok := strings.CutPrefix(rel, deptTemplatesDir)
		if !ok || !strings.Contains(name, "/") {
			continue
		}
		if pins == nil {
			raw, err := stagedBlob(root, deptPinsFile)
			if err != nil {
				return nil
			}
			pins = parsePins(raw)
		}
		src, err := stagedBlob(root, rel)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(src)
		cur := hex.EncodeToString(sum[:])
		key, file, _ := strings.Cut(name, "/")
		pin, pinned := pins[name]
		switch {
		case pinned && pin != cur:
			out = append(out, fmt.Sprintf("%s changed, and its pin in %s still holds the old hash: TestBundledFilesChangeOnlyWithTheirEarlierHash (a guard test) fails it. Move the old hash into earlierTexts[%q].Files[%q] (internal/depttemplate/update.go), save the old text under internal/depttemplate/testdata/earlier/%s/ (git show HEAD:%s), then set its line to %q",
				rel, deptPinsFile, key, file, key, rel, name+" "+cur))
		case !pinned && path.Base(name) == "role.md" && !strings.Contains(file, "/"):
			out = append(out, fmt.Sprintf("%s is not pinned in %s: TestBundledFilesChangeOnlyWithTheirEarlierHash (a guard test) fails it. Add the line %q", rel, deptPinsFile, name+" "+cur))
		}
	}
	return out
}

// parsePins reads current.sha256: "<key>/<path> <sha256>" lines.
func parsePins(raw []byte) map[string]string {
	pins := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name, sum, ok := strings.Cut(line, " "); ok {
			pins[name] = strings.TrimSpace(sum)
		}
	}
	return pins
}

// playtestCopyNotes: each staged playtest guide under docs/ whose copy
// go:embed reads is missing from the commit or differs from it.
func playtestCopyNotes(root string, files []string) []string {
	var out []string
	for _, rel := range files {
		name, ok := strings.CutPrefix(rel, playtestDocsDir)
		if !ok || strings.Contains(name, "/") || path.Ext(name) != ".md" {
			continue
		}
		src, err := stagedBlob(root, rel)
		if err != nil {
			continue
		}
		if cp, err := stagedBlob(root, playtestGuidesDir+name); err == nil && bytes.Equal(cp, src) {
			continue
		}
		out = append(out, fmt.Sprintf("%s changed, and its copy %s%s in this commit differs: TestPlaytestGuidesInSync (a guard test) fails it. Run %s and git add %s (the copy is a catalog source: catalog-check names its entry)",
			rel, playtestGuidesDir, name, guidesync.Command, playtestGuidesDir))
	}
	return out
}

// stampEntryNotes: after a staged workflow template or catalog entry
// change, each template whose staged stamp and the working tree's catalog
// break the rule StampProblems holds. A catalog entry change reads every
// template; a template change reads that template.
func stampEntryNotes(root string, files []string) []string {
	names := map[string]bool{}
	all := false
	for _, rel := range files {
		if base, ok := strings.CutPrefix(rel, workflowTemplates); ok && !strings.Contains(base, "/") && path.Ext(base) == ".yaml" {
			names[strings.TrimSuffix(base, ".yaml")] = true
		}
		if strings.HasPrefix(rel, workflowupgrade.CatalogPath+"/") {
			all = true
		}
	}
	if all {
		for _, f := range repoAt(root).Dir(strings.TrimSuffix(workflowTemplates, "/")) {
			if path.Ext(f) == ".yaml" {
				names[strings.TrimSuffix(f, ".yaml")] = true
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	entries, err := workflowupgrade.RepoCatalog(repoAt(root))
	if err != nil {
		return nil
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	var out []string
	for _, name := range sorted {
		rel := workflowTemplates + name + ".yaml"
		raw, err := stagedBlob(root, rel)
		if err != nil {
			continue
		}
		stampName, version, ok := workflowupgrade.ParseStamp(workflowupgrade.ReadStamp(raw))
		if !ok || stampName != name {
			continue
		}
		for _, p := range workflowupgrade.StampProblems(entries, name, version) {
			out = append(out, fmt.Sprintf("%s: %s (TestWorkflowFeatureCatalogMatchesBundledTemplates, which catalog-check doesn't run)", rel, p))
		}
	}
	return out
}
