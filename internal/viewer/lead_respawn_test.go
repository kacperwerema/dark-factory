package viewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/leadstate"
	"github.com/kacperwerema/dark-factory/internal/standin"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// stubRespawn makes every lead's pane bare or not by bare[name] and records
// the starts with their prefaces.
func stubRespawn(t *testing.T, bare map[string]bool) *[]string {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	origHas, origBare, origSpawn := leadHasSession, leadBareShell, respawnLead
	t.Cleanup(func() { leadHasSession, leadBareShell, respawnLead = origHas, origBare, origSpawn })
	leadHasSession = func(string) bool { return true }
	leadBareShell = func(target string) bool { return bare[strings.TrimPrefix(strings.TrimSuffix(target, ":"), "=")] }
	var started []string
	respawnLead = func(_ *tracker.Project, deptKey, preface string) (DispatchResponse, int) {
		started = append(started, deptKey+"|"+preface)
		return DispatchResponse{Status: "dispatched"}, 200
	}
	return &started
}

// A bare pane gets a fresh lead once it has been bare for LeadRespawnAfter,
// at most once per LeadRespawnGap, and a pane that comes back to life
// starts the count over. The respawn is recorded in the lead's state.
func TestLeadRespawnTiming(t *testing.T) {
	bare := map[string]bool{"lead-p": true}
	started := stubRespawn(t, bare)
	projects := []tracker.Project{{Name: "p", Slug: "p"}}
	r := newLeadRespawner()
	t0 := time.Date(2026, 11, 29, 23, 56, 30, 0, time.Local)
	step := func(after time.Duration, want int) {
		t.Helper()
		r.sweep(projects, t0.Add(after))
		if len(*started) != want {
			t.Fatalf("at +%s: %d starts, want %d", after, len(*started), want)
		}
	}
	step(0, 0)
	step(90*time.Second, 0)
	step(2*time.Minute, 1)
	st, _ := leadstate.Load("lead-p")
	if last, ok := st.LastRespawn(); !ok || !last.At.Equal(t0.Add(2*time.Minute)) || last.Status != "dispatched" {
		t.Fatalf("respawn not recorded: %+v", st.Respawns)
	}
	// Dead again at once: no second start within the gap.
	step(3*time.Minute, 1)
	step(20*time.Minute, 1)
	step(31*time.Minute, 1)
	step(33*time.Minute, 2)
	// Alive in between: bare again later starts its own count.
	bare["lead-p"] = false
	step(70*time.Minute, 2)
	bare["lead-p"] = true
	step(71*time.Minute, 2)
	step(72*time.Minute, 2)
	step(73*time.Minute, 3)
}

// A lead without a session (closed on purpose) and a live one are left
// alone; a department lead's respawn names its department.
func TestLeadRespawnLeavesClosedAndLiveLeads(t *testing.T) {
	started := stubRespawn(t, map[string]bool{"lead-p-marketing": true})
	leadHasSession = func(target string) bool { return !strings.Contains(target, "lead-q") }
	projects := []tracker.Project{
		{Name: "p", Slug: "p", Departments: []tracker.Department{{Name: "Marketing"}}},
		{Name: "q", Slug: "q"},
	}
	r := newLeadRespawner()
	now := time.Now()
	r.sweep(projects, now)
	r.sweep(projects, now.Add(5*time.Minute))
	if len(*started) != 1 || !strings.HasPrefix((*started)[0], "marketing|") {
		t.Fatalf("starts %q", *started)
	}
}

// The respawned lead's first prompt says the previous one exited, when and
// with what status.
func TestLeadRespawnPrefaceNamesTheExit(t *testing.T) {
	proj := &tracker.Project{Slug: "p"}
	at := time.Date(2026, 11, 29, 23, 56, 1, 0, time.Local)
	got := respawnPreface(proj, "lead-p", &leadstate.Exit{Status: 143, At: at})
	for _, want := range []string{"previous lead-p exited", "2026-11-29 23:56:01", "status 143: killed by SIGTERM", "issue-cli --project p lead state", "went to the shell"} {
		if !strings.Contains(got, want) {
			t.Errorf("preface misses %q:\n%s", want, got)
		}
	}
	if got := respawnPreface(proj, "lead-p", nil); !strings.Contains(got, "left no trail") {
		t.Errorf("no-trail preface: %s", got)
	}
}

