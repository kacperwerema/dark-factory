package viewer

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
	"weak"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// cachedRetros is what retroCache holds under dir: its entry count and the
// bytes of their text.
func cachedRetros(dir string) (n, bytes int) {
	retroCache.Each(func(path string, e *RetroEntry) {
		if strings.HasPrefix(path, dir+string(filepath.Separator)) {
			n++
			bytes += len(e.BodyRaw) + len(e.BodyHTML) + len(e.sectionsLower)
		}
	})
	return n, bytes
}

// The retro cache follows the retros folder: a changed retro replaces its
// entry, and one deleted or archived (moved into retros/archive/) leaves
// none behind. The viewer kept every retro it had ever read.
func TestRetroCacheFollowsTheDirectory(t *testing.T) {
	dir := t.TempDir()
	retros := filepath.Join(dir, "retros")
	if err := os.MkdirAll(filepath.Join(retros, "archive"), 0o755); err != nil {
		t.Fatal(err)
	}
	proj := &tracker.Project{WorkDir: dir}
	old := time.Now().Add(-time.Hour)
	write := func(name string, lines int, mod time.Time) {
		t.Helper()
		p := filepath.Join(retros, name)
		body := "# Workflow Retrospective\n\nIssue: " + name + "\nStatus: done\n\nBase workflow: " +
			strings.Repeat("a finding that takes room. ", lines) + "\nTooling/workflow friction: none.\n"
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	// load reads the folder and checks the cache holds exactly what is on
	// disk, as many entries and the same bytes as the retros it returned.
	load := func(round string) {
		t.Helper()
		got, err := loadRetrospectives(proj)
		if err != nil {
			t.Fatal(err)
		}
		wantBytes := 0
		for _, e := range got {
			wantBytes += len(e.BodyRaw) + len(e.BodyHTML) + len(e.sectionsLower)
		}
		n, bytes := cachedRetros(retros)
		if n != len(got) || bytes != wantBytes {
			t.Errorf("%s: cache holds %d retros, %d bytes; the folder has %d, %d bytes", round, n, bytes, len(got), wantBytes)
		}
	}

	for _, name := range []string{"a.md", "b.md", "c.md", "d.md"} {
		write(name, 50, old)
	}
	load("first load")

	for i := 1; i <= 5; i++ {
		mod := old.Add(time.Duration(i) * time.Minute)
		write("a.md", 50+i*40, mod) // changed: a new size and mtime
		os.Remove(filepath.Join(retros, "b.md"))
		write("b.md", 10, mod) // written back smaller
		load("round " + string(rune('0'+i)) + " changed")
	}

	if err := os.Remove(filepath.Join(retros, "c.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(retros, "d.md"), filepath.Join(retros, "archive", "d.md")); err != nil {
		t.Fatal(err)
	}
	load("after a delete and an archive")
	if n, _ := cachedRetros(retros); n != 3 {
		t.Errorf("cache holds %d retros, want 3 (a, b, archive/d)", n)
	}

	if err := os.RemoveAll(retros); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRetrospectives(proj); err != nil {
		t.Fatal(err)
	}
	if n, bytes := cachedRetros(retros); n != 0 {
		t.Errorf("retros folder gone, cache still holds %d retros, %d bytes", n, bytes)
	}
}

// A cached retro keeps no substring of the string parseRetroFile makes of
// the file: its body and header values would pin the whole copy (the same
// check as TestParseIssueKeepsNoFileCopy).
func TestParseRetroFileKeepsNoFileCopy(t *testing.T) {
	var file weak.Pointer[byte]
	orig := retroFileText
	retroFileText = func(data []byte) string {
		s := orig(data)
		file = weak.Make(unsafe.StringData(s))
		return s
	}
	t.Cleanup(func() { retroFileText = orig })

	p := filepath.Join(t.TempDir(), "r.md")
	body := "# Workflow Retrospective\n\nIssue: pinned\nTitle: Pinned retro\nStatus: done\nSystem: UI\nDate: 2026-11-29T10:00:00+01:00\nReviewStatus: open\n\n" +
		"base workflow: " + strings.Repeat("a lower-case finding line that makes the file big. ", 300) + "\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	e, err := parseRetroFile(p, info)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	runtime.GC()
	if file.Value() != nil {
		t.Errorf("the parsed retro still holds the %d-byte file copy parseRetroFile made", len(body))
	}
	if e.IssueSlug != "pinned" || e.IssueTitle != "Pinned retro" || e.Status != "done" || e.System != "UI" ||
		e.ReviewStatus != "open" || !strings.HasPrefix(e.BodyRaw, "base workflow:") || e.lowerSections() == "" {
		t.Errorf("parsed retro lost a field: %+v", e)
	}
	runtime.KeepAlive(e)
}
