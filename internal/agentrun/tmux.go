package agentrun

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/recent"
	"github.com/kacperwerema/dark-factory/internal/restrace"
	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Session is one live tmux session, or a "session:window" entry for an agent
// window inside a shared session.
type Session struct {
	Name      string `json:"name"`
	StartTime string `json:"start_time"`
	// Path is the directory a standalone session was started in; empty for
	// shared-session windows and when tmux didn't report one.
	Path string `json:"path,omitempty"`
}

// ReadLimit bounds a tmux, ps or other call that only reads (a list, a
// capture, a display-message) on the lead tick or a viewer request: one
// that answers in milliseconds, so a server that stopped answering costs
// the tick or the request this long instead of holding it for good.
const ReadLimit = 5 * time.Second

// ReadOutput is name args' stdout, killed after ReadLimit.
func ReadOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ReadLimit)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

// GitReadLimit bounds a git read of the worktree sweep (worktree list,
// for-each-ref, status, tag, rev-list), which the lead tick and the leak
// scan run: longer than ReadLimit, since git status walks a whole tree.
const GitReadLimit = 30 * time.Second

// gitRead is git args' stdout, killed after GitReadLimit.
func gitRead(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), GitReadLimit)
	defer cancel()
	return exec.CommandContext(ctx, "git", args...).Output()
}

// The exec-backed tmux calls are package vars so tests (here and in the
// server) can stub them.
var (
	HasSession      = defaultHasSession
	SessionAttached = defaultSessionAttached
	FocusTerminal   = defaultFocusTerminal
	SendKeys        = defaultSendKeys
	ListSessions    = defaultListSessions
	CapturePane     = defaultCapturePane
	CaptureHistory  = defaultCaptureHistory
	// CaptureHistoryCtx is CaptureHistory under ctx: the tmux child is
	// killed when ctx ends (the CEO chat's switcher reads many panes at once).
	CaptureHistoryCtx = defaultCaptureHistoryCtx
	SendKey           = defaultSendKey
	SendText          = defaultSendText
	RenameSession     = defaultRenameSession
	// CloseSession ends the agent called name (dispatch --fresh's old
	// session).
	CloseSession = KillTmux
)

// PromptDeliveryTimeout bounds how long a dispatch or reprompt waits for the
// prompt to show up in the agent's pane before reporting it undelivered.
var PromptDeliveryTimeout = 20 * time.Second

// promptDeliveryPoll is a var so tests that stub the pane poll fast.
var promptDeliveryPoll = 500 * time.Millisecond

// managedPrefixes are the window names that are agents (or leads) when they
// live inside a shared session.
var managedPrefixes = []string{"agent-", "lead-"}

