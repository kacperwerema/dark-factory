package tracker

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var updateWorkflowKeys = flag.Bool("update-workflow-keys", false, "rewrite testdata/workflow-keys.txt from WorkflowConfig")

const workflowKeysFile = "testdata/workflow-keys.txt"

const workflowKeysUpdate = "go test ./internal/tracker -run TestWorkflowKeysAreFrozen -update-workflow-keys"

// TestWorkflowKeysAreFrozen holds every workflow.yaml key WorkflowConfig
// reads against testdata/workflow-keys.txt, one "path: type" line per key: a
// key gone from the struct or read as another type is red, since a project's
// workflow.yaml that sets it would stop meaning what it did. A new key passes
// and says how to add it to the list.
func TestWorkflowKeysAreFrozen(t *testing.T) {
	now := workflowKeys(reflect.TypeOf(WorkflowConfig{}))
	if *updateWorkflowKeys {
		if err := os.WriteFile(workflowKeysFile, []byte(strings.Join(now, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %d keys to %s", len(now), workflowKeysFile)
		return
	}
	frozen := readWorkflowKeys(t)
	if len(frozen) < 300 {
		t.Fatalf("%s holds only %d keys; the list or its reader is broken", workflowKeysFile, len(frozen))
	}
	errs, note := checkWorkflowKeys(frozen, now)
	for _, e := range errs {
		t.Error(e)
	}
	if note != "" {
		t.Log(note)
	}

	t.Run("a removed key is red", func(t *testing.T) {
		without := workflowKeys(workflowConfigWithout(t, "MaxRedRounds"))
		errs, _ := checkWorkflowKeys(frozen, without)
		if !containsLine(errs, "max_red_rounds") || !strings.Contains(strings.Join(errs, "\n"), "removed") {
			t.Errorf("WorkflowConfig without max_red_rounds: want a removed-key error, got %q", errs)
		}
	})
	t.Run("a retyped key is red", func(t *testing.T) {
		retyped := workflowKeys(workflowConfigRetyped(t, "MaxRedRounds", reflect.TypeOf("")))
		errs, _ := checkWorkflowKeys(frozen, retyped)
		if len(errs) != 1 || !strings.Contains(errs[0], "max_red_rounds") || !strings.Contains(errs[0], "int") || !strings.Contains(errs[0], "string") {
			t.Errorf("max_red_rounds read as a string: want one retyped error naming int and string, got %q", errs)
		}
	})
	t.Run("an added key passes with the update note", func(t *testing.T) {
		added := workflowKeys(workflowConfigPlus(t, reflect.StructField{
			Name: "ZzFrozenKeyProbe", Type: reflect.TypeOf(0), Tag: `yaml:"zz_frozen_key_probe,omitempty"`,
		}))
		errs, note := checkWorkflowKeys(frozen, added)
		if len(errs) != 0 {
			t.Errorf("an added key: want no error, got %q", errs)
		}
		if !strings.Contains(note, "zz_frozen_key_probe: int") || !strings.Contains(note, workflowKeysUpdate) {
			t.Errorf("an added key: want a note naming it and the update command, got %q", note)
		}
	})
}

// checkWorkflowKeys compares the frozen list with the keys WorkflowConfig
// reads now: one error per removed or retyped key, and a note listing the
// added ones with the command that adds them to the list.
func checkWorkflowKeys(frozen, now []string) (errs []string, note string) {
	return checkPinnedKeys(pinnedKeySet{
		what:   "workflow.yaml key",
		setter: "a project that sets it",
		parses: "a project's value",
		file:   workflowKeysFile,
		update: workflowKeysUpdate,
	}, frozen, now)
}

// pinnedKeySet names one pinned key list for checkPinnedKeys' messages.
type pinnedKeySet struct {
	what, setter, parses, file, update string
}

// checkPinnedKeys compares a pinned "key: type" list with the keys read now:
// one error per removed or retyped key, and a note listing the added ones
// with the command that adds them to the list.
func checkPinnedKeys(set pinnedKeySet, frozen, now []string) (errs []string, note string) {
	nowType := map[string]string{}
	for _, l := range now {
		k, v, _ := strings.Cut(l, ": ")
		nowType[k] = v
	}
	frozenType := map[string]string{}
	for _, l := range frozen {
		k, v, _ := strings.Cut(l, ": ")
		frozenType[k] = v
		got, ok := nowType[k]
		switch {
		case !ok:
			errs = append(errs, fmt.Sprintf("%s %s (%s) was removed or renamed: %s loses it. Keep the key; if dropping it is meant, say so in the changelog and run %s", set.what, k, v, set.setter, set.update))
		case got != v:
			errs = append(errs, fmt.Sprintf("%s %s was %s and is now %s: %s may no longer parse. Keep the type; if the change is meant, say so in the changelog and run %s", set.what, k, v, got, set.parses, set.update))
		}
	}
	var added []string
	for _, l := range now {
		k, _, _ := strings.Cut(l, ": ")
		if _, ok := frozenType[k]; !ok {
			added = append(added, "  "+l)
		}
	}
	if len(added) > 0 {
		note = fmt.Sprintf("%d %s(s) not yet in %s:\n%s\nadd them with: %s", len(added), set.what, set.file, strings.Join(added, "\n"), set.update)
	}
	return errs, note
}

// workflowKeys lists every key reachable from t through yaml-tagged fields as
// "path: type", sorted. A list item's keys sit under path[], a map value's
// under path[<name>]; a struct already on the path is not walked again.
func workflowKeys(t reflect.Type) []string {
	var out []string
	var walk func(path string, t reflect.Type, stack map[reflect.Type]bool)
	walk = func(path string, t reflect.Type, stack map[reflect.Type]bool) {
		t = schemaDeref(t)
		if t.Kind() != reflect.Struct || stack[t] {
			return
		}
		stack[t] = true
		defer delete(stack, t)
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, ok := schemaYAMLName(f)
			if !ok {
				continue
			}
			key := name
			if path != "" {
				key = path + "." + name
			}
			out = append(out, key+": "+workflowKeyType(f.Type))
			ft, child := schemaDeref(f.Type), key
			for ft.Kind() == reflect.Slice || ft.Kind() == reflect.Array || ft.Kind() == reflect.Map {
				if ft.Kind() == reflect.Map {
					child += "[<name>]"
				} else {
					child += "[]"
				}
				ft = schemaDeref(ft.Elem())
			}
			walk(child, ft, stack)
		}
	}
	walk("", t, map[reflect.Type]bool{})
	sort.Strings(out)
	return out
}

var yamlUnmarshaler = reflect.TypeOf((*yaml.Unmarshaler)(nil)).Elem()

// workflowKeyType is the shape a key's value takes in workflow.yaml: object,
// list of X, map of X, a scalar kind, a named scalar type by its name, and a
// type that reads its own YAML (UnmarshalYAML) marked custom.
func workflowKeyType(t reflect.Type) string {
	t = schemaDeref(t)
	if reflect.PointerTo(t).Implements(yamlUnmarshaler) {
		return "custom " + strings.TrimPrefix(t.String(), "tracker.")
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return "list of " + workflowKeyType(t.Elem())
	case reflect.Map:
		return "map of " + workflowKeyType(t.Elem())
	case reflect.Struct:
		return "object"
	case reflect.Interface:
		return "any"
	}
	if t.PkgPath() != "" {
		return strings.TrimPrefix(t.String(), "tracker.")
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "int"
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "uint"
	case reflect.Float32, reflect.Float64:
		return "float"
	}
	return t.Kind().String()
}

func readWorkflowKeys(t *testing.T) []string {
	t.Helper()
	return readPinnedKeys(t, workflowKeysFile, workflowKeysUpdate)
}

// readPinnedKeys reads a pinned "key: type" list, skipping blank and # lines.
func readPinnedKeys(t *testing.T, file, update string) []string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (create it with: %s)", err, update)
	}
	var out []string
	for _, l := range strings.Split(string(data), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

func containsLine(lines []string, word string) bool {
	for _, l := range lines {
		if strings.Contains(l, word) {
			return true
		}
	}
	return false
}

// workflowConfigFields are WorkflowConfig's fields, for the probe structs.
func workflowConfigFields(t *testing.T) []reflect.StructField {
	t.Helper()
	wt := reflect.TypeOf(WorkflowConfig{})
	var fields []reflect.StructField
	for i := 0; i < wt.NumField(); i++ {
		f := wt.Field(i)
		if !f.IsExported() {
			continue
		}
		f.Index, f.Offset = nil, 0
		fields = append(fields, f)
	}
	return fields
}

func workflowConfigWithout(t *testing.T, field string) reflect.Type {
	t.Helper()
	var keep []reflect.StructField
	found := false
	for _, f := range workflowConfigFields(t) {
		if f.Name == field {
			found = true
			continue
		}
		keep = append(keep, f)
	}
	if !found {
		t.Fatalf("WorkflowConfig has no field %s", field)
	}
	return reflect.StructOf(keep)
}

func workflowConfigRetyped(t *testing.T, field string, to reflect.Type) reflect.Type {
	t.Helper()
	fields := workflowConfigFields(t)
	found := false
	for i := range fields {
		if fields[i].Name == field {
			fields[i].Type, found = to, true
		}
	}
	if !found {
		t.Fatalf("WorkflowConfig has no field %s", field)
	}
	return reflect.StructOf(fields)
}

func workflowConfigPlus(t *testing.T, extra reflect.StructField) reflect.Type {
	t.Helper()
	return reflect.StructOf(append(workflowConfigFields(t), extra))
}
