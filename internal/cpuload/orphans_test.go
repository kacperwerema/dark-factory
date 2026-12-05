package cpuload

import (
	"strings"
	"testing"
	"time"
)

// orphanListing is a ps listing with the time column: the two bash
// scripts an interrupted test left on 2026-11-27 (parent gone, 5.5 h on
// the CPU, under tmuxguard's dft-* and a t.TempDir), a test binary left
// in go-build, one whose command names no path but whose cwd is a test's,
// and what must not be named: a daemon of the system, an orphan under 30
// min, a test script whose parent is still there, and a child of the
// first orphan.
const orphanListing = `
    1     0   0.3   12:01.50 /sbin/launchd
  300     1  30.0  901:10.00 /System/Library/CoreServices/WindowServer
  400     1 100.0  330:12.34 bash /var/folders/ab/T/dft-1234/TestLibStepOptionMissingItsValueExits21234567890/001/check.sh --steps
  401     1  99.5 05:30:00 bash /var/folders/ab/T/dft-1234/TestLibStepOptionMissingItsValueExits21234567891/001/check.sh --steps
  402   400   2.0    0:40.00 sleep 1
  410     1  80.0   45:00.00 /tmp/go-build998877/b001/checks.test -test.run=TestSlow -test.timeout=10m
  420     1  60.0   50:00.00 bash -c loop
  430     1  90.0   10:00.00 bash /var/folders/ab/T/dft-9/TestQuick1234567890/001/x.sh
  440   500  90.0   90:00.00 bash /var/folders/ab/T/dft-9/TestLive1234567890/001/x.sh
  500     1   0.0    0:01.00 go test ./internal/checks/
`

func stubCwds(t *testing.T, cwds map[int]string) *[]int {
	t.Helper()
	var asked []int
	orig := cwdsOf
	cwdsOf = func(pids []int) map[int]string {
		asked = append(asked, pids...)
		return cwds
	}
	t.Cleanup(func() { cwdsOf = orig })
	return &asked
}

// AC1: one orphan per process with ppid 1, its command or cwd under a
// test temp dir, on the CPU for 30 min or more; with its pid, its test
// and the kill command.
func TestOrphansNamesLeftTestProcesses(t *testing.T) {
	asked := stubCwds(t, map[int]string{420: "/var/folders/ab/T/dft-77/TestRunsForever9876543210/002"})
	got := Orphans(ParsePS(orphanListing))
	want := []Orphan{
		{400, "TestLibStepOptionMissingItsValueExits", "/var/folders/ab/T/dft-1234/TestLibStepOptionMissingItsValueExits21234567890", 330*time.Minute + 12340*time.Millisecond},
		{401, "TestLibStepOptionMissingItsValueExits", "/var/folders/ab/T/dft-1234/TestLibStepOptionMissingItsValueExits21234567891", 330 * time.Minute},
		{410, "TestSlow", "/tmp/go-build998877", 45 * time.Minute},
		{420, "TestRunsForever", "/var/folders/ab/T/dft-77/TestRunsForever9876543210", 50 * time.Minute},
	}
	if len(got) != len(want) {
		t.Fatalf("orphans = %+v\nwant %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("orphan %d = %+v\nwant %+v", i, got[i], want[i])
		}
	}
	// Only the candidates whose command names no test dir are looked up.
	for _, pid := range *asked {
		if pid != 300 && pid != 420 {
			t.Errorf("cwd looked up for pid %d: only ppid-1 processes over 30 min whose command names no test dir are", pid)
		}
	}
	line := got[0].Line()
	for _, w := range []string{"pid 400", "TestLibStepOptionMissingItsValueExits", "5h30m", "kill 400"} {
		if !strings.Contains(line, w) {
			t.Errorf("line %q lacks %q", line, w)
		}
	}
}

// AC2: the split counts orphaned tests (and their children) as
// dark-factory's, source "orphaned test", not other's bash.
func TestSplitCountsOrphansAsDarkFactory(t *testing.T) {
	stubCwds(t, nil)
	s := Sum(ParsePS(orphanListing), nil, nil, time.Now())
	if len(s.Orphans) != 3 {
		t.Fatalf("sample orphans = %+v, want 400, 401, 410", s.Orphans)
	}
	sp := Split(s)
	if !strings.Contains(sp, "dark-factory ") || !strings.Contains(sp, "(orphaned test x3, sleep)") {
		t.Errorf("split = %q, want dark-factory with (orphaned test x3, sleep)", sp)
	}
	for _, pc := range s.Projects {
		if pc.Project == OrphanProject && pc.CPU != 100+99.5+80+2 {
			t.Errorf("dark-factory CPU = %v, want the orphans and their child, 281.5", pc.CPU)
		}
		if pc.Project != Other {
			continue
		}
		for _, src := range pc.Top {
			if src.Name == "bash" && src.N > 3 {
				t.Errorf("other still counts the orphaned bash scripts: %+v", pc.Top)
			}
		}
	}
}

func TestParseCPUTime(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"0:01.50":     1500 * time.Millisecond,
		"330:12.34":   330*time.Minute + 12340*time.Millisecond,
		"05:30:00":    330 * time.Minute,
		"2-01:00:00":  49 * time.Hour,
		"1,5":         -1,
		"bash":        -1,
		"/sbin/x:1:2": -1,
	} {
		got, ok := ParseCPUTime(in)
		if want < 0 {
			if ok {
				t.Errorf("ParseCPUTime(%q) = %v, want no time", in, got)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("ParseCPUTime(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
}
