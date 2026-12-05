package tmuxguard

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/standin"
)

func TestThroughStubIsOnlyMacOSsUsrBinGit(t *testing.T) {
	for _, c := range []struct {
		goos, onPath string
		want         bool
	}{
		{"darwin", "/usr/bin/git", true},
		{"darwin", "/usr/bin/../bin/git", true},
		{"darwin", "/opt/homebrew/bin/git", false},
		{"darwin", "/Applications/Xcode.app/Contents/Developer/usr/bin/git", false},
		{"linux", "/usr/bin/git", false},
	} {
		if got := throughStub(c.goos, c.onPath); got != c.want {
			t.Errorf("throughStub(%q, %q) = %v, want %v", c.goos, c.onPath, got, c.want)
		}
	}
}

// With the stub first on PATH, realGitFirst leaves a git on PATH that is not
// the stub, runs, and finds its helpers where the stub's git does.
func TestRealGitFirstSkipsTheXcrunStub(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the xcrun stub is macOS's")
	}
	if _, err := os.Stat(xcrunStub); err != nil {
		t.Skip("no /usr/bin/git")
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	want, err := exec.Command(xcrunStub, "--exec-path").Output()
	if err != nil {
		t.Skipf("the stub's git does not run (no developer tools?): %v", err)
	}
	dir := t.TempDir()
	realGitFirst(dir)
	got, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(dir, "git-bin", "git") {
		t.Fatalf("git on PATH = %s, want the symlink under %s", got, dir)
	}
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != strings.TrimSpace(string(want)) {
		t.Errorf("exec path = %q, the stub's git says %q", out, want)
	}
}

// A git on PATH ahead of the stub (Homebrew's, a test's stand-in) stays.
func TestRealGitFirstKeepsAnotherGit(t *testing.T) {
	stand := t.TempDir()
	standin.Write(t, filepath.Join(stand, "git"), "exit 0\n")
	t.Setenv("PATH", stand+string(os.PathListSeparator)+"/usr/bin:/bin")
	realGitFirst(t.TempDir())
	if got := os.Getenv("PATH"); !strings.HasPrefix(got, stand+string(os.PathListSeparator)) {
		t.Errorf("PATH = %s, want it unchanged", got)
	}
}
