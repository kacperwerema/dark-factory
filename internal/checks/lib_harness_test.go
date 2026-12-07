package checks

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/standin"
)

// The library's behaviour, from fixture scripts run under bash. Machine runs
// get stdin from a pipe; owner runs need a terminal, which script(1) gives.

type libRun struct {
	out  string
	code int
	root string
}

// needBash is the bash 4 or newer the scripts run with (FindBash, as
// check-script finds it), or skips: a stock Mac has only bash 3.2, which
// lib.sh refuses, and the owner-run tests then hung until the 10-minute
// test timeout.
func needBash(t *testing.T) string {
	t.Helper()
	bash, err := FindBash()
	if err != nil {
		t.Skip("no bash 4 or newer (brew install bash on macOS)")
	}
	return bash
}

// fakeIssueCLI writes an issue-cli stand-in that records its arguments and
// the environment the lib restored for it.
func fakeIssueCLI(t *testing.T, dir string) (bin, calls string) {
	t.Helper()
	calls = filepath.Join(dir, "calls.txt")
	bin = filepath.Join(dir, "issue-cli")
	// calls.txt sits beside the stand-in ($0), so every test shares one body.
	standin.Write(t, bin, `echo "$* | TMUX_TMPDIR=${TMUX_TMPDIR:-unset} XDG_STATE_HOME=${XDG_STATE_HOME:-unset} ISSUE_CLI_LOG=${ISSUE_CLI_LOG:-unset}" >> "${0%/*}/calls.txt"
if [ "$1" = init ]; then mkdir -p issues docs && echo "statuses: []" > workflow.yaml; fi
`)
	return bin, calls
}

func libEnv(t *testing.T, root, bin string, extra ...string) []string {
	t.Helper()
	lib := filepath.Join(t.TempDir(), "lib.sh")
	if err := os.WriteFile(lib, Lib, 0o644); err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TMUX=") && !strings.HasPrefix(kv, "TMUX_TMPDIR=") && !strings.HasPrefix(kv, "CHECKS_") {
			env = append(env, kv)
		}
	}
	env = append(env,
		"CHECKS_LIB="+lib, "CHECKS_SLUG=demo/thing", "CHECKS_PROJECT=demo",
		"CHECKS_ROOT="+root, "CHECKS_ISSUE_CLI="+bin, "NO_COLOR=1",
		"XDG_STATE_HOME=/real/state", "TMPDIR="+t.TempDir(),
		// stand_in's cache outlives the test's TMPDIR: one per machine, as
		// internal/standin's, so a stand-in is checked once, not per test.
		"CHECKS_STAND_IN_CACHE="+standin.Dir())
	return append(env, extra...)
}

func runMachine(t *testing.T, body string, extra ...string) libRun {
	t.Helper()
	return runMachineIn(t, t.TempDir(), body, extra...)
}

// runMachineIn is runMachine in the project root root, which may already
// hold run records.
func runMachineIn(t *testing.T, root, body string, extra ...string) libRun {
	t.Helper()
	bash := needBash(t)
	bin, _ := fakeIssueCLI(t, t.TempDir())
	path := writeScript(t, root, "demo", "#!/usr/bin/env bash\n# issue: demo/thing\nsource \"$CHECKS_LIB\"\n"+body)
	cmd := exec.Command(bash, path)
	cmd.Dir = root
	cmd.Env = libEnv(t, root, bin, extra...)
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return libRun{out: string(out), code: code, root: root}
}

// runOwner runs body on a pseudo-terminal with input typed line by line.
func runOwner(t *testing.T, body, input string) (libRun, string) {
	t.Helper()
	bash := needBash(t)
	root := t.TempDir()
	bin, calls := fakeIssueCLI(t, t.TempDir())
	path := writeScript(t, root, "demo", "#!/usr/bin/env bash\n# issue: demo/thing\nsource \"$CHECKS_LIB\"\n"+body)
	cmd := ptyCommand(t, bash, path)
	cmd.Dir = root
	cmd.Env = libEnv(t, root, bin)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(calls)
	return libRun{out: string(out), code: code, root: root}, string(data)
}

// ptyCommand runs argv on a pseudo-terminal. util-linux script(1) does it on
// Linux; BSD script has no -c and sends EOF ahead of piped input, so macOS
// uses Python's pty module instead.
func ptyCommand(t *testing.T, argv ...string) *exec.Cmd {
	t.Helper()
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("script"); err != nil {
			t.Skip("no script(1) for a pseudo-terminal")
		}
		return exec.Command("script", "-qec", strings.Join(argv, " "), "/dev/null")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3 for a pseudo-terminal")
	}
	return exec.Command("python3", append([]string{"-c", ptySpawn}, argv...)...)
}

// ptySpawn is pty.spawn that also ends when the child does: macOS's system
// Python (3.9, /usr/bin/python3) never sees EOF on the pty after the child
// exits, so a plain pty.spawn waited for the 10-minute test timeout on a
// PATH without a newer python3.
const ptySpawn = `import os, pty, select, sys
pid, fd = pty.fork()
if pid == 0:
    os.execvp(sys.argv[1], sys.argv[1:])
stdin, status, out = sys.stdin.fileno(), None, sys.stdout.buffer
while True:
    fds = [fd] + ([stdin] if stdin is not None else [])
    r, _, _ = select.select(fds, [], [], 0.1)
    if fd in r:
        try:
            data = os.read(fd, 4096)
        except OSError:
            data = b""
        if data:
            out.write(data); out.flush()
        elif status is not None:
            break
    if stdin is not None and stdin in r:
        data = os.read(stdin, 4096)
        if data:
            os.write(fd, data)
        else:
            stdin = None
    if status is None:
        done, st = os.waitpid(pid, os.WNOHANG)
        if done:
            status = st
    if status is not None and fd not in r:
        break
sys.exit(os.waitstatus_to_exitcode(status))
`

func record(t *testing.T, root, mode string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(root, RecordDir, "demo", "*-"+mode+".txt"))
	if len(files) != 1 {
		t.Fatalf("want one %s record, got %v", mode, files)
	}
	data, _ := os.ReadFile(files[0])
	return string(data)
}

func contains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("output lacks %q:\n%s", w, got)
		}
	}
}

// newestRecord is the newest machine run record a run left, or "".
func newestRecord(t *testing.T, root string) string {
	t.Helper()
	runs, _ := filepath.Glob(filepath.Join(root, RecordDir, "demo", "*-machine.txt"))
	if len(runs) == 0 {
		return ""
	}
	data, err := os.ReadFile(runs[len(runs)-1])
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// runMachineWithin is runMachine that kills the script's process group after
// d and says so: a hang fails the test instead of reaching the test timeout.
func runMachineWithin(t *testing.T, d time.Duration, body string) (libRun, bool) {
	t.Helper()
	bash := needBash(t)
	root := t.TempDir()
	bin, _ := fakeIssueCLI(t, t.TempDir())
	path := writeScript(t, root, "demo", "#!/usr/bin/env bash\n# issue: demo/thing\nsource \"$CHECKS_LIB\"\n"+body)
	cmd := exec.Command(bash, path)
	cmd.Dir = root
	cmd.Env = libEnv(t, root, bin)
	cmd.Stdin = strings.NewReader("")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var buf strings.Builder
	cmd.Stdout, cmd.Stderr = &buf, &buf
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	hung := false
	timer := time.AfterFunc(d, func() {
		hung = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	})
	err := cmd.Wait()
	timer.Stop()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	}
	return libRun{out: buf.String(), code: code, root: root}, hung
}
