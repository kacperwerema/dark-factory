package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/ci"
	"github.com/kacperwerema/dark-factory/internal/privacy"
)

// stubReleaseMem makes mem-guard check say blocked or not.
func stubReleaseMem(t *testing.T, blocked bool) {
	t.Helper()
	orig := releaseMemCheck
	releaseMemCheck = func() (bool, bool, string) { return true, blocked, "used 80%" }
	t.Cleanup(func() { releaseMemCheck = orig })
}

// release check runs ci.run in the release worktree and records the commit
// that passed; a failure clears the record; a dirty tree or a blocked
// mem-guard runs nothing.
func TestReleaseCheckValidatesTheCandidate(t *testing.T) {
	// The command writes where it ran, so the test sees it ran in the worktree.
	proj, root, _ := makePrivacyFixture(t, "ci:\n  run:\n    - \"pwd > \\\"$RELEASE_CHECK_LOG\\\"; test ! -e fail\"\n")
	log := filepath.Join(realTempDir(t), "ran")
	t.Setenv("RELEASE_CHECK_LOG", log)
	stubReleaseMem(t, false)
	res, err := privacy.Cut(root, "v0.54.0", "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"check", "v0.54.0"}); err != nil {
		t.Fatal(err)
	}
	tip := gitOut(t, root, "rev-parse", "release/v0.54")
	if got := privacy.ValidatedTip(root, "release/v0.54"); got != tip {
		t.Errorf("validated = %q, want the branch tip %q", got, tip)
	}
	if ran, _ := os.ReadFile(log); strings.TrimSpace(string(ran)) != res.Worktree {
		t.Errorf("ran in %q, want the release worktree %q", ran, res.Worktree)
	}
	assertContains(t, stdout.String(), "✓ Validated release/v0.54 at ")

	// Uncommitted changes: the tree is not the commit that ships.
	os.WriteFile(filepath.Join(res.Worktree, "main.go"), []byte("package main // dirty\n"), 0o644)
	ctx, _, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"check", "v0.54.0"}); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Errorf("dirty = %v", err)
	}
	gitIn(t, res.Worktree, "checkout", "--", "main.go")

	stubReleaseMem(t, true)
	ctx, _, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"check", "v0.54.0"}); err == nil || !strings.Contains(err.Error(), "mem-guard check is blocked") {
		t.Errorf("blocked = %v", err)
	}
	stubReleaseMem(t, false)

	os.WriteFile(filepath.Join(res.Worktree, "fail"), []byte("x"), 0o644)
	gitIn(t, res.Worktree, "add", "fail")
	gitIn(t, res.Worktree, "commit", "-q", "-m", "break")
	ctx, _, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"check", "v0.54.0"}); err == nil || !strings.Contains(err.Error(), "the candidate is not validated") {
		t.Errorf("failing check = %v", err)
	}
	if got := privacy.ValidatedTip(root, "release/v0.54"); got != "" {
		t.Errorf("a failed check left the record %q", got)
	}

	ctx, _, _ = newTestContext(proj, false)
	if err := runRelease(ctx, []string{"check", "v0.55.0"}); err == nil || !strings.Contains(err.Error(), "no release worktree") {
		t.Errorf("no worktree = %v", err)
	}
}

