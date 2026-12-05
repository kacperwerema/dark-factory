package tracker

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// collectInjected walks a decoded workflow and calls fn for each
// inject_prompt action's prompt, the other text YOLOGuidance reads.
func collectInjected(n any, path string, fn func(path, prompt string)) {
	switch v := n.(type) {
	case map[string]any:
		if s, ok := v["prompt"].(string); ok && v["type"] == "inject_prompt" {
			fn(path, s)
		}
		step := ""
		if v["from"] != nil && v["to"] != nil {
			step = fmt.Sprintf("/%v → %v", v["from"], v["to"])
		}
		for k, c := range v {
			collectInjected(c, path+step+"/"+k, fn)
		}
	case []any:
		for _, c := range v {
			collectInjected(c, path, fn)
		}
	}
}

// droppedSentences is one "path: sentence" line for each sentence
// YOLOGuidance drops from a workflow file's prompts, sorted.
func droppedSentences(file string, raw []byte) ([]string, error) {
	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	seen := map[string]bool{}
	var out []string
	add := func(path, prompt string) {
		for _, line := range strings.Split(prompt, "\n") {
			for _, s := range splitSentences(line) {
				l := path + ": " + s
				if _, dropped := YOLOGuidance(s); dropped && !seen[l] {
					seen[l] = true
					out = append(out, l)
				}
			}
		}
	}
	collectPrompts(doc, file, add)
	collectInjected(doc, file, add)
	sort.Strings(out)
	return out, nil
}

// TestEveryYOLODroppedSentenceIsListed: YOLOGuidance drops a sentence that
// names the owner beside wait, ask, tell, approve or confirm, also when it
// states a rule. The list makes each one a diff line a reviewer sees.
// UPDATE_GOLDEN=1 rewrites it.
func TestEveryYOLODroppedSentenceIsListed(t *testing.T) {
	const golden = "testdata/yolo_dropped.txt"
	files, _ := filepath.Glob("../../cmd/issue-cli/templates/workflow/*.yaml")
	files = append(files, "../../workflow.yaml")
	var got []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := droppedSentences(filepath.Base(f), raw)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, lines...)
	}
	if len(got) == 0 {
		t.Fatal("no dropped sentence found: the walk reads no prompt")
	}
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	missing := func(in, from []string) []string {
		have := map[string]bool{}
		for _, l := range from {
			have[l] = true
		}
		var out []string
		for _, l := range in {
			if !have[l] {
				out = append(out, l)
			}
		}
		return out
	}
	const fix = "then UPDATE_GOLDEN=1 go test ./internal/tracker -run TestEveryYOLODroppedSentenceIsListed"
	for _, l := range missing(got, want) {
		t.Errorf("YOLO guidance drops a sentence %s doesn't list: %s\nA rule? Word it without owner, human or user beside ask, tell, wait, approve or confirm. A stop for the owner? Keep it, %s", golden, l, fix)
	}
	for _, l := range missing(want, got) {
		t.Errorf("%s lists a sentence YOLO guidance no longer drops: %s\n%s", golden, l, fix)
	}
}

func TestDroppedSentencesReadsStatusAndEntryPrompts(t *testing.T) {
	got, err := droppedSentences("w.yaml", []byte(`statuses:
  - name: shipping
    prompt: "Merge it. The owner approved it, so do not wait."
transitions:
  - from: idea
    to: backlog
    actions:
      - type: inject_prompt
        prompt: "Queue it. Tell the human in chat."
`))
	if err != nil {
		t.Fatal(err)
	}
	want := "w.yaml/statuses/shipping.prompt: The owner approved it, so do not wait.\nw.yaml/transitions/idea → backlog/actions: Tell the human in chat."
	if strings.Join(got, "\n") != want {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}
}
