package procs

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Stop takes the child and what it started (a grandchild in the same
// group), a shell that ignores SIGTERM included; Start refuses after it.
func TestGroupsStopEndsTheWholeGroup(t *testing.T) {
	pids := filepath.Join(t.TempDir(), "pids")
	var g Groups
	// The shell ignores SIGTERM, so only the SIGKILL after grace ends it.
	cmd := exec.Command("/bin/sh", "-c", `trap '' TERM; sleep 300 & echo "$$ $!" > "$PIDS.tmp" && mv "$PIDS.tmp" "$PIDS"; wait`)
	cmd.Env = append(os.Environ(), "PIDS="+pids)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := g.Start(cmd); err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	go func() { cmd.Wait(); g.Done(cmd); close(waited) }()
	var both []int
	t.Cleanup(func() {
		for _, p := range both {
			syscall.Kill(p, syscall.SIGKILL)
		}
	})
	deadline := time.Now().Add(30 * time.Second)
	for len(both) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("the child never wrote its pids")
		}
		time.Sleep(20 * time.Millisecond)
		b, _ := os.ReadFile(pids)
		both = nil
		for _, f := range strings.Fields(string(b)) {
			if n, err := strconv.Atoi(f); err == nil {
				both = append(both, n)
			}
		}
	}
	g.Stop(200 * time.Millisecond)
	select {
	case <-waited:
	case <-time.After(30 * time.Second):
		t.Fatal("the child outlived Stop")
	}
	deadline = time.Now().Add(30 * time.Second)
	for Alive(both[1]) && !zombie(both[1], psTimeout) {
		if time.Now().After(deadline) {
			t.Fatalf("the grandchild (pid %d) outlived Stop", both[1])
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := g.Start(exec.Command("/bin/sh", "-c", "true")); !errors.Is(err, ErrStopped) {
		t.Fatalf("Start after Stop = %v, want ErrStopped", err)
	}
}
