package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sessionText(issue string, ids ...string) string {
	b := "session: x\nissue: " + issue + "\nscenario: basic\nsteps:\n"
	for _, id := range ids {
		b += "  - id: " + id + "\n    title: t\n    checks: [{ visible: issues.page }]\n"
	}
	return b
}

// A step added on a work branch to another issue's session is an error on
// its line; the branch's own sessions, unchanged steps, a renamed session,
// main and a detached HEAD give none.
func TestForeignSteps(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "core.hooksPath=/dev/null", "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	dir := filepath.Join(repo, "playtest", "sessions")
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found := func() string {
		t.Helper()
		all, errs := LoadSessions(dir)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		var lines []string
		for _, e := range ForeignSteps(repo, dir, all) {
			lines = append(lines, e.Error())
		}
		return strings.Join(lines, "\n")
	}
	write("other", sessionText("ui/other", "TP1", "TP2"))
	write("mine", sessionText("ui/mine", "TP1"))
	git("init", "-q", "-b", "main")
	git("add", "-A")
	git("commit", "-q", "-m", "x")

	write("other", sessionText("ui/other", "TP1", "TP2", "TP3"))
	if got := found(); got != "" {
		t.Errorf("on main: %s", got)
	}
	git("checkout", "-q", "--detach")
	if got := found(); got != "" {
		t.Errorf("detached: %s", got)
	}
	git("checkout", "-q", "-b", "work/ui/mine")
	got := found()
	if !strings.Contains(got, "other.yaml:11: step TP3 is added to the session of ui/other, but this branch works on ui/mine") || strings.Count(got, "\n") != 0 {
		t.Errorf("want TP3 alone flagged on line 11, got:\n%s", got)
	}

	// Committed it is flagged the same; ux-test and check refuse before a run.
	git("add", "-A")
	git("commit", "-q", "-m", "y")
	if found() != got {
		t.Errorf("committed: %s", found())
	}
	var out, errw strings.Builder
	o := opts{repo: repo, sessions: dir, scenarios: filepath.Join(repoDir(t), "playtest", "scenarios")}
	if code := cmdUXTest(repo, o, &out, &errw); code != 1 || !strings.Contains(errw.String(), "step TP3 is added") {
		t.Errorf("ux-test = %d, want 1 before any run: %s%s", code, &out, &errw)
	}

	// The steps of a renamed session move with it; the own session takes new.
	if err := os.Remove(filepath.Join(dir, "other.yaml")); err != nil {
		t.Fatal(err)
	}
	write("renamed", sessionText("UI/Other", "TP2", "TP1"))
	write("mine", sessionText("ui/mine", "TP1", "TP9"))
	if got := found(); got != "" {
		t.Errorf("renamed session and own step: %s", got)
	}
}
