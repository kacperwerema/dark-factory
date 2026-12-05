package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

// catalogProject is codemapProject with a two-entry catalog: kernel-tools
// watches kernel/util/**, feature-docs one symbol in app/feature.
func catalogProject(t *testing.T) (root string, ctx *Context, out interface{ String() string }) {
	t.Helper()
	p := codemapProject(t)
	root = p.WorkDir
	dir := filepath.Join(root, filepath.FromSlash(workflowupgrade.CatalogPath))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "kernel-tools.yaml"), "id: kernel-tools\nversion: v0.10.0\ncategory: lifecycle\nsources: [\"kernel/util/**\"]\n")
	mustWrite(t, filepath.Join(dir, "feature-docs.yaml"), "id: feature-docs\nversion: v0.11.0\ncategory: lifecycle\nsources: [\"app/feature/feature.go#Feature\"]\n")
	mustWrite(t, filepath.Join(p.IssueDir, "plan.md"), "---\ntitle: \"Plan\"\nstatus: \"in design\"\n---\n"+
		"The change edits `kernel/util/util.go:3` and app/feature/feature.go#Feature, adds kernel/util/new.go,\n"+
		"reads https://example.com/kernel/util/x.go and nowhere/else.go, and tests app/feature/feature_test.go.\n")
	c, o, _ := testContext(p)
	return root, c, o
}

