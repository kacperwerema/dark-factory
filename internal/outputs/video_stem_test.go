package outputs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A reel's narration stem (<name>.narration.wav beside the MP4, which
// reel render writes and reel qa's caption-sync reads) goes onto the shelf
// beside the shelf copy, on add and on each revise, so QA on the shelf
// copy measures the voice, not the mix. 2026-12-04: a reel on another project
// failed caption-sync on the shelf copy at 0.43 s and
// passed at 0.06 s with its stem beside it.
func TestVideoKeepsItsNarrationStem(t *testing.T) {
	p := project(t)
	fakeFfmpeg(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "reel.mp4")
	writeFile(t, src, "mp4")
	writeFile(t, filepath.Join(dir, "reel.narration.wav"), "voice v1")
	o, err := Add(p, AddInput{Department: "product", Title: "Reel", Kind: "video", File: src}, now)
	if err != nil {
		t.Fatal(err)
	}
	stem := func(file string) string {
		return filepath.Join(FilesDir(p), filepath.FromSlash(strings.TrimSuffix(file, filepath.Ext(file))+NarrationSuffix))
	}
	if b, err := os.ReadFile(stem(o.File)); err != nil || string(b) != "voice v1" {
		t.Errorf("add: stem beside %s = %q, %v", o.File, b, err)
	}

	v2dir := t.TempDir()
	v2 := filepath.Join(v2dir, "reel-v2.mp4")
	writeFile(t, v2, "mp4 v2")
	writeFile(t, filepath.Join(v2dir, "reel-v2.narration.wav"), "voice v2")
	o, err = Revise(p, o.ID, v2, "new take", "agent", now)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(stem(o.File)); err != nil || string(b) != "voice v2" {
		t.Errorf("revise: stem beside %s = %q, %v", o.File, b, err)
	}
	if b, _ := os.ReadFile(stem(o.Versions[0].File)); string(b) != "voice v1" {
		t.Errorf("v1's stem changed: %q", b)
	}

	// No stem beside the source: none on the shelf, and the add works.
	bare := filepath.Join(t.TempDir(), "bare.mp4")
	writeFile(t, bare, "mp4")
	o, err = Add(p, AddInput{Department: "product", Title: "Bare", Kind: "video", File: bare}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stem(o.File)); !os.IsNotExist(err) {
		t.Errorf("a stem appeared for a reel without one: %v", err)
	}
}