func hasManagedPrefix(name string) bool {
	for _, p := range managedPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func defaultHasSession(session string) bool {
	if strings.TrimSpace(session) == "" {
		return false
	}
	if readingsKept() {
		if live, ok := keptHasSession(session); ok {
			return live
		}
	}
	_, err := ReadOutput("tmux", "has-session", "-t", session)
	return err == nil
}

// SharedSession returns the project's shared tmux session, or "" when the
// project uses the default one-session-per-agent mode.
func SharedSession(proj *tracker.Project) string {
	if proj == nil {
		return ""
	}
	return strings.TrimSpace(proj.TmuxSession)
}

// Target returns the tmux target for the agent (or editor) called name: the
// session itself by default, or the window name inside the project's shared
// session. The "=" prefixes force exact matches so that agent-foo never
// resolves to an existing agent-foo-bar session or window: a bare name is a
// prefix (then fnmatch) match in tmux. The trailing ":" makes "=name" a
// session in every target kind (pane, window, session); without it a pane
// target looks the name up as a window first.
func Target(proj *tracker.Project, name string) string {
	if shared := SharedSession(proj); shared != "" {
		return "=" + shared + ":=" + name
	}
	return "=" + name + ":"
}

// SessionAgent names the agent the live session called name was started
// with: "claude" or "codex", read from its pane's start command (the
// AgentCommand wrapper), or "" when it was not started by the launcher.
// Check IsLive first: for a name that isn't live tmux answers for some other
// pane.
func SessionAgent(proj *tracker.Project, name string) string {
	out, err := ReadOutput("tmux", "display-message", "-p", "-t", Target(proj, name), "#{pane_start_command}")
	if err != nil {
		return ""
	}
	return agentOfStartCommand(string(out))
}

// agentOfStartCommand reads the agent out of an AgentCommand start command:
// the first word after the INT trap.
func agentOfStartCommand(cmd string) string {
	_, rest, ok := strings.Cut(cmd, "trap : INT; ")
	if !ok {
		return ""
	}
	word, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
	switch word {
	case "claude", "codex":
		return word
	}
	return ""
}

// IsLive reports whether the agent or lead called name has a live tmux home.
func IsLive(proj *tracker.Project, name string) bool {
	return HasSession(Target(proj, name))
}

// AttachCmd is the command a human runs to reach the agent when the project
// is headless (terminal: none). When this process talks to a private tmux
// server (TMUX_TMPDIR set, as in a sandbox or playtest scenario), the command
// names it, so pasting it into any shell reaches the same server.
func AttachCmd(proj *tracker.Project, name string) string {
	if shared := SharedSession(proj); shared != "" {
		return fmt.Sprintf("%stmux attach -t %s \\; select-window -t %s", tmuxEnvPrefix(), shared, name)
	}
	return fmt.Sprintf("%stmux attach -t %s", tmuxEnvPrefix(), name)
}

// SwitchCmd is the command a human already inside tmux runs to reach the
// agent: a plain `tmux attach` refuses to nest there. It switches the client
// to the agent's session, or in shared mode to its window in the shared
// session. It carries no TMUX_TMPDIR: inside tmux, $TMUX already names the
// server, including a sandbox's private one.
func SwitchCmd(proj *tracker.Project, name string) string {
	return "tmux switch-client -t " + shell.Quote(Target(proj, name))
}

// AttachHint is the two ways to reach the agent, one per line, for text
// output: from inside tmux, and from a plain shell.
func AttachHint(proj *tracker.Project, name string) string {
	return "Inside tmux:  " + SwitchCmd(proj, name) + "\nFrom a shell: " + AttachCmd(proj, name)
}

// TerminalNone reports whether proj is headless: agents get their tmux home
// and nothing on screen changes. That is terminal: none, and also a project
// that leaves terminal: unset on a machine without i3 (no i3_workspace, no
// i3-msg on PATH), such as a Mac: the i3 + alacritty default could only fail
// there, so the attach command is printed instead.
func TerminalNone(proj *tracker.Project) bool {
	if proj == nil {
		return false
	}
	switch strings.TrimSpace(proj.Terminal) {
	case "none":
		return true
	case "":
		return NoTerminalDefault(proj)
	}
	return false
}

// NoTerminalDefault reports whether proj leaves terminal: unset on a
// machine where the i3 + alacritty default can't run: headless by default.
func NoTerminalDefault(proj *tracker.Project) bool {
	if proj == nil || strings.TrimSpace(proj.Terminal) != "" || proj.I3Workspace != "" {
		return false
	}
	_, err := lookPath("i3-msg")
	return err != nil
}

// lookPath is exec.LookPath; tests stand in for a machine with or without i3.
var lookPath = exec.LookPath

// headlessDefaultDetail says why a project without terminal: is headless.
const headlessDefaultDetail = "no terminal: in projects.yaml and no i3 here; set terminal: to a command that opens a window, or terminal: none to keep this"

// tmuxEnvPrefix is "TMUX_TMPDIR=<dir> " when this process uses a private tmux
// server, else "". A dir that isn't safe to type unquoted is single-quoted.
func tmuxEnvPrefix() string {
	dir := os.Getenv("TMUX_TMPDIR")
	if dir == "" {
		return ""
	}
	return "TMUX_TMPDIR=" + shell.Quote(dir) + " "
}

// CreateTmux creates the tmux home for the agent called name: its own
// session by default, or a new window in the project's shared session
// (creating that session first if it does not exist yet). It is always
// created detached, so nobody's view changes. env (KEY=VALUE) is set for its
// first pane, which runs command when one is given and the default shell
// otherwise.
func CreateTmux(proj *tracker.Project, name string, workDir string, env []string, command ...string) (string, *exec.Cmd) {
	shared := SharedSession(proj)
	var desc string
	var args []string
	switch {
	case shared == "":
		desc = fmt.Sprintf("Create tmux session in %s", workDir)
		args = []string{"new-session", "-d", "-s", name}
	case HasSession("=" + shared):
		desc = fmt.Sprintf("Create tmux window %s in session %s (%s)", name, shared, workDir)
		args = []string{"new-window", "-d", "-t", "=" + shared + ":", "-n", name}
	default:
		desc = fmt.Sprintf("Create tmux session %s with window %s in %s", shared, name, workDir)
		args = []string{"new-session", "-d", "-s", shared, "-n", name}
	}
	args = append(args, "-c", workDir)
	for _, kv := range env {
		args = append(args, "-e", kv)
	}
	args = append(args, command...)
	return desc, exec.Command("tmux", args...)
}

// KillTmux tears down what CreateTmux made. In shared mode only the agent's
// window goes; the shared session stays.
func KillTmux(proj *tracker.Project, name string) error {
	target := Target(proj, name)
	var err error
	if SharedSession(proj) != "" {
		err = exec.Command("tmux", "kill-window", "-t", target).Run()
	} else {
		err = exec.Command("tmux", "kill-session", "-t", target).Run()
	}
	if err == nil {
		restrace.Stop(restrace.KindAgentCLI, 0, target)
		restrace.Stop(restrace.KindTmuxSession, 0, target)
	}
	return err
}

// traceLaunch records a new agent home and the CLI in its pane
// (internal/restrace); a no-op unless tracing is on.
func traceLaunch(target, desc, agentType string) {
	if !restrace.On() {
		return
	}
	restrace.Start(restrace.KindTmuxSession, 0, target, desc)
	pid := 0
	if out, err := ReadOutput("tmux", "display-message", "-p", "-t", target, "#{pane_pid}"); err == nil {
		pid, _ = strconv.Atoi(strings.TrimSpace(string(out)))
	}
	restrace.Start(restrace.KindAgentCLI, pid, target, agentType)
}

func defaultSessionAttached(session string) bool {
	out, err := ReadOutput("tmux", "display-message", "-p", "-t", "="+session+":", "#{session_attached}")
	if err != nil {
		return false
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n > 0
}

// defaultFocusTerminal brings the open terminal for session to the front and
// reports whether it found one. Only i3 can do this: it focuses the window
// titled exactly session (switching workspace if needed), which is how the
// default i3 + alacritty terminal titles the windows it opens.
func defaultFocusTerminal(session string) bool {
	if _, err := exec.LookPath("i3-msg"); err != nil {
		return false
	}
	out, err := exec.Command("i3-msg", fmt.Sprintf(`[title="^%s$"] focus`, regexp.QuoteMeta(session))).CombinedOutput()
	return err == nil && strings.Contains(string(out), `"success":true`)
}

func defaultSendKeys(target string, lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	content := strings.Join(lines, "\n")
	tmp, err := os.CreateTemp("", "issue-approval-*.txt")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := exec.Command("tmux", "load-buffer", tmpPath).Run(); err != nil {
		return err
	}
	if err := exec.Command("tmux", "paste-buffer", "-t", target).Run(); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)
	return exec.Command("tmux", "send-keys", "-t", target, "Enter").Run()
}

var lastSessions recent.Reading[[]Session]

// defaultListSessions is tmux's list; a viewer reuses the last one for a
// moment (package recent), and each caller gets its own slice.
func defaultListSessions() []Session {
	return slices.Clone(lastSessions.Get(readSessions))
}

func readSessions() []Session {
	out, err := ReadOutput("tmux", "list-sessions", "-F", sessionsFormat)
	if err != nil {
		return nil
	}
	return append(ParseSessions(string(out)), ListSharedWindows()...)
}

// sessionsFormat is the list-sessions format ParseSessions reads.
var sessionsFormat = Format("session_name", "session_created", "session_path")

// ParseSessions reads `tmux list-sessions -F sessionsFormat` output.
func ParseSessions(out string) []Session {
	var sessions []Session
	for _, line := range strings.Split(out, "\n") {
		fields := SplitFields(line, 3)
		if len(fields) < 2 || fields[0] == "" || IsLeadView(fields[0]) {
			continue
		}
		session := Session{Name: fields[0]}
		if secs, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
			session.StartTime = time.Unix(secs, 0).Format("2006-01-02 15:04:05")
		}
		if len(fields) > 2 {
			session.Path = fields[2]
		}
		sessions = append(sessions, session)
	}
	return sessions
}

