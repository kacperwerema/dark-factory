package procs_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/procs"
	"github.com/kacperwerema/dark-factory/internal/standin"
)

// A ps that doesn't answer (seen once at load 261: StopTree(pid, 5s)
// returned after 6m) can't hold StopTree past its wait, whichever of its
// ps calls it is. What StopTree knew of the tree by then is killed, never
// left frozen, and it doesn't report a tree gone that it couldn't see.
func TestStopTreeReturnsWhenPSHangs(t *testing.T) {
	for _, tc := range []struct {
		name string
		// hang is the list call that hangs, 0 for every state call.
		hang int
		// killed: the child is dead when StopTree returns.
		killed bool
	}{
		{"the first list", 1, false},
		{"the list after the freeze", 2, true},
		{"the state of a killed process", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The stand-in records that it hangs. When no call got that far
			// in StopTree's wait, the case checked nothing (its start can
			// wait on macOS's first-exec check): again with a longer wait.
			var child *exec.Cmd
			var pid int
			var pids []int
			for wait := 5 * time.Second; len(pids) == 0; wait *= 3 {
				if wait > 60*time.Second {
					t.Fatal("no ps call hung, not in 45 s either: the case checks nothing")
				}
				child, pid, pids = stopTreeWithHungPS(t, tc.hang, wait)
			}
			for _, p := range pids {
				for i := 0; i < 400 && procs.Alive(p); i++ {
					time.Sleep(25 * time.Millisecond)
				}
				if procs.Alive(p) {
					t.Errorf("the hung ps (pid %d) is still running", p)
				}
			}
			if !tc.killed {
				// Nothing was listed, so StopTree could not tell the tree
				// from its own ancestors: the child is as it was.
				var ws syscall.WaitStatus
				if got, err := syscall.Wait4(pid, &ws, syscall.WNOHANG|syscall.WUNTRACED, nil); got != 0 || err != nil {
					t.Errorf("the child was stopped or killed on an unread process list: wait4 = %d, %v, status %#x", got, err, ws)
				}
				return
			}
			state, err := child.Process.Wait()
			if err != nil {
				t.Fatal(err)
			}
			if ws := state.Sys().(syscall.WaitStatus); !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
				t.Errorf("the child ended %v, want a SIGKILL", state)
			}
		})
	}
}

// stopTreeWithHungPS runs StopTree over a child of its own with a ps that
// hangs on list call hang, and returns the child and the pids of the ps
// calls that hung. It fails the test when StopTree doesn't return in wait
// or reports the tree gone.
func stopTreeWithHungPS(t *testing.T, hang int, wait time.Duration) (*exec.Cmd, int, []int) {
	t.Helper()
	child := exec.Command(os.Args[0])
	child.Env = append(os.Environ(), "PROCS_HELPER=sleep")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	pid := child.Process.Pid
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_, _ = child.Process.Wait()
	})
	hung := fakePS(t, pid, hang)

	done := make(chan bool, 1)
	go func() { done <- procs.StopTree(pid, wait) }()
	select {
	case gone := <-done:
		// The result is judged only when a call hung: a ps that never got
		// to its hang may have answered.
		if pids := hung(); len(pids) > 0 {
			if gone {
				t.Error("StopTree reports the tree gone; its ps never answered")
			}
			return child, pid, pids
		}
	case <-time.After(wait + 55*time.Second):
		t.Fatalf("StopTree(pid, %s) had not returned after %s: it waits for a ps that hangs", wait, wait+55*time.Second)
	}
	return child, pid, nil
}

// fakePS puts a ps on PATH that lists pid as this process's child, and
// hangs on list call number hang (0: on every state call). The function it
// returns reads the pids of the calls that hung.
func fakePS(t *testing.T, pid, hang int) func() []int {
	t.Helper()
	dir := t.TempDir()
	calls, hung := filepath.Join(dir, "calls"), filepath.Join(dir, "hung")
	// One body for every test (internal/standin): the rest is environment.
	standin.Write(t, filepath.Join(dir, "ps"), `n=0
if [ "$1" = -axww ]; then
  echo x >> "$FAKEPS_CALLS"
  n=$(($(wc -l < "$FAKEPS_CALLS")))
fi
if [ "$n" = "$FAKEPS_HANG" ]; then
  echo $$ >> "$FAKEPS_HUNG"
  exec sleep 120
fi
if [ "$n" = 0 ]; then echo Z; exit 0; fi
printf '%s' "$FAKEPS_LIST"
`)
	t.Setenv("FAKEPS_CALLS", calls)
	t.Setenv("FAKEPS_HUNG", hung)
	t.Setenv("FAKEPS_HANG", strconv.Itoa(hang))
	t.Setenv("FAKEPS_LIST", fmt.Sprintf("%d 1 %d 01:00 the test\n%d %d %d 00:10 the child\n",
		os.Getpid(), os.Getuid(), pid, os.Getpid(), os.Getuid()))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	read := func() []int {
		b, _ := os.ReadFile(hung)
		var pids []int
		for _, f := range strings.Fields(string(b)) {
			if p, err := strconv.Atoi(f); err == nil {
				pids = append(pids, p)
			}
		}
		return pids
	}
	t.Cleanup(func() {
		for _, p := range read() {
			_ = syscall.Kill(p, syscall.SIGKILL)
		}
	})
	return read
}
