package reel

import (
	"strings"
	"testing"
)

// A speech check measured on the mix (no narration stem) that fails says
// so: music under the voice never drops below -40 dB, so speech "starts"
// at the start of the search window (2026-12-04, a reel on another project).
func TestSyncSaysItMeasuredTheMix(t *testing.T) {
	b := DefaultBounds()
	m, p := goodCase()
	m.Speech = []Span{{0, 8}} // music all the way: onset at the window's start
	m.SpeechOnMix = true
	c := judgeSync(m, p, p, b)
	if c.OK || !strings.Contains(strings.Join(c.Details, "\n"), "measured on the reel's mix") {
		t.Errorf("sync on the mix = %+v", c)
	}
	m.SpeechOnMix = false
	if c := judgeSync(m, p, p, b); strings.Contains(strings.Join(c.Details, "\n"), "reel's mix") {
		t.Errorf("a stem's failure names the mix: %+v", c)
	}
	m, p = goodCase()
	m.SpeechOnMix = true
	if c := judgeSync(m, p, p, b); !c.OK || len(c.Details) > 0 {
		t.Errorf("a pass on the mix has details: %+v", c)
	}
}
