package checks

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// raceScratch is a scratch module holding a copy of the repo's Makefile and
// one package whose test is the given body.
func raceScratch(t *testing.T, testBody string) string {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make")
	}
	makefile, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	files := map[string]string{
		"Makefile":          string(makefile),
		"go.mod":            "module scratch\n\ngo 1.22\n",
		"pool/pool_test.go": "package pool\n\nimport (\n\t\"sync\"\n\t\"testing\"\n)\n\n" + testBody,
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// runRace runs the scratch copy's make race over its one package.
func runRace(t *testing.T, root string) (string, error) {
	t.Helper()
	cmd := exec.Command("make", "race", "RACE_PKGS=./pool", "RACE_PLAYTEST_RUN=")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// make race is go test -race: a test with a data race in it fails the
// target, and the same test with the write under a lock passes it.
func TestRaceTargetFailsOnARace(t *testing.T) {
	const racy = `func TestCount(t *testing.T) {
	n := 0
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); n++ }()
	}
	wg.Wait()
	_ = n
}
`
	out, err := runRace(t, raceScratch(t, racy))
	if err == nil {
		t.Fatalf("make race passed a test with a data race:\n%s", out)
	}
	if !strings.Contains(out, "DATA RACE") {
		t.Fatalf("make race failed, but not on the race:\n%s", out)
	}

	const locked = `func TestCount(t *testing.T) {
	n := 0
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); mu.Lock(); n++; mu.Unlock() }()
	}
	wg.Wait()
	_ = n
}
`
	if out, err := runRace(t, raceScratch(t, locked)); err != nil {
		t.Fatalf("make race failed a test without a race: %v\n%s", err, out)
	}
}

// Every test RACE_PLAYTEST_RUN names is still in cmd/playtest: a renamed
// one would leave make race's -run matching nothing, without a word.
func TestRacePlaytestRunNamesRealTests(t *testing.T) {
	makefile, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^RACE_PLAYTEST_RUN \?= \^\(([^)]*)\)\$\$$`).FindSubmatch(makefile)
	if m == nil {
		t.Fatal("no RACE_PLAYTEST_RUN ?= ^(TestA|TestB)$$ line in the Makefile")
	}
	files, err := filepath.Glob("../../cmd/playtest/*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	var src strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
	}
	for _, name := range strings.Split(string(m[1]), "|") {
		if !strings.Contains(src.String(), "func "+name+"(t *testing.T)") {
			t.Errorf("RACE_PLAYTEST_RUN names %s, which cmd/playtest has no test of", name)
		}
	}
}
