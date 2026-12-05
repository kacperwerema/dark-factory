package lint

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// TestLintShasFix: --fix swaps a stale ref only when, of the commits on
// main that name the issue's slug, exactly one has the stale commit's
// subject; it keeps a ref with two such commits and one whose landed
// commit doesn't name the slug (with the subject-only hint), and it
// changes only whole words in ## Implementation.
func TestLintShasFix(t *testing.T) {
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_DATE": "2026-11-01T10:00:00Z", "GIT_COMMITTER_DATE": "2026-11-01T10:00:00Z"} {
		t.Setenv(k, v)
	}
	env := lintProject(t, minimalWorkflow, nil)
	root := env.Project.Root()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "maintenance.auto=false", "-c", "gc.auto=0", "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	n := 0
	// commit writes a change and commits msg; amend then rewrites it with
	// the same message and other content, so the SHA from before is off
	// main. It returns the SHA a short ref of it would be (7 characters).
	commit := func(msg string, amend bool) string {
		t.Helper()
		n++
		os.WriteFile(filepath.Join(root, "a.txt"), []byte(strings.Repeat("x", n)), 0o644)
		git("add", "a.txt")
		if amend {
			git("commit", "-q", "--amend", "--no-edit")
		} else {
			git("commit", "-q", "-m", msg)
		}
		return git("rev-parse", "--short=7", "HEAD")
	}
	git("init", "-q", "-b", "main")
	commit("first", false)

	staleBefore := commit("feat: the work\n\nIssue: sys/stale", false)
	staleLanded := commit("", true)
	twiceFirst := commit("feat: twice\n\nIssue: sys/twice", false)
	twiceBefore := commit("feat: twice\n\nIssue: sys/twice", false)
	commit("", true)
	unnamedBefore := commit("feat: unnamed", false)
	unnamedLanded := commit("", true)
	if staleBefore == staleLanded || twiceFirst == twiceBefore {
		t.Fatalf("amend kept the SHA: %s %s", staleBefore, staleLanded)
	}

	issue := func(title, impl string) string {
		return "---\ntitle: \"" + title + "\"\nstatus: \"done\"\ncreated: \"2026-11-01\"\n---\n\n## Implementation\n- [x] Code changes complete\n\n" + impl + "\n\n## Test Plan\n- [x] " + staleBefore + " here is not Implementation\n"
	}
	files := map[string]string{
		"Sys/stale.md":   issue("Stale", "Commit `"+staleBefore+"` (was "+staleBefore+"), not #"+staleBefore+" nor "+staleBefore+"0."),
		"Sys/twice.md":   issue("Twice", "Commit "+twiceBefore+"."),
		"Sys/unnamed.md": issue("Unnamed", "Commit "+unnamedBefore+"."),
		// Quotes sys/stale's stale SHA as an example: the slug grep
		// finds nothing for this issue, so it is kept.
		"Sys/example.md": issue("Example", "Like "+staleBefore+" in sys/stale."),
	}
	for name, content := range files {
		p := filepath.Join(env.Project.IssueDir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}
	env, err := Load(env.Project, lintNow)
	if err != nil {
		t.Fatal(err)
	}
	if got := run(t, env, "shas"); len(got) != 4 || !has(got, "sys/stale", "health lint --check shas --fix") {
		t.Fatalf("before: %+v", got)
	}

	fix, err := FixSHAs(env)
	if err != nil {
		t.Fatal(err)
	}
	if len(fix.Swaps) != 1 || fix.Swaps[0] != (SHASwap{Slug: "sys/stale", Old: staleBefore, New: staleLanded, Subject: "feat: the work"}) || fix.Issues != 1 {
		t.Errorf("swaps = %+v (issues %d)", fix.Swaps, fix.Issues)
	}
	kept := map[string]SHAKept{}
	for _, k := range fix.Kept {
		kept[k.Slug] = k
	}
	if k := kept["sys/twice"]; k.Ref != twiceBefore || !strings.Contains(k.Reason, "2 commits on main name sys/twice with this subject") {
		t.Errorf("twice: %+v", k)
	}
	if k := kept["sys/unnamed"]; !strings.Contains(k.Reason, "no commit on main names sys/unnamed") || !strings.Contains(k.Hint, unnamedLanded) || k.Subject != "feat: unnamed" {
		t.Errorf("unnamed: %+v", k)
	}
	if k := kept["sys/example"]; !strings.Contains(k.Reason, "no commit on main names sys/example") {
		t.Errorf("example: %+v", k)
	}
	if len(fix.Kept) != 3 {
		t.Errorf("kept = %+v", fix.Kept)
	}

	raw, _ := os.ReadFile(filepath.Join(env.Project.IssueDir, "Sys/stale.md"))
	body := string(raw)
	impl, _ := tracker.SectionText(body, "Implementation")
	want := "Commit `" + staleLanded + "` (was " + staleLanded + "), not #" + staleBefore + " nor " + staleBefore + "0."
	if !strings.Contains(impl, want) {
		t.Errorf("## Implementation = %q, want %q", impl, want)
	}
	if plan, _ := tracker.SectionText(body, "Test Plan"); !strings.Contains(plan, staleBefore+" here is not Implementation") {
		t.Errorf("## Test Plan changed: %q", plan)
	}
	for _, f := range []string{"Sys/twice.md", "Sys/unnamed.md", "Sys/example.md"} {
		if raw, _ := os.ReadFile(filepath.Join(env.Project.IssueDir, f)); string(raw) != files[f] {
			t.Errorf("%s changed:\n%s", f, raw)
		}
	}

	env, _ = Load(env.Project, lintNow)
	if got := run(t, env, "shas"); len(got) != 3 || has(got, "sys/stale") {
		t.Errorf("after: %+v", got)
	}
}

