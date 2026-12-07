package memguard

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/standin"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// standIn puts a mem-guard on PATH that prints testdata's files: a change
// of format in mem-guard is a change here and a red test. Its body is the
// same for every call (the fixture and exit code come from the
// environment), so macOS's first-exec check is paid once (internal/standin).
func standIn(t *testing.T, check string, checkExit int) {
	t.Helper()
	abs, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	standin.Write(t, filepath.Join(dir, "mem-guard"), "case \"$1\" in\n  used) /bin/cat \"$MEMGUARD_TESTDATA/used.txt\" ;;\n  check) /bin/cat \"$MEMGUARD_TESTDATA/$MEMGUARD_CHECK\"; exit \"$MEMGUARD_CHECK_EXIT\" ;;\nesac\n")
	t.Setenv("MEMGUARD_TESTDATA", abs)
	t.Setenv("MEMGUARD_CHECK", check)
	t.Setenv("MEMGUARD_CHECK_EXIT", strconv.Itoa(checkExit))
	t.Setenv("PATH", dir)
}

func TestRead(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if m := Read(); m.Found {
		t.Fatalf("no mem-guard on PATH: %+v", m)
	}
	if _, err := Used(); err == nil || err.Error() != "mem-guard not found" {
		t.Fatalf("Used without mem-guard: %v", err)
	}
	if found, _, _ := Check(); found {
		t.Fatal("Check found a mem-guard")
	}

	standIn(t, "check-ok.txt", 0)
	if m := Read(); !m.Found || m.Used != 44 || !m.CanStart || m.Note != "" {
		t.Fatalf("check ok: %+v", m)
	}
	standIn(t, "check-blocked.txt", 1)
	if m := Read(); !m.Found || m.Used != 44 || m.CanStart || !strings.HasPrefix(m.Note, "BLOCKED: memory used 80%") {
		t.Fatalf("check blocked: %+v", m)
	}
	// A BLOCKED line blocks whatever the exit status.
	standIn(t, "check-blocked.txt", 0)
	if _, blocked, _ := Check(); !blocked {
		t.Fatal("BLOCKED with exit 0 did not block")
	}
}

// The three formats mem-guard prints, pinned from a real run.
func TestFormats(t *testing.T) {
	if n, err := ParseUsed(fixture(t, "used.txt")); err != nil || n != 44 {
		t.Errorf("used: %d %v", n, err)
	}
	if n, err := ParseUsed("44%\n"); err != nil || n != 44 {
		t.Errorf("used with a percent sign: %d %v", n, err)
	}
	if _, err := ParseUsed("lots"); err == nil || !strings.Contains(err.Error(), `said "lots"`) {
		t.Errorf("used garbage: %v", err)
	}
	if n, ok := CheckUsed(fixture(t, "check-ok.txt")); !ok || n != 44 {
		t.Errorf("check ok: %d %v", n, ok)
	}
	if n, ok := CheckUsed(fixture(t, "check-blocked.txt")); !ok || n != 80 {
		t.Errorf("check blocked: %d %v", n, ok)
	}
	if _, ok := CheckUsed("BLOCKED"); ok {
		t.Error("a line without a number gave one")
	}
	st, err := ParseStatus(fixture(t, "status.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Status{Used: 44, Start: StartMax, Pause: PauseAt, Resume: ResumeAt, Hard: HardLimit}); st != want {
		t.Errorf("status = %+v, want %+v", st, want)
	}
	if _, err := ParseStatus("up"); err == nil {
		t.Error("status garbage parsed")
	}
}

// The constants are a copy of mem-guard's numbers, so the real one is asked
// where it is installed; its env overrides are left out.
func TestLimitsMatchMemGuard(t *testing.T) {
	path, err := exec.LookPath("mem-guard")
	if err != nil {
		t.Skip("no mem-guard on PATH")
	}
	cmd := exec.Command(path, "status")
	for _, kv := range os.Environ() {
		switch strings.SplitN(kv, "=", 2)[0] {
		case "START_MAX", "PAUSE_AT", "RESUME_AT", "HARD_LIMIT":
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("mem-guard status: %v", err)
	}
	st, err := ParseStatus(string(out))
	if err != nil {
		t.Fatalf("the format moved, update testdata and ParseStatus: %v", err)
	}
	st.Used = 0
	if want := (Status{Start: StartMax, Pause: PauseAt, Resume: ResumeAt, Hard: HardLimit}); st != want {
		t.Errorf("mem-guard says %+v, the package says %+v", st, want)
	}
}

// repoRoot walks up to go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test")
		}
		dir = parent
	}
}

