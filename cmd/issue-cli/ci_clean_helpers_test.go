package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/diskuse"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// treeBytes sums the files it can read and gives 0, never a panic, for a
// folder that is missing or that it can't read.
func TestTreeBytesOnMissingAndUnreadableFolders(t *testing.T) {
	dir := t.TempDir()
	if got := treeBytes(filepath.Join(dir, "missing")); got != 0 {
		t.Errorf("missing folder: treeBytes = %d, want 0", got)
	}

	tree := filepath.Join(dir, "tree")
	if err := os.MkdirAll(filepath.Join(tree, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "a"), make([]byte, 10), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "sub", "b"), make([]byte, 5), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := treeBytes(tree); got != 15 {
		t.Fatalf("readable tree: treeBytes = %d, want 15", got)
	}

	if os.Geteuid() == 0 {
		t.Skip("root ignores the unreadable folder")
	}
	sub := filepath.Join(tree, "sub")
	if err := os.Chmod(sub, 0); err != nil {
		t.Fatal(err)
	}
	// not a stand-in: gives the folder back its mode so TempDir's cleanup can remove it
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
	if got := treeBytes(tree); got != 10 {
		t.Errorf("tree with an unreadable subfolder: treeBytes = %d, want 10 (the readable file only)", got)
	}
	if got := treeBytes(sub); got != 0 {
		t.Errorf("unreadable folder: treeBytes = %d, want 0", got)
	}
}

// cleanVolumeNow reads the cache's volume, falls back to the home's, and
// on a read error of both reports OK=false instead of a made-up percentage.
func TestCleanVolumeNowReadsTheCacheVolumeAndRefusesOnReadError(t *testing.T) {
	prevVol, prevCache := diskuse.VolumeOf, cleanGoCacheDir
	t.Cleanup(func() { diskuse.VolumeOf, cleanGoCacheDir = prevVol, prevCache })
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home folder: " + err.Error())
	}
	cleanGoCacheDir = func() string { return "/stub/gocache" }

	var asked []string
	readable := map[string]diskuse.Volume{}
	diskuse.VolumeOf = func(p string) diskuse.Volume {
		asked = append(asked, p)
		return readable[p]
	}

	readable["/stub/gocache"] = diskuse.Volume{UsedPct: 81.5, FreeGB: 40, OK: true}
	readable[home] = diskuse.Volume{UsedPct: 12, FreeGB: 400, OK: true}
	if v := cleanVolumeNow(); !v.OK || v.UsedPct != 81.5 {
		t.Errorf("cache volume readable: got %+v, want the cache's 81.5%%", v)
	}

	delete(readable, "/stub/gocache")
	if v := cleanVolumeNow(); !v.OK || v.UsedPct != 12 {
		t.Errorf("cache volume unreadable: got %+v, want the home's 12%%", v)
	}

	delete(readable, home)
	asked = nil
	if v := cleanVolumeNow(); v.OK || v.UsedPct != 0 {
		t.Errorf("no volume readable: got %+v, want OK=false and no percentage", v)
	}
	if strings.Join(asked, ",") != "/stub/gocache,"+home {
		t.Errorf("read %q, want the cache's volume then the home's", asked)
	}

	cleanGoCacheDir = func() string { return "" }
	readable[home] = diskuse.Volume{UsedPct: 33, OK: true}
	asked = nil
	if v := cleanVolumeNow(); !v.OK || v.UsedPct != 33 || len(asked) != 1 {
		t.Errorf("no cache dir (GOCACHE=off): got %+v after reading %q, want the home's 33%% only", v, asked)
	}
}

func TestCIWindowName(t *testing.T) {
	for _, tc := range []struct{ slug, want string }{
		{"dark-factory", "ci-dark-factory"},
		{strings.Repeat("long-", 20) + "slug", "ci-" + strings.Repeat("long-", 20) + "slug"},
		{"team/app", "ci-team/app"},
		{"", "ci-"},
	} {
		if got := ciWindowName(&tracker.Project{Slug: tc.slug}); got != tc.want {
			t.Errorf("ciWindowName(%q) = %q, want %q", tc.slug, got, tc.want)
		}
	}
}

// With no tmux on PATH, startDetachedCI falls back to startBackgroundCI,
// which says it runs without tmux and where its log is, and the run's
// output lands in that log. No tmux is started, so no server is touched.
func TestStartBackgroundCIWithoutTmuxSaysSoAndLogs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("tmux"); err == nil {
		t.Fatal("tmux still on PATH")
	}
	root := t.TempDir()
	where, err := startBackgroundCI(root, []string{"/bin/sh", "-c", "echo background-ran"})
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, ".ci", "runner.log")
	if !strings.Contains(where, "no tmux") || !strings.Contains(where, logPath) {
		t.Errorf("where = %q, want it to say no tmux and name %s", where, logPath)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		b, _ := os.ReadFile(logPath)
		if strings.Contains(string(b), "background-ran") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("runner.log never got the run's output: %q", b)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// A root whose .ci can't be made: an error, not a silent no-op.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if where, err := startBackgroundCI(file, []string{"/bin/sh", "-c", "true"}); err == nil {
		t.Errorf("root is a file: got %q and no error", where)
	}
	// A command that can't start: an error too.
	if where, err := startBackgroundCI(t.TempDir(), []string{filepath.Join(root, "no-such-binary")}); err == nil {
		t.Errorf("missing binary: got %q and no error", where)
	}
}
