package tracker

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests hold checklist ticking and the decisions log's lock and
// reader against the mutants of report o-20261129-0da4 that
// `go test ./internal/tracker` let through (M25, M26, M31, M32, M38).

// M25 (line 0 skipped) and M26 (every box on the line ticked).
func TestCheckLinesTicksLineZeroAndOnlyTheFirstBox(t *testing.T) {
	body := "- [ ] first\n- [ ] two - [ ] boxes\n- [ ] untouched"
	got := CheckLines(body, []int{0, 1})
	want := "- [x] first\n- [x] two - [ ] boxes\n- [ ] untouched"
	if got != want {
		t.Errorf("CheckLines(lines 0, 1) =\n%q\nwant\n%q", got, want)
	}
}

// holdDecisionLock takes the decisions log's lock on an fd of its own, as
// another issue-cli would, and releases it at cleanup.
func holdDecisionLock(t *testing.T, issueDir string, how int) {
	t.Helper()
	dir := DecisionLogDir(issueDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "log.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB); err != nil {
		f.Close()
		t.Fatalf("flock: %v", err)
	}
	t.Cleanup(func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	})
}

// shortDecisionLogWait sets DecisionLogWait for one test.
func shortDecisionLogWait(t *testing.T, d time.Duration) {
	t.Helper()
	old := DecisionLogWait
	DecisionLogWait = d
	t.Cleanup(func() { DecisionLogWait = old })
}

// appendWithin runs AppendDecisionEvents and fails the test when it has not
// returned by the hang guard: a wait that never gives up (M32) must fail
// the test, not hang the suite.
func appendWithin(t *testing.T, issueDir string, evs []DecisionEvent) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- AppendDecisionEvents(issueDir, evs) }()
	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		t.Fatalf("AppendDecisionEvents still waiting 30s after DecisionLogWait (%v) ran out: the wait never gives up", DecisionLogWait)
		return nil
	}
}

var oneDecisionEvent = []DecisionEvent{{Write: "w1", Op: DecisionOpDone, Event: DecisionRecorded, Ref: "a/b#D-1", At: "2026-11-30"}}

// M31: the append takes the lock exclusively. Another fd holding it
// shared (as every writer would under a shared lock) keeps the append out:
// it refuses and writes nothing.
func TestAppendDecisionEventsExcludesASecondWriter(t *testing.T) {
	dir := t.TempDir()
	shortDecisionLogWait(t, 100*time.Millisecond)
	holdDecisionLock(t, dir, syscall.LOCK_SH)
	if err := appendWithin(t, dir, oneDecisionEvent); err == nil {
		t.Fatal("append went through while another fd held the decisions log lock")
	}
	if _, err := os.Stat(DecisionLogPath(dir)); !os.IsNotExist(err) {
		t.Errorf("the log was written while another fd held its lock (stat: %v)", err)
	}
}

// M32: with the lock held, the append gives up once DecisionLogWait has
// passed and says why.
func TestAppendDecisionEventsRefusesAfterDecisionLogWait(t *testing.T) {
	dir := t.TempDir()
	shortDecisionLogWait(t, 50*time.Millisecond)
	holdDecisionLock(t, dir, syscall.LOCK_EX)
	err := appendWithin(t, dir, oneDecisionEvent)
	if err == nil || !strings.Contains(err.Error(), "being written by another issue-cli") {
		t.Fatalf("append with the lock held = %v, want the being-written refusal", err)
	}
}

// M38: a line with no write id is not an event, whatever else it holds.
func TestReadDecisionLogSkipsLinesWithoutWriteID(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(DecisionLogDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	log := `{"op":"done","event":"recorded","ref":"a/b#D-9","at":"2026-11-30"}` + "\n" +
		`{"write":"w1","op":"done","event":"recorded","ref":"a/b#D-1","at":"2026-11-30"}` + "\n"
	if err := os.WriteFile(DecisionLogPath(dir), []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func(string) ([]DecisionEvent, error){
		"ReadDecisionLog":    ReadDecisionLog,
		"ReadDecisionLogAll": ReadDecisionLogAll,
	} {
		evs, err := read(dir)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(evs) != 1 || evs[0].Write != "w1" || evs[0].Ref != "a/b#D-1" {
			t.Errorf("%s = %+v, want only the w1 event", name, evs)
		}
	}
}
