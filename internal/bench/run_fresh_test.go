package bench

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/standin"
)

// freshWorkflow is fixtureWorkflow with testing a session: fresh status.
const freshWorkflow = `statuses:
  - name: backlog
  - name: in progress
  - name: testing
    session: fresh
  - name: done
`

// stageCLI answers dispatch-prompt --json with a prompt naming the sandbox
// issue's status now, as the stage briefing does.
func stageCLI(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bin", "issue-cli")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	standin.Write(t, path, `f="$(dirname "$ISSUE_VIEWER_CONFIG")/tracker/issues/calc/fix-add.md"
st=$(sed -n 's/^status: "\(.*\)"$/\1/p' "$f")
printf '{"prompt":"Session at %s."}\n' "$st"
`)
	return path
}

// stageWorker logs each prompt it gets (prompt<n>.seen in the sandbox). At
// in progress it moves the issue to testing with the stage: mark a real
// transition posts for the issue's own worker, and ends its turn; at
// testing it fixes Add and moves the issue to done. Each session prints a
// result of 1200 tokens and $0.10.
const stageWorker = `cat > "$BENCH_SANDBOX/p.txt"; n=$(ls "$BENCH_SANDBOX"/prompt*.seen 2>/dev/null | wc -l | tr -d ' '); cp "$BENCH_SANDBOX/p.txt" "$BENCH_SANDBOX/prompt$((n+1)).seen"
I="$(dirname "$ISSUE_VIEWER_CONFIG")/tracker/issues/calc/fix-add.md"
if grep -q 'Session at in progress' "$BENCH_SANDBOX/p.txt"; then
  sed -i.bak 's/^status: "in progress"$/status: "testing"/' "$I"; rm -f "$I.bak"
  printf '\n<!-- issue-viewer-comments\n{"id":1,"block":0,"date":"2026-11-26T10:00:00Z","text":"stage: fresh session at testing","status":"open","source":"cli","author":"agent-fix-add"}\n-->\n' >> "$I"
else
  printf 'package calc\n\nfunc Add(a, b int) int { return a + b }\n' > calc.go
  sed -i.bak 's/^status: "testing"$/status: "done"/' "$I"; rm -f "$I.bak"
fi
echo '{"type":"result","session_id":"s'$((n+1))'","num_turns":2,"total_cost_usd":0.10,"usage":{"input_tokens":1000,"output_tokens":200,"cache_read_input_tokens":0,"cache_creation_input_tokens":0},"modelUsage":{"claude-opus-5-5":{}}}'`

func seenPrompts(t *testing.T, sandbox string) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(sandbox, "prompt*.seen"))
	var out []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(data))
	}
	return out
}

func freshRun(t *testing.T, workflow, worker string) (*Run, string) {
	t.Helper()
	f := newFixture(t)
	env := f.env(t)
	env.Keep = true
	env.IssueCLI = stageCLI(t)
	wf := filepath.Join(t.TempDir(), "variant.yaml")
	write(t, wf, workflow)
	run, err := Execute(context.Background(), f.benchmark(worker, f.task), env, Options{Workflow: wf})
	if err != nil {
		t.Fatal(err)
	}
	return run, filepath.Join(env.TmpRoot, run.ID, "01")
}

// AC1, AC2: the worker ends its turn at the fresh status it entered; bench
// run starts a second worker on that status's dispatch-prompt, and sums.
func TestRunStartsANewWorkerAtAFreshStatusTheWorkerEntered(t *testing.T) {
	standinParallel(t)
	run, sandbox := freshRun(t, freshWorkflow, stageWorker)
	prompts := seenPrompts(t, sandbox)
	if len(prompts) != 2 || !strings.Contains(prompts[0], "Session at in progress.") || !strings.Contains(prompts[1], "Session at testing.") {
		t.Fatalf("prompts = %q", prompts)
	}
	for _, p := range prompts {
		if !strings.Contains(p, "Benchmark run") {
			t.Errorf("a session's prompt lacks the bench note: %q", p)
		}
	}
	r := run.Tasks[0]
	if r.Sessions != 2 || r.Outcome != OutcomePass || r.FinalStatus != "done" {
		t.Fatalf("sessions %d outcome %s %s final %q", r.Sessions, r.Outcome, r.Reason, r.FinalStatus)
	}
	if !r.Usage.Known || r.Usage.Tokens() != 2400 || !r.Usage.USDKnown || r.Usage.USD < 0.199 || r.Usage.USD > 0.201 || r.Usage.Turns != 4 {
		t.Fatalf("usage not summed over the workers: %+v", r.Usage)
	}
	var sessions []string
	for _, s := range r.Trace {
		sessions = append(sessions, s.Sessions...)
	}
	if !strings.Contains(strings.Join(sessions, ","), "bench-1") || !strings.Contains(strings.Join(sessions, ","), "bench-2") {
		t.Errorf("trace sessions = %v, want bench-1 and bench-2", sessions)
	}
	data, err := os.ReadFile(filepath.Join(RunDir(run.Benchmark, run.ID), "run.json"))
	if err != nil || !strings.Contains(string(data), `"sessions": 2`) {
		t.Errorf("run.json lacks sessions: 2 (%v)", err)
	}
}

// AC3: with no fresh status one worker runs the task, even when a mark is
// there: only a session: fresh status restarts.
func TestRunStartsOneWorkerOnAContinueWorkflow(t *testing.T) {
	standinParallel(t)
	run, sandbox := freshRun(t, fixtureWorkflow, stageWorker)
	if n := len(seenPrompts(t, sandbox)); n != 1 || run.Tasks[0].Sessions != 1 {
		t.Fatalf("prompts %d sessions %d, want one worker", n, run.Tasks[0].Sessions)
	}
	run, _ = freshRun(t, fixtureWorkflow, fixWorker)
	if r := run.Tasks[0]; r.Sessions != 1 || r.Outcome != OutcomePass {
		t.Fatalf("plain run: sessions %d outcome %s", r.Sessions, r.Outcome)
	}
}

// A worker the budget stopped is not restarted, though it entered a fresh
// status first.
func TestRunDoesNotRestartAWorkerTheBudgetStopped(t *testing.T) {
	standinParallel(t)
	f := newFixture(t)
	env := f.env(t)
	env.Home = t.TempDir()
	env.Keep = true
	env.IssueCLI = stageCLI(t)
	wf := filepath.Join(t.TempDir(), "variant.yaml")
	write(t, wf, freshWorkflow)
	worker := `I="$(dirname "$ISSUE_VIEWER_CONFIG")/tracker/issues/calc/fix-add.md"; cat > "$BENCH_SANDBOX/prompt1.seen"
sed -i.bak 's/^status: "in progress"$/status: "testing"/' "$I"; rm -f "$I.bak"
printf '\n<!-- issue-viewer-comments\n{"id":1,"block":0,"date":"2026-11-26T10:00:00Z","text":"stage: fresh session at testing","status":"open","source":"cli","author":"agent-fix-add"}\n-->\n' >> "$I"
d="$HOME/.claude/projects/$(pwd | sed 's/[^A-Za-z0-9]/-/g')"; mkdir -p "$d"
echo '{"type":"assistant","sessionId":"s","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":9000,"output_tokens":1}}}' > "$d/s.jsonl"; sleep 30`
	b := f.benchmark(worker, f.task)
	b.Budget.Tokens = 5000
	run, err := Execute(context.Background(), b, env, Options{Workflow: wf})
	if err != nil {
		t.Fatal(err)
	}
	r := run.Tasks[0]
	if r.Outcome != OutcomeBudget || r.Sessions != 1 {
		t.Fatalf("outcome %s sessions %d", r.Outcome, r.Sessions)
	}
	if n := len(seenPrompts(t, filepath.Join(env.TmpRoot, run.ID, "01"))); n != 1 {
		t.Errorf("%d workers started, want 1", n)
	}
}
