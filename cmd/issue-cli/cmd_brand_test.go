package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/brandprofile"
)

// brand init writes the empty example, which check refuses field by field
// (never for an unknown key: the example is the schema's own shape); a
// filled one passes and show prints it.
func TestBrandInitCheckShow(t *testing.T) {
	proj := goalsProject(t)
	root := proj.Root()
	ctx, out := goalsCtx(t, proj, false)
	if err := runBrand(ctx, []string{"check"}); reelExitCode(err) != 1 || !strings.Contains(out.String(), "brand: no profile (departments/brand.yaml); issue-cli brand init") {
		t.Fatalf("check with no profile: %v\n%s", err, out)
	}
	ctx, out = goalsCtx(t, proj, false)
	if err := runBrand(ctx, []string{"init"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "✓ Wrote departments/brand.yaml, the empty brand profile")

	ctx, out = goalsCtx(t, proj, false)
	err := runBrand(ctx, []string{"check"})
	if reelExitCode(err) != 1 {
		t.Fatalf("check of the empty example: %v", err)
	}
	s := out.String()
	for _, want := range []string{"✗ departments/brand.yaml: name: missing", "voice.tone: missing", "usp: missing", "icp: missing", "brand: 4 problem(s)"} {
		assertContains(t, s, want)
	}
	if strings.Contains(s, "unknown key") || strings.Contains(s, "wrong type") {
		t.Errorf("the example breaks its own schema:\n%s", s)
	}

	data := strings.NewReplacer(`name: ""`, `name: Orchard`, `tone: ""`, `tone: Warm and plain`,
		"usp: []", "usp: [Plans the week]", "icp: []", "icp: [{who: Busy parents}]",
		"disclaimers: []", "disclaimers: [{text: Not medical advice., for: [video]}]").Replace(readText(t, brandprofile.Path(root)))
	mustWrite(t, brandprofile.Path(root), data)
	ctx, out = goalsCtx(t, proj, false)
	if err := runBrand(ctx, []string{"check"}); err != nil {
		t.Fatalf("filled profile: %v\n%s", err, out)
	}
	assertContains(t, out.String(), "brand: ok (departments/brand.yaml)")
	ctx, out = goalsCtx(t, proj, false)
	if err := runBrand(ctx, []string{"show"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "- Brand: Orchard")
	assertContains(t, out.String(), "Not medical advice.")
	ctx, out = goalsCtx(t, proj, false)
	if err := runBrand(ctx, []string{"show", "--department", "marketing"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Not medical advice.") {
		t.Errorf("marketing shows video's legal line:\n%s", out)
	}
}

func TestBrandInitNeverOverwrites(t *testing.T) {
	proj := goalsProject(t)
	path := brandprofile.Path(proj.Root())
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, path, "mine")
	ctx, _ := goalsCtx(t, proj, false)
	err := runBrand(ctx, []string{"init"})
	if err == nil || !strings.Contains(err.Error(), "never overwrites") {
		t.Fatalf("err = %v", err)
	}
	if got := readText(t, path); got != "mine" {
		t.Errorf("brand.yaml = %q", got)
	}
	ctx, _ = goalsCtx(t, proj, false)
	if err := runBrand(ctx, []string{"show"}); err == nil || !strings.Contains(err.Error(), "brand check lists each") {
		t.Errorf("show of a broken profile: %v", err)
	}
	ctx, _ = goalsCtx(t, proj, false)
	if err := runBrand(ctx, []string{"paint"}); err == nil || !strings.Contains(err.Error(), "init, check or show") {
		t.Errorf("unknown subcommand: %v", err)
	}
}
