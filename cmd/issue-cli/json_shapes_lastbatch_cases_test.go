package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/leaks"
)

// The last batch (report o-20261129-51dc, proposal 1c): the commands that
// read --json with no test running them. Each case builds the fixture of the
// command's own tests and makes the --json call; jsonShapeGaps went with it.
func init() {
	jsonShapeCases = append(jsonShapeCases, lastBatchShapeCases...)
}

var lastBatchShapeCases = []jsonShapeCase{
	{name: "autostart-next", cmd: "autostart", call: "autostart next", run: func(t *testing.T) []byte {
		proj := makeAutostartProject(t)
		autostartOnFor(t, proj)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "autostart", "next")
	}},
	{name: "autostart-status", cmd: "autostart", call: "autostart status", run: func(t *testing.T) []byte {
		proj := makeAutostartProject(t)
		autostartOnFor(t, proj)
		ctx, _, _ := newTestContext(proj, false)
		if err := runAutostart(ctx, []string{"next"}); err != nil {
			t.Fatal(err)
		}
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "autostart", "status")
	}},
	{name: "decision-challenges", cmd: "decision", call: "decision challenges", run: func(t *testing.T) []byte {
		proj, _, _ := challengeFixture(t)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "decision", "challenges")
	}},
	{name: "deploy", cmd: "deploy", call: "deploy (three green steps)", run: func(t *testing.T) []byte {
		proj, _ := makeDeployFixture(t, threeDeploySteps("touch app.ran"))
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "deploy")
	}},
	{name: "deploy-dry-run", cmd: "deploy", call: "deploy --dry-run", run: func(t *testing.T) []byte {
		proj, _ := makeDeployFixture(t, threeDeploySteps("touch app.ran"))
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "deploy", "--dry-run")
	}},
	{name: "doctor-leaks", cmd: "doctor", call: "doctor leaks", run: func(t *testing.T) []byte {
		stubLeaks(t, leaks.Report{
			Leaks:  []leaks.Finding{{Kind: leaks.KindAgentHome, PID: 69322, Age: 10 * 24 * time.Hour, What: "codex app-server-daemon", Why: "CODEX_HOME is a temp folder and its parent is gone (pid 1)", StopCommand: "kill 69322"}},
			Traced: []leaks.Finding{{Kind: "child", PID: 7, Age: time.Hour, What: "child (ci runner)", Why: "started by issue-cli ci run", StopCommand: "kill 7", Traced: true}},
		})
		ctx, out, _ := newTestContext(nil, true)
		return shapeRun(t, ctx, out, "doctor", "leaks")
	}},
	{name: "job-due", cmd: "job", call: "job due", run: func(t *testing.T) []byte {
		proj := makeJobProject(t)
		ctx, out, _ := newTestContext(proj, true)
		ctx.Now = func() time.Time { return jobNow }
		return shapeRun(t, ctx, out, "job", "due")
	}},
	{name: "next", cmd: "next", call: "next", run: func(t *testing.T) []byte {
		proj, _, _ := makeSimpleProject(t, "backlog")
		mustWrite(t, filepath.Join(proj.IssueDir, "CLI", "building.md"), "---\ntitle: \"Building\"\nstatus: \"in progress\"\nsystem: \"CLI\"\nversion: \"0.1\"\n---\n\nBody.\n")
		mustWrite(t, filepath.Join(proj.IssueDir, "CLI", "checking.md"), "---\ntitle: \"Checking\"\nstatus: \"testing\"\nsystem: \"CLI\"\nversion: \"0.1\"\n---\n\nBody.\n")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "next")
	}},
	{name: "next-design", cmd: "next", call: "next --design", run: func(t *testing.T) []byte {
		proj, _, _ := makeSimpleProject(t, "idea")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "next", "--design")
	}},
	{name: "owner-step-add", cmd: "owner-step", call: "owner-step add --title 'Request indexing' --due +3d --repeat 1w --body …", run: func(t *testing.T) []byte {
		proj, _ := ledgerFixture(t)
		asWorkerOn(t, "sim/rules")
		ctx, out, _ := newTestContext(proj, true)
		ctx.Now = func() time.Time { return ownerStepNow }
		return shapeRun(t, ctx, out, "owner-step", "add", "--title", "Request indexing", "--due", "+3d", "--repeat", "1w", "--body", "Open the search console and request indexing.")
	}},
	{name: "owner-step-list", cmd: "owner-step", call: "owner-step list", run: func(t *testing.T) []byte {
		proj, _ := ledgerFixture(t)
		asWorkerOn(t, "sim/rules")
		addStepAs(t, proj, "--title", "Request indexing", "--due", "+3d", "--repeat", "1w", "--body", "Open the search console and request indexing.")
		ctx, out, _ := newTestContext(proj, true)
		ctx.Now = func() time.Time { return ownerStepNow }
		return shapeRun(t, ctx, out, "owner-step", "list")
	}},
	{name: "privacy-check", cmd: "privacy", call: "privacy check", run: func(t *testing.T) []byte {
		proj, _, _ := makePrivacyFixture(t, "")
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "privacy", "check")
	}},
	{name: "upgrade", cmd: "upgrade", call: "upgrade (an unstamped development workflow)", run: func(t *testing.T) []byte {
		proj := writeUpgradeProject(t, oldDevelopmentWorkflow)
		ctx, out, _ := newTestContext(proj, true)
		return shapeRun(t, ctx, out, "upgrade")
	}},
	{name: "worktrees-prune", cmd: "worktrees", call: "worktrees prune --dry-run --json", run: func(t *testing.T) []byte {
		noLiveDirs(t)
		proj, _ := shippedTreeProject(t, "shipping")
		ctx, out, _ := newTestContext(proj, false)
		if err := runWorktrees(ctx, []string{"prune", "--dry-run", "--json"}); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}},
}
