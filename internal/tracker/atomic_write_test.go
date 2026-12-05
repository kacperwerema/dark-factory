package tracker

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// These tests hold the tracker's atomic write against the mutants of
// report o-20261129-0da4 that `go test ./internal/tracker` let through
// (M12, M14, M15, M16, M18, M19, M20, M42).

const atomicIssue = "---\ntitle: Atomic\nstatus: idea\n---\n## Brief\nkeep me\n"

func writeAtomicIssue(t *testing.T, dir string, perm os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, "atomic.md")
	if err := os.WriteFile(path, []byte(atomicIssue), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
	return path
}

func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func appendLine(body string, comments []Comment) (string, []Comment, bool, error) {
	return body + "\nadded", comments, true, nil
}

// An issue's mode survives both write paths. 0600 is what os.CreateTemp
// gives a temp file, so a write that skips the temp file's chmod (M12) only
// shows on another mode: 0640 catches it, 0600 catches a write that puts
// 0644 in place of the file's own mode (M20).
func TestWriteFileAtomicallyKeepsMode(t *testing.T) {
	for _, perm := range []os.FileMode{0o600, 0o640} {
		t.Run(perm.String(), func(t *testing.T) {
			dir := t.TempDir()
			path := writeAtomicIssue(t, dir, perm)
			if err := writeFileAtomically(path, []byte(atomicIssue+"x\n"), perm); err != nil {
				t.Fatal(err)
			}
			if got := fileMode(t, path); got != perm {
				t.Errorf("writeFileAtomically: mode %v, want %v", got, perm)
			}

			path = writeAtomicIssue(t, dir, perm)
			_, changed, err := UpdateIssueBodyWith(path, appendLine)
			if err != nil || !changed {
				t.Fatalf("UpdateIssueBodyWith: changed=%v err=%v", changed, err)
			}
			if got := fileMode(t, path); got != perm {
				t.Errorf("UpdateIssueBodyWith: mode %v, want %v", got, perm)
			}
		})
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// No temp file stays in the folder, after a write that lands or one whose
// rename fails (the target is a directory) (M14).
func TestWriteFileAtomicallyLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	path := writeAtomicIssue(t, dir, 0o644)
	if err := writeFileAtomically(path, []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if names := dirNames(t, dir); len(names) != 1 || names[0] != "atomic.md" {
		t.Errorf("after a write the folder holds %q, want only atomic.md", names)
	}

	dir = t.TempDir()
	target := filepath.Join(dir, "is-a-dir")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomically(target, []byte("new\n"), 0o644); err == nil {
		t.Fatal("a rename over a directory succeeded; the test needs it to fail")
	}
	if names := dirNames(t, dir); len(names) != 1 || names[0] != "is-a-dir" {
		t.Errorf("after a failed rename the folder holds %q, want only is-a-dir", names)
	}
}

// The write makes its temp file in the target's folder and renames it over
// the target: the target is a new file (a reader holding the old one never
// sees half a write; M15), and a temp dir that can't be written to does not
// matter (a temp file made in the os temp dir would be; M16).
func TestWriteFileAtomicallyReplacesByRename(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	dir := t.TempDir()
	path := writeAtomicIssue(t, dir, 0o644)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomically(path, []byte("new\n"), 0o644); err != nil {
		t.Fatalf("write with no usable os temp dir: %v (the temp file belongs in the target's folder)", err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Error("the target is the same file as before: written in place, not renamed over")
	}
	if got, _ := os.ReadFile(path); string(got) != "new\n" {
		t.Errorf("target holds %q, want %q", got, "new\n")
	}
}

// An update that changes nothing leaves the file alone (same bytes, same
// mtime, same file) and says changed=false (M18); one that changes the body
// says changed=true (M19).
func TestUpdateIssueBodyWithUnchangedLeavesFileAlone(t *testing.T) {
	dir := t.TempDir()
	path := writeAtomicIssue(t, dir, 0o644)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	_, changed, err := UpdateIssueBodyWith(path, func(body string, comments []Comment) (string, []Comment, bool, error) {
		return body, comments, false, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("an update with ok=false says changed=true")
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(old) {
		t.Errorf("mtime moved from %v to %v on an unchanged update", old, after.ModTime())
	}
	if !os.SameFile(before, after) {
		t.Error("an unchanged update replaced the file")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, []byte(atomicIssue)) {
		t.Errorf("bytes changed on an unchanged update:\n%s", got)
	}

	body, changed, err := UpdateIssueBodyWith(path, appendLine)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("an update that wrote the file says changed=false")
	}
	if got, _ := os.ReadFile(path); !bytes.Contains(got, []byte("\nadded\n")) || !bytes.Contains([]byte(body), []byte("added")) {
		t.Errorf("the changed body was not written:\n%s", got)
	}
}

// Blank text appends nothing and is not a change (M42).
func TestAppendIssueBodyEmptyTextIsNotAChange(t *testing.T) {
	body := "## Brief\nkeep me"
	for _, text := range []string{"", "  ", "\n\t \n"} {
		got, changed, err := AppendIssueBody(body, text)
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		if changed {
			t.Errorf("%q: changed=true for blank text", text)
		}
		if got != body {
			t.Errorf("%q: body became %q", text, got)
		}
	}
}
