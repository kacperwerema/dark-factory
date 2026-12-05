package viewer

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	_ "github.com/kacperwerema/dark-factory/internal/proof" // registers the criteria_proven check for transition previews
	"github.com/kacperwerema/dark-factory/internal/push"
	"github.com/kacperwerema/dark-factory/internal/recent"
	"github.com/kacperwerema/dark-factory/internal/restrace"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/viewerstate"
)

// Version is the build's version: cmd/issue-viewer sets it from its own
// main.Version, which the Makefile stamps with -ldflags "-X main.Version=…".
var Version = "dev"

const (
	// readHeaderTimeout bounds a client trickling headers (Slowloris).
	readHeaderTimeout = 5 * time.Second
	// readTimeout covers the body too; uploads are the largest requests.
	readTimeout = 30 * time.Second
	// writeTimeout bounds a whole handler; the slowest shell out to gh.
	writeTimeout = 60 * time.Second
	// idleTimeout closes keep-alive connections the board's polling left open.
	idleTimeout = 120 * time.Second
	// shutdownGrace is how long a signal waits for in-flight requests and
	// background work before the process exits anyway.
	shutdownGrace = 10 * time.Second
)

// machineReadingKeep spans one page: its parts ask tmux, mem-guard and the
// load several times, and the map asks once per project. Set in Run, not
// run: a test binary always reads afresh.
const machineReadingKeep = 500 * time.Millisecond

// machineReadingWindow is machineReadingKeep, or 0 in a scenario viewer
// (recent.OffEnv).
func machineReadingWindow() time.Duration {
	if os.Getenv(recent.OffEnv) == "1" {
		return 0
	}
	return machineReadingKeep
}

// Run is the viewer's command line: it parses args (flags, no program
// name), serves until SIGINT or SIGTERM and returns why it stopped.
// cmd/issue-viewer is its main.
func Run(args []string) error {
	recent.Keep(machineReadingWindow())
	return run(args)
}

// runFlags are the viewer's command-line flags; fs is the parsed set, for
// flagSet.
type runFlags struct {
	fs                                   *flag.FlagSet
	configFile, dir, docsDir, host       *string
	ownerCode                            *string
	port                                 *int
	versionFlag, debugFlag, recordViewer *bool
}

func newRunFlags() runFlags {
	fs := flag.NewFlagSet("issue-viewer", flag.ContinueOnError)
	return runFlags{
		fs:           fs,
		configFile:   fs.String("config", "", "Path to projects.yaml config file (multi-project mode)"),
		dir:          fs.String("dir", "./issues", "Directory containing issue markdown files (single-project mode)"),
		docsDir:      fs.String("docs", "./docs", "Directory containing documentation markdown files (single-project mode)"),
		host:         fs.String("host", defaultHost, "Interface to listen on; anything but loopback exposes agent dispatch to the network"),
		port:         fs.Int("port", 8080, "Port to listen on"),
		versionFlag:  fs.Bool("version", false, "Print version and exit"),
		ownerCode:    fs.String("owner-code", "auto", "Where the owner sign-in code is shown: dialog (macOS), terminal (this viewer's stderr), or auto (the dialog, else the terminal)"),
		debugFlag:    fs.Bool("debug", false, "Trace every start and stop of an outside resource (Chrome, tmux, worktrees, agent CLIs, per_run tools) to the state dir's trace/resources.jsonl, as DF_TRACE=resources does"),
		recordViewer: fs.Bool("record-viewer", false, "Record this viewer in viewer.json even when it looks like a sandbox (default: a temp-folder config or another live viewer's record leaves the file alone)"),
	}
}

// runConfig is what the viewer serves: its projects and what projects.yaml
// adds (all empty in single-project mode). absConfig is the config's
// absolute path.
type runConfig struct {
	projects                                             []tracker.Project
	configuredHosts                                      []string
	identityCfg                                          *tracker.IdentityConfig
	absConfig, engine, telemetryData, githubTokenCommand string
}

