package checks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/standin"
)

func TestLibOwnerRunTicksPassedBoxesWithTheRealEnvironment(t *testing.T) {
	r, calls := runOwner(t, `
checks_intro "Owner."
step S1 "ok" --box TP2
private_tmux 2>/dev/null || true
expect true fine
ask "Fine?"
step S2 "bad" --box TP3
ask "Broken?"
summary --all TP1
`, "\ny\n\nn\n\ny\ny\n")
	contains(t, r.out, "Tick the passed boxes (TP2) on demo/thing?", "Comment the failures on demo/thing")
	contains(t, calls,
		"--project demo check demo/thing TP2 | TMUX_TMPDIR=unset XDG_STATE_HOME=/real/state",
		"--project demo comment demo/thing checks: demo: S2 failed: you answered no: Broken?")
	contains(t, record(t, r.root, "owner"), "mode: owner", "boxes passed: TP2")
}

// A worker's shell carries ISSUE_CLI_LOG: what a script runs must not land in
// that clilog, the tick on the real issue must.
func TestLibKeepsSandboxCallsOutOfTheClilog(t *testing.T) {
	const log = "/worker/agent.clilog"
	t.Setenv("ISSUE_CLI_LOG", log)
	r, calls := runOwner(t, `
sandbox_project sbx
sic list
"$ISSUE_CLI" probe
step S1 "ok" --box TP2
ask "Fine?"
summary
`, "y\n\ny\n")
	contains(t, r.out, "Tick the passed boxes (TP2) on demo/thing?")
	contains(t, calls,
		"list | TMUX_TMPDIR=unset",
		"probe | TMUX_TMPDIR=unset",
		"--project demo check demo/thing TP2 | TMUX_TMPDIR=unset XDG_STATE_HOME=/real/state ISSUE_CLI_LOG="+log)
	for _, line := range strings.Split(strings.TrimSpace(calls), "\n") {
		if strings.Contains(line, log) != strings.Contains(line, "check demo/thing TP2") {
			t.Errorf("clilog on the wrong call: %s", line)
		}
	}
}

func TestLibOwnerQStopsAndCleansUp(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "cleaned")
	r, calls := runOwner(t, `
on_exit touch `+marker+`
step S1 "first"
ask "Go on?"
step S2 "never"
summary
`, "q\n")
	if r.code != 130 {
		t.Fatalf("exit %d, want 130\n%s", r.code, r.out)
	}
	if strings.Contains(r.out, "S2 · never") || calls != "" {
		t.Fatalf("ran past q:\n%s\ncalls: %s", r.out, calls)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("q didn't run the cleanup")
	}
	if files, _ := filepath.Glob(filepath.Join(r.root, RecordDir, "demo", "*-owner.txt")); len(files) != 0 {
		t.Fatal("a stopped run left an owner record")
	}
}

func TestLibOwnerTouchesRealRunsOnlyOnY(t *testing.T) {
	r, _ := runOwner(t, `
if step MV9 "real" --touches-real "a window"; then echo REAL-RAN; fi
if step MV10 "real too" --touches-real "another"; then echo REAL2-RAN; fi
summary
`, "y\n\n\n\nn\n\n")
	contains(t, r.out, "REAL-RAN", "- MV10 skipped: you chose not to run it")
	if strings.Contains(r.out, "REAL2-RAN") {
		t.Fatalf("ran without a y:\n%s", r.out)
	}
}

func TestLibCleanShellSkipsTheProfileAndFindsTheStandIn(t *testing.T) {
	// The owner's profile and rc put a "real" claude first on PATH; the
	// stand-in must still win, and the profile must not run.
	home := t.TempDir()
	realBin := filepath.Join(home, "real-bin")
	os.MkdirAll(realBin, 0o755)
	standin.Write(t, filepath.Join(realBin, "claude"), "echo REAL-CLAUDE\n")
	rc := "export PATH=" + realBin + ":$PATH\necho PROFILE-RAN\n"
	for _, f := range []string{".bash_profile", ".profile", ".bashrc"} {
		os.WriteFile(filepath.Join(home, f), []byte(rc), 0o644)
	}
	r := runMachine(t, `
step S1 "stand-in"
stand_in claude 'echo STAND-IN'
run clean_shell sh -c 'claude; $SHELL -lic claude'
expect '[[ $out != *REAL-CLAUDE* && $out != *PROFILE-RAN* ]]' "no profile, no real claude"
expect_stand_in_ran claude
summary
`, "HOME="+home)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.out)
	}
	contains(t, r.out, "STAND-IN", "✓ the stand-in claude ran, not the real one")
}

// F14: is_worker answers 2 when issue-cli couldn't say, so '! is_worker'
// passed on a broken issue-cli. is_not_worker is true only on a real "no",
// and expect refuses '! is_worker'.
func TestLibIsNotWorkerIsTrueOnlyOnANo(t *testing.T) {
	r := runMachine(t, `
step A "negated is_worker"
expect '! is_worker' "not a worker"
step B "is_not_worker on no answer"
expect 'is_not_worker' "not a worker"
step C "rc 2 reaches the caller"
is_not_worker
expect '[ $? = 2 ]' "couldn't answer"
summary
`, "ISSUE_CLI=/nonexistent")
	if r.code != 1 {
		t.Fatalf("exit %d, want 1 (A and B fail)\n%s", r.code, r.out)
	}
	contains(t, r.out, "✗ A fail: write is_not_worker, not ! is_worker", "✗ B fail: not a worker", "✓ C pass",
		"is_worker: issue-cli couldn't answer")
}
