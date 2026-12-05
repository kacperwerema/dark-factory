package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/cpuload"
)

// A live process stands in for an orphaned test: the stand-in ps listing
// gives its pid ppid 1, 45 min on the CPU and a command under a test temp
// dir. The tick names it once with the kill command, counts it as
// dark-factory's in the load hold, and the process is still running after
// it: the tick sends no signal (AC1-AC3).
func TestLeadTickNamesOrphanedTestsAndNeverKills(t *testing.T) {
	proj, _, _ := tickProject(t)
	stubStart(t)
	mustQ(t, proj, "add", "high", "--quote", queueWords)
	setLoad(32)

	victim := exec.Command("sleep", "600")
	if err := victim.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- victim.Wait() }()
	t.Cleanup(func() { victim.Process.Kill(); <-exited })
	pid := victim.Process.Pid

	listing := fmt.Sprintf(`
    1     0   0.3   12:01.50 /sbin/launchd
%5d     1 100.0   45:00.00 bash /var/folders/ab/T/dft-1234/TestLibStepOptionMissingItsValueExits21234567890/001/check.sh --steps
  300     1  20.0  901:10.00 /System/Library/CoreServices/WindowServer
`, pid)
	s := cpuload.Sum(cpuload.ParsePS(listing), nil, nil, time.Now())
	s.Load1, s.Load5, s.Cores = 32, 32, 14
	stubSample(t, &s)

	t0 := time.Date(2026, 11, 27, 7, 20, 0, 0, time.Local)
	out := handTickAt(t, proj, t0)
	want := fmt.Sprintf("orphaned test: pid %d (TestLibStepOptionMissingItsValueExits) on CPU 45m0s, its parent gone, in /var/folders/ab/T/dft-1234/TestLibStepOptionMissingItsValueExits21234567890: the owner stops it with kill %d", pid, pid)
	assertContains(t, out, want)
	assertContains(t, out, "dark-factory 83% (orphaned test)")
	if strings.Contains(out, "other 83%") || strings.Contains(out, "(bash") {
		t.Errorf("the hold line counts the orphan as other's bash:\n%s", out)
	}
	if out := handTickAt(t, proj, t0.Add(5*time.Minute)); strings.Contains(out, "orphaned test: pid") {
		t.Errorf("the orphan was named again on the next tick:\n%s", out)
	}

	select {
	case err := <-exited:
		t.Fatalf("the tick stopped the orphaned process (%v): the kill is the owner's", err)
	case <-time.After(100 * time.Millisecond):
	}
}