func run(args []string) error {
	f := newRunFlags()
	if err := f.fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if *f.versionFlag {
		fmt.Println("issue-viewer", Version)
		return nil
	}
	restrace.SetOwner("issue-viewer")
	if *f.debugFlag {
		restrace.SetDebug(true)
	}
	if restrace.On() {
		fmt.Println("Resource trace on:", restrace.Path())
	}
	tracker.BuildVersion = Version

	cfg, err := loadRunConfig(f)
	if err != nil {
		return err
	}
	srv, err := newRunServer(f, cfg)
	if err != nil {
		return err
	}

	// The first signal starts a graceful shutdown; stop() then restores the
	// default handling, so a second one kills the process straight away.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)
	ctx = exitWithParent(ctx)
	srv.bg = newBackground(ctx)

	addr := listenAddr(*f.host, *f.port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	startWatchers(ctx, srv, *f.configFile != "", cfg.absConfig)

	url := "http://" + listenAddr(displayHost(*f.host), *f.port)
	recordViewerState(f, cfg.absConfig, url)
	printStartup(srv, f, cfg.projects, addr, url)

	return serve(ctx, newHTTPServer(addr, srv.Routes()), ln, srv.bg)
}

// loadRunConfig reads projects.yaml when -config names one, else serves
// -dir and -docs as one project.
func loadRunConfig(f runFlags) (runConfig, error) {
	var c runConfig
	if *f.configFile != "" {
		cfg, err := tracker.LoadProjectsConfig(*f.configFile)
		if err != nil {
			return c, fmt.Errorf("load config: %w", err)
		}
		c.projects, c.configuredHosts, c.engine = cfg.Projects, configHosts(cfg), engineSlug(cfg)
		c.identityCfg = cfg.Identity
		c.telemetryData = cfg.TelemetryData
		c.githubTokenCommand = cfg.GitHubTokenCommand
		// Make the config path discoverable to dispatched bot sessions so the
		// CLI doesn't fall back to its hard-coded "projects.yaml" default when
		// the viewer was launched with a differently-named config.
		c.absConfig = *f.configFile
		if abs, absErr := filepath.Abs(*f.configFile); absErr == nil {
			c.absConfig = abs
		}
		os.Setenv("ISSUE_VIEWER_CONFIG", c.absConfig)
		fmt.Printf("Loaded %d projects from %s\n", len(c.projects), *f.configFile)
		return c, nil
	}
	info, err := os.Stat(*f.dir)
	if err != nil || !info.IsDir() {
		return c, fmt.Errorf("%s is not a valid directory", *f.dir)
	}
	c.projects = []tracker.Project{{
		Name:     "Issues",
		Slug:     "default",
		IssueDir: *f.dir,
		DocsDir:  *f.docsDir,
	}}
	return c, nil
}

// newRunServer builds the server for cfg: allowed hosts, identity, the
// owner code's delivery and the owner's kept sessions.
func newRunServer(f runFlags, cfg runConfig) (*Server, error) {
	srv, err := NewServer(cfg.projects)
	if err != nil {
		return nil, fmt.Errorf("initialize server: %w", err)
	}
	srv.allowedHosts = allowedHostsFor(*f.host, cfg.configuredHosts)
	if srv.identity, err = newIdentityChecker(cfg.identityCfg); err != nil {
		return nil, err
	}
	srv.telemetryData = cfg.telemetryData
	srv.githubTokenCommand = cfg.githubTokenCommand
	switch *f.ownerCode {
	case "auto", "dialog", "terminal":
		srv.owner.deliver = deliverOwnerCode(*f.ownerCode)
	default:
		return nil, fmt.Errorf("-owner-code %q: want auto, dialog or terminal", *f.ownerCode)
	}
	if cfg.engine != "" {
		srv.engine = cfg.engine
	}
	// The owner's sessions outlive a restart (owner_store.go); the state
	// dir is per viewer in a sandbox (XDG_STATE_HOME).
	if err := srv.owner.keepIn(ownerSessionsFile()); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
	return srv, nil
}

// startWatchers starts the background work; hasConfig is whether -config
// was given, absConfig its absolute path.
func startWatchers(ctx context.Context, srv *Server, hasConfig bool, absConfig string) {
	// Local CI: start runs when a project's CI branch moves (ci_watch.go).
	// Needs the config, which the detached issue-cli runs read.
	if hasConfig {
		srv.bg.Go("ci watcher", func() { srv.watchCI(ctx.Done()) })
	}
	// Phone notifications: Web Push when something new waits on the owner
	// (push_view.go). Only the viewer that may hold viewer.json sends.
	if absConfig != "" {
		claimed, why := viewerstate.Claim(absConfig, os.Getpid())
		srv.push = newPushService(push.Dir(), absConfig, claimed, why)
		srv.bg.Go("push watcher", func() { srv.watchPush(ctx.Done()) })
	}
	// Project health: a snapshot a day per project (health_watch.go).
	srv.bg.Go("health snapshots", func() { srv.watchHealth(ctx.Done()) })
	// YOLO mode: close windows that expired or tripped a valve (yolo_view.go).
	srv.bg.Go("yolo watcher", func() { srv.watchYOLO(ctx.Done()) })
	// Private trackers: commit, pull and push the work files (tracker_watch.go).
	srv.bg.Go("tracker sync", func() { srv.watchTrackers(ctx.Done()) })
	// Worker sessions of closed issues and dead panes: close them
	// (session_sweep.go). Only the viewer holding viewer.json sweeps.
	srv.bg.Go("session sweep", func() { srv.watchSessions(ctx.Done()) })
	// A lead whose CLI exited (its pane a bare shell for 2 minutes): start
	// a fresh one (lead_respawn.go). Only the viewer holding viewer.json.
	srv.bg.Go("lead respawn", func() { srv.watchLeads(ctx.Done()) })
	// Post-mortem actions nobody answered: the owner's timed default, off
	// until set (postmortem_watch.go). Only the viewer holding viewer.json.
	srv.bg.Go("post-mortem defaults", func() { srv.watchPostmortemDefaults(ctx.Done()) })
	// Per-run connectors: stop what a killed run left up (connector_watch.go).
	srv.bg.Go("connector sweep", func() { srv.watchConnectors(ctx.Done()) })
	// The stats page's aggregate and CLI usage, built before the first
	// visit (stats_cache.go).
	srv.bg.Go("stats warm-up", func() { srv.warmStats(ctx.Done()) })
}

// recordViewerState writes viewer.json for this viewer, unless it looks
// like a sandbox and -record-viewer doesn't say otherwise.
func recordViewerState(f runFlags, absConfig, url string) {
	// Shells and leads the viewer did not start have no ISSUE_VIEWER_CONFIG;
	// viewer.json is how issue-cli finds this config from any folder.
	// A sandbox viewer must not take the file over: every issue-cli on the
	// machine would follow it to the sandbox config.
	if absConfig == "" {
		return
	}
	record, why := viewerstate.Claim(absConfig, os.Getpid())
	if flagSet(f.fs, "record-viewer") {
		record = *f.recordViewer
	}
	if record {
		state := viewerstate.State{Config: absConfig, URL: url, PID: os.Getpid(), Started: time.Now(), Version: Version}
		if err := viewerstate.Write(state); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not record the viewer for issue-cli in %s: %v\n", viewerstate.Path(), err)
		}
	} else if why != "" {
		fmt.Fprintf(os.Stderr, "Not recording this viewer in %s: %s. issue-cli elsewhere won't find this config; pass -record-viewer to take over, or set XDG_STATE_HOME to a folder of the sandbox\n", viewerstate.Path(), why)
	}
}