// TestLintShasFixByPatchID: where no commit on main names the issue's slug
// with the stale commit's subject, --fix swaps the ref for the one commit
// with the same git patch-id; with two such commits it swaps nothing and
// says why. A match that is another issue's, a ref two issues name and a
// change no patch-id can tell apart (binary) are kept with the reason.
func TestLintShasFixByPatchID(t *testing.T) {
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_DATE": "2026-11-01T10:00:00Z", "GIT_COMMITTER_DATE": "2026-11-01T10:00:00Z"} {
		t.Setenv(k, v)
	}
	env := lintProject(t, minimalWorkflow, nil)
	root := env.Project.Root()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root, "-c", "maintenance.auto=false", "-c", "gc.auto=0", "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	// reword commits content to file as msg, then amends only the message
	// to landedMsg: two SHAs, one patch, the first off main.
	reword := func(file, content, msg, landedMsg string) (before, landed string) {
		t.Helper()
		os.WriteFile(filepath.Join(root, file), []byte(content), 0o644)
		git("add", file)
		git("commit", "-q", "-m", msg)
		before = git("rev-parse", "--short=7", "HEAD")
		git("commit", "-q", "--amend", "-m", landedMsg)
		landed = git("rev-parse", "--short=7", "HEAD")
		if before == landed || len(shaRefs(before+" "+landed)) != 2 {
			t.Fatalf("%s: before %s, landed %s: want two refs shaRefs reads", file, before, landed)
		}
		return before, landed
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "first")

	sameBefore, sameLanded := reword("same.txt", "same\n", "feat: same", "feat: same\n\nbody added")
	newBefore, newLanded := reword("new.txt", "new\n", "feat: new", "feat: new, reworded")
	// Names the slug, with another subject: the fallback still runs (D-1).
	git("commit", "-q", "--allow-empty", "-m", "chore(merge): main into sys/new")
	twiceBefore, twiceLanded := reword("twice.txt", "twice\n", "feat: twice", "feat: twice\n\nlanded")
	git("revert", "--no-edit", "HEAD")
	git("cherry-pick", twiceLanded)
	twiceAgain := git("rev-parse", "--short=7", "HEAD")
	quoteBefore, quoteLanded := reword("quote.txt", "quote\n", "feat: quote", "feat: quote, reworded\n\nRefs: sys/owner")
	sharedBefore, sharedLanded := reword("shared.txt", "shared\n", "feat: shared", "feat: shared\n\nlanded")
	// The same path, another binary content: git patch-id may see one patch.
	os.WriteFile(filepath.Join(root, "bin"), []byte("\x00a"), 0o644)
	git("add", "bin")
	git("commit", "-q", "-m", "feat: binary")
	binBefore := git("rev-parse", "--short=7", "HEAD")
	os.WriteFile(filepath.Join(root, "bin"), []byte("\x00b"), 0o644)
	git("add", "bin")
	git("commit", "-q", "--amend", "-m", "feat: binary, other bytes")

	issue := func(title, impl string) string {
		return "---\ntitle: \"" + title + "\"\nstatus: \"done\"\ncreated: \"2026-11-01\"\n---\n\n## Implementation\n- [x] Code changes complete\n\n" + impl + "\n"
	}
	files := map[string]string{
		"Sys/same.md":    issue("Same", "Commit "+sameBefore+"."),
		"Sys/new.md":     issue("New", "Commit "+newBefore+"."),
		"Sys/twice.md":   issue("Twice", "Commit "+twiceBefore+"."),
		"Sys/owner.md":   issue("Owner", "No ref here."),
		"Sys/quote.md":   issue("Quote", "Like "+quoteBefore+" in sys/owner."),
		"Sys/shared.md":  issue("Shared", "Commit "+sharedBefore+"."),
		"Sys/example.md": issue("Example", "Like "+sharedBefore+" in sys/shared."),
		"Sys/binary.md":  issue("Binary", "Commit "+binBefore+"."),
	}
	for name, content := range files {
		p := filepath.Join(env.Project.IssueDir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}
	env, err := Load(env.Project, lintNow)
	if err != nil {
		t.Fatal(err)
	}
	fix, err := FixSHAs(env)
	if err != nil {
		t.Fatal(err)
	}

	swaps := map[string]SHASwap{}
	for _, s := range fix.Swaps {
		swaps[s.Slug] = s
	}
	for slug, want := range map[string]SHASwap{
		"sys/same": {Slug: "sys/same", Old: sameBefore, New: sameLanded, Subject: "feat: same", By: "patch-id"},
		"sys/new":  {Slug: "sys/new", Old: newBefore, New: newLanded, Subject: "feat: new, reworded", By: "patch-id"},
	} {
		if swaps[slug] != want {
			t.Errorf("%s: swap = %+v, want %+v", slug, swaps[slug], want)
		}
		raw, _ := os.ReadFile(filepath.Join(env.Project.IssueDir, "Sys", strings.TrimPrefix(slug, "sys/")+".md"))
		if !strings.Contains(string(raw), "Commit "+want.New+".") {
			t.Errorf("%s not rewritten:\n%s", slug, raw)
		}
	}
	if len(fix.Swaps) != 2 || fix.Issues != 2 {
		t.Errorf("swaps = %+v (issues %d), want 2", fix.Swaps, fix.Issues)
	}

	kept := map[string]SHAKept{}
	for _, k := range fix.Kept {
		kept[k.Slug] = k
	}
	for slug, want := range map[string][]string{
		"sys/twice":   {"2 commits on main have its patch-id", twiceLanded, twiceAgain},
		"sys/quote":   {quoteLanded, "names sys/owner"},
		"sys/shared":  {sharedLanded, "sys/example"},
		"sys/example": {sharedLanded, "sys/shared"},
		"sys/binary":  {"no patch-id"},
	} {
		for _, w := range want {
			if !strings.Contains(kept[slug].Reason, w) {
				t.Errorf("%s: kept = %+v, want %q in the reason", slug, kept[slug], w)
			}
		}
		f := "Sys/" + strings.TrimPrefix(slug, "sys/") + ".md"
		if raw, _ := os.ReadFile(filepath.Join(env.Project.IssueDir, f)); string(raw) != files[f] {
			t.Errorf("%s changed:\n%s", f, raw)
		}
	}
	if len(fix.Kept) != 5 {
		t.Errorf("kept = %+v, want 5", fix.Kept)
	}
}
