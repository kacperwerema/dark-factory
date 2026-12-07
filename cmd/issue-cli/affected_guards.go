package main

import (
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/guidesync"
)

// fileGuard is a guard test a change to some files meets, past the
// catalog: Test lives in File (from the repo root), and Fix is what the
// change needs beside it.
type fileGuard struct {
	Test  string `json:"test"`
	File  string `json:"file"`
	Fix   string `json:"fix"`
	match func(rel string) bool
}

func under(dir string) func(string) bool {
	return func(rel string) bool { return strings.HasPrefix(rel, dir) }
}

// fileGuards are the guards a line in a template, a briefing or a doc
// meets, which retros found one validate round at a time. Not every guard:
// make guard-check runs them all in seconds.
var fileGuards = []fileGuard{
	{Test: "TestBundledFilesChangeOnlyWithTheirEarlierHash", File: "internal/depttemplate/current_test.go",
		Fix:   "a changed role.md or job brief moves its old hash into earlierTexts (internal/depttemplate/update.go), keeps the old text under internal/depttemplate/testdata/earlier/<key>/ and sets its new pin in " + deptPinsFile,
		match: under(deptTemplatesDir)},
	{Test: "TestWorkflowFeatureCatalogMatchesBundledTemplates", File: "internal/workflowupgrade/plan_test.go",
		Fix:   "the template: stamp names a version a catalog entry for the template has (issue-cli workflow catalog-bump <id> --version <v>), never one only the stamp has",
		match: under(workflowTemplates)},
	{Test: "TestEarlierWorkflowsDifferInWordingOnly", File: "internal/depttemplate/update_test.go",
		Fix:   "a department's workflow template that gains a gate (not wording) drops its earlier wording copies; a bump of a feature its features: lists turns it red, so a wording-only change takes Catalog: n/a",
		match: under(workflowTemplates)},
	{Test: "TestPlaytestGuidesInSync", File: "cmd/issue-cli/cmd_process_playtest_test.go",
		Fix:   "run " + guidesync.Command + " and commit the copy under " + playtestGuidesDir + " (a catalog source: catalog-check names its entry)",
		match: under(playtestDocsDir)},
	{Test: "TestWorkerBriefSectionsStayUnderTheirBudget", File: "internal/briefing/brief_budget_test.go",
		Fix:   "a longer briefing line counts against its section's token budget: say it shorter, or drop a line",
		match: func(rel string) bool { return strings.HasPrefix(rel, "internal/briefing/") || briefSectionSources[rel] }},
	{Test: "TestNewcomerWalkthroughNamedWhereItBlocks", File: "internal/viewer/newcomer_test.go",
		Fix:   "the newcomer walkthrough pins briefing and guard wording: change its expected line with yours",
		match: under("internal/briefing/")},
	{Test: "TestDocsQuoteTheCode", File: "internal/tracker/doc_quotes_test.go",
		Fix: "a doc that repeats a line the code prints quotes it word for word: change both, and the quote in the test",
		match: func(rel string) bool {
			return strings.HasPrefix(rel, "internal/briefing/") || (strings.HasPrefix(rel, "docs/") && path.Ext(rel) == ".md")
		}},
	{Test: "TestDocNumbersCopiesAgree", File: "internal/docnumbers/numbers_test.go",
		Fix:   "a number a doc repeats (a timeout, a cap, a window) agrees with the code; a new sentence can read as a copy of one: reword it",
		match: func(rel string) bool { return strings.HasPrefix(rel, "docs/") && path.Ext(rel) == ".md" }},
}

// briefSectionSources are the tracker files that write the text of the
// worker brief's budgeted sections: How to work (dispatch.go), Worktree
// (dispatch_prompt.go) and Shell on this machine (shell_prompt.go).
var briefSectionSources = map[string]bool{
	"internal/tracker/dispatch.go":        true,
	"internal/tracker/dispatch_prompt.go": true,
	"internal/tracker/shell_prompt.go":    true,
}

// affectedGuards are the fileGuards files meet, in table order.
func affectedGuards(files []string) []fileGuard {
	var out []fileGuard
	for _, g := range fileGuards {
		for _, f := range files {
			if g.match(f) {
				out = append(out, g)
				break
			}
		}
	}
	return out
}

// printAffectedGuards lists the guards with their fix and the line that
// runs each package's at once.
func printAffectedGuards(w io.Writer, guards []fileGuard) {
	if len(guards) == 0 {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Guards these files meet (%d; make guard-check runs every guard):\n", len(guards))
	var order []string
	tests := map[string][]string{}
	for _, g := range guards {
		pkg := "./" + path.Dir(g.File)
		if _, ok := tests[pkg]; !ok {
			order = append(order, pkg)
		}
		tests[pkg] = append(tests[pkg], g.Test)
		fmt.Fprintf(w, "  %s (%s): %s\n", g.Test, pkg, g.Fix)
	}
	for _, pkg := range order {
		fmt.Fprintf(w, "  run: go test %s -run '^(%s)$'\n", pkg, strings.Join(tests[pkg], "|"))
	}
}
