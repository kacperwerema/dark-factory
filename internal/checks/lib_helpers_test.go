package checks

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLibEventuallyRetries(t *testing.T) {
	flag := filepath.Join(t.TempDir(), "later")
	r := runMachine(t, `
step S1 a
( sleep 0.5; touch `+flag+` ) &
eventually '[ -e `+flag+` ]' "the file appears" 5
eventually false "never" 1
summary
`)
	contains(t, r.out, "✓ the file appears", "✗ never")
}

func TestLibThenIsTheOwnersClosingLine(t *testing.T) {
	r, _ := runOwner(t, `
step S1 a
expect true ok
summary --then "Approve documentation when you're happy."
`, "\n\n")
	contains(t, r.out, "Approve documentation when you're happy.")
}

func TestLibBackgroundPidIsTheCommand(t *testing.T) {
	r := runMachine(t, `
background pid clean_shell sleep 30
sleep 0.3
ps -o comm= -p "$pid"
free_port p
echo "PORT=$p"
`)
	contains(t, r.out, "sleep\n", "PORT=")
}

// wait_for_url …; expect '[ $? = 0 ]' is the common pattern: expect's own
// skip test must not overwrite the caller's $?.
func TestLibExpectSeesTheCallersExitCode(t *testing.T) {
	r := runMachine(t, `
step S1 a
true; expect '[ $? = 0 ]' "the last command passed"
false; expect '[ $? = 1 ]' "the last command failed"
false; eventually '[ $? = 1 ]' "eventually sees it too" 1
summary
`)
	contains(t, r.out, "✓ the last command passed", "✓ the last command failed", "✓ eventually sees it too")
	if r.code != 0 {
		t.Fatalf("exit %d:\n%s", r.code, r.out)
	}
}

// A screenshot in a sandbox_dir is gone after the run: show and keep copy it
// next to the run records first.
func TestLibShowKeepsAFileFromTheSandbox(t *testing.T) {
	r := runMachine(t, `
shot=; sandbox_dir shot
echo png > "$shot/page.png"
step S1 a
show "$shot/page.png"
keep "$shot/page.png" second.png
expect '[ -f "$kept" ]' "kept"
summary
`)
	files, _ := filepath.Glob(filepath.Join(r.root, RecordDir, "demo", "files", "*"))
	if len(files) != 2 {
		t.Fatalf("kept files = %v, want 2:\n%s", files, r.out)
	}
	contains(t, r.out, "Look at "+filepath.Join(r.root, RecordDir, "demo", "files"), "-second.png", "✓ kept")
}

// eventually's seconds may be fractional (0.2) and are rounded up to whole
// 0.2 s tries; one that is not a number fails the step instead of an
// arithmetic error that skipped the check and passed it.
func TestLibEventuallyFractionalAndBadSeconds(t *testing.T) {
	flag := filepath.Join(t.TempDir(), "later")
	r := runMachine(t, `
step S1 "fractional passes"
( sleep 0.3; touch `+flag+` ) &
eventually '[ -e `+flag+` ]' "the file appears" 1.5
step S2 "fractional fails"
eventually false "never set" 0.2
step S3 "not a number"
eventually true "always true" soon
step S4 "reached"
expect true "ran"
summary
`)
	if r.code != 1 {
		t.Fatalf("exit %d, want 1 (S2 and S3 fail)\n%s", r.code, r.out)
	}
	contains(t, r.out, "✓ the file appears", "✓ S1 pass", "✗ S2 fail: never set",
		"✗ S3 fail: eventually: seconds must be a number like 10 or 0.5, not 'soon'", "✓ S4 pass",
		"Machine run: 2 failed")
	if strings.Contains(r.out, "syntax error") {
		t.Errorf("bash arithmetic error leaked:\n%s", r.out)
	}
}

// run returns its command's exit code (F11): run false; expect '[ $? = 0 ]'
// fails, as the docs' pattern reads.
func TestLibRunReturnsTheCommandsCode(t *testing.T) {
	r := runMachine(t, `
step S1 "fails"
run false
expect '[ $? = 0 ]' "the command passed"
step S2 "passes"
run true
expect '[ $? = 0 ]' "true passed"
run sh -c 'exit 3'
expect '[ $? = 3 ]' "exit 3 seen"
summary
`)
	contains(t, r.out, "S1 failed: the command passed", "✓ true passed", "✓ exit 3 seen", "S2 passed")
	if r.code == 0 {
		t.Fatalf("run false; expect '[ $? = 0 ]' passed:\n%s", r.out)
	}
}

// F15, B8: wait_for_url fails on an HTTP error page unless --any-status, and
// takes fractional seconds as eventually does.
func TestLibWaitForURLHTTPErrorsAndFractionalSeconds(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	r := runMachine(t, `
free_port
dir=$(mktemp -d)
echo ok > "$dir/here.txt"
background srv python3 -m http.server "$PORT" --bind 127.0.0.1 --directory "$dir"
wait_for_url "http://127.0.0.1:$PORT/here.txt" 10
step A "a 404 is not up"
wait_for_url "http://127.0.0.1:$PORT/missing-page" 1
expect '[ $? = 0 ]' "up"
step B "--any-status takes a 404"
wait_for_url --any-status "http://127.0.0.1:$PORT/missing-page" 0.5
expect '[ $? = 0 ]' "answers"
step C "fractional seconds"
wait_for_url "http://127.0.0.1:$PORT/here.txt" 0.5
expect '[ $? = 0 ]' "up in half a second"
step D "bad seconds"
wait_for_url "http://127.0.0.1:$PORT/here.txt" soon
expect '[ $? = 2 ]' "refused"
summary
`)
	if r.code != 1 {
		t.Fatalf("exit %d, want 1 (A fails)\n%s", r.code, r.out)
	}
	contains(t, r.out, "✗ A fail: up", "✓ B pass", "✓ C pass", "✓ D pass",
		"wait_for_url: http://127.0.0.1:", "answered HTTP 404",
		"wait_for_url: seconds must be a number like 10 or 0.5, not 'soon'")
	if strings.Contains(r.out, "syntax error") {
		t.Errorf("bash arithmetic error leaked:\n%s", r.out)
	}
}
