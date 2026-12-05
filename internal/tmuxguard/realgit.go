package tmuxguard

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// xcrunStub is where macOS puts git on PATH: a stub that asks xcrun for
// the selected developer folder and execs the git there, two execs for every
// git a test starts. A git call through it cost 11-12 ms against 4.5 ms for
// the real binary (2026-11-29, quiet machine), and cmd/issue-cli and
// internal/viewer alone start about 11,000 gits a run
// (factory/cut-per-test-setup-in-cmdissue-cli-and-internalviewer-tests-fewer-process-spawns-per-test).
const xcrunStub = "/usr/bin/git"

// realGitFirst puts the real git ahead of the xcrun stub on this process's
// PATH, so every child git inherits it: a symlink to the binary `xcrun -f
// git` names, in its own folder under dir (removed with dir). It changes
// nothing off macOS, when PATH's git is not the stub, or when xcrun names
// no other git. git finds its helpers through its built-in exec path, so the
// symlink runs as the stub's target would.
func realGitFirst(dir string) {
	onPath, err := exec.LookPath("git")
	if err != nil || !throughStub(runtime.GOOS, onPath) {
		return
	}
	out, err := exec.Command("xcrun", "-f", "git").Output()
	if err != nil {
		return
	}
	real := strings.TrimSpace(string(out))
	if real == "" || real == xcrunStub {
		return
	}
	if _, err := os.Stat(real); err != nil {
		return
	}
	bin := filepath.Join(dir, "git-bin")
	if os.Mkdir(bin, 0o755) != nil || os.Symlink(real, filepath.Join(bin, "git")) != nil {
		return
	}
	os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// throughStub reports whether a git found on PATH at onPath, on goos, is
// macOS's xcrun stub.
func throughStub(goos, onPath string) bool {
	return goos == "darwin" && filepath.Clean(onPath) == xcrunStub
}