// Every Go caller goes through this package, and every copy of a line or a
// load comparison is gone: a new copy turns this red.
func TestEveryCallerGoesThroughThePackage(t *testing.T) {
	root := repoRoot(t)
	banned := []struct {
		re   *regexp.Regexp
		why  string
		only string // the one file allowed
	}{
		{regexp.MustCompile(`\(\s*(\w+,\s*)?"mem-guard"`), `runs mem-guard itself: use internal/memguard`, "internal/memguard/memguard.go"},
		{regexp.MustCompile(`memory_pressure`), `measures memory itself: mem-guard owns the numbers`, ""},
		{regexp.MustCompile(`Avg1\s*(>|>=|<|<=)`), `compares the load itself: use autostart.MachineHold or LoadHold`, "internal/autostart/decide.go"},
		{regexp.MustCompile(`DefaultBelow\s*=\s*\d`), `declares the 50% line again: alias autostart.DefaultBelow`, "internal/autostart/autostart.go"},
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == ".worktrees" || name == "issues" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		for _, b := range banned {
			if rel != b.only && b.re.Match(data) {
				t.Errorf("%s %s", rel, b.why)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// under-load.sh can't import the package: it reads `mem-guard used`, the
// pinned format, and its default stop is ResumeAt.
func TestUnderLoadScriptReadsTheSameLine(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "under-load.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if want := "max_pct=" + strconv.Itoa(ResumeAt) + "\n"; !strings.Contains(s, want) {
		t.Errorf("under-load.sh lost %q", want)
	}
	if !strings.Contains(s, "mem-guard used") || strings.Contains(s, "mem-guard status") {
		t.Error("under-load.sh must read `mem-guard used`, never parse status")
	}
}

// A non-interactive sh starts a background job with SIGINT ignored, and a
// child can't trap a signal ignored on entry: under-load.sh hands its command
// SIGINT at its default, so a test of Ctrl-C passes under it as it does alone.
// The test binary's own SIGINT may be ignored too, so the probe is started
// with it ignored on purpose.
func TestUnderLoadCommandSeesSigintAtTheDefault(t *testing.T) {
	perl, err := exec.LookPath("perl")
	if err != nil {
		t.Skip("no perl")
	}
	script := filepath.Join(repoRoot(t), "scripts", "under-load.sh")
	probe := `print defined $SIG{INT} ? $SIG{INT} : "DEFAULT"`
	cmd := exec.Command(perl, "-e", `$SIG{INT} = "IGNORE"; exec @ARGV`,
		script, "-c", "0", "-m", "0", "-l", "1000000", "--", perl, "-e", probe)
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 3 {
		t.Skip("mem-guard check is blocked")
	}
	if err != nil {
		t.Fatalf("under-load.sh: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "DEFAULT" {
		t.Errorf("the command's SIGINT = %q, want DEFAULT", got)
	}
}

// underLoad runs under-load.sh with a mem-guard that says ok and an uptime
// that prints the load in $UNDER_LOAD_FILE, which the command can change mid-run.
func underLoad(t *testing.T, load string) func(args ...string) (int, string) {
	t.Helper()
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("no perl")
	}
	standIn(t, "check-ok.txt", 0)
	dir := os.Getenv("PATH")
	standin.Write(t, filepath.Join(dir, "uptime"), "printf ' 20:48  up 25 days, 1 user, load averages: %s 9.00 9.00\\n' \"$(/bin/cat \"$UNDER_LOAD_FILE\")\"\n")
	loadFile := filepath.Join(t.TempDir(), "load")
	if err := os.WriteFile(loadFile, []byte(load), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UNDER_LOAD_FILE", loadFile)
	t.Setenv("PATH", dir+":/usr/bin:/bin:/usr/sbin:/sbin")
	errFile := filepath.Join(t.TempDir(), "stderr")
	t.Setenv("UNDER_LOAD_STDERR", errFile)
	script := filepath.Join(repoRoot(t), "scripts", "under-load.sh")
	return func(args ...string) (int, string) {
		t.Helper()
		f, err := os.Create(errFile)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		cmd := exec.Command(script, args...)
		cmd.Stdout, cmd.Stderr = f, f
		err = cmd.Run()
		if _, ok := err.(*exec.ExitError); err != nil && !ok {
			t.Fatal(err)
		}
		out, err := os.ReadFile(errFile)
		if err != nil {
			t.Fatal(err)
		}
		return cmd.ProcessState.ExitCode(), string(out)
	}
}

// Past the load cap under-load.sh does not start: exit 4, the reason, and the
// command never runs. Under it the command's own status comes back.
func TestUnderLoadRefusesPastTheLoadCap(t *testing.T) {
	run := underLoad(t, "45.00")
	code, out := run("-c", "10", "-m", "0", "-l", "50", "--", "echo", "command-ran")
	if code != 4 || !strings.Contains(out, "load 45.00 plus 10 busy loops is past the load cap 50 (-l); not starting") {
		t.Errorf("past the cap: exit %d\n%s", code, out)
	}
	if strings.Contains(out, "command-ran") {
		t.Errorf("past the cap the command ran:\n%s", out)
	}
	code, out = run("-c", "1", "-m", "0", "-l", "50", "--", "sh", "-c", "echo command-ran; exit 7")
	if code != 7 || !strings.Contains(out, "command-ran") || strings.Contains(out, "load cap") {
		t.Errorf("under the cap: exit %d\n%s", code, out)
	}
}

// Without -l the cap is 4x the cores.
func TestUnderLoadDefaultLoadCap(t *testing.T) {
	run := underLoad(t, "1000000")
	code, out := run("-c", "0", "-m", "0", "--", "echo", "command-ran")
	m := regexp.MustCompile(`past the load cap (\d+) `).FindStringSubmatch(out)
	if code != 4 || m == nil {
		t.Fatalf("no -l at load 1000000: exit %d\n%s", code, out)
	}
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "under-load.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "max_load=$((cores * 4))\n"; !strings.Contains(string(data), want) {
		t.Errorf("under-load.sh lost %q", want)
	}
}

// A load that reaches the cap mid-run stops the hogs and says why; the
// command, not a hog, runs on to its end, and the exit status is the
// command's: a pass is not a 4, and a failure keeps its own status.
func TestUnderLoadStopsItsHogsAtTheLoadCap(t *testing.T) {
	for _, want := range []int{0, 7} {
		t.Run("command exits "+strconv.Itoa(want), func(t *testing.T) {
			run := underLoad(t, "1.00")
			// The command raises the load, then waits (60 s at most) for the hog
			// under-load named to be gone.
			code, out := run("-c", "1", "-m", "0", "-l", "50", "--", "sh", "-c", `
hog=$(sed -n 's/.*(pids \([0-9]*\)).*/\1/p' "$UNDER_LOAD_STDERR")
[ -n "$hog" ] && kill -0 "$hog" && echo hog-started
printf 261.00 > "$UNDER_LOAD_FILE.new" && mv "$UNDER_LOAD_FILE.new" "$UNDER_LOAD_FILE"
i=0
while [ $i -lt 300 ] && kill -0 "$hog" 2>/dev/null; do sleep 0.2; i=$((i + 1)); done
kill -0 "$hog" 2>/dev/null || echo hog-gone
exit "$1"`, "sh", strconv.Itoa(want))
			if code != want {
				t.Errorf("exit %d, want the command's %d", code, want)
			}
			for _, w := range []string{"hog-started", "load 261.00 is at the load cap 50 (-l); hogs stopped", "hog-gone", "the command exited " + strconv.Itoa(want) + ", its hogs were stopped at the load cap"} {
				if !strings.Contains(out, w) {
					t.Errorf("no %q in:\n%s", w, out)
				}
			}
		})
	}
}

// freshQueue runs fresh-queue.sh with a mem-guard that says check's fixture
// and TMPDIR at a folder of its own.
func freshQueue(t *testing.T, check string, checkExit int) (func(args ...string) (int, string), string) {
	t.Helper()
	standIn(t, check, checkExit)
	t.Setenv("PATH", os.Getenv("PATH")+":/usr/bin:/bin:/usr/sbin:/sbin")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	script := filepath.Join(repoRoot(t), "scripts", "fresh-queue.sh")
	return func(args ...string) (int, string) {
		t.Helper()
		cmd := exec.Command(script, args...)
		out, err := cmd.CombinedOutput()
		if _, ok := err.(*exec.ExitError); err != nil && !ok {
			t.Fatal(err)
		}
		return cmd.ProcessState.ExitCode(), string(out)
	}, tmp
}

// The command runs while the loops make and run fresh scripts, finds an empty
// DF_SHARED_TMPDIR of its own (so no stand-in in it was ever run), and its
// status comes back; the loops and the folder are gone after.
func TestFreshQueueRunsTheCommandBesideItsLoops(t *testing.T) {
	run, tmp := freshQueue(t, "check-ok.txt", 0)
	// Two different fresh scripts seen (60 s at most) is a loop at work.
	code, out := run("-n", "1", "--", "sh", "-c", `
[ -d "$DF_SHARED_TMPDIR" ] && [ -z "$(ls "$DF_SHARED_TMPDIR")" ] && echo shared-empty
i=0; first=
while [ $i -lt 600 ]; do
	for f in "$DF_SHARED_TMPDIR"/../f0-*; do
		[ -e "$f" ] || continue
		[ -z "$first" ] && first=$f
		[ "$f" = "$first" ] || { echo loop-works; exit 7; }
	done
	sleep 0.1; i=$((i + 1))
done`)
	if code != 7 || !strings.Contains(out, "shared-empty") || !strings.Contains(out, "loop-works") {
		t.Errorf("exit %d, want 7:\n%s", code, out)
	}
	if left, _ := os.ReadDir(tmp); len(left) > 0 {
		t.Errorf("left %s in TMPDIR", left[0].Name())
	}
}

// Without a command it runs a stand-in nobody has run, twice, and prints both
// times; -n 0 is the control.
func TestFreshQueueTimesItsOwnStandIn(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("no perl")
	}
	run, _ := freshQueue(t, "check-ok.txt", 0)
	code, out := run("-n", "0")
	if code != 0 || !regexp.MustCompile(`first exec: [0-9.]+ s\nsecond exec: [0-9.]+ s\n`).MatchString(out) {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// A blocked mem-guard: exit 3, and the command never runs.
func TestFreshQueueRefusesWhenBlocked(t *testing.T) {
	run, _ := freshQueue(t, "check-blocked.txt", 1)
	code, out := run("-n", "1", "--", "echo", "command-ran")
	if code != 3 || !strings.Contains(out, "BLOCKED; not starting") || strings.Contains(out, "command-ran") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// -r runs the command again in a fresh process each time, beside the same
// hogs (go test -count=N is one process, so its first exec happens once):
// each failed run is named, the tally is the last line, and the exit status
// is the first failed run's. -r 0 is a usage error.
func TestUnderLoadRunsTheCommandInAFreshProcessPerRun(t *testing.T) {
	run := underLoad(t, "1.00")
	pids := filepath.Join(t.TempDir(), "pids")
	code, out := run("-c", "1", "-m", "0", "-l", "50", "-r", "3", "--", "sh", "-c", `
echo $$ >> "$1"
n=$(wc -l < "$1")
[ "$n" -eq 2 ] && exit 7
[ "$n" -eq 3 ] && exit 5
exit 0`, "sh", pids)
	if code != 7 {
		t.Errorf("exit %d, want the first failed run's 7\n%s", code, out)
	}
	for _, w := range []string{"run 2 of 3 exited 7", "run 3 of 3 exited 5", "under-load: 2 of 3 runs failed\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in:\n%s", w, out)
		}
	}
	data, err := os.ReadFile(pids)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range strings.Fields(string(data)) {
		seen[p] = true
	}
	if len(seen) != 3 {
		t.Errorf("3 runs, want 3 processes, got pids %q", data)
	}
	code, out = run("-c", "0", "-m", "0", "-l", "50", "-r", "2", "--", "true")
	if code != 0 || !strings.Contains(out, "under-load: 0 of 2 runs failed\n") {
		t.Errorf("two passing runs: exit %d\n%s", code, out)
	}
	code, out = run("-c", "0", "-m", "0", "-r", "0", "--", "true")
	if code != 2 || !strings.Contains(out, "[-r runs]") {
		t.Errorf("-r 0: exit %d, want the usage and 2\n%s", code, out)
	}
}
