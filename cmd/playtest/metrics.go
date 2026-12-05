package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"github.com/kacperwerema/dark-factory/internal/timing"
)

// One page's weight and speed in the runner's Chrome (make page-metrics
// URL=…, or make page-weight): the bytes it pulls and its largest
// response, its DOM node count and its load time. Load
// time is a number only beside the machine's load, so it is measured the
// way timing.Check measures: several rounds, each the page and then a
// blank baseline page served from this process, bests compared, and the
// load average and core count printed beside them.

// metricsRounds is how many loads a measurement takes by default: enough
// that a burst of load misses at least one.
const metricsRounds = 5

// baselinePage is the baseline: what Chrome alone costs to open a page.
const baselinePage = "<!doctype html><title>baseline</title><p>baseline</p>"

// pageLoad is what one load of a page measured (pageLoadJS).
type pageLoad struct {
	// Load and DCL are the navigation's loadEventEnd and
	// domContentLoadedEventEnd, in ms from its start.
	Load, DCL float64
	// DocWire and DocHTML are the document's bytes over the wire (headers
	// included) and decoded.
	DocWire, DocHTML int64
	// Requests and ResWire are the subresources fetched by the load event
	// and their bytes over the wire; a poll after it is left out.
	Requests int
	ResWire  int64
	// Nodes is the DOM's element count at the load event.
	Nodes int
	// Largest and LargestWire are the largest response by bytes over the
	// wire, the document included, among those ended by the load event:
	// where a heavy page's weight is.
	Largest     string
	LargestWire int64
}

// pageLoadJS reads one load from the Performance API; Workshop pages poll,
// so a resource that ended after the load event is not counted.
const pageLoadJS = `(function () {
  var n = performance.getEntriesByType('navigation')[0];
  if (!n || !n.loadEventEnd) return JSON.stringify(null);
  var reqs = 0, wire = 0, big = n.name, bigWire = n.transferSize || 0;
  performance.getEntriesByType('resource').forEach(function (r) {
    if (r.responseEnd > n.loadEventEnd) return;
    reqs++; wire += r.transferSize || 0;
    if ((r.transferSize || 0) > bigWire) { big = r.name; bigWire = r.transferSize; }
  });
  return JSON.stringify({Load: n.loadEventEnd, DCL: n.domContentLoadedEventEnd,
    DocWire: n.transferSize || 0, DocHTML: n.decodedBodySize || 0,
    Requests: reqs, ResWire: wire, Nodes: document.getElementsByTagName('*').length,
    Largest: big, LargestWire: bigWire});
})()`

// metricsLoad is one reading of the machine's load.
type metricsLoad struct {
	Avg1  float64
	Cores int
	OK    bool
}

func readMetricsLoad(read func() (float64, int, bool)) metricsLoad {
	a, c, ok := read()
	return metricsLoad{a, c, ok}
}

// pageMetrics is a page's measurement: every round's load of it and of
// the baseline, and the machine's load before and after.
type pageMetrics struct {
	URL          string
	W, H         int
	Loads, Bases []pageLoad
	Before       metricsLoad
	After        metricsLoad
}

func bestMs(ls []pageLoad, f func(pageLoad) float64) float64 {
	if len(ls) == 0 {
		return 0
	}
	v := make([]float64, len(ls))
	for i, l := range ls {
		v[i] = f(l)
	}
	return slices.Min(v)
}

func medianMs(ls []pageLoad, f func(pageLoad) float64) float64 {
	if len(ls) == 0 {
		return 0
	}
	v := make([]float64, len(ls))
	for i, l := range ls {
		v[i] = f(l)
	}
	slices.Sort(v)
	if len(v)%2 == 1 {
		return v[len(v)/2]
	}
	return (v[len(v)/2-1] + v[len(v)/2]) / 2
}

func sizeKB(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KB", float64(n)/1024)
}

func ms(v float64) string { return fmt.Sprintf("%.0f ms", v) }

// loadLine states the machine's load beside the numbers, with timing's
// words for a saturated or overloaded machine.
func (m pageMetrics) loadLine() string {
	if !m.Before.OK && !m.After.OK {
		return "machine: load unknown (no load average on this system)"
	}
	hi := max(m.Before.Avg1, m.After.Avg1)
	cores := max(m.Before.Cores, m.After.Cores)
	s := fmt.Sprintf("machine: load %.1f → %.1f on %d cores", m.Before.Avg1, m.After.Avg1, cores)
	switch {
	case cores > 0 && hi > float64(timing.OverloadFactor*cores):
		s += fmt.Sprintf(" (overloaded, over %d× the cores: these times say little about the page; measure again later)", timing.OverloadFactor)
	case cores > 0 && hi > float64(cores):
		s += " (saturated: compare the page with its baseline, not with a quiet machine's times)"
	}
	return s
}

