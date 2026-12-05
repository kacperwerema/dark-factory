package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// liveViewerPort is the owner's own viewer: never sampled, dumped or
// restarted from here.
const liveViewerPort = "8090"

// heapPath reads the heap with a GC in the same request: HeapAlloc right
// after that GC is the live heap. A second request after a separate gc=1
// reads live + garbage since (memory m-49b03b), which is how a stats
// sawtooth once looked like linear growth.
const heapPath = "/debug/pprof/heap?debug=1&gc=1"

// csvHeader is samples.csv's first line.
const csvHeader = "t_min,ts,rss_mb,live_heap_mb,heap_inuse_mb,heap_objects,sys_mb,num_gc,goroutines"

// Sample is one reading.
type Sample struct {
	TMin       float64
	At         time.Time
	RSSMB      float64 // 0 without a pid
	LiveMB     float64
	InuseMB    float64
	Objects    uint64
	SysMB      float64
	NumGC      uint64
	Goroutines int
}

func (s Sample) CSV() string {
	return fmt.Sprintf("%.2f,%s,%.1f,%.2f,%.2f,%d,%.2f,%d,%d", s.TMin, s.At.Format("15:04:05"), s.RSSMB, s.LiveMB, s.InuseMB, s.Objects, s.SysMB, s.NumGC, s.Goroutines)
}

// sandboxOnly refuses the live viewer's port and anything but loopback.
func sandboxOnly(base string) error {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return fmt.Errorf("-base %q: want http://127.0.0.1:<port>", base)
	}
	if u.Port() == liveViewerPort {
		return fmt.Errorf("refused: port %s is the live viewer; measure a sandbox viewer (viewer-memory replay starts one)", liveViewerPort)
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return nil
	}
	return fmt.Errorf("-base %q: profiles answer only on loopback", base)
}

type client struct {
	base   string
	cookie string
	http   *http.Client
}

func newClient(base, cookie string, timeout time.Duration) *client {
	return &client{base: strings.TrimRight(base, "/"), cookie: cookie, http: &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *client) get(path string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "iv_owner", Value: c.cookie})
	}
	return c.http.Do(req)
}

func (c *client) text(path string) (string, error) {
	res, err := c.get(path)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %d %s", path, res.StatusCode, strings.TrimSpace(string(body)))
	}
	return string(body), nil
}

// sample takes one reading; pid > 0 adds RSS.
func (c *client) sample(pid int) (Sample, error) {
	s := Sample{At: time.Now()}
	heap, err := c.text(heapPath)
	if err != nil {
		return s, err
	}
	stats := memStatLines(heap)
	alloc, ok := stats["HeapAlloc"]
	if !ok {
		return s, errors.New("the heap page has no '# HeapAlloc = ' line")
	}
	s.LiveMB = mb(alloc)
	s.InuseMB = mb(stats["HeapInuse"])
	s.Objects = stats["HeapObjects"]
	s.SysMB = mb(stats["Sys"])
	s.NumGC = stats["NumGC"]
	if g, err := c.text("/debug/pprof/goroutine?debug=1"); err == nil {
		s.Goroutines = goroutineTotal(g)
	}
	if pid > 0 {
		s.RSSMB = rssMB(pid)
	}
	return s, nil
}

// memStatLines reads the "# Name = N" lines pprof's heap?debug=1 ends with.
func memStatLines(page string) map[string]uint64 {
	out := map[string]uint64{}
	sc := bufio.NewScanner(strings.NewReader(page))
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "# ")
		if !ok {
			continue
		}
		name, val, ok := strings.Cut(line, " = ")
		if !ok {
			continue
		}
		if n, err := strconv.ParseUint(strings.TrimSpace(val), 10, 64); err == nil {
			out[name] = n
		}
	}
	return out
}

// goroutineTotal reads "goroutine profile: total N".
func goroutineTotal(page string) int {
	first, _, _ := strings.Cut(page, "\n")
	if i := strings.LastIndex(first, " "); i >= 0 {
		n, _ := strconv.Atoi(first[i+1:])
		return n
	}
	return 0
}

func rssMB(pid int) float64 {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	kb, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	return kb / 1024
}

func mb(b uint64) float64 { return float64(b) / (1 << 20) }

func cmdSample(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("sample", flag.ContinueOnError)
	base := fs.String("base", "", "the sandbox viewer, http://127.0.0.1:<port>")
	cookie := fs.String("cookie", "", "the sandbox viewer's iv_owner cookie")
	pid := fs.Int("pid", 0, "the viewer's pid, for RSS")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := sandboxOnly(*base); err != nil {
		return err
	}
	s, err := newClient(*base, *cookie, time.Minute).sample(*pid)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, csvHeader)
	fmt.Fprintln(out, s.CSV())
	return nil
}

func cmdDump(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("dump", flag.ContinueOnError)
	base := fs.String("base", "", "the sandbox viewer, http://127.0.0.1:<port>")
	cookie := fs.String("cookie", "", "the sandbox viewer's iv_owner cookie")
	file := fs.String("o", "", "where to write the dump")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return errors.New("-o FILE is required")
	}
	if err := sandboxOnly(*base); err != nil {
		return err
	}
	n, err := newClient(*base, *cookie, 10*time.Minute).dump(*file)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: %.1f MB (viewer-memory walk %s)\n", *file, mb(uint64(n)), *file)
	return nil
}

// dump saves a heap dump to file.
func (c *client) dump(file string) (int64, error) {
	res, err := c.get("/debug/pprof/heapdump")
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return 0, errors.New("this viewer has no heap dump route: it is not a -tags heapdump build (go build -tags heapdump ./cmd/issue-viewer; viewer-memory replay builds one)")
	}
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return 0, fmt.Errorf("GET /debug/pprof/heapdump: %d %s", res.StatusCode, strings.TrimSpace(string(body)))
	}
	f, err := os.Create(file)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, res.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return n, err
}