// ForProject keeps the listed sessions that belong to proj. Every project's
// agents share one tmux server and the same agent-<slug> / lead-<slug> names,
// so an unscoped list shows other projects' agents in this one (and an equal
// slug in two projects looks like the same agent).
//
// With a shared tmux_session, only that session's windows belong to the
// project. Without one, agents are standalone sessions started in the project
// root or one of its worktrees: a session whose path is known and lies outside
// root is dropped, and shared-session windows (other projects') are too.
func ForProject(proj *tracker.Project, root string, sessions []Session) []Session {
	var kept []Session
	if shared := SharedSession(proj); shared != "" {
		for _, s := range sessions {
			if session, _, ok := strings.Cut(s.Name, ":"); ok && session == shared {
				kept = append(kept, s)
			}
		}
		return kept
	}
	for _, s := range sessions {
		if strings.Contains(s.Name, ":") {
			continue
		}
		if s.Path != "" && root != "" && !underDir(s.Path, root) {
			continue
		}
		kept = append(kept, s)
	}
	return kept
}

// underDir reports whether path is dir or inside it. tmux reports a pane's
// path with links resolved (on a Mac /var is /private/var), so a miss is
// tried again with dir's links resolved. A relative dir (workdir: "." or
// "demo" in projects.yaml) is taken from the working directory, as tmux's
// path is always absolute.
func underDir(path, dir string) bool {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	path = filepath.Clean(path)
	if path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
		return true
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real == dir {
		return false
	}
	return path == real || strings.HasPrefix(path, real+string(filepath.Separator))
}

