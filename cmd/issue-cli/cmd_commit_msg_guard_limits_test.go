package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goSource is a Go file of exactly lines lines.
func goSource(lines int) string {
	return "package x\n" + strings.Repeat("\n", lines-1)
}

// Every branch commit names a staged .go file near or over the 1000-line
// cap and a staged test's executable write outside standin.Write, each
// with its guard test and fix; a short file, a 0o644 write, an exempted
// write, testdata, main and a checkout without the step get none.
func TestCommitMsgNamesTheGuardLimitsOfStagedGoFiles(t *testing.T) {
	dir, git := guardRepo(t, true)
	git("checkout", "-q", "-b", "work/x")

	writeRepoFile(t, dir, "internal/a/a_test.go", goSource(950))
	writeRepoFile(t, dir, "internal/a/b_test.go", goSource(1001))
	writeRepoFile(t, dir, "internal/a/c_test.go", goSource(200))
	writeRepoFile(t, dir, "internal/a/w_test.go", strings.Join([]string{
		"package a",
		"import \"os\"",
		"func f() {",
		"	os.WriteFile(\"p\", nil, 0o755)",
		"	os.WriteFile(\"q\", nil, 0o644)",
		"	// not a stand-in: a read-only folder",
		"	os.Chmod(\"d\", 0o555)",
		"	os.Chmod(\"e\", 0755)",
		"}",
		"",
	}, "\n"))
	writeRepoFile(t, dir, "internal/a/testdata/big_test.go", goSource(1200))
	git("add", ".")

	got := strings.Join(guardLimitNotes(dir), "\n")
	for _, want := range []string{
		"internal/a/a_test.go is 950 lines, 50 short of the 1000-line cap (TestNoGoFileOverAThousandLines",
		"internal/a/b_test.go is 1001 lines, over the 1000-line cap: make guard-check fails it",
		"internal/a/w_test.go:4: writes an executable; use standin.Write (TestAdoptedTestsWriteStandInsThroughTheHelper",
		"internal/a/w_test.go:8: writes an executable",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("notes lack %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"c_test.go", "w_test.go:5", "w_test.go:7", "testdata"} {
		if strings.Contains(got, not) {
			t.Errorf("notes name %q:\n%s", not, got)
		}
	}

	// The hook prints them as notes on an accepted message.
	proj, _, _ := makeSimpleProject(t, "idea")
	withCwd(t, dir)
	ctx, _, stderr := newTestContext(proj, false)
	if err := runCommitMsg(ctx, []string{commitMsgFile(t, "test: a\n")}); err != nil {
		t.Fatalf("commit-msg refused a plain message: %v\n%s", err, stderr)
	}
	assertContains(t, stderr.String(), "note: internal/a/b_test.go is 1001 lines, over the 1000-line cap")
	assertContains(t, stderr.String(), "note: internal/a/w_test.go:4: writes an executable")
	git("commit", "-q", "-m", "test: a")

	// A later commit names the limits again: the cap is met as a file grows.
	writeRepoFile(t, dir, "internal/a/c_test.go", goSource(901))
	git("add", ".")
	if got := strings.Join(guardLimitNotes(dir), "\n"); !strings.Contains(got, "internal/a/c_test.go is 901 lines") || strings.Contains(got, "a_test.go") {
		t.Errorf("a later commit's notes: %q", got)
	}
	git("commit", "-q", "-m", "test: c")

	git("checkout", "-q", "main")
	writeRepoFile(t, dir, "cmd/z/z_test.go", goSource(1001))
	git("add", ".")
	if n := guardLimitNotes(dir); n != nil {
		t.Errorf("a commit on main got notes: %q", n)
	}

	other, git2 := guardRepo(t, false)
	git2("checkout", "-q", "-b", "work/y")
	writeRepoFile(t, other, "cmd/x/x_test.go", goSource(1001))
	git2("add", ".")
	if n := guardLimitNotes(other); n != nil {
		t.Errorf("a checkout without scripts/guard-check.sh got notes: %q", n)
	}
}

// The note's cap is the guard's, and the guard still reads the
// "not a stand-in:" exemption and an execute bit the note looks for.
func TestGuardLimitsMatchTheGuards(t *testing.T) {
	for file, want := range map[string]string{
		"internal/health/filesize_test.go": fmt.Sprintf("const maxGoFileLines = %d\n", goFileLineCap),
		"internal/standin/standin_test.go": "m&0o111 != 0",
	} {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s no longer holds %q: update cmd_commit_msg_guard_limits.go to match", file, want)
		}
	}
	b, _ := os.ReadFile(filepath.Join("..", "..", "internal", "standin", "standin_test.go"))
	if !strings.Contains(string(b), `"not a stand-in:"`) {
		t.Error("standin's guard no longer reads \"not a stand-in:\": update executableWrites")
	}
}
