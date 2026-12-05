package tracker_test

// Fuzz targets for the parsers that read and write the owner's files: an
// issue's frontmatter, its D-n decision lines, its checklists and
// workflow.yaml. Their seed corpora are committed under testdata/fuzz/<name>/
// (the $, newline and CRLF cases), so a plain go test runs every seed;
// make fuzz-smoke fuzzes each target for 10 s on local CI's slow tier
// (docs/testing.md#fuzz-targets).

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// fuzzIssueBase is the issue every FuzzParseIssue input is written into: it
// already holds each key the writers set, so the replace path (where the
// 0.53 fix took a value's $1 for a regexp group) runs as well as the append.
const fuzzIssueBase = "---\n" +
	"title: \"Old title\"\n" +
	"status: idea\n" +
	"assignee: someone\n" +
	"labels:\n  - old\n" +
	"note: \"old note\"\n" +
	"---\n\n## Brief\n\nThe body stays as it is.\n"

// FuzzParseIssue writes a title, a scalar, a label and a set-meta field
// through the issue writers and reads the file back: each value reads back
// exactly as written, the body is untouched, and a second write of the same
// values leaves the file byte for byte the same. A write that refuses (the
// YAML would not parse) leaves the file as it was.
func FuzzParseIssue(f *testing.F) {
	f.Add("A $1 title with ${x}", "agent-$0", "label $&", "note \\1")
	f.Fuzz(func(t *testing.T, title, value, label, note string) {
		path := filepath.Join(t.TempDir(), "issue.md")
		if err := os.WriteFile(path, []byte(fuzzIssueBase), 0o644); err != nil {
			t.Fatal(err)
		}
		write := func() error {
			if err := tracker.UpdateIssueFrontmatter(path, tracker.IssueUpdate{
				Title: &title, Assignee: &value, Labels: []string{label},
			}); err != nil {
				return err
			}
			return tracker.SetFrontmatterField(path, "note", note, false)
		}
		if err := write(); err != nil {
			if got := readFile(t, path); got != fuzzIssueBase {
				// The first writer may have landed before the second
				// refused; it must still have left a file that parses.
				if _, perr := tracker.ParseIssue("issue.md", []byte(got)); perr != nil {
					t.Fatalf("a refused write left a broken file: %v\n%s", perr, got)
				}
			}
			return
		}
		first := readFile(t, path)
		issue, err := tracker.ParseIssue("issue.md", []byte(first))
		if err != nil {
			t.Fatalf("written file does not parse: %v\n%s", err, first)
		}
		if issue.Title != title {
			t.Errorf("title: wrote %q, read %q", title, issue.Title)
		}
		if issue.Assignee != value {
			t.Errorf("assignee: wrote %q, read %q", value, issue.Assignee)
		}
		if !slices.Equal(issue.Labels, []string{label}) {
			t.Errorf("labels: wrote %q, read %q", []string{label}, issue.Labels)
		}
		if got, ok := extraField(issue, "note"); !ok || got != note {
			t.Errorf("note: wrote %q, read %q (present %v)", note, got, ok)
		}
		if issue.Status != "idea" {
			t.Errorf("status changed to %q", issue.Status)
		}
		if !strings.HasSuffix(first, "\n---\n\n## Brief\n\nThe body stays as it is.\n") {
			t.Errorf("body changed:\n%s", first)
		}
		if err := write(); err != nil {
			t.Fatalf("second write of the same values refused: %v", err)
		}
		if second := readFile(t, path); second != first {
			t.Errorf("second write changed the file:\n--- first\n%s\n--- second\n%s", first, second)
		}
	})
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func extraField(issue *tracker.Issue, key string) (string, bool) {
	for _, ef := range issue.ExtraFields {
		if ef.Key == key {
			return ef.Value, !ef.IsList
		}
	}
	return "", false
}

// FuzzParseDecisionLines renders a decision the way decide writes it and
// parses the line back: how, text, quote and refs read back as written
// (after the writer's one-line folding). Any body parses without a panic,
// and each line ParseDecisions returns parses again to the same decision.
func FuzzParseDecisionLines(f *testing.F) {
	f.Add("Keep $1 as written", "owner", "", "N-26", "## Decisions\n\n- **D-1** · 2026-11-29 · owner: x\n")
	// Each would read back as another part of the line; ValidateNewDecision
	// refuses it.
	f.Add("Write {hard}", "", "", "", "")
	f.Add("Use the cache (replaces D-1)", "", "", "", "")
	f.Add("Do it (ref N-2)", "", "", "", "")
	f.Add(`Name it, "x"`, "", "", "", "")
	f.Add("Pick A (also considered: B)", "", "", "", "")
	f.Add("Pick A", "deferred · lead", "", "", "")
	f.Add("...", "", "go", "", "")
	// Each reads back as written.
	f.Add("Use X (for now)", "", "", "", "")
	f.Add("Keep {from: marketing, to: product}", "", "", "", "")
	f.Add("Do it", "", "yes (ref N-2)", "N-2", "")
	f.Fuzz(func(t *testing.T, text, how, quote, ref, body string) {
		checkDecisionBody(t, body)

		d := tracker.NewDecision{Text: text, How: how, Quote: quote}
		if ref != "" {
			d.Refs = []string{ref}
		}
		if tracker.ValidateNewDecision(d) != nil {
			return
		}
		if !decisionRoundTrips(d) {
			return
		}
		day := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
		line := tracker.RenderDecisionLine("D-7", d, day)
		got := tracker.ParseDecisions("sys/x", "## Decisions\n\n"+line+"\n")
		if len(got) != 1 {
			t.Fatalf("rendered line does not parse: %q", line)
		}
		dec := got[0]
		wantHow := oneLine(how)
		if wantHow == "" {
			wantHow = "recorded by agent"
		}
		wantText, wantQuote := oneLine(text), oneLine(quote)
		if wantQuote != "" {
			wantText = strings.TrimSpace(strings.TrimRight(wantText, "."))
		}
		if dec.ID != "D-7" || dec.How != wantHow || dec.Text != wantText || dec.Quote != wantQuote {
			t.Errorf("line %q\nread  id %q how %q text %q quote %q\nwant  id D-7 how %q text %q quote %q",
				line, dec.ID, dec.How, dec.Text, dec.Quote, wantHow, wantText, wantQuote)
		}
		var wantRefs []string
		if ref != "" {
			wantRefs = []string{strings.TrimSpace(ref)}
		}
		if !slices.Equal(dec.Refs, wantRefs) {
			t.Errorf("line %q: refs %q, want %q", line, dec.Refs, wantRefs)
		}
	})
}

// decisionRoundTrips leaves out the decisions whose parts are not valid
// UTF-8 (the writer keeps the bytes, the comparison would not). A text or
// how that would read back as another part of the line (an attribute group,
// a replaces, ref or also-considered part, a quote, the deferred marker) is
// refused by ValidateNewDecision, so it never reaches the comparison.
func decisionRoundTrips(d tracker.NewDecision) bool {
	return utf8Valid(oneLine(d.Text) + oneLine(d.How) + oneLine(d.Quote) + strings.Join(d.Refs, ""))
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "�") == s }

