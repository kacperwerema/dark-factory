package jsonfile_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/ci"
	"github.com/kacperwerema/dark-factory/internal/health"
	"github.com/kacperwerema/dark-factory/internal/jsonshape"
	"github.com/kacperwerema/dark-factory/internal/privacy"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/viewerstate"
)

// updateStateShapes rewrites testdata/state-shapes from the current types:
// go test ./internal/jsonfile -run TestStateFileShapes -update
var updateStateShapes = flag.Bool("update", false, "rewrite testdata/state-shapes from the current types")

const (
	stateShapesDir  = "testdata/state-shapes"
	stateSamplesDir = "testdata/state-samples"
)

// stateFile is one shared state file: a file another process, another
// issue-cli build or the next release reads (report o-20261129-a1a5, rows
// 27-31 and 33-35). Its keys are pinned in testdata/state-shapes/<name>.json
// and a copy written by the last release must still load.
type stateFile struct {
	name string // the shape and sample file's stem
	file string // where the file lives, for messages
	// value is a new zero value of the type the file holds, as a pointer.
	value func() any
	// load reads sample through the code readers use and returns what they
	// get, so a sample that no longer loads fails the way a reader would.
	load func(t *testing.T, sample []byte) (any, error)
	// writer names who writes the file when no jsonfile.Write call does
	// (so sharedStateWrites has no line for it).
	writer string
}

var stateFiles = []stateFile{
	{
		name: "viewer", file: "$XDG_STATE_HOME/ai-workflow-engine/viewer.json",
		value: func() any { return &viewerstate.State{} },
		load: func(t *testing.T, b []byte) (any, error) {
			dir := t.TempDir()
			t.Setenv("XDG_STATE_HOME", dir)
			place(t, filepath.Join(dir, "ai-workflow-engine", "viewer.json"), b)
			return viewerstate.Read()
		},
	},
	{
		name: "issue-data", file: "<issue>.data.json",
		value: func() any { return &tracker.DataStore{} },
		load: func(t *testing.T, b []byte) (any, error) {
			dir := t.TempDir()
			place(t, filepath.Join(dir, "x.data.json"), b)
			return tracker.LoadData(filepath.Join(dir, "x.md"))
		},
	},
	{
		name: "issue-stats", file: "<issue>.stats.json",
		value: func() any { return &tracker.StatsStore{} },
		load: func(t *testing.T, b []byte) (any, error) {
			dir := t.TempDir()
			place(t, filepath.Join(dir, "x.stats.json"), b)
			return tracker.LoadStats(filepath.Join(dir, "x.md"))
		},
	},
	{
		name: "ci-state", file: ".ci/state.json",
		value: func() any { return &ci.State{} },
		load: func(t *testing.T, b []byte) (any, error) {
			root := t.TempDir()
			place(t, ci.StatePath(root), b)
			return ci.ReadState(root)
		},
	},
	{
		name: "ci-run", file: ".ci/runs/<sha>[.<tier>].json",
		value: func() any { return &ci.Run{} },
		load: func(t *testing.T, b []byte) (any, error) {
			root := t.TempDir()
			place(t, filepath.Join(ci.RunsDir(root), "s1.json"), b)
			runs := ci.RecentRuns(root, 0)
			if len(runs) != 1 {
				return nil, fmt.Errorf("ci.RecentRuns read %d runs, want 1", len(runs))
			}
			return runs[0], nil
		},
	},
	{
		name: "health-snapshot", file: ".health/snapshots/<time>.json",
		value: func() any { return &health.Snapshot{} },
		load: func(t *testing.T, b []byte) (any, error) {
			path := filepath.Join(t.TempDir(), "snap.json")
			place(t, path, b)
			return health.Read(path)
		},
	},
	{
		name: "health-opinion", file: ".health/opinions/<time>.json",
		value: func() any { return &health.Opinion{} },
		load: func(t *testing.T, b []byte) (any, error) {
			path := filepath.Join(t.TempDir(), "opinion.json")
			place(t, path, b)
			return health.ReadOpinion(path)
		},
	},
	{
		name: "tracker-sync", file: "<tracker git folder>/issue-cli-sync.json",
		value:  func() any { return &privacy.SyncState{} },
		writer: "privacy.Tracker.record, with os.WriteFile",
		load: func(t *testing.T, b []byte) (any, error) {
			dir := t.TempDir()
			place(t, filepath.Join(dir, privacy.SyncFile), b)
			st := privacy.Tracker{GitDir: dir}.ReadSync()
			if st == nil {
				return nil, errors.New("ReadSync read no record")
			}
			return st, nil
		},
	},
	{
		name: "repo-visibility", file: "<git common dir>/issue-cli-visibility.json",
		value:  func() any { return &privacy.VisibilityCache{} },
		writer: "privacy.RefreshVisibility, with os.WriteFile",
		load: func(t *testing.T, b []byte) (any, error) {
			// readVisibility asks git for the folder; the decode is this one.
			var c privacy.VisibilityCache
			return c, json.Unmarshal(b, &c)
		},
	},
}

