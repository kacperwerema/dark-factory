package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A broken brand profile is a departments finding per field; none, or a
// good one, is no finding.
func TestCheckDepartmentsBrandProfile(t *testing.T) {
	env := lintProject(t, minimalWorkflow, nil)
	root := env.Project.Root()
	brand := func() string {
		var got []string
		for _, f := range checkDepartments(env) {
			if strings.Contains(f.Where, "brand.yaml") {
				got = append(got, f.Where+": "+f.Message+" | "+f.Fix)
			}
		}
		return strings.Join(got, "\n")
	}
	if got := brand(); got != "" {
		t.Fatalf("no profile, yet:\n%s", got)
	}
	if err := os.MkdirAll(filepath.Join(root, "departments"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(root, "departments", "brand.yaml"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("version: 1\nname: Orchard\nvoice: {tone: Warm}\nusp: [x]\nicp: [{who: Parents}]\n")
	if got := brand(); got != "" {
		t.Fatalf("good profile, yet:\n%s", got)
	}
	write("version: 1\nvoice: {tone: Warm}\nusp: [x]\nicp: [{who: Parents}]\n")
	if got := brand(); !strings.Contains(got, "departments/brand.yaml: name: missing") || !strings.Contains(got, "issue-cli brand check") {
		t.Errorf("broken profile:\n%s", got)
	}
}
