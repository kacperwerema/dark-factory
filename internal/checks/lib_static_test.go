package checks

import (
	"os"
	"os/exec"
	"path/filepath"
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
	path := filepath.Join(t.TempDir(), "lib.sh")
	os.WriteFile(path, Lib, 0o644)
	if out, err := exec.Command("shellcheck", "-s", "bash", "-S", "warning", path).CombinedOutput(); err != nil {
		t.Fatalf("shellcheck:\n%s", out)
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
