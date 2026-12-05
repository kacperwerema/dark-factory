package viewer

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/fseventsd"
	"github.com/kacperwerema/dark-factory/internal/leaks"
	"github.com/kacperwerema/dark-factory/internal/tmuxguard"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// TestMain points XDG_DATA_HOME at an empty directory so no test reads this
// machine's queued report-bug files (Status page and sidebar counts), and
// XDG_STATE_HOME too so a test viewer never overwrites the real viewer.json.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "issue-viewer-test-xdg-")
	if err == nil {
		os.Setenv("XDG_DATA_HOME", dir)
		os.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	}
	// No test reads a real tmux pane for limits or agents (routing).
	scanPaneLimits = func(*tracker.Project, string, time.Time) []agentrun.PaneLimit { return nil }
	scanPaneStalls = func(*tracker.Project, string, time.Time) []agentrun.PaneStall { return nil }
	sessionAgent = func(*tracker.Project, string) string { return "" }
	// Nor its processes' RSS or the shared server's lead sessions.
	recordLongLived = func(time.Time) error { return nil }
	readLongLived = func([]*tracker.Project, time.Time) leaks.LongReport { return leaks.LongReport{} }
	// Every tmux the tests start reaches a private server, and no test reads
	// the owner's Codex or Claude Code folders (internal/tmuxguard).
	cleanupTmux := tmuxguard.Isolate()
	code := m.Run()
	// Nor does any test record this machine's fseventsd into the package's
	// one state dir: a real reading over 2 GB put a fourth row in every
	// later test's Needs you count (fseventsd.Live, 2026-11-26).
	if rs := fseventsd.Load(fseventsd.Path()); err == nil && len(rs) > 0 {
		fmt.Fprintf(os.Stderr, "TestMain: a test recorded this machine's fseventsd into the shared state dir: %+v\n", rs)
		code = 1
	}
	cleanupTmux()
	if err == nil {
		os.RemoveAll(dir)
	}
	os.Exit(code)
}
