package reel

import (
	"strings"
	"testing"
)

// silentReel is the reported reel (another project, 30.11): no narration on any
// scene, a track at about -70 LUFS (volumedetect max -91 dB) and no
// speech.
func silentReel() (Measured, *Plan) {
	p := &Plan{Duration: 8, Scenes: []PlanScene{
		{ID: "a", Start: 0, Duration: 4},
		{ID: "b", Start: 4, Duration: 4},
	}}
	m := Measured{
		Probe:    Probe{Duration: 8.01, Width: 1080, Height: 1920, SARNum: 1, SARDen: 1, HasVideo: true, HasAudio: true},
		Loudness: -70,
	}
	return m, p
}

func fptr(v float64) *float64 { return &v }
func bptr(v bool) *bool       { return &v }

// The repro: a template locks lufs; a storyboard's qa: that sets it is
// refused, naming the lock, and the template's bound stays in force.
func TestStoryboardCannotLoosenALockedBound(t *testing.T) {
	b := DefaultBounds()
	tmpl := &QABounds{LUFS: fptr(-14), LUFSSlack: fptr(2), Lock: []string{"lufs", "lufs_slack"}}
	if ps := b.LockProblems(tmpl, "reels/template/reel.json qa"); len(ps) != 0 {
		t.Fatalf("the first layer to lock is refused: %v", ps)
	}
	b.Apply(tmpl, "reels/template/reel.json")
	sb := &QABounds{LUFS: fptr(-70), LUFSSlack: fptr(30)}
	ps := b.LockProblems(sb, "storyboard.qa")
	if len(ps) != 2 || ps[0].Path != "storyboard.qa.lufs" || !strings.Contains(ps[0].Msg, "locked by reels/template/reel.json") {
		t.Fatalf("problems = %+v, want lufs and lufs_slack locked by the template", ps)
	}
	b.Apply(sb, "storyboard")
	if b.LUFS != -14 || b.LUFSSlack != 2 || b.From["lufs"] != "reels/template/reel.json" {
		t.Errorf("a locked bound moved: lufs %g ±%g from %s", b.LUFS, b.LUFSSlack, b.From["lufs"])
	}
	m, p := silentReel()
	if f := failed(Judge(m, p, p, b)); len(f) != 1 || f[0] != CheckLoudness {
		t.Errorf("failed %v, want [loudness]", f)
	}
	// A storyboard may still set a bound nobody locked.
	if ps := b.LockProblems(&QABounds{AILabel: bptr(false)}, "storyboard.qa"); len(ps) != 0 {
		t.Errorf("an unlocked key is refused: %v", ps)
	}
	// A lock names keys QA knows.
	if ps := (&QABounds{Lock: []string{"lufs", "loudness"}}).Problems("qa", Formats[0]); len(ps) != 1 || ps[0].Path != "qa.lock" {
		t.Errorf("unknown lock key: %+v", ps)
	}
}

// narration_required fails a reel with no narrated scene, and a narrated
// one whose audio has no speech; off, the voice check passes.
func TestNarrationRequiredFailsASilentReel(t *testing.T) {
	b := DefaultBounds()
	b.LUFS, b.LUFSSlack = -70, 30 // the storyboard's loosened bound
	m, p := silentReel()
	if f := failed(Judge(m, p, p, b)); len(f) != 0 {
		t.Fatalf("narration not required: failed %v", f)
	}
	b.Apply(&QABounds{NarrationRequired: bptr(true)}, "reels/qa.json")
	check := func(cs []Check) Check {
		for _, c := range cs {
			if c.Name == CheckVoice {
				return c
			}
		}
		t.Fatalf("no %s check in %+v", CheckVoice, cs)
		return Check{}
	}
	if c := check(Judge(m, p, p, b)); c.OK || !strings.Contains(strings.Join(c.Details, "\n"), "no scene has narration") {
		t.Errorf("no narration: %+v", c)
	}
	// Narrated in the storyboard, silent in the file.
	nm, np := goodCase()
	nm.Speech = nil
	if c := check(Judge(nm, np, np, b)); c.OK || !strings.Contains(strings.Join(c.Details, "\n"), "no speech") {
		t.Errorf("narrated but silent: %+v", c)
	}
	gm, gp := goodCase()
	if c := check(Judge(gm, gp, gp, b)); !c.OK {
		t.Errorf("a narrated reel fails: %+v", c)
	}
}
