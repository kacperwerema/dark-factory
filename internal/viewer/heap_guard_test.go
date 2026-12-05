package viewer

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The heap guard (ui/a-heap-growth-guard-for-the-viewer-…): the viewer runs
// for days, so a cache that keeps old issues would show only a day later
// as RSS in the tick. The guard touches every issue file of a board round
// after round, requests the pages a board tab polls, and holds the live
// heap after GC to a bound. It measures in a child process of the test
// binary, so no other test's allocations count.

const (
	// heapGuardIssues files of heapGuardFileKB each: the live board's
	// median issue is about 13 KB.
	heapGuardIssues = 200
	heapGuardFileKB = 13
	// heapGuardWarm rounds fill the caches before the first reading,
	// heapGuardRounds are measured after it.
	heapGuardWarm   = 2
	heapGuardRounds = 10
	// heapGuardBoundMB is the most the live heap may grow over the
	// measured rounds. One round rewrites 200 × 13 KB = 2.6 MB of files, so
	// a holder of each round's old copies grows by 26 MB or more.
	heapGuardBoundMB = 4.0
)

// heapGuardResult is what the helper prints as its last line.
type heapGuardResult struct {
	BeforeMB float64 `json:"before_mb"`
	AfterMB  float64 `json:"after_mb"`
}

func (r heapGuardResult) GrowthMB() float64 { return r.AfterMB - r.BeforeMB }

const heapGuardMark = "heap-guard: "

// runHeapGuard runs the helper in a child process; retain makes it keep
// every round's parsed issues (old issue-file copies left reachable, the
// shape report o-20261127-3c71 feared).
func runHeapGuard(t *testing.T, retain bool) heapGuardResult {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHeapGuardHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "HEAP_GUARD_HELPER=1", "HEAP_GUARD_DIR="+t.TempDir())
	if retain {
		cmd.Env = append(cmd.Env, "HEAP_GUARD_RETAIN=1")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("heap guard helper: %v\n%s", err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(line, heapGuardMark); ok {
			var r heapGuardResult
			if err := json.Unmarshal([]byte(rest), &r); err != nil {
				t.Fatalf("heap guard line %q: %v", line, err)
			}
			return r
		}
	}
	t.Fatalf("heap guard helper printed no %q line:\n%s", heapGuardMark, out)
	return heapGuardResult{}
}

// TestViewerHeapStaysFlatOverFileTouches: touching every issue file ten
// times through the board's handlers grows the live heap by under
// heapGuardBoundMB.
func TestViewerHeapStaysFlatOverFileTouches(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEAP_GUARD_HELPER") != "" {
		return
	}
	r := runHeapGuard(t, false)
	t.Logf("live heap after GC: %.1f → %.1f MB (%+.1f MB over %d rounds of %d files)", r.BeforeMB, r.AfterMB, r.GrowthMB(), heapGuardRounds, heapGuardIssues)
	if r.GrowthMB() >= heapGuardBoundMB {
		t.Errorf("the viewer's live heap grew %.1f → %.1f MB (%+.1f MB, bound %.0f MB) over %d rounds of touching %d issue files: something keeps old issues reachable. "+
			"Find the holder: HEAP_GUARD_HELPER=1 HEAP_GUARD_DIR=$(mktemp -d) go test ./internal/viewer -run '^TestHeapGuardHelper$' -memprofile mem.out && go tool pprof -sample_index=inuse_space mem.out",
			r.BeforeMB, r.AfterMB, r.GrowthMB(), heapGuardBoundMB, heapGuardRounds, heapGuardIssues)
	}
}

// TestHeapGuardCatchesARetainer: the same loop with a holder that keeps
// each round's parsed issues goes over the bound, so the guard bites.
func TestHeapGuardCatchesARetainer(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEAP_GUARD_HELPER") != "" {
		return
	}
	r := runHeapGuard(t, true)
	t.Logf("with a retainer: %.1f → %.1f MB (%+.1f MB)", r.BeforeMB, r.AfterMB, r.GrowthMB())
	if r.GrowthMB() < heapGuardBoundMB {
		t.Errorf("a holder of every round's issues grew the live heap only %+.1f MB, under the %.0f MB bound: the guard would miss that leak", r.GrowthMB(), heapGuardBoundMB)
	}
}

// TestHeapGuardHelper is the child process's body: it runs only under
// HEAP_GUARD_HELPER and prints one heapGuardMark line.
func TestHeapGuardHelper(t *testing.T) {
	if os.Getenv("HEAP_GUARD_HELPER") == "" {
		t.Skip("HEAP_GUARD_HELPER unset: the heap guard's child process (TestViewerHeapStaysFlatOverFileTouches runs it)")
	}
	root := os.Getenv("HEAP_GUARD_DIR")
	issueDir := filepath.Join(root, "issues")
	if err := os.MkdirAll(issueDir, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := make([]string, heapGuardIssues)
	filler := strings.Repeat("A paragraph of the issue's body, as long as a real brief's lines are. ", heapGuardFileKB*1024/70)
	for i := range paths {
		paths[i] = filepath.Join(issueDir, fmt.Sprintf("guard-issue-%03d.md", i))
		body := fmt.Sprintf("---\ntitle: \"Guard issue %03d\"\nstatus: \"backlog\"\nsystem: \"UI\"\ntype: \"bugfix\"\n---\n## Why\n\n%s\n", i, filler)
		if err := os.WriteFile(paths[i], []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	proj := tracker.Project{Name: "Guard", Slug: "guard", IssueDir: issueDir, WorkflowFile: repoWorkflow(t)}
	srv, err := NewServer([]tracker.Project{proj})
	if err != nil {
		t.Fatal(err)
	}
	h := asOwner(t, srv)
	get := func(path string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host, req.RemoteAddr = "127.0.0.1", "127.0.0.1:50000" // the viewer answers loopback only
		h.ServeHTTP(w, req)
		if w.Code >= 500 {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	var kept [][]*tracker.Issue
	retain := os.Getenv("HEAP_GUARD_RETAIN") != ""
	stamp := time.Now()
	round := func(n int) {
		stamp = stamp.Add(2 * time.Second) // a new mtime each round, whatever the clock's grain
		for _, p := range paths {
			f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(f, "touch %d\n", n)
			f.Close()
			if err := os.Chtimes(p, stamp, stamp); err != nil {
				t.Fatal(err)
			}
		}
		for _, page := range []string{"/p/guard/", "/p/guard/needs-you", "/p/guard/hash", "/p/guard/issues.json",
			"/p/guard/issue/guard-issue-007", "/p/guard/issue/guard-issue-150"} {
			get(page)
		}
		if retain {
			issues, err := proj.LoadIssues()
			if err != nil {
				t.Fatal(err)
			}
			kept = append(kept, issues)
		}
	}
	liveMB := func() float64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return float64(m.HeapAlloc) / (1 << 20)
	}
	for i := 0; i < heapGuardWarm; i++ {
		round(i)
	}
	kept = nil
	r := heapGuardResult{BeforeMB: liveMB()}
	for i := 0; i < heapGuardRounds; i++ {
		round(heapGuardWarm + i)
	}
	r.AfterMB = liveMB()
	// Both readings hold the server: dead after the loop, it and its
	// caches would be collected before the second one.
	runtime.KeepAlive(srv)
	runtime.KeepAlive(h)
	runtime.KeepAlive(kept)
	line, _ := json.Marshal(r)
	fmt.Println(heapGuardMark + string(line))
}
