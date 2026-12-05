package agentrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func idleFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "panes", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The three idle panes of 2026-11-23 (a grey suggestion, a typed-looking
// one, an empty box) are idle prompts; a working pane, a dialog, a prompt
// and a pane with no input box are not.
func TestIdlePrompt(t *testing.T) {
	for _, name := range []string{"claude-idle-research", "claude-idle-documentation", "claude-idle-in-progress"} {
		if key, ok := IdlePrompt(idleFixture(t, name)); !ok || key == "" {
			t.Errorf("%s: not idle", name)
		}
	}
	for _, name := range []string{"claude-working", "claude-approval", "claude-question", "claude-create", "codex-approval"} {
		if _, ok := IdlePrompt(idleFixture(t, name)); ok {
			t.Errorf("%s: read as idle", name)
		}
	}
	if _, ok := IdlePrompt("$ ls\nfoo\n$ \n"); ok {
		t.Error("a shell read as idle")
	}
	// The box's own text is no part of the spell: a new suggestion is the
	// same spell, a new turn above it is a new one.
	pane := idleFixture(t, "claude-idle-research")
	k1, _ := IdlePrompt(pane)
	k2, _ := IdlePrompt(strings.Replace(pane, "transition to the next status", "run the tests", 1))
	k3, _ := IdlePrompt(strings.Replace(pane, "done 6:36 AM", "done 6:58 AM", 1))
	if k1 != k2 || k1 == k3 {
		t.Errorf("keys: %s %s %s", k1, k2, k3)
	}
}

// idleScan stubs one live worker showing pane and returns a scan at a
// given time with its issue at status.
func idleScan(t *testing.T, pane *string, status string) func(at time.Time) []IdleWorker {
	t.Helper()
	root := t.TempDir()
	proj := &tracker.Project{Slug: "proj", IssueDir: filepath.Join(root, "issues"), WorkDir: root}
	origList, origCap := ListSessions, CapturePane
	t.Cleanup(func() { ListSessions, CapturePane = origList, origCap })
	ListSessions = func() []Session { return []Session{{Name: "agent-x"}} }
	CapturePane = func(string) (string, error) { return *pane, nil }
	return func(at time.Time) []IdleWorker {
		return ScanIdle(proj, root, at, func(s string) (string, bool) { return status, status != "" })
	}
}

// AC1: a worker at its idle prompt with its issue in progress is reported
// after IdleLimit, not before, and a pane that worked in between starts a
// new spell.
func TestScanIdleReportsAfterTheLimit(t *testing.T) {
	pane := idleFixture(t, "claude-idle-in-progress")
	scan := idleScan(t, &pane, "in progress")
	t0 := time.Date(2026, 11, 23, 11, 30, 0, 0, time.Local)
	if got := scan(t0); len(got) != 0 {
		t.Fatalf("first sight: %+v", got)
	}
	if got := scan(t0.Add(IdleLimit - time.Minute)); len(got) != 0 {
		t.Fatalf("at 14 min: %+v", got)
	}
	got := scan(t0.Add(IdleLimit))
	if len(got) != 1 || got[0].Session != "agent-x" || got[0].Words() != "idle at its prompt for 15 min at in progress" {
		t.Fatalf("at 15 min: %+v", got)
	}
	pane = idleFixture(t, "claude-working")
	if got := scan(t0.Add(IdleLimit + time.Minute)); len(got) != 0 {
		t.Fatalf("working: %+v", got)
	}
	pane = idleFixture(t, "claude-idle-in-progress")
	if got := scan(t0.Add(IdleLimit + 2*time.Minute)); len(got) != 0 {
		t.Fatalf("a new spell counted the old one: %+v", got)
	}
}

// A worker whose issue waits on someone is never scanned, and a re-prompt
// at a status marks the later spells at it as the lead's.
func TestScanIdleSkipsWaitingAndMarksReprompts(t *testing.T) {
	pane := idleFixture(t, "claude-idle-documentation")
	waiting := idleScan(t, &pane, "")
	t0 := time.Date(2026, 11, 21, 16, 2, 0, 0, time.Local)
	waiting(t0)
	if got := waiting(t0.Add(48 * time.Hour)); len(got) != 0 {
		t.Fatalf("waiting on the owner: %+v", got)
	}
	scan := idleScan(t, &pane, "documentation")
	scan(t0)
	got := scan(t0.Add(IdleLimit))
	if len(got) != 1 || got[0].Reprompted {
		t.Fatalf("%+v", got)
	}
}
