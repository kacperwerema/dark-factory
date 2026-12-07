package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A link call with --no-tick saves the link and leaves the proven box open,
// the state a guided check of prove --list needs without writing the
// .data.json sidecar by hand; a later prove ticks it.
func TestProveNoTickLeavesTheBoxOpen(t *testing.T) {
	proj, issuePath, _ := makeProofFixture(t, "2026-10-23")
	before := readFile(t, issuePath)

	ctx, stdout, _ := newTestContext(proj, false)
	if err := runProve(ctx, []string{"cli/sample", "AC1", "--value", "690 vs 380", "--no-tick"}); err != nil {
		t.Fatalf("prove --no-tick: %v", err)
	}
	out := stdout.String()
	if got := readFile(t, issuePath); got != before {
		t.Fatalf("prove --no-tick ticked a box:\n%s", got)
	}
	assertContains(t, out, "AC1 [ ] proven  The count shows on the card")
	assertContains(t, out, "Proven, not ticked (--no-tick): AC1. issue-cli prove cli/sample ticks them")
	if strings.Contains(out, "✓ Ticked") {
		t.Fatalf("prove --no-tick says it ticked:\n%s", out)
	}
	store, err := tracker.LoadData(issuePath)
	if err != nil {
		t.Fatal(err)
	}
	if links := store.Proofs["AC1"]; len(links) != 1 || links[0].Ref != "690 vs 380" {
		t.Fatalf("the link wasn't saved: %+v", store.Proofs)
	}

	ctx, stdout, _ = newTestContext(proj, true)
	if err := runProve(ctx, []string{"cli/sample", "AC2", "--value", "a glow", "--no-tick"}); err != nil {
		t.Fatalf("prove --no-tick --json: %v", err)
	}
	var js proveOutput
	if err := json.Unmarshal(stdout.Bytes(), &js); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout.String())
	}
	if len(js.Ticked) != 0 || strings.Join(js.Unticked, ",") != "AC1,AC2" {
		t.Fatalf("json = ticked %v unticked %v", js.Ticked, js.Unticked)
	}
	if got := readFile(t, issuePath); got != before {
		t.Fatalf("prove --no-tick --json ticked a box:\n%s", got)
	}

	// The next call without --no-tick ticks as before.
	ctx, stdout, _ = newTestContext(proj, false)
	if err := runProve(ctx, []string{"cli/sample"}); err != nil {
		t.Fatalf("prove: %v", err)
	}
	assertContains(t, stdout.String(), "✓ Ticked AC1 (proven)")
	assertContains(t, readFile(t, issuePath), "- [x] The count shows on the card")
}

// --no-tick has nothing to keep open without a link: refused, naming the
// link form and prove --list, before anything is written.
func TestProveNoTickRefusedWithoutALink(t *testing.T) {
	proj, issuePath, _ := makeProofFixture(t, "2026-10-23")
	before := readFile(t, issuePath)
	for _, args := range [][]string{
		{"cli/sample", "--no-tick"},
		{"cli/sample", "AC1", "--no-tick"},
		{"cli/sample", "AC1", "--clear", "--no-tick"},
		{"cli/sample", "--run", "--no-tick"},
		{"cli/sample", "AC1", "--test", "TestX", "--run", "--no-tick"},
		{"cli/sample", "--lead-run", "--no-tick"},
	} {
		ctx, _, _ := newTestContext(proj, false)
		err := runProve(ctx, args)
		if err == nil {
			t.Fatalf("prove %v: want a refusal", args)
		}
		for _, want := range []string{"--no-tick goes with a link", `issue-cli prove cli/sample <AC-id> --value "…" --no-tick`, "issue-cli prove cli/sample --list reads without ticking"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("prove %v: error %q lacks %q", args, err, want)
			}
		}
	}
	if got := readFile(t, issuePath); got != before {
		t.Fatalf("a refused --no-tick changed the issue:\n%s", got)
	}
	if store, _ := tracker.LoadData(issuePath); len(store.Proofs) != 0 {
		t.Fatalf("a refused --no-tick saved links: %+v", store.Proofs)
	}
}

// A script writer finds both: check-script --lib's header lists
// sandbox_issue and the --no-tick recipe, and prove --help names --no-tick.
func TestNoTickAndSandboxIssueAreNamedWhereWritersLook(t *testing.T) {
	lib := string(checks.Lib)
	for _, want := range []string{"#   sandbox_issue <title> [create flags…]", `sic prove "$SANDBOX_ISSUE"`, "--no-tick (never write .data.json)"} {
		if !strings.Contains(lib, want) {
			t.Errorf("check-script --lib lacks %q", want)
		}
	}
	if !strings.Contains(proveCommand.LongHelp, `--value "<v>" --no-tick`) {
		t.Errorf("prove --help doesn't name --no-tick")
	}
}
