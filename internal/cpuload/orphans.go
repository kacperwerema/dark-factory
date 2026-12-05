package cpuload

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// An orphaned test process is one a test run left behind: its parent is
// gone (ppid 1), its command or its working folder is under a test temp
// dir (tmuxguard's dft-*, go's go-build*, a t.TempDir named TestXxx…), and
// it has been on the CPU for OrphanAfter or more. On 2026-11-27 two bash
// scripts of an interrupted test ran at 100% each for 5.5 h; the hold line
// counted them as "other (bash x2)" and nothing named them
// (factory/the-tick-names-orphaned-test-processes-…). This file names
// them; it never signals one: the kill is the owner's.

// OrphanAfter is the CPU time past which an orphaned test process is named.
const OrphanAfter = 30 * time.Minute

// OrphanProject and OrphanSource are where the split counts orphaned test
// processes: dark-factory's tests left them, "dark-factory 69% (orphaned
// test x2)".
const (
	OrphanProject = "dark-factory"
	OrphanSource  = "orphaned test"
)

// Orphan is one orphaned test process: its pid, the test it came from,
// the test temp dir that marks it and its CPU time.
type Orphan struct {
	PID     int           `json:"pid"`
	Test    string        `json:"test"`
	Dir     string        `json:"dir"`
	CPUTime time.Duration `json:"cpu_time"`
}

// Kill is the command the owner runs to stop it.
func (o Orphan) Kill() string { return "kill " + strconv.Itoa(o.PID) }

// Line is the tick's line for it.
func (o Orphan) Line() string {
	return fmt.Sprintf("orphaned test: pid %d (%s) on CPU %s, its parent gone, in %s: the owner stops it with %s",
		o.PID, o.Test, o.CPUTime.Round(time.Minute), o.Dir, o.Kill())
}

// cwdsOf are the processes' working folders, a pid missing when its
// can't be read: /proc on Linux, one lsof call for all of them elsewhere
// (one per process took a second over the system's daemons). A var for
// tests; only processes that pass the other checks are asked.
var cwdsOf = func(pids []int) map[int]string {
	out := map[int]string{}
	var ask []string
	for _, pid := range pids {
		if p, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid)); err == nil {
			out[pid] = p
			continue
		}
		ask = append(ask, strconv.Itoa(pid))
	}
	if len(ask) == 0 {
		return out
	}
	// lsof exits 1 when one pid is gone; what it printed still counts.
	ctx, cancel := context.WithTimeout(context.Background(), psLimit)
	defer cancel()
	b, _ := exec.CommandContext(ctx, "lsof", "-a", "-p", strings.Join(ask, ","), "-d", "cwd", "-Fpn").Output()
	pid := 0
	for _, line := range strings.Split(string(b), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n/") && pid > 0:
			out[pid] = line[1:]
		}
	}
	return out
}

// Orphans are procs' orphaned test processes, in procs' order.
func Orphans(procs []Proc) []Orphan {
	cands, noPath := candidates(procs)
	var cwds map[int]string
	if len(noPath) > 0 {
		cwds = cwdsOf(noPath)
	}
	var out []Orphan
	for _, p := range cands {
		dir, test := testDirIn(p.Command)
		if dir == "" {
			dir, test = testDirIn(cwds[p.PID])
		}
		if dir == "" {
			continue
		}
		if test == "" {
			test = testFlag(p.Command)
		}
		if test == "" {
			test = "test " + filepath.Base(dir)
		}
		out = append(out, Orphan{PID: p.PID, Test: test, Dir: dir, CPUTime: p.CPUTime})
	}
	return out
}

// candidates are the processes that may be orphaned tests (parent gone,
// OrphanAfter on the CPU) and, of those, the pids whose command names no
// test folder, so cwdsOf is asked for their working folder. On a Mac most
// of the second are the system's long-running daemons (49 of ~790
// processes on the owner's), and their one lsof costs Read as much as its
// ps does.
func candidates(procs []Proc) (cands []Proc, noPath []int) {
	for _, p := range procs {
		if p.PPID != 1 || p.CPUTime < OrphanAfter {
			continue
		}
		cands = append(cands, p)
		if dir, _ := testDirIn(p.Command); dir == "" {
			noPath = append(noPath, p.PID)
		}
	}
	return cands, noPath
}

// testDirIn is the first test temp dir an absolute path in s runs
// through, up to and with its marking folder, and the test its TestXxx
// folder names ("" without one).
func testDirIn(s string) (dir, test string) {
	for _, word := range strings.Fields(s) {
		i := strings.Index(word, "/")
		if i < 0 {
			continue
		}
		path := word[i:]
		parts := strings.Split(path, "/")
		mark := -1
		for j, c := range parts {
			if isTestFolder(c) {
				if mark < 0 {
					mark = j
				}
				if n := testName(c); n != "" {
					return strings.Join(parts[:j+1], "/"), n
				}
			}
		}
		if mark >= 0 {
			return strings.Join(parts[:mark+1], "/"), ""
		}
	}
	return "", ""
}

// isTestFolder is whether a path's folder marks a test temp dir.
func isTestFolder(c string) bool {
	return strings.HasPrefix(c, "dft-") || strings.HasPrefix(c, "go-build") || testName(c) != ""
}

// testName is the test a t.TempDir folder names: "TestXxx" and the
// random number os.MkdirTemp adds (8 digits or more) dropped, so a test
// ending in a digit loses it too and the name still works for -run; ""
// when the folder isn't a test's.
func testName(c string) string {
	if !strings.HasPrefix(c, "Test") || len(c) < 5 {
		return ""
	}
	if r := c[4]; !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
		return ""
	}
	end := len(c)
	for end > 4 && c[end-1] >= '0' && c[end-1] <= '9' {
		end--
	}
	if len(c)-end >= 8 {
		return c[:end]
	}
	return c
}

// testFlag is a test binary's -test.run (or -run) value, "" without one.
func testFlag(cmd string) string {
	f := strings.Fields(cmd)
	for i, a := range f {
		for _, flag := range []string{"-test.run", "-run"} {
			if a == flag && i+1 < len(f) {
				return f[i+1]
			}
			if v, ok := strings.CutPrefix(a, flag+"="); ok {
				return v
			}
		}
	}
	return ""
}

// ParseCPUTime reads ps's time column: "[DD-]HH:MM:SS" (Linux) or
// "MMM:SS.ss" (macOS).
func ParseCPUTime(s string) (time.Duration, bool) {
	var days int
	if d, rest, ok := strings.Cut(s, "-"); ok {
		n, err := strconv.Atoi(d)
		if err != nil {
			return 0, false
		}
		days, s = n, rest
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	sec, err := strconv.ParseFloat(strings.Replace(parts[len(parts)-1], ",", ".", 1), 64)
	if err != nil || sec < 0 {
		return 0, false
	}
	total := float64(days)*86400 + sec
	mult := 60.0
	for i := len(parts) - 2; i >= 0; i-- {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return 0, false
		}
		total += float64(n) * mult
		mult *= 60
	}
	return time.Duration(total * float64(time.Second)), true
}
