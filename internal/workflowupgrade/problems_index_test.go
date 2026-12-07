package workflowupgrade

import (
	"reflect"
	"testing"
)

// The file index CatalogProblems matches sources with finds what matching
// the glob against every file finds, in the files' order: literal paths,
// folders, a trailing ** (which matches the folder's own name too), a
// leading **, wildcards in the first and in a later segment, and a prefix
// that is another folder's prefix.
func TestFileIndexMatchesEveryFile(t *testing.T) {
	files := []string{
		"internal/health/score.go", "internal/health", "internal/healthx/a.go",
		"cmd/issue-cli/main.go", "cmd/issue-cli/templates/workflow/default.yaml",
		"internal/health/sub/deep_test.go", "README.md", "docs/a.md", "a",
		"cmd/issue-cli/cmd_ship.go", "internal/tracker/x.go", "internal/tracker/y_test.go",
	}
	globs := []string{
		"internal/health/**", "internal/health", "internal/health/score.go", "internal/health/",
		"**/*.go", "**", "*", "cmd/*/main.go", "cmd/issue-cli/cmd_*.go", "internal/*/x.go",
		"internal/heal*/**", "README.md", "nothing/here", "internal/tracker/[xy]*.go", "a", "/a/",
	}
	idx := newFileIndex(files)
	for _, g := range globs {
		var want []string
		for _, f := range files {
			if MatchSource(g, f) {
				want = append(want, f)
			}
		}
		if got := idx.match(g); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: index found %v, every file %v", g, got, want)
		}
	}
}