// respawnStandin is a stand-in lead CLI: it writes its prompt (its last
// argument) to $LEAD_OUT.<n>, then runs until $LEAD_QUIT appears, takes it
// and exits 0, as a lead that was told /exit does.
const respawnStandin = `n=1; while [ -e "$LEAD_OUT.$n" ]; do n=$((n+1)); done
for last; do :; done
printf '%s\n' "$last" > "$LEAD_OUT.$n.tmp" && mv "$LEAD_OUT.$n.tmp" "$LEAD_OUT.$n"
until [ -e "$LEAD_QUIT" ]; do sleep 0.1; done
rm -f "$LEAD_QUIT"
exit 0
`

// The whole respawn on a private tmux server with a stand-in CLI: the lead
// exits, its pane drops to the shell, and the sweep starts a fresh lead in
// the same session two minutes later, whose prompt names the exit; a second
// exit right after waits out the 30-minute gap.
func TestLeadRespawnWithAStandInCLI(t *testing.T) {
	isolateTmux(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	bin := t.TempDir()
	standin.Write(t, filepath.Join(bin, "claude"), respawnStandin)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	out := filepath.Join(t.TempDir(), "lead")
	quit := filepath.Join(t.TempDir(), "quit")
	t.Setenv("LEAD_OUT", out)
	t.Setenv("LEAD_QUIT", quit)
	t.Setenv("ISSUE_VIEWER_URL", "")
	origDelivery := agentrun.PromptDeliveryTimeout
	agentrun.PromptDeliveryTimeout = 0
	t.Cleanup(func() { agentrun.PromptDeliveryTimeout = origDelivery })

	proj := setupAgentsProject(t)
	proj.Terminal = "none"
	if resp, _ := spawnLeadWith(&proj, "", "claude", ""); resp.Status != "dispatched" {
		t.Fatalf("first lead: %q %+v", resp.Status, resp.Steps)
	}
	waitForFile(t, out+".1")
	target := agentrun.Target(&proj, "lead-agents")
	quitLead := func() {
		t.Helper()
		if err := os.WriteFile(quit, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(15 * time.Second)
		for !agentrun.BareShell(target) {
			if time.Now().After(deadline) {
				t.Fatal("the lead's pane never dropped to its shell")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	quitLead()
	pane, _ := agentrun.CapturePane(target)
	if !strings.Contains(strings.Join(strings.Fields(pane), " "), agentrun.LeadExitedMark+" (status 0)") {
		t.Errorf("the bare pane does not say the lead exited:\n%s", pane)
	}

	projects := []tracker.Project{proj}
	r := newLeadRespawner()
	t0 := time.Now()
	if got := r.sweep(projects, t0); len(got) != 0 {
		t.Fatalf("respawned at first sight: %v", got)
	}
	if got := r.sweep(projects, t0.Add(LeadRespawnAfter)); len(got) != 1 {
		t.Fatalf("no respawn after %s: %v", LeadRespawnAfter, got)
	}
	prompt := waitForFile(t, out+".2")
	for _, want := range []string{"Respawned: the previous lead-agents exited", "status 0: the CLI quit on its own"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the fresh lead's prompt misses %q:\n%.600s", want, prompt)
		}
	}
	if agentrun.BareShell(target) || !agentrun.HasSession(target) {
		t.Fatal("no lead running after the respawn")
	}
	st, _ := leadstate.Load("lead-agents")
	if last, ok := st.LastRespawn(); !ok || last.Exit == nil || last.Exit.Status != 0 {
		t.Fatalf("respawn not recorded with its exit: %+v", st.Respawns)
	}

	// Exits again: within the gap nothing starts.
	quitLead()
	r.sweep(projects, t0.Add(3*time.Minute))
	if got := r.sweep(projects, t0.Add(10*time.Minute)); len(got) != 0 {
		t.Fatalf("respawned within %s: %v", LeadRespawnGap, got)
	}
	if _, err := os.Stat(out + ".3"); err == nil {
		t.Fatal("a third lead started within the gap")
	}
}
