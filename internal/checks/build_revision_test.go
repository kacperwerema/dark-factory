package checks

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/timing"
)

// revisionRepo is a git checkout of a small Go module with a build of it at
// ./issue-cli. dirty leaves an uncommitted edit in the tree the build is
// made from.
type revisionRepo struct {
	t     *testing.T
	root  string
	build string
}

func newRevisionRepo(t *testing.T, dirty bool, flags ...string) *revisionRepo {
	t.Helper()
	if testing.Short() {
		t.Skip("-short: builds a Go module")
	}
	r := &revisionRepo{t: t, root: t.TempDir()}
	r.build = filepath.Join(r.root, "issue-cli")
	r.write("go.mod", "module example.com/m\n\ngo 1.24\n")
	r.write(".gitignore", "/issue-cli\n")
	r.write("cmd/issue-cli/main.go", "package main\n\nimport (\n\t_ \"embed\"\n\n\t_ \"example.com/m/internal/pkg\"\n)\n\n//go:embed notes.md\nvar notes string\n\nfunc main() { println(notes) }\n")
	r.write("cmd/issue-cli/notes.md", "one\n")
	r.write("internal/pkg/pkg.go", "package pkg\n")
	r.write("internal/pkg/extra.go", "package pkg\n\nconst extra = 1\n")
	gitRun(t, r.root, "init", "-q")
	gitRun(t, r.root, "config", "maintenance.auto", "false")
	gitRun(t, r.root, "config", "gc.auto", "0")
	gitRun(t, r.root, "config", "user.email", "t@example.com")
	gitRun(t, r.root, "config", "user.name", "t")
	r.commit("first")
	if dirty {
		r.write("internal/pkg/pkg.go", "package pkg\n\nconst a = 1\n")
	}
	r.rebuild(flags...)
	return r
}

// rebuild builds ./issue-cli from the tree as it is.
func (r *revisionRepo) rebuild(flags ...string) {
	r.t.Helper()
	args := append([]string{"build"}, flags...)
	cmd := exec.Command("go", append(args, "-o", r.build, "./cmd/issue-cli")...)
	cmd.Dir = r.root
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("go build: %v\n%s", err, out)
	}
}

func (r *revisionRepo) write(rel, body string) {
	r.t.Helper()
	path := filepath.Join(r.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// at dates a file, so a test's order of events never rests on the clock.
func (r *revisionRepo) at(rel string, when time.Time) {
	r.t.Helper()
	if err := os.Chtimes(filepath.Join(r.root, filepath.FromSlash(rel)), when, when); err != nil {
		r.t.Fatal(err)
	}
}

// commit dates the commit an hour ahead: later than any build.
func (r *revisionRepo) commit(msg string) {
	r.t.Helper()
	r.t.Setenv("GIT_COMMITTER_DATE", time.Now().Add(time.Hour).Format(time.RFC3339))
	gitRun(r.t, r.root, "add", "-A")
	gitRun(r.t, r.root, "commit", "-q", "-m", msg)
}

func (r *revisionRepo) stale(want string, except ...string) {
	r.t.Helper()
	s, err := BuildStale(r.root, r.build, except...)
	if err != nil {
		r.t.Fatal(err)
	}
	if got := ""; s != nil {
		got = s.What
		if got != want {
			r.t.Errorf("stale by %q, want %q", got, want)
		}
	} else if want != "" {
		r.t.Errorf("not stale, want %q", want)
	}
}

func TestBuildStaleCleanRevision(t *testing.T) {
	future := time.Now().Add(2 * time.Hour)
	pkg := filepath.FromSlash("internal/pkg/pkg.go")
	tests := []struct {
		name   string
		change func(r *revisionRepo)
		want   string
		except []string
	}{
		{"nothing", func(r *revisionRepo) {}, "", nil},
		{"a touch", func(r *revisionRepo) { r.at("internal/pkg/pkg.go", future) }, "", nil},
		{"a commit of a test and docs", func(r *revisionRepo) {
			r.write("internal/pkg/pkg_test.go", "package pkg\n")
			r.write("docs/a.md", "a\n")
			r.commit("tests")
		}, "", nil},
		{"an edit put back", func(r *revisionRepo) {
			r.write("internal/pkg/pkg.go", "package pkg\n\nconst a = 1\n")
			r.commit("edit")
			r.write("internal/pkg/pkg.go", "package pkg\n")
			r.commit("revert")
		}, "", nil},
		{"an uncommitted edit with an old mtime", func(r *revisionRepo) {
			r.write("internal/pkg/pkg.go", "package pkg\n\nconst a = 1\n")
			r.at("internal/pkg/pkg.go", time.Unix(1000, 0))
		}, pkg, nil},
		{"a committed edit with an old mtime", func(r *revisionRepo) {
			r.write("internal/pkg/pkg.go", "package pkg\n\nconst a = 1\n")
			r.commit("edit")
			r.at("internal/pkg/pkg.go", time.Unix(1000, 0))
		}, pkg, nil},
		{"an untracked file", func(r *revisionRepo) { r.write("internal/pkg/new.go", "package pkg\n") }, filepath.FromSlash("internal/pkg/new.go"), nil},
		{"an embedded file", func(r *revisionRepo) { r.write("cmd/issue-cli/notes.md", "two\n") }, filepath.FromSlash("cmd/issue-cli/notes.md"), nil},
		{"an embedded file left out", func(r *revisionRepo) { r.write("cmd/issue-cli/notes.md", "two\n") }, "", []string{"cmd/issue-cli/notes.md"}},
		{"a deletion", func(r *revisionRepo) { _ = os.Remove(filepath.Join(r.root, "internal", "pkg", "extra.go")) }, filepath.FromSlash("internal/pkg/extra.go"), nil},
		{"a committed deletion", func(r *revisionRepo) {
			_ = os.Remove(filepath.Join(r.root, "internal", "pkg", "extra.go"))
			r.commit("delete")
		}, filepath.FromSlash("internal/pkg/extra.go"), nil},
	}
	// One build for every case: each puts the tree back at its commit.
	shared := newRevisionRepo(t, false)
	rev := cleanRevision(shared.build)
	if rev == "" {
		t.Fatal("the build records no clean revision")
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gitRun(t, shared.root, "reset", "-q", "--hard", rev)
			gitRun(t, shared.root, "clean", "-fdq")
			r := &revisionRepo{t: t, root: shared.root, build: shared.build}
			tt.change(r)
			r.stale(tt.want, tt.except...)
		})
	}
}

