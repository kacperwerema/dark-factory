package tracker

import (
	"reflect"
	"strconv"
	"strings"
)

// SchemaFieldDoc describes one YAML field in a workflow struct.
type SchemaFieldDoc struct {
	Name        string
	Type        string
	Description string
	Optional    bool
}

// SchemaSection groups fields for a single workflow type.
type SchemaSection struct {
	Path   string // e.g. "statuses[]"
	Title  string // struct name, e.g. "WorkflowStatus"
	Fields []SchemaFieldDoc
}

// SchemaNamedDoc describes a named value (action type or validation rule) that
// lives in a switch statement rather than a struct field.
type SchemaNamedDoc struct {
	Name        string
	Description string
}

// WorkflowActionTypes lists every action.type value honored by
// transitionActions / BuildTransitionPreview. Kept next to the switch so a new
// type must be documented here or reviewers will notice the drift.
var WorkflowActionTypes = []SchemaNamedDoc{
	{Name: "validate", Description: "Run a validation rule (see 'Validation rules'); blocks the transition on failure"},
	{Name: "require_human_approval", Description: "Require the issue to be human-approved for the target status before transitioning"},
	{Name: "append_section", Description: "Append a '## <title>' section with the given body; when a '## <title>' section already exists, add only the body's checkboxes it lacks (ticked boxes keep their ticks), and only if a section_checkboxes_checked (or all_checkboxes_checked) rule gates it: an ungated section that already has boxes is the author's and gets none. A new section whose id prefix a playtest session for the issue already uses (TP1, TP2, …) starts with one box per such step, so its own boxes number after them"},
	{Name: "inject_prompt", Description: "Inject prompt text into the agent's entry guidance on this transition"},
	{Name: "set_fields", Description: "Set or clear a frontmatter field (field=assignee|priority|status|human_approval, value=\"\" to clear)"},
}

