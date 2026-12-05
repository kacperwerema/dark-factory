package main

import (
	"flag"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/jsonshape"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// updateJSONShapes rewrites testdata/json-shapes from the cases' output:
// go test ./cmd/issue-cli -run TestJSONShapesMatchTheirCommands -update
var updateJSONShapes = flag.Bool("update", false, "rewrite testdata/json-shapes from each case's --json output")

const jsonShapesDir = "testdata/json-shapes"

// TestJSONShapesMatchTheirCommands runs each case in jsonShapeCases with
// --json and diffs the key paths and types of its output against
// testdata/json-shapes/<case>.json, through internal/jsonshape (the compare
// the viewer's TestViewerJSONShapes shares). A removed or retyped key fails;
// an added key passes with a note to regenerate the file with -update. Keys
// are matched exactly, and a null value matches any type.
func TestJSONShapesMatchTheirCommands(t *testing.T) {
	// Some cases move into their fixture's directory: read and write the
	// shape files by absolute path.
	dir, err := filepath.Abs(jsonShapesDir)
	if err != nil {
		t.Fatal(err)
	}
	const regen = "go test ./cmd/issue-cli -run TestJSONShapesMatchTheirCommands -update"
	seen := map[string]bool{}
	for _, c := range jsonShapeCases {
		if seen[c.name] {
			t.Fatalf("two shape cases named %s", c.name)
		}
		seen[c.name] = true
		t.Run(c.name, func(t *testing.T) {
			jsonshape.Check(t, jsonshape.Case{
				Call: c.call,
				Path: filepath.Join(dir, c.name+".json"),
				Show: filepath.Join(jsonShapesDir, c.name+".json"),
				Out:  c.run(t),
				Maps: c.maps,
			}, *updateJSONShapes, tracker.JSONContractRule, regen)
		})
	}
	if *updateJSONShapes {
		return
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if name := strings.TrimSuffix(filepath.Base(f), ".json"); !seen[name] {
			t.Errorf("%s has no case in jsonShapeCases: delete it or add its case", f)
		}
	}
}
