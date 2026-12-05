package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/heapdump"
	"github.com/kacperwerema/dark-factory/internal/slowtier"
	"github.com/kacperwerema/dark-factory/internal/tmuxguard"
)

// TestMain keeps any tmux a sandbox viewer starts off the developer's
// server (internal/tmuxguard).
func TestMain(m *testing.M) {
	cleanup := tmuxguard.Isolate()
	code := m.Run()
	cleanup()
	os.Exit(code)
}

// fakePprof answers the heap page with the live heap only when the GC runs
// in the same request; a sampler that reads it after a separate gc=1 gets
// a number with garbage in it.
func fakePprof(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var heapQueries []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/debug/pprof/heap":
			mu.Lock()
			heapQueries = append(heapQueries, r.URL.RawQuery)
			mu.Unlock()
			q := r.URL.Query()
			alloc := 900 << 20 // live + garbage
			if q.Get("gc") == "1" && q.Get("debug") == "1" {
				alloc = 50 << 20
			}
			fmt.Fprintf(w, "heap profile: 1: 2 [3: 4] @ heap/1048576\n\n# runtime.MemStats\n# Alloc = %d\n# HeapAlloc = %d\n# Sys = %d\n# HeapInuse = %d\n# HeapObjects = 1234\n# NumGC = 7\n", alloc, alloc, 200<<20, 80<<20)
		case "/debug/pprof/goroutine":
			fmt.Fprint(w, "goroutine profile: total 18\n")
		case "/debug/pprof/heapdump":
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts, &heapQueries
}

