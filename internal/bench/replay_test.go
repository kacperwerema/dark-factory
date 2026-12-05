package bench

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/standin"
)

// replayRepo is a Go module repo for replays: base has Add (wrong) and Sub,
// and a post-checkout hook that must never run in a replay.
type replayRepo struct {
	t      *testing.T
	dir    string
	base   string
	marker string
	// merged is each prebuilt scenario's merged commit (replayScenarios).
	merged map[string]string
}

// replayBase is the replay repo, built once per test binary: base on main,
// and each of replayScenarios on refs of its own.
type replayBase struct {
	dir, base string
	merged    map[string]string
}

var replayFixture shared[replayBase]

const (
	baseCalc = "package calc\n\nfunc Add(a, b int) int { return a - b }\n\nfunc Sub(a, b int) int { return a - b }\n"
	addTest  = "package calc\n\nimport \"testing\"\n\nfunc TestAddAdds(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Fatal(\"2+3\")\n\t}\n}\n"
	fixed    = "package calc\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Sub(a, b int) int { return a - b }\n"
)

// replayScenario is a branch that merged main once: from base, main makes
// one commit (mainFiles), the branch merges it with --no-ff ("merge main"),
// then makes its own commit (msg, files).
type replayScenario struct {
	mainMsg   string
	mainFiles map[string]string
	msg       string
	files     map[string]string
}

// replayScenarios are the prebuilt branches, by name: built in the shared
// fixture's one fast-import, so a test doesn't pay the checkouts, commits
// and merge on its own copy.
var replayScenarios = map[string]replayScenario{
	// The branch merged main, then changed the line main changed.
	"no-replay": {
		mainMsg:   "main edits add",
		mainFiles: map[string]string{"calc.go": "package calc\n\nfunc Add(a, b int) int { return a - b } // main\n\nfunc Sub(a, b int) int { return a - b }\n"},
		msg:       "fix add",
		files:     map[string]string{"calc.go": "package calc\n\nfunc Add(a, b int) int { return a + b } // fixed\n\nfunc Sub(a, b int) int { return a - b }\n", "add_test.go": addTest},
	},
	// The hidden test calls Mul, which came from main after base.
	"needs-main": {
		mainMsg:   "main adds mul",
		mainFiles: map[string]string{"mul.go": "package calc\n\nfunc Mul(a, b int) int { return a * b }\n"},
		msg:       "fix add, test mul",
		files:     map[string]string{"calc.go": fixed, "mul_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestMulAndAdd(t *testing.T) {\n\tif Mul(2, 3) != 6 || Add(1, 1) != 2 {\n\t\tt.Fatal(\"mul\")\n\t}\n}\n"},
	},
}

func buildReplayBase(dir string) (replayBase, error) {
	var b fxb
	rb := replayBase{dir: filepath.Join(dir, "repo"), merged: map[string]string{}}
	b.git(dir, "init", "-q", "-b", "main", rb.dir)
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	var s fastImport
	base := s.commit(fiCommit{ref: "refs/heads/main", at: at, msg: "base", files: map[string]string{
		"go.mod":  "module example.com/calc\n\ngo 1.21\n",
		"calc.go": baseCalc,
	}})
	names := make([]string, 0, len(replayScenarios))
	for name := range replayScenarios {
		names = append(names, name)
	}
	sort.Strings(names)
	tips := map[string]int{}
	for _, name := range names {
		sc := replayScenarios[name]
		mainRef, work := "refs/heads/"+name+"/main", "refs/heads/"+name+"/work"
		onMain := s.commit(fiCommit{ref: mainRef, at: at.Add(time.Minute), msg: sc.mainMsg, from: base, files: sc.mainFiles})
		// --no-ff of main into a branch still at base: main's tree.
		s.commit(fiCommit{ref: work, at: at.Add(2 * time.Minute), msg: "merge main", from: base, merge: onMain, files: sc.mainFiles})
		tips[name] = s.commit(fiCommit{ref: work, at: at.Add(3 * time.Minute), msg: sc.msg, files: sc.files})
	}
	sha := b.fastImport(rb.dir, &s)
	rb.base = sha[base]
	for name, m := range tips {
		rb.merged[name] = sha[m]
	}
	return rb, b.err
}

func newReplayRepo(t *testing.T) *replayRepo {
	t.Helper()
	base := replayFixture.get(t, buildReplayBase)
	r := &replayRepo{t: t, dir: filepath.Join(t.TempDir(), "repo"), base: base.base, merged: base.merged}
	r.marker = filepath.Join(t.TempDir(), "hook-ran")
	copyTree(t, base.dir, r.dir)
	hook := filepath.Join(r.dir, ".git", "hooks", "post-checkout")
	standin.Write(t, hook, "touch "+r.marker+"\n")
	return r
}

func (r *replayRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = gitEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *replayRepo) put(rel, data string) {
	r.t.Helper()
	p := filepath.Join(r.dir, rel)
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *replayRepo) commit(msg string, files map[string]string) string {
	r.t.Helper()
	for f, d := range files {
		r.put(f, d)
	}
	r.git("add", "-A")
	r.git("commit", "-qm", msg)
	return r.git("rev-parse", "HEAD")
}

// replay runs Replay over base..merged with the range's hidden files and
// tests, and checks it left no worktree, folder or hook run behind.
func (r *replayRepo) replay(merged string, env ReplayEnv) ReplayResult {
	r.t.Helper()
	return r.replayIn(merged, env, r.t.TempDir())
}

