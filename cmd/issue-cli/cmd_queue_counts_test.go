package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/queue"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// queue list says the same counts as the Status page's Queue: line and
// keeps listing every item; whoami's Queue: line, lead state and queue next
// agree on which items are open: a parked one isn't, though nothing started it.
func TestQueue_CountsOpenStartedParked(t *testing.T) {
	proj := makeAutostartProject(t)
	if err := os.WriteFile(filepath.Join(proj.IssueDir, "shelved.md"), []byte("---\ntitle: \"Shelved\"\nstatus: \"parked\"\n---\n\nBody.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"shelved", "high", "low", "base"} {
		mustQ(t, proj, "add", slug, "--quote", queueWords)
	}
	if err := queue.Update(proj.IssueDir, func(q *queue.Queue) error {
		q.Find("high").State, q.Find("base").State = queue.Started, queue.Started
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	agentrun.HasSession = func(s string) bool { return s == agentrun.Target(proj, "agent-base") } // makeAutostartProject restores it

	out := mustQ(t, proj, "list")
	for _, want := range []string{"Queue: 1 open · 2 started (1 live, 1 no live worker) · 1 parked · 0 done today\n",
		"1. [ ] shelved · issue is parked", "2. [>] high · started, no live worker", "3. [ ] low · ready", "4. [>] base · started, worker live", "Now: start low (item 3;"} {
		assertContains(t, out, want)
	}
	ctx, stdout, _ := newTestContext(proj, true)
	if err := runQueue(ctx, []string{"list"}); err != nil {
		t.Fatal(err)
	}
	var got queueListJSON
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if want := (agentrun.QueueCounts{Open: 1, Started: 2, Live: 1, Parked: 1}); got.Verdict.Counts != want || len(got.Items) != 4 {
		t.Errorf("list --json counts = %+v (%d items), want %+v", got.Verdict.Counts, len(got.Items), want)
	}

	issues, err := tracker.LoadIssues(proj.IssueDir)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, queueLine(ctx, issues), "Queue: 1 open, next low.")
}
