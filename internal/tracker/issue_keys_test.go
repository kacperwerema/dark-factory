package tracker

import (
	"flag"
	"os"
	"reflect"
	"strings"
	"testing"
)

var updateIssueKeys = flag.Bool("update-issue-keys", false, "rewrite testdata/issue-keys.txt from Issue")

const issueKeysFile = "testdata/issue-keys.txt"

const issueKeysUpdate = "go test ./internal/tracker -run TestIssueKeysArePinned -update-issue-keys"

var issueKeySet = pinnedKeySet{
	what:   "issue frontmatter key",
	setter: "an issue file that sets it",
	parses: "an issue file's value",
	file:   issueKeysFile,
	update: issueKeysUpdate,
}

// TestIssueKeysArePinned holds every frontmatter key the Issue struct reads
// against testdata/issue-keys.txt, one "key: type" line per key: within 1.x
// a key may be added, never lost, renamed or retyped, since issue files
// already on disk set it. A new key passes and says how to add it to the
// list. Keys read from the raw map instead (type:, custom fields) are not
// on it.
func TestIssueKeysArePinned(t *testing.T) {
	now := workflowKeys(reflect.TypeOf(Issue{}))
	if *updateIssueKeys {
		if err := os.WriteFile(issueKeysFile, []byte(strings.Join(now, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %d keys to %s", len(now), issueKeysFile)
		return
	}
	pinned := readPinnedKeys(t, issueKeysFile, issueKeysUpdate)
	if len(pinned) < 10 || !containsLine(pinned, "title: string") {
		t.Fatalf("%s holds only %d keys or lacks title; the list or its reader is broken", issueKeysFile, len(pinned))
	}
	errs, note := checkPinnedKeys(issueKeySet, pinned, now)
	for _, e := range errs {
		t.Error(e)
	}
	if note != "" {
		t.Log(note)
	}

	t.Run("a renamed key is red", func(t *testing.T) {
		renamed := workflowKeys(issueRetagged(t, "Assignee", `yaml:"owner"`))
		errs, _ := checkPinnedKeys(issueKeySet, pinned, renamed)
		if len(errs) != 1 || !strings.Contains(errs[0], "assignee") || !strings.Contains(errs[0], "removed or renamed") {
			t.Errorf("Issue with assignee renamed to owner: want one removed-or-renamed error, got %q", errs)
		}
	})
	t.Run("a removed key is red", func(t *testing.T) {
		without := workflowKeys(issueRetagged(t, "Priority", `yaml:"-"`))
		errs, _ := checkPinnedKeys(issueKeySet, pinned, without)
		if len(errs) != 1 || !strings.Contains(errs[0], "priority") {
			t.Errorf("Issue without priority: want one removed-key error, got %q", errs)
		}
	})
	t.Run("a retyped key is red", func(t *testing.T) {
		retyped := workflowKeys(issueRetyped(t, "Number", reflect.TypeOf("")))
		errs, _ := checkPinnedKeys(issueKeySet, pinned, retyped)
		if len(errs) != 1 || !strings.Contains(errs[0], "number") || !strings.Contains(errs[0], "int") || !strings.Contains(errs[0], "string") {
			t.Errorf("number read as a string: want one retyped error naming int and string, got %q", errs)
		}
	})
	t.Run("an added key passes with the update note", func(t *testing.T) {
		added := workflowKeys(reflect.StructOf(append(issueFields(t), reflect.StructField{
			Name: "ZzPinnedKeyProbe", Type: reflect.TypeOf(""), Tag: `yaml:"zz_pinned_key_probe"`,
		})))
		errs, note := checkPinnedKeys(issueKeySet, pinned, added)
		if len(errs) != 0 {
			t.Errorf("an added key: want no error, got %q", errs)
		}
		if !strings.Contains(note, "zz_pinned_key_probe: string") || !strings.Contains(note, issueKeysUpdate) {
			t.Errorf("an added key: want a note naming it and the update command, got %q", note)
		}
	})
}

// issueFields are Issue's exported fields, for the probe structs.
func issueFields(t *testing.T) []reflect.StructField {
	t.Helper()
	it := reflect.TypeOf(Issue{})
	var fields []reflect.StructField
	for i := 0; i < it.NumField(); i++ {
		f := it.Field(i)
		if !f.IsExported() {
			continue
		}
		f.Index, f.Offset = nil, 0
		fields = append(fields, f)
	}
	return fields
}

func issueProbe(t *testing.T, field string, edit func(*reflect.StructField)) reflect.Type {
	t.Helper()
	fields := issueFields(t)
	for i := range fields {
		if fields[i].Name == field {
			edit(&fields[i])
			return reflect.StructOf(fields)
		}
	}
	t.Fatalf("Issue has no field %s", field)
	return nil
}

func issueRetagged(t *testing.T, field string, tag reflect.StructTag) reflect.Type {
	t.Helper()
	return issueProbe(t, field, func(f *reflect.StructField) { f.Tag = tag })
}

func issueRetyped(t *testing.T, field string, to reflect.Type) reflect.Type {
	t.Helper()
	return issueProbe(t, field, func(f *reflect.StructField) { f.Type = to })
}
