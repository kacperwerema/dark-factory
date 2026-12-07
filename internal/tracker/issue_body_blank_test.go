package tracker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBodyWritesKeepTheSeparatorAfterTheFrontmatter: an append (UpdateIssueBody)
// and a whole-body update (UpdateIssueFrontmatter with Body) keep the line
// between the frontmatter and the body as the file had it: the blank line
// create writes stays, so the body's lines don't move up by one, and a file
// without one isn't given one.
func TestBodyWritesKeepTheSeparatorAfterTheFrontmatter(t *testing.T) {
	const fm = "---\ntitle: \"T\"\nstatus: \"idea\"\n---\n"
	for _, tc := range []struct{ name, sep string }{{"blank", "\n"}, {"none", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "t.md")
			if err := os.WriteFile(file, []byte(fm+tc.sep+"## Brief\n\nWhy.\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, _, err := UpdateIssueBody(file, func(body string) (string, bool, error) {
				return body + "\n\n## Notes\n\nMore.", true, nil
			}); err != nil {
				t.Fatal(err)
			}
			if got, want := readString(t, file), fm+tc.sep+"## Brief\n\nWhy.\n\n## Notes\n\nMore.\n"; got != want {
				t.Fatalf("after append:\n%q\nwant\n%q", got, want)
			}
			body := "## Brief\n\nNew."
			if err := UpdateIssueFrontmatter(file, IssueUpdate{Body: &body}); err != nil {
				t.Fatal(err)
			}
			if got, want := readString(t, file), fm+tc.sep+body+"\n"; got != want {
				t.Fatalf("after update --body:\n%q\nwant\n%q", got, want)
			}
		})
	}
}

// TestCreateThenAppendKeepsTheBodyOnItsLine: the body's first line is on the
// same file line before and after a body write to a created issue.
func TestCreateThenAppendKeepsTheBodyOnItsLine(t *testing.T) {
	file, _, err := CreateIssueFileOpts(t.TempDir(), CreateIssueOpts{Title: "T", Body: "## Brief\n\nWhy."})
	if err != nil {
		t.Fatal(err)
	}
	before := BodyFirstLine(readString(t, file))
	if _, _, err := UpdateIssueBody(file, func(body string) (string, bool, error) {
		return body + "\n\n## Notes", true, nil
	}); err != nil {
		t.Fatal(err)
	}
	after := readString(t, file)
	if got := BodyFirstLine(after); got != before {
		t.Fatalf("body moved from line %d to %d:\n%s", before, got, after)
	}
	if !strings.Contains(after, "---\n\n## Brief") {
		t.Fatalf("blank line after the frontmatter dropped:\n%q", after)
	}
}

func readString(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
