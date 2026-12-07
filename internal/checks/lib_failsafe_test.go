package checks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// F5: a summary with no steps checked nothing; it fails, and so does its record.
func TestLibSummaryWithNoStepsFails(t *testing.T) {
	r := runMachine(t, "summary\n")
	if r.code == 0 {
		t.Fatalf("zero steps exited 0\n%s", r.out)
	}
	contains(t, r.out, "no steps ran")
	contains(t, newestRecord(t, r.root), "result: fail")
	if ok, ran := MachineRunPassed(r.root, "demo"); ok || !ran {
		t.Fatalf("gate: ok=%v ran=%v", ok, ran)
	}
}

// F6: a script that opened steps and ended before summary fails, with a record.
func TestLibEndingBeforeSummaryFails(t *testing.T) {
	for name, body := range map[string]string{
		"no summary":          "step A t\nexpect false x\necho done\n",
		"exit 0 before it":    "step A t\nexpect true ok\nexit 0\nstep B t\nexpect false x\nsummary\n",
		"passing, no summary": "step A t\nexpect true ok\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := runMachine(t, body)
			if r.code == 0 {
				t.Fatalf("exited 0\n%s", r.out)
			}
			contains(t, r.out, "ended before summary")
			rec := newestRecord(t, r.root)
			contains(t, rec, "result: fail")
			contains(t, rec, "step A ")
			if ok, ran := MachineRunPassed(r.root, "demo"); ok || !ran {
				t.Fatalf("gate: ok=%v ran=%v\n%s", ok, ran, rec)
			}
		})
	}
}

// A run that passed writes result: pass; an exit 0 after a failing summary
// can't turn the run green.
func TestLibSummaryVerdictOutlivesALaterExit(t *testing.T) {
	r := runMachine(t, "step A t\nexpect true ok\nsummary\n")
	if r.code != 0 {
		t.Fatalf("passing run exited %d\n%s", r.code, r.out)
	}
	contains(t, newestRecord(t, r.root), "result: pass")
	r = runMachine(t, "step A t\nexpect false x\nsummary\nexit 0\n")
	if r.code == 0 {
		t.Fatalf("exit 0 after a failing summary exited 0\n%s", r.out)
	}
}

// F16: a script's own EXIT trap runs, but neither hides a failure nor drops
// the lib's cleanups.
func TestLibScriptsOwnExitTrapKeepsTheVerdictAndCleanups(t *testing.T) {
	dir := t.TempDir()
	cleaned, own := filepath.Join(dir, "cleaned"), filepath.Join(dir, "own")
	r := runMachine(t, `on_exit touch `+cleaned+`
trap "touch `+own+`; exit 0" EXIT
step A t
expect false f
summary
`)
	if r.code == 0 {
		t.Fatalf("the script's trap turned a failing run into exit 0\n%s", r.out)
	}
	for _, f := range []string{cleaned, own} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("%s didn't run on exit\n%s", filepath.Base(f), r.out)
		}
	}
	// Other signals and trap -p still reach the builtin; trap - EXIT drops the script's handler only.
	r = runMachine(t, `on_exit touch `+cleaned+`2
trap "touch `+own+`2" EXIT
trap - EXIT
trap 'echo usr1' USR1
trap -p USR1
step A t
expect true ok
summary
`)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.out)
	}
	contains(t, r.out, "echo usr1")
	if _, err := os.Stat(cleaned + "2"); err != nil {
		t.Fatal("trap - EXIT dropped the lib's cleanups")
	}
	if _, err := os.Stat(own + "2"); err == nil {
		t.Fatal("trap - EXIT kept the script's handler")
	}
}

// F1: an empty or missing condition checks nothing: it fails the step.
func TestLibExpectNeedsACondition(t *testing.T) {
	for name, body := range map[string]string{
		"empty":            "step A t\nexpect \"\" x\nsummary\n",
		"blank":            "step A t\nexpect '  ' x\nsummary\n",
		"missing":          "step A t\nexpect\nsummary\n",
		"eventually empty": "step A t\neventually \"\" x 1\nsummary\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := runMachine(t, body)
			if r.code == 0 {
				t.Fatalf("exited 0\n%s", r.out)
			}
			contains(t, r.out, "✗ A fail: expect needs a condition")
			contains(t, newestRecord(t, r.root), "result: fail")
		})
	}
}

