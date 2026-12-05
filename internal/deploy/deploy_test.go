package deploy

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The steps here are stand-ins: true, exit 3, a printf into a file in the
// test's own folder. Nothing deploys and nothing reaches the network.

func clock(start time.Time) func() time.Time {
	t := start
	return func() time.Time {
		t = t.Add(time.Second)
		return t
	}
}

func opts(t *testing.T, steps ...tracker.DeployStep) Options {
	t.Helper()
	root := t.TempDir()
	work := filepath.Join(root, "main")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	return Options{
		Steps:    steps,
		IssueDir: filepath.Join(root, "issues"),
		Dir:      work,
		By:       "test",
		Sha:      "abc123",
		Now:      clock(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)),
	}
}

func states(rec *Record) string {
	var s []string
	for _, st := range rec.Steps {
		s = append(s, st.Name+"="+st.State)
	}
	return strings.Join(s, " ")
}

func TestSelect(t *testing.T) {
	steps := []tracker.DeployStep{{Name: "a", Run: "true"}, {Name: "b", Run: "true"}, {Name: "c", Run: "true"}}
	names := func(ss []tracker.DeployStep) string {
		var n []string
		for _, s := range ss {
			n = append(n, s.Name)
		}
		return strings.Join(n, ",")
	}
	for _, tc := range []struct{ only, from, want, err string }{
		{"", "", "a,b,c", ""},
		{"b", "", "b", ""},
		{"", "b", "b,c", ""},
		{"b", "c", "", "not both"},
		{"x", "", "", `no step is called "x"; steps: a, b, c`},
	} {
		got, err := Select(steps, tc.only, tc.from)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("Select(%q, %q) error = %v, want %q", tc.only, tc.from, err, tc.err)
			}
			continue
		}
		if err != nil || names(got) != tc.want {
			t.Errorf("Select(%q, %q) = %s, %v; want %s", tc.only, tc.from, names(got), err, tc.want)
		}
	}
}

func TestRunAllGreen(t *testing.T) {
	o := opts(t,
		tracker.DeployStep{Name: "build", Run: "printf built > out.txt"},
		tracker.DeployStep{Name: "ship", Run: "true", Probe: "test -s out.txt"},
	)
	var out bytes.Buffer
	o.Out = &out
	o.Quote = "ship it"
	rec, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State != Green || rec.Failed != "" || rec.FailedStep() != nil {
		t.Fatalf("state %q failed %q, want green", rec.State, rec.Failed)
	}
	if got := states(rec); got != "build=green ship=green" {
		t.Fatalf("steps %s", got)
	}
	if b, _ := os.ReadFile(filepath.Join(o.Dir, "out.txt")); string(b) != "built" {
		t.Errorf("the step did not run in Dir: out.txt = %q", b)
	}
	ship := rec.Steps[1]
	if ship.Exit == nil || *ship.Exit != 0 || ship.ProbeExit == nil || *ship.ProbeExit != 0 {
		t.Errorf("ship exits %v / %v, want 0 / 0", ship.Exit, ship.ProbeExit)
	}
	if !strings.Contains(out.String(), "✓ 1. build") || !strings.Contains(out.String(), "✓ 2. ship") {
		t.Errorf("progress lines:\n%s", out.String())
	}
	// The clock ticks once for the lock, then the run's start names it.
	if rec.ID != "20261201-090002" || rec.Log != rec.ID+".log" {
		t.Errorf("id %q log %q", rec.ID, rec.Log)
	}
	log, err := os.ReadFile(filepath.Join(Dir(o.IssueDir), rec.Log))
	if err != nil || !strings.Contains(string(log), "== 1. build") || !strings.Contains(string(log), "-- probe: test -s out.txt") {
		t.Errorf("log %q, %v", log, err)
	}
	if _, err := os.Stat(filepath.Join(Dir(o.IssueDir), "lock")); !os.IsNotExist(err) {
		t.Errorf("lock left behind: %v", err)
	}

	// The record on disk reads back as Last and Records.
	last := Last(o.IssueDir)
	if last == nil || last.ID != rec.ID || last.Quote != "ship it" || last.Sha != "abc123" || last.State != Green {
		t.Fatalf("Last = %+v", last)
	}
}

