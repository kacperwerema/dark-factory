package health

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/standin"
)

// cliStandIn is an issue-cli that appends its working folder and the
// variables the family must change to $CLI_RECORD on each call.
const cliStandIn = `#!/bin/sh
printf '%s|%s|%s|%s\n' "$PWD" "${XDG_STATE_HOME:-}" "${XDG_CONFIG_HOME:-}" "${ISSUE_VIEWER_ISSUE_SLUG:-}" >> "$CLI_RECORD"
echo "issue-cli v0.0.0"
`

func useCLI(t *testing.T, bin string, err error) {
	t.Helper()
	prev := cliStartupBinary
	cliStartupBinary = func() (string, error) { return bin, err }
	t.Cleanup(func() { cliStartupBinary = prev })
}

func TestCLIFamilyWritesTheStartupRows(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "issue-cli")
	standin.Write(t, bin, cliStandIn)
	t.Setenv("CLI_RECORD", filepath.Join(t.TempDir(), "record"))
	useCLI(t, bin, nil)
	ms, err := cliFamily(context.Background(), Env{})
	if err != nil {
		t.Fatal(err)
	}
	stats := map[string]Metric{}
	for _, m := range ms {
		if m.Name != CLIStartupMetric || m.Labels["cmd"] != "version" || m.Unit != UnitMS {
			t.Errorf("unexpected row %+v", m)
		}
		stats[m.Labels["stat"]] = m
	}
	if len(stats) != 2 || stats["p50"].Value <= 0 || stats["max"].Value < stats["p50"].Value {
		t.Fatalf("want a p50 and a max >= it, got %+v", ms)
	}
	s := &Snapshot{}
	for _, m := range ms {
		s.Metrics = append(s.Metrics, Row{ID: RowID(m.Name, m.Labels), Metric: m.Name, Labels: m.Labels, Value: m.Value})
	}
	if line := s.CLIStartupLine(); !strings.HasPrefix(line, "version p50 ") || !strings.Contains(line, "(max ") {
		t.Errorf("CLIStartupLine = %q", line)
	}
}

// TestCLIFamilyRunsOutsideTheProject: the timed runs (and the warm-up) leave
// the project alone: a temp working folder, temp XDG state and config, no
// ISSUE_VIEWER_* variable, so no clilog or telemetry line lands in the
// project or the machine's state.
func TestCLIFamilyRunsOutsideTheProject(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "issue-cli")
	standin.Write(t, bin, cliStandIn)
	record := filepath.Join(t.TempDir(), "record")
	t.Setenv("CLI_RECORD", record)
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "cli/some-issue")
	project := t.TempDir()
	machine := t.TempDir()
	t.Setenv("XDG_STATE_HOME", machine)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(project, "config"))
	t.Chdir(project)
	useCLI(t, bin, nil)
	if _, err := cliFamily(context.Background(), Env{Root: project}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != CLIStartupRuns+1 {
		t.Fatalf("want %d runs (a warm-up and %d timed), got %d:\n%s", CLIStartupRuns+1, CLIStartupRuns, len(lines), data)
	}
	for _, l := range lines {
		f := strings.Split(l, "|")
		// macOS's sh reports $PWD under /private, where the temp folders are.
		norm := func(p string) string { return strings.TrimPrefix(p, "/private") }
		dir, state, config, slug := norm(f[0]), norm(f[1]), norm(f[2]), f[3]
		project, machine := norm(project), norm(machine)
		if strings.HasPrefix(dir, project) || strings.HasPrefix(state, project) || strings.HasPrefix(config, project) {
			t.Errorf("a run inside the project or its state: %s", l)
		}
		if !strings.HasPrefix(dir, filepath.Join(machine, "ai-workflow-engine", "machine", "cli-startup")+"/") {
			t.Errorf("a run outside the machine state's cli-startup folder: %s", l)
		}
		if state == machine || !strings.HasPrefix(state, dir) || !strings.HasPrefix(config, dir) {
			t.Errorf("state and config not in the run's own folder: %s", l)
		}
		if slug != "" {
			t.Errorf("a run kept ISSUE_VIEWER_ISSUE_SLUG: %s", l)
		}
	}
	if _, err := os.Stat(strings.Split(lines[0], "|")[0]); !os.IsNotExist(err) {
		t.Errorf("the run folder is left behind: %v", err)
	}
}

// TestCLIStartupDirTakesAKilledRunsFolder: a folder another process left
// (killed mid-family) goes once it is stale; a fresh one stays.
func TestCLIStartupDirTakesAKilledRunsFolder(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	now := time.Now()
	dir, err := CLIStartupDir(now)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(dir)
	old, fresh := filepath.Join(parent, "999999991"), filepath.Join(parent, "999999992")
	for _, d := range []string{old, fresh} {
		if err := os.MkdirAll(filepath.Join(d, "state"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stale := now.Add(-2 * cliStartupStale)
	if err := os.Chtimes(old, stale, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := CLIStartupDir(now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("a stale run folder stayed: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("a fresh run folder went: %v", err)
	}
}

func TestCLIFamilyWithoutABinaryWarnsAndSkipsBackfill(t *testing.T) {
	useCLI(t, "", errors.New("no issue-cli on PATH"))
	ms, err := cliFamily(context.Background(), Env{})
	if err != nil || len(ms) != 0 {
		t.Errorf("no binary: want no rows and no error, got %v, %v", ms, err)
	}
	if _, err := cliFamily(context.Background(), Env{Backfill: true}); !errors.Is(err, ErrNoPast) {
		t.Errorf("backfill: want ErrNoPast, got %v", err)
	}
}

// TestCLIFamilyTimesNothingInATestBinary: a snapshot a test takes (a
// viewer's, a playtest's) runs no real issue-cli and leaves no run folder.
func TestCLIFamilyTimesNothingInATestBinary(t *testing.T) {
	ms, err := cliFamily(context.Background(), Env{})
	if err != nil || len(ms) != 0 {
		t.Errorf("in a test binary: want no rows and no error, got %v, %v", ms, err)
	}
}

func TestCLIFamilyFailsOnABrokenBinary(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "issue-cli")
	standin.Write(t, bin, "#!/bin/sh\necho boom >&2\nexit 3\n")
	useCLI(t, bin, nil)
	if _, err := cliFamily(context.Background(), Env{}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("want the run's error with its output, got %v", err)
	}
}