// oneLine is the writer's folding: whitespace runs, newlines included, to
// one space, trimmed.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// checkDecisionBody parses any body: each decision found parses again, from
// its own Raw line, to the same decision, and its attribute offset is inside
// that line.
func checkDecisionBody(t *testing.T, body string) {
	t.Helper()
	for _, d := range tracker.ParseDecisions("sys/x", body) {
		if d.AttrsAt > len(d.Raw) {
			t.Errorf("AttrsAt %d past the end of %q", d.AttrsAt, d.Raw)
		}
		again := tracker.ParseDecisions("sys/x", "## Decisions\n\n"+d.Raw+"\n")
		if len(again) != 1 || !reflect.DeepEqual(again[0], d) {
			t.Errorf("line %q parses differently on its own:\n%+v\n%+v", d.Raw, d, again)
		}
	}
}

// FuzzParseChecklist lists any body's boxes and ticks each open one by
// index: the tick changes that one line only, every box keeps its id and
// section, the ticked box reads as checked and a tick of a ticked box is a
// no-op. CRLF bodies keep their \r.
func FuzzParseChecklist(f *testing.F) {
	f.Add("## Acceptance criteria\r\n- [ ] one $1\r\n- [x] two\r\n")
	f.Fuzz(func(t *testing.T, body string) {
		items := tracker.ListCheckboxes(body)
		total, checked := tracker.CountCheckboxes(body)
		open := 0
		for _, it := range items {
			if !it.Checked {
				open++
			}
		}
		if total != len(items) || checked != total-open {
			t.Fatalf("CountCheckboxes %d/%d, ListCheckboxes %d boxes %d open", total, checked, len(items), open)
		}
		lines := strings.Split(body, "\n")
		for n, it := range items {
			nb, got, already, ok := tracker.CheckByIndex(body, "", n+1)
			if !ok || got.ID != it.ID || got.Line != it.Line {
				t.Fatalf("CheckByIndex(%d) = %+v ok %v, want %+v", n+1, got, ok, it)
			}
			if already != it.Checked {
				t.Fatalf("box %d: already %v, listed checked %v", n+1, already, it.Checked)
			}
			if it.Checked {
				if nb != body {
					t.Fatalf("ticking ticked box %d changed the body", n+1)
				}
				continue
			}
			nl := strings.Split(nb, "\n")
			if len(nl) != len(lines) {
				t.Fatalf("tick of box %d changed the line count %d → %d", n+1, len(lines), len(nl))
			}
			for i := range lines {
				if i != it.Line && nl[i] != lines[i] {
					t.Fatalf("tick of box %d (line %d) changed line %d: %q → %q", n+1, it.Line, i, lines[i], nl[i])
				}
			}
			if strings.HasSuffix(lines[it.Line], "\r") != strings.HasSuffix(nl[it.Line], "\r") {
				t.Fatalf("tick of box %d dropped or added a \\r: %q → %q", n+1, lines[it.Line], nl[it.Line])
			}
			after := tracker.ListCheckboxes(nb)
			if len(after) != len(items) {
				t.Fatalf("tick of box %d: %d boxes → %d", n+1, len(items), len(after))
			}
			for k := range items {
				if after[k].ID != items[k].ID || after[k].Section != items[k].Section || after[k].Text != items[k].Text {
					t.Fatalf("tick of box %d moved box %d: %+v → %+v", n+1, k+1, items[k], after[k])
				}
				if want := items[k].Checked || k == n; after[k].Checked != want {
					t.Fatalf("tick of box %d: box %d checked %v, want %v", n+1, k+1, after[k].Checked, want)
				}
			}
		}
	})
}

// FuzzLoadWorkflow loads any bytes as workflow.yaml: no panic, an error or a
// config, and a config whose Clone lints the same as itself and whose second
// load (from the cache) lints the same as the first.
func FuzzLoadWorkflow(f *testing.F) {
	f.Add([]byte("statuses:\n  - name: idea\n  - name: done\ntransitions:\n  - from: idea\n    to: done\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		path := filepath.Join(t.TempDir(), "workflow.yaml")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := tracker.LoadWorkflow(path)
		if err != nil {
			return
		}
		lint := cfg.Lint()
		if got := cfg.Clone().Lint(); !slices.Equal(got, lint) {
			t.Errorf("Clone lints differently:\n%q\n%q", lint, got)
		}
		_ = cfg.StatusNames()
		for _, s := range cfg.Statuses {
			_ = tracker.IsClosedStatus(cfg, s.Name)
		}
		again, err := tracker.LoadWorkflow(path)
		if err != nil {
			t.Fatalf("second load failed: %v", err)
		}
		if got := again.Lint(); !slices.Equal(got, lint) {
			t.Errorf("second load lints differently:\n%q\n%q", lint, got)
		}
	})
}