// ListSharedWindows reports agent and lead windows living inside shared tmux
// sessions (projects with tmux_session set) as "session:window" entries, so
// issue matching and approval notifications find them like regular sessions.
// Windows of per-agent sessions are skipped — those are already listed.
func ListSharedWindows() []Session {
	out, err := ReadOutput("tmux", "list-windows", "-a", "-F", Format("session_name", "window_name"))
	if err != nil {
		return nil
	}
	return ParseSharedWindows(string(out))
}

func ParseSharedWindows(out string) []Session {
	var sessions []Session
	for _, line := range strings.Split(out, "\n") {
		f := SplitFields(line, 2)
		if len(f) != 2 {
			continue
		}
		sessionName, windowName := f[0], f[1]
		if hasManagedPrefix(sessionName) || IsLeadView(sessionName) || !hasManagedPrefix(windowName) {
			continue
		}
		sessions = append(sessions, Session{Name: sessionName + ":" + windowName})
	}
	return sessions
}

// BareName strips a shared session's "session:" prefix from a listed name,
// leaving the agent or lead name.
func BareName(listed string) string {
	if _, window, ok := strings.Cut(listed, ":"); ok {
		return window
	}
	return listed
}

func defaultCapturePane(target string) (string, error) {
	if !readingsKept() {
		return capturePane(target)
	}
	r := keeping.panes.Get(target, func() paneRead {
		text, err := capturePane(target)
		return paneRead{text, err}
	})
	return r.text, r.err
}

func capturePane(target string) (string, error) {
	out, err := ReadOutput("tmux", "capture-pane", "-p", "-J", "-t", target)
	return string(out), err
}

// defaultCaptureHistory is the pane's text with up to lines of scrollback
// above the visible screen, wrapped lines joined and no escape sequences (no
// -e), so it is plain text.
func defaultCaptureHistory(target string, lines int) (string, error) {
	return defaultCaptureHistoryCtx(context.Background(), target, lines)
}

func defaultCaptureHistoryCtx(ctx context.Context, target string, lines int) (string, error) {
	out, err := exec.CommandContext(ctx, "tmux", "capture-pane", "-p", "-J", "-S", "-"+strconv.Itoa(lines), "-t", target).Output()
	return string(out), err
}

// defaultSendKey presses one tmux key (a key name such as Escape, never
// literal text) in target.
func defaultSendKey(target, key string) error {
	return exec.Command("tmux", "send-keys", "-t", target, key).Run()
}

// defaultSendText types text into target as literal keys (send-keys -l):
// what a person would type into a TUI's text field, never key names.
func defaultSendText(target, text string) error {
	return exec.Command("tmux", "send-keys", "-t", target, "-l", "--", text).Run()
}

// PromptDeliveryStep polls the agent's pane until the prompt's delivery
// marker is in the conversation, and records whether it got there. A prompt
// still typed in Claude Code's input box is not delivered: the TUI can take
// the Enter as part of the paste, so once the text has sat in the box for
// promptStuckPolls polls, Enter is pressed again, up to promptResubmits
// times. The text itself is never re-sent: a prompt that doesn't land is
// reported as a failed step for the human to act on.
func PromptDeliveryStep(steps *[]Step, target, prompt, repromptHint string) {
	d := awaitDelivery(target, prompt)
	switch {
	case d.blank:
		return
	case d.delivered:
		step := Step{Name: "Prompt delivered", Status: "ok"}
		if d.resubmits > 0 {
			step.Detail = fmt.Sprintf("it sat in the input box; Enter pressed again %s", times(d.resubmits))
		}
		*steps = append(*steps, step)
		return
	}
	detail := d.problem() + "; nothing was re-sent. Check the session, then "
	if repromptHint != "" {
		detail += "use Re-send prompt or run: " + repromptHint
	} else {
		detail += "paste the prompt from this response by hand"
	}
	*steps = append(*steps, Step{Name: "Prompt not delivered", Status: "error", Detail: detail})
}

