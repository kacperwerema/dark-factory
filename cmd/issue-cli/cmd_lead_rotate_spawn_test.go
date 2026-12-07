package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/leadstate"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The CEO's spawn command has no --department; a department lead's names
// its department's key.
func TestLeadSpawnCommandNamesTheDepartment(t *testing.T) {
	proj := &tracker.Project{Slug: "acme", Departments: []tracker.Department{{Name: "Marketing"}}}
	if got := leadSpawnCommand(proj, tracker.LeadSessionName(proj)); got != "issue-cli lead spawn" {
		t.Errorf("the CEO's: %q", got)
	}
	lead := tracker.DepartmentLeadName(proj, "Marketing")
	if got, want := leadSpawnCommand(proj, lead), "issue-cli lead spawn --department "+tracker.DepartmentKey("Marketing"); got != want {
		t.Errorf("%s's: %q, want %q", lead, got, want)
	}
	if got := leadSpawnCommand(proj, "lead-nobody"); got != "issue-cli lead spawn" {
		t.Errorf("a name no department has: %q", got)
	}
}

// startRotateFinisher runs this binary again, detached, with lead rotate
// --finish and its output in lead/<lead>.rotate.log. The child here is the
// stand-in viewer (ISSUE_CLI_TEST_AS_VIEWER), which refuses the arguments
// and exits at once, so no lead is touched.
func TestStartRotateFinisherLogsToTheStateDir(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("ISSUE_CLI_TEST_AS_VIEWER", "1")
	proj := &tracker.Project{Slug: "acme", IssueDir: filepath.Join(t.TempDir(), "issues")}
	if err := startRotateFinisher(proj, "lead-acme", ""); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(leadstate.Dir(), "lead-acme.rotate.log")
	if !strings.HasPrefix(logPath, state) {
		t.Fatalf("log %s is outside the state dir %s", logPath, state)
	}
	var got string
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		data, _ := os.ReadFile(logPath)
		if got = string(data); strings.Contains(got, "stand-in viewer: want") {
			return
		}
	}
	t.Fatalf("the finisher's output never reached %s: %q", logPath, got)
}

// It reports a state dir it cannot create.
func TestStartRotateFinisherRefusesAnUnwritableStateDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o644)
	t.Setenv("XDG_STATE_HOME", file)
	t.Setenv("ISSUE_CLI_TEST_AS_VIEWER", "1")
	if err := startRotateFinisher(&tracker.Project{Slug: "acme"}, "lead-acme", ""); err == nil {
		t.Fatal("a state dir under a file: no error")
	}
}
