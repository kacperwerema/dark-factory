package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// retroFiles lists the retros written under the project's retros/ folder
// (archive/ included), by name.
func retroFiles(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") {
			rel, _ := filepath.Rel(dir, p)
			names = append(names, rel)
		}
		return nil
	})
	return names
}

// steppingClock returns a clock that moves on by 7s at each call, so two
// retrospectives get two file names, as the two of 20261129-030455/-030502 did.
func steppingClock() func() time.Time {
	at := time.Date(2026, 11, 29, 3, 4, 55, 0, time.UTC)
	return func() time.Time { at = at.Add(7 * time.Second); return at }
}

func TestRetrospectiveWithTheSameBodyWritesOneFile(t *testing.T) {
	proj := makeLookupProject(t, "sim/alpha")
	dir := filepath.Join(projectRoot(proj), "retros")
	ctx, stdout, _ := newTestContext(proj, false)
	ctx.Now = steppingClock()
	body := `Base workflow: fine.\nTooling/workflow friction: none.`
	if err := runRetrospective(ctx, []string{"sim/alpha", "--body", body}); err != nil {
		t.Fatal(err)
	}
	first := retroFiles(t, dir)
	if len(first) != 1 {
		t.Fatalf("first retrospective wrote %v, want one file", first)
	}
	stdout.Reset()
	// Trailing space and a real newline: the body as saved is the same.
	if err := runRetrospective(ctx, []string{"sim/alpha", "--body", "Base workflow: fine.\nTooling/workflow friction: none. "}); err != nil {
		t.Fatalf("second retrospective: %v", err)
	}
	if got := retroFiles(t, dir); len(got) != 1 {
		t.Fatalf("same body twice wrote %v, want one file", got)
	}
	assertContains(t, stdout.String(), "already recorded: "+filepath.Join(dir, first[0]))

	// The newest one moved to archive/ by a sweep still counts.
	if err := os.MkdirAll(filepath.Join(dir, "archive"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, first[0]), filepath.Join(dir, "archive", first[0])); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if err := runRetrospective(ctx, []string{"sim/alpha", "--body", body}); err != nil {
		t.Fatal(err)
	}
	if got := retroFiles(t, dir); len(got) != 1 {
		t.Fatalf("same body as the archived retro wrote %v, want one file", got)
	}
	assertContains(t, stdout.String(), "already recorded: "+filepath.Join(dir, "archive", first[0]))
}

func TestRetrospectiveWithAChangedBodyWritesASecondFile(t *testing.T) {
	proj := makeLookupProject(t, "sim/alpha", "sim/beta")
	dir := filepath.Join(projectRoot(proj), "retros")
	ctx, stdout, _ := newTestContext(proj, false)
	ctx.Now = steppingClock()
	run := func(slug, body string) {
		t.Helper()
		stdout.Reset()
		if err := runRetrospective(ctx, []string{slug, "--body", body}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stdout.String(), "already recorded") {
			t.Fatalf("retrospective %s %q said already recorded:\n%s", slug, body, stdout)
		}
	}
	run("sim/alpha", "Base workflow: one.")
	run("sim/alpha", "Base workflow: two.")
	if got := retroFiles(t, dir); len(got) != 2 {
		t.Fatalf("a changed body wrote %v, want two files", got)
	}
	// Only the newest counts: going back to the first body is a new retro.
	run("sim/alpha", "Base workflow: one.")
	// Another issue's retro with the same body is its own.
	run("sim/beta", "Base workflow: one.")
	if got := retroFiles(t, dir); len(got) != 4 {
		t.Fatalf("got %v, want four files", got)
	}
}