// promptStuckPolls is how many polls in a row the prompt sits in the input
// box before Enter is pressed again; promptResubmits caps those presses.
const (
	promptStuckPolls = 2
	promptResubmits  = 2
)

// delivery is what awaitDelivery saw: the prompt in the conversation, or
// where it was when time ran out.
type delivery struct {
	blank, delivered, inBox bool
	resubmits               int
}

func (d delivery) problem() string {
	if d.inBox {
		return fmt.Sprintf("it is still typed in the input box, not sent, after %s and Enter pressed again %s", PromptDeliveryTimeout, times(d.resubmits))
	}
	return fmt.Sprintf("its last line was not visible in the pane after %s", PromptDeliveryTimeout)
}

func times(n int) string {
	if n == 1 {
		return "once"
	}
	return fmt.Sprintf("%d times", n)
}

// awaitDelivery polls target's pane for up to PromptDeliveryTimeout until
// prompt is in the conversation, pressing Enter again when it sits in the
// input box (PromptDeliveryStep).
func awaitDelivery(target, prompt string) delivery {
	marker := tracker.PromptDeliveryMarker(prompt)
	if marker == "" {
		return delivery{blank: true}
	}
	var d delivery
	stuck := 0
	deadline := time.Now().Add(PromptDeliveryTimeout)
	for {
		if pane, err := CapturePane(target); err == nil {
			var sent bool
			d.inBox, sent = PromptPlace(pane, marker)
			if sent {
				d.delivered = true
				return d
			}
			if !d.inBox {
				stuck = 0
			} else if stuck++; stuck >= promptStuckPolls && d.resubmits < promptResubmits {
				if SendKey(target, "Enter") == nil {
					d.resubmits++
				}
				stuck = 0
			}
		}
		if !time.Now().Before(deadline) {
			return d
		}
		time.Sleep(promptDeliveryPoll)
	}
}

// PromptPlace reads where marker is in a Claude Code pane: inBox when the
// input box (the prompt line under a rule, down to the rule below it) holds
// it or a "[Pasted text" placeholder, sent when it is in the conversation
// above the box and the box doesn't hold it. A pane with no input box is
// all conversation.
func PromptPlace(pane, marker string) (inBox, sent bool) {
	lines := strings.Split(strings.ReplaceAll(pane, "\r", ""), "\n")
	top, bottom := -1, len(lines)
	for i := len(lines) - 1; i > 0; i-- {
		t := boxText(lines[i])
		if (t == ">" || t == "❯" || strings.HasPrefix(t, "> ") || strings.HasPrefix(t, "❯ ")) && isRule(lines[i-1]) {
			top = i
			break
		}
	}
	conversation := lines
	if top >= 0 {
		for j := top + 1; j < len(lines); j++ {
			if isRule(lines[j]) {
				bottom = j
				break
			}
		}
		box := strings.Join(lines[top:bottom], "\n")
		inBox = strings.Contains(box, marker) || strings.Contains(box, "[Pasted text")
		conversation = lines[:top-1]
	}
	return inBox, !inBox && strings.Contains(strings.Join(conversation, "\n"), marker)
}

// paneRule is a box border or a horizontal rule: nothing but drawing.
var paneRule = regexp.MustCompile(`^[─━═╭╮╰╯┌┐└┘├┤\-\s]+$`)

func isRule(line string) bool {
	return strings.TrimSpace(line) != "" && paneRule.MatchString(line)
}

// boxText is a pane line without box borders and padding.
func boxText(line string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "│┃|"))
}

// OpenTerminalStep opens a terminal attached to the given tmux session.
// Uses proj.Terminal if set; falls back to i3+alacritty for backwards compat.
// terminal="none" is headless: appends an info step and returns true.
func OpenTerminalStep(proj *tracker.Project, session string, steps *[]Step) bool {
	return openTerminal(proj, session, session, steps)
}

