package tracker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// leadDeptProject is a project at dir with a Marketing department on its own
// workflow file and role prompt.
func leadDeptProject(t *testing.T, role string) *Project {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "issues"), 0o755); err != nil {
		t.Fatal(err)
	}
	if role != "" {
		if err := os.MkdirAll(filepath.Join(dir, "departments"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "departments", "marketing.md"), []byte(role), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &Project{Slug: "acme", Name: "Acme", IssueDir: filepath.Join(dir, "issues"), Departments: []Department{{
		Name: "Marketing", Systems: []string{"SEO"}, Mission: "Every site refreshed weekly", Role: "SEO and content",
		Prompt: "departments/marketing.md", Workflow: "workflows/marketing.yaml",
		Goals: []Goal{{ID: "pages"}},
	}}}
}

func TestDepartmentPromptSection(t *testing.T) {
	proj := leadDeptProject(t, "You write local SEO pages.")
	seo := &Issue{Slug: "seo/acme-faq", System: "SEO"}
	got := DepartmentPromptSection(proj, seo)
	for _, want := range []string{
		"## Your department", "You work for Marketing. Mission: Every site refreshed weekly",
		"- Role: SEO and content", "- Workflow: marketing.yaml", "issue-cli goals marketing",
		"issue-cli output add --issue seo/acme-faq", "### Role (departments/marketing.md)", "You write local SEO pages.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("section lacks %q:\n%s", want, got)
		}
	}
	if s := DepartmentPromptSection(proj, &Issue{Slug: "engine/bug", System: "Engine"}); s != "" {
		t.Errorf("Product issue got a section:\n%s", s)
	}
}

func TestDepartmentPromptSection_MissingAndLongPrompt(t *testing.T) {
	proj := leadDeptProject(t, "")
	seo := &Issue{Slug: "seo/x", System: "SEO"}
	if got := DepartmentPromptSection(proj, seo); !strings.Contains(got, "not found; issue-cli department show marketing") {
		t.Errorf("missing prompt:\n%s", got)
	}

	proj = leadDeptProject(t, strings.Repeat("word ", RolePromptMax))
	got := DepartmentPromptSection(proj, seo)
	if !strings.Contains(got, "[cut at 8 KB") || len(got) > RolePromptMax+2000 {
		t.Errorf("long prompt not cut (len %d):\n%s", len(got), got[len(got)-300:])
	}
}

// The gate bridge's rule reaches the worker: a department with a partner
// gets a Partner bullet saying the partner's approval waits for the
// owner's D-n, in the adapter's words when it has some.
func TestDepartmentPromptSectionPartner(t *testing.T) {
	proj := leadDeptProject(t, "")
	seo := &Issue{Slug: "seo/x", System: "SEO"}
	if got := DepartmentPromptSection(proj, seo); strings.Contains(got, "- Partner:") {
		t.Fatalf("no partner, yet a bullet:\n%s", got)
	}
	proj.Departments[0].Partner = &Partner{Name: "Studio", Adapter: "studio", Path: "/opt/studio"}
	defer func(old func(Partner, string, string) string) { PartnerApprovalHow = old }(PartnerApprovalHow)
	PartnerApprovalHow = nil
	got := DepartmentPromptSection(proj, seo)
	for _, want := range []string{
		"- Partner: Studio (adapter studio, checkout /opt/studio).",
		"which records a D-n on this issue (ref partner-approved:<stage> or partner-sent-back:<stage>)",
		"Only then write the partner's approval of <stage> the way its guide says, quoting <D-n ref>; never without that D-n",
		"issue-cli show seo/x",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("bullet lacks %q:\n%s", want, got)
		}
	}
	PartnerApprovalHow = func(_ Partner, stage, ref string) string { return "set approved on " + stage + " citing " + ref }
	if got := DepartmentPromptSection(proj, seo); !strings.Contains(got, "Only then set approved on <stage> citing <D-n ref>; never without") {
		t.Errorf("the adapter's words are not used:\n%s", got)
	}
}

// Video's and Marketing's briefings carry the project's brand profile
// (departments/brand.yaml), each with its own legal lines; with no profile
// they name brand init, with a broken one each field and brand check;
// Product's issues get none of it.
func TestDepartmentBriefsReadTheBrandProfile(t *testing.T) {
	proj := leadDeptProject(t, "")
	proj.Departments = append(proj.Departments, Department{Name: "Video", Systems: []string{"Reels"}})
	root := proj.Root()
	video := &Issue{Slug: "reels/spring", System: "Reels"}
	seo := &Issue{Slug: "seo/x", System: "SEO"}

	for _, is := range []*Issue{video, seo} {
		if got := DepartmentPromptSection(proj, is); !strings.Contains(got, "No brand profile yet (departments/brand.yaml): issue-cli brand init") {
			t.Errorf("%s: no-profile line missing:\n%s", is.Slug, got)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "departments"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "departments", "brand.yaml"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`version: 1
name: Orchard
voice:
  tone: Warm and plain
  pronunciation: [{word: Orchard, say: Or-churd, voice: narrator}]
usp: [Plans the week in two minutes]
icp: [{who: Busy parents}]
legal:
  disclaimers:
    - {text: Not medical advice., for: [video]}
    - {text: Prices include VAT., for: [marketing]}
`)
	v, m := DepartmentPromptSection(proj, video), DepartmentPromptSection(proj, seo)
	for _, got := range []string{v, m} {
		for _, want := range []string{"### Brand profile (departments/brand.yaml)", "- Brand: Orchard", "- Voice: Warm and plain", "- USP: Plans the week", "  - Busy parents"} {
			if !strings.Contains(got, want) {
				t.Errorf("brief lacks %q:\n%s", want, got)
			}
		}
	}
	if !strings.Contains(v, `Orchard → "Or-churd" (narrator)`) || !strings.Contains(v, "Not medical advice.") || strings.Contains(v, "Prices include VAT.") {
		t.Errorf("video brief's pronunciation or legal lines wrong:\n%s", v)
	}
	if !strings.Contains(m, "Prices include VAT.") || strings.Contains(m, "Not medical advice.") {
		t.Errorf("marketing brief's legal lines wrong:\n%s", m)
	}

	write("version: 1\nname: Orchard\nvoice: {tone: Warm}\nusp: [x]\nicp: [{problem: no time}]\n")
	if got := DepartmentPromptSection(proj, video); !strings.Contains(got, "is invalid, so none of it is carried here: icp[0].who: missing") || strings.Contains(got, "- Brand: Orchard") {
		t.Errorf("broken profile:\n%s", got)
	}
	if s := DepartmentPromptSection(proj, &Issue{Slug: "engine/bug", System: "Engine"}); s != "" {
		t.Errorf("Product issue got a section:\n%s", s)
	}
}
