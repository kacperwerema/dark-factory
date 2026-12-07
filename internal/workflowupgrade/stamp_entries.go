package workflowupgrade

import "fmt"

// StampProblems is what TestWorkflowFeatureCatalogMatchesBundledTemplates
// fails a bundled template for between its template: stamp and the
// catalog, each with the fix: an entry for the template newer than the
// stamp, and a stamp no entry for the template has as its version (a
// hand-edited stamp). version is the stamp's version (ParseStamp). The
// commit-msg hook reads the same rule on a staged template, so it names
// the problem before make validate does.
func StampProblems(entries []Entry, name, version string) []string {
	var out []string
	has := false
	for _, e := range entries {
		if !e.appliesTo(name) {
			continue
		}
		if CompareVersions(e.Version, version) > 0 {
			out = append(out, fmt.Sprintf("%s: entry version %s is newer than the template stamp %s — run: issue-cli workflow catalog-bump %s --version %s (moves the stamps and record lines with it)", e.ID, e.Version, version, e.ID, e.Version))
		}
		if e.Version == version {
			has = true
		}
	}
	if !has {
		out = append(out, fmt.Sprintf("template stamp %s@%s has no catalog entry with that version — bump an entry for %s to it (issue-cli workflow catalog-bump <id> --version %s), or add one, rather than editing the template: line by hand", name, version, name, version))
	}
	return out
}