// F2, F3: a failed check with no step open (before the first step, after
// step_end) stays failed; the next step doesn't reset it.
func TestLibFailureOutsideAStepSticks(t *testing.T) {
	for name, body := range map[string]string{
		"before a step":  "expect false before\nstep A t\nexpect true ok\nsummary\n",
		"after step_end": "step A t\nexpect true ok\nstep_end\nexpect false x\nstep B t\nexpect true ok\nsummary\n",
		"after a skip":   "step A t\nskip why\nstep_end\nexpect false x\nstep B t\nexpect true ok\nsummary\n",
		"no summary":     "expect false x\ntrue\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := runMachine(t, body)
			if r.code == 0 {
				t.Fatalf("exited 0\n%s", r.out)
			}
			if !strings.Contains(body, "summary") {
				return
			}
			contains(t, r.out, "failed outside a step", "Machine run: 1 failed")
			contains(t, newestRecord(t, r.root), "result: fail", "note: failed outside a step")
		})
	}
}

// F4: steps and checks in a subshell (a pipeline's loop, ( ), $( )) would be
// lost to the parent: they stop the subshell, and the run fails with exit 2
// naming the subshell.
func TestLibStepsInASubshellFailTheRun(t *testing.T) {
	for name, body := range map[string]string{
		"pipeline loop":  "printf 'a\\nb\\n' | while read -r x; do step \"$x\" t; expect false n; done\nsummary\n",
		"parens":         "( step A t; expect false x )\nstep B t\nexpect true ok\nsummary\n",
		"expect in ( )":  "step A t\n( expect false x )\nexpect true ok\nsummary\n",
		"command subst":  "step A t\nv=$(expect false x)\nexpect true ok\nsummary\n",
		"no summary yet": "( step A t )\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := runMachine(t, body)
			if r.code != 2 {
				t.Fatalf("exit %d, want 2\n%s", r.code, r.out)
			}
			contains(t, r.out, "in a subshell")
			if rec := newestRecord(t, r.root); rec != "" {
				contains(t, rec, "result: fail")
			}
			if ok, _ := MachineRunPassed(r.root, "demo"); ok {
				t.Fatalf("gate passed\n%s", r.out)
			}
		})
	}
	// The library's own subshells (run's capture, a condition) aren't steps.
	r := runMachine(t, "step A t\nrun echo hi\nexpect '[ \"$out\" = hi ]' said\neventually true fine 1\nsummary\n")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.out)
	}
}

// F12: a condition's pipeline fails when any of its commands does.
func TestLibConditionRunsWithPipefail(t *testing.T) {
	r := runMachine(t, "step A t\nexpect 'false | cat' piped\nstep B t\neventually 'false | cat' piped 0.2\nstep C t\n(exit 3)\nexpect '[ $? = 3 ]' rc\nsummary\n")
	if r.code == 0 {
		t.Fatalf("exited 0\n%s", r.out)
	}
	contains(t, r.out, "✗ A fail: piped", "✗ B fail: piped", "✓ C pass")
}

// A step proves something or fails (F7): run alone, or nothing at all, is
// no check. skip, expect, eventually and ask each count.
func TestLibAStepWithNoCheckFails(t *testing.T) {
	r := runMachine(t, `
step S1 "runs only"
run true
step S2 "skipped"
skip "not here"
step S3 "asks"
ask "Looks right?"
step S4 "expects"
expect true ok
summary
`)
	contains(t, r.out, "S1 failed: step proves nothing", "S2 skipped", "S3 machine checks passed", "S4 passed")
	if r.code == 0 {
		t.Fatalf("a step with no check passed the run:\n%s", r.out)
	}
}

// show of a file that isn't there fails the step (F8).
func TestLibShowOfAMissingFileFails(t *testing.T) {
	r := runMachine(t, `
step S1 "shows"
show "$CHECKS_ROOT/no-such.png"
expect true "something else"
summary
`)
	contains(t, r.out, "S1 failed: show: no file")
	if r.code == 0 {
		t.Fatalf("show of a missing file passed:\n%s", r.out)
	}
}

