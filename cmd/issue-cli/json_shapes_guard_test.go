package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestEveryJSONCommandHasAShape fails when a registered command whose Run
// reaches a read of ctx.JSONOutput has no case in jsonShapeCases, so no
// testdata/json-shapes file pins its keys. There is no list of exceptions: a
// new --json command gets a case. The scan is static: it parses the
// package's non-test files, builds a call graph by name and walks it from each
// command's Run. Coverage is per top-level command: a case for one
// subcommand counts for the command.
func TestEveryJSONCommandHasAShape(t *testing.T) {
	readers := jsonReadingCommands(t)
	cased := map[string]bool{}
	for _, c := range jsonShapeCases {
		cased[c.cmd] = true
	}
	for _, name := range commandNames() {
		if readers[name] && !cased[name] {
			t.Errorf("%s reads --json but has no shape: add a case to jsonShapeCases (json_shapes_cases_test.go) and run go test ./cmd/issue-cli -run TestJSONShapesMatchTheirCommands -update", name)
		}
	}
	for _, c := range jsonShapeCases {
		if commandRegistry[c.cmd] == nil {
			t.Errorf("shape case %s names command %q, which is not registered", c.name, c.cmd)
		}
	}
}

// jsonDispatcher is the CLI's entry, which runs every command's Run.
var jsonDispatcher = []string{"main", "run", "runTraced"}

// jsonReadingCommands returns the registered commands whose Run reaches a
// read of a JSONOutput field (an assignment to it, taking its address, the
// --json flag binding or a redirect is no read). A redirect is an
// if ctx.JSONOutput { … } that only moves text to ctx.Stderr, so the --json
// output of the command around it stays clean (markFreshSession,
// tickForTransition): it prints no JSON of its own.
func jsonReadingCommands(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	graph := map[string]map[string]bool{} // func or method name → names it refers to
	reads := map[string]bool{}            // func or method name → reads JSONOutput
	runs := map[string]string{}           // command name → its Run func's name
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for cmd, lit := range collectRuns(f, runs) {
			scanBody(lit, "run-literal:"+cmd, graph, reads)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				key := d.Name.Name
				if d.Recv != nil {
					key = "." + key
				}
				scanBody(d, key, graph, reads)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok {
						for i, n := range vs.Names {
							if i < len(vs.Values) {
								scanBody(vs.Values[i], n.Name, graph, reads)
							}
						}
					}
				}
			}
		}
	}
	// The dispatcher calls every command: an edge into it is a name
	// collision (a local main branch, a critique run), never a call back.
	for _, fn := range jsonDispatcher {
		delete(graph, fn)
	}
	reaches := map[string]bool{}
	var visit func(string, map[string]bool) bool
	visit = func(fn string, seen map[string]bool) bool {
		if r, ok := reaches[fn]; ok {
			return r
		}
		if seen[fn] {
			return false
		}
		seen[fn] = true
		if reads[fn] {
			return true
		}
		for callee := range graph[fn] {
			if visit(callee, seen) {
				return true
			}
		}
		return false
	}
	out := map[string]bool{}
	for cmd, fn := range runs {
		r := visit(fn, map[string]bool{})
		reaches[fn] = r
		out[cmd] = r
	}
	if len(runs) == 0 {
		t.Fatal("found no Command literals")
	}
	var missing []string
	for _, name := range commandNames() {
		if _, ok := runs[name]; !ok {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("no Run func found for %v: the scan expects a Command{Name: \"…\", Run: <func>} literal", missing)
	}
	return out
}

// collectRuns reads every Command{Name: "x", Run: fn} literal in f into runs
// and returns the Runs written as func literals, by command.
func collectRuns(f *ast.File, runs map[string]string) map[string]*ast.FuncLit {
	lits := map[string]*ast.FuncLit{}
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if id, ok := lit.Type.(*ast.Ident); !ok || id.Name != "Command" {
			return true
		}
		var name, run string
		var fn *ast.FuncLit
		for _, el := range lit.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, _ := kv.Key.(*ast.Ident)
			if key == nil {
				continue
			}
			switch key.Name {
			case "Name":
				if bl, ok := kv.Value.(*ast.BasicLit); ok {
					name = strings.Trim(bl.Value, `"`)
				}
			case "Run":
				switch v := kv.Value.(type) {
				case *ast.Ident:
					run = v.Name
				case *ast.FuncLit:
					fn = v
				}
			}
		}
		switch {
		case name == "":
		case fn != nil:
			runs[name] = "run-literal:" + name
			lits[name] = fn
		case run != "":
			runs[name] = run
		}
		return true
	})
	return lits
}

// scanBody records what node refers to under key: every identifier and
// selector name (an over-approximation of its calls), and whether it reads a
// JSONOutput field.
func scanBody(node ast.Node, key string, graph map[string]map[string]bool, reads map[string]bool) {
	refs := graph[key]
	if refs == nil {
		refs = map[string]bool{}
		graph[key] = refs
	}
	notRead := map[*ast.SelectorExpr]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			// The --json flag binding, fs.BoolVar(&ctx.JSONOutput, "json",
			// ctx.JSONOutput, …), passes the field as its own default.
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "BoolVar" {
				for _, a := range x.Args {
					if s, ok := a.(*ast.SelectorExpr); ok {
						notRead[s] = true
					}
				}
			}
		case *ast.IfStmt:
			if s, ok := x.Cond.(*ast.SelectorExpr); ok && s.Sel.Name == "JSONOutput" && x.Else == nil && onlyRedirects(x.Body) {
				notRead[s] = true
			}
		case *ast.UnaryExpr:
			if s, ok := x.X.(*ast.SelectorExpr); ok && x.Op == token.AND {
				notRead[s] = true
			}
		case *ast.AssignStmt:
			for _, l := range x.Lhs {
				if s, ok := l.(*ast.SelectorExpr); ok {
					notRead[s] = true
				}
			}
		case *ast.SelectorExpr:
			if x.Sel.Name == "JSONOutput" && !notRead[x] {
				reads[key] = true
			}
			refs["."+x.Sel.Name] = true
		case *ast.Ident:
			refs[x.Name] = true
		}
		return true
	})
}

// onlyRedirects reports whether body only points writers at Stderr: each
// statement is an assignment (or a defer restoring one), and one of them has
// a Stderr selector on its right.
func onlyRedirects(body *ast.BlockStmt) bool {
	toStderr := false
	for _, st := range body.List {
		switch x := st.(type) {
		case *ast.AssignStmt:
			for _, r := range x.Rhs {
				if s, ok := r.(*ast.SelectorExpr); ok && s.Sel.Name == "Stderr" {
					toStderr = true
				}
			}
		case *ast.DeferStmt:
			lit, ok := x.Call.Fun.(*ast.FuncLit)
			if !ok {
				return false
			}
			for _, inner := range lit.Body.List {
				if _, ok := inner.(*ast.AssignStmt); !ok {
					return false
				}
			}
		default:
			return false
		}
	}
	return toStderr
}
