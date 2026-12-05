package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// settle is how long replay waits after the load stops before its last
// sample.
var settle = 15 * time.Second

// replaySlug is the sandbox project's slug: its pages are /p/replay/….
const replaySlug = "replay"

type replayOpts struct {
	issues, docs, dir, ref, viewer string
	dur, every                     time.Duration
	dumpAt                         []time.Duration
	rate                           int
	// load overrides the usual load's intervals (tests shrink them).
	load func(*load)
}

func cmdReplay(args []string, out, errw io.Writer) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	var o replayOpts
	fs.StringVar(&o.issues, "issues", "", "the issues tree to copy into the sandbox (never changed: churn writes to the copy)")
	fs.StringVar(&o.docs, "docs", "", "a docs folder to copy beside it")
	fs.StringVar(&o.dir, "dir", "", "a new or empty sandbox folder (default a viewer-memory-* temp dir)")
	fs.StringVar(&o.ref, "ref", "", "build the viewer from this commit instead of the checkout (a control run)")
	fs.StringVar(&o.viewer, "viewer", "", "a viewer binary built with -tags heapdump, instead of building one")
	fs.DurationVar(&o.dur, "for", 2*time.Hour, "how long to replay")
	fs.DurationVar(&o.every, "every", 5*time.Minute, "how often to sample")
	dumpAt := fs.String("dump-at", "", "comma-separated times into the run to take a heap dump at, e.g. 40m,100m")
	fs.IntVar(&o.rate, "rate", 4096, "runtime.MemProfileRate in the viewer: a lower rate gives more dump objects an allocation site")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if o.issues == "" {
		return errors.New("-issues DIR is required (a board's issues tree; replay copies it)")
	}
	for _, f := range strings.Split(*dumpAt, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		d, err := time.ParseDuration(f)
		if err != nil {
			return fmt.Errorf("-dump-at %q: %v", f, err)
		}
		o.dumpAt = append(o.dumpAt, d)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return replay(ctx, o, out, errw)
}

// replay runs the whole thing; the viewer it starts is stopped on every
// return.
func replay(ctx context.Context, o replayOpts, out, errw io.Writer) error {
	sandbox, err := sandboxDir(o.dir)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "sandbox: %s\n", sandbox)
	proj := filepath.Join(sandbox, "proj")
	issues := filepath.Join(proj, "issues")
	if err := copyTree(o.issues, issues); err != nil {
		return fmt.Errorf("copy the issues tree: %v", err)
	}
	docs := ""
	if o.docs != "" {
		docs = filepath.Join(proj, "docs")
		if err := copyTree(o.docs, docs); err != nil {
			return fmt.Errorf("copy the docs: %v", err)
		}
	}
	// The board's workflow.yaml sits beside its issues tree; the viewer
	// falls back to its working directory's.
	if wf, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Clean(o.issues)), "workflow.yaml")); err == nil {
		if err := os.WriteFile(filepath.Join(proj, "workflow.yaml"), wf, 0o644); err != nil {
			return err
		}
	}
	bin := o.viewer
	if bin == "" {
		bin = filepath.Join(sandbox, "issue-viewer")
		fmt.Fprintf(out, "building %s (-tags heapdump)%s\n", bin, map[bool]string{true: " from " + o.ref}[o.ref != ""])
		if err := buildViewer(o.ref, bin, sandbox); err != nil {
			return err
		}
	}
	cfg := filepath.Join(sandbox, "projects.yaml")
	yaml := fmt.Sprintf("projects:\n  - name: \"Replay\"\n    slug: %q\n    issues: %q\n", replaySlug, issues)
	if docs != "" {
		yaml += fmt.Sprintf("    docs: %q\n", docs)
	}
	if err := os.WriteFile(cfg, []byte(yaml), 0o644); err != nil {
		return err
	}

	v, err := startViewer(bin, cfg, proj, sandbox, o.rate)
	if err != nil {
		return err
	}
	defer v.stop()
	fmt.Fprintf(out, "viewer: %s (pid %d, log %s)\n", v.base, v.cmd.Process.Pid, v.logPath)
	cookie, err := v.signIn()
	if err != nil {
		return fmt.Errorf("owner sign-in: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sandbox, "cookie"), []byte(cookie), 0o600); err != nil {
		return err
	}
	c := newClient(v.base, cookie, time.Minute)
	l, err := usualLoad(c, replaySlug, issues)
	if err != nil {
		return err
	}
	if o.load != nil {
		o.load(l)
	}
	fmt.Fprintf(out, "replaying %s over %d issues; sample every %s into samples.csv; viewer-memory sample -base %s -cookie $(cat %s) -pid %d for one more\n",
		o.dur, len(l.slugs), o.every, v.base, filepath.Join(sandbox, "cookie"), v.cmd.Process.Pid)

	csv, err := os.Create(filepath.Join(sandbox, "samples.csv"))
	if err != nil {
		return err
	}
	defer csv.Close()
	fmt.Fprintln(csv, csvHeader)

	runCtx, cancel := context.WithTimeout(ctx, o.dur)
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); l.run(runCtx) }()

	start := time.Now()
	var samples []Sample
	take := func() {
		s, err := c.sample(v.cmd.Process.Pid)
		if err != nil {
			fmt.Fprintf(errw, "sample: %v\n", err)
			return
		}
		s.TMin = float64(time.Since(start).Round(time.Second)) / float64(time.Minute)
		samples = append(samples, s)
		fmt.Fprintln(csv, s.CSV())
		fmt.Fprintf(out, "%s t=%5.1f min live %.2f MB inuse %.2f rss %.0f reqs %d fails %d churned %d\n",
			s.At.Format("15:04:05"), s.TMin, s.LiveMB, s.InuseMB, s.RSSMB, l.reqs.Load(), l.fails.Load(), l.churned.Load())
	}
	dumps := append([]time.Duration(nil), o.dumpAt...)
	sort.Slice(dumps, func(i, j int) bool { return dumps[i] < dumps[j] })
	take()
	tick := time.NewTicker(o.every)
	defer tick.Stop()
	var dumpC <-chan time.Time
	nextDump := func() {
		if len(dumps) == 0 {
			dumpC = nil
			return
		}
		dumpC = time.After(time.Until(start.Add(dumps[0])))
	}
	nextDump()
