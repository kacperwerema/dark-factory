package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/bench"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// jsonShapeCase is one --json call whose key set testdata/json-shapes/<name>.json
// pins (TestJSONShapesMatchTheirCommands). cmd is the registered command it
// covers (TestEveryJSONCommandHasAShape), call the command line it stands
// for, maps the key paths whose object keys are data, and run builds a fixture
// project, makes the call and returns its stdout.
type jsonShapeCase struct {
	name string
	cmd  string
	call string
	maps []string
	run  func(t *testing.T) []byte
}

// shapeRun runs a registered command's Run on ctx with args and returns its
// stdout, failing the test on an error.
func shapeRun(t *testing.T, ctx *Context, out *bytes.Buffer, cmd string, args ...string) []byte {
	t.Helper()
	ctx.JSONOutput = true
	if err := commandRegistry[cmd].Run(ctx, args); err != nil {
		t.Fatalf("%s %v: %v\n%s", cmd, args, err, out.String())
	}
	return out.Bytes()
}

// shapeCLI runs a whole command line through run (global flags included).
func shapeCLI(t *testing.T, args ...string) []byte {
	t.Helper()
	var out, errw bytes.Buffer
	if err := run(args, strings.NewReader(""), &out, &errw); err != nil {
		t.Fatalf("%v: %v\n%s%s", args, err, out.String(), errw.String())
	}
	return out.Bytes()
}

