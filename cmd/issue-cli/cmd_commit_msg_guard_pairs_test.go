package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// A department template file staged without its new pin gets the note
// naming TestBundledFilesChangeOnlyWithTheirEarlierHash and the line to
// set; staged with the pin, or an unpinned job file, it gets none; a new
// role.md with no pin gets the line to add.
func TestCommitMsgNotesADepartmentFileWithoutItsPin(t *testing.T) {
	dir, git := guardRepo(t, true)
	writeRepoFile(t, dir, deptTemplatesDir+"video/role.md", "old\n")
	writeRepoFile(t, dir, deptTemplatesDir+"video/department.yaml", "key: video\n")
	writeRepoFile(t, dir, deptPinsFile, "# pins\nvideo/role.md "+sha256Hex("old\n")+"\n")
	git("add", ".")
	git("commit", "-q", "-m", "init templates")
	git("checkout", "-q", "-b", "work/x")

	writeRepoFile(t, dir, deptTemplatesDir+"video/role.md", "new\n")
	writeRepoFile(t, dir, deptTemplatesDir+"video/department.yaml", "key: video\nname: Video\n")
	git("add", ".")
	notes := guardPairNotes(dir)
	if len(notes) != 1 {
		t.Fatalf("want one note for role.md, got %q", notes)
	}
	for _, want := range []string{deptTemplatesDir + "video/role.md changed", "TestBundledFilesChangeOnlyWithTheirEarlierHash", `earlierTexts["video"].Files["role.md"]`, "testdata/earlier/video/", "video/role.md " + sha256Hex("new\n")} {
		assertContains(t, notes[0], want)
	}

	writeRepoFile(t, dir, deptPinsFile, "# pins\nvideo/role.md "+sha256Hex("new\n")+"\n")
	git("add", ".")
	if notes := guardPairNotes(dir); len(notes) != 0 {
		t.Errorf("the pin is staged with the file, yet: %q", notes)
	}

	writeRepoFile(t, dir, deptTemplatesDir+"sales/role.md", "hi\n")
	git("add", ".")
	notes = guardPairNotes(dir)
	if len(notes) != 1 || !strings.Contains(notes[0], "is not pinned") || !strings.Contains(notes[0], "sales/role.md "+sha256Hex("hi\n")) {
		t.Errorf("an unpinned role.md: want the line to add, got %q", notes)
	}
}

// A playtest guide under docs/ staged without its generated copy gets the
// go generate note; staged with an equal copy it gets none.
func TestCommitMsgNotesAPlaytestGuideWithoutItsCopy(t *testing.T) {
	dir, git := guardRepo(t, true)
	git("checkout", "-q", "-b", "work/x")
	writeRepoFile(t, dir, playtestDocsDir+"README.md", "# Playtest\n")
	git("add", ".")
	notes := guardPairNotes(dir)
	if len(notes) != 1 {
		t.Fatalf("want one note, got %q", notes)
	}
	for _, want := range []string{"TestPlaytestGuidesInSync", "go generate ./cmd/issue-cli/...", playtestGuidesDir + "README.md"} {
		assertContains(t, notes[0], want)
	}
	writeRepoFile(t, dir, playtestGuidesDir+"README.md", "# Playtest\n")
	git("add", ".")
	if notes := guardPairNotes(dir); len(notes) != 0 {
		t.Errorf("the copy is staged and equal, yet: %q", notes)
	}
}

// A workflow template whose stamp no catalog entry has gets the note
// TestWorkflowFeatureCatalogMatchesBundledTemplates would fail with, from
// a template change and from a catalog entry change; a stamp an entry has
// gets none. The hook prints it on an accepted message.
func TestCommitMsgNotesAStampNoCatalogEntryHas(t *testing.T) {
	dir, git := guardRepo(t, true)
	entry := func(version string) string {
		return "id: thing\nversion: " + version + "\ncategory: gates\ntemplates: [development]\ntitle: Thing\n"
	}
	writeRepoFile(t, dir, "cmd/issue-cli/templates/workflow-features/thing.yaml", entry("v0.2.0"))
	writeRepoFile(t, dir, workflowTemplates+"development.yaml", "template: development@v0.2.0\nstatuses: []\n")
	git("add", ".")
	git("commit", "-q", "-m", "init catalog")
	git("checkout", "-q", "-b", "work/x")

	writeRepoFile(t, dir, workflowTemplates+"development.yaml", "template: development@v0.3.0\nstatuses: []\n")
	git("add", ".")
	notes := guardPairNotes(dir)
	if len(notes) != 1 {
		t.Fatalf("a hand-bumped stamp: want one note, got %q", notes)
	}
	for _, want := range []string{workflowTemplates + "development.yaml", "development@v0.3.0 has no catalog entry", "TestWorkflowFeatureCatalogMatchesBundledTemplates"} {
		assertContains(t, notes[0], want)
	}
	proj, _, _ := makeSimpleProject(t, "idea")
	withCwd(t, dir)
	ctx, _, stderr := newTestContext(proj, false)
	if err := runCommitMsg(ctx, []string{commitMsgFile(t, "fix: stamp\n")}); err != nil {
		t.Fatalf("commit-msg refused a plain message: %v\n%s", err, stderr)
	}
	assertContains(t, stderr.String(), "note: "+workflowTemplates+"development.yaml: template stamp development@v0.3.0")

	writeRepoFile(t, dir, "cmd/issue-cli/templates/workflow-features/thing.yaml", entry("v0.3.0"))
	git("add", ".")
	if notes := guardPairNotes(dir); len(notes) != 0 {
		t.Errorf("an entry at the stamp's version, yet: %q", notes)
	}

	git("commit", "-q", "-m", "bump")
	writeRepoFile(t, dir, "cmd/issue-cli/templates/workflow-features/thing.yaml", entry("v0.4.0"))
	git("add", ".")
	notes = guardPairNotes(dir)
	if len(notes) != 2 || !strings.Contains(notes[0], "thing: entry version v0.4.0 is newer than the template stamp v0.3.0") {
		t.Errorf("an entry bumped past the stamp by hand: want both notes, got %q", notes)
	}
}

