package health

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// maxGoFileLines is the most lines a Go file in this repo may hold, test files
// included. v0.62 brought every file under it; past it a file is split by
// subcommand, helper or concern (docs/testing.md#guard-tests).
const maxGoFileLines = 1000

// goFilesOver walks root for .go files longer than limit lines, skipping
// .git, .worktrees (other branches' checkouts) and node_modules. It returns
// "<path>: <n> lines" for each, root-relative, and the number of files read.
func goFilesOver(t *testing.T, root string, limit int) (over []string, scanned int) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".worktrees", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		n := bytes.Count(src, []byte{'\n'})
		if len(src) > 0 && src[len(src)-1] != '\n' {
			n++
		}
		if n > limit {
			rel, _ := filepath.Rel(root, path)
			over = append(over, fmt.Sprintf("%s: %d lines", filepath.ToSlash(rel), n))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return over, scanned
}

func TestNoGoFileOverAThousandLines(t *testing.T) {
	over, scanned := goFilesOver(t, filepath.Join("..", ".."), maxGoFileLines)
	if scanned < 500 {
		t.Fatalf("scanned only %d Go files: the walk is broken", scanned)
	}
	for _, f := range over {
		t.Errorf("%s, over %d: split it by subcommand, helper or concern", f, maxGoFileLines)
	}
}

func TestNoGoFileOverAThousandLinesGuardCatches(t *testing.T) {
	root := t.TempDir()
	write := func(rel string, lines int) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		src := "package x\n" + strings.Repeat("// pad\n", lines-1)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a/at_limit.go", maxGoFileLines)
	write("a/padded_test.go", maxGoFileLines+1)
	write(".worktrees/other/big.go", maxGoFileLines+500)
	over, scanned := goFilesOver(t, root, maxGoFileLines)
	if scanned != 2 {
		t.Errorf("scanned %d files, want 2 (.worktrees skipped)", scanned)
	}
	if want := fmt.Sprintf("a/padded_test.go: %d lines", maxGoFileLines+1); len(over) != 1 || over[0] != want {
		t.Errorf("over = %q, want only %q", over, want)
	}
}
