package viewer

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// guardTestName is a repo-wide guard test by its name: one that reads the
// whole repo and fails on a branch that adds a command, a rule or a doc number
// without its docs line. make guard-check runs these before the full suite.
// A test with any other name is one by what it does (walksTheRepo).
var guardTestName = regexp.MustCompile(`^(TestEvery\w*|Test\w*ListedInDocs|TestDocNumbers\w*)$`)

// A test walks the repo when its body, or a helper of its package that it
// calls, walks a tree or lists git's files, and one of them names the repo
// root or a top folder under it.
var (
	treeWalk  = regexp.MustCompile(`filepath\.Walk(Dir)?\(|"ls-files"`)
	rootNamed = regexp.MustCompile(`"\.\.",\s*"\.\."|"\.\./\.\.(/(cmd|internal|docs|scripts|tools|workflows)[^"]*)?"|repoPath\(\)|\brepoRoot\b`)
	callName  = regexp.MustCompile(`\b([A-Za-z_]\w*)\(`)
	// notAGuard, in a test's doc comment or body, says why a test that walks
	// the repo is left to the suite: "not a guard test: <why>".
	notAGuard = regexp.MustCompile(`// not a guard test: \S`)
)

// walksTheRepo says whether the test funcs[name] is a guard test by what it
// does. repoPath, the path helper, is not followed: naming a file isn't a walk.
func walksTheRepo(funcs map[string]string, name string) bool {
	src := funcs[name]
	if notAGuard.MatchString(src) {
		return false
	}
	bodies := []string{src}
	for _, m := range callName.FindAllStringSubmatch(src, -1) {
		helper := m[1]
		if h, ok := funcs[helper]; ok && helper != name && helper != "repoPath" && !strings.HasPrefix(helper, "Test") {
			bodies = append(bodies, h)
		}
	}
	walks, root := false, false
	for _, b := range bodies {
		walks = walks || treeWalk.MatchString(b)
		root = root || rootNamed.MatchString(b)
	}
	return walks && root
}

// testFunc is a top-level test func in a _test.go file; anyFunc is any
// top-level func with its doc comment and body.
var (
	testFunc = regexp.MustCompile(`(?m)^func (Test\w+)\(t \*testing\.T\)`)
	anyFunc  = regexp.MustCompile(`(?ms)^((?://[^\n]*\n)*)func (\w+)\(.*?^}\n`)
)

// The guard-check step's list (scripts/guard-tests.txt) names every guard
// test by its package, and names only tests that exist: a renamed test would
// leave go test -run matching nothing, which passes.
func TestGuardCheckListsEveryGuardTest(t *testing.T) {
	t.Parallel()
	listed, err := readGuardList(repoPath("scripts", "guard-tests.txt"))
	if err != nil {
		t.Fatal(err)
	}
	found := repoTestFuncs(t)

	for line := range listed {
		pkg, name, _ := strings.Cut(line, " ")
		if !found[pkg].tests[name] {
			t.Errorf("scripts/guard-tests.txt lists %q, but %s has no func %s: guard-check would pass on nothing; fix or drop the line", line, pkg, name)
		}
	}
	var missing []string
	for pkg, p := range found {
		for name := range p.tests {
			if !listed[pkg+" "+name] && (guardTestName.MatchString(name) || walksTheRepo(p.funcs, name)) {
				missing = append(missing, pkg+" "+name)
			}
		}
	}
	sort.Strings(missing)
	for _, line := range missing {
		t.Errorf("guard test missing from scripts/guard-tests.txt: add the line %q and a row in docs/testing.md's Guard tests table, so make guard-check runs it on its own (a test that only walks the repo: say why not in a // not a guard test: comment)", line)
	}
}

// A guard test is found by what it does under any name: TestNoStatusNameLiterals
// and the one-source tests ran in the full suite only, joined to no name form.
func TestGuardCheckFindsARepoWalkUnderAnyName(t *testing.T) {
	funcs := map[string]string{
		"TestNoX":       "func TestNoX(t *testing.T) {\n\troot := filepath.Join(\"..\", \"..\")\n\tfilepath.WalkDir(root, fn)\n}\n",
		"TestOneX":      "func TestOneX(t *testing.T) {\n\tfor _, f := range files(t, \"../..\") {\n\t}\n}\n",
		"TestTracked":   "func TestTracked(t *testing.T) {\n\tcmd := exec.Command(\"git\", \"ls-files\")\n\tcmd.Dir = repoRoot\n}\n",
		"TestTempWalk":  "func TestTempWalk(t *testing.T) {\n\tfilepath.WalkDir(t.TempDir(), fn)\n}\n",
		"TestReadsOne":  "func TestReadsOne(t *testing.T) {\n\tos.ReadFile(repoPath(\"workflow.yaml\"))\n}\n",
		"TestLeftAlone": "// not a guard test: make link-check runs it\nfunc TestLeftAlone(t *testing.T) {\n\tfilepath.WalkDir(\"../..\", fn)\n}\n",
		"files":         "func files(t *testing.T, root string) []string {\n\tfilepath.WalkDir(root, fn)\n}\n",
		"repoPath":      "func repoPath(parts ...string) string {\n\treturn filepath.Join(repoRoot)\n}\n",
	}
	for name, want := range map[string]bool{
		"TestNoX": true, "TestOneX": true, "TestTracked": true,
		"TestTempWalk": false, "TestReadsOne": false, "TestLeftAlone": false,
	} {
		if got := walksTheRepo(funcs, name); got != want {
			t.Errorf("walksTheRepo(%s) = %v, want %v", name, got, want)
		}
	}
}