// WorkflowValidationRules is the one list of validation rules: KnownRule,
// lint, the station editor, the catalog guard, process schema and the
// timeline read it, and a rule's "since <YYYY-MM-DD>" argument here is what
// ruleTakesSince sees. internal/tracker/rule_registry_test.go fails when
// checkRule, validations.Registry, a summary or docs/workflow.md disagrees
// with it. The first block is the legacy colon-string shorthand; the second
// block is the structured-action form (one validator per file under
// internal/tracker/validations/), which uses companion fields on
// transitions[].actions[] (field, values, pattern, section, etc.).
var WorkflowValidationRules = []SchemaNamedDoc{
	{Name: "body_not_empty", Description: "Issue body must contain non-whitespace content"},
	{Name: "has_checkboxes", Description: "Body must contain at least one '- [ ]' or '- [x]' checkbox anywhere"},
	{Name: "section_has_checkboxes: <Title>", Description: "Named '## <Title>' section must contain at least one checkbox"},
	{Name: "criteria_checkboxes: <Title>", Description: "Every list item in '## <Title>' is a checkbox, and none still has the text the workflow's append_section put there"},
	{Name: "criteria_proven: since <YYYY-MM-DD>", Description: "Every Acceptance Criteria box has a proof link that passes its check (issue-cli prove); issues created before the date, and issues without criteria, pass"},
	{Name: "commits_reference_issue", Description: "One of the work branch's own commits references the issue: its subject names the slug (chore(merge): main into <slug>) or a 'Refs: <slug>' line in its message does"},
	{Name: "has_output: <kind>", Description: "The outputs shelf has an output for the issue (issue-cli output add --issue <slug>) of the given kind (any kind when omitted) that isn't rejected and whose file is still there"},
	{Name: "outputs_approved: <kind>", Description: "The issue has an output on the shelf (of the given kind, any kind when omitted) that the owner approved or that is published, and none still in review: a revision puts an output back in review, so the gate waits for the newest version's approval"},
	{Name: "handoff_answered: <department>", Description: "A handoff to that department filed for the issue (issue-cli handoff <department> --for <slug>) is done; a declined, parked or open one doesn't answer it. With action.paths (globs), it holds only when the work branch's own changes match one; a branch it can't read holds too. YOLO doesn't pass it: the answer is the department's done issue"},
	{Name: "critique", Description: "The newest fresh-critic run from the current status (issue-cli critique <slug>) has no blocks finding, didn't fail, or the owner overrode it; the critique: block says how the critic starts"},
	{Name: "decisions_cited: since <YYYY-MM-DD>", Description: "'## Design' cites every hard decision in force for the issue at its status (<slug>#D-n), or sets one aside with a line 'n/a <ref>: <why>'; the issue's own decisions, soft ones and issues created before the date pass. Under YOLO a hold passes and posts a yolo-hold: comment for review"},
	{Name: "decision_unchallenged: since <YYYY-MM-DD>", Description: "No open challenge this issue made on a decision (issue-cli decision challenge) waits for the owner's answer; it holds only the challenger's own issue, never one that cites or touches the decision. Under YOLO a hold passes and posts a yolo-hold: comment for review"},
	{Name: "citations_current: since <YYYY-MM-DD>", Description: "No decision ref the body cites (outside its own '## Decisions' and '(replaces …)') is replaced or expired; the refusal names the replacer. Issues created before the date pass"},
	{Name: "decisions_respected: since <YYYY-MM-DD>", Description: "When the work branch's own changes (three-dot diff from its merge-base with main) touch the paths: of an active hard decision, whatever its scope or at:, the body cites that ref (an 'n/a <ref>' line doesn't count) and the issue has no open challenge of its own on it. No recorded base or branch: passes with a warning. Issues created before the date pass. Under YOLO a hold passes and posts a yolo-hold: comment for review"},
	{Name: "has_assignee", Description: "Issue must have a non-empty assignee"},
	{Name: "all_checkboxes_checked", Description: "Every checkbox in the body must be checked; 'all_checkboxes_checked: except owner' leaves out the boxes only the owner ticks (Human Testing, or marked \"(owner)\")"},
	{Name: "section_checkboxes_checked: <Title>", Description: "'## <Title>' section must exist with at least one checkbox, and every checkbox in it must be checked"},
	{Name: "has_test_plan", Description: "Body must contain '## Test Plan' with '### Automated' and '### Manual' subsections"},
	{Name: "has_comment_prefix: <prefix>", Description: "At least one comment must start with the given prefix (e.g. 'tests:', 'docs:')"},
	{Name: "approved_for: <status>", Description: "Issue must be human-approved for the given status"},
	{Name: "human_approval: <status>", Description: "Alias for 'approved_for: <status>'"},

	// Structured validators — populate companion fields on the action.
	{Name: "field_present", Description: "Frontmatter key (action.field) exists on the issue"},
	{Name: "field_not_empty", Description: "Frontmatter key (action.field) exists and has a non-blank value"},
	{Name: "field_in", Description: "Frontmatter key (action.field) value is one of action.values"},
	{Name: "field_matches", Description: "Frontmatter key (action.field) value matches Go RE2 regex action.pattern"},
	{Name: "has_label", Description: "Issue labels contain the name in action.field"},
	{Name: "has_any_label", Description: "Issue has at least one label"},
	{Name: "has_pr_url", Description: "Frontmatter \"pr\" is a github pull request URL"},
	{Name: "linked_issue_in_status", Description: "Issue referenced by action.ref_key (frontmatter key holding a slug) has status action.linked_status"},
	{Name: "children_closed", Description: "Every child of the issue (the issues naming it in parent:) is in a closing status: action.values when set, else done, parked or obsolete. An issue with no children passes"},
	{Name: "has_section", Description: "Body contains a '## <action.section>' heading"},
	{Name: "section_min_length", Description: "Section '## <action.section>' has at least action.min non-whitespace chars"},
	{Name: "section_min_links", Description: "Section '## <action.section>' has at least action.min distinct http(s) links (a trailing slash or full stop doesn't make a new one)"},
	{Name: "section_max_length", Description: "Section '## <action.section>' has at most action.max non-whitespace chars (missing section passes)"},
	{Name: "no_todo_markers", Description: "Body contains no whole-word TODO or FIXME markers"},
	{Name: "file_exists", Description: "File action.path, relative to the project root (or the issues folder for a path starting with <issues>/), exists and isn't empty; templated with {{slug}}/{{number}}/{{repo}}/{{system}}/{{department}}; runs no shell"},
	{Name: "reel_legal_check", Description: "A reel's '## <action.section>' (Script by default), its '## Legal check' declarations and the storyboard they name meet the legal floor in the rules file at action.path (departments/{{department}}/reel-legal.yaml by default): no unauthorised nutrition or health claim, licensed music, an AI label on AI content, no testimonial, a presenter persona and written consent for a face, no implied trademark endorsement; a missing rules file holds; runs no shell"},
	{Name: "command_succeeds", Description: "Shell command in action.command exits 0; templated with {{slug}}/{{number}}/{{repo}}/{{system}}; requires top-level allow_shell=true"},
}

