package bench

import (
	"context"
	"sync"
	"time"
)

// budgetWatch polls the worker's transcript and cancels the task when the
// run's token or cost budget is spent.
type budgetWatch struct {
	mu          sync.Mutex
	over        string
	stopc, done chan struct{}
}

func watchBudget(sb *sandbox, env *Env, cli string, started time.Time, b *Benchmark, jobs int, run *Run, cancel context.CancelFunc) *budgetWatch {
	w := &budgetWatch{stopc: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		tick := time.NewTicker(env.Poll)
		defer tick.Stop()
		for {
			select {
			case <-w.stopc:
				return
			case <-tick.C:
				tr := sb.transcript(env, cli, started)
				Cost(&tr.Usage, b.Prices)
				if over := overBudget(b.Budget, jobs, run, env.now(), tr.Usage.Tokens(), tr.Usage.USD); over != "" {
					w.mu.Lock()
					w.over = over
					w.mu.Unlock()
					cancel()
					return
				}
			}
		}
	}()
	return w
}

// hit is the budget the watcher found spent, "" while none is.
func (w *budgetWatch) hit() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.over
}

// stop ends the watcher, waits until it is gone and returns hit.
func (w *budgetWatch) stop() string {
	close(w.stopc)
	<-w.done
	return w.hit()
}

// taskSessions is what a task's worker sessions left: the last one's
// output and error, and every session's result and briefing.
type taskSessions struct {
	stdout, stderr []byte
	werr           error
	results        []Usage
	resultsOK      bool
	workers        []benchWorker
}

// runSessions runs one worker per session: a worker that ends its turn at
// a session: fresh status it entered (a new stage: mark) is followed by a
// new one on that status's stage briefing, under the same caps.
func runSessions(ctx, wctx context.Context, sb *sandbox, env *Env, b *Benchmark, j job, cli, prompt string, watch *budgetWatch) taskSessions {
	s := taskSessions{resultsOK: cli != AgentCodex}
	marks := sb.stageMarks()
	for {
		at := env.now()
		s.workers = append(s.workers, benchWorker{at: at, status: sb.status, prompt: prompt, refs: sb.refs, memories: sb.memories})
		s.stdout, s.stderr, s.werr = runWorker(wctx, sb.work, NamedWorker(j.worker, SessionName(j.task)), prompt, sb.env(env))
		if u, ok := ParseResult(s.stdout); ok && s.resultsOK {
			Cost(&u, b.Prices)
			s.results = append(s.results, u)
		} else {
			s.resultsOK = false
		}
		if watch.hit() != "" || wctx.Err() != nil || len(s.workers) >= sb.maxSessions() {
			break
		}
		status, ok := sb.freshRestart(marks)
		if !ok {
			break
		}
		marks = sb.stageMarks()
		next, err := sb.prompt(ctx, env)
		if err != nil {
			env.logf("  no fresh session at %s: prompt: %v", status, err)
			break
		}
		env.logf("  session %d at %s", len(s.workers)+1, status)
		prompt = next
	}
	return s
}

// usage is the task's usage. A Codex stdout is no Claude Code result: a
// --json stream's last line would read as one, with the cached input
// counted twice. Every worker's result, summed; one without a result
// leaves the transcript's numbers (transcript), which read every session's
// file.
func (s taskSessions) usage(transcript Usage) Usage {
	if !s.resultsOK || len(s.results) == 0 {
		return transcript
	}
	u := sumUsage(s.results)
	u.ToolVersion = transcript.ToolVersion
	if u.Model == "" {
		u.Model = transcript.Model
	}
	return u
}
