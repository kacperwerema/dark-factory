package testskip

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// placeholder stands for a value the source doesn't spell out (a variable,
// a format verb): only "no %s" and "%s not on PATH" may lean on it.
const placeholder = "%s"

var verb = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z]`)

// skipMessage is the message a t.Skip, t.Skipf or t.SkipNow call prints, as
// far as the source spells it out, and whether the call is a skip at all.
func skipMessage(call *ast.CallExpr, consts map[string]string) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	if _, ok := sel.X.(*ast.Ident); !ok {
		return "", false
	}
	switch sel.Sel.Name {
	case "SkipNow":
		return "", true
	case "Skipf":
		if len(call.Args) == 0 {
			return "", true
		}
		return verb.ReplaceAllString(text(call.Args[0], consts), placeholder), true
	case "Skip":
		parts := make([]string, 0, len(call.Args))
		for _, a := range call.Args {
			parts = append(parts, text(a, consts))
		}
		return strings.Join(parts, " "), true
	}
	return "", false
}

// text is an argument's text: a string literal, a constant, a + of them;
// anything else is the placeholder.
func text(e ast.Expr, consts map[string]string) string {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			if s, err := strconv.Unquote(v.Value); err == nil {
				return s
			}
		}
	case *ast.Ident:
		if s, ok := consts[v.Name]; ok {
			return s
		}
	case *ast.ParenExpr:
		return text(v.X, consts)
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			return text(v.X, consts) + text(v.Y, consts)
		}
	}
	return placeholder
}

// stringConsts are a file's string constants by name.
func stringConsts(f *ast.File, into map[string]string) {
	ast.Inspect(f, func(n ast.Node) bool {
		g, ok := n.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			return true
		}
		for _, s := range g.Specs {
			vs := s.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if i < len(vs.Values) {
					if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if v, err := strconv.Unquote(lit.Value); err == nil {
							into[name.Name] = v
						}
					}
				}
			}
		}
		return true
	})
}

// badSkips are "<file>:<line>: <message>" for each skip in the parsed
// files of one package whose message names no reason on the list.
func badSkips(fset *token.FileSet, files []*ast.File) []string {
	consts := map[string]string{}
	for _, f := range files {
		stringConsts(f, consts)
	}
	var bad []string
	for _, f := range files {
		short := shortBlocks(f)
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			msg, ok := skipMessage(call, consts)
			if !ok {
				return true
			}
			r, named := Classify(msg)
			p := fset.Position(call.Pos())
			switch {
			case !named:
				bad = append(bad, fmt.Sprintf("%s:%d: %q", filepath.ToSlash(p.Filename), p.Line, msg))
			case r != Short && inside(short, call.Pos()):
				bad = append(bad, fmt.Sprintf("%s:%d: %q under testing.Short() names no -short", filepath.ToSlash(p.Filename), p.Line, msg))
			}
			return true
		})
	}
	return bad
}

// shortBlocks are the bodies of a file's if testing.Short() { ... }: a skip
// there is a -short skip and says so.
func shortBlocks(f *ast.File) []*ast.BlockStmt {
	var out []*ast.BlockStmt
	ast.Inspect(f, func(n ast.Node) bool {
		is, ok := n.(*ast.IfStmt)
		if !ok {
			return true
		}
		ast.Inspect(is.Cond, func(c ast.Node) bool {
			if sel, ok := c.(*ast.SelectorExpr); ok && sel.Sel.Name == "Short" {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "testing" {
					out = append(out, is.Body)
				}
			}
			return true
		})
		return true
	})
	return out
}

func inside(blocks []*ast.BlockStmt, pos token.Pos) bool {
	for _, b := range blocks {
		if b.Pos() <= pos && pos < b.End() {
			return true
		}
	}
	return false
}

// parseTests parses root's _test.go files, grouped by folder, skipping .git,
// .worktrees (other branches' checkouts), node_modules and testdata.
func parseTests(t *testing.T, root string) (*token.FileSet, map[string][]*ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	byDir := map[string][]*ast.File{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".worktrees", "node_modules", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		f, err := parser.ParseFile(fset, rel, src, 0)
		if err != nil {
			return err
		}
		byDir[filepath.Dir(rel)] = append(byDir[filepath.Dir(rel)], f)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return fset, byDir
}

// Every t.Skip in the repo names a reason from the list (testskip.go): a
// missing tool, an OS, an env var, -short or the checkout, so the health
// snapshot's tests.skipped{reason} says why a machine skipped what it did.
func TestEverySkipNamesAReason(t *testing.T) {
	fset, byDir := parseTests(t, filepath.Join("..", ".."))
	if len(byDir) < 50 {
		t.Fatalf("read only %d test folders: is the walk at the repo root?", len(byDir))
	}
	var bad []string
	for _, files := range byDir {
		bad = append(bad, badSkips(fset, files)...)
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("%d skips name no reason on the list; say which tool, OS, env var, -short or checkout state is missing, or add the reason to internal/testskip/testskip.go:\n  %s\nthe list: %s",
			len(bad), strings.Join(bad, "\n  "), strings.Join(Names(), ", "))
	}
}

// The guard refuses a bare skip, a variable alone and a reason off the list,
// and passes a named tool, OS, env var, -short and a tool from a variable.
func TestSkipGuardRefusesBareAndUnlistedSkips(t *testing.T) {
	src := `package x
const noJQ = "no jq on PATH"
func f(t T, err error, tool string) {
	t.Skip()
	t.SkipNow()
	t.Skip(err)
	t.Skip("flaky on Tuesdays")
	t.Skipf("%v", err)
	t.Skip("no git")
	t.Skip("Keychain is macOS only")
	t.Skip("set CHECK_REAL_CODEX=1 to run the real codex")
	t.Skip("builds issue-cli; skipped with -short")
	t.Skipf("no %s on this machine", tool)
	t.Skip(tool + " not installed")
	t.Skip(noJQ)
	t.Skip("not a git checkout:", err)
	if testing.Short() {
		t.Skip("builds a Go module")
	}
	if testing.Short() {
		t.Skip("-short: builds a Go module")
	}
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x_test.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	bad := badSkips(fset, []*ast.File{f})
	want := []string{
		`x_test.go:4: ""`,
		`x_test.go:5: ""`,
		`x_test.go:6: "%s"`,
		`x_test.go:7: "flaky on Tuesdays"`,
		`x_test.go:8: "%s"`,
		`x_test.go:18: "builds a Go module"`,
	}
	if strings.Join(bad, "\n") != strings.Join(want, "\n") {
		t.Errorf("refused:\n%s\nwant:\n%s", strings.Join(bad, "\n"), strings.Join(want, "\n"))
	}
}