var jsonShapeCases = []jsonShapeCase{
	{name: "transition", cmd: "transition", call: "transition cli/sample --to 'in progress'", run: func(t *testing.T) []byte {
		proj, _ := makeTransitionFixture(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "transition", "cli/sample", "--to", "in progress")
	}},
	{name: "show", cmd: "context", call: "show cli/sample", run: func(t *testing.T) []byte {
		proj, slug, _ := makeSimpleProject(t, "in progress")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "context", slug)
	}},
	{name: "search", cmd: "search", call: "search sample", run: func(t *testing.T) []byte {
		proj, _, _ := makeSimpleProject(t, "in progress")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "search", "sample")
	}},
	{name: "search-comments", cmd: "search", call: "search --comments TestFlaky", run: func(t *testing.T) []byte {
		proj := searchProject(t, 5)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "search", "--comments", "TestFlaky")
	}},
	{name: "stats", cmd: "stats", call: "stats", maps: []string{"by_status", "by_system"}, run: func(t *testing.T) []byte {
		proj, _, _ := makeSimpleProject(t, "in progress")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "stats")
	}},
	{name: "stats-spec-flow", cmd: "stats", call: "stats --spec-flow", run: func(t *testing.T) []byte {
		proj := specFlowProject(t, true)
		ctx, out, _ := newTestContext(proj, true)
		ctx.Now = func() time.Time { return specFlowNow }
		return shapeRun(t, ctx, out, "stats", "--spec-flow")
	}},
	{name: "checklist", cmd: "checklist", call: "checklist cli/sample", run: func(t *testing.T) []byte {
		proj, slug, _ := makeSimpleProject(t, "in progress")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "checklist", slug)
	}},
	{name: "comments", cmd: "comments", call: "comments cli/sample", run: func(t *testing.T) []byte {
		proj, _, issuePath := makeSimpleProject(t, "in progress")
		sampleComments(t, issuePath)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "comments", "cli/sample")
	}},
	{name: "decisions", cmd: "decisions", call: "decisions", run: func(t *testing.T) []byte {
		proj, _, _ := makeDecisionFixture(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "decisions")
	}},
	{name: "decisions-in-force", cmd: "decisions", call: "decisions --in-force sim/child", run: func(t *testing.T) []byte {
		proj, _ := ledgerFixture(t)
		p := filepath.Join(proj.IssueDir, "Sim", "child.md")
		mustWrite(t, p, "---\ntitle: \"child\"\nstatus: \"in progress\"\nsystem: \"Sim\"\n---\n\nFollows sim/phases#D-1.\n")
		asOwner(t)
		ctx, out, _ := newTestContext(proj, true)
		ctx.Now = func() time.Time { return time.Date(2026, 10, 31, 9, 0, 0, 0, time.Local) }
		return shapeRun(t, ctx, out, "decisions", "--in-force", "sim/child")
	}},
	{name: "prove-list", cmd: "prove", call: "prove cli/sample --list", run: func(t *testing.T) []byte {
		proj, _, _ := makeProofFixture(t, "2026-10-23")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "prove", "cli/sample", "--list")
	}},
	{name: "dispatch-prompt", cmd: "dispatch-prompt", call: "dispatch-prompt cli/sample", run: func(t *testing.T) []byte {
		proj, slug := makeDispatchPromptProject(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "dispatch-prompt", slug)
	}},
	{name: "workflow-scan", cmd: "workflow", call: "workflow scan --dry-run", run: func(t *testing.T) []byte {
		proj := writeUpgradeProject(t, oldDevelopmentWorkflow)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "workflow", "scan", "--dry-run")
	}},
	{name: "workflow-upgrade", cmd: "workflow", call: "workflow upgrade", run: func(t *testing.T) []byte {
		proj := writeUpgradeProject(t, oldDevelopmentWorkflow)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "workflow", "upgrade")
	}},
	{name: "health", cmd: "health", call: "health (after health snapshot)", maps: []string{"families"}, run: func(t *testing.T) []byte {
		proj, _ := makeCIFixture(t, "")
		ctx, _, _ := newTestContext(proj, false)
		if err := runHealth(ctx, []string{"snapshot"}); err != nil {
			t.Fatal(err)
		}
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "health")
	}},
	{name: "health-lint", cmd: "health", call: "health lint", run: func(t *testing.T) []byte {
		ctx := lintTestProject(t, "")
		return shapeRun(t, ctx, ctx.Stdout.(*bytes.Buffer), "health", "lint")
	}},
	{name: "codemap", cmd: "codemap", call: "codemap", maps: []string{"packages"}, run: func(t *testing.T) []byte {
		ctx, out, _ := testContext(codemapProject(t))
		return shapeRun(t, ctx, out, "codemap")
	}},
	{name: "affected", cmd: "affected", call: "affected --files kernel/util/util.go,docs/feature/a.md,README.md", maps: []string{"names"}, run: func(t *testing.T) []byte {
		ctx, out, _ := testContext(codemapProject(t))
		return shapeRun(t, ctx, out, "affected", "--files", "kernel/util/util.go,docs/feature/a.md,README.md,app/feature/feature_test.go")
	}},
	{name: "lead-whoami", cmd: "lead", call: "lead whoami", run: func(t *testing.T) []byte {
		f := newSandboxFixture(t, true)
		out, errOut, err := f.run(t, "--json", "lead", "whoami")
		if err != nil {
			t.Fatalf("%v\n%s", err, errOut)
		}
		return []byte(out)
	}},
	{name: "queue-next", cmd: "queue", call: "queue next", run: func(t *testing.T) []byte {
		proj := makeAutostartProject(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "queue", "next")
	}},
	{name: "department-add", cmd: "department", call: "department add sales-b2c --dry-run", run: func(t *testing.T) []byte {
		asLead(t)
		proj, _ := deptTemplateProject(t)
		ctx, out := goalsCtx(t, proj, true)
		return shapeRun(t, ctx, out, "department", "add", "sales-b2c", "--dry-run")
	}},
	{name: "department-week", cmd: "department", call: "department week gtm", run: func(t *testing.T) []byte {
		weekFixture(t)
		return shapeCLI(t, "--json", "department", "week", "gtm")
	}},
	{name: "retro-list", cmd: "retro", call: "retro list", run: func(t *testing.T) []byte {
		proj, _, _ := makeSimpleProject(t, "backlog")
		retroFile(t, proj, "20261101-090000-r1.md", "", "2026-11-01T09:00:00Z", "Base workflow: fine")
		retroFile(t, proj, "20261101-100000-postmortem-p1.md", "postmortem", "2026-11-01T10:00:00Z", "## Did not work\nIt broke.\n")
		out, err := runRetroAt(t, proj, "2026-11-01T14:00:00Z", true, "list")
		if err != nil {
			t.Fatal(err)
		}
		return []byte(out)
	}},
	{name: "experiment-list", cmd: "experiment", call: "experiment list", run: func(t *testing.T) []byte {
		proj := recordedExperiment(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "experiment", "list")
	}},
	{name: "experiment-show", cmd: "experiment", call: "experiment show factory/exp", run: func(t *testing.T) []byte {
		proj := recordedExperiment(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "experiment", "show", "factory/exp")
	}},
	{name: "experiment-candidates", cmd: "experiment", call: "experiment candidates", run: func(t *testing.T) []byte {
		proj, _ := makeExperimentProject(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "experiment", "candidates")
	}},
	{name: "prompt-cell", cmd: "prompt-cell", call: "prompt-cell factory/exp --json", maps: []string{"shared"}, run: func(t *testing.T) []byte {
		proj, _ := makeExperimentProject(t)
		initCtx, _, _ := newTestContext(proj, false)
		if err := runExperiment(initCtx, []string{"init", "factory/exp", "--hypothesis", "h", "--target", "tokens:down:0.1", "--benchmark", "b1"}); err != nil {
			t.Fatal(err)
		}
		cellRepo(t, true)
		saveBench(t, bench.Task{Project: "proj", Slug: "factory/f1", Type: "feature"}, bench.Task{Project: "proj", Slug: "factory/t1", Type: "tweak"})
		ctx, out, _ := newTestContext(proj, true)
		// prompt-cell reads its own --json flag, not the global one.
		return shapeRun(t, ctx, out, "prompt-cell", "factory/exp", "--json")
	}},
	{name: "reel-validate", cmd: "reel", call: "reel validate good.json", run: func(t *testing.T) []byte {
		proj := goalsProject(t)
		good := filepath.Join(t.TempDir(), "good.json")
		mustWrite(t, good, `{"version":1,"shape":"before-after","title":"T","brand":{"name":"B","colors":{"primary":"#123","text":"#fff","background":"#000"}},
		"scenes":[{"id":"h","role":"hook","duration":2,"narration":{"text":"Hi.","voice":"narrator"}},{"id":"b","role":"before","duration":2},{"id":"a","role":"after","duration":2},{"id":"c","role":"cta","duration":2}],
		"cta":{"text":"Go"}}`)
		ctx, out := goalsCtx(t, proj, true)
		return shapeRun(t, ctx, out, "reel", "validate", good)
	}},
	{name: "attach", cmd: "attach", call: "attach cli/sample notes.txt", run: func(t *testing.T) []byte {
		proj, _, scratch := attachFixture(t)
		notes := filepath.Join(scratch, "notes.txt")
		mustWrite(t, notes, "some notes\n")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "attach", "cli/sample", notes)
	}},
	{name: "project-init", cmd: "project", call: "project init <dir>", run: func(t *testing.T) []byte {
		root := realTempDir(t)
		withCwd(t, root)
		t.Setenv("ISSUE_VIEWER_LEAD_SCOPE", "")
		t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "")
		cfg := filepath.Join(root, "projects.yaml")
		mustWrite(t, cfg, "projects:\n  - name: Other\n    issues: "+filepath.Join(root, "other")+"\n")
		if err := os.MkdirAll(filepath.Join(root, "other"), 0o755); err != nil {
			t.Fatal(err)
		}
		return shapeCLI(t, "--json", "--config", cfg, "project", "init", filepath.Join(root, "shop"))
	}},
	{name: "ci-run", cmd: "ci", call: "ci run", run: func(t *testing.T) []byte {
		proj, _ := makeCIFixture(t, ciBlockFor("mark"))
		origLive, origPaste := sessionLive, pasteIntoSession
		t.Cleanup(func() { sessionLive, pasteIntoSession = origLive, origPaste })
		sessionLive = func(*tracker.Project) func(string) bool { return func(string) bool { return false } }
		pasteIntoSession = func(_ *tracker.Project, _, _, _ string, _ string) agentrun.Response {
			return agentrun.Response{Status: "sent"}
		}
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "ci", "run")
	}},
}

// recordedExperiment is makeExperimentProject with factory/exp's block
// written and a baseline and candidate run recorded, as
// TestExperimentShowAndList builds it.
func recordedExperiment(t *testing.T) *tracker.Project {
	t.Helper()
	proj, root := makeExperimentProject(t)
	ctx, _, _ := newTestContext(proj, false)
	if err := runExperiment(ctx, []string{"init", "factory/exp", "--hypothesis", "fewer refusals", "--target", "gates_first_try:up:0.05", "--benchmark", "b1", "--source", "r1.md"}); err != nil {
		t.Fatal(err)
	}
	writeBenchRun(t, root, "base", 3, 0.6)
	writeBenchRun(t, root, "cand", 3, 0.7)
	if err := runExperiment(ctx, []string{"record", "factory/exp", "--baseline", "base", "--candidate", "cand"}); err != nil {
		t.Fatal(err)
	}
	return proj
}