// WorkflowSchemaSections returns the YAML schema for workflow.yaml, derived by
// reflecting the struct tags on the workflow types. It walks every field from
// WorkflowConfig down, so a struct reached through a `yaml:"..."` field gets
// its own section without anyone listing it, and a new field on any of them
// surfaces here automatically: the CLI docs cannot drift from the parser. A
// struct reached by more than one path is listed once, at the first path the
// walk (field order, depth first) finds.
func WorkflowSchemaSections() []SchemaSection {
	var out []SchemaSection
	seen := map[reflect.Type]bool{}
	var walk func(path string, t reflect.Type)
	walk = func(path string, t reflect.Type) {
		t = schemaDeref(t)
		if t.Kind() != reflect.Struct || seen[t] {
			return
		}
		fields := schemaFieldsOf(t)
		if len(fields) == 0 {
			return
		}
		seen[t] = true
		if path == "" {
			out = append(out, SchemaSection{Path: "(top level)", Title: t.Name(), Fields: fields})
		} else {
			out = append(out, SchemaSection{Path: path, Title: t.Name(), Fields: fields})
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, ok := schemaYAMLName(f)
			if !ok {
				continue
			}
			child := name
			if path != "" {
				child = path + "." + name
			}
			ft := schemaDeref(f.Type)
			for {
				switch ft.Kind() {
				case reflect.Slice, reflect.Array:
					child += "[]"
					ft = schemaDeref(ft.Elem())
					continue
				case reflect.Map:
					child += "[<name>]"
					ft = schemaDeref(ft.Elem())
					continue
				}
				break
			}
			walk(child, ft)
		}
	}
	walk("", reflect.TypeOf(WorkflowConfig{}))
	return out
}

func schemaDeref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t
}

// schemaYAMLName is a field's workflow.yaml key, false when it has none.
func schemaYAMLName(f reflect.StructField) (string, bool) {
	yamlTag := f.Tag.Get("yaml")
	if yamlTag == "" || yamlTag == "-" {
		return "", false
	}
	name := strings.TrimSpace(strings.Split(yamlTag, ",")[0])
	return name, name != ""
}

func schemaFieldsOf(t reflect.Type) []SchemaFieldDoc {
	var out []SchemaFieldDoc
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, ok := schemaYAMLName(f)
		if !ok {
			continue
		}
		optional := false
		for _, p := range strings.Split(f.Tag.Get("yaml"), ",")[1:] {
			if strings.TrimSpace(p) == "omitempty" {
				optional = true
			}
		}
		out = append(out, SchemaFieldDoc{
			Name:        name,
			Type:        schemaTypeName(f.Type),
			Description: schemaDescription(f.Tag.Get("desc")),
			Optional:    optional,
		})
	}
	return out
}

// schemaDescription fills a desc tag's {{…}} names: a struct tag is a literal,
// so one that repeats a phrase with one source names it.
func schemaDescription(desc string) string {
	return strings.NewReplacer(
		"{{red-rounds-what-counts}}", RedRoundsWhatCounts,
		"{{default-max-red-rounds}}", strconv.Itoa(DefaultMaxRedRounds),
	).Replace(desc)
}

func schemaTypeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Ptr:
		return schemaTypeName(t.Elem())
	case reflect.Slice, reflect.Array:
		return "list<" + schemaTypeName(t.Elem()) + ">"
	case reflect.Map:
		return "map<" + schemaTypeName(t.Key()) + "," + schemaTypeName(t.Elem()) + ">"
	case reflect.Struct:
		return t.Name()
	case reflect.Bool:
		return "bool"
	case reflect.String:
		return "string"
	default:
		if t.Kind() >= reflect.Int && t.Kind() <= reflect.Int64 {
			return "int"
		}
		if t.Kind() >= reflect.Uint && t.Kind() <= reflect.Uint64 {
			return "int"
		}
		if t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64 {
			return "float"
		}
		return t.Kind().String()
	}
}
