package tracker

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// lockedIssue writes an issue file and a lock beside it held by pid since at,
// in the form withIssueLock writes, and shortens the lock wait to wait.
func lockedIssue(t *testing.T, pid int, at time.Time, wait time.Duration) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "x.md")
	if err := os.WriteFile(file, []byte("---\ntitle: x\nstatus: idea\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lock := fmt.Sprintf("pid=%d\ntime=%s\n", pid, at.UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(issueLockPath(file), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	old := issueLockTimeout
	issueLockTimeout = wait
	t.Cleanup(func() { issueLockTimeout = old })
	return file
}

// deadPid is the pid of a process that was SIGKILLed and reaped, as an
// issue-cli killed while it held an issue's lock.
func deadPid(t *testing.T) int {
	t.Helper()
	holder := exec.Command("sleep", "600")
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	pid := holder.Process.Pid
	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Wait()
	return pid
}

// A lock left by a SIGKILLed issue-cli is taken over: with the wait cut to a
// second, the next write lands instead of timing out (on main it waited the
// full 15 s and failed, and so did every write after it).
func TestIssueLockOfADeadPidIsTakenOver(t *testing.T) {
	file := lockedIssue(t, deadPid(t), time.Now(), time.Second)
	if err := AddComment(file, 0, "after the kill", ""); err != nil {
		t.Fatalf("write after a dead holder: %v", err)
	}
	data, _ := os.ReadFile(file)
	if !strings.Contains(string(data), "after the kill") {
		t.Fatalf("comment missing:\n%s", data)
	}
	if _, err := os.Stat(issueLockPath(file)); !os.IsNotExist(err) {
		t.Fatalf("lock left behind after the write: %v", err)
	}
}

// A lock whose holder is alive and recent still blocks the write, and the
// refusal names the lock file and the holder's pid.
func TestIssueLockOfALivePidStillBlocks(t *testing.T) {
	pid := os.Getpid()
	file := lockedIssue(t, pid, time.Now(), 200*time.Millisecond)
	err := AddComment(file, 0, "must wait", "")
	if err == nil {
		t.Fatal("write went through a live holder's lock")
	}
	for _, want := range []string{issueLockPath(file), "pid " + strconv.Itoa(pid)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q lacks %q", err, want)
		}
	}
	data, _ := os.ReadFile(file)
	if strings.Contains(string(data), "must wait") {
		t.Fatal("comment written under a live holder's lock")
	}
	if _, err := os.Stat(issueLockPath(file)); err != nil {
		t.Fatalf("live holder's lock removed: %v", err)
	}
}

// A live pid with a lock older than issueLockStale is a reused pid: no write
// holds the lock that long, so it is taken over too.
func TestIssueLockOfAStaleTimeIsTakenOver(t *testing.T) {
	file := lockedIssue(t, os.Getpid(), time.Now().Add(-issueLockStale-time.Minute), time.Second)
	if err := AddComment(file, 0, "after a stale lock", ""); err != nil {
		t.Fatalf("write after a stale lock: %v", err)
	}
}

// A lock file with no readable pid (the holder died between creating it and
// writing it) is taken over once it is older than issueLockUnwritten.
func TestIssueLockWithNoPidIsTakenOverOnceOld(t *testing.T) {
	file := lockedIssue(t, 0, time.Now(), time.Second)
	if err := os.WriteFile(issueLockPath(file), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-issueLockUnwritten - time.Second)
	if err := os.Chtimes(issueLockPath(file), old, old); err != nil {
		t.Fatal(err)
	}
	if err := AddComment(file, 0, "after an empty lock", ""); err != nil {
		t.Fatalf("write after an empty lock: %v", err)
	}
}

// Waiters that find the same dead lock at once take it over one at a time:
// none removes the fresh lock another has just taken, so every write lands.
func TestIssueLockTakenOverByManyWaitersLosesNoWrite(t *testing.T) {
	file := lockedIssue(t, deadPid(t), time.Now(), 10*time.Second)
	const n = 8
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() { errs <- AddComment(file, 0, fmt.Sprintf("waiter-%d", i), "") }()
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(file)
	for i := 0; i < n; i++ {
		if !strings.Contains(string(data), fmt.Sprintf("waiter-%d", i)) {
			t.Errorf("waiter-%d's comment lost:\n%s", i, data)
		}
	}
}

