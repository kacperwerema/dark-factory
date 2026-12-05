package viewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// stubStrayChecks makes gitStrayChecks return files for any branch.
func stubStrayChecks(t *testing.T, files []string) {
	t.Helper()
	orig := gitStrayChecks
	gitStrayChecks = func(string, string) []string { return files }
	t.Cleanup(func() { gitStrayChecks = orig })
}

// A release branch with a guided check script main's tip lacks (a pick
// brought it with a mixed commit, main dropped it): gitStrayChecks (git
// itself) names it, and the card (both looks), status.md and release.json
// list it by file name.
func TestReleaseCardListsStrayCheckScripts(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		return strings.TrimSpace(runGitT(t, root, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgSign=false"}, args...)...))
	}
	write := func(file, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, file)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, file), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("a.go", "package a\n")
	write("scripts/checks/kept.sh", "echo kept\n")
	git("add", ".")
	git("commit", "-q", "-m", "feat: A")
	git("checkout", "-q", "-b", "release/v0.53")
	write("scripts/checks/x.sh", "echo x\n")
	git("add", ".")
	git("commit", "-q", "-m", "fix: a mixed pick")
	git("checkout", "-q", "main")
	if got := gitStrayChecks(root, "release/v0.53"); strings.Join(got, " ") != "scripts/checks/x.sh" {
		t.Fatalf("gitStrayChecks = %v; want [scripts/checks/x.sh]", got)
	}

	proj := readyRCProject(t, rcBlock+"privacy:\n  code: snapshots\n  decided: x\n")
	stubCandidates(t, map[string]time.Time{"v0.53.0-rc.1": time.Now().Add(-5 * time.Hour)}, 1)
	stubReleaseBranch(t, nil)
	stubNoRefs(t, nil)
	stubStrayChecks(t, []string{"scripts/checks/x.sh"})
	page, md := getStatusBoth(t, proj)
	wantAll(t, "page", page,
		`data-testid="status.release_wait.stray_checks"`,
		`Guided check scripts on <span class="wb-mono-inline">release/v0.53</span> that main no longer has · 1`,
		`scripts/checks/x.sh`,
	)
	wantAll(t, "status.md", md, "Guided check scripts on release/v0.53 that main no longer has", "    - scripts/checks/x.sh\n")
	report, _ := getReportBoth(t, proj)
	wantAll(t, "report", report, `data-testid="status.release_wait.stray_checks"`, `scripts/checks/x.sh`)

	withMockTmuxSessions(t, nil)
	stubAgentsGit(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()
	_, body := getResp(t, ts.URL+"/p/"+proj.Slug+"/release.json")
	wantAll(t, "release.json", body, `"stray_checks":["scripts/checks/x.sh"]`)
}

// The patch row lists them too: v0.65.4 was a patch.
func TestReleasePatchRowListsStrayCheckScripts(t *testing.T) {
	proj := readyRCProject(t, rcBlock+"privacy:\n  code: snapshots\n  decided: x\n")
	stubCandidates(t, map[string]time.Time{"v0.52.1-rc.1": time.Now().Add(-3 * time.Hour)}, 0)
	stubPatch(t, proj, "# Changelog\n\n## v0.52.1 — 2026-10-31\n\n- fix\n\n## v0.52.0\n", "8a847f5000")
	stubNoRefs(t, nil)
	stubStrayChecks(t, []string{"scripts/checks/reel-parts-render.sh"})
	page, md := getReportBoth(t, proj)
	wantAll(t, "page", page, `data-testid="status.release_wait.patch.stray_checks"`, `scripts/checks/reel-parts-render.sh`)
	wantAll(t, "status.md", md, "- Patch v0.52.1 on release/v0.52", "    - scripts/checks/reel-parts-render.sh\n")
}