// In design the branch changes nothing yet: affected <slug> reads the
// paths the issue names, lists the entries catalog-check will name for
// them and the lines to write.
func TestAffectedNamesTheCatalogEntriesAPlannedEditTurnsRed(t *testing.T) {
	_, ctx, out := catalogProject(t)
	if err := runAffected(ctx, []string{"plan"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"Planned files named in the issue: kernel/util/util.go, app/feature/feature.go, kernel/util/new.go, app/feature/feature_test.go",
		"Catalog impact: 2 entries turn red in catalog-check once these files change",
		"kernel-tools v0.10.0: kernel/util/util.go (matches kernel/util/**), kernel/util/new.go (matches kernel/util/**)",
		"feature-docs v0.11.0: app/feature/feature.go (matches app/feature/feature.go#Feature) — only if that symbol's code changes",
		"issue-cli workflow catalog-bump feature-docs,kernel-tools",
		"Catalog: n/a feature-docs,kernel-tools <why>",
		"issue-cli workflow catalog-na feature-docs,kernel-tools <why>",
	} {
		assertContains(t, got, want)
	}
	for _, not := range []string{"example.com", "nowhere/else.go"} {
		if strings.Contains(got, not) {
			t.Errorf("%s is no planned file:\n%s", not, got)
		}
	}
}

// --files gets the catalog impact too, and --json carries it; a file no
// source matches says no Catalog: line is needed.
func TestAffectedFilesCatalogImpact(t *testing.T) {
	_, ctx, out := catalogProject(t)
	if err := runAffected(ctx, []string{"--files", "cmd/tool/main.go"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "Catalog impact: none — no entry's sources: match this file; a commit that changes only it needs no Catalog: line")

	_, ctx, out = catalogProject(t)
	ctx.JSONOutput = true
	if err := runAffected(ctx, []string{"--files", "kernel/util/util.go"}); err != nil {
		t.Fatal(err)
	}
	var j struct {
		Catalog []workflowupgrade.PlannedEntry `json:"catalog"`
	}
	if err := json.Unmarshal([]byte(out.String()), &j); err != nil {
		t.Fatal(err)
	}
	if len(j.Catalog) != 1 || j.Catalog[0].ID != "kernel-tools" {
		t.Errorf("json catalog = %+v", j.Catalog)
	}
}

// A project without the catalog (any but dark-factory) prints no catalog
// section at all.
func TestAffectedWithoutACatalogSaysNothingOfIt(t *testing.T) {
	ctx, out, _ := testContext(codemapProject(t))
	if err := runAffected(ctx, []string{"--files", "kernel/util/util.go"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Catalog") {
		t.Errorf("catalog section without a catalog:\n%s", out.String())
	}
}

// releaseCatalogProject is codemapProject with this repository's own
// privacy entry and cmd_release.go.
func releaseCatalogProject(t *testing.T) (root string, p *tracker.Project, src string) {
	t.Helper()
	p = codemapProject(t)
	root = p.WorkDir
	entry, err := templates.FS.ReadFile("workflow-features/privacy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile("cmd_release.go")
	if err != nil {
		t.Fatal(err)
	}
	for f, data := range map[string]string{
		workflowupgrade.CatalogPath + "/privacy.yaml": string(entry),
		"cmd/issue-cli/cmd_release.go":                string(code),
		"docs/notes.md":                               "# Notes\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, full, data)
	}
	return root, p, string(code)
}

// A change to the text release cut prints is a change to cmd_release.go:
// affected --files names the entry catalog-check names for it, however the
// file is written (cli/issue-cli-viewer-restart, 2026-11-23).
func TestAffectedNamesTheEntryCatalogCheckNamesForOutputText(t *testing.T) {
	root, p, src := releaseCatalogProject(t)
	const file = "cmd/issue-cli/cmd_release.go"
	before := strings.ReplaceAll(src, " && issue-cli viewer restart", "")
	if before == src {
		t.Fatal("cmd_release.go's next steps no longer say `issue-cli viewer restart`: pick another line of its text")
	}
	repo := repoAt(root)
	rep, err := workflowupgrade.CheckBranch(workflowupgrade.Branch{
		Changed: []string{file},
		Base:    func(string) ([]byte, bool) { return []byte(before), true },
		Head:    repo.Read,
		HeadDir: repo.Dir,
	}, "v0.65.2")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Entries) != 1 || rep.Entries[0].ID != "privacy" {
		t.Fatalf("catalog-check names %+v, want privacy", rep.Entries)
	}
	for _, given := range []string{file, "./" + file, file + ":313", file + ":313:5", file + ":313-346", file + "#runReleaseCut", filepath.Join(root, file)} {
		ctx, out, _ := testContext(p)
		if err := runAffected(ctx, []string{"--files", given}); err != nil {
			t.Fatal(err)
		}
		for _, e := range rep.Entries {
			assertContains(t, out.String(), "  "+e.ID+" "+e.Version+": "+file)
		}
	}
}

// None holds for the listed files only, and a path that is no file of the
// checkout is named: it can match nothing.
func TestAffectedNoneSaysWhatItHoldsFor(t *testing.T) {
	_, p, _ := releaseCatalogProject(t)
	ctx, out, _ := testContext(p)
	if err := runAffected(ctx, []string{"--files", "docs/notes.md,cmd/issue-cli/new.go"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Catalog impact: none — no entry's sources: match these 2 files; a commit that changes only them needs no Catalog: line",
		"any change to a listed file counts, the text a command prints included",
		"issue-cli affected <slug>",
	} {
		assertContains(t, out.String(), want)
	}
	if strings.Contains(out.String(), "Not in the checkout") {
		t.Errorf("a new file in a folder that exists is a planned one:\n%s", out.String())
	}

	ctx, out, _ = testContext(p)
	if err := runAffected(ctx, []string{"--files", "cmd_release_gone.go,nowhere/x.go"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "Catalog impact: none")
	assertContains(t, out.String(), "Not in the checkout: cmd_release_gone.go, nowhere/x.go")
}

// A planned bundled template needs its stamp bumped, as catalog-check asks.
func TestAffectedNamesAPlannedTemplatesStamp(t *testing.T) {
	_, p, _ := releaseCatalogProject(t)
	ctx, out, _ := testContext(p)
	if err := runAffected(ctx, []string{"--files", workflowupgrade.TemplatesPath + "/marketing.yaml"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "template marketing: its stamp needs a bump")
	if strings.Contains(out.String(), "Catalog impact: none") {
		t.Errorf("a template's stamp is catalog impact:\n%s", out.String())
	}
}

// --files a b, a,b, a, b and --files a --files b are the same files: the
// same footprint and the same catalog entries, flags after them included.
func TestAffectedFilesTakesSeveralArguments(t *testing.T) {
	root, base, _ := catalogProject(t)
	const a, b = "kernel/util/util.go", "app/feature/feature.go"
	run := func(args ...string) string {
		t.Helper()
		ctx, out, _ := testContext(base.Project)
		if err := runAffected(ctx, args); err != nil {
			t.Fatalf("affected %q: %v", args, err)
		}
		return out.String()
	}
	want := run("--files", a+","+b)
	for _, s := range []string{"2 files", "  kernel-tools v0.10.0: " + a, "  feature-docs v0.11.0: " + b} {
		assertContains(t, want, s)
	}
	for _, args := range [][]string{
		{"--files", a, b},
		{"--files", a + ",", b},
		{"--files", a + " " + b},
		{"--files", a, "--files", b},
		{"--files", a, "--", b},
	} {
		if got := run(args...); got != want {
			t.Errorf("affected %q\n%s\nwant\n%s", args, got, want)
		}
	}
	// A flag after the files is still a flag.
	assertContains(t, run("--files", a, b, "--root", root), "  feature-docs v0.11.0: "+b)

	// A word that is an issue's slug is no file: the issue's files and the
	// given ones together, wherever the slug is.
	const c = "cmd/tool/main.go"
	for _, args := range [][]string{{"--files", c, "plan"}, {"plan", "--files", c}, {"--root", root, "plan", "--files", c}} {
		got := run(args...)
		for _, s := range []string{"== Footprint of plan: 5 files", "Planned files named in the issue: " + a, "  kernel-tools v0.10.0: " + a, "cmd/tool"} {
			if !strings.Contains(got, s) {
				t.Errorf("affected %q misses %q:\n%s", args, s, got)
			}
		}
	}
	// Two issues are refused.
	mustWrite(t, filepath.Join(base.Project.IssueDir, "two.md"), "---\ntitle: \"Two\"\nstatus: \"idea\"\n---\n")
	ctx, _, _ := testContext(base.Project)
	if err := runAffected(ctx, []string{"plan", "--files", a, "two"}); err == nil || !strings.Contains(err.Error(), "affected takes one <slug>: plan, two are issues") {
		t.Errorf("two slugs: %v", err)
	}
}

// --project may come after affected, in both spellings and among its other
// words; another command still refuses it there with the hint, and a
// --project with no value stays for affected's own parse.
func TestAffectedTakesProjectAfterTheCommand(t *testing.T) {
	for _, c := range []struct {
		args            []string
		global, command string
	}{
		{[]string{"affected", "x", "--project", "alpha"}, "--project alpha", "x"},
		{[]string{"affected", "--files", "a.go", "--project=alpha", "b.go"}, "--project alpha", "--files a.go b.go"},
		{[]string{"--project", "beta", "affected", "--project", "alpha", "x"}, "--project beta --project alpha", "x"},
		{[]string{"affected", "x", "--project"}, "", "x --project"},
		{[]string{"affected", "x", "--", "--project", "alpha"}, "", "x -- --project alpha"},
		{[]string{"show", "x", "--project", "alpha"}, "", "x --project alpha"},
	} {
		split, err := splitGlobalAndCommand(c.args)
		if err != nil || strings.Join(split.global, " ") != c.global || strings.Join(split.args, " ") != c.command {
			t.Errorf("split %q = global %q, args %q, %v; want %q, %q", c.args, split.global, split.args, err, c.global, c.command)
		}
	}
}