// A build made from uncommitted code holds it after the commit; an edit after
// the build, or a commit that deletes a file, does not.
func TestBuildStaleDirtyBuild(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	r := newRevisionRepo(t, true)
	if cleanRevision(r.build) != "" {
		t.Fatal("a dirty build gave a clean revision")
	}
	for _, rel := range []string{"cmd/issue-cli/main.go", "cmd/issue-cli/notes.md", "internal/pkg/pkg.go", "internal/pkg/extra.go"} {
		r.at(rel, past)
	}
	r.stale("")
	r.commit("the edit the build holds")
	r.stale("")

	r.at("internal/pkg/pkg.go", time.Now().Add(2*time.Hour))
	r.stale(filepath.FromSlash("internal/pkg/pkg.go"))
	r.at("internal/pkg/pkg.go", past)

	// A merge writes the file it changes.
	gitRun(t, r.root, "checkout", "-q", "-b", "side")
	r.write("internal/pkg/extra.go", "package pkg\n\nconst extra = 2\n")
	r.commit("side")
	gitRun(t, r.root, "checkout", "-q", "-")
	r.at("internal/pkg/extra.go", past)
	r.stale("")
	gitRun(t, r.root, "merge", "-q", "--no-ff", "-m", "merge", "side")
	r.at("internal/pkg/pkg.go", past)
	r.stale(filepath.FromSlash("internal/pkg/extra.go"))

	if err := os.Remove(filepath.Join(r.root, "internal", "pkg", "extra.go")); err != nil {
		t.Fatal(err)
	}
	r.commit("delete")
	s, err := BuildStale(r.root, r.build)
	if err != nil || s == nil || s.What[:7] != "commit " {
		t.Fatalf("a deletion after the build: %+v, %v", s, err)
	}
}

// A commit that deletes only test files is no change to the code.
func TestBuildStaleDeletedTests(t *testing.T) {
	r := newRevisionRepo(t, true)
	past := time.Now().Add(-time.Hour)
	r.write("internal/pkg/a_test.go", "package pkg\n")
	r.write("internal/pkg/testdata/a.txt", "a\n")
	for _, rel := range []string{"cmd/issue-cli/main.go", "cmd/issue-cli/notes.md", "internal/pkg/pkg.go", "internal/pkg/extra.go"} {
		r.at(rel, past)
	}
	r.commit("tests")
	for _, rel := range []string{"a_test.go", "testdata/a.txt"} {
		if err := os.Remove(filepath.Join(r.root, "internal", "pkg", rel)); err != nil {
			t.Fatal(err)
		}
	}
	r.commit("delete the tests")
	r.stale("")
}

