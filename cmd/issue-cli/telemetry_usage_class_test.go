package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/telemetry"
)

// The post-mortem's two "flag_parse" append calls parsed fine: they were
// append --replace's own refusals, which name replace --section. A command's
// usage refusal is usage; flag_parse is kept for a flag that did not parse
// (cli/append-section-with-replace-and-body-file-fails-with-flag-parse-reproduce-first).
func TestAUsageRefusalIsNotCountedAsAFlagParseFailure(t *testing.T) {
	isolateTelemetryEnv(t)
	cfg, workDir := telemetryFixture(t, "")
	path := telemetry.ProjectPath(workDir)
	g := func(args ...string) []string { return append([]string{"--config", cfg, "--project", "alpha"}, args...) }
	_, _ = invoke(t, g("create", "--title", "Hello", "--status", "idea")...)
	twoLines := filepath.Join(t.TempDir(), "two.md")
	if err := os.WriteFile(twoLines, []byte("- one\n- two\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"replace without section", g("append", "hello", "--replace", "N", "--body-file", twoLines), telemetry.ErrUsage},
		{"replace with a two-line body", g("append", "hello", "--section", "Notes", "--replace", "N", "--body-file", twoLines), telemetry.ErrUsage},
		{"bare replace", g("append", "hello", "--section", "Notes", "--body-file", twoLines, "--replace"), telemetry.ErrFlagParse},
	}
	for _, c := range cases {
		_, err := invoke(t, c.args...)
		if err == nil {
			t.Errorf("%s: no error, want a refusal", c.name)
			continue
		}
		if e := lastEvent(t, path); e.ErrClass != c.want {
			t.Errorf("%s: err_class %q, want %q", c.name, e.ErrClass, c.want)
		}
	}
}
