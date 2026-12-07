package checks

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// occupy writes a marker file for every second-stamp from now on for the
// next minute, named stamp+suffix in dir: whatever second the run writes
// in, a record of that second is already there. It returns the markers.
func occupy(t *testing.T, dir, suffix string) []string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var out []string
	now := time.Now().UTC().Truncate(time.Second)
	for i := -1; i < 60; i++ {
		p := filepath.Join(dir, now.Add(time.Duration(i)*time.Second).Format("20060102T150405Z")+suffix)
		if err := os.WriteFile(p, []byte("marker\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// markersKept fails the test when a marker was written over.
func markersKept(t *testing.T, markers []string) {
	t.Helper()
	for _, m := range markers {
		if data, err := os.ReadFile(m); err != nil || string(data) != "marker\n" {
			t.Errorf("%s was written over (%v): %q", filepath.Base(m), err, data)
		}
	}
}

// Two guided-check runs in one second each keep their record: the lib's
// summary, keep and SettleMachineRun never write over a record of the
// same second.
func TestSameSecondRunRecordsKeepTheirOwnNames(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, RecordDir, "demo")
	runs := occupy(t, dir, "-machine.txt")
	kept := occupy(t, filepath.Join(dir, "files"), "-second.png")
	r := runMachineIn(t, root, `
shot=; sandbox_dir shot
echo png > "$shot/page.png"
step S1 a
keep "$shot/page.png" second.png
expect '[ -f "$kept" ]' "kept"
summary
`)
	if r.code != 0 {
		t.Fatalf("exit %d:\n%s", r.code, r.out)
	}
	markersKept(t, runs)
	markersKept(t, kept)
	all, _ := filepath.Glob(filepath.Join(dir, "*-machine.txt"))
	if len(all) != len(runs)+1 {
		t.Fatalf("records = %d, want the %d markers and the run's own:\n%s", len(all), len(runs), r.out)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "files", "*"))
	if len(files) != len(kept)+1 {
		t.Fatalf("kept files = %d, want the %d markers and the run's own:\n%s", len(files), len(kept), r.out)
	}

	// SettleMachineRun's failing record over a passing one of its second
	// keeps both, and the failing one reads as the newest.
	fresh := t.TempDir()
	fdir := filepath.Join(fresh, RecordDir, "a")
	if err := os.MkdirAll(fdir, 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	pass := filepath.Join(fdir, start.UTC().Format("20060102T150405Z")+"-machine.txt")
	if err := os.WriteFile(pass, []byte("script: a\nstep S1 pass boxes=\nresult: pass\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if why := SettleMachineRun(fresh, "a", start, 1); !strings.Contains(why, "exited 1") {
		t.Fatalf("why = %q", why)
	}
	if data, _ := os.ReadFile(pass); !strings.Contains(string(data), "result: pass") {
		t.Errorf("the passing record was written over: %q", data)
	}
	if ok, ran := MachineRunPassed(fresh, "a"); ok || !ran {
		t.Errorf("after exit 1: ok=%v ran=%v, want the failing record newest", ok, ran)
	}
	got, _ := filepath.Glob(filepath.Join(fdir, "*-machine.txt"))
	sort.Strings(got)
	if len(got) != 2 {
		t.Fatalf("records = %v, want the passing one and the failing one", got)
	}
}