// cut names release check as the next step.
func TestReleaseCutSaysHowToValidate(t *testing.T) {
	proj, _, _ := makePrivacyFixture(t, "")
	proj.ViewerURL = releaseViewer(t, `{"milestone":{"version":"0.54","cut":"v0.54.0","rc":true,"ready":false,"cut_next":"v0.54.0-rc.1","checks":[]}}`)
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runRelease(ctx, []string{"cut", "v0.54.0"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout.String(), "Validate the candidate (publish reads it): issue-cli release check v0.54.0 runs local CI's commands in the release worktree and records it with v0.54.0-rc.1.")
}

// release check and local CI on main never run at once: with a CI run in
// progress the check waits (one wait line) and runs once it ends; while the
// check runs it holds local CI's lock as the release tier, so a CI run waits
// for it (TestExecuteWaitsForARunningReleaseCheck); its commands run niced.
func TestReleaseCheckWaitsForLocalCIAndRunsNiced(t *testing.T) {
	// The command writes its nice level and the lock it saw.
	proj, root, _ := makePrivacyFixture(t, "ci:\n  run:\n    - \"ps -o nice= -p $$ > \\\"$RELEASE_CHECK_LOG\\\"; cat \\\"$RELEASE_CHECK_LOCK\\\" >> \\\"$RELEASE_CHECK_LOG\\\"\"\n")
	log := filepath.Join(realTempDir(t), "ran")
	lockPath := ci.LockPath(ciRoot(proj))
	t.Setenv("RELEASE_CHECK_LOG", log)
	t.Setenv("RELEASE_CHECK_LOCK", lockPath)
	stubReleaseMem(t, false)
	origPoll := ci.LockPoll
	ci.LockPoll = 10 * time.Millisecond
	t.Cleanup(func() { ci.LockPoll = origPoll })
	if _, err := privacy.Cut(root, "v0.54.0", "main", nil); err != nil {
		t.Fatal(err)
	}

	// A stand-in CI run on main: a live pid (this test's) holds the lock.
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, []byte(`{"pid":`+strconv.Itoa(os.Getpid())+`,"sha":"abc1234def","tier":"default","started":"2026-11-23T18:38:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, _, _ := newTestContext(proj, false)
	var stdout syncBuilder
	ctx.Stdout = &stdout
	// A slow start: the command reaches the lock later than any short fixed
	// wait (it reads the clock for the lock it is about to take).
	var slow sync.Once
	ctx.Now = func() time.Time {
		slow.Do(func() { time.Sleep(500 * time.Millisecond) })
		return time.Now()
	}
	done := make(chan error, 1)
	go func() { done <- runRelease(ctx, []string{"check", "v0.54.0"}) }()
	// Hold the lock until the command says it waits, however late it gets there.
	const waitLine = "waiting for local CI on main (running at abc1234"
	limit := time.After(60 * time.Second)
	for !strings.Contains(stdout.String(), waitLine) {
		select {
		case err := <-done:
			t.Fatalf("release check ran beside a CI run on main: %v", err)
		case <-limit:
			t.Fatalf("no wait line while a CI run holds the lock:\n%s", stdout.String())
		case <-time.After(ci.LockPoll):
		}
	}
	// Then for many polls more: it goes on waiting, and says so once.
	select {
	case err := <-done:
		t.Fatalf("release check ran beside a CI run on main: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("release check ran its commands while CI held the lock")
	}
	os.Remove(lockPath) // the CI run ends
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("release check still waiting after the CI run ended")
	}
	out := stdout.String()
	if n := strings.Count(out, waitLine); n != 1 {
		t.Errorf("wait line printed %d times, want once:\n%s", n, out)
	}
	ran, _ := os.ReadFile(log)
	lines := strings.SplitN(strings.TrimSpace(string(ran)), "\n", 2)
	if n, err := strconv.Atoi(strings.TrimSpace(lines[0])); err != nil || n <= 0 {
		t.Errorf("release check's command ran at nice %q, want above 0", lines[0])
	}
	if len(lines) < 2 || !strings.Contains(lines[1], `"tier":"`+ci.ReleaseTier+`"`) {
		t.Errorf("while it ran, local CI's lock was %q, want the release check's", ran)
	}
	if _, err := os.Stat(lockPath); err == nil {
		t.Error("release check left local CI's lock behind")
	}
	assertContains(t, out, "✓ Validated release/v0.54 at ")
}

// The release check's command line: under nice at workers: nice:, else 10.
func TestReleaseCheckCommandLineIsNiced(t *testing.T) {
	if _, err := exec.LookPath("nice"); err != nil {
		t.Skip("no nice on PATH")
	}
	for _, tc := range []struct {
		tail string
		want string
	}{
		{"", "10"},
		{"workers:\n  nice: 15\n", "15"},
	} {
		proj, _, _ := makePrivacyFixture(t, tc.tail)
		argv := releaseCheckArgv("make validate", releaseCheckNice(proj.LoadWorkflow()))
		got := strings.Join(argv[1:], " ")
		if filepath.Base(argv[0]) != "nice" || got != "-n "+tc.want+" sh -c make validate" {
			t.Errorf("workers %q: argv = %q, want nice -n %s sh -c make validate", tc.tail, argv, tc.want)
		}
	}
	if argv := releaseCheckArgv("true", 0); strings.Join(argv, " ") != "sh -c true" {
		t.Errorf("nice 0: argv = %q", argv)
	}
}

// syncBuilder is a strings.Builder safe to read while a goroutine writes.
type syncBuilder struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuilder) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuilder) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
