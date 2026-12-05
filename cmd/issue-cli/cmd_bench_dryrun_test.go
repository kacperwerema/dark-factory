package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/bench"
	"github.com/kacperwerema/dark-factory/internal/standin"
)

// dryRunBench saves a benchmark whose worker is a stand-in CLI that leaves
// a marker when started, and swaps the run and the setup build for ones
// that fail the test: a dry run reaches none of them. It returns the
// marker's path.
func dryRunBench(t *testing.T) string {
	t.Helper()
	t.Setenv("ISSUE_VIEWER_BENCH_DIR", t.TempDir())
	dir := t.TempDir()
	marker := filepath.Join(dir, "worker-started")
	worker := filepath.Join(dir, "bin", "claude")
	if err := os.MkdirAll(filepath.Dir(worker), 0o755); err != nil {
		t.Fatal(err)
	}
	standin.Write(t, worker, "touch '"+marker+"'\necho '{\"type\":\"result\",\"total_cost_usd\":1}'\n")
	b := bench.New("dry")
	b.Tasks = []bench.Task{{Project: "orchard", Slug: "a"}}
	b.Worker = worker
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	saveExec, saveCLI := benchExecute, benchCLIFor
	t.Cleanup(func() { benchExecute, benchCLIFor = saveExec, saveCLI })
	benchExecute = func(context.Context, *bench.Benchmark, bench.Env, bench.Options) (*bench.Run, error) {
		t.Error("a dry run started the run")
		return nil, nil
	}
	benchCLIFor = func(context.Context, string, string, string, io.Writer) (string, string, string, error) {
		t.Error("a dry run built an issue-cli")
		return "", "", "", nil
	}
	return marker
}