// AC1: one request carries the GC and the reading.
func TestSampleReadsTheLiveHeapInOneGCRequest(t *testing.T) {
	ts, queries := fakePprof(t)
	var out, errw bytes.Buffer
	if code := run([]string{"sample", "-base", ts.URL, "-cookie", "c"}, &out, &errw); code != 0 {
		t.Fatalf("sample = %d: %s", code, errw.String())
	}
	if len(*queries) != 1 {
		t.Fatalf("heap requests %q, want exactly one", *queries)
	}
	if q := (*queries)[0]; !strings.Contains(q, "gc=1") || !strings.Contains(q, "debug=1") {
		t.Errorf("heap request %q, want gc=1 and debug=1 in it", q)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || lines[0] != csvHeader {
		t.Fatalf("output %q, want the header and one row", out.String())
	}
	f := strings.Split(lines[1], ",")
	if f[3] != "50.00" || f[4] != "80.00" || f[5] != "1234" || f[6] != "200.00" || f[7] != "7" || f[8] != "18" {
		t.Errorf("row %q: want live 50.00, inuse 80.00, objects 1234, sys 200.00, gc 7, goroutines 18", lines[1])
	}
}

// AC1: the live viewer and anything off loopback are refused before a
// request is sent.
func TestSampleAndDumpRefuseTheLiveViewer(t *testing.T) {
	for _, args := range [][]string{
		{"sample", "-base", "http://127.0.0.1:8090"},
		{"sample", "-base", "http://localhost:8090/"},
		{"dump", "-base", "http://127.0.0.1:8090", "-o", filepath.Join(t.TempDir(), "d")},
	} {
		var out, errw bytes.Buffer
		if code := run(args, &out, &errw); code == 0 || !strings.Contains(errw.String(), "8090 is the live viewer") {
			t.Errorf("%q = %d %q, want refused naming the live viewer", args, code, errw.String())
		}
	}
	var out, errw bytes.Buffer
	if code := run([]string{"sample", "-base", "http://factory.example.com:18000"}, &out, &errw); code == 0 || !strings.Contains(errw.String(), "loopback") {
		t.Errorf("public host = %d %q, want refused", code, errw.String())
	}
}

func TestDumpOnAPlainBuildSaysWhichBuild(t *testing.T) {
	ts, _ := fakePprof(t)
	var out, errw bytes.Buffer
	file := filepath.Join(t.TempDir(), "d")
	if code := run([]string{"dump", "-base", ts.URL, "-o", file}, &out, &errw); code == 0 || !strings.Contains(errw.String(), "-tags heapdump") {
		t.Errorf("dump = %d %q, want refused naming -tags heapdump", code, errw.String())
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("a refused dump left a file")
	}
}

func TestUsageWithoutArgs(t *testing.T) {
	var out, errw bytes.Buffer
	if code := run(nil, &out, &errw); code != 2 || !strings.Contains(errw.String(), "replay -issues") || !strings.Contains(errw.String(), "8090") {
		t.Errorf("no args = %d %q, want usage", code, errw.String())
	}
}

// The driver hits every kind of page the board's day has and churns only
// the files it was given.
func TestLoadDrivesTheBoardsMix(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "iv_owner=c" {
			t.Errorf("%s without the owner cookie", r.URL.Path)
		}
		key := r.URL.Path
		switch {
		case strings.HasPrefix(key, "/p/replay/issue/"):
			key = "issue"
		case key == "/p/replay/hash":
			key = "hash"
		case strings.HasPrefix(key, "/p/replay"):
			key = "project page"
		default:
			key = "global"
		}
		mu.Lock()
		hits[key]++
		mu.Unlock()
	}))
	defer ts.Close()
	issues := t.TempDir()
	for _, f := range []string{"a.md", "UI/b.md", ".hidden/c.md"} {
		p := filepath.Join(issues, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("---\ntitle: x\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := usualLoad(newClient(ts.URL, "c", 5*time.Second), replaySlug, issues)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(l.slugs, " ") != "UI/b a" && strings.Join(l.slugs, " ") != "a UI/b" {
		t.Errorf("slugs %q, want a and UI/b (no hidden folder)", l.slugs)
	}
	l.Poll, l.PageEvery, l.RotateEvery = 2*time.Millisecond, 2, 3
	l.IssueEvery, l.GlobalEvery, l.ChurnEvery = 5*time.Millisecond, 7*time.Millisecond, 5*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.run(ctx); close(done) }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		ok := hits["hash"] > 0 && hits["project page"] > 0 && hits["issue"] > 0 && hits["global"] > 0
		mu.Unlock()
		if ok && l.churned.Load() > 0 || time.Now().After(deadline) {
			break
		}
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	for _, k := range []string{"hash", "project page", "issue", "global"} {
		if hits[k] == 0 {
			t.Errorf("no %s request: %v", k, hits)
		}
	}
	if l.churned.Load() == 0 {
		t.Error("no file churned")
	}
	var appended int
	for _, f := range []string{"a.md", "UI/b.md"} {
		b, _ := os.ReadFile(filepath.Join(issues, f))
		appended += strings.Count(string(b), "viewer-memory churn")
	}
	if appended == 0 {
		t.Error("no churn line in the issue files")
	}
	if b, _ := os.ReadFile(filepath.Join(issues, ".hidden/c.md")); strings.Contains(string(b), "churn") {
		t.Error("churn wrote into a hidden folder")
	}
}

// A sawtooth reads as a big swing over a small slope; steady growth as its
// slope.
func TestSummarySlopeAndSwing(t *testing.T) {
	var saw, grow []Sample
	for i := 0; i <= 24; i++ {
		m := float64(i * 5)
		saw = append(saw, Sample{TMin: m, LiveMB: 60 + float64(i%8)})
		grow = append(grow, Sample{TMin: m, LiveMB: 60 + m/60*7.5})
	}
	s := summarize(saw)
	if s.SwingMB() != 7 || s.WarmSlopeMBh > 2 || s.WarmSlopeMBh < -2 {
		t.Errorf("sawtooth: swing %.2f slope %.2f, want swing 7 and a slope near 0", s.SwingMB(), s.WarmSlopeMBh)
	}
	g := summarize(grow)
	if d := g.SlopeMBh - 7.5; d > 0.01 || d < -0.01 {
		t.Errorf("growth: slope %.3f MB/h, want 7.5", g.SlopeMBh)
	}
	var out bytes.Buffer
	summarize(saw[:2]).print(&out)
	if !strings.Contains(out.String(), "no slope after the first 15 min") {
		t.Errorf("a short run's summary %q, want it to say there is no warm slope", out.String())
	}
}

