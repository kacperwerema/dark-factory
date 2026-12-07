package viewer

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/timing"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// statusCacheServer serves proj with a fake clock on the stand-up cache.
func statusCacheServer(t *testing.T, proj tracker.Project) (*Server, *httptest.Server, func(time.Duration)) {
	t.Helper()
	srv, err := NewServer([]tracker.Project{proj})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	srv.statusCache.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	ts := httptest.NewServer(asOwner(t, srv))
	t.Cleanup(func() { ts.Close(); waitBackground(t, srv) })
	return srv, ts, advance
}

// A repeat GET of status.md or status.json inside 15 s does not build the
// stand-up again; past 15 s it does.
func TestStatusStandUpRepeatIsServedFromTheCache(t *testing.T) {
	withMockTmuxSessions(t, nil)
	proj := scenarioProject(t, "company-scale")
	srv, ts, advance := statusCacheServer(t, proj)
	base := ts.URL + "/p/" + proj.Slug + "/"
	builds := func() int64 { return srv.statusCache.builds.Load() }

	md, _ := timedGet(t, base+"status.md")
	if got := builds(); got != 1 {
		t.Fatalf("first status.md: %d builds, want 1", got)
	}
	advance(14 * time.Second)
	md2, _ := timedGet(t, base+"status.md")
	js, _ := timedGet(t, base+"status.json")
	if got := builds(); got != 1 {
		t.Fatalf("status.md and status.json 14 s after the first: %d builds, want 1 (served from the cache)", got)
	}
	if md2 != md {
		t.Errorf("cached status.md differs from the first:\n%s\n---\n%s", md, md2)
	}
	if !strings.Contains(js, `"project"`) {
		t.Errorf("status.json from the cache is not the model: %s", js)
	}
	advance(2 * time.Second)
	timedGet(t, base+"status.json")
	if got := builds(); got != 2 {
		t.Fatalf("status.json 16 s after the first build: %d builds, want 2 (the cache is 15 s)", got)
	}
}

// A change to an issue file, or a new comment (written into its issue's
// file), drops the cached stand-up at once.
func TestStatusStandUpCacheDropsOnAnIssueChangeOrComment(t *testing.T) {
	withMockTmuxSessions(t, nil)
	proj := scenarioProject(t, "company-scale")
	srv, ts, _ := statusCacheServer(t, proj)
	url := ts.URL + "/p/" + proj.Slug + "/status.md"
	builds := func() int64 { return srv.statusCache.builds.Load() }

	issues, err := tracker.LoadIssues(proj.IssueDir)
	if err != nil || len(issues) == 0 {
		t.Fatalf("scenario board: %d issues, %v", len(issues), err)
	}
	file := issues[0].FilePath

	timedGet(t, url)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(data), "title:", "title: \"Renamed\"\nold_title:", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	timedGet(t, url)
	if got := builds(); got != 2 {
		t.Fatalf("after an issue file changed: %d builds, want 2", got)
	}

	if err := tracker.AddCommentBy(file, 0, "progress: still here", "test", "agent-x"); err != nil {
		t.Fatal(err)
	}
	timedGet(t, url)
	if got := builds(); got != 3 {
		t.Fatalf("after a new comment: %d builds, want 3", got)
	}

	if err := os.WriteFile(filepath.Join(filepath.Dir(file), "brand-new.md"), []byte("---\ntitle: \"New\"\nstatus: \"backlog\"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	timedGet(t, url)
	if got := builds(); got != 4 {
		t.Fatalf("after a new issue file: %d builds, want 4", got)
	}
}

// The repeat stand-up answers under 50 ms on the company-scale scenario
// board (a loaded machine: no slower than the board page).
func TestStatusStandUpRepeatIsFast(t *testing.T) {
	withMockTmuxSessions(t, nil)
	proj := scenarioProject(t, "company-scale")
	_, ts, _ := statusCacheServer(t, proj)
	base := ts.URL + "/p/" + proj.Slug + "/"
	timedGet(t, base+"status.md")
	timedGet(t, base+"board")
	check := timing.Check{Limit: 50 * time.Millisecond, Ratio: 1}
	for _, page := range []string{"status.md", "status.json"} {
		r := check.Run(func() time.Duration { _, d := timedGet(t, base+page); return d },
			func() time.Duration { _, d := timedGet(t, base+"board"); return d })
		r.SkipSaturated(t)
		if r.Slow {
			t.Errorf("repeat %s: %s (baseline: /board)", page, r)
		}
	}
}
