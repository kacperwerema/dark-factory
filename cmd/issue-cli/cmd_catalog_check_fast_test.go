package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/health"
	"github.com/kacperwerema/dark-factory/internal/testbin"
	"github.com/kacperwerema/dark-factory/internal/timing"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

// catalogCheckOutput runs catalog-check in dir and returns its output and
// whether it passed.
func catalogCheckOutput(t *testing.T, dir string) (string, bool) {
	t.Helper()
	chdir(t, dir)
	ctx, stdout, _ := newTestContext(&tracker.Project{Name: "t", IssueDir: dir}, false)
	err := runCatalogCheck(ctx, nil)
	return stdout.String(), err == nil
}

// The verdict of the three common cases, whole, as the check printed it
// before the no-change case stopped parsing the catalog: a branch with no
// change of its own, one changing an entry's source with a Catalog: n/a
// line, and one changing it without.
func TestCatalogCheckGoldenOutput(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, dir string)
		ok     bool
		want   string
	}{
		{"no change", func(*testing.T, string) {}, true,
			"catalog-check ok: this branch changes no catalog feature's sources and no bundled template\n"},
		{"change with a trailer", func(t *testing.T, dir string) {
			writeCatalogFile(t, dir, "internal/health/score.go", "package health\n\nconst x = 1\n")
			catalogRepoGit(t, dir, "commit", "-q", "-am", "change health\n\nCatalog: n/a health-tuning only a constant")
		}, true,
			"✓ catalog health-tuning: marked n/a: only a constant\n" +
				"catalog-check ok: 1 entries and 0 templates touched, all bumped, already at the next release or marked n/a\n"},
		{"change without a trailer", func(t *testing.T, dir string) {
			writeCatalogFile(t, dir, "internal/health/score.go", "package health\n\nconst x = 1\n")
			catalogRepoGit(t, dir, "commit", "-q", "-am", "change health")
		}, false,
			"✗ catalog health-tuning: needs a bump or an n/a (changes internal/health/score.go (matches internal/health/**))\n" +
				"\n" +
				"✗ catalog: this branch changes internal/health/score.go (matches internal/health/**)\n" +
				"    entry health-tuning is v0.53.0; the next release is v0.54.0 (last: v0.53.0 in cmd/issue-cli/CHANGELOG.md)\n" +
				"    → if what projects adopt changed: issue-cli workflow catalog-bump health-tuning (sets version: v0.54.0 and the bundled template stamps with it), then update its what/snippet\n" +
				"    → if not (refactor, fix): its id goes in the one n/a line at the end\n" +
				"\n" +
				"catalog-check failed: 1 of 1 entries and 0 of 0 templates need a bump or an n/a; 0 Catalog: lines mark nothing; 0 catalog problems\n" +
				"\n" +
				"→ if none of them changed what projects adopt (refactor, fix), paste this one line into a commit message, or record it now (issue-cli workflow catalog-na <ids> <why>: it counts at once, and the hook adds it to your next commit):\n" +
				"    Catalog: n/a health-tuning <why>\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := catalogRepo(t)
			catalogRepoGit(t, dir, "checkout", "-q", "-b", "work/x")
			c.change(t, dir)
			got, ok := catalogCheckOutput(t, dir)
			if got != c.want || ok != c.ok {
				t.Errorf("passed %v, want %v; output:\n%s\nwant:\n%s", ok, c.ok, got, c.want)
			}
		})
	}
}

// A branch with no change of its own and no Catalog: line ends before the
// catalog is parsed: a catalog that doesn't parse (on main already) doesn't
// stop it. Any change of its own, or a Catalog: line, reads the catalog.
func TestCatalogCheckWithNoChangeSkipsTheCatalog(t *testing.T) {
	dir := catalogRepo(t)
	writeCatalogFile(t, dir, workflowupgrade.CatalogPath+"/unparsed.yaml", "id: not-its-file-name\n")
	catalogRepoGit(t, dir, "add", "-A")
	catalogRepoGit(t, dir, "commit", "-q", "-m", "a catalog that doesn't parse")
	catalogRepoGit(t, dir, "checkout", "-q", "-b", "work/x")
	if got, ok := catalogCheckOutput(t, dir); !ok || !strings.Contains(got, "catalog-check ok: this branch changes no catalog feature's sources") {
		t.Errorf("no change: passed %v:\n%s", ok, got)
	}

	catalogRepoGit(t, dir, "commit", "-q", "--allow-empty", "-m", "note\n\nCatalog: n/a health-tuning nothing")
	chdir(t, dir)
	ctx, stdout, _ := newTestContext(&tracker.Project{Name: "t", IssueDir: dir}, false)
	if err := runCatalogCheck(ctx, nil); err == nil || !strings.Contains(err.Error(), "not-its-file-name") {
		t.Errorf("a Catalog: line didn't read the catalog: %v\n%s", err, stdout.String())
	}
}

// catalogNoChangeLimit is AC3's limit for a branch with no change of its
// own; catalogNoChangeRatio how many version calls of the same binary it
// may take on a loaded machine (it runs about six git commands; version
// none).
const (
	catalogNoChangeLimit = 250 * time.Millisecond
	catalogNoChangeRatio = 12
)

// The no-change case runs the built binary under 250 ms, or within
// catalogNoChangeRatio× version timed beside it, in a checkout holding
// the real catalog and 3,000 files: before the early exit it matched every
// entry's sources against every file and parsed each snippet once per
// workflow key (530-660 ms in the dark-factory checkout, 82 ms for
// version).
func TestCatalogCheckNoChangeIsFast(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: writes 3,000 files")
	}
	bin := testbin.Path(t, "./cmd/issue-cli")
	dir := catalogRepo(t)
	src := filepath.Join("templates", "workflow-features")
	names, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(src, n.Name()))
		if err != nil {
			t.Fatal(err)
		}
		writeCatalogFile(t, dir, workflowupgrade.CatalogPath+"/"+n.Name(), string(data))
	}
	for i := 0; i < 3000; i++ {
		p := filepath.Join(dir, "internal", fmt.Sprintf("pkg%d", i%60), fmt.Sprintf("file%d.go", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	catalogRepoGit(t, dir, "add", "-A")
	catalogRepoGit(t, dir, "commit", "-q", "-m", "a big checkout")
	catalogRepoGit(t, dir, "checkout", "-q", "-b", "work/x")

	env := health.CLIStartupEnv(os.Environ(), t.TempDir())
	call := func(args ...string) time.Duration {
		cmd := exec.Command(bin, args...)
		cmd.Dir, cmd.Env = dir, env
		start := time.Now()
		out, err := cmd.CombinedOutput()
		d := time.Since(start)
		if err != nil {
			t.Fatalf("issue-cli %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		if args[0] == "workflow" && !strings.Contains(string(out), "catalog-check ok: this branch changes no catalog feature's sources") {
			t.Fatalf("catalog-check:\n%s", out)
		}
		return d
	}
	// The first exec of a new build waits on macOS's first-exec check.
	call("version")
	check := func() time.Duration { return call("workflow", "catalog-check") }
	version := func() time.Duration { return call("version") }
	r := timing.Check{Limit: catalogNoChangeLimit, Ratio: catalogNoChangeRatio}.Run(check, version)
	r.SkipSaturated(t)
	if r.Slow {
		t.Errorf("catalog-check with no change: %s (baseline: version)", r)
	}
	t.Logf("catalog-check with no change: %s", r)
}
