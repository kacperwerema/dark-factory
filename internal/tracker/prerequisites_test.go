package tracker

import (
	"os"
	"path/filepath"
	"testing"
)

// A department issue's {{department}} paths are filled in; a file another
// type ends on holds it, a file only its own type checks (a funnel review's
// metrics file, written in research) and a path naming the issue never do;
// a gate behind the issue's status no longer counts.
func TestMissingPrerequisites(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("workflow.yaml", `statuses:
  - name: "brief"
  - name: "research"
  - name: "draft"
  - name: "done"
transitions:
  - from: "brief"
    to: "draft"
    actions:
      - type: "validate"
        rule: "file_exists"
        path: "departments/{{department}}/brand.md"
types:
  post:
    path: [brief, draft, done]
  foundation:
    path: [research, done]
    transitions:
      - from: "research"
        to: "done"
        actions:
          - type: "validate"
            rule: "file_exists"
            path: "departments/{{department}}/brand.md"
  funnel:
    path: [research, done]
    transitions:
      - from: "research"
        to: "done"
        actions:
          - type: "validate"
            rule: "file_exists"
            path: "<issues>/.goals/{{department}}/funnel.json"
          - type: "validate"
            rule: "file_exists"
            path: "notes/{{slug}}.md"
`)
	issue := func(name, typ, status string) *Issue {
		return &Issue{Slug: name, Type: typ, Status: status, ExtraFields: []ExtraField{{Key: "department", Value: "Marketing"}}}
	}
	proj := &Project{Slug: "p", IssueDir: filepath.Join(root, "issues"), WorkDir: root, WorkflowFile: filepath.Join(root, "workflow.yaml"),
		Departments: []Department{{Name: "Marketing"}}}

	got := MissingPrerequisites(proj, issue("post", "post", "brief"))
	if len(got) != 1 || got[0] != (MissingPrerequisite{Path: "departments/marketing/brand.md", From: "brief", To: "draft", Writer: "foundation"}) {
		t.Fatalf("post at brief = %+v", got)
	}
	for _, is := range []*Issue{issue("found", "foundation", "research"), issue("funnel", "funnel", "research"), issue("post", "post", "draft")} {
		if got := MissingPrerequisites(proj, is); len(got) != 0 {
			t.Errorf("%s at %s = %+v, want none", is.Slug, is.Status, got)
		}
	}
	write("departments/marketing/brand.md", "  \n")
	if got := MissingPrerequisites(proj, issue("post", "post", "brief")); len(got) != 1 {
		t.Fatalf("an empty brand.md still holds: %+v", got)
	}
	write("departments/marketing/brand.md", "# Brand\n")
	if got := MissingPrerequisites(proj, issue("post", "post", "brief")); len(got) != 0 {
		t.Fatalf("brand.md written: %+v", got)
	}
}
