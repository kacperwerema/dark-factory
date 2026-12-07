package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

// execDeadlineList is the file holding execNoDeadline, the functions
// TestEveryExecCommandHasADeadlineOrIsListed lets run exec.Command with no
// deadline.
const execDeadlineList = "internal/procs/exec_deadline_test.go"

// execDeadlineFreeDirs are execNoDeadlineDirs under cmd/: developer tools
// the guard doesn't read (TestGuardLimitsMatchTheGuards keeps them equal).
var execDeadlineFreeDirs = []string{"cmd/playtest/", "cmd/viewer-memory/"}

// execDeadlineNotes names each function of a staged production file under
// cmd/ or internal/ that runs more bare exec.Command calls than HEAD's copy
// and isn't in execNoDeadline (read from the staged list, else HEAD's):
// TestEveryExecCommandHasADeadlineOrIsListed fails it at make validate.
// listed is loaded on first use and kept across files.
func execDeadlineNotes(root, rel string, src []byte, listed *map[string]bool) []string {
	if strings.HasSuffix(rel, "_test.go") || !(strings.HasPrefix(rel, "cmd/") || strings.HasPrefix(rel, "internal/")) {
		return nil
	}
	for _, d := range execDeadlineFreeDirs {
		if strings.HasPrefix(rel, d) {
			return nil
		}
	}
	now := bareExecCommandsByFunc(rel, src)
	if len(now) == 0 {
		return nil
	}
	var before map[string]int
	if old, err := catalogGit(root, "show", "HEAD:"+rel); err == nil {
		before = bareExecCommandsByFunc(rel, []byte(old))
	}
	if *listed == nil {
		*listed = execNoDeadlineKeys(root)
	}
	var keys []string
	for fn, n := range now {
		key := rel + " " + fn
		if n > before[fn] && !(*listed)[key] {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var notes []string
	for _, key := range keys {
		notes = append(notes, fmt.Sprintf("%s adds exec.Command with no deadline: make guard-check fails it (TestEveryExecCommandHasADeadlineOrIsListed). Use exec.CommandContext with a stated limit (agentrun.ReadOutput for a tmux or ps read), or list %q in execNoDeadline (%s) with why it may wait", key, key, execDeadlineList))
	}
	return notes
}

// bareExecCommandsByFunc counts src's exec.Command calls per top-level
// declaration, named as the guard names them (declName in
// internal/procs/exec_deadline_test.go): a func, a method's Type.Method,
// a var's first name. exec.CommandContext is the call with a deadline.
func bareExecCommandsByFunc(name string, src []byte) map[string]int {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return nil
	}
	out := map[string]int{}
	for _, decl := range f.Decls {
		n := 0
		ast.Inspect(decl, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "exec" && sel.Sel.Name == "Command" {
					n++
				}
			}
			return true
		})
		if n > 0 {
			out[execDeclName(decl)] += n
		}
	}
	return out
}

// execDeclName is declName of internal/procs/exec_deadline_test.go.
func execDeclName(decl ast.Decl) string {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		if d.Recv != nil && len(d.Recv.List) > 0 {
			typ := d.Recv.List[0].Type
			if star, ok := typ.(*ast.StarExpr); ok {
				typ = star.X
			}
			if idx, ok := typ.(*ast.IndexExpr); ok {
				typ = idx.X
			}
			if id, ok := typ.(*ast.Ident); ok {
				return id.Name + "." + d.Name.Name
			}
		}
		return d.Name.Name
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			if vs, ok := spec.(*ast.ValueSpec); ok && len(vs.Names) > 0 {
				return vs.Names[0].Name
			}
		}
	}
	return "?"
}

// execNoDeadlineKeys are the keys of execNoDeadline in the staged copy of
// its file, else HEAD's; empty (not nil) when neither reads.
func execNoDeadlineKeys(root string) map[string]bool {
	keys := map[string]bool{}
	src, err := stagedBlob(root, execDeadlineList)
	if err != nil {
		return keys
	}
	f, err := parser.ParseFile(token.NewFileSet(), execDeadlineList, src, 0)
	if err != nil {
		return keys
	}
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok || len(vs.Names) == 0 || vs.Names[0].Name != "execNoDeadline" || len(vs.Values) == 0 {
			return true
		}
		if lit, ok := vs.Values[0].(*ast.CompositeLit); ok {
			for _, el := range lit.Elts {
				if kv, ok := el.(*ast.KeyValueExpr); ok {
					if b, ok := kv.Key.(*ast.BasicLit); ok {
						if k, err := strconv.Unquote(b.Value); err == nil {
							keys[k] = true
						}
					}
				}
			}
		}
		return false
	})
	return keys
}
