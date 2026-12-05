// Package jsonshape pins the key set of a JSON answer: issue-cli's --json
// output (cmd/issue-cli TestJSONShapesMatchTheirCommands) and the viewer's
// public JSON routes (internal/viewer TestViewerJSONShapes) share it, so both
// freezes use one flatten, one diff and one shape-file format; the shared
// state files' shapes (internal/jsonfile TestStateFileShapes) use its
// flatten and diff with a file format of their own.
//
// A shape is every key path in a document with its value's JSON type. A
// pinned shape lives in testdata/json-shapes/<name>.json as a File; Check
// compares today's output with it: a removed or retyped key fails, an added
// key passes with a note to regenerate the file.
package jsonshape

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// File is one pinned answer: the call that produces it (a command line, or a
// method and route) and every key path in it with the value's JSON type.
type File struct {
	Command string            `json:"command"`
	Keys    map[string]string `json:"keys"`
}

// Case is one answer to compare with its shape file.
type Case struct {
	Call string   // what produced Out, as shown in a failure ("status --json", "GET status.json")
	Path string   // the shape file, absolute or relative to the test's directory
	Show string   // the shape file as a failure names it (Path if empty)
	Out  []byte   // the JSON answer
	Maps []string // key paths holding objects keyed by data, collapsed to "*" (see Of)
}

// Check flattens c.Out and compares it with c.Path's pinned shape; with
// update it rewrites the file instead. rule is the contract a removed or
// retyped key breaks, quoted in the failure; regen is the command that
// rewrites the files, named when a file is missing or a key was added.
func Check(t testing.TB, c Case, update bool, rule, regen string) {
	t.Helper()
	got, err := Of(c.Out, c.Maps)
	if err != nil {
		t.Fatalf("%s printed no JSON: %v\n%s", c.Call, err, c.Out)
	}
	if update {
		if err := Write(c.Path, File{Command: c.Call, Keys: got}); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := Read(c.Path)
	if err != nil {
		t.Fatalf("no shape file for %s: run %s (%v)", c.Call, regen, err)
	}
	show := c.Show
	if show == "" {
		show = c.Path
	}
	removed, retyped, added := Diff(want.Keys, got)
	for _, k := range removed {
		t.Errorf("%s: key %s (%s) is gone: %s (%s)", c.Call, k, want.Keys[k], rule, show)
	}
	for _, k := range retyped {
		t.Errorf("%s: key %s is %s, was %s: %s (%s)", c.Call, k, got[k], want.Keys[k], rule, show)
	}
	if len(added) > 0 {
		t.Logf("%s: added %s; record them with %s", c.Call, strings.Join(added, ", "), regen)
	}
}

// Read loads a shape file.
func Read(path string) (File, error) {
	var f File
	b, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return f, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// Write saves a shape file, indented, keys sorted (encoding/json sorts map
// keys), creating its folder.
func Write(path string, f File) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(f); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// Of flattens a JSON document into key path → type. An object's key joins
// its parent's path with "."; an array's elements share the path
// "<parent>[]" and their shapes merge. A path listed in maps holds an object
// keyed by data (statuses, package names), so its keys collapse into "*".
// Types are string, number, bool, null, object and array; a path whose
// values differ in type (null aside) is "mixed". Keys are matched exactly
// (encoding/json's case-insensitive decode is not used).
func Of(b []byte, maps []string) (map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("more than one JSON value")
	}
	isMap := map[string]bool{}
	for _, m := range maps {
		isMap[m] = true
	}
	out := map[string]string{}
	walk(v, "", isMap, out)
	return out, nil
}

func walk(v any, path string, isMap map[string]bool, out map[string]string) {
	key := path
	if key == "" {
		key = "."
	}
	addType(out, key, typeOf(v))
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			name := k
			if isMap[path] {
				name = "*"
			}
			p := name
			if path != "" {
				p = path + "." + name
			}
			walk(child, p, isMap, out)
		}
	case []any:
		for _, child := range x {
			walk(child, path+"[]", isMap, out)
		}
	}
}

func addType(out map[string]string, key, typ string) {
	prev, ok := out[key]
	switch {
	case !ok || prev == "null":
		out[key] = typ
	case typ == "null" || prev == typ:
	default:
		out[key] = "mixed"
	}
}

func typeOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case json.Number:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	default:
		return "object"
	}
}

// Diff compares a pinned shape with today's: keys the pin has and today's
// lacks, keys whose type changed (null on either side matches), and keys
// only today's has, each sorted.
func Diff(want, got map[string]string) (removed, retyped, added []string) {
	for k, w := range want {
		g, ok := got[k]
		switch {
		case !ok:
			removed = append(removed, k)
		case g != w && g != "null" && w != "null":
			retyped = append(retyped, k)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			added = append(added, k)
		}
	}
	sort.Strings(removed)
	sort.Strings(retyped)
	sort.Strings(added)
	return removed, retyped, added
}
