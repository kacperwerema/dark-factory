package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/testbin"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// staleCheckout is a checkout with a branch build and one Go file under
// cmd/issue-cli dated at, the build dated an hour before now.
func staleCheckout(t *testing.T, at time.Time) (root, build, code string) {
	t.Helper()
	root = t.TempDir()
	build = filepath.Join(root, tracker.BranchBuild)
	// not a stand-in: a branch build whose mtime the test sets
	if err := os.WriteFile(build, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	built := time.Now().Add(-time.Hour)
	if err := os.Chtimes(build, built, built); err != nil {
		t.Fatal(err)
	}
	code = filepath.Join(root, "cmd", "issue-cli", "main.go")
	if err := os.MkdirAll(filepath.Dir(code), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(code, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(code, at, at); err != nil {
		t.Fatal(err)
	}
	return root, build, code
}

// A branch build older than its checkout's code gets one line naming the
// change and the rebuild; a build newer than the code, a file under another
// name, and a ./issue-cli outside an issue-cli checkout get none.
func TestStaleBuildWarning(t *testing.T) {
	root, build, _ := staleCheckout(t, time.Now())
	line := staleBuildWarning(build)
	for _, want := range []string{
		"issue-cli: warning: this ./issue-cli is older than its code",
		filepath.Join("cmd", "issue-cli", "main.go") + " changed",
		"this call ran the old code",
		"go build -o ./issue-cli ./cmd/issue-cli",
		root,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("warning lacks %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "\n") {
		t.Errorf("warning is more than one line:\n%s", line)
	}

	// Reached through a link (a PATH entry pointing at the worktree's build).
	link := filepath.Join(t.TempDir(), "issue-cli")
	if err := os.Symlink(build, link); err != nil {
		t.Fatal(err)
	}
	if staleBuildWarning(link) == "" {
		t.Error("a link to a stale branch build printed nothing")
	}

	_, fresh, _ := staleCheckout(t, time.Now().Add(-2*time.Hour))
	if got := staleBuildWarning(fresh); got != "" {
		t.Errorf("a build newer than its code warned:\n%s", got)
	}

	other := filepath.Join(root, "issue-cli-old")
	if err := os.Link(build, other); err != nil {
		t.Fatal(err)
	}
	if got := staleBuildWarning(other); got != "" {
		t.Errorf("a file not named %s warned:\n%s", tracker.BranchBuild, got)
	}

	// An installed build: a folder with no cmd/issue-cli beside it.
	bin := t.TempDir()
	installed := filepath.Join(bin, tracker.BranchBuild)
	// not a stand-in: a build the check only stats, never runs
	if err := os.WriteFile(installed, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := staleBuildWarning(installed); got != "" {
		t.Errorf("a build outside a checkout warned:\n%s", got)
	}
}

// End to end: a real build linked in as a checkout's ./issue-cli prints the
// line on stderr after any command, stdout untouched, and nothing once its
// code is older than it.
func TestAStaleBranchBuildWarnsAfterAnyCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: builds issue-cli")
	}
	root := t.TempDir()
	cli := filepath.Join(root, tracker.BranchBuild)
	testbin.Link(t, "./cmd/issue-cli", cli)
	code := filepath.Join(root, "cmd", "issue-cli", "main.go")
	if err := os.MkdirAll(filepath.Dir(code), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(code, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func() (string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(cli, "version", "--json")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "ISSUE_CLI_LOG=", "ISSUE_VIEWER_CONFIG="+filepath.Join(root, "none.yaml"))
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("version: %v\n%s%s", err, stdout.String(), stderr.String())
		}
		return stdout.String(), stderr.String()
	}

	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(code, future, future); err != nil {
		t.Fatal(err)
	}
	stdout, stderr := run()
	if strings.Count(stderr, "is older than its code") != 1 {
		t.Fatalf("want one warning on stderr, got:\n%s", stderr)
	}
	if strings.Contains(stdout, "older than") {
		t.Fatalf("the warning went to stdout:\n%s", stdout)
	}

	past := time.Unix(0, 0)
	if err := os.Chtimes(code, past, past); err != nil {
		t.Fatal(err)
	}
	if _, stderr := run(); strings.Contains(stderr, "older than") {
		t.Fatalf("a build newer than its code warned:\n%s", stderr)
	}
}

// A docs-only commit after the build prints nothing, the changelog's included
// (it is embedded, so it sits under cmd/), and check-script --yes runs; a
// commit touching the code under cmd/ or internal/ still prints the line and
// refuses the run. A script naming the changelog makes a changelog commit
// refuse too: it may read the build's embedded copy.
func TestStaleBuildWarningAfterACommit(t *testing.T) {
	const changelog = "cmd/issue-cli/CHANGELOG.md"
	tests := []struct {
		name  string
		files []string
		warns bool
	}{
		{"docs", []string{"docs/a.md"}, false},
		{"changelog", []string{changelog}, false},
		{"docs and changelog", []string{"docs/a.md", changelog}, false},
		{"cmd", []string{"cmd/issue-cli/main.go"}, true},
		{"internal", []string{"internal/pkg/pkg.go"}, true},
		{"changelog and code", []string{changelog, "internal/pkg/pkg.go"}, true},
		{"a file nothing embeds", []string{"internal/pkg/CHANGELOG.md"}, false},
		{"a test", []string{"internal/pkg/pkg_test.go"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, build, _ := staleCheckout(t, time.Now().Add(-2*time.Hour))
			git := func(at time.Time, args ...string) {
				t.Helper()
				cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.email=t@t", "-c", "user.name=t",
					"-c", "maintenance.auto=false", "-c", "gc.auto=0"}, args...)...)
				cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
					"GIT_COMMITTER_DATE="+at.Format(time.RFC3339))
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			write := func(rel, body string, at time.Time) {
				t.Helper()
				path := filepath.Join(root, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, at, at); err != nil {
					t.Fatal(err)
				}
			}
			before, after := time.Now().Add(-2*time.Hour), time.Now()
			write("cmd/issue-cli/main.go", "package main\n\nimport _ \"embed\"\n\n//go:embed CHANGELOG.md\nvar changelog string\n", before)
			write(changelog, "old\n", before)
			write(".gitignore", "/issue-cli\n", before)
			git(before, "init", "-q")
			git(before, "add", "-A")
			git(before, "commit", "-q", "-m", "first")
			if got := staleBuildWarning(build); got != "" {
				t.Fatalf("a build newer than every commit warned:\n%s", got)
			}

			for _, rel := range tt.files {
				body := "new\n"
				if strings.HasSuffix(rel, ".go") {
					body = "package changed\n"
				}
				if rel == "cmd/issue-cli/main.go" {
					body = "package main\n"
				}
				write(rel, body, after)
			}
			git(after, "add", "-A")
			git(after, "commit", "-q", "-m", "second")
			if got := staleBuildWarning(build); (got != "") != tt.warns {
				t.Errorf("after a commit of %v: warns = %v, want %v: %q", tt.files, got != "", tt.warns, got)
			}
			// check-script --yes refuses the same builds, and counts the
			// changelog only when a script it runs names it.
			dir := t.TempDir()
			plain := filepath.Join(dir, "plain.sh")
			reads := filepath.Join(dir, "reads.sh")
			if err := os.WriteFile(plain, []byte("#!/bin/sh\n\"$ISSUE_CLI\" --help\n"), 0o644); err != nil { // read, never run
				t.Fatal(err)
			}
			if err := os.WriteFile(reads, []byte("#!/bin/sh\n\"$ISSUE_CLI\" process changes | grep -q 'ChangeLog line'\n"), 0o644); err != nil { // read, never run
				t.Fatal(err)
			}
			if err := refuseStaleBuild(root, build, []checks.Script{{Name: "plain", Path: plain}}); (err != nil) != tt.warns {
				t.Errorf("after a commit of %v, scripts not naming the changelog: refused = %v, want %v", tt.files, err, tt.warns)
			}
			refused := tt.warns || strings.Contains(strings.Join(tt.files, " "), changelog)
			both := []checks.Script{{Name: "plain", Path: plain}, {Name: "reads", Path: reads}}
			if err := refuseStaleBuild(root, build, both); (err != nil) != refused {
				t.Errorf("after a commit of %v, a script naming the changelog: refused = %v, want %v", tt.files, err, refused)
			}
		})
	}
}
