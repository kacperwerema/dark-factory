package agentrun

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/leadstate"
	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/standin"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A lead's CLI that quits on its own leaves its status and time in the
// lead's exit trail, and its pane says the lead exited, that typing goes to
// the shell, and the command that restarts it (the 2026-11-29 23:56 exit
// left nothing). The stand-in CLI exits 0.
func TestLeadExitLeavesATrail(t *testing.T) {
	proj := launchProject(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	bin := t.TempDir()
	standin.Write(t, filepath.Join(bin, "lead-cli"), "exit 0\n")
	session := "lead-quits"
	before := time.Now().Add(-time.Second)
	launch := "PATH=" + shell.Quote(bin) + ":$PATH; lead-cli go"
	argv := LeadAgentCommand(launch, leadstate.ExitPath(session), LeadRestartCommand(proj, tracker.LeadScopeProject))
	if _, cmd := CreateTmux(proj, session, t.TempDir(), nil, argv...); cmd.Run() != nil {
		t.Fatal("no session")
	}
	target := Target(proj, session)
	waitBare(t, target)
	e := waitExit(t, session)
	if e.Status != 0 || e.At.Before(before) || !strings.Contains(e.Words(), "quit on its own") {
		t.Fatalf("exit %+v (%s)", e, e.Words())
	}
	pane := waitLeadPane(t, target, LeadExitedMark)
	for _, want := range []string{LeadExitedMark + " (status 0)", "goes to the shell, not the lead", "issue-cli --project p lead spawn"} {
		if !strings.Contains(pane, want) {
			t.Errorf("pane misses %q:\n%s", want, pane)
		}
	}
}

// A lead started by Start runs under the lead wrapper: killed by SIGTERM,
// its trail says status 143 and SIGTERM.
func TestLeadKilledBySIGTERMLeavesATrail(t *testing.T) {
	proj := launchProject(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	session := "lead-p"
	resp := Start(proj, Spec{Session: session, LeadScope: tracker.LeadScopeProject, Prompt: "600", AgentType: "sleep", Headless: true})
	if resp.Status != "dispatched" {
		t.Fatalf("start: %q\n%s", resp.Status, stepNames(resp.Steps))
	}
	target := Target(proj, session)
	out, err := exec.Command("tmux", "display-message", "-p", "-t", target, "#{pane_pid}").Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	killed := false
	for _, p := range ProcessTable() {
		if p.PPID == pid {
			killed = syscall.Kill(p.PID, syscall.SIGTERM) == nil
		}
	}
	if !killed {
		t.Fatalf("no CLI under the pane's wrapper (pid %d)", pid)
	}
	waitBare(t, target)
	e := waitExit(t, session)
	if e.Status != 143 || !strings.Contains(e.Words(), "SIGTERM") {
		t.Fatalf("exit %+v (%s)", e, e.Words())
	}
	waitLeadPane(t, target, LeadExitedMark+" (status 143)")
}

// A department lead's exited line restarts that department's lead.
func TestLeadRestartCommand(t *testing.T) {
	proj := &tracker.Project{Slug: "p"}
	if got := LeadRestartCommand(proj, tracker.LeadScopeDepartment("Social Media")); got != "issue-cli --project p lead spawn --department social-media" {
		t.Fatalf("department: %q", got)
	}
}

// waitExit waits for lead's exit trail to hold an exit.
func waitExit(t *testing.T, lead string) leadstate.Exit {
	t.Helper()
	deadline := time.Now().Add(paneWait)
	for {
		if e, ok := leadstate.LastExit(lead); ok {
			return e
		}
		if time.Now().After(deadline) {
			t.Fatalf("no exit in %s", leadstate.ExitPath(lead))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitLeadPane waits for target's pane to show want and returns it.
func waitLeadPane(t *testing.T, target, want string) string {
	t.Helper()
	deadline := time.Now().Add(paneWait)
	for {
		pane, _ := CapturePane(target)
		if strings.Contains(strings.Join(strings.Fields(pane), " "), want) {
			return strings.Join(strings.Fields(pane), " ")
		}
		if time.Now().After(deadline) {
			t.Fatalf("pane never showed %q:\n%s", want, pane)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
