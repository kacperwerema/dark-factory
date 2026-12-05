package ci

import (
	"strings"
)

// timingMarker is what a slow timing.Check result prints
// (internal/timing.Marker; ci does not import a test helper). A red whose
// failing tests all print it failed on the machine's load, maybe alone: two
// minutes after bd92098's timing red, the same head was green at load 13.
const timingMarker = "[timing.Check]"

// timingOnly reports whether every failing test in a command's output is a
// timing check: some block of the test's own lines holds timingMarker. A
// run with no test names (a build error, a vet failure) is never
// timing-only.
func timingOnly(output string, failures []string) bool {
	if len(failures) == 0 {
		return false
	}
	lines := strings.Split(output, "\n")
	for _, name := range failures {
		if !failedOnTiming(lines, name) {
			return false
		}
	}
	return true
}

// failedOnTiming is whether one of name's blocks carries the marker. A test's
// lines come in one of two orders:
//   - plain go test: under "--- FAIL: <name>", indented deeper;
//   - go test -v, and the -json stream ci gotest renders (make validate in
//     local CI): after "=== RUN   <name>" (or "=== CONT"/"=== NAME", when
//     parallel tests take turns), up to its "--- FAIL: <name>".
//
// A parent's block holds its subtests' lines, as the plain order nests them;
// each failing subtest is checked on its own.
func failedOnTiming(lines []string, name string) bool {
	return markedBelow(lines, name) || markedAfterHeader(lines, name)
}

func markedBelow(lines []string, name string) bool {
	head := "--- FAIL: " + name + " "
	for i, l := range lines {
		trimmed := strings.TrimLeft(l, " \t")
		if !strings.HasPrefix(trimmed, head) && trimmed != strings.TrimSpace(head) {
			continue
		}
		indent := len(l) - len(trimmed)
		for _, body := range lines[i+1:] {
			b := strings.TrimLeft(body, " \t")
			if b == "" {
				continue
			}
			if len(body)-len(b) <= indent {
				break
			}
			if strings.Contains(body, timingMarker) {
				return true
			}
		}
	}
	return false
}

// markedAfterHeader reads each stretch that starts at a header naming the
// test and runs until a header or result of a test outside it, the test's
// own result, or the package's verdict line.
func markedAfterHeader(lines []string, name string) bool {
	for i, l := range lines {
		if verb, test := header(l); verb == "" || test != name {
			continue
		}
		for _, body := range lines[i+1:] {
			if _, test := header(body); test != "" && !within(test, name) {
				break
			}
			if test := result(body); test != "" && (test == name || !within(test, name)) {
				break
			}
			if strings.HasPrefix(body, "FAIL") || strings.HasPrefix(body, "ok ") || strings.HasPrefix(body, "PASS") {
				break
			}
			if strings.Contains(body, timingMarker) {
				return true
			}
		}
	}
	return false
}

// header splits "=== RUN   TestX" (RUN, CONT, NAME, PAUSE) into its verb
// and test.
func header(l string) (verb, test string) {
	f := strings.Fields(l)
	if len(f) != 3 || f[0] != "===" {
		return "", ""
	}
	switch f[1] {
	case "RUN", "CONT", "NAME", "PAUSE":
		return f[1], f[2]
	}
	return "", ""
}

// result is the test of a "--- FAIL|PASS|SKIP: TestX (1.0s)" line.
func result(l string) string {
	f := strings.Fields(l)
	if len(f) < 3 || f[0] != "---" {
		return ""
	}
	switch f[1] {
	case "FAIL:", "PASS:", "SKIP:":
		return f[2]
	}
	return ""
}

// within is whether test is name or one of its subtests.
func within(test, name string) bool {
	return test == name || strings.HasPrefix(test, name+"/")
}