// A waiter's takeover never removes a live holder's fresh lock: called on
// one, it reads the lock again inside its guard and leaves it. That is also
// the race it guards: the waiter read a dead holder's lock, and before it
// took the guard a new holder replaced it; the new lock stays.
func TestIssueLockTakeoverNeverRemovesALiveLock(t *testing.T) {
	file := lockedIssue(t, os.Getpid(), time.Now(), time.Second)
	lock := issueLockPath(file)
	if takeOverIssueLock(lock) {
		t.Fatal("takeover reported removing a live, fresh lock")
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("live, fresh lock removed by a takeover: %v", err)
	}

	// Replaced between the waiter's read and its guard.
	file = lockedIssue(t, deadPid(t), time.Now(), time.Second)
	lock = issueLockPath(file)
	h, ok := readIssueLock(lock)
	if !ok || !h.leftOver(time.Now()) {
		t.Fatalf("the dead holder's lock does not read as left over: %+v %v", h, ok)
	}
	live := fmt.Sprintf("pid=%d\ntime=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(lock, []byte(live), 0o644); err != nil {
		t.Fatal(err)
	}
	if takeOverIssueLock(lock) {
		t.Fatal("takeover removed the lock a new holder took after the waiter's read")
	}
	data, err := os.ReadFile(lock)
	if err != nil || string(data) != live {
		t.Fatalf("new holder's lock gone or changed: %q %v", data, err)
	}
	if _, err := os.Stat(lock + ".takeover"); !os.IsNotExist(err) {
		t.Fatalf("takeover guard left behind: %v", err)
	}
}

// A .lock.takeover guard left by a waiter killed inside its takeover is
// cleaned once older than issueLockUnwritten: the next write on a dead
// holder's lock removes it, takes the lock over and lands.
func TestIssueLockOldTakeoverGuardIsCleaned(t *testing.T) {
	file := lockedIssue(t, deadPid(t), time.Now(), 5*time.Second)
	guard := issueLockPath(file) + ".takeover"
	if err := os.WriteFile(guard, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-issueLockUnwritten - time.Second)
	if err := os.Chtimes(guard, old, old); err != nil {
		t.Fatal(err)
	}
	if err := AddComment(file, 0, "after an old guard", ""); err != nil {
		t.Fatalf("write behind an old takeover guard: %v", err)
	}
	if _, err := os.Stat(guard); !os.IsNotExist(err) {
		t.Fatalf("old takeover guard not cleaned: %v", err)
	}
	if _, err := os.Stat(issueLockPath(file)); !os.IsNotExist(err) {
		t.Fatalf("lock left behind after the write: %v", err)
	}
}

// The lock a write holds names its own pid and the time it took it, so a
// waiter can tell a live holder from a dead one (a lock with pid 0 is taken
// over after issueLockUnwritten although its holder is alive).
func TestIssueLockFileNamesThePidAndTime(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.md")
	before := time.Now().Add(-time.Second)
	var data []byte
	err := withIssueLock(file, func() error {
		var err error
		data, err = os.ReadFile(issueLockPath(file))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "pid=" + strconv.Itoa(os.Getpid()) + "\n"; !strings.HasPrefix(string(data), want) {
		t.Fatalf("held lock %q does not start with %q", data, want)
	}
	_, rest, _ := strings.Cut(string(data), "time=")
	at, perr := time.Parse(time.RFC3339Nano, strings.TrimSpace(rest))
	if perr != nil {
		t.Fatalf("held lock %q names no RFC 3339 time: %v", data, perr)
	}
	if at.Before(before) || at.After(time.Now().Add(time.Second)) {
		t.Fatalf("held lock's time %s is not the moment it was taken", at)
	}
}
