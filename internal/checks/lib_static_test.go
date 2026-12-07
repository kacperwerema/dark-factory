package checks

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/standin"
)

func TestLibNeedsBash4(t *testing.T) {
	if !strings.Contains(string(Lib), `"${BASH_VERSINFO[0]}" -lt 4`) {
		t.Fatal("the bash 4 guard is gone")
	}
}

// bash -n catches what shellcheck would, on a machine without it: a quote
// in a ${var:-word} default once broke every helper after it.
func TestLibParses(t *testing.T) {
	bash := needBash(t)
	path := filepath.Join(t.TempDir(), "lib.sh")
	os.WriteFile(path, Lib, 0o644)
	if out, err := exec.Command(bash, "-n", path).CombinedOutput(); err != nil {
		t.Fatalf("bash -n:\n%s", out)
	}
}

// noShellcheck is what a run without shellcheck says. go test hides a skip
// unless -v is on, so make test prints the same news itself.
const noShellcheck = "no shellcheck on PATH: lib.sh goes unchecked (make linux-check runs it)"

func TestLibPassesShellcheck(t *testing.T) {
	if _, err := exec.LookPath("shellcheck"); err != nil {
		t.Skip(noShellcheck)
	}
	// Public CI's runner has a shellcheck this Mac may not: the log names the
	// version each run checked with.
	if v, err := exec.Command("shellcheck", "--version").Output(); err == nil {
		t.Logf("shellcheck:\n%s", v)
	}
	path := filepath.Join(t.TempDir(), "lib.sh")
	os.WriteFile(path, Lib, 0o644)
	if out, err := exec.Command("shellcheck", "-s", "bash", "-S", "warning", path).CombinedOutput(); err != nil {
		t.Fatalf("shellcheck:\n%s", out)
	}
}

// misplacedShebang is a comment shellcheck reads as a shebang: after a
// leading block of comments its parser looks for one again, and "#", spaces,
// "!" is the form it calls "spaces between # and !" (SC1115, SC1128), with
// SC2096 and SC2239 on the text after it reported at line 1. Public CI failed
// on a help line that began "! is_worker".
var misplacedShebang = regexp.MustCompile(`^[ \t]*#[ \t]*!`)

// Runs without shellcheck, so a Mac that skips TestLibPassesShellcheck still
// catches it.
func TestLibHasNoShebangLikeComment(t *testing.T) {
	for i, line := range strings.Split(string(Lib), "\n") {
		if i > 0 && misplacedShebang.MatchString(line) {
			t.Errorf("lib.sh line %d reads as a shebang to shellcheck (SC1128): %q; start the comment with a word, not !", i+1, line)
		}
	}
}

// The identity comes from the build under check, as in is_worker: the binary
// that ticks defaults to a bare issue-cli, which a clean Linux box doesn't have.
func TestPinIdentityAsksTheBuildUnderCheck(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "issue-cli")
	standin.Write(t, fake, "printf '{\\n  \"role\": \"worker\",\\n  \"signal\": \"branch build\"\\n}\\n'\n")
	r := runMachine(t, "_ck_pin_identity\necho \"WORKER=$ISSUE_VIEWER_WORKER\"\n",
		"ISSUE_CLI="+fake, "CHECKS_ISSUE_CLI=/nonexistent/issue-cli")
	contains(t, r.out, "WORKER=branch build")
}