// replayIn is replay with tmp as the replay's temp root.
func (r *replayRepo) replayIn(merged string, env ReplayEnv, tmp string) ReplayResult {
	r.t.Helper()
	rng, err := RangeOf(r.dir, r.base, merged)
	if err != nil {
		r.t.Fatal(err)
	}
	hidden := HiddenFiles(r.dir, rng)
	tests := HiddenTests(r.dir, rng, hidden)
	env.TmpRoot = tmp
	_ = os.Remove(r.marker) // the fixture's own checkouts ran it
	res := Replay(context.Background(), r.dir, rng, hidden, tests, env)
	r.leftNothing(tmp)
	return res
}

func (r *replayRepo) leftNothing(tmp string) {
	r.t.Helper()
	if wts := r.git("worktree", "list", "--porcelain"); strings.Count(wts, "worktree ") != 1 {
		r.t.Errorf("a replay left a worktree behind:\n%s", wts)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		r.t.Errorf("a replay left %d entries in its temp root", len(left))
	}
	if _, err := os.Stat(r.marker); err == nil {
		r.t.Errorf("a replay ran the repo's post-checkout hook")
	}
	if st := r.git("status", "--porcelain"); st != "" {
		r.t.Errorf("a replay changed the repo's checkout:\n%s", st)
	}
}

// TestReplaySolvable: the fix's hidden test fails on base and passes with
// the branch's commit. The hidden test also makes a folder in its temp dir
// and writes that dir down: the replay gives its go test a TMPDIR inside its
// own folder, so the folder goes with the replay (leftNothing).
func TestReplaySolvable(t *testing.T) {
	parallel(t)
	r := newReplayRepo(t)
	seen := filepath.Join(t.TempDir(), "tmpdir")
	leaky := "package calc\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestAddAdds(t *testing.T) {\n\tif _, err := os.MkdirTemp(\"\", \"left-behind-\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif err := os.WriteFile(" + strconv.Quote(seen) + ", []byte(os.TempDir()), 0o644); err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif Add(2, 3) != 5 {\n\t\tt.Fatal(\"2+3\")\n\t}\n}\n"
	merged := r.commit("fix add", map[string]string{"calc.go": fixed, "add_test.go": leaky})
	tmp := t.TempDir()
	res := r.replayIn(merged, ReplayEnv{}, tmp)
	if res.Verdict != ReplaySolvable || !strings.Contains(res.Why, "1 hidden tests fail on base and pass with its 1 own commits") {
		t.Errorf("replay = %+v, want solvable", res)
	}
	got, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("the hidden test never wrote its temp dir: %v", err)
	}
	if !strings.HasPrefix(string(got), tmp+string(filepath.Separator)) {
		t.Errorf("the replayed tests' TMPDIR = %s, want one inside the replay's folder under %s", got, tmp)
	}
}

func TestReplayTestsPassOnBase(t *testing.T) {
	parallel(t)
	r := newReplayRepo(t)
	merged := r.commit("sub test", map[string]string{"sub_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestSubOK(t *testing.T) {\n\tif Sub(3, 2) != 1 {\n\t\tt.Fatal(\"3-2\")\n\t}\n}\n"})
	res := r.replay(merged, ReplayEnv{})
	if res.Verdict != ReplayPassOnBase || !strings.Contains(res.Why, "all 1 hidden tests pass on base") {
		t.Errorf("replay = %+v, want tests pass on base", res)
	}
}

// TestReplayDoesNotReplay: the branch merged main, then changed the line
// main changed; its own commit doesn't apply on base (replayScenarios).
func TestReplayDoesNotReplay(t *testing.T) {
	parallel(t)
	r := newReplayRepo(t)
	res := r.replay(r.merged["no-replay"], ReplayEnv{})
	if res.Verdict != ReplayNoReplay || !strings.Contains(res.Why, "(fix add) does not apply on base") || !strings.Contains(res.Why, "conflicts in calc.go") {
		t.Errorf("replay = %+v, want doesn't replay", res)
	}
}

// TestReplayNeedsLaterMain: the hidden test calls Mul, which came from
// main after base (replayScenarios).
func TestReplayNeedsLaterMain(t *testing.T) {
	parallel(t)
	r := newReplayRepo(t)
	res := r.replay(r.merged["needs-main"], ReplayEnv{})
	if res.Verdict != ReplayNeedsMain || !strings.Contains(res.Why, "TestMulAndAdd fail on base + its own commits") || !strings.Contains(res.Why, "main merged in 1 files") {
		t.Errorf("replay = %+v, want needs later main", res)
	}
}

func TestReplayStopsWhenMemoryIsBlocked(t *testing.T) {
	standinParallel(t) // its GoTest is a stand-in: no go test runs
	r := newReplayRepo(t)
	merged := r.commit("fix add", map[string]string{"calc.go": fixed, "add_test.go": addTest})
	ran := false
	res := r.replay(merged, ReplayEnv{
		MemGuard: func() (bool, string) { return true, "BLOCKED: memory used 80%" },
		GoTest:   func(context.Context, string, Task) map[string]bool { ran = true; return nil },
	})
	if res.Verdict != ReplayNotChecked || !strings.Contains(res.Why, "memory before the base run: BLOCKED") || ran {
		t.Errorf("replay = %+v (go test ran: %v), want not checked for memory", res, ran)
	}
}