loop:
	for {
		select {
		case <-runCtx.Done():
			break loop
		case <-tick.C:
			take()
		case <-dumpC:
			file := filepath.Join(sandbox, "dumps", fmt.Sprintf("heap-%05ds.dump", int(dumps[0].Seconds())))
			dumps = dumps[1:]
			nextDump()
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				return err
			}
			if n, err := newClient(v.base, cookie, 10*time.Minute).dump(file); err != nil {
				fmt.Fprintf(errw, "dump: %v\n", err)
			} else {
				fmt.Fprintf(out, "dump: %s (%.1f MB); viewer-memory walk %s -bin %s -site <func>\n", file, mb(uint64(n)), file, bin)
			}
		}
	}
	wg.Wait()
	if ctx.Err() == nil {
		// The load's last requests were cut off client-side; the viewer
		// may still be building their pages. Let it finish before the last
		// reading, or that reading counts their working memory as live.
		select {
		case <-ctx.Done():
		case <-time.After(settle):
			take()
		}
	}
	summarize(samples).print(out)
	fmt.Fprintf(out, "requests %d, failed %d, files churned %d; samples: %s\n", l.reqs.Load(), l.fails.Load(), l.churned.Load(), csv.Name())
	if ctx.Err() != nil {
		return errors.New("interrupted (the viewer is stopped)")
	}
	return nil
}

