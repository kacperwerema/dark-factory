package tmuxguard_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tmuxguard"
)

// A pane's processes outlive `tmux kill-server`: it closes the panes and
// returns, and on a loaded machine a pane still writes into its test's
// t.TempDir while the test's cleanup removes it. TestNewcomerWalkthrough
// failed internal/viewer that way on 2026-11-21 ("viewer.test left
// TestNewcomerWalkthrough<N> in TMPDIR"). Here the pane ignores SIGHUP and
// writes once the test lets it, after KillServer returned: once KillServer
// returns, nothing of the server writes any more.
func TestKillServerLeavesNothingRunning(t *testing.T) {
	if paneWritesAfter(t, func(sock string) { tmuxguard.KillServer(sock, tmuxguard.EnvWithoutTMUX()) }, 2*time.Second) {
		t.Error("the pane wrote after KillServer returned: its process outlived the server")
	}
}

// The check above has to see a pane that outlives its kill: a bare
// `tmux kill-server` (KillServer without killing the pane processes)
// leaves the HUP-ignoring pane running, and it writes.
func TestKillServerCheckSeesAPaneThatOutlivesTheKill(t *testing.T) {
	bare := func(sock string) {
		kill := exec.Command("tmux", "-S", sock, "kill-server")
		kill.Env = tmuxguard.EnvWithoutTMUX()
		_ = kill.Run()
	}
	if !paneWritesAfter(t, bare, 20*time.Second) {
		t.Error("a pane left running by a bare tmux kill-server never wrote: the check can't tell a KillServer that leaves panes running")
	}
}

// paneWritesAfter starts a tmux server whose pane ignores SIGHUP and waits
// for a go file the test creates only after kill(socket) returned, then
// writes. It reports whether the pane wrote within wait. A loaded machine
// can't make it write before the kill: KillServer took 0.9-2.2 s under
// 80 busy loops, and the pane's old one-second sleep wrote before the kill
// reached it (red on main at 0d325a2).
func paneWritesAfter(t *testing.T, kill func(socket string), wait time.Duration) bool {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	dir := t.TempDir()
	sockDir, err := os.MkdirTemp("/tmp", "tmg-") // tmux's ~104-byte socket path limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	sock := filepath.Join(sockDir, "s")
	started, goFile, late := filepath.Join(dir, "started"), filepath.Join(dir, "go"), filepath.Join(dir, "late")
	// The pane gives up after about 60 s, so a pane nothing killed never
	// outlives its test by much.
	script := `trap "" HUP; : > ` + started + `; i=0; while [ ! -e ` + goFile + ` ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done; [ -e ` + goFile + ` ] && echo late > ` + late
	start := exec.Command("tmux", "-S", sock, "new-session", "-d", "sh", "-c", script)
	start.Env = tmuxguard.EnvWithoutTMUX()
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatalf("tmux new-session: %v\n%s", err, out)
	}
	defer tmuxguard.KillServer(sock, tmuxguard.EnvWithoutTMUX())
	for i := 0; i < 400; i++ {
		if _, err := os.Stat(started); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(started); err != nil {
		t.Fatal("the pane never started")
	}
	kill(sock)
	if err := os.WriteFile(goFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(late); err == nil {
			return true
		}
	}
	return false
}
