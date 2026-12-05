package ci

import "testing"

// A tier's newest run names how long each of its own commands took; the
// default-tier commands it also ran, and older runs, stay out.
func TestTierTimesLineTimesTheNewestRunsOwnCommands(t *testing.T) {
	runs := []Run{
		{Sha: "dddddddddd", Tier: defaultTier, Commands: []CommandResult{{Cmd: "make validate", Tier: defaultTier, DurationMS: 150000}}},
		{Sha: "cccccccccc", Tier: "slow", Commands: []CommandResult{
			{Cmd: "make validate", Tier: defaultTier, DurationMS: 150000},
			{Cmd: "make test", Tier: "slow", DurationMS: 246400},
			{Cmd: "make race", Tier: "slow", DurationMS: 90000},
			{Cmd: "make ux-test", Tier: "slow", Skipped: "red before it"},
		}},
		{Sha: "bbbbbbbbbb", Tier: "slow", Commands: []CommandResult{{Cmd: "make test", Tier: "slow", DurationMS: 1000}}},
	}
	want := "tier slow at ccccccc took: make test 246s, make race 90s, make ux-test skipped"
	if got := TierTimesLine("slow", runs); got != want {
		t.Errorf("TierTimesLine = %q, want %q", got, want)
	}
	if got := TierTimesLine("nightly", runs); got != "" {
		t.Errorf("a tier with no run: %q", got)
	}
	if got := TierTimesLine("slow", []Run{{Sha: "eeeeeeeeee", Tier: "slow"}}); got != "" {
		t.Errorf("a run that timed none of the tier's commands: %q", got)
	}
}
