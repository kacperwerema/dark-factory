package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestGoTestTextPrintsWhatPlainGoTestPrints(t *testing.T) {
	in := strings.Join([]string{
		`{"Action":"run","Package":"m/a","Test":"TestOK"}`,
		`{"Action":"output","Package":"m/a","Test":"TestOK","Output":"=== RUN   TestOK\n"}`,
		`{"Action":"output","Package":"m/a","Test":"TestOK","Output":"--- PASS: TestOK (0.00s)\n"}`,
		`{"Action":"pass","Package":"m/a","Test":"TestOK"}`,
		`{"Action":"output","Package":"m/a","Test":"TestBad","Output":"=== RUN   TestBad\n"}`,
		`{"Action":"output","Package":"m/a","Test":"TestBad/sub","Output":"    bad_test.go:9: boom\n"}`,
		`{"Action":"fail","Package":"m/a","Test":"TestBad/sub"}`,
		`{"Action":"output","Package":"m/a","Test":"TestBad","Output":"--- FAIL: TestBad (0.01s)\n"}`,
		`{"Action":"fail","Package":"m/a","Test":"TestBad"}`,
		`{"Action":"output","Package":"m/a","Output":"FAIL\n"}`,
		`{"Action":"output","Package":"m/a","Output":"FAIL\tm/a\t0.02s\n"}`,
		`{"Action":"fail","Package":"m/a"}`,
		`{"Action":"output","Package":"m/b","Output":"PASS\n"}`,
		`{"Action":"output","Package":"m/b","Output":"ok  \tm/b\t0.01s\n"}`,
		`{"Action":"pass","Package":"m/b"}`,
		`# m/c [build failed]`,
	}, "\n") + "\n"
	var out, raw bytes.Buffer
	failed, events, err := goTestText(strings.NewReader(in), &out, &raw)
	if err != nil || !failed || events != 15 {
		t.Fatalf("failed=%v events=%d err=%v", failed, events, err)
	}
	want := "=== RUN   TestBad\n=== NAME  TestBad/sub\n    bad_test.go:9: boom\n--- FAIL: TestBad (0.01s)\nFAIL\nFAIL\tm/a\t0.02s\nok  \tm/b\t0.01s\n# m/c [build failed]\n"
	if out.String() != want {
		t.Errorf("text =\n%s\nwant\n%s", out.String(), want)
	}
	if raw.String() != in {
		t.Error("the raw stream must be saved unchanged")
	}
}

// Parallel subtests' lines interleave in the -json stream; the text names
// whose each line is with go test -v's "=== NAME" line, so local CI's timing
// re-run does not take one subtest's [timing.Check] marker for its
// sibling's. Events as go 1.27 writes them for two parallel subtests.
func TestGoTestTextNamesInterleavedSubtests(t *testing.T) {
	ev := func(test, output string) string {
		return `{"Action":"output","Package":"m/a","Test":"` + test + `","Output":"` + output + `\n"}`
	}
	in := strings.Join([]string{
		ev("TestPar", "=== RUN   TestPar"),
		ev("TestPar/a", "=== RUN   TestPar/a"),
		ev("TestPar/a", "=== PAUSE TestPar/a"),
		ev("TestPar/b", "=== RUN   TestPar/b"),
		ev("TestPar/b", "=== PAUSE TestPar/b"),
		ev("TestPar/a", "=== CONT  TestPar/a"),
		ev("TestPar/a", "    p_test.go:9: line1 a"),
		ev("TestPar/b", "=== CONT  TestPar/b"),
		ev("TestPar/b", "    p_test.go:9: plain"),
		ev("TestPar/a", "    p_test.go:9: slow [timing.Check]"),
		ev("TestPar/a", "--- FAIL: TestPar/a (0.00s)"),
		ev("TestPar/b", "--- FAIL: TestPar/b (0.00s)"),
		ev("TestPar", "--- FAIL: TestPar (0.00s)"),
		`{"Action":"fail","Package":"m/a","Test":"TestPar"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if _, _, err := goTestText(strings.NewReader(in), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"=== RUN   TestPar", "=== RUN   TestPar/a", "=== PAUSE TestPar/a", "=== RUN   TestPar/b", "=== PAUSE TestPar/b",
		"=== CONT  TestPar/a", "    p_test.go:9: line1 a",
		"=== CONT  TestPar/b", "    p_test.go:9: plain",
		"=== NAME  TestPar/a", "    p_test.go:9: slow [timing.Check]",
		"--- FAIL: TestPar/a (0.00s)", "--- FAIL: TestPar/b (0.00s)", "--- FAIL: TestPar (0.00s)",
	}, "\n") + "\n"
	if out.String() != want {
		t.Errorf("text =\n%s\nwant\n%s", out.String(), want)
	}
}

func TestCIGoTestNeedsEvents(t *testing.T) {
	var out, errw bytes.Buffer
	ctx := &Context{Stdin: strings.NewReader("ok  \tm\t0.1s\n"), Stdout: &out, Stderr: &errw}
	err := runCIGoTest(ctx, []string{"--out", t.TempDir() + "/unit.json"})
	if err == nil || !strings.Contains(errw.String(), "go test -json") {
		t.Errorf("err=%v stderr=%q", err, errw.String())
	}
}
