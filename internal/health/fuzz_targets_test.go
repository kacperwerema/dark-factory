package health

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	fuzzFuncRe   = regexp.MustCompile(`(?m)^func (Fuzz\w+)\(\w+ \*testing\.F\)`)
	fuzzTargetRe = regexp.MustCompile(`(\./[\w/.-]+):(Fuzz\w+)`)
)

// TestEveryFuzzTargetIsInFuzzSmoke keeps the Makefile's FUZZ_TARGETS whole:
// every Fuzz function in the repo is listed as <package>:<name>, every
// listed one exists in that package, and each has committed seeds under its
// package's testdata/fuzz/<name>/ (docs/testing.md#fuzz-targets).
func TestEveryFuzzTargetIsInFuzzSmoke(t *testing.T) {
	root := filepath.Join("..", "..")
	var found []string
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
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		for _, m := range fuzzFuncRe.FindAllStringSubmatch(string(src), -1) {
			found = append(found, "./"+filepath.ToSlash(rel)+":"+m[1])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	block, ok := fuzzTargetsBlock(string(mk))
	if !ok {
		t.Fatal("Makefile has no FUZZ_TARGETS := block")
	}
	var listed []string
	for _, m := range fuzzTargetRe.FindAllStringSubmatch(block, -1) {
		listed = append(listed, m[0])
	}
	slices.Sort(found)
	slices.Sort(listed)
	for _, f := range found {
		if !slices.Contains(listed, f) {
			t.Errorf("%s is not in the Makefile's FUZZ_TARGETS: add it, so make fuzz-smoke fuzzes it on the slow tier", f)
		}
		pkg, name, _ := strings.Cut(f, ":")
		seeds, _ := os.ReadDir(filepath.Join(root, pkg, "testdata", "fuzz", name))
		if len(seeds) == 0 {
			t.Errorf("%s has no committed seeds: add files under %s/testdata/fuzz/%s/", f, pkg, name)
		}
	}
	for _, l := range listed {
		if !slices.Contains(found, l) {
			t.Errorf("FUZZ_TARGETS lists %s, which no _test.go in that package defines", l)
		}
	}
	if len(found) == 0 {
		t.Fatal("found no Fuzz targets: the walk is broken")
	}
}

// fuzzTargetsBlock is the FUZZ_TARGETS assignment and its continued lines.
func fuzzTargetsBlock(mk string) (string, bool) {
	_, rest, ok := strings.Cut(mk, "\nFUZZ_TARGETS :=")
	if !ok {
		return "", false
	}
	var b strings.Builder
	for _, line := range strings.Split(rest, "\n") {
		b.WriteString(line + "\n")
		if !strings.HasSuffix(strings.TrimSpace(line), `\`) {
			break
		}
	}
	return b.String(), true
}
