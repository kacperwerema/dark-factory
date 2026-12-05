package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// handCountsByHand are the counts that stay after the parse: file and
// function, and why a parse-only call need not see them.
var handCountsByHand = map[string]string{
	"cmd_process.go runProcessTransitions": "a word and --file together: which two go together, not how many",
	"cmd_prove.go runProve":                "--run and --lead-run with a criterion: which go together, not how many",
}

// A command's positional count is checked inside its parse (the counts
// parseFlagsArgs takes), so the prompt-call test sees it: no function refuses
// by fs.NArg() or len(fs.Args()) after the parse.
func TestPositionalCountsAreCheckedInTheParse(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "context.go" {
			continue // context.go holds the checks themselves
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range countsByHand(t, f, src) {
			key := f + " " + c.fn
			if handCountsByHand[key] != "" {
				used[key] = true
				continue
			}
			t.Errorf("%s:%d: %s refuses by its positional count after the parse, where a parse-only call stops: pass the check to parseFlagsArgs (maxArgs, minArgs, exactArgs, rangeArgs or a func)", f, c.line, c.fn)
		}
	}
	for key := range handCountsByHand {
		if !used[key] {
			t.Errorf("handCountsByHand names %q, which counts nothing by hand: remove it", key)
		}
	}
}

// The check sees each way a count is written by hand, and not a count that
// is inside the parse or only picks a mode.
func TestACountByHandIsSeen(t *testing.T) {
	const parse = "if err := parseFlagsArgs(ctx, fs, args); err != nil { return err }\n"
	for body, want := range map[string]int{
		parse + `if fs.NArg() != 1 { return &usageError{msg: "x"} }`:                                                           1,
		parse + `if fs.NArg() > 1 { return unexpectedArgError(fs, fs.Arg(1)) }`:                                                1,
		parse + `if fs.NArg() != 1 || *sb == "" { return usage }`:                                                              1,
		parse + `switch { case fs.NArg() == 0: return errors.New("x") }`:                                                       1,
		parse + `switch fs.NArg() { case 0: default: return unexpectedArgError(fs, fs.Arg(1)) }`:                               1,
		parse + `pos := fs.Args(); if len(pos) < 2 { return fmt.Errorf("x") }`:                                                 1,
		parse + `if len(fs.Args()) > 1 { return fmt.Errorf("x") }`:                                                             1,
		parse + `if fs.NArg() == 1 { return runOther(ctx) }`:                                                                   0,
		parse + `if fs.NArg() == 1 { name = fs.Arg(0) }`:                                                                       0,
		`return parseFlagsArgs(ctx, fs, args, func(fs *flag.FlagSet) error { if fs.NArg() > 1 { return usage }; return nil })`: 0,
		`if err := parseFlags(ctx, fs, args); err != nil { return err }; if fs.NArg() != 0 { return usage }`:                   0,
	} {
		src := "package main\nfunc run(ctx *Context, args []string) error {\n" + body + "\nreturn nil }\n"
		if got := countsByHand(t, "planted.go", []byte(src)); len(got) != want {
			t.Errorf("%s\nseen %d, want %d", body, len(got), want)
		}
	}
}

type handCount struct {
	fn   string
	line int
}

// countsByHand finds the ifs and switch cases that return an error by a
// positional count in a function's own body, after its parse. A function that
// parses with parseFlags has no positional left to count.
func countsByHand(t *testing.T, name string, src []byte) []handCount {
	t.Helper()
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found []handCount
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil || calls(fn.Body, "parseFlags") && !calls(fn.Body, "parseFlagsArgs") {
			continue
		}
		words := map[string]bool{} // variables that hold fs.Args()
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if a, ok := n.(*ast.AssignStmt); ok && len(a.Lhs) == 1 && len(a.Rhs) == 1 && isMethodCall(a.Rhs[0], "Args") {
				if id, ok := a.Lhs[0].(*ast.Ident); ok {
					words[id.Name] = true
				}
			}
			return true
		})
		add := func(n ast.Node) { found = append(found, handCount{fn.Name.Name, set.Position(n.Pos()).Line}) }
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "parseFlagsArgs" {
					return false // a count in there is inside the parse
				}
			case *ast.IfStmt:
				if hasCount(n.Cond, words) && refuses(n.Body.List) {
					add(n)
				}
			case *ast.SwitchStmt:
				for _, s := range n.Body.List {
					c := s.(*ast.CaseClause)
					counted := n.Tag != nil && hasCount(n.Tag, words)
					for _, e := range c.List {
						counted = counted || hasCount(e, words)
					}
					if counted && refuses(c.Body) {
						add(c)
					}
				}
			}
			return true
		})
	}
	return found
}

func calls(n ast.Node, name string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if id, ok := c.Fun.(*ast.Ident); ok && id.Name == name {
				found = true
			}
		}
		return !found
	})
	return found
}

func isMethodCall(e ast.Expr, name string) bool {
	c, ok := e.(*ast.CallExpr)
	if !ok || len(c.Args) != 0 {
		return false
	}
	s, ok := c.Fun.(*ast.SelectorExpr)
	return ok && s.Sel.Name == name
}

// hasCount: the expression reads fs.NArg(), or len of fs.Args() or of a
// variable that holds it.
func hasCount(e ast.Expr, words map[string]bool) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isMethodCall(c, "NArg") {
			found = true
		}
		if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "len" && len(c.Args) == 1 {
			if v, ok := c.Args[0].(*ast.Ident); ok && words[v.Name] || isMethodCall(c.Args[0], "Args") {
				found = true
			}
		}
		return true
	})
	return found
}

// refuses: the statements' own return ends in a new error, not in another
// call's result.
func refuses(body []ast.Stmt) bool {
	for _, s := range body {
		r, ok := s.(*ast.ReturnStmt)
		if !ok || len(r.Results) == 0 {
			continue
		}
		switch e := r.Results[len(r.Results)-1].(type) {
		case *ast.UnaryExpr:
			return e.Op == token.AND // &usageError{…}
		case *ast.Ident:
			return e.Name != "nil" && e.Name != "err"
		case *ast.CallExpr:
			switch f := e.Fun.(type) {
			case *ast.Ident:
				return strings.HasSuffix(f.Name, "Error")
			case *ast.SelectorExpr:
				return f.Sel.Name == "Errorf" || f.Sel.Name == "New"
			}
		}
	}
	return false
}