// None of the notes on main or without make guard-check.
func TestCommitMsgGuardPairNotesOnlyOnABranchWithGuardCheck(t *testing.T) {
	dir, git := guardRepo(t, true)
	writeRepoFile(t, dir, playtestDocsDir+"README.md", "# Playtest\n")
	git("add", ".")
	if notes := guardPairNotes(dir); len(notes) != 0 {
		t.Errorf("on main: %q", notes)
	}
	other, git2 := guardRepo(t, false)
	git2("checkout", "-q", "-b", "work/y")
	writeRepoFile(t, other, playtestDocsDir+"README.md", "# Playtest\n")
	git2("add", ".")
	if notes := guardPairNotes(other); len(notes) != 0 {
		t.Errorf("without scripts/guard-check.sh: %q", notes)
	}
}

// Each guard affected names is a test in the file it names, so a rename
// can't leave affected naming a guard that no longer exists.
func TestAffectedGuardsNameTestsThatExist(t *testing.T) {
	for _, g := range fileGuards {
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(g.File)))
		if err != nil {
			t.Errorf("%s: %v", g.Test, err)
			continue
		}
		if !strings.Contains(string(raw), "func "+g.Test+"(t *testing.T)") {
			t.Errorf("%s names %s, which has no func %s", g.Test, g.File, g.Test)
		}
	}
}

// affected matches a file to its guards, and prints one run line per
// package.
func TestAffectedGuardsMatchTheirFiles(t *testing.T) {
	names := func(files ...string) string {
		var out []string
		for _, g := range affectedGuards(files) {
			out = append(out, g.Test)
		}
		return strings.Join(out, ",")
	}
	for files, want := range map[string]string{
		deptTemplatesDir + "video/role.md":    "TestBundledFilesChangeOnlyWithTheirEarlierHash",
		workflowTemplates + "video.yaml":      "TestWorkflowFeatureCatalogMatchesBundledTemplates,TestEarlierWorkflowsDifferInWordingOnly",
		playtestDocsDir + "README.md":         "TestPlaytestGuidesInSync,TestDocsQuoteTheCode,TestDocNumbersCopiesAgree",
		"internal/briefing/stage.go":          "TestWorkerBriefSectionsStayUnderTheirBudget,TestNewcomerWalkthroughNamedWhereItBlocks,TestDocsQuoteTheCode",
		"docs/workflow.md":                    "TestDocsQuoteTheCode,TestDocNumbersCopiesAgree",
		"internal/tracker/issue.go":           "",
		"internal/tracker/shell_prompt.go":    "TestWorkerBriefSectionsStayUnderTheirBudget",
		"internal/tracker/dispatch.go":        "TestWorkerBriefSectionsStayUnderTheirBudget",
		"internal/tracker/dispatch_prompt.go": "TestWorkerBriefSectionsStayUnderTheirBudget",
		"docs/patterns/playtest/README.txt":   "TestPlaytestGuidesInSync",
	} {
		if got := names(files); got != want {
			t.Errorf("%s: got %q, want %q", files, got, want)
		}
	}
	var b strings.Builder
	printAffectedGuards(&b, affectedGuards([]string{deptTemplatesDir + "video/role.md", workflowTemplates + "video.yaml"}))
	assertContains(t, b.String(), "go test ./internal/depttemplate -run '^(TestBundledFilesChangeOnlyWithTheirEarlierHash|TestEarlierWorkflowsDifferInWordingOnly)$'")
	b.Reset()
	printAffectedGuards(&b, nil)
	if b.Len() != 0 {
		t.Errorf("no guard printed %q", b.String())
	}
}
