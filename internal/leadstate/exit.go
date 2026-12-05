package leadstate

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The exit trail: when a lead's CLI exits, the wrapper shell that ran it
// (agentrun.LeadAgentCommand) appends one "<status> <unix seconds>" line to
// <lead>.exit beside the state, written by the shell itself so it holds
// whoever started the lead and whatever binary is on PATH. A lead that left
// its pane on 2026-11-29 23:56 left nothing behind, and nothing said why or
// when (factory/the-lead-exited-at-2356-on-2026-11-29-…).

// ExitPath is lead's exit trail (<lead>.exit), "" without a state dir.
func ExitPath(lead string) string {
	if d := Dir(); d != "" {
		return filepath.Join(d, lead+".exit")
	}
	return ""
}

// Exit is one exit of a lead's CLI: its status as the shell saw it ($?)
// and when.
type Exit struct {
	Status int       `json:"status"`
	At     time.Time `json:"at"`
}

// signalNames are the signals a lead's CLI is likely to die of, by number.
var signalNames = map[int]string{1: "SIGHUP", 2: "SIGINT", 6: "SIGABRT", 9: "SIGKILL", 11: "SIGSEGV", 15: "SIGTERM"}

// Words says what the status means: 0 is the CLI quitting on its own (a
// quit key, /exit, end of input), 128+n a signal.
func (e Exit) Words() string {
	switch {
	case e.Status == 0:
		return "status 0: the CLI quit on its own (/exit, Ctrl+C twice, Ctrl+D or end of input)"
	case e.Status > 128 && e.Status < 160:
		n := e.Status - 128
		name := signalNames[n]
		if name == "" {
			name = "signal " + strconv.Itoa(n)
		}
		return fmt.Sprintf("status %d: killed by %s", e.Status, name)
	}
	return fmt.Sprintf("status %d: the CLI failed", e.Status)
}

// Line is the exit on one line: time and what the status means.
func (e Exit) Line() string {
	return e.At.Local().Format("2006-01-02 15:04:05") + ", " + e.Words()
}

// LastExit reads lead's newest exit; ok is false when none was recorded.
func LastExit(lead string) (Exit, bool) {
	p := ExitPath(lead)
	if p == "" {
		return Exit{}, false
	}
	f, err := os.Open(p)
	if err != nil {
		return Exit{}, false
	}
	defer f.Close()
	var last Exit
	ok := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if e, good := parseExit(sc.Text()); good {
			last, ok = e, true
		}
	}
	return last, ok
}

// parseExit reads one trail line, "<status> <unix seconds>".
func parseExit(line string) (Exit, bool) {
	f := strings.Fields(line)
	if len(f) != 2 {
		return Exit{}, false
	}
	status, err1 := strconv.Atoi(f[0])
	secs, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil {
		return Exit{}, false
	}
	return Exit{Status: status, At: time.Unix(secs, 0)}, true
}

// Respawn is one fresh lead the viewer started in a dead lead's place.
type Respawn struct {
	At time.Time `json:"at"`
	// Exit is the exit it followed, nil when the trail had none.
	Exit *Exit `json:"exit,omitempty"`
	// Status is how the start went ("dispatched", "error").
	Status string `json:"status"`
	// Detail is the start's error, "" when it started.
	Detail string `json:"detail,omitempty"`
}

// keepRespawns is how many respawns the store keeps.
const keepRespawns = 10

// Respawned records r, keeping the newest keepRespawns.
func (s *Store) Respawned(r Respawn) {
	s.Respawns = append(s.Respawns, r)
	if n := len(s.Respawns) - keepRespawns; n > 0 {
		s.Respawns = s.Respawns[n:]
	}
}

// LastRespawn is the newest respawn; ok is false when there was none.
func (s Store) LastRespawn() (Respawn, bool) {
	if len(s.Respawns) == 0 {
		return Respawn{}, false
	}
	return s.Respawns[len(s.Respawns)-1], true
}

// exits writes the "Lead exits" section: the last exit and the last
// respawns. Nothing when neither is known.
func exits(b *strings.Builder, v View, s Store) {
	if v.LastExit == nil && len(s.Respawns) == 0 {
		return
	}
	b.WriteString("\n## Lead exits\n\n")
	if v.LastExit != nil {
		writeLine(b, "- last exit: "+v.LastExit.Line())
	}
	rs := s.Respawns
	if len(rs) > 3 {
		rs = rs[len(rs)-3:]
	}
	for _, r := range rs {
		line := "- respawned by the viewer " + r.At.Local().Format("2006-01-02 15:04") + ": " + r.Status
		if r.Exit != nil {
			line += " (after the exit at " + r.Exit.At.Local().Format("15:04:05") + ", status " + strconv.Itoa(r.Exit.Status) + ")"
		}
		if r.Detail != "" {
			line += ": " + r.Detail
		}
		writeLine(b, line)
	}
}