func place(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// stateShapeFile is one state file's pinned keys: every key path a fully
// populated value writes, with its JSON type.
type stateShapeFile struct {
	File string            `json:"file"`
	Type string            `json:"type"`
	Keys map[string]string `json:"keys"`
}

// TestStateFileShapes fills every field of each shared state file's type,
// writes it as JSON and diffs its key paths and types against
// testdata/state-shapes/<name>.json. A renamed json tag shows as a removed
// key and fails, a retyped field fails; an added key passes with a note to
// rewrite the file with -update (the 1.x rule: add keys, never remove,
// rename or retype one).
func TestStateFileShapes(t *testing.T) {
	// The compare bites: a tag renamed from "a" to "b" is a removed key.
	removed, _, added := jsonshape.Diff(map[string]string{".": "object", "a": "string"}, map[string]string{".": "object", "b": "string"})
	if len(removed) != 1 || len(added) != 1 {
		t.Fatalf("a renamed key showed as removed %v, added %v", removed, added)
	}
	seen := map[string]bool{}
	for _, c := range stateFiles {
		seen[c.name] = true
		t.Run(c.name, func(t *testing.T) {
			v := c.value()
			b, err := filled(v)
			if err != nil {
				t.Fatalf("%T: %v", v, err)
			}
			got, err := jsonshape.Of(b, nil)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(stateShapesDir, c.name+".json")
			typ := strings.TrimPrefix(fmt.Sprintf("%T", v), "*")
			if *updateStateShapes {
				writeIndented(t, path, stateShapeFile{File: c.file, Type: typ, Keys: got})
				return
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("no shape file for %s: run go test ./internal/jsonfile -run TestStateFileShapes -update (%v)", c.file, err)
			}
			var want stateShapeFile
			if err := json.Unmarshal(raw, &want); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			removed, retyped, added := jsonshape.Diff(want.Keys, got)
			for _, k := range removed {
				t.Errorf("%s (%s): key %s (%s) is gone: %s (%s)", c.file, typ, k, want.Keys[k], stateFileRule, path)
			}
			for _, k := range retyped {
				t.Errorf("%s (%s): key %s is %s, was %s: %s (%s)", c.file, typ, k, got[k], want.Keys[k], stateFileRule, path)
			}
			if len(added) > 0 {
				t.Logf("%s: added %s; record them with go test ./internal/jsonfile -run TestStateFileShapes -update", c.file, strings.Join(added, ", "))
			}
		})
	}
	if *updateStateShapes {
		return
	}
	files, _ := filepath.Glob(filepath.Join(stateShapesDir, "*.json"))
	for _, f := range files {
		if !seen[strings.TrimSuffix(filepath.Base(f), ".json")] {
			t.Errorf("%s has no entry in stateFiles: delete it or add its entry", f)
		}
	}
}

// TestStateFilesLoadFromLastRelease reads each sample under
// testdata/state-samples/<release>/ through the code readers use. These files
// stay on disk across an upgrade, so the new build must read what the old one
// wrote: the load must not fail, and every value in the sample must come back
// at the same key when the loaded value is written again (a renamed tag drops
// it). The newest release folder holds a sample of every shared state file.
func TestStateFilesLoadFromLastRelease(t *testing.T) {
	releases, err := os.ReadDir(stateSamplesDir)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, r := range releases {
		if r.IsDir() {
			dirs = append(dirs, r.Name())
		}
	}
	if len(dirs) == 0 {
		t.Fatalf("no release folder under %s", stateSamplesDir)
	}
	sort.Slice(dirs, func(i, j int) bool { return versionLess(dirs[i], dirs[j]) })
	newest := dirs[len(dirs)-1]
	byName := map[string]stateFile{}
	for _, c := range stateFiles {
		byName[c.name] = c
	}
	for _, rel := range dirs {
		names, _ := filepath.Glob(filepath.Join(stateSamplesDir, rel, "*.json"))
		have := map[string]bool{}
		for _, path := range names {
			name := strings.TrimSuffix(filepath.Base(path), ".json")
			have[name] = true
			c, ok := byName[name]
			if !ok {
				t.Errorf("%s names no entry in stateFiles", path)
				continue
			}
			t.Run(rel+"/"+name, func(t *testing.T) {
				sample, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				got, err := c.load(t, sample)
				if err != nil {
					t.Fatalf("%s written by %s no longer loads: %v", c.file, rel, err)
				}
				again, err := json.Marshal(got)
				if err != nil {
					t.Fatal(err)
				}
				for _, miss := range lostValues(t, sample, again) {
					t.Errorf("%s written by %s: %s after loading (%s)", c.file, rel, miss, path)
				}
			})
		}
		if rel != newest {
			continue
		}
		for _, c := range stateFiles {
			if !have[c.name] {
				t.Errorf("%s has no %s.json: copy one written by that release's %s (testdata/state-samples/README.md)", filepath.Join(stateSamplesDir, rel), c.name, c.file)
			}
		}
	}
}

// versionLess orders v0.65.4 before v0.65.10 and v1.0.0.
func versionLess(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		var x, y int
		fmt.Sscan(pa[i], &x)
		fmt.Sscan(pb[i], &y)
		if x != y {
			return x < y
		}
	}
	return len(pa) < len(pb)
}

