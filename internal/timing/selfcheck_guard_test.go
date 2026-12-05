package timing

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// A self-check times something that must FAIL its check (the old code, or
// a stand-in made slow through Check.Slowed) to prove the check bites. It
// reads Result.Missed(), not Slow: past OverloadFactor× the cores a result
// slow twice comes back Skipped with Slow false, and !r.Slow reads that as
// a pass (TestBuildStaleCurrentBuildBeatsTheWalk at load 63 on 14 cores).

// selfCheck is one self-check: the function it is in and the name of the
// Result it reads.
type selfCheck struct {
	file, fn, result string
	fails            string // what must fail the check
}

// selfChecks is every timing.Check self-check in the repo.
var selfChecks = []selfCheck{
	{"cmd/issue-cli/startup_budget_test.go", "TestIssueCLIStartupStaysUnderItsBudget", "self", "issue-cli version made 10× slower (Check.Slowed)"},
	{"internal/checks/build_revision_test.go", "TestBuildStaleCurrentBuildBeatsTheWalk", "self", "the old code: the walk before git"},
	{"internal/viewer/status_fast_test.go", "statusSelfCheck", "self", "each warm page made 5× slower (Check.Slowed)"},
}

// listedFn is a function the guard lets through, with why.
type listedFn struct{ file, fn, why string }

// slowReads are negative reads of Slow (!r.Slow) that are no self-check.
var slowReads = []listedFn{
	{"internal/ci/timingrerun_test.go", "TestTimingMarkerIsTimingChecks",
		"wants a Slow result's String, which carries the marker (a Skipped one's has none); its Load stub, 1 on 14 cores, never overloads"},
}

// slowedHelpers call Check.Slowed and hand the stand-ins to a listed
// self-check.
var slowedHelpers = []listedFn{
	{"internal/viewer/status_fast_test.go", "statusRuns", "builds statusSelfCheck's stand-ins (slowBy > 0); with slowBy 0 it times the real pages"},
}

// Every other read of Slow outside this package is a positive check: the
// real operation must pass (if r.Slow { t.Error(r) }), after
// r.SkipSaturated(t), which skips a Skipped result first, so Slow is the
// whole verdict (startup_budget_test.go, show_speed_test.go,
// prove_speed_test.go, cmd_commit_msg_leak_test.go, connectors_test.go and
// the page speed tests in internal/viewer). This package's own tests read
// the fields one by one and are not walked.

const timingImport = "github.com/kacperwerema/dark-factory/internal/timing"

// TestEveryTimingSelfCheckReadsMissed: each listed self-check reads its
// Result through Missed(), never Slow; a negative read of Slow or a
// Check.Slowed call anywhere else is a self-check to list; every list
// entry names a function that exists.
func TestEveryTimingSelfCheckReadsMissed(t *testing.T) {
	root := "../.."
	seen := map[string]bool{}
	var found []string
	n := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "internal/timing/") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		n++
		at, fns, err := selfCheckFindings(rel, src)
		if err != nil {
			return err
		}
		found = append(found, at...)
		for fn := range fns {
			seen[rel+" "+fn] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 50 {
		t.Fatalf("found only %d test files under the module root", n)
	}
	for _, c := range selfChecks {
		if !seen[c.file+" "+c.fn] {
			found = append(found, fmt.Sprintf("selfChecks names %s in %s, which isn't there: update the entry (moved or renamed) or drop it", c.fn, c.file))
		}
	}
	for _, l := range append(append([]listedFn{}, slowReads...), slowedHelpers...) {
		if !seen[l.file+" "+l.fn] {
			found = append(found, fmt.Sprintf("the guard's list names %s in %s, which isn't there: update the entry or drop it", l.fn, l.file))
		}
	}
	sort.Strings(found)
	for _, f := range found {
		t.Error(f)
	}
}

// selfCheckFindings checks one test file at rel (its path from the module
// root) and returns what it found and the functions it holds.
func selfCheckFindings(rel string, src []byte) (found []string, fns map[string]bool, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return nil, nil, err
	}
	fns = map[string]bool{}
	imports := false
	for _, imp := range f.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == timingImport {
			imports = true
		}
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		name := fn.Name.Name
		fns[name] = true
		if !imports {
			continue
		}
		at := func(p token.Pos) string { return fmt.Sprintf("%s:%d", rel, fset.Position(p).Line) }
		listed := func(l []listedFn) bool {
			for _, e := range l {
				if e.file == rel && e.fn == name {
					return true
				}
			}
			return false
		}
		var self *selfCheck
		for i, c := range selfChecks {
			if c.file == rel && c.fn == name {
				self = &selfChecks[i]
			}
		}
		missed := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if self != nil && n.Sel.Name == "Slow" && isIdent(n.X, self.result) {
					found = append(found, fmt.Sprintf("%s: the self-check in %s (%s must fail) reads %s.Slow: read %s.Missed(); past %d× the cores a result slow twice is Skipped with Slow false, and Slow reads it as a pass",
						at(n.Sel.Pos()), name, self.fails, self.result, self.result, OverloadFactor))
				}
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				if self != nil && sel.Sel.Name == "Missed" && isIdent(sel.X, self.result) {
					missed = true
				}
				if sel.Sel.Name == "Slowed" && self == nil && !listed(slowedHelpers) {
					found = append(found, fmt.Sprintf("%s: %s makes a Check.Slowed stand-in: a self-check; read its Result through Missed() and list it in selfChecks (internal/timing/selfcheck_guard_test.go)", at(n.Pos()), name))
				}
			default:
				if p, ok := negativeSlow(n); ok && self == nil && !listed(slowReads) {
					found = append(found, fmt.Sprintf("%s: %s reads a Result's Slow as false: a self-check (the old or made-slow op must fail) reads Missed(), and is listed in selfChecks (internal/timing/selfcheck_guard_test.go); a negative read that is no self-check goes on slowReads with why", at(p), name))
				}
			}
			return true
		})
		if self != nil && !missed {
			found = append(found, fmt.Sprintf("%s: the self-check in %s reads no %s.Missed(): name its Result %s and read it through Missed(), or update selfChecks", at(fn.Pos()), name, self.result, self.result))
		}
	}
	return found, fns, nil
}

