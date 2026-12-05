package checks

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLibMachineRunVerdictsAndBoxes(t *testing.T) {
	r := runMachine(t, `
checks_intro "Demo."
step S1 "passes" --box TP2 --what "says hi"
run echo hi
expect '[[ $out == hi && $code == 0 ]]' "said hi"
step S2 "fails" --box TP3,TP4
run sh -c 'echo oops; exit 3'
expect '[ $code = 0 ]' "exit 0"
step S3 "needs eyes" --box TP5
ask "Looks right?"
step S1 "second part" --box TP6
expect true "fine"
summary --all TP1
`)
	if r.code != 1 {
		t.Fatalf("exit %d, want 1 (a machine check failed)\n%s", r.code, r.out)
	}
	contains(t, r.out,
		"Machine run: machine checks only",
		"━━ S1 · passes ━━  (box TP2)",
		"$ sh -c 'echo oops; exit 3'", "    oops", "(exit 3)", "✗ exit 0",
		"? Looks right? (needs your eyes)",
		"━━ S1 · second part ━━  (box TP2, TP6)",
		"✓ S1 pass", "✗ S2 fail: exit 0", "? S3 needs your eyes",
		"Boxes passed: TP2 TP6\n",
		"Machine run: 1 failed, 1 need the owner's eyes, 0 skipped. Left to the owner: TP5.")
	rec := record(t, r.root, "machine")
	contains(t, rec, "issue: demo/thing", "mode: machine", "step S1 pass boxes=TP2,TP6", "step S2 fail boxes=TP3,TP4 note=exit 0", "step S3 eyes boxes=TP5", "boxes passed: TP2 TP6")
}

// An exit inside a condition is the condition's verdict: it used to end the
// whole script, so later steps never ran, and an exit 0 read as a pass.
func TestLibExitInAConditionIsItsVerdict(t *testing.T) {
	r := runMachine(t, `
step S1 "loop passes"
expect 'for f in a b; do [ -n "$f" ] || exit 1; done; exit 0' "all set"
step S2 "loop fails"
eventually 'exit 1' "never set" 1
step S3 "reached"
expect false "should fail"
summary
`)
	if r.code != 1 {
		t.Fatalf("exit %d, want 1 (S2 and S3 fail)\n%s", r.code, r.out)
	}
	contains(t, r.out, "✓ all set", "✓ S1 pass", "✗ S2 fail: never set", "✗ S3 fail: should fail",
		"Machine run: 2 failed")
}

func TestLibRepeatedStepFailsWhenEitherPartFails(t *testing.T) {
	r := runMachine(t, `
step TP7 "first"
expect false "first part"
step TP7 "again"
expect true "second part"
summary --all HT1
`)
	contains(t, r.out, "✗ TP7 fail: first part", "Boxes passed: none")
}

func TestLibAllBoxNeedsEveryStep(t *testing.T) {
	r := runMachine(t, `
step MV1 "a" --box HT2
expect true ok
step MV2 "b" --box HT3
expect true ok
summary --all HT1
`)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.out)
	}
	contains(t, r.out, "Boxes passed: HT2 HT3 HT1")
}

func TestLibTouchesRealIsSkippedInAMachineRun(t *testing.T) {
	r := runMachine(t, `
if step MV9 "real" --touches-real "a window in your session"; then
	echo REAL-RAN
fi
run echo after-skip
expect false "never evaluated"
step MV10 "next"
expect true ok
summary
`)
	if strings.Contains(r.out, "REAL-RAN") || strings.Contains(r.out, "after-skip") || strings.Contains(r.out, "never evaluated") {
		t.Fatalf("a skipped step ran:\n%s", r.out)
	}
	contains(t, r.out, "Touches your real environment: a window in your session", "- MV9 skipped: touches your real environment", "✓ MV10 pass")
	if r.code != 0 {
		t.Fatalf("a skip is not a failure: exit %d", r.code)
	}
}

func TestLibYesForcesAMachineRun(t *testing.T) {
	// CHECKS_YES=1 wins even on a terminal; here stdin is a pipe anyway, so
	// check the mode line is there and no question blocks.
	r := runMachine(t, "step A x\nask 'q?'\nsummary\n", "CHECKS_YES=1")
	contains(t, r.out, "? q? (needs your eyes)")
}

func TestLibCleanupRunsLastFirstOnExit(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "order")
	r := runMachine(t, `
on_exit sh -c "echo one >> `+marker+`"
on_exit sh -c "echo two >> `+marker+`"
echo body
`)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.out)
	}
	data, _ := os.ReadFile(marker)
	if string(data) != "two\none\n" {
		t.Fatalf("cleanup order = %q, want two then one", data)
	}
}

func TestLibCleanupRunsOnInterrupt(t *testing.T) {
	bash := needBash(t)
	root := t.TempDir()
	marker := filepath.Join(t.TempDir(), "cleaned")
	bin, _ := fakeIssueCLI(t, t.TempDir())
	path := writeScript(t, root, "demo", "#!/usr/bin/env bash\nsource \"$CHECKS_LIB\"\non_exit touch "+marker+"\necho started\nsleep 30 & wait\n")
	cmd := exec.Command(bash, path)
	cmd.Env = libEnv(t, root, bin)
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	stdout.Read(buf) // "started": the traps are set
	cmd.Process.Signal(syscall.SIGINT)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 130 {
			t.Fatalf("exit = %v, want 130", err)
		}
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		t.Fatal("the script didn't stop on SIGINT")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("on_exit didn't run on SIGINT")
	}
}

func TestLibDefaultBoxAndSeveralAllBoxes(t *testing.T) {
	r := runMachine(t, `
checks_default_box TP2
step S1 a
expect true ok
step S2 b --box TP9
expect true ok
summary --all TP3,TP4 --all TP5
`)
	contains(t, r.out, "(box TP2)", "(box TP9)", "Boxes passed: TP2 TP9 TP3 TP4 TP5\n")
}

func TestLibStepActiveAndStepEnd(t *testing.T) {
	r := runMachine(t, `
step_active && echo BEFORE-ANY-STEP
step S1 a
step_active && echo IN-S1
skip "not here"
step_active && echo AFTER-SKIP
step S2 b
expect true ok
step_end
echo AFTER-END
step_active && echo STILL-ACTIVE
summary
`)
	contains(t, r.out, "IN-S1", "- S1 skipped: not here")
	for _, bad := range []string{"BEFORE-ANY-STEP", "AFTER-SKIP", "STILL-ACTIVE"} {
		if strings.Contains(r.out, bad) {
			t.Errorf("step_active wrong: %s\n%s", bad, r.out)
		}
	}
	if i, j := strings.Index(r.out, "S2 passed"), strings.Index(r.out, "AFTER-END"); i < 0 || j < i {
		t.Errorf("step_end didn't close S2 before the next line:\n%s", r.out)
	}
}
