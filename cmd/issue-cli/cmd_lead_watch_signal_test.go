package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// AC1: a lead watch stopped by SIGTERM (a kill) takes its probe with it.
func TestLeadWatchSIGTERMStopsItsProbe(t *testing.T) {
	leadWatchSignalStopsProbe(t, syscall.SIGTERM)
}

// AC2: so does one whose terminal closed (SIGHUP).
func TestLeadWatchSIGHUPStopsItsProbe(t *testing.T) {
	leadWatchSignalStopsProbe(t, syscall.SIGHUP)
}

// leadWatchSignalStopsProbe runs lead watch as a program with a probe that
// is a shell starting a sleep and waiting on it, as `lead tick --watch`
// waits on its own sleep, sends the watch sig and checks neither is left
// 2 s after the watch exits; before the fix both ran on with parent pid 1.
func leadWatchSignalStopsProbe(t *testing.T, sig syscall.Signal) {
	dir := t.TempDir()
	pids := filepath.Join(dir, "pids")
	// The shell writes its own pid and the sleep's, aside and renamed
	// into place, so the poll never reads half a record.
	probe := `sleep 300 & echo "$$ $!" > "$PIDS.tmp" && mv "$PIDS.tmp" "$PIDS"; wait`
	cfg := writeProjectsConfig(t, dir, "alpha")
	cmd := exec.Command(os.Args[0], "--config", cfg, "--project", "alpha", "lead", "watch", "--run", probe, "--every", "10s")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "ISSUE_CLI_TEST_AS_CLI=1", "PIDS="+pids)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var probePIDs []int
	t.Cleanup(func() {
		cmd.Process.Kill()
		for _, p := range probePIDs {
			syscall.Kill(p, syscall.SIGKILL)
		}
	})
	waitFor(t, "the probe to start", func() bool {
		select {
		case err := <-exited:
			t.Fatalf("lead watch exited before its probe started (%v): %s", err, out.String())
		default:
		}
		b, err := os.ReadFile(pids)
		if err != nil {
			return false
		}
		probePIDs = nil
		for _, f := range strings.Fields(string(b)) {
			if n, err := strconv.Atoi(f); err == nil {
				probePIDs = append(probePIDs, n)
			}
		}
		return len(probePIDs) == 2
	})
	if err := cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(60 * time.Second):
		t.Fatalf("lead watch did not exit after %s", sig)
	}
	// A poll: the deadline runs from the watch's exit.
	deadline := time.Now().Add(2 * time.Second)
	for {
		var left []int
		for _, p := range probePIDs {
			if processAlive(p) {
				left = append(left, p)
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %s to lead watch, its probe still runs 2 s later: pids %v (shell %d, sleep %d)", sig, left, probePIDs[0], probePIDs[1])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// processAlive reports whether pid runs: a zombie waiting for its reaper
// counts as gone, since it runs nothing.
func processAlive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	s := strings.TrimSpace(string(out))
	return s != "" && !strings.HasPrefix(s, "Z")
}
