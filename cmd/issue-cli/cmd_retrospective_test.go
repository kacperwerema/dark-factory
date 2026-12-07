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

// TestRetrospectiveRewordedSoonAfterReplacesTheFile is the reel-qa case of
// 2026-12-06: one issue's retro written three times in 20 s, each reworded,
// left three files for the sweep. A changed body at the same status within
// retroRewriteWindow replaces the newest retro in place.
func TestRetrospectiveRewordedSoonAfterReplacesTheFile(t *testing.T) {
	proj := makeLookupProject(t, "sim/alpha", "sim/beta")
	dir := filepath.Join(projectRoot(proj), "retros")
	ctx, stdout, _ := newTestContext(proj, false)
	at := time.Date(2026, 12, 6, 9, 54, 39, 0, time.UTC)
	ctx.Now = func() time.Time { return at }
	run := func(slug, body string) string {
		t.Helper()
		stdout.Reset()
		if err := runRetrospective(ctx, []string{slug, "--body", body}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stdout.String(), "already recorded") {
			t.Fatalf("retrospective %s %q said already recorded:\n%s", slug, body, stdout)
		}
		return stdout.String()
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	run("sim/alpha", "Base workflow: one.")
	first := retroFiles(t, dir)
	at = at.Add(7 * time.Second)
	out := run("sim/alpha", "Base workflow: one, reworded.")
	at = at.Add(13 * time.Second)
	out = run("sim/alpha", "Base workflow: one, reworded again.")
	got := retroFiles(t, dir)
	if len(got) != 1 || got[0] != first[0] {
		t.Fatalf("three writes in 20 s left %v, want the one file %v", got, first)
	}
	assertContains(t, out, "updated: "+filepath.Join(dir, first[0]))
	assertContains(t, out, "its retro of 13s ago at the same status, replaced in place: not a second file")
	saved := read(first[0])
	assertContains(t, saved, "Base workflow: one, reworded again.")
	assertContains(t, saved, "Date: 2026-12-06T09:54:59Z")
	if strings.Contains(saved, "Base workflow: one.\n") {
		t.Fatalf("the replaced body is still there:\n%s", saved)
	}

	// Another issue's retro with the same body is its own.
	run("sim/beta", "Base workflow: one, reworded again.")
	if got := retroFiles(t, dir); len(got) != 2 {
		t.Fatalf("another issue's retro: got %v, want two files", got)
	}
}

func TestRetrospectiveWithAChangedBodyLaterWritesASecondFile(t *testing.T) {
	proj := makeLookupProject(t, "sim/alpha")
	dir := filepath.Join(projectRoot(proj), "retros")
	ctx, stdout, _ := newTestContext(proj, false)
	at := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	ctx.Now = func() time.Time { return at }
	run := func(body string) {
		t.Helper()
		stdout.Reset()
		if err := runRetrospective(ctx, []string{"sim/alpha", "--body", body}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stdout.String(), "updated:") {
			t.Fatalf("retrospective %q replaced a retro, want a new file:\n%s", body, stdout)
		}
	}
	want := 1
	check := func(why string) {
		t.Helper()
		if got := retroFiles(t, dir); len(got) != want {
			t.Fatalf("%s: got %v, want %d files", why, got, want)
		}
	}
	run("Base workflow: one.")
	check("first retro")

	// Past the window: another stop's retro.
	at = at.Add(retroRewriteWindow)
	run("Base workflow: two.")
	want++
	check("a changed body after the window")

	// At another status: another stop's retro, however soon.
	at = at.Add(time.Minute)
	issuePath := filepath.Join(proj.IssueDir, "sim", "alpha.md")
	data, err := os.ReadFile(issuePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(issuePath, []byte(strings.Replace(string(data), `status: "in progress"`, `status: "testing"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	run("Base workflow: three.")
	want++
	check("a changed body at another status")

	// Archived by a sweep: the sweep has read it, so a new file.
	if err := os.MkdirAll(filepath.Join(dir, "archive"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range retroFiles(t, dir) {
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(dir, "archive", name)); err != nil {
			t.Fatal(err)
		}
	}
	at = at.Add(time.Minute)
	run("Base workflow: four.")
	want++
	check("a changed body after the newest was archived")
}