// lostValues lists each leaf of sample that is missing from again, or holds
// another value there.
func lostValues(t *testing.T, sample, again []byte) []string {
	t.Helper()
	before, after := map[string]string{}, map[string]string{}
	for _, p := range []struct {
		b   []byte
		out map[string]string
	}{{sample, before}, {again, after}} {
		var v any
		dec := json.NewDecoder(bytes.NewReader(p.b))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			t.Fatal(err)
		}
		leaves(v, "", p.out)
	}
	var out []string
	for k, v := range before {
		switch w, ok := after[k]; {
		case !ok:
			out = append(out, fmt.Sprintf("%s = %s is lost", k, v))
		case w != v:
			out = append(out, fmt.Sprintf("%s = %s reads back as %s", k, v, w))
		}
	}
	sort.Strings(out)
	return out
}

func leaves(v any, path string, out map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			out[path] = "{}"
		}
		for k, child := range x {
			leaves(child, joinKey(path, k), out)
		}
	case []any:
		if len(x) == 0 {
			out[path] = "[]"
		}
		for i, child := range x {
			leaves(child, fmt.Sprintf("%s[%d]", path, i), out)
		}
	default:
		b, _ := json.Marshal(x)
		out[path] = string(b)
	}
}

func joinKey(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}

func writeIndented(t *testing.T, path string, v any) {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stateFileRule is the 1.x rule for a shared state file, the same as for a
// --json output (tracker.JSONContractRule): the next release reads this one's.
const stateFileRule = "within 1.x a shared state file may gain keys but never loses, renames or retypes one: the next release must read what this one wrote"
