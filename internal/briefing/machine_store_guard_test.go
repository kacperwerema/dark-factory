package briefing

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/memory"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// machineStoreProbeVar makes TestMachineStoreProbe run: only in the child
// TestNoTestReadsTheMachineStore starts.
const machineStoreProbeVar = "BRIEFING_MACHINE_STORE_PROBE"

// plantedText is the memory planted at the real store's path.
const plantedText = "Planted zebra pitfall: every worker and lead brief would show this pinned line."

// plantMachineMemory writes one pinned machine memory into the store under
// base, where memory.MachinePath puts it for that XDG_DATA_HOME.
func plantMachineMemory(t *testing.T, base string) {
	t.Helper()
	path := filepath.Join(base, "ai-workflow-engine", "memory", "events.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"op":"add","id":"s-aaaa01","at":"2026-11-01T07:00:00Z","by":"planted","memory":{"id":"s-aaaa01","text":"` +
		plantedText + `","kind":"pitfall","scope":"machine","project":"atlas","created":"2026-11-01T07:00:00Z","pinned":true,"pinned_by":"owner"}}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

// probeBriefs are the briefs a test renders for a project with no IssueDir,
// the shape that read the machine store (MemoryPromptSection, MemoryLeadLine).
func probeBriefs() string {
	proj := &tracker.Project{Name: "acme", Slug: "acme"}
	return MemoryPromptSection(proj, &tracker.Issue{Slug: "engine"}) + MemoryLeadLine(proj, "lead-acme", "")
}

// TestNoTestReadsTheMachineStore: a test binary started with a memory
// planted at the real store's path (HOME's ~/.local/share and the
// inherited XDG_DATA_HOME, scratch copies here) renders briefs without it,
// because TestMain (tmuxguard.Isolate) points XDG_DATA_HOME at an empty
// folder. The control half shows the plant is what a brief would print.
func TestNoTestReadsTheMachineStore(t *testing.T) {
	home := t.TempDir()
	data := t.TempDir()
	plantMachineMemory(t, filepath.Join(home, ".local", "share"))
	plantMachineMemory(t, data)

	// Control: read with that XDG_DATA_HOME, the brief shows the plant.
	t.Setenv("XDG_DATA_HOME", data)
	if got := probeBriefs(); !strings.Contains(got, "Planted zebra") {
		t.Fatalf("the planted memory isn't in a brief read from its store, so the guard proves nothing:\n%s", got)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestMachineStoreProbe$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+data, machineStoreProbeVar+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("a test binary over a planted machine store failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "--- PASS: TestMachineStoreProbe") {
		t.Fatalf("the probe didn't run:\n%s", out)
	}
}

// TestMachineStoreProbe is the child's side: the store it reads is not the
// one its environment named, and no brief shows the planted memory.
func TestMachineStoreProbe(t *testing.T) {
	if os.Getenv(machineStoreProbeVar) == "" {
		t.Skip("BRIEFING_MACHINE_STORE_PROBE unset: a child of TestNoTestReadsTheMachineStore")
	}
	path := memory.MachinePath()
	if home := os.Getenv("HOME"); home != "" && strings.HasPrefix(path, home) {
		t.Errorf("the machine store %s is under $HOME: TestMain left the real store's path", path)
	}
	if got := probeBriefs(); strings.Contains(got, "Planted zebra") {
		t.Errorf("a brief shows the memory planted in the machine store:\n%s", got)
	}
}