func TestRunStopsAtFirstRed(t *testing.T) {
	o := opts(t,
		tracker.DeployStep{Name: "one", Run: "true"},
		tracker.DeployStep{Name: "two", Run: "echo broke; exit 3"},
		tracker.DeployStep{Name: "three", Run: "touch ran"},
	)
	var out bytes.Buffer
	o.Out = &out
	rec, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State != Red || rec.Failed != "two" {
		t.Fatalf("state %q failed %q", rec.State, rec.Failed)
	}
	if got := states(rec); got != "one=green two=red three=not run" {
		t.Fatalf("steps %s", got)
	}
	f := rec.FailedStep()
	if f == nil || f.Why != "run exit 3" || f.Exit == nil || *f.Exit != 3 {
		t.Fatalf("failed step %+v", f)
	}
	if _, err := os.Stat(filepath.Join(o.Dir, "ran")); !os.IsNotExist(err) {
		t.Error("a step after the red one ran")
	}
	if !strings.Contains(out.String(), "✗ 2. two: run exit 3") {
		t.Errorf("progress lines:\n%s", out.String())
	}
	log, _ := os.ReadFile(filepath.Join(Dir(o.IssueDir), rec.Log))
	if !strings.Contains(string(log), "broke") {
		t.Errorf("the command's output is not in the log: %q", log)
	}
}

func TestRunRedProbe(t *testing.T) {
	o := opts(t, tracker.DeployStep{Name: "up", Run: "true", Probe: "exit 7"})
	rec, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	f := rec.FailedStep()
	if rec.State != Red || f == nil || f.Why != "probe exit 7" || f.ProbeExit == nil || *f.ProbeExit != 7 {
		t.Fatalf("record %+v, failed %+v", rec, f)
	}
}

func TestRunRefused(t *testing.T) {
	o := opts(t,
		tracker.DeployStep{Name: "a", Run: "true"},
		tracker.DeployStep{Name: "b", Run: "touch ran", Needs: tracker.DeployNeeds{"owner-ok"}},
		tracker.DeployStep{Name: "c", Run: "true"},
	)
	o.Check = func(s tracker.DeployStep) string {
		if len(s.Needs) > 0 {
			return "no --quote"
		}
		return ""
	}
	var out bytes.Buffer
	o.Out = &out
	rec, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State != Refused || rec.Failed != "b" {
		t.Fatalf("state %q failed %q", rec.State, rec.Failed)
	}
	if got := states(rec); got != "a=green b=refused c=not run" {
		t.Fatalf("steps %s", got)
	}
	if f := rec.FailedStep(); f.Why != "no --quote" || f.Exit != nil || len(f.Needs) != 1 {
		t.Errorf("refused step %+v", f)
	}
	if _, err := os.Stat(filepath.Join(o.Dir, "ran")); !os.IsNotExist(err) {
		t.Error("the refused step ran")
	}
	if !strings.Contains(out.String(), "✗ 2. b refused: no --quote") {
		t.Errorf("progress lines:\n%s", out.String())
	}
}

func TestRunOnlyAndFrom(t *testing.T) {
	steps := []tracker.DeployStep{{Name: "a", Run: "true"}, {Name: "b", Run: "true"}, {Name: "c", Run: "true"}}
	o := opts(t, steps...)
	o.Only = "b"
	rec, err := Run(o)
	if err != nil || states(rec) != "b=green" || rec.Only != "b" {
		t.Fatalf("--step b: %v, %v", rec, err)
	}
	o.Only, o.From = "", "b"
	rec, err = Run(o)
	if err != nil || states(rec) != "b=green c=green" || rec.From != "b" {
		t.Fatalf("--from b: %v, %v", rec, err)
	}
	if _, err := Run(Options{Steps: steps, IssueDir: o.IssueDir, Only: "zz"}); err == nil {
		t.Error("an unknown --step ran")
	}
}

