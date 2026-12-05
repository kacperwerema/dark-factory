package testskip

import "testing"

func TestClassifyNamesTheFirstReasonInTheMessage(t *testing.T) {
	for msg, want := range map[string]string{
		"no git":                       "tool:git",
		"not a git checkout: exit 128": "checkout:git-checkout",
		"no shellcheck on PATH: lib.sh goes unchecked (make linux-check runs it)": "tool:shellcheck",
		"no python3 for a pseudo-terminal":                                        "tool:python3",
		"no Chrome or Chromium (set PLAYTEST_CHROME)":                             "tool:chrome",
		"set CHECK_REAL_CODEX=1 to run the real codex":                            "env:CHECK_REAL_CODEX",
		"Keychain is macOS only":                                                  "os:macos",
		"needs a non-root unix user for a read-only folder":                       "os:root",
		"builds binaries; skipped with -short":                                    "short",
		"no mktemp on this machine":                                               "tool:mktemp",
		"rg not on PATH":                                                          "tool:rg",
		"no merge base with main":                                                 "checkout:merge-base",
		"race detector: timing checks don't hold under -race: best 1.25s":         "os:race",
	} {
		if got, ok := Classify(msg); !ok || got != want {
			t.Errorf("Classify(%q) = %q, %v; want %q", msg, got, ok, want)
		}
	}
	for _, msg := range []string{"", "flaky", "goes slow", "%s"} {
		if got, ok := Classify(msg); ok {
			t.Errorf("Classify(%q) = %q; want no reason", msg, got)
		}
		if Reason(msg) != Other {
			t.Errorf("Reason(%q) = %q; want %q", msg, Reason(msg), Other)
		}
	}
}
