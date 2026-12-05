package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestPageMetricsReport: the report names the bytes, the node count, the
// best and median load against the baseline, and the load beside them, in
// timing's words when the machine is saturated or overloaded.
func TestPageMetricsReport(t *testing.T) {
	m := pageMetrics{URL: "http://x/p", W: 1280, H: 800,
		Loads:  []pageLoad{{Load: 120, DCL: 80, DocWire: 2048, DocHTML: 8192, Requests: 3, ResWire: 1024, Nodes: 412, Largest: "http://x/p", LargestWire: 2048}, {Load: 100, DCL: 70}, {Load: 300, DCL: 90}},
		Bases:  []pageLoad{{Load: 20}, {Load: 10}, {Load: 15}},
		Before: metricsLoad{4.2, 14, true}, After: metricsLoad{5, 14, true}}
	got := m.String()
	for _, want := range []string{"3 loads, no cache", "3.0 KB over the wire", "document 2.0 KB (8.0 KB HTML), 3 requests 1.0 KB",
		"largest:   2.0 KB http://x/p\n", "DOM nodes: 412", "best 100 ms, median 120 ms", "DOMContentLoaded best 70 ms", "blank baseline best 10 ms (10.0×)", "load 4.2 → 5.0 on 14 cores\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	m.After = metricsLoad{20, 14, true}
	if !strings.Contains(m.String(), "saturated") {
		t.Errorf("load 20 on 14 cores not called saturated: %s", m.String())
	}
	m.After = metricsLoad{60, 14, true}
	if !strings.Contains(m.String(), "overloaded") {
		t.Errorf("load 60 on 14 cores not called overloaded: %s", m.String())
	}
	m.Before, m.After = metricsLoad{}, metricsLoad{}
	if !strings.Contains(m.String(), "load unknown") {
		t.Errorf("no load reading: %s", m.String())
	}
}

// metricsPage has 6 elements (html, head, title, body, div, script) and
// pulls one script.
const metricsPage = `<!doctype html><html><head><title>m</title></head><body><div>hi</div><script src="/a.js"></script></body></html>`

// TestMeasurePageInChrome: a real page's DOM nodes, its request and bytes
// come back from each load, the baseline loads beside it, and the load is
// read before and after.
func TestMeasurePageInChrome(t *testing.T) {
	needChrome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a.js" {
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, "// "+strings.Repeat("x", 4000)+"\n")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, metricsPage)
	}))
	defer srv.Close()
	base := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, baselinePage)
	}))
	defer base.Close()
	b, err := NewBrowser(false, 800, 600)
	if err != nil {
		t.Skip("no Chrome:", err)
	}
	defer b.Close()
	reads := 0
	m, err := measurePage(b, srv.URL, base.URL, 800, 600, 2, func() (float64, int, bool) { reads++; return 1, 14, true })
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Loads) != 2 || len(m.Bases) != 2 || reads != 2 {
		t.Fatalf("loads %d, bases %d, load reads %d; want 2, 2, 2", len(m.Loads), len(m.Bases), reads)
	}
	for i, l := range m.Loads {
		// Both loads skip the cache, so each pulls the script again.
		if l.Nodes != 6 || l.Requests != 1 || l.ResWire < 4000 || l.DocHTML != int64(len(metricsPage)) || l.Load <= 0 {
			t.Errorf("load %d = %+v; want 6 nodes, 1 request of ≥ 4000 B, %d B HTML, a load time", i, l, len(metricsPage))
		}
		// The 4 KB script outweighs the 120 B document.
		if l.Largest != srv.URL+"/a.js" || l.LargestWire < 4000 {
			t.Errorf("load %d largest = %q %d B; want %s/a.js of ≥ 4000 B", i, l.Largest, l.LargestWire, srv.URL)
		}
	}
	if m.Bases[0].Nodes == 0 || m.Bases[0].Requests != 0 {
		t.Errorf("baseline = %+v", m.Bases[0])
	}
}

// TestPageWeightPrintsBytesNodesAndLoad: make page-weight URL=/p/demo/ on
// a served scenario board (the basic scenario, started for real) prints
// positive bytes, DOM nodes and load time and names the largest response,
// a URL on that board.
func TestPageWeightPrintsBytesNodesAndLoad(t *testing.T) {
	needChrome(t)
	bins := buildTestBinaries(t)
	sc, err := StartScenario(filepath.Join(repoDir(t), "playtest", "scenarios"), "basic", bins, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Stop(false)
	repo := t.TempDir()
	standInRecord(t, repo, sc.Base, "")
	var out, errw bytes.Buffer
	if code := cmdMetrics(repo, opts{url: "/p/demo/", rounds: 1}, &out, &errw); code != 0 {
		t.Fatalf("page-weight exit %d: %s", code, errw.String())
	}
	got := out.String()
	num := func(re string) float64 {
		m := regexp.MustCompile(re).FindStringSubmatch(got)
		if m == nil {
			t.Fatalf("no %s in:\n%s", re, got)
		}
		v, _ := strconv.ParseFloat(m[1], 64)
		return v
	}
	for name, v := range map[string]float64{
		"bytes":     num(`bytes:\s+([\d.]+) (?:KB|B) over the wire`),
		"DOM nodes": num(`DOM nodes: (\d+)`),
		"load":      num(`load:\s+best (\d+) ms`),
	} {
		if v <= 0 {
			t.Errorf("%s = %v, want > 0:\n%s", name, v, got)
		}
	}
	if m := regexp.MustCompile(`largest:\s+[\d.]+ (?:KB|B) (\S+)`).FindStringSubmatch(got); m == nil || !strings.HasPrefix(m[1], sc.Base+"/") {
		t.Errorf("largest response not a URL on %s:\n%s", sc.Base, got)
	}
}
