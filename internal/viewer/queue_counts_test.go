package viewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/autostart"
	"github.com/kacperwerema/dark-factory/internal/queue"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The Queue: line and card count open, started (with and without a live
// worker) and parked items, and name as next only an item that can start:
// the live board's line named an item started two days before and counted
// five parked ones as active.
func TestQueueLineCountsWhatCanStart(t *testing.T) {
	proj := setupYOLOProject(t)
	withMockTmuxSessions(t, nil)
	withMockTmuxHasSession(t, func(s string) bool { return strings.Contains(s, "agent-running") })
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	orig, origLoad := autostart.ReadMemory, autostart.ReadLoad
	autostart.ReadMemory = func() autostart.Memory { return autostart.Memory{Found: true, Used: 31, CanStart: true} }
	autostart.ReadLoad = func() autostart.CPU { return autostart.CPU{Found: true, Avg1: 4, Avg5: 4, Cores: 14} }
	t.Cleanup(func() { autostart.ReadMemory, autostart.ReadLoad = orig, origLoad })
	for slug, status := range map[string]string{"stale": "backlog", "running": "backlog", "shelved": "parked", "shelved-open": "parked"} {
		body := "---\ntitle: \"" + slug + "\"\nstatus: \"" + status + "\"\n---\n\nBody.\n"
		if err := os.WriteFile(filepath.Join(proj.IssueDir, slug+".md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(fn func(q *queue.Queue)) {
		t.Helper()
		if err := queue.Update(proj.IssueDir, func(q *queue.Queue) error { fn(q); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	edit(func(q *queue.Queue) {
		for _, slug := range []string{"stale", "running", "shelved", "shelved-open", "shop"} {
			q.Add(queue.Item{Slug: slug, Quote: "go"}, queue.Where{}, now)
		}
		for _, slug := range []string{"stale", "running", "shelved"} {
			q.Find(slug).State = queue.Started
		}
	})
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()
	line := func() string {
		t.Helper()
		for _, l := range strings.Split(pageGet(t, ts.URL+"/p/yp/status.md"), "\n") {
			if strings.HasPrefix(l, "Queue: ") {
				return l
			}
		}
		return ""
	}

	const counts = "1 open · 2 started (1 live, 1 no live worker) · 2 parked"
	if got, want := line(), "Queue: "+counts+" · 0 done today · next shop · now: "; !strings.HasPrefix(got, want) {
		t.Errorf("Queue: line\n got %s\nwant %s…", got, want)
	}
	page := pageGet(t, ts.URL+"/p/yp/status")
	for _, want := range []string{`data-testid="status.queue.counts">` + counts + "<", `data-testid="status.queue.item.1"`, `data-testid="status.queue.item.5"`, "issue is parked"} {
		if !strings.Contains(page, want) {
			t.Errorf("Queue card lacks %q", want)
		}
	}
	if page := pageGet(t, ts.URL+"/crew"); !strings.Contains(page, "1 open") {
		t.Error("the Crew page's queue count isn't the open items")
	}

	// The open item held by a blocker: counted as blocked, named nowhere.
	edit(func(q *queue.Queue) { q.Find("shop").BlockedOn = []string{"stale"} })
	if got := line(); !strings.HasPrefix(got, "Queue: 1 open (1 blocked) · 2 started") || !strings.Contains(got, " · none of the open can start · ") {
		t.Errorf("blocked: %s", got)
	}
	// Nothing open: the line says so.
	edit(func(q *queue.Queue) { q.Find("shop").State = queue.Started })
	if got := line(); !strings.HasPrefix(got, "Queue: 0 open · 3 started (1 live, 2 no live worker) · 2 parked") || !strings.Contains(got, " · none open · now: hold: nothing open in the queue") {
		t.Errorf("nothing open: %s", got)
	}
}