func sandboxDir(dir string) (string, error) {
	if dir == "" {
		return os.MkdirTemp("", "viewer-memory-")
	}
	if ents, err := os.ReadDir(dir); err == nil && len(ents) > 0 {
		return "", fmt.Errorf("-dir %s is not empty", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return filepath.Abs(dir)
}

// copyTree copies regular files and folders from src to dst.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}

// buildViewer builds ./cmd/issue-viewer with -tags heapdump from the
// checkout, or from ref in a temporary worktree.
func buildViewer(ref, bin, sandbox string) error {
	root, err := gitOut("", "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("run replay from the repository: %v", err)
	}
	src := root
	if ref != "" {
		src = filepath.Join(sandbox, "src")
		if _, err := gitOut(root, "worktree", "add", "--detach", src, ref); err != nil {
			return err
		}
		defer func() { _, _ = gitOut(root, "worktree", "remove", "--force", src) }()
	}
	cmd := exec.Command("go", "build", "-tags", "heapdump", "-o", bin, "./cmd/issue-viewer")
	cmd.Dir = src
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build -tags heapdump ./cmd/issue-viewer: %v\n%s", err, out)
	}
	return nil
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return strings.TrimSpace(string(out)), nil
}

type viewer struct {
	cmd     *exec.Cmd
	base    string
	logPath string
	log     *os.File
	codes   *codeWatch
	exited  chan struct{}
	once    sync.Once
}

// sandboxEnv is the caller's environment without anything that points a
// viewer at the owner's state (ISSUE_VIEWER_*, ISSUE_CLI_*, DF_*, tmux), with
// HOME and the XDG dirs in the sandbox.
func sandboxEnv(sandbox string, rate int) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(k, "ISSUE_VIEWER_"), strings.HasPrefix(k, "ISSUE_CLI_"), strings.HasPrefix(k, "DF_"),
			strings.HasPrefix(k, "TMUX"), strings.HasPrefix(k, "XDG_"), k == "HOME":
			continue
		}
		env = append(env, kv)
	}
	home := filepath.Join(sandbox, "home")
	return append(env,
		"HOME="+home,
		"XDG_STATE_HOME="+filepath.Join(sandbox, "state"),
		"XDG_CONFIG_HOME="+filepath.Join(sandbox, "config"),
		"XDG_DATA_HOME="+filepath.Join(sandbox, "data"),
		"XDG_CACHE_HOME="+filepath.Join(sandbox, "cache"),
		"TMUX_TMPDIR="+filepath.Join(sandbox, "tmux"),
		"ISSUE_VIEWER_MEMPROFILERATE="+strconv.Itoa(rate),
	)
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func startViewer(bin, cfg, dir, sandbox string, rate int) (*viewer, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	if strconv.Itoa(port) == liveViewerPort {
		return nil, fmt.Errorf("refused: got port %s, the live viewer's", liveViewerPort)
	}
	for _, d := range []string{"home", "state", "config", "data", "cache", "tmux"} {
		if err := os.MkdirAll(filepath.Join(sandbox, d), 0o700); err != nil {
			return nil, err
		}
	}
	v := &viewer{base: fmt.Sprintf("http://127.0.0.1:%d", port), logPath: filepath.Join(sandbox, "viewer.log"), exited: make(chan struct{})}
	if v.log, err = os.Create(v.logPath); err != nil {
		return nil, err
	}
	v.codes = &codeWatch{w: v.log}
	v.cmd = exec.Command(bin, "-config", cfg, "-host", "127.0.0.1", "-port", strconv.Itoa(port), "-owner-code", "terminal")
	v.cmd.Dir = dir
	v.cmd.Env = sandboxEnv(sandbox, rate)
	v.cmd.Stdout = v.log
	v.cmd.Stderr = v.codes
	v.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := v.cmd.Start(); err != nil {
		v.log.Close()
		return nil, err
	}
	go func() { _ = v.cmd.Wait(); close(v.exited) }()
	c := newClient(v.base, "", 2*time.Second)
	for deadline := time.Now().Add(90 * time.Second); ; {
		if res, err := c.get("/owner"); err == nil {
			res.Body.Close()
			return v, nil
		}
		select {
		case <-v.exited:
			v.stop()
			return nil, fmt.Errorf("the viewer exited at start; its log: %s", v.logPath)
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			v.stop()
			return nil, fmt.Errorf("the viewer did not answer on %s in 90 s; its log: %s", v.base, v.logPath)
		}
	}
}

// stop ends the viewer and anything it started (its process group).
func (v *viewer) stop() {
	v.once.Do(func() {
		pgid := v.cmd.Process.Pid
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		select {
		case <-v.exited:
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			<-v.exited
		}
		v.log.Close()
	})
}

// signIn runs the owner's sign-in as the playtest runner does: ask for a
// code, read it off the viewer's stderr, pair, keep the cookie.
func (v *viewer) signIn() (string, error) {
	hc := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	post := func(path string, form url.Values) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodPost, v.base+path, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", v.base)
		return hc.Do(req)
	}
	res, err := post("/owner/code", nil)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	var code string
	for deadline := time.Now().Add(10 * time.Second); code == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		code = v.codes.take()
	}
	if code == "" {
		return "", fmt.Errorf("the viewer printed no sign-in code (log %s)", v.logPath)
	}
	res, err = post("/owner/pair", url.Values{"code": {code}})
	if err != nil {
		return "", err
	}
	res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Name == "iv_owner" && c.Value != "" {
			return c.Value, nil
		}
	}
	return "", fmt.Errorf("pair answered %d without a session", res.StatusCode)
}

// ownerCodeLine is the line the viewer prints with -owner-code terminal
// (cmd/playtest reads the same).
var ownerCodeLine = regexp.MustCompile(`Owner sign-in code: (\d{4})-(\d{4})`)

// codeWatch passes the viewer's stderr to its log and keeps the last
// sign-in code.
type codeWatch struct {
	w    io.Writer
	mu   sync.Mutex
	buf  []byte
	code string
}

func (c *codeWatch) Write(p []byte) (int, error) {
	c.mu.Lock()
	c.buf = append(c.buf, p...)
	if m := ownerCodeLine.FindAllSubmatch(c.buf, -1); len(m) > 0 {
		last := m[len(m)-1]
		c.code = string(last[1]) + string(last[2])
	}
	if i := bytes.LastIndexByte(c.buf, '\n'); i >= 0 {
		c.buf = c.buf[i+1:]
	}
	c.mu.Unlock()
	return c.w.Write(p)
}

func (c *codeWatch) take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	code := c.code
	c.code = ""
	return code
}
