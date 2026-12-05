package procs

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Groups is the set of process groups a long-running command started and
// waits on (a lead watch's probe, a CI run's commands). Each child runs as
// the leader of its own group (Setpgid or Setsid), so a signal sent to the
// command's pid alone, a kill or a closed terminal's SIGHUP, never reaches
// it: the command's signal handler calls Stop, or the child runs on with
// parent pid 1.
type Groups struct {
	mu      sync.Mutex
	pgids   map[int]bool
	stopped bool
}

// ErrStopped: Start was refused because Stop already ran.
var ErrStopped = errors.New("stopping: no new child")

// Start starts cmd, whose SysProcAttr must make it a group leader, and
// records its group until Done. After Stop it starts nothing.
func (g *Groups) Start(cmd *exec.Cmd) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return ErrStopped
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if g.pgids == nil {
		g.pgids = map[int]bool{}
	}
	g.pgids[cmd.Process.Pid] = true
	return nil
}

// Done drops cmd's group once its Wait returned.
func (g *Groups) Done(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	g.mu.Lock()
	delete(g.pgids, cmd.Process.Pid)
	g.mu.Unlock()
}

// Stop sends SIGTERM to every group still recorded, waits up to grace for
// them to go, and sends SIGKILL to what is left. Start refuses from then on.
func (g *Groups) Stop(grace time.Duration) {
	g.mu.Lock()
	g.stopped = true
	var pgids []int
	for p := range g.pgids {
		pgids = append(pgids, p)
	}
	g.mu.Unlock()
	for _, p := range pgids {
		_ = syscall.Kill(-p, syscall.SIGTERM)
	}
	for until := time.Now().Add(grace); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		alive := false
		for _, p := range pgids {
			if syscall.Kill(-p, 0) == nil {
				alive = true
			}
		}
		if !alive {
			return
		}
	}
	for _, p := range pgids {
		_ = syscall.Kill(-p, syscall.SIGKILL)
	}
}