func TestRunConfigError(t *testing.T) {
	o := opts(t, tracker.DeployStep{Name: "a"})
	if _, err := Run(o); err == nil || !strings.Contains(err.Error(), "no run: command") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(Dir(o.IssueDir)); !os.IsNotExist(err) {
		t.Error("a bad config still made the records folder")
	}
}

func TestRunTimeout(t *testing.T) {
	o := opts(t, tracker.DeployStep{Name: "slow", Run: "sleep 30", Timeout: "200ms"})
	rec, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	if f := rec.FailedStep(); rec.State != Red || f == nil || f.Why != "run timed out after 200ms" {
		t.Fatalf("record %+v, failed %+v", rec, f)
	}
}

func TestRunNoShellDir(t *testing.T) {
	o := opts(t, tracker.DeployStep{Name: "a", Run: "true"})
	o.Dir = filepath.Join(o.Dir, "missing")
	rec, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	if f := rec.FailedStep(); f == nil || !strings.HasPrefix(f.Why, "run did not start: ") {
		t.Fatalf("failed %+v", f)
	}
}

func TestNewIDSuffix(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if got := newID(dir, at); got != "20261201-090000" {
		t.Fatalf("first id %q", got)
	}
	for _, name := range []string{"20261201-090000.json", "20261201-090000-2.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := newID(dir, at); got != "20261201-090000-3" {
		t.Fatalf("taken second: id %q", got)
	}
}

func TestRecordsNewestFirstSkipsJunk(t *testing.T) {
	issues := t.TempDir()
	if Records(issues) != nil || Last(issues) != nil {
		t.Fatal("records with no .deploys folder")
	}
	dir := Dir(issues)
	if err := os.MkdirAll(filepath.Join(dir, "sub.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"20261101-100000", "20261201-100000", "20261115-100000"} {
		raw, _ := json.Marshal(Record{ID: id, State: Green})
		write(id+".json", string(raw))
	}
	write("broken.json", "{")
	write("noid.json", `{"state":"green"}`)
	write(".hidden.json", `{"id":"99999999-999999"}`)
	write("20261201-100000.log", "log")
	recs := Records(issues)
	var ids []string
	for _, r := range recs {
		ids = append(ids, r.ID)
	}
	if got := strings.Join(ids, " "); got != "20261201-100000 20261115-100000 20261101-100000" {
		t.Fatalf("records %s", got)
	}
}

func TestLock(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	release, err := lock(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	// This process is alive, so a second run is refused.
	if _, err := lock(dir, now); err == nil || !strings.Contains(err.Error(), "another deploy is running") {
		t.Fatalf("second lock: %v", err)
	}
	release()
	if _, err := os.Stat(filepath.Join(dir, "lock")); !os.IsNotExist(err) {
		t.Fatal("release left the lock")
	}

	// A lock whose process is gone (pid 0, or a file that is not JSON) is
	// taken over.
	for _, stale := range []string{`{"pid":0}`, "not json"} {
		if err := os.WriteFile(filepath.Join(dir, "lock"), []byte(stale), 0o644); err != nil {
			t.Fatal(err)
		}
		release, err := lock(dir, now)
		if err != nil {
			t.Fatalf("stale lock %q: %v", stale, err)
		}
		release()
	}
}

func TestRunRefusedWhileLocked(t *testing.T) {
	o := opts(t, tracker.DeployStep{Name: "a", Run: "touch ran"})
	if err := os.MkdirAll(Dir(o.IssueDir), 0o755); err != nil {
		t.Fatal(err)
	}
	release, err := lock(Dir(o.IssueDir), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := Run(o); err == nil || !strings.Contains(err.Error(), "another deploy is running") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(o.Dir, "ran")); !os.IsNotExist(err) {
		t.Error("a step ran under another run's lock")
	}
}

func TestAlive(t *testing.T) {
	if alive(0) || alive(-1) {
		t.Error("pid <= 0 is alive")
	}
	if !alive(os.Getpid()) {
		t.Error("this process is not alive")
	}
}

func TestSeconds(t *testing.T) {
	if got := seconds(61.4); got != "1m1s" {
		t.Errorf("seconds(61.4) = %q", got)
	}
}