// String is the report: the page's size from its first load (each load is
// cache-less, so they pull the same bytes), its time as best and median
// against the baseline's best, and the load.
func (m pageMetrics) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "page-metrics %s (%d×%d, %d loads, no cache)\n", m.URL, m.W, m.H, len(m.Loads))
	if len(m.Loads) == 0 {
		return b.String()
	}
	f := m.Loads[0]
	fmt.Fprintf(&b, "  bytes:     %s over the wire: document %s (%s HTML), %d requests %s\n",
		sizeKB(f.DocWire+f.ResWire), sizeKB(f.DocWire), sizeKB(f.DocHTML), f.Requests, sizeKB(f.ResWire))
	if f.Largest != "" {
		fmt.Fprintf(&b, "  largest:   %s %s\n", sizeKB(f.LargestWire), f.Largest)
	}
	fmt.Fprintf(&b, "  DOM nodes: %d\n", f.Nodes)
	load := func(l pageLoad) float64 { return l.Load }
	dcl := func(l pageLoad) float64 { return l.DCL }
	fmt.Fprintf(&b, "  load:      best %s, median %s (DOMContentLoaded best %s)", ms(bestMs(m.Loads, load)), ms(medianMs(m.Loads, load)), ms(bestMs(m.Loads, dcl)))
	if base := bestMs(m.Bases, load); base > 0 {
		fmt.Fprintf(&b, "; blank baseline best %s (%.1f×)", ms(base), bestMs(m.Loads, load)/base)
	}
	b.WriteString("\n  " + m.loadLine() + "\n")
	return b.String()
}

// loadOnce opens url in a fresh browser context with the cache off, waits
// for the load event and reads the load.
func loadOnce(b *Browser, url string, w, h int) (pageLoad, error) {
	var l pageLoad
	p, err := b.NewPage(&Viewport{W: w, H: h})
	if err != nil {
		return l, err
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	noCache := chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		if _, err := cdp.Call(ctx, t, network.Enable, network.EnableParams{}); err != nil {
			return err
		}
		_, err := cdp.Call(ctx, t, network.SetCacheDisabled, network.SetCacheDisabledParams{CacheDisabled: true})
		return err
	})
	if err := p.Do(ctx, noCache, chromedp.Navigate(url), chromedp.WaitReady("body")); err != nil {
		return l, err
	}
	// loadEventEnd is set just after the load event's handlers return.
	var got *pageLoad
	for range 50 {
		if err := p.Eval(ctx, pageLoadJS, &got); err != nil {
			return l, err
		}
		if got != nil {
			return *got, nil
		}
		if err := p.Do(ctx, chromedp.Sleep(20*time.Millisecond)); err != nil {
			return l, err
		}
	}
	return l, fmt.Errorf("no load event within 1 s of the body")
}

// measurePage loads url rounds times, each followed by the baseline, and
// reads the machine's load before and after.
func measurePage(b *Browser, url, baseURL string, w, h, rounds int, read func() (float64, int, bool)) (pageMetrics, error) {
	m := pageMetrics{URL: url, W: w, H: h, Before: readMetricsLoad(read)}
	for range max(rounds, 1) {
		l, err := loadOnce(b, url, w, h)
		if err != nil {
			return m, err
		}
		m.Loads = append(m.Loads, l)
		bl, err := loadOnce(b, baseURL, w, h)
		if err != nil {
			return m, fmt.Errorf("baseline: %v", err)
		}
		m.Bases = append(m.Bases, bl)
	}
	m.After = readMetricsLoad(read)
	return m, nil
}

func cmdMetrics(repo string, o opts, out, errw io.Writer) int {
	head, base, err := resolveShotURL(repo, o.url, o.scenario, o.baseRef)
	if err != nil {
		fmt.Fprintln(errw, "playtest page-metrics:", strings.ReplaceAll(err.Error(), "make shot", "make page-metrics"))
		return 2
	}
	w, h := o.width, o.height
	if w <= 0 {
		w = shotWidth
	}
	if h <= 0 {
		h = shotHeight
	}
	rounds := o.rounds
	if rounds <= 0 {
		rounds = metricsRounds
	}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(rw, baselinePage)
	}))
	defer srv.Close()
	br, err := NewBrowser(false, w, h)
	if err != nil {
		fmt.Fprintln(errw, "playtest page-metrics:", err)
		return 1
	}
	defer br.Close()
	urls := []string{head}
	if base != "" {
		urls = append(urls, base)
	}
	for i, u := range urls {
		m, err := measurePage(br, u, srv.URL, w, h, rounds, timing.MachineLoad)
		if err != nil {
			fmt.Fprintf(errw, "playtest page-metrics: %s: %v\n", u, err)
			return 1
		}
		if i == 1 {
			fmt.Fprintf(out, "base (%s):\n", o.baseRef)
		}
		fmt.Fprint(out, m.String())
	}
	return 0
}