func writeDryWorkflow(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "workflow.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// AC1: a dry run lists each session: fresh status and whether the harness
// restarts there, starts no worker and needs no --quote in an agent session.
func TestBenchRunDryRunListsFreshStatuses(t *testing.T) {
	marker := dryRunBench(t)
	asWorker(t)
	wf := writeDryWorkflow(t, `statuses:
  - name: backlog
  - name: in progress
  - name: testing
    session: fresh
  - name: shipping
    session: fresh
  - name: done
`)
	ctx, out, _ := newTestContext(nil, false)
	if err := runBench(ctx, []string{"run", "dry", "--workflow", wf, "--dry-run"}); err != nil {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	for _, want := range []string{"no worker started, no tokens spent", "workflow " + wf, "testing (session: fresh): restarts", "shipping (session: fresh): restarts"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the stand-in worker ran")
	}

	ctx, out, _ = newTestContext(nil, true)
	if err := runBench(ctx, []string{"run", "dry", "--workflow", wf, "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	var got []benchDryWorkflow
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got) != 1 || len(got[0].Statuses) != 2 || !got[0].Statuses[0].Restarts {
		t.Errorf("json = %+v", got)
	}

	plain := writeDryWorkflow(t, "statuses:\n  - name: backlog\n  - name: done\n")
	ctx, out, _ = newTestContext(nil, false)
	if err := runBench(ctx, []string{"run", "dry", "--workflow", plain, "--dry-run"}); err != nil || !strings.Contains(out.String(), "no session: fresh status") {
		t.Errorf("no fresh status: %v\n%s", err, out)
	}
}

// AC2: a status the harness cannot restart at fails the dry run, named.
func TestBenchRunDryRunFailsOnAStatusItCannotRestart(t *testing.T) {
	marker := dryRunBench(t)
	asOwner(t)
	wf := writeDryWorkflow(t, `statuses:
  - name: backlog
  - name: in progress
    session: fresh
  - name: publish
    session: fresh
  - name: done
    session: fresh
transitions:
  - from: in progress
    to: publish
    actions:
      - type: require_human_approval
        status: publish
        owner_only: true
`)
	ctx, out, _ := newTestContext(nil, false)
	err := runBench(ctx, []string{"run", "dry", "--workflow", wf, "--dry-run"})
	if err == nil {
		t.Fatalf("dry run passed:\n%s", out)
	}
	for _, want := range []string{`"publish"`, `"done"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
	if strings.Contains(err.Error(), `"in progress"`) {
		t.Errorf("error names a status it restarts: %v", err)
	}
	if !strings.Contains(out.String(), "publish (session: fresh): cannot restart: every move into it is an owner_only gate") || !strings.Contains(out.String(), "done (session: fresh): cannot restart") {
		t.Errorf("out:\n%s", out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the stand-in worker ran")
	}
}

// typedDryWorkflow gates publish owner_only only in the release type's
// overlay; tweak's path never enters publish.
const typedDryWorkflow = `statuses:
  - name: backlog
  - name: in progress
  - name: publish
    session: fresh
  - name: done
transitions:
  - from: in progress
    to: publish
    actions:
      - type: require_human_approval
        status: publish
types:
  release:
    description: owner publishes
    transitions:
      - from: in progress
        to: publish
        replace: true
        actions:
          - type: require_human_approval
            status: publish
            owner_only: true
  tweak:
    description: no publish
    path: [backlog, in progress, done]
`

// setDryTaskTypes gives the dry benchmark one task per type.
func setDryTaskTypes(t *testing.T, types ...string) {
	t.Helper()
	b, err := bench.Load("dry")
	if err != nil {
		t.Fatal(err)
	}
	b.Tasks = nil
	for i, typ := range types {
		b.Tasks = append(b.Tasks, bench.Task{Project: "orchard", Slug: fmt.Sprintf("t%d", i), Type: typ})
	}
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
}

// The plan is read per task type, the type's overlay and path merged: a
// release task cannot restart at publish (its overlay gates it owner_only),
// a tweak task never enters publish.
func TestBenchRunDryRunReadsTheTaskTypeOverlay(t *testing.T) {
	dryRunBench(t)
	asWorker(t)
	wf := writeDryWorkflow(t, typedDryWorkflow)

	setDryTaskTypes(t, "tweak")
	ctx, out, _ := newTestContext(nil, false)
	if err := runBench(ctx, []string{"run", "dry", "--workflow", wf, "--dry-run"}); err != nil {
		t.Fatalf("tweak never enters publish, yet: %v\n%s", err, out)
	}
	if strings.Contains(out.String(), "publish") || !strings.Contains(out.String(), "workflow "+wf+" (type tweak)") {
		t.Errorf("tweak:\n%s", out)
	}

	setDryTaskTypes(t, "release", "tweak")
	ctx, out, _ = newTestContext(nil, false)
	err := runBench(ctx, []string{"run", "dry", "--workflow", wf, "--dry-run"})
	if err == nil || !strings.Contains(err.Error(), `"publish" (`+wf+`, type release)`) {
		t.Errorf("release: err = %v\n%s", err, out)
	}
	if !strings.Contains(out.String(), "publish (session: fresh): cannot restart: every move into it is an owner_only gate") {
		t.Errorf("release:\n%s", out)
	}

	ctx, out, _ = newTestContext(nil, true)
	_ = runBench(ctx, []string{"run", "dry", "--workflow", wf, "--dry-run"})
	var got []benchDryWorkflow
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got) != 2 || got[0].Type != "release" || got[1].Type != "tweak" || len(got[0].Statuses) != 1 || got[0].Statuses[0].Restarts || len(got[1].Statuses) != 0 {
		t.Errorf("json = %+v", got)
	}
}

// AC2: a workflow without types prints what it printed before, whatever
// the tasks' types: no type line, one plan per file.
func TestBenchRunDryRunWithoutTypesIsUnchanged(t *testing.T) {
	dryRunBench(t)
	asWorker(t)
	wf := writeDryWorkflow(t, "statuses:\n  - name: backlog\n  - name: in progress\n  - name: testing\n    session: fresh\n  - name: done\n")
	setDryTaskTypes(t, "bugfix", "feature", "")
	ctx, out, _ := newTestContext(nil, false)
	if err := runBench(ctx, []string{"run", "dry", "--workflow", wf, "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	want := "bench run dry --dry-run: no worker started, no tokens spent\n\nworkflow " + wf + "\n  testing (session: fresh): restarts: a new worker starts on its stage briefing (dispatch-prompt) when one ends its turn there\n"
	if out.String() != want {
		t.Errorf("out:\n%q\nwant\n%q", out.String(), want)
	}
	ctx, out, _ = newTestContext(nil, true)
	if err := runBench(ctx, []string{"run", "dry", "--workflow", wf, "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), `"type"`) {
		t.Errorf("json names a type:\n%s", out)
	}
}

// The warning before a run reads the tasks' types as the dry run does.
func TestWarnUnrestartableReadsTheTaskTypeOverlay(t *testing.T) {
	dryRunBench(t)
	wf := writeDryWorkflow(t, typedDryWorkflow)
	byBox := map[string]string{bench.ProductWorkflow: wf}
	for _, c := range []struct {
		typ  string
		warn bool
	}{{"tweak", false}, {"release", true}} {
		setDryTaskTypes(t, c.typ)
		b, err := bench.Load("dry")
		if err != nil {
			t.Fatal(err)
		}
		ctx, _, errOut := newTestContext(nil, false)
		warnUnrestartable(ctx, b, byBox)
		if got := strings.Contains(errOut.String(), "session: fresh publish;"); got != c.warn {
			t.Errorf("%s: warned %v:\n%s", c.typ, got, errOut)
		}
	}
	ctx, _, errOut := newTestContext(nil, false)
	warnUnrestartable(ctx, &bench.Benchmark{Name: "dry"}, nil)
	if errOut.Len() != 0 {
		t.Errorf("no --workflow warned: %s", errOut)
	}
}