// printStartup prints where the viewer runs, its projects and the warnings
// a non-loopback host or a missing identity: block calls for.
func printStartup(srv *Server, f runFlags, projects []tracker.Project, addr, url string) {
	host := *f.host
	fmt.Printf("Issue Viewer running at %s\n", url)
	if len(projects) > 0 && projects[0].ViewerURL != "" {
		fmt.Printf("Links and issue-cli use viewer_url %s\n", projects[0].ViewerURL)
	}
	if !isLoopbackHost(host) {
		fmt.Fprintf(os.Stderr, "WARNING: listening on %s, not loopback: anyone who can reach it can dispatch agents and edit issues\n", addr)
		fmt.Fprintf(os.Stderr, "WARNING: answering Host %s; other names get 421 (add them under allowed_hosts: in projects.yaml)\n", hostList(srv.allowedHosts))
	}
	if srv.identity == nil && (!isLoopbackHost(host) || len(srv.allowedHosts) > 0) {
		fmt.Fprintf(os.Stderr, "WARNING: no identity: in projects.yaml, so every request from a non-loopback name or through a proxy gets 403 (docs/API/security.md)\n")
	}
	for _, p := range projects {
		fmt.Printf("  Project: %s (issues: %s, docs: %s)\n", p.Name, p.IssueDir, p.DocsDir)
	}
	if line := srv.pushStartupLine(); line != "" {
		fmt.Println(line)
	}
	fmt.Printf("Owner decisions (approvals, YOLO, reviews) need a browser signed in at %s/owner\n", url)
	fmt.Printf("Ctrl-C to stop (waits up to %s for in-flight work; Ctrl-C again to force)\n", shutdownGrace)
}

func newHTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
}

// serve runs hs on ln until ctx is done, then shuts down: in-flight requests
// and bg work share one shutdownGrace deadline, and whatever is still running
// when it passes is logged and abandoned.
func serve(ctx context.Context, hs *http.Server, ln net.Listener, bg *background) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- hs.Serve(ln) }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	log.Printf("shutting down (up to %s; signal again to force)", shutdownGrace)
	graceCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()

	if err := hs.Shutdown(graceCtx); err != nil {
		log.Printf("shutdown: requests still in flight after %s, closing them", shutdownGrace)
		hs.Close()
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if left := bg.Wait(graceCtx); len(left) > 0 {
		log.Printf("shutdown: still running after %s: %s", shutdownGrace, strings.Join(left, ", "))
		return nil
	}
	log.Printf("shut down cleanly")
	return nil
}

// flagSet reports whether the flag name was given on the command line.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}