// run with no command runs nothing and fails the step (F9); a new step
// clears $out and $code, so a read of the last step's run fails (F10).
func TestLibRunNeedsACommandAndStepClearsItsOutput(t *testing.T) {
	r := runMachine(t, `
step S1 "empty run"
cmd=
run $cmd
expect '[ "$code" = 0 ]' "the command passed"
step S2 "sets"
run echo hello
expect '[ "$code" = 0 ]' "echo passed"
step S3 "stale"
expect '[ "$code" = 0 ]' "stale code"
expect 'grep -q hello <<< "$out"' "stale out"
summary
`)
	contains(t, r.out, "S1 failed: run needs a command", "S2 passed", "S3 failed: stale code", "✗ stale out")
	if r.code == 0 {
		t.Fatalf("an empty or stale run passed:\n%s", r.out)
	}
}

// The step --box hang: an option missing its value exits 2 instead of
// looping on a failed shift 2.
func TestLibStepOptionMissingItsValueExits2(t *testing.T) {
	for _, opt := range []string{"--box", "--what", "--touches-real"} {
		t.Run(opt, func(t *testing.T) {
			r, hung := runMachineWithin(t, 10*time.Second, "step A t "+opt+"\nexpect true x\nsummary\n")
			if hung {
				t.Fatalf("step looped on %s with no value\n%s", opt, r.out)
			}
			if r.code != 2 {
				t.Fatalf("exit %d, want 2\n%s", r.code, r.out)
			}
			contains(t, r.out, "step A: "+opt+" needs a value")
		})
	}
	r, hung := runMachineWithin(t, 10*time.Second, "sandbox_project sbx --name\n")
	if hung {
		t.Fatalf("sandbox_project looped on --name with no value\n%s", r.out)
	}
	if r.code != 2 {
		t.Fatalf("sandbox_project --name: exit %d, want 2\n%s", r.code, r.out)
	}
	contains(t, r.out, "sandbox_project: --name needs a value")
}

// F13: an unquoted $out or $code in a [ ] test word-splits ([ -n $out ] with
// an empty $out is [ -n ], true); expect fails such a condition and names
// the fix. [[ ]], quoted uses and $code before a comparison stay allowed,
// and so does $out quoted inside a quoted $( ): [ "$(grep -c x <<< "$out")" = 1 ]
// (another project's sweep, cli/check-script-lint-rejects).
func TestLibExpectRefusesUnquotedOutInATest(t *testing.T) {
	for name, cond := range map[string]string{
		"F13":                  `[ -n $out ]`,
		"braced":               `[ -z ${out} ] || true`,
		"code -n":              `[ -n $code ]`,
		"lone code":            `[ $code ]`,
		"after and":            `[[ $out == x ]] || [ "$out" = y ] || [ $out = z ]`,
		"after a nested quote": `[ "$(echo "$out")" = x ] || [ $out = z ]`,
	} {
		t.Run(name, func(t *testing.T) {
			r := runMachine(t, "step A t\nrun printf ''\nexpect '"+cond+"' x\nsummary\n")
			if r.code != 1 {
				t.Fatalf("exit %d, want 1\n%s", r.code, r.out)
			}
			contains(t, r.out, `✗ A fail: quote $out and $code inside [ ]`)
		})
	}
	t.Run("allowed", func(t *testing.T) {
		r := runMachine(t, `
step A t
run printf 'a b'
expect '[ $code = 0 ] && [ $code -eq 0 ] && [ "$out" = "a b" ] && [ -n "${out}" ] && [[ -n $out ]]' x
expect '[[ $out == "a b" ]] && [ "$(echo $out)" = "a b" ]' y
expect '[ "$(grep -c b <<< "$out")" = 1 ]' here-string
expect '[ "$(printf %s "$out" | wc -w | tr -d " ")" = 2 ] && [ "$(echo "$(echo "$out")")" = "a b" ]' nested
summary
`)
		if r.code != 0 {
			t.Fatalf("exit %d, want 0\n%s", r.code, r.out)
		}
	})
}