// readGuardList reads the `<package> <TestName>` lines, skipping comments and
// blank lines.
func readGuardList(path string) (map[string]bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		out[strings.Join(strings.Fields(l), " ")] = true
	}
	return out, nil
}

// Two branches that each add a line at the same place in
// scripts/guard-tests.txt merge without a conflict, under the repo's own
// .gitattributes, and the list then holds both: its order means nothing to
// the readers (guard-check.sh and the Makefile sort -u it, readGuardList is a
// set).
func TestGuardListMergesByUnion(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	attrs, err := os.ReadFile(repoPath(".gitattributes"))
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.ReadFile(repoPath("scripts", "guard-tests.txt"))
	if err != nil {
		t.Fatal(err)
	}
	const at = "./cmd/issue-cli TestMainBranchResolvedOnce\n"
	if !strings.Contains(string(base), at) {
		t.Fatalf("scripts/guard-tests.txt has no line %q to add beside", at)
	}
	dir := t.TempDir()
	list := filepath.Join(dir, "scripts", "guard-tests.txt")
	if err := os.MkdirAll(filepath.Dir(list), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	added := []string{"./cmd/issue-cli TestNewA", "./cmd/issue-cli TestNewB"}

	affectedGit(t, dir, "init", "-q", "-b", "main")
	write(filepath.Join(dir, ".gitattributes"), string(attrs))
	write(list, string(base))
	affectedGit(t, dir, "add", "-A")
	affectedGit(t, dir, "commit", "-q", "-m", "base")
	for i, branch := range []string{"a", "b"} {
		affectedGit(t, dir, "checkout", "-q", "-b", branch, "main")
		write(list, strings.Replace(string(base), at, at+added[i]+"\n", 1))
		affectedGit(t, dir, "commit", "-q", "-am", branch)
	}
	affectedGit(t, dir, "merge", "-q", "-m", "merge a", "a")

	before, err := readGuardList(repoPath("scripts", "guard-tests.txt"))
	if err != nil {
		t.Fatal(err)
	}
	after, err := readGuardList(list)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range added {
		if !after[line] {
			t.Errorf("the merged list lost %q", line)
		}
	}
	if len(after) != len(before)+len(added) {
		t.Errorf("the merged list has %d lines, want the %d it had and the %d added", len(after), len(before), len(added))
	}
}

// pkgTests are a package's test funcs, and the source of every func in its
// _test.go files by name.
type pkgTests struct {
	tests map[string]bool
	funcs map[string]string
}

// repoTestFuncs maps each package (./dir, as go test names it) to its test
// funcs, from every _test.go under the repo root outside hidden folders
// (.git, .worktrees) and testdata.
func repoTestFuncs(t *testing.T) map[string]pkgTests {
	t.Helper()
	root := repoPath()
	out := map[string]pkgTests{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := "./" + filepath.ToSlash(rel)
		if _, ok := out[pkg]; !ok {
			out[pkg] = pkgTests{tests: map[string]bool{}, funcs: map[string]string{}}
		}
		for _, m := range testFunc.FindAllSubmatch(b, -1) {
			out[pkg].tests[string(m[1])] = true
		}
		for _, m := range anyFunc.FindAllSubmatch(b, -1) {
			out[pkg].funcs[string(m[2])] = string(m[0])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// guardRow is one row of docs/testing.md's "Guard tests" table.
type guardRow struct {
	line             int
	name, rule, more string
	cells            int
}

// guardTableRows reads the table's rows: each line starting "| `Test".
func guardTableRows(t *testing.T) []guardRow {
	t.Helper()
	b, err := os.ReadFile(repoPath("docs", "testing.md"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []guardRow
	for i, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(l, "| `Test") {
			continue
		}
		cells := strings.Split(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(l), "|"), "|"), "|")
		r := guardRow{line: i + 1, cells: len(cells), name: strings.Trim(strings.TrimSpace(cells[0]), "`")}
		if len(cells) == 3 {
			r.rule, r.more = strings.TrimSpace(cells[1]), strings.TrimSpace(cells[2])
		}
		rows = append(rows, r)
	}
	return rows
}

// Every guard test has one row in docs/testing.md's "Guard tests" table,
// with its rule and a link to the page that says more: guard-check prints
// that row when the test fails. A row names only a listed test.
func TestGuardTestsTableNamesEveryGuardTest(t *testing.T) {
	listed, err := readGuardList(repoPath("scripts", "guard-tests.txt"))
	if err != nil {
		t.Fatal(err)
	}
	names := nameSet(listed)
	link := regexp.MustCompile(`\]\([^)]+\)`)
	seen := map[string]int{}
	for _, r := range guardTableRows(t) {
		where := fmt.Sprintf("docs/testing.md:%d", r.line)
		switch {
		case r.cells != 3:
			t.Errorf("%s: the Guard tests row for %s has %d cells, want 3 (test, rule, more) and no | inside a cell", where, r.name, r.cells)
		case r.rule == "":
			t.Errorf("%s: the Guard tests row for %s states no rule", where, r.name)
		case !link.MatchString(r.more):
			t.Errorf("%s: the Guard tests row for %s links no page in its More cell: [page](path#anchor)", where, r.name)
		}
		if !names[r.name] {
			t.Errorf("%s: the Guard tests table has a row for %s, which scripts/guard-tests.txt doesn't list: drop the row or list the test", where, r.name)
		}
		if prev, ok := seen[r.name]; ok {
			t.Errorf("%s: a second Guard tests row for %s (the first is line %d)", where, r.name, prev)
		}
		seen[r.name] = r.line
	}
	var missing []string
	for name := range names {
		if _, ok := seen[name]; !ok {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	for _, name := range missing {
		t.Errorf("%s is in scripts/guard-tests.txt but has no row in docs/testing.md's Guard tests table: add | `%s` | <the rule it holds> | [<page>](<path#anchor>) |, which guard-check prints when it fails", name, name)
	}
}

// A stand-in change that forgot its test-cache line: scripts/test-cache.txt
// without internal/viewerstate's line. guard-check goes red on it, and after go
// test's own message names the rule, its row in docs/testing.md and the
// page that says more. The same run on the real list is green and quiet.
func TestGuardCheckNamesTheRuleOfAFailingGuard(t *testing.T) {
	t.Parallel()
	const guard = "TestEveryTestPackageIsInTheCacheList"
	// Read in process what the script reads, so go test's cache sees them.
	for _, p := range [][]string{{"scripts", "guard-check.sh"}, {"tools", "test-shards", "cachelist_test.go"}} {
		if _, err := os.ReadFile(repoPath(p...)); err != nil {
			t.Fatal(err)
		}
	}
	cache, err := os.ReadFile(repoPath("scripts", "test-cache.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var row guardRow
	for _, r := range guardTableRows(t) {
		if r.name == guard {
			row = r
		}
	}
	if row.line == 0 {
		t.Fatalf("docs/testing.md's Guard tests table has no row for %s", guard)
	}
	const drop = "cached ./internal/viewerstate\n"
	if !strings.Contains(string(cache), drop) {
		t.Fatalf("scripts/test-cache.txt has no line %q to leave out", drop)
	}
	dir := t.TempDir()
	list := filepath.Join(dir, "guard-tests.txt")
	standin := filepath.Join(dir, "test-cache.txt")
	if err := os.WriteFile(list, []byte("./tools/test-shards "+guard+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(standin, []byte(strings.Replace(string(cache), drop, "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(extra ...string) (string, error) {
		t.Helper()
		cmd := exec.Command("bash", repoPath("scripts", "guard-check.sh"))
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "GUARD_") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, append([]string{"GUARD_LIST=" + list}, extra...)...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	out, err := run("GUARD_STANDIN_TEST_CACHE=" + standin)
	if err == nil {
		t.Fatalf("guard-check passed on a cache list without internal/viewerstate's line:\n%s", out)
	}
	for _, want := range []string{
		"./internal/viewerstate has tests but no line in scripts/test-cache.txt",
		"guard-check: " + guard + " failed. Rule: " + row.rule,
		fmt.Sprintf("(docs/testing.md:%d; more: docs/testing.md#make-validate)", row.line),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("guard-check's output lacks %q:\n%s", want, out)
		}
	}

	if out, err := run(); err != nil || strings.Contains(out, "guard-check:") {
		t.Errorf("guard-check on the real cache list: err=%v, want green with no rule line:\n%s", err, out)
	}
}
