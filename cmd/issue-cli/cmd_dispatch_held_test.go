package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// heldWorkflow has a foundation type whose publish writes brand/brand.md
// and a competitor-scan type whose research → competitors gate checks it,
// the way Marketing's workflow gates a scan on the brand foundation.
const heldWorkflow = `worktree: true
default_type: "foundation"
statuses:
  - name: "backlog"
  - name: "research"
  - name: "competitors"
  - name: "done"
  - name: "parked"
    optional: true
    global: true
transitions:
  - from: "*"
    to: "parked"
types:
  foundation:
    path: [backlog, research, done]
    transitions:
      - from: "research"
        to: "done"
        actions:
          - type: "validate"
            rule: "file_exists"
            path: "brand/brand.md"
  competitor-scan:
    path: [backlog, research, competitors, done]
    transitions:
      - from: "research"
        to: "competitors"
        actions:
          - type: "validate"
            rule: "file_exists"
            path: "brand/brand.md"
            hint: "the brand foundation comes first"
      - from: "competitors"
        to: "done"
        actions:
          - type: "validate"
            rule: "file_exists"
            path: "brand/competitors.md"
`

// Dispatch refuses an issue that can't start, says why and starts nothing
// (exit 4): a parked one (fundacja-oko's ON HOLD brief), one whose
// depends_on is open, and a competitor scan before the brand foundation
// wrote brand.md. A foundation, which writes brand.md itself, starts;
// auto-start's candidates hold the same issues; --force starts a held one,
// and the scan starts once brand.md is there. Before, dispatch checked only
// the owner's-approval gate and started all three.
func TestDispatchRefusesHeldIssues(t *testing.T) {
	proj := makeGateProject(t)
	mustWrite(t, proj.WorkflowFile, heldWorkflow)
	issue := func(name, status, extra string) {
		mustWrite(t, filepath.Join(proj.IssueDir, name+".md"), "---\ntitle: \""+name+"\"\nstatus: \""+status+"\"\n"+extra+"---\n\nBody.\n")
	}
	issue("onhold", "parked", "")
	issue("first", "backlog", "")
	issue("waits", "backlog", "depends_on: \"first\"\n")
	issue("scan", "backlog", "type: \"competitor-scan\"\n")
	issue("found", "research", "type: \"foundation\"\n")
	started := stubStart(t)

	for _, c := range []struct{ slug, want string }{
		{"onhold", "✗ Not dispatched: onhold is held: it is parked: the issue is closed."},
		{"waits", "✗ Not dispatched: waits is held: depends on first (backlog)."},
		{"scan", "✗ Not dispatched: scan is held: needs brand/brand.md, which foundation work writes: research → competitors checks it (file_exists); the brand foundation comes first."},
	} {
		ctx, _, _ := newTestContext(proj, false)
		err := runDispatch(ctx, []string{c.slug, "--quote", "go"})
		if exitOf(err) != exitHeld || len(*started) != 0 {
			t.Fatalf("%s: err = %v (exit %d), started %v; want exit 4, nothing started", c.slug, err, exitOf(err), *started)
		}
		for _, w := range []string{c.want, "Dispatch anyway: issue-cli --project proj dispatch " + c.slug + " --force --quote go"} {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: refusal missing %q:\n%s", c.slug, w, err)
			}
		}
	}

	ctx, stdout, _ := newTestContext(proj, true)
	if err := runDispatch(ctx, []string{"scan", "--quote", "go"}); exitOf(err) != exitHeld || !strings.Contains(stdout.String(), `"status": "held"`) || !strings.Contains(stdout.String(), `"hold": "needs brand/brand.md`) {
		t.Fatalf("--json: exit %d\n%s", exitOf(err), stdout.String())
	}

	issues, err := tracker.LoadIssues(proj.IssueDir)
	if err != nil {
		t.Fatal(err)
	}
	holds := map[string]string{}
	for _, c := range agentrun.AutostartCandidates(proj, issues, false) {
		holds[c.Slug] = c.Hold
	}
	if !strings.HasPrefix(holds["waits"], "depends on first") || !strings.HasPrefix(holds["scan"], "needs brand/brand.md") || holds["first"] != "" {
		t.Fatalf("auto-start candidates' holds = %q", holds)
	}

	for _, args := range [][]string{{"found", "--quote", "go"}, {"onhold", "--force", "--quote", "go"}} {
		ctx, _, _ := newTestContext(proj, false)
		if err := runDispatch(ctx, args); err != nil {
			t.Fatalf("dispatch %v: %v", args, err)
		}
	}
	if err := os.MkdirAll(filepath.Join(proj.WorkDir, "brand"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(proj.WorkDir, "brand", "brand.md"), "# Brand\n")
	ctx, _, _ = newTestContext(proj, false)
	if err := runDispatch(ctx, []string{"scan", "--quote", "go"}); err != nil {
		t.Fatalf("scan once brand.md is written: %v", err)
	}
	if strings.Join(*started, ",") != "found,onhold,scan" {
		t.Fatalf("started = %v", *started)
	}
}
