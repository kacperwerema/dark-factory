package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// fileLine is the 1-based line of the issue file at path that reads text.
func fileLine(t *testing.T, path, text string) int {
	t.Helper()
	for i, l := range strings.Split(readFile(t, path), "\n") {
		if l == text {
			return i + 1
		}
	}
	t.Fatalf("no line %q in %s", text, path)
	return 0
}

// replace --line, --match and append --replace number a section's lines as
// the issue file does, so the blank line under a heading is no line 1 and
// a number read off the file (cat -n, grep -n, an editor) picks that line.
func TestReplaceNumbersLinesAsTheFileShowsThem(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	data := readFile(t, issuePath) + "\n## Notes\n\n- apple\n- same\n- same\n- b\n"
	if err := os.WriteFile(issuePath, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	a, b := fileLine(t, issuePath, "- apple"), fileLine(t, issuePath, "- b")

	before := readFile(t, issuePath)
	for _, c := range []struct {
		name string
		run  func(*Context) error
		want []string
	}{
		{"out of range", func(ctx *Context) error {
			return runReplace(ctx, []string{slug, "--section", "Notes", "--line", "1", "--text", "x"})
		}, []string{"no line 1", fmt.Sprintf("%4d | - apple\n", a), fmt.Sprintf("%4d | - b", b)}},
		{"two matches", func(ctx *Context) error {
			return runReplace(ctx, []string{slug, "--section", "Notes", "--match", "same", "--text", "x"})
		}, []string{fmt.Sprintf("%5d | - same\n%5d | - same", a+1, a+2)}},
		{"append --replace, part of a line", func(ctx *Context) error {
			return runAppend(ctx, []string{slug, "--section", "Notes", "--replace", "appl", "--body", "x"})
		}, []string{fmt.Sprintf("only part of line %d", a), fmt.Sprintf("%4d | - apple", a)}},
		{"append --replace, two lines", func(ctx *Context) error {
			return runAppend(ctx, []string{slug, "--section", "Notes", "--replace", "same", "--body", "x"})
		}, []string{fmt.Sprintf("(%d, %d)", a+1, a+2)}},
	} {
		ctx, _, _ := newTestContext(proj, false)
		err := c.run(ctx)
		if err == nil {
			t.Errorf("%s: want a refusal", c.name)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: error lacks %q:\n%v", c.name, w, err)
			}
		}
		if readFile(t, issuePath) != before {
			t.Fatalf("%s: a refused replace changed the file", c.name)
		}
	}

	ctx, _, _ := newTestContext(proj, false)
	if err := runReplace(ctx, []string{slug, "--section", "Notes", "--line", fmt.Sprint(b), "--text", "- b, by its file line"}); err != nil {
		t.Fatalf("--line %d: %v", b, err)
	}
	assertContains(t, readFile(t, issuePath), "- same\n- b, by its file line\n")
}