// The sandbox viewer gets none of the owner's state.
func TestSandboxEnvDropsTheOwnersState(t *testing.T) {
	t.Setenv("ISSUE_VIEWER_PROJECT", "atlas")
	t.Setenv("ISSUE_CLI_CONFIG", "/home/someone/.config/x")
	t.Setenv("TMUX", "/tmp/tmux-1/default,1,0")
	t.Setenv("XDG_STATE_HOME", "/home/someone/.local/state")
	env := sandboxEnv("/sb", 4096)
	got := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if _, dup := got[k]; dup {
			t.Errorf("%s set twice", k)
		}
		got[k] = v
	}
	for _, k := range []string{"ISSUE_VIEWER_PROJECT", "ISSUE_CLI_CONFIG", "TMUX"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s reaches the sandbox viewer", k)
		}
	}
	for k, want := range map[string]string{"HOME": "/sb/home", "XDG_STATE_HOME": "/sb/state", "XDG_CONFIG_HOME": "/sb/config", "TMUX_TMPDIR": "/sb/tmux", "ISSUE_VIEWER_MEMPROFILERATE": "4096"} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
}

// AC3 and AC4 end to end: replay builds a -tags heapdump viewer from this
// checkout, signs in, drives it, samples, dumps; walk reads the dump with
// the viewer's symbols; no viewer is left. It builds a viewer (tens of
// seconds), so it runs in the slow tier.
func TestReplayEndToEnd(t *testing.T) {
	slowtier.Only(t, "builds a -tags heapdump viewer and replays it for 30 s; the unit tests beside it cover sample, dump, the driver and the summary")
	issues := t.TempDir()
	for i := 0; i < 20; i++ {
		body := fmt.Sprintf("---\ntitle: \"Issue %d\"\nstatus: \"idea\"\n---\n## Why\n%s\n", i, strings.Repeat("words ", 2000))
		if err := os.WriteFile(filepath.Join(issues, fmt.Sprintf("issue-%02d.md", i)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sandbox := filepath.Join(t.TempDir(), "sb")
	var out, errw bytes.Buffer
	err := replay(context.Background(), replayOpts{
		issues: issues, dir: sandbox, dur: 30 * time.Second, every: 10 * time.Second,
		dumpAt: []time.Duration{15 * time.Second}, rate: 512,
		load: func(l *load) {
			l.Poll, l.IssueEvery, l.GlobalEvery, l.ChurnEvery = 500*time.Millisecond, time.Second, 3*time.Second, time.Second
		},
	}, &out, &errw)
	if err != nil {
		t.Fatalf("replay: %v\n%s\n%s", err, out.String(), errw.String())
	}
	csv, err := os.ReadFile(filepath.Join(sandbox, "samples.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if rows := strings.Count(string(csv), "\n") - 1; rows < 4 {
		t.Errorf("samples.csv has %d rows, want at least 4:\n%s", rows, csv)
	}
	if !strings.Contains(out.String(), "summary: ") || !strings.Contains(out.String(), "failed 0") {
		t.Errorf("output lacks the summary or had failed requests:\n%s", out.String())
	}
	f, err := os.Open(filepath.Join(sandbox, "dumps", "heap-00015s.dump"))
	if err != nil {
		t.Fatalf("no dump: %v\n%s\n%s", err, out.String(), errw.String())
	}
	defer f.Close()
	d, err := heapdump.Read(f)
	if err != nil {
		t.Fatal(err)
	}
	syms, err := heapdump.LoadSymbols(filepath.Join(sandbox, "issue-viewer"), d)
	if err != nil {
		t.Fatal(err)
	}
	if hs := d.Holders("tracker.ParseIssue", syms); len(hs) == 0 {
		t.Error("the dump holds no live ParseIssue objects: the board's issues should be")
	}
	var rep bytes.Buffer
	report(&rep, d, syms, 5, 3, "tracker.ParseIssue", 2)
	if !strings.Contains(rep.String(), "== who holds") {
		t.Errorf("walk report:\n%s", rep.String())
	}
	pid := 0
	fmt.Sscanf(out.String()[strings.Index(out.String(), "(pid "):], "(pid %d", &pid)
	if pid == 0 || syscall.Kill(pid, 0) == nil {
		t.Errorf("viewer pid %d still running after replay", pid)
	}
}