// negativeSlow says n reads X.Slow as false: !X.Slow, X.Slow == false or
// X.Slow != true.
func negativeSlow(n ast.Node) (token.Pos, bool) {
	switch n := n.(type) {
	case *ast.UnaryExpr:
		if n.Op == token.NOT && isSlow(n.X) {
			return n.Pos(), true
		}
	case *ast.BinaryExpr:
		for _, pair := range [][2]ast.Expr{{n.X, n.Y}, {n.Y, n.X}} {
			lit, ok := pair[1].(*ast.Ident)
			if !ok || !isSlow(pair[0]) {
				continue
			}
			if n.Op == token.EQL && lit.Name == "false" || n.Op == token.NEQ && lit.Name == "true" {
				return n.Pos(), true
			}
		}
	}
	return 0, false
}

func isSlow(e ast.Expr) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	sel, ok := e.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Slow"
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// The guard catches a self-check that reads Slow, a negative read and a
// Slowed stand-in it doesn't know, and lets positive checks and listed
// self-checks that read Missed through.
func TestSelfCheckGuardShapes(t *testing.T) {
	const listed = "internal/viewer/status_fast_test.go" // statusSelfCheck's file
	for _, tc := range []struct {
		name, file, src string
		want            int
	}{
		{"a positive check", "x/a_test.go", `
func TestA(t *testing.T) {
	r := timing.Check{Limit: time.Second}.Run(op, nil).SkipSaturated(t)
	if r.Slow { t.Error(r) }
}`, 0},
		{"an unlisted negative read", "x/a_test.go", `
func TestA(t *testing.T) {
	if r := c.Run(old, base); !r.Slow { t.Error(r) }
}`, 1},
		{"an unlisted Slow == false", "x/a_test.go", `
func TestA(t *testing.T) {
	if r := c.Run(old, base); r.Slow == false { t.Error(r) }
}`, 1},
		{"an unlisted Slowed stand-in", "x/a_test.go", `
func TestA(t *testing.T) {
	if r := c.Run(c.Slowed(5, op, base)); !r.Missed() { t.Error(r) }
}`, 1},
		{"a listed self-check reading Missed", listed, `
func statusSelfCheck(c timing.Check) string {
	for _, self := range runs(c) {
		switch {
		case self.Missed():
		default:
			return "passed"
		}
	}
	return ""
}`, 0},
		{"a listed self-check switching on Slow", listed, `
func statusSelfCheck(c timing.Check) string {
	for _, self := range runs(c) {
		switch {
		case self.Slow:
		case self.Missed():
		default:
			return "passed"
		}
	}
	return ""
}`, 1},
		{"a listed self-check reading Slow alone", listed, `
func statusSelfCheck(c timing.Check) string {
	for _, self := range runs(c) {
		if !self.Slow { return "passed" }
	}
	return ""
}`, 2},
		{"a file without the timing import", "x/a_test.go", `-
func TestA(t *testing.T) {
	if !r.Slow { t.Error(r) }
}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package x\n\nimport \"" + timingImport + "\"\n\nvar _ = timing.Of\n" + tc.src
			if strings.HasPrefix(tc.src, "-") {
				src = "package x\n" + tc.src[1:]
			}
			got, _, err := selfCheckFindings(tc.file, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.want {
				t.Errorf("found %d (%v), want %d", len(got), got, tc.want)
			}
		})
	}
}

// Putting !self.Slow back into a real self-check (the start-up budget's)
// turns the guard red; the file as it is passes.
func TestSelfCheckGuardCatchesSlowPutBack(t *testing.T) {
	const rel = "cmd/issue-cli/startup_budget_test.go"
	src, err := os.ReadFile(filepath.Join("../..", rel))
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := selfCheckFindings(rel, src); err != nil || len(got) != 0 {
		t.Fatalf("the start-up budget as it is: %v, %v", got, err)
	}
	const fixed = "!self.Missed()"
	if !strings.Contains(string(src), fixed) {
		t.Fatalf("%s no longer reads %s: point this test at another self-check", rel, fixed)
	}
	back := strings.Replace(string(src), fixed, "!self.Slow", 1)
	got, _, err := selfCheckFindings(rel, []byte(back))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), "reads self.Slow") {
		t.Errorf("!self.Slow put back into %s: the guard found %v, want it red", rel, got)
	}
}
