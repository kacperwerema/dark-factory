package ci

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Lock is .ci/lock: the run in progress. One run per project root at a time.
type Lock struct {
	PID     int       `json:"pid"`
	Sha     string    `json:"sha,omitempty"`
	Tier    string    `json:"tier"`
	Started time.Time `json:"started"`
}

// ErrBusy is returned when another live run holds the lock.
var ErrBusy = errors.New("a CI run is already in progress")

// LockPath is .ci/lock.
func LockPath(root string) string { return filepath.Join(Dir(root), "lock") }

// pidAlive reports whether a process exists. A var so tests can fake it.
var pidAlive = func(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// ReadLock returns the lock and whether its process is still alive. A
// missing lock is nil, false.
func ReadLock(root string) (*Lock, bool) {
	data, err := os.ReadFile(LockPath(root))
	if err != nil {
		return nil, false
	}
	var l Lock
	if json.Unmarshal(data, &l) != nil {
		return nil, false
	}
	return &l, pidAlive(l.PID)
}

// acquireLock takes .ci/lock for this process. A lock left by a dead process
// is replaced; a live one returns ErrBusy with the holder.
func acquireLock(root string, l Lock) (*Lock, error) {
	if err := ensureDir(root); err != nil {
		return nil, err
	}
	data, _ := json.Marshal(l)
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(LockPath(root), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			_, werr := f.Write(data)
			cerr := f.Close()
			return nil, errors.Join(werr, cerr)
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		held, alive := ReadLock(root)
		if alive {
			return held, ErrBusy
		}
		// Stale (dead pid, or unreadable): remove and try once more.
		os.Remove(LockPath(root))
	}
	held, _ := ReadLock(root)
	return held, fmt.Errorf("%w (could not replace a stale lock)", ErrBusy)
}

// updateLock records the commit the run is on now.
func updateLock(root string, l Lock) {
	data, _ := json.Marshal(l)
	_ = os.WriteFile(LockPath(root), data, 0o644)
}

// releaseLock removes the lock when this process (pid) still holds it.
func releaseLock(root string, pid int) {
	if l, _ := ReadLock(root); l != nil && l.PID == pid {
		os.Remove(LockPath(root))
	}
}

// ReleaseTier is the tier a release check's lock carries. A release check
// (issue-cli release check) runs the full suite in the release worktree; it
// takes this project's .ci/lock so it and a local CI run on main never run
// at once: each waits for the other (Wait, and Execute on a release lock).
const ReleaseTier = "release-check"

// DeployTier is the tier a deploy's lock carries: a project's deploy script
// (a deploy script such as deploy/run.sh) writes .ci/lock with it while it checks out
// and installs a commit in the main checkout. issue-cli ship waits for it
// before fast-forwarding that checkout.
const DeployTier = "deploy"

// LockPoll is how often a waiter looks at the lock again. A var so tests
// don't wait seconds.
var LockPoll = 5 * time.Second

// Wait takes .ci/lock for l, waiting while a live holder has it. waiting is
// called once, with the holder, when the first try finds it held. The
// returned func gives the lock back.
func Wait(root string, l Lock, waiting func(held *Lock)) (func(), error) {
	said := false
	for {
		held, err := acquireLock(root, l)
		if err == nil {
			return func() { releaseLock(root, l.PID) }, nil
		}
		if !errors.Is(err, ErrBusy) || held == nil {
			return nil, err
		}
		if !said && waiting != nil {
			waiting(held)
		}
		said = true
		time.Sleep(LockPoll)
	}
}