// openTerminal is OpenTerminalStep for the agent called name, whose
// terminal attaches to session (the shared session in shared mode).
func openTerminal(proj *tracker.Project, session, name string, steps *[]Step) bool {
	terminal := ""
	if proj != nil {
		terminal = proj.Terminal
	}

	if TerminalNone(proj) {
		step := Step{Name: "Terminal: headless — attach manually", Status: "ok"}
		if NoTerminalDefault(proj) {
			step.Detail = headlessDefaultDetail
		}
		*steps = append(*steps, step)
		return true
	}

	if terminal != "" {
		cmd := ExpandTerminal(proj, terminal, session, name, RoleOf(name))
		return RunStep(steps, "Open terminal", exec.Command("sh", "-c", cmd))
	}

	// Backwards compat: i3 + alacritty
	if proj != nil && proj.I3Workspace != "" {
		if !RunStep(steps, fmt.Sprintf("Switch to workspace %s", proj.I3Workspace),
			exec.Command("i3-msg", "workspace", proj.I3Workspace)) {
			return false
		}
	}
	// i3 starts the terminal with its own environment, so a private
	// TMUX_TMPDIR has to be passed on explicitly.
	envFlag := ""
	if p := tmuxEnvPrefix(); p != "" {
		envFlag = "env " + p
	}
	// The window is titled after the session, so a later click can focus it
	// (FocusTerminal) instead of opening another.
	return RunStep(steps, "Open alacritty",
		exec.Command("i3-msg", "exec", fmt.Sprintf("alacritty -T %s -e %stmux attach -t %s", shell.Quote(session), envFlag, shell.Quote(session))))
}

// Roles {{role}} expands to in terminal commands.
const (
	RoleLead   = "lead"
	RoleWorker = "worker"
	RoleEditor = "editor"
)

// RoleOf is the {{role}} of the agent called name: lead for lead-*, worker
// otherwise.
func RoleOf(name string) string {
	if strings.HasPrefix(name, "lead-") {
		return RoleLead
	}
	return RoleWorker
}

// ExpandTerminal fills in a terminal: or lead_terminal: command for the agent
// called name: {{session}} is the session to attach (the shared session in
// shared mode), {{project}} the project slug, {{name}} the agent's name,
// {{role}} lead, worker or editor, and {{window}} the agent's exact tmux
// target. Each value is shell-quoted when it isn't safe to type unquoted.
func ExpandTerminal(proj *tracker.Project, command, session, name, role string) string {
	project := ""
	if proj != nil {
		project = proj.Slug
	}
	return strings.NewReplacer(
		"{{session}}", shell.Quote(session),
		"{{project}}", shell.Quote(project),
		"{{name}}", shell.Quote(name),
		"{{role}}", shell.Quote(role),
		"{{window}}", shell.Quote(Target(proj, name)),
	).Replace(command)
}

// AttachStep makes the agent visible to the human. By default it opens a
// terminal on the agent's own session. In shared mode it selects the agent's
// window and only opens a terminal when nobody is attached to the shared
// session yet — otherwise the new window just shows up in the open tmux.
func AttachStep(proj *tracker.Project, name string, steps *[]Step) bool {
	shared := SharedSession(proj)
	if shared == "" {
		return openTerminal(proj, name, name, steps)
	}
	RunStep(steps, fmt.Sprintf("Select window %s", name),
		exec.Command("tmux", "select-window", "-t", Target(proj, name)))
	if SessionAttached(shared) {
		*steps = append(*steps, Step{Name: fmt.Sprintf("Session %s already open — no new terminal", shared), Status: "ok"})
		return true
	}
	return openTerminal(proj, shared, name, steps)
}

// ShowStep makes a newly started agent reachable without moving anyone's
// focus. In shared mode its window just appears in the session's status bar;
// a terminal opens on the shared session only when nobody is attached to it.
// Otherwise it opens a terminal on the agent's own session.
func ShowStep(proj *tracker.Project, name string, steps *[]Step) bool {
	shared := SharedSession(proj)
	if shared == "" {
		return openTerminal(proj, name, name, steps)
	}
	if SessionAttached(shared) {
		*steps = append(*steps, Step{Name: fmt.Sprintf("Window %s added to session %s — not selected", name, shared), Status: "ok"})
		return true
	}
	return openTerminal(proj, shared, name, steps)
}

func RunStep(steps *[]Step, name string, cmd *exec.Cmd) bool {
	out, err := cmd.CombinedOutput()
	if err != nil {
		*steps = append(*steps, Step{Name: name, Status: "error", Detail: strings.TrimSpace(string(out))})
		return false
	}
	*steps = append(*steps, Step{Name: name, Status: "ok"})
	return true
}
