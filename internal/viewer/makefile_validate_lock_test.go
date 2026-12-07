package viewer

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two make validate runs writing one log mixed both outputs and verdicts
// (memory m-0a4af8). The second run, while the first's pid lives, refuses
// before it touches either log: its own stdout says why, its last line is a
// FAIL and it exits 2. A run with its own logs goes ahead beside it, the lock
// goes when the first run ends, and a lock left by a dead run is taken over.
func TestValidateRefusesWhileAnotherRunWritesItsLog(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"make", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	makefile, err := os.ReadFile(repoPath("Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	stubs := "\nstub-ok:\n\t@echo ok ran\n\nstub-slow:\n\t@while [ ! -e \"$(GATE)\" ]; do sleep 0.1; done; echo slow ran\n"
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, wt := filepath.Join(base, "main"), filepath.Join(base, "wt")
	env := []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "VALIDATE_") && !strings.HasPrefix(kv, "GIT_DIR=") && !strings.HasPrefix(kv, "GIT_WORK_TREE=") {
			env = append(env, kv)
		}
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	git(main, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(main, "Makefile"), stubMakefile(t, makefile, stubs), 0o644); err != nil {
		t.Fatal(err)
	}
	git(main, "add", "Makefile")
	git(main, "commit", "-q", "-m", "makefile")
	git(main, "worktree", "add", "-q", "-b", "one", wt)
	wtLog := git(wt, "rev-parse", "--path-format=absolute", "--git-path", "validate.log")
	fullLog := git(wt, "rev-parse", "--path-format=absolute", "--git-path", "validate-full.log")
	gate := filepath.Join(base, "gate")
	command := func(args ...string) (*exec.Cmd, *lockedBuilder) {
		cmd := exec.Command("make", append([]string{"validate", "VALIDATE_OUTPUT=short", "GATE=" + gate, "CLI_COVER_PROFILE=" + filepath.Join(base, "cover.out")}, args...)...)
		both := &lockedBuilder{}
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = wt, env, both, both
		return cmd, both
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return string(b)
	}
	lastValidate := func(s string) string {
		last := ""
		for _, l := range strings.Split(s, "\n") {
			if strings.HasPrefix(l, "validate: ") {
				last = l
			}
		}
		return last
	}
	gone := func(path string) bool {
		_, err := os.Stat(path)
		return os.IsNotExist(err)
	}

	// The log appears just after the locks: until then, not started yet.
	started := func() bool {
		b, err := os.ReadFile(wtLog)
		return err == nil && strings.Contains(string(b), "validate: full log")
	}
	first, firstOut := command("VALIDATE_STEPS=stub-slow")
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			_ = os.WriteFile(gate, nil, 0o644)
		}
	}
	defer func() { release(); _ = first.Wait() }()
	// Not a timing check: the first run holds both locks long before this
	// generous deadline, and the slow step waits on the gate whatever the load.
	for deadline := time.Now().Add(60 * time.Second); gone(wtLog+".lock/pid") || gone(fullLog+".lock/pid") || !started(); {
		if time.Now().After(deadline) {
			t.Fatalf("the first run never took its locks or started its log:\n%s", firstOut.b.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	logBefore, fullBefore := read(wtLog), read(fullLog)

	second, secondOut := command("VALIDATE_STEPS=stub-ok")
	err = second.Run()
	out := secondOut.b.String()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Errorf("the second run must exit 2, got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "validate: refused: another make validate (pid ") || !strings.Contains(out, "is writing "+wtLog) {
		t.Errorf("the second run must say which run holds the log:\n%s", out)
	}
	if got, want := lastValidate(out), "validate: FAIL (another validate is writing "+wtLog+")"; got != want {
		t.Errorf("the second run's verdict is %q, want %q", got, want)
	}
	if strings.Contains(out, "ok ran") {
		t.Errorf("the refused run ran its steps:\n%s", out)
	}
	if read(wtLog) != logBefore || read(fullLog) != fullBefore {
		t.Errorf("the refused run touched the first run's logs:\n%s", read(wtLog))
	}

	own, ownOut := command("VALIDATE_STEPS=stub-ok", "VALIDATE_LOG="+filepath.Join(base, "own.log"), "VALIDATE_FULL_LOG="+filepath.Join(base, "own-full.log"))
	if err := own.Run(); err != nil || lastValidate(ownOut.b.String()) != "validate: PASS" {
		t.Errorf("a run with its own logs must go ahead beside the first: %v\n%s", err, ownOut.b.String())
	}

	release()
	if err := first.Wait(); err != nil {
		t.Fatalf("first run: %v\n%s", err, firstOut.b.String())
	}
	if log := read(wtLog); lastValidate(log) != "validate: PASS" || strings.Contains(log, "refused") {
		t.Errorf("the first run's log must hold its own verdict alone:\n%s", log)
	}
	if !gone(wtLog+".lock") || !gone(fullLog+".lock") {
		t.Errorf("the first run left its locks behind")
	}

	// A lock whose pid is gone (a killed run) is taken over.
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtLog+".lock", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wtLog+".lock/pid", []byte(fmt.Sprintf("%d 2026-01-01T00:00:00Z\n", dead.Process.Pid)), 0o644); err != nil {
		t.Fatal(err)
	}
	stale, staleOut := command("VALIDATE_STEPS=stub-ok")
	if err := stale.Run(); err != nil || lastValidate(staleOut.b.String()) != "validate: PASS" {
		t.Errorf("a dead run's lock must be taken over: %v\n%s", err, staleOut.b.String())
	}
	if !gone(wtLog + ".lock") {
		t.Errorf("the run that took over the lock left it behind")
	}
}

// A validate refused for a running one had no way to end that run but a
// hand-found pid (retro sweep o-20261206-13fc, cause 6). make validate-stop
// stops the run holding the worktree's log locks, every process under it
// too, removes both locks and ends each log with a FAIL verdict naming the
// stop; the next validate goes ahead. With no run it says so and exits 0,
// and a lock whose run is gone is only removed.
func TestValidateStopCancelsARunAndReleasesItsLog(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"make", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	makefile, err := os.ReadFile(repoPath("Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(repoPath("scripts", "validate-stop.sh"))
	if err != nil {
		t.Fatal(err)
	}
	stubs := "\nstub-ok:\n\t@echo ok ran\n\nstub-hang:\n\t@sh -c 'echo $$$$ > \"$(PIDF)\"; while :; do sleep 0.1; done'\n"
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, wt := filepath.Join(base, "main"), filepath.Join(base, "wt")
	env := []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "VALIDATE_STOP_WAIT=5"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "VALIDATE_") && !strings.HasPrefix(kv, "GIT_DIR=") && !strings.HasPrefix(kv, "GIT_WORK_TREE=") {
			env = append(env, kv)
		}
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(filepath.Join(main, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(main, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(main, "Makefile"), stubMakefile(t, makefile, stubs), 0o644); err != nil {
		t.Fatal(err)
	}
	// not a stand-in: the repo's own scripts/validate-stop.sh, copied for make to run
	if err := os.WriteFile(filepath.Join(main, "scripts", "validate-stop.sh"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	git(main, "add", "Makefile", "scripts")
	git(main, "commit", "-q", "-m", "makefile")
	git(main, "worktree", "add", "-q", "-b", "one", wt)
	wtLog := git(wt, "rev-parse", "--path-format=absolute", "--git-path", "validate.log")
	fullLog := git(wt, "rev-parse", "--path-format=absolute", "--git-path", "validate-full.log")
	pidFile := filepath.Join(base, "hang.pid")
	command := func(args ...string) (*exec.Cmd, *lockedBuilder) {
		cmd := exec.Command("make", append([]string{"VALIDATE_OUTPUT=short", "PIDF=" + pidFile, "CLI_COVER_PROFILE=" + filepath.Join(base, "cover.out")}, args...)...)
		both := &lockedBuilder{}
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = wt, env, both, both
		return cmd, both
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return string(b)
	}
	lastValidate := func(s string) string {
		last := ""
		for _, l := range strings.Split(s, "\n") {
			if strings.HasPrefix(l, "validate: ") {
				last = l
			}
		}
		return last
	}
	gone := func(path string) bool {
		_, err := os.Stat(path)
		return os.IsNotExist(err)
	}

	// Nothing running: it says so, exits 0, and makes no log.
	idle, idleOut := command("validate-stop")
	if err := idle.Run(); err != nil || !strings.Contains(idleOut.b.String(), "validate-stop: no make validate is writing "+wtLog) {
		t.Errorf("with no run, validate-stop must say so and exit 0: %v\n%s", err, idleOut.b.String())
	}
	if !gone(wtLog) {
		t.Errorf("validate-stop with no run wrote %s", wtLog)
	}

	first, firstOut := command("validate", "VALIDATE_STEPS=stub-hang")
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- first.Wait() }()
	ended := false
	defer func() {
		if !ended {
			_ = first.Process.Kill()
			_ = exec.Command("kill", "-9", fmt.Sprint(hangPid(pidFile))).Run()
		}
	}()
	// Not a timing check: the hanging step writes its pid long before this
	// generous deadline, and it never ends by itself.
	for deadline := time.Now().Add(60 * time.Second); gone(wtLog+".lock/pid") || gone(fullLog+".lock/pid") || gone(pidFile); {
		if time.Now().After(deadline) {
			t.Fatalf("the run never took its locks or started its step:\n%s", firstOut.b.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	var hang int
	for deadline := time.Now().Add(10 * time.Second); hang == 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		hang = hangPid(pidFile)
	}
	if hang == 0 {
		t.Fatalf("the hanging step never wrote its pid")
	}

	refused, refusedOut := command("validate", "VALIDATE_STEPS=stub-ok")
	if err := refused.Run(); err == nil || !strings.Contains(refusedOut.b.String(), "stop it (make validate-stop)") {
		t.Errorf("the refusal must name make validate-stop: %v\n%s", err, refusedOut.b.String())
	}

	stop, stopOut := command("validate-stop")
	if err := stop.Run(); err != nil {
		t.Fatalf("validate-stop: %v\n%s", err, stopOut.b.String())
	}
	if out := stopOut.b.String(); !strings.Contains(out, "validate-stop: stopped make validate (pid ") || !strings.Contains(out, "released "+wtLog) || !strings.Contains(out, "released "+fullLog) {
		t.Errorf("validate-stop must say which run it stopped and which logs it released:\n%s", out)
	}
	select {
	case <-done:
		ended = true
	case <-time.After(60 * time.Second):
		t.Fatalf("the stopped run's make never ended:\n%s", firstOut.b.String())
	}
	if !gone(wtLog+".lock") || !gone(fullLog+".lock") {
		t.Errorf("validate-stop left a lock behind")
	}
	// The step's own process, two levels under the recipe's shell, is gone
	// too (reaped by init once its parent died, so allow it a moment).
	for deadline := time.Now().Add(10 * time.Second); exec.Command("kill", "-0", fmt.Sprint(hang)).Run() == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = exec.Command("kill", "-9", fmt.Sprint(hang)).Run()
			t.Fatalf("the hanging step (pid %d) outlived validate-stop", hang)
		}
	}
	want := "validate: FAIL (stopped by make validate-stop)"
	if got := lastValidate(read(wtLog)); got != want {
		t.Errorf("the log's verdict is %q, want %q:\n%s", got, want, read(wtLog))
	}
	if got := lastValidate(read(fullLog)); got != want {
		t.Errorf("the full log's verdict is %q, want %q", got, want)
	}

	next, nextOut := command("validate", "VALIDATE_STEPS=stub-ok")
	if err := next.Run(); err != nil || lastValidate(nextOut.b.String()) != "validate: PASS" {
		t.Errorf("after validate-stop the next run must go ahead: %v\n%s", err, nextOut.b.String())
	}

	// A lock whose run is gone is only removed.
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtLog+".lock", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wtLog+".lock/pid", []byte(fmt.Sprintf("%d 2026-01-01T00:00:00Z\n", dead.Process.Pid)), 0o644); err != nil {
		t.Fatal(err)
	}
	stale, staleOut := command("validate-stop")
	if err := stale.Run(); err != nil || !strings.Contains(staleOut.b.String(), "had already ended") || !gone(wtLog+".lock") {
		t.Errorf("a dead run's lock must just be removed: %v\n%s", err, staleOut.b.String())
	}
}

// hangPid reads the pid a hanging stub step wrote, 0 until it has.
func hangPid(path string) int {
	pid := 0
	if b, err := os.ReadFile(path); err == nil {
		_, _ = fmt.Sscan(string(b), &pid)
	}
	return pid
}
