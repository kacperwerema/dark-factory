package main

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// goFileLineCap is maxGoFileLines in internal/health/filesize_test.go,
// the cap TestNoGoFileOverAThousandLines holds every .go file to
// (TestGuardLimitsMatchTheGuards keeps the two equal).
const goFileLineCap = 1000

// goFileLineWarn is where the commit-msg note starts naming the cap: a
// file this close is one test away from crossing it.
const goFileLineWarn = goFileLineCap - 100

// guardLimitNotes names, on any commit of a branch, the two guard-check
// limits a test file meets as it is created or grows, with the rule and
// the fix, before make validate finds them: each staged .go file within
// 100 lines of or over the 1000-line cap (TestNoGoFileOverAThousandLines),
// and each executable a staged _test.go writes with os.WriteFile or
// os.Chmod instead of standin.Write (TestAdoptedTestsWriteStandInsThroughTheHelper),
// and each function of a staged production file under cmd/ or internal/
// that gains a bare exec.Command (TestEveryExecCommandHasADeadlineOrIsListed).
// Nothing in a checkout without scripts/guard-check.sh, on main, a
// detached HEAD or a merge.
func guardLimitNotes(root string) []string {
	if !guardNotesApply(root) {
		return nil
	}
	staged, err := catalogGit(root, "diff", "--cached", "--name-only", "--diff-filter=AMR", "--", "*.go")
	if err != nil || staged == "" {
		return nil
	}
	var notes []string
	var listed map[string]bool
	for _, rel := range strings.Split(staged, "\n") {
		if rel == "" || inSkippedDir(rel) {
			continue
		}
		src, err := stagedBlob(root, rel)
		if err != nil {
			continue
		}
		if n := goLineCount(src); n > goFileLineCap {
			notes = append(notes, fmt.Sprintf("%s is %d lines, over the %d-line cap: make guard-check fails it (TestNoGoFileOverAThousandLines). Split it by subcommand, helper or concern; never raise maxGoFileLines", rel, n, goFileLineCap))
		} else if n > goFileLineWarn {
			notes = append(notes, fmt.Sprintf("%s is %d lines, %d short of the %d-line cap (TestNoGoFileOverAThousandLines, a guard test): put the next tests in a new file by concern (<name>_<concern>_test.go), not here", rel, n, goFileLineCap-n, goFileLineCap))
		}
		notes = append(notes, execDeadlineNotes(root, rel, src, &listed)...)
		if strings.HasSuffix(rel, "_test.go") {
			for _, w := range executableWrites(rel, src) {
				notes = append(notes, w+": writes an executable; use standin.Write (TestAdoptedTestsWriteStandInsThroughTheHelper, a guard test), or say `// not a stand-in: <why>` on the line or the one above")
			}
		}
	}
	return notes
}

// stagedBlob is the staged copy of rel, untrimmed so its lines count as
// the guard counts them. A note is never worth a stuck commit: the read
// gives up after 10 s and the file gets no note.
func stagedBlob(root, rel string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "git", "-C", root, "show", ":"+rel).Output()
}

// inSkippedDir is a path under testdata or a dot folder, which neither
// guard reads (testdata is never compiled).
func inSkippedDir(rel string) bool {
	parts := strings.Split(rel, "/")
	for _, p := range parts[:len(parts)-1] {
		if p == "testdata" || p == "node_modules" || strings.HasPrefix(p, ".") {
			return true
		}
	}
	return false
}

// goLineCount counts lines as TestNoGoFileOverAThousandLines does.
func goLineCount(src []byte) int {
	n := bytes.Count(src, []byte{'\n'})
	if len(src) > 0 && src[len(src)-1] != '\n' {
		n++
	}
	return n
}

// executableWrites is "<file>:<line>" for each os.WriteFile or os.Chmod
// call in src whose literal mode has an execute bit and that carries no
// "not a stand-in:" comment on its line or the one above: the calls
// TestAdoptedTestsWriteStandInsThroughTheHelper (internal/standin) fails.
func executableWrites(name string, src []byte) []string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return nil
	}
	exempt := map[int]bool{}
	for _, g := range f.Comments {
		for _, c := range g.List {
			if strings.Contains(c.Text, "not a stand-in:") {
				line := fset.Position(c.Pos()).Line
				exempt[line], exempt[line+1] = true, true
			}
		}
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "os" {
			return true
		}
		var mode ast.Expr
		switch {
		case sel.Sel.Name == "WriteFile" && len(call.Args) == 3:
			mode = call.Args[2]
		case sel.Sel.Name == "Chmod" && len(call.Args) == 2:
			mode = call.Args[1]
		default:
			return true
		}
		lit, ok := mode.(*ast.BasicLit)
		if !ok {
			return true
		}
		line := fset.Position(call.Pos()).Line
		m, err := strconv.ParseUint(strings.Replace(lit.Value, "0o", "0", 1), 0, 32)
		if err == nil && m&0o111 != 0 && !exempt[line] {
			out = append(out, fmt.Sprintf("%s:%d", name, line))
		}
		return true
	})
	return out
}
