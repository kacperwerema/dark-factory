package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/testbin"
)

// runCheckLib runs body after sourcing the check library, with a real
// issue-cli build as $ISSUE_CLI and a shell that is no worker's.
func runCheckLib(t *testing.T, body string) (string, int) {
	t.Helper()
	bash, err := checks.FindBash()
	if err != nil {
		t.Skip("no bash 4 or newer")
	}
	if testing.Short() {
		t.Skip("-short: builds issue-cli")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	cli := testbin.Path(t, "./cmd/issue-cli")
	lib := filepath.Join(dir, "lib.sh")
	if err := os.WriteFile(lib, checks.Lib, 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "probe.sh")
	if err := os.WriteFile(script, []byte("source \"$CHECKS_LIB\"\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "TMUX" || k == "AGENT_NAME" || strings.HasPrefix(k, "ISSUE_VIEWER_") || strings.HasPrefix(k, "CHECKS_") {
			continue
		}
		env = append(env, kv)
	}
	cmd := exec.Command(bash, script)
	cmd.Dir = root
	cmd.Env = append(env, "CHECKS_LIB="+lib, "CHECKS_ROOT="+root, "CHECKS_YES=1", "NO_COLOR=1",
		"ISSUE_CLI="+cli, "TMPDIR="+t.TempDir(), "ISSUE_CLI_TELEMETRY=off")
	out, _ := cmd.CombinedOutput()
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	return string(out), code
}

// sandbox_issue reads the slug and file create prints, a --system one's
// too, and a --no-tick value link then leaves its proven box open for
// prove --list, with no .data.json written by the script.
func TestCheckLibSandboxIssueAndAProvenOpenBox(t *testing.T) {
	t.Parallel()
	out, code := runCheckLib(t, `
sandbox_project demo
sandbox_issue "Sample proof" --type feature
echo "SLUG=$SANDBOX_ISSUE"
echo "FILE=$SANDBOX_ISSUE_FILE"
first=$SANDBOX_ISSUE
sandbox_issue "Card glow" --system Web
echo "SLUG2=$SANDBOX_ISSUE"
echo "FILE2=$SANDBOX_ISSUE_FILE"
sic append "$first" --section "Acceptance Criteria" --body "- [ ] The count shows on the card" > /dev/null
sic prove "$first" AC1 --value "690 vs 380" --no-tick > /dev/null
echo "== list"
sic prove "$first" --list
grep -c -- "- \[ \] The count shows on the card" "$SANDBOX_PROJECT_DIR/issues/sample-proof.md"
echo "== prove"
sic prove "$first"
grep -c -- "- \[x\] The count shows on the card" "$SANDBOX_PROJECT_DIR/issues/sample-proof.md"
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, want := range []string{
		"SLUG=sample-proof\n", "/demo/issues/sample-proof.md\n",
		"SLUG2=web/card-glow\n", "/demo/issues/Web/card-glow.md\n",
		"AC1 [ ] proven", "Proven, not ticked (--list only reads): AC1",
		"✓ Ticked AC1 (proven)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	list := out[strings.Index(out, "== list"):strings.Index(out, "== prove")]
	if strings.Contains(list, "✓ Ticked") || !strings.Contains(list, "\n1\n") {
		t.Fatalf("the box didn't stay open until prove:\n%s", list)
	}
}

// Before sandbox_project, without a title, or when create refuses, it stops
// the script with exit 2 and says why.
func TestCheckLibSandboxIssueRefusals(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ body, want string }{
		{"sandbox_issue \"x\"\necho NOT-REACHED\n", "sandbox_issue: call sandbox_project <slug> first"},
		{"sandbox_project demo\nsandbox_issue\necho NOT-REACHED\n", "sandbox_issue: give the issue a title"},
		{"sandbox_project demo\nsandbox_issue \"x\" --status done\necho NOT-REACHED\n", "sandbox_issue: issue-cli create failed:"},
	} {
		out, code := runCheckLib(t, c.body)
		if code != 2 || strings.Contains(out, "NOT-REACHED") || !strings.Contains(out, c.want) {
			t.Fatalf("exit %d, want 2 and %q:\n%s", code, c.want, out)
		}
	}
}
