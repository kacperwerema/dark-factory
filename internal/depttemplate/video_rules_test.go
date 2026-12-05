package depttemplate

import (
	"regexp"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
	"github.com/kacperwerema/dark-factory/internal/privacy"
)

// TestVideoTemplateRulesHaveNoProjectNames (AC1): the Video template's
// role lists the general reel rules, each with how it is checked (a reel
// qa check or a review step), and nothing of one project's: none of the
// owner's private names (the leak scan's list, when there is one), no
// voice id, no brand mark, no copy in another language.
func TestVideoTemplateRulesHaveNoProjectNames(t *testing.T) {
	data, err := templates.FS.ReadFile("departments/video/role.md")
	if err != nil {
		t.Fatal(err)
	}
	role := string(data)
	_, rules, ok := strings.Cut(role, "\n## Reel rules\n")
	if !ok {
		t.Fatal("role.md has no ## Reel rules section")
	}
	rules, _, _ = strings.Cut(rules, "\n## ")
	flat := strings.Join(strings.Fields(rules), " ")
	for _, want := range []string{
		"reel qa: `voice-pace`", "reel qa: `repeated-shot`", "reel qa: `frozen-frames`",
		"reel qa: `ending` (`end_text`)", "reel qa: `ending`.", "qa: `ai-label`",
		"2.0-2.2 words a second", "What the voice counts, the picture shows",
		"physically right", "state the real sampling", "large text",
		"credit budget per reel", "docs/reels.md#review-steps", "docs/reels.md#qa",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("## Reel rules lacks %q", want)
		}
	}
	// The leak scan's list is the owner's, outside the repository: on a
	// machine without one, leak-check and this part both have nothing to
	// look for.
	if names, _ := privacy.PrivateNames(); len(names) > 0 {
		if hits := privacy.ScanText(role, names); len(hits) > 0 {
			t.Errorf("role.md names a private project: %v", hits)
		}
	}
	for _, bad := range []struct{ what, re string }{
		{"a voice id", `\b[A-Za-z0-9]{20}\b`},
		{"a brand mark", `[®™]`},
		{"letters of another language", `[ąćęłńóśźżÀ-ÿ]`},
		{"a quote of the owner's", `\(".+"\)`},
	} {
		if m := regexp.MustCompile(bad.re).FindString(rules); m != "" {
			t.Errorf("## Reel rules holds %s: %q", bad.what, m)
		}
	}
}
