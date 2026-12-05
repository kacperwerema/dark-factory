// Package standin writes the executable stand-ins tests put on PATH (a fake
// mem-guard, docker, codex) so that macOS's first-exec check is paid once
// per distinct script, not once per test.
//
// macOS checks a freshly written executable on its first exec: 0.1–2 s
// usually, now and then over 10 s, and the result is cached per file. A
// test that writes its stand-in fresh pays that every time. Write keeps
// each distinct script once in a cache folder named by its sha256 (under
// os.TempDir, shared by every test binary on the machine), runs it there as
// a no-op on every Write (macOS can drop a cached file's result), and
// hard-links it to the path the test asked for: the link is the same file,
// already checked, so the test's exec is quick.
//
//	standin.Write(t, filepath.Join(bin, "docker"), "cat \"$FIXTURE\"\n")
//
// A stand-in's body should be the same across tests: what differs (a
// fixture, an exit code, a log path) comes from the environment.
package standin

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// WarmEnv is set on the warm run; the script exits 0 at once under it.
const WarmEnv = "STANDIN_WARM"

// Header starts every stand-in: the shell, then the warm run's no-op.
const Header = "#!/bin/sh\n[ -n \"$" + WarmEnv + "\" ] && exit 0\n"

// Dir is the cache folder; a var so a test can point it elsewhere. It is
// shared by every test binary, so it sits in the machine's temp folder
// (DF_SHARED_TMPDIR, which tmuxguard sets), not the binary's private one.
var Dir = func() string {
	tmp := os.Getenv("DF_SHARED_TMPDIR")
	if tmp == "" {
		tmp = os.TempDir()
	}
	return filepath.Join(tmp, "dark-factory-standins")
}

// Write puts an executable sh script running body at path: Header, then
// body. A body that starts with its own "#!" line (#!/bin/bash) keeps it,
// with the warm run's no-op right below; its interpreter must read the
// no-op line as sh does (sh, bash, zsh). path must not exist yet. The file is read-only (a hard link shares
// the cached file, so writing through it would change every test's copy);
// to change a stand-in, remove it and Write again.
//
// A body holding the test's own t.TempDir() path is refused: that folder is
// new every run, so the script, and its cache key, would be too, and every
// run would pay the first-exec check again. Pass the path in an env var.
// The test files in knownTempBodies still do; each comes off the list once
// it is fixed, and no file joins it.
func Write(t testing.TB, path, body string) {
	t.Helper()
	if dir := tempPath(t, body); dir != "" && !knownTempBody() {
		t.Fatalf("stand-in %s: its body holds this test's temp folder %s, new every run, so the stand-in is never cached; pass the path in an env var and keep the body constant", path, dir)
		return
	}
	if err := write(path, body); err != nil {
		t.Fatalf("stand-in %s: %v", path, err)
	}
}

// knownTempBodies are the test files that wrote a stand-in body holding a
// t.TempDir() path when Write began refusing one (2026-11-26), by their path
// in the module. Fix one (the path into an env var, the body constant) and
// take it off; never add one.
var knownTempBodies = []string{
	"cmd/issue-cli/cmd_bench_dryrun_test.go",
	"cmd/issue-cli/cmd_queue_calls_test.go",
	"internal/agentrun/codex_sandbox_test.go",
	"internal/agentrun/lead_setup_test.go",
	"internal/agentrun/model_test.go",
	"internal/agentrun/stalled_test.go",
	"internal/bench/history_test.go",
	"internal/bench/replay_test.go",
	"internal/viewer/board_load_test.go",
	"internal/viewer/waiting_git_calls_test.go",
	"internal/viewer/yolo_git_calls_test.go",
}

// knownTempBody reports whether a file in knownTempBodies is on the call
// stack: the test itself or a helper it calls through.
func knownTempBody() bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		f, more := frames.Next()
		file := filepath.ToSlash(f.File)
		for _, known := range knownTempBodies {
			if strings.HasSuffix(file, "/"+known) {
				return true
			}
		}
		if !more {
			return false
		}
	}
}

// tempPath is the root of t's temp folders (the parent of every
// t.TempDir()) when body holds it, as written or with its links resolved
// (/var and /private/var on macOS), or "".
func tempPath(t testing.TB, body string) string {
	root := filepath.Dir(t.TempDir())
	if strings.Contains(body, root) {
		return root
	}
	if real, err := filepath.EvalSymlinks(root); err == nil && strings.Contains(body, real) {
		return real
	}
	return ""
}

func write(path, body string) error {
	script := Script(body)
	cached, err := cache(script)
	if err == nil && os.Link(cached, path) == nil {
		return nil
	}
	// Another file system, or no cache: a fresh file, warmed in place.
	if err := os.WriteFile(path, []byte(script), 0o555); err != nil {
		return err
	}
	return warm(path)
}

// Script is the file Write writes for body: Header then body, or body's own
// "#!" line, the warm no-op, then the rest of body.
func Script(body string) string {
	if !strings.HasPrefix(body, "#!") {
		return Header + body
	}
	shebang, rest, _ := strings.Cut(body, "\n")
	return shebang + "\n" + strings.TrimPrefix(Header, "#!/bin/sh\n") + rest
}

// cache is the cached copy of script, made if it is missing or differs from
// script, and warmed by this call either way.
func cache(script string) (string, error) {
	dir := Dir()
	path := cachePath(script)
	if b, err := os.ReadFile(path); err == nil && string(b) == script {
		// The check's result can be gone though the file is here: a run
		// that finds it costs a few ms, and one that doesn't waits here,
		// not in the test's timed exec.
		return path, warm(path)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// Written aside, warmed, then renamed into place: a rename keeps the
	// file, so its check stays cached, and no other test binary links a
	// half-written or cold one.
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.WriteString(script)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		return "", fmt.Errorf("write: %v %v", werr, cerr)
	}
	if err := os.Chmod(tmp.Name(), 0o555); err != nil {
		return "", err
	}
	if err := warm(tmp.Name()); err != nil {
		return "", err
	}
	return path, os.Rename(tmp.Name(), path)
}

// cachePath is where the cache keeps script: Dir, then its sha256.
func cachePath(script string) string {
	sum := sha256.Sum256([]byte(script))
	return filepath.Join(Dir(), hex.EncodeToString(sum[:]))
}

func warm(path string) error {
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), WarmEnv+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("warm run: %v %s", err, out)
	}
	return nil
}
