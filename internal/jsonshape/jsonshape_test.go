package jsonshape

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfFlattensAndDiffFinds(t *testing.T) {
	got, err := Of([]byte(`{"a":"x","n":1,"l":[{"id":"1","o":null},{"id":"2","o":true}],"m":{"in progress":{"c":2}},"e":[]}`), []string{"m"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{".": "object", "a": "string", "n": "number", "l": "array", "l[]": "object", "l[].id": "string", "l[].o": "bool", "m": "object", "m.*": "object", "m.*.c": "number", "e": "array"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("shape = %v\nwant    %v", got, want)
	}
	removed, retyped, added := Diff(map[string]string{"a": "string", "b": "number", "c": "null", "d": "string"}, map[string]string{"a": "number", "c": "string", "d": "string", "z": "bool"})
	if fmt.Sprint(removed, retyped, added) != "[b] [a] [z]" {
		t.Fatalf("diff = %v %v %v", removed, retyped, added)
	}
	if _, err := Of([]byte(`{} {}`), nil); err == nil {
		t.Error("two JSON values read as one")
	}
}

// recorder is a testing.TB that keeps its failures instead of failing.
type recorder struct {
	testing.TB
	errs, logs []string
}

func (r *recorder) Helper() {}
func (r *recorder) Errorf(format string, a ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, a...))
}
func (r *recorder) Logf(format string, a ...any) { r.logs = append(r.logs, fmt.Sprintf(format, a...)) }

// Check writes the file with update, passes on the same answer and an added
// key, and fails on a renamed one, quoting the rule.
func TestCheckPinsWhatUpdateWrote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	c := Case{Call: "GET x.json", Path: path, Out: []byte(`{"id":"1","n":2}`)}
	Check(t, c, true, "the rule", "regen")
	if f, err := Read(path); err != nil || f.Command != "GET x.json" || len(f.Keys) != 3 {
		t.Fatalf("written %+v, %v", f, err)
	}
	r := &recorder{TB: t}
	c.Out = []byte(`{"id":"1","n":2,"new":true}`)
	Check(r, c, false, "the rule", "regen")
	if len(r.errs) != 0 || len(r.logs) != 1 || !strings.Contains(r.logs[0], "added new") {
		t.Fatalf("an added key: errs %q logs %q", r.errs, r.logs)
	}
	r = &recorder{TB: t}
	c.Out = []byte(`{"ID":"1","n":"2"}`)
	Check(r, c, false, "the rule", "regen")
	if got := strings.Join(r.errs, "\n"); !strings.Contains(got, "key id (string) is gone: the rule") || !strings.Contains(got, "key n is string, was number") {
		t.Fatalf("a renamed and a retyped key:\n%s", got)
	}
}
