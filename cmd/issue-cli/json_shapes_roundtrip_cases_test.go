package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/bench"
	"github.com/kacperwerema/dark-factory/internal/postmortem"
	"github.com/kacperwerema/dark-factory/internal/telemetry"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/viewer"
)

// The second batch (report o-20261129-51dc, proposal 1b): the commands whose
// tests only decoded --json into the struct that printed it. Each case
// rebuilds the fixture of that round-trip test.
func init() {
	jsonShapeCases = append(jsonShapeCases, roundTripShapeCases...)
}

var roundTripShapeCases = []jsonShapeCase{
	{name: "agents-status", cmd: "agents", call: "agents status", run: func(t *testing.T) []byte {
		proj := makeRoutingProject(t)
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		now := time.Now()
		pane, _ := claudeUsagePane(now, "92")
		stubPanes(t, map[string]string{"agent-base": pane})
		ctx, out, _ := newTestContext(proj, true)
		ctx.Now = func() time.Time { return now }
		return shapeRun(t, ctx, out, "agents", "status")
	}},
	{name: "balance", cmd: "balance", call: "balance cli/sample --metric full-holds --state needs-pieces --pass 3", run: func(t *testing.T) []byte {
		proj := balanceShapeProject(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "balance", "cli/sample", "--metric", "full-holds", "--state", "needs-pieces", "--change", "finishchance ↑", "--pass", "3")
	}},
	{name: "balance-list", cmd: "balance", call: "balance --list", run: func(t *testing.T) []byte {
		proj := balanceShapeProject(t)
		ctx, _, _ := newTestContext(proj, false)
		if err := runBalance(ctx, []string{"cli/sample", "--metric", "full-holds", "--state", "needs-pieces", "--pass", "3"}); err != nil {
			t.Fatal(err)
		}
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "balance", "--list")
	}},
	{name: "bench-list", cmd: "bench", call: "bench list", run: func(t *testing.T) []byte {
		t.Setenv("ISSUE_VIEWER_BENCH_DIR", t.TempDir())
		saveBench(t, bench.Task{Project: "proj", Slug: "factory/f1", Type: "feature"})
		ctx, out, _ := newTestContext(newTestProject(t), true)
		return shapeRun(t, ctx, out, "bench", "list")
	}},
	{name: "check-add", cmd: "check-add", call: "check-add cli/sample --section Design --text fourth", run: func(t *testing.T) []byte {
		proj, slug, _ := makeSimpleProject(t, "in progress")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "check-add", slug, "--section", "Design", "--text", "fourth")
	}},
	{name: "check-script-list", cmd: "check-script", call: "check-script cli/lead-tab --list", run: func(t *testing.T) []byte {
		proj, dir := makeCheckScriptFixture(t, "")
		writeCheckScript(t, dir, "lead-tab", checkSlug, "summary\n")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "check-script", checkSlug, "--list")
	}},
	{name: "clarify", cmd: "clarify", call: "clarify cli/sample", run: func(t *testing.T) []byte {
		proj, path := makeGateFixture(t, "in design", "", true)
		addClarify(t, path)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "clarify", "cli/sample")
	}},
	{name: "clean-dry-run", cmd: "clean", call: "clean --dry-run --json", run: func(t *testing.T) []byte {
		p := cleanFixture(t)
		ctx, out := cleanCtx(p, nil)
		if err := runClean(ctx, []string{"--dry-run", "--json"}); err != nil {
			t.Fatal(err)
		}
		return []byte(out.String())
	}},
	{name: "cms-up", cmd: "cms", call: "cms up --port <port>", run: func(t *testing.T) []byte {
		r := newCmsUpRig(t)
		if out, err := r.run(); err != nil {
			t.Fatalf("cms up: %v\n%s", err, out)
		}
		ctx, out, _ := newTestContext(r.proj, true)
		return shapeRun(t, ctx, out, "cms", "up", "--port", strconv.Itoa(r.ghost.port()))
	}},
	{name: "connections", cmd: "connections", call: "connections", run: func(t *testing.T) []byte {
		asLead(t)
		proj := goalsProject(t)
		mustWrite(t, filepath.Join(proj.IssueDir, "ask.md"), "---\ntitle: \"Ask\"\nstatus: \"idea\"\nrequested_by: \"Marketing\"\n---\nBody.\n")
		mustWrite(t, filepath.Join(proj.IssueDir, "seo-wait.md"), "---\ntitle: \"Wait\"\nstatus: \"idea\"\nsystem: \"SEO\"\ndepends_on: \"engine\"\n---\nBody.\n")
		ctx, out := goalsCtx(t, proj, true)
		return shapeRun(t, ctx, out, "connections")
	}},
	{name: "connector-check", cmd: "connector", call: "connector check marketing/video", run: func(t *testing.T) []byte {
		connectorOptionalFixture(t)
		return cliShape(t, "connector", "check", "marketing/video", "--json")
	}},
	{name: "connectors", cmd: "connectors", call: "connectors marketing", run: func(t *testing.T) []byte {
		connectorFixture(t)
		return cliShape(t, "connectors", "marketing", "--json")
	}},
	{name: "data-list", cmd: "data", call: "data list cli/sample", run: func(t *testing.T) []byte {
		proj, slug, _ := makeSimpleProject(t, "in progress")
		ctx, _, _ := newTestContext(proj, false)
		if err := runDataAdd(ctx, []string{slug, "--description", "f1"}); err != nil {
			t.Fatal(err)
		}
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "data", "list", slug)
	}},
	{name: "decide", cmd: "decide", call: "decide sim/phases --text 'Two phases.' --replaces D-1 --deferred", run: func(t *testing.T) []byte {
		proj, _, _ := makeDecisionFixture(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "decide", "sim/phases", "--text", "Two phases.", "--replaces", "D-1", "--deferred")
	}},
	{name: "dispatch-refused", cmd: "dispatch", call: "dispatch ui/child --quote 'start child' (refused at a ready gate)", run: func(t *testing.T) []byte {
		proj := makeGateProject(t)
		orig := startAgent
		startAgent = func(_ *tracker.Project, spec agentrun.Spec) agentrun.Response {
			t.Fatal("dispatch started an agent at a ready gate")
			return agentrun.Response{}
		}
		t.Cleanup(func() { startAgent = orig })
		ctx, out, _ := newTestContext(proj, true)
		if err := runDispatch(ctx, []string{"ui/child", "--quote", "start child"}); exitOf(err) != 3 {
			t.Fatalf("dispatch: %v, want exit 3", err)
		}
		return out.Bytes()
	}},
	{name: "evidence-list", cmd: "evidence", call: "evidence list cli/sample", run: func(t *testing.T) []byte {
		proj, _, scratch := attachFixture(t)
		png := filepath.Join(scratch, "after.png")
		if err := os.WriteFile(png, pngBytes(t), 0o644); err != nil {
			t.Fatal(err)
		}
		ctx, _, _ := newTestContext(proj, false)
		if err := runEvidence(ctx, []string{"add", "cli/sample", png, "--step", "TP2"}); err != nil {
			t.Fatal(err)
		}
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "evidence", "list", "cli/sample")
	}},
	{name: "goal-write", cmd: "goal", call: "goal write sales/weekly-funnel visits=412 signups=31 bounce=0.4", maps: []string{"readers"}, run: func(t *testing.T) []byte {
		p := salesGoalsProject(t)
		ctx, out := goalsCtx(t, p, true)
		return shapeRun(t, ctx, out, "goal", "write", "sales/weekly-funnel", "visits=412", "signups=31", "bounce=0.4")
	}},
	{name: "goals", cmd: "goals", call: "goals", run: func(t *testing.T) []byte {
		proj := goalsProject(t)
		ctx, out := goalsCtx(t, proj, true)
		return shapeRun(t, ctx, out, "goals")
	}},
	{name: "handoffs", cmd: "handoffs", call: "handoffs --to marketing", run: func(t *testing.T) []byte {
		proj := goalsProject(t)
		asLead(t)
		ctx, _ := goalsCtx(t, proj, false)
		if err := runHandoff(ctx, []string{"marketing", "--title", "Launch post", "--why", "release is out"}); err != nil {
			t.Fatal(err)
		}
		ctx, out := goalsCtx(t, proj, true)
		return shapeRun(t, ctx, out, "handoffs", "--to", "marketing")
	}},
	{name: "jobs", cmd: "jobs", call: "jobs marketing", run: func(t *testing.T) []byte {
		proj := makeJobProject(t)
		ctx, out, _ := newTestContext(proj, true)
		ctx.Now = func() time.Time { return jobNow }
		return shapeRun(t, ctx, out, "jobs", "marketing")
	}},
	{name: "list", cmd: "list", call: "list (scoring on)", run: func(t *testing.T) []byte {
		proj := makeListScoringFixture(t, true)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "list")
	}},
	{name: "memory-list", cmd: "memory", call: "memory list --all", run: func(t *testing.T) []byte {
		memoryAs(t, "")
		proj := goalsProject(t)
		ctx, _ := goalsCtx(t, proj, false)
		if err := runMemory(ctx, []string{"add", "staging resets nightly", "--expires", "2026-12-31"}); err != nil {
			t.Fatal(err)
		}
		ctx, out := goalsCtx(t, proj, true)
		return shapeRun(t, ctx, out, "memory", "list", "--all")
	}},
	{name: "output-add", cmd: "output", call: "output add --issue seo-pass --title FAQ --kind page --url <url>", run: func(t *testing.T) []byte {
		asLead(t)
		proj := outputsProject(t)
		ctx, out := goalsCtx(t, proj, true)
		return shapeRun(t, ctx, out, "output", "add", "--issue", "seo-pass", "--title", "FAQ", "--kind", "page", "--url", "https://a.example/faq")
	}},
	{name: "outputs", cmd: "outputs", call: "outputs", run: func(t *testing.T) []byte {
		asLead(t)
		proj := outputsProject(t)
		addOutput(t, proj, "--issue", "seo-pass", "--title", "FAQ", "--kind", "page", "--url", "https://a.example/faq")
		addOutput(t, proj, "--title", "Report", "--kind", "report", "--path", "docs/report.md")
		ctx, out := goalsCtx(t, proj, true)
		return shapeRun(t, ctx, out, "outputs")
	}},
	{name: "page-check", cmd: "page-check", call: "page-check --delay 0s <site>/sitemap.xml", run: func(t *testing.T) []byte {
		srv := pageCheckSite(t)
		out, _ := runPageCheckCLI(t, "--delay", "0s", "--json", srv.URL+"/sitemap.xml")
		return []byte(out)
	}},
	{name: "postmortem-list-grouped", cmd: "postmortem", call: "postmortem list --grouped", run: func(t *testing.T) []byte {
		proj := postmortemFixture(t, "ask")
		dir := filepath.Join(filepath.Dir(proj.IssueDir), "retros")
		mustWrite(t, filepath.Join(proj.IssueDir, "CLI", "fixer.md"), "---\ntitle: \"Fixer\"\nstatus: \"done\"\n---\n\nBody.\n")
		day := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
		if _, err := postmortem.Save(dir, postmortem.Meta{Issue: "cli/sample", Title: "Sample"}, pmQueueBody, day); err != nil {
			t.Fatal(err)
		}
		b, err := postmortem.Save(dir, postmortem.Meta{Issue: "cli/other", Title: "Other"}, strings.Replace(pmQueueBody, "Coupons round per line.", "Receipts print twice.", 1), day.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		ctx, _, _ := newTestContext(proj, false)
		if err := runPostmortem(ctx, []string{"fixed", filepath.Base(b) + "#A2", "--by", "cli/fixer"}); err != nil {
			t.Fatal(err)
		}
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "postmortem", "list", "--grouped")
	}},
	{name: "projects", cmd: "projects", call: "projects", run: func(t *testing.T) []byte {
		dir := t.TempDir()
		withCwd(t, dir)
		cfg := writeProjectsConfig(t, dir, "alpha", "beta")
		_, all, _ := loadProjectOrErr(cfg, "")
		ctx, out, _ := newTestContext(nil, true)
		ctx.AllProjects = all
		ctx.ProjectSlug = ""
		return shapeRun(t, ctx, out, "projects")
	}},
	{name: "report-bug", cmd: "report-bug", call: "report-bug 'Json shaped report'", run: func(t *testing.T) []byte {
		f := newReportBugFixture(t, "", engineEntry)
		return []byte(f.run(t, true, "Json shaped report"))
	}},
	{name: "rounds-cannot-fix", cmd: "rounds", call: "rounds loop --cannot-fix test:TestFoo --why '…'", run: func(t *testing.T) []byte {
		proj := makeRedRoundsProject(t, 0)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "rounds", "loop", "--cannot-fix", "test:TestFoo", "--why", "needs a real Chrome")
	}},
	{name: "spend-kinds", cmd: "spend", call: "spend --all-projects --days 3", run: func(t *testing.T) []byte {
		proj := goalsProject(t)
		spendFixture(t, proj)
		t.Setenv("ISSUE_VIEWER_BENCH_DIR", t.TempDir())
		ctx, out := goalsCtx(t, proj, true)
		return shapeRun(t, ctx, out, "spend", "--all-projects", "--days", "3")
	}},
	{name: "status", cmd: "status", call: "status (the viewer's status.json)", run: func(t *testing.T) []byte {
		proj, _, _ := makeSimpleProject(t, "in progress")
		s, err := viewer.NewServer([]tracker.Project{*proj})
		if err != nil {
			t.Fatal(err)
		}
		ts := httptest.NewServer(s.Routes())
		t.Cleanup(ts.Close)
		proj.ViewerURL = ts.URL
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "status")
	}},
	{name: "telemetry-report", cmd: "telemetry", call: "telemetry report --since all", maps: []string{"never_used.flags", "summary.callers"}, run: func(t *testing.T) []byte {
		isolateTelemetryEnv(t)
		cfg, workDir := telemetryFixture(t, "")
		now := time.Now()
		ev := func(cmd string, exit int, class string) telemetry.Event {
			return telemetry.Event{V: 1, TS: now.Add(-time.Hour).UTC().Format(time.RFC3339Nano), Cmd: cmd, Exit: exit, ErrClass: class, Caller: "agent", PPID: 7, ArgsHash: cmd}
		}
		writeFixtureEvents(t, telemetry.ProjectPath(workDir), ev("transition", 1, telemetry.ErrValidation), ev("transition", 1, telemetry.ErrValidation), ev("show", 0, ""))
		out, err := invoke(t, "--config", cfg, "--project", "alpha", "--json", "telemetry", "report", "--since", "all")
		if err != nil {
			t.Fatal(err)
		}
		return []byte(out)
	}},
	{name: "uses", cmd: "uses", call: "uses /needs-you --root <repo>", run: func(t *testing.T) []byte {
		return []byte(usesRun(t, true, "/needs-you", "--root", filepath.Join("..", "..")))
	}},
	{name: "yolo-status", cmd: "yolo", call: "yolo status", run: func(t *testing.T) []byte {
		proj := makeOwnerGateProject(t)
		t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "")
		t.Setenv("ISSUE_VIEWER_LEAD_SCOPE", "project")
		now := time.Now()
		ctx, _, _ := newTestContext(proj, false)
		ctx.Now = func() time.Time { return now }
		if err := runYOLO(ctx, []string{"on", "--until", "4h", "--quote", "go"}); err != nil {
			t.Fatal(err)
		}
		ctx, out, _ := newTestContext(proj, true)
		ctx.Now = func() time.Time { return now }
		return shapeRun(t, ctx, out, "yolo", "status")
	}},
}

// cliShape runs a command line through runCLI (the demo project) and fails
// the test on an error.
func cliShape(t *testing.T, args ...string) []byte {
	t.Helper()
	out, err := runCLI(t, args...)
	if err != nil {
		t.Fatalf("%v: %s", args, out)
	}
	return []byte(out)
}

// balanceShapeProject is the balance test's project with one open note on
// cli/sample.
func balanceShapeProject(t *testing.T) *tracker.Project {
	t.Helper()
	proj, _ := makeGateFixture(t, "in progress", "", true)
	enableBalance(t, proj)
	ctx, _, _ := newTestContext(proj, false)
	if err := runBalance(ctx, []string{"cli/sample", "--metric", "full-holds", "--state", "open", "--hypothesis", "Defenders revive too freely.", "--change", "FinishChance ↑"}); err != nil {
		t.Fatal(err)
	}
	return proj
}