// Without a revision the checkout has, the files' mtimes decide.
func TestBuildStaleNoRevision(t *testing.T) {
	r := newRevisionRepo(t, false, "-buildvcs=false")
	r.at("internal/pkg/pkg.go", time.Now().Add(2*time.Hour))
	r.stale(filepath.FromSlash("internal/pkg/pkg.go"))

	r = newRevisionRepo(t, false)
	// Another history: the build's revision is in no commit here.
	if err := os.RemoveAll(filepath.Join(r.root, ".git")); err != nil {
		t.Fatal(err)
	}
	gitRun(t, r.root, "init", "-q")
	gitRun(t, r.root, "config", "user.email", "t@example.com")
	gitRun(t, r.root, "config", "user.name", "t")
	r.commit("other")
	r.at("internal/pkg/pkg.go", time.Now().Add(2*time.Hour))
	r.stale(filepath.FromSlash("internal/pkg/pkg.go"))
}

// A current clean build, the usual branch build on every issue-cli call, is
// told apart by git alone: the tree is walked only when git names a changed
// file that may be in the build. A changed test file never walks it.
func TestBuildStaleCurrentBuildSkipsTheWalk(t *testing.T) {
	r := newRevisionRepo(t, false)
	walks := func(want int64, wantStale string) {
		t.Helper()
		before := buildWalks.Load()
		r.stale(wantStale)
		if got := buildWalks.Load() - before; got != want {
			t.Errorf("BuildStale walked the tree %d times, want %d", got, want)
		}
	}
	walks(0, "")
	r.write("internal/pkg/pkg_test.go", "package pkg\n")
	walks(0, "")
	r.write("internal/pkg/pkg.go", "package pkg\n\nconst a = 1\n")
	walks(1, filepath.FromSlash("internal/pkg/pkg.go"))
}

// stalePackages is how many packages the timing check's tree holds: enough
// that the walk (go/build reads each package) outweighs git's two calls, as
// on this repo (~1500 files: walk 80-250 ms, git ~25 ms).
const stalePackages = 400

// A current clean build costs less than the walk alone; before cd0eabd9's
// follow-up it cost the walk plus git.
func TestBuildStaleCurrentBuildBeatsTheWalk(t *testing.T) {
	r := newRevisionRepo(t, false)
	for i := range stalePackages {
		for _, f := range []string{"a.go", "b.go", "c.go"} {
			r.write(fmt.Sprintf("internal/p%03d/%s", i, f), fmt.Sprintf("package p%03d\n\nimport \"strings\"\n\nvar _ = strings.ToUpper\n", i))
		}
	}
	r.commit("packages")
	// The build's revision is the first commit: the packages are not in it,
	// so rebuild from the commit that has them.
	r.rebuild()
	if cleanRevision(r.build) == "" {
		t.Fatal("the build records no clean revision")
	}
	r.stale("")
	op := timing.Timed(func() {
		if s, err := BuildStale(r.root, r.build); err != nil || s != nil {
			t.Fatalf("current build: %+v, %v", s, err)
		}
	})
	base := timing.Timed(func() {
		if _, err := buildFiles(r.root, nil); err != nil {
			t.Fatal(err)
		}
	})
	// No absolute limit: the saving is relative to the walk. Slack 1: the
	// baseline is the work the old code did on top of git, which load slows
	// alike, and any ratio under 1 fails the old code (walk + git).
	check := timing.Check{Ratio: staleVsWalk, Slack: 1}
	if res := check.Run(op, base).SkipSaturated(t); res.Slow {
		t.Error(res.String())
	}
	// The check bites: the old code's work, the walk before git, fails it.
	old := timing.Timed(func() {
		if _, err := buildFiles(r.root, nil); err != nil {
			t.Fatal(err)
		}
		if s, err := BuildStale(r.root, r.build); err != nil || s != nil {
			t.Fatalf("current build: %+v, %v", s, err)
		}
	})
	// Missed, not Slow: past 4× the cores a slow result is Skipped. A pass
	// on a saturated run proves nothing (docs/testing.md#timing-self-checks):
	// the old code passed at 0.8× at load 73 on 14 cores.
	switch self := check.Run(old, base); {
	case self.Missed():
	case self.Saturated:
		t.Skip("the walk plus git passed on a saturated run:", self.String())
	default:
		t.Errorf("the walk plus git passed the check: %s", self.String())
	}
}

// staleVsWalk is how much of the walk alone a current build's check may take.
const staleVsWalk = 0.8
